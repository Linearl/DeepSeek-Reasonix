package agent

import (
	"fmt"
	"log/slog"
	"sync"
	"time"

	"reasonix/internal/provider"
)

// 任务719: the projection-to-view fallback used to be binary — a valid
// projection served the spliced view, and everything else served the FULL
// canonical transcript. On a large session that lost its projection (restart
// content drift, lineage key change, sidecar drop) the very next request
// carried e.g. 2.17M tokens into a 1M window: the context-limit loop observed
// on 2026-10-10. Compaction eventually restores a projection, but until it
// lands every request overflows.
//
// The bounded recent-tail view is the missing middle rung: when the projection
// is unusable AND the canonical transcript outgrows the hard input ceiling,
// the model-visible view degrades to a recent-tail window (pinned head + a
// truncation marker + carried digests + the newest replay-safe units). The
// view stays wire-legal, the context share stays far below the window, and
// compaction still rebuilds a real projection — the degraded window is a
// rolling view, never an installed state.

// tailViewTargetShare bounds the degraded tail view at this fraction of the
// model window: well below the 0.80 compaction trigger so the view keeps
// headroom for appends, and far below the hard input ceiling so no request
// overflows while the projection rebuilds.
const tailViewTargetShare = 0.60

// tailViewState caches the evaluated view per transcript version. The
// canonical snapshot is immutable per version, so the view is a pure function
// of it; ContextUsedTokens recomputes far more often than the transcript
// moves, and on a multi-megabyte session the estimate walk is not free.
// view == nil with known == true means the full view is legal (below the hard
// ceiling) — the cached answer is "no degradation needed".
type tailViewState struct {
	mu       sync.Mutex
	version  uint64
	known    bool
	view     []provider.Message
	warnedAt time.Time
}

// staleSpliceState caches the bounded stale-serving view (tl1586) per
// (transcript version, projection version) pair. The stale splice is a pure
// function of the immutable canonical snapshot plus the installed projection
// generation, so both versions must match for a cached answer; a rebuild
// landing bumps the projection version and invalidates the cache on its own.
// view == nil with known == true means the raw splice fits under the hard
// ceiling — the cached answer is "no degradation needed".
type staleSpliceState struct {
	mu       sync.Mutex
	version  uint64
	projVer  uint64
	known    bool
	view     []provider.Message
	warnedAt time.Time
}

func (s *staleSpliceState) load(version, projVer uint64) ([]provider.Message, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.known || s.version != version || s.projVer != projVer {
		return nil, false
	}
	return s.view, true
}

func (s *staleSpliceState) store(version, projVer uint64, view []provider.Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.version, s.projVer, s.known, s.view = version, projVer, true, view
}

func (s *tailViewState) load(version uint64) ([]provider.Message, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.known || s.version != version {
		return nil, false
	}
	return s.view, true
}

func (s *tailViewState) store(version uint64, view []provider.Message) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.version, s.known, s.view = version, true, view
}

// clear forgets the evaluation: the projection is authoritative again (or the
// lineage changed), so the next invalid-projection pass starts fresh.
func (s *tailViewState) clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.known, s.view, s.version = false, nil, 0
}

// active reports whether the currently cached evaluation is a degraded tail
// view — the signal maintenanceOccupancyEstimate uses to switch the
// threshold read to the physical transcript occupancy.
func (s *tailViewState) active() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.known && s.view != nil
}

// maintenanceOccupancyEstimate is the physical-occupancy read the compaction
// thresholds speak (任务822): while the degraded tail view is active the
// canonical transcript is the session's true size — the view only bounds the
// request payload (任务719), so threshold decisions that read the clamped view
// would never fire again. Otherwise the current view is authoritative.
//
// tl1203: a stale-serving projection body has the same shape — the old fold
// keeps the request payload small, but the canonical transcript is the size
// the rebuild actually has to shrink, so threshold decisions read the physical
// occupancy while the stale body serves. Without this the forced stale rebuild
// (kickStaleProjectionRebuild) arms an episode whose Prepare reads the tiny
// stale view, finds no pressure, and parks ("no progress this round").
func (a *Agent) maintenanceOccupancyEstimate() int {
	if a == nil || a.sess.conversation == nil {
		return 0
	}
	if a.sess.tailView.active() || a.staleProjectionServing() {
		canonical, _ := a.sess.conversation.snapshotMessagesVersion()
		if len(canonical) > 0 {
			return a.estimatedVisibleRequestTokens(canonical)
		}
	}
	return a.estimatedVisibleRequestTokens(a.modelVisibleMessages())
}

