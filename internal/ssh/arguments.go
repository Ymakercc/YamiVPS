package ssh

import (
	"path/filepath"
	"strconv"
	"strings"
)

// Invocation is constructed only after profile, identity and host key verification.
// Query contains an application-built command. The desktop bridge never accepts an Invocation.
type Invocation struct {
	HostAlias, Address, User, PublicKeyFile, KnownHostsFile string
	Port, Timeout, Heartbeat                                int
	Mode, Query                                             string
}

func Arguments(in Invocation) ([]string, error) {
	if in.User == "" || in.User == "root" {
		return nil, ErrAuth
	}
	args := []string{"-F", "none", "-p", strconv.Itoa(in.Port), "-l", in.User, "-i", in.PublicKeyFile}
	for _, x := range []string{"HostKeyAlias=" + in.HostAlias, "HostKeyAlgorithms=ssh-ed25519", "CheckHostIP=no", "BatchMode=yes", "IdentitiesOnly=yes", "PreferredAuthentications=publickey", "PasswordAuthentication=no", "KbdInteractiveAuthentication=no", "StrictHostKeyChecking=yes", "UpdateHostKeys=no", "GlobalKnownHostsFile=none", "UserKnownHostsFile=\"" + strings.ReplaceAll(filepath.ToSlash(in.KnownHostsFile), "%", "%%") + "\"", "ForwardAgent=no", "ClearAllForwardings=yes", "ForwardX11=no", "PermitLocalCommand=no", "ConnectTimeout=" + strconv.Itoa(in.Timeout), "ServerAliveInterval=" + strconv.Itoa(in.Heartbeat), "ServerAliveCountMax=3", "EscapeChar=none"} {
		args = append(args, "-o", x)
	}
	switch in.Mode {
	case "pty":
		args = append(args, "-tt", in.Address)
	case "sftp", "writefiles":
		args = append(args, "-T", "-s", in.Address, "sftp")
	case "query", "manage":
		args = append(args, "-T", in.Address, in.Query)
	default:
		return nil, ErrChannel
	}
	return args, nil
}
