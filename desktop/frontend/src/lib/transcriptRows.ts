// Pure presentation rows grouped into stable semantic-turn blocks for
// windowing and logical anchoring.
//
// Fold semantics are hoisted out of the old per-instance TurnCollapse state
// into an explicit FoldMap keyed by segment: auto-open while running,
// auto-close on completion (unless the user toggled or the preference is
// "expanded"), and preference switches applying to folds already on screen.

import { isHostRecoveryGuidance } from "./hostRecoverySteer";
import { reportFrontendLog } from "./frontendLog";
import { stableStringHash } from "./stableStringHash";
import { computeDateSeparators, dateSeparatorRowKey, type DateSeparatorAnchor } from "./transcriptDateSeparators";
import { isBatchedReadOnlyTool, isSteerNoticeText, type ExtensionItem, type Item } from "./useController";
import { appendTurnActionCopyText } from "./turnActionCopy";
// 任务 1155：回合尾部统计复用输入框状态行的同一计数库（同库同口径，勿另算）。
import { turnTally, turnTailInfo, type TurnTailInfo, type TurnTally } from "./turnToolTally";
import { toolGroupKind, type ToolGroupKind } from "./toolGroupKind";
import type { SessionExperience } from "./sessionExperience";
import type { ProcessFoldPreference } from "./processFoldPreference";
import type { ResolvedReasoningDisplayMode } from "./reasoningDisplayPreference";
import type { TimelineBlock } from "./transcriptTimeline";
import {
  estimateTranscriptRowGeometry,
  resolveReasoningLayoutVariant,
  resolveToolCardDefaultOpen,
  type TranscriptGeometryEnvironment,
  type TranscriptRowLayoutVariant,
} from "./transcriptRowGeometry";

export type UserItem = Extract<Item, { kind: "user" }>;
export type AssistantItem = Extract<Item, { kind: "assistant" }>;
export type ToolItem = Extract<Item, { kind: "tool" }>;
export type NoticeItem = Extract<Item, { kind: "notice" }>;
export type PhaseItem = Extract<Item, { kind: "phase" }>;
export type CompactionItem = Extract<Item, { kind: "compaction" }>;

// The model only depends on PRESENCE of live text/reasoning (which rows exist
// and whether folds auto-open), never on the streaming content itself — the
// row components read the stream through LiveStreamContext. That keeps token
// updates out of the model rebuild path.

export interface TranscriptLiveFlags {
  id?: string;
  hasAnswerText: boolean;
  hasReasoning: boolean;
  reasoningComplete?: boolean;
}

export const NO_LIVE: TranscriptLiveFlags = { hasAnswerText: false, hasReasoning: false };

// ── Turn partitioning ─────────────────────────────────────────────────────────

export type TurnDisplayParts = {
  processItems: Item[];
  outsideItems: Array<NoticeItem | AssistantItem | ExtensionItem>;
};

function assistantHasVisibleAnswer(item: AssistantItem, live: TranscriptLiveFlags): boolean {
  if (item.text.trim() !== "") return true;
  return live.id === item.id && live.hasAnswerText;
}

// Splits a turn by channel, not by position: reasoning, tools, phases, info
// notices, and compaction cards are process material and fold; every assistant
// message with answer text is model output addressed to the user and stays
// outside the fold. Warnings must survive the fold auto-closing on completion,
// and steers are the user's own words — neither belongs to the model's work
// process.
//
// The turn is returned as ordered segments so the conversation keeps its real
// timeline: process that ran after an answer or steer opens a new segment
// (and thus a new fold) instead of being pulled ahead of it. Warn notices and
// delivery status cards stay visible but do not split the fold — a mid-turn
// warning is not a conversational boundary, and a delivery pause must keep its
// continue action reachable instead of collapsing with the process items.
export function partitionTurnItems(items: readonly Item[], live: TranscriptLiveFlags = NO_LIVE): TurnDisplayParts[] {
  const segments: TurnDisplayParts[] = [];
  let current: TurnDisplayParts = { processItems: [], outsideItems: [] };
  let currentHasConversation = false;
  const results: NoticeItem[] = [];
  const flushSegment = () => {
    if (current.processItems.length === 0 && current.outsideItems.length === 0) return;
    segments.push(current);
    current = { processItems: [], outsideItems: [] };
    currentHasConversation = false;
  };
  const pushProcess = (item: Item) => {
    if (currentHasConversation) flushSegment();
    current.processItems.push(item);
  };
  for (const item of items) {
    if (item.kind === "user") continue;
    if (item.kind === "notice") {
      if (item.variant === "completion") {
        results.push(item);
        continue;
      }
      if (isHostRecoveryGuidance(item.text)) {
        continue;
      }
      if (isSteerNoticeText(item.text)) {
        current.outsideItems.push(item);
        currentHasConversation = true;
      } else if (item.level === "warn" || item.variant === "delivery" || Boolean(item.action) || item.code === "search_sources_not_provided" || item.code === "incomplete_read") {
        current.outsideItems.push(item);
      } else {
        pushProcess(item);
      }
      continue;
    }
    if (item.kind === "extension") {
      // Extension cards carry their own actions and progress — keep them
      // visible like warnings instead of folding them into the process
      // collapse, but never treat them as a conversational boundary.
      current.outsideItems.push(item);
      continue;
    }
    if (item.kind !== "assistant") {
      // tl1701: a compaction card that FOLLOWS the turn's completion stats in
      // items is a post-turn anchor (tl1669 同步语义：压缩在回合结束后触发，
      // 统计块先挂、压缩后跑). The stats block must stay ABOVE the card it
      // postdates: flush the held completion notices into their own segment
      // here instead of hoisting them past the card to the turn tail — the
      // hoist rendered the running「正在压缩对话…」card above the stats
      // (20261119 现场：进度条插在本轮结果统计块上方). A card that PRECEDES
      // the stats in items (mid-turn pressure compaction) keeps the hoist —
      // the stats genuinely postdate that pass, chronology preserved both ways.
      if (item.kind === "compaction" && results.length > 0) {
        current.outsideItems.push(...results);
        results.length = 0;
        flushSegment();
      }
      pushProcess(item);
      continue;
    }
    const hasReasoning = Boolean(item.reasoning || (live.id === item.id && live.hasReasoning));
    // tl 1212: live 指针挂在流式 assistant 上而缓冲为空（恢复/重连/采样回滚
    // 清缓冲后、首 delta 前）时，该项此前被整体跳过——本段思考腿失去锚点，
    // 1160 家族的空窗现场（时长行照走而思考行消失）由此而来。保留为 process
    // 材料：displayItems 仍按 reasoning 非空过滤（正文渲染零变化），但
    // ProcessFoldHeader 能凭 processItems 识别「思考进行中暂无文本」，以纯
    // 标签腿保住动态行的存在性。缓冲有内容或正文已流时走下方既有路径。
    if (
      live.id === item.id
      && !hasReasoning
      && item.text.trim() === ""
      && !live.hasAnswerText
      && live.reasoningComplete !== true
    ) {
      pushProcess(item);
      continue;
    }
    if (assistantHasVisibleAnswer(item, live)) {
      if (hasReasoning) pushProcess(assistantReasoningOnly(item));
      current.outsideItems.push(item);
      currentHasConversation = true;
      continue;
    }
    if (hasReasoning) pushProcess(item);
  }
  // Display-side history attaches metadata to the user turn. Its result stays
  // after that turn's answer in both full and windowed presentation.
  current.outsideItems.push(...results);
  flushSegment();
  return segments;
}

