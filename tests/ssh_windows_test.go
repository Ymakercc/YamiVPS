package m0

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/sys/windows"
)

type auditAgent struct {
	agent.Agent
	mu     sync.Mutex
	signed []string
}

func (a *auditAgent) Sign(k ssh.PublicKey, data []byte) (*ssh.Signature, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.signed = append(a.signed, ssh.FingerprintSHA256(k))
	return a.Agent.Sign(k, data)
}
func (a *auditAgent) history() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return strings.Join(a.signed, ",")
}
func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestIsolatedSSH(t *testing.T) {
	if os.Getenv("YAMI_LAB") != "1" {
		t.Skip("opt in to WSL fixture with YAMI_LAB=1")
	}
	deb := os.Getenv("YAMI_DEB")
	if !strings.HasPrefix(deb, "/mnt/") {
		t.Fatal("set YAMI_DEB to verified staging directory")
	}
	temp := t.TempDir()
	ag := &auditAgent{Agent: agent.NewKeyring()}
	pubs := map[string]string{}
	fps := map[string]string{}
	var labPrivate ed25519.PrivateKey
	for _, name := range []string{"decoy", "view", "files"} {
		pk, sk, err := ed25519.GenerateKey(rand.Reader)
		check(t, err)
		check(t, ag.Add(agent.AddedKey{PrivateKey: sk}))
		if name == "view" {
			labPrivate = sk
		}
		key, err := ssh.NewPublicKey(pk)
		check(t, err)
		pubs[name] = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
		fps[name] = ssh.FingerprintSHA256(key)
		check(t, os.WriteFile(filepath.Join(temp, name+".pub"), ssh.MarshalAuthorizedKey(key), 0600))
	}
	token, err := windows.OpenCurrentProcessToken()
	check(t, err)
	defer token.Close()
	user, err := token.GetTokenUser()
	check(t, err)
	pipe := fmt.Sprintf("\\\\.\\pipe\\yamivps-%x", randBytes())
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
	ctx, cancel := context.WithTimeout(context.Background(), 85*time.Second)
	defer cancel()
	portNum, err := rand.Int(rand.Reader, big.NewInt(35000))
	check(t, err)
	port := strconv.Itoa(21000 + int(portNum.Int64()))
	ns, err := exec.CommandContext(ctx, "wsl.exe", "-d", "Ubuntu", "--", "stat", "-Lc", "%i", "/proc/self/ns/mnt").Output()
	check(t, err)
	lab := exec.CommandContext(ctx, "wsl.exe", "-d", "Ubuntu", "-u", "root", "--", "unshare", "-mpf", "--kill-child", "--mount-proc", "bash", "./lab.sh", port, deb, strings.TrimSpace(string(ns)))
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
	_, err = fmt.Fprintln(input, pubs["view"]+"\n"+pubs["files"])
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
	known := filepath.Join(temp, "pinned")
	pin := func(k string) { check(t, os.WriteFile(known, []byte("[127.0.0.1]:"+port+" "+k+"\n"), 0600)) }
	sys, err := windows.GetSystemDirectory()
	check(t, err)
	sshExe := filepath.Join(sys, "OpenSSH", "ssh.exe")
	run := func(name, identity, command string) *exec.Cmd {
		args := []string{"-F", "none", "-p", port, "-l", name, "-i", filepath.Join(temp, identity+".pub"), "-T"}
		for _, x := range []string{"BatchMode=yes", "IdentitiesOnly=yes", "PreferredAuthentications=publickey", "PasswordAuthentication=no", "KbdInteractiveAuthentication=no", "StrictHostKeyChecking=yes", "UpdateHostKeys=no", "GlobalKnownHostsFile=none", "UserKnownHostsFile=\"" + filepath.ToSlash(known) + "\"", "ForwardAgent=no", "ClearAllForwardings=yes", "ForwardX11=no", "PermitLocalCommand=no", "ConnectTimeout=5", "ServerAliveInterval=20", "ServerAliveCountMax=3"} {
			args = append(args, "-o", x)
		}
		if command == "sftp" {
			args = append(args, "-s")
		}
		args = append(args, "127.0.0.1", command)
		c := exec.CommandContext(ctx, sshExe, args...)
		c.Env = []string{"SSH_AUTH_SOCK=" + pipe, "SSH_ASKPASS_REQUIRE=never"}
		for _, name := range []string{"SystemRoot", "SystemDrive", "ProgramData", "USERPROFILE", "LOCALAPPDATA", "TEMP", "TMP", "USERNAME", "WINDIR", "HOMEDRIVE", "HOMEPATH"} {
			c.Env = append(c.Env, name+"="+os.Getenv(name))
		}
		return c
	}
	reject := func(name, identity, what string, code int) {
		t.Helper()
		out, e := run(name, identity, what).CombinedOutput()
		if exit, ok := e.(*exec.ExitError); !ok || exit.ExitCode() != code {
			t.Fatalf("expected refusal %d, got %v %s", code, e, out)
		}
	}
	for _, k := range []string{"", pubs["decoy"]} {
		if k == "" {
			check(t, os.WriteFile(known, nil, 0600))
		} else {
			pin(k)
		}
		for _, x := range []string{"health", "sftp", "session"} {
			b, e := run("view", "view", x).CombinedOutput()
			if e == nil || !bytes.Contains(b, []byte("Host key verification failed")) || ag.history() != "" {
				t.Fatalf("pin check %s: %v %s", x, e, b)
			}
		}
	}
	t.Log("unknown/changed host blocked on all three paths before signing")
	pin(host)
	reject("view", "decoy", "health", 255)
	if ag.history() != "" {
		t.Fatal("unexpected fallback identity")
	}
	query := func(t *testing.T, what string) string {
		t.Helper()
		b, e := run("view", "view", what).CombinedOutput()
		if e != nil {
			t.Fatalf("query %q %v %s", what, e, b)
		}
		return strings.TrimSpace(string(b))
	}
	if query(t, "health") != "ok-只读" || ag.history() != fps["view"] {
		t.Fatal("selected identity or UTF-8 mismatch")
	}
	t.Log("explicit Agent identity selected among three; incorrect key rejected; Chinese UTF-8 intact")
	reject("view", "view", "unsupported", 77)
	t.Log("unlisted command refused by server")
	if os.Getenv("YAMI_WINDOWS_AGENT_LAB") == "isolated-key" {
		t.Run("WindowsAgent", func(t *testing.T) {
			testOSAgent(t, labPrivate, func(identity string) *exec.Cmd {
				cmd := run("view", identity, "health")
				// Default Windows pipe only. Never inherit an ambient agent.
				filtered := cmd.Env[:0]
				for _, x := range cmd.Env {
					if !strings.HasPrefix(x, "SSH_AUTH_SOCK=") {
						filtered = append(filtered, x)
					}
				}
				cmd.Env = filtered
				return cmd
			})
		})
	}
	t.Run("ReadOnlySFTP", func(t *testing.T) {
		proc := run("files", "files", "sftp")
		in, e := proc.StdinPipe()
		check(t, e)
		out, e := proc.StdoutPipe()
		check(t, e)
		check(t, proc.Start())
		defer func() { in.Close(); _ = proc.Wait() }()
		c, e := sftp.NewClientPipe(out, in)
		check(t, e)
		defer c.Close()
		if _, e = c.Stat("/etc/passwd"); e == nil {
			t.Fatal("escaped SFTP root")
		}
		if _, e = c.Stat("../../etc/passwd"); e == nil {
			t.Fatal("relative escape")
		}
		ls, e := c.ReadDir(".")
		check(t, e)
		if len(ls) != 1 || ls[0].Name() != "sample.txt" {
			t.Fatal("unexpected listing")
		}
		f, e := c.Open("sample.txt")
		check(t, e)
		b, e := io.ReadAll(f)
		check(t, e)
		check(t, f.Close())
		if string(b) != "只读样本\n" {
			t.Fatal("read failed")
		}
		if _, e = c.Create("should-not-exist"); !os.IsPermission(e) {
			t.Fatal("write permitted")
		}
		if e = c.Remove("sample.txt"); !os.IsPermission(e) {
			t.Fatal("delete permitted")
		}
		if _, e = c.Stat("sample.txt"); e != nil || !strings.HasSuffix(ag.history(), fps["files"]) {
			t.Fatal("channel or key mismatch")
		}
	})
	t.Run("ReconnectTmux", func(t *testing.T) {
		type snapshot struct{ hostKey, endpoint, account, boot, tmux string }
		read := func(raw string) snapshot {
			t.Helper()
			head, body, ok := strings.Cut(raw, "\n")
			boot, identity, split := strings.Cut(head, ":")
			if !ok || !split || !regexp.MustCompile("^[0-9a-f-]{36}$").MatchString(boot) ||
				!regexp.MustCompile("^[0-9]+:[$][0-9]+:[0-9]+:%[0-9]+:[0-9a-f-]{36}$").MatchString(identity) ||
				!strings.HasSuffix(body, "\n"+identity) || !strings.HasPrefix(body, "RESTORE_OK\n") {
				t.Fatal("untrusted or inconsistent snapshot")
			}
			return snapshot{host, "127.0.0.1:" + port, "view", boot, identity}
		}
		canResume := func(a, b snapshot) bool {
			return a == b && a.hostKey != "" && a.boot != "" && a.tmux != "" && a.account == "view"
		}
		control := func(action string) {
			_, e := fmt.Fprintln(input, action)
			check(t, e)
			if !scan.Scan() || scan.Text() != "ACK" {
				t.Fatal("fixture control failed")
			}
		}
		original := read(query(t, "session"))
		live := run("view", "view", "stream")
		stream, e := live.StdoutPipe()
		check(t, e)
		check(t, live.Start())
		_, e = bufio.NewReader(stream).ReadString('\n')
		killErr := live.Process.Kill()
		waitErr := live.Wait()
		check(t, e)
		check(t, killErr)
		if waitErr == nil {
			t.Fatal("did not interrupt an active SSH client")
		}
		if !canResume(original, read(query(t, "session"))) {
			t.Fatal("same session not recovered")
		}
		changed := original
		changed.boot = "boot-changed"
		if canResume(original, changed) {
			t.Fatal("boot identity changed")
		}
		changed = original
		changed.account = "other"
		if canResume(original, changed) {
			t.Fatal("principal changed")
		}
		control("replace")
		newer := read(query(t, "session"))
		if canResume(original, newer) {
			t.Fatal("same name confused with original")
		}
		control("drop")
		for i := 0; i < 2; i++ {
			e := run("view", "view", "session").Run()
			if x, ok := e.(*exec.ExitError); !ok || x.ExitCode() != 78 {
				t.Fatal("missing session recreated or ambiguous error")
			}
		}
		t.Log("interrupted client recovered; same-name replacement, missing session and changed boot/account refused")
	})
}
func randBytes() []byte { b := make([]byte, 16); _, _ = rand.Read(b); return b }
