package netx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// 代理节点偶尔会直接掐断连接（客户端看到 EOF）；幂等的 GET 要自动重试，而不是马上报错。
func TestDoRetriesGetAfterConnectionDropped(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			conn, _, _ := w.(http.Hijacker).Hijack()
			_ = conn.Close() // 不回任何响应，客户端读到 EOF
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	req, _ := http.NewRequest(http.MethodGet, srv.URL, nil)
	resp, err := NewHub().Do(req)
	if err != nil {
		t.Fatalf("应该重试成功，实际：%v", err)
	}
	resp.Body.Close()
	if hits.Load() != 2 {
		t.Fatalf("请求次数 = %d，应为 2", hits.Load())
	}
}

func TestDoDoesNotRetryPostOrCanceledContext(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		conn, _, _ := w.(http.Hijacker).Hijack()
		_ = conn.Close()
	}))
	defer srv.Close()

	post, _ := http.NewRequest(http.MethodPost, srv.URL, nil)
	if _, err := NewHub().Do(post); err == nil {
		t.Fatal("POST 被掐断应当直接报错")
	}
	if hits.Load() != 1 {
		t.Fatalf("POST 不该重试，请求次数 = %d", hits.Load())
	}

	hits.Store(0)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	get, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	start := time.Now()
	if _, err := NewHub().Do(get); err == nil {
		t.Fatal("一直被掐断应当最终报错")
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("上下文取消后不该继续等着重试")
	}
}
