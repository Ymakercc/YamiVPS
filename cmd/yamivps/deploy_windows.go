package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

//go:embed scripts/docker_deploy.py
var deployProgram string
var deployCommand = "/usr/bin/python3 -I -S -B -c '" + strings.ReplaceAll(deployProgram, "'", "'\"'\"'") + "' \"${SSH_CONNECTION##* }\""

const volumeHelper = "busybox@sha256:5b0da975d434fb4475a57a353c505122dffbe8b066b7414a3a4391e20bc41028"

var deployName = regexp.MustCompile("^[a-z][a-z0-9-]{0,23}$")
var deployRef = regexp.MustCompile("^(?:[a-z0-9]+(?:[-_][a-z0-9]+)*/)?[a-z0-9]+(?:[-_][a-z0-9]+)*@sha256:[0-9a-f]{64}$")
var deployRejected = errors.New("请在本机开启 sudo，检查名称、镜像摘要、端口和专用卷。")
var deployUnknown = errors.New("Docker 结果待核对。可能保留了容器或未初始化的卷。请核对状态，勿重复提交或启动残留的辅助容器。")

// Field order matches the canonical JSON hashed by the isolated helper.
type DeployService struct {
	Host        int
	Image, Name string
	Target      int
	Volume      string
}
type DeployDraft struct {
	Image, Name, Op string
	Services        []DeployService
}
type DeployView struct {
	Helper                string
	Images, Volumes       []string
	Ticket, Summary, Hash string
	Until                 int64
}

func deployWrite(op string) bool {
	return op == "deployOne" || op == "deployStack" || op == "deployPull" || op == "deployVolume"
}
func deployOp(op string) bool { return op == "deployList" || deployWrite(op) }
func validImage(ref string) bool {
	return len(ref) <= 160 && deployRef.MatchString(ref) && !strings.HasPrefix(ref, "localhost/") && !strings.HasPrefix(ref, "library/")
}
func validVolume(v string) bool { return strings.HasPrefix(v, "yv-") && deployName.MatchString(v[3:]) }
func (r DeployDraft) valid(port int) bool {
	if !deployOp(r.Op) || port < 1 || port > 65535 {
		return false
	}
	switch r.Op {
	case "deployList":
		return r.Name == "" && r.Image == "" && len(r.Services) == 0
	case "deployVolume":
		return deployName.MatchString(r.Name) && r.Image == "" && len(r.Services) == 0
	case "deployPull":
		return validImage(r.Image) && r.Name == "" && len(r.Services) == 0
	}
	if !deployName.MatchString(r.Name) || r.Image != "" || len(r.Services) < 1 || len(r.Services) > 4 || r.Op == "deployOne" && len(r.Services) != 1 {
		return false
	}
	names, volumes, ports := map[string]bool{}, map[string]bool{}, map[int]bool{port: true}
	for _, v := range r.Services {
		if !deployName.MatchString(v.Name) || names[v.Name] || !validImage(v.Image) {
			return false
		}
		for _, key := range []string{"yv-" + r.Name + "-" + v.Name, v.Image[strings.LastIndex(v.Image, "/")+1:]} {
			if critical.MatchString(key) || opSpecial.MatchString(key) {
				return false
			}
		}
		names[v.Name] = true
		if v.Volume != "" {
			if !validVolume(v.Volume) || volumes[v.Volume] {
				return false
			}
			volumes[v.Volume] = true
		}
		if v.Host != 0 || v.Target != 0 {
			if v.Host < 1024 || v.Host > 65535 || v.Target < 1 || v.Target > 65535 || v.Target == 22 || v.Target == port || ports[v.Host] {
				return false
			}
			ports[v.Host] = true
		}
	}
	return true
}
func (r DeployDraft) summary() string {
	switch r.Op {
	case "deployVolume":
		return "新建并初始化服务器卷 yv-" + r.Name + "\r\n仅修改新空卷 /data 的属主和权限为 65532:65532、0700。断网辅助容器以 root 运行，仅保留 CHOWN。再用 UID 65532 写入、读回并移除测试文件。成功后移除辅助容器。\r\n固定镜像 " + volumeHelper
	case "deployPull":
		return "从 Docker Hub 拉取 " + r.Image + "，不启动容器"
	}
	lines := []string{fmt.Sprintf("创建并启动 %d 项 · 每项 256 MiB / 0.5 CPU · 只读根目录 · UID 65532 · bridge", len(r.Services))}
	for _, v := range r.Services {
		network, mount := "不发布端口", "无数据卷"
		if v.Host != 0 {
			network = fmt.Sprintf("127.0.0.1:%d → %d/tcp", v.Host, v.Target)
		}
		if v.Volume != "" {
			mount = v.Volume + " → /data 读写挂载，请勿使用初始化结果待核对的卷"
		}
		lines = append(lines, "yv-"+r.Name+"-"+v.Name+"   "+network+"   "+mount+"\r\n"+v.Image)
	}
	return strings.Join(lines, "\r\n")
}
func validInventory(list []string, valid func(string) bool) bool {
	if list == nil || len(list) > 256 {
		return false
	}
	for i, item := range list {
		if !valid(item) || i > 0 && item <= list[i-1] {
			return false
		}
	}
	return true
}

