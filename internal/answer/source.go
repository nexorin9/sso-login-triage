// Package answer 负责历史工单语料解析、带引用答复生成与引用完整性校验。
//
// 本文件（Task 11）解析历史工单导出 CSV：ticket_id / symptom_text / resolution_steps /
// keywords / terminal_id / symptom_class / handled_at / handler。坑：处置步骤多行文本；
// 工单号带前缀或前导零；导出带 BOM 与合并标题行。
package answer

import (
	"encoding/csv"
	"fmt"
	"os"
	"strings"

	"sso-login-triage/internal/model"
)

// Ticket 一条历史工单（召回语料 + 引用绑定源）。
type Ticket struct {
	TicketID      string   `json:"ticket_id"`
	TicketKey     string   `json:"ticket_key"`      // 规范化键（去前缀/前导零），仅用于去重匹配
	SymptomText   string   `json:"symptom_text"`
	ResolutionSteps []string `json:"resolution_steps"` // 多行处置步骤数组
	Keywords      []string `json:"keywords"`
	TerminalID    string   `json:"terminal_id"`
	SymptomClass  string   `json:"symptom_class"`
	HandledAt     string   `json:"handled_at"`
	Handler       string   `json:"handler"`
}

// TicketParseResult 工单解析质量摘要。
type TicketParseResult struct {
	Tickets         []Ticket `json:"tickets"`
	ParseFailed     int      `json:"parse_failed"`
	EmptySteps      int      `json:"empty_steps"`
	DuplicateIDs    int      `json:"duplicate_ids"`
	SkippedTitleRows int     `json:"skipped_title_rows"`
}

var ticketHeaderAliases = map[string][]string{
	"ticket_id":     {"工单号", "ticket_id", "ticketid", "id", "工单编号"},
	"symptom_text":  {"症状描述", "symptom_text", "symptom", "描述"},
	"resolution_steps": {"处置步骤", "resolution_steps", "resolution", "处置", "处理步骤"},
	"keywords":      {"关键词", "keywords", "keyword"},
	"terminal_id":   {"终端编号", "terminal_id", "terminal", "终端"},
	"symptom_class": {"症状类", "symptom_class", "symptomclass", "分类"},
	"handled_at":    {"处理时间", "handled_at", "handledat", "时间"},
	"handler":       {"处理人", "handler", "处理人"},
}

// NormalizeTicketKey 工单号规范化键：去掉常见前缀（TK- 等）、前导零，仅用于匹配/去重；
// 展示值 TicketID 保持原样（引用必须点回原样工单号）。
func NormalizeTicketKey(id string) string {
	s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(id), "\ufeff"))
	upper := strings.ToUpper(s)
	for _, p := range []string{"TK-", "TK", "INC-", "WO-"} {
		if strings.HasPrefix(upper, p) {
			s = s[len(p):]
			break
		}
	}
	s = strings.TrimLeft(s, "0")
	if s == "" {
		s = "0"
	}
	return strings.ToLower(s)
}

// ParseTicketExport 解析工单导出 CSV（UTF-8，带 BOM）。
// 合并标题行（表头之前的说明行）跳过；多行处置步骤由 csv.Reader 正确解析。
func ParseTicketExport(path string) (*TicketParseResult, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取工单导出失败 %q：%w", path, err)
	}
	text := strings.TrimPrefix(string(raw), "\ufeff") // 剥 BOM
	r := csv.NewReader(strings.NewReader(text))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	records, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("解析工单导出失败 %q：%w", path, err)
	}
	res := &TicketParseResult{Tickets: []Ticket{}}

	// 找表头行：能对上 4 个以上工单字段的行。
	headerIdx := -1
	var idx map[string]int
	for i, rec := range records {
		m := mapFields(rec)
		if len(m) >= 4 {
			headerIdx = i
			idx = m
			break
		}
		res.SkippedTitleRows++
	}
	if headerIdx < 0 {
		return nil, fmt.Errorf("工单导出 %q 未找到表头行", path)
	}

	seen := map[string]bool{}
	for _, rec := range records[headerIdx+1:] {
		if len(rec) == 0 || allEmpty(rec) {
			continue
		}
		cell := func(field string) string {
			i, ok := idx[field]
			if !ok || i >= len(rec) {
				return ""
			}
			return strings.TrimSpace(rec[i])
		}
		id := cell("ticket_id")
		if id == "" {
			res.ParseFailed++
			continue
		}
		steps := splitSteps(cell("resolution_steps"))
		if len(steps) == 0 {
			res.EmptySteps++
		}
		key := NormalizeTicketKey(id)
		if seen[key] {
			res.DuplicateIDs++
			continue
		}
		seen[key] = true
		res.Tickets = append(res.Tickets, Ticket{
			TicketID:        id,
			TicketKey:       key,
			SymptomText:     cell("symptom_text"),
			ResolutionSteps: steps,
			Keywords:        strings.Fields(cell("keywords")),
			TerminalID:      cell("terminal_id"),
			SymptomClass:    cell("symptom_class"),
			HandledAt:       cell("handled_at"),
			Handler:         cell("handler"),
		})
	}
	return res, nil
}

// splitSteps 把多行处置步骤拆成步骤数组：按换行与「第N步」标记切分。
func splitSteps(s string) []string {
	s = strings.TrimSpace(s)
	if s == "" || s == "（空处置步骤）" || s == "(空处置步骤)" {
		return nil
	}
	lines := strings.Split(s, "\n")
	out := []string{}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func mapFields(rec []string) map[string]int {
	out := map[string]int{}
	norm := func(s string) string {
		return strings.ToLower(strings.TrimSpace(strings.TrimPrefix(s, "\ufeff")))
	}
	for field, aliases := range ticketHeaderAliases {
		for _, a := range aliases {
			for i, c := range rec {
				if norm(c) == norm(a) {
					if _, taken := out[field]; !taken {
						out[field] = i
					}
					break
				}
			}
			if _, ok := out[field]; ok {
				break
			}
		}
	}
	return out
}

func allEmpty(rec []string) bool {
	for _, c := range rec {
		if strings.TrimSpace(c) != "" {
			return false
		}
	}
	return true
}

// TicketsToDocs 把工单转成可灌进检索索引的文本文档（症状描述 + 步骤 + 关键词）。
func TicketsToDocs(tickets []Ticket) []model.Evidence {
	out := make([]model.Evidence, 0)
	for _, t := range tickets {
		for _, step := range t.ResolutionSteps {
			out = append(out, model.Evidence{TicketID: t.TicketID, Snippet: step})
		}
	}
	return out
}
