package main

import (
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func migrationPair(t *testing.T) (*Backend, *Backend, *time.Time) {
	t.Helper()
	old := currentChannel
	currentChannel = "1"
	t.Cleanup(func() { currentChannel = old })
	base := t.TempDir()
	root := filepath.Join(base, "YamiVPS")
	_, err := prepareStableWorkspace(base)
	check(t, err)
	now := time.Now()
	makeBackend := func(dir string) *Backend {
		b := &Backend{dir: filepath.Join(root, dir), now: func() time.Time { return now }, verify: func(context.Context) bool { return true }}
		t.Cleanup(b.Lock)
		check(t, b.Unlock())
		return b
	}
	src := makeBackend("Desktop-M6")
	h := fixture()
	h.SOCKS = true
	h.ProxyPort = 1080
	id, err := src.Save(h)
	check(t, err)
	initialBill(t, src, id, `{"Due":"2030-01-01","Zone":"UTC","Amount":"31.95","Currency":"USD","Months":1}`)
	d := src.data.book
	d.Hosts[0].Pin = "old trust"
	d.Hosts[0].ServiceAccess = "demo.service"
	d.Alerts.Notify = true
	d.KeyDates = map[string]int64{h.Identity: 123}
	d.Shortcuts = []Shortcut{{ID: randomID(), Host: id, Kind: "journal", Name: "logs", Lines: 20}}
	check(t, src.data.save(d))
	return src, makeBackend(filepath.Join("Stable", "Workspace")), &now
}
func fileSum(t *testing.T, p string) [32]byte {
	raw, e := os.ReadFile(p)
	check(t, e)
	return sha256.Sum256(raw)
}
func TestM6Migrate(t *testing.T) {
	for _, include := range []bool{false, true} {
		src, b, _ := migrationPair(t)
		if !b.HasM6() {
			t.Fatal("missing M6")
		}
		if _, e := b.PreviewM6(); e == nil {
			t.Fatal("open source")
		}
		bills := src.data.Bills
		src.Lock()
		before := fileSum(t, b.m6Source())
		r, e := b.PreviewM6()
		check(t, e)
		if r.Hosts != 1 || r.Commands != 1 || r.Bills != 1 {
			t.Fatal("counts")
		}
		check(t, b.ImportM6(r.Ticket, include))
		if b.ImportM6(r.Ticket, include) == nil {
			t.Fatal("replayed")
		}
		b.Lock()
		check(t, b.Unlock())
		d := b.data.book
		if len(d.Hosts) != 1 || d.Hosts[0].Pin != "" || d.Hosts[0].ServiceAccess != "" || !d.Hosts[0].SOCKS || d.Hosts[0].ProxyPort != 1080 || len(d.Shortcuts) != 1 || !d.Shortcuts[0].Disabled || d.Alerts.Notify || len(d.KeyDates) > 0 || len(b.tabs) != 0 || len(d.Bills) > 0 != include || include && !reflect.DeepEqual(d.Bills, bills) {
			t.Fatal("unsafe or incomplete import")
		}
		if _, e := b.PreviewM6(); e == nil || fileSum(t, b.m6Source()) != before {
			t.Fatal("target or source changed")
		}
	}
}
func TestM6MigrationGuards(t *testing.T) {
	src, b, now := migrationPair(t)
	src.Lock()
	before := fileSum(t, b.m6Source())
	b.verify = func(context.Context) bool { return false }
	if _, e := b.PreviewM6(); e != denied {
		t.Fatal("Hello cancel")
	}
	b.verify = func(context.Context) bool { return true }
	for _, mode := range []string{"cancel", "expired", "lock", "target", "sidecar", "source"} {
		r, e := b.PreviewM6()
		check(t, e)
		switch mode {
		case "cancel":
			b.CancelM6()
		case "expired":
			*now = now.Add(121 * time.Second)
		case "lock":
			b.Lock()
			check(t, b.Unlock())
		case "target":
			check(t, b.audit("", "解锁", "通过"))
		case "sidecar":
			check(t, os.WriteFile(b.m6Source()+"-wal", []byte{0}, 0600))
		case "source":
			check(t, src.Unlock())
			src.Lock()
		}
		target := bookDigest(b.data.book)
		if b.ImportM6(r.Ticket, false) == nil || bookDigest(b.data.book) != target {
			t.Fatal(mode)
		}
		if mode == "sidecar" {
			check(t, os.Remove(b.m6Source()+"-wal"))
		}
		if mode != "source" && fileSum(t, b.m6Source()) != before {
			t.Fatal("source changed")
		}
	}
}
func TestM6Malformed(t *testing.T) {
	src, b, _ := migrationPair(t)
	d := src.data.book
	src.Lock()
	v, e := openVault(filepath.Dir(b.m6Source()))
	check(t, e)
	check(t, v.store.Save(map[string]any{"unknown": true}))
	v.close()
	if _, e = b.PreviewM6(); e == nil {
		t.Fatal("unknown schema")
	}
	for _, mode := range []string{"host", "command", "ref", "limit", "bill"} {
		x := d
		switch mode {
		case "host":
			x.Hosts = append(x.Hosts, x.Hosts[0])
		case "command":
			x.Shortcuts = append(x.Shortcuts, x.Shortcuts[0])
		case "ref":
			x.Shortcuts = []Shortcut{{ID: randomID(), Host: randomID()}}
		case "limit":
			x.Hosts = make([]saved, 201)
		case "bill":
			x.Bills = map[string]billRecord{randomID(): {}}
		}
		if _, e = importable(x, false); e == nil {
			t.Fatal(mode)
		}
	}
}

func TestM6AtomicImportFailure(t *testing.T) {
	src, b, _ := migrationPair(t)
	src.Lock()
	srcDigest := fileSum(t, b.m6Source())
	r, err := b.PreviewM6()
	check(t, err)
	_, err = b.data.store.DB.Exec("PRAGMA query_only=ON")
	check(t, err)
	if b.ImportM6(r.Ticket, true) == nil || b.data != nil {
		t.Fatal("read-only target should fail closed")
	}
	check(t, b.Unlock())
	if len(b.data.Hosts) > 0 || len(b.data.Bills) > 0 || fileSum(t, b.m6Source()) != srcDigest {
		t.Fatal("published partial import")
	}
	entries, err := os.ReadDir(b.dir)
	check(t, err)
	for _, entry := range entries {
		if entry.IsDir() {
			t.Fatal("leftover staging directory")
		}
	}
}
func TestM6SourceLinksAndCorruption(t *testing.T) {
	src, b, _ := migrationPair(t)
	src.Lock()
	file := b.m6Source()
	link := filepath.Join(filepath.Dir(file), "link")
	check(t, os.Link(file, link))
	if _, err := b.PreviewM6(); err == nil {
		t.Fatal("source hardlink accepted")
	}
	check(t, os.Remove(link))
	v, err := openVault(filepath.Dir(file))
	check(t, err)
	_, err = v.store.DB.Exec("UPDATE workspace SET wrapped=x'00'")
	check(t, err)
	v.close()
	before := fileSum(t, file)
	if _, err = b.PreviewM6(); err == nil || fileSum(t, file) != before {
		t.Fatal("bad DPAPI key accepted or repaired")
	}
}
