package monitoring

import (
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var ErrFormat = errors.New("不支持该采样格式，请检查权限与 Linux 工具")
var bootPattern = regexp.MustCompile("^[a-fA-F0-9-]{36}$")

type SwapUsage struct{ Total, Used uint64 }
type MemoryCounters struct {
	In, Out, OOM           uint64
	Pages, Kills, PSIValid bool
	PSI                    float64
}

type Sample struct {
	Swap   *SwapUsage `json:",omitempty"`
	DiskAt int64
	At     int64
	CPU    float64
	Memory float64
	Disk   float64
	Total  uint64
	Size   uint64
	Up     float64
	Down   float64
	Uptime uint64
	System string
}
type Counters struct {
	Extra             MemoryCounters
	Boot              string
	CPU, Idle, RX, TX uint64
	At                time.Time
}

const SampleLimit = 4096

func Parse(s string, prev Counters, now time.Time) (Sample, Counters, error) {
	f := strings.Fields(s)
	fail := ErrFormat
	if len(s) > SampleLimit || strings.IndexFunc(s, func(r rune) bool { return r < 32 || r > 126 }) >= 0 || len(f) < 13 || (f[0] == "YV1" && len(f) != 13) || !bootPattern.MatchString(f[1]) || (f[0] != "YV1" && f[0] != "YV2") {
		return Sample{}, prev, fail
	}
	var x [9]uint64
	for i := range x {
		v, e := strconv.ParseUint(f[i+2], 10, 64)
		if e != nil {
			return Sample{}, prev, fail
		}
		x[i] = v
	}
	if x[0] < x[1] || x[2] == 0 || x[2] < x[3] || x[4] == 0 || x[4] < x[5] {
		return Sample{}, prev, fail
	}
	c := Counters{Boot: f[1], CPU: x[0], Idle: x[1], RX: x[6], TX: x[7], At: now}
	a := Sample{DiskAt: now.UnixMilli(), At: now.UnixMilli(), CPU: -1, Up: -1, Down: -1, Total: x[2], Size: x[4], Memory: 100 * float64(x[2]-x[3]) / float64(x[2]), Disk: 100 * float64(x[5]) / float64(x[4]), Uptime: x[8], System: strings.Join(f[11:], " ")}
	if f[0] == "YV2" {
		if len(f) != 16 && len(f) != 20 {
			return Sample{}, prev, fail
		}
		a.System = strings.Join(f[14:], " ")
		if len(f) == 20 {
			a.System = strings.Join(f[18:], " ")
			In, ei := strconv.ParseUint(f[14], 10, 53)
			Out, eo := strconv.ParseUint(f[15], 10, 53)
			Kills, ek := strconv.ParseUint(f[16], 10, 53)
			PSI, ep := strconv.ParseFloat(f[17], 64)
			c.Extra = MemoryCounters{In: In, Out: Out, OOM: Kills, Pages: ei == nil && eo == nil, Kills: ek == nil, PSIValid: ep == nil && PSI >= 0 && PSI <= 100, PSI: PSI}
		}
		age, e := strconv.ParseUint(f[13], 10, 16)
		if e != nil || age > x[8] {
			return Sample{}, prev, fail
		}
		a.DiskAt -= int64(age) * 1000
		if age > 65 {
			a.Disk = -1
		}
		total, e1 := strconv.ParseUint(f[11], 10, 53)
		free, e2 := strconv.ParseUint(f[12], 10, 53)
		if e1 == nil && e2 == nil && free <= total {
			a.Swap = &SwapUsage{Total: total, Used: total - free}
		}
	}
	if c.Boot == prev.Boot && !prev.At.IsZero() && now.After(prev.At) && now.Sub(prev.At) <= 10*time.Second {
		if c.CPU > prev.CPU && c.Idle >= prev.Idle && c.Idle-prev.Idle <= c.CPU-prev.CPU {
			a.CPU = math.Max(0, 100-100*float64(c.Idle-prev.Idle)/float64(c.CPU-prev.CPU))
		}
		dt := now.Sub(prev.At).Seconds()
		if dt > 0 && c.RX >= prev.RX && c.TX >= prev.TX {
			a.Down = float64(c.RX-prev.RX) / dt
			a.Up = float64(c.TX-prev.TX) / dt
		}
	}
	return a, c, nil
}
