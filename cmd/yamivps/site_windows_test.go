package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

const sitePath = "/etc/nginx/sites-available/demo"

func TestToolDrafts(t *testing.T) {
	v, slot := digest(nil), "1700000000000-"+randomID()
	for _, r := range []SiteDraft{{Op: "siteList"}, {Op: "siteReload"}, {Op: "siteRead", Path: sitePath}, {Op: "siteDisable", Path: sitePath},
		{Op: "siteEdit", Path: sitePath, Version: v, Text: "x"}, {Op: "siteNew", Path: sitePath, Text: "x"}, {Op: "siteUndo", Path: sitePath, Version: v, Ref: slot}} {
		if !r.valid() {
			t.Error("rejected", r)
		}
	}
	for _, r := range []SiteDraft{{}, {Op: "siteList", Path: sitePath}, {Op: "siteRead"}, {Op: "siteRead", Path: "demo"}, {Op: "siteRead", Path: "/etc/../x"}, {Op: "siteEdit", Path: sitePath, Text: "x"},
		{Op: "siteEdit", Path: sitePath, Version: v}, {Op: "siteNew", Path: sitePath, Version: v, Text: "x"}, {Op: "siteUndo", Path: sitePath, Version: v}, {Op: "siteUndo", Path: sitePath, Version: v, Ref: "../x"},
		{Op: "siteEnable", Path: sitePath, Text: "x"}, {Op: "siteEdit", Path: sitePath, Version: v, Text: "a\x00"}, {Op: "replace", Path: sitePath}} {
		if r.valid() {
			t.Error("accepted", r)
		}
	}
	for _, r := range []ComposeDraft{{Op: "composeList"}, {Op: "composeStop", Project: "app"}, {Op: "composeUpdate", Project: "app", Pull: true}, {Op: "composeCheck", Project: "app", Path: "/srv/.env", Text: "A=1"}} {
		if !r.valid() {
			t.Error("rejected", r)
		}
	}
	for _, r := range []ComposeDraft{{}, {Op: "composeList", Project: "app"}, {Op: "composeStop"}, {Op: "composeStop", Project: "-app"}, {Op: "composeStop", Project: "app", Pull: true}, {Op: "composeStop", Project: "app", Text: "x"},
		{Op: "composeCheck", Project: "app", Path: "/srv/.env"}, {Op: "composeCheck", Project: "app", Text: "x"}, {Op: "composeDown", Project: "app"}} {
		if r.valid() {
			t.Error("accepted", r)
		}
	}
	for _, q := range []fileWire{{Op: "siteEdit", Commit: true}, {Op: "siteList"}, {Op: "siteList", sudo: true, Stream: true}, {Op: "composeUpdate", Deliver: true}} {
		if _, e := runFileScript(context.Background(), nil, q, nil); e != remoteRestricted {
			t.Error("dispatched", q.Op, e)
		}
	}
	saved := remoteBuild
	remoteBuild = "1"
	defer func() { remoteBuild = saved }()
	var desk FileDesk
	if _, e := desk.Site("", "", SiteDraft{Op: "siteList"}); e != remoteRestricted {
		t.Fatal(e)
	}
	if _, e := desk.Compose("", "", ComposeDraft{Op: "composeList"}); e != remoteRestricted {
		t.Fatal(e)
	}
	if _, e := runFileScript(context.Background(), nil, fileWire{Op: "composeList"}, nil); e != remoteRestricted {
		t.Fatal(e)
	}
}

// A combined helper must contain exactly one start, at its end.
func TestToolPrograms(t *testing.T) {
	for name, text := range map[string]string{"site": programPart(hostProgram) + siteProgram, "compose": programPart(opProgram) + composeProgram} {
		if strings.Count(text, "if __name__ ==") != 1 || strings.Contains(programPart(hostProgram), "main(run)") {
			t.Error(name)
		}
	}
	// One shell argument on Linux holds 128 KiB.
	for _, c := range []string{siteCommand, composeCommand, hostCommand} {
		if len(c) > 120<<10 {
			t.Error("too long", len(c))
		}
	}
}

func toolFixture(t *testing.T, relaxed bool) (*Management, string, string) {
	m, _, id, tok := fixtureAdmin(t, "admin")
	desk := FileDesk{b: m.b}
	if _, e := desk.Site(id, tok, SiteDraft{Op: "siteList"}); e != siteRejected {
		t.Fatal("sites without administrator mode", e)
	}
	check(t, m.SetAdmin(id, tok, true))
	st, e := m.Status()
	check(t, e)
	if relaxed {
		m.b.mu.Lock()
		m.b.data.Settings.Mode, m.b.data.Settings.Idle = modeBalanced, 60
		m.b.managed.relaxed = true
		m.b.mu.Unlock()
	}
	return m, id, st.Token
}

