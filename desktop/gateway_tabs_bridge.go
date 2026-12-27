package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"reasonix/desktop/internal/desktop/appruntime"
	"reasonix/desktop/internal/desktop/collab"
	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/servepool"
)

// Desktop-side wiring for the gateway's root-level tab endpoints (tl2222,
// desktop-proxy mode stage 2). The gateway runs inside this process, so the
// bridge answers straight from a.tabs / the tab controllers — no serve
// subprocess, no proxy hop. Installed by installServePoolTabBridge at
// startServePool; see internal/servepool/gateway_tabs.go for the wire
// contract.

// ---- event fan-out hub ----

// tabFanoutBuffer is the per-subscriber frame budget. Sized like serve's
// broadcaster (subscriberBufferSize) — enough slack for a bursty turn while
// keeping memory per idle connection bounded.
const tabFanoutBuffer = 128

// tabFanoutSubscriber is one SSE connection's slot. dropped counts frames
// evicted while the consumer was too slow; the next delivered frame is
// preceded by a {"type":"gap","dropped":N} marker so the read side knows its
// view has holes and must re-sync through the history cursor (tl2222:
// "buffered, drop with a gap marker, cursor reset covers the rest").
type tabFanoutSubscriber struct {
	ch      chan []byte
	dropped int64
}

// tabEventFanout fans desktop tab events out to remote SSE subscribers with
// a hard no-back-pressure guarantee for the desktop's own event path:
// publish never blocks and never allocates per subscriber — a slow or dead
// consumer loses frames (marked), never the desktop's event flow.
type tabEventFanout struct {
	mu   sync.Mutex
	subs map[*tabFanoutSubscriber]struct{}
}

func newTabEventFanout() *tabEventFanout {
	return &tabEventFanout{subs: map[*tabFanoutSubscriber]struct{}{}}
}

// subscribe registers one subscriber and returns its channel plus the
// unsubscribe func (idempotent, like serve's broadcaster).
func (f *tabEventFanout) subscribe() (<-chan []byte, func()) {
	sub := &tabFanoutSubscriber{ch: make(chan []byte, tabFanoutBuffer)}
	f.mu.Lock()
	f.subs[sub] = struct{}{}
	f.mu.Unlock()
	return sub.ch, func() {
		f.mu.Lock()
		if _, ok := f.subs[sub]; ok {
			delete(f.subs, sub)
			close(sub.ch)
		}
		f.mu.Unlock()
	}
}

// subscriberCount reports the current connection count (zero means publish
// short-circuits before any JSON work — an idle gateway costs the desktop
// event path one map-size read).
func (f *tabEventFanout) subscriberCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.subs)
}

// publish delivers one encoded frame to every subscriber without blocking.
// A full buffer drops the frame and bumps that subscriber's dropped counter;
// when the consumer catches up, the next frame that fits is preceded by a
// gap marker encoding how many frames were lost.
func (f *tabEventFanout) publish(frame []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for sub := range f.subs {
		// First, try to flush a pending gap marker so it precedes the frame
		// that closes the hole. No room means the real frame will drop too;
		// the counter keeps accumulating either way.
		if sub.dropped > 0 {
			gap, err := json.Marshal(map[string]any{"type": "gap", "dropped": sub.dropped})
			if err != nil {
				sub.dropped = 0 // never wedge the hub on a marker error
			} else {
				select {
				case sub.ch <- gap:
					sub.dropped = 0
				default:
				}
			}
		}
		select {
		case sub.ch <- frame:
		default:
			sub.dropped++
		}
	}
}

// fanoutEnvelope is the SSE wire shape for /tabs/events. Two frame types
// flow through one contract: tab_event (a desktop tab wire frame — the same
// JSON the frontend reducer consumes, with frame.tabId for routing) and
// runtime_event (app-level state pushes: tab:meta, runtime-state:changed,
// project-tree:runtime-changed — the signals a remote list refresh needs).
// The gap marker is emitted by publish directly.
type fanoutEnvelope struct {
	Type    string          `json:"type"`              // "tab_event" | "runtime_event"
	Name    string          `json:"name,omitempty"`    // runtime_event only
	Payload json.RawMessage `json:"payload,omitempty"` // runtime_event only
	Frame   json.RawMessage `json:"frame,omitempty"`   // tab_event only
}

