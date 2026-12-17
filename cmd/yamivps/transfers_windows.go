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
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pkg/sftp"
	rt "github.com/wailsapp/wails/v2/pkg/runtime"

	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"
	sshclient "github.com/Ymakercc/YamiVPS/internal/ssh"
)

var exists = errors.New("目标已存在，或没有权限核实目标。请选择其他名称")

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func revision(f os.FileInfo, hash string) string {
	return digest([]byte(fmt.Sprintf("%d/%d/%d/%s", f.Size(), f.ModTime().Unix(), f.Mode(), hash)))
}

func (b *Backend) pickSource(p *proposal) error {
	if b.ui == nil {
		return restricted
	}
	f, e := rt.OpenFileDialog(b.ui, rt.OpenDialogOptions{Title: "选择上传源文件 · 最多 1 GiB"})
	if e != nil || f == "" {
		return cancelled
	}
	if !fileops.LocalSafe(f) || fileops.Private(filepath.ToSlash(f)) {
		return fileops.ErrUnsafePath
	}
	p.local = f
	if p.req.Name == "" {
		p.req.Name = filepath.Base(f)
	}
	if !fileops.Portable(p.req.Name) || fileops.Private("/"+p.req.Name) {
		return fileops.ErrUnsafePath
	}
	return nil
}
func checkFileRequest(h saved, p *proposal) error {
	r := p.req
	if r.Kind != "file" || !h.canManage() || !fileops.SafePath(r.Target) || fileops.Private(r.Target) {
		return restricted
	}
	home := "/home/" + h.Admin + "/YamiVPS"
	if p.replacing() {
		if !r.Exclusive || path.Dir(r.Target) != home || !fileops.Portable(path.Base(r.Target)) || r.Name != "" || len(r.Revision) != 64 || len(r.Content) > 65536 || !utf8.ValidString(r.Content) || strings.ContainsRune(r.Content, 0) {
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
		} else if !fileops.Portable(src) {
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
	if r.Action != "trash" && !(r.Action == "upload" && r.Name == "") && (!fileops.Portable(p.req.Name) || fileops.Private("/"+p.req.Name)) {
		return fileops.ErrUnsafePath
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
		return fileops.ErrFile
	}
	out, e := ch.cmd.StdoutPipe()
	if e != nil {
		return fileops.ErrFile
	}
	if ch.start() != nil {
		return fileops.ErrFile
	}
	defer func() {
		in.Close()
		end()
		_ = ch.cmd.Wait()
		if ch.failure() == sshclient.ErrHost {
			err = sshclient.ErrHost
		}
	}()
	client, e := sftp.NewClientPipe(out, in)
	if e != nil {
		return fileops.ErrFile
	}
	defer client.Close()
	return fn(client)
}
func checkBase(c *sftp.Client, h saved) (string, error) {
	home := "/home/" + h.Admin
	root := home + "/YamiVPS"
	actual, e := c.Getwd()
	if e != nil || actual != home {
		return "", fileops.ErrUnsafePath
	}
	var uid uint32
	for _, p := range []string{home, root} {
		canon, e := c.RealPath(p)
		if e != nil || canon != p {
			return "", fileops.ErrUnsafePath
		}
		fi, e := c.Lstat(p)
		if e != nil || !fi.IsDir() || fi.Mode().Perm()&0022 != 0 {
			return "", fileops.ErrUnsafePath
		}
		stat, ok := fi.Sys().(*sftp.FileStat)
		if !ok || stat.UID == 0 {
			return "", fileops.ErrUnsafePath
		}
		if p == home {
			uid = stat.UID
		} else if stat.UID != uid || fi.Mode().Perm()&0007 != 0 {
			return "", fileops.ErrUnsafePath
		}
	}
	return root, nil
}
func remoteRegular(c *sftp.Client, p string) (os.FileInfo, error) {
	if !fileops.SafePath(p) || fileops.Private(p) {
		return nil, fileops.ErrUnsafePath
	}
	canon, e := c.RealPath(p)
	if e != nil || canon != p {
		return nil, fileops.ErrUnsafePath
	}
	st, e := c.Lstat(p)
	if e != nil || !st.Mode().IsRegular() || st.Size() < 0 || st.Size() > fileops.MaxTransfer {
		return nil, fileops.ErrUnsafePath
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
		if !fileops.LocalSafe(p.local) {
			return nil, fileops.ErrUnsafePath
		}
		f, e := os.Open(p.local)
		if e != nil {
			return nil, fileops.ErrFile
		}
		return f, nil
	}
	if _, e := remoteRegular(c, p.req.Target); e != nil {
		return nil, e
	}
	f, e := c.Open(p.req.Target)
	if e != nil {
		return nil, fileops.ErrFile
	}
	return f, nil
}
func fingerprintSource(ctx context.Context, c *sftp.Client, p *proposal) (string, int64, error) {
	f, e := openSource(c, p)
	if e != nil {
		return "", 0, e
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() {
		return "", 0, fileops.ErrUnsafePath
	}
	if p.req.Action != "upload" {
		parent, err := c.Lstat(path.Dir(p.req.Target))
		if err != nil {
			return "", 0, fileops.ErrUnsafePath
		}
		owner, ok := parent.Sys().(*sftp.FileStat)
		meta, known := info.Sys().(*sftp.FileStat)
		if !ok || !known || meta.UID != owner.UID || meta.UID == 0 || info.Mode().Perm()&0022 != 0 {
			return "", 0, fileops.ErrUnsafePath
		}
	}
	sum, e := fileops.Copy(ctx, io.Discard, f, info.Size(), nil)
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
			return fileops.ErrFile
		}
		defer c.Remove(tmp)
		if out.Chmod(0600) != nil {
			out.Close()
			return fileops.ErrFile
		}
		sum, e := fileops.Copy(ctx, out, src, p.size, report)
		if out.Close() != nil || e != nil {
			return fileops.ErrFile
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
		return fileops.ErrFile
	}
	defer f.Close()
	got, e := fileops.Copy(ctx, io.Discard, f, size, nil)
	if e != nil || got != sum {
		return conflict
	}
	return nil
}
func readEvidence(t *readClaim, r Record) (string, error) {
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
	if name != "" && (!fileops.Portable(name) || fileops.Private("/"+name)) {
		return Listing{}, fileops.ErrUnsafePath
	}
	t, ctx, e := b.beginJob(id, token, adminJobMode)
	if e != nil {
		return Listing{}, e
	}
	var v Listing
	prompt, cancel := context.WithTimeout(ctx, 80*time.Second)
	if !b.verify(prompt) || prompt.Err() != nil {
		e = denied
	}
	cancel()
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
		if ctx.Err() != nil && e != sshclient.ErrHost {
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
