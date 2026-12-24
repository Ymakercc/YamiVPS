package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"
	"github.com/Ymakercc/YamiVPS/internal/storage"
	rt "github.com/wailsapp/wails/v2/pkg/runtime"
	"golang.org/x/crypto/ssh"
)

// Files anywhere on the server. The helper decides which paths may be read or
// written. This side binds each request to one account, version and approval.

//go:embed scripts/host_files.py
var hostProgram string
var hostCommand = "/usr/bin/python3 -I -S -B -c '" + strings.ReplaceAll(hostProgram, "'", "'\"'\"'") + "'"

const (
	hostTextLimit = 1 << 20
	batchFiles    = 2000
)

var copyPattern = regexp.MustCompile("^[0-9]{13}-[0-9a-f]{32}$")

type FileCopy struct {
	Slot string
	Size int
	At   int64
}
type hostReply struct {
	Locked, Real, Before string
	Folder               bool
	Copies               []FileCopy
	Count                int
	Names                []string
}

// Shown by the page and by the native window, in addition to FileReview.
type hostReview struct {
	wide       bool
	Locked     string     // why this file is view-only
	Copies     []FileCopy // earlier versions
	Real       string     // where a link leads
	Folder     bool
	Files      int      // number of files in one upload
	Overwrites int      // existing files that are backed up and replaced
	Names      []string // the first of those files
	Binary     bool     // the versions cannot be compared as text
	Note       string   // what the native window lists for a site or project
}

func (v FileReview) promptBody() string {
	var text string
	if v.Files > 0 {
		text += fmt.Sprintf("\r\n文件   %d 个，覆盖 %d 个", v.Files, v.Overwrites)
	}
	if len(v.Names) > 0 {
		text += "\r\n将覆盖   " + strings.Join(v.Names, "\r\n         ")
		if more := v.Overwrites - len(v.Names); more > 0 {
			text += fmt.Sprintf("\r\n         另有 %d 个", more)
		}
	}
	return text
}
func (v FileReview) promptLabel() string {
	switch {
	case v.Op == "replace" || v.Op == "rollback" || v.Overwrites > 0:
		return "请核对目标和内容。原文件会先备份再替换，所有者和权限不变。仅确认本次操作，不会重启服务。"
	case v.Op == "download":
		return "请核对来源和保存位置。仅确认本次操作。"
	}
	return "请核对目标位置。如果同名文件在确认期间出现，不会覆盖。仅确认本次操作。"
}

func hostOp(op string) bool {
	switch op {
	case "preview", "copies", "resolve", "download", "mkdir", "upload", "folder", "resume", "replace", "rollback":
		return true
	}
	return false
}
func hostPath(p string) bool { return p != "/" && directoryPath(p) }

// programPart returns a helper without its last statement, which starts it, so
// that another helper can be appended.
func programPart(source string) string {
	return source[:strings.LastIndex(source, "\nif __name__ == \"__main__\":\n")]
}

// Records keep the kinds that earlier versions of this workspace can read.
func recordOp(op string) string {
	if op == "batch" {
		return "upload"
	}
	return op
}
func (q fileWire) command() string {
	switch {
	case q.Wide:
		return hostCommand
	case siteOp(q.Op):
		return siteCommand
	case composeOp(q.Op):
		return composeCommand
	}
	return fileCommand
}
func (q fileWire) overwrites() bool {
	switch q.Op {
	case "upload", "resume":
		return q.Version != ""
	case "batch":
		return q.Count > 0
	}
	return false
}

// These can copy a large file on the server before they reply.
func (q fileWire) slow() bool {
	return siteWrite(q.Op) || composeWrite(q.Op) || q.Op == "batch" || q.Wide && (q.Op == "upload" || q.Op == "resume" || q.Op == "rollback")
}

// Bidirectional controls can make a line read differently from what it does.
func hostText(b []byte) bool {
	return len(b) <= hostTextLimit && utf8.Valid(b) && !bytes.Contains(b, []byte("PRIVATE KEY-----")) && !strings.ContainsFunc(string(b), func(r rune) bool {
		return unicode.IsControl(r) && !strings.ContainsRune("\n\t\r\f", r) || unicode.Is(unicode.Bidi_Control, r)
	})
}

