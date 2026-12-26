package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/servepool"
)

// tl2514 运行目标 bindVersion 与 close/cancel 的执行处校验：
//
//   - /tabs 行与 /tabs/open 响应携带 bindVersion（"<writerInstance>#<generation>"，
//     writerInstance=进程唯一 SessionWriterID 覆盖实例重启；generation=tab
//     SessionGeneration 覆盖同标签换会话/同路径重开）。
//   - close 带 expectedBindVersion：过期 → 409 bind_conflict 且标签仍在（零副作用）；
//     匹配 → 正常关闭（既有三条硬约束不变）。
//   - cancel 带 expectedBindVersion / expectedTurnId：任一过期 → 409 且零按压
//     （零副作用）；全匹配 → stop_requested。
//   - 不带预期字段 = 既有语义（PC 端桌面按钮与旧客户端零回归）。
//
// 修前 bindVersion 字段不存在、close/cancel 无目标校验（红），修后全绿。

// tabsRowWireTL2514 renders one /tabs row as its wire JSON (the shape a
// remote client actually consumes) and returns the bindVersion value.
func tabsRowWireTL2514(t *testing.T, app *App, tabID string) string {
	t.Helper()
	entries, err := app.gatewayTabList()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row["tabId"] == tabID {
			v, _ := row["bindVersion"].(string)
			return v
		}
	}
	t.Fatalf("tab %q missing from /tabs list (%s)", tabID, raw)
	return ""
}

// TestTabsListCarriesBindVersionTL2514: the wire target field exists, is
// instance-prefixed, and tracks the session generation.
func TestTabsListCarriesBindVersionTL2514(t *testing.T) {
	app, tab := newTabsBridgeFixtureTL2222(t)
	app.mu.Lock()
	tab.SessionGeneration = 7
	app.mu.Unlock()

	v1 := tabsRowWireTL2514(t, app, tab.ID)
	if v1 == "" {
		t.Fatal("/tabs row carries no bindVersion")
	}
	if !strings.HasPrefix(v1, agent.SessionWriterID()+"#") {
		t.Fatalf("bindVersion %q missing the process instance prefix", v1)
	}
	if !strings.HasSuffix(v1, "#7") {
		t.Fatalf("bindVersion %q missing generation suffix", v1)
	}

	// 同标签换会话（SessionGeneration 自增）→ 绑定版本必须变化。
	app.mu.Lock()
	tab.SessionGeneration = 8
	app.mu.Unlock()
	if v2 := tabsRowWireTL2514(t, app, tab.ID); v2 == v1 {
		t.Fatalf("bindVersion unchanged after session rotation (%q)", v2)
	}
}

// TestTabsOpenResponseCarriesBindVersionTL2514: POST /tabs/open's returned
// entry is a target the client can echo back.
func TestTabsOpenResponseCarriesBindVersionTL2514(t *testing.T) {
	app, _ := newTabsBridgeFixtureTL2222(t)
	resp := app.gatewayTabOpen(servepool.TabOpenRequest{Scope: "global"})
	if resp.Code != "" {
		t.Fatalf("global open failed: %+v", resp)
	}
	raw, err := json.Marshal(resp.Entry)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if v, _ := wire["bindVersion"].(string); v == "" {
		t.Fatalf("open response carries no bindVersion: %s", raw)
	}
}

// TestTabCloseStaleBindVersionZeroSideEffectTL2514 (验收3 破坏即红): closing
// with a stale bind version is a 409 bind_conflict and the tab SURVIVES —
// zero side effects even though the tab id itself is still valid.
func TestTabCloseStaleBindVersionZeroSideEffectTL2514(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	tab := &WorkspaceTab{
		ID: "stale-close", Scope: "global", ReadOnly: true,
		RemoteOpenedBy: "gateway:dev-1", SessionGeneration: 3,
		DisabledMCP: map[string]ServerView{},
	}
	app.mu.Lock()
	app.tabs[tab.ID] = tab
	app.tabOrder = []string{tab.ID}
	app.mu.Unlock()

	stale := agent.SessionWriterID() + "#2" // 换会话前的旧代次
	body := []byte(`{"expectedBindVersion":"` + stale + `"}`)
	resp := app.gatewayTabAction(tab.ID, "close", "", body)
	if resp.Status != http.StatusConflict || resp.Code != "bind_conflict" {
		t.Fatalf("stale close = %+v, want 409 bind_conflict", resp)
	}
	app.mu.RLock()
	_, alive := app.tabs[tab.ID]
	app.mu.RUnlock()
	if !alive {
		t.Fatal("stale-target close still closed the tab — side effect on a conflict")
	}

	// 当前版本 → 正常关闭（校验通过路径）。
	fresh := tabsRowWireTL2514(t, app, tab.ID)
	body = []byte(`{"expectedBindVersion":"` + fresh + `"}`)
	if resp := app.gatewayTabAction(tab.ID, "close", "", body); resp.Code != "" {
		t.Fatalf("fresh-version close = %+v, want success", resp)
	}
}

