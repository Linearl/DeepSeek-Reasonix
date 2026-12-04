package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"sync"
	"time"

	"reasonix/internal/provider"
)

const (
	// A half-written last line is usually another writer mid-append: re-stat a
	// few times before calling the tail torn.
	sessionEventLogTornRetries    = 3
	sessionEventLogTornRetryDelay = 50 * time.Millisecond
)

type sessionEventLogNode struct {
	id, parent, head, writer, turn string
	offset                         int64
	at                             time.Time
	msg                            provider.Message
	digest                         string
}

type sessionEventLogTurn struct {
	turn, leaf, writer string
	preserveUser       bool
	at                 time.Time
}

type sessionEventLogCompaction struct {
	coveredLeaf  string
	coveredCount int
	prefixHash   string
	at           time.Time
}

type sessionEventLogHead struct {
	id, kind, name, parentHead, forkFrom, writer, leaf string
	system                                             *provider.Message
	createdAt, lastActivity                            time.Time
	lastOffset                                         int64
	retired                                            bool
	compaction                                         *sessionEventLogCompaction
	openTurn                                           *sessionEventLogTurn
}

type sessionEventLogWriter struct {
	id, hostname    string
	pid             int
	leaseGeneration uint64
	lastActivity    time.Time
}

// sessionEventLogState is the replayed graph: every node, every head, and the
// overlays (patches, redactions) that materialize applies on read.
type sessionEventLogState struct {
	// mu guards the graph against concurrent readers while replayFrom
	// mutates it in place (task 239 B1-2 follow-up: the state now lives in the
	// shared cache and can be reached by more than one goroutine — audit H1-1).
	// Writers take Lock for the whole incremental replay; readers outside the
	// replay path take RLock via snapshotNodes (or their own RLock).
	mu              sync.RWMutex
	path            string
	generation      int64
	upgradedFrom    int
	nodes           map[string]*sessionEventLogNode
	heads           map[string]*sessionEventLogHead
	headOrder       []string
	patches         map[string]provider.Message
	redactions      map[string]provider.Message
	writers         map[string]*sessionEventLogWriter
	selected        string
	orphans         []string
	records         int
	collectionItems int
	size            int64
	lastGoodEnd     int64
	damaged         bool
	holes           int // unreadable lines skipped between good entries
	// repairRotated marks that the manual repair (CompactSessionFile) retired
	// stale concurrent heads and therefore needs a forced rotation to drop
	// their bytes; false when no heads were retired (SaveRewriteCompact's own
	// maintainDAGLog already rotates when needed, and an unconditional second
	// rotation would bump the generation twice for 921's dead-session fixture).
	repairRotated bool
	// tailTruncated marks a state replayed from a trailing window of a large log
	// instead of from the beginning: the chain is complete only from windowStart
	// onwards, and the reader must page the earlier history in. It is never set
	// by a full replay, so callers can treat it as the honest "this is not the
	// whole transcript" signal.
	tailTruncated bool
	windowStart   int64
}

func newSessionEventLogState(path string) *sessionEventLogState {
	st := &sessionEventLogState{
		path:       path,
		nodes:      map[string]*sessionEventLogNode{},
		heads:      map[string]*sessionEventLogHead{},
		patches:    map[string]provider.Message{},
		redactions: map[string]provider.Message{},
		writers:    map[string]*sessionEventLogWriter{},
	}
	st.heads[SessionMainHead] = &sessionEventLogHead{id: SessionMainHead, kind: HeadKindMain}
	st.headOrder = []string{SessionMainHead}
	return st
}

// eventLogFoldCheckpointEnabled reads the task-308-O2 gate (REASONIX_DAG_FOLD_
// CHECKPOINT=1), the same env-switch precedent as REASONIX_MCP_NO_REUSE;
// default off.
func eventLogFoldCheckpointEnabled() bool {
	return os.Getenv("REASONIX_EVENT_LOG_FOLD_CHECKPOINT") == "1"
}

