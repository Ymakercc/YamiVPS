package main

import (
	"bufio"
	"context"
	_ "embed"
	"errors"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/Ymakercc/YamiVPS/internal/monitoring"
	"github.com/Ymakercc/YamiVPS/internal/security"
	sshclient "github.com/Ymakercc/YamiVPS/internal/ssh"
)

type Sample = monitoring.Sample

//go:embed scripts/monitor.sh
var monitorScript string

//go:embed scripts/tmux.sh
var captureScript string

//go:embed scripts/monitor2.sh
var extendedScript string

var monitor = strings.TrimSpace(monitorScript)
var panePattern = regexp.MustCompile("^[0-9a-f-]{36}:[0-9]+:[0-9]+:[0-9]+:[$][0-9]+:[0-9]+:%[0-9]+$")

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
		return sshclient.ErrHost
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
func (b *Backend) manage(t *tab) {
	boot := t.boot
	var budget sshclient.Budget
	prefs := policy(t.ctx)
	for {
		info := RecoveryInfo{Stage: "connect"}
		err, stable := b.stream(t, &boot, &info)
		b.mu.Lock()
		if !b.running() || b.tabs[t.ID] != t || t.ctx.Err() != nil {
			b.mu.Unlock()
			return
		}
		c := b.cycle(t, b.now())
		c.gap("连接已中断")
		if err != sshclient.ErrHost && t.boot != "" {
			c.observe(alarmKey{"link", ""}, reading{1, "非主动丢失只读监控连接", true, false})
		}
		b.commit(c)
		b.resetForRetry(t)
		info.Cause = issueCode(err)
		t.Recovery = info
		step := budget.Plan(prefs.recoveryPolicy(), b.now(), err, info.Sampled, stable)
		pause := step.Delay
		t.RetryNumber, t.RetryLimit, t.SlowRetry = step.Number, step.Limit, step.Slow
		state := hStopped
		if tr := b.hist.tracks[t.ID]; pause > 0 && tr != nil && (tr.state == hOnline || tr.state == hDown) {
			state = hDown
		}
		b.recordHistory(t.ID, state, b.now().UnixMilli(), Sample{})
		t.Message = err.Error()
		if step.Message != "" {
			t.Message += " · " + step.Message
		}
		t.Failure = info.Cause
		if err == sshclient.ErrHost {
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
		if !b.running() || b.tabs[t.ID] != t || t.ctx.Err() != nil {
			b.mu.Unlock()
			return
		}
		now := b.now()
		if budget.Expired(now, step.Slow) {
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
	// Windows Process.Kill uses exit 1. Only a successful local kill may
	// explain this exit during a watchdog timeout, never an explicit remote exit.
	killed := false
	kill := ch.cmd.Cancel
	ch.cmd.Cancel = func() error { err := kill(); killed = err == nil; return err }
	stdout, e := ch.cmd.StdoutPipe()
	if e != nil || ch.start() != nil {
		return sshclient.ErrChannel, false
	}
	info.Stage = "read"
	watch := time.AfterFunc(policy(t.ctx).timeout()+6*time.Second, cancel)
	defer watch.Stop()
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 1024), monitoring.SampleLimit)
	var prev monitoring.Counters
	var previousUp uint64
	var first time.Time
	online := false
	var bad error
	for sc.Scan() {
		now := b.now()
		line := sc.Text()
		if (t.extended && !strings.HasPrefix(line, "YV2 ")) || (!t.extended && !strings.HasPrefix(line, "YV1 ")) {
			bad = monitoring.ErrFormat
			break
		}
		a, c, e := monitoring.Parse(line, prev, now)
		if e != nil {
			bad = e
			break
		}
		if *boot != "" && *boot != c.Boot {
			bad = errors.New("主机已重启，请手动重建连接")
			break
		}
		*boot = c.Boot
		if !prev.At.IsZero() && (a.Uptime <= previousUp || !now.After(prev.At)) {
			bad = monitoring.ErrFormat
			break
		}
		if !prev.At.IsZero() && (a.Uptime-previousUp > 10 || math.Abs(float64(now.UnixMilli()-prev.At.UnixMilli())-float64(now.Sub(prev.At).Milliseconds())) > 2000) {
			a.CPU, a.Up, a.Down = -1, -1, -1
		}
		previousUp = a.Uptime
		prev = c
		watch.Reset(14 * time.Second)
		b.mu.Lock()
		if !b.running() || b.tabs[t.ID] != t || t.ctx.Err() != nil {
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
		t.boot = c.Boot
		t.Status = "在线"
		t.RetryNumber, t.RetryLimit, t.SlowRetry = 0, 0, false
		t.Message = ""
		t.Failure = ""
		t.Next = 0
		online = true
		b.recordHistory(t.ID, hOnline, a.At, a)
		t.Samples = append(t.Samples, a)
		assess := b.cycle(t, now)
		assess.sample(a, c.Boot, c.Extra)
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
	if e != nil {
		info.Stage = "exit"
	}
	return streamOutcome(bad, ch.failure(), e != nil, ctx.Err() != nil, killed, *info), online && b.now().Sub(first) >= time.Minute
}

func streamOutcome(readErr, cause error, failed, interrupted, killed bool, info RecoveryInfo) error {
	// Ignore remote stderr on a successful command. A completed sample stream
	// cannot contain a failed host handshake from this process.
	if (!failed || info.ExitCode != nil && *info.ExitCode == 0 || info.Sampled) && cause == sshclient.ErrHost {
		cause = sshclient.ErrChannel
	}
	if cause == sshclient.ErrHost || cause == unverifiedClient {
		return cause
	}
	if readErr != nil && readErr != sshclient.ErrNetwork {
		return readErr
	}
	if !failed || info.ExitCode != nil && *info.ExitCode == 0 {
		return errors.New("采集已结束，请手动重新连接")
	}
	if cause == sshclient.ErrCommand || cause == sshclient.ErrAuth {
		return cause
	}
	if info.Truncated || info.ExitCode == nil {
		return sshclient.ErrChannel
	}
	exit := *info.ExitCode

	if exit > 0 && exit < 255 && !(exit == 1 && killed) {
		return sshclient.ErrChannel
	}
	if interrupted || readErr == sshclient.ErrNetwork {
		return sshclient.ErrNetwork
	}
	return sshclient.MonitorFailure(cause, info.Sampled, exit, info.UpstreamClosed)
}

// Classify framing errors before cancelling the SSH process. Otherwise the
// cancelled context would turn an oversized sample into a retryable failure.
func monitorReadError(err error) error {
	if errors.Is(err, bufio.ErrTooLong) {
		return monitoring.ErrFormat
	}
	if err != nil {
		return sshclient.ErrNetwork
	}
	return nil
}

func monitorFailure(failure error, sampled bool, exit int, link *localLink) error {
	return sshclient.MonitorFailure(failure, sampled, exit, link != nil && link.upstreamClosed.Load() && !link.failed.Load())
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

type readClaim struct {
	*tab
	ctx context.Context
}

func (b *Backend) claim(id, token string) (*readClaim, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.claimLocked(id, token)
}
func (b *Backend) claimLocked(id, token string) (*readClaim, error) {
	t := b.match(id, token)
	if t == nil {
		return nil, stale
	}
	if t.pending || t.ticket != nil {
		return nil, errors.New("请等待当前查询完成")
	}
	t.pending = true
	ctx, cancel := context.WithCancel(t.ctx)
	t.cancelRead = cancel
	return &readClaim{t, ctx}, nil
}
func (b *Backend) finish(t *tab, token, action string, err error) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.hostConflict(t, err, action) {
		return sshclient.ErrHost
	}
	if b.tabs[t.ID] != t || t.Token != token {
		return stale
	}
	t.pending = false
	t.stopRead()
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
	if key == "tmux" && e != sshclient.ErrHost {
		b.mu.Lock()
		if b.match(id, token) != t.tab {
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
			if e != sshclient.ErrHost && e != sshclient.ErrAuth && e != sshclient.ErrNetwork && !security.IsIdentityError(e) && !ok {
				e = errors.New("无法读取原有 yamivps 会话，请检查 tmux、会话和权限。普通 SSH 断开时任务可能结束")
			}
		}
		b.mu.Unlock()
	}
	if err := b.finish(t.tab, token, key, e); err != nil {
		return "", err
	}
	return text, nil
}
func execute(t *readClaim, cmd string) (string, error) {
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
		if ch.failure() != sshclient.ErrChannel {
			return "", ch.failure()
		}
		if out.buf.Len() == 0 {
			return "", sshclient.ErrCommand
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
