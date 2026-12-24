package main

import (
	"context"
	"errors"
	"time"

	"github.com/Ymakercc/YamiVPS/internal/monitoring"
	"github.com/Ymakercc/YamiVPS/internal/security"
	route "github.com/Ymakercc/YamiVPS/internal/ssh"
	"golang.org/x/crypto/ssh"
)

// Lifetime of a management connection in balanced mode: keepalive, a bounded
// automatic reconnect, and what a screen lock takes away from a session.
// Strict sessions never reach any of this code.

var errSlowRead = errors.New("读取超时。连接已保留，稍后会自动再读一次。")
var errLinkLost = errors.New("连接已断开，正在自动重连。")
var errJobRunning = errors.New("锁定前提交的操作仍在进行，请等它完成，或断开此主机。")

// remoteJob is the one operation a session may have in flight.
type remoteJob struct {
	sent     bool               // the request reached the SSH channel
	readOnly bool               // a download, which may still finish locally
	detached bool               // the screen was locked after it was sent
	revoke   context.CancelFunc // ends the administrator grant it was using
}

func (b *Backend) holds(s *managedSession) bool {
	return b.running() && s.ctx.Err() == nil && (b.managed == s || b.parked[s.id] == s)
}

// begins is the last check before a request is sent. Behind a screen lock
// nothing new is sent. Only a download already under way may be published.
func (b *Backend) begins(s *managedSession, j *remoteJob, valid func() bool) bool {
	if j.detached {
		return j.readOnly && b.holds(s)
	}
	if !valid() {
		return false
	}
	j.sent = true
	return true
}

// settled allows the final receipt of a detached job to be recorded.
func (b *Backend) settled(s *managedSession, j *remoteJob) bool { return j.detached && b.holds(s) }

func (s *managedSession) endJob() {
	if j := s.job; j != nil {
		s.job = nil
		if j.revoke != nil {
			j.revoke()
		}
	}
}

// suspend removes everything a locked screen must not keep: administrator
// rights, previews, allowances, page tokens and terminal focus. The caller
// holds the lock.
func (s *managedSession) suspend() {
	if j := s.job; j != nil && j.sent && !j.detached {
		j.detached = true
		if s.admin != nil {
			j.revoke = s.admin.cancel
			s.admin = nil
		}
		s.ops.plan, s.ops.rows, s.ops.grants, s.ops.kind = nil, nil, nil, ""
		s.discardPlan()
	} else if j == nil || !j.detached {
		s.dropAdmin()
		s.ops.clear()
		s.forgetFile()
	}
	s.shell.hide()
	s.shell.revision, s.shell.focusRevision = 0, 0
	s.token = randomID()
}

// Only an unlocked, balanced workspace may reconnect a host whose pin and key
// were already confirmed. Root and password logins always need the person.
func (s *managedSession) recoverable() bool {
	return s.relaxed && s.host.Pin != "" && s.host.Method == "agent" && s.host.User != "root" && s.uid != "" && s.uid != "0"
}

var reconnectDelays = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 15 * time.Second, 30 * time.Second, 30 * time.Second, time.Minute, time.Minute, 2 * time.Minute, 3 * time.Minute}
var keepAliveTimeout = 30 * time.Second

func keepAlive(ctx context.Context, c *ssh.Client, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		reply := make(chan error, 1)
		go func() { _, _, e := c.SendRequest("keepalive@openssh.com", true, nil); reply <- e }()
		limit := time.NewTimer(keepAliveTimeout)
		select {
		case <-ctx.Done():
			limit.Stop()
			return
		case e := <-reply:
			limit.Stop()
			if e != nil {
				return
			}
		case <-limit.C:
			c.Close()
			return
		}
	}
}

// watch owns one transport until it ends.
func (m *Management) watch(s *managedSession, client *ssh.Client, heartbeat int) {
	if s.relaxed {
		go keepAlive(s.ctx, client, time.Duration(heartbeat)*time.Second)
	}
	if m.collect != nil {
		go m.collect(s, client)
	}
	go func() {
		_ = client.Wait()
		b := m.b
		b.mu.Lock()
		if s.client != client {
			b.mu.Unlock()
			return
		}
		if b.holds(s) {
			b.linkLost(s)
		}
		if !s.recoverable() || !b.balanced() || !b.holds(s) || b.isolated[s.id] {
			b.end(s)
			b.mu.Unlock()
			return
		}
		s.interrupt()
		_ = b.audit(s.id, "管理连接", "网络中断，开始自动重连")
		b.mu.Unlock()
		m.recover(s)
	}()
}
func (b *Backend) end(s *managedSession) {
	if b.managed == s {
		b.endFront()
	} else if b.parked[s.id] == s {
		b.endParked(s.id)
	}
}

