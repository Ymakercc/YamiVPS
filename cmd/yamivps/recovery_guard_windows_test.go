package main

import (
	"bytes"
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/windows"
)

// Private, never shown windows. Exercise real registration and the native
// callback ABI without changing foreground or broadcasting desktop events.
func TestRecoveryNativeWatch(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	name, _ := windows.UTF16PtrFromString("STATIC")
	create := func(parent uintptr) uintptr {
		h, _, e := user.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(name)), 0, 0x80000000, 0, 0, 10, 10, parent, 0, 0, 0)
		runtime.KeepAlive(name)
		if h == 0 {
			t.Fatal(e)
		}
		return h
	}
	destroy := user.NewProc("DestroyWindow")
	owner := create(0)
	defer destroy.Call(owner)
	child := create(owner)
	defer destroy.Call(child)
	other := create(0)
	defer destroy.Call(other)
	if !ownedConsentWindow(owner, child) || ownedConsentWindow(owner, other) || ownedConsentWindow(owner, owner) {
		t.Fatal("window binding")
	}
	g := watchRecoveryWindow(context.Background(), owner)
	defer g.close()
	if !g.valid() {
		t.Fatal("hook registration or message pump")
	}
	var handle uintptr
	focusHooks.Range(func(k, v any) bool {
		if v == g {
			handle = k.(uintptr)
		}
		return true
	})
	if handle == 0 {
		t.Fatal("hook unavailable")
	}
	emit := func(h uintptr) { syscall.SyscallN(foregroundChanged, handle, 3, h, 0, 0, 0, 0) }
	g.prompt.Store(child)
	emit(child)
	emit(owner)
	if !g.valid() {
		t.Fatal("own prompt")
	}
	g.prompt.Store(0)
	g.hello.Store(true)
	if g.helloBroker(other) || g.helloBroker(child) {
		t.Fatal("incorrect broker")
	}
	emit(other)
	emit(owner)
	if g.valid() {
		t.Fatal("ticket survived foreign foreground")
	}
	deadline := time.Now().Add(time.Second)
	for {
		if _, found := focusHooks.Load(handle); !found {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("hook still registered")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestReview874Receipt(t *testing.T) {
	for _, op := range []string{"quarantine", "restore"} {
		for _, mode := range []string{"pre", "post", "empty", "truncated", "mismatch", "refused", "unknown", "storage_after", "ok", "disconnect", "focus_return", "focus_away", "focus_confirm", "focus_hello", "focus_dispatch", "handoff"} {
			t.Run(op+"/"+mode, func(t *testing.T) {
				var calls atomic.Int32
				var slot, attempt atomic.Value
				runner := func(data []byte) ([]byte, error) {
					var q fileWire
					if e := json.Unmarshal(bytes.SplitN(data, []byte{'\n'}, 2)[0], &q); e != nil {
						return nil, e
					}
					if !q.Commit {
						ref := q.Ref
						if op == "quarantine" {
							ref = q.ID + "-" + digest(nil)
						}
						slot.Store(ref)
						return json.Marshal(map[string]any{"Slot": ref, "Parent": digest(nil), "Version": digest(nil), "Hash": digest(nil), "Size": 0})
					}
					calls.Add(1)
					attempt.Store(q.Attempt)
					switch mode {
					case "empty":
						return nil, nil
					case "truncated":
						return []byte("{"), nil
					case "mismatch":
						q.Attempt = randomID()
					case "refused":
						return json.Marshal(map[string]any{"Attempt": q.Attempt, "Error": "exists", "Partial": false, "NotCommitted": true})
					case "storage_after":
						return json.Marshal(map[string]any{"Attempt": q.Attempt, "Error": "unknown", "Partial": true, "Reason": "sync"})
					case "unknown":
						return json.Marshal(map[string]any{"Attempt": q.Attempt, "Error": "unknown", "Partial": false})
					}
					return json.Marshal(map[string]any{"Attempt": q.Attempt, "Parent": q.Parent, "Version": q.Version, "Hash": q.Hash, "Size": q.Size})
				}
				m, f, id := mockManaged(t, "desk", "viewer", "password", runner)
				b := m.b
				var away atomic.Bool
				guard := mockRecoveryFocus(context.Background())
				leave := func() { guard.observe(99, func(uintptr) bool { return false }); guard.observe(guard.owner, nil) }
				if mode == "focus_dispatch" {
					var requests atomic.Int32
					f.inputRead = make(chan int, 4)
					f.beforeExec = func() {
						if requests.Add(1) == 2 {
							leave()
						}
					}
				}
				check(t, m.Connect(id, false))
				st, e := m.Status()
				check(t, e)
				verify := b.verify
				b.verify = func(ctx context.Context) bool {
					if ctx.Value(focusKey{}) == guard {
						if mode == "focus_hello" {
							leave()
						}
						if mode == "handoff" {
							guard.observe(3, func(h uintptr) bool { return h == 3 })
							guard.observe(1, nil)
						}
					}
					return verify(ctx)
				}
				d := FileDesk{b: b, watch: func(context.Context) *recoveryFocus { return guard }, front: func() bool { return !away.Load() }, confirm: func(ctx context.Context, h ManagedProfile, r FileReview, s string) bool {
					if mode == "focus_confirm" {
						leave()
					}
					if mode == "handoff" {
						guard.prompt.Store(2)
						guard.observe(2, nil)
						guard.observe(1, nil)
					}
					return true
				}, run: func(ctx context.Context, c *ssh.Client, q fileWire, raw []byte) (fileReply, error) {
					r, e := runFileScript(ctx, c, q, raw)
					if q.Commit && mode == "post" {
						b.mu.Lock()
						b.data.store.Close()
						b.mu.Unlock()
					}
					if q.Commit && mode == "disconnect" {
						m.Disconnect()
					}
					return r, e
				}}
				draft := FileDraft{Op: op, Path: testFolder + "/sample.txt"}
				if op == "restore" {
					draft.Slot = randomID() + "-" + digest(nil)
				}
				v, e := d.Propose(id, st.Token, draft)
				check(t, e)
				if mode == "pre" {
					b.data.store.Close()
				}
				if mode == "focus_return" || mode == "focus_away" {
					away.Store(true)
					if d.front() {
						t.Fatal("fixture")
					}
					if mode == "focus_return" {
						leave()
						away.Store(false)
					}
				}
				if mode == "focus_dispatch" && <-f.inputRead == 0 {
					t.Fatal("missing preview")
				}
				count := f.hello.Load()
				e = d.Apply(id, st.Token, v.Ticket)
				delta := f.hello.Load() - count
				away.Store(false)
				success := e == nil
				if mode == "storage_after" && (e == nil || !strings.Contains(e.Error(), "同步失败") || !strings.Contains(e.Error(), "空槽")) {
					t.Fatal("missing storage explanation")
				}
				locked := b.data == nil
				rejectOp(t, d.Apply(id, st.Token, v.Ticket))
				if !locked {
					m.Disconnect()
					b.Lock()
				}
				check(t, b.Unlock())
				check(t, m.Connect(id, false))
				st, e = m.Status()
				check(t, e)
				rejectOp(t, d.Apply(id, st.Token, v.Ticket))
				rows, e := d.Recent(id, st.Token)
				check(t, e)
				state := "none"
				if len(rows) > 0 {
					state = rows[0].State
					if mode == "storage_after" && rows[0].Detail != recoveryReason("sync") {
						t.Fatal("missing durable reason")
					}
					if rows[0].RecoveryID != recoveryID(slot.Load().(string)) || mode != "focus_dispatch" && rows[0].ID != attempt.Load() || strings.HasPrefix(slot.Load().(string), rows[0].ID+"-") {
						t.Fatal("unexpected identifiers")
					}
				}
				t.Logf("mode=%s submitted=%d hello=%d locked=%t state=%s success=%t", mode, calls.Load(), delta, locked, state, success)
				if mode == "focus_dispatch" {
					// Revoking during channel open can tear down the transport. In that
					// case only the durable pending record survives and reads as unknown.
					select {
					case n := <-f.inputRead:
						if n != 0 {
							t.Fatal("bytes sent on lost foreground")
						}
						t.Log("commit bytes=0")
					case <-time.After(3 * time.Second):
						t.Fatal("no wire observation")
					}
					if success || calls.Load() != 0 || (state != fileRefused && state != fileUnknown) || delta != 1 {
						t.Fatal("dispatch after blur")
					}
					return
				}
				if len(rows) != int(calls.Load()) || calls.Load() > 1 {
					t.Fatal("records/replay")
				}
				if mode == "pre" || strings.HasPrefix(mode, "focus_") {
					if success || calls.Load() != 0 {
						t.Error("pending approval should be invalidated")
					}
					return
				}
				if calls.Load() != 1 || delta != 1 || success != (mode == "ok" || mode == "handoff") {
					t.Fatal("unexpected outcome")
				}
				want := fileUnknown
				if mode == "ok" || mode == "handoff" {
					want = fileVerified
				}
				if mode == "refused" {
					want = fileRefused
				}
				if state != want {
					t.Fatal("unexpected result")
				}
			})
		}
	}
}

func TestReview874MixedList(t *testing.T) {
	slot := func() string { return randomID() + "-" + digest(nil) }
	good := TrashItem{Slot: slot(), Name: "x.txt", Size: 3, At: 1}
	bad := TrashItem{Slot: slot(), Name: "y.txt", At: 0}
	dup := TrashItem{Slot: slot(), Name: "z.txt", At: 2}
	v, e := trashListing(testFolder, fileReply{Trash: []TrashItem{good, bad, dup, dup}, Truncated: true, Skipped: 1})
	check(t, e)
	if len(v.Trash) != 1 || v.Trash[0].Name != "x.txt" || v.Skipped != 4 || !v.Truncated {
		t.Fatal("partial listing")
	}
	data := []byte(`{"Trash":[{"Slot":"` + good.Slot + `","Name":"x.txt","Size":3,"At":1},{"At":"bad"},null]}`)
	var reply fileReply
	check(t, json.Unmarshal(data, &reply))
	v, e = trashListing(testFolder, reply)
	check(t, e)
	if len(v.Trash) != 1 || v.Skipped != 2 || v.Trash[0].RecoveryID != recoveryID(good.Slot) {
		t.Fatal("decode")
	}
}
func TestRecoveryLegacy(t *testing.T) {
	b := digest(nil)
	id := randomID()
	old := Event{At: 1, Target: id, Action: "隔离 · " + b[:16] + " · 恢复至原位置 · " + randomID(), Result: filePending}
	v := recoveryEvents(nil, []Event{old}, id, b)
	if len(v) != 1 || v[0].RecoveryID != "" || v[0].State != fileUnknown {
		t.Fatal("legacy")
	}
	a := randomID() + "-" + digest(nil)
	if recoveryID(a) == recoveryID(a[:33]+digest([]byte("version2"))) {
		t.Fatal("same nonce different versions")
	}
}
func TestRecoveryStorageReceipt(t *testing.T) {
	q0 := fileWire{Op: "quarantine", Attempt: randomID()}
	for _, bad := range []map[string]any{
		{"Attempt": q0.Attempt, "Error": "unknown", "Partial": true, "Reason": "untrusted"},
		{"Attempt": q0.Attempt, "Error": "unknown", "Partial": true, "Reason": "sync", "NotCommitted": true},
		{"Attempt": randomID(), "Error": "unknown", "Partial": true, "Reason": "sync"},
	} {
		p, e := json.Marshal(bad)
		check(t, e)
		if _, e = decodeCommit(p, q0); e != uncertainFile {
			t.Fatal("ambiguous diagnostic")
		}
	}

	for _, code := range []string{"sync", "space", "quota", "readonly"} {
		q := fileWire{Op: "quarantine", Attempt: randomID()}
		p, e := json.Marshal(map[string]any{"Error": code, "Partial": true, "Attempt": q.Attempt, "NotCommitted": true})
		check(t, e)
		_, e = decodeCommit(p, q)
		if _, ok := e.(*noFileCommit); !ok || !strings.Contains(e.Error(), "空槽") || !strings.Contains(e.Error(), numbers[code]) {
			t.Fatal("wrong storage classification")
		}
	}
}
