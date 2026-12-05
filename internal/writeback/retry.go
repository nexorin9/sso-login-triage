// Package writeback · 写回重试退避与部分失败隔离（Task 39）。
//
// ITSM 4xx → 不重试记 rejected；5xx 与超时 → 指数退避重试 2 次，仍失败记 failed；
// 单簇失败不中断同批其余簇。部分失败在回执库分别体现（成功簇有回执号、失败簇有原因）。
package writeback

import (
	"context"
	"fmt"
	"time"
)

// BatchOutcome 批次级结果。
type BatchOutcome string

const (
	OutcomeAllSuccess BatchOutcome = "all_success"
	OutcomePartial    BatchOutcome = "partial"
	OutcomeAllFailed  BatchOutcome = "all_failed"
)

// WriteOneResult 单簇写回结果。
type WriteOneResult struct {
	ClusterID string
	Status    string // written / rejected / failed / skipped_duplicate
	TicketID  string
	ReceiptID string
	Reason    string
	Attempts  int
}

// WriteWithRetry 单簇写回（含重试）。
// 4xx 不重试（请求 1 次）；5xx/超时退避重试 2 次（请求 3 次）。
func WriteWithRetry(ctx context.Context, c *Client, req TicketRequest, idemKey string, maxRetries int) WriteOneResult {
	res := WriteOneResult{ClusterID: req.ClusterID}
	backoff := 20 * time.Millisecond
	for attempt := 0; ; attempt++ {
		res.Attempts = attempt + 1
		resp, err := c.CreateTicket(ctx, req, idemKey)
		if err == nil {
			res.Status = "written"
			res.TicketID = resp.TicketID
			res.ReceiptID = resp.ReceiptID
			return res
		}
		we, ok := err.(*WriteError)
		if !ok {
			we = &WriteError{Class: "unreachable", Err: err}
		}
		// 4xx 不重试。
		if we.Class == "client_error" {
			res.Status = "rejected"
			res.Reason = we.Error()
			return res
		}
		// 5xx / 超时 / 不可达：重试到上限。
		if attempt >= maxRetries {
			res.Status = "failed"
			res.Reason = we.Error()
			return res
		}
		time.Sleep(backoff)
		backoff *= 2
	}
}

// WriteBatch 批量写回：单簇失败不中断同批，逐簇记回执。
func WriteBatch(ctx context.Context, c *Client, reqs []TicketRequest, store *ReceiptStore, maxRetries int) ([]WriteOneResult, BatchOutcome) {
	out := make([]WriteOneResult, 0, len(reqs))
	success := 0
	for _, req := range reqs {
		key := IdempotencyKey(req.ClusterID, req.BatchDate)
		// 写回前查幂等库。
		if dup, _ := store.Has(key); dup {
			r := WriteOneResult{ClusterID: req.ClusterID, Status: "skipped_duplicate"}
			_ = store.SkipDuplicate(Receipt{IdemKey: key, BatchDate: req.BatchDate, ClusterID: req.ClusterID})
			out = append(out, r)
			success++
			continue
		}
		// 多实例互斥：同一幂等键只有一个实例发请求。
		unlock, got, err := store.LockKey(key)
		if err != nil || !got {
			r := WriteOneResult{ClusterID: req.ClusterID, Status: "skipped_duplicate",
				Reason: fmt.Sprintf("锁未获取：%v", err)}
			out = append(out, r)
			success++
			continue
		}
		res := WriteWithRetry(ctx, c, req, key, maxRetries)
		unlock()
		// 落回执（成功和失败都记，分别体现）。
		_ = store.Append(Receipt{
			IdemKey: key, BatchDate: req.BatchDate, ClusterID: req.ClusterID,
			TicketID: res.TicketID, ReceiptID: res.ReceiptID, Status: res.Status, Reason: res.Reason,
		})
		if res.Status == "written" || res.Status == "skipped_duplicate" {
			success++
		}
		out = append(out, res)
	}
	outcome := OutcomeAllFailed
	if success == len(reqs) {
		outcome = OutcomeAllSuccess
	} else if success > 0 {
		outcome = OutcomePartial
	}
	return out, outcome
}
