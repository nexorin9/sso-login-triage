// Package gold 载入并校验金标准夹具（tests/gold/cases.jsonl）。
//
// 纪律（本包是「先出题、后写规则」的锚）：
//   - 金标准是人工逐条拟制的标注，不由判定规则生成器产出；
//   - 判定内核必须在本包校验通过之后才允许实现；
//   - 规则若与金标准不一致，以金标准为准：改规则，不改标注。
//
// 详细的标注规范、角色分工、仲裁流程与负样本收录标准见同目录 README.md；
// 人工基线口径与标注一致性统计见同目录 baseline.md。
package gold

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
)

// Event 一条统一身份登录审计事件，字段与 internal/model.AuditEvent 一致。
type Event struct {
	Timestamp    string `json:"timestamp"`
	AccountID    string `json:"account_id"`
	ClientIP     string `json:"client_ip"`
	TerminalID   string `json:"terminal_id"`
	EventCode    string `json:"event_code"`
	Outcome      string `json:"outcome"`
	RawMessage   string `json:"raw_message"`
	SourceLineNo int    `json:"source_line_no"`
}

// Input 一条标注单元的输入：一段流水 + 一线原话。
type Input struct {
	Event Event `json:"event"`
	// RawSay 一线原话：报障群里同事说的原话（含科室与口语），是语义归簇的主要线索。
	RawSay string `json:"一线原话"`
}

// Case 一条人工标注样例。
type Case struct {
	CaseID string `json:"case_id"`
	Input  Input  `json:"input"`
	// ExpectedCluster 期望归属的技术症状类；「不应归簇」的样例一律为空串。
	ExpectedCluster string `json:"expected_cluster"`
	// ExpectedSourceClass 判定来源类，见 SourceClasses。
	ExpectedSourceClass string `json:"expected_source_class"`
	// ExpectedBasis 判定依据：命中了哪条规则、哪份映射表、哪句原话。
	ExpectedBasis string `json:"expected_basis"`
	// ExpectedCandidates 两类均可解释时给出的两个候选（uncertain / needs_local_confirmation）。
	ExpectedCandidates []string `json:"expected_candidates"`
	// IsNegative 是否负样本（不该产出普通症状簇答复）。
	IsNegative bool `json:"is_negative"`
	// NegativeKind 负样本子类；正样本为空串。
	NegativeKind string `json:"negative_kind"`
	// Annotator 标注人角色代号：support-a / support-b / vendor-eng。
	Annotator string `json:"annotator"`
	// Agreement 一致性：2of2（两人一致）或 2of3_arbitrated（分歧由第三人仲裁）。
	Agreement string `json:"agreement"`
}

// SourceClasses 判定来源类的取值与含义。
const (
	// SourceAuditLog 仅凭审计流水的确定性字段即可判定。
	SourceAuditLog = "audit_log"
	// SourceAuditPlusTicket 需结合历史工单处置佐证。
	SourceAuditPlusTicket = "audit_plus_ticket"
	// SourceUnmapped 事件码未映射，应入 unmapped 桶交人工（R10）。
	SourceUnmapped = "unmapped"
	// SourceRejected 实体绑定不成立或歧义，应拒判（R5 / R4）。
	SourceRejected = "rejected"
	// SourceUncertain 两类均可解释，应给两个候选并标 uncertain，不下结论。
	SourceUncertain = "uncertain"
	// SourceNeedsLocalConfirmation 跨科室同义，保留候选簇并标 needs_local_confirmation。
	SourceNeedsLocalConfirmation = "needs_local_confirmation"
	// SourceNormal 非登录失败事件，进 normal 桶。
	SourceNormal = "normal"
)

// NegativeKind 负样本子类取值。
const (
	KindUnmapped        = "unmapped_event_code"
	KindAmbiguousAcct   = "ambiguous_account"
	KindMultiAcctOnTerm = "multi_account_on_terminal"
	KindConcurrentShare = "concurrent_shared_account"
	KindConfusable      = "confusable_boundary"
	KindCrossDept       = "cross_dept_synonym"
	KindNormalMixedIn   = "normal_login_mixed_in"
)

// SharedSuspectCluster 并发共用样例的期望簇名（R4 独立簇，不并入普通症状簇）。
const SharedSuspectCluster = "account_shared_suspect"

