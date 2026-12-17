package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

func counts(s string, bounds ...int64) []int64 {
	fields := strings.Split(s, " ")
	if len(fields) != len(bounds) {
		return nil
	}
	n := make([]int64, len(bounds))
	for i, f := range fields {
		v, err := strconv.ParseInt(f, 10, 64)
		if err != nil || v < 0 || v > bounds[i] || strconv.FormatInt(v, 10) != f {
			return nil
		}
		n[i] = v
	}
	return n
}
func (r inspectionRecord) valid() bool {
	if r.Uses < 1 || r.Uses > 600 || r.Days < -1 || r.Days > 365000 {
		return false
	}
	for i, s := range r.Facts {
		if s == "?" || s == "-" {
			continue
		}
		switch i {
		case 0:
			if s == "branch" {
				continue
			}
			f := strings.Split(s, " ")
			yn := []string{"yes", "no"}
			if len(f) != 3 || !slices.Contains(yn, f[0]) || !slices.Contains(yn, f[1]) || !slices.Contains([]string{"yes", "no", "without-password", "prohibit-password", "forced-commands-only"}, f[2]) {
				return false
			}
		case 1:
			n := counts(s, 501, 500)
			if n == nil || n[0] == 0 || n[1] > n[0] {
				return false
			}
		case 2:
			n := counts(s, 253402300799, 253402300799, 1000000, 1000000)
			if n == nil || n[1] == 0 || n[3] > n[2] {
				return false
			}
		case 3:
			if counts(s, 1000000, 1000000) == nil {
				return false
			}
		default:
			if s != "active" && s != "failed" && s != "inactive" {
				return false
			}
		}
	}
	return true
}

const (
	needsReview = "需关注"
	meetsRule   = "符合本项"
	uncertain   = "无法核实"
	unsupported = "不支持"
)

type observation struct {
	InspectionRow
	scope    string
	coverage int
}

