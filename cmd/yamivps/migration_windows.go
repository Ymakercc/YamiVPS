package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"
	"github.com/Ymakercc/YamiVPS/internal/storage"
	"golang.org/x/sys/windows"
)

var migrationBlocked = errors.New("无法验证旧版工作区。请退出旧版，检查来源、账户和数据完整性，再重新预览")
var migrationTarget = errors.New("仅可迁移到未配置的空工作区。已有数据不会被覆盖")

type MigrationReview struct {
	Ticket                 string
	Hosts, Commands, Bills int
	Managed                int
	Upgrade                bool // from an earlier preview: pins and records are kept
}
type migrationTicket struct {
	id     string
	epoch  uint64
	until  time.Time
	file   os.FileInfo
	sum    [32]byte
	target [32]byte
}

func (b *Backend) m6Source() string {
	stable := filepath.Dir(b.dir)
	parent := filepath.Dir(stable)
	if currentChannel == "87" && filepath.Base(b.dir) == "Workspace" && filepath.Base(stable) == "Preview-M90" && filepath.Base(parent) == "YamiVPS" {
		previous := filepath.Join(parent, "Preview-M87", "Workspace", "workspace.db")
		if _, err := os.Lstat(previous); err == nil {
			return previous
		}
		return filepath.Join(parent, "Stable", "Workspace", "workspace.db")
	}
	if currentChannel != "1" || filepath.Base(b.dir) != "Workspace" || filepath.Base(stable) != "Stable" || filepath.Base(parent) != "YamiVPS" {
		return ""
	}
	return filepath.Join(parent, "Desktop-M6", "workspace.db")
}

// An M8.7/M8.8 workspace belongs to the same person, product and Windows
// account, so its confirmed host pins stay valid.
func upgradeSource(path string) bool {
	return currentChannel == "87" && filepath.Base(filepath.Dir(filepath.Dir(path))) == "Preview-M87"
}

// Only presence is exposed to the unlocked UI. No arbitrary paths cross the bridge.
func (b *Backend) HasM6() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return false
	}
	path := b.m6Source()
	if path == "" || !fileops.LocalSafe(path) {
		return false
	}
	st, err := os.Lstat(path)
	return err == nil && st.Mode().IsRegular()
}
func (b *Backend) migrationReady() bool {
	if !b.alive() || b.busy || b.m6Source() == "" || len(b.tabs) != 0 || len(b.resume) != 0 {
		return false
	}
	d := b.data.book
	for _, v := range d.Events {
		if v.Action != "解锁" && v.Action != "锁定界面" {
			return false
		}
	}
	d.Events = nil
	if currentChannel == "87" {
		d.Settings = defaults() // window layout and mode do not make it occupied
	}
	return reflect.DeepEqual(d, book{Settings: defaults()})
}
func bookDigest(d book) [32]byte {
	raw, _ := json.Marshal(d)
	defer clear(raw)
	return sha256.Sum256(raw)
}

func cleanDatabase(path string) bool {
	if !fileops.LocalSafe(path) || !storage.PrivateDirectory(filepath.Dir(path)) {
		return false
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); !os.IsNotExist(err) {
			return false
		}
	}
	return true
}

