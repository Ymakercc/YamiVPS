package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	route "github.com/Ymakercc/YamiVPS/internal/ssh"
	"golang.org/x/crypto/ssh"
)

const portablePhrase = "fixture phrase 口令"

func portableFixture(t *testing.T, file string) *Backend {
	t.Helper()
	b, _ := testBackend(t)
	b.portable = portableHooks{ask: func(context.Context, bool, bool) ([]byte, error) { return []byte(portablePhrase), nil },
		save: func() (string, error) { return file, nil }, open: func() (string, error) { return file, nil }}
	return b
}
func saveManaged(t *testing.T, b *Backend, p ManagedProfile) string {
	t.Helper()
	if p.Port == 0 {
		p.Port = 22
	}
	if p.Method == "" {
		p.Method = "password"
	}
	id, e := (&Management{b: b}).Save(p)
	check(t, e)
	return id
}
func hostKeyLine(t *testing.T) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(mockKey(t).PublicKey())))
}

// Moving to another computer: everything arrives, nothing is trusted, and a
// second import adds nothing.
func TestPortableMove(t *testing.T) {
	file := filepath.Join(t.TempDir(), "move.yvx")
	from := portableFixture(t, file)
	pinned := saveManaged(t, from, ManagedProfile{Name: "SentinelName", Group: "生产", Address: "sentinel.example.invalid", User: "viewer"})
	saveManaged(t, from, ManagedProfile{Address: "192.0.2.9", User: "root"})
	key := hostKeyLine(t)
	from.data.Managed[0].Pin = key
	host := addLocalProfile(t, from)
	initialBill(t, from, host, `{"Due":"2028-02-29","Zone":"Asia/Shanghai","Provider":"P","Region":"","Route":"","Currency":"USD","Amount":"5.00","Months":1}`)
	rule := Rule{High: 70, Low: 60, Hold: 60, Clear: 60}
	for _, id := range []string{pinned, host} {
		p, e := from.AlertPanel(id, 0, false)
		check(t, e)
		check(t, from.SaveRule(id, "cpu", p.Revision, rule, false))
	}
	name, e := from.ExportPortable()
	check(t, e)
	raw, e := os.ReadFile(file)
	check(t, e)
	if name != "move.yvx" || bytes.Contains(raw, []byte("entinel")) || bytes.Contains(raw, []byte(key[20:])) {
		t.Fatal("plain content")
	}
	if _, e = from.ExportPortable(); e != exists {
		t.Fatal("overwritten", e)
	}

	to := portableFixture(t, file)
	r, e := to.PreviewPortable()
	check(t, e)
	if r.Managed != 2 || r.Hosts != 1 || r.Bills != 1 || r.Same != 0 || len(to.data.Managed) != 0 {
		t.Fatal(r)
	}
	if _, e = to.ImportPortable("other"); e != stale {
		t.Fatal(e)
	}
	if _, e = to.ImportPortable(r.Ticket); e != stale {
		t.Fatal("ticket survived a wrong answer")
	}
	r, e = to.PreviewPortable()
	check(t, e)
	_, e = to.ImportPortable(r.Ticket)
	check(t, e)
	to.Lock()
	check(t, to.Unlock())
	got := to.data.Managed
	if len(got) != 2 || got[0].Pin != "" || got[0].ID == pinned || got[0].Name != "SentinelName" || got[0].Group != "生产" || to.data.Expected[got[0].ID] != key || len(to.data.Expected) != 1 {
		t.Fatal(got)
	}
	h := to.data.Hosts[0]
	if h.Pin != "" || h.ID == host || to.data.Bills[h.ID].Provider != "P" || to.data.Alerts.rule(h.ID, "cpu") != rule || to.data.Alerts.rule(got[0].ID, "cpu") != rule {
		t.Fatal(h)
	}
	r, e = to.PreviewPortable()
	check(t, e)
	if r.Managed+r.Hosts != 0 || r.Same != 3 || r.Different != 0 {
		t.Fatal(r)
	}
	// A different recorded key is reported, and the local one stays.
	to.data.Managed[0].Pin = hostKeyLine(t)
	if r, e = to.PreviewPortable(); e != nil || r.Different != 1 {
		t.Fatal(r, e)
	}
}

func TestPortableRejected(t *testing.T) {
	b := portableFixture(t, "")
	saveManaged(t, b, ManagedProfile{Address: "192.0.2.9", User: "viewer"})
	x := backupOf(b.data.book, true)
	raw, e := sealPortable(x, []byte(portablePhrase))
	check(t, e)
	open := func(change func([]byte) []byte, pass string) error {
		_, e := openPortable(change(bytes.Clone(raw)), []byte(pass))
		return e
	}
	same := func(v []byte) []byte { return v }
	check(t, open(same, portablePhrase))
	if open(same, portablePhrase+" ") != portableBroken {
		t.Fatal("wrong passphrase")
	}
	for _, n := range []int{0, 4, 5, 9, 10, portableHeader, len(raw) - 1} {
		if open(func(v []byte) []byte { v[n] ^= 1; return v }, portablePhrase) != portableBroken {
			t.Fatal("changed byte", n)
		}
	}
	for name, change := range map[string]func([]byte) []byte{
		"short":  func(v []byte) []byte { return v[:portableHeader] },
		"cut":    func(v []byte) []byte { return v[:len(v)-1] },
		"large":  func(v []byte) []byte { return append(v, make([]byte, 4<<20)...) },
		"memory": func(v []byte) []byte { binary.BigEndian.PutUint32(v[5:], 1<<31); return v },
		"weak":   func(v []byte) []byte { binary.BigEndian.PutUint32(v[5:], 8); return v },
		"rounds": func(v []byte) []byte { v[4] = 200; return v },
	} {
		if open(change, portablePhrase) != portableBroken {
			t.Fatal(name)
		}
	}
	bad := x
	bad.Managed = append(append([]managedCopy{}, x.Managed...), x.Managed...)
	raw, e = sealPortable(bad, []byte(portablePhrase))
	check(t, e)
	if open(same, portablePhrase) != portableBroken {
		t.Fatal("duplicate ID")
	}
}

