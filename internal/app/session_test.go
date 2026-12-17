package app

import (
	"context"
	"testing"
	"time"
)

func TestScopeAndConsumption(t *testing.T) {
	now := time.Unix(1700, 0)
	scope := Scope{"a", "token", 1, 1}
	value := "immutable-intent"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ticket := Issue(scope, "one", now.Add(time.Minute), now.Add(time.Minute).UnixMilli(), ctx, &value)
	for _, other := range []Scope{{"b", "token", 1, 1}, {"a", "old", 1, 1}, {"a", "token", 2, 1}, {"a", "token", 1, 2}} {
		if ticket.Consume(other, "one", now) != nil {
			t.Fatal("scope mismatch")
		}
	}
	if ticket.Consume(scope, "wrong", now) != nil || ticket.Consume(scope, "one", now) != &value || ticket.Consume(scope, "one", now) != nil {
		t.Fatal("replayed or mismatched grant")
	}
	late := Issue(scope, "late", now, now.UnixMilli(), ctx, &value)
	if late.Consume(scope, "late", now) != nil {
		t.Fatal("expiry was not inclusive")
	}
	cancelled := Issue(scope, "x", now.Add(time.Minute), now.Add(time.Minute).UnixMilli(), ctx, &value)
	cancel()
	if cancelled.Consume(scope, "x", now) != nil {
		t.Fatal("cancelled receipt")
	}
	if !IdleExpired(now, now.Add(-1), 1) || !IdleExpired(now, now.Add(time.Minute), 1) || IdleExpired(now, now.Add(59*time.Second), 1) {
		t.Fatal("idle boundary")
	}
}

func TestIndependentDeadlines(t *testing.T) {
	now := time.Now()
	for _, ticket := range []*Ticket[int]{
		Issue(Scope{}, "x", now, now.Add(time.Hour).UnixMilli(), context.Background(), new(int)),
		Issue(Scope{}, "x", now.Add(time.Hour), now.UnixMilli(), context.Background(), new(int)),
	} {
		if !ticket.Expired(now) {
			t.Fatal("deadline extended by another clock")
		}
	}
}
