import {
  lazy,
  memo,
  Suspense,
  useCallback,
  useDeferredValue,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
} from "react";
import { ArrowDown, Loader2 } from "lucide-react";
const ToolRecoveryPanel = lazy(() => import("./ToolRecoveryPanel").then(m => ({ default: m.ToolRecoveryPanel })));
// tl1568: markdown 图查看器按需加载——保持转录壳 chunk 不吞 viewer/标注编辑器体积。
const ImageViewer = lazy(() => import("./ImageViewer").then(m => ({ default: m.ImageViewer })));
import type { ControllerLiveStore, HistoryLoadTrigger, HistoryMutation, Item, LiveStream } from "../lib/useController";
import type { CheckpointMeta, WireCompletionSummary } from "../lib/types";
import type { InvocationMetadataMap } from "../lib/invocationDisplay";
import { useT } from "../lib/i18n";
import { acquireMarkdownWorkerClient, releaseMarkdownWorkerClient } from "../lib/markdownWorkerClient";
import { onSessionExperienceWillChange, useSessionExperience } from "../lib/sessionExperience";
// tl2594：任务 959 ①「对话表格按栏宽换行」已转正恒开（宪法 D13 判据一）——
// 换行样式常挂在 .transcript-shell 正文作用域（styles.css），本组件不再读
// 任何开关、不再拼条件类。
import { onToolGroupingWillChange, useToolGroupingEnabled } from "../lib/toolGroupingPreference";
import { cachedSubcallsByParent, cachedTranscriptRowBlocks, cachedTurnModels } from "../lib/transcriptDerivedCache";
import {
  allWorkProcessesCollapsed,
  EMPTY_FOLDS,
  foldMapWithReasoningOpen,
  foldMapWithToggle,
  foldSegmentStates,
  NO_LIVE,
  reconcileFoldEntries,
  type CompactionItem,
  type FoldMap,
  type TranscriptLiveFlags,
} from "../lib/transcriptRows";
import { projectTranscriptTimeline, transcriptRenderMode } from "../lib/transcriptTimeline";
import {
  readTranscriptCollapseIntent,
  readTranscriptFoldOverrides,
  replaceTranscriptFoldOverrides,
  setTranscriptCollapseIntent,
  writeTranscriptFoldOverride,
} from "../lib/transcriptFoldOverrides";
import {
  clearReasoningFoldOverrides,
  readReasoningFoldOverride,
  writeReasoningFoldOverride,
} from "../lib/reasoningFoldOverrides";
import {
  clearWorkProcessFoldState,
  publishWorkProcessFoldState,
} from "../lib/workProcessFoldState";
import { useTranscriptCommand } from "../lib/useTranscriptCommand";
// tl2023: 折叠地图最小形态——段区间解析与落点行命中（纯逻辑，测试无渲染
// 环境可跑；本组件只做滚动接线）。
import { findFirstFoldSegmentRowHit, foldSegmentContentIds, foldSegmentSpan } from "../lib/compactionFoldMap";
import {
  EMPTY_FIND_INDEX,
  buildTranscriptFindIndex,
  measureRowOffsetWhenMounted,
  measureTranscriptRowOffset,
  foldBodyRowKeys,
  searchTranscriptFind,
  stepFindHit,
  type TranscriptFindHighlight,
  type TranscriptFindHit,
} from "../lib/transcriptFind";
// tl2148: 命中闪高亮时长与群聊同一常量（ChannelChatPanel 2.6s 语义单一源）。
import { SEARCH_HIGHLIGHT_FLASH_MS } from "./ChannelStreamTools";
import { composeDomRef } from "../lib/composeDomRef";
import { useTranscriptKernel } from "../lib/useTranscriptKernel";
import { canRequestOlderHistory, createOlderHistoryGateLogger, explainOlderHistoryGate, olderHistoryTriggerPx } from "../lib/historyOlderGates";
import { reportFrontendLog } from "../lib/frontendLog";
import { useAutoLoadOlderEnabled } from "../lib/autoLoadOlderPreference";
import { TranscriptHistoryRequest } from "../lib/transcriptHistoryRequest";
import { getTranscriptStore, type QuestionTurnPreview } from "../lib/transcriptStore";
import type { TranscriptQuestionNavigatorHandle } from "./TranscriptQuestionNavigator";
import { useTranscriptQuestions } from "../lib/useTranscriptQuestionNavigation";
import { useTranscriptSelectableRows } from "../lib/useTranscriptSelectableRows";
import { useTranscriptSelectionRetention } from "../lib/useTranscriptSelectionRetention";
import { hasTranscriptScrollableRange } from "../lib/transcriptScrollGeometry";
import { attachNestedScrollHandoff } from "../lib/nestedScrollHandoff";
import { assessTranscriptBlank, blankSentinelState, rollBlankSentinelSurface, TRANSCRIPT_BLANK_CHECK_INTERVAL_MS, TRANSCRIPT_BLANK_RECOVERY_LIMIT } from "../lib/transcriptBlankSentinel";
import { useTranscriptEntranceAnimation } from "../lib/useEntranceAnimation";
import type { QuestionAnchor } from "../lib/transcriptGrouping";
import { transcriptSelectionStore } from "../lib/transcriptSelectionStore";
import { recordFrontendDiagnostic } from "../lib/frontendDiagnosticBridge";
import { beginSurfaceFrame, completeSurfaceFrame } from "../lib/sessionMonitor";
import { InvocationMetadataContext } from "./Message";
import { LiveStreamContext, SubagentLiveContext } from "./LiveStreamContext";
import type { SubagentLiveProgressMap } from "../lib/subagentLiveStream";
import type { JobView } from "../lib/types";
import { MarkdownImageTabContext, MarkdownImageViewerContext } from "./MarkdownImageContext";
import { TranscriptLayoutIntentProvider, TranscriptScrollWriteProvider } from "./TranscriptLayoutIntentContext";
import { TranscriptRowRendererProvider } from "./TranscriptRowRendererContext";
import { TranscriptViewport, type TranscriptViewportHandle } from "./TranscriptViewport";
import { Welcome } from "./Welcome";
import { useTranscriptRowRenderer } from "./useTranscriptRowRenderer";
import { HeartbeatReceiptScope } from "./HeartbeatReceiptScope";

export { NoticeCard } from "./TranscriptCards";

const EMPTY_CHECKPOINTS: CheckpointMeta[] = [];
const EMPTY_INVOCATION_METADATA: InvocationMetadataMap = {};
const QUESTION_NAV_MIN_COUNT = 2;
// tl2148: 空闪集（稳定身份，flash 到期回落到它，不产生新集合身份）。
const FIND_FLASH_NO_ROWS: ReadonlySet<string> = new Set<string>();
const TranscriptQuestionNavigator = lazy(() => import("./TranscriptQuestionNavigator"));
const QuestionSearchPanel = lazy(() => import("./QuestionSearchPanel"));
const HistoryFindBar = lazy(() => import("./HistoryFindBar"));
import { TranscriptFindContext } from "./TranscriptFindContext";
const SHOW_FRONTEND_DIAGNOSTICS = typeof __BUILD_CHANNEL__ === "undefined"
  || __BUILD_CHANNEL__ === "test"
  || __BUILD_CHANNEL__ === "preview"
  || __BUILD_CHANNEL__ === "canary"
  || Boolean(import.meta.env?.DEV);
