package event

import "reasonix/internal/nilutil"

// Notice codes are stable machine-readable identifiers for known notices.
// Frontends localize a notice's main copy by Code and fall back to matching
// the English Text (or showing it raw) when Code is empty or unknown, so
// wording edits in Go no longer silently break localization. Values are
// wire-stable: never rename or reuse one once shipped.
const (
	NoticeCodeFinalReadiness    = "final_readiness"
	NoticeCodeEmptyFinal        = "empty_final"
	NoticeCodeProviderRejection = "provider_rejection"
	// NoticeCodeProviderRejectionRewrite / NoticeCodeProviderRejectionDegrade
	// (tl-1314): the two bounded recovery rounds of the rejection ladder —
	// round 1 injects a rewrite instruction (shorter + de-sensitized +
	// paraphrased), round 2 injects the degrade fallback (full content into a
	// workspace file, reply body only a progress summary). A third rejection
	// injects nothing and ends the run; these codes make each round searchable
	// separately from the bare provider_rejection detection notice.
	NoticeCodeProviderRejectionRewrite = "provider_rejection_rewrite"
	NoticeCodeProviderRejectionDegrade = "provider_rejection_degrade"
	// NoticeCodeMalformedToolCall (tl1707): the model emitted tool-call markup
	// (bare <bash>/<command>/<arg_key> tags) as plain text instead of a
	// structured tool_calls response — the model believed it had called tools,
	// but nothing was executed and the turn was about to end with no tool
	// results to continue from (external issue #103, deepseek-v4.1-flash,
	// autopilot silent stop). The notice makes the broken shape visible
	// instead of silent; a bounded single recovery round may follow.
	NoticeCodeMalformedToolCall = "malformed_tool_call"
	// NoticeCodeMalformedToolCallRetry (tl1707): the single bounded re-ask
	// round that follows the detection. Split from the detection code so
	// logs/frontends can search the two states separately (任务 1069 独立化
	// 纪律), and so the desktop code-keyed localization cannot flatten both
	// texts into one.
	NoticeCodeMalformedToolCallRetry = "malformed_tool_call_retry"
	NoticeCodeFallbackModelSwitched  = "fallback_model_switched"
	NoticeCodeReadinessAdvisory      = "readiness_advisory"
	NoticeCodeExecutorHandoff        = "executor_handoff"
	// NoticeCodeStalledIntent (任务 1069)：模型「宣布下一步就停」触发的续轮
	// 提醒——此前复用 executor_handoff，日志/前端无法单独检索本类事件，现独立
	// 成码（executor-handoff 自身的 run_loop 279/300/682 三处不变）。
	NoticeCodeStalledIntent                    = "stalled_intent"
	NoticeCodeToolBudget                       = "tool_budget"
	NoticeCodePromptQueued                     = "prompt_queued"
	NoticeCodeLoopGuard                        = "loop_guard"
	NoticeCodeProgressGuard                    = "progress_guard"
	NoticeCodeOperationNeedsUser               = "operation_needs_user"
	NoticeCodeEvidenceNudge                    = "evidence_nudge"
	NoticeCodeReasoningGovernor                = "reasoning_governor"
	NoticeCodeWorkspaceLease                   = "workspace_lease"
	NoticeCodeBackgroundJobFinished            = "background_job_finished"
	NoticeCodeCancelledTurn                    = "cancelled_turn_display"
	NoticeCodeProviderRequestFailed            = "provider_request_failed"
	NoticeCodeStreamInterruptedIdleTimeout     = "stream_interrupted_idle_timeout"
	NoticeCodeStreamInterruptedPrematureEOF    = "stream_interrupted_premature_eof"
	NoticeCodeStreamInterruptedConnectionReset = "stream_interrupted_connection_reset"
	// NoticeCodeStreamInterruptedServerError (任务929): the provider gateway
	// itself reset the stream (HTTP/2 RST_STREAM / an SSE error frame) — the
	// distinct face that used to flatten into premature_eof.
	NoticeCodeStreamInterruptedServerError = "stream_interrupted_server_error"
	// NoticeCodeProviderDeterministicReject (任务929 S2): the breaker proved
	// the gateway is rejecting THIS request deterministically (same reason,
	// near-identical durations, N times) — the loop stopped early instead of
	// replaying another full prefill.
	NoticeCodeProviderDeterministicReject = "provider_deterministic_reject"
	// NoticeCodePrefillSlow (任务929 S3): a first-token watch fired — no
	// provider chunk for prefillNoticeAfter while a very large context is
	// being prefetched. Says "still working" instead of leaving the transcript
	// indistinguishable from a hang.
	NoticeCodePrefillSlow                   = "prefill_slow"
	NoticeCodeUnappliedSteer                = "unapplied_steer"
	NoticeCodeMCPToolsList                  = "mcp_tools_list"
	NoticeCodeSessionRecoveryForked         = "session_recovery_forked"
	NoticeCodeSessionRecoveryAdopted        = "session_recovery_adopted"
	NoticeCodeSessionRecoveryAdoptedCovered = "session_recovery_adopted_covered"
	NoticeCodeSessionRecoveryDepthCap       = "session_recovery_depth_cap"
	// NoticeCodeSessionRecoverySuspended (tl1409): the turn-admission terminal
	// state after repeated diverged conflicts — sending is paused for this
	// session until the user reopens it; history is safe.
	NoticeCodeSessionRecoverySuspended = "session_recovery_suspended"
	// NoticeCodeSessionRecoveryPromotionStalled (tl1964): the deferred
	// promotion keeps being declined (a third-party handle denies the renames)
	// and the escalation ladder has fired — the session stays on its recovery
	// copy while background retries continue at cooldown cadence; history is
	// safe on both sides.
	NoticeCodeSessionRecoveryPromotionStalled = "session_recovery_promotion_stalled"
	// NoticeCodeSessionRecoveryNewerLineage (tl1987): the deferred promotion
	// was declined by the process-generation guard — the main file's lineage
	// was last written by a newer app instance, so folding this (older)
	// process's recovery copy back would overwrite it. The armed promotion is
	// dropped: the session keeps running on its recovery copy and both sides
	// stay intact on disk.
	NoticeCodeSessionRecoveryNewerLineage   = "session_recovery_newer_lineage"
	NoticeCodeSessionShutdownRecoveryForked = "session_shutdown_recovery_forked"
	NoticeCodeSessionConcurrentWriter       = "session_concurrent_writer"
	// NoticeCodeSessionConcurrentDualTab (task 203): the competing writer was
	// an in-process second tab on the same conversation — the real dual-writer
	// case, phrased as such instead of blaming another window or process.
	NoticeCodeSessionConcurrentDualTab = "session_concurrent_dual_tab"
	NoticeCodeSessionHeadSwitched      = "session_head_switched"
	NoticeCodeSessionHeadSelected      = "session_head_selected"
	// 任务 1116 件 1: a repair refilled the checkpoint (hydrate=done) but the
	// diet never ran and the projection is still over the model window — the
	// 20261024 新9 shape (312KB → 33.7MB, source 298%) produced silently. The
	// notice tells the user the repair is not finished and names the one-step
	// remedy (run repair again with Diet checked).
	NoticeCodeSessionRepairStillOverWindow = "session_repair_still_over_window"
	// 任务 1010 需求 4: the open landed on a head that another live head
	// strictly dominates (fewer messages AND older activity). The notice
	// carries both chains' readings; switching stays a manual versions action.
	NoticeCodeSessionSelectedHeadBehind = "session_selected_head_behind"
	// 任务 1010 需求 3: the events log holds a strictly newer, longer chain
	// than the materialized .jsonl checkpoint. Detection only — the notice
	// points at the manual fix-conversation entry (任务 1011); nothing in the
	// detection path ever writes a session file.
	NoticeCodeSessionMaterializationLag = "session_materialization_lag"
	// 任务 1011: the self-heal ran on this conversation and made it usable
	// again — head re-selected to the longer, newer chain and/or the
	// projection dieted (images stripped, old messages folded). Detail
	// carries action=key=value readings; every moved-aside version stays in
	// the versions panel, so the heal is reversible.
	NoticeCodeSessionSelfHealed = "session_selfhealed"
	// tl2015: the open-session heal flagged a projection overflow judged ONLY
	// by the local pricing estimate (no trusted usage actual exists — e.g. a
	// session with no anchor at all). A diet is destructive (strips images,
	// folds history), so an estimate-only verdict no longer auto-runs it: the
	// notice asks the user to confirm manually from the repair panel. 宁可少裁
	// 不错裁 (the 20261203/20261204 four actual=0 misjudgment scenes).
	NoticeCodeSessionDietEstimateOnly = "session_diet_estimate_only"
	// 任务 1011: consecutive compaction passes keep failing at runtime. The
	// notice only reports the streak; the local projection diet runs on the
	// open-session heal or a manual repair, never mid-turn.
	NoticeCodeSessionCompactFailStreak                          = "session_compact_fail_streak"
	NoticeCodeSessionAlsoOpen                                   = "session_also_open"
	NoticeCodeCompletionUncertain                               = "completion_uncertain"
	NoticeCodeIncompleteReadDetected                            = "incomplete_read_detected"
	NoticeCodeReadContinuationRequired                          = "continuation_required"
	NoticeCodeReadCompleted                                     = "read_completed"
	NoticeCodeReadOversizeRejected                              = "oversize_rejected"
	NoticeCodeReadStrategyRequired                              = "read_strategy_required"
	NoticeCodeReadStrategyProgress                              = "read_strategy_progress"
	NoticeCodeReadStrategyResolved                              = "read_strategy_resolved"
	NoticeCodeReadLocalSafetyPaged                              = "read_local_safety_paged"
	NoticeCodeDecisionReceipt, NoticeCodeContextEditingFallback = "decision_receipt", "context_editing_fallback"
	NoticeCodeSessionTakenOver                                  = "session_taken_over"
	NoticeCodeSessionReclaimRequested                           = "session_reclaim_requested"
	NoticeCodeSessionReclaimed                                  = "session_reclaimed"
	NoticeCodeReasoningReplayRepair                             = "reasoning_replay_repair"
	NoticeCodeTurnStalled                                       = "turn_stalled"
	// NoticeCodeTurnStalledCompacting (任务1147): same silence measurement as
	// turn_stalled, but a compaction pass is in flight — the neutral copy
	// tells the user the turn is waiting on compaction instead of urging a
	// Stop (2026-10-24 field report: a healthy chunked compaction read as a
	// failure because the stall warning kept firing during it).
	NoticeCodeTurnStalledCompacting = "turn_stalled_compacting"
	// NoticeCodeTurnPreflightStallAbort (tl-1213): the turn-level watchdog
	// auto-terminated a turn whose last tool outcome was a preflight (not_run)
	// failure and which produced no further events for the abort threshold.
	// The turn used to hang in "running" forever (2026-10-28 field incident:
	// 40 minutes of dead air, steer/followup delivery fully blocked). The
	// notice is the user-visible error face; the turn lands as failed with a
	// controller TurnPreflightStallAbortError cause, never as a silent finish.
	NoticeCodeTurnPreflightStallAbort = "turn_preflight_stall_abort"
	// NoticeCodeCollabReplyNudge (task 530): a turn closed with unanswered
	// require_reply cross-session mail and the host injected one visible
	// reply reminder into the conversation.
	NoticeCodeCollabReplyNudge = "collab_reply_nudge"
	// 任务731 异常态自动续轮（579 家族第三形态）：一次续轮注入的用户可见
	// 留痕，与连续续轮预算用尽后的停止告警。
	NoticeCodeAutopilotResumeFired     = "autopilot_resume_fired"
	NoticeCodeAutopilotResumeExhausted = "autopilot_resume_exhausted"
	// NoticeCodeUnattendedGateAutoContinue (task 868): an unattended tab's
	// restart recovery gate was cleared automatically at the restore point so
	// the queued work keeps flowing without the three-choice banner. The
	// user-visible trace of the automatic decision — attended tabs keep the
	// gate and never emit this.
	NoticeCodeUnattendedGateAutoContinue = "unattended_gate_auto_continue"
	// NoticeCodeRestartGateAutoContinue (tl1357 形态③): the restart recovery
	// gate (auto-paused queue left by a cross-process restart) is cleared at
	// the restore point for EVERY tab posture — unattended (task 868) and now
	// attended alike. The user's own pre-restart messages must replay instead
	// of waiting behind a gate nobody answers (20261102 实测：重启后引导消息
	// 还在但会话没收到). User-held pauses (UserPaused), dial=off, pure review
	// shelves and interrupted-tool reviews keep their gates unchanged.
	NoticeCodeRestartGateAutoContinue = "restart_gate_auto_continue"
	// NoticeCodeCollabDeliverySilent (任务894): a cross-session delivery
	// outcome that needs no sender action (injected / normal queued_followup /
	// steer degraded to a queued follow-up) was demoted from an injected host
	// message to this UI-layer notice — the model never reads it; the durable
	// channel stays the 570 delivery receipt (get_message_status by messageId).
	NoticeCodeCollabDeliverySilent = "collab_delivery_silent"
	// NoticeCodeInboxLargeItem (任务999): a queued instruction's encoded body
	// crossed the advisory 4 MiB threshold. Informational only — the item was
	// admitted (the hard ceiling is DefaultMaxItemBytes, 16 MiB since 999) and
	// nothing needs action, so it follows the 任务894 no-action tier: a UI
	// notice, never an injected model message.
	NoticeCodeInboxLargeItem = "inbox_large_item"
	// NoticeCodeSteerDegraded (任务1094缺陷B): a same-session composer steer
	// (EnqueueInboxSteerForTurn / SteerInboxItemForTurn) was rejected by the
	// mid-turn admission gate and degraded to a queued follow-up — the exact
	// semantic the cross-session pump already surfaces as a "steer_degraded"
	// notice (session_collab.go). 任务894 no-action tier: UI notice only, the
	// durable queue keeps the item (it runs as the next turn's input), and the
	// model never sees the notice.
	NoticeCodeSteerDegraded = "steer_degraded"
	// Goal lifecycle notices (tl1459): every transition that takes a running
	// Goal out of running, plus the one that keeps it running while its
	// auto-continue stops, carries one of these codes. Text stays the English
	// technical line; Detail carries cause=<cause> (and reason/err when known).
	// Frontends localize the human half by Code, keep Detail visible, and
	// refresh the Goal state on any goal_* notice — the 2026-11-06 incident left
	// the Goal control showing "on" for a FSM that had already stopped.
	NoticeCodeGoalComplete           = "goal_complete"
	NoticeCodeGoalBlocked            = "goal_blocked"
	NoticeCodeGoalPaused             = "goal_paused"
	NoticeCodeGoalStopped            = "goal_stopped"
	NoticeCodeGoalCleared            = "goal_cleared"
	NoticeCodeGoalAutoContinueHalted = "goal_auto_continue_halted"
	// tl1472 目标对象化: goal_created reports the model channel's create_goal
	// install (双通道创建); goal_disarmed reports disarm 全集① — a user message
	// withdrew the auto-continue permit while the goal object stays active.
	// Same dual-track contract as the codes above: Text is the English
	// technical line, Detail carries cause=; frontends refresh the Goal state.
	NoticeCodeGoalCreated  = "goal_created"
	NoticeCodeGoalDisarmed = "goal_disarmed"
	// NoticeCodeReasoningOnlyContinuation (tl-1166 B): a final carried ONLY
	// reasoning with an empty visible answer; the host injected ONE reminder
	// asking the model to answer directly (its thinking stays in history).
	// Informational — the continuation round follows immediately.
	NoticeCodeReasoningOnlyContinuation = "reasoning_only_continuation"
	// NoticeCodeReasoningOnlyFinal (tl-1166 C): the continuation still produced
	// no visible answer, so the fallback body (both thinking segments,
	// chronological) was synthesized into the assistant message. The notice
	// card carries the retry action.
	NoticeCodeReasoningOnlyFinal = "reasoning_only_final"
	// NoticeCodeCompactionChunkedFallback (tl1675): a compaction pass degraded
	// to the chunked fragment path — either its single summary request failed
	// on a size-class error, or the cross-pass segment latch skipped the single
	// rung. The pass still lands a digest, so this is its visible "why" (the
	// degraded shape is slower and bills more cache-miss tokens), not a failure
	// outcome; the failed face stays with 任务 867's failed card.
	NoticeCodeCompactionChunkedFallback = "compaction_chunked_fallback"
	// NoticeCodeToolWatchdogTimeout (tl1931 档③): a host tool execution hit the
	// executor's bounded watchdog (hung during normal execution or ignored
	// cancellation past the straggler grace) and was abandoned/quarantined so
	// the turn never waits unboundedly.
	NoticeCodeToolWatchdogTimeout = "tool_watchdog_timeout"
	// NoticeCodeStopEscalated (tl1931 档②): a stop request timed out waiting for
	// the turn to settle and automatically escalated (L1→L2 force grace or
	// L2→L3 force-abandon).
	NoticeCodeStopEscalated = "stop_escalated"
	// NoticeCodeRefPathUnresolved / NoticeCodeRefPathNotFound (tl2214): the two
	// miss classes for a path-shaped @reference the resolver could not turn
	// into content. "unresolved" = the reference itself could not be turned
	// into a readable local location (UNC share, invalid path syntax,
	// permission); "not_found" = the path form was fine but nothing exists
	// there. Resolving absolute paths inject silently — these codes only ever
	// carry a miss. Detail carries token=<@token>; the desktop localizes both
	// by code (notice.refPathUnresolved / notice.refPathNotFound, en/zh/zh-TW)
	// with the token interpolated.
	NoticeCodeRefPathUnresolved = "ref_path_unresolved"
	NoticeCodeRefPathNotFound   = "ref_path_not_found"
)

