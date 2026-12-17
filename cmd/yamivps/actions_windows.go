package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"
	sshclient "github.com/Ymakercc/YamiVPS/internal/ssh"
)

var (
	conflict   = fileops.ErrConflict
	restricted = errors.New("该目标未获允许，请检查独立管理身份、授权名单或文件范围")
	unknown    = errors.New("结果未知，请只读核实，切勿直接重试")
	cancelled  = fileops.ErrCancelled
)

// Only values in this structure may come from the renderer. The authorization,
// baseline, local file path and selected identity remain on the Go side.
type Intent struct {
	Kind, Action, Target, Name, Content, Revision, Ref string
	Exclusive                                          bool
}
type Approval struct {
	CurrentText, BackupText                        string
	Code, Title, Account, Endpoint, Target, Detail string
	Expires                                        int64
}
type proposal struct {
	Approval
	req                         Intent
	original                    fileIdentity
	backupHash, writtenRevision string
	publishing                  bool
	rollback                    Record
	job                         transfer
	offset                      int64
	before                      string
	local                       string
	size                        int64
	ctx                         context.Context
}
type Record struct {
	ID, Host, Action, Status string
	At                       int64
	// Only backend code uses the encrypted fields below for read-only verification.
	Kind, Target, Before, Desired, Signature, Destination string
	BackupHash, WrittenHash, WrittenRevision, TransferID  string
}

func (t *tab) cancelWork() {
	if t.cancelJob != nil {
		t.cancelJob()
		t.cancelJob = nil
	}
	t.ticket = nil
	t.Progress = ""
}
func (b *Backend) CancelAction(id, token string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if t := b.match(id, token); t != nil {
		t.cancelWork()
	}
}
func (b *Backend) progress(t *tab, token, msg string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.match(t.ID, token) == t && t.cancelJob != nil {
		t.Progress = msg
	}
}

type jobMode int

const (
	localJobMode jobMode = iota
	adminJobMode
	readApprovalMode
)

func (b *Backend) beginJob(id, token string, mode jobMode) (*tab, context.Context, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.match(id, token)
	if t == nil {
		return nil, nil, stale
	}
	if b.busy || t.pending || t.ticket != nil || t.terminal != nil {
		return nil, nil, errors.New("请先结束当前操作或管理终端")
	}
	if mode == adminJobMode && !t.canManage() {
		return nil, nil, restricted
	}
	ctx, cancel := context.WithTimeout(t.ctx, 10*time.Minute)
	t.pending = true
	t.cancelJob = cancel
	if mode != localJobMode {
		b.busy = true
	}
	return t, ctx, nil
}

