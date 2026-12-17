package main

import (
	"context"
	"encoding/base64"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Ymakercc/YamiVPS/internal/terminal"
)

// Drive only the desktop input boundary. No system agent, network or real accounts.
func localPane(t *testing.T, writer io.WriteCloser) (*Backend, *tab, *terminal.Session) {
	t.Helper()
	b, _ := testBackend(t)
	id, e := b.Save(fixture())
	check(t, e)
	ctx, cancel := context.WithCancel(b.ctx)
	c := terminal.AttachWriter(randomID(), writer)
	session := &tab{Summary: Summary{Status: "在线", Token: randomID(), Until: b.now().Add(time.Minute).UnixMilli()}, ctx: ctx, stop: cancel, terminal: c, saved: b.data.Hosts[0]}
	b.tabs[id] = session
	b.active = id
	return b, session, c
}

func TestTerminalBlockedInput(t *testing.T) {
	reader, writer := io.Pipe()
	defer reader.Close()
	b, session, c := localPane(t, writer)
	result := make(chan error, 1)
	go func() { result <- b.Send(session.ID, c.Nonce(), "abcdef") }()
	// The first byte was accepted. The remaining write blocks until the session closes.
	first := make([]byte, 1)
	_, e := io.ReadFull(reader, first)
	check(t, e)
	if first[0] != 'a' {
		t.Fatal("first byte")
	}
	done := make(chan error, 1)
	go func() {
		e := b.Send(session.ID, c.Nonce(), "later")
		b.Lock()
		done <- e
	}()
	select {
	case e := <-done:
		if e != stale || !b.State().Locked {
			t.Fatal("parallel input or lock not rejected")
		}
	case <-time.After(time.Second):
		_ = reader.Close()
		t.Fatal("blocked write delayed lock")
	}
	select {
	case e := <-result:
		if e != stale {
			t.Fatal("revoked write reported success")
		}
	case <-time.After(time.Second):
		t.Fatal("write not released")
	}
	if b.Send(session.ID, c.Nonce(), "later") != stale {
		t.Fatal("late input after lock")
	}
}

type partialWrite struct{ calls int }

func (w *partialWrite) Write(p []byte) (int, error) { w.calls++; return len(p) - 1, nil }
func (w *partialWrite) Close() error                { return nil }

func TestTerminalInputBounds(t *testing.T) {
	w := &partialWrite{}
	b, session, c := localPane(t, w)
	for _, s := range []string{"", strings.Repeat("字", 2731), string([]byte{0xff})} {
		if b.Send(session.ID, c.Nonce(), s) != stale {
			t.Fatal("unacceptable input")
		}
	}
	if w.calls != 0 {
		t.Fatal("invalid input forwarded")
	}
	if b.Send(session.ID, c.Nonce(), "run") != stale || w.calls != 1 {
		t.Fatal("partial write retried or accepted")
	}
	if session.terminal != nil || session.Until != 0 || b.Send(session.ID, c.Nonce(), "again") != stale || w.calls != 1 {
		t.Fatal("partial write did not revoke input")
	}
}

func TestTerminalDrainAfterExit(t *testing.T) {
	b, session, c := localPane(t, &partialWrite{})
	c.ProcessExited()
	if b.Send(session.ID, c.Nonce(), "x") != stale {
		t.Fatal("input after process exit")
	}
	data, e := b.ReadTerminal(session.ID, c.Nonce())
	check(t, e)
	if data != "" {
		t.Fatal("unexpected output")
	}
	r, w, e := os.Pipe()
	check(t, e)
	const tail = "最后一行\r\n"
	_, e = io.WriteString(w, tail)
	check(t, e)
	check(t, w.Close())
	c.Drain(r)
	data, e = b.ReadTerminal(session.ID, c.Nonce())
	check(t, e)
	if data != base64.StdEncoding.EncodeToString([]byte(tail)) {
		t.Fatal("lost final output")
	}
	if _, e = b.ReadTerminal(session.ID, c.Nonce()); e == nil || session.terminal != nil || session.Until != 0 {
		t.Fatal("terminal not revoked after drain")
	}
}
