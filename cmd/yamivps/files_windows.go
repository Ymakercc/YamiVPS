package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"time"
	"unicode/utf8"

	"github.com/pkg/sftp"

	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"
	sshclient "github.com/Ymakercc/YamiVPS/internal/ssh"
)

type Entry struct {
	Sensitive   bool // hidden, or its name suggests a password
	Restriction string
	Name        string
	Directory   bool
	Link        bool
	Mode        string
	Bytes       int64
	Modified    int64
}
type Listing struct {
	Path      string
	Rows      []Entry
	Text      string
	Revision  string
	Truncated bool
}

func (b *Backend) Browse(id, token, p string, preview bool) (Listing, error) {
	if p != "" && !fileops.SafePath(p) {
		return Listing{}, fileops.ErrFile
	}
	if preview && (p == "" || fileops.Private(p)) {
		return Listing{}, errors.New("敏感路径禁止预览")
	}
	t, e := b.claim(id, token)
	if e != nil {
		return Listing{}, e
	}
	v, e := readRemote(t, p, preview)
	if err := b.finish(t.tab, token, "文件浏览", e); err != nil {
		return Listing{}, err
	}
	return v, nil
}
func readRemote(t *readClaim, p string, preview bool) (v Listing, err error) {
	ctx, cancel := context.WithTimeout(t.ctx, 18*time.Second)
	defer cancel()
	c, e := dial(ctx, t.saved, "sftp", "")
	if e != nil {
		return v, e
	}
	defer c.cleanup()
	in, e := c.cmd.StdinPipe()
	if e != nil {
		return v, fileops.ErrFile
	}
	out, e := c.cmd.StdoutPipe()
	if e != nil {
		return v, fileops.ErrFile
	}
	if c.start() != nil {
		return v, fileops.ErrFile
	}
	defer func() {
		in.Close()
		cancel()
		_ = c.cmd.Wait()
		if c.failure() == sshclient.ErrHost {
			err = sshclient.ErrHost
		}
	}()
	client, e := sftp.NewClientPipe(out, in)
	if e != nil {
		return v, fileops.ErrFile
	}
	defer client.Close()
	return browse(ctx, client, p, preview)
}
func browse(ctx context.Context, client *sftp.Client, p string, preview bool) (v Listing, err error) {
	if p == "" {
		p, err = client.Getwd()
		if err != nil {
			return v, fileops.ErrFile
		}
	}
	if !fileops.SafePath(p) {
		return v, fileops.ErrFile
	}
	canon, e := client.RealPath(p)
	if e != nil || canon != p {
		return v, errors.New("路径不可用或包含符号链接")
	}
	info, e := client.Lstat(p)
	if e != nil || info.Mode()&os.ModeSymlink != 0 {
		return v, fileops.ErrFile
	}
	v.Path = p
	if preview {
		if fileops.Private(p) || !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > 65536 {
			return v, errors.New("仅预览非敏感的 UTF-8 文本，最大 64 KiB")
		}
		f, e := client.Open(p)
		if e != nil {
			return v, fileops.ErrFile
		}
		defer f.Close()
		actual, e := f.Stat()
		if e != nil || !actual.Mode().IsRegular() || actual.Size() != info.Size() {
			return v, fileops.ErrFile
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
		return v, fileops.ErrFile
	}
	return entries(ctx, client, p)
}

// entries lists a directory whose path the caller has already checked.
func entries(ctx context.Context, client *sftp.Client, p string) (v Listing, err error) {
	v.Path = p
	children, e := client.ReadDirContext(ctx, p)
	if e != nil {
		return v, fileops.ErrFile
	}
	for _, item := range children {
		if !fileops.LegalName(item.Name()) {
			v.Truncated = true
			continue
		}
		if len(v.Rows) >= 2000 {
			v.Truncated = true
			break
		}
		v.Rows = append(v.Rows, Entry{Name: item.Name(), Directory: item.IsDir(), Link: item.Mode()&os.ModeSymlink != 0, Mode: item.Mode().String(), Bytes: item.Size(), Modified: item.ModTime().UnixMilli()})
	}
	return v, nil
}
