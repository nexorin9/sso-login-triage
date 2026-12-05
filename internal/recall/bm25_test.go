package recall

import (
	"strings"
	"testing"
)

func TestBM25(t *testing.T) {
	docs := []Doc{
		{ID: "d1", Text: "CAS ticket 已过期请重新登录", TicketID: "TK-001"},
		{ID: "d2", Text: "密码输错账号锁定核对输入法", TicketID: "TK-002"},
		{ID: "d3", Text: "扫码一直转圈可能是 ticket 超时", TicketID: "TK-003"},
	}
	idx := NewBM25Index(docs, DefaultBM25Params())
	hits := idx.Search("ticket 过期", 5)
	if len(hits) == 0 {
		t.Fatal("应有命中")
	}
	if hits[0].Doc.ID != "d1" {
		t.Errorf("得分排序首条应为 d1，实际 %s（得分 %v）", hits[0].Doc.ID, hits[0].Score)
	}
	if hits[0].Score <= 0 {
		t.Error("命中得分应为正")
	}
	// 停用词不出现在倒排词表。
	for _, stop := range []string{"的", "了", "请"} {
		if idx.Terms()[stop] {
			t.Errorf("停用词 %q 不应在倒排词表", stop)
		}
	}
}

func TestBM25Truncation(t *testing.T) {
	params := DefaultBM25Params()
	params.MaxDocRunes = 20
	longDoc := Doc{ID: "big", Text: strings.Repeat("登录失败密码错误", 100)}
	idx := NewBM25Index([]Doc{longDoc}, params)
	if idx.Truncated < 1 {
		t.Errorf("超长字段应被截断并计数，实际 %d", idx.Truncated)
	}
}

func TestBM25EmptyQuery(t *testing.T) {
	idx := NewBM25Index([]Doc{{ID: "d1", Text: "密码错误"}}, DefaultBM25Params())
	hits := idx.Search("", 5)
	if len(hits) != 0 {
		t.Errorf("空查询应无命中，实际 %d", len(hits))
	}
}
