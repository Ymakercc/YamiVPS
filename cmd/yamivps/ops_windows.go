package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"
)

//go:embed scripts/managed_ops.py
var opProgram string
var opCommand = "/usr/bin/python3 -I -S -B -c '" + strings.ReplaceAll(opProgram, "'", "'\"'\"'") + "' \"$SSH_CONNECTION\""

type OpsDesk struct {
	b        *Backend
	front    func() bool
	confirm  func(context.Context, ManagedProfile, OpReview) bool
	password func(context.Context, ManagedProfile) ([]byte, error) // for sudo
	run      func(context.Context, *ssh.Client, opWire) (opReply, error)
}
type opWire struct {
	sudo                                                    bool
	SSHPort                                                 int `json:",omitempty"`
	Kind, Mode, Target, Version, Binding, Action, User, UID string
	Minutes                                                 int
}
type OpItem struct {
	Key, Name, Target, State, Policy, Detail, Health, Owner, UID, Image, Ports, Reason string
	CPU                                                                                float64
	Started, Memory                                                                    int64
	Actions                                                                            []string
	Allowed                                                                            bool
	// Why this container needs its own verification every time, or empty.
	Caution string `json:",omitempty"`
	// Balanced mode, administrator mode off: possible once it is enabled.
	Elevate []string `json:",omitempty"`
}
type opRow struct {
	VerifiedPort int
	OpItem
	Binding, Version, Generation, Reload string
}
type opReply struct {
	Snapshot           json.RawMessage
	Initial            *opRow
	Rows               []opRow
	Truncated          bool
	Result, Error, Log string
}
type OpList struct {
	Rows      []OpItem
	Truncated bool
	Grants    int
}
type OpReview struct {
	sudo                                                      bool
	Verify, Confirm                                           bool
	Ticket, Kind, Name, Target, Action, Label, Before, Effect string
	Until                                                     int64
}
type OpResult struct{ Code, Message, After, ID string }
type opPlan struct {
	review   OpReview
	row      opRow
	identity string
	until    time.Time
}
type opState struct {
	kind   string
	rows   map[string]opRow
	grants map[string]time.Time
	plan   *opPlan
	serial uint64
	cancel context.CancelFunc
}

func (o *opState) leave() {
	o.serial++
	o.plan = nil
	o.rows = nil
	o.kind = ""
	if o.cancel != nil {
		o.cancel()
	}
}
func (o *opState) clear() { o.leave(); o.grants = nil }
func (p *opPlan) live(now time.Time) bool {
	return now.Before(p.until) && now.UnixMilli() < p.review.Until
}

var opLabels = map[string]string{"allow": "加入本次允许名单", "start": "启动", "stop": "停止", "restart": "重启", "reload": "重载", "enable": "启用开机启动", "disable": "禁用开机启动", "term": "正常终止"}
var opKinds = map[string]string{"services": "系统服务", "process": "进程", "docker": "Docker 容器"}
var opReasons = map[string]string{
	"inventory":   "未能核实列表内容，请刷新并检查工具兼容性与访问权限。未执行变更。",
	"identity":    "登录身份发生变化，请断开后重新核对",
	"missing":     "主机缺少对应工具、进程或本地 Docker 套接字",
	"changed":     "对象身份、版本或状态已变化，请刷新并重新预览",
	"protected":   "受保护对象，涉及系统、连接链路或无法确认的权限",
	"unsupported": "主机无法提供所需的安全能力，禁止变更",
	"denied":      "当前账户权限不足或管理工具拒绝了请求，不会尝试提权",
	"limit":       "结果超出安全限制，请缩小范围",
	"timeout":     "读取超时，请稍后手动刷新",
	"port":        "此容器占用当前 SSH 端口，或端口无法核实，仅允许查看",
}

