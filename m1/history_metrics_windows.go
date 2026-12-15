package main

import (
	"math"
	"slices"
	"time"
)

const (
	minuteMS int64 = 60000
	hourMS         = 60 * minuteMS
	dayMS          = 24 * hourMS
	hOnline        = "在线"
	hDown          = "连接丢失"
	hLocked        = "工作区锁定"
	hManual        = "主动断开"
	hStale         = "采样过期"
	hStopped       = "已停止监控"
	hMissing       = "未观测"
)

var historySteps = []int64{minuteMS, 15 * minuteMS, hourMS}

type historyMetric struct {
	Sum, High, Low float64
	Weight, PeakAt int64
}
type HistorySpan struct {
	From, To  int64
	State     string
	Recovered bool
}
type historyBucket struct {
	Metrics  [5]historyMetric
	Spans    []HistorySpan
	Capacity uint64
	Used     float64
	DiskTime int64
	Resized  bool
}

func (m *historyMetric) add(v float64, ms, at int64) {
	if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) || ms <= 0 {
		return
	}
	m.combine(historyMetric{v * float64(ms), v, v, ms, at})
}
func (m *historyMetric) combine(o historyMetric) {
	if o.Weight == 0 {
		return
	}
	if m.Weight == 0 || o.High > m.High {
		m.High, m.PeakAt = o.High, o.PeakAt
	}
	if m.Weight == 0 || o.Low < m.Low {
		m.Low = o.Low
	}
	m.Weight += o.Weight
	m.Sum += o.Sum
}
func appendSpan(spans []HistorySpan, s HistorySpan) []HistorySpan {
	if s.To <= s.From {
		return spans
	}
	if n := len(spans); n > 0 {
		p := &spans[n-1]
		if p.To == s.From && p.State == s.State {
			p.To = s.To
			return spans
		}
	}
	return append(spans, s)
}
func interval(s HistorySpan, a Sample) historyBucket {
	h := historyBucket{Spans: []HistorySpan{s}}
	if s.State == hOnline {
		for k, v := range []float64{a.CPU, a.Memory, a.Disk, a.Up, a.Down} {
			h.Metrics[k].add(v, s.To-s.From, a.At)
		}
		if a.Disk >= 0 && a.Size > 0 {
			h.Capacity = a.Size
			h.Used = float64(a.Size) * a.Disk / 100
			h.DiskTime = a.DiskAt
		}
	}
	return h
}
func (x *historyBucket) merge(y historyBucket) bool {
	if len(y.Spans) == 0 {
		return false
	}
	if n := len(x.Spans); n != 0 && x.Spans[n-1].To > y.Spans[0].From {
		return false
	}
	for _, s := range y.Spans {
		x.Spans = appendSpan(x.Spans, s)
	}
	for i, m := range y.Metrics {
		x.Metrics[i].combine(m)
	}
	if y.Capacity != 0 {
		x.Resized = x.Resized || y.Resized || x.Capacity != 0 && y.Capacity != x.Capacity
		x.Capacity, x.Used, x.DiskTime = y.Capacity, y.Used, y.DiskTime
	}
	return true
}

type HistoryPoint struct {
	From, To   int64
	Mean, Peak [5]float64
}
type HistoryMark struct {
	At    int64
	Rule  string
	Level int
}
type DiskEstimate struct {
	Days                       int
	From, To                   int64
	Daily, Remaining, DaysLeft float64
}
type PerformanceView struct {
	Revision, Problem            string
	Days                         int
	From, To, Step, Online, Lost int64
	Coverage, Availability       float64
	Peaks                        [5]float64
	PeakTimes                    [5]int64
	Points                       []HistoryPoint
	Gaps                         []HistorySpan
	Marks                        []HistoryMark
	Forecast                     *DiskEstimate
}

