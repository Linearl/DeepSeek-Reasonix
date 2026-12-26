package servepool

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/organization"
	"reasonix/internal/serve"
)

// Gateway is the single-entry HTTP surface in front of the serve pool.
// Remote clients (GrandCouncil, Reasonix-web) talk to exactly one endpoint;
// /p/<project-id>/* requests are lazily spawned and reverse-proxied to the
// project's 127.0.0.1 serve. All endpoints require the gateway bearer token.
type Gateway struct {
	mgr   *Manager
	token string
	// proxyMu guards proxy: handleProxy runs one goroutine per request, and a
	// concurrent map read/write is a fatal runtime error no recover can catch
	// (task 746 — virtuals on the same struct carry virtualMu; proxy was the
	// unguarded leftover).
	proxyMu sync.Mutex
	// proxy caches one ReverseProxy per project id, tagged with the port it
	// targets. The target host is baked into the proxy at build time, so an
	// entry whose port no longer matches the manager's current port (idle
	// reclaim / crash respawn rebind a fresh 127.0.0.1:0 port) would 502
	// forever against the dead port; proxyFor replaces such an entry on sight
	// (task 746 — 4a878a447 fixed the manager-side half, this is the gateway
	// half).
	proxy map[string]*proxyEntry
	// virtualSources carries the full inline contract (sessions + history +
	// resume state) for virtual projects.
	virtualMu  sync.Mutex
	virtuals   map[string]*VirtualSource
	virtualCur map[string]string // virtual id -> current session path (resume)
	// takeoverGate intercepts POST /p/<id>/takeover-session before it reaches
	// the project serve (task 249). The desktop installs a prompt-backed gate;
	// nil keeps the historical pass-through.
	takeoverGate TakeoverGateFunc
	// inboxGate intercepts POST /p/<id>/inbox/items carrying a session
	// selector (task 539): a desktop-held session's guided messages route
	// into the holding tab's controller. nil keeps the plain forward.
	inboxGate InboxGateFunc
	// tabBridge carries the tl2222 desktop-tab endpoints (GET /tabs,
	// POST /tabs/open, GET /tabs/events, POST /tabs/<id>/<action>). The
	// gateway runs inside the desktop process, so these answer inline from
	// the app's own tab state. nil keeps every route at a definite 503 —
	// the endpoint-exists-but-not-wired signal, never a silent 404.
	tabBridge TabBridge
	// busMCP/busEvents carry the task-bus surface mounted via SetBus
	// (tl 1182): the busmcp streamable-HTTP handler and the /bus/events
	// hook receiver. Both authenticate every request with per-role bearer
	// tokens inside the handlers, so the gateway bearer check does not
	// apply to them; nil keeps both paths unmounted (they then fall
	// through the normal gateway auth and answer 404 like any unknown
	// route — fail-closed, see ServeHTTP).
	busMCP    http.Handler
	busEvents http.Handler
}

// proxyEntry is one cached reverse proxy tagged with the serve port it
// targets; a mismatch against the manager's current port invalidates it.
type proxyEntry struct {
	port  int
	proxy *httputil.ReverseProxy
}

// VirtualSource is the inline handler bundle for a virtual project.
type VirtualSource struct {
	// Sessions builds the /sessions list. An error (or a nil list without an
	// error — tl2212) is answered as a 503 with the message, never as a silent
	// empty success: remote clients must be able to tell "no sessions yet"
	// from "the source cannot see the data".
	Sessions func() ([]SessionEntry, error)
	// History renders one saved transcript as the /history payload.
	History func(path string) (any, error)
	// AllowedDir is the only directory resume/history may read from (the
	// virtual scope's session dir). Required; resume/history reject any
	// path outside it.
	AllowedDir string
	// AllowedDirsFn (tl2323) optionally supplies the LIVE set of extra
	// directories resume/history may read from, evaluated per request — the
	// desktop registers the per-project session dirs of the projects registry
	// here, because GC 代理模式 resumes real-project sessions through the
	// virtual "global" endpoint (SessionDetailViewModel.loadProxyHistory
	// hardcodes projectId="global") and a single AllowedDir rejects them with
	// 403 "path outside virtual scope" (desktop.log 20261218 00:08:10). The
	// read surface stays desktop-managed session dirs — the same dirs the
	// per-project proxied endpoints expose to the same bearer-authed caller —
	// and Dir(path) must still equal one of the set exactly (subdirs and
	// traversal stay rejected). nil → AllowedDir alone (legacy sources
	// unchanged).
	AllowedDirsFn func() []string
	// Status renders the /status view (tl2244 session-detail expansion).
	// nil → the gateway serves a lightweight default view (running=false,
	// virtual marker, the bound session if one was resumed); a hook error is
	// a 503 with the message (tl2212 semantics: definite failure, never a
	// silent empty success).
	Status func() (map[string]any, error)
	// Context returns the (used, window) token gauge for /context (tl2244).
	// nil → {"used":0,"window":0}, the wire shape the real serve uses for
	// "no data yet" — remote clients hide the gauge on a zero window
	// (Controller.ContextSnapshot comment semantics), so a zero pair is a
	// safe no-reading, not a misleading 0% fill.
	Context func() (map[string]int, error)
	// Events opens the per-connection SSE event channel for /events (tl2244).
	// It returns the encoded-event byte channel (one JSON value per event,
	// same shape serve's broadcaster Subscribe feeds), an unsubscribe func the
	// gateway calls when the stream ends, and an error (answered as a 503
	// before any SSE header is written). nil → the gateway serves a
	// keepalive-only stream: the SSE contract (": connected", ": ping",
	// frame discipline) holds with no events flowing, so remote session
	// detail pages connect instead of retrying against a 501; a real event
	// pump is desktop-side wiring (tl2221 同域) and lands by registering this
	// hook — no gateway change.
	Events func(ctx context.Context) (<-chan []byte, func(), error)
	// Todos (tl2474/tl2475 Q6) serves GET /todos with serve's wire shape
	// ([]{content,status,activeForm,level}); nil → 501 "no todos source"
	// degrade so GC renders virtual and real identically.
	Todos func() ([]map[string]any, error)
}

