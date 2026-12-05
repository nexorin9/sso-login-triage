package classify

import (
	"path/filepath"
	"strings"
	"testing"

	"sso-login-triage/internal/ingest"
	"sso-login-triage/internal/model"
)

func mapPath() string {
	return filepath.Join("..", "..", "configs", "cluster_map.yaml")
}

func TestMappingVersionAndUpdatedAt(t *testing.T) {
	l, err := LoadLookup(mapPath())
	if err != nil {
		t.Fatalf("LoadLookup: %v", err)
	}
	if strings.TrimSpace(l.Version()) == "" {
		t.Error("version 未读出")
	}
	if strings.TrimSpace(l.UpdatedAt()) == "" {
		t.Error("updated_at 未读出")
	}
	if l.Size() < 10 {
		t.Errorf("事件码条目数 %d，期望 ≥10", l.Size())
	}
}

func TestMappingFamiliesAndConfig(t *testing.T) {
	l, err := LoadLookup(mapPath())
	if err != nil {
		t.Fatalf("LoadLookup: %v", err)
	}
	m := l.Mapping()
	if len(m.Families) < 9 {
		t.Errorf("事件码族定义 %d，期望 ≥9", len(m.Families))
	}
	c := l.Config()
	if c.ConcurrentWindowMinutes != 10 || c.ConcurrentMinTerminals != 2 {
		t.Errorf("并发阈值读回异常：%+v", c)
	}
	if c.DefaultTopK != 8 || c.RRFK != 60 {
		t.Errorf("topK/RRF 阈值读回异常：%+v", c)
	}
	if c.RankWeights.Severity <= 0 || c.RankWeights.Hits <= 0 || c.RankWeights.Recency <= 0 {
		t.Errorf("排序权重读回异常：%+v", c.RankWeights)
	}
}

func TestUnmappedEventCodeNotInCluster(t *testing.T) {
	l, err := LoadLookup(mapPath())
	if err != nil {
		t.Fatalf("LoadLookup: %v", err)
	}
	events := []model.AuditEvent{
		{EventCode: "PASSWORD_MISMATCH", AccountID: "u1"},
		{EventCode: "VENDOR_EVENT_X9", AccountID: "u2"},
		{EventCode: "cas-ticket-expired", AccountID: "u3"}, // 写法变体应命中
	}
	unmapped := UnmappedCodes(events, l)
	if len(unmapped) != 1 || unmapped[0] != "VENDOR_EVENT_X9" {
		t.Fatalf("unmapped 桶 = %v，期望只有 VENDOR_EVENT_X9", unmapped)
	}
	family, ok := FamilyOf("VENDOR_EVENT_X9", l)
	if ok || family != "" {
		t.Errorf("未映射事件码不应归族，得到 family=%q ok=%v", family, ok)
	}
	family, ok = FamilyOf("CAS-TICKET-EXPIRED", l)
	if !ok || family != "cas_ticket_expired" {
		t.Errorf("写法变体应命中族 cas_ticket_expired，得到 %q %v", family, ok)
	}
}

func TestColumnAliasMappingAndMissing(t *testing.T) {
	cm, err := ingest.ResolveColumns([]string{"user", "code", "time", "ip"})
	if err != nil {
		t.Fatalf("变体列名应命中：%v", err)
	}
	if _, ok := cm.Lookup(ingest.ColAccountID); !ok {
		t.Error("user 应映射到 account_id")
	}
	// 缺 timestamp / event_code 两个必填列（只有 user、ip）。
	_, err = ingest.ResolveColumns([]string{"user", "ip"})
	if err == nil {
		t.Fatal("缺列应报错")
	}
	if !strings.Contains(err.Error(), "timestamp") || !strings.Contains(err.Error(), "event_code") {
		t.Errorf("错误应点名缺失的 timestamp 与 event_code，实际：%v", err)
	}
	if !strings.Contains(err.Error(), "缺失列") {
		t.Errorf("缺列错误文案应点名缺失列，实际：%v", err)
	}
	if !strings.Contains(err.Error(), "user") || !strings.Contains(err.Error(), "ip") {
		t.Errorf("缺列错误文案应列出实际列名，实际：%v", err)
	}
}
