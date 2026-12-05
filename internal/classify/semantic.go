// Package classify · 有界语义归簇（Task 30）。
//
// 模型不是无界聚类（不可判定、不可复现），而是在规则层给出的候选症状类集合内做有界选择。
// 结构化输出固定 {cluster_id, candidates[], top_k_hits[]}；模型返回集合外的类判为 schema 违规
// 并按不可达处理；模型不可达时退回规则层并标 semantic_used=false，不猜测、不静默。
//
// 依赖注入：本包只认 BoundedSelector 函数签名，不直接耦合 gateway 包（避免包间环），
// 由 cmd 层把 gateway 适配成该函数传入。测试用假选择器。
package classify

import (
	"fmt"

	"sso-login-triage/internal/model"
)

// BoundedSelector 有界选择器：给定候选类集合，返回选中的类与置信度。
// 返回 error 表示模型不可达（unreachable/timeout/protocol_error/schema_error）。
type BoundedSelector func(clusterID string, candidates []string, topK []model.Evidence) (selected string, confidence float64, err error)

// SemanticResult 有界语义归簇结果。
type SemanticResult struct {
	Selected      string  `json:"selected"`
	Confidence    float64 `json:"confidence"`
	SemanticUsed  bool    `json:"semantic_used"`
	FallbackClass string  `json:"fallback_class"`
	Reason        string  `json:"reason,omitempty"`
}

// BoundedClassify 有界语义归簇。
// ruleClass 为规则层判定结果（兜底）；selector 为 nil 时直接退回规则层。
func BoundedClassify(ruleClass string, candidates []string, topK []model.Evidence, selector BoundedSelector) SemanticResult {
	res := SemanticResult{
		FallbackClass: ruleClass, Selected: ruleClass, SemanticUsed: false,
	}
	// 候选集为空 → 直接走规则层（Task 30 step 2）。
	if len(candidates) == 0 || selector == nil {
		res.Reason = "候选集为空或模型未配置，走规则层"
		return res
	}
	selected, conf, err := selector(ruleClass, candidates, topK)
	if err != nil {
		res.Reason = fmt.Sprintf("模型不可达，退回规则层：%v", err)
		return res
	}
	// 越界检查：模型返回集合外的类 → schema 违规，按不可达处理。
	inSet := false
	for _, c := range candidates {
		if c == selected {
			inSet = true
			break
		}
	}
	if !inSet {
		res.Reason = fmt.Sprintf("模型返回候选集外的类 %q，判为 schema 违规，退回规则层", selected)
		return res
	}
	if selected == "" {
		res.Reason = "模型返回空类，退回规则层"
		return res
	}
	res.Selected = selected
	res.Confidence = conf
	res.SemanticUsed = true
	return res
}