// NewGateway builds the gateway handler. token must be a non-empty secret
// (desktop-generated and shown in settings; clients configure it once).
func NewGateway(mgr *Manager, token string) *Gateway {
	if strings.TrimSpace(token) == "" {
		token = newToken()
	}
	return &Gateway{
		mgr:        mgr,
		token:      token,
		proxy:      map[string]*proxyEntry{},
		virtuals:   map[string]*VirtualSource{},
		virtualCur: map[string]string{},
	}
}

// SetVirtualSource registers the full inline contract for a virtual project.
func (g *Gateway) SetVirtualSource(id string, src VirtualSource) {
	g.virtualMu.Lock()
	defer g.virtualMu.Unlock()
	g.virtuals[id] = &src
}

// SetBus mounts the task-bus surface on the gateway (tl 1182): mcpHandler
// is the busmcp streamable-HTTP endpoint served at /mcp (POST for JSON-RPC,
// GET for the optional SSE stream, DELETE for session end), eventsHandler
// the hook receiver at /bus/events. Port convergence: with the bus mounted,
// 18789 is the single external entry for MCP clients and the standalone
// serve's 8787 becomes an internal/local detail.
//
// Authentication is deliberately split: these two paths are answered
// WITHOUT the gateway bearer check because the bus handlers authenticate
// every request themselves with per-role bearer tokens (fail-closed on an
// unknown token) — byte-for-byte the standalone serve's posture, where the
// auth gate exempts exactly /mcp and /bus/events for the same reason. A
// gateway token is and remains meaningless on the bus paths, and every
// other gateway path keeps the strict bearer check, so the gateway-token
// semantics are not weakened by the mount. Call before serving traffic;
// nil handlers keep the paths unmounted.
func (g *Gateway) SetBus(mcpHandler, eventsHandler http.Handler) {
	g.busMCP = mcpHandler
	g.busEvents = eventsHandler
}

// TakeoverGateRequest is one intercepted remote takeover call (task 249).
// ProjectRoot lets the gate resolve the session name against the right
// project's session directory. Force marks the remote forced takeover
// (task 539: GC's double-gated force button — the desktop skips its prompt,
// cancels the running turn and yields).
type TakeoverGateRequest struct {
	ProjectID   string
	ProjectRoot string
	SessionName string
	From        string
	Force       bool
}

// TakeoverGateFunc decides whether a remote takeover request may proceed to
// the project serve. allow=false answers the client with denyStatus and
// denyMessage without contacting the serve. The desktop installs a
// prompt-backed gate (task 249: an API-direct takeover that found no
// desktop-held lease used to acquire silently with a 204 and no desktop
// feedback — the marker-watcher popup only fires on a lease conflict, and
// the pooled serve subprocess has no write-authority hook). nil keeps the
// historical pass-through for headless/test hosts.
type TakeoverGateFunc func(req TakeoverGateRequest) (allow bool, denyStatus int, denyMessage string)

// SetTakeoverGate installs the gate. Call before serving traffic.
func (g *Gateway) SetTakeoverGate(fn TakeoverGateFunc) {
	g.takeoverGate = fn
}

// virtualSource returns the registered source for a virtual id.
func (g *Gateway) virtualSource(id string) *VirtualSource {
	g.virtualMu.Lock()
	defer g.virtualMu.Unlock()
	return g.virtuals[id]
}

// virtualAllowedDirs resolves the directory set a virtual request may read
// session files from (tl2323): the source's AllowedDir plus whatever
// AllowedDirsFn supplies (the desktop's per-project session dirs, re-resolved
// per request because the projects registry changes at runtime). Paths are
// slash-normalized and cleaned so membership checks below are exact.
// AllowedDirsFn is called WITHOUT virtualMu held — the desktop hook reads the
// projects registry under its own locks, and virtualResumeTarget separately
// takes virtualMu for virtualCur, so a hook that touched gateway state could
// not deadlock the gateway.
func (g *Gateway) virtualAllowedDirs(src *VirtualSource) []string {
	dirs := make([]string, 0, 4)
	if d := strings.TrimSpace(src.AllowedDir); d != "" {
		dirs = append(dirs, filepath.ToSlash(filepath.Clean(d)))
	}
	if src.AllowedDirsFn != nil {
		for _, d := range src.AllowedDirsFn() {
			if d = strings.TrimSpace(d); d != "" {
				dirs = append(dirs, filepath.ToSlash(filepath.Clean(d)))
			}
		}
	}
	return dirs
}

// virtualResumeTarget resolves the session path a virtual request should
// read: the ?session= query when present, otherwise the path a previous
// resume bound. The result is validated against the source's allowed dir set
// (tl2323: AllowedDir + AllowedDirsFn — GC 代理模式 resumes real-project
// sessions through the virtual "global" endpoint, so a single-dir gate
// 403'd every project-scope conversation; desktop.log 20261218 00:08:10).
// The guard's strength is unchanged: Dir(path) must equal one of the
// desktop-managed session dirs exactly (subdirs and traversal rejected).
func (g *Gateway) virtualResumeTarget(id, queryPath string, src *VirtualSource) (string, bool) {
	path := strings.TrimSpace(queryPath)
	if path == "" {
		g.virtualMu.Lock()
		path = g.virtualCur[id]
		g.virtualMu.Unlock()
	}
	if strings.TrimSpace(path) == "" {
		return "", false
	}
	cleaned := filepath.ToSlash(filepath.Clean(path))
	dir := filepath.ToSlash(filepath.Dir(cleaned))
	for _, allowed := range g.virtualAllowedDirs(src) {
		if strings.EqualFold(dir, allowed) {
			return filepath.FromSlash(path), true
		}
	}
	return "", false
}

