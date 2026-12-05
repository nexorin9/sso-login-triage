package recall

import "testing"

func TestScalar(t *testing.T) {
	docs := []Doc{
		{ID: "d1", TerminalID: "PC-01", SymptomClass: "password_error", SourceClass: "audit_log", Timestamp: "2026-11-19T08:00"},
		{ID: "d2", TerminalID: "PC-02", SymptomClass: "cas_ticket_expired", SourceClass: "audit_plus_ticket", Timestamp: "2026-11-19T09:00"},
		{ID: "d3", TerminalID: "PC-01", SymptomClass: "password_error", SourceClass: "audit_log", Timestamp: "2026-11-19T10:00"},
	}

	// 四类过滤各一条命中用例。
	cases := []struct {
		name string
		f    ScalarFilter
		want int
	}{
		{"terminal", ScalarFilter{TerminalID: "PC-01"}, 2},
		{"symptom", ScalarFilter{SymptomClass: "cas_ticket_expired"}, 1},
		{"source", ScalarFilter{SourceClass: "audit_plus_ticket"}, 1},
		{"time", ScalarFilter{TimeStart: "2026-11-19T08:30", TimeEnd: "2026-11-19T10:30"}, 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bm, stats := ApplyScalar(docs, c.f)
			if bm.Count() != c.want || stats.After != c.want {
				t.Errorf("%s 命中 %d，期望 %d", c.name, bm.Count(), c.want)
			}
			if stats.Ratio <= 0 {
				t.Error("收缩比应可观测")
			}
		})
	}

	// 空条件结果等于全集。
	bm, stats := ApplyScalar(docs, ScalarFilter{})
	if bm.Count() != len(docs) || stats.Ratio != 1 {
		t.Errorf("空条件应全通，实际 %d/%v", bm.Count(), stats)
	}

	// 互斥条件（不存在的终端 + 不存在的症状类）结果为空且不报错。
	bm2, _ := ApplyScalar(docs, ScalarFilter{TerminalID: "NO-SUCH", SymptomClass: "NO-SUCH"})
	if bm2.Count() != 0 {
		t.Errorf("互斥条件应空集，实际 %d", bm2.Count())
	}

	// 位图与倒排候选求交：用全通位图与候选求交应保留候选；互斥位图求交应为空。
	inter := IntersectWithCandidates(bm, []int{0, 1, 2})
	if len(inter) != 3 {
		t.Errorf("全通位图交集应保留全部候选，实际 %v", inter)
	}
	inter2 := IntersectWithCandidates(bm2, []int{0, 1, 2})
	if len(inter2) != 0 {
		t.Errorf("互斥位图交集应为空，实际 %v", inter2)
	}
}

func TestBitmapBlocks(t *testing.T) {
	// 超过 64 位（跨块）。
	bm := NewBitmap(130)
	bm.Set(0)
	bm.Set(63)
	bm.Set(64)
	bm.Set(129)
	if bm.Count() != 4 || !bm.Has(64) || !bm.Has(129) {
		t.Errorf("跨块位图错误：count=%d", bm.Count())
	}
}
