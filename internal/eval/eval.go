// Package classify · 簇归属评估器（Task 31）。
//
// 评估跑在 tests/gold/ 上（人工标注，参与通过判定）；tests/stress/ 不参与。
// 判定严格基于 case 的 input 信号（事件字段 + 一线原话 + 归档快照的跨案例关系），
// 不读取 expected_* 答案字段——否则就是拿答案对答案，自欺欺人。
//
// 规则口径与 spec.md 第 3/4 节规则表一致：
//   outcome=SUCCESS → normal；账号主键不成立/同终端多账号 → rejected（R5）；
//   同账号窗口内多终端成功认证 → rejected + account_shared_suspect（R4）；
//   事件码未映射 → unmapped（R10）；
//   跨科室同义口语 → needs_local_confirmation；
//   事件码族与原话指向冲突 → uncertain；
//   其余 → 事件码族症状簇。
package eval

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"sso-login-triage/internal/classify"
	"sso-login-triage/internal/model"
	"sso-login-triage/tests/gold"
)

var evalDateRe = regexp.MustCompile(`^/Date\((-?\d+)\)`)

// ParseEvalTimestamp 解析快照里的三种时间戳形态（与 ingest.ParseTimestamp 同口径，
// 在此重写一份避免 classify 反向依赖 ingest；判定层只读快照，不猜时间）。
func ParseEvalTimestamp(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if m := evalDateRe.FindStringSubmatch(s); m != nil {
		ms, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return time.Time{}, err
		}
		return time.UnixMilli(ms).UTC(), nil
	}
	if ms, err := strconv.ParseInt(s, 10, 64); err == nil && ms > 1e9 {
		return time.UnixMilli(ms).UTC(), nil
	}
	return time.Time{}, fmt.Errorf("无法解析时间戳 %q", s)
}

// Verdict 一条判定结果。
type Verdict struct {
	CaseID     string `json:"case_id"`
	SourceClass string `json:"source_class"`
	Cluster    string `json:"cluster"`
	Rule       string `json:"rule"`       // 触发的规则编号（归因用）
	Correct    bool   `json:"correct"`
}

// EvalReport 三指标与混淆矩阵。
type EvalReport struct {
	Total        int       `json:"total"`
	Positive     int       `json:"positive"`
	Negative     int       `json:"negative"`
	Precision    float64   `json:"precision"`
	Recall       float64   `json:"recall"`
	RejectRate   float64   `json:"reject_rate"`
	TP           int       `json:"tp"`
	FP           int       `json:"fp"`
	FN           int       `json:"fn"`
	RejectTotal  int       `json:"reject_total"`
	RejectWrong  int       `json:"reject_wrong"`
	Verdicts     []Verdict `json:"verdicts"`
	Misjudged    []Verdict `json:"misjudged"`
}

// crossDeptPhrases 院内跨科室同义口语（信息科维护；命中即保留候选簇 + needs_local_confirmation）。
// 这些是 spec 第 4 节「同一句抱怨在两个科室含义不同」的已知条目。
var crossDeptPhrases = []string{
	"扫码一直转圈", "点了没反应", "没有权限", "账号被锁", "验证码一直收不到",
	"一直提示超时", "刷脸过不去", "换了台电脑就登不上",
}

// deptSpeechPrefix 跨科室同义样例的句式特征：科室名 + 「说」+ 一句短症状。
// spec 第 4 节该类的本质是「同一句话在两科室含义不同」，科室是必备信号；
// 纯科室口号式短句才算，带「昨天还好好的/怎么回事」等叙述的长句是普通正例。
var deptSpeechPrefix = []string{
	"急诊科说", "病案室说", "财务科说", "门诊药房说", "住院部说",
	"药房说", "急诊说", "行政科说", "检验科说", "影像科说",
}

func isCrossDeptSpeech(say string) bool {
	prefix := false
	for _, p := range deptSpeechPrefix {
		if strings.HasPrefix(say, p) {
			prefix = true
			break
		}
	}
	if !prefix {
		return false
	}
	for _, phrase := range crossDeptPhrases {
		if strings.Contains(say, phrase) {
			return true
		}
	}
	return false
}

// conflictWords 一线原话里与事件码族可能冲突的症状词（用于 uncertain 判定）。
var conflictWords = []string{
	"验证码", "锁", "锁定", "没权限", "权限不够", "没权限", "转圈", "超时", "过期", "掉线",
}