// Containers that can cut the connection or control the host. They can be
// managed, and each start, stop or restart is verified on its own.
var opCautions = map[string]string{
	"hostnet":    "使用服务器网络，启停可能影响其他服务或当前连接",
	"privileged": "拥有服务器特权，启停可能影响整台服务器",
	"link":       "可能承载 SSH、VPN 或隧道，停止后可能断开当前连接",
}
var opSpecial = regexp.MustCompile("(?i)(?:^|[_.@-])(?:reboot|shutdown|poweroff|halt|kexec|suspend|hibernate|nft|ip6tables|netfilter|firewalld|shorewall)(?:$|[_.@-])|dropbear|mosh|tun(nel)?|frpc|frps|zerotier|cloudflared|^init$|^sssd|^pam|^nscd|^route|^netd")
var opPID = regexp.MustCompile("^[1-9][0-9]{0,6}$")
var opStatus = regexp.MustCompile("^[A-Za-z0-9_.-]{0,48}$")
var opMetadataSecret = regexp.MustCompile("(?i)(password|passwd|authorization|bearer|credential|api[-_ ]?key|secret|token)[=:]|://[^ /]+@|private key")
var opSecret = regexp.MustCompile("(?i)(pass(word|wd)?|secret|token|api[-_ ]?key|authorization|bearer|cookie|credential|sessionid|private key|ssh-(rsa|ed25519)|://[^ /]+@|[a-zA-Z0-9_+/=-]{32,})")
var ansiOps = regexp.MustCompile("\x1b\\[[0-?]*[ -/]*[@-~]")
var opExpired = errors.New("本次预览已失效，请刷新对象后重新确认")
var opAccess = errors.New("该操作未获允许。请检查对象、当前状态与本次允许名单")
var opMissing = errors.New("主机未提供可用的 Python 3 或管理工具，或响应格式不符合要求")
var opUncertain = errors.New("执行结果未知。请重新查看目标状态，未自动重试")

func opError(code string) error {
	if s := opReasons[code]; s != "" {
		return errors.New(s)
	}
	return opMissing
}
func runOperation(ctx context.Context, c *ssh.Client, q opWire) (opReply, error) {
	var reply opReply
	program := opCommand
	if q.sudo {
		if q.User != "root" || q.UID != "0" || q.Mode == "inspect" {
			return reply, stale
		}
	}
	payload, e := json.Marshal(q)
	if e != nil || len(payload) > 4094 || ctx.Err() != nil {
		return reply, stale
	}
	hard := time.AfterFunc(50*time.Second, func() { c.Close() })
	defer hard.Stop()
	out := &limited{n: 1 << 20}
	defer func() { clear(out.buf.Bytes()) }()
	var answer io.Writer = out
	var input io.Reader = bytes.NewReader(append(payload, '\n'))
	if q.sudo {
		program, input, answer = elevated(ctx, program, input, answer)
	}
	if q.Mode == "commit" {
		e = runApproved(ctx, c, program, input, answer)
		if e == stale {
			return opReply{}, opExpired
		}
		if e != nil || out.truncated || !utf8.Valid(out.buf.Bytes()) || json.Unmarshal(out.buf.Bytes(), &reply) != nil {
			return opReply{}, opUncertain
		}
		return reply, nil
	}
	stopOpen := onCancel(ctx, c, nil)
	ch, e := c.NewSession()
	if !stopOpen() || e != nil {
		if ch != nil {
			ch.Close()
		}
		return reply, errRead
	}
	defer ch.Close()
	stop := onCancel(ctx, c, func() { ch.Close() })
	defer stop()
	ch.Stdin = input
	ch.Stdout = answer
	if ctx.Err() != nil {
		return reply, stale
	}
	command := program
	if q.Mode == "inspect" {
		command = inspectCommand
	}
	if e = ch.Run(command); e != nil || ctx.Err() != nil || out.truncated || !utf8.Valid(out.buf.Bytes()) || json.Unmarshal(out.buf.Bytes(), &reply) != nil {
		return opReply{}, opMissing
	}
	return reply, nil
}

