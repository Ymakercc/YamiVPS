package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

//go:embed scripts/managed_inspect.py
var inspectProgram string
var inspectCommand = "/usr/bin/python3 -I -S -B -c '" + strings.ReplaceAll(inspectProgram, "'", "'\"'\"'") + "'"

type InterfaceStat struct{ Name, Received, Sent, RxErrors, TxErrors string }
type BoundSocket struct {
	Protocol, Address, Process string
	Port, Pid                  int
}
type FirewallChain struct {
	Family, Table, Chain, Hook, Policy string
	Rules, Accept, Drop, Reject        int
}
type Inspection struct {
	Kind       string
	Partial    bool
	Interfaces []InterfaceStat
	Sockets    []BoundSocket
	Chains     []FirewallChain
}

var inspectionName = regexp.MustCompile("^[A-Za-z0-9_.:@+-]{1,64}$")
var badInspection = errors.New("诊断数据不完整或格式不受支持，未显示未经核实的结果")

func validInspectionName(s string) bool {
	return inspectionName.MatchString(s) && !opMetadataSecret.MatchString(s)
}
func (s Inspection) valid(kind string) bool {
	if s.Kind != kind || (kind != "interfaces") != (s.Interfaces == nil) || (kind != "listeners") != (s.Sockets == nil) || (kind != "firewall") != (s.Chains == nil) {
		return false
	}
	if len(s.Interfaces) > 128 || len(s.Sockets) > 400 || len(s.Chains) > 256 {
		return false
	}
	seen := map[string]bool{}
	for _, r := range s.Interfaces {
		if !validInspectionName(r.Name) || seen[r.Name] {
			return false
		}
		seen[r.Name] = true
		for _, value := range []string{r.Received, r.Sent, r.RxErrors, r.TxErrors} {
			n, e := strconv.ParseUint(value, 10, 64)
			if e != nil || strconv.FormatUint(n, 10) != value {
				return false
			}
		}
	}
	for _, r := range s.Sockets {
		addr, e := netip.ParseAddr(r.Address)
		if e != nil || addr.Zone() != "" || r.Port < 1 || r.Port > 65535 || r.Protocol != "TCP" && r.Protocol != "UDP" || r.Pid < 0 || r.Pid > 4194304 ||
			(r.Pid == 0) != (r.Process == "") || r.Pid > 0 && !validInspectionName(r.Process) {
			return false
		}
	}
	for _, r := range s.Chains {
		key := r.Family + "/" + r.Table + "/" + r.Chain
		if seen[key] || !validInspectionName(r.Table) || !validInspectionName(r.Chain) ||
			!slices.Contains([]string{"ip", "ip6", "inet", "arp", "bridge", "netdev"}, r.Family) ||
			!slices.Contains([]string{"", "prerouting", "input", "forward", "output", "postrouting", "ingress", "egress"}, r.Hook) ||
			!slices.Contains([]string{"", "accept", "drop"}, r.Policy) || r.Hook == "" && r.Policy != "" {
			return false
		}
		seen[key] = true
		for _, n := range []int{r.Rules, r.Accept, r.Drop, r.Reject} {
			if n < 0 || n > 8192 {
				return false
			}
		}
		if r.Accept+r.Drop+r.Reject > r.Rules {
			return false
		}
	}
	return kind == "interfaces" || kind == "listeners" || kind == "firewall"
}

func decodeInspection(kind string, reply opReply) (Inspection, error) {
	if reply.Error != "" {
		switch reply.Error {
		case "missing":
			return Inspection{}, errors.New("缺少所需的 Linux 接口或 nft 工具，未自动安装")
		case "unavailable":
			return Inspection{}, errors.New("无权读取或主机不支持此查询，无法判断当前状态。未尝试提权")
		case "unsupported":
			return Inspection{}, badInspection
		default:
			return Inspection{}, opError(reply.Error)
		}
	}
	var v Inspection
	dec := json.NewDecoder(bytes.NewReader(reply.Snapshot))
	dec.DisallowUnknownFields()
	if reply.Log != "" || reply.Result != "" || reply.Rows != nil || reply.Truncated || dec.Decode(&v) != nil || dec.Decode(new(any)) != io.EOF || !v.valid(kind) {
		return Inspection{}, badInspection
	}
	return v, nil
}

// Inspect has no action, target or ticket parameter. Local drafts never enter the SSH request.
func (d *OpsDesk) Inspect(id, token, kind string) (Inspection, error) {
	if kind != "interfaces" && kind != "listeners" && kind != "firewall" {
		return Inspection{}, opAccess
	}
	b := d.b
	b.mu.Lock()
	s := d.current(id, token)
	if s == nil || s.reading || b.busy || s.filePlan != nil {
		b.mu.Unlock()
		return Inspection{}, stale
	}
	s.ops.leave()
	s.shell.hide()
	serial := s.ops.serial
	ctx, cancel := context.WithTimeout(s.ctx, 12*time.Second)
	s.reading = true
	s.ops.cancel = cancel
	q := opWire{Kind: kind, Mode: "inspect", User: s.host.User, UID: s.uid}
	b.mu.Unlock()

	reply, e := d.run(ctx, s.client, q)
	b.mu.Lock()
	defer b.mu.Unlock()
	defer cancel()
	s.reading = false
	s.ops.cancel = nil
	if d.current(id, token) != s || s.ops.serial != serial {
		return Inspection{}, stale
	}
	if ctx.Err() == context.DeadlineExceeded {
		return Inspection{}, opError("timeout")
	}
	if ctx.Err() != nil {
		return Inspection{}, stale
	}
	if e != nil {
		return Inspection{}, e
	}
	return decodeInspection(kind, reply)
}
