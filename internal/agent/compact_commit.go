package agent

import (
	"errors"
	"fmt"
	"time"

	"reasonix/internal/provider"
)

type summaryProjectionCommit struct {
	canonical, fold, projected                       []provider.Message
	result                                           foldSummary
	transcriptVersion, projectionVersion, generation uint64
	activeTurn                                       int64
	trigger, summary, inputHash, outputHash          string
	sourceTokens, projectionTokens                   int
	// covered is the canonical length the frozen projection body represents;
	// messages past it splice live from the transcript.
	covered int
}

// commitSummaryProjection CAS-installs a checkpoint under compactionMu:
// transcript version/hash, projection version, and generation must still match.
// The maintenance event is emitted only after the lock is released so a sink
// that re-enters ContextMaintenanceSnapshot cannot deadlock.
func (a *Agent) commitSummaryProjection(commit summaryProjectionCommit) (CompactionState, error) {
	state := a.summaryProjectionState(commit)
	a.sess.compactionMu.Lock()
	current, currentVersion := a.sess.conversation.snapshotMessagesVersion()
	if currentVersion != commit.transcriptVersion ||
		len(current) != len(commit.canonical) ||
		coveredPrefixHash(current, len(current)) != coveredPrefixHash(commit.canonical, len(commit.canonical)) ||
		a.sess.compactionState.Projection.ProjectionVersion != commit.projectionVersion ||
		a.sess.compactionState.Generation != commit.generation {
		a.sess.compactionMu.Unlock()
		return CompactionState{}, errCompressStaleContext
	}
	prev := a.sess.compactionState
	a.sess.compactionState = state
	if err := a.persistCompactionStateLocked(); err != nil {
		a.sess.compactionState = prev
		a.sess.compactionMu.Unlock()
		if errors.Is(err, errCompressStaleContext) {
			return CompactionState{}, err
		}
		return CompactionState{}, fmt.Errorf("persist projection: %w", err)
	}
	a.sess.checkpointState = "applied"
	if commit.activeTurn != 0 && !IsManualClassTrigger(commit.trigger) {
		a.sess.compaction.lastTurn.Store(commit.activeTurn)
	}
	receipt := state.LastReceipt
	a.sess.compactionMu.Unlock()
	// tl1600: the installed fold replaced the measured view (receipt.CacheBreak);
	// the real-usage anchor describing the pre-fold request must die with it or
	// it re-prices the post-fold view at the pre-fold count once appends re-cross
	// the stale coveredChars (the wake-up overshoot behind the 57%-trigger
	// contradiction). The next trusted sample re-anchors the new view.
	a.clearContextBaseline()
	a.emitContextMaintenance(receipt)
	return state, nil
}

func (a *Agent) summaryProjectionState(commit summaryProjectionCommit) CompactionState {
	projectionVersion := commit.projectionVersion + 1
	now := time.Now().UTC()
	summaryHash := summaryContentHash(commit.summary)
	coveredHash := coveredPrefixHash(commit.canonical, commit.covered)
	// tl1691: a pointer fold is not a summary — the receipt must say which
	// lane produced the checkpoint, or the token account reads as if the
	// full-prefill summary request was spent when it was not. tl1899: the
	// same discipline for the live-compact cut lane (zero provider spend,
	// projection-side pointer notes — its receipt must not read "summary").
	action := "summary"
	switch commit.result.Mode {
	case CompactionModePointer:
		action = "pointer"
	case CompactionModeLiveCut:
		action = "live_cut"
	}
	receipt := &ContextMaintenanceReceipt{
		OperationID: fmt.Sprintf("summary-%d-%s", projectionVersion, commit.outputHash), Status: "applied",
		Action: action, Trigger: commit.trigger, SourceProjection: commit.projectionVersion,
		ProjectionVersion: projectionVersion, CoveredCount: commit.covered, CoveredPrefixHash: coveredHash,
		InputHash: commit.inputHash, OutputHash: commit.outputHash, InputTokens: commit.sourceTokens,
		ResultTokens: commit.projectionTokens, SavedTokens: max(0, commit.sourceTokens-commit.projectionTokens),
		SummaryHash: summaryHash, CacheBreak: true, CreatedAt: now,
		// tl1691: the zero-summary lane names the folded region by content hash;
		// empty on the summary lane.
		FoldPointer: commit.result.Pointer,
	}
	// LastReceipt is authoritative; do not mirror last_trigger/last_mode/token
	// counters or top-level blocked_* fields (stripped again on save).
	// tl1899 (协同点①): the new state CARRIES the live-compact pointer table
	// forward — every fold commit (pressure/manual/ranges/overflow) re-persists
	// the lane's accounting, so neither this commit nor the ranges lane's
	// bookkeeping can overwrite the other's sidecar state. The strip that ran
	// on this fold's input (summaryRequest) already absorbed the entries under
	// the new coverage into the digest; entries below the new covered prefix
	// are pruned against the table's own floor discipline (the cut lane never
	// re-cuts left of the newest summary card, so stale low entries are inert).
	return CompactionState{
		SchemaVersion: compactionStateSchemaCurrent, TranscriptVersion: commit.transcriptVersion,
		Generation: commit.generation + 1, PromptCacheKey: a.currentPromptCacheKey(),
		LiveCompact: a.sess.liveCompactTable.Load(),
		Projection: ContextProjection{
			Messages: commit.projected, TranscriptVersion: commit.transcriptVersion,
			ProjectionVersion: projectionVersion, CoveredCount: commit.covered, CoveredPrefixHash: coveredHash,
			// tl1651: per-message diagnostic corpus for future mismatch localization.
			CoveredMessageHashes: coveredMessageFingerprints(commit.canonical, commit.covered),
			PinnedContextHash:    pinnedContextCoverageHash(commit.canonical, commit.covered),
			SummaryHash:          summaryHash, SourceTokens: commit.sourceTokens, ProjectionTokens: commit.projectionTokens,
			ViewInputHash: commit.inputHash, ViewOutputHash: commit.outputHash, CreatedAt: now,
		},
		LastReceipt: receipt, UpdatedAt: now,
	}
}