// TestTabCancelStaleTargetZeroSideEffectTL2514 (验收3 破坏即红): cancel with
// a stale bind version or a stale turn id never presses the stop entry.
func TestTabCancelStaleTargetZeroSideEffectTL2514(t *testing.T) {
	app, tab := newTabsBridgeFixtureTL2222(t)
	fake := &tl2514StopController{turnID: "turn-9"}
	app.mu.Lock()
	tab.Ctrl = fake
	app.mu.Unlock()

	staleBind := "another-instance#0" // 实例不同（旧进程实例标识）
	resp := app.gatewayTabAction(tab.ID, "cancel", "", []byte(`{"expectedBindVersion":"` + staleBind + `"}`))
	if resp.Status != http.StatusConflict || resp.Code != "bind_conflict" {
		t.Fatalf("stale-bind cancel = %+v, want 409 bind_conflict", resp)
	}
	if fake.presses() != 0 {
		t.Fatalf("stale-bind cancel pressed stop %d times — side effect on a conflict", fake.presses())
	}

	resp = app.gatewayTabAction(tab.ID, "cancel", "", []byte(`{"expectedTurnId":"turn-8"}`))
	if resp.Status != http.StatusConflict || resp.Code != "turn_changed" {
		t.Fatalf("stale-turn cancel = %+v, want 409 turn_changed", resp)
	}
	if fake.presses() != 0 {
		t.Fatalf("stale-turn cancel pressed stop %d times — side effect on a conflict", fake.presses())
	}

	// 双匹配 → stop_requested。
	resp = app.gatewayTabAction(tab.ID, "cancel", "",
		[]byte(`{"expectedBindVersion":"`+agent.SessionWriterID()+`#0","expectedTurnId":"turn-9"}`))
	if resp.Code != "" {
		t.Fatalf("matched cancel = %+v, want success", resp)
	}
	if fake.presses() != 1 {
		t.Fatalf("matched cancel presses = %d, want 1", fake.presses())
	}
}

// TestCancelWithoutExpectationsKeepsLegacyContractTL2514 (回归保护): the
// desktop-button path (no body) is untouched.
func TestCancelWithoutExpectationsKeepsLegacyContractTL2514(t *testing.T) {
	app, tab := newTabsBridgeFixtureTL2222(t)
	fake := &tl2514StopController{turnID: "turn-9"}
	app.mu.Lock()
	tab.Ctrl = fake
	app.mu.Unlock()

	if resp := app.gatewayTabAction(tab.ID, "cancel", "", nil); resp.Code != "" {
		t.Fatalf("bodyless cancel = %+v, want legacy success", resp)
	}
	if fake.presses() != 1 {
		t.Fatalf("bodyless cancel presses = %d, want 1", fake.presses())
	}
}

// tl2514StopController counts stop presses and reports the live turn id —
// the target-validation surface of control.RuntimeStatus.
type tl2514StopController struct {
	stubSessionAPI
	mu     sync.Mutex
	pressC int
	turnID string
}

func (c *tl2514StopController) CancelStop() {
	c.mu.Lock()
	c.pressC++
	c.mu.Unlock()
}

func (c *tl2514StopController) presses() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pressC
}

func (c *tl2514StopController) RuntimeStatus() control.RuntimeStatus {
	return control.RuntimeStatus{Running: true, TurnID: c.turnID}
}
