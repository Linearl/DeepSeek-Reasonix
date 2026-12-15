package servepool

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// tl2244 covers the four session-detail endpoints the gateway previously
// answered with 501 for virtual projects (GC 联调 B-5 卡点): /events (SSE),
// /status, /context, POST /heartbeat. The wire shapes mirror the real serve
// handlers (internal/serve): SSE keeps the ": connected"/": ping"/"data: "
// contract, /context returns {"used","window"} (both zero = gauge hides
// itself, the Controller.ContextSnapshot comment's semantics), /heartbeat is
// a body-less 204. Each endpoint also has a hook-shaped case so a future
// desktop-side wiring (tl2221 同域) lands without gateway changes.

func newVirtualTestGatewayTL2244(t *testing.T, src VirtualSource) (*Gateway, *httptest.Server) {
	t.Helper()
	m, err := NewManager(Config{
		ReasonixBin: "definitely-not-a-real-binary",
		Virtual:     []ProjectState{{ID: "global", Name: "Global", Root: "Global"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	g := NewGateway(m, "secret")
	g.SetVirtualSource("global", src)
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)
	return g, ts
}

func authedRequestTL2244(t *testing.T, method, url, body string) (*http.Response, string) {
	t.Helper()
	var rd *strings.Reader
	if body == "" {
		rd = strings.NewReader("")
	} else {
		rd = strings.NewReader(body)
	}
	req, _ := http.NewRequest(method, url, rd)
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf := make([]byte, 64*1024)
	n, _ := resp.Body.Read(buf)
	return resp, string(buf[:n])
}

// TestVirtualHeartbeatTL2244: POST /p/global/heartbeat must answer 204 with
// no body for any payload — a virtual project has no lease concept, and the
// GC heartbeat contract (204; retry on failure) treats every non-204 as an
// error path. A malformed/empty body is equally harmless (the real serve
// answers 400 on an invalid body, but the virtual inline form has nothing to
// record, so there is nothing an invalid body can corrupt).
func TestVirtualHeartbeatTL2244(t *testing.T) {
	_, ts := newVirtualTestGatewayTL2244(t, VirtualSource{})

	resp, body := authedRequestTL2244(t, http.MethodPost, ts.URL+"/p/global/heartbeat", `{"name":"sess-1","device_id":"dev-1"}`)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("virtual heartbeat = %d (%s), want 204", resp.StatusCode, body)
	}
	if strings.TrimSpace(body) != "" {
		t.Fatalf("virtual heartbeat body = %q, want empty (204 no-body contract)", body)
	}

	// Empty and malformed bodies are equally harmless.
	resp, body = authedRequestTL2244(t, http.MethodPost, ts.URL+"/p/global/heartbeat", "")
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("virtual heartbeat empty body = %d (%s), want 204", resp.StatusCode, body)
	}
	resp, body = authedRequestTL2244(t, http.MethodPost, ts.URL+"/p/global/heartbeat", `not-json`)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("virtual heartbeat malformed body = %d (%s), want 204", resp.StatusCode, body)
	}
}

// TestVirtualStatusTL2244: GET /p/global/status answers 200 with a JSON view.
// Without a Status hook the gateway serves the lightweight default view
// (running=false, virtual marker, the bound session when one was resumed);
// a Status hook replaces it wholesale; a hook error is a 503 with the reason
// (tl2212 semantics: definite failure, never a silent empty success).
func TestVirtualStatusTL2244(t *testing.T) {
	_, ts := newVirtualTestGatewayTL2244(t, VirtualSource{})

	resp, body := authedRequestTL2244(t, http.MethodGet, ts.URL+"/p/global/status", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("virtual status = %d (%s), want 200", resp.StatusCode, body)
	}
	var view map[string]any
	if err := json.Unmarshal([]byte(body), &view); err != nil {
		t.Fatalf("virtual status decode: %v (%s)", err, body)
	}
	if running, ok := view["running"].(bool); !ok || running {
		t.Fatalf("virtual status default running = %v, want false (%s)", view["running"], body)
	}
	if v, _ := view["virtual"].(bool); !v {
		t.Fatalf("virtual status missing virtual=true marker: %s", body)
	}
	if label, _ := view["label"].(string); strings.TrimSpace(label) == "" {
		t.Fatalf("virtual status missing label: %s", body)
	}

	// Hook-shaped case: the hook's view is the response.
	_, ts2 := newVirtualTestGatewayTL2244(t, VirtualSource{
		Status: func() (map[string]any, error) {
			return map[string]any{"label": "hooked", "running": true}, nil
		},
	})
	resp, body = authedRequestTL2244(t, http.MethodGet, ts2.URL+"/p/global/status", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("virtual status hooked = %d (%s), want 200", resp.StatusCode, body)
	}
	if !strings.Contains(body, `"hooked"`) || !strings.Contains(body, `"running":true`) {
		t.Fatalf("virtual status hooked body = %s, want the hook's view", body)
	}

	// Hook error → 503 carrying the reason.
	_, ts3 := newVirtualTestGatewayTL2244(t, VirtualSource{
		Status: func() (map[string]any, error) { return nil, errors.New("status unavailable") },
	})
	resp, body = authedRequestTL2244(t, http.MethodGet, ts3.URL+"/p/global/status", "")
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("virtual status hook error = %d (%s), want 503", resp.StatusCode, body)
	}
	if !strings.Contains(body, "status unavailable") {
		t.Fatalf("virtual status hook error body = %s, want the fn's error message", body)
	}
}

