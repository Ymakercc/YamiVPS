package main

import (
	"bytes"
	"encoding/base64"
	"testing"
	"time"
)

func TestShellNext(t *testing.T) {
	type result struct {
		frame ShellFrame
		err   error
		took  time.Duration
	}
	start := func(a *loopShell, k string) chan result {
		out := make(chan result, 1)
		go func() {
			s := time.Now()
			f, e := a.Next(a.id, a.token, a.view, k)
			out <- result{f, e, time.Since(s)}
		}()
		time.Sleep(60 * time.Millisecond)
		return out
	}
	a := testShell(t, "viewer", "agent")
	k := a.open(t, "")
	focus := a.focus(t, k, 1)
	if r := <-start(a, k); r.err != nil || r.frame.Data != "" || r.frame.End || r.took < frameWait {
		t.Fatal("idle", r)
	}
	wait := start(a, k)
	check(t, a.Send(a.id, a.token, a.view, k, focus, 1, "x", false)) // the lock is free
	r := <-wait
	if data, _ := base64.StdEncoding.DecodeString(r.frame.Data); r.err != nil || string(data) != "1:x" || r.frame.Sequence != 1 || r.took > 700*time.Millisecond {
		t.Fatal("output", r)
	}
	// A page that is gone gets nothing, and learns it at once.
	wait = start(a, k)
	_, e := a.Page(a.id, a.token, 2, false)
	check(t, e)
	if r = <-wait; r.err == nil || r.frame.Data != "" || r.took > 700*time.Millisecond {
		t.Fatal("hidden", r)
	}
	a.view, e = a.Page(a.id, a.token, 3, true)
	check(t, e)
	focus = a.focus(t, k, 1)
	wait = start(a, k)
	check(t, a.Send(a.id, a.token, a.view, k, focus, 2, "bye", false))
	for end := time.Now().Add(3 * time.Second); ; {
		if r = <-wait; r.err != nil || time.Now().After(end) {
			t.Fatal("exit", r)
		}
		if r.frame.End {
			break
		}
		wait = start(a, k)
	}
	for name, stop := range map[string]func(*loopShell, string){
		"lock":       func(a *loopShell, _ string) { a.m.b.Lock() },
		"screen":     func(a *loopShell, _ string) { a.m.b.LockScreen() },
		"disconnect": func(a *loopShell, _ string) { a.m.Disconnect() },
		"close":      func(a *loopShell, k string) { a.Close(a.id, a.token, k) },
	} {
		a := testShell(t, "viewer", "agent")
		k := a.open(t, "")
		wait := start(a, k)
		stop(a, k)
		if r := <-wait; r.err == nil || r.frame.Data != "" || r.took > 700*time.Millisecond {
			t.Fatal(name, r)
		}
	}
}

// Fast output keeps its order and loses nothing while a page is reading.
func TestShellNextOrder(t *testing.T) {
	a := testShell(t, "viewer", "agent")
	k := a.open(t, "")
	a.m.b.mu.Lock()
	p := a.m.b.managed.shell.panes[k]
	a.m.b.mu.Unlock()
	want := make([]byte, 2<<20)
	for i := range want {
		want[i] = byte(i>>12) ^ byte(i)
	}
	go func() {
		for at := 0; at < len(want); {
			n := min(1+at%5000, len(want)-at)
			if _, e := p.Write(want[at : at+n]); e != nil {
				return
			}
			at += n
		}
	}()
	var got []byte
	for seq := uint32(1); len(got) < len(want); seq++ {
		f, e := a.Next(a.id, a.token, a.view, k)
		check(t, e)
		data, e := base64.StdEncoding.DecodeString(f.Data)
		check(t, e)
		if len(data) == 0 || f.Sequence != seq || f.Dropped {
			t.Fatal("gap", len(got), f.Sequence)
		}
		got = append(got, data...)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("content")
	}
}
