package main

import (
	"context"
	"encoding/json"
	"errors"
	"golang.org/x/crypto/ssh"
	"strings"
	"testing"
	"time"
)

func fixtureAdmin(t *testing.T, mode string) (*Management, *managedFixture, string, string) {
	t.Helper()
	m, f, id := mockManaged(t, mode, "viewer", "agent", func(raw []byte) ([]byte, error) {
		var q struct {
			User, UID, Op, Mode, Kind, Action, Target string
			SSHPort                                   int
		}
		if json.Unmarshal(raw, &q) != nil || q.User != "root" || q.UID != "0" {
			return nil, errors.New("unexpected identity")
		}
		if q.Op == "list" {
			return json.Marshal(fileReply{Listing: &Listing{Path: "/root", Rows: []Entry{{Name: "docs", Directory: true, Mode: "drwx------"}}}})
		}
		r := exampleRow(q.Kind)
		if q.Kind == "docker" {
			r.VerifiedPort = q.SSHPort
			r.Ports = "80/tcp:8080"
		}
		if q.Kind == "process" {
			r.UID = "2002"
			r.Owner = "other"
		}
		if q.Mode == "list" || q.Mode == "probe" {
			return json.Marshal(opReply{Rows: []opRow{r}})
		}
		if q.Mode == "commit" && q.Target == r.Target {
			if q.Action == "term" && q.Kind == "process" {
				return json.Marshal(opReply{Result: "verified"})
			}
			if q.Action == "restart" && q.Kind != "process" {
				r.Generation = digest([]byte("fixture-other-generation"))
				return json.Marshal(opReply{Result: "verified", Rows: []opRow{r}, Initial: &r})
			}
		}
		return nil, errors.New("unexpected command")
	})
	m.approveAdmin = func(_ context.Context, h ManagedProfile) bool { return h.User == "viewer" && h.ID == id }
	check(t, m.Connect(id, false))
	t.Cleanup(m.Disconnect)
	state, e := m.Status()
	check(t, e)
	return m, f, id, state.Token
}

func TestAdminSession(t *testing.T) {
	m, f, id, old := fixtureAdmin(t, "admin")
	b := m.b
	before := f.hello.Load()
	check(t, m.SetAdmin(id, old, true))
	st, e := m.Status()
	check(t, e)
	tok := st.Token
	if tok == old || !st.Sessions[0].Admin || st.Sessions[0].Until != 0 || f.hello.Load() != before+1 {
		t.Fatal("activation")
	}
	shell := ShellDesk{b: b, front: m.front}
	_, e = shell.Page(id, tok, 1, true)
	rejectOp(t, e)
	rejectOp(t, m.SetAdmin(id, old, false))
	rejectOp(t, m.SetAdmin(id, tok, true))
	rejectOp(t, m.SetAdmin("other", tok, false))
	_, e = m.Read(id, old, "files", "")
	rejectOp(t, e)
	v, e := m.Read(id, tok, "files", "")
	check(t, e)
	if v.Files.Path != "/root" || len(v.Files.Rows) != 1 {
		t.Fatal("listing")
	}
	_, e = m.Read(id, tok, "files", "/etc")
	rejectOp(t, e)
	confirmed := 0
	d := OpsDesk{b: b, run: runOperation, front: m.front, confirm: func(_ context.Context, h ManagedProfile, r OpReview) bool {
		confirmed++
		return r.sudo && h.User == "viewer"
	}}
	op, e := d.List(id, tok, "services")
	check(t, e)
	plan, e := d.Review(id, tok, op.Rows[0].Key, "allow")
	check(t, e)
	_, e = d.Apply(id, tok, plan.Ticket)
	check(t, e)
	if confirmed != 1 || f.hello.Load() != before+1 {
		t.Fatal("missing confirmation or extra verification")
	}
	_, e = d.Apply(id, tok, plan.Ticket)
	rejectOp(t, e)
	check(t, m.Switch(id, tok, "", ""))
	rejectOp(t, m.SetAdmin(id, tok, false))
	b.mu.Lock()
	now := b.now().Add(6 * time.Hour)
	b.now = func() time.Time { return now }
	b.last = now
	b.mu.Unlock()
	check(t, m.Switch("", "", id, st.Sessions[0].Instance))
	current, e := m.Status()
	check(t, e)
	if current.Token == tok || !current.Sessions[0].Admin || f.hello.Load() != before+1 {
		t.Fatal("navigation or elapsed time revoked access")
	}
	op, e = d.List(id, current.Token, "services")
	check(t, e)
	if !op.Rows[0].Allowed {
		t.Fatal("allowed object expired")
	}
	plan, e = d.Review(id, current.Token, op.Rows[0].Key, "restart")
	check(t, e)
	check(t, m.SetAdmin(id, current.Token, false))
	after, e := m.Status()
	check(t, e)
	if after.Sessions[0].Admin || after.Token == current.Token || after.Active != id {
		t.Fatal("manual exit")
	}
	_, e = d.Apply(id, after.Token, plan.Ticket)
	rejectOp(t, e)
	_, e = shell.Page(id, after.Token, 1, true)
	check(t, e)
	_, e = m.Read(id, current.Token, "files", "")
	rejectOp(t, e)
}