var auditID = regexp.MustCompile(`\b([0-9a-f]{32}|[0-9a-f]{16})\b`)

// auditText returns the saved audit without its times and random IDs, which can
// hold any digits by chance.
func auditText(events []Event) string {
	events = append([]Event(nil), events...)
	for i := range events {
		events[i].At = 0
	}
	raw, _ := json.Marshal(events)
	return auditID.ReplaceAllString(string(raw), "ID")
}

func TestAuditText(t *testing.T) {
	random := strings.Repeat("8080", 8)
	v := Event{1798180801234, random, "部署 · " + random[:16] + " · 更新 · " + random, "已核实"}
	if s := auditText([]Event{v}); strings.Contains(s, "8080") || !strings.Contains(s, "更新") {
		t.Fatal("random digits", s)
	}
	for _, leak := range []string{"listen 8080;", "8080", "port8080", sitePath} {
		for _, e := range []Event{{Target: leak}, {Action: leak}, {Result: leak}} {
			if s := auditText([]Event{v, e}); !strings.Contains(s, leak) {
				t.Fatal("hidden leak", leak, s)
			}
		}
	}
}

func TestToolTicket(t *testing.T) {
	old, text := "listen 80;\n", "listen 8080;\n"
	for _, relaxed := range []bool{false, true} {
		for _, mode := range []string{"ok", "cancel", "refuse", "lost", "expired", "remote", "admin", "closed", "unknown", "reverted", "replaced"} {
			for _, op := range []string{"siteEdit", "composeUpdate"} {
				t.Run(fmt.Sprint(op, "/", mode, "/", relaxed), func(t *testing.T) {
					m, id, tok := toolFixture(t, relaxed)
					saved := remoteBuild
					defer func() { remoteBuild = saved }()
					var calls, hello int
					var focus *recoveryFocus
					b := m.b
					d := FileDesk{b: b, front: func() bool { return true }, watch: func(c context.Context) *recoveryFocus { focus = mockRecoveryFocus(c); return focus },
						confirm: func(_ context.Context, _ ManagedProfile, v FileReview, _ string) bool {
							if !v.sudo || v.Op != op || op == "siteEdit" && !strings.Contains(v.Note, sitePath) || op == "composeUpdate" && !strings.Contains(v.Note, "/data：volume a → volume b") {
								t.Error("prompt", v)
							}
							return mode != "refuse"
						}, run: func(ctx context.Context, _ *ssh.Client, q fileWire, raw []byte) (fileReply, error) {
							if q.User != "root" || q.UID != "0" || !q.sudo || q.Binding == "" {
								t.Error("identity")
							}
							if q.Commit {
								calls++
								if !dispatchValid(ctx) || op == "siteEdit" && string(raw) != text {
									t.Error("commit")
								}
								switch mode {
								case "unknown":
									return fileReply{}, uncertainFile
								case "reverted":
									return fileReply{}, &toolError{"line 3", toolState("siteTest")}
								}
								return fileReply{Parent: q.Parent, Hash: q.Hash, Size: q.Size, Version: digest([]byte("new"))}, nil
							}
							if len(raw) != 0 {
								t.Error("content sent before approval")
							}
							v := fileReply{Parent: digest(nil), Version: digest([]byte("v")), Hash: digest([]byte(old)), Size: len(old), Body: []byte(old)}
							if op == "composeUpdate" {
								v.Steps = []ComposeStep{{Service: "db", Image: "db:2", Before: "db:1", Change: "config"}}
								v.Mounts = [][]string{{"db", "/data", "volume a", "volume b"}}
							}
							if mode == "replaced" {
								v.Version = "x"
							}
							return v, nil
						}}
					propose := func() (string, error) {
						if op == "siteEdit" {
							v, e := d.Site(id, tok, SiteDraft{Op: op, Path: sitePath, Version: digest([]byte("v")), Text: text})
							if e == nil && (v.Old != old || v.New != text) {
								t.Error("difference")
							}
							return v.Ticket, e
						}
						v, e := d.Compose(id, tok, ComposeDraft{Op: op, Project: "app", Pull: true})
						return v.Ticket, e
					}
					ticket, e := propose()
					if mode == "replaced" {
						rejectOp(t, e)
						return
					}
					check(t, e)
					if (focus == nil) != relaxed {
						t.Fatal("foreground guard")
					}
					b.verify = func(context.Context) bool {
						hello++
						switch mode {
						case "lost":
							if focus != nil {
								focus.lost.Store(true)
							}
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
					b.mu.Lock()
					b.helloAt = time.Time{}
					b.mu.Unlock()
					if mode == "remote" {
						remoteBuild = "1"
					}
					rejectOp(t, d.Apply("other", tok, ticket))
					e = d.Apply(id, tok, ticket)
					finished := mode == "ok" || mode == "unknown" || mode == "reverted" || mode == "lost" && relaxed
					if !finished {
						if e == nil || calls != 0 {
							t.Fatal("dispatched", e, calls)
						}
						return
					}
					state := map[string]string{"unknown": fileUnknown, "reverted": "已自动回滚"}[mode]
					if state == "" {
						state = fileVerified
						check(t, e)
					}
					if calls != 1 || hello != 1 || mode == "unknown" && e != siteUnknown && e != composeUnknown || mode == "reverted" && e.Error() != "line 3" {
						t.Fatal(e, calls, hello)
					}
					rows, e := d.Recent(id, tok)
					check(t, e)
					if len(rows) != 1 || rows[0].State != state || rows[0].Op != fileLabel(op) {
						t.Fatal(rows)
					}
					if history := auditText(b.data.Events); strings.Contains(history, "demo") || strings.Contains(history, "8080") {
						t.Fatal("sensitive audit", history)
					}
					// A second change soon after is confirmed, and only an update is verified again.
					ticket, e = propose()
					check(t, e)
					_ = d.Apply(id, tok, ticket)
					if want := map[bool]int{true: 2, false: 1}[!relaxed || op == "composeUpdate"]; hello != want {
						t.Fatal("verification", hello, want)
					}
				})
			}
		}
	}
}

// A direct root login uses the same pages without sudo, and is verified every
// time also in balanced mode.
func TestToolRootLogin(t *testing.T) {
	m, _, id := mockManaged(t, "desk", "root", "agent")
	b := m.b
	b.mu.Lock()
	b.data.Settings.Mode, b.data.Settings.Idle = modeBalanced, 60
	b.mu.Unlock()
	check(t, m.Connect(id, true))
	t.Cleanup(m.Disconnect)
	st, e := m.Status()
	check(t, e)
	tok, old, text, hello, calls := st.Token, "listen 80;\n", "listen 8080;\n", 0, 0
	b.verify = func(context.Context) bool { hello++; return true }
	d := FileDesk{b: b, front: func() bool { return true }, watch: mockRecoveryFocus,
		confirm: func(_ context.Context, h ManagedProfile, v FileReview, _ string) bool {
			return h.User == "root" && !v.sudo
		},
		run: func(_ context.Context, _ *ssh.Client, q fileWire, raw []byte) (fileReply, error) {
			if q.sudo || q.User != "root" || q.UID != "0" || !q.asRoot() {
				t.Error("identity", q.Op, q.User, q.UID, q.sudo)
			}
			if q.Commit {
				calls++
				return fileReply{Parent: q.Parent, Hash: q.Hash, Size: q.Size, Version: digest([]byte("new"))}, nil
			}
			return fileReply{Parent: digest(nil), Version: digest([]byte("v")), Hash: digest([]byte(old)), Size: len(old), Body: []byte(old)}, nil
		}}
	for n := 1; n <= 2; n++ {
		v, e := d.Site(id, tok, SiteDraft{Op: "siteEdit", Path: sitePath, Version: digest([]byte("v")), Text: text})
		check(t, e)
		if b.managed.filePlan.until.After(b.managed.until) {
			t.Fatal("outlives the session")
		}
		check(t, d.Apply(id, tok, v.Ticket))
		if calls != n || hello != n {
			t.Fatal("verification", calls, hello)
		}
	}
}

func TestToolReply(t *testing.T) {
	q := fileWire{Op: "siteEdit", Attempt: randomID()}
	raw := fmt.Sprintf(`{"Attempt":"%s","Error":"siteTest","Message":"unknown directive in /etc/x:3\u202e","Partial":false,"NotCommitted":false}`, q.Attempt)
	_, e := decodeCommit([]byte(raw), q)
	var fault *toolError
	if !errors.As(e, &fault) || fault.state != "已自动回滚" || !strings.Contains(fault.msg, "/etc/x:3") || strings.Contains(fault.msg, "\u202e") {
		t.Fatal(e)
	}
	for _, invalid := range []string{raw + "{}", raw[:len(raw)-1], strings.Replace(raw, q.Attempt, randomID(), 1), strings.Replace(raw, "siteTest", "other", 1), strings.Replace(raw, `"Partial":false`, `"Partial":true`, 1)} {
		if _, e = decodeCommit([]byte(invalid), q); e != uncertainFile {
			t.Fatal("untrusted result", invalid, e)
		}
	}
	if _, e = decodeCommit([]byte(raw), fileWire{Op: "replace", Attempt: q.Attempt}); e != uncertainFile {
		t.Fatal("message for a file operation", e)
	}
	q.Op = "composeUpdate"
	raw = fmt.Sprintf(`{"Attempt":"%s","Error":"composePull","Message":"no such image","Partial":false,"NotCommitted":true}`, q.Attempt)
	if _, e = decodeCommit([]byte(raw), q); e == nil || !strings.Contains(e.Error(), "no such image") {
		t.Fatal(e)
	} else if _, ok := e.(*noFileCommit); !ok {
		t.Fatal("state", e)
	}
	raw = fmt.Sprintf(`{"Attempt":"%s","Error":"composePort","Partial":false,"NotCommitted":true}`, q.Attempt)
	if _, e = decodeCommit([]byte(raw), q); e == nil || e.Error() != composeReasons["composePort"] {
		t.Fatal(e)
	}
	good := composeReply{Projects: []ComposeProject{{Name: "app", Folder: "/srv/app", Actions: []string{"composeStop"}, Files: []string{"/srv/app/c.yml"}, Containers: []ComposeContainer{{Name: "app-web-1"}}}}}
	if !good.valid() {
		t.Fatal("rejected")
	}
	for _, change := range []func(*ComposeProject){func(p *ComposeProject) { p.Name = "../x" }, func(p *ComposeProject) { p.Actions = []string{"composeDown"} }, func(p *ComposeProject) { p.Files = []string{"c.yml"} },
		func(p *ComposeProject) { p.Update = "odd" }, func(p *ComposeProject) { p.Containers = nil }, func(p *ComposeProject) { p.Folder = "/srv\u202e" }} {
		p := good.Projects[0]
		change(&p)
		if (composeReply{Projects: []ComposeProject{p}}).valid() {
			t.Fatal("accepted", p)
		}
	}
}

// toolBridge connects the SSH fixture to the shipped helpers on a disposable
// Linux, where they run as root against a real Nginx or a real Docker.
func toolBridge(t *testing.T, script string) (*FileDesk, string, string) {
	t.Helper()
	if os.Getenv("YAMI_TOOLS_WSL") != "1" {
		t.Skip("opt in disposable Linux fixture with root, Nginx and Docker")
	}
	ctx, stop := context.WithTimeout(context.Background(), 100*time.Second)
	t.Cleanup(stop)
	cmd := exec.CommandContext(ctx, "wsl.exe", "-d", "Ubuntu", "--user", "root", "--exec", "/usr/bin/python3", "-B", "../../tests/"+script, "--bridge")
	stdin, e := cmd.StdinPipe()
	check(t, e)
	stdout, e := cmd.StdoutPipe()
	check(t, e)
	cmd.Stderr = os.Stderr
	check(t, cmd.Start())
	var lane sync.Mutex
	m, f, id := mockManaged(t, "admin", "viewer", "agent", func(raw []byte) ([]byte, error) {
		lane.Lock()
		defer lane.Unlock()
		if _, e := stdin.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(raw))), raw...)); e != nil {
			return nil, e
		}
		var size [4]byte
		if _, e := io.ReadFull(stdout, size[:]); e != nil {
			return nil, e
		}
		data := make([]byte, binary.BigEndian.Uint32(size[:]))
		_, e := io.ReadFull(stdout, data)
		return data, e
	})
	t.Cleanup(func() { m.Disconnect(); stdin.Close(); cmd.Wait() })
	f.patient = true
	m.approveAdmin = func(context.Context, ManagedProfile) bool { return true }
	check(t, m.Connect(id, false))
	st, e := m.Status()
	check(t, e)
	check(t, m.SetAdmin(id, st.Token, true))
	st, e = m.Status()
	check(t, e)
	return &FileDesk{b: m.b, front: func() bool { return true }, watch: mockRecoveryFocus, run: runFileScript, confirm: yesFile}, id, st.Token
}

