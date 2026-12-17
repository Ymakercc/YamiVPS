package main

import (
	sshclient "github.com/Ymakercc/YamiVPS/internal/ssh"

	"bytes"
	"context"
	"crypto/ed25519"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/Ymakercc/YamiVPS/internal/security"
)

// Replay only rejected intents. The remote target, agent and Hello are never opened.
func TestSessionBoundaryMatrix(t *testing.T) {
	for _, tc := range []string{"other-host", "wrong-token", "expired", "cancel", "switched", "reconnected", "locked"} {
		t.Run(tc, func(t *testing.T) {
			b, now := testBackend(t)
			id, err := b.Save(fixture())
			check(t, err)
			other, err := b.Save(fixture())
			check(t, err)
			for i, h := range []string{id, other} {
				ctx, cancel := context.WithCancel(b.ctx)
				b.tabs[h] = &tab{Summary: Summary{Status: "在线", Token: randomID()}, saved: b.data.Hosts[i], ctx: ctx, stop: cancel}
			}
			b.active = id
			current := b.tabs[id]
			ctx, cancel := context.WithCancel(current.ctx)
			defer cancel()
			current.cancelJob = cancel
			b.issueTicket(current, &proposal{Approval: Approval{Code: "one", Expires: now.Add(time.Second).UnixMilli()}, ctx: ctx})
			target, token := id, current.Token
			switch tc {
			case "other-host":
				target = other
			case "wrong-token":
				token = b.tabs[other].Token
			case "expired":
				*now = now.Add(time.Second)
			case "cancel":
				b.CancelAction(id, token)
			case "switched":
				check(t, b.Select(other))
				check(t, b.Select(id))
			case "reconnected":
				b.resetForRetry(current)
			case "locked":
				b.Lock()
			}
			for range 2 {
				if _, e := b.CommitAction(target, token, "one"); e != stale {
					t.Fatalf("invalid ticket accepted: %v", e)
				}
			}
			if current.pending || b.data != nil && len(b.data.Changes) != 0 {
				t.Fatal("unexpected write intent")
			}
			if tc != "wrong-token" && tc != "other-host" && (ctx.Err() == nil || current.ticket != nil) {
				t.Fatal("ticket survived revocation")
			}
		})
	}
}

func TestLateTerminalConfirmation(t *testing.T) {
	b, _ := testBackend(t)
	id, e := b.Save(fixture())
	check(t, e)
	ctx, stop := context.WithCancel(b.ctx)
	h := b.data.Hosts[0]
	h.Admin = "synthetic"
	b.tabs[id] = &tab{Summary: Summary{Status: "在线", Token: "first"}, saved: h, ctx: ctx, stop: stop}
	b.active = id
	calls := 0
	b.verify = func(context.Context) bool { calls++; b.Lock(); return true }
	if _, e = b.OpenTerminal(id, "first", 80, 25); e != denied || calls != 1 || b.data != nil || ctx.Err() == nil {
		t.Fatal("late confirmation escaped lock")
	}
}

// Inspect the prepared command only. Do not start the process or touch the Agent.
func TestPreparedIdentityMatrix(t *testing.T) {
	keys := make([]ssh.PublicKey, 4)
	for i := range keys {
		pub, _, err := ed25519.GenerateKey(nil)
		check(t, err)
		keys[i], err = ssh.NewPublicKey(pub)
		check(t, err)
	}
	profile := fixture()
	profile.ID = randomID()
	profile.Identity = ssh.FingerprintSHA256(keys[0])
	profile.FilesUser, profile.FilesKey = "files", ssh.FingerprintSHA256(keys[1])
	profile.Admin, profile.AdminKey = "maint", ssh.FingerprintSHA256(keys[2])
	h := saved{Profile: profile, Pin: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(keys[3])))}
	for _, x := range []struct {
		mode, user string
		index      int
	}{
		{"query", "audit", 0}, {"sftp", "files", 1}, {"manage", "maint", 2}, {"writefiles", "maint", 2}, {"pty", "maint", 2},
	} {
		t.Run(x.mode, func(t *testing.T) {
			others := slices.Delete(slices.Clone(keys), x.index, x.index+1)
			if c, e := newChannel(context.Background(), h, x.mode, "", others); e != security.ErrKey || c != nil {
				t.Fatal("identity fallback")
			}
			ch, e := newChannel(context.Background(), h, x.mode, "", keys)
			check(t, e)
			defer ch.cleanup()
			if ch.cmd.Process != nil || ch.link != nil {
				t.Fatal("unexpected dispatch")
			}
			args := ch.cmd.Args
			i := slices.Index(args, "-l")
			if i < 0 || args[i+1] != x.user || !slices.Contains(args, "IdentitiesOnly=yes") || !slices.Contains(args, "PasswordAuthentication=no") {
				t.Fatal("role")
			}
			got, e := os.ReadFile(filepath.Join(ch.dir, "identity.pub"))
			check(t, e)
			if !bytes.Equal(got, ssh.MarshalAuthorizedKey(keys[x.index])) {
				t.Fatal("incorrect key")
			}
			pin, e := os.ReadFile(filepath.Join(ch.dir, "known_hosts"))
			check(t, e)
			if string(pin) != "yv-"+h.ID+" "+h.Pin+"\n" {
				t.Fatal("pin")
			}
		})
	}
}

