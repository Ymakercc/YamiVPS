package main

import (
	"bytes"
	"fmt"
	"golang.org/x/sys/windows"
	"io"
	"os"
	"strings"
	"unsafe"
)

// Launch only a fixed UTF-8 probe, never accept an executable or a command from the renderer.
func terminal() ([]byte, error) {
	in, writer, e := os.Pipe()
	if e != nil {
		return nil, e
	}
	defer in.Close()
	defer writer.Close()
	reader, out, e := os.Pipe()
	if e != nil {
		return nil, e
	}
	defer reader.Close()
	defer out.Close()
	var pc windows.Handle
	if e = windows.CreatePseudoConsole(windows.Coord{X: 80, Y: 20}, windows.Handle(in.Fd()), windows.Handle(out.Fd()), 0, &pc); e != nil {
		return nil, e
	}
	in.Close()
	out.Close()
	done := make(chan []byte, 1)
	go func() { b, _ := io.ReadAll(io.LimitReader(reader, 65536)); done <- b }()
	defer func() {
		if pc != 0 {
			windows.ClosePseudoConsole(pc)
		}
	}()
	if e = windows.ResizePseudoConsole(pc, windows.Coord{X: 100, Y: 24}); e != nil {
		return nil, e
	}
	attrs, e := windows.NewProcThreadAttributeList(1)
	if e != nil {
		return nil, e
	}
	defer attrs.Delete()
	// HPCON is a value in this attribute, not the address of an HPCON variable.
	proc := windows.NewLazySystemDLL("kernel32.dll").NewProc("UpdateProcThreadAttribute")
	ok, _, e := proc.Call(uintptr(unsafe.Pointer(attrs.List())), 0, windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, uintptr(pc), unsafe.Sizeof(pc), 0, 0)
	if ok == 0 {
		return nil, e
	}
	var si windows.StartupInfoEx
	si.Cb = uint32(unsafe.Sizeof(si))
	si.ProcThreadAttributeList = attrs.List()
	var pi windows.ProcessInformation
	exe, e := os.Executable()
	if e != nil {
		return nil, e
	}
	path, _ := windows.UTF16PtrFromString(exe)
	cmd, _ := windows.UTF16PtrFromString("\"" + exe + "\" --terminal-child")
	job, e := windows.CreateJobObject(nil, nil)
	if e != nil {
		return nil, e
	}
	defer windows.CloseHandle(job)
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, e = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); e != nil {
		return nil, e
	}
	e = windows.CreateProcess(path, cmd, nil, nil, false, windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_SUSPENDED, nil, nil, &si.StartupInfo, &pi)
	if e != nil {
		return nil, e
	}
	defer windows.CloseHandle(pi.Process)
	defer windows.CloseHandle(pi.Thread)
	if e = windows.AssignProcessToJobObject(job, pi.Process); e != nil {
		windows.TerminateProcess(pi.Process, 1)
		return nil, e
	}
	if _, e = windows.ResumeThread(pi.Thread); e != nil {
		return nil, e
	}
	if _, e = writer.WriteString("输入验证\r"); e != nil {
		return nil, e
	}
	if state, _ := windows.WaitForSingleObject(pi.Process, 5000); state != windows.WAIT_OBJECT_0 {
		windows.TerminateProcess(pi.Process, 1)
		return nil, fmt.Errorf("console timeout")
	}
	var exit uint32
	if e = windows.GetExitCodeProcess(pi.Process, &exit); e != nil || exit != 0 {
		return nil, fmt.Errorf("terminal input validation failed: %d", exit)
	}
	windows.ClosePseudoConsole(pc)
	pc = 0
	data := <-done
	if !bytes.Contains(data, []byte("中文终端")) {
		return nil, fmt.Errorf("UTF-8 probe failed, bytes=%d", len(data))
	}
	return data, nil
}
func emit() {
	if windows.SetConsoleOutputCP(65001) != nil || windows.SetConsoleCP(65001) != nil {
		os.Exit(1)
	}
	in, err := os.OpenFile("CONIN$", os.O_RDONLY, 0)
	if err != nil {
		os.Exit(3)
	}
	defer in.Close()
	var buf [60]uint16
	var n uint32
	if windows.ReadConsole(windows.Handle(in.Fd()), &buf[0], uint32(len(buf)), &n, nil) != nil || strings.TrimSpace(windows.UTF16ToString(buf[:n])) != "输入验证" {
		os.Exit(4)
	}
	out, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0)
	if err != nil {
		os.Exit(2)
	}
	defer out.Close()
	fmt.Fprint(out, "\033[32mYamiVPS · 中文终端\033[0m\r\n")
}
