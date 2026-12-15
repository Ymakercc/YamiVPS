package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"
)

// Portable between installations under the same Windows account only.
type snapshot struct {
	Bills       map[string]billRecord `json:",omitempty"`
	GlobalRules Rules
	HostRules   map[string]Rules
	Version     int
	Settings    Preferences
	Hosts       []Profile
	Favorites   []string
	Shortcuts   []Shortcut
}
type BackupInfo struct {
	ID string
	At int64
}
type envelope struct{ Wrapped, Body []byte }

var corrupt = errors.New("备份不可用、已损坏或属于其他 Windows 账户。当前档案已保留")

func snapshotOf(d book) snapshot {
	x := snapshot{GlobalRules: d.Alerts.Global, HostRules: d.Alerts.Hosts, Version: 1, Settings: d.Settings, Favorites: d.Favorites}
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
	for _, q := range d.Shortcuts {
		if keep[q.Host] {
			q.Disabled = true
			x.Shortcuts = append(x.Shortcuts, q)
		}
	}
	return x
}
func (x snapshot) restore(d book) (book, error) {
	if (x.Version != 1 && x.Version != 2) || x.Version == 1 && x.Bills != nil || x.Version == 2 && len(x.Bills) == 0 || !x.Settings.valid() || len(x.Hosts) > 200 || len(x.Shortcuts) > 100 || len(x.Favorites) > len(queries) {
		return book{}, corrupt
	}
	d.Alerts = AlertConfig{Global: x.GlobalRules, Hosts: x.HostRules}
	if !d.Alerts.valid() {
		return book{}, corrupt
	}
	d.Settings = x.Settings
	// Restored profiles have no trusted pin or registration provenance.
	d.Inspections, d.KeyDates = nil, nil
	d.Performance.Days = 0
	d.Performance.Streams = nil
	prior := d.Hosts
	d.Hosts = nil
	seen := map[string]bool{}
	for _, p := range x.Hosts {
		v, e := normalize(p)
		if e != nil || v != p || !idPattern.MatchString(p.ID) || seen[p.ID] || p.ServiceAccess != "" || p.ContainerAccess != "" {
			return book{}, corrupt
		}
		seen[p.ID] = true
		d.Hosts = append(d.Hosts, saved{Profile: p})
	}
	if x.Version == 2 {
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
		if !seen[id] {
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
	return d, nil
}
func backupDir(dir string) string { return filepath.Join(dir, "Backups") }
func legacyPath(dir, id string) string {
	if id != "M5" && id != "M4" && id != "M3.1" && id != "M3" && id != "M2.1" {
		return ""
	}
	return filepath.Join(filepath.Dir(dir), "Desktop-"+id, "workspace.db")
}
func (b *Backend) Backups() ([]BackupInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return nil, locked
	}
	var rows []BackupInfo
	entries, e := os.ReadDir(backupDir(b.dir))
	if e != nil && !os.IsNotExist(e) {
		return nil, corrupt
	}
	for _, f := range entries {
		key, ok := strings.CutSuffix(f.Name(), ".yvb")
		if !ok || !idPattern.MatchString(key) {
			continue
		}
		if s, e := f.Info(); e == nil && s.Mode().IsRegular() {
			rows = append(rows, BackupInfo{key, s.ModTime().UnixMilli()})
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].At > rows[j].At })
	for _, id := range []string{"M5", "M4", "M3.1", "M3", "M2.1"} {
		if s, e := os.Lstat(legacyPath(b.dir, id)); e == nil && s.Mode().IsRegular() {
			rows = append(rows, BackupInfo{id, s.ModTime().UnixMilli()})
		}
	}
	return rows, nil
}
func writeSnapshot(dir string, d book) (string, error) { return writeBackup(dir, d, false) }
func writeBackup(dir string, d book, include bool) (string, error) {
	id := randomID()
	x := snapshotOf(d)
	if include && len(d.Bills) > 0 {
		x.Version = 2
		x.Bills = maps.Clone(d.Bills)
	}
	if _, e := x.restore(book{}); e != nil {
		return "", e
	}
	raw, e := json.Marshal(x)
	if e != nil {
		return "", corrupt
	}
	defer clear(raw)
	v := vault{key: make([]byte, 32)}
	defer v.close()
	rand.Read(v.key)
	k, e := wrap(v.key, false)
	if e != nil {
		return "", corrupt
	}
	g, e := v.aead()
	if e != nil {
		return "", corrupt
	}
	data, e := json.Marshal(envelope{k, g.Seal(nil, nil, raw, []byte("YamiVPS/backup/1/"+id))})
	if e != nil || os.MkdirAll(backupDir(dir), 0700) != nil {
		return "", corrupt
	}
	file := filepath.Join(backupDir(dir), id+".yvb")
	if !localSafe(file) {
		return "", unsafePath
	}
	f, e := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return "", corrupt
	}
	_, e = f.Write(data)
	if e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil || closeErr != nil {
		_ = os.Remove(file)
		return "", corrupt
	}
	verified, e := readSnapshot(dir, id)
	if e != nil || verified.Version != x.Version || !reflect.DeepEqual(verified.Bills, x.Bills) {
		return "", corrupt
	}
	if _, e = verified.restore(book{}); e != nil {
		return "", corrupt
	}
	return id, nil
}
func readSnapshot(dir, id string) (snapshot, error) {
	var x snapshot
	var pack envelope
	label := "YamiVPS/backup/1/" + id
	if legacyPath(dir, id) != "" {
		path := legacyPath(dir, id)
		if !localSafe(path) {
			return x, corrupt
		}
		st, e := os.Stat(path)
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
		label = aad
	} else {
		if !idPattern.MatchString(id) {
			return x, invalid
		}
		name := filepath.Join(backupDir(dir), id+".yvb")
		if !localSafe(name) {
			return x, corrupt
		}
		st, e := os.Stat(name)
		if e != nil || !st.Mode().IsRegular() || st.Size() > 4<<20 {
			return x, corrupt
		}
		raw, e := os.ReadFile(name)
		if e != nil || json.Unmarshal(raw, &pack) != nil {
			return x, corrupt
		}
	}
	k, e := wrap(pack.Wrapped, true)
	if e != nil || len(k) != 32 {
		return x, corrupt
	}
	v := vault{key: k}
	defer v.close()
	g, e := v.aead()
	if e != nil {
		return x, corrupt
	}
	plain, e := g.Open(nil, nil, pack.Body, []byte(label))
	if e != nil {
		return x, corrupt
	}
	defer clear(plain)
	if legacyPath(dir, id) != "" {
		var d book
		if json.Unmarshal(plain, &d) != nil {
			return x, corrupt
		}
		d.Alerts = AlertConfig{}
		x = snapshotOf(d)
	} else {
		dec := json.NewDecoder(bytes.NewReader(plain))
		dec.DisallowUnknownFields()
		if dec.Decode(&x) != nil || !json.Valid(plain) {
			return snapshot{}, corrupt
		}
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
}

func (b *Backend) backupReview(id string, x snapshot) (BackupReview, error) {
	if _, e := x.restore(b.data.book); e != nil {
		return BackupReview{}, e
	}
	raw, e := json.Marshal(x)
	if e != nil {
		return BackupReview{}, corrupt
	}
	defer clear(raw)
	return BackupReview{b.billVersion("restore:" + id + ":" + digest(raw)), x.Version == 2, len(b.data.Bills), len(x.Bills)}, nil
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
	if len(b.tabs) > 0 || len(b.data.Transfers) > 0 {
		b.mu.Unlock()
		return errors.New("请先断开全部会话并处理未完成的传输")
	}
	b.busy = true
	epoch := b.epoch
	ctx, cancel := context.WithTimeout(b.ctx, 80*time.Second)
	defer cancel()
	b.mu.Unlock()
	ok := b.verify(ctx)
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
	d.Events = append([]Event{{b.now().UnixMilli(), "", "恢复配置", "已清除信任，需重新核对"}}, d.Events...)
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
	b.isolated = nil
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
