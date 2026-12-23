package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"golang.org/x/crypto/ssh"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func deployFixture() DeployDraft {
	return DeployDraft{Name: "demo", Op: "deployOne", Services: []DeployService{{Name: "web", Image: "example/demo@sha256:" + strings.Repeat("b", 64), Host: 8080, Target: 8000}}}
}
func TestDeployDraftPolicy(t *testing.T) {
	r := deployFixture()
	if !r.valid(22) || r.valid(8080) || r.valid(8000) {
		t.Fatal("protected port")
	}
	r.Op = "deployStack"
	r.Services = append(r.Services, r.Services[0])
	if r.valid(22) {
		t.Fatal("duplicate")
	}
	for _, ref := range []string{"localhost/demo@sha256:" + digest(nil), "demo:latest", "https://host/demo", "-f", "demo", "bad.example/demo@sha256:" + digest(nil)} {
		if validImage(ref) {
			t.Fatal("reference")
		}
	}
	for _, op := range []string{"deployList", "deployOne", "deployVolume", "deployPull", "deployStack"} {
		old := remoteBuild
		remoteBuild = "1"
		_, e := new(FileDesk).Deploy("", "", DeployDraft{Op: op})
		_, x := runFileScript(context.Background(), nil, fileWire{Op: op, sudo: true}, nil)
		remoteBuild = old
		if e != remoteRestricted || x != remoteRestricted {
			t.Fatal(op)
		}
	}
}
func TestVolumeHelperBinding(t *testing.T) {
	if !strings.Contains(deployProgram, volumeHelper) || !validImage(volumeHelper) {
		t.Fatal("helper digest mismatch")
	}
	d := DeployDraft{Op: "deployVolume", Name: "data", Image: volumeHelper}
	if d.valid(22) {
		t.Fatal("renderer cannot choose a helper")
	}
}

func TestDeployReceipt(t *testing.T) {
	q := fileWire{Op: "deployOne", Attempt: randomID()}
	for _, code := range []string{"storage", "deployPort", "changed", "deployEngine"} {
		for _, partial := range []bool{false, true} {
			raw, _ := json.Marshal(map[string]any{"Attempt": q.Attempt, "NotCommitted": true, "Error": code, "Partial": partial})
			_, e := decodeCommit(raw, q)
			if (partial || code == "storage") != (e == uncertainFile) {
				t.Fatal(e)
			}
		}
	}
}

func TestDeployTicket(t *testing.T) {
	for _, mode := range []string{"ok", "cancel", "lost", "expired", "remote", "admin", "closed", "lock", "unknown", "replaced"} {
		t.Run(mode, func(t *testing.T) {
			m, _, id, tok := fixtureAdmin(t, "admin")
			old := remoteBuild
			defer func() { remoteBuild = old }()
			req := deployFixture()
			var calls, hello int
			var focus *recoveryFocus
			b := m.b
			d := FileDesk{b: b, front: func() bool { return true }, watch: func(c context.Context) *recoveryFocus { focus = mockRecoveryFocus(c); return focus },
				confirm: func(ctx context.Context, h ManagedProfile, v FileReview, local string) bool {
					return v.sudo && v.Op == req.Op && strings.Contains(v.New, req.Services[0].Image) && strings.Contains(v.New, "127.0.0.1:8080")
				}, run: func(ctx context.Context, _ *ssh.Client, q fileWire, raw []byte) (fileReply, error) {
					if !q.sudo || q.UID != "0" || q.User != "root" || q.Binding == "" || q.ServerPort == 0 || q.Deployment == nil {
						t.Fatal("wire")
					}
					data, _ := json.Marshal(q.Deployment)
					v := fileReply{Parent: digest(nil), Size: len(data), Hash: digest(data), Version: digest(nil)}
					if mode == "replaced" {
						v.Hash = digest(nil)
					}
					if q.Commit {
						calls++
						if !dispatchValid(ctx) {
							t.Fatal("guard")
						}
						if mode == "unknown" {
							return fileReply{}, uncertainFile
						}
						v.Version = digest([]byte("published"))
					}
					return v, nil
				}}
			if _, err := d.Deploy(id, tok, req); err == nil {
				t.Fatal("not sudo")
			}
			check(t, m.SetAdmin(id, tok, true))
			st, e := m.Status()
			check(t, e)
			tok = st.Token
			plan, e := d.Deploy(id, tok, req)
			if mode == "replaced" {
				rejectOp(t, e)
				return
			}
			check(t, e)
			b.verify = func(context.Context) bool {
				hello++
				switch mode {
				case "lost":
					focus.lost.Store(true)
				case "lock":
					b.Lock()
				case "closed":
					m.Disconnect()
				case "admin":
					check(t, m.SetAdmin(id, tok, false))
				}
				return mode != "cancel"
			}
			if mode == "expired" {
				b.mu.Lock()
				b.managed.filePlan.until = time.Now().Add(-time.Minute)
				b.mu.Unlock()
			}
			if mode == "remote" {
				remoteBuild = "1"
			}
			rejectOp(t, d.Apply("other", tok, plan.Ticket))
			rejectOp(t, d.Apply(id, tok+"x", plan.Ticket))
			e = d.Apply(id, tok, plan.Ticket)
			if mode == "ok" || mode == "unknown" {
				if calls != 1 || hello != 1 || mode == "ok" && e != nil || mode == "unknown" && e != deployUnknown {
					t.Fatal(e, calls, hello)
				}
				rows, e := d.Recent(id, tok)
				check(t, e)
				if len(rows) != 1 || rows[0].Op != fileLabel(req.Op) || mode == "unknown" && rows[0].State != fileUnknown {
					t.Fatal(rows)
				}
			} else if e == nil || calls != 0 {
				t.Fatal("unexpected dispatch", mode, e, calls)
			}
			rejectOp(t, d.Apply(id, tok, plan.Ticket))
		})
	}
}

