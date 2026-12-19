package serve

// req_trace_tl1980.go — tl1980 观测基建二期模块 3 的 serve 侧收口：请求携带
// X-Reasonix-Req-Id 头（desktop 远程客户端出站打点 serve-send span 时附上，
// 同一 req id 作为双方 trace_id）时，围绕 handler 执行落 serve-recv
// begin/end span 对（进 serve.log，desktop 侧 serve-send 落 desktop.log，
// 脚本按 trace_id 合并即得跨进程瀑布）。
//
// 无头的请求零开销直通（老客户端/浏览器前端不受影响）；SSE 长连不落对
// （GET /events 无头直通；有头 GET 也有 statusWriter 的 Flush 透传兜底）。
// 行只带 req id / 毫秒 / 状态类枚举——红线同 internal/turntrace。

import (
	"net/http"
	"strings"
	"time"

	"reasonix/internal/turntrace"
)

// ReqTraceIDHeader 是跨进程 trace 传播头。desktop 侧
// desktop/internal/desktop/remote 持同一字面量（跨模块常量不共享——schema
// 文档是权威钉面，与 ExpectedSessionPathHeader 同例）。
const ReqTraceIDHeader = "X-Reasonix-Req-Id"

// reqTraceMiddleware 对携带 trace 头的请求落 serve-recv span 对。
func reqTraceMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := strings.TrimSpace(r.Header.Get(ReqTraceIDHeader))
		if reqID == "" || !validReqTraceID(reqID) {
			next.ServeHTTP(w, r)
			return
		}
		start := time.Now()
		turntrace.SpanNote("serve-recv", reqID, "begin", 0, "")
		sw := &traceStatusWriter{ResponseWriter: w, code: http.StatusOK}
		next.ServeHTTP(sw, r)
		turntrace.SpanNote("serve-recv", reqID, "end", time.Since(start).Milliseconds(), httpStatusClass(sw.code))
	})
}

// validReqTraceID 防御：只接受本体系生成的形态（req_<hex>），外来任意头值
// 不进观测行（id 面即攻击面的老规矩）。
func validReqTraceID(id string) bool {
	if len(id) != len("req_")+16 || !strings.HasPrefix(id, "req_") {
		return false
	}
	for _, c := range id[len("req_"):] {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// httpStatusClass 把状态码折成枚举类（ok / redirect / client-error /
// server-error）——观测行不携带完整状态行文案。
func httpStatusClass(code int) string {
	switch {
	case code >= 200 && code < 300:
		return "ok"
	case code >= 300 && code < 400:
		return "redirect"
	case code >= 400 && code < 500:
		return "client-error"
	default:
		return "server-error"
	}
}

// traceStatusWriter 捕获状态码并透传 Flush（SSE 兜底）。
type traceStatusWriter struct {
	http.ResponseWriter
	code int
}

func (w *traceStatusWriter) WriteHeader(code int) {
	w.code = code
	w.ResponseWriter.WriteHeader(code)
}

// Flush 透传：/events 等 SSE handler 的 flush 语义不被观测层破坏。
func (w *traceStatusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
