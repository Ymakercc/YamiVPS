package main

import (
	"context"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestChannelPaths(t *testing.T) {
	old := currentChannel
	defer func() { currentChannel = old }()
	base := t.TempDir()
	root := filepath.Join(base, "Workspace")
	currentChannel = "1"
	if backupDir(root) != filepath.Join(base, "Backups") || historyPath(root, "abc") != filepath.Join(base, "History", "metrics-abc.db") {
		t.Fatal("current layout")
	}
	currentChannel = ""
	if backupDir(root) != filepath.Join(root, "Backups") || historyPath(root, "abc") != filepath.Join(root, "metrics-abc.db") {
		t.Fatal("legacy changed")
	}
}

func TestPreviewIgnoresStableMaintenance(t *testing.T) {
	old := currentChannel
	t.Cleanup(func() { currentChannel = old })
	base := t.TempDir()
	programs := filepath.Join(base, "Programs")
	for _, tc := range []struct{ channel, name, other string }{{"87", "YamiVPS-Preview", "1"}, {"1", "YamiVPS", "87"}} {
		pending, stage := filepath.Join(programs, tc.name+".pending"), filepath.Join(programs, tc.name+".stage-"+randomID())
		check(t, os.MkdirAll(pending, 0700))
		check(t, os.Mkdir(stage, 0700))
		if currentChannel = tc.channel; maintenanceSettled(base) || !hasUpgradeStage(base) {
			t.Fatal("own maintenance missed", tc.name)
		}
		if currentChannel = tc.other; !maintenanceSettled(base) || hasUpgradeStage(base) {
			t.Fatal("other edition's maintenance blocks", tc.name)
		}
		check(t, os.Remove(pending))
		check(t, os.Remove(stage))
	}
}

func TestPendingUpgradeBlocksWorkspace(t *testing.T) {
	base := t.TempDir()
	if !maintenanceSettled(base) {
		t.Fatal("fresh account")
	}
	pending := filepath.Join(base, "Programs", "YamiVPS.pending")
	check(t, os.MkdirAll(pending, 0700))
	if maintenanceSettled(base) {
		t.Fatal("pending upgrade")
	}
	check(t, os.Remove(pending))
	if !maintenanceSettled(base) {
		t.Fatal("clean")
	}
	check(t, os.WriteFile(pending, []byte("unknown"), 0600))
	if maintenanceSettled(base) {
		t.Fatal("unknown marker")
	}
}

func TestStageDetectionDoesNotTouchFiles(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "Programs", "YamiVPS.stage-other")
	check(t, os.MkdirAll(dir, 0700))
	if hasUpgradeStage(base) {
		t.Fatal("unrelated directory")
	}
	dir = filepath.Join(base, "Programs", "YamiVPS.stage-"+randomID())
	check(t, os.Mkdir(dir, 0700))
	marker := filepath.Join(dir, "unowned")
	check(t, os.WriteFile(marker, []byte("keep"), 0600))
	if !hasUpgradeStage(base) || !maintenanceSettled(base) {
		t.Fatal("stage incorrectly treated as pending switch")
	}
	data, e := os.ReadFile(marker)
	check(t, e)
	if string(data) != "keep" {
		t.Fatal("desktop modified stage")
	}
}

func TestProfileGuard(t *testing.T) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	check(t, err)
	dir := t.TempDir()
	product := "YV-Test-" + randomID()
	path := filepath.Join(dir, product+".lock")
	claim := func() (func(), error) { return claimProfile(dir, product, u.User.Sid) }
	release, err := claim()
	check(t, err)
	if r, e := claim(); e != errDesktopBusy {
		if r != nil {
			r()
		}
		t.Fatal("second owner", e)
	}
	if os.Remove(path) == nil {
		t.Fatal("lock file removable")
	}
	release()
	release, err = claim()
	check(t, err)
	release()
	legacy, e := legacyGuard(product, u.User.Sid)
	check(t, e)
	if r, e := claim(); e != errDesktopBusy {
		if r != nil {
			r()
		}
		t.Fatal("older client not excluded", e)
	}
	windows.CloseHandle(legacy)
	check(t, os.WriteFile(path, []byte("foreign"), 0600))
	if r, e := claim(); e == nil {
		r()
		t.Fatal("foreign file accepted")
	}
	raw, e := os.ReadFile(path)
	check(t, e)
	if string(raw) != "foreign" {
		t.Fatal("overwritten")
	}
	check(t, os.Remove(path))
	original := filepath.Join(dir, "original")
	check(t, os.WriteFile(original, nil, 0600))
	check(t, os.Link(original, path))
	if r, e := claim(); e == nil {
		r()
		t.Fatal("hardlink accepted")
	}
}

