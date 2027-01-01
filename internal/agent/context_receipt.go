package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/textutil"
)

func (a *Agent) contextMaintenanceInputHash(visible []provider.Message) string {
	if a == nil {
		return ""
	}
	seed := a.currentPromptCacheKey() + "\n" + providerVisibleFingerprint(modelInputMessages(visible))
	sum := sha256.Sum256([]byte(seed))
	return hex.EncodeToString(sum[:])
}

// The same-turn backoff lifts once the changed view outgrows the failed
// attempt by this share of the window. Growth is the only signal that a retry
// can reclaim more, and it bounds the retries one turn can pay to a handful.
const maintenanceRetryGrowthRatio = 0.05

// contextMaintenanceBlocked reports whether the last receipt still suppresses
// automatic maintenance of the view fingerprinted by inputHash. est is the
// view's current estimate; zero means the caller has none and keeps the backoff.
func (a *Agent) contextMaintenanceBlocked(inputHash string, est int) (bool, string) {
	if a == nil {
		return false, ""
	}
	a.sess.compactionMu.Lock()
	defer a.sess.compactionMu.Unlock()
	r := a.sess.compactionState.LastReceipt
	if r == nil {
		// Legacy sidecars may only have BlockedInputHash without a receipt.
		if a.sess.compactionState.BlockedInputHash != "" &&
			(inputHash == "" || a.sess.compactionState.BlockedInputHash == inputHash) {
			return true, a.sess.compactionState.BlockedReason
		}
		return false, ""
	}
	if r.Status != "blocked" && r.Status != "failed" {
		return false, ""
	}
	reason := textutil.First(a.sess.compactionState.BlockedReason, r.Reason)
	// A failed view stays blocked for this generation. Changed input may retry
	// on a later turn, but not once per tool result in the same active turn.
	if r.BlockedInputHash != "" && inputHash != "" && r.BlockedInputHash != inputHash {
		turn := a.activeTurnCreatedAt.Load()
		if turn != 0 && a.sess.compaction.failedTurn.Load() == turn && !a.maintenanceRetryDue(r, est) {
			return true, reason
		}
		return false, ""
	}
	return true, reason
}

// compactionBreakerBlocks reports whether the automatic compaction path is
// parked by the tl1669 three-strike breaker.
//
// The breaker opens after compactionFailBreakerLimit consecutive failed
// passes. It closes again when the context check sees NEW input (the failed
// view's hash no longer matches the receipt's — US2: 下次上下文检查恢复), when
// a pass succeeds, or when the user asks for a manual compact — the manual
// path always runs. The one-shot physical OVERFLOW recovery is exempt too:
// it is a different lane with its own truncation rescue, and parking it
// would turn a "still sendable after truncation" case into a dead turn.
func (a *Agent) compactionBreakerBlocks(inputHash, trigger string) bool {
	if a == nil || IsManualClassTrigger(trigger) || trigger == CompactionTriggerOverflow {
		return false
	}
	if !a.sess.compaction.breakerOpen.Load() {
		return false
	}
	a.sess.compactionMu.Lock()
	r := a.sess.compactionState.LastReceipt
	a.sess.compactionMu.Unlock()
	if r != nil && r.BlockedInputHash != "" && inputHash != "" && r.BlockedInputHash != inputHash {
		// A NEW view reached the context check: re-arm the automatic path.
		a.sess.compaction.breakerOpen.Store(false)
		slog.Info("agent: compaction breaker re-armed by a new context check",
			"input_hash", shortHash8(inputHash), "failed_hash", shortHash8(r.BlockedInputHash))
		return false
	}
	return true
}

func (a *Agent) maintenanceRetryDue(r *ContextMaintenanceReceipt, est int) bool {
	window := a.effectiveContextWindow()
	if est <= 0 || window <= 0 || r.InputTokens <= 0 {
		return false
	}
	// 任务978（实验开关默认关）：投影失效回退全量态把增长门槛从 5% 压到 1%。
	// 回退态里视图就是全量 canonical，涨量即真实发送体积的增长；等满 5% 窗口
	// 才放行重试意味着全量视图要多发好几轮（978 现场的滞留形态）。健康投影态
	// 维持原门槛——受限视图/正常视图的涨量没有同等的紧迫性，防同 turn 重试
	// 风暴的原语义原样保留。
	ratio := maintenanceRetryGrowthRatio
	if earlyFoldEnabled && a.projectionFallbackActive() {
		ratio = maintenanceRetryGrowthRatioFallback
	}
	return est >= r.InputTokens+int(float64(window)*ratio)
}

