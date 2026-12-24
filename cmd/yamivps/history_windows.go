package main

import (
	"context"
	"errors"
	"maps"
	"os"
	"slices"
	"time"

	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"
	"github.com/Ymakercc/YamiVPS/internal/storage"
)

type historyTrack struct {
	at      int64
	state   string
	prev    Sample
	recent  []historyBucket
	partial historyBucket
	marks   []HistoryMark
	visible []HistoryMark
}
type historyJob struct {
	read  *historyRead
	batch historyBatch
	now   int64
}
type historySession struct {
	token, problem string
	nextTrim       int64
	tracks         map[string]*historyTrack
	jobs           chan historyJob
	ctx            context.Context
	stop           context.CancelFunc
}

func (b *Backend) stopHistory() {
	if b.hist.stop != nil {
		b.hist.stop()
	}
	b.hist = historySession{}
}
func (b *Backend) startHistory() {
	tracks := b.hist.tracks
	b.stopHistory()
	if tracks == nil {
		tracks = map[string]*historyTrack{}
	}
	ctx, cancel := context.WithCancel(b.ctx)
	b.hist = historySession{token: randomID(), tracks: tracks, ctx: ctx, stop: cancel}
	p := b.data.Performance
	if !p.valid() {
		b.hist.problem = historyBroken
		cancel()
		return
	}
	if p.File == "" {
		return
	}
	p.Streams = maps.Clone(p.Streams)
	jobs := make(chan historyJob, 256)
	b.hist.jobs = jobs
	go b.historyWorker(ctx, b.dir, p, jobs, b.now().UnixMilli())
}
func (b *Backend) historyWorker(ctx context.Context, dir string, p historyPolicy, jobs chan historyJob, now int64) {
	// The database owner never holds the workspace lock during history I/O.
	b.histIO.Lock()
	defer b.histIO.Unlock()
	if ctx.Err() != nil {
		return
	}
	status := func(msg string) {
		if msg == historyBroken && ctx.Err() == nil {
			// Sticky quarantine. Never write into or replace a damaged database.
			marker := historyPath(dir, p.File) + ".blocked"
			if fileops.LocalSafe(marker) && storage.PrivateDirectory(dataFolder(dir, "History")) {
				if f, e := os.OpenFile(marker, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600); e == nil {
					f.Close()
				}
			}
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if ctx.Err() == nil && b.hist.jobs == jobs {
			b.hist.problem = msg
			if msg == historyBroken {
				b.hist.stop()
			}
		}
	}
	db, e := openHistory(ctx, dir, p.File, false)
	if e != nil {
		status(historyBroken)
		return
	}
	defer db.db.Close()
	prune := func(at int64) bool {
		trimmed, err := db.prune(ctx, p, at)
		if err != nil {
			status(historyBroken)
			return false
		}
		if trimmed {
			status(historyTrimmed)
		}
		return true
	}
	if !prune(now) || p.Days == 0 {
		return
	}
	last := now / minuteMS
	timer := time.NewTicker(time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			at := b.now().UnixMilli()
			if at/minuteMS > last {
				if !prune(at) {
					return
				}
				last = at / minuteMS
			}
		case job := <-jobs:
			if ctx.Err() != nil {
				return
			}
			if job.now/minuteMS > last {
				if !prune(job.now) {
					return
				}
				last = job.now / minuteMS
			}
			if job.read != nil {
				result, err := db.load(ctx, *job.read)
				if err != nil {
					status(historyBroken)
					return
				}
				job.read.reply <- result
			} else if db.write(ctx, job.batch) != nil {
				status(historyBroken)
				return
			}
		}
	}
}
func (b *Backend) trimHistory(now int64) {
	if now < b.hist.nextTrim {
		return
	}
	b.hist.nextTrim = now + minuteMS
	for _, t := range b.hist.tracks {
		if t.at <= now-hourMS {
			t.recent = nil
			t.visible = nil
			t.prev = Sample{}
		}
	}
}
func (b *Backend) track(id string) *historyTrack {
	if b.hist.tracks == nil {
		b.hist.tracks = map[string]*historyTrack{}
	}
	t := b.hist.tracks[id]
	if t == nil {
		t = &historyTrack{}
		b.hist.tracks[id] = t
	}
	return t
}
func (b *Backend) dispatchHistory(id string, t *historyTrack) {
	if len(t.partial.Spans) == 0 && len(t.marks) == 0 {
		return
	}
	if b.data.Performance.Days > 0 && b.hist.ctx != nil && b.hist.ctx.Err() == nil {
		if s := b.data.Performance.Streams[id]; s != "" {
			select {
			case b.hist.jobs <- historyJob{batch: historyBatch{s, t.partial, t.marks}, now: b.now().UnixMilli()}:
			default:
				b.hist.problem = historyBusy
			}
		}
	}
	t.partial = historyBucket{}
	t.marks = nil
}
func (b *Backend) historyEvent(i Incident) {
	if b.data == nil || i.Action != "触发" || !slices.Contains(ruleKeys, i.Rule) {
		return
	}
	t := b.track(i.Host)
	t.visible = append(t.visible, HistoryMark{i.Changed, i.Rule, i.Level})
	if len(t.visible) > 500 {
		t.visible = t.visible[1:]
	}
	if b.data.Performance.Days > 0 && len(t.marks) < 64 {
		t.marks = append(t.marks, HistoryMark{i.Changed, i.Rule, i.Level})
	}
}
func (b *Backend) recordHistory(id, state string, now int64, a Sample) {
	t := b.track(id)
	if now < t.at {
		t.state = hStale
		b.hist.problem = "本机时钟回拨，暂停重叠时段的记录"
		return
	}
	if t.at != 0 && now > t.at {
		kind := t.state
		if kind == hOnline && now-t.at > 10000 || kind == hDown && now-t.at > 5*minuteMS {
			kind = hStale
		}
		start := t.at
		// Long unobserved gaps are not expanded into one job per minute.
		if kind == hManual || kind == hLocked || kind == hStopped || kind == hStale {
			b.dispatchHistory(id, t)
			v := interval(HistorySpan{start, now, kind, false}, Sample{})
			t.recent = append(t.recent, v)
			t.partial = v
			b.dispatchHistory(id, t)
		} else {

			for start < now {
				end := min(now, (start/minuteMS+1)*minuteMS)
				v := interval(HistorySpan{start, end, kind, false}, t.prev)
				t.recent = append(t.recent, v)
				if b.data.Performance.Days > 0 {
					if !t.partial.merge(v) {
						b.hist.problem = historyBusy
					}
					if end%minuteMS == 0 {
						b.dispatchHistory(id, t)
					}
				}
				start = end
			}
		}
		for len(t.recent) > 0 && (len(t.recent) > 1280 || t.recent[0].Spans[0].To <= now-hourMS) {
			t.recent = t.recent[1:]
		}
	}
	a.System = ""
	a.Swap = nil
	t.at, t.state, t.prev = now, state, a
	if state == hManual || state == hStopped {
		b.dispatchHistory(id, t)
	}
}
func (b *Backend) forgetSeries(id string) {
	delete(b.hist.tracks, id)
	delete(b.data.Performance.Streams, id)
	b.hist.token = randomID()
}
func (b *Backend) syncSeries() {
	p := &b.data.Performance
	if p.Days <= 0 {
		return
	}
	if p.Streams == nil {
		p.Streams = map[string]string{}
	}
	b.fillSeries(p.Streams)
}

