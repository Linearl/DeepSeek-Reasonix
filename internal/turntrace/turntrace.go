// Package turntrace carries the tl1979 per-turn span model: five pipeline
// stages (wire-arrive → bridge-enqueue → subscription-deliver → reducer-commit
// → render-flush) each keep one bounded begin/end log pair per turn, keyed by
// trace_id = turn_id, so a stalled stream is locatable from desktop.log alone
// (the tl1970 blind spot sat between the wire bridge and the reducer).
//
// Frequency discipline: text/reasoning deltas NEVER log per event — they only
// bump counters and the wire-arrive inter-delta gap histogram. A streaming
// turn costs at most two lines per stage (begin at first crossing, end at
// turn close), ~10 lines/turn, before the metrics summary. tl1979r2 hardens
// the ceiling: whichever path emits a stage's end first (the turn_done
// Observe at the ledger, or the desktop summary/eviction take) marks the
// span ended, and later turn_done crossings for the same turn stay silent —
// one end per stage per turn, no duplicates.
//
// Line shape (slog TextHandler): msg "desktop: turn trace span", attrs
// feature=turn-trace trace_id=<turnId> span=<stage> phase=begin|end
// dur_ms=<n> deltas=<n>. The schema doc (docs/OBSERVABILITY_LOG_SCHEMA.md)
// is the normative field list; keep both in sync.
//
// Span semantics (stage-local wall clock, unix ms):
//   - begin = first crossing of the stage for this turn (dur_ms 0);
//   - end   = last crossing (turn close for boundary stages, turn close or
//     eviction for delta stages); dur_ms = last - begin.
//
// Ownership: the desktop turn-done path closes (takes) each turn's summary
// via TakeTurnSummary; open state is capped (evictOldest emits the missing
// end line first) so a lost turn_done cannot grow the map without bound.
package turntrace

import (
	"log/slog"
	"sync"
	"time"
)

// Stage enumerates the five pipeline boundaries (order = pipeline order).
type Stage int

const (
	WireArrive Stage = iota
	BridgeEnqueue
	SubscriptionDeliver
	ReducerCommit
	RenderFlush
	numStages
)

// stageNames are the wire-level span names; the log schema doc pins them.
var stageNames = [numStages]string{
	"wire-arrive",
	"bridge-enqueue",
	"subscription-deliver",
	"reducer-commit",
	"render-flush",
}

// Name returns the log-facing span name for a stage.
func (s Stage) Name() string {
	if s < 0 || s >= numStages {
		return "unknown"
	}
	return stageNames[s]
}

// Kind names this package cares about (eventwire kind-name strings). Anything
// else is a boundary-neutral crossing and is ignored. Delta kinds count;
// turn_started opens the turn window; turn_done closes it.
const (
	KindText      = "text"
	KindReasoning = "reasoning"
	KindTurnStart = "turn_started"
	KindTurnDone  = "turn_done"
)

// Gap bucket edges (ms) for consecutive wire-arrive deltas of one turn.
// Buckets: lt50 / lt200 / lt1000 / ge1000 (len(edges)+1 histogram slots).
// The edges answer the tl1970 question "was the stream trickling or fully
// stalled" from one glance.
var gapBucketEdges = [3]int64{50, 200, 1000}

// maxOpenTurns bounds concurrent open turns (main + sub-agent lanes); the
// oldest is closed-and-evicted beyond it. maxClosedMemo bounds the
// post-close guard so late Observes after TakeTurnSummary stay cheap.
const (
	maxOpenTurns  = 128
	maxClosedMemo = 64
)

// turnSpan is one stage's span state inside a turn.
type turnSpan struct {
	beginMs int64
	lastMs  int64
	deltas  int64
	open    bool
	// ended records that this stage's end line is already on the log
	// (tl1979r2: turn_done crossed here, or the summary/eviction path
	// closed the span). A second turn_done must not emit another end —
	// the pre-r2 code left the span open after the turn_done end, so the
	// desktop TakeTurnSummary re-emitted a byte-identical end line 289ms
	// later and scripts/turn-trace.mjs fataled on it as an orphan
	// (turn_0fc6eb1bcd52e63451ec0782b022fd46 incident).
	ended bool
}

