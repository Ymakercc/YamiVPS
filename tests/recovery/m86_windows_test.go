//go:build recovery

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
	"unsafe"
)

func usage86(t *testing.T) (uint64, uint64) {
	var c struct {
		Size, Faults uint32
		Values       [9]uintptr
	}
	c.Size = uint32(unsafe.Sizeof(c))
	ok, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo").Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&c)), uintptr(c.Size))
	if ok == 0 || c.Values[8] == 0 {
		t.Fatal("no private bytes")
	}
	_, _, h := sessionMetrics()
	return uint64(c.Values[8]), h
}

func TestM86Resource(t *testing.T) {
	m, f, id := mockManaged(t, "ok", "viewer", "password")
	accept := false
	m.b.verify = func(context.Context) bool { return accept }
	g0 := runtime.NumGoroutine()
	_, h0 := usage86(t)
	for i := 1; i <= 100; i++ {
		if m.Connect(id, false) == nil {
			t.Fatal("approval")
		}
		accept = true
		check(t, m.Connect(id, false))
		accept = false
		m.Disconnect()
		st, e := m.Status()
		check(t, e)
		if st.Pending || st.Token != "" || st.Active != "" || m.b.managed != nil {
			t.Fatal("retained grant")
		}
		if i%10 == 0 {
			p, h := usage86(t)
			t.Logf("cycle=%d private_bytes=%d handles=%d goroutines=%d grants=0", i, p, h, runtime.NumGoroutine())
		}
	}
	time.Sleep(1200 * time.Millisecond)
	n, _, _ := sessionMetrics()
	p, h := usage86(t)
	t.Logf("cleanup_ms=1200 processes=%d handles_before=%d handles_after=%d goroutines_before=%d goroutines_after=%d private_bytes=%d credential_calls=%d connections=%d pty=%d", n, h0, h, g0, runtime.NumGoroutine(), p, f.sends.Load(), f.connections.Load(), f.pty.Load())
	if n != 1 || f.sends.Load() != 100 || f.connections.Load() != 300 || f.pty.Load() != 0 {
		t.Fatal("resource mismatch")
	}
}

func TestM86IndependentLoss(t *testing.T) {
	q := newQEndpoint()
	defer q.close()
	proxy := &qaRelay{target: q.h.Port}
	proxy.open(t)
	q.h.SOCKS = true
	q.h.ProxyPort = proxy.port
	b := &Backend{dir: t.TempDir(), now: time.Now, verify: func(context.Context) bool { return true }}
	check(t, b.Unlock())
	defer b.Lock()
	id := q.prepare(b, 5)
	q.live(b, id)
	for round := 1; round <= 3; round++ {
		type pair struct {
			m      *Management
			f      *managedFixture
			id     string
			token  string
			client *ssh.Client
		}
		var all []pair
		for _, route := range []string{"ok", "proxy"} {
			for _, user := range []string{"viewer", "root"} {
				for _, method := range []string{"password", "agent"} {
					m, f, key := mockManaged(t, route, user, method)
					check(t, m.Connect(key, user == "root"))
					v, e := m.Status()
					check(t, e)
					m.b.mu.Lock()
					c := m.b.managed.client
					m.b.mu.Unlock()
					all = append(all, pair{m, f, key, v.Token, c})
				}
			}
		}
		start := time.Now()
		proxy.current.Load().Close()
		for _, x := range all {
			x.client.Close()
		}
		waitQA(t, b, id, start, "等待重连")
		waitQA(t, b, id, start, "在线")
		for _, x := range all {
			v, e := x.m.Status()
			check(t, e)
			if v.Pending || v.Token != "" || v.Active != "" || x.f.connections.Load() != 2 || x.f.sends.Load()+x.f.signers.Load() != 1 || x.f.pty.Load() != 0 {
				t.Fatal("unexpected session")
			}
			if _, e := x.m.Read(x.id, x.token, "overview", ""); e == nil || x.f.queries.Load() != 0 {
				t.Fatal("stale read")
			}
			x.m.b.Lock()
		}
		if int(q.streams.Load()) != round+1 || int(proxy.hits.Load()) != round+1 || q.unexpected.Load() != 0 || q.forward.Load() != 0 {
			t.Fatal("unexpected reconnect")
		}
		t.Logf("round=%d managed=8 management_redial=0 repeated_credentials=0 pty=0 stale_reads=0 monitor_new_streams=1 recovery_ms=%d", round, time.Since(start).Milliseconds())
	}
}

