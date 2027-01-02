package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/silenttrace"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// This file implements the windowed history paging API (Phase B1 of the
// history-pipeline refactor). HistoryPageForTab copies and converts the whole
// transcript on every request; HistorySliceForTab pages toward older history
// using the per-session display index sidecar (internal/agent
// SessionDisplayIndex) so only the returned window is read from disk and
// converted. The legacy API stays untouched for one compatibility cycle.
//
// Entry ID scheme: s<sessionFileID>:r<rewriteEpoch>:m<messageIndex>:o<subOrder>.
//   - sessionFileID is the transcript basename minus .jsonl — stable for the
//     life of the session file.
//   - rewriteEpoch is the persisted rewrite version (live) or the index
//     revision (cold, 0 when unknown). Append-only saves keep it, so entry IDs
//     of an unchanged prefix survive appends; rewrites (compaction, rewind)
//     bump it, and cursors go stale on rewrites anyway.
//   - messageIndex is the absolute provider-message index; subOrder is the
//     row number within that message's conversion (one message maps to 0..n
//     history rows: notices, planner turns, …).
//
// Cursor format: base64url(JSON{v, revision, revKnown, digest, before}).
// The cursor binds the page to the session's persisted revision + content
// digest; any save bumps the revision, so continuing with a pre-save cursor
// returns HistorySlice{Stale: true} and the frontend reloads the latest page.
// "before" is the absolute provider-message index the next page ends at
// (exclusive), which carries the intra-turn position for oversized turns:
// pages always cut at message boundaries, so concatenating pages reproduces
// the full conversion exactly — no duplication, no omission.
//
// Visible-turn mapping: the display index's AuthoredTurn is counted with
// IsUserAuthoredTurn semantics, which already excludes synthetic and steer
// user messages — exactly the desktop visible-turn rule — so an entry's
// visible turn is its AuthoredTurn (1-based; 0 = before the first turn). The
// unsaved in-memory tail of a live session is classified with the real
// resolver-based rule (isVisibleHistoryUser), matching today's behavior.

const (
	defaultHistorySliceTurns   = 12
	defaultHistorySliceEntries = 120
	defaultHistorySliceBytes   = 512 << 10
	maxHistorySliceTurns       = 500
	maxHistorySliceEntries     = 1000
	maxHistorySliceBytes       = 8 << 20

	// historyInlineRefThreshold is the field size above which a string field
	// is replaced inline by a preview + HistoryContentRef.
	historyInlineRefThreshold = 64 << 10
	// historyFieldPreviewBytes is the rune-safe inline preview kept for a
	// ref-replaced field. The full value stays retrievable via
	// HistoryContentForTab.
	historyFieldPreviewBytes = 4 << 10
	// historyContentChunkBytes is the HistoryContentForTab chunk size. Chunks
	// split on UTF-8 rune boundaries, never mid-rune.
	historyContentChunkBytes = 256 << 10

	// historySliceColdWindowBytes caps the raw transcript span one cold-path
	// page reads from disk. Inline output is still bounded by the byte budget;
	// this cap only keeps windows dense with multi-megabyte image lines from
	// reading unbounded file spans.
	historySliceColdWindowBytes = 32 << 20
	// historyLookupChunkMessages bounds the number of decoded messages retained
	// while deriving cross-page planner/todo state.
	historyLookupChunkMessages = 128
	historyDerivedCacheEntries = 4
)

// HistorySliceRequest is one page request. Cursor empty = latest page.
type HistorySliceRequest struct {
	Cursor string `json:"cursor"`
	Turns   int    `json:"turns"`   // default 12
	Entries int    `json:"entries"` // default 120
	Bytes   int    `json:"bytes"`   // inline byte budget, default 512KiB
	// BeforeTurn caps the page's newest visible turn (tl2657): the window hi
	// shrinks to the last message with turn <= BeforeTurn, so one request
	// lands on the target question. 0 = uncapped; cursor checks and budgets
	// are unaffected.
	BeforeTurn int `json:"beforeTurn,omitempty"`
}

// HistoryContentRef marks a string field that exceeded the inline threshold.
// The field carries a rune-safe preview prefix; the full value is retrievable
// in chunks via HistoryContentForTab.
type HistoryContentRef struct {
	EntryID string `json:"entryId"`
	Field   string `json:"field"` // "content", "reasoning", "submitText", "detail", "code", "summary", "archive", "toolResultError", "toolArguments", "toolSubject", "toolSummary", "toolDiff"
	Size    int    `json:"size"`
	Chunks  int    `json:"chunks"`
	// ToolCallID identifies the tool call for tool* fields.
	ToolCallID string `json:"toolCallId,omitempty"`
	// Revision/RevKnown/Digest bind the ref to the session state it was cut
	// from; a mismatch on fetch resolves to Stale.
	Revision int64  `json:"revision"`
	RevKnown bool   `json:"revKnown,omitempty"`
	Digest   string `json:"digest"`
}

// HistoryEntry is one display row in a history page.
type HistoryEntry struct {
	EntryID string `json:"entryId"`
	// Turn is the absolute visible turn the row belongs to (1-based; 0 =
	// before the first visible turn).
	Turn int `json:"turn"`
	// Order is the absolute provider-message index the row was converted
	// from; combined with the sub-order in EntryID it is strictly increasing
	// in display order.
	Order   int            `json:"order"`
	Message HistoryMessage `json:"message"`
	// Refs lists the message fields replaced by previews. Always initialized
	// so JSON encodes [] rather than null.
	Refs []HistoryContentRef `json:"refs"`
}

// HistorySlice is one page of history toward older messages.
type HistorySlice struct {
	Entries    []HistoryEntry `json:"entries"`
	NextCursor string         `json:"nextCursor"` // toward older; empty when none
	HasOlder   bool           `json:"hasOlder"`
	TotalTurns int            `json:"totalTurns"`
	StartTurn  int            `json:"startTurn"` // oldest visible turn in the page (0 when none)
	EndTurn    int            `json:"endTurn"`   // newest visible turn in the page (0 when none)
	Stale      bool           `json:"stale"`     // cursor bound to an older session revision
	Revision   int64          `json:"revision"`  // session revision the page was cut from (0 when unknown)
	// RevisionKnown and Digest expose the complete canonical identity already
	// carried by cursors. They let same-path resident frontend projections be
	// invalidated after another process advances or rewrites the session.
	RevisionKnown bool   `json:"revisionKnown,omitempty"`
	Digest        string `json:"digest,omitempty"`
	// Epoch is the rewrite epoch the page was cut under (0 for never-rewritten
	// or unknown). 任务 523: the frontend store compares it across pages so an
	// append-only save (same epoch, higher revision) keeps older-page cursors
	// valid instead of forcing a full latest-page reload mid-turn.
	Epoch int `json:"epoch,omitempty"`
	// Source: index|scan|live-index|live-fallback. Error marks a failed read
	// (empty Entries alone means a genuinely empty session).
	Source string `json:"source,omitempty"`
	Error  string `json:"error,omitempty"`
}