function assistantReasoningOnly(item: AssistantItem): AssistantItem {
  const reasoning = { ...item, text: "" };
  itemMeasurementVersionOverrides.set(reasoning, itemMeasurementVersion(item));
  return reasoning;
}

export function turnWorkDurationMs(items: readonly Item[]): number {
  const persisted = items.reduce((ms, it) => {
    if (it.kind !== "assistant") return ms;
    return Math.max(ms, it.workDurationMs ?? 0);
  }, 0);
  if (persisted > 0) return persisted;
  return items.reduce((ms, it) => {
    if (it.kind === "tool") return ms + (it.durationMs ?? 0);
    if (it.kind === "assistant") return ms + (it.reasoningDurationMs ?? 0);
    return ms;
  }, 0);
}

// ── Turn / segment models ─────────────────────────────────────────────────────

export interface SegmentModel {
  /** Stable fold key: the segment's first raw process item id. */
  key: string;
  processItems: Item[];
  outsideItems: TurnDisplayParts["outsideItems"];
  /** Items the fold body would render (parentId/todo/plan tools filtered out). */
  displayItems: Item[];
  /** Turn-level: the turn renders anything outside its folds. */
  hasOutsideContent: boolean;
  /** Disclosure ownership: every untouched segment stays open until its turn settles. */
  foldActive: boolean;
  hasRunningWork: boolean;
  durationMs: number;
  /** "full" carries the work-duration label; earlier segments only list counts. */
  labelStyle: "full" | "counts";
  turnActive: boolean;
}

export interface TurnModel {
  user: UserItem | undefined;
  /** Question-navigator turn number (undefined for the prelude). */
  turn: number | undefined;
  /** Running and the last turn — its final segment stays open and ticks. */
  isActive: boolean;
  turnItems: Item[];
  segments: SegmentModel[];
  /** Combined assistant answer text for the turn action row ("" → no row). */
  actionText: string;
}

export function turnStableIdentity(model: TurnModel): string {
  if (model.user) {
    const user = model.user;
    // A block's identity must survive streaming patches, prompt edits, history
    // renumbering, and checkpoint hydration. The backend user id is the
    // durable turn identity; every other field is mutable presentation data.
    return JSON.stringify(["user", user.id]);
  }
  const first = model.turnItems[0];
  return JSON.stringify(["prelude", first?.kind ?? "", first?.id ?? ""]);
}

// Keep only items the fold body will actually render — an expandable fold over
// nothing is worse than no fold. Assistant items reach the fold stripped to
// their reasoning (answer text renders outside), so reasoning presence is the
// only thing that keeps them.
function foldDisplayItems(items: readonly Item[], live: TranscriptLiveFlags, hideReasoning: boolean): Item[] {
  return items.filter((it) => {
    if (it.kind === "assistant") {
      if (hideReasoning) return false;
      return Boolean(it.reasoning || (live.id === it.id && live.hasReasoning));
    }
    if (it.kind === "phase") return true;
    if (it.kind === "notice") return true;
    if (it.kind === "compaction") return true;
    if (it.kind !== "tool") return false;
    if (it.parentId || it.name === "todo_write" || it.name === "exit_plan_mode") return false;
    return true;
  });
}

function segmentHasRunningWork(displayItems: readonly Item[], turnActive: boolean, live: TranscriptLiveFlags): boolean {
  const hasRunningProcess = displayItems.some((it) => {
    if (it.kind === "tool") return it.status === "running";
    if (it.kind !== "assistant") return false;
    if (live.id === it.id) return !live.reasoningComplete;
    return it.streaming && !it.reasoningComplete;
  });
  const hasLiveAssistant = displayItems.some((it) => it.kind === "assistant" && live.id === it.id);
  return turnActive || hasRunningProcess || hasLiveAssistant;
}