func TestM86Backup(t *testing.T) {
	m, f, id := mockManaged(t, "ok", "root", "password")
	check(t, m.Connect(id, true))
	b := m.b
	bk, e := b.BackupConfig()
	check(t, e)
	snap, e := readSnapshot(b.dir, bk)
	check(t, e)
	payload, e := json.Marshal(snap)
	check(t, e)
	if len(snap.Hosts) != 0 || bytes.Contains(payload, []byte("fixture-value")) || bytes.Contains(payload, []byte(id)) || bytes.Contains(payload, []byte(ssh.FingerprintSHA256(f.key.PublicKey()))) {
		t.Fatal("unexpected inclusion")
	}
	if b.RestoreConfig(bk) == nil {
		t.Fatal("live restore")
	}
	m.Disconnect()
	review, e := b.PreviewRestore(bk)
	check(t, e)
	check(t, b.RestoreReviewed(bk, review.Revision))
	st, e := m.Status()
	check(t, e)
	if st.Active != "" || st.Token != "" || f.connections.Load() != 2 {
		t.Fatal("session revived")
	}
	t.Logf("backup_managed=0 marker_hits=0 live_restore=denied restored_grants=0 existing_local_profiles=%d", len(st.Hosts))
}
func TestM86Rollback(t *testing.T) {
	old := currentChannel
	currentChannel = "86"
	defer func() { currentChannel = old }()
	base := t.TempDir()
	paths := []string{}
	for _, channel := range []string{"Stable", "Preview-M84", "Preview-M85", "Desktop-M6"} {
		dir := filepath.Join(base, "YamiVPS", channel, "Workspace")
		check(t, os.MkdirAll(dir, 0700))
		p := filepath.Join(dir, "workspace.db")
		check(t, os.WriteFile(p, []byte("synthetic-corrupt"), 0600))
		paths = append(paths, p)
	}
	root, e := prepareWorkspace(base, filepath.Join(base, "YamiVPS", "Preview-M86", "Workspace"))
	check(t, e)
	b := &Backend{dir: root, now: time.Now, verify: func(context.Context) bool { return true }}
	check(t, b.Unlock())
	if len(b.data.Hosts)+len(b.data.Managed) != 0 {
		t.Fatal("implicit import")
	}
	b.Lock()
	for _, p := range paths {
		d, e := os.ReadFile(p)
		check(t, e)
		if string(d) != "synthetic-corrupt" {
			t.Fatal("other workspace changed")
		}
	}
	t.Log("legacy_files_unchanged=4 auto_import=0")
}

func TestM86TicketTransport(t *testing.T) {
	for _, kind := range []string{"file", "ops"} {
		t.Run(kind, func(t *testing.T) {
			var limit, deadline time.Time
			if kind == "ops" {
				a := setupOps(t)
				ticket := a.plan(t, a.one(t, "process"), "term")
				limit = time.Now().Add(4 * time.Second)
				a.b.managed.ops.plan.until = limit
				a.run = func(ctx context.Context, _ *ssh.Client, q opWire) (opReply, error) {
					if q.Mode == "commit" {
						deadline, _ = ctx.Deadline()
					}
					return opReply{}, opUncertain
				}
				_, _ = a.Apply(a.id, a.token, ticket)
			} else {
				m, _, id := mockManaged(t, "ok", "viewer", "password")
				check(t, m.Connect(id, false))
				status, e := m.Status()
				check(t, e)
				d := FileDesk{b: m.b, confirm: yesFile, run: func(ctx context.Context, _ *ssh.Client, q fileWire, _ []byte) (fileReply, error) {
					if q.Commit {
						deadline, _ = ctx.Deadline()
						return fileReply{}, uncertainFile
					}
					return fileReply{Parent: digest(nil)}, nil
				}}
				rev, e := d.Propose(id, status.Token, FileDraft{Op: "mkdir", Path: testFolder})
				check(t, e)
				limit = time.Now().Add(4 * time.Second)
				m.b.managed.filePlan.until = limit
				_ = d.Apply(id, status.Token, rev.Ticket)
			}
			if deadline.IsZero() {
				t.Fatal("inconclusive")
			}
			t.Logf("transport_minus_ticket_ms=%d remote_writes=0", deadline.Sub(limit).Milliseconds())
			if deadline.After(limit) {
				t.Error("transport does not inherit approval deadline")
			}
		})
	}
}
