//go:build recovery

// Compiled only in the temporary desktop test package by tests/recovery.ps1.
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"github.com/Microsoft/go-winio"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/sys/windows"
	"net"
	"strings"
	"sync/atomic"
	"time"
)

type qaEndpoint struct {
	legacyRoot bool
	input      atomic.Bool
	fault      atomic.Int32
	rejects    atomic.Int64

	h                                                                                      saved
	tcp, pipe                                                                              net.Listener
	sessions, streams, forward, other, unexpected, logs, docker, settings, signed, unknown atomic.Int64
}
type qaAgent struct {
	agent.Agent
	counter *atomic.Int64
}

func (a qaAgent) Sign(k ssh.PublicKey, msg []byte) (*ssh.Signature, error) {
	a.counter.Add(1)
	return a.Agent.Sign(k, msg)
}
func (q *qaEndpoint) close() { q.tcp.Close(); q.pipe.Close() }
func qaRequire(err error) {
	if err != nil {
		panic("test precondition failed")
	}
}
func newQEndpoint() *qaEndpoint {
	q := &qaEndpoint{}
	_, hostPriv, e := ed25519.GenerateKey(rand.Reader)
	qaRequire(e)
	host, e := ssh.NewSignerFromKey(hostPriv)
	qaRequire(e)
	_, userPriv, e := ed25519.GenerateKey(rand.Reader)
	qaRequire(e)
	u, e := ssh.NewSignerFromKey(userPriv)
	qaRequire(e)
	ident := ssh.FingerprintSHA256(u.PublicKey())
	_, maintPriv, e := ed25519.GenerateKey(rand.Reader)
	qaRequire(e)
	maint, e := ssh.NewSignerFromKey(maintPriv)
	qaRequire(e)
	admin := ssh.FingerprintSHA256(maint.PublicKey())
	ring := qaAgent{agent.NewKeyring(), &q.signed}
	qaRequire(ring.Add(agent.AddedKey{PrivateKey: userPriv}))
	qaRequire(ring.Add(agent.AddedKey{PrivateKey: maintPriv}))
	tok, e := windows.OpenCurrentProcessToken()
	qaRequire(e)
	defer tok.Close()
	sid, e := tok.GetTokenUser()
	qaRequire(e)
	localAgentPipe = "\\\\.\\pipe\\yv-recovery-" + randomID()
	q.pipe, e = winio.ListenPipe(localAgentPipe, &winio.PipeConfig{SecurityDescriptor: "D:P(A;;GA;;;" + sid.User.Sid.String() + ")"})
	qaRequire(e)
	go func() {
		for {
			c, e := q.pipe.Accept()
			if e != nil {
				return
			}
			go func(c net.Conn) { defer c.Close(); _ = agent.ServeAgent(ring, c) }(c)
		}
	}()
	q.tcp, e = net.Listen("tcp4", "127.0.0.1:0")
	qaRequire(e)
	q.h = saved{Profile: Profile{Name: "QAMonitor77016", Address: "127.0.0.1", Port: q.tcp.Addr().(*net.TCPAddr).Port, User: "audit", Identity: ident, Admin: "maint", AdminKey: admin}, Pin: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(host.PublicKey())))}
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(m ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		if q.fault.Load() == 2 {
			q.rejects.Add(1)
			return nil, denied
		}
		if m.User() == "maint" && ssh.FingerprintSHA256(k) == admin {
			return &ssh.Permissions{}, nil
		}
		if m.User() != "audit" || ssh.FingerprintSHA256(k) != ident {
			q.unknown.Add(1)
			return nil, denied
		}
		return &ssh.Permissions{}, nil
	}}
	cfg.AddHostKey(host)
	_, otherKey, errOther := ed25519.GenerateKey(rand.Reader)
	qaRequire(errOther)
	otherSigner, errOther := ssh.NewSignerFromKey(otherKey)
	qaRequire(errOther)
	rotated := &ssh.ServerConfig{PublicKeyCallback: cfg.PublicKeyCallback}
	rotated.AddHostKey(otherSigner)
	go func() {
		for {
			c, e := q.tcp.Accept()
			if e != nil {
				return
			}
			q.sessions.Add(1)
			if q.fault.Load() == 1 {
				go q.serve(c, rotated)
			} else {
				go q.serve(c, cfg)
			}
		}
	}()
	return q
}
func (q *qaEndpoint) serve(c net.Conn, cfg *ssh.ServerConfig) {
	defer c.Close()
	s, ch, req, e := ssh.NewServerConn(c, cfg)
	if e != nil {
		return
	}
	defer s.Close()
	go ssh.DiscardRequests(req)
	for next := range ch {
		if next.ChannelType() != "session" {
			q.other.Add(1)
			next.Reject(ssh.Prohibited, "local only")
			continue
		}
		v, requests, e := next.Accept()
		if e != nil {
			return
		}
		go func() {
			defer v.Close()
			for r := range requests {
				if r.Type == "auth-agent-req@openssh.com" {
					q.forward.Add(1)
				}
				if s.User() == "maint" && (r.Type == "pty-req" || r.Type == "shell") {
					r.Reply(true, nil)
					if r.Type == "shell" {
						fmt.Fprintln(v, "Host key verification failed.")
						if q.fault.Load() == 7 {
							v.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
							return
						}
						go func() {
							var buf [128]byte
							n, _ := v.Read(buf[:])
							if strings.Contains(string(buf[:n]), "x") {
								q.input.Store(true)
							}
						}()
					}
					continue
				}
				if r.Type != "exec" {
					r.Reply(false, nil)
					continue
				}
				var data struct{ Line string }
				if ssh.Unmarshal(r.Payload, &data) != nil {
					r.Reply(false, nil)
					return
				}
				r.Reply(true, nil)
				fixed := strings.TrimSpace(strings.ReplaceAll(data.Line, "\r", ""))
				switch {
				case fixed == monitor:
					q.streams.Add(1)
					boot := "a"
					if q.fault.Load() == 3 {
						boot = "b"
					}
					if q.fault.Load() == 4 {
						v.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{77}))
						return
					}
					if q.fault.Load() == 5 {
						fmt.Fprintln(v, strings.Repeat("x", 8500))
						return
					}
					if q.fault.Load() == 6 {
						v.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
						return
					}
					for i := 0; ; i++ {
						_, e := fmt.Fprintf(v, "YV1 %s %d %d 4096 2048 400 150 %d %d %d Linux QASystem55177\n", strings.Repeat(boot, 36), 1000+i*10, 20+i*4, 31+i, 32+i, 80+3*i)
						if e != nil {
							return
						}
						time.Sleep(3 * time.Second)
					}
				case fixed == "export LC_ALL=C SYSTEMD_COLORS=0; "+queries["logs"]:
					q.logs.Add(1)
				case fixed == "export LC_ALL=C SYSTEMD_COLORS=0; "+strings.TrimSpace(watchCommand(WatchPlan{Containers: []string{strings.Repeat("f", 64)}})):
					q.docker.Add(1)
				case fixed == "export LC_ALL=C SYSTEMD_COLORS=0; "+strings.TrimSpace(strings.ReplaceAll(inspectionScript, "\r", "")):
					q.settings.Add(1)
				default:
					q.unexpected.Add(1)
				}
				v.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{1}))
				return
			}
		}()
	}
}
func (q *qaEndpoint) prepare(b *Backend, minutes int) string {
	p := defaults()
	p.Idle = minutes
	qaRequire(b.SavePreferences(p))
	id, e := b.Save(q.h.Profile)
	qaRequire(e)
	b.mu.Lock()
	b.data.Hosts[0].Pin = q.h.Pin
	if q.legacyRoot {
		// Simulate a pre-fix record. Never authorize root at the test endpoint.
		b.data.Hosts[0].Admin = "root"
		b.data.Hosts[0].ServiceAccess = "demo.service"
	}
	qaRequire(b.data.save(b.data.book))
	rev := b.historyRevision(id)
	b.mu.Unlock()
	qaRequire(b.ChangeHistory(id, rev, "policy", 1))
	qaRequire(b.Connect(id))
	return id
}
func (q *qaEndpoint) live(b *Backend, id string) (context.Context, context.Context, string) {
	for n := 0; n < 200; n++ {
		b.mu.Lock()
		v := b.tabs[id]
		if v != nil && v.Status == "在线" && len(v.Samples) > 0 {
			c, h, t := v.ctx, b.hist.ctx, v.Token
			b.mu.Unlock()
			return c, h, t
		}
		b.mu.Unlock()
		time.Sleep(50 * time.Millisecond)
	}
	panic("fixture unavailable")
}