// HistoryContentChunk is one chunk of a ref-replaced field's full value.
type HistoryContentChunk struct {
	EntryID string `json:"entryId"`
	Field   string `json:"field"`
	Chunk   int    `json:"chunk"`
	Chunks  int    `json:"chunks"`
	Data    string `json:"data"`
	Done    bool   `json:"done"`
	Stale   bool   `json:"stale"`
}

// MarshalJSON enforces the Wails contract even for zero values: entries is
// always [], never null.
func (s HistorySlice) MarshalJSON() ([]byte, error) {
	type alias HistorySlice
	if s.Entries == nil {
		s.Entries = []HistoryEntry{}
	}
	return json.Marshal(alias(s))
}

// MarshalJSON keeps refs [] on zero values, matching the entries contract.
func (e HistoryEntry) MarshalJSON() ([]byte, error) {
	type alias HistoryEntry
	if e.Refs == nil {
		e.Refs = []HistoryContentRef{}
	}
	return json.Marshal(alias(e))
}

func emptyHistorySlice() HistorySlice { return HistorySlice{Entries: []HistoryEntry{}} }

func failedHistorySlice(message string) HistorySlice {
	return HistorySlice{Entries: []HistoryEntry{}, Error: strings.TrimSpace(message)}
}

func staleHistorySlice(revision int64, revisionKnown bool, digest string) HistorySlice {
	return HistorySlice{
		Entries:       []HistoryEntry{},
		Stale:         true,
		Revision:      revision,
		RevisionKnown: revisionKnown,
		Digest:        digest,
	}
}

func normalizeHistorySliceRequest(req HistorySliceRequest) HistorySliceRequest {
	if req.Turns <= 0 {
		req.Turns = defaultHistorySliceTurns
	}
	if req.Turns > maxHistorySliceTurns {
		req.Turns = maxHistorySliceTurns
	}
	if req.Entries <= 0 {
		req.Entries = defaultHistorySliceEntries
	}
	if req.Entries > maxHistorySliceEntries {
		req.Entries = maxHistorySliceEntries
	}
	if req.Bytes <= 0 {
		req.Bytes = defaultHistorySliceBytes
	}
	if req.Bytes > maxHistorySliceBytes {
		req.Bytes = maxHistorySliceBytes
	}
	if req.BeforeTurn < 0 {
		req.BeforeTurn = 0
	}
	return req
}

// shrinkHistoryWindowToTurn caps the page window's hi at the first message
// whose visible turn is greater than beforeTurn (tl2657); turns covers [0, hi).
func shrinkHistoryWindowToTurn(turns []int, hi, beforeTurn int) int {
	if beforeTurn <= 0 || hi <= 0 || hi > len(turns) {
		return hi
	}
	if cut := sort.Search(hi, func(i int) bool { return turns[i] > beforeTurn }); cut < hi {
		return cut
	}
	return hi
}

// applyBeforeTurnWindow applies a request's BeforeTurn cap to a slice source
// window (tl2657). It returns (hi, true) when the source cannot serve the
// target's neighbourhood and the caller must return an empty page — the
// caller's resident window is kept rather than mis-paged.
func applyBeforeTurnWindow(src *historySliceSource, hi, beforeTurn int) (int, bool) {
	shrunk := shrinkHistoryWindowToTurn(src.turns, hi, beforeTurn)
	if shrunk >= hi {
		return hi, false
	}
	if shrunk <= src.windowLo {
		return hi, true
	}
	return shrunk, false
}

// historySliceCursor is the opaque page position toward older history.
// 任务 523: v2 adds Epoch (the rewrite epoch the page was cut under). An
// append-only save keeps the epoch, so a v2 cursor survives tail growth; only
// a rewrite (compaction, rewind — the paths that bump rewriteVersion) or a
// cross-lineage identity change still voids it. v1 cursors keep the strict
// pre-save semantics.
type historySliceCursor struct {
	V        int    `json:"v"`
	Revision int64  `json:"revision"`
	RevKnown bool   `json:"revKnown"`
	Digest   string `json:"digest"`
	Before   int    `json:"before"` // next page covers messages/rows with index < Before
	Epoch    int    `json:"epoch,omitempty"`
}

func encodeHistorySliceCursor(c historySliceCursor) string {
	b, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeHistorySliceCursor(s string) (historySliceCursor, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return historySliceCursor{}, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return historySliceCursor{}, err
	}
	var c historySliceCursor
	if err := json.Unmarshal(b, &c); err != nil {
		return historySliceCursor{}, err
	}
	if c.V != 1 && c.V != 2 || c.Before < 0 {
		return historySliceCursor{}, fmt.Errorf("unsupported history cursor")
	}
	return c, nil
}

