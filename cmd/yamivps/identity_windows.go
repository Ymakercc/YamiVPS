package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/Ymakercc/YamiVPS/internal/security"
)

type PublicIdentity struct{ Fingerprint, Algorithm, PublicKey string }
type LocalSetup struct {
	OpenSSH, Agent bool
	Detail         string
	Keys           []PublicIdentity
}

var unknownAdd = errors.New("无法确认密钥是否已登记。请先重新检测公钥列表，不要重复生成")

func describeKey(k ssh.PublicKey) PublicIdentity {
	return PublicIdentity{ssh.FingerprintSHA256(k), k.Type(), strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))}
}

func (b *Backend) LocalSetup() (LocalSetup, error) {
	b.mu.Lock()
	if !b.alive() {
		b.mu.Unlock()
		return LocalSetup{}, locked
	}
	epoch, version, ctx := b.epoch, b.agentVersion, b.ctx
	b.mu.Unlock()
	s := LocalSetup{OpenSSH: security.HasSSH(), Keys: []PublicIdentity{}}
	keys, e := systemAgent(ctx)
	s.Agent = e == nil
	if e != nil {
		s.Detail = e.Error()
	} else if len(keys) == 0 {
		s.Detail = "服务可用，尚无支持的公钥。可使用已备份的密钥或生成新密钥"
	} else {
		s.Detail = "已连接系统密钥代理"
	}
	seen := map[string]bool{}
	for _, k := range keys {
		row := describeKey(k)
		if !seen[row.Fingerprint] {
			s.Keys = append(s.Keys, row)
			seen[row.Fingerprint] = true
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() || epoch != b.epoch || version != b.agentVersion {
		return LocalSetup{}, stale
	}
	if s.Agent && !b.busy {
		b.reviewAgent = false
	}
	return s, nil
}

// Only this method is exposed through Wails. No pipe, key material, comment,
// executable or command is supplied by the renderer.
func (b *Backend) GenerateIdentity() (PublicIdentity, error) {
	return b.issueIdentity(verifyEnrollment, security.OpenAgent)
}

func (b *Backend) issueIdentity(confirm func(context.Context) bool, open func(context.Context) (net.Conn, error)) (PublicIdentity, error) {
	var none PublicIdentity
	b.mu.Lock()
	if !b.alive() || b.busy || b.checking {
		b.mu.Unlock()
		return none, denied
	}
	if b.reviewAgent {
		b.mu.Unlock()
		return none, unknownAdd
	}
	b.busy = true
	epoch := b.epoch
	ctx, cancel := context.WithTimeout(b.ctx, 80*time.Second)
	b.mu.Unlock()
	defer cancel()
	defer func() { b.mu.Lock(); b.busy = false; b.mu.Unlock() }()
	if !confirm(ctx) || ctx.Err() != nil {
		b.mu.Lock()
		if b.alive() && epoch == b.epoch {
			_ = b.audit("", "生成密钥", "未通过本机验证")
		}
		b.mu.Unlock()
		return none, denied
	}
	b.mu.Lock()
	valid := b.alive() && b.epoch == epoch && ctx.Err() == nil
	b.mu.Unlock()
	if !valid {
		return none, stale
	}
	pipe, e := open(ctx)
	if e != nil {
		return none, e
	}
	defer pipe.Close()
	client := agent.NewClient(pipe)
	if _, e := client.List(); e != nil {
		return none, security.ErrAgent
	}
	pub, priv, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		return none, errors.New("系统无法生成密钥")
	}
	defer clear(priv)
	k, e := ssh.NewPublicKey(pub)
	if e != nil {
		return none, invalid
	}
	row := describeKey(k)
	// Serialize the final check and bounded Agent commit with Lock().
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() || epoch != b.epoch || ctx.Err() != nil {
		return none, stale
	}
	if e := b.audit("", "生成密钥", "已授权，待核实"); e != nil {
		return none, e
	}
	if !b.alive() || ctx.Err() != nil {
		return none, stale
	}
	if pipe.SetDeadline(time.Now().Add(900*time.Millisecond)) != nil {
		return none, security.ErrAgent
	}
	// A list started before Add cannot resolve an ambiguous result.
	b.agentVersion++
	b.reviewAgent = true
	e = client.Add(agent.AddedKey{PrivateKey: priv, Comment: "YamiVPS ED25519"})
	clear(priv)
	if e == nil {
		if entries, err := client.List(); err == nil {
			for _, item := range entries {
				if ssh.FingerprintSHA256(item) == row.Fingerprint {
					if !b.alive() || ctx.Err() != nil {
						return none, unknownAdd
					}
					if b.audit("", "生成密钥", "已回读公钥") != nil {
						return none, unknownAdd
					}
					b.reviewAgent = false
					return row, nil
				}
			}
		}
	}
	_ = b.audit("", "生成密钥", "结果未知，请复查")
	return none, unknownAdd
}
