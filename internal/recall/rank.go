// Package recall · 可解释排序（Task 23）。
//
// 在 RRF 之后加三因子排序：严重度（安全类优先，R1）× 命中数 × 时间邻近。
// 权重可配，每次排序保留因子分解，便于解释「为什么把这条排在第一」。
package recall

import (
	"math"
	"sort"
	"strings"
	"time"
)

// Rank 三因子排序。batchTime 为批次时间，用于时间邻近因子。
func Rank(res *RetrieveResult, w RankWeights, batchTime time.Time) {
	if w.Severity == 0 && w.Hits == 0 && w.Recency == 0 {
		w = DefaultRankWeights()
	}
	// 因子归一化基数。
	maxHits := 1
	for _, c := range res.Candidates {
		if h := len(c.HitRoutes); h > maxHits {
			maxHits = h
		}
	}
	batchSec := batchTime.UnixMilli()
	for i := range res.Candidates {
		c := &res.Candidates[i]
		// 严重度：安全类给 1.0，普通 0.3；中性缺失值也按 0.3（不沉底）。
		sev := 0.3
		if isSecuritySymptom(c.Doc.SymptomClass) || c.Doc.SecurityClass != "" {
			sev = 1.0
		}
		// 命中数：命中路数 / 最大命中数。
		hits := float64(len(c.HitRoutes)) / float64(maxHits)
		if hits == 0 {
			hits = 0.3 // 中性值，不沉底
		}
		// 时间邻近：与批次时间越近越高（1 小时内线性衰减到 0.3）。
		recency := 0.3
		if c.Doc.Timestamp != "" {
			if ts, err := time.Parse(time.RFC3339, c.Doc.Timestamp); err == nil {
				diff := math.Abs(float64(batchSec - ts.UnixMilli()))
				hours := diff / 3600000
				recency = math.Max(0.3, 1.0-hours)
			}
		}
		// 字面命中加成。
		exactBonus := 0.0
		if c.Exact {
			exactBonus = w.ExactBonus
		}
		weighted := w.Severity*sev + w.Hits*hits + w.Recency*recency + exactBonus + c.RRFScore
		c.Factors = ScoreFactors{Severity: sev, Hits: hits, Recency: recency, Weighted: weighted}
		c.FinalScore = weighted
	}
	sort.SliceStable(res.Candidates, func(i, j int) bool {
		a, b := res.Candidates[i], res.Candidates[j]
		if math.Abs(a.FinalScore-b.FinalScore) < 1e-9 {
			return a.Doc.ID < b.Doc.ID
		}
		return a.FinalScore > b.FinalScore
	})
}

func isSecuritySymptom(class string) bool {
	switch strings.ToLower(class) {
	case "credential_misuse", "unauthorized", "account_anomaly", "account_locked", "account_shared_suspect":
		return true
	default:
		return false
	}
}
