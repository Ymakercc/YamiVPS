package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	money "github.com/Ymakercc/YamiVPS/internal/billing"
)

func addLocalProfile(t *testing.T, b *Backend) string {
	t.Helper()
	id, e := b.Save(fixture())
	check(t, e)
	return id
}
func getCosts(t *testing.T, b *Backend) BillingPage {
	t.Helper()
	p, e := b.Billing("2028-02", "", "")
	check(t, e)
	return p
}
func initialBill(t *testing.T, b *Backend, id, raw string) {
	t.Helper()
	check(t, b.SaveBill(id, getCosts(t, b).Revisions[id], raw))
}
func TestBillingDaysAndStages(t *testing.T) {
	b, now := testBackend(t)
	id := addLocalProfile(t, b)
	b.Lock()
	for n, day := range []string{"2028-01-30", "2028-02-22", "2028-02-26", "2028-02-28", "2028-02-29", "2028-03-01"} {
		at, e := time.Parse(time.DateOnly, day)
		check(t, e)
		*now = at.Add(-time.Hour * 7)
		check(t, b.Unlock())
		if n == 0 {
			initialBill(t, b, id, `{"Due":"2028-02-29","Zone":"Asia/Shanghai"}`)
		}
		p := getCosts(t, b)
		if p.Bills[0].Days != []int{30, 7, 3, 1, 0, -1}[n] || p.Bills[0].Stage != n+1 || p.Summary.Notice == "" {
			t.Fatal("wrong node", n, p.Bills)
		}
		if b.DismissDue("stale") != stale {
			t.Fatal("invalid notification")
		}
		check(t, b.DismissDue(p.Summary.Notice))
		b.Lock()
		check(t, b.Unlock())
		if getCosts(t, b).Summary.Notice != "" {
			t.Fatal("repeat")
		}
		b.Lock()
	}
	*now = now.AddDate(0, 0, -5)
	check(t, b.Unlock())
	initialBill(t, b, id, `{"Due":"2028-02-29","Zone":"Asia/Shanghai","Route":"update"}`)
	if getCosts(t, b).Summary.Notice != "" {
		t.Fatal("rollback or label change repeated")
	}
	initialBill(t, b, id, `{"Due":"2028-03-02","Zone":"Asia/Shanghai"}`)
	p := getCosts(t, b)
	if p.Bills[0].Days != 6 || p.Bills[0].Stage != 2 || p.Summary.Notice == "" {
		t.Fatal("catch-up")
	}
	check(t, b.RenewBill(id, p.Revisions[id], "2028-04-02"))
	if getCosts(t, b).Summary.Notice != "" || b.data.Bills[id].Stage != 0 {
		t.Fatal("renewal")
	}
	for _, v := range []struct {
		at, due string
		days    int
	}{
		{"2028-03-12T05:00:00Z", "2028-03-13", 1},
		{"2028-11-05T04:00:00Z", "2028-11-06", 1},
		{"2028-03-01T01:00:00Z", "2028-02-29", 0},
	} {
		loc, e := money.Location("America/New_York")
		check(t, e)
		due, e := money.Date(v.due)
		check(t, e)
		at, e := time.Parse(time.RFC3339, v.at)
		check(t, e)
		if money.CivilDays(due, at, loc) != v.days {
			t.Fatal(v)
		}
	}
	for _, v := range []struct {
		start, end string
		m          int
	}{
		{"2028-01-31", "2028-02-29", 1}, {"2028-02-29", "2029-02-28", 12}, {"2027-11-30", "2028-02-29", 3}, {"9999-12-01", "", 1},
	} {
		if money.NextDate(v.start, v.m) != v.end {
			t.Fatal(v)
		}
	}
}
func TestBillingCurrency(t *testing.T) {
	b, now := testBackend(t)
	*now = time.Date(2028, 2, 1, 0, 0, 0, 0, time.UTC)
	b.last = *now
	for _, v := range []struct {
		price, code string
		m           int
	}{
		{"30", "USD", 3}, {"120", "USD", 12}, {"50", "CNY", 1}, {"", "", 1}, {"0", "CNY", 1},
	} {
		id := addLocalProfile(t, b)
		initialBill(t, b, id, fmt.Sprintf(`{"Due":"2028-02-29","Zone":"UTC","Provider":"Example","Amount":"%s","Currency":"%s","Months":%d}`, v.price, v.code, v.m))
	}
	p := getCosts(t, b)
	if p.Free != 1 || p.Missing != 1 || len(p.Totals) != 2 || p.Totals[0] != (CurrencyTotal{"CNY", "50.00", "600.00", "50.00", "0.00", 2}) || p.Totals[1] != (CurrencyTotal{"USD", "20.00", "240.00", "150.00", "0.00", 2}) {
		t.Fatal(p.Totals)
	}
	q, e := b.Billing("2028-03", "Example", "USD")
	check(t, e)
	if len(q.Bills) != 2 || len(q.Totals) != 1 || q.Totals[0].Due != "0.00" {
		t.Fatal("month or filter")
	}
	for _, v := range []struct {
		s, code string
		n       int64
	}{{"5", "JPY", 5}, {"0.125", "KWD", 125}, {"01.3", "USD", 130}} {
		m, e := money.Minor(v.s, v.code)
		if e != nil || m != v.n {
			t.Fatal(v, m, e)
		}
	}
	for _, v := range []string{"-2", "1e6", "4.0", "2.99", "1.000", "NaN", "9223372036854775808", "4000000000000000", "1+2", "1,100"} {
		if _, e := money.Minor(v, "JPY"); e == nil {
			t.Fatal("invalid price", v)
		}
	}
	a := amounts{}
	for range 6 {
		a.add(billRecord{Months: 12, Minor: 1, Due: "2028-01-01"}, -1, "2028-02")
	}
	if r := a.total("USD"); r.Monthly != "0.01" || r.Overdue != "0.06" || r.Due != "0.00" {
		t.Fatal(r)
	}
	hi := amounts{}
	for range 200 {
		hi.add(billRecord{Months: 1, Minor: money.MaxMinor}, 0, "2028-02")
	}
	if hi.annual <= 0 || hi.total("JPY").Monthly != fmt.Sprint(money.MaxMinor*200) {
		t.Fatal("overflow")
	}
}
func TestBillingInputs(t *testing.T) {
	for _, s := range []string{
		`"Password":"anything"`, `"Note":"no"`, `"Currency":"USD","Amount":"-1"`, `"Amount":null`, `"Amount":3`, `"Amount":"2.001","Currency":"USD"`, `"Amount":"2","Currency":"XXX"`, `"Zone":"UTC"`, `"Provider":"test\nname"`, `"Region":"<img>"`, `"Route":"password=123"`, `"Provider":"api_key"`, `"Provider":"` + strings.Repeat("机", 65) + `"`, `"Purchase":"2029-02-29"`, `"Purchase":"2029-03-01"`, `"Months":6`, `"Months":3,"Months":1`, `"Stage":6`,
	} {
		if _, e := decodeBill(`{"Due":"2028-02-29","Zone":"UTC",` + s + `}`); e == nil {
			t.Fatal("invalid input accepted", s)
		}
	}
	for _, s := range []string{`{"Zone":"Asia/Invalid","Due":"2028-02-29"}`, `{"Zone":"../a","Due":"2028-02-29"}`, `{"Due":"2027-02-29","Zone":"UTC"}`, `{"Zone":"UTC","Due":"2028-02-29"}{}`} {
		if _, e := decodeBill(s); e == nil {
			t.Fatal(s)
		}
	}
	if _, e := decodeBill(`{"Due":"2028-02-29","Zone":"Asia/Shanghai","Provider":"` + strings.Repeat("机", 64) + `"}`); e != nil {
		t.Fatal(e)
	}
}
func TestBillingRevisionAndBackup(t *testing.T) {
	b, _ := testBackend(t)
	id := addLocalProfile(t, b)
	id2 := addLocalProfile(t, b)
	missing, e := b.BackupConfig()
	check(t, e)
	third := addLocalProfile(t, b)
	const bill = `{"Due":"2028-02-29","Zone":"Asia/Shanghai","Provider":"TestSentinelA","Region":"TestSentinelB","Route":"TestSentinelC","Currency":"KWD","Amount":"456.789","Months":3}`
	initialBill(t, b, third, bill)
	if _, e := b.PreviewRestore(missing); e == nil {
		t.Fatal("unrelated archive orphaned bill")
	}
	check(t, b.ClearBill(third, getCosts(t, b).Revisions[third]))
	p := getCosts(t, b)
	if b.SaveBill(id2, p.Revisions[id], bill) != billConflict {
		t.Fatal("cross host")
	}
	check(t, b.SaveBill(id, p.Revisions[id], bill))
	if b.ClearBill(id, p.Revisions[id]) != billConflict || b.RenewBill(id, p.Revisions[id], "2029-01-01") != billConflict {
		t.Fatal("stale writer")
	}
	original := b.data.Bills[id]
	normal, e := b.BackupConfig()
	check(t, e)
	special, e := b.BackupIncludingBills()
	check(t, e)
	plain, e := readSnapshot(b.dir, normal)
	check(t, e)
	extra, e := readSnapshot(b.dir, special)
	check(t, e)
	if plain.Bills != nil || extra.Bills[id] != original {
		t.Fatal("backup inclusion")
	}
	for _, v := range []any{plain, b.State(), b.FleetSnapshot(), b.DesktopState()} {
		raw, _ := json.Marshal(v)
		if bytes.Contains(raw, []byte("TestSentinel")) || bytes.Contains(raw, []byte("456.789")) {
			t.Fatal("private data in summary")
		}
	}
	for _, path := range []string{filepath.Join(b.dir, "workspace.db"), filepath.Join(backupDir(b.dir), special+".yvb")} {
		raw, e := os.ReadFile(path)
		check(t, e)
		if bytes.Contains(raw, []byte("TestSentinel")) {
			t.Fatal("plaintext on disk")
		}
	}
	stalePreview, e := b.PreviewRestore(special)
	check(t, e)
	check(t, b.RenewBill(id, getCosts(t, b).Revisions[id], "2028-05-31"))
	if b.RestoreReviewed(special, stalePreview.Revision) != billConflict || b.RestoreConfig(special) != billConflict {
		t.Fatal("restore bypass")
	}
	pd, e := b.PreviewRestore(normal)
	check(t, e)
	check(t, b.RestoreReviewed(normal, pd.Revision))
	if b.data.Bills[id].Due != "2028-05-31" {
		t.Fatal("default restore discarded bill")
	}
	px, e := b.PreviewRestore(special)
	check(t, e)
	check(t, b.RestoreReviewed(special, px.Revision))
	if b.data.Bills[id] != original {
		t.Fatal("round trip")
	}
	p = getCosts(t, b)
	b.Lock()
	if _, e := b.Billing("2028-02", "", ""); e != locked || b.SaveBill(id, p.Revisions[id], bill) != locked {
		t.Fatal("lock bypass")
	}
	check(t, b.Unlock())
	if b.SaveBill(id, p.Revisions[id], bill) != billConflict || b.data.Bills[id] != original {
		t.Fatal("unlock replay")
	}
	path := filepath.Join(backupDir(b.dir), special+".yvb")
	raw, e := os.ReadFile(path)
	check(t, e)
	raw[len(raw)/2] ^= 1
	check(t, os.WriteFile(path, raw, 0600))
	if _, e = b.PreviewRestore(special); e == nil || b.data.Bills[id] != original {
		t.Fatal("corrupt archive accepted")
	}
	h := b.data.Hosts[b.index(id)].Profile
	h.Address = "new.example.invalid"
	_, e = b.Save(h)
	check(t, e)
	p = getCosts(t, b)
	if p.PendingReview != 1 || len(p.Totals) != 0 || p.Summary.Review != 1 {
		t.Fatal("silent endpoint change")
	}
	if b.Remove(id) != billConflict {
		t.Fatal("unreviewed removal")
	}
	info, e := b.RemovalPreview(id)
	check(t, e)
	if !info.HasBill {
		t.Fatal("missing disclosure")
	}
	check(t, b.RemoveReviewed(id, info.Revision))
	if len(b.data.Bills) != 0 || len(getCosts(t, b).Bills) != 0 {
		t.Fatal("orphan bill")
	}
}
func TestBillingLegacyConsent(t *testing.T) {
	b, _ := testBackend(t)
	b.verify = func(context.Context) bool { return false }
	// Even without a readable source, the preview never tries to open it.
	preview, e := b.PreviewRestore("M5")
	check(t, e)
	if preview.IncludesBills || preview.Revision == "" || b.RestoreReviewed("M5", preview.Revision) != denied {
		t.Fatal("legacy consent")
	}
}
func TestBillingCapacityAndFailedWrite(t *testing.T) {
	b, now := testBackend(t)
	*now = time.Date(2028, 2, 24, 8, 0, 0, 0, time.UTC)
	b.last = *now
	d := b.data.book
	d.Bills = map[string]billRecord{}
	for n := 0; n < 200; n++ {
		h := fixture()
		h.ID = randomID()
		h.Address = fmt.Sprintf("billing-%d.example.invalid", n)
		d.Hosts = append(d.Hosts, saved{Profile: h})
		d.Bills[h.ID] = billRecord{Provider: "Capacity Sentinel", Due: "2028-02-29", Zone: "Asia/Shanghai", Known: true, Currency: "USD", Minor: 100, Months: 1}
	}
	check(t, b.data.save(d))
	b.invalidateBills()
	p := getCosts(t, b)
	if p.Summary.Upcoming != 200 || len(p.Bills) != 200 || p.Totals[0].Annual != "2400.00" || len(b.tabs) != 0 || b.probes != 0 {
		t.Fatal("offline fleet totals")
	}
	payload, e := json.Marshal(b.FleetSnapshot())
	check(t, e)
	if bytes.Contains(payload, []byte("Capacity Sentinel")) || bytes.Contains(payload, []byte("2028-02-29")) {
		t.Fatal("billing details in fleet")
	}
	t.Logf("%d offline bills, %d currencies, fleet snapshot %d bytes", len(p.Bills), len(p.Digits), len(payload))
	id := d.Hosts[0].ID
	rev := p.Revisions[id]
	_, e = b.data.store.DB.Exec("PRAGMA query_only=ON")
	check(t, e)
	if b.ClearBill(id, rev) == nil || b.RenewBill(id, rev, "2028-07-01") == nil {
		t.Fatal("silent write loss")
	}
	_, e = b.data.store.DB.Exec("PRAGMA query_only=OFF")
	check(t, e)
	b.Lock()
	check(t, b.Unlock())
	if b.data.Bills[id].Due != "2028-02-29" || len(b.data.Bills) != 200 || getCosts(t, b).Summary.Notice != "" {
		t.Fatal("rollback or duplicate")
	}
}
func TestBillingDayTick(t *testing.T) {
	b, now := testBackend(t)
	*now = time.Date(2028, 2, 28, 23, 59, 25, 0, time.UTC)
	b.last = *now
	id := addLocalProfile(t, b)
	initialBill(t, b, id, `{"Due":"2028-02-29","Zone":"UTC"}`)
	p := getCosts(t, b)
	check(t, b.DismissDue(p.Summary.Notice))
	*now = now.Add(time.Minute)
	b.refreshBills(*now, false)
	if b.data.Bills[id].Stage != 5 || b.billing.summary.Notice == "" || !b.last.Equal(now.Add(-time.Minute)) {
		t.Fatal("cross day or idle touch")
	}
	if len(b.tabs) != 0 || b.probes != 0 {
		t.Fatal("unexpected network work")
	}
}
