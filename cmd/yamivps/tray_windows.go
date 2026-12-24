package main

import (
	"context"
	"errors"
	rt "github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"
	"sync"
	"time"
	"unsafe"
)

// NOTIFYICONDATAW through the tooltip (v1 uses the first 64 wide chars).
type trayInfo struct {
	Size               uint32
	Window             uintptr
	ID, Flags, Message uint32
	Icon               uintptr
	Tip                [64]uint16
}

var notifyIcon = windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconW")

// Wails uses group 3 for the window. LoadIcon returns a shared process-lifetime handle.
func desktopIcon() uintptr {
	load := user.NewProc("LoadIconW")
	if currentChannel == "1" || currentChannel == "87" {
		var module windows.Handle
		if windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, nil, &module) == nil {
			icon, _, _ := load.Call(uintptr(module), 3)
			if icon != 0 {
				return icon
			}
		}
	}
	icon, _, _ := load.Call(0, 32512)
	return icon
}

var appIcon = sync.OnceValue(desktopIcon)

func tray(h, op uintptr) bool {
	if h == 0 {
		return false
	}
	data := trayInfo{Window: h, ID: 1, Flags: 7, Message: 0x8039, Icon: appIcon()}
	data.Size = uint32(unsafe.Sizeof(data))
	tip, _ := windows.UTF16FromString("YamiVPS · 点击打开工作区")
	copy(data.Tip[:], tip)
	ok, _, _ := notifyIcon.Call(op, uintptr(unsafe.Pointer(&data)))
	return ok != 0
}
func (b *Backend) SendToTray() error {
	h := hwnd()
	if !tray(h, 1) && !tray(h, 0) {
		return errors.New("系统托盘不可用，窗口保持打开")
	}
	b.LockScreen()
	rt.WindowHide(b.ui)
	return nil
}

func (b *Backend) checkTray(h uintptr) bool {
	visible := func() bool { v, _, _ := user.NewProc("IsWindowVisible").Call(h); return v != 0 }
	rt.WindowShow(b.ui)
	time.Sleep(200 * time.Millisecond)
	// STARTF_USESHOWWINDOW can consume the first ShowWindow call when a
	// harness starts us with SW_HIDE. Require a visible baseline before testing.
	if !visible() {
		rt.WindowShow(b.ui)
		time.Sleep(200 * time.Millisecond)
	}
	if !visible() || b.SendToTray() != nil {
		return false
	}
	time.Sleep(200 * time.Millisecond)
	if visible() {
		return false
	}
	user.NewProc("PostMessageW").Call(h, 0x8039, 1, 0x202)
	for i := 0; i < 30; i++ {
		time.Sleep(50 * time.Millisecond)
		if visible() {
			return true
		}
	}
	return false
}

// NOTIFYICONDATAW. Reuse this process's existing tray icon. No registration,
// user data, actions, arguments or deep links. NIF_REALTIME drops queued notices.
type balloon struct {
	Size               uint32
	Window             uintptr
	ID, Flags, Message uint32
	Icon               uintptr
	Tip                [128]uint16
	State, Mask        uint32
	Info               [256]uint16
	Timeout            uint32
	Title              [64]uint16
	InfoFlags          uint32
	Guid               windows.GUID
	Image              uintptr
}

func noticeData(h uintptr) balloon {
	data := balloon{Window: h, ID: 1, Flags: 0x10 | 0x40, InfoFlags: 1 | 0x80}
	data.Size = uint32(unsafe.Sizeof(data))
	title, _ := windows.UTF16FromString("YamiVPS")
	message, _ := windows.UTF16FromString("监控状态有更新，请在解锁后查看事件中心。")
	copy(data.Title[:], title)
	copy(data.Info[:], message)
	return data
}
func trayNotice(ctx context.Context) bool {
	h := hwnd()
	if h == 0 {
		return false
	}
	data := noticeData(h)
	if ctx.Err() != nil {
		return false
	}
	ok, _, _ := notifyIcon.Call(1, uintptr(unsafe.Pointer(&data)))
	return ok != 0
}
