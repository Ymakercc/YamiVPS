package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/pkg/sftp"
	"io"
	"net"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf16"

	"golang.org/x/crypto/ssh"
)

// Two independent handshakes, one loopback socket per handshake. This fixture
// never forwards, runs a shell, looks up a name or contacts the system Agent.
type managedFixture struct {
	sudoTries                                               atomic.Int32
	secret                                                  string        // the sudo password this server asks for
	patient                                                 bool          // for helpers that take longer than a few seconds
	samples                                                 func() string // one line of the running collector
	swap                                                    atomic.Bool   // later connections meet another host key
	inputRead                                               chan int
	beforeExec                                              func()
	shellCount, resized, letters                            atomic.Int32
	fileRunner                                              func([]byte) ([]byte, error)
	mode                                                    string
	key, identity                                           ssh.Signer
	sends, asked, hello, pty, queries, signers, connections atomic.Int32
}

func mockKey(t *testing.T) ssh.Signer {
	_, p, e := ed25519.GenerateKey(rand.Reader)
	check(t, e)
	k, e := ssh.NewSignerFromKey(p)
	check(t, e)
	return k
}
func (f *managedFixture) serve(c net.Conn, host ssh.Signer) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(6 * time.Second))
	if f.mode == "desk" || f.mode == "shell" || f.patient {
		c.SetDeadline(time.Now().Add(90 * time.Second))
	}
	if f.mode == "proxy" || f.mode == "proxyReject" {
		var a [10]byte
		if _, e := io.ReadFull(c, a[:3]); e != nil || !bytes.Equal(a[:3], []byte{5, 1, 0}) {
			return
		}
		if f.mode == "proxyReject" {
			c.Write([]byte{5, 2})
			return
		}
		c.Write([]byte{5, 0})
		if _, e := io.ReadFull(c, a[:]); e != nil || !bytes.Equal(a[:8], []byte{5, 1, 0, 1, 127, 0, 0, 1}) || int(binary.BigEndian.Uint16(a[8:])) != c.LocalAddr().(*net.TCPAddr).Port {
			return
		}
		a[1] = 0
		c.Write(a[:])
	}
	cfg := &ssh.ServerConfig{NoClientAuth: f.mode == "none", MaxAuthTries: 3}
	cfg.AddHostKey(host)
	if f.mode != "onlyKey" {
		cfg.PasswordCallback = func(_ ssh.ConnMetadata, v []byte) (*ssh.Permissions, error) {
			f.sends.Add(1)
			if f.mode == "deny" || !bytes.Equal(v, []byte("fixture-value")) {
				return nil, errLogin
			}
			if f.mode == "partial" {
				return nil, &ssh.PartialSuccessError{Next: ssh.ServerAuthCallbacks{PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) { return nil, errLogin }}}
			}
			return nil, nil
		}
	}
	cfg.PublicKeyCallback = func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if bytes.Equal(k.Marshal(), f.identity.PublicKey().Marshal()) {
			return nil, nil
		}
		return nil, errLogin
	}
	raw, chans, reqs, e := ssh.NewServerConn(c, cfg)
	if e != nil {
		return
	}
	defer raw.Close()
	go ssh.DiscardRequests(reqs)
	for ch := range chans {
		if ch.ChannelType() != "session" {
			ch.Reject(ssh.UnknownChannelType, "")
			continue
		}
		session, requests, e := ch.Accept()
		if e != nil {
			return
		}
		if f.mode == "shell" {
			go f.serveShell(session, requests, raw.User())
			continue
		}
		for req := range requests {
			var q struct{ Text string }
			if req.Type == "subsystem" && (f.mode == "files" || f.mode == "hidden" || f.mode == "many" || f.mode == "links") && ssh.Unmarshal(req.Payload, &q) == nil && q.Text == "sftp" {
				req.Reply(true, nil)
				mem := sftp.InMemHandler()
				if f.mode == "hidden" {
					for _, p := range []string{"/.ssh", "/.ssh/keys", "/.cache", "/etc"} {
						if mem.FileCmd.Filecmd(sftp.NewRequest("Mkdir", p)) != nil {
							return
						}
					}
				}
				if f.mode == "links" {
					for _, p := range []string{"/real", "/real/sub", "/other", "/other/deep"} {
						if mem.FileCmd.Filecmd(sftp.NewRequest("Mkdir", p)) != nil {
							return
						}
					}
					for link, target := range map[string]string{"/link": "/real", "/real/hop": "/other"} {
						r := sftp.NewRequest("Symlink", target)
						r.Target = link
						if mem.FileCmd.Filecmd(r) != nil {
							return
						}
					}
				}
				if f.mode == "many" {
					for i := 0; i < 2005; i++ {
						req := sftp.NewRequest("Mkdir", fmt.Sprintf("/item-%04d", i))
						if mem.FileCmd.Filecmd(req) != nil {
							return
						}
					}
				}
				srv := sftp.NewRequestServer(session, mem)
				_ = srv.Serve()
				_ = srv.Close()
				break
			}
			if req.Type == "pty-req" {
				f.pty.Add(1)
			}
			if req.Type != "exec" || ssh.Unmarshal(req.Payload, &q) != nil {
				req.Reply(false, nil)
				continue
			}
			out := ""
			asked := strings.HasPrefix(q.Text, sudoAsk)
			if asked {
				q.Text = sudoPrefix + strings.Replace(strings.TrimPrefix(q.Text, sudoAsk), " -c 'import os;os.write(1,b\"YV+\\n\")\n", " -c '", 1)
			}
			if q.Text == collector && f.samples != nil {
				req.Reply(true, nil)
				go func() {
					defer session.Close()
					for {
						if _, e := io.WriteString(session, f.samples()+"\n"); e != nil {
							return
						}
						time.Sleep(20 * time.Millisecond)
					}
				}()
				continue
			}
			switch q.Text {
			case sudoProbe:
				if f.mode != "admin" || asked != (f.secret != "") {
					req.Reply(false, nil)
					continue
				}
				out = "1\n"
				if asked {
					req.Reply(true, nil)
					f.sudoTries.Add(1)
					if input, _ := io.ReadAll(session); string(input) != f.secret+"\n" {
						session.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{1}))
						session.Close()
						continue
					}
					io.WriteString(session, out)
					session.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{0}))
					session.Close()
					continue
				}
			case sudoPrefix + deployCommand, sudoPrefix + siteCommand, sudoPrefix + composeCommand, composeCommand, fileCommand, hostCommand, sudoPrefix + hostCommand, opCommand, inspectCommand, sudoPrefix + fileCommand, sudoPrefix + opCommand:
				privileged := strings.HasPrefix(q.Text, sudoPrefix)
				if privileged && asked != (f.secret != "") || (privileged && f.mode != "admin") || (!privileged && f.mode != "desk") || f.fileRunner == nil {
					req.Reply(false, nil)
					continue
				}
				if f.beforeExec != nil {
					f.beforeExec()
				}
				req.Reply(true, nil)
				if asked {
					// Like sudo-rs, take everything that has already arrived.
					line := make([]byte, 8192)
					time.Sleep(20 * time.Millisecond)
					n, _ := session.Read(line)
					if string(line[:n]) != f.secret+"\n" {
						return
					}
					io.WriteString(session, started)
				}
				input, err := io.ReadAll(io.LimitReader(session, 20<<20))
				if f.inputRead != nil {
					f.inputRead <- len(input)
				}
				if err != nil {
					return
				}
				if q.Text == inspectCommand || q.Text == opCommand {
					var wire opWire
					if json.Unmarshal(input, &wire) != nil || (wire.Mode == "inspect") != (q.Text == inspectCommand) {
						return
					}
				}
				output, err := f.fileRunner(input)
				if err != nil {
					return
				}
				session.Write(output)
				session.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{0}))
				session.Close()
				continue
			case uidCommand:
				out = "1001\nviewer\n"
				if (raw.User() == "root") != (f.mode == "wrong") {
					out = "0\nroot\n"
				}
				if f.mode == "admin" || f.mode == "noSudo" {
					out += "YAMI_SUDO_AVAILABLE\n"
				}
			case singleSample():
				f.queries.Add(1)
				out = "YV1 12345678-1234-1234-1234-123456789012 50 40 1000 600 100 45 400 900 88 Linux fixture\n"
			case "PATH=/usr/bin:/bin; export PATH; LC_ALL=C; export LC_ALL; " + queries["services"]:
				out = "demo.service"
			default:
				req.Reply(false, nil)
				continue
			}
			req.Reply(true, nil)
			io.WriteString(session, out)
			session.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{0}))
			break
		}
		session.Close()
	}
}
func mockManaged(t *testing.T, mode, user, method string, runner ...func([]byte) ([]byte, error)) (*Management, *managedFixture, string) {
	t.Helper()
	b, _ := testBackend(t)
	l, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	check(t, e)
	t.Cleanup(func() { l.Close() })
	f := &managedFixture{mode: mode, key: mockKey(t), identity: mockKey(t)}
	if len(runner) > 0 {
		f.fileRunner = runner[0]
	}
	alt := mockKey(t)
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			n := f.connections.Add(1)
			k := f.key
			if n == 2 && mode == "swap" || f.swap.Load() {
				k = alt
			}
			go f.serve(c, k)
		}
	}()
	b.verify = func(context.Context) bool { f.hello.Add(1); return mode != "cancel" }
	m := &Management{b: b, front: func() bool { return true }, confirm: func(_ context.Context, _ ManagedProfile, fp string, first bool) bool {
		return mode != "skip" && fp == ssh.FingerprintSHA256(f.key.PublicKey())
	}}
	m.password = func(context.Context, ManagedProfile) ([]byte, error) {
		f.asked.Add(1)
		if mode == "stopInput" {
			m.Disconnect()
		}
		if mode == "cancelInput" {
			return nil, errInput
		}
		return []byte("fixture-value"), nil
	}
	m.signer = func(context.Context, string) (ssh.Signer, func(), error) {
		f.signers.Add(1)
		return f.identity, func() {}, nil
	}
	p := ManagedProfile{Address: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, Method: method, User: user}
	if method == "agent" {
		p.Identity = ssh.FingerprintSHA256(f.identity.PublicKey())
	}
	if strings.HasPrefix(mode, "proxy") {
		p.SOCKS = true
		p.ProxyPort = p.Port
	}
	id, e := m.Save(p)
	check(t, e)
	return m, f, id
}
func TestManagedSSH(t *testing.T) {
	for _, tc := range []struct {
		mode, user, method string
		ok                 bool
		asks, sends, keys  int32
	}{
		{"ok", "viewer", "password", true, 1, 1, 0}, {"ok", "root", "password", true, 1, 1, 0},
		{"ok", "root", "agent", true, 0, 0, 1}, {"ok", "viewer", "agent", true, 0, 0, 1},
		{"proxy", "root", "password", true, 1, 1, 0}, {"proxy", "root", "agent", true, 0, 0, 1}, {"proxy", "viewer", "agent", true, 0, 0, 1}, {"proxy", "viewer", "password", true, 1, 1, 0}, {"proxyReject", "viewer", "password", false, 0, 0, 0},
		{"swap", "root", "password", false, 0, 0, 0}, {"swap", "viewer", "agent", false, 0, 0, 0},
		{"deny", "root", "password", false, 1, 1, 0}, {"partial", "viewer", "password", false, 1, 1, 0},
		{"none", "viewer", "password", false, 0, 0, 0}, {"none", "root", "agent", false, 0, 0, 0},
		{"cancel", "viewer", "password", false, 0, 0, 0}, {"skip", "root", "password", false, 0, 0, 0},
		{"stopInput", "root", "password", false, 1, 0, 0}, {"cancelInput", "viewer", "password", false, 1, 0, 0},
		{"onlyKey", "viewer", "password", false, 0, 0, 0}, {"wrong", "viewer", "password", false, 1, 1, 0}, {"wrong", "root", "password", false, 1, 1, 0},
	} {
		t.Run(tc.mode+"-"+tc.user+"-"+tc.method, func(t *testing.T) {
			m, f, id := mockManaged(t, tc.mode, tc.user, tc.method)
			if m.Connect(id, tc.user != "root") == nil || f.connections.Load() != 0 {
				t.Fatal("role flag")
			}
			err := m.Connect(id, tc.user == "root")
			v, e := m.Status()
			check(t, e)
			if (err == nil) != tc.ok || tc.ok != (v.Token != "") || tc.ok != (v.Hosts[0].Fingerprint != "") || f.asked.Load() != tc.asks || f.sends.Load() != tc.sends || f.signers.Load() != tc.keys || f.connections.Load() > 2 {
				t.Fatalf("result=%v asks=%d sends=%d signers=%d", err, f.asked.Load(), f.sends.Load(), f.signers.Load())
			}
			if tc.mode == "swap" && !v.Hosts[0].Blocked {
				t.Fatal("conflict was not quarantined")
			}
			if !tc.ok {
				return
			}
			if _, e = m.Read(id, v.Token, "arbitrary", ""); e == nil {
				t.Fatal("unknown query")
			}
			if _, e = m.Read(id, "forged", "overview", ""); e == nil {
				t.Fatal("token")
			}
			r, e := m.Read(id, v.Token, "overview", "")
			check(t, e)
			if r.Sample == nil || r.Sample.Memory != 40 || f.queries.Load() != 1 || f.pty.Load() != 0 {
				t.Fatal("overview")
			}
			if _, e = m.Read(id, v.Token, "services", ""); e != nil {
				t.Fatal(e)
			}
			if _, e = m.Read(id, v.Token, "files", ""); e == nil {
				t.Fatal("unavailable sftp accepted")
			}
			data, e := json.Marshal(m.b.data.book)
			check(t, e)
			if bytes.Contains(data, []byte("fixture-value")) {
				t.Fatal("secret stored")
			}
			m.Disconnect()
			if _, e = m.Read(id, v.Token, "overview", ""); e == nil {
				t.Fatal("revoked")
			}
			m.b.Lock()
			check(t, m.b.Unlock())
			v, e = m.Status()
			check(t, e)
			if v.Token != "" || len(v.Hosts) != 1 || v.Hosts[0].Fingerprint == "" || f.connections.Load() != 2 {
				t.Fatal("restart")
			}
		})
	}
}

