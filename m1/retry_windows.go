package main

import "time"

// Only fixed labels, counters and process status may reach the renderer.
// No raw stderr, endpoint, agent identity, user or remote stdout is retained.
type RecoveryInfo struct {
	Stage, Cause                       string
	ExitCode                           *int
	UpstreamClosed, Truncated, Sampled bool
}

const (
	rapidWindow    = 3 * time.Minute
	slowInterval   = time.Minute
	slowLimit      = 3
	recoveryWindow = 10 * time.Minute
)

type retryBudget struct {
	since      time.Time
	fast, slow int
	sampled    bool
}
type retryStep struct {
	delay         time.Duration
	number, limit int
	slow          bool
	message       string
}

func (r *retryBudget) plan(p Preferences, now time.Time, err error, sampled, stable bool) retryStep {
	if stable || r.since.IsZero() {
		*r = retryBudget{since: now}
	}
	r.sampled = r.sampled || sampled
	if err != netErr && (err != proxyOffline || !r.sampled) {
		if err == proxyOffline {
			return retryStep{message: "本机 SOCKS5 未就绪，请启动代理后手动连接"}
		}
		return retryStep{}
	}
	if p.Retries == 0 {
		return retryStep{message: "自动重连已关闭，请手动连接"}
	}
	elapsed := now.Sub(r.since)
	if elapsed < 0 || elapsed >= recoveryWindow {
		return retryStep{message: "已超过恢复时限，请手动连接"}
	}
	if r.fast < p.Retries && r.slow == 0 {
		pause := retryDelay(r.fast, netErr)
		if pause > 0 && elapsed+pause <= rapidWindow {
			r.fast++
			return retryStep{delay: pause, number: r.fast, limit: p.Retries}
		}
	}
	if p.SlowRetry && r.sampled && r.slow < slowLimit && elapsed+slowInterval <= recoveryWindow {
		r.slow++
		return retryStep{delay: slowInterval, number: r.slow, limit: slowLimit, slow: true}
	}
	return retryStep{message: "已达到重试上限或时限，请手动连接"}
}

// Restore base monitoring only. Interactive input, elevated operations,
// optional polling and extra collection require an explicit new action.
func (b *Backend) resetForRetry(t *tab) {
	t.stopPlan("连接已中断，请重新启用探测")
	t.Watching = false
	t.extended = false
	b.revoke(t)
	t.Token = randomID()
	t.pending = false
	t.Progress = ""
}
