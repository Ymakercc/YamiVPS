package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Ymakercc/YamiVPS/internal/monitoring"
	"github.com/Ymakercc/YamiVPS/internal/security"
	sshclient "github.com/Ymakercc/YamiVPS/internal/ssh"
)

func TestMonitorProxyEOF(t *testing.T) {
	link := new(localLink)
	if monitorFailure(sshclient.ErrChannel, true, 255, link) != sshclient.ErrChannel {
		t.Fatal("no upstream evidence")
	}
	link.upstreamClosed.Store(true)
	for _, exit := range []int{255, 0xffffffff} {
		if monitorFailure(sshclient.ErrChannel, true, exit, link) != sshclient.ErrNetwork {
			t.Fatal("lost established stream not retried")
		}
		if monitorFailure(sshclient.ErrChannel, false, exit, link) != sshclient.ErrChannel || monitorFailure(sshclient.ErrChannel, true, exit, nil) != sshclient.ErrChannel {
			t.Fatal("unverified setup retry")
		}
		for _, cause := range []error{sshclient.ErrAuth, sshclient.ErrHost, security.ErrAgent, security.ErrKey, denied, sshclient.ErrRoute, unverifiedClient, monitoring.ErrFormat} {
			if monitorFailure(cause, true, exit, link) != cause {
				t.Fatal("unsafe retry classification")
			}
		}
	}
	if monitorFailure(sshclient.ErrChannel, true, 77, link) != sshclient.ErrChannel {
		t.Fatal("command rejection retried")
	}
	link.failed.Store(true)
	if monitorFailure(sshclient.ErrChannel, true, 255, link) != sshclient.ErrChannel {
		t.Fatal("unverified child retried")
	}
}

func TestFleetReadOnlyAndBounded(t *testing.T) {
	b, now := testBackend(t)
	if f := b.FleetSnapshot(); f.Locked || len(f.Rows) != 0 {
		t.Fatal("empty state")
	}
	for i := 0; i < 200; i++ {
		h := fixture()
		h.ID = randomID()
		h.Address = fmt.Sprintf("fleet-%d.example.invalid", i)
		b.data.Hosts = append(b.data.Hosts, saved{h, "test-pin"})
	}
	if _, err := b.Save(fixture()); err == nil {
		t.Fatal("profile cap")
	}
	for i, h := range b.data.Hosts[:5] {
		ctx, cancel := context.WithCancel(b.ctx)
		samples := make([]Sample, 1200)
		for n := range samples {
			samples[n] = Sample{At: now.Add(-time.Duration(1199-n) * 3 * time.Second).UnixMilli(), DiskAt: now.UnixMilli(), CPU: float64(i), Disk: 40, Memory: 20, Swap: &SwapUsage{Used: 1, Total: 3}, System: "internal-only"}
		}
		b.tabs[h.ID] = &tab{saved: h, Summary: Summary{Samples: samples, Status: "在线", Token: "secret-session", Message: "raw failure"}, connection: uint64(i + 1), ctx: ctx, stop: cancel}
	}
	// All operations below must stay on the local side of the dial boundary.
	if e := b.Connect(b.data.Hosts[5].ID); e == nil || len(b.tabs) != 5 {
		t.Fatal("sixth connection")
	}
	f := b.FleetSnapshot()
	if len(f.Rows) != 200 || !f.Rows[0].Fresh || f.Rows[0].CPU != 0 || f.Rows[5].Status != "未连接" {
		t.Fatal("membership")
	}
	if b.MeasureSSH(f.Rows[0].ID, 99) != stale {
		t.Fatal("wrong generation")
	}
	f.Rows[0].Swap.Used = 0
	if b.FleetSnapshot().Rows[0].Swap.Used != 1 {
		t.Fatal("mutation through view")
	}
	full, e := json.Marshal(b.State())
	check(t, e)
	brief, e := json.Marshal(f)
	check(t, e)
	t.Logf("200 profiles, 5 x 1200 samples: state=%d fleet=%d bytes", len(full), len(brief))
	if len(brief)*8 > len(full) || len(brief) > 80000 {
		t.Fatal("unbounded snapshot")
	}
	for _, s := range []string{"raw failure", "internal-only", "secret-session", "test-pin", "SHA256:", "example.invalid", "audit", "Token", "Samples"} {
		if strings.Contains(string(brief), s) {
			t.Fatalf("unexpected %s", s)
		}
	}
	for _, tab := range b.DesktopState().Tabs {
		if tab.Samples != nil {
			t.Fatal("background curve")
		}
	}
	for i := 0; i < 10; i++ {
		*now = now.Add(time.Second)
		if !b.FleetSnapshot().Rows[0].Fresh {
			t.Fatal("early expiry")
		}
	}
	*now = now.Add(time.Millisecond)
	if row := b.FleetSnapshot().Rows[0]; row.Fresh || row.Status != "数据过期" || row.Disk != -1 || row.Swap != nil || row.At == 0 {
		t.Fatal("stale metric", row)
	}
	if b.MeasureSSH(f.Rows[0].ID, 1) != stale {
		t.Fatal("stale probe")
	}
	*now = now.Add(5 * time.Minute)
	if g := b.FleetSnapshot(); !g.Locked || g.Rows != nil || b.data != nil {
		t.Fatal("poll bypassed idle lock")
	}
	if b.EnterFleet("", "") != locked || b.MeasureSSH("", 1) != locked || b.ConnectExtended("") != locked {
		t.Fatal("locked entry")
	}
}

