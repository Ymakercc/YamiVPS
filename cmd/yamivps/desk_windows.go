package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"
	"github.com/Ymakercc/YamiVPS/internal/storage"
	rt "github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/crypto/ssh"
)

// No caller-selected commands, local paths, UIDs or approval flags.
type FileDesk struct {
	watch   func(context.Context) *recoveryFocus
	front   func() bool
	b       *Backend
	pick    func(bool) (string, error)
	confirm func(context.Context, ManagedProfile, FileReview, string) bool
	run     func(context.Context, *ssh.Client, fileWire, []byte) (fileReply, error)
}
type FileDraft struct{ Op, Path, Version, Text, Slot, Destination string }
type FileReview struct {
	Destination                               string
	RecoveryID                                string
	Truncated                                 bool
	Skipped                                   int
	Quarantine                                string
	Trash                                     []TrashItem
	sudo                                      bool
	Verify, Confirm                           bool
	Ticket, Op, Path, Old, New, Version, Hash string
	Size, Offset                              int
	Until                                     int64
	CanRollback                               bool
}
type fileReceipt struct {
	Attempt                                                       string `json:",omitempty"`
	NotCommitted                                                  bool   `json:",omitempty"`
	ID, Binding, Target, Op, Hash, Version, Before, Parent, State string
	At                                                            int64
}
type FileEvent struct {
	Detail        string
	RecoveryID    string
	At            int64
	Op, State, ID string
}
type pendingFile struct {
	focus   *recoveryFocus
	wire    fileWire
	review  FileReview
	local   string
	body    []byte
	until   time.Time
	binding string
}

var hexFile = regexp.MustCompile("^[0-9a-f]{64}$")
var fileKinds = map[string]string{"mkdir": "新建目录", "upload": "上传新文件", "resume": "手动续传", "replace": "备份并替换", "rollback": "备份并恢复", "download": "下载副本"}

func (p *pendingFile) live(now time.Time) bool {
	return now.Before(p.until) && now.UnixMilli() < p.until.UnixMilli()
}
func (s *managedSession) discardPlan() {
	if p := s.filePlan; p != nil {
		p.focus.close()
		clear(p.body)
		s.filePlan = nil
	}
}
func (s *managedSession) forgetFile() {
	s.discardPlan()
	if s.fileCancel != nil {
		s.fileCancel()
	}
	s.fileSerial++
}
func validReceipts(records []fileReceipt) bool {
	if len(records) > 128 {
		return false
	}
	for _, r := range records {
		if !idPattern.MatchString(r.ID) || fileKinds[r.Op] == "" || r.At <= 0 ||
			(r.State != fileVerified && r.State != filePending) || r.Attempt != "" && !idPattern.MatchString(r.Attempt) || r.NotCommitted && (r.State != filePending || r.Attempt == "") {
			return false
		}
		for _, value := range []string{r.Binding, r.Target, r.Hash, r.Parent} {
			if !hexFile.MatchString(value) {
				return false
			}
		}
		if r.Op == "replace" || r.Op == "rollback" {
			if !hexFile.MatchString(r.Before) {
				return false
			}
		} else if r.Before != "" {
			return false
		}
		if r.State == "已核实" && r.Op != "mkdir" {
			if !hexFile.MatchString(r.Version) {
				return false
			}
		} else if r.Version != "" {
			return false
		}
	}
	return true
}

// Display labels are not part of an identity. Renaming a profile must not
// detach the rollback records of the same account on the same pinned host.
func managedBinding(s *managedSession) string {
	h := s.host
	h.Name, h.Group = "", ""
	return bindingOf(h, s.uid, s.admin != nil)
}
func bindingOf(h managedRecord, uid string, sudo bool) string {
	parts := []any{h, uid}
	if sudo {
		parts = append(parts, "sudo")
	}
	v, _ := json.Marshal(parts)
	return digest(v)
}

