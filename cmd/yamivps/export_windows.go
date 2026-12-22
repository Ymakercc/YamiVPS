package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	rt "github.com/wailsapp/wails/v2/pkg/runtime"

	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"
	"github.com/Ymakercc/YamiVPS/internal/storage"
	"golang.org/x/sys/windows"
)

var stamp = regexp.MustCompile("^[0-9]{4}-[0-9]{2}-[0-9]{2}[T ][0-9]{2}:[0-9]{2}:[0-9]{2}")
var logCategory = regexp.MustCompile("(?i)\\b(emergency|critical|fatal|failed|failure|error|warning|warn|stopped|started|running|timeout|debug|info|success)\\b")

// Export an allowlisted summary, never the raw free-form journal body.
func redact(raw string) (string, error) {
	if len(raw) == 0 || len(raw) > 256<<10 {
		return "", invalid
	}
	var out strings.Builder
	for _, line := range strings.Split(raw, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		when := stamp.FindString(line)
		if when == "" {
			when = "时间未提供"
		}
		category := strings.ToUpper(logCategory.FindString(line))
		if category == "" {
			category = "OTHER"
		}
		fmt.Fprintf(&out, "%s  %-10s  [正文已隐藏]\r\n", when, category)
		if out.Len() > 256<<10 {
			return "", invalid
		}
	}
	if out.Len() == 0 {
		return "", invalid
	}
	return out.String(), nil
}
func (b *Backend) PreviewExport(id, token, raw string) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.match(id, token) == nil {
		return "", stale
	}
	return redact(raw)
}
func localPublish(ctx context.Context, file string, src io.Reader, size int64, notify func(string), before func() error) error {
	if !fileops.LocalSafe(file) {
		return fileops.ErrUnsafePath
	}
	if _, e := os.Lstat(file); !errors.Is(e, os.ErrNotExist) {
		return exists
	}
	dir := filepath.Dir(file)
	parent, err := storage.PinDirectory(dir)
	if err != nil {
		return unsafeDestination
	}
	defer windows.CloseHandle(parent)
	f, e := openDownloadPart(filepath.Join(dir, "yv-part-"+randomID()), false)
	if e != nil {
		return e
	}
	published := false
	defer func() {
		if !published {
			remove := [4]byte{1}
			_ = windows.SetFileInformationByHandle(windows.Handle(f.Fd()), windows.FileDispositionInfo, &remove[0], 4)
		}
		f.Close()
	}()
	hash, e := fileops.Copy(ctx, f, src, size, notify)
	if e != nil || f.Sync() != nil {
		return fileops.ErrFile
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return fileops.ErrFile
	}
	got, e := fileops.Copy(ctx, io.Discard, f, size, nil)
	if e != nil || got != hash {
		return conflict
	}
	if !fileops.LocalSafe(file) || ctx.Err() != nil {
		return cancelled
	}
	if e = before(); e != nil {
		return e
	}
	if !storage.TrustedHandle(parent) || !storage.TrustedFile(f) || !fileops.LocalSafe(file) {
		return unsafeDestination
	}
	if ctx.Err() != nil {
		return cancelled
	}
	if publishByHandle(f, file) != nil {
		return exists
	}
	published = true
	return nil
}
func (b *Backend) saveDialog(title, name string) (string, error) {
	if b.ui == nil {
		return "", restricted
	}
	file, e := rt.SaveFileDialog(b.ui, rt.SaveDialogOptions{Title: title, DefaultFilename: name})
	if e != nil || file == "" {
		return "", cancelled
	}
	if !fileops.LocalSafe(file) {
		return "", fileops.ErrUnsafePath
	}
	if !storage.PrivateDirectory(filepath.Dir(file)) {
		return "", unsafeDestination
	}
	return file, nil
}
func (b *Backend) localJob(id, token, action string, fn func(*tab, context.Context) error) error {
	t, ctx, e := b.beginJob(id, token, localJobMode)
	if e != nil {
		return e
	}
	e = fn(t, ctx)
	b.mu.Lock()
	if b.tabs[id] == t && t.Token == token {
		t.cancelWork()
	}
	b.mu.Unlock()
	return b.finish(t, token, action, e)
}
func (b *Backend) ExportLog(id, token, raw, preview string) error {
	text, e := redact(raw)
	if e != nil || text != preview {
		return conflict
	}
	return b.localJob(id, token, "导出脱敏摘要", func(t *tab, ctx context.Context) error {
		file, e := b.saveDialog("保存脱敏日志 · 仅创建新文件", "YamiVPS-log.txt")
		if e != nil {
			return e
		}
		if !strings.EqualFold(filepath.Ext(file), ".txt") {
			return errors.New("日志只允许导出为 .txt 文件")
		}
		return localPublish(ctx, file, bytes.NewBufferString(text), int64(len(text)), nil, func() error { return ctx.Err() })
	})
}
func (b *Backend) Download(id, token, remote string, size, modified int64) error {
	if !fileops.SafePath(remote) || fileops.Private(remote) || !fileops.Portable(path.Base(remote)) || size < 0 || size > fileops.MaxTransfer {
		return fileops.ErrUnsafePath
	}
	return b.localJob(id, token, "下载文件", func(t *tab, ctx context.Context) error {
		name := path.Base(remote)
		ext := strings.ToLower(path.Ext(name))
		switch ext {
		case ".txt", ".log", ".json", ".md", ".conf", ".yaml", ".yml", ".xml", ".png", ".jpg", ".pdf", ".zip", ".gz", ".tar":
		default:
			name += ".download"
		}
		f, e := b.saveDialog("下载文件 · 仅创建新文件", name)
		if e != nil {
			return e
		}
		if !strings.EqualFold(filepath.Ext(name), filepath.Ext(f)) {
			return errors.New("请保留建议的文件扩展名")
		}
		if ctx.Err() != nil {
			return cancelled
		}
		return b.startDownload(ctx, t, token, f, remote, size, modified)
	})
}
