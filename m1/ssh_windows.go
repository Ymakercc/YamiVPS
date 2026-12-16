package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/sys/windows"
)

var (
	noAgent  = errors.New("无法访问 Windows SSH Agent。请检查服务和已加载的公钥，客户端不会自动启用服务")
	noKey    = errors.New("指定公钥未在系统代理中就绪，请检查密钥指纹")
	changed  = errors.New("主机指纹异常，已停止连接。请通过服务商控制台独立核对")
	netErr   = errors.New("网络暂时不可用")
	authErr  = errors.New("公钥认证失败，已停止重连")
	SSHError = errors.New("SSH 通道异常，已停止自动尝试")
)

const systemPipe = "\\\\.\\pipe\\openssh-ssh-agent"

var localAgentPipe = systemPipe

func systemAgent() ([]ssh.PublicKey, error) {
	var pipe net.Conn
	var e error
	if localAgentPipe == systemPipe {
		pipe, e = trustedAgent(context.Background())
		if e != nil {
			return nil, e
		}
	} else {
		// The isolated SSH lab supplies its own ephemeral agent for reads.
		timeout := 2 * time.Second
		pipe, e = winio.DialPipe(localAgentPipe, &timeout)
		if e != nil {
			return nil, noAgent
		}
	}
	defer pipe.Close()
	_ = pipe.SetDeadline(time.Now().Add(2 * time.Second))
	list, e := agent.NewClient(pipe).List()
	if e != nil {
		return nil, noAgent
	}
	var out []ssh.PublicKey
	for _, k := range list {
		if len(k.Blob) > 16384 {
			continue
		}
		pk, e := ssh.ParsePublicKey(k.Blob)
		if e == nil && (pk.Type() == ssh.KeyAlgoED25519 || pk.Type() == ssh.KeyAlgoRSA || strings.HasPrefix(pk.Type(), "ecdsa-sha2-")) {
			out = append(out, pk)
		}
	}
	return out, nil
}
func (b *Backend) Keys() ([]string, error) {
	b.mu.Lock()
	if !b.alive() {
		b.mu.Unlock()
		return nil, locked
	}
	epoch := b.epoch
	b.mu.Unlock()
	list, e := systemAgent()
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() || epoch != b.epoch {
		return nil, stale
	}
	result := []string{}
	for _, key := range list {
		result = append(result, ssh.FingerprintSHA256(key))
	}
	return result, e
}
func nativeCommand(ctx context.Context, exe string, args ...string) (*exec.Cmd, error) {
	sys, e := windows.GetSystemDirectory()
	if e != nil {
		return nil, SSHError
	}
	cmd := exec.CommandContext(ctx, filepath.Join(sys, "OpenSSH", exe+".exe"), args...)
	cmd.Dir = sys
	cmd.Env = []string{"SSH_ASKPASS_REQUIRE=never", "TERM=xterm-256color"}
	for _, n := range []string{"SystemRoot", "SystemDrive", "ProgramData", "USERPROFILE", "LOCALAPPDATA", "TEMP", "TMP", "USERNAME", "WINDIR", "HOMEDRIVE", "HOMEPATH"} {
		cmd.Env = append(cmd.Env, n+"="+os.Getenv(n))
	}
	if localAgentPipe != systemPipe {
		cmd.Env = append(cmd.Env, "SSH_AUTH_SOCK="+localAgentPipe)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	cmd.WaitDelay = 2 * time.Second
	return cmd, nil
}

type limited struct {
	buf       bytes.Buffer
	n         int
	truncated bool
}

func (w *limited) Write(p []byte) (int, error) {
	space := w.n - w.buf.Len()
	if len(p) > space {
		w.truncated = true
	}
	if space > 0 {
		w.buf.Write(p[:min(len(p), space)])
	}
	return len(p), nil
}
func candidate(ctx context.Context, h saved) (string, error) {
	ctx, end := context.WithTimeout(ctx, policy(ctx).timeout())
	defer end()
	addr := net.JoinHostPort(h.Address, strconv.Itoa(h.Port))
	conn, err := openTransport(ctx, h.Profile)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if conn.SetDeadline(deadline) != nil {
		return "", netErr
	}
	// End key exchange before user authentication. Only the pinned OpenSSH channel can sign.
	stopHere := errors.New("host key only")
	var pin string
	config := &ssh.ClientConfig{HostKeyAlgorithms: []string{ssh.KeyAlgoED25519},
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if key.Type() != ssh.KeyAlgoED25519 {
				return changed
			}
			pin = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
			return stopHere
		}}
	client, _, _, err := ssh.NewClientConn(conn, addr, config)
	if client != nil {
		_ = client.Close()
	}
	if !errors.Is(err, stopHere) || pin == "" || ctx.Err() != nil {
		return "", keyExchangeErr
	}
	return pin, nil
}

