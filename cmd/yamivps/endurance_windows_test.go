package main

import (
	"fmt"
	"golang.org/x/sys/windows"
	"io"
	"os"
	"slices"
	"testing"
	"time"
	"unsafe"
)

type paced struct {
	io.Writer
	g *labStream
}

func (w paced) Write(p []byte) (int, error) {
	time.Sleep(time.Duration(w.g.delay.Load()))
	return w.Writer.Write(p)
}
func awaitOnline(t *testing.T, b *Backend, id string) Summary {
	t.Helper()
	for start := time.Now(); ; {
		v, ok := b.State().Tabs[id]
		if !ok || v.Status == "已停止" || time.Since(start) > 15*time.Second {
			t.Fatal("monitor not online", v.Status, v.Message)
		}
		if v.Status == "在线" && len(v.Samples) > 0 {
			return v
		}
		time.Sleep(30 * time.Millisecond)
	}
}
func sessionMetrics() (int, uint64, uint64) {
	// Count the test process and its OpenSSH / WSL client descendants on Windows.
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0, 0, 0
	}
	defer windows.CloseHandle(snap)
	var p windows.ProcessEntry32
	p.Size = uint32(unsafe.Sizeof(p))
	children := map[uint32][]uint32{}
	for e := windows.Process32First(snap, &p); e == nil; e = windows.Process32Next(snap, &p) {
		children[p.ParentProcessID] = append(children[p.ParentProcessID], p.ProcessID)
	}
	todo := []uint32{uint32(os.Getpid())}
	var rss, count uint64
	k := windows.NewLazySystemDLL("kernel32.dll")
	for i := 0; i < len(todo); i++ {
		pid := todo[i]
		for _, n := range children[pid] {
			if !slices.Contains(todo, n) {
				todo = append(todo, n)
			}
		}
		h, e := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_VM_READ, false, pid)
		if e != nil {
			continue
		}
		var info struct {
			Size, Faults  uint32
			Peak, Working uintptr
			Rest          [7]uintptr
		}
		info.Size = uint32(unsafe.Sizeof(info))
		var handles uint32
		k.NewProc("K32GetProcessMemoryInfo").Call(uintptr(h), uintptr(unsafe.Pointer(&info)), uintptr(info.Size))
		k.NewProc("GetProcessHandleCount").Call(uintptr(h), uintptr(unsafe.Pointer(&handles)))
		windows.CloseHandle(h)
		count += uint64(handles)
		rss += uint64(info.Working)
	}
	return len(todo), rss, count
}
func testEndurance(t *testing.T, b *Backend, p Profile, host string) {
	var ids []string
	var gates []*labStream
	for i := 0; i < 5; i++ {
		gate := relayLab(t, p.Port)
		gates = append(gates, gate)
		profile := p
		profile.Port = gate.port
		// Each fault-injection gate has its own ephemeral port. Keep the
		// proxy pinned to exactly that local gate and check it was used.
		if os.Getenv("YAMI_SOCKS") == "1" {
			hits := fixtureSOCKS(t, &profile)
			defer func() {
				t.Logf("isolated SOCKS5 gate: %d connections", hits.Load())
				if hits.Load() < 2 {
					t.Error("proxy gate bypassed")
				}
			}()
		}
		profile.Name = fmt.Sprintf("local-%d", i)
		id, e := b.Save(profile)
		check(t, e)
		check(t, b.Trust(id, fingerprint(host)))
		ids = append(ids, id)
		if i == 0 && os.Getenv("YAMI_CYCLES") == "1" {
			gate.delay.Store(int64(75 * time.Millisecond))
			var times []int64
			for j := 0; j < 50; j++ {
				start := time.Now()
				check(t, b.Connect(id))
				awaitOnline(t, b, id)
				times = append(times, time.Since(start).Milliseconds())
				check(t, b.Disconnect(id))
			}
			slices.Sort(times)
			t.Logf("50 connections with 75ms each direction: p95=%dms max=%dms", times[47], times[49])
			if times[47] > 5000 {
				t.Error("connection threshold exceeded")
			}
			gate.delay.Store(0)
		}
		check(t, b.Connect(id))
		awaitOnline(t, b, id)
	}
	if os.Getenv("YAMI_RESETS") == "1" {
		for i := 0; i < 20; i++ {
			if i > 0 {
				for _, id := range ids {
					check(t, b.Disconnect(id))
					check(t, b.Connect(id))
				}
				for _, id := range ids {
					awaitOnline(t, b, id)
				}
			}
			before := b.State()
			start := time.Now()
			for _, g := range gates {
				local := g.current.Load()
				check(t, local.SetLinger(0))
				check(t, local.Close())
			}
			for _, id := range ids {
				for {
					v := b.State().Tabs[id]
					if v.Status == "已停止" || time.Since(start) > 12*time.Second {
						t.Fatal("reset", i, v.Status, v.Message)
					}
					if v.Status == "在线" && v.Token != before.Tabs[id].Token && v.Until == 0 {
						break
					}
					time.Sleep(25 * time.Millisecond)
				}
			}
			t.Logf("reset round %d: all five monitors restored in %dms including backoff", i+1, time.Since(start).Milliseconds())
		}
		return
	}
	if os.Getenv("YAMI_CYCLES") == "1" {
		for cycle := 0; cycle < 20; cycle++ {
			before := b.State()
			b.Lock()
			check(t, b.Unlock())
			for _, id := range ids {
				v := awaitOnline(t, b, id)
				if v.Token == before.Tabs[id].Token || v.Until != 0 {
					t.Fatal("stale authorization")
				}
			}
		}
		t.Log("100 read-only lock and reconnect cycles across five endpoints passed")
		return
	}
	idle, _ := testBackend(t)
	idle.now = time.Now
	defer idle.Lock()
	if os.Getenv("YAMI_SOCKS") == "1" {
		fixtureSOCKS(t, &p)
	}
	id, e := idle.Save(p)
	check(t, e)
	check(t, idle.Trust(id, fingerprint(host)))
	check(t, idle.Connect(id))
	awaitOnline(t, idle, id)
	t.Log("isolated 24-hour soak started", time.Now().Format(time.RFC3339))
	var first, last []uint64
	for minute := 0; minute <= 1440; minute++ {
		if minute > 0 {
			time.Sleep(time.Minute)
		}
		b.mu.Lock()
		b.touch(true)
		b.mu.Unlock()
		state := b.State()
		if state.Locked || len(state.Tabs) != 5 || len(state.Changes) != 0 {
			t.Fatal("unexpected session state")
		}
		for _, v := range state.Tabs {
			if v.Until != 0 || v.Status != "在线" || len(v.Samples) > 1200 {
				t.Fatal("lost read-only stream", minute)
			}
		}
		if minute >= 5 && !idle.State().Locked {
			t.Fatal("idle workspace remained active")
		}
		n, rss, h := sessionMetrics()
		t.Logf("minute=%d processes=%d rss=%d handles=%d idleLocked=%t", minute, n, rss, h, idle.State().Locked)
		if rss == 0 || h == 0 {
			t.Fatal("metrics unavailable")
		}
		if minute > 5 && minute <= 65 {
			first = append(first, rss)
		}
		if minute > 1380 {
			last = append(last, rss)
		}
	}
	slices.Sort(first)
	slices.Sort(last)
	if last[30]*100 > first[30]*120 {
		t.Fatal("memory growth over 20 percent")
	}
}
