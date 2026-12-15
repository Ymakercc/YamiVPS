package main

import (
	"context"
	"strings"
	"testing"
)

const memBoot = "878eb32c-6f27-49fa-8601-85a9cf96b223"
const memSnapshot = "MH1 " + memBoot + `
T 100.25 48 96 3
T 102.25 50 99 4
M 4194304 1572864 1048576 512 16384
P some 1.44 3.00 4.32
P full 0.33 0.80 1.03
R task 128
R other 400
R task 333
S 110 1 0
J 1000
K 1760000011
K 1760000002
END ` + memBoot

func TestMemorySnapshot(t *testing.T) {
	r, e := parseMemory(memSnapshot, memBoot)
	check(t, e)
	if r.InKiB != 16 || r.OutKiB != 24 || r.Seconds != 2 || r.Available != 1572864 || r.SwapFree != 512 || r.Some[2] != 4.32 || r.Full[0] != 0.33 || r.OOM != 4 || r.OOMDelta != 1 || r.Kills[0] != 1760000011000 || r.Skipped != 1 || r.Scanned != 110 {
		t.Fatalf("metrics: %+v", r)
	}
	if len(r.Owners) != 2 || r.Owners[0] != (SwapOwner{"task", 2, 461}) {
		t.Fatal(r.Owners)
	}
}

func TestMemoryMissing(t *testing.T) {
	data := "MH1 " + memBoot + "\nT 0 - - -\nT 2 - - -\nM 1024 - 0 0 -\nS 0 4 0\nJ 0\nEND " + memBoot
	r, e := parseMemory(data, memBoot)
	check(t, e)
	if r.InKiB != -1 || r.OutKiB != -1 || r.OOM != -1 || r.OOMDelta != -1 || r.Available != -1 || r.Some != nil || r.Full != nil || r.JournalLines != 0 || r.Owners != nil || r.SwapTotal != 0 {
		t.Fatalf("missing metrics reported: %+v", r)
	}
	noPage := strings.Replace(memSnapshot, "512 16384", "512 -", 1)
	r, e = parseMemory(noPage, memBoot)
	check(t, e)
	if r.InKiB != -1 || r.OutKiB != -1 {
		t.Fatal("guessed page size")
	}
}

func TestMemoryGuards(t *testing.T) {
	for _, m := range [][2]string{
		{"MH1 " + memBoot, "MH1 not-same-boot"}, {"END " + memBoot, "END wrong"},
		{"102.25", "NaN"}, {"102.25", "100.25"}, {"102.25", "120.25"}, {"50 99 4", "47 99 4"}, {"50 99 4", "50 99 1"},
		{"1572864", "9999999"}, {"1048576 512", "511 512"}, {"1.44", "NaN"}, {"1.44", "132"}, {"P full", "P some"},
		{"R task", "R <div>"}, {"R task", "R bad\nR task"}, {"R other 400", "R other -1"}, {"S 110", "S 2049"},
		{"J 1000", "J 0"}, {"K 1760000011", "K 9007199254740992"}, {"J 1000", "unexpected"}, {"END ", "[输出已截断]\nEND "},
	} {
		if _, e := parseMemory(strings.Replace(memSnapshot, m[0], m[1], 1), memBoot); e == nil {
			t.Fatal(m)
		}
	}
	if _, e := parseMemory(memSnapshot+"\n[部分查询未完成]", memBoot); e == nil {
		t.Fatal("partial query")
	}
	b, _ := testBackend(t)
	id, e := b.Save(fixture())
	check(t, e)
	ctx, end := context.WithCancel(b.ctx)
	b.tabs[id] = &tab{Summary: Summary{Status: "在线", Token: "current"}, ctx: ctx, stop: end}
	b.active = id
	if _, e = b.MemoryHealth(id, "expired"); e != stale {
		t.Fatal("stale request")
	}
	b.tabs[id].pending = true
	if _, e = b.MemoryHealth(id, "current"); e == nil {
		t.Fatal("overlapping query")
	}
	b.Lock()
	if _, e = b.MemoryHealth(id, "current"); e != stale {
		t.Fatal("locked request")
	}
}

func TestMemoryTopTen(t *testing.T) {
	var lines strings.Builder
	for _, ch := range "lkjihgfedcba" {
		lines.WriteString("R " + string(ch) + " 400\n")
	}
	data := strings.Replace(memSnapshot, "R task 128\nR other 400\nR task 333\nS 110 1 0", lines.String()+"S 2048 0 1", 1)
	r, e := parseMemory(data, memBoot)
	check(t, e)
	if !r.Capped || len(r.Owners) != 10 || r.Owners[0].Name != "a" || r.Owners[9].Name != "j" {
		t.Fatal("ranking")
	}
}
