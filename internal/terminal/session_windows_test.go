package terminal

import (
	"testing"
)

type partial struct{ calls int }

func (p *partial) Write(v []byte) (int, error) { p.calls++; return len(v) - 1, nil }
func (p *partial) Close() error                { return nil }
func TestInputAndExit(t *testing.T) {
	w := &partial{}
	s := AttachWriter("one", w)
	defer s.Close()
	if s.BeginInput("") != nil {
		t.Fatal("empty input")
	}
	write := s.BeginInput("ok")
	if write == nil || s.BeginInput("another") != nil {
		t.Fatal("reservation")
	}
	if write() || write() || w.calls != 1 {
		t.Fatal("replayed short write")
	}
	s.EndInput()
	s.ProcessExited()
	if s.BeginInput("again") != nil {
		t.Fatal("closed input")
	}
	if size(1, 1000).X != 20 || size(1, 1000).Y != 150 {
		t.Fatal("dimensions")
	}
}

func TestRevokeReservedInput(t *testing.T) {
	w := &partial{}
	s := AttachWriter("one", w)
	send := s.BeginInput("test")
	s.Close()
	if send() || w.calls != 0 {
		t.Fatal("write after close")
	}
}
