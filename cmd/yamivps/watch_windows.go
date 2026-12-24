package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	sshclient "github.com/Ymakercc/YamiVPS/internal/ssh"
)

type WatchPlan struct {
	SSH                  bool
	Services, Containers []string
}

func (p WatchPlan) clone() WatchPlan {
	p.Services = slices.Clone(p.Services)
	p.Containers = slices.Clone(p.Containers)
	return p
}
func (p WatchPlan) valid() bool {
	if len(p.Services)+len(p.Containers) > 10 {
		return false
	}
	seen := map[string]bool{}
	for _, name := range p.Services {
		if !unitPattern.MatchString(name) || seen[name] {
			return false
		}
		seen[name] = true
	}
	for _, id := range p.Containers {
		if !dockerID.MatchString(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}
func (t *tab) fresh(now time.Time) bool {
	if t.Status != "在线" || len(t.Samples) == 0 || t.ctx == nil || t.ctx.Err() != nil {
		return false
	}
	age := now.UnixMilli() - t.Samples[len(t.Samples)-1].At
	return age >= 0 && age <= 10000
}
func (t *tab) stopPlan(reason string) {
	t.watchVersion++
	t.watching = false
	t.checkStatus = reason
	if t.autoCancel != nil {
		t.autoCancel()
	}
}
func (b *Backend) SetWatch(id, rev string, connection uint64, p WatchPlan, enable bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return locked
	}
	t := b.tabs[id]
	if t == nil || rev == "" || rev != b.alerts.revision || b.isolated[id] || enable && (connection != t.connection || !t.fresh(b.now()) || b.busy || b.checking) {
		return stale
	}
	cfg := b.data.Alerts
	wasSSH := t.watching && cfg.Choices[id].SSH
	objects := len(p.Services) + len(p.Containers)
	if !p.valid() || enable && (!p.SSH && objects == 0 || objects > 0 && cfg.rule(id, "object").Off || p.SSH && cfg.rule(id, "ssh").Off) {
		return errors.New("请核对启用的规则、服务全名或容器完整 ID，每台最多 10 个对象")
	}
	if enable {
		cfg.Choices = maps.Clone(cfg.Choices)
		if cfg.Choices == nil {
			cfg.Choices = map[string]WatchPlan{}
		}
		cfg.Choices[id] = p.clone()
		if err := b.saveAlerts(cfg); err != nil {
			return err
		}
	} else {
		b.alerts.revision = randomID()
	}
	t.stopPlan("已停止定期探测")
	c := b.cycle(t, b.now())
	c.closeRule("object", "探测范围已更改")
	if p.SSH || wasSSH {
		t.cancelProbe()
		c.closeRule("ssh", "探测范围已更改")
	}
	b.commit(c)
	if enable {
		t.watching = true
		t.checkStatus = "已启用，等待采样"
		t.due = maxTime(t.due, b.now())
		if p.SSH && !t.probeAt.IsZero() {
			t.due = maxTime(t.due, t.probeAt.Add(time.Minute))
		}
	}
	return nil
}
func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// Called after a valid base sample. At most one batch per host and two
// globally, including the manual measurement. No timer or catch-up queue.
func (b *Backend) schedule(t *tab, now time.Time) {
	if !t.watching || now.Before(t.due) || !t.fresh(now) {
		return
	}
	p := b.data.Alerts.Choices[t.ID]
	if p.SSH && !t.probeAt.IsZero() && now.Sub(t.probeAt) < time.Minute {
		return
	}
	t.due = now.Add(time.Minute)
	if b.probes >= 2 || b.busy || b.checking || t.pending || t.ticket != nil || t.probeCancel != nil || t.autoCancel != nil {
		// Stagger skipped hosts so a synchronized five-host group cannot
		// monopolize the first two slots every minute.
		t.due = t.due.Add(time.Duration(3+3*(t.connection%5)) * time.Second)
		t.checkStatus = "通道忙，本轮已跳过"
		b.missingBatch(t, p, now)
		return
	}
	b.probes++
	ctx, cancel := context.WithTimeout(t.ctx, 10*time.Second)
	t.autoCancel = cancel
	version, connection, h := t.watchVersion, t.connection, t.saved
	if p.SSH {
		t.probeAt = now
		t.measuredAt = time.Time{}
	}
	t.checkStatus = "正在执行只读探测"
	go func() {
		defer cancel()
		var ms int64
		var e error
		var raw string
		if p.SSH {
			started := time.Now()
			raw, e = watchRequest(ctx, h, echoProbe)
			if e == nil && raw == "YV-PONG" {
				ms = max(int64(1), time.Since(started).Milliseconds())
			} else if e == nil {
				e = unitAccessErr
			}
		}
		if e == nil && len(p.Services)+len(p.Containers) > 0 && ctx.Err() == nil {
			raw, e = watchRequest(ctx, h, watchCommand(p))
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		b.probes--
		t.autoCancel = nil
		if !b.running() || b.tabs[h.ID] != t || t.connection != connection || t.ctx.Err() != nil {
			return
		}
		if e == sshclient.ErrHost {
			b.quarantine(h)
			_ = b.audit(h.ID, "定期探测", "指纹异常")
			return
		}
		if t.watchVersion != version || !t.watching || ctx.Err() == context.Canceled {
			return
		}
		at := b.now()
		if !t.fresh(at) || ctx.Err() != nil || e != nil {
			t.checkStatus = "本次请求未完成，证据未知"
			if ctx.Err() == context.DeadlineExceeded {
				t.checkStatus = "本轮超时，证据未知"
			}
			b.missingBatch(t, p, at)
			return
		}
		c := b.cycle(t, at)
		if p.SSH {
			t.measuredAt = at
			t.latency = ms
			c.latency(ms)
		}
		t.checkStatus = "只读探测完成"
		if len(p.Services)+len(p.Containers) > 0 && !c.objects(p, raw) {
			t.checkStatus = "部分证据未知，请核对权限、健康检查或重新选择对象"
		}
		b.commit(c)
	}()
}
func (b *Backend) missingBatch(t *tab, p WatchPlan, now time.Time) {
	c := b.cycle(t, now)
	if p.SSH {
		c.latency(0)
	}
	for _, name := range append(slices.Clone(p.Services), p.Containers...) {
		c.unknown(alarmKey{"object", name}, "本轮无有效结果")
	}
}
func watchRequest(ctx context.Context, h saved, cmd string) (string, error) {
	if ctx.Err() != nil {
		return "", stale
	}
	ch, e := dial(ctx, h, "query", "export LC_ALL=C SYSTEMD_COLORS=0; "+cmd)
	if e != nil {
		return "", e
	}
	defer ch.cleanup()
	out := &limited{n: (64 << 10) + 1}
	ch.cmd.Stdout = out
	if ch.run() != nil {
		return "", ch.failure()
	}
	if out.buf.Len() >= out.n {
		return "", unitAccessErr
	}
	return strings.TrimSuffix(out.buf.String(), "\n"), nil
}
func watchCommand(p WatchPlan) string {
	if !p.valid() {
		return ""
	}
	var cmd strings.Builder
	for _, name := range p.Services {
		fmt.Fprintf(&cmd, "systemctl --no-pager show --property=Id,LoadState,ActiveState,NRestarts -- %s 2>/dev/null | awk -F= 'BEGIN{r=\"-\"} $1==\"Id\"{id=$2} $1==\"LoadState\"{l=$2} $1==\"ActiveState\"{a=$2} $1==\"NRestarts\"{r=$2} END{if(l==\"loaded\")print id \"|\" a \"|\" r;else print \"?\"}'; ", name)
	}
	for _, id := range p.Containers {
		fmt.Fprintf(&cmd, "docker --host unix:///var/run/docker.sock container inspect --format '{{.Id}}|{{.State.Status}}|{{.RestartCount}}|{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' %s 2>/dev/null || echo '?'; ", id)
	}
	return cmd.String()
}
func (c *cycle) objects(p WatchPlan, raw string) bool {
	names := append(slices.Clone(p.Services), p.Containers...)
	lines := strings.Split(raw, "\n")
	complete := true
	for n, name := range names {
		k := alarmKey{"object", name}
		var f []string
		if len(lines) == len(names) {
			f = strings.Split(lines[n], "|")
		}
		service := n < len(p.Services)
		if len(f) < 3 || f[0] != name || service && len(f) != 3 || !service && len(f) != 4 {
			c.unknown(k, "对象不可读或 ID 已变化，请重新选择")
			complete = false
			continue
		}
		healthy, failed := false, false
		if service {
			healthy = f[1] == "active"
			failed = f[1] == "failed" || f[1] == "inactive"
		} else {
			healthy = f[1] == "running" && f[3] == "healthy"
			failed = f[1] == "dead" || f[1] == "exited" || f[1] == "restarting" || f[1] == "running" && f[3] == "unhealthy"
		}
		s := c.track(k)
		if !c.now.After(s.last) {
			continue
		}
		if c.now.Sub(s.last) > 125*time.Second {
			s.gap("观测中断")
		}
		count, e := strconv.ParseUint(f[2], 10, 53)
		list := s.restarts
		if e != nil || len(list) > 0 && count < list[len(list)-1].n {
			list = nil
		}
		for len(list) > 0 && c.now.Sub(list[0].at) > 10*time.Minute {
			list = list[1:]
		}
		if e == nil {
			list = append(list, restartPoint{c.now, count})
		}
		s.restarts = list
		var delta uint64
		if len(list) > 1 {
			delta = count - list[0].n
		}
		if !healthy && !failed && delta < 3 {
			s.gap("状态未知或缺少健康检查")
			s.restarts = list
			s.last = c.now
			complete = false
			continue
		}
		detail := "正常"
		if failed {
			detail = "预期运行，连续两次异常"
		}
		if delta >= 3 {
			detail = fmt.Sprintf("10 分钟内重启 %d 次", delta)
		}
		if e != nil {
			detail += " · 重启计数未知"
		}
		c.observe(k, reading{float64(delta), detail, failed || delta >= 3, healthy && delta < 3 && !(s.active != nil && s.active.Peak >= 3 && len(list) < 2)})
	}
	return complete
}
