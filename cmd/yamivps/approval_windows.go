package main

import (
	"context"
	"strings"
	"time"
)

// This file is the only place that decides how a change is approved.
//
// Strict mode ("" in stored preferences) keeps the M8.8.2 rules: every change
// needs the native confirmation window, and only listed low-impact sudo actions
// may skip Windows Hello. Balanced mode sorts changes into three levels.
// Anything unlisted, including future actions, is high risk in both modes.
const (
	modeStrict   = ""
	modeBalanced = "balanced"
	helloWindow  = 15 * time.Minute
)

type riskLevel int

const (
	riskHigh   riskLevel = iota // Windows Hello every time
	riskImpact                  // one native confirmation, Hello if not verified recently
	riskDaily                   // no extra prompt while the workspace is unlocked
)

type approval struct{ confirm, hello bool }

// Direct root logins never use these levels. See managedSession.relaxed.
func (r riskLevel) require(recent bool) approval {
	switch r {
	case riskDaily:
		return approval{}
	case riskImpact:
		return approval{confirm: true, hello: !recent}
	}
	return approval{confirm: true, hello: true}
}

func opRisk(action string) riskLevel {
	switch action {
	case "start", "enable", "reload":
		return riskDaily
	case "restart", "stop", "disable", "term":
		return riskImpact
	}
	return riskHigh
}
func fileRisk(op string) riskLevel {
	switch op {
	case "mkdir", "upload", "resume", "download", "batch", "siteReload", "composeStart":
		return riskDaily
	case "siteEdit", "siteUndo", "siteNew", "siteEnable", "siteDisable", "composeStop", "composeRestart":
		return riskImpact
	case "replace", "rollback", "quarantine", "restore", "move", "copy", "rename":
		return riskImpact
	}
	return riskHigh
}

// wireRisk also looks at where a file goes and what it replaces.
func wireRisk(q fileWire) riskLevel {
	level := fileRisk(q.Op)
	if q.careful {
		return riskHigh
	}
	if composeWrite(q.Op) || siteWrite(q.Op) {
		return level
	}
	if level != riskDaily || q.Op == "download" {
		return level
	}
	if q.overwrites() || q.sudo && !strings.HasPrefix(q.Path+"/", "/root/") {
		return riskImpact
	}
	return level
}

func opNeedsHello(sudo bool, action string) bool {
	if !sudo {
		return true
	}
	switch action {
	case "allow", "start", "enable", "reload":
		return false
	}
	return true
}

// Operations that also require an unbroken foreground window.
func guardedFile(q fileWire) bool {
	return deployWrite(q.Op) || siteWrite(q.Op) || composeWrite(q.Op) || recoveryOp(q.Op) || pairOp(q.Op) || q.Stream
}
func fileNeedsHello(q fileWire) bool {
	if !q.sudo || guardedFile(q) || wireRisk(q) != riskDaily {
		return true
	}
	switch q.Op {
	case "mkdir", "upload", "resume", "download":
		return false
	}
	return true
}

// Remote preview builds always follow the strict rules.
func (p Preferences) balanced() bool {
	return p.Mode == modeBalanced && remoteBuild != "1" && !remotePreviewActive()
}
func (b *Backend) balanced() bool { return b.data != nil && b.data.Settings.balanced() }

func (b *Backend) approveOp(s *managedSession, row opRow, action string) approval {
	if row.Caution != "" && action != "allow" {
		return riskHigh.require(false)
	}
	if s.relaxed && b.balanced() {
		return opRisk(action).require(b.recentHello())
	}
	return approval{confirm: true, hello: opNeedsHello(s.admin != nil, action)}
}
func (b *Backend) approveFile(s *managedSession, q fileWire) approval {
	if s.relaxed && b.balanced() {
		return wireRisk(q).require(b.recentHello())
	}
	return approval{confirm: true, hello: fileNeedsHello(q)}
}

// In balanced mode these may continue while another window is in front.
func (s *managedSession) guarded(q fileWire) bool {
	return guardedFile(q) && !(s.relaxed && (fileRisk(q.Op) == riskDaily || siteWrite(q.Op) || composeWrite(q.Op)))
}

// Both clocks must agree, so neither sleep nor a clock change extends it.
func (b *Backend) recentHello() bool {
	if b.helloAt.IsZero() {
		return false
	}
	now := b.now()
	wall := now.UnixMilli() - b.helloAt.UnixMilli()
	age := now.Sub(b.helloAt)
	return age >= 0 && age < helloWindow && wall >= 0 && wall < helloWindow.Milliseconds()
}

// hello verifies the person and records when. A lock that arrives while the
// system prompt is open must not leave a fresh verification behind.
func (b *Backend) hello(ctx context.Context) bool {
	b.mu.Lock()
	vault, serial := b.data, b.lockSerial
	b.mu.Unlock()
	if !b.verify(ctx) {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.data != nil && b.data == vault && b.lockSerial == serial && !b.screen {
		b.helloAt = b.now()
	}
	return true
}

// helloText is shown by the Windows Hello prompt itself, so that prompt can
// name the exact target. It never carries a secret.
type helloText struct{}

func withHelloText(ctx context.Context, text string) context.Context {
	return context.WithValue(ctx, helloText{}, text)
}
func helloPrompt(ctx context.Context) string {
	text, _ := ctx.Value(helloText{}).(string)
	if !validPrompt(text) {
		return ""
	}
	return text
}
func validPrompt(text string) bool { return text != "" && len(text) <= 400 && opClean(text, 400) }
