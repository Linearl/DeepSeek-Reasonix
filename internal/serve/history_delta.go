package serve

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

// History delta sync (tl2163): GC clients re-fetch GET /history on every
// session open, refresh, and takeover — a full round trip of the rendered
// transcript each time. For long conversations that payload dominates the
// metered-bandwidth paths (official direct connections), so the endpoint
// grows a cursor-based delta mode next to the unchanged full mode:
//
//   - Every /history response carries `X-History-Cursor: v1:<count>:<digest>`.
//     The digest is a hash-chain over the rendered messages [0, count), so it
//     pins both the length and the content of the prefix the client holds.
//   - `GET /history?since=<count>&prefix=<digest>` answers an envelope
//     {head, reset, cursor, messages}. When the prefix digest matches the
//     chain, `messages` carries only items [since, head) and `reset` is
//     false. Any mismatch — rewind, compact, edit, session switch, or a
//     client that kept a cursor across a cleared log — answers `reset:true`
//     with the full list, which is the always-available fallback path.
//
// The message items are byte-identical to the elements of the full array
// response (same marshaler, same struct), so a client that applies deltas
// accumulates exactly the full payload, field for field. Old clients never
// send `since` and keep reading the plain array; the header is inert for
// them.
const historyCursorHeader = "X-History-Cursor"

// historyCursorVersion prefixes cursor strings so a future chain definition
// can be rejected cheaply by parsing alone.
const historyCursorVersion = "v1"

// historyChainSeed domain-separates the chain from bare content hashes.
var historyChainSeed = sha256.Sum256([]byte("reasonix-history-cursor-v1"))

// historyChainMaxItems caps the chain work (tl2176, hostile-input bound;
// form reworked by tl2207, CodeQL go/allocation-size-overflow): a rendered
// history carries at most sessionEventReplayMaxRecords (400_000,
// internal/agent replay limit) messages, far below the cap, so the clamp is
// behaviorally unreachable and the chain stays byte-identical for every
// reachable input. The clamp bounds the LOOP (and therefore the work and the
// grown allocation); it deliberately does NOT appear as make-size arithmetic
// — see historyChain for the allocation shape.
const historyChainMaxItems = 500_000

