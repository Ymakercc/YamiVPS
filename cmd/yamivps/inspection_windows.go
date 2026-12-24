package main

import (
	"context"
	_ "embed"
	"errors"
	"maps"
	"strings"
	"time"

	"github.com/Ymakercc/YamiVPS/internal/app"
	sshclient "github.com/Ymakercc/YamiVPS/internal/ssh"
)

//go:embed scripts/inspection.sh
var inspectionScript string

const inspectionVersion = 1

type inspectionGrant struct {
	nonce     string
	scope     app.Scope
	expires   time.Time
	signature string
	cancel    context.CancelFunc
	consumed  bool
	result    *inspectionRecord
}
type InspectionPreview struct {
	Nonce string
	Saved *InspectionReport
}
type InspectionReport struct {
	At, ComparedTo int64
	Rows           []InspectionRow
	Redacted       string
}
type InspectionRow struct {
	Title, Status, Detail, Advice, Change, Previous string
}
type inspectionRecord struct {
	Version    int
	At         int64
	Signature  string
	Facts      [7]string
	Uses, Days int
}

func (d book) hasKey(key string) bool {
	for _, h := range d.Hosts {
		if h.Identity == key || h.AdminKey == key || h.FilesKey == key {
			return true
		}
	}
	return false
}
func (d book) pruneKeyDates() {
	for key := range d.KeyDates {
		if !d.hasKey(key) {
			delete(d.KeyDates, key)
		}
	}
}
func (d book) validInspections() bool {
	for key, at := range d.KeyDates {
		if key == "" || at <= 0 || !d.hasKey(key) {
			return false
		}
	}
	for id, r := range d.Inspections {
		found := false
		for _, h := range d.Hosts {
			if h.ID == id && h.Pin != "" && binding(h) == r.Signature {
				found = true
				break
			}
		}
		if !found || r.At <= 0 || r.Version != inspectionVersion || !r.valid() {
			return false
		}
	}
	return true
}
func (t *tab) clearInspection() {
	if g := t.inspection; g != nil && g.cancel != nil {
		g.cancel()
	}
	t.inspection = nil
}
func (b *Backend) inspectionTarget(id, token string) *tab {
	t := b.match(id, token)
	if t == nil || token == "" || b.isolated[id] || t.Pin == "" || !t.fresh(b.now()) {
		return nil
	}
	i := b.index(id)
	if i < 0 || binding(b.data.Hosts[i]) != binding(t.saved) {
		return nil
	}
	return t
}
func (b *Backend) PreviewInspection(id, token string) (InspectionPreview, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.inspectionTarget(id, token)
	if t == nil || t.inspection != nil && t.inspection.cancel != nil {
		return InspectionPreview{}, stale
	}
	g := &inspectionGrant{nonce: randomID(), scope: b.scope(t), signature: binding(t.saved), expires: b.now().Add(2 * time.Minute)}
	t.inspection = g
	p := InspectionPreview{Nonce: g.nonce}
	if r, ok := b.data.Inspections[id]; ok && r.Signature == g.signature && r.Version == inspectionVersion {
		view := r.report(nil)
		p.Saved = &view
	}
	return p, nil
}
func (b *Backend) CancelInspection(id, token, nonce string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if t := b.match(id, token); t != nil && t.inspection != nil && t.inspection.nonce == nonce {
		t.clearInspection()
	}
}
func (b *Backend) inspectionSession(id, token, nonce string) *tab {
	t := b.inspectionTarget(id, token)
	if t == nil {
		return nil
	}
	g := t.inspection
	if g == nil || g.nonce != nonce || g.scope != b.scope(t) || g.signature != binding(t.saved) {
		return nil
	}
	return t
}

func (b *Backend) RunInspection(id, token, nonce string) (InspectionReport, error) {
	return b.runInspection(id, token, nonce, readInspection)
}

// Abort both streams on overflow instead of continuing to drain a noisy endpoint.
type inspectionLimit struct {
	*limited
	stop context.CancelFunc
}

