package ssh

import (
	"errors"
	"strings"
)

var (
	ErrHost    = errors.New("主机指纹异常，已停止连接。请通过服务商控制台独立核对")
	ErrNetwork = errors.New("网络暂时不可用")
	ErrAuth    = errors.New("公钥认证失败，已停止重连")
	ErrChannel = errors.New("SSH 通道异常，已停止自动尝试")
)

var ErrCommand = errors.New("查询失败，可能缺少权限或对应工具")

// OpenSSH reserves 255 for client errors. A command exit code plus a
// permission error points to a remote operation, not to a rejected login.
func PermissionFailure(exit int) error {
	if exit > 0 && exit < 255 {
		return ErrCommand
	}
	return ErrAuth
}

func Classify(stderr string, exit int) error {
	msg := strings.ToLower(stderr)
	for _, s := range []string{"host key verification failed", "remote host identification", "host key has changed", "no matching host key"} {
		if strings.Contains(msg, s) {
			return ErrHost
		}
	}
	if strings.Contains(msg, "permission denied") || strings.Contains(msg, "signing failed") {
		return PermissionFailure(exit)
	}
	for _, s := range []string{"connection timed out", "connection reset", "connection refused", "network is unreachable", "broken pipe", "connection timed out during banner exchange", "no route to host", "connection closed by ", "not responding"} {
		if strings.Contains(msg, s) {
			return ErrNetwork
		}
	}
	return ErrChannel
}

// Only a previously sampled read-only stream can be retried after a verified
// proxy EOF. Never promote setup, identity or command errors to network errors.
func MonitorFailure(failure error, sampled bool, exitCode int, verifiedEOF bool) error {
	// Windows OpenSSH can report DWORD(-1) rather than 255 on transport loss.
	if failure == ErrNetwork && exitCode > 0 && exitCode < 255 {
		return ErrChannel
	}
	if failure == ErrChannel && sampled && (exitCode == 255 || exitCode == 0xffffffff) && verifiedEOF {
		return ErrNetwork
	}
	return failure
}