func TestPortableGuards(t *testing.T) {
	file := filepath.Join(t.TempDir(), "x.yvx")
	for name, change := range map[string]func(*Backend){
		"hello":  func(b *Backend) { b.verify = func(context.Context) bool { return false } },
		"remote": func(*Backend) { remoteBuild = "1" },
		"short": func(b *Backend) {
			b.portable.ask = func(context.Context, bool, bool) ([]byte, error) { return []byte("12345678901"), nil }
		},
		"repeat": func(b *Backend) {
			b.portable.ask = func(_ context.Context, again, _ bool) ([]byte, error) {
				if again {
					return []byte("another phrase"), nil
				}
				return []byte(portablePhrase), nil
			}
		},
		"extension": func(b *Backend) { b.portable.save = func() (string, error) { return file + ".txt", nil } },
		"locked": func(b *Backend) {
			b.portable.ask = func(context.Context, bool, bool) ([]byte, error) { b.LockScreen(); return []byte(portablePhrase), nil }
		},
	} {
		saved := remoteBuild
		b := portableFixture(t, file)
		change(b)
		if _, e := b.ExportPortable(); e == nil {
			t.Error(name)
		}
		remoteBuild = saved
		if b.busy {
			t.Error("still busy", name)
		}
		if rows, _ := os.ReadDir(filepath.Dir(file)); len(rows) != 0 {
			t.Fatal("written", name, rows)
		}
	}
}

// The local backup now includes management profiles. A restore brings back a
// removed one and never replaces or removes what is here.
func TestManagedBackup(t *testing.T) {
	b, _ := testBackend(t)
	host := addLocalProfile(t, b)
	plain, e := b.BackupConfig()
	check(t, e)
	x, e := readSnapshot(b.dir, plain)
	check(t, e)
	if x.Version != 1 || x.Managed != nil {
		t.Fatal("older builds can no longer read a plain backup")
	}
	gone := saveManaged(t, b, ManagedProfile{Address: "192.0.2.8", User: "viewer"})
	stays := saveManaged(t, b, ManagedProfile{Address: "192.0.2.9", User: "viewer"})
	b.data.Managed[0].Pin, b.data.Managed[1].Pin = hostKeyLine(t), hostKeyLine(t)
	rule := Rule{High: 70, Low: 60, Hold: 60, Clear: 60}
	setRule := func(id string) {
		p, e := b.AlertPanel(id, 0, false)
		check(t, e)
		check(t, b.SaveRule(id, "cpu", p.Revision, rule, false))
	}
	setRule(gone)
	full, e := b.BackupConfig()
	check(t, e)
	key := b.data.Managed[0].Pin
	check(t, (&Management{b: b}).Remove(gone))
	setRule(stays)
	kept := b.data.Managed[0]
	review, e := b.PreviewRestore(full)
	check(t, e)
	if review.Managed.Managed != 1 || review.Managed.Same != 1 || review.IncludesBills {
		t.Fatal(review)
	}
	check(t, b.RestoreReviewed(full, review.Revision))
	if len(b.data.Managed) != 2 || !reflect.DeepEqual(b.data.Managed[0], kept) || b.data.Managed[1].Pin != "" || b.data.Expected[b.data.Managed[1].ID] != key {
		t.Fatal(b.data.Managed)
	}
	for _, h := range b.data.Managed {
		if b.data.Alerts.rule(h.ID, "cpu") != rule {
			t.Fatal("rule lost")
		}
	}
	if b.index(host) < 0 {
		t.Fatal("monitoring profile lost")
	}
	// A backup without management profiles leaves them alone.
	review, e = b.PreviewRestore(plain)
	check(t, e)
	check(t, b.RestoreReviewed(plain, review.Revision))
	if len(b.data.Managed) != 2 || b.data.Alerts.rule(stays, "cpu") != rule {
		t.Fatal("removed")
	}
}

// A recorded key replaces neither the confirmation nor Windows Hello, and a
// different server is blocked before anyone is asked.
func TestRecordedHostKey(t *testing.T) {
	for _, same := range []bool{true, false} {
		m, f, id := mockManaged(t, "ok", "viewer", "agent")
		balance(t, m.b)
		key := hostKeyLine(t)
		if same {
			key = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(f.key.PublicKey())))
		}
		m.b.data.Expected = map[string]string{id: key}
		asked, hello := 0, f.hello.Load()
		m.confirm = func(ctx context.Context, _ ManagedProfile, fp string, first bool) bool {
			asked++
			return !first && ctx.Value(recordedKey{}) != nil && fp == ssh.FingerprintSHA256(f.key.PublicKey())
		}
		e := m.Connect(id, false)
		if same {
			check(t, e)
			if asked != 1 || f.hello.Load() != hello+1 || m.b.data.Managed[0].Pin != key || len(m.b.data.Expected) != 0 {
				t.Fatal("not confirmed")
			}
		} else if !errors.Is(e, route.ErrHost) || asked != 0 || !m.b.isolated[id] || f.signers.Load() != 0 || m.b.data.Managed[0].Pin != "" {
			t.Fatal("not blocked", e, asked)
		}
		m.Disconnect()
	}
}