// historySliceSource is the windowed read view over one session used to cut a
// page: per-message visible turns and roles plus bounded message fetches.
type historySliceSource struct {
	sessionID  string // transcript basename minus .jsonl
	total      int    // total provider messages
	turns      []int  // turns[i] = visible turn of message i (1-based; 0 = before first turn)
	roles      []provider.Role
	totalTurns int
	revision   int64
	revKnown   bool
	digest     string
	epoch      int
	// appendOnly reports that the source is the persisted baseline plus
	// appends only (agent PersistedState.AppendOnlyTail): the prefix below any
	// cursor's Before index is byte-stable, so a same-epoch cursor stays valid
	// across tail growth (任务 523). Cold sources and ps-less fallbacks leave
	// it false and keep the strict identity match.
	appendOnly bool
	// cacheKey is non-empty only when revision+digest describe the complete
	// source (no unsaved live tail). Derived cross-page state may then be reused
	// without risking a stale completion against newly appended messages.
	cacheKey string
	// fetch returns messages [lo, hi). Implementations must copy or freshly
	// decode; callers never mutate but may retain across budget checks. Decode
	// errors are propagated all the way to the cold read instead of being
	// mistaken for an empty window and indexing past its end.
	fetch func(lo, hi int) ([]provider.Message, error)
	// windowLo is the first absolute message index the source can serve (0 for
	// full-coverage sources). 任务 836: the cold tail-window source only holds
	// the trailing window of the transcript, so cross-page lookups (planner
	// priming, todo derivation) start here instead of failing on the
	// unreachable prefix. The derived state is then the window's view — a
	// documented short-term annotation that heals once the background
	// self-heal republishes the full index and later pages hit it.
	windowLo int
	// windowBytes estimates the raw transcript span of [lo, hi); 0 means
	// unbounded-but-cheap (in-memory). Used to cap cold-path reads.
	windowBytes func(lo, hi int) int64
	// trace 收集本次切片的分相耗时（任务 451 打点）；nil 表示不记录。
	trace *historySliceTrace
}

type historyDerivedCacheEntry struct {
	ready    chan struct{}
	todoArgs map[string]string
	err      error
}

// historyDerivedCache prevents every older-page request from replaying a huge
// transcript twice to derive the same todo state. Entries are identity-bound,
// single-flight, and deliberately few; transcript bodies are never retained.
type historyDerivedCache struct {
	mu      sync.Mutex
	entries map[string]*historyDerivedCacheEntry
	order   []string
}

func (c *historyDerivedCache) todoArgs(key string, compute func() (map[string]string, error)) (map[string]string, error) {
	if key == "" {
		return compute()
	}
	c.mu.Lock()
	if entry := c.entries[key]; entry != nil {
		c.touchLocked(key)
		ready := entry.ready
		c.mu.Unlock()
		<-ready
		return entry.todoArgs, entry.err
	}
	if c.entries == nil {
		c.entries = map[string]*historyDerivedCacheEntry{}
	}
	entry := &historyDerivedCacheEntry{ready: make(chan struct{})}
	c.entries[key] = entry
	c.order = append(c.order, key)
	c.pruneLocked()
	c.mu.Unlock()

	entry.todoArgs, entry.err = compute()
	close(entry.ready)
	c.mu.Lock()
	if entry.err != nil && c.entries[key] == entry {
		// Do not retain transient I/O or decode failures. A later page request
		// should be able to retry after the underlying read model is repaired.
		delete(c.entries, key)
		for i, candidate := range c.order {
			if candidate == key {
				c.order = append(c.order[:i], c.order[i+1:]...)
				break
			}
		}
	}
	c.pruneLocked()
	c.mu.Unlock()
	return entry.todoArgs, entry.err
}

func (c *historyDerivedCache) touchLocked(key string) {
	for i, candidate := range c.order {
		if candidate == key {
			c.order = append(c.order[:i], c.order[i+1:]...)
			break
		}
	}
	c.order = append(c.order, key)
}

func (c *historyDerivedCache) pruneLocked() {
	for len(c.entries) > historyDerivedCacheEntries {
		removed := false
		for i, key := range c.order {
			entry := c.entries[key]
			if entry == nil {
				c.order = append(c.order[:i], c.order[i+1:]...)
				removed = true
				break
			}
			select {
			case <-entry.ready:
				delete(c.entries, key)
				c.order = append(c.order[:i], c.order[i+1:]...)
				removed = true
			default:
			}
			if removed {
				break
			}
		}
		if !removed {
			return
		}
	}
}

// identityMatches reports whether the cursor/ref identity describes the same
// session state as the source. Revision is normalized to 0 when unknown on
// both sides, so the comparison is exact.
func (src *historySliceSource) identityMatches(revision int64, revKnown bool, digest string) bool {
	if !revKnown {
		revision = 0
	}
	return src.revKnown == revKnown && src.revision == revision && src.digest == digest
}

// cursorMatchesPrefix reports whether a cursor still names a stable prefix of
// this source. Strict identity (same revision + digest) always matches. 任务
// 523 adds the append-only tolerance: a v2 cursor cut under the same rewrite
// epoch stays valid when only the tail grew — the persisted prefix below the
// cursor's Before index (and therefore the older page) is byte-identical, so
// failing it was what made every mid-turn "load earlier" request die with a
// stale marker. The guard set mirrors the lineage argument: same epoch (no
// rewrite landed), source is baseline+appends, and the ledger revision only
// moved forward. Cross-lineage replacements at the same path (lease handoff,
// takeover, session clear) bump the tab's session generation and rebind the
// store cursor, so they never reach this gate with a foreign cursor.
func (src *historySliceSource) cursorMatchesPrefix(cursor historySliceCursor) bool {
	if src.identityMatches(cursor.Revision, cursor.RevKnown, cursor.Digest) {
		return true
	}
	return cursor.V >= 2 && src.appendOnly && cursor.Epoch == src.epoch &&
		(!cursor.RevKnown || src.revision >= cursor.Revision)
}

// historyWindowController is the slice of *control.Controller the windowed
// live path needs. Kept as an interface assertion (like
// sessionTempFromController) so test fakes implementing control.SessionAPI
// keep working via the full-snapshot fallback.
type historyWindowController interface {
	HistoryLen() int
	HistoryWindow(start, end int) []provider.Message
	SessionPersistedState() (agent.PersistedState, bool)
}

// liveControllerBehindLedger reports that the tab controller's in-memory
// transcript provably lags the on-disk branch-meta ledger — the signature of
// an external writer (collab line, CLI, another window) appending to the same
// session file without this process seeing the writes. The live view is stale
// by construction in that state, so the caller falls back to the cold read
// (display index / transcript scan), which is authoritative.
//
// Conservative by design: an unreadable or fingerprint-less ledger keeps the
// live path (today's behaviour — nothing provably stale), and a controller
// without the windowed interface is untouched. A matching revision with a
// diverging digest means one side is lying; the disk wins, same as an older
// revision. The normal foreground session (writer == controller) keeps the
// live fast path because its baseline and the ledger advance together.
func liveControllerBehindLedger(ctrl control.SessionAPI, sessionPath string) bool {
	wc, ok := ctrl.(historyWindowController)
	if !ok {
		return false
	}
	ledger, _, err := agent.SessionContentIdentity(sessionPath)
	if err != nil || !ledger.RevisionKnown {
		return false
	}
	ps, psOK := wc.SessionPersistedState()
	if !psOK || !ps.RevisionKnown {
		// The ledger carries a CAS fingerprint the controller cannot match:
		// its memory view cannot prove it covers the persisted transcript.
		return true
	}
	if ps.Revision < ledger.Revision {
		return true
	}
	// Same revision but a diverging digest: one side is lying about content;
	// the disk is authoritative.
	return ps.Revision == ledger.Revision && ps.DigestHex != ledger.DigestHex
}

