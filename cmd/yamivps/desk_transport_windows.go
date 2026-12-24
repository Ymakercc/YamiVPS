package main

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	fileops "github.com/Ymakercc/YamiVPS/internal/sftp"

	"golang.org/x/crypto/ssh"
	"golang.org/x/sys/windows"
)

//go:embed scripts/managed_files.py
var fileProgram string

const transferLimit = 16 << 20
const textLimit = 64 << 10

// Only this compiled-in program becomes a command. All names and bytes travel
// separately via stdin, never through the remote shell or command arguments.
var fileCommand = "/usr/bin/python3 -I -S -B -c '" + strings.ReplaceAll(fileProgram, "'", "'\"'\"'") + "'"

type fileWire struct {
	Wide                                                              bool         `json:",omitempty"` // use scripts/host_files.py
	Manifest, Count                                                   int          `json:",omitempty"`
	Deployment                                                        *DeployDraft `json:",omitempty"`
	ServerPort                                                        int          `json:",omitempty"`
	Project                                                           string       `json:",omitempty"`
	Pull                                                              bool         `json:",omitempty"`
	careful                                                           bool         // a container here can cut the connection
	Destination                                                       string       `json:",omitempty"`
	Stream                                                            bool         `json:",omitempty"`
	Binding                                                           string       `json:",omitempty"`
	sudo                                                              bool         // internal only, never sourced from JSON
	Attempt                                                           string       `json:",omitempty"`
	Op, Path, User, UID, ID, Ref, Parent, Version, Hash, Part, Before string
	Size, Offset                                                      int
	Commit, Deliver                                                   bool
}
type fileReply struct {
	hostReply
	siteReply
	composeReply
	Message                                    string // what Nginx or Compose said
	Images, Volumes                            []string
	Truncated                                  bool
	Skipped                                    int
	Slot                                       string
	Trash                                      []TrashItem
	Listing                                    *Listing
	Error, Version, Parent, Hash, Prefix, Part string
	Size, Offset                               int
	Body, Backup                               []byte
	Partial                                    bool
}

var noHelper = errors.New("主机缺少可用的 Python 3 或安全文件能力。仍可通过 SFTP 浏览目录")
var uncertainFile = errors.New("操作结果待核对。请刷新目录检查目标和临时文件，未自动重试")
var numbers = map[string]string{
	"deployHelper":  "请先在镜像页单独拉取指定摘要的 BusyBox，再创建数据卷。",
	"deployInvalid": "部署参数或环境超出支持范围，未提交。",
	"deployPort":    "端口已占用、重复或受保护，请换用其他本机端口。",
	"deployImage":   "镜像含未授权的卷声明或标签，不能部署。",
	"deployVolume":  "数据卷不存在、已被占用或不属于当前身份。",
	"deployCompose": "需要可用的系统 Docker Compose v2 才能检查此模板。",
	"deployEngine":  "无法核验 Linux Docker Engine 28+、本机套接字或系统组件。",
	"deployLimit":   "资源数量或响应超过安全上限，请在服务器上核对。",
	"siteMissing":   "没有找到 /usr/sbin/nginx。仅支持用系统软件包安装的 Nginx。",
	"siteUnknown":   "站点列表里已没有这个文件，请刷新。",
	"siteFixed":     "这个站点不是用标准方式启用的，请在终端中启用或停用。",
	"siteStopped":   "Nginx 没有运行，请先在「服务状态」页启动。",
	"siteFull":      "站点目录中的文件超过 512 个，请在终端中管理。",
	"bin":           "隔离区异常或已满（含空槽，最多 128 项）。请检查隔离区，勿手动清空。",
	"space":         "可用空间或文件节点不足，请检查磁盘和配额。",
	"quota":         "存储配额不足，请检查当前账户的磁盘配额。",
	"readonly":      "文件系统只读，本次操作已停止。",
	"sync":          "存储读写或同步失败，请检查磁盘状态。",
	"unsafe":        "此操作仅限本人 YamiVPS 私有目录（0700）内的普通文件，不支持链接与敏感内容。",
	"denied":        "当前账户没有权限。需要时可开启管理员模式后重试。",
	"missing":       "文件或目录不存在，请刷新目录。",
	"link":          "路径中包含链接。请先查看它的实际位置，再打开。",
	"special":       "系统接口、设备和隔离区内的文件不支持此操作。",
	"key":           "可能是私钥或密码文件，不预览、不传输。请在终端中处理。",
	"system":        "SSH、sudo、账户、网络和启动配置在此仅供查看，改错可能无法登录。请在终端中修改。",
	"zone":          "管理员模式可修改 /etc、/var/www、/srv、/opt、/home、/root、/usr/local 等目录，此位置仅供查看。",
	"owner":         "此文件属于其他账户，替换会改变所有者。请开启管理员模式后修改。",
	"hardlink":      "此文件有多个硬链接，替换会断开它们，仅供查看。",
	"busy":          "目录正被另一项操作占用，请稍后重试。",
	"backup":        "无法安全写入备份目录，原文件未修改。请检查备份目录的所有者和权限。",
	"path":          "路径或名称不受支持。",
	"large":         "超过限制。文本预览和编辑最多 1 MiB，单个文件最多 1 GiB。",
	"newline":       "文件混用了不同的换行符，直接保存会改动整份内容，请在终端中处理。",
	"json":          "修改后不是有效的 JSON，原文件未替换。",
	"same":          "内容没有变化。",
	"batch":         "一次最多上传 2000 个文件，总计 1 GiB。",
	"metadata":      "无法保留原文件的所有者、权限或扩展属性，已停止",
	"exists":        "同名目标已存在，未覆盖",
	"changed":       "文件版本、目录或续传内容已变化，请刷新后重新核对",
	"size":          "超过限制。文本预览最多 64 KiB，隔离最多 16 MiB，传输及文件整理最多 1 GiB",
	"binary":        "仅支持不含控制字符的 UTF-8 文本",
	"storage":       "写入或校验未通过，未提交目标。请检查空间与权限",
	"partial":       "未提交目标，临时文件已保留。请核对后手动续传",
	"unsupported":   "需要支持安全文件操作的 Linux 和 Python 3.8 或更高版本",
}

