package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

const testFolder = "/home/viewer/YamiVPS"

func yesFile(context.Context, ManagedProfile, FileReview, string) bool { return true }
func TestDeskBoundary(t *testing.T) {
	m, f, id := mockManaged(t, "ok", "viewer", "password")
	check(t, m.Connect(id, false))
	status, e := m.Status()
	check(t, e)
	token := status.Token
	var writes atomic.Int32
	d := FileDesk{b: m.b, confirm: yesFile, run: func(ctx context.Context, c *ssh.Client, q fileWire, data []byte) (fileReply, error) {
		if q.Commit {
			writes.Add(1)
			return fileReply{}, uncertainFile
		}
		return fileReply{Parent: digest(nil)}, nil
	}}
	draft := FileDraft{Op: "mkdir", Path: testFolder}
	propose := func() string { v, e := d.Propose(id, token, draft); check(t, e); return v.Ticket }
	rejected := func(k string) {
		t.Helper()
		if d.Apply(id, token, k) == nil {
			t.Fatal("stale approval")
		}
	}
	for _, p := range []string{"/", "etc/a", "/home/viewer/YamiVPS/../f", testFolder + "/.yv-quarantine/x", testFolder + "/\u202e"} {
		if _, e := d.Propose(id, token, FileDraft{Op: "mkdir", Path: p}); e == nil {
			t.Fatal("accepted path")
		}
	}
	if _, e := d.Propose(id, token, FileDraft{Op: "replace", Path: testFolder + "/x.txt"}); e == nil {
		t.Fatal("missing revision")
	}
	k := propose()
	if d.Apply(id, "other", k) == nil || d.Apply("other", token, k) == nil {
		t.Fatal("binding")
	}
	d.Cancel(id, token)
	rejected(k)
	k = propose()
	m.b.mu.Lock()
	m.b.managed.filePlan.until = m.b.now().Add(-time.Second)
	m.b.mu.Unlock()
	rejected(k)
	k = propose()
	if _, e := m.Read(id, token, "services", ""); e != nil {
		t.Fatal(e)
	}
	rejected(k)
	d.confirm = func(context.Context, ManagedProfile, FileReview, string) bool { d.Cancel(id, token); return true }
	k = propose()
	rejected(k)
	rejected(k)
	d.confirm = yesFile
	m.b.verify = func(context.Context) bool { return false }
	rejected(propose())
	if writes.Load() != 0 {
		t.Fatal("unapproved write")
	}
	m.b.verify = func(context.Context) bool { return true }
	k = propose()
	if !errors.Is(d.Apply(id, token, k), uncertainFile) {
		t.Fatal("unknown result lost")
	}
	rejected(k)
	log, e := d.Recent(id, token)
	check(t, e)
	if len(log) != 1 || log[0].State != fileUnknown || writes.Load() != 1 || f.sends.Load() != 1 {
		t.Fatal("replayed")
	}
	k = propose()
	m.b.verify = func(context.Context) bool { m.Disconnect(); return true }
	rejected(k)
	if writes.Load() != 1 {
		t.Fatal("disconnected write")
	}
}
func TestDeskDownload(t *testing.T) {
	dir := t.TempDir()
	data := []byte("local fixture")
	write := func(base string) error { return publishLocal(context.Background(), dir, base, data, digest(data)) }
	for _, name := range []string{"../x", "a:b", "COM1.txt", "NUL", "LPT1", "a\\b", "id_rsa", "site.key", "file. "} {
		if write(name) == nil {
			t.Fatal(name)
		}
	}
	check(t, write("test.txt"))
	if write("test.txt") == nil {
		t.Fatal("collision")
	}
	name := filepath.Join(dir, "test.txt.download")
	out, e := os.ReadFile(name)
	check(t, e)
	if !bytes.Equal(out, data) {
		t.Fatal("roundtrip")
	}
	check(t, os.Link(name, filepath.Join(dir, "other.txt")))
	if _, e = loadLocal(name); e == nil {
		t.Fatal("hard link")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if publishLocal(ctx, dir, "cancel.txt", data, digest(data)) == nil {
		t.Fatal("cancelled")
	}
}
func TestDeskMany(t *testing.T) {
	m, _, id := mockManaged(t, "many", "viewer", "password")
	check(t, m.Connect(id, false))
	v, e := m.Status()
	check(t, e)
	result, e := m.Read(id, v.Token, "files", "/")
	check(t, e)
	if result.Files == nil || len(result.Files.Rows) != 2000 || !result.Files.Truncated {
		t.Fatal("listing cap")
	}
}

func TestDeskReparse(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "target")
	check(t, os.Mkdir(target, 0700))
	link := filepath.Join(base, "link")
	if e := os.Symlink(target, link); e != nil {
		// NTFS junctions are reparse points too and do not require developer mode.
		if os.Getenv("YAMI_M82_JUNCTION") != "1" {
			t.Skip("opt in to junction fixture when directory symlinks are unavailable")
		}
		cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe"), "-NoProfile", "-NonInteractive", "-Command", "$ErrorActionPreference='Stop';New-Item -ItemType Junction -Path link -Target (Resolve-Path -LiteralPath target).Path | Out-Null")
		cmd.Dir = base
		check(t, cmd.Run())
		a, err := os.Stat(link)
		check(t, err)
		b, err := os.Stat(target)
		check(t, err)
		if !os.SameFile(a, b) {
			t.Fatal("fixture")
		}

	}
	if dir, e := channelDirectory(link); e == nil {
		dir.close()
		t.Fatal("session accepted junction")
	}
	if publishLocal(context.Background(), link, "file", nil, digest(nil)) == nil {
		t.Fatal("reparse")
	}
	items, e := os.ReadDir(target)
	check(t, e)
	if len(items) != 0 {
		t.Fatal("unexpected output")
	}
}

