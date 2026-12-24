package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestHostNames(t *testing.T) {
	for in, want := range map[string]string{"a.conf": "a.conf", ".env": ".env", "a:b?.txt": "a_b_.txt", "NUL": "_NUL", "x. ": "x", "说明.txt": "说明.txt"} {
		if got := localName(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
	for text, ok := range map[string]bool{"\ufeffa\r\n\tb\f": true, "👩‍💻": true, "a\x00": false, "\x1b[0m": false, "a\u202eb": false, "\xff": false, "-----BEGIN PRIVATE KEY-----": false} {
		if hostText([]byte(text)) != ok {
			t.Errorf("text %q", text)
		}
	}
	// Records must stay readable by the previous version of the workspace.
	if recordOp("batch") != "upload" || fileKinds["batch"] != "" {
		t.Fatal("record kind")
	}
}

func TestHostRequests(t *testing.T) {
	m, _, id := mockManaged(t, "ok", "viewer", "password")
	check(t, m.Connect(id, false))
	st, e := m.Status()
	check(t, e)
	var reply fileReply
	calls := 0
	d := FileDesk{b: m.b, confirm: yesFile, run: func(_ context.Context, _ *ssh.Client, q fileWire, _ []byte) (fileReply, error) {
		if !q.Wide || q.Commit {
			t.Fatal("wrong helper")
		}
		calls++
		return reply, nil
	}}
	version := digest([]byte("v"))
	for _, r := range []FileDraft{
		{Op: "preview", Path: "/etc/x", Text: "x"}, {Op: "preview", Path: "/etc/x", Version: version}, {Op: "mkdir", Path: "/etc/x", Destination: "/etc/y"},
		{Op: "replace", Path: "/etc/x"}, {Op: "replace", Path: "/etc/x", Version: version, Text: "a\x00"}, {Op: "replace", Path: "/etc/x", Version: version, Text: strings.Repeat("x", hostTextLimit+1)},
		{Op: "rollback", Path: "/etc/x", Version: version}, {Op: "rollback", Path: "/etc/x", Version: version, Slot: "../x"}, {Op: "upload", Path: "/etc", Slot: "x"}, {Op: "batch", Path: "/etc"},
	} {
		if _, e := d.Propose(id, st.Token, r); e == nil {
			t.Fatalf("accepted %+v", r)
		}
	}
	if calls != 0 {
		t.Fatal("sent an invalid request")
	}
	// Replies that contradict themselves are not shown.
	good := fileReply{Parent: version, Version: version, Hash: digest([]byte("body")), Size: 4, Body: []byte("body"), hostReply: hostReply{Locked: "system"}}
	reply = good
	v, e := d.Propose(id, st.Token, FileDraft{Op: "preview", Path: "/etc/ssh/sshd_config"})
	if e != nil || v.Old != "body" || v.Locked != numbers["system"] || v.Ticket != "" {
		t.Fatal(v, e)
	}
	for _, break_ := range []func(*fileReply){
		func(r *fileReply) { r.Body = []byte("bodY") }, func(r *fileReply) { r.Version = "" }, func(r *fileReply) { r.Parent = "x" },
		func(r *fileReply) { r.Body = []byte("a\x00cd"); r.Hash = digest(r.Body) },
	} {
		reply = good
		break_(&reply)
		if _, e := d.Propose(id, st.Token, FileDraft{Op: "preview", Path: "/etc/hosts"}); e == nil {
			t.Fatal("accepted reply")
		}
	}
	for _, real := range []string{"", "etc", "/a/../b", "/a\u202e"} {
		reply = fileReply{Parent: version, hostReply: hostReply{Real: real}}
		if _, e := d.Propose(id, st.Token, FileDraft{Op: "resolve", Path: "/etc/x"}); e == nil {
			t.Fatal("accepted link target", real)
		}
	}
	// A remote read-only build never uses the wide helper.
	remoteBuild = "1"
	defer func() { remoteBuild = "" }()
	if _, e := runFileScript(context.Background(), nil, fileWire{Wide: true, Op: "preview"}, nil); e != remoteRestricted {
		t.Fatal("wide helper in a remote build")
	}
	for _, op := range []string{"mkdir", "upload", "folder", "replace", "rollback", "download", "copies", "resolve"} {
		if _, e := d.Propose(id, st.Token, FileDraft{Op: op, Path: testFolder + "/x"}); e != remoteRestricted {
			t.Fatal("remote", op, e)
		}
	}
}

func TestHostCollect(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "site")
	check(t, os.MkdirAll(filepath.Join(dir, "css"), 0700))
	for name, body := range map[string]string{"index.html": "a", "css/a.css": "bc", ".htaccess": ""} {
		check(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0600))
	}
	files, e := collect(context.Background(), []string{dir}, true)
	check(t, e)
	names := map[string]int{}
	for _, f := range files {
		names[f.name] = f.size
	}
	if len(files) != 3 || names["site/css/a.css"] != 2 || names["site/index.html"] != 1 {
		t.Fatal(names)
	}
	if bytes.Contains(batchManifest(files, false), []byte(files[0].hash)) || !bytes.Contains(batchManifest(files, true), []byte(files[0].hash)) {
		t.Fatal("digest disclosed before approval")
	}
	open, e := openBatch(context.Background(), files)
	check(t, e)
	closeAll(open)
	check(t, os.WriteFile(filepath.Join(dir, "index.html"), []byte("z"), 0600))
	open, e = openBatch(context.Background(), files)
	closeAll(open)
	if e == nil {
		t.Fatal("changed source accepted")
	}
	check(t, os.WriteFile(filepath.Join(dir, "id_rsa"), []byte("x"), 0600))
	if _, e = collect(context.Background(), []string{dir}, true); e == nil || !strings.Contains(e.Error(), "id_rsa") {
		t.Fatal("key file", e)
	}
}

