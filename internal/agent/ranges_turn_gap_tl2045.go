// tl2045 (ranges 二期 F)——回合尾部时序:检测+执行挪到回合结束后的空闲窗口。
//
// 现状(20261205 实测):ranges 主动小折的检测与执行都挂在 prepareOnce 的
// 「低于触发线」分支(context_manager.go),即**每轮请求前的上下文准备阶段
// 同步执行**——折叠含真模型工作(E1 合并征询+段摘要),分钟级;用户消息发出
// 后、模型请求前被阻塞 11 秒(UI 显示「正在压缩对话…」)。本文件把检测点
// 迁到回合结束钩子(defer 链,activeTurnCreatedAt 清零之后),执行在无人等待
// 的间隙完成;检测条件原样复用 rangesCompactArmed(pressure/非 force/低于
// fold/低于 hard/开关),零语义变化。
//
// 执行模型(与 tl2017 B 腿同哲学、不撞面——那边管「并发道安装 park 到回合
// 间隙」,本件管「pressure 检测+执行整个挪到回合尾」):
//
//   - 检测:回合尾钩子里同步跑 rangesGapThresholdReadings + rangesCompactArmed
//     (毫秒级,与 prepareOnce 的阈值几何逐行同源),armed 才起 goroutine;
//   - 执行:goroutine 以 compactionRunMu.TryLock 取单飞位——拿不到(另一条
//     维护道在飞)直接跳过,下个回合间隙重估;拿到则全程持有,直接调
//     compactRangesFoldLocked(同一入口:保留门/笔记 4096/veto 冷却/安装 CAS
//     全部原样),pressure 触发源不走 park(安装即时落地);
//   - **不加 maintaining**(与任务920 三族消费方的对账,本件的核心取舍):
//     maintaining>0 的语义是「等它 settle」——控制器准入 park
//     (admission_guard.go:454)、写入漏斗 await(compaction_await.go)、steer
//     注入门(consumeSteer)。gap fold 是可让路的空闲工作:若抬 maintaining,
//     用户下一条消息会被控制器 park 到 fold 结束——11 秒阻塞换个地方复现。
//     不抬,三族等待者自然全部放行;单飞由 compactionRunMu.TryLock 承担,
//     安装竞争由既有 CAS+installRangesFold rebase 头(tl2017)兜底,输了走
//     既有失败遥测、下个回合间隙重试,绝不静默。
//   - 消息先到不等折叠(兜底腿):fold 在飞时(compactionRunMu 被 gap fold
//     持有)到达的自动请求,凡视图低于全量触发线,Prepare 入口直接用当前
//     视图返回、不排队等锁(context_manager.go 的 rangesGapFolding 探针)——
//     这正是 prepareOnce 低于触发线分支如今的全部语义;投影失效态
//     (staleProjectionServing/tailView)不享有此兜底,恢复道照旧等待。
//
// 计价半边(规格 §五 F「实测差值计价」):安装成功时把「相对回合尾的时延」
// 与「是否与下一回合撞车」落 compactmetrics sidecar(kind=ranges_gap_timing),
// 下一回合 start 再补一条「相对安装点的时延」读数,供二期复盘。
//
// non-goals(body 原文):不改任何触发条件、保留门、折叠语义、笔记预算、
// veto 机制(纯时机迁移);不动二期候选池其余项;全量压缩(pressure 高线)的
// 时机不动——全量仍归 prepare 回收;不做 UI 面。
package agent

import (
	"context"
	"log/slog"
	"time"
)

// rangesGapFoldTimeout bounds one turn-gap fold attempt. The consult request
// is minutes-capable (tl1669 现场 ~100s); five minutes matches
// projectionRebuildTimeout's precedent. Past the bound the attempt fails with
// the same telemetry as any failed pass and the next turn gap re-arms.
const rangesGapFoldTimeout = 5 * time.Minute

