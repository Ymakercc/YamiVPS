package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/Ymakercc/YamiVPS/internal/storage"
	rt "github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/crypto/argon2"
)

// Portable exports move profiles to another computer. The file is encrypted
// with a passphrase that is typed in a native window and never stored.
//
//	"YVX1" | time u8 | memory KiB u32 | threads u8 | salt 16 | nonce and AES-256-GCM
//
// Everything before the nonce is authenticated together with the content.
const portableMagic = "YVX1"
const portableHeader = 4 + 1 + 4 + 1 + 16
const portableMinimum = 12

var portableBroken = errors.New("口令不正确，或文件已损坏。没有改动任何档案。")

type portableHooks struct {
	ask  func(ctx context.Context, again bool, create bool) ([]byte, error)
	save func() (string, error)
	open func() (string, error)
}
type portableTicket struct {
	id    string
	until time.Time
	epoch uint64
	data  snapshot
}
type PortableReview struct {
	Ticket                                 string
	Managed, Hosts, Bills, Same, Different int
}

// The cost is bounded, so a hostile file cannot exhaust memory or time.
func portableKey(pass, header []byte) ([]byte, error) {
	if len(header) != portableHeader || string(header[:4]) != portableMagic {
		return nil, portableBroken
	}
	rounds, memory, threads := header[4], binary.BigEndian.Uint32(header[5:9]), header[9]
	if rounds < 1 || rounds > 10 || memory < 19<<10 || memory > 256<<10 || threads < 1 || threads > 8 {
		return nil, portableBroken
	}
	return argon2.IDKey(pass, header[10:], uint32(rounds), memory, threads, 32), nil
}
func sealPortable(x snapshot, pass []byte) ([]byte, error) {
	raw, e := json.Marshal(x)
	if e != nil {
		return nil, corrupt
	}
	defer clear(raw)
	header := append([]byte(portableMagic), 3)
	header = binary.BigEndian.AppendUint32(header, 64<<10)
	header = append(header, 4)
	salt := make([]byte, 16)
	rand.Read(salt)
	header = append(header, salt...)
	key, e := portableKey(pass, header)
	if e != nil {
		return nil, e
	}
	defer clear(key)
	g, e := storage.AEAD(key)
	if e != nil {
		return nil, corrupt
	}
	out := append(slices.Clone(header), g.Seal(nil, nil, raw, header)...)
	if len(out) > 4<<20 {
		return nil, errors.New("档案超过导出上限 4 MiB")
	}
	return out, nil
}
func openPortable(raw, pass []byte) (snapshot, error) {
	if len(raw) <= portableHeader || len(raw) > 4<<20 {
		return snapshot{}, portableBroken
	}
	header := raw[:portableHeader]
	key, e := portableKey(pass, header)
	if e != nil {
		return snapshot{}, e
	}
	defer clear(key)
	g, e := storage.AEAD(key)
	if e != nil {
		return snapshot{}, portableBroken
	}
	plain, e := g.Open(nil, nil, raw[portableHeader:], header)
	if e != nil {
		return snapshot{}, portableBroken
	}
	defer clear(plain)
	x, e := parseSnapshot(plain)
	if e != nil {
		return snapshot{}, portableBroken
	}
	if _, e = x.restore(book{}); e != nil {
		return snapshot{}, portableBroken
	}
	return x, nil
}

func sameProfile(a, c Profile) bool {
	for _, p := range []*Profile{&a, &c} {
		p.ID, p.Name, p.Group, p.Favorite, p.ServiceAccess, p.ContainerAccess = "", "", "", false, "", ""
	}
	return a == c
}
func sameManaged(a, c ManagedProfile) bool {
	a.ID, a.Name, a.Group, c.ID, c.Name, c.Group = "", "", "", "", "", ""
	return a == c
}

// mergeManaged adds the management profiles that are not here yet. Local
// profiles always win. An added profile gets a new ID and no trust: its
// recorded host key is only compared with the server on the first connection.
func (x snapshot) mergeManaged(d *book, out *PortableReview) error {
	d.Managed, d.Expected = slices.Clone(d.Managed), maps.Clone(d.Expected)
	rules := maps.Clone(d.Alerts.Hosts)
	if rules == nil {
		rules = map[string]Rules{}
	}
	for _, h := range x.Managed {
		i := slices.IndexFunc(d.Managed, func(old managedRecord) bool { return sameManaged(old.ManagedProfile, h.ManagedProfile) })
		if i >= 0 {
			out.Same++
			known := d.Managed[i].Pin
			if known == "" {
				known = d.Expected[d.Managed[i].ID]
			}
			if known != "" && h.HostKey != "" && known != h.HostKey {
				out.Different++
			}
			continue
		}
		id := randomID()
		if r := x.HostRules[h.ID]; len(r) > 0 {
			rules[id] = r
		}
		if h.HostKey != "" {
			if d.Expected == nil {
				d.Expected = map[string]string{}
			}
			d.Expected[id] = h.HostKey
		}
		h.ID = id
		d.Managed = append(d.Managed, managedRecord{ManagedProfile: h.ManagedProfile})
		out.Managed++
	}
	d.Alerts.Hosts = rules
	if !validManaged(d.Managed) || !d.Alerts.valid() {
		return errors.New("合并后超过 200 份档案的上限，没有改动任何档案。")
	}
	return nil
}

