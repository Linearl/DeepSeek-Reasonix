package servepool

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"

	"reasonix/internal/organization"
)

// Gateway root-level desktop-tab endpoints (tl2222, desktop-proxy mode stage 2).
// The gateway runs inside the desktop process, so these endpoints answer
// inline from the app's own tab state — no serve subprocess, no proxy hop —
// following the same hook-registration pattern as SetVirtualSource (tl2244)
// and the root-level POST /projects/open shape.
//
// Routes (all behind the gateway bearer check, like every other gateway
// path):
//
//	GET  /tabs                    list the desktop's open tabs
//	POST /tabs/open               remotely open a tab (background, never
//	                              steals the desktop's active tab)
//	GET  /tabs/events             SSE stream of tab events (fan-out hub)
//	POST /tabs/<id>/<action>      one extensible action skeleton; close and
//	                              cancel are the stage-2 entries (cancel ==
//	                              the desktop stop button, three-level
//	                              escalation intact); approve/deny/answer
//	                              are the stage-3 entries (tl2222p3: gateway
//	                              pass-through for approval and ask cards,
//	                              each equivalent to the desktop card's own
//	                              button)
//	POST /tabs/<id>/inbox         tl2515: submit a follow-up FENCED to this
//	                              desktop tab (session-pinned target fence,
//	                              idempotency-key dedup, receipt payload;
//	                              desktop rejection never falls through to
//	                              a project serve)
//	GET  /tabs/<id>/inbox/receipt tl2515: look up the operation receipt by
//	                              ?key= (&session= pin); 200 confirms,
//	                              409 receipt_unconfirmed means "cannot
//	                              confirm", never "not enqueued"
//	GET  /tabs/<id>/inbox         tl2507: read the exact desktop controller's
//	                              queue, fenced by session and bindVersion
//
// A missing bridge (gateway started without the desktop wiring) answers 503
// so remote clients can tell "endpoint exists, desktop side not wired" from
// a plain 404 route miss — the same definite-failure stance as tl2212.

