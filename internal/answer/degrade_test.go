package answer

import (
	"strings"
	"testing"

	"sso-login-triage/internal/gateway"
	"sso-login-triage/internal/model"
)

func TestDegrade(t *testing.T) {
	topK := []model.Evidence{{TicketID: "TK-001", LineNo: 3, Snippet: "历史处置原文"}}
	classes := []string{
		model.ErrClassUnreachable, model.ErrClassTimeout,
		model.ErrClassProtocol, model.ErrClassSchema,
	}
	for _, class := range classes {
		err := &gateway.GatewayError{Class: class}
		sig := gateway.BuildDegradeSignal(err)
		if !sig.Degraded || sig.AnswerSource != model.AnswerSourceRetrievalOnly || sig.WriteBackAllowed {
			t.Errorf("类 %s 应降级且禁写回：%+v", class, sig)
		}
		ans := BuildDegradedAnswer("c1", "password_error", sig.Reason, topK)
		if ans.AnswerSource != model.AnswerSourceRetrievalOnly {
			t.Errorf("答复应标 retrieval_only：%+v", ans)
		}
		if CanWriteBack(ans, true) {
			t.Errorf("降级答复不得写回（类 %s）", class)
		}
		if !strings.Contains(ans.Reply, "未经模型生成") {
			t.Errorf("导出包声明文字缺失：%s", ans.Reply)
		}
		if len(ans.Evidence) != 1 || ans.Evidence[0].TicketID != "TK-001" {
			t.Error("降级答复应保留 topK 原文引用")
		}
	}

	// 正常路径：answer_source=model 且引用通过 → 可写回。
	normal := model.Answer{AnswerSource: model.AnswerSourceModel}
	if !CanWriteBack(normal, true) {
		t.Error("正常路径应可写回")
	}
	if CanWriteBack(normal, false) {
		t.Error("引用未通过不得写回")
	}
}

func TestDegradeNotice(t *testing.T) {
	if !strings.Contains(DegradeNotice, "未经模型生成") {
		t.Errorf("降级声明文案：%s", DegradeNotice)
	}
}
