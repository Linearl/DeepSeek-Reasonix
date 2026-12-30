// tl2535: the stopped-project sessions path. The desktop registers one
// ProjectSessionsFunc (the root-parameterized form of its Global listing) and
// GET /p/<id>/sessions of a NOT-running real project answers inline, the way
// the virtual "global" scope has since tl2212 — no cold start for a read-only
// list. Running projects still proxy; every other route keeps the lazy spawn;
// a gateway without the hook (`serve --pool`) keeps spawn-on-first-use.
package servepool

import "net/http"

// ProjectSessionsFunc lists one project's sessions from the workspace's
// session directory, keyed by workspace root (the gateway resolves pool id →
// root via Manager.Root; an unregistered id never reaches the hook). Rows use
// the SessionEntry wire shape — the same struct the virtual sources serve,
// shape-compatible with internal/serve's sessionListEntry. Errors follow the
// VirtualSource.Sessions semantics (tl2212): a failure is a definite 503,
// never a silent empty 200.
type ProjectSessionsFunc func(workspaceRoot string) ([]SessionEntry, error)

// SetProjectSessions installs the stopped-project listing hook. Call before
// serving traffic; nil keeps the historical lazy-spawn behavior.
func (g *Gateway) SetProjectSessions(fn ProjectSessionsFunc) {
	g.projectSessions = fn
}

// serveProjectEntry is handleProxy's real-project entry: it opens the pooled
// serve (the historical unconditional Open) unless the request is a stopped
// project's GET /sessions, which answers inline from the directory hook —
// the read-only list must not pay a cold start. handled=true means the
// response is written (inline list, or Open's error as a 503, byte-identical
// to the old inline handling); false means Open succeeded and the caller
// forwards to the serve.
func (g *Gateway) serveProjectEntry(w http.ResponseWriter, r *http.Request, id, tail string) bool {
	if r.Method == http.MethodGet && tail == "attachment" && g.serveStoppedProjectAttachment(w, r, id) {
		return true
	}
	if r.Method == http.MethodGet && tail == "sessions" && g.projectSessions != nil &&
		g.serveStoppedProjectSessions(w, id) {
		return true
	}
	if err := g.mgr.Open(id); err != nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return true
	}
	return false
}

// serveStoppedProjectSessions answers GET /p/<id>/sessions inline when the
// project's serve is not running, reporting whether it handled the request.
//
// Run/starting judgment (tl2535 point 1): Manager.Port(id) is >0 exactly
// while the manager holds a running, port-bound serve (written and cleared
// under one lock hold by spawn/stopLocked/Invalidate), so Port==0 covers
// stopped, starting, degraded and failed alike — all answer from the
// directory. A spawn mid-flight is NOT joined: the directory is the same
// source the serve reads once ready, so waiting out the cold start buys the
// list no information (the GC-line proposal, adopted). Running → false.
//
// Error semantics mirror the virtual /sessions route (tl2212): hook error →
// 503 with the message; nil list without an error → 503 "no data". An
// unknown id returns false so the Open path names it precisely.
func (g *Gateway) serveStoppedProjectSessions(w http.ResponseWriter, id string) bool {
	root := g.mgr.Root(id)
	if root == "" {
		return false // unregistered id: the Open path's 503 names it precisely
	}
	if g.mgr.Port(id) > 0 {
		return false // running: the serve stays the authority — forward as before
	}
	sessions, err := g.projectSessions(root)
	if err != nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return true
	}
	if sessions == nil {
		writeJSONStatus(w, http.StatusServiceUnavailable, map[string]string{
			"error": "project sessions source returned no data",
		})
		return true
	}
	writeJSON(w, sessions)
	return true
}