func TestDeployLocalWire(t *testing.T) {
	if os.Getenv("YAMI_M88_WSL") != "1" {
		t.Skip("opt in non-root Linux fixture")
	}
	ctx, stop := context.WithTimeout(context.Background(), 60*time.Second)
	defer stop()
	cmd := exec.CommandContext(ctx, "wsl.exe", "-d", "Ubuntu", "--exec", "/usr/bin/python3", "-I", "-B", "-u", "../../tests/m88_deploy.py", "--bridge")
	stdin, e := cmd.StdinPipe()
	check(t, e)
	stdout, e := cmd.StdoutPipe()
	check(t, e)
	cmd.Stderr = os.Stderr
	check(t, cmd.Start())
	defer func() { stdin.Close(); check(t, cmd.Wait()) }()
	rd := bufio.NewReader(stdout)
	var writes atomic.Int32
	var drop atomic.Bool
	m, _, id := mockManaged(t, "admin", "viewer", "agent", func(raw []byte) ([]byte, error) {
		var q fileWire
		if json.Unmarshal(raw, &q) != nil || !deployOp(q.Op) {
			return nil, errors.New("bad request")
		}
		if _, err := stdin.Write(raw); err != nil {
			return nil, err
		}
		data, err := rd.ReadBytes('\n')
		if q.Commit {
			writes.Add(1)
			if drop.Swap(false) {
				return nil, nil
			}
		}
		return data, err
	})
	m.approveAdmin = func(context.Context, ManagedProfile) bool { return true }
	check(t, m.Connect(id, false))
	defer m.Disconnect()
	st, e := m.Status()
	check(t, e)
	check(t, m.SetAdmin(id, st.Token, true))
	st, e = m.Status()
	check(t, e)
	d := FileDesk{b: m.b, front: func() bool { return true }, watch: mockRecoveryFocus, run: runFileScript, confirm: yesFile}
	list, e := d.Deploy(id, st.Token, DeployDraft{Op: "deployList"})
	check(t, e)
	if len(list.Images) != 2 || len(list.Volumes) != 0 || list.Helper != volumeHelper {
		t.Fatal(list)
	}
	r := deployFixture()
	p, e := d.Deploy(id, st.Token, r)
	check(t, e)
	check(t, d.Apply(id, st.Token, p.Ticket))
	rejectOp(t, d.Apply(id, st.Token, p.Ticket))
	pull, e := d.Deploy(id, st.Token, DeployDraft{Op: "deployPull", Image: "demo@sha256:" + strings.Repeat("e", 64)})
	check(t, e)
	p, e = d.Deploy(id, st.Token, DeployDraft{Op: "deployVolume", Name: "data"})
	check(t, e)
	if !strings.Contains(p.Summary, volumeHelper) || !strings.Contains(p.Summary, "65532:65532") || !strings.Contains(p.Summary, "CHOWN") {
		t.Fatal("incomplete approval summary")
	}
	rejectOp(t, d.Apply(id, st.Token, pull.Ticket))
	if writes.Load() != 1 {
		t.Fatal("pull ticket reused for volume")
	}
	drop.Store(true)
	if e = d.Apply(id, st.Token, p.Ticket); e != deployUnknown || writes.Load() != 2 {
		t.Fatal(e, writes.Load())
	}
	list, e = d.Deploy(id, st.Token, DeployDraft{Op: "deployList"})
	check(t, e)
	if len(list.Volumes) != 1 || list.Volumes[0] != "yv-data" {
		t.Fatal(list)
	}
}
