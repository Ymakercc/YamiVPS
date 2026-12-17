package terminal

import (
	"bytes"
	"encoding/base64"
	"io"
	"os"
	"os/exec"
	"sort"
	"sync"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

type Session struct {
	nonce   string
	mu      sync.Mutex
	pc, job windows.Handle
	writer  io.WriteCloser
	buffer  bytes.Buffer
	closed  bool
	ended   bool
	drained bool
	sending bool // reserve input without blocking the application on pipe I/O
}

func (c *Session) Close() {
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
func (c *Session) Drain(r *os.File) {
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
func Start(command *exec.Cmd, nonce string, attach func(uint32), cleanup, exited func(), cols, rows int) (*Session, error) {
	success := false
	defer func() {
		if !success {
			cleanup()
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
	c := AttachWriter(nonce, w)
	if e = windows.CreatePseudoConsole(size(cols, rows), windows.Handle(in.Fd()), windows.Handle(out.Fd()), 0, &c.pc); e != nil {
		r.Close()
		return nil, e
	}
	in.Close()
	out.Close()
	go c.Drain(r)
	defer func() {
		if !success {
			windows.ClosePseudoConsole(c.pc)
		}
	}()
	a, e := windows.NewProcThreadAttributeList(2)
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
	// Inherit only the diagnostic writer. ConPTY retains stdin and stdout.
	// Drain to the caller's bounded sink, never to the user's terminal or disk.
	diag, wr, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer wr.Close()
	defer func() {
		if !success {
			diag.Close()
		}
	}()
	h := windows.Handle(wr.Fd())
	if e = windows.SetHandleInformation(h, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); e != nil {
		return nil, e
	}
	if e = a.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&h), unsafe.Sizeof(h)); e != nil {
		return nil, e
	}
	si.Flags = windows.STARTF_USESTDHANDLES
	si.StdErr = h
	var pi windows.ProcessInformation
	path, e := windows.UTF16PtrFromString(command.Path)
	if e != nil {
		return nil, e
	}
	dir, e := windows.UTF16PtrFromString(command.Dir)
	if e != nil {
		return nil, e
	}
	cmd, e := windows.UTF16PtrFromString(windows.ComposeCommandLine(command.Args))
	if e != nil {
		return nil, e
	}
	sort.Strings(command.Env)
	var env []uint16
	for _, v := range command.Env {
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
	if e = windows.CreateProcess(path, cmd, nil, nil, true, windows.CREATE_UNICODE_ENVIRONMENT|windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_SUSPENDED, &env[0], dir, &si.StartupInfo, &pi); e != nil {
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
	wr.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer diag.Close()
		_, _ = io.Copy(command.Stderr, diag)
	}()
	attach(pi.ProcessId)
	go func() {
		windows.WaitForSingleObject(pi.Process, windows.INFINITE)
		windows.CloseHandle(pi.Process)
		<-done
		exited()
		c.ProcessExited()
		cleanup()
	}()
	return c, nil
}
func size(cols, rows int) windows.Coord {
	return windows.Coord{X: int16(min(350, max(20, cols))), Y: int16(min(150, max(5, rows)))}
}

// AttachWriter also supports isolated in-memory console pipes.
func AttachWriter(nonce string, w io.WriteCloser) *Session { return &Session{nonce: nonce, writer: w} }
func (c *Session) Nonce() string                           { return c.nonce }

func (c *Session) ProcessExited() {
	c.mu.Lock()
	c.ended = true
	h := c.pc
	c.pc = 0
	c.mu.Unlock()
	if h != 0 {
		windows.ClosePseudoConsole(h)
	}
}

// Take returns encoded output and signals EOF only after draining the final bytes.
func (c *Session) Take() (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ended && c.drained && c.buffer.Len() == 0 {
		return "", true
	}
	return base64.StdEncoding.EncodeToString(c.buffer.Next(32768)), false
}

// Reserve a single write while the application holds its session lock.
// Write to the pipe outside that lock, then release under the same lock.
func (c *Session) BeginInput(text string) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sending || c.closed || c.ended || len(text) == 0 || len(text) > 8192 || !utf8.ValidString(text) {
		return nil
	}
	c.sending = true
	return sync.OnceValue(func() bool {
		c.mu.Lock()
		closed := c.closed || c.ended || !c.sending
		c.mu.Unlock()
		if closed {
			return false
		}
		n, err := io.WriteString(c.writer, text)
		return err == nil && n == len(text)
	})
}
func (c *Session) EndInput() { c.mu.Lock(); c.sending = false; c.mu.Unlock() }
func (c *Session) Resize(x, y int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pc != 0 {
		windows.ResizePseudoConsole(c.pc, size(x, y))
	}
}
