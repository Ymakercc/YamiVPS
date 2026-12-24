package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// No operating system shell. Imprint the channel number on loopback echoes.
func (f *managedFixture) serveShell(c ssh.Channel, requests <-chan *ssh.Request, who string) {
	defer c.Close()
	finish := func() { _, _ = c.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{0})) }
	var slot int32
	for r := range requests {
		switch r.Type {
		case "exec":
			var q struct{ Text string }
			if ssh.Unmarshal(r.Payload, &q) != nil {
				return
			}
			var result string
			switch q.Text {
			case uidCommand:
				result = "1001\nviewer\n"
				if who == "root" {
					result = "0\nroot\n"
				}
			case "PATH=/usr/bin:/bin; export PATH; LC_ALL=C; export LC_ALL; " + queries["services"]:
				result = "example.service"
			default:
				r.Reply(false, nil)
				return
			}
			r.Reply(true, nil)
			io.WriteString(c, result)
			finish()
			return
		case "pty-req":
			var dims struct {
				Term       string
				W, H, X, Y uint32
				Modes      string
			}
			if ssh.Unmarshal(r.Payload, &dims) != nil || dims.Term != "xterm-256color" || dims.W != 92 || dims.H != 24 {
				r.Reply(false, nil)
				return
			}
			slot = f.pty.Add(1)
			r.Reply(true, nil)
		case "shell":
			if slot == 0 || len(r.Payload) != 0 {
				r.Reply(false, nil)
				return
			}
			f.shellCount.Add(1)
			r.Reply(true, nil)
			go func() {
				buf := make([]byte, 8192)
				for {
					n, e := c.Read(buf)
					if n > 0 {
						f.letters.Add(int32(n))
						if string(buf[:n]) == "bye" {
							finish()
							c.Close()
							return
						}
						if _, err := fmt.Fprintf(c, "%d:%s", slot, buf[:n]); err != nil {
							return
						}
					}
					if e != nil {
						return
					}
				}
			}()
		case "window-change":
			var dims struct{ W, H, X, Y uint32 }
			if ssh.Unmarshal(r.Payload, &dims) == nil && dims.W == 75 && dims.H == 20 {
				f.resized.Add(1)
			}
		default:
			r.Reply(false, nil)
		}
	}
}

type loopShell struct {
	*ShellDesk
	m                 *Management
	f                 *managedFixture
	id, token, view   string
	visible, approved bool
}

