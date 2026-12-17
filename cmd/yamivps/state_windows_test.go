package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/Ymakercc/YamiVPS/internal/monitoring"
	"github.com/Ymakercc/YamiVPS/internal/security"
	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"
	sshclient "github.com/Ymakercc/YamiVPS/internal/ssh"
)

func TestMonitorReadError(t *testing.T) {
	for _, header := range []string{"YV1 ", "YV2 "} {
		limit := header + strings.Repeat("a", monitoring.SampleLimit-len(header)-1)
		for _, tc := range []struct {
			name string
			line string
			want error
		}{
			{"complete", limit + "\n", nil},
			{"oversize", limit + "a\n", monitoring.ErrFormat},
			{"unterminated", limit + "a", monitoring.ErrFormat},
		} {
			t.Run(strings.TrimSpace(header)+"/"+tc.name, func(t *testing.T) {
				sc := bufio.NewScanner(strings.NewReader(tc.line))
				sc.Buffer(make([]byte, 1024), monitoring.SampleLimit)
				if sc.Scan() != (tc.want == nil) {
					t.Fatal("unexpected record acceptance")
				}
				if got := monitorReadError(sc.Err()); got != tc.want || sshclient.RetryDelay(0, got) != 0 {
					t.Fatalf("unexpected read classification or retry: %v", got)
				}
			})
		}
	}
	if got := monitorReadError(io.ErrUnexpectedEOF); got != sshclient.ErrNetwork || sshclient.RetryDelay(0, got) <= 0 {
		t.Fatal("transport failure no longer retries")
	}
}

func testBackend(t *testing.T) (*Backend, *time.Time) {
	t.Helper()
	now := time.Now()
	b := &Backend{dir: t.TempDir(), now: func() time.Time { return now }, verify: func(context.Context) bool { return true }}
	t.Cleanup(b.Lock)
	if e := b.Unlock(); e != nil {
		t.Fatal(e)
	}
	return b, &now
}
func fixture() Profile {
	return Profile{Name: "demo-local-12927", Address: "server.example.invalid", Port: 22, User: "audit", Identity: "SHA256:" + strings.Repeat("A", 43)}
}
func TestEncryptedStorage(t *testing.T) {
	b, now := testBackend(t)
	h := fixture()
	id, e := b.Save(h)
	if e != nil {
		t.Fatal(e)
	}
	*now = now.Add(5 * time.Minute)
	if !b.State().Locked || b.data != nil {
		t.Fatal("idle lock")
	}
	if _, e = b.Save(h); e != locked {
		t.Fatal("unlocked by action")
	}
	files, _ := os.ReadDir(b.dir)
	for _, f := range files {
		raw, e := os.ReadFile(filepath.Join(b.dir, f.Name()))
		if e != nil {
			t.Fatal(e)
		}
		for _, v := range []string{h.Name, h.Address, h.Identity, id, "保存档案"} {
			if bytes.Contains(raw, []byte(v)) {
				t.Fatal("plaintext found")
			}
		}
	}
	if b.Unlock() != nil || b.State().Hosts[0].ID != id {
		t.Fatal("reopen failed")
	}
	if _, e = b.data.store.DB.Exec("UPDATE workspace SET sealed=zeroblob(96)"); e != nil {
		t.Fatal(e)
	}
	b.Lock()
	if b.Unlock() == nil || !b.State().Locked {
		t.Fatal("tampered database loaded")
	}
}
func TestCancelStaleHello(t *testing.T) {
	b, _ := testBackend(t)
	b.Lock()
	b.verify = func(context.Context) bool { return false }
	if b.Unlock() == nil || !b.State().Locked {
		t.Fatal("cancellation")
	}
	b.verify = func(context.Context) bool { b.Lock(); return true }
	if b.Unlock() == nil || !b.State().Locked {
		t.Fatal("stale success accepted")
	}
}
func TestIsolationAndRetry(t *testing.T) {
	b, _ := testBackend(t)
	a, _ := b.Save(fixture())
	c, _ := b.Save(fixture())
	for _, id := range []string{a, c} {
		ctx, cancel := context.WithCancel(b.ctx)
		b.tabs[id] = &tab{Summary: Summary{Status: "在线", Token: randomID()}, ctx: ctx, stop: cancel}
	}
	for i := 0; i < 100; i++ {
		b.Select(a)
		b.tabs[a].Until = time.Now().Add(time.Minute).UnixMilli()
		old := b.tabs[a].Token
		b.Select(c)
		if b.tabs[a].Until != 0 || b.match(a, old) != nil || b.match(c, old) != nil {
			t.Fatal("cross-host access")
		}
	}
	for _, e := range []error{sshclient.ErrAuth, sshclient.ErrHost, sshclient.ErrChannel, security.ErrKey, stale, locked} {
		if sshclient.RetryDelay(0, e) != 0 {
			t.Fatal("unsafe retry")
		}
	}
	for i := 0; i < 100; i++ {
		for j := 0; j < 6; j++ {
			d := sshclient.RetryDelay(j, sshclient.ErrNetwork)
			if (j == 5) != (d == 0) || d > 30*time.Second {
				t.Fatal("budget")
			}
		}
	}
	if _, e := b.Query(a, "old", "other"); e != denied {
		t.Fatal("arbitrary command")
	}
}
func TestInputsAndPins(t *testing.T) {
	for _, s := range []string{"-oTest", "x y", "a\nb", "x/../z", "%h", "user@example.org", "::1%zone", ""} {
		p := fixture()
		p.Address = s
		if _, e := normalize(p); e == nil {
			t.Fatal("invalid address accepted", s)
		}
	}
	if _, e := normalize(Profile{}); e == nil {
		t.Fatal("empty profile")
	}
	for _, p := range []string{"../abc", "/../../etc", "/a/../b", "//root", "/abc\n", "/.", "/a\\b"} {
		if fileops.SafePath(p) {
			t.Fatal("path", p)
		}
	}
	if !fileops.Private("/home/demo/.ssh/authorized_keys") || !fileops.Private("/etc/shadow") {
		t.Fatal("sensitive preview")
	}
	b, _ := testBackend(t)
	p := fixture()
	id, _ := b.Save(p)
	p.ID = id
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	k, _ := ssh.NewPublicKey(pub)
	pin := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
	b.data.Hosts[0].Pin = pin
	p.Favorite = true
	if _, e := b.Save(p); e != nil || b.data.Hosts[0].Pin != pin {
		t.Fatal("pin lost")
	}
	p.Port = 2200
	if _, e := b.Save(p); e != nil || b.data.Hosts[0].Pin != "" {
		t.Fatal("trust transferred")
	}
}
func TestSampling(t *testing.T) {
	base := "YV1 " + strings.Repeat("a", 36)
	now := time.Now()
	first, prior, e := monitoring.Parse(base+" 100 90 1000 500 800 200 300 600 11 Linux 6", monitoring.Counters{}, now)
	if e != nil || first.CPU != -1 || first.Down != -1 || first.Disk != 25 {
		t.Fatal(first, e)
	}
	next, _, e := monitoring.Parse(base+" 200 170 1000 400 800 200 900 900 14 Linux 6", prior, now.Add(3*time.Second))
	if e != nil || next.CPU != 20 || next.Down != 200 || next.Up != 100 {
		t.Fatal(next, e)
	}
}