// Token returns the gateway bearer token (for UI display / first setup).
func (g *Gateway) Token() string { return g.token }

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	rec := &loggingResponseWriter{ResponseWriter: w}
	// Task 415 (code-scanning reflected-xss): gateway responses are JSON or
	// plain text only, and the JSON encoder HTML-escapes reflected values
	// (path ids, error strings). nosniff at the edge additionally stops
	// browser content-type confusion from promoting any reflected value into
	// script context.
	rec.Header().Set("X-Content-Type-Options", "nosniff")
	defer func() {
		// Access log for the phone-connect/disconnect triage (2026-09-01
		// desktop deaths): every request records method, path, status,
		// duration, and remote address in the desktop rolling log.
		// tl2219: append device-id (X-Reasonix-Device-Id, GC sends this on
		// every request) when present so same-IP GC-vs-browser traffic is
		// distinguishable; on 5xx also append the JSON "error" field from the
		// buffered response body so the 503 reason ("project serve not ready",
		// spawn failure text) is visible without guessing.
		device := strings.TrimSpace(r.Header.Get(deviceIDHeader))
		extra := ""
		if device != "" {
			extra += " device=" + device
		}
		if rec.status >= 500 {
			if errMsg := extractErrorField(rec.bodySnapshot()); errMsg != "" {
				extra += " error=" + strconv.Quote(errMsg)
			}
		}
		log.Printf("[gateway] %s %s -> %d in %s remote=%s%s", r.Method, r.URL.Path, rec.status, time.Since(start).Round(time.Millisecond), r.RemoteAddr, extra)
	}()
	// tl 1182: exact-match bus paths split BEFORE the gateway bearer check.
	// The mounted bus authenticates with per-role tokens inside its handlers
	// (fail-closed), so routing them through authorized() would 401 every
	// MCP client — the exact failure handleProxy's Authorization overwrite
	// has on /p/<id>/mcp. Unmounted gateways never enter this branch: the
	// paths then fall through the normal gateway auth (401 without a
	// gateway token) and answer 404 with one, so an absent bus can never
	// open an unauthenticated route. Exact matching keeps the exemption as
	// narrow as the mount, mirroring serve's busPublicPaths.
	if g.busMCP != nil && (r.URL.Path == "/mcp" || r.URL.Path == "/bus/events") {
		if r.URL.Path == "/mcp" {
			g.busMCP.ServeHTTP(rec, r)
		} else {
			g.busEvents.ServeHTTP(rec, r)
		}
		return
	}
	if !g.authorized(r) {
		http.Error(rec, "unauthorized", http.StatusUnauthorized)
		return
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/status":
		g.handleStatus(rec, r)
	case r.Method == http.MethodGet && r.URL.Path == "/manifest":
		g.handleManifest(rec, r)
	case r.Method == http.MethodPost && r.URL.Path == "/projects/open":
		g.handleOpen(rec, r)
	case r.Method == http.MethodGet && r.URL.Path == "/events":
		// tl2220: gateway-root /events has no event stream of its own — only
		// per-project streams (/p/<id>/events) exist. A bare 404 told remote
		// clients nothing about WHY the stream is missing, so old GC clients
		// treated it like a transient failure and retried on a fixed 3s loop
		// (desktop.log 2026-12-13 23:55:46/47/49 three-in-a-row). Answer 501
		// with an explicit JSON semantic body so the client can tell "this
		// route will never stream here" apart from "try again later" and stop
		// hammering — the 501+message is the contract, not a stopgap.
		writeJSONStatus(rec, http.StatusNotImplemented, map[string]string{
			"error": "gateway root has no event stream; use /p/<id>/events",
		})
	case strings.HasPrefix(r.URL.Path, "/p/"):
		g.handleProxy(rec, r)
	// tl2222 desktop-proxy stage 2: root-level desktop-tab endpoints. All
	// behind the bearer check above, like every other gateway path.
	case r.Method == http.MethodGet && r.URL.Path == "/tabs":
		g.handleTabsList(rec, r)
	case r.Method == http.MethodPost && r.URL.Path == "/tabs/open":
		g.handleTabsOpen(rec, r)
	case r.Method == http.MethodGet && r.URL.Path == "/tabs/events":
		g.handleTabsEvents(rec, r)
	// tl2515 targeted-delivery routes: the exact /inbox suffixes match BEFORE
	// the generic action skeleton below, and both stay behind the bearer
	// check. The submit route never reaches the proxy path — there is no /p/
	// component to forward, so a desktop rejection is final (no project-serve
	// fallthrough).
	case r.Method == http.MethodPost && isTabRouteSuffix(r.URL.Path, "inbox"):
		g.handleTabInboxSubmit(rec, r, strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/tabs/"), "/inbox"))
	case r.Method == http.MethodGet && isTabRouteSuffix(r.URL.Path, "inbox/receipt"):
		g.handleTabInboxReceipt(rec, r, strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/tabs/"), "/inbox/receipt"))
	// tl2516: GET /tabs/<id>/prompts snapshot; after the exact /tabs and
	// /tabs/events matches so neither is shadowed.
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/tabs/") && strings.HasSuffix(r.URL.Path, "/prompts"):
		g.handleTabPrompts(rec, r, strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/tabs/"), "/prompts"))
	// tl2516: GET /tabs/<id>/prompts/<requestId> — one request's reconcile view.
	case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/tabs/") && strings.Contains(r.URL.Path, "/prompts/"):
		rest := r.URL.Path[strings.Index(r.URL.Path, "/tabs/")+len("/tabs/"):]
		head, tail, ok := strings.Cut(rest, "/prompts/")
		if !ok || strings.TrimSpace(tail) == "" || strings.Contains(tail, "/") {
			writeJSONStatus(rec, http.StatusNotFound, map[string]string{
				"error": "request route must be /tabs/<id>/prompts/<requestId>",
				"code":  "tab_not_found",
			})
			return
		}
		g.handleTabPromptDetail(rec, r, head, tail)
	case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/tabs/"):
		// POST /tabs/<id>/<action> — the extensible action skeleton
		// (close/cancel today; later approve/answer/plan-confirm register
		// one entry each on the desktop side with no gateway change).
		rest := strings.TrimPrefix(r.URL.Path, "/tabs/")
		tabID, action, ok := strings.Cut(rest, "/")
		if !ok {
			writeJSONStatus(rec, http.StatusNotFound, map[string]string{
				"error": "tab route must be /tabs/<id>/<action>",
				"code":  "tab_not_found",
			})
			return
		}
		g.handleTabAction(rec, r, tabID, action)
	default:
		http.NotFound(rec, r)
	}
}

// loggingResponseWriter captures the status code and buffers the response
// body for the gateway access log. The buffer is bounded (64 KiB) and only
// consulted on 5xx responses to extract the JSON "error" field — it is not
// a general response-body logger. tl2219: 503 bodies ("project serve not
// ready"/spawn error text) must land in the access log so remote-client
// triage does not have to guess at the failure reason.
type loggingResponseWriter struct {
	http.ResponseWriter
	status int
	// bodyBuf accumulates Write() output (capped at accessLogBodyMax) so the
	// deferred access log can parse out an error message on 5xx. It is written
	// to the wrapped writer in full — this is a sidecar, not a filter.
	bodyBuf bytes.Buffer
}

// accessLogBodyMax caps how much of a 5xx response body is buffered for
// error-field extraction. 503 JSON error bodies here are one-line messages;
// anything larger is truncated before parsing (see extractErrorField).
const accessLogBodyMax = 64 << 10

func (w *loggingResponseWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *loggingResponseWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if w.bodyBuf.Len() < accessLogBodyMax {
		room := accessLogBodyMax - w.bodyBuf.Len()
		if len(p) <= room {
			w.bodyBuf.Write(p)
		} else {
			w.bodyBuf.Write(p[:room])
		}
	}
	return w.ResponseWriter.Write(p)
}

// bodySnapshot returns the buffered response body (up to accessLogBodyMax).
// Safe to call after the handler completes; the buffer is only written by the
// single request goroutine that owns this ResponseWriter.
func (w *loggingResponseWriter) bodySnapshot() string {
	return w.bodyBuf.String()
}

// Flush forwards to the wrapped writer when it supports flushing. The MCP
// streamable transport (mounted at /mcp, tl 1182) answers with SSE and
// type-asserts http.Flusher on the handler's writer — without this proxy
// the assertion fails against the logging wrapper and the client's
// standalone SSE channel never completes its handshake, wedging session
// close.
func (w *loggingResponseWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// handleStatus makes the gateway handshake-compatible with single-serve
// clients (GrandCouncil's ConnectionTester probes GET /status and expects a
// JSON body containing "label" or "plan"). It only answers after the gateway
// Bearer auth, so it doubles as a liveness probe for remote clients.
func (g *Gateway) handleStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, map[string]any{
		"label":   "serve pool gateway",
		"gateway": true,
		"plan":    false,
	})
}

func (g *Gateway) authorized(r *http.Request) bool {
	// Accept both bearer-header and ?token= query auth, mirroring the
	// single-serve auth (serve/auth.go reads r.URL.Query().Get("token")).
	// GrandCouncil's HttpClientFactory injects ?token= (not a bearer header),
	// so the gateway must honor it or remote clients get HTTP 401.
	given := ""
	if auth := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(auth, "Bearer ") {
		given = strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
	}
	if given == "" {
		given = strings.TrimSpace(r.URL.Query().Get("token"))
	}
	if given == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(given), []byte(g.token)) == 1
}

