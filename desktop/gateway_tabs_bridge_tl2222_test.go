package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	remote "reasonix/desktop/internal/desktop/remote"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/servepool"
)

// tl2222 desktop-side tests: the action skeleton (close/cancel), the
// remote-open marker lifecycle, the focus guarantee for POST /tabs/open, the
// inbox gate's Source/JSON enhancements, and the SSE fan-out hub's
// zero-blocking + gap-marker contract.

// ---- fixtures ----

// tl2222StopController is a stub controller that counts CancelStop presses —
// the same entry the desktop stop button drives — so a remote cancel can be
// asserted to be THAT entry with the same escalation count.
type tl2222StopController struct {
	stubSessionAPI
	mu        sync.Mutex
	stopCalls int
	running   bool
}

func (c *tl2222StopController) CancelStop() {
	c.mu.Lock()
	c.stopCalls++
	c.mu.Unlock()
}

func (c *tl2222StopController) presses() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.stopCalls
}

func (c *tl2222StopController) RuntimeStatus() control.RuntimeStatus {
	return control.RuntimeStatus{Running: c.running}
}

func newTabsBridgeFixtureTL2222(t *testing.T) (*App, *WorkspaceTab) {
	t.Helper()
	isolateDesktopUserDirs(t)
	app := NewApp()
	tab := &WorkspaceTab{ID: "tl2222-tab", Scope: "global", DisabledMCP: map[string]ServerView{}}
	app.mu.Lock()
	app.tabs[tab.ID] = tab
	app.tabOrder = []string{tab.ID}
	app.activeTabID = tab.ID
	app.mu.Unlock()
	return app, tab
}

// ---- cancel (验收2: 取消等效性) ----

// TestRemoteCancelDrivesDesktopStopEntryTL2222 (红证A4): a remote cancel
// must drive the exact entry the desktop stop button drives
// (CancelStopForTab → controller.CancelStop) with matching escalation
// counts — two remote presses = two counts, and the desktop button's press
// rides the same counter. If the action ever short-circuits to a plain
// single-level ctrl.Cancel(), the counter stays at zero and this goes red.
func TestRemoteCancelDrivesDesktopStopEntryTL2222(t *testing.T) {
	app, tab := newTabsBridgeFixtureTL2222(t)
	fake := &tl2222StopController{}
	app.mu.Lock()
	tab.Ctrl = fake
	app.mu.Unlock()

	resp := app.gatewayTabAction(tab.ID, "cancel", "", nil)
	if resp.Code != "" {
		t.Fatalf("cancel returned error code %q (%s), want success", resp.Code, resp.Message)
	}
	if fake.presses() != 1 {
		t.Fatalf("after one remote cancel, stop-entry presses = %d, want 1", fake.presses())
	}
	payload, ok := resp.Payload.(map[string]any)
	if !ok || payload["status"] != "stop_requested" {
		t.Fatalf("cancel payload = %+v, want stop_requested", resp.Payload)
	}

	// Second remote press advances the same escalation (the three-level
	// ladder's counter is the press count on the shared entry).
	resp = app.gatewayTabAction(tab.ID, "cancel", "", nil)
	if resp.Code != "" {
		t.Fatalf("second cancel error: %q", resp.Code)
	}
	if fake.presses() != 2 {
		t.Fatalf("after two remote cancels, stop-entry presses = %d, want 2", fake.presses())
	}

	// The desktop button itself presses the SAME entry.
	if err := app.CancelStopForTab(tab.ID); err != nil {
		t.Fatalf("desktop CancelStopForTab: %v", err)
	}
	if fake.presses() != 3 {
		t.Fatalf("after desktop button press, stop-entry presses = %d, want 3 (shared entry)", fake.presses())
	}
}