// Hold the exact source read-only, denying writers and replacement until
// verification and (on confirmation) publication have both finished.
func inspectM6(path string, consume func(book, os.FileInfo, [32]byte) error) error {
	if !cleanDatabase(path) {
		return migrationBlocked
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return migrationBlocked
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return migrationBlocked
	}
	f := os.NewFile(uintptr(handle), path)
	defer f.Close()
	if !storage.TrustedFile(f) {
		return migrationBlocked
	}
	n, err := localPart(f)
	if err != nil || n < 512 || n > 16<<20 {
		return migrationBlocked
	}
	st, err := f.Stat()
	if err != nil {
		return migrationBlocked
	}
	raw, err := io.ReadAll(io.LimitReader(f, n+1))
	if err != nil || int64(len(raw)) != n || !bytes.Equal(raw[:16], []byte("SQLite format 3\x00")) || raw[18] != 1 || raw[19] != 1 {
		return migrationBlocked
	}
	sum := sha256.Sum256(raw)
	u := url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(path), RawQuery: "mode=ro&immutable=1&_pragma=trusted_schema(OFF)&_pragma=query_only(ON)&_pragma=temp_store(MEMORY)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return migrationBlocked
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var schema, integrity string
	var objects, rows, version int
	var wrapped, sealed []byte
	if db.QueryRow("PRAGMA user_version").Scan(&version) != nil || version != 0 ||
		db.QueryRow("SELECT count(*) FROM sqlite_schema").Scan(&objects) != nil || objects != 1 ||
		db.QueryRow("SELECT sql FROM sqlite_schema WHERE type='table' AND name='workspace'").Scan(&schema) != nil || schema != storage.WorkspaceSchema ||
		db.QueryRow("PRAGMA integrity_check(1)").Scan(&integrity) != nil || integrity != "ok" ||
		db.QueryRow("SELECT count(*) FROM workspace").Scan(&rows) != nil || rows != 1 ||
		db.QueryRow("SELECT wrapped,sealed FROM workspace WHERE id=1").Scan(&wrapped, &sealed) != nil || len(sealed) > (2<<20)+64 {
		return migrationBlocked
	}
	key, err := storage.Wrap(wrapped, true)
	defer clear(key)
	if err != nil || len(key) != 32 {
		return migrationBlocked
	}
	cipher, err := storage.AEAD(key)
	if err != nil {
		return migrationBlocked
	}
	aad := storage.WorkspaceAAD
	if upgradeSource(path) {
		aad = storage.WorkspaceAAD87
	}
	plain, err := cipher.Open(nil, nil, sealed, []byte(aad))
	if err != nil {
		return migrationBlocked
	}
	defer clear(plain)
	var d book
	// M6.5.1 wrote canonical Go JSON. Reject ambiguous keys, unknown fields
	// or a different serialization rather than guessing the producer's schema.
	if json.Unmarshal(plain, &d) != nil || sha256.Sum256(plain) != bookDigest(d) {
		return migrationBlocked
	}
	now, err := os.Lstat(path)
	if err != nil || !os.SameFile(st, now) || !cleanDatabase(path) {
		return migrationBlocked
	}
	return consume(d, st, sum)
}

// upgradeContent keeps everything that still has a meaning in the new folder.
// Performance history lives in separate files and unfinished transfers in
// temporary files of the old version. Both stay with the old workspace.
func upgradeContent(d book) (book, error) {
	if !validReceipts(d.FileRecords) || !validManaged(d.Managed) || !d.Settings.valid() || !d.Alerts.valid() || !validBills(d.Hosts, d.Bills) || !d.validInspections() || len(d.Hosts) > 200 || len(d.Shortcuts) > 100 {
		return book{}, migrationBlocked
	}
	d.Performance = historyPolicy{}
	d.Transfers = nil
	d.Settings.Mode, d.Settings.Idle = defaults().Mode, defaults().Idle
	return d, nil
}
func (b *Backend) sourceContent(d book, bills bool) (book, error) {
	if upgradeSource(b.m6Source()) {
		return upgradeContent(d)
	}
	return migrationContent(d, bills)
}
func importable(d book, bills bool) (book, error) {
	if len(d.FileRecords) > 0 || len(d.Managed) > 0 || !d.Settings.valid() || !d.validInspections() || !d.Alerts.valid() || !d.Performance.valid() || !validBills(d.Hosts, d.Bills) || len(d.Shortcuts) > 100 || len(d.Hosts) > 200 {
		return book{}, migrationBlocked
	}
	for _, bill := range d.Bills {
		if bill.validate() != nil {
			return book{}, migrationBlocked
		}
	}
	ids := map[string]bool{}
	seen := map[string]bool{}
	for _, h := range d.Hosts {
		seen[h.ID] = true
	}
	for id := range d.Alerts.Choices {
		if !seen[id] {
			return book{}, migrationBlocked
		}
	}
	for id := range d.Performance.Streams {
		if !seen[id] {
			return book{}, migrationBlocked
		}
	}
	for _, q := range d.Shortcuts {
		if !seen[q.Host] || ids[q.ID] {
			return book{}, migrationBlocked
		}
		ids[q.ID] = true
	}
	x := snapshotOf(d)
	if bills && len(d.Bills) > 0 {
		x.Version = 2
		x.Bills = d.Bills
	}
	out, err := x.restore(book{})
	if err != nil {
		return book{}, migrationBlocked
	}
	return out, nil
}