func (g *Gateway) handleManifest(w http.ResponseWriter, _ *http.Request) {
	projects := g.mgr.Projects()
	// 20261214: resolve the shared organization roster into root → project-group
	// title so remote clients see the same grouping the desktop sidebar does.
	// (ManagerConfig.ProjectGroups is populated at construction and does not
	// track later edits; organization.LoadFile() is the live source of truth.)
	groupByRoot := loadProjectGroupTitles()
	for i := range projects {
		if title, ok := groupByRoot[projects[i].Root]; ok {
			projects[i].Group = title
		}
	}
	writeJSON(w, projects)
}

// loadProjectGroupTitles resolves the shared organization roster into a
// project-root → project-group-title map (organization.ProjectGroup.Title).
// Falls back to empty when the roster is missing or unreadable.
func loadProjectGroupTitles() map[string]string {
	out := map[string]string{}
	f := organization.LoadFileCached()
	// Project.ProjectGroup references ProjectGroup.ID; resolve ID → Title.
	titleByGroupID := map[string]string{}
	for _, g := range f.ProjectGroups {
		titleByGroupID[g.ID] = g.Title
	}
	for _, p := range f.Projects {
		if p.ProjectGroup == "" {
			continue
		}
		if title, known := titleByGroupID[p.ProjectGroup]; known {
			out[p.Root] = title
		} else {
			// Defensive: treat a dangling reference as the raw id (still a
			// stable grouping key) rather than silently dropping it.
			out[p.Root] = p.ProjectGroup
		}
	}
	return out
}

func (g *Gateway) handleOpen(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.ID) == "" {
		http.Error(w, `missing "id"`, http.StatusBadRequest)
		return
	}
	if err := g.mgr.Open(strings.TrimSpace(body.ID)); err != nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, map[string]string{"status": "running"})
}

// handleProxy routes /p/<id>/<rest> to the project's serve, lazily spawning
// it on first use, stripping the /p/<id> prefix before forwarding. Virtual
// projects (manifest-only, no serve process) are served inline instead:
// /sessions comes from the registered sessions source; other paths answer
// 501 until inline handlers exist for them.
func (g *Gateway) handleProxy(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/p/")
	id, tail, ok := strings.Cut(rest, "/")
	if !ok {
		http.Error(w, "project route must be /p/<id>/...", http.StatusBadRequest)
		return
	}
	id = strings.TrimSpace(id)
	if g.mgr.IsVirtual(id) {
		g.handleVirtual(w, r, id, tail)
		return
	}
	// Task 249: gate explicit remote takeovers BEFORE lazily spawning or
	// proxying — a denied takeover must not spawn a serve, and an allowed one
	// carries the desktop user's verdict (the tab lease is already yielded),
	// so the serve-side acquire succeeds cleanly instead of racing the
	// marker-yield protocol a second time.
	if r.Method == http.MethodPost && tail == "takeover-session" && g.takeoverGate != nil {
		if !g.gateTakeover(w, r, id) {
			return
		}
	}
	// Task 539: route guided messages for desktop-held sessions into the
	// holding tab (the serve would only answer with the fence 409).
	if r.Method == http.MethodPost && tail == "inbox/items" && g.inboxGate != nil {
		if g.gateInbox(w, r, id) {
			return
		}
	}
	if err := g.mgr.Open(id); err != nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return
	}
	g.forwardToServe(w, r, id, tail)
}

