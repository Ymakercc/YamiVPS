package main

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
)

// Nginx sites. The helper decides which files are sites, tests every change with
// Nginx itself and puts the old file back when that test fails.

//go:embed scripts/nginx_sites.py
var siteProgram string
var siteCommand = "/usr/bin/python3 -I -S -B -c '" + strings.ReplaceAll(programPart(hostProgram)+siteProgram, "'", "'\"'\"'") + "'"

var siteRejected = errors.New("请先用普通账户登录并开启管理员模式，再管理 Nginx 站点。直接用 root 登录时暂不支持。")
var siteUnknown = errors.New("没有收到完整结果。请刷新站点，核对内容和历史版本，暂时不要重载 Nginx。")

type SiteDraft struct{ Op, Path, Version, Ref, Text string }
type SiteRow struct {
	Path, Link string
	Enabled    bool
	Loaded     bool // Nginx reads it now, according to nginx -T
	Fixed      bool // cannot be switched on or off here
}
type siteReply struct {
	Sites   []SiteRow
	Broken  string // why the configuration on disk does not pass
	Running bool
}
type SiteView struct {
	siteReply
	FileReview
	Folder string // where a new site goes
	Body   string
}

func siteWrite(op string) bool {
	switch op {
	case "siteEdit", "siteUndo", "siteNew", "siteEnable", "siteDisable", "siteReload":
		return true
	}
	return false
}
func siteOp(op string) bool { return siteWrite(op) || op == "siteList" || op == "siteRead" }

func (r SiteDraft) valid() bool {
	text, versioned := r.Op == "siteEdit" || r.Op == "siteNew", r.Op == "siteEdit" || r.Op == "siteUndo"
	if !siteOp(r.Op) || (r.Op == "siteList" || r.Op == "siteReload") != (r.Path == "") || r.Path != "" && !hostPath(r.Path) {
		return false
	}
	return versioned == (r.Version != "") && (!versioned || hexFile.MatchString(r.Version)) &&
		(r.Op == "siteUndo") == (r.Ref != "") && (r.Ref == "" || copyPattern.MatchString(r.Ref)) &&
		text == (r.Text != "") && hostText([]byte(r.Text))
}

// toolError is a finished change that Nginx or Compose did not accept.
type toolError struct{ msg, state string }

func (e *toolError) Error() string { return e.msg }

var toolFaults = map[string]string{
	"siteTest":      "Nginx 检查没有通过，已恢复原来的配置，网站不受影响。",
	"siteBroken":    "修改前的配置就有错误，这次修改也没有通过检查，已恢复。",
	"siteInclude":   "nginx.conf 没有引用 sites-enabled 目录，启用后也不会生效，已撤销。",
	"siteStale":     "Nginx 没有采用新配置，仍在使用旧配置，常见原因是端口被占用。请查看 Nginx 错误日志。",
	"composeSyntax": "Compose 检查没有通过，没有改动任何容器。",
	"composePull":   "拉取镜像失败，没有改动任何容器。",
	"composeUp":     "Compose 没有执行完，部分容器可能已经更新。请刷新核对。",
	"composeState":  "操作已执行，但有容器状态不正常。请查看日志。",
}

func toolFault(code, message string) string {
	text := toolFaults[code]
	if text == "" || len(message) > 4096 {
		return ""
	}
	if message != "" {
		text += " " + shownText(message)
	}
	return text
}
func toolState(code string) string {
	switch code {
	case "siteTest", "siteBroken", "siteInclude":
		return "已自动回滚"
	}
	return "已执行，需要检查"
}

// shownText is server output on one line, without anything that can disguise it.
func shownText(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || !hostText([]byte(string(r))) {
			return ' '
		}
		return r
	}, s)
}

