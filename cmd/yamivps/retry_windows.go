package main

import sshclient "github.com/Ymakercc/YamiVPS/internal/ssh"

// Only fixed labels, counters and process status may reach the renderer.
// No raw stderr, endpoint, agent identity, user or remote stdout is retained.
type RecoveryInfo struct {
	Stage, Cause                       string
	ExitCode                           *int
	UpstreamClosed, Truncated, Sampled bool
}

func (p Preferences) recoveryPolicy() sshclient.Policy {
	return sshclient.Policy{Retries: p.Retries, SlowRetry: p.SlowRetry}
}

// Restore base monitoring only. Interactive input, elevated operations,
// optional polling and extra collection require an explicit new action.
func (b *Backend) resetForRetry(t *tab) {
	t.stopPlan("连接已中断，请重新启用探测")
	t.Watching = false
	t.extended = false
	b.revoke(t)
	t.Token = randomID()
	t.pending = false
	t.Progress = ""
}