func (a *Agent) emitContextMaintenance(r *ContextMaintenanceReceipt) {
	if a == nil || r == nil || a.svc.sink == nil {
		return
	}
	a.svc.sink.Emit(event.Event{Kind: event.ContextMaintenanceEvent, Maintenance: &event.ContextMaintenance{
		Status: r.Status, Action: r.Action, Trigger: r.Trigger, OperationID: r.OperationID,
		InputTokens: r.InputTokens, ResultTokens: r.ResultTokens, SavedTokens: r.SavedTokens,
		AffectedToolResults: r.AffectedToolResults, ProjectionVersion: r.ProjectionVersion,
		CacheBreak: r.CacheBreak, Reason: r.Reason, FoldInstalled: r.FoldInstalled,
	}})
}

// recordContextMaintenanceBlocked persists a generation-scoped blocked receipt.
func (a *Agent) recordContextMaintenanceBlocked(inputHash, trigger, action, reason string) {
	a.recordContextMaintenanceOutcome(inputHash, trigger, action, "blocked", reason, false)
}

// recordContextMaintenanceOutcome records blocked, failed, conflict or
// cancelled for the current generation. Automatic Prepare will not re-enter
// summary until the generation advances (successful install, manual compress,
// or lineage change).
// foldInstalled reports that an earlier ladder round of the same pass already
// installed a fold (task 303), so the failure is a missing summary refresh on a
// kept compaction, not the compaction itself failing.
// tl2367 taxonomy: "conflict" (输入冲突 — the plan's input moved, e.g. a stale
// CAS) and "cancelled" (取消 — the caller's context ended) are their own
// receipt classes; neither arms the failure backoff (contextMaintenanceBlocked
// only prices blocked/failed), because the next check must re-plan on the new
// input rather than wait out a growth step.
func (a *Agent) recordContextMaintenanceOutcome(inputHash, trigger, action, status, reason string, foldInstalled bool) {
	if a == nil || a.sess.conversation == nil {
		return
	}
	visible := a.modelVisibleMessages()
	if inputHash == "" {
		inputHash = a.contextMaintenanceInputHash(visible)
	}
	inputTokens := a.estimatedVisibleRequestTokens(visible)
	if trigger == "" {
		trigger = CompactionTriggerPressure
	}
	if action == "" {
		action = "summary"
	}
	switch status {
	case "failed", "conflict", "cancelled":
	default:
		status = "blocked"
	}
	// tl2257: canonical 快照本行原本就取（丢弃 msgs 半边），现复用给写口审计。
	msgsForAudit, transcriptVersion := a.sess.conversation.snapshotMessagesVersion()
	promptCacheKey := a.currentPromptCacheKey()
	a.sess.compactionMu.Lock()
	state := a.sess.compactionState
	previous := state
	// Suppress only repeated failures of the same view; a failure on a new
	// view must refresh the stored hash or later retries of that view are
	// never backed off.
	if state.LastReceipt != nil &&
		(state.LastReceipt.Status == "blocked" || state.LastReceipt.Status == "failed") &&
		state.LastReceipt.Action == action &&
		state.LastReceipt.BlockedInputHash == inputHash {
		a.sess.compactionMu.Unlock()
		return
	}
	now := time.Now().UTC()
	state.SchemaVersion = compactionStateSchemaCurrent
	state.TranscriptVersion = transcriptVersion
	state.PromptCacheKey = promptCacheKey
	// Do not advance projection version on failure; generation still advances so
	// CAS losers and concurrent writers cannot overwrite a newer success.
	state.Generation++
	// LastReceipt carries the blocked signal; clear legacy top-level mirrors.
	state.BlockedInputHash = ""
	state.BlockedReason = ""
	state.LastTrigger = ""
	state.LastMode = ""
	state.LastSourceTokens = 0
	state.LastResultTokens = 0
	state.LastReceipt = &ContextMaintenanceReceipt{
		OperationID: fmt.Sprintf("%s-%s-%d", status, action, state.Generation), Status: status, Action: action,
		Trigger: trigger, SourceProjection: state.Projection.ProjectionVersion,
		ProjectionVersion: state.Projection.ProjectionVersion, InputHash: inputHash,
		InputTokens: inputTokens, BlockedInputHash: inputHash, Reason: reason, FoldInstalled: foldInstalled, CreatedAt: now,
	}
	state.UpdatedAt = now
	a.sess.compactionState = state
	if err := a.persistCompactionStateLocked(); err != nil {
		a.sess.compactionState = previous
		a.sess.compactionMu.Unlock()
		return
	}
	// tl2257 写口对账断言（只观测）：blocked/failed 回执写发布的是活投影
	// 状态（折叠体可能为空=无可对账，审计自然跳过）。
	auditProjectionWriteExit(a.sess.path, "receipt_blocked", state, msgsForAudit)
	a.sess.compaction.failedTurn.Store(a.activeTurnCreatedAt.Load())
	a.sess.compactionMu.Unlock()
	a.emitContextMaintenance(state.LastReceipt)
}