// The policy holds at most 200 series, so M9.0 can still read it. Monitoring
// profiles come first, then management profiles in their saved order.
func (b *Backend) fillSeries(streams map[string]string) {
	add := func(id string) {
		if streams[id] == "" && len(streams) < 200 {
			streams[id] = randomID()
		}
	}
	for _, h := range b.data.Hosts {
		add(h.ID)
	}
	for _, h := range b.data.Managed {
		add(h.ID)
	}
}
func (b *Backend) historyRevision(id string) string {
	return digest([]byte(b.hist.token + "|" + id))
}

// Destructive changes rotate the mapping in the encrypted workspace before
// asynchronous removal. A restart reclaims any unreferenced stream.
func (b *Backend) ChangeHistory(id, revision, action string, days int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() || !b.known(id) || b.busy || revision != b.historyRevision(id) || !slices.Contains([]int{0, 1, 7, 30}, days) {
		return stale
	}
	p := b.data.Performance
	p.Streams = maps.Clone(p.Streams)
	switch action {
	case "one", "all":
		if days != p.Days {
			return invalid
		}
		if action == "one" {
			delete(p.Streams, id)
		} else {
			p.Streams = nil
		}
	case "policy", "rebuild":
		if action == "rebuild" && (b.hist.problem != historyBroken || days == 0) {
			return invalid
		}
		if action == "policy" && days > 0 && b.hist.problem == historyBroken {
			return invalid
		}
		if action == "policy" && days == p.Days {
			return invalid
		}
		if days == 0 {
			p.Streams = nil
		}
		if days > 0 && (p.File == "" || action == "rebuild") {
			p.File = randomID()
			p.Streams = nil
			ctx, dir := b.ctx, b.dir
			b.mu.Unlock()
			db, e := openHistory(ctx, dir, p.File, true)
			if e == nil {
				e = db.db.Close()
			}
			b.mu.Lock()
			if e != nil {
				return unavailable
			}
			if !b.alive() || b.ctx != ctx || b.busy || revision != b.historyRevision(id) || !b.known(id) {
				return stale
			}
		}
		p.Days = days
	default:
		return invalid
	}
	if p.Days > 0 {
		if p.Streams == nil {
			p.Streams = map[string]string{}
		}
		b.fillSeries(p.Streams)
	}
	d := b.data.book
	d.Performance = p
	if b.data.save(d) != nil {
		return unavailable
	}
	if action == "one" {
		delete(b.hist.tracks, id)
	} else if action == "all" || action == "rebuild" {
		b.hist.tracks = nil
	}
	for _, t := range b.hist.tracks {
		if action != "policy" {
			continue
		}
		t.partial = historyBucket{}
		t.marks = nil
		// Never persist a pre-consent interval.
		t.at = 0
	}
	b.startHistory()
	return nil
}
func (b *Backend) PerformanceHistory(id string, hours int, focus int64) (PerformanceView, error) {
	b.mu.Lock()
	if !b.alive() || !b.known(id) {
		b.mu.Unlock()
		return PerformanceView{}, stale
	}
	now := b.now()
	view, ok := historyWindow(hours, now, focus)
	if !ok {
		b.mu.Unlock()
		return PerformanceView{}, invalid
	}
	view.Revision = b.historyRevision(id)
	view.Days = b.data.Performance.Days
	view.Problem = b.hist.problem
	var recent []historyBucket
	var partial historyBucket
	var lastState string
	var lastAt int64
	if t := b.hist.tracks[id]; t != nil {
		recent = slices.Clone(t.recent)
		recent = slices.DeleteFunc(recent, func(v historyBucket) bool { return v.Spans[len(v.Spans)-1].To <= now.UnixMilli()-hourMS })
		partial = t.partial
		partial.Spans = slices.Clone(partial.Spans)
		lastState, lastAt = t.state, t.at
		for _, m := range t.visible {
			if m.At >= max(view.From, now.UnixMilli()-hourMS) && m.At < view.To {
				view.Marks = append(view.Marks, m)
			}
		}
	}
	ctx := b.hist.ctx
	request := historyRead{b.data.Performance.Streams[id], view.Step, view.From, view.To, now.UnixMilli(), make(chan historyResult, 1)}
	read := view.Days > 0 && request.stream != "" && ctx != nil && ctx.Err() == nil
	if read {
		select {
		case b.hist.jobs <- historyJob{read: &request, now: request.now}:
		default:
			view.Problem = historyBusy
			read = false
		}
	}
	b.mu.Unlock()
	var result historyResult
	if read {
		select {
		case result = <-request.reply:
		case <-ctx.Done():
			view.Problem = historyBroken
		case <-time.After(5 * time.Second):
			view.Problem = "历史读取超时，暂时只显示会话数据"
		}
	}
	missing := hMissing
	if view.Days == 0 {
		missing = "未开启持久化或未观测"
	}
	if view.Problem != "" {
		missing = "存储受限或未观测"
	}
	if len(result.marks) > 0 {
		seen := map[HistoryMark]bool{}
		for _, m := range view.Marks {
			seen[m] = true
		}
		for _, m := range result.marks {
			if !seen[m] {
				view.Marks = append(view.Marks, m)
			}
		}
	}
	slices.SortFunc(view.Marks, func(a, b HistoryMark) int { return int(b.At - a.At) })
	if len(view.Marks) > 5000 {
		view.Marks = view.Marks[:5000]
	}
	buckets := result.data
	if hours == 1 || !read || view.Problem != "" || len(buckets) == 0 {
		if len(recent) > 0 {
			from := recent[0].Spans[0].From
			buckets = slices.DeleteFunc(buckets, func(v historyBucket) bool { return v.Spans[0].From >= from })
			buckets = append(buckets, recent...)
		}
		if len(recent) > 0 && (view.Step == minuteMS || len(result.data) == 0) {
			view.Step = 3000
		}
	} else if len(partial.Spans) > 0 {
		buckets = append(buckets, partial)
	}
	if lastAt > 0 && lastAt < view.To {
		kind := lastState
		if kind == hOnline {
			kind = hMissing
			if view.To-lastAt > 10000 {
				kind = hStale
			}
		}
		buckets = append(buckets, interval(HistorySpan{lastAt, view.To, kind, false}, Sample{}))
	}
	view.calculate(buckets, missing)
	if view.Problem == "" && focus == 0 {
		trend := result.trend
		if len(partial.Spans) > 0 {
			trend = append(trend, partial)
		}
		view.Forecast = estimateDisk(trend, now.UnixMilli())
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() || !b.known(id) || view.Revision != b.historyRevision(id) {
		return PerformanceView{}, stale
	}
	if b.hist.problem == historyBroken && view.Problem != historyBroken {
		return PerformanceView{}, errors.New(historyBroken)
	}
	return view, nil
}