// staleProjectionServing reports whether a projection body that fails its
// covered-prefix check is currently serving the wire (tl1203): body present,
// validation failed, so modelVisibleMessages returns the stale fold instead of
// the canonical transcript.
//
// tl1983: a foreign-lineage pairing (validation-source mismatch) also reads
// true here even though modelVisibleMessages now degrades it to the bounded
// tail view instead of splicing the foreign fold. That is deliberate: the
// canonical-priced occupancy keeps the forced foreign-pairing rebuild's
// Prepare rounds seeing real pressure (the same anti-park lane the stale
// splice needed — see maintenanceOccupancyEstimate), and the body-less shape
// has no other pressure signal once the fold stops serving.
func (a *Agent) staleProjectionServing() bool {
	if a == nil || a.sess.conversation == nil {
		return false
	}
	msgs, _ := a.sess.conversation.snapshotMessagesVersion()
	a.sess.compactionMu.Lock()
	st := a.sess.compactionState
	a.sess.compactionMu.Unlock()
	return len(st.Projection.Messages) > 0 && !projectionValid(st, msgs)
}

// tailViewTarget is the content budget of the degraded view.
func (a *Agent) tailViewTarget() int {
	window := a.effectiveContextWindow()
	if a == nil || window <= 0 {
		return 0
	}
	return max(1, int(float64(window)*tailViewTargetShare))
}

// boundedTailView returns the model-visible view for a session whose
// projection is unusable: the full canonical transcript while it fits under
// the hard input ceiling, a bounded recent-tail window once it does not. The
// evaluation is cached per transcript version.
//
// Sizing uses the calibrated request estimate (estimatedVisibleRequestTokens),
// the same estimator hardInputCeiling and the maintenance checks speak: the
// plain estimateMessagesTokens walk over-counts ASCII text ~4x (one token per
// rune), which would degrade a perfectly-fitting English session.
func (a *Agent) boundedTailView(msgs []provider.Message, version uint64) []provider.Message {
	if a == nil || len(msgs) == 0 {
		return msgs
	}
	if view, ok := a.sess.tailView.load(version); ok {
		if view != nil {
			return view
		}
		return msgs
	}
	hard := a.hardInputCeiling()
	total := a.estimatedVisibleRequestTokens(msgs)
	if hard <= 0 || total < hard {
		// The full view is legal — exactly the pre-719 shape, cached so the
		// estimate is not re-walked on every gauge refresh.
		a.sess.tailView.store(version, nil)
		return msgs
	}
	view, dropped := a.tailWindowView(msgs, a.tailViewTarget())
	if len(view) == len(msgs) {
		// Nothing could be bounded (the newest unit alone fills the window):
		// leave the view unchanged and let the overflow chain own it.
		a.sess.tailView.store(version, nil)
		return msgs
	}
	a.sess.tailView.store(version, view)
	a.warnTailViewDegrade(total, a.estimatedVisibleRequestTokens(view), len(msgs), dropped)
	return view
}

// tailWindowView builds the bounded view: the pinned head, one truncation
// marker, the carried digests from the hidden region, then the newest
// replay-safe units that fit the target budget. Unit boundaries keep every
// tool call with its results, so the cut can never orphan a pairing. Returns
// the view unchanged when the whole transcript already fits. All sizing runs
// through the calibrated request estimator — the same voice as the target and
// the hard ceiling.
func (a *Agent) tailWindowView(msgs []provider.Message, target int) ([]provider.Message, int) {
	if target <= 0 || len(msgs) == 0 {
		return msgs, 0
	}
	head := a.pinnedPrefixLen(msgs)
	spanTokens := func(lo, hi int) int {
		return a.estimatedPromptTokens(msgs[lo:hi])
	}
	headTokens := spanTokens(0, head)
	markerMsg := HostGeneratedUserMessage(fmt.Sprintf(truncatedHistoryMarker, 0))
	markerTokens := a.estimatedPromptTokens([]provider.Message{markerMsg})
	budget := target - headTokens - markerTokens
	if budget < 1 {
		budget = 1
	}
	// Newest-first unit accumulation. The newest unit is always kept even when
	// it alone busts the budget — a single giant message cannot be split at
	// view level, and the overflow chain already owns that shape.
	units := extractMessageUnits(msgs)
	keepFrom := len(msgs)
	acc := 0
	for i := len(units) - 1; i >= 0; i-- {
		u := units[i]
		if u.lo < head {
			break
		}
		t := spanTokens(u.lo, u.hi)
		if acc > 0 && acc+t > budget {
			break
		}
		acc += t
		keepFrom = u.lo
	}
	if keepFrom <= head {
		return msgs, 0
	}
	// Carry the rolling summary, pinned revisions, and the session-context
	// section carriers across the cut, matching dropOldestUnits' retention
	// policy: state built before the boundary must survive it. Section deltas
	// mean one carrier per section, not just the newest envelope. Orphan tool
	// results are never carried — unit boundaries already pair them with their
	// calls.
	carriers := sessionContextCarrierSet(msgs)
	var kept []provider.Message
	for i := head; i < keepFrom; i++ {
		if msgs[i].Role == provider.RoleTool {
			continue
		}
		if carriers[i] || isCompactionSummary(msgs[i]) || IsPinnedContextRevision(msgs[i]) {
			kept = append(kept, msgs[i])
		}
	}
	dropped := keepFrom - head - len(kept)
	out := make([]provider.Message, 0, head+1+len(kept)+len(msgs)-keepFrom)
	out = append(out, msgs[:head]...)
	out = append(out, HostGeneratedUserMessage(fmt.Sprintf(truncatedHistoryMarker, dropped)))
	out = append(out, kept...)
	out = append(out, msgs[keepFrom:]...)
	return out, dropped
}

