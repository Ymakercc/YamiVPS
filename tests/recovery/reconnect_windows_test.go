//go:build recovery

// Compiled only in the temporary desktop test package by tests/recovery.ps1.
package main

import (
	"github.com/Ymakercc/YamiVPS/internal/security"

	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

type qaRelay struct {
	target        int
	port          int
	listener      *net.TCPListener
	current       atomic.Pointer[net.TCPConn]
	hits, invalid atomic.Int32
	entered       atomic.Int64
}

func (p *qaRelay) open(t *testing.T) {
	l, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: p.port})
	if err != nil {
		t.Fatal("fixture listen")
	}
	p.port = l.Addr().(*net.TCPAddr).Port
	p.listener = l
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, e := l.AcceptTCP()
			if e != nil {
				return
			}
			go p.forward(c)
		}
	}()
}
func (p *qaRelay) forward(c *net.TCPConn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(4 * time.Second))
	var g [3]byte
	if _, err := io.ReadFull(c, g[:]); err != nil || g != [3]byte{5, 1, 0} {
		p.invalid.Add(1)
		return
	}
	if _, err := c.Write([]byte{5, 0}); err != nil {
		return
	}
	var msg [10]byte
	if _, err := io.ReadFull(c, msg[:]); err != nil || string(msg[:8]) != string([]byte{5, 1, 0, 1, 127, 0, 0, 1}) || int(binary.BigEndian.Uint16(msg[8:])) != p.target {
		p.invalid.Add(1)
		return
	}
	p.entered.Store(time.Now().UnixMilli())
	endpoint := p.target
	d, e := net.DialTimeout("tcp4", fmt.Sprintf("127.0.0.1:%d", endpoint), time.Second)
	if e != nil {
		return
	}
	defer d.Close()
	p.current.Store(c)
	p.hits.Add(1)
	if _, err := c.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0}); err != nil {
		return
	}
	c.SetDeadline(time.Time{})
	go func() { io.Copy(d, c); d.Close() }()
	io.Copy(c, d)
}

type qaView struct {
	state, code, token string
	next, last         int64
	clean              bool
}

