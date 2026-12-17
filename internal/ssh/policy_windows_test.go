package ssh

import (
	"io"
	"net"
	"testing"
	"time"
)

func TestFailurePriority(t *testing.T) {
	for _, x := range []struct {
		log  string
		code int
		want error
	}{
		{"connection reset; Host key verification failed", 255, ErrHost},
		{"permission denied; broken pipe", 255, ErrAuth},
		{"permission denied", 2, ErrCommand},
		{"connection reset", 255, ErrNetwork},
		{"unspecified", 255, ErrChannel},
	} {
		if Classify(x.log, x.code) != x.want {
			t.Fatal("classification", x.code)
		}
	}
}
func TestRetryWindows(t *testing.T) {
	p := Policy{Retries: 5, SlowRetry: true}
	now := time.Unix(10, 0)
	var b Budget
	for i := 0; i < 5; i++ {
		if step := b.Plan(p, now, ErrNetwork, true, false); step.Number != i+1 || step.Slow {
			t.Fatal(step)
		}
	}
	if !b.Expired(now.Add(181*time.Second), false) || b.Expired(now.Add(181*time.Second), true) {
		t.Fatal("window")
	}
	for i := 0; i < 3; i++ {
		if step := b.Plan(p, now, ErrProxyOffline, false, false); step.Number != i+1 || !step.Slow {
			t.Fatal(step)
		}
	}
	if b.Plan(p, now, ErrNetwork, true, false).Delay != 0 {
		t.Fatal("budget")
	}
}
func TestNoTargetAfterAuthSelection(t *testing.T) {
	for _, method := range []byte{2, 255} {
		a, b := net.Pipe()
		a.SetDeadline(time.Now().Add(time.Second))
		b.SetDeadline(time.Now().Add(time.Second))
		go func() { defer b.Close(); b.Write([]byte{5}); b.Write([]byte{method}) }()
		guard := &methodGuard{Conn: a}
		_, err := io.ReadFull(guard, make([]byte, 2))
		a.Close()
		if err != ErrRoute {
			t.Fatal(err)
		}
	}
}
