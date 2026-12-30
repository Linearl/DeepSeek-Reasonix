package main

// tl2515 桌面链面：/tabs/<id>/inbox 定向提交与回执查询，挂真实控制器。
// 四份交接样本（收货人 tl2518）：
//   ① 同键重放 —— 成功响应丢弃后按原键重发/查询，重复请求（含并发）只入队一条，
//      两个操作号发同文入队两条，同键改内容冲突；
//   ② 目标过期 —— 捕获后切换/关闭/错位/同名异路径/只读，错误目标实际收件数为零；
//   ③ 受理后断流 —— 提交受理后忽略响应，按原键查询仍能核对（含标签重开后）；
//   ④ 操作已知 vs 记录不可考 —— 命中=200 回执；未命中=receipt_unconfirmed（409），
//      绝不表述为「未入队」。
// 去重期限契约（7 天/512 条）钉在 internal/sessioninbox 的
// idempotency_retention_tl2515_test.go。

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/servepool"
)

// newTL2515Tab plants one paused real-controller tab. Every tab's session
// file is named session.jsonl on purpose — same-name-different-path is part
// of the wrong-target matrix.
func newTL2515Tab(t *testing.T, a *App, tabID, dir string, scope, root string) (string, *control.Controller) {
	t.Helper()
	path := filepath.Join(dir, "session.jsonl")
	ctrl := control.New(control.Options{SessionDir: dir, SessionPath: path, Sink: event.Discard})
	t.Cleanup(ctrl.Close)
	if err := ctrl.SetInboxPaused(true); err != nil {
		t.Fatal(err)
	}
	tab := &WorkspaceTab{ID: tabID, Ctrl: ctrl, SessionPath: path, SessionGeneration: 1, Ready: true, Scope: scope, WorkspaceRoot: root}
	a.mu.Lock()
	a.tabs[tabID] = tab
	a.mu.Unlock()
	return path, ctrl
}

func tl2515Submit(t *testing.T, a *App, tabID, session, key, text string) servepool.TabBridgeResponse {
	t.Helper()
	body, err := json.Marshal(map[string]string{
		"session": session, "input": text, "display": text, "idempotencyKey": key,
	})
	if err != nil {
		t.Fatal(err)
	}
	return a.gatewayTabInboxSubmit(tabID, "dev-tl2515", body)
}

func tl2515SubmitBody(t *testing.T, a *App, tabID string, body []byte) servepool.TabBridgeResponse {
	t.Helper()
	return a.gatewayTabInboxSubmit(tabID, "dev-tl2515", body)
}

func tl2515ReceiptPayload(t *testing.T, resp servepool.TabBridgeResponse, what string) map[string]any {
	t.Helper()
	if resp.Code != "" || resp.Payload == nil {
		t.Fatalf("%s = %+v, want a receipt payload", what, resp)
	}
	payload, ok := resp.Payload.(map[string]any)
	if !ok {
		t.Fatalf("%s payload = %T, want map", what, resp.Payload)
	}
	return payload
}

func TestGatewayTabInboxSnapshotReadsExactDesktopControllerTL2507(t *testing.T) {
	isolateDesktopUserDirs(t)
	a := NewApp()
	dir := t.TempDir()
	path, ctrl := newTL2515Tab(t, a, "tab-inbox", dir, "global", "")
	empty := a.gatewayTabInboxSnapshot("tab-inbox", path, tabBindVersion(1))
	wire, err := json.Marshal(empty.Payload)
	if err != nil || empty.Code != "" || !strings.Contains(string(wire), `"items":[]`) {
		t.Fatalf("empty inbox must include an array: %s (%v, %s)", wire, err, empty.Code)
	}
	if resp := tl2515Submit(t, a, "tab-inbox", path, "op-queue-1", "queued on desktop"); resp.Code != "" {
		t.Fatalf("seed desktop queue = %+v", resp)
	}

	resp := a.gatewayTabInboxSnapshot("tab-inbox", path, tabBindVersion(1))
	if resp.Code != "" || resp.Payload == nil {
		t.Fatalf("snapshot = %+v", resp)
	}
	snapshot, ok := resp.Payload.(InboxSnapshotView)
	if !ok {
		t.Fatalf("snapshot payload = %T", resp.Payload)
	}
	if snapshot.TabID != "tab-inbox" || snapshot.SessionPath != path || snapshot.BindVersion != tabBindVersion(1) || len(snapshot.Items) != 1 {
		t.Fatalf("snapshot target/items = %+v", snapshot)
	}
	if snapshot.Items[0].OperationKey != "op-queue-1" || snapshot.Items[0].State != "queued" || snapshot.Items[0].Position != 1 {
		t.Fatalf("snapshot queue item = %+v", snapshot.Items[0])
	}

	wrongBinding := a.gatewayTabInboxSnapshot("tab-inbox", path, tabBindVersion(2))
	if wrongBinding.Code != "inbox_target_changed" {
		t.Fatalf("wrong binding snapshot = %+v, want target changed", wrongBinding)
	}
	wrongTab := a.gatewayTabInboxSnapshot("other-tab", path, tabBindVersion(1))
	if wrongTab.Code != "tab_not_found" {
		t.Fatalf("wrong tab snapshot = %+v, want tab not found", wrongTab)
	}
	if got := len(ctrl.InboxSnapshot().Items); got != 1 {
		t.Fatalf("snapshot changed the queue: %d items", got)
	}
	projectPath, _ := newTL2515Tab(t, a, "tab-project-inbox", t.TempDir(), "project", t.TempDir())
	if resp := tl2515Submit(t, a, "tab-project-inbox", projectPath, "op-project-1", "project desktop queue"); resp.Code != "" {
		t.Fatalf("seed project desktop queue = %+v", resp)
	}
	projectSnap := a.gatewayTabInboxSnapshot("tab-project-inbox", projectPath, tabBindVersion(1))
	projectView, ok := projectSnap.Payload.(InboxSnapshotView)
	if projectSnap.Code != "" || !ok || len(projectView.Items) != 1 || projectView.Items[0].OperationKey != "op-project-1" {
		t.Fatalf("project desktop snapshot = %+v", projectSnap)
	}
}

