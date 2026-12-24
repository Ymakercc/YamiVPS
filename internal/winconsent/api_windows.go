package winconsent

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows x64 probe. WinRT ABI only. Never collect input from the WebView.
var base = windows.NewLazySystemDLL("combase.dll")

type object struct{ methods *[10]uintptr }

func result(hr uintptr) error {
	if int32(hr) < 0 {
		return fmt.Errorf("HRESULT 0x%08x", uint32(hr))
	}
	return nil
}
func (o *object) release() { syscall.SyscallN(o.methods[2], uintptr(unsafe.Pointer(o))) }
func hstring(s string) (uintptr, error) {
	b, e := windows.UTF16FromString(s)
	if e != nil {
		return 0, e
	}
	var h uintptr
	hr, _, _ := base.NewProc("WindowsCreateString").Call(uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)-1), uintptr(unsafe.Pointer(&h)))
	runtime.KeepAlive(b)
	return h, result(hr)
}
func Verify(hwnd uintptr) (int32, error) {
	if hwnd == 0 {
		return -1, errors.New("missing owner")
	}
	return requestConsent(hwnd, false, "YamiVPS · 请确认本机身份")
}

// VerifyNamed shows text supplied by the desktop process that owns hwnd.
func VerifyNamed(hwnd uintptr, prompt string) (int32, error) {
	if hwnd == 0 || prompt == "" {
		return -1, errors.New("missing owner")
	}
	return requestConsent(hwnd, false, prompt)
}
func VerifyEnrollment(hwnd uintptr) (int32, error) {
	if hwnd == 0 {
		return -1, errors.New("missing owner")
	}
	return requestConsent(hwnd, false, "YamiVPS · 生成 ED25519 密钥并登记到本机 SSH Agent")
}
func requestConsent(hwnd uintptr, availabilityOnly bool, prompt string) (int32, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := base.NewProc("RoInitialize").Call(1)
	if e := result(hr); e != nil {
		return -1, e
	}
	defer base.NewProc("RoUninitialize").Call()
	class, e := hstring("Windows.Security.Credentials.UI.UserConsentVerifier")
	if e != nil {
		return -1, e
	}
	defer base.NewProc("WindowsDeleteString").Call(class)
	message, e := hstring(prompt)
	if e != nil {
		return -1, e
	}
	defer base.NewProc("WindowsDeleteString").Call(message)
	iid, _ := windows.GUIDFromString("{39E050C3-4E74-441A-8DC0-B81104DF949C}")
	asyncIID, _ := windows.GUIDFromString("{FD596FFD-2318-558F-9DBE-D21DF43764A5}")
	infoIID, _ := windows.GUIDFromString("{00000036-0000-0000-C000-000000000046}")
	if availabilityOnly {
		iid, _ = windows.GUIDFromString("{AF4F3F91-564C-4DDC-B8B5-973447627C65}")
	}
	var factory, op, info *object
	hr, _, _ = base.NewProc("RoGetActivationFactory").Call(class, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&factory)))
	if e = result(hr); e != nil {
		return -1, e
	}
	defer factory.release()
	if availabilityOnly {
		hr, _, _ = syscall.SyscallN(factory.methods[6], uintptr(unsafe.Pointer(factory)), uintptr(unsafe.Pointer(&op)))
	} else {
		hr, _, _ = syscall.SyscallN(factory.methods[6], uintptr(unsafe.Pointer(factory)), hwnd, message, uintptr(unsafe.Pointer(&asyncIID)), uintptr(unsafe.Pointer(&op)))
	}
	if e = result(hr); e != nil {
		return -1, e
	}
	if op == nil {
		return -1, errors.New("no async operation")
	}
	defer op.release()
	hr, _, _ = syscall.SyscallN(op.methods[0], uintptr(unsafe.Pointer(op)), uintptr(unsafe.Pointer(&infoIID)), uintptr(unsafe.Pointer(&info)))
	if e = result(hr); e != nil {
		return -1, e
	}
	if info == nil {
		return -1, errors.New("no operation status")
	}
	defer info.release()
	for until := time.Now().Add(75 * time.Second); time.Now().Before(until); time.Sleep(80 * time.Millisecond) {
		var status uint32
		hr, _, _ = syscall.SyscallN(info.methods[7], uintptr(unsafe.Pointer(info)), uintptr(unsafe.Pointer(&status)))
		if e = result(hr); e != nil {
			return -1, e
		}
		if status == 0 {
			continue
		}
		if status == 2 {
			return 6, nil
		}
		if status != 1 {
			return -1, fmt.Errorf("async status %d", status)
		}
		value := int32(-1)
		hr, _, _ = syscall.SyscallN(op.methods[8], uintptr(unsafe.Pointer(op)), uintptr(unsafe.Pointer(&value)))
		if uint32(hr) == 0x800704c7 {
			return 6, nil
		}
		return value, result(hr)
	}
	syscall.SyscallN(info.methods[9], uintptr(unsafe.Pointer(info)))
	return -1, errors.New("timeout")
}

func Availability() (int32, error) { return requestConsent(0, true, "") }
