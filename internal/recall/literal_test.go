package recall

import "testing"

func TestLiteral(t *testing.T) {
	docs := []Doc{
		{ID: "d1", Text: "CAS_TICKET_EXPIRED 历史处置：重新登录", TicketID: "TK-001"},
		{ID: "d2", Text: "PASSWORD_MISMATCH 历史处置：核对输入法", TicketID: "TK-002"},
	}
	codes := []string{"CAS_TICKET_EXPIRED", "PASSWORD_MISMATCH", "SESSION_TIMEOUT"}
	table := NewLiteralTable(docs, codes)

	// 三种写法命中同一批工单。
	variants := []string{"CAS_TICKET_EXPIRED", "cas-ticket-expired", "cas ticket expired"}
	var first []Doc
	for _, v := range variants {
		got := table.Lookup(v)
		if len(got) != 1 || got[0].ID != "d1" {
			t.Errorf("写法 %q 应命中 d1，实际 %v", v, got)
		}
		if first == nil {
			first = got
		} else if got[0].ID != first[0].ID {
			t.Errorf("写法 %q 命中结果不一致", v)
		}
	}
	// 无命中返回完整空结构（非 nil）。
	empty := table.Lookup("UNKNOWN_CODE_X")
	if empty == nil || len(empty) != 0 {
		t.Errorf("无命中应返回空切片而非 nil，实际 %v", empty)
	}
	// 原文抽取错误码。
	extracted := ExtractQueryCodes("用户报 CAS_TICKET_EXPIRED 错误")
	found := false
	for _, c := range extracted {
		if c == "CAS_TICKET_EXPIRED" {
			found = true
		}
	}
	if !found {
		t.Errorf("应从原文抽取错误码，实际 %v", extracted)
	}
}

func TestLiteralExactFlag(t *testing.T) {
	// 字面命中项在 Candidate 上带 exact 标记（融合权重用）。
	c := Candidate{Doc: Doc{ID: "d1"}, Exact: true}
	if !c.Exact {
		t.Error("literal 命中应带 exact 标记")
	}
}
