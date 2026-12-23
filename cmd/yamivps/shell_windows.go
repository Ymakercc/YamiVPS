package main

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"
)

// Only registered by the management preview. The existing ConPTY/dual-account
// path has separate grants and never accepts these pane or focus IDs.
type ShellDesk struct {
	b       *Backend
	front   func() bool
	confirm func(context.Context, ManagedProfile, string, string) bool
}

type shellState struct {
	pastePrompt, pasteQueued bool
	inputEpoch               uint64 // Every blur invalidates pending keyboard and paste writes.
	panes                    map[string]*managedPane
	view, focus, active      string
	revision, focusRevision  uint32
	pending                  context.CancelFunc
}

type managedPane struct {
	until                  time.Time
	expiry                 *time.Timer
	permit                 func() bool // one dispatch only, protected by b.mu
	channel                *ssh.Session
	in                     io.WriteCloser
	name                   string
	stop                   chan struct{}
	once                   sync.Once
	output                 chan []byte
	done                   chan struct{}
	failed                 bool // published by closing done
	sent, received, layout uint32
	writing, resizing      bool
}
type ShellFrame struct {
	Sequence    uint32
	Data        string
	End, Failed bool
}

var shellEnded = errors.New("终端授权或输入焦点已失效，请核对目标后重新选择终端")
var shellUnknown = errors.New("输入结果未知，已关闭该终端，不会重发。请先核对远端状态")
var shellUnavailable = errors.New("无法建立交互终端，请检查主机是否允许 PTY")
var pasteDenied = errors.New("仅允许粘贴不含隐藏字符的纯文本，最多 4096 字节和 32 行")
var sequenceKey = regexp.MustCompile("^\x1b(?:\\[[0-9;]{0,14}[A-Za-z~]|O[A-Za-z]|[ -~])$")

func terminalForeground() bool {
	h := hwnd()
	if h == 0 {
		return false
	}
	current, _, _ := user.NewProc("GetForegroundWindow").Call()
	if current != h {
		return false
	}
	for _, name := range []string{"IsWindowVisible", "IsWindowEnabled", "IsIconic"} {
		v, _, _ := user.NewProc(name).Call(h)
		if (v != 0) == (name == "IsIconic") {
			return false
		}
	}
	return true
}

func confirmShell(ctx context.Context, h ManagedProfile, name, text string) bool {
	risk := "可执行该账户允许的任意命令。关闭终端后，远端进程可能继续运行。"
	if h.User == "root" {
		risk = "root 可修改整台服务器。关闭终端后，远端进程可能继续运行。"
	}
	p := credentialPrompt{ctx: ctx, details: true, heading: "开启交互终端", body: h.summary() + "\r\n目标   " + name + "\r\n" + risk, label: "请核对主机和账户。需 Windows Hello 验证，每个终端最多授权 10 分钟，锁定或断开即结束。", action: "核对并验证"}
	if text != "" {
		p.heading = "粘贴预览 · " + name
		p.action = "确认发送"
		p.label = "每个换行都会发送回车，可能立即执行命令。行号不会发送。"
		lines := strings.Split(text, "\n")
		p.body += fmt.Sprintf("\r\n共 %d 行，%d 个回车\r\n", len(lines), len(lines)-1)
		for i, line := range lines {
			p.body += fmt.Sprintf("%02d  │ %s\r\n", i+1, line)
		}
	}
	return p.show()
}

func (s *shellState) blur() {
	s.inputEpoch++
	s.active = ""
	s.focus = ""
	s.pasteQueued = false
}
func (s *shellState) watchForeground(front func() bool) {
	if (s.focus != "" || s.pasteQueued) && !front() {
		s.blur()
	}
}

// Claim a write only at the last local boundary before the SSH stdin pipe.
// No workspace lock is held during blocking I/O. Once handed to SSH a write
// cannot be recalled and is never automatically retried.
type focusedInput struct {
	pipe  io.WriteCloser
	claim func() bool
}