func TestSiteWire(t *testing.T) {
	d, id, tok := toolBridge(t, "nginx_sites.py")
	ask := func(r SiteDraft) SiteView { t.Helper(); v, e := d.Site(id, tok, r); check(t, e); return v }
	shop, simple := "/etc/nginx/sites-available/shop", "/etc/nginx/sites-available/simple"
	list := ask(SiteDraft{Op: "siteList"})
	if len(list.Sites) != 3 || list.Broken != "" || list.Folder != "/etc/nginx/sites-available" {
		t.Fatal(list.Sites, list.Broken, list.Folder)
	}
	if v := ask(SiteDraft{Op: "siteRead", Path: shop}); !strings.Contains(v.Body, "proxy_pass") || v.Locked != "" {
		t.Fatal(v)
	}
	check(t, d.Apply(id, tok, ask(SiteDraft{Op: "siteEnable", Path: shop}).Ticket))
	v := ask(SiteDraft{Op: "siteRead", Path: simple})
	good := strings.Replace(v.Body, "simple.test", "simple.test other.test", 1)
	check(t, d.Apply(id, tok, ask(SiteDraft{Op: "siteEdit", Path: simple, Version: v.Version, Text: good}).Ticket))
	v = ask(SiteDraft{Op: "siteRead", Path: simple})
	if v.Body != good || len(v.Copies) != 1 {
		t.Fatal(v)
	}
	e := d.Apply(id, tok, ask(SiteDraft{Op: "siteEdit", Path: simple, Version: v.Version, Text: "server { oops; }\n"}).Ticket)
	if e == nil || !strings.Contains(e.Error(), "oops") || !strings.Contains(e.Error(), "simple:1") {
		t.Fatal(e)
	}
	v = ask(SiteDraft{Op: "siteRead", Path: simple})
	if v.Body != good {
		t.Fatal("not put back")
	}
	check(t, d.Apply(id, tok, ask(SiteDraft{Op: "siteUndo", Path: simple, Version: v.Version, Ref: v.Copies[0].Slot}).Ticket))
	check(t, d.Apply(id, tok, ask(SiteDraft{Op: "siteNew", Path: "/etc/nginx/sites-available/fresh", Text: "server { listen 8099; }\n"}).Ticket))
	if _, e := d.Site(id, tok, SiteDraft{Op: "siteReload"}); e == nil || e.Error() != numbers["siteStopped"] {
		t.Fatal(e)
	}
}

