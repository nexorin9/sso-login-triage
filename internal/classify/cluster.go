// Package classify · 簇归并算法（Task 26）。
//
// 把一批失败事件聚成可答复的症状簇：主键是事件码族，再按终端域、时间窗、原话语义归并。
// 簇内记录事件条数、时间跨度、参与账号数、涉及终端数——判断「是否大范围故障」与「多账号风险」的依据。
// 簇 ID 由成员内容摘要派生（不含运行时刻），同一批次重跑稳定（供幂等键 R7）。
package classify

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	"sso-login-triage/internal/model"
	"sso-login-triage/internal/normalize"
)

// ClusterOptions 簇归并选项。
type ClusterOptions struct {
	WindowMinutes int // 时间窗（分钟），从映射表读
	Lookup        *Lookup
}

// ClusterBatch 把事件归并成簇。
func ClusterBatch(events []model.AuditEvent, opts ClusterOptions) []model.Cluster {
	window := opts.WindowMinutes
	if window <= 0 {
		window = 30
	}
	// 主键 = 事件码族；族内按终端域 + 时间窗 + 原话语义再分。
	byFamily := map[string][]model.AuditEvent{}
	for _, ev := range events {
		family, ok := FamilyOf(ev.EventCode, opts.Lookup)
		if !ok {
			family = "unmapped:" + model.NormalizeEventCode(ev.EventCode)
		}
		byFamily[family] = append(byFamily[family], ev)
	}
	clusters := []model.Cluster{}
	families := make([]string, 0, len(byFamily))
	for f := range byFamily {
		families = append(families, f)
	}
	sort.Strings(families)

	for _, family := range families {
		evs := byFamily[family]
		// 在族内按「终端域 + 时间窗 + 原话语义 token 重叠」分组。
		groups := splitFamily(evs, time.Duration(window)*time.Minute)
		for _, g := range groups {
			clusters = append(clusters, makeCluster(family, g, opts.Lookup))
		}
	}
	sort.Slice(clusters, func(i, j int) bool { return clusters[i].ID < clusters[j].ID })
	return clusters
}

// splitFamily 族内分组：同终端域且时间邻近且原话语义重叠的事件归一组。
func splitFamily(evs []model.AuditEvent, window time.Duration) [][]model.AuditEvent {
	sort.SliceStable(evs, func(i, j int) bool { return evs[i].Timestamp < evs[j].Timestamp })
	groups := [][]model.AuditEvent{}
	var cur []model.AuditEvent
	var curEnd time.Time
	for _, ev := range evs {
		ts, err := time.Parse(time.RFC3339, ev.Timestamp)
		if err != nil {
			// 时间戳不可解析（degraded）单独成组，不猜时间。
			groups = append(groups, []model.AuditEvent{ev})
			continue
		}
		if len(cur) > 0 {
			sameTerm := cur[0].TerminalID == ev.TerminalID
			withinWindow := !ts.After(curEnd.Add(window))
			similar := rawSimilar(cur[0].RawMessage, ev.RawMessage)
			if sameTerm && withinWindow && similar {
				cur = append(cur, ev)
				if ts.After(curEnd) {
					curEnd = ts
				}
				continue
			}
			groups = append(groups, cur)
			cur = nil
		}
		cur = []model.AuditEvent{ev}
		curEnd = ts
	}
	if len(cur) > 0 {
		groups = append(groups, cur)
	}
	return groups
}

// rawSimilar 原话语义 token 重叠：共享 token 即视为可并（覆盖错别字与新词）。
func rawSimilar(a, b string) bool {
	if strings.TrimSpace(a) == "" || strings.TrimSpace(b) == "" {
		return true
	}
	return normalize.SharedToken(a, b)
}

// makeCluster 构造簇并计算三项统计 + 稳定 ID。
func makeCluster(family string, evs []model.AuditEvent, lookup *Lookup) model.Cluster {
	accounts := map[string]bool{}
	terminals := map[string]bool{}
	var first, last string
	var span int64
	parsed := 0
	for _, ev := range evs {
		accounts[ev.AccountID] = true
		if ev.TerminalID != "" {
			terminals[ev.TerminalID] = true
		}
		ts, err := time.Parse(time.RFC3339, ev.Timestamp)
		if err == nil {
			if parsed == 0 || ts.Format(time.RFC3339) < first {
				first = ts.UTC().Format(time.RFC3339)
			}
			if parsed == 0 || ts.Format(time.RFC3339) > last {
				last = ts.UTC().Format(time.RFC3339)
			}
			parsed++
		}
	}
	if parsed >= 2 {
		t1, _ := time.Parse(time.RFC3339, first)
		t2, _ := time.Parse(time.RFC3339, last)
		span = int64(t2.Sub(t1).Seconds())
	}
	// 稳定 ID：按成员 (source_line_no|account|event_code|timestamp) 排序后取摘要，不含运行时刻。
	parts := make([]string, 0, len(evs))
	for _, ev := range evs {
		parts = append(parts, fmt.Sprintf("%d|%s|%s|%s", ev.SourceLineNo, ev.AccountID, ev.EventCode, ev.Timestamp))
	}
	sort.Strings(parts)
	sum := sha256.Sum256([]byte(family + "::" + strings.Join(parts, ";")))

	secClass := ""
	if entry, ok := EntryByClass(family, lookup); ok {
		secClass = entry.SecurityClass
	}
	if IsSecurityClass(family) {
		secClass = family
	}
	return model.Cluster{
		ID:            family + "-" + hex.EncodeToString(sum[:8]),
		SymptomClass:  family,
		SecurityClass: secClass,
		Members:       evs,
		Count:         len(evs),
		AccountCount:  len(accounts),
		TerminalCount: len(terminals),
		FirstTS:       first,
		LastTS:        last,
		SpanSeconds:   span,
		SourceClass:   model.SourceAuditLog,
		Status:        model.TaskNewId,
	}
}
