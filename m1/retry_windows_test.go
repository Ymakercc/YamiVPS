package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestRecoveryBudget(t *testing.T) {
	p := defaults()
	if p.SlowRetry {
		t.Fatal("opt-in required")
	}
	p.Retries = 1
	now := time.Unix(10000, 0)
	var b retryBudget
	if b.plan(p, now, proxyOffline, false, false).delay != 0 {
		t.Fatal("initial proxy failure retried")
	}
	step := b.plan(p, now, netErr, true, false)
	if step.delay < 2*time.Second || step.delay >= 2400*time.Millisecond || step.number != 1 || step.slow {
		t.Fatal("first tier")
	}
	if b.plan(p, now, proxyOffline, false, false).delay != 0 {
		t.Fatal("limit ignored")
	}
	p.SlowRetry = true
	for i := 1; i <= 3; i++ {
		step = b.plan(p, now, proxyOffline, false, false)
		if !step.slow || step.number != i || step.limit != 3 || step.delay != time.Minute {
			t.Fatal("slow tier", i)
		}
		now = now.Add(step.delay)
	}
	if b.plan(p, now, netErr, true, false).delay != 0 {
		t.Fatal("short success reset budget")
	}
	if step = b.plan(p, now, netErr, true, true); step.slow || step.number != 1 {
		t.Fatal("stable stream did not reset")
	}
	if b.plan(p, now.Add(10*time.Minute), netErr, false, false).delay != 0 {
		t.Fatal("window expired")
	}
	if b.plan(p, now.Add(-time.Second), netErr, false, false).delay != 0 {
		t.Fatal("clock reversed")
	}
	p.Retries = 0
	if b.plan(p, now, netErr, true, true).delay != 0 {
		t.Fatal("disabled")
	}
}

func TestRecoveryBoundaries(t *testing.T) {
	p := defaults()
	p.SlowRetry = true
	now := time.Now()
	for _, e := range []error{authErr, changed, routeDown, unverifiedClient, badRoute, noKey, noAgent, denied, SSHError, sampleAccessErr, queryAccessErr, locked, stale} {
		for _, used := range []int{0, p.Retries} {
			r := retryBudget{since: now, fast: used, sampled: true}
			if r.plan(p, now, e, false, false).delay != 0 {
				t.Fatal("unsafe retry", issueCode(e))
			}
		}
	}
	r := retryBudget{since: now, fast: p.Retries}
	if r.plan(p, now, netErr, false, false).delay != 0 {
		t.Fatal("slow retries before first sample")
	}
	if monitorFailure(netErr, true, 77, nil) == netErr {
		t.Fatal("remote command exit promoted")
	}
	if issueCode(proxyOffline) != "proxy" {
		t.Fatal("unsafe proxy diagnostic")
	}
}
func TestRecoveryPrefsAndPrivacy(t *testing.T) {
	b, _ := testBackend(t)
	p := defaults()
	v, _ := json.Marshal(p)
	if strings.Contains(string(v), "SlowRetry") {
		t.Fatal("legacy preferences changed")
	}
	p.SlowRetry = true
	check(t, b.SavePreferences(p))
	b.Lock()
	check(t, b.Unlock())
	if !b.State().Settings.SlowRetry {
		t.Fatal("preference lost")
	}
	var buf = limited{n: 4}
	buf.Write([]byte("abcd"))
	if buf.truncated {
		t.Fatal("full buffer marked truncated")
	}
	buf.Write([]byte("private-marker"))
	if !buf.truncated || buf.buf.Len() != 4 {
		t.Fatal("stderr limit")
	}
	v, _ = json.Marshal(RecoveryInfo{Stage: "exit", Cause: issueCode(SSHError), Truncated: buf.truncated})
	if strings.Contains(string(v), "private-marker") || strings.Contains(string(v), "abcd") {
		t.Fatal("stderr exposed")
	}
}

func TestRecoveryRevokesState(t *testing.T) {
	b, _ := testBackend(t)
	ctx, end := context.WithCancel(context.Background())
	defer end()
	probe, cancel := context.WithCancel(ctx)
	defer cancel()
	s := &tab{Summary: Summary{Token: "old", Until: 123, Watching: true, Progress: "active"}, pending: true, watching: true, autoCancel: cancel, extended: true, ticket: &proposal{}}
	b.resetForRetry(s)
	if s.Token == "old" || s.Until != 0 || s.pending || s.ticket != nil || s.Watching || s.watching || s.extended || probe.Err() == nil || s.Progress != "" || ctx.Err() != nil {
		t.Fatal("old scope retained")
	}
}
