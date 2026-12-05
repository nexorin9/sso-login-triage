package writeback

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestClient(t *testing.T) {
	var gotAuth, gotIdem, gotPath, gotMethod string
	var gotBody map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotMethod = r.URL.Path, r.Method
		gotAuth, gotIdem = r.Header.Get("Authorization"), r.Header.Get("Idempotency-Key")
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &gotBody)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(TicketResponse{TicketID: "ITSM-1", ReceiptID: "RCP-1", Status: "created"})
	}))
	defer srv.Close()

	c := NewClient(ClientConfig{BaseURL: srv.URL, Token: "secret-token", HTTPClient: srv.Client()})
	resp, err := c.CreateTicket(context.Background(), TicketRequest{
		ClusterID: "c1", SymptomClass: "password_error", AnswerText: "请重新登录",
		Evidence: []Evidence{{TicketID: "TK-001", LineNo: 3}},
		ConfirmedBy: "support-a", ConfirmedAt: "2026-11-19T09:00:00+08:00", BatchDate: "2026-11-19",
	}, "idem-key-1")
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/api/v1/tickets" || gotMethod != http.MethodPost {
		t.Errorf("URL/方法错误：%s %s", gotMethod, gotPath)
	}
	if gotAuth != "bearer secret-token" {
		t.Errorf("Authorization 头错误：%s", gotAuth)
	}
	if gotIdem != "idem-key-1" {
		t.Errorf("Idempotency-Key 头错误：%s", gotIdem)
	}
	// 请求体含 7 个规定字段。
	for _, field := range TicketRequestFields {
		if _, ok := gotBody[field]; !ok {
			t.Errorf("请求体缺字段 %s：%v", field, gotBody)
		}
	}
	if resp.TicketID != "ITSM-1" || resp.ReceiptID != "RCP-1" {
		t.Errorf("响应解析错误：%+v", resp)
	}
}

func TestClientMissingCredentials(t *testing.T) {
	os.Unsetenv("ITSM_BASE_URL")
	os.Unsetenv("ITSM_TOKEN")
	_, err := NewClientFromEnv()
	if err == nil || !strings.Contains(err.Error(), "ITSM_BASE_URL") {
		t.Errorf("缺 base_url 应点名变量：%v", err)
	}
	os.Setenv("ITSM_BASE_URL", "http://itsm.example")
	os.Unsetenv("ITSM_TOKEN")
	_, err = NewClientFromEnv()
	if err == nil || !strings.Contains(err.Error(), "ITSM_TOKEN") {
		t.Errorf("缺 token 应点名变量：%v", err)
	}
	os.Unsetenv("ITSM_BASE_URL")
	// 缺凭据时不应发出请求：NewClientFromEnv 直接返回错误，无客户端可调用。
	if _, err := NewClientFromEnv(); err == nil {
		t.Error("缺凭据应失败")
	}
}

func TestClassifyWriteStatus(t *testing.T) {
	if ClassifyWriteStatus(400) != "client_error" || ClassifyWriteStatus(500) != "server_error" {
		t.Error("写回状态码分类错误")
	}
}
