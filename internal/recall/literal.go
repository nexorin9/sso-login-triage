// Package recall · 错误码字面精确匹配表（Task 18）。
//
// 事件码或错误码字面在历史工单与映射表里的直接命中，是确定性高精度信号。
// 大小写与分隔符不敏感（CAS-TICKET-EXPIRED 与 cas_ticket_expired 视为同一码）。
// 字面命中项带 exact 标记，排序时获可配权重加成。
package recall

import (
	"regexp"
	"strings"

	"sso-login-triage/internal/model"
)

// LiteralTable 事件码 → 命中文档列表。
type LiteralTable struct {
	index map[string][]Doc
}

// NewLiteralTable 建表：按 doc 文本里出现的事件码字面归并。
// eventCodes 为映射表里的事件码清单，用于把带分隔符的写法归一到同一键。
func NewLiteralTable(docs []Doc, eventCodes []string) *LiteralTable {
	t := &LiteralTable{index: map[string][]Doc{}}
	// 归一化事件码键集合。
	normCodes := map[string]string{}
	for _, c := range eventCodes {
		normCodes[model.NormalizeEventCode(c)] = c
	}
	for _, d := range docs {
		textKey := model.NormalizeEventCode(d.Text)
		// 直接命中：文档文本整体归一后等于某事件码。
		if _, ok := normCodes[textKey]; ok {
			t.index[textKey] = append(t.index[textKey], d)
		}
		// 片段命中：从文本里抽取大写错误码片段。
		for _, code := range extractErrorCodes(d.Text) {
			key := model.NormalizeEventCode(code)
			if _, ok := normCodes[key]; ok {
				found := false
				for _, exist := range t.index[key] {
					if exist.ID == d.ID {
						found = true
						break
					}
				}
				if !found {
					t.index[key] = append(t.index[key], d)
				}
			}
		}
	}
	return t
}

var errCodeRe = regexp.MustCompile(`[A-Za-z][A-Za-z0-9_-]{4,}`)

// extractErrorCodes 从原文抽取可能的错误码片段（大写或带下划线/连字符的词）。
func extractErrorCodes(text string) []string {
	out := []string{}
	for _, m := range errCodeRe.FindAllString(text, -1) {
		if strings.ToUpper(m) == m || strings.Contains(m, "_") || strings.Contains(m, "-") {
			out = append(out, m)
		}
	}
	return out
}

// Lookup 字面命中：三种写法归一到同一键，返回命中的文档（exact 标记由调用方设置）。
// 无命中返回完整空结构（非 nil 语义：返回空切片结构）。
func (t *LiteralTable) Lookup(eventCode string) []Doc {
	key := model.NormalizeEventCode(eventCode)
	docs := t.index[key]
	if docs == nil {
		return []Doc{}
	}
	out := make([]Doc, len(docs))
	copy(out, docs)
	return out
}

// ExtractQueryCodes 从查询原文抽取错误码作为候选事件码（Task 18 step 2）。
func ExtractQueryCodes(text string) []string {
	codes := extractErrorCodes(text)
	out := make([]string, 0, len(codes))
	seen := map[string]bool{}
	for _, c := range codes {
		k := model.NormalizeEventCode(c)
		if !seen[k] {
			seen[k] = true
			out = append(out, c)
		}
	}
	return out
}