func (o inspectionLimit) Write(p []byte) (int, error) {
	n, err := o.limited.Write(p)
	if o.buf.Len() >= o.n {
		o.stop()
	}
	return n, err
}
func readInspection(parent context.Context, h saved) (string, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	if ctx.Err() != nil {
		return "", stale
	}
	cmd := strings.TrimSpace(strings.ReplaceAll(inspectionScript, "\r", ""))
	ch, err := dial(ctx, h, "query", "export LC_ALL=C SYSTEMD_COLORS=0; "+cmd)
	if err != nil {
		return "", err
	}
	defer ch.cleanup()
	out := inspectionLimit{&limited{n: 4097}, cancel}
	ch.cmd.Stdout = out
	ch.cmd.Stderr = inspectionLimit{ch.diag, cancel}
	err = ch.run()
	if err != nil && ch.failure() == sshclient.ErrHost {
		return "", sshclient.ErrHost
	}
	if ctx.Err() != nil {
		return "", unitAccessErr
	}
	if err != nil {
		return "", ch.failure()
	}
	return strings.TrimSuffix(out.buf.String(), "\n"), nil
}
func (b *Backend) runInspection(id, token, nonce string, read func(context.Context, saved) (string, error)) (InspectionReport, error) {
	b.mu.Lock()
	t := b.inspectionSession(id, token, nonce)
	if t == nil || t.inspection.consumed || !b.now().Before(t.inspection.expires) {
		b.mu.Unlock()
		return InspectionReport{}, stale
	}
	g := t.inspection
	g.consumed = true
	if b.busy || b.checking || t.pending || t.ticket != nil || t.probeCancel != nil || t.autoCancel != nil || b.probes >= 2 {
		b.mu.Unlock()
		return InspectionReport{}, errors.New("通道正忙，请稍后重新预览")
	}
	h := t.saved
	ctx, cancel := context.WithTimeout(t.ctx, 30*time.Second)
	defer cancel()
	t.pending, g.cancel = true, cancel
	b.probes++
	b.mu.Unlock()

	raw, err := read(ctx, h)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.probes--
	g.cancel = nil
	if !b.running() || b.tabs[id] != t || t.connection != g.scope.Connection {
		return InspectionReport{}, stale
	}
	if t.Token == token {
		t.pending = false
	}
	if err == sshclient.ErrHost {
		b.quarantine(h)
		_ = b.audit(id, "只读巡检", "指纹异常")
		return InspectionReport{}, sshclient.ErrHost
	}
	if ctx.Err() != nil || b.inspectionSession(id, token, nonce) != t || t.inspection != g {
		return InspectionReport{}, stale
	}
	if err != nil {
		return InspectionReport{}, errors.New("日常只读通道未完成巡检，未切换身份")
	}
	now := b.now()
	r := inspectionRecord{Version: inspectionVersion, At: now.UnixMilli(), Signature: g.signature, Days: -1}
	for _, other := range b.data.Hosts {
		for _, key := range []string{other.Identity, other.FilesKey, other.AdminKey} {
			if key == h.Identity {
				r.Uses++
			}
		}
	}
	if at := b.data.KeyDates[h.Identity]; at > 0 && at <= r.At {
		r.Days = int((r.At - at) / 86400000)
	}
	parts := strings.Split(raw, "\n")
	if len(parts) != len(r.Facts) {
		return InspectionReport{}, unitAccessErr
	}
	copy(r.Facts[:], parts)
	if !r.valid() {
		return InspectionReport{}, unitAccessErr
	}
	g.result = &r
	prev := b.data.Inspections[id]
	return r.report(&prev), nil
}

// Only the backend's last validated result may be retained, never a WebView payload.
func (b *Backend) RetainInspection(id, token, nonce string, keep bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.inspectionSession(id, token, nonce)
	if t == nil || b.busy || t.inspection.cancel != nil {
		return stale
	}
	g := t.inspection
	d := b.data.book
	d.Inspections = maps.Clone(d.Inspections)
	if keep {
		if g.result == nil {
			return stale
		}
		if d.Inspections == nil {
			d.Inspections = map[string]inspectionRecord{}
		}
		d.Inspections[id] = *g.result
	} else {
		if _, ok := d.Inspections[id]; !ok {
			return stale
		}
		delete(d.Inspections, id)
	}
	if b.data.save(d) != nil {
		return unavailable
	}
	return nil
}