// sourceClasses 合法来源类集合。
var sourceClasses = map[string]bool{
	SourceAuditLog:               true,
	SourceAuditPlusTicket:        true,
	SourceUnmapped:               true,
	SourceRejected:               true,
	SourceUncertain:              true,
	SourceNeedsLocalConfirmation: true,
	SourceNormal:                 true,
}

// negativeKinds 合法负样本子类集合。
var negativeKinds = map[string]bool{
	KindUnmapped:        true,
	KindAmbiguousAcct:   true,
	KindMultiAcctOnTerm: true,
	KindConcurrentShare: true,
	KindConfusable:      true,
	KindCrossDept:       true,
	KindNormalMixedIn:   true,
}

// SymptomClasses 金标准使用的症状类词表（院内口径）。
//
// 这张表是标注口径的 SSOT：configs/cluster_map.yaml 的 symptom_class 必须与之一致。
// 若后续调整命名，须同步改金标准并重跑本包测试——规则服从标注，不反过来。
var SymptomClasses = map[string]string{
	"password_error":        "",
	"account_locked":        "account_anomaly",
	"cas_ticket_expired":    "",
	"cas_validate_fail":     "",
	"session_timeout":       "",
	"captcha_failed":        "",
	"credential_misuse":     "credential_misuse",
	"unauthorized":          "unauthorized",
	"device_not_authorized": "",
}

// kindMinimum 各负样本子类的最少条数（防止负样本被悄悄稀释）。
var kindMinimum = map[string]int{
	KindUnmapped:        8,
	KindAmbiguousAcct:   2,
	KindMultiAcctOnTerm: 2,
	KindConcurrentShare: 2,
	KindConfusable:      8,
	KindCrossDept:       8,
	KindNormalMixedIn:   4,
}

// MinCases 金标准最少规模。
const MinCases = 60

// MinNegativeRatio 负样本最少占比。
const MinNegativeRatio = 0.50

// LoadCases 读取 cases.jsonl。空行跳过；任一行解析失败即报错并指出行号。
func LoadCases(path string) ([]Case, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取金标准夹具失败 %q：%w", path, err)
	}
	var cases []Case
	for i, line := range strings.Split(string(raw), "\n") {
		lineNo := i + 1
		if strings.TrimSpace(line) == "" {
			continue
		}
		var c Case
		if err := json.Unmarshal([]byte(line), &c); err != nil {
			return nil, fmt.Errorf("金标准夹具 %q 第 %d 行解析失败：%w", path, lineNo, err)
		}
		cases = append(cases, c)
	}
	if len(cases) == 0 {
		return nil, fmt.Errorf("金标准夹具 %q 为空", path)
	}
	return cases, nil
}

