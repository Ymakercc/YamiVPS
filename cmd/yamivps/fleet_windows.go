package main

import (
	"context"
	"errors"
	"time"

	"github.com/Ymakercc/YamiVPS/internal/monitoring"
	sshclient "github.com/Ymakercc/YamiVPS/internal/ssh"
)

const fleetLimit = 5

type SwapUsage = monitoring.SwapUsage
type FleetRow struct {
	Alerts, Level                              int
	ID, Status                                 string
	Connection                                 uint64
	Extended, Occupied, Fresh, Measuring       bool
	At, DiskAt, MeasuredAt, Latency, NextProbe int64
	CPU, Memory, Disk, Up, Down                float64
	Swap                                       *SwapUsage
}
type Fleet struct {
	Due        DueSummary
	AlertCount int
	Locked     bool
	Current    string
	At         int64
	Rows       []FleetRow // monitoring profiles
	Managed    []FleetRow // open management connections
}

func (r *FleetRow) read(a Sample, now int64, online bool) {
	r.At = a.At
	r.Fresh = online && a.At <= now && now-a.At <= 10000
	if !r.Fresh {
		return
	}
	r.CPU, r.Memory, r.Up, r.Down = a.CPU, a.Memory, a.Up, a.Down
	r.DiskAt = a.DiskAt
	if a.DiskAt <= now && now-a.DiskAt <= 65000 {
		r.Disk = a.Disk
	}
	if a.Swap != nil {
		v := *a.Swap
		r.Swap = &v
	}
}
func (r *FleetRow) count(facts map[string]int) {
	if n := facts[r.ID]; n > 0 {
		r.Alerts += n
		r.Level = 3
	}
}

// No network, signing, activity refresh, authority tokens, raw errors or time series.
func (b *Backend) FleetSnapshot() Fleet {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return Fleet{Locked: true}
	}
	now := b.now()
	f := Fleet{Due: b.billing.summary, AlertCount: b.alertCount(), Current: b.active, At: now.UnixMilli(), Rows: make([]FleetRow, 0, len(b.data.Hosts))}
	facts := map[string]int{}
	for _, i := range b.alerts.recent {
		if i.Rule == "oom" && i.Action == "新增" && !i.Ack {
			facts[i.Host]++
		}
	}
	for _, h := range b.data.Hosts {
		r := FleetRow{ID: h.ID, Status: "未连接", CPU: -1, Memory: -1, Disk: -1, Up: -1, Down: -1}
		if b.isolated[h.ID] {
			r.Status = "身份异常"
		} else if t := b.tabs[h.ID]; t != nil {
			r.Alerts, r.Level = t.engine.alertLevel()
			r.Status = t.Status
			r.Connection = t.connection
			r.Occupied = true
			r.Extended = t.extended
			r.Measuring = t.probeCancel != nil || t.autoCancel != nil
			if !t.probeAt.IsZero() {
				r.NextProbe = t.probeAt.Add(time.Minute).UnixMilli()
			}
			if !t.measuredAt.IsZero() {
				r.MeasuredAt = t.measuredAt.UnixMilli()
				r.Latency = t.latency
			}
			if n := len(t.Samples); n > 0 {
				a := t.Samples[n-1]
				r.read(a, f.At, t.Status == "在线")
			}
			if t.Status == "在线" && !r.Fresh {
				r.Status = "数据过期"
			}
		}
		r.count(facts)
		f.Rows = append(f.Rows, r)
	}
	for s := range b.openSessions() {
		if s.client == nil && !s.recovering {
			continue
		}
		r := FleetRow{ID: s.id, Status: "在线", Connection: s.monitor.connection, Extended: true, Occupied: true, CPU: -1, Memory: -1, Disk: -1, Up: -1, Down: -1}
		if s.recovering {
			r.Status = "重连中"
		}
		r.Alerts, r.Level = s.monitor.engine.alertLevel()
		if s.monitor.last != nil {
			r.read(*s.monitor.last, f.At, s.client != nil)
		}
		r.count(facts)
		f.Managed = append(f.Managed, r)
	}
	return f
}

// A separate transition invalidates all foreground authority, even when
// the user returns to the same host immediately afterwards.
func (b *Backend) EnterFleet(id, token string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return locked
	}
	t := b.tabs[id]
	if b.busy || t == nil || b.active != id || t.Token != token {
		return stale
	}
	b.selectTab("")
	return nil
}

// Extended counters are allowed for this connection only. A fresh Hello
// session resumes the legacy stream, never a previously selected extension.
func (b *Backend) ConnectExtended(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return locked
	}
	if b.busy || b.active != "" {
		return denied
	}
	return b.startMonitor(id, "", true)
}

func (t *tab) cancelProbe() {
	if t.probeCancel != nil {
		t.probeCancel()
	}
}

// One explicit, fixed daily-account query. Its public connection number is
// only a stale-result check. No arbitrary command, role or route is accepted.
const echoProbe = "printf YV-PONG"

func (b *Backend) MeasureSSH(id string, connection uint64) error {
	b.mu.Lock()
	if !b.alive() {
		b.mu.Unlock()
		return locked
	}
	t := b.tabs[id]
	if b.active != "" || b.busy || b.checking || t == nil || t.connection != connection || t.ctx.Err() != nil ||
		t.Status != "在线" || len(t.Samples) == 0 || t.pending || t.ticket != nil || t.probeCancel != nil || t.autoCancel != nil || b.probes >= 2 {
		b.mu.Unlock()
		return stale
	}
	now := b.now()
	age := now.UnixMilli() - t.Samples[len(t.Samples)-1].At
	if age < 0 || age > 10000 {
		b.mu.Unlock()
		return stale
	}
	if !t.probeAt.IsZero() && now.Sub(t.probeAt) < time.Minute {
		b.mu.Unlock()
		return errors.New("同一会话每分钟只能手动测量一次")
	}
	ctx, cancel := context.WithTimeout(t.ctx, 10*time.Second)
	defer cancel()
	t.probeAt = now
	t.probeCancel = cancel
	t.measuredAt = time.Time{}
	b.probes++
	b.mu.Unlock()

	start := time.Now()
	reply, e := request(ctx, t.saved, echoProbe, false)
	ms := max(int64(1), time.Since(start).Milliseconds())
	b.mu.Lock()
	defer b.mu.Unlock()
	b.probes--
	t.probeCancel = nil
	if !b.running() || b.tabs[id] != t || t.connection != connection || t.ctx.Err() != nil {
		return stale
	}
	if e == sshclient.ErrHost {
		b.quarantine(t.saved)
		_ = b.audit(id, "SSH 耗时", "指纹异常")
		return sshclient.ErrHost
	}
	if ctx.Err() == context.Canceled || b.active != "" || t.Status != "在线" {
		return stale
	}
	if ctx.Err() != nil || e != nil || reply != "YV-PONG" {
		b.cycle(t, b.now()).latency(0)
		if b.audit(id, "SSH 耗时", "未完成") != nil {
			return unavailable
		}
		return errors.New("SSH 请求未完成，请核对连接路径及只读账户的命令限制")
	}
	t.measuredAt = b.now()
	t.latency = ms
	c := b.cycle(t, t.measuredAt)
	c.latency(ms)
	b.commit(c)
	return b.audit(id, "SSH 耗时", "成功")
}
