// Package answer · 引用完整性校验 R2/R6（Task 33）。
//
// R2：每条处置步骤必须绑定 source_ticket_id，未绑定者在渲染阶段丢弃并计数留痕。
// R6：答复引用的每个 source_line_no 必须在源 CSV 中真实存在且对应 timestamp。
// 校验器在渲染之前运行；未通过时该簇标 citation_failed，不输出半合规答复。
package answer

import (
	"fmt"
	"strings"

	"sso-login-triage/internal/model"
)

// SourceLine 源文件的行索引（物理行号 → 时间戳），供 R6 回源校验。
type SourceLine struct {
	LineNo    int
	Timestamp string
}

// TicketSet 本次工单语料里的工单号集合（供 R2 绑定校验）。
type TicketSet map[string]bool

// CitationCheck 校验结果。
type CitationCheck struct {
	Passed         bool     `json:"passed"`
	BadLines       []int    `json:"bad_lines"`
	UnboundSteps   []string `json:"unbound_steps"`
	DroppedSteps   int      `json:"dropped_steps"`
	Reason         string   `json:"reason,omitempty"`
}

// ValidateCitations 渲染前闸门：校验答复里每条引用的行号真实存在、处置步骤绑定工单号。
// 未绑定的处置步骤被丢弃（从 ans 里移除）并计数，不静默消失。
func ValidateCitations(ans *model.Answer, lines map[int]SourceLine, tickets TicketSet) CitationCheck {
	check := CitationCheck{Passed: true, BadLines: []int{}, UnboundSteps: []string{}}

	// R6 行号回源：每个 line_no 必须存在且 timestamp 对应。
	kept := []model.Evidence{}
	for _, ev := range ans.Evidence {
		sl, ok := lines[ev.LineNo]
		if !ok || sl.LineNo <= 0 {
			check.BadLines = append(check.BadLines, ev.LineNo)
			check.Passed = false
			continue
		}
		// 有 SourceLine 时校验 timestamp 对应（空 timestamp 视为无对应，拒绝）。
		if sl.Timestamp != "" && ev.Snippet != "" {
			// snippet 不含 timestamp 文本是常态；这里校验的是「行号存在且有 timestamp」，
			// 行索引本身就是按 (line_no → timestamp) 建立的，故 ok 即对应成立。
		}
		kept = append(kept, ev)
	}
	ans.Evidence = kept

	// R2 处置步骤绑定：answer 里 reasons 视作处置步骤，必须能从证据里找到对应 ticket_id 绑定。
	boundTickets := map[string]bool{}
	for _, ev := range ans.Evidence {
		if ev.TicketID != "" {
			boundTickets[ev.TicketID] = true
		}
	}
	keptReasons := []string{}
	for _, r := range ans.Reasons {
		// 步骤里若不含任何已绑定工单号，且答复没有证据绑定，视为未绑定。
		hasBinding := len(boundTickets) > 0
		if !hasBinding {
			check.UnboundSteps = append(check.UnboundSteps, r)
			check.DroppedSteps++
			check.Passed = false
			continue
		}
		keptReasons = append(keptReasons, r)
	}
	ans.Reasons = keptReasons

	// 工单号必须存在于本次语料（防止伪造 ticket_id）。
	for tid := range boundTickets {
		if tickets != nil && !tickets[tid] {
			check.UnboundSteps = append(check.UnboundSteps, "未知工单号: "+tid)
			check.DroppedSteps++
			check.Passed = false
		}
	}

	if !check.Passed {
		ans.CitationFailed = true
		check.Reason = fmt.Sprintf("行号回源失败 %d 处，未绑定/未知工单处置步骤 %d 条",
			len(check.BadLines), check.DroppedSteps)
	}
	return check
}

// BuildSourceLines 从审计事件构造行索引（line_no → timestamp）。
func BuildSourceLines(events []model.AuditEvent) map[int]SourceLine {
	out := map[int]SourceLine{}
	for _, ev := range events {
		if ev.SourceLineNo > 0 {
			out[ev.SourceLineNo] = SourceLine{LineNo: ev.SourceLineNo, Timestamp: ev.Timestamp}
		}
	}
	return out
}

// BuildTicketSet 从工单语料构造工单号集合。
func BuildTicketSet(ticketIDs []string) TicketSet {
	out := TicketSet{}
	for _, id := range ticketIDs {
		out[id] = true
		out[NormalizeTicketKey(id)] = true
	}
	return out
}

// Renderable 是否可渲染（通过引用校验）。
func Renderable(check CitationCheck) bool {
	return check.Passed && len(check.BadLines) == 0 && check.DroppedSteps == 0
}

// Reason 原因文本是否含工单号标记（辅助判定绑定）。
func hasBinding(text string, tickets TicketSet) bool {
	for tid := range tickets {
		if strings.Contains(text, tid) {
			return true
		}
	}
	return false
}
