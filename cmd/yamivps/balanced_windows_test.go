package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ymakercc/YamiVPS/internal/storage"
	"golang.org/x/crypto/ssh"
)

func balance(t *testing.T, b *Backend) {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.data.Settings.Mode, b.data.Settings.Idle = modeBalanced, 15
}

// The complete balanced table. A new action must be classified here.
func TestBalancedPolicy(t *testing.T) {
	ops := map[string]riskLevel{"allow": riskHigh, "start": riskDaily, "enable": riskDaily, "reload": riskDaily,
		"restart": riskImpact, "stop": riskImpact, "disable": riskImpact, "term": riskImpact}
	for action := range opLabels {
		if want, ok := ops[action]; !ok || opRisk(action) != want {
			t.Errorf("operation %q", action)
		}
	}
	files := map[string]riskLevel{"mkdir": riskDaily, "upload": riskDaily, "resume": riskDaily, "download": riskDaily, "batch": riskDaily,
		"replace": riskImpact, "rollback": riskImpact, "quarantine": riskImpact, "restore": riskImpact, "move": riskImpact, "copy": riskImpact, "rename": riskImpact,
		"deployOne": riskHigh, "deployStack": riskHigh, "deployPull": riskHigh, "deployVolume": riskHigh, "siteEdit": riskImpact, "siteUndo": riskImpact, "siteNew": riskImpact, "siteEnable": riskImpact, "siteDisable": riskImpact, "siteReload": riskDaily,
		"composeStart": riskDaily, "composeStop": riskImpact, "composeRestart": riskImpact, "composeUpdate": riskHigh, "": riskHigh, "future": riskHigh}
	for op := range fileKinds {
		if _, ok := files[op]; !ok {
			t.Errorf("unclassified file operation %q", op)
		}
	}
	for op, want := range files {
		if fileRisk(op) != want {
			t.Errorf("file operation %q", op)
		}
		// A container that can cut the connection is verified every time.
		if composeOp(op) && wireRisk(fileWire{Op: op, sudo: true, careful: true}) != riskHigh {
			t.Errorf("caution ignored for %q", op)
		}
	}
	if riskHigh.require(true) != (approval{true, true}) || riskImpact.require(true) != (approval{true, false}) || riskImpact.require(false) != (approval{true, true}) || riskDaily.require(false) != (approval{}) {
		t.Fatal("levels")
	}
	b, now := testBackend(t)
	b.mu.Lock()
	defer b.mu.Unlock()
	s := &managedSession{relaxed: true, admin: &adminGrant{ctx: context.Background(), cancel: func() {}}}
	if a := b.approveOp(s, opRow{}, "restart"); a != (approval{true, true}) || b.approveOp(s, opRow{}, "start") != (approval{true, false}) {
		t.Fatal("strict rules changed", a)
	}
	b.data.Settings.Mode = modeBalanced
	b.data.Settings.Idle = 60
	if b.approveOp(s, opRow{}, "restart") != (approval{true, false}) {
		t.Fatal("recent verification ignored")
	}
	// These containers can cut the connection, so every change is verified.
	for code := range opCautions {
		for _, action := range []string{"start", "stop", "restart"} {
			if b.approveOp(s, opRow{Caution: code}, action) != (approval{true, true}) {
				t.Fatal("caution ignored", code, action)
			}
		}
	}
	start := *now
	for _, tc := range []struct {
		at     time.Duration
		recent bool
	}{{helloWindow - time.Second, true}, {helloWindow, false}, {-time.Second, false}} {
		*now = start.Add(tc.at)
		if b.recentHello() != tc.recent {
			t.Fatal("verification window", tc.at)
		}
	}
	*now = start
	s.relaxed = false // direct root login
	s.admin = nil
	if b.approveOp(s, opRow{}, "start") != (approval{true, true}) || b.approveFile(s, fileWire{Op: "mkdir"}) != (approval{true, true}) {
		t.Fatal("root login relaxed")
	}
}

