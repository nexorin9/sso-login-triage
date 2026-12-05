// Package recall · 标量过滤位图（Task 20）。
//
// 召回前的过滤层：按时间窗、terminal_id、症状类、source_class 收缩候选集，
// 用位图（64 位块）表示集合并与倒排候选求交集。
package recall

// Bitmap 64 位块位图。
type Bitmap struct {
	words []uint64
}

// NewBitmap 构造可容纳 n 个位置的位图。
func NewBitmap(n int) *Bitmap {
	words := (n + 63) / 64
	if words < 0 {
		words = 0
	}
	return &Bitmap{words: make([]uint64, words)}
}

// Set 置位。
func (b *Bitmap) Set(i int) {
	if i < 0 || i >= len(b.words)*64 {
		return
	}
	b.words[i/64] |= 1 << (uint(i) % 64)
}

// Has 查询置位。
func (b *Bitmap) Has(i int) bool {
	if i < 0 || i >= len(b.words)*64 {
		return false
	}
	return b.words[i/64]&(1<<(uint(i)%64)) != 0
}

// Intersect 求交，返回新位图。
func (b *Bitmap) Intersect(other *Bitmap) *Bitmap {
	n := len(b.words)
	if len(other.words) < n {
		n = len(other.words)
	}
	out := &Bitmap{words: make([]uint64, n)}
	for i := 0; i < n; i++ {
		out.words[i] = b.words[i] & other.words[i]
	}
	return out
}

// Count 置位数。
func (b *Bitmap) Count() int {
	n := 0
	for _, w := range b.words {
		for w != 0 {
			w &= w - 1
			n++
		}
	}
	return n
}

// ScalarFilter 四类标量过滤条件。
type ScalarFilter struct {
	// TimeWindow [start,end) 的时间戳字符串（ISO8601 可比较）；空表示全通。
	TimeStart string
	TimeEnd   string
	TerminalID string
	SymptomClass string
	SourceClass  string
}

// Empty 是否空条件（全通）。
func (f ScalarFilter) Empty() bool {
	return f.TimeStart == "" && f.TimeEnd == "" && f.TerminalID == "" &&
		f.SymptomClass == "" && f.SourceClass == ""
}

// ScalarStats 过滤收缩统计。
type ScalarStats struct {
	Before int     `json:"before"`
	After  int     `json:"after"`
	Ratio  float64 `json:"ratio"`
}

// ApplyScalar 对文档集合应用标量过滤，返回置位图与收缩统计。
// 条件互斥（不可能同时成立）时结果为空集，不报错。
func ApplyScalar(docs []Doc, f ScalarFilter) (*Bitmap, ScalarStats) {
	bm := NewBitmap(len(docs))
	if f.Empty() {
		for i := range docs {
			bm.Set(i)
		}
		return bm, ScalarStats{Before: len(docs), After: len(docs), Ratio: 1}
	}
	for i, d := range docs {
		if f.TerminalID != "" && d.TerminalID != "" && d.TerminalID != f.TerminalID {
			continue
		}
		if f.SymptomClass != "" && d.SymptomClass != "" && d.SymptomClass != f.SymptomClass {
			continue
		}
		if f.SourceClass != "" && d.SourceClass != "" && d.SourceClass != f.SourceClass {
			continue
		}
		if f.TimeStart != "" && d.Timestamp != "" && d.Timestamp < f.TimeStart {
			continue
		}
		if f.TimeEnd != "" && d.Timestamp != "" && d.Timestamp >= f.TimeEnd {
			continue
		}
		bm.Set(i)
	}
	after := bm.Count()
	ratio := 0.0
	if len(docs) > 0 {
		ratio = float64(after) / float64(len(docs))
	}
	return bm, ScalarStats{Before: len(docs), After: after, Ratio: ratio}
}

// IntersectWithCandidates 把标量位图与倒排候选（doc 索引集合）求交，收缩候选集。
func IntersectWithCandidates(scalar *Bitmap, candidateIdx []int) []int {
	out := []int{}
	for _, i := range candidateIdx {
		if scalar.Has(i) {
			out = append(out, i)
		}
	}
	return out
}
