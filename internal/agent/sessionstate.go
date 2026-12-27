package agent

import (
	"sync"
	"sync/atomic"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/evidence"
)

// sessionRuntime is the host state one conversation owns. Its lifetime sits
// between the process and the task: SetSession replaces the conversation and
// reset restarts everything here that belongs to it. Atomics and mutexes make
// the whole-value assignment taskRuntime uses illegal, so the "no field is
// forgotten" property is enforced by sessionstate_test.go instead.
type sessionRuntime struct {
	mu           sync.Mutex // guards conversation for external Session()/SetSession
	conversation *Session
	output       outputBudgetState

	// cacheHit/cacheMiss are the session aggregate, which compaction must not
	// reset — the hit-rate would crater every time the visible prefix is folded.
	// Atomic: the run loop accumulates while the status line reads.
	cacheHit  atomic.Int64
	cacheMiss atomic.Int64

	// lastProviderErrorAt is the unix-milli stamp of the most recent failed
	// sampling/summary attempt (task 317). Compaction miss attribution reads
	// it to report the error→compact gap against the provider prompt-cache TTL
	// window — observation only, never a behavior gate. Reset with the
	// conversation so a fresh session starts in the "no recent error" state.
	lastProviderErrorAt atomic.Int64

	// lastConversationRequestAt is the unix-milli stamp of the most recent
	// COMPLETED conversation-lane request (tl1640): the ChunkUsage arrival in
	// the main stream, the one surface that proves a request reached the
	// provider and refreshed the server-side prefix cache. Compaction miss
	// attribution reads it for the prefix_ttl_expired label and both
	// "compaction done" lines for last_turn_gap_min — observation only, never
	// a behavior gate. Summary/auxiliary requests never stamp it (they ride
	// StreamAuxiliary), so the compaction round reading the gap does not
	// erase its own evidence. Reset with the conversation: a new lineage has
	// no conversation request yet; 0 means unknown, not "just now".
	lastConversationRequestAt atomic.Int64

	// authAlert throttles the task-912 P1-d global credential-expired banner.
	// It tracks the PROVIDER KEY, not the conversation: a key already announced
	// must not re-announce on the next conversation, so reset leaves it found.
	authAlert credentialAlertWatch

	missingReasoning missingReasoningWatch

	// reasoningReplayStrongProjection records the provider-visible history cutoff
	// after thinking-400 repair; later messages use normal replay. Its anchor
	// resolves the cutoff after old tool-result messages are removed.
	reasoningReplayStrongProjection       int
	reasoningReplayStrongProjectionAnchor string

	// compactionMu guards projection snapshots/install and the in-memory sidecar
	// generation. Network summarization never runs while this lock is held.
	compactionMu sync.Mutex
	// compactionRunMu singleflights the expensive summary transaction without
	// holding the session lock during network I/O.
	compactionRunMu sync.Mutex
	// rebuildPending deduplicates the post-invalidation background rebuild
	// (task 549): a burst of history rewrites must not queue one summary per
	// invalidation. CAS false→true arms exactly one rebuild goroutine.
	rebuildPending atomic.Bool
	// dietCoord 收拢 任务1114 diet 的三个协调位（tl2367）：pending=去重（一个
	// fallback episode 至多一次本地重写）；rewriteArmed=持有转录改写权（armed
	// 观测面）；recoveredWindow=改写落地且回窗，下一 Prepare 消费落 recovered 回执。
	dietCoord struct {
		pending         atomic.Bool
		rewriteArmed    atomic.Bool
		recoveredWindow atomic.Bool
	}
	// staleRebuildArmed (tl1203) marks that the CURRENT stale-serving episode
	// already consumed its one forced background rebuild. While an unusable
	// projection body serves the wire, the view sits far below the fold
	// trigger, so the pressure gates never arm a rebuild on their own; this
	// flag gives the stale view exactly one forced episode. It clears when a
	// valid projection serves again (preflight) or the lineage resets, so the
	// next invalidation episode re-arms.
	staleRebuildArmed atomic.Bool
	compaction        compactionProgress
	compactionState   CompactionState
	// 任务 1021: a compression SESSION spans every back-to-back pass of one
	// over-threshold episode — the pressure ladder can run several summaries
	// (foldContext's maxSummaries, plus follow-up Prepare rounds) and only the
	// LAST one leaves the view under the trigger. compactionSessionPass counts
	// Started emits since the session last closed; CompactionStarted/Done carry
	// it so the frontend keeps ONE in-progress card instead of showing the
	// first pass's「已压缩」terminal card while a later pass still runs.
	compactionSessionPass atomic.Int64
	// tl2370: the compression SESSION's cumulative chunked-run accounting —
	// every pass's final request stats summed (failed and aborted passes
	// included), so the card can state 整次累计 (12 段 / 15 请求) beside the
	// current pass's own figures. Absolute values ride every event (replayed
	// events replace, never accumulate). Reset when a fresh session opens
	// (pass 1 begins) and at the lineage reset. Grouped updates take
	// compactionSessionStatsMu.
	compactionSessionStatsMu    sync.Mutex
	compactionSessionStatsTotal event.CompactionRunStats
	// tl1648: unix-millis stamp of the last successful fold install
	// (emitCompactionSucceeded). The failed-card surface reads it so the user
	// can tell "the reading is stale because THIS pass installed nothing"
	// from "compaction has never succeeded here". Runtime-only: 0 after a
	// lineage reset or restart (unknown, not "never").
	lastCompactionSuccessAt atomic.Int64
	// tl2105 缺陷3: conversation epoch — bumped by every reset() (the single
	// SetSession/recovery-adopt/NewSession rebind choke point). An in-flight
	// compaction pass snapshots it at start and re-reads it at each summary
	// request boundary: when the control plane swaps the live Session object
	// mid-pass (the 20261208 face: the snapshot-conflict recovery ladder's
	// adoptDiskSession), the pass fail-fasts at the next request instead of
	// burning every remaining fragment before the commit CAS notices. The
	// commit CAS stays as the backstop — this only moves the verdict earlier.
	conversationEpoch atomic.Int64
	cacheState        string // legacy resume telemetry; never provider-visible

	// tailView caches the bounded recent-tail view (task 719): while the
	// projection is invalid or missing AND the canonical transcript outgrows the
	// hard input ceiling, the model-visible view degrades to this rolling tail
	// instead of the full canonical transcript, so no request exceeds the window
	// while compaction rebuilds. Cached per transcript version — the view is a
	// pure function of the immutable canonical snapshot.
	tailView tailViewState

	// staleSplice caches the bounded stale-serving view (tl1586): while an
	// unusable projection BODY serves the wire (tl1203), its fold+tail splice
	// can still dwarf the window when the fold covers a small prefix of a
	// multi-window canonical — the same over-window shape task 719 fixed for
	// the body-less fallback. The splice degrades through the same tail-window
	// construction, cached per (transcript version, projection version).
	staleSplice staleSpliceState

	// projValidity (tl2255) memoizes the covered-prefix projection verdict for
	// the UI read paths (ContextMaintenanceSnapshot, projectionLiveForCard), so
	// gauge redraws stop re-hashing the whole covered prefix per read. The
	// verdict belongs to this conversation's (transcript version, projection
	// version, generation, covered count) key — reset drops it on lineage
	// rebind so a new conversation can never inherit the old lineage's verdict.
	projValidity projectionValidityMemo

	// path and checkpointState are rebound by preflight when a transcript is
	// bound, so reset leaves them to their owner rather than blanking them.
	path            string // bound transcript path for projection sidecars
	checkpointState string // none|restored|applied; runtime-only

	// todoState is the host's canonical task list. It never rides in the prompt,
	// so it survives compaction, and SetSession rebuilds it from the incoming
	// snapshot rather than letting reset blank it.
	todoMu    sync.Mutex
	todoState []evidence.TodoItem
	// todoStateRestoredFromSidecar distinguishes a loaded empty list from a
	// missing/corrupt sidecar whose transcript fallback rebuilt an empty list.
	todoStateRestoredFromSidecar bool
	// todoCancelBaseline preserves the list that existed before the current
	// turn's first successful todo_write, so cancelling that turn can restore it.
	todoCancelBaseline    []evidence.TodoItem
	todoCancelBaselineSet bool

	// lastPrefixShape records the previous provider request's cacheable prefix
	// so usage events can explain prefix churn on the next request. Carried
	// across a conversation swap; see sessionCarryOver.
	lastPrefixShape     PrefixShape
	haveLastPrefixShape bool
}

