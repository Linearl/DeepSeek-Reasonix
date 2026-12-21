// The automatic fold's install tail: checkpoint body, CAS commit, success
// outcome, done telemetry.
package agent

import (
	"fmt"
	"log/slog"
	"time"

	"reasonix/internal/provider"
)

// foldProjectionInstall carries one prepared summary through installation.
type foldProjectionInstall struct {
	trigger                                 string
	msgs, canonical, fold, kept, bodySuffix []provider.Message
	retention                               userTurnRetention
	summary                                 string
	head, covered, sourceTokens             int
	// tl2017 (B leg): the fold region's view-coordinate end and the view kind
	// at plan time — the flush-time rebase re-derives covered/bodySuffix with
	// projectionCoverageForFold against the refreshed view snapshot.
	foldStart                               int
	onProjection                            bool
	// tl2367: transcriptVersion 与投影版本/代次、计划 canonical 构成 CAS 计划身份，
	// 全程不刷新（旧行为刷新身份=两份刷新快照互证）。currentCanonical/Version 承载
	// rebase 重导所对快照（nil/0=未 rebase）。
	transcriptVersion                       uint64
	currentCanonical                        []provider.Message
	currentTranscriptVersion                uint64
	startProjectionVersion, startGeneration uint64
	activeTurn                              int64
	viewInputHash                           string
	res                                     foldSummary
	tele                                    CompactionTelemetry
}

// commitCanonical is the projection BODY's canonical: the rebase's refreshed
// snapshot when one ran, the plan snapshot otherwise.
func (in foldProjectionInstall) commitCanonical() []provider.Message {
	if in.currentCanonical != nil {
		return in.currentCanonical
	}
	return in.canonical
}

// reportVoidedFoldInstall routes a tl2367-voided install through the same
// reported-failure path as a CAS rejection (telemetry + failed event + sidecar
// metrics) — the diagnosis §4.4.1 shape (no surviving result after the void)
// keeps its visible trail.
func (a *Agent) reportVoidedFoldInstall(in foldProjectionInstall, cause error) (CompactionOutcome, error) {
	tele := in.tele
	tele.Error = cause.Error()
	a.emitCompactionTelemetry(tele)
	a.emitCompactionFailed(in.trigger, cause)
	a.recordCompactMetrics(foldFailedMetricsRecord(in.trigger, cause.Error()))
	return CompactionNoop, cause
}

func (a *Agent) installFoldProjection(in foldProjectionInstall) (CompactionOutcome, error) {
	// tl2017 (B leg): a mid-stream manual-class / model_ranges install parks
	// for the turn gap (源头错峰). The closure re-runs the full commit tail at
	// flush — commitAndAnnounceFoldInstall's rebase head refreshes every
	// snapshot-dependent input against the canonical the turn kept appending
	// in between. The success telemetry/done logs/succeeded event all move to
	// flush time, so the frontend card resolves at the turn boundary instead
	// of mid-stream.
	if a.parkFoldInstallToTurnGap(in.trigger, len(in.fold), a.sess.conversation, func() error {
		_, err := a.commitAndAnnounceFoldInstall(in)
		return err
	}) {
		return CompactionDeferred, nil
	}
	return a.commitAndAnnounceFoldInstall(in)
}

// transcriptEvolvedLegally 是 tl2367 单源判据：current 只允许=计划转录+纯尾部
// 追加（system 槽位可刷新，tl2126 共享核心）；前缀内改写/前插/分叉/回退一律作废。
func transcriptEvolvedLegally(plan, current []provider.Message) bool {
	if len(current) < len(plan) {
		return false
	}
	sealedHash := coveredPrefixHash(plan, len(plan))
	if coveredPrefixHash(current, len(plan)) == sealedHash {
		return true
	}
	return prefixMatchesIgnoringLeadingSystems(plan, current, len(plan), sealedHash)
}

