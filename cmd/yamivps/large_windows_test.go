package main

import (
	"context"
	"errors"
	"golang.org/x/crypto/ssh"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestM875Paths(t *testing.T) {
	a := testFolder + "/source.txt"
	for _, v := range []FileDraft{
		{Op: "rename", Path: a, Destination: a},
		{Op: "move", Path: a, Destination: testFolder + "/other"},
		{Op: "move", Path: a, Destination: testFolder + "/child/other"},
		{Op: "copy", Path: a, Destination: "/root/YamiVPS/other"},
		{Op: "copy", Path: a, Destination: testFolder + "/.ssh/other"},
		{Op: "copy", Path: a, Destination: testFolder + "/id_ed25519"},
		{Op: "copy", Path: a, Destination: testFolder + "/../escape"},
		{Op: "rename", Path: a, Destination: testFolder + "/child/file.txt"},
		{Op: "copy", Path: a, Destination: testFolder + "/other", Text: "injected"},
	} {
		if validPair(v) {
			t.Fatalf("accepted %+v", v)
		}
	}
}
func TestM875Intent(t *testing.T) {
	for _, mode := range []string{"cancel", "focus", "switch", "remote", "ok", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			m, _, id, tok := fixtureAdmin(t, "admin")
			check(t, m.SetAdmin(id, tok, true))
			st, e := m.Status()
			check(t, e)
			tok = st.Token
			orig := remoteBuild
			defer func() { remoteBuild = orig }()
			req := FileDraft{Op: "rename", Path: "/root/YamiVPS/old", Destination: "/root/YamiVPS/new"}
			calls, hello := 0, 0
			var watcher *recoveryFocus
			d := FileDesk{b: m.b, watch: func(c context.Context) *recoveryFocus { watcher = mockRecoveryFocus(c); return watcher }, front: func() bool { return true }, confirm: func(_ context.Context, _ ManagedProfile, r FileReview, _ string) bool {
				return r.sudo && r.Destination == req.Destination && r.Path == req.Path
			}, run: func(_ context.Context, _ *ssh.Client, q fileWire, raw []byte) (fileReply, error) {
				if q.Commit {
					calls++
					if mode == "unknown" {
						return fileReply{}, uncertainFile
					}
					if q.Destination != req.Destination || q.Path != req.Path || q.Size != 3 || !q.sudo || q.UID != "0" || len(raw) != 0 {
						t.Fatal("mutated request")
					}
				}
				return fileReply{Parent: digest(nil), Version: digest([]byte("v")), Hash: digest([]byte("xyz")), Size: 3}, nil
			}}
			m.b.verify = func(ctx context.Context) bool {
				hello++
				if mode == "focus" {
					watcher.lost.Store(true)
				}
				if mode == "switch" {
					check(t, m.SetAdmin(id, tok, false))
				}
				return mode != "cancel"
			}
			plan, e := d.Propose(id, tok, req)
			check(t, e)
			if mode == "remote" {
				remoteBuild = "1"
			}
			e = d.Apply(id, tok, plan.Ticket)
			if mode == "ok" || mode == "unknown" {
				if calls != 1 || hello != 1 || (mode == "ok") != (e == nil) {
					t.Fatal("commit", e, calls, hello)
				}
				events, err := d.Recent(id, tok)
				check(t, err)
				if len(events) != 1 || events[0].Op != "重命名文件" || (mode == "unknown") != (events[0].State == fileUnknown) {
					t.Fatal(events)
				}
			} else if e == nil || calls != 0 {
				t.Fatal("unapproved commit", calls, e)
			}
			rejectOp(t, d.Apply(id, tok, plan.Ticket))
		})
	}
}

func TestM875Marker(t *testing.T) {
	marker := "PRIVATE KEY-----"
	for i := 1; i < len(marker); i++ {
		var scan contentCheck
		if _, e := scan.Write([]byte("x" + marker[:i])); e != nil {
			t.Fatal(e)
		}
		if _, e := scan.Write([]byte(marker[i:])); e == nil {
			t.Fatal("missed split marker", i)
		}
	}
}
func TestM875Download(t *testing.T) {
	for _, mode := range []string{"valid", "hash", "short", "extra", "remote-exit", "marker", "cancel", "exists"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			dir := t.TempDir()
			dst := filepath.Join(dir, "data.download")
			if mode == "exists" {
				check(t, os.WriteFile(dst, []byte("old"), 0600))
			}
			data := "normal"
			if mode == "marker" {
				data = "PRIVATE KEY-----"
			}
			q := fileWire{Size: len(data), Hash: digest([]byte(data))}
			if mode == "hash" {
				q.Hash = digest(nil)
			}
			e := receiveLarge(ctx, dst, q, func(c context.Context, w io.Writer) error {
				if mode == "cancel" {
					cancel()
					return context.Canceled
				}
				payload := data
				if mode == "short" {
					payload = data[:2]
				}
				if mode == "extra" {
					payload += "!"
				}
				_, e := io.Copy(w, strings.NewReader(payload))
				if mode == "remote-exit" {
					return errors.New("exit 1")
				}
				return e
			}, func(int) {})
			b, err := os.ReadFile(dst)
			if mode == "valid" {
				if e != nil || err != nil || string(b) != data {
					t.Fatal(e, err)
				}
				return
			}
			if e == nil {
				t.Fatal("unexpected publish")
			}
			if mode == "exists" {
				if string(b) != "old" {
					t.Fatal("overwritten")
				}
				return
			}
			files, err := os.ReadDir(dir)
			check(t, err)
			if len(files) != 0 {
				t.Fatal("unexpected residue", files)
			}
		})
	}
}