func TestHardFailurePrecedesWatchdog(t *testing.T) {
	zero := 0
	if e := streamOutcome(nil, sshclient.ErrHost, false, false, false, RecoveryInfo{ExitCode: &zero}); e == sshclient.ErrHost || sshclient.RetryDelay(0, e) > 0 {
		t.Fatal("remote text misclassified")
	}

	for _, v := range []struct {
		cause                    error
		exit                     int
		truncated, killed, retry bool
	}{
		{sshclient.ErrHost, 255, false, false, false}, {sshclient.ErrAuth, 255, false, false, false}, {sshclient.ErrCommand, 77, false, false, false},
		{unverifiedClient, 255, false, false, false}, {sshclient.ErrNetwork, 255, true, false, false}, {sshclient.ErrChannel, 1, false, false, false},
		{sshclient.ErrChannel, 0, false, false, false}, {sshclient.ErrNetwork, 77, false, true, false}, {sshclient.ErrChannel, 1, false, true, true},
	} {
		for _, readErr := range []error{nil, sshclient.ErrNetwork} {
			result := streamOutcome(readErr, v.cause, v.exit != 0, true, v.killed, RecoveryInfo{Truncated: v.truncated, ExitCode: &v.exit, Sampled: false, UpstreamClosed: true})
			if (sshclient.RetryDelay(0, result) > 0) != v.retry || (v.cause == sshclient.ErrHost && result != v.cause) {
				t.Fatal(v, result)
			}
		}
	}
	for _, e := range []error{security.ErrAgentDisabled, security.ErrAgentStopped, security.ErrAgentMissing, security.ErrUntrustedAgent} {
		if issueCode(e) != "key" {
			t.Fatal(e)
		}
	}
}
func TestConflictBeforeConsent(t *testing.T) {
	b, _ := testBackend(t)
	id, e := b.Save(fixture())
	check(t, e)
	other, e := b.Save(fixture())
	check(t, e)
	pin := func() string {
		pub, _, e := ed25519.GenerateKey(nil)
		check(t, e)
		key, e := ssh.NewPublicKey(pub)
		check(t, e)
		return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	}
	old, next := pin(), pin()
	b.data.Hosts[0].Pin = old
	b.verify = func(context.Context) bool { t.Fatal("prompt before quarantine"); return false }
	_, err := b.inspectWith(id, fingerprint(next), func(context.Context, saved) (string, error) {
		b.data.Hosts[0].Name = "rename"
		b.selectTab(other)
		return next, nil
	})
	if err != sshclient.ErrHost || !b.isolated[id] || !b.isolated[other] || b.data.Hosts[0].Pin != old {
		t.Fatal("conflict not contained")
	}
}
func TestConflictDuringConsent(t *testing.T) {
	b, _ := testBackend(t)
	id, err := b.Save(fixture())
	check(t, err)
	other, err := b.Save(fixture())
	check(t, err)
	pin := func() string {
		pub, _, err := ed25519.GenerateKey(nil)
		check(t, err)
		key, err := ssh.NewPublicKey(pub)
		check(t, err)
		return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	}
	old, next := pin(), pin()
	b.data.Hosts[0].Pin = old
	probe := func(context.Context, saved) (string, error) { return old, nil }
	b.verify = func(context.Context) bool {
		_, err := b.inspectWith(id, "", func(context.Context, saved) (string, error) { return next, nil })
		if err != sshclient.ErrHost || !b.isolated[id] || !b.isolated[other] {
			t.Fatal("missing conflict")
		}
		return true
	}
	for i := 0; i < 2; i++ {
		_, err := b.inspectWith(other, fingerprint(old), probe)
		if err != stale || !b.isolated[other] || !b.isolated[id] || b.data.Hosts[1].Pin != "" {
			t.Fatal("stale consent cleared isolation")
		}
	}
	b.verify = func(context.Context) bool {
		p := b.data.Hosts[1].Profile
		changed := p
		changed.Port++
		_, err := b.Save(changed)
		check(t, err)
		_, err = b.Save(p)
		check(t, err)
		return true
	}
	_, err = b.inspectWith(other, fingerprint(old), probe)
	if err != stale || b.data.Hosts[1].Pin != "" {
		t.Fatal("consent survived endpoint change and restoration")
	}
	b.verify = func(context.Context) bool { return true }
	_, err = b.inspectWith(other, fingerprint(old), probe)
	check(t, err)
	if b.isolated[other] || !b.isolated[id] || b.data.Hosts[1].Pin != old {
		t.Fatal("fresh consent must be scoped to the selected profile")
	}
}