// TabListEntry is one open desktop tab as seen by remote clients. Field
// names follow the tl2221 design §1.1 draft plus the tl2222 addendum (the
// waiting-for-human face the desktop runtime view already carries:
// pendingPrompt/activityStatus/stopLevel).
type TabListEntry struct {
	TabID string `json:"tabId"`
	// ProjectID is the serve-pool id for the tab's workspace root ("global"
	// for global-scope tabs; empty when the root is not registered in the
	// pool — the tab still lists, history just cannot be proxied by pool id).
	ProjectID         string `json:"projectId,omitempty"`
	WorkspaceRoot     string `json:"workspaceRoot,omitempty"`
	Scope             string `json:"scope,omitempty"`    // "project" | "global"
	ModelRef          string `json:"modelRef,omitempty"` // exact session ref, independent of the project default
	Effort            string `json:"effort,omitempty"`
	ApprovalMode      string `json:"approvalMode,omitempty"`
	SettingsBound     bool   `json:"settingsBound"`              // session + expectedTabId + expectedBindVersion can target this controller
	SettingsProtocol  int    `json:"settingsProtocol,omitempty"` // v2 enforces inbox expectations and conditional policy writes
	ApprovalRevision  string `json:"approvalRevision,omitempty"`
	EffortState       string `json:"effortState,omitempty"`
	CollaborationMode string `json:"collaborationMode,omitempty"`
	Autopilot         bool   `json:"autopilot"`
	TopicID           string `json:"topicId,omitempty"`
	// SessionName is the transcript base name (path minus dir and .jsonl) —
	// the same name serve's /sessions rows carry, so GC can join tab rows
	// with full-session browsing rows.
	SessionName string `json:"sessionName,omitempty"`
	SessionPath string `json:"sessionPath,omitempty"`
	// BindVersion (tl2514) is the verifiable binding target —
	// "<writerInstance>#<generation>", opaque: echo it back as
	// expectedBindVersion on close/cancel; a mismatch is 409 bind_conflict.
	BindVersion string `json:"bindVersion,omitempty"`
	Title       string `json:"title,omitempty"`
	// DesktopLabel/Source mirror the desktop sidebar's topic label
	// (manual wins over auto; serve /sessions carries the same pair).
	DesktopLabel       string `json:"desktopLabel,omitempty"`
	DesktopLabelSource string `json:"desktopLabelSource,omitempty"`
	// Group is the session-group title the desktop sidebar files this topic
	// under (organization.Group.Title), resolved from the tab's TopicID
	// against the shared organization roster (organization.LoadFileCached —
	// the same source serve /sessions and the virtual-project /sessions rows
	// use, so proxy-mode grouping matches direct mode). Empty means unfiled;
	// the key is ALWAYS present on the wire (no omitempty), aligned with the
	// manifest ProjectState.Group shape (tl2266): remote clients branch on a
	// constant key and read the empty string as unfiled. (20261216 tl2265:
	// GC proxy-mode session-group tree.)
	Group string `json:"group"`
	// Organization is the tl2610 protocol v2 organization projection for this
	// tab row (same shared RosterProjection the /sessions rows use). Omitted
	// when the roster is missing or unreadable.
	Organization *organization.SessionOrg `json:"organization,omitempty"`
	// Phase is the desktop session-runtime phase (starting/ready/
	// lease_blocked/failed/closing).
	Phase string `json:"phase,omitempty"`
	// Running mirrors the controller's foreground-turn state;
	// PendingPrompt marks a turn waiting on a human (approval / question /
	// plan confirm) — the tl2222 addendum: expose what the runtime view
	// already knows, invent nothing new.
	Running       bool `json:"running"`
	PendingPrompt bool `json:"pendingPrompt,omitempty"`
	// ActivityStatus is the desktop's own event-driven tab status
	// projection (thinking/streaming/waiting_confirmation/background_job/
	// paused/error) — the closest thing to the design's streamState.
	ActivityStatus string `json:"activityStatus,omitempty"`
	// TurnID is the controller's foreground turn id when one is live.
	TurnID string `json:"turnId,omitempty"`
	// StopLevel is the three-level stop escalation mirror (0 = none;
	// 1 graceful → 2 force-grace → 3 force) so a remote client can render
	// what the desktop stop button would show.
	StopLevel int `json:"stopLevel,omitempty"`
	// RemoteOpened marks a tab opened through POST /tabs/open. Only such
	// tabs may be closed remotely (tl2222 hard constraint); the flag is
	// cleared the moment the desktop user types into the tab.
	RemoteOpened bool `json:"remoteOpened,omitempty"`
	// OpenedAtUnix is when THIS desktop process opened the tab (unix
	// seconds). Restored-at-startup tabs carry their restore time.
	OpenedAtUnix int64 `json:"openedAtUnix,omitempty"`
}

// TabOpenRequest is the POST /tabs/open body. sessionPath empty means
// "follow the topic's latest session, or create a fresh one" (the desktop
// open chain's own semantics); workspaceRoot empty with scope/global or
// projectId=global opens a global tab.
type TabOpenRequest struct {
	Scope         string `json:"scope,omitempty"`
	ProjectID     string `json:"projectId,omitempty"`
	WorkspaceRoot string `json:"workspaceRoot,omitempty"`
	TopicID       string `json:"topicId,omitempty"`
	SessionPath   string `json:"sessionPath,omitempty"`
	// Echo both fields from /tabs to wake only that existing binding.
	ExpectedTabID       string `json:"expectedTabId,omitempty"`
	ExpectedBindVersion string `json:"expectedBindVersion,omitempty"`
	// DeviceID is filled by the gateway from the X-Reasonix-Device-Id
	// header (tl2219), never by the client body — the audit identity rides
	// the transport, not the payload.
	DeviceID string `json:"-"`
}

// TabBridgeResponse carries an action/open verdict back to the gateway.
// Status 0 reads as 200. Code/Message carry the machine-readable error code
// (the desktop's coded-error family) plus a human message; the gateway
// answers {"error": message, "code": code} JSON so clients branch on code,
// never on prose.
type TabBridgeResponse struct {
	Status  int
	Code    string
	Message string
	// Entry is the opened tab's metadata on a successful open.
	Entry *TabListEntry
	// Payload is an optional custom success body (e.g. cancel's
	// stop_requested receipt). Precedence over the default {"status":"ok"}.
	Payload any
}

