package main

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	sshclient "github.com/Ymakercc/YamiVPS/internal/ssh"
)

// The lab endpoint accepts only one hard-coded name and the local fixture port.
// It never forwards a peer-supplied destination.
func fixtureSOCKS(t *testing.T, p *Profile) *atomic.Int32 {
	t.Helper()
	listener, e := net.Listen("tcp4", "127.0.0.1:0")
	check(t, e)
	t.Cleanup(func() { listener.Close() })
	p.SOCKS = true
	p.ProxyPort = listener.Addr().(*net.TCPAddr).Port
	p.Address = "isolated.test.invalid"
	port, name := p.Port, p.Address
	var hits atomic.Int32
	go func() {
		for {
			c, e := listener.Accept()
			if e != nil {
				return
			}
			go func() {
				defer c.Close()
				c.SetDeadline(time.Now().Add(10 * time.Second))
				var greeter [3]byte
				if _, e := io.ReadFull(c, greeter[:]); e != nil || greeter != [3]byte{5, 1, 0} {
					return
				}
				if _, e := c.Write([]byte{5, 0}); e != nil {
					return
				}
				var request [5]byte
				if _, e := io.ReadFull(c, request[:]); e != nil || request != [5]byte{5, 1, 0, 3, byte(len(name))} {
					return
				}
				body := make([]byte, len(name)+2)
				if _, e := io.ReadFull(c, body); e != nil || string(body[:len(name)]) != name || int(binary.BigEndian.Uint16(body[len(name):])) != port {
					return
				}
				d, e := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), time.Second)
				if e != nil {
					return
				}
				defer d.Close()
				hits.Add(1)
				if _, e = c.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 0}); e != nil {
					return
				}
				c.SetDeadline(time.Time{})
				go func() { _, _ = io.Copy(d, c); d.Close() }()
				_, _ = io.Copy(c, d)
			}()
		}
	}()
	return &hits
}
func TestRouteBoundaries(t *testing.T) {
	p := fixture()
	for _, n := range []int{-1, 0, 65536} {
		p.SOCKS = true
		p.ProxyPort = n
		if _, e := normalize(p); e != sshclient.ErrInvalidRoute {
			t.Fatal("proxy port accepted", n)
		}
	}
	p.SOCKS = false
	p.ProxyPort = 10808
	if _, e := normalize(p); e != sshclient.ErrInvalidRoute {
		t.Fatal("ambiguous direct option")
	}
	p = fixture()
	listener, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	check(t, e)
	defer listener.Close()
	p.Address = sshclient.Loopback
	p.Port = listener.Addr().(*net.TCPAddr).Port
	proxy, e := net.Listen("tcp4", "127.0.0.1:0")
	check(t, e)
	p.SOCKS = true
	p.ProxyPort = proxy.Addr().(*net.TCPAddr).Port
	proxy.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, e = sshclient.Open(ctx, p.endpoint()); e != sshclient.ErrRoute {
		t.Fatal("unexpected fallback", e)
	}
	listener.SetDeadline(time.Now().Add(100 * time.Millisecond))
	if c, e := listener.Accept(); e == nil {
		c.Close()
		t.Fatal("target contacted without proxy")
	}
}
func TestProxyRefusesAuthentication(t *testing.T) {
	proxy, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	check(t, e)
	defer proxy.Close()
	check(t, proxy.SetDeadline(time.Now().Add(3*time.Second)))
	done := make(chan bool, 1)
	go func() {
		c, e := proxy.Accept()
		if e != nil {
			done <- false
			return
		}
		defer c.Close()
		c.SetDeadline(time.Now().Add(2 * time.Second))
		var request [3]byte
		if _, e := io.ReadFull(c, request[:]); e != nil || request != [3]byte{5, 1, 0} {
			done <- false
			return
		}
		if _, e := c.Write([]byte{5, 2}); e != nil {
			done <- false
			return
		}
		n, e := c.Read(request[:])
		done <- n == 0 && e == io.EOF
	}()
	p := fixture()
	p.Address = "isolated.test.invalid"
	p.SOCKS = true
	p.ProxyPort = proxy.Addr().(*net.TCPAddr).Port
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if c, e := sshclient.Open(ctx, p.endpoint()); c != nil || e != sshclient.ErrRoute || !<-done {
		t.Fatal("proxy authentication not rejected immediately")
	}
}

