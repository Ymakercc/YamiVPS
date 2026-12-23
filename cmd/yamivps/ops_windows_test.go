package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func exampleRow(kind string) opRow {
	r := opRow{Binding: digest([]byte("fixture")), Version: digest([]byte("v1")), Generation: digest([]byte("g1"))}
	r.State = "active"
	r.Target = "example.service"
	r.Name = r.Target
	r.Policy = "enabled"
	r.Health = "success"
	r.Actions = []string{"stop", "restart", "reload", "disable"}
	switch kind {
	case "docker":
		r.Name = "web"
		r.Target = strings.Repeat("d", 64)
		r.Image = "web:stable"
		r.State = "running"
		r.Health = "healthy"
		r.Actions = []string{"stop", "restart"}
	case "process":
		r.Target = "2311"
		r.Name = "worker"
		r.UID = "1001"
		r.Owner = "viewer"
		r.State = "S"
		r.Started = 1000000
		r.Actions = []string{"term"}
	}
	return r
}

type loopOps struct {
	*OpsDesk
	m            *Management
	f            *managedFixture
	id, token    string
	writes, logs atomic.Int32
}

func setupOps(t *testing.T) *loopOps {
	t.Helper()
	a := &loopOps{}
	runner := func(raw []byte) ([]byte, error) {
		var q opWire
		if err := json.Unmarshal(raw, &q); err != nil {
			return nil, err
		}
		if q.User != "root" || q.UID != "0" || opKinds[q.Kind] == "" {
			return nil, errors.New("identity")
		}
		r := exampleRow(q.Kind)
		if q.Kind == "docker" {
			r.VerifiedPort = q.SSHPort
			r.Ports = "80/tcp:8080"
		}
		if q.Mode != "list" && (q.Target != r.Target || q.Version != r.Version || q.Binding != r.Binding) {
			return nil, errors.New("binding")
		}
		v := opReply{Rows: []opRow{r}}
		switch q.Mode {
		case "list", "probe":
		case "logs":
			a.logs.Add(1)
			v = opReply{Log: "ERROR fixture unavailable\nAuthorization: Bearer sample-1122\n<img>\n\u001b[31mred\u001b[0m"}
		case "commit":
			a.writes.Add(1)
			v.Result = "verified"
			v.Rows[0].Generation = digest([]byte("g2"))
			if q.Kind == "services" {
				first := v.Rows[0]
				v.Initial = &first
			}
			if q.Action == "term" {
				v.Rows = nil
			}
		default:
			return nil, errors.New("mode")
		}
		return json.Marshal(v)
	}
	m, f, id := mockManaged(t, "desk", "root", "password", runner)
	check(t, m.Connect(id, true))
	status, e := m.Status()
	check(t, e)
	a.m = m
	a.f = f
	a.id = id
	a.token = status.Token
	a.OpsDesk = &OpsDesk{b: m.b, run: runOperation, front: func() bool { return true }, confirm: func(_ context.Context, h ManagedProfile, v OpReview) bool {
		return h.ID == id && h.User == "root" && v.Target != "" && v.Label != "" && v.Effect != ""
	}}
	return a
}
func (a *loopOps) one(t *testing.T, kind string) OpItem {
	t.Helper()
	v, e := a.List(a.id, a.token, kind)
	check(t, e)
	if len(v.Rows) != 1 {
		t.Fatal("list size")
	}
	return v.Rows[0]
}
func (a *loopOps) plan(t *testing.T, r OpItem, action string) string {
	t.Helper()
	v, e := a.Review(a.id, a.token, r.Key, action)
	check(t, e)
	if v.Name != r.Name || v.Target != r.Target || v.Ticket == "" || v.Until > a.b.managed.until.UnixMilli() {
		t.Fatal("plan")
	}
	return v.Ticket
}
func (a *loopOps) apply(t *testing.T, k, expect string) {
	t.Helper()
	v, e := a.Apply(a.id, a.token, k)
	check(t, e)
	if v.Code != expect || v.ID != k {
		t.Fatalf("result %q", v.Code)
	}
}
func rejectOp(t *testing.T, e error) {
	t.Helper()
	if e == nil {
		t.Fatal("unexpected permission")
	}
}
func TestOpsServiceEvidence(t *testing.T) {
	prior := exampleRow("services")
	next := prior
	next.Generation = digest([]byte("new instance"))
	for _, tc := range []struct {
		name, want string
		change     func(*opRow)
	}{
		{"stable", "verified", func(*opRow) {}},
		{"replaced", "unverified", func(r *opRow) { r.Generation = prior.Generation }},
		{"wrong binding", "unverified", func(r *opRow) { r.Binding = r.Version }},
		{"transitional", "unverified", func(r *opRow) { r.State = "activating" }},
		{"no health", "unverified", func(r *opRow) { r.Health = "" }},
	} {
		first := next
		tc.change(&first)
		reply := opReply{Initial: &first, Rows: []opRow{next}, Result: "verified"}
		if got := evaluateOp("services", "restart", prior, reply).Code; got != tc.want {
			t.Errorf("%s returned %s", tc.name, got)
		}
	}
	checkPending := func(r opReply) {
		t.Helper()
		if got := evaluateOp("services", "restart", prior, r).Code; got != "unverified" {
			t.Fatalf("missing proof: %s", got)
		}
	}
	checkPending(opReply{Rows: []opRow{next}, Result: "verified"})
	checkPending(opReply{Error: "denied", Result: "unverified"})
	next.Generation = strings.Repeat("0", 64)
	checkPending(opReply{Initial: &next, Rows: []opRow{next}, Result: "verified"})
	for name, valid := range map[string]bool{"demo@.service": false, "demo@one.service": true, "demo@one@.service": true} {
		r := prior
		r.Name, r.Target = name, name
		if validateOpRow("services", &r) != valid {
			t.Fatal(name)
		}
	}
}
func TestOpsRoundTrip(t *testing.T) {
	a := setupOps(t)
	for _, kind := range []string{"services", "docker", "process"} {
		r := a.one(t, kind)
		if r.Allowed {
			t.Fatal("inherited")
		}
		act := "term"
		if kind != "process" {
			act = "restart"
			_, e := a.Review(a.id, a.token, r.Key, act)
			rejectOp(t, e)
			a.apply(t, a.plan(t, r, "allow"), "allowed")
			r = a.one(t, kind)
			if !r.Allowed {
				t.Fatal("not allowed")
			}
		}
		ticket := a.plan(t, r, act)
		_, e := a.Apply("other", a.token, ticket)
		rejectOp(t, e)
		_, e = a.Apply(a.id, "other", ticket)
		rejectOp(t, e)
		a.apply(t, ticket, "verified")
		_, e = a.Apply(a.id, a.token, ticket)
		rejectOp(t, e)
	}
	if a.writes.Load() != 3 || a.logs.Load() != 0 || a.f.sends.Load() != 1 || a.f.pty.Load() != 0 {
		t.Fatal("call count")
	}
	rows, e := a.Recent(a.id, a.token)
	check(t, e)
	if len(rows) != 8 || rows[0].Result != "已核实" {
		t.Fatal("audit")
	}
	raw, e := json.Marshal(rows)
	check(t, e)
	if strings.Contains(string(raw), "example.service") || strings.Contains(string(raw), "web:stable") {
		t.Fatal("target leaked")
	}
}
func TestOpsObjectBoundary(t *testing.T) {
	a := setupOps(t)
	r := a.one(t, "services")
	for _, act := range []string{"rm", "kill", "network", "firewall", "exec", "ALLOW", "stop --all", ""} {
		_, e := a.Review(a.id, a.token, r.Key, act)
		rejectOp(t, e)
	}
	_, e := a.Review(a.id, a.token, r.Target, "allow")
	rejectOp(t, e)
	_, e = a.List(a.id, a.token, "firewall")
	rejectOp(t, e)
	for _, name := range []string{"ssh.service", "networking.service", "wg-quick.service", "sshd.service", "ufw.service", "dropbear.service", "containerd.service", "systemd-logind.service"} {
		v := exampleRow("services")
		v.Name = name
		v.Target = name
		if !validateOpRow("services", &v) || len(v.Actions) != 0 {
			t.Fatal("unsafe unit")
		}
	}
	for _, bad := range []string{"*", "-f", "x\n.service", "../x.service", "x;demo.service"} {
		v := exampleRow("services")
		v.Name = bad
		v.Target = bad
		if validateOpRow("services", &v) {
			t.Fatal("parameter")
		}
	}
	v := exampleRow("docker")
	v.Target = v.Target[:12]
	if validateOpRow("docker", &v) {
		t.Fatal("short id")
	}
	v = exampleRow("process")
	v.UID = "0"
	if !validateOpRow("process", &v) || len(v.Actions) != 0 {
		t.Fatal("root process")
	}
	v = exampleRow("docker")
	v.Ports = "token=fixture-secret"
	if !validateOpRow("docker", &v) || v.Ports != "" || len(v.Actions) != 0 {
		t.Fatal("metadata")
	}
	if a.writes.Load() != 0 {
		t.Fatal("unexpected commit")
	}
}
func TestOpsLateApproval(t *testing.T) {
	for _, what := range []string{"hello", "cancel", "clear", "lock", "disconnect", "expiry", "foreground", "identity"} {
		t.Run(what, func(t *testing.T) {
			a := setupOps(t)
			a.apply(t, a.plan(t, a.one(t, "docker"), "allow"), "allowed")
			k := a.plan(t, a.one(t, "docker"), "restart")
			b := a.b
			b.verify = func(context.Context) bool {
				switch what {
				case "hello":
					return false
				case "cancel":
					a.Cancel(a.id, a.token)
				case "clear":
					a.Clear(a.id, a.token)
				case "lock":
					b.Lock()
				case "disconnect":
					a.m.Disconnect()
				case "expiry":
					b.mu.Lock()
					b.checkManaged(b.managed.until)
					b.mu.Unlock()
				case "foreground":
					a.front = func() bool { return false }
				case "identity":
					b.mu.Lock()
					b.managed.host.Pin = "other"
					b.mu.Unlock()
				}
				return true
			}
			_, e := a.Apply(a.id, a.token, k)
			rejectOp(t, e)
			_, e = a.Apply(a.id, a.token, k)
			rejectOp(t, e)
			if a.writes.Load() != 0 {
				t.Fatal("late commit")
			}
		})
	}
}
func TestOpsGrantScope(t *testing.T) {
	a := setupOps(t)
	a.apply(t, a.plan(t, a.one(t, "services"), "allow"), "allowed")
	s := a.b.managed
	before := s.host
	for _, change := range []func(*managedRecord){
		func(r *managedRecord) { r.Address = "192.0.2.10" }, func(r *managedRecord) { r.User = "viewer" },
		func(r *managedRecord) { r.Pin = "unknown" }, func(r *managedRecord) { r.Identity = "other" },
	} {
		h := before
		change(&h)
		other := managedSession{host: h, uid: s.uid}
		if _, ok := s.ops.grants[opGrant(&other, "services", exampleRow("services"))]; ok {
			t.Fatal("inherited")
		}
	}
	a.Clear(a.id, a.token)
	if a.one(t, "services").Allowed {
		t.Fatal("not cleared")
	}
	a.apply(t, a.plan(t, a.one(t, "docker"), "allow"), "allowed")
	a.m.Disconnect()
	check(t, a.m.Connect(a.id, true))
	v, e := a.m.Status()
	check(t, e)
	a.token = v.Token
	if a.one(t, "docker").Allowed {
		t.Fatal("reconnect")
	}
}
func TestOpsLogsAndCancel(t *testing.T) {
	a := setupOps(t)
	r := a.one(t, "services")
	_, e := a.Logs(a.id, a.token, r.Key, 999)
	rejectOp(t, e)
	if a.logs.Load() != 0 {
		t.Fatal("automatic log read")
	}
	raw, e := a.Logs(a.id, a.token, r.Key, 15)
	check(t, e)
	if a.logs.Load() != 1 || strings.ContainsAny(raw, "<\x1b") || strings.Contains(raw, "sample-1122") || !strings.Contains(raw, "ERROR") {
		t.Fatal("filter")
	}
	summary, e := a.Summary(a.id, a.token, raw)
	check(t, e)
	if strings.Contains(summary, "fixture") || !strings.Contains(summary, "ERROR") {
		t.Fatal("raw copy")
	}
	if _, e = opLogs(strings.Repeat("x", 65537)); e == nil {
		t.Fatal("bound")
	}
	ready := make(chan struct{})
	done := make(chan error, 1)
	a.run = func(ctx context.Context, c *ssh.Client, q opWire) (opReply, error) {
		close(ready)
		<-ctx.Done()
		return opReply{Log: "late"}, nil
	}
	go func() { _, err := a.Logs(a.id, a.token, r.Key, 60); done <- err }()
	<-ready
	a.Cancel(a.id, a.token)
	select {
	case e = <-done:
		rejectOp(t, e)
	case <-time.After(time.Second):
		t.Fatal("cancel")
	}
}
func TestOpsRecheck(t *testing.T) {
	prior := exampleRow("services")
	r := prior
	r.State = "failed"
	r.Health = "exit-code"
	r.Generation = digest(nil)
	if evaluateOp("services", "restart", prior, opReply{Result: "verified", Rows: []opRow{r}}).Code != "failed" {
		t.Fatal("false positive")
	}
	r.Generation = prior.Generation
	if evaluateOp("services", "restart", prior, opReply{Result: "failed", Rows: []opRow{r}}).Code != "failed" {
		t.Fatal("failed state hidden")
	}
	r = prior
	if evaluateOp("services", "restart", prior, opReply{Result: "verified", Rows: []opRow{r}}).Code != "unverified" {
		t.Fatal("same generation")
	}
	a := setupOps(t)
	k := a.plan(t, a.one(t, "process"), "term")
	n := 0
	a.run = func(ctx context.Context, c *ssh.Client, q opWire) (opReply, error) {
		n++
		return opReply{}, context.DeadlineExceeded
	}
	a.apply(t, k, "unknown")
	_, e := a.Apply(a.id, a.token, k)
	rejectOp(t, e)
	if n != 1 {
		t.Fatal("replayed")
	}
}

