package classify

import (
	"errors"
	"strings"
	"testing"

	"sso-login-triage/internal/model"
)

func TestSemantic(t *testing.T) {
	candidates := []string{"password_error", "account_locked"}
	topK := []model.Evidence{{TicketID: "T1", LineNo: 3, Snippet: "密码错误"}}

	// 模型在候选集内选择成功。
	inSet := func(id string, c []string, h []model.Evidence) (string, float64, error) {
		return "password_error", 0.85, nil
	}
	res := BoundedClassify("password_error", candidates, topK, inSet)
	if !res.SemanticUsed || res.Selected != "password_error" || res.Confidence != 0.85 {
		t.Errorf("候选集内选择应成功：%+v", res)
	}

	// 模型返回集合外的类 → 拒绝，退回规则层。
	outSet := func(id string, c []string, h []model.Evidence) (string, float64, error) {
		return "unauthorized", 0.99, nil // 不在 candidates 里
	}
	res2 := BoundedClassify("password_error", candidates, topK, outSet)
	if res2.SemanticUsed || res2.Selected != "password_error" || !strings.Contains(res2.Reason, "候选集外") {
		t.Errorf("越界类应被拒并退回规则层：%+v", res2)
	}

	// 模型不可达 → 退回规则层，semantic_used=false，结果仍可判定。
	unreachable := func(id string, c []string, h []model.Evidence) (string, float64, error) {
		return "", 0, errors.New("unreachable: connection refused")
	}
	res3 := BoundedClassify("account_locked", candidates, topK, unreachable)
	if res3.SemanticUsed || res3.Selected != "account_locked" || !strings.Contains(res3.Reason, "模型不可达") {
		t.Errorf("不可达应退回规则层：%+v", res3)
	}

	// 候选集为空 → 直接规则层。
	res4 := BoundedClassify("password_error", nil, topK, inSet)
	if res4.SemanticUsed {
		t.Error("候选集为空不应调用模型")
	}
}
