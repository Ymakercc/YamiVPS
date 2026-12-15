package main

import (
	"fmt"
	"math"
	"slices"
	"time"
)

// Local rules only. Durations use elapsed time, never the number of UI polls.
type Rule struct {
	Off                    bool
	High, Low, Hold, Clear int
	Severe, Lower, Urgent  int
}

var ruleKeys = []string{"cpu", "mem", "disk", "swap", "pressure", "oom", "link", "ssh", "flow", "object"}
var defaults62 = map[string]Rule{
	"cpu":  {High: 90, Low: 80, Hold: 180, Clear: 120},
	"mem":  {High: 10, Low: 15, Hold: 120, Clear: 120},
	"disk": {High: 85, Low: 80, Hold: 120, Clear: 120, Severe: 95, Lower: 90, Urgent: 60},
	"swap": {High: 90}, "pressure": {High: 1, Hold: 120, Clear: 120},
	"oom": {}, "link": {}, "ssh": {High: 1500, Low: 1000},
	"flow": {High: 5, Hold: 60, Clear: 120}, "object": {},
}

type Rules map[string]Rule
type AlertConfig struct {
	Global  Rules
	Hosts   map[string]Rules
	Notify  bool
	Choices map[string]WatchPlan
}

func validRule(key string, r Rule) bool {
	d, ok := defaults62[key]
	if !ok {
		return false
	}
	seconds := func(n int) bool { return n >= 30 && n <= 1800 }
	if d.Hold != 0 {
		if !seconds(r.Hold) || !seconds(r.Clear) {
			return false
		}
		d.Hold, d.Clear = r.Hold, r.Clear
	}
	if d.High != 0 {
		limit := 100
		if key == "ssh" {
			limit = 9999
		}
		if key == "flow" {
			limit = 1048576
		}
		if r.High < 1 || r.High > limit {
			return false
		}
		d.High = r.High
	}
	if d.Low != 0 {
		if key == "mem" {
			if r.Low <= r.High || r.Low > 100 {
				return false
			}
		} else if r.Low <= 0 || r.Low >= r.High {
			return false
		}
		d.Low = r.Low
	}
	if key == "disk" {
		if r.Severe <= r.High || r.Severe > 100 || r.Lower <= r.Low || r.Lower >= r.Severe || !seconds(r.Urgent) {
			return false
		}
		d.Severe, d.Lower, d.Urgent = r.Severe, r.Lower, r.Urgent
	}
	d.Off = r.Off
	return d == r
}
func (c AlertConfig) rule(id, key string) Rule {
	if v, ok := c.Hosts[id][key]; ok {
		return v
	}
	if v, ok := c.Global[key]; ok {
		return v
	}
	return defaults62[key]
}
func (c AlertConfig) valid() bool {
	if len(c.Hosts) > 200 || len(c.Choices) > 200 {
		return false
	}
	valid := func(m Rules) bool {
		for k, r := range m {
			if !validRule(k, r) {
				return false
			}
		}
		return true
	}
	for id, m := range c.Hosts {
		if !idPattern.MatchString(id) || !valid(m) {
			return false
		}
	}
	for id, p := range c.Choices {
		if !idPattern.MatchString(id) || !p.valid() {
			return false
		}
	}
	return valid(c.Global)
}

type Incident struct {
	ID, Host, Rule, Object, Evidence, State, Action string
	Level, Count, Seconds                           int
	First, Last, Changed, Muted                     int64
	Value, Peak                                     float64
	Ack                                             bool
}
type window struct {
	started time.Time
	n       int
}

func (w *window) hit(now time.Time, ok bool, seconds, count int) bool {
	if !ok {
		*w = window{}
		return false
	}
	if w.n == 0 {
		w.started = now
	}
	w.n++
	return w.n >= count && now.Sub(w.started) >= time.Duration(seconds)*time.Second
}

type signal struct {
	last                     time.Time
	high, low, severe, lower window
	active                   *Incident
	unknown                  string
	restarts                 []restartPoint
}
type restartPoint struct {
	at time.Time
	n  uint64
}

func (s *signal) gap(why string) {
	*s = signal{active: s.active, unknown: why}
	if s.active != nil {
		s.active.State = "待复核"
	}
}

type alarmKey struct{ rule, object string }
type engine struct {
	host              string
	tracks            map[alarmKey]*signal
	last              time.Time
	boot              string
	uptime, diskStamp uint64
	input             extraMemory
	traffic           [2]baseline
}
type transition struct {
	Incident
	at time.Time
}
type cycle struct {
	*engine
	cfg     AlertConfig
	now     time.Time
	changes []transition
}

