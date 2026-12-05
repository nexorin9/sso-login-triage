// Package writeback 是真实 ITSM 出站写回客户端（Task 36）。
//
// 落生产的写回侧：协议 POST {itsm_base_url}/api/v1/tickets，请求头 Authorization: bearer $ITSM_TOKEN
// 与 Idempotency-Key，请求体含 7 个规定字段。base_url 与 token 从环境变量读，缺一即报错不静默跳过。
// 出站客户端是真实 net/http 实现（不是替身）；本地协议替身仅在测试层。
package writeback

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// TicketRequest ITSM 建单请求体（字段规范见 docs/itsm-api.md）。
type TicketRequest struct {
	ClusterID    string     `json:"cluster_id"`
	SymptomClass string     `json:"symptom_class"`
	AnswerText   string     `json:"answer_text"`
	Evidence     []Evidence `json:"evidence"`
	ConfirmedBy  string     `json:"confirmed_by"`
	ConfirmedAt  string     `json:"confirmed_at"`
	BatchDate    string     `json:"batch_date"`
}

// Evidence 引用证据（工单号 + 日志行号）。
type Evidence struct {
	TicketID string `json:"ticket_id"`
	LineNo   int    `json:"line_no"`
}

// TicketResponse ITSM 建单响应。
type TicketResponse struct {
	TicketID  string `json:"ticket_id"`
	ReceiptID string `json:"receipt_id"`
	Status    string `json:"status"`
	RawBody   string `json:"-"`
	HTTPCode  int    `json:"-"`
}

// TicketRequestFields 请求体字段集（与 docs/itsm-api.md 一致性断言用）。
var TicketRequestFields = []string{
	"cluster_id", "symptom_class", "answer_text", "evidence",
	"confirmed_by", "confirmed_at", "batch_date",
}

// ClientConfig 客户端配置（从环境变量读）。
type ClientConfig struct {
	BaseURL   string
	Token     string
	Timeout   time.Duration
	HTTPClient *http.Client // 测试可注入；生产为 nil 用真实客户端
}

// ErrMissingITSMBase 缺 ITSM_BASE_URL。
var ErrMissingITSMBase = fmt.Errorf("缺少环境变量 ITSM_BASE_URL（由信息科 ITSM 管理员提供）")

// ErrMissingITSMToken 缺 ITSM_TOKEN。
var ErrMissingITSMToken = fmt.Errorf("缺少环境变量 ITSM_TOKEN（由信息科 ITSM 管理员提供）")

// LoadClientConfig 从环境变量读配置，缺变量报变量名（不静默跳过）。
func LoadClientConfig() (ClientConfig, error) {
	c := ClientConfig{
		BaseURL: strings.TrimSpace(os.Getenv("ITSM_BASE_URL")),
		Token:   strings.TrimSpace(os.Getenv("ITSM_TOKEN")),
		Timeout: 15 * time.Second,
	}
	if c.BaseURL == "" {
		return c, ErrMissingITSMBase
	}
	if c.Token == "" {
		return c, ErrMissingITSMToken
	}
	return c, nil
}

// Client 真实 ITSM 出站客户端。
type Client struct {
	cfg ClientConfig
}

// NewClient 构造客户端（配置已校验）。
func NewClient(cfg ClientConfig) *Client {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 15 * time.Second
	}
	return &Client{cfg: cfg}
}

// NewClientFromEnv 从环境变量构造；缺凭据返回错误且不发请求。
func NewClientFromEnv() (*Client, error) {
	cfg, err := LoadClientConfig()
	if err != nil {
		return nil, err
	}
	return NewClient(cfg), nil
}

// CreateTicket 真实出站调用：POST {base}/api/v1/tickets。
// idempotencyKey 由幂等层传入（sha256(cluster_id|batch_date)）；未确认请求由状态机层拦截，
// 本方法只负责协议与凭据，不做确认校验（分层）。
func (c *Client) CreateTicket(ctx context.Context, req TicketRequest, idempotencyKey string) (*TicketResponse, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("序列化 ITSM 请求失败：%w", err)
	}
	client := c.cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: c.cfg.Timeout}
	}
	url := strings.TrimRight(c.cfg.BaseURL, "/") + "/api/v1/tickets"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("构造 ITSM 请求失败：%w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "bearer "+c.cfg.Token)
	httpReq.Header.Set("Idempotency-Key", idempotencyKey)

	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, &WriteError{Class: "unreachable", Err: err}
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, &WriteError{Class: "protocol_error", StatusCode: resp.StatusCode, Err: err}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &WriteError{
			Class:      ClassifyWriteStatus(resp.StatusCode),
			StatusCode: resp.StatusCode, Err: fmt.Errorf("ITSM HTTP %d: %s", resp.StatusCode, string(payload)),
		}
	}
	var out TicketResponse
	if err := json.Unmarshal(payload, &out); err != nil {
		return nil, &WriteError{Class: "protocol_error", StatusCode: resp.StatusCode, Err: fmt.Errorf("ITSM 响应解析失败：%w", err)}
	}
	out.RawBody = string(payload)
	out.HTTPCode = resp.StatusCode
	return &out, nil
}

// WriteError 写回错误（分类与网关侧一致：4xx 不重试，5xx/超时重试）。
type WriteError struct {
	Class      string
	StatusCode int
	Err        error
}

func (e *WriteError) Error() string { return e.Err.Error() }
func (e *WriteError) Unwrap() error { return e.Err }

// ClassifyWriteStatus 状态码分类。
func ClassifyWriteStatus(code int) string {
	switch {
	case code >= 400 && code < 500:
		return "client_error" // 不重试，记 rejected
	case code >= 500:
		return "server_error" // 重试 2 次，记 failed
	default:
		return "protocol_error"
	}
}