// recordRecoveredAfterDietReceipt emits the tl2367 `recovered` receipt when
// this Prepare found the window already back under the trigger because the
// overflow diet rewrote the canonical ahead of it (the transaction queued on
// the transcript-rewrite right). The latch fires once per diet: ordinary
// below-trigger passes consume nothing and pay one atomic CAS. Generation
// advances like every receipt, so a plan planned against the PRE-diet
// canonical cannot CAS-install over this recovery.
func (a *Agent) recordRecoveredAfterDietReceipt(trigger string, est int) {
	if a == nil || a.sess.conversation == nil {
		return
	}
	if !a.sess.dietCoord.recoveredWindow.CompareAndSwap(true, false) {
		return
	}
	visible := a.modelVisibleMessages()
	inputHash := a.contextMaintenanceInputHash(visible)
	inputTokens := est
	if inputTokens <= 0 {
		inputTokens = a.estimatedVisibleRequestTokens(visible)
	}
	if trigger == "" {
		trigger = CompactionTriggerPressure
	}
	a.sess.compactionMu.Lock()
	state := a.sess.compactionState
	now := time.Now().UTC()
	state.SchemaVersion = compactionStateSchemaCurrent
	state.TranscriptVersion = a.sess.conversation.TranscriptVersion()
	state.PromptCacheKey = a.currentPromptCacheKeyLocked()
	// Generation 照常推进：对 pre-diet canonical 规划的计划不能越过本次恢复
	// 去 CAS 安装（tl2367 同版本单计划判据）。
	state.Generation++
	state.BlockedInputHash = ""
	state.BlockedReason = ""
	state.LastReceipt = &ContextMaintenanceReceipt{
		OperationID: fmt.Sprintf("recovered-%d", state.Generation), Status: "recovered", Action: "noop",
		Trigger: trigger, SourceProjection: state.Projection.ProjectionVersion,
		ProjectionVersion: state.Projection.ProjectionVersion, InputHash: inputHash,
		InputTokens: inputTokens,
		Reason:      "overflow diet recovered the window; compaction not needed", CreatedAt: now,
	}
	state.UpdatedAt = now
	a.sess.compactionState = state
	if err := a.persistCompactionStateLocked(); err != nil {
		a.sess.compactionMu.Unlock()
		return
	}
	a.sess.compactionMu.Unlock()
	a.emitContextMaintenance(state.LastReceipt)
}

