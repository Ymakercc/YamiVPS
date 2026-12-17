package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/pkg/sftp"

	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"
)

var (
	exclusiveRequired = errors.New("仅可替换独占使用的普通文本。共享目录、敏感文件或不支持安全替换的服务器请另存副本")
	busyFile          = errors.New("文件有写入锁，已停止。请先确认没有其他写入或中断的操作")
	badBackup         = errors.New("备份无法创建或校验失败，原文件未替换")
)

type fileIdentity struct {
	Mode     os.FileMode
	UID, GID uint32
}

func fileOwner(fi os.FileInfo) (fileIdentity, error) {
	s, ok := fi.Sys().(*sftp.FileStat)
	if !ok || !fi.Mode().IsRegular() || fi.Mode()&^os.ModePerm != 0 || fi.Mode().Perm()&0133 != 0 || s.UID == 0 {
		return fileIdentity{}, exclusiveRequired
	}
	return fileIdentity{fi.Mode().Perm(), s.UID, s.GID}, nil
}
func (p *proposal) replacing() bool         { return p.req.Action == "replace" || p.req.Action == "rollback" }
func backupPath(target, code string) string { return path.Dir(target) + "/.yv-backup-" + code }
func supportsReplace(extension func(string) (string, bool)) bool {
	_, rename := extension("posix-rename@openssh.com")
	_, sync := extension("fsync@openssh.com")
	return rename && sync
}
func checkOverwrite(c *sftp.Client, target string) (fileIdentity, error) {
	if !supportsReplace(c.HasExtension) {
		return fileIdentity{}, exclusiveRequired
	}
	parent, e := c.Lstat(path.Dir(target))
	if e != nil || !parent.IsDir() {
		return fileIdentity{}, fileops.ErrUnsafePath
	}
	f, e := remoteRegular(c, target)
	if e != nil || f.Size() > 65536 {
		return fileIdentity{}, exclusiveRequired
	}
	meta, e := fileOwner(f)
	owner, ok := parent.Sys().(*sftp.FileStat)
	if e != nil || !ok || owner.UID != meta.UID || meta.Mode&0111 != 0 || meta.Mode&0600 != 0600 {
		return fileIdentity{}, exclusiveRequired
	}
	return meta, nil
}
func readOriginal(ctx context.Context, c *sftp.Client, p *proposal) (Listing, error) {
	v, e := browse(ctx, c, p.req.Target, true)
	if e != nil || v.Revision != p.req.Revision {
		return Listing{}, conflict
	}
	m, e := checkOverwrite(c, p.req.Target)
	if e != nil {
		return Listing{}, e
	}
	if p.original.Mode != 0 && p.original != m {
		return Listing{}, conflict
	}
	p.original = m
	return v, nil
}
func (b *Backend) bindBackup(t *tab, token string, p *proposal) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.match(t.ID, token) != t {
		return stale
	}
	for _, r := range b.data.Changes {
		if r.ID == p.req.Ref && r.Host == t.ID && r.Signature == binding(t.saved) && r.Target == p.req.Target && r.Status == "已核实" && r.WrittenRevision != "" && r.BackupHash != "" && r.WrittenHash != "" && idPattern.MatchString(r.ID) {
			p.rollback = r
			return nil
		}
	}
	return restricted
}
func prepareReplace(ctx context.Context, c *sftp.Client, p *proposal) error {
	v, e := readOriginal(ctx, c, p)
	if e != nil {
		return e
	}
	p.before = v.Revision
	p.backupHash = digest([]byte(v.Text))
	if p.req.Action == "rollback" {
		prev := p.rollback
		if prev.ID == "" || prev.WrittenHash != p.backupHash || prev.WrittenRevision != v.Revision {
			return conflict
		}
		file := backupPath(p.req.Target, prev.ID)
		old, e := browse(ctx, c, file, true)
		if e != nil || digest([]byte(old.Text)) != prev.BackupHash {
			return badBackup
		}
		info, e := remoteRegular(c, file)
		if e != nil {
			return badBackup
		}
		m, e := fileOwner(info)
		if e != nil || m.UID != p.original.UID || m.Mode != 0600 {
			return badBackup
		}
		p.CurrentText, p.BackupText = v.Text, old.Text
		p.req.Content = old.Text
	}
	if v.Text == p.req.Content {
		return errors.New("文件内容没有变化")
	}
	p.size = int64(len(p.req.Content))
	p.Target = p.req.Target
	p.Detail = fmt.Sprintf("原件 %d 字节 → %d 字节 · 权限 %04o。替换前保留独立备份。其他程序写入时请取消并另存。", len(v.Text), p.size, p.original.Mode)
	return nil
}

