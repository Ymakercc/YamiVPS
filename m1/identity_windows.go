package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

type PublicIdentity struct{ Fingerprint, Algorithm, PublicKey string }
type LocalSetup struct {
	OpenSSH, Agent bool
	Detail         string
	Keys           []PublicIdentity
}

var (
	untrustedAgent = errors.New("无法核实 Windows SSH Agent 的服务身份。请联系设备管理员，检查系统 OpenSSH 服务及访问策略")
	agentDisabled  = errors.New("SSH Agent 已禁用。请由设备管理员在 Windows 服务中启用并启动 OpenSSH Authentication Agent")
	agentMissing   = errors.New("未安装 SSH Agent。请检查 Windows 可选功能中的 OpenSSH 客户端")
	agentStopped   = errors.New("SSH Agent 尚未运行。请在 Windows 服务中启动 OpenSSH Authentication Agent 后重新检测")
	unknownAdd     = errors.New("无法确认密钥是否已登记。请先重新检测公钥列表，不要重复生成")
)

func hasSSH() bool {
	sys, e := windows.GetSystemDirectory()
	if e != nil {
		return false
	}
	f, e := os.Stat(filepath.Join(sys, "OpenSSH", "ssh.exe"))
	return e == nil && f.Mode().IsRegular()
}

// Query rights only. No application path can install or start the service.
func systemAgentPID() (uint32, error) {
	scm, e := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if e != nil {
		return 0, untrustedAgent
	}
	defer windows.CloseServiceHandle(scm)
	name, _ := windows.UTF16PtrFromString("ssh-agent")
	h, e := windows.OpenService(scm, name, windows.SERVICE_QUERY_STATUS|windows.SERVICE_QUERY_CONFIG)
	if errors.Is(e, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return 0, agentMissing
	}
	if e != nil {
		return 0, untrustedAgent
	}
	service := mgr.Service{Name: "ssh-agent", Handle: h}
	defer service.Close()
	config, e := service.Config()
	if e != nil {
		return 0, untrustedAgent
	}
	if config.StartType == windows.SERVICE_DISABLED {
		return 0, agentDisabled
	}
	sys, e := windows.GetSystemDirectory()
	path := strings.Trim(config.BinaryPathName, "\"")
	if e != nil || !strings.EqualFold(path, filepath.Join(sys, "OpenSSH", "ssh-agent.exe")) {
		return 0, untrustedAgent
	}
	status, e := service.Query()
	if e != nil {
		return 0, untrustedAgent
	}
	if status.State != svc.Running || status.ProcessId == 0 {
		return 0, agentStopped
	}
	return status.ProcessId, nil
}

func checkPipe(conn net.Conn, expected uint32) error {
	fd, ok := conn.(interface{ Fd() uintptr })
	var pid uint32
	if !ok || expected == 0 || windows.GetNamedPipeServerProcessId(windows.Handle(fd.Fd()), &pid) != nil || pid != expected {
		return untrustedAgent
	}
	return nil
}

func trustedAgent(ctx context.Context) (net.Conn, error) {
	expected, e := systemAgentPID()
	if e != nil {
		return nil, e
	}
	child, end := context.WithTimeout(ctx, 2*time.Second)
	defer end()
	pipe, e := winio.DialPipeContext(child, systemPipe)
	if e != nil {
		return nil, noAgent
	}
	// Keep this connection through the write. Never reopen by name after validation.
	current, e := systemAgentPID()
	if e != nil || current != expected || checkPipe(pipe, expected) != nil || pipe.SetDeadline(time.Now().Add(3*time.Second)) != nil {
		pipe.Close()
		return nil, untrustedAgent
	}
	return pipe, nil
}

func describeKey(k ssh.PublicKey) PublicIdentity {
	return PublicIdentity{ssh.FingerprintSHA256(k), k.Type(), strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))}
}

