import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import type { CheckpointMeta, WireCompletionSummary } from "../lib/types";
import type { CompactionItem, ToolItem, TranscriptRow } from "../lib/transcriptRows";
import { assistantAnswerOnly } from "../lib/transcriptLiveTurn";
import { questionAnchorId } from "../lib/transcriptGrouping";
import { reportFrontendLog } from "../lib/frontendLog";
import { isSteerNoticeText } from "../lib/useController";
import { useT, type Translator } from "../lib/i18n";
import { parseRefSummary, type RefBubbleCard } from "../lib/refSummary";
import { parseSubmitHeadRefBlock, describeSubmitHeadRefLine, type RefHeadLineInfo } from "../lib/submitHeadRefBlock";

// tl2413（批 B）A25：重开识别卡。提交稿头部=连续合法编号行（R2 规则全量在
// parseSubmitHeadRefBlock：三语模板、唯一正整数、空行停、8KiB 预算）+ 显示稿
// 互证（伪头/同文异源不画）。附带对话卡重开态不可证（转录条数不在提交稿头部
// 结构里可靠恢复）——不虚构附带结果，历史只还原编号卡。识别结果是只读对照：
// 不修改显示稿、不参与编辑重发的改写依据（R2）。
function reopenCardSubtitle(info: RefHeadLineInfo, t: Translator): string {
  if (info.kind === "session") {
    const id = info.contactId || info.topicId || "";
    return t("msg.refCardSessionSubtitle", { id });
  }
  if (info.kind === "topicGroup") {
    return info.projectName ? t("msg.refCardTopicGroupSubtitle", { project: info.projectName }) : t("msg.refCardTopicGroupNoProjectSubtitle");
  }
  if (info.kind === "project") {
    return info.projectRoot ? t("msg.refCardProjectSubtitle", { path: info.projectRoot }) : t("msg.refCardProjectNoRootSubtitle");
  }
  return t("msg.refCardProjectGroupSubtitle");
}

function detectReopenRefCards(
  submitText: string | undefined,
  displayText: string,
  t: Translator,
): RefBubbleCard[] {
  if (!submitText || !submitText.trim()) return [];
  const head = parseSubmitHeadRefBlock(submitText, { displayText });
  if (!head) return [];
  const cards: RefBubbleCard[] = [];
  for (const line of head.lines) {
    const info = describeSubmitHeadRefLine(line);
    if (!info || info.slot === undefined) continue;
    cards.push({
      slot: info.slot,
      kind: info.kind,
      title: info.title,
      subtitle: reopenCardSubtitle(info, t),
      copyValue: info.contactId || info.projectRoot || undefined,
    });
  }
  return cards;
}
import { TurnActions, UserMessage } from "./Message";
import { ProcessFoldHeader } from "./ProcessFoldHeader";
import { InlineAssistantReasoning } from "./InlineAssistantReasoning";
import { ToolCard } from "./ToolCard";
import { ReadOnlyBatch } from "./ReadOnlyBatch";
import { ToolGroup } from "./ToolGroup";
import { CompactionCard, DateSeparatorCard, HostProtocolNoticeCard, NoticeCard, PhaseCard, SteerCard } from "./TranscriptCards";
import { isHostProtocolNoticeText } from "../lib/hostProtocolNotice";
import { ExtensionCard } from "./ExtensionCard";
import { LiveAssistantMessage } from "./LiveAssistantMessage";

type OpenTurnAction = { turn: number; menu: "summary" | "rewind" | "fork" };

