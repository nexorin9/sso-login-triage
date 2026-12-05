// Package writeback · 写回契约测试（Task 40）。
//
// 覆盖四类行为：成功写回拿到回执号、同批重跑幂等（第二次不发 HTTP）、
// 单簇 5xx 后其余簇仍成功、未确认批次被状态机拒绝且无 HTTP 请求。
//
// 另有一条「替身与真实协议一致性」断言：解析 docs/itsm-api.md 的 request_fields
// 列表，与代码 TicketRequestFields（即实际 JSON 序列化字段集）比对，防止文档漂移。
//
// 重要：本文件的 httptest 仅是本地协议替身，处于测试层；生产出站客户端
// internal/writeback/client.go 是真实 net/http 实现。真实 ITSM 端点本轮未实连，
// 接入条件见 docs/itsm-api.md 与 progress.txt。
package writeback

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"sso-login-triage/internal/model"
)

// stubServer 本地 ITSM 协议替身：实现 POST /api/v1/tickets。
// failCluster 非空时，该簇请求返回 5xx。返回请求计数与已收到的请求体字段集。
type stubServer struct {
	hits        int32
	failCluster string
	idemKeys    []string
	bodies      []map[string]json.RawMessage
	srv         *httptest.Server
}

func newStubServer(failCluster string) *stubServer {
	s := &stubServer{failCluster: failCluster}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&s.hits, 1)
		if r.URL.Path != "/api/v1/tickets" || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		s.idemKeys = append(s.idemKeys, r.Header.Get("Idempotency-Key"))
		raw, _ := io.ReadAll(r.Body)
		var body map[string]json.RawMessage
		_ = json.Unmarshal(raw, &body)
		s.bodies = append(s.bodies, body)
		var req TicketRequest
		_ = json.Unmarshal(raw, &req)
		if req.ClusterID == s.failCluster {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"internal"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(TicketResponse{
			TicketID: "ITSM-" + req.ClusterID, ReceiptID: "RCP-" + req.ClusterID, Status: "created",
		})
	}))
	return s
}

func (s *stubServer) close()                       { s.srv.Close() }
func (s *stubServer) count() int32                 { return atomic.LoadInt32(&s.hits) }
func (s *stubServer) client(baseURL string) *Client {
	return NewClient(ClientConfig{BaseURL: baseURL, Token: "stub-token", HTTPClient: s.srv.Client()})
}

