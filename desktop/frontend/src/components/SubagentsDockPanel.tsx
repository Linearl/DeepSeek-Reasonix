import { lazy, memo, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { CSSProperties, KeyboardEvent as ReactKeyboardEvent, PointerEvent as ReactPointerEvent, ReactNode } from "react";
import { createPortal } from "react-dom";
import {
  ArrowLeft,
  Ban,
  CheckCircle2,
  ChevronRight,
  CircleAlert,
  CircleDashed,
  ExternalLink,
  FoldHorizontal,
  HeartPulse,
  LoaderCircle,
  Maximize2,
  Play,
  Square,
  TerminalSquare,
  UnfoldHorizontal,
  X,
} from "lucide-react";
import { useT, type DictKey } from "../lib/i18n";
import { formatDurationLabel } from "../lib/durationFormat";
import { loadOptionalLayoutSize } from "../lib/layoutPreferences";
import { createRafResizeUpdater } from "../lib/resizeDrag";
import {
  clampSubagentsSplitListWidth,
  saveSubagentsSplitListWidth,
  SUBAGENTS_SPLIT_LIST_DEFAULT_WIDTH,
  SUBAGENTS_SPLIT_LIST_MAX_WIDTH,
  SUBAGENTS_SPLIT_LIST_MIN_WIDTH,
  useLayoutStore,
} from "../store/layout";
import { Tooltip } from "./Tooltip";
import { BashJobOutputDetail, jobStatusLabel } from "./BashJobOutputDetail";
import { historyMessagesToItems, type Item } from "../lib/useController";
import { labFlagEnabled } from "../lib/labFlags";
import { useReasoningScrollFollow } from "../lib/useReasoningScrollFollow";
import {
  appendSubagentLiveItem,
  formatSubagentTps,
  resolveSubagentLiveStream,
  resolveSubagentTps,
  type SubagentLiveProgressMap,
} from "../lib/subagentLiveStream";
import { subjectOf } from "../lib/tools";
import { formatToolArgChars, toolCallArgsDetailText, toolCallArgsState, toolCallSummaryLine } from "../lib/toolCallSummary";
import type { MainTurnToolExec } from "../lib/mainTurnTool";
import type { HistoryMessage, JobOutputView, JobView } from "../lib/types";
import {
  SUBAGENT_DIRECTORY_PAGE_SIZE,
  SUBAGENTS_PERSISTED_POLL_MS,
  enrichRunningSubagentsWithLiveProgress,
  isBareSubagentToolName,
  isSubagentEntrySilent,
  mergeEndedSubagentRecords,
  mergePersistedRunningSubagents,
  mergeRegistryRunningSubagents,
  sidecarOnlyRunningEntries,
  subagentChildTools,
  subagentSilenceMs,
  type SubagentDirectory,
  type SubagentDirectoryEntry,
  type SubagentDirectoryItem,
} from "../lib/subagentDirectory";
import type { SubagentArtifactView, SubagentSendReceiptView } from "../lib/types";
import { runningWorkflowRuns, workflowRunRowView, attributeWorkflowChildren, endedWorkflowRunStateKey, type WorkflowRunRowView } from "../lib/workflowRunRows";
import type { WireWorkflowRun } from "../lib/workflowTypes";

// 任务440: the dock detail's live transcript loads lazily — the same pattern
// as the capsule detail, and the chunk is already in the bundle (main
// transcript).
const LazyTranscript = lazy(async () => ({ default: (await import("./Transcript")).Transcript }));

// 任务440 (as amended by tl1202, then tl1537): transcript read states for the
// dock detail view. loading/failed/empty mirror the capsule history view.
// tl1202 restricted reads to ENDED entries because the transcript was written
// only on completion; tl1537 gives ordinary dispatches the same mid-run
// autosave the workflow nodes already have (write side: internal/agent
// subagent_transcript_autosave.go), so a RUNNING entry now follows the same
// read bridge — already-written work renders live. Before the first snapshot
// lands, a not-yet-saved error degrades to the pending note (not the red
// failure the raw 1202 bug shipped), with the tl1387fe memory projection
// (childTools) standing in as the zero-delay channel. A failed read offers a
// manual retry (tl1202); ended entries still read once (the transcript is
// final).
interface DockLiveTranscriptState {
  loading: boolean;
  failed: boolean;
  messages: HistoryMessage[];
}

const EMPTY_DOCK_LIVE: DockLiveTranscriptState = { loading: false, failed: false, messages: [] };

// tl1537: running-entry follow cadence. Polling (not event-driven) for the
// same reason the workflow node trace polls (tl1434): the read bridge returns
// the full projection each call, so a re-pull IS the increment — zero new
// interfaces, zero new event contracts. The value mirrors the backend
// snapshot interval (1.5s) with headroom.
export let SUBAGENT_DOCK_LIVE_POLL_MS = 2000;
// 测试缝：仅测试缩短节奏（与 Go 侧 subagentTranscriptAutosaveInterval 同一口径）；
// 生产代码不得调用。
export function setDockLivePollMsForTests(ms: number): void {
  SUBAGENT_DOCK_LIVE_POLL_MS = ms;
}

// 后端「transcript 尚未落盘」哨兵短语（desktop 桥的文件缺失错误文案，与
// WorkflowPanel 的 TRANSCRIPT_PENDING_MARKER 同一稳定短语）：运行中读出它
// 说明首快照还没落，显示 pending note 而非失败态。
const TRANSCRIPT_PENDING_MARKER = "has not been saved yet";

function isTranscriptPending(err: unknown): boolean {
  return String(err).includes(TRANSCRIPT_PENDING_MARKER);
}

// tl1387 三轮（刀1）: stable empty map for the inline live-tools projection —
// the 备用视图 (no transcriptItems) and the no-running-entries states share
// this identity so every DirectoryRow's liveTools prop stays undefined and
// those rows render byte-for-byte the pre-刀1 shape.
const EMPTY_LIVE_TOOLS_MAP: ReadonlyMap<string, SubagentDirectoryItem[]> = new Map();

// Task 495: right-dock "子代理" tab body, modeled on the zcode subagent
// directory (SubagentDirectorySidePane): a running section and an ended
// section, rows folded by default, click expands a small inline detail —
// plus the 20-per-page reveal on the ended list. The data source is the
// session transcript itself (lib/subagentDirectory), so nothing here fetches.
//
// Task 507 dual state (experimental_subagent_detail):
// - off (default, plan C): the row click keeps the exact 495 inline preview
//   expansion, plus the optional widen/narrow dock-width toolbar;
// - on (plan A): a row click switches the dock body to a read-only detail
//   view with a back button. Hard boundary: subagents have no input pipeline
//   (task.go: "fail with a precise question instead of guessing"), so the
//   detail view renders no input surface and says so. The selection lives in
//   component state only — nothing is persisted, a restart lands back on the
//   list (the progress preview itself is never on disk).

// tl1664: the row title chain — dispatch subject, then the args-derived
// one-liner, then a resolved name, then a NON-bare tool/profile name. A bare
// name ("task") identifies nothing, so it yields "" and the row renders the
// unnamed fallback (「子代理 · <start time>」) instead of a column of
// identical titles.
function rowTitle(entry: SubagentDirectoryEntry): string {
  const item = entry.item;
  const named = item.subject || subjectOf(item.name, item.args) || item.resolvedName;
  if (named) return named;
  return isBareSubagentToolName(item.name) ? "" : item.name;
}

// tl1664: the unnamed fallback — the start clock when known, a bare
// "subagent" otherwise. Never fabricated detail: just a distinguishable
// identity for rows that carry no label at all.
function rowTitleFallback(entry: SubagentDirectoryEntry, t: ReturnType<typeof useT>): string {
  const clock = entryStartedClock(entry);
  return clock ? t("subagentPanel.unnamedAt", { time: clock }) : t("subagentPanel.unnamed");
}

// tl1677 缺陷④: 状态单一生真源。运行行的「现在相位」是活状态（running/
// reasoning/tool/…）；已结束行只剩终局——status 是唯一权威。此前任何行只要
// 残留一个 phase 就优先显示，而 tool_result 只翻转 status 不清 progress 相位
// （useController tool_result 分支），一张已结束卡残留最后一个运行中相位就在
// 「已结束」组里读「运行中」。非运行行一律走 status 映射。
function statusLabelKey(entry: SubagentDirectoryEntry): DictKey {
  if (entry.running && entry.phase) return `subagent.phase.${entry.phase}` as DictKey;
  switch (entry.status) {
    case "done": return "subagent.phase.completed";
    case "error": return "subagent.phase.failed";
    case "stopped": return "subagent.phase.cancelled";
    default: return "subagent.phase.running";
  }
}

function StatusIcon({ entry }: { entry: SubagentDirectoryEntry }) {
  if (entry.running) return <LoaderCircle size={13} aria-hidden="true" className="subagents-panel__spin" />;
  const terminal = entry.phase ?? entry.status;
  if (terminal === "failed" || terminal === "error" || terminal === "partial") {
    return <CircleAlert size={13} aria-hidden="true" className="subagents-panel__icon subagents-panel__icon--failed" />;
  }
  if (terminal === "cancelled" || terminal === "stopped") {
    return <Ban size={13} aria-hidden="true" className="subagents-panel__icon subagents-panel__icon--cancelled" />;
  }
  if (terminal === "queued") {
    return <CircleDashed size={13} aria-hidden="true" className="subagents-panel__icon" />;
  }
  return <CheckCircle2 size={13} aria-hidden="true" className="subagents-panel__icon subagents-panel__icon--done" />;
}

// tl1677 缺陷②: 运行行的时长接墙钟——节点事件之间的间隙里 durationMs 冻结
// 在最后一次进度推送（用户读作「进度不实时」）。有 startedAt 的运行行按面板
// 墙钟（now，15s 一跳）实时折算；终态行保持定值（起止差），缺 startedAt 的
// 运行行退回静态投影（不伪造起点）。
function entryDurationSeconds(entry: SubagentDirectoryEntry, now?: number): number {
  const progress = entry.item.subagentProgress;
  if (entry.running && now !== undefined && entry.item.startedAt) {
    return Math.max(0, Math.round((now - entry.item.startedAt) / 1000));
  }
  return Math.round((progress?.durationMs ?? entry.item.durationMs ?? 0) / 1000);
}

function entryStartedClock(entry: SubagentDirectoryEntry): string {
  return entry.item.startedAt
    ? new Date(entry.item.startedAt).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })
    : "";
}

// tl1361: one glyph per child-tool status — the same visual language the
// directory rows use (spin while running, check when done, alert on error).
function ChildToolGlyph({ status }: { status: SubagentDirectoryItem["status"] }) {
  switch (status) {
    case "running":
      return <LoaderCircle size={12} aria-hidden="true" className="subagents-panel__spin" />;
    case "error":
      return <CircleAlert size={12} aria-hidden="true" className="subagents-panel__icon subagents-panel__icon--failed" />;
    case "stopped":
      return <Ban size={12} aria-hidden="true" className="subagents-panel__icon subagents-panel__icon--cancelled" />;
    default:
      return <CheckCircle2 size={12} aria-hidden="true" className="subagents-panel__icon subagents-panel__icon--done" />;
  }
}