// newInMemoryHistorySliceSource builds a source by classifying a full
// in-memory snapshot with the resolver-based visible-turn rule — the same
// semantics the legacy history path uses.
func newInMemoryHistorySliceSource(sessionID string, msgs []provider.Message, resolver func(string) string, ps agent.PersistedState, psOK bool) *historySliceSource {
	turns := make([]int, len(msgs))
	roles := make([]provider.Role, len(msgs))
	turn := 0
	for i, m := range msgs {
		if isVisibleHistoryUser(m, resolver) {
			turn++
		}
		turns[i] = turn
		roles[i] = historyPersistedUserRole(m.Role, agent.IsPinnedContextRevision(m))
	}
	src := &historySliceSource{
		sessionID:  sessionID,
		total:      len(msgs),
		turns:      turns,
		roles:      roles,
		totalTurns: turn,
		fetch: func(lo, hi int) ([]provider.Message, error) {
			if lo < 0 {
				lo = 0
			}
			if hi > len(msgs) {
				hi = len(msgs)
			}
			if lo >= hi {
				return []provider.Message{}, nil
			}
			return msgs[lo:hi], nil
		},
	}
	if psOK {
		src.revision = ps.Revision
		src.revKnown = ps.RevisionKnown
		src.digest = ps.DigestHex
		src.epoch = ps.RewriteEpoch
		src.appendOnly = ps.AppendOnlyTail
	}
	return src
}

func historyDerivedSourceKey(sessionPath string, src *historySliceSource) string {
	if src == nil || strings.TrimSpace(sessionPath) == "" || strings.TrimSpace(src.digest) == "" {
		return ""
	}
	return fmt.Sprintf("%s|%t|%d|%s|%d", agent.CanonicalSessionPath(sessionPath), src.revKnown, src.revision, src.digest, src.total)
}

// coldTailHistorySource builds the 任务 836 first-paint tail-window source for
// a cold read whose display index is missing or stale. Instead of paying the
// full streaming scan or the full event-log replay before the first page can
// be cut, it decodes only the trailing window of the authoritative event log
// via LoadSessionTail — the same 20MiB first-paint window the hydrate path
// uses (831③) — and translates the window's relative indexes back into
// absolute provider-message indexes through the event index sidecar. The full
// self-heal (index scan / read-model repair) is left to the caller's
// background kick.
//
// Preconditions (any miss reports ok=false and the caller keeps the original
// synchronous path):
//   - the request is a latest-page request (cursor empty; a cursor names an
//     absolute index the window cannot serve — those keep the full path);
//   - the ledger identity is known and the event index sidecar agrees with
//     it, and the sidecar's recorded log size still matches the log on disk:
//     the window provably reaches the authoritative end;
//   - the load actually truncated (large log). Sub-threshold logs keep the
//     original path, whose full replay is already cheap — that keeps every
//     small-session behaviour byte-identical.
//
// Short-term annotations of a tail page (documented, self-healing): turn
// numbers are derived inside the window from a zero base (rows before the
// first visible user message in the window render without a turn label, and
// TotalTurns is a lower bound); planner/todo derived state covers the window
// only; the page fingerprint is the ledger identity — the same full-semantics
// pair an index page carries — so a v2 cursor cut here stays valid once the
// background self-heal republishes the index and later page requests hit it.
func coldTailHistorySource(sessionPath string, identity agent.PersistedState, identityKnown bool, resolver func(string) string, tr *historySliceTrace) (*historySliceSource, *agent.Session, bool, error) {
	if !identityKnown || strings.TrimSpace(identity.DigestHex) == "" {
		return nil, nil, false, nil
	}
	summary, ok, err := agent.SessionEventIndexSummaryOf(sessionPath)
	if err != nil || !ok || summary.MessageCount <= 0 {
		return nil, nil, false, err
	}
	// The head-index shape records no revision, so the identity binds by
	// digest alone; the listing-index shape must match on both.
	if summary.DigestHex != identity.DigestHex || (summary.RevisionKnown && summary.Revision != identity.Revision) {
		return nil, nil, false, nil
	}
	if logInfo, statErr := os.Stat(store.SessionEventLog(sessionPath)); statErr != nil || logInfo.IsDir() || logInfo.Size() != summary.LogSize {
		return nil, nil, false, nil
	}
	var sess *agent.Session
	var loadErr error
	tr.run("cold-tail-read", func() { sess, loadErr = tr.startupReads().LoadSessionTail(sessionPath) })
	if loadErr != nil {
		return nil, nil, false, loadErr
	}
	if sess == nil || !sess.TailTruncated() {
		return nil, sess, false, nil
	}
	msgs := sess.Messages
	lo := summary.MessageCount - len(msgs)
	if lo <= 0 || len(msgs) == 0 {
		return nil, sess, false, nil
	}
	epoch := int(identity.Revision)
	turns := make([]int, summary.MessageCount)
	roles := make([]provider.Role, summary.MessageCount)
	turn := 0
	for i, m := range msgs {
		if isVisibleHistoryUser(m, resolver) {
			turn++
		}
		turns[lo+i] = turn
		roles[lo+i] = historyPersistedUserRole(m.Role, agent.IsPinnedContextRevision(m))
	}
	src := &historySliceSource{
		sessionID:  strings.TrimSuffix(filepath.Base(sessionPath), ".jsonl"),
		total:      summary.MessageCount,
		turns:      turns,
		roles:      roles,
		totalTurns: turn,
		revision:   identity.Revision,
		revKnown:   true,
		digest:     identity.DigestHex,
		epoch:      epoch,
		windowLo:   lo,
		fetch: func(flo, fhi int) ([]provider.Message, error) {
			if flo < lo || fhi < flo || fhi > summary.MessageCount {
				return nil, fmt.Errorf("cold tail window [%d,%d) escapes the loaded span [%d,%d)", flo, fhi, lo, summary.MessageCount)
			}
			out := make([]provider.Message, fhi-flo)
			copy(out, msgs[flo-lo:fhi-lo])
			return out, nil
		},
	}
	// cacheKey 有意留空：尾窗页的派生状态是窗口内视角，不得进入跨页派生
	// 缓存（key 相同会污染后续全量页的 todo 状态）。
	return src, sess, true, nil
}

