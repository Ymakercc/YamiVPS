package main

import (
	_ "embed"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

//go:embed scripts/nginx_sites.py
var siteProgram string
var siteCommand = "/usr/bin/python3 -I -S -B -c '" + strings.ReplaceAll(siteProgram, "'", "'\"'\"'") + "'"

var sitePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,58}\.conf$`)

const siteDir = "/etc/nginx/conf.d/"

var siteRejected = errors.New("仅支持本机普通账户开启 sudo 后管理已有的 Nginx 站点。请检查目标、版本和字段范围。")
var siteReverted = errors.New("保存后的校验异常，已自动回滚并核实原文件。请刷新后查看，未重载服务。")
var siteUnknown = errors.New("配置结果待核对。请核对当前值、版本和备份编号，勿重复提交或重载服务。")

type SiteDraft struct {
	Op, Name, Version, Ref   string
	Body, Keepalive, Timeout int
}
type SiteView struct {
	Interrupted                                     bool
	Remaining                                       int
	Names                                           []string
	Values, Lines, NewValues, NewLines              []int
	Version, Hash, Slot, Ticket, Path, Backup, Diff string
	Size                                            int
	Until                                           int64
}

func siteWrite(op string) bool { return op == "siteEdit" || op == "siteUndo" }
func siteOp(op string) bool    { return siteWrite(op) || op == "siteList" || op == "siteRead" }
func validSite(name string) bool {
	if !sitePattern.MatchString(name) || strings.Contains(name, "..") {
		return false
	}
	for _, deny := range []string{"secret", "password", "token", "private", "credential", "id_rsa", "id_ed25519"} {
		if strings.Contains(name, deny) {
			return false
		}
	}
	return true
}
func validValues(v []int) bool {
	return len(v) == 3 && v[0] >= 0 && v[0] <= 1024 && v[1] >= 0 && v[1] <= 300 && v[2] >= 0 && v[2] <= 300
}
func validFields(v, lines []int) bool {
	if !validValues(v) || len(lines) != 3 {
		return false
	}
	used := map[int]bool{}
	for k, x := range lines {
		if x < 0 || x > 128 || (x == 0) != (v[k] == 0) || used[x] {
			return false
		}
		if x > 0 {
			used[x] = true
		}
	}
	return true
}
func (r SiteDraft) valid() bool {
	if !siteOp(r.Op) || (r.Op == "siteList" && r.Name != "") || (r.Op != "siteList" && !validSite(r.Name)) {
		return false
	}
	if siteWrite(r.Op) {
		if !hexFile.MatchString(r.Version) {
			return false
		}
	} else if r.Version != "" {
		return false
	}
	if r.Op == "siteUndo" {
		if !idPattern.MatchString(r.Ref) {
			return false
		}
	} else if r.Ref != "" {
		return false
	}
	if r.Op != "siteEdit" {
		return r.Body == 0 && r.Keepalive == 0 && r.Timeout == 0
	}
	return validValues([]int{r.Body, r.Keepalive, r.Timeout})
}
func siteDiff(v fileReply) string {
	summary := []string{}
	for k, name := range []string{"client_max_body_size", "keepalive_timeout", "client_body_timeout"} {
		if v.Values[k] == v.NewValues[k] {
			continue
		}
		show := func(x, n int) string {
			if x == 0 {
				return "继承上级"
			}
			unit := "s"
			if k == 0 {
				unit = "m"
			}
			return fmt.Sprintf("第 %d 行 %d%s", n, x, unit)
		}
		summary = append(summary, fmt.Sprintf("%s   %s → %s", name, show(v.Values[k], v.Lines[k]), show(v.NewValues[k], v.NewLines[k])))
	}
	return strings.Join(summary, "\r\n")
}

// Only the approved site basename and bounded numeric fields are inputs.
// Full configuration text never crosses the renderer boundary.
func (d *FileDesk) Site(id, token string, r SiteDraft) (SiteView, error) {
	var empty SiteView
	if remoteBuild == "1" || remotePreviewActive() {
		return empty, remoteRestricted
	}
	if !r.valid() || d.front == nil || !d.front() {
		return empty, siteRejected
	}
	b := d.b
	b.mu.Lock()
	s := d.session(id, token)
	if s == nil || s.admin == nil || s.uid == "0" || s.host.User == "root" || s.reading || b.busy || s.operationContext().Err() != nil {
		b.mu.Unlock()
		return empty, siteRejected
	}
	s.ops.leave()
	s.shell.hide()
	s.forgetFile()
	serial := s.fileSerial
	ctx, cancel := fileContext(s.operationContext())
	s.fileCancel = cancel
	s.reading = true
	q := fileWire{Op: r.Op, Path: r.Name, Version: r.Version, Ref: r.Ref, ID: randomID(), Binding: recoveryBinding(s), sudo: true, User: "root", UID: "0"}
	if r.Op == "siteEdit" {
		q.Values = []int{r.Body, r.Keepalive, r.Timeout}
	}
	p := &pendingFile{binding: managedBinding(s)}
	b.mu.Unlock()
	defer func() { cancel(); b.mu.Lock(); s.fileCancel = nil; s.reading = false; b.mu.Unlock() }()
	keep := false
	if siteWrite(r.Op) {
		if d.watch == nil {
			return empty, focusExpired
		}
		p.focus = d.watch(s.ctx)
		defer func() {
			if !keep {
				p.focus.close()
			}
		}()
		if !p.focus.valid() || !d.front() {
			return empty, focusExpired
		}
	}
	v, e := d.run(ctx, s.client, q, nil)
	if e != nil {
		return empty, e
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if d.session(id, token) != s || s.admin == nil || s.fileSerial != serial || ctx.Err() != nil || q.Binding != recoveryBinding(s) || !d.front() || remoteBuild == "1" || remotePreviewActive() {
		return empty, stale
	}
	if r.Op == "siteList" {
		if v.Sites == nil || len(v.Sites) > 256 {
			return empty, siteRejected
		}
		seen := map[string]bool{}
		for _, name := range v.Sites {
			if !validSite(name) || seen[name] {
				return empty, siteRejected
			}
			seen[name] = true
		}
		return SiteView{Names: v.Sites}, nil
	}
	if v.Remaining < 0 || v.Remaining > 128 || !hexFile.MatchString(v.Version) || !hexFile.MatchString(v.Parent) || !hexFile.MatchString(v.Hash) || v.Size <= 0 || v.Size > 8192 || !validFields(v.Values, v.Lines) || v.Slot != "" && !idPattern.MatchString(v.Slot) {
		return empty, siteRejected
	}
	out := SiteView{Remaining: v.Remaining, Interrupted: v.Interrupted, Path: siteDir + r.Name, Values: v.Values, Lines: v.Lines, Version: v.Version, Hash: v.Hash, Slot: v.Slot, Size: v.Size}
	if r.Op == "siteRead" {
		return out, nil
	}
	if !p.focus.valid() || v.Version != r.Version || !validFields(v.NewValues, v.NewLines) || v.Slot != "" {
		return empty, siteRejected
	}
	for k, x := range q.Values {
		if x != v.NewValues[k] {
			return empty, siteRejected
		}
	}
	out.NewValues = v.NewValues
	out.NewLines = v.NewLines
	out.Diff = siteDiff(v)
	if out.Diff == "" {
		return empty, siteRejected
	}
	out.Backup = siteDir + ".yv-nginx/" + q.ID + "/before"
	q.Parent = v.Parent
	q.Hash = v.Hash
	q.Size = v.Size
	p.until = s.limitReview(b.now().Add(90 * time.Second))
	out.Ticket = randomID()
	out.Until = p.until.UnixMilli()
	p.wire = q
	p.review = FileReview{sudo: true, Verify: true, Confirm: true, Ticket: out.Ticket, Op: r.Op, Path: out.Path, Version: q.Version, Hash: q.Hash, Size: q.Size, Until: out.Until, New: out.Diff, Quarantine: out.Backup, RecoveryID: r.Ref}
	s.filePlan = p
	keep = true
	return out, nil
}