// replaySessionEventLogFromCheckpoint restores the state from the fold checkpoint
// and replays only the trailing window from its offset. ok=false on any
// mismatch (gate off, missing/torn checkpoint, offset out of range, replay
// error) and the caller falls back to the full replay.
func replaySessionEventLogFromCheckpoint(ctx context.Context, path string, limits sessionReplayLimits) (*sessionEventLogState, bool) {
	if !eventLogFoldCheckpointEnabled() {
		return nil, false
	}
	snap, ok := loadEventLogCheckpoint(path)
	if !ok {
		return nil, false
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, false
	}
	if err := eventLogCheckpointUsable(snap, path, sessionEventLogSchemaVersion, info.Size()); err != nil {
		return nil, false
	}
	st := snap.restoreState(path)
	if err := st.replayFrom(ctx, st.lastGoodEnd, limits); err != nil {
		return nil, false
	}
	slog.Info("agent: event log checkpoint hit", "path", path, "offset", st.lastGoodEnd)
	return st, true
}

// replaySchema2EventLog decodes a schema-2 log. Decoding stops at the first entry
// that fails to parse (damaged=true, lastGoodEnd set); an unsupported schema
// or entry type is a hard error because a newer writer owns the log.
func replaySchema2EventLog(ctx context.Context, path string, limits sessionReplayLimits) (*sessionEventLogState, error) {
	limits = limitsForSessionLog(path, limits)
	// Task 308-O2: checkpoint-first — restore the replayed state from the fold
	// checkpoint and replay only the trailing window from its offset. Any
	// mismatch falls back to the full replay below, so the checkpoint only
	// ever saves work.
	if st, ok := replaySessionEventLogFromCheckpoint(ctx, path, limits); ok {
		return st, nil
	}
	st := newSessionEventLogState(path)
	if err := st.replayFrom(ctx, 0, limits); err != nil {
		return st, err
	}
	// Self-seeding: after a successful full replay of a session whose head
	// carries a compaction fold, persist the checkpoint so the NEXT cold read
	// takes the fast path. Failures are silent — the checkpoint is an
	// optimization, never a dependency.
	if eventLogFoldCheckpointEnabled() {
		if head := st.heads[st.selectedHead()]; head != nil && head.compaction != nil {
			if snap := snapshotFromState(st, head.compaction.prefixHash); snap != nil {
				_ = saveEventLogCheckpoint(path, snap)
			}
		}
	}
	for attempt := 0; st.damaged && attempt < sessionEventLogTornRetries; attempt++ {
		time.Sleep(sessionEventLogTornRetryDelay)
		info, err := os.Stat(path)
		if err != nil || info.Size() <= st.size {
			break
		}
		st.damaged = false
		if err := st.replayFrom(ctx, st.lastGoodEnd, limits); err != nil {
			return st, err
		}
	}
	return st, nil
}

// errSessionEventLogTailUnavailable reports that a trailing-window replay could not be
// produced, so the caller falls back to a full replay rather than showing a
// partial transcript as if it were complete.
var errSessionEventLogTailUnavailable = errors.New("session: trailing-window replay unavailable")

// replaySessionEventLogTail replays only the last windowBytes of a schema-2 log.
//
// Opening a large session replayed every entry ever written, which is what turned
// a 467 MiB log (100k+ entries, 3880 messages) into a ~19s stall before the first
// paint; the materialize step that follows costs milliseconds, so the decode is
// the whole cost. History is append-only and the reader pages older history in
// separately, so the first paint only needs the tail. Entries whose parent lies
// outside the window are recorded as orphans by applyMessage, which is exactly the
// partial-chain state a window produces.
//
// Any doubt - an unaligned window, a window with no messages, a decode error -
// returns errSessionEventLogTailUnavailable so the caller can fall back to the full
// replay instead of presenting a truncated transcript as the whole one.
func replaySessionEventLogTail(ctx context.Context, path string, windowBytes int64, limits sessionReplayLimits) (*sessionEventLogState, error) {
	limits = limitsForSessionLog(path, limits)
	start, ok := sessionEventLogTailWindowStart(path, windowBytes)
	if !ok {
		return nil, errSessionEventLogTailUnavailable
	}
	st := newSessionEventLogState(path)
	st.tailTruncated = true
	st.windowStart = start
	if err := st.replayFrom(ctx, start, limits); err != nil {
		return nil, errSessionEventLogTailUnavailable
	}
	if len(st.nodes) == 0 || st.damaged {
		return nil, errSessionEventLogTailUnavailable
	}
	return st, nil
}