export function buildTurnModels(
  items: readonly Item[],
  live: TranscriptLiveFlags = NO_LIVE,
  running = false,
  hideReasoning = false,
): TurnModel[] {
  const turns: TurnModel[] = [];
  let currentUser: UserItem | undefined;
  let currentItems: Item[] = [];
  let turn = 0;
  const flush = () => {
    if (!currentUser && currentItems.length === 0) return;
    turns.push({
      user: currentUser,
      turn: currentUser ? turn++ : undefined,
      isActive: false,
      turnItems: currentItems,
      segments: [],
      actionText: "",
    });
    currentUser = undefined;
    currentItems = [];
  };
  for (const item of items) {
    if (item.kind === "user") {
      flush();
      currentUser = item;
    } else if (item.kind === "notice" && item.trajectoryOnly) {
      // tl1427：增强调用轨迹记录只属于轨迹台账（轨迹视图经 buildTrajectoryLedger
      // 消费同一 item）——聊天行投影在唯一的 items 入口跳过它，折叠分段、
      // 行构建、Ctrl+F 行模型搜索、复制载荷全都看不到它，「不进 transcript」
      // 的展示侧纪律由此单点成立。
      continue;
    } else {
      currentItems.push(item);
    }
  }
  flush();

  for (let index = 0; index < turns.length; index += 1) {
    const model = turns[index];
    model.isActive = running && index === turns.length - 1;
    const segments = partitionTurnItems(model.turnItems, live);
    const turnHasOutsideContent = segments.some((segment) => segment.outsideItems.length > 0);
    const turnIdentity = turnStableIdentity(model);
    model.segments = segments.map((segment, segmentIndex) => {
      const isLastSegment = segmentIndex === segments.length - 1;
      const displayItems = foldDisplayItems(segment.processItems, live, hideReasoning);
      const turnActive = model.isActive && isLastSegment;
      const hasRunningWork = segmentHasRunningWork(displayItems, turnActive, live);
      return {
        // Duplicate raw ids occur in imported/merged histories. Derive the
        // disambiguator from stable turn/item identity rather than occurrence
        // order, so prepending older history never renames an already mounted row.
        key: `${segment.processItems[0]?.id || "seg"}@${stableStringHash(
          JSON.stringify([
            turnIdentity,
            segmentIndex,
            segment.processItems[0]?.kind ?? "",
            segment.processItems[0]?.id ?? "",
          ]),
        )}`,
        processItems: segment.processItems,
        outsideItems: segment.outsideItems,
        displayItems,
        hasOutsideContent: turnHasOutsideContent,
        foldActive: model.isActive || hasRunningWork,
        hasRunningWork,
        durationMs: isLastSegment ? turnWorkDurationMs(model.turnItems) : 0,
        labelStyle: isLastSegment ? "full" : "counts",
        turnActive,
      } satisfies SegmentModel;
    });
    let actionText = "";
    for (const item of model.turnItems) {
      if (item.kind !== "assistant" || item.streaming || !item.text.trim()) continue;
      actionText = appendTurnActionCopyText(actionText, item.text);
    }
    // Task 630: a stream-interrupted turn often settles with NO assistant text
    // (the empty assistant item is dropped at finalize), which used to blank
    // the whole turn-actions copy entry exactly when the user needs it most.
    // Fall back to the turn's notices — the same text the strips show — so the
    // copy payload names what the turn actually produced. Turns with real
    // assistant output never pick this up: copy stays the final markdown text.
    // Task 648: the fallback must cover more than warn strips — info-level
    // system receipts (cross-session degradation, delivery pauses,
    // concurrent-writer cards, cancelled-turn hints) can be a turn's ONLY
    // content, and the warn-only filter left those turns with neither payload
    // nor checkpoint, so the whole action row vanished. Steers stay excluded
    // (the user's own words, copyable on their own card), and so do completion
    // cards and host-recovery guidance (not turn output; the latter is dropped
    // from display entirely, so copying it would surface invisible text).
    if (actionText.trim() === "") {
      for (const item of model.turnItems) {
        if (item.kind !== "notice" || !item.text.trim()) continue;
        if (isSteerNoticeText(item.text) || item.variant === "completion" || isHostRecoveryGuidance(item.text)) continue;
        const detail = item.detail?.trim();
        actionText = appendTurnActionCopyText(actionText, detail ? `${item.text.trim()}\n${detail}` : item.text.trim());
      }
    }
    model.actionText = actionText;
  }
  return turns;
}

// ── Fold state ────────────────────────────────────────────────────────────────

export interface FoldEntry {
  open: boolean;
  userOverridden: boolean;
  running: boolean;
  keepReasoningExpanded?: boolean;
}

export type FoldMap = ReadonlyMap<string, FoldEntry>;

export const EMPTY_FOLDS: FoldMap = new Map();

type ExperienceInput = SessionExperience | ProcessFoldPreference | ResolvedReasoningDisplayMode;

function normalizeExperience(value: ExperienceInput): SessionExperience {
  if (value === "deep" || value === "expanded") return "deep";
  // Task 111: concise is its own tier and must not fall back to "standard",
  // whose semantics are "live-expand while the turn runs".
  if (value === "concise") return "concise";
  return "standard";
}

export function defaultFoldOpen(
  segment: { hasOutsideContent: boolean; hasRunningWork: boolean; foldActive?: boolean; keepReasoningExpanded?: boolean },
  experience: ExperienceInput,
): boolean {
  const normalized = normalizeExperience(experience);
  if (normalized === "deep" || segment.keepReasoningExpanded === true) return true;
  // Task 269 A1 (R1 root): concise OUTRANKS the whole-turn exemption. The
  // exemption below was written for standard/deep and short-circuited the
  // concise collapse whenever the answer had not streamed yet
  // (hasOutsideContent is turn-level, false mid-run) — the fold froze open in
  // the exact window the user complained about. The header is never empty
  // (ProcessFoldHeader renders label + counts), so collapsing is safe.
  if (normalized === "concise") return false;
  // A fold with nothing outside it is the whole turn: keep it open so the turn
  // never renders as an empty header. Standard only — deep returned above,
  // concise returned above.
  if (!segment.hasOutsideContent) return true;
  return segment.foldActive === true || segment.hasRunningWork;
}

export interface FoldSegmentState {
  key: string;
  hasOutsideContent: boolean;
  hasRunningWork: boolean;
  keepReasoningExpanded: boolean;
}

export function foldSegmentStates(models: readonly TurnModel[], keepReasoningExpanded = false): FoldSegmentState[] {
  const out: FoldSegmentState[] = [];
  for (const model of models) {
    for (const segment of model.segments) {
      if (segment.displayItems.length === 0) continue;
      out.push({
        key: segment.key,
        hasOutsideContent: segment.hasOutsideContent,
        hasRunningWork: segment.foldActive,
        keepReasoningExpanded: keepReasoningExpanded && segment.displayItems.some((item) => item.kind === "assistant"),
      });
    }
  }
  return out;
}

/**
 * Advance the fold map to match the current segments. Mirrors the old
 * per-TurnCollapse effects: a fold auto-opens while its turn runs and
 * auto-closes on completion unless the user toggled it, it has nothing
 * outside, or the preference pins every fold open. A preference switch clears
 * per-fold overrides so the whole transcript lands in one consistent state.
 * Returns null when nothing changed (so callers can skip a re-render).
 *
 * 任务 857：collapseIntent（会话级「全部收起」意图，默认 false=原语义）激活时，
 * 两条自动展开路径被收起意图压住：
 *   ① 新 segment（FoldMap 无条目）不再走 defaultFoldOpen 的运行中展开，按意图
 *      收起且记 userOverridden=true——否则新回合/新过程段一出现就把「收起全部
 *      工作过程」顶回去（24.3 装机反馈的回归面）；
 *   ② fresh-run 分支（entry.running false→true，tab 切回/重挂载后运行中的
 *      segment 也走这里）不再清除用户 override。
 * 用户主动展开任一块头（Transcript 的 handleFoldToggle open=true）即解除意图。
 */