// warnTailViewDegrade names the degradation once per cooldown so the episode
// is diagnosable without spamming every gauge refresh: canonical size, the
// bounded view it became, and how much was hidden.
func (a *Agent) warnTailViewDegrade(canonicalTokens, viewTokens, messages, dropped int) {
	s := &a.sess.tailView
	s.mu.Lock()
	now := time.Now()
	if !s.warnedAt.IsZero() && now.Sub(s.warnedAt) < projectionFallbackWarnCooldown {
		s.mu.Unlock()
		return
	}
	s.warnedAt = now
	s.mu.Unlock()
	slog.Warn("agent: context view degraded to a bounded recent-tail window",
		"canonical_tokens", canonicalTokens, "view_tokens", viewTokens,
		"messages", messages, "dropped", dropped, "window", a.effectiveContextWindow())
}

// boundedStaleSpliceView bounds the tl1203 stale-serving splice (tl1586).
// While an unusable projection BODY serves the wire, modelVisibleMessages
// returns the old fold spliced with the uncovered canonical tail — the
// fail-open view that keeps recent turns verbatim. The splice has no bound of
// its own: when the fold covers a small prefix of a multi-window canonical
// (the content_mismatch incident's 1064450 tokens against a 1M window), the
// spliced view is nearly the full transcript and every request overflows
// until the forced rebuild lands. This is the missing middle rung for the
// stale branch — 任务719 bounded the body-less fallback the same way: at or
// above the hard input ceiling the splice degrades through the identical
// tail-window construction (pinned head, truncation marker, carried digests,
// newest replay-safe units), so the fold's summary survives the cut as a
// carrier while the request payload returns under the window. Below the
// ceiling the splice passes through byte-identical (the tl1203 shape,
// unchanged). Sized and cached like boundedTailView, keyed on both versions.
func (a *Agent) boundedStaleSpliceView(spliced []provider.Message, version, projVersion uint64) []provider.Message {
	if a == nil || len(spliced) == 0 {
		return spliced
	}
	if view, ok := a.sess.staleSplice.load(version, projVersion); ok {
		if view != nil {
			return view
		}
		return spliced
	}
	hard := a.hardInputCeiling()
	total := a.estimatedVisibleRequestTokens(spliced)
	if hard <= 0 || total < hard {
		// The stale splice fits — exactly the pre-tl1586 shape, cached so the
		// estimate is not re-walked on every gauge refresh.
		a.sess.staleSplice.store(version, projVersion, nil)
		return spliced
	}
	view, dropped := a.tailWindowView(spliced, a.tailViewTarget())
	if len(view) == len(spliced) {
		// Nothing could be bounded (the newest unit alone fills the window):
		// leave the view unchanged and let the overflow chain own it, mirroring
		// boundedTailView's degenerate case.
		a.sess.staleSplice.store(version, projVersion, nil)
		return spliced
	}
	a.sess.staleSplice.store(version, projVersion, view)
	a.warnStaleSpliceDegrade(total, a.estimatedVisibleRequestTokens(view), len(spliced), dropped)
	return view
}

// warnStaleSpliceDegrade names the stale-splice degradation once per cooldown,
// with the same attribution the tl1562 incident lines carry (session, token
// ledger against the window) so a bounded stale episode is joinable with its
// content_mismatch fallback warning in one grep.
func (a *Agent) warnStaleSpliceDegrade(canonicalTokens, viewTokens, messages, dropped int) {
	s := &a.sess.staleSplice
	s.mu.Lock()
	now := time.Now()
	if !s.warnedAt.IsZero() && now.Sub(s.warnedAt) < projectionFallbackWarnCooldown {
		s.mu.Unlock()
		return
	}
	s.warnedAt = now
	s.mu.Unlock()
	slog.Warn("agent: stale projection view degraded to a bounded recent-tail window",
		"reason", "content_mismatch",
		"canonical_tokens", canonicalTokens, "view_tokens", viewTokens,
		"messages", messages, "dropped", dropped,
		"window", a.effectiveContextWindow(),
		"session", a.sessionLogRef())
}
