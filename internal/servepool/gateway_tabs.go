package servepool

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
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
	ProjectID     string `json:"projectId,omitempty"`
	WorkspaceRoot string `json:"workspaceRoot,omitempty"`
	Scope         string `json:"scope,omitempty"` // "project" | "global"
	TopicID       string `json:"topicId,omitempty"`
	// SessionName is the transcript base name (path minus dir and .jsonl) —
	// the same name serve's /sessions rows carry, so GC can join tab rows
	// with full-session browsing rows.
	SessionName string `json:"sessionName,omitempty"`
	SessionPath string `json:"sessionPath,omitempty"`
	// BindVersion (tl2514) is the verifiable binding target for operations on
	// this tab: "<writer instance>#<generation>". The instance component is
	// the desktop process's unique writer id (a desktop restart reversions
	// every tab), the generation component is the tab's SessionGeneration
	// (bumped on every same-tab session rotation: clear/new/rebind/reopen of
	// the same path). A client echoes it back as expectedBindVersion on
	// close/cancel; a mismatch answers 409 bind_conflict with zero side
	// effects. Opaque to clients — store and echo, never parse.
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
	var req TabOpenRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{
			"error": "invalid JSON body",
			"code":  "invalid_body",
		})
		return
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
