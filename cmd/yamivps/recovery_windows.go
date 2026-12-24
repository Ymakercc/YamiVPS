package main

import (
	"context"
	"encoding/json"
	"path"
	"regexp"
	"sort"
	"strings"

	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"
)

type TrashItem struct {
	Slot, Name, RecoveryID string
	Size                   int
	At                     int64
}

// A malformed row must not discard its neighbours. Never use an identifier
// supplied by the peer as the display reference. Reject duplicate slot keys
// across rows even if the companion row is otherwise malformed.
func (r *TrashItem) UnmarshalJSON(data []byte) error {
	var item struct {
		Slot, Name string
		Size       *int
		At         int64
	}
	err := json.Unmarshal(data, &item)
	*r = TrashItem{Slot: item.Slot}
	if err == nil && item.Size != nil {
		r.Name = item.Name
		r.Size = *item.Size
		r.At = item.At
	}
	return nil
}

var slotPattern = regexp.MustCompile("^[a-f0-9]{32}-[a-f0-9]{64}$")

// A display-only reference. Full slot, binding and version checks still gate recovery.
func recoveryID(slot string) string {
	if !slotPattern.MatchString(slot) {
		return ""
	}
	return digest([]byte("yv-recovery-ref-1:" + slot))[:32]
}

func recoveryOp(op string) bool { return op == "quarantine" || op == "restore" || op == "bin" }
func fileLabel(op string) string {
	switch op {
	case "batch":
		return "上传多个文件"
	case "deployOne":
		return "创建并启动容器"
	case "deployStack":
		return "部署 Compose 模板"
	case "deployVolume":
		return "创建 Docker 卷"
	case "deployPull":
		return "拉取 Docker 镜像"
	case "siteEdit":
		return "保存 Nginx 配置"
	case "siteUndo":
		return "恢复 Nginx 配置"
	case "siteNew":
		return "新建 Nginx 站点"
	case "siteEnable":
		return "启用 Nginx 站点"
	case "siteDisable":
		return "停用 Nginx 站点"
	case "siteReload":
		return "重载 Nginx"
	case "composeStart":
		return "启动 Compose 项目"
	case "composeStop":
		return "停止 Compose 项目"
	case "composeRestart":
		return "重启 Compose 项目"
	case "composeUpdate":
		return "更新 Compose 项目"
	case "copy":
		return "复制文件"
	case "move":
		return "移动文件"
	case "rename":
		return "重命名文件"
	case "quarantine":
		return "移入隔离区"
	case "restore":
		return "恢复至原位置"
	}
	return fileKinds[op]
}

// Stable across display-name changes, never across hosts, pins or principals.
// The live approval also binds the entire session and its foreground token.
func recoveryBinding(s *managedSession) string {
	h := s.host
	raw, _ := json.Marshal([]any{"yv-recovery-1", h.Address, h.Port, h.Pin, h.User, s.uid, h.Method, h.Identity, s.admin != nil})
	return digest(raw)
}
func validRecoveryDraft(r FileDraft) bool {
	if !safeManagedPath(r.Path) || r.Text != "" || r.Version != "" {
		return false
	}
	if r.Op == "bin" {
		return r.Slot == "" && strings.Contains(r.Path+"/", "/YamiVPS/")
	}
	if !strings.Contains(r.Path, "/YamiVPS/") || !fileops.LegalName(path.Base(r.Path)) {
		return false
	}
	return r.Op == "quarantine" && r.Slot == "" || r.Op == "restore" && slotPattern.MatchString(r.Slot)
}
func validTrash(folder string, items []TrashItem) bool {
	if len(items) > 128 {
		return false
	}
	seen := map[string]bool{}
	for _, r := range items {
		if !slotPattern.MatchString(r.Slot) || seen[r.Slot] || r.Size < 0 || r.Size > transferLimit || r.At <= 0 || !fileops.LegalName(r.Name) || !safeManagedPath(folder+"/"+r.Name) {
			return false
		}
		seen[r.Slot] = true
	}
	return true
}

// Drop both copies of any repeated slot, even if one appears well formed.
func trashListing(folder string, v fileReply) (FileReview, error) {
	if len(v.Trash) > 128 || v.Skipped < 0 || v.Skipped > 512-len(v.Trash) {
		return FileReview{}, stale
	}
	result := FileReview{Op: "bin", Path: folder, Skipped: v.Skipped, Truncated: v.Truncated}
	counts := map[string]int{}
	for _, row := range v.Trash {
		counts[row.Slot]++
	}
	for _, row := range v.Trash {
		if counts[row.Slot] != 1 || !validTrash(folder, []TrashItem{row}) || row.At > 8640000000000000 {
			result.Skipped++
			continue
		}
		row.RecoveryID = recoveryID(row.Slot)
		result.Trash = append(result.Trash, row)
	}
	return result, nil
}