func opClean(s string, max int) bool {
	return len(s) <= max && utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' || r == utf8.RuneError
	})
}
func opPermitted(kind string, r opRow, action string) bool {
	if r.Reason != "" || kind != "docker" && (critical.MatchString(r.Name) || opSpecial.MatchString(r.Name)) {
		return false
	}
	switch kind {
	case "services":
		switch action {
		case "start":
			return r.State == "inactive" || r.State == "failed"
		case "restart":
			return r.State == "active" || r.State == "failed"
		case "stop", "reload":
			return r.State == "active"
		case "enable":
			return r.Policy == "disabled"
		case "disable":
			return r.Policy == "enabled"
		}
	case "process":
		pid, e := strconv.Atoi(r.Target)
		uid, u := strconv.ParseUint(r.UID, 10, 32)
		return action == "term" && e == nil && pid > 2 && pid <= 4194304 && u == nil && uid >= 1000 && uid != 65534 && r.Started > 0 && containerName.MatchString(r.Name) && len(r.State) == 1 && strings.Contains("RSDTI", r.State)
	case "docker":
		knownHealth := r.Health == "none" || r.Health == "healthy" || r.Health == "unhealthy" || r.Health == "starting" ||
			r.Health == "pending" && (r.State == "created" || r.State == "exited")
		if !knownHealth || r.Image == "" {
			return false
		}
		return action == "start" && (r.State == "exited" || r.State == "created") || (action == "stop" || action == "restart") && r.State == "running"
	}
	return false
}
func validateOpRow(kind string, r *opRow) bool {
	if !hexFile.MatchString(r.Binding) || !hexFile.MatchString(r.Version) || r.Name == "" || !opClean(r.Name, 192) || r.State == "" || !opStatus.MatchString(r.State) || !opStatus.MatchString(r.Policy) || !opStatus.MatchString(r.Health) || !opClean(r.Detail, 384) || !opClean(r.Owner, 128) || !opClean(r.Image, 256) || !opClean(r.Ports, 256) || !opClean(r.UID, 16) || r.Memory < 0 || r.CPU < 0 || math.IsNaN(r.CPU) || math.IsInf(r.CPU, 0) || r.CPU > 1e7 || len(r.Actions) > 6 {
		return false
	}
	switch kind {
	case "services":
		_, instance, _ := strings.Cut(r.Target, "@")
		if !unitPattern.MatchString(r.Target) || r.Target != r.Name || instance == ".service" {
			return false
		}
	case "process":
		if !opPID.MatchString(r.Target) {
			return false
		}
	case "docker":
		if !dockerID.MatchString(r.Target) || !containerName.MatchString(r.Name) || r.Caution != "" && opCautions[r.Caution] == "" {
			return false
		}
	default:
		return false
	}
	if kind != "docker" && r.Caution != "" {
		return false
	}
	// Never display free-form credential-like metadata as a trusted target.
	if strings.ContainsAny(r.Name+r.Owner+r.Image+r.Ports+r.Detail, "<>") || opMetadataSecret.MatchString(strings.Join([]string{r.Name, r.Owner, r.Image, r.Ports, r.Detail}, " ")) {
		r.Reason = "protected"
		r.Name = "已隐藏敏感名称"
		r.Owner = ""
		r.Image = ""
		r.Detail = ""
		r.Ports = ""
		if kind == "services" {
			return false
		}
	}
	if kind != "process" && !hexFile.MatchString(r.Generation) {
		return false
	}
	offered := r.Actions
	r.Actions = nil
	for _, a := range offered {
		if opPermitted(kind, *r, a) && !slices.Contains(r.Actions, a) {
			r.Actions = append(r.Actions, a)
		}
	}
	if len(r.Actions) == 0 {
		if r.Reason == "" {
			r.Reason = "当前状态或保护策略仅允许查看"
		} else {
			r.Reason = opError(r.Reason).Error()
		}
	}
	r.Key = ""
	r.Allowed = false
	return true
}

