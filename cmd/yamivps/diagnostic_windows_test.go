package main

import (
	"errors"
	"fmt"
	"testing"

	"github.com/Ymakercc/YamiVPS/internal/monitoring"
	"github.com/Ymakercc/YamiVPS/internal/security"
	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"
	sshclient "github.com/Ymakercc/YamiVPS/internal/ssh"
)

func TestM5Diagnosis(t *testing.T) {
	if issueCode(sshclient.PermissionFailure(1)) != "access" || issueCode(sshclient.PermissionFailure(255)) != "auth" {
		t.Fatal("remote permission misclassified")
	}
	for err, want := range map[error]string{
		nil: "", sshclient.ErrHost: "host", sshclient.ErrNetwork: "network", sshclient.ErrRoute: "proxy", sshclient.ErrInvalidRoute: "proxy", unverifiedClient: "proxy",
		keyExchangeErr: "ssh", sshclient.ErrChannel: "ssh", sshclient.ErrAuth: "auth", security.ErrKey: "key", security.ErrAgent: "key", denied: "hello",
		fileops.ErrFile: "access", errMemory: "access", sshclient.ErrCommand: "access", unitAccessErr: "access", monitoring.ErrFormat: "access",
		errors.New(sshclient.ErrAuth.Error()): "unknown", fmt.Errorf("private-address: %w", sshclient.ErrRoute): "proxy",
	} {
		if got := issueCode(err); got != want {
			t.Errorf("issue %q, want %q", got, want)
		}
	}
}