// merge adds everything that is missing and replaces nothing. Settings and
// global rules are taken over only by a workspace without any profile.
func (x snapshot) merge(d book) (book, PortableReview, error) {
	var out PortableReview
	if _, e := x.restore(book{}); e != nil {
		return book{}, out, e
	}
	if len(d.Hosts) == 0 && len(d.Managed) == 0 {
		mode, idle := d.Settings.Mode, d.Settings.Idle
		d.Settings = x.Settings
		d.Settings.Mode, d.Settings.Idle = mode, idle
		d.Alerts.Global, d.Favorites = x.GlobalRules, x.Favorites
	}
	if e := x.mergeManaged(&d, &out); e != nil {
		return book{}, out, e
	}
	d.Hosts, d.Shortcuts, d.Bills = slices.Clone(d.Hosts), slices.Clone(d.Shortcuts), maps.Clone(d.Bills)
	for _, h := range x.Hosts {
		if slices.ContainsFunc(d.Hosts, func(old saved) bool { return sameProfile(old.Profile, h) }) {
			out.Same++
			continue
		}
		old := h.ID
		h.ID = randomID()
		d.Hosts = append(d.Hosts, saved{Profile: h})
		out.Hosts++
		if r := x.HostRules[old]; len(r) > 0 {
			d.Alerts.Hosts[h.ID] = r
		}
		if r, ok := x.Bills[old]; ok {
			if d.Bills == nil {
				d.Bills = map[string]billRecord{}
			}
			d.Bills[h.ID] = r
			out.Bills++
		}
		for _, q := range x.Shortcuts {
			if q.Host == old && len(d.Shortcuts) < 100 {
				q.ID, q.Host = randomID(), h.ID
				d.Shortcuts = append(d.Shortcuts, q)
			}
		}
	}
	if len(d.Hosts) > 200 || !d.Alerts.valid() || !validBills(d.Hosts, d.Bills) || !d.Settings.valid() {
		return book{}, out, errors.New("合并后超过 200 份档案的上限，没有改动任何档案。")
	}
	return d, out, nil
}

// portableJob runs one guided step. It holds the workspace for its whole
// duration and ends at once when the screen is locked.
func (b *Backend) portableJob(purpose string, run func(context.Context, func() bool) error) error {
	b.mu.Lock()
	if remoteBuild == "1" || remotePreviewActive() {
		b.mu.Unlock()
		return remoteRestricted
	}
	if !b.alive() || b.busy || b.portable.ask == nil {
		b.mu.Unlock()
		return denied
	}
	b.busy = true
	epoch := b.epoch
	ctx, cancel := context.WithTimeout(b.ctx, 5*time.Minute)
	b.cancelPrompt = cancel
	b.mu.Unlock()
	defer func() { cancel(); b.mu.Lock(); b.cancelPrompt = nil; b.busy = false; b.mu.Unlock() }()
	live := func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		if ctx.Err() != nil || !b.alive() || b.epoch != epoch {
			return false
		}
		b.last = b.now() // native windows do not report activity to the page
		return true
	}
	if !b.hello(withHelloText(ctx, "YamiVPS · "+purpose)) || !live() {
		return denied
	}
	return run(ctx, live)
}

// ExportPortable writes profiles, public host keys, rules, shortcuts and bills.
// Passwords and private keys are never stored by the application at all.
func (b *Backend) ExportPortable() (string, error) {
	name := ""
	e := b.portableJob("导出可携带备份", func(ctx context.Context, live func() bool) error {
		file, e := b.portable.save()
		if e != nil {
			return e
		}
		if !strings.EqualFold(filepath.Ext(file), ".yvx") {
			return errors.New("请保留 .yvx 扩展名")
		}
		pass, e := b.portable.ask(ctx, false, true)
		defer clear(pass)
		if e != nil {
			return e
		}
		if len(utf16.Encode([]rune(string(pass)))) < portableMinimum {
			return errors.New("口令至少需要 12 个字符，没有导出。")
		}
		again, e := b.portable.ask(ctx, true, true)
		defer clear(again)
		if e != nil {
			return e
		}
		if !bytes.Equal(pass, again) {
			return errors.New("两次输入的口令不同，没有导出。")
		}
		if !live() {
			return denied
		}
		b.mu.Lock()
		x := backupOf(b.data.book, true)
		b.mu.Unlock()
		raw, e := sealPortable(x, pass)
		if e != nil {
			return e
		}
		// Prove that the file opens with this passphrase before it is kept.
		if _, e = openPortable(raw, pass); e != nil {
			return e
		}
		if e = localPublish(ctx, file, bytes.NewReader(raw), int64(len(raw)), nil, func() error {
			if !live() {
				return denied
			}
			return nil
		}); e != nil {
			return e
		}
		name = filepath.Base(file)
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.audit("", "导出可携带备份", "已回读")
	})
	return name, e
}