func opGrant(s *managedSession, kind string, r opRow) string {
	return digest([]byte(strings.Join([]string{managedBinding(s), kind, r.Target, r.Binding}, "\x00")))
}
func opBefore(kind string, r opRow) string {
	switch kind {
	case "process":
		return fmt.Sprintf("%s · %s (UID %s) · %s", r.State, r.Owner, r.UID, time.UnixMilli(r.Started).Format("2006-01-02 15:04:05"))
	case "docker":
		return r.State + " · " + r.Health + " · " + r.Image
	default:
		return r.State + " · " + r.Detail + " · " + r.Policy
	}
}
func opEffect(kind, action string) string {
	if action == "allow" {
		return "此对象最多允许管理 10 分钟，断开即失效。不会立即修改远端，每次变更仍需单独验证。"
	}
	if kind == "process" {
		return "仅发送一次 SIGTERM，可能中断工作或丢失未保存数据。无法撤销，不会强制结束。"
	}
	if action == "enable" || action == "disable" {
		return "仅调整开机策略，可能影响下次启动。恢复原策略需另行确认。"
	}
	if action == "reload" {
		return "请求服务重新读取配置。配置错误可能导致异常，不会自动重启或回滚。"
	}
	if kind == "docker" {
		return "Docker 管理权限可能等同 root。启停可中断连接或写入，停止超时后 Docker 可能强制结束容器。恢复需另行确认。"
	}
	return "可能影响服务、依赖项和现有连接。请先确保有备用登录方式。恢复需另行确认。"
}
func confirmOperation(ctx context.Context, h ManagedProfile, r OpReview) bool {
	label := r.Label + " · " + opKinds[r.Kind]
	if r.sudo {
		label = "sudo · root · " + label
	}
	if h.User == "root" {
		label = "root 高权限 · " + label
	}
	body := h.summary() + "\r\n操作   " + label + "\r\n对象   " + r.Name + "\r\n标识   " + r.Target + "\r\n当前   " + r.Before + "\r\n影响   " + r.Effect
	p := credentialPrompt{ctx: ctx, heading: label, details: true, body: body, label: "请滚动核对完整目标和影响。Windows Hello 仅授权本次操作，提交后不能撤回。", action: "核对并验证"}
	if !r.Verify {
		p.label = "请核对完整目标和影响。仅确认本次操作，提交后不能撤回。"
		p.action = "确认本次操作"
	}
	return p.show()
}
func (d *OpsDesk) current(id, token string) *managedSession {
	return d.b.currentManagedSession(id, token)
}
func (d *OpsDesk) Cancel(id, token string) {
	d.b.mu.Lock()
	defer d.b.mu.Unlock()
	if s := d.current(id, token); s != nil {
		s.ops.leave()
	}
}
func (d *OpsDesk) Clear(id, token string) {
	d.b.mu.Lock()
	defer d.b.mu.Unlock()
	if s := d.current(id, token); s != nil {
		s.ops.clear()
	}
}
func (d *OpsDesk) begin(id, token, kind, key, mode, action string, minutes int) (opReply, OpReview, error) {
	var v OpReview
	var reply opReply
	b := d.b
	b.mu.Lock()
	s := d.current(id, token)
	if s != nil && s.job != nil && s.job.detached {
		b.mu.Unlock()
		return reply, v, errJobRunning
	}
	if s == nil || s.reading || b.busy || s.filePlan != nil {
		b.mu.Unlock()
		return reply, v, stale
	}
	if s.admin != nil && remotePreviewActive() && (mode != "list" || strings.HasPrefix(kind, "logs-")) {
		b.mu.Unlock()
		return reply, v, remoteRestricted
	}
	o := &s.ops
	o.plan = nil
	var row opRow
	logOnly := mode == "list" && (kind == "logs-services" || kind == "logs-docker")
	if logOnly {
		kind = strings.TrimPrefix(kind, "logs-")
	}
	if mode == "list" {
		if opKinds[kind] == "" {
			b.mu.Unlock()
			return reply, v, opAccess
		}
		o.leave()
		s.shell.hide()
		o.kind = kind
	} else {
		kind = o.kind
		row = o.rows[key]
		if row.Key == "" || s.shell.view != "" {
			b.mu.Unlock()
			return reply, v, opExpired
		}
		if mode == "logs" {
			if kind == "process" || minutes != 15 && minutes != 60 && minutes != 1440 {
				b.mu.Unlock()
				return reply, v, opAccess
			}
		} else if !d.front() || !canOperate(s, kind, row, action) {
			b.mu.Unlock()
			return reply, v, opAccess
		}
	}
	o.serial++
	serial := o.serial
	ctx, cancel := context.WithTimeout(softContext(s.operationContext(), s), 18*time.Second)
	s.reading = true
	o.cancel = cancel
	q := opWire{Kind: kind, Mode: mode, Action: action, Target: row.Target, Binding: row.Binding, Version: row.Version, UID: s.uid, User: s.host.User, Minutes: minutes}
	if s.admin != nil && mode != "inspect" {
		q.sudo = true
		q.UID = "0"
		q.User = "root"
	}
	if kind == "docker" {
		q.SSHPort = s.host.Port
	}
	client := s.client
	b.mu.Unlock()
	reply, e := d.run(ctx, client, q)
	b.mu.Lock()
	defer b.mu.Unlock()
	defer cancel()
	s.reading = false
	o.cancel = nil
	if ctx.Err() != nil || d.current(id, token) != s || serial != o.serial {
		return opReply{}, v, opExpired
	}
	if e != nil {
		return opReply{}, v, e
	}
	if reply.Error != "" {
		return opReply{}, v, opError(reply.Error)
	}
	if mode == "logs" {
		return reply, v, nil
	}
	if len(reply.Rows) > 400 {
		return opReply{}, v, opMissing
	}
	seen := make(map[string]bool)
	rows := make(map[string]opRow)
	for i := range reply.Rows {
		r := &reply.Rows[i]
		blocked := r.Reason
		if !validateOpRow(kind, r) || seen[r.Target] {
			return opReply{}, v, opMissing
		}
		seen[r.Target] = true
		r.Key = randomID()
		_, r.Allowed = o.grants[opGrant(s, kind, *r)]
		if kind == "docker" && !dockerPorts(*r, s.host.Port) {
			r.Reason = "无法排除管理端口冲突，仅允许查看"
			r.Actions = nil
			r.Allowed = false
		}
		r.Elevate = nil
		if mode == "list" && !logOnly && blocked == "denied" && s.relaxed && s.admin == nil && s.hasSudo && kind == "services" {
			r.Elevate = elevatable(kind, *r)
		}
		if logOnly {
			r.Actions = nil
			r.Allowed = false
		}
		rows[r.Key] = *r
	}
	if mode == "list" {
		o.rows = rows
		return reply, v, nil
	}
	if len(reply.Rows) != 1 {
		return opReply{}, v, opExpired
	}
	fresh := reply.Rows[0]
	if !sameOperation(row, fresh) || !canOperate(s, kind, fresh, action) {
		return opReply{}, v, opExpired
	}
	now := b.now()
	until := s.limitReview(now.Add(90 * time.Second))
	need := b.approveOp(s, fresh, action)
	v = OpReview{sudo: q.sudo, Verify: need.hello, Confirm: need.confirm, Ticket: randomID(), Kind: kind, Name: row.Name, Target: row.Target, Action: action, Label: opLabels[action], Before: opBefore(kind, fresh), Effect: opEffect(kind, action), Until: until.UnixMilli()}
	if fresh.Caution != "" && action != "allow" {
		v.Effect = opCautions[fresh.Caution] + "。请确认有备用登录方式。" + v.Effect
	}
	if v.sudo && action == "allow" {
		v.Effect = "只允许本次管理员会话管理此对象。远端不会立即变更，每次变更仍需确认。"
	}
	o.plan = &opPlan{v, fresh, managedBinding(s), until}
	return opReply{}, v, nil
}
func sameOperation(a, b opRow) bool {
	return a.Name == b.Name && a.Target == b.Target && a.Binding == b.Binding && a.Version == b.Version && a.State == b.State && a.UID == b.UID && a.Started == b.Started && a.Policy == b.Policy && a.Generation == b.Generation && a.Image == b.Image && a.VerifiedPort == b.VerifiedPort && a.Ports == b.Ports && a.Caution == b.Caution
}