func TestIdleChoices(t *testing.T) {
	for _, tc := range []struct {
		mode string
		idle int
		ok   bool
	}{{"", 1, true}, {"", 5, true}, {"", 15, false}, {"", 0, false}, {modeBalanced, 5, true}, {modeBalanced, 60, true}, {modeBalanced, 61, false}, {modeBalanced, 1, false}, {"other", 5, false}} {
		p := defaults()
		p.Mode, p.Idle = tc.mode, tc.idle
		if p.valid() != tc.ok {
			t.Fatal(tc)
		}
	}
	old := currentChannel
	currentChannel = "87"
	defer func() { currentChannel = old }()
	if p := defaults(); !p.valid() || p.Mode != modeBalanced || p.Idle != 15 {
		t.Fatal("preview defaults")
	}
}

func TestModeNeedsHello(t *testing.T) {
	m, f, id := mockManaged(t, "ok", "viewer", "agent")
	check(t, m.Connect(id, false))
	b := m.b
	p := b.State().Settings
	p.Mode, p.Idle = modeBalanced, 15
	allow := false
	verify := b.verify
	b.verify = func(ctx context.Context) bool { return verify(ctx) && allow }
	before := f.hello.Load()
	if b.SavePreferences(p) == nil || b.State().Settings.Mode != modeStrict {
		t.Fatal("mode changed without verification")
	}
	allow = true
	check(t, b.SavePreferences(p))
	st, e := m.Status()
	check(t, e)
	if f.hello.Load() != before+2 || b.State().Settings.Mode != modeBalanced || len(st.Sessions) != 0 {
		t.Fatal("mode switch")
	}
	p.Font = 14
	check(t, b.SavePreferences(p))
	if f.hello.Load() != before+2 {
		t.Fatal("ordinary preference verified")
	}
}

type balancedFixture struct {
	m        *Management
	f        *managedFixture
	id       string
	ops      *OpsDesk
	now      *time.Time
	confirms *atomic.Int32
	commits  *atomic.Int32
}

func (x *balancedFixture) token(t *testing.T) string {
	t.Helper()
	st, e := x.m.Status()
	check(t, e)
	return st.Token
}
func balancedOps(t *testing.T) *balancedFixture {
	t.Helper()
	x := &balancedFixture{confirms: &atomic.Int32{}, commits: &atomic.Int32{}}
	x.m, x.f, x.id = mockManaged(t, "admin", "viewer", "agent")
	b := x.m.b
	balance(t, b)
	t.Cleanup(b.Lock)
	now := time.Now()
	x.now = &now
	b.mu.Lock()
	b.now = func() time.Time { return now }
	b.last, b.helloAt = now, time.Time{}
	b.mu.Unlock()
	x.m.approveAdmin = func(context.Context, ManagedProfile) bool { t.Error("duplicate confirmation"); return false }
	x.ops = &OpsDesk{b: b, front: x.m.front, confirm: func(context.Context, ManagedProfile, OpReview) bool { x.confirms.Add(1); return true },
		run: func(_ context.Context, _ *ssh.Client, q opWire) (opReply, error) {
			r := exampleRow("services")
			if !q.sudo {
				r.Reason, r.Actions = "denied", nil
			}
			if q.Mode == "commit" {
				x.commits.Add(1)
				r.Generation = digest([]byte("next"))
				return opReply{Result: "verified", Rows: []opRow{r}, Initial: &r}, nil
			}
			return opReply{Rows: []opRow{r}}, nil
		}}
	check(t, x.m.Connect(x.id, false))
	return x
}