func (a *Agent) emitCompactionTelemetry(t CompactionTelemetry) {
	detail := fmt.Sprintf("trigger=%s mode=%s summary_input=%s cache=%s src=%d fold=%d spans=%d proj=%d in=%d out=%d hit=%d miss=%d write=%d reqs=%d user_kept=%d user_dropped=%d",
		t.Trigger, t.Mode, t.SummaryInputMode, t.CacheState, t.SourceTokens, t.FoldTokens, t.Spans, t.ProjectionTokens,
		t.InputTokens, t.OutputTokens, t.CacheHitTokens, t.CacheMissTokens, t.CacheWriteTokens, t.RequestCount,
		t.UserTurnsKept, t.UserTurnsDropped)
	if t.ProviderRequestID != "" {
		detail += " provider_request_id=" + t.ProviderRequestID
	}
	// tl1397: ranges 小段增量的观测读数随遥测出数(观测面,不影响判定)。
	if t.RangesFold {
		detail += fmt.Sprintf(" ranges_fold=%d preserved=%d ranges_hit=%.3f",
			t.RangesFoldIndex, t.PreservedTokens, t.RangesCacheHit)
	}
	if t.Error != "" {
		// CompactionModeDegraded remains readable for legacy telemetry, although
		// new summarizer failures never install a degraded projection.
		if t.Mode != CompactionModeDegraded {
			slog.Warn("agent: compaction failed", "detail", detail+" err_type="+t.Error)
			return
		}
		detail += " err_type=" + t.Error
	}
	a.svc.sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo, Text: "compaction telemetry", Detail: detail})
}

func (a *Agent) emitCompactionAborted(trigger string) {
	stats := a.compactionLiveStatsSnapshot()
	a.compactionSessionStatsClose(stats)
	a.svc.sink.Emit(event.Event{Kind: event.CompactionDone, Compaction: event.Compaction{
		Trigger: trigger, Pass: int(a.sess.compactionSessionPass.Load()), Outcome: "aborted",
		Stats: stats, SessionStats: a.compactionSessionStatsSnapshot(statsValue(stats)),
	}})
}

// emitCompactionAbortedReason is emitCompactionAborted with a display-safe
// reason riding the Done (tl2216 R2 A, Go half). The frontend withdraws the
// pending candidate preview either way (the aborted outcome drops the card),
// but a pass that BURNED its summary request must not vanish without a trace —
// the reason surfaces through the same closed-class + verbatim-fallback
// contract the failed outcome uses (compactionFailureReason), so the frontend
// can log/notice it and the user can tell why the token reading never moved.
func (a *Agent) emitCompactionAbortedReason(trigger string, err error) {
	stats := a.compactionLiveStatsSnapshot()
	a.compactionSessionStatsClose(stats)
	a.svc.sink.Emit(event.Event{Kind: event.CompactionDone, Compaction: event.Compaction{
		Trigger: trigger, Pass: int(a.sess.compactionSessionPass.Load()), Outcome: "aborted",
		Reason: compactionFailureReason(err),
		Stats:  stats, SessionStats: a.compactionSessionStatsSnapshot(statsValue(stats)),
	}})
}

// statsValue normalizes a nil pass-stats snapshot into the zero value so the
// session snapshot math stays correct (nil adds nothing, tl2370).
func statsValue(stats *event.CompactionRunStats) event.CompactionRunStats {
	if stats == nil {
		return event.CompactionRunStats{}
	}
	return *stats
}