export function reconcileFoldEntries(
  prev: FoldMap,
  segments: readonly FoldSegmentState[],
  experience: ExperienceInput,
  preferenceChanged: boolean,
  collapseIntent = false,
): Map<string, FoldEntry> | null {
  const normalizedExperience = normalizeExperience(experience);
  let next: Map<string, FoldEntry> | null = null;
  const write = (key: string, entry: FoldEntry) => {
    if (!next) next = new Map(prev);
    next.set(key, entry);
  };
  const seen = new Set<string>();
  for (const segment of segments) {
    seen.add(segment.key);
    const entry = prev.get(segment.key);
    if (!entry) {
      write(segment.key, {
        open: collapseIntent ? false : defaultFoldOpen(segment, normalizedExperience),
        userOverridden: collapseIntent,
        running: segment.hasRunningWork,
        keepReasoningExpanded: segment.keepReasoningExpanded,
      });
      continue;
    }
    const reasoningPinChanged = Boolean(entry.keepReasoningExpanded) !== segment.keepReasoningExpanded;
    if (preferenceChanged || reasoningPinChanged) {
      const open = normalizedExperience === "deep" || segment.keepReasoningExpanded
        ? true
        : normalizedExperience === "concise"
          // Task 269 A1 (R1 root): switching to concise collapses EVERY fold —
          // the old `!hasOutsideContent` guard re-opened folds whose answer
          // had not streamed yet (turn-level field, false mid-run), freezing
          // the open state across the switch window.
          ? false
          : !segment.hasRunningWork && segment.hasOutsideContent
            ? false
            : entry.open;
      if (open !== entry.open || entry.userOverridden || entry.running !== segment.hasRunningWork || reasoningPinChanged) {
        write(segment.key, {
          open,
          userOverridden: false,
          running: segment.hasRunningWork,
          keepReasoningExpanded: segment.keepReasoningExpanded,
        });
      }
      continue;
    }
    if (segment.hasRunningWork) {
      // A fresh run clears the previous manual toggle; while running the fold
      // stays open unless the user closed it during THIS run. The concise tier
      // (task 111) inverts the default: the work process stays hidden until the
      // user opens it on purpose.
      // 任务 857：会话级收起意图激活时，fresh-run 不清除用户 override——
      // 「收起全部」的意愿跨运行周期保持，直到用户主动展开。
      const userOverridden = (entry.running || collapseIntent) ? entry.userOverridden : false;
      const open = userOverridden ? entry.open : normalizedExperience !== "concise";
      if (open !== entry.open || userOverridden !== entry.userOverridden || !entry.running) {
        write(segment.key, { open, userOverridden, running: true, keepReasoningExpanded: segment.keepReasoningExpanded });
      }
      continue;
    }
    if (entry.running) {
      const open = !entry.userOverridden && segment.hasOutsideContent && normalizedExperience !== "deep" && !segment.keepReasoningExpanded ? false : entry.open;
      write(segment.key, {
        open,
        userOverridden: entry.userOverridden,
        running: false,
        keepReasoningExpanded: segment.keepReasoningExpanded,
      });
    }
  }
  for (const key of prev.keys()) {
    if (!seen.has(key)) {
      if (!next) next = new Map(prev);
      next.delete(key);
    }
  }
  return next;
}

/** User clicked a fold header: flip it and mark the choice as deliberate. */
export function foldMapWithToggle(prev: FoldMap, key: string, currentlyOpen: boolean): Map<string, FoldEntry> {
  const next = new Map(prev);
  const entry = prev.get(key);
  next.set(key, {
    open: !currentlyOpen,
    userOverridden: true,
    running: entry?.running ?? false,
    keepReasoningExpanded: entry?.keepReasoningExpanded,
  });
  return next;
}

/** Preserve an inner reasoning expansion when the enclosing process fold settles. */
export function foldMapWithReasoningOpen(prev: FoldMap, key: string, running: boolean): Map<string, FoldEntry> {
  const next = new Map(prev);
  const entry = prev.get(key);
  next.set(key, {
    open: true,
    userOverridden: true,
    running: entry?.running ?? running,
    keepReasoningExpanded: entry?.keepReasoningExpanded,
  });
  return next;
}

/**
 * 任务 463：「收起/展开全部工作过程」按钮的方向依据——当前是否所有可折叠块
 * 都处于关闭态。折叠表中缺失的块按默认规则（defaultFoldOpen）计入，这样
 * 首帧（reconcile 前新块尚无条目）与手动混合态都不会误报全折叠。
 * 没有可折叠块时返回 false：无可展开之物，按钮保持「收起」外观（点击无操作）。
 */
export function allWorkProcessesCollapsed(
  folds: FoldMap,
  segments: readonly FoldSegmentState[],
  experience: ExperienceInput,
): boolean {
  if (segments.length === 0) return false;
  const normalized = normalizeExperience(experience);
  return segments.every((segment) => {
    const entry = folds.get(segment.key);
    return entry ? !entry.open : !defaultFoldOpen(segment, normalized);
  });
}

// ── Virtual rows ──────────────────────────────────────────────────────────────

type TranscriptRowContent =
  | { kind: "older-history"; key: string }
  // tl2272: derived day-boundary strip (今天/昨天/YYYY-MM-DD). NOT a message
  // row: it carries no item/messageId, so the tl2256 durable-id admission
  // surface never sees one; find text stays "" and selection ignores it. It
  // renders as the FIRST row of the first turn block of each local day and is
  // measured as part of that block (no separate virtual-scroll surface).
  | { kind: "date-separator"; key: string; /** Local YYYY-MM-DD key of the day this strip opens (= label fallback). */ dayKey: string; /** Anchor timestamp (ms) the day was derived from. */ atMs: number }
  | { kind: "user"; key: string; item: UserItem; turn: number | undefined }
  | { kind: "process-header"; key: string; segment: SegmentModel; open: boolean }
  | { kind: "reasoning"; key: string; item: AssistantItem; segmentKey: string; autoFollowActive?: boolean }
  | { kind: "tool"; key: string; item: ToolItem }
  | { kind: "tool-batch"; key: string; items: ToolItem[] }
  | { kind: "tool-group"; key: string; items: ToolItem[]; groupKind: ToolGroupKind }
  | { kind: "phase"; key: string; item: PhaseItem }
  | { kind: "process-notice"; key: string; item: NoticeItem }
  | { kind: "compaction"; key: string; item: CompactionItem; /** tl2134: 所在折叠段仍有在飞工作（segment.hasRunningWork）——终局卡标题据此保持「压缩中」中间态。 */ segmentActive?: boolean }
  | { kind: "answer"; key: string; item: AssistantItem }
  | { kind: "notice"; key: string; item: NoticeItem }
  | { kind: "extension"; key: string; item: ExtensionItem }
  // tl1590-P2：turn 可空。挂载与 turn 解耦后，会话有 checkpoint 但该回合拿
  // 不到权威 checkpointTurn（tl1571 fail-closed：边界失配/控制器重建后旧编号
  // 域不可信）的 settle 回合也挂载本行——turn 为空时 TurnActions 的 canAct
  // 恒 false，只剩复制（诚实形态：不伪造 rewind 目标），复制入口不再随
  // checkpointTurn 缺失整行消失（tl1590 时有时无的本形态）。
  | { kind: "turn-actions"; key: string; turn: number | undefined; text: string; tally: TurnTally; tail: TurnTailInfo };