// TabBridge is the desktop-side handler bundle for the root tab endpoints.
// The desktop installs it at gateway startup (installServePoolTabBridge);
// nil keeps every route at 503 so the failure is definite, not silent.
type TabBridge interface {
	// ListTabs builds the GET /tabs payload. An error is a 503 (tl2212:
	// "cannot see the data" must never read as "no tabs open").
	ListTabs() ([]TabListEntry, error)
	// OpenTab handles POST /tabs/open (background open, no focus steal).
	OpenTab(req TabOpenRequest) TabBridgeResponse
	// TabAction is the extensible action skeleton behind
	// POST /tabs/<id>/<action>. The desktop owns the action registry;
	// close/cancel (stage 2) and approve/deny/answer (stage 3, tl2222p3) are
	// the registered entries. deviceID is the transport-identified caller
	// (X-Reasonix-Device-Id, tl2219) — the audit identity rides the header,
	// never the client-controlled body. body is the raw request body
	// (nil-safe: actions may ignore it).
	TabAction(tabID, action, deviceID string, body []byte) TabBridgeResponse
	// SubscribeTabEvents opens one SSE subscriber's event channel (the
	// per-connection fan-out), mirroring VirtualSource.Events' contract:
	// an error is answered as 503 before any SSE header, the channel
	// carries one encoded JSON value per frame, and the unsubscribe func
	// must be called when the stream ends.
	SubscribeTabEvents(ctx context.Context) (<-chan []byte, func(), error)
	// TabPrompts builds the GET /tabs/<id>/prompts snapshot (tl2516): the
	// pending-set atomic identity scan with per-entry detail where an
	// accessor exists (status "partial" if any read fails).
	TabPrompts(tabID string) TabBridgeResponse
	// TabPromptDetail reconciles one request (tl2516): pending detail, the
	// authoritative final from the decision ledger, resolved-unknown
	// (tombstoned, content gone), or unknown (never a guess).
	TabPromptDetail(tabID, requestID string) TabBridgeResponse
	// TabInboxSubmit answers POST /tabs/<id>/inbox (tl2515/tl2507), fenced to
	// this desktop tab and verified at enqueue. Rejection NEVER forwards to a
	// project serve — the route has no /p/ component, so the proxy path is
	// structurally unreachable. body is {"session","input","display",
	// "intent","idempotencyKey"} (steer also requires "turnId" and
	// "bindVersion"); session pins the expected session path and
	// is required (it is the fence that stops a send from landing in a tab
	// the desktop user switched away). Success renders the unified receipt
	// payload {operationKey,tabId,sessionPath,itemId,disposition,position,
	// paused,idempotent?} where idempotent=true marks 原记录重放 (replay of
	// the original record) against 初次受理 (fresh acceptance); errors stay
	// in the coded family (missing_session, missing_idempotency_key,
	// missing_input, unsupported_intent, inbox_not_submitted,
	// inbox_idempotency_conflict, inbox_idempotency_target_conflict).
	TabInboxSubmit(tabID, deviceID string, body []byte) TabBridgeResponse
	// TabInboxReceipt answers GET /tabs/<id>/inbox/receipt?key=…&session=…
	// (tl2515): a lookup against the ORIGINAL holder or its durable record —
	// never against an arbitrary project queue. 200 + the receipt payload
	// confirms the operation; code receipt_unconfirmed (409) means the
	// receipt cannot be confirmed (expired past the 7-day dedup deadline,
	// restart loss, or target gone) and MUST NOT be read by clients as "the
	// item was not enqueued".
	TabInboxReceipt(tabID, key, session string) TabBridgeResponse
	// TabInboxSnapshot reads the exact desktop controller's queue. The client
	// echoes session and bindVersion from GET /tabs so stale or rebound tabs
	// cannot turn a different queue into a valid empty snapshot.
	TabInboxSnapshot(tabID, session, bindVersion string) TabBridgeResponse
}

// SetTabBridge installs the desktop tab bridge. Call before serving traffic.
func (g *Gateway) SetTabBridge(b TabBridge) {
	g.tabBridge = b
}