// TestRemoteCancelUnknownTabTL2222 (验收1·A2 桌面半): an unknown tab is 404
// tab_not_found — never the "workspace is still starting" prose that the
// bound method would produce for a missing tab.
func TestRemoteCancelUnknownTabTL2222(t *testing.T) {
	app, _ := newTabsBridgeFixtureTL2222(t)
	resp := app.gatewayTabAction("no-such-tab", "cancel", "", nil)
	if resp.Status != http.StatusNotFound || resp.Code != "tab_not_found" {
		t.Fatalf("unknown-tab cancel = %+v, want 404 tab_not_found", resp)
	}
}

// TestRemoteCancelWorkspaceNotReadyTL2222 (红证A5): a tab whose controller
// never came up maps the bound method's coded family without losing
// information — starting and start-failed are distinct codes, both 409.
func TestRemoteCancelWorkspaceNotReadyTL2222(t *testing.T) {
	app, tab := newTabsBridgeFixtureTL2222(t)

	resp := app.gatewayTabAction(tab.ID, "cancel", "", nil)
	if resp.Status != http.StatusConflict || resp.Code != "workspace_starting" {
		t.Fatalf("fresh-tab cancel = %+v, want 409 workspace_starting", resp)
	}

	app.mu.Lock()
	tab.StartupErr = "provider unreachable"
	app.mu.Unlock()
	resp = app.gatewayTabAction(tab.ID, "cancel", "", nil)
	if resp.Status != http.StatusConflict || resp.Code != "workspace_start_failed" {
		t.Fatalf("failed-start cancel = %+v, want 409 workspace_start_failed", resp)
	}
	if resp.Message == "" {
		t.Fatal("error message lost the cause text")
	}
}

// TestInboxCodedErrorDecodesTL2222: the owner_elsewhere coded error produced
// by CancelStopForTab's other-process branch survives errors.As decoding —
// the mapping chain the HTTP layer (409 {"code":"owner_elsewhere"}, covered
// gateway-side in servepool) depends on.
func TestInboxCodedErrorDecodesTL2222(t *testing.T) {
	err := &inboxCodedError{code: "owner_elsewhere", cause: errOwnerElsewhereCause()}
	code, ok := inboxErrorCodeFor(err)
	if !ok || code != "owner_elsewhere" {
		t.Fatalf("inboxErrorCodeFor = (%q, %v), want owner_elsewhere true", code, ok)
	}
}

func errOwnerElsewhereCause() error {
	return &remoteOwnershipStubError{}
}

type remoteOwnershipStubError struct{}

func (*remoteOwnershipStubError) Error() string { return "session is running in another process" }

// ---- open (验收3: 开标签页不抢焦点) ----

// TestRemoteOpenDoesNotStealFocusTL2222 (红证A6): with the desktop user
// actively on tab A, a remote open of project B must leave activeTabID at A
// while B appears in the tab set — the inactive-open chain (task 264) is the
// whole guarantee. It must also stamp the remote-open marker on the NEW tab
// only.
func TestRemoteOpenDoesNotStealFocusTL2222(t *testing.T) {
	isolateDesktopUserDirs(t)
	projectRoot := t.TempDir()
	app := &App{
		registry: remote.NewRegistry(),
		tabs: map[string]*WorkspaceTab{
			"desktop-active": {
				ID: "desktop-active", Scope: "project", WorkspaceRoot: projectRoot,
				TopicID: "topic-a", TopicTitle: "Desktop A", Ready: true,
				DisabledMCP: map[string]ServerView{},
			},
		},
		tabOrder:    []string{"desktop-active"},
		activeTabID: "desktop-active",
	}

	req := servepool.TabOpenRequest{Scope: "project", WorkspaceRoot: projectRoot, TopicID: "topic-remote", DeviceID: "dev-9"}
	resp := app.gatewayTabOpen(req)
	if resp.Code != "" || resp.Entry == nil {
		t.Fatalf("remote open = %+v, want a tab entry", resp)
	}
	if app.activeTabID != "desktop-active" {
		t.Fatalf("active tab = %q after remote open, want desktop-active (focus stolen)", app.activeTabID)
	}
	if resp.Entry.TabID == "desktop-active" {
		t.Fatal("remote open resolved to the desktop user's active tab")
	}
	app.mu.RLock()
	_, opened := app.tabs[resp.Entry.TabID]
	var openedTab *WorkspaceTab
	if opened {
		openedTab = app.tabs[resp.Entry.TabID]
	}
	app.mu.RUnlock()
	if !opened || openedTab == nil {
		t.Fatalf("remote-opened tab %q missing from the tab set", resp.Entry.TabID)
	}
	if !resp.Entry.RemoteOpened {
		t.Fatalf("remote-opened entry not flagged: %+v", resp.Entry)
	}
	app.mu.RLock()
	marker := openedTab.RemoteOpenedBy
	app.mu.RUnlock()
	if marker != "gateway:dev-9" {
		t.Fatalf("remote-open marker = %q, want gateway:dev-9", marker)
	}
}

