package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Probe only. Never infer an authorization from an exit code or from a UI message.
type Probe struct {
	cancelOnly bool
	busy       atomic.Bool
	mu         sync.Mutex
	generation uint64
	step       int
	ask        func(uintptr) (int32, error)
	record     func(string)
	ctx        context.Context
}

func (p *Probe) Verify() string {
	if !p.busy.CompareAndSwap(false, true) {
		return "正在等待 Windows Hello，请勿重复点击"
	}
	defer p.busy.Store(false)
	h, e := mainWindow()
	if e != nil {
		return "窗口不匹配，保持锁定"
	}
	return p.attempt(h, time.Now())
}
func (p *Probe) reset() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.step = 0
	p.generation++
	p.record("reset-locked")
}
func (p *Probe) attempt(h uintptr, start time.Time) string {
	p.mu.Lock()
	generation, n := p.generation, p.step
	p.mu.Unlock()
	if n == 2 {
		return "两项验证通过。可关闭窗口"
	}
	p.record("begin")
	v, e := p.ask(h)
	p.mu.Lock()
	defer p.mu.Unlock()
	if generation != p.generation || time.Since(start) >= 80*time.Second || p.ctx.Err() != nil {
		p.record("expired-locked")
		return "请求已失效，保持锁定。请重新验证"
	}
	if e != nil {
		p.record("worker-error-locked")
		return "验证未完成，保持锁定。请点击重试"
	}
	if v == 6 {
		p.step = 1
		p.record("cancel-locked")
		return "取消后保持锁定。请再次点击并完成验证"
	}
	if v != 0 {
		p.record("denied-locked")
		return "未通过，保持锁定。请点击重试"
	}
	if n == 0 {
		p.record("verified-before-cancel-locked")
		return "仍需测试取消。请再次点击，在系统窗口选择取消"
	}
	p.step = 2
	p.record("both-passed")
	return "两项验证通过，测试结束。可关闭窗口"
}

func (p *Probe) native(h uintptr) (int32, error) {
	exe, e := os.Executable()
	if e != nil {
		return -1, e
	}
	ctx, cancel := context.WithTimeout(p.ctx, 80*time.Second)
	defer cancel()
	mode := "--native-hello"
	if p.cancelOnly {
		mode = "--synthetic-cancel"
	}
	cmd := exec.CommandContext(ctx, exe, mode, strconv.FormatUint(uint64(h), 10))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	cmd.WaitDelay = 2 * time.Second
	var reply bytes.Buffer
	cmd.Stdout = &reply
	// No UI, token, key or user input is forwarded. Only fixed native status codes.
	if e = cmd.Start(); e != nil {
		return -1, e
	}
	p.record("worker-started")
	if e = cmd.Wait(); e != nil {
		var exit *exec.ExitError
		if errors.As(e, &exit) {
			p.record(fmt.Sprintf("worker-exit-%08x", uint32(exit.ExitCode())))
		}
		return -1, e
	}
	p.record("worker-returned")
	after, e := mainWindow()
	if e != nil || after != h || ctx.Err() != nil {
		return -1, errors.New("stale window")
	}
	return parseReply(reply.String())
}
func parseReply(s string) (int32, error) {
	for v := int32(0); v <= 6; v++ {
		if s == fmt.Sprintf("M0:%d\n", v) {
			return v, nil
		}
	}
	return -1, errors.New("invalid reply")
}

func runWorker(arg string) int {
	value, e := strconv.ParseUint(arg, 10, 64)
	if e != nil || value == 0 {
		return 10
	}
	h := uintptr(value)
	user := windows.NewLazySystemDLL("user32.dll")
	var pid uint32
	user.NewProc("GetWindowThreadProcessId").Call(h, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 || int(pid) != os.Getppid() {
		return 11
	}
	var class [100]uint16
	user.NewProc("GetClassNameW").Call(h, uintptr(unsafe.Pointer(&class[0])), uintptr(len(class)))
	if windows.UTF16ToString(class[:]) != classFor(int(pid)) {
		return 12
	}
	if os.Args[1] == "--synthetic-cancel" {
		fmt.Print("M0:6\n")
		return 0
	}
	v, e := hello(h)
	if e != nil || v < 0 || v > 6 {
		return 13
	}
	if _, e = fmt.Fprintf(os.Stdout, "M0:%d\n", v); e != nil {
		return 14
	}
	return 0
}

func classFor(pid int) string { return fmt.Sprintf("YamiVPSM0Probe_%d", pid) }

var windowClass = classFor(os.Getpid())

func statusRecorder() (func(string), func()) {
	none := func(string) {}
	noop := func() {}
	dir, err := os.UserCacheDir()
	if err != nil {
		return none, noop
	}
	dir = filepath.Join(dir, "YamiVPS", "M0")
	if os.MkdirAll(dir, 0700) != nil {
		return none, noop
	}
	f, err := os.OpenFile(filepath.Join(dir, "last-check.log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return none, noop
	}
	var mu sync.Mutex
	return func(s string) {
		mu.Lock()
		defer mu.Unlock()
		if strings.ContainsAny(s, "\r\n") {
			return
		}
		_, _ = io.WriteString(f, s+"\n")
		_ = f.Sync()
	}, func() { mu.Lock(); defer mu.Unlock(); _ = f.Close() }
}