// Keep the prior encrypted workspace schema readable by older previews. Local
// history may expire; the on-host quarantine is independently discoverable.
func recoveryEvents(rows []FileEvent, events []Event, id, binding string) []FileEvent {
	seen := map[string]bool{}
	for _, e := range events {
		if e.Target != id {
			continue
		}
		parts := strings.Split(e.Action, " · ")
		var ref string
		if len(parts) == 5 && idPattern.MatchString(parts[4]) {
			ref = parts[4]
		} else if len(parts) != 4 {
			continue
		}
		if (parts[0] != "隔离" && parts[0] != "整理" && parts[0] != "配置" && parts[0] != "部署") || parts[1] != binding[:16] || !idPattern.MatchString(parts[3]) || seen[parts[3]] {
			continue
		}
		seen[parts[3]] = true
		state := e.Result
		detail := ""
		if cause, ok := strings.CutPrefix(state, fileUnknown+" · "); ok {
			state = fileUnknown
			detail = recoveryReason(cause)
		}
		if state == filePending {
			state = fileUnknown
		}
		rows = append(rows, FileEvent{At: e.At, Op: parts[2], State: state, ID: parts[3], RecoveryID: ref, Detail: detail})
		if len(seen) >= 10 {
			break
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].At > rows[j].At })
	return rows[:min(len(rows), 10)]
}

// Called with b.mu held; releases it before network I/O. The first durable
// receipt precedes dispatch, so losing the final reply never means success.
func (d *FileDesk) commitRecoveryLocked(s *managedSession, job *remoteJob, id, token string, serial uint64, p *pendingFile, q fileWire, ctx, approve context.Context, focused func() bool) (outcome error) {
	defer func() {
		if deployWrite(q.Op) && outcome == uncertainFile {
			outcome = deployUnknown
		}
		if siteWrite(q.Op) && outcome == uncertainFile {
			outcome = siteUnknown
		}
		if composeWrite(q.Op) && outcome == uncertainFile {
			outcome = composeUnknown
		}
	}()
	b := d.b
	live := func() bool {
		return remoteBuild != "1" && !remotePreviewActive() && d.session(id, token) == s && s.fileSerial == serial &&
			p.binding == managedBinding(s) && q.Binding == recoveryBinding(s) && p.live(b.now()) && approve.Err() == nil && focused()
	}
	if !live() {
		b.mu.Unlock()
		return stale
	}
	label := "隔离 · " + q.Binding[:16] + " · " + fileLabel(q.Op) + " · " + q.Attempt + " · " + recoveryID(q.Ref)
	if pairOp(q.Op) {
		label = "整理 · " + q.Binding[:16] + " · " + fileLabel(q.Op) + " · " + q.Attempt
	}
	if siteWrite(q.Op) {
		label = "配置 · " + q.Binding[:16] + " · " + fileLabel(q.Op) + " · " + q.Attempt
	}
	if deployWrite(q.Op) || composeWrite(q.Op) {
		label = "部署 · " + q.Binding[:16] + " · " + fileLabel(q.Op) + " · " + q.Attempt
	}
	client := s.client
	err := b.audit(id, label, filePending)
	b.mu.Unlock()
	if err != nil {
		return err
	}
	op, stop := transferContext(ctx, q.Op == "deployPull" || q.slow() || pairOp(q.Op) && q.Size > transferLimit)
	defer stop()
	send, end := withDispatch(op, p.until, func() bool { b.mu.Lock(); defer b.mu.Unlock(); return b.begins(s, job, live) })
	defer end()
	q.Commit = true
	if !dispatchValid(send) {
		err = stale
	} else {
		var result fileReply
		result, err = d.run(send, client, q, p.body)
		if err == nil && (result.Parent != q.Parent || result.Hash != q.Hash || result.Size != q.Size || !hexFile.MatchString(result.Version)) {
			err = uncertainFile
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if (d.session(id, token) != s && !b.settled(s, job)) || s.fileSerial != serial || op.Err() != nil {
		return uncertainFile
	}
	state := fileVerified
	if err != nil {
		if fault, ok := err.(*toolError); ok {
			state = fault.state
		} else if _, known := err.(*noFileCommit); known || err == stale {
			state = fileRefused
		} else {
			state = fileUnknown
			if fault, ok := err.(*recoveryUncertain); ok {
				state += " · " + fault.reason
			} else {
				err = uncertainFile
			}
		}
	}
	if b.audit(id, label, state) != nil {
		return uncertainFile
	}
	return err
}
