package main

import (
	"bytes"
	"context"
	"github.com/Ymakercc/YamiVPS/internal/storage"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestM86ChannelFiles(t *testing.T) {
	root := t.TempDir()
	for _, extra := range []bool{false, true} {
		d, e := channelDirectory(root)
		check(t, e)
		defer d.close()
		dir := d.dir.Name()
		for _, leaf := range []string{"identity.pub", "known_hosts"} {
			check(t, d.add(leaf, []byte("test")))
			file := filepath.Join(dir, leaf)
			got, e := os.ReadFile(file)
			check(t, e)
			if string(got) != "test" || os.WriteFile(file, nil, 0600) == nil || os.Remove(file) == nil || d.add(leaf, nil) == nil {
				t.Fatal("session file not pinned")
			}
		}
		foreign := filepath.Join(dir, "other")
		if extra {
			check(t, os.WriteFile(foreign, []byte("keep"), 0600))
		}
		d.close()
		if extra {
			entries, e := os.ReadDir(dir)
			check(t, e)
			if len(entries) != 1 || entries[0].Name() != "other" {
				t.Fatal("cleanup scope", entries)
			}
		} else if _, e = os.Stat(dir); !os.IsNotExist(e) {
			t.Fatal("residual directory", e)
		}
	}
	check(t, grantTestWrite(t, root))
	if d, e := channelDirectory(root); e == nil {
		d.close()
		t.Fatal("unsafe parent")
	}
}

func TestM86SessionFallback(t *testing.T) {
	bad, good := t.TempDir(), t.TempDir()
	check(t, grantTestWrite(t, bad))
	d, e := sessionDirectory(bad, good)
	check(t, e)
	if filepath.Dir(d.dir.Name()) != good {
		t.Fatal("unsafe fallback")
	}
	d.close()
	check(t, grantTestWrite(t, good))
	if d, e = sessionDirectory(bad, good); e == nil {
		d.close()
		t.Fatal("unsafe roots")
	}
	for _, leaf := range []string{"%h", "$" + "{HOME}"} {
		path := filepath.Join(t.TempDir(), leaf)
		check(t, os.Mkdir(path, 0700))
		if d, e = channelDirectory(path); e == nil {
			d.close()
			t.Fatal("expandable path")
		}
	}
}

func TestM86Journal(t *testing.T) {
	for _, open := range []func(string, any) (*storage.Workspace, error){storage.Open, storage.OpenPreview} {
		for _, suffix := range []string{"-journal", "-wal", "-shm"} {
			dir := t.TempDir()
			var data map[string]int
			v, e := open(dir, &data)
			check(t, e)
			v.Close()
			path := filepath.Join(dir, "workspace.db")
			before := fileSum(t, path)
			check(t, os.WriteFile(path+suffix, []byte("synthetic sidecar"), 0600))
			other := fileSum(t, path+suffix)
			if bad, e := storage.OpenPreview(dir, &data); e == nil {
				bad.Close()
				t.Fatal("sidecar accepted")
			}
			if fileSum(t, path) != before || fileSum(t, path+suffix) != other {
				t.Fatal("modified sidecar or db")
			}
		}
	}

}
func TestM86RestorePeers(t *testing.T) {
	m, _, id := mockManaged(t, "ok", "viewer", "password")
	b := m.b
	first := b.data.Managed[0]
	second := first.ManagedProfile
	second.ID = ""
	second.User = "other"
	other, e := m.Save(second)
	check(t, e)
	third := second
	third.Address = "unrelated.example.invalid"
	unrelated, e := m.Save(third)
	check(t, e)
	profile := fixture()
	profile.Address = first.Address
	profile.Port = first.Port
	daily, e := b.Save(profile)
	check(t, e)
	snap := snapshotOf(b.data.book)
	snap.Hosts[0].ID = id
	if _, e = snap.restore(b.data.book); e == nil {
		t.Fatal("accepted colliding ID")
	}
	backup, e := b.BackupConfig()
	check(t, e)
	b.mu.Lock()
	b.quarantine(saved{Profile: first.target()})
	b.mu.Unlock()
	view, e := b.PreviewRestore(backup)
	check(t, e)
	check(t, b.RestoreReviewed(backup, view.Revision))
	if !b.isolated[daily] || !b.isolated[id] || !b.isolated[other] || b.isolated[unrelated] {
		t.Fatal("incorrect peer isolation")
	}
}

func TestM86CrossScope(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		create, wrong := storage.Open, storage.OpenPreview
		if reverse {
			create, wrong = wrong, create
		}
		dir := t.TempDir()
		var data map[string]int
		v, e := create(dir, &data)
		check(t, e)
		check(t, v.Save(map[string]int{"version": 1}))
		w, e := wrong(t.TempDir(), &data)
		check(t, e)
		if v.Publish(w) == nil {
			t.Fatal("cross-channel publish")
		}
		w.Close()
		v.Close()
		path := filepath.Join(dir, "workspace.db")
		before, e := os.ReadFile(path)
		check(t, e)
		if bad, e := wrong(dir, &data); e == nil {
			bad.Close()
			t.Fatal("foreign trust accepted")
		}
		after, e := os.ReadFile(path)
		check(t, e)
		if !bytes.Equal(before, after) {
			t.Fatal("foreign copy changed")
		}
		data = nil
		v, e = create(dir, &data)
		check(t, e)
		v.Close()
		if data["version"] != 1 {
			t.Fatal("incorrect native data")
		}
	}
}

