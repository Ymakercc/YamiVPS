package main

import (
	"context"
	"errors"
	"strconv"

	"golang.org/x/crypto/ssh"

	"github.com/Ymakercc/YamiVPS/internal/security"
)

type CheckItem struct {
	Label, Detail string
	OK            bool
}
type PreflightReport struct {
	Failure                      string
	Route, Endpoint, Fingerprint string
	Checks                       []CheckItem
	Ready, Conflict              bool
}

func (r *PreflightReport) add(label, detail string, ok bool) {
	r.Checks = append(r.Checks, CheckItem{label, detail, ok})
}

// The only remote interaction is candidate(): end key exchange before user
// authentication. No signed request, remote command or trust mutation.
func (b *Backend) Preflight(p Profile) (PreflightReport, error) {
	return b.preflightWith(p, candidate)
}
func (b *Backend) preflightWith(p Profile, probe func(context.Context, saved) (string, error)) (PreflightReport, error) {
	var result PreflightReport
	p, e := normalizeEndpoint(p)
	if e != nil {
		return result, e
	}
	b.mu.Lock()
	if !b.alive() {
		b.mu.Unlock()
		return result, locked
	}
	if p.hasRootAccount() {
		b.mu.Unlock()
		return result, rootAccount
	}
	if b.checking || b.busy {
		b.mu.Unlock()
		return result, errors.New("其他检查或验证尚未结束")
	}
	var prior saved
	if p.ID != "" {
		i := b.index(p.ID)
		if i < 0 {
			b.mu.Unlock()
			return result, stale
		}
		prior = b.data.Hosts[i]
	}
	b.checking = true
	ctx := configured(b.ctx, b.data.Settings)
	workspace := b.data
	epoch := b.epoch
	b.mu.Unlock()
	result.Route = p.routeName()
	result.Endpoint = p.Address + " · " + strconv.Itoa(p.Port)
	if security.HasSSH() {
		result.add("OpenSSH", "系统客户端可用", true)
	} else {
		result.add("OpenSSH", "未找到系统 OpenSSH 客户端", false)
	}
	key, err := probe(ctx, saved{Profile: p})
	errKeyOK := err == nil
	result.Ready = true
	if err != nil {
		result.Failure = issueCode(err)
		result.add("网络路径", err.Error(), false)
	} else {
		result.add("网络路径", "已收到 SSH 主机公钥", true)
		result.Fingerprint = fingerprint(key)
		if prior.Pin == "" || prior.Address != p.Address || prior.Port != p.Port {
			result.add("主机指纹", "尚未信任，请从独立渠道核对", false)
		} else if prior.Pin != key {
			result.Conflict = true
			result.add("主机指纹", "与原记录不符，停止连接", false)
		} else {
			result.add("主机指纹", "与已信任的 ED25519 指纹一致", true)
		}
	}
	// Recheck on both sides of the agent call. Switching foreground tabs
	// expires UI results, not evidence against the same pinned endpoint.
	validate := func() error {
		if !b.alive() || b.data != workspace || ctx.Err() != nil {
			return stale
		}
		expired := epoch != b.epoch
		if old, conflict := b.conflictingHost(p, key); errKeyOK && conflict {
			result.Conflict = true
			result.Ready = false
			for i, row := range result.Checks {
				if row.Label == "主机指纹" {
					result.Checks[i] = CheckItem{"主机指纹", "与同一地址已有记录冲突，停止连接", false}
				}
			}
			b.quarantine(old)
			if err := b.audit(old.ID, "连接前检查", "指纹异常"); err != nil {
				return err
			}
		}
		if expired {
			return stale
		}
		if p.ID != "" {
			if i := b.index(p.ID); i < 0 || b.data.Hosts[i] != prior {
				return stale
			}
		}
		return nil
	}
	b.mu.Lock()
	if e = validate(); e != nil || result.Conflict {
		b.checking = false
		b.mu.Unlock()
		if e != nil {
			return PreflightReport{}, e
		}
		return result, nil
	}
	b.mu.Unlock()
	keys, err := systemAgent(ctx)
	loaded := map[string]bool{}
	for _, k := range keys {
		loaded[ssh.FingerprintSHA256(k)] = true
	}
	if err != nil {
		result.add("SSH Agent", err.Error(), false)
	} else {
		result.add("SSH Agent", "可用公钥 "+strconv.Itoa(len(keys))+" 把", len(keys) > 0)
	}
	if p.User == "root" || !namePattern.MatchString(p.User) {
		result.add("日常账号", "请指定独立的非 root 普通账号", false)
	} else {
		result.add("日常账号", "格式有效，尚未验证远端权限", true)
	}
	identity := func(label, fp string) {
		if !keyPattern.MatchString(fp) {
			result.add(label, "请指定公钥指纹", false)
		} else if !loaded[fp] {
			result.add(label, "未在系统密钥代理中找到", false)
		} else {
			result.add(label, "已找到指定公钥", true)
		}
	}
	identity("日常密钥", p.Identity)
	if p.FilesUser != "" || p.FilesKey != "" {
		identity("文件密钥", p.FilesKey)
	}
	if p.Admin != "" || p.AdminKey != "" {
		identity("管理密钥", p.AdminKey)
	}
	if _, e := normalize(p); e != nil {
		result.add("档案格式", e.Error(), false)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.checking = false
	if e = validate(); e != nil {
		return PreflightReport{}, e
	}
	for _, row := range result.Checks {
		if !row.OK && row.Label != "主机指纹" {
			result.Ready = false
		}
	}
	result.Ready = result.Ready && !result.Conflict && result.Fingerprint != ""
	return result, nil
}
