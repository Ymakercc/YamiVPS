package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"

	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"
)

func testChanges(t *testing.T, b *Backend, id, token string, h Profile, pin, key string) {
	t.Helper()
	r := Intent{Kind: "service", Target: "demo.service", Action: "restart"}
	b.verify = func(context.Context) bool { return false }
	if _, e := b.PrepareAction(id, token, r); e != denied {
		t.Fatal("cancelled verification accepted", e)
	}
	b.verify = func(context.Context) bool { return true }
	ticket, e := b.PrepareAction(id, token, r)
	check(t, e)
	if len(b.State().Changes) != 0 {
		t.Fatal("executed during verification")
	}
	b.CancelAction(id, token)
	if _, e = b.CommitAction(id, token, ticket.Code); e != stale {
		t.Fatal("cancelled ticket submitted")
	}
	ticket, e = b.PrepareAction(id, token, r)
	check(t, e)
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { _, e := b.CommitAction(id, token, ticket.Code); results <- e }()
	}
	a, z := <-results, <-results
	if !(a == nil && z == stale || a == stale && z == nil) {
		t.Fatal("duplicate dispatch", a, z)
	}
	if len(b.State().Changes) != 1 || b.State().Changes[0].Status != "已核实" {
		t.Fatal("service postcondition")
	}
	ticket, e = b.PrepareAction(id, token, r)
	check(t, e)
	if _, e = b.CommitAction(id, token, ticket.Code); e != unknown || b.State().Changes[0].Status != "结果未知" {
		t.Fatal("missing receipt assumed success", e)
	}
	if _, e = b.CommitAction(id, token, ticket.Code); e != stale {
		t.Fatal("retried an uncertain submission")
	}
	t.Log("single dispatch, cancellation and simulated loss of service reply passed")
	docker := Intent{Kind: "container", Target: strings.Repeat("1", 64), Action: "stop"}
	ticket, e = b.PrepareAction(id, token, docker)
	check(t, e)
	_, e = b.CommitAction(id, token, ticket.Code)
	check(t, e)
	if _, e = b.PrepareAction(id, token, docker); e == nil {
		t.Fatal("stopping a stopped container")
	}
	t.Log("simulated Docker stop and postcondition passed")
	check(t, b.SaveShortcut(id, token, Shortcut{Name: "sample", Kind: "journal", Target: "demo.service", Lines: 50}))
	if b.State().Shortcuts[0].Host != id || b.State().History[0].Result != "未执行" {
		t.Fatal("shortcut scope")
	}
	h.Admin = "writer"
	h.AdminKey = key
	h.Name = "write-lab"
	writer, e := b.Save(h)
	check(t, e)
	check(t, b.Trust(writer, fingerprint(pin)))
	check(t, b.Connect(writer))
	for start := time.Now(); ; {
		tab := b.State().Tabs[writer]
		if tab.Status == "在线" {
			token = tab.Token
			break
		}
		if time.Since(start) > 12*time.Second {
			t.Fatal(tab.Message)
		}
		time.Sleep(100 * time.Millisecond)
	}
	defer b.Disconnect(writer)
	dir := "/home/writer/YamiVPS"
	listed, e := b.ReviewFiles(writer, token, "")
	check(t, e)
	if listed.Path != dir {
		t.Fatal("unexpected work directory")
	}
	if _, e = b.ReviewFiles(writer, token, "../sample.txt"); e == nil {
		t.Fatal("escaped root")
	}
	req := Intent{Kind: "file", Action: "new", Target: dir, Name: "新建.txt", Content: "测试\n"}
	ticket, e = b.PrepareAction(writer, token, req)
	check(t, e)
	_, e = b.CommitAction(writer, token, ticket.Code)
	check(t, e)
	if _, e = b.PrepareAction(writer, token, req); e != exists {
		t.Fatal("overwrite permitted", e)
	}
	if _, e = b.PrepareAction(writer, token, Intent{Kind: "file", Action: "trash", Target: dir + "/link.txt"}); e == nil {
		t.Fatal("link accepted")
	}
	b.mu.Lock()
	savedHost := b.tabs[writer].saved
	b.mu.Unlock()
	read := func(name string) Listing {
		var v Listing
		ctx, end := context.WithTimeout(context.Background(), 10*time.Second)
		defer end()
		check(t, withSFTP(ctx, savedHost, true, func(c *sftp.Client) error { var er error; v, er = browse(ctx, c, dir+"/"+name, true); return er }))
		return v
	}
	src := read("新建.txt")
	if src.Text != "测试\n" {
		t.Fatal("wrong content")
	}
	req = Intent{Kind: "file", Action: "edit", Target: src.Path, Revision: src.Revision, Name: "copy.txt", Content: "副本"}
	ticket, e = b.PrepareAction(writer, token, req)
	check(t, e)
	_, e = b.CommitAction(writer, token, ticket.Code)
	check(t, e)
	if read("copy.txt").Text != "副本" || read("新建.txt").Text != src.Text {
		t.Fatal("edit lost original")
	}
	req.Name = "conflict.txt"
	ticket, e = b.PrepareAction(writer, token, req)
	check(t, e)
	check(t, withSFTP(context.Background(), savedHost, true, func(c *sftp.Client) error {
		f, e := c.Create(src.Path)
		if e != nil {
			return e
		}
		defer f.Close()
		_, e = io.WriteString(f, "changed")
		return e
	}))
	if _, e = b.CommitAction(writer, token, ticket.Code); e != conflict {
		t.Fatal("concurrent edit accepted", e)
	}
	if read("新建.txt").Text != "changed" {
		t.Fatal("concurrent data lost")
	}
	req = Intent{Kind: "file", Action: "trash", Target: dir + "/copy.txt"}
	ticket, e = b.PrepareAction(writer, token, req)
	check(t, e)
	_, e = b.CommitAction(writer, token, ticket.Code)
	check(t, e)
	req = Intent{Kind: "file", Action: "restore", Target: ticket.Target}
	ticket, e = b.PrepareAction(writer, token, req)
	check(t, e)
	_, e = b.CommitAction(writer, token, ticket.Code)
	check(t, e)
	if read("copy.txt").Text != "副本" {
		t.Fatal("restore failed")
	}
	local := filepath.Join(t.TempDir(), "source.txt")
	check(t, os.WriteFile(local, []byte("上传样本"), 0600))
	up := &proposal{Approval: Approval{Code: randomID()}, req: Intent{Kind: "file", Action: "upload", Target: dir, Name: "upload.txt"}, local: local}
	ctx, end := context.WithTimeout(context.Background(), 20*time.Second)
	defer end()
	check(t, prepareFile(ctx, savedHost, up))
	check(t, applyFile(ctx, savedHost, up, func() error { return nil }, func(string) {}))
	if read("upload.txt").Text != "上传样本" {
		t.Fatal("upload readback")
	}
	t.Log("isolated SFTP upload, protected edits, conflicts, link rejection and restore passed")
	testRecovery(t, b, writer, token, savedHost, read)
	b.Lock()
	check(t, b.Unlock())
	if len(b.State().Transfers) != 1 || b.State().Transfers[0].Name != "sample.txt" {
		t.Fatal("lost resume task on lock")
	}
	if b.State().Locked || len(b.State().Changes) < 2 {
		t.Fatal("missing journal")
	}
	for _, r := range b.State().Changes {
		if r.Host == id && r.Status == "结果未知" {
			return
		}
	}
	t.Fatal("lost unresolved entry after unlock")
}
func TestM2Validation(t *testing.T) {
	for _, v := range []string{"../escape", "CON.txt", "a:b", "a/b", "NUL", "a. ", "x\\y", "a\n", ".."} {
		if fileops.Portable(v) {
			t.Fatal(v)
		}
	}
	for _, v := range []string{"sshd.service", "network.service", "ok.service; id", "-help.service", "ssh.socket", "a *"} {
		if validAccess(v, false) {
			t.Fatal(v)
		}
	}
	for _, v := range []string{"web.service;id", "$(test).service", "../test.service"} {
		if _, e := buildQuery(Shortcut{Kind: "journal", Target: v, Lines: 25}); e == nil {
			t.Fatal("untrusted parameter")
		}
	}
	if unitProved("service", "restart", "x|x|active|b|3|running", "x|x|active|b|3|running") {
		t.Fatal("no restart evidence")
	}
	if !unitProved("container", "restart", "x|x|running|before|1|healthy", "x|x|running|after|1|healthy") {
		t.Fatal("fresh container")
	}
	if !validAccess("api.service, my-web.service", false) || !validAccess("api-dev", true) {
		t.Fatal("valid policy")
	}
	red, e := redact("2026-12-14T12:15:36 host ERROR Bearer DEMO_PRIVATE value=1234\nPASSWORD=secret")
	check(t, e)
	if strings.Contains(red, "DEMO") || strings.Contains(red, "secret") || !strings.Contains(red, "ERROR") {
		t.Fatal("redaction")
	}
}
func TestLocalPublishing(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "download.txt")
	ctx := context.Background()
	run := func(body string, hook func() error) error {
		return localPublish(ctx, dest, bytes.NewBufferString(body), int64(len(body)), nil, hook)
	}
	if run("lost", func() error { return cancelled }) != cancelled {
		t.Fatal("cancel")
	}
	if _, e := os.Stat(dest); !os.IsNotExist(e) {
		t.Fatal("partial download")
	}
	check(t, run("first", func() error { return nil }))
	if run("second", func() error { return nil }) != exists {
		t.Fatal("replaced local file")
	}
	s, e := os.ReadFile(dest)
	check(t, e)
	if string(s) != "first" {
		t.Fatal("wrong local bytes")
	}
}

