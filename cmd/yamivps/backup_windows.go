package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"
	"github.com/Ymakercc/YamiVPS/internal/storage"
)

// Portable between installations under the same Windows account only.
// Version 3 adds management profiles. A workspace without them still writes
// version 1 or 2, which older builds can read.
type snapshot struct {
	Managed     []managedCopy         `json:",omitempty"`
	Bills       map[string]billRecord `json:",omitempty"`
	GlobalRules Rules
	HostRules   map[string]Rules
	Version     int
	Settings    Preferences
	Hosts       []Profile
	Favorites   []string
	Shortcuts   []Shortcut
}
type managedCopy struct {
	ManagedProfile
	HostKey string `json:",omitempty"`
}
type BackupInfo struct {
	Invalid bool
	ID      string
	At      int64
}
type envelope struct{ Wrapped, Body []byte }

var corrupt = errors.New("备份不可用、已损坏或属于其他 Windows 账户。当前档案已保留")

func snapshotOf(d book) snapshot {
	x := snapshot{GlobalRules: d.Alerts.Global, HostRules: map[string]Rules{}, Version: 1, Settings: d.Settings, Favorites: d.Favorites}
	if x.Settings == (Preferences{}) {
		x.Settings = defaults()
	}
	keep := map[string]bool{}
	for _, h := range d.Hosts {
		p := h.Profile
		// References to public fingerprints remain. Imported hosts have no write allowlists.
		p.ServiceAccess, p.ContainerAccess = "", ""
		keep[p.ID] = true
		x.Hosts = append(x.Hosts, p)
	}
	if len(d.Managed) > 0 {
		x.Version = 3
	}
	for _, h := range d.Managed {
		c := managedCopy{h.ManagedProfile, h.Pin}
		if c.HostKey == "" {
			c.HostKey = d.Expected[h.ID]
		}
		x.Managed = append(x.Managed, c)
	}
	for id, r := range d.Alerts.Hosts {
		if keep[id] || x.Version == 3 && slices.ContainsFunc(d.Managed, func(h managedRecord) bool { return h.ID == id }) {
			x.HostRules[id] = r
		}
	}
	for _, q := range d.Shortcuts {
		if keep[q.Host] {
			q.Disabled = true
			x.Shortcuts = append(x.Shortcuts, q)
		}
	}
	return x
}
func backupOf(d book, bills bool) snapshot {
	x := snapshotOf(d)
	if bills && len(d.Bills) > 0 {
		x.Version = max(x.Version, 2)
		x.Bills = maps.Clone(d.Bills)
	}
	return x
}

// validVersion accepts only the exact shape each version is written in.
func (x snapshot) validVersion() bool {
	switch x.Version {
	case 1:
		return x.Bills == nil && x.Managed == nil
	case 2:
		return len(x.Bills) > 0 && x.Managed == nil
	case 3:
		return len(x.Managed) > 0
	}
	return false
}

