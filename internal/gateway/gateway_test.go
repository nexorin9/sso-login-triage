package gateway

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testConfig(base string) GatewayConfig {
	return GatewayConfig{
		BaseURL: base, APIKey: "k", Model: "qwen-test",
		Timeout: 2 * time.Second, ShortTimeout: 500 * time.Millisecond,
		LongTimeout: 2 * time.Second, MaxRetries: 2,
	}
}

func chatOKResp(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprint(w, `{"choices":[{"message":{"content":"{\"cluster_id\":\"c1\",\"answer\":[\"原因\"],\"hits\":[]}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5},"model":"qwen-test"}`)
}

func TestGatewayProtocol(t *testing.T) {
	var gotBody, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("URL 路径 %q", r.URL.Path)
		}
		gotAuth = r.Header.Get("Authorization")
		buf := make([]byte, 4096)
		n, _ := r.Body.Read(buf)
		gotBody = string(buf[:n])
		chatOKResp(w)
	}))
	defer srv.Close()

	g := New(testConfig(srv.URL))
	resp, err := g.Chat(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "hi"}}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(gotAuth, "bearer ") {
		t.Errorf("请求头缺 bearer：%q", gotAuth)
	}
	if !strings.Contains(gotBody, "qwen-test") || !strings.Contains(gotBody, "messages") {
		t.Errorf("请求体缺 model/messages：%s", gotBody)
	}
	if !strings.Contains(gotBody, `"temperature":0`) {
		t.Errorf("temperature 应为 0：%s", gotBody)
	}
	if resp.Usage.InputTokens != 10 || resp.Usage.OutputTokens != 5 {
		t.Errorf("usage 解析错误：%+v", resp.Usage)
	}
	if resp.FinishReason != "stop" {
		t.Errorf("finish_reason 解析错误：%q", resp.FinishReason)
	}
}

func TestGatewayMissingField(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"choices":[]}`)
	}))
	defer srv.Close()
	g := New(testConfig(srv.URL))
	_, err := g.Chat(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "x"}}})
	if err == nil || !strings.Contains(err.Error(), "choices") {
		t.Errorf("缺字段应报出缺哪个：%v", err)
	}
}

func TestGatewayMissingEnv(t *testing.T) {
	os.Unsetenv("MODEL_BASE_URL")
	os.Unsetenv("MODEL_NAME")
	_, err := LoadGatewayConfig()
	if err == nil || !strings.Contains(err.Error(), "MODEL_BASE_URL") {
		t.Errorf("缺 base_url 应点名变量名：%v", err)
	}
	os.Setenv("MODEL_BASE_URL", "http://x")
	os.Unsetenv("MODEL_NAME")
	_, err = LoadGatewayConfig()
	if err == nil || !strings.Contains(err.Error(), "MODEL_NAME") {
		t.Errorf("缺 model 应点名变量名：%v", err)
	}
	os.Unsetenv("MODEL_BASE_URL")
}

func TestRetryFiveClasses(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { chatOKResp(w) }))
		defer srv.Close()
		g := New(testConfig(srv.URL))
		if _, err := g.Chat(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "x"}}}); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("429ThenSuccess", func(t *testing.T) {
		var calls int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if atomic.AddInt32(&calls, 1) == 1 {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			chatOKResp(w)
		}))
		defer srv.Close()
		g := New(testConfig(srv.URL))
		if _, err := g.Chat(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "x"}}}); err != nil {
			t.Fatal(err)
		}
		if atomic.LoadInt32(&calls) != 2 {
			t.Errorf("429 后成功应 2 次请求，实际 %d", calls)
		}
	})

	t.Run("5xxExhausted", func(t *testing.T) {
		var calls int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&calls, 1)
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer srv.Close()
		g := New(testConfig(srv.URL))
		_, err := g.Chat(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "x"}}})
		ge, ok := err.(*GatewayError)
		if !ok {
			t.Fatalf("应返回 GatewayError，实际 %T %v", err, err)
		}
		if atomic.LoadInt32(&calls) != 3 {
			t.Errorf("5xx 超限应 3 次请求，实际 %d", calls)
		}
		if ge.Class != ErrClassUnreachable && ge.Class != ErrClassTimeout {
			t.Errorf("5xx 耗尽应分类 unreachable/timeout，实际 %s", ge.Class)
		}
	})

	t.Run("4xxNoRetry", func(t *testing.T) {
		var calls int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&calls, 1)
			w.WriteHeader(http.StatusBadRequest)
		}))
		defer srv.Close()
		g := New(testConfig(srv.URL))
		_, err := g.Chat(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "x"}}})
		ge := err.(*GatewayError)
		if atomic.LoadInt32(&calls) != 1 || ge.Attempt != 1 {
			t.Errorf("4xx 不重试，请求次数应为 1：%d", calls)
		}
		if ge.Class != ErrClassProtocol {
			t.Errorf("4xx 应分类 protocol_error，实际 %s", ge.Class)
		}
	})

	t.Run("schemaErrorClass", func(t *testing.T) {
		// 四类错误分类各有断言（schema_error 在 schema_test.go 详测）。
		if ClassifyHTTPError(0, nil) != ErrClassUnreachable ||
			ClassifyHTTPError(0, fmt.Errorf("context deadline exceeded")) != ErrClassTimeout ||
			ClassifyHTTPError(400, nil) != ErrClassProtocol {
			t.Error("错误分类不符")
		}
	})
}