// Nothing privileged or half-finished crosses a reconnect.
func (s *managedSession) interrupt() {
	s.dropAdmin()
	s.ops.clear()
	s.forgetFile()
	s.lost += len(s.shell.panes)
	s.shell.shutdown()
	s.shell.approved = false
	s.client = nil
	s.recovering = true
	s.stage = "reconnect"
}

func finalFailure(e error) bool {
	for _, stop := range []error{route.ErrHost, route.ErrAuth, route.ErrInvalidRoute, errUID, errAfterSign, errAgentSign, errNoPublicKey, security.ErrKey} {
		if errors.Is(e, stop) {
			return true
		}
	}
	return false
}

func (m *Management) recover(s *managedSession) {
	b := m.b
	var last error
	for _, pause := range reconnectDelays {
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(pause):
		}
		if last = m.reconnect(s); last == nil {
			return
		}
		if finalFailure(last) {
			break
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.holds(s) {
		return
	}
	reason := "多次尝试未成功，已停止"
	if finalFailure(last) {
		reason = "身份或主机核对未通过，已停止"
	}
	_ = b.audit(s.id, "自动重连", reason)
	b.end(s)
}

// Each attempt repeats the complete identity check: the live host key against
// the saved pin, the selected key only, and the same remote UID as before. The
// login compares the host key before it authenticates, so there is one contact.
func (m *Management) reconnect(s *managedSession) error {
	b := m.b
	ctx, cancel := context.WithCancel(s.ctx)
	limit := time.AfterFunc(time.Minute, cancel)
	keep := false
	defer func() {
		limit.Stop()
		if !keep {
			cancel()
		}
	}()
	valid := func() bool {
		if !b.holds(s) || !s.recovering || !b.balanced() || ctx.Err() != nil || b.isolated[s.id] {
			return false
		}
		i := b.managedIndex(s.id)
		return i >= 0 && b.data.Managed[i] == s.host
	}
	conflict := func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.running() {
			b.quarantine(saved{Profile: s.host.target()})
			_ = b.audit(s.id, "管理主机指纹冲突", "自动重连已阻断")
		}
	}
	b.mu.Lock()
	ok := valid()
	b.mu.Unlock()
	if !ok {
		return stale
	}
	hooks := m.loginHooks
	hooks.password = nil
	hooks.authorizeSign = func() bool { b.mu.Lock(); defer b.mu.Unlock(); return valid() }
	var uid string
	var hasSudo bool
	hooks.detectSudo = func() { hasSudo = true }
	hooks.setUID = func(id string) { uid = id }
	client, e := managedLogin(ctx, s.host.ManagedProfile, s.host.Pin, hooks, conflict)
	if e != nil {
		return e
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !limit.Stop() || !valid() {
		client.Close()
		return stale
	}
	if uid != s.uid {
		client.Close()
		return errUID
	}
	if e = b.audit(s.id, "自动重连", "主机指纹、密钥和账户均已重新核对"); e != nil {
		client.Close()
		return e
	}
	keep = true
	s.client = client
	s.hasSudo = hasSudo
	s.recovering = false
	s.stage = ""
	s.slow = 0
	s.counters = monitoring.Counters{}
	s.instance = randomID()
	if b.managed == s {
		s.token = randomID()
	}
	m.watch(s, client, b.data.Settings.Heartbeat)
	return nil
}

// breakLink gives up on a transport that no longer answers. A balanced
// session may then reconnect. A strict session ends.
func (s *managedSession) breakLink() {
	if s.relaxed && s.client != nil {
		go s.client.Close()
		return
	}
	s.cancel()
}

// In balanced mode an abandoned read first closes its own channel. The whole
// transport is closed only when the server ignores that as well.
type softCancel struct{}

func softContext(ctx context.Context, s *managedSession) context.Context {
	if s.relaxed {
		return context.WithValue(ctx, softCancel{}, true)
	}
	return ctx
}
func onCancel(ctx context.Context, c *ssh.Client, channel func()) func() bool {
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		if ctx.Value(softCancel{}) != nil {
			if channel != nil {
				channel()
			}
			select {
			case <-done:
				return
			case <-time.After(4 * time.Second):
			}
		}
		c.Close()
	})
	return func() bool { first := stop(); close(done); return first }
}