func (b *Backend) LocalSetup() (LocalSetup, error) {
	b.mu.Lock()
	if !b.alive() {
		b.mu.Unlock()
		return LocalSetup{}, locked
	}
	epoch, version := b.epoch, b.agentVersion
	b.mu.Unlock()
	s := LocalSetup{OpenSSH: hasSSH(), Keys: []PublicIdentity{}}
	keys, e := systemAgent()
	s.Agent = e == nil
	if e != nil {
		s.Detail = e.Error()
	} else if len(keys) == 0 {
		s.Detail = "服务可用，尚无支持的公钥。可使用已备份的密钥或生成新密钥"
	} else {
		s.Detail = "已连接系统密钥代理"
	}
	seen := map[string]bool{}
	for _, k := range keys {
		row := describeKey(k)
		if !seen[row.Fingerprint] {
			s.Keys = append(s.Keys, row)
			seen[row.Fingerprint] = true
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() || epoch != b.epoch || version != b.agentVersion {
		return LocalSetup{}, stale
	}
	if s.Agent && !b.busy {
		b.reviewAgent = false
	}
	return s, nil
}

// Only this method is exposed through Wails. No pipe, key material, comment,
// executable or command is supplied by the renderer.
func (b *Backend) GenerateIdentity() (PublicIdentity, error) {
	return b.issueIdentity(verifyEnrollment, trustedAgent)
}

func (b *Backend) issueIdentity(confirm func(context.Context) bool, open func(context.Context) (net.Conn, error)) (PublicIdentity, error) {
	var none PublicIdentity
	b.mu.Lock()
	if !b.alive() || b.busy || b.checking {
		b.mu.Unlock()
		return none, denied
	}
	if b.reviewAgent {
		b.mu.Unlock()
		return none, unknownAdd
	}
	b.busy = true
	epoch := b.epoch
	ctx, cancel := context.WithTimeout(b.ctx, 80*time.Second)
	b.mu.Unlock()
	defer cancel()
	defer func() { b.mu.Lock(); b.busy = false; b.mu.Unlock() }()
	if !confirm(ctx) || ctx.Err() != nil {
		b.mu.Lock()
		if b.alive() && epoch == b.epoch {
			_ = b.audit("", "生成密钥", "未通过本机验证")
		}
		b.mu.Unlock()
		return none, denied
	}
	pipe, e := open(ctx)
	if e != nil {
		return none, e
	}
	defer pipe.Close()
	client := agent.NewClient(pipe)
	if _, e := client.List(); e != nil {
		return none, noAgent
	}
	pub, priv, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		return none, errors.New("系统无法生成密钥")
	}
	defer clear(priv)
	k, e := ssh.NewPublicKey(pub)
	if e != nil {
		return none, invalid
	}
	row := describeKey(k)
	// Serialize the final check and bounded Agent commit with Lock().
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() || epoch != b.epoch || ctx.Err() != nil {
		return none, stale
	}
	if e := b.audit("", "生成密钥", "已授权，待核实"); e != nil {
		return none, e
	}
	if !b.alive() || ctx.Err() != nil {
		return none, stale
	}
	if pipe.SetDeadline(time.Now().Add(900*time.Millisecond)) != nil {
		return none, noAgent
	}
	// A list started before Add cannot resolve an ambiguous result.
	b.agentVersion++
	b.reviewAgent = true
	e = client.Add(agent.AddedKey{PrivateKey: priv, Comment: "YamiVPS ED25519"})
	clear(priv)
	if e == nil {
		if entries, err := client.List(); err == nil {
			for _, item := range entries {
				if ssh.FingerprintSHA256(item) == row.Fingerprint {
					if b.audit("", "生成密钥", "已回读公钥") != nil {
						return none, unknownAdd
					}
					b.reviewAgent = false
					return row, nil
				}
			}
		}
	}
	_ = b.audit("", "生成密钥", "结果未知，请复查")
	return none, unknownAdd
}