// refusal explains why a helper did nothing.
func refusal(op, code string) string {
	if composeOp(op) {
		if msg := composeReasons[code]; msg != "" {
			return msg
		}
		return opReasons[code]
	}
	return numbers[code]
}

func runFileScript(ctx context.Context, c *ssh.Client, q fileWire, raw []byte) (fileReply, error) {
	var r fileReply
	if q.Stream && (q.Commit || q.Deliver || remoteBuild == "1" || remotePreviewActive()) || (recoveryOp(q.Op) || pairOp(q.Op)) && (remoteBuild == "1" || remotePreviewActive() || len(raw) > 0 || q.Deliver || q.Op == "bin" && q.Commit) {
		return r, remoteRestricted
	}
	if (siteOp(q.Op) || composeOp(q.Op)) && (remoteBuild == "1" || remotePreviewActive() || q.Deliver || q.Stream) || siteOp(q.Op) && !q.asRoot() {
		return r, remoteRestricted
	}
	program := q.command()
	if q.Wide && (remoteBuild == "1" || remotePreviewActive()) {
		return r, remoteRestricted
	}
	if deployOp(q.Op) || q.Deployment != nil {
		if q.Deployment == nil || !q.asRoot() || remoteBuild == "1" || remotePreviewActive() || q.Deliver || q.Stream || len(raw) > 0 || q.Commit && !deployWrite(q.Op) || q.Op != q.Deployment.Op || !q.Deployment.valid(q.ServerPort) {
			return r, remoteRestricted
		}
		program = deployCommand
	}
	if q.sudo {
		if q.User != "root" || q.UID != "0" {
			return r, stale
		}
	}
	hdr, e := json.Marshal(q)
	if e != nil || len(hdr) > 16000 || len(raw) > transferLimit || ctx.Err() != nil {
		return r, stale
	}
	limit := 256 << 10
	if q.Op == "list" {
		limit = 1 << 20
	}
	if q.Wide || siteOp(q.Op) || composeOp(q.Op) {
		limit = 4 << 20
	}
	if q.Deliver {
		limit = 23 << 20
	}
	output := &limited{n: limit}
	defer func() { clear(output.buf.Bytes()) }()
	input := io.MultiReader(bytes.NewReader(append(hdr, '\n')), bytes.NewReader(raw))
	var answer io.Writer = output
	if q.sudo {
		program, input, answer = elevated(ctx, program, input, answer)
	}
	if q.Commit || q.Deliver {
		e = runApproved(ctx, c, program, input, answer)
		if e == stale {
			return fileReply{}, stale
		}
	} else {
		// If a server never acknowledges a channel open, stop the entire transport.
		guard := onCancel(ctx, c, nil)
		var s *ssh.Session
		s, e = c.NewSession()
		if !guard() || e != nil || ctx.Err() != nil {
			if s != nil {
				s.Close()
			}
			return r, errRead
		}
		defer s.Close()
		// A peer may ignore channel close. A cancelled or timed-out operation
		// must not keep the approval lane occupied indefinitely.
		stop := onCancel(ctx, c, func() { s.Close() })
		defer stop()
		s.Stdout = answer
		s.Stdin = input
		if ctx.Err() != nil {
			return r, stale
		}
		e = s.Run(program)
		if ctx.Err() != nil {
			return fileReply{}, stale
		}
	}
	if q.Commit {
		if e != nil || output.truncated {
			return fileReply{}, uncertainFile
		}
		return decodeCommit(output.buf.Bytes(), q)
	}
	if e != nil || output.truncated || json.Unmarshal(output.buf.Bytes(), &r) != nil {
		return fileReply{}, noHelper
	}
	if q.Op == "bin" && r.Error == "" && r.Trash == nil {
		return fileReply{}, errRead
	}
	if msg := toolFault(r.Error, r.Message); msg != "" {
		return fileReply{}, errors.New(msg)
	}
	if r.Error != "" {
		if msg := refusal(q.Op, r.Error); msg != "" {
			if r.Partial {
				msg += "。临时文件可能保留，未自动重试"
			}
			return fileReply{}, errors.New(msg)
		}
		return fileReply{}, errRead
	}
	return r, nil
}