// handleTabsList answers GET /tabs.
func (g *Gateway) handleTabsList(w http.ResponseWriter, _ *http.Request) {
	if g.tabBridge == nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{
			"error": "desktop tab bridge is not wired",
		})
		return
	}
	entries, err := g.tabBridge.ListTabs()
	if err != nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return
	}
	if entries == nil {
		entries = []TabListEntry{}
	}
	writeJSON(w, entries)
}

// handleTabsOpen answers POST /tabs/open.
func (g *Gateway) handleTabsOpen(w http.ResponseWriter, r *http.Request) {
	if g.tabBridge == nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{
			"error": "desktop tab bridge is not wired",
		})
		return
	}
	// Only omission selects legacy open. Empty or null expectations must
	// never silently widen a targeted wake to a path-based open.
	var wire struct {
		TabOpenRequest
		ExpectedTabID       json.RawMessage `json:"expectedTabId"`
		ExpectedBindVersion json.RawMessage `json:"expectedBindVersion"`
	}
	if err := json.NewDecoder(r.Body).Decode(&wire); err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{
			"error": "invalid JSON body",
			"code":  "invalid_body",
		})
		return
	}
	req := wire.TabOpenRequest
	if wire.ExpectedTabID != nil || wire.ExpectedBindVersion != nil {
		if json.Unmarshal(wire.ExpectedTabID, &req.ExpectedTabID) != nil || json.Unmarshal(wire.ExpectedBindVersion, &req.ExpectedBindVersion) != nil ||
			strings.TrimSpace(req.ExpectedTabID) == "" || strings.TrimSpace(req.ExpectedBindVersion) == "" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]string{
				"error": "expectedTabId and expectedBindVersion must be non-empty strings supplied together",
				"code":  "missing_target_identity",
			})
			return
		}
	}
	// The audit identity rides the transport header (tl2219), never the
	// client-controlled body.
	req.DeviceID = strings.TrimSpace(r.Header.Get(deviceIDHeader))
	resp := g.tabBridge.OpenTab(req)
	writeTabBridgeResponse(w, resp, http.StatusServiceUnavailable, map[string]any{
		"error": "tab open failed",
		"code":  "open_failed",
	})
}

// actionBodyMax bounds an action body; tab actions are control-plane
// messages, not payloads (the inbox gate's 8 MiB input budget does not
// apply here).
const actionBodyMax = 64 << 10

// handleTabAction answers POST /tabs/<id>/<action> — the extensible action
// skeleton. The gateway only parses the route and forwards the transport
// device identity; the desktop bridge owns the action registry (tl2222:
// cancel first; tl2222p3 adds approve/deny/answer — one entry each, no
// further gateway change).
func (g *Gateway) handleTabAction(w http.ResponseWriter, r *http.Request, tabID, action string) {
	if g.tabBridge == nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{
			"error": "desktop tab bridge is not wired",
		})
		return
	}
	tabID = strings.TrimSpace(tabID)
	action = strings.TrimSpace(action)
	if tabID == "" || action == "" {
		writeJSONStatus(w, http.StatusNotFound, map[string]string{
			"error": "tab not found",
			"code":  "tab_not_found",
		})
		return
	}
	// Actions are control-plane: bound the body and never fail the route on
	// a read error the action itself can judge (it gets whatever parsed).
	var body []byte
	if r.Body != nil {
		data, _ := io.ReadAll(io.LimitReader(r.Body, actionBodyMax))
		_ = r.Body.Close()
		body = data
	}
	// The audit identity rides the transport header (tl2219), never the
	// client-controlled body — same rule as POST /tabs/open.
	deviceID := strings.TrimSpace(r.Header.Get(deviceIDHeader))
	resp := g.tabBridge.TabAction(tabID, action, deviceID, body)
	writeTabBridgeResponse(w, resp, http.StatusConflict, map[string]any{
		"error": "action failed",
		"code":  "action_failed",
	})
}

