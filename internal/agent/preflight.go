package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"reasonix/internal/provider"
)

// ErrCompactionRequired is returned when the prompt exceeds the provider limit
// and compaction could not produce a usable projection. Callers may retry.
var ErrCompactionRequired = errors.New("context exceeds provider limit and compaction failed")

// ErrNoFoldableRegion is the terminal compaction outcome (task 424): the
// context is over the maintenance threshold but nothing foldable remains, so
// retrying over the same session state can never succeed. The desktop
// cold-cache loop parks such sessions until new activity re-arms them instead
// of retrying every tick. The text is the historical reason string so wrapped
// messages stay byte-identical.
var ErrNoFoldableRegion = errors.New("context is above the maintenance threshold but no foldable region remains")

// modelVisibleMessages returns the provider-bound message list: a valid
// projection plus any post-projection appends, otherwise a view over the full
// canonical transcript. LocalOnly stripping still happens in
// prepareSamplingRequest.
//
// 任务719: an unusable projection no longer serves the raw canonical transcript
// unconditionally — once it outgrows the hard input ceiling the view degrades
// to a bounded recent-tail window (boundedTailView), so the request cannot
// overflow the window while compaction rebuilds the projection.
//
// tl1203: an unusable projection whose BODY is still in memory (content drift,
// a lineage-mismatched sidecar) never falls back to the full canonical
// transcript at all — the last projection keeps serving (its covered digest
// plus the uncovered canonical tail, spliced by modelVisibleFromProjection)
// while a background rebuild replaces it. No competitor falls back to the full
// transcript after compaction either: codex physically rewrites the
// transcript, zcode edits its SQLite store in place, DSH snapshot projections
// never keep a full event stream to fall back to. Serving the stale fold is
// the fail-open view; the full-canonical shape remains only for explicit
// semantic invalidations (rewind clears the body) and body-less episodes.
func (a *Agent) modelVisibleMessages() []provider.Message {
	if a == nil || a.sess.conversation == nil {
		return nil
	}
	msgs, version := a.sess.conversation.snapshotMessagesVersion()
	a.sess.compactionMu.Lock()
	st := a.sess.compactionState
	a.sess.compactionMu.Unlock()
	// tl1983: the verdict label is computed ONCE and shared by the valid gate
	// and the stale/foreign branches below (projectionValid is exactly
	// "reason is none" — projection.go's single logic source), so the large
	// covered-prefix hash is never computed twice per request.
	failReason := projectionInvalidReason(st, msgs)
	if failReason == projectionFailNone {
		// 任务638: a lineage-key change (model hot switch) must not invalidate
		// the fold — finalize the namespace rebind on the wire path so the view
		// stays projected and the destination's cache namespace takes over.
		a.rebindProjectionLineage(st, msgs)
		if visible := modelVisibleFromProjection(st.Projection, msgs); len(visible) > 0 {
			// 任务719: the projection is authoritative again — forget the
			// degraded-window evaluation so a later episode starts fresh.
			a.sess.tailView.clear()
			// tl1203: a valid projection ends the stale-serving episode; the
			// next invalidation gets its own forced rebuild.
			a.sess.staleRebuildArmed.Store(false)
			return visible
		}
	}
	// tl1203: stale-serving branch. The projection body is present but its
	// covered-prefix check failed — serve the old fold over the CURRENT
	// canonical tail instead of the full transcript. The splice is exactly the
	// valid-path shape (covered digest, live system refresh, canonical
	// messages past CoveredCount verbatim), so the only stale part is the
	// summarized prefix — never the recent turns.
	//
	// tl1586: the splice itself is now bounded — when the fold covers a small
	// prefix of a multi-window canonical, the spliced view is nearly the full
	// transcript (the content_mismatch incident's 1064450 tokens against a 1M
	// window) and every request overflowed until the forced rebuild landed.
	// At or above the hard input ceiling the splice degrades through the same
	// tail-window construction as the body-less fallback; below it the
	// tl1203 shape passes through unchanged.
	//
	// tl1983 校验源锚定: a body whose sealed covered prefix PROVABLY belongs
	// to a different transcript lineage is not this binding's stale fold —
	// splicing it into the wire would serve another lineage's history (the
	// 20261203 13:21 tab×disk shape served a 783-message foreign fold against
	// a 279-message live view). The state stays installed untouched (its own
	// lineage's read paths still own it; nothing is deleted here) and this
	// view degrades exactly like a body-less projection while the forced
	// rebuild folds THIS transcript.
	if len(st.Projection.Messages) > 0 {
		if failReason != projectionFailForeignPairing {
			if visible := modelVisibleFromProjection(st.Projection, msgs); len(visible) > 0 {
				a.sess.tailView.clear()
				visible = a.boundedStaleSpliceView(visible, version, st.Projection.ProjectionVersion)
				a.kickStaleProjectionRebuild()
				return visible
			}
		} else {
			a.kickForeignPairingRebuild()
		}
	}
	return a.boundedTailView(msgs, version)
}

// rebindProjectionLineage follows a lineage-key change (任务638 model hot
// switch): when the projection body still matches the canonical covered
// prefix, the state's cache namespace is rewritten to the current destination
// key and the sidecar is republished — the runtime counterpart of
// LoadProjectionSidecar's key-change fallback, so both entry points share one
// policy. The strong reasoning-replay overlay is cleared with the namespace:
// its repair cutoff is indexed against the old model's thinking wire shape,
// while the projection body itself (model-agnostic) stays.
func (a *Agent) rebindProjectionLineage(st CompactionState, msgs []provider.Message) {
	if len(st.Projection.Messages) == 0 {
		return
	}
	key := a.currentPromptCacheKey()
	if key == "" {
		return
	}
	// Cheap gate first: the common (unchanged lineage) case is a string
	// compare; the covered-prefix hash only runs when the key actually moved.
	if normalized, ok := lineageKeyCompatible(st.PromptCacheKey, key); ok && normalized == st.PromptCacheKey {
		return
	}
	if !projectionContentValid(st, msgs) {
		// Real content drift: the invalidation flow owns the drop — a rebind
		// must never resurrect a stale fold.
		return
	}
	a.sess.compactionMu.Lock()
	// Re-check under the lock: a concurrent writer may have replaced the state
	// (new projection generation) between the snapshot and now.
	if a.sess.compactionState.Projection.ProjectionVersion != st.Projection.ProjectionVersion {
		a.sess.compactionMu.Unlock()
		return
	}
	a.sess.compactionState.PromptCacheKey = key
	err := a.persistCompactionStateLocked()
	// tl2257 写口对账断言（只观测）：lineage 键重写后的 sidecar 重发布出口。
	auditProjectionWriteExit(a.sess.path, "lineage_rebind", a.sess.compactionState, msgs)
	a.sess.compactionMu.Unlock()
	// The overlay is thinking-format specific; the projected history is not.
	a.sess.clearReasoningReplayStrongProjection()
	if err != nil {
		slog.Warn("agent: persist rebound projection lineage", "err", err)
	}
	slog.Info("agent: context projection rebound to current lineage",
		"writer", SessionWriterID(), "projection_version", st.Projection.ProjectionVersion)
}

