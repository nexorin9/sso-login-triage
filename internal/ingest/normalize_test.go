package ingest

import (
	"strings"
	"testing"
	"time"

	"sso-login-triage/internal/model"
)

func TestNormalizeChain(t *testing.T) {
	// 五步各自可单独断言。
	got := StepRemovePunct("用户，登录失败！ 请重试。")
	if strings.Contains(got, "，") || strings.Contains(got, "！") {
		t.Errorf("去标点失败：%q", got)
	}
	if StepNormalize("PASSWORD　ABC") != "password abc" {
		t.Errorf("归一失败：%q", StepNormalize("PASSWORD　ABC"))
	}
	if strings.Contains(StepStopWords("我 登录 失败 了"), "我") || strings.Contains(StepStopWords("我 登录 失败 了"), "了") {
		t.Error("停用词未过滤")
	}
	syn := StepSynonyms("扫码")
	if !strings.Contains(syn, "扫码枪") || !strings.Contains(syn, "扫码") {
		t.Errorf("同义词扩展失败：%q", syn)
	}
	py, degraded := StepPinyinFallback("密码")
	if !degraded || !strings.Contains(py, "mi") {
		t.Errorf("pinyin 兜底失败：%q degraded=%v", py, degraded)
	}

	// 整链：同义词扩展命中。
	res := NormalizeMessage("用户扫码一直转圈")
	if !strings.Contains(res.Text, "扫码") || !strings.Contains(res.Text, "扫描") {
		t.Errorf("整链同义词扩展失败：%q", res.Text)
	}
}

func TestNormalizeDegraded(t *testing.T) {
	// 纯 ASCII 不触发 pinyin 兜底。
	res := NormalizeMessage("CAS ticket expired please relogin")
	if res.Degraded {
		t.Error("纯英文不应触发 pinyin 降级")
	}
	// 含未覆盖汉字触发。
	res2 := NormalizeMessage("密码过期")
	if !res2.Degraded {
		t.Error("汉字应触发 pinyin 兜底并在 doctor 报告")
	}
}

func TestDedupe(t *testing.T) {
	ev := model.AuditEvent{AccountID: "u1", TerminalID: "PC-01", EventCode: "PASSWORD_MISMATCH", Timestamp: "2026-11-19T08:00:00+08:00"}
	events := []model.AuditEvent{ev, ev, ev, model.AuditEvent{AccountID: "u2", EventCode: "CAS_TICKET_EXPIRED", Timestamp: "2026-11-19T08:01:00+08:00"}}
	res := DedupeEvents(events, nil)
	if len(res.Events) != 2 || res.Removed != 2 {
		t.Errorf("去重后 %d 条，移除 %d，期望 2/2", len(res.Events), res.Removed)
	}
	if res.DuplicateRate <= 0 {
		t.Error("应输出重复投递率")
	}
	// 有 event_id 时按 id 去重。
	res2 := DedupeEvents(events, []string{"e1", "e1", "e1", "e2"})
	if len(res2.Events) != 2 {
		t.Errorf("event_id 去重后应 2 条，实际 %d", len(res2.Events))
	}
}

func TestBatchStartFilter(t *testing.T) {
	start, _ := time.ParseInLocation("2006-01-02", "2026-11-19", BatchLocation)
	events := []model.AuditEvent{
		{Timestamp: "2026-11-19T08:00:00+08:00", AccountID: "u1", RawMessage: "失败"},
		{Timestamp: "2026-11-18T23:00:00+08:00", AccountID: "u2", RawMessage: "前一日"}, // 应过滤
		{Timestamp: "", AccountID: "", RawMessage: ""},                              // 全空占位应过滤
	}
	out, removed := FilterByBatchStart(events, start)
	if len(out) != 1 || removed != 2 {
		t.Errorf("批次起点过滤后 %d 条，移除 %d，期望 1/2", len(out), removed)
	}
}
