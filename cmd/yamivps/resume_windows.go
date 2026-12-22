package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/sys/windows"

	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"
	"github.com/Ymakercc/YamiVPS/internal/storage"
)

// Persist only metadata in the encrypted vault. The renderer never supplies
// either the original local path or the name of a partial file on resume.
type transfer struct {
	ID, Host, Signature, Local, Remote, Source string
	Size, At                                   int64
	Upload                                     bool
}
type TransferInfo struct {
	ID, Host, Name string
	Size, At       int64
	Upload         bool
}

func (j transfer) info() TransferInfo {
	return TransferInfo{j.ID, j.Host, path.Base(j.Remote), j.Size, j.At, j.Upload}
}
func (j transfer) part() string {
	if j.Upload {
		return path.Dir(j.Remote) + "/.yv-part-" + j.ID
	}
	return filepath.Join(filepath.Dir(j.Local), "yv-"+j.ID+".partial")
}
func (j transfer) valid(h saved) bool {
	if !idPattern.MatchString(j.ID) || h.ID != j.Host || binding(h) != j.Signature || !fileops.LocalSafe(j.Local) || !fileops.SafePath(j.Remote) || fileops.Private(j.Remote) || !fileops.Portable(path.Base(j.Remote)) || j.Size < 0 || j.Size > fileops.MaxTransfer {
		return false
	}
	if j.Upload {
		return h.canManage() && path.Dir(j.Remote) == "/home/"+h.Admin+"/YamiVPS"
	}
	return true
}
func (b *Backend) addTransfer(j transfer) error {
	if len(b.data.Transfers) >= 64 {
		return errors.New("未完成任务已达 64 项，请先处理旧任务")
	}
	b.data.Transfers = append(b.data.Transfers, j)
	return nil
}
func (b *Backend) removeTransfer(key string) {
	b.data.Transfers = slices.DeleteFunc(b.data.Transfers, func(j transfer) bool { return j.ID == key })
}
func (b *Backend) ForgetTransfer(id, token, key string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.match(id, token)
	if t == nil || t.pending || t.ticket != nil {
		return stale
	}
	for _, j := range b.data.Transfers {
		if j.ID == key && j.Host == id && j.Signature == binding(t.saved) {
			b.removeTransfer(key)
			return b.audit(id, "移除续传记录", "临时件未删除")
		}
	}
	return stale
}

// Never expose a prior endpoint, file path or source digest to the renderer.
type StaleTransfer struct {
	ID, Profile, Revision string
	At                    int64
	Upload                bool
}

func (b *Backend) staleTransfer(j transfer) (StaleTransfer, bool) {
	i := b.index(j.Host)
	if i < 0 || !idPattern.MatchString(j.ID) {
		return StaleTransfer{}, false
	}
	h := b.data.Hosts[i]
	current := binding(h)
	if current == j.Signature {
		return StaleTransfer{}, false
	}
	revision := digest([]byte(j.ID + "\x00" + j.Host + "\x00" + j.Signature + "\x00" + current + "\x00" + h.Name))
	return StaleTransfer{j.ID, h.Name, revision, j.At, j.Upload}, true
}

func (b *Backend) StaleTransfers() ([]StaleTransfer, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return nil, locked
	}
	var records []StaleTransfer
	for _, job := range b.data.Transfers {
		if row, ok := b.staleTransfer(job); ok {
			records = append(records, row)
		}
	}
	return records, nil
}

// Remove one obsolete metadata entry only. Do not open files or start a connection.
func (b *Backend) ForgetStaleTransfer(id, revision string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() || b.busy || len(b.tabs) != 0 {
		return denied
	}
	find := func() int {
		found := -1
		for i, j := range b.data.Transfers {
			if j.ID != id {
				continue
			}
			row, ok := b.staleTransfer(j)
			if found >= 0 || !ok || row.Revision != revision {
				return -1
			}
			found = i
		}
		return found
	}
	i := find()
	if i < 0 {
		return stale
	}
	job, epoch, workspace := b.data.Transfers[i], b.epoch, b.data
	b.busy = true
	ctx, cancel := context.WithTimeout(b.ctx, 80*time.Second)
	defer cancel()
	b.mu.Unlock()
	ok := b.verify(ctx)
	b.mu.Lock()
	b.busy = false
	if !ok || ctx.Err() != nil || !b.alive() || b.epoch != epoch || b.data != workspace || len(b.tabs) != 0 {
		return denied
	}
	i = find()
	if i < 0 || b.data.Transfers[i] != job {
		return stale
	}
	b.data.Transfers = slices.Delete(b.data.Transfers, i, i+1)
	return b.audit(job.Host, "移除失效续传记录", "临时件未删除")
}