func TestGatewayTabInboxSteerRejectsStaleTurnTL2507(t *testing.T) {
	isolateDesktopUserDirs(t)
	a := NewApp()
	path, ctrl := newTL2515Tab(t, a, "tab-steer", t.TempDir(), "global", "")
	body, err := json.Marshal(map[string]string{
		"session": path, "bindVersion": tabBindVersion(1), "intent": "steer", "turnId": "old-turn",
		"input": "must not enter a later turn", "idempotencyKey": "op-steer-stale",
	})
	if err != nil {
		t.Fatal(err)
	}
	resp := a.gatewayTabInboxSubmit("tab-steer", "dev-tl2507", body)
	if resp.Code != "steer_not_running" {
		t.Fatalf("stale steer = %+v, want steer_not_running", resp)
	}
	if got := len(ctrl.InboxSnapshot().Items); got != 0 {
		t.Fatalf("stale steer changed the next-turn queue: %d items", got)
	}
}

func TestGatewayTabInboxSteerTargetsExactCurrentTurnTL2507(t *testing.T) {
	app, tab, _, prov, releaseOnce, terminal := steerNoticeTestAppWithTurn(t)
	pathProvider, ok := tab.Ctrl.(interface{ SessionPath() string })
	if !ok {
		t.Fatal("test controller does not expose its session path")
	}
	tab.SessionPath = pathProvider.SessionPath()
	tab.SessionGeneration = 1
	start, err := app.StartTurnForTab(tab.ID, "hold this turn", "submission-tl2507")
	if err != nil {
		t.Fatalf("StartTurnForTab: %v", err)
	}
	select {
	case <-prov.started:
	case <-time.After(5 * time.Second):
		t.Fatal("turn runner did not start")
	}
	body, err := json.Marshal(map[string]string{
		"session": tab.SessionPath, "bindVersion": tabBindVersion(tab.SessionGeneration),
		"intent": "steer", "turnId": start.TurnID,
		"input": "target exact current turn", "display": "target exact current turn", "idempotencyKey": "op-steer-current",
	})
	if err != nil {
		t.Fatal(err)
	}
	resp := app.gatewayTabInboxSubmit(tab.ID, "dev-tl2507", body)
	payload := tl2515ReceiptPayload(t, resp, "exact-turn steer")
	if payload["disposition"] != "steer_accepted" || payload["operationKey"] != "op-steer-current" {
		t.Fatalf("exact-turn steer receipt = %#v", payload)
	}
	replay := tl2515ReceiptPayload(t, app.gatewayTabInboxSubmit(tab.ID, "dev-tl2507", body), "steer replay")
	if replay["idempotent"] != true || replay["itemId"] != payload["itemId"] {
		t.Fatalf("steer replay = %#v, original = %#v", replay, payload)
	}
	if items := tab.Ctrl.InboxSnapshot().Items; len(items) != 1 || items[0].ID != payload["itemId"] || items[0].State != "steer_accepted" {
		t.Fatalf("strict steer must commit once, directly as accepted: %+v", items)
	}
	releaseOnce.Do(func() { close(prov.release) })
	select {
	case <-terminal:
	case <-time.After(10 * time.Second):
		t.Fatal("turn did not reach terminal state")
	}
}