var portPair = regexp.MustCompile(`^[0-9]{1,5}(?:-[0-9]{1,5})?/(?:tcp|udp|sctp):([0-9]{1,5})(?:-([0-9]{1,5}))?$`)
var portMore = regexp.MustCompile(`^\+[1-9][0-9]{0,4}$`)

// The helper compared every published host port with the real SSH listener.
// Check what it reports again. No published port at all is fine.
func dockerPorts(r opRow, port int) bool {
	if port < 1 || port > 65535 || r.VerifiedPort != port || len(r.Ports) > 200 {
		return false
	}
	items := strings.Fields(r.Ports)
	for i, item := range items {
		if i == len(items)-1 && i > 0 && portMore.MatchString(item) {
			break
		}
		m := portPair.FindStringSubmatch(item)
		if m == nil {
			return false
		}
		first, _ := strconv.Atoi(m[1])
		last := first
		if m[2] != "" {
			last, _ = strconv.Atoi(m[2])
		}
		if first < 1 || last < first || last > 65535 || first <= port && port <= last {
			return false
		}
	}
	return true
}
func canOperate(s *managedSession, k string, r opRow, a string) bool {
	if k == "docker" && !dockerPorts(r, s.host.Port) {
		return false
	}
	_, allowed := s.ops.grants[opGrant(s, k, r)]
	allowed = allowed || s.relaxed
	if a == "allow" {
		return !s.relaxed && k != "process" && !allowed && len(r.Actions) > 0 && len(s.ops.grants) < 128
	}
	return (k == "process" || allowed) && slices.Contains(r.Actions, a) && opPermitted(k, r, a) && (k != "process" || s.admin != nil || s.uid == "0" || s.uid == r.UID)
}
func (d *OpsDesk) List(id, token, kind string) (OpList, error) {
	r, _, e := d.begin(id, token, kind, "", "list", "", 0)
	var out OpList
	if e != nil {
		return out, e
	}
	out.Truncated = r.Truncated
	for _, row := range r.Rows {
		out.Rows = append(out.Rows, row.OpItem)
	}
	d.b.mu.Lock()
	defer d.b.mu.Unlock()
	if s := d.current(id, token); s != nil {
		out.Grants = len(s.ops.grants)
	} else {
		return OpList{}, stale
	}
	return out, nil
}
func (d *OpsDesk) Review(id, token, key, action string) (OpReview, error) {
	if remotePreviewActive() {
		return OpReview{}, remoteRestricted
	}
	_, v, e := d.begin(id, token, "", key, "probe", action, 0)
	return v, e
}
func opLogs(raw string) (string, error) {
	if len(raw) > 65536 || !utf8.ValidString(raw) {
		return "", opError("limit")
	}
	lines := strings.Split(raw, "\n")
	if len(lines) > 80 {
		lines = lines[len(lines)-80:]
	}
	for i, line := range lines {
		line = ansiOps.ReplaceAllString(line, "")
		if !opClean(line, 1024) || opSecret.MatchString(line) || strings.ContainsAny(line, "<>") {
			line = "[已隐藏可能敏感、过长或含控制符的内容]"
		}
		lines[i] = line
	}
	return strings.Join(lines, "\n"), nil
}
func (d *OpsDesk) Logs(id, token, key string, minutes int) (string, error) {
	r, _, e := d.begin(id, token, "", key, "logs", "", minutes)
	if e != nil {
		return "", e
	}
	return opLogs(r.Log)
}

