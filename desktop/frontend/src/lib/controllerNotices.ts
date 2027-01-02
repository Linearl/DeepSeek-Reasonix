import { asArray } from "./array";
import { t, type DictKey } from "./i18n";
import type { HistoryMessage, WireFinalReadiness, WireDecisionReceipt } from "./types";
import type { Item } from "./useController";
import { readPauseItem } from "./readPause";

// Task 658: the concurrent-writer notice used to be plain text pointing at a
// manual route (history panel → select the conversation → View versions). The
// inline button opens the same version dialog directly, so the notice carries
// its own action instead of only describing one.
// tl-1166: the C fallback notice (reasoning_only_final) carries the retry
// action — one click drops a re-answer prompt into the composer (the
// manual_continue pattern; there is no regenerate API, the prompt IS the
// retry).
function inlineActionForCode(code?: string): "view_versions" | "retry_reasoning_only" | undefined {
  if (code === "session_concurrent_writer") return "view_versions";
  // tl2449: the diverged-fork disclosure carries its own entry into the same
  // version dialog (R2: the notice must point at a real switch-back entry).
  if (code === "session_recovery_forked") return "view_versions";
  if (code === "reasoning_only_final") return "retry_reasoning_only";
  return undefined;
}

// tl2449: the diverged-fork notice interpolates key=value readings the Go side
// attaches at the fork emission point (internal/control/controller.go): the
// forked branch is where the runtime continues, so snapshot_messages is what
// the user's current version holds while disk_messages is what the displaced
// disk transcript keeps. Required shape `snapshot_messages=<n> disk_messages=<n>`
// (parsed by detailParams, camelCase bridged); format drift returns undefined,
// which keeps the notice quiet — the pre-tl2449 face — instead of rendering an
// un-interpolated placeholder. Pinned by the tl2449 frontend test.
export function divergedForkNoticeReadings(detail?: string): { snapshotMessages: number; diskMessages: number } | undefined {
  if (!detail) return undefined;
  const params = detailParams(detail);
  const snapshot = Number(params.snapshotMessages);
  const disk = Number(params.diskMessages);
  if (!Number.isFinite(snapshot) || !Number.isFinite(disk) || snapshot < 0 || disk < 0) return undefined;
  return { snapshotMessages: snapshot, diskMessages: disk };
}

// 任务1079：六条高频失败提示的「怎么办」行——按 notice code 从 locale 词典
// （notice.suggestion.*，三语齐全）取文案。后端 Event.Suggestion 为空时兜底；
// 后端显式携带时（未来某个发射点硬指定）以后端为准。code 不在表内 → undefined，
// notice 渲染与改动前逐字一致（不渲染该行）。
const noticeSuggestionKeys: Record<string, DictKey> = {
  // 导航遮罩超时（任务1026 现场例①：「加载超时，重试无效」用户不知能做什么）。
  surface_timeout: "notice.suggestion.surfaceTimeout",
  // final_readiness 未通过（本轮输出可能不完整）。
  final_readiness: "notice.suggestion.finalReadiness",
  // recovery_paused（自动重试已暂停；关闭占用窗口后重试）。
  recovery_paused: "notice.suggestion.recoveryPaused",
  // provider_rejection（供应商侧拒绝：换措辞重发；二次被拒换模型）。
  provider_rejection: "notice.suggestion.providerRejection",
  // 修复会话面板「使用中」/ lease busy（任务1079 现场例②：124MB 会话按钮
  // 置灰无说明——这里是那句「为什么不能点、该怎么办」）。
  session_also_open: "notice.suggestion.leaseBusy",
  // oversized event log 保底跳过（设置→修复会话单独处理）。
  session_compact_fail_streak: "notice.suggestion.oversizedEventLog",
  // tl1645：header_wait_light 不再配 suggestion 行——1080 的后端正文
  // （i18n HeaderWaitLightNotice）与 1079 的 suggestion 文案逐字相同，两行
  // 连排同句（用户 20261116 15:33 截图「出现两次」）。等待文案由后端正文
  // 单点承载，suggestion 键 notice.suggestion.headerWaitLight 保留在词典
  // （不动文案内容）但从本表摘除，杜绝重复渲染。
  // 任务1081：续轮耗尽转人工时的「建议下一步」行（试过什么的摘要走 errText）。
  autopilot_resume_exhausted: "notice.suggestion.autopilotResumeExhausted",
};

// noticeSuggestion resolves the localized "怎么办" line for a code, or
// undefined when the code has no suggestion (renders nothing — identical to
// pre-1079 output).
export function noticeSuggestion(code?: string): string | undefined {
  if (!code) return undefined;
  const key = noticeSuggestionKeys[code];
  return key ? t(key) : undefined;
}