// Isolate the three legacy access paths without using a real profile name.
func TestLegacyMutexRights(t *testing.T) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	check(t, err)
	for _, tc := range []struct {
		name, dacl string
		busy, sync bool
	}{
		{"owner-read", "D:P(A;;RC;;;OW)", true, false},
		{"synchronize", "D:P(A;;0x100000;;;OW)", false, true},
		{"denied", "D:P(D;;GA;;;OW)", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			key := "YV-QA-" + randomID()
			name, err := windows.UTF16PtrFromString("Global\\" + key + "." + u.User.Sid.String())
			check(t, err)
			sd, err := windows.SecurityDescriptorFromString(tc.dacl)
			check(t, err)
			h, err := windows.CreateMutex(&windows.SecurityAttributes{SecurityDescriptor: sd}, false, name)
			check(t, err)
			defer windows.CloseHandle(h)
			for right, want := range map[uint32]bool{windows.READ_CONTROL: tc.busy, windows.SYNCHRONIZE: tc.sync} {
				ref, e := windows.OpenMutex(right, false, name)
				if e == nil {
					windows.CloseHandle(ref)
				}
				if (e == nil) != want || e != nil && e != windows.ERROR_ACCESS_DENIED {
					t.Fatal("fixture access", right, e)
				}
			}
			claim := func() (func(), error) { return claimProfile(dir, key, u.User.Sid) }
			release, err := claim()
			if tc.busy {
				if release != nil {
					release()
				}
				if err != errDesktopBusy {
					t.Fatal("readable old client not excluded", err)
				}
				return
			}
			check(t, err)
			defer release()
			if r, e := claim(); e != errDesktopBusy {
				if r != nil {
					r()
				}
				t.Fatal("profile lock bypassed", e)
			}
		})
	}
}

func TestStableProfileSeparation(t *testing.T) {
	old := currentChannel
	currentChannel = "1"
	t.Cleanup(func() { currentChannel = old })
	base := t.TempDir()
	parent := filepath.Join(base, "YamiVPS")
	open := func(path string) *Backend {
		b := &Backend{dir: path, now: time.Now, verify: func(context.Context) bool { return true }}
		t.Cleanup(b.Lock)
		check(t, b.Unlock())
		return b
	}
	rc := open(filepath.Join(parent, "Workspace"))
	_, err := rc.Save(fixture())
	check(t, err)
	if rc.m6Source() != "" {
		t.Fatal("preview exposed migration")
	}
	for _, dir := range []string{"History", "Backups"} {
		path := filepath.Join(parent, dir)
		check(t, os.MkdirAll(path, 0700))
		check(t, os.WriteFile(filepath.Join(path, "keep"), []byte("rc"), 0600))
	}
	root, err := prepareStableWorkspace(base)
	check(t, err)
	if root != filepath.Join(parent, "Stable", "Workspace") {
		t.Fatal(root)
	}
	b := open(root)
	if len(b.data.Hosts) != 0 || len(rc.data.Hosts) != 1 || b.HasM6() {
		t.Fatal("preview imported")
	}
	if b.m6Source() != filepath.Join(parent, "Desktop-M6", "workspace.db") {
		t.Fatal("wrong migration source")
	}
	if backupDir(root) != filepath.Join(parent, "Stable", "Backups") || filepath.Dir(historyPath(root, "abc")) != filepath.Join(parent, "Stable", "History") {
		t.Fatal("shared data")
	}
	for _, dir := range []string{"History", "Backups"} {
		data, err := os.ReadFile(filepath.Join(parent, dir, "keep"))
		check(t, err)
		if string(data) != "rc" {
			t.Fatal("preview changed")
		}
	}
	b.Lock()
	rc.Lock()
	check(t, b.Unlock())
	if len(b.data.Hosts) != 0 {
		t.Fatal("reopened preview")
	}
}
func TestStableUnsafeNoFallback(t *testing.T) {
	old := currentChannel
	currentChannel = "1"
	defer func() { currentChannel = old }()
	base := t.TempDir()
	stable := filepath.Dir(stableWorkspace(base))
	check(t, os.MkdirAll(stable, 0700))
	check(t, grantTestWrite(t, stable))
	if root, err := prepareStableWorkspace(base); err == nil || root != "" {
		t.Fatal("accepted unsafe parent")
	}
	for _, dir := range []string{stable, filepath.Dir(stable)} {
		if _, err := os.Lstat(filepath.Join(dir, "Workspace")); !os.IsNotExist(err) {
			t.Fatal("unexpected workspace")
		}
	}
}