const FrontendDiagnosticsPanel = SHOW_FRONTEND_DIAGNOSTICS
  ? lazy(() => import("./FrontendDiagnosticsPanel"))
  : null;

export type TranscriptProps = {
  items: Item[];
  live?: LiveStream;
  liveStore?: ControllerLiveStore;
  subagentLiveProgress?: SubagentLiveProgressMap;
  activeJobs?: readonly JobView[];
  tabId?: string;
  geometrySessionKey?: string;
  footerHeight?: number;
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
  /** tl2413（批 B）R3/A26：编辑重发 replay 退化时「以新消息仅发送可见正文」。 */
  onSendVisibleOnly?: (displayText: string, submitText: string) => boolean | void | Promise<boolean | void>;
  onRewind?: (turn: number, scope: string) => void;
  checkpoints?: CheckpointMeta[];
  actionPending?: boolean;
  rewindDisabled?: boolean;
  running?: boolean;
  questionNavigator?: boolean;
  questionSearchOpen?: boolean;
  onCloseQuestionSearch?: () => void;
  /** Task 399: in-session Ctrl+F find. Open state is owned by App so the two
   *  split Transcripts don't each register their own global listener. */
  findOpen?: boolean;
  onCloseFind?: () => void;
  /** Bumped by every Ctrl+F; forwarded so a repeat chord re-selects the query. */
  findPulse?: number;
  welcomeVariant?: "default" | "creation";
  rewindSignal?: number;
  revealSignal?: number;
  hydrating?: boolean;
  hasOlderHistory?: boolean;
  historyStartTurn?: number;
  historySessionPath?: string;
  historyTotalTurns?: number;
  loadingOlderHistory?: boolean;
  olderHistoryError?: string;
  olderHistoryExhausted?: boolean;
  onLoadOlderHistory?: (targetTurn?: number, trigger?: HistoryLoadTrigger) => boolean | Promise<boolean>;
  turnStartAt?: number;
  /** tl2056r1: the turn-finalize watchdog flipped a stalled finalize face —
   * root-level DOM evidence anchor (data-finalize-stall) next to the past-tense
   * fold labels and the 「结果待核验」 badges. Optional; absent = never stalled. */
  finalizeStall?: boolean;
  contentRevision?: number;
  invocationMetadata?: InvocationMetadataMap;
  historyMutation?: HistoryMutation;
  surfaceCommitToken?: string;
  onSurfacePaintReady?: (token: string, outcome: "ready" | "degraded") => void;
};