// A local name for a downloaded file. ".download" is appended to it.
func localName(base string) string {
	name := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`:*?"<>|`, r) {
			return '_'
		}
		return r
	}, strings.TrimSpace(base))
	name = strings.TrimRight(name, " .")
	if !fileops.Portable(name) {
		name = "_" + name
	}
	return name
}

func (d *FileDesk) proposeHost(id, token string, r FileDraft) (FileReview, error) {
	var none FileReview
	versioned := r.Op == "replace" || r.Op == "rollback"
	if !hostPath(r.Path) || r.Destination != "" || versioned != (r.Version != "") || versioned && !hexFile.MatchString(r.Version) ||
		r.Op != "replace" && r.Text != "" || (r.Op == "rollback") != (r.Slot != "") || r.Slot != "" && !copyPattern.MatchString(r.Slot) {
		return none, errors.New(numbers["path"])
	}
	if r.Op == "replace" && len(r.Text) > hostTextLimit {
		return none, errors.New(numbers["large"])
	}
	if r.Op == "replace" && !hostText([]byte(r.Text)) {
		return none, errors.New(numbers["binary"])
	}
	b := d.b
	b.mu.Lock()
	s := d.session(id, token)
	if s != nil && s.job != nil && s.job.detached {
		b.mu.Unlock()
		return none, errJobRunning
	}
	if s == nil || s.reading || b.busy {
		b.mu.Unlock()
		return none, stale
	}
	s.ops.leave()
	s.shell.hide()
	s.forgetFile()
	serial, client, sudo := s.fileSerial, s.client, s.admin != nil
	p := &pendingFile{binding: managedBinding(s)}
	q := fileWire{Wide: true, Op: r.Op, Path: r.Path, User: s.host.User, UID: s.uid, ID: randomID(), Version: r.Version, Ref: r.Slot}
	if sudo {
		q.sudo, q.UID, q.User = true, "0", "root"
	}
	// Long enough to choose files in a system window and to hash them.
	ctx, cancel := context.WithTimeout(softContext(s.operationContext(), s), 5*time.Minute)
	s.fileCancel = cancel
	s.reading = true
	b.mu.Unlock()
	defer func() { cancel(); b.mu.Lock(); s.fileCancel = nil; s.reading = false; b.mu.Unlock() }()
	keep := false
	defer func() {
		if !keep {
			p.focus.close()
			clear(p.body)
		}
	}()
	current := func() bool { return d.session(id, token) == s && s.fileSerial == serial && ctx.Err() == nil }

	switch r.Op {
	case "upload", "folder", "resume":
		if e := d.sources(ctx, r, &q, p); e != nil {
			return none, e
		}
	case "replace":
		p.body = []byte(r.Text)
	case "mkdir":
		q.Hash = digest(nil)
	}
	if r.Op == "resume" {
		b.mu.Lock()
		last := d.previous(s, q.Path)
		b.mu.Unlock()
		if last.Op != "upload" && last.Op != "resume" || last.State == fileVerified || last.Hash != q.Hash || !idPattern.MatchString(last.ID) {
			return none, errors.New("找不到这个文件的中断上传，请重新上传。")
		}
		q.Parent, q.ID = last.Parent, last.ID
	}
	// The digest of a local file leaves this computer only after approval.
	probe := q
	var listing []byte
	if q.Op == "upload" || q.Op == "resume" || q.Op == "batch" {
		probe.Hash = ""
	}
	if q.Op == "batch" {
		listing = batchManifest(p.batch, false)
		probe.Manifest = len(listing)
	}
	ask, stop := fileContext(ctx)
	v, e := d.run(ask, client, probe, listing)
	stop()
	if e != nil {
		return none, e
	}
	defer clear(v.Body)
	defer clear(v.Backup)
	if !hexFile.MatchString(v.Parent) || q.Parent != "" && v.Parent != q.Parent {
		return none, fileops.ErrConflict
	}
	q.Parent = v.Parent
	out := FileReview{sudo: sudo, Op: q.Op, Path: q.Path, hostReview: hostReview{wide: true}}
	hashed := hexFile.MatchString(v.Version) && hexFile.MatchString(v.Hash) && v.Size >= 0 && v.Size <= fileops.MaxTransfer
	switch q.Op {
	case "resolve":
		if v.Real != "/" && !hostPath(v.Real) {
			return none, fileops.ErrConflict
		}
		out.Real, out.Folder = v.Real, v.Folder
	case "copies":
		if !hexFile.MatchString(v.Version) {
			return none, fileops.ErrConflict
		}
		out.Version = v.Version
		for _, c := range v.Copies {
			if len(out.Copies) == 64 || !copyPattern.MatchString(c.Slot) || c.Size < 0 || c.At <= 0 || c.At > 8640000000000000 {
				return none, fileops.ErrConflict
			}
			out.Copies = append(out.Copies, c)
		}
	case "preview":
		if !hashed || len(v.Body) != v.Size || digest(v.Body) != v.Hash {
			return none, fileops.ErrConflict
		}
		if !hostText(v.Body) {
			return none, errors.New(numbers["binary"])
		}
		out.Old, out.Version, out.Hash, out.Size = string(v.Body), v.Version, v.Hash, v.Size
		if v.Locked != "" {
			if out.Locked = numbers[v.Locked]; out.Locked == "" {
				out.Locked = numbers["denied"]
			}
		}
	case "download":
		if !hashed {
			return none, fileops.ErrConflict
		}
		q.Version, q.Hash, q.Size, q.Stream = v.Version, v.Hash, v.Size, v.Size > transferLimit
		dir, e := d.choose(true)
		if e != nil || dir == "" || ctx.Err() != nil {
			return none, fileops.ErrCancelled
		}
		if !storage.PrivateDirectory(dir) {
			return none, storage.ErrPermissions
		}
		p.local = filepath.Join(dir, localName(path.Base(q.Path))+".download")
		out.Version = v.Version
	case "replace", "rollback":
		if !hashed || v.Version != q.Version {
			return none, fileops.ErrConflict
		}
		p.before, out.Version = v.Hash, v.Version
		if q.Op == "replace" {
			if digest(v.Body) != v.Hash || !hostText(v.Body) {
				return none, fileops.ErrConflict
			}
			q.Hash, q.Size = digest(p.body), len(p.body)
			if q.Hash == v.Hash {
				return none, errors.New(numbers["same"])
			}
			out.Old, out.New = string(v.Body), r.Text
			break
		}
		if !hexFile.MatchString(v.Before) || v.Offset < 0 || v.Offset > fileops.MaxTransfer {
			return none, fileops.ErrConflict
		}
		q.Hash, q.Size = v.Before, v.Offset
		out.Binary = v.Body == nil && v.Backup == nil
		if !out.Binary {
			if digest(v.Body) != v.Hash || digest(v.Backup) != v.Before || !hostText(v.Body) || !hostText(v.Backup) {
				return none, fileops.ErrConflict
			}
			out.Old, out.New = string(v.Body), string(v.Backup)
		}
	case "upload", "resume":
		if v.Version != "" {
			if !hashed {
				return none, fileops.ErrConflict
			}
			q.Version, out.Overwrites, out.Names = v.Version, 1, []string{path.Base(q.Path)}
		}
		if q.Op == "resume" {
			if v.Offset < 0 || v.Offset > q.Size || !hexFile.MatchString(v.Part) || !checkPrefix(ctx, p.local, v.Offset, v.Prefix) {
				return none, fileops.ErrConflict
			}
			q.Offset, q.Part, out.Offset = v.Offset, v.Part, v.Offset
		}
	case "batch":
		if !hexFile.MatchString(v.Version) || v.Count < 0 || v.Count > len(p.batch) || len(v.Names) != min(20, v.Count) {
			return none, fileops.ErrConflict
		}
		for _, name := range v.Names {
			if !hostPath("/" + name) {
				return none, fileops.ErrConflict
			}
		}
		q.Version, q.Count = v.Version, v.Count
		out.Files, out.Overwrites, out.Names = len(p.batch), v.Count, v.Names
	}
	if q.Op == "resolve" || q.Op == "copies" || q.Op == "preview" {
		b.mu.Lock()
		defer b.mu.Unlock()
		if !current() {
			return none, stale
		}
		return out, nil
	}
	if s.guarded(q) {
		if d.watch == nil || d.front == nil || !d.front() {
			return none, focusExpired
		}
		p.focus = d.watch(s.ctx)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !current() {
		return none, stale
	}
	if p.focus != nil && (!p.focus.valid() || !d.front()) {
		return none, focusExpired
	}
	p.until = s.limitReview(b.now().Add(90 * time.Second))
	out.Ticket, out.Until = randomID(), p.until.UnixMilli()
	out.Hash, out.Size = q.Hash, q.Size
	need := b.approveFile(s, q)
	out.Verify, out.Confirm = need.hello, need.confirm
	p.wire, p.review = q, out
	s.filePlan = p
	keep = true
	return out, nil
}

// ---- Local sources ----

type localFile struct {
	path, name, hash string // name is relative to the target folder, with slashes
	size             int
}

func (d *FileDesk) chooseMany(folder bool) ([]string, error) {
	if d.many != nil {
		return d.many(folder)
	}
	if folder {
		if d.b.ui == nil {
			return nil, denied
		}
		dir, e := rt.OpenDirectoryDialog(d.b.ui, rt.OpenDialogOptions{Title: "选择要上传的文件夹 · 同名文件先备份再覆盖"})
		return []string{dir}, e
	}
	if d.pick != nil {
		name, e := d.pick(false)
		return []string{name}, e
	}
	if d.b.ui == nil {
		return nil, denied
	}
	return rt.OpenMultipleFilesDialog(d.b.ui, rt.OpenDialogOptions{Title: "选择上传文件，可多选 · 同名文件先备份再覆盖"})
}

// sources asks for local files and turns them into one upload or one batch.
func (d *FileDesk) sources(ctx context.Context, r FileDraft, q *fileWire, p *pendingFile) error {
	var names []string
	var e error
	if r.Op == "resume" {
		var name string
		name, e = d.choose(false)
		names = []string{name}
	} else {
		names, e = d.chooseMany(r.Op == "folder")
	}
	if e != nil || len(names) == 0 || names[0] == "" || ctx.Err() != nil {
		return fileops.ErrCancelled
	}
	if r.Op == "folder" || len(names) > 1 {
		if p.batch, e = collect(ctx, names, r.Op == "folder"); e != nil {
			return e
		}
		for _, f := range p.batch {
			if !hostPath(r.Path + "/" + f.name) {
				return fmt.Errorf("%s：%s", f.name, numbers["path"])
			}
			q.Size += f.size
		}
		p.body = batchManifest(p.batch, true)
		q.Op, q.Hash, q.Manifest = "batch", digest(p.body), len(p.body)
		p.local = filepath.Dir(names[0])
		if r.Op == "folder" {
			p.local = names[0]
		}
		if len(p.body) > 1<<20 {
			return errors.New(numbers["batch"])
		}
		return nil
	}
	name := names[0]
	if q.Path = path.Join(r.Path, filepath.Base(name)); !hostPath(q.Path) {
		return errors.New(numbers["path"])
	}
	p.local = name
	f, n, e := uploadHandle(name)
	if e != nil {
		return localReason(name, e)
	}
	defer f.Close()
	if n > transferLimit {
		q.Stream, q.Size = true, n
		q.Hash, e = scanUpload(ctx, f, n)
		return e
	}
	if q.Hash, e = scanUpload(ctx, f, n); e != nil {
		return e
	}
	if p.body, e = loadLocal(name); e != nil || digest(p.body) != q.Hash {
		return fileops.ErrConflict
	}
	q.Size = n
	return nil
}
func localReason(name string, e error) error {
	if fileops.KeyFile(filepath.Base(name)) {
		return errors.New(numbers["key"])
	}
	return e
}

func collect(ctx context.Context, names []string, folder bool) ([]localFile, error) {
	var files []localFile
	total := 0
	add := func(full, name string) error {
		if len(files) == batchFiles {
			return errors.New(numbers["batch"])
		}
		f, n, e := uploadHandle(full)
		if e != nil {
			return fmt.Errorf("%s：%w", name, localReason(full, e))
		}
		defer f.Close()
		if total += n; total > fileops.MaxTransfer {
			return errors.New(numbers["batch"])
		}
		sum, e := scanUpload(ctx, f, n)
		if e != nil {
			return fmt.Errorf("%s：%w", name, e)
		}
		files = append(files, localFile{path: full, name: name, hash: sum, size: n})
		return nil
	}
	if !folder {
		for _, name := range names {
			if e := add(name, filepath.Base(name)); e != nil {
				return nil, e
			}
		}
		return files, nil
	}
	root := filepath.Clean(names[0])
	e := filepath.WalkDir(root, func(full string, entry fs.DirEntry, e error) error {
		if e != nil || ctx.Err() != nil {
			return fileops.ErrFile
		}
		if entry.IsDir() {
			return nil
		}
		// Keep the name of the chosen folder. A link is refused by uploadHandle.
		relative, e := filepath.Rel(filepath.Dir(root), full)
		if e != nil {
			return fileops.ErrFile
		}
		return add(full, filepath.ToSlash(relative))
	})
	if e == nil && len(files) == 0 {
		e = errors.New("文件夹里没有可上传的文件。")
	}
	return files, e
}

// One row per file: name, size and, once approved, the digest.
func batchManifest(files []localFile, hashes bool) []byte {
	rows := make([][]any, len(files))
	for i, f := range files {
		rows[i] = []any{f.name, f.size}
		if hashes {
			rows[i] = append(rows[i], f.hash)
		}
	}
	raw, _ := json.Marshal(rows)
	return raw
}

// openBatch holds every source open, so nothing can change while it is sent.
func openBatch(ctx context.Context, files []localFile) ([]*os.File, error) {
	var open []*os.File
	for _, item := range files {
		f, n, e := uploadHandle(item.path)
		if e != nil {
			return open, fmt.Errorf("%s：%w", item.name, e)
		}
		open = append(open, f)
		sum, e := scanUpload(ctx, f, n)
		if e != nil || n != item.size || sum != item.hash {
			return open, fmt.Errorf("%s：%w", item.name, fileops.ErrConflict)
		}
	}
	return open, nil
}
func closeAll(files []*os.File) {
	for _, f := range files {
		f.Close()
	}
}

// ---- Batch transfer ----

// batchStopped means that some files were written and the rest were not.
type batchStopped struct {
	done, all    int
	name, reason string
}

func (e *batchStopped) Error() string {
	return fmt.Sprintf("已写入 %d / %d 个文件，在 %s 处停止：%s 重新上传同一批即可继续，相同的文件会跳过。", e.done, e.all, e.name, e.reason)
}

func sendBatch(ctx context.Context, c *ssh.Client, q fileWire, manifest []byte, files []localFile, open []*os.File, notify func(int)) (fileReply, error) {
	if len(open) != len(files) || len(files) == 0 || digest(manifest) != q.Hash || remoteBuild == "1" || remotePreviewActive() || q.sudo && (q.User != "root" || q.UID != "0") {
		return fileReply{}, stale
	}
	program := q.command()
	q.Commit = true
	hdr, e := json.Marshal(q)
	if e != nil || len(hdr) > 16000 {
		return fileReply{}, stale
	}
	var content []io.Reader
	for i, f := range open {
		if _, e := f.Seek(0, io.SeekStart); e != nil {
			return fileReply{}, stale
		}
		content = append(content, io.LimitReader(f, int64(files[i].size)))
	}
	input := io.MultiReader(bytes.NewReader(append(hdr, '\n')), bytes.NewReader(manifest), &counted{r: io.MultiReader(content...), notify: notify})
	output := &limited{n: 4096}
	var answer io.Writer = output
	if q.sudo {
		program, input, answer = elevated(ctx, program, input, answer)
	}
	e = runApproved(ctx, c, program, input, answer)
	if e == stale {
		return fileReply{}, stale
	}
	if e != nil || output.truncated {
		return fileReply{}, uncertainFile
	}
	if stopped := decodeStopped(output.buf.Bytes(), q, len(files)); stopped != nil {
		return fileReply{}, stopped
	}
	return decodeCommit(output.buf.Bytes(), q)
}

func decodeStopped(raw []byte, q fileWire, all int) error {
	var r struct {
		Attempt, Error, Failed string
		Done                   *int
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&r) != nil || r.Done == nil || r.Attempt != q.Attempt || *r.Done < 0 || *r.Done >= all || !hostPath("/"+r.Failed) {
		return nil
	}
	reason := numbers[r.Error]
	if reason == "" {
		reason = numbers["storage"] + "。"
	}
	return &batchStopped{*r.Done, all, r.Failed, reason}
}