// writeTabBridgeResponse renders a TabBridgeResponse. A response with a Code
// is an error: it answers resp.Status (or fallbackStatus when zero) with
// {"error","code"} JSON; the fallback map only fills fields the bridge left
// empty so the definite-failure family keeps its shape.
func writeTabBridgeResponse(w http.ResponseWriter, resp TabBridgeResponse, fallbackStatus int, fallback map[string]any) {
	if resp.Code != "" {
		status := resp.Status
		if status == 0 {
			status = fallbackStatus
		}
		body := map[string]any{}
		for k, v := range fallback {
			body[k] = v
		}
		body["error"] = resp.Message
		body["code"] = resp.Code
		writeJSONStatus(w, status, body)
		return
	}
	if resp.Payload != nil {
		writeJSON(w, resp.Payload)
		return
	}
	if resp.Entry != nil {
		writeJSON(w, resp.Entry)
		return
	}
	writeJSON(w, map[string]string{"status": "ok"})
}

// handleTabsEvents answers GET /tabs/events with the same SSE wire contract
// as serveVirtualEvents (": connected" first, "data: <json>" frames, 15s
// keepalive pings).
func (g *Gateway) handleTabsEvents(w http.ResponseWriter, r *http.Request) {
	if g.tabBridge == nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{
			"error": "desktop tab bridge is not wired",
		})
		return
	}
	src := &VirtualSource{
		Events: func(ctx context.Context) (<-chan []byte, func(), error) {
			return g.tabBridge.SubscribeTabEvents(ctx)
		},
	}
	g.serveVirtualEvents(w, r, src)
}

// isTabRouteSuffix reports whether path is exactly /tabs/<id>/<suffix> for a
// non-empty, slash-free tab id. The tl2515 inbox routes sit on this shape;
// the generic action skeleton keeps its own parsing.
func isTabRouteSuffix(path, suffix string) bool {
	rest, found := strings.CutPrefix(path, "/tabs/")
	if !found {
		return false
	}
	tabID, ok := strings.CutSuffix(rest, "/"+suffix)
	return ok && tabID != "" && !strings.Contains(tabID, "/")
}

// handleTabInboxSubmit answers POST /tabs/<id>/inbox (tl2515). The body rides
// the same 8 MiB budget as the /p/<id>/inbox gate (one input family), not the
// 64 KiB action cap — submissions are payloads, not control-plane messages.
func (g *Gateway) handleTabInboxSubmit(w http.ResponseWriter, r *http.Request, tabID string) {
	if g.tabBridge == nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{
			"error": "desktop tab bridge is not wired",
		})
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, gatewayInboxBodyLimit))
	_ = r.Body.Close()
	if err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{
			"error": "read inbox body: " + err.Error(),
			"code":  "invalid_body",
		})
		return
	}
	// The audit identity rides the transport header (tl2219), never the
	// client-controlled body — same rule as POST /tabs/open.
	deviceID := strings.TrimSpace(r.Header.Get(deviceIDHeader))
	resp := g.tabBridge.TabInboxSubmit(tabID, deviceID, raw)
	writeTabBridgeResponse(w, resp, http.StatusConflict, map[string]any{
		"error": "inbox submit failed",
		"code":  "inbox_not_submitted",
	})
}

// handleTabInboxSnapshot answers GET /tabs/<id>/inbox (tl2507 C). The target
// identity is required; a missing or stale identity is never an empty queue.
func (g *Gateway) handleTabInboxSnapshot(w http.ResponseWriter, r *http.Request, tabID string) {
	if g.tabBridge == nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{
			"error": "desktop tab bridge is not wired",
			"code":  "inbox_unavailable",
		})
		return
	}
	session := strings.TrimSpace(r.URL.Query().Get("session"))
	if session == "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "session is required", "code": "missing_session"})
		return
	}
	bindVersion := strings.TrimSpace(r.URL.Query().Get("bindVersion"))
	if bindVersion == "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "bindVersion is required", "code": "missing_bind_version"})
		return
	}
	resp := g.tabBridge.TabInboxSnapshot(strings.TrimSpace(tabID), session, bindVersion)
	writeTabBridgeResponse(w, resp, http.StatusConflict, map[string]any{
		"error": "inbox snapshot failed",
		"code":  "inbox_snapshot_failed",
	})
}