// toolReview runs one read or prepares one change of a site or a Compose project.
// build checks the reply, fills the review and completes the request.
func (d *FileDesk) toolReview(id, token string, q fileWire, body []byte, refused error, build func(*fileWire, fileReply, *FileReview) error) (fileReply, FileReview, error) {
	var none fileReply
	var out FileReview
	if remoteBuild == "1" || remotePreviewActive() {
		return none, out, remoteRestricted
	}
	write := siteWrite(q.Op) || composeWrite(q.Op)
	b := d.b
	b.mu.Lock()
	s := d.session(id, token)
	if s != nil && s.job != nil && s.job.detached {
		b.mu.Unlock()
		return none, out, errJobRunning
	}
	if s == nil || s.reading || b.busy || s.operationContext().Err() != nil {
		b.mu.Unlock()
		return none, out, stale
	}
	if s.uid == "0" || s.host.User == "root" || siteOp(q.Op) && s.admin == nil {
		b.mu.Unlock()
		return none, out, refused
	}
	s.ops.leave()
	s.shell.hide()
	s.forgetFile()
	serial, client := s.fileSerial, s.client
	q.User, q.UID, q.ID, q.Binding = s.host.User, s.uid, randomID(), recoveryBinding(s)
	if s.admin != nil {
		q.sudo, q.User, q.UID = true, "root", "0"
	}
	if composeOp(q.Op) {
		q.ServerPort = s.host.Port
	}
	p := &pendingFile{binding: managedBinding(s)}
	ctx, cancel := fileContext(softContext(s.operationContext(), s))
	s.fileCancel = cancel
	s.reading = true
	b.mu.Unlock()
	defer func() { cancel(); b.mu.Lock(); s.fileCancel = nil; s.reading = false; b.mu.Unlock() }()
	keep := false
	defer func() {
		if !keep {
			p.focus.close()
		}
	}()
	if write && s.guarded(q) {
		if d.watch == nil || d.front == nil || !d.front() {
			return none, out, focusExpired
		}
		p.focus = d.watch(s.ctx)
	}
	var sent []byte
	if !write {
		sent = body
	}
	v, e := d.run(ctx, client, q, sent)
	if e != nil {
		return none, out, e
	}
	out = FileReview{sudo: q.sudo, Op: q.Op, Path: q.Path}
	if e = build(&q, v, &out); e != nil {
		return none, out, e
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if d.session(id, token) != s || s.fileSerial != serial || ctx.Err() != nil || q.Binding != recoveryBinding(s) {
		return none, out, stale
	}
	if !write {
		return v, out, nil
	}
	if p.focus != nil && (!p.focus.valid() || !d.front()) {
		return none, out, focusExpired
	}
	if !hexFile.MatchString(q.Parent) || !hexFile.MatchString(q.Hash) || q.Size < 0 {
		return none, out, stale
	}
	p.until = s.limitReview(b.now().Add(90 * time.Second))
	out.Ticket, out.Until = randomID(), p.until.UnixMilli()
	out.Hash, out.Size, out.Version = q.Hash, q.Size, q.Version
	need := b.approveFile(s, q)
	out.Verify, out.Confirm = need.hello, need.confirm
	p.wire, p.review, p.body = q, out, bytes.Clone(body)
	s.filePlan = p
	keep = true
	return v, out, nil
}

func (d *FileDesk) Site(id, token string, r SiteDraft) (SiteView, error) {
	var view SiteView
	if !r.valid() {
		return view, errors.New(numbers["path"])
	}
	q := fileWire{Op: r.Op, Path: r.Path, Version: r.Version, Ref: r.Ref}
	var body []byte
	if r.Text != "" {
		body = []byte(r.Text)
		q.Hash, q.Size = digest(body), len(body)
	}
	v, review, e := d.toolReview(id, token, q, body, siteRejected, func(q *fileWire, v fileReply, out *FileReview) error {
		if r.Op == "siteList" {
			return validSites(v)
		}
		if !hexFile.MatchString(v.Parent) {
			return stale
		}
		q.Parent = v.Parent
		hashed := hexFile.MatchString(v.Version) && hexFile.MatchString(v.Hash) && v.Size >= 0
		current := hashed && v.Size == len(v.Body) && digest(v.Body) == v.Hash && hostText(v.Body)
		out.Note = "\r\n文件   " + r.Path
		switch r.Op {
		case "siteRead":
			if !current || !validCopies(v.Copies) {
				return stale
			}
			out.Version, out.Copies = v.Version, v.Copies
			if v.Locked != "" {
				if out.Locked = numbers[v.Locked]; out.Locked == "" {
					out.Locked = numbers["denied"]
				}
			}
			return nil
		case "siteEdit", "siteUndo":
			if !hashed || v.Version != q.Version || !hostText(v.Body) || digest(v.Body) != v.Hash {
				return stale
			}
			out.Old, out.New = string(v.Body), r.Text
			if r.Op == "siteUndo" {
				if v.Before != digest(v.Backup) || v.Offset != len(v.Backup) || !hostText(v.Backup) {
					return stale
				}
				q.Hash, q.Size, out.New = v.Before, v.Offset, string(v.Backup)
			} else if v.Hash == q.Hash {
				return errors.New(numbers["same"])
			}
		case "siteNew":
			out.New = r.Text
		default:
			if !hashed {
				return stale
			}
			q.Version, q.Hash, q.Size = v.Version, v.Hash, v.Size
			if r.Op == "siteReload" {
				out.Note = ""
			}
			return nil
		}
		out.Note += fmt.Sprintf("\r\n大小   %d 字节\r\nSHA-256   %s", q.Size, q.Hash)
		return nil
	})
	if e != nil {
		return view, e
	}
	view.FileReview = review
	if r.Op == "siteList" {
		view.siteReply, view.Folder = v.siteReply, v.Real
	}
	if r.Op == "siteRead" {
		view.Body = string(v.Body)
	}
	return view, nil
}

func validSites(v fileReply) error {
	if v.Sites == nil || len(v.Sites) > 2048 || !hostPath(v.Real) {
		return stale
	}
	seen := map[string]bool{}
	for _, s := range v.Sites {
		if !hostPath(s.Path) || seen[s.Path] || s.Link != "" && !strings.HasPrefix(path.Dir(s.Link), "/etc/nginx/") {
			return stale
		}
		seen[s.Path] = true
	}
	return nil
}
func validCopies(list []FileCopy) bool {
	for _, c := range list {
		if !copyPattern.MatchString(c.Slot) || c.Size < 0 || c.At <= 0 || c.At > 8640000000000000 {
			return false
		}
	}
	return len(list) <= 64
}