export function useTranscriptRowRenderer({
  tabId,
  checkpoints,
  subcallsByParent,
  running,
  actionPending,
  rewindDisabled,
  turnStartAt,
  lastTurn,
  onFoldToggle,
  onFoldRefClick,
  onReasoningManualOpen,
  reasoningFoldIntent,
  onReasoningFoldIntent,
  onPrompt,
  onDeliveryContinue,
  onAcceptDelivery,
  onOpenChanges,
  onConsolidateRecovery,
  onOpenVerification,
  onViewVersions,
  onEditPrompt,
  onResendPrompt,
  onSendVisibleOnly,
  onRewind,
}: {
  tabId?: string;
  checkpoints: readonly CheckpointMeta[];
  subcallsByParent: ReadonlyMap<string, ToolItem[]>;
  running: boolean;
  actionPending: boolean;
  rewindDisabled: boolean;
  turnStartAt?: number;
  lastTurn: number | undefined;
  onFoldToggle: (segmentKey: string, open: boolean) => void;
  /** tl2023: 折叠地图最小形态——回执卡 #n 点击滚动到本折原文段（Transcript
   * 层实现段区间解析+内核跳转；缺省 = 卡上 #n 保持纯文本）。 */
  onFoldRefClick?: (item: CompactionItem) => void;
  onReasoningManualOpen: (segmentKey: string) => void;
  /** 任务 765: persisted user fold intent for one reasoning panel (undefined =
   * the user never touched it; tier semantics decide). */
  reasoningFoldIntent: (itemId: string) => boolean | undefined;
  onReasoningFoldIntent: (itemId: string, open: boolean) => void;
  onPrompt: (text: string) => void;
  onDeliveryContinue?: () => void;
  onAcceptDelivery?: () => void;
  onOpenChanges?: (summary?: WireCompletionSummary) => void;
  onConsolidateRecovery?: () => void;
  onOpenVerification?: (summary: WireCompletionSummary) => void;
  /** Task 658: the concurrent-writer notice's inline route into the version dialog. */
  onViewVersions?: () => void;
  onEditPrompt?: (turn: number, displayText: string, submitText?: string) => boolean | void | Promise<boolean | void>;
  /** 任务461-P3: one-click resend for a failed submission (same channel as onEditPrompt). */
  onResendPrompt?: (turn: number, displayText: string, submitText?: string) => boolean | void | Promise<boolean | void>;
  /** tl2413（批 B）R3/A26：编辑重发 replay 退化时「以新消息仅发送可见正文」
   * （不带隐藏上下文、不回退历史）。 */
  onSendVisibleOnly?: (displayText: string, submitText: string) => boolean | void | Promise<boolean | void>;
  onRewind?: (turn: number, scope: string) => void;
}): (row: TranscriptRow) => ReactNode {
  const t = useT();
  const [openAction, setOpenAction] = useState<OpenTurnAction | null>(null);
  const checkpointsByTurn = useMemo(() => new Map(checkpoints.map((checkpoint) => [checkpoint.turn, checkpoint])), [checkpoints]);
  // tl1590（turn_actions_diag · checkpoint-query）：turn-actions 行的 checkpoint
  // 查询观测（第一步日志增强，零行为变更）。row.turn 来自 tl1571 权威编号域
  // （questionTurnsById 的 checkpointTurn 优先），此处 hit/miss + map size 即可
  // 与后端 checkpoint 列表对账（断连期收尾回合无 checkpoint ⇒ 恒 miss 的现场
  // 就是这里）。按 turn 去重、只报 hit 态翻转：checkpoints 数组每次重建都换
  // map 身份，但本行 hit 态不变则静默（mapSize 只进 payload 不进签名，避免
  // 每次 settle 把所有已挂载 actions 行重报一遍）。ref 存活于 hook 实例，跨
  // useCallback 重建不丢。走 reportFrontendLog（任务 510/587 同款三落点）。
  const checkpointQueryDiag = useRef<Map<number | undefined, string>>(new Map());
  useEffect(() => {
    if (!openAction) return;
    const close = (event: MouseEvent) => {
      const target = event.target instanceof Element ? event.target : null;
      if (!target?.closest(".turn-actions")) setOpenAction(null);
    };
    document.addEventListener("mousedown", close);
    return () => document.removeEventListener("mousedown", close);
  }, [openAction]);

  return useCallback((row: TranscriptRow): ReactNode => {
    switch (row.kind) {
      case "older-history": return null;
      // tl2272: day-boundary strip (今天/昨天/YYYY-MM-DD) — derived chrome row.
      case "date-separator": return <DateSeparatorCard dayKey={row.dayKey} atMs={row.atMs} />;
      case "user": {
        const checkpoint = row.turn == null ? undefined : checkpointsByTurn.get(row.turn);
        // tl2413（批 B）R2/A24/A25：气泡内引用卡。
        //   即时卡：行上 refSummary（发送现场一次产出，随 tl2256 R4 身份链迁移）。
        //   重开识别：仅对**完整**本地用户消息（有提交稿）从提交稿开头解析连续
        //   合法编号行——互证原显示稿（伪头不画）、8KiB 预算、转录块边界不猜；
        //   证据不足一律 null（宁少画、不删字、不改写）。回显行（无 submitText）
        //   与历史同文歧义行天然落入 null。解析是纯同步、无桥调用（不取全文、
        //   不查通讯录、不调 PreviewSession）。
        const refCards = row.item.refSummary
          ? parseRefSummary(row.item.refSummary)
          : detectReopenRefCards(row.item.submitText, row.item.text, t);
        return <UserMessage
          id={row.item.id} text={row.item.text} submitText={row.item.submitText}
          failed={row.item.failed} createdAt={row.item.createdAt} turn={row.turn}
          anchorId={questionAnchorId(row.item.id)} onEdit={onEditPrompt}
          onResend={onResendPrompt}
          onSendVisibleOnly={onSendVisibleOnly}
          refCards={refCards}
          // tl1611: a steer's next-turn materialization carries the ↪ mark on
          // the entity row (pairing stamped in the reducer's user_input case).
          steerMark={row.item.steerProvenance === true}
          editDisabled={rewindDisabled || !checkpoint?.canConversation}
          // tl2151: 结构化 segments stamp 随行透传（无值=undefined，降级路径）。
          mergedSegments={row.item.mergedSegments}
        />;
      }
      case "process-header": return <ProcessFoldHeader
        segment={row.segment} open={row.open}
        onToggle={() => onFoldToggle(row.segment.key, row.open)}
        turnStartAt={row.segment.turnActive ? turnStartAt : undefined}
      />;
      case "reasoning": return <div className="turn-collapse__body"><InlineAssistantReasoning
        item={row.item} autoFollowActive={row.autoFollowActive}
        explicitFold={reasoningFoldIntent(row.item.id)}
        onExplicitFoldChange={(open) => onReasoningFoldIntent(row.item.id, open)}
        onManualOpen={() => onReasoningManualOpen(row.segmentKey)}
      /></div>;
      case "tool": {
        return <div className="turn-collapse__body"><ToolCard item={row.item} subcalls={subcallsByParent.get(row.item.id)} tabId={tabId} /></div>;
      }
      case "tool-batch": return <div className="turn-collapse__body"><ReadOnlyBatch items={[...row.items]} subcalls={subcallsByParent} tabId={tabId} /></div>;
      case "tool-group": return <div className="turn-collapse__body"><ToolGroup kind={row.groupKind} items={[...row.items]} subcalls={subcallsByParent} tabId={tabId} /></div>;
      case "phase": return <div className="turn-collapse__body"><PhaseCard id={row.item.id} text={row.item.text} /></div>;
      // tl1350: host 协议/引导消息（session-context/压缩提醒/reasoning-language/
      // nudge 等英文长段）折叠为一行紧凑条，不再全宽铺开。work-process fold 内
      // 同口径。
      case "process-notice": return <div className="turn-collapse__body">{isHostProtocolNoticeText(row.item.text) ? <HostProtocolNoticeCard item={row.item} /> : <NoticeCard item={row.item} />}</div>;
      case "compaction": return <div className="turn-collapse__body"><CompactionCard item={row.item} onFoldRefClick={onFoldRefClick} segmentActive={row.segmentActive} /></div>;
      case "answer": return <LiveAssistantMessage
        item={assistantAnswerOnly(row.item)}
        explicitFold={reasoningFoldIntent(row.item.id)}
        onExplicitFoldChange={(open) => onReasoningFoldIntent(row.item.id, open)}
      />;
      case "notice": {
        // tl1350: host 协议/引导消息优先折叠——hostGuidanceRows 产物带 "↪ " 前缀，
        // 会落进下方 steer 卡分支全宽铺开；协议分类先于 steer 形态判定（真实用户
        // steer 不含 host 锚点，不受影响）。
        if (isHostProtocolNoticeText(row.item.text)) return <HostProtocolNoticeCard item={row.item} />;
        // 任务723: a steer bubble whose inboxItemId materialized as a turn's
        // user row renders as the collapsed deferred placeholder.
        if (isSteerNoticeText(row.item.text)) return <SteerCard id={row.item.id} text={row.item.text} deferred={row.item.steerDeferred === true} createdAt={row.item.createdAt} />;
        const action = row.item.action === "continue_delivery"
          ? (onDeliveryContinue ?? (() => onPrompt(t("notice.deliveryIncompleteContinuePrompt"))))
          : row.item.action === "open_changes" && onOpenChanges ? () => onOpenChanges(row.item.completionSummary)
            // Task 372: the give-up notice's manual-continue cue — drop the
            // continuation prompt into the composer so the user drives the
            // next round by hand (same onPrompt shape as delivery continue).
            : row.item.action === "manual_continue" ? () => onPrompt(t("notice.retryExhaustedContinuePrompt"))
              // tl-1166: the C fallback notice's retry button — the prompt IS
              // the retry (no regenerate API); the model sees its synthesized
              // body and answers again in the visible channel.
              : row.item.action === "retry_reasoning_only" ? () => onPrompt(t("notice.reasoningOnlyRetryPrompt"))
                // Task 658: opens the same version dialog as the history
                // panel's View versions button, via the topic fixed entry.
                // tl2449: an explicit action wins — the diverged-fork notice
                // carries view_versions (switch-back entry), so the forked-code
                // consolidate fallback below only fires for action-less forked
                // notices (which stay quiet anyway; order kept for safety).
                : row.item.action === "view_versions" && onViewVersions ? onViewVersions
              : row.item.code === "session_recovery_forked" && onConsolidateRecovery ? () => onConsolidateRecovery()
                : undefined;
        return <NoticeCard
          item={row.item} actionDisabled={running && row.item.action !== "open_changes"} onAction={action}
          onOpenVerification={row.item.variant === "completion" ? onOpenVerification : undefined}
          onAccept={row.item.action === "continue_delivery" ? onAcceptDelivery : undefined}
          onUndoCode={row.item.variant === "completion" && onRewind ? (turn) => onRewind(turn, "code") : undefined}
        />;
      }
      case "extension": return <ExtensionCard item={row.item} tabId={tabId} />;
      case "turn-actions": {
        // tl1590-P2：行挂载不再要求 turn 非空——turn=null 的「只剩复制」行
        // 拿不到 checkpoint（无 rewind 目标，tl1571 fail-closed 的诚实形态）。
        // 菜单状态只对有权威 turn 的行有意义（canAct=false 的行没有菜单钮）。
        const openMenu = row.turn != null && openAction?.turn === row.turn ? openAction.menu : null;
        const checkpoint = row.turn == null ? undefined : checkpointsByTurn.get(row.turn);
        const querySig = checkpoint ? (checkpoint.canConversation ? "hit-cp" : "hit-partial") : "miss";
        if (checkpointQueryDiag.current.get(row.turn) !== querySig) {
          checkpointQueryDiag.current.set(row.turn, querySig);
          reportFrontendLog("turn_actions_diag", "checkpoint-query",
            `row=${row.key} turn=${row.turn ?? "null"} hit=${checkpoint ? 1 : 0} canConversation=${checkpoint?.canConversation ? 1 : 0} mapSize=${checkpointsByTurn.size}`);
        }
        return <TurnActions
          text={row.text} turn={row.turn} openMenu={openMenu}
          // 任务 1155：该回合自己的工具/文件/检索统计（行构建时静态算出，
          // 与输入框状态行同库同口径）。任务 1137：同源回合尾部信息带
          // （文件明细 / token 快照 / 完成时刻）一并传入。
          tally={row.tally} tail={row.tail}
          onOpenMenu={(menu) => setOpenAction(menu && row.turn != null ? { turn: row.turn, menu } : null)}
          checkpoint={checkpoint} actionPending={actionPending}
          rewindDisabled={rewindDisabled}
          isLastTurn={row.turn === lastTurn}
          onRewind={(turn, scope) => { onRewind?.(turn, scope); setOpenAction(null); }}
        />;
      }
    }
  }, [
    actionPending, checkpointsByTurn, lastTurn,
    onAcceptDelivery, onDeliveryContinue, onEditPrompt, onFoldToggle, onOpenChanges, onReasoningFoldIntent, onResendPrompt,
    onOpenVerification, onPrompt, onReasoningManualOpen, onRewind, onViewVersions, openAction,
    reasoningFoldIntent, rewindDisabled, running, subcallsByParent, t, tabId, turnStartAt,
  ]);
}
