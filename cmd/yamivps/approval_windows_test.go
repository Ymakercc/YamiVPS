package main

import (
	"context"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// The complete authorization table. A new action must be classified here.
func TestApprovalPolicy(t *testing.T) {
	ops := map[string]bool{
		"allow": false, "start": false, "enable": false, "reload": false,
		"stop": true, "restart": true, "disable": true, "term": true,
	}
	for action := range opLabels {
		if _, ok := ops[action]; !ok {
			t.Errorf("unclassified operation %q", action)
		}
	}
	for action, sudoHello := range ops {
		if opLabels[action] == "" {
			t.Errorf("removed operation %q", action)
		}
		if !opNeedsHello(false, action) || opNeedsHello(true, action) != sudoHello {
			t.Errorf("operation policy %q", action)
		}
	}
	files := map[string]bool{
		"mkdir": false, "upload": false, "resume": false, "download": false,
		"replace": true, "rollback": true,
	}
	for op := range fileKinds {
		if _, ok := files[op]; !ok {
			t.Errorf("unclassified file operation %q", op)
		}
	}
	for op, sudoHello := range files {
		if fileKinds[op] == "" {
			t.Errorf("removed file operation %q", op)
		}
		if !fileNeedsHello(fileWire{Op: op}) || fileNeedsHello(fileWire{Op: op, sudo: true, Path: "/root/x"}) != sudoHello ||
			!fileNeedsHello(fileWire{Op: op, sudo: true, Stream: true}) {
			t.Errorf("file policy %q", op)
		}
	}
	// System folders, overwrites and many files at once are never low impact.
	for _, q := range []fileWire{{Op: "mkdir", Path: "/etc/x"}, {Op: "upload", Path: "/var/www/x"}, {Op: "upload", Path: "/root/x", Version: digest(nil)},
		{Op: "batch", Path: "/root/site", Count: 1}, {Op: "resume", Path: "/rootx"}} {
		q.sudo = true
		if !fileNeedsHello(q) || wireRisk(q) != riskImpact {
			t.Errorf("system write %+v", q)
		}
	}
	for _, q := range []fileWire{{Op: "mkdir", Path: "/home/viewer/x"}, {Op: "batch", Path: "/home/viewer"}, {Op: "download", Path: "/etc/hosts", Version: digest(nil), sudo: true}} {
		if wireRisk(q) != riskDaily {
			t.Errorf("daily write %+v", q)
		}
	}
	for _, op := range []string{"quarantine", "restore", "bin", "move", "copy", "rename", "deployOne", "deployStack", "deployPull", "deployVolume", "siteEdit", "siteUndo", "siteNew", "siteEnable", "siteDisable", "siteReload", "composeStart", "composeStop", "composeRestart", "composeUpdate", "", "future"} {
		if !opNeedsHello(true, op) || !fileNeedsHello(fileWire{Op: op, sudo: true}) {
			t.Errorf("not fail closed for %q", op)
		}
	}
}

func TestAdminVerifiedOperations(t *testing.T) {
	for _, mode := range []string{"ok", "decline", "refuse", "focus", "expired", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			m, f, id, tok := fixtureAdmin(t, "admin")
			check(t, m.SetAdmin(id, tok, true))
			st, e := m.Status()
			check(t, e)
			tok = st.Token
			b := m.b
			commits, front := 0, true
			d := OpsDesk{b: b, front: func() bool { return front }, confirm: func(_ context.Context, _ ManagedProfile, r OpReview) bool {
				return r.Verify && mode != "decline"
			}, run: func(ctx context.Context, c *ssh.Client, q opWire) (opReply, error) {
				if q.Mode == "commit" {
					commits++
				}
				return runOperation(ctx, c, q)
			}}
			list, e := d.List(id, tok, "process")
			check(t, e)
			plan, e := d.Review(id, tok, list.Rows[0].Key, "term")
			check(t, e)
			before := f.hello.Load()
			b.mu.Lock()
			verify := b.verify
			b.verify = func(ctx context.Context) bool {
				ok := verify(ctx)
				switch mode {
				case "refuse":
					return false
				case "focus":
					front = false
				case "expired":
					b.mu.Lock()
					later := b.now().Add(2 * time.Minute)
					b.now = func() time.Time { return later }
					b.mu.Unlock()
				case "disconnect":
					m.Disconnect()
				}
				return ok
			}
			b.mu.Unlock()
			_, e = d.Apply(id, tok, plan.Ticket)
			if mode == "ok" {
				check(t, e)
				if commits != 1 || f.hello.Load() != before+1 {
					t.Fatal("missing verification", commits)
				}
				return
			}
			rejectOp(t, e)
			_, e = d.Apply(id, tok, plan.Ticket)
			rejectOp(t, e)
			hello := before + 1
			if mode == "decline" {
				hello = before
			}
			if commits != 0 || f.hello.Load() != hello {
				t.Fatal("unauthorized commit", commits, f.hello.Load()-before)
			}
		})
	}
}

func TestAdminReplaceVerified(t *testing.T) {
	for _, allow := range []bool{true, false} {
		m, f, id, tok := fixtureAdmin(t, "admin")
		check(t, m.SetAdmin(id, tok, true))
		st, e := m.Status()
		check(t, e)
		writes := 0
		d := FileDesk{b: m.b, front: m.front, confirm: func(_ context.Context, _ ManagedProfile, r FileReview, _ string) bool {
			return r.sudo && r.Verify
		}, run: func(_ context.Context, _ *ssh.Client, q fileWire, _ []byte) (fileReply, error) {
			if q.Commit {
				writes++
				return fileReply{}, uncertainFile
			}
			return fileReply{Parent: digest(nil), Version: digest([]byte("v")), Hash: digest([]byte("old")), Body: []byte("old"), Size: 3}, nil
		}}
		plan, e := d.Propose(id, st.Token, FileDraft{Op: "replace", Path: "/root/YamiVPS/a.txt", Version: digest([]byte("v")), Text: "new"})
		check(t, e)
		before, verify := f.hello.Load(), m.b.verify
		m.b.verify = func(ctx context.Context) bool { return verify(ctx) && allow }
		rejectOp(t, d.Apply(id, st.Token, plan.Ticket)) // the fixture never reports success
		want := 0
		if allow {
			want = 1
		}
		if writes != want || f.hello.Load() != before+1 {
			t.Fatal("overwrite without verification", allow, writes)
		}
	}
}
