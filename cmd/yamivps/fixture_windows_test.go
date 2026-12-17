package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/sys/windows"

	"github.com/Ymakercc/YamiVPS/internal/security"
	sshclient "github.com/Ymakercc/YamiVPS/internal/ssh"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestDesktopLab(t *testing.T) {
	if os.Getenv("YAMI_LAB") != "1" {
		t.Skip("opt in to WSL fixture with YAMI_LAB=1")
	}
	deb := os.Getenv("YAMI_DEB")
	if !strings.HasPrefix(deb, "/mnt/") {
		t.Fatal("set YAMI_DEB to verified staging directory")
	}

	ag := agent.NewKeyring()
	pubs := map[string]string{}
	fps := map[string]string{}

	for _, name := range []string{"decoy", "view", "files", "demo", "writer"} {
		pk, sk, err := ed25519.GenerateKey(rand.Reader)
		check(t, err)
		check(t, ag.Add(agent.AddedKey{PrivateKey: sk}))

		key, err := ssh.NewPublicKey(pk)
		check(t, err)
		pubs[name] = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
		fps[name] = ssh.FingerprintSHA256(key)

	}
	token, err := windows.OpenCurrentProcessToken()
	check(t, err)
	defer token.Close()
	user, err := token.GetTokenUser()
	check(t, err)
	pipe := fmt.Sprintf("\\\\.\\pipe\\yamivps-%x", randomID())
	l, err := winio.ListenPipe(pipe, &winio.PipeConfig{SecurityDescriptor: "D:P(A;;GA;;;" + user.User.Sid.String() + ")"})
	check(t, err)
	defer l.Close()
	go func() {
		for {
			c, e := l.Accept()
			if e != nil {
				return
			}
			go func(conn net.Conn) { defer conn.Close(); _ = agent.ServeAgent(ag, conn) }(c)
		}
	}()
	duration := 85 * time.Second
	extended := os.Getenv("YAMI_OUTAGES") == "1"
	if extended {
		duration = 148 * time.Second
	}
	mode := ""
	if os.Getenv("YAMI_RESETS") == "1" || os.Getenv("YAMI_ENDURANCE") == "1" || os.Getenv("YAMI_CYCLES") == "1" {
		mode = "endurance"
		duration = 24*time.Hour + 12*time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), duration)
	defer cancel()
	portNum, err := rand.Int(rand.Reader, big.NewInt(35000))
	check(t, err)
	port := strconv.Itoa(21000 + int(portNum.Int64()))
	ns, err := exec.CommandContext(ctx, "wsl.exe", "-d", "Ubuntu", "--", "stat", "-Lc", "%i", "/proc/self/ns/mnt").Output()
	check(t, err)
	lab := exec.CommandContext(ctx, "wsl.exe", "-d", "Ubuntu", "-u", "root", "--", "unshare", "-mpf", "--kill-child", "--mount-proc", "bash", "../../tests/lab.sh", port, deb, strings.TrimSpace(string(ns)), "m1", mode)
	input, err := lab.StdinPipe()
	check(t, err)
	output, err := lab.StdoutPipe()
	check(t, err)
	var log bytes.Buffer
	lab.Stderr = &log
	check(t, lab.Start())
	defer func() {
		input.Close()
		_ = lab.Wait()
		if t.Failed() {
			s := log.String()
			if i := strings.Index(s, "Server listening"); i >= 0 {
				s = s[i:]
			}
			t.Log(strings.ReplaceAll(s, "\x00", ""))
		}
	}()
	_, err = fmt.Fprintln(input, pubs["view"]+"\n"+pubs["files"]+"\n"+pubs["demo"]+"\n"+pubs["writer"])
	check(t, err)
	scan := bufio.NewScanner(output)
	if !scan.Scan() {
		t.Fatal("fixture startup failed")
	}
	host := scan.Text()
	if !strings.HasPrefix(host, "ssh-ed25519 ") || !scan.Scan() || scan.Text() != "READY" {
		t.Fatal("fixture not ready")
	}
	for start := time.Now(); ; {
		c, e := net.DialTimeout("tcp", "127.0.0.1:"+port, 500*time.Millisecond)
		if e == nil {
			c.Close()
			break
		}
		if time.Since(start) > 6*time.Second {
			t.Fatal("WSL loopback unavailable")
		}
		time.Sleep(200 * time.Millisecond)
	}

	old := localAgentPipe
	localAgentPipe = pipe
	defer func() { localAgentPipe = old }()
	b, _ := testBackend(t)
	defer b.Lock()
	var offset atomic.Int64
	b.now = func() time.Time { return time.Now().Add(time.Duration(offset.Load())) }
	p := fixture()
	p.Address = "127.0.0.1"
	p.Port, _ = strconv.Atoi(port)
	p.User = "view"
	p.Identity = fps["view"]
	p.ServiceAccess = "demo.service"
	p.ContainerAccess = "api-demo"
	p.Admin = "demo"
	p.AdminKey = fps["demo"]
	p.FilesUser = "files"
	p.FilesKey = fps["files"]
	if mode != "endurance" && os.Getenv("YAMI_SOCKS") == "1" {
		hits := fixtureSOCKS(t, &p)
		defer func() {
			t.Logf("SOCKS5 fixture connections: %d", hits.Load())
			if !t.Failed() && hits.Load() < 10 {
				t.Error("proxy was bypassed")
			}
		}()
	}
	if mode == "endurance" {
		testEndurance(t, b, p, host)
		return
	}
	if extended {
		testOutages(t, b, p, host)
		return
	}
	id, err := b.Save(p)
	check(t, err)
	p.ID = id
	report, err := b.Preflight(p)
	check(t, err)
	if !report.Ready || report.Conflict || report.Fingerprint != fingerprint(host) || b.State().Trust[id] != "" {
		t.Fatal("preflight trust boundary")
	}
	if p.SOCKS {
		b.mu.Lock()
		b.data.Hosts[b.index(id)].Pin = pubs["decoy"]
		b.mu.Unlock()
		checkResult, er := b.Preflight(p)
		check(t, er)
		if checkResult.Ready || !checkResult.Conflict || checkResult.Fingerprint != fingerprint(host) || b.State().Trust[id] != fps["decoy"] || b.State().History[0].Result != "指纹异常" {
			t.Fatal("mismatch not blocked")
		}
		other := p
		other.ID = ""
		other.Name = "another profile"
		fresh, er := b.Preflight(other)
		check(t, er)
		if fresh.Ready || !fresh.Conflict {
			t.Fatal("duplicate endpoint skipped pin check")
		}
		second, er := b.Save(other)
		check(t, er)
		if _, er = b.Inspect(second); er != sshclient.ErrHost || b.State().Trust[second] != "" {
			t.Fatal("duplicate endpoint accepted")
		}
		check(t, b.Remove(second))
		b.mu.Lock()
		b.data.Hosts[b.index(id)].Pin = ""
		b.mu.Unlock()
		missing := p
		missing.Identity = fixture().Identity
		if _, er := dial(ctx, saved{Profile: missing, Pin: host}, "query", ""); er != security.ErrKey {
			t.Fatal("missing key fallback", er)
		}
		t.Log("preflight mismatch blocked; no key fallback")
	}
	p.ID = ""
	got, err := b.Inspect(id)
	check(t, err)
	if got != fingerprint(host) {
		t.Fatal("unexpected host key")
	}
	if b.Trust(id, fps["decoy"]) != sshclient.ErrHost || b.State().Trust[id] != "" {
		t.Fatal("unverified key accepted")
	}
	check(t, b.Trust(id, got))
	check(t, b.Connect(id))
	var tokenID string
	for start := time.Now(); ; {
		tab := b.State().Tabs[id]
		if tab.Status == "已停止" || time.Since(start) > 15*time.Second {
			t.Fatalf("monitor: %s %s", tab.Status, tab.Message)
		}
		if len(tab.Samples) >= 2 && tab.Samples[1].CPU >= 0 && tab.Samples[1].Total > 0 && tab.Samples[1].Size > 0 {
			tokenID = tab.Token
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	memory, err := b.MemoryHealth(id, tokenID)
	check(t, err)
	if memory.Total == 0 || memory.Scanned == 0 || memory.Seconds < 1 || memory.InKiB < 0 || memory.OutKiB < 0 ||
		memory.JournalLines != 3 || len(memory.Kills) != 2 || memory.Kills[0] != 1700000003000 || memory.Kills[1] != 1700000001000 {
		t.Fatal("invalid memory diagnostics or journal timestamps")
	}
	t.Log("read-only memory sampling and redacted OOM timeline passed")
	b.verify = func(context.Context) bool { return false }
	if _, err = b.OpenTerminal(id, tokenID, 90, 25); err != denied {
		t.Fatal("cancelled consent accepted")
	}
	b.verify = func(context.Context) bool { return true }
	restore := detachStreams()
	defer restore()
	nonce, err := b.OpenTerminal(id, tokenID, 90, 25)
	check(t, err)
	readUntil := func(want string) {
		var got string
		for start := time.Now(); ; {
			chunk, e := b.ReadTerminal(id, nonce)
			if e != nil || time.Since(start) > 8*time.Second {
				t.Fatalf("fixture terminal: %v, %q", e, got)
			}
			part, e := base64.StdEncoding.DecodeString(chunk)
			check(t, e)
			got += string(part)
			if strings.Contains(got, want) {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	// The remote fixture checks exact content and order. Only its response has CHECKED_.
	burst := func(lines int, singleKeys bool) {
		var data strings.Builder
		for i := 1; i <= lines; i++ {
			fmt.Fprintf(&data, "row-%d-中文-Alpha09\r", i)
		}
		data.WriteString("BATCH-END\r")
		if singleKeys {
			for _, r := range data.String() {
				check(t, b.Send(id, nonce, string(r)))
			}
		} else {
			check(t, b.Send(id, nonce, data.String()))
		}
		readUntil(fmt.Sprintf("CHECKED_%d_ERRORS_0", lines))
	}
	readUntil("READY_PTY")
	burst(40, true)
	b.Resize(id, nonce, 110, 32)
	primary := nonce
	deadline := b.State().Tabs[id].Until
	b.verify = func(context.Context) bool { return false }
	if _, e := b.SplitTerminal(id, tokenID, primary, 60, 22); e != denied {
		t.Fatal("split bypassed consent")
	}
	b.verify = func(context.Context) bool { return true }
	nonce, err = b.SplitTerminal(id, tokenID, primary, 60, 22)
	check(t, err)
	if nonce == primary || b.State().Tabs[id].Until != deadline {
		t.Fatal("split authorization crossed")
	}
	readUntil("READY_PTY")
	burst(80, false)
	check(t, b.Send(id, nonce, "验收\r"))
	readUntil("已收到中文")
	if _, e := b.SplitTerminal(id, tokenID, primary, 60, 22); e != denied {
		t.Fatal("third pane")
	}
	b.EndTerminal(id, nonce)
	if b.Send(id, nonce, "test") != stale {
		t.Fatal("closed split still writable")
	}
	nonce = primary
	burst(40, false)
	t.Log("read-back verified 160 rapid UTF-8 lines across both panes without replay")
	t.Log("split consent, separate ConPTYs, fixed deadline and pane revocation passed")
	check(t, b.Send(id, nonce, "验收\r"))
	readUntil("已收到中文")
	b.EndTerminal(id, nonce)
	if b.Send(id, nonce, "test") != stale {
		t.Fatal("revoked console accepted input")
	}
	// Advance a test-only clock while keeping the workspace active. Authorization
	// must expire independently of the five-minute idle timer.
	nonce, err = b.OpenTerminal(id, tokenID, 90, 25)
	check(t, err)
	// Start typing before the fixture has printed its greeting.
	burst(3, false)
	t.Log("immediate post-open UTF-8 burst verified")
	until := b.State().Tabs[id].Until
	if d := time.Until(time.UnixMilli(until)); d < 9*time.Minute || d > 10*time.Minute {
		t.Fatalf("unexpected lifetime %v", d)
	}
	advance := func(at int64) {
		b.mu.Lock()
		offset.Store(int64(time.Until(time.UnixMilli(at))))
		b.last = b.now()
		b.mu.Unlock()
	}
	advance(until - 5000)
	if b.State().Tabs[id].Until != until {
		t.Fatal("premature expiration")
	}
	second, e := b.SplitTerminal(id, tokenID, nonce, 60, 22)
	check(t, e)
	advance(until)
	if b.Send(id, second, "test") != stale {
		t.Fatal("expired split still writable")
	}
	if b.Send(id, nonce, "test") != stale || b.State().Tabs[id].Until != 0 || b.State().Locked {
		t.Fatal("expiration did not revoke just the terminal")
	}
	if _, err = b.ReadTerminal(id, nonce); err != stale {
		t.Fatal("expired terminal still readable")
	}
	t.Log("interactive session revoked at simulated 10-minute deadline")
	files, err := b.Browse(id, tokenID, "", false)
	check(t, err)
	if files.Path != "/shared" || len(files.Rows) != 1 {
		t.Fatal("invalid directory")
	}
	preview, err := b.Browse(id, tokenID, "/shared/sample.txt", true)
	check(t, err)
	if preview.Text != "只读样本\n" {
		t.Fatal("unicode preview")
	}
	if _, err = b.Browse(id, tokenID, "/shared/.env", true); err == nil {
		t.Fatal("sensitive preview")
	}
	out, err := b.Query(id, tokenID, "memory")
	check(t, err)
	if !strings.Contains(out, "Mem:") {
		t.Fatal("empty query")
	}
	for i := 0; i < 2; i++ {
		out, err = b.Query(id, tokenID, "tmux")
		check(t, err)
		if !strings.Contains(out, "RESTORE_OK") {
			t.Fatal("no tmux snapshot")
		}
	}
	_, err = fmt.Fprintln(input, "pause")
	check(t, err)
	if !scan.Scan() || scan.Text() != "ACK" {
		t.Fatal("pause not applied")
	}
	started := time.Now()
	resumed := false
	for {
		cur := b.State().Tabs[id]
		if cur.Status == "已停止" || time.Since(started) > 33*time.Second {
			t.Fatalf("watchdog: %s %s", cur.Status, cur.Message)
		}
		if cur.Status == "等待重连" && !resumed {
			if _, err = b.Query(id, tokenID, "memory"); err != stale {
				t.Fatal("old token valid")
			}
			_, err = fmt.Fprintln(input, "resume")
			check(t, err)
			if !scan.Scan() || scan.Text() != "ACK" {
				t.Fatal("resume not applied")
			}
			resumed = true
		}
		if resumed && cur.Status == "在线" {
			if cur.Watching || cur.Token == tokenID {
				t.Fatal("previous view or token restored automatically")
			}
			tokenID = cur.Token
			out, err = b.Query(id, tokenID, "tmux")
			check(t, err)
			if !strings.Contains(out, "RESTORE_OK") {
				t.Fatal("wrong pane after timeout")
			}
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	for _, action := range []string{"replace", "drop"} {
		_, err = fmt.Fprintln(input, action)
		check(t, err)
		if !scan.Scan() || scan.Text() != "ACK" {
			t.Fatal("fixture refused tmux change")
		}
		out, err = b.Query(id, tokenID, "tmux")
		if err == nil || out != "" || b.State().Tabs[id].Watching {
			t.Fatal("unverified tmux resumed")
		}
	}
	b.Lock()
	if b.State().Hosts != nil {
		t.Fatal("locked hosts visible")
	}
	check(t, b.Unlock())
	revived := awaitOnline(t, b, id)
	if revived.Token == tokenID || revived.Until != 0 || revived.Watching {
		t.Fatal("unsafe unlock resume")
	}
	tokenID = revived.Token
	t.Log("unlock recovered monitoring only with a new token")
	testChanges(t, b, id, tokenID, p, host, fps["writer"])
	check(t, b.Disconnect(id))
	if _, err = b.Query(id, tokenID, "memory"); err != stale {
		t.Fatal("stale request accepted")
	}
	perf := historyView(t, b, id, 1)
	check(t, b.ChangeHistory(id, perf.Revision, "policy", 7))
	check(t, b.ConnectExtended(id))
	extendedView := awaitOnline(t, b, id)
	scope, err := b.PreviewInspection(id, extendedView.Token)
	check(t, err)
	inspection, err := b.RunInspection(id, extendedView.Token, scope.Nonce)
	check(t, err)
	if len(inspection.Rows) != 7 || !strings.Contains(inspection.Rows[3].Detail, "2 条中有 1 条") ||
		!strings.Contains(inspection.Rows[4].Detail, "安全来源线索 1 项") ||
		!strings.Contains(inspection.Rows[5].Detail, "UID 0 账户 1 个") || inspection.Rows[6].Status != needsReview {
		t.Fatal("synthetic inspection", inspection.Rows)
	}
	t.Log("M6.5 isolated aggregate inspection passed")
	check(t, b.EnterFleet(id, extendedView.Token))
	row := b.FleetSnapshot().Rows[0]
	if !row.Extended || !row.Fresh || row.Swap == nil || row.At <= 0 || row.DiskAt <= 0 {
		t.Fatal("extended stream", row)
	}
	panel, err := b.AlertPanel(id, 0, false)
	check(t, err)
	check(t, b.SetWatch(id, panel.Revision, row.Connection, WatchPlan{Services: []string{"demo.service"}}, true))
	for deadline := time.Now().Add(12 * time.Second); ; {
		panel, err = b.AlertPanel(id, 0, false)
		check(t, err)
		if panel.Status == "只读探测完成" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("watch", panel.Status)
		}
		time.Sleep(100 * time.Millisecond)
	}
	check(t, b.SetWatch(id, panel.Revision, row.Connection, WatchPlan{}, false))
	check(t, b.MeasureSSH(id, row.Connection))
	if b.FleetSnapshot().Rows[0].Latency <= 0 || b.MeasureSSH(id, row.Connection) == nil {
		t.Fatal("SSH probe bounds")
	}
	check(t, b.Select(id))
	if _, e := b.Query(id, extendedView.Token, "memory"); e != stale {
		t.Fatal("old token accepted after fleet")
	}
	perf = historyView(t, b, id, 1)
	if perf.Online <= 0 || perf.Days != 7 || len(perf.Points) == 0 {
		t.Fatal("missing performance data")
	}
	t.Log("M6.5 history reused monitored samples")
	b.Lock()
	check(t, b.Unlock())
	awaitOnline(t, b, id)
	row2 := b.FleetSnapshot().Rows[0]
	if row2.Extended || row2.Connection == row.Connection || row2.Swap != nil {
		t.Fatal("extended consent resumed")
	}
	check(t, b.Disconnect(id))
	panel, err = b.AlertPanel(id, 0, false)
	check(t, err)
	if panel.Enabled || panel.Total != 0 {
		t.Fatal("unapproved watches resumed")
	}
	t.Log("M6.5 extended stream, scheduled object batch, explicit SSH timing, switch and lock revocation passed")
	b.Lock()
	check(t, b.Unlock())
	if len(b.State().Tabs) != 0 {
		t.Fatal("disconnected host resumed")
	}
}
