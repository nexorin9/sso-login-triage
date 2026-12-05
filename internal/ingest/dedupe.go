// Package ingest · 去重与批次起点过滤（Task 10）。
//
// 按 event_id 去重；无 event_id 时按 sha256(account_id|terminal_id|event_code|timestamp) 归并
// 同源重复（源产品 delete_node.go:43-64 按 PartitionID 归并的语义改写）。
// 批次起点之前、占位行与全空行不进入聚类（consuming_slowdown.go:99-135 的时间窗过滤改写）。
package ingest

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"

	"sso-login-triage/internal/model"
)

// DedupeResult 去重结果。
type DedupeResult struct {
	Events       []model.AuditEvent `json:"events"`
	Removed      int                `json:"removed"`
	DuplicateRate float64            `json:"duplicate_rate"`
}

// DedupeKey 去重键：有 event_id 用它，否则用内容摘要。
func DedupeKey(ev model.AuditEvent, eventID string) string {
	if strings.TrimSpace(eventID) != "" {
		return "id:" + strings.TrimSpace(eventID)
	}
	raw := strings.Join([]string{ev.AccountID, ev.TerminalID, ev.EventCode, ev.Timestamp}, "|")
	sum := sha256.Sum256([]byte(raw))
	return "sha:" + hex.EncodeToString(sum[:])
}

// DedupeEvents 按去重键归并重复投递，输出被去重条数与重复投递率。
func DedupeEvents(events []model.AuditEvent, ids []string) DedupeResult {
	seen := map[string]bool{}
	out := make([]model.AuditEvent, 0, len(events))
	removed := 0
	for i, ev := range events {
		id := ""
		if i < len(ids) {
			id = ids[i]
		}
		key := DedupeKey(ev, id)
		if seen[key] {
			removed++
			continue
		}
		seen[key] = true
		out = append(out, ev)
	}
	rate := 0.0
	if len(events) > 0 {
		rate = float64(removed) / float64(len(events))
	}
	return DedupeResult{Events: out, Removed: removed, DuplicateRate: rate}
}

// FilterByBatchStart 过滤批次起点之前的事件、占位行与全空行。
// batchStart 通常为当日 00:00（+08:00）；早于起点的不进聚类，被过滤条数计入摘要。
func FilterByBatchStart(events []model.AuditEvent, batchStart time.Time) ([]model.AuditEvent, int) {
	out := make([]model.AuditEvent, 0, len(events))
	removed := 0
	for _, ev := range events {
		if strings.TrimSpace(ev.RawMessage) == "" && strings.TrimSpace(ev.AccountID) == "" {
			removed++
			continue
		}
		ts, err := ParseTimestamp(ev.Timestamp)
		if err == nil && !batchStart.IsZero() && ts.Before(batchStart) {
			removed++
			continue
		}
		out = append(out, ev)
	}
	return out, removed
}
