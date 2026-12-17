package main

import (
	"context"
	"errors"
	"time"
)

type Preferences struct {
	Timeout, Heartbeat, Retries, Idle, HistoryDays int
	Font, Scrollback, Side, Tools, Split, Graph    int
	Accent                                         string
	SlowRetry                                      bool `json:",omitempty"`
}

func defaults() Preferences {
	return Preferences{10, 20, 5, 5, 30, 13, 2000, 242, 236, 50, 86, "iris", false}
}
func (p Preferences) valid() bool {
	return p.Timeout >= 5 && p.Timeout <= 30 && p.Heartbeat >= 10 && p.Heartbeat <= 60 && p.Retries >= 0 && p.Retries <= 5 && p.Idle >= 1 && p.Idle <= 5 && p.HistoryDays >= 1 && p.HistoryDays <= 30 && p.Font >= 11 && p.Font <= 22 && p.Scrollback >= 100 && p.Scrollback <= 5000 && p.Side >= 190 && p.Side <= 355 && p.Tools >= 190 && p.Tools <= 320 && p.Split >= 25 && p.Split <= 75 && p.Graph >= 45 && p.Graph <= 230 && (p.Accent == "iris" || p.Accent == "mint" || p.Accent == "sky")
}
func (b *Backend) SavePreferences(p Preferences) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return locked
	}
	if !p.valid() {
		return errors.New("偏好超出允许范围，请核对数值")
	}
	b.data.Settings = p
	return b.audit("", "更新偏好", "完成")
}

type connectionKey struct{}

func configured(ctx context.Context, p Preferences) context.Context {
	return context.WithValue(ctx, connectionKey{}, p)
}
func policy(ctx context.Context) Preferences {
	if p, ok := ctx.Value(connectionKey{}).(Preferences); ok && p.valid() {
		return p
	}
	return defaults()
}
func (p Preferences) timeout() time.Duration { return time.Duration(p.Timeout) * time.Second }
