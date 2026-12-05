// Package model 定义入站三种取数形态统一产出的内部结构，以及判定内核各阶段共享的数据结构。
//
// 字段集合固定为 spec.md 第 2 节规定的 8 个字段：文件投递、只读数据库视图、正式接口
// 三条取数路径必须产出逐字段相等的 AuditEvent（conformance 测试守住这条契约）。
//
// 除 AuditEvent 外，本包还定义 SymptomClass / Cluster / Evidence / Answer 四类内部结构
// （Task 4），它们被 classify / answer / recall / writeback / render 各包共同引用，
// 放在 model 包可避免包间循环依赖。所有结构均带 JSON tag，便于 trace 与导出包序列化。
package model

import "strings"

// AuditEvent 是统一身份登录流水的一条审计事件。
type AuditEvent struct {
	// Timestamp 厂商原始时间戳文本，原样保留；解析结果由 ingest.ParseTimestamp 给出。
	// 解析失败不猜：计入 degraded，原文仍留在本字段以便人工回看。
	Timestamp string `json:"timestamp"`
	// AccountID 域账号 / 工号，事件主键（R5：终端与工位标签不得充当账号主键）。
	AccountID string `json:"account_id"`
	// ClientIP 客户端 IP，导出时末段掩码（R8）。
	ClientIP string `json:"client_ip"`
	// TerminalID 终端 / 资产编号，仅次键；同一终端对应多账号一律拒判不猜。
	TerminalID string `json:"terminal_id"`
	// EventCode 厂商事件码，取值随厂商不同，由 configs/cluster_map.yaml 解释。
	EventCode string `json:"event_code"`
	// Outcome 认证结果（FAIL / SUCCESS 等），厂商取值可不同。
	Outcome string `json:"outcome"`
	// RawMessage 原始日志报文片段，答复依据的正文来源。
	RawMessage string `json:"raw_message"`
	// SourceLineNo 源文件物理行号；答复里的每条引用都必须能点回这一行（R6）。
	SourceLineNo int `json:"source_line_no"`
}

// SymptomClass 技术症状类：事件码族归并后的分组键。
type SymptomClass struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	SecurityClass string `json:"security_class"`
	Advice        string `json:"advice"`
}

// Evidence 一条可点回源行的引用证据（R6）：历史工单号 + 源文件物理行号 + 原文片段。
type Evidence struct {
	TicketID string `json:"ticket_id"`
	LineNo   int    `json:"line_no"`
	Snippet  string `json:"snippet"`
}

// Cluster 症状簇：一批失败事件按事件码族 + 终端域 + 时间窗 + 原话语义归并的结果。
// 簇 ID 由成员内容摘要派生，同一批次重跑稳定不变（供幂等键 R7 使用）。
type Cluster struct {
	ID            string       `json:"id"`
	SymptomClass  string       `json:"symptom_class"`
	SecurityClass string       `json:"security_class"`
	Members       []AuditEvent `json:"members"`
	Count         int          `json:"count"`
	AccountCount  int          `json:"account_count"`
	TerminalCount int          `json:"terminal_count"`
	FirstTS       string       `json:"first_ts"`
	LastTS        string       `json:"last_ts"`
	SpanSeconds   int64        `json:"span_seconds"`
	SemanticUsed  bool         `json:"semantic_used"`
	SourceClass   string       `json:"source_class"`
	// Status 状态机四态之一（TaskNewId / TaskPendingId / TaskAnsweredId / TaskArchivedId）。
	Status string `json:"status"`
	// AccountSharedSuspect R4 并发共用独立簇标记。
	AccountSharedSuspect bool `json:"account_shared_suspect"`
}

// Answer 一条带引用的答复：三个最可能原因 + 一句可粘贴回复 + 引用块。
type Answer struct {
	ClusterID              string     `json:"cluster_id"`
	Reasons                []string   `json:"reasons"`
	Reply                  string     `json:"reply"`
	Evidence               []Evidence `json:"evidence"`
	SourceClass            string     `json:"source_class"`
	Uncertain              bool       `json:"uncertain"`
	NeedsLocalConfirmation bool       `json:"needs_local_confirmation"`
	Candidates             []string   `json:"candidates"`
	TransferHint           string     `json:"transfer_hint"`
	AnswerSource           string     `json:"answer_source"`
	DroppedSteps           int        `json:"dropped_steps"`
	CitationFailed         bool       `json:"citation_failed"`
	DegradedReason         string     `json:"degraded_reason"`
}

// 症状簇状态机四态（R3：程序不得自动推进，模型输出永不改业务状态）。
const (
	TaskNewId      = "新建"
	TaskPendingId  = "待确认"
	TaskAnsweredId = "已答复"
	TaskArchivedId = "已归档"
)

// 四路分流桶（每条事件只进一个桶，总和守恒）。
const (
	BucketCluster  = "cluster"
	BucketRejected = "rejected"
	BucketUnmapped = "unmapped"
	BucketNormal   = "normal"
)

// 判定来源类（与 tests/gold 的 SourceClasses 取值一致；此处定义避免核心包反向依赖测试包）。
const (
	SourceAuditLog        = "audit_log"
	SourceAuditPlusTicket = "audit_plus_ticket"
	SourceUnmapped        = "unmapped"
	SourceRejected        = "rejected"
	SourceUncertain       = "uncertain"
	SourceNeedsLocalConfirmation = "needs_local_confirmation"
	SourceNormal          = "normal"
)

// answer_source 取值：模型生成 / 检索降级直出。
const (
	AnswerSourceModel         = "model"
	AnswerSourceRetrievalOnly = "retrieval_only"
)

// 模型调用错误分类（unreachable / timeout / protocol_error / schema_error）。
const (
	ErrClassUnreachable  = "unreachable"
	ErrClassTimeout      = "timeout"
	ErrClassProtocol     = "protocol_error"
	ErrClassSchema       = "schema_error"
	ErrClassNone         = ""
)

// NormalizeEventCode 事件码归一：去空白、大写，并把连字符与空白统一成下划线。
// 字面精确匹配表与事件码映射表共用同一把尺子，
// CAS-TICKET-EXPIRED / cas ticket expired / cas_ticket_expired 视为同一个码。
func NormalizeEventCode(code string) string {
	code = strings.TrimSpace(code)
	code = strings.ReplaceAll(code, "-", "_")
	code = strings.ReplaceAll(code, " ", "_")
	return strings.ToUpper(code)
}

// MaskIP 把 IP 末段置 0，用于对外产物（R8）：10.24.7.31 → 10.24.7.0。
// 非 IP 文本原样返回，不猜测结构。
func MaskIP(ip string) string {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		return ""
	}
	last := strings.LastIndex(ip, ".")
	if last < 0 || last == len(ip)-1 {
		return ip
	}
	return ip[:last+1] + "0"
}
