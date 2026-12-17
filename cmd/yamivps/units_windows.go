package main

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	sshclient "github.com/Ymakercc/YamiVPS/internal/ssh"
)

func portNumber(n int) string { return strconv.Itoa(n) }

var (
	unitPattern   = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.@-]{0,110}[.]service$")
	containerName = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,100}$")
	dockerID      = regexp.MustCompile("^[a-f0-9]{64}$")
	critical      = regexp.MustCompile("(?i)(ssh|network|netplan|firewall|nftable|iptable|ufw|fail2ban|login|systemd|docker|containerd|dbus|sudo|polkit|dhcp|resolv|vpn|wireguard|tailscale|auditd|rsyslog|security|cloud-init|serial-getty|^getty|^wg-)")
)

func validAccess(s string, container bool) bool {
	if s == "" {
		return true
	}
	if len(s) > 1024 {
		return false
	}
	for _, v := range strings.Split(s, ",") {
		v = strings.TrimSpace(v)
		if critical.MatchString(v) || (!container && !unitPattern.MatchString(v)) || (container && !containerName.MatchString(v)) {
			return false
		}
	}
	return true
}
func allowed(s, name string) bool {
	for _, v := range strings.Split(s, ",") {
		if strings.TrimSpace(v) == name && name != "" && !critical.MatchString(name) {
			return true
		}
	}
	return false
}
func checkUnit(h saved, p *proposal) error {
	r := p.req
	action := map[string]string{"start": "启动", "stop": "停止", "restart": "重启"}[r.Action]
	if action == "" || r.Content != "" || r.Name != "" || r.Revision != "" {
		return restricted
	}
	switch r.Kind {
	case "service":
		if !unitPattern.MatchString(r.Target) || !allowed(h.ServiceAccess, r.Target) {
			return restricted
		}
		p.Title = action + "服务"
	case "container":
		if !dockerID.MatchString(r.Target) || h.ContainerAccess == "" {
			return restricted
		}
		p.Title = action + "容器"
	default:
		return restricted
	}
	return nil
}

// All command strings come from local constants and validated enums. Do not
// expose a Wails binding accepting a shell string.
func request(ctx context.Context, h saved, cmd string, admin bool) (string, error) {
	ctx, end := context.WithTimeout(ctx, 45*time.Second)
	defer end()
	mode := "query"
	if admin {
		mode = "manage"
	}
	ch, e := dial(ctx, h, mode, "export LC_ALL=C SYSTEMD_COLORS=0; "+cmd)
	if e != nil {
		return "", e
	}
	defer ch.cleanup()
	out := &limited{n: 256 << 10}
	ch.cmd.Stdout = out
	if e = ch.run(); e != nil {
		if v := ch.failure(); v != sshclient.ErrChannel {
			return "", v
		}
		return "", unitAccessErr
	}
	if out.buf.Len() >= out.n {
		return "", errors.New("输出超过 256 KiB，请缩小查询范围")
	}
	return strings.TrimSpace(strings.ToValidUTF8(out.buf.String(), "�")), nil
}

const dockerInspect = "docker --host unix:///var/run/docker.sock container inspect --format '{{.Id}}|{{.Name}}|{{.State.Status}}|{{.State.StartedAt}}|{{.State.FinishedAt}}|{{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' "

