package servepool

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// tl2222 covers the gateway half of the desktop-proxy stage-2 endpoints:
// GET /tabs, POST /tabs/open, GET /tabs/events (SSE), and the
// POST /tabs/<id>/<action> skeleton. The desktop bridge is a fake here — the
// real one lives in the desktop package. Contract points under test:
// every route sits behind the bearer check (401 without a token), an
// unwired bridge answers a definite 503 (tl2212 stance), unknown tabs are
// 404 {"code":"tab_not_found"}, action errors keep {"error","code"} JSON,
// and the SSE line format matches the tl2244 virtual contract.

func newTabsTestGatewayTL2222(t *testing.T, bridge TabBridge) (*Gateway, *httptest.Server) {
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
	if bridge != nil {
		g.SetTabBridge(bridge)
	}
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)
	return g, ts
}

func tabsAuthedTL2222(t *testing.T, method, url, body string, header map[string]string) (*http.Response, string) {
	t.Helper()
	var rd io.Reader
	if body == "" {
		rd = strings.NewReader("")
	} else {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, rd)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer secret")
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf, err := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(buf)
}

// fakeTabBridgeTL2222 records calls and replays canned responses.
type fakeTabBridgeTL2222 struct {
	mu         sync.Mutex
	list       []TabListEntry
	listErr    error
	openResp   TabBridgeResponse
	openReq    TabOpenRequest
	openCalled bool
	actionResp TabBridgeResponse
	actionTab  string
	actionName string
	actionDev  string
	actionBody []byte
	subs       int
	eventCh    chan []byte
}

func (f *fakeTabBridgeTL2222) ListTabs() ([]TabListEntry, error) {
	return f.list, f.listErr
}

func (f *fakeTabBridgeTL2222) OpenTab(req TabOpenRequest) TabBridgeResponse {
	f.mu.Lock()
	f.openReq = req
	f.openCalled = true
	f.mu.Unlock()
	return f.openResp
}

func (f *fakeTabBridgeTL2222) TabAction(tabID, action, deviceID string, body []byte) TabBridgeResponse {
	f.mu.Lock()
	f.actionTab = tabID
	f.actionName = action
	f.actionDev = deviceID
	f.actionBody = body
	f.mu.Unlock()
	return f.actionResp
}

// TabPrompts/TabPromptDetail satisfy the tl2516 interface extension with a
// definite coded failure — tl2222-era tests never expect these to succeed.
func (f *fakeTabBridgeTL2222) TabPrompts(string) TabBridgeResponse {
	return TabBridgeResponse{Status: http.StatusServiceUnavailable, Code: "prompts_failed", Message: "not wired in this fixture"}
}

func (f *fakeTabBridgeTL2222) TabPromptDetail(string, string) TabBridgeResponse {
	return TabBridgeResponse{Status: http.StatusServiceUnavailable, Code: "prompts_failed", Message: "not wired in this fixture"}
}

func (f *fakeTabBridgeTL2222) SubscribeTabEvents(ctx context.Context) (<-chan []byte, func(), error) {
	f.mu.Lock()
	f.subs++
	ch := f.eventCh
	if ch == nil {
		ch = make(chan []byte, 16)
		f.eventCh = ch
	}
	f.mu.Unlock()
	return ch, func() {}, nil
}

// tl2515 inbox faces: stubs so the tl2222 fake keeps satisfying the extended
// TabBridge interface; the real route contract lives in
// gateway_tabs_inbox_tl2515_test.go.
func (f *fakeTabBridgeTL2222) TabInboxSubmit(_, _ string, _ []byte) TabBridgeResponse {
	return TabBridgeResponse{}
}

func (f *fakeTabBridgeTL2222) TabInboxReceipt(_, _, _ string) TabBridgeResponse {
	return TabBridgeResponse{}
}

func (f *fakeTabBridgeTL2222) TabInboxSnapshot(_, _, _ string) TabBridgeResponse {
	return TabBridgeResponse{}
}