// restore replaces the monitoring profiles. Management profiles are merged,
// so a restore never removes one or changes its trust.
func (x snapshot) restore(d book) (book, error) {
	if !x.validVersion() || !x.Settings.valid() || len(x.Hosts) > 200 || len(x.Shortcuts) > 100 || len(x.Favorites) > len(queries) {
		return book{}, corrupt
	}
	if !(AlertConfig{Global: x.GlobalRules, Hosts: x.HostRules}).valid() {
		return book{}, corrupt
	}
	local := d.Alerts.Hosts
	d.Alerts = AlertConfig{Global: x.GlobalRules, Hosts: map[string]Rules{}}
	d.Settings = x.Settings
	// Restored profiles have no trusted pin or registration provenance.
	d.Inspections, d.KeyDates = nil, nil
	d.Performance.Days = 0
	d.Performance.Streams = nil
	prior := d.Hosts
	d.Hosts = nil
	managedIDs := map[string]bool{}
	for _, h := range d.Managed {
		managedIDs[h.ID] = true
		if r := local[h.ID]; len(r) > 0 {
			d.Alerts.Hosts[h.ID] = r
		}
	}
	incomingIDs := map[string]bool{}
	records := make([]managedRecord, 0, len(x.Managed))
	for _, h := range x.Managed {
		incomingIDs[h.ID] = true
		records = append(records, managedRecord{h.ManagedProfile, h.HostKey})
	}
	if !validManaged(records) {
		return book{}, corrupt
	}
	seen := map[string]bool{}
	for _, p := range x.Hosts {
		v, e := normalizeStored(p)
		if e != nil || v != p || !idPattern.MatchString(p.ID) || managedIDs[p.ID] || incomingIDs[p.ID] || seen[p.ID] || p.ServiceAccess != "" || p.ContainerAccess != "" {
			return book{}, corrupt
		}
		seen[p.ID] = true
		d.Hosts = append(d.Hosts, saved{Profile: p})
		if r := x.HostRules[p.ID]; len(r) > 0 {
			d.Alerts.Hosts[p.ID] = r
		}
	}
	if len(x.Bills) > 0 {
		d.Bills = maps.Clone(x.Bills)
	} else if len(d.Bills) > 0 {
		d.Bills = maps.Clone(d.Bills)
		incoming := map[string]Profile{}
		for _, h := range d.Hosts {
			incoming[h.ID] = h.Profile
		}
		for id := range d.Bills {
			if !seen[id] {
				return book{}, errors.New("备份缺少有关联账单的主机，已停止恢复。请先单独备份并处理这些账单")
			}
		}
		for _, old := range prior {
			h := incoming[old.ID]
			if r, ok := d.Bills[old.ID]; ok && (h.Address != old.Address || h.Port != old.Port) {
				r.Review = true
				d.Bills[old.ID] = r
			}
		}
	}
	if !validBills(d.Hosts, d.Bills) {
		return book{}, corrupt
	}
	for id := range x.HostRules {
		if !seen[id] && !incomingIDs[id] {
			return book{}, corrupt
		}
	}
	for _, k := range x.Favorites {
		if _, ok := queries[k]; !ok {
			return book{}, corrupt
		}
	}
	for _, q := range x.Shortcuts {
		if !seen[q.Host] || !q.Disabled || !idPattern.MatchString(q.ID) || !clean(q.Name) || q.Name == "" || len(q.Level)+len(q.Period) > 24 || (q.Kind != "journal" && q.Kind != "service" && q.Kind != "containerLogs") {
			return book{}, corrupt
		}
		if _, e := buildQuery(q); e != nil {
			return book{}, corrupt
		}
	}
	d.Shortcuts = x.Shortcuts
	d.Favorites = x.Favorites
	var review PortableReview
	return d, x.mergeManaged(&d, &review)
}
func backupDir(dir string) string { return dataFolder(dir, "Backups") }
func legacyPath(dir, id string) string {
	if id != "M5" && id != "M4" && id != "M3.1" && id != "M3" && id != "M2.1" {
		return ""
	}
	return filepath.Join(filepath.Dir(dir), "Desktop-"+id, "workspace.db")
}
func (b *Backend) Backups() ([]BackupInfo, error) {
	b.mu.Lock()
	if !b.alive() {
		b.mu.Unlock()
		return nil, locked
	}
	dir, ctx, epoch := b.dir, b.ctx, b.epoch
	b.mu.Unlock()

	// Do not hold the session lock during a directory scan or DPAPI work.
	var rows []BackupInfo
	if _, err := os.Lstat(backupDir(dir)); !os.IsNotExist(err) && !storage.PrivateDirectory(backupDir(dir)) {
		return nil, corrupt
	}
	entries, e := os.ReadDir(backupDir(dir))
	if e != nil && !os.IsNotExist(e) {
		return nil, corrupt
	}
	for _, f := range entries {
		if ctx.Err() != nil {
			return nil, locked
		}
		key, ok := strings.CutSuffix(f.Name(), ".yvb")
		if !ok || !idPattern.MatchString(key) {
			continue
		}
		item := BackupInfo{ID: key, Invalid: true}
		if s, e := f.Info(); e == nil && s.Mode().IsRegular() {
			item.At = s.ModTime().UnixMilli()
			if x, err := readSnapshot(dir, key); err == nil {
				_, err = x.restore(book{})
				item.Invalid = err != nil
			}
		}
		rows = append(rows, item)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].At > rows[j].At })
	// Do not open legacy databases until the user authorizes migration.
	for _, id := range []string{"M5", "M4", "M3.1", "M3", "M2.1"} {
		if s, e := os.Lstat(legacyPath(dir, id)); e == nil && s.Mode().IsRegular() {
			rows = append(rows, BackupInfo{ID: id, At: s.ModTime().UnixMilli()})
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() || epoch != b.epoch || ctx.Err() != nil {
		return nil, locked
	}
	return rows, nil
}
func writeSnapshot(dir string, d book) (string, error) { return writeBackup(dir, d, false) }
func writeBackup(dir string, d book, include bool) (string, error) {
	id := randomID()
	x := backupOf(d, include)
	if _, e := x.restore(book{}); e != nil {
		return "", e
	}
	raw, e := json.Marshal(x)
	if e != nil {
		return "", corrupt
	}
	defer clear(raw)
	key := make([]byte, 32)
	defer clear(key)
	rand.Read(key)
	k, e := storage.Wrap(key, false)
	if e != nil {
		return "", corrupt
	}
	g, e := storage.AEAD(key)
	if e != nil {
		return "", corrupt
	}
	data, e := json.Marshal(envelope{k, g.Seal(nil, nil, raw, []byte("YamiVPS/backup/1/"+id))})
	if e != nil || !fileops.LocalSafe(backupDir(dir)) || os.MkdirAll(backupDir(dir), 0700) != nil {
		return "", corrupt
	}
	if e = publishBackup(dir, id, data); e != nil {
		return "", corrupt
	}
	return id, nil
}

// FILE_RENAME_INFO with ReplaceIfExists=false. Use the same exclusive handle
// for writing, re-reading, publishing and (on failure) discarding our temp file.
func publishByHandle(f *os.File, dst string) error {
	type renameInfo struct {
		Flags  uint32
		Root   windows.Handle
		Length uint32
		Name   [1]uint16
	}
	name, e := windows.UTF16FromString(dst)
	if e != nil {
		return e
	}
	buf := make([]byte, int(unsafe.Sizeof(renameInfo{}))+len(name)*2)
	r := (*renameInfo)(unsafe.Pointer(&buf[0]))
	r.Length = uint32((len(name) - 1) * 2)
	copy(unsafe.Slice(&r.Name[0], len(name)), name)
	return windows.SetFileInformationByHandle(windows.Handle(f.Fd()), windows.FileRenameInfo, &buf[0], uint32(len(buf)))
}

func publishBackup(dir, id string, data []byte) error {
	if !idPattern.MatchString(id) || len(data) > 4<<20 {
		return corrupt
	}
	dst := filepath.Join(backupDir(dir), id+".yvb")
	return publishChecked(dst, data, func(raw []byte) bool {
		x, err := decodeBackup(id, raw)
		if err != nil {
			return false
		}
		_, err = x.restore(book{})
		return err == nil
	})
}

// Exclusive temporary file, durable write and verified readback before non-replacing publication.
func publishChecked(dst string, data []byte, verify func([]byte) bool) error {
	parent, err := storage.PinDirectory(filepath.Dir(dst))
	if err != nil {
		return storage.ErrPermissions
	}
	defer windows.CloseHandle(parent)
	temp := filepath.Join(filepath.Dir(dst), randomID()+".tmp")
	if !fileops.LocalSafe(temp) || !fileops.LocalSafe(dst) {
		return corrupt
	}
	path, e := windows.UTF16PtrFromString(temp)
	if e != nil {
		return corrupt
	}
	h, e := windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE|windows.DELETE, 0, nil, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return corrupt
	}
	f := os.NewFile(uintptr(h), temp)
	published := false
	defer func() {
		if !published {
			remove := [4]byte{1}
			_ = windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, &remove[0], 4)
		}
		f.Close()
	}()
	if !storage.TrustedFile(f) {
		return storage.ErrPermissions
	}
	if _, e = f.Write(data); e != nil || f.Sync() != nil {
		return corrupt
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return corrupt
	}
	raw, e := readBackupFile(f)
	if e != nil || !bytes.Equal(data, raw) {
		return corrupt
	}
	if !verify(raw) {
		return corrupt
	}
	if !storage.TrustedHandle(parent) || !storage.TrustedFile(f) || !fileops.LocalSafe(dst) || publishByHandle(f, dst) != nil {
		return corrupt
	}
	published = true
	return nil
}
func readBackupFile(f *os.File) ([]byte, error) {
	size, e := localPart(f)
	if e != nil || size <= 0 || size > 4<<20 {
		return nil, corrupt
	}
	raw, e := io.ReadAll(io.LimitReader(f, size+1))
	if e != nil || int64(len(raw)) != size {
		return nil, corrupt
	}
	return raw, nil
}
func decodeBackup(id string, raw []byte) (snapshot, error) {
	var pack envelope
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&pack) != nil || !json.Valid(raw) {
		return snapshot{}, corrupt
	}
	return decryptSnapshot(pack, "YamiVPS/backup/1/"+id, false)
}

