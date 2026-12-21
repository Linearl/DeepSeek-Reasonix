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
	// tl2367: canonical is the PLAN-time base — the digest describes THIS
	// prefix, and the final CAS prices the live record against it. It is never
	// refreshed along the way: letting it track the current record turned the
	// final check into two refreshed snapshots certifying each other.
	// evolvedCanonical is non-nil when the rebase already proved the live
	// record = plan prefix + pure tail append (+ leading system refresh): the
	// CAS then admits the append instead of voiding it, while a null value
	// keeps the strict same-length verdict (a plan-snapshot commit with a
	// later append stays stale, tl2126 形态 B).
	evolvedCanonical []provider.Message
	// covered is the canonical length the frozen projection body represents;
	// messages past it splice live from the transcript.
	covered int
	// foldRange (tl2007) is the ranges fold's note-reference geometry record.
	// Only the ranges fold transaction sets it (the sole write point — other
	// commits pass nil and merely inherit the existing log); commitSummaryProjection
	// appends it to the inherited FoldRanges so the registration lands atomically
	// with the projection it describes, in the same persisted sidecar write.
	foldRange *FoldRangeRecord
	// canonicalSummary (tl2152 摘要持久化权威迁移) is the full-compression
	// digest message: after the sidecar persist lands, the commit tail appends
	// THIS EXACT object to the canonical transcript — same compactionMu
	// section, append strictly after commit (硬伤① 时序约束：先 append 再
	// commit 会撞 CAS 的 len(current) != len(commit.canonical)，同次 commit
	// 即 errCompressStaleContext 压缩全失败). The object is the very message
	// the sidecar body embeds (one construction, two destinations), so the
	// canonical copy and the body copy stay byte-identical and the wire dedup
	// matches keys. canonical is the authority; the sidecar degrades to the
	// projection cache. nil = the ranges lane — 局部摘要照旧只写侧车，canonical
	// 坐标零漂移（注意项④）.
	canonicalSummary *provider.Message
}

// inheritRecallLedger (tl2042) carries the previous generation's recall spend
// into a fold commit that re-covers the SAME canonical prefix — the rebuild
// shape: the projection body was discarded (hash_mismatch fail-closed, kept-
// stale replacement, sidecar body drop) and a fresh fold re-summarizes the
// identical covered region. The ledger's FoldAnchor names the covered prefix
// hash the budget was born under; canonical is never rewritten, so a same-
// region refold reproduces the anchor bit-for-bit and the spend inherits
// (re-keyed to the new generation). Without this, every rebuild minted a
// fresh allowance for the same folded content — trigger-rebuild-then-recall
// farming. A genuine growth fold changes the covered hash and returns nil:
// the per-generation fresh-budget design (tl1691) is untouched. Legacy
// ledgers (no anchor) never match and keep today's behavior.
func inheritRecallLedger(prev CompactionState, generation uint64, coveredHash string) *RecallLedger {
	if prev.Recall == nil || prev.Recall.FoldAnchor == "" || prev.Recall.FoldAnchor != coveredHash {
		return nil
	}
	return &RecallLedger{Generation: generation, SpentTokens: prev.Recall.SpentTokens, FoldAnchor: coveredHash}
}

