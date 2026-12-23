package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/crypto/ssh"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func siteDraftFixture() SiteDraft {
	return SiteDraft{Op: "siteEdit", Name: "demo.conf", Version: digest(nil), Body: 30, Keepalive: 60}
}
func TestSiteDeniedInputs(t *testing.T) {
	d := siteDraftFixture()
	for _, name := range []string{"/etc/ssh/sshd_config", "../bad.conf", ".bad.conf", "demo.conf\n", "test;id.conf", "password.conf", "a/b.conf"} {
		d.Name = name
		if d.valid() {
			t.Fatal(name)
		}
	}
	d = siteDraftFixture()
	for _, n := range []int{-1, 1025} {
		d.Body = n
		if d.valid() {
			t.Fatal(n)
		}
	}
	d = siteDraftFixture()
	d.Ref = randomID()
	if d.valid() {
		t.Fatal("unexpected restore ref")
	}
	var desk FileDesk
	saved := remoteBuild
	remoteBuild = "1"
	defer func() { remoteBuild = saved }()
	if _, e := desk.Site("", "", siteDraftFixture()); e != remoteRestricted {
		t.Fatal(e)
	}
	if _, e := runFileScript(context.Background(), nil, fileWire{Op: "siteEdit", sudo: true, Commit: true}, nil); e != remoteRestricted {
		t.Fatal(e)
	}
}
func TestSiteTicket(t *testing.T) {
	for _, mode := range []string{"ok", "cancel", "lost", "expired", "remote", "admin", "closed", "lock", "unknown", "reverted", "replaced"} {
		t.Run(mode, func(t *testing.T) {
			m, _, id, tok := fixtureAdmin(t, "admin")
			old := remoteBuild
			defer func() { remoteBuild = old }()
			req := siteDraftFixture()
			var calls, hello int
			var focus *recoveryFocus
			b := m.b
			d := FileDesk{b: b, front: func() bool { return true }, watch: func(c context.Context) *recoveryFocus { focus = mockRecoveryFocus(c); return focus },
				confirm: func(ctx context.Context, h ManagedProfile, v FileReview, local string) bool {
					return v.sudo && v.Op == "siteEdit" && v.Path == siteDir+req.Name && strings.Contains(v.New, "30m") && strings.HasSuffix(v.Quarantine, "/before")
				}, run: func(ctx context.Context, _ *ssh.Client, q fileWire, raw []byte) (fileReply, error) {
					if q.User != "root" || q.UID != "0" || !q.sudo || len(raw) != 0 || q.Path != req.Name || q.Binding == "" {
						t.Fatal("bad binding")
					}
					v := fileReply{Values: []int{10, 60, 0}, NewValues: []int{30, 60, 0}, Lines: []int{2, 3, 0}, NewLines: []int{2, 3, 0}, Hash: digest([]byte("candidate")), Size: 70, Version: req.Version, Parent: digest(nil), Remaining: 124}
					if mode == "replaced" {
						v.Version = digest([]byte("other"))
					}
					if q.Commit {
						calls++
						if !dispatchValid(ctx) {
							t.Fatal("guard")
						}
						if mode == "unknown" {
							return fileReply{}, uncertainFile
						}
						if mode == "reverted" {
							return fileReply{}, siteReverted
						}
						v.Version = digest([]byte("published"))
					}
					return v, nil
				}}
			if _, err := d.Site(id, tok, req); err == nil {
				t.Fatal("not sudo")
			}
			check(t, m.SetAdmin(id, tok, true))
			st, e := m.Status()
			check(t, e)
			tok = st.Token
			plan, e := d.Site(id, tok, req)
			if mode == "replaced" {
				rejectOp(t, e)
				return
			}
			check(t, e)
			b.verify = func(context.Context) bool {
				hello++
				switch mode {
				case "lost":
					focus.lost.Store(true)
				case "lock":
					b.Lock()
				case "closed":
					m.Disconnect()
				case "admin":
					check(t, m.SetAdmin(id, tok, false))
				}
				return mode != "cancel"
			}
			if mode == "expired" {
				b.mu.Lock()
				b.managed.filePlan.until = time.Now().Add(-time.Minute)
				b.mu.Unlock()
			}
			if mode == "remote" {
				remoteBuild = "1"
			}
			rejectOp(t, d.Apply("other", tok, plan.Ticket))
			rejectOp(t, d.Apply(id, tok+"x", plan.Ticket))
			e = d.Apply(id, tok, plan.Ticket)
			if mode == "ok" || mode == "unknown" || mode == "reverted" {
				if calls != 1 || hello != 1 || mode == "ok" && e != nil || mode == "unknown" && e != siteUnknown || mode == "reverted" && e != siteReverted {
					t.Fatal(e, calls, hello)
				}
				rows, e := d.Recent(id, tok)
				check(t, e)
				if len(rows) != 1 || !strings.Contains(plan.Backup, rows[0].RecoveryID) || len(rows[0].RecoveryID) != 32 || mode == "reverted" && rows[0].State != "已自动回滚" || mode == "unknown" && rows[0].State != fileUnknown {
					t.Fatal(rows)
				}
			} else if e == nil || calls != 0 {
				t.Fatal("unexpected dispatch", mode, e, calls)
			}
			rejectOp(t, d.Apply(id, tok, plan.Ticket))
		})
	}
}

