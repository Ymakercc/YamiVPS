package main

import (
	"context"
	"errors"
	"github.com/Ymakercc/YamiVPS/internal/winconsent"
	"strings"
	"testing"
	"time"
)

func stub(v int32, e error) func(uintptr) (int32, error) {
	return func(uintptr) (int32, error) { return v, e }
}
func TestCancelThenVerified(t *testing.T) {
	p := &Probe{ctx: context.Background(), record: func(string) {}}
	p.ask = stub(0, nil)
	if !strings.Contains(p.attempt(1, time.Now()), "仍需测试取消") || p.step != 0 {
		t.Fatal("skipped cancel")
	}
	p.ask = stub(6, nil)
	if !strings.HasPrefix(p.attempt(1, time.Now()), "取消后保持锁定") || p.step != 1 {
		t.Fatal("cancel state")
	}
	if !strings.HasPrefix(p.attempt(1, time.Now()), "取消后保持锁定") || p.step != 1 {
		t.Fatal("repeat cancel")
	}
	p.ask = stub(0, nil)
	if !strings.HasPrefix(p.attempt(1, time.Now()), "两项验证通过") || p.step != 2 {
		t.Fatal("missing result")
	}
}
func TestStaleAndFailedReplies(t *testing.T) {
	p := &Probe{ctx: context.Background(), record: func(string) {}, step: 1}
	for _, v := range []int32{-1, 1, 2, 3, 4, 5, 7} {
		p.ask = stub(v, nil)
		if !strings.Contains(p.attempt(1, time.Now()), "保持锁定") || p.step != 1 {
			t.Fatal(v)
		}
	}
	p.ask = stub(0, errors.New("child failed"))
	if !strings.Contains(p.attempt(1, time.Now()), "保持锁定") || p.step != 1 {
		t.Fatal("child exit")
	}
	p.ask = stub(0, nil)
	if !strings.Contains(p.attempt(1, time.Now().Add(-81*time.Second)), "失效") || p.step != 1 {
		t.Fatal("timeout")
	}
	p.ask = func(uintptr) (int32, error) { p.reset(); return 0, nil }
	if !strings.Contains(p.attempt(1, time.Now()), "失效") || p.step != 0 {
		t.Fatal("late verify")
	}
	p.busy.Store(true)
	if !strings.Contains(p.Verify(), "等待") {
		t.Fatal("simultaneous request")
	}
}
func TestWorkerReplies(t *testing.T) {
	for _, s := range []string{"", "0", "1", "M0:0", "M0:0\nM0:6\n", "M0:-1\n", "M0:7\n"} {
		if _, e := parseReply(s); e == nil {
			t.Fatal("accepted invalid response")
		}
	}
	for _, s := range []string{"M0:6\n", "M0:0\n"} {
		if _, e := parseReply(s); e != nil {
			t.Fatal(e)
		}
	}
}
func TestNativeAvailability(t *testing.T) {
	v, e := winconsent.Availability()
	if e != nil || v < 0 || v > 4 {
		t.Fatalf("WinRT availability result=%d error=%v", v, e)
	}
	t.Logf("WinRT availability %d", v)
}