func readSnapshot(dir, id string) (snapshot, error) {
	var x snapshot
	var pack envelope
	if legacyPath(dir, id) != "" {
		path := legacyPath(dir, id)
		if !fileops.LocalSafe(path) || !storage.PrivateDirectory(filepath.Dir(path)) {
			return x, corrupt
		}
		legacy, err := os.Open(path)
		if err != nil {
			return x, corrupt
		}
		defer legacy.Close()
		if !storage.TrustedFile(legacy) {
			return x, corrupt
		}
		st, e := legacy.Stat()
		if e != nil || st.Size() > 16<<20 || !st.Mode().IsRegular() {
			return x, corrupt
		}
		// A live or interrupted SQLite workspace must be recovered by its
		// owning version. Do not follow sidecars or run recovery on import.
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			if _, err := os.Lstat(path + suffix); !os.IsNotExist(err) {
				return x, corrupt
			}
		}
		u := url.URL{Scheme: "file", Path: "/" + filepath.ToSlash(path), RawQuery: "mode=ro&_pragma=trusted_schema(OFF)"}
		db, e := sql.Open("sqlite", u.String())
		if e != nil {
			return x, corrupt
		}
		defer db.Close()
		if db.QueryRow("SELECT wrapped,sealed FROM workspace WHERE id=1").Scan(&pack.Wrapped, &pack.Body) != nil {
			return x, corrupt
		}
		return decryptSnapshot(pack, storage.WorkspaceAAD, true)
	}
	if !idPattern.MatchString(id) {
		return x, invalid
	}
	name := filepath.Join(backupDir(dir), id+".yvb")
	if !fileops.LocalSafe(name) || !storage.PrivateDirectory(filepath.Dir(name)) {
		return x, corrupt
	}
	f, e := os.Open(name)
	if e != nil {
		return x, corrupt
	}
	defer f.Close()
	if !storage.TrustedFile(f) {
		return x, storage.ErrPermissions
	}
	raw, e := readBackupFile(f)
	if e != nil {
		return x, corrupt
	}
	return decodeBackup(id, raw)
}
func decryptSnapshot(pack envelope, label string, legacy bool) (snapshot, error) {
	var x snapshot
	k, e := storage.Wrap(pack.Wrapped, true)
	if e != nil || len(k) != 32 {
		return x, corrupt
	}
	defer clear(k)
	g, e := storage.AEAD(k)
	if e != nil {
		return x, corrupt
	}
	plain, e := g.Open(nil, nil, pack.Body, []byte(label))
	if e != nil {
		return x, corrupt
	}
	defer clear(plain)
	if legacy {
		var d book
		if json.Unmarshal(plain, &d) != nil {
			return x, corrupt
		}
		d.Alerts = AlertConfig{}
		x = snapshotOf(d)
	} else {
		return parseSnapshot(plain)
	}
	return x, nil
}
func parseSnapshot(plain []byte) (snapshot, error) {
	var x snapshot
	dec := json.NewDecoder(bytes.NewReader(plain))
	dec.DisallowUnknownFields()
	if dec.Decode(&x) != nil || !json.Valid(plain) {
		return snapshot{}, corrupt
	}
	return x, nil
}
func (b *Backend) BackupConfig() (string, error)         { return b.backup(false) }
func (b *Backend) BackupIncludingBills() (string, error) { return b.backup(true) }
func (b *Backend) backup(include bool) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return "", locked
	}
	if b.busy {
		return "", denied
	}
	if include && len(b.data.Bills) == 0 {
		return "", errors.New("还没有账单，请取消勾选包含账单")
	}
	id, e := writeBackup(b.dir, b.data.book, include)
	if e != nil {
		return "", e
	}
	return id, b.audit("", "配置备份", "已回读")
}