func TestOnlySpawnedProcess(t *testing.T) {
	ln, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	check(t, e)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	a, b := net.Pipe()
	defer b.Close()
	link := &localLink{ctx: ctx, stop: cancel, upstream: a, listener: ln}
	context.AfterFunc(ctx, func() { ln.Close(); a.Close() })
	go link.serve(0xffffffff)
	foreign, e := net.Dial("tcp4", ln.Addr().String())
	check(t, e)
	defer foreign.Close()
	foreign.SetDeadline(time.Now().Add(time.Second))
	_, _ = foreign.Write([]byte("ignore"))
	var buf [10]byte
	if _, e = foreign.Read(buf[:]); e == nil || ctx.Err() != nil {
		t.Fatal("foreign client accepted")
	}
	b.SetReadDeadline(time.Now().Add(time.Millisecond * 100))
	if n, _ := b.Read(buf[:]); n != 0 {
		t.Fatal("leak")
	}
	cancel()
	// A fresh pair in this test must map to our PID and to no other.
	server, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	check(t, e)
	defer server.Close()
	client, e := net.Dial("tcp4", server.Addr().String())
	check(t, e)
	defer client.Close()
	c, e := server.Accept()
	check(t, e)
	defer c.Close()
	from, to := client.LocalAddr().(*net.TCPAddr).Port, server.Addr().(*net.TCPAddr).Port
	if !ownsSocket(from, to, uint32(os.Getpid())) || ownsSocket(from, to, 0xffffffff) {
		t.Fatal("ownership mismatch")
	}
}

func TestVerifiedPreflight(t *testing.T) {
	if os.Getenv("YAMI_VERIFY_ROUTE") != "1" {
		t.Skip("explicitly opt in with a previously pinned host")
	}
	addr, expected := os.Getenv("YAMI_ROUTE_ADDRESS"), os.Getenv("YAMI_ROUTE_PIN")
	port, e := strconv.Atoi(os.Getenv("YAMI_ROUTE_PORT"))
	check(t, e)
	local, e := strconv.Atoi(os.Getenv("YAMI_ROUTE_LOCAL"))
	check(t, e)
	if addr == "" || fingerprint(expected) == "" {
		t.Fatal("known host required")
	}
	b, _ := testBackend(t)
	p := Profile{Name: "check", Address: addr, Port: port, SOCKS: true, ProxyPort: local}
	result, e := b.Preflight(p)
	check(t, e)
	if result.Fingerprint == "" {
		for _, row := range result.Checks {
			if row.Label == "网络路径" {
				t.Fatal(row.Detail)
			}
		}
		t.Fatal("no key received")
	}
	if result.Fingerprint != fingerprint(expected) || len(b.State().Hosts) != 0 {
		t.Fatal("pin mismatch or unexpected persistence")
	}
	t.Log("ED25519 confirmed over SOCKS5 before authentication, no saved profile")
}
func TestRouteChange(t *testing.T) {
	b, _ := testBackend(t)
	p := fixture()
	id, e := b.Save(p)
	check(t, e)
	p.ID = id
	before := binding(b.data.Hosts[0])
	p.SOCKS = true
	p.ProxyPort = 10808
	_, e = b.Save(p)
	check(t, e)
	if binding(b.data.Hosts[0]) == before {
		t.Fatal("stale binding")
	}
	key, e := b.BackupConfig()
	check(t, e)
	check(t, b.RestoreConfig(key))
	if !b.State().Hosts[0].sameRoute(p) {
		t.Fatal("route lost on restore")
	}
}
