package main

import (
	"github.com/Ymakercc/YamiVPS/internal/storage"

	"context"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
	"unsafe"

	"github.com/Ymakercc/YamiVPS/internal/winconsent"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	win "github.com/wailsapp/wails/v2/pkg/options/windows"
	rt "github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"
)

//go:embed all:web/dist
var resources embed.FS
var hardened string
var currentChannel string
var user = windows.NewLazySystemDLL("user32.dll")

func class(pid int) string { return fmt.Sprintf("YamiVPSDesktop_%d", pid) }
func owns(h uintptr, pid int) bool {
	if h == 0 || pid <= 0 {
		return false
	}
	var owner uint32
	user.NewProc("GetWindowThreadProcessId").Call(h, uintptr(unsafe.Pointer(&owner)))
	if int(owner) != pid {
		return false
	}
	var name [96]uint16
	user.NewProc("GetClassNameW").Call(h, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
	return windows.UTF16ToString(name[:]) == class(pid)
}
func hwnd() uintptr {
	c, _ := windows.UTF16PtrFromString(class(os.Getpid()))
	h, _, _ := user.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(c)), 0)
	if !owns(h, os.Getpid()) {
		return 0
	}
	return h
}
func foreground() bool {
	h, _, _ := user.NewProc("GetForegroundWindow").Call()
	return owns(h, os.Getpid())
}
func worker(s, prompt string, enroll bool) int {
	if prompt != "" && !validPrompt(prompt) {
		return 11
	}
	n, e := strconv.ParseUint(s, 10, 64)
	if e != nil || !owns(uintptr(n), os.Getppid()) {
		return 11
	}
	authorize := winconsent.Verify
	if prompt != "" {
		authorize = func(h uintptr) (int32, error) { return winconsent.VerifyNamed(h, prompt) }
	}
	if enroll {
		authorize = winconsent.VerifyEnrollment
	}
	v, e := authorize(uintptr(n))
	if e != nil || v != 0 {
		return 12
	}
	if _, e = fmt.Fprint(os.Stdout, "verified\n"); e != nil {
		return 13
	}
	return 0
}
func verify(ctx context.Context) bool           { return verifyFor(ctx, "--verify") }
func verifyEnrollment(ctx context.Context) bool { return verifyFor(ctx, "--verify-enrollment") }
func verifyFor(ctx context.Context, flag string) bool {
	h := hwnd()
	if h == 0 || !foreground() {
		return false
	}
	path, e := os.Executable()
	if e != nil {
		return false
	}
	restore := currentChannel == "87" && windowEnabled(h)
	args := []string{flag, strconv.FormatUint(uint64(h), 10)}
	if text := helloPrompt(ctx); text != "" && flag == "--verify" {
		args = append(args, text)
	}
	c := exec.CommandContext(ctx, path, args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	c.WaitDelay = time.Second
	b, e := c.Output()
	verified := e == nil && ctx.Err() == nil && string(b) == "verified\n" && hwnd() == h
	if restore && c.ProcessState != nil && !verified {
		recoverConsentOwner(h, hwnd)
	}
	return verified
}

func windowEnabled(h uintptr) bool {
	enabled, _, _ := user.NewProc("IsWindowEnabled").Call(h)
	return enabled != 0
}

// A disabled owner can return NULL for GW_ENABLEDPOPUP. Check ownership
// explicitly and treat a failed enumeration as an unsafe recovery.
var skipOwnedPopup = windows.NewCallback(func(window, owner uintptr) uintptr {
	parent, _, _ := user.NewProc("GetWindow").Call(window, 4) // GW_OWNER
	if parent == owner {
		// Windows maintains a hidden IME helper for text input even when no
		// modal is present. It is not an approval surface.
		visible, _, _ := user.NewProc("IsWindowVisible").Call(window)
		if visible == 0 {
			var cls [96]uint16
			user.NewProc("GetClassNameW").Call(window, uintptr(unsafe.Pointer(&cls[0])), uintptr(len(cls)))
			if windows.UTF16ToString(cls[:]) == "IME" {
				return 1
			}
		}
		return 0
	}
	return 1
})

// A timed-out verifier can leave its parent disabled. Only repair our original
// owner after the worker exits, with no enabled popup or active native prompt.
// This is synchronous while the verification slot is still held, never a grant.
func recoverConsentOwner(h uintptr, current func() uintptr) {
	if h == 0 || current() != h || windowEnabled(h) {
		return
	}
	for i := 0; i < 12; i++ {
		if current() != h || windowEnabled(h) {
			return
		}
		if i > 0 {
			complete, _, _ := user.NewProc("EnumWindows").Call(skipOwnedPopup, h)
			pending := false
			activePrompts.Range(func(_, _ any) bool { pending = true; return false })
			if pending {
				return
			}
			if complete != 0 && current() == h && !windowEnabled(h) {
				user.NewProc("EnableWindow").Call(h, 1)
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// A GUI started from a parent with redirected stdio must not pass those streams
// to SSH. Let the child acquire the pseudoconsole's standard handles.
func detachStreams() func() {
	old := map[uint32]windows.Handle{}
	for _, key := range []uint32{windows.STD_INPUT_HANDLE, windows.STD_OUTPUT_HANDLE, windows.STD_ERROR_HANDLE} {
		old[key], _ = windows.GetStdHandle(key)
		if windows.SetStdHandle(key, 0) != nil {
			panic("cannot detach inherited streams")
		}
	}
	return func() {
		for k, h := range old {
			_ = windows.SetStdHandle(k, h)
		}
	}
}

// Some managed machines grant additional accounts write access to TEMP.
// Only create a fresh WebView profile below a trusted local parent.
func makeWebProfile(temp, base string) (string, error) {
	for _, parent := range []string{temp, base} {
		h, err := storage.PinDirectory(parent)
		if err != nil {
			continue
		}
		profile, err := os.MkdirTemp(parent, "YamiVPS-web-")
		ok := err == nil && storage.TrustedHandle(h) && storage.PrivateDirectory(profile)
		windows.CloseHandle(h)
		if ok {
			return profile, nil
		}
		if err == nil {
			_ = os.Remove(profile)
		}
	}
	return "", storage.ErrPermissions
}

func previewNotice(message string) {
	text, _ := windows.UTF16PtrFromString(message)
	title, _ := windows.UTF16PtrFromString("YamiVPS · 启动检查")
	windows.MessageBox(0, text, title, windows.MB_OK|windows.MB_ICONWARNING)
}
func previewLockMessage(err error) string {
	if err == errDesktopBusy {
		return err.Error()
	}
	return "无法验证当前账户的启动锁。请检查本机目录权限和文件身份，工作区保持关闭。"
}

func main() {
	if hardened != "1" {
		fmt.Fprintln(os.Stderr, "Build with the desktop host policy")
		os.Exit(2)
	}
	if n := len(os.Args); n == 3 && (os.Args[1] == "--verify" || os.Args[1] == "--verify-enrollment") || n == 4 && os.Args[1] == "--verify" {
		prompt := ""
		if n == 4 {
			prompt = os.Args[3]
		}
		done := make(chan int, 1)
		go func() { done <- worker(os.Args[2], prompt, os.Args[1] == "--verify-enrollment") }()
		os.Exit(<-done)
	}
	detachStreams()
	trayCheck := len(os.Args) == 2 && os.Args[1] == "--check-tray"
	previewCheck := len(os.Args) == 2 && (os.Args[1] == "--smoke-m87" || os.Args[1] == "--smoke-m87-remote")
	if previewCheck && (currentChannel != "87" || (os.Args[1] == "--smoke-m87-remote") != (remoteBuild == "1")) {
		os.Exit(2)
	}
	smoke := trayCheck || previewCheck || len(os.Args) == 2 && os.Args[1] == "--smoke"
	assets, e := fs.Sub(resources, "web/dist")
	if e != nil {
		panic(e)
	}
	var base string
	if currentChannel == "1" || currentChannel == "87" {
		base, e = windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	} else {
		base, e = os.UserCacheDir()
	}
	if e != nil {
		panic(e)
	}
	root := filepath.Join(base, "YamiVPS", "Desktop-M6")
	if currentChannel == "87" && !smoke {
		if len(os.Args) != 1 {
			return
		}
		u, err := windows.GetCurrentProcessToken().GetTokenUser()
		if err != nil {
			previewNotice("无法确认当前 Windows 账户，工作区保持关闭。")
			return
		}
		release, err := claimProfile(base, "YamiVPS.M90", u.User.Sid)
		if err != nil {
			previewNotice(previewLockMessage(err))
			return
		}
		defer release()
		// An installed preview may have an unfinished upgrade.
		if !maintenanceSettled(base) {
			previewNotice("预览版有未完成的升级，工作区保持关闭。请从 Windows 已安装的应用打开维护程序，核验并恢复。")
			return
		}
		if hasUpgradeStage(base) {
			previewNotice("检测到升级暂存文件，当前版本仍可使用。请退出后从 Windows 已安装的应用打开维护程序核验并清理。")
		}
		if remoteBuild == "1" && !consentRemotePreview() {
			return
		}
		root, e = prepareWorkspace(base, filepath.Join(base, "YamiVPS", "Preview-M90", "Workspace"))
		if e != nil {
			previewNotice("无法确认预览版数据目录的身份或权限。请检查当前账户与目录权限，原件已保留。")
			return
		}
	}
	if currentChannel == "1" && !smoke {
		if len(os.Args) != 1 {
			return
		}
		release, err := claimDesktop(base)
		if err != nil {
			msg := "无法验证当前账户的启动锁。请检查本机目录权限和文件身份，工作区保持关闭。"
			if err == errDesktopBusy {
				msg = err.Error()
			}
			text, _ := windows.UTF16PtrFromString(msg)
			title, _ := windows.UTF16PtrFromString("YamiVPS · 启动检查")
			windows.MessageBox(0, text, title, windows.MB_OK|windows.MB_ICONWARNING)
			return
		}
		defer release()
		if !maintenanceSettled(base) {
			text, _ := windows.UTF16PtrFromString("无法确认升级状态，工作区保持关闭。请使用升级前的可信安装包核验恢复材料。")
			title, _ := windows.UTF16PtrFromString("YamiVPS · 维护")
			windows.MessageBox(0, text, title, windows.MB_OK|windows.MB_ICONWARNING)
			return
		}
		if hasUpgradeStage(base) {
			text, _ := windows.UTF16PtrFromString("检测到升级暂存文件，当前版本仍可使用。请关闭应用后，从 Windows 已安装的应用打开 YamiVPS 维护程序核验并清理。")
			title, _ := windows.UTF16PtrFromString("YamiVPS · 暂存检查")
			windows.MessageBox(0, text, title, windows.MB_OK|windows.MB_ICONWARNING)
		}
		root, e = prepareStableWorkspace(base)
		if e != nil {
			text, _ := windows.UTF16PtrFromString("无法确认本机数据目录的身份或权限。请检查当前账户与目录权限，原件已保留。")
			title, _ := windows.UTF16PtrFromString("YamiVPS · 目录检查")
			windows.MessageBox(0, text, title, windows.MB_OK|windows.MB_ICONWARNING)
			return
		}
	}
	profile, e := makeWebProfile(os.TempDir(), base)
	if e != nil {
		text, _ := windows.UTF16PtrFromString("无法安全创建界面临时目录，请检查当前用户的临时目录和本地应用数据目录权限。")
		title, _ := windows.UTF16PtrFromString("YamiVPS · 目录检查")
		windows.MessageBox(0, text, title, windows.MB_OK|windows.MB_ICONWARNING)
		return
	}
	defer func() {
		for n := 0; n < 15; n++ {
			if os.RemoveAll(profile) == nil {
				return
			}
			time.Sleep(120 * time.Millisecond)
		}
	}()
	if smoke {
		root = filepath.Join(profile, "smoke")
	}
	b := &Backend{dir: root, now: time.Now, verify: verify}
	if smoke {
		b.verify = func(context.Context) bool { return false }
	}
	b.portable = b.nativePortable()
	bindings := []interface{}{b}
	if currentChannel == "87" {
		bindings = append(bindings, &OpsDesk{b: b, front: terminalForeground, confirm: confirmOperation, password: nativeSudoSecret, run: runOperation}, &ShellDesk{b: b, front: terminalForeground, confirm: confirmShell}, &FileDesk{b: b, watch: watchRecovery, front: terminalForeground, confirm: confirmFileAction, run: runFileScript}, &Management{b: b, collect: b.monitor, front: terminalForeground, approveAdmin: confirmAdmin, sudoPassword: nativeSudoSecret, confirm: confirmTarget, loginHooks: loginHooks{password: nativeSecret, signer: managementKey}})
	}
	var ready, checking bool
	var handle uintptr
	wts := windows.NewLazySystemDLL("wtsapi32.dll")
	e = wails.Run(&options.App{Title: "YamiVPS", Width: 1400, Height: 900, MinWidth: 920, MinHeight: 600, Frameless: true, StartHidden: smoke, BackgroundColour: options.NewRGB(19, 21, 26),
		Windows:     &win.Options{WindowClassName: class(os.Getpid()), OnSuspend: b.Lock, OnResume: b.LockScreen, ContentProtection: true, WebviewUserDataPath: profile},
		AssetServer: &assetserver.Options{Assets: assets}, DragAndDrop: &options.DragAndDrop{DisableWebViewDrop: true},
		Bind: bindings,
		OnStartup: func(ctx context.Context) {
			b.mu.Lock()
			b.ui = ctx
			b.onLock = func() { rt.EventsEmit(ctx, "locked") }
			b.mu.Unlock()
			go func() {
				timer := time.NewTicker(250 * time.Millisecond)
				defer timer.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case <-timer.C:
						b.mu.Lock()
						if b.running() {
							if s := b.managed; s != nil {
								s.shell.watchForeground(terminalForeground)
							}
							b.trimHistory(b.now().UnixMilli())
							b.refreshBills(b.now(), false)
						}
						b.mu.Unlock()
					}
				}
			}()
			if smoke {
				rt.EventsOn(ctx, "locked-ready", func(args ...interface{}) {
					b.mu.Lock()
					if checking || handle == 0 {
						b.mu.Unlock()
						return
					}
					checking = true
					h := handle
					b.mu.Unlock()
					ok := !trayCheck || b.checkTray(h)
					if previewCheck {
						ok = checkPreviewDisplay(h)
					}
					b.mu.Lock()
					ready = b.data == nil && handle == h && ok
					b.mu.Unlock()
					go rt.Quit(ctx)
				})
				go func() {
					select {
					case <-time.After(12 * time.Second):
						rt.Quit(ctx)
					case <-ctx.Done():
					}
				}()
			}
		},
		OnDomReady: func(ctx context.Context) {
			b.mu.Lock()
			defer b.mu.Unlock()
			if handle != 0 {
				return
			}
			h := hwnd()
			ok, _, _ := wts.NewProc("WTSRegisterSessionNotification").Call(h, 0)
			if h == 0 || ok == 0 {
				panic("session tracking unavailable")
			}
			handle = h
			if !smoke && currentChannel == "87" && remoteBuild == "1" {
				beginRemotePreview(ctx, b, h)
			}
			if currentChannel == "1" || currentChannel == "87" {
				// Wails sets ICON_SMALL. Supply ICON_BIG for the taskbar and Alt+Tab.
				user.NewProc("PostMessageW").Call(h, 0x0080, 1, appIcon())
			}
			if smoke && !trayCheck {
				rt.WindowExecJS(ctx, "window.dispatchEvent(new Event('desktop-ready'))")
				return
			}
			tray(h, 0)
			go func() {
				tick := time.NewTicker(8 * time.Second)
				defer tick.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case <-tick.C:
						b.mu.Lock()
						if handle != 0 && !tray(h, 1) {
							tray(h, 0)
						}
						b.mu.Unlock()
					}
				}
			}()
			rt.WindowExecJS(ctx, "window.dispatchEvent(new Event('desktop-ready'))")
		},
		OnBeforeClose: func(ctx context.Context) bool {
			b.mu.Lock()
			defer b.mu.Unlock()
			b.onLock = nil
			b.lock()
			if handle != 0 {
				tray(handle, 2)
				wts.NewProc("WTSUnRegisterSessionNotification").Call(handle)
				handle = 0
			}
			return false
		},
	})
	if e != nil {
		panic(e)
	}
	if smoke && !ready {
		panic("desktop smoke failed")
	}
}
