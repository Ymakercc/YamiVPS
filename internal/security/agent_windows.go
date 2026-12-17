package security

import (
	"context"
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

const SystemPipe = "\\\\.\\pipe\\openssh-ssh-agent"

var ErrKey = errors.New("指定公钥未在系统代理中就绪，请检查密钥指纹")
var ErrAgent = errors.New("无法访问 Windows SSH Agent。请检查服务和已加载的公钥，客户端不会自动启用服务")
var (
	ErrUntrustedAgent = errors.New("无法核实 Windows SSH Agent 的服务身份。请联系设备管理员，检查系统 OpenSSH 服务及访问策略")
	ErrAgentDisabled  = errors.New("SSH Agent 已禁用。请由设备管理员在 Windows 服务中启用并启动 OpenSSH Authentication Agent")
	ErrAgentMissing   = errors.New("未安装 SSH Agent。请检查 Windows 可选功能中的 OpenSSH 客户端")
	ErrAgentStopped   = errors.New("SSH Agent 尚未运行。请在 Windows 服务中启动 OpenSSH Authentication Agent 后重新检测")
)

func HasSSH() bool {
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
		return 0, ErrUntrustedAgent
	}
	defer windows.CloseServiceHandle(scm)
	name, _ := windows.UTF16PtrFromString("ssh-agent")
	h, e := windows.OpenService(scm, name, windows.SERVICE_QUERY_STATUS|windows.SERVICE_QUERY_CONFIG)
	if errors.Is(e, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return 0, ErrAgentMissing
	}
	if e != nil {
		return 0, ErrUntrustedAgent
	}
	service := mgr.Service{Name: "ssh-agent", Handle: h}
	defer service.Close()
	config, e := service.Config()
	if e != nil {
		return 0, ErrUntrustedAgent
	}
	if config.StartType == windows.SERVICE_DISABLED {
		return 0, ErrAgentDisabled
	}
	sys, e := windows.GetSystemDirectory()
	path := strings.Trim(config.BinaryPathName, "\"")
	if e != nil || !strings.EqualFold(path, filepath.Join(sys, "OpenSSH", "ssh-agent.exe")) {
		return 0, ErrUntrustedAgent
	}
	status, e := service.Query()
	if e != nil {
		return 0, ErrUntrustedAgent
	}
	if status.State != svc.Running || status.ProcessId == 0 {
		return 0, ErrAgentStopped
	}
	return status.ProcessId, nil
}

func CheckPipe(conn net.Conn, expected uint32) error {
	fd, ok := conn.(interface{ Fd() uintptr })
	var pid uint32
	if !ok || expected == 0 || windows.GetNamedPipeServerProcessId(windows.Handle(fd.Fd()), &pid) != nil || pid != expected {
		return ErrUntrustedAgent
	}
	return nil
}

func OpenAgent(ctx context.Context) (net.Conn, error) {
	expected, e := systemAgentPID()
	if e != nil {
		return nil, e
	}
	child, end := context.WithTimeout(ctx, 2*time.Second)
	defer end()
	pipe, e := winio.DialPipeContext(child, SystemPipe)
	if e != nil {
		return nil, ErrAgent
	}
	// Keep this connection through the write. Never reopen by name after validation.
	current, e := systemAgentPID()
	if e != nil || current != expected || CheckPipe(pipe, expected) != nil || pipe.SetDeadline(time.Now().Add(3*time.Second)) != nil {
		pipe.Close()
		return nil, ErrUntrustedAgent
	}
	return pipe, nil
}

// SelectKey resolves one exact fingerprint. Never offer an unrelated Agent identity.
func SelectKey(keys []ssh.PublicKey, want string) ([]byte, error) {
	var pub []byte
	for _, k := range keys {
		if ssh.FingerprintSHA256(k) == want {
			pub = ssh.MarshalAuthorizedKey(k)
			break
		}
	}
	if len(pub) == 0 {
		return nil, ErrKey
	}
	return pub, nil
}
func List(pipe net.Conn) ([]ssh.PublicKey, error) {
	list, e := agent.NewClient(pipe).List()
	if e != nil {
		return nil, ErrAgent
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

func IsIdentityError(err error) bool {
	for _, cause := range []error{ErrAgent, ErrKey, ErrUntrustedAgent, ErrAgentDisabled, ErrAgentMissing, ErrAgentStopped} {
		if errors.Is(err, cause) {
			return true
		}
	}
	return false
}
