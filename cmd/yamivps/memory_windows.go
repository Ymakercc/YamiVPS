package main

import (
	_ "embed"
	"errors"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

//go:embed scripts/memory.sh
var memoryScript string

type SwapOwner struct {
	Name  string
	Count int
	KiB   int64
}

type MemoryReport struct {
	At                                    int64
	Total, Available, SwapTotal, SwapFree int64
	Seconds, InKiB, OutKiB                float64
	Some, Full                            []float64
	OOM, OOMDelta                         int64
	JournalLines                          int
	Kills                                 []int64
	Owners                                []SwapOwner
	Scanned, Skipped                      int
	Capped                                bool
}

var errMemory = errors.New("无法核实内存数据，请检查 Linux /proc 权限和采样工具后重试")
var ownerName = regexp.MustCompile(`^[a-zA-Z0-9_+.:@-]{1,32}$`)

func (b *Backend) MemoryHealth(id, token string) (MemoryReport, error) {
	t, err := b.claim(id, token)
	if err != nil {
		return MemoryReport{}, err
	}
	b.mu.Lock()
	boot := t.boot
	b.mu.Unlock()
	text, err := execute(t, strings.TrimSpace(memoryScript))
	var report MemoryReport
	if err == nil {
		report, err = parseMemory(text, boot)
	}
	if e := b.finish(t.tab, token, "内存健康诊断", err); e != nil {
		return MemoryReport{}, e
	}
	report.At = b.now().UnixMilli()
	return report, nil
}

// Optional counters are -1 when absent. An inaccessible source is never a zero sample.
func memoryNumber(s string) (int64, bool) {
	if s == "-" {
		return -1, true
	}
	v, e := strconv.ParseUint(s, 10, 53)
	return int64(v), e == nil
}

func parseMemory(raw, boot string) (MemoryReport, error) {
	var bad MemoryReport
	fail := errMemory
	if len(raw) > 128<<10 || len(boot) != 36 {
		return bad, fail
	}
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	if len(lines) < 7 || len(lines) > 2062 || lines[0] != "MH1 "+boot || lines[len(lines)-1] != "END "+boot {
		return bad, fail
	}
	lines = lines[1 : len(lines)-1]
	next := func(tag string, count int) []string {
		if len(lines) == 0 {
			return nil
		}
		fields := strings.Fields(lines[0])
		if len(fields) != count+1 || fields[0] != tag {
			return nil
		}
		lines = lines[1:]
		return fields[1:]
	}
	numbers := func(tag string, count int) []int64 {
		fields := next(tag, count)
		if fields == nil {
			return nil
		}
		values := make([]int64, count)
		for i, s := range fields {
			v, ok := memoryNumber(s)
			if !ok {
				return nil
			}
			values[i] = v
		}
		return values
	}
	var marks [2]float64
	var sample [2][3]int64
	for i := range marks {
		f := next("T", 4)
		if f == nil {
			return bad, fail
		}
		up, e := strconv.ParseFloat(f[0], 64)
		if e != nil || math.IsNaN(up) || up < 0 || up > 1e12 {
			return bad, fail
		}
		marks[i] = up
		for j, s := range f[1:] {
			v, ok := memoryNumber(s)
			if !ok {
				return bad, fail
			}
			sample[i][j] = v
		}
	}
	dt := marks[1] - marks[0]
	if dt < 1 || dt > 12 {
		return bad, fail
	}
	m := numbers("M", 5)
	if m == nil || m[0] <= 0 || m[1] > m[0] || m[2] < 0 || m[3] < 0 || m[3] > m[2] {
		return bad, fail
	}
	r := MemoryReport{Total: m[0], Available: m[1], SwapTotal: m[2], SwapFree: m[3], Seconds: dt, InKiB: -1, OutKiB: -1, OOM: sample[1][2], OOMDelta: -1}
	for i, old := range sample[0] {
		now := sample[1][i]
		if old < 0 || now < 0 {
			continue
		}
		if now < old {
			return bad, fail
		}
		if i == 2 {
			r.OOMDelta = now - old
			continue
		}
		if page := m[4]; page >= 1024 && page <= 1<<20 && page&(page-1) == 0 {
			rate := float64(now-old) * float64(page) / 1024 / dt
			if i == 0 {
				r.InKiB = rate
			} else {
				r.OutKiB = rate
			}
		}
	}
	for {
		f := next("P", 4)
		if f == nil {
			break
		}
		vals := make([]float64, 3)
		for i, s := range f[1:] {
			v, e := strconv.ParseFloat(s, 64)
			if e != nil || math.IsNaN(v) || v < 0 || v > 100 {
				return bad, fail
			}
			vals[i] = v
		}
		switch {
		case f[0] == "some" && r.Some == nil:
			r.Some = vals
		case f[0] == "full" && r.Full == nil:
			r.Full = vals
		default:
			return bad, fail
		}
	}
	owners := map[string]SwapOwner{}
	count := 0
	for {
		f := next("R", 2)
		if f == nil {
			break
		}
		size, ok := memoryNumber(f[1])
		if !ok || size <= 0 || !ownerName.MatchString(f[0]) {
			return bad, fail
		}
		o := owners[f[0]]
		if o.KiB > (1<<53-1)-size {
			return bad, fail
		}
		o.Name = f[0]
		o.Count++
		o.KiB += size
		owners[o.Name] = o
		count++
	}
	s := numbers("S", 3)
	if s == nil || s[0] < int64(count) || s[1] < 0 || s[0]+s[1] > 2048 || s[2] < 0 || s[2] > 1 {
		return bad, fail
	}
	r.Scanned = int(s[0])
	r.Skipped = int(s[1])
	r.Capped = s[2] == 1
	for _, o := range owners {
		r.Owners = append(r.Owners, o)
	}
	sort.Slice(r.Owners, func(i, j int) bool {
		a, b := r.Owners[i], r.Owners[j]
		if a.KiB == b.KiB {
			return a.Name < b.Name
		}
		return a.KiB > b.KiB
	})
	if len(r.Owners) > 10 {
		r.Owners = r.Owners[:10]
	}
	j := numbers("J", 1)
	if j == nil || j[0] < 0 || j[0] > 2000 {
		return bad, fail
	}
	r.JournalLines = int(j[0])
	for len(lines) > 0 {
		k := numbers("K", 1)
		if k == nil || k[0] < 1 || k[0] > 253402300799 || len(r.Kills) >= min(5, r.JournalLines) {
			return bad, fail
		}
		r.Kills = append(r.Kills, k[0]*1000)
	}
	return r, nil
}
