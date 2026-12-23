package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func mockRecoveryFocus(context.Context) *recoveryFocus { return &recoveryFocus{owner: 1} }
func TestQuarantineApproval(t *testing.T) {
	for _, tc := range []string{"ok", "refused", "cancel", "focus", "focus-after", "timeout", "bad-token", "disconnect", "revoke", "remote", "remote-after", "unknown", "altered"} {
		t.Run(tc, func(t *testing.T) {
			m, _, id, tok := fixtureAdmin(t, "admin")
			check(t, m.SetAdmin(id, tok, true))
			st, e := m.Status()
			check(t, e)
			token := st.Token
			front := true
			confirmed, verified, submitted := 0, 0, 0
			b := m.b
			orig := remoteBuild
			defer func() { remoteBuild = orig }()
			b.verify = func(ctx context.Context) bool {
				verified++
				switch tc {
				case "cancel":
					return false
				case "focus-after":
					front = false
				case "disconnect":
					m.Disconnect()
				case "revoke":
					check(t, m.SetAdmin(id, token, false))
				}
				return true
			}
			req := FileDraft{Op: "quarantine", Path: "/root/YamiVPS/plan.txt"}
			d := FileDesk{b: b, watch: mockRecoveryFocus, front: func() bool { return front }, confirm: func(_ context.Context, h ManagedProfile, v FileReview, _ string) bool {
				confirmed++
				if !v.sudo || v.Quarantine == "" || v.Path != req.Path || h.User != "viewer" {
					t.Fatal("wrong confirmation")
				}
				if tc == "focus" {
					front = false
				}
				return tc != "refused"
			}, run: func(ctx context.Context, c *ssh.Client, q fileWire, raw []byte) (fileReply, error) {
				if !q.sudo || q.User != "root" || q.UID != "0" || len(raw) != 0 || !hexFile.MatchString(q.Binding) {
					t.Fatal("wrong principal")
				}
				v := fileReply{Slot: q.ID + "-" + digest(nil), Hash: digest(nil), Size: 0, Version: digest([]byte("item")), Parent: digest([]byte("dir"))}
				if q.Commit {
					submitted++
					if !dispatchValid(ctx) || q.Ref != v.Slot || q.Version != v.Version || !idPattern.MatchString(q.Attempt) {
						t.Fatal("dispatch")
					}
					if tc == "unknown" {
						return fileReply{}, errors.New("transport lost")
					}
					if tc == "altered" {
						v.Hash = digest([]byte("altered"))
					}
				}
				return v, nil
			}}
			if tc == "remote" {
				remoteBuild = "1"
				_, e = d.Propose(id, token, req)
				if e != remoteRestricted {
					t.Fatal("remote allowed")
				}
				return
			}
			p, e := d.Propose(id, token, req)
			check(t, e)
			switch tc {
			case "timeout":
				b.mu.Lock()
				b.managed.filePlan.until = b.now().Add(-time.Second)
				b.mu.Unlock()
			case "remote-after":
				remoteBuild = "1"
			case "bad-token":
				rejectOp(t, d.Apply(id, "bad", p.Ticket))
				d.Cancel(id, token)
			}
			e = d.Apply(id, token, p.Ticket)
			switch tc {
			case "ok", "unknown", "altered":
				if tc == "ok" {
					check(t, e)
				} else if e != uncertainFile {
					t.Fatal("false certainty", e)
				}
				if confirmed != 1 || verified != 1 || submitted != 1 {
					t.Fatal("prompt count")
				}
				events, err := d.Recent(id, token)
				check(t, err)
				if len(events) != 1 || tc == "ok" && events[0].State != fileVerified || tc != "ok" && events[0].State != fileUnknown {
					t.Fatal("wrong history")
				}
			default:
				if e == nil || submitted != 0 {
					t.Fatal("revocation")
				}
			}
			rejectOp(t, d.Apply(id, token, p.Ticket))
		})
	}
}
func TestQuarantineInputs(t *testing.T) {
	slot := strings.Repeat("0", 32) + "-" + strings.Repeat("1", 64)
	valid := FileDraft{Op: "restore", Path: testFolder + "/x", Slot: slot}
	if !validRecoveryDraft(valid) {
		t.Fatal("bad baseline")
	}
	for _, p := range []string{"/etc/a", testFolder + "/.ssh/x", testFolder + "/../x", testFolder + "/.yv-quarantine/x", testFolder + "/private.pem"} {
		r := valid
		r.Path = p
		if validRecoveryDraft(r) {
			t.Fatal("invalid path")
		}
	}
	for _, s := range []string{"", slot + "/x", slot + "\n", "../" + slot} {
		r := valid
		r.Slot = s
		if validRecoveryDraft(r) {
			t.Fatal("slot validation")
		}
	}
	if directoryPath(testFolder+"/.yv-quarantine") || directoryPath(testFolder+"/.yv-quarantine/"+slot) {
		t.Fatal("isolation")
	}
	item := TrashItem{Slot: slot, At: 10, Name: "a.txt"}
	if !validTrash(testFolder, []TrashItem{item}) || validTrash(testFolder, []TrashItem{item, item}) {
		t.Fatal("listing")
	}
	for _, n := range []string{"../x", "/etc/a", "secret.txt", ".ssh", "a\u202etxt"} {
		item.Name = n
		if validTrash(testFolder, []TrashItem{item}) {
			t.Fatal("bad row")
		}
	}
}
