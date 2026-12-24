package main

import (
	"context"
	"errors"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/crypto/ssh"

	"github.com/Ymakercc/YamiVPS/internal/app"
	sshclient "github.com/Ymakercc/YamiVPS/internal/ssh"
	"github.com/Ymakercc/YamiVPS/internal/storage"
	"github.com/Ymakercc/YamiVPS/internal/terminal"
)

var (
	locked      = errors.New("工作区已锁定，请重新验证")
	stale       = errors.New("目标或会话已变化，操作已取消")
	unavailable = errors.New("无法打开本地加密档案。请关闭其他实例并检查当前 Windows 账户和数据文件。原档案已保留")
	denied      = errors.New("验证已取消或不可用，权限保持不变")
	rootAccount = errors.New("不能使用 root。请改用独立普通账户和密钥，或同时清空管理账户与公钥指纹")
	invalid     = errors.New("请检查名称、地址、端口、普通账户和 SSH 公钥指纹")
	idPattern   = regexp.MustCompile("^[a-f0-9]{32}$")
	namePattern = regexp.MustCompile("^[a-z_][a-z0-9_-]{0,31}$")
	dnsLabel    = regexp.MustCompile("^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$")
	keyPattern  = regexp.MustCompile("^SHA256:[A-Za-z0-9+/]{43}$")
)

func clean(s string) bool {
	return len(s) <= 96 && strings.TrimSpace(s) == s && !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}
func (p Profile) hasRootAccount() bool {
	return p.User == "root" || p.FilesUser == "root" || p.Admin == "root"
}

func (p Profile) canManage() bool {
	return namePattern.MatchString(p.Admin) && !p.hasRootAccount()
}

func normalize(p Profile) (Profile, error) {
	if p.hasRootAccount() {
		return p, rootAccount
	}
	return normalizeStored(p)
}

// Legacy management bindings may be retained for backup and independent
// read-only access. This check alone never authorizes a management operation.
func normalizeStored(p Profile) (Profile, error) {
	if !p.endpoint().Valid() {
		return p, sshclient.ErrInvalidRoute
	}
	if !clean(p.Name) || p.Name == "" || !clean(p.Group) || p.Port < 1 || p.Port > 65535 || !namePattern.MatchString(p.User) || p.User == "root" || !keyPattern.MatchString(p.Identity) {
		return p, invalid
	}
	if p.FilesUser != "" || p.FilesKey != "" {
		if !namePattern.MatchString(p.FilesUser) || p.FilesUser == "root" || p.FilesUser == p.User || p.FilesUser == p.Admin || !keyPattern.MatchString(p.FilesKey) || p.FilesKey == p.Identity || p.FilesKey == p.AdminKey {
			return p, errors.New("独立文件账户与密钥须成对填写，且不能与其他身份共用")
		}
	}
	if p.Admin != "" || p.AdminKey != "" {
		if !namePattern.MatchString(p.Admin) || p.Admin == p.User || !keyPattern.MatchString(p.AdminKey) || p.AdminKey == p.Identity {
			return p, errors.New("管理账户与公钥都须独立，未使用时请同时留空")
		}
	}
	if !validAccess(p.ServiceAccess, false) || !validAccess(p.ContainerAccess, true) {
		return p, errors.New("请检查授权名单。服务需带 .service，多个名称用英文逗号分隔，不能包含关键服务")
	}
	if p.ID != "" && !idPattern.MatchString(p.ID) {
		return p, invalid
	}
	return normalizeEndpoint(p)
}
func normalizeEndpoint(p Profile) (Profile, error) {
	if !p.endpoint().Valid() {
		return p, sshclient.ErrInvalidRoute
	}
	if p.Port < 1 || p.Port > 65535 || p.Address == "" {
		return p, invalid
	}
	if ip, e := netip.ParseAddr(p.Address); e == nil {
		if ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() {
			return p, invalid
		}
		p.Address = ip.Unmap().String()
	} else {
		if len(p.Address) > 253 || !strings.ContainsAny(p.Address, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") {
			return p, invalid
		}
		for _, x := range strings.Split(p.Address, ".") {
			if !dnsLabel.MatchString(x) {
				return p, invalid
			}
		}
		p.Address = strings.ToLower(p.Address)
	}
	return p, nil
}

