package servepool

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// tl2516 网关路由面：GET /tabs/<id>/prompts（待处理快照）与 /<requestId>（按
// 请求对账）挂在既有 /tabs 路由表上，与 tl2222 精确匹配互不遮挡；桥未接线时
// 503 明确失败（快照失败不能读成空集），未认证请求保持 401。

// fakeTabBridgeTL2516 复用 tl2222 夹具的形状，补两个快照面的桥方法。
type fakeTabBridgeTL2516 struct {
	fakeTabBridgeTL2222
	promptsResp TabBridgeResponse
	detailResp  TabBridgeResponse
	promptsTab  string
	detailTab   string
	detailReq   string
}

func (f *fakeTabBridgeTL2516) TabPrompts(tabID string) TabBridgeResponse {
	f.promptsTab = tabID
	return f.promptsResp
}

func (f *fakeTabBridgeTL2516) TabPromptDetail(tabID, requestID string) TabBridgeResponse {
	f.detailTab, f.detailReq = tabID, requestID
	return f.detailResp
}

func TestGatewayPromptDetailTargetTL2520(t *testing.T) {
	for _, state := range []string{"pending", "resolved"} {
		row := TabPromptDetailResponse{TabID: "t1", RequestID: "7", State: state,
			BindVersion: "writer#3", SessionPath: "C:/a+b", TurnID: "turn-1"}
		if state == "resolved" {
			row.Decision = "approved"
		}
		do := newTabsTestGatewayTL2516(t, &fakeTabBridgeTL2516{detailResp: TabBridgeResponse{Payload: row}})
		for _, tc := range []struct {
			query string
			code  string
		}{
			{"expectedBindVersion=writer%233&expectedSessionPath=C%3A%2Fa%2Bb&expectedTurnId=turn-1", ""},
			{"expectedBindVersion=writer%232", "bind_conflict"},
			{"expectedSessionPath=C%3A%2Fa+b", "bind_conflict"},
			{"expectedTurnId=turn-2", "turn_changed"},
			{"expectedTurnId=turn-1&expectedTurnId=turn-2", "turn_changed"},
		} {
			res, body := do(http.MethodGet, "/tabs/t1/prompts/7?"+tc.query)
			var got map[string]any
			if err := json.Unmarshal([]byte(body), &got); err != nil {
				t.Fatal(err)
			}
			if tc.code == "" {
				if res.StatusCode != http.StatusOK || got["state"] != state || got["turnId"] != row.TurnID ||
					got["sessionPath"] != row.SessionPath || got["bindVersion"] != row.BindVersion {
					t.Fatalf("%s %s = %d %s", state, tc.query, res.StatusCode, body)
				}
			} else if res.StatusCode != http.StatusConflict || got["code"] != tc.code || got["decision"] != nil {
				t.Fatalf("%s %s = %d %s, want conflict %s without decision", state, tc.query, res.StatusCode, body, tc.code)
			}
		}
	}
}

// newTabsTestGatewayTL2516 starts an authed test server and returns a do
// helper (method, path) → (response, body).
func newTabsTestGatewayTL2516(t *testing.T, bridge TabBridge) func(string, string) (*http.Response, string) {
	t.Helper()
	_, ts := newTabsTestGatewayTL2222(t, bridge)
	return func(method, path string) (*http.Response, string) {
		return tabsAuthedTL2222(t, method, ts.URL+path, "", nil)
	}
}

// TestGatewayTabPromptsRouteTL2516：快照路由命中桥、透传 tabId、JSON 直出；
// GET /tabs 与 GET /tabs/events 的精确匹配不受前缀路由影响。
func TestGatewayTabPromptsRouteTL2516(t *testing.T) {
	bridge := &fakeTabBridgeTL2516{
		promptsResp: TabBridgeResponse{Payload: map[string]any{
			"tabId": "t1", "status": "complete", "requests": []any{},
		}},
		detailResp: TabBridgeResponse{Payload: map[string]any{
			"tabId": "t1", "requestId": "7", "state": "pending",
		}},
	}
	do := newTabsTestGatewayTL2516(t, bridge)

	resp, body := do(http.MethodGet, "/tabs/t1/prompts")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /tabs/t1/prompts = %d, want 200", resp.StatusCode)
	}
	if bridge.promptsTab != "t1" {
		t.Fatalf("bridge saw tab %q, want t1", bridge.promptsTab)
	}
	var snap map[string]any
	if err := json.Unmarshal([]byte(body), &snap); err != nil {
		t.Fatalf("snapshot body: %v", err)
	}
	if snap["status"] != "complete" {
		t.Fatalf("snapshot = %+v, want status complete", snap)
	}

	resp2, _ := do(http.MethodGet, "/tabs/t1/prompts/7")
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("GET /tabs/t1/prompts/7 = %d, want 200", resp2.StatusCode)
	}
	if bridge.detailTab != "t1" || bridge.detailReq != "7" {
		t.Fatalf("detail saw tab=%q req=%q, want t1/7", bridge.detailTab, bridge.detailReq)
	}

	// 既有精确路由不受影响：GET /tabs 仍走列表（不落进 prompts 前缀臂）。
	resp3, body3 := do(http.MethodGet, "/tabs")
	if resp3.StatusCode != http.StatusOK {
		t.Fatalf("GET /tabs = %d, want 200 (route shadowing)", resp3.StatusCode)
	}
	var list []map[string]any
	if err := json.Unmarshal([]byte(body3), &list); err != nil {
		t.Fatalf("GET /tabs body = %s, want a list array", body3)
	}
}