export function appendNoticeItem(items: Item[], seq: number, id: string, level: "info" | "warn", rawText: string, detail?: string, code?: string, decisionReceipt?: WireDecisionReceipt, createdAt?: number, backendSuggestion?: string, messageId?: string): { items: Item[]; seq: number } {
  const trimmedDetail = detail?.trim();
  if (quietTranscriptNoticeKey(rawText, code, trimmedDetail)) return { items, seq };
  const text = localizedNoticeText(rawText, code, trimmedDetail);
  if (quietTranscriptNoticeKey(text, code, trimmedDetail)) return { items, seq };
  const inlineAction = inlineActionForCode(code);
  // 1079：「怎么办」行——后端显式携带优先，否则按 code 从 locale 词典取；
  // 两者皆空 → 不渲染该行（与改动前逐字一致）。
  const suggestion = backendSuggestion?.trim() || noticeSuggestion(code);
  // tl2256 R4 (B2)：水合 notice 行透传源消息 durable id（SteerRows 等）——
  // 水合页与实时回执/事件按同一身份收敛；缺字段（旧后端/其他 notice 种）走
  // 原路径，两形态读取。
  return { items: [...items, { kind: "notice", id, level, text, ...(trimmedDetail ? { detail: trimmedDetail } : {}), ...(code ? { code } : {}), ...(suggestion ? { suggestion } : {}), ...(decisionReceipt ? { decisionReceipt } : {}), ...(inlineAction ? { action: inlineAction } : {}), ...(createdAt ? { createdAt } : {}), ...(messageId ? { messageId } : {}) }], seq: seq + 1 };
}

export function errorMessage(err: unknown): string {
  if (err instanceof Error) return err.message;
  if (typeof err === "string") return err;
  return String(err || "");
}

// tl1393: keep these predicates, the Go pin test and the FE mocks in sync.
// Admission: internal/control/controller.go defines ErrTurnRunning ("turn already running").
// Five separate exact-turn sites emit `turn %q is not the active turn for tab %q`:
//   desktop/turn_runtime_api.go (validatePromptIdentity, AnswerPromptForTab)
//   desktop/inbox_app.go (EnqueueInboxSteerForTurn, SteerInboxItemForTurn,
//     EnqueueInboxSteerForTurnWithInvocations added in tl2485)
export function isTurnAlreadyRunningRejection(err: unknown): boolean {
  return /turn already running/i.test(errorMessage(err));
}

// tl1303/tl1393: the exact-turn fence bounced the turnId the frontend held
// (turn ended or rolled over between the snapshot and the fence). This is the
// "no injectable live turn" signal — the replacement turn must not be steered
// through the session-level channel; the text belongs in the durable
// follow-up queue (the turn-boundary pump dispatches it when the run exits).
export function isNotActiveTurnRejection(err: unknown): boolean {
  return /is not the active turn/i.test(errorMessage(err));
}