func (p *proposal) resuming() bool {
	return p.req.Action == "resumeUpload" || p.req.Action == "resumeDownload"
}
func (b *Backend) bindTransfer(t *tab, token string, p *proposal) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.match(t.ID, token) != t {
		return stale
	}
	for _, j := range b.data.Transfers {
		if j.ID == p.req.Ref && j.Host == t.ID && j.Signature == binding(t.saved) && j.Upload == (p.req.Action == "resumeUpload") {
			p.job = j
			p.local = j.Local
			p.before = j.Source
			p.size = j.Size
			p.req = Intent{Kind: "file", Action: p.req.Action, Target: j.Remote, Ref: j.ID}
			if j.Upload {
				p.Title = "续传上传"
				p.Target = j.Remote
				p.req.Name = path.Base(j.Remote)
			} else {
				p.Title = "续传下载"
				p.Account = t.User
				if t.FilesUser != "" {
					p.Account = t.FilesUser
				}
				p.Target = j.Local
			}
			return nil
		}
	}
	return stale
}
func jobSource(ctx context.Context, c *sftp.Client, j transfer) (string, error) {
	if j.Upload {
		v, size, e := fingerprintSource(ctx, c, &proposal{local: j.Local, req: Intent{Action: "upload"}})
		if e != nil {
			return "", e
		}
		if size != j.Size {
			return "", conflict
		}
		return v, nil
	}
	st, e := remoteRegular(c, j.Remote)
	if e != nil || st.Size() != j.Size {
		return "", conflict
	}
	f, e := c.Open(j.Remote)
	if e != nil {
		return "", fileops.ErrFile
	}
	defer f.Close()
	hash, e := fileops.Copy(ctx, io.Discard, f, j.Size, nil)
	if e != nil {
		return "", e
	}
	after, e := f.Stat()
	if e != nil || revision(st, hash) != revision(after, hash) {
		return "", conflict
	}
	return revision(st, hash), nil
}
func localPart(f *os.File) (int64, error) {
	var stat windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &stat) != nil || stat.NumberOfLinks != 1 || stat.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return 0, fileops.ErrUnsafePath
	}
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() {
		return 0, fileops.ErrUnsafePath
	}
	return info.Size(), nil
}
func partSize(c *sftp.Client, j transfer) (int64, error) {
	if j.Upload {
		if _, e := c.Lstat(j.Remote); !os.IsNotExist(e) {
			return 0, exists
		}
		if _, e := c.Lstat(j.part()); os.IsNotExist(e) {
			return 0, nil
		}
		info, e := remoteRegular(c, j.part())
		if e != nil {
			return 0, e
		}
		base, e := c.Lstat(path.Dir(j.Remote))
		if e != nil {
			return 0, fileops.ErrUnsafePath
		}
		owner, ok := base.Sys().(*sftp.FileStat)
		m, e := fileOwner(info)
		if !ok || e != nil || m.UID != owner.UID || m.Mode != 0600 || info.Size() > j.Size {
			return 0, fileops.ErrUnsafePath
		}
		return info.Size(), nil
	}
	if !storage.PrivateDirectory(filepath.Dir(j.Local)) {
		return 0, unsafeDestination
	}
	if _, e := os.Lstat(j.Local); !os.IsNotExist(e) {
		return 0, exists
	}
	if !fileops.LocalSafe(j.part()) {
		return 0, fileops.ErrUnsafePath
	}
	f, e := os.Open(j.part())
	if os.IsNotExist(e) {
		return 0, nil
	}
	if e != nil {
		return 0, fileops.ErrFile
	}
	defer f.Close()
	if !storage.TrustedFile(f) {
		return 0, unsafeDestination
	}
	n, e := localPart(f)
	if e != nil || n > j.Size {
		return 0, fileops.ErrUnsafePath
	}
	return n, nil
}
func prepareResume(ctx context.Context, h saved, p *proposal) error {
	j := p.job
	if !j.valid(h) {
		return restricted
	}
	return withSFTP(ctx, h, j.Upload, func(c *sftp.Client) error {
		if j.Upload {
			if _, e := checkBase(c, h); e != nil {
				return e
			}
		}
		n, e := partSize(c, j)
		if e != nil {
			return e
		}
		p.offset = n
		src := j.Remote
		if j.Upload {
			src = j.Local
		}
		p.Detail = fmt.Sprintf("来源 %s。已暂存 %d / %d 字节。将复核源文件和已传部分，仅补齐缺失内容。", src, n, j.Size)
		return nil
	})
}
func resumeFile(ctx context.Context, h saved, p *proposal, mark func() error, report func(string)) error {
	j := p.job
	if !j.valid(h) {
		return restricted
	}
	return withSFTP(ctx, h, j.Upload, func(c *sftp.Client) error {
		if j.Upload {
			return uploadFile(ctx, c, h, p, mark, report, true)
		}
		return downloadFile(ctx, c, p, mark, report, true)
	})
}