// Validate 校验金标准夹具的结构约束。任一条不满足即返回错误——
// 缺一条就是缺一条，不给「差不多齐了」的假通过。
func Validate(cases []Case) error {
	if len(cases) < MinCases {
		return fmt.Errorf("金标准规模不足：%d 例，门槛 %d 例", len(cases), MinCases)
	}

	negatives := 0
	kinds := map[string]int{}
	seen := map[string]bool{}

	for _, c := range cases {
		if strings.TrimSpace(c.CaseID) == "" {
			return fmt.Errorf("存在 case_id 为空的样例")
		}
		if seen[c.CaseID] {
			return fmt.Errorf("case_id 重复：%s", c.CaseID)
		}
		seen[c.CaseID] = true

		// 必填字段：留空即视为标注不完整。
		required := []struct {
			name string
			val  string
		}{
			{"input.event.timestamp", c.Input.Event.Timestamp},
			{"input.event.event_code", c.Input.Event.EventCode},
			{"input.event.outcome", c.Input.Event.Outcome},
			{"input.一线原话", c.Input.RawSay},
			{"expected_source_class", c.ExpectedSourceClass},
			{"expected_basis", c.ExpectedBasis},
			{"annotator", c.Annotator},
			{"agreement", c.Agreement},
		}
		for _, r := range required {
			if strings.TrimSpace(r.val) == "" {
				return fmt.Errorf("%s：字段 %s 为空", c.CaseID, r.name)
			}
		}

		if !sourceClasses[c.ExpectedSourceClass] {
			return fmt.Errorf("%s：expected_source_class 取值非法 %q", c.CaseID, c.ExpectedSourceClass)
		}

		// 账号主键：仅「账号主键歧义」样例允许为空或含多个账号（R5 的两种拒判面）。
		if c.NegativeKind == KindAmbiguousAcct {
			if strings.TrimSpace(c.Input.Event.AccountID) != "" &&
				!strings.ContainsAny(c.Input.Event.AccountID, ";|,") {
				return fmt.Errorf("%s：账号歧义样例的 account_id 既非空也无多账号分隔符 %q",
					c.CaseID, c.Input.Event.AccountID)
			}
		} else if strings.TrimSpace(c.Input.Event.AccountID) == "" {
			return fmt.Errorf("%s：account_id 为空（仅账号歧义样例允许为空）", c.CaseID)
		}

		// 负样本标记与来源类必须自洽。
		expectNegative := c.ExpectedSourceClass != SourceAuditLog && c.ExpectedSourceClass != SourceAuditPlusTicket
		if c.IsNegative != expectNegative {
			return fmt.Errorf("%s：is_negative=%v 与 expected_source_class=%q 不自洽",
				c.CaseID, c.IsNegative, c.ExpectedSourceClass)
		}
		if c.IsNegative {
			negatives++
			if !negativeKinds[c.NegativeKind] {
				return fmt.Errorf("%s：negative_kind 取值非法 %q", c.CaseID, c.NegativeKind)
			}
			kinds[c.NegativeKind]++
		} else if c.NegativeKind != "" {
			return fmt.Errorf("%s：正样例不应带 negative_kind %q", c.CaseID, c.NegativeKind)
		}

		// 期望簇与来源类的对应关系。
		switch c.ExpectedSourceClass {
		case SourceAuditLog, SourceAuditPlusTicket:
			if c.ExpectedCluster == "" {
				return fmt.Errorf("%s：可判定的样例必须给出 expected_cluster", c.CaseID)
			}
			if _, ok := SymptomClasses[c.ExpectedCluster]; !ok {
				return fmt.Errorf("%s：expected_cluster %q 不在症状类词表内", c.CaseID, c.ExpectedCluster)
			}
			if len(c.ExpectedCandidates) != 0 {
				return fmt.Errorf("%s：可判定的样例不应给候选集", c.CaseID)
			}
		case SourceRejected:
			if c.NegativeKind == KindConcurrentShare {
				if c.ExpectedCluster != SharedSuspectCluster {
					return fmt.Errorf("%s：并发共用样例的 expected_cluster 应为 %q，实际 %q",
						c.CaseID, SharedSuspectCluster, c.ExpectedCluster)
				}
			} else if c.ExpectedCluster != "" {
				return fmt.Errorf("%s：拒判样例不应归入症状簇，实际 %q", c.CaseID, c.ExpectedCluster)
			}
		default:
			if c.ExpectedCluster != "" {
				return fmt.Errorf("%s：%s 类样例不应归入症状簇，实际 %q",
					c.CaseID, c.ExpectedSourceClass, c.ExpectedCluster)
			}
		}

		// 候选集只在两类「不下结论」的样例里出现，且至少两个候选。
		wantCandidates := c.ExpectedSourceClass == SourceUncertain || c.ExpectedSourceClass == SourceNeedsLocalConfirmation
		if wantCandidates && len(c.ExpectedCandidates) < 2 {
			return fmt.Errorf("%s：%s 类样例必须给出至少两个候选，实际 %d 个",
				c.CaseID, c.ExpectedSourceClass, len(c.ExpectedCandidates))
		}
		if !wantCandidates && len(c.ExpectedCandidates) != 0 {
			return fmt.Errorf("%s：不应出现候选集的样例带了 %d 个候选",
				c.CaseID, len(c.ExpectedCandidates))
		}
		for _, cand := range c.ExpectedCandidates {
			if _, ok := SymptomClasses[cand]; !ok {
				return fmt.Errorf("%s：候选 %q 不在症状类词表内", c.CaseID, cand)
			}
		}

		// 行号锚点必须落在归档快照的有效范围内。
		if c.Input.Event.SourceLineNo <= 1 {
			return fmt.Errorf("%s：source_line_no 必须大于 1（第 1 行是表头），实际 %d",
				c.CaseID, c.Input.Event.SourceLineNo)
		}
	}

	ratio := float64(negatives) / float64(len(cases))
	if ratio < MinNegativeRatio {
		return fmt.Errorf("负样本占比不足：%.3f（%d/%d），门槛 %.2f",
			ratio, negatives, len(cases), MinNegativeRatio)
	}
	for kind, min := range kindMinimum {
		if kinds[kind] < min {
			return fmt.Errorf("负样本子类 %q 只有 %d 条，门槛 %d 条", kind, kinds[kind], min)
		}
	}
	return nil
}