func unitState(ctx context.Context, h saved, kind, target string, admin bool) (string, error) {
	if kind == "service" && unitPattern.MatchString(target) {
		raw, e := request(ctx, h, "systemctl --no-pager show --property=Id,LoadState,ActiveState,SubState,InvocationID,ActiveEnterTimestampMonotonic,UnitFileState -- "+target, admin)
		if e != nil {
			return "", e
		}
		kv := map[string]string{}
		for _, line := range strings.Split(raw, "\n") {
			key, val, ok := strings.Cut(line, "=")
			if ok {
				kv[key] = val
			}
		}
		if kv["LoadState"] != "loaded" || kv["Id"] != target || kv["ActiveState"] == "" {
			return "", conflict
		}
		return strings.Join([]string{kv["Id"], kv["Id"], kv["ActiveState"], kv["InvocationID"], kv["ActiveEnterTimestampMonotonic"], kv["SubState"], kv["UnitFileState"]}, "|"), nil
	}
	if kind == "container" && dockerID.MatchString(target) {
		raw, e := request(ctx, h, dockerInspect+target, admin)
		if e != nil {
			return "", e
		}
		f := strings.Split(raw, "|")
		if len(f) != 6 || f[0] != target || !containerName.MatchString(strings.TrimPrefix(f[1], "/")) {
			return "", conflict
		}
		return raw, nil
	}
	return "", restricted
}
func displayUnit(s string) string {
	f := strings.Split(s, "|")
	if len(f) < 6 {
		return "无法核实"
	}
	msg := strings.TrimPrefix(f[1], "/") + " · " + f[2] + " · " + f[5]
	if len(f) > 6 {
		msg += " · " + f[6]
	}
	return msg
}
func unitReady(p *proposal, h saved) error {
	f := strings.Split(p.before, "|")
	if len(f) < 6 || f[0] != p.req.Target {
		return conflict
	}
	if p.req.Kind == "container" && !allowed(h.ContainerAccess, strings.TrimPrefix(f[1], "/")) {
		return restricted
	}
	running := f[2] == "running" || f[2] == "active"
	off := f[2] == "failed" || f[2] == "inactive" || f[2] == "exited" || f[2] == "created"
	if (p.req.Action == "start" && !off) || (p.req.Action != "start" && !running) {
		return errors.New("目标状态不适合此操作，请刷新")
	}
	p.Detail = displayUnit(p.before) + "。可能影响正在处理的请求，不能自动撤销。"
	return nil
}
func unitProved(kind, action, before, after string) bool {
	a, z := strings.Split(before, "|"), strings.Split(after, "|")
	if len(a) < 6 || len(z) != len(a) || a[0] != z[0] || a[1] != z[1] {
		return false
	}
	if action == "stop" {
		return z[2] == "inactive" || z[2] == "exited"
	}
	if z[2] != "running" && z[2] != "active" {
		return false
	}
	if action == "start" {
		return true
	}
	return (z[3] != "" && a[3] != z[3]) || (kind == "service" && z[4] != "0" && z[4] != "" && z[4] != a[4])
}
func applyUnit(ctx context.Context, h saved, p *proposal, mark func() error) error {
	if e := checkUnit(h, p); e != nil {
		return e
	}
	r := p.req
	current, e := unitState(ctx, h, r.Kind, r.Target, true)
	if e != nil {
		return e
	}
	if current != p.before || unitReady(p, h) != nil {
		return conflict
	}
	cmd := "systemctl --no-ask-password " + r.Action + " -- " + r.Target
	if r.Kind == "container" {
		cmd = "docker --host unix:///var/run/docker.sock container " + r.Action + " " + r.Target
	}
	if e = mark(); e != nil {
		return e
	}
	if _, e = request(ctx, h, cmd, true); e != nil {
		return e
	}
	for n := 0; n < 3; n++ {
		select {
		case <-ctx.Done():
			return unknown
		case <-time.After(time.Second):
		}
		after, e := unitState(ctx, h, r.Kind, r.Target, true)
		if e != nil {
			return e
		}
		if unitProved(r.Kind, r.Action, p.before, after) {
			return nil
		}
	}
	return unknown
}

type Shortcut struct {
	Disabled                                    bool
	ID, Host, Name, Kind, Target, Level, Period string
	Lines                                       int
}
type Output struct {
	Command, Text string
	At            int64
}