export type TranscriptRow = TranscriptRowContent & { layoutVariant?: TranscriptRowLayoutVariant };

/** Initial geometry is present on every row built by buildTranscriptRows.
 * Optional keeps compatibility with focused tests/extensions that construct
 * a minimal TranscriptRow directly; consumers resolve their safe fallback. */
export type TranscriptRowWithLayout = TranscriptRowContent & { layoutVariant: TranscriptRowLayoutVariant };

// Derived reasoning-only assistant items intentionally blank the answer text;
// retain the source semantic version for that projection without caching
// mutable bridge objects themselves.
const itemMeasurementVersionOverrides = new WeakMap<object, string>();

// Item projections are replaced, never mutated in place (see
// assistantReasoningOnly below, which spreads the source item), so an item's
// semantic version stays valid for as long as the object does. Streaming
// rebuilds the row blocks on every chunk while only a few items actually
// change, and recomputing the version for the untouched ones re-serializes and
// re-hashes their whole bodies — tens of KB per tool result — several times a
// second. Equal projections hash equal, so the cache cannot change a version,
// only how often it is recomputed.
const itemMeasurementVersionCache = new WeakMap<object, string>();

// Row projections are rebuilt per content change but re-rendered far more
// often than that, and every render asked for each row's version again.
const rowMeasurementVersionCache = new WeakMap<object, string>();

function hashGeometryParts(parts: readonly string[]): string {
  let hash = 2166136261;
  for (const part of parts) {
    for (let index = 0; index < part.length; index += 1) {
      hash ^= part.charCodeAt(index);
      hash = Math.imul(hash, 16777619);
    }
    hash ^= 31;
    hash = Math.imul(hash, 16777619);
  }
  return `${hash >>> 0}:${parts.map((part) => part.length).join(",")}`;
}

/** Semantic content version: equal projections keep the same geometry even
 * when the controller creates fresh objects for an unrelated UI update. */
function itemMeasurementVersion(item: Item): string {
  const override = itemMeasurementVersionOverrides.get(item);
  if (override) return override;
  const cached = itemMeasurementVersionCache.get(item);
  if (cached !== undefined) return cached;
  const version = computeItemMeasurementVersion(item);
  itemMeasurementVersionCache.set(item, version);
  return version;
}

// The uncached computation behind itemMeasurementVersion.
function computeItemMeasurementVersion(item: Item): string {
  const parts: string[] = [String(item.kind ?? ""), String(item.id ?? "")];
  // Focused callers and older bridge payloads may provide a minimal item
  // without the discriminant. Preserve its text in the semantic version so a
  // late preview -> resolved patch cannot reuse the preview measurement.
  if (!item.kind) {
    const legacy = item as unknown as { text?: unknown; reasoning?: unknown; output?: unknown; args?: unknown };
    parts.push(String(legacy.text ?? ""), String(legacy.reasoning ?? ""), String(legacy.args ?? ""), String(legacy.output ?? ""));
  }
  switch (item.kind) {
    case "user":
      parts.push(String(item.text ?? ""), String(item.submitText ?? ""), item.failed ? "1" : "0", String(item.createdAt ?? ""));
      break;
    case "assistant":
      parts.push(String(item.text ?? ""), String(item.reasoning ?? ""), item.streaming ? "1" : "0", item.reasoningComplete ? "1" : "0", String(item.reasoningDurationMs ?? ""), String(item.workDurationMs ?? ""), JSON.stringify(item.searchSources ?? []), JSON.stringify(item.memoryCitations ?? []));
      break;
    case "phase":
      parts.push(String(item.text ?? ""));
      break;
    case "notice":
      // 任务723: the deferred-steer placeholder has a different footprint than
      // the full ↪ bubble — the flip must invalidate the cached row height.
      parts.push(String(item.text ?? ""), String(item.detail ?? ""), String(item.title ?? ""), String(item.level ?? ""), String(item.variant ?? ""), String(item.action ?? ""), String(item.recoveryId ?? ""), item.steerDeferred ? "deferred" : "", JSON.stringify(item.completionSummary ?? {}));
      break;
    case "compaction":
      // tl2146: createdAt 上版本串——时间行有无改变卡面高度，投影必须可分辨
      // （字段在 item 构造时定死、此后不翻转，本项只保证「有无时间行」是
      // 两种不同投影，不做缓存穿透）。
      parts.push(item.pending ? "1" : "0", String(item.trigger ?? ""), String(item.messages ?? ""), String(item.summary ?? ""), String(item.archive ?? ""), String(item.createdAt ?? ""));
      break;
    case "tool":
      parts.push(String(item.name ?? ""), String(item.args ?? ""), String(item.output ?? ""), String(item.error ?? ""), String(item.status ?? ""), String(item.subject ?? ""), String(item.summary ?? ""), String(item.searchSourcesStatus ?? ""), String(item.searchSummary ?? ""), item.truncated ? "1" : "0", item.dataArchived ? "1" : "0", JSON.stringify(item.fileDiff ?? {}), JSON.stringify(item.execution ?? {}), item.subagentProgress ? JSON.stringify(item.subagentProgress) : "");
      break;
    case "extension":
      parts.push(String(item.surfaceKey ?? ""), String(item.pluginId ?? ""), String(item.surfaceId ?? ""), String(item.generation ?? ""), JSON.stringify(item.card ?? null));
      break;
  }
  return hashGeometryParts(parts);
}