func (a *Agent) currentProjectionVersion() uint64 {
	if a == nil {
		return 0
	}
	a.sess.compactionMu.Lock()
	defer a.sess.compactionMu.Unlock()
	return a.sess.compactionState.Projection.ProjectionVersion
}

// currentCompactionGeneration is the maintenance-domain generation counter
// (tl1670). It advances on every maintenance outcome — a fold applied
// (maintenance_commit.go), a pass failed or blocked (context_receipt.go
// recordContextMaintenanceOutcome) — even when the transcript and the
// projection version stay put. Consumers that memoise a context reading key
// on it so a maintenance outcome always forces a fresh read instead of
// serving the pre-outcome number.
func (a *Agent) currentCompactionGeneration() uint64 {
	if a == nil {
		return 0
	}
	a.sess.compactionMu.Lock()
	defer a.sess.compactionMu.Unlock()
	return a.sess.compactionState.Generation
}

// currentPromptCacheKey is the lineage key for the bound session + model.
func (a *Agent) currentPromptCacheKey() string {
	if a == nil {
		return ""
	}
	a.sess.compactionMu.Lock()
	defer a.sess.compactionMu.Unlock()
	return a.currentPromptCacheKeyLocked()
}

func (a *Agent) currentPromptCacheKeyLocked() string {
	// Task 602: the key carries the effective ref so a hot switch lands the
	// destination's cache namespace from its first request.
	return promptCacheKey(a.workspaceID, BranchID(a.sess.path), a.destinationModelRef())
}

// InvalidateProjection drops the in-memory and on-disk projection after
// lineage-changing operations (rewind, branch, fork). 任务638: a model change
// is not on this list — it rebinds the cache namespace (rebindProjectionLineage)
// and keeps a content-valid projection.
func (a *Agent) InvalidateProjection() {
	a.invalidateProjection("explicit")
}

// invalidateProjection is InvalidateProjection with the trigger recorded for
// the drop log (task 549): invalidation is the moment the model-visible view
// falls back to the full canonical transcript, so the drop must leave a trail.
func (a *Agent) invalidateProjection(reason string) {
	if a == nil {
		return
	}
	// A strong reasoning-replay overlay is indexed against the old canonical
	// history. Clear it together with the compaction projection so rewind,
	// branch, and model/system lineage changes cannot reuse a stale anchor.
	a.sess.clearReasoningReplayStrongProjection()
	a.sess.compactionMu.Lock()
	path := a.sess.path
	hadProjection := len(a.sess.compactionState.Projection.Messages) > 0
	a.sess.compactionState = CompactionState{}
	a.sess.compactionMu.Unlock()
	if hadProjection {
		var msgs []provider.Message
		if a.sess.conversation != nil {
			msgs, _ = a.sess.conversation.snapshotMessagesVersion()
		}
		slog.Info("agent: context projection invalidated",
			"writer", SessionWriterID(), "reason", reason,
			"msgs", len(msgs),
			"canonical_tokens", estimateMessagesTokens(modelInputMessages(msgs)))
	} else {
		slog.Debug("agent: context projection already absent on invalidation",
			"writer", SessionWriterID(), "reason", reason)
	}
	a.sess.compaction.stuck = false
	a.sess.compaction.stuckInputHash = ""
	a.sess.compaction.consecutive = 0
	a.sess.compaction.failedTurn.Store(0)
	a.sess.compaction.lastTurn.Store(0)
	// 任务516④: a lineage change starts a new fallback episode — let its
	// first maintenance check warn immediately instead of waiting out the
	// previous episode's throttle. tl1562 G1: the suppressed counter is the
	// throttle's other half and resets with it.
	a.sess.compaction.fallbackWarnAt = time.Time{}
	a.sess.compaction.fallbackWarnSuppressed = 0
	// tl1203: a new invalidation episode re-arms the forced stale rebuild.
	a.sess.staleRebuildArmed.Store(false)
	if path != "" {
		if err := RemoveCompactionState(path); err != nil {
			slog.Warn("agent: remove context projection", "err", err)
		}
	}
	a.kickProjectionRebuild(reason)
}

// projectionRebuildTimeout bounds ONE Prepare round of the background rebuild
// so a wedged summary stream cannot pin a goroutine (and the singleflight
// slot) indefinitely.
//
// tl2105 (20261208 现场， defect3-B 面)：5 分钟轮预算杀得死每一轮大 fold
// pass——单发摘要的 TTFT 一项就是 230s（86 万 token prefill），其 chunked
// fallback 实测 11′36″；两轮 rebuild 分别死在 round_ms=301794/301889（正好
// 5min 轮预算到期）的 "context deadline exceeded" 上，四轮全灭、会话停在
// 3.2M。轮预算现取 20 分钟，覆盖「单发失败 + 分块兜底」的完整一轮；wedged
// 流的最坏占用同步放大到 20 分钟，这是把轮次跑完的代价。注意 tl1889 之后
// rebuild 的 fold 已不是旧注释声称的 1/4 段——fold 规划退役了段预算，压的是
// #9572 safe cap（≈94% 窗口）前缀，大 fold 轮是它的常态形态而非例外。
const projectionRebuildTimeout = 20 * time.Minute

// 任务813 rebuild-episode bounds. An oversized session (调研-2 shape: canonical
// several windows past the hard ceiling) rarely returns under the fold trigger
// in one Prepare round, so the kick loops bounded rounds until the projection
// is usable again and the visible view sits back under the fold trigger.
// Every round folds the pressure ladder's planned region — since tl1889 the
// fold is capped to the #9572 safe summary prefix (≈94% of the window), NOT
// the retired quarter-window segment, so a near-window single summary inside
// a round is the expected shape (tl2105: see projectionRebuildTimeout for the
// round-budget consequences). The round budget is the hard spending cap; past
// it the installed segments persist and the normal track (next request's
// pressure preflight, cold-cache tick) continues.
const (
	projectionRebuildMaxRounds   = 4 // Prepare transactions per kick episode
	projectionRebuildMaxFailures = 2 // consecutive failed rounds before giving up
)