func TestAdminStopAndRevoke(t *testing.T) {
	for _, mode := range []string{"refuse", "cancel", "noSudo", "focus", "disconnect", "lock", "conflict", "idle", "late", "missing", "remote"} {
		t.Run(mode, func(t *testing.T) {
			key := "admin"
			if mode == "noSudo" {
				key = mode
			}
			m, f, id, tok := fixtureAdmin(t, key)
			b := m.b
			switch mode {
			case "refuse":
				m.approveAdmin = func(context.Context, ManagedProfile) bool { return false }
			case "cancel":
				b.verify = func(context.Context) bool { return false }
			case "focus":
				m.front = func() bool { return false }
			case "late":
				b.verify = func(context.Context) bool { m.Disconnect(); return true }
			case "missing":
				b.mu.Lock()
				b.managed.hasSudo = false
				b.mu.Unlock()
			case "remote":
				old := remoteBuild
				remoteBuild = "1"
				defer func() { remoteBuild = old }()
			}
			err := m.SetAdmin(id, tok, true)
			switch mode {
			case "disconnect", "lock", "conflict", "idle":
				check(t, err)
				b.mu.Lock()
				ctx := b.managed.admin.ctx
				b.mu.Unlock()
				switch mode {
				case "disconnect":
					m.Disconnect()
				case "lock":
					b.Lock()
				case "conflict":
					b.mu.Lock()
					b.isolated = map[string]bool{id: true}
					b.mu.Unlock()
				case "idle":
					b.mu.Lock()
					b.last = b.now().Add(-24 * time.Hour)
					b.mu.Unlock()
				}
				st, _ := m.Status()
				if len(st.Sessions) != 0 || ctx.Err() == nil {
					t.Fatal("authorization survived revocation")
				}
			default:
				rejectOp(t, err)
				st, _ := m.Status()
				if mode != "late" && (st.Token != tok || st.Sessions[0].Admin) {
					t.Fatal("lost ordinary connection or enabled sudo")
				}
			}
			if f.asked.Load() != 0 {
				t.Fatal("password fallback")
			}
		})
	}
}

func TestAdminSyntheticCommit(t *testing.T) {
	for _, kind := range []string{"services", "process", "docker"} {
		t.Run(kind, func(t *testing.T) {
			m, f, id, tok := fixtureAdmin(t, "admin")
			check(t, m.SetAdmin(id, tok, true))
			st, e := m.Status()
			check(t, e)
			tok = st.Token
			count := f.hello.Load()
			approved := 0
			d := OpsDesk{b: m.b, run: runOperation, front: m.front, confirm: func(_ context.Context, h ManagedProfile, r OpReview) bool {
				approved++
				return h.ID == id && r.Kind == kind && r.sudo
			}}
			commit := func(action, code string) {
				t.Helper()
				list, err := d.List(id, tok, kind)
				check(t, err)
				v, err := d.Review(id, tok, list.Rows[0].Key, action)
				check(t, err)
				result, err := d.Apply(id, tok, v.Ticket)
				check(t, err)
				if result.Code != code {
					t.Fatal(result.Code)
				}
				_, err = d.Apply(id, tok, v.Ticket)
				rejectOp(t, err)
			}
			expected, verified := 1, count+1
			if kind == "process" {
				commit("term", "verified")
			} else {
				expected++
				commit("allow", "allowed")
				if f.hello.Load() != count {
					t.Fatal("extra verification for a low-impact action")
				}
				commit("restart", "verified")
			}
			if approved != expected || verified != f.hello.Load() {
				t.Fatal("unexpected number of authorization prompts")
			}
		})
	}
}

