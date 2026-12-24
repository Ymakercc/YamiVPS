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
	SlowRetry                                      bool   `json:",omitempty"`
	Mode                                           string `json:",omitempty"` // see approval_windows.go
}

func defaults() Preferences {
	p := Preferences{Timeout: 10, Heartbeat: 20, Retries: 5, Idle: 5, HistoryDays: 30, Font: 13, Scrollback: 2000, Side: 242, Tools: 236, Split: 50, Graph: 86, Accent: "iris"}
	if currentChannel == "87" {
		p.Mode, p.Idle = modeBalanced, 15
	}
	return p
}
func (p Preferences) valid() bool {
	return p.Timeout >= 5 && p.Timeout <= 30 && p.Heartbeat >= 10 && p.Heartbeat <= 60 && p.Retries >= 0 && p.Retries <= 5 && p.validIdle() && p.HistoryDays >= 1 && p.HistoryDays <= 30 && p.Font >= 11 && p.Font <= 22 && p.Scrollback >= 100 && p.Scrollback <= 5000 && p.Side >= 190 && p.Side <= 355 && p.Tools >= 190 && p.Tools <= 320 && p.Split >= 25 && p.Split <= 75 && p.Graph >= 45 && p.Graph <= 230 && (p.Accent == "iris" || p.Accent == "mint" || p.Accent == "sky")
}
func (p Preferences) validIdle() bool {
	switch p.Mode {
	case modeStrict:
		return p.Idle >= 1 && p.Idle <= 5
	case modeBalanced:
		return p.Idle == 5 || p.Idle == 15 || p.Idle == 30 || p.Idle == 60
	}
	return false
}

// changeMode is called and returns with b.mu held. Every switch, in either
// direction, needs Windows Hello and ends the current management sessions, so
// that no session outlives the rules it was opened under.
func (b *Backend) changeMode(p Preferences) error {
	if currentChannel == "1" || remoteBuild == "1" || remotePreviewActive() || b.busy {
		return denied
	}
	vault, serial := b.data, b.lockSerial
	b.busy = true
	ctx, cancel := context.WithTimeout(b.ctx, 80*time.Second)
	defer cancel()
	name := "严格"
	if p.Mode == modeBalanced {
		name = "均衡"
	}
	b.mu.Unlock()
	ok := b.hello(withHelloText(ctx, "YamiVPS · 将安全模式切换为"+name)) && ctx.Err() == nil
	b.mu.Lock()
	b.busy = false
	if !ok || !b.alive() || b.data != vault || b.lockSerial != serial {
		return denied
	}
	b.endManaged()
	return b.audit("", "安全模式", name)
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
	if p.Mode != b.data.Settings.Mode {
		if err := b.changeMode(p); err != nil {
			return err
		}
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