// tl1477: one child tool call = a single-line summary (tool name + key params)
// that expands into a READ-ONLY detail block (args JSON / output / error).
// Truncation discipline: params are only extracted from COMPLETE args JSON —
// a half-streamed JSON payload never yields "values" (半截 JSON 不猜默认值):
// the row shows an explicit truncation badge and the detail prints the raw
// text verbatim; a still-streaming call (argChars only) shows a receiving
// note instead of pretending the args exist.
// tl1677 缺陷③: 详情面的 preview/summary 大文本块（任务书/启动消息一族的
// 无上限 pre）曾把整列撑爆——转录回放与列表被顶出可视区。改造：块内 clamp
// （默认 6 行 + 渐隐），「展开全文」走 portal 悬浮卡（fixed、带遮罩、点外
// 关闭）——全文可读且不再占据面板流式空间。
const DETAIL_CLAMP_LINES = 6;
const DETAIL_CLAMP_CHARS = 480;

function shouldClampDetailText(text: string): boolean {
  return text.length > DETAIL_CLAMP_CHARS || text.split("\n").length > DETAIL_CLAMP_LINES;
}

function ClampedDetailText({
  label,
  text,
  tone,
}: {
  label: string;
  text: string;
  tone?: "error";
}) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const clamped = shouldClampDetailText(text);
  return (
    <div
      className={`subagents-panel__detailview-block${tone === "error" ? " subagents-panel__detailview-block--error" : ""}`}
      data-clamped-text={clamped ? "true" : undefined}
    >
      <div className="subagents-panel__detailview-label">{label}</div>
      {clamped ? (
        <>
          <pre className="subagents-panel__detailview-text subagents-panel__detailview-text--clamped">{text}</pre>
          <button
            type="button"
            className="subagents-panel__clamp-toggle"
            data-subagents-clamp-expand="true"
            onClick={() => setOpen(true)}
          >
            <Maximize2 size={11} aria-hidden="true" />
            <span>{t("subagentPanel.expandFull")}</span>
          </button>
          {open && createPortal(
            <div className="subagent-popover-overlay" data-subagents-popover="true" onClick={() => setOpen(false)}>
              <div
                className="subagent-popover"
                role="dialog"
                aria-label={label}
                onClick={(event) => event.stopPropagation()}
              >
                <div className="subagent-popover__head">
                  <span className="subagent-popover__label">{label}</span>
                  <button type="button" className="subagent-popover__close" aria-label={t("subagentPanel.popoverClose")} onClick={() => setOpen(false)}>
                    <X size={12} aria-hidden="true" />
                  </button>
                </div>
                <pre className="subagent-popover__text">{text}</pre>
              </div>
            </div>,
            document.body,
          )}
        </>
      ) : (
        <pre className="subagents-panel__detailview-text">{text}</pre>
      )}
    </div>
  );
}

const ChildToolRow = memo(function ChildToolRow({ tool }: { tool: SubagentDirectoryItem }) {  const t = useT();
  const [open, setOpen] = useState(false);
  const argsState = useMemo(() => toolCallArgsState(tool.args, tool.argChars), [tool.args, tool.argChars]);
  const line = useMemo(() => toolCallSummaryLine(tool), [tool]);
  const argsText = useMemo(() => toolCallArgsDetailText(argsState), [argsState]);
  const receivingLabel = argsState.kind === "receiving"
    ? t("subagentPanel.toolArgsReceiving", { n: formatToolArgChars(argsState.chars ?? 0) })
    : "";
  return (
    <li className="subagents-panel__livetool" data-subagents-livetool-status={tool.status}>
      <button
        type="button"
        className="subagents-panel__livetool-toggle"
        aria-expanded={open}
        onClick={() => setOpen((value) => !value)}
      >
        <ChildToolGlyph status={tool.status} />
        {/* 任务1033 convention: wrap-mode Tooltip carries the full
            label; the row itself stays one ellipsized line. */}
        <Tooltip label={line} wrap>
          <span className="subagents-panel__livetool-subject">{line}</span>
        </Tooltip>
        {argsState.kind === "truncated" && (
          <span className="subagents-panel__livetool-flag" data-subagents-livetool-truncated="true" title={t("subagentPanel.toolArgsTruncated")}>
            <CircleAlert size={11} aria-hidden="true" />
            {t("subagentPanel.toolRowTruncated")}
          </span>
        )}
        {argsState.kind === "receiving" && (
          <span className="subagents-panel__livetool-flag" data-subagents-livetool-receiving="true">{receivingLabel}</span>
        )}
        <ChevronRight size={11} aria-hidden="true" className="subagents-panel__chevron" />
      </button>
      {open && (
        <div className="subagents-panel__livetool-detail" data-subagents-livetool-detail="true">
          {argsState.kind === "truncated" ? (
            <p className="subagents-panel__livetool-note" data-subagents-livetool-truncated="true">{t("subagentPanel.toolArgsTruncated")}</p>
          ) : argsState.kind === "receiving" ? (
            <p className="subagents-panel__livetool-note" data-subagents-livetool-receiving="true">{receivingLabel}</p>
          ) : argsState.kind === "empty" ? (
            <p className="subagents-panel__livetool-note" data-subagents-livetool-empty="true">{t("subagentPanel.toolArgsEmpty")}</p>
          ) : null}
          {argsText ? (
            <>
              <div className="subagents-panel__detailview-label">{t("subagentPanel.toolDetailArgs")}</div>
              <pre className="subagents-panel__livetool-pre">{argsText}</pre>
            </>
          ) : null}
          {tool.output ? (
            <>
              <div className="subagents-panel__detailview-label">{t("subagentPanel.toolDetailOutput")}</div>
              <pre className="subagents-panel__livetool-pre">{tool.output}</pre>
            </>
          ) : null}
          {tool.error ? (
            <>
              <div className="subagents-panel__detailview-label">{t("subagentPanel.toolDetailError")}</div>
              <pre className="subagents-panel__livetool-pre">{tool.error}</pre>
            </>
          ) : null}
        </div>
      )}
    </li>
  );
});

/** One folded row (requirement 495 ①: ended subagents default to the row
 *  state); clicking expands the inline detail — or, under the 507 plan-A
 *  switch, asks the panel to open the read-only detail view.
 *  tl1209: a running row may carry its own terminate button next to the row
 *  body — same per-child cancel the capsule's running rows use; ended rows
 *  never do.
 *  tl1433 四缺口③: `nested` renders the same row indented under its workflow
 *  run row with a 「子代理」 badge — the row keeps every affordance (detail,
 *  inline preview, terminate); only its placement and the badge change. */
