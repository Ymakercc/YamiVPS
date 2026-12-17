package ssh

import (
	"context"
	"errors"
	"net"
	"strconv"

	"golang.org/x/net/proxy"
	"golang.org/x/sys/windows"
)

const Loopback = "127.0.0.1"

var (
	ErrProxyOffline = errors.New("本机 SOCKS5 端口暂时不可用")
	ErrInvalidRoute = errors.New("请选择直连或本机 SOCKS5，并填写 1 到 65535 之间的代理端口")
	ErrRoute        = errors.New("本机 SOCKS5 未能连接目标，请检查代理端口、免认证设置及目标地址。未回退直连")
)

// Endpoint is a value snapshot. The proxy address itself is always loopback.
type Endpoint struct {
	Address   string
	Port      int
	SOCKS     bool
	ProxyPort int
}

func (p Endpoint) Valid() bool {
	if p.SOCKS {
		return p.ProxyPort > 0 && p.ProxyPort <= 65535
	}
	return p.ProxyPort == 0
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
	if e != nil || network != "tcp4" || host != Loopback {
		return nil, ErrInvalidRoute
	}
	c, e := (&net.Dialer{}).DialContext(ctx, network, address)
	if e != nil {
		// Only a failed loopback TCP dial can signal that the proxy is down.
		// An auth rejection, bad reply or CONNECT refusal must stay terminal.
		if errors.Is(e, windows.WSAECONNREFUSED) || errors.Is(e, windows.WSAETIMEDOUT) {
			return nil, ErrProxyOffline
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
			return 0, ErrRoute
		}
		c.checked++
	}
	return n, e
}

func Open(ctx context.Context, p Endpoint) (net.Conn, error) {
	conn, err := Dial(ctx, p)
	if err == ErrProxyOffline {
		return nil, ErrRoute
	}
	return conn, err
}

func Dial(ctx context.Context, p Endpoint) (net.Conn, error) {
	if !p.Valid() {
		return nil, ErrInvalidRoute
	}
	addr := net.JoinHostPort(p.Address, strconv.Itoa(p.Port))
	if !p.SOCKS {
		c, e := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
		if e != nil {
			return nil, ErrNetwork
		}
		return c, nil
	}
	// SOCKS5 handles target DNS. Never consult an environment or SSH-config proxy.
	endpoint := net.JoinHostPort(Loopback, strconv.Itoa(p.ProxyPort))
	d, e := proxy.SOCKS5("tcp4", endpoint, nil, localDialer{})
	if e != nil {
		return nil, ErrRoute
	}
	dialer, ok := d.(proxy.ContextDialer)
	if !ok {
		return nil, ErrRoute
	}
	c, e := dialer.DialContext(ctx, "tcp", addr)
	if e != nil {
		if errors.Is(e, ErrProxyOffline) {
			return nil, ErrProxyOffline
		}
		return nil, ErrRoute
	}
	return c, nil
}