// commitSummaryProjection CAS-installs a checkpoint under compactionMu:
// the conversation content, projection version, and generation must still
// match. The maintenance event is emitted only after the lock is released so a
// sink that re-enters ContextMaintenanceSnapshot cannot deadlock.
//
// tl2126: a mid-pass memory/instruction refresh rewrites the leading system
// slots (SetLeadingSystemPromptWithReason — outside the tl1669 turn-write
// funnel, so awaitCompactionSettle cannot catch it). The stale verdict now
// follows the projection-validation semantics (projectionMatchesAfterSystemRefresh):
// a system-only rewrite is not a conversation change — the summary describes
// conversation messages, the wire splices the fresh system from canonical
// (modelVisibleFromProjection), so the pass still lands instead of voiding a
// minutes-long segmented run. The transcript version is no longer a verdict
// input (it cannot tell a system rewrite from a conversation edit); content
// equality is authoritative, so a same-version tamper still fails closed via
// the hash check and any conversation-role change via the substitution core.
func (a *Agent) commitSummaryProjection(commit summaryProjectionCommit) (CompactionState, error) {
	state := a.summaryProjectionState(commit)
	a.sess.compactionMu.Lock()
	current, _ := a.sess.conversation.snapshotMessagesVersion()
	// tl2367 CAS 判据：计划基准（canonical）对当前记录终验，两份比较对象是
	// 「计划时快照」与「提交时活记录」——不是两份刷新后的快照。
	//
	//   ① 投影身份：版本/代次必须仍是计划时的值——计划之后任何其他维护
	//      计划安装过投影即作废（同一会话同一版本只允许一个提交投影的计划）。
	//   ② 内容依据：当前记录不得短于计划基准（回退/截断=分叉形态）；前缀
	//      [0, planLen) 必须逐字节一致（leading system 刷新豁免，tl2126 单源
	//      判据）。改写、前插、分叉、回退、切会话一律 stale。
	//   ③ 尾部：rebase 已证明演化（evolvedCanonical 非 nil）时允许纯尾部
	//      追加——摘要接续原前缀，新尾部由投影 live splice 保留；未走 rebase
	//      的计划快照直提交保持长度相等旧判据（tl2126 形态 B）。
	if len(current) < len(commit.canonical) ||
		a.sess.compactionState.Projection.ProjectionVersion != commit.projectionVersion ||
		a.sess.compactionState.Generation != commit.generation {
		a.sess.compactionMu.Unlock()
		return CompactionState{}, errCompressStaleContext
	}
	baseLen := len(commit.canonical)
	sealedHash := coveredPrefixHash(commit.canonical, baseLen)
	if commit.evolvedCanonical != nil {
		if coveredPrefixHash(current, baseLen) != sealedHash &&
			!prefixMatchesIgnoringLeadingSystems(commit.canonical, current, baseLen, sealedHash) {
			a.sess.compactionMu.Unlock()
			return CompactionState{}, errCompressStaleContext
		}
	} else {
		if len(current) != baseLen {
			a.sess.compactionMu.Unlock()
			return CompactionState{}, errCompressStaleContext
		}
		if coveredPrefixHash(current, baseLen) != sealedHash &&
			!prefixMatchesIgnoringLeadingSystems(commit.canonical, current, baseLen, sealedHash) {
			a.sess.compactionMu.Unlock()
			return CompactionState{}, errCompressStaleContext
		}
	}
	prev := a.sess.compactionState
	// tl2007: carry the fold-range log across the state replacement. The
	// commit's own record (ranges folds only) is appended here — inside the
	// CAS window, so the registration can never outlive or precede the
	// projection it describes (one sidecar write, one write point). A fresh
	// backing slice keeps prev's array untouched: a persist failure rolls
	// back to prev without leaving an appended record behind.
	state.FoldRanges = prev.FoldRanges
	if commit.foldRange != nil {
		inherited := make([]FoldRangeRecord, len(prev.FoldRanges), len(prev.FoldRanges)+1)
		copy(inherited, prev.FoldRanges)
		state.FoldRanges = append(inherited, *commit.foldRange)
	}
	// tl2042: same-generation refolds (rebuilds over unchanged canonical —
	// covered hash reproduced) inherit the previous generation's recall spend
	// instead of minting a fresh allowance; growth folds keep theirs fresh.
	state.Recall = inheritRecallLedger(prev, state.Generation, state.Projection.CoveredPrefixHash)
	a.sess.compactionState = state
	if err := a.persistCompactionStateLocked(); err != nil {
		a.sess.compactionState = prev
		a.sess.compactionMu.Unlock()
		if errors.Is(err, errCompressStaleContext) {
			return CompactionState{}, err
		}
		return CompactionState{}, fmt.Errorf("persist projection: %w", err)
	}
	// tl2257 写口对账断言（只观测）：落盘后折叠体必须仍与 canonical 一致。
	// current 是 CAS 窗口内的 canonical 快照，即 state 封存的对象。
	auditProjectionWriteExit(a.sess.path, "fold_commit", state, current)
	// tl2152: the canonical append rides the SAME compactionMu section,
	// strictly AFTER the sidecar persist (硬伤① 时序约束). Session.Add has no
	// error return, so "commit succeeded but the canonical append failed" —
	// the dual-truth-source divergence shape — cannot exist structurally: 同笔
	// 落盘封失配. The appended copy is the body's own message object, so the
	// prefix hashes the sidecar sealed stay untouched (append is beyond
	// covered) and the next read dedups the canonical copy by key. The write
	// routes through the funnel-file appendCompactionSummaryLocked (tl1669
	// source-level write pin: one file owns every canonical write shape).
	if commit.canonicalSummary != nil && a.sess.conversation != nil {
		a.appendCompactionSummaryLocked(*commit.canonicalSummary)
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
	// full-prefill summary request was spent when it was not.
	action := "summary"
	if commit.result.Mode == CompactionModePointer {
		action = "pointer"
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
	return CompactionState{
		SchemaVersion: compactionStateSchemaCurrent, TranscriptVersion: commit.transcriptVersion,
		Generation: commit.generation + 1, PromptCacheKey: a.currentPromptCacheKey(),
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
