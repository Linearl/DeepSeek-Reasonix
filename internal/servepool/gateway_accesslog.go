package servepool

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// loggingResponseWriter captures the status code and buffers the response
// body for the gateway access log. The buffer is bounded (64 KiB) and only
// consulted on 5xx responses to extract the JSON "error" field — it is not
// a general response-body logger. tl2219: 503 bodies ("project serve not
// ready"/spawn error text) must land in the access log so remote-client
// triage does not have to guess at the failure reason.
type loggingResponseWriter struct {
	http.ResponseWriter
	status int
	// bodyBuf accumulates Write() output (capped at accessLogBodyMax) so the
	// deferred access log can parse out an error message on 5xx. It is written
	// to the wrapped writer in full — this is a sidecar, not a filter.
	bodyBuf bytes.Buffer
}

// accessLogBodyMax caps how much of a 5xx response body is buffered for
// error-field extraction. 503 JSON error bodies here are one-line messages;
// anything larger is truncated before parsing (see extractErrorField).
const accessLogBodyMax = 64 << 10

func (rec *loggingResponseWriter) logRequest(r *http.Request, start time.Time) {
	// Access log for the phone-connect/disconnect triage (2026-09-01
	// desktop deaths): every request records method, path, status,
	// duration, and remote address in the desktop rolling log.
	// tl2219: append device-id (X-Reasonix-Device-Id, GC sends this on
	// every request) when present so same-IP GC-vs-browser traffic is
	// distinguishable; on 5xx also append the JSON "error" field from the
	// buffered response body so the 503 reason ("project serve not ready",
	// spawn failure text) is visible without guessing.
	device := strings.TrimSpace(r.Header.Get(deviceIDHeader))
	extra := ""
	if device != "" && !isPlanPath(r.URL.Path) {
		extra += " device=" + device
	}
	if rec.status >= 500 {
		if errMsg := extractErrorField(rec.bodySnapshot()); errMsg != "" {
			extra += " error=" + strconv.Quote(errMsg)
		}
	}
	log.Printf("[gateway] %s %s -> %d in %s remote=%s%s", r.Method, r.URL.Path, rec.status, time.Since(start).Round(time.Millisecond), r.RemoteAddr, extra)
}

func (w *loggingResponseWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *loggingResponseWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if w.bodyBuf.Len() < accessLogBodyMax {
		room := accessLogBodyMax - w.bodyBuf.Len()
		if len(p) <= room {
			w.bodyBuf.Write(p)
		} else {
			w.bodyBuf.Write(p[:room])
		}
	}
	return w.ResponseWriter.Write(p)
}

// bodySnapshot returns the buffered response body (up to accessLogBodyMax).
// Safe to call after the handler completes; the buffer is only written by the
// single request goroutine that owns this ResponseWriter.
func (w *loggingResponseWriter) bodySnapshot() string {
	return w.bodyBuf.String()
}

// Flush forwards to the wrapped writer when it supports flushing. The MCP
// streamable transport (mounted at /mcp, tl 1182) answers with SSE and
// type-asserts http.Flusher on the handler's writer — without this proxy
// the assertion fails against the logging wrapper and the client's
// standalone SSE channel never completes its handshake, wedging session
// close.
func (w *loggingResponseWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// deviceIDHeader is the per-request device identity header sent by GC on
// every request (tl538). Mirrored from internal/serve (which owns the serve
// side constant) so the gateway access log can attribute a request to a
// device without importing the serve package.
const deviceIDHeader = "X-Reasonix-Device-Id"

// extractErrorField pulls the "error" string out of a JSON response body
// ({"error":"..."} shape, the gateway's own 503/500 writeJSONStatus payloads).
// Non-JSON input or a body without an "error" field returns "". The body is
// already bounded by accessLogBodyMax; this only parses, never logs raw body.
func extractErrorField(body string) string {
	body = strings.TrimSpace(body)
	if body == "" || !strings.HasPrefix(body, "{") {
		return ""
	}
	var payload struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		return ""
	}
	return strings.TrimSpace(payload.Error)
}