// kickProjectionRebuild restores a projection in the background right after an
// invalidation or sidecar drop left the session without one (task 549). The
// old behavior waited for the next sampling round, so any request or readout
// in the meantime measured the FULL canonical transcript — on a large session
// that is the canonical-level spike the context panel showed.
//
// The kick is gated to sessions at or above the compaction trigger, with one
// 任务813 exception: the degraded tail view (任务719) caps the visible
// estimate at 0.60x window — below the 0.80x fold trigger — so the bare
// ContextUsedTokens gate silently skipped the kick for exactly the oversized
// invalid-projection sessions the rebuild exists for (the 调研-2 regression:
// the panel pinned at "投影失效 · 全量回退中" with no background recovery,
// because the degraded view hid the pressure the gate looks for). While a
// degraded episode is active — tail view live, meaning the projection is
// unusable and the canonical view is past the hard ceiling — the rebuild is
// always forced. Prepare single-flights on compactionRunMu, and
// rebuildPending deduplicates the kicks themselves so a burst of rewrites
// (multi-writer rewind storms) cannot queue one summary per invalidation.
func (a *Agent) kickProjectionRebuild(reason string) {
	if a == nil || a.svc.prov == nil {
		return
	}
	fold := a.compactTrigger()
	if fold <= 0 {
		return
	}
	// ContextUsedTokens first: evaluating it is what builds (and activates)
	// the degraded tail view on a fresh episode, so the active() read below
	// sees the episode this kick is deciding about.
	used := a.ContextUsedTokens()
	degraded := a.sess.tailView.active()
	if used < fold && !degraded {
		return
	}
	a.armRebuildEpisode(reason)
}

// kickStaleProjectionRebuild (tl1203) forces the background rebuild while a
// stale projection body serves the wire. The pressure gates cannot arm it on
// their own: the stale view sits far below the fold trigger, so
// kickProjectionRebuild's `used < fold` gate would silently skip exactly the
// episode this rebuild exists for. One forced episode per stale-serving
// episode (staleRebuildArmed) — an episode that cannot converge hands back to
// the normal track instead of re-summarizing an oversized canonical on every
// request (the 978 finding: the bigger the canonical, the harder the summary).
func (a *Agent) kickStaleProjectionRebuild() {
	if a == nil || a.svc.prov == nil {
		return
	}
	if a.compactTrigger() <= 0 {
		return
	}
	if !a.sess.staleRebuildArmed.CompareAndSwap(false, true) {
		return
	}
	if !a.armRebuildEpisode("stale_projection_serving") {
		// A rebuild is already in flight — that episode IS this stale view's
		// rebuild attempt. If it lands, the valid path clears the flag; if it
		// fails, the episode stays consumed (no per-request re-summarizing).
		return
	}
}

// kickForeignPairingRebuild (tl1983) forces the background rebuild while the
// installed body provably belongs to a different transcript lineage (the
// validation-source mismatch): the pressure gates cannot arm it on their own —
// the foreign pairing's view is degraded (bounded tail), so kickProjectionRebuild's
// `used < fold` gate would skip exactly this episode. Same one-forced-episode
// discipline as kickStaleProjectionRebuild: the staleRebuildArmed latch dedupes
// against the serve-path and observation-path kicks (both shapes share the
// "this body cannot serve, force one rebuild" episode semantics and the same
// latch lifecycle — a valid projection serving again clears it), and the
// episode's label names the pairing instead of staleness.
//
// Never call this from inside ContextUsedTokens' evaluation chain with the
// pressure form: kickProjectionRebuild re-enters ContextUsedTokens (which
// evaluates modelVisibleMessages) and would recurse; this variant arms the
// episode directly, exactly like kickStaleProjectionRebuild.
func (a *Agent) kickForeignPairingRebuild() {
	if a == nil || a.svc.prov == nil {
		return
	}
	if a.compactTrigger() <= 0 {
		return
	}
	if !a.sess.staleRebuildArmed.CompareAndSwap(false, true) {
		return
	}
	a.armRebuildEpisode(projectionFailForeignPairing)
}

// foldRangesDegradedTL2042 (tl2042 B 段) logs once when a rebuild episode
// installed a projection that lost the fold-range registration the episode
// started from: old records > 0 while the installed state carries none. The
// registration (tl2007) is what translates a ranges note's #n citations to
// canonical positions; losing it silently degrades those citations to the
// computed-intervals path. tl2007's commit carry means healthy rebuilds keep
// the records, so this line firing names a real loss (a mid-episode lineage
// reset, or a future commit path forgetting the carry) — the trail a later
// "#n 引用错位" report reconstructs its root cause from. Info level, same
// density class as SaveCompactionState's publish line. logged dedupes within
// one episode; oldCount <= 0 short-circuits (nothing to lose).
func (a *Agent) foldRangesDegradedTL2042(oldCount int, reason string, logged *bool) {
	if *logged || oldCount <= 0 {
		return
	}
	a.sess.compactionMu.Lock()
	remaining := len(a.sess.compactionState.FoldRanges)
	session := a.sess.path
	a.sess.compactionMu.Unlock()
	if remaining > 0 {
		return
	}
	*logged = true
	slog.Info("agent: fold_ranges_degraded — projection rebuild lost the fold-range registration",
		"writer", SessionWriterID(),
		"old_records", oldCount,
		"remaining_records", remaining,
		"session", session,
		"reason", reason)
}

