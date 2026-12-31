package servepool

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// These requests always stop in the gateway. No manager or project process
// is available, even for an authenticated call.
func TestPlanUsageGatewayPolicy(t *testing.T) {
	const token = "test-pair-token"
	calls := 0
	g := NewGateway(nil, token)
	var buf bytes.Buffer
	old := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(old)
	call := func(method, path, auth string, expect int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		if auth != "" {
			r.Header.Set("Authorization", "Bearer "+auth)
		}
		r.Header.Set(deviceIDHeader, "private-device")
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		b := w.Body.String()
		if w.Code != expect || !json.Valid(w.Body.Bytes()) || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s: %d %s", method, path, w.Code, b)
		}
		if expect >= 400 && (strings.Contains(b, "glm-") || !strings.Contains(b, "error")) {
			t.Error("credential leak or unstructured denial")
		}
		if expect == 405 && w.Header().Get("Allow") != "GET" {
			t.Error("missing allow")
		}
		return b
	}
	route := "/provider-plan-usage"
	for _, path := range []string{route, "/capabilities"} {
		call("GET", path, "", 401)
		call("GET", path, "wrong", 401)
		call("GET", path+"?token="+token, "", 401)
		call("GET", path+"?token="+token, token, 401)
	}
	if strings.Contains(call("GET", "/capabilities", token, 200), planCapability) {
		t.Error("disabled capability advertised")
	}
	call("GET", route, token, 403)
	g.SetPlanUsage(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		writeJSON(w, map[string]any{"accounts": []string{"glm-example"}})
	}))
	if !strings.Contains(call("GET", "/capabilities", token, 200), planCapability) {
		t.Error("missing capability")
	}
	for _, method := range []string{"POST", "PATCH", "PUT", "DELETE", "HEAD", "OPTIONS"} {
		call(method, route, token, 405)
	}
	call("GET", route, "", 401)
	call("GET", route, "wrong", 401)
	call("GET", route+"?token="+token, "wrong", 401)
	if calls != 0 {
		t.Fatal("denied request reached plan service")
	}
	if !strings.Contains(call("GET", route+"?refresh=1", token, 200), "glm-example") || calls != 1 {
		t.Fatal("authorized request dropped")
	}
	g = NewGateway(nil, "replacement")
	call("GET", route, token, 401)
	if strings.Contains(buf.String(), token) || strings.Contains(buf.String(), "private-device") || strings.Contains(buf.String(), "glm-example") {
		t.Fatal("secret in gateway logs")
	}
}
