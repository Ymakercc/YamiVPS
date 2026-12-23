package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"net"
	"testing"
	"time"
)

// The in-memory Agent runs the same asynchronous SSH Agent client on both
// paths. A shortened list deadline models a slow server with no real keys.
func TestAgentPhaseDeadline(t *testing.T) {
	for _, mode := range []string{"old", "new", "cancelled", "unavailable", "other-key"} {
		t.Run(mode, func(t *testing.T) {
			ring := agent.NewKeyring()
			pub, priv, err := ed25519.GenerateKey(rand.Reader)
			check(t, err)
			check(t, ring.Add(agent.AddedKey{PrivateKey: priv}))
			public, err := ssh.NewPublicKey(pub)
			check(t, err)
			want := ssh.FingerprintSHA256(public)
			local, other := net.Pipe()
			defer local.Close()
			defer other.Close()
			go agent.ServeAgent(ring, other)
			check(t, local.SetDeadline(time.Now().Add(200*time.Millisecond)))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var selected ssh.Signer
			if mode == "old" {
				keys, err := agent.NewClient(local).Signers()
				check(t, err)
				selected = keys[0]
			} else {
				if mode == "other-key" {
					want = ssh.FingerprintSHA256(mockKey(t).PublicKey())
				}
				var closeKey func()
				selected, closeKey, err = selectManagementSigner(ctx, local, want, func() { local.Close() })
				if mode == "other-key" {
					if selected != nil || err == nil {
						t.Fatal("unrelated key accepted")
					}
					return
				}
				check(t, err)
				defer closeKey()
			}
			if mode == "cancelled" {
				cancel()
			}
			if mode == "unavailable" {
				local.Close()
			}
			if mode == "old" || mode == "new" {
				time.Sleep(270 * time.Millisecond)
			}
			s := &singleSigner{Signer: selected, ctx: ctx}
			_, err = s.Sign(rand.Reader, []byte("local-fixture"))
			if (mode == "new") != (err == nil) {
				t.Fatalf("unexpected signing result %v", err)
			}
			if _, err = s.Sign(rand.Reader, []byte("local-fixture")); err == nil {
				t.Fatal("duplicate signature")
			}
		})
	}
}