// turnTrace is the per-turn five-stage state.
type turnTrace struct {
	turnID  string
	stages  [numStages]turnSpan
	gapHits [4]int64
}

// Summary is the compact metrics shape handed to the telemetry snapshot at
// turn close (counts and stage boundaries only — no content, no ids beyond
// the turn id the caller already knows).
type Summary struct {
	TurnID        string  `json:"turnId"`
	WireDeltas    int64   `json:"wireDeltas"`
	BridgeDeltas  int64   `json:"bridgeDeltas"`
	WireBeginMs   int64   `json:"wireBeginMs,omitempty"`
	WireLastMs    int64   `json:"wireLastMs,omitempty"`
	BridgeBeginMs int64   `json:"bridgeBeginMs,omitempty"`
	BridgeLastMs  int64   `json:"bridgeLastMs,omitempty"`
	GapBuckets    []int64 `json:"gapBuckets,omitempty"` // lt50/lt200/lt1000/ge1000
}

var (
	mu         sync.Mutex
	turns      = map[string]*turnTrace{}
	order      []string // turnIDs in open order, oldest first (eviction source)
	closed     = map[string]bool{}
	closedRing []string
)

// nowMsFunc is the wall-clock seam (tests inject a stepped clock).
var nowMsFunc = func() int64 { return time.Now().UnixMilli() }

// Observe records one boundary crossing. Delta-class kinds count toward the
// stage's deltas; turn_started opens the turn window; turn_done emits the
// stage end line (the desktop telemetry path separately takes the summary).
//
// Only spans of turns that actually crossed this stage ever log — an idle
// stage costs nothing.
func Observe(stage Stage, turnID, kind string) {
	if turnID == "" || stage < 0 || stage >= numStages {
		return
	}
	delta := kind == KindText || kind == KindReasoning
	if !delta && kind != KindTurnStart && kind != KindTurnDone {
		return
	}
	ms := nowMsFunc()
	mu.Lock()
	defer mu.Unlock()
	if closed[turnID] {
		// Post-close residue (replayed delta or a duplicate turn_done after
		// the desktop telemetry path already took the summary): count and log
		// nothing — the turn's spans are already complete on the log.
		return
	}
	t := turns[turnID]
	if t == nil {
		if kind == KindTurnDone {
			// Close for a turn we never opened (process restart mid-turn,
			// or the ledger saw only the terminal event). One begin-less end
			// line keeps the trace honest without inventing a span;
			// remembering the turn closed keeps duplicate turn_done
			// crossings from emitting further orphan end lines (tl1979r2).
			emitSpanLine(stage, turnID, "end", 0, 0)
			rememberClosedLocked(turnID)
			return
		}
		t = &turnTrace{turnID: turnID}
		turns[turnID] = t
		order = append(order, turnID)
		if len(order) > maxOpenTurns {
			evictOldestLocked()
		}
	}
	sp := &t.stages[stage]
	switch {
	case kind == KindTurnStart:
		if !sp.open {
			sp.open = true
			sp.beginMs = ms
			sp.lastMs = ms
			emitSpanLine(stage, turnID, "begin", 0, 0)
		}
	case delta:
		if !sp.open {
			sp.open = true
			sp.beginMs = ms
			emitSpanLine(stage, turnID, "begin", 0, 0)
		}
		sp.deltas++
		if stage == WireArrive && sp.deltas > 1 {
			gap := ms - sp.lastMs
			if gap < 0 {
				gap = 0
			}
			t.gapHits[gapBucket(gap)]++
		}
		sp.lastMs = ms
	case kind == KindTurnDone:
		if sp.ended {
			// tl1979r2: the end line is already on the log (an earlier
			// turn_done crossed before the desktop summary path ran — the
			// ledger->sink hop can take hundreds of ms). Emit nothing: a
			// second end line is exactly the duplicate that broke
			// scripts/turn-trace.mjs pairing on the real log.
			return
		}
		if !sp.open {
			// Boundary stages always close even without a begin (the turn
			// crossed them only at the terminal): log a zero-length span so
			// the waterfall shows the stage was reached.
			sp.open = true
			sp.beginMs = ms
		}
		emitSpanLine(stage, turnID, "end", ms-sp.beginMs, sp.deltas)
		sp.lastMs = ms
		sp.open = false
		sp.ended = true
	}
}