func (d *FileDesk) Deploy(id, token string, r DeployDraft) (DeployView, error) {
	var empty DeployView
	if remoteBuild == "1" || remotePreviewActive() {
		return empty, remoteRestricted
	}
	if !deployOp(r.Op) || len(r.Services) > 4 || d.front == nil || !d.front() {
		return empty, deployRejected
	}
	b := d.b
	b.mu.Lock()
	s := d.session(id, token)
	if s == nil || !r.valid(s.host.Port) || s.admin == nil || s.uid == "0" || s.host.User == "root" || s.reading || b.busy || s.operationContext().Err() != nil {
		b.mu.Unlock()
		return empty, deployRejected
	}
	s.ops.leave()
	s.shell.hide()
	s.forgetFile()
	serial := s.fileSerial
	ctx, cancel := fileContext(s.operationContext())
	s.fileCancel = cancel
	s.reading = true
	r.Services = append([]DeployService(nil), r.Services...)
	q := fileWire{Op: r.Op, Deployment: &r, ServerPort: s.host.Port, ID: randomID(), Binding: recoveryBinding(s), sudo: true, User: "root", UID: "0"}
	p := &pendingFile{binding: managedBinding(s)}
	b.mu.Unlock()
	defer func() { cancel(); b.mu.Lock(); s.fileCancel = nil; s.reading = false; b.mu.Unlock() }()
	keep := false
	if deployWrite(r.Op) {
		if d.watch == nil {
			return empty, focusExpired
		}
		p.focus = d.watch(s.ctx)
		defer func() {
			if !keep {
				p.focus.close()
			}
		}()
		if !p.focus.valid() || !d.front() {
			return empty, focusExpired
		}
	}
	v, e := d.run(ctx, s.client, q, nil)
	if e != nil {
		return empty, e
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if d.session(id, token) != s || s.admin == nil || s.fileSerial != serial || ctx.Err() != nil || q.Binding != recoveryBinding(s) || !d.front() || remoteBuild == "1" || remotePreviewActive() {
		return empty, stale
	}
	if r.Op == "deployList" {
		if !validInventory(v.Images, validImage) || !validInventory(v.Volumes, validVolume) {
			return empty, deployRejected
		}
		return DeployView{Helper: volumeHelper, Images: v.Images, Volumes: v.Volumes}, nil
	}
	raw, err := json.Marshal(r)
	if err != nil || !p.focus.valid() || !hexFile.MatchString(v.Parent) || v.Hash != digest(raw) || v.Size != len(raw) {
		return empty, deployRejected
	}
	q.Parent, q.Hash, q.Size = v.Parent, v.Hash, v.Size
	p.until = s.limitReview(b.now().Add(90 * time.Second))
	out := DeployView{Summary: r.summary(), Ticket: randomID(), Hash: q.Hash, Until: p.until.UnixMilli()}
	p.wire = q
	p.review = FileReview{sudo: true, Verify: true, Confirm: true, Ticket: out.Ticket, Op: q.Op, Path: "Docker Engine", New: out.Summary, Hash: q.Hash, Size: q.Size, Until: out.Until}
	s.filePlan = p
	keep = true
	return out, nil
}
