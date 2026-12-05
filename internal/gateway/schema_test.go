package gateway

import (
	"encoding/json"
	"strings"
	"testing"

	"sso-login-triage/internal/model"
)

const validResp = `{"cluster_id":"c1","answer":["原因一","原因二"],"hits":[{"ticket_id":"TK-001","line_no":3,"snippet":"密码错误"}]}`

func TestSchemaValid(t *testing.T) {
	resp, err := ParseSchemaResponse(validResp, "c1")
	if err != nil {
		t.Fatalf("合法响应应通过：%v", err)
	}
	if len(resp.Answer) != 2 || resp.Hits[0].TicketID != "TK-001" || resp.Hits[0].LineNo != 3 {
		t.Errorf("字段回填错误：%+v", resp)
	}
	// json_schema 请求体构造。
	req := WithJSONSchema(ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "x"}}})
	if req.ResponseFormat == nil || req.ResponseFormat.Type != "json_schema" {
		t.Error("json_schema 请求体不一致")
	}
	// 降级路径：严格 prompt 不含 response_format（ChatRequest.ResponseFormat 仍为 nil），走同一校验器。
	prompt, _ := StrictPrompt(SchemaRequest{ClusterID: "c1"})
	if !strings.Contains(prompt, "JSON") || strings.Contains(prompt, "response_format") {
		t.Errorf("降级 prompt 应要求 JSON 但不提 response_format：%s", prompt)
	}
	if _, err := ParseSchemaResponse(validResp, "c1"); err != nil {
		t.Error("降级输出应走同一校验器并通过")
	}
}

func TestSchemaInvalid(t *testing.T) {
	cases := []struct {
		name    string
		content string
		code    string
	}{
		{"missing_field", `{"cluster_id":"c1","answer":["x"]}`, "MISSING_HITS"},
		{"type_error", `{"cluster_id":"c1","answer":"not-array","hits":[]}`, ""},
		{"cluster_mismatch", `{"cluster_id":"c2","answer":[],"hits":[]}`, "CLUSTER_ID_MISMATCH"},
		{"line_no_nonpositive", `{"cluster_id":"c1","answer":[],"hits":[{"ticket_id":"T","line_no":0,"snippet":"x"}]}`, "INVALID_LINE_NO"},
		{"snippet_too_long", `{"cluster_id":"c1","answer":[],"hits":[{"ticket_id":"T","line_no":1,"snippet":"` + strings.Repeat("x", 600) + `"}]}`, "SNIPPET_TOO_LONG"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := ParseSchemaResponse(c.content, "c1")
			ge, ok := err.(*GatewayError)
			if !ok || ge.Class != model.ErrClassSchema {
				t.Fatalf("应判 schema_error，实际：%T %v", err, err)
			}
			if c.code != "" && !strings.Contains(err.Error(), c.code) {
				t.Errorf("错误码应含 %s，实际：%v", c.code, err)
			}
		})
	}
	// 合法 JSON 但 answer 类型错也应在校验器里被拒（反序列化阶段即失败，归 schema_error）。
	var probe SchemaResponse
	if err := json.Unmarshal([]byte(`{"cluster_id":"c1","answer":"x","hits":[]}`), &probe); err == nil {
		t.Error("answer 类型错应反序列化失败（若未失败则校验器需补类型检查）")
	}
}