const noticeCodeKeys: Record<string, DictKey> = {
  final_readiness: "notice.finalReadiness",
  search_sources_not_provided: "sources.notProvided",
  empty_final: "notice.emptyFinal",
  executor_handoff: "notice.executorHandoff",
  tool_budget: "notice.toolBudget",
  prompt_queued: "notice.promptQueued",
  loop_guard: "notice.loopGuard",
  workspace_lease: "notice.workspaceLease",
  cancelled_turn_display: "notice.cancelledTurnDisplay",
  session_recovery_forked: "recovery.noticeSavedCopy",
  session_recovery_adopted: "recovery.noticeAdopted",
  session_recovery_adopted_covered: "recovery.noticeAdoptedCovered",
  session_recovery_depth_cap: "recovery.noticeKeptCurrent",
  session_shutdown_recovery_forked: "recovery.noticeSavedCopy",
  session_concurrent_writer: "recovery.noticeConcurrentWriter",
  // Task 203: an in-process second tab on the same conversation — the real
  // dual writer — gets its own phrasing instead of blaming another window.
  session_concurrent_dual_tab: "recovery.noticeConcurrentDualTab",
  // tl1446-2: diverged 终局（tl1409 引入的 code）——重试耗尽后发送暂停。
  // 此前无码映射，英文长句直出 warn 条；文案与 recovery.divergedToast 家族
  // 同源补齐 notice 半边（说清冲突/影响/下一步，历史不丢）。
  session_recovery_suspended: "recovery.noticeRecoverySuspended",
  // tl1964：晋升阶梯升级后的滞留提示——会话仍在恢复副本上运行，后台已转入
  // 低频冷却重试；code 无映射会英文长句直出，三语键在 locales。
  session_recovery_promotion_stalled: "recovery.noticePromotionStalled",
  // tl1987：进程代际闸拒绝转正——主文件已被更新代际的实例重写，旧代际副本
  // 不再自动折回（登记出队，副本继续承载会话）；与 promotion_stalled 同理
  // 不进 quiet 表，必须在对话流可见。
  session_recovery_newer_lineage: "recovery.noticeNewerLineage",
  session_head_switched: "recovery.noticeHeadSwitched",
  session_head_selected: "recovery.noticeHeadSelected",
  // 任务 1116 件 1：修复回填了检查点但 diet 没跑、投影仍超窗——面板告警。
  session_repair_still_over_window: "recovery.noticeRepairStillOverWindow",
  // tl2015：仅估算判超窗（无可信实账）不再自动 Diet（破坏性动作宁少裁不错
  // 裁）——notice 引导去修复面板人工确认。
  session_diet_estimate_only: "recovery.noticeDietEstimateOnly",
  session_also_open: "recovery.noticeAlsoOpen",
  decision_receipt: "notice.decisionReceiptTitle",
  context_editing_fallback: "notice.contextEditingFallback",
  turn_stalled: "notice.turnStalled",
  // 任务1147：分块压缩运行期间的静默告警走中性文案——用户实测压缩全程被
  // 「卡住了请点击停止」诱导按失败处置；压缩中静默是等待单次摘要请求，
  // 不是卡死。
  turn_stalled_compacting: "notice.turnStalledCompacting",
  // Task 325: autopilot is yolo-only, so both gate outcomes get their own copy
  // instead of falling through to the backend's bilingual fallback string.
  autopilot_requires_yolo: "notice.autopilotRequiresYolo",
  autopilot_closed_off_yolo: "notice.autopilotClosedOffYolo",
  // 任务 465 两维矩阵：档位切换自动满足 yolo 前置的决策留痕（用户可见半）。 
  autopilot_assumed_yolo: "notice.autopilotAssumedYolo",
  // 任务 731 异常态自动续轮：一次续轮注入留痕 + 连续预算用尽的停止告警。
  autopilot_resume_fired: "notice.autopilotResumeFired",
  autopilot_resume_exhausted: "notice.autopilotResumeExhausted",
  // 任务 868 无人值守恢复门自动继续：恢复点的自动决策留痕（tl1357 起有
  // 人会话同样触发，见下方 restart_gate_auto_continue）。
  unattended_gate_auto_continue: "notice.unattendedGateAutoContinue",
  // tl1357 形态③：重启恢复门自动继续（有人/无人值守一体）——重启前的
  // 排队消息自动重放，不再等「继续执行」点击；用户暂停/dial=off/纯检视架/
  // 中断工具四道保留闸不触发本码。
  restart_gate_auto_continue: "notice.restartGateAutoContinue",
  // 任务999：单条 >4MiB 软提醒——已入队、无需行动，只作提示（不打断、不注入模型）。
  inbox_large_item: "notice.inboxLargeItem",
  // 任务1094缺陷B：本会话 composer 引导降级为排队 follow-up——语义与跨会话
  // 路径的 steer_degraded notice 相同（消息将在下一轮发送，不会丢失），仅是
  // same-session 适配文案（无 messageId / get_message_status）。
  steer_degraded: "notice.steerDegraded",
  // tl-1166: reasoning-only finals — B 的续写提醒（info）与 C 的保底合成正文
  // 告警（warn，带重试按钮）。
  reasoning_only_continuation: "notice.reasoningOnlyContinuation",
  reasoning_only_final: "notice.reasoningOnlyFinal",
  // tl1296：write authority stale 拒绝族——此前 Go 英文长句直出（无码不映
  // 射），崩溃恢复期用户看到「close and reopen」不知所以。桌面端按 code 取
  // 三语文案，补「应用崩溃后正在恢复」状态说明降低慌乱。
  session_write_authority_stale: "notice.writeAuthorityStale",
  // tl1296：自动恢复成功的纠正行（tl1342 提交面 + tl1296 引导重试面共用
  // 一个 code）——崩溃恢复语境下的「已恢复、消息在跑/在投递」。
  write_authority_auto_recovered: "notice.writeAuthorityRecovered",
  // tl1707（外部 issue #103）：模型把工具调用标记当普通文本输出（未走
  // tool_calls 结构化通道），工具未被执行——检测告警（warn）与唯一一次
  // 有界重发提醒（info）各占一码，分别取词典。
  malformed_tool_call: "notice.malformedToolCall",
  malformed_tool_call_retry: "notice.malformedToolCallRetry",
  // tl2671（tl2521 A-3 遗留）：级联审批转发到任务来源会话后，本轮有界等待
  // （markCascadeWaitBegin 刻意不推 live stream，此 notice 是唯一发布的可见
  // 行）——code 无映射时英文长句直出，三语键在 locales。等待中的实时状态条
  // 见 Composer（composer.cascadeWaitBanner，判据 waiting_user 且无面板）。
  cascade_ask_wait: "notice.cascadeAskWait",
};