// armRebuildEpisode arms the singleflight background rebuild goroutine
// (任务549): rebuildPending deduplicates so a burst of invalidations queues
// one episode, not one per trigger. Reports whether this call armed it.
func (a *Agent) armRebuildEpisode(reason string) bool {
	if !a.sess.rebuildPending.CompareAndSwap(false, true) {
		return false
	}
	// tl2042: snapshot the fold-range registration the episode starts from,
	// so the install point can detect a rebuild that lost it.
	a.sess.compactionMu.Lock()
	oldFoldRanges := len(a.sess.compactionState.FoldRanges)
	a.sess.compactionMu.Unlock()
	degradedLogged := false
	go func() {
		defer a.sess.rebuildPending.Store(false)
		episodeStart := time.Now()
		slog.Info("agent: rebuilding context projection after invalidation",
			"writer", SessionWriterID(), "reason", reason)
		failures := 0
		for round := 1; round <= projectionRebuildMaxRounds; round++ {
			if a.projectionRebuildSettled() {
				slog.Info("agent: post-invalidation projection rebuilt",
					"reason", reason, "rounds", round, "elapsed_ms", time.Since(episodeStart).Milliseconds())
				return
			}
			// 任务813: a round that neither errors nor moves the projection
			// version is parked behind the maintenance gates (blocked receipt,
			// stuck view) or has nothing foldable — burning the remaining
			// rounds against it changes nothing, so the episode stops and the
			// normal retry rhythm owns the next attempt.
			startVersion := a.currentProjectionVersion()
			roundStart := time.Now()
			ctx, cancel := context.WithTimeout(context.Background(), projectionRebuildTimeout)
			_, err := a.contextManager().Prepare(ctx, ContextPreparePolicy{Trigger: CompactionTriggerPressure})
			cancel()
			roundMs := time.Since(roundStart).Milliseconds()
			if err != nil {
				if errors.Is(err, context.Canceled) {
					// Shutdown owns the goroutine; neither a failure nor a retry.
					return
				}
				failures++
				// 任务813: every installed segment is durable, so a failed round
				// retries from the committed prefix instead of giving the episode
				// up after one try (the pre-813 single-shot shape).
				if failures >= projectionRebuildMaxFailures {
					slog.Warn("agent: post-invalidation projection rebuild failed",
						"reason", reason, "rounds", round, "consecutive_failures", failures,
						"round_ms", roundMs, "elapsed_ms", time.Since(episodeStart).Milliseconds(), "err", err)
					return
				}
				slog.Warn("agent: post-invalidation projection rebuild round failed — retrying",
					"reason", reason, "rounds", round, "round_ms", roundMs, "err", err)
				continue
			}
			failures = 0
			if a.currentProjectionVersion() == startVersion {
				slog.Warn("agent: post-invalidation projection rebuild parked — no progress this round",
					"reason", reason, "rounds", round, "round_ms", roundMs, "elapsed_ms", time.Since(episodeStart).Milliseconds())
				return
			}
			// tl2042: an install landed this round — the moment a rebuild can
			// have lost the fold-range registration.
			a.foldRangesDegradedTL2042(oldFoldRanges, reason, &degradedLogged)
		}
		if a.projectionRebuildSettled() {
			slog.Info("agent: post-invalidation projection rebuilt",
				"reason", reason, "rounds", projectionRebuildMaxRounds, "elapsed_ms", time.Since(episodeStart).Milliseconds())
			return
		}
		// Round budget exhausted with the view still above the fold trigger.
		// The installed segments persist; the normal track (next request's
		// pressure preflight, cold-cache tick) continues from here — the
		// session never returns to the unbounded full-canonical fallback.
		slog.Warn("agent: post-invalidation projection rebuild round budget exhausted — normal track continues",
			"reason", reason, "rounds", projectionRebuildMaxRounds, "elapsed_ms", time.Since(episodeStart).Milliseconds())
	}()
	return true
}

// projectionRebuildSettled reports whether the rebuild episode is over: a
// usable projection is installed again AND the visible view sits back under
// the fold trigger, so the normal compaction track owns the session from here.
// A valid projection alone is not enough — a mid-catch-up fold leaves a large
// spliced tail that the next rounds still need to shrink.
func (a *Agent) projectionRebuildSettled() bool {
	if a == nil || a.sess.conversation == nil {
		return true
	}
	msgs, _ := a.sess.conversation.snapshotMessagesVersion()
	a.sess.compactionMu.Lock()
	st := a.sess.compactionState
	a.sess.compactionMu.Unlock()
	if !projectionValid(st, msgs) {
		return false
	}
	visible := modelVisibleFromProjection(st.Projection, msgs)
	if len(visible) == 0 {
		return false
	}
	return a.estimatedVisibleRequestTokens(visible) < a.compactTrigger()
}

// InvalidateProjectionIfStale keeps the projection when it still matches the
// current transcript and performs the full invalidation otherwise. History
// rewrites that only touch messages past CoveredCount keep their fold.
func (a *Agent) InvalidateProjectionIfStale() {
	if a == nil {
		return
	}
	// This helper is called after a history rewrite even when the existing
	// compaction fold remains valid (for example a tail-only rewind). The
	// reasoning-replay overlay still belongs to the pre-rewrite shape.
	a.sess.clearReasoningReplayStrongProjection()
	a.sess.compactionMu.Lock()
	st := a.sess.compactionState
	if len(st.Projection.Messages) > 0 && a.sess.conversation != nil {
		msgs, _ := a.sess.conversation.snapshotMessagesVersion()
		if projectionValid(st, msgs) {
			a.sess.compactionMu.Unlock()
			return
		}
	}
	a.sess.compactionMu.Unlock()
	a.invalidateProjection("stale_history_rewrite")
}

