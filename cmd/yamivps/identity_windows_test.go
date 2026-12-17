package main

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/Ymakercc/YamiVPS/internal/security"
)

func mockAgent(a agent.Agent) func(context.Context) (net.Conn, error) {
	return func(context.Context) (net.Conn, error) {
		client, server := net.Pipe()
		go func() { defer server.Close(); _ = agent.ServeAgent(a, server) }()
		_ = client.SetDeadline(time.Now().Add(3 * time.Second))
		return client, nil
	}
}

func TestM4AgentRegistration(t *testing.T) {
	b, _ := testBackend(t)
	ring := agent.NewKeyring()
	open := mockAgent(ring)
	b.verify = func(context.Context) bool { return false }
	if _, e := b.issueIdentity(b.verify, open); e != denied {
		t.Fatal("cancel accepted")
	}
	if events := b.State().History; len(events) == 0 || events[0].Action != "生成密钥" || events[0].Result != "未通过本机验证" {
		t.Fatal("missing denied enrollment audit")
	}
	if keys, e := ring.List(); e != nil || len(keys) != 0 {
		t.Fatal("unexpected enrollment")
	}
	b.verify = func(context.Context) bool { return true }
	key, e := b.issueIdentity(b.verify, open)
	check(t, e)
	if key.Algorithm != "ssh-ed25519" || fingerprint(key.PublicKey) != key.Fingerprint || !keyPattern.MatchString(key.Fingerprint) || strings.Contains(key.PublicKey, "PRIVATE") {
		t.Fatal("unexpected public data")
	}
	second, e := b.issueIdentity(b.verify, open)
	check(t, e)
	if second.Fingerprint == key.Fingerprint {
		t.Fatal("reused key")
	}
	keys, e := ring.List()
	check(t, e)
	if len(keys) != 2 {
		t.Fatal("agent count")
	}
	for _, k := range keys {
		sig, e := ring.Sign(k, []byte("local proof"))
		check(t, e)
		pub, e := ssh.ParsePublicKey(k.Blob)
		check(t, e)
		check(t, pub.Verify([]byte("local proof"), sig))
	}
	for _, ev := range b.State().History {
		if strings.Contains(ev.Result, key.Fingerprint) || strings.Contains(ev.Result, key.PublicKey) {
			t.Fatal("public data in audit")
		}
	}
	b.Lock()
	if _, e = b.LocalSetup(); e != locked {
		t.Fatal("locked key list")
	}
	if _, e = b.issueIdentity(b.verify, open); e != denied {
		t.Fatal("locked enrollment")
	}
}

func TestM4StaleConsent(t *testing.T) {
	b, _ := testBackend(t)
	ring := agent.NewKeyring()
	open := mockAgent(ring)
	ready, done := make(chan struct{}), make(chan struct{})
	b.verify = func(context.Context) bool { close(ready); <-done; return true }
	result := make(chan error, 1)
	go func() { _, e := b.issueIdentity(b.verify, open); result <- e }()
	<-ready
	if _, e := b.issueIdentity(b.verify, open); e != denied {
		t.Fatal("concurrent request")
	}
	b.Lock()
	close(done)
	if e := <-result; e != denied {
		t.Fatal("stale consent")
	}
	keys, e := ring.List()
	check(t, e)
	if len(keys) != 0 {
		t.Fatal("stale enrollment")
	}
}

type lostReadback struct {
	agent.Agent
	listed bool
}

func (a *lostReadback) List() ([]*agent.Key, error) {
	if a.listed {
		return nil, errors.New("simulated lost response")
	}
	a.listed = true
	return a.Agent.List()
}
func TestM4UncertainCommit(t *testing.T) {
	b, _ := testBackend(t)
	ring := agent.NewKeyring()
	a := &lostReadback{Agent: ring}
	if _, e := b.issueIdentity(b.verify, mockAgent(a)); e != unknownAdd {
		t.Fatal("lost confirmation", e)
	}
	if _, e := b.issueIdentity(b.verify, mockAgent(ring)); e != unknownAdd {
		t.Fatal("repeated ambiguous enrollment")
	}
	list, e := ring.List()
	check(t, e)
	if len(list) != 1 {
		t.Fatal("unexpected retry or deletion")
	}
	if b.State().History[0].Result != "结果未知，请复查" {
		t.Fatal("missing outcome")
	}
}
func TestM4Rotation(t *testing.T) {
	b, _ := testBackend(t)
	p := fixture()
	p.Admin = "editor"
	p.AdminKey = "SHA256:" + strings.Repeat("B", 43)
	p.ServiceAccess = "demo.service"
	p.ContainerAccess = "api"
	id, e := b.Save(p)
	check(t, e)
	p.ID = id
	p.Favorite = true
	_, e = b.Save(p)
	check(t, e)
	if b.State().Hosts[0].ServiceAccess == "" {
		t.Fatal("unrelated edit")
	}
	p.AdminKey = "SHA256:" + strings.Repeat("C", 43)
	_, e = b.Save(p)
	check(t, e)
	h := b.State().Hosts[0]
	if h.AdminKey != p.AdminKey || h.ServiceAccess != "" || h.ContainerAccess != "" {
		t.Fatal("write access transferred")
	}
}
func TestM4PipeMismatch(t *testing.T) {
	c, s := net.Pipe()
	defer c.Close()
	defer s.Close()
	if security.CheckPipe(c, 1) != security.ErrUntrustedAgent {
		t.Fatal("unverified pipe")
	}
	b, _ := testBackend(t)
	if _, e := b.issueIdentity(b.verify, func(context.Context) (net.Conn, error) { return nil, security.ErrUntrustedAgent }); e != security.ErrUntrustedAgent {
		t.Fatal("agent fallback")
	}
}
func TestM4WindowsAgentReadOnly(t *testing.T) {
	if os.Getenv("YAMI_READ_AGENT") != "1" {
		t.Skip("explicit read-only opt in")
	}
	c, e := security.OpenAgent(context.Background())
	check(t, e)
	defer c.Close()
	if security.CheckPipe(c, ^uint32(0)) != security.ErrUntrustedAgent {
		t.Fatal("wrong PID")
	}
	b, _ := testBackend(t)
	s, e := b.LocalSetup()
	check(t, e)
	if !s.Agent || !s.OpenSSH {
		t.Fatal("environment unavailable", s.Detail)
	}
	for _, k := range s.Keys {
		if fingerprint(k.PublicKey) != k.Fingerprint {
			t.Fatal("inconsistent public key")
		}
	}
	t.Log("Windows agent owner and public identity enumeration passed, no changes")
}
