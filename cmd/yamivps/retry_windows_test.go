package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Ymakercc/YamiVPS/internal/monitoring"
	"github.com/Ymakercc/YamiVPS/internal/security"
	sshclient "github.com/Ymakercc/YamiVPS/internal/ssh"
)

func TestRecoveryBudget(t *testing.T) {
	p := defaults()
	if p.SlowRetry {
		t.Fatal("opt-in required")
	}
	p.Retries = 1
	now := time.Unix(10000, 0)
	var b sshclient.Budget
	if b.Plan(p.recoveryPolicy(), now, sshclient.ErrProxyOffline, false, false).Delay != 0 {
		t.Fatal("initial proxy failure retried")
	}
	step := b.Plan(p.recoveryPolicy(), now, sshclient.ErrNetwork, true, false)
	if step.Delay < 2*time.Second || step.Delay >= 2400*time.Millisecond || step.Number != 1 || step.Slow {
		t.Fatal("first tier")
	}
	if b.Plan(p.recoveryPolicy(), now, sshclient.ErrProxyOffline, false, false).Delay != 0 {
		t.Fatal("limit ignored")
	}
	p.SlowRetry = true
	for i := 1; i <= 3; i++ {
		step = b.Plan(p.recoveryPolicy(), now, sshclient.ErrProxyOffline, false, false)
		if !step.Slow || step.Number != i || step.Limit != 3 || step.Delay != time.Minute {
			t.Fatal("slow tier", i)
		}
		now = now.Add(step.Delay)
	}
	if b.Plan(p.recoveryPolicy(), now, sshclient.ErrNetwork, true, false).Delay != 0 {
		t.Fatal("short success reset budget")
	}
	if step = b.Plan(p.recoveryPolicy(), now, sshclient.ErrNetwork, true, true); step.Slow || step.Number != 1 {
		t.Fatal("stable stream did not reset")
	}
	if b.Plan(p.recoveryPolicy(), now.Add(10*time.Minute), sshclient.ErrNetwork, false, false).Delay != 0 {
		t.Fatal("window expired")
	}
	if b.Plan(p.recoveryPolicy(), now.Add(-time.Second), sshclient.ErrNetwork, false, false).Delay != 0 {
		t.Fatal("clock reversed")
	}
	p.Retries = 0
	if b.Plan(p.recoveryPolicy(), now, sshclient.ErrNetwork, true, true).Delay != 0 {
		t.Fatal("disabled")
	}
}

func TestRecoveryBoundaries(t *testing.T) {
	p := defaults()
	p.SlowRetry = true
	now := time.Now()
	for _, e := range []error{sshclient.ErrAuth, sshclient.ErrHost, sshclient.ErrRoute, unverifiedClient, sshclient.ErrInvalidRoute, security.ErrKey, security.ErrAgent, denied, sshclient.ErrChannel, monitoring.ErrFormat, sshclient.ErrCommand, locked, stale} {
		for _, used := range []int{0, p.Retries} {
			var r sshclient.Budget
			for range used {
				r.Plan(p.recoveryPolicy(), now, sshclient.ErrNetwork, true, false)
			}
			if r.Plan(p.recoveryPolicy(), now, e, true, false).Delay != 0 {
				t.Fatal("unsafe retry", issueCode(e))
			}
		}
	}
	var r sshclient.Budget
	for range p.Retries {
		r.Plan(p.recoveryPolicy(), now, sshclient.ErrNetwork, false, false)
	}
	if r.Plan(p.recoveryPolicy(), now, sshclient.ErrNetwork, false, false).Delay != 0 {
		t.Fatal("slow retries before first sample")
	}
	if monitorFailure(sshclient.ErrNetwork, true, 77, nil) == sshclient.ErrNetwork {
		t.Fatal("remote command exit promoted")
	}
	if issueCode(sshclient.ErrProxyOffline) != "proxy" {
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
	v, _ = json.Marshal(RecoveryInfo{Stage: "exit", Cause: issueCode(sshclient.ErrChannel), Truncated: buf.truncated})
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
	s := &tab{Summary: Summary{Token: "old", Until: 123, Watching: true, Progress: "active"}, pending: true, watching: true, autoCancel: cancel, extended: true}
	b.issueTicket(s, &proposal{})
	b.resetForRetry(s)
	if s.Token == "old" || s.Until != 0 || s.pending || s.ticket != nil || s.Watching || s.watching || s.extended || probe.Err() == nil || s.Progress != "" || ctx.Err() != nil {
		t.Fatal("old scope retained")
	}
}
