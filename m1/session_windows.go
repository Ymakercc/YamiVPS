package main

import (
	"bufio"
	"context"
	_ "embed"
	"errors"
	"math"
	"math/rand/v2"
	"regexp"
	"strconv"
	"strings"
	"time"
)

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
type counters struct {
	extra             extraMemory
	boot              string
	cpu, idle, rx, tx uint64
	at                time.Time
}

//go:embed scripts/monitor.sh
var monitorScript string

//go:embed scripts/tmux.sh
var captureScript string

//go:embed scripts/monitor2.sh
var extendedScript string

var monitor = strings.TrimSpace(monitorScript)
var panePattern = regexp.MustCompile("^[0-9a-f-]{36}:[0-9]+:[0-9]+:[0-9]+:[$][0-9]+:[0-9]+:%[0-9]+$")

const sampleBufferLimit = 4096

func parseSample(s string, prev counters, now time.Time) (Sample, counters, error) {
	f := strings.Fields(s)
	fail := sampleAccessErr
	if len(s) > sampleBufferLimit || strings.IndexFunc(s, func(r rune) bool { return r < 32 || r > 126 }) >= 0 || len(f) < 13 || (f[0] == "YV1" && len(f) != 13) || !bootPattern.MatchString(f[1]) || (f[0] != "YV1" && f[0] != "YV2") {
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
	c := counters{boot: f[1], cpu: x[0], idle: x[1], rx: x[6], tx: x[7], at: now}
	a := Sample{DiskAt: now.UnixMilli(), At: now.UnixMilli(), CPU: -1, Up: -1, Down: -1, Total: x[2], Size: x[4], Memory: 100 * float64(x[2]-x[3]) / float64(x[2]), Disk: 100 * float64(x[5]) / float64(x[4]), Uptime: x[8], System: strings.Join(f[11:], " ")}
	if f[0] == "YV2" {
		if len(f) != 16 && len(f) != 20 {
			return Sample{}, prev, fail
		}
		a.System = strings.Join(f[14:], " ")
		if len(f) == 20 {
			a.System = strings.Join(f[18:], " ")
			in, ei := strconv.ParseUint(f[14], 10, 53)
			out, eo := strconv.ParseUint(f[15], 10, 53)
			kills, ek := strconv.ParseUint(f[16], 10, 53)
			psi, ep := strconv.ParseFloat(f[17], 64)
			c.extra = extraMemory{in: in, out: out, oom: kills, pages: ei == nil && eo == nil, kills: ek == nil, psiOK: ep == nil && psi >= 0 && psi <= 100, psi: psi}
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
	if c.boot == prev.boot && !prev.at.IsZero() && now.After(prev.at) && now.Sub(prev.at) <= 10*time.Second {
		if c.cpu > prev.cpu && c.idle >= prev.idle && c.idle-prev.idle <= c.cpu-prev.cpu {
			a.CPU = math.Max(0, 100-100*float64(c.idle-prev.idle)/float64(c.cpu-prev.cpu))
		}
		dt := now.Sub(prev.at).Seconds()
		if dt > 0 && c.rx >= prev.rx && c.tx >= prev.tx {
			a.Down = float64(c.rx-prev.rx) / dt
			a.Up = float64(c.tx-prev.tx) / dt
		}
	}
	return a, c, nil
}
func (b *Backend) Connect(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.connect(id, "")
}
func (b *Backend) connect(id, boot string) error { return b.startMonitor(id, boot, false) }
func (b *Backend) startMonitor(id, boot string, extended bool) error {
	if !b.alive() {
		return locked
	}
	i := b.index(id)
	if i < 0 {
		return stale
	}
	h := b.data.Hosts[i]
	if b.isolated[id] {
		return changed
	}
	if h.Pin == "" {
		return errors.New("首次连接请先核对主机指纹")
	}
	if t := b.tabs[id]; t != nil {
		if t.Status != "已停止" {
			if extended {
				return errors.New("请先断开已有会话再启用扩展采集")
			}
			b.selectTab(id)
			return nil
		}
		b.drop(id)
	}
	if len(b.tabs) >= fleetLimit {
		return errors.New("请先断开一个会话，当前最多同时打开五台")
	}
	ctx, cancel := context.WithCancel(configured(b.ctx, b.data.Settings))
	b.nextConnection++
	t := &tab{extended: extended, connection: b.nextConnection, Summary: Summary{Token: randomID(), Status: "连接中"}, saved: h, ctx: ctx, stop: cancel}
	b.tabs[id] = t
	b.selectTab(id)
	if e := b.audit(id, "连接", "正在核验"); e != nil {
		return e
	}
	t.boot = boot
	go b.manage(t)
	return nil
}
func retryDelay(attempt int, err error) time.Duration {
	if err != netErr || attempt < 0 || attempt >= 5 {
		return 0
	}
	base := []time.Duration{2, 5, 10, 20, 30}[attempt] * time.Second
	return min(30*time.Second, base+rand.N(base/5))
}
func (b *Backend) manage(t *tab) {
	boot := t.boot
	var budget retryBudget
	prefs := policy(t.ctx)
	for {
		info := RecoveryInfo{Stage: "connect"}
		err, stable := b.stream(t, &boot, &info)
		b.mu.Lock()
		if !b.alive() || b.tabs[t.ID] != t || t.ctx.Err() != nil {
			b.mu.Unlock()
			return
		}
		c := b.cycle(t, b.now())
		c.gap("连接已中断")
		if err != changed && t.boot != "" {
			c.observe(alarmKey{"link", ""}, reading{1, "非主动丢失只读监控连接", true, false})
		}
		b.commit(c)
		b.resetForRetry(t)
		info.Cause = issueCode(err)
		t.Recovery = info
		step := budget.plan(prefs, b.now(), err, info.Sampled, stable)
		pause := step.delay
		t.RetryNumber, t.RetryLimit, t.SlowRetry = step.number, step.limit, step.slow
		state := hStopped
		if tr := b.hist.tracks[t.ID]; pause > 0 && tr != nil && (tr.state == hOnline || tr.state == hDown) {
			state = hDown
		}
		b.recordHistory(t.ID, state, b.now().UnixMilli(), Sample{})
		t.Message = err.Error()
		if step.message != "" {
			t.Message += " · " + step.message
		}
		t.Failure = info.Cause
		if err == changed {
			b.quarantine(t.saved)
			_ = b.audit(t.ID, "指纹异常", "已停止")
			b.mu.Unlock()
			return
		}
		if pause == 0 {
			t.Status = "已停止"
			t.Next = 0
			t.stop()
			_ = b.audit(t.ID, "连接中止", t.Message)
			b.mu.Unlock()
			return
		}
		t.Status = "等待重连"
		t.Next = b.now().Add(pause).UnixMilli()
		b.mu.Unlock()
		select {
		case <-t.ctx.Done():
			return
		case <-time.After(pause):
		}
		b.mu.Lock()
		if !b.alive() || b.tabs[t.ID] != t || t.ctx.Err() != nil {
			b.mu.Unlock()
			return
		}
		now := b.now()
		window := rapidWindow
		if step.slow {
			window = recoveryWindow
		}
		if now.Before(budget.since) || now.Sub(budget.since) > window {
			t.Status = "已停止"
			t.Next = 0
			t.Message = "已超过恢复时限，请手动连接"
			t.stop()
			b.recordHistory(t.ID, hStopped, now.UnixMilli(), Sample{})
			_ = b.audit(t.ID, "连接中止", t.Message)
			b.mu.Unlock()
			return
		}
		b.nextConnection++
		t.connection = b.nextConnection
		t.measuredAt = time.Time{}
		t.Samples = nil
		t.Status = "重连中"
		t.Next = 0
		b.mu.Unlock()
	}
}
func (b *Backend) stream(t *tab, boot *string, info *RecoveryInfo) (error, bool) {
	ctx, cancel := context.WithCancel(t.ctx)
	defer cancel()
	script := monitor
	if t.extended {
		script = strings.TrimSpace(extendedScript)
	}
	ch, e := dial(ctx, t.saved, "query", script)
	if e != nil {
		return e, false
	}
	defer ch.cleanup()
	info.Stage = "start"
	stdout, e := ch.cmd.StdoutPipe()
	if e != nil || ch.start() != nil {
		return SSHError, false
	}
	info.Stage = "read"
	watch := time.AfterFunc(policy(t.ctx).timeout()+6*time.Second, cancel)
	defer watch.Stop()
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 1024), sampleBufferLimit)
	var prev counters
	var previousUp uint64
	var first time.Time
	online := false
	var bad error
	for sc.Scan() {
		now := b.now()
		line := sc.Text()
		if (t.extended && !strings.HasPrefix(line, "YV2 ")) || (!t.extended && !strings.HasPrefix(line, "YV1 ")) {
			bad = sampleAccessErr
			break
		}
		a, c, e := parseSample(line, prev, now)
		if e != nil {
			bad = e
			break
		}
		if *boot != "" && *boot != c.boot {
			bad = errors.New("主机已重启，请手动重建连接")
			break
		}
		*boot = c.boot
		if !prev.at.IsZero() && (a.Uptime <= previousUp || !now.After(prev.at)) {
			bad = sampleAccessErr
			break
		}
		if !prev.at.IsZero() && (a.Uptime-previousUp > 10 || math.Abs(float64(now.UnixMilli()-prev.at.UnixMilli())-float64(now.Sub(prev.at).Milliseconds())) > 2000) {
			a.CPU, a.Up, a.Down = -1, -1, -1
		}
		previousUp = a.Uptime
		prev = c
		watch.Reset(14 * time.Second)
		b.mu.Lock()
		if !b.alive() || b.tabs[t.ID] != t || t.ctx.Err() != nil {
			b.mu.Unlock()
			bad = stale
			break
		}
		if !online {
			first = now
			if b.audit(t.ID, "主机核验", "在线") != nil {
				b.mu.Unlock()
				bad = unavailable
				break
			}
		}
		t.boot = c.boot
		t.Status = "在线"
		t.RetryNumber, t.RetryLimit, t.SlowRetry = 0, 0, false
		t.Message = ""
		t.Failure = ""
		t.Next = 0
		online = true
		b.recordHistory(t.ID, hOnline, a.At, a)
		t.Samples = append(t.Samples, a)
		assess := b.cycle(t, now)
		assess.sample(a, c.boot, c.extra)
		b.commit(assess)
		b.schedule(t, now)
		if len(t.Samples) > 1200 {
			t.Samples = t.Samples[1:]
		}
		b.mu.Unlock()
	}
	if bad == nil {
		bad = monitorReadError(sc.Err())
	}
	if bad != nil {
		cancel()
	}
	e = ch.cmd.Wait()
	info.Sampled = online
	if ch.cmd.ProcessState != nil {
		code := ch.cmd.ProcessState.ExitCode()
		info.ExitCode = &code
	}
	info.Truncated = ch.diag != nil && ch.diag.truncated
	info.UpstreamClosed = ch.link != nil && ch.link.upstreamClosed.Load()
	sampled := online
	online = online && b.now().Sub(first) >= time.Minute
	if bad != nil {
		return bad, online
	}
	if ctx.Err() != nil {
		return netErr, online
	}
	if e != nil {
		info.Stage = "exit"
		cause := ch.failure()
		if info.ExitCode == nil || (info.Truncated && (cause == netErr || cause == SSHError)) {
			return SSHError, online
		}
		return monitorFailure(cause, sampled, *info.ExitCode, ch.link), online
	}
	return errors.New("采集已结束，请手动重新连接"), online
}

// Classify framing errors before cancelling the SSH process. Otherwise the
// cancelled context would turn an oversized sample into a retryable failure.
func monitorReadError(err error) error {
	if errors.Is(err, bufio.ErrTooLong) {
		return sampleAccessErr
	}
	if err != nil {
		return netErr
	}
	return nil
}

// Only a previously sampled read-only stream can be retried after a verified
// proxy EOF. Never promote setup, identity or command errors to network errors.
func monitorFailure(failure error, sampled bool, exitCode int, link *localLink) error {
	// Windows OpenSSH can report DWORD(-1) rather than 255 on transport loss.
	if failure == netErr && exitCode > 0 && exitCode < 255 {
		return SSHError
	}
	if failure == SSHError && sampled && (exitCode == 255 || exitCode == 0xffffffff) && link != nil && link.upstreamClosed.Load() && !link.failed.Load() {
		return netErr
	}
	return failure
}

var queries = map[string]string{
	"health":   "uptime; free -m; df -hP /; systemctl --no-pager --no-legend --failed",
	"memory":   "free -h; cat /proc/swaps",
	"process":  "ps -eo pid,user,comm,pcpu,pmem --sort=-pcpu | head -n 31",
	"disk":     "df -hPT",
	"services": "systemctl --no-pager --no-legend --plain list-units --all --type=service; systemctl --no-pager --no-legend list-unit-files --type=service",
	"logs":     "journalctl --no-pager -n 100 -o short-iso",
	"failed":   "systemctl --failed --no-pager",
	"updates":  "apt list --upgradable 2>/dev/null | head -n 100",
	"tmux":     strings.TrimSpace(captureScript),
}

func (b *Backend) claim(id, token string) (*tab, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.match(id, token)
	if t == nil {
		return nil, stale
	}
	if t.pending || t.ticket != nil {
		return nil, errors.New("请等待当前查询完成")
	}
	t.pending = true
	return t, nil
}
func (b *Backend) finish(t *tab, token, action string, err error) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.tabs[t.ID] != t || t.Token != token {
		return stale
	}
	t.pending = false
	if err == changed {
		b.quarantine(t.saved)
		_ = b.audit(t.ID, action, "指纹异常")
		return changed
	}
	if b.match(t.ID, token) != t {
		return stale
	}
	t.LastIssue = issueCode(err)
	status := "成功"
	if err != nil {
		status = "未完成"
	}
	if e := b.audit(t.ID, action, status); e != nil {
		return e
	}
	return err
}
func (b *Backend) PauseView(id, token string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if t := b.match(id, token); t != nil {
		t.Watching = false
	}
}
func (b *Backend) Query(id, token, key string) (string, error) {
	cmd, ok := queries[key]
	if !ok {
		return "", denied
	}
	t, e := b.claim(id, token)
	if e != nil {
		return "", e
	}
	text, e := execute(t, cmd)
	if key == "tmux" {
		b.mu.Lock()
		if b.match(id, token) != t {
			b.mu.Unlock()
			return "", stale
		}
		signature, body, ok := strings.Cut(text, "\n")
		if e == nil && (!ok || !panePattern.MatchString(signature) || !strings.HasPrefix(signature, t.boot+":") || (t.pane != "" && t.pane != signature)) {
			e = errors.New("原 tmux 会话身份不一致，已拒绝恢复。请核对后手动重新连接")
		}
		if e == nil {
			t.pane = signature
			t.Watching = true
			text = "tmux · yamivps · 只读快照\n" + body
		} else {
			t.Watching = false
			if e != changed && e != authErr && e != netErr && e != noAgent && e != noKey && !ok {
				e = errors.New("无法读取原有 yamivps 会话，请检查 tmux、会话和权限。普通 SSH 断开时任务可能结束")
			}
		}
		b.mu.Unlock()
	}
	if err := b.finish(t, token, key, e); err != nil {
		return "", err
	}
	return text, nil
}
func execute(t *tab, cmd string) (string, error) {
	ctx, end := context.WithTimeout(t.ctx, 15*time.Second)
	defer end()
	ch, e := dial(ctx, t.saved, "query", "export LC_ALL=C SYSTEMD_COLORS=0; "+cmd)
	if e != nil {
		return "", e
	}
	defer ch.cleanup()
	out := &limited{n: 128 << 10}
	ch.cmd.Stdout = out
	if e = ch.run(); e != nil {
		if ch.failure() != SSHError {
			return "", ch.failure()
		}
		if out.buf.Len() == 0 {
			return "", queryAccessErr
		}
	}
	text := strings.ToValidUTF8(out.buf.String(), "�")
	if out.buf.Len() >= out.n {
		text += "\n[输出已截断]"
	}
	if e != nil {
		text += "\n[部分查询未完成]"
	}
	return text, nil
}