// reset rebinds the runtime to a new conversation. Every field is named here or
// in sessionCarryOver, and sessionstate_test.go checks both lists against the
// struct: an atomic-bearing type cannot be replaced by one assignment, so the
// guarantee has to be tested rather than compiled.
func (r *sessionRuntime) reset(s *Session) {
	r.mu.Lock()
	r.conversation = s
	r.mu.Unlock()
	// tl2105 缺陷3: every lineage rebind invalidates any in-flight compaction
	// pass's identity — bump the epoch so the pass's request-boundary liveness
	// check (runSummaryRequestWithBudget) fails it fast instead of letting the
	// remaining fragment/merge requests burn against a doomed object.
	r.conversationEpoch.Add(1)
	r.cacheHit.Store(0)
	r.cacheMiss.Store(0)
	r.lastProviderErrorAt.Store(0)
	// tl1640: the last conversation request belongs to the replaced lineage —
	// a new conversation starts with the stamp unknown (0), so attribution
	// cannot borrow the old lineage's recency.
	r.lastConversationRequestAt.Store(0)
	r.output.reset()
	r.missingReasoning = missingReasoningWatch{}
	r.reasoningReplayStrongProjection = 0
	r.reasoningReplayStrongProjectionAnchor = ""
	r.compactionMu.Lock()
	r.compactionState = CompactionState{} // lineage change; disk reloaded on Resume
	r.cacheState = CacheStateUnknown
	r.compactionMu.Unlock()
	r.compaction.stuck = false
	r.compaction.stuckInputHash = ""
	r.compaction.consecutive = 0
	r.compaction.failedTurn.Store(0)
	r.compaction.lastTurn.Store(0)
	// tl1644: the diet-defer grace belongs to the replaced lineage's fallback
	// episode, same as the fallbackWarnAt throttle it mirrors.
	r.compaction.overflowDietDeferredAt = time.Time{}
	r.compactionSessionPass.Store(0) // 任务 1021: a new lineage starts a fresh session count
	// tl2370: the cumulative chunked-run accounting belongs to the replaced
	// lineage's compression session — the new conversation starts empty.
	r.compactionSessionStatsMu.Lock()
	r.compactionSessionStatsTotal = event.CompactionRunStats{}
	r.compactionSessionStatsMu.Unlock()
	// tl1648: the stamp belongs to the replaced lineage; the new conversation
	// starts unknown (0) until its own first successful fold.
	r.lastCompactionSuccessAt.Store(0)
	r.rebuildPending.Store(false)
	// tl1203: a new conversation starts unarmed — the flag belongs to the
	// replaced lineage's stale-serving episode, same as rebuildPending.
	r.staleRebuildArmed.Store(false)
	// 任务1114: a new conversation has no overflow diet in flight — the flag
	// belongs to the replaced lineage's fallback episode, same as rebuildPending.
	r.dietCoord.pending.Store(false)
	// tl2367: the diet coordination flags belong to the replaced lineage's episode.
	r.dietCoord.rewriteArmed.Store(false)
	r.dietCoord.recoveredWindow.Store(false)
	// 任务719: a new conversation starts unbounded — the tail view belongs to
	// the replaced lineage's degraded window.
	r.tailView = tailViewState{}
	// tl1586: same ownership as the tail view — the bounded stale-serving
	// splice belongs to the replaced lineage's stale episode.
	r.staleSplice = staleSpliceState{}
	// tl2255: the covered-prefix verdict memo belongs to the replaced lineage —
	// a new conversation starts with no remembered projection verdict.
	r.projValidity = projectionValidityMemo{}
}

// clearReasoningReplayStrongProjection drops the process-local repair overlay.
// The overlay is tied to one canonical history shape; any rewind, branch, or
// other lineage rewrite must not let an old cutoff/anchor govern the new view.
func (r *sessionRuntime) clearReasoningReplayStrongProjection() {
	if r == nil {
		return
	}
	r.reasoningReplayStrongProjection = 0
	r.reasoningReplayStrongProjectionAnchor = ""
}

// session returns the bound conversation under the lock that guards the
// pointer against a concurrent SetSession.
func (r *sessionRuntime) session() *Session {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.conversation
}