// tl1459: Goal lifecycle notices. The backend emits one goal_* notice every
// time a running Goal leaves running (plus goal_auto_continue_halted when the
// Goal stays on but its auto-continue stopped). Dual track: the human half is
// localized here from the code and the cause in Detail (cause=<id>); the
// backend's technical line stays visible as the notice detail. useController
// also refreshes the tab's Goal state on any of these codes — that refresh is
// what keeps the Goal control from showing "on" for a Goal the backend already
// stopped (the 2026-11-06 early-stop desync).
const goalNoticeKeys: Record<string, DictKey> = {
  goal_complete: "notice.goalComplete",
  goal_blocked: "notice.goalBlocked",
  goal_paused: "notice.goalPaused",
  goal_stopped: "notice.goalStopped",
  goal_cleared: "notice.goalCleared",
  goal_auto_continue_halted: "notice.goalAutoContinueHalted",
  goal_created: "notice.goalCreated",
  goal_disarmed: "notice.goalDisarmed",
};

const goalCauseKeys: Record<string, DictKey> = {
  report_blocked: "notice.goalCause.reportBlocked",
  evaluator_blocked: "notice.goalCause.evaluatorBlocked",
  budget_spend: "notice.goalCause.budgetSpend",
  evaluator_unavailable: "notice.goalCause.evaluatorUnavailable",
  recovery_paused: "notice.goalCause.recoveryPaused",
  ask_unanswered: "notice.goalCause.askUnanswered",
  manual: "notice.goalCause.manual",
  autopilot_time_limit: "notice.goalCause.autopilotTimeLimit",
  durability_failure: "notice.goalCause.durabilityFailure",
  stop_requested: "notice.goalCause.stopRequested",
  context_cancelled: "notice.goalCause.contextCancelled",
};

// isGoalLifecycleNotice reports whether a notice code announces a Goal state
// change the frontend must re-read.
export function isGoalLifecycleNotice(code?: string): boolean {
  return Boolean(code && Object.prototype.hasOwnProperty.call(goalNoticeKeys, code));
}

// goalCauseLabel localizes a backend cause id; an unknown id stays verbatim so
// a newer backend's cause is never hidden.
export function goalCauseLabel(cause?: string): string {
  const id = (cause ?? "").trim();
  if (!id) return "";
  const key = goalCauseKeys[id];
  return key ? t(key) : id;
}

const streamInterruptReasonCodeKeys: Record<string, DictKey> = {
  stream_interrupted_idle_timeout: "notice.streamInterruptReason.idleTimeout",
  stream_interrupted_premature_eof: "notice.streamInterruptReason.prematureEof",
  stream_interrupted_connection_reset: "notice.streamInterruptReason.connectionReset",
  // 任务929: the gateway itself reset the stream (HTTP/2 RST / SSE error
  // frame) — its own face instead of a flattened "premature eof".
  stream_interrupted_server_error: "notice.streamInterruptReason.serverError",
};

