package classify

import (
	"path/filepath"
	"testing"

	"sso-login-triage/internal/model"
)

func clusterLookup(t *testing.T) *Lookup {
	t.Helper()
	l, err := LoadLookup(filepath.Join("..", "..", "configs", "cluster_map.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func ev(line int, code, term, acct, ts, raw string) model.AuditEvent {
	return model.AuditEvent{SourceLineNo: line, EventCode: code, TerminalID: term, AccountID: acct, Timestamp: ts, RawMessage: raw}
}

func TestCluster(t *testing.T) {
	l := clusterLookup(t)
	opts := ClusterOptions{WindowMinutes: 30, Lookup: l}
	// 同族同终端同窗 + 原话语义重叠 → 一簇。
	events := []model.AuditEvent{
		ev(2, "PASSWORD_MISMATCH", "PC-01", "u1", "2026-11-19T08:00:00+08:00", "用户密码输错"),
		ev(3, "PASSWORD_MISMATCH", "PC-01", "u2", "2026-11-19T08:05:00+08:00", "密码输入错误"),
	}
	clusters := ClusterBatch(events, opts)
	if len(clusters) != 1 {
		t.Fatalf("同族同终端同窗应聚为一簇，实际 %d 簇", len(clusters))
	}
	c := clusters[0]
	if c.Count != 2 || c.AccountCount != 2 || c.TerminalCount != 1 {
		t.Errorf("簇内统计错误：%+v", c)
	}
	if c.SpanSeconds != 300 {
		t.Errorf("时间跨度应为 300 秒，实际 %d", c.SpanSeconds)
	}
	// 同一批次两次运行簇 ID 一致（不含运行时刻）。
	c2 := ClusterBatch(events, opts)[0]
	if c.ID != c2.ID {
		t.Errorf("簇 ID 不稳定：%s vs %s", c.ID, c2.ID)
	}
}

func TestClusterWindowSplit(t *testing.T) {
	l := clusterLookup(t)
	opts := ClusterOptions{WindowMinutes: 5, Lookup: l} // 5 分钟窗
	// 同族同终端但间隔 1 小时 → 不并簇。
	events := []model.AuditEvent{
		ev(2, "CAS_TICKET_EXPIRED", "PC-01", "u1", "2026-11-19T08:00:00+08:00", "ticket 过期重新登录"),
		ev(3, "CAS_TICKET_EXPIRED", "PC-01", "u2", "2026-11-19T09:00:00+08:00", "ticket 过期重新登录"),
	}
	clusters := ClusterBatch(events, opts)
	if len(clusters) != 2 {
		t.Errorf("跨窗事件不应并簇，实际 %d 簇", len(clusters))
	}
}

func TestClusterDifferentTerminals(t *testing.T) {
	l := clusterLookup(t)
	opts := ClusterOptions{WindowMinutes: 30, Lookup: l}
	events := []model.AuditEvent{
		ev(2, "PASSWORD_MISMATCH", "PC-01", "u1", "2026-11-19T08:00:00+08:00", "密码输错"),
		ev(3, "PASSWORD_MISMATCH", "PC-99", "u2", "2026-11-19T08:01:00+08:00", "密码输错"),
	}
	clusters := ClusterBatch(events, opts)
	if len(clusters) != 2 {
		t.Errorf("不同终端域应分簇，实际 %d 簇", len(clusters))
	}
}