// rebaseFoldInstallForCommit re-derives the snapshot-dependent install inputs
// against the CURRENT canonical (tl2017 B: between the mid-stream park and the
// turn-gap flush the turn kept appending — the plan-time view coordinates need
// re-deriving). tl2367 判据红线：重导前提=①演化合法（纯尾部追加+system 刷新，
// 改写/前插/分叉/回退一律作废）②计划后无其他投影安装（同版本单计划）。通过时只
// 刷新视图快照与覆盖边界，计划身份冻结到提交、由 CAS 对活记录终验；作废走
// errCompressStaleContext 已上报失败路径（烧的请求留痕）。
func (a *Agent) rebaseFoldInstallForCommit(in foldProjectionInstall) (foldProjectionInstall, error) {
	canonical, transcriptVersion := a.sess.conversation.snapshotMessagesVersion()
	if transcriptVersion == in.transcriptVersion && len(canonical) == len(in.canonical) {
		// Canonical quiet since the plan snapshot — the rebase would be a no-op.
		// (A same-version same-length content tamper still fails closed: the
		// commit CAS re-hashes the plan prefix against the live record.)
		if in.currentCanonical == nil {
			in.currentCanonical = canonical
			in.currentTranscriptVersion = transcriptVersion
		}
		return in, nil
	}
	if !transcriptEvolvedLegally(in.canonical, canonical) {
		slog.Warn("agent: fold install voided — the canonical moved beyond a pure append since the plan",
			"trigger", in.trigger, "plan_messages", len(in.canonical), "plan_version", in.transcriptVersion,
			"current_messages", len(canonical), "current_version", transcriptVersion)
		return in, fmt.Errorf("%w: folded region moved since the plan (plan %d msgs v%d, now %d msgs v%d)", errCompressStaleContext, len(in.canonical), in.transcriptVersion, len(canonical), transcriptVersion)
	}
	a.sess.compactionMu.Lock()
	stateSnapshot := a.sess.compactionState
	a.sess.compactionMu.Unlock()
	if stateSnapshot.Projection.ProjectionVersion != in.startProjectionVersion || stateSnapshot.Generation != in.startGeneration {
		slog.Warn("agent: fold install voided — another maintenance plan installed a projection since the plan",
			"trigger", in.trigger,
			"plan_projection_version", in.startProjectionVersion, "plan_generation", in.startGeneration,
			"current_projection_version", stateSnapshot.Projection.ProjectionVersion, "current_generation", stateSnapshot.Generation)
		return in, fmt.Errorf("%w: projection identity moved since the plan (plan proj v%d gen %d, now v%d gen %d)", errCompressStaleContext, in.startProjectionVersion, in.startGeneration, stateSnapshot.Projection.ProjectionVersion, stateSnapshot.Generation)
	}
	msgs, onProjection := a.visibleInputForFold(stateSnapshot, canonical, transcriptVersion)
	if in.head > in.foldStart || in.foldStart > len(msgs) {
		slog.Warn("agent: fold rebase skipped — region no longer matches the view",
			"trigger", in.trigger, "head", in.head, "fold_start", in.foldStart, "view_len", len(msgs))
		return in, fmt.Errorf("%w: fold region no longer matches the view (head=%d fold_start=%d view_len=%d)", errCompressStaleContext, in.head, in.foldStart, len(msgs))
	}
	latestContext := sessionContextCarrierSet(msgs)
	kept, fold, retention := a.partitionFoldForProjectionAt(msgs[in.head:in.foldStart], in.head, latestContext)
	if len(fold) == 0 {
		slog.Warn("agent: fold rebase skipped — re-partition produced an empty fold",
			"trigger", in.trigger, "head", in.head, "fold_start", in.foldStart)
		return in, fmt.Errorf("%w: re-partition produced an empty fold", errCompressStaleContext)
	}
	covered, bodySuffix := projectionCoverageForFold(stateSnapshot, canonical, msgs, in.foldStart, onProjection)
	in.msgs, in.kept, in.fold, in.retention = msgs, kept, fold, retention
	in.covered, in.bodySuffix = covered, bodySuffix
	in.onProjection = onProjection
	// tl2367: the plan identity stays frozen; only the re-derived view inputs
	// refresh. The commit CAS re-verifies the plan prefix against the live
	// record one final time.
	in.currentCanonical = canonical
	in.currentTranscriptVersion = transcriptVersion
	return in, nil
}

