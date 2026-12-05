package answer

import (
	"strings"
	"testing"
)

func TestUncertain(t *testing.T) {
	candidates := []string{"cas_ticket_expired", "session_timeout"}

	// 低置信 → 两个候选 + uncertain。
	out := BuildUncertainAnswer(UncertainInput{
		ClusterID: "c1", Confidence: 0.45, Threshold: 0.60, Candidates: candidates,
	})
	if out.Branch != "uncertain" || !out.Answer.Uncertain || len(out.Answer.Reasons) != 2 {
		t.Errorf("低置信应输出两个候选 + uncertain：%+v", out)
	}
	if !strings.Contains(out.Answer.Reply, "需现场确认") {
		t.Errorf("文案应写需现场确认：%s", out.Answer.Reply)
	}

	// 跨科室同义 → needs_local_confirmation。
	out2 := BuildUncertainAnswer(UncertainInput{
		ClusterID: "c2", Confidence: 0.9, Candidates: candidates, CrossDept: true,
	})
	if out2.Branch != "needs_local_confirmation" || !out2.Answer.NeedsLocalConfirmation {
		t.Errorf("跨科室应标 needs_local_confirmation：%+v", out2)
	}

	// 转出提示：不出现具体结论。
	out3 := BuildUncertainAnswer(UncertainInput{
		ClusterID: "c3", OutOfScope: "资产管理台账", Candidates: candidates,
	})
	if out3.Branch != "transfer" || !strings.Contains(out3.Answer.Reply, "资产管理台账") {
		t.Errorf("转出提示应指向台账：%+v", out3)
	}
	for _, phrase := range NoConclusionPhrases {
		if strings.Contains(out3.Answer.Reply, phrase) {
			t.Errorf("转出提示不应含具体结论措辞 %q：%s", phrase, out3.Answer.Reply)
		}
	}

	// 高置信 → 正常答复，不标 uncertain。
	out4 := BuildUncertainAnswer(UncertainInput{
		ClusterID: "c4", Confidence: 0.95, Threshold: 0.60, Candidates: candidates,
	})
	if out4.Answer.Uncertain || out4.Branch != "" {
		t.Errorf("高置信不应标 uncertain：%+v", out4)
	}
}