// 任务1079: high-frequency failure notices now carry an actionable next step
// ("怎么办") instead of only naming what happened. The wire field is
// Event.Suggestion; the copy itself lives in the FRONTEND locale dictionaries
// keyed by code (notice.suggestion.* in zh/en/zh-TW, resolved by
// noticeSuggestions.ts) so it follows the three-locale contract and language
// switches apply. Go keeps only the stable codes below plus the Suggestion
// pass-through field — any notice without a suggestion renders exactly as
// before (empty field, no line).
const (
	// NoticeCodeSurfaceTimeout (任务1026 导航遮罩超时)：加载遮罩超时已释放，
	// 用户不知道还能做什么。此前只有前端文案键（navigation.surfaceTimeout），
	// 没有 notice 码；1079 给它一个稳定码以便统一挂「怎么办」。
	NoticeCodeSurfaceTimeout = "surface_timeout"
	// NoticeCodeHeaderWaitLight (任务1080)：首字节等待的 3~5s 轻提示档，
	// 与 30s 的 header_wait_slow（927）区分：轻提示只说「正在等待响应」，
	// 不带「响应较慢」的告警语义。
	NoticeCodeHeaderWaitLight = "header_wait_light"
)

// EmitEvent is the notice 统一 Emit 入口（任务1079-b 保留）：仅做非 nil 保护，
// 行为与直接 s.Emit 等价。历史上这里曾按 code 回填双语 Suggestion 常量——
// 已改为前端按 code 从 locale 词典取（见下方口径说明）。
func EmitEvent(s Sink, e Event) {
	if nilutil.IsNil(s) {
		return
	}
	s.Emit(e)
}

