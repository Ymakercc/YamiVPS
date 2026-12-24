package main

import (
	"context"
	"golang.org/x/crypto/ssh"
	"testing"
)

func TestDirectoryMetadataOnly(t *testing.T) {
	m, _, id := mockManaged(t, "hidden", "viewer", "agent")
	defer m.Disconnect()
	check(t, m.Connect(id, false))
	s, e := m.Status()
	check(t, e)
	for _, p := range []string{"/", "/.ssh", "/.ssh/keys", "/.cache", "/etc"} {
		v, e := m.Read(id, s.Token, "files", p)
		check(t, e)
		if v.Files.Path != p || v.Files.Text != "" {
			t.Fatal("metadata only")
		}
	}
	for _, p := range []string{"..", "//", "/a/..", "/a//b", "/.ssh/../x", "/a\u202eb", "/a\u2028b", "/x\\y", "/bad\x00"} {
		if directoryPath(p) {
			t.Fatal("bad path")
		}
	}
	desk := FileDesk{b: m.b, run: func(context.Context, *ssh.Client, fileWire, []byte) (fileReply, error) {
		t.Fatal("unexpected file call")
		return fileReply{}, nil
	}}
	// A remote read-only build keeps the narrow rules and never asks the server.
	remoteBuild = "1"
	defer func() { remoteBuild = "" }()
	for _, p := range []string{"/home/user/.ssh/authorized_keys", "/home/user/.ssh/config", "/home/user/.cache/x", "/home/user/.bashrc", "/home/user/key.pem", "/etc/shadow"} {
		for _, op := range []string{"preview", "download", "mkdir", "replace", "rollback", "upload", "resume"} {
			if _, e := desk.Propose(id, s.Token, FileDraft{Op: op, Path: p}); e == nil {
				t.Fatal("protected content")
			}
		}
	}
	l := Listing{Path: "/home/user/.ssh", Rows: []Entry{{Name: "authorized_keys", Mode: "-rw-------"}, {Name: "sub", Directory: true, Mode: "drwx------"}}}
	describeEntries(&l, false, true)
	if l.Rows[0].Restriction != "" || !l.Rows[0].Sensitive {
		t.Fatal("local content is shown after a click")
	}
	describeEntries(&l, true, false)
	if l.Rows[0].Restriction == "" || l.Rows[1].Restriction != "" {
		t.Fatal("wrong action availability")
	}
	l.Path = "/home/user"
	l.Rows[0].Name = "example.txt"
	describeEntries(&l, true, true)
	if l.Rows[0].Restriction == "" {
		t.Fatal("remote admin content")
	}
	describeEntries(&l, false, true)
	if l.Rows[0].Restriction != "" || l.Rows[0].Sensitive {
		t.Fatal("wrong content guard")
	}
	l.Rows = []Entry{{Name: "id_ed25519", Mode: "-rw-------"}, {Name: "link", Link: true, Mode: "lrwxrwxrwx"}, {Name: ".env", Mode: "-rw-------"}, {Name: "id_ed25519.pub", Mode: "-rw-------"}}
	describeEntries(&l, false, false)
	if l.Rows[0].Restriction == "" || l.Rows[1].Restriction == "" || l.Rows[2].Restriction != "" || !l.Rows[2].Sensitive || l.Rows[3].Restriction != "" {
		t.Fatal("local rows", l.Rows)
	}
}
