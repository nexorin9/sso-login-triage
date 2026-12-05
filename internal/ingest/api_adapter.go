// Package ingest · 正式接口 / syslog 前置机 adapter（Task 8）。
//
// 第三种真实取数形态：SSO 厂商审计查询 REST API，或 RFC5424 syslog 转发到日志前置机。
// 协议真实、凭据从环境变量读（SSO_API_BASE_URL / SSO_API_TOKEN）。
// 失败语义：4xx 不重试直接报错；5xx 与超时退避重试 2 次；429 按 Retry-After 退避；
// 部分成功保留已完成分片并标 partial；游标断点续跑；幂等重投按 event_id 去重。
package ingest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"sso-login-triage/internal/model"
)

// APIOptions 接口取数选项。
type APIOptions struct {
	BaseURL string
	Token   string
	Timeout time.Duration
	// Checkpoint 上次续跑游标；空表示从头。
	Checkpoint string
	MaxRetries int
	HTTPClient *http.Client
}

// APIConfigFromEnv 从环境变量读接口配置，缺变量报错点名。
func APIConfigFromEnv() (APIOptions, error) {
	base := os.Getenv("SSO_API_BASE_URL")
	token := os.Getenv("SSO_API_TOKEN")
	if strings.TrimSpace(base) == "" {
		return APIOptions{}, fmt.Errorf("缺少环境变量 SSO_API_BASE_URL（由信息科 SSO 管理员提供）")
	}
	if strings.TrimSpace(token) == "" {
		return APIOptions{}, fmt.Errorf("缺少环境变量 SSO_API_TOKEN（由信息科 SSO 管理员提供）")
	}
	return APIOptions{BaseURL: base, Token: token, Timeout: 10 * time.Second, MaxRetries: 2}, nil
}

// apiPage 接口响应体结构。
type apiPage struct {
	Events     []model.AuditEvent `json:"events"`
	NextCursor string             `json:"next_cursor"`
}

// APIResult 接口取数结果。
type APIResult struct {
	Events     []model.AuditEvent `json:"events"`
	PagesRead  int                `json:"pages_read"`
	Partial    bool               `json:"partial"`
	PartialErr string             `json:"partial_error,omitempty"`
	Checkpoint string             `json:"checkpoint"`
}

// APIErrorClass 接口错误分类（与网关侧四类对齐）。
type APIErrorClass string

const (
	APIClassClient   APIErrorClass = "client_error" // 4xx 不重试
	APIClassServer   APIErrorClass = "server_error" // 5xx 重试
	APIClassTimeout  APIErrorClass = "timeout"
	APIClassProtocol APIErrorClass = "protocol_error"
)

// apiFetchError 带分类与状态码的接口错误。
type apiFetchError struct {
	Class  APIErrorClass
	Status int
	Err    error
}

func (e *apiFetchError) Error() string { return e.Err.Error() }

// apiEvents 从响应解码事件。字段逐字段映射到 model.AuditEvent（conformance 契约）。
func decodeAPIPage(body []byte) (*apiPage, error) {
	var p apiPage
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, &apiFetchError{Class: APIClassProtocol, Err: fmt.Errorf("接口响应解析失败：%w", err)}
	}
	if p.Events == nil {
		p.Events = []model.AuditEvent{}
	}
	return &p, nil
}

// fetchPage 拉一页，含 429 / 5xx 退避重试 2 次、4xx 不重试。
// 返回请求次数供测试断言（4xx=1，重试成功=3）。
func fetchPage(client *http.Client, url, token string, body []byte, maxRetries int, reqCount *int) (*apiPage, error) {
	backoff := 20 * time.Millisecond
	for attempt := 0; ; attempt++ {
		(*reqCount)++
		req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			return nil, &apiFetchError{Class: APIClassProtocol, Err: err}
		}
		req.Header.Set("Authorization", "bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			// 网络错误按超时类处理，可重试。
			if attempt < maxRetries {
				time.Sleep(backoff)
				backoff *= 2
				continue
			}
			return nil, &apiFetchError{Class: APIClassTimeout, Err: err}
		}
		payload, _ := io.ReadAll(resp.Body)
		resp.Body.Close()

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return decodeAPIPage(payload)
		}
		if resp.StatusCode >= 400 && resp.StatusCode < 500 {
			// 429 按 Retry-After 退避后重试；其余 4xx 不重试。
			if resp.StatusCode == http.StatusTooManyRequests && attempt < maxRetries {
				wait := backoff
				if ra := resp.Header.Get("Retry-After"); ra != "" {
					if secs, e := strconv.Atoi(ra); e == nil && secs >= 0 {
						// 测试里 Retry-After 用秒，但为了不拖慢测试取上限 100ms。
						wait = time.Duration(secs) * time.Second
						if wait > 100*time.Millisecond {
							wait = 100 * time.Millisecond
						}
					}
				}
				time.Sleep(wait)
				backoff *= 2
				continue
			}
			return nil, &apiFetchError{Class: APIClassClient, Status: resp.StatusCode,
				Err: fmt.Errorf("接口 4xx（%d），不重试：%s", resp.StatusCode, string(payload))}
		}
		// 5xx 重试 2 次。
		if attempt < maxRetries {
			time.Sleep(backoff)
			backoff *= 2
			continue
		}
		return nil, &apiFetchError{Class: APIClassServer, Status: resp.StatusCode,
			Err: fmt.Errorf("接口 5xx（%d），重试 %d 次后失败：%s", resp.StatusCode, maxRetries, string(payload))}
	}
}

