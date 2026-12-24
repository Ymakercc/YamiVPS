package main

import (
	_ "embed"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Compose projects that already exist on the server. Files are edited through
// the ordinary file operations. This part tests them and applies the result.

//go:embed scripts/compose_projects.py
var composeProgram string
var composeCommand = "/usr/bin/python3 -I -S -B -c '" + strings.ReplaceAll(programPart(opProgram)+composeProgram, "'", "'\"'\"'") + "' \"$SSH_CONNECTION\""

var composeRejected = errors.New("直接用 root 登录时暂不支持管理 Compose 项目。请用普通账户登录，需要时开启管理员模式。")
var composeUnknown = errors.New("没有收到完整结果，更新可能仍在服务器上继续。请稍后刷新核对容器，不要重复提交。")
var composeName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,100}$`)

type ComposeDraft struct {
	Op, Project, Path, Text string
	Pull                    bool
}
type ComposeContainer struct{ Name, Service, State, Health, Image, Ports, Caution, Reason string }
type ComposeProject struct {
	Name, Folder, Update, Reason, Caution string
	Actions, Files, Env                   []string
	Containers                            []ComposeContainer
}
type ComposeStep struct {
	Service, Image, Before, Change string
	Build                          bool
}
type composeReply struct {
	Projects []ComposeProject
	Steps    []ComposeStep
	Mounts   [][]string // service, folder in the container, source now, source after
	Left     []string   // running services that the file no longer has
	Warnings []string   // variables without a value
	Caution  string
}
type ComposeView struct {
	composeReply
	FileReview
}

func composeWrite(op string) bool {
	switch op {
	case "composeStart", "composeStop", "composeRestart", "composeUpdate":
		return true
	}
	return false
}
func composeOp(op string) bool {
	return composeWrite(op) || op == "composeList" || op == "composeCheck"
}
func (r ComposeDraft) valid() bool {
	checks := r.Op == "composeCheck"
	return composeOp(r.Op) && (r.Op == "composeList") == (r.Project == "") && (r.Project == "" || composeName.MatchString(r.Project)) &&
		checks == (r.Path != "") && checks == (r.Text != "") && (!checks || hostPath(r.Path) && hostText([]byte(r.Text))) && (!r.Pull || r.Op == "composeUpdate")
}

var composeReasons = map[string]string{
	"composeMixed": "各容器来自不同的 Compose 文件，请在终端中更新。",
	"composeFiles": "找不到启动项目时使用的 Compose 文件或环境文件，请在终端中更新。",
	"composePort":  "项目占用或将占用当前 SSH 端口，在此仅供查看。",
}

func (d *FileDesk) Compose(id, token string, r ComposeDraft) (ComposeView, error) {
	var view ComposeView
	if !r.valid() {
		return view, errors.New(numbers["path"])
	}
	q := fileWire{Op: r.Op, Path: r.Path, Project: r.Project, Pull: r.Pull}
	v, review, e := d.toolReview(id, token, q, []byte(r.Text), composeRejected, func(q *fileWire, v fileReply, out *FileReview) error {
		if !v.composeReply.valid() {
			return stale
		}
		if !composeWrite(r.Op) {
			return nil
		}
		if !hexFile.MatchString(v.Version) {
			return stale
		}
		q.Parent, q.Hash, q.Size, q.Version, q.careful = v.Parent, v.Hash, v.Size, v.Version, v.Caution != ""
		out.Path = r.Project
		out.Note = "\r\n项目   " + r.Project
		if r.Op == "composeUpdate" {
			if len(v.Steps) == 0 {
				return stale
			}
			out.Note += v.composeReply.note(r.Pull)
		}
		return nil
	})
	if e != nil {
		return view, e
	}
	for i, p := range v.Projects {
		if p.Update != "" {
			v.Projects[i].Update = composeReasons[p.Update]
		}
		if p.Reason != "" {
			v.Projects[i].Reason = opReasons[p.Reason]
		}
		for k, c := range p.Containers {
			if c.Reason != "" {
				p.Containers[k].Reason = opReasons[c.Reason]
			}
		}
	}
	view.FileReview, view.composeReply = review, v.composeReply
	return view, nil
}

func (v composeReply) note(pull bool) string {
	text := "\r\n镜像   使用服务器上已有的镜像"
	if pull {
		text = "\r\n镜像   先拉取最新镜像"
	}
	for _, m := range v.Mounts {
		after := m[3]
		if after == "" {
			after = "不再挂载"
		}
		text += fmt.Sprintf("\r\n数据位置变化   %s %s：%s → %s", m[0], m[1], m[2], after)
	}
	for _, s := range v.Steps {
		change := map[string]string{"new": "新建", "config": "配置有变化"}[s.Change]
		if change == "" {
			change = "配置不变"
		}
		text += "\r\n" + s.Service + "   " + change + "   " + s.Image
	}
	return text
}

// Everything here is shown to the person, so it must be plain, bounded text.
func (v composeReply) valid() bool {
	plain := func(max int, list ...string) bool {
		return !slices.ContainsFunc(list, func(s string) bool { return len(s) > max || shownText(s) != s })
	}
	if len(v.Projects) > 400 || len(v.Steps) > 100 || len(v.Mounts) > 200 || len(v.Warnings) > 20 || !plain(400, v.Left...) || !plain(64, v.Warnings...) || !plain(20, v.Caution) {
		return false
	}
	for _, p := range v.Projects {
		if !composeName.MatchString(p.Name) || !plain(4096, p.Folder) || p.Update != "" && composeReasons[p.Update] == "" || p.Reason != "" && opReasons[p.Reason] == "" || len(p.Containers) == 0 {
			return false
		}
		for _, a := range p.Actions {
			if !composeWrite(a) {
				return false
			}
		}
		for _, f := range append(slices.Clone(p.Files), p.Env...) {
			if !hostPath(f) {
				return false
			}
		}
		for _, c := range p.Containers {
			if !plain(800, c.Name, c.Service, c.State, c.Health, c.Image, c.Ports, c.Caution) || c.Reason != "" && opReasons[c.Reason] == "" {
				return false
			}
		}
	}
	for _, s := range v.Steps {
		if !plain(800, s.Service, s.Image, s.Before) || s.Change != "" && s.Change != "new" && s.Change != "config" {
			return false
		}
	}
	for _, m := range v.Mounts {
		if len(m) != 4 || !plain(800, m...) {
			return false
		}
	}
	return true
}
