package main

import (
	"context"
	"io"
	"sync/atomic"
	"testing"
	"time"
)

// Hold a write in the local queue, outside the final SSH dispatch check.
type queuedInput struct {
	io.WriteCloser
	entered, release chan struct{}
}

func (q *queuedInput) Write(p []byte) (int, error) {
	close(q.entered)
	<-q.release
	return q.WriteCloser.Write(p)
}

type countedPipe struct {
	io.WriteCloser
	calls atomic.Int32
}

func (c *countedPipe) Write(p []byte) (int, error) { c.calls.Add(1); return c.WriteCloser.Write(p) }

func TestFocusedDispatch(t *testing.T) {
	for _, paste := range []bool{false, true} {
		for _, mode := range []string{"split", "hidden", "lock", "blur", "foreground", "window-return", "observed-return", "close", "disconnect", "unchanged"} {
			name := "key/"
			if paste {
				name = "paste/"
			}
			t.Run(name+mode, func(t *testing.T) {
				a := testShell(t, "viewer", "password")
				one := a.open(t, "")
				two := a.open(t, one)
				focus := a.focus(t, one, 1)
				a.b.mu.Lock()
				p := a.b.managed.shell.panes[one]
				writer := p.in.(*focusedInput)
				raw := &countedPipe{WriteCloser: writer.pipe}
				writer.pipe = raw
				q := &queuedInput{p.in, make(chan struct{}), make(chan struct{})}
				p.in = q
				a.b.mu.Unlock()
				done := make(chan error, 1)
				go func() { done <- a.Send(a.id, a.token, a.view, one, focus, 1, "x", paste) }()
				select {
				case <-q.entered:
				case <-time.After(2 * time.Second):
					t.Fatal("not queued")
				}
				switch mode {
				case "split":
					a.focus(t, two, 2)
				case "hidden":
					_, e := a.Page(a.id, a.token, 2, false)
					check(t, e)
				case "lock":
					a.b.Lock()
				case "blur":
					a.focus(t, "", 2)
				case "foreground":
					a.visible = false
				case "window-return":
					a.focus(t, "@window", 2)
				case "observed-return":
					a.b.mu.Lock()
					a.b.managed.shell.watchForeground(func() bool { return false })
					a.b.mu.Unlock()
				case "close":
					a.Close(a.id, a.token, one)
				case "disconnect":
					a.m.Disconnect()
				}
				close(q.release)
				var err error
				select {
				case err = <-done:
				case <-time.After(2 * time.Second):
					t.Fatal("blocked")
				}
				if mode == "unchanged" {
					check(t, err)
					a.read(t, one, 1, "1:x")
					if raw.calls.Load() != 1 || a.f.letters.Load() != 1 {
						t.Fatal("not delivered once")
					}
					return
				}
				if err == nil || raw.calls.Load() != 0 || a.f.letters.Load() != 0 {
					t.Fatal("stale delivery")
				}
				refuseShell(t, a.Send(a.id, a.token, a.view, one, focus, 1, "x", paste))
				t.Log("F02 queued=1 pipe_calls=0 delivered=0 replay=0")
				if mode == "split" {
					fresh := a.focus(t, two, 3)
					check(t, a.Send(a.id, a.token, a.view, two, fresh, 1, "z", false))
					a.read(t, two, 1, "2:z")
				}
			})
		}
	}
}
func TestPasteFocusDuringConfirmation(t *testing.T) {
	a := testShell(t, "root", "agent")
	first := a.open(t, "")
	key := a.focus(t, first, 1)
	a.confirm = func(context.Context, ManagedProfile, string, string) bool { a.focus(t, "", 2); return true }
	refuseShell(t, a.Send(a.id, a.token, a.view, first, key, 1, "paste", true))
	if a.f.letters.Load() != 0 {
		t.Fatal("confirmation survived blur")
	}
}
func TestPastePreviewNativeBlur(t *testing.T) {
	a := testShell(t, "viewer", "password")
	k := a.open(t, "")
	focus := a.focus(t, k, 1)
	a.confirm = func(context.Context, ManagedProfile, string, string) bool {
		if a.focus(t, "@window", 2) != "" {
			t.Fatal("preview granted focus")
		}
		return true
	}
	check(t, a.Send(a.id, a.token, a.view, k, focus, 1, "x", true))
	a.read(t, k, 1, "1:x")
	refuseShell(t, a.Send(a.id, a.token, a.view, k, focus, 2, "y", false))
	if a.f.letters.Load() != 1 {
		t.Fatal("reused focus")
	}
}

// Delay completion inside the transport. Switching focus cannot retract a
// write already accepted there, but it must never duplicate or redirect it.
func TestFocusedInFlight(t *testing.T) {
	a := testShell(t, "viewer", "password")
	one := a.open(t, "")
	two := a.open(t, one)
	focus := a.focus(t, one, 1)
	a.b.mu.Lock()
	w := a.b.managed.shell.panes[one].in.(*focusedInput)
	hold := &queuedInput{w.pipe, make(chan struct{}), make(chan struct{})}
	w.pipe = hold
	a.b.mu.Unlock()
	done := make(chan error, 1)
	go func() { done <- a.Send(a.id, a.token, a.view, one, focus, 1, "x", false) }()
	select {
	case <-hold.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("transport not entered")
	}
	switched := make(chan error, 1)
	go func() { _, e := a.Focus(a.id, a.token, a.view, two, 2); switched <- e }()
	select {
	case err := <-switched:
		close(hold.release)
		check(t, err)
	case <-time.After(2 * time.Second):
		close(hold.release)
		t.Fatal("focus blocked on transport")
	}
	select {
	case err := <-done:
		check(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("transport did not finish")
	}
	a.read(t, one, 1, "1:x")
	refuseShell(t, a.Send(a.id, a.token, a.view, one, focus, 1, "x", false))
	if a.f.letters.Load() != 1 {
		t.Fatal("replayed")
	}
}
