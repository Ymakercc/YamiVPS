package main

import (
	"errors"
	"maps"
	"slices"
	"sort"
	"time"
)

type alertStore struct {
	revision string
	recent   []Incident
	notify   notificationGate
}
type AlertPanel struct {
	Isolated                   []string
	Revision, Status, Delivery string
	Rules                      Rules
	Overrides                  []string
	Plan                       WatchPlan
	Enabled, Notify, Fresh     bool
	Connection                 uint64
	Unknown                    []string
	Entries                    []Incident
	Total, Active, Merged      int
}

func (b *Backend) cycle(t *tab, now time.Time) *cycle {
	return b.rules(t.ID, &t.engine, now)
}
func (b *Backend) commit(c *cycle) {
	for _, tr := range c.changes {
		i := tr.Incident
		if i.ID == "" {
			i.ID = randomID()
			if i.Action == "触发" && c.engine != nil {
				if s := c.tracks[alarmKey{i.Rule, i.Object}]; s != nil && s.active != nil && s.active.ID == "" {
					s.active.ID = i.ID
				}
			}
		}
		b.historyEvent(i)
		b.alerts.recent = append(b.alerts.recent, i)
		if len(b.alerts.recent) > 500 {
			b.alerts.recent = slices.Clone(b.alerts.recent[1:])
		}
		if b.data.Alerts.Notify && i.Muted <= i.Changed && b.alerts.notify.accept(i, tr.at) {
			b.deliver(i)
		}
	}
}
func (b *Backend) forgetAlerts(id string) {
	delete(b.data.Alerts.Hosts, id)
	delete(b.data.Alerts.Choices, id)
	b.alerts.recent = slices.DeleteFunc(b.alerts.recent, func(i Incident) bool { return i.Host == id })
	b.alerts.revision = ""
}
func (e *engine) alertLevel() (int, int) {
	count, level := 0, 0
	for _, s := range e.tracks {
		if i := s.active; i != nil {
			count++
			level = max(level, i.Level)
		}
	}
	return count, level
}
func (b *Backend) alertCount() int {
	n := 0
	for _, e := range b.monitored() {
		v, _ := e.alertLevel()
		n += v
	}
	for _, i := range b.alerts.recent {
		if i.Rule == "oom" && !i.Ack && i.Action == "新增" {
			n++
		}
	}
	return n
}
func (b *Backend) AlertPanel(id string, page int, history bool) (AlertPanel, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return AlertPanel{}, locked
	}
	if page < 0 || page > 6 || id != "" && !b.known(id) {
		return AlertPanel{}, stale
	}
	if b.alerts.revision == "" {
		b.alerts.revision = randomID()
	}
	cfg := b.data.Alerts
	p := AlertPanel{Revision: b.alerts.revision, Rules: Rules{}, Notify: cfg.Notify, Merged: b.alerts.notify.merged, Delivery: b.alerts.notify.status, Active: b.alertCount()}
	for _, k := range ruleKeys {
		p.Rules[k] = cfg.rule(id, k)
		if _, ok := cfg.Hosts[id][k]; ok {
			p.Overrides = append(p.Overrides, k)
		}
	}
	for _, h := range b.data.Hosts {
		if b.isolated[h.ID] {
			p.Isolated = append(p.Isolated, h.ID)
		}
	}
	for _, h := range b.data.Managed {
		if b.isolated[h.ID] {
			p.Isolated = append(p.Isolated, h.ID)
		}
	}
	var entries []Incident
	if id != "" {
		p.Plan = cfg.Choices[id].clone()
	}
	for host, e := range b.monitored() {
		if id != "" && id != host {
			continue
		}
		fresh, connection := b.freshness(host)
		if id == host {
			p.Fresh = fresh
			if fresh {
				p.Connection = connection
			}
			if t := b.tabs[host]; t != nil {
				p.Enabled, p.Status = t.watching, t.checkStatus
			}
		}
		for k, s := range e.tracks {
			if id == host && s.unknown != "" {
				p.Unknown = append(p.Unknown, k.rule+"|"+k.object+"|"+s.unknown)
			}
			if s.active != nil && !history {
				v := *s.active
				if v.Rule != "link" && !fresh {
					v.State = "待复核"
				}
				entries = append(entries, v)
			}
		}
	}
	for n := len(b.alerts.recent) - 1; n >= 0; n-- {
		i := b.alerts.recent[n]
		if id != "" && id != i.Host {
			continue
		}
		if history || i.Rule == "oom" && i.Action == "新增" && !i.Ack {
			entries = append(entries, i)
		}
	}
	if !history {
		sort.Slice(entries, func(a, b int) bool {
			x, y := entries[a], entries[b]
			if x.Level != y.Level {
				return x.Level > y.Level
			}
			if x.Changed != y.Changed {
				return x.Changed > y.Changed
			}
			return x.ID < y.ID
		})
	}
	slices.Sort(p.Unknown)
	p.Total = len(entries)
	p.Entries = slices.Clone(entries[min(p.Total, page*100):min(p.Total, (page+1)*100)])
	return p, nil
}
func (b *Backend) AlertAction(host, id, action string, stamp int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return locked
	}
	now := b.now()
	if e := b.engineOf(host); e != nil {
		for _, s := range e.tracks {
			i := s.active
			if i == nil || i.ID != id || i.Changed != stamp {
				continue
			}
			switch action {
			case "确认":
				if i.Ack {
					return stale
				}
				i.Ack = true
			case "静默15分钟":
				i.Muted = now.Add(15 * time.Minute).UnixMilli()
			case "静默1小时":
				i.Muted = now.Add(time.Hour).UnixMilli()
			case "解除静默":
				i.Muted = 0
			default:
				return denied
			}
			c := b.rules(host, e, now)
			c.record(i, action)
			b.commit(c)
			return nil
		}
	}
	for j := range b.alerts.recent {
		v := &b.alerts.recent[j]
		if v.Host == host && v.ID == id && v.Rule == "oom" && v.Action == "新增" && !v.Ack && action == "确认" && v.Changed == stamp {
			v.Ack = true
			i := *v
			c := &cycle{now: now}
			c.record(&i, "确认")
			b.commit(c)
			return nil
		}
	}
	return stale
}
func (b *Backend) saveAlerts(cfg AlertConfig) error {
	if !cfg.valid() {
		return denied
	}
	d := b.data.book
	d.Alerts = cfg
	if b.data.save(d) != nil {
		return errors.New("无法保存告警设置，请检查本机存储及配置容量")
	}
	b.alerts.revision = randomID()
	return nil
}
func (b *Backend) SaveRule(id, key, revision string, r Rule, inherit bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return locked
	}
	if revision == "" || revision != b.alerts.revision || id != "" && !b.known(id) {
		return stale
	}
	if !validRule(key, r) || inherit && id == "" {
		return errors.New("规则范围或恢复阈值无效")
	}
	old := b.data.Alerts
	cfg := old
	if id == "" {
		cfg.Global = maps.Clone(old.Global)
		if cfg.Global == nil {
			cfg.Global = Rules{}
		}
		cfg.Global[key] = r
	} else {
		cfg.Hosts = maps.Clone(old.Hosts)
		if cfg.Hosts == nil {
			cfg.Hosts = map[string]Rules{}
		}
		m := maps.Clone(old.Hosts[id])
		if m == nil {
			m = Rules{}
		}
		if inherit {
			delete(m, key)
		} else {
			m[key] = r
		}
		cfg.Hosts[id] = m
	}
	if e := b.saveAlerts(cfg); e != nil {
		return e
	}
	for host, e := range b.monitored() {
		if old.rule(host, key) == cfg.rule(host, key) {
			continue
		}
		c := b.rules(host, e, b.now())
		c.closeRule(key, "规则已更改")
		t := b.tabs[host]
		if t == nil {
			b.commit(c)
			continue
		}
		if key == "ssh" {
			t.cancelProbe()
		}
		if t.watching && (key == "object" || key == "ssh") {
			t.stopPlan("规则已更改，请重新启用")
			c.closeRule("object", "探测已停止")
			if cfg.Choices[host].SSH {
				c.closeRule("ssh", "探测已停止")
			}
		}
		b.commit(c)
	}
	return nil
}
func (b *Backend) SetNotifications(rev string, enabled bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return locked
	}
	if rev == "" || rev != b.alerts.revision {
		return stale
	}
	cfg := b.data.Alerts
	cfg.Notify = enabled
	if e := b.saveAlerts(cfg); e != nil {
		return e
	}
	b.alerts.notify.status = ""
	return nil
}