// 样本①：同键重放与去重。
func TestGatewayTabInboxSubmitDedupAndReplayTL2515(t *testing.T) {
	isolateDesktopUserDirs(t)
	a := NewApp()
	pa, ctrlA := newTL2515Tab(t, a, "g-a", t.TempDir(), "global", "")
	_, _ = newTL2515Tab(t, a, "g-b", t.TempDir(), "global", "")

	// 初次受理：queued_followup + 无 idempotent 标记，统一回执四元组齐备。
	resp := tl2515Submit(t, a, "g-a", pa, "op-1", "hello")
	fresh := tl2515ReceiptPayload(t, resp, "fresh submit")
	if fresh["operationKey"] != "op-1" || fresh["tabId"] != "g-a" || fresh["sessionPath"] != pa {
		t.Fatalf("receipt target triple = %v, want op-1/g-a/<path>", fresh)
	}
	if fresh["disposition"] != "queued_followup" || fresh["idempotent"] == true {
		t.Fatalf("fresh receipt must read 初次受理 (queued_followup, no idempotent flag): %v", fresh)
	}
	itemID, _ := fresh["itemId"].(string)
	if itemID == "" {
		t.Fatal("fresh receipt carries no itemId")
	}
	if got := len(ctrlA.InboxSnapshot().Items); got != 1 {
		t.Fatalf("after fresh submit items = %d, want 1", got)
	}

	// 同键重放：成功响应丢弃后再发同键同文 → 原记录重放（idempotent_hit），
	// 不再入队。
	replay := tl2515ReceiptPayload(t, tl2515Submit(t, a, "g-a", pa, "op-1", "hello"), "replay submit")
	if replay["itemId"] != itemID || replay["disposition"] != "idempotent_hit" || replay["idempotent"] != true {
		t.Fatalf("replay receipt = %v, want the original record replayed", replay)
	}
	if got := len(ctrlA.InboxSnapshot().Items); got != 1 {
		t.Fatalf("replay enqueued again: items = %d, want 1", got)
	}

	// 同键改内容 → 冲突，队列不动。
	if conflict := tl2515Submit(t, a, "g-a", pa, "op-1", "different"); conflict.Code == "" || !strings.Contains(conflict.Code, "idempotency_conflict") {
		t.Fatalf("same key different content = %+v, want a coded idempotency conflict", conflict)
	}
	if got := len(ctrlA.InboxSnapshot().Items); got != 1 {
		t.Fatalf("conflict created items = %d, want 1", got)
	}

	// 两个操作号发同文 → 两条（主动发送不得因文本相同被合并）。
	if second := tl2515ReceiptPayload(t, tl2515Submit(t, a, "g-a", pa, "op-2", "hello"), "second key"); second["disposition"] != "queued_followup" {
		t.Fatalf("second key same text = %v, want a fresh acceptance", second)
	}
	if got := len(ctrlA.InboxSnapshot().Items); got != 2 {
		t.Fatalf("two operation keys same text = %d items, want 2", got)
	}

	// 同键换目标须拒绝：op-1 已绑定会话 A，投给会话 B 明确 409，B 零收件。
	if cross := tl2515Submit(t, a, "g-b", sessionPathOf(t, a, "g-b"), "op-1", "hello"); cross.Code == "" || cross.Code != "inbox_idempotency_target_conflict" {
		t.Fatalf("cross-target key reuse = %+v, want inbox_idempotency_target_conflict", cross)
	}
	ctrlB := sessionCtrlOf(t, a, "g-b")
	if got := len(ctrlB.InboxSnapshot().Items); got != 0 {
		t.Fatalf("rejected cross-target submit landed in the other session: %d items", got)
	}
}

// 样本①并发面（偶发口径 ×3：go test -count=3）：同目标同键同内容并发只入队一条。
func TestGatewayTabInboxSubmitConcurrentSameKeyOnceTL2515(t *testing.T) {
	isolateDesktopUserDirs(t)
	a := NewApp()
	pa, ctrlA := newTL2515Tab(t, a, "g-a", t.TempDir(), "global", "")

	const workers = 8
	responses := make([]servepool.TabBridgeResponse, workers)
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			responses[i] = tl2515Submit(t, a, "g-a", pa, "op-concurrent", "concurrent text")
		}(i)
	}
	wg.Wait()

	fresh, replay := 0, 0
	for i, resp := range responses {
		if resp.Code != "" {
			t.Fatalf("worker %d = %+v, want a receipt (dedup never rejects a same-target same-content race)", i, resp)
		}
		if resp.Payload == nil {
			t.Fatalf("worker %d missing payload", i)
		}
		payload := resp.Payload.(map[string]any)
		switch {
		case payload["idempotent"] == true:
			replay++
		default:
			fresh++
		}
	}
	if fresh != 1 || replay != workers-1 {
		t.Fatalf("concurrent same-key submits fresh=%d replay=%d, want exactly one fresh acceptance", fresh, replay)
	}
	if got := len(ctrlA.InboxSnapshot().Items); got != 1 {
		t.Fatalf("concurrent same-key submits enqueued %d items, want 1", got)
	}
}

