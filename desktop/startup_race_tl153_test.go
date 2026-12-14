package main

// tl153候选（启动激活竞态本体根治）破坏即红 + 验收测试：激活 tab 单一真相源。
//
// 事故形态（20261212 tl2193 报告 §六残留风险升级）：前端 useController.ts
// activeTabFromBackend remembered 分支 fire-and-forget SetActiveTab 吞错 +
// 后端 settleRestoredTabSkeleton 无条件覆盖 desktop-tabs.json ActiveTab =
// 激活 tab 双真相源。错位窗 ~15 分钟内 settings/mcp/runtime 等 ~15 处
// activeWorkspaceRoot 消费面解析错 tab。
//
// 修法（tl2193 报告给定两条方向的落地）：
//   ① 激活态单一真相源——后端 activeTabID 唯一权威，前端 remembered 分支
//     只读不回写（去掉 fire-and-forget SetActiveTab）；
//   ② 启动恢复后强制对齐——settleRestoredTabSkeleton 完成后广播
//     tabs:restored 事件携带权威 activeTabId，前端在途 remembered 切换作废
//     重对齐（guard=false 强制同步）。
//
// 破坏即红①：把 app_tabs.go settleRestoredTabSkeleton 的 Emit 改回无 payload
// （tabsRestoredEvent 不带 TabsRestoredEvent 参数）→
// TestSettleRestoredTabSkeletonEmitsAuthoritativeActiveTab 红（收不到
// activeTabId）。
// 破坏即红②：把 settleRestoredTabSkeleton 的 activeTabID 赋值从 f.ActiveTab
// 改成别的（如固定 ordered[0]）→ 同测试红（activeTabId 与 f.ActiveTab 不符）。
// 破坏即红③：ListTabs 在 settle 后必须把权威 tab 标为 active=true——
// TestListTabsAfterSettleReportsSingleActiveTab 保证无双真相源（两个 tab 同时
// active=true 即红）。

import (
	"context"
	"sync"
	"testing"
	"time"

	desktopremote "reasonix/desktop/internal/desktop/remote"
)

type tl153CapturedEvent struct {
	Name    string
	Payload []any
}

// tl153EventRecorder records runtime-event emissions under a mutex (the
// emitter dispatches from a background goroutine) and exposes a pollable view.
type tl153EventRecorder struct {
	mu     sync.Mutex
	events []tl153CapturedEvent
}

func (r *tl153EventRecorder) record(_ context.Context, name string, payload ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, tl153CapturedEvent{Name: name, Payload: append([]any(nil), payload...)})
}

func (r *tl153EventRecorder) find(name string) *tl153CapturedEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.events {
		if r.events[i].Name == name {
			evt := r.events[i]
			return &evt
		}
	}
	return nil
}

func (r *tl153EventRecorder) snapshot() []tl153CapturedEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]tl153CapturedEvent(nil), r.events...)
}