// 任务1079（1079-b，2026-10-23 改口径）：不再在 EmitEvent 里按 code 回填
// Suggestion。旧方案把「怎么办」硬编码成 Go 侧中英双语常量，与本仓库「文案
// 一律走 locale 三语（zh/en/zh-TW）」的规范相悖——同一句话会绕过前端 i18n
// 词典，语言切换不生效，且双语混排在任一语言下都读不干净。
//
// 现口径：前端（desktop/frontend/src/lib/noticeSuggestions.ts）按 code 从
// locale 词典（notice.suggestion.* 键）取「怎么办」，Go 侧只保留 Event.
// Suggestion 字段与 wire 透传（发射方需要硬指定时仍可手填）。EmitEvent 仅
// 作为 notice 统一入口保留（非 nil 保护），行为与直接 s.Emit 等价。
// NoticeCodeSuggestionTexts 同步移除——任何按 code 查文案的逻辑收敛到前端
// 一处，避免两份文案漂移。

// 任务553: wake-yield code lives in its own block so the wire-stable table
// above keeps its alignment history intact.
const (
	// NoticeCodeBackgroundJobWakeYielded: a completion wakeup yielded to
	// in-flight or queued user work; the queued summaries ride the next real
	// turn or the automatic re-kick once the gate reopens.
	NoticeCodeBackgroundJobWakeYielded = "background_job_wake_yielded"
)

