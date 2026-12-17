package servepool

// tl2220: gateway-root /events semantics（件E）——GC 连网关根（未填项目）拉
// /events 恒 404，旧版 GC 以 3s 节奏无限重连（desktop.log 20261213
// 23:55:46/47/49 三连实证）。改答 501+JSON 语义体（「gateway root has no
// event stream; use /p/<id>/events」），让客户端能区分「路由本身不提供事件
// 流」（永久事实，停手）与「暂时不可用」（可重试），不再把 404 当瞬时故障。
//
// 断言面：①根 /events 返回 501（非 404/200）；②body 是 JSON 语义体，含
// "gateway root has no event stream" 与 "/p/<id>/events" 指引；③破坏即红对偶
// ——去掉 ServeHTTP 里 /events 那条 case 即回落 404，本测试即红；④非 GET
// 方法（POST/HEAD 等）不落入该语义分支，仍走 default 404（精确 method 匹配，
// 不误吞其它路径）。

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestGatewayRootEventsNotImplemented pins the 501+semantic-body contract for
// a GET on the gateway root /events. Break-me-red twin: remove the
// `case r.Method == http.MethodGet && r.URL.Path == "/events":` branch in
// ServeHTTP and this test fails (status drops to 404, body is http.NotFound's
// plain text with no semantic hint).
func TestGatewayRootEventsNotImplemented(t *testing.T) {
	m := newTestManager(t)
	g := NewGateway(m, "secret")
	ts := httptest.NewServer(g)
	defer ts.Close()

	req, err := http.NewRequest(http.MethodGet, ts.URL+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	// ① Status must be 501 (Not Implemented) — not 404 (route-missing) and
	// not 200 (streaming).
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("GET /events status = %d (%s), want 501", resp.StatusCode, body)
	}

	// ② Body must be the semantic JSON, carrying both the "why" and the
	// "where to go instead" so a client can stop retrying and redirect to a
	// per-project stream. Note the gateway's writeJSONStatus HTML-escapes via
	// json.Marshal (task 415 reflected-XSS guard; Marshal since tl2297 — same
	// escaping, sanitizer-recognized), so "<id>" arrives as "<id>" — assert
	// the escaped form, not the literal.
	s := string(body)
	if !strings.Contains(s, "gateway root has no event stream") {
		t.Fatalf("body missing semantic message: %s", s)
	}
	if !strings.Contains(s, "/p/\\u003cid\\u003e/events") {
		t.Fatalf("body missing redirect hint (want escaped \\u003c form): %s", s)
	}
	if !strings.Contains(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("content-type = %q, want application/json", resp.Header.Get("Content-Type"))
	}
}

// TestGatewayRootEventsOnlyGET: non-GET methods on /events do NOT get the
// 501 semantic body — they fall through to the 404 default (the case is
// method-exact on GET, same narrow-matching discipline as the bus path
// exemption). Break-me-red twin: widen the case to all methods and this
// fails (POST /events would then answer 501 instead of 404).
func TestGatewayRootEventsOnlyGET(t *testing.T) {
	m := newTestManager(t)
	g := NewGateway(m, "secret")
	ts := httptest.NewServer(g)
	defer ts.Close()

	for _, method := range []string{http.MethodPost, http.MethodHead, http.MethodDelete} {
		req, err := http.NewRequest(method, ts.URL+"/events", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer secret")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s /events status = %d, want 404 (non-GET must not get 501 semantics)", method, resp.StatusCode)
		}
	}
}