// emitCompactionFailed closes a failed pass with a visible outcome (任务 867):
// the failure used to be slog-only and the frontend read the summary-less Done
// as an abort, erasing the pending card while the watermark kept climbing.
// tl1648: the event additionally carries FoldInstalled (whether a valid
// projection is already serving — the reason a failed pass leaves the token
// reading unchanged) and LastSuccessAt (when compaction last succeeded), so
// the failed card can answer "第 N 次 / 上次成功何时 / 读数为何不降" without
// the log.
// tl2157: the event also carries ErrType (the closed failure class — the same
// token the telemetry line prints after err_type=, for the failed card's
// expandable err_type line) and Segments (the chunked pass's final per-fragment
// states, so the failed card keeps the 15/15 完成分段可见 even when the
// frontend receives the Done with no pending card left to inherit from — the
// 20261210 07:52 hydrate-replace shape). Both are optional: nil/"" keeps every
// consumer's legacy shape byte-identical.
func (a *Agent) emitCompactionFailed(trigger string, err error) {
	attempt := a.sess.compaction.failureStreak.Add(1)
	// tl1587: 失败即武装分段道闩——下一个 allowChunked 的摘要 pass 直进分段
	// 道跳过单发 rung（「连续失败≤1 次即进分段/降级路径」）；成功安装复位。
	// tl1675: the latch arms ONLY on segmentLatchArmable failures — a size or
	// empty/transport request failure. A stale-context race, a cancellation, a
	// checkpoint/model rejection, a rate limit or a dead key says nothing about
	// the single rung's viability on the next pass; arming on those chunked
	// every later pass without a single attempt (the 20261117 20:34 incident).
	// The in-loop escalation in summarizeFold keeps its own unconditional arm —
	// its error class is already segment-escalatable there.
	if segmentLatchArmable(err) {
		a.sess.compaction.segmentSummaryLatched.Store(true)
	}
	// tl1689: seal frame BEFORE the failed Done — the burned pass's final
	// readout reaches the failed card (任务 867 keeps it on the transcript),
	// so "failed after N tokens at M tok/s" is visible without the log.
	// tl2370: the failed Done also carries the final request accounting.
	stats := a.compactionLiveStatsSnapshot()
	a.compactionSessionStatsClose(stats)
	a.svc.sink.Emit(event.Event{Kind: event.CompactionDone, Compaction: event.Compaction{
		Trigger: trigger, Pass: int(a.sess.compactionSessionPass.Load()), Outcome: "failed", Attempt: int(attempt), Reason: compactionFailureReason(err),
		FoldInstalled: a.projectionLiveForCard(), LastSuccessAt: a.sess.lastCompactionSuccessAt.Load(),
		ErrType: compactionFailureErrType(err), Segments: a.compactionLiveSegmentsSnapshot(),
		Stats: stats, SessionStats: a.compactionSessionStatsSnapshot(statsValue(stats)),
	}})
	// tl1714: a failed pass now also reaches the notice surface — the failed
	// card lives in the transcript, but a single failure (empty output, warm
	// cache, no streak yet) otherwise reads as silence while the next pressure
	// window retries invisibly. Cancellations are the user's own interruption
	// (tl1714 定性：非缺陷), not a compaction fault — they stay silent here.
	if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		a.svc.sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn,
			Code:       event.NoticeCodeCompactionFailed,
			Text:       "context compaction failed this pass: " + compactionFailureReason(err),
			Detail:     fmt.Sprintf("trigger=%s attempt=%d pass=%d", trigger, int(attempt), int(a.sess.compactionSessionPass.Load())),
			Suggestion: "the next pressure check retries automatically; a manual compact forces it now"})
	}
	// 任务 1011 检测路 3（运行中压缩连败）：连败达到阈值时发一条用户可见
	// 提示——只报告读数，不改数据；修复动作（剥图+折叠饮食）由打开会话的
	// 自愈或手动修复执行，绝不在进行中的 turn 上动投影。
	if attempt == compactFailStreakThreshold {
		a.svc.sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn,
			Code:   event.NoticeCodeSessionCompactFailStreak,
			Text:   fmt.Sprintf("context compaction has failed %d times in a row; the conversation may overflow its window — reopening the conversation lets the local self-heal strip images and fold old messages", int(attempt)),
			Detail: fmt.Sprintf("streak=%d threshold=%d trigger=%s", int(attempt), compactFailStreakThreshold, trigger)})
	}
	// tl1669 US2: the three-strike circuit breaker. After the limit the
	// AUTOMATIC compaction path stops for this generation — the turn keeps
	// running on the current context, and the next context check with new
	// input re-arms it (竞品语义: zcode/claude 的连续失败熔断).
	if attempt == compactionFailBreakerLimit {
		a.sess.compaction.breakerOpen.Store(true)
		a.svc.sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn,
			Code:   event.NoticeCodeCompactionBreaker,
			Text:   fmt.Sprintf("context compaction has failed %d times in a row; automatic compaction is paused for this generation — the turn keeps running on the current context, and the next context check resumes the attempts", int(attempt)),
			Detail: fmt.Sprintf("streak=%d limit=%d trigger=%s", int(attempt), compactionFailBreakerLimit, trigger)})
	}
}