// 任务408 异步决策点回访: pending-card lifecycle notices. Enqueue marks the
// in-session "决策点已挂起待你决定" flag; the count itself rides the runtime
// state snapshot (PendingCards).
const (
	NoticeCodePendingCardEnqueued = "pending_card_enqueued"
)

// 任务912 P1-d: a rejected credential is the one provider failure the user —
// not the agent — has to fix, so it gets its own code for a front-end banner
// instead of a log line nobody reads.
const (
	NoticeCodeCredentialExpired = "credential_expired"
)

// 任务912 P1-c: compaction failed N times in a row, so the turn's context was
// clipped to a sliding window instead of going out full. A warn notice, not a
// log line: the model just lost history and the user should be able to see why.
const (
	NoticeCodeSlidingWindowCap = "sliding_window_cap"
)

// 任务927: the response-header wait is an EARLIER silence phase than 929 S3's
// prefill watch — the request is out but the gateway has not sent response
// headers at all (the 2026-10-16 anthropic-endpoint incident sat 300s here
// with zero events, then burned the same wait up to four times). The two
// watch phases are structurally exclusive: the prefill watch only arms once
// headers arrive, so header_wait_slow and prefill_slow can never both name
// the same stretch of silence.
const (
	// NoticeCodeHeaderWaitSlow: still awaiting response headers past the
	// threshold; repeats carry the elapsed wait in Detail so a multi-minute
	// wait reads as progress, not a frozen counter.
	NoticeCodeHeaderWaitSlow = "header_wait_slow"
	// NoticeCodeHeaderTimeoutRetry: one response-header timeout consumed a
	// retry; before the next full replay, tell the user this loop re-pays the
	// whole prefill each round and what to do instead.
	NoticeCodeHeaderTimeoutRetry = "header_timeout_retry"
	// NoticeCodeHeaderTimeoutGiveup: consecutive response-header timeouts on
	// the same request are deterministic (the timeout is OUR client-side
	// timer, so durations are near-identical by construction) — stop the
	// loop early instead of burning every remaining attempt.
	NoticeCodeHeaderTimeoutGiveup = "header_timeout_giveup"
)

