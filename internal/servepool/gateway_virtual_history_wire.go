package servepool

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
)

// Virtual-scope /history wire contract (tl2659): the servepool-side twin of
// internal/serve/history_delta.go — byte for byte. Why it is duplicated and
// what pins each side sits on wireRenderedHistory below.

// wireRenderedHistory is the structural interface the rendered /history
// payload satisfies: internal/serve renders transcripts into a named slice
// carrying WireItems (see serve.HistoryJSONForFile), and Go's structural
// typing matches it here without an import. A custom VirtualSource.History
// hook returns anything else and stays a plain passthrough.
//
// The contract duplicated in this file mirrors serve's history_delta.go
// byte for byte (chain, cursor, envelope, ETag/304 writers). Copied, not
// shared: serve is a frontend servepool must not import, and the chain
// cannot move down without dragging serve's renderer along. Each side is
// pinned by its own suite (serve history_delta*_test.go; gateway
// gateway_virtual_history_delta_tl2659_test.go), so any drift turns a
// test red.
type wireRenderedHistory interface {
	WireItems() ([][]byte, error)
}

// wireHistoryCursorHeader mirrors serve's historyCursorHeader: every /history
// response carries "X-History-Cursor: v1:<count>:<digest>" and old clients
// that ignore the header keep the plain full-array contract.
const wireHistoryCursorHeader = "X-History-Cursor"

// wireHistoryCursorVersion prefixes cursor strings so a future chain
// definition can be rejected cheaply by parsing alone.
const wireHistoryCursorVersion = "v1"

// wireHistoryChainSeed domain-separates the chain from bare content hashes.
var wireHistoryChainSeed = sha256.Sum256([]byte("reasonix-history-cursor-v1"))

// wireHistoryChainMaxItems mirrors serve's historyChainMaxItems (tl2176):
// behaviorally unreachable clamp bounding the chain loop against hostile
// input; the allocation keeps the single-len cap hint + append growth form
// (tl2207, CodeQL go/allocation-size-overflow).
const wireHistoryChainMaxItems = 500_000

// wireHistoryChain mirrors serve's historyChain: chain[i] =
// sha256(chain[i-1] || items[i-1]) over each rendered message's exact JSON
// encoding, so any byte difference anywhere in the prefix changes every
// digest after it — that is what catches same-count rewrites.
func wireHistoryChain(items [][]byte) []string {
	n := len(items)
	if n > wireHistoryChainMaxItems {
		n = wireHistoryChainMaxItems
	}
	chain := make([][]byte, 0, len(items))
	chain = append(chain, wireHistoryChainSeed[:])
	prev := wireHistoryChainSeed[:]
	for i := 0; i < n; i++ {
		h := sha256.New()
		h.Write(prev)
		h.Write(items[i])
		prev = h.Sum(nil)
		chain = append(chain, prev)
	}
	hexes := make([]string, len(chain))
	for i, c := range chain {
		hexes[i] = hex.EncodeToString(c)
	}
	return hexes
}

// wireHistoryCursorValue mirrors serve's historyCursorValue:
// "v1:<n>:<hex digest of the n-length prefix>".
func wireHistoryCursorValue(n int, chainHex []string) string {
	return wireHistoryCursorVersion + ":" + strconv.Itoa(n) + ":" + chainHex[n]
}

// wireHistoryArrayBody mirrors serve's historyArrayBody (tl2660 shape):
// "[" + join(items, ",") + "]" is exactly json.Marshal of the rendered
// slice. Only the full-array response path calls this.
func wireHistoryArrayBody(items [][]byte) []byte {
	var buf strings.Builder
	buf.Grow(2 + wireSumLens(items))
	buf.WriteByte('[')
	for i, item := range items {
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.Write(item)
	}
	buf.WriteByte(']')
	return []byte(buf.String())
}

func wireSumLens(items [][]byte) int {
	total := 0
	for _, item := range items {
		total += len(item)
	}
	return total
}