// notifyChunkedDegradation is the UI face of a pass that lost or skipped its
// single summary request and is recovering through the chunked fragment path
// (tl1675). 任务 867's failed card covers a pass that LANDS failed; this pass
// still lands, so a failed card would be false — but its degradation used to
// be invisible: the 20261117 20:34 pass went straight to fragments at 0.4s
// and neither the log nor the UI said why. reason is display-safe
// (compactionFailureReason text or the latch explanation), never transcript
// content.
func (a *Agent) notifyChunkedDegradation(trigger, reason string, sourceTokens, foldTokens int) {
	a.svc.sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo,
		Code: event.NoticeCodeCompactionChunkedFallback,
		Text: "single-request summary unavailable for this pass — compacting through the chunked fragment path",
		Detail: fmt.Sprintf("trigger=%s reason=%s source_tokens=%d fold_tokens=%d pass=%d",
			trigger, reason, sourceTokens, foldTokens, a.sess.compactionSessionPass.Load())})
}

// emitCompactionSucceeded stamps the success outcome and resets the streak.
// tl1689 补强: the ok Done additionally carries the release metrics the
// terminal card's hover states — source vs projection billed tokens (释放量),
// the summarizer request's cache hit/miss input split (摘要输入), and the
// pass's begin→Done wall duration (耗时). All from the caller's telemetry
// (every success site holds tele in scope) plus the live meter's elapsed;
// zeros mean "not carried" and the frontend hides those rows.
func (a *Agent) emitCompactionSucceeded(trigger string, messages int, summary, archive string, tele CompactionTelemetry) {
	a.sess.compaction.failureStreak.Store(0)
	// tl1669: a successful pass closes the three-strike circuit breaker — the
	// automatic compaction path is armed again.
	a.sess.compaction.breakerOpen.Store(false)
	// tl1713: any successful install clears the low-yield park — the view just
	// shrank, so the next pressure check must re-evaluate from scratch.
	a.sess.compaction.lowYieldParkEst.Store(0)
	// tl1648: the failed-card surface reports when compaction last succeeded;
	// stamped at the same place the streak resets so the two never disagree.
	a.sess.lastCompactionSuccessAt.Store(time.Now().UnixMilli())
	// tl1587: 分段道闩随成功复位——下一次压缩回到正常单发 rung。
	// tl2105b 增量2（用户 20261208 16:2x 拍板）：成功不清闩改条件复位——
	// 只有「fold 未超单发预算」的 pass（单发形态成功）清闩；超预算的
	// 分块/分段成功保闩：视图仍超单发预算，下一 pass 大概率同形态，清闩
	// 只会让它再白试一发单发。未设置判定面（boundary 摘要等）=清（legacy）。
	if !a.sess.compaction.segmentLatchKeepOnSuccess {
		a.sess.compaction.segmentSummaryLatched.Store(false)
	}
	// tl2105 缺陷1: 窗饱和指纹同点复位——成功安装意味着视图已缩水，旧指纹
	// 对新 fold 不再有判据力，留着只会误杀。
	a.sess.compaction.summarySaturationFoldEst.Store(0)
	// 任务 1021: a successful pass CLOSES its compression session — the next
	// Started (same turn, another pressure round) opens a fresh session and a
	// fresh pass counter, so the frontend never folds a later round into the
	// terminal card that just landed.
	pass := int(a.sess.compactionSessionPass.Load())
	// Close the session BEFORE emitting: the frontend resolves the terminal
	// card on this Done, and the next Started must open a fresh session
	// counter so a later pressure round never counts as a round of the
	// terminal card's session.
	a.sess.compactionSessionPass.Store(0)
	// tl1689: seal frame BEFORE Done — the pass's final readout lands as one
	// last CompactionProgress (interval-gate bypassed) so a fast pass whose
	// whole stream fit inside one 1s throttle window still shows its final
	// tokens/tps before the card resolves. Wire order: …frames → seal → Done.
	a.compactionLiveSeal()
	// tl2370: the ok Done carries the final request accounting and the
	// digest-completeness verdict (摘要已应用 vs 摘要缺尾); the truncated
	// marker is a fixed non-content string (tl2120r3 L3①), never transcript.
	stats := a.compactionLiveStatsSnapshot()
	a.compactionSessionStatsClose(stats)
	a.svc.sink.Emit(event.Event{Kind: event.CompactionDone, Compaction: event.Compaction{
		Trigger: trigger, Pass: pass, Messages: messages, Summary: summary, Archive: archive, Outcome: "ok",
		SourceTokens: tele.SourceTokens, ProjectionTokens: tele.ProjectionTokens,
		SummaryHitTokens: tele.CacheHitTokens, SummaryMissTokens: tele.CacheMissTokens,
		SummaryOutputTokens: tele.OutputTokens,
		DurationMs:          a.compactionLiveElapsedMs(),
		Stats:               stats, SessionStats: a.compactionSessionStatsSnapshot(statsValue(stats)),
		SummaryTruncated: strings.Contains(summary, truncatedDigestTailMarker),
	}})
}