func TestHostStopped(t *testing.T) {
	q := fileWire{Op: "batch", Attempt: randomID()}
	raw := func(m map[string]any) []byte { v, _ := json.Marshal(m); return v }
	e := decodeStopped(raw(map[string]any{"Error": "space", "Done": 2, "Failed": "site/a", "Attempt": q.Attempt}), q, 5)
	if e == nil || !strings.Contains(e.Error(), "2 / 5") || !strings.Contains(e.Error(), "site/a") {
		t.Fatal(e)
	}
	for _, m := range []map[string]any{
		{"Error": "space", "Done": 5, "Failed": "a", "Attempt": q.Attempt}, {"Error": "space", "Done": 1, "Failed": "a", "Attempt": "x"},
		{"Error": "space", "Failed": "a", "Attempt": q.Attempt}, {"Error": "space", "Done": 1, "Failed": "a", "Attempt": q.Attempt, "More": 1},
	} {
		if decodeStopped(raw(m), q, 5) != nil {
			t.Fatal("accepted", m)
		}
	}
}

// The real desk and the real helper over the local SSH fixture.
func testHostWire(t *testing.T, d *FileDesk, id, token string) {
	dir := filepath.Join(t.TempDir(), "site")
	check(t, os.MkdirAll(filepath.Join(dir, "css"), 0700))
	put := func(name, body string) { check(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0600)) }
	put("index.html", "<p>1")
	put("compose.yml", "a: 1\n")
	put("css/a.css", "")
	oldMany := d.many
	defer func() { d.many = oldMany }()
	d.many = func(folder bool) ([]string, error) {
		if folder {
			return []string{dir}, nil
		}
		return []string{filepath.Join(dir, "index.html"), filepath.Join(dir, "compose.yml")}, nil
	}
	send := func(op, target string) FileReview {
		t.Helper()
		r, e := d.Propose(id, token, FileDraft{Op: op, Path: target})
		check(t, e)
		check(t, d.Apply(id, token, r.Ticket))
		return r
	}
	if r := send("folder", testFolder); r.Op != "batch" || r.Files != 3 || r.Overwrites != 0 {
		t.Fatal(r)
	}
	put("compose.yml", "a: 2\n")
	if r := send("upload", testFolder+"/site"); r.Files != 2 || r.Overwrites != 2 || len(r.Names) != 2 {
		t.Fatal(r)
	}
	file := testFolder + "/site/compose.yml"
	view, e := d.Propose(id, token, FileDraft{Op: "preview", Path: file})
	check(t, e)
	if view.Old != "a: 2\n" || view.Locked != "" {
		t.Fatal(view)
	}
	kept, e := d.Propose(id, token, FileDraft{Op: "copies", Path: file})
	check(t, e)
	if len(kept.Copies) != 1 {
		t.Fatal("one backup for the file that changed", kept.Copies)
	}
	r, e := d.Propose(id, token, FileDraft{Op: "replace", Path: file, Version: view.Version, Text: "a: 3\n"})
	check(t, e)
	check(t, d.Apply(id, token, r.Ticket))
	if _, e = d.Propose(id, token, FileDraft{Op: "replace", Path: file, Version: view.Version, Text: "a: 4\n"}); e == nil {
		t.Fatal("stale version accepted")
	}
	d.b.mu.Lock()
	defer d.b.mu.Unlock()
	if !validReceipts(d.b.data.FileRecords) {
		t.Fatal("records are not readable by M9.0")
	}
}

// A full disk ends the helper before it has read everything. The reason must
// arrive, and the connection must survive.
func TestHostEarlyEnd(t *testing.T) {
	runner := func(data []byte) ([]byte, error) {
		var q fileWire
		check(t, json.Unmarshal(bytes.SplitN(data, []byte{'\n'}, 2)[0], &q))
		if !q.Commit {
			return json.Marshal(map[string]any{"Parent": digest(nil), "Version": digest(nil), "Count": 0, "Names": []string{}})
		}
		return json.Marshal(map[string]any{"Error": "space", "Done": 1, "Failed": "b.bin", "Attempt": q.Attempt})
	}
	m, _, id := mockManaged(t, "desk", "viewer", "password", runner)
	check(t, m.Connect(id, false))
	st, e := m.Status()
	check(t, e)
	var names []string
	for _, name := range []string{"a.bin", "b.bin"} {
		names = append(names, filepath.Join(t.TempDir(), name))
		check(t, os.WriteFile(names[len(names)-1], make([]byte, 16<<20), 0600))
	}
	d := FileDesk{b: m.b, confirm: yesFile, run: runFileScript, many: func(bool) ([]string, error) { return names, nil }}
	r, e := d.Propose(id, st.Token, FileDraft{Op: "upload", Path: "/home/viewer/x"})
	check(t, e)
	e = d.Apply(id, st.Token, r.Ticket)
	if e == nil || !strings.Contains(e.Error(), "1 / 2") || !strings.Contains(e.Error(), "空间") {
		t.Fatal(e)
	}
	if _, e = d.Propose(id, st.Token, FileDraft{Op: "folder", Path: "/home/viewer/x"}); e == stale {
		t.Fatal("connection lost")
	}
	log, e := d.Recent(id, st.Token)
	check(t, e)
	if len(log) != 1 || log[0].State != fileUnknown {
		t.Fatal(log)
	}
}
