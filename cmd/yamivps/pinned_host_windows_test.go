package main

import (
	"errors"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	route "github.com/Ymakercc/YamiVPS/internal/ssh"
)

// A host with a saved fingerprint is contacted once. The login itself compares
// the live key before any user name, password or key signature leaves.
func TestPinnedHostOneContact(t *testing.T) {
	for _, method := range []string{"agent", "password"} {
		m, f, id := mockManaged(t, "ok", "viewer", method)
		balance(t, m.b)
		check(t, m.Connect(id, false))
		if f.connections.Load() != 2 {
			t.Fatal("first contact must show the fingerprint before login")
		}
		m.Disconnect()
		check(t, m.Connect(id, false))
		if f.connections.Load() != 3 {
			t.Fatal("extra contact", f.connections.Load())
		}
		m.Disconnect()

		asked, sends, signers := f.asked.Load(), f.sends.Load(), f.signers.Load()
		f.swap.Store(true)
		if e := m.Connect(id, false); !errors.Is(e, route.ErrHost) {
			t.Fatal("changed host key", e)
		}
		if f.connections.Load() != 4 || f.asked.Load() != asked || f.sends.Load() != sends || f.signers.Load() != signers {
			t.Fatal("credentials were used for a changed host")
		}
		st, e := m.Status()
		check(t, e)
		if !st.Hosts[0].Blocked || st.Token != "" {
			t.Fatal("changed host was not isolated")
		}
		f.swap.Store(false)
		if m.Connect(id, false) == nil || f.connections.Load() != 4 {
			t.Fatal("isolated host was contacted")
		}
	}
}

// Strict mode keeps the separate look at the fingerprint.
func TestPinnedHostStrict(t *testing.T) {
	m, f, id := mockManaged(t, "ok", "viewer", "agent")
	check(t, m.Connect(id, false))
	m.Disconnect()
	check(t, m.Connect(id, false))
	if f.connections.Load() != 4 {
		t.Fatal(f.connections.Load())
	}
}

// Saved records that disagree about one address stop before the network.
func TestPinnedHostRecordConflict(t *testing.T) {
	m, f, id := mockManaged(t, "ok", "viewer", "agent")
	b := m.b
	balance(t, b)
	check(t, m.Connect(id, false))
	m.Disconnect()
	b.mu.Lock()
	other := b.data.Managed[b.managedIndex(id)]
	other.ID, other.User, other.Pin = randomID(), "second", pinOf(t)
	b.data.Managed = append(b.data.Managed, other)
	b.mu.Unlock()
	if e := m.Connect(id, false); !errors.Is(e, route.ErrHost) {
		t.Fatal(e)
	}
	if f.connections.Load() != 2 {
		t.Fatal("contacted a disputed address")
	}
}

func pinOf(t *testing.T) string {
	t.Helper()
	return authorizedLine(mockKey(t))
}

func authorizedLine(k ssh.Signer) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k.PublicKey())))
}
