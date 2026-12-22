package main

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/Ymakercc/YamiVPS/internal/storage"
	"os"
	"path/filepath"
	"testing"
)

func TestUnknownBudget(t *testing.T) {
	old := make([]Record, 199)
	for i := range old {
		old[i] = Record{At: 3, Status: "已核实"}
	}
	next := Record{Status: unknownStatus}
	for n := 0; n <= 500; n++ {
		got, err := retainChanges(old, next, 2)
		if n == 500 {
			if err == nil || got != nil {
				t.Fatal("over limit")
			}
			break
		}
		if err != nil || len(got) != 200+n {
			t.Fatal(n, err, len(got))
		}
		old = append(old, next)
	}
}
func TestOfflineArchive(t *testing.T) {
	for _, mode := range []string{"cancel", "late", "changed", "duplicate", "online", "known", "disk", "store", "ok"} {
		t.Run(mode, func(t *testing.T) {
			b, now := testBackend(t)
			rec := Record{ID: randomID(), Host: randomID(), Status: unknownStatus, Target: "synthetic-only", At: now.UnixMilli()}
			if mode == "known" {
				rec.Status = "已核实"
			}
			b.data.Changes = []Record{rec}
			for i := 1; i < 500; i++ {
				b.data.Changes = append(b.data.Changes, Record{ID: randomID(), Status: unknownStatus})
			}
			if mode == "duplicate" {
				b.data.Changes[1] = rec
			}
			check(t, b.audit("", "fixture", "ok"))
			if mode == "disk" {
				check(t, os.WriteFile(backupDir(b.dir), []byte("keep"), 0600))
			}
			if mode == "online" {
				b.tabs["a"] = &tab{stop: func() {}}
				defer delete(b.tabs, "a")
			}
			if mode == "store" {
				_, e := b.data.store.DB.Exec("PRAGMA query_only=ON")
				check(t, e)
			}
			b.verify = func(context.Context) bool {
				if mode == "late" {
					b.Lock()
				}
				if mode == "changed" {
					b.data.Changes[0].Target = "changed"
				}
				return mode != "cancel"
			}
			err := b.ArchiveUnknown(rec.ID)
			if (err == nil) != (mode == "ok") {
				t.Fatal("unexpected result", err)
			}
			delete(b.tabs, "a")
			b.Lock()
			b.verify = func(context.Context) bool { return true }
			check(t, b.Unlock())
			files, _ := filepath.Glob(filepath.Join(backupDir(b.dir), "*.yva"))
			if mode != "ok" {
				if len(b.data.Changes) != 500 || b.data.Changes[0] != rec || mode != "store" && len(files) > 0 {
					t.Fatal("failed operation changed state")
				}
				return
			}
			if len(files) != 1 || len(b.data.Changes) != 499 || b.ArchiveUnknown(rec.ID) == nil {
				t.Fatal("retention/replay")
			}
			raw, e := os.ReadFile(files[0])
			check(t, e)
			if bytes.Contains(raw, []byte(rec.Target)) {
				t.Fatal("plaintext")
			}
			plain, e := storage.Wrap(raw, true)
			check(t, e)
			var saved archiveEntry
			check(t, json.Unmarshal(plain, &saved))
			if saved.Original != rec || saved.ArchivedAt == 0 {
				t.Fatal("evidence lost")
			}
			_, e = retainChanges(b.data.Changes, rec, 0)
			check(t, e)
		})
	}
}