// forwardToServe lazily-opened forwarding, shared by handleProxy and the
// virtual-scope attachment forward (tl2474 P1): Touch, validate the port,
// pick the reverse proxy, rewrite the incoming request onto the serve's
// "/<tail>" route, and forward with per-project auth. One block, two callers,
// so the lazy-spawn, port-validation and auth semantics cannot drift between
// the real-project proxy path and the virtual forwards. The auth dance: serves
// in token mode authenticate via the reasonix_token cookie or the ?token=
// query (checkToken) — they do not read Authorization headers, and the
// incoming request still carries the gateway's own ?token= which must not
// leak upstream (it would fail the serve's query check before the cookie path
// and yield 401). The response is always written here.
func (g *Gateway) forwardToServe(w http.ResponseWriter, r *http.Request, id, tail string) {
	g.mgr.Touch(id)
	port := g.mgr.Port(id)
	if port == 0 {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{"error": "project serve not ready"})
		return
	}
	proxy := g.proxyFor(id, port)
	// Rewrite the incoming request onto the target path (prefix stripped).
	out := r.Clone(r.Context())
	out.URL.Path = "/" + tail
	if out.URL.RawPath != "" {
		out.URL.RawPath = "/" + strings.TrimPrefix(out.URL.RawPath, "/p/"+id+"/")
	}
	if tok := g.mgr.Token(id); tok != "" {
		out.Header.Set("Cookie", "reasonix_token="+tok)
		out.Header.Set("Authorization", "Bearer "+tok)
	}
	if q := out.URL.Query(); q.Get("token") != "" {
		q.Del("token")
		out.URL.RawQuery = q.Encode()
	}
	proxy.ServeHTTP(w, out)
}

// handleVirtual serves a virtual project's requests inline from the gateway
// process (which for the desktop is the app itself, with direct access to
// session data): GET /sessions lists the scope, POST /resume binds the
// current session (body {"path"}), GET /history renders the bound (or
// ?session=) transcript, and — tl2244 session-detail expansion — GET /events
// streams SSE, GET /status serves the session view, GET /context serves the
// token gauge, POST /heartbeat answers the no-body 204. tl2264: POST
// /inbox/items routes through the same desktop inbox gate a real project's
// desktop-held session uses. tl2377: GET /models serves the model picker
// from the app config (the GC 代理模式 menu). tl2474: POST /attachments and
// GET /attachment forward to the pooled project serve that owns the bound
// session, so GC 代理模式 image upload/read-back work like a real project's.
// All file paths are confined to
// the source's AllowedDir; unknown routes answer 501 so clients degrade
// gracefully.
func (g *Gateway) handleVirtual(w http.ResponseWriter, r *http.Request, id, tail string) {
	src := g.virtualSource(id)
	if src == nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{
			"error": "no inline source registered for " + id,
		})
		return
	}
	switch {
	case r.Method == http.MethodGet && tail == "events":
		g.serveVirtualEvents(w, r, src)
	case r.Method == http.MethodGet && tail == "status":
		g.serveVirtualStatus(w, r, id, src)
	case r.Method == http.MethodGet && tail == "context":
		g.serveVirtualContext(w, src)
	case r.Method == http.MethodGet && tail == "todos":
		// tl2474/tl2475 Q6: todos for a virtual project; nil hook → 501
		// "no todos source" (the tl2220 degrade, now an intentional
		// reachable endpoint instead of the unhandled-route fallthrough).
		g.serveVirtualTodos(w, src)
	case r.Method == http.MethodPost && tail == "heartbeat":
		// tl2244: a virtual project has no lease concept — nothing to record,
		// nothing an (even malformed) body can corrupt. Drain the body so the
		// connection is reusable and answer the GC heartbeat contract: 204,
		// no response body (the "empty body family" the write side must never
		// parse as JSON — GC's client treats 204 as success and retries on
		// failure, harmless by construction).
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 1<<20))
		_ = r.Body.Close()
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodPost && tail == "inbox/items":
		// tl2264: remote sends into a virtual scope ride the same desktop
		// inbox gate as a real project's desktop-held session (task 539 /
		// tl2222 Source stamping) — the GC 联调卡点.
		g.handleVirtualInbox(w, r, id)
	case r.Method == http.MethodGet && tail == "sessions":
		// tl2212: an unregistered source or one that cannot provide data is a
		// definite error (501/503), not an empty 200 — the old silent-`[]`
		// answers made remote clients render "no conversations" while the
		// workspace data was fine but simply not wired in.
		fn := src.Sessions
		if fn == nil {
			writeJSONStatus(w, http.StatusNotImplemented, map[string]string{
				"error": "virtual project has no sessions source",
			})
			return
		}
		sessions, err := fn()
		if err != nil {
			writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
			return
		}
		if sessions == nil {
			writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{
				"error": "virtual sessions source returned no data",
			})
			return
		}
		writeJSON(w, sessions)
	case r.Method == http.MethodPost && tail == "resume":
		g.handleVirtualResume(w, r, id, src)
	case r.Method == http.MethodGet && tail == "history":
		g.serveVirtualHistory(w, r, id, src)
	case r.Method == http.MethodGet && tail == "models":
		// tl2377: GC 代理模式 pulls the model picker from the virtual scope.
		// The response is the SAME wire shape as a project-level serve's
		// /models — serve.BuildModelsView is the shared single implementation
		// (SSOT), so the two cannot drift. A virtual project has no
		// controller: the active/default context degrades to the app config's
		// DefaultModel, the label stays empty, and the controller-generation
		// ProviderCatalog merge segment is skipped (nil catalog — plugin
		// descriptors are controller state a virtual scope does not have).
		g.serveVirtualModels(w)
	case (r.Method == http.MethodPost && tail == "attachments") || (r.Method == http.MethodGet && tail == "attachment"):
		// tl2474 P1: GC 代理模式 uploads images against the virtual scope
		// (POST /p/<id>/attachments, ReasonixApi.kt baseUrl carries the
		// /p/<projectId>/ prefix) and reads them back (GET /attachment) — both
		// used to fall through to the unhandled-route 501 ("图片上传失败:
		// HTTP 501 Not Implemented") while a real project's same routes
		// proxied through fine. A virtual project has no serve of its own: the
		// forward targets the pooled project serve that owns the currently
		// bound session, so the saved @ref lands in the workspace the
		// session's later submit/inbox message resolves it against.
		g.forwardVirtualAttachment(w, r, id, tail, src)
	default:
		writeJSONStatus(w, http.StatusNotImplemented, map[string]string{
			"error": "virtual project supports GET /sessions, POST /resume, GET /history, GET /events, GET /status, GET /context, POST /heartbeat, POST /inbox/items, GET /models, POST /attachments, GET /attachment only",
		})
	}
}