// Reuse the existing authenticated immutable read and single-use ticket.
// The preview receives only validated dual-account profiles. Stable identity
// references remain in their original roles, never in the new management API.
func migrationContent(d book, bills bool) (book, error) {
	next, e := importable(d, bills)
	if e != nil || currentChannel != "87" {
		return next, e
	}
	if bills || len(next.Hosts) == 0 {
		return book{}, migrationBlocked
	}
	for _, h := range next.Hosts {
		if h.hasRootAccount() {
			return book{}, migrationBlocked
		}
	}
	return book{Hosts: next.Hosts, Settings: defaults()}, nil
}
func (b *Backend) PreviewM6() (MigrationReview, error) {
	b.mu.Lock()
	if !b.migrationReady() {
		b.mu.Unlock()
		return MigrationReview{}, migrationTarget
	}
	t := &migrationTicket{id: randomID(), epoch: b.epoch, target: bookDigest(b.data.book)}
	b.migration = t
	b.busy = true
	ctx, cancel := context.WithTimeout(b.ctx, 80*time.Second)
	defer cancel()
	b.mu.Unlock()
	ok := b.hello(ctx)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.busy = false
	if !ok || ctx.Err() != nil || !b.migrationReady() || b.migration != t || b.epoch != t.epoch || t.target != bookDigest(b.data.book) {
		b.migration = nil
		return MigrationReview{}, denied
	}
	var review MigrationReview
	err := inspectM6(b.m6Source(), func(d book, st os.FileInfo, sum [32]byte) error {
		upgrade := upgradeSource(b.m6Source())
		if _, err := b.sourceContent(d, currentChannel != "87"); err != nil {
			return err
		}
		t.file, t.sum, t.until = st, sum, b.now().Add(2*time.Minute)
		review = MigrationReview{Ticket: t.id, Hosts: len(d.Hosts), Commands: len(d.Shortcuts), Bills: len(d.Bills), Managed: len(d.Managed), Upgrade: upgrade}
		if currentChannel == "87" {
			if !upgrade {
				review.Bills = 0
				review.Commands = 0
			}
			t.until = b.now().Add(90 * time.Second)
		}
		return nil
	})
	if err != nil || !b.alive() || ctx.Err() != nil {
		b.migration = nil
		return MigrationReview{}, migrationBlocked
	}
	return review, nil
}
func (b *Backend) CancelM6() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.migration = nil
}
func (b *Backend) ImportM6(ticket string, bills bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.migration
	b.migration = nil
	if t == nil || t.file == nil || t.id != ticket || t.epoch != b.epoch || !b.migrationReady() || !b.now().Before(t.until) || bookDigest(b.data.book) != t.target {
		return stale
	}
	return inspectM6(b.m6Source(), func(src book, st os.FileInfo, sum [32]byte) error {
		if !os.SameFile(t.file, st) || sum != t.sum || !t.file.ModTime().Equal(st.ModTime()) {
			return stale
		}
		next, err := b.sourceContent(src, bills)
		if err != nil {
			return err
		}
		action := "迁移 M6"
		if currentChannel == "87" {
			action = "导入旧版密钥档案"
		}
		outcome, events := "已清除信任和写入名单", b.data.Events
		if upgradeSource(b.m6Source()) {
			action, outcome = "从 M8.8 预览版导入", "已保留主机指纹和操作记录，旧工作区未改动"
			events = append(slices.Clone(events), next.Events...)
		}
		next.Events = append([]Event{{b.now().UnixMilli(), "", action, outcome}}, events[:min(len(events), 499)]...)
		if !fileops.LocalSafe(b.dir) || !storage.PrivateDirectory(b.dir) {
			return migrationTarget
		}
		stage, err := os.MkdirTemp(b.dir, "import-")
		if err != nil {
			return unavailable
		}
		defer os.Remove(stage)
		if !fileops.LocalSafe(stage) || !storage.PrivateDirectory(stage) {
			return unavailable
		}
		tmp, err := openVault(stage)
		if err != nil {
			return unavailable
		}
		path := filepath.Join(stage, "workspace.db")
		defer os.Remove(path)
		err = tmp.save(next)
		tmp.close()
		if err != nil || !cleanDatabase(path) {
			return unavailable
		}
		verify, err := openVault(stage)
		if err != nil {
			return unavailable
		}
		defer verify.close()
		if !reflect.DeepEqual(next, verify.book) {
			return unavailable
		}
		if !b.alive() || !b.now().Before(t.until) || !cleanDatabase(b.m6Source()) {
			return stale
		}
		if b.data.store.Publish(verify.store) != nil {
			b.lock()
			return unavailable
		}
		b.data.book = next
		b.epoch++
		b.billing = billingSession{}
		b.alerts = alertStore{}
		b.isolated = nil
		b.invalidateBills()
		b.startHistory()
		return nil
	})
}