// sessionEventLogTailWindowStart returns a restart offset that leaves at least
// windowBytes at the end of the log, snapped back to a line boundary: schema-2
// entries are one JSON object per line, so the byte after a newline is a legal
// restart point. ok=false means the file is not large enough to be worth a window
// (or could not be inspected), and the caller replays it whole.
//
// 任务 831②/③: the snap scans backwards from the cut instead of forward with a
// fixed probe, for two fixture-proven reasons. A single oversized entry — a
// large tool result, a big paste — is one JSON line longer than any fixed
// forward probe, so the probe found no newline inside one line and disabled the
// window outright. And when the cut lands inside the log's last line, the
// forward snap's only newline is the file terminator, producing an empty window
// that falls back to the full replay anyway. Snapping backwards keeps the
// window at least windowBytes and always aligned, at the cost of including at
// most one extra line.
func sessionEventLogTailWindowStart(path string, windowBytes int64) (int64, bool) {
	if windowBytes <= 0 {
		return 0, false
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() <= windowBytes {
		return 0, false
	}
	cut := info.Size() - windowBytes
	// Scan left from the cut for the nearest newline; the byte after it starts
	// a window that is at least windowBytes wide and aligned to an entry
	// boundary. Entries are one JSON object per line, so the line containing
	// the cut contributes at most one extra entry of overlap.
	const scanChunk = 64 << 10
	buf := make([]byte, scanChunk)
	for offset := cut; offset > 0; {
		chunkStart := offset - scanChunk
		if chunkStart < 0 {
			chunkStart = 0
		}
		n, readErr := f.ReadAt(buf[:offset-chunkStart], chunkStart)
		if n > 0 {
			if idx := bytes.LastIndexByte(buf[:n], '\n'); idx >= 0 {
				start := chunkStart + int64(idx) + 1
				if start > 0 && start < info.Size() {
					return start, true
				}
				return 0, false
			}
		}
		if readErr != nil {
			break
		}
		offset = chunkStart
	}
	return 0, false
}

// replayFrom applies every entry from byte offset from to the end of the log.
// Callers use it for the initial pass and for incremental tail reads.
func (st *sessionEventLogState) replayFrom(ctx context.Context, from int64, limits sessionReplayLimits) error {
	// H1-1: the whole incremental replay mutates the graph in place; hold the
	// write lock so concurrent readers (snapshotNodes) never see a half-applied
	// entry set.
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.replayFromLocked(ctx, from, limits)
}

// replayFromLocked is the replayFrom body without the write lock, for callers
// that already hold st.mu. The only one is resumePastTornLine: the decoder
// hits an unreadable line mid-replay and continues past it inside the same
// locked pass — going through replayFrom there would take st.mu a second time
// and deadlock, because sync.RWMutex is not reentrant (P19 遗留③: any log with
// complete entries behind a torn line hung the replay forever).
func (st *sessionEventLogState) replayFromLocked(ctx context.Context, from int64, limits sessionReplayLimits) error {
	// Size the byte budget to the file before deciding anything about it. The budget exists so a
	// damaged log cannot exhaust memory while decoding, and the size is known here - refusing an
	// oversize log instead of sizing to it left sessions that were fractions of a percent over
	// the default permanently unopenable (task 104). Applied at every entry that has a path, so
	// no caller has to remember; the record, message and collection caps are untouched and the
	// adaptive allowance keeps its own 1 GiB ceiling.
	limits = limitsForSessionLog(st.path, limits)
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := os.Open(st.path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	st.size = info.Size()
	if st.size > limits.maxBytes {
		return sessionReplayLimitError(st.path, "encoded_bytes", st.size, limits.maxBytes)
	}
	if from > 0 {
		if _, err := f.Seek(from, io.SeekStart); err != nil {
			return err
		}
	}
	limited := &io.LimitedReader{R: &contextReader{ctx: ctx, reader: f}, N: limits.maxBytes + 1 - from}
	dec := json.NewDecoder(limited)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var e sessionEventLogEntry
		if err := dec.Decode(&e); err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			if limited.N == 0 {
				return sessionReplayLimitError(st.path, "encoded_bytes", limits.maxBytes+1, limits.maxBytes)
			}
			if errors.Is(err, io.EOF) {
				return nil
			}
			return st.resumePastTornLine(ctx, limits)
		}
		if e.SchemaVersion != sessionEventLogSchemaVersion {
			return fmt.Errorf("decode session event log %s: unsupported schema version %d", st.path, e.SchemaVersion)
		}
		if st.records >= limits.maxRecords {
			return sessionReplayLimitError(st.path, "event_records", int64(st.records+1), int64(limits.maxRecords))
		}
		offset := from + dec.InputOffset()
		ok, err := st.apply(ctx, e, offset, limits)
		if err != nil {
			return err
		}
		if !ok {
			st.damaged = true
			return nil
		}
		st.records++
		st.lastGoodEnd = offset
	}
}