// tabFanoutHubPtr lazily builds the app's hub (tests construct App{} bare,
// so no constructor owns the field).
func (a *App) tabFanoutHub() *tabEventFanout {
	if h := a.tabFanoutHubPtr.Load(); h != nil {
		return h
	}
	h := newTabEventFanout()
	if a.tabFanoutHubPtr.CompareAndSwap(nil, h) {
		return h
	}
	return a.tabFanoutHubPtr.Load()
}

// publishTabRuntimePayload is the single entry every wrapped emitter calls.
// It short-circuits before any JSON work when nobody is subscribed, so an
// idle gateway adds one atomic load to the desktop's event path.
func (a *App) publishTabRuntimePayload(name string, payload []any) {
	hub := a.tabFanoutHubPtr.Load()
	if hub == nil || hub.subscriberCount() == 0 {
		return
	}
	env := fanoutEnvelope{Type: "runtime_event", Name: name}
	if len(payload) == 1 {
		if b, err := json.Marshal(payload[0]); err == nil {
			env.Payload = b
		}
	} else if len(payload) > 1 {
		if b, err := json.Marshal(payload); err == nil {
			env.Payload = b
		}
	}
	b, err := json.Marshal(env)
	if err != nil {
		return
	}
	hub.publish(b)
}

// publishTabWireFrame publishes one tab's wire frame (the agent:event
// channel payload — WireEventTab/CorrelatedWireEventTab JSON with tabId).
func (a *App) publishTabWireFrame(payload any) {
	hub := a.tabFanoutHubPtr.Load()
	if hub == nil || hub.subscriberCount() == 0 {
		return
	}
	frame, err := json.Marshal(payload)
	if err != nil {
		return
	}
	env := fanoutEnvelope{Type: "tab_event", Frame: frame}
	b, err := json.Marshal(env)
	if err != nil {
		return
	}
	hub.publish(b)
}

// installTabEventFanout wraps the app-level runtime emitter so desktop app
// events (tab:meta pushes, runtime-state/project-tree changes) reach the
// hub too. Called once at gateway startup, before any subscriber can exist;
// the wrapper delegates to the fallback var so desktop→webview delivery is
// byte-for-byte unchanged.
func (a *App) installTabEventFanout() {
	a.runtimeEvents.Mu.Lock()
	if a.runtimeEvents.EmitFn == nil {
		a.runtimeEvents.EmitFn = func(ctx context.Context, name string, payload ...any) {
			tabcore.RuntimeEventsEmitFallback(ctx, name, payload...)
			a.publishTabRuntimePayload(name, payload)
		}
	}
	a.runtimeEvents.Mu.Unlock()
}

// wrapSinkForFanout installs the per-tab wire-frame tap on a tab sink. The
// emitter's drain goroutine runs the wrapper, so the fan-out work must stay
// O(1)-ish: marshal twice, select-default enqueue, drop on saturation (the
// gap marker keeps the stream honest). Desktop→webview delivery is unchanged.
func wrapSinkForFanout(a *App, s *tabcore.TabEventSink) {
	if a == nil || s == nil {
		return
	}
	s.RuntimeEvents.Mu.Lock()
	if s.RuntimeEvents.EmitFn == nil {
		s.RuntimeEvents.EmitFn = func(ctx context.Context, name string, payload ...any) {
			tabcore.RuntimeEventsEmitFallback(ctx, name, payload...)
			if name == appruntime.EventChannel && len(payload) == 1 {
				a.publishTabWireFrame(payload[0])
				return
			}
			a.publishTabRuntimePayload(name, payload)
		}
	}
	s.RuntimeEvents.Mu.Unlock()
}

// ---- bridge (the servepool.TabBridge implementation) ----

// gatewayTabBridge adapts *App to the servepool.TabBridge interface. The
// adapter exists so the gateway-facing method names never collide with the
// App's own frontend bindings (App.ListTabs predates this file and means the
// tab strip listing).
type gatewayTabBridge struct {
	a *App
}

func (b gatewayTabBridge) ListTabs() ([]servepool.TabListEntry, error) {
	return b.a.gatewayTabList()
}

func (b gatewayTabBridge) OpenTab(req servepool.TabOpenRequest) servepool.TabBridgeResponse {
	return b.a.gatewayTabOpen(req)
}

func (b gatewayTabBridge) TabAction(tabID, action, deviceID string, body []byte) servepool.TabBridgeResponse {
	return b.a.gatewayTabAction(tabID, action, deviceID, body)
}