// TestRemoteOpenReusesDesktopTabWithoutMarkerTL2222: opening a session the
// desktop user already has open resolves to THAT tab and must NOT stamp the
// remote marker — the desktop user's tab stays theirs (the remote-close
// hard constraint depends on this).
func TestRemoteOpenReusesDesktopTabWithoutMarkerTL2222(t *testing.T) {
	isolateDesktopUserDirs(t)
	root := t.TempDir()
	dir := config.ProjectSessionDir(root)
	if err := mkdirAllTL2222(dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "sess-owned.jsonl")
	if err := writeFileTL2222(path, []byte("")); err != nil {
		t.Fatal(err)
	}
	app := &App{
		registry: remote.NewRegistry(),
		tabs: map[string]*WorkspaceTab{
			"owned": {
				ID: "owned", Scope: "project", WorkspaceRoot: root,
				TopicID: "topic-owned", SessionPath: path, Ready: true,
				DisabledMCP: map[string]ServerView{},
			},
		},
		tabOrder:    []string{"owned"},
		activeTabID: "owned",
	}
	resp := app.gatewayTabOpen(servepool.TabOpenRequest{
		Scope: "project", WorkspaceRoot: root, TopicID: "topic-owned", SessionPath: path,
	})
	if resp.Code != "" {
		t.Fatalf("open of desktop-held session failed: %+v", resp)
	}
	if resp.Entry.TabID != "owned" {
		t.Fatalf("open resolved to %q, want the existing owned tab", resp.Entry.TabID)
	}
	if resp.Entry.RemoteOpened {
		t.Fatal("reused desktop tab was flagged remote-opened; the desktop user would lose close protection")
	}
}

// ---- close (验收4: 三条硬约束) ----

// TestRemoteCloseRefusesDesktopOwnedTabTL2222 (红证A7-①): a tab the desktop
// user opened is never closable remotely.
func TestRemoteCloseRefusesDesktopOwnedTabTL2222(t *testing.T) {
	app, tab := newTabsBridgeFixtureTL2222(t)
	resp := app.gatewayTabAction(tab.ID, "close", "", nil)
	if resp.Status != http.StatusForbidden || resp.Code != "not_remote_opened" {
		t.Fatalf("close of desktop-owned tab = %+v, want 403 not_remote_opened", resp)
	}
}

// TestRemoteCloseRefusesRunningTurnTL2222 (红证A7-②): a remotely-opened tab
// with live runtime work refuses the close — the turn belongs to the agent,
// closing the surface under it would strand it.
func TestRemoteCloseRefusesRunningTurnTL2222(t *testing.T) {
	app, tab := newTabsBridgeFixtureTL2222(t)
	fake := &tl2222StopController{running: true}
	app.mu.Lock()
	tab.RemoteOpenedBy = "gateway:dev-1"
	tab.Ctrl = fake
	app.mu.Unlock()

	resp := app.gatewayTabAction(tab.ID, "close", "", nil)
	if resp.Status != http.StatusConflict || resp.Code != "turn_running" {
		t.Fatalf("close with running turn = %+v, want 409 turn_running", resp)
	}
}

