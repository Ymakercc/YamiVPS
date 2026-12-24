package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"runtime"
	"sync"
	"sync/atomic"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Native dialogs do not host HTML, expose text through Wails, or consult the
// Windows credential store. No password is present in a dialog template.
type credentialPrompt struct {
	ctx                          context.Context
	heading, body, label, action string
	secret, entry                bool
	publicTarget, shared         bool
	details                      bool
	value                        []byte
}

func (p *credentialPrompt) template() []byte {
	var b bytes.Buffer
	word := func(n int) { _ = binary.Write(&b, binary.LittleEndian, uint16(n)) }
	dword := func(n uint32) { _ = binary.Write(&b, binary.LittleEndian, n) }
	str := func(s string) {
		for _, r := range utf16.Encode([]rune(s)) {
			word(int(r))
		}
		word(0)
	}
	// DLGTEMPLATE with DS_SETFONT, DS_CENTER and a system close button.
	dword(0x80c808c0)
	dword(0)
	if p.entry {
		word(5)
	} else {
		word(4)
	}
	word(0)
	word(0)
	word(372)
	word(210)
	word(0)
	word(0)
	str("YamiVPS  ·  " + p.heading)
	word(10)
	str("Microsoft YaHei UI")
	control := func(class, id, x, y, w, h int, style uint32, text string) {
		for b.Len()%4 != 0 {
			b.WriteByte(0)
		}
		dword(0x50000000 | style)
		dword(0)
		for _, v := range []int{x, y, w, h, id, 0xffff, class} {
			word(v)
		}
		str(text)
		word(0)
	}
	if p.details {
		control(0x81, 100, 14, 12, 344, 99, 0x00210844, p.body)
	} else {
		control(0x82, 100, 14, 12, 344, 99, 0x2080, p.body)
	}
	control(0x82, 101, 14, 114, 344, 31, 0x80, p.label)
	if p.entry {
		style := uint32(0x00810080) // border, tab stop, single line, horizontal scrolling
		if p.secret {
			style |= 0x20
		} // ES_PASSWORD from creation, not toggled after input
		control(0x81, 102, 14, 146, 344, 18, style, "")
	}
	control(0x80, 2, 172, 177, 68, 22, 0x10001, "取消")
	control(0x80, 1, 246, 177, 112, 22, 0x10000, p.action)
	return b.Bytes()
}

var promptSequence atomic.Uint64
var activePrompts sync.Map
var promptCallback = windows.NewCallback(dialogMessage)

