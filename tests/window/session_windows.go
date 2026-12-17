package main

import (
	"fmt"
	"golang.org/x/sys/windows"
)

var wts = windows.NewLazySystemDLL("wtsapi32.dll")

func watchSession(hwnd uintptr) error {
	if hwnd == 0 {
		return fmt.Errorf("missing window")
	}
	ok, _, err := wts.NewProc("WTSRegisterSessionNotification").Call(hwnd, 0)
	if ok == 0 {
		return err
	}
	return nil
}

func unwatchSession(hwnd uintptr) {
	if hwnd != 0 {
		wts.NewProc("WTSUnRegisterSessionNotification").Call(hwnd)
	}
}

// Send only to this test process. Never lock or suspend the actual Windows desktop.
func (p *Probe) checkSession(hwnd uintptr) {
	send := windows.NewLazySystemDLL("user32.dll").NewProc("SendMessageTimeoutW")
	for _, event := range [][2]uintptr{{0x02b1, 7}, {0x02b1, 8}, {0x0218, 4}, {0x0218, 18}} {
		p.mu.Lock()
		before := p.generation
		p.step = 1
		p.mu.Unlock()
		ok, _, _ := send.Call(hwnd, event[0], event[1], 0, 2, 2000, 0)
		p.mu.Lock()
		changed := p.generation > before && p.step == 0
		p.mu.Unlock()
		if ok == 0 || !changed {
			panic(fmt.Sprintf("M0: session notification %x/%d failed", event[0], event[1]))
		}
	}
	fmt.Println("M0: registered WTS, lock/unlock and suspend/resume message tests passed")
}