type notificationGate struct {
	recent map[string]time.Time
	times  []time.Time
	merged int
	status string
}

func (g *notificationGate) accept(i Incident, now time.Time) bool {
	switch i.Action {
	case "触发", "升级", "恢复", "新增":
	default:
		return false
	}
	if g.recent == nil {
		g.recent = map[string]time.Time{}
	}
	for k, v := range g.recent {
		if now.Sub(v) >= 10*time.Minute {
			delete(g.recent, k)
		}
	}
	g.times = slices.DeleteFunc(g.times, func(t time.Time) bool { return now.Sub(t) >= time.Minute })
	key := i.Host + "|" + i.Rule + "|" + i.Object + "|" + string(rune('0'+i.Level))
	if i.Action == "恢复" {
		key += "|ok"
	}
	if _, seen := g.recent[key]; seen || len(g.times) >= 3 {
		g.merged++
		return false
	}
	g.times = append(g.times, now)
	g.recent[key] = now
	return true
}

// The shell adapter accepts no event payload. Never hold the session mutex
// across a shell call. A delayed dispatch must still belong to this unlock.
func (b *Backend) deliver(i Incident) {
	ctx := b.ctx
	rev := b.alerts.revision
	go func() {
		b.mu.Lock()
		valid := ctx != nil && ctx.Err() == nil && b.ctx == ctx && b.running() && b.data.Alerts.Notify && rev == b.alerts.revision
		if valid && i.Action != "恢复" && i.Rule != "oom" {
			// A management connection that cannot reconnect is gone by now.
			valid = i.Rule == "link" && b.index(i.Host) < 0 && !b.managedOpen(i.Host)
			if e := b.engineOf(i.Host); e != nil {
				s := e.tracks[alarmKey{i.Rule, i.Object}]
				valid = s != nil && s.active != nil && s.active.ID == i.ID && s.active.Changed == i.Changed && !s.active.Ack && s.active.Muted <= b.now().UnixMilli()
			}
		}
		b.mu.Unlock()
		if !valid {
			return
		}
		ok := trayNotice(ctx)
		b.mu.Lock()
		defer b.mu.Unlock()
		if ctx.Err() != nil || b.ctx != ctx || b.alerts.revision != rev {
			return
		}
		if ok {
			b.alerts.notify.status = "已提交 Windows，实际显示由系统决定"
		} else {
			b.alerts.notify.status = "系统通知不可用，已保留应用内提醒"
		}
	}()
}