func TestOfflineStaleTransfer(t *testing.T) {
	b, _ := testBackend(t)
	id, err := b.Save(fixture())
	check(t, err)
	backup, err := b.BackupConfig()
	check(t, err)
	h := b.data.Hosts[0]
	job := transfer{ID: randomID(), Host: id, Signature: binding(h), Local: filepath.Join(b.dir, "local.txt"), Remote: "/home/audit/remote.txt", Size: 12, At: b.now().UnixMilli()}
	if !job.valid(h) {
		t.Fatal("invalid fixture")
	}
	check(t, os.WriteFile(job.part(), []byte("partial"), 0600))
	check(t, b.addTransfer(job))
	rows, err := b.StaleTransfers()
	check(t, err)
	if len(rows) != 0 || b.ForgetStaleTransfer(job.ID, "") != stale {
		t.Fatal("active binding exposed")
	}
	p := h.Profile
	p.Port = 2222
	_, err = b.Save(p)
	check(t, err)
	if len(b.State().Transfers) != 0 || b.RestoreConfig(backup) == nil {
		t.Fatal("wrong binding or unsafe restore")
	}
	rows, err = b.StaleTransfers()
	check(t, err)
	if len(rows) != 1 || rows[0].ID != job.ID || rows[0].Profile != h.Name || rows[0].Revision == "" {
		t.Fatal("stale record missing")
	}
	forget := func() error { return b.ForgetStaleTransfer(job.ID, rows[0].Revision) }
	b.verify = func(context.Context) bool { return false }
	if forget() != denied || len(b.data.Transfers) != 1 {
		t.Fatal("cancel ignored")
	}
	b.verify = func(context.Context) bool {
		_, err := b.Save(h.Profile)
		check(t, err)
		return true
	}
	if forget() != stale || len(b.data.Transfers) != 1 {
		t.Fatal("rebound during confirmation")
	}
	_, err = b.Save(p)
	check(t, err)
	b.verify = func(context.Context) bool { b.Lock(); return true }
	if forget() != denied {
		t.Fatal("locked during confirmation")
	}
	if _, err = b.StaleTransfers(); err != locked {
		t.Fatal("locked record disclosure")
	}
	b.verify = func(context.Context) bool { return true }
	check(t, b.Unlock())
	if len(b.data.Transfers) != 1 || b.ForgetStaleTransfer(job.ID, "wrong") != stale {
		t.Fatal("revision mismatch")
	}
	second := job
	second.ID = randomID()
	check(t, b.addTransfer(second))
	check(t, forget())
	if len(b.data.Transfers) != 1 || b.data.Transfers[0] != second || forget() != stale {
		t.Fatal("wrong transfer removed")
	}
	rows, err = b.StaleTransfers()
	check(t, err)
	check(t, b.ForgetStaleTransfer(second.ID, rows[0].Revision))
	b.Lock()
	check(t, b.Unlock())
	if len(b.data.Transfers) != 0 || len(b.data.Hosts) != 1 {
		t.Fatal("unexpected persistence")
	}
	check(t, b.RestoreConfig(backup))
	buf, err := os.ReadFile(job.part())
	check(t, err)
	if string(buf) != "partial" {
		t.Fatal("partial file affected")
	}
}

