package main

// Every approved change needs the native confirmation window. This file is the
// only place that decides whether Windows Hello is required as well. Ordinary
// and direct root sessions always verify. A sudo session was verified when it
// was enabled, so only listed low-impact actions may skip a second check.
// Anything unlisted, including future actions, requires verification.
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
	return deployWrite(q.Op) || siteWrite(q.Op) || recoveryOp(q.Op) || pairOp(q.Op) || q.Stream
}
func fileNeedsHello(q fileWire) bool {
	if !q.sudo || guardedFile(q) {
		return true
	}
	switch q.Op {
	case "mkdir", "upload", "resume", "download":
		return false
	}
	return true
}
