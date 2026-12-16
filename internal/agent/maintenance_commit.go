package agent

import (
	"errors"
	"fmt"
	"time"

	"reasonix/internal/provider"
)

// maintenanceInstall is one free projection rewrite (no summarizer call): the
// visible view it started from and the projected view replacing it.
type maintenanceInstall struct {
	trigger, action    string
	state              CompactionState
	canonical          []provider.Message
	transcriptVersion  uint64
	visible, projected []provider.Message
	affected           int
}

// installMaintenanceProjection CAS-installs a free projection under
// compactionMu. The caller owns compactionRunMu for the whole maintenance run;
// canonical storage, including RawContent, is never modified.
func (a *Agent) installMaintenanceProjection(in maintenanceInstall) (bool, error) {
	projected := projectionMessagesPreservingPinnedContext(in.projected)
	projected, _, err := rebasePinnedContextProjection(projected, in.canonical, len(in.canonical))
	if err != nil {
		return false, err
	}
	sourceTokens := a.estimatedVisibleRequestTokens(in.visible)
	resultTokens := a.estimatedVisibleRequestTokens(projected)
	inputHash := a.contextMaintenanceInputHash(modelInputMessages(in.visible))
	outputHash := providerVisibleFingerprint(modelInputMessages(projected))
	projectionVersion := in.state.Projection.ProjectionVersion + 1
	now := time.Now().UTC()
	coveredHash := coveredPrefixHash(in.canonical, len(in.canonical))
	receipt := &ContextMaintenanceReceipt{
		OperationID: fmt.Sprintf("%s-%d-%s", in.action, projectionVersion, outputHash), Status: "applied", Action: in.action,
		Trigger: in.trigger, SourceProjection: in.state.Projection.ProjectionVersion, ProjectionVersion: projectionVersion,
		CoveredCount: len(in.canonical), CoveredPrefixHash: coveredHash, InputHash: inputHash, OutputHash: outputHash,
		InputTokens: sourceTokens, ResultTokens: resultTokens, SavedTokens: max(0, sourceTokens-resultTokens),
		AffectedToolResults: in.affected, CacheBreak: true, CreatedAt: now,
	}
	next := in.state
	next.SchemaVersion = compactionStateSchemaCurrent
	next.TranscriptVersion = in.transcriptVersion
	next.Generation++
	next.PromptCacheKey = a.currentPromptCacheKey()
	next.Projection = ContextProjection{
		Messages: projected, TranscriptVersion: in.transcriptVersion, ProjectionVersion: projectionVersion,
		CoveredCount: len(in.canonical), CoveredPrefixHash: coveredHash, SourceTokens: sourceTokens,
		// tl1651: per-message diagnostic corpus for future mismatch localization.
		CoveredMessageHashes: coveredMessageFingerprints(in.canonical, len(in.canonical)),
		PinnedContextHash:    pinnedContextCoverageHash(in.canonical, len(in.canonical)),
		ProjectionTokens:     resultTokens, ViewInputHash: inputHash, ViewOutputHash: outputHash, CreatedAt: now,
	}
	next.LastReceipt = receipt
	// tl2042: prune/truncate/clear keep canonical coverage identical
	// (covered hash reproduced) — inherit the recall spend under the same
	// rule as the fold commit; a retracted canonical changes the hash and
	// starts fresh. next := in.state already copied the stale pointer, so the
	// helper's verdict (re-keyed carry or nil) replaces it explicitly.
	next.Recall = inheritRecallLedger(in.state, next.Generation, next.Projection.CoveredPrefixHash)
	next.UpdatedAt = now

	a.sess.compactionMu.Lock()
	current, currentVersion := a.sess.conversation.snapshotMessagesVersion()
	if currentVersion != in.transcriptVersion || len(current) != len(in.canonical) ||
		coveredPrefixHash(current, len(current)) != coveredHash ||
		a.sess.compactionState.Projection.ProjectionVersion != in.state.Projection.ProjectionVersion ||
		a.sess.compactionState.Generation != in.state.Generation {
		a.sess.compactionMu.Unlock()
		return false, errCompressStaleContext
	}
	previous := a.sess.compactionState
	a.sess.compactionState = next
	if err := a.persistCompactionStateLocked(); err != nil {
		a.sess.compactionState = previous
		a.sess.compactionMu.Unlock()
		if errors.Is(err, errCompressStaleContext) {
			return false, err
		}
		return false, fmt.Errorf("persist %s projection: %w", in.action, err)
	}
	// tl2257 写口对账断言（只观测）：prune/truncate/clear 免费重写投影后，
	// 落盘体必须仍与 canonical 一致（current 为 CAS 窗口快照）。
	auditProjectionWriteExit(a.sess.path, "maintenance_install", next, current)
	a.sess.checkpointState = "applied"
	a.sess.compactionMu.Unlock()
	// tl1600: same anchor contract as the fold commit (compact_commit.go) — the
	// prune/truncate/clear install replaced the measured view (CacheBreak), so
	// the stale anchor dies here instead of waking into an overshoot later.
	a.clearContextBaseline()
	a.emitContextMaintenance(receipt)
	return true, nil
}