// Clipboard gets an allowlisted time/category summary only.
func (d *OpsDesk) Summary(id, token, raw string) (string, error) {
	d.b.mu.Lock()
	defer d.b.mu.Unlock()
	s := d.current(id, token)
	if s == nil || s.ops.kind != "services" && s.ops.kind != "docker" || len(raw) > 65536 {
		return "", stale
	}
	return redact(raw)
}
func (d *OpsDesk) Recent(id, token string) ([]Event, error) {
	b := d.b
	b.mu.Lock()
	defer b.mu.Unlock()
	s := d.current(id, token)
	if s == nil {
		return nil, stale
	}
	var out []Event
	for _, v := range b.data.Events {
		if v.Target == id && strings.HasPrefix(v.Action, "运维 · ") {
			out = append(out, v)
			if len(out) == 16 {
				break
			}
		}
	}
	return out, nil
}
func evaluateOp(k, a string, prior opRow, reply opReply) OpResult {
	unknown := OpResult{Code: "unknown", Message: opUncertain.Error()}
	pending := OpResult{Code: "unverified", Message: "已提交，但状态无法核实。请刷新并查看日志，勿重复提交。"}
	if reply.Error != "" {
		if reply.Result == "unverified" {
			return pending
		}
		if reply.Result == "unknown" && reply.Error == "denied" {
			unknown.Message = "远端工具返回失败，无法排除部分生效。请检查权限与目标状态，未自动重试。"
		}
		if reply.Result != "" || opReasons[reply.Error] == "" {
			return unknown
		}
		return OpResult{Code: "refused", Message: "未执行。" + opError(reply.Error).Error()}
	}
	if reply.Result != "verified" && reply.Result != "failed" && reply.Result != "unverified" {
		return unknown
	}
	if k == "process" {
		if reply.Result == "verified" {
			return OpResult{Code: "verified", Message: "已发送 SIGTERM，原进程已退出。"}
		}
		pending.Message = "信号已发送，尚未确认原进程退出。不会强制结束。"
		return pending
	}
	if len(reply.Rows) != 1 {
		return pending
	}
	after := reply.Rows[0]
	if !validateOpRow(k, &after) || after.Binding != prior.Binding || after.Target != prior.Target || after.Name != prior.Name {
		return pending
	}
	if k == "docker" && (!dockerPorts(after, prior.VerifiedPort) || after.Ports != prior.Ports || after.Caution != prior.Caution) {
		return pending
	}
	pending.After = opBefore(k, after)
	ok := after.State == "running" || after.State == "active"
	if a == "enable" || a == "disable" {
		ok = after.Policy == a+"d"
	} else if a == "stop" {
		ok = after.State == "inactive" || after.State == "exited"
	} else {
		ok = ok && (after.Health == "healthy" || after.Health == "success" || after.Health == "none")
		if ok && a == "reload" && after.Reload != "success" {
			return pending
		}
		if ok && (a == "restart" || a == "start") && prior.Generation == after.Generation {
			return pending
		}
	}
	if reply.Result == "unverified" {
		return pending
	}
	if !ok || reply.Result != "verified" {
		return OpResult{Code: "failed", After: pending.After, Message: "操作已提交，复查未达到预期。请查看状态与日志。"}
	}
	if k == "services" && (a == "start" || a == "restart" || a == "reload") {
		if reply.Initial == nil {
			return pending
		}
		first := *reply.Initial
		if !validateOpRow(k, &first) || first.Target != after.Target || first.Name != after.Name ||
			first.Binding != prior.Binding || first.Generation != after.Generation ||
			first.Generation == strings.Repeat("0", 64) || prior.State == "active" && prior.Generation == strings.Repeat("0", 64) ||
			first.State != "active" || after.State != "active" || first.Health != "success" || after.Health != "success" ||
			a == "reload" && (first.Reload != "success" || first.Generation != prior.Generation) {
			return pending
		}
		return OpResult{Code: "verified", After: pending.After, Message: "两次复查均为同一运行实例。应用业务健康仍需单独确认。"}
	}
	return OpResult{Code: "verified", After: pending.After, Message: "已复查目标状态。应用业务健康仍需单独确认。"}
}