// Compare the exact bytes already acknowledged by the destination. Keep the
// source advanced by that amount and hash the full source as copying proceeds.
func copyRemainder(ctx context.Context, dst io.Writer, part io.Reader, src io.Reader, n, total int64, report func(string)) (string, error) {
	if n < 0 || n > total || total > fileops.MaxTransfer {
		return "", conflict
	}
	all := sha256.New()
	source := io.TeeReader(src, all)
	if n > 0 {
		report("核对已传部分 SHA-256")
		a, e := fileops.Copy(ctx, io.Discard, io.LimitReader(source, n), n, nil)
		if e != nil {
			return "", e
		}
		b, e := fileops.Copy(ctx, io.Discard, io.LimitReader(part, n), n, nil)
		if e != nil || a != b {
			return "", conflict
		}
	}
	if ctx.Err() != nil {
		return "", cancelled
	}
	report(fmt.Sprintf("从第 %d 字节继续", n))
	_, e := fileops.Copy(ctx, dst, source, total-n, func(msg string) { report("剩余部分 · " + msg) })
	if e != nil {
		return "", e
	}
	if ctx.Err() != nil {
		return "", cancelled
	}
	return fmt.Sprintf("%x", all.Sum(nil)), nil
}
func uploadFile(ctx context.Context, c *sftp.Client, h saved, p *proposal, mark func() error, report func(string), resume bool) error {
	j := p.job
	if !j.valid(h) {
		return restricted
	}
	if _, e := checkBase(c, h); e != nil {
		return e
	}
	if _, ok := c.HasExtension("hardlink@openssh.com"); !ok {
		return restricted
	}
	n, e := partSize(c, j)
	if e != nil {
		return e
	}
	if n != p.offset {
		return conflict
	}
	report("正在重新核对上传源文件")
	rev, e := jobSource(ctx, c, j)
	if e != nil || rev != j.Source {
		return conflict
	}
	f, e := os.Open(j.Local)
	if e != nil {
		return fileops.ErrFile
	}
	defer f.Close()
	flags := os.O_CREATE | os.O_EXCL | os.O_RDWR
	if _, e = c.Lstat(j.part()); e == nil {
		if !resume {
			return exists
		}
		flags = os.O_RDWR | os.O_APPEND
	} else if !os.IsNotExist(e) {
		return fileops.ErrUnsafePath
	}
	if ctx.Err() != nil {
		return cancelled
	}
	if e = mark(); e != nil {
		return e
	}
	out, e := c.OpenFile(j.part(), flags)
	if e != nil {
		return fileops.ErrFile
	}
	defer out.Close()
	if flags&os.O_CREATE != 0 && out.Chmod(0600) != nil {
		return fileops.ErrFile
	}
	st, e := out.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() != n || st.Mode().Perm() != 0600 {
		return conflict
	}
	if _, e = out.Seek(n, io.SeekStart); e != nil {
		return fileops.ErrFile
	}
	hash, e := copyRemainder(ctx, out, io.NewSectionReader(out, 0, n), f, n, j.Size, report)
	if e != nil {
		return e
	}
	if _, ok := c.HasExtension("fsync@openssh.com"); ok && out.Sync() != nil {
		return fileops.ErrFile
	}
	if out.Close() != nil {
		return fileops.ErrFile
	}
	info, e := f.Stat()
	if e != nil || revision(info, hash) != j.Source {
		return conflict
	}
	report("正在核对完整上传文件")
	if e = checkDigest(ctx, c, j.part(), j.Size, hash); e != nil {
		return e
	}
	if _, e = checkBase(c, h); e != nil {
		return e
	}
	if ctx.Err() != nil {
		return cancelled
	}
	p.publishing = true
	if c.Link(j.part(), j.Remote) != nil {
		return unknown
	}
	if e = checkDigest(ctx, c, j.Remote, j.Size, hash); e != nil {
		return unknown
	}
	_ = c.Remove(j.part())
	return nil
}

var unsafeDestination = errors.New("保存位置的权限无法确认或允许其他账户写入，请重新选择当前用户的私有目录")

