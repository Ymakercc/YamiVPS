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
	"golang.org/x/sys/windows"

	"github.com/Ymakercc/YamiVPS/internal/security"
	sshclient "github.com/Ymakercc/YamiVPS/internal/ssh"
)

var localAgentPipe = security.SystemPipe

func systemAgent(ctx context.Context) ([]ssh.PublicKey, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var pipe net.Conn
	var e error
	if localAgentPipe == security.SystemPipe {
		pipe, e = security.OpenAgent(ctx)
		if e != nil {
			return nil, e
		}
	} else {
		// The isolated SSH lab supplies its own ephemeral agent for reads.
		child, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		pipe, e = winio.DialPipeContext(child, localAgentPipe)
		if e != nil {
			return nil, security.ErrAgent
		}
	}
	defer pipe.Close()
	_ = pipe.SetDeadline(time.Now().Add(2 * time.Second))
	stop := context.AfterFunc(ctx, func() { pipe.Close() })
	defer stop()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	keys, err := security.List(pipe)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return keys, err
}
func (b *Backend) Keys() ([]string, error) {
	b.mu.Lock()
	if !b.alive() {
		b.mu.Unlock()
		return nil, locked
	}
	epoch, ctx := b.epoch, b.ctx
	b.mu.Unlock()
	list, e := systemAgent(ctx)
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
		return nil, sshclient.ErrChannel
	}
	cmd := exec.CommandContext(ctx, filepath.Join(sys, "OpenSSH", exe+".exe"), args...)
	cmd.Dir = sys
	cmd.Env = []string{"SSH_ASKPASS_REQUIRE=never", "TERM=xterm-256color"}
	for _, n := range []string{"SystemRoot", "SystemDrive", "ProgramData", "USERPROFILE", "LOCALAPPDATA", "TEMP", "TMP", "USERNAME", "WINDIR", "HOMEDRIVE", "HOMEPATH"} {
		cmd.Env = append(cmd.Env, n+"="+os.Getenv(n))
	}
	if localAgentPipe != security.SystemPipe {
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
	conn, err := sshclient.Open(ctx, h.endpoint())
	if err != nil {
		return "", err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if conn.SetDeadline(deadline) != nil {
		return "", sshclient.ErrNetwork
	}
	// End key exchange before user authentication. Only the pinned OpenSSH channel can sign.
	stopHere := errors.New("host key only")
	var pin string
	config := &ssh.ClientConfig{HostKeyAlgorithms: []string{ssh.KeyAlgoED25519},
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if key.Type() != ssh.KeyAlgoED25519 {
				return sshclient.ErrHost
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
	for _, s := range b.parked {
		if s.host.Address == p.Address && s.host.Port == p.Port && s.host.Pin != "" && s.host.Pin != key {
			return saved{Profile: s.host.target()}, true
		}
	}
	if s := b.managed; s != nil && s.host.Address == p.Address && s.host.Port == p.Port && s.host.Pin != "" && s.host.Pin != key {
		return saved{Profile: s.host.target(), Pin: s.host.Pin}, true
	}
	for _, h := range b.data.Managed {
		if p.Address == h.Address && p.Port == h.Port && h.Pin != "" && key != h.Pin {
			return saved{Profile: h.target(), Pin: h.Pin}, true
		}
	}
	for _, old := range b.data.Hosts {
		if old.Address == p.Address && old.Port == p.Port && old.Pin != "" && old.Pin != key {
			return old, true
		}
	}
	return saved{}, false
}
func (b *Backend) inspect(id string, confirm string) (string, error) {
	return b.inspectWith(id, confirm, candidate)
}
func (b *Backend) inspectWith(id, confirm string, probe func(context.Context, saved) (string, error)) (string, error) {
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
	workspace := b.data
	ctx := configured(b.ctx, b.data.Settings)
	epoch := b.epoch
	conflicts := b.conflicts[id]
	b.mu.Unlock()
	key, e := probe(ctx, h)
	b.mu.Lock()
	defer b.mu.Unlock()
	check := func() error {
		if !b.alive() || b.data != workspace {
			return stale
		}
		if prior, conflict := b.conflictingHost(h.Profile, key); e == nil && conflict {
			b.quarantine(prior)
			_ = b.audit(prior.ID, "主机指纹变化", "阻断")
			return sshclient.ErrHost
		}
		if b.conflicts[id] != conflicts || b.epoch != epoch || b.index(id) != i || b.data.Hosts[i] != h {
			return stale
		}
		return e
	}
	if err := check(); err != nil {
		return "", err
	}
	fp := fingerprint(key)
	if confirm == "" {
		return fp, nil
	}
	if confirm != fp || fp == "" {
		return "", sshclient.ErrHost
	}
	b.mu.Unlock()
	consent, cancel := context.WithTimeout(ctx, 80*time.Second)
	ok := b.hello(consent) && consent.Err() == nil
	cancel()
	b.mu.Lock()
	if err := check(); err != nil {
		return "", err
	}
	if !ok {
		return "", denied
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
		return sshclient.ErrHost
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
		return sshclient.ErrHost
	}
	return nil
}
func (b *Backend) invalidateTrustCheck(id string) {
	if b.conflicts == nil {
		b.conflicts = make(map[string]uint64)
	}
	b.conflicts[id]++
}

func (b *Backend) quarantine(h saved) {
	if b.isolated == nil {
		b.isolated = make(map[string]bool)
	}
	for _, other := range b.data.Managed {
		if other.Address == h.Address && other.Port == h.Port {
			b.isolated[other.ID] = true
		}
	}
	if s := b.managed; s != nil && s.host.Address == h.Address && s.host.Port == h.Port {
		b.endFront()
	}
	for id, s := range b.parked {
		if s.host.Address == h.Address && s.host.Port == h.Port {
			b.endParked(id)
		}
	}
	// A later conflict supersedes even an in-flight recheck of an already
	// isolated host. Background tabs need not change the foreground epoch.
	for _, other := range b.data.Hosts {
		if other.Address == h.Address && other.Port == h.Port {
			b.invalidateTrustCheck(other.ID)
			b.isolated[other.ID] = true
		}
	}
	for id, t := range b.tabs {
		if t.Address == h.Address && t.Port == h.Port {
			b.drop(id)
		}
	}
}

// A replaced tab is a different trust decision. A changed foreground token
// alone cannot invalidate evidence against the same pinned endpoint.
func (b *Backend) hostConflict(t *tab, err error, action string) bool {
	if !errors.Is(err, sshclient.ErrHost) || !b.running() || b.tabs[t.ID] != t {
		return false
	}
	b.quarantine(t.saved)
	_ = b.audit(t.ID, action, "指纹异常")
	return true
}

type channel struct {
	files *channelFiles
	link  *localLink
	cmd   *exec.Cmd
	dir   string
	diag  *limited
}

func (c *channel) cleanup() {
	if c.link != nil {
		c.link.stop()
	}
	c.files.close()
}
func (c *channel) failure() error {
	if c.link != nil && c.link.failed.Load() {
		return unverifiedClient
	}
	exit := -1
	if c.cmd != nil && c.cmd.ProcessState != nil {
		exit = c.cmd.ProcessState.ExitCode()
	}
	return sshclient.Classify(c.diag.buf.String(), exit)
}

// Resolve only the requested role. A disabled legacy management identity
// must not redirect a write to the daily account or prevent a daily query.
func (h saved) channelIdentity(mode string) (string, string, error) {
	switch mode {
	case "pty", "manage", "writefiles":
		if !h.canManage() {
			return "", "", restricted
		}
		return h.Admin, h.AdminKey, nil
	case "sftp":
		if h.FilesUser != "" {
			return h.FilesUser, h.FilesKey, nil
		}
		return h.User, h.Identity, nil
	case "query":
		return h.User, h.Identity, nil
	default:
		return "", "", sshclient.ErrChannel
	}
}

func newChannel(ctx context.Context, h saved, mode, query string, keys []ssh.PublicKey) (*channel, error) {
	p, e := normalizeStored(h.Profile)
	if e != nil || p != h.Profile || fingerprint(h.Pin) == "" || strings.ContainsAny(h.Pin, "\r\n") {
		return nil, sshclient.ErrHost
	}
	user, want, e := h.channelIdentity(mode)
	if e != nil {
		return nil, e
	}
	pub, e := security.SelectKey(keys, want)
	if e != nil {
		return nil, e
	}
	files, e := newChannelFiles()
	if e != nil {
		return nil, sshclient.ErrChannel
	}
	ok := false
	defer func() {
		if !ok {
			files.close()
		}
	}()
	dir := files.dir.Name()
	file := filepath.Join(dir, "identity.pub")
	trust := filepath.Join(dir, "known_hosts")
	alias := "yv-" + h.ID
	if files.add("identity.pub", pub) != nil || files.add("known_hosts", []byte(alias+" "+h.Pin+"\n")) != nil {
		return nil, sshclient.ErrChannel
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
		address = sshclient.Loopback
		port = link.listener.Addr().(*net.TCPAddr).Port
	}
	prefs := policy(ctx)
	args, e := sshclient.Arguments(sshclient.Invocation{
		HostAlias: alias, Address: address, Port: port, User: user, PublicKeyFile: file, KnownHostsFile: trust,
		Timeout: prefs.Timeout, Heartbeat: prefs.Heartbeat, Mode: mode, Query: query,
	})
	if e != nil {
		return nil, e
	}
	cmd, e := nativeCommand(ctx, "ssh", args...)
	if e != nil {
		return nil, e
	}
	diag := &limited{n: 8192}
	cmd.Stderr = diag
	ok = true
	return &channel{files: files, cmd: cmd, dir: dir, diag: diag, link: link}, nil
}
func dial(ctx context.Context, h saved, mode, query string) (*channel, error) {
	if ctx.Err() != nil {
		return nil, stale
	}
	if _, _, e := h.channelIdentity(mode); e != nil {
		return nil, e
	}
	keys, e := systemAgent(ctx)
	if e != nil {
		return nil, e
	}
	if ctx.Err() != nil {
		return nil, stale
	}
	return newChannel(ctx, h, mode, query, keys)
}