// forwardVirtualAttachment routes the virtual scope's attachment upload
// (POST /p/<id>/attachments) and read-back (GET /p/<id>/attachment) to the
// pooled project serve that owns the bound session (tl2474 P1). The target
// resolution mirrors the /history path selector: ?session= when present
// (virtualResumeTarget, then the bare-name form virtualResolveSessionNameExact),
// otherwise the virtual foreground bound by POST /resume. A session whose
// directory no registered project's session dir owns — e.g. a global-scope
// session with no pooled backing — has no serve to forward to and answers the
// definite JSON 501 (tl2212 semantics), and an unbound foreground answers the
// same 400 "POST /resume first" contract as /history and /inbox/items.
func (g *Gateway) forwardVirtualAttachment(w http.ResponseWriter, r *http.Request, id, tail string, src *VirtualSource) {
	session := strings.TrimSpace(r.URL.Query().Get("session"))
	path, ok := g.virtualResumeTarget(id, session, src)
	if !ok && session != "" {
		// Same selector ladder as /history: the bare-name wire form GC sends
		// resolves against the allowed dir set, with the shared 409 on an
		// ambiguous name (tl2514).
		var ambiguous bool
		path, ambiguous, ok = g.virtualResolveSessionNameExact(session, src)
		if ambiguous {
			writeJSONStatus(w, http.StatusConflict, ambiguousSessionBody())
			return
		}
	}
	if !ok {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{
			"error": "no session bound (POST /resume first)",
		})
		return
	}
	dir := filepath.ToSlash(filepath.Dir(filepath.Clean(path)))
	projectID := ""
	for _, p := range g.mgr.Projects() {
		pd := config.ProjectSessionDir(p.Root)
		if pd == "" {
			continue
		}
		if strings.EqualFold(filepath.ToSlash(filepath.Clean(pd)), dir) {
			projectID = p.ID
			break
		}
	}
	if projectID == "" {
		writeJSONStatus(w, http.StatusNotImplemented, map[string]string{
			"error": "bound session is not backed by a pooled project serve; attachments have no forward target",
		})
		return
	}
	g.forwardToServe(w, r, projectID, tail)
}

// serveVirtualModels answers GET /p/<id>/models for a virtual project
// (tl2377): the project-level /models wire shape via the shared
// serve.BuildModelsView, with the controller-dependent context degraded to
// the app config's DefaultModel (see the switch case above for the exact
// degradation and why).
func (g *Gateway) serveVirtualModels(w http.ResponseWriter) {
	cfg, err := config.Load()
	if err != nil {
		writeJSONStatus(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, serve.BuildModelsView(cfg, cfg.DefaultModel, "", nil))
}

// handleVirtualInbox answers POST /p/<id>/inbox/items for a virtual project
// (tl2264): the item routes through the SAME desktop inbox gate a real
// project's desktop-held session uses (task 539, tl2222 Source stamping) —
// one delivery semantic, no second chain. The session selector comes from
// the query or the body, falling back to the virtual foreground (the session
// bound by POST /resume, virtualCur) exactly as a real selector-less request
// maps to the serve's foreground; the gate's answer is forwarded verbatim
// (202 + receipt on the happy path). When the gate declines — no desktop tab
// holds the session — the virtual form answers an honest coded 409 instead
// of forwarding: a virtual project has no serve process whose durable inbox
// could take the item, so a 202 would promise a delivery nothing will ever
// make.
func (g *Gateway) handleVirtualInbox(w http.ResponseWriter, r *http.Request, id string) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, gatewayInboxBodyLimit))
	_ = r.Body.Close()
	if err != nil {
		http.Error(w, "read inbox body: "+err.Error(), http.StatusBadRequest)
		return
	}
	var body struct {
		Session string `json:"session"`
		Intent  string `json:"intent"`
	}
	_ = json.Unmarshal(raw, &body)
	session := strings.TrimSpace(r.URL.Query().Get("session"))
	if session == "" {
		session = strings.TrimSpace(body.Session)
	}
	if session == "" {
		// Selector-less maps to the virtual foreground: the session bound by
		// POST /resume. Nothing bound = nothing to deliver into.
		g.virtualMu.Lock()
		bound := g.virtualCur[id]
		g.virtualMu.Unlock()
		if bound == "" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]string{
				"error": "no session bound (POST /resume first)",
				"code":  "no_session_bound",
			})
			return
		}
		session = strings.TrimSuffix(filepath.Base(bound), ".jsonl")
	}
	if g.inboxGate == nil {
		writeJSONStatus(w, http.StatusNotImplemented, map[string]string{
			"error": "virtual project has no inbox injector",
			"code":  "inbox_unavailable",
		})
		return
	}
	handled, status, contentType, payload := g.inboxGate(InboxGateRequest{
		ProjectID: id,
		// VirtualRoot, not Root: Root answers "" for virtuals (its consumers,
		// incl. the tabs bridge, branch on that), and the gate's session-dir
		// resolution wants the registered manifest root as its first candidate
		// exactly like a real project's gate request.
		ProjectRoot: g.mgr.VirtualRoot(id),
		SessionName: session,
		Intent:      body.Intent,
		Body:        raw,
		DeviceID:    strings.TrimSpace(r.Header.Get(deviceIDHeader)),
	})
	if !handled {
		// The next step names the remote capability that exists: GC opens
		// desktop tabs itself (tl2222 POST /tabs/open), so resending after
		// opening the tab is a real path, not a dead pointer.
		writeJSONStatus(w, http.StatusConflict, map[string]string{
			"error": "session not held by the desktop; open it as a desktop tab (POST /tabs/open), then resend",
			"code":  "session_not_held",
		})
		return
	}
	if status == 0 {
		status = http.StatusAccepted
	}
	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.WriteHeader(status)
	_, _ = w.Write(payload)
}

// virtualSSEKeepalive matches serve's sseKeepaliveInterval: quiet streams must
// emit traffic inside the 30-60s idle window common LAN/tunnel proxies close
// on, or the client reads silence as a dead connection.
const virtualSSEKeepalive = 15 * time.Second