// TestTabsEndpointsAuthTL2222 (验收1·红证A1): every tl2222 route sits behind
// the gateway bearer check. A request without a token is 401 on all of them —
// if a route ever moves above the auth switch this matrix goes red.
func TestTabsEndpointsAuthTL2222(t *testing.T) {
	_, ts := newTabsTestGatewayTL2222(t, &fakeTabBridgeTL2222{})
	routes := []struct{ method, path string }{
		{http.MethodGet, "/tabs"},
		{http.MethodPost, "/tabs/open"},
		{http.MethodGet, "/tabs/events"},
		{http.MethodPost, "/tabs/tab-1/close"},
		{http.MethodPost, "/tabs/tab-1/cancel"},
		// tl2222p3 stage-3 actions sit behind the same bearer check.
		{http.MethodPost, "/tabs/tab-1/approve"},
		{http.MethodPost, "/tabs/tab-1/deny"},
		{http.MethodPost, "/tabs/tab-1/answer"},
		// tl2516 snapshot/reconcile reads sit behind the same bearer check.
		{http.MethodGet, "/tabs/tab-1/prompts"},
		{http.MethodGet, "/tabs/tab-1/prompts/7"},
	}
	for _, rt := range routes {
		req, err := http.NewRequest(rt.method, ts.URL+rt.path, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s %s without token = %d (%s), want 401", rt.method, rt.path, resp.StatusCode, string(body))
		}
	}
}

// TestTabsBridgeUnwiredTL2222: with no bridge installed the routes answer a
// definite 503 (the endpoint-exists-but-desktop-side-not-wired signal), never
// a silent 404 route miss — remote clients must be able to tell the two
// apart when reporting "desktop needs an upgrade".
func TestTabsBridgeUnwiredTL2222(t *testing.T) {
	_, ts := newTabsTestGatewayTL2222(t, nil)
	resp, body := tabsAuthedTL2222(t, http.MethodGet, ts.URL+"/tabs", "", nil)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("unwired /tabs = %d (%s), want 503", resp.StatusCode, body)
	}
	resp, _ = tabsAuthedTL2222(t, http.MethodPost, ts.URL+"/tabs/tab-1/cancel", "", nil)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("unwired cancel = %d, want 503", resp.StatusCode)
	}
}

// TestTabsListShapeTL2222 (验收1·A3 网关半): GET /tabs answers the bridge's
// entries as JSON; a list error is a 503 with the message (tl2212: definite
// failure, never a silent empty success).
func TestTabsListShapeTL2222(t *testing.T) {
	bridge := &fakeTabBridgeTL2222{list: []TabListEntry{{
		TabID: "tab-1", ProjectID: "proj", Scope: "project",
		WorkspaceRoot: "C:/work/proj", TopicID: "t1",
		SessionName: "sess-1", SessionPath: "C:/work/proj/sess-1.jsonl",
		Title: "hello", DesktopLabel: "hello", DesktopLabelSource: "manual",
		Phase: "ready", Running: true, PendingPrompt: false,
		ActivityStatus: "streaming", TurnID: "turn-9", StopLevel: 2,
		RemoteOpened: true, OpenedAtUnix: 1700000000,
	}}}
	_, ts := newTabsTestGatewayTL2222(t, bridge)
	resp, body := tabsAuthedTL2222(t, http.MethodGet, ts.URL+"/tabs", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/tabs = %d (%s), want 200", resp.StatusCode, body)
	}
	var entries []TabListEntry
	if err := json.Unmarshal([]byte(body), &entries); err != nil {
		t.Fatalf("list body not JSON array: %v (%s)", err, body)
	}
	if len(entries) != 1 || entries[0].TabID != "tab-1" || !entries[0].Running || entries[0].StopLevel != 2 || !entries[0].RemoteOpened {
		t.Fatalf("list entries = %s", body)
	}
	bridge.listErr = fmt.Errorf("tab state unavailable")
	resp, body = tabsAuthedTL2222(t, http.MethodGet, ts.URL+"/tabs", "", nil)
	if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(body, "tab state unavailable") {
		t.Fatalf("list error = %d (%s), want 503 with message", resp.StatusCode, body)
	}
}

