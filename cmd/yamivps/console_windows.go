package main

import (
	"context"
	"errors"
	"time"

	sshclient "github.com/Ymakercc/YamiVPS/internal/ssh"
	"github.com/Ymakercc/YamiVPS/internal/terminal"
)

func (b *Backend) OpenTerminal(id, token string, cols, rows int) (string, error) {
	return b.openPane(id, token, "", cols, rows)
}
func (b *Backend) SplitTerminal(id, token, parent string, cols, rows int) (string, error) {
	if parent == "" {
		return "", denied
	}
	return b.openPane(id, token, parent, cols, rows)
}
func (b *Backend) openPane(id, token, parent string, cols, rows int) (string, error) {
	b.mu.Lock()
	t := b.match(id, token)
	if t == nil || !t.canManage() || t.pending || t.ticket != nil || b.busy || !t.canOpenPane(parent) {
		b.mu.Unlock()
		return "", denied
	}
	epoch := b.epoch
	b.busy = true
	opening, stop := context.WithCancel(t.ctx)
	t.cancelOpening = stop
	started := false
	defer func() {
		if !started {
			stop()
		}
	}()
	ctx, end := context.WithTimeout(opening, 80*time.Second)
	defer end()
	b.mu.Unlock()
	ok := b.verify(ctx)
	var ch *channel
	var err error
	b.mu.Lock()
	valid := ok && b.match(id, token) == t && b.epoch == epoch && t.canOpenPane(parent) && ctx.Err() == nil
	b.mu.Unlock()
	if valid {
		ch, err = dial(opening, t.saved, "pty", "")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.busy = false
	t.cancelOpening = nil
	if b.match(id, token) != t || b.epoch != epoch || !t.canOpenPane(parent) || !valid || ctx.Err() != nil {
		if !ok && b.epoch == epoch && b.match(id, token) == t {
			t.LastIssue = issueCode(denied)
			_ = b.audit(id, "临时管理", "未通过本机验证")
		}
		if ch != nil {
			ch.cleanup()
		}
		return "", denied
	}
	t.LastIssue = issueCode(err)
	if err != nil {
		return "", err
	}
	if b.audit(id, "临时管理", "允许启动独立终端") != nil {
		ch.cleanup()
		return "", unavailable
	}
	c, e := terminal.Start(ch.cmd, randomID(), ch.attach, func() { stop(); ch.cleanup() }, func() {
		if ch.failure() == sshclient.ErrHost {
			b.mu.Lock()
			defer b.mu.Unlock()
			b.hostConflict(t, sshclient.ErrHost, "独立终端")
		}
	}, cols, rows)
	if e != nil {
		return "", errors.New("无法启动系统终端")
	}
	started = true
	if parent != "" {
		t.secondary = c
		return c.Nonce(), nil
	}
	t.terminal = c
	t.terminalDeadline = b.now().Add(10 * time.Minute)
	t.Until = t.terminalDeadline.UnixMilli()
	return c.Nonce(), nil
}
func (t *tab) canOpenPane(parent string) bool {
	if parent == "" {
		return t.terminal == nil
	}
	return t.terminal != nil && t.terminal.Nonce() == parent && t.secondary == nil
}
func (b *Backend) EndTerminal(id, nonce string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.endTerminal(id, nonce)
}
func (b *Backend) endTerminal(id, nonce string) {
	if t := b.tabs[id]; t != nil && t.secondary != nil && t.secondary.Nonce() == nonce {
		t.secondary.Close()
		t.secondary = nil
		_ = b.audit(id, "关闭分屏", "已撤销")
		return
	}
	if t := b.tabs[id]; t != nil && t.terminal != nil && t.terminal.Nonce() == nonce {
		b.revoke(t)
		_ = b.audit(id, "临时管理", "已撤销")
	}
}
func (b *Backend) term(id, nonce string) *terminal.Session {
	if !b.alive() || b.active != id {
		return nil
	}
	t := b.tabs[id]
	if t == nil || t.Status != "在线" || t.terminal == nil {
		return nil
	}
	if t.secondary != nil && t.secondary.Nonce() == nonce {
		return t.secondary
	}
	if t.terminal.Nonce() != nonce {
		return nil
	}
	return t.terminal
}
func (b *Backend) ReadTerminal(id, nonce string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.term(id, nonce)
	if c == nil {
		return "", stale
	}
	chunk, done := c.Take()
	if done {
		if t := b.tabs[id]; t.secondary == c {
			c.Close()
			t.secondary = nil
			return "", errors.New("分屏已关闭")
		}
		b.revoke(b.tabs[id])
		return "", errors.New("终端已关闭，管理权限已撤销")
	}
	return chunk, nil
}
func (b *Backend) Send(id, nonce, text string) error {
	b.mu.Lock()
	c := b.term(id, nonce)
	if c == nil {
		b.mu.Unlock()
		return stale
	}
	write := c.BeginInput(text)
	if write == nil {
		b.mu.Unlock()
		return stale
	}
	b.mu.Unlock()

	// Pipe I/O must not hold the workspace lock. Never retry a partial write.
	written := write()
	b.mu.Lock()
	defer b.mu.Unlock()
	c.EndInput()
	if b.term(id, nonce) != c {
		return stale
	}
	if !written {
		b.endTerminal(id, nonce)
		return stale
	}
	return nil
}
func (b *Backend) Resize(id, nonce string, x, y int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.term(id, nonce)
	if c == nil {
		return
	}
	c.Resize(x, y)
}