const DirectoryRow = memo(function DirectoryRow({
  entry,
  onSelect,
  onTerminate,
  now,
  onContinue,
  nested = false,
  liveTools,
}: {
  entry: SubagentDirectoryEntry;
  onSelect?: () => void;
  /** tl1209: per-child terminate bridge for RUNNING rows (App
   *  CancelSubagentForTab). Absent (or ended) keeps the row byte-for-byte. */
  onTerminate?: (ref: string) => Promise<boolean>;
  /** tl1447: 面板级墙钟（15s 一跳，仅运行行在列时跳）。静默时长随时钟增长，
   *  越阈值出心跳警示徽章；缺省（终态行不传）= 无静默判定，行原样。 */
  now?: number;
  /** tl1447 缺陷②: 「继续」续轮桥（App ContinueSubagentForSession，已绑定
   *  sessionPath）。仅静默越阈的运行行渲染入口；两步确认（先确认后继续）。 */
  onContinue?: (ref: string) => Promise<SubagentSendReceiptView>;
  /** tl1433 四缺口③: placed under a workflow run row (hierarchy view). */
  nested?: boolean;
  /** tl1387 三轮（刀1）: the running child's live tool-call stream, computed
   *  by the panel body (the same lookup the plan-A detail view does — nested
   *  events keyed by the dispatch call id). Rendered in the inline expansion
   *  so the DEFAULT (plan-C) row click shows the work process too. Only
   *  running rows receive it; ended rows and the 备用视图 never do — their
   *  expansion stays byte-for-byte. */
  liveTools?: readonly SubagentDirectoryItem[];
}) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const [terminating, setTerminating] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [continuing, setContinuing] = useState(false);
  const [receipt, setReceipt] = useState<SubagentSendReceiptView | null>(null);
  const [continueError, setContinueError] = useState<string | null>(null);
  const title = rowTitle(entry) || rowTitleFallback(entry, t);
  const summary = entry.item.summary || entry.item.error || "";
  const progress = entry.item.subagentProgress;
  const durationSeconds = entryDurationSeconds(entry, now);
  const startedClock = entryStartedClock(entry);
  const ref = entry.ref;
  const tpsValue = resolveSubagentTps(progress, entry.tps, entry.running);
  const tpsLabel = entry.running ? formatSubagentTps(tpsValue, labFlagEnabled("subagentTps")) : "";
  const rowLiveStream = useMemo(
    () => (open && entry.running ? resolveSubagentLiveStream([], progress, entry.running, `dock-row-${entry.item.id}`) : undefined),
    [open, entry.running, progress, entry.item.id],
  );
  const rowLiveReasoning = open && entry.running ? (rowLiveStream?.reasoning || progress?.reasoning || "") : "";
  const rowLiveText = open && entry.running ? (rowLiveStream?.text || progress?.text || "") : "";
  const [rowLivePreRef, handleRowLiveScroll] = useReasoningScrollFollow<HTMLPreElement>(rowLiveText, open && entry.running && Boolean(rowLiveText));
  const canTerminate = Boolean(onTerminate && ref && entry.running);
  // tl1447 缺陷①: 静默判定只作用于运行行 + 有活跃面的行（lastActivityAt 由
  // 前台登记表权威供给，转录卡经 merge 继承）；时钟缺省 = 永不示警。
  const silent = entry.running && now !== undefined && isSubagentEntrySilent(entry, now);
  const silenceLabel = silent
    ? formatDurationLabel(Math.round(subagentSilenceMs(entry, now ?? 0) / 1000), t)
    : "";
  const canContinue = Boolean(onContinue && ref && silent);
  // 两步确认：第一步只置确认态，4s 无第二步自动回落（误触不留死状态）。
  useEffect(() => {
    if (!confirming) return;
    const timer = window.setTimeout(() => setConfirming(false), 4000);
    return () => window.clearTimeout(timer);
  }, [confirming]);
  const terminate = async () => {
    if (!onTerminate || !ref || terminating) return;
    setTerminating(true);
    try {
      await onTerminate(ref);
    } finally {
      setTerminating(false);
    }
  };
  // 缺陷②: 「继续」= 固定载荷的续轮唤醒（persist-first，回执即落盘）。
  // steered=注入运行轮；queued/parked=排队等 continue_from 续轮送达。
  const sendContinue = async () => {
    if (!onContinue || !ref || continuing) return;
    setContinuing(true);
    setContinueError(null);
    try {
      setReceipt(await onContinue(ref));
    } catch (e) {
      setReceipt(null);
      setContinueError(String((e as Error)?.message ?? e));
    } finally {
      setContinuing(false);
      setConfirming(false);
    }
  };
  const receiptKey: DictKey | null = receipt
    ? receipt.disposition === "steered" ? "composer.capsuleMailSteered"
    : receipt.disposition === "resumed_background" ? "composer.capsuleMailResumed"
    : receipt.disposition === "queued" ? "composer.capsuleMailQueued"
    : receipt.disposition === "parked" ? "composer.capsuleMailParked"
    : "composer.capsuleMailDisabled"
    : null;
  const handleClick = () => {
    if (onSelect) {
      onSelect();
      return;
    }
    setOpen((value) => !value);
  };
  return (
    <li className="subagents-panel__row-wrap" data-wf-child={nested ? ref ?? entry.item.id : undefined}>
      <button
        type="button"
        className={`subagents-panel__row${open ? " subagents-panel__row--open" : ""}`}
        aria-expanded={onSelect ? undefined : open}
        onClick={handleClick}
      >
        <StatusIcon entry={entry} />
        {nested && <span className="subagents-panel__sub-badge">{t("workflowPanel.kind.subagent")}</span>}
        {/* 任务1033: native title clipped long command subjects — wrap-mode
            Tooltip shows the full text on hover instead. */}
        <Tooltip label={title} wrap>
          <span className="subagents-panel__row-title">{title}</span>
        </Tooltip>
        {/* tl1447 缺陷①: 心跳警示徽章——静默越阈即「异常先发声」（行内提示，
            不新增面板不弹窗）；徽章只是提示面，处置走旁边的「继续」/停止。 */}
        {silent && (
          <span className="subagents-panel__silent" data-subagent-silent="true" title={t("subagentPanel.silentBadge", { n: silenceLabel })}>
            <HeartPulse size={11} aria-hidden="true" />
            {t("subagentPanel.silentBadge", { n: silenceLabel })}
          </span>
        )}
        <span className="subagents-panel__row-status" data-subagent-row-tps={tpsLabel ? String(Math.round(tpsValue ?? 0)) : undefined}>
          {t(statusLabelKey(entry))}
          {tpsLabel ? ` · ${tpsLabel}` : ""}
        </span>
        <ChevronRight size={12} aria-hidden="true" className="subagents-panel__chevron" />
      </button>
      {canTerminate && (
        <button
          type="button"
          className="subagents-panel__terminate"
          data-subagent-terminate={ref}
          disabled={terminating}
          aria-label={`${t("status.jobStop")} ${title}`}
          title={`${t("status.jobStop")} ${title}`}
          onClick={() => void terminate()}
        >
          <Square size={10} fill="currentColor" aria-hidden="true" />
        </button>
      )}
      {/* tl1447 缺陷②: 「继续」续轮入口（先确认后继续）。只给静默越阈的
          运行行——正常子代理零打扰（验收⑤）；两步确认防误触。 */}
      {canContinue && (
        confirming ? (
          <button
            type="button"
            className="subagents-panel__continue subagents-panel__continue--confirm"
            data-subagent-confirm-continue={ref}
            disabled={continuing}
            onClick={() => void sendContinue()}
          >
            {continuing ? t("subagentPanel.continueSending") : t("subagentPanel.continueConfirm")}
          </button>
        ) : (
          <button
            type="button"
            className="subagents-panel__continue"
            data-subagent-continue={ref}
            aria-label={`${t("subagentPanel.continueSent")} ${title}`}
            title={t("subagentPanel.continueSent")}
            onClick={() => setConfirming(true)}
          >
            <Play size={10} aria-hidden="true" />
          </button>
        )
      )}
      {(receiptKey !== null || continueError !== null) && (
        <div className="subagents-panel__continue-receipt" role="status" data-subagent-continue-disposition={continueError ? "error" : receipt?.disposition}>
          {continueError !== null
            ? `${t("composer.capsuleMailError")} ${continueError}`
            : receiptKey !== null ? t(receiptKey) : null}
        </div>
      )}
      {open && (
        <div className="subagents-panel__detail">
          {summary ? <p className="subagents-panel__detail-summary">{summary}</p> : null}
          <p className="subagents-panel__detail-meta">
            {startedClock ? <span>{t("subagentPanel.startedAt", { time: startedClock })}</span> : null}
            {durationSeconds > 0 ? <span>{t("subagent.phase.elapsed", { n: formatDurationLabel(durationSeconds, t) })}</span> : null}
            {tpsLabel ? <span data-subagent-row-detail-tps="true">{tpsLabel}</span> : null}
          </p>
          {/* tl1928 live3: running row inline expansion streams live reasoning/text
              from the shared SubagentProgress channel (reusing detailview-block
              classes, zero layout changes; ended rows stay byte-for-byte). */}
          {entry.running && (rowLiveReasoning || rowLiveText) ? (
            <div data-subagents-row-live="true">
              {rowLiveReasoning ? (
                <div className="subagents-panel__detailview-block">
                  <div className="subagents-panel__detailview-label">{t("subagent.preview.reasoning")}</div>
                  <pre className="subagents-panel__detailview-text">{rowLiveReasoning}</pre>
                </div>
              ) : null}
              {rowLiveText ? (
                <div className="subagents-panel__detailview-block" data-subagents-row-live-text="true">
                  <div className="subagents-panel__detailview-label">{t("subagent.preview.text")}</div>
                  <pre ref={rowLivePreRef} className="subagents-panel__detailview-text" onScroll={handleRowLiveScroll}>{rowLiveText}</pre>
                </div>
              ) : null}
            </div>
          ) : null}
          {/* tl1387 三轮（刀1）: the running row's inline expansion carries the
              same live tool-call stream the plan-A detail view projects —
              the work process itself, not just the static summary/meta. Same
              ChildToolRow markup and classes (零新 CSS); renders only while
              the panel supplies tools (running rows with nested transcript
              events), so ended rows and the 备用视图 stay byte-for-byte. */}
          {liveTools && liveTools.length > 0 ? (
            <div className="subagents-panel__livetools" data-subagents-livetools="true">
              <div className="subagents-panel__detailview-label">{t("subagentPanel.liveTools")}</div>
              <ul className="subagents-panel__livetool-list">
                {liveTools.map((tool) => (
                  <ChildToolRow key={tool.id} tool={tool} />
                ))}
              </ul>
            </div>
          ) : null}
        </div>
      )}
    </li>
  );
});

// tl1433: 运行中行的时长墙钟——节点事件之间的间隙（一个长节点跑几分钟）里
// 没有推送，行内时长会冻结在上一次重渲染；运行行在列时面板级 15s 一跳，
// 只驱动本面板重渲染（行组件是纯展示，memo 的子代理行不受影响）。
function useWorkflowWallClock(active: boolean): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!active) return;
    const timer = window.setInterval(() => setNow(Date.now()), 15_000);
    return () => window.clearInterval(timer);
  }, [active]);
  return now;
}

function workflowRowElapsed(view: WorkflowRunRowView, now: number, t: ReturnType<typeof useT>): string {
  if (view.startedAt === undefined) return "—";
  // 与 WorkflowPanel 工具条同款折算（tl1299 统一格式化），缺失起点显示 —。
  return formatDurationLabel(Math.max(0, Math.round((now - view.startedAt) / 1000)), t);
}

// tl1433 四缺口④：终态 run 行的时长是定值（起止差），不随墙钟走；任一端缺
// 失显示 —（不拿 now 冒充终点）。终态徽章键见 endedWorkflowRunStateKey
// （lib/workflowRunRows，与胶囊共用）。
function workflowRowDuration(view: WorkflowRunRowView, t: ReturnType<typeof useT>): string {
  if (view.startedAt === undefined || view.endedAt === undefined) return "—";
  return formatDurationLabel(Math.max(0, Math.round((view.endedAt - view.startedAt) / 1000)), t);
}

function EndedRunGlyph({ state }: { state: WorkflowRunRowView["state"] }) {
  if (state === "completed") {
    return <CheckCircle2 size={13} aria-hidden="true" className="subagents-panel__icon subagents-panel__icon--done" />;
  }
  if (state === "failed") {
    return <CircleAlert size={13} aria-hidden="true" className="subagents-panel__icon subagents-panel__icon--failed" />;
  }
  return <CircleAlert size={13} aria-hidden="true" className="subagents-panel__icon" />;
}