func TestAdminFileConfirm(t *testing.T) {
	m, f, id, tok := fixtureAdmin(t, "admin")
	check(t, m.SetAdmin(id, tok, true))
	status, e := m.Status()
	check(t, e)
	tok = status.Token
	count := f.hello.Load()
	confirms, writes := 0, 0
	d := FileDesk{b: m.b, front: m.front, confirm: func(_ context.Context, h ManagedProfile, r FileReview, _ string) bool {
		confirms++
		return r.sudo && h.User == "viewer" && confirms > 1
	}, run: func(ctx context.Context, c *ssh.Client, q fileWire, body []byte) (fileReply, error) {
		if !q.sudo || q.User != "root" || q.UID != "0" {
			t.Fatal("wrong file principal")
		}
		if q.Commit {
			writes++
			return fileReply{}, uncertainFile
		}
		return fileReply{Parent: digest(nil)}, nil
	}}
	for i := 0; i < 2; i++ {
		r, err := d.Propose(id, tok, FileDraft{Op: "mkdir", Path: "/root/YamiVPS"})
		check(t, err)
		rejectOp(t, d.Apply(id, tok, r.Ticket))
		rejectOp(t, d.Apply(id, tok, r.Ticket))
	}
	if writes != 1 || confirms != 2 || f.hello.Load() != count {
		t.Fatal("confirmation binding", writes, confirms)
	}
}

// The password goes to sudo only, once per command, and is gone with the grant.
func TestAdminPassword(t *testing.T) {
	m, f, id, token := fixtureAdmin(t, "admin")
	f.secret = "密码 'x"
	b := m.b
	asked, value := 0, "wrong"
	m.sudoPassword = func(_ context.Context, h ManagedProfile) ([]byte, error) {
		asked++
		if value == "" {
			return nil, errInput
		}
		return []byte(value), nil
	}
	if e := m.SetAdmin(id, token, true); e != badSudo || f.sudoTries.Load() != 1 || asked != 1 {
		t.Fatal("wrong password", e, f.sudoTries.Load(), asked)
	}
	value = ""
	if e := m.SetAdmin(id, token, true); e != errInput || f.sudoTries.Load() != 1 {
		t.Fatal("cancelled", e)
	}
	value = f.secret
	check(t, m.SetAdmin(id, token, true))
	st, e := m.Status()
	check(t, e)
	tok := st.Token
	if !st.Sessions[0].Admin || asked != 3 {
		t.Fatal("not enabled")
	}
	// Reads, listings and changes all pass the fixture's own check of the line.
	v, e := m.Read(id, tok, "files", "")
	check(t, e)
	if v.Files.Path != "/root" {
		t.Fatal("listing")
	}
	d := OpsDesk{b: b, run: runOperation, front: m.front, confirm: func(context.Context, ManagedProfile, OpReview) bool { return true }}
	op, e := d.List(id, tok, "services")
	check(t, e)
	plan, e := d.Review(id, tok, op.Rows[0].Key, "allow")
	check(t, e)
	_, e = d.Apply(id, tok, plan.Ticket)
	check(t, e)
	op, e = d.List(id, tok, "services")
	check(t, e)
	plan, e = d.Review(id, tok, op.Rows[0].Key, "restart")
	check(t, e)
	_, e = d.Apply(id, tok, plan.Ticket)
	check(t, e)
	if asked != 3 {
		t.Fatal("asked again")
	}
	b.mu.Lock()
	secret := b.managed.admin.secret
	saved, _ := json.Marshal(b.data)
	b.mu.Unlock()
	line := secret.line
	if strings.Contains(string(saved), f.secret) {
		t.Fatal("password reached the workspace")
	}
	check(t, m.SetAdmin(id, tok, false))
	if secret.line != nil || strings.Trim(string(line), "\x00") != "" {
		t.Fatal("password kept in memory")
	}
	// Without a grant only the form that cannot ask is used.
	if program, _, _ := elevated(context.Background(), "x", nil, nil); program != sudoPrefix+"x" {
		t.Fatal(program)
	}
}