// M8.8.1 also hashed the labels. After the host and account were verified,
// move matching records to the stable form. The caller holds the lock.
func (b *Backend) adoptFileRecords(h managedRecord, uid string) {
	plain := h
	plain.Name, plain.Group = "", ""
	for _, sudo := range []bool{false, true} {
		old, now := bindingOf(h, uid, sudo), bindingOf(plain, uid, sudo)
		for i := range b.data.FileRecords {
			if b.data.FileRecords[i].Binding == old {
				b.data.FileRecords[i].Binding = now
			}
		}
	}
}
func safeManagedPath(name string) bool {
	lower := strings.ToLower(name)
	for _, sensitive := range []string{"authorized_keys", "id_ecdsa", "id_dsa", "keystore", ".p12", ".ppk", ".kdbx"} {
		if strings.Contains(lower, sensitive) {
			return false
		}
	}
	if !fileops.SafePath(name) || len(name) > 1024 || fileops.Private(name+"/") {
		return false
	}
	for _, part := range strings.Split(strings.TrimPrefix(name, "/"), "/") {
		if strings.HasPrefix(part, ".") || strings.TrimSpace(part) != part || strings.ContainsAny(part, "\u2028\u2029") {
			return false
		}
	}
	return true
}
func plainText(b []byte) bool {
	return len(b) <= textLimit && utf8.Valid(b) && !strings.Contains(string(b), "PRIVATE KEY-----") && !strings.ContainsFunc(string(b), func(r rune) bool {
		return (unicode.IsControl(r) && r != '\n' && r != '\t' && r != '\r') || unicode.Is(unicode.Cf, r)
	})
}
func confirmFileAction(ctx context.Context, h ManagedProfile, v FileReview, local string) bool {
	label := fileLabel(v.Op)
	if v.sudo {
		label = "sudo · root · " + label
	}
	if h.User == "root" {
		label = "root 高权限 · " + label
	}
	body := h.summary() + "\r\n操作   " + label + "\r\n远端   " + v.Path
	if v.Destination != "" {
		body += "\r\n目标   " + v.Destination
	}
	if local != "" {
		body += "\r\n本机   " + local
	}
	body += fmt.Sprintf("\r\n大小   %d 字节\r\nSHA-256   %s", v.Size, v.Hash)
	if v.Version != "" {
		body += "\r\n原版本   " + v.Version
	}
	p := credentialPrompt{ctx: ctx, heading: label, details: true, body: body, label: "核对完整目标和内容摘要。继续后需本人验证，仅批准一次。不会执行文件或重载服务。", action: "核对并验证"}
	if deployWrite(v.Op) {
		p.body = h.summary() + "\r\n" + v.New + "\r\n计划 SHA-256   " + v.Hash
		p.label = "请向下滚动核对全部内容，确认来源可信并暂停其他部署。容器可联网并修改所挂载的数据。"
		if v.Op == "deployPull" {
			p.label = "请核对 Docker Hub 镜像的完整摘要。只拉取镜像，不启动容器或创建数据卷。"
		}
		if v.Op == "deployVolume" {
			p.label = "确认已暂停其他部署。仅初始化本次新建空卷，失败可能保留辅助容器或卷，请核对后再操作。"
		}
		p.action = "核对并验证"
	} else if siteWrite(v.Op) {
		p.body += "\r\n" + v.New + "\r\n自动备份   " + v.Quarantine
		if v.RecoveryID != "" {
			p.body += "\r\n恢复来源   " + v.RecoveryID
		}
		p.label = "确认已暂停所有外部配置修改。只写入磁盘，不重载。请核对差异并完成 Windows Hello。"
		p.action = "已暂停其他写入，验证"
	} else if pairOp(v.Op) || v.Size > transferLimit {
		p.label = "请核对完整来源、目标和摘要。同名不覆盖，请停止其他写入。确认后需要 Windows Hello。"
	} else if recoveryOp(v.Op) {
		p.body += "\r\n恢复编号   " + v.RecoveryID + "\r\n隔离位置   " + v.Quarantine
		p.label = "请核对完整路径和版本。仅限独占文件，请先停止其他写入。此操作需要 Windows Hello。"
	} else if !v.Verify {
		p.label = "请核对目标和内容摘要。仅确认本次管理员操作。"
		p.action = "确认本次操作"
	}
	if !v.Verify {
		p.label = "请核对完整目标和内容摘要，并先停止其他写入。仅确认本次操作，同名目标不会覆盖。"
		if v.Op == "replace" || v.Op == "rollback" {
			p.label = "请核对目标和内容摘要。原版本会先备份，仅确认本次操作。"
		}
		p.action = "确认本次操作"
	}
	return p.show()
}
func (d *FileDesk) session(id, token string) *managedSession {
	b := d.b
	if !b.alive() {
		return nil
	}
	s := b.managed
	if s == nil || s.client == nil || s.id != id || s.token != token || s.uid == "" || s.ctx.Err() != nil {
		return nil
	}
	return s
}
func (d *FileDesk) Cancel(id, token string) {
	d.b.mu.Lock()
	defer d.b.mu.Unlock()
	if s := d.session(id, token); s != nil {
		s.forgetFile()
	}
}
func (d *FileDesk) Recent(id, token string) ([]FileEvent, error) {
	d.b.mu.Lock()
	defer d.b.mu.Unlock()
	s := d.session(id, token)
	if s == nil {
		return nil, stale
	}
	var events []FileEvent
	key := managedBinding(s)
	for _, r := range d.b.data.FileRecords {
		if r.Binding == key {
			events = append(events, FileEvent{At: r.At, Op: fileKinds[r.Op], State: r.outcome(), ID: r.number()})
			if len(events) == 10 {
				break
			}
		}
	}
	return recoveryEvents(events, d.b.data.Events, id, recoveryBinding(s)), nil
}
func (d *FileDesk) previous(s *managedSession, target string) fileReceipt {
	key := managedBinding(s)
	for _, r := range d.b.data.FileRecords {
		if r.Binding == key && r.Target == digest([]byte(target)) && r.Op != "download" {
			return r
		}
	}
	return fileReceipt{}
}