// Acceptance: administrator mode off, one Windows Hello for a restart. Mode
// on, one confirmation, plus Hello only after 15 minutes.
func TestBalancedRestart(t *testing.T) {
	x := balancedOps(t)
	b := x.m.b
	var prompt string
	verify := b.verify
	b.verify = func(ctx context.Context) bool { prompt = helloPrompt(ctx); return verify(ctx) }
	tok := x.token(t)
	list, e := x.ops.List(x.id, tok, "services")
	check(t, e)
	row := list.Rows[0]
	if len(row.Actions) != 0 || !strings.Contains(strings.Join(row.Elevate, " "), "restart") {
		t.Fatal("restart not offered", row.Elevate)
	}
	_, e = x.ops.Elevate(x.id, tok, row.Key, "allow")
	rejectOp(t, e)
	before := x.f.hello.Load()
	out, e := x.ops.Elevate(x.id, tok, row.Key, "restart")
	check(t, e)
	if !out.Applied || out.Result.Code != "verified" || out.Token != x.token(t) || x.f.hello.Load() != before+1 || x.confirms.Load() != 0 || x.commits.Load() != 1 {
		t.Fatalf("elevated restart %+v hello=%d confirm=%d", out, x.f.hello.Load()-before, x.confirms.Load())
	}
	if !strings.Contains(prompt, "重启 example.service") || !strings.Contains(prompt, "viewer@127.0.0.1") {
		t.Fatal("prompt does not name the target", prompt)
	}
	restart := func() {
		t.Helper()
		tok := x.token(t)
		list, e := x.ops.List(x.id, tok, "services")
		check(t, e)
		plan, e := x.ops.Review(x.id, tok, list.Rows[0].Key, "restart")
		check(t, e)
		_, e = x.ops.Apply(x.id, tok, plan.Ticket)
		check(t, e)
	}
	restart()
	if x.f.hello.Load() != before+1 || x.confirms.Load() != 1 {
		t.Fatal("restart inside the window")
	}
	b.mu.Lock()
	*x.now = x.now.Add(helloWindow)
	b.last = *x.now
	b.mu.Unlock()
	restart()
	if x.f.hello.Load() != before+2 || x.confirms.Load() != 2 || x.commits.Load() != 3 {
		t.Fatal("restart after the window")
	}
}

func TestElevateRefused(t *testing.T) {
	x := balancedOps(t)
	b := x.m.b
	verify := b.verify
	b.verify = func(ctx context.Context) bool { verify(ctx); return false }
	tok := x.token(t)
	list, e := x.ops.List(x.id, tok, "services")
	check(t, e)
	_, e = x.ops.Elevate(x.id, tok, list.Rows[0].Key, "restart")
	rejectOp(t, e)
	st, e := x.m.Status()
	check(t, e)
	if st.Sessions[0].Admin || x.commits.Load() != 0 {
		t.Fatal("refused verification had an effect")
	}
}

func TestDailyFilesUnprompted(t *testing.T) {
	x := balancedOps(t)
	writes := 0
	d := FileDesk{b: x.m.b, front: x.m.front, confirm: func(context.Context, ManagedProfile, FileReview, string) bool { t.Error("prompted"); return false },
		run: func(_ context.Context, _ *ssh.Client, q fileWire, _ []byte) (fileReply, error) {
			if q.Commit {
				writes++
			}
			return fileReply{Parent: digest(nil)}, nil
		}}
	tok, before := x.token(t), x.f.hello.Load()
	plan, e := d.Propose(x.id, tok, FileDraft{Op: "mkdir", Path: "/home/viewer/YamiVPS/new"})
	check(t, e)
	if plan.Verify || plan.Confirm {
		t.Fatal("labels")
	}
	check(t, d.Apply(x.id, tok, plan.Ticket))
	if writes != 1 || x.f.hello.Load() != before {
		t.Fatal("daily file operation")
	}
}

