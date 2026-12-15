package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"sort"
	"sync"
	"time"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

type console struct {
	nonce   string
	mu      sync.Mutex
	pc, job windows.Handle
	writer  io.WriteCloser
	buffer  bytes.Buffer
	closed  bool
	ended   bool
	drained bool
	sending bool // protected by Backend.mu, never wait for a previous input write
}

func (c *console) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return
	}
	c.closed = true
	if c.job != 0 {
		windows.CloseHandle(c.job)
	}
	go c.writer.Close()
	c.buffer.Reset()
}
func (c *console) drain(r *os.File) {
	defer r.Close()
	defer func() {
		c.mu.Lock()
		c.drained = true
		c.mu.Unlock()
	}()
	buf := make([]byte, 16384)
	for {
		n, e := r.Read(buf)
		if n > 0 {
			c.mu.Lock()
			if !c.closed {
				if c.buffer.Len()+n > 512<<10 {
					c.buffer.Reset()
					c.buffer.WriteString("\x1bc\r\n[输出过多，已省略较早内容]\r\n")
				}
				c.buffer.Write(buf[:n])
			}
			c.mu.Unlock()
		}
		if e != nil {
			return
		}
	}
}
func spawn(ch *channel, cols, rows int) (*console, error) {
	success := false
	defer func() {
		if !success {
			ch.cleanup()
		}
	}()
	in, w, e := os.Pipe()
	if e != nil {
		return nil, e
	}
	defer in.Close()
	defer func() {
		if !success {
			w.Close()
		}
	}()
	r, out, e := os.Pipe()
	if e != nil {
		return nil, e
	}
	defer out.Close()
	c := &console{nonce: randomID(), writer: w}
	if e = windows.CreatePseudoConsole(size(cols, rows), windows.Handle(in.Fd()), windows.Handle(out.Fd()), 0, &c.pc); e != nil {
		r.Close()
		return nil, e
	}
	in.Close()
	out.Close()
	go c.drain(r)
	defer func() {
		if !success {
			windows.ClosePseudoConsole(c.pc)
		}
	}()
	a, e := windows.NewProcThreadAttributeList(1)
	if e != nil {
		return nil, e
	}
	defer a.Delete()
	ok, _, e := windows.NewLazySystemDLL("kernel32.dll").NewProc("UpdateProcThreadAttribute").Call(uintptr(unsafe.Pointer(a.List())), 0, windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, uintptr(c.pc), unsafe.Sizeof(c.pc), 0, 0)
	if ok == 0 {
		return nil, e
	}
	var si windows.StartupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	si.ProcThreadAttributeList = a.List()
	var pi windows.ProcessInformation
	path, e := windows.UTF16PtrFromString(ch.cmd.Path)
	if e != nil {
		return nil, e
	}
	dir, e := windows.UTF16PtrFromString(ch.cmd.Dir)
	if e != nil {
		return nil, e
	}
	cmd, e := windows.UTF16PtrFromString(windows.ComposeCommandLine(ch.cmd.Args))
	if e != nil {
		return nil, e
	}
	sort.Strings(ch.cmd.Env)
	var env []uint16
	for _, v := range ch.cmd.Env {
		u, e := windows.UTF16FromString(v)
		if e != nil {
			return nil, e
		}
		env = append(env, u...)
	}
	env = append(env, 0)
	c.job, e = windows.CreateJobObject(nil, nil)
	if e != nil {
		return nil, e
	}
	defer func() {
		if !success {
			windows.CloseHandle(c.job)
		}
	}()
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, e = windows.SetInformationJobObject(c.job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); e != nil {
		return nil, e
	}
	if e = windows.CreateProcess(path, cmd, nil, nil, false, windows.CREATE_UNICODE_ENVIRONMENT|windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_SUSPENDED, &env[0], dir, &si.StartupInfo, &pi); e != nil {
		return nil, e
	}
	defer windows.CloseHandle(pi.Thread)
	defer func() {
		if !success {
			windows.TerminateProcess(pi.Process, 1)
			windows.CloseHandle(pi.Process)
		}
	}()
	if e = windows.AssignProcessToJobObject(c.job, pi.Process); e != nil {
		return nil, e
	}
	if _, e = windows.ResumeThread(pi.Thread); e != nil {
		return nil, e
	}
	success = true
	ch.attach(pi.ProcessId)
	go func() {
		windows.WaitForSingleObject(pi.Process, windows.INFINITE)
		windows.CloseHandle(pi.Process)
		c.mu.Lock()
		c.ended = true
		h := c.pc
		c.pc = 0
		c.mu.Unlock()
		windows.ClosePseudoConsole(h)
		ch.cleanup()
	}()
	return c, nil
}
func size(cols, rows int) windows.Coord {
	return windows.Coord{X: int16(min(350, max(20, cols))), Y: int16(min(150, max(5, rows)))}
}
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
	if t == nil || t.Admin == "" || t.pending || t.ticket != nil || b.busy || !t.canOpenPane(parent) {
		b.mu.Unlock()
		return "", denied
	}
	epoch := b.epoch
	b.busy = true
	ctx, end := context.WithTimeout(t.ctx, 80*time.Second)
	defer end()
	b.mu.Unlock()
	ok := b.verify(ctx)
	var ch *channel
	var err error
	if ok && ctx.Err() == nil {
		ch, err = dial(t.ctx, t.saved, "pty", "")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.busy = false
	if b.match(id, token) != t || b.epoch != epoch || !t.canOpenPane(parent) || !ok || ctx.Err() != nil {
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
	c, e := spawn(ch, cols, rows)
	if e != nil {
		return "", errors.New("无法启动系统终端")
	}
	if parent != "" {
		t.secondary = c
		return c.nonce, nil
	}
	t.terminal = c
	t.Until = b.now().Add(10 * time.Minute).UnixMilli()
	return c.nonce, nil
}
func (t *tab) canOpenPane(parent string) bool {
	if parent == "" {
		return t.terminal == nil
	}
	return t.terminal != nil && t.terminal.nonce == parent && t.secondary == nil
}
func (b *Backend) EndTerminal(id, nonce string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.endTerminal(id, nonce)
}
func (b *Backend) endTerminal(id, nonce string) {
	if t := b.tabs[id]; t != nil && t.secondary != nil && t.secondary.nonce == nonce {
		t.secondary.close()
		t.secondary = nil
		_ = b.audit(id, "关闭分屏", "已撤销")
		return
	}
	if t := b.tabs[id]; t != nil && t.terminal != nil && t.terminal.nonce == nonce {
		b.revoke(t)
		_ = b.audit(id, "临时管理", "已撤销")
	}
}
func (b *Backend) term(id, nonce string) *console {
	if !b.alive() || b.active != id {
		return nil
	}
	t := b.tabs[id]
	if t == nil || t.Status != "在线" || t.terminal == nil {
		return nil
	}
	if t.secondary != nil && t.secondary.nonce == nonce {
		return t.secondary
	}
	if t.terminal.nonce != nonce {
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
	c.mu.Lock()
	if c.ended && c.drained && c.buffer.Len() == 0 {
		c.mu.Unlock()
		if t := b.tabs[id]; t.secondary == c {
			c.close()
			t.secondary = nil
			return "", errors.New("分屏已关闭")
		}
		b.revoke(b.tabs[id])
		return "", errors.New("终端已关闭，管理权限已撤销")
	}
	chunk := base64.StdEncoding.EncodeToString(c.buffer.Next(32768))
	c.mu.Unlock()
	return chunk, nil
}
func (b *Backend) Send(id, nonce, text string) error {
	b.mu.Lock()
	c := b.term(id, nonce)
	if c == nil || c.sending || len(text) == 0 || len(text) > 8192 || !utf8.ValidString(text) {
		b.mu.Unlock()
		return stale
	}
	c.mu.Lock()
	closed := c.closed || c.ended
	c.mu.Unlock()
	if closed {
		b.mu.Unlock()
		return stale
	}
	c.sending = true
	b.mu.Unlock()

	// Pipe I/O must not hold the workspace lock. Never retry a partial write.
	n, err := io.WriteString(c.writer, text)
	b.mu.Lock()
	defer b.mu.Unlock()
	c.sending = false
	if b.term(id, nonce) != c {
		return stale
	}
	if err != nil || n != len(text) {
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
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pc != 0 {
		windows.ResizePseudoConsole(c.pc, size(x, y))
	}
}
