package main

import (
	"errors"
	"fmt"
	"testing"
)

func TestM5Diagnosis(t *testing.T) {
	if issueCode(permissionFailure(1)) != "access" || issueCode(permissionFailure(255)) != "auth" {
		t.Fatal("remote permission misclassified")
	}
	for err, want := range map[error]string{
		nil: "", changed: "host", netErr: "network", routeDown: "proxy", badRoute: "proxy", unverifiedClient: "proxy",
		keyExchangeErr: "ssh", SSHError: "ssh", authErr: "auth", noKey: "key", noAgent: "key", denied: "hello",
		fileError: "access", errMemory: "access", queryAccessErr: "access", unitAccessErr: "access", sampleAccessErr: "access",
		errors.New(authErr.Error()): "unknown", fmt.Errorf("private-address: %w", routeDown): "proxy",
	} {
		if got := issueCode(err); got != want {
			t.Errorf("issue %q, want %q", got, want)
		}
	}
}
