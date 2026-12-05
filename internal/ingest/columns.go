package ingest

import (
	"fmt"
	"sort"
	"strings"
)

// 内部字段名（canonical）。三种取数形态最终都要落到这 8 个字段上。
const (
	ColTimestamp  = "timestamp"
	ColAccountID  = "account_id"
	ColClientIP   = "client_ip"
	ColTerminalID = "terminal_id"
	ColEventCode  = "event_code"
	ColOutcome    = "outcome"
	ColRawMessage = "raw_message"
)

// requiredColumns 必填列：缺任一列即判定为取数失败，不做静默补空（R9）。
var requiredColumns = []string{ColTimestamp, ColAccountID, ColEventCode}

// columnAliases 列名变体表。同一字段在不同厂商导出里叫法不同，
// 典型：账号列 user / account / acct / 工号。
var columnAliases = map[string][]string{
	ColTimestamp:  {"timestamp", "time", "event_time", "occur_time", "log_time", "时间", "发生时间", "登录时间"},
	ColAccountID:  {"user", "account", "acct", "account_id", "user_id", "username", "login_name", "用户名", "账号", "工号"},
	ColClientIP:   {"client_ip", "ip", "src_ip", "clientip", "client", "ip_address", "ip地址", "来源ip"},
	ColTerminalID: {"terminal_id", "terminal", "device_id", "device", "term", "asset_no", "终端", "终端编号", "设备编号"},
	ColEventCode:  {"event_code", "code", "eventid", "event_id", "error_code", "errcode", "事件码", "错误码"},
	ColOutcome:    {"outcome", "result", "status", "resultcode", "结果", "状态"},
	ColRawMessage: {"raw_message", "message", "msg", "detail", "description", "raw", "描述", "详情", "原始报文"},
}

// ColumnMap 把源文件的列序号映射到内部字段名。
type ColumnMap struct {
	// header 源文件表头原文（按列序）。
	header []string
	// index 内部字段名 → 列序号；未命中的字段不在表中。
	index map[string]int
}

// Header 返回源文件表头原文。
func (c ColumnMap) Header() []string { return c.header }

// Lookup 返回某内部字段对应的列序号与是否存在。
func (c ColumnMap) Lookup(field string) (int, bool) {
	idx, ok := c.index[field]
	return idx, ok
}

// ResolveColumns 按列名变体表把源表头映射到内部字段名。
//
// 变体匹配规则：表头名去空白、转小写、去掉下划线与连字符后与别名比对，
// 因此 account_id / AccountID / account-id 视为同一列名。
// 必填列缺失时返回结构化错误，点名「缺哪一列」与「实际有哪些列」。
func ResolveColumns(header []string) (ColumnMap, error) {
	norm := make([]string, len(header))
	for i, h := range header {
		norm[i] = normalizeHeader(h)
	}
	cm := ColumnMap{header: header, index: map[string]int{}}
	for field, aliases := range columnAliases {
		for _, alias := range aliases {
			target := normalizeHeader(alias)
			for i, h := range norm {
				if h != target {
					continue
				}
				if _, taken := cm.index[field]; taken {
					continue
				}
				cm.index[field] = i
				break
			}
			if _, ok := cm.index[field]; ok {
				break
			}
		}
	}

	var missing []string
	for _, field := range requiredColumns {
		if _, ok := cm.index[field]; !ok {
			missing = append(missing, field)
		}
	}
	if len(missing) > 0 {
		return cm, fmt.Errorf("缺失列 %s；实际列名：%s",
			strings.Join(missing, "、"), strings.Join(header, "、"))
	}
	return cm, nil
}

// LooksLikeHeader 判断一行是否为表头：能对上 3 个以上内部字段即认为是表头，
// 其余（如 Excel 导出顶部的标题行）按标题行处理。
func LooksLikeHeader(row []string) bool {
	hit := 0
	for field := range columnAliases {
		for _, alias := range columnAliases[field] {
			target := normalizeHeader(alias)
			for _, cell := range row {
				if normalizeHeader(cell) == target {
					hit++
					break
				}
			}
			if hit >= 3 {
				return true
			}
		}
	}
	return hit >= 3
}

// MissingColumns 列出表头里缺失的必填列（供错误文案使用）。
func MissingColumns(header []string) []string {
	norm := make([]string, len(header))
	for i, h := range header {
		norm[i] = normalizeHeader(h)
	}
	var missing []string
	for _, field := range requiredColumns {
		found := false
		for _, alias := range columnAliases[field] {
			target := normalizeHeader(alias)
			for _, h := range norm {
				if h == target {
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if !found {
			missing = append(missing, field)
		}
	}
	sort.Strings(missing)
	return missing
}

// normalizeHeader 表头归一：去空白（含全角空格）、转小写、去下划线与连字符。
func normalizeHeader(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "　", "")
	s = strings.ToLower(s)
	s = strings.ReplaceAll(s, "_", "")
	s = strings.ReplaceAll(s, "-", "")
	return strings.TrimSpace(s)
}
