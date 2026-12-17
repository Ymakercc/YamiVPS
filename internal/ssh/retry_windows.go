package ssh

import (
	"math/rand/v2"
	"time"
)

type Policy struct {
	Retries   int
	SlowRetry bool
}

func RetryDelay(attempt int, err error) time.Duration {
	if err != ErrNetwork || attempt < 0 || attempt >= 5 {
		return 0
	}
	base := []time.Duration{2, 5, 10, 20, 30}[attempt] * time.Second
	return min(30*time.Second, base+rand.N(base/5))
}

const (
	rapidWindow    = 3 * time.Minute
	slowInterval   = time.Minute
	slowLimit      = 3
	recoveryWindow = 10 * time.Minute
)

type Budget struct {
	since           time.Time
	fast, slowCount int
	sampled         bool
}
type Step struct {
	Delay         time.Duration
	Number, Limit int
	Slow          bool
	Message       string
}

func (r *Budget) Plan(p Policy, now time.Time, err error, sampled, stable bool) Step {
	if stable || r.since.IsZero() {
		*r = Budget{since: now}
	}
	r.sampled = r.sampled || sampled
	if err != ErrNetwork && (err != ErrProxyOffline || !r.sampled) {
		if err == ErrProxyOffline {
			return Step{Message: "本机 SOCKS5 未就绪，请启动代理后手动连接"}
		}
		return Step{}
	}
	if p.Retries == 0 {
		return Step{Message: "自动重连已关闭，请手动连接"}
	}
	elapsed := now.Sub(r.since)
	if elapsed < 0 || elapsed >= recoveryWindow {
		return Step{Message: "已超过恢复时限，请手动连接"}
	}
	if r.fast < p.Retries && r.slowCount == 0 {
		pause := RetryDelay(r.fast, ErrNetwork)
		if pause > 0 && elapsed+pause <= rapidWindow {
			r.fast++
			return Step{Delay: pause, Number: r.fast, Limit: p.Retries}
		}
	}
	if p.SlowRetry && r.sampled && r.slowCount < slowLimit && elapsed+slowInterval <= recoveryWindow {
		r.slowCount++
		return Step{Delay: slowInterval, Number: r.slowCount, Limit: slowLimit, Slow: true}
	}
	return Step{Message: "已达到重试上限或时限，请手动连接"}
}

func (r Budget) Expired(now time.Time, slow bool) bool {
	window := rapidWindow
	if slow {
		window = recoveryWindow
	}
	return now.Before(r.since) || now.Sub(r.since) > window
}
