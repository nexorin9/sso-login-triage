// Package gateway · 结构化输出契约（Task 16）。
//
// 请求固定 {cluster_id, candidates[], top_k_hits[{ticket_id,line_no,snippet}]}；
// 响应优先 response_format=json_schema；端点不支持时降级严格 prompt + 解析 + schema 校验。
// 关键纪律：校验失败视为模型不可达（schema_error），不放行半合法输出。
package gateway

import (
	"encoding/json"
	"fmt"
	"strings"
)

// SchemaRequest 结构化输入。
type SchemaRequest struct {
	ClusterID string       `json:"cluster_id"`
	Candidates []string    `json:"candidates"`
	TopKHits  []SchemaHit  `json:"top_k_hits"`
}

// SchemaHit topK 命中片段。
type SchemaHit struct {
	TicketID string `json:"ticket_id"`
	LineNo   int    `json:"line_no"`
	Snippet  string `json:"snippet"`
}

// SchemaResponse 结构化响应。
type SchemaResponse struct {
	ClusterID string      `json:"cluster_id"`
	Answer    []string    `json:"answer"`
	Hits      []SchemaHit `json:"hits"`
}

// AnswerJSONSchema 写死的响应 schema 常量（字段、类型、必填项）。
var AnswerJSONSchema = map[string]interface{}{
	"type": "object",
	"properties": map[string]interface{}{
		"cluster_id": map[string]interface{}{"type": "string"},
		"answer":     map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}},
		"hits": map[string]interface{}{
			"type": "array",
			"items": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"ticket_id": map[string]interface{}{"type": "string"},
					"line_no":   map[string]interface{}{"type": "integer"},
					"snippet":   map[string]interface{}{"type": "string"},
				},
				"required": []string{"ticket_id", "line_no", "snippet"},
			},
		},
	},
	"required": []string{"cluster_id", "answer", "hits"},
}

const maxSnippetRunes = 512

// SchemaViolation schema 校验错误（每条给错误码）。
type SchemaViolation struct {
	Code string
	Msg  string
}

func (v *SchemaViolation) Error() string { return fmt.Sprintf("[%s] %s", v.Code, v.Msg) }

// ValidateSchemaResponse 校验结构化响应；合法返回 nil。
// 逐条检查：字段缺失 / 类型不符 / cluster_id 不匹配 / line_no 非正整数 / snippet 超长。
func ValidateSchemaResponse(resp SchemaResponse, wantClusterID string) *SchemaViolation {
	if strings.TrimSpace(resp.ClusterID) == "" {
		return &SchemaViolation{Code: "MISSING_CLUSTER_ID", Msg: "缺 cluster_id"}
	}
	if wantClusterID != "" && resp.ClusterID != wantClusterID {
		return &SchemaViolation{Code: "CLUSTER_ID_MISMATCH", Msg: fmt.Sprintf("cluster_id 不匹配：期望 %q 实际 %q", wantClusterID, resp.ClusterID)}
	}
	if resp.Answer == nil {
		return &SchemaViolation{Code: "MISSING_ANSWER", Msg: "缺 answer 数组"}
	}
	if resp.Hits == nil {
		return &SchemaViolation{Code: "MISSING_HITS", Msg: "缺 hits 数组"}
	}
	for i, h := range resp.Hits {
		if strings.TrimSpace(h.TicketID) == "" {
			return &SchemaViolation{Code: "MISSING_TICKET_ID", Msg: fmt.Sprintf("hits[%d] 缺 ticket_id", i)}
		}
		if h.LineNo <= 0 {
			return &SchemaViolation{Code: "INVALID_LINE_NO", Msg: fmt.Sprintf("hits[%d].line_no 非正整数：%d", i, h.LineNo)}
		}
		if len([]rune(h.Snippet)) > maxSnippetRunes {
			return &SchemaViolation{Code: "SNIPPET_TOO_LONG", Msg: fmt.Sprintf("hits[%d].snippet 超长", i)}
		}
	}
	return nil
}

// ParseSchemaResponse 解析模型输出并校验；失败返回 schema_error（不返回半合法结构）。
func ParseSchemaResponse(content string, wantClusterID string) (SchemaResponse, error) {
	// 容忍模型包在 ```json ... ``` 里，剥掉围栏。
	content = strings.TrimSpace(content)
	if strings.HasPrefix(content, "```") {
		if i := strings.Index(content, "\n"); i >= 0 {
			content = content[i+1:]
		}
		content = strings.TrimSuffix(strings.TrimSpace(content), "```")
		content = strings.TrimSpace(content)
	}
	var resp SchemaResponse
	if err := json.Unmarshal([]byte(content), &resp); err != nil {
		return SchemaResponse{}, &GatewayError{Class: ErrClassSchema, Err: fmt.Errorf("结构化响应解析失败：%w", err)}
	}
	if v := ValidateSchemaResponse(resp, wantClusterID); v != nil {
		return SchemaResponse{}, &GatewayError{Class: ErrClassSchema, Err: v}
	}
	return resp, nil
}

// BuildSchemaRequest 构造结构化请求：含 cluster_id / candidates / top_k_hits。
func BuildSchemaRequest(req SchemaRequest) ([]byte, error) {
	b, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	return b, nil
}

// StrictPrompt 降级时的严格 prompt（要求 JSON 结构，不用 response_format）。
func StrictPrompt(req SchemaRequest) (string, error) {
	b, err := BuildSchemaRequest(req)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("你是院内登录故障答复助手。只输出一个 JSON 对象，字段为 cluster_id(string)、answer(string数组)、hits(对象数组，每项含 ticket_id/line_no/snippet)。line_no 必须为正整数。不得输出其他文字。输入：%s", string(b)), nil
}

// WithJSONSchema 给 ChatRequest 挂上 response_format=json_schema（端点支持时）。
func WithJSONSchema(req ChatRequest) ChatRequest {
	req.ResponseFormat = &ResponseFormat{
		Type: "json_schema",
		JSONSchema: JSONSchema{
			Name: "login_triage_answer", Strict: true, Schema: AnswerJSONSchema,
		},
	}
	return req
}