func snapQA(b *Backend, id string) qaView {
	b.mu.Lock()
	defer b.mu.Unlock()
	x := b.tabs[id]
	if x == nil {
		if b.data == nil {
			return qaView{state: "locked", clean: true}
		}
		if b.isolated[id] {
			return qaView{state: "quarantined", clean: true}
		}
		return qaView{state: "absent", clean: true}
	}
	v := qaView{x.Status, x.Failure, x.Token, x.Next, 0, x.Until == 0 && x.ticket == nil && !x.pending && x.terminal == nil && x.secondary == nil && x.inspection == nil}
	if len(x.Samples) > 0 {
		v.last = x.Samples[len(x.Samples)-1].At
	}
	return v
}
func waitQA(t *testing.T, b *Backend, id string, begin time.Time, target string) qaView {
	t.Helper()
	prev := ""
	// Five default backoffs total at least 67s, before jitter and dial time.
	limit := 12 * time.Second
	if target == "已停止" && os.Getenv("CASE_LOCAL") == "delayed_restart" {
		limit = 105 * time.Second
	}
	for start := time.Now(); time.Since(start) < limit; time.Sleep(25 * time.Millisecond) {
		v := snapQA(b, id)
		if v.state != prev {
			t.Logf("elapsed_ms=%d state=%s code=%s", time.Since(begin).Milliseconds(), v.state, v.code)
			prev = v.state
		}
		if v.state == target {
			return v
		}
		if v.state == "已停止" || v.state == "quarantined" || v.state == "locked" || v.state == "absent" {
			t.Fatal("unexpected terminal state")
		}
	}
	t.Fatal("timeout")
	return qaView{}
}
func TestLocalReconnect(t *testing.T) {
	mode := os.Getenv("CASE_LOCAL")
	faults := map[string]int32{"host": 1, "auth": 2, "boot": 3, "exit": 4, "invalid": 5, "clean": 6}
	q := newQEndpoint()
	defer q.close()
	if localAgentPipe == security.SystemPipe || q.h.Address != "127.0.0.1" {
		t.Fatal("not local")
	}
	p := &qaRelay{target: q.h.Port}
	p.open(t)
	q.h.SOCKS = true
	q.h.ProxyPort = p.port
	b := &Backend{dir: t.TempDir(), now: time.Now, verify: func(context.Context) bool { return true }}
	qaRequire(b.Unlock())
	defer b.Lock()
	q.legacyRoot = mode == "legacy-root"
	id := q.prepare(b, 5)
	_, _, tok := q.live(b, id)
	if q.sessions.Load() != 1 || p.hits.Load() != 1 || q.signed.Load() != 1 {
		t.Fatal("first path")
	}
	if q.legacyRoot {
		b.verify = func(context.Context) bool { t.Fatal("root reached verification"); return false }
		if _, err := b.OpenTerminal(id, tok, 80, 25); err != denied {
			t.Fatal("legacy root terminal")
		}
		if _, err := b.PrepareAction(id, tok, Intent{Kind: "service", Action: "restart", Target: "demo.service"}); err != restricted {
			t.Fatal("legacy root management")
		}
		if q.signed.Load() != 1 || p.hits.Load() != 1 {
			t.Fatal("blocked management used ssh")
		}
		t.Log("legacy_root_prompts=0 management_signatures=0 management_connections=0")
	}
	if mode == "pty" {
		defer detachStreams()()
		b.verify = func(ctx context.Context) bool {
			b.mu.Lock()
			b.selectTab("")
			b.mu.Unlock()
			return true
		}
		if _, e := b.OpenTerminal(id, tok, 80, 25); e != denied || p.hits.Load() != 1 {
			t.Fatal("dial after revocation")
		}
		qaRequire(b.Select(id))
		tok = snapQA(b, id).token
		b.verify = func(context.Context) bool { return true }
		parent, e := b.OpenTerminal(id, tok, 80, 25)
		qaRequire(e)
		for start := time.Now(); ; {
			chunk, e := b.ReadTerminal(id, parent)
			if e != nil || time.Since(start) > 5*time.Second {
				t.Fatal("primary pane unavailable", e, q.signed.Load(), p.hits.Load())
			}
			if chunk != "" && q.signed.Load() == 2 {
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		qaRequire(b.Send(id, parent, "x\r"))
		for start := time.Now(); !q.input.Load(); time.Sleep(20 * time.Millisecond) {
			if time.Since(start) > 3*time.Second {
				t.Fatal("primary input unavailable")
			}
		}
		if snapQA(b, id).state != "在线" {
			t.Fatal("screen text triggered quarantine")
		}
		q.fault.Store(7)
		benign, e := b.SplitTerminal(id, tok, parent, 80, 25)
		qaRequire(e)
		for start := time.Now(); ; time.Sleep(20 * time.Millisecond) {
			if _, err := b.ReadTerminal(id, benign); err != nil {
				break
			}
			if time.Since(start) > 3*time.Second {
				t.Fatal("clean split did not exit")
			}
		}
		if snapQA(b, id).state != "在线" || q.signed.Load() != 3 {
			t.Fatal("false quarantine on remote output")
		}
		q.fault.Store(1)
		_, e = b.SplitTerminal(id, tok, parent, 80, 25)
		qaRequire(e)
		waitQA(t, b, id, time.Now(), "quarantined")
		if p.hits.Load() != 4 || q.signed.Load() != 3 || b.Send(id, parent, "x") != stale {
			t.Fatal("split isolation")
		}
		t.Log("late_hello_proxy_hits=0 changed_host_signatures=0 primary_revoked=true")
		return
	}
	b.mu.Lock()
	x := b.tabs[id]
	x.Until = time.Now().Add(time.Minute).UnixMilli()
	x.pending = true
	b.issueTicket(x, &proposal{Approval: Approval{Code: "fixture", Expires: time.Now().Add(time.Minute).UnixMilli()}, ctx: x.ctx})
	b.mu.Unlock()
	q.fault.Store(faults[mode])
	start := time.Now()
	t.Logf("case=%s phase=sampled", mode)
	if mode == "delayed_restart" || mode == "restart" {
		p.listener.Close()
	}
	c := p.current.Load()
	if mode == "reset" {
		c.SetLinger(0)
	}
	c.Close()
	w := waitQA(t, b, id, start, "等待重连")
	if !w.clean || w.token == tok || w.code != "network" || w.next <= time.Now().UnixMilli() {
		t.Fatal("revocation/route")
	}
	if _, e := b.claim(id, tok); e != stale {
		t.Fatal("old authorization")
	}
	t.Logf("wait_ms=%d old_grants_cleared=true", w.next-start.UnixMilli())
	expect := int64(2)
	want := "在线"
	reason := ""
	switch mode {
	case "lock":
		b.Lock()
		want = "locked"
		expect = 1
	case "cancel":
		qaRequire(b.Disconnect(id))
		want = "absent"
		expect = 1
	case "restart":
		time.Sleep(550 * time.Millisecond)
		p.open(t)
	case "delayed_restart":
		want = "已停止"
		reason = "proxy"
		expect = 1
	case "host":
		want = "quarantined"
	case "auth":
		want = "已停止"
		reason = "auth"
	case "boot", "clean":
		want = "已停止"
		reason = "unknown"
	case "exit":
		want = "已停止"
		reason = "ssh"
	case "invalid":
		want = "已停止"
		reason = "access"
	case "reset", "eof", "legacy-root":
	default:
		t.Fatal("bad mode")
	}
	v := waitQA(t, b, id, start, want)
	if !v.clean || v.token == tok || v.code != reason {
		t.Fatal("invalid terminal classification")
	}
	if mode == "delayed_restart" {
		p.open(t)
	}
	if want != "在线" {
		if want == "absent" || want == "locked" {
			time.Sleep(time.Until(time.UnixMilli(w.next).Add(1000 * time.Millisecond)))
		} else {
			time.Sleep(2900 * time.Millisecond)
		}
		if snapQA(b, id).state != want {
			t.Fatal("unexpected reactivation")
		}
	} else {
		after := v.last - p.entered.Load()
		if v.last <= start.UnixMilli() || after > 10000 || after < 0 || q.streams.Load() != 2 || q.signed.Load() != 2 {
			t.Fatal("bad restoration")
		}
		t.Logf("recovery_ms=%d after_proxy_accept_ms=%d", v.last-start.UnixMilli(), after)
	}
	if q.sessions.Load() != expect || int64(p.hits.Load()) != expect || p.invalid.Load() != 0 {
		t.Fatal("extra, missing or bypassed connection")
	}
	if q.legacyRoot && (q.signed.Load() != 2 || q.streams.Load() != 2) {
		t.Fatal("daily monitoring did not recover on its original identity")
	}
	if mode == "host" && (q.signed.Load() != 1 || q.streams.Load() != 1) {
		t.Fatal("changed host used key")
	}
	if mode == "auth" && (q.signed.Load() != 1 || q.rejects.Load() == 0 || q.streams.Load() != 1) {
		t.Fatal("unauthorized stream")
	}
	t.Logf("phase=settled proxy_hits=%d endpoint_hits=%d signatures=%d monitor_requests=%d", p.hits.Load(), q.sessions.Load(), q.signed.Load(), q.streams.Load())
	if mode == "delayed_restart" {
		qaRequire(b.Connect(id))
		q.live(b, id)
		if p.hits.Load() != 2 || q.sessions.Load() != 2 {
			t.Fatal("manual path")
		}
		t.Log("proxy_reopened=true automatic=false manual=true")
	}
	if q.unknown.Load()+q.other.Load()+q.forward.Load()+q.unexpected.Load()+q.logs.Load()+q.docker.Load()+q.settings.Load() != 0 {
		t.Fatal("extra behavior")
	}
	if _, e := b.claim(id, tok); e != stale {
		t.Fatal("old token")
	}
	t.Log("old_token_rejected=true unexpected_commands=0 forwarded_agents=0 path_bypass=0")
}
