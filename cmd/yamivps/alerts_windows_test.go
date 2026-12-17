package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/Ymakercc/YamiVPS/internal/monitoring"
)

func scenario() (*cycle, func(int, float64, float64, float64, monitoring.MemoryCounters)) {
	start := time.Unix(1700000000, 0)
	c := &cycle{engine: &engine{host: "sample"}, now: start}
	return c, func(sec int, cpu, avail, disk float64, m monitoring.MemoryCounters) {
		c.now = start.Add(time.Duration(sec) * time.Second)
		c.sample(Sample{CPU: cpu, Memory: 100 - avail, Disk: disk, At: c.now.UnixMilli(), DiskAt: c.now.UnixMilli(), Uptime: uint64(300 + sec)}, "A", m)
	}
}
func TestContinuousRules(t *testing.T) {
	c, send := scenario()
	for n := 0; n < 180; n += 3 {
		send(n, 90, 10, 84, monitoring.MemoryCounters{})
	}
	if len(c.changes) != 0 {
		t.Fatal("early")
	}
	send(180, 90, 10, 84, monitoring.MemoryCounters{})
	for n := 180; n <= 300; n += 3 {
		send(n, 80, 10, 84, monitoring.MemoryCounters{})
	}
	for n := 303; n < 423; n += 3 {
		send(n, 79, 10, 84, monitoring.MemoryCounters{})
	}
	if len(c.changes) != 1 || c.changes[0].Seconds != 180 {
		t.Fatal(c.changes)
	}
	send(423, 79, 10, 84, monitoring.MemoryCounters{})
	if len(c.changes) != 2 || c.changes[1].Action != "恢复" {
		t.Fatal(c.changes)
	}
	for n := 450; n <= 600; n += 3 {
		send(n, 50, 9, 85, monitoring.MemoryCounters{})
	}
	if len(c.changes) != 4 {
		t.Fatal(c.changes)
	}
	for n := 603; n < 663; n += 3 {
		send(n, 92, 14, 95, monitoring.MemoryCounters{})
	}
	if len(c.changes) != 4 {
		t.Fatal("early escalation")
	}
	send(663, 92, 14, 95, monitoring.MemoryCounters{})
	if len(c.changes) != 5 || c.changes[4].Action != "升级" {
		t.Fatal(c.changes)
	}
	for n := 666; n <= 786; n += 3 {
		send(n, 81, 15, 89, monitoring.MemoryCounters{})
	}
	if len(c.changes) != 7 || c.changes[6].Action != "降级" {
		t.Fatal(c.changes)
	}
	for n := 789; n <= 909; n += 3 {
		send(n, 81, 15, 79, monitoring.MemoryCounters{})
	}
	if len(c.changes) != 8 || c.changes[7].Rule != "disk" {
		t.Fatal(c.changes)
	}
	for n := 912; n <= 1134; n += 3 {
		send(n, 92, 15, 79, monitoring.MemoryCounters{})
	}
	send(1150, 1, 15, 79, monitoring.MemoryCounters{})
	if c.track(alarmKey{"cpu", ""}).active.State != "待复核" && c.track(alarmKey{"cpu", ""}).active.State != "恢复观察" {
		t.Fatal("gap")
	}
	c, send = scenario()
	for n := 0; n < 180; n += 3 {
		send(n, 91, 10, 84, monitoring.MemoryCounters{})
	}
	for n := 192; n < 372; n += 3 {
		send(n, 91, 10, 84, monitoring.MemoryCounters{})
	}
	if len(c.changes) != 0 {
		t.Fatal("bridged gap")
	}
}
func TestPressureFacts(t *testing.T) {
	c, _ := scenario()
	m := monitoring.MemoryCounters{Pages: true, Kills: true, PSIValid: true, OOM: 2}
	a := Sample{Swap: &SwapUsage{Total: 100, Used: 100}, Memory: 60}
	tick := func() {
		a.Uptime += 3
		c.now = c.now.Add(3 * time.Second)
		a.At = c.now.UnixMilli()
		a.DiskAt = a.At
		c.sample(a, "test", m)
	}
	for range 100 {
		tick()
	}
	if len(c.changes) != 1 || c.changes[0].Rule != "swap" || c.changes[0].Level != 1 {
		t.Fatal(c.changes)
	}
	m.OOM = 3
	m.PSI = 1
	for range 40 {
		m.In++
		tick()
	}
	if len(c.changes) != 2 || c.changes[1].Rule != "oom" {
		t.Fatal(c.changes)
	}
	m.Out++
	tick()
	if len(c.changes) != 3 || c.changes[2].Rule != "pressure" {
		t.Fatal(c.changes)
	}
	m.PSIValid = false
	m.OOM = 0
	for range 42 {
		tick()
	}
	if len(c.changes) != 3 || c.track(alarmKey{"pressure", ""}).active.State != "待复核" {
		t.Fatal("false recovery")
	}
	m.PSIValid = true
	for range 41 {
		tick()
	}
	if len(c.changes) != 4 || c.changes[3].Action != "恢复" {
		t.Fatal(c.changes)
	}
	base := "YV2 " + strings.Repeat("a", 36) + " 500 250 1024 512 100 90 30 40 100 100 0 0 "
	for _, psi := range []string{"NaN", "+Inf", "-", "101", "-1", "1.25"} {
		a, v, e := monitoring.Parse(base+"12 3 4 "+psi+" Linux 6", monitoring.Counters{}, time.Now())
		check(t, e)
		if v.Extra.PSIValid != (psi == "1.25") || v.Extra.OOM != 4 || !v.Extra.Pages || a.System != "Linux 6" {
			t.Fatal(psi)
		}
	}
}
func TestRuleFlowLinkAndTiming(t *testing.T) {
	c, _ := scenario()
	for n := 0; n <= 780; n += 3 {
		c.now = c.now.Add(3 * time.Second)
		v := float64(1 << 20)
		if n >= 720 {
			v *= 5
		}
		c.sample(Sample{Up: v, Down: 1 << 20, Uptime: uint64(n + 1), At: c.now.UnixMilli(), DiskAt: c.now.UnixMilli()}, "A", monitoring.MemoryCounters{})
		if n < 780 && len(c.changes) != 0 {
			t.Fatal(c.changes)
		}
	}
	if len(c.changes) != 1 || c.changes[0].Rule != "flow" {
		t.Fatal(c.changes)
	}
	c.changes = nil
	for _, ms := range []int64{1501, 1501, 0, 1501, 1501, 1500, 1501, 1501, 1501, 999, 999, 1000, 990, 990, 990} {
		c.now = c.now.Add(time.Minute)
		c.latency(ms)
	}
	if len(c.changes) != 2 || c.changes[1].Action != "恢复" {
		t.Fatal(c.changes)
	}
	key := alarmKey{"link", ""}
	c.changes = nil
	for n := 0; n < 102; n++ {
		c.now = c.now.Add(3 * time.Second)
		c.observe(key, reading{high: n < 100, low: n >= 100})
		if n < 101 && len(c.changes) != 1 {
			t.Fatal("repeated notice")
		}
	}
	if len(c.changes) != 2 || c.changes[1].Action != "恢复" {
		t.Fatal(c.changes)
	}
}
func TestWatchBoundaries(t *testing.T) {
	id := strings.Repeat("f", 64)
	p := WatchPlan{Services: []string{"test.service"}, Containers: []string{id}}
	if !p.valid() || strings.Contains(watchCommand(p), "sudo") {
		t.Fatal("invalid command")
	}
	for _, s := range []string{"unit", "-a.service", "test.service\n", "x; echo.service", "*.service", "test.service && whoami"} {
		if watchCommand(WatchPlan{Services: []string{s}}) != "" {
			t.Fatal("unsafe target")
		}
	}
	c, _ := scenario()
	observe := func(state string, n int, health, target string) {
		c.now = c.now.Add(time.Minute)
		c.objects(p, fmt.Sprintf("test.service|%s|%d\n%s|running|0|%s", state, n, target, health))
	}
	observe("failed", 0, "unhealthy", id)
	observe("failed", 0, "unhealthy", id)
	if len(c.changes) != 2 {
		t.Fatal(c.changes)
	}
	observe("active", 0, "none", id)
	observe("active", 0, "healthy", strings.Repeat("c", 64))
	if len(c.changes) != 3 || c.changes[2].Object != "test.service" || c.changes[2].Action != "恢复" {
		t.Fatal(c.changes)
	}
	observe("active", 3, "healthy", id)
	if len(c.changes) != 4 || c.changes[3].Object != "test.service" {
		t.Fatal(c.changes)
	}
	observe("active", 3, "healthy", id)
	if len(c.changes) != 5 || c.changes[4].Object != id {
		t.Fatal(c.changes)
	}
	for range 12 {
		observe("active", 3, "healthy", id)
	}
	if len(c.changes) != 6 || c.changes[5].Action != "恢复" {
		t.Fatal(c.changes)
	}
}
func TestAlertWorkspace(t *testing.T) {
	b, now := testBackend(t)
	id, e := b.Save(fixture())
	check(t, e)
	ctx, cancel := context.WithCancel(b.ctx)
	tab := &tab{ctx: ctx, stop: cancel, connection: 9, saved: b.data.Hosts[0], Summary: Summary{Status: "在线", Samples: []Sample{{At: now.UnixMilli()}}}}
	b.tabs[id] = tab
	pan, e := b.AlertPanel("", 0, false)
	check(t, e)
	r := pan.Rules["cpu"]
	r.Hold = 29
	if b.SaveRule("", "cpu", pan.Revision, r, false) == nil {
		t.Fatal("bad duration")
	}
	r.Hold = 30
	check(t, b.SaveRule(id, "cpu", pan.Revision, r, false))
	if b.SaveRule(id, "cpu", pan.Revision, r, false) == nil {
		t.Fatal("replay")
	}
	for n := 0; n <= 11; n++ {
		*now = now.Add(3 * time.Second)
		c := b.cycle(tab, *now)
		c.observe(alarmKey{"cpu", ""}, reading{high: true, value: 98})
		b.commit(c)
	}
	p, e := b.AlertPanel(id, 0, false)
	check(t, e)
	if p.Active != 1 || p.Entries[0].Count != 2 || p.Rules["cpu"].Hold != 30 {
		t.Fatal(p)
	}
	i := p.Entries[0]
	if b.AlertAction("other", i.ID, "确认", i.Changed) == nil {
		t.Fatal("cross-host action")
	}
	for _, act := range []string{"静默15分钟", "解除静默", "静默1小时", "确认"} {
		*now = now.Add(time.Second)
		check(t, b.AlertAction(id, i.ID, act, i.Changed))
		if b.AlertAction(id, i.ID, act, i.Changed) == nil {
			t.Fatal("stale event")
		}
		p, e = b.AlertPanel(id, 0, false)
		check(t, e)
		i = p.Entries[0]
	}
	if !i.Ack || i.Muted <= now.UnixMilli() || p.Active != 1 {
		t.Fatal("hidden risk")
	}
	check(t, b.SaveRule(id, "cpu", p.Revision, r, true))
	p, e = b.AlertPanel(id, 0, true)
	check(t, e)
	if p.Active != 0 || p.Entries[0].State != "规则已更改" || p.Rules["cpu"].Hold != 180 {
		t.Fatal(p)
	}
	plan := WatchPlan{Services: []string{"watch-only.service"}}
	tab.Samples[0].At = now.UnixMilli()
	if b.SetWatch(id, p.Revision, 8, plan, true) == nil {
		t.Fatal("stale connection")
	}
	check(t, b.SetWatch(id, p.Revision, 9, plan, true))
	b.probes = 2
	b.schedule(tab, *now)
	if tab.autoCancel != nil || b.probes != 2 || !tab.due.After(*now) {
		t.Fatal("busy batch")
	}
	due := tab.due
	check(t, b.SetWatch(id, b.alerts.revision, 9, WatchPlan{}, false))
	check(t, b.SetWatch(id, b.alerts.revision, 9, plan, true))
	if tab.due.Before(due) {
		t.Fatal("watch cooldown reset")
	}
	b.data.Alerts.Notify = true
	b.data.Alerts.Global = Rules{"cpu": r}
	snap := snapshotOf(b.data.book)
	restored, err := snap.restore(book{})
	check(t, err)
	if restored.Alerts.Notify || len(restored.Alerts.Choices) != 0 || restored.Alerts.Global["cpu"] != r {
		t.Fatal("backup consent or rule")
	}
	b.data.Alerts.Notify = false
	blob, _ := json.Marshal(snap)
	if strings.Contains(string(blob), "watch-only") {
		t.Fatal("backup leak")
	}
	b.Lock()
	if _, e = b.AlertPanel("", 0, false); e != locked || len(b.alerts.recent) > 0 || ctx.Err() == nil {
		t.Fatal("locked")
	}
	check(t, b.Unlock())
	p, e = b.AlertPanel(id, 0, true)
	check(t, e)
	if p.Enabled || p.Total != 0 || len(p.Plan.Services) != 1 {
		t.Fatal("unsafe resume")
	}
	h := b.data.Hosts[0].Profile
	h.Address = "other.example.invalid"
	_, e = b.Save(h)
	check(t, e)
	p, e = b.AlertPanel(id, 0, true)
	check(t, e)
	b.quarantine(b.data.Hosts[0])
	blocked, e := b.AlertPanel("", 0, false)
	check(t, e)
	if len(blocked.Isolated) != 1 || blocked.Isolated[0] != id || blocked.Connection != 0 {
		t.Fatal("hidden conflict")
	}
	if len(p.Plan.Services) != 0 {
		t.Fatal("choice leaked")
	}
}
func TestAlertCapsAndCooldown(t *testing.T) {
	b, now := testBackend(t)
	id, e := b.Save(fixture())
	check(t, e)
	c := &cycle{now: *now}
	for n := 0; n < 512; n++ {
		i := Incident{Host: id, Rule: "oom", Level: 3, Count: n}
		c.record(&i, "新增")
	}
	b.commit(c)
	panel, e := b.AlertPanel(id, 4, true)
	check(t, e)
	if len(panel.Entries) != 100 || panel.Total != 500 || panel.Entries[99].Count != 12 {
		t.Fatal("history not bounded")
	}
	fact := panel.Entries[0]
	check(t, b.AlertAction(id, fact.ID, "确认", fact.Changed))
	if b.AlertAction(id, fact.ID, "确认", fact.Changed) == nil {
		t.Fatal("duplicate fact confirmation")
	}
	if _, err := b.AlertPanel("", -1, false); err != stale {
		t.Fatal("negative page")
	}
	plan := WatchPlan{}
	for n := 0; n < 11; n++ {
		plan.Services = append(plan.Services, fmt.Sprintf("job%d.service", n))
	}
	if plan.valid() {
		t.Fatal("object cap exceeded")
	}
	for _, k := range ruleKeys {
		r := defaults62[k]
		r.Off = true
		if !validRule(k, r) {
			t.Fatal("invalid default", k)
		}
		r.Clear = 1801
		if validRule(k, r) {
			t.Fatal("unchecked duration", k)
		}
	}
}
func TestAlertDiskAgeAndReboot(t *testing.T) {
	c, _ := scenario()
	start := c.now
	for n := 0; n <= 63; n += 3 {
		c.now = start.Add(time.Duration(n) * time.Second)
		c.sample(Sample{Uptime: uint64(300 + n), At: c.now.UnixMilli(), DiskAt: start.UnixMilli(), Disk: 99}, "A", monitoring.MemoryCounters{Kills: true, OOM: 2})
	}
	if len(c.changes) != 0 {
		t.Fatal("cached disk accumulated time")
	}
	c.now = c.now.Add(time.Second)
	c.sample(Sample{Uptime: 1, Disk: 99, At: c.now.UnixMilli(), DiskAt: c.now.UnixMilli()}, "B", monitoring.MemoryCounters{Kills: true, OOM: 3})
	if len(c.changes) != 0 {
		t.Fatal("reboot inherited baseline")
	}
	for n := 0; n <= 120; n += 3 {
		c.now = c.now.Add(3 * time.Second)
		c.sample(Sample{Uptime: uint64(4 + n), At: c.now.UnixMilli(), DiskAt: c.now.UnixMilli(), CPU: 99}, "B", monitoring.MemoryCounters{})
	}
	c.closeRule("cpu", "规则已更改")
	for n := 0; n <= 90; n += 3 {
		c.now = c.now.Add(3 * time.Second)
		c.sample(Sample{Uptime: uint64(131 + n), At: c.now.UnixMilli(), DiskAt: c.now.UnixMilli(), CPU: 99}, "B", monitoring.MemoryCounters{})
	}
	if len(c.changes) != 0 {
		t.Fatal("rule inherited old data")
	}
}
func TestGenericNoticeData(t *testing.T) {
	d := noticeData(101)
	if d.Size != 976 || d.Window != 101 || d.ID != 1 || d.Flags != 0x50 || d.Message != 0 || d.InfoFlags != 0x81 || d.Image != 0 || d.Icon != 0 ||
		windows.UTF16ToString(d.Info[:]) != "监控状态有更新，请在解锁后查看事件中心。" || windows.UTF16ToString(d.Title[:]) != "YamiVPS" {
		t.Fatal("unexpected x64 notification fields")
	}
}
func TestNoticeLimits(t *testing.T) {
	g := notificationGate{}
	now := time.Now()
	i := Incident{Level: 2, Action: "触发", Rule: "cpu"}
	if !g.accept(i, now) {
		t.Fatal()
	}
	for range 100 {
		if g.accept(i, now) {
			t.Fatal("repeat")
		}
	}
	i.Level = 3
	i.Action = "升级"
	if !g.accept(i, now) {
		t.Fatal("upgrade")
	}
	i.Action = "恢复"
	if !g.accept(i, now) {
		t.Fatal("recovery")
	}
	i.Rule = "disk"
	if g.accept(i, now) || g.merged != 101 || !g.accept(i, now.Add(time.Minute)) {
		t.Fatal("rate limit")
	}
}
