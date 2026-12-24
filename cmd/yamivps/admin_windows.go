package main

import (
	"context"
	"errors"
	"time"
)

// No shell, sudo password, cached credentials, renderer command, or TTY.
// The SSH login UID is never rewritten. Only internal file and operation
// requests bound to the current foreground lease may use this prefix.
const sudoPrefix = "/usr/bin/sudo -n -k -u root -- "
const sudoProbe = sudoPrefix + "/usr/bin/python3 -I -S -B -c 'import os,pwd,sys;print(int(os.getuid()==os.geteuid()==0 and pwd.getpwuid(0).pw_name==\"root\" and sys.version_info>=(3,8)))'"

var noSudo = errors.New("无法使用免密 sudo。请核对服务器策略及 Python 3.8 以上版本。已保留普通连接，未请求密码。")
var adminLocal = errors.New("管理员模式仅在受保护的本机窗口中可用。")
var adminBusy = errors.New("请先结束交互终端，完成或取消当前操作，再切换管理员模式。")

type adminGrant struct {
	ctx    context.Context
	cancel context.CancelFunc
}

func (s *managedSession) operationContext() context.Context {
	if s.admin != nil {
		return s.admin.ctx
	}
	return s.ctx
}
func (s *managedSession) limitReview(end time.Time) time.Time {
	if !s.until.IsZero() && s.until.Before(end) {
		end = s.until
	}
	return end
}
func (s *managedSession) changeAdmin(next *adminGrant) {
	if s.admin != nil {
		s.admin.cancel()
	}
	s.ops.clear()
	s.forgetFile()
	s.shell.hide()
	// A new page starts from revision one and the prior token is retired.
	s.shell.revision, s.shell.focusRevision = 0, 0
	s.admin = next
	s.token = randomID()
}
func (s *managedSession) dropAdmin() {
	if s.admin != nil {
		s.changeAdmin(nil)
	}
}
func confirmAdmin(ctx context.Context, h ManagedProfile) bool {
	p := credentialPrompt{ctx: ctx, heading: "开启管理员模式 · sudo", details: true, body: h.summary() + "\r\n仅此连接的受控文件和运维操作以 root 执行。切换标签保留授权，退出管理员模式、断开或锁定即撤销。", label: "请核对目标和账户。下一步由 Windows Hello 验证，不会询问 sudo 密码。", action: "核对并验证"}
	return p.show()
}

// The renderer can request a transition but cannot choose a principal,
// duration, command, or credentials. Auth and network waits never hold b.mu.
func (m *Management) SetAdmin(id, token string, enable bool) error {
	b := m.b
	b.mu.Lock()
	s := b.currentManagedSession(id, token)
	if s == nil || s.host.User == "root" || s.uid == "0" || token == "" {
		b.mu.Unlock()
		return stale
	}
	if !enable {
		if s.admin == nil {
			b.mu.Unlock()
			return stale
		}
		s.dropAdmin()
		err := b.audit(id, "sudo 管理员模式", "已退出")
		b.mu.Unlock()
		return err
	}
	if remotePreviewActive() || remoteBuild == "1" {
		b.mu.Unlock()
		return adminLocal
	}
	if !s.hasSudo {
		b.mu.Unlock()
		return noSudo
	}
	if b.busy || s.admin != nil || s.reading || s.ops.plan != nil || s.filePlan != nil || s.shell.pending != nil || len(s.shell.panes) > 0 && !s.relaxed {
		b.mu.Unlock()
		return adminBusy
	}
	if m.front == nil || !m.front() || m.approveAdmin == nil {
		b.mu.Unlock()
		return errFocus
	}
	return b.openAdmin(s, id, token, m.front, func(ctx context.Context) bool {
		// In balanced mode the Hello prompt names the account and host itself.
		return s.relaxed || m.approveAdmin(ctx, s.host.ManagedProfile)
	}, "开启管理员模式")
}

// Called with b.mu held; releases it. Enabling sudo always needs Windows Hello.
func (b *Backend) openAdmin(s *managedSession, id, token string, front func() bool, confirm func(context.Context) bool, purpose string) error {
	b.busy = true
	s.reading = true
	approval, finish := context.WithTimeout(s.ctx, 90*time.Second)
	defer finish()
	b.cancelPrompt = finish
	b.mu.Unlock()
	defer func() { b.mu.Lock(); b.cancelPrompt = nil; s.reading = false; b.busy = false; b.mu.Unlock() }()
	valid := func() bool {
		return b.currentManagedSession(id, token) == s && s.admin == nil && approval.Err() == nil && !remotePreviewActive() && front()
	}
	check := func() bool { b.mu.Lock(); defer b.mu.Unlock(); return valid() }
	h := s.host
	prompt := withHelloText(approval, "YamiVPS · "+purpose+" · "+h.User+"@"+h.Address)
	if !confirm(approval) || !check() || !b.hello(prompt) || !check() {
		return denied
	}
	probe, done := context.WithTimeout(approval, 12*time.Second)
	stop := context.AfterFunc(probe, s.breakLink)
	result, err := readCommand(s.client, sudoProbe, 16)
	stopped := stop()
	done()
	b.mu.Lock()
	defer b.mu.Unlock()
	if !stopped || !valid() {
		return stale
	}
	if err != nil || result != "1\n" {
		if e := b.audit(id, "sudo 管理员模式", "免密能力不可用"); e != nil {
			return e
		}
		return noSudo
	}
	if e := b.audit(id, "sudo 管理员模式", "已验证 · 仅当前主机"); e != nil {
		return e
	}
	if !valid() {
		return stale
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.changeAdmin(&adminGrant{ctx: ctx, cancel: cancel})
	return nil
}
