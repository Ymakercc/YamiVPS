package main

import "errors"

var (
	keyExchangeErr  = errors.New("未能取得 ED25519 主机公钥。请检查地址、端口及算法支持")
	sampleAccessErr = errors.New("不支持该采样格式，请检查权限与 Linux 工具")
	queryAccessErr  = errors.New("查询失败，可能缺少权限或对应工具")
	unitAccessErr   = errors.New("请求未完成，请检查主机工具和账户权限。不会自动提权")
)

// OpenSSH reserves 255 for client errors. A command exit code plus a
// permission error points to a remote operation, not to a rejected login.
func permissionFailure(exit int) error {
	if exit > 0 && exit < 255 {
		return queryAccessErr
	}
	return authErr
}

// Only stable categories cross into the shareable report. Never classify by
// searching arbitrary server text, or use a diagnosis to grant access or retry.
func issueCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, changed):
		return "host"
	case errors.Is(err, proxyOffline), errors.Is(err, routeDown), errors.Is(err, badRoute), errors.Is(err, unverifiedClient):
		return "proxy"
	case errors.Is(err, netErr):
		return "network"
	case errors.Is(err, keyExchangeErr), errors.Is(err, SSHError):
		return "ssh"
	case errors.Is(err, authErr):
		return "auth"
	case errors.Is(err, noAgent), errors.Is(err, noKey):
		return "key"
	case errors.Is(err, denied):
		return "hello"
	case errors.Is(err, fileError), errors.Is(err, errMemory), errors.Is(err, queryAccessErr), errors.Is(err, unitAccessErr), errors.Is(err, sampleAccessErr):
		return "access"
	default:
		return "unknown"
	}
}
