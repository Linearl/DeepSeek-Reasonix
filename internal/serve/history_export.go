package serve

import (
	"reasonix/internal/agent"
)

// HistoryJSONForFile renders a saved transcript file as the /history JSON
// payload — the exact shape the live GET /history endpoint returns — without
// touching any Server runtime state (no controller, no mirror map, no lease).
// It is the renderer behind the servepool gateway's inline virtual-project
// history (e.g. the desktop "global" session scope, which has no serve
// process of its own). The concrete type is renderedHistory: it marshals
// byte-identically to []historyMessage, and its WireItems method is what lets
// the gateway reuse the /history cursor/delta contract (below) without
// importing this frontend package.
func HistoryJSONForFile(path string) (any, error) {
	session, err := agent.LoadSession(path)
	if err != nil {
		return nil, err
	}
	return renderedHistory(historyMessages(session.Messages)), nil
}

// renderedHistory is the wire form of a rendered /history payload: the same
// slice as []historyMessage (identical JSON, item encodings and chain bytes),
// wrapped in a named type so it can carry WireItems — the per-item encodings
// the cursor chain and delta envelope are built from. The servepool gateway
// consumes it through a structurally identical interface, so the contract
// logic can live below the frontend layer without moving historyMessage.
type renderedHistory []historyMessage

// WireItems encodes each rendered message once (json.Marshal(&msgs[i])), the
// exact bytes writeHistoryPayload feeds to the cursor chain and the delta
// envelope; "[" + join(items, ",") + "]" is json.Marshal(msgs). Encoding
// failure falls back to the plain full-body path on the caller side, mirroring
// writeHistoryPayload's fallback.
func (rh renderedHistory) WireItems() ([][]byte, error) {
	return marshalHistoryItems(rh)
}