// Each file is created exclusively and synchronized before it can be published.
func stagedText(ctx context.Context, c *sftp.Client, name, content string, m fileIdentity) error {
	if ctx.Err() != nil {
		return cancelled
	}
	f, e := c.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if e != nil {
		return fileops.ErrFile
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
			_ = c.Remove(name)
		}
	}()
	if f.Chmod(0600) != nil {
		return fileops.ErrFile
	}
	info, e := f.Stat()
	if e != nil {
		return fileops.ErrFile
	}
	stat, known := info.Sys().(*sftp.FileStat)
	if !known || stat.UID != m.UID {
		return fileops.ErrUnsafePath
	}
	if stat.GID != m.GID && f.Chown(int(m.UID), int(m.GID)) != nil {
		return fileops.ErrUnsafePath
	}
	sum, e := fileops.Copy(ctx, f, strings.NewReader(content), int64(len(content)), nil)
	if e != nil || f.Chmod(m.Mode) != nil || f.Sync() != nil || f.Close() != nil {
		return fileops.ErrFile
	}
	if e = checkDigest(ctx, c, name, int64(len(content)), sum); e != nil {
		return e
	}
	fi, e := remoteRegular(c, name)
	if e != nil {
		return e
	}
	actual, e := fileOwner(fi)
	if e != nil || actual != m {
		return fileops.ErrUnsafePath
	}
	ok = true
	return nil
}

// The exclusive marker serializes cooperating YamiVPS writers. POSIX rename
// does not provide compare-and-swap against unrelated processes.
func applyReplace(ctx context.Context, c *sftp.Client, h saved, p *proposal, mark func() error, report func(string)) error {
	target := p.req.Target
	if !p.req.Exclusive || !p.replacing() || p.Target != target || p.before != p.req.Revision {
		return restricted
	}
	orig, e := readOriginal(ctx, c, p)
	if e != nil {
		return e
	}
	if digest([]byte(orig.Text)) != p.backupHash {
		return conflict
	}
	if p.req.Action == "rollback" {
		if e = checkDigest(ctx, c, backupPath(target, p.rollback.ID), p.size, p.rollback.BackupHash); e != nil {
			return badBackup
		}
	}
	if e = mark(); e != nil {
		return e
	}
	dir := path.Dir(target)
	lock := dir + "/.yv-lock-" + digest([]byte(path.Base(target)))
	guard, e := c.OpenFile(lock, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
	if e != nil {
		return busyFile
	}
	defer c.Remove(lock)
	if guard.Close() != nil {
		return fileops.ErrFile
	}
	if _, e = readOriginal(ctx, c, p); e != nil {
		return e
	}
	report("正在建立并回读备份")
	backup := backupPath(target, p.Code)
	bm := p.original
	bm.Mode = 0600
	if e = stagedText(ctx, c, backup, orig.Text, bm); e != nil {
		return badBackup
	}
	tmp := dir + "/.yv-save-" + p.Code
	report("正在核实临时文件、所有者和权限")
	if e = stagedText(ctx, c, tmp, p.req.Content, p.original); e != nil {
		return e
	}
	defer c.Remove(tmp)
	if _, e = checkBase(c, h); e != nil {
		return e
	}
	if e = checkDigest(ctx, c, backup, int64(len(orig.Text)), p.backupHash); e != nil {
		return badBackup
	}
	if _, e = readOriginal(ctx, c, p); e != nil {
		return e
	}
	if ctx.Err() != nil {
		return cancelled
	}
	p.publishing = true
	if c.PosixRename(tmp, target) != nil {
		return unknown
	}
	after, e := browse(ctx, c, target, true)
	if e != nil || after.Text != p.req.Content {
		return unknown
	}
	meta, e := checkOverwrite(c, target)
	if e != nil || meta != p.original {
		return unknown
	}
	p.writtenRevision = after.Revision
	return nil
}
