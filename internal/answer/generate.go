// Package answer · 带引用答复生成（Task 32）。
//
// 答复组织为「三个最可能原因 + 一句可粘贴回复 + 引用块」，每句可点回源行。
// 三个原因取自排序后的 topK 候选（排序任务的三因子得分），不由模型另选；
// 回复文本由模型组织成自然中文，但每个处置步骤必须绑定 source_ticket_id（R2，校验在下一任务）。
package answer

import (
	"fmt"
	"strings"

	"sso-login-triage/internal/model"
)

// GenInput 答复生成输入。
type GenInput struct {
	ClusterID   string
	ClusterClass string
	// TopK 排序后的候选（前三个作为原因）。
	TopK []model.Evidence
	// Reasons 由排序层给出的三个原因文本（与 TopK 顺序一致）。
	Reasons []string
	// Reply 模型组织的一句可粘贴回复；为空时用规则层模板（降级）。
	Reply string
	AnswerSource string
}

// Generated 生成结果（未过引用校验前）。
type Generated struct {
	Answer      model.Answer `json:"answer"`
	ReasonCount int          `json:"reason_count"`
	Truncated   int          `json:"truncated"`
}

const maxReplyRunes = 300
const maxReasons = 3

// Generate 生成答复：三个原因取排序前三候选，不额外引入模型自由发挥。
func Generate(in GenInput) Generated {
	reasons := []string{}
	n := len(in.Reasons)
	if n > maxReasons {
		n = maxReasons
	}
	truncated := 0
	for i := 0; i < n; i++ {
		r := in.Reasons[i]
		if len([]rune(r)) > 80 {
			r = string([]rune(r)[:80]) + "…"
			truncated++
		}
		reasons = append(reasons, r)
	}
	// 原因不足三个时，用 TopK 里剩下的证据片段补齐（仍来自排序结果）。
	for i := len(reasons); i < maxReasons && i < len(in.TopK); i++ {
		snippet := in.TopK[i].Snippet
		if len([]rune(snippet)) > 80 {
			snippet = string([]rune(snippet)[:80]) + "…"
			truncated++
		}
		reasons = append(reasons, snippet)
	}
	reply := in.Reply
	if reply == "" {
		// 规则层兜底模板：直接写成一线听得懂的话，不含「系统/模型认为」代称。
		reply = fmt.Sprintf("这类登录问题常见原因：%s；请先按历史处置重试，仍不行请转对应岗位。", strings.Join(reasons, "、"))
	}
	if len([]rune(reply)) > maxReplyRunes {
		reply = string([]rune(reply)[:maxReplyRunes]) + "…"
		truncated++
	}
	// 禁止「系统认为/模型认为」这类代称。
	reply = strings.ReplaceAll(reply, "系统认为", "")
	reply = strings.ReplaceAll(reply, "模型认为", "")
	reply = strings.ReplaceAll(reply, "系统建议", "")

	// 引用块：每条证据带 ticket_id 与 line_no。
	evs := make([]model.Evidence, 0, len(in.TopK))
	for _, e := range in.TopK {
		evs = append(evs, model.Evidence{TicketID: e.TicketID, LineNo: e.LineNo, Snippet: e.Snippet})
	}
	ans := model.Answer{
		ClusterID: in.ClusterID, Reasons: reasons, Reply: reply, Evidence: evs,
		AnswerSource: in.AnswerSource, SourceClass: in.ClusterClass,
	}
	if ans.AnswerSource == "" {
		ans.AnswerSource = model.AnswerSourceModel
	}
	return Generated{Answer: ans, ReasonCount: len(reasons), Truncated: truncated}
}

// ReasonsFromCandidates 从排序后的候选抽出前三个原因文本（供 cmd 层调用）。
func ReasonsFromCandidates(topK []model.Evidence) []string {
	out := []string{}
	for i, e := range topK {
		if i >= maxReasons {
			break
		}
		out = append(out, e.Snippet)
	}
	return out
}
