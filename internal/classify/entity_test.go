package classify

import (
	"strings"
	"testing"

	"sso-login-triage/internal/model"
)

func testEntityConfig() TunableConfig {
	return TunableConfig{ConcurrentWindowMinutes: 10, ConcurrentMinTerminals: 2}
}

func TestEntity(t *testing.T) {
	// 同终端多账号 → rejected。
	events := []model.AuditEvent{
		{SourceLineNo: 2, AccountID: "u1", TerminalID: "PC-01", EventCode: "PASSWORD_MISMATCH", Outcome: "FAIL", Timestamp: "2026-11-19T08:00:00+08:00"},
		{SourceLineNo: 3, AccountID: "u2", TerminalID: "PC-01", EventCode: "PASSWORD_MISMATCH", Outcome: "FAIL", Timestamp: "2026-11-19T08:01:00+08:00"},
	}
	res := CheckEntities(events, testEntityConfig())
	if len(res.Rejected) != 2 || len(res.Accepted) != 0 {
		t.Errorf("同终端多账号应全进 rejected：%+v", res)
	}
	if !strings.Contains(res.RejectReasons[2], "R5") || !strings.Contains(res.RejectReasons[2], "同一终端") {
		t.Errorf("拒判理由应点名 R5：%s", res.RejectReasons[2])
	}

	// 空账号 → rejected。
	empty := []model.AuditEvent{{SourceLineNo: 5, AccountID: "", TerminalID: "PC-02", Outcome: "FAIL", Timestamp: "2026-11-19T08:00:00+08:00"}}
	res2 := CheckEntities(empty, testEntityConfig())
	if len(res2.Rejected) != 1 || !strings.Contains(res2.RejectReasons[5], "账号主键") {
		t.Errorf("空账号应拒判：%+v", res2)
	}
}

func TestEntityConcurrentShared(t *testing.T) {
	// 同账号 10 分钟窗内 2 个不同终端成功认证 → 疑似共用独立处理。
	events := []model.AuditEvent{
		{SourceLineNo: 2, AccountID: "u1", TerminalID: "PC-01", Outcome: "SUCCESS", Timestamp: "2026-11-19T08:00:00+08:00"},
		{SourceLineNo: 3, AccountID: "u1", TerminalID: "PC-02", Outcome: "SUCCESS", Timestamp: "2026-11-19T08:05:00+08:00"},
	}
	res := CheckEntities(events, testEntityConfig())
	if len(res.Shared) != 2 || len(res.SharedAccounts) != 1 || res.SharedAccounts[0] != "u1" {
		t.Errorf("并发共用应标 account_shared_suspect：%+v", res)
	}
	if len(res.Accepted) != 0 {
		t.Error("疑似共用不应进普通簇")
	}
}

func TestEntityThresholdConfigurable(t *testing.T) {
	events := []model.AuditEvent{
		{SourceLineNo: 2, AccountID: "u1", TerminalID: "PC-01", Outcome: "SUCCESS", Timestamp: "2026-11-19T08:00:00+08:00"},
		{SourceLineNo: 3, AccountID: "u1", TerminalID: "PC-02", Outcome: "SUCCESS", Timestamp: "2026-11-19T08:05:00+08:00"},
	}
	// 阈值改为 3 个终端 → 2 个终端不触发疑似共用。
	cfg := TunableConfig{ConcurrentWindowMinutes: 10, ConcurrentMinTerminals: 3}
	res := CheckEntities(events, cfg)
	if len(res.Shared) != 0 {
		t.Errorf("阈值改为 3 后不应触发，实际 shared=%d", len(res.Shared))
	}
	// 窗口改为 1 分钟 → 相隔 5 分钟不触发。
	cfg2 := TunableConfig{ConcurrentWindowMinutes: 1, ConcurrentMinTerminals: 2}
	res2 := CheckEntities(events, cfg2)
	if len(res2.Shared) != 0 {
		t.Errorf("窗口改为 1 分钟后不应触发，实际 shared=%d", len(res2.Shared))
	}
}