// commitAndAnnounceFoldInstall is the install tail: rebase (tl2017), commit
// under the CAS, then the full success announcement (done line, buckets,
// metrics, succeeded event). It is the single entry both the immediate path
// and the turn-gap flush executor run, so the parked install lands with
// byte-identical bookkeeping.
func (a *Agent) commitAndAnnounceFoldInstall(in foldProjectionInstall) (CompactionOutcome, error) {
	in, rebaseErr := a.rebaseFoldInstallForCommit(in)
	if rebaseErr != nil {
		return a.reportVoidedFoldInstall(in, rebaseErr)
	}
	tele := in.tele
	// tl2152: ONE construction, two destinations — the canonical-authority copy
	// and the sidecar body's embedded copy are the same message (built after
	// the rebase, so the coverage metadata carries the commit-time covered).
	// The commit tail appends it to canonical strictly after the sidecar
	// persist lands. The tl1691 zero-summary POINTER lane is exempt: a pointer
	// fold is not a summary (its receipt says so) — the pointer document is a
	// host-minted index that must not masquerade as a canonical digest.
	summaryMsg := formatSummaryMessageCovered(SummaryKindFull, in.summary, in.covered)
	var canonicalSummary *provider.Message
	if in.res.Mode != CompactionModePointer {
		canonicalSummary = &summaryMsg
	}
	// The projection body freezes only prefix + digest + kept messages; the
	// verbatim tail splices live from canonical[start:] so tail-side rewrites
	// (rewind truncation, snips) stay visible without rebuilding the fold.
	projMsgs := checkpointProjectionMessages(in.msgs, in.head, in.kept, summaryMsg)
	if len(in.bodySuffix) > 0 {
		projMsgs = append(projMsgs, projectionMessagesPreservingPinnedContext(in.bodySuffix)...)
	}
	// 任务 1025 ③: a carrier chain of stale full snapshot + superseding deltas
	// collapses to one fresh full snapshot at the merged current state — the
	// 217KB memory block was riding twice after a mid-session memory save.
	projMsgs = collapseSessionContextChain(projMsgs, in.msgs)
	tele.UserTurnsKept, tele.UserTurnsDropped = in.retention.Kept, in.retention.Dropped
	projMsgs, spliced, projTokens, err := a.preparePinnedCheckpointCandidate(in.trigger, projMsgs, in.commitCanonical(), in.covered, in.sourceTokens, &tele)
	if err != nil {
		// tl2216 R2 A（Go 半）：烧了摘要请求的拒绝不能静默摘卡——aborted Done
		// 携带可显示 reason（前端把候选预览撤回的同时留下失败痕迹），并计入
		// failureStreak（与烧了请求的 failed 同责，tl1669 熔断的计数语义）。
		// 确定性拒绝（no-reduction）由错误链哨兵承载：冷缓存循环据此 park 而
		// 非（tl2216 R2 B-2）每 tick 重试。
		// tl2369：这份摘要在同一视图下已被证明装不进去——保留 carry 只会让
		// 下一轮零请求复用后再撞同一拒绝（无进展循环），按「相同条件无进展
		// 即停」在此清场；提交冲突（stale）分支不在此列，carry 是它的续跑路。
		a.clearSegmentedCarry("checkpoint candidate rejected — the digest cannot install under this view")
		a.sess.compaction.failureStreak.Add(1)
		a.emitCompactionAbortedReason(in.trigger, err)
		return CompactionNoop, err
	}
	viewOutputHash := providerVisibleFingerprint(modelInputMessages(spliced))
	_, err = a.commitSummaryProjection(summaryProjectionCommit{
		// tl2367: canonical is the PLAN-time base the CAS finally prices the
		// live record against; evolvedCanonical (non-nil on a rebased install)
		// declares "append-only growth was already proven at rebase time".
		canonical: in.canonical, evolvedCanonical: in.currentCanonical,
		fold: in.fold, projected: projMsgs, result: in.res,
		transcriptVersion: in.currentTranscriptVersion, projectionVersion: in.startProjectionVersion,
		generation: in.startGeneration, activeTurn: in.activeTurn, trigger: in.trigger,
		summary: in.summary, inputHash: in.viewInputHash, outputHash: viewOutputHash,
		sourceTokens: in.sourceTokens, projectionTokens: projTokens, covered: in.covered,
		canonicalSummary: canonicalSummary,
	})
	if err != nil {
		// 任务 867: the automatic path never recorded a stale CAS rejection —
		// now the spent request lands in both telemetry and the failed outcome.
		tele.Error = err.Error()
		a.emitCompactionTelemetry(tele)
		a.emitCompactionFailed(in.trigger, err)
		// tl1837：已花费摘要请求的失败也落侧车（日志轮转不丢失败现场）。
		a.recordCompactMetrics(foldFailedMetricsRecord(in.trigger, err.Error()))
		return CompactionNoop, err
	}
	// tl1695: read the interval BEFORE the success stamp overwrites it — the
	// done line answers "how long since the PREVIOUS compaction" (追着回合跑
	// 的读数半边; -1 = first successful compaction of the session).
	compactionIntervalMin := -1.0
	if last := a.sess.lastCompactionSuccessAt.Load(); last > 0 {
		compactionIntervalMin = time.Since(time.UnixMilli(last)).Minutes()
	}
	a.announceFoldInstallSuccess(in, tele, spliced, projTokens, compactionIntervalMin)

	// tl2369 范围1：摘要已确认应用——其 complete carry 的生命周期到此为止
	// （「仅在确认应用后按原生命周期清理」）。提交链的 stale 分支不经过此
	// 处（上面已 return），那份暂存正好活着供下一轮零请求续跑。
	a.clearSegmentedCarry("install confirmed")
	return CompactionInstalled, nil
}