func (w *focusedInput) Close() error { return w.pipe.Close() }
func (w *focusedInput) Write(data []byte) (int, error) {
	if !w.claim() {
		return 0, shellEnded
	}
	return w.pipe.Write(data)
}
func (s *shellState) hide() {
	s.blur()
	s.view = ""
	if s.pending != nil {
		s.pending()
	}
}
func (s *shellState) shutdown() {
	s.hide()
	for _, p := range s.panes {
		p.close()
	}
	s.panes = nil
}
func (p *managedPane) close() {
	p.once.Do(func() {
		if p.expiry != nil {
			p.expiry.Stop()
		}
		close(p.stop)
		go p.channel.Close()
	})
}
func (p *managedPane) exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// SSH supplies stdout and stderr concurrently. Backpressure limits the queue
// to 16 x 16 KiB per pane even when the page is hidden. Closing wakes writers.
func (p *managedPane) Write(data []byte) (int, error) {
	n := 0
	for len(data) > 0 {
		size := min(len(data), 16<<10)
		chunk := append([]byte(nil), data[:size]...)
		select {
		case <-p.stop:
			return n, io.ErrClosedPipe
		case p.output <- chunk:
			n += size
			data = data[size:]
		}
	}
	return n, nil
}
func (d *ShellDesk) current(id, token string) *managedSession {
	return d.b.currentManagedSession(id, token)
}
func (b *Backend) currentManagedSession(id, token string) *managedSession {
	if !b.alive() {
		return nil
	}
	s := b.managed
	if s == nil || s.id != id || s.token != token || s.ctx.Err() != nil || s.client == nil || s.uid == "" || s.host.Pin == "" || b.isolated[id] {
		return nil
	}
	return s
}
func (d *ShellDesk) ready(s *managedSession, view string) bool {
	return s != nil && view != "" && s.shell.view == view && !s.reading && !d.b.busy && d.front()
}

// Delayed bridge calls cannot resurrect a previous page, focus or host.
func (d *ShellDesk) Page(id, token string, revision uint32, visible bool) (string, error) {
	d.b.mu.Lock()
	defer d.b.mu.Unlock()
	s := d.current(id, token)
	if s == nil || s.admin != nil || revision <= s.shell.revision {
		return "", shellEnded
	}
	t := &s.shell
	t.revision = revision
	t.hide()
	if visible {
		if s.reading || d.b.busy || s.filePlan != nil || !d.front() {
			return "", shellEnded
		}
		s.ops.leave()
		t.view = randomID()
		t.focusRevision = 0
	}
	return t.view, nil
}
func (d *ShellDesk) Focus(id, token, view, key string, revision uint32) (string, error) {
	d.b.mu.Lock()
	defer d.b.mu.Unlock()
	s := d.current(id, token)
	if s == nil || view == "" || s.shell.view != view || revision <= s.shell.focusRevision {
		return "", shellEnded
	}
	t := &s.shell
	t.focusRevision = revision
	// Opening a native paste preview deactivates the webview. Do not grant
	// focus here. The preview itself still requires explicit confirmation.
	if key == "@window" && t.pastePrompt {
		return "", nil
	}
	t.blur()
	if key == "" || key == "@window" {
		return "", nil
	}
	p := t.panes[key]
	if !d.ready(s, view) || p == nil || p.exited() || p.writing {
		return "", shellEnded
	}
	t.focus = randomID()
	t.active = key
	return t.focus, nil
}
func dimensions(cols, rows int) bool { return cols >= 15 && cols <= 400 && rows >= 4 && rows <= 180 }
func (t *shellState) next(parent string) string {
	if parent == "" && len(t.panes) == 0 {
		return "终端 1"
	}
	if len(t.panes) != 1 || t.panes[parent] == nil || t.panes[parent].exited() {
		return ""
	}
	if t.panes[parent].name == "终端 1" {
		return "终端 2"
	}
	return "终端 1"
}