// tl1460 默认停止审查层（非 Goal 会话也生效）: the turn-end review's two
// visible actions. stop_review_continued is the per-round 「因 X 继续
// （第 N/5）」 line; stop_review_capped is the budget stop that fires when the
// work is STILL unfinished after the configured continuation ceiling — it
// carries the pending list in its Text and rules=/continuation= in Detail.
// Same dual-track contract as the goal_* codes: Text is the English technical
// line, Detail carries cause=stop_review plus the matched rule tokens;
// frontends localize the human half by Code.
const (
	NoticeCodeStopReviewContinued = "stop_review_continued"
	NoticeCodeStopReviewCapped    = "stop_review_capped"
)

// NoticeCodeLoopBreaker (tl1514 面二): the in-running loop breaker interrupted
// a turn whose tool rounds kept repeating the SAME call shape with zero new
// host evidence (writes/commands/unique reads/todo advances) past the
// threshold — the 弱模型不转向 field shape (2026-11-06 deepseek-flash 现场确认
// 图片路径→读取 51 次循环). The turn lands as recovery_paused with
// StopReason=loop_breaker; this notice is the visible cause line (Text is the
// English technical half, Detail carries cause=loop_breaker rounds=N/M
// tools=…, same dual-track contract as the goal_*/stop_review_* codes).
// Complementary to tl1460's turn-end review: that layer judges at the turn
// boundary (轮末), this one inside a running turn (running 内).
const (
	NoticeCodeLoopBreaker = "loop_breaker"
)