func TestManagedDelayedConsent(t *testing.T) {
	for _, action := range []string{"lock", "disconnect", "conflict", "switch", "expired", "rollback"} {
		t.Run(action, func(t *testing.T) {
			m, f, id := mockManaged(t, "ok", "root", "password")
			ready, release := make(chan struct{}), make(chan struct{})
			m.b.verify = func(context.Context) bool { close(ready); <-release; return true }
			done := make(chan error, 1)
			go func() { done <- m.Connect(id, true) }()
			select {
			case <-ready:
			case <-time.After(5 * time.Second):
				t.Fatal("no consent")
			}
			for range 8 {
				if m.Connect(id, true) == nil {
					t.Fatal("replay")
				}
			}
			b := m.b
			b.mu.Lock()
			s := b.managed
			switch action {
			case "lock":
				b.lock()
			case "disconnect":
				b.endManaged()
			case "switch":
				b.selectTab("other")
			case "expired":
				b.checkManaged(s.until)
			case "rollback":
				b.checkManaged(s.started.Add(-time.Second))
			case "conflict":
				prior, bad := b.conflictingHost(s.host.target(), "other key")
				if !bad {
					b.mu.Unlock()
					close(release)
					t.Fatal("lost pending pin")
				}
				b.quarantine(prior)
			}
			b.mu.Unlock()
			close(release)
			if <-done == nil || f.connections.Load() != 1 || f.asked.Load() != 0 || f.sends.Load() != 0 || s.ctx.Err() == nil {
				t.Fatal("late grant")
			}
		})
	}
}
func TestManagedBoundary(t *testing.T) {
	m, f, id := mockManaged(t, "ok", "viewer", "password")
	v, e := m.Status()
	check(t, e)
	p := v.Hosts[0].ManagedProfile
	for _, bad := range []string{"", "root ", "Root", "rооt", " root", "root\x00", "ROOT", "-x", strings.Repeat("a", 33)} {
		p.User = bad
		if _, e = m.Save(p); e == nil {
			t.Fatal("accepted invalid user")
		}
	}
	for _, raw := range []string{"0\nviewer\n", "1001\nother\n", "-1\nviewer\n", "01\nviewer\n", "0\nroot\njunk"} {
		if matchingIdentity("viewer", raw) {
			t.Fatal("accepted invalid identity")
		}
	}
	if _, e = m.Read(id, "", "overview", ""); !errors.Is(e, stale) || f.connections.Load() != 0 {
		t.Fatal("preflight")
	}
	typ := reflect.TypeOf(m)
	if typ.NumMethod() != 9 {
		t.Fatal("management binding changed")
	}
	for i := 0; i < typ.NumMethod(); i++ {
		if !slices.Contains([]string{"Connect", "Disconnect", "Read", "Remove", "Save", "Status", "Switch", "CloseTab", "SetAdmin"}, typ.Method(i).Name) {
			t.Fatal("unexpected binding")
		}
	}
	if string(encodeEntry(utf16.Encode([]rune("中🔒")))) != "中🔒" || encodeEntry([]uint16{0xd800}) != nil || encodeEntry(make([]uint16, 257)) != nil {
		t.Fatal("encoding")
	}
}