func (c *cycle) track(k alarmKey) *signal {
	if c.tracks == nil {
		c.tracks = make(map[alarmKey]*signal)
	}
	if c.tracks[k] == nil {
		c.tracks[k] = &signal{}
	}
	return c.tracks[k]
}
func (c *cycle) record(i *Incident, action string) {
	i.Action = action
	i.Changed = max(i.Changed+1, c.now.UnixMilli())
	c.changes = append(c.changes, transition{*i, c.now})
}
func (c *cycle) gap(why string) {
	for k, s := range c.tracks {
		if k.rule != "oom" {
			s.gap(why)
		} else {
			s.unknown = why
		}
	}
	c.input = extraMemory{}
	c.traffic = [2]baseline{}
	c.last = time.Time{}
	c.diskStamp = 0
}
func (c *cycle) unknown(k alarmKey, why string) {
	if !c.cfg.rule(c.host, k.rule).Off {
		c.track(k).gap(why)
	}
}
func (c *cycle) closeRule(rule, reason string) {
	for k, s := range c.tracks {
		if rule != "" && k.rule != rule {
			continue
		}
		if s.active != nil {
			s.active.State = reason
			c.record(s.active, reason)
		}
		delete(c.tracks, k)
	}
	if rule == "flow" {
		c.traffic = [2]baseline{}
	}
	if rule == "pressure" {
		c.input.pages = false
	}
	if rule == "oom" {
		c.input.kills = false
	}
}

type reading struct {
	value     float64
	detail    string
	high, low bool
}

func (c *cycle) observe(k alarmKey, v reading) {
	r := c.cfg.rule(c.host, k.rule)
	if r.Off {
		return
	}
	s := c.track(k)
	if !c.now.After(s.last) {
		return
	}
	limit := 10 * time.Second
	on, off := 1, 1
	level := 2
	switch k.rule {
	case "disk":
		limit = 65 * time.Second
	case "link":
		level = 3
		off = 2
	case "ssh":
		limit = 125 * time.Second
		on, off = 3, 3
	case "object":
		limit = 125 * time.Second
		on, off = 2, 2
	case "swap":
		level = 1
	}
	if !s.last.IsZero() && c.now.Sub(s.last) > limit {
		s.gap("缺采")
	}
	s.last = c.now
	s.unknown = ""
	up := s.high.hit(c.now, v.high, r.Hold, on)
	down := s.low.hit(c.now, v.low, r.Clear, off)
	severe, lower := false, false
	if k.rule == "disk" {
		severe = s.severe.hit(c.now, v.value >= float64(r.Severe), r.Urgent, 1)
		lower = s.lower.hit(c.now, v.value < float64(r.Lower), r.Clear, 1)
	}
	if severe {
		level = 3
	}
	if k.rule == "object" && len(s.restarts) > 1 && s.restarts[len(s.restarts)-1].n-s.restarts[0].n >= 3 {
		up = true
	}
	stamp := c.now.UnixMilli()
	i := s.active
	action := ""
	if i == nil {
		if !up && !severe {
			return
		}
		i = &Incident{Host: c.host, Rule: k.rule, Object: k.object, Level: level, First: stamp, Peak: v.value}
		s.active = i
		action = "触发"
	}
	i.Last = stamp
	i.Count++
	i.Value = v.value
	i.Evidence = v.detail
	if k.rule == "mem" {
		i.Peak = min(i.Peak, v.value)
	} else {
		i.Peak = max(i.Peak, v.value)
	}
	i.Seconds = 0
	if !s.high.started.IsZero() {
		i.Seconds = int(c.now.Sub(s.high.started).Seconds())
	}
	if severe {
		i.Seconds = int(c.now.Sub(s.severe.started).Seconds())
	}
	if down && (k.rule != "disk" || i.Level < 3 || lower) {
		i.State = "已恢复"
		c.record(i, "恢复")
		s.active = nil
		return
	}
	if severe && i.Level < 3 {
		i.Level = 3
		i.Ack = false
		action = "升级"
	}
	if lower && i.Level == 3 {
		i.Level = 2
		action = "降级"
	}
	if v.high || severe {
		i.State = "持续中"
	} else if v.low || lower {
		i.State = "恢复观察"
	} else if i.State != "待复核" {
		i.State = "持续中"
	}
	if action != "" {
		c.record(i, action)
	}
}

// Only complete minutes enter the reference distribution. A gap discards
// the partial interval, never substitutes a zero or uses the current minute.
type baseline struct {
	start, last time.Time
	sum         float64
	bins        []float64
}

func (b *baseline) add(now time.Time, v float64) (float64, bool) {
	if v < 0 || b.last.IsZero() || now.Sub(b.last) > 10*time.Second || !now.After(b.last) {
		*b = baseline{start: now, last: now}
		return 0, false
	}
	if now.Sub(b.start) >= time.Minute {
		b.sum += v * b.start.Add(time.Minute).Sub(b.last).Seconds()
		b.bins = append(b.bins, b.sum/60)
		if len(b.bins) > 15 {
			b.bins = b.bins[1:]
		}
		b.start = b.start.Add(time.Minute)
		b.last = b.start
		b.sum = 0
	}
	b.sum += v * now.Sub(b.last).Seconds()
	b.last = now
	if len(b.bins) < 12 {
		return 0, false
	}
	values := slices.Clone(b.bins)
	slices.Sort(values)
	n := len(values)
	return (values[n/2] + values[(n-1)/2]) / 2, true
}

type extraMemory struct {
	in, out, oom        uint64
	pages, kills, psiOK bool
	psi                 float64
}