// tl1932: 主对话工具执行态行——Composer「正在执行 <工具>」同一口径的任务面板
// 呈现（主对话卡在工具上时，面板不再读「暂无运行中」，两面各说各话收口）。
// 数据源是 App 经 lib/mainTurnTool.mainTurnToolExecOf 投影下发的既有 turn
// 工具卡状态（不新建观测面）；prop 缺席（空闲）= 行不渲染（空闲不占行，
// 面板 byte-for-byte）。已耗时按 1s 墙钟折算（仅 startedAt 已知的行跳——
// 历史水合卡无起点，不拿墙钟冒充）；行无点击行为、不展开详情
// （non-goal：不做主对话历史工具列表）。
const MainTurnToolRow = memo(function MainTurnToolRow({ tool }: { tool: MainTurnToolExec }) {
  const t = useT();
  const [now, setNow] = useState(() => Date.now());
  const ticking = tool.startedAt !== undefined;
  useEffect(() => {
    if (!ticking) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [ticking]);
  const executingLabel = t("subagentPanel.mainTurnExecuting", { tool: tool.name });
  const elapsedLabel = ticking
    ? t("subagentPanel.mainTurnElapsed", {
        n: formatDurationLabel(Math.max(0, Math.round((now - (tool.startedAt ?? now)) / 1000)), t),
      })
    : "";
  return (
    <li className="subagents-panel__row-wrap" data-main-turn-tool="true">
      <div className="subagents-panel__row subagents-panel__row--main-turn" data-main-turn-tool-state="running">
        <LoaderCircle size={13} aria-hidden="true" className="subagents-panel__spin" />
        <span className="subagents-panel__sub-badge">{t("subagentPanel.mainTurnName")}</span>
        <Tooltip label={executingLabel} wrap>
          <span className="subagents-panel__row-title">{executingLabel}</span>
        </Tooltip>
        {elapsedLabel ? (
          <span className="subagents-panel__row-status" data-main-turn-tool-elapsed="true">{elapsedLabel}</span>
        ) : null}
      </div>
    </li>
  );
});

/** tl1433: 任务面板「运行中」列表并入的工作流 run 行（运行中的工作流作为一
 *  种任务类型）。行本体 = 状态图标（旋转）+ 工作流名 + 元行（当前节点 ·
 *  已完成/总节点 · 时长）+ 状态徽章 + 跳出图标；点击经 onOpenWorkflowRun
 *  跳工作流面板并选中该 run（App 注入；无回调时不渲染行——数据与出口同
 *  源注入，备用视图不传即 byte-for-byte 原面板）。
 *  四缺口③：children = 归属到本 run 的运行中子代理行（DirectoryRow nested），
 *  缩进挂在 run 行之下（层级）；四缺口④：variant="ended" 是「最近」段的终态
 *  形态（终态图标 + 定值时长 + 终态徽章，点击同一出口）。 */
const WorkflowRunRow = memo(function WorkflowRunRow({
  view,
  now,
  onOpen,
  variant = "running",
  children,
}: {
  view: WorkflowRunRowView;
  now: number;
  onOpen?: (runId: string) => void;
  variant?: "running" | "ended";
  children?: ReactNode;
}) {
  const t = useT();
  if (!onOpen) return null;
  const ended = variant === "ended";
  const hasChildren = Array.isArray(children) ? children.length > 0 : Boolean(children);
  return (
    <li className="subagents-panel__row-wrap">
      <button
        type="button"
        className={`subagents-panel__row subagents-panel__row--workflow${ended ? " subagents-panel__row--workflow-ended" : ""}`}
        data-workflow-run={view.runId}
        data-wf-run-state={view.state}
        aria-label={`${t("workflowPanel.title")} ${view.workflow}`}
        onClick={() => onOpen(view.runId)}
      >
        {ended ? <EndedRunGlyph state={view.state} /> : <LoaderCircle size={13} aria-hidden="true" className="subagents-panel__spin" />}
        <span className="subagents-panel__row-main">
          <Tooltip label={view.workflow} wrap>
            <span className="subagents-panel__row-title">{view.workflow}</span>
          </Tooltip>
          <span className="subagents-panel__wf-meta" data-wf-run-meta={view.runId}>
            <span className="subagents-panel__wf-kind">{t("workflowPanel.title")}</span>
            {view.currentNode && <span className="subagents-panel__wf-node">{view.currentNode}</span>}
            <span>
              {t("workflowPanel.progress", { done: String(view.doneCount), total: String(view.totalCount) })}
            </span>
            <span>{ended ? workflowRowDuration(view, t) : workflowRowElapsed(view, now, t)}</span>
          </span>
        </span>
        <span className="subagents-panel__row-status">{ended ? t(endedWorkflowRunStateKey(view.state)) : t("workflowPanel.run.running")}</span>
        <ExternalLink size={12} aria-hidden="true" className="subagents-panel__chevron" />
      </button>
      {hasChildren && (
        <ul className="subagents-panel__wf-children" data-wf-run-children={view.runId}>
          {children}
        </ul>
      )}
    </li>
  );
});

/** Task 507 plan A: the read-only in-dock detail view. Same content the
 *  plan-C inline preview carries (summary/error + the in-memory progress
 *  preview), in the wider dock body, with a back button and an explicit
 *  read-only notice — no input surface by design.
 *
 *  任务440 (as amended by tl1202): when the entry carries a persisted
 *  transcript ref and the App injected the read bridge, an ENDED view renders
 *  the child's actual work process (message stream / tool calls) instead of
 *  the truncated preview. tl1202: the transcript is written only on
 *  completion (internal/agent subagent_store_terminal.go SaveOutcome is the
 *  first Session.Save; ReadSubagentSession answers "has not been saved yet"
 *  before that), so a RUNNING view no longer polls a read that could only
 *  fail — it shows the memory-only progress preview (near-live via the
 *  transcript event stream) plus an explicit "running, readable after it
 *  finishes" note, and the parent's running→ended re-render triggers the one
 *  real read automatically. Without a ref (ephemeral run) or without the
 *  bridge the view falls back to the memory-only preview, byte for byte the
 *  507 behavior. A failed ended-read surfaces copy plus a manual retry
 *  button instead of a dead red note. */
function SubagentDetailView({
  entry,
  onBack,
  sessionPath,
  onReadSubagent,
  onOpenInMain,
  transcriptItems,
}: {
  entry: SubagentDirectoryEntry;
  onBack: () => void;
  sessionPath?: string;
  onReadSubagent?: (sessionPath: string, ref: string) => Promise<HistoryMessage[]>;
  /** tl1109: 「在主区打开」出口 —— 大屏/长文阅读走主区 ReadOnly tab。 */
  onOpenInMain?: (entry: SubagentDirectoryEntry) => void;
  /** tl1361: the session transcript items — the source of the running child's
   *  live tool-call stream (nested_sink.go re-parents the child's real tool
   *  events under the task call's id). Undefined keeps the detail view
   *  byte-for-byte the tl1202 shape (备用视图 passes nothing). */
  transcriptItems?: readonly Item[];
}) {
  const t = useT();
  const title = rowTitle(entry) || rowTitleFallback(entry, t);
  const summary = entry.item.summary || "";
  const error = entry.item.error || "";
  const progress = entry.item.subagentProgress;
  const previewReasoning = progress?.reasoning || progress?.liveReasoning || "";
  const previewText = progress?.text || progress?.liveText || "";
  const previewNotice = progress?.notice || "";
  const hasPreview = Boolean(previewReasoning || previewText || previewNotice);
  const durationSeconds = entryDurationSeconds(entry);
  const startedClock = entryStartedClock(entry);
  const ref = entry.ref;
  const detailTpsValue = resolveSubagentTps(progress, entry.tps, entry.running);
  const detailTpsLabel = entry.running ? formatSubagentTps(detailTpsValue, labFlagEnabled("subagentTps")) : "";
  // 任务440 (as amended by tl1202, then tl1537): entries with a persisted ref
  // read through the bridge. tl1202 made running entries skip the read because
  // the transcript was written only on completion; tl1537 ships the mid-run
  // autosave for ordinary dispatches, so running entries now poll the same
  // bridge (SUBAGENT_DOCK_LIVE_POLL_MS) — already-written work renders live,
  // and until the first snapshot lands a pending-sentinel error degrades to
  // the pending note (never the red 读取失败 note). The running→ended
  // transition re-runs the effect and performs the one final read.
  const liveEnabled = Boolean(ref && onReadSubagent && sessionPath);
  const [live, setLive] = useState<DockLiveTranscriptState>(liveEnabled ? { loading: true, failed: false, messages: [] } : EMPTY_DOCK_LIVE);
  // tl1202: manual retry counter for a failed ended-read (bumped by the
  // retry button; the effect re-subscribes and pulls again).
  const [liveAttempt, setLiveAttempt] = useState(0);
  const liveSeq = useRef(0);
  // tl1927: lets a post-send refresh invoke the active subscription's pull
  // directly (skipping the first-pull loading reset so the transcript never
  // flickers after sending a message).
  const pullRef = useRef<(() => void) | null>(null);
  useEffect(() => {
    if (!ref || !onReadSubagent || !sessionPath) {
      pullRef.current = null;
      return;
    }
    const seq = ++liveSeq.current;
    let cancelled = false;
    let busy = false;
    // tl1766: only the FIRST pull of a subscription may show the loading
    // note — the initial mount, a retry bump, or the running→ended
    // re-subscribe (each creates a fresh closure). Refresh polls keep
    // whatever state is on screen: resetting to loading on every poll made
    // the 工作过程 area blank back to 正在读取历史… on each 2s tick whenever
    // mid-run reads still returned empty/pending — the user-visible flicker
    // (loading note unmounting the projection below, then pending+projection
    // returning, in a loop).
    let firstPullOfSubscription = true;
    const pull = () => {
      if (busy) return;
      busy = true;
      if (firstPullOfSubscription) {
        firstPullOfSubscription = false;
        // Show the loading state for a first read (or after a failure/retry), but
        // keep already-loaded content on screen while a refresh re-pulls — a
        // continue_from re-read must not blank the pane.
        setLive((prev) => (prev.messages.length > 0 && !prev.failed ? prev : { loading: true, failed: false, messages: [] }));
      }
      onReadSubagent(sessionPath, ref)
        .then((messages) => {
          if (cancelled || seq !== liveSeq.current) return;
          setLive((prev) => {
            // tl1766: mid-run the autosave transcript only grows, so a
            // successful-but-empty result after content was loaded is a
            // transient read race, not "the work disappeared" — keep the
            // loaded content (the unconditional overwrite was the flicker's
            // amplifier). The genuinely-empty pre-first-snapshot window still
            // lands on the pending state; ended reads overwrite
            // unconditionally, exactly as before.
            if (entry.running && messages.length === 0 && prev.messages.length > 0) return prev;
            return { loading: false, failed: false, messages };
          });
        })
        .catch((err) => {
          if (cancelled || seq !== liveSeq.current) return;
          // tl1537: while the child is still running, a not-yet-saved read is
          // the expected pre-first-snapshot window, not a failure — degrade to
          // the pending note (keeping any already-loaded content) and let the
          // next poll pick the snapshot up. Any other error keeps the honest
          // failed state (retryable, tl1202 form).
          if (entry.running && isTranscriptPending(err)) {
            setLive((prev) => (prev.messages.length > 0 ? prev : { loading: false, failed: false, messages: [] }));
            return;
          }
          setLive({ loading: false, failed: true, messages: [] });
        })
        .finally(() => {
          busy = false;
        });
    };
    pullRef.current = pull;
    pull();
    if (!entry.running) {
      // The transcript is final once the child has ended — a single read
      // suffices (the parent re-render supplies the running flag, and the
      // effect re-subscribes on that transition).
      return () => {
        cancelled = true;
        pullRef.current = null;
      };
    }
    // tl1537: while the child runs, follow the autosave's snapshots — the
    // workflow trace panel's polling shape (tl1434), reusing the same
    // read-only bridge. The interval dies on unmount, on the running→ended
    // transition (effect re-subscribes with a single final read), or on a
    // retry bump.
    const iv = setInterval(pull, SUBAGENT_DOCK_LIVE_POLL_MS);
    return () => {
      cancelled = true;
      pullRef.current = null;
      clearInterval(iv);
    };
  }, [ref, sessionPath, onReadSubagent, entry.running, liveAttempt]);
  // tl1953 r2: 详情输入退役——输入收拢到主区回放 tab（App.SendSubagentMessage
  // 同一通道，运行中 steer / 已结束唤醒续跑都走它）；详情面只留指向主区的
  // 文案提示，列表/状态查看原样。tl1927 在此的输入框面随口径升级退役。
  const canSendFromMain = Boolean(ref && sessionPath);
  // Value-keyed projection: a poll returning identical content re-renders the
  // wrapper but not the transcript tree.
  const liveItems = useMemo(() => historyMessagesToItems(live.messages, "subagent-dock").items, [live.messages]);
  // tl1928: overlay the active LLM turn's real-time SubagentProgress deltas
  // through Transcript's native `live` channel so running details stream
  // incrementally like the main conversation instead of jumping in whole turns
  // on each 1.5s autosave + 2s poll. Memoize displayItems on (liveItems,
  // liveStreamId, reasoningComplete) so 50ms token deltas never rebuild the
  // items array identity or turn models.
  const liveStream = useMemo(
    () => resolveSubagentLiveStream(liveItems, progress, entry.running, "subagent-dock"),
    [liveItems, progress, entry.running],
  );
  const liveStreamId = liveStream?.id;
  const liveStreamReasoningComplete = liveStream?.reasoningComplete ?? false;
  const displayLiveItems = useMemo(
    () => appendSubagentLiveItem(liveItems, liveStreamId, liveStreamReasoningComplete),
    [liveItems, liveStreamId, liveStreamReasoningComplete],
  );
  const hasLiveContent = displayLiveItems.length > 0;
  // tl1361: the running child's live tool-call stream, projected from the
  // transcript the window already holds. The progress preview above only
  // carries the child's reasoning/text/notice — a tool-heavy child (fetch /
  // scrape / verify runs) produces almost none of those, which read as "the
  // panel cannot see the work in progress". The re-parented tool events are
  // the actual process, and they update live as the child works.
  // tl1361 补: the lookup key is the dispatch call id. A transcript-projected
  // entry's item.id IS that call id; a registry-projected entry (tl1387
  // stall fallback) carries it as entry.callId (ForegroundSubagentView.
  // parentToolCallId) — without the stamp the lookup used the synthetic
  // registry id and never matched, leaving the stall scenario's detail
  // preview-only even while the transcript held the child's tool events.
  const childTools = useMemo(
    () => (entry.running ? subagentChildTools(transcriptItems, entry.callId ?? entry.item.id) : []),
    [entry.running, entry.callId, entry.item.id, transcriptItems],
  );
  // tl1361/tl1387fe: the running child's memory-projected tool-call stream —
  // the zero-delay channel. tl1537 renders it in both shapes: the fallback
  // (no-bridge) view as before, and the live view only while the persisted
  // transcript has no content yet (once the autosave snapshots land, the
  // transcript below is the authoritative process view and the projection
  // would only duplicate it).
  const liveToolsSection = entry.running && childTools.length > 0 ? (
    <div className="subagents-panel__livetools" data-subagents-livetools="true">
      <div className="subagents-panel__detailview-label">{t("subagentPanel.liveTools")}</div>
      <ul className="subagents-panel__livetool-list">
        {childTools.map((tool) => (
          <ChildToolRow key={tool.id} tool={tool} />
        ))}
      </ul>
    </div>
  ) : null;
  return (
    <div className="subagents-panel__detailview" role="region" aria-label={t("subagentPanel.detailTitle")}>
      <div className="subagents-panel__detailview-head">
        <button type="button" className="subagents-panel__back" onClick={onBack}>
          <ArrowLeft size={13} aria-hidden="true" />
          <span>{t("subagentPanel.back")}</span>
        </button>
        {onOpenInMain && (
          <button
            type="button"
            className="subagents-panel__openmain"
            data-subagent-open-main={entry.item.id}
            onClick={() => onOpenInMain(entry)}
          >
            <ExternalLink size={12} aria-hidden="true" />
            <span>{t("subagentPanel.openInMain")}</span>
          </button>
        )}
      </div>
      {/* 任务1033: same native-title clipping as the row — wrap-mode Tooltip.
          tl1435(附): the hover card opens DOWNWARD — the head row (返回列表/
          在主区打开) sits directly above the title, and the default top-side
          card covered exactly those buttons on every hover. The Tooltip's own
          edge flip still moves it back up near the window bottom, so the
          downward preference cannot clip the card off-screen. */}
      <div className="subagents-panel__detailview-title">
        <StatusIcon entry={entry} />
        <Tooltip label={title} wrap side="bottom">
          <span className="subagents-panel__detailview-name">{title}</span>
        </Tooltip>
      </div>
      <p className="subagents-panel__detailview-meta">
        <span>{t(statusLabelKey(entry))}</span>
        {startedClock ? <span>{t("subagentPanel.startedAt", { time: startedClock })}</span> : null}
        {durationSeconds > 0 ? <span>{t("subagent.phase.elapsed", { n: formatDurationLabel(durationSeconds, t) })}</span> : null}
        {detailTpsLabel ? <span data-subagent-detail-tps={String(Math.round(detailTpsValue ?? 0))}>{detailTpsLabel}</span> : null}
      </p>
      {/* tl1953 r2: 输入退役为指向主区的文案提示（原 tl1927 输入框位）；
          列表/状态查看原样保留。 */}
      {canSendFromMain ? (
        <p className="subagents-panel__sendhint" data-subagent-send-hint="true">
          {t("subagentPanel.sendFromMainHint")}
        </p>
      ) : null}
      {liveEnabled ? (
        <>
          <div
            className="subagents-panel__live"
            data-subagents-live={entry.running ? "running" : "ended"}
            data-subagents-live-state={live.loading && !hasLiveContent ? "loading" : live.failed && !hasLiveContent ? "failed" : !hasLiveContent ? "empty" : "ready"}
          >
            {live.loading && !hasLiveContent ? (
              <div className="subagents-panel__detailview-note">{t("composer.capsuleHistoryLoading")}</div>
            ) : live.failed && !hasLiveContent ? (
              <>
                <div className="subagents-panel__detailview-note">{t("composer.capsuleHistoryFailed")}</div>
                {/* tl1202: a failed read is retryable, not a dead red note. */}
                <button type="button" className="subagents-panel__retry" data-subagents-retry onClick={() => setLiveAttempt((n) => n + 1)}>
                  {t("composer.capsuleHistoryRetry")}
                </button>
              </>
            ) : !hasLiveContent ? (
              entry.running ? (
                /* tl1537: the pre-first-snapshot window (the backend writes
                    mid-run snapshots every 1.5s) — the honest pending note,
                    never the red failure; the next poll picks the content up. */
                <div className="subagents-panel__detailview-note" data-subagents-live-pending="true">
                  {t("composer.capsuleHistoryPending")}
                </div>
              ) : (
                <div className="subagents-panel__detailview-note">{t("composer.capsuleHistoryEmpty")}</div>
              )
            ) : (
              <>
                <Suspense fallback={<div className="subagents-panel__detailview-note">{t("composer.capsuleHistoryLoading")}</div>}>
                  <LazyTranscript
                    items={displayLiveItems}
                    live={liveStream}
                    running={entry.running}
                    onPrompt={() => {}}
                    questionNavigator={false}
                    rewindDisabled
                  />
                </Suspense>
                {entry.running ? (
                  /* tl1537: live-follow hint while the child runs — same
                      promise the workflow trace hint makes (tl1434). */
                  <p className="subagents-panel__detailview-note" data-subagents-live-follow="true">
                    {t("subagentPanel.liveFollow")}
                  </p>
                ) : null}
              </>
            )}
          </div>
          {/* tl1537 双保险：首快照未落的窗口由内存投影顶上（0 延迟），
              transcript 内容落盘后让位给上面的权威流。
              tl1766: the gate no longer excludes live.loading — the
              projection IS the zero-delay channel for exactly this
              no-content-yet window, so a first read still in flight must
              not unmount it (paired with the pull-side loading reset, that
              unmount was the 2s flicker). !live.failed stays: a genuine
              failure keeps the honest retryable note (tl1202). */}
          {entry.running && liveItems.length === 0 && !live.failed ? liveToolsSection : null}
        </>
      ) : (
        <>
          {/* tl1202: a ref-bearing running entry says "running, readable once
              it finishes" instead of implying an error — only reachable
              without the read bridge/session path now (tl1537 made ref-bearing
              running entries read); the pending note stays for that shape. */}
          {entry.running && ref ? (
            <p className="subagents-panel__detailview-note" data-subagents-live-pending="true">
              {t("composer.capsuleHistoryPending")}
            </p>
          ) : null}
          {/* tl1361: the running child's live tool-call stream — the work
              process itself, beyond the reasoning/text preview. Renders only
              while the entry is running and the transcript carries nested
              child tools; ended entries are unchanged (their full transcript
              renders through the read path above). */}
          {liveToolsSection}
          {error ? (
            <ClampedDetailText label={t("subagent.preview.notice")} text={error} tone="error" />
          ) : null}
          {summary ? (
            <ClampedDetailText label={t("subagentPanel.detailSummary")} text={summary} />
          ) : null}
          {previewReasoning ? (
            <ClampedDetailText label={t("subagent.preview.reasoning")} text={previewReasoning} />
          ) : null}
          {previewText ? (
            <ClampedDetailText label={t("subagent.preview.text")} text={previewText} />
          ) : null}
          {previewNotice ? (
            <ClampedDetailText label={t("subagent.preview.notice")} text={previewNotice} />
          ) : null}
          {progress?.truncated ? <div className="subagents-panel__detailview-note">{t("subagent.preview.truncated")}</div> : null}
          {!summary && !error && !hasPreview ? (
            entry.running ? (
              /* tl1387 二轮: a RUNNING entry never reads 「重启后仅保留名称与
                  状态」 — that copy describes restart-hydrated ended cards, and
                  it fired on live children whose ref and childTools were both
                  absent (registry job rows before the 二轮 callId stamp,
                  ref-less cards before the first nested tool call — the 包74
                  user rejection). The honest running note stands in until the
                  live tool stream above renders; a ref-bearing row keeps the
                  「完成后可读」 pending note instead. Ended entries keep the
                  restart copy byte-for-byte. */
              !ref && childTools.length === 0 ? (
                <p className="subagents-panel__detailview-note" data-subagents-running-blank="true">
                  {t("subagentPanel.runningNoPreview")}
                </p>
              ) : null
            ) : (
              <p className="subagents-panel__detailview-note">{t("subagentPanel.detailNoPreview")}</p>
            )
          ) : null}
        </>
      )}
      {!entry.running ? (
        <p className="subagents-panel__readonly">{t("subagentPanel.detailReadOnly")}</p>
      ) : null}
    </div>
  );
}

export function SubagentsDockPanel({
  directory,
  detailEnabled = false,
  wide = false,
  onToggleWide,
  sessionPath,
  onReadSubagent,
  onListPersisted,
  onOpenInMain,
  onTerminateSubagent,
  onContinueSubagent,
  transcriptItems,
  registryRunning,
  workflowRuns,
  workflowRecentRuns,
  onOpenWorkflowRun,
  bashJobs,
  onJobOutput,
  liveProgressByKey,
  mainTurnTool,
}: {
  directory: SubagentDirectory;
  /** Task 507 plan-A gate: row clicks open the read-only detail view. */
  detailEnabled?: boolean;
  /** Task 507 plan-C widen affordance state (session-local, App-owned). */
  wide?: boolean;
  /** Provided only where the dock width commands are wired; without it the
   *  toolbar is not rendered and the panel is byte-for-byte the 495 body. */
  onToggleWide?: (next: boolean) => void;
  /** 任务440: the active tab's session path — owner scope for the live
   *  transcript reads. Empty (no bound session) keeps every entry
   *  preview-only, exactly the 507 behavior. */
  sessionPath?: string;
  /** 任务440: read-only bridge (desktop ReadSubagentSession), injected by App
   *  with the same callback the capsule detail uses. Without it the live
   *  view stays off and rows render the preview blocks. */
  onReadSubagent?: (sessionPath: string, ref: string) => Promise<HistoryMessage[]>;
  /** 任务495 剩余项: the persisted ended directory (desktop
   * ListSubagentsByParent — the sidecar records survive restart, compaction
   * and archived outputs). Merged into the ended section; without it the
   * panel stays the transcript-only projection (the 备用视图 passes nothing,
   * byte-for-byte the 495 body there). */
  onListPersisted?: (sessionPath: string) => Promise<SubagentArtifactView[]>;
  /** tl1109: 「在主区打开」出口（App 注入现有 ReadOnly tab 路径）。 */
  onOpenInMain?: (entry: SubagentDirectoryEntry) => void;
  /** tl1209: per-child terminate bridge for RUNNING rows (App
   * CancelSubagentForTab → Controller.CancelSubagent). The child unwinds with
   * a cancelled outcome while the turn keeps running. Without it the rows
   * render without the terminate button, byte-for-byte the pre-1209 panel. */
  onTerminateSubagent?: (ref: string) => Promise<boolean>;
  /** tl1447 缺陷②: 「继续」续轮桥（App ContinueSubagentForSession）。
   *  (sessionPath, ref) 形态由面板绑定 sessionPath 后下发给行；不传即行内
   *  不渲染「继续」入口，byte-for-byte 原面板。 */
  onContinueSubagent?: (sessionPath: string, ref: string) => Promise<SubagentSendReceiptView>;
  /** tl1361: the session transcript items for the running detail's live
   * tool-call stream. Optional for the same byte-for-byte rule as the other
   * optional props — the 备用视图 (WorkspaceDockRegion) passes only
   * `directory` and keeps the exact tl1202 detail shape. */
  transcriptItems?: readonly Item[];
  /** tl1387: registry-projected running rows (controller background jobs +
   *  the tab's foreground registry — the zcode form's backend-owned second
   *  source). Merged under the transcript projection; without it the panel is
   *  byte-for-byte the pre-1387 body. */
  registryRunning?: readonly SubagentDirectoryEntry[];
  /** tl1433: 运行中的工作流 run（App 订阅既有 workflowRunFeed 后投影传入，
   *  纯展示数据）。在列时作为任务行并入「运行中」列表；不传即无 run 行，
   *  面板 byte-for-byte 原样（备用视图不传）。 */
  workflowRuns?: readonly WireWorkflowRun[];
  /** tl1433 四缺口④：刚结束的工作流 run（同一喂单经 recentEndedWorkflowRuns
   *  投影：终态、30 分钟内、最多 3 条）。非空时面板多一个「最近」段——run
   *  结束后不再凭空消失，点击走同一出口跳工作流面板选中该 run。不传即无该
   *  段（备用视图不传，byte-for-byte）。 */
  workflowRecentRuns?: readonly WireWorkflowRun[];
  /** tl1433: run 行点击出口——App 据此跳工作流面板并选中该 run。数据与出口
   *  同源注入：有数据无出口（不应出现）时行不渲染，不产生死行。 */
  onOpenWorkflowRun?: (runId: string) => void;
  /** tl1548: 后台命令区数据源——active controller 的运行中 bash job
   *  (JobView kind==="bash"，与 registryRunning 同一 jobs 快照另行过滤；
   *  bash 不进子代理 registry 投影，见 subagentDirectory
   *  .registryRunningEntries 的显式排除)。Absent/空 → 不渲染该段，面板
   *  byte-for-byte pre-1548。 */
  bashJobs?: readonly JobView[];
  /** tl1548: 后台命令行的输出详情数据出口——与 tl1479 胶囊输出详情同一座
   *  非消费快照读桥 (App.JobOutputForTab)，复用不新建。数据与出口同源注入：
   *  缺出口则后台命令段整体不渲染（无死行）。 */
  onJobOutput?: (tabId: string, jobID: string) => Promise<JobOutputView>;
  /** tl1928 live3: wire-driven in-memory SubagentProgress map (keyed by
   *  callId and `ref:<ref>`) from the active controller so running rows
   *  sourced from ListSubagentsByParent or registry snapshots receive the same
   *  50ms live deltas and TPS heartbeat without a second streaming channel. */
  liveProgressByKey?: SubagentLiveProgressMap;
  /** tl1932: 主对话工具执行态（App 经 mainTurnToolExecOf 投影下发——与
   *  Composer「正在执行 <工具>」同一实现同一口径）。Undefined（主对话空闲/
   *  无运行工具卡）= 行不渲染、空态判定原值，面板 byte-for-byte（备用视图
   *  WorkspaceDockRegion 不传即原形态）。 */
  mainTurnTool?: MainTurnToolExec;
}) {
  const t = useT();
  // Task 495 ④: reveal the ended list 20 rows at a time (zcode's PAGE_SIZE).
  // The parent keys this panel per session, so a session switch remounts and
  // the reveal resets; live transcript updates must NOT reset it.
  const [revealed, setRevealed] = useState(SUBAGENT_DIRECTORY_PAGE_SIZE);
  // tl1109 方案 E: 打开了子代理内容（detailEnabled 同屏形态下 selected 非空）
  // 时上报加宽指示——与文件面板共用同一 sideDockWideActive 判据（超时自动
  // 折叠抑制同源），关闭内容（back/取消选中）后回落。
  const setSideDockWideActive = useLayoutStore((s) => s.setSideDockWideActive);
  // tl1426（需求①）：详情驱动宽态的来源标识——App 据此走 1:1 宽度分支；
  // 文件面板的 wide 上报不置位，两个宽态族互不串扰。
  const setSubagentsDetailWideActive = useLayoutStore((s) => s.setSubagentsDetailWideActive);
  // Task 507 plan A: the open detail's canonical identity (id / ref / callId).
  // Tracking all three keys keeps the open detail view mounted across row
  // identity upgrades (registry:job:* -> persisted:<ref> -> transcript card)
  // during mid-run 2s ListSubagentsByParent polls (tl1928 live4).
  const [selectedTarget, setSelectedTarget] = useState<{ id: string; ref?: string; callId?: string } | null>(null);
  // tl1548: 打开的后台命令输出详情（job 本体）。与 selectedTarget 互斥——详情面
  // 同屏只有一张（子代理转录 or bash 输出），与胶囊 bashDetail/selected 的
  // 互斥规则同款。
  const [bashDetail, setBashDetail] = useState<JobView | null>(null);
  // tl1548: 后台命令段渲染条件 = 数据与输出桥同源注入（无死行）；缺任一即
  // 整段缺席，面板 byte-for-byte pre-1548。
  const hasBashRows = Boolean(onJobOutput && bashJobs && bashJobs.length > 0);
  // tl1548: 子代理行选中入口统一走这里——清掉可能开着的 bash 输出详情，
  // 保证详情面互斥。未注入 bash 数据时 setBashDetail(null) 是幂等空操作，
  // 既有行行为不变。
  const openSubagent = useCallback((entry: SubagentDirectoryEntry) => {
    setBashDetail(null);
    setSelectedTarget({ id: entry.item.id, ref: entry.ref, callId: entry.callId });
  }, []);
  // tl1426（需求②③）：split 列表列固定宽（默认 200，不再随面板百分比拉伸）+
  // 拖拽分隔条调整（ResizableDrawer 同款：拖动经 CSS 变量实时生效，松手/
  // 键盘写 subagentsSplitListWidth sizes 键持久化；双击回默认）。面板级偏好
  // 走组件本地 state + layoutPreferences——与 ResizableDrawer 同款收口，不进
  // zustand（跨面板无共享语义）。
  const splitRef = useRef<HTMLDivElement>(null);
  const [splitListWidth, setSplitListWidth] = useState(() =>
    loadOptionalLayoutSize("subagentsSplitListWidth", clampSubagentsSplitListWidth) ?? SUBAGENTS_SPLIT_LIST_DEFAULT_WIDTH,
  );
  const [splitResizing, setSplitResizing] = useState(false);
  const applySplitListWidth = useCallback((next: number) => {
    const paneWidth = splitRef.current?.getBoundingClientRect().width;
    const clamped = clampSubagentsSplitListWidth(next, paneWidth);
    setSplitListWidth(clamped);
    saveSubagentsSplitListWidth(clamped, paneWidth);
  }, []);
  const startSplitResize = useCallback(
    (event: ReactPointerEvent<HTMLButtonElement>) => {
      if (event.button !== 0) return;
      const pane = splitRef.current;
      if (!pane) return;
      event.preventDefault();
      setSplitResizing(true);
      let nextWidth = splitListWidth;
      const liveResize = createRafResizeUpdater({
        target: pane,
        separator: event.currentTarget,
        cssVar: "--subagents-list-width",
      });
      const onMove = (moveEvent: PointerEvent) => {
        const rect = pane.getBoundingClientRect();
        nextWidth = clampSubagentsSplitListWidth(moveEvent.clientX - rect.left, rect.width);
        liveResize.schedule(nextWidth);
      };
      const onDone = () => {
        liveResize.flush();
        setSplitListWidth(nextWidth);
        saveSubagentsSplitListWidth(nextWidth, pane.getBoundingClientRect().width);
        setSplitResizing(false);
        window.removeEventListener("pointermove", onMove);
        window.removeEventListener("pointerup", onDone);
        window.removeEventListener("pointercancel", onDone);
        document.body.style.cursor = "";
        document.body.style.userSelect = "";
      };
      document.body.style.cursor = "col-resize";
      document.body.style.userSelect = "none";
      window.addEventListener("pointermove", onMove);
      window.addEventListener("pointerup", onDone);
      window.addEventListener("pointercancel", onDone);
    },
    [splitListWidth],
  );
  const onSplitResizeKeyDown = useCallback(
    (event: ReactKeyboardEvent<HTMLButtonElement>) => {
      if (event.key === "ArrowLeft" || event.key === "ArrowRight") {
        event.preventDefault();
        applySplitListWidth(splitListWidth + (event.key === "ArrowLeft" ? -16 : 16));
      } else if (event.key === "Home") {
        event.preventDefault();
        applySplitListWidth(SUBAGENTS_SPLIT_LIST_MIN_WIDTH);
      } else if (event.key === "End") {
        event.preventDefault();
        applySplitListWidth(SUBAGENTS_SPLIT_LIST_MAX_WIDTH);
      }
    },
    [applySplitListWidth, splitListWidth],
  );
  const resetSplitListWidth = useCallback(() => applySplitListWidth(SUBAGENTS_SPLIT_LIST_DEFAULT_WIDTH), [applySplitListWidth]);
  const splitStyle = useMemo(
    () => ({ "--subagents-list-width": `${splitListWidth}px` }) as CSSProperties,
    [splitListWidth],
  );
  // 任务495 剩余项: the persisted sidecar records for this session. Reloads
  // on session switch and whenever the transcript's ended count moves (a
  // just-finished child writes its sidecar at completion — the same refresh
  // shape the capsule directory uses). A failure simply yields no extras.
  // tl1435: also on a slow interval — a workflow-dispatched child never
  // moves the transcript's ended count (its dispatch produces no session
  // transcript card at all), so without the interval neither the running
  // row (from the running-status sidecar meta, agent PrepareFresh) nor its
  // later move to the ended section would ever be pulled. Same cadence the
  // task monitor panel polls its store (5s); read-only and cheap.
  const [persisted, setPersisted] = useState<readonly SubagentArtifactView[]>([]);
  const endedCountKey = directory.ended.length;
  const listPersisted = useCallback(
    (onDone: (views: readonly SubagentArtifactView[]) => void) => {
      if (!onListPersisted || !sessionPath) return;
      let cancelled = false;
      onListPersisted(sessionPath)
        .then((views) => {
          if (!cancelled) onDone(views);
        })
        .catch(() => {
          if (!cancelled) onDone([]);
        });
      return () => {
        cancelled = true;
      };
    },
    [onListPersisted, sessionPath],
  );
  useEffect(() => {
    if (!onListPersisted || !sessionPath) {
      setPersisted([]);
      return;
    }
    const cancel = listPersisted(setPersisted);
    return () => {
      cancel?.();
    };
  }, [listPersisted, onListPersisted, sessionPath, endedCountKey]);
  useEffect(() => {
    if (!onListPersisted || !sessionPath) return;
    const timer = window.setInterval(() => {
      listPersisted(setPersisted);
    }, SUBAGENTS_PERSISTED_POLL_MS);
    return () => {
      window.clearInterval(timer);
    };
  }, [listPersisted, onListPersisted, sessionPath]);
  // 任务495 剩余项 (tl1435 单源化) + tl1950 (跨栏按 ref 归并):
  // compose persisted running → registry running → ended records in a single
  // chain so any ref newly woken in background immediately disappears from
  // `ended` and appears solely in `running` without dual-section ghosts.
  const withPersistedRunning = useMemo(
    () => mergePersistedRunningSubagents(directory, persisted),
    [directory, persisted],
  );
  const withRegistryRunning = useMemo(
    () => mergeRegistryRunningSubagents(withPersistedRunning, registryRunning),
    [withPersistedRunning, registryRunning],
  );
  const mergedDirectory = useMemo(
    () => mergeEndedSubagentRecords(withRegistryRunning, persisted),
    [withRegistryRunning, persisted],
  );
  const ended = mergedDirectory.ended;
  const visibleEnded = ended.slice(0, revealed);
  const hiddenEnded = ended.length - visibleEnded.length;
  const rawRunning = mergedDirectory.running;
  // tl1928 live3: enrich every running entry (including persisted
  // ListSubagentsByParent sidecar rows and registry rows) with real-time wire
  // SubagentProgress and TPS from the active controller's in-memory map.
  const running = useMemo(
    () => enrichRunningSubagentsWithLiveProgress(rawRunning, liveProgressByKey),
    [rawRunning, liveProgressByKey],
  );
  // tl1387 三轮（刀1）: the plan-C inline expansion projects the running
  // child's live tool-call stream — the same lookup the plan-A detail view
  // does (lib/subagentDirectory.subagentChildTools over the nested_sink
  // re-parented events, keyed by the dispatch call id; a transcript card's
  // item.id IS that id, registry rows carry it as entry.callId). Computed
  // per transcript change for RUNNING entries only; ended rows and the
  // 备用视图 (transcriptItems undefined → EMPTY_LIVE_TOOLS_MAP) never receive
  // the prop, so their rows stay byte-for-byte.
  const runningLiveTools = useMemo(() => {
    if (!transcriptItems) return EMPTY_LIVE_TOOLS_MAP;
    const map = new Map<string, SubagentDirectoryItem[]>();
    for (const entry of running) {
      if (!entry.running) continue;
      const tools = subagentChildTools(transcriptItems, entry.callId ?? entry.item.id);
      if (tools.length > 0) map.set(entry.item.id, tools);
    }
    return map;
  }, [running, transcriptItems]);
  // tl1433: 运行中的工作流 run 行视图（纯投影）；行渲染与「运行中」计数、
  // 空态判定都要计入，工作流在跑时面板不再读「暂无」。时长墙钟只在有运行
  // 行时跳（15s），静止面板零定时器。入列条件在本面板再过滤一道（App 下发
  // 前已过滤——防御面：completed/interrupted 落进来也不渲染成说谎的行）。
  const workflowViews = useMemo(() => runningWorkflowRuns(workflowRuns ?? []).map(workflowRunRowView), [workflowRuns]);
  // tl1433 四缺口④：刚结束的 run 进「最近」段（App 经 recentEndedWorkflowRuns
  // 投影下发）。面板同样再过滤一道：running 落进来不渲染成终态行（终态徽章
  // 对运行中的 run 是说谎）。
  const recentWorkflowViews = useMemo(
    () => (workflowRecentRuns ?? []).filter((run) => run.state !== "running").map(workflowRunRowView),
    [workflowRecentRuns],
  );
  // tl1433 四缺口③：子代理层级——工作流派发的运行中子代理（仅 sidecar 可见
  // 的那类，tl1435 把它们并进了运行区但平铺在顶层）归到所属 run 行下缩进
  // 渲染。只在 run 行真会渲染时归属（有跳转出口）：否则归走的行会随不渲染
  // 的 run 行一起消失。归不上的（多 run 并发派发等）照旧留顶层。运行分区计
  // 数不变——嵌套行仍在 running 里，只是换了位置。
  const workflowChildren = useMemo(() => {
    if (!onOpenWorkflowRun || workflowViews.length === 0) {
      return { byRun: new Map<string, SubagentDirectoryEntry[]>(), topLevel: running };
    }
    const { byRun } = attributeWorkflowChildren(
      sidecarOnlyRunningEntries(running, registryRunning),
      workflowRuns ?? [],
      (entry) => ({ ref: entry.ref, startedAt: entry.item.startedAt }),
    );
    if (byRun.size === 0) return { byRun, topLevel: running };
    const nestedIds = new Set<string>();
    for (const list of byRun.values()) for (const entry of list) nestedIds.add(entry.item.id);
    return { byRun, topLevel: running.filter((entry) => !nestedIds.has(entry.item.id)) };
  }, [onOpenWorkflowRun, workflowViews.length, running, registryRunning, workflowRuns]);
  // tl1447: 墙钟条件放宽到「有任何运行行」——子代理行静默时长也随时钟增长
  // （15s 粒度足够 5 分钟级阈值；静止面板仍然零定时器）。
  const wallNow = useWorkflowWallClock(workflowViews.length > 0 || running.length > 0);
  const hasWorkflowRows = workflowViews.length > 0;
  // tl1447 缺陷②: 续轮桥绑定 sessionPath（身份面在面板，行只管 ref）。
  // 桥缺席（备用视图形态）→ 行拿 undefined：不出「继续」入口（byte-for-byte）。
  const continueSubagent = useCallback(
    (ref: string) => (onContinueSubagent && sessionPath ? onContinueSubagent(sessionPath, ref) : Promise.reject(new Error("continue bridge unavailable"))),
    [onContinueSubagent, sessionPath],
  );
  const continueBridge = onContinueSubagent && sessionPath ? continueSubagent : undefined;
  // tl1548: 后台命令段——active controller 的运行中 bash job。行点击开输出
  // 详情（tl1479 的 BashJobOutputDetail 原组件，数据走同一 onJobOutput 桥）。
  // 这是「后台 bash」通道的 UI 面：不渲染子代理的 liveTools/terminate/
  // transcript 桥（那是子代理通道，tl1387fe/tl1537），两通道互不重复。
  const bashSection = hasBashRows && bashJobs ? (
    <section className="subagents-panel__section" data-subagents-bash="true">
      <h3 className="subagents-panel__section-title">
        {t("composer.capsuleCommands")} · {bashJobs.length}
      </h3>
      <ul className="subagents-panel__list">
        {bashJobs.map((job) => (
          <li className="subagents-panel__row-wrap" key={job.id}>
            <button
              type="button"
              className="subagents-panel__row"
              data-subagents-bash-job={job.id}
              aria-label={`${t("composer.bashOutputOpen")} ${job.detail || job.label || job.id}`}
              onClick={() => {
                setSelectedTarget(null);
                setBashDetail(job);
              }}
            >
              <TerminalSquare size={13} aria-hidden="true" />
              <Tooltip label={job.detail || job.label || job.id} wrap>
                <span className="subagents-panel__row-title">{job.label || job.id}</span>
              </Tooltip>
              <span className="subagents-panel__row-status">{jobStatusLabel(job.status, t)}</span>
              <ChevronRight size={12} aria-hidden="true" className="subagents-panel__chevron" />
            </button>
          </li>
        ))}
      </ul>
    </section>
  ) : null;
  // 四缺口④：「最近」段只在 App 注入了跳转出口时成立（数据与出口同源，
  // 无出口的行不渲染——不产生点了没反应的死行）。
  const recentSection = onOpenWorkflowRun && recentWorkflowViews.length > 0 ? (
    <section className="subagents-panel__section" data-wf-recent="true">
      <h3 className="subagents-panel__section-title">
        {t("workspace.workflowRecent")} · {recentWorkflowViews.length}
      </h3>
      <ul className="subagents-panel__list">
        {recentWorkflowViews.map((view) => (
          <WorkflowRunRow key={`wf-recent:${view.runId}`} view={view} now={wallNow} onOpen={onOpenWorkflowRun} variant="ended" />
        ))}
      </ul>
    </section>
  ) : null;
  // tl1548: 空态判定计入后台命令段——只有 bash 在跑时面板不再误读「暂无子代理」。
  // tl1932: 再计入主对话工具执行态行——主对话卡在工具上时面板不再读「暂无」。
  const hasMainTurnToolRow = Boolean(mainTurnTool);
  const empty = running.length === 0 && ended.length === 0 && !hasWorkflowRows && !recentSection && !hasBashRows && !hasMainTurnToolRow;
  const matchesSelected = (entry: SubagentDirectoryEntry): boolean => {
    if (!selectedTarget) return false;
    if (entry.item.id === selectedTarget.id) return true;
    if (selectedTarget.ref && entry.ref === selectedTarget.ref) return true;
    if (selectedTarget.callId && (entry.callId === selectedTarget.callId || entry.item.id === selectedTarget.callId)) return true;
    return false;
  };
  const selected = selectedTarget
    ? running.find(matchesSelected) ?? ended.find(matchesSelected)
    : undefined;
  // tl1109 方案 E: 有打开的子代理内容 ⇒ 抬宽边栏；卸载/取消选中 ⇒ 回落。
  // tl1548: bash 输出详情是同一张「打开的内容面」，纳入同一抬宽判据
  // （bashDetail 缺席时判据逐字节不变）。
  useEffect(() => {
    setSideDockWideActive(detailEnabled && Boolean(selected));
    // tl1426: 同步上报来源标识（详情打开=子代理驱动），App 据此默认 1:1。
    setSubagentsDetailWideActive(detailEnabled && (Boolean(selected) || Boolean(bashDetail)));
    return () => {
      setSideDockWideActive(false);
      setSubagentsDetailWideActive(false);
    };
  }, [detailEnabled, selected, bashDetail, setSideDockWideActive, setSubagentsDetailWideActive]);
  const widenToolbar = onToggleWide ? (
    <div className="subagents-panel__toolbar">
      <button
        type="button"
        className="subagents-panel__wide"
        aria-pressed={wide}
        onClick={() => onToggleWide(!wide)}
      >
        {wide
          ? <FoldHorizontal size={12} aria-hidden="true" />
          : <UnfoldHorizontal size={12} aria-hidden="true" />}
        <span>{t(wide ? "subagentPanel.narrow" : "subagentPanel.widen")}</span>
      </button>
    </div>
  ) : null;
  if (empty) {
    return (
      <div className="subagents-panel" aria-label={t("workspace.subagentsTab")}>
        {/* 任务495 剩余项 (用法引导): the bare "no subagents" line could not
            answer "怎么用 / 只能看活跃么" — the guide line states where rows
            come from, the two sections, the click-to-expand interaction and
            restart persistence. Same faint-text class, no new CSS. */}
        <p className="subagents-panel__empty">{t("subagentPanel.empty")}</p>
        <p className="subagents-panel__empty">{t("subagentPanel.emptyGuide")}</p>
      </div>
    );
  }
  // tl1548: 非分屏态点开后台命令 → 面板体切换为输出详情（与胶囊同语义：
  // 详情替换列表，返回即回列表）。工具条不渲染（详情态无加宽语义）。
  // 分屏态不早退——bash 详情在右栏内容面渲染（见下方 detailEnabled 分支）。
  if (bashDetail && !detailEnabled) {
    return (
      <div className="subagents-panel" aria-label={t("workspace.subagentsTab")}>
        <BashJobOutputDetail
          job={bashDetail}
          tabId=""
          onJobOutput={onJobOutput}
          onBack={() => setBashDetail(null)}
        />
      </div>
    );
  }
  // tl1109 方案 E: detailEnabled 时列表与内容同屏（左列列表、右列只读回放），
  // 复用 1108 的容器与标签组件语义；detailview 原有的返回按钮在同屏形态下
  // 无意义（列表就在旁边），点击它等价于取消选中。
  if (detailEnabled) {
    return (
      <div
        ref={splitRef}
        className={`subagents-panel subagents-panel--split${splitResizing ? " subagents-panel--split-resizing" : ""}`}
        style={splitStyle}
        aria-label={t("workspace.subagentsTab")}
      >
        {widenToolbar}
        <div className="subagents-panel__listpane">
          <section className="subagents-panel__section">
            <h3 className="subagents-panel__section-title">
              {t("subagent.phase.running")} · {running.length + workflowViews.length + (hasMainTurnToolRow ? 1 : 0)}
            </h3>
            {running.length === 0 && !hasWorkflowRows && !hasMainTurnToolRow ? (
              <p className="subagents-panel__section-empty">{t("subagentPanel.runningEmpty")}</p>
            ) : (
              <ul className="subagents-panel__list">
                {/* tl1932: 主对话工具执行态行排在最前（当前主对话正在进行的事）；
                    空闲（prop 缺席）时不占行。 */}
                {mainTurnTool ? <MainTurnToolRow tool={mainTurnTool} /> : null}
                {/* tl1433: 运行中的工作流 run 行并入运行列表（编排任务排在子代理行前）；
                    四缺口③：归属到该 run 的子代理行缩进挂在其下（层级）。 */}
                {workflowViews.map((view) => (
                  <WorkflowRunRow key={`wf:${view.runId}`} view={view} now={wallNow} onOpen={onOpenWorkflowRun}>
                    {workflowChildren.byRun.get(view.runId)?.map((entry) => (
                      <DirectoryRow key={entry.callId || entry.ref || entry.item.id} entry={entry} nested onSelect={() => openSubagent(entry)} onTerminate={onTerminateSubagent} now={wallNow} onContinue={continueBridge} />
                    ))}
                  </WorkflowRunRow>
                ))}
                {workflowChildren.topLevel.map((entry) => (
                  <DirectoryRow
                    key={entry.callId || entry.ref || entry.item.id}
                    entry={entry}
                    onSelect={() => openSubagent(entry)}
                    onTerminate={onTerminateSubagent}
                    now={wallNow}
                    onContinue={continueBridge}
                  />
                ))}
              </ul>
            )}
          </section>
          {/* tl1548: 后台命令段——运行段之后、已结束段之前（运行态任务聚在一处）。 */}
          {bashSection}
          <section className="subagents-panel__section">
            <h3 className="subagents-panel__section-title">
              {t("subagentPanel.ended")} · {ended.length}
            </h3>
            {visibleEnded.length === 0 ? (
              <p className="subagents-panel__section-empty">{t("subagentPanel.endedEmpty")}</p>
            ) : (
              <ul className="subagents-panel__list">
                {visibleEnded.map((entry) => (
                  <DirectoryRow key={entry.item.id} entry={entry} onSelect={() => openSubagent(entry)} />
                ))}
              </ul>
            )}
            {hiddenEnded > 0 && (
              <div className="subagents-panel__foot">
                <button type="button" className="btn btn--small" onClick={() => setRevealed((value) => value + SUBAGENT_DIRECTORY_PAGE_SIZE)}>
                  {t("subagentPanel.showMore", { count: hiddenEnded })}
                </button>
              </div>
            )}
          </section>
          {/* tl1433 四缺口④：刚结束的工作流 run（历史入口）。 */}
          {recentSection}
        </div>
        {/* tl1426③: 列表↔详情拖拽分隔条——拖动实时改 --subagents-list-width，
            松手/键盘持久化，双击回默认 200。绝对定位钉在列表列右边界上
            （drawer-resizer 同款），不改 grid 列结构。 */}
        <button
          type="button"
          className="subagents-panel__splitter"
          role="separator"
          aria-orientation="vertical"
          aria-label={t("subagentPanel.splitResize")}
          aria-valuemin={SUBAGENTS_SPLIT_LIST_MIN_WIDTH}
          aria-valuemax={SUBAGENTS_SPLIT_LIST_MAX_WIDTH}
          aria-valuenow={splitListWidth}
          onPointerDown={startSplitResize}
          onKeyDown={onSplitResizeKeyDown}
          onDoubleClick={resetSplitListWidth}
        />
        {/* tl1548: bash 输出详情与子代理详情互斥——同一张右栏内容面。 */}
        {bashDetail ? (
          <div className="subagents-panel__detailview" data-subagents-bash-detail="true">
            <BashJobOutputDetail
              job={bashDetail}
              tabId=""
              onJobOutput={onJobOutput}
              onBack={() => setBashDetail(null)}
            />
          </div>
        ) : selected ? (
          <SubagentDetailView
            key={selected.callId || selected.ref || selected.item.id}
            entry={selected}
            onBack={() => setSelectedTarget(null)}
            sessionPath={sessionPath}
            onReadSubagent={onReadSubagent}
            onOpenInMain={onOpenInMain}
            transcriptItems={transcriptItems}
          />
        ) : (
          <div className="subagents-panel__detailview">
            <p className="subagents-panel__detailview-note">{t("subagentPanel.pickEntry")}</p>
          </div>
        )}
      </div>
    );
  }
  return (
    <div className="subagents-panel" aria-label={t("workspace.subagentsTab")}>
      {widenToolbar}
      <section className="subagents-panel__section">
        <h3 className="subagents-panel__section-title">
          {t("subagent.phase.running")} · {running.length + workflowViews.length + (hasMainTurnToolRow ? 1 : 0)}
        </h3>
        {running.length === 0 && !hasWorkflowRows && !hasMainTurnToolRow ? (
          <p className="subagents-panel__section-empty">{t("subagentPanel.runningEmpty")}</p>
        ) : (
          <ul className="subagents-panel__list">
            {/* tl1932: 主对话工具执行态行排在最前（当前主对话正在进行的事）；
                空闲（prop 缺席）时不占行。 */}
            {mainTurnTool ? <MainTurnToolRow tool={mainTurnTool} /> : null}
            {/* tl1433: 运行中的工作流 run 行并入运行列表（点击跳出详情语义，
                与子代理行的行内展开/详情不同，走 onOpenWorkflowRun）。
                四缺口③：归属到该 run 的子代理行缩进挂在其下（层级）。 */}
            {workflowViews.map((view) => (
              <WorkflowRunRow key={`wf:${view.runId}`} view={view} now={wallNow} onOpen={onOpenWorkflowRun}>
                {workflowChildren.byRun.get(view.runId)?.map((entry) => (
                  <DirectoryRow
                    key={entry.callId || entry.ref || entry.item.id}
                    entry={entry}
                    nested
                    onSelect={detailEnabled ? () => openSubagent(entry) : undefined}
                    onTerminate={onTerminateSubagent}
                    now={wallNow}
                    onContinue={continueBridge}
                    liveTools={runningLiveTools.get(entry.item.id)}
                  />
                ))}
              </WorkflowRunRow>
            ))}
            {workflowChildren.topLevel.map((entry) => (
              <DirectoryRow
                key={entry.callId || entry.ref || entry.item.id}
                entry={entry}
                onSelect={detailEnabled ? () => openSubagent(entry) : undefined}
                onTerminate={onTerminateSubagent}
                now={wallNow}
                onContinue={continueBridge}
                liveTools={runningLiveTools.get(entry.item.id)}
              />
            ))}
          </ul>
        )}
      </section>
      {/* tl1548: 后台命令段——运行段之后、已结束段之前（运行态任务聚在一处）。 */}
      {bashSection}
      <section className="subagents-panel__section">
        <h3 className="subagents-panel__section-title">
          {t("subagentPanel.ended")} · {ended.length}
        </h3>
        {visibleEnded.length === 0 ? (
          <p className="subagents-panel__section-empty">{t("subagentPanel.endedEmpty")}</p>
        ) : (
          <ul className="subagents-panel__list">
            {visibleEnded.map((entry) => (
              <DirectoryRow
                key={entry.item.id}
                entry={entry}
                onSelect={detailEnabled ? () => openSubagent(entry) : undefined}
              />
            ))}
          </ul>
        )}
        {hiddenEnded > 0 && (
          <div className="subagents-panel__foot">
            <button type="button" className="btn btn--small" onClick={() => setRevealed((value) => value + SUBAGENT_DIRECTORY_PAGE_SIZE)}>
              {t("subagentPanel.showMore", { count: hiddenEnded })}
            </button>
          </div>
        )}
      </section>
      {/* tl1433 四缺口④：刚结束的工作流 run（历史入口）。 */}
      {recentSection}
    </div>
  );
}
