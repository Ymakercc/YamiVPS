package ssh

import (
	"slices"
	"testing"
)

func TestInvocation(t *testing.T) {
	spec := Invocation{HostAlias: "yv-test", Address: "example.invalid", Port: 22, User: "reader", PublicKeyFile: "identity.pub", KnownHostsFile: "100%/known_hosts", Timeout: 10, Heartbeat: 15, Mode: "sftp"}
	args, err := Arguments(spec)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"IdentitiesOnly=yes", "PreferredAuthentications=publickey", "PasswordAuthentication=no", "KbdInteractiveAuthentication=no", "StrictHostKeyChecking=yes", "ForwardAgent=no", "ClearAllForwardings=yes", "PermitLocalCommand=no", "HostKeyAlias=yv-test", "HostKeyAlgorithms=ssh-ed25519", "UserKnownHostsFile=\"100%%/known_hosts\""} {
		if !slices.Contains(args, v) {
			t.Fatal("missing", v)
		}
	}
	if !slices.Equal(args[len(args)-4:], []string{"-T", "-s", "example.invalid", "sftp"}) {
		t.Fatal("subsystem")
	}
	spec.Mode = "unsupported"
	if args, err = Arguments(spec); err != ErrChannel || args != nil {
		t.Fatal("unrecognized mode")
	}
}

func TestRejectRootInvocation(t *testing.T) {
	for _, mode := range []string{"query", "sftp", "pty", "manage", "writefiles"} {
		args, err := Arguments(Invocation{Mode: mode, User: "root", Address: "example.invalid"})
		if err != ErrAuth || args != nil {
			t.Fatal(mode, "prepared a root invocation")
		}
	}
}