// apply folds one entry into the state. ok=false marks an undecodable entry
// (the replay stops there); err is reserved for hard errors and budget limits.
func (st *sessionEventLogState) apply(ctx context.Context, e sessionEventLogEntry, offset int64, limits sessionReplayLimits) (bool, error) {
	switch e.Type {
	case sessionEventLogTypeLog:
		st.generation = e.Generation
		st.upgradedFrom = e.UpgradedFrom
	case sessionEventLogTypeMessage:
		return st.applyMessage(ctx, e, offset, limits)
	case sessionEventLogTypePatch, sessionEventLogTypeSystem, sessionEventLogTypeRedact, sessionEventLogTypeWriter:
		return st.applyOverlay(ctx, e, limits)
	case sessionEventLogTypeFork, sessionEventLogTypeRewind, sessionEventLogTypeSelect, sessionEventLogTypeRename, sessionEventLogTypeRetire,
		sessionEventLogTypeTurnBegin, sessionEventLogTypeTurnEnd, sessionEventLogTypeCompaction:
		return st.applyHeadMarker(e, offset), nil
	case sessionEventLogTypeCheckpoint:
	default:
		return false, fmt.Errorf("decode session event log %s: unsupported entry type %q", st.path, e.Type)
	}
	return true, nil
}

func (st *sessionEventLogState) applyMessage(ctx context.Context, e sessionEventLogEntry, offset int64, limits sessionReplayLimits) (bool, error) {
	if e.ID == "" {
		return false, nil
	}
	m, ok, err := st.decodeOne(ctx, e.Msgs, limits)
	if err != nil || !ok {
		return ok, err
	}
	m.ID = e.ID
	if _, dup := st.nodes[e.ID]; dup {
		slog.Warn("session: ignoring duplicate message entry", "path", st.path, "id", e.ID, "offset", offset)
		return true, nil
	}
	if e.Parent != "" {
		if _, known := st.nodes[e.Parent]; !known {
			st.orphans = append(st.orphans, e.ID)
		}
	}
	st.nodes[e.ID] = &sessionEventLogNode{
		id: e.ID, parent: e.Parent, head: e.Head, writer: e.Writer, turn: e.Turn,
		offset: offset, at: e.At, msg: m, digest: e.Digest,
	}
	h := st.headFor(e.Head, e.At)
	h.leaf = e.ID
	h.lastActivity, h.lastOffset = e.At, offset
	if h.writer == "" {
		h.writer = e.Writer
	}
	st.touchWriter(e.Writer, e.At)
	return true, nil
}

