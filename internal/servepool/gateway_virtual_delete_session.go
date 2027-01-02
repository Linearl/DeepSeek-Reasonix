// tl2677: POST /p/<virtual-id>/delete-session — the GC 会话列表's left-swipe
// delete; before this route it fell through handleVirtual's default 501
// (desktop.log 20270102 四连). The delete is a desktop-inline gate op (the
// tl2531 shape): the desktop's own delete chain (runtime teardown + the
// .trash bucket move) IS the recycle semantics. Deliberately NO owning-serve
// forward — the serve /delete-session hard-removes transcripts; a missing
// or declining gate answers a definite coded 501. Errors carry the coded
// {"error","code"} JSON so GC can surface them (tl2630 family).
package servepool

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
)

// handleVirtualDeleteSession answers POST /p/<id>/delete-session for a
// virtual project (routed from virtualSessionOp's tl2677 intercept — the
// ladder below it can forward to a hard-delete serve, so delete never
// reaches it). Resolution reuses the scope's targeted-read ladder (tl2514):
// a full path must sit in an allowed session dir, a bare name must hit
// exactly one — ambiguity is a definite 409, a miss a definite 404, and
// neither ever degrades to the bound session, so two interleaved clients
// cannot delete each other's target. The ?name= query mirrors the inbox
// route's debug fallback; ?session= is deliberately NOT accepted — the
// session-target pinning in handleSessionTarget claims that key.
func (g *Gateway) handleVirtualDeleteSession(w http.ResponseWriter, r *http.Request, id string, src *VirtualSource) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, virtualSessionWriteBodyLimit))
	_ = r.Body.Close()
	if err != nil {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{
			"error": "read request body: " + err.Error(),
			"code":  "bad_request_body",
		})
		return
	}
	var parsed struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal(body, &parsed)
	ref := strings.TrimSpace(parsed.Name)
	if ref == "" {
		ref = strings.TrimSpace(r.URL.Query().Get("name"))
	}
	if ref == "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{
			"error": "name required",
			"code":  "missing_name",
		})
		return
	}
	var path string
	if strings.ContainsAny(ref, `/\`) || filepath.VolumeName(ref) != "" {
		resolved, ok := g.virtualResumeTarget(id, ref, src)
		if !ok {
			writeJSONStatus(w, http.StatusForbidden, map[string]string{
				"error": "path outside virtual scope",
				"code":  "path_out_of_scope",
			})
			return
		}
		path = resolved
	} else {
		resolved, ambiguous, ok := g.virtualResolveSessionNameExact(ref, src)
		if ambiguous {
			writeJSONStatus(w, http.StatusConflict, ambiguousSessionBody())
			return
		}
		if !ok {
			writeJSONStatus(w, http.StatusNotFound, map[string]string{
				"error": "session not found in this scope's session directories",
				"code":  "session_not_found",
			})
			return
		}
		path = resolved
	}
	if g.virtualSessionGate == nil {
		writeJSONStatus(w, http.StatusNotImplemented, map[string]string{
			"error": "virtual project has no session delete gate",
			"code":  "delete_unavailable",
		})
		return
	}
	if handled, status, contentType, payload, header := g.virtualSessionGate(VirtualSessionGateRequest{
		SessionPath: path,
		Op:          "delete-session",
		Query:       r.URL.Query(),
		Body:        body,
	}); handled {
		writeVirtualGateResponse(w, status, contentType, payload, header)
		return
	}
	writeJSONStatus(w, http.StatusNotImplemented, map[string]string{
		"error": "session delete declined for this target",
		"code":  "delete_unavailable",
	})
}
