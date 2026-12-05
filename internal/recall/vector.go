// Package recall · 稠密向量索引与余弦相似度（Task 19）。
//
// embedding 由 ModelGateway 批量取，索引与余弦自研，不引重型向量库。
// 纪律：向量不可得时该路显式标 unavailable 并从融合中剔除，不补零
// （补零会把所有文档变成「相似」，是最隐蔽的假阳性来源）。
package recall

import (
	"math"
	"sort"
)

// VectorIndex 稠密索引：文档向量 + 余弦检索。
type VectorIndex struct {
	Vectors [][]float64 `json:"vectors"`
	DocIDs  []string    `json:"doc_ids"`
	Available bool      `json:"available"`
	Reason  string      `json:"reason,omitempty"`
	Dim     int         `json:"dim"`
}

// NewVectorIndex 建索引。向量为空或维度不符时标 unavailable（不补零）。
func NewVectorIndex(vectors [][]float64, docIDs []string) *VectorIndex {
	idx := &VectorIndex{Vectors: vectors, DocIDs: docIDs, Available: false}
	if len(vectors) == 0 || len(vectors) != len(docIDs) {
		idx.Reason = "embedding 未返回向量或数量与文档不符"
		return idx
	}
	d := len(vectors[0])
	if d == 0 {
		idx.Reason = "向量维度为 0"
		return idx
	}
	for _, v := range vectors {
		if len(v) != d {
			idx.Reason = "向量维度不一致"
			return idx
		}
	}
	idx.Dim = d
	idx.Available = true
	return idx
}

// UnavailableVectorIndex 构造不可用的向量路（供融合剔除）。
func UnavailableVectorIndex(reason string) *VectorIndex {
	return &VectorIndex{Available: false, Reason: reason}
}

// Cosine 余弦相似度：零向量返回 0（保护，不 panic、不补零）。
func Cosine(a, b []float64) float64 {
	if len(a) == 0 || len(b) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += a[i] * b[i]
		na += a[i] * a[i]
		nb += b[i] * b[i]
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

// VectorHit 稠密命中。
type VectorHit struct {
	DocID string
	Score float64
	Index int
}

// Search 稠密 topN 余弦检索。
func (idx *VectorIndex) Search(queryVec []float64, topN int) []VectorHit {
	if !idx.Available {
		return []VectorHit{}
	}
	hits := make([]VectorHit, 0, len(idx.Vectors))
	for i, v := range idx.Vectors {
		hits = append(hits, VectorHit{DocID: idx.DocIDs[i], Score: Cosine(queryVec, v), Index: i})
	}
	sort.Slice(hits, func(i, j int) bool {
		if math.Abs(hits[i].Score-hits[j].Score) < 1e-9 {
			return hits[i].DocID < hits[j].DocID
		}
		return hits[i].Score > hits[j].Score
	})
	if topN > 0 && len(hits) > topN {
		hits = hits[:topN]
	}
	return hits
}