type State struct {
	Due        DueSummary
	AlertCount int
	Settings   Preferences
	Favorites  []string
	Commands   map[string]string
	Shortcuts  []Shortcut
	Transfers  []TransferInfo
	Changes    []Record
	Locked     bool
	Held       bool `json:",omitempty"` // screen lock: connections and monitoring continue
	Hosts      []Profile
	Trust      map[string]string
	Current    string
	Tabs       map[string]Summary
	History    []Event
}
type Summary struct {
	Failure, LastIssue      string
	Token                   string
	Status                  string
	Message                 string
	Next                    int64
	RetryNumber, RetryLimit int
	SlowRetry               bool
	Recovery                RecoveryInfo
	Until                   int64
	Samples                 []Sample
	Watching                bool
	Progress                string
}
type tab struct {
	inspection          *inspectionGrant
	engine              engine
	watching            bool
	watchVersion        uint64
	autoCancel          context.CancelFunc
	checkStatus         string
	due                 time.Time
	extended            bool
	connection          uint64
	probeCancel         context.CancelFunc
	probeAt, measuredAt time.Time
	latency             int64
	Summary
	saved
	ctx              context.Context
	stop             context.CancelFunc
	terminal         *terminal.Session
	secondary        *terminal.Session
	pending          bool
	cancelRead       context.CancelFunc
	cancelOpening    context.CancelFunc
	terminalDeadline time.Time
	ticket           *app.Ticket[proposal]
	cancelJob        context.CancelFunc
	boot, pane       string
}
type reconnectTarget struct{ ID, Signature, Boot string }
type Backend struct {
	// Screen lock (balanced mode). The vault stays open for monitoring and
	// existing connections, but alive() refuses every request from the page.
	screen         bool
	lockSerial     uint64
	helloAt        time.Time
	unlocking      bool
	cancelUnlock   context.CancelFunc
	cancelPrompt   context.CancelFunc
	managed        *managedSession
	parked         map[string]*managedSession
	migration      *migrationTicket
	portable       portableHooks
	pendingImport  *portableTicket
	hist           historySession
	histIO         sync.Mutex
	histLockedAt   int64
	histLocked     map[string]string
	billing        billingSession
	alerts         alertStore
	nextConnection uint64
	isolated       map[string]bool
	conflicts      map[string]uint64
	probes         int
	checking       bool
	reviewAgent    bool
	agentVersion   uint64
	resume         []reconnectTarget
	lastHost       string
	mu             sync.Mutex
	dir            string
	data           *vault
	ctx            context.Context
	cancel         context.CancelFunc
	epoch          uint64
	last           time.Time
	busy           bool
	active         string
	tabs           map[string]*tab
	verify         func(context.Context) bool
	onLock         func()
	now            func() time.Time
	ui             context.Context
}

