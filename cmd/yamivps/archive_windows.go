package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"
	"github.com/Ymakercc/YamiVPS/internal/storage"
)

const pendingLimit = 500
const unknownStatus = "结果未知"

var archiveFailed = errors.New("加密归档未完成，请保留原件并检查备份目录权限和空间")

// The new intent counts as pending until a receipt arrives. Recent completed
// records have their own budget and cannot consume a pending slot.
func retainChanges(old []Record, next Record, cutoff int64) ([]Record, error) {
	keep := []Record{next}
	pending, recent := 1, 0
	for _, r := range old {
		if r.Status == unknownStatus {
			pending++
			if pending > pendingLimit {
				return nil, errors.New("待核实记录过多，已停止提交。请在安全中心核对后归档")
			}
		} else {
			if recent >= 199 || r.At <= cutoff {
				continue
			}
			recent++
		}
		keep = append(keep, r)
	}
	return keep, nil
}

type archiveEntry struct {
	Format     string
	ArchivedAt int64
	Original   Record
}

// The configuration backup omits Changes. Preserve the entire immutable
// record separately under the current Windows user's DPAPI protection.
func archiveRecord(dir string, record Record, at int64) error {
	base := backupDir(dir)
	if !fileops.LocalSafe(base) || os.MkdirAll(base, 0700) != nil || !fileops.LocalSafe(base) {
		return archiveFailed
	}
	plain, err := json.Marshal(archiveEntry{"YamiVPS/unknown/v1", at, record})
	if err != nil {
		return archiveFailed
	}
	defer clear(plain)
	sealed, err := storage.Wrap(plain, false)
	if err != nil {
		return archiveFailed
	}
	// A failed workspace commit can leave a valid extra copy. Retry never
	// overwrites a prior archive, even after an interrupted save.
	dst := filepath.Join(base, randomID()+".yva")
	err = publishChecked(dst, sealed, func(raw []byte) bool {
		decoded, e := storage.Wrap(raw, true)
		defer clear(decoded)
		return e == nil && bytes.Equal(plain, decoded)
	})
	if err != nil {
		return archiveFailed
	}
	return nil
}

// Require an offline workspace so in-flight actions cannot be archived.
// An archive is never a successful receipt or a source of rollback rights.
func (b *Backend) ArchiveUnknown(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() || b.busy || len(b.tabs) != 0 || !idPattern.MatchString(id) {
		return denied
	}
	find := func() int {
		index := -1
		for i, r := range b.data.Changes {
			if r.ID != id {
				continue
			}
			if index >= 0 || r.Status != unknownStatus {
				return -1
			}
			index = i
		}
		return index
	}
	i := find()
	if i < 0 {
		return stale
	}
	r, workspace, epoch := b.data.Changes[i], b.data, b.epoch
	b.busy = true
	ctx, cancel := context.WithTimeout(b.ctx, 80*time.Second)
	defer cancel()
	b.mu.Unlock()
	ok := b.verify(ctx)
	b.mu.Lock()
	b.busy = false
	if !ok || ctx.Err() != nil || !b.alive() || workspace != b.data || epoch != b.epoch || len(b.tabs) != 0 {
		return denied
	}
	i = find()
	if i < 0 || b.data.Changes[i] != r {
		return stale
	}
	if err := archiveRecord(b.dir, r, b.now().UnixMilli()); err != nil {
		return err
	}
	if !b.alive() || ctx.Err() != nil {
		return denied
	}
	b.data.Changes = slices.Delete(slices.Clone(b.data.Changes), i, i+1)
	// audit persists both the deletion and event; a failed save locks the
	// workspace and leaves the prior database image authoritative.
	return b.audit(r.Host, "归档待核实操作", "已加密保留，原结果未知")
}
