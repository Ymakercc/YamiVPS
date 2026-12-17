package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestSharedWorkspaceRejected(t *testing.T) {
	old, b, _ := migrationPair(t)
	old.Lock()
	b.Lock()
	path := filepath.Join(b.dir, "workspace.db")
	src := b.m6Source()
	before := fileSum(t, src)
	check(t, os.Rename(path, path+".saved"))
	check(t, os.Link(src, path))
	if b.Unlock() == nil || b.data != nil || fileSum(t, src) != before {
		t.Fatal("shared workspace")
	}
	check(t, os.Remove(path))
	check(t, os.Rename(path+".saved", path))
	for _, suffix := range []string{"-journal", "-shm", "-wal"} {
		check(t, os.Link(src, path+suffix))
		if b.Unlock() == nil || b.data != nil || fileSum(t, src) != before {
			t.Fatal("shared sidecar", suffix)
		}
		check(t, os.Remove(path+suffix))
	}
	check(t, b.Unlock())
}

func TestCancelledKeyListing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// A missing private test pipe prevents any access to the Windows agent.
	prior := localAgentPipe
	localAgentPipe = "nonexistent"
	defer func() { localAgentPipe = prior }()
	if keys, err := systemAgent(ctx); err != context.Canceled || keys != nil {
		t.Fatal("cancelled key list")
	}
}

func TestShortcutBindingAndRemoval(t *testing.T) {
	b, _ := testBackend(t)
	one, e := b.Save(fixture())
	check(t, e)
	two, e := b.Save(fixture())
	check(t, e)
	ctx, cancel := context.WithCancel(b.ctx)
	b.active = one
	b.tabs[one] = &tab{Summary: Summary{Status: "在线", Token: "token"}, saved: b.data.Hosts[0], ctx: ctx, stop: cancel}
	check(t, b.SaveShortcut(one, "token", Shortcut{Kind: "journal", Name: "test", Lines: 20}))
	savedQuery := b.data.Shortcuts[0]
	for _, mode := range []string{"host", "changed", "unknown", "disabled"} {
		q := savedQuery
		switch mode {
		case "host":
			q.Host = two
		case "changed":
			q.Lines++
		case "unknown":
			q.ID = randomID()
		case "disabled":
			b.data.Shortcuts[0].Disabled = true
		}
		if _, _, e := b.claimQuery(one, "token", q); e != restricted {
			t.Fatal(mode)
		}
	}
	b.data.Shortcuts[0] = savedQuery
	for _, q := range []Shortcut{savedQuery, {Host: one, Kind: "journal", Lines: 21}} {
		c, cmd, e := b.claimQuery(one, "token", q)
		check(t, e)
		if cmd == "" {
			t.Fatal("empty")
		}
		check(t, b.finish(c.tab, "token", "fixture", nil))
	}
	keep := savedQuery
	keep.Host = two
	keep.ID = randomID()
	b.data.Shortcuts = append(b.data.Shortcuts, keep)
	check(t, b.Remove(one))
	b.Lock()
	check(t, b.Unlock())
	if len(b.data.Shortcuts) != 1 || b.data.Shortcuts[0] != keep {
		t.Fatal("incorrect shortcut cleanup")
	}
}

func TestPreflightConflictLifetime(t *testing.T) {
	for _, relock := range []bool{false, true} {
		b, _ := testBackend(t)
		id, e := b.Save(fixture())
		check(t, e)
		h := b.data.Hosts[0]
		h.Pin = "test pin"
		b.data.Hosts[0] = h
		check(t, b.data.save(b.data.book))
		prior := localAgentPipe
		localAgentPipe = "nonexistent"
		_, e = b.preflightWith(h.Profile, func(context.Context, saved) (string, error) {
			if relock {
				b.Lock()
				check(t, b.Unlock())
			} else {
				b.selectTab("other")
			}
			return "different pin", nil
		})
		localAgentPipe = prior
		if e != stale || b.isolated[id] == relock || b.checking {
			t.Fatal("preflight conflict lifetime", relock, e, b.isolated[id])
		}
	}
}