// tl153WaitForTabsRestored polls (the emitter is async) for the tabs:restored
// event with a bounded timeout; fails the test if it never arrives.
func tl153WaitForTabsRestored(t *testing.T, rec *tl153EventRecorder) *tl153CapturedEvent {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if evt := rec.find(tabsRestoredEvent); evt != nil {
			return evt
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("tabs:restored event not emitted within timeout; got events: %+v", rec.snapshot())
	return nil
}

// TestSettleRestoredTabSkeletonEmitsAuthoritativeActiveTab 是破坏即红①②的
// 主对偶：desktop-tabs.json ActiveTab=tab_a（权威持久化意图）时，settle 完成后
// tabs:restored 事件必须携带 activeTabId=tab_a，前端据此废弃在途 remembered
// provisional 切换（如 tab_b）重对齐。
func TestSettleRestoredTabSkeletonEmitsAuthoritativeActiveTab(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := &App{
		registry:         desktopremote.NewRegistry(),
		tabs:             map[string]*WorkspaceTab{},
		detachedSessions: map[string]*WorkspaceTab{},
		tabOrder:         []string{},
	}
	rec := &tl153EventRecorder{}
	app.runtimeEvents.EmitFn = rec.record

	// Seed two tabs; f.ActiveTab names tab_a as the persisted authoritative choice.
	tabA := &WorkspaceTab{ID: "tab_a", WorkspaceRoot: t.TempDir()}
	tabB := &WorkspaceTab{ID: "tab_b", WorkspaceRoot: t.TempDir()}
	app.tabs["tab_a"] = tabA
	app.tabs["tab_b"] = tabB
	app.tabOrder = []string{"tab_b", "tab_a"} // ordered[0] would be tab_b if f.ActiveTab were ignored
	app.ctx = context.Background()

	f := desktopTabsFile{ActiveTab: "tab_a"}
	toBuild := []*WorkspaceTab{tabA, tabB}
	app.settleRestoredTabSkeleton(f, toBuild, time.Now())

	found := tl153WaitForTabsRestored(t, rec)
	if len(found.Payload) == 0 {
		t.Fatalf("tabs:restored emitted without payload (old shape); want TabsRestoredEvent{ActiveTabID:tab_a}")
	}
	evt, ok := found.Payload[0].(TabsRestoredEvent)
	if !ok {
		t.Fatalf("tabs:restored payload type = %T, want TabsRestoredEvent", found.Payload[0])
	}
	if evt.ActiveTabID != "tab_a" {
		t.Fatalf("tabs:restored activeTabId = %q, want %q (f.ActiveTab authoritative)", evt.ActiveTabID, "tab_a")
	}
	// The backend's internal activeTabID must also agree (single source of truth).
	if app.activeTabID != "tab_a" {
		t.Fatalf("app.activeTabID = %q, want %q", app.activeTabID, "tab_a")
	}
}

// TestSettleRestoredTabSkeletonFallsBackToFirstOrderedTab：当 f.ActiveTab 无效
// （tab 不在 map 中），settle 应退回 ordered[0]，且事件携带该值（仍单一真相源）。
func TestSettleRestoredTabSkeletonFallsBackToFirstOrderedTab(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := &App{
		registry:         desktopremote.NewRegistry(),
		tabs:             map[string]*WorkspaceTab{},
		detachedSessions: map[string]*WorkspaceTab{},
		tabOrder:         []string{},
	}
	rec := &tl153EventRecorder{}
	app.runtimeEvents.EmitFn = rec.record

	tabA := &WorkspaceTab{ID: "tab_a", WorkspaceRoot: t.TempDir()}
	tabB := &WorkspaceTab{ID: "tab_b", WorkspaceRoot: t.TempDir()}
	app.tabs["tab_a"] = tabA
	app.tabs["tab_b"] = tabB
	app.tabOrder = []string{"tab_b", "tab_a"} // ordered[0] = tab_b
	app.ctx = context.Background()

	f := desktopTabsFile{ActiveTab: "tab_nonexistent"}
	toBuild := []*WorkspaceTab{tabA, tabB}
	app.settleRestoredTabSkeleton(f, toBuild, time.Now())

	if app.activeTabID != "tab_b" {
		t.Fatalf("app.activeTabID = %q, want %q (ordered[0])", app.activeTabID, "tab_b")
	}
	found := tl153WaitForTabsRestored(t, rec)
	if len(found.Payload) == 0 {
		t.Fatalf("tabs:restored emitted without payload; want TabsRestoredEvent{ActiveTabID:tab_b}")
	}
	evt, ok := found.Payload[0].(TabsRestoredEvent)
	if !ok {
		t.Fatalf("tabs:restored payload type = %T, want TabsRestoredEvent", found.Payload[0])
	}
	if evt.ActiveTabID != "tab_b" {
		t.Fatalf("tabs:restored activeTabId = %q, want %q (ordered[0] fallback)", evt.ActiveTabID, "tab_b")
	}
}

// TestListTabsAfterSettleReportsSingleActiveTab 是破坏即红③：settle 后
// ListTabs 必须恰好一个 tab 标 active=true（= activeTabID），两个同 true 或
// 零个 true 都是双真相源/无真相源的形态，必须红。
func TestListTabsAfterSettleReportsSingleActiveTab(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := &App{
		registry:         desktopremote.NewRegistry(),
		tabs:             map[string]*WorkspaceTab{},
		detachedSessions: map[string]*WorkspaceTab{},
		tabOrder:         []string{},
	}
	installNoopRuntimeEvents(app)

	tabA := &WorkspaceTab{ID: "tab_a", WorkspaceRoot: t.TempDir(), DisabledMCP: map[string]ServerView{}}
	tabB := &WorkspaceTab{ID: "tab_b", WorkspaceRoot: t.TempDir(), DisabledMCP: map[string]ServerView{}}
	app.tabs["tab_a"] = tabA
	app.tabs["tab_b"] = tabB
	app.tabOrder = []string{"tab_b", "tab_a"}
	app.ctx = context.Background()

	f := desktopTabsFile{ActiveTab: "tab_a"}
	app.settleRestoredTabSkeleton(f, []*WorkspaceTab{tabA, tabB}, time.Now())

	tabs := app.ListTabs()
	activeCount := 0
	var activeID string
	for _, tab := range tabs {
		if tab.Active {
			activeCount++
			activeID = tab.ID
		}
	}
	if activeCount != 1 {
		t.Fatalf("ListTabs active tab count = %d (ids=%v), want exactly 1", activeCount, tabIDs(tabs))
	}
	if activeID != "tab_a" {
		t.Fatalf("ListTabs active tab = %q, want %q", activeID, "tab_a")
	}
}
