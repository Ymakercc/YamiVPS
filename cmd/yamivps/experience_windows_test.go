package main

import (
	"context"
	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/windows"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"
)

func TestExperienceLoginPolicy(t *testing.T) {
	for _, tc := range []struct {
		user, method string
		quick        bool
	}{
		{"viewer", "agent", true}, {"viewer", "password", false}, {"root", "agent", false}, {"root", "password", false},
	} {
		t.Run(tc.user+"-"+tc.method, func(t *testing.T) {
			m, f, id := mockManaged(t, "ok", tc.user, tc.method)
			root := tc.user == "root"
			prompts := 0
			confirm := m.confirm
			m.confirm = func(ctx context.Context, h ManagedProfile, fp string, first bool) bool {
				prompts++
				st, err := m.Status()
				if err != nil || st.Stage != "target" || !st.Pending || st.Token != "" || first != (prompts == 1) {
					t.Fatal("unbound prompt")
				}
				return confirm(ctx, h, fp, first)
			}
			check(t, m.Connect(id, root))
			st, e := m.Status()
			check(t, e)
			if len(st.Sessions) != 1 || st.Stage != "" || st.Until != st.Sessions[0].Until || (st.Until > 0) != root || prompts != 1 || f.hello.Load() != 1 {
				t.Fatal("first trust")
			}
			m.Disconnect()
			check(t, m.Connect(id, root))
			next, e := m.Status()
			check(t, e)
			if next.Token == "" || st.Token == next.Token || next.Sessions[0].Instance == st.Sessions[0].Instance {
				t.Fatal("stale grants")
			}
			want := 2
			if tc.quick {
				want = 1
			}
			if prompts != want || int(f.hello.Load()) != want {
				t.Fatal("wrong confirmation count")
			}
			if _, e = m.Read(id, st.Token, "overview", ""); e == nil {
				t.Fatal("old token")
			}
			if !root {
				check(t, m.Switch(id, next.Token, "", ""))
				m.b.mu.Lock()
				later := m.b.now().Add(35 * time.Minute)
				m.b.now = func() time.Time { return later }
				m.b.last = later // model an active workspace
				m.b.mu.Unlock()
				check(t, m.Switch("", "", id, next.Sessions[0].Instance))
				live, e := m.Status()
				check(t, e)
				if len(live.Sessions) != 1 || live.Until != 0 {
					t.Fatal("lost workspace connection")
				}
				_, e = m.Read(id, live.Token, "overview", "")
				check(t, e)
			}
			m.b.Lock()
			if m.Connect(id, root) == nil || f.connections.Load() != 4 {
				t.Fatal("locked connection")
			}
		})
	}
}

func TestExperienceQuickGuards(t *testing.T) {
	for _, mode := range []string{"background", "conflict", "hidden-before-sign", "lock-before-sign", "idle", "key-mismatch", "reopen"} {
		t.Run(mode, func(t *testing.T) {
			m, f, id := mockManaged(t, "ok", "viewer", "agent")
			check(t, m.Connect(id, false))
			m.Disconnect()
			m.confirm = func(context.Context, ManagedProfile, string, bool) bool { t.Fatal("unexpected prompt"); return false }
			switch mode {
			case "reopen":
				m.b.Lock()
				check(t, m.b.Unlock())
				check(t, m.Connect(id, false))
				if f.hello.Load() != 2 || f.signers.Load() != 2 {
					t.Fatal("repeat hello")
				}
				return
			case "background":
				m.front = func() bool { return false }
			case "idle":
				m.b.last = m.b.now().Add(-10 * time.Minute)
			case "conflict":
				m.b.data.Managed[0].Pin = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(mockKey(t).PublicKey())))
			default:
				signer := m.signer
				m.signer = func(c context.Context, s string) (ssh.Signer, func(), error) {
					switch mode {
					case "hidden-before-sign":
						m.front = func() bool { return false }
					case "lock-before-sign":
						m.b.Lock()
					case "key-mismatch":
						return mockKey(t), func() {}, nil
					}
					return signer(c, s)
				}
			}
			err := m.Connect(id, false)
			if (mode == "background" || mode == "hidden-before-sign") && err != errFocus {
				t.Fatalf("expected focus refusal, got %v", err)
			}
			if err == nil || f.asked.Load() != 0 || f.sends.Load() != 0 || f.hello.Load() != 1 {
				t.Fatal("ineligible quick connection")
			}
			if mode == "conflict" && (!m.b.isolated[id] || f.signers.Load() != 1) {
				t.Fatal("pin change")
			}
			if (mode == "background" || mode == "idle") && f.connections.Load() != 2 {
				t.Fatal("unexpected network")
			}
		})
	}
}
func TestExperiencePrivilegeExpiry(t *testing.T) {
	a := testShell(t, "viewer", "agent")
	key := a.open(t, "")
	b := a.b
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.managed
	end := s.shell.panes[key].until
	if end.Sub(b.now()) != 10*time.Minute {
		t.Fatal("shell lifetime")
	}
	s.ops.grants = map[string]time.Time{"a": end, "b": end.Add(time.Minute)}
	b.checkManaged(end)
	if s.shell.panes[key] != nil || len(s.ops.grants) != 1 || s.ctx.Err() != nil || b.managed != s {
		t.Fatal("privileges did not expire independently")
	}
}

