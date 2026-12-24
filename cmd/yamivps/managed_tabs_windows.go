package main

import "errors"

// Only the foreground slot accepts RPCs. Parked sessions retain their SSH
// transport and PTYs, never an input lease, review ticket or usable token.
const maxManaged = 4

type ManagedTab struct {
	Relaxed, Recovering, Settling bool
	Lost, Terminals               int
	HasSudo, AdminLocalOnly       bool
	Admin                         bool
	ID, Instance                  string
	Until                         int64
}

func (b *Backend) managedOpen(id string) bool {
	return b.parked[id] != nil || (b.managed != nil && b.managed.id == id)
}

func (b *Backend) endParked(id string) {
	if s := b.parked[id]; s != nil {
		b.endMonitor(s)
		delete(b.parked, id)
		s.dropAdmin()
		s.shell.shutdown()
		s.ops.clear()
		s.forgetFile()
		s.cancel()
	}
}

// A monitoring tab change invalidates foreground monitoring approvals only.
// Lock, workspace replacement and trust conflicts still revoke parked sessions.
func (b *Backend) nextMonitorEpoch() {
	for _, s := range b.parked {
		if s.epoch == b.epoch {
			s.epoch++
		}
	}
	b.epoch++
}

// Switch atomically compares both ends of a navigation request. An empty
// destination means the overview or a form. Switching never starts a login.
func (m *Management) Switch(from, token, to, instance string) error {
	b := m.b
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return locked
	}
	if b.active != "" || b.busy {
		return stale
	}
	cur, next := b.managed, b.parked[to]
	if to == "" {
		if instance != "" {
			return stale
		}
	} else if next == nil || instance == "" || next.instance != instance || next.client == nil && !next.recovering || b.isolated[to] {
		return stale
	}
	if cur != nil {
		if cur.id != from || token == "" || cur.token != token || cur.client == nil && !cur.recovering {
			return stale
		}
		if cur.reading || cur.filePlan != nil || cur.ops.plan != nil || cur.shell.pending != nil {
			return errors.New("当前操作尚未结束，请先完成或取消后再切换")
		}
		for _, p := range cur.shell.panes {
			if p.writing {
				return errors.New("正在发送终端输入，请稍后切换")
			}
		}
		cur.shell.hide()
		cur.ops.leave()
		cur.forgetFile()
		cur.token = ""
		if b.parked == nil {
			b.parked = make(map[string]*managedSession)
		}
		b.parked[from] = cur
	} else if from != "" || token != "" {
		return stale
	}
	if next != nil {
		delete(b.parked, to)
		next.token = randomID()
	}
	b.managed = next
	return nil
}

func (m *Management) CloseTab(id, instance string) error {
	b := m.b
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.alive() {
		return locked
	}
	if instance == "" {
		return stale
	}
	if s := b.managed; s != nil && s.id == id && s.instance == instance {
		s.monitor.byUser = true
		b.endFront()
		return nil
	}
	if s := b.parked[id]; s != nil && s.instance == instance {
		s.monitor.byUser = true
		b.endParked(id)
		return nil
	}
	return stale
}
