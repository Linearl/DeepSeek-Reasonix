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

// historyChainMaxItems caps the chain allocation (tl2176, CodeQL
// go/allocation-size-overflow): len(items)+1 is an unbounded int expression
// feeding make, so the size is explicitly clamped before the allocation. The
// clamp is behaviorally unreachable — a rendered history carries at most
// sessionEventReplayMaxRecords (400_000, internal/agent replay limit)
// messages, far below the cap — so the chain stays byte-identical for every
// reachable input.
const historyChainMaxItems = 500_000

// historyChain returns hex digests chain[0..len(items)], where chain[0] is
// the seed and chain[i] = sha256(chain[i-1] || items[i-1]). The caller passes
// each rendered message's exact JSON encoding, which is why the chain also
// detects same-count rewrites: any byte difference anywhere in the prefix
// changes every digest after it. Inputs above historyChainMaxItems are
// clamped (see above): unreachable for real histories, safe for a hostile
// one.
func historyChain(items [][]byte) []string {
	n := len(items)
	if n > historyChainMaxItems {
		n = historyChainMaxItems
	}
	chain := make([][]byte, n+1)
	chain[0] = historyChainSeed[:]
	prev := chain[0]
	for i := 0; i < n; i++ {
		h := sha256.New()
		h.Write(prev)
		h.Write(items[i])
		prev = h.Sum(nil)
		chain[i+1] = prev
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
// per-item bytes alongside the byte-identical array body they concatenate
// into. encoding/json emits array elements with no separators beyond commas,
// so "[" + join(items, ",") + "]" is exactly json.Marshal(msgs) — one marshal
// pass feeds both the chain and the full response body.
func marshalHistoryItems(msgs []historyMessage) (items [][]byte, arrayBody []byte, err error) {
	items = make([][]byte, len(msgs))
	for i := range msgs {
		encoded, err := json.Marshal(&msgs[i])
		if err != nil {
			return nil, nil, err
		}
		items[i] = encoded
	}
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
	return items, []byte(buf.String()), nil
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
	items, _, err := marshalHistoryItems(msgs)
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
	items, _, err := marshalHistoryItems(msgs)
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