func (d *ShellDesk) Open(id, token, view, parent string, cols, rows int) (string, error) {
	if remotePreviewActive() {
		return "", remoteRestricted
	}
	b := d.b
	b.mu.Lock()
	s := d.current(id, token)
	if !d.ready(s, view) || s.admin != nil || !dimensions(cols, rows) || s.shell.next(parent) == "" {
		b.mu.Unlock()
		return "", shellEnded
	}
	t := &s.shell
	t.blur()
	name := t.next(parent)
	ctx, cancel := context.WithTimeout(s.ctx, 90*time.Second)
	t.pending = cancel
	b.busy = true
	b.mu.Unlock()
	defer func() {
		cancel()
		b.mu.Lock()
		t.pending = nil
		b.busy = false
		b.mu.Unlock()
	}()
	valid := func() bool {
		return d.current(id, token) == s && t.view == view && t.next(parent) == name && ctx.Err() == nil && d.front()
	}
	if !d.confirm(ctx, s.host.ManagedProfile, name, "") || ctx.Err() != nil || !b.verify(ctx) {
		return "", denied
	}
	b.mu.Lock()
	expires := b.now().Add(10 * time.Minute)
	if !s.until.IsZero() && s.until.Before(expires) {
		expires = s.until
	}
	ok := valid() && b.audit(id, "交互终端", "已批准单个实例") == nil
	b.mu.Unlock()
	if !ok {
		return "", shellEnded
	}
	// Do not hold the workspace mutex over SSH. A stalled channel open or
	// request cannot survive cancellation or leave an authenticated zombie.
	limit, end := context.WithTimeout(ctx, 12*time.Second)
	defer end()
	guard := context.AfterFunc(limit, s.cancel)
	defer guard()
	ch, e := s.client.NewSession()
	if e != nil {
		return "", shellUnavailable
	}
	p := &managedPane{name: name, channel: ch, stop: make(chan struct{}), done: make(chan struct{}), output: make(chan []byte, 16)}
	keep := false
	defer func() {
		if !keep {
			p.close()
		}
	}()
	ch.Stdout = p
	ch.Stderr = p
	stdin, e := ch.StdinPipe()
	if e != nil {
		return "", shellUnavailable
	}
	p.in = &focusedInput{pipe: stdin, claim: func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		permit := p.permit
		p.permit = nil
		return permit != nil && permit()
	}}
	still := func() bool { b.mu.Lock(); defer b.mu.Unlock(); return valid() && limit.Err() == nil }
	if !still() {
		return "", shellEnded
	}
	if ch.RequestPty("xterm-256color", rows, cols, ssh.TerminalModes{ssh.TTY_OP_ISPEED: 38400, ssh.TTY_OP_OSPEED: 38400}) != nil {
		return "", shellUnavailable
	}
	if !still() {
		return "", shellEnded
	}
	if ch.Shell() != nil {
		return "", shellUnavailable
	}
	go func() { p.failed = ch.Wait() != nil; close(p.done) }()
	b.mu.Lock()
	defer b.mu.Unlock()
	if !guard() || limit.Err() != nil || !valid() {
		return "", shellEnded
	}
	if t.panes == nil {
		t.panes = make(map[string]*managedPane)
	}
	key := randomID()
	p.until = expires
	ttl := expires.Sub(b.now())
	if ttl <= 0 {
		return "", shellEnded
	}
	p.expiry = time.AfterFunc(ttl, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if t.panes[key] == p {
			t.remove(key)
		}
	})
	t.panes[key] = p
	keep = true
	return key, nil
}

// A workspace-bound SSH transport must never extend interactive authorization.
func (t *shellState) expire(now time.Time) {
	for key, p := range t.panes {
		if !p.until.IsZero() && (!now.Before(p.until) || now.UnixMilli() >= p.until.UnixMilli()) {
			t.remove(key)
		}
	}
}
func (t *shellState) remove(key string) {
	p := t.panes[key]
	if p == nil {
		return
	}
	if t.active == key {
		t.blur()
	}
	if t.pending != nil {
		t.pending()
	}
	delete(t.panes, key)
	p.close()
}
func (d *ShellDesk) Close(id, token, key string) {
	d.b.mu.Lock()
	defer d.b.mu.Unlock()
	if s := d.current(id, token); s != nil {
		s.shell.remove(key)
	}
}
func (d *ShellDesk) Read(id, token, view, key string) (ShellFrame, error) {
	d.b.mu.Lock()
	defer d.b.mu.Unlock()
	s := d.current(id, token)
	var frame ShellFrame
	if s == nil || view == "" || s.shell.view != view {
		return frame, shellEnded
	}
	p := s.shell.panes[key]
	if p == nil {
		return frame, shellEnded
	}
	// Wait() closes done only after both output pumps have finished.
	ended := p.exited()
	select {
	case chunk := <-p.output:
		p.received++
		frame.Sequence = p.received
		frame.Data = base64.StdEncoding.EncodeToString(chunk)
		clear(chunk)
	default:
		if ended {
			frame.End = true
			frame.Failed = p.failed
			s.shell.remove(key)
		}
	}
	return frame, nil
}
func (d *ShellDesk) Resize(id, token, view, key string, seq uint32, cols, rows int) error {
	b := d.b
	b.mu.Lock()
	s := d.current(id, token)
	if s == nil || view == "" || s.shell.view != view || !dimensions(cols, rows) {
		b.mu.Unlock()
		return shellEnded
	}
	p := s.shell.panes[key]
	if p == nil || p.exited() || p.resizing || seq <= p.layout {
		b.mu.Unlock()
		return shellEnded
	}
	p.layout = seq
	p.resizing = true
	b.mu.Unlock()
	timer := time.AfterFunc(6*time.Second, s.cancel)
	err := p.channel.WindowChange(rows, cols)
	timer.Stop()
	b.mu.Lock()
	defer b.mu.Unlock()
	p.resizing = false
	if err != nil || d.current(id, token) != s || s.shell.panes[key] != p || s.shell.view != view {
		return shellEnded
	}
	return nil
}