func TestReadRevocation(t *testing.T) {
	for _, mode := range []string{"retry", "overview", "other"} {
		t.Run(mode, func(t *testing.T) {
			b, _ := testBackend(t)
			id, e := b.Save(fixture())
			check(t, e)
			other, e := b.Save(fixture())
			check(t, e)
			ctx, stop := context.WithCancel(b.ctx)
			x := &tab{saved: b.data.Hosts[0], ctx: ctx, stop: stop, Summary: Summary{Status: "在线", Token: "first"}}
			b.active = id
			b.tabs[id] = x
			r, e := b.claim(id, "first")
			check(t, e)
			switch mode {
			case "retry":
				b.resetForRetry(x)
			case "overview":
				b.selectTab("")
			case "other":
				b.selectTab(other)
			}
			if r.ctx.Err() == nil || ctx.Err() != nil {
				t.Fatal("incorrect read cancellation")
			}
			if _, err := execute(r, ""); err != stale {
				t.Fatal("read continued")
			}
			if b.finish(x, "first", "test", nil) != stale {
				t.Fatal("accepted stale result")
			}
			if b.finish(x, "first", "test", sshclient.ErrHost) != sshclient.ErrHost || !b.isolated[other] || ctx.Err() == nil {
				t.Fatal("lost host conflict")
			}
		})
	}
}

// Pre-fix versions allowed root only as the independent management role.
// Build that state through the local store, never through the live Agent.
func legacyManagementProfile() Profile {
	h := fixture()
	h.Admin, h.AdminKey = "root", "SHA256:"+strings.Repeat("B", 43)
	h.ServiceAccess, h.ContainerAccess = "demo.service", "demo"
	return h
}

func TestRejectRootProfiles(t *testing.T) {
	b, _ := testBackend(t)
	id, err := b.Save(fixture())
	check(t, err)
	before := bookDigest(b.data.book)
	for _, role := range []string{"daily", "files", "management"} {
		p := legacyManagementProfile()
		switch role {
		case "daily":
			p.User, p.Admin = "root", "operator"
		case "files":
			p.FilesUser, p.FilesKey, p.Admin = "root", "SHA256:"+strings.Repeat("C", 43), "operator"
		}
		for _, p.ID = range []string{"", id} {
			if _, err := b.Save(p); err != rootAccount {
				t.Fatal(role, "saved root")
			}
			if _, err := b.Preflight(p); err != rootAccount {
				t.Fatal(role, "preflight did not reject locally")
			}
		}
		if _, err := normalizeStored(p); (err == nil) != (role == "management") {
			t.Fatal(role, "unexpected legacy policy")
		}
	}
	if bookDigest(b.data.book) != before {
		t.Fatal("rejected save changed the workspace")
	}
}

func TestLegacyRootManagementBlocked(t *testing.T) {
	b, now := testBackend(t)
	h := legacyManagementProfile()
	h.ID = randomID()
	ctx, stop := context.WithCancel(b.ctx)
	session := &tab{Summary: Summary{Status: "在线", Token: "local"}, saved: saved{Profile: h}, ctx: ctx, stop: stop}
	b.tabs[h.ID], b.active = session, h.ID
	b.verify = func(context.Context) bool { t.Fatal("disabled role reached Hello"); return false }
	if _, err := b.OpenTerminal(h.ID, session.Token, 80, 24); err != denied {
		t.Fatal("terminal", err)
	}
	if _, err := b.ReviewFiles(h.ID, session.Token, ""); err != restricted {
		t.Fatal("directory", err)
	}
	for _, r := range []Intent{
		{Kind: "service", Action: "restart", Target: "demo.service"},
		{Kind: "container", Action: "restart", Target: strings.Repeat("a", 64)},
		{Kind: "file", Action: "new", Target: "/home/root/YamiVPS", Name: "demo.txt"},
		{Kind: "file", Action: "resumeUpload", Ref: randomID()},
	} {
		if _, err := b.PrepareAction(h.ID, session.Token, r); err != restricted {
			t.Fatal(r.Action, err)
		}
	}
	if b.busy || session.pending || session.ticket != nil || session.terminal != nil {
		t.Fatal("blocked operation left state")
	}
	// Even a previously issued proposal must not survive the dispatch check.
	job, cancel := context.WithCancel(ctx)
	defer cancel()
	session.cancelJob = cancel
	b.issueTicket(session, &proposal{Approval: Approval{Code: "old", Expires: now.Add(time.Second).UnixMilli()}, ctx: job, req: Intent{Kind: "service", Action: "restart", Target: "demo.service"}})
	if _, err := b.CommitAction(h.ID, session.Token, "old"); err != restricted || job.Err() == nil || session.ticket != nil || len(b.data.Changes) != 0 {
		t.Fatal("stale management grant")
	}
}