func TestOpsPythonWire(t *testing.T) {
	if os.Getenv("YAMI_M84_WSL") != "1" {
		t.Skip("opt-in local Ubuntu operation fixtures")
	}
	a := pythonOperations(t, "../../tests/m84_ops.py")
	id, token := a.id, a.token
	for _, k := range []string{"services", "docker", "process"} {
		row := a.one(t, k)
		if k == "process" {
			a.apply(t, a.plan(t, row, "term"), "verified")
			continue
		}
		if k == "services" {
			raw, err := a.Logs(id, token, row.Key, 60)
			check(t, err)
			if raw != "" {
				t.Fatal("no entries not recognized")
			}
		}
		a.apply(t, a.plan(t, row, "allow"), "allowed")
		row = a.one(t, k)
		if !row.Allowed {
			t.Fatal("allow lost")
		}
		expect := "verified"
		if k == "services" {
			expect = "unverified"
		}
		a.apply(t, a.plan(t, row, "restart"), expect)
	}
	if a.f.pty.Load() != 0 || a.f.sends.Load() != 1 {
		t.Fatal("implicit channel")
	}
}
func pythonOperations(t *testing.T, script string) *loopOps {
	t.Helper()
	ctx, stop := context.WithTimeout(context.Background(), 50*time.Second)
	t.Cleanup(stop)
	cmd := exec.CommandContext(ctx, "wsl.exe", "-d", "Ubuntu", "--exec", "/usr/bin/python3", "-I", "-B", "-u", script, "--bridge")
	in, e := cmd.StdinPipe()
	check(t, e)
	out, e := cmd.StdoutPipe()
	check(t, e)
	cmd.Stderr = os.Stderr
	check(t, cmd.Start())
	t.Cleanup(func() { in.Close(); check(t, cmd.Wait()) })
	rd := bufio.NewReader(out)
	runner := func(data []byte) ([]byte, error) {
		if _, err := in.Write(data); err != nil {
			return nil, err
		}
		return rd.ReadBytes('\n')
	}
	m, f, id := mockManaged(t, "desk", "root", "password", runner)
	check(t, m.Connect(id, true))
	state, e := m.Status()
	check(t, e)
	a := &loopOps{m: m, f: f, id: id, token: state.Token, OpsDesk: &OpsDesk{b: m.b, front: func() bool { return true }, confirm: func(context.Context, ManagedProfile, OpReview) bool { return true }, run: runOperation}}
	return a
}
