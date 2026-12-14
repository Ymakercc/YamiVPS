package m0

import (
	"crypto/ed25519"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// Explicitly opted-in fixture. One fresh test key, never replace an existing
// identity, never clear the user's agent and never write private key bytes.
func testOSAgent(t *testing.T, sk ed25519.PrivateKey, run func(string) *exec.Cmd) {
	t.Helper()
	pub, e := ssh.NewPublicKey(sk.Public())
	check(t, e)
	mustRefuse := func(id string) {
		t.Helper()
		out, e := run(id).CombinedOutput()
		if x, ok := e.(*exec.ExitError); !ok || x.ExitCode() != 255 || !strings.Contains(string(out), "Permission denied (publickey)") {
			t.Fatal("expected public-key authentication refusal")
		}
	}
	mustRefuse("view")
	const pipe = "\\\\.\\pipe\\openssh-ssh-agent"
	timeout := 3 * time.Second
	conn, e := winio.DialPipe(pipe, &timeout)
	check(t, e)
	defer conn.Close()
	client := agent.NewClient(conn)
	check(t, client.Add(agent.AddedKey{PrivateKey: sk, Comment: "YamiVPS isolated M0 one-time test"}))
	defer func() {
		if e := client.Remove(pub); e != nil {
			// Retry only this key, on a fresh connection.
			c, err := winio.DialPipe(pipe, &timeout)
			if err != nil {
				t.Error("temporary key cleanup: reconnect failed")
				return
			}
			defer c.Close()
			if err = agent.NewClient(c).Remove(pub); err != nil {
				t.Error("temporary key removal unconfirmed")
				return
			}
		}
		mustRefuse("view")
		t.Log("temporary key removed; authentication now refused")
	}()
	mustRefuse("decoy")
	out, e := run("view").Output()
	check(t, e)
	if strings.TrimSpace(string(out)) != "ok-只读" {
		t.Fatal("unexpected query response")
	}
	t.Log("system agent: synthetic public key accepted; other identity refused")
}