// Acceptance: a screen lock keeps the connection, the terminal and its
// output, and removes every grant, preview and page token.
func TestScreenLock(t *testing.T) {
	x := balancedOps(t)
	b := x.m.b
	tok := x.token(t)
	check(t, x.m.SetAdmin(x.id, tok, true))
	tok = x.token(t)
	list, e := x.ops.List(x.id, tok, "services")
	check(t, e)
	plan, e := x.ops.Review(x.id, tok, list.Rows[0].Key, "restart")
	check(t, e)
	b.mu.Lock()
	s := b.managed
	pane := &managedPane{output: newPaneBuffer(), stop: make(chan struct{}), done: make(chan struct{}), name: "终端 1"}
	s.shell.panes = map[string]*managedPane{"p": pane}
	admin := s.admin
	b.mu.Unlock()
	hello := x.f.hello.Load()
	b.LockScreen()
	b.mu.Lock()
	if b.data == nil || !b.screen || b.managed != s || s.client == nil || s.ctx.Err() != nil {
		t.Fatal("connection ended")
	}
	if s.admin != nil || admin.ctx.Err() == nil || s.ops.plan != nil || s.ops.rows != nil || s.filePlan != nil || s.token == tok || !b.helloAt.IsZero() || s.shell.view != "" {
		t.Fatal("grant or preview kept")
	}
	*x.now = x.now.Add(30 * time.Minute)
	if !b.running() || b.managed != s {
		t.Fatal("background work stopped")
	}
	b.mu.Unlock()
	// A busy remote program is never blocked by the locked screen.
	_, e = pane.Write(make([]byte, 3<<20))
	check(t, e)
	if st := b.State(); !st.Locked || !st.Held || len(st.Hosts) != 0 || st.Settings != (Preferences{}) {
		t.Fatal("locked state disclosed")
	}
	_, e = x.m.Status()
	if !errors.Is(e, locked) {
		t.Fatal("status while locked")
	}
	for _, token := range []string{tok, s.token} {
		_, e = x.m.Read(x.id, token, "overview", "")
		rejectOp(t, e)
		_, e = x.ops.Apply(x.id, token, plan.Ticket)
		rejectOp(t, e)
	}
	_, e = b.Save(fixture())
	if e != locked {
		t.Fatal("write while locked")
	}
	verify := b.verify
	b.verify = func(context.Context) bool { return false }
	if b.Unlock() == nil || b.State().Locked != true {
		t.Fatal("unlocked without verification")
	}
	b.verify = verify
	b.mu.Lock()
	b.busy = true // a long transfer
	b.mu.Unlock()
	check(t, b.Unlock())
	b.mu.Lock()
	b.busy = false
	b.mu.Unlock()
	st, e := x.m.Status()
	check(t, e)
	if x.f.hello.Load() != hello+1 || st.Active != x.id || st.Token == tok || st.Sessions[0].Admin || st.Sessions[0].Terminals != 1 {
		t.Fatal("unlock")
	}
	v, e := x.m.Read(x.id, st.Token, "overview", "")
	check(t, e)
	if v.Sample == nil || x.f.connections.Load() != 2 {
		t.Fatal("connection was rebuilt")
	}
	shell := ShellDesk{b: b, front: x.m.front}
	view, e := shell.Page(x.id, st.Token, 1, true)
	check(t, e)
	panes, e := shell.Attach(x.id, st.Token, view)
	check(t, e)
	frame, e := shell.Read(x.id, st.Token, view, "p")
	check(t, e)
	if len(panes) != 1 || panes[0].Key != "p" || !frame.Dropped || frame.Data == "" {
		t.Fatal("terminal content lost")
	}
	b.mu.Lock()
	s.shell.panes = nil
	b.mu.Unlock()
	b.Lock()
	if b.data != nil || b.managed != nil || s.ctx.Err() == nil {
		t.Fatal("full lock")
	}
}

func TestIdleScreenLock(t *testing.T) {
	x := balancedOps(t)
	b := x.m.b
	b.mu.Lock()
	*x.now = x.now.Add(15 * time.Minute)
	if b.alive() || !b.screen || b.managed == nil {
		t.Fatal("idle")
	}
	b.mu.Unlock()
	// Strict mode still closes everything.
	c, now := testBackend(t)
	*now = now.Add(5 * time.Minute)
	c.LockScreen()
	if c.data != nil {
		t.Fatal("strict lock kept the workspace")
	}
}

