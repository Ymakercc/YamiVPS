package main

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestInspectionWire(t *testing.T) {
	if os.Getenv("YAMI_M85_WSL") != "1" {
		t.Skip("opt-in synthetic Linux fixtures")
	}
	a := pythonOperations(t, "../../tests/m85_inspect.py")
	for _, kind := range []string{"interfaces", "listeners", "firewall"} {
		v, e := a.Inspect(a.id, a.token, kind)
		check(t, e)
		if !v.valid(kind) || v.Partial {
			t.Fatal(kind)
		}
		switch kind {
		case "interfaces":
			if len(v.Interfaces) != 1 || v.Interfaces[0].Received != "123" {
				t.Fatal("traffic")
			}
		case "listeners":
			if len(v.Sockets) != 3 || v.Sockets[1].Address != "::1" {
				t.Fatal("listeners")
			}
		case "firewall":
			if len(v.Chains) != 1 || v.Chains[0].Rules != 4 {
				t.Fatal("summary")
			}
		}
	}
	if a.f.pty.Load() != 0 || a.f.sends.Load() != 1 {
		t.Fatal("new auth or terminal")
	}
}
func TestInspectionNeverExecutesPlan(t *testing.T) {
	a := setupOps(t)
	row := a.one(t, "services")
	ticket := a.plan(t, row, "allow")
	sends := 0
	a.run = func(_ context.Context, _ *ssh.Client, q opWire) (opReply, error) {
		sends++
		if q != (opWire{Kind: "firewall", Mode: "inspect", UID: "0", User: "root"}) {
			t.Fatal("unexpected request")
		}
		return opReply{Snapshot: json.RawMessage(`{"Kind":"firewall","Chains":[]}`)}, nil
	}
	for _, bad := range []string{"", "allow", "reboot", "shutdown", "firewall\n", "firewall apply", "apply", "deny", "plan", "listeners;"} {
		if _, e := a.Inspect(a.id, a.token, bad); e == nil {
			t.Fatal("kind")
		}
		if _, e := a.Review(a.id, a.token, row.Key, "firewall-"+bad); e == nil {
			t.Fatal("action")
		}
		if _, e := a.List(a.id, a.token, bad); e == nil {
			t.Fatal("list")
		}
	}
	if _, e := a.Inspect(a.id, "other", "firewall"); e == nil || sends != 0 {
		t.Fatal("unauthorized channel")
	}
	if _, e := a.Inspect(a.id, a.token, "firewall"); e != nil {
		t.Fatal(e)
	}
	if _, e := a.Apply(a.id, a.token, ticket); e == nil {
		t.Fatal("replay")
	}
	if _, e := a.Review(a.id, a.token, row.Key, "allow"); e == nil || sends != 1 {
		t.Fatal("stale target")
	}
}
func TestInspectionCancellation(t *testing.T) {
	a := setupOps(t)
	entered := make(chan struct{})
	done := make(chan error, 1)
	a.run = func(ctx context.Context, _ *ssh.Client, q opWire) (opReply, error) {
		close(entered)
		<-ctx.Done()
		return opReply{Snapshot: json.RawMessage(`{"Kind":"listeners","Sockets":[]}`)}, nil
	}
	go func() { _, e := a.Inspect(a.id, a.token, "listeners"); done <- e }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("start timeout")
	}
	if _, e := a.Inspect(a.id, a.token, "interfaces"); e == nil {
		t.Fatal("parallel request")
	}
	a.Cancel(a.id, a.token)
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("accepted late reply")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("not cancelled")
	}
	if a.b.managed.reading || a.b.managed.ops.cancel != nil {
		t.Fatal("busy after cancellation")
	}
}
func TestInspectionRejectsUntrustedData(t *testing.T) {
	for _, text := range []string{
		`{"Kind":"interfaces","Interfaces":[{"Name":"eth0","Received":"18446744073709551616","Sent":"0","RxErrors":"0","TxErrors":"0"}]}`,
		`{"Kind":"listeners","Sockets":[{"Protocol":"TCP","Port":65536,"Address":"::"}]}`,
		`{"Kind":"listeners","Sockets":[{"Protocol":"UDP","Port":53,"Address":"::1","Pid":34,"Process":"<script>"}]}`,
		`{"Kind":"listeners","Sockets":[{"Protocol":"TCP","Port":22,"Address":"::1%spoof"}]}`,
		`{"Kind":"listeners","Sockets":[],"Actions":["restart"]}`,
		`{"Kind":"firewall","Chains":[{"Table":"x","Chain":"input\u202e","Family":"inet"}]}`,
		`{"Kind":"firewall","Chains":[{"Table":"x","Chain":"input","Family":"inet","Rules":0,"Drop":1}]}`,
		`{"Kind":"firewall","Sockets":[],"Chains":[]}`,
		`{"Kind":"firewall"}`,
		`{"Kind":"firewall","Chains":[]}{}`,
	} {
		var h struct{ Kind string }
		_ = json.Unmarshal([]byte(text), &h)
		if _, e := decodeInspection(h.Kind, opReply{Snapshot: json.RawMessage(text)}); e == nil {
			t.Fatal("accepted unsafe snapshot")
		}
	}
	if _, e := decodeInspection("interfaces", opReply{Snapshot: json.RawMessage(`{"Kind":"listeners","Sockets":[]}`)}); e == nil {
		t.Fatal("wrong view")
	}
}
func TestInspectionLogSourcesReadOnly(t *testing.T) {
	a := setupOps(t)
	for _, kind := range []string{"services", "docker"} {
		r := a.one(t, "logs-"+kind)
		if len(r.Actions) != 0 || r.Allowed || a.logs.Load() != 0 {
			t.Fatal("implicit read or grant")
		}
		for _, action := range []string{"allow", "stop", "restart"} {
			if _, e := a.Review(a.id, a.token, r.Key, action); e == nil {
				t.Fatal("allowed from logs")
			}
		}
		if _, e := a.Logs(a.id, a.token, r.Key, 30); e == nil || a.logs.Load() != 0 {
			t.Fatal("invalid window")
		}
		_, e := a.Logs(a.id, a.token, r.Key, 60)
		check(t, e)
		if a.logs.Swap(0) != 1 || a.writes.Load() != 0 {
			t.Fatal("unexpected reads/writes")
		}
		a.Cancel(a.id, a.token)
		if _, e := a.Logs(a.id, a.token, r.Key, 60); e == nil || a.logs.Load() != 0 {
			t.Fatal("stale source")
		}
	}
}
func TestInspectionSystemTargetsProtected(t *testing.T) {
	for _, name := range []string{"shutdown", "reboot", "poweroff", "systemd-halt", "nft", "ip6tables", "netfilter-persistent"} {
		r := exampleRow("services")
		r.Name = name + ".service"
		r.Target = r.Name
		if !validateOpRow("services", &r) || len(r.Actions) > 0 {
			t.Fatal(name)
		}
	}
}