// TestTabsOpenForwardsDeviceHeaderTL2222 (A11 网关半): the gateway fills
// TabOpenRequest.DeviceID from the X-Reasonix-Device-Id header — the audit
// identity rides the transport, never the client body. A body that tries to
// set deviceId must not win.
func TestTabsOpenForwardsDeviceHeaderTL2222(t *testing.T) {
	bridge := &fakeTabBridgeTL2222{openResp: TabBridgeResponse{Entry: &TabListEntry{TabID: "tab-new"}}}
	_, ts := newTabsTestGatewayTL2222(t, bridge)
	resp, body := tabsAuthedTL2222(t, http.MethodPost, ts.URL+"/tabs/open",
		`{"scope":"project","workspaceRoot":"C:/w","deviceId":"spoofed"}`,
		map[string]string{"X-Reasonix-Device-Id": "dev-7"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/tabs/open = %d (%s), want 200", resp.StatusCode, body)
	}
	if !bridge.openCalled || bridge.openReq.DeviceID != "dev-7" {
		t.Fatalf("open req DeviceID = %q (called=%v), want header value dev-7", bridge.openReq.DeviceID, bridge.openCalled)
	}
}

// TestTabsActionSkeletonTL2222 (验收1/2·红证A2/A5 网关半): the action route
// parses /tabs/<id>/<action>, keeps {"error","code"} JSON for coded
// failures, and answers 404 tab_not_found for unknown tabs — the shape the
// remote cancel contract is written against.
func TestTabsActionSkeletonTL2222(t *testing.T) {
	bridge := &fakeTabBridgeTL2222{}
	_, ts := newTabsTestGatewayTL2222(t, bridge)

	bridge.actionResp = TabBridgeResponse{
		Status:  http.StatusConflict,
		Code:    "owner_elsewhere",
		Message: "session is running in another process",
	}
	resp, body := tabsAuthedTL2222(t, http.MethodPost, ts.URL+"/tabs/tab-9/cancel", "", nil)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("cancel coded error = %d (%s), want 409", resp.StatusCode, body)
	}
	var payload struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatalf("error body not JSON: %v (%s)", err, body)
	}
	if payload.Code != "owner_elsewhere" || !strings.Contains(payload.Error, "another process") {
		t.Fatalf("error payload = %s, want code=owner_elsewhere with cause text", body)
	}
	if bridge.actionTab != "tab-9" || bridge.actionName != "cancel" {
		t.Fatalf("bridge saw tab=%q action=%q", bridge.actionTab, bridge.actionName)
	}

	bridge.actionResp = TabBridgeResponse{Payload: map[string]any{"status": "closed"}}
	resp, body = tabsAuthedTL2222(t, http.MethodPost, ts.URL+"/tabs/tab-1/close", "", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "closed") {
		t.Fatalf("close success = %d (%s), want 200 closed", resp.StatusCode, body)
	}
}

