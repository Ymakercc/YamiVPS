//go:build recovery

package main

import (
	"context"
	"golang.org/x/crypto/ssh"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestM86ConflictRetention(t *testing.T) {
	m, f, id := mockManaged(t, "ok", "viewer", "password")
	check(t, m.Connect(id, false))
	b := m.b
	m.Disconnect()
	backup, e := b.BackupConfig()
	check(t, e)
	b.mu.Lock()
	b.quarantine(saved{Profile: b.data.Managed[0].target()})
	b.mu.Unlock()
	before, e := m.Status()
	check(t, e)
	if !before.Hosts[0].Blocked {
		t.Fatal("missing initial quarantine")
	}
	view, e := b.PreviewRestore(backup)
	check(t, e)
	verify := b.verify
	b.verify = func(context.Context) bool { return false }
	if b.RestoreReviewed(backup, view.Revision) == nil || !b.isolated[id] {
		t.Fatal("cancel cleared isolation")
	}
	b.verify = verify
	if b.RestoreReviewed(backup, "invalid") == nil || !b.isolated[id] {
		t.Fatal("invalid revision cleared isolation")
	}
	check(t, b.RestoreReviewed(backup, view.Revision))
	after, e := m.Status()
	check(t, e)
	t.Logf("initial_blocked=true remaining_blocked=%t pin_unchanged=%t new_sessions=%d active_grants=%t", after.Hosts[0].Blocked, after.Hosts[0].Fingerprint == before.Hosts[0].Fingerprint, f.connections.Load()-2, after.Token != "")
	if !after.Hosts[0].Blocked || after.Hosts[0].Fingerprint != before.Hosts[0].Fingerprint || f.connections.Load() != 2 || after.Token != "" {
		t.Error("restore changed unrelated management quarantine")
	}
	if m.Connect(id, false) == nil || f.connections.Load() != 2 {
		t.Fatal("reconnected quarantined identity")
	}
	b.Lock()
	check(t, b.Unlock())
	reopened, e := m.Status()
	check(t, e)
	if len(reopened.Hosts) != 1 || reopened.Hosts[0].Fingerprint != before.Hosts[0].Fingerprint || reopened.Token != "" || f.connections.Load() != 2 {
		t.Fatal("pin or session changed on reopen")
	}
}
func TestM86WorkspaceOrigin(t *testing.T) {
	base := t.TempDir()
	old := currentChannel
	defer func() { currentChannel = old }()
	currentChannel = "1"
	src, e := prepareStableWorkspace(base)
	check(t, e)
	v, e := openVault(src)
	check(t, e)
	p := fixture()
	p.ID = randomID()
	p.Admin = "operator"
	p.AdminKey = "SHA256:" + strings.Repeat("B", 43)
	p.ServiceAccess = "demo.service"
	pin := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(mockKey(t).PublicKey())))
	book := v.book
	book.Hosts = []saved{{Profile: p, Pin: pin}}
	check(t, v.save(book))
	v.close()
	currentChannel = "86"
	dst, e := prepareWorkspace(base, filepath.Join(base, "YamiVPS", "Preview-M86", "Workspace"))
	check(t, e)
	payload, e := os.ReadFile(filepath.Join(src, "workspace.db"))
	check(t, e)
	check(t, os.WriteFile(filepath.Join(dst, "workspace.db"), payload, 0600))
	clear(payload)
	b := &Backend{dir: dst, now: time.Now, verify: func(context.Context) bool { return true }}
	defer b.Lock()
	before := fileSum(t, filepath.Join(dst, "workspace.db"))
	if b.Unlock() != nil {
		if before != fileSum(t, filepath.Join(dst, "workspace.db")) {
			t.Fatal("modified original")
		}
		t.Log("rejected misplaced copy")
		return
	}
	if len(b.data.Hosts) == 0 {
		t.Fatal("unexpected empty replacement")
	}
	row := b.data.Hosts[0]
	t.Logf("copied_profile=true pin_kept=%t allowlist_kept=%t active_sessions=%d", row.Pin != "", row.ServiceAccess != "", len(b.tabs))
	t.Fatal("misplaced workspace was opened")
}
func TestM86Audit(t *testing.T) {
	for _, point := range []string{"pre", "post", "missing"} {
		t.Run(point, func(t *testing.T) {
			a := setupOps(t)
			ticket := a.plan(t, a.one(t, "process"), "term")
			b := a.b
			count := 0
			if point == "pre" {
				b.data.store.Close()
			}
			a.run = func(ctx context.Context, _ *ssh.Client, q opWire) (opReply, error) {
				count++
				if point == "post" {
					b.mu.Lock()
					b.data.store.Close()
					b.mu.Unlock()
				}
				return opReply{}, opUncertain
			}
			result, e := a.Apply(a.id, a.token, ticket)
			if e == nil && result.Code != "unknown" {
				t.Fatal("unexpected outcome")
			}
			if _, e = a.Apply(a.id, a.token, ticket); e == nil {
				t.Fatal("replay")
			}
			locked := b.data == nil
			t.Logf("phase=%s submissions=%d locked=%t replay=0", point, count, locked)
			if point == "pre" && count != 0 || point != "pre" && count != 1 || point != "missing" && !locked {
				t.Fatal("unsafe state")
			}
		})
	}
}
func TestM86Bridge(t *testing.T) {
	for _, entry := range []struct {
		v     any
		names string
	}{
		{(*FileDesk)(nil), "Apply Cancel Propose Recent"},
		{(*ShellDesk)(nil), "Close Focus Open Page Read Resize Send"},
		{(*OpsDesk)(nil), "Apply Cancel Clear Inspect List Logs Recent Review Summary"},
		{(*Management)(nil), "Connect Disconnect Read Remove Save Status"},
	} {
		typ := reflect.TypeOf(entry.v)
		var got []string
		for i := 0; i < typ.NumMethod(); i++ {
			method := typ.Method(i)
			got = append(got, method.Name)
			t.Logf("binding=%s.%s %s", typ, method.Name, method.Type)
		}
		if !slices.Equal(got, strings.Fields(entry.names)) {
			t.Error("unreviewed binding")
		}
	}
}