// rangesGapThresholdReadings mirrors prepareOnce's threshold geometry line for
// line (context_manager.go): the estimate, the provider-usage anchor, the
// 978 early-fold reshape and the degraded-view physical-occupancy correction.
// The turn-gap hook must judge armed on the SAME numbers the request-path
// check used to read, so this is the one place allowed to duplicate the
// sequence — keep the two in lockstep.
func (a *Agent) rangesGapThresholdReadings() (est, fold, hard int) {
	visible := a.modelVisibleMessages()
	est = a.estimatedVisibleRequestTokens(visible)
	if obs, ok := a.observedContextTokens(visible); ok {
		est = obs
	}
	fold = a.compactTrigger()
	hard = a.hardInputCeiling()
	if earlyFoldEnabled && a.projectionFallbackActive() {
		fold = max(1, int(float64(fold)*fallbackEarlyFoldRatio))
	}
	if a.sess.tailView.active() || a.staleProjectionServing() {
		est = a.maintenanceOccupancyEstimate()
	}
	return est, fold, hard
}

// rangesFoldAtTurnGap is the turn-end hook (registered in the run turn's defer
// chain BEFORE the activeTurnCreatedAt.Store(0) defer, so the LIFO unwind runs
// it AFTER the flag clears: detection and execution both see the
// no-active-turn world and the fold endpoint is the protected-tail boundary —
// 规格 §二段语义; it also unwinds after the tl2017 parked-fold flush, reading
// the post-flush view). Detection is synchronous and millisecond-cheap; the
// fold itself runs on a goroutine so the turn returns instantly.
func (a *Agent) rangesFoldAtTurnGap(reason string) {
	if a == nil || a.sess.conversation == nil {
		return
	}
	est, fold, hard := a.rangesGapThresholdReadings()
	if !rangesCompactArmed(a, ContextPreparePolicy{Trigger: CompactionTriggerPressure}, est, fold, hard) {
		return
	}
	conversation := a.sess.conversation
	slog.Info("agent: ranges gap fold armed at turn end",
		"reason", reason, "est", est, "fold_trigger", fold)
	go a.rangesGapFoldExecute(reason, conversation, time.Now().UnixNano(), est, fold)
}

// rangesFoldAtTurnGapSync is the synchronous twin of rangesFoldAtTurnGap — the
// deterministic driver the ranges test suite uses (the pre-tl2045 suite drove
// the lane through PrepareContext; the lane now lives at the turn gap, so the
// driver moved with it, assertions untouched). Production never calls it.
func (a *Agent) rangesFoldAtTurnGapSync(reason string) bool {
	if a == nil || a.sess.conversation == nil {
		return false
	}
	est, fold, hard := a.rangesGapThresholdReadings()
	if !rangesCompactArmed(a, ContextPreparePolicy{Trigger: CompactionTriggerPressure}, est, fold, hard) {
		return false
	}
	a.rangesGapFoldExecute(reason, a.sess.conversation, time.Now().UnixNano(), est, fold)
	return true
}