// LoadProjectionSidecar loads the context sidecar into the agent. Corrupt or
// incompatible state is dropped so the next request rebuilds from canonical.
// Sidecars whose PromptCacheKey does not match the current agent lineage are
// discarded without deleting the file (another model may still own it).
func (a *Agent) LoadProjectionSidecar(sessionPath string) {
	if a == nil {
		return
	}
	a.sess.compactionMu.Lock()
	a.sess.path = sessionPath
	a.sess.compactionState = CompactionState{}
	a.sess.checkpointState = "none"
	a.sess.compactionMu.Unlock()
	if sessionPath == "" {
		a.resetCompactionState()
		return
	}
	tr := beginProjectionSidecarTrace(sessionPath)
	traceOutcome := "unknown"
	traceMsgs := 0
	if a.sess.conversation != nil {
		traceMsgs = a.sess.conversation.Len()
	}
	defer func() {
		tr.finish(traceOutcome, traceMsgs)
	}()
	readStart := sessionLoadNow()
	st, ok, err := loadCompactionStateFn(sessionPath)
	tr.record("sidecar_read", sessionLoadNow().Sub(readStart))
	if err != nil {
		traceOutcome = "corrupt"
		slog.Warn("agent: load context projection", "err", err)
		_ = RemoveCompactionState(sessionPath)
		a.resetCompactionState()
		// tl2152: canonical 摘要权威道——主记录自带摘要链时直接重建投影，
		// 不回退全量重算；无摘要（存量会话）走既有 kick。
		if a.tryInstallCanonicalSummaryRecovery("sidecar_corrupt") {
			traceOutcome = "canonical_recovered"
			return
		}
		kickStart := sessionLoadNow()
		a.kickProjectionRebuild("sidecar_corrupt")
		tr.record("rebuild_kick", sessionLoadNow().Sub(kickStart))
		return
	}
	if !ok {
		traceOutcome = "missing"
		a.resetCompactionState()
		// tl2152: 删侧车自愈入口——canonical 摘要链优先（权威道），失败才
		// kick 全量重算（存量会话形态）。
		if a.tryInstallCanonicalSummaryRecovery("sidecar_missing") {
			traceOutcome = "canonical_recovered"
			return
		}
		kickStart := sessionLoadNow()
		a.kickProjectionRebuild("sidecar_missing")
		tr.record("rebuild_kick", sessionLoadNow().Sub(kickStart))
		return
	}
	// tl1785 伴生修复: restore the process-local transcript version trail from
	// the sidecar's monotonic record BEFORE any validation branch, so every
	// outcome (restored, dropped, kept-stale) keeps saving a monotonic
	// transcript_version instead of collapsing to 0 after a restart.
	if a.sess.conversation != nil {
		a.sess.conversation.FloorTranscriptVersion(max(st.TranscriptVersion, st.Projection.TranscriptVersion))
	}
	validateStart := sessionLoadNow()
	var msgs, preRepair []provider.Message
	if a.sess.conversation != nil {
		msgs, preRepair = a.sess.conversation.projectionValidationMessages()
		traceMsgs = len(msgs)
	}
	needsNormalization := migratePromotedCoveredPrefixHash(&st, msgs)
	a.sess.compactionMu.Lock()
	key := a.currentPromptCacheKeyLocked()
	normalized, keyOK := lineageKeyCompatible(st.PromptCacheKey, key)
	// Keep receipt-only blocked/failed sidecars (no projection body) and legacy
	// top-level BlockedInputHash so generation-scoped suppressions survive restart.
	hasMaintenanceSignal := st.Projection.CoveredPrefixHash != "" ||
		st.BlockedInputHash != "" ||
		(st.LastReceipt != nil && (st.LastReceipt.Status == "blocked" || st.LastReceipt.Status == "failed" ||
			st.LastReceipt.Status == "applied"))
	if key != "" && !keyOK {
		// Lineage key changed (upgrade, model/workspace switch). Rebind when
		// the projection body still matches the canonical covered prefix.
		contentValid := projectionContentValid(st, msgs)
		if !contentValid && migrateLegacyCoveredPrefixHash(&st, msgs, preRepair) {
			contentValid = true
			needsNormalization = true
		}
		// tl1651 修复③: the same legitimate migration lane extends to a load
		// repair that rewrote provider-visible bytes (A1): a sidecar whose
		// stored hash matches the pre-repair disk prefix re-anchors to the
		// repaired transcript instead of being dropped on the key-change path.
		if !contentValid && migrateLoadRepairedPrefixHash(&st, msgs, preRepair) {
			contentValid = true
			needsNormalization = true
		}
		// tl1938: consumer-side migration for pre-fix sidecars whose stored
		// hashes were sealed over raw invalid UTF-8 bytes (`\ufffd` JSON escape
		// vs post-reload literal U+FFFD). Dual 128-bit SHA-256 proof stays
		// fail-closed against real content rewrites.
		if !contentValid && migrateInvalidUTF8PrefixHash(&st, msgs) {
			contentValid = true
			needsNormalization = true
		}
		// tl2366: the graft lane also serves the lineage-change branch — a
		// model/workspace switch must only invalidate the provider cache
		// anchor, never discard a prepend relation the corpus can prove.
		if !contentValid && migrateGraftedPrependedPrefixHash(&st, msgs) {
			contentValid = true
			needsNormalization = true
		}
		if contentValid {
			normalized, keyOK = key, true
			// tl2366: 旧 lineage key 下的缓存锚随重绑一并失效 — 不复用旧
			// 模型的缓存标识；下一次请求按断点重新计量。
			if st.LastReceipt != nil && !st.LastReceipt.CacheBreak {
				receipt := *st.LastReceipt
				receipt.CacheBreak = true
				st.LastReceipt = &receipt
			}
		}
	}
	if (key != "" && !keyOK) || !hasMaintenanceSignal {
		a.sess.compactionState = CompactionState{}
		a.sess.checkpointState = "none"
		a.sess.compactionMu.Unlock()
		// Task 549: record every drop that forces a rebuild — a lineage change
		// (model/workspace switch, upgrade) or a sidecar with no usable
		// projection body. This was invisible before: the panel then showed
		// canonical-level numbers with no trail to explain them. tl1203 keeps
		// the drop itself: a sidecar whose body cannot be verified against the
		// transcript on FIRST LOAD never serves the wire — the background
		// rebuild below, with the 任务719 tail view as the over-ceiling
		// stopgap, owns the gap. The running-process stale-serving branch in
		// modelVisibleMessages is the tl1203 fix; it only trusts bodies that
		// this process folded itself.
		reason := "no_maintenance_signal"
		if !keyOK {
			reason = "lineage_key_changed"
		}
		args := []any{
			"writer", SessionWriterID(), "reason", reason,
			"stored_key", st.PromptCacheKey != "", "key_matched", keyOK,
			"msgs", len(msgs),
			"canonical_tokens", estimateMessagesTokens(modelInputMessages(msgs)),
		}
		// tl1651 修复④: a lineage rejection with only key_matched=false cannot
		// name WHICH segment moved — the 20261116 21:24 effort-switch incident
		// logged lineage_key_changed twice within seconds and the segment (was
		// it a branch retarget via snapshot recovery, a workspace change, or a
		// model ref change?) stayed unattributable. The per-segment diff closes
		// that gap; matching keys add nothing (zero behavior on the green path).
		if !keyOK {
			args = append(args, lineageKeyDiffArgs(st.PromptCacheKey, key)...)
		}
		slog.Info("agent: context projection not restored", args...)
		// tl2152: canonical 权威道兜底——receipts-only 侧车或 lineage 变更丢弃
		// 后，主记录自带摘要链时仍可零 LLM 重建（新 state 用当前 lineage key，
		// 与旧侧车的 key 失配无关），不回退全量重算。
		if a.tryInstallCanonicalSummaryRecovery(reason) {
			tr.record("sidecar_validate", sessionLoadNow().Sub(validateStart))
			traceOutcome = "canonical_recovered"
			return
		}
		tr.record("sidecar_validate", sessionLoadNow().Sub(validateStart))
		traceOutcome = reason
		kickStart := sessionLoadNow()
		a.kickProjectionRebuild(reason)
		tr.record("rebuild_kick", sessionLoadNow().Sub(kickStart))
		return
	}
	// Only rewrite legacy native-editing lineage keys; exact matches stay pure-read.
	if keyOK && key != "" && normalized != st.PromptCacheKey {
		st.PromptCacheKey = normalized
		needsNormalization = true
	}
	// Only mark restored when the projection still matches the transcript.
	// tl1651: projectionInvalidReason shares one logic source with
	// projectionContentValid (valid == reason empty), so the fail path now
	// carries a distinct label per failure exit instead of one opaque
	// "projection_body_invalid".
	failReason := projectionInvalidReason(st, msgs)
	if failReason != projectionFailNone && migrateLegacyCoveredPrefixHash(&st, msgs, preRepair) {
		needsNormalization = true
		failReason = projectionInvalidReason(st, msgs)
	}
	// tl1651 修复③ (A1): a hash_mismatch whose diagnosis attributes the
	// rewrite to THIS load's deterministic repair (stored == pre-repair disk
	// prefix, first sanitized fingerprint shared) migrates the stored hash to
	// the repaired transcript instead of discarding a healthy fold. The gates
	// inside migrateLoadRepairedPrefixHash keep real third-party rewrites
	// fail-closed (tl1203 semantics intact); on success the re-validated body
	// serves the wire and the normalized sidecar is republished below via
	// persistCompactionStateLocked.
	if failReason != projectionFailNone && migrateLoadRepairedPrefixHash(&st, msgs, preRepair) {
		needsNormalization = true
		failReason = projectionInvalidReason(st, msgs)
	}
	// tl1938: consumer-side migration for pre-fix sidecars whose hashes drifted
	// solely from Go json.Marshal's `\ufffd` vs literal U+FFFD asymmetry on
	// invalid UTF-8 tool outputs.
	if failReason == projectionFailHashMismatch && migrateInvalidUTF8PrefixHash(&st, msgs) {
		needsNormalization = true
		failReason = projectionInvalidReason(st, msgs)
	}
	// tl2106: consumer-side migration for the pre-repair-merge prepend shape
	// (the 新17 20261208 incident). GraftSessionExternalPrefix prepends the
	// displaced backup chain after the identity preamble, so the sealed
	// covered-prefix hash could never match again and the body dropped to a
	// full-history rebuild (billed = full). A content-level corpus proof
	// (migrateGraftedPrependedPrefixHash) re-anchors the fold to the merged
	// transcript instead — sidecar form unchanged, zero one-time cost.
	if failReason == projectionFailHashMismatch && migrateGraftedPrependedPrefixHash(&st, msgs) {
		needsNormalization = true
		failReason = projectionInvalidReason(st, msgs)
	}
	valid := failReason == projectionFailNone
	keptStale := false
	// tl2128: set when the bookmark-anchored recovery rebuilt a valid
	// projection in the drop branch — the state is installed, republished
	// through the needsNormalization lane, and traced as
	// "bookmark_recovered" instead of "dropped".
	recovered := false
	// tl2152: set when the canonical-summary lane (not the tl2128 bookmark
	// lane) produced the recovery — traced as "canonical_recovered".
	canonicalRecovered := false
	if !valid && len(st.Projection.Messages) > 0 {
		// tl1651 打点 a/b: attribute the drop BEFORE the body is discarded —
		// the diagnosis reads st's stored hashes. hash_mismatch additionally
		// gets the first-divergence evidence (index, both hashes, role/origin,
		// and which corpus localized it: this load's transcript repair vs the
		// sidecar's persisted per-message fingerprints). The 20261116 14:45
		// incident logged only "projection_body_invalid"; this line is the
		// answer to "hash 对不上，差在哪".
		if failReason == projectionFailHashMismatch {
			ev := diagnoseProjectionMismatch(st, msgs, preRepair)
			slog.Warn("agent: context projection body invalid — covered prefix hash mismatch",
				"writer", SessionWriterID(), "reason", failReason,
				"covered_count", ev.CoveredCount,
				"stored_prefix_hash", ev.StoredPrefixHash,
				"current_prefix_hash", ev.CurrentPrefixHash,
				"mismatch_source", ev.Source,
				"diff_pipeline_index", ev.DiffIndex,
				"diff_canonical_index", ev.DiffCanonicalIndex,
				"stored_msg_hash", ev.StoredMsgHash,
				"current_msg_hash", ev.CurrentMsgHash,
				"diff_role", ev.DiffRole,
				"diff_origin", ev.DiffOrigin,
				"stored_pipeline_len", ev.StoredMsgLen,
				"current_pipeline_len", ev.CurrentMsgLen,
				"load_repair_transcript", len(preRepair) > 0,
				"canonical_msgs", len(msgs))
		} else {
			slog.Warn("agent: context projection body invalid",
				"writer", SessionWriterID(), "reason", failReason,
				"covered_count", st.Projection.CoveredCount,
				"sidecar_updated_at", st.UpdatedAt.UTC().Format(time.RFC3339),
				"canonical_msgs", len(msgs))
		}
		// tl1785 降级保留 (gates corrected tl1831c): a hash_mismatch attributable
		// to the transcript-repair rewrite family (NormalizeSession repairs
		// accumulated across loads, or an installer upgrade's normalization
		// rules — the tl1116 recurrence family) keeps the body marked stale
		// instead of discarding it. The stored hash is NOT re-anchored and the
		// sidecar is NOT republished (pure-read load preserved); the body stays
		// content-invalid, so it serves only through the tl1203 bounded stale
		// splice and the forced rebuild below replaces it with a fresh,
		// hash-aligned fold. Every non-attributable shape still drops
		// fail-closed; the verdict's refusal class names why (tl1651 修复方向 a:
		// structural / content / no_divergence).
		verdict := projectionDriftKeepVerdict{}
		if failReason == projectionFailHashMismatch {
			verdict = projectionRepairDriftKeepVerdict(st, msgs)
		}
		if len(verdict.keep) > 0 {
			keptStale = true
			n := st.Projection.CoveredCount
			slog.Warn("agent: projection sidecar body kept stale — repair-drift covered-prefix mismatch",
				"writer", SessionWriterID(),
				"mismatch", failReason,
				"keep_reason", "repair_drift_family",
				"covered_count", n,
				"projection_version", st.Projection.ProjectionVersion,
				"transcript_version", st.TranscriptVersion,
				"canonical_messages", len(msgs),
				"stored_prefix_hash", shortHash8(st.Projection.CoveredPrefixHash),
				"current_prefix_hash", shortHash8(coveredPrefixHash(msgs, n)),
				"diverging_slots", len(verdict.keep),
				"first_diverging_index", verdict.keep[0],
				"diverging_roles", strings.Join(verdict.keepRoles, "+"),
				"diverging_canonical_indexes", fmt.Sprint(verdict.keepCanonIdx),
				"load_repair_transcript", len(preRepair) > 0,
				"schema_version", st.SchemaVersion,
				"session", filepath.Base(a.sess.path))
		} else {
			// tl2128 摘要书签锚定恢复（部分1）: before the fail-closed drop, a
			// hash_mismatch body whose summary bookmarks validate (chain intact,
			// 标签闭合+内容完整, a full anchor present) rebuilds a valid
			// projection from them — canonical system + summary chain +
			// canonical[C:] — skipping the full-canonical fallback episode and
			// its full-price LLM rebuild (the 新17 941K shape). Every refusal
			// below keeps the established drop semantics.
			// tl2152 canonical 优先：主记录已带权威摘要链时，重建读 canonical
			// 而不依赖失配侧车的书签链；canonical 无摘要（存量会话）落回书签
			// 道兜底。两道共存不取代（§五-3）：有摘要走新路，无走书签道。
			if failReason == projectionFailHashMismatch {
				if rec, ok := a.recoverCanonicalSummaryProjection(msgs); ok {
					st = rec
					recovered = true
					canonicalRecovered = true
				}
			}
			if !recovered && failReason == projectionFailHashMismatch && st.SchemaVersion >= compactionStateSchemaV4 {
				if rec, ok := a.recoverBookmarkProjection(st, msgs); ok {
					st = rec
					recovered = true
				}
			}
			if !recovered {
				// Keep blocked receipts / telemetry; drop unusable projection body.
				// tl1203: first-load bodies that fail verification still drop — the
				// stale-serving branch only trusts folds this process installed. The
				// kick below re-arms the background rebuild for the gap.
				//
				// tl1644: name WHICH criterion failed and the readings behind it. The
				// 20261116 新14 incident dropped a healthy-applied sidecar here
				// (restart after a silent on-disk prefix rewrite) and the fallback
				// episode ended in a 719-message overflow diet; every reading this log
				// carries had to be reverse-engineered from the pre-repair backup. The
				// drop itself stays fail-closed — only the visibility is new.
				//
				// tl1785: the drop remains the default for every shape the new
				// attribution gates cannot prove — user/system edits, structural
				// rewrites, missing evidence corpus.
				mismatch := projectionInvalidReason(st, msgs)
				n := st.Projection.CoveredCount
				// tl1831c: name the stale-keep refusal class on the drop path —
				// structural (pipeline shape moved against the sealed corpus),
				// content (a user/system slot diverged: real divergence, the
				// tl1203 security钉 line), or the evidence gaps. Empty string when
				// the mismatch never reached the keep gate (pinned/legacy shapes).
				args := []any{
					"writer", SessionWriterID(),
					"mismatch", mismatch,
					"covered_count", n,
					"projection_version", st.Projection.ProjectionVersion,
					"transcript_version", st.TranscriptVersion,
					"canonical_messages", len(msgs),
					"stored_prefix_hash", shortHash8(st.Projection.CoveredPrefixHash),
					"current_prefix_hash", shortHash8(coveredPrefixHash(msgs, n)),
					"stored_pinned_hash", shortHash8(st.Projection.PinnedContextHash),
					"current_pinned_hash", shortHash8(pinnedContextCoverageHash(msgs, n)),
					"schema_version", st.SchemaVersion,
					"session", filepath.Base(a.sess.path),
				}
				if verdict.refusal != "" {
					args = append(args,
						"keep_refusal", verdict.refusal,
						"refusal_slot", verdict.detailIndex,
						"refusal_role", verdict.detailRole,
						"stored_pipeline_len", verdict.storedLen,
						"current_pipeline_len", verdict.currentLen)
				}
				slog.Warn("agent: projection sidecar body dropped — covered-prefix verification failed", args...)
				st.Projection = ContextProjection{}
			}
		}
		if recovered {
			valid = true
			needsNormalization = true
		}
	}
	tr.record("sidecar_validate", sessionLoadNow().Sub(validateStart))
	a.sess.compactionState = st
	if valid {
		switch {
		case canonicalRecovered:
			traceOutcome = "canonical_recovered"
		case recovered:
			traceOutcome = "bookmark_recovered"
		default:
			traceOutcome = "restored"
		}
		a.sess.checkpointState = "restored"
		if needsNormalization {
			persistStart := sessionLoadNow()
			if err := a.persistCompactionStateLocked(); err != nil {
				slog.Warn("agent: persist normalized projection lineage", "err", err)
			}
			// tl2257 写口对账断言（只观测）：load 侧 migrate/规范化后的
			// sidecar 重发布出口（repair/legacy-key/graft-prepend 迁移族）。
			auditProjectionWriteExit(a.sess.path, "load_normalize", st, msgs)
			tr.record("sidecar_persist", sessionLoadNow().Sub(persistStart))
		}
	} else {
		if keptStale {
			traceOutcome = "kept_stale"
		} else {
			traceOutcome = "dropped"
		}
		a.sess.checkpointState = "none"
	}
	a.sess.compactionMu.Unlock()
	if valid {
		// tl1651 打点 d: the restore-side end of the resume timeline — pairs
		// with "context sidecar loaded" and the transcript load/repair trail so
		// LoadSession(repair?) → sidecar read → validation verdict reads as one
		// ordered sequence in the log.
		slog.Info("agent: context projection restored",
			"writer", SessionWriterID(),
			"projection_version", st.Projection.ProjectionVersion,
			"covered_count", st.Projection.CoveredCount,
			"canonical_msgs", len(msgs),
			"load_repair_transcript", len(preRepair) > 0,
			"normalized", needsNormalization)
	}
	if !valid && len(st.Projection.Messages) == 0 {
		// Receipts-only sidecars and dropped unusable bodies: the next view is
		// the 任务719 degradation ladder until the background rebuild lands.
		// tl1651: the kick reason is now the specific fail-path label (the
		// rebuild episode's log line attributes itself accordingly).
		kickStart := sessionLoadNow()
		a.kickProjectionRebuild(kickReasonFromFail(failReason))
		tr.record("rebuild_kick", sessionLoadNow().Sub(kickStart))
	}
	if keptStale {
		// tl1785: the kept-stale body serves the next view through the tl1203
		// bounded splice, whose stale branch also forces the rebuild — arming
		// it here starts the episode one request earlier so the unverified
		// fold's stale window stays a single episode. staleRebuildArmed's CAS
		// dedupes against the serve-path kick.
		kickStart := sessionLoadNow()
		a.kickStaleProjectionRebuild()
		tr.record("rebuild_kick", sessionLoadNow().Sub(kickStart))
	}
}

