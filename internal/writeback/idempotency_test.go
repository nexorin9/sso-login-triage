package writeback

import (
	"sync"
	"sync/atomic"
	"testing"
)

func TestIdempotency(t *testing.T) {
	if IdempotencyKey("c1", "2026-11-19") != IdempotencyKey("c1", "2026-11-19") {
		t.Error("幂等键应稳定")
	}
	if IdempotencyKey("c1", "2026-11-19") == IdempotencyKey("c1", "2026-11-20") {
		t.Error("跨批次同一簇幂等键应不同")
	}

	dir := t.TempDir()
	s, err := NewReceiptStore(dir, "2026-11-19")
	if err != nil {
		t.Fatal(err)
	}
	key := IdempotencyKey("c1", "2026-11-19")

	// 首次写回记 written。
	if err := s.Append(Receipt{IdemKey: key, BatchDate: "2026-11-19", ClusterID: "c1",
		TicketID: "ITSM-1", ReceiptID: "RCP-1", Status: "written"}); err != nil {
		t.Fatal(err)
	}
	has, _ := s.Has(key)
	if !has {
		t.Error("回执库应命中幂等键")
	}
	// 同批重跑第二次：查库命中 → 记 skipped_duplicate，不产生第二份工单。
	if has {
		if err := s.SkipDuplicate(Receipt{IdemKey: key, BatchDate: "2026-11-19", ClusterID: "c1"}); err != nil {
			t.Fatal(err)
		}
	}
	recs, _ := s.ReadAll()
	if len(recs) != 2 || recs[1].Status != "skipped_duplicate" {
		t.Errorf("重跑应追加 skipped_duplicate 记录：%+v", recs)
	}
	// 历史记录未被覆盖。
	if recs[0].Status != "written" || recs[0].ReceiptID != "RCP-1" {
		t.Error("历史回执被覆盖")
	}

	// 跨批次同一簇可再次写回。
	key2 := IdempotencyKey("c1", "2026-11-20")
	has2, _ := s.Has(key2)
	if has2 {
		t.Error("跨批次幂等键不同，不应命中")
	}
}

func TestIdempotencyConcurrentLock(t *testing.T) {
	dir := t.TempDir()
	s, err := NewReceiptStore(dir, "2026-11-19")
	if err != nil {
		t.Fatal(err)
	}
	key := IdempotencyKey("c1", "2026-11-19")
	unlock, got, err := s.LockKey(key)
	if err != nil || !got {
		t.Fatalf("首个实例应拿到锁：got=%v err=%v", got, err)
	}
	// 第二个实例抢同一幂等键 → 拿不到锁（记 skipped_duplicate）。
	_, got2, err2 := s.LockKey(key)
	if err2 != nil || got2 {
		t.Errorf("并发实例不应拿到同一幂等键锁：got=%v err=%v", got2, err2)
	}
	unlock()
	// 释放后可再拿。
	unlock2, got3, _ := s.LockKey(key)
	if !got3 {
		t.Error("释放后应可再拿锁")
	}
	unlock2()
}

func TestIdempotencyParallelRequests(t *testing.T) {
	// 多个 goroutine 并发抢同一幂等键，只有一个成功发出请求。
	dir := t.TempDir()
	s, _ := NewReceiptStore(dir, "2026-11-19")
	key := IdempotencyKey("c1", "2026-11-19")
	var requests int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			unlock, got, _ := s.LockKey(key)
			if !got {
				return
			}
			atomic.AddInt32(&requests, 1)
			unlock()
		}()
	}
	wg.Wait()
	if atomic.LoadInt32(&requests) != 1 {
		t.Errorf("同一幂等键只应一次请求，实际 %d", requests)
	}
}
