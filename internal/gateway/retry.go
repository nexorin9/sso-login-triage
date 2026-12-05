// Package gateway · 超时、重试与错误分类（Task 14）。
//
// 429 与 5xx 指数退避重试 2 次；4xx 不重试直接失败；超时按调用类型上限熔断。
// 错误统一分类为 unreachable / timeout / protocol_error / schema_error 四类，
// 业务层据此决定降级或重试。
package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// GatewayError 带分类的网关错误。
type GatewayError struct {
	Class   string // model.ErrClassXxx
	Status  int
	Err     error
	Attempt int // 实际请求次数（供测试断言 4xx=1、重试=3）
}

func (e *GatewayError) Error() string {
	return fmt.Sprintf("[%s] %v", e.Class, e.Err)
}
func (e *GatewayError) Unwrap() error { return e.Err }

// ClassifyHTTPError 按状态码/网络错误分类。
func ClassifyHTTPError(status int, err error) string {
	if err != nil {
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "context deadline exceeded") || strings.Contains(msg, "timeout") {
			return ErrClassTimeout
		}
		return ErrClassUnreachable
	}
	switch {
	case status == 0:
		return ErrClassUnreachable
	case status == http.StatusTooManyRequests || status >= 500:
		return ErrClassUnreachable // 重试耗尽后按不可达处理（业务层据此降级）
	case status >= 400 && status < 500:
		return ErrClassProtocol // 4xx 直接失败，归协议错误
	default:
		return ErrClassProtocol
	}
}

// shouldRetry 判断状态码是否应重试（429 / 5xx）。
func shouldRetry(status int, netErr bool) bool {
	if netErr {
		return true
	}
	return status == http.StatusTooManyRequests || status >= 500
}

// backoffFor 计算第 attempt 次退避（指数，带上限）。
func backoffFor(attempt int) time.Duration {
	d := 20 * time.Millisecond * time.Duration(1<<attempt)
	if d > 200*time.Millisecond {
		d = 200 * time.Millisecond
	}
	return d
}

// Chat 发起 chat completions 调用，含重试与错误分类。
// callType "cluster" 用短超时，"answer" 用长超时。
func (g *Gateway) Chat(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	body, err := g.buildChatBody(req)
	if err != nil {
		return ChatResponse{}, &GatewayError{Class: ErrClassProtocol, Err: err}
	}
	timeout := g.cfg.TimeoutFor("answer")
	return g.chatWithTimeout(ctx, body, timeout)
}

// ChatCluster 归簇短调用。
func (g *Gateway) ChatCluster(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	body, err := g.buildChatBody(req)
	if err != nil {
		return ChatResponse{}, &GatewayError{Class: ErrClassProtocol, Err: err}
	}
	return g.chatWithTimeout(ctx, body, g.cfg.TimeoutFor("cluster"))
}

func (g *Gateway) chatWithTimeout(ctx context.Context, body []byte, timeout time.Duration) (ChatResponse, error) {
	attempts := 0
	maxRetries := g.cfg.MaxRetries
	for attempt := 0; ; attempt++ {
		status, payload, err := g.doRequest(ctx, chatURL(), body, timeout)
		attempts++
		if err != nil {
			if shouldRetry(0, true) && attempt < maxRetries {
				time.Sleep(backoffFor(attempt))
				continue
			}
			return ChatResponse{}, &GatewayError{Class: ClassifyHTTPError(0, err), Err: err, Attempt: attempts}
		}
		if status >= 200 && status < 300 {
			resp, perr := parseChatResponse(payload)
			if perr != nil {
				// schema_error 由 schema.go 判定；这里是响应结构缺失，归 protocol_error。
				return ChatResponse{}, &GatewayError{Class: ErrClassProtocol, Err: perr, Attempt: attempts}
			}
			return resp, nil
		}
		if shouldRetry(status, false) && attempt < maxRetries {
			// 429 优先按 Retry-After 退避（doRequest 不返回 header，这里用指数退避近似）。
			time.Sleep(backoffFor(attempt))
			continue
		}
		return ChatResponse{}, &GatewayError{
			Class: ClassifyHTTPError(status, nil), Status: status,
			Err: fmt.Errorf("模型返回 HTTP %d：%s", status, string(payload)), Attempt: attempts,
		}
	}
}

// Embed 批量 embedding 调用（Task 19）。向量不可得时返回错误，由 recall 侧标 unavailable。
func (g *Gateway) Embed(ctx context.Context, req EmbedRequest) (EmbedResponse, error) {
	req.Model = g.cfg.Model
	body, err := json.Marshal(req)
	if err != nil {
		return EmbedResponse{}, &GatewayError{Class: ErrClassProtocol, Err: err}
	}
	attempts := 0
	for attempt := 0; ; attempt++ {
		status, payload, err := g.doRequest(ctx, embedURL(), body, g.cfg.TimeoutFor("embed"))
		attempts++
		if err != nil {
			if attempt < g.cfg.MaxRetries {
				time.Sleep(backoffFor(attempt))
				continue
			}
			return EmbedResponse{}, &GatewayError{Class: ClassifyHTTPError(0, err), Err: err, Attempt: attempts}
		}
		if status >= 200 && status < 300 {
			var resp EmbedResponse
			if err := json.Unmarshal(payload, &resp); err != nil {
				return EmbedResponse{}, &GatewayError{Class: ErrClassProtocol, Err: fmt.Errorf("embedding 响应解析失败：%w", err), Attempt: attempts}
			}
			if len(resp.Vectors) == 0 {
				return EmbedResponse{}, &GatewayError{Class: ErrClassProtocol, Err: fmt.Errorf("embedding 响应 vectors 为空"), Attempt: attempts}
			}
			return resp, nil
		}
		if shouldRetry(status, false) && attempt < g.cfg.MaxRetries {
			time.Sleep(backoffFor(attempt))
			continue
		}
		return EmbedResponse{}, &GatewayError{Class: ClassifyHTTPError(status, nil), Status: status,
			Err: fmt.Errorf("embedding HTTP %d", status), Attempt: attempts}
	}
}
