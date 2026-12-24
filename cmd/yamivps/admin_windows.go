package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// No shell, cached sudo credentials, renderer command, or TTY.
// The SSH login UID is never rewritten. Only internal file and operation
// requests bound to the current foreground lease may use these prefixes.
// With -S, sudo reads the password from standard input. Some versions read ahead
// and would swallow the helper's data, and any version would try that data as a
// second password. So the data waits until the helper says that it has started.
// The password never appears in a command line or in the answer.
const sudoPrefix = "/usr/bin/sudo -n -k -u root -- "
const sudoAsk = "/usr/bin/sudo -S -k -u root -- "
const sudoCheck = "/usr/bin/python3 -I -S -B -c 'import os,pwd,sys;print(int(os.getuid()==os.geteuid()==0 and pwd.getpwuid(0).pw_name==\"root\" and sys.version_info>=(3,8)))'"

const sudoProbe = sudoPrefix + sudoCheck

var noSudo = errors.New("服务器上没有可用的 /usr/bin/sudo 或 Python 3。已保留普通连接。")
var badSudo = errors.New("sudo 密码不正确，或此账户没有 sudo 权限。已保留普通连接，没有自动重试。")
var adminLocal = errors.New("管理员模式仅在受保护的本机窗口中可用。")
var adminBusy = errors.New("请先结束交互终端，完成或取消当前操作，再切换管理员模式。")

type adminGrant struct {
	ctx    context.Context
	cancel context.CancelFunc
	secret *sudoSecret // nil when the server does not ask for a password
}

// sudoSecret lives as long as one grant. It is erased when administrator mode
// ends, which includes a lock, a dropped connection and a manual exit.
type sudoSecret struct {
	mu   sync.Mutex
	line []byte
}
type sudoKey struct{}

func (p *sudoSecret) erase() {
	if p != nil {
		p.mu.Lock()
		clear(p.line)
		p.line = nil
		p.mu.Unlock()
	}
}

// reader hands out one use and erases its own copy afterwards.
func (p *sudoSecret) reader() io.Reader {
	p.mu.Lock()
	defer p.mu.Unlock()
	return &onceLine{data: bytes.Clone(p.line)}
}

type onceLine struct{ data []byte }

func (r *onceLine) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.data)
	clear(r.data[:n])
	r.data = r.data[n:]
	return n, nil
}

const started = "YV+\n"

func announced(program string) string {
	return strings.Replace(program, " -c '", " -c 'import os;os.write(1,b\"YV+\\n\")\n", 1)
}

// elevated adds sudo to one fixed helper. Without a verified password it uses
// the form that never asks, so a helper's input cannot be taken for one.
func elevated(ctx context.Context, program string, input io.Reader, output io.Writer) (string, io.Reader, io.Writer) {
	p, ok := ctx.Value(sudoKey{}).(*sudoSecret)
	if !ok || p == nil {
		return sudoPrefix + program, input, output
	}
	start := &startMark{next: output, seen: make(chan struct{})}
	return sudoAsk + announced(program), io.MultiReader(p.reader(), &heldInput{ctx: ctx, start: start, next: input}), start
}

// startMark removes the helper's first line from its answer.
type startMark struct {
	next io.Writer
	got  int
	seen chan struct{}
}

func (w *startMark) Write(p []byte) (int, error) {
	n := 0
	for ; w.got < len(started) && n < len(p); n++ {
		if p[n] != started[w.got] {
			return n, errRead
		}
		if w.got++; w.got == len(started) {
			close(w.seen)
		}
	}
	if n == len(p) {
		return n, nil
	}
	m, e := w.next.Write(p[n:])
	return n + m, e
}

type heldInput struct {
	ctx   context.Context
	start *startMark
	next  io.Reader
	open  bool
}

// The password was verified when administrator mode started. If it no longer
// works, ending the input makes sudo stop instead of waiting for another one.
func (r *heldInput) Read(p []byte) (int, error) {
	if !r.open {
		limit := time.NewTimer(12 * time.Second)
		defer limit.Stop()
		select {
		case <-r.start.seen:
			r.open = true
		case <-r.ctx.Done():
			return 0, io.EOF
		case <-limit.C:
			return 0, io.EOF
		}
	}
	return r.next.Read(p)
}