// Pin the exact partial file until the final non-replacing, handle-based rename.
// A pre-existing file is opened only during an explicitly authorized resume.
func openDownloadPart(name string, resume bool) (*os.File, error) {
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, unsafeDestination
	}
	mode := uint32(windows.CREATE_NEW)
	if resume {
		mode = windows.OPEN_EXISTING
	}
	h, err := windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE|windows.DELETE, 0, nil, mode, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, fileops.ErrFile
	}
	f := os.NewFile(uintptr(h), name)
	if !storage.TrustedFile(f) {
		f.Close()
		return nil, unsafeDestination
	}
	return f, nil
}
func downloadFile(ctx context.Context, c *sftp.Client, p *proposal, mark func() error, report func(string), resume bool) error {
	j := p.job
	parent, err := storage.PinDirectory(filepath.Dir(j.Local))
	if err != nil {
		return unsafeDestination
	}
	defer windows.CloseHandle(parent)
	n, e := partSize(c, j)
	if e != nil {
		return e
	}
	if n != p.offset {
		return conflict
	}
	if resume {
		report("正在重新核对远端源文件")
		sig, e := jobSource(ctx, c, j)
		if e != nil || sig != j.Source {
			return conflict
		}
	}
	src, e := c.Open(j.Remote)
	if e != nil {
		return fileops.ErrFile
	}
	defer src.Close()
	existing := false
	if _, e = os.Lstat(j.part()); e == nil {
		if !resume {
			return exists
		}
		existing = true
	} else if !os.IsNotExist(e) {
		return fileops.ErrUnsafePath
	}
	if ctx.Err() != nil {
		return cancelled
	}
	if e = mark(); e != nil {
		return e
	}
	if !storage.TrustedHandle(parent) {
		return unsafeDestination
	}
	out, e := openDownloadPart(j.part(), existing)
	if e != nil {
		return e
	}
	defer out.Close()
	if size, e := localPart(out); e != nil || size != n {
		return fileops.ErrUnsafePath
	}
	if _, err := out.Seek(n, io.SeekStart); err != nil {
		return fileops.ErrFile
	}
	sum, e := copyRemainder(ctx, out, io.NewSectionReader(out, 0, n), src, n, j.Size, report)
	if e != nil {
		return e
	}
	meta, e := remoteRegular(c, j.Remote)
	if e != nil || revision(meta, sum) != j.Source {
		return conflict
	}
	if out.Sync() != nil {
		return fileops.ErrFile
	}
	report("正在核对完整下载文件")
	got, e := fileops.Copy(ctx, io.Discard, io.NewSectionReader(out, 0, j.Size), j.Size, nil)
	if e != nil || got != sum {
		return conflict
	}
	if size, e := localPart(out); e != nil || size != j.Size {
		return conflict
	}
	if !storage.TrustedHandle(parent) || !storage.TrustedFile(out) || !fileops.LocalSafe(j.Local) || !fileops.LocalSafe(j.part()) {
		return unsafeDestination
	}
	if ctx.Err() != nil {
		return cancelled
	}
	p.publishing = true
	if publishByHandle(out, j.Local) != nil {
		return exists
	}
	return nil
}
func (b *Backend) startDownload(ctx context.Context, t *tab, token, local, remote string, size, modified int64) error {
	j := transfer{ID: randomID(), Host: t.ID, Signature: binding(t.saved), Local: local, Remote: remote, Size: size, At: time.Now().UnixMilli()}
	if !j.valid(t.saved) {
		return restricted
	}
	return withSFTP(ctx, t.saved, false, func(c *sftp.Client) error {
		info, e := remoteRegular(c, remote)
		if e != nil || info.Size() != size || info.ModTime().UnixMilli() != modified {
			return conflict
		}
		report := func(msg string) { b.progress(t, token, msg) }
		report("正在生成源文件 SHA-256")
		j.Source, e = jobSource(ctx, c, j)
		if e != nil {
			return e
		}
		mark := func() error {
			b.mu.Lock()
			defer b.mu.Unlock()
			if b.match(t.ID, token) != t || ctx.Err() != nil {
				return stale
			}
			if e := b.addTransfer(j); e != nil {
				return e
			}
			return b.audit(t.ID, "下载任务", "已登记")
		}
		if e = downloadFile(ctx, c, &proposal{job: j}, mark, report, false); e != nil {
			return e
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.match(t.ID, token) != t {
			return stale
		}
		b.removeTransfer(j.ID)
		return b.audit(t.ID, "下载任务", "已核实")
	})
}