// serveVirtualEvents streams the virtual project's SSE channel with the same
// wire contract as the real serve (internal/serve events_http.go): the
// text/event-stream header trio, a ": connected" comment first, "data: <json>"
// frames, and a ": ping" keepalive every 15s. The Events hook (nil on today's
// desktop wiring) supplies the event channel; without it the stream stays
// open with keepalives only — session detail pages connect instead of
// retrying against a 501, and a real pump lands later by registering the hook
// (tl2221 同域) with no gateway change. A hook error is answered as a 503
// JSON before any SSE header is written, so the client sees a definite
// failure rather than a stream that dies on connect.
func (g *Gateway) serveVirtualEvents(w http.ResponseWriter, r *http.Request, src *VirtualSource) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	var ch <-chan []byte
	unsubscribe := func() {}
	if src.Events != nil {
		var err error
		ch, unsubscribe, err = src.Events(r.Context())
		if err != nil {
			writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
			return
		}
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()
	keepalive := time.NewTicker(virtualSSEKeepalive)
	defer keepalive.Stop()
	defer unsubscribe()
	// A nil channel (no hook) never fires in select — exactly the wanted
	// keepalive-only behavior; the stream ends on client hangup or hook close.
	for {
		select {
		case data, open := <-ch:
			if !open {
				return
			}
			fmt.Fprintf(w, "data: %s\n\n", data)
			flusher.Flush()
		case <-keepalive.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

// serveVirtualStatus answers GET /p/<id>/status with the virtual view. The
// Status hook replaces the view wholesale when registered; the default view
// carries the fields the real serve's status carries for a virtual scope:
// no foreground controller exists, so running=false and the identity comes
// from the virtual id; a resumed session surfaces as sessionName/sessionPath
// (same field names as serve's status view) so remote clients can show what
// is bound.
func (g *Gateway) serveVirtualStatus(w http.ResponseWriter, r *http.Request, id string, src *VirtualSource) {
	if src.Status != nil {
		view, err := src.Status()
		if err != nil {
			writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, view)
		return
	}
	view := map[string]any{
		"label":   "virtual project (" + id + ")",
		"gateway": true,
		"virtual": true,
		"running": false,
		"plan":    false,
	}
	g.virtualMu.Lock()
	bound := g.virtualCur[id]
	g.virtualMu.Unlock()
	if bound != "" {
		view["sessionName"] = strings.TrimSuffix(filepath.Base(bound), ".jsonl")
		view["sessionPath"] = bound
	}
	writeJSON(w, view)
}

// serveVirtualContext answers GET /p/<id>/context with {"used","window"} in
// the real serve's shape. The Context hook supplies real numbers when wired;
// the default is the zero pair — the wire shape serve uses for "no data yet",
// which remote clients render by hiding the gauge (a zero window divides no
// progress bar), never as a misleading "0% of a 0 window".
func (g *Gateway) serveVirtualContext(w http.ResponseWriter, src *VirtualSource) {
	if src.Context != nil {
		gauge, err := src.Context()
		if err != nil {
			writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, gauge)
		return
	}
	writeJSON(w, map[string]int{"used": 0, "window": 0})
}

// serveVirtualTodos answers GET /p/<id>/todos for a virtual project
// (tl2474/tl2475 Q6): the same wire shape as serve's todos handler
// ([]{content,status,activeForm,level}). nil hook → 501 (the tl2220
// degrade-gracefully contract) so remote clients render a "version
// unsupported" fallback rather than an unhandled-route 501.
func (g *Gateway) serveVirtualTodos(w http.ResponseWriter, src *VirtualSource) {
	if src.Todos == nil {
		writeJSONStatus(w, http.StatusNotImplemented, map[string]string{
			"error": "virtual project has no todos source",
		})
		return
	}
	todos, err := src.Todos()
	if err != nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return
	}
	if todos == nil {
		todos = []map[string]any{}
	}
	writeJSON(w, todos)
}

// gateTakeover runs the takeover gate for POST /p/<id>/takeover-session. The
// body is small JSON ({"name","from"}); it is buffered and re-exposed so the
// proxy forward below is unchanged. Returns false when the response has
// already been written (gate denial or unreadable body).
func (g *Gateway) gateTakeover(w http.ResponseWriter, r *http.Request, id string) bool {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	_ = r.Body.Close()
	if err != nil {
		http.Error(w, "read takeover body: "+err.Error(), http.StatusBadRequest)
		return false
	}
	var body struct {
		Name  string `json:"name"`
		From  string `json:"from"`
		Force bool   `json:"force"`
	}
	// Best effort: the gate decides on whatever parsed; a malformed name
	// falls through to the serve's own validation (404/400).
	_ = json.Unmarshal(raw, &body)
	allow, status, message := g.takeoverGate(TakeoverGateRequest{
		ProjectID:   id,
		ProjectRoot: g.mgr.Root(id),
		SessionName: strings.TrimSpace(body.Name),
		From:        strings.TrimSpace(body.From),
		Force:       body.Force,
	})
	if !allow {
		if status == 0 {
			status = http.StatusConflict
		}
		if message == "" {
			message = "takeover denied by the desktop"
		}
		http.Error(w, message, status)
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	return true
}

// gatewayInboxBodyLimit caps a POST /p/<id>/inbox/items body read at the
// gateway, for the real-project gate path (gateInbox) and the virtual inline
// path (handleVirtualInbox) alike — one limit, two consumers.
const gatewayInboxBodyLimit = 8 << 20

// gateInbox runs the inbox gate for POST /p/<id>/inbox/items. Returns true
// when the response has already been written by the gate. A request without
// a session selector (query or body) forwards untouched — the serve inbox is
// foreground-scoped by design.
func (g *Gateway) gateInbox(w http.ResponseWriter, r *http.Request, id string) bool {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, gatewayInboxBodyLimit))
	_ = r.Body.Close()
	if err != nil {
		http.Error(w, "read inbox body: "+err.Error(), http.StatusBadRequest)
		return true
	}
	var body struct {
		Session string `json:"session"`
		Intent  string `json:"intent"`
	}
	_ = json.Unmarshal(raw, &body)
	session := strings.TrimSpace(r.URL.Query().Get("session"))
	if session == "" {
		session = strings.TrimSpace(body.Session)
	}
	if session == "" {
		r.Body = io.NopCloser(bytes.NewReader(raw))
		return false
	}
	handled, status, contentType, payload := g.inboxGate(InboxGateRequest{
		ProjectID:   id,
		ProjectRoot: g.mgr.Root(id),
		SessionName: session,
		Intent:      body.Intent,
		Body:        raw,
		DeviceID:    strings.TrimSpace(r.Header.Get(deviceIDHeader)),
	})
	if !handled {
		r.Body = io.NopCloser(bytes.NewReader(raw))
		return false
	}
	if status == 0 {
		status = http.StatusAccepted
	}
	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.WriteHeader(status)
	_, _ = w.Write(payload)
	return true
}

// proxyFor is reached through handleProxy; gateTakeover re-exposes the
// buffered body before the request is cloned for the proxy. It returns the
// cached reverse proxy for id, rebuilding it whenever the manager's current
// port differs from the cached entry's target (task 746: the old cache never
// expired, so a serve respawned on a fresh port kept being proxied to its dead
// predecessor — permanent 502 plus a pointless respawn per request). The map
// access is serialized by proxyMu; handleProxy runs one goroutine per request
// and an unsynchronized map write here was a fatal concurrent-map-write crash
// away.
func (g *Gateway) proxyFor(id string, port int) *httputil.ReverseProxy {
	g.proxyMu.Lock()
	defer g.proxyMu.Unlock()
	if e, ok := g.proxy[id]; ok && e.port == port {
		return e.proxy
	}
	target, _ := url.Parse("http://127.0.0.1:" + strconv.Itoa(port))
	p := httputil.NewSingleHostReverseProxy(target)
	p.FlushInterval = -1 // stream SSE/turn deltas to remote clients immediately
	p.Director = func(req *http.Request) {
		req.URL.Scheme = target.Scheme
		req.URL.Host = target.Host
		// The serve's hostGuard (DNS-rebinding defense) rejects any Host that
		// is not loopback/its listen address — keep the remote client's Host
		// header (e.g. 10.0.2.2:18789) out of the proxied request.
		req.Host = target.Host
	}
	// Proxy write-back failures are the phone-disconnect signal the 2026-09-01
	// desktop-death triage needs: log them through the standard logger (the
	// desktop redirects it to the rolling file) instead of the silent default.
	logger := log.New(log.Writer(), "[gateway-proxy] ", log.LstdFlags)
	p.ErrorLog = logger
	p.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		logger.Printf("proxy write-back failed project=%s %s %s: %v", id, r.Method, r.URL.Path, err)
		// The cached serve is unreachable (process died / port stale): drop
		// the running cache so the next request re-spawns instead of every
		// call failing against the dead port.
		g.mgr.Invalidate(id)
		// tl2300: a dial-level failure means the request never reached any
		// upstream process — nothing was consumed, so nothing can be
		// double-applied — and the state=running cache has just been
		// invalidated. Respawn synchronously and retry bodyless requests
		// once: the client then pays the same lazy-start wait every cold
		// open already pays instead of a 502 (the GC "conversation never
		// loads, GET /sessions → 502 while the manifest says running"
		// report). GET/HEAD only: their bodies are never consumed by the
		// failed attempt's transport; a bodyful retry could silently send a
		// truncated or empty body. The retry marker keeps a pathological
		// second dial failure from recursing.
		if canRetryAfterDialFailure(r, err) {
			if openErr := g.mgr.Open(id); openErr == nil {
				if port := g.mgr.Port(id); port > 0 {
					retry := g.proxyFor(id, port)
					retried := r.Clone(context.WithValue(r.Context(), retriedProxyKey{}, true))
					retry.ServeHTTP(w, retried)
					return
				}
			} else {
				// The respawn itself failed: answer 503 with the spawn error
				// (same shape as handleProxy's Open failure) instead of the
				// less specific 502.
				writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{"error": openErr.Error()})
				return
			}
		}
		writeJSONStatus(w, http.StatusBadGateway, map[string]string{"error": "upstream serve unreachable"})
	}
	g.proxy[id] = &proxyEntry{port: port, proxy: p}
	return p
}