// applyOverlay handles the entries that change how messages read without
// moving any head: patch replacements, system overrides, redactions, writer
// identity.
func (st *sessionEventLogState) applyOverlay(ctx context.Context, e sessionEventLogEntry, limits sessionReplayLimits) (bool, error) {
	switch e.Type {
	case sessionEventLogTypePatch:
		if _, known := st.nodes[e.Target]; !known {
			return true, nil
		}
		m, ok, err := st.decodeOne(ctx, e.Msgs, limits)
		if err != nil || !ok {
			return ok, err
		}
		m.ID = e.Target
		st.patches[e.Target] = m
	case sessionEventLogTypeSystem:
		m, ok, err := st.decodeOne(ctx, e.Msgs, limits)
		if err != nil || !ok {
			return ok, err
		}
		st.headFor(e.Head, e.At).system = &m
	case sessionEventLogTypeRedact:
		for id, raw := range e.Targets {
			m, ok, err := st.decodeOne(ctx, raw, limits)
			if err != nil || !ok {
				return ok, err
			}
			m.ID = id
			st.redactions[id] = m
		}
	case sessionEventLogTypeWriter:
		w := st.touchWriter(e.Writer, e.At)
		w.pid, w.hostname, w.leaseGeneration = e.PID, e.Hostname, e.LeaseGeneration
	}
	return true, nil
}

// applyHeadMarker handles the entries that create or move heads. Only a fork
// without a new head id is undecodable.
func (st *sessionEventLogState) applyHeadMarker(e sessionEventLogEntry, offset int64) bool {
	switch e.Type {
	case sessionEventLogTypeFork:
		if e.NewHead == "" {
			return false
		}
		if _, exists := st.heads[e.NewHead]; exists {
			return true
		}
		parent := st.headFor(e.Head, e.At)
		kind := e.Kind
		if kind == "" {
			kind = HeadKindFork
		}
		// 任务669: concurrent forks written before the from fix can carry no
		// from; the parent head's tip is the fork point they branched from, so
		// derive it for the lineage (versions UI, rotation re-emit). leaf keeps
		// e.From semantics exactly: the appended messages of such a fork hang
		// from their own roots, and aliasing the parent chain here would flip
		// the next save into a rewind instead of an append.
		forkFrom := e.From
		if forkFrom == "" && kind == HeadKindConcurrent && parent.leaf != "" {
			forkFrom = parent.leaf
		}
		st.heads[e.NewHead] = &sessionEventLogHead{
			id: e.NewHead, kind: kind, name: e.Name, parentHead: parent.id, forkFrom: forkFrom,
			writer: e.Writer, leaf: e.From, system: parent.system,
			createdAt: e.At, lastActivity: e.At, lastOffset: offset,
		}
		st.headOrder = append(st.headOrder, e.NewHead)
		st.touchWriter(e.Writer, e.At)
	case sessionEventLogTypeRewind:
		h := st.headFor(e.Head, e.At)
		h.leaf = e.To
		h.lastActivity, h.lastOffset = e.At, offset
		st.touchWriter(e.Writer, e.At)
	case sessionEventLogTypeSelect:
		st.selected = e.Head
	case sessionEventLogTypeRename:
		st.headFor(e.Head, e.At).name = e.Name
	case sessionEventLogTypeRetire:
		st.headFor(e.Head, e.At).retired = true
	case sessionEventLogTypeTurnBegin:
		st.headFor(e.Head, e.At).openTurn = &sessionEventLogTurn{turn: e.Turn, leaf: e.Leaf, writer: e.Writer, preserveUser: e.PreserveUser, at: e.At}
	case sessionEventLogTypeTurnEnd:
		h := st.headFor(e.Head, e.At)
		if h.openTurn != nil && (e.Turn == "" || h.openTurn.turn == e.Turn) {
			h.openTurn = nil
		}
	case sessionEventLogTypeCompaction:
		st.headFor(e.Head, e.At).compaction = &sessionEventLogCompaction{
			coveredLeaf: e.CoveredLeaf, coveredCount: e.CoveredCount, prefixHash: e.PrefixHash, at: e.At,
		}
	}
	return true
}