export function localizedNoticeText(text: string, code?: string, detail?: string): string {
  if (code === "unapplied_steer") {
    const separator = text.indexOf("\n");
    const guidance = separator >= 0 ? text.slice(separator + 1) : text;
    return t("notice.unappliedSteer", { guidance });
  }
  // tl2214: the two @path-miss classes interpolate the token from the backend
  // text ("@<token> — …"), NOT from Detail — paths with literal spaces
  // (C:\Program Files\…) would truncate under the key=value Detail parser.
  // The token rides the full Text verbatim; shape drift falls through to the
  // backend's English line so the token is never dropped from the copy.
  if (code === "ref_path_unresolved" || code === "ref_path_not_found") {
    const token = /^(@.+?) — /.exec(text)?.[1];
    if (token) {
      return t(code === "ref_path_unresolved" ? "notice.refPathUnresolved" : "notice.refPathNotFound", { token });
    }
  }
  // 任务 1010: the head-behind and materialization-lag notices carry their
  // readings as key=value pairs in the event Detail; without a Detail the
  // backend's English text falls through unchanged.
  if (code === "session_selected_head_behind" || code === "session_materialization_lag") {
    const params = detailParams(detail);
    if (Object.keys(params).length > 0) {
      const key: DictKey = code === "session_selected_head_behind" ? "recovery.noticeSelectedHeadBehind" : "recovery.noticeMaterializationLag";
      return t(key, params);
    }
  }
  // 任务 1011: the self-heal notices carry their readings the same way.
  if (code === "session_selfhealed") {
    const params = detailParams(detail);
    if (Object.keys(params).length > 0) {
      return t("recovery.noticeSelfHealed", params);
    }
  }
  // tl2449: the diverged-fork disclosure speaks from the user's seat with the
  // history range (R0/R2): when the current version holds fewer messages than
  // the displaced disk transcript the missing pre-fork history must be said
  // outright; otherwise report the counts without a completeness claim (A3
  // two-way copy). No readings → the legacy noticeSavedCopy face below.
  if (code === "session_recovery_forked") {
    const readings = divergedForkNoticeReadings(detail);
    if (readings) {
      return readings.snapshotMessages < readings.diskMessages
        ? t("recovery.noticeForkedMissingHistory", readings)
        : t("recovery.noticeForkedDiverged", readings);
    }
  }
  if (code === "session_compact_fail_streak") {
    const params = detailParams(detail);
    if (Object.keys(params).length > 0) {
      return t("recovery.noticeCompactFailStreak", params);
    }
  }
  // tl1669: the three-strike circuit breaker — automatic compaction is paused
  // for this generation while the turn keeps running on the current context.
  if (code === "compaction_breaker") {
    const params = detailParams(detail);
    if (Object.keys(params).length > 0) {
      return t("recovery.noticeCompactionBreaker", params);
    }
  }
  // tl1931 档③: host tool watchdog abandonment carries tool & timeout in Detail.
  if (code === "tool_watchdog_timeout") {
    const params = detailParams(detail);
    if (params.tool && params.timeout) {
      return t("notice.toolWatchdogTimeout", { tool: params.tool, timeout: params.timeout });
    }
  }
  // tl1931 档②: stop escalation timeout notice (L1→L2 grace / L2→L3 force).
  if (code === "stop_escalated") {
    const params = detailParams(detail);
    return t(params.level === "force" ? "notice.stopEscalatedForce" : "notice.stopEscalatedGrace");
  }
  const streamReasonKey = code ? streamInterruptReasonCodeKeys[code] : undefined;
  if (streamReasonKey) {
    return t("notice.streamInterruptReason", { reason: t(streamReasonKey) });
  }
  const goalKey = code ? goalNoticeKeys[code] : undefined;
  if (goalKey) {
    return t(goalKey, { cause: goalCauseLabel(detailParams(detail).cause) });
  }
  const key = code ? noticeCodeKeys[code] : undefined;
  return key ? t(key) : localizedBackendNoticeText(text);
}

// tl2443: write-authority heal 互斥（红绿双横幅同刻矛盾收敛）。stale 拒绝的红
// 横幅（session_write_authority_stale）由 control 层 admission gate 在 heal 判定
// **前**同步 emit（internal/control/session_write_authority.go submitCommandOrTurn
// 与 admission_guard.go admitGuardedTurn 两点）——它是「未遂断言」：desktop
// heal+retry（tl1342 submit 面 / tl1296 inbox 面）随后恢复写权并实际受理时，绿
// 横幅（write_authority_auto_recovered，Go 侧在验证受理事实后才 emit：
// binds_turn.go retryStarted 才发 / delivery 验证后才发）与红同刻并存互相矛盾
// （20261223 现场：消息 16 秒前已落盘受理，红横幅仍宣称「未被受理」，用户若信
// 其重发=重复受理）。属失败模式②「门/判据耦合不稳定状态」：横幅判据=瞬时锁
// 状态，非受理事实。
//
// 收敛原则「横幅=事实或撤回」：绿是 heal 成功+受理事实的权威信号，到达即撤回
// 其之前最近一条未撤回的红；heal 失败时 Go 两处 declined 均不 emit 绿
// （turn_write_authority_retry_test.go / inbox_write_authority_retry_test.go 对偶
// 锁定），红留存=「未被受理」事实。撤回形态=从视图 items 移除该条（绿文案已
// 完整承载「已恢复、消息在跑、不丢失」）；落盘事件流不动（append-only），live
// 与水合两通路共用本函数保证视图一致。多红连发+一绿（用户连发多条被拒、一次
// heal 只重试队首）时每个绿只撤最近一个红——更早的红对应消息确实未受理，保留。
export function retractStaleWriteAuthorityForRecovery(items: Item[], code?: string): Item[] {
  if (code !== "write_authority_auto_recovered") return items;
  let sawOwnGreen = false;
  for (let i = items.length - 1; i >= 0; i -= 1) {
    const item = items[i];
    if (item.kind === "notice" && item.code === "write_authority_auto_recovered") {
      // 尾部第一条绿是本次到达的绿本体（跳过）；再往前遇到绿=上一个 heal 对的
      // 右端点——本绿的配对红只可能在其右侧（更早的红要么已被上一条绿撤走、
      // 要么对应确实未受理的更早拒绝——不得越界错撤）。
      if (sawOwnGreen) return items;
      sawOwnGreen = true;
      continue;
    }
    if (item.kind === "notice" && item.code === "session_write_authority_stale") {
      return [...items.slice(0, i), ...items.slice(i + 1)];
    }
  }
  return items;
}