func (c *cycle) sample(a Sample, boot string, m extraMemory) {
	if !c.last.IsZero() {
		if !c.now.After(c.last) || boot == c.boot && a.Uptime <= c.uptime {
			return
		}
		if boot != c.boot || a.Uptime-c.uptime > 10 || c.now.Sub(c.last) > 10*time.Second || math.Abs(float64(c.now.UnixMilli()-c.last.UnixMilli())-float64(c.now.Sub(c.last).Milliseconds())) > 2000 {
			c.gap("观测中断")
		}
	}
	c.last = c.now
	c.boot = boot
	c.uptime = a.Uptime
	c.observe(alarmKey{"link", ""}, reading{0, "已收到有效基础样本", false, true})
	for _, p := range []struct {
		k string
		v float64
	}{{"cpu", a.CPU}, {"mem", 100 - a.Memory}, {"disk", a.Disk}} {
		key := alarmKey{p.k, ""}
		r := c.cfg.rule(c.host, p.k)
		if p.v < 0 {
			c.unknown(key, "没有有效读数")
			continue
		}
		if p.k == "disk" {
			stamp := a.Uptime - uint64((a.At-a.DiskAt)/1000)
			if stamp < c.diskStamp {
				c.unknown(key, "磁盘采样顺序异常")
				continue
			}
			if stamp == c.diskStamp && stamp > 0 {
				continue
			}
			c.diskStamp = stamp
		}
		high, low := p.v >= float64(r.High), p.v < float64(r.Low)
		desc := fmt.Sprintf("%.2f%% · ≥%d%% 持续 %d 秒", p.v, r.High, r.Hold)
		if p.k == "mem" {
			high, low = !high, !low
			desc = fmt.Sprintf("可用 %.2f%% · <%d%% 持续 %d 秒", p.v, r.High, r.Hold)
		}
		if p.k == "disk" {
			desc += fmt.Sprintf(" · ≥%d%% 持续 %d 秒为严重", r.Severe, r.Urgent)
		}
		c.observe(key, reading{p.v, desc, high, low})
	}
	swap := alarmKey{"swap", ""}
	if a.Swap == nil {
		c.unknown(swap, "未获取 Swap 容量")
	} else if a.Swap.Total == 0 {
		c.unknown(swap, "未配置 Swap")
	} else {
		use := 100 * float64(a.Swap.Used) / float64(a.Swap.Total)
		r := c.cfg.rule(c.host, "swap")
		c.observe(swap, reading{use, fmt.Sprintf("已用 %.1f%% · ≥%d%% 仅提示余量", use, r.High), use >= float64(r.High), use < float64(r.High)})
	}
	prev := c.input
	c.input = m
	pk := alarmKey{"pressure", ""}
	if prev.pages && m.pages && m.in >= prev.in && m.out >= prev.out && m.psiOK {
		r := c.cfg.rule(c.host, "pressure")
		high := (m.in > prev.in || m.out > prev.out) && m.psi >= float64(r.High)
		c.observe(pk, reading{m.psi, fmt.Sprintf("换入 %d 页 / 换出 %d 页 · PSI %.2f%% · ≥%d%% 持续 %d 秒", m.in-prev.in, m.out-prev.out, m.psi, r.High, r.Hold), high, !high})
	} else {
		c.unknown(pk, "换页或 PSI 证据缺失")
	}
	if !c.cfg.rule(c.host, "oom").Off {
		s := c.track(alarmKey{"oom", ""})
		if !m.kills {
			s.unknown = "未获取 OOM 计数"
		} else {
			s.unknown = ""
			if prev.kills && m.oom > prev.oom {
				ms := c.now.UnixMilli()
				i := &Incident{Host: c.host, Rule: "oom", State: "事实事件", Level: 3, First: ms, Last: ms, Count: 1, Value: float64(m.oom), Evidence: fmt.Sprintf("同一启动周期 OOM kill 计数 %d → %d", prev.oom, m.oom)}
				c.record(i, "新增")
			}
		}
	}
	for n, v := range []float64{a.Up, a.Down} {
		k := alarmKey{"flow", []string{"上行", "下行"}[n]}
		r := c.cfg.rule(c.host, k.rule)
		if r.Off {
			continue
		}
		mid, ok := c.traffic[n].add(c.now, v)
		if !ok {
			c.unknown(k, "流量基线不足 12 分钟")
			continue
		}
		high := v > 3*mid && v >= float64(r.High)*(1<<20)
		c.observe(k, reading{v, fmt.Sprintf("多接口 %.2f MiB/s · 中位数 %.2f × 3 · ≥%d MiB/s", v/(1<<20), mid/(1<<20), r.High), high, !high})
	}
}
func (c *cycle) latency(ms int64) {
	key := alarmKey{"ssh", ""}
	if ms <= 0 {
		c.unknown(key, "请求未完成")
		return
	}
	r := c.cfg.rule(c.host, "ssh")
	c.observe(key, reading{float64(ms), fmt.Sprintf("%d ms · 连续三次 >%d ms", ms, r.High), ms > int64(r.High), ms < int64(r.Low)})
}