// rangesGapFoldExecute runs one turn-gap fold attempt: single-flight via
// compactionRunMu.TryLock (skip — never queue — when another maintenance lane
// holds it), the rangesGapFolding marker for the request-path preemption
// probe, then the UNCHANGED transaction. Failure paths mirror
// rangesFoldBeforeTrigger: warn + fold_failed sidecar, never propagated.
func (a *Agent) rangesGapFoldExecute(reason string, conversation *Session, gapEntryAt int64, est, fold int) {
	// Session switched between arm and execute: the decision belongs to the
	// old view; the next turn gap re-plans from the fresh one (same drop
	// semantics as flushParkedFoldInstalls).
	if a.sess.conversation != conversation {
		slog.Info("agent: ranges gap fold dropped — session switched", "reason", reason)
		return
	}
	if !a.sess.compactionRunMu.TryLock() {
		slog.Info("agent: ranges gap fold skipped — compaction pass in flight",
			"reason", reason, "est", est, "fold_trigger", fold)
		return
	}
	defer a.sess.compactionRunMu.Unlock()
	a.rangesGapFolding.Store(true)
	defer a.rangesGapFolding.Store(false)

	ctx, cancel := context.WithTimeout(context.Background(), rangesGapFoldTimeout)
	defer cancel()
	report, err := a.compactRangesFoldLocked(ctx, CompactionTriggerPressure, "")
	if ctx.Err() != nil {
		slog.Warn("agent: ranges gap fold cancelled", "reason", reason, "err", ctx.Err())
		return
	}
	if err != nil {
		// The gap lane's failures never fail a turn (there is no waiting turn)
		// — same visibility contract as the below-trigger lane: warn + sidecar,
		// the next turn gap retries.
		slog.Warn("agent: ranges gap fold failed",
			"reason", reason, "trigger", CompactionTriggerPressure, "decline_reason", report.reason, "err", err)
		a.recordCompactMetrics(foldFailedMetricsRecord(CompactionTriggerPressure, err.Error()))
		return
	}
	if report.outcome != CompactionInstalled {
		// Declines (below-delta / protected tail / veto cooldown / …) already
		// recorded their own fold_declined sidecar row inside the transaction.
		return
	}
	now := time.Now().UnixNano()
	raced := a.activeTurnCreatedAt.Load() != 0
	sinceTurnEndMs := max(0, (now-gapEntryAt)/int64(time.Millisecond))
	a.rangesGapFoldInstalledAt.Store(now)
	slog.Info("agent: ranges fold installed at turn gap",
		"trigger", CompactionTriggerPressure, "est_before", est, "fold_trigger", fold,
		"since_turn_end_ms", sinceTurnEndMs, "raced_next_turn", raced,
		"fold_index", report.foldIndex)
	// 计价半边(验收⑤):折叠执行点相对回合尾的时延 + 是否撞上下一回合,
	// 落 compactmetrics sidecar(append-only 审计面,与 context sidecar 无关,
	// 零 sidecar 同步代价)。
	a.recordCompactMetrics(rangesGapTimingMetricsRecord(rangesGapPhaseInstall, sinceTurnEndMs, raced, int64(report.foldIndex)))
}

// recordRangesGapFoldTurnStart prices the fold execution point against the
// NEXT turn start (规格 §五 F「实测差值计价」): at every turn start, a stamp
// left by a gap-fold install is swapped out and recorded as the lead the fold
// had before this turn needed the context. A raced install (the turn started
// first) leaves no stamp at this turn start — its install row already carries
// raced_next_turn=true.
func (a *Agent) recordRangesGapFoldTurnStart() {
	if a == nil {
		return
	}
	ts := a.rangesGapFoldInstalledAt.Swap(0)
	if ts == 0 {
		return
	}
	leadMs := max(0, (time.Now().UnixNano()-ts)/int64(time.Millisecond))
	a.recordCompactMetrics(rangesGapTimingMetricsRecord(rangesGapPhaseNextTurnStart, leadMs, false, 0))
	slog.Info("agent: ranges gap fold landed before the next turn start", "since_install_ms", leadMs)
}

// ranges_gap_timing record phases and the metrics row builder.
const (
	rangesGapPhaseInstall       = "install"
	rangesGapPhaseNextTurnStart = "next_turn_start"
)

func rangesGapTimingMetricsRecord(phase string, leadMs int64, raced bool, foldIndex int64) CompactMetricsRecord {
	return CompactMetricsRecord{
		Kind:             compactMetricsKindRangesGapTiming,
		Trigger:          CompactionTriggerPressure,
		RangesGapPhase:   phase,
		RangesGapLeadMs:  leadMs,
		RangesGapRaced:   raced,
		RangesGapFoldIdx: foldIndex,
	}
}