// tl2443: 批量成对互斥——同一序列上与 retractStaleWriteAuthorityForRecovery 逐条
// 送达语义等价（贪心最近匹配，从右往左；内层遇另一条绿即停，配对严格局部）。
// 供整段投影合成（transcriptStore.rebuildProjection 等 record store 重投影）一
// 次性收敛用；live 逐条通路用上面的单步版，两条通路读数一致。
export function retractSupersededStaleWriteAuthorityNotices(items: Item[]): Item[] {
  const removed = new Set<number>();
  for (let i = items.length - 1; i >= 0; i -= 1) {
    const item = items[i];
    if (item.kind !== "notice" || item.code !== "write_authority_auto_recovered" || removed.has(i)) continue;
    for (let j = i - 1; j >= 0; j -= 1) {
      if (removed.has(j)) continue;
      const candidate = items[j];
      if (candidate.kind !== "notice") continue;
      if (candidate.code === "session_write_authority_stale") {
        removed.add(j);
        break;
      }
      // 已配对的绿是上一个 heal 对的右端点——本绿的红配对只能在其左侧。
      if (candidate.code === "write_authority_auto_recovered") break;
    }
  }
  if (removed.size === 0) return items;
  return items.filter((_, index) => !removed.has(index));
}

// detailParams parses the key=value reading list the backend puts in a
// notice's Detail field (任务 1010). Each key is also registered in camelCase
// so both placeholder styles interpolate: the 1010 copy reads
// {selectedMessages} while the backend Detail says selected_messages — the
// un-bridged mismatch left the raw {placeholder} on screen (the pinned
// heads-notices test caught it during 1011).
function detailParams(detail?: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const m of (detail ?? "").matchAll(/([a-zA-Z_]+)=(\S+)/g)) {
    const key = m[1];
    out[key] = m[2];
    const camel = key.replace(/_([a-z])/g, (_, c: string) => c.toUpperCase());
    if (camel !== key) out[camel] = m[2];
  }
  return out;
}

const deliveryRequirementKeys: Record<string, DictKey> = {
  project_check: "notice.deliveryRequirementProjectCheck",
  todo: "notice.deliveryRequirementTodo",
  criteria: "notice.deliveryRequirementCriteria",
  verification: "notice.deliveryRequirementVerification",
  review: "notice.deliveryRequirementReview",
  signoff: "notice.deliveryRequirementSignoff",
  action: "notice.deliveryRequirementAction",
  mutation: "notice.deliveryRequirementMutation",
  task: "notice.deliveryRequirementTask",
  capability: "notice.deliveryRequirementCapability",
};

export function readinessMissingIds(readiness: WireFinalReadiness | undefined): string[] {
  return asArray(readiness?.missing).map((id) => String(id));
}

export function deliveryReadinessDetail(readiness: WireFinalReadiness | undefined, fallback = ""): string {
  const labels = asArray(readiness?.missing)
    .map((id) => deliveryRequirementKeys[id])
    .filter((key): key is DictKey => Boolean(key))
    .map((key) => t(key));
  return labels.length === 0
    ? fallback
    : t("notice.deliveryIncompleteMissing", { items: labels.join(t("notice.deliveryRequirementSeparator")) });
}

function localizedSessionAction(action: string): string {
  switch (action.trim()) {
    case "changing model": return t("status.actionChangingModel");
    case "changing effort": return t("status.actionChangingEffort");
    case "rebuilding settings": return t("status.actionRebuildingSettings");
    case "switching sessions": return t("status.actionSwitchingSessions");
    case "switching tabs": return t("status.actionSwitchingTabs");
    case "autosave": return t("status.actionAutosave");
    default: return action.trim() || t("status.actionCurrentSession");
  }
}