func (r inspectionRecord) observations() []observation {
	var rows []observation
	add := func(title, status, detail, advice, scope string, coverage int) {
		rows = append(rows, observation{InspectionRow{Title: title, Status: status, Detail: detail, Advice: advice}, scope, coverage})
	}
	local := func(title, detail, advice string, warn bool) {
		status := meetsRule
		if warn {
			status = needsReview
		}
		add(title, status, detail, advice, "local", 2)
	}
	local("日常密钥", fmt.Sprintf("代理认证成功 · 当前档案库共绑定 %d 次", r.Uses), "各主机和身份宜使用独立密钥。", r.Uses > 1)
	if r.Days < 0 {
		add("登记时长", uncertain, "本机首次登记日期未知", "请核对密钥来源与轮换记录。", "", 0)
	} else {
		local("登记时长", fmt.Sprintf("本机连续登记 %d 天 · 非密钥生成时间", r.Days), "满 180 天建议复核用途及备用登录方式。", r.Days >= 180)
	}
	missing := func(i int, title, advice string) bool {
		switch r.Facts[i] {
		case "-":
			add(title, unsupported, "当前环境缺少所需工具", advice, "", 0)
		case "?":
			add(title, uncertain, "权限受限、无可见记录或数据不完整", advice, "", 0)
		default:
			return false
		}
		return true
	}
	const sshAdvice = "核对实际启动参数、条件配置及替代认证方式。"
	if !missing(0, "SSH 策略", sshAdvice) {
		if r.Facts[0] == "branch" {
			add("SSH 策略", uncertain, "配置含条件、外部引用或读取未完成", sshAdvice, "", 0)
		} else {
			f := strings.Split(r.Facts[0], " ")
			status := uncertain
			if f[0] == "yes" || f[1] == "yes" || f[2] == "yes" {
				status = needsReview
			}
			add("SSH 策略", status, fmt.Sprintf("默认配置 · 密码 %s · 键盘交互 %s · root %s", f[0], f[1], f[2]), sshAdvice, "default", 1)
		}
	}
	const logAdvice = "可见记录不代表完整日志。失败事件不等于入侵。"
	if !missing(1, "失败登录", logAdvice) {
		n := counts(r.Facts[1], 501, 500)
		status, scope, coverage := uncertain, "journal", 2
		if n[1] > 0 {
			status = needsReview
		}
		detail := fmt.Sprintf("近 24 小时 · 可见 %d 条中有 %d 条认证失败", min(n[0], 500), n[1])
		if n[0] > 500 {
			detail += " · 已截断"
			scope = "limited"
			coverage = 1
		}
		add("失败登录", status, detail, logAdvice, scope, coverage)
	}
	const aptAdvice = "依据已有 APT 索引及来源标签，请核对发行版公告。"
	if !missing(2, "系统更新", aptAdvice) {
		n := counts(r.Facts[2], 253402300799, 253402300799, 1000000, 1000000)
		detail := fmt.Sprintf("可升级 %d 项 · 安全来源线索 %d 项", n[2], n[3])
		status, scope, coverage := uncertain, "apt", 2
		switch {
		case n[0] == 0 || n[0] > n[1] || n[1]-r.At/1000 > 300 || r.At/1000-n[1] > 300:
			detail += " · 索引时间未知或时钟偏差"
			scope = "undated"
			coverage = 1
		case n[1]-n[0] > 86400:
			detail += " · 索引超过 24 小时"
			scope = "old"
			coverage = 1
		default:
			if n[3] > 0 {
				status = needsReview
			}
		}
		if n[0] > 0 {
			detail += " · " + time.Unix(n[0], 0).Format("2006-01-02 15:04")
		}
		add("系统更新", status, detail, aptAdvice, scope, coverage)
	}
	const accountAdvice = "仅本地记录，未覆盖目录服务、主组与实际授权。"
	if !missing(3, "高权限账户", accountAdvice) {
		n := counts(r.Facts[3], 1000000, 1000000)
		status := uncertain
		if n[0] != 1 || n[1] > 0 {
			status = needsReview
		}
		add("高权限账户", status, fmt.Sprintf("UID 0 账户 %d 个 · sudo / wheel 成员条目 %d 条", n[0], n[1]), accountAdvice, "files", 1)
	}
	names := []string{"UFW", "nftables", "firewalld"}
	labels := map[string]string{"active": "活动", "inactive": "未活动", "failed": "失败", "?": "未知", "-": "不可用"}
	status, scope, coverage := uncertain, "", 0
	var items []string
	for i, s := range r.Facts[4:] {
		items = append(items, names[i]+" "+labels[s])
		if s == "failed" {
			status = needsReview
		}
		if s != "?" && s != "-" {
			scope += names[i]
			coverage++
		}
	}
	if r.Facts[4] == "-" && r.Facts[5] == "-" && r.Facts[6] == "-" {
		status = unsupported
	}
	add("防火墙", status, strings.Join(items, " · "), "仅服务状态，需另查实际过滤规则及云端策略。", scope, coverage)
	return rows
}

func (r inspectionRecord) report(prev *inspectionRecord) InspectionReport {
	report := InspectionReport{At: r.At}
	var prior []observation
	if prev != nil && prev.Version == r.Version && prev.Signature == r.Signature && prev.At > 0 && prev.At <= r.At {
		prior = prev.observations()
		report.ComparedTo = prev.At
	}
	var text strings.Builder
	text.WriteString("YamiVPS · 只读巡检 · 部分可见")
	for i, item := range r.observations() {
		if prior != nil {
			old := prior[i]
			if item.coverage > 0 && item.scope == old.scope && item.Detail != old.Detail {
				item.Previous = old.Detail
			}
			switch {
			case item.coverage < old.coverage:
				item.Change = "证据减少"
			case item.coverage == 0:
				item.Change = "证据不足"
			case item.scope != old.scope:
				item.Change = "范围变化"
			case old.Status != item.Status:
				item.Change = old.Status + " → " + item.Status
			case old.Detail != item.Detail:
				item.Change = "依据变化"
			default:
				item.Change = "未变化"
			}
		}
		report.Rows = append(report.Rows, item.InspectionRow)
		fmt.Fprintf(&text, "\n%s · %s", item.Title, item.Status)
	}
	report.Redacted = text.String()
	return report
}
