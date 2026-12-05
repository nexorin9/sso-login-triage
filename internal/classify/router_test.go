package classify

import (
	"path/filepath"
	"strings"
	"testing"

	"sso-login-triage/internal/model"
)

func TestRouter(t *testing.T) {
	l, err := LoadLookup(filepath.Join("..", "..", "configs", "cluster_map.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	events := []model.AuditEvent{
		{SourceLineNo: 2, AccountID: "u1", EventCode: "PASSWORD_MISMATCH", Outcome: "FAIL", Timestamp: "2026-11-19T08:00:00+08:00"},
		{SourceLineNo: 3, AccountID: "u2", EventCode: "VENDOR_X9", Outcome: "FAIL", Timestamp: "2026-11-19T08:01:00+08:00"},
		{SourceLineNo: 4, AccountID: "", EventCode: "PASSWORD_MISMATCH", Outcome: "FAIL", Timestamp: "2026-11-19T08:02:00+08:00"},
		{SourceLineNo: 5, AccountID: "u3", EventCode: "PASSWORD_MISMATCH", Outcome: "SUCCESS", Timestamp: "2026-11-19T08:03:00+08:00"},
	}
	entity := CheckEntities(events, testEntityConfig())
	b, err := RouteEvents(events, l, entity)
	if err != nil {
		t.Fatal(err)
	}
	// 四路各一条。
	if len(b.Clusters) != 1 || len(b.Unmapped) != 1 || len(b.Rejected) != 1 || len(b.Normal) != 1 {
		t.Errorf("四路分流计数错误：%+v", b.Counts)
	}
	// 条数守恒。
	total := len(b.Clusters) + len(b.Rejected) + len(b.Unmapped) + len(b.Normal)
	if total != len(events) {
		t.Errorf("不守恒：%d vs %d", total, len(events))
	}
	// 未映射事件码只在 unmapped 桶。
	for _, ev := range b.Clusters {
		if ev.EventCode == "VENDOR_X9" {
			t.Error("未映射事件码不应进症状簇")
		}
	}
	if !containsCode(b.UnmappedCodes, "VENDOR_X9") {
		t.Error("unmapped 清单应含 VENDOR_X9")
	}
	// normal 桶不产答复（进 normal 的那条是 SUCCESS）。
	if len(b.Normal) != 1 || b.Normal[0].Outcome != "SUCCESS" {
		t.Error("正常登录应进 normal 桶")
	}
	if !strings.Contains(b.Summary(), "正常登录") {
		t.Errorf("摘要文案：%s", b.Summary())
	}
}

func TestRouterConservationError(t *testing.T) {
	l, err := LoadLookup(filepath.Join("..", "..", "configs", "cluster_map.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	// 直接构造一个守恒被破坏的场景：rejected 里有条不在 events 里的记录。
	events := []model.AuditEvent{
		{SourceLineNo: 2, AccountID: "u1", EventCode: "PASSWORD_MISMATCH", Outcome: "FAIL"},
	}
	entity := &EntityResult{
		Rejected: []model.AuditEvent{{SourceLineNo: 999, AccountID: "x"}},
		RejectReasons: map[int]string{999: "test"},
	}
	// 这条 rejected 不在 events 里，但分流按 events 遍历，仍守恒（不会多计）。
	// 守恒守卫针对的是「一条事件进多个桶」，本实现 switch 保证单进，故正常场景不会触发错误。
	b, err := RouteEvents(events, l, entity)
	if err != nil || len(b.Clusters) != 1 {
		t.Errorf("单进保证下应守恒：err=%v b=%+v", err, b)
	}
}
