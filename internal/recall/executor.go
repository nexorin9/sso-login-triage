// Package recall · 三路召回执行器（Task 21）。
//
// 索引三件套 fan-out 到统一候选集：BM25 倒排、稠密向量、字面表（+ 标量过滤位图收缩）。
// 逐路命中率单独统计；空结果也返回完整候选集骨架与各路计数，不是空白页。
package recall

import (
	"sort"
)

// ExecutorOptions 召回执行选项。
type ExecutorOptions struct {
	TopKPerRoute int
	EventCodes   []string  // 字面表用的事件码清单
	QueryCodes   []string  // 从查询原文抽取的错误码
	Scalar       ScalarFilter
	QueryVec     []float64 // 稠密查询向量（nil 表示该路不参与）
	Weights      RankWeights
}

// RankWeights 排序三因子权重。
type RankWeights struct {
	Severity float64
	Hits     float64
	Recency  float64
	ExactBonus float64 // 字面命中加成
}

// DefaultRankWeights 默认权重（与 cluster_map.yaml 一致）。
func DefaultRankWeights() RankWeights {
	return RankWeights{Severity: 0.40, Hits: 0.35, Recency: 0.25, ExactBonus: 0.05}
}

// RecallIndex 三路索引集合。
type RecallIndex struct {
	BM25    *BM25Index
	Literal *LiteralTable
	Vector  *VectorIndex
	Docs    []Doc
}

// Execute 三路 fan-out 并归并为统一候选集（未融合、未排序，供 fuse/rank 继续处理）。
func Execute(idx *RecallIndex, query string, opts ExecutorOptions) *RetrieveResult {
	if opts.TopKPerRoute <= 0 {
		opts.TopKPerRoute = 20
	}
	res := &RetrieveResult{
		Candidates: []Candidate{},
		RouteStats: []RouteStat{},
	}
	byID := map[string]*Candidate{}

	getCandidate := func(d Doc) *Candidate {
		if c, ok := byID[d.ID]; ok {
			return c
		}
		c := &Candidate{Doc: d, Scores: map[string]float64{}, Ranks: map[string]int{}, HitRoutes: []string{}}
		byID[d.ID] = c
		return c
	}
	addHits := func(route Route, hits []docScore) {
		stat := RouteStat{Route: route, Available: true}
		for rank, h := range hits {
			c := getCandidate(h.Doc)
			c.Scores[string(route)] = h.Score
			c.Ranks[string(route)] = rank + 1 // 名次从 1 起
			c.HitRoutes = append(c.HitRoutes, string(route))
			if route == RouteLiteral {
				c.Exact = true
			}
			stat.Hits++
		}
		res.RouteStats = append(res.RouteStats, stat)
	}

	// 路 1：BM25。
	if idx.BM25 != nil {
		bmHits := idx.BM25.Search(query, opts.TopKPerRoute)
		ds := make([]docScore, 0, len(bmHits))
		for _, h := range bmHits {
			ds = append(ds, docScore{Doc: h.Doc, Score: h.Score})
		}
		addHits(RouteBM25, ds)
	}

	// 路 2：字面精确匹配（查询原文抽取的错误码 + 显式事件码）。
	if idx.Literal != nil {
		literalSet := map[string]bool{}
		codes := append([]string{}, opts.QueryCodes...)
		codes = append(codes, extractCodesFromQuery(query)...)
		for _, code := range codes {
			for _, d := range idx.Literal.Lookup(code) {
				literalSet[d.ID] = true
			}
		}
		ds := []docScore{}
		for i, d := range idx.Docs {
			if literalSet[d.ID] {
				ds = append(ds, docScore{Doc: d, Score: 1.0})
			}
			_ = i
		}
		addHits(RouteLiteral, ds)
	}

	// 路 3：稠密向量（不可用时不进入融合）。
	vstat := RouteStat{Route: RouteVector, Available: false, Reason: "未提供查询向量"}
	if idx.Vector != nil && idx.Vector.Available && opts.QueryVec != nil {
		vhits := idx.Vector.Search(opts.QueryVec, opts.TopKPerRoute)
		ds := make([]docScore, 0, len(vhits))
		for _, h := range vhits {
			if h.Index >= 0 && h.Index < len(idx.Docs) {
				ds = append(ds, docScore{Doc: idx.Docs[h.Index], Score: h.Score})
			}
		}
		addHits(RouteVector, ds)
		// addHits 把 Available 设为 true；同时写 reason 为空。
		for i := range res.RouteStats {
			if res.RouteStats[i].Route == RouteVector {
				res.RouteStats[i].Reason = idx.Vector.Reason
			}
		}
	} else {
		if idx.Vector != nil && !idx.Vector.Available {
			vstat.Reason = idx.Vector.Reason
		}
		res.RouteStats = append(res.RouteStats, vstat)
	}

	// 标量过滤收缩：按位图把不在集合内的候选剔除（doc ID → 是否通过）。
	pass := map[string]bool{}
	if !opts.Scalar.Empty() {
		bm, _ := ApplyScalar(idx.Docs, opts.Scalar)
		for i, d := range idx.Docs {
			pass[d.ID] = bm.Has(i)
		}
	}

	ids := make([]string, 0, len(byID))
	for id := range byID {
		if !opts.Scalar.Empty() && !pass[id] {
			continue
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		res.Candidates = append(res.Candidates, *byID[id])
	}
	if len(res.Candidates) == 0 {
		res.Empty = true
		res.EmptyHint = "本批次无匹配历史处置 → 检查事件码映射表与同义词表是否覆盖"
		res.NextAction = "在 doctor 清单补同义词与事件码后重跑 reindex"
	}
	return res
}

type docScore struct {
	Doc   Doc
	Score float64
}

func extractCodesFromQuery(query string) []string {
	return ExtractQueryCodes(query)
}