func TestSiteReply(t *testing.T) {
	q := fileWire{Op: "siteEdit", Attempt: randomID()}
	raw := fmt.Sprintf(`{"Attempt":"%s","Error":"reverted","Partial":false,"NotCommitted":false}`, q.Attempt)
	_, e := decodeCommit([]byte(raw), q)
	if !errors.Is(e, siteReverted) {
		t.Fatal(e)
	}
	for _, invalid := range []string{raw + "{}", raw[:len(raw)-1], strings.Replace(raw, q.Attempt, randomID(), 1), strings.Replace(raw, "false", "true", 1)} {
		if _, e = decodeCommit([]byte(invalid), q); e != uncertainFile {
			t.Fatal("untrusted result", e)
		}
	}
}

func TestSiteLocalWire(t *testing.T) {
	if os.Getenv("YAMI_M876_WSL") != "1" {
		t.Skip("opt in non-root Linux fixture")
	}
	ctx, stop := context.WithTimeout(context.Background(), 60*time.Second)
	defer stop()
	cmd := exec.CommandContext(ctx, "wsl.exe", "-d", "Ubuntu", "--exec", "/usr/bin/python3", "-I", "-B", "-u", "../../tests/m876_sites.py", "--bridge")
	stdin, e := cmd.StdinPipe()
	check(t, e)
	stdout, e := cmd.StdoutPipe()
	check(t, e)
	cmd.Stderr = os.Stderr
	check(t, cmd.Start())
	defer func() { stdin.Close(); check(t, cmd.Wait()) }()
	rd := bufio.NewReader(stdout)
	var writes atomic.Int32
	var drop atomic.Bool
	m, _, id := mockManaged(t, "admin", "viewer", "agent", func(raw []byte) ([]byte, error) {
		var q fileWire
		if json.Unmarshal(raw, &q) != nil || !siteOp(q.Op) {
			return nil, errors.New("bad request")
		}
		if _, err := stdin.Write(raw); err != nil {
			return nil, err
		}
		data, err := rd.ReadBytes('\n')
		if q.Commit {
			writes.Add(1)
			if drop.Swap(false) {
				return nil, nil
			}
		}
		return data, err
	})
	m.approveAdmin = func(context.Context, ManagedProfile) bool { return true }
	check(t, m.Connect(id, false))
	defer m.Disconnect()
	st, e := m.Status()
	check(t, e)
	check(t, m.SetAdmin(id, st.Token, true))
	st, e = m.Status()
	check(t, e)
	d := FileDesk{b: m.b, front: func() bool { return true }, watch: mockRecoveryFocus, run: runFileScript, confirm: yesFile}
	do := func(q SiteDraft) SiteView { t.Helper(); v, e := d.Site(id, st.Token, q); check(t, e); return v }
	list := do(SiteDraft{Op: "siteList"})
	if len(list.Names) != 1 || list.Names[0] != "example.conf" {
		t.Fatal(list.Names)
	}
	r := SiteDraft{Op: "siteRead", Name: list.Names[0]}
	start := do(r)
	p := do(SiteDraft{Op: "siteEdit", Name: r.Name, Version: start.Version, Body: 60, Timeout: 45})
	if !strings.Contains(p.Diff, "60m") {
		t.Fatal("diff")
	}
	drop.Store(true)
	if err := d.Apply(id, st.Token, p.Ticket); err != siteUnknown {
		t.Fatal("lost receipt", err)
	}
	rejectOp(t, d.Apply(id, st.Token, p.Ticket))
	active := do(r)
	if active.Values[0] != 60 || active.Slot == "" || !strings.Contains(p.Backup, active.Slot) {
		t.Fatal("reconcile")
	}
	back := do(SiteDraft{Op: "siteUndo", Name: r.Name, Version: active.Version, Ref: active.Slot})
	check(t, d.Apply(id, st.Token, back.Ticket))
	if last := do(r); last.Hash != start.Hash || last.Version == start.Version || writes.Load() != 2 {
		t.Fatal("restore")
	}
	history, _ := json.Marshal(m.b.data.Events)
	if strings.Contains(string(history), "example.conf") || strings.Contains(string(history), "client_max_body_size") {
		t.Fatal("sensitive audit")
	}
}