// 样本②：目标过期与错目标零收件（Global 与普通项目各两标签；同名异路径、
// 点击后切换、关闭、只读）。
func TestGatewayTabInboxWrongTargetZeroReceiptTL2515(t *testing.T) {
	isolateDesktopUserDirs(t)
	a := NewApp()
	rootA, rootB := t.TempDir(), t.TempDir()
	pg1, _ := newTL2515Tab(t, a, "g-1", t.TempDir(), "global", "")
	_, _ = newTL2515Tab(t, a, "g-2", t.TempDir(), "global", "")
	pp1, _ := newTL2515Tab(t, a, "p-1", t.TempDir(), "project", rootA)
	_, _ = newTL2515Tab(t, a, "p-2", t.TempDir(), "project", rootB)

	// 基准：正确目标受理一条。
	if resp := tl2515Submit(t, a, "g-1", pg1, "op-right", "hello"); resp.Code != "" {
		t.Fatalf("submit to the true target = %+v, want acceptance", resp)
	}

	// 错位：g-2 / p-1 拿 g-1 的会话路径投递（同名异路径也在此拦——围栏是全路径）。
	for _, wrong := range []string{"g-2", "p-1"} {
		if resp := tl2515Submit(t, a, wrong, pg1, "op-wrong-"+wrong, "hello"); resp.Code == "" {
			t.Fatalf("submit %s with g-1's session = %+v, want coded rejection", wrong, resp)
		}
	}

	// 点击后切换：g-1 的标签切到另一会话后，旧目标过期 → 明确拒绝。
	other := filepath.Join(t.TempDir(), "switched.jsonl")
	a.mu.Lock()
	a.tabs["g-1"].SessionPath = other
	a.mu.Unlock()
	if resp := tl2515Submit(t, a, "g-1", pg1, "op-switched", "hello"); resp.Status != 409 || resp.Code != "inbox_target_changed" {
		t.Fatalf("stale target after switch = %+v, want inbox_target_changed", resp)
	}

	// 关闭：p-1 关闭后旧目标重投 → 拒绝，不得新开标签重投。
	ctrlP1 := sessionCtrlOf(t, a, "p-1")
	a.mu.Lock()
	delete(a.tabs, "p-1")
	a.mu.Unlock()
	if resp := tl2515Submit(t, a, "p-1", pp1, "op-closed", "hello"); resp.Code == "" {
		t.Fatalf("submit to a closed tab = %+v, want coded rejection", resp)
	}

	// 只读：明确拒绝（channel_read_only），零收件。
	a.mu.Lock()
	a.tabs["p-2"].ReadOnly = true
	a.mu.Unlock()
	pp2 := sessionPathOf(t, a, "p-2")
	if resp := tl2515Submit(t, a, "p-2", pp2, "op-readonly", "hello"); resp.Code == "" || resp.Code != "channel_read_only" {
		t.Fatalf("submit to a read-only tab = %+v, want channel_read_only", resp)
	}

	// 收件数全对账：只有 g-1 的原始会话有一条；错误目标实际收件数为零。
	// （p-1 标签已删但控制器还在——已关闭目标的存储必须保持零收件。）
	if got := len(sessionCtrlOf(t, a, "g-1").InboxSnapshot().Items); got != 1 {
		t.Fatalf("true target items = %d, want 1", got)
	}
	if got := len(ctrlP1.InboxSnapshot().Items); got != 0 {
		t.Fatalf("closed target p-1 received %d items, want zero", got)
	}
	for _, id := range []string{"g-2", "p-2"} {
		if got := len(sessionCtrlOf(t, a, id).InboxSnapshot().Items); got != 0 {
			t.Fatalf("wrong target %s received %d items, want zero", id, got)
		}
	}
}

// 样本③④：受理后断流仍可核对；操作已知（200 回执）与记录不可考
// （receipt_unconfirmed，绝不说「未入队」）的区别；标签重开后按会话重绑。
func TestGatewayTabInboxReceiptKnownVsUnconfirmableTL2515(t *testing.T) {
	isolateDesktopUserDirs(t)
	a := NewApp()
	dir := t.TempDir()
	pg, _ := newTL2515Tab(t, a, "g-1", dir, "global", "")

	// 受理后断流：提交成功但假装响应丢了（不看回执），按原键查询核对。
	if resp := tl2515Submit(t, a, "g-1", pg, "op-drop", "hello"); resp.Code != "" {
		t.Fatalf("submit = %+v, want acceptance", resp)
	}
	ctrl := sessionCtrlOf(t, a, "g-1")
	wantItem := ctrl.InboxSnapshot().Items[0].ID

	known := tl2515ReceiptPayload(t, a.gatewayTabInboxReceipt("g-1", "op-drop", pg), "known receipt")
	if known["itemId"] != wantItem || known["operationKey"] != "op-drop" || known["idempotent"] != true {
		t.Fatalf("known receipt = %v, want the original item replayed", known)
	}
	if known["position"] == wantItem {
		t.Fatal("position must never be compared against itemId — 排位不推导完成")
	}

	// 未知的键：记录不可考 = receipt_unconfirmed（409），不是「未入队」。
	un := a.gatewayTabInboxReceipt("g-1", "op-never-seen", pg)
	if un.Code == "" || un.Code != "receipt_unconfirmed" {
		t.Fatalf("unknown key receipt = %+v, want receipt_unconfirmed", un)
	}
	if !strings.Contains(un.Message, "not evidence") {
		t.Fatalf("unconfirmed message must deny the not-enqueued reading: %q", un.Message)
	}

	// 目标消失（标签关闭、无分离持有者）：明确无法证实。
	a.mu.Lock()
	delete(a.tabs, "g-1")
	a.mu.Unlock()
	gone := a.gatewayTabInboxReceipt("g-1", "op-drop", pg)
	if gone.Code == "" || gone.Code != "receipt_unconfirmed" {
		t.Fatalf("target gone receipt = %+v, want receipt_unconfirmed", gone)
	}

	// 重开同一会话（回执随 manifest 持久化）：按会话重绑仍能核对——
	// 断流的手机在有效期（7 天）内重连后核对原结果。
	reopenedCtrl := control.New(control.Options{SessionDir: dir, SessionPath: pg, Sink: event.Discard})
	defer reopenedCtrl.Close()
	tab := &WorkspaceTab{ID: "g-1b", Ctrl: reopenedCtrl, SessionPath: pg, SessionGeneration: 1, Ready: true}
	a.mu.Lock()
	a.tabs["g-1b"] = tab
	a.mu.Unlock()
	replay := tl2515ReceiptPayload(t, tl2515Submit(t, a, "g-1b", pg, "op-drop", "hello"), "same-session replay")
	if replay["itemId"] != wantItem || replay["idempotent"] != true {
		t.Fatalf("new tab lost original session identity: %+v", replay)
	}
	original := tl2515ReceiptPayload(t, a.gatewayTabInboxReceipt("g-1", "op-drop", pg), "closed local tab")
	if original["itemId"] != wantItem {
		t.Fatalf("original tab lost the session receipt: %v", original)
	}
	rebound := tl2515ReceiptPayload(t, a.gatewayTabInboxReceipt("g-1b", "op-drop", pg), "rebound receipt")
	if rebound["itemId"] != wantItem {
		t.Fatalf("rebound receipt = %v, want the original item id %s", rebound, wantItem)
	}
	// 只给路由标签、不带 session 也可解析（回执属于会话而非 UI 标签）。
	byTabOnly := tl2515ReceiptPayload(t, a.gatewayTabInboxReceipt("g-1b", "op-drop", ""), "tab-resolved receipt")
	if byTabOnly["itemId"] != wantItem {
		t.Fatalf("tab-resolved receipt = %v, want %s", byTabOnly, wantItem)
	}
}