// elevatable lists what the reported state allows, so that the page can offer
// it. The root helper decides again before anything is sent.
func elevatable(kind string, r opRow) []string {
	r.Reason = ""
	var out []string
	for _, action := range []string{"restart", "stop", "start", "reload", "enable", "disable"} {
		if opPermitted(kind, r, action) {
			out = append(out, action)
		}
	}
	return out
}

type OpElevated struct {
	Token   string // the page's new token, empty if administrator mode is off
	Applied bool
	Result  OpResult
}

var opElevated = errors.New("已开启管理员模式，但对象状态已变化或受保护，未执行操作。请刷新后重试。")

// Elevate turns on administrator mode and runs the one action that asked for
// it. The single Windows Hello prompt names the action, object and host, and
// approves both. Balanced mode only.
func (d *OpsDesk) Elevate(id, token, key, action string) (OpElevated, error) {
	var out OpElevated
	if remotePreviewActive() || remoteBuild == "1" {
		return out, adminLocal
	}
	b := d.b
	b.mu.Lock()
	s := d.current(id, token)
	if s == nil || !s.relaxed || s.admin != nil || s.uid == "0" || token == "" || s.reading || b.busy || s.filePlan != nil || s.shell.pending != nil {
		b.mu.Unlock()
		return out, stale
	}
	if !s.hasSudo {
		b.mu.Unlock()
		return out, noSudo
	}
	kind, row := s.ops.kind, s.ops.rows[key]
	if row.Key == "" || !slices.Contains(row.Elevate, action) || opRisk(action) == riskHigh || !d.front() {
		b.mu.Unlock()
		return out, opAccess
	}
	s.ops.plan = nil
	e := b.openAdmin(s, id, token, d.front, d.password, func(context.Context) bool { return true }, "以管理员身份"+opLabels[action]+" "+row.Name)
	if e != nil {
		return out, e
	}
	b.mu.Lock()
	if s.admin != nil && b.managed == s && b.alive() {
		out.Token = s.token
	}
	b.mu.Unlock()
	if out.Token == "" {
		return out, stale
	}
	fresh, _, e := d.begin(id, out.Token, kind, "", "list", "", 0)
	if e != nil {
		return out, e
	}
	next := slices.IndexFunc(fresh.Rows, func(r opRow) bool {
		return r.Target == row.Target && r.Name == row.Name && r.State == row.State && r.Policy == row.Policy && r.Generation == row.Generation && slices.Contains(r.Actions, action)
	})
	if next < 0 {
		return out, opElevated
	}
	_, review, e := d.begin(id, out.Token, "", fresh.Rows[next].Key, "probe", action, 0)
	if e != nil {
		return out, e
	}
	out.Result, e = d.apply(id, out.Token, review.Ticket, true)
	out.Applied = e == nil
	return out, e
}

func (d *OpsDesk) Apply(id, token, ticket string) (OpResult, error) {
	return d.apply(id, token, ticket, false)
}

