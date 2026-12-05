package gateway

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sso-login-triage/internal/model"
)

func TestAudit(t *testing.T) {
	dir := t.TempDir()
	aw, err := NewAuditWriter(dir, "2026-11-19")
	if err != nil {
		t.Fatal(err)
	}
	prompt := "用户输入：账号 zhangsan 密码错误，原始报文含身份证 110101199001011234"
	hash := PromptHash([]byte(prompt))
	rec1 := CallAudit{
		ClusterID: "c1", Model: "qwen", PromptSHA256: hash,
		Usage: Usage{InputTokens: 10, OutputTokens: 5}, LatencyMS: 120,
		FinishReason: "stop", AnswerSource: model.AnswerSourceModel,
	}
	if err := aw.Append(rec1); err != nil {
		t.Fatal(err)
	}
	// 第二次调用追加，第一条不被覆盖。
	rec2 := NewDegradedAudit("c2", "qwen", hash, model.ErrClassUnreachable, 50*time.Millisecond)
	if err := aw.Append(rec2); err != nil {
		t.Fatal(err)
	}

	recs, err := ReadAll(aw.Path())
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 {
		t.Fatalf("审计记录数 %d，期望 2", len(recs))
	}
	first := recs[0]
	if first.ClusterID != "c1" || first.Model != "qwen" || first.Usage.InputTokens != 10 ||
		first.LatencyMS != 120 || first.AnswerSource != model.AnswerSourceModel {
		t.Errorf("首条记录字段不全：%+v", first)
	}
	second := recs[1]
	if second.AnswerSource != model.AnswerSourceRetrievalOnly || !second.Degraded || second.ErrorClass != model.ErrClassUnreachable {
		t.Errorf("降级记录字段不全：%+v", second)
	}

	// prompt 原文与身份证号不得出现在文件里（只存哈希）。
	content, _ := os.ReadFile(aw.Path())
	if strings.Contains(string(content), "zhangsan") || strings.Contains(string(content), "110101199001011234") || strings.Contains(string(content), "原始报文") {
		t.Errorf("审计文件不得含 prompt 原文与患者标识：\n%s", content)
	}
	if !strings.Contains(string(content), hash) {
		t.Error("应存 prompt 哈希")
	}

	// 同批次重跑追加不覆盖：路径含批次目录。
	if !strings.Contains(aw.Path(), filepath.Join("2026-11-19", "model_calls.jsonl")) {
		t.Errorf("审计路径应含批次日期：%s", aw.Path())
	}
}