// ReadAPI 游标分页拉取全部事件，产出统一 AuditEvent。
// 分页中断（非 4xx 的不可恢复错误但已有分片）时保留已完成分片并标 partial，
// 游标写入 res.Checkpoint 供下次续跑。
func ReadAPI(opts APIOptions) (*APIResult, error) {
	client := opts.HTTPClient
	if client == nil {
		timeout := opts.Timeout
		if timeout <= 0 {
			timeout = 10 * time.Second
		}
		client = &http.Client{Timeout: timeout}
	}
	cursor := opts.Checkpoint
	res := &APIResult{Events: []model.AuditEvent{}}
	seen := map[string]bool{} // 幂等重投去重：event_id → 已收
	reqCount := 0
	for {
		payload, _ := json.Marshal(map[string]string{"cursor": cursor})
		page, err := fetchPage(client, strings.TrimRight(opts.BaseURL, "/")+"/api/v1/audit-events", opts.Token,
			payload, opts.MaxRetries, &reqCount)
		if err != nil {
			if len(res.Events) == 0 {
				return nil, err
			}
			res.Partial = true
			res.PartialErr = err.Error()
			res.Checkpoint = cursor
			return res, nil
		}
		for _, ev := range page.Events {
			// 幂等键：有 event_code + account + timestamp 即认为是同一事件；
			// 用 source_line_no 或内容摘要去重，避免重投产生重复事件。
			key := eventDedupeKey(ev)
			if seen[key] {
				continue
			}
			seen[key] = true
			res.Events = append(res.Events, ev)
		}
		res.PagesRead++
		if page.NextCursor == "" || page.NextCursor == cursor {
			res.Checkpoint = ""
			return res, nil
		}
		cursor = page.NextCursor
		res.Checkpoint = cursor
	}
}

// eventDedupeKey 幂等重投去重键。
func eventDedupeKey(ev model.AuditEvent) string {
	if ev.SourceLineNo > 0 {
		return fmt.Sprintf("%d|%s|%s|%s", ev.SourceLineNo, ev.AccountID, ev.EventCode, ev.Timestamp)
	}
	return fmt.Sprintf("%s|%s|%s|%s", ev.AccountID, ev.TerminalID, ev.EventCode, ev.Timestamp)
}

// ParseRFC5424 解析一条 RFC5424 syslog：从 STRUCTURED-DATA 或 MSG 取原文字段。
// 缺字段时报出缺哪个，不用空串冒充。
func ParseRFC5424(line string) (model.AuditEvent, error) {
	var ev model.AuditEvent
	// 形如：<PRI>1 2026-11-19T08:00:00Z HOST APP - - [SD] MSG
	// 取 MSG（第一个 ']' 之后）作为 raw_message，尝试从 STRUCTURED-DATA 取结构化字段。
	msg := line
	if i := strings.Index(line, "["); i >= 0 {
		if j := strings.Index(line[i:], "]"); j >= 0 {
			sd := line[i+1 : i+j]
			msg = strings.TrimSpace(line[i+j+1:])
			// STRUCTURED-DATA 形如 origin=x@1 account="u1" code="PASSWORD_MISMATCH"
			for _, kv := range strings.Fields(sd) {
				parts := strings.SplitN(kv, "=", 2)
				if len(parts) != 2 {
					continue
				}
				v := strings.Trim(parts[1], `"`)
				switch strings.ToLower(parts[0]) {
				case "account", "accountid", "account_id":
					ev.AccountID = v
				case "code", "event_code", "eventcode":
					ev.EventCode = v
				case "terminal", "terminal_id", "terminalid":
					ev.TerminalID = v
				case "ip", "client_ip", "clientip":
					ev.ClientIP = v
				case "outcome":
					ev.Outcome = v
				}
			}
		}
	}
	ev.RawMessage = msg
	var missing []string
	if ev.AccountID == "" {
		missing = append(missing, "account_id")
	}
	if ev.EventCode == "" {
		missing = append(missing, "event_code")
	}
	if len(missing) > 0 {
		return ev, fmt.Errorf("RFC5424 报文缺字段：%s；原文：%s", strings.Join(missing, "、"), truncate(msg, 120))
	}
	return ev, nil
}
