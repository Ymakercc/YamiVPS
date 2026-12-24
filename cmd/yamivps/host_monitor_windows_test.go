package main

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func monitorFixture(t *testing.T, method string) (*Management, *managedFixture, string, *atomic.Int64) {
	t.Helper()
	m, f, id := mockManaged(t, "ok", "viewer", method)
	f.patient = true
	m.collect = m.b.monitor
	pause := samplePause
	samplePause = 10 * time.Millisecond
	t.Cleanup(func() { samplePause = pause })
	m.b.mu.Lock()
	m.b.now = time.Now
	m.b.mu.Unlock()
	balance(t, m.b)
	// Uptime moves on with every line, like the real collector.
	up, kills := new(atomic.Int64), new(atomic.Int64)
	f.samples = func() string {
		n := up.Add(1)
		return fmt.Sprintf("YV2 12345678-1234-1234-1234-123456789012 %d %d 1000 600 100 45 400 900 %d 100 40 0 1 1 %d 0.0 Linux 6", 100+10*n, 80+8*n, 100+n, kills.Load())
	}
	check(t, m.Connect(id, false))
	t.Cleanup(m.Disconnect)
	waitFor(t, "no samples", func() bool {
		ok, _ := hostFresh(m.b, id)
		return ok
	})
	return m, f, id, kills
}
func hostFresh(b *Backend, id string) (bool, uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.freshness(id)
}

// An open management connection fills the history, the overview and the rules
// without another login, and also while it is parked or behind a screen lock.
func TestHostMonitor(t *testing.T) {
	m, f, id, kills := monitorFixture(t, "agent")
	b := m.b
	logins := f.signers.Load()
	fleet := b.FleetSnapshot()
	if len(fleet.Managed) != 1 || !fleet.Managed[0].Fresh || fleet.Managed[0].Memory != 40 || fleet.Managed[0].Swap == nil || fleet.Rows == nil || len(fleet.Rows) != 0 {
		t.Fatal(fleet)
	}
	st, e := m.Status()
	check(t, e)
	check(t, m.Switch(id, st.Token, "", ""))
	var v PerformanceView
	waitFor(t, "no history", func() bool {
		v, e = b.PerformanceHistory(id, 1, 0)
		return e == nil && v.Online > 0
	})
	check(t, b.ChangeHistory(id, v.Revision, "policy", 7))
	b.mu.Lock()
	if b.data.Performance.Streams[id] == "" || !b.data.Performance.valid() {
		t.Fatal("no saved series")
	}
	b.mu.Unlock()
	b.LockScreen()
	kills.Store(1)
	waitFor(t, "no event behind the screen lock", func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.alertCount() == 1
	})
	check(t, b.Unlock())
	p, e := b.AlertPanel(id, 0, false)
	check(t, e)
	if !p.Fresh || p.Connection != 0 || len(p.Entries) != 1 || p.Entries[0].Rule != "oom" || p.Entries[0].Host != id {
		t.Fatal(p)
	}
	check(t, b.AlertAction(id, p.Entries[0].ID, "确认", p.Entries[0].Changed))
	check(t, b.SaveRule(id, "cpu", p.Revision, Rule{High: 70, Low: 60, Hold: 60, Clear: 60}, false))
	if f.signers.Load() != logins {
		t.Fatal("another login")
	}
	rejectOp(t, b.SetWatch(id, p.Revision, 0, WatchPlan{SSH: true}, true))
	// A closed connection is not an outage, and nothing remains of a removed host.
	m.Disconnect()
	b.mu.Lock()
	if b.hist.tracks[id].state != hManual || b.alertCount() != 0 {
		t.Fatal(b.hist.tracks[id].state)
	}
	b.mu.Unlock()
	check(t, m.Remove(id))
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.data.Performance.Streams[id] != "" || b.data.Alerts.Hosts[id] != nil || b.hist.tracks[id] != nil {
		t.Fatal("leftover")
	}
}

func TestHostMonitorOutage(t *testing.T) {
	for _, method := range []string{"agent", "password"} {
		t.Run(method, func(t *testing.T) {
			fastReconnect(t, 50*time.Millisecond, 50*time.Millisecond)
			m, _, id, _ := monitorFixture(t, method)
			b := m.b
			b.mu.Lock()
			b.managed.client.Close()
			b.mu.Unlock()
			events := func() string {
				p, e := b.AlertPanel(id, 0, true)
				check(t, e)
				var out []string
				for _, i := range p.Entries {
					out = append(out, i.Rule+i.Action)
				}
				return strings.Join(out, " ")
			}
			want, state := "link恢复 link触发", hOnline
			if method == "password" { // needs the person to come back
				want, state = "link会话已结束 link触发", hStopped
			}
			waitFor(t, "events", func() bool { return events() == want })
			b.mu.Lock()
			defer b.mu.Unlock()
			if got := b.hist.tracks[id].state; got != state {
				t.Fatal(got)
			}
		})
	}
}

// A host that cannot be sampled is left alone and never looks like an outage.
func TestHostMonitorUnsupported(t *testing.T) {
	m, f, id := mockManaged(t, "ok", "viewer", "agent")
	pause := samplePause
	samplePause = time.Millisecond
	defer func() { samplePause = pause }()
	var runs atomic.Int32
	f.samples = func() string { runs.Add(1); return "unexpected" }
	balance(t, m.b)
	check(t, m.Connect(id, false))
	defer m.Disconnect()
	done := make(chan struct{})
	go func() { m.b.monitor(m.b.managed, m.b.managed.client); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("still trying")
	}
	m.Disconnect()
	if m.b.hist.tracks[id] != nil || len(m.b.alerts.recent) != 0 {
		t.Fatal("recorded")
	}
}
