package main

import (
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Ymakercc/YamiVPS/internal/security"
	route "github.com/Ymakercc/YamiVPS/internal/ssh"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

var (
	errFocus       = errors.New("请将 YamiVPS 保持在前台，再点击主机连接。")
	errAgentSign   = errors.New("本机 SSH Agent 未完成指定密钥签名，请检查密钥是否可用。未尝试其他密钥。")
	errNoPublicKey = errors.New("服务器未提供公钥登录方式。请核对账户和服务器登录策略。")
	errBeforeSign  = errors.New("尚未收到服务器的签名请求，连接已结束。请核对用户名、指定公钥和网络。")
	errAfterSign   = errors.New("本机签名已完成，服务器未确认登录成功。请核对账户权限、认证要求和网络。")
	errLogin       = errors.New("无法用所选方式完成认证。请核对账户、凭据和服务器策略，未尝试其他方式")
	errUID         = errors.New("远端账户或 UID 与所选身份不符，已断开")
	errInput       = errors.New("原生输入已取消、超时或不可用")
	errRead        = errors.New("无法读取该项，请检查系统工具与账户权限")
)

type loginHooks struct {
	detectSudo    func()
	authorizeSign func() bool
	setUID        func(string)
	password      func(context.Context, ManagedProfile) ([]byte, error)
	signer        func(context.Context, string) (ssh.Signer, func(), error)
}

// Only one selected key on the authenticated Windows system pipe. The pipe
// exists for the handshake only. No agent forwarding or persistent signer.
func managementKey(ctx context.Context, want string) (ssh.Signer, func(), error) {
	pipe, err := security.OpenAgent(ctx)
	if err != nil {
		return nil, nil, security.ErrAgent
	}
	stop := context.AfterFunc(ctx, func() { pipe.Close() })
	closeKey := func() { stop(); pipe.Close() }
	return selectManagementSigner(ctx, pipe, want, closeKey)
}

func selectManagementSigner(ctx context.Context, pipe net.Conn, want string, closeKey func()) (ssh.Signer, func(), error) {
	keys, err := agent.NewClient(pipe).Signers()
	if err == nil && ctx.Err() == nil {
		for _, key := range keys {
			if ssh.FingerprintSHA256(key.PublicKey()) == want && slices.Contains([]string{ssh.KeyAlgoED25519, ssh.KeyAlgoRSA, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521}, key.PublicKey().Type()) {
				algo, ok := key.(ssh.AlgorithmSigner)
				if !ok {
					break
				}
				// The Agent client's reader is already running. Reset its list deadline
				// before handing the public key to SSH or the reader can exit while
				// waiting for SSH_MSG_USERAUTH_PK_OK. The outer SSH deadline stays fixed.
				if pipe.SetDeadline(time.Now().Add(15*time.Second)) != nil {
					closeKey()
					return nil, nil, security.ErrAgent
				}
				return &pipeSigner{AlgorithmSigner: algo, deadline: pipe.SetDeadline}, closeKey, nil
			}
		}
	}
	closeKey()
	return nil, nil, security.ErrKey
}

// Keep the original verified pipe. The server can spend several seconds
// deciding whether to accept a key. Bound local signing independently of the
// earlier list operation, without extending the SSH handshake or retrying it.
type pipeSigner struct {
	ssh.AlgorithmSigner
	deadline func(time.Time) error
}

func (p *pipeSigner) SignWithAlgorithm(r io.Reader, data []byte, algo string) (*ssh.Signature, error) {
	if err := p.deadline(time.Now().Add(3 * time.Second)); err != nil {
		return nil, errAgentSign
	}
	return p.AlgorithmSigner.SignWithAlgorithm(r, data, algo)
}

type singleSigner struct {
	focusLost atomic.Bool
	authorize func() bool
	ssh.Signer
	ctx          context.Context
	used, signed atomic.Bool
}

func (s *singleSigner) Sign(r io.Reader, data []byte) (*ssh.Signature, error) {
	return s.SignWithAlgorithm(r, data, s.PublicKey().Type())
}
func (s *singleSigner) SignWithAlgorithm(r io.Reader, data []byte, algo string) (*ssh.Signature, error) {
	if s.ctx.Err() != nil || !slices.Contains(ssh.SupportedAlgorithms().PublicKeyAuths, algo) || !s.used.CompareAndSwap(false, true) {
		return nil, errLogin
	}
	if s.authorize != nil && !s.authorize() {
		s.focusLost.Store(true)
		return nil, errFocus
	}
	var sig *ssh.Signature
	var err error
	if a, ok := s.Signer.(ssh.AlgorithmSigner); ok {
		sig, err = a.SignWithAlgorithm(r, data, algo)
	} else if algo == s.PublicKey().Type() {
		sig, err = s.Signer.Sign(r, data)
	}
	if err != nil || sig == nil || sig.Format != algo || s.PublicKey().Verify(data, sig) != nil || s.ctx.Err() != nil {
		return nil, errLogin
	}
	s.signed.Store(true)
	return sig, nil
}

const uidCommand = "PATH=/usr/bin:/bin; export PATH; id -u && id -un && if [ -x /usr/bin/sudo ] && [ -x /usr/bin/python3 ]; then echo YAMI_SUDO_AVAILABLE; fi"

func matchingIdentity(user, raw string) bool {
	parts := strings.Split(raw, "\n")
	if len(parts) != 3 || parts[2] != "" || parts[1] != user {
		return false
	}
	uid, e := strconv.ParseUint(parts[0], 10, 32)
	return e == nil && strconv.FormatUint(uid, 10) == parts[0] && (uid == 0) == (user == "root")
}

// Context cancellation also gates the actual network write. A completed
// write cannot be recalled. Do not wait for AfterFunc to run before refusing
// further packets from an already cancelled operation.
type managedSocket struct {
	net.Conn
	ctx context.Context
}

func (c managedSocket) Write(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.Conn.Write(p)
}

// The context owns the TCP socket throughout its lifetime, including when
// a channel request hangs. Nothing here retries authentication.
func managedLogin(ctx context.Context, h ManagedProfile, pin string, hooks loginHooks, conflict func()) (*ssh.Client, error) {
	if ctx.Err() != nil || !h.valid() || fingerprint(pin) == "" {
		return nil, stale
	}
	dial, end := context.WithTimeout(ctx, 10*time.Second)
	c, e := route.Open(dial, h.target().endpoint())
	end()
	if e != nil {
		return nil, e
	}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	live := false
	defer func() {
		if !live {
			stop()
			c.Close()
		}
	}()
	if c.SetDeadline(time.Now().Add(15*time.Second)) != nil {
		return nil, route.ErrNetwork
	}
	var pinned, changed, asked, provided atomic.Bool
	var signer *singleSigner
	var closeKey func()
	defer func() {
		if closeKey != nil {
			closeKey()
		}
	}()
	target := net.JoinHostPort(h.Address, strconv.Itoa(h.Port))
	algorithms := ssh.SupportedAlgorithms()
	failure := errLogin
	config := &ssh.ClientConfig{User: h.User, Config: ssh.Config{Ciphers: algorithms.Ciphers, KeyExchanges: algorithms.KeyExchanges, MACs: algorithms.MACs},
		HostKeyAlgorithms: []string{ssh.KeyAlgoED25519},
		HostKeyCallback: func(name string, _ net.Addr, k ssh.PublicKey) error {
			if name != target || k.Type() != ssh.KeyAlgoED25519 || strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))) != pin {
				if changed.CompareAndSwap(false, true) {
					conflict()
				}
				return route.ErrHost
			}
			pinned.Store(true)
			return ctx.Err()
		},
		AuthCallback: func(a *ssh.ClientAuthContext) (ssh.AuthMethod, error) {
			if !pinned.Load() || changed.Load() || ctx.Err() != nil || len(a.PartialSuccessMethods) != 0 || !asked.CompareAndSwap(false, true) {
				return nil, errLogin
			}
			if h.Method == "agent" {
				if !slices.Contains(a.AllowedMethods, "publickey") {
					failure = errNoPublicKey
					return nil, failure
				}
				key, cleanup, err := hooks.signer(ctx, h.Identity)
				if err != nil {
					failure = security.ErrKey
					if errors.Is(err, security.ErrAgent) {
						failure = security.ErrAgent
					}
					return nil, failure
				}
				closeKey = cleanup
				if ssh.FingerprintSHA256(key.PublicKey()) != h.Identity || ctx.Err() != nil {
					failure = security.ErrKey
					return nil, failure
				}
				signer = &singleSigner{Signer: key, ctx: ctx, authorize: hooks.authorizeSign}
				return ssh.PublicKeys(signer), nil
			}
			if !slices.Contains(a.AllowedMethods, "password") {
				return nil, errLogin
			}
			var once atomic.Bool
			return ssh.PasswordCallback(func() (string, error) {
				if !once.CompareAndSwap(false, true) || ctx.Err() != nil || changed.Load() {
					return "", errLogin
				}
				if c.SetDeadline(time.Now().Add(85*time.Second)) != nil {
					return "", errLogin
				}
				prompt, done := context.WithTimeout(ctx, 75*time.Second)
				defer done()
				secret, err := hooks.password(prompt, h)
				defer clear(secret)
				if err != nil || len(secret) == 0 || len(secret) > 1024 || prompt.Err() != nil || changed.Load() {
					failure = errInput
					return "", failure
				}
				if c.SetDeadline(time.Now().Add(12*time.Second)) != nil || ctx.Err() != nil {
					return "", errLogin
				}
				provided.Store(true)
				// x/crypto requires a string. Its internal copies cannot be reliably erased.
				return string(secret), nil
			}), nil
		}}
	raw, ch, req, e := ssh.NewClientConn(managedSocket{c, ctx}, target, config)
	if changed.Load() {
		return nil, route.ErrHost
	}
	if e != nil {
		if ctx.Err() != nil {
			return nil, stale
		}
		if !pinned.Load() {
			return nil, keyExchangeErr
		}
		if signer != nil {
			switch {
			case signer.focusLost.Load():
				return nil, errFocus
			case signer.signed.Load():
				return nil, errAfterSign
			case signer.used.Load():
				return nil, errAgentSign
			default:
				return nil, errBeforeSign
			}
		}
		return nil, failure
	}
	if ctx.Err() != nil || !asked.Load() || (!provided.Load() && (signer == nil || !signer.signed.Load())) {
		return nil, errLogin
	}
	client := ssh.NewClient(raw, ch, req)
	if c.SetDeadline(time.Now().Add(8*time.Second)) != nil {
		return nil, route.ErrNetwork
	}
	out, e := readCommand(client, uidCommand, 64)
	identity, available := strings.CutSuffix(out, "YAMI_SUDO_AVAILABLE\n")
	if e != nil || !matchingIdentity(h.User, identity) || ctx.Err() != nil {
		return nil, errUID
	}
	if available && hooks.detectSudo != nil {
		hooks.detectSudo()
	}
	if hooks.setUID != nil {
		hooks.setUID(strings.Split(out, "\n")[0])
	}
	if c.SetDeadline(time.Time{}) != nil {
		return nil, route.ErrNetwork
	}
	live = true
	return client, nil
}

// Private, fixed callers only. No command string comes from the bridge.
func readCommand(c *ssh.Client, cmd string, limit int) (string, error) {
	return readWithin(context.Background(), c, cmd, limit)
}

// Cancelling closes this one channel and leaves the connection alone.
func readWithin(ctx context.Context, c *ssh.Client, cmd string, limit int) (string, error) {
	s, e := c.NewSession()
	if e != nil {
		return "", errRead
	}
	defer s.Close()
	stop := context.AfterFunc(ctx, func() { s.Close() })
	defer stop()
	stream, e := s.StdoutPipe()
	if e != nil || s.Start(cmd) != nil {
		return "", errRead
	}
	buf, e := io.ReadAll(io.LimitReader(stream, int64(limit+1)))
	if e != nil || len(buf) > limit || s.Wait() != nil {
		return "", errRead
	}
	return string(buf), nil
}