func (p *PerformanceView) calculate(buckets []historyBucket, missing string) {
	cursor := p.From
	p.Availability = -1
	for k := range p.Peaks {
		p.Peaks[k] = -1
	}
	type entry struct {
		span   HistorySpan
		bucket int
	}
	var entries []entry
	for i, b := range buckets {
		for _, s := range b.Spans {
			entries = append(entries, entry{s, i})
		}
	}
	slices.SortStableFunc(entries, func(a, b entry) int { return int(a.span.From - b.span.From) })
	for _, e := range entries {
		b, s := buckets[e.bucket], e.span
		s.From = max(cursor, s.From)
		s.To = min(p.To, s.To)
		if s.To <= s.From {
			continue
		}
		if s.From > cursor {
			p.Gaps = appendSpan(p.Gaps, HistorySpan{cursor, s.From, missing, false})
		}
		if s.State == hOnline {
			if n := len(p.Gaps); n > 0 && p.Gaps[n-1].State == hDown && p.Gaps[n-1].To == s.From {
				p.Gaps[n-1].Recovered = true
			}
			p.Online += s.To - s.From
			pt := HistoryPoint{From: s.From, To: s.To}
			for k, m := range b.Metrics {
				pt.Mean[k], pt.Peak[k] = -1, -1
				if m.Weight > 0 {
					pt.Mean[k] = m.Sum / float64(m.Weight)
					if m.PeakAt >= p.From && m.PeakAt < p.To && m.PeakAt >= s.From && m.PeakAt < s.To {
						pt.Peak[k] = m.High
						if m.High > p.Peaks[k] {
							p.Peaks[k] = m.High
							p.PeakTimes[k] = m.PeakAt
						}
					}
				}
			}
			p.Points = append(p.Points, pt)
		} else {
			if s.State == hDown {
				p.Lost += s.To - s.From
			}
			p.Gaps = appendSpan(p.Gaps, s)
		}
		cursor = s.To
	}
	if cursor < p.To {
		p.Gaps = appendSpan(p.Gaps, HistorySpan{cursor, p.To, missing, false})
	}
	known := p.Online + p.Lost
	p.Coverage = 100 * float64(known) / float64(p.To-p.From)
	if known > 0 {
		p.Availability = 100 * float64(p.Online) / float64(known)
	}
}

// UTC day boundaries are independent of the operating system's display zone.
func estimateDisk(input []historyBucket, now int64) *DiskEstimate {
	type end struct {
		at, ms int64
		used   float64
	}
	var last end
	var size uint64
	days := map[int64]end{}
	today := now / dayMS
	for _, b := range input {
		if b.Capacity == 0 || b.DiskTime <= 0 || b.DiskTime > now {
			continue
		}
		if b.Resized || size != 0 && size != b.Capacity {
			clear(days)
			last = end{}
		}
		size = b.Capacity
		last = end{b.DiskTime, 0, b.Used}
		if b.Resized || len(b.Spans) == 0 {
			continue
		}
		day := b.Spans[0].From / dayMS
		if day >= today || day < today-7 || b.DiskTime/dayMS != day {
			continue
		}
		days[day] = end{b.DiskTime, days[day].ms + b.Metrics[2].Weight, b.Used}
	}
	if now-last.at > hourMS || size == 0 {
		return nil
	}
	var valid []end
	var rates []float64
	for d := today - 7; d < today; d++ {
		v := days[d]
		if v.ms < dayMS*8/10 {
			continue
		}
		if n := len(valid); n > 0 {
			old := valid[n-1]
			if v.at <= old.at {
				return nil
			}
			rates = append(rates, (v.used-old.used)*float64(dayMS)/float64(v.at-old.at))
		}
		valid = append(valid, v)
	}
	if len(valid) < 3 {
		return nil
	}
	slices.Sort(rates)
	rate := (rates[len(rates)/2] + rates[(len(rates)-1)/2]) / 2
	if rate <= 0 || last.used >= float64(size) {
		return nil
	}
	free := float64(size) - last.used
	return &DiskEstimate{len(valid), valid[0].at, valid[len(valid)-1].at, rate, free, free / rate}
}
func historyWindow(hours int, now time.Time, focus int64) (PerformanceView, bool) {
	var step int64
	switch hours {
	case 1:
		step = minuteMS
	case 24:
		step = minuteMS
	case 168:
		step = 15 * minuteMS
	case 720:
		step = hourMS
	default:
		return PerformanceView{}, false
	}
	end := now.UnixMilli()
	if focus != 0 {
		if focus > end || focus < end-30*dayMS {
			return PerformanceView{}, false
		}
		if focus < end-7*dayMS {
			step = hourMS
		} else if focus < end-dayMS {
			step = max(step, 15*minuteMS)
		}
		end = min(end, focus+int64(hours)*hourMS/2)
	}
	return PerformanceView{Step: step, From: end - int64(hours)*hourMS, To: end}, true
}