// TestGatewayTabPromptsRouteErrorsTL2516：路由形错误与未接线失败的诚实形态。
func TestGatewayTabPromptsRouteErrorsTL2516(t *testing.T) {
	do := newTabsTestGatewayTL2516(t, &fakeTabBridgeTL2516{})

	resp, body := do(http.MethodGet, "/tabs/t1/prompts/")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /tabs/t1/prompts/ (empty requestId) = %d, want 404", resp.StatusCode)
	}
	if !strings.Contains(body, "\"code\"") {
		t.Fatalf("route-miss body = %s, want coded JSON", body)
	}

	// 桥未接线：快照与对账都是明确 503（快照失败不能当成空集）。
	unwired := newTabsTestGatewayTL2516(t, nil)
	resp2, _ := unwired(http.MethodGet, "/tabs/t1/prompts")
	if resp2.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("unwired snapshot = %d, want 503", resp2.StatusCode)
	}
	resp3, _ := unwired(http.MethodGet, "/tabs/t1/prompts/7")
	if resp3.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("unwired detail = %d, want 503", resp3.StatusCode)
	}

	// 未认证请求仍 401，不因新路由开口。
	resp4, _ := do(http.MethodGet, "/tabs/t1/prompts")
	_ = resp4
	_, ts := newTabsTestGatewayTL2222(t, &fakeTabBridgeTL2516{})
	badResp, _ := tabsAuthedTL2222(t, http.MethodGet, ts.URL+"/tabs/t1/prompts", "", map[string]string{"Authorization": "Bearer wrong"})
	if badResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthed snapshot = %d, want 401", badResp.StatusCode)
	}
}

// TestGatewayTabPromptsBridgeErrorsTL2516：桥报错按 TabBridgeResponse 的状态码
// 透出（桌面侧 workspace_starting/tab_not_found 走 coded family）。
func TestGatewayTabPromptsBridgeErrorsTL2516(t *testing.T) {
	bridge := &fakeTabBridgeTL2516{
		promptsResp: TabBridgeResponse{Status: http.StatusConflict, Code: "workspace_starting", Message: "controller not ready"},
		detailResp:  TabBridgeResponse{Status: http.StatusNotFound, Code: "tab_not_found", Message: "no such tab"},
	}
	do := newTabsTestGatewayTL2516(t, bridge)

	resp, body := do(http.MethodGet, "/tabs/t1/prompts")
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("coded snapshot = %d, want 409", resp.StatusCode)
	}
	if !strings.Contains(body, "workspace_starting") {
		t.Fatalf("coded snapshot body = %s", body)
	}
	resp2, body2 := do(http.MethodGet, "/tabs/t1/prompts/9")
	if resp2.StatusCode != http.StatusNotFound || !strings.Contains(body2, "tab_not_found") {
		t.Fatalf("coded detail = %d %s", resp2.StatusCode, body2)
	}

	// 快照成功体必须是 JSON 对象（列表数组会破坏客户端的 status 判别）。
	okBridge := &fakeTabBridgeTL2516{promptsResp: TabBridgeResponse{Payload: map[string]any{"status": "complete"}}}
	do2 := newTabsTestGatewayTL2516(t, okBridge)
	_, body3 := do2(http.MethodGet, "/tabs/t1/prompts")
	var snap map[string]any
	if err := json.Unmarshal([]byte(body3), &snap); err != nil {
		t.Fatalf("snapshot payload not an object: %v (%s)", err, body3)
	}
}