function measurementVersionForItems(items: readonly Item[]): string {
  return hashGeometryParts(items.map((item) => itemMeasurementVersion(item)));
}

export function transcriptRowMeasurementVersion(row: TranscriptRow): string {
  const cached = rowMeasurementVersionCache.get(row);
  if (cached !== undefined) return cached;
  const version = computeRowMeasurementVersion(row);
  rowMeasurementVersionCache.set(row, version);
  return version;
}

// The uncached computation behind transcriptRowMeasurementVersion.
function computeRowMeasurementVersion(row: TranscriptRow): string {
  switch (row.kind) {
    case "older-history":
    case "turn-actions":
      return "0:0";
    // tl2272: the strip is immutable once built, but key the version on the
    // day identity anyway so a different day can never inherit a stale height.
    case "date-separator":
      return `1:${row.dayKey}:${row.atMs}`;
    case "process-header":
      return measurementVersionForItems(row.segment.processItems);
    case "tool-batch":
    case "tool-group":
      return measurementVersionForItems(row.items);
    default:
      return `1:${itemMeasurementVersion(row.item)}`;
  }
}

export const OLDER_HISTORY_ROW_KEY = "older-history";

export function userRowKey(itemId: string): string {
  return `u:${itemId}`;
}

/** Body rows of one expanded process fold: read-only batches, shell tool
 *  groups, single tool cards, phases, info notices, compactions, reasoning.
 *  `groupingEnabled` is the task-668 user toggle: false renders every tool as
 *  its own card (render layer only — the call layer is untouched either way).
 *  tl1450: the creation-only explore/modify/delegate grouping pass and its
 *  single-item group rendering were removed with the creation layout. */
function processBodyRows(
  segment: SegmentModel,
  sessionExperience: SessionExperience,
  subcallsByParent: ReadonlyMap<string, readonly ToolItem[]>,
  groupingEnabled: boolean,
): TranscriptRowWithLayout[] {
  const rows: TranscriptRowWithLayout[] = [];
  let roBatch: ToolItem[] = [];
  let toolBatch: ToolItem[] = [];
  let toolBatchKind: ToolGroupKind | null = null;
  const pushToolRow = (item: ToolItem) => {
    rows.push({
      kind: "tool",
      key: `t:${item.id}`,
      item,
      layoutVariant: resolveToolCardDefaultOpen(
        item,
        subcallsByParent.get(item.id)?.length ?? 0,
        sessionExperience,
      ) ? "tool-expanded" : "tool-collapsed",
    });
  };
  const flushRO = () => {
    if (roBatch.length === 0) return;
      rows.push({ kind: "tool-batch", key: `tb:${roBatch[0].id}`, items: [...roBatch], layoutVariant: sessionExperience === "deep" ? "tool-batch-expanded" : "tool-batch-collapsed" });
    roBatch = [];
  };
  const flushToolBatch = () => {
    if (!toolBatchKind || toolBatch.length === 0) return;
    if (toolBatch.length >= 2) {
      rows.push({ kind: "tool-group", key: `tg:${toolBatch[0].id}`, items: [...toolBatch], groupKind: toolBatchKind, layoutVariant: sessionExperience === "deep" ? "tool-group-expanded" : "tool-group-collapsed" });
    } else {
      pushToolRow(toolBatch[0]);
    }
    toolBatch = [];
    toolBatchKind = null;
  };
  for (const it of segment.displayItems) {
    if (it.kind !== "tool") {
      flushToolBatch();
      flushRO();
    }
    if (
      groupingEnabled
      && it.kind === "tool"
      && it.status === "done"
      && !it.fileDiff
      && toolGroupKind(it as ToolItem) === "shell"
    ) {
      flushRO();
      toolBatchKind = "shell";
      toolBatch.push(it as ToolItem);
      continue;
    }
    if (it.kind === "tool") flushToolBatch();
    if (
      groupingEnabled
      && it.kind === "tool"
      && it.status !== "running"
      && isBatchedReadOnlyTool(it.name, it.readOnly)
    ) {
      roBatch.push(it as ToolItem);
      continue;
    }
    if (it.kind === "tool") {
      flushToolBatch();
      flushRO();
    }
    switch (it.kind) {
      case "tool":
        pushToolRow(it as ToolItem);
        break;
      case "phase":
        rows.push({ kind: "phase", key: `p:${it.id}`, item: it as PhaseItem, layoutVariant: "static" });
        break;
      case "notice":
        rows.push({ kind: "process-notice", key: `pn:${it.id}`, item: it as NoticeItem, layoutVariant: "static" });
        break;
      case "compaction":
        rows.push({
          kind: "compaction",
          key: `c:${it.id}`,
          item: it as CompactionItem,
          // tl2134: 段级活跃态直传卡面——压缩后思考续流期间，终局卡标题保持
          // 「压缩中」中间态，不抢报「上下文已压缩」。
          segmentActive: segment.hasRunningWork,
          layoutVariant: (it as CompactionItem).pending ? "static" : "compaction-collapsed",
        });
        break;
      case "assistant":
        // Answer text renders outside the fold (partitionTurnItems strips it),
        // so the fold only ever shows the reasoning segment.
        rows.push({
          kind: "reasoning",
          key: `r:${it.id}`,
          item: it as AssistantItem,
          segmentKey: segment.key,
          autoFollowActive: segment.foldActive,
          layoutVariant: resolveReasoningLayoutVariant(
            sessionExperience,
            segment.foldActive,
          ) ?? "reasoning-summary",
        });
        break;
    }
  }
  flushToolBatch();
  flushRO();
  return rows;
}

export interface BuildRowsOptions {
  folds: FoldMap;
  sessionExperience?: SessionExperience;
  /** @deprecated Compatibility for non-production row-model callers. */
  foldPreference?: ProcessFoldPreference;
  hasOlderHistory: boolean;
  /** Checkpoint-aware turn number for a user item (questionTurnsById). */
  turnForUser: (item: UserItem) => number | undefined;
  /** A checkpoint may make a turn actionable even without assistant text. */
  hasCheckpointForTurn?: (turn: number) => boolean;
  reasoningDisplayMode?: ResolvedReasoningDisplayMode;
  subcallsByParent?: ReadonlyMap<string, readonly ToolItem[]>;
  /** 任务 668 消息流工具分组用户开关：false = 连续同类工具不聚合，逐条平铺。
   * 纯渲染层偏好，缺省 true 维持既有分组行为。 */
  toolGroupingEnabled?: boolean;
}