// virtualHistoryDeltaEnvelope mirrors serve's historyDeltaEnvelope — same
// fields, same order, same tags — so envelope bytes are identical to the
// project endpoint's.
type virtualHistoryDeltaEnvelope struct {
	// Head is the current total message count the server rendered.
	Head int `json:"head"`
	// Reset reports that the client's cursor could not be reconciled and
	// messages carries the full list starting at 0.
	Reset bool `json:"reset"`
	// Cursor is the up-to-date cursor through Head; the client stores it for
	// its next delta request.
	Cursor string `json:"cursor"`
	// Messages holds items [since, head) after a match, or the whole list on
	// reset.
	Messages []json.RawMessage `json:"messages"`
}

// writeVirtualHistoryResponse answers one /history-shaped request over the
// virtual scope's already-rendered payload with the same full/delta/cursor
// contract as the live GET /history endpoint. A payload that is not the
// rendered history shape (a custom VirtualSource.History hook) keeps the
// plain full-body passthrough it always got — no cursor header, no envelope.
func writeVirtualHistoryResponse(w http.ResponseWriter, r *http.Request, payload any) {
	rh, ok := payload.(wireRenderedHistory)
	if !ok {
		writeVirtualHistoryPassthrough(w, payload)
		return
	}
	items, err := rh.WireItems()
	if err != nil {
		// Rendering failed; fall back to the plain full response rather than
		// inventing a degraded envelope (mirrors writeHistoryPayload).
		writeVirtualHistoryCachedJSON(w, r, payload)
		return
	}
	if r.URL.Query().Has("since") {
		writeVirtualHistoryDelta(w, r, items)
		return
	}
	chainHex := wireHistoryChain(items)
	w.Header().Set(wireHistoryCursorHeader, wireHistoryCursorValue(len(items), chainHex))
	writeVirtualHistoryCachedBytes(w, r, wireHistoryArrayBody(items))
}

// writeVirtualHistoryDelta mirrors serve's writeHistoryDelta: chain
// verification is the reconciliation — only an exact digest match over
// [0, since) earns the delta path; everything else (malformed cursor, count
// past head, rewind/compact/edit drift) resets to the full list.
func writeVirtualHistoryDelta(w http.ResponseWriter, r *http.Request, items [][]byte) {
	chainHex := wireHistoryChain(items)
	head := len(items)
	cursor := wireHistoryCursorValue(head, chainHex)

	reset := true
	since := 0
	if qSince := r.URL.Query().Get("since"); qSince != "" {
		if n, err := strconv.Atoi(qSince); err == nil && n >= 0 && n <= head &&
			strings.Compare(r.URL.Query().Get("prefix"), chainHex[n]) == 0 {
			reset = false
			since = n
		}
	}

	count := head - since
	env := virtualHistoryDeltaEnvelope{
		Head:     head,
		Reset:    reset,
		Cursor:   cursor,
		Messages: make([]json.RawMessage, 0, count),
	}
	for _, item := range items[since:] {
		env.Messages = append(env.Messages, json.RawMessage(item))
	}
	w.Header().Set(wireHistoryCursorHeader, cursor)
	writeVirtualHistoryCachedJSON(w, r, env)
}

// writeVirtualHistoryPassthrough mirrors serve's writeJSON (Encoder.Encode =
// Marshal + trailing '\n'), the shape non-rendered payloads always went out
// with.
func writeVirtualHistoryPassthrough(w http.ResponseWriter, payload any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		slog.Warn("servepool: virtual history passthrough encode failed", "err", err)
	}
}

// writeVirtualHistoryCachedJSON mirrors serve's writeJSONCached: weak-ETag
// JSON with a 304 Not Modified short-circuit so unchanged payloads are not
// re-sent on every reconnect.
func writeVirtualHistoryCachedJSON(w http.ResponseWriter, r *http.Request, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		slog.Warn("servepool: virtual history marshal failed", "err", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	writeVirtualHistoryCachedBytes(w, r, body)
}

// writeVirtualHistoryCachedBytes mirrors serve's writeBytesCached: same
// sha256 ETag, If-None-Match comparison and cache headers, applied to an
// already-encoded body.
func writeVirtualHistoryCachedBytes(w http.ResponseWriter, r *http.Request, body []byte) {
	etag := fmt.Sprintf(`"%x"`, sha256.Sum256(body))
	if match := r.Header.Get("If-None-Match"); match == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, max-age=0, must-revalidate")
	_, _ = w.Write(body)
}
