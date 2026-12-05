// Package answer · 不下结论分支（Task 34）。
//
// spec 第 4 节「判不了」清单：判不了的现象要明说并给人工出口，不得伪装成可判定。
// 三个分支：uncertain（两个候选原因）；needs_local_confirmation（跨科室同义，保留候选簇）；
// 转出提示（不在取数范围，指向资产管理台账/厂商，不猜）。
package answer

import (
	"fmt"
	"strings"

	"sso-login-triage/internal/model"
)

// UncertainInput 不下结论分支输入。
type UncertainInput struct {
	ClusterID  string
	Confidence float64
	Threshold  float64
	Candidates []string // 规则层给出的两个候选症状类
	CrossDept  bool     // 跨科室同义命中
	OutOfScope string   // 命中「不在取数范围」类原因（如终端授权）
}

// UncertainOutput 分支输出。
type UncertainOutput struct {
	Answer   model.Answer `json:"answer"`
	Branch   string       `json:"branch"` // "" / uncertain / needs_local_confirmation / transfer
	Transfer string       `json:"transfer,omitempty"`
}

// BuildUncertainAnswer 构造「不下结论」答复。
func BuildUncertainAnswer(in UncertainInput) UncertainOutput {
	ans := model.Answer{ClusterID: in.ClusterID, Candidates: in.Candidates}
	threshold := in.Threshold
	if threshold <= 0 {
		threshold = 0.60
	}
	// 转出提示：不在取数范围的问题，不生成具体结论。
	if in.OutOfScope != "" {
		ans.TransferHint = fmt.Sprintf("转%s核查；本产品不掌握该类信息，不作结论。", in.OutOfScope)
		ans.Reply = ans.TransferHint
		return UncertainOutput{Answer: ans, Branch: "transfer", Transfer: in.OutOfScope}
	}
	// 跨科室同义：保留候选簇 + needs_local_confirmation。
	if in.CrossDept {
		ans.NeedsLocalConfirmation = true
		ans.Uncertain = true
		ans.Reply = "这句话在不同科室含义不同，请现场确认后再处置；候选原因：" + strings.Join(in.Candidates, " / ")
		return UncertainOutput{Answer: ans, Branch: "needs_local_confirmation"}
	}
	// 置信不足：两个候选 + uncertain。
	if in.Confidence < threshold && len(in.Candidates) >= 2 {
		ans.Uncertain = true
		ans.Reasons = in.Candidates[:2]
		ans.Reply = "需现场确认：" + strings.Join(ans.Reasons, " 或 ") + "；暂不下结论。"
		return UncertainOutput{Answer: ans, Branch: "uncertain"}
	}
	ans.Reply = "按历史处置执行；仍有疑问请现场确认。"
	return UncertainOutput{Answer: ans}
}

// NoConclusionPhrases 转出提示里不得出现的具体结论措辞（测试用）。
var NoConclusionPhrases = []string{"已确认", "确定为", "一定是", "就是"}
