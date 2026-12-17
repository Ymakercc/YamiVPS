package main

import (
	"errors"

	"github.com/Ymakercc/YamiVPS/internal/monitoring"
	"github.com/Ymakercc/YamiVPS/internal/security"
	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"
	sshclient "github.com/Ymakercc/YamiVPS/internal/ssh"
)

var (
	keyExchangeErr = errors.New("未能取得 ED25519 主机公钥。请检查地址、端口及算法支持")

	unitAccessErr = errors.New("请求未完成，请检查主机工具和账户权限。不会自动提权")
)

// Only stable categories cross into the shareable report. Never classify by
// searching arbitrary server text, or use a diagnosis to grant access or retry.
func issueCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, sshclient.ErrHost):
		return "host"
	case errors.Is(err, sshclient.ErrProxyOffline), errors.Is(err, sshclient.ErrRoute), errors.Is(err, sshclient.ErrInvalidRoute), errors.Is(err, unverifiedClient):
		return "proxy"
	case errors.Is(err, sshclient.ErrNetwork):
		return "network"
	case errors.Is(err, keyExchangeErr), errors.Is(err, sshclient.ErrChannel):
		return "ssh"
	case errors.Is(err, sshclient.ErrAuth):
		return "auth"
	case security.IsIdentityError(err):
		return "key"
	case errors.Is(err, denied):
		return "hello"
	case errors.Is(err, fileops.ErrFile), errors.Is(err, errMemory), errors.Is(err, sshclient.ErrCommand), errors.Is(err, unitAccessErr), errors.Is(err, monitoring.ErrFormat):
		return "access"
	default:
		return "unknown"
	}
}
