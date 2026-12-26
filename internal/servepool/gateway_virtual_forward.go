// tl2474 virtual-scope forwarding: the attachment routes (P1) and the
// todos route (A5), plus the shared lazy-open forward block, session
// selector and owning-project resolution — one implementation per
// concern, so spawn/port/auth semantics cannot drift between the
// real-project proxy path (handleProxy) and the virtual forwards.
package servepool

import (
	"net/http"
	"path/filepath"
	"strings"

	"reasonix/internal/config"
)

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

// forwardVirtualAttachment routes the virtual scope's attachment upload
// (POST /p/<id>/attachments) and read-back (GET /p/<id>/attachment) to the
// pooled project serve that owns the bound session (tl2474 P1). A session
// whose directory no registered project's session dir owns has no serve to
// forward to and answers the definite JSON 501 (tl2212 semantics), and an
// unbound foreground answers the same 400 "POST /resume first" contract as
// /history and /inbox/items.
func (g *Gateway) forwardVirtualAttachment(w http.ResponseWriter, r *http.Request, id, tail string, src *VirtualSource) {
	path, ok, ambiguous := g.virtualSelectedSessionPath(r, id, src)
	if ambiguous {
		writeJSONStatus(w, http.StatusConflict, ambiguousSessionBody())
		return
	}
	if !ok {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{
			"error": "no session bound (POST /resume first)",
		})
		return
	}
	projectID := g.virtualOwningProject(path)
	if projectID == "" {
		writeJSONStatus(w, http.StatusNotImplemented, map[string]string{
			"error": "bound session is not backed by a pooled project serve; attachments have no forward target",
		})
		return
	}
	g.forwardToServe(w, r, projectID, tail)
}

// forwardVirtualTodos routes the virtual scope's GET /todos to the pooled
// project serve that owns the bound session (tl2474 A5, the GC 待办 API
// premise). The VirtualSource.Todos hook stays first when registered (the
// landed inline design); this forward is the nil-hook wiring, because the
// hook's return-a-slice form has neither request context nor sight of the
// gateway-held resume binding — polling serve JSON inside it would duplicate
// the proxy auth dance. Same selector ladder as the attachment forward; both
// miss cases keep explicit JSON 501s (the tl2220 degrade family — a
// capability gap, never a silent 404), with the resume-first next step named.
func (g *Gateway) forwardVirtualTodos(w http.ResponseWriter, r *http.Request, id string, src *VirtualSource) {
	path, ok, ambiguous := g.virtualSelectedSessionPath(r, id, src)
	if ambiguous {
		writeJSONStatus(w, http.StatusConflict, ambiguousSessionBody())
		return
	}
	if !ok {
		writeJSONStatus(w, http.StatusNotImplemented, map[string]string{
			"error": "no pooled session bound; POST /resume first, then GET /todos",
		})
		return
	}
	projectID := g.virtualOwningProject(path)
	if projectID == "" {
		writeJSONStatus(w, http.StatusNotImplemented, map[string]string{
			"error": "bound session is not backed by a pooled project serve; todos have no forward target",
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
	if src.Todos != nil {
		g.serveVirtualTodos(w, src)
		return
	}
	g.forwardVirtualTodos(w, r, id, src)
}