type BackupReview struct {
	Revision          string
	IncludesBills     bool
	Current, Incoming int
	Managed           PortableReview // what the merge of management profiles would do
}

func (b *Backend) backupReview(id string, x snapshot) (BackupReview, error) {
	if _, e := x.restore(b.data.book); e != nil {
		return BackupReview{}, e
	}
	d, merged := b.data.book, PortableReview{}
	if e := x.mergeManaged(&d, &merged); e != nil {
		return BackupReview{}, e
	}
	raw, e := json.Marshal(x)
	if e != nil {
		return BackupReview{}, corrupt
	}
	defer clear(raw)
	return BackupReview{b.billVersion("restore:" + id + ":" + digest(raw)), len(x.Bills) > 0, len(b.data.Bills), len(x.Bills), merged}, nil
}
func (b *Backend) PreviewRestore(id string) (BackupReview, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() || b.busy {
		return BackupReview{}, denied
	}
	// Do not open a legacy installation's database until Hello succeeds.
	if legacyPath(b.dir, id) != "" {
		return BackupReview{Revision: b.billVersion("legacy:" + id), Current: len(b.data.Bills)}, nil
	}
	x, e := readSnapshot(b.dir, id)
	if e != nil {
		return BackupReview{}, e
	}
	return b.backupReview(id, x)
}
func (b *Backend) RestoreConfig(id string) error { return b.restoreReviewed(id, "") }
func (b *Backend) RestoreReviewed(id, rev string) error {
	if rev == "" {
		return stale
	}
	return b.restoreReviewed(id, rev)
}
func (b *Backend) restoreReviewed(id, rev string) error {
	b.mu.Lock()
	if !b.alive() || b.busy {
		b.mu.Unlock()
		return denied
	}
	if b.managed != nil || len(b.parked) > 0 || len(b.tabs) > 0 || len(b.data.Transfers) > 0 {
		b.mu.Unlock()
		return errors.New("请先断开全部会话并处理未完成的传输")
	}
	b.busy = true
	epoch := b.epoch
	ctx, cancel := context.WithTimeout(b.ctx, 80*time.Second)
	defer cancel()
	b.mu.Unlock()
	ok := b.hello(ctx)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.busy = false
	if !ok || ctx.Err() != nil || !b.alive() || epoch != b.epoch || len(b.tabs) > 0 || len(b.data.Transfers) > 0 {
		return denied
	}
	x, e := readSnapshot(b.dir, id)
	if e != nil {
		return e
	}
	review, e := b.backupReview(id, x)
	if e != nil {
		return e
	}
	if legacyPath(b.dir, id) != "" {
		review.Revision = b.billVersion("legacy:" + id)
	}
	if (rev != "" || review.IncludesBills || review.Current > 0) && review.Revision != rev {
		return billConflict
	}
	d, e := x.restore(b.data.book)
	if e != nil {
		return e
	}
	if _, e = writeBackup(b.dir, b.data.book, review.IncludesBills); e != nil {
		return e
	}
	if !b.alive() || ctx.Err() != nil {
		return denied
	}
	// A backup never changes how this workspace is protected.
	d.Settings.Mode, d.Settings.Idle = b.data.Settings.Mode, b.data.Settings.Idle
	d.Events = append([]Event{{b.now().UnixMilli(), "", "恢复配置", "已清除监控信任和写入名单，管理档案合并，原有的保持不变"}}, d.Events...)
	if b.data.save(d) != nil {
		b.lock()
		return unavailable
	}
	b.epoch++
	b.hist.tracks = nil
	b.startHistory()
	b.alerts = alertStore{}
	b.billing = billingSession{}
	b.invalidateBills()
	// Only monitoring profiles were replaced. Never clear an unrelated
	// management conflict, including other identities at the same endpoint.
	retained := make(map[string]bool)
	for _, h := range d.Managed {
		if b.isolated[h.ID] {
			retained[h.ID] = true
			for _, p := range d.Hosts {
				if p.Address == h.Address && p.Port == h.Port {
					retained[p.ID] = true
				}
			}
		}
	}
	b.isolated = retained
	b.resume = nil
	return nil
}
func (b *Backend) EnableShortcut(host, id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() || host != b.active {
		return stale
	}
	for i, q := range b.data.Shortcuts {
		if q.Host == host && q.ID == id && q.Disabled {
			if _, e := buildQuery(q); e != nil {
				return invalid
			}
			b.data.Shortcuts[i].Disabled = false
			return b.audit(host, "启用快捷命令", "未执行")
		}
	}
	return stale
}