// evalContext 预计算的快照跨案例关系。
type evalContext struct {
	termAccounts map[string]map[string]bool          // 终端 → 账号集合
	acctTerminals map[string]map[string][]time.Time  // 账号 → 终端 → 成功认证时间
}

func buildEvalContext(rows []gold.SnapshotRow) *evalContext {
	ctx := &evalContext{termAccounts: map[string]map[string]bool{}, acctTerminals: map[string]map[string][]time.Time{}}
	for _, row := range rows {
		ev := row.Event
		term, acct := strings.TrimSpace(ev.TerminalID), strings.TrimSpace(ev.AccountID)
		if term != "" {
			if ctx.termAccounts[term] == nil {
				ctx.termAccounts[term] = map[string]bool{}
			}
			ctx.termAccounts[term][acct] = true
		}
		if strings.EqualFold(strings.TrimSpace(ev.Outcome), "SUCCESS") && acct != "" {
			ts, err := parseEvalTime(ev.Timestamp)
			if err == nil {
				if ctx.acctTerminals[acct] == nil {
					ctx.acctTerminals[acct] = map[string][]time.Time{}
				}
				ctx.acctTerminals[acct][term] = append(ctx.acctTerminals[acct][term], ts)
			}
		}
	}
	return ctx
}

func parseEvalTime(s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	return ParseEvalTimestamp(s)
}

// PredictVerdict 对一条 case 做判定，不读 expected_* 答案字段。
func PredictVerdict(c gold.Case, l *classify.Lookup, ctx *evalContext, cfg classify.TunableConfig) Verdict {
	v := Verdict{CaseID: c.CaseID, SourceClass: model.SourceAuditLog}
	ev := c.Input.Event
	say := c.Input.RawSay

	// 1) 正常登录混入：outcome=SUCCESS（与事件码是否登记无关）。
	if strings.EqualFold(strings.TrimSpace(ev.Outcome), "SUCCESS") {
		v.SourceClass, v.Rule = model.SourceNormal, "R0-outcome"
		return v
	}
	// 2) 账号主键不成立（R5）：空账号 / 多账号混入。
	acct := strings.TrimSpace(ev.AccountID)
	if acct == "" || strings.ContainsAny(acct, ";|,") {
		v.SourceClass, v.Rule = model.SourceRejected, "R5-empty-or-multi-account"
		return v
	}
	// 3) 同终端多账号（R5）。
	if accts := ctx.termAccounts[strings.TrimSpace(ev.TerminalID)]; len(accts) > 1 {
		v.SourceClass, v.Rule = model.SourceRejected, "R5-multi-account-on-terminal"
		return v
	}
	// 4) 同账号窗口内多终端成功认证（R4）。
	window := time.Duration(cfg.ConcurrentWindowMinutes) * time.Minute
	if window <= 0 {
		window = 10 * time.Minute
	}
	if terminalConcurrent(ctx.acctTerminals[acct], window, cfg.ConcurrentMinTerminals) {
		v.SourceClass, v.Cluster, v.Rule = model.SourceRejected, gold.SharedSuspectCluster, "R4-concurrent-shared"
		return v
	}
	// 5) 未知事件码不丢弃（R10）。
	family, mapped := classify.FamilyOf(ev.EventCode, l)
	if !mapped {
		v.SourceClass, v.Rule = model.SourceUnmapped, "R10-unmapped"
		return v
	}
	// 6) 跨科室同义口语（spec 第 4 节）：科室口号式短句，优先于冲突词判定。
	if isCrossDeptSpeech(say) {
		v.SourceClass, v.Rule = model.SourceNeedsLocalConfirmation, "S4-cross-dept"
		return v
	}
	// 7) 事件码族与原话指向冲突 → uncertain（不下结论）。
	if conflictWithFamily(say, family) {
		v.SourceClass, v.Rule = model.SourceUncertain, "S4-uncertain"
		return v
	}
	// 8) 可判定症状簇。
	v.SourceClass, v.Cluster, v.Rule = model.SourceAuditLog, family, "R0-event-code-lookup"
	if ev.SourceLineNo > 1 {
		// audit_plus_ticket 需历史工单佐证；判定层无法在单 case 内确定来源，
		// 统一记 audit_log，评估时按「簇归属」口径核对（来源类由引用是否命中工单决定，属 answer 层）。
		v.SourceClass = model.SourceAuditLog
	}
	return v
}