func TestM86DockerLocal(t *testing.T) {
	for _, proxy := range []bool{false, true} {
		s := new(managedSession)
		s.host.Port = 2222
		s.host.SOCKS = proxy
		row := exampleRow("docker")
		row.VerifiedPort = 2222
		row.Ports = "80/tcp:8080"
		if !canOperate(s, "docker", row, "allow") {
			t.Fatal("valid mapping")
		}
		for _, ports := range []string{"", "80/tcp:22", "2222/udp:9000", "80/tcp:8080 22/tcp:8022", "80/tcp:8080 +12"} {
			row.Ports = ports
			if !canOperate(s, "docker", row, "allow") {
				t.Fatal("refused a mapping that leaves SSH alone", ports)
			}
		}
		for _, ports := range []string{"80/tcp:2222", "80/tcp:2200-2300", "80/tcp:0", "80/tcp:65536", "+12", "..."} {
			row.Ports = ports
			if canOperate(s, "docker", row, "allow") {
				t.Fatal("unsafe mapping")
			}
		}
		row.Ports = "80/tcp:8080"
		after := row
		after.Generation = digest(nil)
		after.VerifiedPort = 0
		if evaluateOp("docker", "restart", row, opReply{Result: "verified", Rows: []opRow{after}}).Code != "unverified" {
			t.Fatal("partial receipt")
		}
		row.VerifiedPort = 22
		if canOperate(s, "docker", row, "allow") {
			t.Fatal("wrong ssh endpoint")
		}
	}
}

func TestM86Dispatch(t *testing.T) {
	for _, mode := range []string{"expired", "revoked", "late-receipt"} {
		t.Run(mode, func(t *testing.T) {
			var sent atomic.Int32
			var revoked atomic.Bool
			deadline := make(chan struct{})
			m, f, id := mockManaged(t, "desk", "viewer", "password", func(input []byte) ([]byte, error) {
				if len(input) > 0 {
					sent.Add(1)
				}
				if mode == "late-receipt" {
					<-deadline
				}
				return []byte("ack"), nil
			})
			f.inputRead = make(chan int, 1)
			f.beforeExec = func() {
				switch mode {
				case "expired":
					time.Sleep(500 * time.Millisecond)
				case "revoked":
					revoked.Store(true)
				}
			}
			check(t, m.Connect(id, false))
			defer m.Disconnect()
			receipt, done := context.WithTimeout(context.Background(), 4*time.Second)
			defer done()
			send, stop := withDispatch(receipt, time.Now().Add(300*time.Millisecond), func() bool { return !revoked.Load() })
			defer stop()
			context.AfterFunc(send, func() { close(deadline) })
			var out bytes.Buffer
			e := runApproved(send, m.b.managed.client, fileCommand, strings.NewReader("test"), &out)
			select {
			case n := <-f.inputRead:
				if mode != "late-receipt" && n != 0 || mode == "late-receipt" && n != 4 {
					t.Fatal("unexpected payload length", n)
				}
			case <-receipt.Done():
				t.Fatal("mock server did not finish reading")
			}
			if mode == "late-receipt" {
				if e != nil || out.String() != "ack" || sent.Load() != 1 || send.Err() == nil {
					t.Fatal("receipt lost", e)
				}
			} else if e != stale || sent.Load() != 0 {
				t.Fatal("stale request submitted", e)
			}
		})
	}
}