func TestLegacyRootChannels(t *testing.T) {
	keys := make([]ssh.PublicKey, 4)
	for i := range keys {
		pub, _, err := ed25519.GenerateKey(nil)
		check(t, err)
		keys[i], err = ssh.NewPublicKey(pub)
		check(t, err)
	}
	h := saved{Profile: legacyManagementProfile(), Pin: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(keys[3])))}
	h.ID = randomID()
	h.Identity, h.AdminKey = ssh.FingerprintSHA256(keys[0]), ssh.FingerprintSHA256(keys[1])
	for _, mode := range []string{"pty", "manage", "writefiles"} {
		if _, _, err := h.channelIdentity(mode); err != restricted {
			t.Fatal("role gate", mode)
		}
		ch, err := newChannel(context.Background(), h, mode, "", keys)
		if ch != nil {
			ch.cleanup()
			t.Fatal("management channel created", mode)
		}
		if err != restricted {
			t.Fatal("unexpected failure", mode, err)
		}
	}
	for _, tc := range []struct{ mode, user string }{{"query", "audit"}, {"sftp", "audit"}, {"sftp", "files"}} {
		if tc.user == "files" {
			h.FilesUser, h.FilesKey = "files", ssh.FingerprintSHA256(keys[2])
		}
		ch, err := newChannel(context.Background(), h, tc.mode, "", keys)
		check(t, err)
		args := ch.cmd.Args
		ch.cleanup()
		i := slices.Index(args, "-l")
		if ch.cmd.Process != nil || i < 0 || args[i+1] != tc.user {
			t.Fatal(tc.mode, "daily role changed")
		}
	}
}

func TestLegacyRootRecoveryAndRebind(t *testing.T) {
	src, dst, now := migrationPair(t)
	h := legacyManagementProfile()
	h.ID = src.data.Hosts[0].ID
	d := src.data.book
	d.Hosts[0].Profile = h
	check(t, src.data.save(d))
	src.Lock()
	review, err := dst.PreviewM6()
	check(t, err)
	check(t, dst.ImportM6(review.Ticket, false))
	assertDisabled := func() {
		t.Helper()
		got := dst.data.Hosts[0]
		if got.Admin != "root" || got.AdminKey != h.AdminKey || got.canManage() || got.Pin != "" || got.ServiceAccess != "" || got.ContainerAccess != "" || len(dst.tabs) != 0 {
			t.Fatal("legacy binding was lost or activated")
		}
	}
	assertDisabled()
	id, err := dst.BackupConfig()
	check(t, err)
	change := h
	change.Admin, change.AdminKey = "operator", "SHA256:"+strings.Repeat("D", 43)
	_, err = dst.Save(change)
	check(t, err)
	r, err := dst.PreviewRestore(id)
	check(t, err)
	check(t, dst.RestoreReviewed(id, r.Revision))
	dst.Lock()
	check(t, dst.Unlock())
	assertDisabled()
	// Reproduce an in-place legacy workspace with old allowlists and an active tab.
	d = dst.data.book
	d.Hosts[0].Profile = h
	check(t, dst.data.save(d))
	ctx, stop := context.WithCancel(dst.ctx)
	s := &tab{Summary: Summary{Token: "old", Status: "在线"}, saved: dst.data.Hosts[0], ctx: ctx, stop: stop}
	dst.tabs[h.ID], dst.active = s, h.ID
	dst.issueTicket(s, &proposal{Approval: Approval{Code: "old", Expires: now.Add(time.Second).UnixMilli()}, ctx: ctx})
	_, err = dst.Save(change)
	check(t, err)
	got := dst.data.Hosts[0]
	if !got.canManage() || got.Admin != change.Admin || got.AdminKey != change.AdminKey || got.ServiceAccess != "" || got.ContainerAccess != "" || s.ticket != nil || ctx.Err() == nil || len(dst.tabs) != 0 {
		t.Fatal("rebind did not revoke old authority")
	}
}