func TestFleetInvalidatesApproval(t *testing.T) {
	b, now := testBackend(t)
	id, e := b.Save(fixture())
	check(t, e)
	ctx, end := context.WithCancel(b.ctx)
	job, stop := context.WithCancel(ctx)
	tab := &tab{saved: b.data.Hosts[0], Summary: Summary{Status: "在线", Token: "one", Until: now.Add(time.Minute).UnixMilli(), Watching: true}, ctx: ctx, stop: end, pending: true, cancelJob: stop}
	b.issueTicket(tab, &proposal{Approval: Approval{Expires: now.Add(time.Minute).UnixMilli()}})
	b.tabs[id] = tab
	b.active = id
	if b.EnterFleet(id, "stale") != stale || b.active != id || tab.ticket == nil {
		t.Fatal("stale transition")
	}
	check(t, b.EnterFleet(id, "one"))
	if b.active != "" || tab.Until != 0 || tab.Watching || tab.pending || tab.ticket != nil || job.Err() == nil || ctx.Err() != nil {
		t.Fatal("authority remained or stream stopped")
	}
	probe, stopProbe := context.WithCancel(ctx)
	tab.probeCancel = stopProbe
	check(t, b.Select(id))
	if b.match(id, "one") != nil || probe.Err() == nil {
		t.Fatal("stale token/probe")
	}
	b.quarantine(tab.saved)
	if len(b.tabs) != 0 || b.FleetSnapshot().Rows[0].Status != "身份异常" || b.Connect(id) != sshclient.ErrHost || b.ConnectExtended(id) != sshclient.ErrHost {
		t.Fatal("isolation bypass")
	}
}

func TestFleetParsing(t *testing.T) {
	now := time.Now()
	base := "YV2 " + strings.Repeat("a", 36) + " 500 250 1024 512 100 90 30 40 100 "
	parse := func(extra string) (Sample, monitoring.Counters, error) {
		return monitoring.Parse(base+extra+" Linux 6", monitoring.Counters{}, now)
	}
	for _, s := range []string{"- - 2", "0 1 1", "10 - 2", "-1 0 0"} {
		a, _, e := parse(s)
		if e != nil || a.Swap != nil || a.CPU != -1 || a.Up != -1 {
			t.Fatal("invalid optional counters", a, e)
		}
	}
	none, _, e := parse("0 0 66")
	check(t, e)
	if none.Swap == nil || none.Swap.Total != 0 || none.Disk != -1 {
		t.Fatal("absent swap or disk")
	}
	a, c, e := parse("100 0 12")
	check(t, e)
	if a.Swap.Used != 100 || a.DiskAt != now.Add(-12*time.Second).UnixMilli() {
		t.Fatal("full swap")
	}
	for _, s := range []string{"10 2", "10 2 101", "10 2 2 extra", strings.Repeat("a", 4096)} {
		if _, _, e = parse(s); e == nil {
			t.Fatal("malformed sample")
		}
	}
	c.CPU = 400
	c.Idle = 200
	c.RX = 20
	c.TX = 30
	for _, dt := range []time.Duration{-1, 0, 11 * time.Second} {
		a, _, e = monitoring.Parse(base+"0 0 1 Linux 6", c, now.Add(dt))
		check(t, e)
		if a.Up != -1 || a.Down != -1 || a.CPU != -1 {
			t.Fatal("bridged sample gap")
		}
	}
	c.CPU = 600
	a, _, e = monitoring.Parse(base+"0 0 1 Linux 6", c, now.Add(2*time.Second))
	check(t, e)
	if a.CPU != -1 || a.Up != 5 {
		t.Fatal("independent counter validity")
	}
}