// gapBucket maps a gap to its histogram slot.
func gapBucket(gap int64) int {
	for i, edge := range gapBucketEdges {
		if gap < edge {
			return i
		}
	}
	return len(gapBucketEdges)
}

// TakeTurnSummary closes the turn: emits end lines for any stage spans still
// open (turn_done may not have crossed every delta stage that later fired),
// removes the state, and returns the metrics summary. The second return is
// false when the turn was never observed.
func TakeTurnSummary(turnID string) (Summary, bool) {
	mu.Lock()
	defer mu.Unlock()
	t := turns[turnID]
	if t == nil {
		return Summary{}, false
	}
	for st := Stage(0); st < numStages; st++ {
		sp := &t.stages[st]
		if sp.open {
			dur := sp.lastMs - sp.beginMs
			if dur < 0 {
				dur = 0
			}
			emitSpanLine(st, turnID, "end", dur, sp.deltas)
			sp.open = false
			sp.ended = true
		}
	}
	delete(turns, turnID)
	for i, id := range order {
		if id == turnID {
			order = append(order[:i], order[i+1:]...)
			break
		}
	}
	rememberClosedLocked(turnID)
	return Summary{
		TurnID:        turnID,
		WireDeltas:    t.stages[WireArrive].deltas,
		BridgeDeltas:  t.stages[BridgeEnqueue].deltas,
		WireBeginMs:   t.stages[WireArrive].beginMs,
		WireLastMs:    t.stages[WireArrive].lastMs,
		BridgeBeginMs: t.stages[BridgeEnqueue].beginMs,
		BridgeLastMs:  t.stages[BridgeEnqueue].lastMs,
		GapBuckets:    []int64{t.gapHits[0], t.gapHits[1], t.gapHits[2], t.gapHits[3]},
	}, true
}

// boundaryStage reports the Go-process stages (frontend stages never open
// here; kept for symmetry checks in tests).
func boundaryStage(st Stage) bool {
	return st == WireArrive || st == BridgeEnqueue
}

// evictOldestLocked closes the oldest open turn (lost turn_done case): its
// still-open stage spans get end lines computed from what was observed, then
// the state is dropped.
func evictOldestLocked() {
	if len(order) == 0 {
		return
	}
	oldest := order[0]
	order = order[1:]
	t := turns[oldest]
	if t == nil {
		return
	}
	for st := Stage(0); st < numStages; st++ {
		sp := &t.stages[st]
		if sp.open {
			dur := sp.lastMs - sp.beginMs
			if dur < 0 {
				dur = 0
			}
			emitSpanLine(st, oldest, "end", dur, sp.deltas)
			sp.open = false
			sp.ended = true
		}
	}
	delete(turns, oldest)
	rememberClosedLocked(oldest)
}

func rememberClosedLocked(turnID string) {
	closed[turnID] = true
	closedRing = append(closedRing, turnID)
	for len(closedRing) > maxClosedMemo {
		delete(closed, closedRing[0])
		closedRing = closedRing[1:]
	}
}

// emitSpanLine writes the one structured line per span boundary. feature=
// turn-trace keeps the family greppable; trace_id/span/phase/dur_ms/deltas
// are the schema fields (docs/OBSERVABILITY_LOG_SCHEMA.md).
func emitSpanLine(stage Stage, turnID, phase string, durMs int64, deltas int64) {
	slog.Info("desktop: turn trace span",
		"feature", "turn-trace",
		"trace_id", turnID,
		"span", stage.Name(),
		"phase", phase,
		"dur_ms", durMs,
		"deltas", deltas,
	)
}