// historyIndexTimestampValid is the cheap file-generation guard for
// cold offset reads. Save/scan publish the index atomically after the transcript
// is complete. Equal timestamps are ambiguous on coarse filesystems, so cold
// readers verify the streamed digest before trusting offsets. The migration
// probe may accept equality because it never reads indexed content.
func historyIndexTimestampValid(indexPath, sessionPath string, transcriptInfo os.FileInfo, idx *agent.SessionDisplayIndex, verifyEqual bool) bool {
	return historyIndexTimestampValidWithReads(indexPath, sessionPath, transcriptInfo, idx, verifyEqual, nil)
}

func historyIndexTimestampValidWithReads(indexPath, sessionPath string, transcriptInfo os.FileInfo, idx *agent.SessionDisplayIndex, verifyEqual bool, reads *agent.StartupReads) bool {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(indexPath, "..") {
		return false
	}
	indexInfo, err := os.Stat(indexPath)
	if err != nil || indexInfo.IsDir() || idx == nil {
		return false
	}
	if indexInfo.ModTime().After(transcriptInfo.ModTime()) {
		return true
	}
	if !indexInfo.ModTime().Equal(transcriptInfo.ModTime()) {
		return false
	}
	if !verifyEqual {
		return true
	}
	return verifyHistoryIndexTimestampTie(indexPath, sessionPath, idx, reads)
}

func coldHistorySliceSource(sessionPath string, idx *agent.SessionDisplayIndex) *historySliceSource {
	n := idx.MessageCount
	turns := make([]int, n)
	roles := make([]provider.Role, n)
	for i, e := range idx.Entries {
		turns[i] = e.AuthoredTurn
		roles[i] = historyPersistedUserRole(e.Role, e.PinnedContextRevision)
	}
	revision := idx.Revision
	if !idx.RevisionKnown {
		revision = 0
	}
	epoch := 0
	if idx.RevisionKnown {
		epoch = int(idx.Revision)
	}
	var src *historySliceSource
	src = &historySliceSource{
		sessionID:  strings.TrimSuffix(filepath.Base(sessionPath), ".jsonl"),
		total:      n,
		turns:      turns,
		roles:      roles,
		totalTurns: idx.AuthoredTurns,
		revision:   revision,
		revKnown:   idx.RevisionKnown,
		digest:     idx.ContentDigest,
		epoch:      epoch,
		fetch: func(lo, hi int) ([]provider.Message, error) {
			if lo < 0 || hi < lo || hi > len(idx.Entries) {
				return nil, fmt.Errorf("history display index window [%d,%d) is out of range", lo, hi)
			}
			return readSessionMessagesAtOffsets(sessionPath, idx.Entries[lo:hi], src.trace.startupReads())
		},
		windowBytes: func(lo, hi int) int64 {
			if lo >= hi || hi > len(idx.Entries) {
				return 0
			}
			last := idx.Entries[hi-1]
			return last.Offset + last.Length - idx.Entries[lo].Offset
		},
	}
	src.cacheKey = historyDerivedSourceKey(sessionPath, src)
	return src
}