func readPortable(file string) ([]byte, error) {
	bad := errors.New("无法读取此文件，请选择本机磁盘上的 .yvx 文件。")
	if !filepath.IsAbs(file) || len(filepath.VolumeName(file)) != 2 {
		return nil, bad
	}
	f, e := os.Open(file)
	if e != nil {
		return nil, bad
	}
	defer f.Close()
	if s, e := f.Stat(); e != nil || !s.Mode().IsRegular() || s.Size() > 4<<20 {
		return nil, bad
	}
	raw, e := io.ReadAll(io.LimitReader(f, 4<<20+1))
	if e != nil {
		return nil, bad
	}
	return raw, nil
}

// PreviewPortable opens a file and reports what an import would add.
func (b *Backend) PreviewPortable() (PortableReview, error) {
	var out PortableReview
	e := b.portableJob("导入可携带备份", func(ctx context.Context, live func() bool) error {
		file, e := b.portable.open()
		if e != nil {
			return e
		}
		raw, e := readPortable(file)
		if e != nil {
			return e
		}
		pass, e := b.portable.ask(ctx, false, false)
		defer clear(pass)
		if e != nil {
			return e
		}
		x, e := openPortable(raw, pass)
		if e != nil {
			return e
		}
		if !live() {
			return denied
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		_, review, e := x.merge(b.data.book)
		if e != nil {
			return e
		}
		review.Ticket = randomID()
		b.pendingImport = &portableTicket{review.Ticket, b.now().Add(5 * time.Minute), b.epoch, x}
		out = review
		return nil
	})
	return out, e
}
func (b *Backend) CancelPortable() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pendingImport = nil
}

// ImportPortable applies the previewed file once. The preview already needed
// the passphrase and Windows Hello, and the import only adds profiles.
func (b *Backend) ImportPortable(ticket string) (PortableReview, error) {
	var none PortableReview
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.pendingImport
	b.pendingImport = nil
	if !b.alive() || b.busy || t == nil || ticket == "" || t.id != ticket || t.epoch != b.epoch || !b.now().Before(t.until) {
		return none, stale
	}
	d, review, e := t.data.merge(b.data.book)
	if e != nil {
		return none, e
	}
	if review.Managed+review.Hosts == 0 {
		return review, nil
	}
	if _, e = writeBackup(b.dir, b.data.book, true); e != nil {
		return none, e
	}
	d.Performance.Streams = maps.Clone(d.Performance.Streams)
	d.Events = append([]Event{{b.now().UnixMilli(), "", "导入可携带备份", "已合并，新增主机待首次核对"}}, d.Events...)
	if b.data.save(d) != nil {
		b.lock()
		return none, unavailable
	}
	b.syncSeries()
	b.alerts.revision = ""
	if b.data.Performance.File != "" {
		b.startHistory()
	}
	b.invalidateBills()
	return review, nil
}

func nativePassphrase(ctx context.Context, again, create bool) ([]byte, error) {
	p := credentialPrompt{ctx: ctx, heading: "备份口令", entry: true, secret: true, action: "继续",
		body: "导出文件由这个口令加密，可以在另一台电脑上恢复。\r\n\r\n口令不会保存，忘记后无法找回，也无法打开文件。", label: "设置口令，至少 12 个字符。请勿使用 Windows PIN 或服务器密码。"}
	if again {
		p.label = "再输入一次相同的口令。"
	}
	if !create {
		p.body, p.label = "输入导出时设置的口令。解密只在本机进行。", "输入备份口令。请勿输入 Windows PIN 或服务器密码。"
	}
	if !p.show() {
		return nil, errInput
	}
	return p.value, nil
}
func (b *Backend) nativePortable() portableHooks {
	filter := []rt.FileFilter{{DisplayName: "YamiVPS 可携带备份 (*.yvx)", Pattern: "*.yvx"}}
	return portableHooks{ask: nativePassphrase, save: func() (string, error) {
		file, e := b.saveDialog("导出可携带备份 · 仅创建新文件", "YamiVPS-"+time.Now().Format("20060102")+".yvx")
		if e != nil && e != cancelled && e != restricted {
			e = errors.New("请保存到本机的私有文件夹。OneDrive 同步目录和 U 盘不能直接写入，可以保存后再复制过去。")
		}
		return file, e
	}, open: func() (string, error) {
		if b.ui == nil {
			return "", restricted
		}
		file, e := rt.OpenFileDialog(b.ui, rt.OpenDialogOptions{Title: "选择可携带备份", Filters: filter})
		if e != nil || file == "" {
			return "", cancelled
		}
		return file, nil
	}}
}
