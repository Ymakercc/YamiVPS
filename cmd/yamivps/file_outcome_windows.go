package main

import (
	"bytes"
	"encoding/json"
	"io"
)

// State stays compatible with previous encrypted preview records. A legacy
// pending record has no proof of refusal and can never be upgraded to one.
const (
	fileVerified = "已核实"
	filePending  = "待复核"
	fileUnknown  = "结果未知"
	fileRefused  = "确认未提交"
)

func (r fileReceipt) outcome() string {
	if r.State == fileVerified {
		return fileVerified
	}
	if r.NotCommitted {
		return fileRefused
	}
	return fileUnknown
}
func (r fileReceipt) number() string {
	if r.Attempt != "" {
		return r.Attempt
	}
	return r.ID
}

// Only a checked, negative acknowledgement from the fixed helper may
// assert refusal. Transport and generic error strings are never proof.
type noFileCommit struct{ message string }

func (e *noFileCommit) Error() string { return e.message }

// A checked diagnostic can explain uncertainty. It can never certify a move
// or a refusal. Only the local catalogue supplies user-facing text.
type recoveryUncertain struct{ reason string }

func recoveryReason(code string) string {
	switch code {
	case "sync":
		return "存储读写或同步失败"
	case "quota":
		return "存储配额不足"
	case "space":
		return "可用空间不足"
	case "readonly":
		return "文件系统只读"
	case "check":
		return "文件操作未能完成核验"
	}
	return ""
}
func (e *recoveryUncertain) Unwrap() error { return uncertainFile }
func (e *recoveryUncertain) Error() string {
	return recoveryReason(e.reason) + "，结果待核对。隔离区可能留有空槽，请核对原目录和隔离区，勿重复提交。"
}

// Commit replies are flat and small. Require exactly one outcome, known
// fields and an echo of the per-attempt nonce (not the reusable part ID).
func decodeCommit(raw []byte, q fileWire) (fileReply, error) {
	limit := 2048
	if siteWrite(q.Op) || composeWrite(q.Op) {
		limit = 8192 // carries the checking tool's own message
	}
	if len(raw) > limit || !idPattern.MatchString(q.Attempt) {
		return fileReply{}, uncertainFile
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, e := dec.Token(); e != nil || tok != json.Delim('{') {
		return fileReply{}, uncertainFile
	}
	var result fileReply
	var attempt, reason string
	var refused bool
	fields := map[string]any{"Attempt": &attempt, "Reason": &reason, "NotCommitted": &refused, "Message": &result.Message, "Error": &result.Error, "Partial": &result.Partial,
		"Parent": &result.Parent, "Hash": &result.Hash, "Version": &result.Version, "Size": &result.Size}
	seen := map[string]bool{}
	for dec.More() {
		key, e := dec.Token()
		k, ok := key.(string)
		if e != nil || !ok || fields[k] == nil || seen[k] {
			return fileReply{}, uncertainFile
		}
		var value json.RawMessage
		if dec.Decode(&value) != nil || bytes.Equal(value, []byte("null")) || json.Unmarshal(value, fields[k]) != nil {
			return fileReply{}, uncertainFile
		}
		seen[k] = true
	}
	if tok, e := dec.Token(); e != nil || tok != json.Delim('}') || attempt != q.Attempt {
		return fileReply{}, uncertainFile
	}
	if _, e := dec.Token(); e != io.EOF {
		return fileReply{}, uncertainFile
	}
	if seen["Reason"] {
		if (q.Op == "quarantine" || q.Op == "restore") && result.Error == "unknown" && seen["Partial"] && len(seen) == 4 && recoveryReason(reason) != "" {
			return fileReply{}, &recoveryUncertain{reason}
		}
		return fileReply{}, uncertainFile
	}
	if seen["Error"] {
		if deployWrite(q.Op) {
			switch result.Error {
			case "deployHelper", "deployInvalid", "deployVolume", "deployPort", "deployImage", "deployCompose", "deployLimit", "deployEngine", "exists", "changed":
				if result.Partial {
					return fileReply{}, uncertainFile
				}
			default:
				return fileReply{}, uncertainFile
			}
		}
		if seen["Message"] {
			msg := toolFault(result.Error, result.Message)
			if !siteWrite(q.Op) && !composeWrite(q.Op) || msg == "" || len(seen) != 5 || !seen["NotCommitted"] || !seen["Partial"] || result.Partial {
				return fileReply{}, uncertainFile
			}
			if refused {
				return fileReply{}, &noFileCommit{msg}
			}
			return fileReply{}, &toolError{msg, toolState(result.Error)}
		}
		msg := refusal(q.Op, result.Error)
		if len(seen) != 4 || !refused || !seen["Partial"] || msg == "" {
			return fileReply{}, uncertainFile
		}
		if result.Partial && recoveryOp(q.Op) {
			msg += " 原文件未移动，隔离区可能留有空槽，请核对，勿手动清空。"
		} else if result.Partial {
			msg += "。临时文件可能保留，未自动重试"
		}
		return fileReply{}, &noFileCommit{msg}
	}
	if !seen["Parent"] || result.Parent != q.Parent {
		return fileReply{}, uncertainFile
	}
	if q.Op == "mkdir" {
		if len(seen) != 2 {
			return fileReply{}, uncertainFile
		}
	} else if len(seen) != 5 || !seen["Hash"] || !seen["Version"] || !seen["Size"] || result.Hash != q.Hash || result.Size != q.Size || !hexFile.MatchString(result.Version) {
		return fileReply{}, uncertainFile
	}
	return result, nil
}