function backendNoticeKey(msg: string): DictKey | "" {
  switch (msg) {
    case "Task status needs one more check; asking the assistant to finish or explain what is blocking it.": return "notice.finalReadiness";
    case "No visible answer was produced; asking the assistant to respond again.": return "notice.emptyFinal";
    case "The assistant answered before taking action; asking it to use the required tools.": return "notice.executorHandoff";
    case "Tool round limit reached; asking the assistant to summarize progress.": return "notice.toolBudget";
    case "The assistant is stuck retrying a blocked action; asking it to change approach.": return "notice.loopGuard";
    case "Context is getting large; preserving cache until cleanup is needed.": return "notice.contextLarge";
    case "Context cleanup skipped for now.": return "notice.contextCleanupSkipped";
    case "Automatic context cleanup paused because the context window is too small.": return "notice.contextCleanupPaused";
    case "Context was compacted without a generated summary.": return "notice.compactionNoSummary";
    case "Goal is not ready to complete yet; continuing the remaining work.": return "notice.goalNotReady";
    case "Goal still has unfinished task state; continuing the remaining work.": return "notice.goalUnfinished";
    case "Job artifact migration failed.": return "notice.jobArtifactMigrationFailed";
    case "Background job teardown timed out.": return "notice.jobTeardownTimeout";
    case "Some plan-mode tool settings were ignored.": return "notice.planModeToolSettingsIgnored";
    case "Some plan-mode command settings were ignored.": return "notice.planModeCommandSettingsIgnored";
    case "Config migration did not complete.": return "notice.configMigrationIncomplete";
    case "Selected model is missing its API key.": return "notice.modelMissingApiKey";
    case "An MCP server failed to start.": return "notice.mcpServerFailed";
    case "Some MCP servers failed to start; run /mcp for details.": return "notice.mcpServersFailed";
    case "Guardian was disabled because its model was not found.": return "notice.guardianModelMissing";
    case "Guardian was disabled because it could not start.": return "notice.guardianStartFailed";
    default: return "";
  }
}

export function localizedBackendNoticeText(text: string): string {
  const msg = text.trim();
  // tl1317 P3: the backend replaces Go-internal error texts with this filler
  // before a notice is emitted; localize it instead of interpolating English
  // filler into the autosave template.
  const internalFiller = "internal serialization error (details in logs)";
  const autosave = /^Session autosave failed: (.+)$/s.exec(msg);
  if (autosave) {
    if (autosave[1] === internalFiller) return t("notice.snapshotInternalError");
    return t("status.sessionAutosaveFailed", { err: autosave[1] });
  }
  const saveBefore = /^Session save failed before (.+?): (.+)$/s.exec(msg);
  if (saveBefore) {
    if (saveBefore[2] === internalFiller) return t("status.sessionSaveFailedBefore", { action: localizedSessionAction(saveBefore[1]), err: t("notice.snapshotInternalError") });
    return t("status.sessionSaveFailedBefore", { action: localizedSessionAction(saveBefore[1]), err: saveBefore[2] });
  }
  const modelFallback = /^model (.+) is no longer available; switched to (.+)$/s.exec(msg);
  if (modelFallback) return t("status.modelFallbackSwitched", { model: modelFallback[1], fallback: modelFallback[2] });
  const backgroundJob = /^background (.+) failed: needs attention$/s.exec(msg);
  if (backgroundJob) return t("notice.backgroundJobFailed", { kind: backgroundJob[1] });
  const canonical = backendNoticeKey(msg);
  if (canonical) return t(canonical);
  if (/^session changed on disk; unsaved local transcript was saved as a conflict copy$/i.test(msg) || /^session changed on disk; unsaved local transcript was saved as recovery branch\b/i.test(msg)) return t("recovery.noticeSavedCopy");
  if (/^repeated save conflicts were detected; saved the current conflict copy in place$/i.test(msg) || /^repeated save conflicts were detected; saved the current conflict copy in an isolated recovery branch$/i.test(msg) || /^session conflicts kept recurring; kept the transcript on the current recovery branch$/i.test(msg)) return t("recovery.noticeKeptCurrent");
  if (/^session changed on disk; adopted the newer transcript \(local changes already covered\)$/i.test(msg)) return t("recovery.noticeAdoptedCovered");
  if (/^session changed on disk; adopted the newer transcript$/i.test(msg)) return t("recovery.noticeAdopted");
  return msg;
}

function recoveryNoticeDedupeKey(text: string, code?: string, detail?: string): string {
  switch (code) {
    case "session_recovery_forked":
      // tl2449: a diverged fork with backend readings is the explicit fork
      // disclosure (R1: the user-visible banner + archive) — never quiet.
      // The 20261223 field shape proved "the version UI carries the state"
      // false: the user kept chatting on a history-less version unnoticed.
      if (divergedForkNoticeReadings(detail)) return "";
      return "recovery:saved-copy";
    case "session_shutdown_recovery_forked": return "recovery:saved-copy";
    case "session_recovery_depth_cap": return "recovery:kept-current";
    case "session_recovery_adopted_covered": return "recovery:adopted-covered";
    case "session_recovery_adopted": return "recovery:adopted";
    // tl1964 有意不把 session_recovery_promotion_stalled 注册进本表：进表的
    // recovery 家族会整条从转录面板剔除（quietTranscriptNoticeKey 语义），
    // 其状态另有版本 UI 承载；滞留告警没有版本 UI 面，必须在对话流里可见
    // （验收③）。去重由后端冷却节律保证（每冷却周期至多一条）。tl2449 对
    // session_recovery_forked 同理收紧：带读数的 diverged 分叉必须在对话流
    // 可见（上方 case 返回 ""），仅无读数的旧形态保持剔除。
  }
  const msg = text.trim();
  if (/^session changed on disk; unsaved local transcript was saved as a conflict copy$/i.test(msg) || /^session changed on disk; unsaved local transcript was saved as recovery branch\b/i.test(msg) || msg === t("recovery.noticeSavedCopy")) return "recovery:saved-copy";
  if (/^repeated save conflicts were detected; saved the current conflict copy in place$/i.test(msg) || /^repeated save conflicts were detected; saved the current conflict copy in an isolated recovery branch$/i.test(msg) || /^session conflicts kept recurring; kept the transcript on the current recovery branch$/i.test(msg) || msg === t("recovery.noticeKeptCurrent")) return "recovery:kept-current";
  if (/^session changed on disk; adopted the newer transcript \(local changes already covered\)$/i.test(msg) || msg === t("recovery.noticeAdoptedCovered")) return "recovery:adopted-covered";
  if (/^session changed on disk; adopted the newer transcript$/i.test(msg) || msg === t("recovery.noticeAdopted")) return "recovery:adopted";
  return "";
}

