package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sshclient "github.com/Ymakercc/YamiVPS/internal/ssh"
)

func inspectionFixture(t *testing.T) (*Backend, *tab, *time.Time) {
	t.Helper()
	b, now := testBackend(t)
	id, err := b.Save(fixture())
	check(t, err)
	b.data.Hosts[0].Pin = "synthetic-pin"
	ctx, stop := context.WithCancel(b.ctx)
	v := &tab{ctx: ctx, stop: stop, connection: 9, saved: b.data.Hosts[0], Summary: Summary{Status: "在线", Token: randomID(), Samples: []Sample{{At: now.UnixMilli()}}}}
	b.tabs[id] = v
	b.active = id
	return b, v, now
}
func facts(now time.Time) string {
	return fmt.Sprintf("no no no\n501 123\n%d %d 13 3\n1 0\nactive\ninactive\nfailed", now.Unix()-300, now.Unix())
}
func TestInspectionNoImplicitRequest(t *testing.T) {
	b, v, now := inspectionFixture(t)
	called := 0
	read := func(ctx context.Context, h saved) (string, error) {
		called++
		if h.User != "audit" || h.ID != v.ID {
			t.Fatal("wrong identity")
		}
		if end, ok := ctx.Deadline(); !ok || time.Until(end) > 30*time.Second {
			t.Fatal("deadline")
		}
		return facts(*now), nil
	}
	reject := func(id, token, nonce string) {
		t.Helper()
		if _, e := b.runInspection(id, token, nonce, read); e == nil || called != 0 {
			t.Fatal("dispatched")
		}
	}
	p, e := b.PreviewInspection(v.ID, v.Token)
	check(t, e)
	if p.Saved != nil {
		t.Fatal("unexpected history")
	}
	reject(v.ID, v.Token, "")
	reject(v.ID, randomID(), p.Nonce)
	reject(randomID(), v.Token, p.Nonce)
	v.connection++
	reject(v.ID, v.Token, p.Nonce)
	v.connection--
	v.Samples[0].At -= 11000
	reject(v.ID, v.Token, p.Nonce)
	v.Samples[0].At = now.UnixMilli()
	*now = now.Add(2 * time.Minute)
	v.Samples[0].At = now.UnixMilli()
	reject(v.ID, v.Token, p.Nonce)
	p, e = b.PreviewInspection(v.ID, v.Token)
	check(t, e)
	b.probes = 2
	reject(v.ID, v.Token, p.Nonce)
	b.probes = 0
	reject(v.ID, v.Token, p.Nonce)
	p, e = b.PreviewInspection(v.ID, v.Token)
	check(t, e)
	if e = b.RetainInspection(v.ID, v.Token, p.Nonce, true); e == nil {
		t.Fatal("saved no report")
	}
	r, e := b.runInspection(v.ID, v.Token, p.Nonce, read)
	check(t, e)
	if _, e = b.runInspection(v.ID, v.Token, p.Nonce, read); e == nil || called != 1 || len(b.data.Inspections) != 0 {
		t.Fatal("replay or automatic retention")
	}
	if !strings.Contains(r.Rows[3].Detail, "已截断") || r.Rows[4].Status != needsReview || r.Rows[6].Status != needsReview {
		t.Fatal(r)
	}
	for _, s := range []string{"123", v.User, v.Address, v.Name, v.Identity, "active", "no no", v.Token, v.ID} {
		if strings.Contains(r.Redacted, s) {
			t.Fatal("identity leaked")
		}
	}
	dump, _ := json.Marshal(b.State())
	if strings.Contains(string(dump), "501 123") {
		t.Fatal("snapshot leakage")
	}
}
func TestInspectionRevocation(t *testing.T) {
	for _, which := range []string{"cancel", "switch", "lock", "disconnect", "idle"} {
		t.Run(which, func(t *testing.T) {
			b, v, now := inspectionFixture(t)
			token := v.Token
			p, e := b.PreviewInspection(v.ID, token)
			check(t, e)
			dispatched := make(chan struct{})
			done := make(chan error, 1)
			raw := facts(*now)
			go func() {
				_, e := b.runInspection(v.ID, token, p.Nonce, func(ctx context.Context, h saved) (string, error) {
					close(dispatched)
					<-ctx.Done()
					return raw, nil
				})
				done <- e
			}()
			select {
			case <-dispatched:
			case <-time.After(time.Second):
				t.Fatal("did not start")
			}
			switch which {
			case "cancel":
				b.CancelInspection(v.ID, token, p.Nonce)
			case "switch":
				check(t, b.EnterFleet(v.ID, token))
			case "disconnect":
				check(t, b.Disconnect(v.ID))
			case "lock":
				b.Lock()
			case "idle":
				*now = now.Add(time.Hour)
				b.State()
			}
			select {
			case e := <-done:
				if e == nil || b.probes != 0 || v.inspection != nil || b.RetainInspection(v.ID, token, p.Nonce, true) == nil {
					t.Fatal("late result accepted")
				}
			case <-time.After(time.Second):
				t.Fatal("not cancelled")
			}
		})
	}
}
func TestInspectionRetention(t *testing.T) {
	b, v, now := inspectionFixture(t)
	p, e := b.PreviewInspection(v.ID, v.Token)
	check(t, e)
	_, e = b.runInspection(v.ID, v.Token, p.Nonce, func(context.Context, saved) (string, error) { return facts(*now), nil })
	check(t, e)
	check(t, b.RetainInspection(v.ID, v.Token, p.Nonce, true))
	before := b.data.Inspections[v.ID]
	snap := snapshotOf(b.data.book)
	dump, _ := json.Marshal(snap)
	if strings.Contains(string(dump), "Inspections") || strings.Contains(string(dump), "KeyDates") {
		t.Fatal("backup leakage")
	}
	restored, e := snap.restore(b.data.book)
	check(t, e)
	if restored.Inspections != nil || restored.KeyDates != nil {
		t.Fatal("restored baseline")
	}
	b.Lock()
	raw, e := os.ReadFile(filepath.Join(b.dir, "workspace.db"))
	check(t, e)
	for _, x := range []string{"501 123", "Inspections", before.Signature, v.Identity} {
		if strings.Contains(string(raw), x) {
			t.Fatal("plaintext")
		}
	}
	check(t, b.Unlock())
	if r := b.data.Inspections[v.ID]; r != before || r.Days != 0 {
		t.Fatal("lost baseline")
	}
	p2 := v.Profile
	p2.Address = "another.example.invalid"
	_, e = b.Save(p2)
	check(t, e)
	if len(b.data.Inspections) > 0 {
		t.Fatal("baseline followed changed host")
	}
	check(t, b.Remove(v.ID))
	if len(b.data.KeyDates) > 0 {
		t.Fatal("orphan date")
	}
}
func TestInspectionLimitAndHostConflict(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	output := inspectionLimit{&limited{n: 4097}, cancel}
	_, _ = output.Write(make([]byte, 4096))
	if ctx.Err() != nil {
		t.Fatal("early stop")
	}
	_, _ = output.Write(make([]byte, 65536))
	if ctx.Err() == nil || output.buf.Len() != 4097 {
		t.Fatal("unbounded read")
	}
	b, v, _ := inspectionFixture(t)
	p, err := b.PreviewInspection(v.ID, v.Token)
	check(t, err)
	_, err = b.runInspection(v.ID, v.Token, p.Nonce, func(context.Context, saved) (string, error) { return "", sshclient.ErrHost })
	if err != sshclient.ErrHost || !b.isolated[v.ID] || len(b.tabs) > 0 {
		t.Fatal("host conflict not isolated")
	}
}
func TestInspectionOverwriteDeleteAndLegacyDate(t *testing.T) {
	b, v, now := inspectionFixture(t)
	b.data.KeyDates = nil
	for i := 0; i < 2; i++ {
		p, err := b.PreviewInspection(v.ID, v.Token)
		check(t, err)
		if (p.Saved != nil) != (i == 1) {
			t.Fatal("baseline")
		}
		raw := strings.Replace(facts(*now), "501 123", fmt.Sprintf("400 %d", i), 1)
		r, err := b.runInspection(v.ID, v.Token, p.Nonce, func(context.Context, saved) (string, error) { return raw, nil })
		check(t, err)
		if r.Rows[1].Status != uncertain || i == 1 && !strings.Contains(r.Rows[3].Previous, "0 条认证失败") {
			t.Fatal(r)
		}
		check(t, b.RetainInspection(v.ID, v.Token, p.Nonce, true))
		if i == 1 {
			check(t, b.RetainInspection(v.ID, v.Token, p.Nonce, false))
			if len(b.data.Inspections) != 0 {
				t.Fatal("delete failed")
			}
		}
	}
}
func TestInspectionEvidence(t *testing.T) {
	b, v, now := inspectionFixture(t)
	old := inspectionRecord{Version: inspectionVersion, Signature: "s", At: now.UnixMilli(), Uses: 1, Days: 179}
	copy(old.Facts[:], strings.Split(facts(*now), "\n"))
	if !old.valid() {
		t.Fatal("invalid fixture")
	}
	r := old
	r.Days = -1
	r.Uses = 2
	r.Facts = [7]string{"branch", "?", fmt.Sprintf("%d %d 1 1", now.Unix()-86401, now.Unix()), "-", "-", "-", "-"}
	diff := r.report(&old)
	if diff.ComparedTo == 0 || diff.Rows[0].Status != needsReview || diff.Rows[5].Status != unsupported {
		t.Fatal(diff)
	}
	for _, i := range []int{1, 2, 3, 4, 5, 6} {
		if diff.Rows[i].Change != "证据减少" || diff.Rows[i].Status == meetsRule {
			t.Fatal(diff.Rows[i])
		}
	}
	r = old
	r.Days = 180
	r.Facts[1] = "400 0"
	if d := r.report(&old); d.Rows[1].Status != needsReview || d.Rows[3].Change != "范围变化" || d.Rows[3].Status != uncertain {
		t.Fatal(d)
	}
	r.Signature = "other"
	if r.report(&old).ComparedTo != 0 {
		t.Fatal("compared different binding")
	}
	r = old
	r.Version++
	if r.report(&old).ComparedTo != 0 {
		t.Fatal("compared different rules")
	}
	for i, s := range []string{"yes yes no\r", "500 501", "100 200 0 1", "1 2 private", "malicious", "failed\n", "active\x00"} {
		r := old
		r.Facts[i] = s
		if r.valid() {
			t.Fatal("invalid data accepted")
		}
	}
	for _, bad := range []string{"raw login", facts(*now) + "\nsecret", strings.Repeat("x", 128<<10)} {
		p, e := b.PreviewInspection(v.ID, v.Token)
		check(t, e)
		out, e := b.runInspection(v.ID, v.Token, p.Nonce, func(context.Context, saved) (string, error) { return bad, nil })
		if e == nil || out.Rows != nil || b.RetainInspection(v.ID, v.Token, p.Nonce, true) == nil {
			t.Fatal("bad response retained")
		}
	}
}