// announceFoldInstallSuccess is the success announcement tail (done line,
// pre/post buckets, sidecar metrics, miss attribution) — extracted from
// commitAndAnnounceFoldInstall (tl2369 拆线, repolint function-size) with
// byte-identical logging.
func (a *Agent) announceFoldInstallSuccess(in foldProjectionInstall, tele CompactionTelemetry, spliced []provider.Message, projTokens int, compactionIntervalMin float64) {
	// tl1689 补强: the success receipt now carries the compaction telemetry
	// (duration / tokens / cache hit-miss) so the done-line and the hover
	// card read from one source.
	a.emitCompactionSucceeded(in.trigger, len(in.fold), in.summary, "", tele)
	// Done-log cache readout (task 303); 任务 867 adds fold_tokens so the
	// view estimate, summarizer input, and provider count stay separable.
	// tl1640 O2: last_turn_gap_min makes "the conversation went quiet N
	// minutes ago" visible on the same line as the hit=0 readout — no more
	// reconstructing the gap from timestamps (unknown session reads -1).
	// tl1695: split_active names the active-turn split and
	// compaction_interval_min names the cadence — the「压后仍过半」repair
	// surface and the「追着回合跑」judgment read from one line.
	slog.Info("agent: compaction done", "trigger", in.trigger, "stage", "done",
		"folded_messages", len(in.fold), "source_tokens", in.sourceTokens,
		"fold_tokens", tele.FoldTokens,
		"projection_tokens", projTokens,
		"input_tokens", tele.InputTokens, "output_tokens", tele.OutputTokens,
		"cache_hit_tokens", tele.CacheHitTokens, "cache_miss_tokens", tele.CacheMissTokens,
		"request_count", tele.RequestCount,
		"last_turn_gap_min", a.lastTurnGapMinutes(),
		"split_active", tele.SplitActive,
		"compaction_interval_min", compactionIntervalMin)
	// tl1770 日志增强（用户令 20261123 15:19，与 cache 读数同批）: the view's
	// composition enters the log before AND after the fold — the 641K 现场's
	// 『消息』桶 and the gauge's remainder『其他』桶 were un-attributable without
	// it (the events-replace census proved the projection carries ~85%
	// session-context carrier weight, but only per-view logs can show it live).
	// Bucket sums equal the view's own total (LocalOnly / pinned revisions are
	// skipped on both sides); transient_blocks and images are sub-readouts
	// (already inside their host buckets, never additive).
	sb := a.compactionViewBuckets(in.msgs)
	slog.Info("agent: compaction source buckets", append([]any{
		"trigger", in.trigger, "stage", "buckets_pre",
		"session", a.sessionLogRef(), "messages", len(in.msgs), "total_tokens", in.sourceTokens,
	}, sb.fields()...)...)
	pb := a.compactionViewBuckets(spliced)
	slog.Info("agent: compaction projection buckets", append([]any{
		"trigger", in.trigger, "stage", "buckets_post",
		"session", a.sessionLogRef(), "messages", len(spliced), "total_tokens", projTokens,
	}, pb.fields()...)...)
	// tl1837：执行半边（done 读数 + 压前/压后两份 buckets 分项）一次成行落
	// 侧车——案B 的「计划 1384 实际 329」与 672.8K 分项现场从 desktop.log
	// 轮转魔咒下解放，事后可复核、可跨期对照。
	a.recordCompactMetrics(foldDoneMetricsRecord(in.trigger, tele, in.sourceTokens,
		len(in.fold), projTokens, compactionIntervalMin, sb, pb))
	// Task 317 (cache 保全 面 b): the automatic fold attributes its miss the
	// same way the explicit tool does (shared helper, both entry points).
	a.logCompactionMissAttribution(in.trigger, tele, in.sourceTokens)
}