// 样本②补充：桌面拒收不转投普通项目——路由处理器在目标核实失败后对项目侧
// 零接触（结构性保证：路由无 /p/ 分量；此处补断言拒收返回即终局，无二次投递）。
func TestGatewayTabInboxRejectNeverForwardsTL2515(t *testing.T) {
	isolateDesktopUserDirs(t)
	a := NewApp()
	pa, ctrlA := newTL2515Tab(t, a, "g-1", t.TempDir(), "global", "")
	// 误导性 body：session 与目标标签不符 + 超长杂质，核实必须拦下且终局。
	body, err := json.Marshal(map[string]string{"session": pa, "input": "hello", "idempotencyKey": "op-x"})
	if err != nil {
		t.Fatal(err)
	}
	if resp := tl2515SubmitBody(t, a, "no-such-tab", body); resp.Code == "" {
		t.Fatalf("submit to a nonexistent tab = %+v, want coded rejection", resp)
	}
	// 缺 session：没有围栏就没有定向，明确 400。
	bodyNoSession, err := json.Marshal(map[string]string{"input": "hello", "idempotencyKey": "op-y"})
	if err != nil {
		t.Fatal(err)
	}
	resp := tl2515SubmitBody(t, a, "g-1", bodyNoSession)
	if resp.Code == "" || resp.Code != "missing_session" {
		t.Fatalf("submit without session = %+v, want missing_session", resp)
	}
	// 缺键 / 缺正文 / 非法 intent。
	bodyNoKey, _ := json.Marshal(map[string]string{"session": pa, "input": "hello"})
	if resp := tl2515SubmitBody(t, a, "g-1", bodyNoKey); resp.Code != "missing_idempotency_key" {
		t.Fatalf("submit without key = %+v, want missing_idempotency_key", resp)
	}
	bodyNoInput, _ := json.Marshal(map[string]string{"session": pa, "idempotencyKey": "op-z"})
	if resp := tl2515SubmitBody(t, a, "g-1", bodyNoInput); resp.Code != "missing_input" {
		t.Fatalf("submit without input = %+v, want missing_input", resp)
	}
	bodySteer, _ := json.Marshal(map[string]string{"session": pa, "input": "hello", "idempotencyKey": "op-s", "intent": "steer"})
	if resp := tl2515SubmitBody(t, a, "g-1", bodySteer); resp.Code != "missing_steer_identity" {
		t.Fatalf("submit steer without turn identity = %+v, want missing_steer_identity", resp)
	}
	bodyInvalidIntent, _ := json.Marshal(map[string]string{"session": pa, "input": "hello", "idempotencyKey": "op-invalid", "intent": "later"})
	if resp := tl2515SubmitBody(t, a, "g-1", bodyInvalidIntent); resp.Code != "unsupported_intent" {
		t.Fatalf("submit invalid intent = %+v, want unsupported_intent", resp)
	}
	if got := len(ctrlA.InboxSnapshot().Items); got != 0 {
		t.Fatalf("rejected submissions landed in the queue: %d items", got)
	}
}

func sessionPathOf(t *testing.T, a *App, tabID string) string {
	t.Helper()
	a.mu.RLock()
	defer a.mu.RUnlock()
	tab := a.tabs[tabID]
	if tab == nil || tab.SessionPath == "" {
		t.Fatalf("tab %s has no session path", tabID)
	}
	return tab.SessionPath
}

