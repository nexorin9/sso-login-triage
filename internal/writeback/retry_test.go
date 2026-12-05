package writeback

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func testReq(cluster string) TicketRequest {
	return TicketRequest{ClusterID: cluster, SymptomClass: "password_error", AnswerText: "答复",
		ConfirmedBy: "support-a", ConfirmedAt: "2026-11-19T09:00:00+08:00", BatchDate: "2026-11-19"}
}

func TestRetry(t *testing.T) {
	t.Run("SingleCluster5xxOthersSuccess", func(t *testing.T) {
		var hits int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req TicketRequest
			b := make([]byte, 2048)
			n, _ := r.Body.Read(b)
			json.Unmarshal(b[:n], &req)
			atomic.AddInt32(&hits, 1)
			if req.ClusterID == "bad" {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			json.NewEncoder(w).Encode(TicketResponse{TicketID: "ITSM-" + req.ClusterID, ReceiptID: "RCP", Status: "created"})
		}))
		defer srv.Close()
		c := NewClient(ClientConfig{BaseURL: srv.URL, Token: "t", HTTPClient: srv.Client()})
		dir := t.TempDir()
		store, _ := NewReceiptStore(dir, "2026-11-19")
		reqs := []TicketRequest{testReq("ok1"), testReq("bad"), testReq("ok2")}
		results, outcome := WriteBatch(context.Background(), c, reqs, store, 2)
		if outcome != OutcomePartial {
			t.Errorf("单簇失败应为部分成功，实际 %s", outcome)
		}
		written := 0
		for _, r := range results {
			if r.Status == "written" {
				written++
			}
		}
		if written != 2 {
			t.Errorf("其余簇应写回成功，实际 %d", written)
		}
		// 失败簇请求 3 次 + 2 个成功簇各 1 次 = 5。
		if atomic.LoadInt32(&hits) != 5 {
			t.Errorf("总请求数应为 5，实际 %d", hits)
		}
	})

	t.Run("4xxNoRetry", func(t *testing.T) {
		var hits int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&hits, 1)
			w.WriteHeader(http.StatusBadRequest)
		}))
		defer srv.Close()
		c := NewClient(ClientConfig{BaseURL: srv.URL, Token: "t", HTTPClient: srv.Client()})
		res := WriteWithRetry(context.Background(), c, testReq("c1"), "k", 2)
		if res.Status != "rejected" || res.Attempts != 1 || atomic.LoadInt32(&hits) != 1 {
			t.Errorf("4xx 不重试：%+v hits=%d", res, hits)
		}
	})

	t.Run("5xxExceeded", func(t *testing.T) {
		var hits int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&hits, 1)
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer srv.Close()
		c := NewClient(ClientConfig{BaseURL: srv.URL, Token: "t", HTTPClient: srv.Client()})
		res := WriteWithRetry(context.Background(), c, testReq("c1"), "k", 2)
		if res.Status != "failed" || res.Attempts != 3 || atomic.LoadInt32(&hits) != 3 {
			t.Errorf("5xx 超限应 3 次请求并记 failed：%+v hits=%d", res, hits)
		}
	})
}