// TestRemoteCloseClosesIdleRemoteTabTL2222 (红证A7-③对偶): a remotely-opened
// idle tab closes for real — gone from the tab set, and the desktop-owned
// neighbor survives.
func TestRemoteCloseClosesIdleRemoteTabTL2222(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	remoteTab := &WorkspaceTab{
		ID: "remote-tab", Scope: "global", ReadOnly: true,
		RemoteOpenedBy: "gateway:dev-1", DisabledMCP: map[string]ServerView{},
	}
	neighbor := &WorkspaceTab{ID: "neighbor", Scope: "global", Ready: true, DisabledMCP: map[string]ServerView{}}
	app.mu.Lock()
	app.tabs[remoteTab.ID] = remoteTab
	app.tabs[neighbor.ID] = neighbor
	app.tabOrder = []string{remoteTab.ID, neighbor.ID}
	app.mu.Unlock()

	resp := app.gatewayTabAction(remoteTab.ID, "close", "", nil)
	if resp.Code != "" {
		t.Fatalf("close of idle remote tab = %+v, want success", resp)
	}
	app.mu.RLock()
	_, stillThere := app.tabs[remoteTab.ID]
	neighborAlive := app.tabs[neighbor.ID] == neighbor
	app.mu.RUnlock()
	if stillThere {
		t.Fatal("remote tab survived its close")
	}
	if !neighborAlive {
		t.Fatal("the desktop-owned neighbor tab was collateral damage")
	}
}

// ---- action skeleton ----

// TestUnknownActionTL2222: the skeleton answers 404 unknown_action for an
// unregistered action — and ONLY the registry needs a new entry when the
// next action lands. approve/deny/answer registered in tl2222p3; plan-confirm
// stays the unregistered example.
func TestUnknownActionTL2222(t *testing.T) {
	app, tab := newTabsBridgeFixtureTL2222(t)
	resp := app.gatewayTabAction(tab.ID, "plan-confirm", "", nil)
	if resp.Status != http.StatusNotFound || resp.Code != "unknown_action" {
		t.Fatalf("unknown action = %+v, want 404 unknown_action", resp)
	}
	// The stage-3 entries are registered (tl2222p3): they must route past the
	// unknown_action guard (their own fail-closed family answers from here).
	for _, action := range []string{"approve", "deny", "answer"} {
		r := app.gatewayTabAction(tab.ID, action, "", []byte(`{}`))
		if r.Code == "unknown_action" {
			t.Fatalf("action %q answered unknown_action — registry entry missing", action)
		}
	}
}

// ---- inbox gate enhancements (交付6) ----

// TestInboxGateStampsGatewaySourceTL2222 (红证A11): the durable enqueue's
// Source carries the remote device ("gateway-inbox:<id>"; unknown when the
// header was absent) so the desktop UI can tell remote sends apart — task
// 221's drain-merge grouping rides it.
func TestInboxGateStampsGatewaySourceTL2222(t *testing.T) {
	app, tab, _ := newInboxGateFixture(t)

	handled, status, contentType, payload := app.servePoolInboxGate(servepool.InboxGateRequest{
		ProjectID:   "proj",
		ProjectRoot: tab.WorkspaceRoot,
		SessionName: "sess-inbox-gate",
		Intent:      "",
		Body:        []byte(`{"input":"remote hello"}`),
		DeviceID:    "dev-3",
	})
	if !handled || status != http.StatusAccepted || contentType != "application/json" {
		t.Fatalf("gate = (%v, %d, %q), want handled 202 json", handled, status, contentType)
	}
	var receipt struct {
		ItemID string `json:"itemID"`
		Source string `json:"source"`
	}
	if err := json.Unmarshal(payload, &receipt); err != nil {
		t.Fatalf("receipt = %s (err %v)", string(payload), err)
	}
	if receipt.Source != "gateway-inbox:dev-3" {
		t.Fatalf("receipt source = %q, want gateway-inbox:dev-3", receipt.Source)
	}
}