// An operation that was already sent finishes and is recorded, without its
// administrator grant. One that was not sent yet is refused.
func TestLockDuringOperation(t *testing.T) {
	for _, sent := range []bool{true, false} {
		x := balancedOps(t)
		b := x.m.b
		check(t, x.m.SetAdmin(x.id, x.token(t), true))
		tok := x.token(t)
		run := x.ops.run
		x.ops.run = func(ctx context.Context, c *ssh.Client, q opWire) (opReply, error) {
			if q.Mode != "commit" {
				return run(ctx, c, q)
			}
			if sent && !dispatchValid(ctx) {
				t.Fatal("dispatch")
			}
			b.LockScreen()
			if dispatchValid(ctx) {
				t.Fatal("dispatch behind the lock")
			}
			if !sent {
				return opReply{}, opExpired
			}
			if ctx.Err() != nil {
				t.Fatal("running operation cancelled")
			}
			return run(ctx, c, q)
		}
		list, e := x.ops.List(x.id, tok, "services")
		check(t, e)
		plan, e := x.ops.Review(x.id, tok, list.Rows[0].Key, "restart")
		check(t, e)
		out, e := x.ops.Apply(x.id, tok, plan.Ticket)
		b.mu.Lock()
		if s := b.managed; s == nil || s.admin != nil || s.job != nil || s.reading || b.busy {
			t.Fatal("session after lock")
		}
		if sent && (e != nil || out.Code != "verified" || !strings.Contains(b.data.Events[0].Result, "已核实")) || !sent && (e == nil || x.commits.Load() != 0) {
			t.Fatal("receipt", sent, out, e, b.data.Events[0])
		}
		b.mu.Unlock()
	}
}

func fastReconnect(t *testing.T, delays ...time.Duration) {
	old := reconnectDelays
	reconnectDelays = delays
	t.Cleanup(func() { reconnectDelays = old })
}
func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal(what)
}

// Acceptance: a dropped connection returns by itself, also behind a screen
// lock, after the pin was checked again. Administrator mode does not return.
func TestReconnect(t *testing.T) {
	for _, hidden := range []bool{false, true} {
		x := balancedOps(t)
		fastReconnect(t, time.Millisecond, time.Millisecond)
		b := x.m.b
		check(t, x.m.SetAdmin(x.id, x.token(t), true))
		if hidden {
			b.LockScreen()
		}
		b.mu.Lock()
		s := b.managed
		instance, token, client := s.instance, s.token, s.client
		b.mu.Unlock()
		asked, hello := x.f.asked.Load(), x.f.hello.Load()
		client.Close()
		waitFor(t, "not reconnected", func() bool {
			b.mu.Lock()
			defer b.mu.Unlock()
			return b.managed == s && s.client != nil && s.client != client
		})
		b.mu.Lock()
		if s.admin != nil || s.recovering || s.instance == instance || s.token == token || len(s.ops.grants) != 0 || x.commits.Load() != 0 {
			t.Fatal("grant survived")
		}
		b.mu.Unlock()
		if x.f.connections.Load() != 3 || x.f.signers.Load() != 2 || x.f.asked.Load() != asked || x.f.hello.Load() != hello {
			t.Fatal("identity check", x.f.connections.Load(), x.f.signers.Load())
		}
		if hidden {
			check(t, b.Unlock())
		}
		_, e := x.m.Read(x.id, x.token(t), "overview", "")
		check(t, e)
	}
}

func TestReconnectChangedHost(t *testing.T) {
	x := balancedOps(t)
	fastReconnect(t, time.Millisecond, time.Millisecond, time.Millisecond)
	b := x.m.b
	// The next server at this address presents another key.
	x.f.swap.Store(true)
	b.mu.Lock()
	client := b.managed.client
	b.mu.Unlock()
	client.Close()
	waitFor(t, "conflict not reported", func() bool {
		st, e := x.m.Status()
		return e == nil && len(st.Sessions) == 0 && st.Hosts[0].Blocked
	})
	time.Sleep(50 * time.Millisecond)
	if x.f.signers.Load() != 1 || x.f.connections.Load() != 3 {
		t.Fatal("contacted again after a conflict", x.f.connections.Load())
	}
	if x.m.Connect(x.id, false) == nil {
		t.Fatal("quarantine ignored")
	}
}