func buildQuery(q Shortcut) (string, error) {
	switch q.Kind {
	case "service":
		if unitPattern.MatchString(q.Target) {
			return "systemctl --no-pager show --property=Id,Description,ActiveState,SubState,UnitFileState,MainPID,ActiveEnterTimestamp,Result -- " + q.Target, nil
		}
	case "journal":
		levels := map[string]string{"": "", "err": " -p err", "warning": " -p warning", "info": " -p info"}
		periods := map[string]string{"": "", "hour": " --since '-1 hour'", "day": " --since '-24 hours'", "boot": " -b"}
		l, ok := levels[q.Level]
		d, known := periods[q.Period]
		if !ok || !known || q.Lines < 1 || q.Lines > 500 {
			return "", invalid
		}
		cmd := fmt.Sprintf("journalctl --no-pager -o short-iso -n %d%s%s", q.Lines, l, d)
		if q.Target != "" {
			if !unitPattern.MatchString(q.Target) {
				return "", invalid
			}
			cmd += " -u " + q.Target
		}
		return cmd, nil
	case "containerLogs":
		if dockerID.MatchString(q.Target) && q.Lines >= 1 && q.Lines <= 500 {
			return fmt.Sprintf("docker --host unix:///var/run/docker.sock container logs --timestamps --tail %d %s 2>&1", q.Lines, q.Target), nil
		}
	case "stats":
		if dockerID.MatchString(q.Target) {
			return "docker --host unix:///var/run/docker.sock stats --no-stream --format '{{.CPUPerc}} · {{.MemUsage}} · {{.NetIO}}' " + q.Target, nil
		}
	}
	cmd := map[string]string{
		"units":      "systemctl --no-pager --no-legend --plain list-units --all --type=service",
		"enabled":    "systemctl --no-pager --no-legend list-unit-files --type=service",
		"containers": "docker --host unix:///var/run/docker.sock container ls -a --no-trunc --format '{{.ID}}|{{.Names}}|{{.Image}}|{{.State}}|{{.Status}}|{{.Ports}}'",
		"images":     "docker --host unix:///var/run/docker.sock image ls", "volumes": "docker --host unix:///var/run/docker.sock volume ls", "networks": "docker --host unix:///var/run/docker.sock network ls",
	}[q.Kind]
	if cmd == "" || q.Target != "" {
		return "", invalid
	}
	return cmd, nil
}

// Resolve a saved query and claim the same live tab under one lock.
func (b *Backend) claimQuery(id, token string, q Shortcut) (*readClaim, string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.match(id, token) == nil {
		return nil, "", stale
	}
	if q.Disabled || (q.Host != "" && q.Host != id) {
		return nil, "", restricted
	}
	if q.ID != "" {
		found := false
		for _, stored := range b.data.Shortcuts {
			if stored.ID != q.ID {
				continue
			}
			if found || stored.Host != id || stored.Disabled || stored != q {
				return nil, "", restricted
			}
			found = true
			q = stored
		}
		if !found {
			return nil, "", restricted
		}
	}
	cmd, e := buildQuery(q)
	if e != nil {
		return nil, "", e
	}
	t, e := b.claimLocked(id, token)
	return t, cmd, e
}
func (b *Backend) InspectResource(id, token string, q Shortcut) (Output, error) {
	t, cmd, e := b.claimQuery(id, token, q)
	if e != nil {
		return Output{}, e
	}
	body, e := request(t.ctx, t.saved, cmd, false)
	if err := b.finish(t.tab, token, "查询 · "+q.Kind, e); err != nil {
		return Output{}, err
	}
	return Output{cmd, body, b.now().UnixMilli()}, nil
}
func (b *Backend) SaveShortcut(id, token string, q Shortcut) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.match(id, token) == nil {
		return stale
	}
	if q.Kind != "journal" && q.Kind != "service" && q.Kind != "containerLogs" {
		return invalid
	}
	if _, e := buildQuery(q); e != nil {
		return e
	}
	if !clean(q.Name) || q.Name == "" || len(b.data.Shortcuts) >= 100 || len(q.Level)+len(q.Period) > 24 {
		return invalid
	}
	q.ID = randomID()
	q.Host = id
	b.data.Shortcuts = append(b.data.Shortcuts, q)
	return b.audit(id, "保存快捷命令", "未执行")
}
func (b *Backend) RemoveShortcut(id, key string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() || b.active != id {
		return stale
	}
	for i, q := range b.data.Shortcuts {
		if q.ID == key && q.Host == id {
			b.data.Shortcuts = append(b.data.Shortcuts[:i], b.data.Shortcuts[i+1:]...)
			return b.audit(id, "移除快捷命令", "完成")
		}
	}
	return stale
}
