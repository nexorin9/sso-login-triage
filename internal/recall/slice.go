// Package recall · topK 截断（Task 24）。
//
// 按得分截取 topK（默认 8，可配）；K=0 返回空骨架；截断后保序；
// 空结果返回完整结构 + 空态文案 + 下一步动作，不是空白页。
package recall

// Slice 截断 topK，返回新的 RetrieveResult（不修改原结果）。
func Slice(res *RetrieveResult, k int) *RetrieveResult {
	out := &RetrieveResult{
		RouteStats:    res.RouteStats,
		Participating: res.Participating,
		Empty:         res.Empty,
		EmptyHint:     res.EmptyHint,
		NextAction:    res.NextAction,
		Candidates:    []Candidate{},
	}
	if k < 0 {
		k = 0
	}
	if k == 0 {
		out.Empty = true
		if out.EmptyHint == "" {
			out.EmptyHint = "本批次无匹配历史处置 → 检查事件码映射表与同义词表是否覆盖"
		}
		if out.NextAction == "" {
			out.NextAction = "在 doctor 清单补同义词与事件码后重跑 reindex"
		}
		return out
	}
	n := k
	if len(res.Candidates) < n {
		n = len(res.Candidates)
	}
	out.Candidates = append(out.Candidates, res.Candidates[:n]...)
	if len(out.Candidates) == 0 {
		out.Empty = true
		if out.EmptyHint == "" {
			out.EmptyHint = "本批次无匹配历史处置"
		}
	}
	return out
}