func sessionCtrlOf(t *testing.T, a *App, tabID string) *control.Controller {
	t.Helper()
	a.mu.RLock()
	defer a.mu.RUnlock()
	tab := a.tabs[tabID]
	if tab == nil {
		t.Fatalf("tab %s is gone", tabID)
	}
	ctrl, ok := tab.Ctrl.(*control.Controller)
	if !ok || ctrl == nil {
		t.Fatalf("tab %s has no real controller", tabID)
	}
	return ctrl
}

func TestGatewayTabInboxLostReplyTL2515(t *testing.T) {
	isolateDesktopUserDirs(t)
	const key = "lost-reply"
	posts, reads := 0, 0
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodPost && req.URL.Path == "/inbox/items" {
			posts++
			var body map[string]any
			if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body["idempotencyKey"] != key {
				t.Errorf("unexpected post: %v, %v", body, err)
			}
			return nil, errors.New("POST response lost")
		}
		if req.Method != http.MethodGet || req.URL.Path != "/inbox/receipt" ||
			req.URL.Query().Get("session") != runtimeRemoteTestPath || req.URL.Query().Get("key") != key {
			t.Errorf("unexpected receipt request: %s %s", req.Method, req.URL)
			return nil, errors.New("wrong identity")
		}
		reads++
		if reads == 1 {
			return nil, errors.New("first receipt response lost")
		}
		if reads == 2 {
			return remoteRuntimeTestResponse(req, 200, "{}"), nil
		}
		return remoteRuntimeTestResponse(req, 200, `{"itemId":"accepted","disposition":"idempotent_hit","idempotent":true}`), nil
	})}
	a, tab := remoteRuntimeTestApp(client)
	path := tab.Routing.CurrentPath
	resp := tl2515Submit(t, a, tab.Id, path, key, "hello")
	if resp.Status != 409 || resp.Code != "receipt_unconfirmed" {
		t.Fatalf("uncertain submission = %+v", resp)
	}
	if got := a.gatewayTabInboxReceipt(tab.Id, key, path); got.Code != "receipt_unconfirmed" {
		t.Fatalf("empty receipt = %+v", got)
	}
	if got := tl2515Submit(t, a, "missing", path, key, "hello"); got.Status != 409 || got.Code != "inbox_target_changed" {
		t.Fatalf("definite refusal = %+v", got)
	}
	tab.Routing.CurrentPath = path + ".other"
	if got := tl2515Submit(t, a, tab.Id, path+".other", key, "hello"); got.Code != "inbox_idempotency_target_conflict" {
		t.Fatalf("uncertain key was released: %+v", got)
	}
	tab.Routing.CurrentPath = path
	got := tl2515ReceiptPayload(t, a.gatewayTabInboxReceipt(tab.Id, key, path), "recovered")
	if got["disposition"] != "idempotent_hit" || got["idempotent"] != true || got["operationKey"] != key || got["itemId"] != "accepted" || got["sessionPath"] != path || posts != 1 || reads != 3 {
		t.Fatalf("receipt=%+v posts=%d reads=%d", got, posts, reads)
	}
	if b := a.inboxKeyReg().byKey[key]; b.inFlight != 0 || b.uncertain || b.itemID != "accepted" {
		t.Fatalf("unresolved binding: %+v", b)
	}
}

