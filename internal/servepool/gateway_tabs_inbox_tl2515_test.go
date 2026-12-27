package servepool

// tl2515 网关半：POST /tabs/<id>/inbox（定向提交）与
// GET /tabs/<id>/inbox/receipt?key=…&session=…（回执查询）的路由契约。
// 桌面桥这里用假实现——真实链路在 desktop 包测。契约点：设备头随行
// （tl2219，body 冒充无效）、body 原样达桥、错误走 {"error","code"} 家族、
// 未接线 definite 503（tl2212）、两条新路由同样在 bearer 之后、旧动作骨架
// 不被新路由吞并。

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// fakeInboxBridgeTL2515 extends the tl2222 fake with the tl2515 inbox faces.
type fakeInboxBridgeTL2515 struct {
	fakeTabBridgeTL2222
	mu           sync.Mutex
	submitResp   TabBridgeResponse
	submitTab    string
	submitDev    string
	submitBody   []byte
	receiptResp  TabBridgeResponse
	receiptTab   string
	receiptKey   string
	receiptSess  string
	snapshotResp TabBridgeResponse
	snapshotTab  string
	snapshotSess string
	snapshotBind string
}

func (f *fakeInboxBridgeTL2515) TabInboxSubmit(tabID, deviceID string, body []byte) TabBridgeResponse {
	f.mu.Lock()
	f.submitTab, f.submitDev, f.submitBody = tabID, deviceID, body
	f.mu.Unlock()
	return f.submitResp
}

func (f *fakeInboxBridgeTL2515) TabInboxReceipt(tabID, key, session string) TabBridgeResponse {
	f.mu.Lock()
	f.receiptTab, f.receiptKey, f.receiptSess = tabID, key, session
	f.mu.Unlock()
	return f.receiptResp
}

func (f *fakeInboxBridgeTL2515) TabInboxSnapshot(tabID, session, bindVersion string) TabBridgeResponse {
	f.mu.Lock()
	f.snapshotTab, f.snapshotSess, f.snapshotBind = tabID, session, bindVersion
	f.mu.Unlock()
	return f.snapshotResp
}

// TestTabsInboxSubmitRouteTL2515: the submit route reaches the bridge with
// the tab id, the transport device identity, and the untouched body; a coded
// bridge error keeps its code on the wire; success renders the payload.
func TestTabsInboxSubmitRouteTL2515(t *testing.T) {
	bridge := &fakeInboxBridgeTL2515{}
	_, ts := newTabsTestGatewayTL2222(t, bridge)

	bridge.mu.Lock()
	bridge.submitResp = TabBridgeResponse{Payload: map[string]any{
		"operationKey": "op-1", "tabId": "tab-9", "sessionPath": "C:/w/s.jsonl",
		"itemId": "item-1", "disposition": "queued_followup", "position": 1, "paused": true,
	}}
	bridge.mu.Unlock()
	resp, body := tabsAuthedTL2222(t, http.MethodPost, ts.URL+"/tabs/tab-9/inbox",
		`{"session":"C:/w/s.jsonl","input":"hello","idempotencyKey":"op-1","deviceId":"spoofed"}`,
		map[string]string{"X-Reasonix-Device-Id": "dev-7"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("inbox submit = %d (%s), want 200 with the receipt payload", resp.StatusCode, body)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatalf("submit body not JSON: %v (%s)", err, body)
	}
	if payload["operationKey"] != "op-1" || payload["itemId"] != "item-1" || payload["disposition"] != "queued_followup" {
		t.Fatalf("submit payload = %s", body)
	}
	bridge.mu.Lock()
	tab, dev, raw := bridge.submitTab, bridge.submitDev, string(bridge.submitBody)
	bridge.mu.Unlock()
	if tab != "tab-9" || dev != "dev-7" {
		t.Fatalf("bridge saw tab=%q dev=%q, want tab-9/dev-7 (device rides the header, not the spoofed body)", tab, dev)
	}
	if !strings.Contains(raw, `"session":"C:/w/s.jsonl"`) {
		t.Fatalf("body reached the bridge mangled: %s", raw)
	}

	// 定向拒收走 coded 家族：桌面拒绝绝不转投普通项目（该路由无 /p/ 分量，
	// 代理路径结构性不可达——这里钉的是拒收面子的 wire 形状）。
	bridge.mu.Lock()
	bridge.submitResp = TabBridgeResponse{Status: http.StatusConflict, Code: "inbox_idempotency_target_conflict",
		Message: "key bound to another session"}
	bridge.mu.Unlock()
	resp, body = tabsAuthedTL2222(t, http.MethodPost, ts.URL+"/tabs/tab-9/inbox",
		`{"session":"C:/w/s.jsonl","input":"hello","idempotencyKey":"op-1"}`, nil)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body, "inbox_idempotency_target_conflict") {
		t.Fatalf("coded submit rejection = %d (%s), want 409 with the code", resp.StatusCode, body)
	}
}