// decodeOne decodes the single-message array carried by message, system, and
// redact entries through the same bounded decoder as schema-1 records.
func (st *sessionEventLogState) decodeOne(ctx context.Context, raw json.RawMessage, limits sessionReplayLimits) (provider.Message, bool, error) {
	msgs, items, err := decodeSessionEventMessages(ctx, st.path, raw, len(st.nodes), st.collectionItems, limits)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return provider.Message{}, false, ctxErr
		}
		if errors.Is(err, ErrSessionReplayLimitExceeded) {
			return provider.Message{}, false, err
		}
		return provider.Message{}, false, nil
	}
	if len(msgs) != 1 {
		return provider.Message{}, false, nil
	}
	st.collectionItems = items
	return msgs[0], true, nil
}

// headFor resolves a head id, creating an undeclared head rather than dropping
// the entries that reference it; an empty id means the main head.
func (st *sessionEventLogState) headFor(id string, at time.Time) *sessionEventLogHead {
	if id == "" {
		id = SessionMainHead
	}
	h := st.heads[id]
	if h == nil {
		h = &sessionEventLogHead{id: id, createdAt: at}
		st.heads[id] = h
		st.headOrder = append(st.headOrder, id)
	}
	if h.createdAt.IsZero() {
		h.createdAt = at
	}
	return h
}

func (st *sessionEventLogState) touchWriter(id string, at time.Time) *sessionEventLogWriter {
	w := st.writers[id]
	if w == nil {
		w = &sessionEventLogWriter{id: id}
		st.writers[id] = w
	}
	if at.After(w.lastActivity) {
		w.lastActivity = at
	}
	return w
}

// chainIDs returns the message ids of a head from root to leaf. It stops at an
// orphan root (parent never seen) so a rotated-away prefix degrades to a
// shorter transcript instead of a failed load.
func (st *sessionEventLogState) chainIDs(headID string) []string {
	h := st.heads[headID]
	if h == nil {
		return nil
	}
	var ids []string
	seen := map[string]struct{}{}
	for id := h.leaf; id != ""; {
		n := st.nodes[id]
		if n == nil {
			break
		}
		if _, cyc := seen[id]; cyc {
			break
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
		id = n.parent
	}
	slices.Reverse(ids)
	return ids
}

// appliedMessage is one node with its latest patch and any redaction
// substituted; a patch is provider-equivalent to the original by contract, so
// the swap never touches provider-visible bytes.
func (st *sessionEventLogState) appliedMessage(n *sessionEventLogNode) provider.Message {
	m := n.msg
	if p, ok := st.patches[n.id]; ok {
		m = p
	}
	if r, ok := st.redactions[n.id]; ok {
		m = r
	}
	m.ID = n.id
	return m
}

// materialize builds the transcript of one head: the parent chain with
// patches merged, redactions substituted, and the head's system override at
// position 0. times mirror msgs with each entry's append time.
func (st *sessionEventLogState) materialize(headID string) ([]provider.Message, []time.Time) {
	ids := st.chainIDs(headID)
	msgs := make([]provider.Message, 0, len(ids)+1)
	times := make([]time.Time, 0, len(ids)+1)
	for _, id := range ids {
		n := st.nodes[id]
		msgs = append(msgs, st.appliedMessage(n))
		times = append(times, n.at)
	}
	if h := st.heads[headID]; h != nil && h.system != nil {
		sys := *h.system
		if len(msgs) > 0 && msgs[0].Role == provider.RoleSystem {
			sys.ID = msgs[0].ID
			msgs[0] = sys
		} else {
			// The writer stamps the prepended system message's id on the marker
			// so every reader materializes the same id.
			msgs = append([]provider.Message{sys}, msgs...)
			times = append([]time.Time{h.createdAt}, times...)
		}
	}
	return msgs, times
}
