package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pkg/sftp"
	rt "github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/sys/windows"
)

const maxTransfer = 1 << 30

var unsafePath = errors.New("仅支持个人 YamiVPS 目录内的普通文件。请检查名称、链接、权限和大小")
var exists = errors.New("目标已存在，或没有权限核实目标。请选择其他名称")

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func revision(f os.FileInfo, hash string) string {
	return digest([]byte(fmt.Sprintf("%d/%d/%d/%s", f.Size(), f.ModTime().Unix(), f.Mode(), hash)))
}

var device = regexp.MustCompile("(?i)^(con|prn|aux|nul|conin[$]|conout[$]|(com|lpt)[0-9¹²³]) *([.]|$)")

func portable(s string) bool {
	if device.MatchString(s) {
		return false
	}
	return legalName(s) && filepath.IsLocal(s) && len(s) <= 180 && !strings.ContainsAny(s, ":*?\"<>|") && strings.Trim(s, " .") == s
}
func localSafe(file string) bool {
	if !filepath.IsAbs(file) || len(filepath.VolumeName(file)) != 2 || filepath.Clean(file) != file || !portable(filepath.Base(file)) {
		return false
	}
	for dir := file; ; dir = filepath.Dir(dir) {
		u, e := windows.UTF16PtrFromString(dir)
		if e != nil {
			return false
		}
		attr, e := windows.GetFileAttributes(u)
		if e != nil {
			if dir != file || !errors.Is(e, windows.ERROR_FILE_NOT_FOUND) {
				return false
			}
		} else if attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return false
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	return true
}
func (b *Backend) pickSource(p *proposal) error {
	if b.ui == nil {
		return restricted
	}
	f, e := rt.OpenFileDialog(b.ui, rt.OpenDialogOptions{Title: "选择上传源文件 · 最多 1 GiB"})
	if e != nil || f == "" {
		return cancelled
	}
	if !localSafe(f) || private(filepath.ToSlash(f)) {
		return unsafePath
	}
	p.local = f
	if p.req.Name == "" {
		p.req.Name = filepath.Base(f)
	}
	if !portable(p.req.Name) || private("/"+p.req.Name) {
		return unsafePath
	}
	return nil
}
func checkFileRequest(h saved, p *proposal) error {
	r := p.req
	if r.Kind != "file" || h.Admin == "" || h.Admin == "root" || !namePattern.MatchString(h.Admin) || !safePath(r.Target) || private(r.Target) {
		return restricted
	}
	home := "/home/" + h.Admin + "/YamiVPS"
	if p.replacing() {
		if !r.Exclusive || path.Dir(r.Target) != home || !portable(path.Base(r.Target)) || r.Name != "" || len(r.Revision) != 64 || len(r.Content) > 65536 || !utf8.ValidString(r.Content) || strings.ContainsRune(r.Content, 0) {
			return restricted
		}
		p.Title = "原地保存"
		if r.Action == "rollback" {
			if !idPattern.MatchString(r.Ref) || r.Content != "" {
				return invalid
			}
			p.Title = "恢复备份"
		}
		return nil
	}
	title := map[string]string{"upload": "上传新文件", "new": "新建文本文件", "edit": "另存编辑副本", "rename": "重命名文件", "trash": "移入回收区", "restore": "恢复文件"}[r.Action]
	if title == "" || len(r.Revision) > 64 || len(r.Content) > 65536 || !utf8.ValidString(r.Content) || strings.ContainsRune(r.Content, 0) {
		return invalid
	}
	if r.Action == "upload" || r.Action == "new" {
		if r.Target != home {
			return restricted
		}
	} else {
		src := path.Base(r.Target)
		if path.Dir(r.Target) != home {
			return restricted
		}
		if r.Action == "restore" {
			if !strings.HasPrefix(src, ".yv-trash-") || len(src) < 43 || !idPattern.MatchString(src[10:42]) || src[42] != '-' {
				return invalid
			}
			p.req.Name = src[43:]
		} else if !portable(src) {
			return restricted
		}
		if r.Action == "edit" && len(r.Revision) != 64 {
			return conflict
		}
		if r.Action == "trash" {
			if len(src) > 128 {
				return invalid
			}
			p.req.Name = ".yv-trash-" + p.Code + "-" + src
		}
	}
	if r.Action != "trash" && !(r.Action == "upload" && r.Name == "") && (!portable(p.req.Name) || private("/"+p.req.Name)) {
		return unsafePath
	}
	p.Title = title
	return nil
}
func withSFTP(ctx context.Context, h saved, admin bool, fn func(*sftp.Client) error) (err error) {
	mode := "sftp"
	if admin {
		mode = "writefiles"
	}
	ctx, end := context.WithCancel(ctx)
	defer end()
	ch, e := dial(ctx, h, mode, "")
	if e != nil {
		return e
	}
	defer ch.cleanup()
	in, e := ch.cmd.StdinPipe()
	if e != nil {
		return fileError
	}
	out, e := ch.cmd.StdoutPipe()
	if e != nil {
		return fileError
	}
	if ch.cmd.Start() != nil {
		return fileError
	}
	defer func() {
		in.Close()
		end()
		_ = ch.cmd.Wait()
		if ch.failure() == changed {
			err = changed
		}
	}()
	client, e := sftp.NewClientPipe(out, in)
	if e != nil {
		return fileError
	}
	defer client.Close()
	return fn(client)
}
func checkBase(c *sftp.Client, h saved) (string, error) {
	home := "/home/" + h.Admin
	root := home + "/YamiVPS"
	actual, e := c.Getwd()
	if e != nil || actual != home {
		return "", unsafePath
	}
	var uid uint32
	for _, p := range []string{home, root} {
		canon, e := c.RealPath(p)
		if e != nil || canon != p {
			return "", unsafePath
		}
		fi, e := c.Lstat(p)
		if e != nil || !fi.IsDir() || fi.Mode().Perm()&0022 != 0 {
			return "", unsafePath
		}
		stat, ok := fi.Sys().(*sftp.FileStat)
		if !ok || stat.UID == 0 {
			return "", unsafePath
		}
		if p == home {
			uid = stat.UID
		} else if stat.UID != uid || fi.Mode().Perm()&0007 != 0 {
			return "", unsafePath
		}
	}
	return root, nil
}
func remoteRegular(c *sftp.Client, p string) (os.FileInfo, error) {
	if !safePath(p) || private(p) {
		return nil, unsafePath
	}
	canon, e := c.RealPath(p)
	if e != nil || canon != p {
		return nil, unsafePath
	}
	st, e := c.Lstat(p)
	if e != nil || !st.Mode().IsRegular() || st.Size() < 0 || st.Size() > maxTransfer {
		return nil, unsafePath
	}
	return st, nil
}

type srcFile interface {
	io.Reader
	io.Closer
	Stat() (os.FileInfo, error)
}

func openSource(c *sftp.Client, p *proposal) (srcFile, error) {
	if p.req.Action == "upload" {
		if !localSafe(p.local) {
			return nil, unsafePath
		}
		f, e := os.Open(p.local)
		if e != nil {
			return nil, fileError
		}
		return f, nil
	}
	if _, e := remoteRegular(c, p.req.Target); e != nil {
		return nil, e
	}
	f, e := c.Open(p.req.Target)
	if e != nil {
		return nil, fileError
	}
	return f, nil
}
func streamCopy(ctx context.Context, dst io.Writer, src io.Reader, total int64, notify func(string)) (string, error) {
	if total < 0 || total > maxTransfer {
		return "", unsafePath
	}
	sum := sha256.New()
	w := io.MultiWriter(dst, sum)
	buf := make([]byte, 128*1024)
	var n int64
	var update time.Time
	for {
		if ctx.Err() != nil {
			return "", cancelled
		}
		count, e := src.Read(buf)
		if count > 0 {
			n += int64(count)
			if n > total {
				return "", conflict
			}
			if _, err := w.Write(buf[:count]); err != nil {
				return "", fileError
			}
			if notify != nil && time.Since(update) > 150*time.Millisecond {
				notify(fmt.Sprintf("传输 %d%% · %d / %d KiB", n*100/max(total, 1), n/1024, total/1024))
				update = time.Now()
			}
		}
		if e == io.EOF {
			break
		}
		if e != nil {
			return "", fileError
		}
	}
	if n != total {
		return "", conflict
	}
	return fmt.Sprintf("%x", sum.Sum(nil)), nil
}
func fingerprintSource(ctx context.Context, c *sftp.Client, p *proposal) (string, int64, error) {
	f, e := openSource(c, p)
	if e != nil {
		return "", 0, e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() {
		return "", 0, unsafePath
	}
	if p.req.Action != "upload" {
		parent, err := c.Lstat(path.Dir(p.req.Target))
		if err != nil {
			return "", 0, unsafePath
		}
		owner, ok := parent.Sys().(*sftp.FileStat)
		meta, known := info.Sys().(*sftp.FileStat)
		if !ok || !known || meta.UID != owner.UID || meta.UID == 0 || info.Mode().Perm()&0022 != 0 {
			return "", 0, unsafePath
		}
	}
	sum, e := streamCopy(ctx, io.Discard, f, info.Size(), nil)
	if e != nil {
		return "", 0, e
	}
	return revision(info, sum), info.Size(), nil
}
func prepareFile(ctx context.Context, h saved, p *proposal) error {
	return withSFTP(ctx, h, true, func(c *sftp.Client) error {
		root, e := checkBase(c, h)
		if e != nil {
			return e
		}
		if p.replacing() {
			return prepareReplace(ctx, c, p)
		}
		dest := root + "/" + p.req.Name
		if _, e = c.Lstat(dest); !os.IsNotExist(e) {
			return exists
		}
		source := p.req.Target
		if p.req.Action != "new" {
			p.before, p.size, e = fingerprintSource(ctx, c, p)
			if e != nil {
				return e
			}
			if p.req.Action == "edit" && p.before != p.req.Revision {
				return conflict
			}
		}
		if p.req.Action == "new" || p.req.Action == "edit" {
			p.size = int64(len(p.req.Content))
		}
		if p.req.Action == "upload" {
			source = p.local
			p.job = transfer{ID: p.Code, Host: h.ID, Signature: binding(h), Local: p.local, Remote: dest, Size: p.size, Source: p.before, Upload: true, At: time.Now().UnixMilli()}
		}
		p.Target = dest
		p.Detail = fmt.Sprintf("来源 %s · %d 字节。禁止覆盖现有文件。", source, p.size)
		if p.req.Action == "edit" {
			p.Detail += "原稿保留在原路径。"
		}
		return nil
	})
}
func applyFile(ctx context.Context, h saved, p *proposal, mark func() error, report func(string)) error {
	return withSFTP(ctx, h, true, func(c *sftp.Client) error {
		dir, e := checkBase(c, h)
		if e != nil {
			return e
		}
		r := p.req
		if p.replacing() {
			return applyReplace(ctx, c, h, p, mark, report)
		}
		if r.Action == "upload" {
			return uploadFile(ctx, c, h, p, mark, report, false)
		}
		dest := dir + "/" + r.Name
		if dest != p.Target {
			return conflict
		}
		if _, e = c.Lstat(dest); !os.IsNotExist(e) {
			return exists
		}
		if r.Action != "new" {
			sig, _, e := fingerprintSource(ctx, c, p)
			if e != nil {
				return e
			}
			if sig != p.before {
				return conflict
			}
		}
		if ctx.Err() != nil {
			return cancelled
		}
		if r.Action == "rename" || r.Action == "trash" || r.Action == "restore" {
			if e = mark(); e != nil {
				return e
			}
			if c.Rename(r.Target, dest) != nil {
				return unknown
			}
			after := &proposal{req: Intent{Action: "read", Target: dest}}
			sig, _, e := fingerprintSource(ctx, c, after)
			if e != nil || sig != p.before {
				return unknown
			}
			if _, e = c.Lstat(r.Target); !os.IsNotExist(e) {
				return unknown
			}
			return nil
		}
		src := bytes.NewBufferString(r.Content)
		if _, ok := c.HasExtension("hardlink@openssh.com"); !ok {
			return errors.New("服务端不支持安全创建副本，已停止")
		}
		tmp := dir + "/.yv-part-" + p.Code
		if e = mark(); e != nil {
			return e
		}
		out, e := c.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
		if e != nil {
			return fileError
		}
		defer c.Remove(tmp)
		if out.Chmod(0600) != nil {
			out.Close()
			return fileError
		}
		sum, e := streamCopy(ctx, out, src, p.size, report)
		if out.Close() != nil || e != nil {
			return fileError
		}
		report("正在回读并核对 SHA-256")
		if e = checkDigest(ctx, c, tmp, p.size, sum); e != nil {
			return e
		}
		if r.Action == "edit" {
			sig, _, e := fingerprintSource(ctx, c, p)
			if e != nil || sig != p.before {
				return conflict
			}
		}
		if _, e = checkBase(c, h); e != nil || ctx.Err() != nil {
			return cancelled
		}
		if c.Link(tmp, dest) != nil {
			return unknown
		}
		return checkDigest(ctx, c, dest, p.size, sum)
	})
}
func checkDigest(ctx context.Context, c *sftp.Client, p string, size int64, sum string) error {
	if _, e := remoteRegular(c, p); e != nil {
		return e
	}
	f, e := c.Open(p)
	if e != nil {
		return fileError
	}
	defer f.Close()
	got, e := streamCopy(ctx, io.Discard, f, size, nil)
	if e != nil || got != sum {
		return conflict
	}
	return nil
}
func readEvidence(t *tab, r Record) (string, error) {
	ctx, cancel := context.WithTimeout(t.ctx, 15*time.Second)
	defer cancel()
	dest := "/home/" + t.Admin + "/YamiVPS/" + r.Destination
	if r.Desired == "replace" || r.Desired == "rollback" {
		dest = r.Target
	}
	var msg string
	e := withSFTP(ctx, t.saved, false, func(c *sftp.Client) error {
		info, e := remoteRegular(c, dest)
		if e != nil {
			return e
		}
		msg = fmt.Sprintf("目标当前存在 · %d 字节 · %s", info.Size(), info.Mode())
		return nil
	})
	return msg, e
}

// A private drop directory is often inaccessible to the daily account. Require
// separate consent for each read; no writable shell is created by this path.
func (b *Backend) ReviewFiles(id, token, name string) (Listing, error) {
	if name != "" && (!portable(name) || private("/"+name)) {
		return Listing{}, unsafePath
	}
	t, ctx, e := b.beginJob(id, token, adminJobMode)
	if e != nil {
		return Listing{}, e
	}
	var v Listing
	if t.Admin == "root" {
		e = restricted
	} else {
		prompt, stop := context.WithTimeout(ctx, 80*time.Second)
		if !b.verify(prompt) || prompt.Err() != nil {
			e = denied
		}
		stop()
	}
	if e == nil {
		read, stop := context.WithTimeout(ctx, 20*time.Second)
		e = withSFTP(read, t.saved, true, func(c *sftp.Client) error {
			root, e := checkBase(c, t.saved)
			if e != nil {
				return e
			}
			if name != "" {
				root += "/" + name
			}
			v, e = browse(read, c, root, name != "")
			return e
		})
		stop()
	}
	b.mu.Lock()
	b.busy = false
	if b.tabs[id] == t && t.Token == token {
		if ctx.Err() != nil {
			e = cancelled
		}
		t.cancelWork()
	}
	b.mu.Unlock()
	if err := b.finish(t, token, "单次读取管理目录", e); err != nil {
		return Listing{}, err
	}
	return v, nil
}
