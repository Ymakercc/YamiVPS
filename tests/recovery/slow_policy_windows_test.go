//go:build recovery

// Compiled only in the temporary desktop test package by tests/recovery.ps1.
package main

import (
	"context"
	"github.com/Ymakercc/YamiVPS/internal/security"
	"os"
	"testing"
	"time"
)

func TestSlowPolicy(t *testing.T) {
	mode := os.Getenv("CASE_LOCAL")
	q := newQEndpoint()
	defer q.close()
	if localAgentPipe == security.SystemPipe || q.h.Address != "127.0.0.1" {
		t.Fatal("not local")
	}
	p := &qaRelay{target: q.h.Port}
	p.open(t)
	q.h.SOCKS = true
	q.h.ProxyPort = p.port
	b := &Backend{dir: t.TempDir(), now: time.Now, verify: func(context.Context) bool { return true }}
	qaRequire(b.Unlock())
	defer b.Lock()
	cfg := defaults()
	cfg.Idle = 5
	cfg.Retries = 1
	cfg.SlowRetry = mode != "disabled"
	if mode == "idle" {
		cfg.Idle = 1
	}
	qaRequire(b.SavePreferences(cfg))
	id, e := b.Save(q.h.Profile)
	qaRequire(e)
	b.mu.Lock()
	b.data.Hosts[0].Pin = q.h.Pin
	qaRequire(b.data.save(b.data.book))
	b.mu.Unlock()
	qaRequire(b.Connect(id))
	_, _, tok := q.live(b, id)
	b.mu.Lock()
	x := b.tabs[id]
	x.Until = time.Now().Add(time.Minute).UnixMilli()
	x.pending = true
	b.issueTicket(x, &proposal{Approval: Approval{Code: "fixture", Expires: time.Now().Add(time.Minute).UnixMilli()}, ctx: x.ctx})
	x.Watching = true
	x.watching = true
	b.mu.Unlock()
	start := time.Now()
	p.listener.Close()
	p.current.Load().Close()
	waitQA(t, b, id, start, "等待重连")
	b.mu.Lock()
	x = b.tabs[id]
	clean := x != nil && !x.Watching && !x.watching && !x.extended && x.Until == 0 && x.ticket == nil && !x.pending && x.Token != tok && x.RetryNumber == 1 && !x.SlowRetry && x.Recovery.Sampled
	b.mu.Unlock()
	if !clean {
		t.Fatal("stale scope after outage")
	}
	if mode == "fast" {
		p.open(t)
	} else {
		if mode == "disabled" {
			waitQA(t, b, id, start, "已停止")
			p.open(t)
			time.Sleep(3 * time.Second)
			if q.sessions.Load() != 1 {
				t.Fatal("budget exceeded")
			}
			t.Log("off: fast budget enforced")
			return
		}
		for until := time.Now().Add(9 * time.Second); ; {
			b.mu.Lock()
			x = b.tabs[id]
			ok := x != nil && x.SlowRetry && x.Failure == "proxy" && x.Recovery.Stage == "connect" && x.RetryNumber == 1 && x.RetryLimit == 3 && x.Next-b.now().UnixMilli() > 58000
			b.mu.Unlock()
			if ok {
				break
			}
			if x == nil || time.Now().After(until) {
				t.Fatalf("no slow recovery: %s/%s", snapQA(b, id).state, snapQA(b, id).code)
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Logf("mode=%s slow_armed_ms=%d cause=proxy", mode, time.Since(start).Milliseconds())
		p.open(t)
		if mode == "lock" {
			b.Lock()
		}
		if mode == "cancel" {
			qaRequire(b.Disconnect(id))
		}
		time.Sleep(62 * time.Second)
		if mode == "idle" || mode == "cancel" || mode == "lock" {
			if q.sessions.Load() != 1 || p.hits.Load() != 1 || q.signed.Load() != 1 || snapQA(b, id).state != map[string]string{"idle": "locked", "lock": "locked", "cancel": "absent"}[mode] {
				t.Fatal("cancel or lock violated")
			}
			t.Log("cancelled_before_next_dial=true")
			return
		}
	}
	view := waitQA(t, b, id, start, "在线")
	if !view.clean || view.token == tok || q.sessions.Load() != 2 || p.hits.Load() != 2 || q.streams.Load() != 2 || q.signed.Load() != 2 || q.forward.Load()+q.unexpected.Load()+q.other.Load()+q.unknown.Load() != 0 || p.invalid.Load() != 0 {
		t.Fatal("wrong recovery")
	}
	if _, e := b.claim(id, tok); e != stale {
		t.Fatal("old grant")
	}
	t.Logf("mode=%s first_new_sample_ms=%d post_accept_ms=%d stale_rejected=true streams=2 signatures=2 bypass=0", mode, view.last-start.UnixMilli(), view.last-p.entered.Load())
}
