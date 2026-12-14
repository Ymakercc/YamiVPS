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

	"github.com/pkg/sftp"
	rt "github.com/wailsapp/wails/v2/pkg/runtime"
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
	if !localSafe(file) {
		return unsafePath
	}
	if _, e := os.Lstat(file); !errors.Is(e, os.ErrNotExist) {
		return exists
	}
	dir := filepath.Dir(file)
	f, e := os.CreateTemp(dir, ".yv-part-*")
	if e != nil {
		return fileError
	}
	defer os.Remove(f.Name())
	hash, e := streamCopy(ctx, f, src, size, notify)
	if e != nil || f.Sync() != nil {
		f.Close()
		return fileError
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		f.Close()
		return fileError
	}
	got, e := streamCopy(ctx, io.Discard, f, size, nil)
	if f.Close() != nil || e != nil || got != hash {
		return conflict
	}
	if !localSafe(file) || ctx.Err() != nil {
		return cancelled
	}
	if e = before(); e != nil {
		return e
	}
	// Windows rename may replace an existing destination. Link refuses collisions.
	if os.Link(f.Name(), file) != nil {
		return errors.New("无法安全创建新文件。请检查同名冲突并使用支持硬链接的本地目录")
	}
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
	if !localSafe(file) {
		return "", unsafePath
	}
	return file, nil
}
func (b *Backend) localJob(id, token, action string, fn func(*tab, context.Context) error) error {
	t, ctx, e := b.beginJob(id, token, false)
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
	if !safePath(remote) || private(remote) || !portable(path.Base(remote)) || size < 0 || size > maxTransfer {
		return unsafePath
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
		return withSFTP(ctx, t.saved, false, func(c *sftp.Client) error {
			check := func() error {
				info, e := remoteRegular(c, remote)
				if e != nil {
					return e
				}
				if info.Size() != size || info.ModTime().UnixMilli() != modified {
					return conflict
				}
				return nil
			}
			if e := check(); e != nil {
				return e
			}
			src, e := c.Open(remote)
			if e != nil {
				return fileError
			}
			defer src.Close()
			return localPublish(ctx, f, src, size, func(msg string) { b.progress(t, token, msg) }, check)
		})
	})
}
