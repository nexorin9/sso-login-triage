package recall

import "testing"

func TestVector(t *testing.T) {
	vectors := [][]float64{
		{1, 0, 0},
		{0, 1, 0},
		{0.9, 0.1, 0},
	}
	idx := NewVectorIndex(vectors, []string{"d1", "d2", "d3"})
	if !idx.Available {
		t.Fatalf("索引应可用：%s", idx.Reason)
	}
	hits := idx.Search([]float64{1, 0, 0}, 3)
	if len(hits) < 2 {
		t.Fatalf("应有命中，实际 %d", len(hits))
	}
	if hits[0].DocID != "d1" {
		t.Errorf("最相似应为 d1，实际 %s", hits[0].DocID)
	}
	// 零向量不 panic。
	if got := Cosine([]float64{0, 0, 0}, []float64{1, 2, 3}); got != 0 {
		t.Errorf("零向量余弦应为 0，实际 %v", got)
	}
	_ = idx.Search([]float64{0, 0, 0}, 3) // 不 panic
}

func TestVectorUnavailable(t *testing.T) {
	bad := NewVectorIndex([][]float64{{1, 2}, {3}}, []string{"d1", "d2"})
	if bad.Available || bad.Reason == "" {
		t.Error("维度不一致应标 unavailable 并给原因")
	}
	none := NewVectorIndex(nil, nil)
	if none.Available {
		t.Error("无向量应标 unavailable")
	}
	u := UnavailableVectorIndex("embedding HTTP 500")
	if u.Available || u.Reason != "embedding HTTP 500" {
		t.Error("不可用路应带原因")
	}
	// 不可用路检索返回空，不参与融合。
	if hits := u.Search([]float64{1, 2}, 5); len(hits) != 0 {
		t.Errorf("不可用路不应产生命中：%v", hits)
	}
}
