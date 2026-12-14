package main

import (
	"errors"
	rt "github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"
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

func tray(h, op uintptr) bool {
	if h == 0 {
		return false
	}
	icon, _, _ := user.NewProc("LoadIconW").Call(0, 32512)
	data := trayInfo{Window: h, ID: 1, Flags: 7, Message: 0x8039, Icon: icon}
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
	b.Lock()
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