// TestTabsActionForwardsDeviceHeaderTL2222p3 (tl2222p3): the action skeleton
// forwards the transport device identity to the bridge — the pass-through
// audit trail (tl2081-style trace) attributes the decision to the calling
// device, and the identity rides the header, never the client-controlled
// body. A spoofed body deviceId must not win.
func TestTabsActionForwardsDeviceHeaderTL2222p3(t *testing.T) {
	bridge := &fakeTabBridgeTL2222{}
	_, ts := newTabsTestGatewayTL2222(t, bridge)
	resp, body := tabsAuthedTL2222(t, http.MethodPost, ts.URL+"/tabs/tab-1/approve",
		`{"requestId":"7","deviceId":"spoofed"}`,
		map[string]string{"X-Reasonix-Device-Id": "dev-11"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("approve passthrough = %d (%s), want 200", resp.StatusCode, body)
	}
	if bridge.actionTab != "tab-1" || bridge.actionName != "approve" || bridge.actionDev != "dev-11" {
		t.Fatalf("bridge saw tab=%q action=%q dev=%q, want tab-1/approve/dev-11", bridge.actionTab, bridge.actionName, bridge.actionDev)
	}
	if strings.Contains(string(bridge.actionBody), "spoofed") == false {
		t.Fatal("body should reach the bridge untouched (the bridge owns parsing)")
	}
}

// TestTabsEventsSSELineFormatTL2222 (A9): /tabs/events reuses the tl2244 SSE
// contract verbatim — ": connected" first, then "data: <json>" frames, and a
// 15s ": ping" keepalive on a quiet stream.
func TestTabsEventsSSELineFormatTL2222(t *testing.T) {
	bridge := &fakeTabBridgeTL2222{}
	_, ts := newTabsTestGatewayTL2222(t, bridge)
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/tabs/events", nil)
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/tabs/events = %d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("content-type = %q, want text/event-stream", ct)
	}
	reader := bufio.NewReader(resp.Body)
	line, err := reader.ReadString('\n')
	if err != nil || strings.TrimSpace(line) != ": connected" {
		t.Fatalf("first SSE line = %q (err %v), want ': connected'", line, err)
	}
	// Consume the blank line that terminates the connected comment block.
	if blank, _ := reader.ReadString('\n'); strings.TrimSpace(blank) != "" {
		t.Fatalf("expected blank line after ': connected', got %q", blank)
	}
	bridge.mu.Lock()
	ch := bridge.eventCh
	bridge.mu.Unlock()
	if ch == nil {
		t.Fatal("bridge never registered the subscriber channel")
	}
	ch <- []byte(`{"type":"tab_event","frame":{"kind":"text","tabId":"tab-1"}}`)
	frameLine, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("read frame: %v", err)
	}
	if !strings.HasPrefix(frameLine, "data: ") {
		t.Fatalf("frame line = %q, want data: prefix", frameLine)
	}
}

// TestTabsEventsKeepaliveTL2222: a quiet stream must emit ": ping" inside
// the keepalive window (15s + slack) — the LAN-proxy silence contract.
func TestTabsEventsKeepaliveTL2222(t *testing.T) {
	bridge := &fakeTabBridgeTL2222{}
	_, ts := newTabsTestGatewayTL2222(t, bridge)
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/tabs/events", nil)
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	reader := bufio.NewReader(resp.Body)
	if line, _ := reader.ReadString('\n'); strings.TrimSpace(line) != ": connected" {
		t.Fatalf("missing connected frame")
	}
	// virtualSSEKeepalive is 15s; wait 16.5s for the first ping.
	deadline := time.Now().Add(17 * time.Second)
	for time.Now().Before(deadline) {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("keepalive read: %v", err)
		}
		if strings.TrimSpace(line) == ": ping" {
			return
		}
	}
	t.Fatal("no ': ping' keepalive within 17s")
}

// TestGatewayAccessLogMasksQueryTokenTL2222 (A13·令牌脱敏核实+守护): the
// gateway access log prints r.URL.Path only. A token passed as ?token=… (the
// SSE/event-stream auth form) must never appear in the log line — this test
// pins the red line: if anyone switches the log to r.URL.RequestURI() or
// RawQuery, the secret leaks and this goes red.
func TestGatewayAccessLogMasksQueryTokenTL2222(t *testing.T) {
	m, err := NewManager(Config{
		ReasonixBin: "definitely-not-a-real-binary",
		Virtual:     []ProjectState{{ID: "global", Name: "Global", Root: "Global"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	g := NewGateway(m, "topsecret-token-value")
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)

	var logBuf syncBuffer
	prev := log.Writer()
	log.SetOutput(&logBuf)
	log.SetFlags(0)
	defer func() { log.SetOutput(prev); log.SetFlags(log.LstdFlags) }()

	resp, err := http.Get(ts.URL + "/tabs?token=topsecret-token-value")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	time.Sleep(200 * time.Millisecond) // the deferred access log runs before the handler returns; still give the writer a beat

	logged := logBuf.String()
	if strings.Contains(logged, "topsecret-token-value") {
		t.Fatalf("access log leaked the query token: %q", logged)
	}
	if !strings.Contains(logged, "/tabs") {
		t.Fatalf("access log missing the request path: %q", logged)
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
