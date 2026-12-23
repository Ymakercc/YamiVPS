package main

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"time"
	"unsafe"

	rt "github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"
)

// Set only by the dedicated preview build. No renderer, command line or
// persisted preference can enable sharing in the normal binary.
var remoteBuild string
var remoteEnd atomic.Int64
var remoteRestricted = errors.New("临时远程查看仅支持普通密钥主机浏览。请在本机使用标准版完成此操作。")

func remoteDeadline() int64     { return remoteEnd.Load() }
func remotePreviewActive() bool { return remoteDeadline() != 0 }

func consentRemotePreview() bool {
	title, _ := windows.UTF16PtrFromString("YamiVPS · 临时远程查看")
	body, _ := windows.UTF16PtrFromString("允许本次窗口被远程桌面和录屏软件捕获 30 分钟？\r\n\r\n主机信息、文件内容、日志和普通主机指纹核对窗口均可能被看到。请仅在可信环境中使用。到期将锁定工作区并恢复保护。\r\n\r\nWindows Hello 仍由系统处理。选择“否”退出。")
	result, err := windows.MessageBox(0, body, title, 0x4|0x30|0x100|0x10000)
	return err == nil && result == 6
}
func previewLive(start, now time.Time) bool {
	const span = 30 * time.Minute
	return now.Sub(start) >= 0 && now.Sub(start) < span && now.UnixMilli() >= start.UnixMilli() && now.UnixMilli() < start.Add(span).UnixMilli()
}

// Only the hidden, locked smoke workspace reaches this check. Verify the
// actual OS flags on the packaged window, never a running user workspace.
func checkPreviewDisplay(h uintptr) bool {
	matches := func(want uint32) bool {
		var mode uint32
		ok, _, _ := user.NewProc("GetWindowDisplayAffinity").Call(h, uintptr(unsafe.Pointer(&mode)))
		return ok != 0 && mode == want
	}
	if !owns(h, os.Getpid()) || !matches(0x11) {
		return false
	}
	if remoteBuild != "1" {
		return true
	}
	set := user.NewProc("SetWindowDisplayAffinity")
	on, _, _ := set.Call(h, 0)
	visible := on != 0 && matches(0)
	off, _, _ := set.Call(h, 0x11)
	return visible && off != 0 && matches(0x11)
}

func beginRemotePreview(ctx context.Context, b *Backend, h uintptr) {
	set := user.NewProc("SetWindowDisplayAffinity")
	start := time.Now()
	remoteEnd.Store(start.Add(30 * time.Minute).UnixMilli())
	if ok, _, _ := set.Call(h, 0); ok == 0 {
		go rt.Quit(ctx)
		return
	}
	rt.WindowSetTitle(ctx, "YamiVPS · 临时远程查看")
	go func() {
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if previewLive(start, time.Now()) {
					continue
				}
				if !owns(h, os.Getpid()) {
					return
				}
				ok, _, _ := set.Call(h, 0x11)
				b.Lock()
				if ok == 0 {
					rt.Quit(ctx)
					return
				}
				remoteEnd.Store(0)
				rt.WindowSetTitle(ctx, "YamiVPS")
				return
			}
		}
	}()
}