// A second profile for the same endpoint cannot override an earlier pin.
func (b *Backend) conflictingHost(p Profile, key string) (saved, bool) {
	for _, old := range b.data.Hosts {
		if old.Address == p.Address && old.Port == p.Port && old.Pin != "" && old.Pin != key {
			return old, true
		}
	}
	return saved{}, false
}
func (b *Backend) inspect(id string, confirm string) (string, error) {
	b.mu.Lock()
	if !b.alive() {
		b.mu.Unlock()
		return "", locked
	}
	i := b.index(id)
	if i < 0 {
		b.mu.Unlock()
		return "", stale
	}
	h := b.data.Hosts[i]
	ctx := configured(b.ctx, b.data.Settings)
	epoch := b.epoch
	b.mu.Unlock()
	key, e := candidate(ctx, h)
	if e == nil && confirm != "" && fingerprint(key) == confirm {
		consent, cancel := context.WithTimeout(ctx, 80*time.Second)
		if !b.verify(consent) || consent.Err() != nil {
			e = denied
		}
		cancel()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() || epoch != b.epoch || b.index(id) != i || b.data.Hosts[i] != h {
		return "", stale
	}
	if e != nil {
		return "", e
	}
	fp := fingerprint(key)
	if prior, conflict := b.conflictingHost(h.Profile, key); conflict {
		b.quarantine(prior)
		_ = b.audit(prior.ID, "主机指纹变化", "阻断")
		return "", changed
	}
	if confirm == "" {
		return fp, nil
	}
	if confirm != fp || fp == "" {
		return "", changed
	}
	rotate := b.data.Hosts[i].Pin != key
	if rotate {
		b.forgetSeries(id)
		b.syncSeries()
		delete(b.data.Inspections, id)
		b.forgetAlerts(id)
	}
	b.data.Hosts[i].Pin = key
	delete(b.isolated, id)
	err := b.audit(id, "首次核对", "已保存指纹")
	if err == nil && rotate && b.data.Performance.Days > 0 {
		b.startHistory()
	}
	return fp, err
}
func (b *Backend) Inspect(id string) (string, error) { return b.inspect(id, "") }
func (b *Backend) Trust(id, typed string) error {
	if !keyPattern.MatchString(typed) {
		return changed
	}
	fp, e := b.inspect(id, typed)
	if e != nil {
		return e
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return locked
	}
	i := b.index(id)
	if i < 0 || typed != fp || fingerprint(b.data.Hosts[i].Pin) != fp {
		return changed
	}
	return nil
}
func (b *Backend) quarantine(h saved) {
	if b.isolated == nil {
		b.isolated = make(map[string]bool)
	}
	for _, other := range b.data.Hosts {
		if other.Address == h.Address && other.Port == h.Port {
			b.isolated[other.ID] = true
		}
	}
	for id, t := range b.tabs {
		if t.Address == h.Address && t.Port == h.Port {
			b.drop(id)
		}
	}
}

type channel struct {
	link *localLink
	cmd  *exec.Cmd
	dir  string
	diag *limited
}

func (c *channel) cleanup() {
	if c.link != nil {
		c.link.stop()
	}
	os.RemoveAll(c.dir)
}
func (c *channel) failure() error {
	if c.link != nil && c.link.failed.Load() {
		return unverifiedClient
	}
	msg := strings.ToLower(c.diag.buf.String())
	for _, s := range []string{"host key verification failed", "remote host identification", "host key has changed", "no matching host key"} {
		if strings.Contains(msg, s) {
			return changed
		}
	}
	if strings.Contains(msg, "permission denied") || strings.Contains(msg, "signing failed") {
		if c.cmd != nil && c.cmd.ProcessState != nil {
			return permissionFailure(c.cmd.ProcessState.ExitCode())
		}
		return authErr
	}
	for _, s := range []string{"connection timed out", "connection reset", "connection refused", "network is unreachable", "broken pipe", "connection timed out during banner exchange", "no route to host", "connection closed by ", "not responding"} {
		if strings.Contains(msg, s) {
			return netErr
		}
	}
	return SSHError
}
func newChannel(ctx context.Context, h saved, mode, query string, keys []ssh.PublicKey) (*channel, error) {
	p, e := normalize(h.Profile)
	if e != nil || p != h.Profile || fingerprint(h.Pin) == "" || strings.ContainsAny(h.Pin, "\r\n") {
		return nil, changed
	}
	user, want := h.User, h.Identity
	if mode == "sftp" && h.FilesUser != "" {
		user, want = h.FilesUser, h.FilesKey
	}
	if mode == "pty" || mode == "manage" || mode == "writefiles" {
		user, want = h.Admin, h.AdminKey
		if user == "" {
			return nil, denied
		}
	}
	var pub []byte
	for _, k := range keys {
		if ssh.FingerprintSHA256(k) == want {
			pub = ssh.MarshalAuthorizedKey(k)
			break
		}
	}
	if len(pub) == 0 {
		return nil, noKey
	}
	dir, e := os.MkdirTemp("", "YamiVPS-session-")
	if e != nil {
		return nil, SSHError
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(dir)
		}
	}()
	file := filepath.Join(dir, "identity.pub")
	trust := filepath.Join(dir, "known_hosts")
	alias := "yv-" + h.ID
	if os.WriteFile(file, pub, 0600) != nil || os.WriteFile(trust, []byte(alias+" "+h.Pin+"\n"), 0600) != nil {
		return nil, SSHError
	}
	address, port := h.Address, h.Port
	var link *localLink
	if h.SOCKS {
		link, e = newLink(ctx, p)
		if e != nil {
			return nil, e
		}
		defer func() {
			if !ok {
				link.stop()
			}
		}()
		address = localIP
		port = link.listener.Addr().(*net.TCPAddr).Port
	}
	args := []string{"-F", "none", "-p", strconv.Itoa(port), "-l", user, "-i", file}
	for _, x := range []string{"HostKeyAlias=" + alias, "HostKeyAlgorithms=ssh-ed25519", "CheckHostIP=no", "BatchMode=yes", "IdentitiesOnly=yes", "PreferredAuthentications=publickey", "PasswordAuthentication=no", "KbdInteractiveAuthentication=no", "StrictHostKeyChecking=yes", "UpdateHostKeys=no", "GlobalKnownHostsFile=none", "UserKnownHostsFile=\"" + strings.ReplaceAll(filepath.ToSlash(trust), "%", "%%") + "\"", "ForwardAgent=no", "ClearAllForwardings=yes", "ForwardX11=no", "PermitLocalCommand=no", "ConnectTimeout=" + strconv.Itoa(policy(ctx).Timeout), "ServerAliveInterval=" + strconv.Itoa(policy(ctx).Heartbeat), "ServerAliveCountMax=3", "EscapeChar=none"} {
		args = append(args, "-o", x)
	}
	switch mode {
	case "pty":
		args = append(args, "-tt", address)
	case "sftp", "writefiles":
		args = append(args, "-T", "-s", address, "sftp")
	case "query", "manage":
		args = append(args, "-T", address, query)
	default:
		return nil, SSHError
	}
	cmd, e := nativeCommand(ctx, "ssh", args...)
	if e != nil {
		return nil, e
	}
	diag := &limited{n: 8192}
	cmd.Stderr = diag
	ok = true
	return &channel{cmd: cmd, dir: dir, diag: diag, link: link}, nil
}
func dial(ctx context.Context, h saved, mode, query string) (*channel, error) {
	keys, e := systemAgent()
	if e != nil {
		return nil, e
	}
	if ctx.Err() != nil {
		return nil, stale
	}
	return newChannel(ctx, h, mode, query, keys)
}
