package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"

	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"
)

func testRecovery(t *testing.T, b *Backend, id, token string, h saved, read func(string) Listing) {
	t.Helper()
	src := read("copy.txt")
	r := Intent{Kind: "file", Action: "replace", Target: src.Path, Revision: src.Revision, Content: "新版本\n"}
	if _, e := b.PrepareAction(id, token, r); e == nil {
		t.Fatal("missing exclusive confirmation")
	}
	r.Exclusive = true
	ticket, e := b.PrepareAction(id, token, r)
	check(t, e)
	_, e = b.CommitAction(id, token, ticket.Code)
	check(t, e)
	cur := read("copy.txt")
	if cur.Text != r.Content || b.State().Changes[0].WrittenRevision != cur.Revision {
		t.Fatal("version record")
	}
	if _, e = b.PrepareAction(id, token, r); e != conflict {
		t.Fatal("stale revision", e)
	}
	rollback := Intent{Kind: "file", Action: "rollback", Target: src.Path, Revision: cur.Revision, Ref: ticket.Code, Exclusive: true}
	ticket, e = b.PrepareAction(id, token, rollback)
	check(t, e)
	if ticket.CurrentText != cur.Text || ticket.BackupText != src.Text {
		t.Fatal("rollback comparison")
	}
	_, e = b.CommitAction(id, token, ticket.Code)
	check(t, e)
	if read("copy.txt").Text != src.Text || read(".yv-backup-"+ticket.Code).Text != cur.Text {
		t.Fatal("rollback or reverse backup")
	}
	ctx, end := context.WithTimeout(context.Background(), 45*time.Second)
	defer end()
	put := func(target, s string) {
		check(t, withSFTP(ctx, h, true, func(c *sftp.Client) error {
			f, e := c.Create(target)
			if e != nil {
				return e
			}
			defer f.Close()
			_, e = io.WriteString(f, s)
			return e
		}))
	}
	r.Revision = read("copy.txt").Revision
	ticket, e = b.PrepareAction(id, token, r)
	check(t, e)
	put(backupPath(src.Path, ticket.Code), "reserved")
	if _, e = b.CommitAction(id, token, ticket.Code); e != badBackup || read("copy.txt").Text != src.Text {
		t.Fatal("backup collision", e)
	}
	ticket, e = b.PrepareAction(id, token, r)
	check(t, e)
	check(t, withSFTP(ctx, h, true, func(c *sftp.Client) error { return c.Chmod(src.Path, 0400) }))
	if _, e = b.CommitAction(id, token, ticket.Code); e == nil || read("copy.txt").Text != src.Text {
		t.Fatal("permission change", e)
	}
	check(t, withSFTP(ctx, h, true, func(c *sftp.Client) error { return c.Chmod(src.Path, 0600) }))
	r.Revision = read("copy.txt").Revision
	ticket, e = b.PrepareAction(id, token, r)
	check(t, e)
	const pad = "/home/writer/YamiVPS/space-test.bin"
	check(t, withSFTP(ctx, h, true, func(c *sftp.Client) error {
		fs, e := c.StatVFS("/home/writer/YamiVPS")
		if e != nil {
			return e
		}
		if fs.Blocks*fs.Frsize != 2<<20 {
			return restricted
		}
		out, e := c.OpenFile(pad, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
		if e != nil {
			return e
		}
		defer out.Close()
		if _, e = io.CopyN(out, zeroes{}, 3<<20); e == nil {
			return conflict
		}
		fs, e = c.StatVFS("/home/writer/YamiVPS")
		if e != nil {
			return e
		}
		if fs.Bavail != 0 {
			return conflict
		}
		return nil
	}))
	if _, e = b.CommitAction(id, token, ticket.Code); e != badBackup || read("copy.txt").Text != src.Text {
		t.Fatal("full filesystem", e)
	}
	check(t, withSFTP(ctx, h, true, func(c *sftp.Client) error { return c.Remove(pad) }))
	t.Log("permission change and full 2 MiB isolated filesystem blocked publication")
	ticket, e = b.PrepareAction(id, token, r)
	check(t, e)
	put(src.Path, "external")
	if _, e = b.CommitAction(id, token, ticket.Code); e != conflict || read("copy.txt").Text != "external" {
		t.Fatal("outside edit", e)
	}
	t.Log("atomic replacement, reverse backup, backup collision and version conflicts passed")
	dir := t.TempDir()
	raw := bytes.Repeat([]byte("12345678"), 131072)
	j := transfer{ID: randomID(), Host: id, Signature: binding(h), Local: filepath.Join(dir, "source.bin"), Remote: "/home/writer/YamiVPS/resume.bin", Size: int64(len(raw)), Upload: true}
	check(t, os.WriteFile(j.Local, raw, 0600))
	register := func() error {
		b.mu.Lock()
		defer b.mu.Unlock()
		if e := b.addTransfer(j); e != nil {
			return e
		}
		return b.audit(id, "测试传输", "已登记")
	}
	check(t, withSFTP(ctx, h, true, func(c *sftp.Client) error {
		var e error
		j.Source, e = jobSource(ctx, c, j)
		if e != nil {
			return e
		}
		pause, cancel := context.WithCancel(ctx)
		defer cancel()
		e = uploadFile(pause, c, h, &proposal{job: j}, register, func(msg string) {
			if strings.HasPrefix(msg, "剩余部分") {
				cancel()
			}
		}, false)
		if e != cancelled {
			t.Fatal("upload not interrupted", e)
		}
		n, e := partSize(c, j)
		if e != nil || n != 128*1024 {
			t.Fatal("checkpoint", n, e)
		}
		return nil
	}))
	if len(b.State().Transfers) != 1 {
		t.Fatal("missing upload record")
	}
	req := Intent{Kind: "file", Action: "resumeUpload", Ref: j.ID}
	ticket, e = b.PrepareAction(id, token, req)
	check(t, e)
	_, e = b.CommitAction(id, token, ticket.Code)
	check(t, e)
	if len(b.State().Transfers) != 0 {
		t.Fatal("stale upload checkpoint")
	}
	check(t, withSFTP(ctx, h, true, func(c *sftp.Client) error { return checkDigest(ctx, c, j.Remote, j.Size, digest(raw)) }))
	if _, e = b.PrepareAction(id, token, req); e == nil {
		t.Fatal("completed upload replayed")
	}
	j = transfer{ID: randomID(), Host: id, Signature: binding(h), Local: filepath.Join(dir, "download.txt"), Remote: "/shared/sample.txt"}
	check(t, withSFTP(ctx, h, false, func(c *sftp.Client) error {
		fi, e := remoteRegular(c, j.Remote)
		if e != nil {
			return e
		}
		j.Size = fi.Size()
		j.Source, e = jobSource(ctx, c, j)
		return e
	}))
	check(t, register())
	req = Intent{Kind: "file", Action: "resumeDownload", Ref: j.ID}
	check(t, os.WriteFile(j.part(), []byte("BAD"), 0600))
	ticket, e = b.PrepareAction(id, token, req)
	check(t, e)
	if _, e = b.CommitAction(id, token, ticket.Code); e == nil {
		t.Fatal("corrupt prefix accepted")
	}
	if _, e = os.Stat(j.Local); !os.IsNotExist(e) {
		t.Fatal("published on mismatch")
	}
	check(t, os.WriteFile(j.part(), []byte("只"), 0600))
	ticket, e = b.PrepareAction(id, token, req)
	check(t, e)
	_, e = b.CommitAction(id, token, ticket.Code)
	check(t, e)
	got, e := os.ReadFile(j.Local)
	check(t, e)
	if string(got) != "只读样本\n" || len(b.State().Transfers) != 0 {
		t.Fatal("download mismatch")
	}
	j.ID = randomID()
	check(t, register())
	t.Log("interrupted upload, verified resume, replay rejection, corrupt download and download resume passed")
}

func TestM21Extensions(t *testing.T) {
	for _, absent := range []string{"fsync@openssh.com", "posix-rename@openssh.com"} {
		if supportsReplace(func(name string) (string, bool) { return "1", name != absent }) {
			t.Fatal("accepted missing extension", absent)
		}
	}
}
func TestM21ResumeBoundaries(t *testing.T) {
	ctx := context.Background()
	for _, size := range []int64{0, 4096, fileops.MaxTransfer} {
		if size == fileops.MaxTransfer && os.Getenv("YAMI_LARGE") != "1" {
			continue
		}
		expected, e := fileops.Copy(ctx, io.Discard, io.LimitReader(zeroes{}, size), size, nil)
		check(t, e)
		for _, pct := range []int64{10, 90, 100} {
			n := size * pct / 100
			var written int64
			w := counter{&written, func() {}, size}
			got, e := copyRemainder(ctx, w, io.LimitReader(zeroes{}, n), io.LimitReader(zeroes{}, size), n, size, func(string) {})
			if e != nil || got != expected || written != size-n {
				t.Fatal(size, pct, written, e)
			}
		}
		t.Log("verified resumed digest and exact appended lengths at 10%, 90% and 100%, bytes:", size)
	}
}