func dialogMessage(h, msg, w, l uintptr) uintptr {
	const initDialog = 0x110
	if msg == initDialog {
		v, ok := activePrompts.Load(l)
		if !ok {
			return 0
		}
		user.NewProc("SetWindowLongPtrW").Call(h, 16, l) // DWLP_USER on the supported x64 build
		p := v.(*credentialPrompt)
		if guard, ok := p.ctx.Value(focusKey{}).(*recoveryFocus); ok {
			guard.prompt.Store(h)
		}
		affinity := uintptr(0x11)
		if p.shareable() && remotePreviewActive() {
			affinity = 0
			p.shared = true
		}
		okFlag, _, _ := user.NewProc("SetWindowDisplayAffinity").Call(h, affinity)
		timer, _, _ := user.NewProc("SetTimer").Call(h, 1, 150, 0)
		if okFlag == 0 || timer == 0 || p.ctx.Err() != nil {
			user.NewProc("EndDialog").Call(h, 2)
			return 1
		}
		if p.entry {
			edit, _, _ := user.NewProc("GetDlgItem").Call(h, 102)
			user.NewProc("SendMessageW").Call(edit, 0xc5, 257, 0) // EM_SETLIMITTEXT, extra unit detects overflow
			user.NewProc("SetFocus").Call(edit)
			return 0
		}
		return 1
	}
	if msg != 0x111 && msg != 0x10 && msg != 0x113 {
		return 0
	}
	key, _, _ := user.NewProc("GetWindowLongPtrW").Call(h, 16)
	v, ok := activePrompts.Load(key)
	if !ok {
		return 0
	}
	p := v.(*credentialPrompt)
	if msg == 0x113 && p.ctx.Err() == nil && (!p.shared || remotePreviewActive()) {
		return 0
	}
	if msg == 0x111 && uint16(w) != 1 && uint16(w) != 2 {
		return 0
	}
	result := uintptr(2)
	if msg == 0x111 && uint16(w) == 1 && p.ctx.Err() == nil {
		result = 1
		if p.entry {
			var buf [258]uint16
			n, _, _ := user.NewProc("GetDlgItemTextW").Call(h, 102, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
			p.value = encodeEntry(buf[:n])
			clear(buf[:])
			if len(p.value) == 0 {
				result = 2
			}
		}
	}
	if p.entry {
		var empty uint16
		user.NewProc("SetDlgItemTextW").Call(h, 102, uintptr(unsafe.Pointer(&empty)))
		user.NewProc("SendDlgItemMessageW").Call(h, 102, 0xcd, 0, 0) // EM_EMPTYUNDOBUFFER
	}
	user.NewProc("EndDialog").Call(h, result)
	return 1
}
func encodeEntry(chars []uint16) []byte {
	if len(chars) == 0 || len(chars) > 256 {
		return nil
	}
	runes := utf16.Decode(chars)
	defer clear(runes)
	data := make([]byte, 0, 4*len(chars))
	for _, r := range runes {
		if r == utf8.RuneError || r == 0 || r == '\r' || r == '\n' {
			clear(data)
			return nil
		}
		data = utf8.AppendRune(data, r)
	}
	return data
}
func (p *credentialPrompt) shareable() bool { return p.publicTarget && !p.secret && !p.details }
func (p *credentialPrompt) show() bool {
	if remotePreviewActive() && !p.shareable() {
		return false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	owner := hwnd()
	if owner == 0 || !foreground() || p.ctx.Err() != nil {
		return false
	}
	key := uintptr(promptSequence.Add(1))
	activePrompts.Store(key, p)
	defer activePrompts.Delete(key)
	tpl := p.template()
	result, _, _ := user.NewProc("DialogBoxIndirectParamW").Call(0, uintptr(unsafe.Pointer(&tpl[0])), owner, promptCallback, key)
	runtime.KeepAlive(tpl)
	if result != 1 || p.ctx.Err() != nil || hwnd() != owner {
		clear(p.value)
		return false
	}
	return true
}

// recordedKey marks a first connection whose live key equals the one in an
// imported backup. The person still confirms it, but does not retype it.
type recordedKey struct{}

func confirmTarget(ctx context.Context, h ManagedProfile, fp string, first bool) bool {
	p := credentialPrompt{ctx: ctx, publicTarget: h.Method == "agent" && h.User != "root", heading: "确认管理连接", body: h.summary() + "\r\n\r\nED25519   " + fp,
		label: "已与本机记录匹配。继续后需要 Windows Hello 验证。", action: "继续验证", entry: first}
	if first {
		p.label = "请从服务商控制台等可信来源独立核对，并输入完整 SHA256 指纹。请勿在这里输入密码。"
	}
	if ctx.Value(recordedKey{}) != nil {
		p.label = "与导入的备份记录一致，本机首次连接。请核对后继续，需要 Windows Hello 验证。"
	}
	if h.User == "root" {
		p.heading = "高权限连接 · root"
		p.body = "警告   此账户可修改整台服务器。\r\n" + p.body
		p.action = "确认使用 root"
	}
	if !p.show() {
		return false
	}
	defer clear(p.value)
	return !first || string(p.value) == fp
}
func nativeSecret(ctx context.Context, h ManagedProfile) ([]byte, error) {
	p := credentialPrompt{ctx: ctx, heading: "单次 SSH 密码", body: h.summary() + "\r\n\r\n仅本次连接使用。应用不会保存或自动重发密码。", label: "输入服务器登录密码，最多 256 个 UTF-16 单元。请勿输入 Windows PIN。", entry: true, secret: true, action: "登录"}
	if h.User == "root" {
		p.body = "警告   正在使用 root 登录。\r\n" + p.body
	}
	if !p.show() {
		return nil, errInput
	}
	return p.value, nil
}
func nativeSudoSecret(ctx context.Context, h ManagedProfile) ([]byte, error) {
	p := credentialPrompt{ctx: ctx, heading: "sudo 密码", body: h.summary() + "\r\n\r\n服务器要求输入此账户的 sudo 密码。只在本次管理员模式的内存中使用，不会保存。退出管理员模式、断开或锁定后清除。", label: "输入该账户的 sudo 密码，最多 256 个 UTF-16 单元。请勿输入 Windows PIN。", entry: true, secret: true, action: "开启管理员模式"}
	if !p.show() {
		return nil, errInput
	}
	return p.value, nil
}