func TestTabsInboxSnapshotRouteTL2507(t *testing.T) {
	bridge := &fakeInboxBridgeTL2515{}
	_, ts := newTabsTestGatewayTL2222(t, bridge)
	bridge.snapshotResp = TabBridgeResponse{Payload: map[string]any{"items": []any{}}}
	resp, body := tabsAuthedTL2222(t, http.MethodGet, ts.URL+"/tabs/tab-a/inbox?session=C%3A%5Csession.jsonl&bindVersion=writer%231", "", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"items":[]`) {
		t.Fatalf("snapshot = %d %s", resp.StatusCode, body)
	}
	if bridge.snapshotTab != "tab-a" || bridge.snapshotSess != `C:\session.jsonl` || bridge.snapshotBind != "writer#1" {
		t.Fatalf("snapshot target = %q / %q / %q", bridge.snapshotTab, bridge.snapshotSess, bridge.snapshotBind)
	}
	resp, body = tabsAuthedTL2222(t, http.MethodGet, ts.URL+"/tabs/tab-a/inbox?session=C%3A%5Csession.jsonl", "", nil)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), `"code":"missing_bind_version"`) {
		t.Fatalf("missing bind version = %d %s", resp.StatusCode, body)
	}
	_, noBridge := newTabsTestGatewayTL2222(t, nil)
	resp, body = tabsAuthedTL2222(t, http.MethodGet, noBridge.URL+"/tabs/tab-a/inbox?session=C%3A%5Csession.jsonl&bindVersion=writer%231", "", nil)
	if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(string(body), `"code":"inbox_unavailable"`) {
		t.Fatalf("unwired snapshot = %d %s, want explicit unavailable", resp.StatusCode, body)
	}
}

// TestTabsInboxReceiptRouteTL2515: the receipt route forwards key+session and
// renders the receipt payload; a missing key is a coded 400.
func TestTabsInboxReceiptRouteTL2515(t *testing.T) {
	bridge := &fakeInboxBridgeTL2515{}
	_, ts := newTabsTestGatewayTL2222(t, bridge)

	bridge.mu.Lock()
	bridge.receiptResp = TabBridgeResponse{Payload: map[string]any{
		"operationKey": "op-1", "tabId": "tab-9", "sessionPath": "C:/w/s.jsonl",
		"itemId": "item-1", "disposition": "idempotent_hit", "position": 0, "paused": false, "idempotent": true,
	}}
	bridge.mu.Unlock()
	resp, body := tabsAuthedTL2222(t, http.MethodGet, ts.URL+"/tabs/tab-9/inbox/receipt?key=op-1&session=C%3A%2Fw%2Fs.jsonl", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("receipt lookup = %d (%s), want 200", resp.StatusCode, body)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatalf("receipt body not JSON: %v (%s)", err, body)
	}
	if payload["itemId"] != "item-1" || payload["idempotent"] != true {
		t.Fatalf("receipt payload = %s, want the replayed record marker", body)
	}
	bridge.mu.Lock()
	tab, key, sess := bridge.receiptTab, bridge.receiptKey, bridge.receiptSess
	bridge.mu.Unlock()
	if tab != "tab-9" || key != "op-1" || sess != "C:/w/s.jsonl" {
		t.Fatalf("bridge saw tab=%q key=%q session=%q", tab, key, sess)
	}

	// 记录不可考 = 明确的 receipt_unconfirmed（409），绝不是静默成功。
	bridge.mu.Lock()
	bridge.receiptResp = TabBridgeResponse{Status: http.StatusConflict, Code: "receipt_unconfirmed",
		Message: "receipt cannot be confirmed — not evidence the item was not enqueued"}
	bridge.mu.Unlock()
	resp, body = tabsAuthedTL2222(t, http.MethodGet, ts.URL+"/tabs/tab-9/inbox/receipt?key=unknown", "", nil)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body, "receipt_unconfirmed") {
		t.Fatalf("unconfirmable receipt = %d (%s), want 409 receipt_unconfirmed", resp.StatusCode, body)
	}

	resp, body = tabsAuthedTL2222(t, http.MethodGet, ts.URL+"/tabs/tab-9/inbox/receipt", "", nil)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "missing_key") {
		t.Fatalf("missing key = %d (%s), want 400 missing_key", resp.StatusCode, body)
	}
}

// TestTabsInboxUnwiredAndAuthTL2515: both new routes need the bearer token
// and answer a definite 503 without a bridge — same stance as every other
// tab route.
func TestTabsInboxUnwiredAndAuthTL2515(t *testing.T) {
	_, ts := newTabsTestGatewayTL2222(t, &fakeInboxBridgeTL2515{})
	for _, rt := range []struct{ method, path, body string }{
		{http.MethodPost, "/tabs/tab-1/inbox", `{"session":"p","input":"x","idempotencyKey":"k"}`},
		{http.MethodGet, "/tabs/tab-1/inbox/receipt?key=k", ""},
	} {
		req, err := http.NewRequest(rt.method, ts.URL+rt.path, strings.NewReader(rt.body))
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

	_, ts = newTabsTestGatewayTL2222(t, nil)
	resp, body := tabsAuthedTL2222(t, http.MethodPost, ts.URL+"/tabs/tab-1/inbox",
		`{"session":"p","input":"x","idempotencyKey":"k"}`, nil)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("unwired submit = %d (%s), want 503", resp.StatusCode, body)
	}
	resp, _ = tabsAuthedTL2222(t, http.MethodGet, ts.URL+"/tabs/tab-1/inbox/receipt?key=k", "", nil)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("unwired receipt = %d, want 503", resp.StatusCode)
	}
}

// TestTabsInboxRouteBoundariesTL2515: the new exact-suffix routes must not
// swallow neighbours — POST /tabs/<id>/inbox/receipt dispatches to the ACTION
// skeleton (the submit route matches the /inbox suffix exactly), GET
// /tabs/<id>/inbox validates the snapshot target (tl2507), and the close/cancel skeleton is
// untouched. Dispatch is asserted on which bridge method the route called.
func TestTabsInboxRouteBoundariesTL2515(t *testing.T) {
	bridge := &fakeInboxBridgeTL2515{}
	_, ts := newTabsTestGatewayTL2222(t, bridge)

	tabsAuthedTL2222(t, http.MethodPost, ts.URL+"/tabs/tab-1/inbox/receipt", `{"x":1}`, nil)
	bridge.mu.Lock()
	action, submitCalled := bridge.actionName, bridge.submitTab != ""
	bridge.mu.Unlock()
	if submitCalled || action != "inbox/receipt" {
		t.Fatalf("POST receipt dispatched action=%q submitCalled=%v, want the action skeleton with inbox/receipt", action, submitCalled)
	}

	resp, snapshotBody := tabsAuthedTL2222(t, http.MethodGet, ts.URL+"/tabs/tab-1/inbox", "", nil)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(snapshotBody, "missing_session") {
		t.Fatalf("GET snapshot without target = %d (%s), want 400 missing_session", resp.StatusCode, snapshotBody)
	}
	resp, snapshotBody = tabsAuthedTL2222(t, http.MethodGet, ts.URL+"/tabs/tab-1/inbox?session=a", "", nil)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(snapshotBody, "missing_bind_version") {
		t.Fatalf("GET snapshot without binding = %d (%s), want 400 missing_bind_version", resp.StatusCode, snapshotBody)
	}
	bridge.mu.Lock()
	dispatched := bridge.snapshotTab != "" || bridge.submitTab != ""
	bridge.mu.Unlock()
	if dispatched {
		t.Fatal("invalid snapshot request reached the bridge")
	}

	bridge.mu.Lock()
	bridge.actionResp = TabBridgeResponse{Payload: map[string]any{"status": "closed"}}
	bridge.mu.Unlock()
	resp, body := tabsAuthedTL2222(t, http.MethodPost, ts.URL+"/tabs/tab-1/close", "", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "closed") {
		t.Fatalf("close skeleton after the inbox routes = %d (%s), want 200", resp.StatusCode, body)
	}
	resp, body = tabsAuthedTL2222(t, http.MethodPost, ts.URL+"/tabs/tab-1", "", nil)
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(body, "tab route must be") {
		t.Fatalf("bare /tabs/<id> POST = %d (%s), want the coded 404", resp.StatusCode, body)
	}
}