// kickReasonFromFail maps a tl1651 fail-path label to the rebuild kick's
// reason string. body_empty keeps the historical "projection_body_invalid" —
// that path is the old opaque label's home turf (a sidecar with no usable
// body, receipts only or freshly dropped); the other labels are already
// precise and pass through unchanged.
func kickReasonFromFail(reason string) string {
	if reason == projectionFailBodyEmpty || reason == projectionFailNone {
		return "projection_body_invalid"
	}
	return reason
}

// lineageKeyCompatible reports whether a stored PromptCacheKey still belongs to
// the current session/model lineage. Legacy native context-editing keys used a
// "|context-editing-native-..." suffix on an otherwise matching base key.
func lineageKeyCompatible(stored, current string) (normalized string, ok bool) {
	stored, current = strings.TrimSpace(stored), strings.TrimSpace(current)
	if current == "" {
		// Unknown current lineage: accept any stored key as-is.
		return stored, true
	}
	if stored == "" {
		return "", false
	}
	if stored == current {
		return current, true
	}
	const nativeSuffix = "|context-editing-native"
	if strings.HasPrefix(stored, current+nativeSuffix) {
		return current, true
	}
	if i := strings.Index(stored, nativeSuffix); i > 0 && stored[:i] == current {
		return current, true
	}
	return "", false
}