// TabPrompts/TabPromptDetail are the tl2516 snapshot and reconcile arms.
func (b gatewayTabBridge) TabPrompts(tabID string) servepool.TabBridgeResponse {
	return b.a.gatewayTabPrompts(tabID)
}

func (b gatewayTabBridge) TabPromptDetail(tabID, requestID string) servepool.TabBridgeResponse {
	return b.a.gatewayTabPromptDetail(tabID, requestID)
}

func (b gatewayTabBridge) SubscribeTabEvents(ctx context.Context) (<-chan []byte, func(), error) {
	return b.a.gatewaySubscribeTabEvents(ctx)
}

func (b gatewayTabBridge) TabInboxSubmit(tabID, deviceID string, body []byte) servepool.TabBridgeResponse {
	return b.a.gatewayTabInboxSubmit(tabID, deviceID, body)
}

func (b gatewayTabBridge) TabInboxReceipt(tabID, key, session string) servepool.TabBridgeResponse {
	return b.a.gatewayTabInboxReceipt(tabID, key, session)
}

func (b gatewayTabBridge) TabInboxSnapshot(tabID, session, bindVersion string) servepool.TabBridgeResponse {
	return b.a.gatewayTabInboxSnapshot(tabID, session, bindVersion)
}

// installServePoolTabBridge wires the app-owned tab bridge into the gateway
// (tl2222). Called from startServePool next to the other gates.
func (a *App) installServePoolTabBridge(gw *servepool.Gateway) {
	if gw == nil {
		return
	}
	gw.SetTabBridge(gatewayTabBridge{a: a})
	a.installTabEventFanout()
	// tl2222p3: pass-through decisions leave a trace in the tl2081 mail
	// channel (ask-audit mailbox). Best-effort by contract on the recorder
	// side; a nil sink keeps the action chain functional but untraced.
	a.gatewayPassThroughTrace = collab.GatewayPassThroughMail
}