// handleTabInboxReceipt answers GET /tabs/<id>/inbox/receipt (tl2515).
func (g *Gateway) handleTabInboxReceipt(w http.ResponseWriter, r *http.Request, tabID string) {
	if g.tabBridge == nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{
			"error": "desktop tab bridge is not wired",
		})
		return
	}
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	if key == "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{
			"error": "the key query parameter is required",
			"code":  "missing_key",
		})
		return
	}
	resp := g.tabBridge.TabInboxReceipt(tabID, key, strings.TrimSpace(r.URL.Query().Get("session")))
	writeTabBridgeResponse(w, resp, http.StatusConflict, map[string]any{
		"error": "receipt lookup failed",
		"code":  "receipt_unconfirmed",
	})
}

type TabPromptOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// TabPromptQuestion is one structured question of a pending ask. Options empty
// = free-text question; Multi false = exactly one selection; AllowText is a
// constant true key (the desktop card's custom-answer arm).
type TabPromptQuestion struct {
	ID        string            `json:"id"`
	Header    string            `json:"header,omitempty"`
	Prompt    string            `json:"prompt,omitempty"`
	Options   []TabPromptOption `json:"options,omitempty"`
	Multi     bool              `json:"multi"`
	AllowText bool              `json:"allowText"`
}

// TabPromptEntry is one pending request in the snapshot. DetailAvailable false
// = status-only entry (no detail accessor for the kind, or the read failed) —
// 无详情的类型只显示状态.
type TabPromptEntry struct {
	RequestID string `json:"requestId"`
	Kind      string `json:"kind"` // ask | approval | plan | recovery | mcp
	// ApprovalKind is the approval-side sub-kind when known
	// (tool | plan | recovery | write_access).
	ApprovalKind string `json:"approvalKind,omitempty"`
	TurnID       string `json:"turnId,omitempty"`
	Status       string `json:"status"` // "pending"
	// DetailAvailable false = Tool/Subject/Questions absent. Otherwise they
	// are the approval summary lines / the ask's live question list.
	DetailAvailable bool                `json:"detailAvailable"`
	Tool            string              `json:"tool,omitempty"`
	Subject         string              `json:"subject,omitempty"`
	Questions       []TabPromptQuestion `json:"questions,omitempty"`
	AskTimer        *TabPromptAskTimer  `json:"askTimer,omitempty"`
}

// TabPromptAskTimer is the controller's optional, read-only current timer
// state for one pending ask. Paused timers omit RemainingMs.
type TabPromptAskTimer struct {
	State       string `json:"state"`
	RemainingMs int64  `json:"remainingMs,omitempty"`
	Revision    uint64 `json:"revision"`
}

// Snapshot status values (TabPromptsSnapshot.Status).
const (
	TabPromptStatusComplete = "complete"
	TabPromptStatusPartial  = "partial"
)

// TabPromptsSnapshot is the GET /tabs/<id>/prompts body. Status "complete" =
// every pending request listed with full detail where an accessor exists;
// "partial" = some entries status-only (Note says which) — the pending SET is
// still the complete atomic identity scan, so partial must NOT read as "the
// rest is empty". TurnEventSeq is the capture-point event sequence, the
// new/old basis against /tabs/events. Interleaving contract (normative):
// subscribe to /tabs/events FIRST, then read this snapshot, then apply stream
// frames in arrival order — a frame resolving/closing a request supersedes its
// snapshot row, a frame introducing an absent request is new; the snapshot is
// never authoritative over a later frame.
type TabPromptsSnapshot struct {
	TabID        string           `json:"tabId"`
	BindVersion  string           `json:"bindVersion"`
	SessionPath  string           `json:"sessionPath"`
	Status       string           `json:"status"` // "complete" | "partial"
	Requests     []TabPromptEntry `json:"requests"`
	TurnEventSeq uint64           `json:"turnEventSeq"`
	Note         string           `json:"note,omitempty"`
}