func TestNoReconnect(t *testing.T) {
	fastReconnect(t, time.Millisecond)
	for _, tc := range []struct{ user, method, mode string }{{"viewer", "password", modeBalanced}, {"root", "agent", modeBalanced}, {"viewer", "agent", modeStrict}} {
		m, f, id := mockManaged(t, "ok", tc.user, tc.method)
		if tc.mode == modeBalanced {
			balance(t, m.b)
		}
		check(t, m.Connect(id, tc.user == "root"))
		m.b.mu.Lock()
		client := m.b.managed.client
		m.b.mu.Unlock()
		client.Close()
		waitFor(t, "session kept", func() bool { st, e := m.Status(); return e == nil && len(st.Sessions) == 0 && st.Active == "" })
		time.Sleep(30 * time.Millisecond)
		if f.connections.Load() != 2 {
			t.Fatal("reconnected", tc)
		}
	}
}

// A pinned password host asks for the password only. First trust still needs both.
func TestPinnedPassword(t *testing.T) {
	m, f, id := mockManaged(t, "ok", "viewer", "password")
	balance(t, m.b)
	confirms := 0
	confirm := m.confirm
	m.confirm = func(ctx context.Context, h ManagedProfile, fp string, first bool) bool {
		confirms++
		return confirm(ctx, h, fp, first)
	}
	check(t, m.Connect(id, false))
	if confirms != 1 || f.hello.Load() != 1 {
		t.Fatal("first trust")
	}
	m.Disconnect()
	check(t, m.Connect(id, false))
	if confirms != 1 || f.hello.Load() != 1 || f.asked.Load() != 2 {
		t.Fatal("pinned host prompted", confirms, f.hello.Load())
	}
}

func TestSlowReadKeepsConnection(t *testing.T) {
	x := balancedOps(t)
	b := x.m.b
	b.mu.Lock()
	s := b.managed
	s.reading = true
	b.mu.Unlock()
	ctx, cancel := context.WithTimeout(softContext(s.ctx, s), 0)
	defer cancel()
	for i := 1; i <= 3; i++ {
		_, e := b.readSoft(ctx, s, s.client, s.token, "unknown-slow", "", false, s.counters)
		b.mu.Lock()
		if e != errSlowRead && s.slow == 0 && i < 3 {
			// The answer can win the race with an expired context.
			b.mu.Unlock()
			i--
			continue
		}
		if i < 3 && (e != errSlowRead || s.slow != i || s.ctx.Err() != nil) {
			t.Fatal("slow read", i, e)
		}
		b.mu.Unlock()
	}
}

func TestKeepAlive(t *testing.T) {
	old := keepAliveTimeout
	keepAliveTimeout = 50 * time.Millisecond
	defer func() { keepAliveTimeout = old }()
	listener, e := net.Listen("tcp4", "127.0.0.1:0")
	check(t, e)
	defer listener.Close()
	near, e := net.Dial("tcp4", listener.Addr().String())
	check(t, e)
	far, e := listener.Accept()
	check(t, e)
	defer far.Close()
	key := mockKey(t)
	silent := make(chan struct{})
	go func() {
		cfg := &ssh.ServerConfig{NoClientAuth: true}
		cfg.AddHostKey(key)
		_, _, _, _ = ssh.NewServerConn(far, cfg) // never answers global requests
		<-silent
	}()
	c, ch, req, e := ssh.NewClientConn(near, "x", &ssh.ClientConfig{HostKeyCallback: ssh.InsecureIgnoreHostKey()})
	check(t, e)
	client := ssh.NewClient(c, ch, req)
	done := make(chan struct{})
	go func() { keepAlive(context.Background(), client, 10*time.Millisecond); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("dead transport kept")
	}
	close(silent)
}

