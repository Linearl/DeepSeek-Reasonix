package serve

import (
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"reasonix/internal/agent"
	"reasonix/internal/store"
)

// Explicit-target history reads (tl2514): a ?session= selector is a target,
// not a hint — it resolves to its own transcript or a definite failure,
// never to the foreground controller (no resume, no tab creation, no focus change).

// handleExplicitHistory answers the explicit ?session= branch of
// GET /history: same render, delta, cursor and ETag contract as the
// selector-less foreground path, over the targeted session's transcript.
func (s *Server) handleExplicitHistory(w http.ResponseWriter, r *http.Request) {
	msgs, err := s.explicitSessionHistory(r.URL.Query().Get("session"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if r.URL.Query().Has("since") {
		writeHistoryDelta(w, r, msgs)
		return
	}
	items, marshalErr := marshalHistoryItems(msgs)
	if marshalErr != nil {
		writeJSONCached(w, r, msgs)
		return
	}
	chainHex := historyChain(items)
	w.Header().Set(historyCursorHeader, historyCursorValue(len(msgs), chainHex))
	writeBytesCached(w, r, historyArrayBody(items))
}

// explicitSessionHistory resolves an explicit ?session= selector to that
// session's transcript (tl2514). The selector accepts BOTH wire forms the
// /sessions directory rows carry: the full path and the bare session name
// (the project-unique reference; bare names resolve inside THIS project's
// session dir only). Resolution order: a session a local runtime owns
// (mirrored via /adopt, /handoff, or foreign-held — the spectator read
// view), then a plain transcript file inside the project's session dir (an
// unopened session is still readable read-only; the same dir confinement as
// POST /resume applies, so this grants no arbitrary-path read). An error is
// a definite miss — the caller answers a failure and must never fall back
// to the foreground controller.
func (s *Server) explicitSessionHistory(raw string) ([]historyMessage, error) {
	raw = strings.TrimSpace(raw)
	if _, msgs, ok := s.externalReadView(raw); ok {
		return historyMessages(msgs), nil
	}
	realPath, err := s.resolveSessionPath(raw)
	if err != nil && isBareSessionName(raw) {
		if dir := s.ctl().SessionDir(); dir != "" {
			name := raw
			if !strings.HasSuffix(name, ".jsonl") {
				name += ".jsonl"
			}
			realPath, err = s.resolveSessionPath(filepath.Join(dir, name))
		}
	}
	if err != nil {
		return nil, err
	}
	loaded, loadErr := agent.LoadSession(realPath)
	if loadErr != nil || loaded == nil {
		return nil, errors.New("session transcript unreadable")
	}
	return historyMessages(loaded.Messages), nil
}

// isBareSessionName reports whether raw is a bare transcript reference —
// no directory separators, no volume, no traversal — the project-unique
// session name a /sessions row's "name" field carries (tl2514).
func isBareSessionName(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, `/\`) || filepath.VolumeName(raw) != "" {
		return false
	}
	if !strings.HasSuffix(raw, ".jsonl") {
		raw += ".jsonl"
	}
	return filepath.IsLocal(raw) && store.IsSessionTranscriptName(raw)
}