func (t *tab) stopRead() {
	if t.cancelRead != nil {
		t.cancelRead()
		t.cancelRead = nil
	}
}
func (b *Backend) revoke(t *tab) {
	if t.cancelOpening != nil {
		t.cancelOpening()
		t.cancelOpening = nil
	}
	t.stopRead()
	t.terminalDeadline = time.Time{}
	t.clearInspection()
	t.cancelProbe()
	t.cancelWork()
	if t.terminal != nil {
		t.terminal.Close()
		t.terminal = nil
	}
	if t.secondary != nil {
		t.secondary.Close()
		t.secondary = nil
	}
	t.Until = 0
}
func (b *Backend) lock() {
	b.lockSerial++
	b.screen = false
	b.helloAt = time.Time{}
	if b.cancelUnlock != nil {
		b.cancelUnlock()
	}
	watched := make([]string, 0, 1+len(b.parked))
	for s := range b.openSessions() {
		if s.monitor.seen {
			watched = append(watched, s.id)
		}
	}
	b.endManaged()
	b.migration = nil
	b.pendingImport = nil
	if b.data != nil {
		for id := range b.tabs {
			watched = append(watched, id)
		}
		b.histLockedAt = b.now().UnixMilli()
		b.histLocked = map[string]string{}
		for _, id := range watched {
			if stream := b.data.Performance.Streams[id]; stream != "" {
				b.histLocked[id] = stream
			}
		}
	}
	b.stopHistory()
	b.billing = billingSession{}
	b.alerts = alertStore{}
	b.epoch++
	if b.cancel != nil {
		b.cancel()
	}
	if b.data != nil {
		b.lastHost = b.active
		b.resume = nil
		for _, t := range b.tabs {
			if t.Status == "在线" && t.boot != "" {
				b.resume = append(b.resume, reconnectTarget{t.ID, binding(t.saved), t.boot})
			}
		}
	}
	for _, t := range b.tabs {
		b.revoke(t)
		t.stop()
	}
	b.active = ""
	b.tabs = nil
	b.isolated = nil
	b.conflicts = nil
	if b.data != nil {
		b.data.close()
		b.data = nil
	}
	if b.onLock != nil {
		go b.onLock()
	}
}
func (b *Backend) Lock() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lock()
}

// LockScreen is the ordinary lock button. Strict mode still ends everything.
func (b *Backend) LockScreen() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.lockScreen()
}

// Drop every grant and preview, keep transports. An operation that was already
// sent may finish on its own, but its administrator grant ends with it.
func (b *Backend) lockScreen() {
	if b.data == nil || b.screen {
		return
	}
	if !b.balanced() {
		b.lock()
		return
	}
	b.screen = true
	b.lockSerial++
	b.helloAt = time.Time{}
	b.migration = nil
	b.pendingImport = nil
	if b.cancelPrompt != nil {
		b.cancelPrompt()
	}
	if s := b.managed; s != nil {
		if s.client == nil && !s.recovering {
			b.endFront() // an unfinished login never completes behind the lock
		} else {
			s.suspend()
		}
	}
	for _, s := range b.parked {
		s.suspend()
		s.token = ""
	}
	for _, t := range b.tabs {
		b.revoke(t)
		t.Token = randomID()
		t.Watching = false
		t.pending = false
	}
	if b.onLock != nil {
		go b.onLock()
	}
	// Failing to record this event escalates to a full lock.
	_ = b.audit("", "锁定界面", "连接与监控继续")
}

