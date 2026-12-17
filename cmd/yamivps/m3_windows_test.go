package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestM3Preferences(t *testing.T) {
	b, now := testBackend(t)
	p := defaults()
	p.Timeout = 18
	p.Retries = 0
	p.Font = 18
	p.Idle = 2
	check(t, b.SavePreferences(p))
	bad := p
	bad.Heartbeat = 0
	if b.SavePreferences(bad) == nil || b.State().Settings != p {
		t.Fatal("unsafe preferences")
	}
	*now = now.Add(time.Minute * 2)
	if !b.State().Locked {
		t.Fatal("idle deadline")
	}
	check(t, b.Unlock())
	if b.State().Settings != p {
		t.Fatal("preferences lost")
	}
}
func TestM3Recovery(t *testing.T) {
	for _, id := range []string{"M2.1", "M3", "M3.1", "M4", "M5"} {
		t.Run(id, func(t *testing.T) { testMigration(t, id) })
	}
}
func testMigration(t *testing.T, version string) {
	b, _ := testBackend(t)
	root := t.TempDir()
	b.Lock()
	b.dir = filepath.Join(root, "Desktop-M6")
	check(t, b.Unlock())
	old, err := openVault(filepath.Join(root, "Desktop-"+version))
	check(t, err)
	h := fixture()
	h.ID = randomID()
	h.ServiceAccess = "demo.service"
	q := Shortcut{ID: randomID(), Host: h.ID, Kind: "journal", Name: "logs", Lines: 20}
	check(t, old.save(book{Hosts: []saved{{h, "must-not-copy"}}, Shortcuts: []Shortcut{q}, Events: []Event{{Action: "old-audit"}}}))
	old.close()
	before, e := os.ReadFile(legacyPath(b.dir, version))
	check(t, e)
	if version == "M5" {
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			file := legacyPath(b.dir, version) + suffix
			check(t, os.WriteFile(file, []byte("pending"), 0600))
			if b.RestoreConfig(version) != corrupt || len(b.State().Hosts) != 0 {
				t.Fatal("unsafe source accepted")
			}
			check(t, os.Remove(file))
		}
		b.verify = func(context.Context) bool { return false }
		if b.RestoreConfig(version) != denied || len(b.State().Hosts) != 0 {
			t.Fatal("cancelled import")
		}
		b.verify = func(context.Context) bool { return true }
	}
	check(t, b.RestoreConfig(version))
	after, e := os.ReadFile(legacyPath(b.dir, version))
	check(t, e)
	if !bytes.Equal(before, after) || len(b.data.Hosts) != 1 || b.data.Hosts[0].Pin != "" || b.data.Hosts[0].ServiceAccess != "" || !b.data.Shortcuts[0].Disabled {
		t.Fatal("unsafe migration")
	}
	id, e := b.BackupConfig()
	check(t, e)
	path := filepath.Join(backupDir(b.dir), id+".yvb")
	raw, e := os.ReadFile(path)
	check(t, e)
	if bytes.Contains(raw, []byte(h.Name)) || bytes.Contains(raw, []byte(h.Address)) {
		t.Fatal("unencrypted")
	}
	check(t, b.Remove(h.ID))
	b.verify = func(context.Context) bool { return false }
	if b.RestoreConfig(id) != denied || len(b.State().Hosts) > 0 {
		t.Fatal("restore without consent")
	}
	b.verify = func(context.Context) bool { return true }
	check(t, b.RestoreConfig(id))
	if len(b.State().Hosts) != 1 {
		t.Fatal("missing profile")
	}
	raw[len(raw)/2] ^= 1
	check(t, os.WriteFile(path, raw, 0600))
	if b.RestoreConfig(id) == nil || len(b.State().Hosts) != 1 || b.RestoreConfig("../db") == nil {
		t.Fatal("bad restore accepted")
	}
	entries, e := b.Backups()
	check(t, e)
	if len(entries) != 4 || entries[3].ID != version {
		t.Fatal("no automatic backup", len(entries))
	}
	b.verify = func(context.Context) bool { b.Lock(); return true }
	if b.RestoreConfig(version) != denied || !b.State().Locked {
		t.Fatal("late callback")
	}
}

func TestBackupPublicationAndListing(t *testing.T) {
	b, _ := testBackend(t)
	id, e := b.BackupConfig()
	check(t, e)
	dir := backupDir(b.dir)
	file := filepath.Join(dir, id+".yvb")
	raw, e := os.ReadFile(file)
	check(t, e)
	other := randomID()
	if publishBackup(b.dir, other, raw) == nil {
		t.Fatal("wrong authenticated backup ID")
	}
	if publishBackup(b.dir, id, raw) == nil {
		t.Fatal("replaced published file")
	}
	if publishBackup(b.dir, other, []byte("bad")) == nil {
		t.Fatal("invalid readback")
	}
	files, e := os.ReadDir(dir)
	check(t, e)
	if len(files) != 1 || files[0].Name() != id+".yvb" {
		t.Fatal("leftovers")
	}
	check(t, os.WriteFile(filepath.Join(dir, other+".yvb"), raw, 0600))
	check(t, os.WriteFile(filepath.Join(dir, randomID()+".tmp"), raw, 0600))
	items, e := b.Backups()
	check(t, e)
	if len(items) != 2 {
		t.Fatal("missing or unpublished item")
	}
	for _, item := range items {
		if item.Invalid != (item.ID == other) {
			t.Fatal("incorrect status")
		}
	}
	if _, e = b.PreviewRestore(other); e == nil {
		t.Fatal("invalid preview")
	}
	if b.RestoreConfig(other) == nil {
		t.Fatal("invalid restore")
	}
	check(t, os.WriteFile(file, []byte("damaged"), 0600))
	if _, e = b.PreviewRestore(id); e == nil {
		t.Fatal("stale list allowed preview")
	}
	items, e = b.Backups()
	check(t, e)
	if len(items) != 2 || !items[0].Invalid || !items[1].Invalid {
		t.Fatal("refresh")
	}
	kept, e := os.ReadFile(file)
	check(t, e)
	if string(kept) != "damaged" {
		t.Fatal("overwrote existing file")
	}
}