// TestVirtualContextTL2244: GET /p/global/context answers 200 with
// {"used","window"}. Without a Context hook both are zero — the wire shape
// the real serve uses for "no data yet", which remote clients render by
// hiding the gauge (Controller.ContextSnapshot comment semantics), never as
// "0% of a 0 window". A Context hook supplies real numbers; a hook error is
// a 503.
func TestVirtualContextTL2244(t *testing.T) {
	_, ts := newVirtualTestGatewayTL2244(t, VirtualSource{})

	resp, body := authedRequestTL2244(t, http.MethodGet, ts.URL+"/p/global/context", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("virtual context = %d (%s), want 200", resp.StatusCode, body)
	}
	var gauge map[string]int
	if err := json.Unmarshal([]byte(body), &gauge); err != nil {
		t.Fatalf("virtual context decode: %v (%s)", err, body)
	}
	if gauge["used"] != 0 || gauge["window"] != 0 {
		t.Fatalf("virtual context default = %s, want used=0 window=0 (gauge hides itself)", body)
	}

	_, ts2 := newVirtualTestGatewayTL2244(t, VirtualSource{
		Context: func() (map[string]int, error) { return map[string]int{"used": 1234, "window": 200000}, nil },
	})
	resp, body = authedRequestTL2244(t, http.MethodGet, ts2.URL+"/p/global/context", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("virtual context hooked = %d (%s), want 200", resp.StatusCode, body)
	}
	if !strings.Contains(body, `"used":1234`) || !strings.Contains(body, `"window":200000`) {
		t.Fatalf("virtual context hooked body = %s, want the hook's gauge", body)
	}

	_, ts3 := newVirtualTestGatewayTL2244(t, VirtualSource{
		Context: func() (map[string]int, error) { return nil, errors.New("gauge unavailable") },
	})
	resp, body = authedRequestTL2244(t, http.MethodGet, ts3.URL+"/p/global/context", "")
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("virtual context hook error = %d (%s), want 503", resp.StatusCode, body)
	}
}

// TestVirtualEventsTL2244: GET /p/global/events opens a real SSE stream with
// the serve contract (text/event-stream, ": connected" first frame, "data: "
// event frames, ": ping" keepalives). Without an Events hook the stream stays
// open with keepalives only (the contract holds; a real event pump is a
// desktop-side wiring, tl2221 同域). An Events hook feeds frames through.
func TestVirtualEventsTL2244(t *testing.T) {
	// No hook: SSE contract holds, stream opens with ": connected".
	_, ts := newVirtualTestGatewayTL2244(t, VirtualSource{})
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/p/global/events", nil)
	req.Header.Set("Authorization", "Bearer secret")
	req = req.WithContext(ctx)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("virtual events = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("virtual events content-type = %q, want text/event-stream", ct)
	}
	reader := bufio.NewReader(resp.Body)
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("virtual events first frame read: %v", err)
	}
	if strings.TrimSpace(line) != ": connected" {
		t.Fatalf("virtual events first frame = %q, want %q", line, ": connected")
	}
	cancel() // client hangup: the pump must exit via r.Context().Done()

	// Hook-shaped case: a hook event arrives as a "data: " frame.
	_, ts2 := newVirtualTestGatewayTL2244(t, VirtualSource{
		Events: func(ctx context.Context) (<-chan []byte, func(), error) {
			ch := make(chan []byte, 1)
			ch <- []byte(`{"type":"turn-delta","text":"hi"}`)
			return ch, func() {}, nil
		},
	})
	resp2, err := func() (*http.Response, error) {
		req, _ := http.NewRequest(http.MethodGet, ts2.URL+"/p/global/events", nil)
		req.Header.Set("Authorization", "Bearer secret")
		return http.DefaultClient.Do(req)
	}()
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	reader2 := bufio.NewReader(resp2.Body)
	// First the ": connected" comment, then the data frame.
	if line, _ := reader2.ReadString('\n'); strings.TrimSpace(line) != ": connected" {
		t.Fatalf("hooked events first frame = %q, want connected", line)
	}
	var dataLine string
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		l, err := reader2.ReadString('\n')
		if err != nil {
			t.Fatalf("hooked events read: %v", err)
		}
		if strings.HasPrefix(l, "data: ") {
			dataLine = l
			break
		}
	}
	if !strings.Contains(dataLine, `"type":"turn-delta"`) {
		t.Fatalf("hooked events data frame = %q, want the hook's event", dataLine)
	}

	// Hook error before the stream opens → 503 JSON (no SSE headers leaked).
	_, ts3 := newVirtualTestGatewayTL2244(t, VirtualSource{
		Events: func(ctx context.Context) (<-chan []byte, func(), error) {
			return nil, nil, errors.New("event pump unavailable")
		},
	})
	resp3, body3 := authedRequestTL2244(t, http.MethodGet, ts3.URL+"/p/global/events", "")
	if resp3.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("virtual events hook error = %d (%s), want 503", resp3.StatusCode, body3)
	}
	if ct := resp3.Header.Get("Content-Type"); ct != "application/json" {
		t.Fatalf("virtual events hook error content-type = %q, want application/json", ct)
	}
}

// TestVirtualUnknownRouteStill501TL2244 is the 破坏即红对偶 of the expansion:
// a virtual tail outside the seven supported routes must keep the explicit
// 501 (the tl2220-era degrade-gracefully contract), so a future route typo
// degrades instead of silently 404-ing or mis-routing.
func TestVirtualUnknownRouteStill501TL2244(t *testing.T) {
	_, ts := newVirtualTestGatewayTL2244(t, VirtualSource{})

	resp, body := authedRequestTL2244(t, http.MethodGet, ts.URL+"/p/global/nope", "")
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("virtual unknown route = %d (%s), want 501", resp.StatusCode, body)
	}
	if !strings.Contains(body, "virtual project supports") {
		t.Fatalf("virtual unknown route body = %s, want the explicit support list", body)
	}
}