// projectionLiveForCard reports whether a valid projection is currently
// serving the wire (tl1648): the failed card's「上下文读数不会下降」line keys
// off this — a pass that installed nothing leaves the reading exactly where it
// was, while a live projection means the reading reflects the previous
// successful fold.
func (a *Agent) projectionLiveForCard() bool {
	if a == nil || a.sess.conversation == nil {
		return false
	}
	msgs, msgsVersion := a.sess.conversation.snapshotMessagesVersion()
	a.sess.compactionMu.Lock()
	st := a.sess.compactionState
	a.sess.compactionMu.Unlock()
	// tl2255: the card renders per UI redraw; the verdict rides the per-lineage
	// memo like ContextMaintenanceSnapshot so the covered-prefix hash only runs
	// when the key actually moved.
	reason := projectionInvalidReasonMemoized(&a.sess.projValidity, st, msgs, msgsVersion)
	return reason == projectionFailNone
}

// compactionFailureReason reduces an error to a short, display-safe
// classification. The frontend renders it verbatim, so it must never carry
// transcript content — provider error text can echo request fragments, so
// non-classified errors stay generic.
//
// tl1648: the stale-context reason used to promise "will retry", but the
// actual behavior (context_manager.go summaryFailed → recordContextMaintenanceBlocked)
// blocks automatic retries for THIS generation — the next attempt happens at
// the next context check (new input, later turn, or manual compact), which is
// what the text now names (fork rule: the next step in an error message must
// already exist).
func compactionFailureReason(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errCompactionSessionReplaced):
		return "the session was replaced on disk while compaction was running; the pass was aborted at its next request and retries on the adopted transcript"
	case errors.Is(err, errCompressStaleContext):
		return "context changed during compaction; the pass was discarded and retries at the next context check"
	case errors.Is(err, errSummaryOutputTruncated):
		return "summarizer output was truncated"
	case errors.Is(err, errSummaryEmptyOutput):
		return "the summarizer returned no usable digest (empty output after one replay); the next pressure check or a manual compact retries it"
	case errors.Is(err, errCheckpointRejected):
		return "compaction candidate did not reduce the context"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "compaction was cancelled"
	default:
		return "summarizer request failed"
	}
}

// compactionFailureErrType maps a failed pass's error chain to the closed
// failure-class token the telemetry line prints after err_type= and the failed
// Done carries as ErrType (tl2157). Priority mirrors the real chains: the
// merge-stage sentinel wins over the truncation sentinel it wraps, so the
// 20261210 08:39 incident shape (merge recovery made no progress …: summarizer
// output truncated) classifies as "merge", and the 07:52 stale-context shape
// classifies as "compress". Closed set by construction; "" only for nil.
func compactionFailureErrType(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errCompactionMergeStage):
		return "merge"
	case errors.Is(err, errCompactionSessionReplaced), errors.Is(err, errCompressStaleContext):
		return "compress"
	case errors.Is(err, errSummaryOutputTruncated):
		return "summarizer-truncated"
	case errors.Is(err, errSummaryEmptyOutput):
		return "summarizer-empty"
	case errors.Is(err, errCheckpointRejected):
		return "checkpoint"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "cancelled"
	default:
		return "request"
	}
}