func TestDeskNoHelper(t *testing.T) {
	m, _, id := mockManaged(t, "files", "viewer", "password")
	check(t, m.Connect(id, false))
	v, e := m.Status()
	check(t, e)
	d := FileDesk{b: m.b, confirm: yesFile, run: runFileScript}
	if _, e = d.Propose(id, v.Token, FileDraft{Op: "mkdir", Path: testFolder}); !errors.Is(e, noHelper) {
		t.Fatal(e)
	}
	_, e = m.Read(id, v.Token, "files", "/")
	check(t, e)
}
func TestDeskWire(t *testing.T)          { testDeskWire(t, false) }
func TestReview874LostWire(t *testing.T) { testDeskWire(t, true) }
func testDeskWire(t *testing.T, drop bool) {
	if os.Getenv("YAMI_M82_WSL") != "1" {
		t.Skip("opt-in local Ubuntu fixture")
	}
	ctx, stop := context.WithTimeout(context.Background(), 80*time.Second)
	defer stop()
	cmd := exec.CommandContext(ctx, "wsl.exe", "-d", "Ubuntu", "--exec", "/usr/bin/python3", "-I", "-S", "-B", "-u", "../../tests/m82_bridge.py")
	in, e := cmd.StdinPipe()
	check(t, e)
	out, e := cmd.StdoutPipe()
	check(t, e)
	cmd.Stderr = os.Stderr
	check(t, cmd.Start())
	defer func() { in.Close(); check(t, cmd.Wait()) }()
	rd := bufio.NewReader(out)
	var lost atomic.Int32
	var interrupt atomic.Bool
	runner := func(data []byte) ([]byte, error) {
		if interrupt.CompareAndSwap(true, false) {
			data = data[:bytes.IndexByte(data, '\n')+1+1031]
		}
		if _, err := fmt.Fprintln(in, base64.StdEncoding.EncodeToString(data)); err != nil {
			return nil, err
		}
		reply, e := rd.ReadBytes('\n')
		var q fileWire
		if e == nil && json.Unmarshal(bytes.SplitN(data, []byte{'\n'}, 2)[0], &q) == nil && q.Stream && q.Deliver {
			return base64.StdEncoding.DecodeString(string(bytes.TrimSpace(reply)))
		}
		if drop && e == nil && json.Unmarshal(bytes.SplitN(data, []byte{'\n'}, 2)[0], &q) == nil && q.Commit && recoveryOp(q.Op) {
			if _, e := decodeCommit(reply, q); e != nil {
				return nil, errors.New("invalid pre-drop reply")
			}
			lost.Add(1)
			return nil, nil
		}
		return reply, e
	}
	m, f, id := mockManaged(t, "desk", "viewer", "password", runner)
	check(t, m.Connect(id, false))
	v, e := m.Status()
	check(t, e)
	dir := t.TempDir()
	name := filepath.Join(dir, "说明.txt")
	check(t, os.WriteFile(name, []byte("first"), 0600))
	d := FileDesk{b: m.b, confirm: yesFile, run: runFileScript, pick: func(folder bool) (string, error) {
		if folder {
			return dir, nil
		}
		return name, nil
	}}
	token := v.Token
	plan := func(op, ver, body string) FileReview {
		t.Helper()
		target := testFolder
		switch op {
		case "mkdir", "upload", "resume":
		default:
			target += "/说明.txt"
		}
		r, e := d.Propose(id, token, FileDraft{Op: op, Path: target, Version: ver, Text: body})
		if e != nil {
			t.Fatal(op, e)
		}
		return r
	}
	apply := func(r FileReview) {
		t.Helper()
		if e := d.Apply(id, token, r.Ticket); e != nil {
			t.Fatal(r.Op, e)
		}
	}
	apply(plan("mkdir", "", ""))
	r := plan("upload", "", "")
	check(t, os.WriteFile(name, []byte("other"), 0600))
	if d.Apply(id, token, r.Ticket) == nil {
		t.Fatal("modified local file")
	}
	check(t, os.WriteFile(name, []byte("first"), 0600))
	d.run = func(ctx context.Context, c *ssh.Client, q fileWire, b []byte) (fileReply, error) {
		if q.Commit {
			b = b[:2]
		}
		return runFileScript(ctx, c, q, b)
	}
	r = plan("upload", "", "")
	if d.Apply(id, token, r.Ticket) == nil {
		t.Fatal("partial")
	}
	d.run = runFileScript
	m.Disconnect()
	m.b.Lock()
	check(t, m.b.Unlock())
	check(t, m.Connect(id, false))
	v, e = m.Status()
	check(t, e)
	if v.Token == token {
		t.Fatal("reused grant")
	}
	token = v.Token
	records, e := d.Recent(id, token)
	check(t, e)
	if len(records) != 2 || records[0].State != fileRefused {
		t.Fatal("interrupted upload", records)
	}
	r = plan("resume", "", "")
	if r.Offset != 2 {
		t.Fatal("prefix")
	}
	apply(r)
	records, e = d.Recent(id, token)
	check(t, e)
	if len(records) != 3 || records[0].State != fileVerified || records[1].State != fileRefused || records[0].ID == records[1].ID {
		t.Fatal("independent resume", records)
	}
	old := plan("preview", "", "")
	if old.Old != "first" {
		t.Fatal("content")
	}
	apply(plan("replace", old.Version, "第二版\n"))
	latest := plan("preview", "", "")
	kept := plan("copies", "", "")
	if latest.Locked != "" || latest.Old != "第二版\n" || kept.Version != latest.Version || len(kept.Copies) != 1 || kept.Copies[0].Size != 5 {
		t.Fatal("backup")
	}
	back, e := d.Propose(id, token, FileDraft{Op: "rollback", Path: testFolder + "/说明.txt", Version: latest.Version, Slot: kept.Copies[0].Slot})
	check(t, e)
	if back.Old != "第二版\n" || back.New != "first" || back.Binary {
		t.Fatal("restore preview")
	}
	apply(back)
	apply(plan("download", "", ""))
	body, e := os.ReadFile(name + ".download")
	check(t, e)
	if string(body) != "first" || f.pty.Load() != 0 || f.sends.Load() != 2 {
		t.Fatal("roundtrip")
	}
	d.front = m.front
	d.watch = mockRecoveryFocus
	count := f.hello.Load()
	moved := plan("quarantine", "", "")
	if moved.Quarantine == "" || moved.Size != 5 || moved.Hash != digest(body) {
		t.Fatal("missing summary")
	}
	move := func(r FileReview) {
		t.Helper()
		if !drop {
			apply(r)
			return
		}
		if d.Apply(id, token, r.Ticket) != uncertainFile {
			t.Fatal("missing uncertainty")
		}
		rejectOp(t, d.Apply(id, token, r.Ticket))
	}
	move(moved)
	if f.hello.Load() != count+1 {
		t.Fatal("missing separate verification")
	}
	rejectOp(t, d.Apply(id, token, moved.Ticket))
	m.Disconnect()
	m.b.Lock()
	check(t, m.b.Unlock())
	check(t, m.Connect(id, false))
	v, e = m.Status()
	check(t, e)
	token = v.Token
	bin := func() []TrashItem {
		listing, e := d.Propose(id, token, FileDraft{Op: "bin", Path: testFolder})
		check(t, e)
		if listing.Ticket != "" {
			t.Fatal("bin granted ticket")
		}
		return listing.Trash
	}
	entries := bin()
	if len(entries) != 1 || entries[0].Name != "说明.txt" {
		t.Fatal("discovery after reconnect")
	}
	restore, e := d.Propose(id, token, FileDraft{Op: "restore", Path: testFolder + "/说明.txt", Slot: entries[0].Slot})
	check(t, e)
	count = f.hello.Load()
	move(restore)
	if f.hello.Load() != count+1 || len(bin()) != 0 || plan("preview", "", "").Old != "first" {
		t.Fatal("restore")
	}
	want := fileVerified
	if drop {
		want = fileUnknown
		if lost.Load() != 2 {
			t.Fatal("lost replies")
		}
		m.Disconnect()
		m.b.Lock()
		check(t, m.b.Unlock())
		check(t, m.Connect(id, false))
		v, e = m.Status()
		check(t, e)
		token = v.Token
		if len(bin()) != 0 || plan("preview", "", "").Old != "first" {
			t.Fatal("reopen")
		}
	}
	events, e := d.Recent(id, token)
	check(t, e)
	ref := recoveryID(entries[0].Slot)
	if len(events) != 8 || ref == "" || ref != entries[0].RecoveryID || ref != moved.RecoveryID || ref != restore.RecoveryID {
		t.Fatal("reference mismatch")
	}
	attempts := map[string]bool{}
	for _, ev := range events {
		if ev.Op == fileLabel("restore") || ev.Op == fileLabel("quarantine") {
			if ev.State != want || ev.RecoveryID != ref || ev.ID == ref {
				t.Fatal("wrong recovery state or reference")
			}
			attempts[ev.ID] = true
		}
	}
	if len(attempts) != 2 {
		t.Fatal("lost correlation")
	}
	t.Logf("dropped=%d distinct_attempts=2 shared_ref=true state=%s", lost.Load(), want)
	serialized, e := json.Marshal(m.b.data.Events)
	check(t, e)
	if strings.Contains(string(serialized), "说明") || strings.Contains(string(serialized), entries[0].Slot) {
		t.Fatal("recovery path in events")
	}
	serialized, e = json.Marshal(m.b.data.FileRecords)
	check(t, e)
	if strings.Contains(string(serialized), "说明") || bytes.Contains(serialized, []byte("第二版")) {
		t.Fatal("content in receipts")
	}
	if !drop {
		t.Run("HostFiles", func(t *testing.T) { testHostWire(t, &d, id, token) })
		t.Run("M875LocalSSH", func(t *testing.T) {
			// The previous tests intentionally hold the fixture clock still.
			m.b.mu.Lock()
			m.b.now = time.Now
			m.b.mu.Unlock()
			pair := func(op, src, dst string) FileReview {
				r, e := d.Propose(id, token, FileDraft{Op: op, Path: testFolder + "/" + src, Destination: testFolder + "/" + dst})
				check(t, e)
				if r.Destination != testFolder+"/"+dst || r.Hash != digest(body) {
					t.Fatal("source/target binding")
				}
				return r
			}
			r := pair("copy", "说明.txt", "副本.txt")
			check(t, d.Apply(id, token, r.Ticket))
			rejectOp(t, d.Apply(id, token, r.Ticket))
			r = pair("rename", "副本.txt", "新名.txt")
			check(t, d.Apply(id, token, r.Ticket))
			r, e := d.Propose(id, token, FileDraft{Op: "mkdir", Path: testFolder + "/docs"})
			check(t, e)
			check(t, d.Apply(id, token, r.Ticket))
			r = pair("move", "新名.txt", "docs/新名.txt")
			check(t, d.Apply(id, token, r.Ticket))
			events, e := d.Recent(id, token)
			check(t, e)
			if len(events) < 3 || events[0].State != fileVerified || events[0].Op != "移动文件" {
				t.Fatal("event", events)
			}
			oldName := name
			defer func() { name = oldName }()
			name = filepath.Join(dir, "large.bin")
			data := bytes.Repeat([]byte("abcd1234"), (17<<20)/8)
			check(t, os.WriteFile(name, data, 0600))
			r, e = d.Propose(id, token, FileDraft{Op: "upload", Path: testFolder})
			check(t, e)
			if r.Size != len(data) || r.Hash != digest(data) {
				t.Fatal("upload digest")
			}
			interrupt.Store(true)
			if d.Apply(id, token, r.Ticket) == nil {
				t.Fatal("partial upload accepted")
			}
			r, e = d.Propose(id, token, FileDraft{Op: "resume", Path: testFolder})
			check(t, e)
			if r.Offset != 1031 {
				t.Fatal(r.Offset)
			}
			check(t, d.Apply(id, token, r.Ticket))
			r, e = d.Propose(id, token, FileDraft{Op: "download", Path: testFolder + "/large.bin"})
			check(t, e)
			check(t, d.Apply(id, token, r.Ticket))
			result, e := os.ReadFile(name + ".download")
			check(t, e)
			if !bytes.Equal(result, data) {
				t.Fatal("17 MiB mismatch")
			}
		})
	}
}
