package main

import (
	"bufio"
	"context"
	"iter"
	"math"
	"strings"
	"time"

	"github.com/Ymakercc/YamiVPS/internal/monitoring"
	"golang.org/x/crypto/ssh"
)

// Every open management connection also feeds the history and the alert rules.
// The samples come over the connection that is already open, as the login
// account, from the fixed collector that monitoring profiles use. There is no
// extra login, and nothing is collected without a connection.
type hostMonitor struct {
	engine     engine
	last       *Sample
	connection uint64
	seen       bool // at least one sample since the connection was opened
	byUser     bool // the person closed the connection
}

func (h *hostMonitor) fresh(now time.Time) bool {
	if h.last == nil {
		return false
	}
	age := now.UnixMilli() - h.last.At
	return age >= 0 && age <= 10000
}

// monitored yields every source of samples: monitoring profiles in use and
// open management connections. Profile IDs are unique across both lists.
func (b *Backend) monitored() iter.Seq2[string, *engine] {
	return func(yield func(string, *engine) bool) {
		for id, t := range b.tabs {
			if !yield(id, &t.engine) {
				return
			}
		}
		for s := range b.openSessions() {
			if !yield(s.id, &s.monitor.engine) {
				return
			}
		}
	}
}
func (b *Backend) openSessions() iter.Seq[*managedSession] {
	return func(yield func(*managedSession) bool) {
		if s := b.managed; s != nil && !yield(s) {
			return
		}
		for _, s := range b.parked {
			if !yield(s) {
				return
			}
		}
	}
}
func (b *Backend) engineOf(id string) *engine {
	for host, e := range b.monitored() {
		if host == id {
			return e
		}
	}
	return nil
}

// freshness also returns the connection number, which is zero for management
// connections because they have no scheduled probes.
func (b *Backend) freshness(id string) (bool, uint64) {
	now := b.now()
	if t := b.tabs[id]; t != nil {
		return t.fresh(now), t.connection
	}
	for s := range b.openSessions() {
		if s.id == id {
			return s.client != nil && s.monitor.fresh(now), 0
		}
	}
	return false, 0
}

// known accepts any saved profile, for views that only use local records.
func (b *Backend) known(id string) bool { return b.index(id) >= 0 || b.managedIndex(id) >= 0 }

func (b *Backend) rules(id string, e *engine, now time.Time) *cycle {
	e.host = id
	return &cycle{engine: e, cfg: b.data.Alerts, now: now}
}

// linkLost records a connection that ended without the person asking for it.
func (b *Backend) linkLost(s *managedSession) {
	if b.data == nil || !s.monitor.seen {
		return
	}
	now := b.now()
	c := b.rules(s.id, &s.monitor.engine, now)
	c.gap("连接已中断")
	c.observe(alarmKey{"link", ""}, reading{1, "非主动丢失管理连接", true, false})
	b.commit(c)
	s.monitor.last = nil
	b.recordHistory(s.id, hDown, now.UnixMilli(), Sample{})
}

// endMonitor closes the records of a session that is about to be removed.
func (b *Backend) endMonitor(s *managedSession) {
	if b.data == nil || !s.monitor.seen {
		return
	}
	now := b.now()
	c := b.rules(s.id, &s.monitor.engine, now)
	c.closeRule("", "会话已结束")
	b.commit(c)
	state := hStopped
	if s.monitor.byUser {
		state = hManual
	}
	b.recordHistory(s.id, state, now.UnixMilli(), Sample{})
	s.monitor = hostMonitor{}
}

var collector = "PATH=/usr/bin:/bin; export PATH\n" + strings.TrimSpace(extendedScript)
var samplePause = 5 * time.Second

// monitor keeps one collector running for as long as this transport lives. A
// host that never produces a valid sample is left alone after three attempts.
func (b *Backend) monitor(s *managedSession, client *ssh.Client) {
	failed := 0
	for {
		if b.collect(s, client) {
			failed = 0
		} else if failed++; failed == 3 {
			return
		}
		b.mu.Lock()
		live := b.holds(s) && s.client == client
		if live && s.monitor.seen {
			c := b.rules(s.id, &s.monitor.engine, b.now())
			c.gap("采样已中断")
			b.commit(c)
		}
		b.mu.Unlock()
		if !live {
			return
		}
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(samplePause):
		}
	}
}

// collect runs one collector and reports whether it produced a sample.
func (b *Backend) collect(s *managedSession, client *ssh.Client) bool {
	ch, e := client.NewSession()
	if e != nil {
		return false
	}
	defer ch.Close()
	stop := context.AfterFunc(s.ctx, func() { ch.Close() })
	defer stop()
	out, e := ch.StdoutPipe()
	if e != nil || ch.Start(collector) != nil {
		return false
	}
	watch := time.AfterFunc(20*time.Second, func() { ch.Close() })
	defer watch.Stop()
	lines := bufio.NewScanner(out)
	lines.Buffer(make([]byte, 1024), monitoring.SampleLimit)
	var prev monitoring.Counters
	var up uint64
	online := false
	for lines.Scan() {
		now := b.now()
		line := lines.Text()
		if !strings.HasPrefix(line, "YV2 ") {
			break
		}
		a, next, e := nextSample(line, prev, up, now)
		if e != nil {
			break
		}
		prev, up = next, a.Uptime
		watch.Reset(14 * time.Second)
		b.mu.Lock()
		if !b.holds(s) || s.client != client {
			b.mu.Unlock()
			break
		}
		h := &s.monitor
		if !online {
			online, h.seen = true, true
			b.nextConnection++
			h.connection = b.nextConnection
		}
		h.last = &a
		b.recordHistory(s.id, hOnline, a.At, a)
		c := b.rules(s.id, &h.engine, now)
		c.sample(a, next.Boot, next.Extra)
		b.commit(c)
		b.mu.Unlock()
	}
	return online
}

// nextSample parses one line of a running collector. Samples of one run must
// move forward, and rates are dropped after a pause or a clock change.
func nextSample(line string, prev monitoring.Counters, up uint64, now time.Time) (Sample, monitoring.Counters, error) {
	a, c, e := monitoring.Parse(line, prev, now)
	if e != nil {
		return a, prev, e
	}
	if !prev.At.IsZero() {
		if a.Uptime <= up || !now.After(prev.At) {
			return a, prev, monitoring.ErrFormat
		}
		if a.Uptime-up > 10 || math.Abs(float64(now.UnixMilli()-prev.At.UnixMilli())-float64(now.Sub(prev.At).Milliseconds())) > 2000 {
			a.CPU, a.Up, a.Down = -1, -1, -1
		}
	}
	return a, c, nil
}