// retriedProxyKey marks a request that is already the tl2300 one-shot retry,
// so a pathological second dial failure answers 502 instead of recursing.
type retriedProxyKey struct{}

// canRetryAfterDialFailure reports whether the failed proxy attempt is safe
// to replay once against a freshly spawned serve (tl2300): the client is
// still connected, this is not already the retry, the method carries no body
// the transport may have consumed, and the failure is a dial error — i.e.
// the request never reached an upstream process. Non-dial failures (mid-body
// aborts, upstream protocol errors) and every bodyful method keep the old
// 502-and-self-heal-next-request behavior.
func canRetryAfterDialFailure(r *http.Request, err error) bool {
	if r.Context().Err() != nil {
		return false // the client is gone; replaying serves nobody
	}
	if r.Context().Value(retriedProxyKey{}) != nil {
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	var opErr *net.OpError
	return errors.As(err, &opErr) && opErr.Op == "dial"
}

func writeJSON(w http.ResponseWriter, v any) {
	writeJSONStatus(w, http.StatusOK, v)
}

func writeJSONStatus(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	// json.Marshal, not json.Encoder.Encode, is deliberate (tl2297, CodeQL
	// go/reflected-xss alert #371): the wire bytes are identical (Encode ==
	// Marshal + trailing '\n', both HTML-escaping by default) and Marshal's
	// output is the sanitizer the reflected-xss query recognizes — request-
	// derived values (project ids, session names, err text) never reach the
	// response unescaped. Consumers decode JSON, so \u003c reads back as '<'
	// and error semantics are unchanged.
	b, err := json.Marshal(v)
	if err != nil {
		// Encode previously sent only the header when marshaling failed and
		// wrote no body; keep that exact shape.
		w.WriteHeader(status)
		return
	}
	w.WriteHeader(status)
	_, _ = w.Write(append(b, '\n'))
}

// deviceIDHeader is the per-request device identity header sent by GC on
// every request (tl538). Mirrored from internal/serve (which owns the serve
// side constant) so the gateway access log can attribute a request to a
// device without importing the serve package.
const deviceIDHeader = "X-Reasonix-Device-Id"

// extractErrorField pulls the "error" string out of a JSON response body
// ({"error":"..."} shape, the gateway's own 503/500 writeJSONStatus payloads).
// Non-JSON input or a body without an "error" field returns "". The body is
// already bounded by accessLogBodyMax; this only parses, never logs raw body.
func extractErrorField(body string) string {
	body = strings.TrimSpace(body)
	if body == "" || !strings.HasPrefix(body, "{") {
		return ""
	}
	var payload struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		return ""
	}
	return strings.TrimSpace(payload.Error)
}
