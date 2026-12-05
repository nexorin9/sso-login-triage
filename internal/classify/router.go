// Package classify · 四路分流 router（Task 29）。
//
// 症状簇 / rejected（拒判）/ unmapped（未知事件码）/ normal（非登录事件），每条事件只进一个桶。
// 不静默改数据：未映射事件码不丢弃（R10），进 unmapped 桶并在 doctor 清单列出；
// 拒判进 rejected 并说明理由；正常登录进 normal，不进聚类也不产答复。
package classify

import (
	"fmt"
	"strings"

	"sso-login-triage/internal/model"
)

// RouteBuckets 四路分流结果。
type RouteBuckets struct {
	Clusters    []model.AuditEvent           `json:"clusters"`
	Rejected    []model.AuditEvent           `json:"rejected"`
	Unmapped    []model.AuditEvent           `json:"unmapped"`
	Normal      []model.AuditEvent           `json:"normal"`
	Counts      map[string]int               `json:"counts"`
	Destinations map[string]string           `json:"destinations"`
	UnmappedCodes []string                   `json:"unmapped_codes"`
	RejectReasons map[int]string             `json:"reject_reasons"`
}

// RouteEvents 四路分流。条数守恒：各桶之和 = 输入条数，有一条例外即报错。
func RouteEvents(events []model.AuditEvent, l *Lookup, entity *EntityResult) (*RouteBuckets, error) {
	b := &RouteBuckets{
		Clusters: []model.AuditEvent{}, Rejected: []model.AuditEvent{},
		Unmapped: []model.AuditEvent{}, Normal: []model.AuditEvent{},
		Counts: map[string]int{}, Destinations: map[string]string{},
		UnmappedCodes: []string{}, RejectReasons: map[int]string{},
	}
	rejectSet := map[int]bool{}
	if entity != nil {
		for _, ev := range entity.Rejected {
			rejectSet[ev.SourceLineNo] = true
			b.RejectReasons[ev.SourceLineNo] = entity.RejectReasons[ev.SourceLineNo]
		}
	}
	seenUnmapped := map[string]bool{}
	for _, ev := range events {
		switch {
		case isSuccess(ev.Outcome):
			// 正常登录混入：进 normal，不进聚类（金标准口径：normal = outcome=SUCCESS）。
			b.Normal = append(b.Normal, ev)
		case rejectSet[ev.SourceLineNo]:
			b.Rejected = append(b.Rejected, ev)
		default:
			_, mapped := l.Lookup(ev.EventCode)
			if !mapped {
				b.Unmapped = append(b.Unmapped, ev)
				code := model.NormalizeEventCode(ev.EventCode)
				if !seenUnmapped[code] {
					seenUnmapped[code] = true
					b.UnmappedCodes = append(b.UnmappedCodes, code)
				}
			} else {
				b.Clusters = append(b.Clusters, ev)
			}
		}
	}
	b.Counts[model.BucketCluster] = len(b.Clusters)
	b.Counts[model.BucketRejected] = len(b.Rejected)
	b.Counts[model.BucketUnmapped] = len(b.Unmapped)
	b.Counts[model.BucketNormal] = len(b.Normal)
	b.Destinations[model.BucketCluster] = "进症状簇聚类并生成答复"
	b.Destinations[model.BucketRejected] = "拒判交人工，不产生答复"
	b.Destinations[model.BucketUnmapped] = "未知事件码进 doctor 清单，不进症状簇"
	b.Destinations[model.BucketNormal] = "正常登录不进聚类，不产答复"

	total := 0
	for _, n := range b.Counts {
		total += n
	}
	if total != len(events) {
		return nil, fmt.Errorf("四路分流不守恒：各桶之和 %d != 输入 %d", total, len(events))
	}
	return b, nil
}

// Summary 一行分流摘要（早会材料用：「42 条里 3 条没归类、2 条拒判、5 条正常登录」）。
func (b *RouteBuckets) Summary() string {
	return fmt.Sprintf("%d 条里 %d 条进簇、%d 条未映射、%d 条拒判、%d 条正常登录",
		len(b.Clusters)+len(b.Rejected)+len(b.Unmapped)+len(b.Normal),
		len(b.Clusters), len(b.Unmapped), len(b.Rejected), len(b.Normal))
}

// containsCode 供测试与外部查询使用（不修改桶）。
func containsCode(codes []string, code string) bool {
	for _, c := range codes {
		if strings.EqualFold(c, code) {
			return true
		}
	}
	return false
}