// lineageKeyDiffArgs renders the per-segment diff (tl1651 修复④) behind a
// rejected lineage key: workspace | branch | model — the exact segment order
// promptCacheKey joins. The suffix after the second "|" is the model ref and
// may itself contain "|"-joined adapter detail, so the model segment keeps
// everything SplitN leaves. Observability-only: the strings feed the drop log
// and never gate behavior.
func lineageKeyDiffArgs(stored, current string) []any {
	stored = strings.TrimSpace(stored)
	current = strings.TrimSpace(current)
	sParts := strings.SplitN(stored, "|", 3)
	cParts := strings.SplitN(current, "|", 3)
	seg := func(parts []string, i int) string {
		if i < len(parts) {
			return parts[i]
		}
		return ""
	}
	names := []string{"workspace", "branch", "model"}
	args := make([]any, 0, 2*len(names)+3)
	var changed []string
	for i, name := range names {
		s, c := seg(sParts, i), seg(cParts, i)
		args = append(args, "stored_"+name, s, "current_"+name, c)
		if s != c {
			changed = append(changed, name)
		}
	}
	args = append(args, "changed_segments", strings.Join(changed, "+"))
	return args
}

func (a *Agent) resetCompactionState() {
	a.sess.compactionMu.Lock()
	a.sess.compactionState = CompactionState{}
	a.sess.checkpointState = "none"
	a.sess.compactionMu.Unlock()
}

