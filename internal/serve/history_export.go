package serve

import (
	"net/http"

	"reasonix/internal/agent"
)

// HistoryJSONForFile renders a saved transcript file as the /history JSON
// payload — the exact shape the live GET /history endpoint returns — without
// touching any Server runtime state (no controller, no mirror map, no lease).
// It is the renderer behind the servepool gateway's inline virtual-project
// history (e.g. the desktop "global" session scope, which has no serve
// process of its own).
func HistoryJSONForFile(path string) (any, error) {
	session, err := agent.LoadSession(path)
	if err != nil {
		return nil, err
	}
	return historyMessages(session.Messages), nil
}

// WriteHistoryResponse answers one /history-shaped request over an
// already-rendered payload with the same full/delta/cursor contract as the
// live GET /history endpoint (writeHistoryPayload): without ?since= the
// client gets the plain array body — byte-identical to what it read before
// tl2659 — plus the X-History-Cursor header that establishes its delta
// cursor; with ?since=<count>&prefix=<digest> (GC sends them from the cursor
// it saved, ReasonixApi.projectHistory) it gets the delta envelope, and any
// digest mismatch — rewind, compact, rewrite, stale or forged cursor —
// resets to the full list under the original protocol. Exported for the
// servepool gateway's virtual scope (tl2659): the desktop "global" project
// has no serve process of its own, so gateway_virtual_history.go renders the
// transcript through HistoryJSONForFile and hands the payload here — the
// normal project's cursor, per-item encoding and prefix verification reused,
// no second protocol, no extra cache.
//
// A payload that is not the rendered []historyMessage shape (a custom
// VirtualSource.History hook) keeps the plain full-body passthrough it
// always got — no cursor header, no envelope.
func WriteHistoryResponse(w http.ResponseWriter, r *http.Request, payload any) {
	msgs, ok := payload.([]historyMessage)
	if !ok {
		writeJSON(w, payload)
		return
	}
	writeHistoryPayload(w, r, msgs)
}