export function quietTranscriptNoticeKey(text: string, code?: string, detail?: string): string {
  const recovery = recoveryNoticeDedupeKey(text, code, detail);
  if (recovery) return recovery;
  const msg = text.trim();
  if (/^guardian enabled · model=.+$/i.test(msg)) return "startup:guardian-enabled";
  if (/^\d+ MCP server\(s\) failed to start: .+ \u2014 run \/mcp for details$/i.test(msg)) return "startup:mcp-failures";
  const directMCPFailure = /^mcp\s+([A-Za-z0-9._-]+):\s+.+$/i.exec(msg);
  if (directMCPFailure && !["add", "auth", "config", "connect", "import", "mode", "remove"].includes(directMCPFailure[1].toLowerCase())) return "startup:mcp-failure";
  if (/^plugin ".+" has been slow \d+ startups in a row \(last \d+ms, budget \d+ms\); demoting to background startup this session$/i.test(msg)) return "startup:plugin-demote";
  if (/^.+ applied: session refreshed after the lease was released$/i.test(msg)) return "settings:deferred-refresh-applied";
  return "";
}
// Windowed history and live read pauses share presentation without growing
// the transcript record store's unrelated paging and cache responsibilities.
export function historyNoticeItems(m: HistoryMessage, id: string): Item[] {
  if (m.code === "incomplete_read") return [readPauseItem(m.readPause, id)];
  // tl2498: ask question/answer rows carry their structured payload; the
  // question and final answer each rebuild their own row, paired by askId.
  if (m.askRecord) return [{ kind: "notice", id, level: "info", text: m.content, code: m.code, askRecord: m.askRecord, ...(m.createdAt ? { createdAt: m.createdAt } : {}) }];
  if (m.content.trim() === "" && !m.decisionReceipt) return [];
  if (quietTranscriptNoticeKey(m.content, m.code, m.detail?.trim())) return [];
  const text = localizedNoticeText(m.content, m.code, m.detail?.trim());
  if (quietTranscriptNoticeKey(text, m.code, m.detail?.trim())) return [];
  const detail = m.detail?.trim();
  const inlineAction = inlineActionForCode(m.code);
  // 任务998：notice 行补时间。tl2146 r2 返修（用户 20261211 报障：历史告警卡
  // 时间全=加载时刻）：「未带时间的历史行统一打重建时刻」这条兜底用渲染时刻
  // 冒充事件时刻——重载/切 tab 后历史卡时间全部漂成「刚才」，正是 tl2146
  // 要修的病。改为与 live 通道 appendNoticeItem 同款形态：后端带 createdAt
  // （steer 行等）保留原始时间；缺字段的历史行降级不显示（CardTime 对
  // undefined 返回 null），绝不用当前时刻冒充历史时刻。Go 侧
  // history_notice_rows / history_row_convert 随件把有真实时刻的行
  // （host guidance / decision receipt / interrupted turn）透传上来。
  return [{ kind: "notice", id, level: m.level === "warn" ? "warn" : "info", text,
    ...(detail ? { detail } : {}), ...(m.decisionReceipt ? { decisionReceipt: m.decisionReceipt } : {}),
    ...(inlineAction ? { action: inlineAction } : {}), ...(m.createdAt ? { createdAt: m.createdAt } : {}),
    // tl2256 R4 (B2)：steer 水合行透传源消息 durable id 与明确的 steer 类型
    // （SteerRows Code="steer"）——通知转换与重放都保留身份；宿主引导/未应用
    // 通知等不带此 id（无 MessageID），code 透传只认 steer 标记，其余 notice
    // 种保持现状逐字节一致。
    ...(m.messageId ? { messageId: m.messageId } : {}), ...(m.code === "steer" ? { code: m.code } : {}) }];
}