// asRoot covers administrator mode and a direct root login. The latter always
// follows the strict rules, so every change there needs Windows Hello.
func (s *managedSession) asRoot() bool {
	return s.admin != nil || s.uid == "0" && s.host.User == "root"
}
func (q fileWire) asRoot() bool { return q.User == "root" && q.UID == "0" }
func (s *managedSession) withSudo(ctx context.Context) context.Context {
	if s.admin != nil && s.admin.secret != nil {
		return context.WithValue(ctx, sudoKey{}, s.admin.secret)
	}
	return ctx
}

// Only the password is sent, then the input ends, so nothing else is ever tried
// as one. Some versions of sudo-rs still log the end of input as two attempts.
func (p *sudoSecret) check(ctx context.Context, c *ssh.Client) bool {
	s, e := c.NewSession()
	if e != nil {
		return false
	}
	defer s.Close()
	stop := context.AfterFunc(ctx, func() { s.Close() })
	defer stop()
	out := &limited{n: 16}
	s.Stdin, s.Stdout = p.reader(), out
	return s.Run(sudoAsk+sudoCheck) == nil && out.buf.String() == "1\n" && ctx.Err() == nil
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
		s.admin.secret.erase()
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
	p := credentialPrompt{ctx: ctx, heading: "开启管理员模式 · sudo", details: true, body: h.summary() + "\r\n仅此连接的受控文件和运维操作以 root 执行。切换标签保留授权，退出管理员模式、断开或锁定即撤销。", label: "请核对目标和账户。下一步由 Windows Hello 验证。服务器要求 sudo 密码时，会再用系统窗口询问一次。", action: "核对并验证"}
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
	return b.openAdmin(s, id, token, m.front, m.sudoPassword, func(ctx context.Context) bool {
		// In balanced mode the Hello prompt names the account and host itself.
		return s.relaxed || m.approveAdmin(ctx, s.host.ManagedProfile)
	}, "开启管理员模式")
}

// Called with b.mu held; releases it. Enabling sudo always needs Windows Hello.
func (b *Backend) openAdmin(s *managedSession, id, token string, front func() bool, password func(context.Context, ManagedProfile) ([]byte, error), confirm func(context.Context) bool, purpose string) error {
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
	// A server that needs no password answers the first check. Asking for a
	// password is a second step, so it is never sent where it is not wanted.
	timed := func(run func(context.Context) bool) (ok, live bool) {
		probe, done := context.WithTimeout(approval, 12*time.Second)
		defer done()
		stop := context.AfterFunc(probe, s.breakLink)
		ok = run(probe)
		return ok, stop()
	}
	allowed, live := timed(func(context.Context) bool {
		result, err := readCommand(s.client, sudoProbe, 16)
		return err == nil && result == "1\n"
	})
	var secret *sudoSecret
	if live && !allowed && password != nil && check() {
		value, err := password(approval, h.ManagedProfile)
		if err != nil || len(value) == 0 || !check() {
			clear(value)
			return errInput
		}
		secret = &sudoSecret{line: append(append(make([]byte, 0, len(value)+1), value...), '\n')}
		clear(value)
		allowed, live = timed(func(c context.Context) bool { return secret.check(c, s.client) })
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	granted := false
	defer func() {
		if !granted {
			secret.erase()
		}
	}()
	if !live || !valid() {
		return stale
	}
	if !allowed {
		if e := b.audit(id, "sudo 管理员模式", "未获授权"); e != nil {
			return e
		}
		return badSudo
	}
	if e := b.audit(id, "sudo 管理员模式", "已验证 · 仅当前主机"); e != nil {
		return e
	}
	if !valid() {
		return stale
	}
	ctx, cancel := context.WithCancel(s.ctx)
	if secret != nil {
		ctx = context.WithValue(ctx, sudoKey{}, secret)
	}
	s.changeAdmin(&adminGrant{ctx: ctx, cancel: cancel, secret: secret})
	granted = true
	return nil
}