// tl2515 验收矩阵：同路径同键，本地有真回执，远端丢回包后只能从原主机、
// 原工作区确认。换主机、工作区或本地均不得再投，身份缺失不得借用本地。
// 原本地标签关闭后按会话重绑见 ReceiptKnownVsUnconfirmable，容量与并发见下。
func TestGatewayTabInboxReceiptScopeTL2515(t *testing.T) {
	isolateDesktopUserDirs(t)
	const key = "same-key"
	a := NewApp()
	path, ctrl := newTL2515Tab(t, a, "local", t.TempDir(), "global", "")
	local, err := a.CaptureInboxTarget("local", path)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := a.enqueueInboxFollowupForTargetSource(local, "hello", "hello", nil, key, "gateway-inbox:dev-tl2515")
	if err != nil || rec.ItemID == "" {
		t.Fatalf("seed local receipt: %+v %v", rec, err)
	}
	posts, reads := 0, 0
	_, tab := remoteRuntimeTestApp(&http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodPost {
			posts++
			return nil, errors.New("lost reply")
		}
		reads++
		if req.URL.Query().Get("session") != path || req.URL.Query().Get("key") != key {
			t.Errorf("unexpected lookup: %s", req.URL)
		}
		if reads <= 2 {
			return nil, errors.New("receipt unavailable")
		}
		return remoteRuntimeTestResponse(req, 200, `{"itemId":"remote-item","disposition":"idempotent_hit","idempotent":true}`), nil
	})})
	tab.Routing.CurrentPath = path
	a.registry.Tabs[tab.Id] = tab
	if got := tl2515Submit(t, a, tab.Id, path, key, "hello"); got.Code != "receipt_unconfirmed" {
		t.Fatalf("lost reply: %+v", got)
	}
	if got := a.gatewayTabInboxReceipt(tab.Id, key, path); got.Code != "receipt_unconfirmed" || got.Payload != nil || reads != 2 {
		t.Fatalf("remote miss borrowed local receipt: %+v reads=%d", got, reads)
	}
	ref := tab.Ref
	for _, id := range []string{"other-host", "other-workspace", "local"} {
		tab.Ref = ref
		switch id {
		case "other-host":
			tab.Ref.HostID += "-other"
			id = tab.Id
		case "other-workspace":
			tab.Ref.Workspace += "/other"
			id = tab.Id
		}
		if got := tl2515Submit(t, a, id, path, key, "hello"); got.Code != "inbox_idempotency_target_conflict" {
			t.Fatalf("reused key on %s %+v: %+v", id, tab.Ref, got)
		}
		if got := a.gatewayTabInboxReceipt(id, key, path); got.Code != "receipt_unconfirmed" || got.Payload != nil {
			t.Fatalf("wrong scope acknowledged: %+v", got)
		}
	}
	tab.Ref.HostID = ""
	if got := tl2515Submit(t, a, tab.Id, path, "new-key", "hello"); got.Code != "inbox_target_changed" {
		t.Fatalf("missing remote identity: %+v", got)
	}
	if got := a.gatewayTabInboxReceipt(tab.Id, key, path); got.Code != "receipt_unconfirmed" {
		t.Fatalf("unknown host acknowledged: %+v", got)
	}
	delete(a.registry.Tabs, tab.Id)
	if got := a.gatewayTabInboxReceipt(tab.Id, key, path); got.Code != "receipt_unconfirmed" {
		t.Fatalf("closed remote tab borrowed local receipt: %+v", got)
	}
	if b := a.inboxKeyReg().byKey[key]; !b.uncertain || b.itemID != "" || b.inFlight != 0 || posts != 1 || reads != 2 {
		t.Fatalf("premature confirmation: %+v posts=%d reads=%d", b, posts, reads)
	}
	tab.Ref = ref
	a.registry.Tabs[tab.Id] = tab
	got := tl2515ReceiptPayload(t, a.gatewayTabInboxReceipt(tab.Id, key, ""), "remote recovery")
	if got["itemId"] != "remote-item" || a.inboxKeyReg().byKey[key].itemID != "remote-item" || reads != 3 || len(ctrl.InboxSnapshot().Items) != 1 {
		t.Fatalf("remote receipt: %+v reads=%d", got, reads)
	}
	// Simulate losing process-local reservations. A live remote route is
	// authoritative, but a missing route can no longer prove local ownership.
	a.inboxKeyRegPtr.Store(nil)
	got = tl2515ReceiptPayload(t, a.gatewayTabInboxReceipt(tab.Id, key, path), "remote after restart")
	if got["itemId"] != "remote-item" || reads != 4 {
		t.Fatalf("remote route borrowed local receipt after restart: %+v", got)
	}
	tab.Ref.Workspace = ""
	if got := a.gatewayTabInboxReceipt(tab.Id, key, path); got.Code != "receipt_unconfirmed" || reads != 4 {
		t.Fatalf("unknown workspace borrowed receipt: %+v", got)
	}
	delete(a.registry.Tabs, tab.Id)
	if got := a.gatewayTabInboxReceipt(tab.Id, key, path); got.Code != "receipt_unconfirmed" {
		t.Fatalf("unknown route borrowed local receipt: %+v", got)
	}
	// The same key has now been reserved locally. The vanished remote route
	// still has no proof that it owns the local receipt.
	if got := tl2515Submit(t, a, "local", path, key, "hello"); got.Code != "" || got.Payload == nil {
		t.Fatalf("local replay after registry reset: %+v", got)
	}
	if got := a.gatewayTabInboxReceipt(tab.Id, key, path); got.Code != "receipt_unconfirmed" || got.Payload != nil {
		t.Fatalf("vanished remote borrowed re-registered local key: %+v", got)
	}
}

// The original URL may outlive the tab. Only its known durable identity may
// rebind, and neither a replacement host nor another workspace may answer.
func TestGatewayTabInboxRemoteTakeoverTL2515(t *testing.T) {
	isolateDesktopUserDirs(t)
	const key = "takeover"
	reads := 0
	a, original := remoteRuntimeTestApp(&http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodPost || req.URL.Host != "takeover.invalid" {
			return nil, errors.New("original route unavailable")
		}
		reads++
		return remoteRuntimeTestResponse(req, 200, `{"itemId":"original-item","disposition":"idempotent_hit","idempotent":true}`), nil
	})})
	path := original.Routing.CurrentPath
	if got := tl2515Submit(t, a, original.Id, path, key, "hello"); got.Code != "receipt_unconfirmed" {
		t.Fatalf("lost original response: %+v", got)
	}
	_, replacement := remoteRuntimeTestApp(original.Client)
	replacement.Id, replacement.Base = "replacement", "http://takeover.invalid"
	a.registry.Tabs[replacement.Id] = replacement
	original.Ref.HostID = "other-host"
	if got := a.gatewayTabInboxReceipt(original.Id, key, path+".other"); got.Code != "receipt_unconfirmed" || reads != 0 {
		t.Fatalf("wrong session confirmed: %+v reads=%d", got, reads)
	}
	for _, state := range []string{"switched", "closed"} {
		if state == "closed" {
			delete(a.registry.Tabs, original.Id)
		}
		got := tl2515ReceiptPayload(t, a.gatewayTabInboxReceipt(original.Id, key, path), state)
		if got["itemId"] != "original-item" || got["tabId"] != original.Id || got["sessionPath"] != path || got["idempotent"] != true || got["disposition"] != "idempotent_hit" {
			t.Fatalf("%s: %+v", state, got)
		}
	}
	replacement.Ref.Workspace += "/other"
	if got := a.gatewayTabInboxReceipt(original.Id, key, path); got.Code != "receipt_unconfirmed" || reads != 2 {
		t.Fatalf("other workspace confirmed: %+v reads=%d", got, reads)
	}
}

