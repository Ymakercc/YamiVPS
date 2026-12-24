package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/windows"
)

func pairOp(op string) bool { return op == "copy" || op == "move" || op == "rename" }

func validPair(r FileDraft) bool {
	if !pairOp(r.Op) || r.Slot != "" || r.Text != "" || r.Version != "" || !safeManagedPath(r.Path) || !safeManagedPath(r.Destination) || r.Path == r.Destination {
		return false
	}
	// The Linux helper independently resolves the actual login home.
	root, _, found := strings.Cut(r.Path, "/YamiVPS/")
	if !found || root == "" || !strings.HasPrefix(r.Destination, root+"/YamiVPS/") {
		return false
	}
	switch r.Op {
	case "rename":
		return path.Dir(r.Path) == path.Dir(r.Destination)
	case "move":
		return path.Base(r.Path) == path.Base(r.Destination) && path.Dir(r.Path) != path.Dir(r.Destination)
	}
	return true
}

func transferContext(ctx context.Context, large bool) (context.Context, context.CancelFunc) {
	if !large {
		return fileContext(ctx)
	}
	// Never extend the login, lock, or ticket deadline. Only the receipt can outlive dispatch.
	return context.WithTimeout(ctx, 30*time.Minute)
}

func uploadHandle(name string) (*os.File, int, error) {
	if !filepath.IsAbs(name) || len(filepath.VolumeName(name)) != 2 || strings.Contains(name[2:], ":") || !fileops.LocalSafe(name) || fileops.KeyFile(filepath.Base(name)) {
		return nil, 0, fileops.ErrUnsafePath
	}
	root, e := windows.UTF16PtrFromString(name[:2] + "\\")
	if e != nil || windows.GetDriveType(root) != windows.DRIVE_FIXED {
		return nil, 0, fileops.ErrUnsafePath
	}
	u, e := windows.UTF16PtrFromString(name)
	if e != nil {
		return nil, 0, fileops.ErrUnsafePath
	}
	h, e := windows.CreateFile(u, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return nil, 0, fileops.ErrFile
	}
	f := os.NewFile(uintptr(h), name)
	n, e := localPart(f)
	if e != nil || n < 0 || !fileops.LocalSafe(name) {
		f.Close()
		return nil, 0, fileops.ErrUnsafePath
	}
	if n > fileops.MaxTransfer {
		f.Close()
		return nil, 0, errors.New("单个文件最多传输 1 GiB")
	}
	return f, int(n), nil
}

// Hash and scan across arbitrary read boundaries, including the resume boundary.
type contentCheck struct {
	tail []byte
	key  bool
}

func (v *contentCheck) Write(data []byte) (int, error) {
	const marker = "PRIVATE KEY-----"
	head := data[:min(len(data), len(marker)-1)]
	combined := append(v.tail, head...)
	if bytes.Contains(combined, []byte(marker)) || bytes.Contains(data, []byte(marker)) {
		v.key = true
		return 0, fileops.ErrUnsafePath
	}
	if len(data) >= len(marker)-1 {
		combined = data
	}
	v.tail = append(v.tail[:0], combined[max(0, len(combined)-len(marker)+1):]...)
	return len(data), nil
}

func scanUpload(ctx context.Context, f *os.File, total int) (string, error) {
	if _, err := f.Seek(0, 0); err != nil {
		return "", fileops.ErrFile
	}
	check := &contentCheck{}
	sum, err := fileops.Copy(ctx, check, f, int64(total), nil)
	if check.key {
		return "", errors.New(numbers["key"])
	}
	return sum, err
}

func checkPrefix(ctx context.Context, name string, n int, sum string) bool {
	f, size, e := uploadHandle(name)
	if e != nil {
		return false
	}
	defer f.Close()
	if n < 0 || n > size {
		return false
	}
	got, e := fileops.Copy(ctx, io.Discard, io.LimitReader(f, int64(n)), int64(n), nil)
	return e == nil && got == sum
}