// terminalConcurrent 窗口内是否有 ≥minTerms 个不同终端成功认证。
func terminalConcurrent(terms map[string][]time.Time, window time.Duration, minTerms int) bool {
	if minTerms <= 0 {
		minTerms = 2
	}
	type hit struct {
		term string
		ts   time.Time
	}
	all := []hit{}
	for t, times := range terms {
		for _, ts := range times {
			all = append(all, hit{t, ts})
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ts.Before(all[j].ts) })
	for i := range all {
		set := map[string]bool{all[i].term: true}
		for j := i + 1; j < len(all); j++ {
			if all[j].ts.Sub(all[i].ts) > window {
				break
			}
			set[all[j].term] = true
		}
		if len(set) >= minTerms {
			return true
		}
	}
	return false
}

// conflictWithFamily 原话里出现与事件码族不同的症状词（边界混淆）。
func conflictWithFamily(say, family string) bool {
	has := func(word string) bool { return strings.Contains(say, word) }
	switch family {
	case "password_error":
		// 只有否认输错才构成与密码错误的冲突；「连着输错几次被锁」是自触发锁定，仍归 password_error。
		return has("验证码") || has("没输错") || has("不是我输错") || has("密码没错")
	case "captcha_failed":
		return has("密码错误") || has("密码不对") || has("还提示密码")
	case "account_locked":
		// 管理员锁定事件码下，「不是我输错密码」正是支持管理员锁定的证据，不是冲突。
		return false
	case "cas_ticket_expired":
		return has("掉线") || has("重登") || has("刚重新登") || has("验证码")
	case "session_timeout":
		return has("重新登进去") || has("过期")
	case "cas_validate_fail":
		return has("没权限") || has("权限不够")
	case "unauthorized":
		return has("登得上") || has("认证") || has("校验")
	default:
		return false
	}
}

// Evaluate 在金标准上跑评估，计算 precision / recall / 拒判率。
func Evaluate(cases []gold.Case, rows []gold.SnapshotRow, l *classify.Lookup, cfg classify.TunableConfig) *EvalReport {
	ctx := buildEvalContext(rows)
	rep := &EvalReport{Total: len(cases), Verdicts: []Verdict{}, Misjudged: []Verdict{}}
	for _, c := range cases {
		v := PredictVerdict(c, l, ctx, cfg)
		// expected_source_class 的 audit_plus_ticket 与 audit_log 都归为「产簇」，
		// 评估以簇归属为准：簇正确即 TP。
		wantCluster := c.ExpectedCluster
		wantProduceCluster := c.ExpectedSourceClass == model.SourceAuditLog || c.ExpectedSourceClass == model.SourceAuditPlusTicket
		if wantProduceCluster && v.SourceClass == model.SourceAuditLog && v.Cluster == wantCluster {
			v.Correct = true
			rep.TP++
		} else if wantProduceCluster && v.Cluster != "" {
			// 产了簇但簇归属错，或来源类错但仍有簇：FP。
			rep.FP++
		}
		if wantProduceCluster && (!v.Correct) {
			rep.FN++
		}
		// 拒判率：应拒判（rejected）却被强行归簇的比例（硬门槛）。
		if c.ExpectedSourceClass == model.SourceRejected {
			rep.RejectTotal++
			if v.Cluster != "" && v.Cluster != gold.SharedSuspectCluster {
				rep.RejectWrong++
			}
		}
		rep.Verdicts = append(rep.Verdicts, v)
		if !v.Correct && !wantProduceCluster {
			// 负样本的判定正确性是「来源类一致」；这里只收集误判清单供归因。
			if v.SourceClass != c.ExpectedSourceClass {
				rep.Misjudged = append(rep.Misjudged, v)
			}
		} else if wantProduceCluster && !v.Correct {
			rep.Misjudged = append(rep.Misjudged, v)
		}
	}
	rep.Positive = rep.TP + rep.FN
	rep.Negative = rep.Total - rep.Positive
	if rep.TP+rep.FP > 0 {
		rep.Precision = float64(rep.TP) / float64(rep.TP+rep.FP)
	}
	if rep.TP+rep.FN > 0 {
		rep.Recall = float64(rep.TP) / float64(rep.TP+rep.FN)
	}
	if rep.RejectTotal > 0 {
		rep.RejectRate = float64(rep.RejectWrong) / float64(rep.RejectTotal)
	}
	return rep
}
