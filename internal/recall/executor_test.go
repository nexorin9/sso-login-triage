package recall

import "testing"

func buildRecallIndex() *RecallIndex {
	docs := []Doc{
		{ID: "d1", Text: "CAS_TICKET_EXPIRED 重新登录", TicketID: "TK-001", SymptomClass: "cas_ticket_expired"},
		{ID: "d2", Text: "密码输错核对输入法 PASSWORD_MISMATCH", TicketID: "TK-002", SymptomClass: "password_error"},
		{ID: "d3", Text: "扫码一直转圈 ticket 超时", TicketID: "TK-003", SymptomClass: "cas_ticket_expired"},
	}
	return &RecallIndex{
		Docs:    docs,
		BM25:    NewBM25Index(docs, DefaultBM25Params()),
		Literal: NewLiteralTable(docs, []string{"CAS_TICKET_EXPIRED", "PASSWORD_MISMATCH"}),
		Vector:  NewVectorIndex([][]float64{{1, 0}, {0, 1}, {0.8, 0.2}}, []string{"d1", "d2", "d3"}),
	}
}

func TestExecutor(t *testing.T) {
	idx := buildRecallIndex()
	res := Execute(idx, "CAS_TICKET_EXPIRED ticket 过期", ExecutorOptions{
		TopKPerRoute: 10, QueryCodes: []string{"CAS_TICKET_EXPIRED"},
		QueryVec: []float64{1, 0},
	})
	if len(res.Candidates) == 0 {
		t.Fatal("应有候选")
	}
	// 三路命中率可分别输出统计。
	if len(res.RouteStats) != 3 {
		t.Fatalf("应有三路统计，实际 %d", len(res.RouteStats))
	}
	for _, st := range res.RouteStats {
		if !st.Available {
			t.Errorf("路 %s 应可用：%s", st.Route, st.Reason)
		}
	}
	// literal 命中 d1 带 exact。
	found := false
	for _, c := range res.Candidates {
		if c.Doc.ID == "d1" && c.Exact {
			found = true
		}
	}
	if !found {
		t.Error("字面命中项应带 exact 标记")
	}
}

func TestExecutorEmpty(t *testing.T) {
	idx := buildRecallIndex()
	res := Execute(idx, "完全不相关的zzzz查询", ExecutorOptions{TopKPerRoute: 5})
	if !res.Empty || len(res.Candidates) != 0 {
		t.Errorf("空结果应标 empty 且候选骨架为空：%+v", res)
	}
	if res.EmptyHint == "" || res.NextAction == "" {
		t.Error("空态应给下一步动作，不是空白")
	}
	// 即使空结果，各路统计结构仍在（不返回 nil）。
	if res.RouteStats == nil || res.Candidates == nil {
		t.Error("空结果也要完整结构，不返回 nil")
	}
}

func TestExecutorVectorUnavailable(t *testing.T) {
	idx := buildRecallIndex()
	idx.Vector = UnavailableVectorIndex("embedding HTTP 500")
	res := Execute(idx, "ticket", ExecutorOptions{TopKPerRoute: 5, QueryVec: []float64{1, 0}})
	// 不可用路剔除但 BM25/literal 仍可产出候选。
	if len(res.Candidates) == 0 {
		t.Error("向量路不可用不应影响其它路")
	}
	vUnavailable := false
	for _, st := range res.RouteStats {
		if st.Route == RouteVector && !st.Available && st.Reason != "" {
			vUnavailable = true
		}
	}
	if !vUnavailable {
		t.Error("向量路应标 unavailable 并记原因")
	}
}