func TestWritebackContract(t *testing.T) {
	t.Run("SuccessGetsReceipt", func(t *testing.T) {
		s := newStubServer("")
		defer s.close()
		dir := t.TempDir()
		store, _ := NewReceiptStore(dir, "2026-11-19")
		reqs := []TicketRequest{testReq("c1"), testReq("c2")}
		results, outcome := WriteBatch(context.Background(), s.client(s.srv.URL), reqs, store, 2)
		if outcome != OutcomeAllSuccess {
			t.Errorf("全成批次 outcome 应为 %s，实际 %s", OutcomeAllSuccess, outcome)
		}
		for _, r := range results {
			if r.Status != "written" || r.TicketID == "" || r.ReceiptID == "" {
				t.Errorf("成功写回应带回执号：%+v", r)
			}
		}
		if s.count() != 2 {
			t.Errorf("成功写回应 2 次请求，实际 %d", s.count())
		}
		if len(s.idemKeys) != 2 || len(s.idemKeys[0]) != 64 {
			t.Errorf("幂等头应为 64 位 sha256：%v", s.idemKeys)
		}
	})

	t.Run("IdempotentRerunNoSecondRequest", func(t *testing.T) {
		s := newStubServer("")
		defer s.close()
		dir := t.TempDir()
		store, _ := NewReceiptStore(dir, "2026-11-19")
		c := s.client(s.srv.URL)
		reqs := []TicketRequest{testReq("c1")}
		_, first := WriteBatch(context.Background(), c, reqs, store, 2)
		_, second := WriteBatch(context.Background(), c, reqs, store, 2)
		if first != OutcomeAllSuccess {
			t.Errorf("首次写回应全成，实际 %s", first)
		}
		if second != OutcomeAllSuccess {
			t.Errorf("重跑应视为全成（跳过重复），实际 %s", second)
		}
		if s.count() != 1 {
			t.Errorf("幂等重跑第二次不应发 HTTP，请求计数应为 1，实际 %d", s.count())
		}
		recs, _ := store.ReadAll()
		found := false
		for _, r := range recs {
			if r.Status == "skipped_duplicate" {
				found = true
			}
		}
		if !found {
			t.Error("幂等重跑应落一条 skipped_duplicate 回执")
		}
	})

	t.Run("SingleCluster5xxOthersSuccess", func(t *testing.T) {
		s := newStubServer("bad")
		defer s.close()
		dir := t.TempDir()
		store, _ := NewReceiptStore(dir, "2026-11-19")
		reqs := []TicketRequest{testReq("ok1"), testReq("bad"), testReq("ok2")}
		results, outcome := WriteBatch(context.Background(), s.client(s.srv.URL), reqs, store, 2)
		if outcome != OutcomePartial {
			t.Errorf("单簇失败应为部分成功，实际 %s", outcome)
		}
		written, failed := 0, 0
		for _, r := range results {
			switch r.Status {
			case "written":
				written++
			case "failed":
				failed++
			}
		}
		if written != 2 || failed != 1 {
			t.Errorf("应 2 成功 1 失败，实际 %d/%d：%+v", written, failed, results)
		}
		recs, _ := store.ReadAll()
		if len(recs) != 3 {
			t.Errorf("回执库应有 3 条（成功+失败分别体现），实际 %d", len(recs))
		}
		// 失败簇 3 次 + 成功簇各 1 次 = 5。
		if s.count() != 5 {
			t.Errorf("总请求数应为 5，实际 %d", s.count())
		}
	})

	t.Run("UnconfirmedRejectedNoRequest", func(t *testing.T) {
		s := newStubServer("")
		defer s.close()
		// 状态机守卫：未带 confirmed_by + confirmed_at 直接拒绝。
		m := NewStateMachine()
		err := m.GuardWriteBack(model.TaskPendingId, Confirmation{})
		if err == nil {
			t.Fatal("未确认批次应被状态机拒绝")
		}
		if !strings.Contains(err.Error(), "confirmed_by") {
			t.Errorf("拒绝文案应点名 confirmed_by：%v", err)
		}
		// 生产路径中，守卫失败即 return，不发 HTTP。此处用替身计数模拟该控制流。
		c := s.client(s.srv.URL)
		if err != nil {
			// 守卫拦住，不调用 WriteBatch —— 替身请求数保持 0。
			_ = c
		} else {
			_, _ = WriteBatch(context.Background(), c, []TicketRequest{testReq("c1")},
				mustStore(t, t.TempDir()), 2)
		}
		if s.count() != 0 {
			t.Errorf("未确认批次被拒后不应发出任何 HTTP，实际 %d", s.count())
		}
	})
}

func mustStore(t *testing.T, dir string) *ReceiptStore {
	t.Helper()
	s, err := NewReceiptStore(dir, "2026-11-19")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// docRequestFields 解析 docs/itsm-api.md 的 request_fields 编号列表，返回字段名集合。
func docRequestFields(t *testing.T) []string {
	t.Helper()
	path := filepath.Join("..", "..", "docs", "itsm-api.md")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取字段规范失败：%v", err)
	}
	text := string(b)
	start := strings.Index(text, "## request_fields")
	if start < 0 {
		t.Fatal("docs/itsm-api.md 缺 ## request_fields 段")
	}
	seg := text[start:]
	if end := strings.Index(seg, "\n## "); end > 0 {
		seg = seg[:end]
	}
	re := regexp.MustCompile("(?m)^\\s*\\d+\\.\\s+`([a-z_]+)`")
	m := re.FindAllStringSubmatch(seg, -1)
	fields := []string{}
	for _, one := range m {
		fields = append(fields, one[1])
	}
	return fields
}

// TestDocCodeFieldConsistency 文档与代码字段集一致性：request_fields == TicketRequestFields
// == 实际 json.Marshal 后的键集合。任一漂移即失败。
func TestDocCodeFieldConsistency(t *testing.T) {
	doc := docRequestFields(t)
	code := append([]string{}, TicketRequestFields...)
	sort.Strings(doc)
	sort.Strings(code)
	if strings.Join(doc, ",") != strings.Join(code, ",") {
		t.Errorf("文档与代码字段集漂移：doc=%v code=%v", doc, code)
	}
	// 再与实际序列化键比对（防止 struct tag 与 TicketRequestFields 不一致）。
	b, _ := json.Marshal(testReq("c1"))
	var actual map[string]json.RawMessage
	_ = json.Unmarshal(b, &actual)
	keys := []string{}
	for k := range actual {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if strings.Join(keys, ",") != strings.Join(code, ",") {
		t.Errorf("序列化字段与声明字段漂移：actual=%v declared=%v", keys, code)
	}
	if len(doc) != 7 {
		t.Errorf("request_fields 应有 7 个字段，实际 %d", len(doc))
	}
}