function numericRevision(value: string): number { return Number.parseInt(stableStringHash(value), 36) >>> 0; }

// 任务 1155：turn-actions 行携带该回合自己的工具/文件/检索统计（渲染在工具栏
// 行的空白区，历史回合各见其值）。统计在行构建时静态算出——turn-actions 行
// 只在回合 settle 后构建，此后数值不再变化，无需任何订阅或定时刷新。
//
// 1141 约束（禁全量扫描）：流式期间每 chunk 都会重建行模型，但活跃回合不构
// 建 turn-actions 行（不触统计），已 settle 回合的内容不再变化。这里按回合
// 身份 + 内容签名（条数 + 末条 id）缓存聚合结果，settle 回合在后续重建中
// 直接命中缓存，不重复解析工具 args；缓存按回合一条，超界整表清空（回合数
// 量级远低于界，实际不会触发）。
const turnTallyMemo = new Map<string, { sig: string; tally: TurnTally }>();

function turnTallyForActionsRow(model: TurnModel): TurnTally {
  const identity = turnStableIdentity(model);
  const sig = `${model.turnItems.length}:${model.turnItems[model.turnItems.length - 1]?.id ?? ""}`;
  const cached = turnTallyMemo.get(identity);
  if (cached && cached.sig === sig) return cached.tally;
  const tally = turnTally(model.turnItems);
  if (turnTallyMemo.size >= 1024) turnTallyMemo.clear();
  turnTallyMemo.set(identity, { sig, tally });
  return tally;
}

// 任务 1137：turn-actions 行再携带回合尾部信息带的其余三要素——文件明细
// （与 tally.files 同一 toolFilePaths 口径，计数是这份明细的 size）、回合
// token 快照、完成时刻。缓存与 1155 的 tally memo 同一签名同一生命周期
// （settle 后静态化；活跃回合不构建该行，不触聚合）。
const turnTailMemo = new Map<string, { sig: string; tail: TurnTailInfo }>();

function turnTailForActionsRow(model: TurnModel): TurnTailInfo {
  const identity = turnStableIdentity(model);
  const sig = `${model.turnItems.length}:${model.turnItems[model.turnItems.length - 1]?.id ?? ""}`;
  const cached = turnTailMemo.get(identity);
  if (cached && cached.sig === sig) return cached.tail;
  const tail = turnTailInfo(model.turnItems);
  if (turnTailMemo.size >= 1024) turnTailMemo.clear();
  turnTailMemo.set(identity, { sig, tail });
  return tail;
}

// tl1590（turn_actions_diag · 第一步日志增强，零行为变更）：turn-actions 行
// 挂载判定观测。挂载四条件 = !isActive / turn != null / (文本 || checkpoint) /
// user，逐回合记五元组（四条件 + 行身份 ta:<userId>）。通道走 reportFrontendLog
// （任务 510/587 同款：desktop.log + console + ring 三落点，feature=turn_actions_diag
// 可 grep）；频率守 frontendLog 的「只记转换点」纪律——按回合身份去重，判定
// 签名翻转才上报，流式每 chunk 的行模型重建不产生日志。超界逐条驱逐（Map 插
// 入序取最旧）而非整表清空——整表清空会在超界后把全部回合重报一遍，反成日志
// 洪水（turnTallyMemo 的清空语义对缓存无损，对日志有损，故此处不同款）。
const turnActionsMountDiag = new Map<string, string>();

