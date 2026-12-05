// Package classify · 实体绑定与拒判 R4/R5（Task 28）。
//
// R5（依据 国卫医发〔2018〕8号 首诊负责制度「严禁将床号作为身份查对的标识」机制同构迁移）：
// 主键 = account_id，terminal_id 仅次键；同终端多账号 → 拒判；空账号 → 拒判。
// R4（依据 国务院令第735号「防止他人冒名使用」机制同构迁移）：
// 同账号在时间窗内 ≥2 个不同终端成功认证 → 标 account_shared_suspect 独立成簇。
// 阈值（≥2 终端、时间窗）从 cluster_map.yaml 读，不硬编码。
package classify

import (
	"sort"
	"strings"
	"time"

	"sso-login-triage/internal/model"
)

// EntityResult 实体绑定检查结果。
type EntityResult struct {
	Accepted   []model.AuditEvent  `json:"accepted"`
	Rejected   []model.AuditEvent  `json:"rejected"`
	RejectReasons map[int]string   `json:"reject_reasons"` // source_line_no → 理由
	Shared     []model.AuditEvent  `json:"shared"`        // R4 疑似共用事件（独立成簇）
	SharedAccounts []string        `json:"shared_accounts"`
}

// CheckEntities 实体绑定与拒判。
func CheckEntities(events []model.AuditEvent, cfg TunableConfig) *EntityResult {
	res := &EntityResult{
		Accepted: []model.AuditEvent{}, Rejected: []model.AuditEvent{},
		RejectReasons: map[int]string{}, Shared: []model.AuditEvent{}, SharedAccounts: []string{},
	}
	// 终端 → 账号集合（R5：同终端多账号拒判）。
	termAccounts := map[string]map[string]bool{}
	for _, ev := range events {
		t := strings.TrimSpace(ev.TerminalID)
		if t == "" {
			continue
		}
		if termAccounts[t] == nil {
			termAccounts[t] = map[string]bool{}
		}
		termAccounts[t][strings.TrimSpace(ev.AccountID)] = true
	}
	multiAccountTerms := map[string]bool{}
	for t, accts := range termAccounts {
		if len(accts) > 1 {
			multiAccountTerms[t] = true
		}
	}

	// 账号 → 成功认证终端集合（R4）。
	acctTerminals := map[string]map[string][]time.Time{}
	window := time.Duration(cfg.ConcurrentWindowMinutes) * time.Minute
	if window <= 0 {
		window = 10 * time.Minute
	}
	minTerms := cfg.ConcurrentMinTerminals
	if minTerms <= 0 {
		minTerms = 2
	}
	for _, ev := range events {
		if !isSuccess(ev.Outcome) {
			continue
		}
		acct := strings.TrimSpace(ev.AccountID)
		if acct == "" {
			continue
		}
		ts, err := time.Parse(time.RFC3339, ev.Timestamp)
		if err != nil {
			continue
		}
		if acctTerminals[acct] == nil {
			acctTerminals[acct] = map[string][]time.Time{}
		}
		acctTerminals[acct][ev.TerminalID] = append(acctTerminals[acct][ev.TerminalID], ts)
	}
	sharedAccounts := map[string]bool{}
	for acct, terms := range acctTerminals {
		if len(terms) < minTerms {
			continue
		}
		// 检查是否在时间窗内有 ≥minTerms 个不同终端。
		if concurrentInWindow(terms, window, minTerms) {
			sharedAccounts[acct] = true
		}
	}

	for _, ev := range events {
		acct := strings.TrimSpace(ev.AccountID)
		term := strings.TrimSpace(ev.TerminalID)
		switch {
		case acct == "" || strings.ContainsAny(acct, ";|,"):
			res.Rejected = append(res.Rejected, ev)
			res.RejectReasons[ev.SourceLineNo] = "R5：账号主键为空或多账号混入，拒判不猜"
		case multiAccountTerms[term]:
			res.Rejected = append(res.Rejected, ev)
			res.RejectReasons[ev.SourceLineNo] = "R5：同一终端映射多账号，拒判不猜"
		case sharedAccounts[acct]:
			res.Shared = append(res.Shared, ev)
		default:
			res.Accepted = append(res.Accepted, ev)
		}
	}
	for a := range sharedAccounts {
		res.SharedAccounts = append(res.SharedAccounts, a)
	}
	sort.Strings(res.SharedAccounts)
	return res
}

// concurrentInWindow 时间窗内是否有 ≥minTerms 个不同终端各至少一次成功认证。
func concurrentInWindow(terms map[string][]time.Time, window time.Duration, minTerms int) bool {
	type hit struct{ term string; ts time.Time }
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

func isSuccess(outcome string) bool {
	return strings.EqualFold(strings.TrimSpace(outcome), "SUCCESS") || strings.EqualFold(strings.TrimSpace(outcome), "OK")
}