// alive gates every request from the page. running is only for background
// work that must continue behind a screen lock.
func (b *Backend) alive() bool { return b.running() && !b.screen }
func (b *Backend) running() bool {
	if b.data == nil {
		return false
	}
	now := b.now()
	b.checkManaged(now)
	if !b.screen && app.IdleExpired(b.last, now, b.data.Settings.Idle) {
		b.lockScreen()
		if b.data == nil {
			return false
		}
	}
	for id, e := range b.monitored() {
		if last := e.last; !last.IsZero() && now.Sub(last) > 10*time.Second {
			b.rules(id, e, now).gap("基础采样过期")
		}
	}
	for _, t := range b.tabs {
		if t.ticket != nil && t.ticket.Expired(now) {
			t.cancelWork()
		}
		if t.Until > 0 && (now.UnixMilli() >= t.Until || (!t.terminalDeadline.IsZero() && !now.Before(t.terminalDeadline))) {
			b.revoke(t)
		}
	}
	return true
}
func (b *Backend) Touch() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.touch(foreground())
}
func (b *Backend) touch(active bool) {
	if b.alive() && active {
		b.last = b.now()
	}
}
func (b *Backend) Unlock() error {
	b.mu.Lock()
	if b.alive() {
		b.mu.Unlock()
		return nil
	}
	if b.data != nil && b.screen {
		return b.unlockScreen()
	}
	if b.busy {
		b.mu.Unlock()
		return denied
	}
	b.busy = true
	n := b.epoch
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Second)
	b.cancel = cancel
	b.mu.Unlock()
	ok := b.verify(ctx)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.busy = false
	valid := ok && b.epoch == n && ctx.Err() == nil
	cancel()
	if !valid {
		return denied
	}
	v, e := openVault(b.dir)
	if errors.Is(e, storage.ErrPermissions) {
		return storage.ErrPermissions
	}
	if e != nil {
		return unavailable
	}
	b.ctx, b.cancel = context.WithCancel(context.Background())
	b.data = v
	b.last = b.now()
	b.helloAt = b.now()
	b.tabs = make(map[string]*tab)
	if b.data.Performance.valid() {
		b.syncSeries() // management profiles saved before they had a history
	}
	if e := b.audit("", "解锁", "通过"); e != nil {
		return e
	}
	b.refreshBills(b.now(), true)
	if b.data == nil {
		return unavailable
	}
	if b.data.Performance.valid() {
		b.startHistory()
		for id, s := range b.histLocked {
			if b.data.Performance.Streams[id] == s {
				t := b.track(id)
				t.at = b.histLockedAt
				t.state = hLocked
				b.recordHistory(id, hStopped, b.now().UnixMilli(), Sample{})
			}
		}
	} else {
		b.hist.problem = historyBroken
		b.hist.token = randomID()
	}
	b.histLocked = nil
	resume, last := b.resume, b.lastHost
	b.resume = nil
	b.lastHost = ""
	for _, r := range resume {
		if i := b.index(r.ID); i >= 0 && binding(b.data.Hosts[i]) == r.Signature {
			if err := b.connect(r.ID, r.Boot); err != nil {
				return err
			}
		}
	}
	if b.tabs[last] != nil || last == "" {
		b.selectTab(last)
	}
	return nil
}

// Called with b.mu held; releases it. A long transfer keeps b.busy set, and
// that must not stop its owner from returning.
func (b *Backend) unlockScreen() error {
	if b.unlocking {
		b.mu.Unlock()
		return denied
	}
	b.unlocking = true
	vault, serial := b.data, b.lockSerial
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Second)
	b.cancelUnlock = cancel
	b.mu.Unlock()
	ok := b.verify(ctx)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.unlocking = false
	b.cancelUnlock = nil
	valid := ok && ctx.Err() == nil && b.data == vault && b.screen && b.lockSerial == serial
	cancel()
	if !valid {
		return denied
	}
	b.screen = false
	b.last = b.now()
	b.helloAt = b.last
	return b.audit("", "解锁", "通过")
}
func (b *Backend) audit(id, what, outcome string) error {
	d := b.data.book
	stamp := b.now()
	events := []Event{{stamp.UnixMilli(), id, what, outcome}}
	for _, a := range d.Events {
		if a.At > stamp.Add(-time.Duration(d.Settings.HistoryDays)*24*time.Hour).UnixMilli() && len(events) < 500 {
			events = append(events, a)
		}
	}
	d.Events = events
	if len(d.FileRecords) > 0 {
		cutoff := stamp.Add(-time.Duration(d.Settings.HistoryDays) * 24 * time.Hour).UnixMilli()
		kept := make([]fileReceipt, 0, len(d.FileRecords))
		for _, r := range d.FileRecords {
			if r.At > cutoff && len(kept) < 128 {
				kept = append(kept, r)
			}
		}
		d.FileRecords = kept
	}
	if b.data.save(d) != nil {
		b.lock()
		return unavailable
	}
	return nil
}
func fingerprint(pin string) string {
	k, _, _, _, e := ssh.ParseAuthorizedKey([]byte(pin))
	if e != nil {
		return ""
	}
	return ssh.FingerprintSHA256(k)
}
func (b *Backend) State() State { return b.snapshot(false) }