/** Builds stable complete-turn units for windowing and logical anchoring. */
export function buildTranscriptRowBlocks(models: readonly TurnModel[], options: BuildRowsOptions): TimelineBlock[] {
  const reversedBlocks: TimelineBlock[] = [];
  const usedKeys = new Set<string>();
  // tl2272: one forward pass over the chronological models decides which turn
  // opens a new local day; the reversed build loop reads the decision by index.
  const dateSeparators = computeDateSeparators(models);
  const foldExperience = options.sessionExperience
    ?? (options.foldPreference === "expanded" ? "deep" : "standard");
  // The deprecated row-model option represented only the parent process fold.
  // Keep its old geometry expectations for compatibility callers; production
  // Transcript always supplies the canonical sessionExperience.
  const renderExperience = options.sessionExperience ?? "standard";
  const subcallsByParent = options.subcallsByParent ?? new Map<string, readonly ToolItem[]>();
  const groupingEnabled = options.toolGroupingEnabled ?? true;
  for (let modelIndex = models.length - 1; modelIndex >= 0; modelIndex -= 1) {
    const model = models[modelIndex];
    const modelRows: TranscriptRowWithLayout[] = [];
    // tl2272: the day-opening turn leads its block with the date strip (今天/
    // 昨天/YYYY-MM-DD) — before the user row, so the boundary sits above the
    // first content of the day. Keyed by day, unique per transcript; the
    // generic key-dedupe pass below still covers it defensively.
    const dateSeparator: DateSeparatorAnchor | undefined = dateSeparators[modelIndex];
    if (dateSeparator) {
      modelRows.push({
        kind: "date-separator",
        key: dateSeparatorRowKey(dateSeparator.dayKey),
        dayKey: dateSeparator.dayKey,
        atMs: dateSeparator.atMs,
        layoutVariant: "static",
      });
    }
    // tl1858: compaction-only segments（tl1701 flush 产物，tl1669 同步语义下
    // 压缩在回合结束后跑）的行（fold 头 + 展开体）整体挪到 turn-actions 行
    // 之后——进度卡此前插在回合内容与复制/工具按钮行之间，把按钮行压到下方
    // （20261128 包121 装机截图）。整个段一起挪保证头与体不分离（体行只在
    // 段 fold 展开时构建，头行是唯一入口）。混合段（压缩与工具/思考同段，
    // mid-turn 压力压缩）保持原位——tl1701 的时序保真只对该形态有意义。
    const turnTailCompactionRows: TranscriptRowWithLayout[] = [];
    const user = model.user;
    // Turn numbers come from the checkpoint-aware map, not the raw question
    // index, so rewind targets survive history paging.
    const turn = user ? options.turnForUser(user) : undefined;
    if (user) {
      modelRows.push({ kind: "user", key: userRowKey(user.id), item: user, turn, layoutVariant: "text-flow" });
    }
    for (const segment of model.segments) {
      if (segment.displayItems.length > 0) {
        const open = options.folds.get(segment.key)?.open ?? defaultFoldOpen(segment, foldExperience);
        const segmentRows: TranscriptRowWithLayout[] = [
          { kind: "process-header", key: `ph:${segment.key}`, segment, open, layoutVariant: "static" },
        ];
        if (open) segmentRows.push(...processBodyRows(segment, renderExperience, subcallsByParent, groupingEnabled));
        if (
          segment.processItems.length > 0
          && segment.processItems.every((item) => item.kind === "compaction")
        ) {
          turnTailCompactionRows.push(...segmentRows);
        } else {
          modelRows.push(...segmentRows);
        }
      }
      for (const item of segment.outsideItems) {
        if (item.kind === "extension") {
          modelRows.push({ kind: "extension", key: `x:${item.id}`, item, layoutVariant: "text-flow" });
        } else if (item.kind === "notice") {
          modelRows.push({ kind: "notice", key: `n:${item.id}`, item, layoutVariant: "text-flow" });
        } else {
          modelRows.push({ kind: "answer", key: `a:${item.id}`, item, layoutVariant: "text-flow" });
        }
      }
    }
    // The active turn's actions appear only once it settles — mid-turn there is
    // nothing final to copy or rewind to. The row key follows the user item id
    // (turn NUMBERS shift when older history pages prepend; ids don't).
    // tl1590（turn_actions_diag · mount）：挂载判定五元组观测，签名翻转才上报
    // （第二步起判定与打点共用同一名义值：diagMounted 即下方挂载条件的镜像，
    // turn=null 但有正文的行 mounted=1 是修复后的预期形态）。
    if (user) {
      const diagText = model.actionText.trim() !== "";
      const diagCheckpoint = turn != null && (options.hasCheckpointForTurn?.(turn) ?? false);
      const diagMounted = !model.isActive && (diagText || diagCheckpoint);
      const diagSig = `${diagMounted ? 1 : 0}|${model.isActive ? 0 : 1}|${turn ?? "null"}|${diagText ? 1 : 0}|${diagCheckpoint ? 1 : 0}`;
      const diagIdentity = turnStableIdentity(model);
      if (turnActionsMountDiag.get(diagIdentity) !== diagSig) {
        if (turnActionsMountDiag.size >= 1024 && !turnActionsMountDiag.has(diagIdentity)) {
          const oldest = turnActionsMountDiag.keys().next().value;
          if (oldest !== undefined) turnActionsMountDiag.delete(oldest);
        }
        turnActionsMountDiag.set(diagIdentity, diagSig);
        reportFrontendLog("turn_actions_diag", "mount",
          `row=ta:${user.id} mounted=${diagMounted ? 1 : 0} settled=${model.isActive ? 0 : 1} turn=${turn ?? "null"} text=${diagText ? 1 : 0} checkpoint=${diagCheckpoint ? 1 : 0}`);
      }
    }
    // The active turn's actions appear only once it settles — mid-turn there is
    // nothing final to copy or rewind to. The row key follows the user item id
    // (turn NUMBERS shift when older history pages prepend; ids don't).
    // tl1590-P2：挂载与 turn 解耦。turn=null（会话有 checkpoint 但本回合缺
    // 权威 checkpointTurn——tl1571 fail-closed 的诚实缺口）不再整行失格：
    // 有正文即挂载，渲染层 canAct=false 自动降级为「只剩复制」；rewind/fork
    // 入口只在 turn 有权威值时出现，不伪造 rewind 目标。checkpoint 兜底
    // （无正文但有 checkpoint 的回合，任务 648 家族）保持原语义。
    if (
      !model.isActive &&
      (model.actionText.trim() || (turn != null && Boolean(options.hasCheckpointForTurn?.(turn)))) &&
      user
    ) {
      modelRows.push({ kind: "turn-actions", key: `ta:${user.id}`, turn, text: model.actionText, tally: turnTallyForActionsRow(model), tail: turnTailForActionsRow(model), layoutVariant: "static" });
    }
    // tl1858: 回合尾锚定——压缩段行（头 + 展开体）落在 turn-actions 之后，
    // 是本回合块的最后一批行；无 turn-actions 行（活跃回合/prelude）时落在
    // 块尾，与既有段序（压缩段本就殿后）视觉等价。必须在去重循环之前合入，
    // 键去重才覆盖挪位后的行。
    modelRows.push(...turnTailCompactionRows);
    for (let index = modelRows.length - 1; index >= 0; index -= 1) {
      const row = modelRows[index];
      if (usedKeys.has(row.key)) modelRows[index] = { ...row, key: `${row.key}@${stableStringHash(`${turnStableIdentity(model)}|${row.kind}|${row.key}`)}` };
      usedKeys.add(modelRows[index].key);
    }
    const identity = turnStableIdentity(model);
    const revisions = modelRows.map((row) => transcriptRowMeasurementVersion(row));
    reversedBlocks.push({
      key: `turn:${model.user?.id ?? "prelude"}@${stableStringHash(identity)}`,
      turn,
      phase: model.isActive ? "active" : "completed",
      rows: modelRows,
      contentRevision: numericRevision(modelRows.map((row, index) => `${row.key}:${revisions[index]}`).join("\u0001")),
      measurementRevision: hashGeometryParts(revisions),
      questionAnchor: user ? userRowKey(user.id) : undefined,
    });
  }
  reversedBlocks.reverse();
  return reversedBlocks;
}

export function buildTranscriptRows(models: readonly TurnModel[], options: BuildRowsOptions): TranscriptRowWithLayout[] {
  const rows = buildTranscriptRowBlocks(models, options).flatMap((block) => block.rows);
  if (options.hasOlderHistory) rows.unshift({ kind: "older-history", key: OLDER_HISTORY_ROW_KEY, layoutVariant: "static" });
  return rows;
}

// ── Measurement / identity helpers ────────────────────────────────────────────

/** Ballpark row heights; the window adapter replaces them with measurements on mount. */
export function estimateTranscriptRowSize(row: TranscriptRow | undefined, contentWidth?: number): number {
  const environment: TranscriptGeometryEnvironment = { contentWidth, typographySignature: "default" };
  return estimateTranscriptRowGeometry(row, environment);
}

export { historyEntryIdForItemId, historyEntryIdForRow } from "./transcriptHistoryEntry";