// readSessionMessagesAtOffsets decodes the message lines for entries, whose
// byte ranges are contiguous in the transcript, with one read.
func readSessionMessagesAtOffsets(sessionPath string, entries []agent.DisplayIndexEntry, reads *agent.StartupReads) ([]provider.Message, error) {
	out := make([]provider.Message, 0, len(entries))
	if len(entries) == 0 {
		return out, nil
	}
	f, err := os.Open(sessionPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	body := reads.IndexedReader(f)
	spanStart := entries[0].Offset
	spanEnd := entries[len(entries)-1].Offset + entries[len(entries)-1].Length
	spanLength := spanEnd - spanStart
	if spanLength < 0 {
		return nil, fmt.Errorf("invalid history display index span")
	}
	if spanLength <= historySliceColdWindowBytes {
		buf := make([]byte, int(spanLength))
		if _, err := body.ReadAt(buf, spanStart); err != nil {
			return nil, err
		}
		for _, e := range entries {
			start := e.Offset - spanStart
			end := start + e.Length
			if start < 0 || end < start || end > int64(len(buf)) {
				return nil, fmt.Errorf("history display index line %d escapes fetched span", e.Index)
			}
			var m provider.Message
			if err := json.Unmarshal(buf[int(start):int(end)], &m); err != nil {
				return nil, fmt.Errorf("decode session transcript line %d: %w", e.Index, err)
			}
			out = append(out, m)
		}
		return out, nil
	}
	// A legitimate historical record may exceed the normal 32MiB page span.
	// Decode it directly from a bounded section so the read path does not first
	// allocate and copy a second full record-sized byte slice.
	for _, e := range entries {
		var m provider.Message
		dec := json.NewDecoder(io.NewSectionReader(body, e.Offset, e.Length))
		if err := dec.Decode(&m); err != nil {
			return nil, fmt.Errorf("decode oversized session transcript line %d: %w", e.Index, err)
		}
		out = append(out, m)
	}
	return out, nil
}

// historySessionLooksEventFormat reports whether the transcript is a legacy
// event-record log rather than a provider-message transcript: event records
// carry kind/type and no role.
func historySessionLooksEventFormat(path string) bool {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(path, "..") {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	line, err := bufio.NewReaderSize(f, 1<<20).ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		// Legacy event headers are tiny. A megabyte first record is a provider
		// message or malformed input, neither of which needs event probing.
		return false
	}
	if len(line) == 0 || err != nil && len(line) == 0 {
		return false
	}
	var probe struct {
		Role provider.Role `json:"role"`
		Kind string        `json:"kind"`
		Type string        `json:"type"`
	}
	if err := json.Unmarshal(line, &probe); err != nil {
		return false
	}
	return probe.Role == "" && (probe.Kind != "" || probe.Type != "")
}

func historyWindowContainsTodoWrite(msgs []provider.Message) bool {
	for _, msg := range msgs {
		for _, call := range msg.ToolCalls {
			if call.Name == "todo_write" {
				return true
			}
		}
	}
	return false
}

// countRoleBefore counts messages with role in [0, lo).
func countRoleBefore(roles []provider.Role, lo int, role provider.Role) int {
	if lo > len(roles) {
		lo = len(roles)
	}
	count := 0
	for i := range lo {
		if roles[i] == role {
			count++
		}
	}
	return count
}

// extendHistoryToolResults fills in tool results for window tool calls whose
// result message lies past the window's newer edge (an intra-turn page cut),
// so tool-call summaries match the full-conversion output. It keeps no result
// body except one whose call is actually visible, but deliberately scans past
// arbitrary non-tool traffic: correctness cannot depend on a result arriving
// within a guessed distance.
func extendHistoryToolResults(src *historySliceSource, window []provider.Message, hi int, toolResults map[string]provider.Message) error {
	var want map[string]bool
	for _, m := range window {
		for _, tc := range m.ToolCalls {
			if tc.ID == "" {
				continue
			}
			if _, ok := toolResults[tc.ID]; ok {
				continue
			}
			if want == nil {
				want = map[string]bool{}
			}
			want[tc.ID] = true
		}
	}
	if len(want) == 0 {
		return nil
	}
	for i := hi; i < src.total && len(want) > 0; i++ {
		if src.roles[i] != provider.RoleTool {
			continue
		}
		msgs, err := src.fetch(i, i+1)
		if err != nil {
			return err
		}
		if len(msgs) != 1 {
			return fmt.Errorf("tool result window length %d, want 1", len(msgs))
		}
		m := msgs[0]
		if m.ToolCallID != "" && want[m.ToolCallID] {
			toolResults[m.ToolCallID] = m
			delete(want, m.ToolCallID)
		}
	}
	return nil
}

// forEachHistorySourceChunk decodes a bounded contiguous message window at a
// time. It is the common primitive for the cross-page lookups below; callers
// retain only their derived state, never the full transcript. Sources with a
// windowLo prefix (任务 836 cold tail windows) start at windowLo: the
// unreachable prefix is skipped rather than fetched, and the derived state
// covers the window the source can actually serve.
func forEachHistorySourceChunk(src *historySliceSource, end int, visit func([]provider.Message) error) error {
	if end > src.total {
		end = src.total
	}
	for lo := max(src.windowLo, 0); lo < end; lo += historyLookupChunkMessages {
		hi := min(lo+historyLookupChunkMessages, end)
		msgs, err := src.fetch(lo, hi)
		if err != nil {
			return err
		}
		if len(msgs) != hi-lo {
			return fmt.Errorf("history lookup window length %d, want %d", len(msgs), hi-lo)
		}
		if err := visit(msgs); err != nil {
			return err
		}
	}
	return nil
}

// historyTodoArgsForSource derives completed todo state in two bounded passes:
// first discover successful calls anywhere in the transcript, then replay the
// todo stream. The legacy converter does the same work over an in-memory
// slice; doing it here prevents a page cut from displaying stale todo items.
func historyTodoArgsForSource(src *historySliceSource) (map[string]string, error) {
	successful := map[string]bool{}
	if err := forEachHistorySourceChunk(src, src.total, func(msgs []provider.Message) error {
		for _, msg := range msgs {
			if msg.Role == provider.RoleTool && msg.ToolCallID != "" && !historyToolResultFailed(msg.Content) {
				successful[msg.ToolCallID] = true
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	state := newHistoryTodoArgsState(successful)
	if err := forEachHistorySourceChunk(src, src.total, func(msgs []provider.Message) error {
		for _, msg := range msgs {
			state.Consume(msg)
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return state.Out, nil
}

// primeHistoryPlannerState consumes the non-rendered prefix so planner
// displays remain FIFO per duplicated user text and an interrupt's canonical
// suppression crosses page boundaries exactly as in a full conversion.
func primeHistoryPlannerState(src *historySliceSource, state *historyMessageConvertState, end int, resolver func(string) string) error {
	if end <= 0 || state.PlannerQueuesEmpty() {
		return nil
	}
	return forEachHistorySourceChunk(src, end, func(msgs []provider.Message) error {
		for _, msg := range msgs {
			state.ConsumeHistoryPlannerState(msg, resolver)
		}
		return nil
	})
}

// newHistoryEntry builds one entry, replacing oversized string fields with
// preview + ref. entryID is the fully-built entry ID (message- or row-form).
func newHistoryEntry(src *historySliceSource, entryID string, msgIndex, sub int, row HistoryMessage) HistoryEntry {
	entry := HistoryEntry{
		EntryID: entryID,
		Turn:    src.turns[msgIndex],
		Order:   msgIndex,
		Message: row,
		Refs:    []HistoryContentRef{},
	}
	addRef := func(field, toolCallID string, size, chunks int) {
		entry.Refs = append(entry.Refs, HistoryContentRef{
			EntryID:    entryID,
			Field:      field,
			Size:       size,
			Chunks:     chunks,
			ToolCallID: toolCallID,
			Revision:   src.revision,
			RevKnown:   src.revKnown,
			Digest:     src.digest,
		})
	}
	m := &entry.Message
	m.Content = truncateHistoryField(m.Content, "content", "", addRef)
	m.Reasoning = truncateHistoryField(m.Reasoning, "reasoning", "", addRef)
	m.SubmitText = truncateHistoryField(m.SubmitText, "submitText", "", addRef)
	m.Detail = truncateHistoryField(m.Detail, "detail", "", addRef)
	m.Code = truncateHistoryField(m.Code, "code", "", addRef)
	m.Summary = truncateHistoryField(m.Summary, "summary", "", addRef)
	m.Archive = truncateHistoryField(m.Archive, "archive", "", addRef)
	m.ToolResultError = truncateHistoryField(m.ToolResultError, "toolResultError", "", addRef)
	for i := range m.ToolCalls {
		tc := &m.ToolCalls[i]
		tc.Arguments = truncateHistoryField(tc.Arguments, "toolArguments", tc.ID, addRef)
		tc.Subject = truncateHistoryField(tc.Subject, "toolSubject", tc.ID, addRef)
		tc.Summary = truncateHistoryField(tc.Summary, "toolSummary", tc.ID, addRef)
		tc.Diff = truncateHistoryField(tc.Diff, "toolDiff", tc.ID, addRef)
	}
	return entry
}

// truncateHistoryField replaces value with a rune-safe preview and registers
// a content ref when it exceeds the inline threshold.
func truncateHistoryField(value, field, toolCallID string, addRef func(field, toolCallID string, size, chunks int)) string {
	if len(value) <= historyInlineRefThreshold {
		return value
	}
	addRef(field, toolCallID, len(value), historyContentChunkCount(value))
	return clipStringBytes(value, historyFieldPreviewBytes)
}

// inlineBytes approximates the JSON payload contributed by the entry's inline
// string fields (post-truncation), for the byte budget.
func (e HistoryEntry) inlineBytes() int {
	m := e.Message
	n := len(m.Content) + len(m.Detail) + len(m.Code) + len(m.SubmitText) +
		len(m.Reasoning) + len(m.Summary) + len(m.Archive) + len(m.ToolResultError) +
		len(m.ToolCallID) + len(m.ToolName) + len(m.Role)
	for _, tc := range m.ToolCalls {
		n += len(tc.Arguments) + len(tc.Subject) + len(tc.Summary) + len(tc.Diff) + len(tc.ID) + len(tc.Name)
	}
	return n
}

// historyWindowWithPersistedTimes overlays the persisted wall-clock time of the
// window's user messages onto a copy, so the transcript can show when a message
// was sent. Times come from the bounded tail read (task 123): the window is the
// newest page, so its messages are the newest records of an append-only event
// log and are matched by id inside a few megabytes. A message whose id is not
// in that span keeps CreatedAt == 0 and the display omits its timestamp — that
// is deliberate, because the alternative (replaying the whole session log for
// the full user list) cost the measured 4.0 s of a 5.0 s startup on a 146 MiB
// log. historyTimeOverlayFullLookupEnabled() restores that behaviour for comparison.
func historyWindowWithPersistedTimes(msgs []provider.Message, sessionPath string, userOffset int) []provider.Message {
	if len(msgs) == 0 || strings.TrimSpace(sessionPath) == "" {
		return msgs
	}
	needsPersistedTime := false
	for _, msg := range msgs {
		if msg.CreatedAt <= 0 && agent.IsUserAuthoredTurnMessage(msg) {
			needsPersistedTime = true
			break
		}
	}
	if !needsPersistedTime {
		return msgs
	}
	if historyTimeOverlayFullLookupEnabled() {
		return historyWindowWithPersistedTimesFullLookup(msgs, sessionPath, userOffset)
	}
	times := persistedUserTimesForWindow(sessionPath)
	if len(times) == 0 {
		return msgs
	}
	var out []provider.Message
	for i := range msgs {
		msg := msgs[i]
		if msg.CreatedAt > 0 || msg.Role != provider.RoleUser || agent.IsPinnedContextRevision(msg) {
			continue
		}
		id := strings.TrimSpace(msg.ID)
		at, found := times[id]
		if id == "" || !found || at <= 0 {
			continue
		}
		if out == nil {
			out = append([]provider.Message(nil), msgs...)
		}
		out[i].CreatedAt = at
	}
	if out == nil {
		return msgs
	}
	return out
}

// historyWindowWithPersistedTimesFullLookup is the pre-task-123 form: it reads
// the session's whole user-message list (full log replay) and aligns it with the
// window by ordinal. Kept behind historyTimeOverlayFullLookupEnabled() as a retreat; the
// ordinal alignment is also what makes it fragile for windows that are not the
// newest page, which the id-keyed tail read avoids entirely.
func historyWindowWithPersistedTimesFullLookup(msgs []provider.Message, sessionPath string, userOffset int) []provider.Message {
	tr := silenttrace.BeginSilentLoader("history_time_overlay_full_lookup", sessionPath)
	users, err := agent.LoadSessionUserMessages(sessionPath)
	if err != nil {
		tr.Finish(err, -1)
		return msgs
	}
	tr.Finish(nil, len(users))
	if len(users) <= userOffset {
		return msgs
	}
	out := append([]provider.Message(nil), msgs...)
	userIndex := userOffset
	for i := range out {
		if out[i].Role != provider.RoleUser || agent.IsPinnedContextRevision(out[i]) {
			continue
		}
		if userIndex >= len(users) {
			break
		}
		user := users[userIndex]
		userIndex++
		if out[i].CreatedAt <= 0 && !user.At.IsZero() {
			out[i].CreatedAt = user.At.UnixMilli()
		}
	}
	return out
}

// historyContentChunkCount returns the number of rune-aligned ≤256KiB chunks
// for s. The empty string is one empty chunk.
func historyContentChunkCount(s string) int {
	if len(s) == 0 {
		return 1
	}
	chunks := 0
	for off := 0; off < len(s); chunks++ {
		off = historyContentChunkEnd(s, off)
	}
	return chunks
}

// historyContentChunkEnd returns the end offset of the chunk starting at off:
// off+256KiB backed off to a rune boundary.
func historyContentChunkEnd(s string, off int) int {
	end := off + historyContentChunkBytes
	if end >= len(s) {
		return len(s)
	}
	for end > off && !utf8.RuneStart(s[end]) {
		end--
	}
	return end
}

// historyContentChunkAt returns chunk index (0-based) of s and the total
// chunk count, splitting on rune boundaries.
func historyContentChunkAt(s string, index int) (string, int) {
	chunks := historyContentChunkCount(s)
	if index < 0 {
		index = 0
	}
	off := 0
	for i := 0; i < index && off < len(s); i++ {
		off = historyContentChunkEnd(s, off)
	}
	if off >= len(s) {
		return "", chunks
	}
	return s[off:historyContentChunkEnd(s, off)], chunks
}

// parseHistoryEntryID parses s<id>:r<epoch>:m<msgIndex>:o<sub> and the legacy
// event-format s<id>:r<epoch>:e<row>:o0 form.
func parseHistoryEntryID(entryID string) (msgIndex, sub, legacyRow int, ok bool) {
	legacyRow = -1
	parts := strings.Split(entryID, ":")
	if len(parts) != 4 {
		return 0, 0, -1, false
	}
	if _, err := fmt.Sscanf(parts[2], "m%d", &msgIndex); err == nil {
		if _, err := fmt.Sscanf(parts[3], "o%d", &sub); err != nil {
			return 0, 0, -1, false
		}
		return msgIndex, sub, -1, true
	}
	if _, err := fmt.Sscanf(parts[2], "e%d", &legacyRow); err == nil {
		return 0, 0, legacyRow, true
	}
	return 0, 0, -1, false
}

func entryIDSession(entryID string) string {
	rest := strings.SplitN(entryID, ":", 2)
	if len(rest) != 2 {
		return ""
	}
	return strings.TrimPrefix(rest[0], "s")
}

// historyEntryFieldValue reads one field of a converted row by ref field name.
func historyEntryFieldValue(m *HistoryMessage, field, toolCallID string) (string, bool) {
	switch field {
	case "content":
		return m.Content, true
	case "reasoning":
		return m.Reasoning, true
	case "submitText":
		return m.SubmitText, true
	case "detail":
		return m.Detail, true
	case "code":
		return m.Code, true
	case "summary":
		return m.Summary, true
	case "archive":
		return m.Archive, true
	case "toolResultError":
		return m.ToolResultError, true
	case "toolArguments", "toolSubject", "toolSummary", "toolDiff":
		for i := range m.ToolCalls {
			if m.ToolCalls[i].ID != toolCallID {
				continue
			}
			switch field {
			case "toolArguments":
				return m.ToolCalls[i].Arguments, true
			case "toolSubject":
				return m.ToolCalls[i].Subject, true
			case "toolSummary":
				return m.ToolCalls[i].Summary, true
			case "toolDiff":
				return m.ToolCalls[i].Diff, true
			}
		}
		return "", false
	}
	return "", false
}

// --- Legacy event-format paging -------------------------------------------

// coldEventHistorySlice pages a legacy event-record session. The decode
// streams the file once per request (constant memory); only ancient sessions
// take this path.
func coldEventHistorySlice(sessionPath string, info os.FileInfo, req HistorySliceRequest) (HistorySlice, error) {
	messages, ok, err := previewEventSessionMessages(sessionPath)
	if err != nil || !ok {
		return emptyHistorySlice(), err
	}
	digest := fmt.Sprintf("event:%d:%d", info.Size(), info.ModTime().UnixNano())
	src := &historySliceSource{
		sessionID: strings.TrimSuffix(filepath.Base(sessionPath), ".jsonl"),
		digest:    digest,
	}
	return pageHistoryEventRows(src, messages, req), nil
}

// pageHistoryEventRows cuts a page from already-converted rows (legacy event
// format). Row indexes play the role of message indexes; every row is its own
// group. Turns count user rows, 1-based.
func pageHistoryEventRows(src *historySliceSource, rows []HistoryMessage, req HistorySliceRequest) HistorySlice {
	cursor, err := decodeHistorySliceCursor(req.Cursor)
	hasCursor := req.Cursor != "" && err == nil
	if hasCursor && src.digest != cursor.Digest {
		return staleHistorySlice(0, false, src.digest)
	}
	hi := len(rows)
	if hasCursor && cursor.Before < hi {
		hi = cursor.Before
	}
	// Visible turn per row.
	turns := make([]int, len(rows))
	turn := 0
	for i, r := range rows {
		if r.Role == "user" {
			turn++
		}
		turns[i] = turn
	}
	src.turns = turns
	src.totalTurns = turn
	src.total = len(rows)
	page := HistorySlice{Entries: []HistoryEntry{}, TotalTurns: turn, Digest: src.digest}
	if hi <= 0 {
		return page
	}
	// tl2657: cap the window at the target turn before the turn budget cuts.
	hi = shrinkHistoryWindowToTurn(turns, hi, req.BeforeTurn)
	if hi <= 0 {
		return page
	}
	newestTurn := turns[hi-1]
	oldestTurn := 0
	if newestTurn > 0 {
		oldestTurn = max(newestTurn-req.Turns+1, 1)
	}
	candidateLo := sort.Search(hi, func(i int) bool { return turns[i] >= oldestTurn })
	if oldestTurn <= 1 {
		candidateLo = 0
	}
	// Suffix cut: walk backward from the newest row, keeping whole rows until
	// a budget is reached; always keep the newest row so a single oversized
	// row still makes progress.
	kept := make([]HistoryEntry, 0, req.Entries)
	entryCount, byteCount := 0, 0
	lo := hi
	for i := hi - 1; i >= candidateLo; i-- {
		entry := newHistoryEntry(src, fmt.Sprintf("s%s:r0:e%d:o0", src.sessionID, i), i, 0, rows[i])
		b := entry.inlineBytes()
		if len(kept) > 0 && (entryCount+1 > req.Entries || byteCount+b > req.Bytes) {
			break
		}
		kept = append(kept, entry)
		entryCount++
		byteCount += b
		lo = i
	}
	for _, e := range slices.Backward(kept) {
		page.Entries = append(page.Entries, e)
	}
	for _, e := range page.Entries {
		if e.Turn <= 0 {
			continue
		}
		if page.StartTurn == 0 || e.Turn < page.StartTurn {
			page.StartTurn = e.Turn
		}
		if e.Turn > page.EndTurn {
			page.EndTurn = e.Turn
		}
	}
	page.HasOlder = lo > 0
	if page.HasOlder {
		page.NextCursor = encodeHistorySliceCursor(historySliceCursor{V: 1, Digest: src.digest, Before: lo})
	}
	return page
}

// historySessionIndexOnDiskValid reports whether the on-disk display index
// loads and describes the current transcript file size. The size guard is the
// Phase A stale-anchor rule: append-only saves leave the .jsonl anchor behind
// the canonical transcript, and the reverse (a rewritten anchor with an old
// index) must not be sliced by stale offsets either.
func historySessionIndexOnDiskValid(sessionPath string) bool {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(sessionPath, "..") {
		return false
	}
	indexPath := store.SessionDisplayIndex(sessionPath)
	idx, err := agent.LoadSessionDisplayIndex(indexPath)
	if err != nil {
		return false
	}
	info, err := os.Stat(sessionPath)
	if err != nil {
		return false
	}
	if idx.TranscriptSize != info.Size() || !historyIndexTimestampValid(indexPath, sessionPath, info, idx, false) {
		return false
	}
	identity, known, err := agent.SessionContentIdentity(sessionPath)
	if err != nil {
		return false
	}
	if !known {
		return !idx.RevisionKnown
	}
	return agent.ValidateSessionDisplayIndex(idx, identity.Revision, identity.RevisionKnown, identity.Digest, info.Size())
}
