package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"
)

func TestHistoryAvailabilityAndGaps(t *testing.T) {
	p := PerformanceView{To: hourMS}
	var items []historyBucket
	for i, k := range []string{hOnline, hDown, hLocked, hMissing} {
		a := []int64{0, 36, 45, 55, 60}
		s := HistorySpan{a[i] * minuteMS, a[i+1] * minuteMS, k, false}
		items = append(items, interval(s, Sample{CPU: 12}))
	}
	p.calculate(items, hMissing)
	if p.Coverage != 75 || p.Availability != 80 || p.Lost != 9*minuteMS || len(p.Gaps) != 3 || p.Gaps[0].Recovered {
		t.Fatal(p)
	}
	empty := PerformanceView{To: hourMS}
	empty.calculate(nil, hMissing)
	if empty.Availability != -1 || empty.Coverage != 0 {
		t.Fatal(empty)
	}
	var peak historyBucket
	for n, v := range []float64{10, 85, 20} {
		at := int64(n) * minuteMS
		if !peak.merge(interval(HistorySpan{at, at + minuteMS, hOnline, false}, Sample{At: at, CPU: v})) {
			t.Fatal("merge")
		}
	}
	p = PerformanceView{To: 3 * minuteMS}
	p.calculate([]historyBucket{peak}, hMissing)
	if p.Peaks[0] != 85 || p.PeakTimes[0] != minuteMS || p.Points[0].Mean[0] != 115.0/3 {
		t.Fatal(p)
	}
}
func TestHistoryDisk(t *testing.T) {
	const gib = 1 << 20
	var x []historyBucket
	for i, used := range []float64{20, 22, 24} {
		at := int64(i+100) * dayMS
		x = append(x, interval(HistorySpan{at, at + dayMS, hOnline, false}, Sample{Size: 40 * gib, DiskAt: at + dayMS - 1, Disk: 100 * used / 40}))
	}
	v := estimateDisk(x, 103*dayMS)
	if v == nil || v.Days != 3 || v.Daily != 2*gib || v.DaysLeft != 8 {
		t.Fatal(v)
	}
	x[1].Capacity++
	if estimateDisk(x, 103*dayMS) != nil {
		t.Fatal("resized")
	}
	x[1].Capacity--
	x[1].Metrics[2].Weight = dayMS / 2
	if estimateDisk(x, 103*dayMS) != nil {
		t.Fatal("sparse")
	}
	x[1].Metrics[2].Weight = dayMS
	x[2].Used = 15 * gib
	if estimateDisk(x, 103*dayMS) != nil {
		t.Fatal("shrinking")
	}
}
func historyHost(t *testing.T) (*Backend, string, *time.Time) {
	b, now := testBackend(t)
	id, e := b.Save(fixture())
	check(t, e)
	*now = now.Truncate(time.Minute).Add(time.Minute)
	return b, id, now
}
func historyView(t *testing.T, b *Backend, id string, hours int) PerformanceView {
	t.Helper()
	view, e := b.PerformanceHistory(id, hours, 0)
	check(t, e)
	if view.Problem != "" {
		t.Fatal(view.Problem)
	}
	return view
}
func feedHistory(t *testing.T, b *Backend, id string, now *time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := 0; i <= 20; i++ {
		a := Sample{At: now.UnixMilli(), CPU: float64(i), Disk: 55, Memory: 10, Size: 42, DiskAt: now.UnixMilli(), System: "private-test-system"}
		b.recordHistory(id, hOnline, a.At, a)
		if i == 2 {
			b.historyEvent(Incident{Host: id, Rule: "cpu", Action: "触发", Changed: a.At, Level: 2, Object: "private-object", Evidence: "private-evidence"})
		}
		if i < 20 {
			*now = now.Add(3 * time.Second)
		}
	}
}
func TestHistoryLifecycle(t *testing.T) {
	b, id, now := historyHost(t)
	feedHistory(t, b, id, now)
	v := historyView(t, b, id, 1)
	if v.Online != minuteMS || v.Days != 0 {
		t.Fatal("in memory", v.Online)
	}
	if files, _ := filepath.Glob(filepath.Join(b.dir, "metrics*")); len(files) > 0 {
		t.Fatal("created before opt-in")
	}
	if b.ChangeHistory(id, "invalid", "policy", 7) == nil || b.ChangeHistory(id, v.Revision, "policy", 5) == nil {
		t.Fatal("forged")
	}
	check(t, b.ChangeHistory(id, v.Revision, "policy", 7))
	if b.ChangeHistory(id, v.Revision, "all", 7) == nil {
		t.Fatal("stale change")
	}
	feedHistory(t, b, id, now)
	v = historyView(t, b, id, 24)
	// Both in-memory markers are still visible; only the post-consent marker survives lock.
	if v.Online != minuteMS || len(v.Marks) != 2 {
		t.Fatal("unexpected history", v.Online, v.Marks)
	}
	path := historyPath(b.dir, b.data.Performance.File)
	stream := b.data.Performance.Streams[id]
	backup, _ := json.Marshal(snapshotOf(b.data.book))
	if bytes.Contains(backup, []byte(stream)) {
		t.Fatal("backup")
	}
	b.Lock()
	if _, e := b.PerformanceHistory(id, 1, 0); e == nil {
		t.Fatal("read while locked")
	}
	b.histIO.Lock()
	b.histIO.Unlock()
	raw, e := os.ReadFile(path)
	check(t, e)
	for _, s := range []string{id, fixture().Address, fixture().Identity, "private-", "Metrics", "Spans", "在线"} {
		if bytes.Contains(raw, []byte(s)) {
			t.Fatal("plaintext", s)
		}
	}
	check(t, b.Unlock())
	for _, h := range []int{1, 24, 168, 720} {
		v = historyView(t, b, id, h)
		if v.Online != minuteMS || v.Peaks[0] != 19 || len(v.Marks) != 1 {
			t.Fatal("window", h, v.Online, v.Peaks, len(v.Marks))
		}
	}
	check(t, b.ChangeHistory(id, v.Revision, "one", 7))
	if v = historyView(t, b, id, 24); v.Online != 0 || len(v.Marks) != 0 {
		t.Fatal("cleared")
	}
	if stream == b.data.Performance.Streams[id] {
		t.Fatal("stream reused")
	}
	check(t, b.ChangeHistory(id, v.Revision, "policy", 0))
	if v = historyView(t, b, id, 1); v.Days != 0 {
		t.Fatal("policy")
	}
}
func TestHistoryTamper(t *testing.T) {
	b, id, now := historyHost(t)
	check(t, b.ChangeHistory(id, b.historyRevision(id), "policy", 7))
	feedHistory(t, b, id, now)
	v := historyView(t, b, id, 24)
	p := b.data.Performance
	b.Lock()
	b.histIO.Lock()
	db, e := openHistory(context.Background(), b.dir, p.File, false)
	check(t, e)
	_, e = db.db.Exec("UPDATE series SET t=t-60000 WHERE step=60000")
	check(t, e)
	db.db.Close()
	b.histIO.Unlock()
	check(t, b.Unlock())
	v, e = b.PerformanceHistory(id, 24, 0)
	check(t, e)
	if v.Problem != historyBroken || v.Online != 0 {
		t.Fatal("unauthenticated row", v.Problem)
	}
	file := historyPath(b.dir, p.File)
	b.Lock()
	check(t, b.Unlock())
	v, e = b.PerformanceHistory(id, 24, 0)
	check(t, e)
	if v.Problem != historyBroken {
		t.Fatal("quarantine cleared on unlock")
	}
	before, e := os.ReadFile(file)
	check(t, e)
	check(t, b.ChangeHistory(id, v.Revision, "rebuild", 7))
	after, e := os.ReadFile(file)
	check(t, e)
	if !bytes.Equal(before, after) || b.data.Performance.File == p.File {
		t.Fatal("overwrote damaged copy")
	}
	v = historyView(t, b, id, 24)
	if len(v.Points) != 0 {
		t.Fatal("old data")
	}
}
func TestHistoryIdentityAndIsolation(t *testing.T) {
	b, id, now := historyHost(t)
	other := fixture()
	other.Address = "second.example.invalid"
	second, e := b.Save(other)
	check(t, e)
	check(t, b.ChangeHistory(id, b.historyRevision(id), "policy", 30))
	feedHistory(t, b, id, now)
	feedHistory(t, b, second, now)
	a := historyView(t, b, id, 24)
	old := b.data.Performance.Streams[second]
	if b.ChangeHistory(second, a.Revision, "all", 30) == nil {
		t.Fatal("target mix")
	}
	check(t, b.ChangeHistory(id, a.Revision, "one", 30))
	if historyView(t, b, id, 24).Online != 0 || historyView(t, b, second, 24).Online != minuteMS {
		t.Fatal("wrong target")
	}
	h := b.data.Hosts[1].Profile
	h.Name = "another-name"
	_, e = b.Save(h)
	check(t, e)
	if b.data.Performance.Streams[second] != old {
		t.Fatal("rename rotated")
	}
	h.SOCKS = true
	h.ProxyPort = 1080
	_, e = b.Save(h)
	check(t, e)
	if historyView(t, b, second, 24).Online != 0 || old == b.data.Performance.Streams[second] {
		t.Fatal("old route")
	}
	check(t, b.Remove(id))
	if _, e = b.PerformanceHistory(id, 1, 0); e == nil {
		t.Fatal("deleted host visible")
	}
	v := historyView(t, b, second, 24)
	check(t, b.ChangeHistory(second, v.Revision, "all", 30))
	if historyView(t, b, second, 24).Online != 0 {
		t.Fatal("clear all")
	}
}
func TestHistoryExpiryBudgetAndAAD(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := randomID()
	p := historyPolicy{File: randomID(), Days: 30, Streams: map[string]string{randomID(): s}}
	db, e := openHistory(ctx, dir, p.File, true)
	check(t, e)
	defer db.db.Close()
	now := int64(20000) * dayMS
	for _, age := range []int64{8 * dayMS, 2 * dayMS, hourMS} {
		at := now - age
		check(t, db.write(ctx, historyBatch{stream: s, bucket: interval(HistorySpan{at, at + minuteMS, hOnline, false}, Sample{At: at, CPU: 41})}))
	}
	_, e = db.prune(ctx, p, now)
	check(t, e)
	count := func(step int64) int {
		var n int
		check(t, db.db.QueryRow("SELECT count(*) FROM series WHERE step=?", step).Scan(&n))
		return n
	}
	if count(minuteMS) != 1 || count(15*minuteMS) != 2 || count(hourMS) != 3 {
		t.Fatal("retention")
	}
	p.Days = 1
	_, e = db.prune(ctx, p, now)
	check(t, e)
	if count(hourMS) != 1 {
		t.Fatal("shorten")
	}
	var raw []byte
	check(t, db.db.QueryRow("SELECT body FROM series WHERE step=?", minuteMS).Scan(&raw))
	if _, e = db.decode(randomID(), minuteMS, now-hourMS, raw); e == nil {
		t.Fatal("cross series swap")
	}
	if _, e = db.decode(s, hourMS, now-hourMS, raw); e == nil {
		t.Fatal("cross level swap")
	}
	for i := 1; i < 55; i++ {
		at := now - hourMS + int64(i)*minuteMS
		check(t, db.write(ctx, historyBatch{stream: s, bucket: interval(HistorySpan{at, at + minuteMS, hOnline, false}, Sample{At: at, CPU: 20})}))
	}
	var pages int
	check(t, db.db.QueryRow("PRAGMA page_count").Scan(&pages))
	trimmed, e := db.pruneTo(ctx, p, now, pages-1)
	check(t, e)
	if !trimmed || count(minuteMS) != 0 {
		t.Fatal("budget not enforced")
	}
}
func TestHistoryCancelledCleanup(t *testing.T) {
	b, id, now := historyHost(t)
	check(t, b.ChangeHistory(id, b.historyRevision(id), "policy", 1))
	feedHistory(t, b, id, now)
	historyView(t, b, id, 24)
	old := b.data.Performance.Streams[id]
	b.Lock()
	b.histIO.Lock()
	b.histIO.Unlock()
	check(t, b.Unlock())
	check(t, b.ChangeHistory(id, b.historyRevision(id), "one", 1))
	b.Lock()
	check(t, b.Unlock())
	if historyView(t, b, id, 24).Online != 0 {
		t.Fatal("retired data visible")
	}
	path := b.data.Performance.File
	b.Lock()
	b.histIO.Lock()
	defer b.histIO.Unlock()
	db, e := openHistory(context.Background(), b.dir, path, false)
	check(t, e)
	defer db.db.Close()
	var n int
	check(t, db.db.QueryRow("SELECT count(*) FROM series WHERE s=?", old).Scan(&n))
	if n != 0 {
		t.Fatal("cleanup not resumed")
	}
}
func TestHistoryLostAndManual(t *testing.T) {
	b, id, now := historyHost(t)
	check(t, b.ChangeHistory(id, b.historyRevision(id), "policy", 7))
	add := func(state string, sec int) {
		b.mu.Lock()
		defer b.mu.Unlock()
		*now = now.Add(time.Duration(sec) * time.Second)
		b.recordHistory(id, state, now.UnixMilli(), Sample{At: now.UnixMilli(), CPU: 1})
	}
	add(hOnline, 0)
	add(hDown, 3)
	add(hOnline, 15)
	add(hManual, 3)
	add(hOnline, 30)
	add(hStopped, 3)
	report := historyView(t, b, id, 1)
	if report.Online != 9000 || report.Lost != 15000 {
		t.Fatal(report.Online, report.Lost)
	}
	b.Lock()
	check(t, b.Unlock())
	report = historyView(t, b, id, 24)
	if report.Online != 9000 || report.Lost != 15000 || len(report.Gaps) != 3 || !report.Gaps[1].Recovered || report.Gaps[2].State != hManual {
		t.Fatal(report.Gaps)
	}
}
func TestHistoryMissingAndPaths(t *testing.T) {
	b, id, now := historyHost(t)
	check(t, b.ChangeHistory(id, b.historyRevision(id), "policy", 1))
	feedHistory(t, b, id, now)
	historyView(t, b, id, 24)
	path := historyPath(b.dir, b.data.Performance.File)
	b.Lock()
	b.histIO.Lock()
	b.histIO.Unlock()
	check(t, os.Rename(path, path+".original"))
	check(t, b.Unlock())
	v, e := b.PerformanceHistory(id, 1, 0)
	check(t, e)
	if v.Problem != historyBroken || b.State().Locked {
		t.Fatal("missing history affected main vault")
	}
	if _, e = os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("silently replaced")
	}
	if _, e = openHistory(context.Background(), b.dir, "../../trial", true); e == nil {
		t.Fatal("path accepted")
	}
	file := randomID()
	if e = os.Link(path+".original", historyPath(b.dir, file)); e == nil {
		if _, e = openHistory(context.Background(), b.dir, file, false); !errors.Is(e, fileops.ErrUnsafePath) {
			t.Fatal("hard link")
		}
	}
}
func TestHistoryLockAndStaleness(t *testing.T) {
	b, id, now := historyHost(t)
	check(t, b.ChangeHistory(id, b.historyRevision(id), "policy", 1))
	feedHistory(t, b, id, now)
	historyView(t, b, id, 24)
	ctx, cancel := context.WithCancel(b.ctx)
	b.tabs[id] = &tab{ctx: ctx, stop: cancel, saved: b.data.Hosts[0]}
	b.Lock()
	*now = now.Add(10 * time.Minute)
	check(t, b.Unlock())
	v := historyView(t, b, id, 24)
	if v.Lost != 0 || v.Gaps[len(v.Gaps)-1].State != hLocked {
		t.Fatal(v.Gaps)
	}
	b.mu.Lock()
	b.recordHistory(id, hOnline, now.UnixMilli(), Sample{At: now.UnixMilli()})
	*now = now.Add(20 * time.Second)
	b.recordHistory(id, hOnline, now.UnixMilli(), Sample{At: now.UnixMilli()})
	b.mu.Unlock()
	v = historyView(t, b, id, 1)
	if v.Gaps[len(v.Gaps)-1].State != hStale || v.Online != minuteMS {
		t.Fatal(v.Gaps)
	}
}
func TestHistoryBackpressure(t *testing.T) {
	b, id, now := historyHost(t)
	b.histIO.Lock()
	defer b.histIO.Unlock()
	check(t, b.ChangeHistory(id, b.historyRevision(id), "policy", 1))
	for n := 0; n < 257; n++ {
		tr := b.track(id)
		tr.partial = interval(HistorySpan{now.UnixMilli(), now.UnixMilli() + 1, hOnline, false}, Sample{})
		b.dispatchHistory(id, tr)
	}
	if !strings.Contains(b.hist.problem, "拥塞") {
		t.Fatal(b.hist.problem)
	}
	begin := time.Now()
	b.Lock()
	if time.Since(begin) > time.Second {
		t.Fatal("lock delayed by history")
	}
}