func (d *FileDesk) choose(directory bool) (string, error) {
	if d.pick != nil {
		return d.pick(directory)
	}
	if d.b.ui == nil {
		return "", denied
	}
	if directory {
		return rt.OpenDirectoryDialog(d.b.ui, rt.OpenDialogOptions{Title: "选择本机私有目录 · 新建 .download 副本，不覆盖"})
	}
	return rt.OpenFileDialog(d.b.ui, rt.OpenDialogOptions{Title: "选择上传文件 · 最多 1 GiB，禁止覆盖"})
}

func (d *FileDesk) Propose(id, token string, r FileDraft) (FileReview, error) {
	pair := pairOp(r.Op)
	if remoteBuild == "1" && (recoveryOp(r.Op) || pair) || remotePreviewActive() && r.Op != "preview" {
		return FileReview{}, remoteRestricted
	}
	var out FileReview
	b := d.b
	b.mu.Lock()
	s := d.session(id, token)
	if s != nil && s.job != nil && s.job.detached {
		b.mu.Unlock()
		return out, errJobRunning
	}
	if s == nil || s.reading || b.busy {
		b.mu.Unlock()
		return out, stale
	}
	client := s.client
	if s.admin != nil && remotePreviewActive() {
		b.mu.Unlock()
		return out, remoteRestricted
	}
	if pair && (!validPair(r) || d.front == nil || !d.front()) || !pair && r.Destination != "" {
		b.mu.Unlock()
		return out, errors.New("请在本机选择同一 YamiVPS 私有目录内的有效来源和新目标，不能为同一路径。")
	}
	if recoveryOp(r.Op) {
		if !validRecoveryDraft(r) || d.front == nil || !d.front() {
			b.mu.Unlock()
			return out, errors.New("请在本机前台选择 YamiVPS 私有目录内的单个普通文件或隔离区。")
		}
	} else if r.Slot != "" {
		b.mu.Unlock()
		return out, stale
	}
	if !safeManagedPath(r.Path) {
		b.mu.Unlock()
		return out, errors.New("隐藏文件、敏感路径或无效路径不允许读取内容、下载或修改。")
	}
	s.ops.leave()
	s.shell.hide()
	s.forgetFile()
	edit := r.Op == "replace" || r.Op == "rollback"
	writing := edit || r.Op == "mkdir" || r.Op == "upload" || r.Op == "resume"
	if r.Path == "/" || len(r.Text) > textLimit || r.Op != "replace" && r.Text != "" ||
		edit && !hexFile.MatchString(r.Version) || !edit && r.Version != "" ||
		writing && !strings.Contains(r.Path+"/", "/YamiVPS/") || edit && !strings.Contains(r.Path, "/YamiVPS/") ||
		r.Op != "preview" && !recoveryOp(r.Op) && !pair && fileKinds[r.Op] == "" {
		b.mu.Unlock()
		return out, fileops.ErrUnsafePath
	}
	serial := s.fileSerial
	sudo := s.admin != nil
	binding := managedBinding(s)
	principal := recoveryBinding(s)
	ctx, cancel := fileContext(softContext(s.operationContext(), s))
	s.fileCancel = cancel
	s.reading = true
	b.mu.Unlock()
	defer func() { cancel(); b.mu.Lock(); s.fileCancel = nil; s.reading = false; b.mu.Unlock() }()
	p := &pendingFile{binding: binding}
	if pair || r.Op == "quarantine" || r.Op == "restore" {
		if d.watch == nil {
			return out, focusExpired
		}
		p.focus = d.watch(s.ctx)
		if !p.focus.valid() || !d.front() {
			p.focus.close()
			return out, focusExpired
		}
	}
	keep := false
	defer func() {
		if !keep {
			p.focus.close()
			clear(p.body)
		}
	}()
	q := fileWire{Op: r.Op, Path: r.Path, User: s.host.User, UID: s.uid, ID: randomID(), Version: r.Version}
	if sudo {
		q.sudo = true
		q.UID = "0"
		q.User = "root"
	}
	if pair {
		q.Destination = r.Destination
		q.Binding = principal
	}
	if recoveryOp(r.Op) {
		q.Binding = principal
		q.Ref = r.Slot
	}
	switch r.Op {
	case "upload", "resume":
		name, e := d.choose(false)
		if e != nil || name == "" || ctx.Err() != nil {
			return out, fileops.ErrCancelled
		}
		q.Path = path.Join(r.Path, filepath.Base(name))
		if !safeManagedPath(q.Path) || !fileops.Portable(filepath.Base(name)) {
			return out, fileops.ErrUnsafePath
		}
		p.local = name
		f, n, e := uploadHandle(name)
		if e != nil {
			return out, e
		}
		if n > transferLimit {
			q.Stream = true
			q.Size = n
			q.Hash, e = scanUpload(ctx, f, n)
		} else {
			p.body, e = loadLocal(name)
			q.Hash = digest(p.body)
			q.Size = len(p.body)
		}
		f.Close()
		if e != nil {
			return out, e
		}
		if q.Stream && remoteBuild == "1" {
			return out, remoteRestricted
		}
	case "replace":
		if !plainText([]byte(r.Text)) {
			return out, errors.New(numbers["binary"])
		}
		if strings.HasSuffix(strings.ToLower(r.Path), ".json") && !json.Valid([]byte(r.Text)) {
			return out, errors.New(numbers["format"])
		}
		p.body = []byte(r.Text)
	case "download":
		if !fileops.Portable(path.Base(r.Path)) || !fileops.Portable(path.Base(r.Path)+".download") {
			return out, fileops.ErrUnsafePath
		}
	}
	b.mu.Lock()
	if d.session(id, token) != s || s.fileSerial != serial || ctx.Err() != nil {
		b.mu.Unlock()
		return out, stale
	}
	last := d.previous(s, q.Path)
	b.mu.Unlock()
	if r.Op == "resume" {
		if (last.Op != "upload" && last.Op != "resume") || last.State == "已核实" || last.Hash != q.Hash || !idPattern.MatchString(last.ID) {
			return out, errors.New("找不到同一身份、目标和源内容的中断上传，请核对临时文件")
		}
		q.Parent = last.Parent
		q.ID = last.ID
	}
	if r.Op == "rollback" {
		if last.State != "已核实" || last.Version != r.Version || last.Before == "" || !idPattern.MatchString(last.ID) {
			return out, fileops.ErrConflict
		}
		q.Ref = last.ID
		q.Before = last.Before
	}
	// Never disclose the local upload digest before the one-time approval.
	probe := q
	if q.Op == "upload" || q.Op == "resume" {
		probe.Hash = ""
	}
	v, e := d.run(ctx, client, probe, nil)
	if e != nil {
		return out, e
	}
	defer clear(v.Body)
	defer clear(v.Backup)
	if q.Op == "bin" {
		b.mu.Lock()
		defer b.mu.Unlock()
		if d.session(id, token) != s || s.fileSerial != serial || ctx.Err() != nil || !d.front() {
			return FileReview{}, stale
		}
		return trashListing(q.Path, v)
	}
	if !hexFile.MatchString(v.Parent) || q.Parent != "" && v.Parent != q.Parent {
		return out, fileops.ErrConflict
	}
	q.Parent = v.Parent
	out = FileReview{Destination: q.Destination, sudo: sudo, Op: r.Op, Path: q.Path, Version: v.Version}
	if pair {
		if !hexFile.MatchString(v.Version) || !hexFile.MatchString(v.Hash) || v.Size < 0 || v.Size > fileops.MaxTransfer || len(v.Body)+len(v.Backup) != 0 {
			return out, fileops.ErrConflict
		}
		q.Version = v.Version
		q.Size = v.Size
		q.Hash = v.Hash
	}
	if recoveryOp(q.Op) {
		if !slotPattern.MatchString(v.Slot) || q.Op == "restore" && q.Ref != v.Slot || q.Op == "quarantine" && !strings.HasPrefix(v.Slot, q.ID+"-") || !hexFile.MatchString(v.Version) || !hexFile.MatchString(v.Hash) || v.Size < 0 || v.Size > transferLimit || len(v.Body)+len(v.Backup) != 0 {
			return FileReview{}, fileops.ErrConflict
		}
		q.Ref = v.Slot
		q.Version = v.Version
		q.Size = v.Size
		q.Hash = v.Hash
		out.RecoveryID = recoveryID(q.Ref)
		out.Quarantine = path.Join(path.Dir(q.Path), ".yv-quarantine", q.Ref, path.Base(q.Path))
	}
	if r.Op == "preview" || r.Op == "download" || r.Op == "replace" || r.Op == "rollback" {
		if v.Size < 0 || v.Size > fileops.MaxTransfer || (r.Op != "download" && v.Size > textLimit) || !hexFile.MatchString(v.Hash) ||
			r.Op == "download" && len(v.Body) != 0 || r.Op != "download" && (len(v.Body) != v.Size || digest(v.Body) != v.Hash) ||
			!hexFile.MatchString(v.Version) || r.Version != "" && r.Version != v.Version {
			return FileReview{}, fileops.ErrConflict
		}
		q.Version = v.Version
		if r.Op != "download" {
			if !plainText(v.Body) {
				return FileReview{}, errors.New(numbers["binary"])
			}
			out.Old = string(v.Body)
		}
		if r.Op == "preview" {
			b.mu.Lock()
			defer b.mu.Unlock()
			if d.session(id, token) != s || s.fileSerial != serial || ctx.Err() != nil {
				return FileReview{}, stale
			}
			out.CanRollback = last.State == "已核实" && last.Version == v.Version && last.Before != ""
			out.Hash = v.Hash
			out.Size = v.Size
			return out, nil
		}
		if r.Op == "download" {
			if ctx.Err() != nil {
				return FileReview{}, denied
			}
			q.Stream = v.Size > transferLimit
			if q.Stream && remoteBuild == "1" {
				return out, remoteRestricted
			}
			dir, e := d.choose(true)
			if e != nil || dir == "" || ctx.Err() != nil {
				return FileReview{}, fileops.ErrCancelled
			}
			if !storage.PrivateDirectory(dir) {
				return FileReview{}, storage.ErrPermissions
			}
			p.local = filepath.Join(dir, path.Base(q.Path)+".download")
			q.Hash, q.Size = v.Hash, v.Size
		} else {
			if r.Op == "rollback" {
				if !plainText(v.Backup) || digest(v.Backup) != last.Before {
					return FileReview{}, fileops.ErrConflict
				}
				p.body = slices.Clone(v.Backup)
			}
			if digest(p.body) == v.Hash {
				return FileReview{}, errors.New("内容没有变化")
			}
			out.New = string(p.body)
		}
	}
	if r.Op == "resume" {
		if v.Offset < 0 || v.Offset > q.Size || !checkPrefix(ctx, p.local, v.Offset, v.Prefix) || !hexFile.MatchString(v.Part) {
			return FileReview{}, fileops.ErrConflict
		}
		q.Offset = v.Offset
		q.Part = v.Part
		out.Offset = v.Offset
	}
	if q.Stream && s.guarded(q) {
		if d.watch == nil || d.front == nil || !d.front() {
			return out, focusExpired
		}
		p.focus = d.watch(s.ctx)
		if !p.focus.valid() {
			return out, focusExpired
		}
	}
	if !pair && !q.Stream && !recoveryOp(q.Op) && r.Op != "download" {
		q.Hash = digest(p.body)
		q.Size = len(p.body)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if d.session(id, token) != s || s.fileSerial != serial || ctx.Err() != nil {
		return FileReview{}, stale
	}
	if p.focus != nil && (!p.focus.valid() || !d.front()) {
		return out, focusExpired
	}
	p.until = s.limitReview(b.now().Add(90 * time.Second))
	out.Ticket = randomID()
	out.Hash = q.Hash
	out.Size = q.Size
	out.Until = p.until.UnixMilli()
	need := b.approveFile(s, q)
	out.Verify, out.Confirm = need.hello, need.confirm
	p.wire = q
	p.review = out
	s.filePlan = p
	keep = true
	return out, nil
}

func (d *FileDesk) Apply(id, token, ticket string) error {
	if remotePreviewActive() {
		return remoteRestricted
	}
	b := d.b
	b.mu.Lock()
	s := d.session(id, token)
	if s == nil || s.reading || b.busy || s.filePlan == nil || s.filePlan.review.sudo != (s.admin != nil) || s.filePlan.wire.sudo != (s.admin != nil) || s.filePlan.review.Ticket != ticket || !s.filePlan.live(b.now()) {
		b.mu.Unlock()
		return stale
	}
	p := s.filePlan
	s.filePlan = nil
	defer clear(p.body)
	defer p.focus.close()
	serial := s.fileSerial
	ctx, cancel := context.WithCancel(s.operationContext())
	s.fileCancel = cancel
	s.reading = true
	b.busy = true
	need := b.approveFile(s, p.wire)
	p.review.Verify = need.hello
	job := &remoteJob{readOnly: p.wire.Op == "download"}
	s.job = job
	client := s.client
	risk := s.guarded(p.wire)
	daily := s.relaxed && !need.confirm
	b.mu.Unlock()
	defer func() {
		cancel()
		b.mu.Lock()
		s.fileCancel = nil
		s.fileProgress = nil
		s.reading = false
		s.endJob()
		b.busy = false
		b.mu.Unlock()
	}()
	if deployWrite(p.wire.Op) && (!p.wire.sudo || p.wire.Deployment == nil || p.review.New != p.wire.Deployment.summary()) {
		return deployRejected
	}
	if siteWrite(p.wire.Op) && !p.wire.sudo {
		return siteRejected
	}
	if risk && (remoteBuild == "1" || p.wire.Op == "bin" || p.review.Op != p.wire.Op) {
		return remoteRestricted
	}
	focused := func() bool {
		return daily || !risk && !p.review.sudo || d.front != nil && (!risk || p.focus.valid()) && d.front()
	}
	if risk {
		if !focused() {
			return focusExpired
		}
		ctx = context.WithValue(ctx, focusKey{}, p.focus)
	}
	approve, end := context.WithDeadline(ctx, p.until)
	defer end()
	if !focused() || need.confirm && !d.confirm(approve, s.host.ManagedProfile, p.review, p.local) || approve.Err() != nil {
		return denied
	}
	if risk && need.hello {
		if !focused() {
			return focusExpired
		}
		p.focus.prompt.Store(0)
		p.focus.hello.Store(true)
		ok := b.hello(approve)
		live := focused()
		p.focus.hello.Store(false)
		if !ok || approve.Err() != nil {
			return denied
		}
		if !live {
			return focusExpired
		}
	} else if need.hello && (!focused() || !b.hello(approve) || approve.Err() != nil) {
		return denied
	}
	q := p.wire
	var source *os.File
	if q.Stream && q.Op != "download" {
		f, n, e := uploadHandle(p.local)
		if e != nil {
			return e
		}
		source = f
		defer source.Close()
		got, e := scanUpload(approve, f, n)
		if e != nil || n != q.Size || got != q.Hash {
			return fileops.ErrConflict
		}
	} else if q.Op == "upload" || q.Op == "resume" {
		data, e := loadLocal(p.local)
		defer clear(data)
		if e != nil || digest(data) != q.Hash {
			return fileops.ErrConflict
		}
	}
	b.mu.Lock()
	if d.session(id, token) != s || s.fileSerial != serial || !p.live(b.now()) || p.binding != managedBinding(s) || !focused() || approve.Err() != nil {
		b.mu.Unlock()
		return stale
	}
	q.Attempt = randomID()
	if risk && !q.Stream {
		return d.commitRecoveryLocked(s, job, id, token, serial, p, q, ctx, approve)
	}
	rec := fileReceipt{Attempt: q.Attempt, ID: q.ID, Binding: p.binding, Target: digest([]byte(q.Path)), Op: q.Op, Hash: q.Hash, Parent: q.Parent, At: b.now().UnixMilli(), State: filePending}
	if q.Op == "replace" || q.Op == "rollback" {
		rec.Before = digest([]byte(p.review.Old))
	}
	records := b.data.FileRecords
	b.data.FileRecords = append([]fileReceipt{rec}, records[:min(127, len(records))]...)
	label := "文件 · " + fileKinds[q.Op] + " · " + rec.number()
	if err := b.audit(id, label, "已确认，结果待核对"); err != nil {
		b.mu.Unlock()
		return err
	}
	var progress atomic.Int64
	if q.Stream {
		progress.Store(int64(q.Offset))
		s.fileProgress = &progress
	}
	b.mu.Unlock()
	op, stop := transferContext(ctx, q.Stream)
	defer stop()
	send, stopSend := withDispatch(op, p.until, func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.begins(s, job, func() bool {
			return d.session(id, token) == s && s.fileSerial == serial && p.live(b.now()) && p.binding == managedBinding(s) && focused() && approve.Err() == nil
		})
	})
	defer stopSend()
	var result fileReply
	var err error
	if !dispatchValid(send) {
		err = stale
	} else if q.Stream {
		result, err = streamFile(send, client, q, p.local, source, func(n int) { progress.Store(int64(n)) })
	} else if q.Op == "download" {
		q.Deliver = true
		result, err = d.run(send, client, q, nil)
		defer clear(result.Body)
		if err == nil && (result.Parent != q.Parent || len(result.Body) != q.Size || result.Size != q.Size || result.Version != p.review.Version || result.Hash != q.Hash || digest(result.Body) != q.Hash) {
			err = fileops.ErrConflict
		}
		if err == nil {
			err = publishLocal(send, filepath.Dir(p.local), path.Base(q.Path), result.Body, q.Hash)
		}
	} else {
		q.Commit = true
		result, err = d.run(send, client, q, p.body[q.Offset:])
		if err == nil && (result.Parent != q.Parent || q.Op != "mkdir" && (result.Hash != q.Hash || result.Size != q.Size || !hexFile.MatchString(result.Version))) {
			err = uncertainFile
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if (d.session(id, token) != s && !b.settled(s, job)) || s.fileSerial != serial || op.Err() != nil || len(b.data.FileRecords) == 0 || b.data.FileRecords[0] != rec {
		return uncertainFile
	}
	if err == nil {
		rec.State = fileVerified
		if q.Op != "mkdir" {
			rec.Version = result.Version
		}
	} else {
		// The download helper only reads. localPublish has no fallible step
		// after its atomic rename. A failed download has not published a target.
		_, refused := err.(*noFileCommit)
		rec.NotCommitted = refused || err == stale || q.Op == "download"
		if !rec.NotCommitted {
			err = uncertainFile
		}
	}
	b.data.FileRecords[0] = rec
	if b.audit(id, label, rec.outcome()) != nil {
		return uncertainFile
	}
	return err
}