func TestPaneBuffer(t *testing.T) {
	b := newPaneBuffer()
	b.show(false)
	raw := make([]byte, 5<<20)
	for i := range raw {
		raw[i] = byte(i >> 14)
	}
	n, e := b.Write(raw)
	check(t, e)
	first, gap := b.take(paneChunk)
	if n != len(raw) || !gap || len(b.data) > paneKeep+paneUnread {
		t.Fatal("bound")
	}
	got := append([]byte(nil), first...)
	for {
		chunk, _ := b.take(paneChunk)
		if chunk == nil {
			break
		}
		got = append(got, chunk...)
	}
	if string(got) != string(raw[len(raw)-len(got):]) {
		t.Fatal("content")
	}
	b.rewind()
	if again, _ := b.take(paneChunk); string(again) != string(first) {
		t.Fatal("replay")
	}
	kept := b.data[:8]
	b.close()
	if string(kept) != strings.Repeat("\x00", 8) {
		t.Fatal("closed terminal kept its text")
	}
}

func saveM88(dir string, d book) error {
	var old book
	w, e := storage.OpenWorkspace87(dir, &old)
	if e != nil {
		return e
	}
	defer w.Close()
	return w.Save(d)
}
func TestUpgradeFromM88(t *testing.T) {
	old := currentChannel
	currentChannel = "87"
	t.Cleanup(func() { currentChannel = old })
	base := t.TempDir()
	src, e := prepareWorkspace(base, filepath.Join(base, "YamiVPS", "Preview-M87", "Workspace"))
	check(t, e)
	dst, e := prepareWorkspace(base, filepath.Join(base, "YamiVPS", "Preview-M90", "Workspace"))
	check(t, e)
	pin := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(mockKey(t).PublicKey())))
	d := book{Settings: Preferences{Timeout: 10, Heartbeat: 20, Retries: 5, Idle: 5, HistoryDays: 30, Font: 15, Scrollback: 2000, Side: 242, Tools: 236, Split: 50, Graph: 86, Accent: "mint"}}
	h := managedRecord{ManagedProfile: ManagedProfile{ID: randomID(), Name: "demo", Address: "server.example.invalid", Port: 22, User: "viewer", Method: "password"}, Pin: pin}
	d.Managed = []managedRecord{h}
	d.FileRecords = []fileReceipt{{ID: randomID(), Binding: digest(nil), Target: digest(nil), Op: "mkdir", Hash: digest(nil), Parent: digest(nil), State: filePending, At: time.Now().UnixMilli()}}
	d.Events = []Event{{time.Now().UnixMilli(), h.ID, "旧记录", "完成"}}
	check(t, saveM88(src, d))
	b := &Backend{dir: dst, now: time.Now, verify: func(context.Context) bool { return true }}
	t.Cleanup(b.Lock)
	check(t, b.Unlock())
	before := fileSum(t, b.m6Source())
	rev, e := b.PreviewM6()
	check(t, e)
	if !rev.Upgrade || rev.Managed != 1 {
		t.Fatal("review", rev)
	}
	check(t, b.ImportM6(rev.Ticket, false))
	b.Lock()
	check(t, b.Unlock())
	if len(b.data.Managed) != 1 || b.data.Managed[0] != h || len(b.data.FileRecords) != 1 || b.data.Settings.Mode != modeBalanced || b.data.Settings.Idle != 15 || b.data.Settings.Font != 15 || before != fileSum(t, b.m6Source()) {
		t.Fatal("upgrade content")
	}
	raw, _ := json.Marshal(b.data.Events)
	if !strings.Contains(string(raw), "旧记录") {
		t.Fatal("events lost")
	}
	if _, e := b.PreviewM6(); e == nil {
		t.Fatal("imported over existing data")
	}
}
