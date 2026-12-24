package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Ymakercc/YamiVPS/internal/monitoring"
	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type ManagedView struct {
	Sample *Sample
	Files  *Listing
	Text   string
}

// Reuse the fixed Linux collector, stopping after the first complete line.
// No terminal, stdio forwarding, or user-provided shell fragments.
func singleSample() string {
	return "PATH=/usr/bin:/bin; export PATH\n" + strings.Replace(monitorScript, "sleep 3", "break", 1)
}
func (m *Management) Read(id, token, view, path string) (ManagedView, error) {
	b := m.b
	b.mu.Lock()
	var empty ManagedView
	if !b.alive() {
		b.mu.Unlock()
		return empty, locked
	}
	s := b.managed
	if s != nil && s.id == id && s.token == token && s.relaxed && (s.recovering || s.job != nil && s.job.detached) {
		e := errLinkLost
		if !s.recovering {
			e = errJobRunning
		}
		b.mu.Unlock()
		return empty, e
	}
	if s == nil || s.id != id || s.client == nil || s.token != token || s.reading || s.ctx.Err() != nil {
		b.mu.Unlock()
		return empty, stale
	}
	if path != "" && (view != "files" || !directoryPath(path)) {
		b.mu.Unlock()
		return empty, invalidDirectory
	}
	s.ops.leave()
	s.shell.hide()
	s.discardPlan()
	s.reading = true
	ctx, done := context.WithTimeout(s.ctx, 12*time.Second)
	readCtx, cancelRead := context.WithCancel(softContext(s.withSudo(ctx), s))
	defer cancelRead()
	if view == "files" {
		s.fileCancel = cancelRead
	}
	sudo := view == "files" && s.admin != nil
	prev, client := s.counters, s.client
	b.mu.Unlock()

	// The socket is closed on timeout, including requests stuck before a
	// channel is allocated. A late response cannot enter a new session.
	defer done()
	if s.relaxed {
		return b.readSoft(readCtx, s, client, token, view, path, sudo, prev)
	}
	stop := context.AfterFunc(ctx, s.cancel)
	v, prev, e := b.fetchView(readCtx, client, view, path, sudo, prev)
	stopped := stop()
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.acceptView(readCtx, s, token, view, v, prev, e, stopped)
}