// compactionViewBuckets prices one compaction view's composition by message
// class (tl1770 日志增强, 用户令 20261123 15:19). One ruler — messageTokens,
// the calibrated per-message estimate the fold planner and the done line
// already read — so the buckets reconcile against source_tokens /
// projection_tokens on the same line. Classification is first-match:
// system → compaction summary → session-context carrier → role. LocalOnly
// and pinned-context revisions never reach the wire and stay out of every
// bucket. transient_blocks prices the host-injected per-turn blocks riding a
// user turn's head (the 92 条 <context-state> occupancy snapshots the 641K
// 现场 exposed) as a SUBSET readout of bucket_real_user, not an additive
// class; images likewise price inside their owning message's bucket and are
// reported once more as a cross-cut line (Q1 构成表口径: 已含在上面各类内).
type compactionViewBuckets struct {
	system, realUser, carrier, assistant, tool, summary, other int
	transient                                                  int
	images, imageCount                                         int
	messages                                                   int
}

func (a *Agent) compactionViewBuckets(msgs []provider.Message) compactionViewBuckets {
	var b compactionViewBuckets
	for _, m := range msgs {
		if m.LocalOnly || IsPinnedContextRevision(m) {
			continue
		}
		b.messages++
		tok := a.messageTokens(m)
		for _, img := range m.Images {
			b.images += imageEstimateTokens(img)
		}
		b.imageCount += len(m.Images)
		switch {
		case m.Role == provider.RoleSystem:
			b.system += tok
		case isCompactionSummary(m):
			b.summary += tok
		case isSessionContextMessage(m):
			b.carrier += tok
		case m.Role == provider.RoleUser:
			b.realUser += tok
			b.transient += a.transientBlockTokens(m)
		case m.Role == provider.RoleAssistant:
			b.assistant += tok
		case m.Role == provider.RoleTool:
			b.tool += tok
		default:
			// The remainder bucket the gauge's『其他』rounded everything into —
			// with the classes above it should read ~0, and a nonzero value
			// names an unclassified role for the next diagnosis.
			b.other += tok
		}
	}
	return b
}

// transientBlockTokens prices the host-injected transient blocks riding one
// user turn's head (context-state 快照 etc.) on the same calibrated ruler:
// the message against its own stripTransientUserBlocks copy — everything but
// the content differs never, so the difference is exactly the blocks' share.
func (a *Agent) transientBlockTokens(m provider.Message) int {
	if m.Role != provider.RoleUser {
		return 0
	}
	stripped := m
	stripped.Content = StripTransientUserBlocks(m.Content)
	if d := a.messageTokens(m) - a.messageTokens(stripped); d > 0 {
		return d
	}
	return 0
}

// total sums the seven additive buckets: the view's own ruler total, so the
// log line reconciles against source_tokens / projection_tokens.
func (b compactionViewBuckets) total() int {
	return b.system + b.realUser + b.carrier + b.assistant + b.tool + b.summary + b.other
}

// fields renders the bucket readout for one compaction view log line. Bucket
// sums equal total_tokens; transient_blocks ⊆ bucket_real_user_tokens and
// image_tokens ⊆ the host buckets (cross-cut annotations, per the Q1 构成表
// 口径).
func (b compactionViewBuckets) fields() []any {
	return []any{
		"bucket_system_tokens", b.system,
		"bucket_real_user_tokens", b.realUser,
		"bucket_session_context_tokens", b.carrier,
		"bucket_assistant_tokens", b.assistant,
		"bucket_tool_tokens", b.tool,
		"bucket_summary_tokens", b.summary,
		"bucket_other_tokens", b.other,
		"transient_blocks_tokens", b.transient,
		"image_tokens", b.images,
		"image_count", b.imageCount,
	}
}
