package ingest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"sso-login-triage/internal/model"
)

func apiEvent(code string) model.AuditEvent {
	return model.AuditEvent{
		Timestamp: "2026-11-19T08:00:00+08:00", AccountID: "u1", ClientIP: "10.0.0.1",
		TerminalID: "PC-01", EventCode: code, Outcome: "FAIL", RawMessage: "登录失败",
	}
}

func writePage(w http.ResponseWriter, events []model.AuditEvent, next string) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(apiPage{Events: events, NextCursor: next})
}

func TestAPIAdapterSuccess(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if r.URL.Path != "/api/v1/audit-events" {
			t.Errorf("路径错误：%s", r.URL.Path)
		}
		if !strings.HasPrefix(r.Header.Get("Authorization"), "bearer ") {
			t.Errorf("缺 bearer 头：%s", r.Header.Get("Authorization"))
		}
		writePage(w, []model.AuditEvent{apiEvent("PASSWORD_MISMATCH")}, "")
	}))
	defer srv.Close()

	res, err := ReadAPI(APIOptions{BaseURL: srv.URL, Token: "tok", HTTPClient: srv.Client(), MaxRetries: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Events) != 1 || res.PagesRead != 1 {
		t.Errorf("事件 %d / 页 %d，期望 1/1", len(res.Events), res.PagesRead)
	}
}

func TestAPIAdapter429ThenSuccess(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		writePage(w, []model.AuditEvent{apiEvent("CAS_TICKET_EXPIRED")}, "")
	}))
	defer srv.Close()

	res, err := ReadAPI(APIOptions{BaseURL: srv.URL, Token: "tok", HTTPClient: srv.Client(), MaxRetries: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Events) != 1 {
		t.Errorf("429 后应成功，事件数 %d", len(res.Events))
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Errorf("请求次数 %d，期望 2", calls)
	}
}

func TestAPIAdapter5xxExceeded(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprint(w, "boom")
	}))
	defer srv.Close()

	_, err := ReadAPI(APIOptions{BaseURL: srv.URL, Token: "tok", HTTPClient: srv.Client(), MaxRetries: 2})
	if err == nil {
		t.Fatal("5xx 超限应失败")
	}
	afe, ok := err.(*apiFetchError)
	if !ok || afe.Class != APIClassServer {
		t.Errorf("应分类为 server_error，实际：%v", err)
	}
	if atomic.LoadInt32(&calls) != 3 {
		t.Errorf("请求次数 %d，期望 3（1+2 重试）", calls)
	}
}

func TestAPIAdapter4xxNoRetry(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, "bad request")
	}))
	defer srv.Close()

	_, err := ReadAPI(APIOptions{BaseURL: srv.URL, Token: "tok", HTTPClient: srv.Client(), MaxRetries: 2})
	if err == nil {
		t.Fatal("4xx 应失败")
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Errorf("4xx 不重试，请求次数 %d，期望 1", calls)
	}
	if !strings.Contains(err.Error(), "4xx") || !strings.Contains(err.Error(), "不重试") {
		t.Errorf("4xx 文案错误：%v", err)
	}
}

func TestAPIAdapterPartialAndCheckpoint(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			writePage(w, []model.AuditEvent{apiEvent("PASSWORD_MISMATCH")}, "cursor-2")
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	res, err := ReadAPI(APIOptions{BaseURL: srv.URL, Token: "tok", HTTPClient: srv.Client(), MaxRetries: 0})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Partial || len(res.Events) != 1 {
		t.Errorf("部分成功应保留 1 条并标 partial：%+v", res)
	}
	if res.Checkpoint != "cursor-2" {
		t.Errorf("断点游标应持久化为 cursor-2，实际 %q", res.Checkpoint)
	}

	// 幂等重投去重：同一事件重复出现在两页，只保留一条。
	var dupCalls int32
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&dupCalls, 1)
		if n == 1 {
			writePage(w, []model.AuditEvent{apiEvent("PASSWORD_MISMATCH")}, "c2")
		} else {
			writePage(w, []model.AuditEvent{apiEvent("PASSWORD_MISMATCH")}, "")
		}
	}))
	defer srv2.Close()
	res2, err := ReadAPI(APIOptions{BaseURL: srv2.URL, Token: "tok", HTTPClient: srv2.Client(), MaxRetries: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Events) != 1 {
		t.Errorf("幂等重投应去重为 1 条，实际 %d", len(res2.Events))
	}
}

func TestAPIAdapterTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		writePage(w, []model.AuditEvent{}, "")
	}))
	defer srv.Close()

	client := &http.Client{Timeout: 20 * time.Millisecond}
	_, err := ReadAPI(APIOptions{BaseURL: srv.URL, Token: "tok", HTTPClient: client, MaxRetries: 0})
	if err == nil {
		t.Fatal("超时应失败")
	}
	afe, ok := err.(*apiFetchError)
	if !ok || afe.Class != APIClassTimeout {
		t.Errorf("应分类为 timeout，实际：%v", err)
	}
}

func TestParseRFC5424(t *testing.T) {
	// MSG 形态：结构化数据在 SD 里，字段齐全。
	line := `<165>1 2026-11-19T08:00:00Z HOST SSO - - [origin=x@1 account="u1" code="PASSWORD_MISMATCH" terminal="PC-01"] 用户输入密码错误`
	ev, err := ParseRFC5424(line)
	if err != nil {
		t.Fatal(err)
	}
	if ev.AccountID != "u1" || ev.EventCode != "PASSWORD_MISMATCH" {
		t.Errorf("SD 字段解析错误：%+v", ev)
	}
	if !strings.Contains(ev.RawMessage, "密码错误") {
		t.Errorf("MSG 原文未取到：%q", ev.RawMessage)
	}
	// 缺字段应报出缺哪个。
	_, err = ParseRFC5424(`<165>1 2026-11-19T08:00:00Z HOST SSO - - [origin=x@1] 只有原文没有字段`)
	if err == nil || !strings.Contains(err.Error(), "account_id") || !strings.Contains(err.Error(), "event_code") {
		t.Errorf("缺字段应报出字段名，实际：%v", err)
	}
}