export const Transcript = memo(function Transcript(props: TranscriptProps) {
  const {
    items, live: liveProp, liveStore, subagentLiveProgress, activeJobs, tabId, geometrySessionKey, footerHeight = 0,
    onPrompt, onDeliveryContinue, onAcceptDelivery, onOpenChanges, onOpenVerification, onConsolidateRecovery,
    onViewVersions, onEditPrompt, onResendPrompt, onSendVisibleOnly, onRewind, checkpoints = EMPTY_CHECKPOINTS, actionPending = false,
    rewindDisabled = false, running = false, questionNavigator = true,
    questionSearchOpen = false, onCloseQuestionSearch,
    findOpen = false, onCloseFind, findPulse = 0,
    welcomeVariant = "default",
    rewindSignal = 0, revealSignal = 0, hydrating = false, hasOlderHistory = false,
    historyStartTurn = 0, historyTotalTurns = 0, loadingOlderHistory = false,
    olderHistoryError, olderHistoryExhausted, onLoadOlderHistory, turnStartAt, contentRevision = 0,
    finalizeStall = false,
    invocationMetadata = EMPTY_INVOCATION_METADATA, historyMutation,
    surfaceCommitToken, onSurfacePaintReady,
  } = props;
  const t = useT();
  const subscribeLive = useCallback((listener: () => void) => liveStore?.subscribe(tabId, listener) ?? (() => {}), [liveStore, tabId]);
  const getLiveSnapshot = useCallback(() => liveStore?.getSnapshot(tabId) ?? liveProp, [liveProp, liveStore, tabId]);
  const live = useSyncExternalStore(subscribeLive, getLiveSnapshot, getLiveSnapshot);
  const subagentLiveContext = useMemo(
    () => (subagentLiveProgress || (activeJobs && activeJobs.length > 0) ? { liveProgress: subagentLiveProgress, activeJobs } : undefined),
    [subagentLiveProgress, activeJobs],
  );
  const resolvedSessionKey = geometrySessionKey || `tab:${tabId ?? "preview"}`;
  const surfaceKey = `${resolvedSessionKey}:${revealSignal}`;
  const entranceRef = useTranscriptEntranceAnimation<HTMLDivElement>(tabId, revealSignal, items);
  const viewportRef = useRef<TranscriptViewportHandle>(null);
  const committedSurfaceRef = useRef("");
  const experience = useSessionExperience();
  const toolGrouping = useToolGroupingEnabled();
  // tl2594：对话表格恒按栏宽换行——原任务 959 ① 的 tableWrap 两态状态与
  // labFlags 订阅随开关退役删除；换行由 .transcript-shell 作用域的 CSS 直接
  // 承担，分栏拖窄由 CSS 自然重排（无 JS 监听）。
  const liveFlags = useMemo<TranscriptLiveFlags>(() => live?.id ? {
    id: live.id,
    hasAnswerText: Boolean(live.text.trim()),
    hasReasoning: Boolean(live.reasoning),
    reasoningComplete: live.reasoningComplete,
  } : NO_LIVE, [live?.id, live?.reasoning, live?.reasoningComplete, live?.text]);
  // Derived structures are reused across tab switches (see transcriptDerivedCache):
  // switching back hands over the same items array, so the rebuild short-circuits.
  const turnModels = cachedTurnModels(items, liveFlags, running, false);
  // Capture stable commands, never the per-render hook result: a memoized
  // callback holding that result can chain older render/selection contexts.
  // Fork (task 160): the scroll-driven "load older" trigger is an experiment; the
  // "load older" button in the viewport is the default path and ignores this flag.
  const autoLoadOlder = useAutoLoadOlderEnabled();
  const requestOlderAtTopRef = useRef<(() => void) | null>(null);
  const { kernel: transcriptKernel, setScroller: setKernelScroller, snapshot,
    beginGesture, beginStructural, scrollElement, scrollToBottom, scheduleTailSync, safeMode, scrollRef, setScrollMode, writeOffset, jumpToBlock, onScroll, commitViewportGeometry, restoreLanding, onWheelCapture, isAtBottom, intent, onTouchStartCapture, onTouchEndCapture, onKeyDownCapture, onPointerDownCapture, beginAnchorRestore,
  } = useTranscriptKernel({
    sessionKey: surfaceKey,
    geometryRevision: `${contentRevision}:${footerHeight}:${experience}:${toolGrouping}:${historyMutation?.seq ?? 0}`,
    // Fork (task 160): switch-gated scroll trigger. Reading through a ref keeps the
    // callback stable across renders while `requestOlder` is declared below.
    autoLoadOlderAtTop: autoLoadOlder ? () => requestOlderAtTopRef.current?.() : undefined,
  });
  const [
    questions, loadedByTurn, totalQuestions, activeQuestion, setActiveQuestion,
    scheduleActiveQuestionSync, turnForUser, lastTurn,
  ] = useTranscriptQuestions(items, historyStartTurn, historyTotalTurns, scrollElement, scheduleTailSync, checkpoints.length > 0);

  const segmentStates = useMemo(() => foldSegmentStates(turnModels, experience === "deep"), [experience, turnModels]);
  const [folds, setFolds] = useState<FoldMap>(EMPTY_FOLDS);
  // Null until the first reconcile: a fresh run has not observed a tier change yet, so
  // the first pass must be treated as one. Otherwise a restarted app reconciles with
  // preferenceChanged === false and the concise tier's "collapse the work process"
  // branch never runs for sessions whose folds were restored (task 124).
  const experienceRef = useRef<typeof experience | null>(null);
  const foldSurfaceRef = useRef("");
  useLayoutEffect(() => {
    if (foldSurfaceRef.current === resolvedSessionKey) return;
    foldSurfaceRef.current = resolvedSessionKey;
    setFolds(readTranscriptFoldOverrides(resolvedSessionKey, segmentStates));
  }, [resolvedSessionKey, segmentStates]);
  useEffect(() => onSessionExperienceWillChange(() => {
    beginStructural("display-change");
  }), [beginStructural]);
  // 任务 668：分组开关切换增删行、改变几何，提交前同样开启结构性事务。
  useEffect(() => onToolGroupingWillChange(() => {
    beginStructural("display-change");
  }), [beginStructural]);
  useEffect(() => {
    const preferenceChanged = experienceRef.current !== experience;
    experienceRef.current = experience;
    // 任务 765: a tier switch re-baselines the reasoning panels too — the old
    // tier's manual open/closed choices must not leak into the new semantics
    // (same contract as the fold-map reconcile clearing userOverridden below).
    if (preferenceChanged) {
      clearReasoningFoldOverrides(resolvedSessionKey);
      // 任务 857: 切显示档是显式的全局意图变更，「收起全部」意图随之解除，
      // 新块回到新档位的默认规则。
      setTranscriptCollapseIntent(resolvedSessionKey, false);
    }
    setFolds((previous) => {
      const next = reconcileFoldEntries(
        previous,
        segmentStates,
        experience,
        preferenceChanged,
        // 任务 857: 「收起全部工作过程」的会话级意图——新 segment 按意图
        // 收起而不是运行中自动展开，fresh-run 也不清除用户 override。
        readTranscriptCollapseIntent(resolvedSessionKey),
      );
      if (next) replaceTranscriptFoldOverrides(resolvedSessionKey, next);
      return next ?? previous;
    });
  }, [experience, resolvedSessionKey, segmentStates]);

  // 任务 765: the user's per-panel reasoning fold intent. Deliberately NOT
  // React state: the toggling panel flips its own local open state for the
  // immediate paint, the table only serves FUTURE mounts (virtualization
  // remount, tab switch and back, live→history handoff), so a plain
  // module-level table read inside a stable callback is enough.
  const reasoningFoldIntent = useCallback((itemId: string) => readReasoningFoldOverride(resolvedSessionKey, itemId), [resolvedSessionKey]);
  const onReasoningFoldIntent = useCallback((itemId: string, open: boolean) => {
    writeReasoningFoldOverride(resolvedSessionKey, itemId, open);
  }, [resolvedSessionKey]);

  // tl1568: markdown 图片点击放大——复用 ImageViewer 弹层（tl1289 附件查看
  // 同款机制；单图形态不建多图导航）。状态挂转录根、经 MarkdownImageViewerContext
  // 下发 opener；无 viewer 的宿主（工作区预览等）不 provide，其 markdown 图
  // 保持纯展示。回调稳定引用，provider 不破行级 memo。
  const [markdownViewer, setMarkdownViewer] = useState<{ open: boolean; url: string; name: string }>({ open: false, url: "", name: "" });
  const openMarkdownImageViewer = useCallback((url: string, name?: string) => {
    setMarkdownViewer({ open: true, url, name: name ?? "" });
  }, []);
  const closeMarkdownImageViewer = useCallback(() => {
    setMarkdownViewer((prev) => (prev.open ? { ...prev, open: false } : prev));
  }, []);

  // 任务 463：「收起/展开全部工作过程」按钮是双向开关，方向必须跟随真实折叠
  // 状态——这里把「当前是否全折叠」按 tabId 上报给共享 store，composer 据此
  // 切换按钮外观。tabId 缺失的预览面（历史面板等）不上报，避免污染真实会话
  // 的按钮方向。
  const workProcessesHasFoldables = segmentStates.length > 0;
  const workProcessesCollapsed = useMemo(
    () => allWorkProcessesCollapsed(folds, segmentStates, experience),
    [folds, segmentStates, experience],
  );
  useEffect(() => {
    if (!tabId) return;
    publishWorkProcessFoldState(tabId, {
      hasFoldables: workProcessesHasFoldables,
      allCollapsed: workProcessesCollapsed,
      // 任务 1082：整轮 items 随上报带给 composer（run strip 的工具/文件/检索
      // 汇总数据源）。tabId 是当前会话的稳定标识，preview/historical 面因
      // tabId 缺失不上报，不会污染真实会话的读数。
      activeItems: items,
    });
  }, [tabId, workProcessesHasFoldables, workProcessesCollapsed, items]);
  // 卸载（或换绑 tabId）时注销上报：陈旧表面不得让按钮停在「展开」。
  useEffect(() => {
    if (!tabId) return;
    const boundTabId = tabId;
    return () => clearWorkProcessFoldState(boundTabId);
  }, [tabId]);

  const subcallsByParent = cachedSubcallsByParent(items);
  const checkpointsByTurn = useMemo(() => new Map(checkpoints.map((checkpoint) => [checkpoint.turn, checkpoint])), [checkpoints]);
  const blocks = cachedTranscriptRowBlocks(turnModels, {
    folds,
    sessionExperience: experience,
    hasOlderHistory: false,
    turnForUser,
    hasCheckpointForTurn: (turn) => checkpointsByTurn.has(turn),
    subcallsByParent,
    toolGroupingEnabled: toolGrouping,
  }, [checkpointsByTurn, experience, folds, subcallsByParent, toolGrouping, turnForUser]);
  const projection = useMemo(() => projectTranscriptTimeline(blocks, hasOlderHistory), [blocks, hasOlderHistory]);
  const renderMode = transcriptRenderMode(projection.completedBlocks.length, safeMode);
  const allRows = useMemo(() => blocks.flatMap((block) => block.rows), [blocks]);
  const empty = items.length === 0;
  const rowIndexByKey = useMemo(() => new Map(allRows.map((row, index) => [String(row.key), index])), [allRows]);
  const [selectableRows, liveSelectableRows] = useTranscriptSelectableRows(allRows, live);
  const cancelStreamingScroll = useCallback(() => beginGesture("selection"), [beginGesture]);
  const { clear: clearSelection, onPointerDownCapture: onSelectionPointerDown, endStaleGesture } = useTranscriptSelectionRetention({
    tabId,
    revealSignal,
    rowIndexByKey,
    selectableRows,
    selectableRowOverrides: liveSelectableRows,
    scrollRef: scrollRef,
    setScrollMode: setScrollMode,
    writeOffset: writeOffset,
    cancelStreamingScroll,
  });

  // ── Task 399: in-session Ctrl+F find ──────────────────────────────────
  // Query lives here (not in App) so split panes keep independent searches;
  // the open flag is lifted so a single global shortcut can't double-fire.
  const [findQuery, setFindQuery] = useState("");
  const [findCursor, setFindCursor] = useState(0);
  // Deferred keeps typing responsive on 万行 sessions: the scan runs after
  // the input paint instead of blocking the keystroke.
  const deferredFindQuery = useDeferredValue(findQuery);
  const findIndexEntries = useMemo(
    () => (findOpen ? buildTranscriptFindIndex(blocks) : EMPTY_FIND_INDEX),
    [findOpen, blocks],
  );
  const findResult = useMemo(
    () => searchTranscriptFind(findIndexEntries, deferredFindQuery),
    [findIndexEntries, deferredFindQuery],
  );
  // Cursor may drift out of range when rows stream in/out; clamp on read so
  // highlights never point at a stale index (and no effect loop is needed).
  const activeFindIndex = findResult.hits.length === 0
    ? -1
    : Math.min(Math.max(findCursor, 0), findResult.hits.length - 1);
  const activeFindHit = activeFindIndex >= 0 ? findResult.hits[activeFindIndex] : null;
  const findNoMatches = deferredFindQuery.trim() !== "" && findResult.hits.length === 0;

  // Mount the hit's block first (windowed mode may not have it), then measure
  // the row against its block and jump with that offset so deep rows land
  // visible, not just their block header. Falls back to a plain block jump
  // when measurement isn't possible yet; the kernel re-anchors on geometry
  // changes either way.
  const jumpToFindHit = useTranscriptCommand((hit: TranscriptFindHit, current?: () => boolean) => {
    const element = scrollRef.current;
    if (!element) return false;
    document.getSelection()?.removeAllRanges();
    clearSelection("find-navigation");
    viewportRef.current?.mountBlock(hit.blockKey);
    const measure = () => measureTranscriptRowOffset(element, hit.blockKey, hit.rowKey);
    const offset = measure();
    if (offset !== null) return jumpToBlock(hit.blockKey, offset);
    // tl2314 断点②：钉块后行可测可能再晚几帧——预算内跨帧重测，落空才退块顶。
    const { generation, interactionRevision } = transcriptKernel;
    const stale = () => generation !== transcriptKernel.generation || interactionRevision !== transcriptKernel.interactionRevision
      || (current && !current()) || scrollRef.current !== element;
    void measureRowOffsetWhenMounted(element, hit.blockKey, hit.rowKey, {
      schedule: step => requestAnimationFrame(step), cancelled: stale,
    }).then(lateOffset => { if (!stale()) jumpToBlock(hit.blockKey, lateOffset ?? 0); });
    return true;
  });

  // tl2023: 折叠地图最小形态——回执卡 #n 点击滚动到本折原文段。段区间 =
  // 上一张折叠/压缩卡之后到本卡（foldSegmentSpan，纯逻辑见 compactionFoldMap
  // ——tl1993/tl2007 区间映射的 UI 消费面：ref 区间↔原文段的对应由卡片顺序
  // 承载）。落点 = 段内首个内容行（user/answer/tool），复用 find 命中的
  // mountBlock + 逐行测量 + jumpToBlock sanctioned 跳转链（单一滚动写者契约
  // 不破）。段内无可落点内容行 → 诚实不跳（false）。
  const jumpToFoldSegment = useTranscriptCommand((item: CompactionItem) => {
    const span = foldSegmentSpan(items, item);
    if (!span) return false;
    const contentIds = foldSegmentContentIds(items, span);
    if (contentIds.size === 0) return false;
    const element = scrollRef.current;
    for (const block of blocks) {
      const hit = findFirstFoldSegmentRowHit(block.rows, contentIds);
      if (!hit) continue;
      const rowKey = hit.row?.key;
      if (!rowKey) return false;
      const blockKey = block.key;
      document.getSelection()?.removeAllRanges();
      clearSelection("fold-map");
      if (element) viewportRef.current?.mountBlock(blockKey);
      const measure = () => measureTranscriptRowOffset(element, blockKey, rowKey);
      const offset = measure();
      if (offset !== null) return jumpToBlock(blockKey, offset);
      // Pin 未画完——同 find 的 late 路径：预算内跨帧补测拿行偏移，测不到落 block 顶。
      void measureRowOffsetWhenMounted(element, blockKey, rowKey, {
        schedule: step => requestAnimationFrame(step),
      }).then(lateOffset => {
        jumpToBlock(blockKey, lateOffset ?? 0);
      });
      return true;
    }
    return false;
  });

  const stepFind = useTranscriptCommand((direction: 1 | -1) => {
    const total = findResult.hits.length;
    if (total === 0) return;
    const next = stepFindHit(activeFindIndex, total, direction);
    setFindCursor(next);
    const hit = findResult.hits[next];
    if (hit) jumpToFindHit(hit);
  });

  // Jump to the first hit when the QUERY changes — not when the match list
  // refreshes from streaming/paging (that would yank the viewport while the
  // reader is watching). lastJumpedQuery latches per committed query.
  const lastJumpedQueryRef = useRef("");
  useEffect(() => {
    if (!findOpen) {
      lastJumpedQueryRef.current = "";
      return;
    }
    const query = deferredFindQuery.trim();
    // Clearing the query re-arms the latch so retyping the same term jumps again.
    if (!query) {
      lastJumpedQueryRef.current = "";
      return;
    }
    if (query === lastJumpedQueryRef.current) return;
    lastJumpedQueryRef.current = query;
    setFindCursor(0);
    const first = findResult.hits[0];
    if (first) jumpToFindHit(first);
  }, [findOpen, deferredFindQuery, findResult, jumpToFindHit]);

  // Closing the bar clears the query so the next Ctrl+F starts fresh and no
  // highlight survives an invisible bar.
  useEffect(() => {
    if (findOpen) return;
    setFindQuery("");
    setFindCursor(0);
  }, [findOpen]);

  // ── tl2148: substring flash (group-chat 2.6s semantic on transcript rows) ──
  // One flash window, two entry points, mirroring ChannelChatPanel's
  // highlight-timer shape: ① the active find hit row flashes its needle
  // occurrences when navigation lands on it; ② a hit that landed on a CLOSED
  // fold header hands the flash over to the segment's body rows when the user
  // expands that fold — the words are painted where they live instead of the
  // reader hunting for them. Painting itself happens in TranscriptRowView via
  // the CSS Custom Highlight API (see lib/transcriptFindMark.ts); this layer
  // only owns the rowKey set and the single 2.6s timer.
  const [findFlashRowKeys, setFindFlashRowKeys] = useState<ReadonlySet<string>>(FIND_FLASH_NO_ROWS);
  const [findFoldFlashSegment, setFindFoldFlashSegment] = useState<string | null>(null);
  const findFlashTimerRef = useRef<number | null>(null);
  const activeFindRowKey = activeFindHit?.rowKey ?? null;

  const armFindFlash = useCallback((rowKeys: readonly string[]) => {
    setFindFlashRowKeys(new Set(rowKeys));
    if (findFlashTimerRef.current !== null) window.clearTimeout(findFlashTimerRef.current);
    findFlashTimerRef.current = window.setTimeout(() => {
      findFlashTimerRef.current = null;
      setFindFlashRowKeys(FIND_FLASH_NO_ROWS);
    }, SEARCH_HIGHLIGHT_FLASH_MS);
  }, []);

  const disarmFindFlash = useCallback(() => {
    if (findFlashTimerRef.current !== null) {
      window.clearTimeout(findFlashTimerRef.current);
      findFlashTimerRef.current = null;
    }
    setFindFlashRowKeys(FIND_FLASH_NO_ROWS);
    setFindFoldFlashSegment(null);
  }, []);

  // Unmount always drops the timer (no highlight survives the surface).
  useEffect(() => disarmFindFlash, [disarmFindFlash]);

  // ① active hit: every navigation landing re-arms the window on that row.
  useEffect(() => {
    if (!findOpen) return;
    if (!activeFindRowKey) return;
    armFindFlash([activeFindRowKey]);
  }, [findOpen, activeFindRowKey, armFindFlash]);

  // Closing the bar disarms the flash too (paint cleanup rides the rows
  // seeing a null payload; the pending fold handoff must not leak).
  useEffect(() => {
    if (findOpen) return;
    disarmFindFlash();
  }, [findOpen, disarmFindFlash]);

  // ② fold-expansion handoff: after the toggle's structural commit the body
  // rows exist in `blocks` — flash the ones that actually match. bodyKeys
  // empty means blocks haven't rebuilt yet; the next commit re-runs this.
  useEffect(() => {
    if (!findOpen || !findFoldFlashSegment) return;
    const bodyKeys = foldBodyRowKeys(blocks, `ph:${findFoldFlashSegment}`);
    if (bodyKeys.length === 0) return;
    const hitKeys = new Set(findResult.hits.map((hit) => hit.rowKey));
    const matchingBodyKeys = bodyKeys.filter((key) => hitKeys.has(key));
    setFindFoldFlashSegment(null);
    if (matchingBodyKeys.length > 0) armFindFlash(matchingBodyKeys);
  }, [findOpen, findFoldFlashSegment, blocks, findResult, armFindFlash]);

  const findHighlight = useMemo<TranscriptFindHighlight>(() => {
    if (!findOpen || findResult.hits.length === 0) return null;
    return {
      hits: new Set(findResult.hits.map((hit) => hit.rowKey)),
      active: activeFindHit?.rowKey ?? null,
      // Same committed needle the model matcher ran on — one matching
      // semantic across the model hit set and the DOM substring paint.
      query: deferredFindQuery.trim(),
      flash: findFlashRowKeys,
    };
  }, [findOpen, findResult, activeFindHit, deferredFindQuery, findFlashRowKeys]);

  const handleFoldToggle = useTranscriptCommand((segmentKey: string, open: boolean) => {
    beginStructural("display-change");
    // tl2148 ②: the hit sits on this segment's CLOSED header and the user
    // expands it — remember the segment so the handoff effect flashes the
    // body rows once they mount.
    if (open && findOpen && activeFindRowKey === `ph:${segmentKey}`) {
      setFindFoldFlashSegment(segmentKey);
    }
    // 任务 857: 用户主动展开任一块头 = 撤回「收起全部」意图，后续新块回到
    // 默认规则（运行中自动展开）；单块收起不升级为全局意图。
    if (open) setTranscriptCollapseIntent(resolvedSessionKey, false);
    setFolds((previous) => {
      const next = foldMapWithToggle(previous, segmentKey, open);
      const entry = next.get(segmentKey);
      if (entry) writeTranscriptFoldOverride(resolvedSessionKey, segmentKey, entry);
      return next;
    });
  });
  const handleReasoningManualOpen = useTranscriptCommand((segmentKey: string) => {
    beginStructural("display-change");
    const active = segmentStates.find((segment) => segment.key === segmentKey)?.hasRunningWork ?? false;
    setFolds((previous) => {
      const next = foldMapWithReasoningOpen(previous, segmentKey, active);
      const entry = next.get(segmentKey);
      if (entry) writeTranscriptFoldOverride(resolvedSessionKey, segmentKey, entry);
      return next;
    });
  });
  // Task 269 B: "collapse all work processes" — the composer's chevron button
  // reaches the transcript through this window event (the two are not in a
  // parent/child relation; the session-experience event is the existing
  // convention). userOverridden=true is load-bearing: without it the running
  // branch of the next reconcile tick would re-open every fold (the R3
  // deliberate-open semantics would undo the collapse a moment later). The
  // B-layer component states need no individual clearing: they are invisible
  // once the header is closed and re-derive from presentation on next open.
  const handleCollapseAll = useTranscriptCommand(() => {
    beginStructural("display-change");
    // 任务 857: 把「全部收起」记成会话级意图——本次写入只覆盖当时已存在的
    // segment，之后流式到达的新 segment（新回合/新过程段）靠这张表按意图
    // 收起，直到用户主动展开（点开块头 / 全部展开 / 切显示档）。
    setTranscriptCollapseIntent(resolvedSessionKey, true);
    setFolds((previous) => {
      const next = new Map(previous);
      for (const segment of segmentStates) {
        next.set(segment.key, {
          open: false,
          userOverridden: true,
          running: segment.hasRunningWork,
          keepReasoningExpanded: segment.keepReasoningExpanded,
        });
      }
      replaceTranscriptFoldOverrides(resolvedSessionKey, next);
      return next;
    });
  });
  // 任务 463：与收起对偶的「全部展开」。userOverridden=true 同样是承重件：
  // 没有它，运行中的 reconcile tick 会把刚展开的块按默认规则改回去。
  const handleExpandAll = useTranscriptCommand(() => {
    beginStructural("display-change");
    // 任务 857: 全部展开即撤回收起意图，新块恢复默认规则。
    setTranscriptCollapseIntent(resolvedSessionKey, false);
    setFolds((previous) => {
      const next = new Map(previous);
      for (const segment of segmentStates) {
        next.set(segment.key, {
          open: true,
          userOverridden: true,
          running: segment.hasRunningWork,
          keepReasoningExpanded: segment.keepReasoningExpanded,
        });
      }
      replaceTranscriptFoldOverrides(resolvedSessionKey, next);
      return next;
    });
  });
  useEffect(() => {
    const onCollapseAll = () => handleCollapseAll();
    const onExpandAll = () => handleExpandAll();
    window.addEventListener("reasonix:collapse-all-folds", onCollapseAll);
    window.addEventListener("reasonix:expand-all-folds", onExpandAll);
    return () => {
      window.removeEventListener("reasonix:collapse-all-folds", onCollapseAll);
      window.removeEventListener("reasonix:expand-all-folds", onExpandAll);
    };
  }, [handleCollapseAll, handleExpandAll]);
  const renderRow = useTranscriptRowRenderer({
    tabId, checkpoints, subcallsByParent, running, actionPending,
    rewindDisabled, turnStartAt, lastTurn,
    onFoldToggle: handleFoldToggle, onFoldRefClick: jumpToFoldSegment, onReasoningManualOpen: handleReasoningManualOpen,
    reasoningFoldIntent, onReasoningFoldIntent,
    onPrompt, onDeliveryContinue, onAcceptDelivery, onOpenChanges, onOpenVerification, onConsolidateRecovery,
    onViewVersions, onEditPrompt, onResendPrompt, onSendVisibleOnly, onRewind,
  });

  const jumpToLoadedQuestion = useTranscriptCommand((question: QuestionAnchor) => {
    const block = blocks.find((candidate) => candidate.questionAnchor === `u:${question.id}`);
    if (!block) return false;
    document.getSelection()?.removeAllRanges();
    clearSelection("question-navigation");
    setActiveQuestion(question.turn);
    viewportRef.current?.mountBlock(block.key);
    return jumpToBlock(block.key);
  });
  const questionNavigatorRef = useRef<TranscriptQuestionNavigatorHandle>(null);
  // tl2657: bottom anchor — when the resident window sits mid-session (after a
  // cross-page direct jump), "jump to bottom" must load the latest page
  // (question-jump-latest replace) and then follow the tail; when the window
  // already ends at the newest turn it stays the kernel's scrollToBottom.
  const handleJumpBottom = useTranscriptCommand(() => {
    const lastLoaded = questions[questions.length - 1];
    if (onLoadOlderHistory && totalQuestions > 0 && lastLoaded && lastLoaded.turn + 1 < totalQuestions) {
      void Promise.resolve(onLoadOlderHistory(undefined, "question-jump-latest")).then(() => scrollToBottom());
      return;
    }
    scrollToBottom();
  });
  // tl2657: on-demand excerpt for a hovered question outside the resident
  // window — a read-only small slice through the store singleton; it never
  // commits into the resident window, so browsing never moves the viewport.
  const handleQuestionPreviewTurn = useCallback((turn: number): Promise<QuestionTurnPreview | undefined> => {
    if (!tabId) return Promise.resolve(undefined);
    return getTranscriptStore().previewTurnSnapshot(tabId, props.historySessionPath ?? resolvedSessionKey, turn);
  }, [props.historySessionPath, resolvedSessionKey, tabId]);
  const history = useMemo(() => new TranscriptHistoryRequest(transcriptKernel), [transcriptKernel]);
  // 任务 448 收尾（445 调研 §1.5-2）：组件层拒绝此前零日志，装机取证只能靠
  // `history.older-request` 缺席反推。转换式留痕：同一原因连续拒绝只记首条，
  // 翻回允许后重置——4MB 滚动日志装不下每滚动帧一条（frontendLog 纪律）。
  const reportOlderGateBlock = useRef<ReturnType<typeof createOlderHistoryGateLogger> | null>(null);
  if (!reportOlderGateBlock.current) {
    reportOlderGateBlock.current = createOlderHistoryGateLogger((message, detail) => reportFrontendLog("history-paging", message, detail, "info"));
  }
  const requestOlder = useTranscriptCommand((turn?: number, trigger: HistoryLoadTrigger = "viewport-user") => {
    // 任务 448（384 收尾）：闸只剩 hasOlder + loading 两态，与 controller 层同口径。
    // 旧代码在这里还有 `|| running` —— 会话跑着时滚动到顶、按钮、横条跳转全部静默
    // 拒绝（零日志），把 384 在 controller 层的解锁挡在了组件层之后（445 调研 §2.3）。
    if (!onLoadOlderHistory || !canRequestOlderHistory({ hasOlderHistory, loadingOlderHistory })) {
      reportOlderGateBlock.current?.(
        onLoadOlderHistory ? explainOlderHistoryGate({ hasOlderHistory, loadingOlderHistory }) : { allowed: false },
        trigger,
      );
      return Promise.resolve(false);
    }
    reportOlderGateBlock.current?.({ allowed: true }, trigger);
    if (trigger !== "question-jump" && trigger !== "retry") beginStructural("prepend");
    return history.load(() => onLoadOlderHistory(turn, trigger));
  });
  // Assigned during render so the kernel's wheel/key handlers always call the gate
  // the button above uses: the switch widens where the trigger comes from, never
  // which loads are allowed.
  requestOlderAtTopRef.current = () => void requestOlder(undefined, "viewport-user");
  const retry = useTranscriptCommand(() => {
    if (questionNavigatorRef.current) questionNavigatorRef.current.retry();
    else void requestOlder(undefined, "retry");
  });
  useEffect(() => {
    if (rewindSignal <= 0) return;
    const last = questions[questions.length - 1];
    if (last) jumpToLoadedQuestion(last);
  }, [jumpToLoadedQuestion, questions, rewindSignal]);

  const handleScroll = useTranscriptCommand(() => {
    const towardHistory = onScroll();
    if (towardHistory === null) return;
    scheduleActiveQuestionSync();
    const element = scrollRef.current;
    // 任务 448（B1 预取）：到顶 64px 改为两个视口（`olderHistoryTriggerPx`），
    // 读者抵达边界前一页已在本地；请求侧的 in-flight 复用与 loading 闸照旧单飞。
    if (towardHistory && element && element.scrollTop <= olderHistoryTriggerPx(element.clientHeight)) void requestOlder(undefined, "viewport-user");
  });

  const setScroller = useMemo(() => composeDomRef(setKernelScroller, entranceRef), [setKernelScroller, entranceRef]);
  const previousFooterHeight = useRef(footerHeight);
  useLayoutEffect(() => {
    if (previousFooterHeight.current === footerHeight) return;
    previousFooterHeight.current = footerHeight;
    beginStructural("composer-resize");
    commitViewportGeometry();
  }, [footerHeight, beginStructural, commitViewportGeometry]);

  useEffect(() => {
    acquireMarkdownWorkerClient();
    return () => releaseMarkdownWorkerClient();
  }, []);
  useEffect(() => {
    const parent = scrollElement;
    if (!parent) return;
    return attachNestedScrollHandoff({
      parent,
      onParentScrollIntent: () => onWheelCapture(),
      writeParentOffset: (top) => writeOffset("nested-scroll", top),
    }).detach;
  }, [onWheelCapture, scrollElement, writeOffset]);
  useEffect(() => {
    recordFrontendDiagnostic("transcript", "transcript.surface", {
      generation: transcriptKernel.generation,
      completedBlocks: projection.completedBlocks.length,
      renderMode,
    });
  }, [projection.completedBlocks.length, renderMode, surfaceKey, transcriptKernel.generation]);
  // Task 125: first-frame + geometry-measure. The clock starts when a surface
  // with content appears (covers startup and tab switch) and stops on the
  // kernel's post-paint callback, which is the same gate the paint-ready
  // receipt uses. Overhead outside the window is one key compare per render.
  const frameSurfaceRef = useRef("");
  useEffect(() => {
    if (empty || hydrating) {
      frameSurfaceRef.current = "";
      return;
    }
    if (frameSurfaceRef.current === surfaceKey) return;
    frameSurfaceRef.current = surfaceKey;
    beginSurfaceFrame(surfaceKey);
    return transcriptKernel.afterCurrentGenerationPaint(() => {
      if (frameSurfaceRef.current !== surfaceKey) return;
      frameSurfaceRef.current = "";
      if (tabId) completeSurfaceFrame(tabId, surfaceKey);
    });
  }, [empty, hydrating, surfaceKey, tabId, transcriptKernel]);
  useEffect(() => {
    if (!surfaceCommitToken || !onSurfacePaintReady || hydrating) return;
    const commitKey = `${transcriptKernel.generation}:${surfaceCommitToken}`;
    if (committedSurfaceRef.current === commitKey) return;
    return transcriptKernel.afterCurrentGenerationPaint(() => {
      const geometry = snapshot();
      if (!geometry || (!empty && geometry.visibleBlocks.length === 0)) return;
      if (committedSurfaceRef.current === commitKey) return;
      committedSurfaceRef.current = commitKey;
      // Fork (#9567): the remounted surface could park wherever its first paint
      // landed. It used to fix that with an unconditional
      // setScrollMode("tail-follow") + scrollToBottom() — a third restore chain
      // that overrode the kernel's verdict and dragged reader-parked sessions
      // to the bottom (1196 forms 2/3). tl 1204 collapsed every landing onto
      // the kernel authority: ask it to land (tail → bottom, block → the
      // reader's anchored position); the paint-ready receipt keeps its
      // navigation-handshake duty unchanged.
      restoreLanding();
      onSurfacePaintReady(surfaceCommitToken, safeMode ? "degraded" : "ready");
    });
  }, [empty, hydrating, restoreLanding, safeMode, snapshot, onSurfacePaintReady, projection, surfaceCommitToken, transcriptKernel]);
  // tl 1204 (restoring chain a, hydrate leg): when a full reload finishes
  // (resident-stale fetch swaps placeholder content for the real history), the
  // real blocks are mounted by layout-effect time but NOT yet painted. Landing
  // here — synchronously, before the browser paints — is what makes "should be
  // at the bottom" read as "first frame already at the bottom" (1196 form 2:
  // the visible top-to-bottom scroll). The kernel authority decides where to
  // land: tail → bottom, reader → its anchored block. Once per surface.
  const landedSurfaceRef = useRef("");
  // tl 1341: the deferred switch-back tail landing (hook layer) needs a
  // pre-paint retry on the commits where the incoming surface's real extent
  // becomes measurable: the hydrate-complete frame (real history replaces the
  // placeholder) and the geometry commits that re-render this component
  // (streaming batches, layout revisions). Once per settled surface — the
  // authority itself no-ops once the landing is discharged, and a reader
  // anchor never reaches this chain (the hook only defers tail restores).
  const tailRetrySurfaceRef = useRef("");
  useLayoutEffect(() => {
    if (empty) return;
    if (hydrating) {
      landedSurfaceRef.current = "";
      tailRetrySurfaceRef.current = "";
      return;
    }
    if (landedSurfaceRef.current !== surfaceKey) {
      landedSurfaceRef.current = surfaceKey;
      restoreLanding();
      return;
    }
    if (tailRetrySurfaceRef.current === surfaceKey) return;
    tailRetrySurfaceRef.current = surfaceKey;
    restoreLanding();
  }, [empty, hydrating, projection.completedBlocks.length, restoreLanding, surfaceKey]);
  // 任务874: transcript 空白哨兵 + 有界自恢复。2026-10-13 19:10 实录：大会话
  // reset 重建后 items 已在 state，视口可见块却为 0（渲染层丢失）；kernel 的
  // blank-viewport anomaly 只重观察一次且不落 desktop.log，空白持续到用户重开
  // 窗口。本哨兵独立于渲染事件轮询（丢面后可能再无重渲染来触发 kernel 观察）：
  // 内容行已挂载但连续多次检查可见块为 0 → 先落日志（事故后可查），再重提交
  // 几何并按 #9567 同款收尾强制回底；恢复次数有上限，用尽后补一条升级日志，
  // 不做无限循环。空白视口里没有读者，回底不会打断任何人。
  const blankSentinelRef = useRef(blankSentinelState(""));
  const blankContentRef = useRef({ rows: 0, blocks: 0 });
  blankContentRef.current = { rows: allRows.length, blocks: projection.completedBlocks.length };
  useEffect(() => {
    if (empty || hydrating || !scrollElement) {
      blankSentinelRef.current = blankSentinelState("");
      return;
    }
    blankSentinelRef.current = rollBlankSentinelSurface(blankSentinelRef.current, surfaceKey);
    let cancelled = false;
    const check = () => {
      if (cancelled || document.hidden) return;
      const geometry = snapshot();
      if (!geometry) return;
      const content = blankContentRef.current;
      const verdict = assessTranscriptBlank(
        blankSentinelRef.current,
        {
          scrollTop: geometry.scrollTop,
          scrollHeight: geometry.scrollHeight,
          clientHeight: geometry.clientHeight,
          visibleBlockCount: geometry.visibleBlocks.length,
        },
        content.rows,
      );
      blankSentinelRef.current = verdict.state;
      if (verdict.shouldRecover) {
        reportFrontendLog(
          "session-monitor",
          "transcript blank sentinel",
          `tab=${tabId ?? ""} rows=${content.rows} blocks=${content.blocks}`
            + ` scrollHeight=${Math.round(geometry.scrollHeight)} clientHeight=${Math.round(geometry.clientHeight)}`
            + ` scrollTop=${Math.round(geometry.scrollTop)} attempt=${verdict.state.recoveries}/${TRANSCRIPT_BLANK_RECOVERY_LIMIT}`,
          "warn",
        );
        beginStructural("display-change");
        commitViewportGeometry();
        setScrollMode("tail-follow");
        scrollToBottom();
      } else if (verdict.shouldReportExhausted) {
        reportFrontendLog(
          "session-monitor",
          "transcript blank recovery exhausted",
          `tab=${tabId ?? ""} rows=${content.rows} blocks=${content.blocks} attempts=${TRANSCRIPT_BLANK_RECOVERY_LIMIT}`,
          "warn",
        );
      }
    };
    const timer = window.setInterval(check, TRANSCRIPT_BLANK_CHECK_INTERVAL_MS);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [beginStructural, commitViewportGeometry, empty, hydrating, scrollElement, scrollToBottom, setScrollMode, snapshot, surfaceKey, tabId]);
  const autoFillRef = useRef({ surface: "", pages: 0 });
  useEffect(() => {
    if (autoFillRef.current.surface !== surfaceKey) autoFillRef.current = { surface: surfaceKey, pages: 0 };
    // 任务 448（B2+B3）：自动填充的闸与滚动/按钮同口径 —— `running` 不再停摆
    // （384 收尾），`olderHistoryError` 也不再是永久死锁（zcode 借鉴：失败不进
    // error 态）。失败后 loading 翻回 false 触发本 effect 重跑，于是下一轮直接
    // 重试；预算仍是每 surface 最多 3 页，绝不会无限重发。
    if (hydrating || !canRequestOlderHistory({ hasOlderHistory, loadingOlderHistory }) || autoFillRef.current.pages >= 3) return;
    return transcriptKernel.afterCurrentGenerationPaint(() => {
      const geometry = snapshot();
      if (!geometry || geometry.clientHeight <= 0 || geometry.scrollHeight > geometry.clientHeight + 4) return;
      autoFillRef.current.pages += 1;
      void requestOlder(undefined, "auto-fill");
    });
  }, [hasOlderHistory, hydrating, snapshot, loadingOlderHistory, projection.completedBlocks.length, requestOlder, surfaceKey, transcriptKernel]);

  const showQuestionNav = questionNavigator && totalQuestions >= QUESTION_NAV_MIN_COUNT;
  const selectionSnapshot = useSyncExternalStore(transcriptSelectionStore.subscribe, transcriptSelectionStore.getSnapshot, transcriptSelectionStore.getSnapshot);
  const protectedBlockKeys = useMemo(() => {
    const keys = new Set<string>();
    if (transcriptKernel.anchor.kind === "block") keys.add(transcriptKernel.anchor.blockKey);
    const endpoints = selectionSnapshot.mode.startsWith("logical")
      ? [selectionSnapshot.anchor?.rowKey, selectionSnapshot.focus?.rowKey]
      : [];
    for (const block of blocks) {
      if (block.rows.some((row) => endpoints.includes(row.key))) keys.add(block.key);
    }
    return keys;
  }, [blocks, selectionSnapshot, transcriptKernel.anchor]);
  const jumpBottomVisible = Boolean(
    !isAtBottom
      && scrollElement
      && hasTranscriptScrollableRange(scrollElement),
  );

  return (
    <InvocationMetadataContext.Provider value={invocationMetadata}>
    <MarkdownImageTabContext.Provider value={tabId ?? ""}>
    <MarkdownImageViewerContext.Provider value={openMarkdownImageViewer}>
    <TranscriptLayoutIntentProvider value={() => { beginStructural("display-change"); }}>
    <TranscriptScrollWriteProvider value={writeOffset}>
    <TranscriptFindContext.Provider value={findHighlight}>
      <HeartbeatReceiptScope session={tabId && `${tabId}:${surfaceKey}`}>
      <TranscriptRowRendererProvider renderRow={renderRow}>
      <div className="transcript-shell" aria-busy={loadingOlderHistory || undefined} data-protected-blocks={protectedBlockKeys.size} data-finalize-stall={finalizeStall ? "true" : undefined}>
        {tabId && <Suspense fallback={null}><ToolRecoveryPanel key={resolvedSessionKey} tabId={tabId} sessionKey={resolvedSessionKey} running={running} refreshKey={items.length} /></Suspense>}
        {empty ? (
          <div className="transcript transcript--empty" ref={setScroller} aria-busy={hydrating || undefined}>
            {hydrating ? <div className="transcript__loading" role="status" aria-live="polite"><Loader2 className="transcript__loading-icon" aria-hidden="true" /><span>{t("common.loading")}</span></div>
              : <Welcome onPrompt={onPrompt} variant={welcomeVariant} />}
          </div>
        ) : (
          <SubagentLiveContext.Provider value={subagentLiveContext}>
          <LiveStreamContext.Provider value={live}>
            <div
              ref={setScroller}
              className="transcript"
              data-transcript-hydrating={hydrating ? "true" : "false"}
              data-transcript-generation={transcriptKernel.generation}
              data-transcript-intent={intent}
              data-transcript-row-count={allRows.length}
              data-transcript-block-count={blocks.length}
              data-scroll-mode={selectionSnapshot.mode !== "none" ? "selection" : intent === "tail" ? "tail-follow" : "manual"}
              onScroll={handleScroll}
              onWheelCapture={() => onWheelCapture()}
              onTouchStartCapture={() => onTouchStartCapture()}
              onTouchEndCapture={() => onTouchEndCapture()}
              onTouchCancelCapture={() => onTouchEndCapture()}
              onKeyDownCapture={onKeyDownCapture}
              onPointerDownCapture={(event) => {
                onPointerDownCapture(event);
                onSelectionPointerDown(event);
              }}
              onMouseDownCapture={onPointerDownCapture}
            >
              <TranscriptViewport
                key={surfaceKey}
                ref={viewportRef}
                projection={projection}
                mode={renderMode}
                tabId={tabId}
                scrollElement={scrollElement}
                loadingOlderHistory={loadingOlderHistory}
                olderHistoryError={olderHistoryError}
                olderHistoryExhausted={olderHistoryExhausted}
                onRetryOlderHistory={retry}
                onLoadOlder={onLoadOlderHistory ? () => void requestOlder(undefined, "viewport-user") : undefined}
                onGeometryWillChange={beginAnchorRestore}
                onGeometryChange={commitViewportGeometry}
                kernel={transcriptKernel}
                protectedBlockKeys={protectedBlockKeys}
                running={running}
                turnStartAt={turnStartAt}
              />
            </div>
          </LiveStreamContext.Provider>
          </SubagentLiveContext.Provider>
        )}
        {!empty && showQuestionNav && <Suspense fallback={null}><TranscriptQuestionNavigator key={resolvedSessionKey} ref={questionNavigatorRef} kernel={transcriptKernel}
          requestOlder={requestOlder} loadingOlderHistory={loadingOlderHistory} loadedByTurn={loadedByTurn}
          jump={jumpToLoadedQuestion} questions={questions} totalQuestions={totalQuestions} activeTurn={activeQuestion}
          onJumpBottom={handleJumpBottom} hasOlderHistory={hasOlderHistory} onPreviewTurn={handleQuestionPreviewTurn} /></Suspense>}
      {showQuestionNav && (
        <Suspense fallback={null}>
          <QuestionSearchPanel
            open={Boolean(questionSearchOpen)}
            onClose={() => onCloseQuestionSearch?.()}
            questions={questions}
            totalQuestions={totalQuestions}
            onJump={jumpToLoadedQuestion}
            hasOlderHistory={hasOlderHistory}
            loadingOlderHistory={loadingOlderHistory}
            onReachTop={onLoadOlderHistory ? () => void requestOlder(undefined, "viewport-user") : undefined}
          />
        </Suspense>
      )}
        {findOpen && <Suspense fallback={null}><HistoryFindBar
          open={findOpen}
          tabId={tabId} path={props.historySessionPath ?? ""}
          enabled={hasOlderHistory && !!onLoadOlderHistory} surface={surfaceKey}
          kernel={transcriptKernel} requestOlder={requestOlder}
          blocks={blocks} localHits={findResult.hits} selectIndex={setFindCursor}
          jump={jumpToFindHit}
          jumpTurn={turn => {
            const question = loadedByTurn.get(turn - 1);
            return !!question && jumpToLoadedQuestion(question);
          }}
          query={findQuery} onQueryChange={setFindQuery}
          activeIndex={activeFindIndex + 1} matchCount={findResult.hits.length}
          capped={findResult.capped} noMatches={findNoMatches}
          onPrev={() => stepFind(-1)} onNext={() => stepFind(1)}
          onClose={() => onCloseFind?.()} focusSignal={findPulse}
        /></Suspense>}
        {!empty && <button type="button" className="transcript__jump-bottom" hidden={!jumpBottomVisible} onClick={() => { endStaleGesture(); scrollToBottom(); }} aria-label={t("transcript.jumpToBottom")} title={t("transcript.jumpToBottom")}><ArrowDown size={18} strokeWidth={2.2} aria-hidden="true" /></button>}
        {FrontendDiagnosticsPanel && <Suspense fallback={null}><FrontendDiagnosticsPanel scrollElement={scrollElement} totalRows={allRows.length} /></Suspense>}
        <Suspense fallback={null}>
          <ImageViewer
            open={markdownViewer.open}
            imageUrl={markdownViewer.url}
            imageName={markdownViewer.name || undefined}
            onClose={closeMarkdownImageViewer}
          />
        </Suspense>
      </div>
      </TranscriptRowRendererProvider>
      </HeartbeatReceiptScope>
    </TranscriptFindContext.Provider>
    </TranscriptScrollWriteProvider>
    </TranscriptLayoutIntentProvider>
    </MarkdownImageViewerContext.Provider>
    </MarkdownImageTabContext.Provider>
    </InvocationMetadataContext.Provider>
  );
});
