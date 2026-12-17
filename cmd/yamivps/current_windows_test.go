package main

import (
	"os"
	"path/filepath"
	"testing"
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
