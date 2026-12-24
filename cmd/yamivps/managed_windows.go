package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Ymakercc/YamiVPS/internal/monitoring"
	route "github.com/Ymakercc/YamiVPS/internal/ssh"
	"golang.org/x/crypto/ssh"
)

// This is the complete WebView input schema. Privilege, trust, authentication
// material and expiration are never accepted as profile fields.
type ManagedProfile struct {
	ID, Name, Group, Address, User, Method, Identity string
	Port, ProxyPort                                  int
	SOCKS                                            bool
}
type managedRecord struct {
	ManagedProfile
	Pin string
}

func (p ManagedProfile) target() Profile {
	return Profile{Address: p.Address, Port: p.Port, SOCKS: p.SOCKS, ProxyPort: p.ProxyPort}
}
func (p ManagedProfile) valid() bool {
	normalized, e := normalizeEndpoint(p.target())
	return e == nil && normalized.Address == p.Address && idPattern.MatchString(p.ID) && clean(p.Name) && p.Name != "" && clean(p.Group) && namePattern.MatchString(p.User) &&
		((p.Method == "password" && p.Identity == "") || (p.Method == "agent" && keyPattern.MatchString(p.Identity)))
}
func (p ManagedProfile) summary() string {
	method := "单次密码"
	if p.Method == "agent" {
		method = "Agent  " + p.Identity
	}
	return fmt.Sprintf("%s@%s\r\n%s    /    %s", p.User, net.JoinHostPort(p.Address, strconv.Itoa(p.Port)), p.target().routeName(), method)
}
func validManaged(records []managedRecord) bool {
	seen := make(map[string]bool)
	if len(records) > 200 {
		return false
	}
	for _, h := range records {
		if !h.valid() || seen[h.ID] {
			return false
		}
		seen[h.ID] = true
		if h.Pin != "" {
			k, _, _, _, e := ssh.ParseAuthorizedKey([]byte(h.Pin))
			if e != nil || k.Type() != ssh.KeyAlgoED25519 || strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))) != h.Pin {
				return false
			}
		}
	}
	return true
}

type managedSession struct {
	monitor              hostMonitor
	relaxed              bool // balanced rules, fixed for this session's lifetime
	recovering           bool // the transport dropped and is being restored
	lost, slow           int  // terminals ended by a drop, consecutive slow reads
	job                  *remoteJob
	hasSudo              bool
	admin                *adminGrant
	ops                  opState
	shell                shellState
	uid                  string
	filePlan             *pendingFile
	fileProgress         *atomic.Int64
	fileCancel           context.CancelFunc
	fileSerial           uint64
	id, token, instance  string
	epoch                uint64
	ctx                  context.Context
	cancel               context.CancelFunc
	host                 managedRecord
	started, until, last time.Time
	client               *ssh.Client
	stage                string
	reading              bool
	counters             monitoring.Counters
}

func (b *Backend) endManaged() {
	b.endFront()
	for id := range b.parked {
		b.endParked(id)
	}
}
func (b *Backend) endFront() {
	if s := b.managed; s != nil {
		b.endMonitor(s)
		s.ops.clear()
		s.dropAdmin()
		s.shell.shutdown()
		s.forgetFile()
		b.managed = nil
		s.cancel() // managedLogin closes even a blocked SSH socket on cancellation.
	}
}

// A zero deadline is reserved for ordinary workspace-bound connections.
func (s *managedSession) deadline() int64 {
	if s.until.IsZero() {
		return 0
	}
	return s.until.UnixMilli()
}
func (s *managedSession) expired(now time.Time) bool {
	if now.UnixMilli() < s.last.UnixMilli() {
		return true
	}
	if s.until.IsZero() {
		return s.host.User == "" || s.host.User == "root"
	}
	return !now.Before(s.until) || now.UnixMilli() >= s.until.UnixMilli()
}
func (s *managedSession) expirePrivileges(now time.Time) {
	if g := s.admin; g != nil && g.ctx.Err() != nil {
		s.dropAdmin()
	}
	s.shell.expire(now)
	for key, end := range s.ops.grants {
		if end.IsZero() && s.admin != nil {
			continue
		}
		if !now.Before(end) || now.UnixMilli() >= end.UnixMilli() {
			delete(s.ops.grants, key)
		}
	}
}
func (b *Backend) checkManaged(now time.Time) {
	for id, s := range b.parked {
		s.expirePrivileges(now)
		if s.epoch != b.epoch || s.ctx.Err() != nil || b.isolated[id] || s.expired(now) {
			b.endParked(id)
		} else {
			s.last = now
		}
	}
	if s := b.managed; s != nil {
		if s.ops.plan != nil && !s.ops.plan.live(now) {
			s.ops.plan = nil
		}
		if s.filePlan != nil && !s.filePlan.live(now) {
			s.discardPlan()
		}
		s.expirePrivileges(now)
		if s.epoch != b.epoch || b.isolated[s.id] || b.active != "" || s.ctx.Err() != nil || s.expired(now) {
			b.endFront()
		} else {
			s.last = now
		}
	}
}
func (b *Backend) managedIndex(id string) int {
	return slices.IndexFunc(b.data.Managed, func(h managedRecord) bool { return h.ID == id })
}