// gatewayTabList builds the GET /tabs payload: every live tab, one locked
// snapshot each (controller reads stay outside App.Mu — the MetaForTab lock
// order).
func (a *App) gatewayTabList() ([]servepool.TabListEntry, error) {
	a.mu.RLock()
	ids := make([]string, 0, len(a.tabs))
	for id, tab := range a.tabs {
		if tab != nil && a.tabs[tab.ID] == tab {
			ids = append(ids, id)
		}
	}
	a.mu.RUnlock()
	sort.Strings(ids)
	// tl2265: resolve the shared organization roster once per list call, so
	// every row carries the session-group title its topic files under — the
	// same helper the virtual-project /sessions rows use (one roster, one
	// lookup), which is what keeps the GC proxy-mode group tree identical to
	// direct mode.
	groupByTopic := loadSessionGroupTitles()
	entries := make([]servepool.TabListEntry, 0, len(ids))
	for _, id := range ids {
		if entry, ok := a.gatewayTabEntryWithGroups(id, groupByTopic); ok {
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

// gatewayTabEntry snapshots one tab into the wire shape. ok=false when the
// tab vanished mid-snapshot (close raced the read).
func (a *App) gatewayTabEntry(tabID string) (servepool.TabListEntry, bool) {
	return a.gatewayTabEntryWithGroups(tabID, loadSessionGroupTitles())
}

// gatewayTabEntryWithGroups is gatewayTabEntry with a pre-resolved
// topicID → session-group-title map (tl2265), so list calls pay for the
// roster once instead of per tab.
func (a *App) gatewayTabEntryWithGroups(tabID string, groupByTopic map[string]string) (servepool.TabListEntry, bool) {
	var entry servepool.TabListEntry
	a.mu.RLock()
	tab := a.tabs[tabID]
	if tab == nil || a.tabs[tab.ID] != tab {
		a.mu.RUnlock()
		return entry, false
	}
	snap := snapshotTabRuntimeLocked(tab)
	phase := a.sessionRuntimeViewLocked(tab).Phase
	remote := tab.RemoteOpenedBy != ""
	opened := tab.OpenedAtUnix
	activity := tab.ActivityStatus
	root := tab.WorkspaceRoot
	scope := tab.Scope
	generation := tab.SessionGeneration
	a.mu.RUnlock()

	var status control.RuntimeStatus
	if snap.Ctrl != nil {
		status = snap.Ctrl.RuntimeStatus()
	}
	sessionName := ""
	if path := strings.TrimSpace(snap.SessionPath); path != "" {
		sessionName = strings.TrimSuffix(filepath.Base(path), ".jsonl")
	}
	// tl2265: the session-group title the desktop sidebar files this topic
	// under (organization.Group.Title). Absent from the roster = unfiled =
	// empty string; the wire key is always present (no omitempty), aligned
	// with the manifest ProjectState.Group shape (tl2266).
	group := ""
	if topicID := strings.TrimSpace(snap.TopicID); topicID != "" {
		group = groupByTopic[topicID]
	}
	effort := ""
	if snap.Effort != nil {
		effort = strings.TrimSpace(*snap.Effort)
	}
	approvalMode := strings.TrimSpace(snap.CurrentToolApprovalMode())
	return servepool.TabListEntry{
		TabID:              tabID,
		ProjectID:          a.gatewayProjectIDFor(scope, root),
		WorkspaceRoot:      root,
		Scope:              scope,
		Effort:             effort,
		ApprovalMode:       approvalMode,
		TopicID:            snap.TopicID,
		SessionName:        sessionName,
		SessionPath:        snap.SessionPath,
		BindVersion:        tabBindVersion(generation),
		Title:              tab.TopicTitle,
		DesktopLabel:       tab.TopicTitle,
		DesktopLabelSource: tab.TopicTitleSource,
		Group:              group,
		Phase:              string(phase),
		Running:            status.Running,
		PendingPrompt:      status.PendingPrompt,
		ActivityStatus:     activity,
		TurnID:             status.TurnID,
		StopLevel:          status.StopLevel,
		RemoteOpened:       remote,
		OpenedAtUnix:       opened,
	}, true
}

// tabBindVersion renders the verifiable binding version of a tab binding
// (tl2514): "<writer instance>#<generation>". The instance is this desktop
// process's unique session writer id — a desktop restart produces a fresh id,
// so every stale tab reference from before the restart mismatches (实例重启
// 覆盖). The generation is the tab's SessionGeneration, bumped on every
// same-tab session rotation — clear/new/rebind/reopen of the same path
// (同路径关开、标签复用、同标签换会话覆盖). Opaque on the wire: clients echo
// it back verbatim, only the desktop parses it.
func tabBindVersion(generation uint64) string {
	return agent.SessionWriterID() + "#" + strconv.FormatUint(generation, 10)
}

// tabActionExpectations is the client-echoed target of a close/cancel
// (tl2514): the bind version the client was shown (from /tabs or /tabs/open)
// and, for cancel, the foreground turn id it decided on. Empty fields keep
// the legacy contract (desktop-button path, existing clients); a present
// field is validated at the actual execution point — a mismatch answers a
// coded conflict BEFORE any side effect.
type tabActionExpectations struct {
	ExpectedBindVersion string `json:"expectedBindVersion"`
	ExpectedTurnID      string `json:"expectedTurnId"`
}

// parseTabActionExpectations decodes the echoed target from an action body.
// A missing or malformed body yields zero values (legacy contract).
func parseTabActionExpectations(body []byte) tabActionExpectations {
	var ex tabActionExpectations
	if len(body) > 0 {
		_ = json.Unmarshal(body, &ex)
	}
	return ex
}

// gatewayProjectIDFor resolves a tab's serve-pool project id for the wire
// shape. Global scope maps to the pool's "global" virtual project; an
// unregistered root stays empty (the row still lists).
func (a *App) gatewayProjectIDFor(scope, root string) string {
	if scope != "project" || strings.TrimSpace(root) == "" {
		return "global"
	}
	if a.servePool == nil {
		return ""
	}
	return a.servePool.IDForRoot(root)
}

// gatewayTabOpen handles POST /tabs/open. The whole chain runs on the
// desktop's own inactive-open entries (task 264: activate=false never
// touches activeTabID), so a remote open can never steal the desktop user's
// focus or switch their active tab — the hard constraint holds by
// construction, not by extra code. A session whose tab already exists
// resolves to that tab's metadata WITHOUT stamping the remote-open marker:
// a tab the desktop user opened stays theirs.
func (a *App) gatewayTabOpen(req servepool.TabOpenRequest) servepool.TabBridgeResponse {
	scope := strings.TrimSpace(req.Scope)
	root := strings.TrimSpace(req.WorkspaceRoot)
	projectID := strings.TrimSpace(req.ProjectID)
	if scope == "" {
		// Infer: an explicit global marker (scope/project id), else project.
		switch {
		case projectID == "global":
			scope = "global"
		case root != "":
			scope = "project"
		case projectID != "" && a.servePool != nil:
			if resolved := a.servePool.Root(projectID); resolved != "" {
				root = resolved
				scope = "project"
			}
		}
		if scope == "" {
			scope = "global"
		}
	} else if scope == "project" && root == "" && projectID != "" && a.servePool != nil {
		if resolved := a.servePool.Root(projectID); resolved != "" {
			root = resolved
		}
	}
	if scope != "project" {
		scope = "global"
		root = ""
	}

	// Snapshot the pre-open tab ids so a remote-open marker is stamped only
	// on a tab THIS open created (a reused tab keeps its owner's semantics).
	existing := a.gatewayTabIDsForTopic(req.TopicID, req.SessionPath)

	var (
		meta TabMeta
		err  error
	)
	sessionPath := strings.TrimSpace(req.SessionPath)
	switch {
	case sessionPath != "":
		meta, err = a.openTopicSessionInactive(scope, root, strings.TrimSpace(req.TopicID), sessionPath)
	case scope == "project":
		if root == "" {
			return servepool.TabBridgeResponse{
				Status:  http.StatusBadRequest,
				Code:    "missing_root",
				Message: "workspaceRoot (or a resolvable projectId) is required for a project-scope open",
			}
		}
		meta, err = a.openProjectTabInactive(root, strings.TrimSpace(req.TopicID))
	default:
		meta, err = a.openGlobalTabInactive(strings.TrimSpace(req.TopicID))
	}
	if err != nil {
		return servepool.TabBridgeResponse{
			Status:  http.StatusServiceUnavailable,
			Code:    "open_failed",
			Message: err.Error(),
		}
	}
	// Stamp the remote-open marker + open time on the tab this open created.
	// Reused tabs (same session/topic already open) are skipped deliberately.
	marker := "gateway"
	if device := strings.TrimSpace(req.DeviceID); device != "" {
		marker = "gateway:" + device
	}
	a.mu.Lock()
	if _, existed := existing[meta.ID]; !existed {
		if tab := a.tabs[meta.ID]; tab != nil && a.tabs[tab.ID] == tab && tab.RemoteOpenedBy == "" {
			tab.RemoteOpenedBy = marker
		}
	}
	if tab := a.tabs[meta.ID]; tab != nil && tab.OpenedAtUnix == 0 {
		tab.OpenedAtUnix = time.Now().Unix()
	}
	a.mu.Unlock()
	entry, ok := a.gatewayTabEntry(meta.ID)
	if !ok {
		return servepool.TabBridgeResponse{
			Status:  http.StatusServiceUnavailable,
			Code:    "open_failed",
			Message: "tab vanished right after open",
		}
	}
	return servepool.TabBridgeResponse{Entry: &entry}
}

// gatewayTabIDsForTopic snapshots the tab ids that currently resolve to the
// requested session/topic (pre-open state for the marker decision).
func (a *App) gatewayTabIDsForTopic(topicID, sessionPath string) map[string]struct{} {
	out := map[string]struct{}{}
	key := sessionRuntimeKey(strings.TrimSpace(sessionPath))
	a.mu.RLock()
	defer a.mu.RUnlock()
	for id, tab := range a.tabs {
		if tab == nil || a.tabs[tab.ID] != tab {
			continue
		}
		if key != "" && sessionRuntimeKey(tabCurrentSessionPath(tab)) == key {
			out[id] = struct{}{}
			continue
		}
		if strings.TrimSpace(topicID) != "" && tab.TopicID == strings.TrimSpace(topicID) {
			out[id] = struct{}{}
		}
	}
	return out
}

// ---- action skeleton ----

// gatewayTabActionFunc is one registered tab action. The registry below is
// the ONE place an action registers: write the func, add the map entry, and
// POST /tabs/<id>/<action> starts routing to it (tl2222 skeleton contract —
// the tl2222p3 approve/deny/answer entries fulfilled the "one-line
// registration" promise with no gateway change). deviceID is the transport
// identity (tl2219 header), available to actions that audit their caller.
type gatewayTabActionFunc func(a *App, tabID, deviceID string, body []byte) servepool.TabBridgeResponse

// gatewayTabActions is the action registry. close and cancel are the tl2222
// stage-2 entries; approve/deny/answer are the tl2222p3 stage-3 entries
// (approval / ask pass-through, each equivalent to the desktop card's own
// button).
var gatewayTabActions = map[string]gatewayTabActionFunc{
	"close":   tabActionClose,
	"cancel":  tabActionCancel,
	"approve": tabActionApprove,
	"deny":    tabActionDeny,
	"answer":  tabActionAnswer,
}

// gatewayTabAction routes POST /tabs/<id>/<action> through the registry.
func (a *App) gatewayTabAction(tabID, action, deviceID string, body []byte) servepool.TabBridgeResponse {
	fn, ok := gatewayTabActions[action]
	if !ok {
		return servepool.TabBridgeResponse{
			Status:  http.StatusNotFound,
			Code:    "unknown_action",
			Message: fmt.Sprintf("unknown tab action %q", action),
		}
	}
	return fn(a, tabID, deviceID, body)
}

// gatewaySubscribeTabEvents opens one SSE subscriber slot on the hub.
func (a *App) gatewaySubscribeTabEvents(_ context.Context) (<-chan []byte, func(), error) {
	if a == nil {
		return nil, nil, errors.New("app unavailable")
	}
	ch, unsub := a.tabFanoutHub().subscribe()
	return ch, unsub, nil
}

// tabActionClose is the remote close action. Three hard constraints
// (tl2222): refuse tabs the desktop user opened; refuse tabs with live
// runtime work; close only remotely-opened idle tabs. The live-work check
// runs outside App.Mu (controller lock); a turn admitted in the check-close
// window is still safe — CloseTab's runtime mutation barrier serializes the
// teardown behind in-flight turn admission. tl2514 adds the execution-point
// target check: an echoed expectedBindVersion that no longer matches the
// tab's current binding answers 409 bind_conflict BEFORE any side effect —
// the tab the client decided on has since rotated its session (or the
// desktop restarted), and a stale close must never land on the replacement.
func tabActionClose(a *App, tabID, _ string, body []byte) servepool.TabBridgeResponse {
	tab := a.tabByID(tabID)
	if tab == nil {
		return servepool.TabBridgeResponse{
			Status:  http.StatusNotFound,
			Code:    "tab_not_found",
			Message: "no such tab",
		}
	}
	expect := parseTabActionExpectations(body)
	a.mu.RLock()
	remote := tab.RemoteOpenedBy != ""
	alive := a.tabs[tab.ID] == tab
	generation := tab.SessionGeneration
	a.mu.RUnlock()
	if !alive {
		return servepool.TabBridgeResponse{
			Status:  http.StatusNotFound,
			Code:    "tab_not_found",
			Message: "no such tab",
		}
	}
	if !remote {
		// The desktop user opened (or typed into) this tab: it is theirs.
		// A remote client must never close it.
		return servepool.TabBridgeResponse{
			Status:  http.StatusForbidden,
			Code:    "not_remote_opened",
			Message: "tab was not opened remotely; the desktop user owns it",
		}
	}
	// tl2514: verify the expected binding BEFORE any side effect. The
	// generation is read under App.Mu above, in the same snapshot as the
	// liveness check, so the verdict describes the tab as it is now.
	if expected := strings.TrimSpace(expect.ExpectedBindVersion); expected != "" && tabBindVersion(generation) != expected {
		return servepool.TabBridgeResponse{
			Status:  http.StatusConflict,
			Code:    "bind_conflict",
			Message: "tab binding changed since the target was read (session rotated or desktop restarted); re-read /tabs and retry on the current bindVersion",
		}
	}
	if tab.HasActiveRuntimeWork() {
		return servepool.TabBridgeResponse{
			Status:  http.StatusConflict,
			Code:    "turn_running",
			Message: "a turn is running in this tab; cancel it first",
		}
	}
	if err := a.CloseTab(tabID); err != nil {
		return servepool.TabBridgeResponse{
			Status:  http.StatusConflict,
			Code:    "close_failed",
			Message: err.Error(),
		}
	}
	return servepool.TabBridgeResponse{}
}

// tabActionCancel is the remote cancel action. It routes through
// CancelStopForTab — the exact entry the desktop stop button drives — so the
// three-level stop escalation (graceful cancel → force grace → force) and
// its fallback semantics are inherited verbatim (tl2222 user ruling: the
// remote cancel IS the desktop stop button). Errors map onto the coded
// family without losing the cause text. tl2514 adds the execution-point
// target checks BEFORE the press: a stale expectedBindVersion answers 409
// bind_conflict, a stale expectedTurnId answers 409 turn_changed — both with
// ZERO presses, so a stop the client aimed at a replaced session or a
// finished turn can never land on whatever runs now.
func tabActionCancel(a *App, tabID, _ string, body []byte) servepool.TabBridgeResponse {
	tab := a.tabByID(tabID)
	if tab == nil {
		return servepool.TabBridgeResponse{
			Status:  http.StatusNotFound,
			Code:    "tab_not_found",
			Message: "no such tab",
		}
	}
	expect := parseTabActionExpectations(body)
	a.mu.RLock()
	generation := tab.SessionGeneration
	ctrl := tab.Ctrl
	a.mu.RUnlock()
	// tl2514: target verification precedes the stop press. The binding and
	// the live turn are the two components the client's decision was made
	// on; either drifting invalidates the request.
	if expected := strings.TrimSpace(expect.ExpectedBindVersion); expected != "" && tabBindVersion(generation) != expected {
		return servepool.TabBridgeResponse{
			Status:  http.StatusConflict,
			Code:    "bind_conflict",
			Message: "tab binding changed since the target was read (session rotated or desktop restarted); re-read /tabs and retry on the current bindVersion",
		}
	}
	if expectedTurn := strings.TrimSpace(expect.ExpectedTurnID); expectedTurn != "" {
		current := ""
		if ctrl != nil {
			current = ctrl.RuntimeStatus().TurnID
		}
		if current != expectedTurn {
			return servepool.TabBridgeResponse{
				Status:  http.StatusConflict,
				Code:    "turn_changed",
				Message: "the expected turn is no longer running in this tab; re-read /tabs and retry on the current turnId",
			}
		}
	}
	err := a.CancelStopForTab(tabID)
	if err == nil {
		// Report the escalation level the press landed on so the remote
		// client can mirror the desktop stop button's face.
		level := 0
		if tab := a.tabByID(tabID); tab != nil && tab.Ctrl != nil {
			if st := tab.Ctrl.RuntimeStatus(); st.StopLevel > 0 {
				level = st.StopLevel
			} else {
				level = control.StopLevelNormal
			}
		}
		return servepool.TabBridgeResponse{Payload: map[string]any{
			"status":    "stop_requested",
			"stopLevel": level,
		}}
	}
	// Map through the desktop's coded-error family (inboxWailsError knows
	// the workspace starting/failed string-prefix verdicts and passes
	// already-coded errors through), then decode — no cause text lost.
	mapped := inboxWailsError(err)
	var coded *inboxCodedError
	if errors.As(mapped, &coded) {
		return servepool.TabBridgeResponse{
			Status:  http.StatusConflict,
			Code:    coded.code,
			Message: coded.cause.Error(),
		}
	}
	return servepool.TabBridgeResponse{
		Status:  http.StatusConflict,
		Code:    "cancel_failed",
		Message: err.Error(),
	}
}

// inboxErrorCodeFor extracts the coded family's machine code from a
// desktop inbox error (inboxWailsError wraps known sentinel errors as
// inboxCodedError; its Error() text is "reasonix_error:<code>"). Returns
// ok=false for uncoded errors so callers can pick a sane default.
func inboxErrorCodeFor(err error) (string, bool) {
	var coded *inboxCodedError
	if errors.As(err, &coded) {
		return coded.code, true
	}
	return "", false
}

// clearRemoteOpenedMarker is the grab-back gesture: the first desktop-user
// submission into a remotely-opened tab returns it to the desktop user
// (tl2222: "the desktop user typing into the tab removes the marker").
// fromBridge submissions are the REMOTE side talking; they must not clear.
func (a *App) clearRemoteOpenedMarker(tabID string, fromBridge bool) {
	if fromBridge {
		return
	}
	a.mu.Lock()
	if tab := a.tabs[tabID]; tab != nil && a.tabs[tab.ID] == tab && tab.RemoteOpenedBy != "" {
		tab.RemoteOpenedBy = ""
		slog.Info("desktop: remote-opened tab reclaimed by desktop user input", "tab", tabID)
	}
	a.mu.Unlock()
}
