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

	"golang.org/x/net/proxy"
	"golang.org/x/sys/windows"
)

const localIP = "127.0.0.1"

var (
	proxyOffline     = errors.New("本机 SOCKS5 端口暂时不可用")
	badRoute         = errors.New("请选择直连或本机 SOCKS5，并填写 1 到 65535 之间的代理端口")
	routeDown        = errors.New("本机 SOCKS5 未能连接目标，请检查代理端口、免认证设置及目标地址。未回退直连")
	unverifiedClient = errors.New("无法确认本机 SSH 进程，已关闭临时通道")
	tcpTable         = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")
)

func (p Profile) validRoute() bool {
	if p.SOCKS {
		return p.ProxyPort > 0 && p.ProxyPort <= 65535
	}
	return p.ProxyPort == 0
}
func (p Profile) sameRoute(other Profile) bool {
	return p.SOCKS == other.SOCKS && p.ProxyPort == other.ProxyPort
}
func (p Profile) routeName() string {
	if p.SOCKS {
		return "SOCKS5 · " + net.JoinHostPort(localIP, strconv.Itoa(p.ProxyPort))
	}
	return "直连"
}

// With nil credentials x/net may still send CONNECT if a nonconforming
// proxy selects an unoffered method. Check the two reply bytes on the wire
// before the library can disclose the target. Accept fragmented replies.
type localDialer struct{}

func (d localDialer) Dial(network, address string) (net.Conn, error) {
	return d.DialContext(context.Background(), network, address)
}
func (localDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, _, e := net.SplitHostPort(address)
	if e != nil || network != "tcp4" || host != localIP {
		return nil, badRoute
	}
	c, e := (&net.Dialer{}).DialContext(ctx, network, address)
	if e != nil {
		// Only a failed loopback TCP dial can signal that the proxy is down.
		// An auth rejection, bad reply or CONNECT refusal must stay terminal.
		if errors.Is(e, windows.WSAECONNREFUSED) || errors.Is(e, windows.WSAETIMEDOUT) {
			return nil, proxyOffline
		}
		return nil, e
	}
	return &methodGuard{Conn: c}, nil
}

type methodGuard struct {
	net.Conn
	checked int
}

func (c *methodGuard) Read(p []byte) (int, error) {
	expected := [2]byte{5, 0}
	if c.checked == len(expected) {
		return c.Conn.Read(p)
	}
	n, e := c.Conn.Read(p[:min(len(p), len(expected)-c.checked)])
	for _, v := range p[:n] {
		if v != expected[c.checked] {
			return 0, routeDown
		}
		c.checked++
	}
	return n, e
}

func openTransport(ctx context.Context, p Profile) (net.Conn, error) {
	conn, err := dialTransport(ctx, p)
	if err == proxyOffline {
		return nil, routeDown
	}
	return conn, err
}

func dialTransport(ctx context.Context, p Profile) (net.Conn, error) {
	if !p.validRoute() {
		return nil, badRoute
	}
	addr := net.JoinHostPort(p.Address, strconv.Itoa(p.Port))
	if !p.SOCKS {
		c, e := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
		if e != nil {
			return nil, netErr
		}
		return c, nil
	}
	// SOCKS5 handles target DNS. Never consult an environment or SSH-config proxy.
	endpoint := net.JoinHostPort(localIP, strconv.Itoa(p.ProxyPort))
	d, e := proxy.SOCKS5("tcp4", endpoint, nil, localDialer{})
	if e != nil {
		return nil, routeDown
	}
	dialer, ok := d.(proxy.ContextDialer)
	if !ok {
		return nil, routeDown
	}
	c, e := dialer.DialContext(ctx, "tcp", addr)
	if e != nil {
		if errors.Is(e, proxyOffline) {
			return nil, proxyOffline
		}
		return nil, routeDown
	}
	return c, nil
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
		return nil, badRoute
	}
	setup, end := context.WithTimeout(ctx, policy(ctx).timeout())
	defer end()
	server, e := dialTransport(setup, p)
	if e != nil {
		return nil, e
	}
	listener, e := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		server.Close()
		return nil, routeDown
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
