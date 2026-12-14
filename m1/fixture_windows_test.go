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
	ctx, cancel := context.WithTimeout(context.Background(), duration)
	defer cancel()
	portNum, err := rand.Int(rand.Reader, big.NewInt(35000))
	check(t, err)
	port := strconv.Itoa(21000 + int(portNum.Int64()))
	ns, err := exec.CommandContext(ctx, "wsl.exe", "-d", "Ubuntu", "--", "stat", "-Lc", "%i", "/proc/self/ns/mnt").Output()
	check(t, err)
	lab := exec.CommandContext(ctx, "wsl.exe", "-d", "Ubuntu", "-u", "root", "--", "unshare", "-mpf", "--kill-child", "--mount-proc", "bash", "../m0/lab.sh", port, deb, strings.TrimSpace(string(ns)), "m1")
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
	if extended {
		testOutages(t, b, p, host)
		return
	}
	id, err := b.Save(p)
	check(t, err)
	got, err := b.Inspect(id)
	check(t, err)
	if got != fingerprint(host) {
		t.Fatal("unexpected host key")
	}
	if b.Trust(id, fps["decoy"]) != changed || b.State().Trust[id] != "" {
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
	readUntil("READY_PTY")
	b.Resize(id, nonce, 110, 32)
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
	readUntil("READY_PTY")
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
	advance(until)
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
			if !cur.Watching || cur.Token == tokenID {
				t.Fatal("watch identity or token")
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
	testChanges(t, b, id, tokenID, p, host, fps["writer"])
	check(t, b.Disconnect(id))
	if _, err = b.Query(id, tokenID, "memory"); err != stale {
		t.Fatal("stale request accepted")
	}
}
