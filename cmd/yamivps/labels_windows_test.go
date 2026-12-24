package main

import (
	"testing"
	"time"
)

func TestManagedRenameKeepsRecords(t *testing.T) {
	m, _, id := mockManaged(t, "desk", "viewer", "password", func([]byte) ([]byte, error) { return nil, uncertainFile })
	check(t, m.Connect(id, false))
	b := m.b
	b.mu.Lock()
	host, uid := b.managed.host, b.managed.uid
	stable := managedBinding(b.managed)
	record := func(sudo bool) fileReceipt {
		return fileReceipt{ID: randomID(), Binding: bindingOf(host, uid, sudo), Target: digest(nil), Op: "mkdir", Hash: digest(nil), Parent: digest(nil), State: filePending, At: time.Now().UnixMilli()}
	}
	// Records written by M8.8.1 for this account, its sudo mode and another account.
	b.data.FileRecords = []fileReceipt{record(false), record(true), record(false)}
	other := bindingOf(host, "4004", false)
	b.data.FileRecords[2].Binding = other
	b.mu.Unlock()
	m.Disconnect()
	check(t, m.Connect(id, false))
	b.mu.Lock()
	got := b.data.FileRecords
	if got[0].Binding != stable || got[1].Binding == stable || got[1].Binding == bindingOf(host, uid, true) || got[2].Binding != other {
		b.mu.Unlock()
		t.Fatal("legacy records")
	}
	b.mu.Unlock()
	m.Disconnect()

	p := host.ManagedProfile
	p.Name, p.Group = "新名称", "新分组"
	same, e := m.Save(p)
	check(t, e)
	st, e := m.Status()
	check(t, e)
	if same != id || len(st.Hosts) != 1 || st.Hosts[0].Name != p.Name || st.Hosts[0].Group != p.Group || st.Hosts[0].Fingerprint != fingerprint(host.Pin) {
		t.Fatal("rename changed identity")
	}
	check(t, m.Connect(id, false))
	b.mu.Lock()
	defer b.mu.Unlock()
	if managedBinding(b.managed) != stable || b.data.FileRecords[0].Binding != stable {
		t.Fatal("rename detached rollback records")
	}
}

func TestPreviewLockMessage(t *testing.T) {
	if previewLockMessage(errDesktopBusy) != errDesktopBusy.Error() || previewLockMessage(denied) == denied.Error() {
		t.Fatal("startup message")
	}
}
