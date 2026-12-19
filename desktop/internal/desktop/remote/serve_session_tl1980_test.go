package desktopremote

// tl1980 模块 3：desktop 出站 serve-send span 对 + req id 头传播测试。
// 破坏即红对偶：头没带上（serve 侧收不到 → 跨进程断链）或行没落（观测
// 缺失）都直接红。

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func captureRemoteSlog(t *testing.T, fn func()) string {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(prev)
	fn()
	return buf.String()
}

func TestServeDoPostCarriesReqTraceHeaderAndSpans(t *testing.T) {
	var gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get(ReqTraceIDHeader)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	out := captureRemoteSlog(t, func() {
		resp, err := ServeDo(context.Background(), srv.Client(), http.MethodPost, srv.URL+"/submit", []byte("{}"))
		if err != nil {
			t.Fatalf("ServeDo: %v", err)
		}
		resp.Body.Close()
	})

	if !strings.HasPrefix(gotHeader, "req_") || len(gotHeader) != len("req_")+16 {
		t.Fatalf("serve 侧收到的 req id=%q，want req_<16hex>", gotHeader)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("serve-send 行数=%d want 2:\n%s", len(lines), out)
	}
	for _, want := range []string{"span=serve-send", "phase=begin"} {
		if !strings.Contains(lines[0], want) {
			t.Fatalf("begin 行缺 %q:\n%s", want, lines[0])
		}
	}
	if !strings.Contains(lines[1], "phase=end") || !strings.Contains(lines[1], "status=ok") {
		t.Fatalf("end 行缺 phase=end/status=ok:\n%s", lines[1])
	}
	if !strings.Contains(lines[0], "trace_id="+gotHeader) {
		t.Fatalf("行 trace_id 与头不一致:\n头=%s\n%s", gotHeader, out)
	}
}

func TestServeDoGetStaysSilent(t *testing.T) {
	var gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get(ReqTraceIDHeader)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	out := captureRemoteSlog(t, func() {
		resp, err := ServeDo(context.Background(), srv.Client(), http.MethodGet, srv.URL+"/sessions", nil)
		if err != nil {
			t.Fatalf("ServeDo GET: %v", err)
		}
		resp.Body.Close()
	})
	if gotHeader != "" {
		t.Fatalf("GET 不应携带 trace 头，实得 %q", gotHeader)
	}
	if strings.TrimSpace(out) != "" {
		t.Fatalf("GET 不应落 span 行:\n%s", out)
	}
}