func TestExperienceRemoteBoundaries(t *testing.T) {
	start := time.Now()
	if !previewLive(start, start.Add(29*time.Minute)) || previewLive(start, start.Add(30*time.Minute)) || previewLive(start, start.Add(-time.Second)) {
		t.Fatal("remote time limit")
	}
	remoteEnd.Store(start.Add(time.Minute).UnixMilli())
	defer remoteEnd.Store(0)
	for _, tc := range []struct{ user, method string }{{"root", "agent"}, {"viewer", "password"}} {
		m, f, id := mockManaged(t, "ok", tc.user, tc.method)
		if m.Connect(id, tc.user == "root") != remoteRestricted || f.connections.Load() != 0 {
			t.Fatal("sensitive remote prompt")
		}
	}
	m, _, id := mockManaged(t, "ok", "viewer", "agent")
	check(t, m.Connect(id, false))
	st, e := m.Status()
	check(t, e)
	if st.RemoteUntil <= 0 {
		t.Fatal("missing notice")
	}
	if _, e := (&ShellDesk{b: m.b}).Open(id, st.Token, "", "", 80, 24); e != remoteRestricted {
		t.Fatal("shell")
	}
	if _, e := (&FileDesk{b: m.b}).Propose(id, st.Token, FileDraft{Op: "upload"}); e != remoteRestricted {
		t.Fatal("upload")
	}
	if _, e := (&OpsDesk{b: m.b}).Review(id, st.Token, "", "allow"); e != remoteRestricted {
		t.Fatal("ops")
	}
}

// Sample the real Windows display affinity during initialization, before the
// synthetic modal is painted. Never click a live dialog or request credentials.
func TestExperienceNativeVisibility(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer remoteEnd.Store(0)
	var mode uint32
	var ok uintptr
	cb := windows.NewCallback(func(h, msg, w, l uintptr) uintptr {
		if msg != 0x110 {
			return dialogMessage(h, msg, w, l)
		}
		dialogMessage(h, msg, w, l)
		ok, _, _ = user.NewProc("GetWindowDisplayAffinity").Call(h, uintptr(unsafe.Pointer(&mode)))
		dialogMessage(h, 0x111, 2, 0)
		return 1
	})
	for _, tc := range []struct {
		remote, target, secret, details bool
		want                            uint32
	}{
		{false, true, false, false, 17}, {true, true, false, false, 0}, {true, false, true, false, 17}, {true, false, false, false, 17}, {true, true, true, false, 17}, {true, true, false, true, 17},
	} {
		remoteEnd.Store(0)
		if tc.remote {
			remoteEnd.Store(time.Now().Add(time.Minute).UnixMilli())
		}
		p := &credentialPrompt{ctx: context.Background(), entry: !tc.details, publicTarget: tc.target, secret: tc.secret, details: tc.details, action: "测试"}
		key := uintptr(promptSequence.Add(1))
		activePrompts.Store(key, p)
		tpl := p.template()
		mode = 999
		ok = 0
		user.NewProc("DialogBoxIndirectParamW").Call(0, uintptr(unsafe.Pointer(&tpl[0])), 0, cb, key)
		runtime.KeepAlive(tpl)
		activePrompts.Delete(key)
		if ok == 0 || mode != tc.want {
			t.Fatalf("affinity=%d expected=%d", mode, tc.want)
		}
	}
}

func TestExperienceDisabledOwner(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	name, _ := windows.UTF16PtrFromString("STATIC")
	makeWindow := func(parent uintptr) uintptr {
		w, _, err := user.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(name)), 0, 0x80000000, 0, 0, 100, 100, parent, 0, 0, 0)
		runtime.KeepAlive(name)
		if w == 0 {
			t.Fatal(err)
		}
		return w
	}
	destroy := user.NewProc("DestroyWindow")
	owner := makeWindow(0)
	defer destroy.Call(owner)
	current := func() uintptr { return owner }
	user.NewProc("EnableWindow").Call(owner, 0)
	if windowEnabled(owner) {
		t.Fatal("fixture")
	}
	recoverConsentOwner(owner, func() uintptr { return 0 })
	if windowEnabled(owner) {
		t.Fatal("stale owner")
	}
	k := uintptr(promptSequence.Add(1))
	activePrompts.Store(k, true)
	recoverConsentOwner(owner, current)
	activePrompts.Delete(k)
	if windowEnabled(owner) {
		t.Fatal("active prompt")
	}
	popup := makeWindow(owner)
	recoverConsentOwner(owner, current)
	destroy.Call(popup)
	if windowEnabled(owner) {
		t.Fatal("owned popup")
	}
	recoverConsentOwner(owner, current)
	if !windowEnabled(owner) {
		t.Fatal("owner remained disabled")
	}
}