func TestManagedStableImport(t *testing.T) {
	old := currentChannel
	currentChannel = "1"
	t.Cleanup(func() { currentChannel = old })
	base := t.TempDir()
	src, e := prepareStableWorkspace(base)
	check(t, e)
	dst, e := prepareWorkspace(base, filepath.Join(base, "YamiVPS", "Preview-M90", "Workspace"))
	check(t, e)
	v, e := openVault(src)
	check(t, e)
	p := fixture()
	p.ID = randomID()
	p.Admin = "operator"
	p.AdminKey = "SHA256:" + strings.Repeat("B", 43)
	p.ServiceAccess = "demo.service"
	d := v.book
	d.Hosts = []saved{{Profile: p, Pin: "old trust"}}
	check(t, v.save(d))
	v.close()
	currentChannel = "87"
	b := &Backend{dir: dst, now: time.Now, verify: func(context.Context) bool { return true }}
	t.Cleanup(b.Lock)
	check(t, b.Unlock())
	before := fileSum(t, b.m6Source())
	rev, e := b.PreviewM6()
	check(t, e)
	check(t, b.ImportM6(rev.Ticket, false))
	b.Lock()
	check(t, b.Unlock())
	if b.ImportM6(rev.Ticket, false) == nil || len(b.data.Managed) != 0 || len(b.data.Hosts) != 1 || before != fileSum(t, b.m6Source()) {
		t.Fatal("import isolation")
	}
	got := b.data.Hosts[0]
	if got.Pin != "" || got.ServiceAccess != "" || got.AdminKey != p.AdminKey || got.Admin != p.Admin || got.User != p.User {
		t.Fatal("role changed")
	}
	d.Hosts[0].Admin = "root"
	if _, e := migrationContent(d, false); e == nil {
		t.Fatal("legacy root accepted")
	}
}

