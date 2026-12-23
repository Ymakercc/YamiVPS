package main

import (
	"net"
	"testing"
	"time"
)

func TestWorkspaceTwoSessions(t *testing.T) {
	m, f, a := mockManaged(t, "files", "viewer", "password")
	defer m.Disconnect()
	check(t, m.Connect(a, false))
	first, e := m.Status()
	check(t, e)
	p := first.Hosts[0].ManagedProfile
	p.ID = ""
	other, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	check(t, e)
	defer other.Close()
	go func() {
		for {
			c, err := other.Accept()
			if err != nil {
				return
			}
			go f.serve(c, f.key)
		}
	}()
	p.Port = other.Addr().(*net.TCPAddr).Port
	second, e := m.Save(p)
	check(t, e)
	if e = m.Switch(a, "wrong", "", ""); e == nil {
		t.Fatal("stale navigation")
	}
	check(t, m.Switch(a, first.Token, "", ""))
	if _, e = m.Read(a, first.Token, "files", "/"); e == nil {
		t.Fatal("parked read")
	}
	if e = m.Connect(a, false); e == nil {
		t.Fatal("duplicate login")
	}
	check(t, m.Connect(second, false))
	both, e := m.Status()
	check(t, e)
	if len(both.Sessions) != 2 || both.Active != second || f.hello.Load() != 2 {
		t.Fatal("missing independent login")
	}
	if e = m.Switch(second, both.Token, a, both.Sessions[1].Instance); e == nil {
		t.Fatal("cross-host activation")
	}
	check(t, m.Switch(second, both.Token, a, first.Sessions[0].Instance))
	now, e := m.Status()
	check(t, e)
	if now.Until != first.Until || now.Token == first.Token || now.Active != a || f.hello.Load() != 2 {
		t.Fatal("lease changed or token reused")
	}
	if _, e = m.Read(a, first.Token, "files", "/"); e == nil {
		t.Fatal("old token revived")
	}
	if _, e = m.Read(second, now.Token, "files", "/"); e == nil {
		t.Fatal("wrong host")
	}
	_, e = m.Read(a, now.Token, "files", "/")
	check(t, e)
	if e = m.CloseTab(a, both.Sessions[1].Instance); e == nil {
		t.Fatal("wrong close")
	}
	check(t, m.CloseTab(second, both.Sessions[1].Instance))
	left, e := m.Status()
	check(t, e)
	if len(left.Sessions) != 1 || left.Token != now.Token {
		t.Fatal("wrong session closed")
	}
	check(t, m.Switch(a, left.Token, "", ""))
	b := m.b
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.parked[a]
	b.lock()
	if s.ctx.Err() == nil || len(b.parked) != 0 {
		t.Fatal("parked session survived lock")
	}
}

func TestWorkspaceParkedRevocation(t *testing.T) {
	for _, reason := range []string{"deadline", "rollback", "conflict", "disconnect", "monitor"} {
		t.Run(reason, func(t *testing.T) {
			user := "viewer"
			if reason == "deadline" {
				user = "root"
			}
			m, _, id := mockManaged(t, "ok", user, "password")
			defer m.Disconnect()
			check(t, m.Connect(id, user == "root"))
			state, e := m.Status()
			check(t, e)
			check(t, m.Switch(id, state.Token, "", ""))
			b := m.b
			b.mu.Lock()
			defer b.mu.Unlock()
			s := b.parked[id]
			switch reason {
			case "deadline":
				b.checkManaged(s.until)
			case "rollback":
				b.checkManaged(s.last.Add(-time.Second))
			case "conflict":
				b.quarantine(saved{Profile: s.host.target()})
			case "disconnect":
				b.endManaged()
			case "monitor":
				b.selectTab("other")
				b.checkManaged(b.now())
				b.selectTab("")
				b.checkManaged(b.now())
				if s.ctx.Err() != nil || b.parked[id] != s || s.token != "" {
					t.Fatal("monitor switch")
				}
				return
			}
			if s.ctx.Err() == nil || b.parked[id] != nil {
				t.Fatal("not revoked")
			}
		})
	}
}