// BindSessionPath rebinds projection persistence to path. When loadSidecar is
// true the existing sidecar is loaded (resume/switch); otherwise in-memory
// projection is cleared without deleting another session's sidecar file.
func (a *Agent) BindSessionPath(path string, loadSidecar bool) {
	if a == nil {
		return
	}
	if loadSidecar {
		a.LoadProjectionSidecar(path)
		return
	}
	a.sess.compactionMu.Lock()
	a.sess.path = path
	a.sess.compactionState = CompactionState{}
	a.sess.checkpointState = "none"
	a.sess.cacheState = CacheStateUnknown
	a.sess.compactionMu.Unlock()
	a.sess.compaction.stuck = false
	a.sess.compaction.stuckInputHash = ""
	a.sess.compaction.consecutive = 0
	a.sess.compaction.failedTurn.Store(0)
	a.sess.compaction.lastTurn.Store(0)
	// tl1562 G1: reset the suppressed counter together with the throttle.
	a.sess.compaction.fallbackWarnAt = time.Time{}
	a.sess.compaction.fallbackWarnSuppressed = 0
}

// SetSessionPath binds the transcript path used for projection persistence.
func (a *Agent) SetSessionPath(path string) {
	if a == nil {
		return
	}
	a.sess.compactionMu.Lock()
	a.sess.path = path
	a.sess.compactionMu.Unlock()
}

// SessionPath returns the bound transcript path.
func (a *Agent) SessionPath() string {
	if a == nil {
		return ""
	}
	a.sess.compactionMu.Lock()
	defer a.sess.compactionMu.Unlock()
	return a.sess.path
}

// SetCacheState records the resume-time cache estimate without rewriting history.
func (a *Agent) SetCacheState(state string) {
	if a == nil {
		return
	}
	switch state {
	case CacheStateWarm, CacheStateCold, CacheStateUnknown:
	default:
		state = CacheStateUnknown
	}
	a.sess.compactionMu.Lock()
	defer a.sess.compactionMu.Unlock()
	a.sess.cacheState = state
	if a.sess.compactionState.SchemaVersion == 0 && len(a.sess.compactionState.Projection.Messages) == 0 {
		a.sess.compactionState.SchemaVersion = compactionStateSchemaCurrent
	}
	a.sess.compactionState.LastCacheState = state
	a.sess.compactionState.UpdatedAt = time.Now().UTC()
}

// CacheState returns the last estimated cache warm/cold/unknown label.
func (a *Agent) CacheState() string {
	if a == nil {
		return CacheStateUnknown
	}
	a.sess.compactionMu.Lock()
	defer a.sess.compactionMu.Unlock()
	if a.sess.cacheState == "" {
		return CacheStateUnknown
	}
	return a.sess.cacheState
}

func (a *Agent) persistCompactionStateLocked() error {
	if a.sess.path == "" {
		return nil
	}
	return SaveCompactionState(a.sess.path, a.sess.compactionState)
}

// promptCacheKey builds a stable lineage key for session + model identity.
// It deliberately excludes message counts, timestamps, and projection hashes.
func promptCacheKey(workspaceID, sessionLineage, modelRef string) string {
	parts := []string{
		strings.TrimSpace(workspaceID),
		strings.TrimSpace(sessionLineage),
		strings.TrimSpace(modelRef),
	}
	return strings.Join(parts, "|")
}
