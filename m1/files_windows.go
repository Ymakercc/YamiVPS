package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/pkg/sftp"
)

type Entry struct {
	Name      string
	Directory bool
	Link      bool
	Mode      string
	Bytes     int64
	Modified  int64
}
type Listing struct {
	Path      string
	Rows      []Entry
	Text      string
	Revision  string
	Truncated bool
}

var fileError = errors.New("文件操作不可用，请检查目录权限、文件类型或 SFTP 支持")

func legalName(s string) bool {
	return s != "" && s != "." && s != ".." && len(s) <= 255 && utf8.ValidString(s) && !strings.ContainsAny(s, "/\\") && !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}
func safePath(p string) bool {
	if p == "/" {
		return true
	}
	if len(p) > 2048 || !path.IsAbs(p) || path.Clean(p) != p {
		return false
	}
	for _, part := range strings.Split(p[1:], "/") {
		if !legalName(part) {
			return false
		}
	}
	return true
}
func private(p string) bool {
	l := strings.ToLower(p)
	for _, k := range []string{"/.ssh", "/.gnupg", "/.aws", "/.kube", "/.docker", "/proc/", "/sys/", "/dev/", "/run/", "/shadow", "/.env", "id_rsa", "id_ed25519", "private", "credential", "secret", "password", "token", ".key", ".pem", ".pfx", ".db", "history", "/etc/ssh", "/etc/ssl"} {
		if strings.Contains(l, k) {
			return true
		}
	}
	return false
}
func (b *Backend) Browse(id, token, p string, preview bool) (Listing, error) {
	if p != "" && !safePath(p) {
		return Listing{}, fileError
	}
	if preview && (p == "" || private(p)) {
		return Listing{}, errors.New("敏感路径禁止预览")
	}
	t, e := b.claim(id, token)
	if e != nil {
		return Listing{}, e
	}
	v, e := readRemote(t, p, preview)
	if err := b.finish(t, token, "文件浏览", e); err != nil {
		return Listing{}, err
	}
	return v, nil
}
func readRemote(t *tab, p string, preview bool) (v Listing, err error) {
	ctx, cancel := context.WithTimeout(t.ctx, 18*time.Second)
	defer cancel()
	c, e := dial(ctx, t.saved, "sftp", "")
	if e != nil {
		return v, e
	}
	defer c.cleanup()
	in, e := c.cmd.StdinPipe()
	if e != nil {
		return v, fileError
	}
	out, e := c.cmd.StdoutPipe()
	if e != nil {
		return v, fileError
	}
	if c.cmd.Start() != nil {
		return v, fileError
	}
	defer func() {
		in.Close()
		cancel()
		_ = c.cmd.Wait()
		if c.failure() == changed {
			err = changed
		}
	}()
	client, e := sftp.NewClientPipe(out, in)
	if e != nil {
		return v, fileError
	}
	defer client.Close()
	return browse(ctx, client, p, preview)
}
func browse(ctx context.Context, client *sftp.Client, p string, preview bool) (v Listing, err error) {
	if p == "" {
		p, err = client.Getwd()
		if err != nil {
			return v, fileError
		}
	}
	if !safePath(p) {
		return v, fileError
	}
	canon, e := client.RealPath(p)
	if e != nil || canon != p {
		return v, errors.New("路径不可用或包含符号链接")
	}
	info, e := client.Lstat(p)
	if e != nil || info.Mode()&os.ModeSymlink != 0 {
		return v, fileError
	}
	v.Path = p
	if preview {
		if private(p) || !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > 65536 {
			return v, errors.New("仅预览非敏感的 UTF-8 文本，最大 64 KiB")
		}
		f, e := client.Open(p)
		if e != nil {
			return v, fileError
		}
		defer f.Close()
		actual, e := f.Stat()
		if e != nil || !actual.Mode().IsRegular() || actual.Size() != info.Size() {
			return v, fileError
		}
		data, e := io.ReadAll(io.LimitReader(f, 65537))
		if e != nil || len(data) > 65536 || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			return v, errors.New("内容为二进制或超过预览限制")
		}
		v.Text = string(data)
		v.Revision = revision(actual, digest(data))
		return v, nil
	}
	if !info.IsDir() {
		return v, fileError
	}
	children, e := client.ReadDirContext(ctx, p)
	if e != nil {
		return v, fileError
	}
	for _, item := range children {
		if !legalName(item.Name()) {
			v.Truncated = true
			continue
		}
		if len(v.Rows) >= 2000 {
			v.Truncated = true
			break
		}
		v.Rows = append(v.Rows, Entry{item.Name(), item.IsDir(), item.Mode()&os.ModeSymlink != 0, item.Mode().String(), item.Size(), item.ModTime().UnixMilli()})
	}
	return v, nil
}