func testShell(t *testing.T, user, method string) *loopShell {
	t.Helper()
	m, f, id := mockManaged(t, "shell", user, method)
	check(t, m.Connect(id, user == "root"))
	s, e := m.Status()
	check(t, e)
	a := &loopShell{m: m, f: f, id: id, token: s.Token, visible: true, approved: true}
	a.ShellDesk = &ShellDesk{b: m.b, front: func() bool { return a.visible }, confirm: func(_ context.Context, h ManagedProfile, name, text string) bool {
		return a.approved && h.User == user && h.ID == id && name != ""
	}}
	_, e = m.Read(id, s.Token, "services", "")
	check(t, e)
	a.view, e = a.Page(id, s.Token, 1, true)
	check(t, e)
	if f.pty.Load() != 0 {
		t.Fatal("implicit pty")
	}
	return a
}
func (a *loopShell) open(t *testing.T, parent string) string {
	t.Helper()
	k, e := a.Open(a.id, a.token, a.view, parent, 92, 24)
	check(t, e)
	return k
}
func (a *loopShell) focus(t *testing.T, key string, n uint32) string {
	t.Helper()
	k, e := a.Focus(a.id, a.token, a.view, key, n)
	check(t, e)
	return k
}
func (a *loopShell) read(t *testing.T, k string, seq uint32, want string) {
	t.Helper()
	until := time.Now().Add(3 * time.Second)
	for time.Now().Before(until) {
		r, e := a.Read(a.id, a.token, a.view, k)
		check(t, e)
		if r.End {
			if want != "" || r.Failed {
				t.Fatal("unexpected EOF")
			}
			return
		}
		if r.Data != "" {
			data, e := base64.StdEncoding.DecodeString(r.Data)
			check(t, e)
			if string(data) != want || r.Sequence != seq {
				t.Fatal("misrouted output")
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("output timeout")
}
func refuseShell(t *testing.T, e error) {
	t.Helper()
	if e == nil {
		t.Fatal("unexpected approval")
	}
}
func TestShellPanes(t *testing.T) {
	for _, user := range []string{"viewer", "root"} {
		for _, method := range []string{"password", "agent"} {
			t.Run(user+"-"+method, func(t *testing.T) {
				a := testShell(t, user, method)
				id, token, v := a.id, a.token, a.view
				a.approved = false
				_, e := a.Open(id, token, v, "", 92, 24)
				refuseShell(t, e)
				if a.f.pty.Load() != 0 {
					t.Fatal("cancelled PTY")
				}
				a.approved = true
				first := a.open(t, "")
				a.approved = false
				_, e = a.Open(id, token, v, first, 92, 24)
				refuseShell(t, e)
				if a.f.pty.Load() != 1 {
					t.Fatal("split not independent")
				}
				a.approved = true
				second := a.open(t, first)
				_, e = a.Open(id, token, v, first, 92, 24)
				refuseShell(t, e)
				focus := a.focus(t, first, 1)
				send := func(k, f string, seq uint32, text string) error { return a.Send(id, token, v, k, f, seq, text, false) }
				check(t, send(first, focus, 1, "中文"))
				a.read(t, first, 1, "1:中文")
				refuseShell(t, send(first, focus, 1, "repeat"))
				refuseShell(t, send(second, focus, 1, "other"))
				refuseShell(t, a.Send("wrong", token, v, first, focus, 2, "cross", false))
				refuseShell(t, a.Send(id, "wrong", v, first, focus, 2, "cross", false))
				other := a.focus(t, second, 2)
				refuseShell(t, send(first, focus, 2, "late"))
				_, e = a.Focus(id, token, v, first, 1)
				refuseShell(t, e)
				check(t, send(second, other, 1, "test"))
				a.read(t, second, 1, "2:test")
				check(t, a.Resize(id, token, v, second, 1, 75, 20))
				refuseShell(t, a.Resize(id, token, v, second, 1, 75, 20))
				a.visible = false
				refuseShell(t, send(second, other, 2, "blur"))
				a.visible = true
				refuseShell(t, send(second, other, 2, "late"))
				_, e = a.Page(id, token, 2, false)
				check(t, e)
				refuseShell(t, send(second, other, 2, "hidden"))
				_, e = a.Page(id, token, 1, true)
				refuseShell(t, e)
				_, e = a.m.Read(id, token, "services", "")
				check(t, e)
				a.view, e = a.Page(id, token, 3, true)
				check(t, e)
				other = a.focus(t, second, 3)
				check(t, a.Send(id, token, a.view, second, other, 2, "bye", false))
				a.read(t, second, 2, "")
				if a.f.shellCount.Load() != 2 || a.f.connections.Load() != 2 || a.f.resized.Load() != 1 || a.f.letters.Load() != 13 {
					t.Fatal("channel or input count")
				}
				if method == "password" && a.f.sends.Load() != 1 || method == "agent" && a.f.sends.Load() != 0 {
					t.Fatal("login replay")
				}
				a.Close(id, token, first)
				_, e = a.Read(id, token, a.view, first)
				refuseShell(t, e)
			})
		}
	}
}
func TestShellPaste(t *testing.T) {
	a := testShell(t, "viewer", "password")
	k := a.open(t, "")
	focus := a.focus(t, k, 1)
	paste := func(seq uint32, text string) error { return a.Send(a.id, a.token, a.view, k, focus, seq, text, true) }
	for _, text := range []string{"\n\r", "a\tb", "a\u202e", "a\u2028", "a\x1b[201~", strings.Repeat("x", 4097), strings.Repeat("\n", 32)} {
		refuseShell(t, paste(1, text))
	}
	a.approved = false
	refuseShell(t, paste(1, "one\ntwo"))
	a.approved = true
	refuseShell(t, paste(2, "stale"))
	focus = a.focus(t, k, 2)
	check(t, paste(2, "synthetic-text\nsecond"))
	a.read(t, k, 1, "1:synthetic-text\rsecond")
	raw, e := json.Marshal(a.b.data.book)
	check(t, e)
	if strings.Contains(string(raw), "synthetic-text") || a.f.letters.Load() != 21 {
		t.Fatal("persisted or duplicated")
	}
}
func TestShellRevoke(t *testing.T) {
	for _, action := range []string{"disconnect", "lock", "expiry", "page", "conflict"} {
		t.Run(action, func(t *testing.T) {
			a := testShell(t, "root", "password")
			key := a.open(t, "")
			ticket := a.focus(t, key, 1)
			b := a.b
			b.verify = func(ctx context.Context) bool {
				switch action {
				case "disconnect":
					a.m.Disconnect()
				case "lock":
					b.Lock()
				case "page":
					_, _ = a.Page(a.id, a.token, 2, false)
				case "expiry":
					b.mu.Lock()
					b.checkManaged(b.managed.until)
					b.mu.Unlock()
				case "conflict":
					b.mu.Lock()
					prior, bad := b.conflictingHost(b.managed.host.target(), "different")
					if bad {
						b.quarantine(prior)
					}
					b.mu.Unlock()
				}
				return true
			}
			_, e := a.Open(a.id, a.token, a.view, key, 92, 24)
			refuseShell(t, e)
			refuseShell(t, a.Send(a.id, a.token, a.view, key, ticket, 1, "old", false))
			if a.f.pty.Load() != 1 || a.f.letters.Load() != 0 {
				t.Fatal("late approval")
			}
		})
	}
}
func TestShellBackpressure(t *testing.T) {
	p := &managedPane{output: newPaneBuffer()}
	done := make(chan error, 1)
	go func() { _, e := p.Write(make([]byte, 512<<10)); done <- e }()
	deadline := time.Now().Add(time.Second)
	size := func() int { p.output.mu.Lock(); defer p.output.mu.Unlock(); return len(p.output.data) }
	for size() < paneUnread && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if size() != paneUnread {
		t.Fatal("missing backpressure")
	}
	p.output.close()
	select {
	case e := <-done:
		if e != io.ErrClosedPipe {
			t.Fatal(e)
		}
	case <-time.After(time.Second):
		t.Fatal("close blocked")
	}
}
func TestShellSwitchSession(t *testing.T) {
	a := testShell(t, "viewer", "password")
	old := a.open(t, "")
	lease := a.focus(t, old, 1)
	a.m.Disconnect()
	check(t, a.m.Connect(a.id, false))
	state, e := a.m.Status()
	check(t, e)
	if state.Token == a.token {
		t.Fatal("grant reused")
	}
	view, e := a.Page(a.id, state.Token, 1, true)
	check(t, e)
	next, e := a.Open(a.id, state.Token, view, "", 92, 24)
	check(t, e)
	if next == old || view == a.view {
		t.Fatal("pane or page reused")
	}
	refuseShell(t, a.Send(a.id, a.token, a.view, old, lease, 1, "late", false))
	refuseShell(t, a.Send(a.id, state.Token, view, next, lease, 1, "late", false))
	_, e = a.Read(a.id, state.Token, view, old)
	refuseShell(t, e)
	if a.f.letters.Load() != 0 || a.f.sends.Load() != 2 {
		t.Fatal("session bleed")
	}
}
func TestShellInterruptedPaste(t *testing.T) {
	a := testShell(t, "root", "agent")
	original := a.b.verify
	a.b.verify = func(context.Context) bool { return false }
	_, e := a.Open(a.id, a.token, a.view, "", 92, 24)
	refuseShell(t, e)
	if a.f.pty.Load() != 0 {
		t.Fatal("cancelled hello")
	}
	a.b.verify = original
	key := a.open(t, "")
	focus := a.focus(t, key, 1)
	a.confirm = func(ctx context.Context, h ManagedProfile, name, body string) bool {
		if name != "终端 1" || body != "first\nsecond\n" {
			t.Fatal("wrong preview")
		}
		_, e := a.Page(a.id, a.token, 2, false)
		check(t, e)
		if ctx.Err() == nil {
			t.Fatal("stale confirmation")
		}
		return true
	}
	refuseShell(t, a.Send(a.id, a.token, a.view, key, focus, 1, "first\nsecond\n", true))
	if a.f.letters.Load() != 0 {
		t.Fatal("late paste")
	}
}

func TestShellDisconnectNoReplay(t *testing.T) {
	a := testShell(t, "viewer", "agent")
	k := a.open(t, "")
	f := a.focus(t, k, 1)
	check(t, a.b.managed.client.Close())
	limit := time.Now().Add(2 * time.Second)
	for {
		state, e := a.m.Status()
		check(t, e)
		if state.Active == "" {
			break
		}
		if time.Now().After(limit) {
			t.Fatal("still active")
		}
		time.Sleep(time.Millisecond)
	}
	refuseShell(t, a.Send(a.id, a.token, a.view, k, f, 1, "retry", false))
	if a.f.connections.Load() != 2 || a.f.letters.Load() != 0 {
		t.Fatal("reconnected")
	}
}