func TestGatewayTabInboxFinalFenceTL2515(t *testing.T) {
	isolateDesktopUserDirs(t)
	a := NewApp()
	path, ctrl := newTL2515Tab(t, a, "local", t.TempDir(), "global", "")
	target, err := a.CaptureInboxTarget("local", path)
	if err != nil {
		t.Fatal(err)
	}
	target.Generation++
	_, err = a.enqueueInboxFollowupForTargetSource(target, "hello", "hello", nil, "stale", "gateway-inbox:device")
	if code, ok := gatewayInboxRejectionCode(err); !ok || code != "inbox_target_changed" || len(ctrl.InboxSnapshot().Items) != 0 {
		t.Fatalf("stale local target: %v %s", err, code)
	}
	if _, err = a.EnqueueInboxFollowupForTarget(target, "hello", "hello", nil, "desktop"); err == nil || !strings.Contains(err.Error(), "inbox_not_submitted") {
		t.Fatalf("desktop error contract changed: %v", err)
	}
	if code, ok := gatewayInboxRejectionCode(inboxNotSubmitted(errors.New("unknown outcome"))); ok {
		t.Fatalf("ambiguous refusal promoted to %s", code)
	}
	posts := 0
	remote, tab := remoteRuntimeTestApp(&http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		posts++
		return remoteRuntimeTestResponse(req, 409, `{"code":"inbox_not_submitted"}`), nil
	})})
	target, err = remote.CaptureInboxTarget(tab.Id, tab.Routing.CurrentPath)
	if err != nil {
		t.Fatal(err)
	}
	target.Selection++
	_, err = remote.enqueueInboxFollowupForTargetSource(target, "hello", "hello", nil, "stale", "gateway-inbox:device")
	if code, ok := gatewayInboxRejectionCode(err); !ok || code != "inbox_target_changed" || posts != 0 {
		t.Fatalf("stale remote route: %v %s posts=%d", err, code, posts)
	}
	got := tl2515Submit(t, remote, tab.Id, target.SessionPath, "opaque", "hello")
	if got.Code != "receipt_unconfirmed" || posts != 1 || !remote.inboxKeyReg().byKey["opaque"].uncertain {
		t.Fatalf("legacy reply released reservation: %+v posts=%d", got, posts)
	}
}

func TestGatewayTabInboxOverlappingReservationsTL2515(t *testing.T) {
	var r inboxKeyRegistry
	a, b := inboxSessionKey{path: "A"}, inboxSessionKey{path: "B"}
	for range 2 {
		if code := r.reserve("key", a, "original"); code != "" {
			t.Fatal(code)
		}
	}
	r.settle("key", "", false)
	if code := r.reserve("key", b, "original"); code != "inbox_idempotency_target_conflict" {
		t.Fatalf("sibling lost reservation: %q", code)
	}
	r.settle("key", "", false)
	if code := r.reserve("key", b, "original"); code != "" {
		t.Fatalf("all refused, key still pinned: %q", code)
	}
	if code := r.reserve("key", b, "original"); code != "" {
		t.Fatal(code)
	}
	r.settle("key", "accepted", false)
	r.settle("key", "", false)
	if code := r.reserve("key", a, "original"); code != "inbox_idempotency_target_conflict" {
		t.Fatalf("refusal erased successful sibling: %q", code)
	}
}

func TestGatewayTabInboxRegistryBoundTL2515(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	path, ctrl := newTL2515Tab(t, app, "local", t.TempDir(), "global", "")
	r := app.inboxKeyReg()
	a, b := inboxSessionKey{path: "A"}, inboxSessionKey{path: "B"}
	for i := range maxInboxKeyBindings {
		if code := r.reserve(strconv.Itoa(i), a, "original"); code != "" {
			t.Fatal(code)
		}
	}
	r.settle("0", "", true)
	r.confirm("0", b, "wrong-session")
	r.settle("1", "accepted", false)
	if code := r.reserve("1", a, "original"); code != "" {
		t.Fatal(code)
	}
	if got := tl2515Submit(t, app, "local", path, "overflow", "hello"); got.Status != 409 || got.Code != "inbox_capacity_items" || len(ctrl.InboxSnapshot().Items) != 0 {
		t.Fatalf("registry overflow must reject before enqueue: %+v", got)
	}
	r.settle("1", "", false)
	if code := r.reserve("overflow", a, "original"); code != "" {
		t.Fatal(code)
	}
	if _, ok := r.byKey["1"]; ok || len(r.byKey) != maxInboxKeyBindings || !r.byKey["0"].uncertain {
		t.Fatalf("wrong eviction: size=%d uncertain=%+v", len(r.byKey), r.byKey["0"])
	}
}