func (d *FileDesk) Progress(id, token string) int {
	d.b.mu.Lock()
	defer d.b.mu.Unlock()
	if s := d.session(id, token); s != nil && s.fileProgress != nil {
		return int(s.fileProgress.Load())
	}
	return -1
}

type counted struct {
	r      io.Reader
	n      int
	notify func(int)
}

func (r *counted) Read(p []byte) (int, error) {
	n, e := r.r.Read(p)
	r.n += n
	r.notify(r.n)
	return n, e
}

// Stream to a private Windows file. Publication waits for EOF, successful
// remote exit, a matching digest, and local readback by localPublish.
func receiveLarge(ctx context.Context, local string, q fileWire, send func(context.Context, io.Writer) error, notify func(int)) error {
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() {
		e := send(child, pw)
		_ = pw.CloseWithError(e)
		done <- e
	}()
	h := sha256.New()
	src := io.TeeReader(&counted{r: pr, notify: notify}, io.MultiWriter(h, &contentCheck{}))
	err := localPublish(ctx, local, src, int64(q.Size), nil, func() error {
		if ctx.Err() != nil || hex.EncodeToString(h.Sum(nil)) != q.Hash {
			return fileops.ErrConflict
		}
		return nil
	})
	_ = pr.CloseWithError(io.ErrClosedPipe)
	if err != nil {
		cancel()
		<-done
		return err
	}
	if <-done != nil {
		return fileops.ErrConflict
	}
	return nil
}

func streamFile(ctx context.Context, c *ssh.Client, q fileWire, local string, source *os.File, notify func(int)) (fileReply, error) {
	var reply fileReply
	gate, ok := ctx.Value(dispatchKey{}).(dispatchGate)
	if !ok || remoteBuild == "1" || remotePreviewActive() || !q.Stream || q.Size <= transferLimit || q.Size > fileops.MaxTransfer || q.Offset < 0 || q.Offset > q.Size || !hexFile.MatchString(q.Hash) {
		return reply, stale
	}
	program := q.command()
	if q.sudo {
		if q.User != "root" || q.UID != "0" {
			return reply, stale
		}
	}
	q.Deliver = q.Op == "download"
	q.Commit = !q.Deliver
	hdr, e := json.Marshal(q)
	if e != nil || len(hdr) > 16000 {
		return reply, stale
	}
	var header io.Reader = bytes.NewReader(append(hdr, '\n'))
	if q.Deliver {
		if q.Offset != 0 || source != nil {
			return reply, stale
		}
		deadline, _ := ctx.Deadline()
		err := receiveLarge(gate.receipt, local, q, func(child context.Context, w io.Writer) error {
			ack, end := withDispatch(child, deadline, func() bool { return dispatchValid(ctx) })
			defer end()
			if q.sudo {
				program, header, w = elevated(ctx, program, header, w)
			}
			return runApproved(ack, c, program, header, w)
		}, notify)
		if err != nil {
			return reply, err
		}
		return fileReply{Version: q.Version, Hash: q.Hash, Parent: q.Parent, Size: q.Size}, nil
	}
	if source == nil || (q.Op != "upload" && q.Op != "resume") {
		return reply, stale
	}
	if _, e = source.Seek(int64(q.Offset), io.SeekStart); e != nil {
		return reply, stale
	}
	data := &counted{r: io.LimitReader(source, int64(q.Size-q.Offset)), n: q.Offset, notify: notify}
	output := &limited{n: 2048}
	input := io.MultiReader(header, data)
	var answer io.Writer = output
	if q.sudo {
		program, input, answer = elevated(ctx, program, input, answer)
	}
	e = runApproved(ctx, c, program, input, answer)
	if e == stale {
		return reply, stale
	}
	if e != nil || output.truncated {
		return reply, uncertainFile
	}
	return decodeCommit(output.buf.Bytes(), q)
}
