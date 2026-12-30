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
	"reasonix/internal/organization"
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
	// direct mode. tl2610: the shared projection also carries the protocol v2
	// `organization` object, keyed by the tab's real ownership scope.
	roster := organization.LoadProjection()
	entries := make([]servepool.TabListEntry, 0, len(ids))
	for _, id := range ids {
		if entry, ok := a.gatewayTabEntryWithRoster(id, roster); ok {
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

// gatewayTabEntry snapshots one tab into the wire shape. ok=false when the
// tab vanished mid-snapshot (close raced the read).
func (a *App) gatewayTabEntry(tabID string) (servepool.TabListEntry, bool) {
	return a.gatewayTabEntryWithRoster(tabID, organization.LoadProjection())
}

// gatewayTabEntryWithRoster is gatewayTabEntry with a pre-resolved shared
// organization projection (tl2265/tl2610), so list calls pay for the roster
// once instead of per tab.
func (a *App) gatewayTabEntryWithRoster(tabID string, roster *organization.RosterProjection) (servepool.TabListEntry, bool) {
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
	// tl2610: resolved by the tab's real ownership (scope + workspaceRoot),
	// alongside the protocol v2 organization object.
	ownerScope, ownerRoot := organization.SessionOwner(scope, root, root)
	topicID := strings.TrimSpace(snap.TopicID)
	group := roster.GroupTitle(ownerScope, ownerRoot, topicID)
	org := roster.Project(ownerScope, ownerRoot, topicID)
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
		Organization:       org,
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
		// tl2610: a NEW Global session must carry a stable topic identity and
		// the default session title, not the workspace label "Global" — the
		// Task 755 title rule only gives a topic-less surface the workspace
		// label, so mint the topic before the tab is born. (Existing topic
		// requests keep their identity; the topic-title registry is indexed
		// best-effort like assignFreshSessionTopic.)
		topicID := strings.TrimSpace(req.TopicID)
		if topicID == "" {
			topicID = newTopicID()
			if indexErr := ensureTopicIndexedWithCreatedAt("global", "", topicID, defaultTopicTitle, topicTitleSourceAuto, time.Now().UnixMilli()); indexErr != nil {
				a.topicIndexWriteFailures.Add(1)
				slog.Warn("desktop: remote new global session topic index write failed",
					"topic_id", topicID, "err", indexErr)
			}
		}
		meta, err = a.openGlobalTabInactive(topicID)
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
	// tl2610: topic rename with the four-field binding guard (tabId route +
	// topicId/sessionPath/bindVersion body). Writes through App.RenameTopic
	// only; session file name, topic ID and bindVersion are untouched.
	"rename": tabActionRename,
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

// Both remote actions need the original tab object, even if a replacement
// has the same ID, generation and path. Do not recover or activate a tab here.
func (a *App) gatewayActionTarget(tabID string) *gatewayTabActionTarget {
	a.mu.RLock()
	defer a.mu.RUnlock()
	tab := a.tabs[tabID]
	if tab == nil || tab.Removed || tab.ID != tabID {
		return nil
	}
	return &gatewayTabActionTarget{
		tab: tab, generation: tab.SessionGeneration, ctrl: tab.Ctrl,
		path: tab.SessionPath, topicID: strings.TrimSpace(tab.TopicID),
		remoteOwner: tab.RemoteOpenedBy,
	}
}

// gatewayTabRenameRequest is the POST /tabs/<id>/rename body. The four
// binding fields — tabId (route), topicId, sessionPath, bindVersion — must
// echo the client's /tabs row; any mismatch refuses without side effects.
// Only the display title changes (App.RenameTopic): the session file name,
// topic ID and bindVersion stay untouched.
type gatewayTabRenameRequest struct {
	Title       string `json:"title"`
	TopicID     string `json:"topicId"`
	SessionPath string `json:"sessionPath"`
	BindVersion string `json:"bindVersion"`
}

func tabActionRename(a *App, tabID, _ string, body []byte) servepool.TabBridgeResponse {
	var req gatewayTabRenameRequest
	if len(body) == 0 || json.Unmarshal(body, &req) != nil {
		return codedTabActionError(http.StatusBadRequest, "invalid_body",
			"rename requires a JSON body with title, topicId, sessionPath and bindVersion")
	}
	title := strings.TrimSpace(req.Title)
	topicID := strings.TrimSpace(req.TopicID)
	sessionPath := strings.TrimSpace(req.SessionPath)
	bindVersion := strings.TrimSpace(req.BindVersion)
	if title == "" || topicID == "" || sessionPath == "" || bindVersion == "" {
		return codedTabActionError(http.StatusBadRequest, "invalid_body",
			"title, topicId, sessionPath and bindVersion are required")
	}
	target := a.gatewayActionTarget(tabID)
	if target == nil {
		return codedTabActionError(http.StatusNotFound, "tab_not_found", "no such tab")
	}
	if target.tab.ID != tabID || target.topicID != topicID || target.path != sessionPath || tabBindVersion(target.generation) != bindVersion {
		return tabBindingConflict()
	}
	if err := a.RenameTopic(topicID, title); err != nil {
		return codedTabActionError(http.StatusConflict, "rename_failed", err.Error())
	}
	entry, ok := a.gatewayTabEntry(tabID)
	if !ok {
		return codedTabActionError(http.StatusServiceUnavailable, "rename_failed", "tab vanished after rename")
	}
	return servepool.TabBridgeResponse{Entry: &entry}
}

func tabActionClose(a *App, tabID, _ string, body []byte) servepool.TabBridgeResponse {
	target := a.gatewayActionTarget(tabID)
	if target == nil {
		return codedTabActionError(http.StatusNotFound, "tab_not_found", "no such tab")
	}
	if target.remoteOwner == "" {
		return codedTabActionError(http.StatusForbidden, "not_remote_opened", "tab was not opened remotely; the desktop user owns it")
	}
	expect := parseTabActionExpectations(body)
	if expected := strings.TrimSpace(expect.ExpectedBindVersion); expected != "" && tabBindVersion(target.generation) != expected {
		return tabBindingConflict()
	}
	if controllerHasActiveRuntimeWork(target.ctrl) {
		return codedTabActionError(http.StatusConflict, "turn_running", errGatewayCloseBusy.Error())
	}
	// The preflight above gives a fast reply. Recheck inside the runtime
	// mutation barrier before saving and again when removing the tab.
	return target.close(a, tabID)
}

func tabBindingConflict() servepool.TabBridgeResponse {
	return codedTabActionError(http.StatusConflict, "bind_conflict", "tab binding changed; re-read /tabs before retrying")
}

func tabStopTurnConflict() servepool.TabBridgeResponse {
	return codedTabActionError(http.StatusConflict, "turn_changed", "cannot confirm the original running turn; re-read /tabs before retrying")
}

type boundStopController interface {
	CancelStopIfTurn(turnID, path string, lockBinding func() func()) (level int, matched bool)
}

// lockStopBinding pins only the final controller check and capture. Release
// before delivering cancellation or touching the message queue.
func (target *gatewayTabActionTarget) lockStopBinding(a *App, tabID string) func() {
	a.mu.RLock()
	if !target.sameBindingLocked(a.tabs[tabID]) {
		a.mu.RUnlock()
		return nil
	}
	return a.mu.RUnlock
}

func tabStopRequested(level int) servepool.TabBridgeResponse {
	return servepool.TabBridgeResponse{Payload: map[string]any{"status": "stop_requested", "stopLevel": level}}
}

// A targeted press cannot fall back to the unconditional desktop action:
// switching controllers or turns in between would stop the wrong work.
func (target *gatewayTabActionTarget) stop(a *App, tabID, expectedTurn string) servepool.TabBridgeResponse {
	if target.ctrl == nil {
		return tabStopTurnConflict()
	}
	status := target.ctrl.RuntimeStatus()
	if status.TurnID == "" || (expectedTurn != "" && status.TurnID != expectedTurn) {
		return tabStopTurnConflict()
	}
	stopper, ok := target.ctrl.(boundStopController)
	if !ok {
		return codedTabActionError(http.StatusConflict, "cancel_failed", "controller cannot safely stop the requested turn")
	}
	// Pin the binding just for the controller's stop decision. No status
	// queries, synchronous event sinks or terminal work under App.mu.
	bindingChanged := false
	level, matched := stopper.CancelStopIfTurn(status.TurnID, target.path, func() func() {
		release := target.lockStopBinding(a, tabID)
		bindingChanged = release == nil
		return release
	})
	if bindingChanged {
		return tabBindingConflict()
	}
	if !matched {
		return tabStopTurnConflict()
	}
	return tabStopRequested(level)
}

func tabActionCancel(a *App, tabID, _ string, body []byte) servepool.TabBridgeResponse {
	target := a.gatewayActionTarget(tabID)
	if target == nil {
		return codedTabActionError(http.StatusNotFound, "tab_not_found", "no such tab")
	}
	expect := parseTabActionExpectations(body)
	bind, turn := strings.TrimSpace(expect.ExpectedBindVersion), strings.TrimSpace(expect.ExpectedTurnID)
	if bind != "" && tabBindVersion(target.generation) != bind {
		return tabBindingConflict()
	}
	if bind != "" || turn != "" {
		return target.stop(a, tabID, turn)
	}
	// No target supplied: preserve the desktop button and its fallback.
	err := a.CancelStopForTab(tabID)
	if err == nil {
		level := 0
		if current := a.gatewayActionTarget(tabID); current != nil && current.ctrl != nil {
			level = max(control.StopLevelNormal, current.ctrl.RuntimeStatus().StopLevel)
		}
		return tabStopRequested(level)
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
