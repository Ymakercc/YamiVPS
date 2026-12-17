package security

import (
	"bytes"
	"crypto/ed25519"
	"net"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestPinnedIdentityOnly(t *testing.T) {
	makeKey := func() ssh.PublicKey {
		pub, _, err := ed25519.GenerateKey(nil)
		if err != nil {
			t.Fatal(err)
		}
		k, err := ssh.NewPublicKey(pub)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	a, b := makeKey(), makeKey()
	want := ssh.FingerprintSHA256(b)
	if pub, err := SelectKey([]ssh.PublicKey{a}, want); pub != nil || err != ErrKey {
		t.Fatal("fallback")
	}
	pub, err := SelectKey([]ssh.PublicKey{a, b}, want)
	if err != nil || !bytes.Equal(pub, ssh.MarshalAuthorizedKey(b)) {
		t.Fatal("incorrect identity")
	}
	c, d := net.Pipe()
	defer c.Close()
	defer d.Close()
	if CheckPipe(c, 1) != ErrUntrustedAgent {
		t.Fatal("untrusted pipe")
	}
}