// historyChain returns hex digests chain[0..len(items)], where chain[0] is
// the seed and chain[i] = sha256(chain[i-1] || items[i-1]). The caller passes
// each rendered message's exact JSON encoding, which is why the chain also
// detects same-count rewrites: any byte difference anywhere in the prefix
// changes every digest after it. Inputs above historyChainMaxItems are
// clamped (see above): unreachable for real histories, safe for a hostile
// one.
//
// Allocation shape (tl2207): every make size in this function is a single
// len with NO arithmetic. tl2176 first clamped n and then kept the
// `make([][]byte, n+1)` exact-size form — CodeQL go/allocation-size-overflow
// kept flagging it across ≥6 rescans as alert #370 (the +1 sum is the
// overflow-prone expression the query keys on; the clamp does not satisfy
// it, tl2202 §1.5). The certified form in this repo is a cap hint of one
// len with the growth left to append (10-05 batch #53-#61, closed and never
// reopened): internal/tool/builtin/linerange_edit.go:81
// "容量提示只取单一 len（无加减算术…）；实际长度由 append 摊销兜底",
// internal/config/effort.go:79 "Hint deliberately drops the +1". The seed
// slot the +1 used to reserve is absorbed by that append growth at most
// once, amortized; append's bounds checking replaces the indexed write, so
// no loop store can land out of bounds. A constant-bound hint
// (internal/agent/session_collab_tools.go:758, #58) is wrong here: a
// 500_000-entry hint would front ~8MB of zeroed headers on EVERY /history
// call, while #58's ceiling of 1000 rows costs nothing.
func historyChain(items [][]byte) []string {
	n := len(items)
	if n > historyChainMaxItems {
		n = historyChainMaxItems
	}
	chain := make([][]byte, 0, len(items))
	chain = append(chain, historyChainSeed[:])
	prev := historyChainSeed[:]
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

// historyCursorValue renders the wire cursor for a list of `n` items whose
// chain is already computed: "v1:<n>:<hex digest of the n-length prefix>".
func historyCursorValue(n int, chainHex []string) string {
	return historyCursorVersion + ":" + strconv.Itoa(n) + ":" + chainHex[n]
}

// marshalHistoryItems encodes each rendered message once and returns the
// per-item bytes. encoding/json emits array elements with no separators
// beyond commas, so "[" + join(items, ",") + "]" is exactly
// json.Marshal(msgs) — historyArrayBody builds that body only on the paths
// that answer the full array, and one marshal pass still feeds both the
// chain and, when the caller needs it, the full response body. The delta and
// cursor-only paths (writeHistoryDelta / historyCursorFor) consume the items
// directly and never pay for the concatenation (tl2660).
func marshalHistoryItems(msgs []historyMessage) (items [][]byte, err error) {
	items = make([][]byte, len(msgs))
	for i := range msgs {
		encoded, err := json.Marshal(&msgs[i])
		if err != nil {
			return nil, err
		}
		items[i] = encoded
	}
	return items, nil
}

// historyArrayBody concatenates the per-item encodings into the
// byte-identical full-array body ("[" + join(items, ",") + "]" is exactly
// json.Marshal(msgs)). Only the full-array response paths call this
// (serve.go history, history_target.go handleExplicitHistory); the delta and
// cursor-only paths must not (tl2660 — the guard test
// TestTL2660DeltaPathsSkipArrayBody pins that).
func historyArrayBody(items [][]byte) []byte {
	var buf strings.Builder
	buf.Grow(2 + sumLens(items))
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

func sumLens(items [][]byte) int {
	total := 0
	for _, item := range items {
		total += len(item)
	}
	return total
}

// historyCursorFor computes the wire cursor for a rendered history. It is the
// single cursor authority for both the full and the delta response: a client
// that echoes it back gets a delta; a client that ignores it keeps the plain
// full-array contract.
func historyCursorFor(msgs []historyMessage) (cursor string, ok bool) {
	items, err := marshalHistoryItems(msgs)
	if err != nil {
		return "", false
	}
	chainHex := historyChain(items)
	return historyCursorValue(len(msgs), chainHex), true
}

// historyDeltaEnvelope is the ?since= response body. Messages are raw item
// encodings — the same bytes the full array embeds — so envelope and array
// responses stay field-for-field identical.
type historyDeltaEnvelope struct {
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

// writeHistoryDelta answers a delta request over an already-rendered
// history. Chain verification is the reconciliation: the client never argues
// about which events it missed — it sends the cursor the server issued last
// time, and any drift (dropped delta, rewrite, rewind, different session on
// the bound endpoint) flips to the reset full payload.
func writeHistoryDelta(w http.ResponseWriter, r *http.Request, msgs []historyMessage) {
	items, err := marshalHistoryItems(msgs)
	if err != nil {
		// Rendering failed; fall back to the plain full response rather than
		// inventing a degraded envelope.
		writeJSONCached(w, r, msgs)
		return
	}
	chainHex := historyChain(items)
	head := len(msgs)
	cursor := historyCursorValue(head, chainHex)

	// Reconcile: the client echoes the cursor the server issued last time as
	// since=<count>&prefix=<digest>. Only an exact digest match over
	// [0, since) earns the delta path; everything else — malformed cursor,
	// count past head, rewind/compact/edit drift — resets to the full list.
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
	env := historyDeltaEnvelope{
		Head:     head,
		Reset:    reset,
		Cursor:   cursor,
		Messages: make([]json.RawMessage, 0, count),
	}
	for _, item := range items[since:] {
		env.Messages = append(env.Messages, json.RawMessage(item))
	}
	w.Header().Set(historyCursorHeader, cursor)
	writeJSONCached(w, r, env)
}

// writeHistoryPayload answers a /history-shaped request over an
// already-rendered history with the endpoint's full contract: ?since=&prefix=
// earns the delta envelope (writeHistoryDelta), anything else the plain
// array body plus the cursor header — the unchanged old-client path that
// also establishes the cursor for delta-capable clients. One body of code
// keeps every serving path (foreground history, explicit-target history, and
// the gateway virtual scope through its servepool-side twin of this contract,
// tl2659) on the same cursor, per-item encoding and prefix verification, so a
// contract change can never land on one path and miss the others.
func writeHistoryPayload(w http.ResponseWriter, r *http.Request, msgs []historyMessage) {
	if r.URL.Query().Has("since") {
		writeHistoryDelta(w, r, msgs)
		return
	}
	items, err := marshalHistoryItems(msgs)
	if err != nil {
		writeJSONCached(w, r, msgs)
		return
	}
	chainHex := historyChain(items)
	w.Header().Set(historyCursorHeader, historyCursorValue(len(msgs), chainHex))
	writeBytesCached(w, r, historyArrayBody(items))
}