// named means a Windows Hello prompt that named this exact action was just
// accepted. Only Elevate sets it.
func (d *OpsDesk) apply(id, token, ticket string, named bool) (OpResult, error) {
	if remotePreviewActive() {
		return OpResult{}, remoteRestricted
	}
	b := d.b
	b.mu.Lock()
	s := d.current(id, token)
	if s == nil || s.reading || b.busy || s.ops.plan == nil || s.ops.plan.review.sudo != (s.admin != nil) || s.ops.plan.review.Ticket != ticket || !s.ops.plan.live(b.now()) || !d.front() {
		b.mu.Unlock()
		return OpResult{}, opExpired
	}
	o := &s.ops
	p := o.plan
	o.plan = nil
	r := p.review
	need := b.approveOp(s, p.row, r.Action)
	if named && b.recentHello() {
		need = approval{}
	}
	r.Verify = need.hello
	job := &remoteJob{}
	s.job = job
	serial := o.serial
	ctx, cancel := context.WithCancel(s.operationContext())
	approve, end := context.WithDeadline(ctx, p.until)
	o.cancel = cancel
	b.busy = true
	s.reading = true
	b.mu.Unlock()
	defer func() {
		end()
		cancel()
		b.mu.Lock()
		o.cancel = nil
		s.reading = false
		s.endJob()
		b.busy = false
		b.mu.Unlock()
	}()
	if need.confirm && !d.confirm(approve, s.host.ManagedProfile, r) || approve.Err() != nil || (need.hello && !b.hello(approve)) || approve.Err() != nil {
		return OpResult{}, denied
	}
	b.mu.Lock()
	valid := func() bool {
		return d.current(id, token) == s && o.serial == serial && p.live(b.now()) && p.identity == managedBinding(s) && approve.Err() == nil && canOperate(s, r.Kind, p.row, r.Action) && d.front()
	}
	if !valid() {
		b.mu.Unlock()
		return OpResult{}, opExpired
	}
	label := "运维 · " + opKinds[r.Kind] + " · " + r.Label + " · " + ticket
	if r.Action == "allow" {
		if b.audit(id, label, "本次允许") != nil {
			b.mu.Unlock()
			return OpResult{}, unavailable
		}
		if !valid() {
			b.mu.Unlock()
			return OpResult{}, opExpired
		}
		if o.grants == nil {
			o.grants = make(map[string]time.Time)
		}
		end := b.now().Add(10 * time.Minute)
		message := "此对象已加入允许名单，最长 10 分钟。远端未修改。"
		if r.sudo {
			end = time.Time{}
			message = "本次管理员会话已允许管理此对象。远端未修改。"
		}
		o.grants[opGrant(s, r.Kind, p.row)] = end
		o.rows = nil
		b.mu.Unlock()
		return OpResult{Code: "allowed", ID: ticket, Message: message}, nil
	}
	if b.audit(id, label, "待复核") != nil {
		b.mu.Unlock()
		return OpResult{}, unavailable
	}
	if !valid() {
		b.mu.Unlock()
		return OpResult{}, opExpired
	}
	o.rows = nil
	q := opWire{Kind: r.Kind, Mode: "commit", Action: r.Action, Target: r.Target, Binding: p.row.Binding, Version: p.row.Version, User: s.host.User, UID: s.uid}
	if r.sudo {
		q.sudo = true
		q.UID = "0"
		q.User = "root"
	}
	if r.Kind == "docker" {
		q.SSHPort = s.host.Port
	}
	client := s.client
	b.mu.Unlock()
	op, stop := context.WithTimeout(ctx, 45*time.Second)
	defer stop()
	send, stopSend := withDispatch(op, p.until, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.begins(s, job, valid)
	})
	defer stopSend()
	reply, e := d.run(send, client, q)
	b.mu.Lock()
	defer b.mu.Unlock()
	if (d.current(id, token) != s && !b.settled(s, job)) || serial != o.serial {
		return OpResult{}, opUncertain
	}
	result := evaluateOp(r.Kind, r.Action, p.row, reply)
	if e == opExpired {
		result = OpResult{Code: "refused", Message: "批准已失效或通道未就绪，未发送操作。请重新预览。"}
	} else if e != nil || op.Err() != nil {
		result = OpResult{Code: "unknown", Message: opUncertain.Error()}
	}
	result.ID = ticket
	outcome := map[string]string{"verified": "已核实", "unverified": "已提交待复核", "failed": "复查未达预期", "unknown": "结果未知", "refused": "未执行"}[result.Code]
	if b.audit(id, label, outcome) != nil {
		return OpResult{}, opUncertain
	}
	return result, nil
}