func (b *Backend) PrepareAction(id, token string, r Intent) (Approval, error) {
	mode := adminJobMode
	if r.Action == "resumeDownload" && r.Kind == "file" {
		mode = readApprovalMode
	}
	t, ctx, e := b.beginJob(id, token, mode)
	if e != nil {
		return Approval{}, e
	}
	p := &proposal{req: r, ctx: ctx}
	p.Code = randomID()
	p.Endpoint = t.Name + " · " + t.Address + ":" + portNumber(t.Port)
	p.Account = t.Admin
	p.Target = r.Target
	isUnit := r.Kind == "service" || r.Kind == "container"
	if r.Kind == "file" && p.resuming() {
		e = b.bindTransfer(t, token, p)
	} else if isUnit {
		e = checkUnit(t.saved, p)
	} else {
		e = checkFileRequest(t.saved, p)
		if e == nil && r.Action == "rollback" {
			e = b.bindBackup(t, token, p)
		}
	}
	if e == nil && r.Action == "upload" {
		e = b.pickSource(p)
	}
	if e == nil {
		c, end := context.WithTimeout(ctx, 80*time.Second)
		if !b.verify(c) || c.Err() != nil {
			e = denied
		}
		end()
	}
	if e == nil {
		if p.resuming() {
			e = prepareResume(ctx, t.saved, p)
		} else if isUnit {
			p.before, e = unitState(ctx, t.saved, r.Kind, r.Target, true)
			if e == nil {
				e = unitReady(p, t.saved)
			}
		} else {
			e = prepareFile(ctx, t.saved, p)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.busy = false
	if b.hostConflict(t, e, "变更授权") {
		return Approval{}, sshclient.ErrHost
	}
	if b.match(id, token) != t {
		return Approval{}, stale
	}
	t.pending = false
	if ctx.Err() != nil {
		e = cancelled
	}
	t.LastIssue = issueCode(e)
	if e != nil {
		t.cancelWork()
		if e == denied {
			_ = b.audit(id, "变更授权", "未通过本机验证")
		}
		return Approval{}, e
	}
	// A valid Hello return creates a one-use ticket only. No mutation occurs here.
	p.Expires = b.now().Add(90 * time.Second).UnixMilli()
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < 90*time.Second {
		p.Expires = b.now().Add(time.Until(deadline)).UnixMilli()
	}
	b.issueTicket(t, p)
	if e = b.audit(id, "单次授权", "等待明确确认"); e != nil {
		return Approval{}, e
	}
	return p.Approval, nil
}

func (b *Backend) CommitAction(id, token, code string) (string, error) {
	b.mu.Lock()
	t := b.match(id, token)
	if t == nil || t.pending || t.ticket == nil {
		b.mu.Unlock()
		return "", stale
	}
	scope := b.scope(t)
	p := t.ticket.Consume(scope, code, b.now())
	if p == nil {
		b.mu.Unlock()
		return "", stale
	}
	if (p.req.Kind != "file" || p.req.Action != "resumeDownload") && !t.canManage() {
		t.cancelWork()
		b.mu.Unlock()
		return "", restricted
	}
	t.ticket = nil
	t.pending = true
	t.Progress = "正在复核目标"
	b.mu.Unlock()
	r := p.req
	record := Record{ID: code, Host: id, Action: p.Title, Status: "结果未知", Kind: r.Kind, Target: r.Target, Before: p.before, Desired: r.Action, Destination: r.Name, Signature: binding(t.saved)}
	if p.replacing() {
		record.BackupHash = p.backupHash
		record.WrittenHash = digest([]byte(r.Content))
	}
	record.TransferID = p.job.ID
	// Write intent immediately before the first remote mutation. Failure here prevents dispatch.
	dispatched := false
	mark := func() error {
		b.mu.Lock()
		defer b.mu.Unlock()
		if dispatched || b.match(id, token) != t || b.scope(t) != scope || p.ctx.Err() != nil {
			return stale
		}
		record.At = b.now().UnixMilli()
		keep := make([]Record, 0, len(b.data.Changes)+1)
		keep = append(keep, record)
		for _, old := range b.data.Changes {
			if old.Status == "结果未知" || (len(keep) < 200 && old.At > b.now().Add(-time.Duration(b.data.Settings.HistoryDays)*24*time.Hour).UnixMilli()) {
				keep = append(keep, old)
			}
		}
		if len(keep) > 500 {
			return errors.New("待核实记录过多，已停止提交")
		}
		if r.Action == "upload" {
			if e := b.addTransfer(p.job); e != nil {
				return e
			}
		}
		b.data.Changes = keep
		if e := b.audit(id, p.Title, "已记录意图 · 待核实"); e != nil {
			return e
		}
		dispatched = true
		return nil
	}
	var e error
	if p.resuming() {
		e = resumeFile(p.ctx, t.saved, p, mark, func(msg string) { b.progress(t, token, msg) })
	} else if r.Kind == "service" || r.Kind == "container" {
		e = applyUnit(p.ctx, t.saved, p, mark)
	} else {
		e = applyFile(p.ctx, t.saved, p, mark, func(msg string) { b.progress(t, token, msg) })
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.hostConflict(t, e, p.Title) {
		return "", sshclient.ErrHost
	}
	if b.match(id, token) != t || b.scope(t) != scope {
		if dispatched {
			return "", unknown
		}
		return "", stale
	}
	t.pending = false
	t.cancelWork()
	if !dispatched {
		_ = b.audit(id, p.Title, "未提交")
		if e == nil {
			e = conflict
		}
		return "", e
	}
	result := "已核实"
	if e != nil {
		result = "结果未知"
	}
	if p.replacing() && e != nil && !p.publishing {
		result = "未替换"
	}
	if p.job.ID != "" {
		if e == nil {
			b.removeTransfer(p.job.ID)
		} else if !p.publishing {
			result = "传输中断"
		}
	}
	for i := range b.data.Changes {
		if b.data.Changes[i].ID == code {
			b.data.Changes[i].WrittenRevision = p.writtenRevision
			b.data.Changes[i].Status = result
			break
		}
	}
	if b.audit(id, p.Title, result) != nil {
		return "", unknown
	}
	if result == "未替换" {
		return "", e
	}
	if result == "传输中断" && e == conflict {
		return "", errors.New("源文件或已传部分不匹配，已拒绝续传，未覆盖目标")
	}
	if result == "传输中断" {
		return "", errors.New("传输未完成。请在文件页的传输任务中核实后续传。")
	}
	if e != nil {
		return "", unknown
	}
	if r.Kind == "file" {
		return "已提交并核实文件，请刷新目录", nil
	}
	return "已提交并回查目标状态，业务健康请另行确认", nil
}

func binding(h saved) string {
	parts := []string{h.Address, portNumber(h.Port), h.Pin, h.Admin, h.AdminKey, h.User, h.Identity, h.FilesUser, h.FilesKey}
	if h.SOCKS {
		parts = append(parts, h.routeName())
	}
	return digest([]byte(strings.Join(parts, "\x00")))
}

func (b *Backend) Recheck(id, token, code string) (string, error) {
	t, e := b.claim(id, token)
	if e != nil {
		return "", e
	}
	b.mu.Lock()
	if b.match(id, token) != t.tab {
		b.mu.Unlock()
		return "", stale
	}
	i := slices.IndexFunc(b.data.Changes, func(v Record) bool { return v.Host == id && v.ID == code && v.Signature == binding(t.saved) })
	if i < 0 {
		t.pending = false
		t.stopRead()
		b.mu.Unlock()
		return "", stale
	}
	r := b.data.Changes[i]
	b.mu.Unlock()
	msg := ""
	if r.Desired == "resumeDownload" {
		return "", b.finish(t.tab, token, "下载核实", errors.New("请对照下载目的地查看本地文件"))
	}
	if r.Kind == "service" || r.Kind == "container" {
		var current string
		current, e = unitState(t.ctx, t.saved, r.Kind, r.Target, false)
		if e == nil {
			msg = displayUnit(current)
		}
	} else {
		msg, e = readEvidence(t, r)
	}
	if err := b.finish(t.tab, token, "只读核实", e); err != nil {
		return "", err
	}
	return msg + "。回查仅证明当前状态，无法单独证明历史动作已执行。", nil
}