func loadLocal(name string) ([]byte, error) {
	if !filepath.IsAbs(name) || len(filepath.VolumeName(name)) != 2 || strings.Contains(name[2:], ":") {
		return nil, fileops.ErrUnsafePath
	}
	root, err := windows.UTF16PtrFromString(name[:2] + "\\")
	if err != nil || windows.GetDriveType(root) != windows.DRIVE_FIXED || !fileops.LocalSafe(name) || fileops.KeyFile(filepath.Base(name)) {
		return nil, fileops.ErrUnsafePath
	}
	f, e := os.Open(name)
	if e != nil {
		return nil, fileops.ErrFile
	}
	defer f.Close()
	n, e := localPart(f)
	if e != nil || n > transferLimit || n < 0 {
		return nil, fileops.ErrUnsafePath
	}
	data, e := io.ReadAll(io.LimitReader(f, transferLimit+1))
	if e != nil || len(data) != int(n) || bytes.Contains(data, []byte("PRIVATE KEY-----")) {
		clear(data)
		return nil, fileops.ErrConflict
	}
	return data, nil
}

func publishLocal(ctx context.Context, dir, base string, body []byte, expected string) error {
	if ctx.Value(dispatchKey{}) != nil && !dispatchValid(ctx) {
		return stale
	}
	if !fileops.Portable(base) || fileops.KeyFile(base) || len(body) > transferLimit || bytes.Contains(body, []byte("PRIVATE KEY-----")) || digest(body) != expected || ctx.Err() != nil {
		return fileops.ErrUnsafePath
	}
	// Keep one exclusive handle through verification, publication and failure cleanup.
	// Always append .download so the remote name cannot choose a launchable extension.
	target := filepath.Join(dir, base+".download")
	return localPublish(ctx, target, bytes.NewReader(body), int64(len(body)), nil, func() error {
		if ctx.Value(dispatchKey{}) != nil && !dispatchValid(ctx) {
			return stale
		}
		return ctx.Err()
	})
}

// Renew no idle or authorization deadlines during background file work.
func fileContext(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(parent, 60*time.Second)
}