// TestInboxGateUnknownDeviceSourceTL2222: no device header → the explicit
// "gateway-inbox:unknown" stamp (audit trail says "a remote send, device
// unclaimed"), never a bare "desktop".
func TestInboxGateUnknownDeviceSourceTL2222(t *testing.T) {
	app, tab, _ := newInboxGateFixture(t)
	handled, status, _, payload := app.servePoolInboxGate(servepool.InboxGateRequest{
		ProjectID:   "proj",
		ProjectRoot: tab.WorkspaceRoot,
		SessionName: "sess-inbox-gate",
		Body:        []byte(`{"input":"x"}`),
	})
	if !handled || status != http.StatusAccepted {
		t.Fatalf("gate = (%v, %d), want handled 202", handled, status)
	}
	var receipt struct {
		Source string `json:"source"`
	}
	if err := json.Unmarshal(payload, &receipt); err != nil {
		t.Fatalf("receipt = %s", string(payload))
	}
	if receipt.Source != "gateway-inbox:unknown" {
		t.Fatalf("receipt source = %q, want gateway-inbox:unknown", receipt.Source)
	}
}

// TestInboxGateJSONErrorCodesTL2222 (红证A12): gate-written errors are JSON
// in the coded family — a client branches on code ("queued" vs "refused"),
// never on prose. Missing input is 400 missing_input; an uncoded conflict
// still lands in the JSON shape.
func TestInboxGateJSONErrorCodesTL2222(t *testing.T) {
	app, tab, _ := newInboxGateFixture(t)
	handled, status, contentType, payload := app.servePoolInboxGate(servepool.InboxGateRequest{
		ProjectID:   "proj",
		ProjectRoot: tab.WorkspaceRoot,
		SessionName: "sess-inbox-gate",
		Body:        []byte(`{"input":""}`),
	})
	if !handled || status != http.StatusBadRequest || contentType != "application/json" {
		t.Fatalf("missing-input gate = (%v, %d, %q), want handled 400 json", handled, status, contentType)
	}
	var body struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if err := json.Unmarshal(payload, &body); err != nil {
		t.Fatalf("error body not JSON: %v (%s)", err, string(payload))
	}
	if body.Code != "missing_input" {
		t.Fatalf("error code = %q, want missing_input", body.Code)
	}
}

func mkdirAllTL2222(dir string) error {
	return os.MkdirAll(dir, 0o755)
}

func writeFileTL2222(path string, data []byte) error {
	return os.WriteFile(path, data, 0o644)
}

// ---- fan-out hub (验收5: 零阻塞 + gap + 多订阅者；验收6: 断线重连) ----

