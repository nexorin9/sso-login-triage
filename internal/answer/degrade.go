// Package answer · 降级答复形态（Task 35）。
//
// 模型不可达时只出「症状簇 + topK 原文直出」，标 answer_source=retrieval_only，
// 不生成自然语言答复、不写回、不推进任何状态（R3）。
// 降级可见：导出包与终端顶部写明「本批答复未经模型生成」，trace 记降级原因与簇数。
package answer

import (
	"sso-login-triage/internal/model"
)

// DegradeNotice 降级声明（导出包顶部与终端显示）。
const DegradeNotice = "本批答复未经模型生成，仅为历史处置原文直出；请人工确认后再写回工单。"

// BuildDegradedAnswer 构造降级答复：症状簇 + topK 原文直出，不生成自然语言回复。
func BuildDegradedAnswer(clusterID, symptomClass, reason string, topK []model.Evidence) model.Answer {
	ans := model.Answer{
		ClusterID:    clusterID,
		SourceClass:  symptomClass,
		AnswerSource: model.AnswerSourceRetrievalOnly,
		DegradedReason: reason,
		// 原因直接用 topK 原文片段，不组织成自然语言。
		Reasons: []string{},
		Evidence: make([]model.Evidence, 0, len(topK)),
	}
	for _, e := range topK {
		ans.Reasons = append(ans.Reasons, e.Snippet)
		ans.Evidence = append(ans.Evidence, model.Evidence{TicketID: e.TicketID, LineNo: e.LineNo, Snippet: e.Snippet})
	}
	ans.Reply = DegradeNotice
	return ans
}

// CanWriteBack 写回守卫：只有模型生成且通过引用校验的答复才能写回（R3）。
func CanWriteBack(ans model.Answer, citationPassed bool) bool {
	return ans.AnswerSource == model.AnswerSourceModel && citationPassed && !ans.CitationFailed && !ans.Uncertain
}