// readSoft closes only the slow request. Three in a row close the transport.
// The caller has released b.mu and set s.reading.
func (b *Backend) readSoft(ctx context.Context, s *managedSession, client *ssh.Client, token, view, path string, sudo bool, prev monitoring.Counters) (ManagedView, error) {
	type answer struct {
		view ManagedView
		next monitoring.Counters
		err  error
	}
	reply := make(chan answer, 1)
	go func() {
		v, next, e := b.fetchView(ctx, client, view, path, sudo, prev)
		reply <- answer{v, next, e}
	}()
	select {
	case r := <-reply:
		b.mu.Lock()
		defer b.mu.Unlock()
		s.slow = 0
		return b.acceptView(ctx, s, token, view, r.view, r.next, r.err, true)
	case <-ctx.Done():
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	s.reading = false
	s.fileCancel = nil
	if ctx.Err() != context.DeadlineExceeded {
		return ManagedView{}, stale // cancelled by the person, a lock or a disconnect
	}
	if s.client != client || !b.holds(s) {
		return ManagedView{}, stale
	}
	if s.slow++; s.slow >= 3 {
		s.slow = 0
		go client.Close()
	}
	return ManagedView{}, errSlowRead
}
func (b *Backend) fetchView(readCtx context.Context, client *ssh.Client, view, path string, sudo bool, prev monitoring.Counters) (ManagedView, monitoring.Counters, error) {
	var v ManagedView
	var e error
	switch view {
	case "files":
		if sudo {
			v.Files, e = adminDirectory(readCtx, client, path)
		} else {
			v.Files, e = managedDirectory(readCtx, client, path)
		}
	case "overview":
		var line string
		line, e = readWithin(readCtx, client, singleSample(), monitoring.SampleLimit)
		if e == nil {
			var sample Sample
			sample, prev, e = monitoring.Parse(strings.TrimSuffix(line, "\n"), prev, b.now())
			v.Sample = &sample
		}
	case "services", "process", "disk":
		v.Text, e = readWithin(readCtx, client, "PATH=/usr/bin:/bin; export PATH; LC_ALL=C; export LC_ALL; "+queries[view], 65536)
		if !utf8.ValidString(v.Text) {
			e = errRead
		}
		v.Text = strings.Map(func(r rune) rune {
			if (unicode.IsControl(r) && r != '\n' && r != '\t') || unicode.Is(unicode.Cf, r) {
				return -1
			}
			return r
		}, v.Text)
	default:
		e = invalid
	}
	return v, prev, e
}
func (b *Backend) acceptView(readCtx context.Context, s *managedSession, token, view string, v ManagedView, prev monitoring.Counters, e error, stopped bool) (ManagedView, error) {
	var empty ManagedView
	s.reading = false
	s.fileCancel = nil
	if !stopped || readCtx.Err() != nil || !b.alive() || b.managed != s || s.token != token {
		return empty, stale
	}
	if e != nil {
		if view == "files" {
			return empty, unavailableDirectory
		}
		return empty, errRead
	}
	if view == "files" && v.Files != nil {
		describeEntries(v.Files, remoteBuild == "1" || remotePreviewActive(), s.admin != nil)
	}
	if view == "overview" {
		if s.counters.Boot != "" && s.counters.Boot != prev.Boot {
			b.endFront()
			return empty, stale
		}
		s.counters = prev
	}
	return v, nil
}

var invalidDirectory = errors.New("目录路径无效。请使用完整路径，不能包含上级跳转或控制字符。")
var unavailableDirectory = errors.New("无法进入此目录。请检查当前账户的读取权限、目录是否存在或路径中是否包含链接。")

// Listing is metadata only. Never use this validator in Propose or Apply.
func directoryPath(p string) bool {
	return !strings.Contains(p+"/", "/.yv-quarantine/") && len(p) <= 1024 && strings.Count(p, "/") <= 64 && fileops.SafePath(p) && !strings.ContainsAny(p, "\u2028\u2029")
}

// Restriction says why the content of a file is not available. The helper on
// the server checks every request again and decides what may be written.
func describeEntries(l *Listing, remote, admin bool) {
	for i := range l.Rows {
		r := &l.Rows[i]
		r.Restriction, r.Sensitive = "", false
		full := strings.TrimSuffix(l.Path, "/") + "/" + r.Name
		switch {
		case r.Name == ".yv-quarantine":
			r.Restriction = "请通过本机工具栏的「隔离区」核对并恢复。"
		case r.Link:
			r.Restriction = "这是链接。请先查看它的实际位置，再打开。"
		case !directoryPath(full):
			r.Restriction = "路径过长或包含不支持的字符。"
		case r.Directory:
			continue
		case !strings.HasPrefix(r.Mode, "-"):
			r.Restriction = "特殊对象只显示属性。"
		case remote && !safeManagedPath(full):
			r.Restriction = "隐藏文件和敏感路径仅显示属性，不允许读取内容或下载。"
		case remote && admin:
			r.Restriction = "临时远程管理员仅显示属性，不读取文件内容。"
		case fileops.KeyFile(r.Name):
			r.Restriction = "可能是私钥，不预览、不下载。"
		default:
			r.Sensitive = !safeManagedPath(full)
		}
	}
}

func adminDirectory(ctx context.Context, c *ssh.Client, path string) (*Listing, error) {
	reply, err := runFileScript(ctx, c, fileWire{Op: "list", Path: path, User: "root", UID: "0", sudo: true}, nil)
	l := reply.Listing
	if err != nil || l == nil || !directoryPath(l.Path) || path != "" && l.Path != path || len(l.Rows) > 500 || l.Text != "" || l.Revision != "" {
		return nil, errRead
	}
	for _, row := range l.Rows {
		if !fileops.LegalName(row.Name) || row.Bytes < 0 || len(row.Mode) != 10 || !strings.ContainsRune("-dlpscb?", rune(row.Mode[0])) || strings.Trim(row.Mode[1:], "rwx-sStT") != "" || row.Directory != (row.Mode[0] == 'd') || row.Link != (row.Mode[0] == 'l') {
			return nil, errRead
		}
	}
	return l, nil
}

// Bound the entire SFTP exchange, including names discarded before the UI cap.
func managedDirectory(ctx context.Context, client *ssh.Client, dir string) (*Listing, error) {
	ch, e := client.NewSession()
	if e != nil {
		return nil, errRead
	}
	defer ch.Close()
	stop := context.AfterFunc(ctx, func() { ch.Close() })
	defer stop()
	in, e := ch.StdinPipe()
	if e != nil {
		return nil, errRead
	}
	out, e := ch.StdoutPipe()
	if e != nil || ch.RequestSubsystem("sftp") != nil {
		return nil, errRead
	}
	c, e := sftp.NewClientPipe(io.LimitReader(out, 4<<20), in)
	if e != nil {
		return nil, errRead
	}
	defer c.Close()
	if dir == "" {
		dir, e = c.Getwd()
	}
	if e != nil || !directoryPath(dir) {
		return nil, fileops.ErrUnsafePath
	}
	if e = plainPath(c, dir); e != nil {
		return nil, e
	}
	list, e := entries(ctx, c, dir)
	return &list, e
}

// plainPath accepts a directory only if it is its own canonical path and every
// level above it is a real directory, not a link. The questions do not depend on
// each other, so they are sent together and cost one round trip, not one each.
func plainPath(c *sftp.Client, dir string) error {
	checks := []func() bool{func() bool {
		canon, e := c.RealPath(dir)
		return e == nil && canon == dir
	}}
	var prefix string
	for _, item := range strings.Split(strings.TrimPrefix(dir, "/"), "/") {
		prefix += "/" + item
		level := prefix
		checks = append(checks, func() bool {
			st, e := c.Lstat(level)
			return e == nil && st.IsDir()
		})
	}
	answers := make(chan bool, len(checks))
	slots := make(chan struct{}, 16) // stay well below what a server queues
	for _, ask := range checks {
		go func() {
			slots <- struct{}{}
			answers <- ask()
			<-slots
		}()
	}
	ok := true
	for range checks {
		ok = <-answers && ok
	}
	if !ok {
		return fileops.ErrUnsafePath
	}
	return nil
}