func TestManagedFileSession(t *testing.T) {
	m, f, id := mockManaged(t, "files", "viewer", "password")
	check(t, m.Connect(id, false))
	s, e := m.Status()
	check(t, e)
	r, e := m.Read(id, s.Token, "files", "/")
	check(t, e)
	if r.Files == nil || r.Files.Path != "/" || f.pty.Load() != 0 || f.sends.Load() != 1 || f.connections.Load() != 2 {
		t.Fatal("not a shared read-only channel")
	}
	if _, e = m.Read(id, s.Token, "files", "/home/../etc"); e == nil {
		t.Fatal("invalid path")
	}
	m.Disconnect()
	other := s.Hosts[0].ManagedProfile
	other.Address = "192.0.2.1"
	if _, e := m.Save(other); e == nil {
		t.Fatal("pinned address changed")
	}
	now, e := m.Status()
	check(t, e)
	if now.Hosts[0].Fingerprint != s.Hosts[0].Fingerprint {
		t.Fatal("pin lost")
	}
}

func TestManagedLiveRevocation(t *testing.T) {
	for _, mode := range []string{"lock", "switch", "deadline", "disconnect", "conflict", "rollback"} {
		t.Run(mode, func(t *testing.T) {
			m, f, id := mockManaged(t, "ok", "root", "password")
			check(t, m.Connect(id, true))
			v, e := m.Status()
			check(t, e)
			b := m.b
			b.mu.Lock()
			s := b.managed
			switch mode {
			case "lock":
				b.lock()
			case "switch":
				b.selectTab("other")
			case "deadline":
				b.checkManaged(s.until)
			case "disconnect":
				b.endManaged()
			case "conflict":
				b.quarantine(saved{Profile: s.host.target()})
			case "rollback":
				b.checkManaged(s.started.Add(-time.Minute))
			}
			b.mu.Unlock()
			if s.ctx.Err() == nil {
				t.Fatal("still authorized")
			}
			if _, e := m.Read(id, v.Token, "overview", ""); e == nil || f.queries.Load() != 0 {
				t.Fatal("stale view")
			}
		})
	}
}

func TestManagedCycles(t *testing.T) {
	m, f, id := mockManaged(t, "ok", "viewer", "password")
	approve := false
	m.b.verify = func(context.Context) bool { return approve }
	for i := 0; i < 100; i++ {
		if m.Connect(id, false) == nil {
			t.Fatal("cancelled consent")
		}
		approve = true
		check(t, m.Connect(id, false))
		approve = false
		m.Disconnect()
		v, e := m.Status()
		check(t, e)
		if v.Pending || v.Token != "" || v.Active != "" {
			t.Fatal("retained grant")
		}
	}
	if f.sends.Load() != 100 || f.connections.Load() != 300 || f.pty.Load() != 0 {
		t.Fatal("unexpected handshake, password or PTY count")
	}
}