// NoticeCodeCompactionBreaker (tl1669 US2): the three-strike circuit breaker
// tripped — automatic compaction is paused for this generation after
// consecutive failed passes. The turn is NOT dead: it keeps running on the
// current context, and the next context check re-arms the automatic path.
// Text is the English technical half, Detail carries streak/limit/trigger/
// reason (same dual-track contract as the other notice codes).
const (
	NoticeCodeCompactionBreaker = "compaction_breaker"
)

// NoticeCodeCompactionFailed (tl1714): a compaction pass failed and will not
// land this round — the failure used to ride only the transcript failed card
// (任务 867) while the user-visible notice surface stayed silent until the
// streak thresholds, so a single empty-output failure looked like nothing
// happened (20261119 现场: 3× empty output 静默，靠下次压力窗口自然重试).
// Emitted per failed pass AFTER the bounded replay; cancellations (the user's
// own interruption) stay silent. Detail carries trigger/attempt/pass, Text is
// display-safe (compactionFailureReason), Suggestion names the retry path.
const (
	NoticeCodeCompactionFailed = "compaction_failed"
)

// NoticeCodeSentinelDisabledRules / NoticeCodeSentinelDisabledRulesRestored
// (tl1923, 原 tl896/tl1400 文案的稳定标识)：[sentinel].disabled_rules 的禁用
// 告知与恢复告知。两条 Notice 同步置 Transient——会话内即时显示一次，不落
// transcript、历史不重放（tl896 的知情诉求由设置页常驻指示承接）；Code 让
// 消费方按稳定 id 识别，而非匹配自然语文案。
const (
	NoticeCodeSentinelDisabledRules         = "sentinel_disabled_rules"
	NoticeCodeSentinelDisabledRulesRestored = "sentinel_disabled_rules_restored"
)