// TabPromptDetailResponse is the GET /tabs/<id>/prompts/<requestId> body.
// State "pending" mirrors the snapshot entry; "resolved" is the authoritative
// final from the decision ledger (Outcome is the receipt vocabulary, Decision
// the client-facing face, Answers the adopted selections); "resolved_unknown"
// = tombstoned but content gone; "unknown" = not pending and no record
// (cancelled / timed out / ended / restart / never existed) — cannot confirm,
// never a guess.
type TabPromptDetailResponse struct {
	TabID       string `json:"tabId"`
	BindVersion string `json:"bindVersion"`
	SessionPath string `json:"sessionPath"`
	RequestID   string `json:"requestId"`
	State       string `json:"state"`
	Kind        string `json:"kind,omitempty"`
	TurnID      string `json:"turnId,omitempty"`
	// Pending arm detail (same shape as snapshot entries).
	DetailAvailable bool                `json:"detailAvailable"`
	Tool            string              `json:"tool,omitempty"`
	Subject         string              `json:"subject,omitempty"`
	ApprovalKind    string              `json:"approvalKind,omitempty"`
	Questions       []TabPromptQuestion `json:"questions,omitempty"`
	AskTimer        *TabPromptAskTimer  `json:"askTimer,omitempty"`
	// Resolved arm (see State doc); DecidedAtUnix stamps the decision.
	Outcome       string           `json:"outcome,omitempty"`
	Decision      string           `json:"decision,omitempty"`
	Answers       []map[string]any `json:"answers,omitempty"`
	DecidedAtUnix int64            `json:"decidedAtUnix,omitempty"`
	// Note carries context on partial/unknown states; never set on a
	// state-bearing success that needs no explanation.
	Note string `json:"note,omitempty"`
}

// handleTabPrompts answers GET /tabs/<id>/prompts.
func (g *Gateway) handleTabPrompts(w http.ResponseWriter, _ *http.Request, tabID string) {
	if g.tabBridge == nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{
			"error": "desktop tab bridge is not wired",
		})
		return
	}
	resp := g.tabBridge.TabPrompts(strings.TrimSpace(tabID))
	writeTabBridgeResponse(w, resp, http.StatusServiceUnavailable, map[string]any{
		"error": "prompt snapshot failed",
		"code":  "prompts_failed",
	})
}

// handleTabPromptDetail answers GET /tabs/<id>/prompts/<requestId>.
func (g *Gateway) handleTabPromptDetail(w http.ResponseWriter, r *http.Request, tabID, requestID string) {
	if g.tabBridge == nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{
			"error": "desktop tab bridge is not wired",
		})
		return
	}
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		writeJSONStatus(w, http.StatusNotFound, map[string]string{
			"error": "request route must be /tabs/<id>/prompts/<requestId>",
			"code":  "tab_not_found",
		})
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": "invalid prompt query", "code": "invalid_query"})
		return
	}
	tabID = strings.TrimSpace(tabID)
	resp := g.tabBridge.TabPromptDetail(tabID, requestID)
	// Check the actual returned row, including a final recorded on an earlier
	// turn. Never borrow the foreground turn or a second /tabs read.
	if resp.Code == "" && (query.Has("expectedBindVersion") || query.Has("expectedSessionPath") || query.Has("expectedTurnId")) {
		row, ok := resp.Payload.(TabPromptDetailResponse)
		if !ok || row.TabID != tabID || row.RequestID != requestID ||
			!matchesPromptQuery(query, "expectedBindVersion", row.BindVersion) ||
			!matchesPromptQuery(query, "expectedSessionPath", row.SessionPath) {
			resp = TabBridgeResponse{Status: http.StatusConflict, Code: "bind_conflict", Message: "prompt binding changed"}
		} else if query.Has("expectedTurnId") && (row.TurnID == "" || !matchesPromptQuery(query, "expectedTurnId", row.TurnID)) {
			resp = TabBridgeResponse{Status: http.StatusConflict, Code: "turn_changed", Message: "cannot confirm the original prompt turn"}
		}
	}
	writeTabBridgeResponse(w, resp, http.StatusServiceUnavailable, map[string]any{
		"error": "prompt reconcile failed",
		"code":  "prompts_failed",
	})
}

func matchesPromptQuery(query url.Values, key, actual string) bool {
	values, present := query[key]
	return !present || len(values) == 1 && values[0] == actual
}
