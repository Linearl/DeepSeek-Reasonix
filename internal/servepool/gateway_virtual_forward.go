// tl2474 virtual-scope forwarding: the todos route (A5), plus the shared
// lazy-open forward block, session selector and owning-project resolution —
// one implementation per concern, so spawn/port/auth semantics cannot drift
// between the real-project proxy path (handleProxy) and the virtual forwards.
// tl2531: the attachment routes moved to virtualSessionOp (desktop session
// gate first, this forward ladder as the fallback); forwardVirtualTodos is
// reached through serveVirtualTodosRouted behind the same gate.
package servepool

import (
	"net/http"
	"path/filepath"
	"strings"

	"reasonix/internal/config"
)

// Virtual status hooks are unscoped. An explicit read gets only its target identity.
func (g *Gateway) serveVirtualStatus(w http.ResponseWriter, r *http.Request, id string, src *VirtualSource) {
	if path := r.URL.Query().Get("session"); path != "" {
		writeJSON(w, map[string]any{
			"virtual": true, "gateway": true, "sessionPath": path,
			"sessionName": strings.TrimSuffix(filepath.Base(path), ".jsonl"),
		})
		return
	}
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

// A zero window hides the gauge when no per-session reading is available.
func (g *Gateway) serveVirtualContext(w http.ResponseWriter, r *http.Request, src *VirtualSource) {
	if src.Context != nil && !r.URL.Query().Has("session") {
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

// forwardToServe forwards a request to project id's pooled serve on its
// "/<tail>" route. Serves in token mode authenticate via the reasonix_token
// cookie or the ?token= query (checkToken) — they do not read Authorization
// headers, and the incoming request still carries the gateway's own ?token=
// which must not leak upstream (it would fail the serve's query check before
// the cookie path and yield 401). The response is always written here.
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

// virtualSelectedSessionPath resolves the session a virtual-scope forward
// should ride to: ?session= when present (virtualResumeTarget, then the
// bare-name wire form with the shared tl2514 ambiguity verdict), otherwise
// the virtual foreground bound by POST /resume. ambiguous reports the
// shared-409 case; the caller answers it with ambiguousSessionBody.
func (g *Gateway) virtualSelectedSessionPath(r *http.Request, id string, src *VirtualSource) (path string, ok, ambiguous bool) {
	session := strings.TrimSpace(r.URL.Query().Get("session"))
	path, ok = g.virtualResumeTarget(id, session, src)
	if !ok && session != "" {
		path, ambiguous, ok = g.virtualResolveSessionNameExact(session, src)
	}
	return path, ok, ambiguous
}

// virtualOwningProject maps a session file's directory onto the registered
// project whose session dir it is (config.ProjectSessionDir, the same mapping
// desktopSessionDir uses for non-empty roots). "" when nobody owns it — the
// global-scope session family with no pooled backing.
func (g *Gateway) virtualOwningProject(sessionPath string) string {
	dir := filepath.ToSlash(filepath.Dir(filepath.Clean(sessionPath)))
	for _, p := range g.mgr.Projects() {
		pd := config.ProjectSessionDir(p.Root)
		if pd == "" {
			continue
		}
		if strings.EqualFold(filepath.ToSlash(filepath.Clean(pd)), dir) {
			return p.ID
		}
	}
	return ""
}

// forwardVirtualTodos routes the virtual scope's GET /todos to the pooled
// serve owning the bound session (tl2474 A5). The tl2531 desktop gate sits
// above it; the attachment routes moved to virtualSessionOp
// (gateway_virtual_session_ops.go) with the same resolve ladder.
func (g *Gateway) forwardVirtualTodos(w http.ResponseWriter, r *http.Request, id string, src *VirtualSource) {
	path, ok, ambiguous := g.virtualSelectedSessionPath(r, id, src)
	if ambiguous {
		writeJSONStatus(w, http.StatusConflict, ambiguousSessionBody())
		return
	}
	if !ok {
		writeJSONStatus(w, http.StatusNotImplemented, map[string]string{
			"error": "no pooled session bound; POST /resume first, then GET /todos",
			"code":  "no_session_bound",
		})
		return
	}
	projectID := g.virtualOwningProject(path)
	if projectID == "" {
		writeJSONStatus(w, http.StatusNotImplemented, map[string]string{
			"error": "bound session is not backed by a pooled project serve; todos have no forward target",
			"code":  "no_forward_target",
		})
		return
	}
	g.forwardToServe(w, r, projectID, "todos")
}

// serveVirtualTodosRouted dispatches GET /p/<id>/todos: a registered Todos
// hook answers inline (the landed bf9a89c75a design, untouched); without one
// the request forwards to the owning pooled serve so GC 代理模式 reads real
// todos under the Global scope.
func (g *Gateway) serveVirtualTodosRouted(w http.ResponseWriter, r *http.Request, id string, src *VirtualSource) {
	if src.Todos != nil && !r.URL.Query().Has("session") {
		g.serveVirtualTodos(w, src)
		return
	}
	g.forwardVirtualTodos(w, r, id, src)
}
