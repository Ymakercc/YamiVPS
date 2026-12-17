package main

import (
	"os"
	"path/filepath"
	"strings"

	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"
	"golang.org/x/sys/windows"
)

func dataFolder(root, kind string) string {
	if currentChannel == "1" && filepath.Base(root) == "Workspace" {
		return filepath.Join(filepath.Dir(root), kind)
	}
	if kind == "History" {
		return root
	}
	return filepath.Join(root, kind)
}

// The same product and user lock is held by setup and maintenance.
func claimDesktop() (func(), error) {
	u, e := windows.GetCurrentProcessToken().GetTokenUser()
	if e != nil {
		return nil, e
	}
	name, e := windows.UTF16PtrFromString("Global\\YamiVPS.M7." + u.User.Sid.String())
	if e != nil {
		return nil, e
	}
	h, e := windows.CreateMutex(nil, false, name)
	if e != nil {
		if h != 0 {
			windows.CloseHandle(h)
		}
		return nil, e
	}
	return func() { windows.CloseHandle(h) }, nil
}

// Called under the per-user maintenance mutex, before opening any data.
func maintenanceSettled(base string) bool {
	programs := filepath.Join(base, "Programs")
	if !fileops.LocalSafe(programs) {
		return false
	}
	if _, err := os.Lstat(programs); os.IsNotExist(err) {
		return true
	}
	path := filepath.Join(programs, "YamiVPS.pending")
	if !fileops.LocalSafe(path) {
		return false
	}
	_, err := os.Lstat(path)
	return os.IsNotExist(err)
}

// The desktop never removes installer artifacts or executes a discovered path.
func hasUpgradeStage(base string) bool {
	programs := filepath.Join(base, "Programs")
	if !fileops.LocalSafe(programs) {
		return false
	}
	entries, err := os.ReadDir(programs)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if id, ok := strings.CutPrefix(entry.Name(), "YamiVPS.stage-"); ok && idPattern.MatchString(id) {
			return true
		}
	}
	return false
}
