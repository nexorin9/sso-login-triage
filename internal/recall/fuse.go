// Package recall · RRF 融合（Task 22）。
//
// Reciprocal Rank Fusion：score(d) = Σ 1/(k + rank_i(d))，k=60 可配。
// 只看名次不看量纲，BM25 / cosine / 字面命中可异量纲共存。
// 不可用路整体剔除并注明参与路数；同分按 doc_id 字典序稳定破平。
package recall

import (
	"math"
	"sort"
)

// Fuse RRF 融合：把多路的名次归并成一份有序候选集。
func Fuse(res *RetrieveResult, k int) {
	if k <= 0 {
		k = 60
	}
	// 各路可用性（不可用的路不参与计分）。
	available := map[string]bool{}
	for _, st := range res.RouteStats {
		available[string(st.Route)] = st.Available
	}
	participating := 0
	for _, ok := range available {
		if ok {
			participating++
		}
	}
	res.Participating = participating

	for i := range res.Candidates {
		c := &res.Candidates[i]
		score := 0.0
		for route, rank := range c.Ranks {
			if !available[route] || rank <= 0 {
				continue
			}
			score += 1.0 / float64(k+rank)
		}
		c.RRFScore = score
	}
	sort.SliceStable(res.Candidates, func(i, j int) bool {
		a, b := res.Candidates[i], res.Candidates[j]
		if math.Abs(a.RRFScore-b.RRFScore) < 1e-12 {
			return a.Doc.ID < b.Doc.ID // 稳定破平
		}
		return a.RRFScore > b.RRFScore
	})
}