// Used on desktop transitions. Inactive sessions never need full curves here.
func (b *Backend) DesktopState() State { return b.snapshot(true) }
func (b *Backend) snapshot(light bool) State {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return State{Locked: true, Held: b.screen}
	}
	s := State{Due: b.billing.summary, AlertCount: b.alertCount(), Settings: b.data.Settings, Changes: slices.Clone(b.data.Changes), Shortcuts: slices.Clone(b.data.Shortcuts), Favorites: slices.Clone(b.data.Favorites), Commands: queries, Current: b.active, Trust: map[string]string{}, Tabs: map[string]Summary{}, History: slices.Clone(b.data.Events)}
	for i := range s.Changes {
		r := &s.Changes[i]
		if n := b.index(r.Host); n < 0 || binding(b.data.Hosts[n]) != r.Signature {
			r.WrittenRevision = ""
		}
		r.Signature, r.Before, r.BackupHash, r.WrittenHash = "", "", "", ""
	}
	for _, job := range b.data.Transfers {
		if i := b.index(job.Host); i >= 0 && binding(b.data.Hosts[i]) == job.Signature {
			s.Transfers = append(s.Transfers, job.info())
		}
	}
	for _, h := range b.data.Hosts {
		s.Hosts = append(s.Hosts, h.Profile)
		s.Trust[h.ID] = fingerprint(h.Pin)
	}
	for id, t := range b.tabs {
		v := t.Summary
		v.Samples = nil
		if !light || id == b.active {
			v.Samples = slices.Clone(t.Samples)
		}
		s.Tabs[id] = v
	}
	return s
}
func (b *Backend) FavoriteCommand(key string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return locked
	}
	if _, ok := queries[key]; !ok {
		return denied
	}
	f := b.data.Favorites
	if i := slices.Index(f, key); i < 0 {
		b.data.Favorites = append(f, key)
	} else {
		b.data.Favorites = slices.Delete(f, i, i+1)
	}
	return b.audit("", "更新命令收藏", "完成")
}
func (b *Backend) index(id string) int {
	return slices.IndexFunc(b.data.Hosts, func(x saved) bool { return x.ID == id })
}
func (b *Backend) Save(p Profile) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return "", locked
	}
	p, e := normalize(p)
	if e != nil {
		return "", e
	}
	h := saved{Profile: p}
	changedSeries := p.ID == ""
	var newKeys []string
	for _, key := range []string{p.Identity, p.AdminKey, p.FilesKey} {
		if key != "" && !b.data.hasKey(key) {
			newKeys = append(newKeys, key)
		}
	}
	if p.ID == "" {
		if len(b.data.Hosts) >= 200 {
			return "", errors.New("档案数量已达上限")
		}
		h.ID = randomID()
		b.data.Hosts = append(b.data.Hosts, h)
	} else {
		i := b.index(p.ID)
		if i < 0 {
			return "", stale
		}
		old := b.data.Hosts[i]
		if old.Address != p.Address || old.Port != p.Port || old.Admin != p.Admin || old.AdminKey != p.AdminKey {
			// A new host or terminal principal must opt into its own write allowlists.
			h.ServiceAccess, h.ContainerAccess = "", ""
		}
		if old.Address == p.Address && old.Port == p.Port {
			h.Pin = old.Pin
		}
		if !old.sameRoute(p) || old.Address != p.Address || old.Port != p.Port || old.User != p.User || old.Identity != p.Identity || old.FilesUser != p.FilesUser || old.FilesKey != p.FilesKey || old.Admin != p.Admin || old.AdminKey != p.AdminKey || old.ServiceAccess != p.ServiceAccess || old.ContainerAccess != p.ContainerAccess {
			b.drop(p.ID)
			if binding(old) != binding(h) {
				changedSeries = true
				b.forgetSeries(p.ID)
				delete(b.data.Inspections, p.ID)
				b.forgetAlerts(p.ID)
			}
			if old.Address != p.Address || old.Port != p.Port {
				b.invalidateTrustCheck(p.ID)
				delete(b.isolated, p.ID)
				if r, ok := b.data.Bills[p.ID]; ok {
					r.Review = true
					b.data.Bills[p.ID] = r
				}
			}
		}
		b.data.Hosts[i] = h
	}
	for _, key := range newKeys {
		if b.data.KeyDates == nil {
			b.data.KeyDates = map[string]int64{}
		}
		b.data.KeyDates[key] = b.now().UnixMilli()
	}
	b.data.pruneKeyDates()
	if changedSeries {
		b.syncSeries()
	}
	if err := b.audit(h.ID, "保存档案", "完成"); err != nil {
		return "", err
	}
	if changedSeries && b.data.Performance.Days > 0 {
		b.startHistory()
	}
	b.invalidateBills()
	return h.ID, nil
}
func (b *Backend) drop(id string) {
	if t := b.tabs[id]; t != nil {
		c := b.cycle(t, b.now())
		c.closeRule("", "会话已结束")
		b.commit(c)
		b.revoke(t)
		t.stop()
		delete(b.tabs, id)
	}
	if b.active == id {
		b.active = ""
		b.nextMonitorEpoch()
	}
}
func (b *Backend) Remove(id string) error { return b.removeHost(id, "") }
func (b *Backend) RemoveReviewed(id, rev string) error {
	if rev == "" {
		return stale
	}
	return b.removeHost(id, rev)
}
func (b *Backend) removeHost(id, rev string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return locked
	}
	i := b.index(id)
	if i < 0 {
		return stale
	}
	_, has := b.data.Bills[id]
	if b.busy || (rev != "" || has) && rev != b.billVersion("remove:"+id) {
		return billConflict
	}
	delete(b.data.Bills, id)
	b.data.Shortcuts = slices.DeleteFunc(b.data.Shortcuts, func(q Shortcut) bool { return q.Host == id })
	b.forgetSeries(id)
	delete(b.data.Inspections, id)
	b.drop(id)
	b.forgetAlerts(id)
	delete(b.isolated, id)
	delete(b.conflicts, id)
	b.data.Hosts = slices.Delete(b.data.Hosts, i, i+1)
	b.data.pruneKeyDates()
	b.data.Transfers = slices.DeleteFunc(b.data.Transfers, func(j transfer) bool { return j.Host == id })
	if err := b.audit(id, "移除本地档案", "完成"); err != nil {
		return err
	}
	if b.data.Performance.File != "" {
		b.startHistory()
	}
	b.invalidateBills()
	return nil
}
func (b *Backend) Disconnect(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return locked
	}
	if b.tabs[id] != nil {
		b.recordHistory(id, hManual, b.now().UnixMilli(), Sample{})
	}
	b.drop(id)
	return b.audit(id, "断开", "已停止自动重连")
}
func (b *Backend) selectTab(id string) {
	b.endFront()
	if b.active == id {
		return
	}
	if b.active == "" {
		for _, t := range b.tabs {
			t.cancelProbe()
		}
	}
	if t := b.tabs[b.active]; t != nil {
		b.revoke(t)
		t.Watching = false
		t.Token = randomID()
		t.pending = false
	}
	b.nextMonitorEpoch()
	b.active = id
}
func (b *Backend) Select(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return locked
	}
	if b.tabs[id] == nil {
		return stale
	}
	b.selectTab(id)
	return nil
}
func (b *Backend) match(id, token string) *tab {
	if !b.alive() || b.active != id {
		return nil
	}
	t := b.tabs[id]
	if t == nil || t.Token != token || t.Status != "在线" {
		return nil
	}
	return t
}

func (b *Backend) scope(t *tab) app.Scope {
	return app.Scope{Host: t.ID, Token: t.Token, Epoch: b.epoch, Connection: t.connection}
}
func (b *Backend) issueTicket(t *tab, p *proposal) {
	t.ticket = app.Issue(b.scope(t), p.Code, b.now().Add(90*time.Second), p.Expires, p.ctx, p)
}