// KindCounts 统计各负样本子类的条数。
func KindCounts(cases []Case) map[string]int {
	out := map[string]int{}
	for _, c := range cases {
		if c.NegativeKind != "" {
			out[c.NegativeKind]++
		}
	}
	return out
}

// SnapshotRow 归档快照的一行：标注人当时看到的那条流水。
type SnapshotRow struct {
	LineNo  int
	Event   Event
	RawText string
}

// snapshotAliases 归档快照的列名变体（与院内取数的列名变体同源）。
var snapshotAliases = map[string][]string{
	"timestamp":   {"timestamp", "time", "event_time", "occur_time", "log_time"},
	"account_id":  {"account", "user", "acct", "account_id", "username", "login_name"},
	"client_ip":   {"client_ip", "ip", "src_ip", "clientip", "ip_address"},
	"terminal_id": {"terminal_id", "terminal", "device_id", "device", "term", "asset_no"},
	"event_code":  {"event_code", "code", "eventid", "event_id", "error_code", "errcode"},
	"outcome":     {"outcome", "result", "status", "resultcode"},
	"raw_message": {"raw_message", "message", "msg", "detail", "description"},
}

// LoadSnapshot 读取归档快照 CSV，返回带物理行号的行。
// 行号从 1 起，表头是第 1 行，首条数据是第 2 行——与答复引用用的 source_line_no 对齐。
func LoadSnapshot(path string) ([]SnapshotRow, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("读取归档快照失败 %q：%w", path, err)
	}
	defer f.Close()

	r := csv.NewReader(f)
	r.FieldsPerRecord = -1
	records, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("解析归档快照失败 %q：%w", path, err)
	}
	if len(records) < 2 {
		return nil, fmt.Errorf("归档快照 %q 没有数据行", path)
	}

	header := records[0]
	idx := map[string]int{}
	for field, aliases := range snapshotAliases {
		for _, alias := range aliases {
			for i, h := range header {
				if normalizeHeader(h) == normalizeHeader(alias) {
					if _, taken := idx[field]; !taken {
						idx[field] = i
					}
					break
				}
			}
			if _, ok := idx[field]; ok {
				break
			}
		}
	}
	for _, field := range []string{"timestamp", "account_id", "event_code"} {
		if _, ok := idx[field]; !ok {
			return nil, fmt.Errorf("归档快照 %q 缺少列 %s", path, field)
		}
	}

	rows := make([]SnapshotRow, 0, len(records)-1)
	for i, rec := range records[1:] {
		if len(rec) == 0 {
			continue
		}
		cell := func(field string) string {
			idx, ok := idx[field]
			if !ok || idx >= len(rec) {
				return ""
			}
			return rec[idx]
		}
		rows = append(rows, SnapshotRow{
			LineNo: i + 2,
			Event: Event{
				Timestamp:  cell("timestamp"),
				AccountID:  cell("account_id"),
				ClientIP:   cell("client_ip"),
				TerminalID: cell("terminal_id"),
				EventCode:  cell("event_code"),
				Outcome:    cell("outcome"),
				RawMessage: cell("raw_message"),
			},
		})
	}
	return rows, nil
}

// AccountsOnTerminal 统计快照里每个终端对应的账号集合。
func AccountsOnTerminal(rows []SnapshotRow) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, row := range rows {
		term := strings.TrimSpace(row.Event.TerminalID)
		if term == "" {
			continue
		}
		if out[term] == nil {
			out[term] = map[string]bool{}
		}
		out[term][strings.TrimSpace(row.Event.AccountID)] = true
	}
	return out
}

// SortKinds 把子类计数按名称排序，便于报告稳定输出。
func SortKinds(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// normalizeHeader 表头归一：去空白、转小写、去下划线与连字符。
func normalizeHeader(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "　", "")
	s = strings.ToLower(s)
	s = strings.ReplaceAll(s, "_", "")
	s = strings.ReplaceAll(s, "-", "")
	return strings.TrimSpace(s)
}