// TestFanoutSlowConsumerNeverBlocksPublisherTL2222 (红证A8): a subscriber
// that never reads its buffer must not slow the publish path — the desktop
// event path shares this goroutine — and the backlog must be marked with a
// gap frame once the consumer catches up.
func TestFanoutSlowConsumerNeverBlocksPublisherTL2222(t *testing.T) {
	hub := newTabEventFanout()
	slowCh, slowUnsub := hub.subscribe()
	defer slowUnsub()

	start := time.Now()
	for i := 0; i < 2000; i++ {
		hub.publish([]byte(`{"type":"tab_event","frame":{"i":1}}`))
	}
	elapsed := time.Since(start)
	// 2000 publishes into a saturated buffer must be drop-fast, not
	// block-slow. (A blocking publish would take ≥2000 channel-blocking
	// scheduling rounds; the drop path is sub-millisecond-ish, but CI noise
	// exists — assert a generous ceiling, not a benchmark.)
	if elapsed > 2*time.Second {
		t.Fatalf("2000 publishes with a saturated subscriber took %s — the hub is back-pressuring the desktop event path", elapsed)
	}

	// The other subscriber receives every frame (independent buffers).
	okCh, okUnsub := hub.subscribe()
	defer okUnsub()
	for i := 0; i < 10; i++ {
		hub.publish([]byte(`{"n":1}`))
	}
	for i := 0; i < 10; i++ {
		select {
		case frame := <-okCh:
			if string(frame) != `{"n":1}` {
				t.Fatalf("healthy subscriber frame = %s", frame)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("healthy subscriber starved at frame %d", i)
		}
	}

	// Drain the slow subscriber: the backlog beyond its buffer was dropped,
	// so the stream must carry a gap marker telling the read side to
	// re-sync through the history cursor. The gap marker flushes on the
	// next publish once the buffer has room, so keep publishing while the
	// consumer catches up (a live stream, which is exactly the production
	// shape: the consumer is slow, not the stream stopped).
	stopFeed := make(chan struct{})
	defer close(stopFeed)
	go func() {
		for {
			select {
			case <-stopFeed:
				return
			default:
				hub.publish([]byte(`{"type":"tab_event","frame":{"n":1}}`))
				time.Sleep(time.Millisecond)
			}
		}
	}()

	gotGap := false
	drainDeadline := time.After(5 * time.Second)
	for !gotGap {
		select {
		case frame := <-slowCh:
			var marker struct {
				Type    string `json:"type"`
				Dropped int64  `json:"dropped"`
			}
			if err := json.Unmarshal(frame, &marker); err == nil && marker.Type == "gap" && marker.Dropped > 0 {
				gotGap = true
			}
		case <-drainDeadline:
			t.Fatal("slow subscriber never saw a gap marker for its dropped frames")
		}
	}
}

// TestFanoutUnsubscribeIsolatesSubscribersTL2222 (验收6): one connection
// dropping must not disturb the others, and a reconnect (fresh subscribe)
// receives subsequently published events — the read side recovers final
// consistency through its history cursor, not through replayed SSE frames.
func TestFanoutUnsubscribeIsolatesSubscribersTL2222(t *testing.T) {
	hub := newTabEventFanout()
	aCh, aUnsub := hub.subscribe()
	bCh, bUnsub := hub.subscribe()
	defer bUnsub()

	hub.publish([]byte(`{"seq":1}`))
	<-aCh
	<-bCh

	// A drops.
	aUnsub()
	hub.publish([]byte(`{"seq":2}`))
	select {
	case frame := <-bCh:
		if string(frame) != `{"seq":2}` {
			t.Fatalf("B frame after A dropped = %s", frame)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("B starved after A disconnected")
	}
	if hub.subscriberCount() != 1 {
		t.Fatalf("subscriber count = %d, want 1", hub.subscriberCount())
	}

	// A reconnects: new events flow to the fresh subscription.
	a2Ch, a2Unsub := hub.subscribe()
	defer a2Unsub()
	hub.publish([]byte(`{"seq":3}`))
	select {
	case frame := <-a2Ch:
		if string(frame) != `{"seq":3}` {
			t.Fatalf("reconnected A frame = %s", frame)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reconnected subscriber never received new events")
	}

	// Double-unsubscribe is a no-op (the SSE handler defers it).
	aUnsub()
	if hub.subscriberCount() != 2 {
		t.Fatalf("subscriber count after idempotent unsubscribe = %d, want 2", hub.subscriberCount())
	}
}

// TestFanoutIdleZeroCostTL2222: with no subscribers, publish must not do
// JSON work — the gateway idle path shares the desktop event drain loop.
func TestFanoutIdleZeroCostTL2222(t *testing.T) {
	hub := newTabEventFanout()
	hub.publish([]byte(`{"x":1}`))
	if hub.subscriberCount() != 0 {
		t.Fatal("phantom subscriber")
	}
}
