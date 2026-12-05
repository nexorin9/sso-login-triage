package recall

import (
	"testing"
	"time"
)

func rankedResult() *RetrieveResult {
	return &RetrieveResult{
		RouteStats: []RouteStat{
			{Route: RouteBM25, Available: true},
			{Route: RouteVector, Available: true},
			{Route: RouteLiteral, Available: true},
		},
		Candidates: []Candidate{
			{Doc: Doc{ID: "a", SymptomClass: "password_error"}, Ranks: map[string]int{"bm25": 1, "vector": 2}, HitRoutes: []string{"bm25", "vector"}},
			{Doc: Doc{ID: "b", SymptomClass: "unauthorized"}, Ranks: map[string]int{"bm25": 2}, HitRoutes: []string{"bm25"}},
			{Doc: Doc{ID: "c", SymptomClass: "password_error"}, Ranks: map[string]int{"vector": 1, "literal": 1}, HitRoutes: []string{"vector", "literal"}, Exact: true},
		},
	}
}

func TestFuse(t *testing.T) {
	res := rankedResult()
	Fuse(res, 60)
	if res.Participating != 3 {
		t.Errorf("参与路数 %d，期望 3", res.Participating)
	}
	if len(res.Candidates) != 3 || res.Candidates[0].RRFScore <= 0 {
		t.Fatalf("融合结果错误：%+v", res.Candidates)
	}
	// 稳定破平：两次运行结果序列一致。
	res2 := rankedResult()
	Fuse(res2, 60)
	for i := range res.Candidates {
		if res.Candidates[i].Doc.ID != res2.Candidates[i].Doc.ID {
			t.Error("并列破平不稳定")
		}
	}
	// 剔除一路：把 vector 标不可用后参与路数变化。
	res3 := rankedResult()
	res3.RouteStats[1].Available = false
	Fuse(res3, 60)
	if res3.Participating != 2 {
		t.Errorf("剔除一路后参与路数应为 2，实际 %d", res3.Participating)
	}
}

func TestRank(t *testing.T) {
	res := rankedResult()
	Fuse(res, 60)
	batch := time.Date(2026, 11, 19, 8, 0, 0, 0, time.UTC)
	Rank(res, DefaultRankWeights(), batch)
	if len(res.Candidates) != 3 {
		t.Fatal("排序不应减少候选")
	}
	// 安全类（b unauthorized）在因子同等条件下应排在普通类前：
	// 检查每个候选因子可读回。
	for _, c := range res.Candidates {
		f := c.Factors
		if f.Severity <= 0 || f.Hits <= 0 || f.Recency <= 0 {
			t.Errorf("因子分解不可读回：%+v", f)
		}
		if c.FinalScore <= 0 {
			t.Error("加权得分应为正")
		}
	}
	// 安全类严重度因子为 1.0。
	for _, c := range res.Candidates {
		if c.Doc.ID == "b" && c.Factors.Severity != 1.0 {
			t.Errorf("安全类严重度应为 1.0，实际 %v", c.Factors.Severity)
		}
	}
}

func TestSlice(t *testing.T) {
	res := rankedResult()
	Fuse(res, 60)
	Rank(res, DefaultRankWeights(), time.Now())

	top2 := Slice(res, 2)
	if len(top2.Candidates) != 2 {
		t.Errorf("截断后候选数应为 2，实际 %d", len(top2.Candidates))
	}
	// 保序：top2 首条等于原首条。
	if top2.Candidates[0].Doc.ID != res.Candidates[0].Doc.ID {
		t.Error("截断后应保序")
	}
	// K 超候选数返回全部。
	all := Slice(res, 100)
	if len(all.Candidates) != 3 {
		t.Errorf("K 超候选数应返回全部，实际 %d", len(all.Candidates))
	}
	// K=0 返回空骨架 + 文案。
	zero := Slice(res, 0)
	if len(zero.Candidates) != 0 || !zero.Empty || zero.NextAction == "" {
		t.Errorf("K=0 应返回空骨架与下一步动作：%+v", zero)
	}
}
