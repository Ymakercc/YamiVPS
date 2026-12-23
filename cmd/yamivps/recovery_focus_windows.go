package main

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var focusExpired = errors.New("无法确认连续前台状态，本次授权已失效。请返回本机窗口重新预览。")

type focusKey struct{}

// A guard belongs to one preview only. Once lost, foreground cannot be
// reacquired for that ticket. Never collect window titles or input.
type recoveryFocus struct {
	owner  uintptr
	prompt atomic.Uintptr
	hello  atomic.Bool
	lost   atomic.Bool
	flush  func() bool
	stop   context.CancelFunc
}

func (g *recoveryFocus) close() {
	if g != nil {
		g.lost.Store(true)
		if g.stop != nil {
			g.stop()
		}
	}
}
func (g *recoveryFocus) valid() bool {
	return g != nil && !g.lost.Load() && (g.flush == nil || g.flush()) && !g.lost.Load()
}
func (g *recoveryFocus) observe(h uintptr, broker func(uintptr) bool) {
	if h != 0 && (h == g.owner || h == g.prompt.Load() || g.hello.Load() && broker(h)) {
		return
	}
	g.lost.Store(true)
}

func ownedConsentWindow(owner, h uintptr) bool {
	if h == 0 || owner == 0 || owner == h {
		return false
	}
	root, _, _ := user.NewProc("GetAncestor").Call(h, 3) // GA_ROOTOWNER
	return root == owner
}

func (g *recoveryFocus) helloBroker(h uintptr) bool {
	if !ownedConsentWindow(g.owner, h) {
		return false
	}
	var pid uint32
	user.NewProc("GetWindowThreadProcessId").Call(h, uintptr(unsafe.Pointer(&pid)))
	if pid == 0 {
		return false
	}
	proc, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if e != nil {
		return false
	}
	defer windows.CloseHandle(proc)
	system, e := windows.GetSystemDirectory()
	if e != nil {
		return false
	}
	var path [1024]uint16
	size := uint32(len(path))
	if windows.QueryFullProcessImageName(proc, 0, &path[0], &size) != nil {
		return false
	}
	return strings.EqualFold(windows.UTF16ToString(path[:size]), filepath.Join(system, "CredentialUIBroker.exe"))
}

var focusHooks sync.Map
var foregroundChanged = windows.NewCallback(func(hook, event, h, object, child, thread, stamp uintptr) uintptr {
	if v, ok := focusHooks.Load(hook); ok {
		guard := v.(*recoveryFocus)
		guard.observe(h, guard.helloBroker)
	}
	return 0
})

// Out-of-context callbacks run on the installing thread. Pump that queue
// again at every dispatch boundary, independently of the WebView's focus.
func watchRecovery(parent context.Context) *recoveryFocus {
	return watchRecoveryWindow(parent, hwnd())
}

func watchRecoveryWindow(parent context.Context, owner uintptr) *recoveryFocus {
	ctx, cancel := context.WithTimeout(parent, 2*time.Minute)
	g := &recoveryFocus{owner: owner, stop: cancel}
	if g.owner == 0 {
		g.close()
		return g
	}
	syncPoint := make(chan chan struct{})
	g.flush = func() bool {
		timeout, stop := context.WithTimeout(ctx, time.Second)
		defer stop()
		ack := make(chan struct{})
		select {
		case syncPoint <- ack:
		case <-timeout.Done():
			g.close()
			return false
		}
		select {
		case <-ack:
			return true
		case <-timeout.Done():
			g.close()
			return false
		}
	}
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer g.close()
		const foregroundEvent = 3
		hook, _, _ := user.NewProc("SetWinEventHook").Call(foregroundEvent, foregroundEvent, 0, foregroundChanged, 0, 0, 0)
		if hook == 0 {
			return
		}
		focusHooks.Store(hook, g)
		defer focusHooks.Delete(hook)
		defer user.NewProc("UnhookWinEvent").Call(hook)
		peek := user.NewProc("PeekMessageW")
		tick := time.NewTicker(25 * time.Millisecond)
		defer tick.Stop()
		for !g.lost.Load() {
			var ack chan struct{}
			select {
			case <-ctx.Done():
				return
			case ack = <-syncPoint:
			case <-tick.C:
			}
			var msg [8]uintptr // MSG on Windows x64
			for i := 0; ; i++ {
				if i >= 64 {
					return
				}
				ok, _, _ := peek.Call(uintptr(unsafe.Pointer(&msg[0])), 0, 0, 0, 1)
				if ok == 0 {
					break
				}
			}
			if ack != nil {
				close(ack)
			}
		}
	}()
	return g
}
