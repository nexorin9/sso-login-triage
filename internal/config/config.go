// Package config 是 CLI 的环境变量配置面（Task 47）。
//
// 全部运行参数从环境变量读，不硬编码密钥。缺凭据位时明确报出变量名与提供方，
// 不静默当作没有数据继续跑。映射表带 version / updated_at，可运行时重读不重编。
package config

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// EnvVars 全部环境变量名（与 .env.example 键集合一致，测试断言相等）。
var EnvVars = []string{
	"SSO_AUDIT_DIR", "TICKET_EXPORT_DIR", "SSO_ENCODING",
	"SSO_DB_DSN", "SSO_API_BASE_URL", "SSO_API_TOKEN",
	"ITSM_BASE_URL", "ITSM_TOKEN",
	"MODEL_BASE_URL", "MODEL_API_KEY", "MODEL_NAME", "MODEL_TIMEOUT_MS",
	"SSO_TRIAGE_OUT",
}

// EnvProvider 变量提供方提示（缺凭据时随错误给出）。
var EnvProvider = map[string]string{
	"SSO_AUDIT_DIR":   "信息科审计日志管理员",
	"TICKET_EXPORT_DIR": "信息科工单系统管理员",
	"SSO_ENCODING":    "取数文件实际编码，默认自动探测",
	"SSO_DB_DSN":      "信息科数据库管理员",
	"SSO_API_BASE_URL": "统一身份平台接口负责人",
	"SSO_API_TOKEN":   "统一身份平台接口负责人",
	"ITSM_BASE_URL":   "信息科 ITSM 管理员",
	"ITSM_TOKEN":      "信息科 ITSM 管理员",
	"MODEL_BASE_URL":  "院内模型服务运维",
	"MODEL_API_KEY":   "院内模型服务运维",
	"MODEL_NAME":      "院内模型服务运维",
	"MODEL_TIMEOUT_MS": "院内模型服务运维，默认 30000",
	"SSO_TRIAGE_OUT":  "运行参数，默认 ./out",
}

// Config 运行配置。
type Config struct {
	SSHAuditDir    string
	TicketExportDir string
	Encoding       string
	DBDSN          string
	APIBaseURL     string
	APIToken       string
	ITSMBaseURL    string
	ITSMToken      string
	ModelBaseURL   string
	ModelAPIKey    string
	ModelName      string
	ModelTimeoutMS string
	TriagedOut     string
}

// Load 从环境变量读全部配置（不强制校验凭据，离线降级路径仍需能跑）。
func Load(getenv func(string) string) Config {
	return Config{
		SSHAuditDir:     strings.TrimSpace(getenv("SSO_AUDIT_DIR")),
		TicketExportDir: strings.TrimSpace(getenv("TICKET_EXPORT_DIR")),
		Encoding:        strings.TrimSpace(getenv("SSO_ENCODING")),
		DBDSN:           strings.TrimSpace(getenv("SSO_DB_DSN")),
		APIBaseURL:      strings.TrimSpace(getenv("SSO_API_BASE_URL")),
		APIToken:        strings.TrimSpace(getenv("SSO_API_TOKEN")),
		ITSMBaseURL:     strings.TrimSpace(getenv("ITSM_BASE_URL")),
		ITSMToken:       strings.TrimSpace(getenv("ITSM_TOKEN")),
		ModelBaseURL:    strings.TrimSpace(getenv("MODEL_BASE_URL")),
		ModelAPIKey:     strings.TrimSpace(getenv("MODEL_API_KEY")),
		ModelName:       strings.TrimSpace(getenv("MODEL_NAME")),
		ModelTimeoutMS:  strings.TrimSpace(getenv("MODEL_TIMEOUT_MS")),
		TriagedOut:      strings.TrimSpace(getenv("SSO_TRIAGE_OUT")),
	}
}

// LoadFromEnv 用真实进程环境读配置。
func LoadFromEnv() Config { return Load(os.Getenv) }

// MissingError 缺凭据错误：点名变量名与提供方。
type MissingError struct {
	Name     string
	Provider string
}

func (e *MissingError) Error() string {
	return fmt.Sprintf("缺少环境变量 %s（由%s提供）", e.Name, e.Provider)
}

// ValidateWriteback 校验 ITSM 写回凭据。
func (c Config) ValidateWriteback() error {
	if c.ITSMBaseURL == "" {
		return &MissingError{Name: "ITSM_BASE_URL", Provider: EnvProvider["ITSM_BASE_URL"]}
	}
	if c.ITSMToken == "" {
		return &MissingError{Name: "ITSM_TOKEN", Provider: EnvProvider["ITSM_TOKEN"]}
	}
	return nil
}

// ValidateModel 校验模型网关凭据（不可达时走降级路径，不阻断 run）。
func (c Config) ValidateModel() error {
	if c.ModelBaseURL == "" {
		return &MissingError{Name: "MODEL_BASE_URL", Provider: EnvProvider["MODEL_BASE_URL"]}
	}
	if c.ModelName == "" {
		return &MissingError{Name: "MODEL_NAME", Provider: EnvProvider["MODEL_NAME"]}
	}
	return nil
}

// ValidateAdapter 校验所选取数形态的凭据。
func (c Config) ValidateAdapter(mode string) error {
	switch mode {
	case "file":
		if c.SSHAuditDir == "" {
			return &MissingError{Name: "SSO_AUDIT_DIR", Provider: EnvProvider["SSO_AUDIT_DIR"]}
		}
	case "dbview":
		if c.DBDSN == "" {
			return &MissingError{Name: "SSO_DB_DSN", Provider: EnvProvider["SSO_DB_DSN"]}
		}
	case "api":
		if c.APIBaseURL == "" {
			return &MissingError{Name: "SSO_API_BASE_URL", Provider: EnvProvider["SSO_API_BASE_URL"]}
		}
		if c.APIToken == "" {
			return &MissingError{Name: "SSO_API_TOKEN", Provider: EnvProvider["SSO_API_TOKEN"]}
		}
	default:
		return fmt.Errorf("未知取数形态 %q（可选 file / dbview / api）", mode)
	}
	return nil
}

// Timeout 模型超时；无效值回退 30 秒。
func (c Config) Timeout() time.Duration {
	var ms int64
	if _, err := fmt.Sscan(c.ModelTimeoutMS, &ms); err != nil || ms <= 0 {
		return 30 * time.Second
	}
	return time.Duration(ms) * time.Millisecond
}
