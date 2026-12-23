package main

import (
	"context"
	"golang.org/x/sys/windows"
	"runtime"
	"testing"
	"unsafe"
)

// End the dialog synchronously during WM_INITDIALOG, before it is displayed.
// No physical input, real credential, external window or global keyboard hook.
func TestManagedNativeTemplate(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var masked, visible, initialized bool
	var command uintptr
	callback := windows.NewCallback(func(h, msg, w, l uintptr) uintptr {
		if msg != 0x110 {
			return dialogMessage(h, msg, w, l)
		}
		dialogMessage(h, msg, w, l)
		edit, _, _ := user.NewProc("GetDlgItem").Call(h, 102)
		style, _, _ := user.NewProc("GetWindowLongPtrW").Call(edit, ^uintptr(15))
		shown, _, _ := user.NewProc("IsWindowVisible").Call(h)
		masked = style&0x20 != 0
		visible = shown != 0
		initialized = edit != 0
		sample, _ := windows.UTF16PtrFromString("本机合成🔒")
		user.NewProc("SetDlgItemTextW").Call(h, 102, uintptr(unsafe.Pointer(sample)))
		dialogMessage(h, 0x111, command, 0)
		return 1
	})
	for _, ok := range []bool{false, true} {
		p := &credentialPrompt{ctx: context.Background(), secret: true, entry: true, action: "测试"}
		key := uintptr(promptSequence.Add(1))
		activePrompts.Store(key, p)
		command = 2
		if ok {
			command = 1
		}
		buf := p.template()
		result, _, err := user.NewProc("DialogBoxIndirectParamW").Call(0, uintptr(unsafe.Pointer(&buf[0])), 0, callback, key)
		runtime.KeepAlive(buf)
		activePrompts.Delete(key)
		if !initialized || visible || !masked || result != command || ok != (string(p.value) == "本机合成🔒") || !ok && len(p.value) != 0 {
			t.Fatalf("edit=%v visible=%v masked=%v result=%d err=%v", initialized, visible, masked, result, err)
		}
		clear(p.value)
	}
}