func printable(text string, multi bool) bool {
	if text == "" || !utf8.ValidString(text) {
		return false
	}
	for _, r := range text {
		if multi && r == '\n' {
			continue
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r) || r == utf8.RuneError {
			return false
		}
	}
	return true
}
func keyboard(text string) bool {
	if len(text) > 256 {
		return false
	}
	if len(text) == 1 && text[0] > 0 && text[0] < 128 {
		return true
	}
	return printable(text, false) || sequenceKey.MatchString(text)
}
func (d *ShellDesk) Send(id, token, view, key, focus string, seq uint32, text string, paste bool) error {
	if paste {
		if len(text) > 4096 || strings.Count(text, "\n") >= 32 || !printable(text, true) {
			return pasteDenied
		}
	} else if !keyboard(text) {
		return denied
	}
	b := d.b
	b.mu.Lock()
	s := d.current(id, token)
	if !d.ready(s, view) || focus == "" || s.shell.active != key || s.shell.focus != focus {
		if s != nil && !d.front() {
			s.shell.blur()
		}
		b.mu.Unlock()
		return shellEnded
	}
	t := &s.shell
	p := t.panes[key]
	if p == nil || p.writing || p.exited() || seq == 0 || seq != p.sent+1 {
		b.mu.Unlock()
		return shellEnded
	}
	p.sent = seq
	p.writing = true
	epoch := t.inputEpoch
	if paste {
		ctx, cancel := context.WithTimeout(s.ctx, 60*time.Second)
		t.blur()
		epoch = t.inputEpoch
		t.pastePrompt = true
		t.pending = cancel
		b.busy = true
		b.mu.Unlock()
		ok := d.confirm(ctx, s.host.ManagedProfile, p.name, text)
		b.mu.Lock()
		b.busy = false
		t.pastePrompt = false
		t.pending = nil
		ok = ok && ctx.Err() == nil
		cancel()
		if !ok || t.inputEpoch != epoch || d.current(id, token) != s || !d.ready(s, view) || t.panes[key] != p || p.exited() {
			p.writing = false
			b.mu.Unlock()
			return denied
		}
		t.pasteQueued = true
		text = strings.ReplaceAll(text, "\n", "\r")
	}
	p.permit = func() bool {
		return d.current(id, token) == s && d.ready(s, view) && t.inputEpoch == epoch &&
			t.panes[key] == p && !p.exited() && p.writing && p.sent == seq &&
			(paste || t.active == key && t.focus == focus)
	}
	b.mu.Unlock()
	timer := time.AfterFunc(6*time.Second, s.cancel)
	n, e := io.WriteString(p.in, text)
	timer.Stop()
	b.mu.Lock()
	defer b.mu.Unlock()
	p.writing = false
	if paste && epoch == t.inputEpoch {
		t.pasteQueued = false
	}
	p.permit = nil
	if e == shellEnded || d.current(id, token) != s || t.panes[key] != p {
		return shellEnded
	}
	if e != nil || n != len(text) {
		t.remove(key)
		return shellUnknown
	}
	return nil
}
