package servepool

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// tl2297 closes CodeQL go/reflected-xss alert #371 (high): the flagged sink
// is loggingResponseWriter.Write — the convergence point of every gateway
// response — and the taint reaching it rode writeJSONStatus's former
// json.Encoder.Encode path, which the reflected-xss query does not model as
// a sanitizer (unlike json.Marshal). The helper now marshals first (wire
// bytes identical: Encode == Marshal + trailing '\n', both HTML-escape by
// default), so request-derived values (project ids, session names, error
// text quoting them) can never reach a response carrying raw HTML tags.
//
// 破坏即红对偶: these tests inject tag-shaped input through the real HTTP
// echo path (POST /projects/open answers {"error": err.Error()} where the
// manager error quotes the caller-controlled id) and through the helper
// itself. A regression that reintroduces an unescaped write (raw
// ResponseWriter.Write of tainted data, or text/html echo) turns them red.

// TestOpenUnknownProjectEscapesTL2297 (红证 X1): an injection-shaped project
// id flows through mgr.Open's error into the 503 JSON body. The response must
// carry the ESCAPED tag form, never the raw tag, and must still JSON-decode
// to the exact original error text (GC consumers parse JSON — escaping is
// transparent to them; error semantics stay readable).
func TestOpenUnknownProjectEscapesTL2297(t *testing.T) {
	m := newTestManager(t)
	g := NewGateway(m, "secret")
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)

	const injectID = `<script>alert(1)</script>`
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/projects/open",
		strings.NewReader(`{"id":"`+injectID+`"}`))
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf := make([]byte, 16*1024)
	n, _ := resp.Body.Read(buf)
	body := string(buf[:n])

	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("POST /projects/open unknown id = %d (%s), want 503", resp.StatusCode, body)
	}
	if !strings.Contains(resp.Header.Get("Content-Type"), "application/json") {
		t.Fatalf("content-type = %q, want application/json", resp.Header.Get("Content-Type"))
	}
	if strings.Contains(body, "<script>") {
		t.Fatalf("response body carries the RAW injected tag (reflected-xss regression): %s", body)
	}
	if !strings.Contains(body, `\u003cscript\u003e`) {
		t.Fatalf("response body missing the escaped tag form \\u003cscript\\u003e: %s", body)
	}
	var parsed struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &parsed); err != nil {
		t.Fatalf("body is not valid JSON: %q (%v)", body, err)
	}
	wantErr := `servepool: unknown project "` + injectID + `"`
	if parsed.Error != wantErr {
		t.Fatalf("decoded error = %q, want the original text %q (escaping must not change semantics)", parsed.Error, wantErr)
	}
	if !strings.HasSuffix(body, "\n") {
		t.Fatalf("body %q lost the trailing newline (wire-compat with the former Encoder.Encode shape)", body)
	}
}

// TestWriteJSONStatusEscapesTL2297 (红证 X2): the helper itself — the single
// convergence point every gateway JSON response rides — escapes HTML
// metacharacters and keeps the exact wire shape (trailing '\n', decode-equal
// payload). Break-me-red: swap Marshal for any raw w.Write of unescaped
// values and both the raw-tag and decoded-equality assertions fail.
func TestWriteJSONStatusEscapesTL2297(t *testing.T) {
	rec := httptest.NewRecorder()
	writeJSONStatus(rec, http.StatusBadRequest, map[string]string{
		"error": `bad <img src=x onerror=alert(1)> & "quoted" id`,
		"code":  "invalid_id",
	})
	body := rec.Body.String()
	// "alert(1)" legitimately appears INSIDE the escaped payload text; the
	// red-on-break check is the raw tag opening, which escaping removes.
	if strings.Contains(body, "<img") {
		t.Fatalf("helper wrote raw HTML-tag text into the response: %s", body)
	}
	for _, want := range []string{`\u003cimg`, `onerror=alert(1)`, `\u0026`, `\"quoted\"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("body missing escaped form %q: %s", want, body)
		}
	}
	if !strings.HasSuffix(body, "\n") {
		t.Fatalf("body %q lost the trailing newline", body)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Fatalf("content-type = %q, want application/json", got)
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	var parsed map[string]string
	if err := json.Unmarshal([]byte(body), &parsed); err != nil {
		t.Fatalf("body is not valid JSON: %q (%v)", body, err)
	}
	if parsed["error"] != `bad <img src=x onerror=alert(1)> & "quoted" id` {
		t.Fatalf("decoded error = %q, want the original text (escaping must not change semantics)", parsed["error"])
	}
}
