package main

import (
	"errors"
	"github.com/Ymakercc/YamiVPS/internal/winconsent"
	"golang.org/x/sys/windows"
	"unsafe"
)

func hello(h uintptr) (int32, error) { return winconsent.Verify(h) }
func mainWindow() (uintptr, error) {
	user := windows.NewLazySystemDLL("user32.dll")
	c, _ := windows.UTF16PtrFromString(windowClass)
	h, _, _ := user.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(c)), 0)
	var pid uint32
	user.NewProc("GetWindowThreadProcessId").Call(h, uintptr(unsafe.Pointer(&pid)))
	if h == 0 || pid != windows.GetCurrentProcessId() {
		return 0, errors.New("window owner mismatch")
	}
	return h, nil
}
