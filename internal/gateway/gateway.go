// Package gateway · ModelGateway 协议与配置面（Task 13）。
//
// 协议只选 OpenAI-compatible 一种（院内自建端点 / 本地 vLLM / Xinference / 云服务共用配置面），
// 业务层只调单一 ModelGateway，不直接耦合厂商 SDK、不引任何厂商包。
package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ChatRequest OpenAI-compatible chat completions 请求。
type ChatRequest struct {
	Model           string          `json:"model"`
	Messages        []ChatMessage   `json:"messages"`
	Temperature     float64         `json:"temperature"`
	ResponseFormat  *ResponseFormat `json:"response_format,omitempty"`
}

// ChatMessage 一条消息。
type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ResponseFormat json_schema 请求（Task 16）。
type ResponseFormat struct {
	Type       string     `json:"type"`
	JSONSchema JSONSchema `json:"json_schema,omitempty"`
}

// JSONSchema json_schema 描述。
type JSONSchema struct {
	Name   string                 `json:"name"`
	Strict bool                   `json:"strict"`
	Schema map[string]interface{} `json:"schema"`
}

// ChatResponse 解析后的响应。
type ChatResponse struct {
	Content      string `json:"content"`
	Usage        Usage  `json:"usage"`
	FinishReason string `json:"finish_reason"`
	Model        string `json:"model"`
}

// Usage token 用量。
type Usage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

// EmbedRequest / EmbedResponse embedding 请求响应（Task 19 用）。
type EmbedRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}
type EmbedResponse struct {
	Vectors [][]float64 `json:"vectors"`
	Model   string      `json:"model"`
}

// ModelGateway 单一网关接口：Chat + Embed。
type ModelGateway interface {
	Chat(ctx context.Context, req ChatRequest) (ChatResponse, error)
	Embed(ctx context.Context, req EmbedRequest) (EmbedResponse, error)
}

// Gateway HTTP 实现。
type Gateway struct {
	cfg    GatewayConfig
	client *http.Client
}

// New 构造网关。不在这里加载环境变量（便于测试注入配置），由调用方传 cfg。
func New(cfg GatewayConfig) *Gateway {
	return &Gateway{cfg: cfg, client: &http.Client{Timeout: cfg.Timeout}}
}

// NewFromEnv 从环境变量构造；缺配置返回错误。
func NewFromEnv() (*Gateway, error) {
	cfg, err := LoadGatewayConfig()
	if err != nil {
		return nil, err
	}
	return New(cfg), nil
}

// Config 返回配置（审计用）。
func (g *Gateway) Config() GatewayConfig { return g.cfg }

// buildChatBody 构造请求体：messages + model + temperature=0 + 可选 response_format。
func (g *Gateway) buildChatBody(req ChatRequest) ([]byte, error) {
	req.Model = g.cfg.Model
	req.Temperature = 0
	if req.Messages == nil {
		req.Messages = []ChatMessage{}
	}
	b, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("序列化模型请求失败：%w", err)
	}
	return b, nil
}

// parseChatResponse 解析 OpenAI-compatible 响应：
// choices[0].message.content + usage + finish_reason，字段缺失报出缺哪个。
func parseChatResponse(body []byte) (ChatResponse, error) {
	var raw struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage *struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
		Model string `json:"model"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return ChatResponse{}, &GatewayError{Class: ErrClassProtocol, Err: fmt.Errorf("响应 JSON 解析失败：%w", err)}
	}
	if len(raw.Choices) == 0 {
		return ChatResponse{}, &GatewayError{Class: ErrClassProtocol, Err: fmt.Errorf("响应缺 choices 字段")}
	}
	content := raw.Choices[0].Message.Content
	if content == "" {
		return ChatResponse{}, &GatewayError{Class: ErrClassProtocol, Err: fmt.Errorf("响应缺 choices[0].message.content 字段")}
	}
	usage := Usage{}
	if raw.Usage != nil {
		usage.InputTokens = raw.Usage.PromptTokens
		usage.OutputTokens = raw.Usage.CompletionTokens
	}
	return ChatResponse{
		Content: content, Usage: usage,
		FinishReason: raw.Choices[0].FinishReason, Model: raw.Model,
	}, nil
}

// doRequest 发一次 HTTP 请求，返回状态码与响应体；不做重试（重试在 retry.go）。
func (g *Gateway) doRequest(ctx context.Context, path string, body []byte, timeout time.Duration) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	url := strings.TrimRight(g.cfg.BaseURL, "/") + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0, nil, &GatewayError{Class: ErrClassProtocol, Err: err}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "bearer "+g.cfg.APIKey)
	resp, err := g.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, nil, &GatewayError{Class: ErrClassProtocol, Err: fmt.Errorf("读响应体失败：%w", err)}
	}
	return resp.StatusCode, payload, nil
}

// chatURL / embedURL OpenAI-compatible 路径（可配置为非默认端点）。
func chatURL() string { return "/v1/chat/completions" }
func embedURL() string { return "/v1/embeddings" }

// requestObs 记录一次调用的可观测信息（供审计）。
type requestObs struct {
	Latency time.Duration
	Status  int
}
var _ = requestObs{}
