package app

import (
	"context"
	"time"
)

// Scope is captured while holding the workspace lock. A token change or
// connection replacement invalidates previously approved work, even on the same host.
type Scope struct {
	Host, Token       string
	Epoch, Connection uint64
}

// Ticket keeps the approved proposal on the Go side. Its owner serializes
// Issue, Consume and cancellation with the same lock as the active session.
type Ticket[T any] struct {
	target   Scope
	code     string
	deadline time.Time
	expires  int64
	ctx      context.Context
	proposal *T
}

func Issue[T any](target Scope, code string, deadline time.Time, expires int64, ctx context.Context, proposal *T) *Ticket[T] {
	return &Ticket[T]{deadline: deadline, target: target, code: code, expires: expires, ctx: ctx, proposal: proposal}
}
func (t *Ticket[T]) Expired(now time.Time) bool {
	return !now.Before(t.deadline) || now.UnixMilli() >= t.expires
}

// Consume detaches the original proposal exactly once, before any I/O.
func (t *Ticket[T]) Consume(target Scope, code string, now time.Time) *T {
	if t == nil || t.proposal == nil || target != t.target || code == "" || t.code != code || t.Expired(now) || t.ctx == nil || t.ctx.Err() != nil {
		return nil
	}
	p := t.proposal
	t.proposal = nil
	return p
}

func IdleExpired(last, now time.Time, minutes int) bool {
	return now.Sub(last) >= time.Duration(minutes)*time.Minute || now.Before(last) || now.UnixMilli() < last.UnixMilli() || now.UnixMilli()-last.UnixMilli() >= int64(minutes)*60000
}