type Management struct {
	approveAdmin func(context.Context, ManagedProfile) bool
	sudoPassword func(context.Context, ManagedProfile) ([]byte, error)
	b            *Backend
	collect      func(*managedSession, *ssh.Client) // feeds history and alerts
	front        func() bool
	confirm      func(context.Context, ManagedProfile, string, bool) bool
	loginHooks
}
type ManagedItem struct {
	ManagedProfile
	Fingerprint string
	Blocked     bool
	Imported    bool // a backup recorded its host key, not yet compared
}
type ManagedStatus struct {
	Sessions      []ManagedTab
	Hosts         []ManagedItem
	Active, Token string
	Until         int64
	Stage         string
	RemoteUntil   int64
	Pending       bool
}

func (m *Management) Status() (ManagedStatus, error) {
	b := m.b
	b.mu.Lock()
	defer b.mu.Unlock()
	v := ManagedStatus{RemoteUntil: remoteDeadline()}
	if !b.alive() {
		return v, locked
	}
	for _, h := range b.data.Managed {
		v.Hosts = append(v.Hosts, ManagedItem{h.ManagedProfile, fingerprint(h.Pin), b.isolated[h.ID], b.data.Expected[h.ID] != ""})
	}
	for _, h := range v.Hosts {
		s := b.parked[h.ID]
		if b.managed != nil && b.managed.id == h.ID {
			s = b.managed
		}
		if s != nil && (s.client != nil || s.recovering) {
			v.Sessions = append(v.Sessions, ManagedTab{Relaxed: s.relaxed, Recovering: s.recovering, Settling: s.job != nil && s.job.detached, Lost: s.lost, Terminals: len(s.shell.panes), ID: s.id, Instance: s.instance, Until: s.deadline(), Admin: s.admin != nil, HasSudo: s.hasSudo, AdminLocalOnly: remoteBuild == "1" || remotePreviewActive()})
		}
	}
	if s := b.managed; s != nil {
		v.Active = s.id
		v.Until = s.deadline()
		v.Stage = s.stage
		v.Pending = s.client == nil && !s.recovering
		if !v.Pending {
			v.Token = s.token
		}
	}
	return v, nil
}
func (m *Management) Save(p ManagedProfile) (string, error) {
	b := m.b
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return "", locked
	}
	if b.busy || b.active != "" {
		return "", stale
	}
	target, e := normalizeEndpoint(p.target())
	if e != nil {
		return "", e
	}
	p.Address = target.Address
	if p.Name == "" {
		p.Name = p.Address
	}
	old := p.ID
	i := b.managedIndex(old)
	if old != "" && i < 0 {
		return "", stale
	}
	// Only labels can change below, so an edited profile keeps its identity,
	// pin and local records. Everything else needs a new profile.
	if old == "" {
		p.ID = randomID()
	}
	if !p.valid() {
		return "", errors.New("请检查名称、账户、端口与认证方式。高权限账户只接受小写 root")
	}
	for _, h := range b.data.Managed {
		if h.ID != old && h.Address == p.Address && h.Port == p.Port && h.User == p.User && h.Method == p.Method && h.Identity == p.Identity && h.target().sameRoute(p.target()) {
			return "", errors.New("同一目标和身份已有档案，请从左侧选择")
		}
	}
	if i < 0 && len(b.data.Managed) >= 200 {
		return "", errors.New("最多保留 200 份管理档案")
	}
	if i >= 0 && b.managedOpen(old) {
		return "", stale
	}
	h := managedRecord{ManagedProfile: p}
	if i >= 0 {
		prior := b.data.Managed[i]
		// Never silently erase a pin by editing an account, method or proxy.
		if prior.Address != p.Address || prior.Port != p.Port {
			return "", errors.New("地址或端口变化请新建档案，原指纹已保留")
		}
		if prior.User != p.User || prior.Method != p.Method || prior.Identity != p.Identity || !p.target().sameRoute(prior.target()) {
			return "", errors.New("身份或路径变化请新建独立档案")
		}
		h.Pin = prior.Pin
		b.data.Managed[i] = h
	} else {
		b.data.Managed = append(b.data.Managed, h)
	}
	if i < 0 {
		b.syncSeries()
	}
	if e = b.audit(p.ID, "管理档案", "仅保存配置"); e == nil && i < 0 && b.data.Performance.Days > 0 {
		b.startHistory() // also retains the new series
	}
	return p.ID, e
}
func (m *Management) Remove(id string) error {
	b := m.b
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return locked
	}
	i := b.managedIndex(id)
	if i < 0 || b.busy || b.active != "" {
		return stale
	}
	if b.managedOpen(id) {
		return stale
	}
	old := b.data.Managed[i]
	if old.Pin != "" {
		epoch := b.epoch
		b.busy = true
		ctx, cancel := context.WithTimeout(b.ctx, 80*time.Second)
		b.mu.Unlock()
		ok := b.hello(ctx) && ctx.Err() == nil
		cancel()
		b.mu.Lock()
		b.busy = false
		if !ok || !b.alive() || epoch != b.epoch || b.managedIndex(id) != i || b.data.Managed[i] != old {
			return denied
		}
	}
	b.data.Managed = slices.Delete(b.data.Managed, i, i+1)
	delete(b.data.Expected, id)
	b.forgetSeries(id)
	b.forgetAlerts(id)
	if e := b.audit(id, "移除管理档案", "已移除"); e != nil {
		return e
	}
	if b.data.Performance.File != "" {
		b.startHistory()
	}
	return nil
}
func (m *Management) Disconnect() {
	b := m.b
	b.mu.Lock()
	defer b.mu.Unlock()
	for s := range b.openSessions() {
		s.monitor.byUser = true
	}
	b.endManaged()
}
func (m *Management) Connect(id string, allowRoot bool) error {
	b := m.b
	b.mu.Lock()
	if !b.alive() {
		b.mu.Unlock()
		return locked
	}
	i := b.managedIndex(id)
	if i < 0 || b.busy || b.active != "" || b.managed != nil || b.parked[id] != nil || len(b.parked) >= maxManaged || b.isolated[id] {
		b.mu.Unlock()
		return stale
	}
	h := b.data.Managed[i]
	if !h.valid() || (h.User == "root") != allowRoot {
		b.mu.Unlock()
		return denied
	}
	now := b.now()
	if remotePreviewActive() && (allowRoot || h.Method != "agent") {
		b.mu.Unlock()
		return remoteRestricted
	}
	// No new trust from the renderer. Pin, principal, identity and route come
	// from the same immutable saved record, rechecked before and after SSH.
	quick := h.Pin != "" && h.Method == "agent" && h.User != "root"
	relaxed := b.balanced() && h.User != "root"
	// A pinned password host needs only the password window itself.
	known := relaxed && h.Pin != "" && h.Method == "password"
	if (quick || known) && (m.front == nil || !m.front()) {
		b.mu.Unlock()
		return errFocus
	}
	var ctx context.Context
	var cancel context.CancelFunc
	var until time.Time
	if allowRoot {
		ctx, cancel = context.WithTimeout(b.ctx, 10*time.Minute)
		until = now.Add(10 * time.Minute)
	} else {
		ctx, cancel = context.WithCancel(b.ctx)
	}
	// Bound login (including the Agent pipe) independently of session lifetime.
	loginLimit := time.AfterFunc(4*time.Minute, cancel)
	defer loginLimit.Stop()
	s := &managedSession{relaxed: relaxed, id: id, instance: randomID(), token: randomID(), epoch: b.epoch, ctx: ctx, cancel: cancel, host: h, started: now, last: now, until: until, stage: "probe"}
	b.managed = s
	b.busy = true
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.busy = false
		if b.managed == s && s.client == nil {
			b.endFront()
		}
	}()
	valid := func() bool {
		return b.alive() && b.managed == s && ctx.Err() == nil && !b.isolated[id] && b.managedIndex(id) == i && b.data.Managed[i] == h
	}
	stage := func(value string) bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		if !valid() {
			return false
		}
		s.stage = value
		return true
	}
	conflict := func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.running() && b.managed == s {
			b.quarantine(saved{Profile: h.target()})
			_ = b.audit(id, "管理主机指纹冲突", "阻断")
		}
	}
	// A separate look at the fingerprint is only needed when someone has to
	// compare it. Otherwise the login checks the live key against the saved one
	// itself, before any user name, password or signature leaves this computer.
	pin := h.Pin
	if !relaxed || !quick && !known {
		var e error
		if pin, e = candidate(ctx, saved{Profile: h.target()}); e != nil {
			return e
		}
	}
	b.mu.Lock()
	if !b.alive() || b.managed != s {
		b.mu.Unlock()
		return stale
	}
	if prior, bad := b.conflictingHost(h.target(), pin); bad {
		b.quarantine(prior)
		_ = b.audit(id, "管理主机指纹冲突", "阻断")
		b.mu.Unlock()
		return route.ErrHost
	}
	matches := false
	if want := b.data.Expected[id]; h.Pin == "" && want != "" {
		if want != pin {
			b.quarantine(saved{Profile: h.target()})
			_ = b.audit(id, "与备份中的主机指纹不同", "阻断")
			b.mu.Unlock()
			return route.ErrHost
		}
		matches = true
	}
	s.host.Pin = pin // evidence for concurrent probes, not persisted trust
	b.mu.Unlock()
	// Full fingerprint comparison is native, never a value copied by the bridge.
	approval, finish := context.WithTimeout(ctx, 90*time.Second)
	defer finish()
	if matches {
		approval = context.WithValue(approval, recordedKey{}, true)
	}
	outcome := "本人已确认"
	if quick || known {
		if pin != h.Pin || !m.front() {
			return errFocus
		}
		outcome = "已解锁工作区 · 已核验密钥主机"
		if known {
			outcome = "已解锁工作区 · 已核验主机"
		}
	} else {
		if !stage("target") {
			return stale
		}
		if !m.confirm(approval, h.ManagedProfile, fingerprint(pin), h.Pin == "" && !matches) || approval.Err() != nil {
			return errors.New("主机确认已取消、超时或指纹不符。远程操作请使用临时远程测试版。")
		}
		if !stage("hello") {
			return stale
		}
		if !b.hello(approval) || approval.Err() != nil {
			return denied
		}
	}
	b.mu.Lock()
	if !valid() || approval.Err() != nil {
		b.mu.Unlock()
		return stale
	}
	role := "普通账户"
	if allowRoot {
		role = "root"
	}
	e := b.audit(id, "管理登录 · "+role, outcome)
	b.mu.Unlock()
	if e != nil {
		return e
	}
	if !stage("login") || approval.Err() != nil {
		return stale
	}
	hooks := m.loginHooks
	if quick {
		hooks.authorizeSign = func() bool {
			b.mu.Lock()
			defer b.mu.Unlock()
			return valid() && m.front()
		}
	} else if h.Method == "password" {
		hooks.password = func(c context.Context, p ManagedProfile) ([]byte, error) {
			if !stage("password") {
				return nil, stale
			}
			value, err := m.password(c, p)
			stage("login")
			return value, err
		}
	}
	var uid string
	var hasSudo bool
	hooks.detectSudo = func() { hasSudo = true }
	hooks.setUID = func(id string) { uid = id }
	client, e := managedLogin(ctx, h.ManagedProfile, pin, hooks, conflict)
	b.mu.Lock()
	defer b.mu.Unlock()
	if e != nil {
		if b.alive() && b.managed == s {
			_ = b.audit(id, "管理登录", "未建立会话")
		}
		return e
	}
	if !loginLimit.Stop() || !valid() {
		return stale
	}
	if quick && !m.front() {
		return errFocus
	}
	if prior, bad := b.conflictingHost(h.target(), pin); bad {
		b.quarantine(prior)
		return route.ErrHost
	}
	b.data.Managed[i].Pin = pin
	delete(b.data.Expected, id)
	b.adoptFileRecords(b.data.Managed[i], uid)
	if e = b.audit(id, "管理登录", "身份已核对"); e != nil {
		return e
	}
	s.uid = uid
	s.hasSudo = hasSudo && uid != "0"
	s.stage = ""
	s.client = client
	m.watch(s, client, b.data.Settings.Heartbeat)
	return nil
}
