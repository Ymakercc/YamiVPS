package main

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strconv"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	sshclient "github.com/Ymakercc/YamiVPS/internal/ssh"
)

var tcpTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")
var unverifiedClient = errors.New("无法确认本机 SSH 进程，已关闭临时通道")

func (p Profile) endpoint() sshclient.Endpoint {
	return sshclient.Endpoint{Address: p.Address, Port: p.Port, SOCKS: p.SOCKS, ProxyPort: p.ProxyPort}
}
func (p Profile) sameRoute(other Profile) bool {
	return p.SOCKS == other.SOCKS && p.ProxyPort == other.ProxyPort
}
func (p Profile) routeName() string {
	if p.SOCKS {
		return "SOCKS5 · " + net.JoinHostPort(sshclient.Loopback, strconv.Itoa(p.ProxyPort))
	}
	return "直连"
}

// Match only an established IPv4 loopback pair and the PID of the process
// created for this channel. Discard the OS snapshot without logging it.
func ownsSocket(source, destination int, pid uint32) bool {
	if pid == 0 || source == destination {
		return false
	}
	n := uint32(16384)
	for tries := 0; tries < 4 && n >= 4 && n <= 8<<20; tries++ {
		buf := make([]byte, n)
		code, _, _ := tcpTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)), 0, windows.AF_INET, 5, 0)
		if code == uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
			continue
		}
		if code != 0 {
			return false
		}
		count := int(binary.LittleEndian.Uint32(buf))
		if count > (len(buf)-4)/24 {
			return false
		}
		for i := 0; i < count; i++ {
			row := buf[4+i*24 : 4+(i+1)*24]
			if binary.LittleEndian.Uint32(row) == 5 && binary.LittleEndian.Uint32(row[20:]) == pid &&
				binary.BigEndian.Uint32(row[4:]) == 0x7f000001 && binary.BigEndian.Uint32(row[12:]) == 0x7f000001 &&
				int(binary.BigEndian.Uint16(row[8:])) == source && int(binary.BigEndian.Uint16(row[16:])) == destination {
				return true
			}
		}
		return false
	}
	return false
}

type localLink struct {
	listener       *net.TCPListener
	upstream       net.Conn
	ctx            context.Context
	stop           context.CancelFunc
	failed         atomic.Bool
	upstreamClosed atomic.Bool
}

func newLink(ctx context.Context, p Profile) (*localLink, error) {
	if !p.SOCKS {
		return nil, sshclient.ErrInvalidRoute
	}
	setup, end := context.WithTimeout(ctx, policy(ctx).timeout())
	defer end()
	server, e := sshclient.Dial(setup, p.endpoint())
	if e != nil {
		return nil, e
	}
	listener, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		server.Close()
		return nil, sshclient.ErrRoute
	}
	child, stop := context.WithCancel(ctx)
	l := &localLink{listener: listener, upstream: server, ctx: child, stop: stop}
	context.AfterFunc(child, func() { listener.Close(); server.Close() })
	return l, nil
}
func (l *localLink) serve(pid uint32) {
	defer l.stop()
	if l.listener.SetDeadline(time.Now().Add(policy(l.ctx).timeout())) != nil {
		l.failed.Store(true)
		return
	}
	for {
		conn, e := l.listener.AcceptTCP()
		if e != nil {
			l.failed.Store(l.ctx.Err() == nil)
			return
		}
		if !ownsSocket(conn.RemoteAddr().(*net.TCPAddr).Port, conn.LocalAddr().(*net.TCPAddr).Port, pid) {
			conn.Close()
			continue
		}
		l.listener.Close()
		defer conn.Close()
		cancel := context.AfterFunc(l.ctx, func() { conn.Close() })
		defer cancel()
		go func() { _, _ = io.Copy(l.upstream, conn); l.stop() }()
		_, readErr := io.Copy(conn, l.upstream)
		// A closed upstream looks like a clean loopback EOF to OpenSSH.
		// Record the transport fact before shutting down the local socket.
		if l.ctx.Err() == nil && (readErr == nil || errors.Is(readErr, windows.WSAECONNRESET)) {
			l.upstreamClosed.Store(true)
		}
		return
	}
}
func (c *channel) attach(pid uint32) {
	if c.link != nil {
		go c.link.serve(pid)
	}
}
func (c *channel) start() error {
	if e := c.cmd.Start(); e != nil {
		return e
	}
	c.attach(uint32(c.cmd.Process.Pid))
	return nil
}
func (c *channel) run() error {
	if e := c.start(); e != nil {
		return e
	}
	return c.cmd.Wait()
}
