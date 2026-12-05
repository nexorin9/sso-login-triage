// Package gateway 是单一 ModelGateway：OpenAI-compatible 协议，只用 net/http + encoding/json，
// 不引任何厂商 SDK。配置全部从环境变量读（Task 13）。
package gateway

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// GatewayConfig 网关配置（全部来自环境变量）。
type GatewayConfig struct {
	BaseURL   string
	APIKey    string
	Model     string
	Timeout   time.Duration
	// ShortTimeout 归簇短调用上限（默认 5s）；LongTimeout 答复长调用上限（默认 20s）。
	ShortTimeout time.Duration
	LongTimeout  time.Duration
	// MaxRetries 429/5xx 退避重试次数（默认 2）。
	MaxRetries int
	// JSONSchemaSupported 端点是否声明支持 response_format=json_schema。
	JSONSchemaSupported bool
}

// GatewayEnvVars 代码实际读取的环境变量名集合（供 config 包与 .env.example 一致性断言）。
var GatewayEnvVars = []string{
	"MODEL_BASE_URL", "MODEL_API_KEY", "MODEL_NAME", "MODEL_TIMEOUT_MS",
	"MODEL_SHORT_TIMEOUT_MS", "MODEL_LONG_TIMEOUT_MS", "MODEL_JSON_SCHEMA", "MODEL_MAX_RETRIES",
}

// LoadGatewayConfig 从环境变量读配置，缺 base_url 或 model 时报变量名，不用假端点。
func LoadGatewayConfig() (GatewayConfig, error) {
	c := GatewayConfig{
		BaseURL:   strings.TrimSpace(os.Getenv("MODEL_BASE_URL")),
		APIKey:    strings.TrimSpace(os.Getenv("MODEL_API_KEY")),
		Model:     strings.TrimSpace(os.Getenv("MODEL_NAME")),
		Timeout:   10 * time.Second,
		MaxRetries: 2,
	}
	if c.BaseURL == "" {
		return c, fmt.Errorf("缺少环境变量 MODEL_BASE_URL（由信息科模型服务管理员提供）")
	}
	if c.Model == "" {
		return c, fmt.Errorf("缺少环境变量 MODEL_NAME（由信息科模型服务管理员提供）")
	}
	if ms := os.Getenv("MODEL_TIMEOUT_MS"); ms != "" {
		if v, err := strconv.Atoi(ms); err == nil && v > 0 {
			c.Timeout = time.Duration(v) * time.Millisecond
		}
	}
	c.ShortTimeout = c.Timeout
	if ms := os.Getenv("MODEL_SHORT_TIMEOUT_MS"); ms != "" {
		if v, err := strconv.Atoi(ms); err == nil && v > 0 {
			c.ShortTimeout = time.Duration(v) * time.Millisecond
		}
	} else {
		c.ShortTimeout = 5 * time.Second
	}
	c.LongTimeout = c.Timeout
	if ms := os.Getenv("MODEL_LONG_TIMEOUT_MS"); ms != "" {
		if v, err := strconv.Atoi(ms); err == nil && v > 0 {
			c.LongTimeout = time.Duration(v) * time.Millisecond
		}
	} else {
		c.LongTimeout = 20 * time.Second
	}
	if s := strings.ToLower(os.Getenv("MODEL_JSON_SCHEMA")); s == "1" || s == "true" || s == "yes" {
		c.JSONSchemaSupported = true
	}
	if s := os.Getenv("MODEL_MAX_RETRIES"); s != "" {
		if v, err := strconv.Atoi(s); err == nil && v >= 0 {
			c.MaxRetries = v
		}
	}
	return c, nil
}

// TimeoutFor 按调用类型取超时上限：cluster=短调用 5s，answer=长调用 20s。
func (c GatewayConfig) TimeoutFor(callType string) time.Duration {
	switch callType {
	case "cluster":
		return c.ShortTimeout
	case "answer", "embed":
		return c.LongTimeout
	default:
		return c.Timeout
	}
}
