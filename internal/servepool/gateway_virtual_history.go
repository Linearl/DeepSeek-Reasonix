package servepool

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"reasonix/internal/serve"
	"reasonix/internal/store"
)

// Virtual-scope resume and history handlers (tl2514): reads are targeted by
// an explicit session reference — virtualCur is a bind-write record, never a
// read target; bare names resolve with an explicit ambiguity verdict.

// handleVirtualResume answers POST /p/<id>/resume for a virtual project:
// body {"path"} binds virtualCur (the record tl2515/2516 consumers read).
// A full path must live in an allowed session dir; a bare name must resolve
// to exactly one file in the set — an ambiguous name is a definite 409,
// never a silent bind of the first hit.
func (g *Gateway) handleVirtualResume(w http.ResponseWriter, r *http.Request, id string, src *VirtualSource) {
	var body struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Path) == "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{"error": `missing "path"`})
		return
	}
	path, ok := g.virtualResumeTarget(id, body.Path, src)
	if !ok {
		if _, ambiguous, _ := g.virtualResolveSessionNameExact(body.Path, src); ambiguous {
			writeJSONStatus(w, http.StatusConflict, ambiguousSessionBody())
			return
		}
		writeJSONStatus(w, http.StatusForbidden, map[string]string{
			"error": "path outside virtual scope",
		})
		return
	}
	g.virtualMu.Lock()
	g.virtualCur[id] = path
	g.virtualMu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// serveVirtualHistory answers GET /p/<id>/history for a virtual scope
// (tl2514): ?session= is required and is the only read target — bare name
// (project-unique /sessions reference) or full path. A miss is a definite
// 400, an ambiguous name a definite 409; neither ever degrades to the bound
// session, so two interleaved clients cannot retarget each other.
func (g *Gateway) serveVirtualHistory(w http.ResponseWriter, r *http.Request, id string, src *VirtualSource) {
	if src.History == nil {
		writeJSONStatus(w, http.StatusNotImplemented, map[string]string{
			"error": "virtual project has no history renderer",
		})
		return
	}
	query := r.URL.Query().Get("session")
	if strings.TrimSpace(query) == "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{
			"error": "explicit session reference required (?session=<name|path>)",
			"code":  "session_required",
		})
		return
	}
	path, ok := g.virtualResumeTarget(id, query, src)
	if !ok {
		var ambiguous bool
		path, ambiguous, ok = g.virtualResolveSessionNameExact(query, src)
		if ambiguous {
			writeJSONStatus(w, http.StatusConflict, ambiguousSessionBody())
			return
		}
	}
	if !ok {
		writeJSONStatus(w, http.StatusBadRequest, map[string]string{
			"error": "session not found in this scope's session directories",
			"code":  "session_not_found",
		})
		return
	}
	payload, err := src.History(path)
	if err != nil {
		writeJSONStatus(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	// tl2659: the virtual scope reuses the project /history contract instead
	// of always writing the raw full array — old clients (no ?since=) still
	// get the plain array and now also the X-History-Cursor header; a client
	// that saved that cursor (GC sends since=<count>&prefix=<digest> via
	// ReasonixApi.projectHistory) gets the delta envelope, and any digest
	// mismatch resets to the full list. A payload shape other than the
	// rendered []historyMessage (custom History hook) stays a plain full-body
	// passthrough, decided inside serve.
	serve.WriteHistoryResponse(w, r, payload)
}

// ambiguousSessionBody is the shared 409 payload for a bare name that hits
// several allowed session directories: the full path from the matching
// project's /sessions row is the disambiguator.
func ambiguousSessionBody() map[string]string {
	return map[string]string{
		"error": "session name resolves to multiple allowed session directories; use the full path from the matching project's /sessions row",
		"code":  "ambiguous_session",
	}
}

// virtualResolveSessionNameExact resolves a bare session name — GC's
// ?session= wire form (the name a /sessions row carries: no directory, no
// .jsonl suffix) — against the allowed dir set with an explicit ambiguity
// verdict (tl2323 dir-set membership, tl2514 ambiguity). The name must be
// separator-free (no traversal) and, joined into an allowed dir (with the
// .jsonl suffix added when missing), must be an existing transcript file
// (store.IsSessionTranscriptName filters the .events/.conflicts/.turns
// family). Exactly one hit → (file, false, true); no hit → ("", false,
// false); hits in more than one allowed dir → ("", true, false) — the
// Global scope aggregates several projects' session dirs, so a shared name
// is ambiguous by construction and the caller answers 409 instead of
// silently reading the first hit.
func (g *Gateway) virtualResolveSessionNameExact(name string, src *VirtualSource) (path string, ambiguous, ok bool) {
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, `/\`) || filepath.VolumeName(name) != "" {
		return "", false, false
	}
	if !strings.HasSuffix(name, ".jsonl") {
		name += ".jsonl"
	}
	if !filepath.IsLocal(name) || !store.IsSessionTranscriptName(name) {
		return "", false, false
	}
	var hit string
	for _, dir := range g.virtualAllowedDirs(src) {
		full := filepath.FromSlash(dir + "/" + name)
		if st, err := os.Stat(full); err == nil && st.Mode().IsRegular() {
			if hit != "" && !strings.EqualFold(hit, full) {
				return "", true, false
			}
			hit = full
		}
	}
	return hit, false, hit != ""
}