func TestComposeWire(t *testing.T) {
	d, id, tok := toolBridge(t, "compose_projects.py")
	ask := func(r ComposeDraft) ComposeView { t.Helper(); v, e := d.Compose(id, tok, r); check(t, e); return v }
	find := func() ComposeProject {
		t.Helper()
		for _, p := range ask(ComposeDraft{Op: "composeList"}).Projects {
			if p.Name == "yvtest" {
				return p
			}
		}
		t.Fatal("project missing")
		return ComposeProject{}
	}
	p := find()
	if len(p.Containers) != 2 || p.Update != "" || len(p.Files) != 1 || len(p.Env) != 1 {
		t.Fatal(p)
	}
	if _, e := d.Compose(id, tok, ComposeDraft{Op: "composeCheck", Project: p.Name, Path: p.Files[0], Text: "services: 3\n"}); e == nil || !strings.HasPrefix(e.Error(), toolFaults["composeSyntax"]+" ") {
		t.Fatal(e)
	}
	if v := ask(ComposeDraft{Op: "composeCheck", Project: p.Name, Path: p.Env[0], Text: "TAG=2\n"}); len(v.Warnings) != 1 || v.Warnings[0] != "DB_PASSWORD" {
		t.Fatal(v)
	}
	check(t, d.Apply(id, tok, ask(ComposeDraft{Op: "composeStop", Project: p.Name}).Ticket))
	if p = find(); p.Containers[0].State != "exited" {
		t.Fatal(p)
	}
	v := ask(ComposeDraft{Op: "composeUpdate", Project: p.Name})
	if len(v.Steps) != 2 {
		t.Fatal(v.Steps)
	}
	check(t, d.Apply(id, tok, v.Ticket))
	if p = find(); p.Containers[0].State != "running" {
		t.Fatal(p)
	}
}