type zeroes struct{}

func (zeroes) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestM2InterruptedStreams(t *testing.T) {
	for _, size := range []int64{4096, fileops.MaxTransfer} {
		for _, pct := range []int64{10, 90, 100} {
			ctx, cancel := context.WithCancel(context.Background())
			src := io.LimitReader(zeroes{}, size*pct/100)
			var n int64
			w := counter{&n, cancel, size * pct / 100}
			_, e := fileops.Copy(ctx, w, src, size, nil)
			cancel()
			if e == nil || n != size*pct/100 {
				t.Fatalf("unexpected result %d %d %v", size, pct, e)
			}
		}
	}
}

type counter struct {
	n      *int64
	cancel context.CancelFunc
	at     int64
}

func (c counter) Write(p []byte) (int, error) {
	*c.n += int64(len(p))
	if *c.n >= c.at {
		c.cancel()
	}
	return len(p), nil
}

func TestM2TicketExpiry(t *testing.T) {
	b, now := testBackend(t)
	id, e := b.Save(fixture())
	check(t, e)
	ctx, cancel := context.WithCancel(b.ctx)
	job, end := context.WithCancel(ctx)
	token := randomID()
	t1 := &tab{Summary: Summary{Token: token, Status: "在线"}, saved: b.data.Hosts[0], ctx: ctx, stop: cancel, cancelJob: end}

	b.tabs[id] = t1
	b.selectTab(id)
	b.issueTicket(t1, &proposal{Approval: Approval{Code: "test", Expires: now.Add(90 * time.Second).UnixMilli()}, ctx: job})
	*now = now.Add(90 * time.Second)
	if _, e = b.CommitAction(id, token, "test"); e != stale || job.Err() == nil || len(b.State().Changes) != 0 {
		t.Fatal("expired ticket submitted")
	}
}
