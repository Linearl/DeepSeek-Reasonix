package serve

// tl1980 模块 3：serve 侧 serve-recv span 对的中间件测试。

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func captureServeSlog(t *testing.T, fn func()) string {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(prev)
	fn()
	return buf.String()
}

func TestReqTraceMiddlewareSpansTaggedRequests(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot) // 418 → client-error
		_, _ = w.Write([]byte("done"))
	})
	h := reqTraceMiddleware(inner)

	out := captureServeSlog(t, func() {
		req := httptest.NewRequest(http.MethodPost, "/submit", nil)
		req.Header.Set(ReqTraceIDHeader, "req_0123456789abcdef")
		h.ServeHTTP(httptest.NewRecorder(), req)
	})
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("行数=%d want 2:\n%s", len(lines), out)
	}
	for _, want := range []string{"span=serve-recv", "trace_id=req_0123456789abcdef", "feature=turn-trace"} {
		if !strings.Contains(lines[0], want) || !strings.Contains(lines[1], want) {
			t.Fatalf("span 行缺 %q:\n%s", want, out)
		}
	}
	if !strings.Contains(lines[0], "phase=begin") || !strings.Contains(lines[1], "phase=end") {
		t.Fatalf("phase 形态错误:\n%s", out)
	}
	if !strings.Contains(lines[1], "status=client-error") {
		t.Fatalf("end 行缺状态类枚举:\n%s", out)
	}
}

func TestReqTraceMiddlewarePassesUntaggedThrough(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	h := reqTraceMiddleware(inner)
	out := captureServeSlog(t, func() {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/submit", nil))
		// 形态不符的外来头值也不进观测行（id 面防御）
		req := httptest.NewRequest(http.MethodPost, "/submit", nil)
		req.Header.Set(ReqTraceIDHeader, "injected value with spaces")
		h.ServeHTTP(httptest.NewRecorder(), req)
	})
	if strings.TrimSpace(out) != "" {
		t.Fatalf("无头/坏头请求不得产行:\n%s", out)
	}
}

func TestTraceStatusWriterFlushPassthrough(t *testing.T) {
	inner := http.NewServeMux()
	inner.HandleFunc("GET /events", func(w http.ResponseWriter, _ *http.Request) {
		f, ok := w.(http.Flusher)
		if !ok {
			t.Fatal("handler 侧拿不到 Flusher——观测层破坏了 SSE 语义")
		}
		f.Flush()
	})
	h := reqTraceMiddleware(inner)
	req := httptest.NewRequest(http.MethodGet, "/events", nil)
	req.Header.Set(ReqTraceIDHeader, "req_0123456789abcdef")
	h.ServeHTTP(httptest.NewRecorder(), req)
}
