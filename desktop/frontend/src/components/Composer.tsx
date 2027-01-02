import { recoveryStatusText, type RecoveryRetry } from "../lib/recoveryStatus";
import { turnHeartbeatSeconds } from "../lib/workStatus";
import { labFlagEnabled, onLabFlagsChange } from "../lib/labFlags";
import { useStopButton } from "../lib/useStopButton";
import { useRuntimeSession } from "../lib/useRuntimeState";
import { selectCascadeWaitStall } from "../lib/runtimeStateStore";
import {
  stopButtonTier,
  stopButtonLabelSpec,
  stopButtonTitleSpec,
  type StopButtonPhase,
} from "../lib/stopButton";
import { pendingFollowups, confirmFollowup, followupNotSubmitted, followupSessionKey, type PendingFollowup } from "../lib/pendingFollowup";
import { useAppNavigationStore } from "../store/appNavigation";
import { lazy, Suspense, useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { reportBootComposer, type BootSurface } from "../lib/bootTimeline";
import type { CSSProperties, ClipboardEvent, DragEvent, KeyboardEvent, MouseEvent as ReactMouseEvent, PointerEvent as ReactPointerEvent, ReactNode } from "react";
import { ArrowUp, ChevronsDown, ChevronsUp, Columns2, Brain, Check, Clock, CornerDownRight, Crop, Eye, FileText, Folder, FolderInput, FolderOpen, Lightbulb, List, MessageSquare, Plus, RefreshCw, Search, Shield, ShieldAlert, ShieldCheck, Smile, Square, Target, Trash2, Users, Wand2, X, Zap } from "lucide-react";
import { useSessionExperience } from "../lib/sessionExperience";
import { useWorkProcessFoldAggregate } from "../lib/workProcessFoldState";
// tl1508b 修①：状态行折叠/展开持久化偏好（localStorage 单键，跨刷新/重开保持）。
import { setComposerRunStripExpanded, useComposerRunStripExpanded } from "../lib/composerRunStripPreference";
import { asArray } from "../lib/array";
import { foldEffortCurrent, foldEffortMenu } from "../lib/effortTiers";
import { filterAtMatches } from "../lib/atMatches";
import { DedupIndex, sha256 } from "../lib/attachDedup";
import {
  deletePersistedComposerDraft, invalidatePersistedComposerDraftForSubmitted, loadPersistedComposerDraft, persistComposerDraft,
  type PersistedComposerDraft, type PersistedReferenceEntry,
} from "../lib/composerDraftPersistence";
import { bareTabIdFromDraftKey, isSessionScopedDraftKey, parkedStartupDraftStorageKey } from "../lib/composerDraftKey";
import { app, onFilesDropped } from "../lib/bridge";
import { onAnnotatedImageAttachment } from "../lib/imageAnnotationAttach";
import { reportFrontendLog } from "../lib/frontendLog";
import { steerInboxItemForActiveTurn } from "../lib/inboxSubmit";
import { formatInboxError, isInboxItemMissing } from "../lib/inboxError";
import { inboxScopeKey, mergeGuidanceTexts, mergeGuidanceWithNext, retireSubmittedGuidance } from "../lib/composerInboxQueue";
import { useCollabGuidanceMergeEnabled } from "../lib/collabGuidanceMergePreference";
import { useComposerInboxRefresh } from "../lib/useComposerInboxRefresh";
import { useComposerImeGuard } from "../lib/useComposerImeGuard";
import { useComposerCommandCatalog } from "../lib/useComposerCommandCatalog";
import { guidanceIsDelivering, guidanceIsInFlight, guidanceNeedsRetry, guidanceTextMatches, kickIdleGuidance, markGuidanceQueued } from "../lib/composerGuidance";
import { canUsePromptHistory, composerEnterAction, composerEscapeAction, composerMenuKeyAction, insertComposerNewline, isFnKeyEvent, isImeKeyEvent, promptHistoryDirectionFromEvent } from "../lib/composerKeyboard";
import { cacheGeneration, hasMoreOlder, loadOlder } from "../lib/composerHistory";
const PromptHistoryPicker = lazy(() =>
  import("./PromptHistoryPicker").then((m) => ({ default: m.PromptHistoryPicker })),
);
// 任务 940：权限档位下拉框形态（实验室-界面-视图布局开关开时启用）——
// 复用仓内 select 家族 SettingsSelect（AnchoredPopover listbox，不新造）。
import { SettingsSelect } from "./SettingsSelect";
import { sessionTurnsLabel } from "../lib/sessionTurnsPresentation";
import { useI18n, type Translator } from "../lib/i18n";
import { formatDurationLabel, formatRelativeAgeLabel } from "../lib/durationFormat";
import { formatModelCompactTrigger } from "../lib/modelRefLabel";
import { detectShortcutPlatform, formatShortcutCombo, isReservedComposerHistoryShortcut, matchesShortcut, useShortcutComboLabel } from "../lib/keyboardShortcuts";
import { fallbackCopyText } from "../lib/clipboard";
import {
  commandAvailableAtSlashPosition,
  commandUsesStructuredInvocation,
  invocationRequests,
  replaceInvocationTextRange,
  serializeInvocationSubmit,
  typedStructuredInvocationDraft,
  trimInvocationDraft,
  type ComposerInvocation,
  type StructuredInvocationSubmit,
} from "../lib/invocationDisplay";
import { formatTokens } from "../lib/format";
import {
  estimateRawTokensFromChars,
  estimateRawTokensFromText,
  roundEstimatedTokens,
} from "../lib/tokenEstimate";
import type { CancelOutcome } from "../lib/inboxCancel";
import type { JobView, BackgroundRuntimeView } from "../lib/types";
const CapsuleIndicator = lazy(() => import("./CapsulePanel").then((m) => ({ default: m.CapsuleIndicator })));
import type { ControllerLiveStore } from "../lib/useController";
import { clearLayoutSize, loadOptionalLayoutSize, saveLayoutSize } from "../lib/layoutPreferences";
import { createRafResizeUpdater } from "../lib/resizeDrag";
import { observeComposerMenuViewport } from "../lib/composerMenuViewport";
import { composerReservedHeight, resolveComposerContentSizing } from "../lib/composerSizing";
import { useToast } from "../lib/toast";
import { isPausedRead, readStatusLabel, turnPhaseStatusLabel } from "../lib/readStatus";
import { turnTallyLabel } from "../lib/turnToolTally";
import { type CollaborationMode, type CommandInfo, type ComposerInsertRequest, type ContextInfo, type DirEntry, type EffortInfo, type GoalRuntime, type HistoryMessage, type Mode, type PromptHistoryEntry, type QualityFloor, type SessionMeta, type SessionPointer, type SessionReference, type SlashArgItem, type SlashArgsResult, type ToolApprovalMode, type BalanceInfo, type WireReadStatus } from "../lib/types";
// tl2173: @ sessions: reuses the contact-name cache (15s TTL) so picking a
// session never issues a second directory request, and falls back to short
// contact ids for same-name disambiguation.
import { rememberCollabContactNames, shortContactId } from "../lib/collabContactNames";
import { ComposerPinnedFilesShelf } from "./ComposerPinnedFilesShelf";
import {
  formatWorkspaceReference,
  parseWorkspaceReference,
  readWorkspaceReferenceDrag,
  WORKSPACE_REF_DRAG_TYPE,
} from "../lib/workspaceDrag";
import { QuickCommandMenu, SlashMenu, sortSlashCommandsForMenu } from "./SlashMenu";
import { ArgMenu } from "./ArgMenu";
import { ANCHORED_POPOVER_CLOSE_MS, AnchoredPopover } from "./AnchoredPopover";
import { ComposerChoice } from "./ComposerChoice";
const ModelSwitcher = lazy(() => import("./ModelSwitcher").then((module) => ({ default: module.ModelSwitcher })));
import type { QuickCommandEntry } from "../lib/settingsViewTypes";
import { Tooltip } from "./Tooltip";
const RecoveryWaitBanner = lazy(() => import("./RecoveryWaitBanner").then((module) => ({ default: module.RecoveryWaitBanner })));
// 任务 869：emoji 面板本体（含 catalog 数据）走 lazy chunk，initial 面只保留入口按钮。
const EmojiPicker = lazy(() => import("./EmojiPicker").then((module) => ({ default: module.EmojiPicker })));
import { ComposerContextCard } from "./ComposerContextCard";
import { Markdown } from "./Markdown";
import { CodeViewer } from "./CodeViewer";
import { ContextWindowRing } from "./ContextWindowRing";
const ImageViewer = lazy(() => import("./ImageViewer").then((m) => ({ default: m.ImageViewer })));
const ScreenshotOverlay = lazy(() => import("./ScreenshotOverlay").then((m) => ({ default: m.ScreenshotOverlay })));
import type { PendingGuidance } from "./ComposerGuidanceShelf";
import {
  RichComposerInput,
  slashQueryAt,
  type RichComposerChangeOrigin,
  type RichComposerInputHandle,
  type RichComposerSelection,
  type RichSlashQuery,
} from "./RichComposerInput";
import { VirtualMenu } from "./VirtualMenu";
import { activeFileReferenceToken, dirEntryMenuLabel, dirEntrySubmitPath } from "./FileReferenceMenu";
import { activeRefTokenAt, activePastChatTokenAt, escapeRefPath, unescapeRefPath } from "../lib/refToken";
// tl2409 批 A：对象引用拖放载荷、统一格式化入口、指针行序列化下沉件。
import {
  hasObjectRefDrag,
  onObjectRefDrop,
  readObjectRefDrag,
  type ObjectRefDragPayload,
} from "../lib/objectRefDrag";
import {
  buildPlaceholderInsert,
  countPlaceholderHits,
  danglingPlaceholderSlots,
  formatNumberedReferenceBlock,
  guidanceTextHasNumberedReference,
  referenceEntryKindOf,
  removePlaceholderHits,
  sanitizeEntryTitle,
} from "../lib/referenceEntries";
import { buildRefSummary, shortRefId } from "../lib/refSummary";
// 兼容 re-export（tl2173 既有测试与外部调用面不变；SESSION_POINTERS_MENU_ITEM
// 仍在本文件定义）。
export { formatSessionPointerEntryLine, formatSessionPointersContext } from "../lib/sessionPointerLines";
import { ContextMenu, contextMenuPointFromEvent, type ContextMenuItem, type ContextMenuPoint } from "./ContextMenu";
import {
  formatSelectedTextContext,
  formatSelectionLabel,
  languageFor,
  normalizeSelectedText,
  selectedTextSnippet,
  type SelectedTextInsertRequest,
  type SelectedTextReference,
} from "../lib/selectedTextContext";
import { formatGoalWorkTime } from "../lib/goalRuntime";
import { ComposerContentMenuActions } from "./ComposerContentMenuActions";
import { useTick } from "../lib/workStatus";
const DraftRewriteBudgetDialog = lazy(() =>
  import("./DraftRewriteBudgetDialog").then((m) => ({ default: m.DraftRewriteBudgetDialog })),
);
import { traceDraftRewrite } from "../lib/draftRewriteTraceBridge";

interface Attachment {
  path: string;
  previewUrl?: string;
  displayName?: string;
}

interface AttachmentDedupKey {
  hash: string;
  source: string;
}

export interface WorkspaceReference {
  path: string;
  isDir?: boolean;
  displayPath?: string;
}

const LONG_PASTE_MIN_CHARS = 2000;
const LONG_PASTE_MIN_LINES = 20;
const COMPOSER_MIN_HEIGHT = 104;
const COMPOSER_DEFAULT_HEIGHT = 140;
const COMPOSER_MAX_HEIGHT = 360;
// Height reserved for the in-card run strip while a turn runs; applied via a
// CSS calc so --composer-height always stays in "logical height" space.
const COMPOSER_RUN_STRIP_RESERVED = 30;
// tl1508：状态行截断版展开后的预留高度（主行 30 + 明细行 ~26）；resized 定高
// 卡靠它把展开层一并算进卡片高度，展开不挤压输入区。
const COMPOSER_RUN_STRIP_EXPANDED_RESERVED = 56;
const COMPOSER_MAX_VIEWPORT_RATIO = 0.4;
const COMPOSER_AUTO_RESERVED_HEIGHT = 58;
// tl1508：meta 行（按钮行）折行判定与预留高度换算的实测基准。判定用实测
// offsetHeight > 56px 即两行——661px 实测教训：固定宽度阈值无法覆盖 lab 开关/
// effort/审批档组合带来的内容宽差异，行高实测不依赖任何宽度假设。单行名义
// 高度 = 控件 32px + meta 上下 padding 11px ≈ 43px；jsdom（offsetHeight 恒 0）
// 走 COMPOSER_AUTO_RESERVED_HEIGHT 原值回退，既有测量读数不变。
const COMPOSER_META_ONE_ROW_MAX_HEIGHT = 56;
const COMPOSER_META_NOMINAL_HEIGHT = 43;
const PROMPT_HISTORY_PREFETCH_REMAINING = 3;
const FILE_REF_SEARCH_CACHE_TTL_MS = 5000;
// tl1931 档①: the stop delivery round-trip is a local IPC hop (sub-second
// healthy); an invoke still unsettled after this bound is a delivery failure —
// the request may never have reached the backend, so the surface must say so
// and release the cancel-settling gate instead of disabling the stop exit
// forever. Generous so a merely slow round-trip never false-fires.
const STOP_DELIVERY_TIMEOUT_MS = 10_000;
const ComposerGuidanceShelf = lazy(() => import("./ComposerGuidanceShelf").then((module) => ({ default: module.ComposerGuidanceShelf })));
type PastedBlock = { label: string; text: string };

type FileRefSearchCacheEntry = {
  entries: DirEntry[];
  cachedAt: number;
};

type ComposerDraft = {
  text: string;
  invocations: ComposerInvocation[];
  attachments: Attachment[];
  workspaceRefs: WorkspaceReference[];
  pastedBlocks: PastedBlock[];
  openPastedLabels: string[];
  sessionRefs: SessionReference[];
  sessionPointers: SessionPointer[];
  selectedTextRefs: SelectedTextReference[];
  attachmentDedupKeys: Record<string, AttachmentDedupKey>;
  nextPasteId: number;
  historyIndex: number;
  savedText: string;
  pendingGuidance: PendingGuidance[];
  guidanceExpanded: boolean;
  guidanceSendingId: string | null;
  pendingPaste: number;
  submitting: boolean;
};

type ComposerEditSnapshot = {
  text: string;
  invocations: ComposerInvocation[];
  pastedBlocks: PastedBlock[];
  openPastedLabels: string[];
  // tl2409 批 A（R5）：引用条目与编号随同一次撤销/重做——首次插入的撤销
  // = 去掉新条目 + 去掉本次文字；复用插入的撤销 = 只撤本次文字。
  sessionPointers: SessionPointer[];
  nextPasteId: number;
  selection: RichComposerSelection;
};

type ComposerEditTransaction = {
  before: ComposerEditSnapshot;
  after: ComposerEditSnapshot;
  nativeBarrierBefore: boolean;
  nativeBarrierAfter: boolean;
};

type ComposerEditHistory = {
  undo: ComposerEditTransaction[];
  redo: ComposerEditTransaction[];
  undoNativeBarrier: boolean;
  redoNativeBarrier: boolean;
};

type WebkitFileEntry = {
  isDirectory?: boolean;
};

type GuidanceReceiptTracker = {
  start(draftKey: string): void;
  recordConsumed(draftKey: string, itemId: string): void;
  takeConsumed(draftKey: string, itemId: string): boolean;
  finish(draftKey: string): void;
};

const DEFAULT_COMPOSER_DRAFT_KEY = "__default_composer_draft__";
const MAX_COMPOSER_EDIT_HISTORY = 50;
function createGuidanceReceiptTracker(): GuidanceReceiptTracker {
  const inFlight = new Map<string, number>();
  const consumedBeforeReceipt = new Map<string, Set<string>>();
  return {
    start(draftKey) {
      inFlight.set(draftKey, (inFlight.get(draftKey) ?? 0) + 1);
    },
    recordConsumed(draftKey, itemId) {
      if ((inFlight.get(draftKey) ?? 0) === 0) return;
      const consumed = consumedBeforeReceipt.get(draftKey) ?? new Set<string>();
      consumed.add(itemId);
      consumedBeforeReceipt.set(draftKey, consumed);
    },
    takeConsumed(draftKey, itemId) {
      return consumedBeforeReceipt.get(draftKey)?.delete(itemId) ?? false;
    },
    finish(draftKey) {
      const remaining = (inFlight.get(draftKey) ?? 1) - 1;
      if (remaining > 0) {
        inFlight.set(draftKey, remaining);
        return;
      }
      inFlight.delete(draftKey);
      consumedBeforeReceipt.delete(draftKey);
    },
  };
}

function lineCount(s: string): number {
  if (s === "") return 0;
  return s.split(/\r\n|\r|\n/).length;
}

function shouldFoldPaste(s: string): boolean {
  return s.length >= LONG_PASTE_MIN_CHARS || lineCount(s) >= LONG_PASTE_MIN_LINES;
}

function renderPastedBlock(block: PastedBlock): string {
  return `${block.label}\n\n--- Begin ${block.label} ---\n${block.text}\n--- End ${block.label} ---`;
}

function baseName(path: string): string {
  const clean = path.replace(/[\\/]+$/, "");
  return clean.split(/[\\/]/).filter(Boolean).pop() ?? path;
}

function attachmentName(attachment: Attachment): string {
  return (attachment.displayName || baseName(attachment.path) || "attachment").trim();
}

function attachmentExt(name: string): string {
  const dot = name.lastIndexOf(".");
  return dot >= 0 ? name.slice(dot + 1).toUpperCase() : "";
}

function hasImageAttachments(items: Attachment[]): boolean {
  return items.some((attachment) => Boolean(attachment.previewUrl));
}

// 任务 1008：音频附件按路径扩展名识别（MIME 在拖拽/粘贴入口不可靠）。
const AUDIO_ATTACHMENT_EXTS = ["mp3", "wav", "flac", "m4a", "ogg"];
const AUDIO_ATTACHMENT_MAX_BYTES = 50 * 1024 * 1024;
// tl 999 联动：收件箱单条 16MiB、>4MiB 软提醒不阻断——音频内嵌随请求走，同阈值提示。
const AUDIO_SOFT_REMIND_BYTES = 4 * 1024 * 1024;

function audioAttachmentExt(name: string): string {
  const dot = name.lastIndexOf(".");
  const ext = dot >= 0 ? name.slice(dot + 1).toLowerCase() : "";
  return AUDIO_ATTACHMENT_EXTS.includes(ext) ? ext : "";
}

function isAudioFile(file: File): boolean {
  return file.type.startsWith("audio/") || Boolean(audioAttachmentExt(file.name));
}

function hasAudioAttachments(items: Attachment[]): boolean {
  return items.some((attachment) => Boolean(audioAttachmentExt(attachmentName(attachment))));
}

// tl1767：视频附件按路径扩展名识别（与音频同构，MIME 在拖拽/粘贴入口不可靠）。
const VIDEO_ATTACHMENT_EXTS = ["mp4", "mov", "webm", "mkv", "avi"];
const VIDEO_ATTACHMENT_MAX_BYTES = 50 * 1024 * 1024;
// 与音频同口径：>4MiB 软提醒不阻断——视频内嵌随请求走，同阈值提示。
const VIDEO_SOFT_REMIND_BYTES = 4 * 1024 * 1024;

// tl2277：图片附件单件 50MiB 预算闸（与 audio/video 的 50MiB 同口径；后端
// control.imageAttachmentLimit 同源——provider.MaxImageAttachmentBytes=50<<20）。
// File 对象入口（粘贴/拖拽/文件选择）在 base64 编码前用 file.size 预检拒收，
// 原生剪贴板与 OS 路径拖拽没有 File.size，靠后端闸拒收后按错误文本分类提示。
const IMAGE_ATTACHMENT_MAX_BYTES = 50 * 1024 * 1024;
// 后端拒收错误的固定分类锚（control.ErrImageAttachmentTooLarge 的 Error()
// 文本，随桌面桥原样上抛）；改动须与 internal/control/attachments.go 同笔。
const IMAGE_TOO_LARGE_ERROR_MARKER = "50 MB inline limit";

function isImageTooLargeError(error: unknown): boolean {
  return String(error ?? "").includes(IMAGE_TOO_LARGE_ERROR_MARKER);
}

function videoAttachmentExt(name: string): string {
  const dot = name.lastIndexOf(".");
  const ext = dot >= 0 ? name.slice(dot + 1).toLowerCase() : "";
  return VIDEO_ATTACHMENT_EXTS.includes(ext) ? ext : "";
}

function isVideoFile(file: File): boolean {
  return file.type.startsWith("video/") || Boolean(videoAttachmentExt(file.name));
}

function hasVideoAttachments(items: Attachment[]): boolean {
  return items.some((attachment) => Boolean(videoAttachmentExt(attachmentName(attachment))));
}

function displayRefName(name: string): string {
  return name.replace(/[\[\]\(\)\r\n]+/g, " ").replace(/\s+/g, " ").trim() || "attachment";
}

function formatAttachmentDisplayReference(attachment: Attachment): string {
  return `@[${displayRefName(attachmentName(attachment))}](${attachment.path})`;
}

function sortComposerAttachments(items: Attachment[]): Attachment[] {
  return [...items].sort((a, b) => {
    const ai = a.previewUrl ? 0 : 1;
    const bi = b.previewUrl ? 0 : 1;
    return ai - bi;
  });
}

function workspaceReferenceKey(ref: WorkspaceReference): string {
  return `${ref.isDir ? "dir" : "file"}:${ref.path}`;
}

// tl2409 批 A（R6b/c）：# 触发放宽——activePastChatTokenAt（lib/refToken）
// 以光标为锚返回起止位置；token 后接空白/换行同样处于触发态，前须行首或
// 空白。识别与替换共用同一段范围（禁长度倒推）。

export function composerPickFileEntry(
  text: string,
  token: { start: number; end: number; raw: string } | null,
  atDir: string,
  entry: DirEntry,
): { text: string; caret: number; workspaceRef?: WorkspaceReference } {
  // tl2409（R6c）：按 token 起止切片——只动 [start, end)，前后文本逐字
  // 保留；不再从全文长度倒推 @ 位置，也不再吞掉 token 之后的内容。
  const start = Math.max(0, Math.min(token?.start ?? text.length, text.length));
  const end = Math.max(start, Math.min(token?.end ?? text.length, text.length));
  const prefix = text.slice(0, start);
  const suffix = text.slice(end);
  const refPath = dirEntrySubmitPath(entry, atDir);
  if (entry.path || entry.displayPath) {
    return {
      text: prefix + suffix,
      caret: prefix.length,
      workspaceRef: { path: refPath, isDir: entry.isDir, displayPath: entry.displayPath },
    };
  }
  // Inline fallback: escape whitespace so the ref survives @-token parsing.
  const inline = "@" + escapeRefPath(refPath) + (entry.isDir ? "/" : " ");
  return { text: prefix + inline + suffix, caret: prefix.length + inline.length };
}

// tl2409 批 A（R10）：条目 → 持久化最小信息面（draftTo 与写穿 effect 共用）。
function persistReferenceEntries(pointers: SessionPointer[]): PersistedReferenceEntry[] {
  return pointers.map((pointer) => ({
    ...(pointer.kind !== undefined ? { kind: pointer.kind } : {}),
    ...(pointer.slot !== undefined ? { slot: pointer.slot } : {}),
    ...(pointer.contactId ? { contactId: pointer.contactId } : {}),
    ...(pointer.topicId !== undefined ? { topicId: pointer.topicId } : {}),
    title: pointer.title,
    ...(pointer.purpose !== undefined ? { purpose: pointer.purpose } : {}),
    ...(pointer.open !== undefined ? { open: pointer.open } : {}),
    ...(pointer.refId !== undefined ? { refId: pointer.refId } : {}),
    ...(pointer.groupId !== undefined ? { groupId: pointer.groupId } : {}),
    ...(pointer.groupTitle !== undefined ? { groupTitle: pointer.groupTitle } : {}),
    ...(pointer.projectName !== undefined ? { projectName: pointer.projectName } : {}),
    ...(pointer.projectRoot !== undefined ? { projectRoot: pointer.projectRoot } : {}),
    ...(pointer.contactState !== undefined ? { contactState: pointer.contactState } : {}),
  }));
}

// tl2409 批 A（R10/A13）：持久化条目 → 组件内引用条目。旧草稿（无 kind /
// slot）→ kind 视为 session、按当前顺序补编号（取 max+1 递补）；已有有效
// 号与空洞原样保留（编号一经分配不重排）。新草稿被旧版本读到时未知字段
// 按 JSON 语义自然忽略（双向兼容）。
function normalizeReferenceEntries(entries: PersistedReferenceEntry[]): SessionPointer[] {
  const out: SessionPointer[] = [];
  let maxSlot = 0;
  for (const entry of entries) {
    const slot = Number.isInteger(entry.slot) && (entry.slot ?? 0) > 0 ? (entry.slot as number) : 0;
    if (slot > maxSlot) maxSlot = slot;
    const kind = entry.kind === "topicGroup" || entry.kind === "project" || entry.kind === "projectGroup" || entry.kind === "session"
      ? entry.kind
      : "session";
    out.push({
      contactId: typeof entry.contactId === "string" ? entry.contactId : "",
      ...(entry.topicId !== undefined ? { topicId: entry.topicId } : {}),
      title: typeof entry.title === "string" ? entry.title : "",
      ...(entry.purpose !== undefined ? { purpose: entry.purpose } : {}),
      ...(entry.open !== undefined ? { open: entry.open } : {}),
      kind,
      ...(slot > 0 ? { slot } : {}),
      ...(entry.refId !== undefined ? { refId: entry.refId } : {}),
      ...(entry.groupId !== undefined ? { groupId: entry.groupId } : {}),
      ...(entry.groupTitle !== undefined ? { groupTitle: entry.groupTitle } : {}),
      ...(entry.projectName !== undefined ? { projectName: entry.projectName } : {}),
      ...(entry.projectRoot !== undefined ? { projectRoot: entry.projectRoot } : {}),
      ...(entry.contactState === "missing" || entry.contactState === "unverified" ? { contactState: entry.contactState } : {}),
    });
  }
  for (const pointer of out) {
    if (pointer.slot === undefined) {
      maxSlot += 1;
      pointer.slot = maxSlot;
    }
  }
  return out;
}

function emptyComposerDraft(): ComposerDraft {
  return {
    text: "",
    invocations: [],
    attachments: [],
    workspaceRefs: [],
    pastedBlocks: [],
    openPastedLabels: [],
    sessionRefs: [],
    sessionPointers: [],
    selectedTextRefs: [],
    attachmentDedupKeys: {},
    nextPasteId: 1,
    historyIndex: -1,
    savedText: "",
    pendingGuidance: [],
    guidanceExpanded: false,
    guidanceSendingId: null,
    pendingPaste: 0,
    submitting: false,
  };
}

function cloneComposerDraft(draft: ComposerDraft): ComposerDraft {
  return {
    text: draft.text,
    invocations: draft.invocations.map((invocation) => ({ ...invocation, command: { ...invocation.command } })),
    attachments: [...draft.attachments],
    workspaceRefs: [...draft.workspaceRefs],
    pastedBlocks: [...draft.pastedBlocks],
    openPastedLabels: [...draft.openPastedLabels],
    sessionRefs: [...draft.sessionRefs],
    sessionPointers: [...draft.sessionPointers],
    selectedTextRefs: draft.selectedTextRefs.map((reference) => ({ ...reference })),
    attachmentDedupKeys: { ...draft.attachmentDedupKeys },
    nextPasteId: draft.nextPasteId,
    historyIndex: draft.historyIndex,
    savedText: draft.savedText,
    pendingGuidance: draft.pendingGuidance.map((item) => ({ ...item })),
    guidanceExpanded: draft.guidanceExpanded,
    guidanceSendingId: draft.guidanceSendingId,
    pendingPaste: draft.pendingPaste,
    submitting: draft.submitting,
  };
}

// 任务 825：启动期草稿是否值得迁移——文本/粘贴块/附件任一非空才算用户输入。
// 与持久化层 empty 判定口径一致（workspaceRefs/invocations 不参与）。
// tl2409（R10）：纯引用草稿也算非空——正文空、条目在场时同样不能被丢。
function startupCarryIsNotEmpty(draft: ComposerDraft): boolean {
  return Boolean(String(draft.text ?? "").trim())
    || draft.pastedBlocks.length > 0
    || draft.attachments.length > 0
    || draft.sessionPointers.length > 0;
}

function attachmentDedupFromKeys(keys: Record<string, AttachmentDedupKey>): DedupIndex {
  const index = new DedupIndex();
  for (const key of Object.values(keys)) {
    index.add(key.hash, key.source);
  }
  return index;
}

function draftHasAttachmentDedupKey(draft: ComposerDraft, key: AttachmentDedupKey): boolean {
  return Object.values(draft.attachmentDedupKeys).some((existing) => existing.hash === key.hash && existing.source === key.source);
}

function fileKey(file: File): string {
  return `${file.name}:${file.type}:${file.size}:${file.lastModified}`;
}

function clipboardFiles(data: DataTransfer): File[] {
  const files = Array.from(data.files);
  const seen = new Set(files.map(fileKey));
  for (const item of Array.from(data.items)) {
    if (item.kind !== "file") continue;
    const file = item.getAsFile();
    if (!file) continue;
    const key = fileKey(file);
    if (seen.has(key)) continue;
    seen.add(key);
    files.push(file);
  }
  return files;
}

function clipboardHasImageHint(data: DataTransfer): boolean {
  const imageType = (value: string) => {
    const type = value.toLowerCase();
    return type.startsWith("image/") || type.includes("png") || type.includes("jpeg") || type.includes("jpg") || type.includes("tiff");
  };
  return Array.from(data.items).some((item) => imageType(item.type)) || Array.from(data.types).some(imageType);
}

function isPasteShortcut(e: KeyboardEvent<HTMLElement>): boolean {
  return e.key.toLowerCase() === "v" && (e.metaKey || e.ctrlKey) && !e.altKey;
}

async function dataURLHash(dataUrl: string): Promise<string> {
  try {
    const res = await fetch(dataUrl);
    return sha256(await res.blob());
  } catch {
    return "";
  }
}

function composerMaxHeight(): number {
  if (typeof window === "undefined") return COMPOSER_MAX_HEIGHT;
  return Math.max(COMPOSER_MIN_HEIGHT, Math.min(COMPOSER_MAX_HEIGHT, Math.floor(window.innerHeight * COMPOSER_MAX_VIEWPORT_RATIO)));
}

// The rendered card includes the run strip while a turn runs; subtract it to
// recover the user's logical height when measuring from the DOM.
function composerLogicalHeight(card: HTMLElement): number {
  const strip = card.querySelector(".composer-run-strip");
  const stripHeight = strip ? strip.getBoundingClientRect().height : 0;
  return card.getBoundingClientRect().height - stripHeight;
}

function clampComposerHeight(height: number): number {
  return Math.min(Math.max(Math.round(height), COMPOSER_MIN_HEIGHT), composerMaxHeight());
}

function loadComposerHeight(): number | null {
  return loadOptionalLayoutSize("composerHeight", clampComposerHeight) ?? clampComposerHeight(COMPOSER_DEFAULT_HEIGHT);
}

// tl1299：run-strip 运行时长改走统一格式化（<1h → "Nm SSs"；≥1h → "Hh Mm SSs"；
// ≥1d → "Dd Hh"），替代旧的无小时 "4507m 46s" 形态。en 风格契约见
// lib/durationFormat.ts 模块头。
function fmtElapsed(ms: number, t: Translator): string {
  return formatDurationLabel(Math.floor(ms / 1000), t);
}

// tl2671: the cascade-wait strip's elapsed grain — minute grain on purpose: the
// wait is bounded at ~10 min (DefaultCascadeAskWait), a stopwatch invites
// misreading a bounded delegation as a hang.
function fmtCascadeWaitElapsed(ms: number, t: Translator): string {
  const minutes = Math.floor(ms / 60_000);
  return minutes >= 1 ? t("composer.cascadeWaitElapsedMinutes", { n: minutes }) : t("composer.cascadeWaitElapsedUnder");
}

// --- past:chats hover preview helpers (PR-C2) ---
// Pure formatting helpers used by the past:chats list tooltip. They never read
// from disk, never call PreviewSession — they only shape the data that already
// lives in the SessionMeta snapshot we fetched on entry.
const PAST_CHAT_PREVIEW_MAX = 200;

function truncatePreview(value?: string, max = PAST_CHAT_PREVIEW_MAX): string {
  const text = (value || "").trim();
  if (text.length <= max) return text;
  return `${text.slice(0, max)}...`;
}

function fmtSessionTime(value?: number): string {
  if (!value) return "";
  const d = new Date(value);
  if (Number.isNaN(d.getTime())) return "";
  const yyyy = d.getFullYear();
  const mm = String(d.getMonth() + 1).padStart(2, "0");
  const dd = String(d.getDate()).padStart(2, "0");
  const hh = String(d.getHours()).padStart(2, "0");
  const mi = String(d.getMinutes()).padStart(2, "0");
  return `${yyyy}-${mm}-${dd} ${hh}:${mi}`;
}

function pastChatTitle(session: SessionMeta): string {
  return session.title || session.topicTitle || session.preview || "Untitled";
}


// --- past:chats session reference → prompt context (PR-B) ---
// Send-side helpers for "@past:chats" session references. PR-A wired the menu and
// the composer-context card; this layer reads each referenced session through the
// existing PreviewSession API and prepends a compact user/assistant transcript to
// submitText so the model sees the referenced chat as background context.
const SESSION_REF_MAX_MESSAGES = 30;
const SESSION_REF_MAX_CHARS = 20_000;
const PAST_CHATS_MENU_ITEM = "past:chats";

// limitSessionMessages keeps the most recent useful messages within a char budget.
// Walks from the end so the truncation is always "drop the oldest", which matches
// the intuition that the latest turns are the relevant ones for follow-up.
function limitSessionMessages(
  messages: HistoryMessage[],
  maxMessages = SESSION_REF_MAX_MESSAGES,
  maxChars = SESSION_REF_MAX_CHARS,
): { messages: HistoryMessage[]; truncated: boolean } {
  const useful = messages
    .filter(
      (m) =>
        (m.role === "user" || m.role === "assistant") &&
        typeof m.content === "string" &&
        m.content.trim().length > 0,
    )
    .slice(-maxMessages);
  const result: HistoryMessage[] = [];
  let total = 0;
  let truncated = useful.length >= maxMessages;
  for (let i = useful.length - 1; i >= 0; i--) {
    const msg = useful[i];
    const content = msg.content.trim();
    if (total + content.length > maxChars) {
      truncated = true;
      break;
    }
    result.unshift({ ...msg, content });
    total += content.length;
  }
  if (result.length < useful.length) truncated = true;
  return { messages: result, truncated };
}

// formatSessionContext renders one referenced session as a labelled transcript.
// Falls back to a "no usable messages" note when filtering empties the list so
// the model still sees that something was referenced.
function formatSessionContext(
  ref: SessionReference,
  messages: HistoryMessage[],
  truncated: boolean,
  t: Translator,
): string {
  const body = messages
    .map((m) => `${m.role === "user" ? t("composer.sessionContextUser") : t("composer.sessionContextAssistant")}: ${m.content.trim()}`)
    .join("\n\n");
  return [
    `[${t("composer.sessionContextSession", { title: ref.title })}]`,
    truncated ? t("composer.sessionContextTruncated") : "",
    body || t("composer.sessionContextEmpty"),
  ]
    .filter(Boolean)
    .join("\n");
}

// tl2413（批 B）A32：附带结果统计——每会话实际纳入条数/失败态，供气泡内
// 附带对话卡（R1「不编号」）与 R5 说明文案（「已附带 N 条」「无可用对话内
// 容」「读取失败，未附带内容」；截断不翻译成「已省略」、零条不写「会话为
// 空」）。文本产物与原逐字一致（不因统计改字）。
export interface SessionContextRefStats {
  title: string;
  count: number;
  failed: boolean;
}

// buildSessionContext reads each referenced session, formats the most recent
// slice, and joins them with a separator. A single failed read must not block
// the others; a localized read-failure note marks the bad one and the
// remaining refs still flow through.
async function buildSessionContext(refs: SessionReference[], t: Translator): Promise<{ text: string; perRef: SessionContextRefStats[] }> {
  if (refs.length === 0) return { text: "", perRef: [] };
  const perRef: SessionContextRefStats[] = [];
  let context = `${t("composer.sessionContextHeader")}\n\n`;
  for (const ref of refs) {
    try {
      const raw = await app.PreviewSession(ref.path);
      const limited = limitSessionMessages(asArray(raw));
      context += `${formatSessionContext(ref, limited.messages, limited.truncated, t)}\n\n---\n\n`;
      perRef.push({ title: ref.title, count: limited.messages.length, failed: false });
    } catch (error) {
      console.error("[past:chats] failed to preview session", ref.path, error);
      context += `[${t("composer.sessionContextSession", { title: ref.title })}]\n${t("composer.sessionContextReadFailed")}\n\n---\n\n`;
      perRef.push({ title: ref.title, count: 0, failed: true });
    }
  }
  context += `${t("composer.sessionContextFooter")}\n`;
  return { text: context, perRef };
}

// --- sessions: pointer-only references (tl2173) ---
// Send-side serialization for "@ sessions:" picks. Unlike past:chats (which
// reads transcripts through PreviewSession) this layer NEVER touches session
// content: it formats a self-describing pointer line (title + contact_id +
// topic_id + a session_hub tail hint) so the model locates and reads the
// session itself. Pure and synchronous — no bridge calls by design; the
// red-line test asserts app.PreviewSession stays at zero calls on this path.
// tl2409 批 A：序列化本体下沉到 lib/sessionPointerLines.ts（统一格式化入口
// 逐字同源复用 + 避免组件↔lib 循环依赖），本文件 re-export 保持调用面不变。
export const SESSION_POINTERS_MENU_ITEM = "sessions:";

export function Composer({
  running,
  collaborationMode,
  toolApprovalMode,
  qualityFloor,
  floorInferred,
  turnPhase,
  readStatuses,
  goal,
  goalStatus,
  goalRuntime,
  cwd,
  modelLabel,
  commandCatalog,
  imageInputEnabled = true,
  imageUnderstandingEnabled = false,
  audioInputEnabled = true,
  videoInputEnabled = true,
  attachmentInputEnabled = true,
  tabId, turnId,
  bootSurface,
  effort,
  effortApplying = false,
  modelApplying = false,
  onSend,
  splitTarget = "primary",
  onSplitTargetChange,
  splitActive = false,
  onSteer,
  onQueueGuidanceBubble,
  localDurableGuidance = true,
  onCancel,
  stopLevel,
  stopDeadlineUnix,
  turnRuntimeState,
  currentToolLabel,
  lastTurnEventAt,
  stopDeliveryTimeoutMs,
  unconfirmedEnvelopeMs,
  onCycleMode,
  onSetMode,
  onSetCollaborationMode,
  onSetToolApprovalMode,
  onSetQualityFloor,
  onToggleYoloApprovalMode,
  onClearGoal,
  onPauseGoal,
  onResumeGoal,
  onSwitchModel,
  onSetEffort,
  quickCommands,
  historyPickerEnabled = false,
  onInsertQuickCommand,
  onManageQuickCommands,
  autopilotOn = false,
  insertRequest,
  selectedTextRequest,
  disabled,
  submitDisabled = false,
  submitDisabledReason,
  readOnly = false,
  // tl1664: custom copy for the read-only state — the channel's default
  // ("渠道会话只读") does not describe the subagent replay surface; the
  // caller supplies the accurate reason when it flips readOnly for its own
  // surface. Undefined keeps the default byte-for-byte.
  readOnlyNotice,
  decisionPending = false,
  ready,
  turnStartAt,
  turnDoneAt,
  lastTurnDoneAt,
  lastTurnOutputTokens,
  // tl1911 契约 C1：结算面精度标志——true 表示最终读数含估算成分（usage 缺失
  // 的收尾尾巴），读数面补 `~`；false（usage 全量校准）保持裸值。
  lastTurnOutputEstimated = false,
  lastTurnWaitAccumMs,
  turnWaitAccumMs = 0,
  promptWaitStartedAt,
  turnTokens,
  turnOutputTokens,
  turnOutputCharsAtUsage,
  turnOutputEstAtUsage,
  turnModelActiveAt,
  turnModelActiveMs = 0,
  liveStore,
  turnArgChars = 0,
  retry,
  connecting,
  suspendedByDecision = false,
  pendingApprovalLabel,
  pendingAsk = false,
  transientDismissSignal,
  sessionKey,
  inboxSessionPath,
  inboxHostId,
  inboxWorkspace,
  workspaceScopeKey,
  fileRefRefreshKey,
  guidanceConsumedKey,
  guidanceConsumedItemId,
  guidanceConsumedText,
  guidanceConsumedIds,
  guidanceQueuePreviewItems,
  // tl1441 ②：群聊模式——会话专属槽位（模型/effort/权限档/计划目标/autopilot/
  // 分屏目标/胶囊/上下文环）结构性隐藏；通用能力（粘图/表情/草稿/截图/
  // 历史提示词/快捷指令）保留；发送由挂载点桥接（onSend 注入 channel_send），
  // draft 按 sessionKey（channel:<ref>）分键；附件/改写经 channel 桥路由（③）。
  channelMode = false,
  rewriteContextProvider,
  context,
  turnCost,
  turnCostByCurrency,
  turnRateBand,
  usageEstimated,
  sessionCost,
  currency,
  cacheHitTokens,
  cacheMissTokens,
  balance,
  refreshContextForTab,
  pinnedFiles,
  capsuleJobs,
  capsuleRuntimes,
  capsuleSubagents,
  capsuleSubagentProgress,
  onCapsuleCancelJob,
  onCapsuleCancelRuntimeJob,
  onCapsuleCancelSubagent,
  onCapsuleJobOutput,
  capsuleSessionPath,
  onCapsuleListSubagents,
  onCapsuleReadSubagent,
  onCapsuleDeleteSubagent,
  onCapsuleClearEndedSubagents,
  capsuleWorkflowRuns,
  capsuleWorkflowRecentRuns,
  onCapsuleOpenWorkflowRun,
  onInvocationMetadataChange,
}: {
  running: boolean;
  collaborationMode: CollaborationMode;
  toolApprovalMode: ToolApprovalMode;
  /** 任务 465 两维矩阵：第一维 autopilot 裸旗（collaborationMode 是合成标签，
   *  goal × autopilot 时标签为 "goal"，第四档点亮只能看这面旗）。 */
  autopilotOn?: boolean;
  qualityFloor?: QualityFloor;
  floorInferred?: boolean;
  /** Host turn phase: working | checking | verifying | reviewing */
  turnPhase?: string;
  /** Live read progress keyed by read id; rendered as one status line. */
  readStatuses?: Record<string, WireReadStatus>;
  goal?: string;
  goalStatus?: string;
  goalRuntime?: GoalRuntime;
  cwd?: string;
  modelLabel: string;
  commandCatalog?: readonly CommandInfo[];
  imageInputEnabled?: boolean;
  /** 任务 1008：当前模型接受直接音频输入时才走音频附件保存链。 */
  audioInputEnabled?: boolean;
  /** tl1767：当前模型接受直接视频输入时才走视频附件保存链。 */
  videoInputEnabled?: boolean;
  /** True when text-only image turns are preprocessed by a configured vision model. */
  imageUnderstandingEnabled?: boolean;
  /** False for remote sessions because local filesystem paths are not portable to Serve. */
  attachmentInputEnabled?: boolean;
  tabId?: string; turnId?: string;
  bootSurface?: BootSurface;
  effort?: EffortInfo;
  /** 任务1301：本 tab 的 effort 切换正走 fallback 重建（在飞）——effort 控件旁渲染「正在应用推理力度…」过渡态并锁定控件；快速通道恒为 false，行为不变。 */
  effortApplying?: boolean;
  /** tl1389：本 tab 的模型切换正走 fallback 重建（在飞）——模型名旁渲染「正在应用模型…」过渡态；快速通道与既有队列语义不变，仅补提示。 */
  modelApplying?: boolean;
  onSend: (displayText: string, submitText?: string, tabId?: string, structured?: StructuredInvocationSubmit, refSummary?: string, composerStarted?: number) => void | Promise<void>;
  /** Split view (task 70, B): where the composer sends while a split is open. */
  splitTarget?: "primary" | "secondary" | "both";
  onSplitTargetChange?: (target: "primary" | "secondary" | "both") => void;
  /** The target selector only exists while a split is open. */
  splitActive?: boolean;
  onInvocationMetadataChange?: (metadata: Record<string, { kind: "skill" | "subagent"; color?: string }>) => void;
  // tl2485 r2: 第三参带 composer 一次构造的 structured，steer 与 follow-up
  // 同走一个注入入口。
  onSteer?: (submitText: string, tabId?: string, structured?: StructuredInvocationSubmit) => void | Promise<void>;
  /** Task 258: receipt-time transcript bubble for a queued steer/follow-up. */
  onQueueGuidanceBubble?: (text: string, inboxItemId?: string, createdAt?: number) => void;
  /** False when the owning surface provides its own durable remote inbox. */
  localDurableGuidance?: boolean;
  // Returns the un-sent text plus the exact durable queue IDs the backend
  // confirmed were withdrawn and are therefore safe to restore.
  onCancel: (queuedItemIDs?: string[], turnId?: string) => Promise<CancelOutcome>;
  /** tl2567 停止简化: the authoritative single-stop mirror (0 none, 1 stop
   * acknowledged, 3 auto-finalization fired; 2 = a legacy backend's grace —
   * rendered as stopping, no countdown) + the auto-finalization deadline. */
  stopLevel?: number;
  stopDeadlineUnix?: number;
  /** 任务1015：唯一五态 TurnRuntimeState（useController 从后端 RuntimeStatus
   * 派生）。running prop 已是 turnActive；排队/降级提示只认这里的五态本体。 */
  turnRuntimeState?: "idle" | "running" | "stopping" | "queued_followup" | "unknown";
  /** 任务1015：长工具链可见性——正在执行的工具名（最新 running 工具卡）+ 最后事件时间。 */
  currentToolLabel?: string;
  lastTurnEventAt?: number;
  /** tl1931 档①: bounds how long the stop delivery round-trip may stay
   * unsettled before the surface reports a delivery failure and releases the
   * cancel-settling gate (default STOP_DELIVERY_TIMEOUT_MS; tests shrink). */
  stopDeliveryTimeoutMs?: number;
  /** tl2567: the local confirmation bound handed to stopButtonView
   * (default STOP_UNCONFIRMED_ENVELOPE_MS; tests shrink). */
  unconfirmedEnvelopeMs?: number;
  onCycleMode: () => void;
  onSetMode: (mode: Mode) => void;
  onSetCollaborationMode: (mode: CollaborationMode) => void;
  onSetToolApprovalMode: (mode: ToolApprovalMode) => void;
  onSetQualityFloor?: (floor: QualityFloor) => void;
  onToggleYoloApprovalMode: () => void;
  onClearGoal: () => void;
  onPauseGoal: () => void;
  onResumeGoal: () => void;
  onSwitchModel: (name: string) => boolean | Promise<boolean>;
  onSetEffort: (level: string) => void;
  quickCommands?: QuickCommandEntry[]; // user-defined snippets (#18)
  // Task 261 (upstream #10425): clock-icon history picker + narrowed plain-ArrowUp
  // trigger. Off (default) keeps the exact legacy history behaviour.
  historyPickerEnabled?: boolean;
  // tl1796 r2：autopilot 档显隐门 prop 随撤开关退役——autopilot 档恒显
  // （tl1741 stable 档无开关口径同源）。
  onInsertQuickCommand?: (text: string) => void;
  // Task 721: the content menu's picker bottom entry opens the shared
  // quick-command manager dialog (owner controls the open state).
  onManageQuickCommands?: () => void;
  insertRequest?: ComposerInsertRequest | null;
  selectedTextRequest?: SelectedTextInsertRequest | null;
  disabled?: boolean;
  submitDisabled?: boolean;
  submitDisabledReason?: string;
  readOnly?: boolean;
  /** tl1664: overrides the read-only copy (placeholder / blocked-reason /
   *  submit hint) when the read-only state belongs to a caller-owned surface
   *  rather than the read-only channel. */
  readOnlyNotice?: string;
  decisionPending?: boolean;
  // ready/cwd/running/workspaceScopeKey re-trigger the command fetch: Commands() returns only
  // built-ins until boot.Build finishes (the controller, hence skills/custom/MCP,
  // is nil before then), the available set changes when the workspace switches,
  // and a completed turn may have installed skills or MCP prompts.
  ready?: boolean;
  turnStartAt?: number;
  turnDoneAt?: number;
  lastTurnDoneAt?: number;
  lastTurnOutputTokens?: number;
  lastTurnWaitAccumMs?: number;
  // Tab-scoped user-wait from the controller (approval/ask). Counts while the
  // tab is in the background so Composer does not invent a wait start on focus.
  turnWaitAccumMs?: number;
  promptWaitStartedAt?: number;
  turnTokens?: number;
  // Completion + reasoning tokens accumulated this turn — feeds the streaming
  // TPS readout in the run ticker (composer-run-strip).
  turnOutputTokens?: number;
  // tl1911 契约 C1：结算后的最终读数是否含估算成分（usage 校准失败的收尾
  // 尾巴）。true → run-strip 读数面带 `~`；false → 裸值（真值面）。
  lastTurnOutputEstimated?: boolean;
  // Live text+reasoning characters already covered by turnOutputTokens.
  turnOutputCharsAtUsage?: number;
  // Dual-density unrounded token estimate already covered by turnOutputTokens (tl1913).
  turnOutputEstAtUsage?: number;
  // Active provider-output time for the current turn; excludes tool gaps.
  turnModelActiveAt?: number;
  turnModelActiveMs?: number;
  // Live-stream subscription for the dual-density TPS fallback (ASCII 0.3 / CJK 0.6)
  // when the provider does not emit per-chunk usage events with token counts
  // during streaming. Subscribing here keeps text deltas off the main state
  // tree — only the composer re-renders, matching the controller's live-store
  // contract (pure stream deltas must not re-render the controller owner).
  liveStore?: ControllerLiveStore;
  // Streaming argument characters provide estimated progress before usage arrives.
  turnArgChars?: number;
  retry?: RecoveryRetry;
  // 任务1055-A1: the in-flight "connecting (attempt N)" face. Present while an
  // HTTP attempt is running the dial; outranks retry in the run strip because
  // it is the newer, still-true signal.
  connecting?: { attempt: number; max: number; observedAt: number };
  // True while a footer decision surface (approval / ask / clear context) owns
  // the UI. Pauses the model-work ticker without rendering a "waiting approval"
  // run strip (the decision card already conveys that state).
  suspendedByDecision?: boolean;
  // Legacy strip labels kept for isolated unit tests; App prefers
  // suspendedByDecision so the decision card is not duplicated in the strip.
  pendingApprovalLabel?: string | null;
  pendingAsk?: boolean;
  transientDismissSignal?: number;
  sessionKey?: string;
  inboxSessionPath?: string;
  inboxHostId?: string;
  inboxWorkspace?: string;
  workspaceScopeKey?: string;
  fileRefRefreshKey?: number | string;
  guidanceConsumedKey?: string;
  guidanceConsumedItemId?: string;
  guidanceConsumedText?: string;
  // Task 336: every guidance id whose ↪ receipt is already in the transcript;
  // the shelf re-filters snapshots with it so consumed rows never return.
  guidanceConsumedIds?: ReadonlySet<string>;
  guidanceQueuePreviewItems?: readonly string[];
  /** tl1441 ②：群聊模式（会话专属槽位结构性隐藏；挂载点桥接 channel_send）。 */
  channelMode?: boolean;
  /** tl1441 ③：改写草稿上下文提供者（channelMode 用群尾窗当上下文；缺省走
   *  会话 HistoryPageForTab 链）。 */
  rewriteContextProvider?: () => Promise<string>;
  context?: ContextInfo;
  turnCost?: number;
  turnCostByCurrency?: Record<string, number>;
  turnRateBand?: string;
  usageEstimated?: boolean;
  sessionCost?: number;
  currency?: string;
  cacheHitTokens?: number;
  cacheMissTokens?: number;
  balance?: BalanceInfo;
  refreshContextForTab?: (tabId: string) => void;
  pinnedFiles?: import("../lib/pinnedContextBridge").PinnedFileInfo[];
  // Task 447 capsule: running background jobs snapshot feeding the capsule
  // floating panel, plus the existing stop chain and the active tab's
  // session path (owner filter for the ended sub-agents directory).
  // Task 440: the panel lists ALL running work — capsuleRuntimes carries
  // every process-local runtime's jobs (other tabs + detached), and
  // onCapsuleCancelRuntimeJob stops a foreign-runtime row by tab id.
  capsuleJobs?: readonly JobView[];
  capsuleRuntimes?: readonly BackgroundRuntimeView[];
  // Task 557: running foreground (synchronous) sub-agents — the third
  // running-work source. Since tl1209 each row is individually stoppable
  // through onCapsuleCancelSubagent (per-child run cancel; the turn keeps
  // running); without it the rows render without a stop button, exactly the
  // pre-1209 behavior.
  capsuleSubagents?: readonly import("../lib/types").ForegroundSubagentView[];
  // tl1928 live3: active tab's wire SubagentProgress map for capsule live
  // streaming & real-time TPS; pass-through only.
  capsuleSubagentProgress?: import("../lib/subagentLiveStream").SubagentLiveProgressMap;
  onCapsuleCancelJob?: (jobID: string) => Promise<boolean>;
  onCapsuleCancelRuntimeJob?: (tabId: string, jobID: string) => Promise<boolean>;
  // tl1209: per-child terminate chain for the foreground sub-agent rows.
  onCapsuleCancelSubagent?: (tabId: string, ref: string) => Promise<boolean>;
  // tl1479: the bash output detail's data exit (App.JobOutputForTab, the
  // non-consuming snapshot read). Pass-through only; absent = pre-1479 rows.
  onCapsuleJobOutput?: (tabId: string, jobID: string) => Promise<import("../lib/types").JobOutputView>;
  capsuleSessionPath?: string;
  // Stable wrappers over the read-only subagent Wails surface (task 447).
  onCapsuleListSubagents?: (sessionPath: string) => Promise<import("../lib/types").SubagentArtifactView[]>;
  onCapsuleReadSubagent?: (sessionPath: string, ref: string) => Promise<import("../lib/types").HistoryMessage[]>;
  // Task 558 delete surface for the ended sub-agents directory.
  onCapsuleDeleteSubagent?: (sessionPath: string, ref: string) => Promise<void>;
  onCapsuleClearEndedSubagents?: (sessionPath: string) => Promise<number>;
  // tl1953 r2: 胶囊详情输入退役（输入收拢到主区回放 tab），桥不再经 Composer
  // 下发；App.SendSubagentMessage 通道由回放 tab 直接复用。
  // tl1433 四缺口①④: workflow runs for the capsule — the running subset and
  // the just-finished subset of the same workflowRunFeed the task panel reads
  // (App subscribes once), plus the shared exit that opens the workflow panel
  // on a run. Pass-through only; absent = byte-for-byte pre-1433 capsule.
  capsuleWorkflowRuns?: readonly import("../lib/workflowTypes").WireWorkflowRun[];
  capsuleWorkflowRecentRuns?: readonly import("../lib/workflowTypes").WireWorkflowRun[];
  onCapsuleOpenWorkflowRun?: (runId: string) => void;
}) {
  const { t, locale } = useI18n();
  const { showToast } = useToast();
  const shortcutPlatform = useMemo(() => detectShortcutPlatform(), []);
  const sendComboLabel = useShortcutComboLabel("composer.send");
  const undoComboLabel = useShortcutComboLabel("composer.undo");
  const redoComboLabel = useShortcutComboLabel("composer.redo");
  const yoloComboLabel = useShortcutComboLabel("toolApproval.yolo");
  // 任务 940：权限档位选择器形态二选一（实验室-界面-视图布局）。关（默认）
  // ＝原分段按钮组逐字节零变化；开＝zcode 同款下拉框（省空间），档位语义
  // 与按钮组同链路。订阅 labFlags：设置保存即换态，免重启。
  const [approvalSelectOn, setApprovalSelectOn] = useState(() => labFlagEnabled("approvalSelect"));
  useEffect(() => onLabFlagsChange(() => setApprovalSelectOn(labFlagEnabled("approvalSelect"))), []);
  // 任务 959 ②：发送目标选择器形态二选一（实验室-界面-视图布局）。关（默
  // 认）＝原三按钮组逐字节零变化；开＝下拉框（复用 940 形态机制）。
  // 订阅 labFlags：设置保存即换态，免重启。
  const [sendTargetSelectOn, setSendTargetSelectOn] = useState(() => labFlagEnabled("sendTargetSelect"));
  useEffect(() => onLabFlagsChange(() => setSendTargetSelectOn(labFlagEnabled("sendTargetSelect"))), []);
  const draftKey = sessionKey || tabId || DEFAULT_COMPOSER_DRAFT_KEY;
  // tl1441 ③：附件落盘路由——channelMode 锚定全局工作区（群聊自己的家）；
  // tl2193：会话链锚定「本输入框所属 tab 的 workspace root」（ForTab 变体，
  // 与 rx 读侧同源）——不再锚后端活动 tab：20261212 启动激活竞态期间前端视图
  // 与后端活动 tab 错位 ~15 分钟，活动 tab 锚把 Global 会话的粘贴落进了
  // Harry_Potter 项目目录。无 tabId 的表面（inbox 等）保留旧链不变。预览
  // 读回同路由（ChannelAttachmentDataURL 只认全局附件目录内路径，tl1421
  // 探针惯例：逃出即拒）。
  const savePastedImageRouted = useCallback((dataUrl: string): Promise<string> =>
    channelMode
      ? app.SaveChannelAttachment(dataUrl)
      : tabId
        ? app.SavePastedImageForTab(tabId, dataUrl)
        : app.SavePastedImage(dataUrl), [channelMode, tabId]);
  const attachmentPreviewRouted = useCallback((path: string): Promise<string> =>
    channelMode
      ? app.ChannelAttachmentDataURL(path)
      : tabId
        ? app.AttachmentDataURLForTab(tabId, path)
        : app.AttachmentDataURL(path), [channelMode, tabId]);
  const runtimeState = useRuntimeSession(tabId, inboxSessionPath);
  // The host and the projection can observe the same turn at different times.
  if (runtimeState.known && runtimeState.running) running = true;
  // tl2671: waiting_user WITHOUT a pending prompt = blocked on the task
  // source's approval with no panel to answer (markCascadeWaitBegin skips the
  // live stream; this snapshot gate is the only local signal — tl2521 A-3).
  // Clears itself when the turn leaves waiting_user — no sticky residue.
  // unknown/finishing never light it (stale data must not assert a live wait);
  // elapsed counts from local detection, so the copy says "elapsed", not "since".
  const cascadeWaitActive = !runtimeState.unknown && !runtimeState.finishing && selectCascadeWaitStall(runtimeState.state);
  const [cascadeWaitSince, setCascadeWaitSince] = useState(0);
  const [, setCascadeWaitTick] = useState(0);
  useEffect(() => {
    if (!cascadeWaitActive) { setCascadeWaitSince(0); return; }
    setCascadeWaitSince((since) => since || Date.now());
    const timer = window.setInterval(() => setCascadeWaitTick((tick) => tick + 1), 30_000);
    return () => window.clearInterval(timer);
  }, [cascadeWaitActive]);
  const cascadeWaitElapsedText = cascadeWaitActive
    ? fmtCascadeWaitElapsed(Date.now() - (cascadeWaitSince || Date.now()), t)
    : "";
  const pendingKey = followupSessionKey(inboxSessionPath, inboxHostId, inboxWorkspace);
  const { stopTurn, stopView, stopRunning, stopKey, isStopSettling, beginStop } = useStopButton({
    target: JSON.stringify([tabId, pendingKey || draftKey]), turnId, running, turnDoneAt, lastTurnDoneAt,
    stopLevel, stopDeadlineUnix, unconfirmedAfterMs: unconfirmedEnvelopeMs,
  });
  // tl1420 档位显形 → tl1847 去文字 → tl2567 停止简化: the button carries
  // NO text — the states separate by color/animation alone (停止中琥珀 /
  // 状态待确认 steady / 已终止 freeze). The copy lives in the hover title
  // (state-matched hint) and the hover card below; the aria-label keeps the
  // full state text so screen readers are unaffected by the de-texting.
  const stopTier = stopButtonTier(stopView.phase);
  const stopLabelSpec = stopButtonLabelSpec(stopView.phase);
  const stopButtonLabel = t(stopView.phase === "idle" ? "composer.stop" : stopLabelSpec.key);
  // tl1847: native hover title — state-matched hint copy (unknown degraded
  // state overrides with the state-unknown text, mirroring aria/tooltip).
  const stopTitle = runtimeState.unknown && stopView.phase !== "settled"
    ? t("composer.stopUnknownState")
    : t(stopButtonTitleSpec(stopView.phase).key);
  // tl1582 hover card → tl2567: the two live states + the terminal hold on
  // the existing Tooltip carrier (ReactNode label renders verbatim into
  // .tooltip — no new popover). No ladder, no countdown, no click guidance.
  const stopHoverCard = (phase: StopButtonPhase): ReactNode => {
    const rowClass = (current: boolean) =>
      `tooltip__stopcard-row${current ? " tooltip__stopcard-row--current" : ""}`;
    return (
      <span className="tooltip__stopcard">
        <span className={rowClass(phase === "stopping" || phase === "idle")}>
          <span className="tooltip__stopcard-tier">{t("composer.stopStopping")}</span>
          <span className="tooltip__stopcard-note">{t("composer.stopNormal")}</span>
        </span>
        <span className={rowClass(phase === "unconfirmed")}>
          <span className="tooltip__stopcard-tier">{t("composer.stopUnconfirmed")}</span>
          <span className="tooltip__stopcard-note">{t("composer.stopUnconfirmedHint")}</span>
        </span>
        <span className={rowClass(phase === "settled")}>
          <span className="tooltip__stopcard-tier">{t("composer.stopTerminated")}</span>
          <span className="tooltip__stopcard-note">{t("composer.stopTerminatedNote")}</span>
        </span>
      </span>
    );
  };
  const finishing = runtimeState.finishing;
  const turnUnconfirmed = runtimeState.unknown || stopView.phase === "unconfirmed";
  const draftWait = turnUnconfirmed ? t("composer.draftUnconfirmed")
    : stopRunning || turnRuntimeState === "stopping" || runtimeState.kind === "cancelling" || (running && isStopSettling())
      ? t("composer.draftStopping") : undefined;
  if (runtimeState.unknown) disabled = true;
  const activeTargetRef = useRef({ pendingKey, tabId });
  activeTargetRef.current = { pendingKey, tabId };
  const pendingFollowup = useSyncExternalStore(pendingFollowups.subscribe, () => pendingFollowups.get(pendingKey));
  const receiptUnavailable = pendingFollowup && (!pendingFollowup.target || typeof app.LookupInboxFollowupForTarget !== "function");
  const inboxSessionKey = inboxScopeKey(inboxSessionPath, workspaceScopeKey);
  const now = useTick(running);
  const [text, setText] = useState("");
  const [attachments, setAttachments] = useState<Attachment[]>([]);
  const [imageViewer, setImageViewer] = useState<{ open: boolean; url: string; name: string }>({ open: false, url: "", name: "" });
  const openComposerImageViewer = useCallback((url: string, name: string) => {
    setImageViewer({ open: true, url, name });
  }, []);

  const closeComposerImageViewer = useCallback(() => {
    setImageViewer((prev) => (prev.open ? { ...prev, open: false } : prev));
  }, []);

  // tl 1087: the screenshot overlay's open flag and the confirm callback that
  // receives the final PNG. The overlay owns the capture/annotate flow; the
  // Composer only owns the button, the open state, and inserting the result
  // into the active draft through the same attachment link the paste/drop
  // image chain uses.
  const [screenshotOverlayOpen, setScreenshotOverlayOpen] = useState(false);
  const closeScreenshotOverlay = useCallback(() => {
    setScreenshotOverlayOpen(false);
    requestActiveDraftFrame(() => taRef.current?.focus());
  }, []);
  const onScreenshotConfirmed = useCallback(async (dataUrl: string) => {
    // The backend already stored the attachment during confirm; this mirrors
    // the paste path's bookkeeping (dedup key + preview URL) so the chip
    // lands in the active draft exactly like a pasted image would.
    const sourceDraftKey = activeDraftKeyRef.current;
    updatePendingPasteForDraft(sourceDraftKey, 1);
    try {
      // tl1441 ③：channelMode 下截图落全局附件目录（群聊自己的家）。
      // tl2193：会话链落所属 tab 工作区（同粘贴链单一真相源）。
      const path = channelMode
        ? await app.SaveChannelAttachment(dataUrl)
        : tabId
          ? await app.SaveScreenshotAttachmentForTab(tabId, dataUrl)
          : await app.SaveScreenshotAttachment(dataUrl);
      // tl1465 D：预览读回与落盘同路由——channelMode 路径是绝对路径，
      // AttachmentDataURL 的相对契约会拒收（截图挂通道在此断过）。
      const previewUrl = await attachmentPreviewRouted(path);
      const key = { hash: await dataURLHash(previewUrl), source: `screenshot:${path}` };
      if (!attachmentSeenInDraft(sourceDraftKey, key)) {
        addAttachmentToDraft(sourceDraftKey, { path, previewUrl }, key);
      }
    } catch (error) {
      console.warn("[composer] failed to attach screenshot", error);
      // tl2277：截图确认链与粘贴链同闸，后端拒收（50MiB+）按错误文本分类。
      if (isImageTooLargeError(error)) showToast(t("composer.imageTooLarge"), "warn");
      else showToast(t("composer.screenshotFailed"), "warn");
    } finally {
      updatePendingPasteForDraft(sourceDraftKey, -1);
      setScreenshotOverlayOpen(false);
      requestActiveDraftFrame(() => taRef.current?.focus());
    }
  }, [showToast, t]);

  // tl 1412: the image-viewer annotation editor hands its finished PNG over a
  // window event (the viewer also lives inside transcript Message hosts that
  // have no prop path into the draft bookkeeping). Storage mirrors
  // onScreenshotConfirmed / the paste-image chain: SavePastedImage lands the
  // bytes in .reasonix/attachments, the chip enters the active draft through
  // addAttachmentToDraft.
  useEffect(() => {
    return onAnnotatedImageAttachment(async ({ dataUrl, name }) => {
      if (!attachmentInputEnabled) {
        showToast(t("imageAnnotation.inputDisabled"), "warn");
        return;
      }
      const sourceDraftKey = activeDraftKeyRef.current;
      updatePendingPasteForDraft(sourceDraftKey, 1);
      try {
        const path = await savePastedImageRouted(dataUrl);
        const previewUrl = await attachmentPreviewRouted(path);
        const key = { hash: await dataURLHash(previewUrl), source: `annotated:${path}` };
        if (!attachmentSeenInDraft(sourceDraftKey, key)) {
          addAttachmentToDraft(sourceDraftKey, { path, previewUrl, displayName: name }, key);
        }
      } catch (error) {
        console.warn("[composer] failed to attach annotated image", error);
        showToast(t("composer.attachImageFailed"), "warn");
      } finally {
        updatePendingPasteForDraft(sourceDraftKey, -1);
        requestActiveDraftFrame(() => taRef.current?.focus());
      }
    });
  }, [attachmentInputEnabled, showToast, t]);

  const [workspaceRefs, setWorkspaceRefs] = useState<WorkspaceReference[]>([]);
  const [invocations, setInvocations] = useState<ComposerInvocation[]>([]);
  const [plainSelection, setPlainSelection] = useState<RichComposerSelection>({ start: 0, end: 0 });
  const [richSelection, setRichSelection] = useState<RichComposerSelection>({ start: 0, end: 0 });
  const [richSlashQuery, setRichSlashQuery] = useState<RichSlashQuery | null>(null);
  const [pastedBlocks, setPastedBlocks] = useState<PastedBlock[]>([]);
  const [openPastedLabels, setOpenPastedLabels] = useState<string[]>([]);
  const [pendingPaste, setPendingPaste] = useState(0);
  const pendingPasteRef = useRef(0);
  const pastedBlocksRef = useRef<PastedBlock[]>([]);
  const nextPasteId = useRef(1);
  const nextInvocationId = useRef(1);
  const [active, setActive] = useState(0);
  const [dismissed, setDismissed] = useState(false);
  const [dragOver, setDragOver] = useState(false);
  // A saved manual height is a floor, not a hard cap: longer drafts may grow
  // above it and return to it when their content shrinks.
  const [composerHeight, setComposerHeight] = useState<number | null>(loadComposerHeight);
  const [composerResizing, setComposerResizing] = useState(false);
  const [textareaAutoHeight, setTextareaAutoHeight] = useState<number | null>(null);
  const [textareaAutoOverflow, setTextareaAutoOverflow] = useState(false);
  // tl1508 修①：按钮行（meta 行）折两行的实测形态——measureComposerMetaWrap 以
  // offsetHeight 判定并挂 .composer-meta--tworow（第二行右对齐）；只驱动自由空隙
  // 分配，不回改条目宽度，无振荡面。
  const [metaTworow, setMetaTworow] = useState(false);
  // tl1578 修③：meta 行实测超出名义高度的增量（0=jsdom/尚未实测）。与
  // metaTworow 同一条实测链产出（measureTextareaAutoHeight 内、scrollHeight
  // 早退之前持久化），经 lib/composerSizing.composerReservedHeight 喂给卡片
  // 高度写手（effectiveComposerHeight）——与输入测量共用单一预留源。
  const [composerMetaExtraHeight, setComposerMetaExtraHeight] = useState(0);
  // tl1777：卡外附件区（.composer-context，与卡片同级、位于卡上方）实测占高
  // （0=条不在场/jsdom 未实测）。图片输入的 previewUrl 异步回填会切换 chip
  // 变体（196×64 → 64×64 / image-only 76×76）并重排（previewUrl 项前置），
  // 侧栏展开收窄也改变条内换行数——条高变化此前不在任何重测触发面，也不入
  // 任何高度预算：wrap（条+卡）总高失控时 footer（flex:0 0 auto 不可收缩，
  // tl1578 形态②同一溢出通道）溢出中栏网格行，卡底内容叠印状态栏/下拉。
  // 与 meta 增量同构：measureTextareaAutoHeight 内、scrollHeight 早退之前
  // 持久化，从纵向预算（composerVerticalBudgetMax）里扣除，条高变化经
  // ResizeObserver 走共用重测路径（下方 observer 群）。
  const [composerContextExtraHeight, setComposerContextExtraHeight] = useState(0);
  // tl1777：composer 纵向预算上限——窗口预算（composerMaxHeight，360 钉值
  // 本体不动）扣掉卡外附件区实测占高后的卡片可用逻辑高；下限钳在
  // COMPOSER_MIN_HEIGHT 防极端小窗（预算 104+208 时出现倒挂）。函数形态：
  // 窗口侧每次调用现读（resize 后不过期，与旧 maxLogicalHeight 同新鲜度），
  // 状态侧随 composerContextExtraHeight 依赖保持新鲜。条不在场（实测 0）
  // 时与 composerMaxHeight() 逐字节同值，既有读数不变。
  const composerBudgetedMaxHeight = () =>
    Math.max(COMPOSER_MIN_HEIGHT, composerMaxHeight() - composerContextExtraHeight);
  // tl1508 修②：「⋯ 工具」二级菜单开合（窄折叠的展开层）。tl1508b 修①：状态行
  // 折叠/展开改持久化偏好（useComposerRunStripExpanded，localStorage 单键惰性
  // 水合），刷新/重开保持用户选择；组件不再持有本地 useState。
  const [toolsMenuOpen, setToolsMenuOpen] = useState(false);
  const runStripExpanded = useComposerRunStripExpanded();
  const runDetailId = useId();
  const [runStripHeight, setRunStripHeight] = useState(0);
  const [intentMenuOpen, setIntentMenuOpen] = useState(false);
  const [intentMenuClosing, setIntentMenuClosing] = useState(false);
  const [contentMenuOpen, setContentMenuOpen] = useState(false);
  const [showPastChats, setShowPastChats] = useState(false);
  const [directPastChats, setDirectPastChats] = useState(false);
  const [pastChats, setPastChats] = useState<SessionMeta[]>([]);
  const [pastChatQuery, setPastChatQuery] = useState("");
  const [sessionRefs, setSessionRefs] = useState<SessionReference[]>([]);
  // tl2173: @ sessions: sub-panel + attached pointer chips. No inline token
  // flow (user decision ②: menu-only), so unlike past:chats there is no
  // directSessionPointers state — the panel only opens from the @ menu.
  const [showSessionPointers, setShowSessionPointers] = useState(false);
  const [sessionPointers, setSessionPointers] = useState<SessionPointer[]>([]);
  const [sessionPointerQuery, setSessionPointerQuery] = useState("");
  const [sessionPointerRows, setSessionPointerRows] = useState<SessionPointer[]>([]);
  const [loadingSessionPointers, setLoadingSessionPointers] = useState(false);
  // tl2409 批 A（R7）：条目移除三选一的未决提示——key 命中该条目时在其
  // 卡片旁渲染「同时删除正文 N 处 / 仅移除条目 / 取消」，不新增独立弹窗。
  const [pointerRemovePrompt, setPointerRemovePrompt] = useState<{ key: string; count: number } | null>(null);
  const [selectedTextRefs, setSelectedTextRefs] = useState<SelectedTextReference[]>([]);
  const [pendingGuidance, setPendingGuidance] = useState<PendingGuidance[]>([]);
  const [guidanceExpanded, setGuidanceExpanded] = useState(false);
  const [guidanceSendingId, setGuidanceSendingId] = useState<string | null>(null);
  const [guidanceRetryNonce, setGuidanceRetryNonce] = useState(0);
  const [guidanceDraftKey, setGuidanceDraftKey] = useState(draftKey);
  const pendingGuidanceRef = useRef<PendingGuidance[]>([]);
  const guidanceExpandedRef = useRef(false);
  const guidanceSendingIdRef = useRef<string | null>(null);
  // Task 153: the manual "merge next" affordance lives behind an experiment.
  const collabGuidanceMergeEnabled = useCollabGuidanceMergeEnabled();
  // Task 366: the shelf's cross-hint needs the drain-merge tier (221) to
  // explain why manual merge-next is structurally unavailable under "all".
  // One fetch at mount is enough: the tier changes at settings time and the
  // composer remounts far more often than that in practice; the hint is a
  // static explanation, not live control state.
  const [inboxMergeMode, setInboxMergeMode] = useState("off");
  useEffect(() => {
    if (typeof app.GetCollabInboxMergeMode !== "function") return;
    let cancelled = false;
    void app
      .GetCollabInboxMergeMode()
      .then((mode) => {
        if (!cancelled) setInboxMergeMode(mode || "off");
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, []);
  const [loadingPastChats, setLoadingPastChats] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [inputMenuPoint, setInputMenuPoint] = useState<ContextMenuPoint | null>(null);
  const [composerPrompt, setComposerPrompt] = useState<string | null>(null);
  // Prompt history navigation (plain ↑/↓)
  // Use refs for values read inside async closures to avoid stale captures
  // on rapid key presses (the React closure trap).
  const historyIndexRef = useRef(-1);
  const historyEntriesRef = useRef<PromptHistoryEntry[]>([]);
  const historyLoadRef = useRef<Promise<void> | null>(null);
  const historyGenerationRef = useRef(cacheGeneration());
  // historyIndex state is written (via setHistoryIndex) for potential future
  // UI feedback (e.g. "3/200" indicator); currently unused in render.
  const [, setHistoryIndex] = useState(-1);
  // Task 261: clock-icon history picker state. The picker shares the same
  // backend tape (historyEntriesRef/ensurePromptHistoryIndex) as the arrow
  // navigation but never touches historyIndexRef - picking inserts at the
  // caret and leaves the unsent draft alone.
  const [historyPickerOpen, setHistoryPickerOpen] = useState(false);
  const [historyPickerEntries, setHistoryPickerEntries] = useState<PromptHistoryEntry[]>([]);
  const [historyPickerHasMore, setHistoryPickerHasMore] = useState(false);
  const [historyPickerLoading, setHistoryPickerLoading] = useState(false);
  // 任务 1024：草稿优化——发送左侧改写按钮（实验室-提效「草稿优化」开关控制，
  // 默认关=按钮不出现、composer 工具栏布局零变化）。辅助模型改写后回填输入框
  // （不自动发送；失败/超时静默降级为不改写）。
  const [draftRewriteOn, setDraftRewriteOn] = useState(() => labFlagEnabled("draftRewrite"));
  useEffect(() => onLabFlagsChange(() => setDraftRewriteOn(labFlagEnabled("draftRewrite"))), []);
  // tl1718：工具组默认折叠（实验室-界面-视图布局卡开关）。开启后宽窗口同样
  // 保持折叠为单图标——四钮收进既有「⋯ 工具」二级菜单（同一入口同一形态，
  // 菜单本体零改动）；关（默认）=折叠仍只由宽度驱动（铁律 2）。
  const [toolsDefaultFold, setToolsDefaultFold] = useState(() => labFlagEnabled("composerToolsFold"));
  useEffect(() => onLabFlagsChange(() => setToolsDefaultFold(labFlagEnabled("composerToolsFold"))), []);
  const [draftRewriting, setDraftRewriting] = useState(false);
  // tl1427：增强中可取消——请求代际。取消=代际失效（在途结果回来即丢弃，
  // 防旧结果覆盖用户新输入）；再次发起=新一轮代际。startedAt 供轨迹记录算耗时。
  const draftRewriteSeqRef = useRef(0);
  const draftRewriteStartedAtRef = useRef(0);
  // 任务 1052：点击改写先弹上下文长度档位弹窗（2KB/5KB/10KB/20KB 四档 + 取消，
  // 用户拍板便利性换成本/延时；选档后才发起改写、取消=零请求）；档位持久化
  // localStorage（首次默认 10KB，与 1024 旧行为一致）。
  const [draftRewritePickerOpen, setDraftRewritePickerOpen] = useState(false);
  // 任务529：时钟按钮即弹层锚点。面板经 AnchoredPopover portal 到 body 渲染，
  // 不再受 .composer-meta（overflow:hidden）裁剪——此前 absolute 定位面板被
  // 裁成不可见，点击看似无反应。
  const historyPickerAnchorRef = useRef<HTMLButtonElement | null>(null);
  // 任务 869：emoji 面板复用同一弹层路线（AnchoredPopover portal 到 body），
  // 点选只插入光标处、面板保持打开支持连选，Esc/外点关闭交给弹层统一语义。
  const [emojiPickerOpen, setEmojiPickerOpen] = useState(false);
  const emojiPickerAnchorRef = useRef<HTMLButtonElement | null>(null);
  // tl1508 修②：「⋯ 工具」折叠菜单锚点（窄折叠态里四个不常用钮的收口入口）。
  const toolsMenuAnchorRef = useRef<HTMLButtonElement | null>(null);
  const savedTextRef = useRef("");
  const taRef = useRef<HTMLTextAreaElement>(null);
  const measureTaRef = useRef<HTMLTextAreaElement>(null);
  const richInputRef = useRef<RichComposerInputHandle>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const editHistoryByDraftRef = useRef<Record<string, ComposerEditHistory>>({});
  const pendingNativeInputTypeRef = useRef<string | undefined>(undefined);
  const composerCardRef = useRef<HTMLDivElement>(null);
  // tl1508 修①：meta 行（按钮行）元素——折行实测与 ResizeObserver 联动的观察对象；
  // 分割线（.composer border-bottom）不压钮的 reservedHeight 也从它的实测高度来。
  const composerMetaRef = useRef<HTMLDivElement | null>(null);
  const composerWrapRef = useRef<HTMLDivElement>(null);
  const contentMenuAnchorRef = useRef<HTMLButtonElement>(null);
  const intentMenuAnchorRef = useRef<HTMLButtonElement>(null);
  const intentCloseTimerRef = useRef<number | null>(null);
  // Creation chrome: hover-open task menus (same pattern as ContextWindowRing).
  const intentHoverTimerRef = useRef<number | null>(null);
  const wasRunningByDraftRef = useRef<Record<string, boolean>>({ [draftKey]: running });
  const pastChatSearchComposingRef = useRef(false);
  const pastChatSearchLastCompositionEndAt = useRef(0);
  const sessionPointerSearchComposingRef = useRef(false);
  const sessionPointerSearchLastCompositionEndAt = useRef(0);
  const lastSelectionRef = useRef({ start: 0, end: 0 });
  // tl2409 批 A（R5）：用户是否真实触碰过输入（选择/输入/聚焦）——「无光标
  // 记录 → 追加末尾」的判定依据；lastSelectionRef 初值 (0,0) 不能当记录。
  const caretEverTouchedRef = useRef(false);
  const consumedInsertIdByDraftRef = useRef<Record<string, number>>({});
  const consumedSelectedTextIdByDraftRef = useRef<Record<string, number>>({});
  const lastTransientDismissSignal = useRef(transientDismissSignal);
  const lastGuidanceConsumedKeyByDraftRef = useRef<Record<string, string | undefined>>(
    guidanceConsumedKey ? { [draftKey]: guidanceConsumedKey } : {},
  );
  const guidanceReceiptTrackerRef = useRef<GuidanceReceiptTracker | null>(null);
  guidanceReceiptTrackerRef.current ??= createGuidanceReceiptTracker();
  const selfDispatchedGuidanceByDraftRef = useRef<Record<string, string[]>>({});
  const submittingRef = useRef(false);
  const nativeClipboardPasteTimerRef = useRef<number | null>(null);
  // Snapshot of the current cwd so async callbacks (openPastChats) can detect
  // workspace switches and discard stale responses (issue #3601).
  const cwdRef = useRef(cwd);
  cwdRef.current = cwd;
  const attachmentDedupRef = useRef(new DedupIndex());
  const attachmentDedupKeysRef = useRef<Record<string, AttachmentDedupKey>>({});
  // Task 237 (次修①): pass the preview items as an array (memoized — the
  // refresh effect keys on this reference) so each message keeps its own
  // newlines instead of being re-split from a joined string.
  const guidanceQueuePreviewKey = useMemo(
    () => (guidanceQueuePreviewItems ?? []).map((item) => item.trim()).filter(Boolean),
    [guidanceQueuePreviewItems],
  );
  const draftsBySessionRef = useRef<Record<string, ComposerDraft>>({});
  const activeDraftKeyRef = useRef(draftKey);
  // 任务 825：启动窗口在未就绪 tab 上打的字、切走后按 tabId 暂存的草稿槽。
  // 切回且该 tab 的 session key 尚无草稿时认领（见下方 key 切换 effect）。
  const pendingStartupCarryByTabRef = useRef<Record<string, ComposerDraft>>({});
  // 任务 839：找回槽——启动期输入与持久化旧草稿冲突时，被让位的那份暂存在这
  // 里（ref 权威值 + keys 镜像驱动提示条渲染），经输入框上方提示条找回/忽略。
  const parkedStartupDraftsRef = useRef<Record<string, ComposerDraft>>({});
  const [parkedStartupDraftKeys, setParkedStartupDraftKeys] = useState<string[]>([]);
  const draftActivationEpochRef = useRef(0);
  // Split view (task 70, B): one composer, one text per target. The store is read at
  // switch time, so a prompt typed for the right pane does not follow the user back to
  // the left. It is deliberately not persisted — a draft is live input, not session
  // state, and the split target itself resets on restart.
  const splitDraftsRef = useRef<Record<string, string>>({});
  const splitTargetRef = useRef(splitTarget);
  useEffect(() => {
    const previous = splitTargetRef.current;
    if (previous === splitTarget) return;
    splitDraftsRef.current[previous] = textRef.current;
    splitTargetRef.current = splitTarget;
    const restored = splitDraftsRef.current[splitTarget] ?? "";
    if (restored !== textRef.current) setText(restored);
  }, [splitTarget]);
  const textRef = useRef(text);
  const invocationsRef = useRef(invocations);
  const attachmentsRef = useRef(attachments);
  const workspaceRefsRef = useRef(workspaceRefs);
  const openPastedLabelsRef = useRef(openPastedLabels);
  const sessionRefsRef = useRef(sessionRefs);
  const sessionPointersRef = useRef(sessionPointers);
  const selectedTextRefsRef = useRef(selectedTextRefs);
  // Plain-textarea IME freeze: while a composition is active the textarea
  // renders uncontrolled so no re-render can cancel it (#8593/#8409); the
  // hook owns the composition lifecycle, resync, and force-sync semantics.
  const { composingRef, lastCompositionEndAt, trackImeInputChange } = useComposerImeGuard({
    taRef,
    text,
    invocationCount: invocations.length,
    textRef,
    lastSelectionRef,
    setText,
    setPlainSelection,
  });
  textRef.current = text;
  invocationsRef.current = invocations;
  attachmentsRef.current = attachments;
  workspaceRefsRef.current = workspaceRefs;
  pastedBlocksRef.current = pastedBlocks;
  openPastedLabelsRef.current = openPastedLabels;
  sessionRefsRef.current = sessionRefs;
  sessionPointersRef.current = sessionPointers;
  selectedTextRefsRef.current = selectedTextRefs;
  pendingGuidanceRef.current = pendingGuidance;
  guidanceExpandedRef.current = guidanceExpanded;
  guidanceSendingIdRef.current = guidanceSendingId;
  pendingPasteRef.current = pendingPaste;
  submittingRef.current = submitting;

  const snapshotComposerDraft = (): ComposerDraft => ({
    text: textRef.current,
    invocations: invocationsRef.current.map((invocation) => ({ ...invocation, command: { ...invocation.command } })),
    attachments: [...attachmentsRef.current],
    workspaceRefs: [...workspaceRefsRef.current],
    pastedBlocks: [...pastedBlocksRef.current],
    openPastedLabels: [...openPastedLabelsRef.current],
    sessionRefs: [...sessionRefsRef.current],
    sessionPointers: [...sessionPointersRef.current],
    selectedTextRefs: selectedTextRefsRef.current.map((reference) => ({ ...reference })),
    attachmentDedupKeys: { ...attachmentDedupKeysRef.current },
    nextPasteId: nextPasteId.current,
    historyIndex: historyIndexRef.current,
    savedText: savedTextRef.current,
    pendingGuidance: pendingGuidanceRef.current.map((item) => ({ ...item })),
    guidanceExpanded: guidanceExpandedRef.current,
    guidanceSendingId: guidanceSendingIdRef.current,
    pendingPaste: pendingPasteRef.current,
    submitting: submittingRef.current,
  });

  const restoreComposerDraft = (draft: ComposerDraft) => {
    const next = cloneComposerDraft(draft);
    textRef.current = next.text;
    invocationsRef.current = next.invocations;
    attachmentsRef.current = next.attachments;
    workspaceRefsRef.current = next.workspaceRefs;
    openPastedLabelsRef.current = next.openPastedLabels;
    sessionRefsRef.current = next.sessionRefs;
    sessionPointersRef.current = next.sessionPointers;
    selectedTextRefsRef.current = next.selectedTextRefs;
    setText(next.text);
    setInvocations(next.invocations);
    setAttachments(next.attachments);
    setWorkspaceRefs(next.workspaceRefs);
    pastedBlocksRef.current = next.pastedBlocks;
    setPastedBlocks(next.pastedBlocks);
    setOpenPastedLabels(next.openPastedLabels);
    setSessionRefs(next.sessionRefs);
    setSessionPointers(next.sessionPointers);
    setSelectedTextRefs(next.selectedTextRefs);
    attachmentDedupKeysRef.current = next.attachmentDedupKeys;
    attachmentDedupRef.current = attachmentDedupFromKeys(next.attachmentDedupKeys);
    nextPasteId.current = next.nextPasteId;
    historyIndexRef.current = next.historyIndex;
    savedTextRef.current = next.savedText;
    pendingGuidanceRef.current = next.pendingGuidance;
    guidanceExpandedRef.current = next.guidanceExpanded;
    guidanceSendingIdRef.current = next.guidanceSendingId;
    pendingPasteRef.current = next.pendingPaste;
    submittingRef.current = next.submitting;
    setPendingGuidance(next.pendingGuidance);
    setGuidanceExpanded(next.guidanceExpanded);
    setGuidanceSendingId(next.guidanceSendingId);
    setPendingPaste(next.pendingPaste);
    setSubmitting(next.submitting);
    setHistoryIndex(next.historyIndex);
    const restoredSelection = { start: next.text.length, end: next.text.length };
    lastSelectionRef.current = restoredSelection;
    setPlainSelection(restoredSelection);
    setRichSelection(restoredSelection);
    setRichSlashQuery(
      next.invocations.length > 0
        ? slashQueryAt(next.text, restoredSelection)
        : null,
    );
    setComposerPrompt(null);
    setShowPastChats(false);
    setDirectPastChats(false);
    setContentMenuOpen(false);
    setPastChatQuery("");
    setLoadingPastChats(false);
    setActive(0);
    setInputMenuPoint(null);
    setDragOver(false);
    setImageViewer((current) => current.open ? { ...current, open: false } : current);
    setIntentMenuOpen(false);
    setIntentMenuClosing(false);
  };

  // ---- 任务 839：找回槽（parked startup draft）----
  // 漏洞场景：重启前 session key 已持久化草稿 A，重启后启动窗口又打了字 B；
  // 825 的非空保护让 A 赢、下方恢复路径 restore(A) 覆盖掉 B，B 只剩 localStorage
  // 的孤儿 tab key，用户不可达。找回槽把被让位的那份接住并提示，找回 = 眼前
  // 内容与暂存草稿互换，A/B 双向都不丢。

  const syncParkedStartupDraftKeys = () => {
    setParkedStartupDraftKeys(Object.keys(parkedStartupDraftsRef.current));
  };

  // 持久化形态 -> 组件内草稿（与冷启动恢复同一转换口径）。
  const draftFromPersistedComposerDraft = (persisted: PersistedComposerDraft): ComposerDraft => {
    const draft = emptyComposerDraft();
    draft.text = persisted.text;
    draft.pastedBlocks = persisted.pastedBlocks.map((block) => ({ ...block }));
    draft.attachments = persisted.attachments.map((a) => ({ ...a }));
    draft.attachmentDedupKeys = { ...persisted.attachmentDedupKeys };
    draft.workspaceRefs = persisted.workspaceRefs.map((ref) => ({ ...ref }));
    // tl2409（R10/A13）：引用条目随草稿恢复（旧草稿补 kind/slot）。
    draft.sessionPointers = normalizeReferenceEntries(persisted.referenceEntries);
    draft.nextPasteId = persisted.pastedBlocks.reduce((max, b) => {
      const match = /#(\d+)/.exec(b.label);
      return match ? Math.max(max, Number(match[1])) : max;
    }, 0) + 1;
    return draft;
  };

  const draftToPersistedComposerDraft = (draft: ComposerDraft): PersistedComposerDraft => ({
    text: draft.text,
    pastedBlocks: draft.pastedBlocks.map((block) => ({ label: block.label, text: block.text })),
    attachments: draft.attachments.map((a) => ({
      path: a.path,
      ...(a.displayName ? { displayName: a.displayName } : {}),
    })),
    attachmentDedupKeys: draft.attachmentDedupKeys,
    workspaceRefs: draft.workspaceRefs.map((ref) => ({
      path: ref.path,
      ...(ref.isDir ? { isDir: ref.isDir } : {}),
    })),
    // tl2409（R10）：最小条目信息面——不持久化转录全文；slot 随草稿持久化，
    // 恢复后编号不变。
    referenceEntries: persistReferenceEntries(draft.sessionPointers),
  });

  // 收槽：仅非空值得收（空值静默跳过，不产生提示）。
  const parkStartupDraft = (forKey: string, draft: ComposerDraft) => {
    if (!startupCarryIsNotEmpty(draft)) return;
    parkedStartupDraftsRef.current[forKey] = cloneComposerDraft(draft);
    syncParkedStartupDraftKeys();
  };

  // 找回：输入框眼前内容与暂存草稿互换。被换下的一份立即落盘到 parked 持久化
  // key，重启后仍能再次找回；眼前为空则视作认领，清槽（含持久化）。
  const reclaimParkedStartupDraft = () => {
    const forKey = activeDraftKeyRef.current;
    const parked = parkedStartupDraftsRef.current[forKey];
    if (!parked) return;
    const current = snapshotComposerDraft();
    if (startupCarryIsNotEmpty(current)) {
      parkedStartupDraftsRef.current[forKey] = current;
      persistComposerDraft(parkedStartupDraftStorageKey(forKey), draftToPersistedComposerDraft(current), true);
    } else {
      delete parkedStartupDraftsRef.current[forKey];
      deletePersistedComposerDraft(parkedStartupDraftStorageKey(forKey));
    }
    syncParkedStartupDraftKeys();
    restoreComposerDraft(parked);
  };

  // 忽略：用户明确丢弃暂存草稿，清槽（含持久化）收提示条。
  const discardParkedStartupDraft = () => {
    const forKey = activeDraftKeyRef.current;
    delete parkedStartupDraftsRef.current[forKey];
    deletePersistedComposerDraft(parkedStartupDraftStorageKey(forKey));
    syncParkedStartupDraftKeys();
  };

  // 跨重启找回：上次运行找回动作换下并持久化的草稿，key 就绪后恢复进找回槽。
  const restoreParkedStartupDraftFromStorage = (forKey: string) => {
    const parkedPersisted = loadPersistedComposerDraft(parkedStartupDraftStorageKey(forKey));
    if (parkedPersisted) parkStartupDraft(forKey, draftFromPersistedComposerDraft(parkedPersisted));
  };

  const composerEditSnapshot = (
    targetDraftKey: string,
    selection?: RichComposerSelection,
  ): ComposerEditSnapshot => {
    if (targetDraftKey === activeDraftKeyRef.current) {
      return {
        text: textRef.current,
        invocations: invocationsRef.current.map((invocation) => ({ ...invocation, command: { ...invocation.command } })),
        pastedBlocks: [...pastedBlocksRef.current],
        openPastedLabels: [...openPastedLabelsRef.current],
        // tl2409（R5）：条目快照逐条浅拷贝，编号随同一次撤销。
        sessionPointers: sessionPointersRef.current.map((pointer) => ({ ...pointer })),
        nextPasteId: nextPasteId.current,
        selection: selection ?? getComposerSelection(),
      };
    }
    const draft = draftsBySessionRef.current[targetDraftKey] ?? emptyComposerDraft();
    const start = Math.min(selection?.start ?? draft.text.length, draft.text.length);
    return {
      text: draft.text,
      invocations: draft.invocations.map((invocation) => ({ ...invocation, command: { ...invocation.command } })),
      pastedBlocks: [...draft.pastedBlocks],
      openPastedLabels: [...draft.openPastedLabels],
      sessionPointers: draft.sessionPointers.map((pointer) => ({ ...pointer })),
      nextPasteId: draft.nextPasteId,
      selection: {
        start,
        end: Math.min(selection?.end ?? start, draft.text.length),
        afterInvocationId: selection?.afterInvocationId,
      },
    };
  };

  const composerEditStateMatches = (left: ComposerEditSnapshot, right: ComposerEditSnapshot): boolean =>
    left.text === right.text
    && left.nextPasteId === right.nextPasteId
    && JSON.stringify(left.invocations) === JSON.stringify(right.invocations)
    && JSON.stringify(left.pastedBlocks) === JSON.stringify(right.pastedBlocks)
    && JSON.stringify(left.sessionPointers) === JSON.stringify(right.sessionPointers);

  const editHistoryForDraft = (targetDraftKey: string): ComposerEditHistory => {
    const existing = editHistoryByDraftRef.current[targetDraftKey];
    if (existing) return existing;
    const created: ComposerEditHistory = {
      undo: [],
      redo: [],
      undoNativeBarrier: false,
      redoNativeBarrier: false,
    };
    editHistoryByDraftRef.current[targetDraftKey] = created;
    return created;
  };

  const clearComposerEditHistory = (targetDraftKey: string) => {
    delete editHistoryByDraftRef.current[targetDraftKey];
  };

  const syncComposerNativeHistory = (targetDraftKey: string, inputType?: string) => {
    const history = editHistoryByDraftRef.current[targetDraftKey];
    if (!history) return;
    const current = composerEditSnapshot(targetDraftKey);
    const undoTransaction = history.undo[history.undo.length - 1];
    const redoTransaction = history.redo[history.redo.length - 1];

    if (inputType === "historyUndo") {
      history.undoNativeBarrier = Boolean(
        undoTransaction && !composerEditStateMatches(current, undoTransaction.after),
      );
      // The browser has just created at least one native redo unit. Keep it
      // ahead of any older custom redo transaction until historyRedo reaches
      // that transaction's boundary again.
      history.redoNativeBarrier = history.undo.length > 0 || history.redo.length > 0;
      return;
    }

    if (inputType === "historyRedo") {
      history.undoNativeBarrier = Boolean(
        undoTransaction && !composerEditStateMatches(current, undoTransaction.after),
      );
      if (redoTransaction) {
        history.redoNativeBarrier = !composerEditStateMatches(current, redoTransaction.before);
      } else if (undoTransaction) {
        history.redoNativeBarrier = !composerEditStateMatches(current, undoTransaction.after);
      } else {
        history.redoNativeBarrier = false;
      }
      return;
    }

    // A new browser edit sits above the latest custom transaction even when
    // its net text later returns to the same value (type then Backspace).
    history.undoNativeBarrier = history.undo.length > 0;
    history.redo = [];
    history.redoNativeBarrier = false;
  };

  const recordComposerEdit = (
    targetDraftKey: string,
    before: ComposerEditSnapshot,
    after: ComposerEditSnapshot,
  ) => {
    if (composerEditStateMatches(before, after)) return;
    const history = editHistoryForDraft(targetDraftKey);
    const previous = history.undo[history.undo.length - 1];
    const nativeBarrierBefore = Boolean(
      previous
      && (
        history.undoNativeBarrier
        || !composerEditStateMatches(before, previous.after)
      ),
    );
    history.undo.push({
      before,
      after,
      nativeBarrierBefore,
      nativeBarrierAfter: false,
    });
    if (history.undo.length > MAX_COMPOSER_EDIT_HISTORY) history.undo.shift();
    history.redo = [];
    history.undoNativeBarrier = false;
    history.redoNativeBarrier = false;
  };

  const restoreComposerEdit = (targetDraftKey: string, snapshot: ComposerEditSnapshot) => {
    const invocations = snapshot.invocations.map((invocation) => ({ ...invocation, command: { ...invocation.command } }));
    const pastedBlocks = [...snapshot.pastedBlocks];
    const openPastedLabels = [...snapshot.openPastedLabels];
    // tl2409（R5）：撤销/重做同步还原引用条目与编号（条目旁三选一的同时
    // 删除也是一笔事务，一次撤销恢复全文和条目）。
    const sessionPointers = snapshot.sessionPointers.map((pointer) => ({ ...pointer }));
    if (targetDraftKey !== activeDraftKeyRef.current) {
      const draft = cloneComposerDraft(draftsBySessionRef.current[targetDraftKey] ?? emptyComposerDraft());
      draft.text = snapshot.text;
      draft.invocations = invocations;
      draft.pastedBlocks = pastedBlocks;
      draft.openPastedLabels = openPastedLabels;
      draft.sessionPointers = sessionPointers;
      draft.nextPasteId = snapshot.nextPasteId;
      draftsBySessionRef.current[targetDraftKey] = draft;
      return;
    }
    textRef.current = snapshot.text;
    invocationsRef.current = invocations;
    pastedBlocksRef.current = pastedBlocks;
    openPastedLabelsRef.current = openPastedLabels;
    sessionPointersRef.current = sessionPointers;
    nextPasteId.current = snapshot.nextPasteId;
    setText(snapshot.text);
    setInvocations(invocations);
    setPastedBlocks(pastedBlocks);
    setOpenPastedLabels(openPastedLabels);
    setSessionPointers(sessionPointers);
    // 条目被撤销还原后，未决的三选一提示不再有对象——一并收回。
    setPointerRemovePrompt(null);
    setComposerPrompt(null);
    resetPromptHistoryNavigation();
    setComposerSelection(
      snapshot.selection.start,
      snapshot.selection.end,
      snapshot.selection.afterInvocationId,
    );
  };

  const canUndoComposerEdit = (targetDraftKey: string): boolean => {
    const history = editHistoryByDraftRef.current[targetDraftKey];
    if (!history || history.undoNativeBarrier) return false;
    const transaction = history.undo[history.undo.length - 1];
    return Boolean(
      transaction
      && composerEditStateMatches(composerEditSnapshot(targetDraftKey), transaction.after),
    );
  };

  const undoComposerEdit = (targetDraftKey: string): boolean => {
    const history = editHistoryByDraftRef.current[targetDraftKey];
    if (!history || !canUndoComposerEdit(targetDraftKey)) return false;
    const transaction = history.undo.pop();
    if (!transaction) return false;
    transaction.nativeBarrierAfter = history.redoNativeBarrier;
    history.redo.push(transaction);
    restoreComposerEdit(targetDraftKey, transaction.before);
    const previous = history.undo[history.undo.length - 1];
    history.undoNativeBarrier = Boolean(previous && transaction.nativeBarrierBefore);
    history.redoNativeBarrier = false;
    return true;
  };

  const canRedoComposerEdit = (targetDraftKey: string): boolean => {
    const history = editHistoryByDraftRef.current[targetDraftKey];
    if (!history || history.redoNativeBarrier) return false;
    const transaction = history.redo[history.redo.length - 1];
    return Boolean(
      transaction
      && composerEditStateMatches(composerEditSnapshot(targetDraftKey), transaction.before),
    );
  };

  const redoComposerEdit = (targetDraftKey: string): boolean => {
    const history = editHistoryByDraftRef.current[targetDraftKey];
    if (!history || !canRedoComposerEdit(targetDraftKey)) return false;
    const transaction = history.redo.pop();
    if (!transaction) return false;
    history.undo.push(transaction);
    restoreComposerEdit(targetDraftKey, transaction.after);
    history.undoNativeBarrier = false;
    const next = history.redo[history.redo.length - 1];
    history.redoNativeBarrier = transaction.nativeBarrierAfter
      || Boolean(next && next.nativeBarrierBefore);
    return true;
  };

  const updatePendingGuidanceForDraft = (
    targetDraftKey: string,
    update: (items: PendingGuidance[]) => PendingGuidance[],
  ) => {
    if (targetDraftKey === activeDraftKeyRef.current) {
      const next = update(pendingGuidanceRef.current);
      pendingGuidanceRef.current = next;
      setPendingGuidance(next);
      return;
    }
    const draft = cloneComposerDraft(draftsBySessionRef.current[targetDraftKey] ?? emptyComposerDraft());
    draft.pendingGuidance = update(draft.pendingGuidance);
    draftsBySessionRef.current[targetDraftKey] = draft;
  };

  const updateGuidanceSendingIdForDraft = (targetDraftKey: string, next: string | null) => {
    if (targetDraftKey === activeDraftKeyRef.current) {
      guidanceSendingIdRef.current = next;
      setGuidanceSendingId(next);
      return;
    }
    const draft = cloneComposerDraft(draftsBySessionRef.current[targetDraftKey] ?? emptyComposerDraft());
    draft.guidanceSendingId = next;
    draftsBySessionRef.current[targetDraftKey] = draft;
  };

  const updatePendingPasteForDraft = (targetDraftKey: string, delta: number) => {
    if (targetDraftKey === activeDraftKeyRef.current) {
      const next = Math.max(0, pendingPasteRef.current + delta);
      pendingPasteRef.current = next;
      setPendingPaste(next);
      return;
    }
    const draft = cloneComposerDraft(draftsBySessionRef.current[targetDraftKey] ?? emptyComposerDraft());
    draft.pendingPaste = Math.max(0, draft.pendingPaste + delta);
    draftsBySessionRef.current[targetDraftKey] = draft;
  };

  const updateSubmittingForDraft = (targetDraftKey: string, next: boolean) => {
    if (targetDraftKey === activeDraftKeyRef.current) {
      submittingRef.current = next;
      setSubmitting(next);
      return;
    }
    const draft = cloneComposerDraft(draftsBySessionRef.current[targetDraftKey] ?? emptyComposerDraft());
    draft.submitting = next;
    draftsBySessionRef.current[targetDraftKey] = draft;
  };

  const draftIsSubmitting = (targetDraftKey: string): boolean =>
    targetDraftKey === activeDraftKeyRef.current
      ? submittingRef.current
      : Boolean(draftsBySessionRef.current[targetDraftKey]?.submitting);

  const draftHasPendingPaste = (targetDraftKey: string): boolean =>
    targetDraftKey === activeDraftKeyRef.current
      ? pendingPasteRef.current > 0
      : (draftsBySessionRef.current[targetDraftKey]?.pendingPaste ?? 0) > 0;

  useLayoutEffect(() => {
    const previousKey = activeDraftKeyRef.current;
    if (previousKey === draftKey) return;
    const currentTabId = tabId ?? "";
    const previousTabId = bareTabIdFromDraftKey(previousKey);
    const previousSnapshot = snapshotComposerDraft();
    draftsBySessionRef.current[previousKey] = previousSnapshot;
    // Flush the outgoing draft immediately: the app may close before the
    // debounced write fires (#9580). tl2409（R10）：条目随同笔落盘。
    persistComposerDraft(previousKey, draftToPersistedComposerDraft(previousSnapshot), true);
    draftActivationEpochRef.current += 1;
    // 任务 276 探针 1：草稿 epoch 自增只发生在草稿键切换。调研类高频会话若出
    // 现键抖动，这里就是挂起的焦点恢复被连坐取消的源头；复发时 grep
    // composer-focus 即可对上探针 3 的取消记录。
    reportFrontendLog(
      "composer-focus",
      "draft epoch bumped",
      `${previousKey || "(empty)"} -> ${draftKey || "(empty)"}`,
    );
    activeDraftKeyRef.current = draftKey;
    setGuidanceDraftKey(draftKey);
    // 任务 825 待认领槽：在未就绪 tab 上打了字却切去别的 tab（tabId 已指向
    // 新 tab）时，把启动期草稿按 tabId 暂存，等该 tab hydrate 完成切回后认领。
    // 只收 "tab\0<tabId>" 形态：裸 tabId 形态走上方同 tab 升级（tabId 未变），
    // 不经槽。槽仅在下方认领 gate 通过时消费；残留条目随窗口生命周期结束。
    if (
      previousTabId !== null && previousTabId !== currentTabId
      && previousKey.startsWith("tab\u0000")
      && startupCarryIsNotEmpty(previousSnapshot)
    ) {
      pendingStartupCarryByTabRef.current[previousTabId] = cloneComposerDraft(previousSnapshot);
    }
    // Startup window: the active tab (and therefore the key) is not known yet, so its
    // key is "". Anything typed then would stay under "" while the same session later
    // keeps a second draft - a restart then showed the early text first and the real
    // one a moment later. When the real key arrives empty, carry the draft across.
    // 任务 825 同 tab key 升级：tab 壳先于 hydrate 恢复时启动期 key 是
    // "tab\0<tabId>"（或裸 tabId）而非 ""，hydrate 完成后 key 切为 session-*——
    // 同一个 tab 的 key 升级，新 key 草稿为空时把眼前草稿迁移过去并立即落盘。
    // 原条件只覆盖 previousKey===""（壳未恢复），壳先恢复后不再命中，启动期
    // 输入留在裸 tab key 下成孤儿（用户实测 24 版 1748：「刚启动的草稿和加载
    // 完毕的草稿看起来是两个」）。
    const incomingMemory = draftsBySessionRef.current[draftKey];
    const incomingPersisted = incomingMemory ?? loadPersistedComposerDraft(draftKey);
    // tl2409（R10）：纯引用草稿也算非空——不因正文为空而丢草稿/被启动期
    // 输入覆盖。内存形态看 sessionPointers，持久化形态看 referenceEntries。
    const incomingHasReferenceEntries = incomingMemory
      ? incomingMemory.sessionPointers.length > 0
      : ((incomingPersisted as unknown as PersistedComposerDraft | null)?.referenceEntries?.length ?? 0) > 0;
    const draftIsEmpty = !incomingPersisted
      || (!String(incomingPersisted.text ?? "").trim()
        && (incomingPersisted.pastedBlocks?.length ?? 0) === 0
        && (incomingPersisted.attachments?.length ?? 0) === 0
        && !incomingHasReferenceEntries);
    const previousCarryNonEmpty = startupCarryIsNotEmpty(previousSnapshot);
    const draftTargetTabId = bareTabIdFromDraftKey(draftKey);
    const sameTabKeyChange = previousTabId !== null
      && (previousTabId === currentTabId || draftTargetTabId === previousTabId);
    const startupWindowCarry = (previousKey === "" && draftKey !== "") || sameTabKeyChange;
    if (startupWindowCarry && draftIsEmpty && previousCarryNonEmpty) {
      draftsBySessionRef.current[draftKey] = previousSnapshot;
      persistComposerDraft(draftKey, draftToPersistedComposerDraft(previousSnapshot), true);
      restoreComposerDraft(previousSnapshot);
      return;
    }
    // 任务 839：同 tab key 升级但新 key 已有非空草稿（重启前遗留的 A）时，825
    // 的非空保护让 A 赢，下方恢复路径会覆盖眼前这份启动期输入（B）——B 不能
    // 被静默吞掉，先进找回槽，提示条提供找回/忽略。825 的 carry 判定本身未动。
    if (startupWindowCarry && !draftIsEmpty && previousCarryNonEmpty) {
      parkStartupDraft(draftKey, previousSnapshot);
    }
    // 任务 825 认领：切回已 hydrate 的原 tab 且其 session key 尚无草稿时，
    // 采用启动期暂存的那份。session key 已有草稿（上次会话遗留）则尊重既有
    // 语义不覆盖，槽条目留存待下次切换再试。
    const pendingStartupClaim = pendingStartupCarryByTabRef.current[currentTabId];
    if (pendingStartupClaim && isSessionScopedDraftKey(draftKey) && draftIsEmpty) {
      delete pendingStartupCarryByTabRef.current[currentTabId];
      draftsBySessionRef.current[draftKey] = pendingStartupClaim;
      persistComposerDraft(draftKey, draftToPersistedComposerDraft(pendingStartupClaim), true);
      restoreComposerDraft(pendingStartupClaim);
      return;
    } else if (pendingStartupClaim && isSessionScopedDraftKey(draftKey) && !draftIsEmpty) {
      // 任务 839：session key 已有非空草稿，认领 gate 不过——启动期暂存的那份
      // 转进找回槽并提示；待认领槽条目随之清除，避免用户忽略后切走切回经认领
      // 路径反复再弹（找回槽的提示条是这份草稿的统一提示面）。
      parkStartupDraft(draftKey, pendingStartupClaim);
      delete pendingStartupCarryByTabRef.current[currentTabId];
    }
    const inMemory = draftsBySessionRef.current[draftKey];
    if (inMemory) {
      restoreComposerDraft(inMemory);
      return;
    }
    // Cold start for this session: no in-memory draft yet — restore the
    // persisted draft (text + pasted blocks + attachments + refs) so unsent
    // work survives app restarts.
    const persisted = loadPersistedComposerDraft(draftKey);
    const draft = persisted
      ? draftFromPersistedComposerDraft(persisted)
      : emptyComposerDraft();
    draftsBySessionRef.current[draftKey] = draft;
    restoreComposerDraft(draft);
  }, [draftKey]);

  // 任务 839 跨重启找回：上次运行找回动作换下并持久化的草稿（parked\0 key），
  // 本次 key 就绪后恢复进找回槽并提示。独立于上方切换 effect——carry/认领/
  // 内存恢复各路径 return 提前，只有这里能对所有 key 变化兜底；mount 时首帧
  // key 若已是 session key 也由本 effect 覆盖。空持久化值由 parkStartupDraft
  // 自行判空跳过。
  useLayoutEffect(() => {
    if (!draftKey) return;
    restoreParkedStartupDraftFromStorage(draftKey);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [draftKey]);

  // Task 258: ids the user already submitted from the shelf. The snapshot
  // keeps returning them (queued / steer_accepted are still live backend
  // states, so the refresh layer would resurrect the row right after the
  // click — the observed "flash, then the row is back" no-op). The row stays
  // retired once its receipt landed; the set resets with the inbox scope.
  const submittedGuidanceIdsRef = useRef<Set<string>>(new Set());
  const submittedScopeRef = useRef(inboxSessionKey);
  useEffect(() => {
    if (submittedScopeRef.current === inboxSessionKey) return;
    submittedScopeRef.current = inboxSessionKey;
    submittedGuidanceIdsRef.current.clear();
  }, [inboxSessionKey]);
  const applyInboxQueue = useCallback((items: PendingGuidance[]) => {
    // Task 336: retire both what this client submitted from the shelf AND what
    // the transcript already carries an injection receipt for — host guidance
    // and collab replies never pass through the submitted set, yet the backend
    // keeps reporting them until its own acknowledgement lands.
    const retired = retireSubmittedGuidance(items, submittedGuidanceIdsRef.current);
    updatePendingGuidanceForDraft(draftKey, () =>
      guidanceConsumedIds && guidanceConsumedIds.size > 0
        ? retireSubmittedGuidance(retired, guidanceConsumedIds)
        : retired);
  }, [draftKey, guidanceConsumedIds]);
  const collapseInboxQueue = useCallback(() => setGuidanceExpanded(false), []);
  const refreshInboxQueue = useCallback(() => setGuidanceRetryNonce((value) => value + 1), []);
  // tl1465 ②：channelMode（群聊 tab）没有所属会话——enabled=false 结构性
  // 不拉 inbox 队列，引导架不挂（否则 InboxSnapshot("") 落到 Go 侧活动会话，
  // 把那个会话的引导消息渲染进群聊 tab）。群聊只显示成员消息。
  useComposerInboxRefresh(tabId, draftKey, guidanceDraftKey, inboxSessionKey, guidanceQueuePreviewKey, guidanceRetryNonce, running, applyInboxQueue, collapseInboxQueue, refreshInboxQueue, runtimeState.state?.revision, !channelMode);

  // Task 336 hydrate reconciliation: the transcript's ↪ receipts can land
  // AFTER the inbox snapshot applied (tab round-trip, history reload). Re-run
  // the consumed filter whenever the receipt set grows, so a snapshot taken
  // too early cannot leave already-injected rows on the shelf.
  useEffect(() => {
    if (!guidanceConsumedIds || guidanceConsumedIds.size === 0) return;
    updatePendingGuidanceForDraft(draftKey, (items) => {
      const filtered = retireSubmittedGuidance(items, guidanceConsumedIds);
      // Identity guard: a no-op filter returns the same array so React
      // bails out of the re-render. The update helper is a plain per-render
      // closure (refs only), deliberately NOT a dependency here — listing it
      // would re-run this effect every render and loop.
      return filtered.length === items.length ? items : filtered;
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [draftKey, guidanceConsumedIds]);

  useEffect(() => {
    // Cold start (#9580): the first draftKey's persisted draft restores into
    // the empty input. Later keys go through the switch effect above. State
    // mirrors (text/pastedBlocks/attachments/workspaceRefs) refresh their
    // refs on the next render; dedup keys have no state and are set directly.
    // tl2409（R10）：纯引用草稿也在此恢复（正文为空、条目非空）。
    const persisted = loadPersistedComposerDraft(draftKey);
    if (persisted && (persisted.text || persisted.pastedBlocks.length || persisted.attachments.length || persisted.referenceEntries.length)) {
      setText(persisted.text);
      setPastedBlocks(persisted.pastedBlocks.map((block) => ({ ...block })));
      setAttachments(persisted.attachments.map((a) => ({ ...a })));
      setWorkspaceRefs(persisted.workspaceRefs.map((ref) => ({ ...ref })));
      attachmentDedupKeysRef.current = { ...persisted.attachmentDedupKeys };
      const restoredPointers = normalizeReferenceEntries(persisted.referenceEntries);
      if (restoredPointers.length > 0) {
        sessionPointersRef.current = restoredPointers;
        setSessionPointers(restoredPointers);
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    // Debounced write-through (#9580): draft edits land in localStorage
    // ~500ms after they stop; an emptied composer removes the persisted
    // entry. State mirrors live in refs updated during render.
    // tl2409（R10）：引用条目随同笔写穿（纯引用草稿也算非空）。
    persistComposerDraft(draftKey, {
      text,
      pastedBlocks: pastedBlocksRef.current,
      attachments: attachmentsRef.current,
      attachmentDedupKeys: attachmentDedupKeysRef.current,
      workspaceRefs: workspaceRefsRef.current,
      referenceEntries: persistReferenceEntries(sessionPointersRef.current),
    });
  }, [draftKey, text, pastedBlocks, attachments, workspaceRefs, sessionPointers]);

  useEffect(() => {
    return () => {
      draftsBySessionRef.current[activeDraftKeyRef.current] = snapshotComposerDraft();
    };
  }, []);

  const clearNativeClipboardPasteTimer = () => {
    if (nativeClipboardPasteTimerRef.current === null) return;
    window.clearTimeout(nativeClipboardPasteTimerRef.current);
    nativeClipboardPasteTimerRef.current = null;
  };

  useEffect(() => () => clearNativeClipboardPasteTimer(), []);

  useEffect(() => {
    const wasRunning = wasRunningByDraftRef.current[draftKey] ?? running;
    if (wasRunning && !running) {
      setGuidanceExpanded(false);
      if (text.trim() === "") {
        pastedBlocksRef.current = [];
        setPastedBlocks([]);
        setOpenPastedLabels([]);
      }
    }
    wasRunningByDraftRef.current[draftKey] = running;
  }, [draftKey, running, text]);

  // Legacy/local preview items still need the frontend-owned send path; durable items
  // are dispatched and acknowledged exactly once by the Controller after TurnDone.
  // The draft-key guard prevents this compatibility path from using a newly selected session's onSend.
  useEffect(() => {
    // Never auto-send guidance while a decision surface owns the footer —
    // the draft must stay intact until the user finishes the decision.
    if (guidanceDraftKey !== draftKey || running || draftWait || submitDisabled || suspendedByDecision) return;
    const next = pendingGuidance[0];
    if (next?.id.startsWith("local-")) void sendQueuedGuidance(next, draftKey);
  }, [draftKey, guidanceDraftKey, guidanceRetryNonce, running, draftWait, submitDisabled, pendingGuidance, suspendedByDecision]);

  useEffect(() => {
    if (guidanceExpanded && pendingGuidance.length <= 2) setGuidanceExpanded(false);
  }, [guidanceExpanded, pendingGuidance.length]);

  // --- slash commands ---
  const commands = useComposerCommandCatalog(commandCatalog, ready ?? false, cwd, running, workspaceScopeKey ?? "");
  useEffect(() => {
    onInvocationMetadataChange?.(Object.fromEntries(
      commands
        .filter(commandUsesStructuredInvocation)
        .map((command) => [command.name, {
          kind: command.kind === "subagent" ? "subagent" : "skill",
          color: command.color,
        }]),
    ));
  }, [commands, onInvocationMetadataChange]);

  const slashText = useMemo(() => text.replace(/[\r\n]+$/u, ""), [text]);
  const plainSlashQuery = useMemo(() => slashQueryAt(slashText, {
    start: Math.min(plainSelection.start, slashText.length),
    end: Math.min(plainSelection.end, slashText.length),
  }), [plainSelection, slashText]);
  const activeSlashQuery = invocations.length > 0 ? richSlashQuery : plainSlashQuery;
  const slashQuery = activeSlashQuery?.query ?? null;
  const slashMatches = useMemo(
    () => slashQuery === null
      ? []
      : sortSlashCommandsForMenu(commands.filter((c) => c.name.toLowerCase().includes(slashQuery))),
    [slashQuery, commands],
  );
  const slashCommandAtStart = Boolean(
    activeSlashQuery
    && invocations.length === 0
    && slashText.slice(0, activeSlashQuery.from).trim() === "",
  );
  const slashCommandDisabled = useCallback(
    (command: CommandInfo) => !commandAvailableAtSlashPosition(command, slashCommandAtStart),
    [slashCommandAtStart],
  );
  const slashSelectableIndices = useMemo(
    () => slashMatches.flatMap((command, index) => slashCommandDisabled(command) ? [] : [index]),
    [slashCommandDisabled, slashMatches],
  );
  const slashQueryKey = activeSlashQuery
    ? `${activeSlashQuery.from}:${activeSlashQuery.to}:${activeSlashQuery.query}`
    : "";

  // Disabled snippets stay in Settings but never reach the composer menu.
  const enabledQuickCommands = useMemo(
    () => (quickCommands ?? []).filter((entry) => entry.enabled !== false),
    [quickCommands],
  );

  // Task 593 + tl 1273: "!!" — or the full-width "！！", so Chinese-IME users
  // don't have to switch layouts mid-sentence — at the head of ANY line
  // summons the quick-command picker — the same dropdown interaction as "/"
  // but backed by the stored snippets. Line-head only: the token must start
  // right after a line break (or at index 0 of the input) and the caret must
  // stay on that line, so a "!!" buried mid-line never triggers.
  const activeBangSelection = invocations.length > 0 ? richSelection : plainSelection;
  const quickCommandToken = useMemo(() => {
    if (activeBangSelection.start !== activeBangSelection.end) return null;
    const before = slashText.slice(0, Math.min(activeBangSelection.start, slashText.length));
    const match = /(?:^|\n)(?:!!|！！)([^\n]*)$/u.exec(before);
    if (!match) return null;
    // match[0] includes the preceding line break when the token lives on a
    // later line; strip it to get the token's own start offset.
    const from = match.index + (match[0].startsWith("\n") ? 1 : 0);
    const lineEnd = slashText.indexOf("\n", from);
    return {
      from,
      to: lineEnd === -1 ? slashText.length : lineEnd,
      query: match[1].trim().toLowerCase(),
    };
  }, [activeBangSelection, slashText]);
  const quickCommandMatches = useMemo(() => {
    if (!quickCommandToken) return [];
    const query = quickCommandToken.query;
    if (!query) return enabledQuickCommands;
    return enabledQuickCommands.filter((entry) => `${entry.title} ${entry.text}`.toLowerCase().includes(query));
  }, [quickCommandToken, enabledQuickCommands]);
  const quickCommandQueryKey = quickCommandToken
    ? `${quickCommandToken.to}:${quickCommandToken.query}`
    : "";

  // --- slash argument completion ("/cmd <args>") --- mirrors the CLI: once past
  // the command word, the backend suggests sub-commands (/skill → list/show/…,
  // /mcp → add/remove, /model → refs). Fetched from app.SlashArgs. Debounced
  // by 120ms so rapid typing doesn't flood the backend with IPC calls — the
  // menu only updates after the user pauses.
  const [argRes, setArgRes] = useState<SlashArgsResult | null>(null);
  const debounceRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => {
    if (invocations.length > 0 || !slashText.startsWith("/") || !/\s/.test(slashText)) {
      setArgRes(null);
      return;
    }
    let live = true;
    clearTimeout(debounceRef.current);
    debounceRef.current = setTimeout(() => {
      app
        .SlashArgs(slashText)
        .then((r) => {
          if (!live) return;
          // Drop suggestions that wouldn't change the input — the token is already
          // fully typed (e.g. "/skill list" offering "list"). Otherwise the menu
          // lingers on a complete command and Enter keeps "accepting" a no-op
          // instead of sending. (Defense-in-depth: the backend filters these too.)
          // r.items can arrive as null (an empty Go slice serializes to JSON null),
          // so guard before filtering — otherwise the throw is swallowed and the
          // stale menu from the previous keystroke lingers (the /skill list bug).
          const items = asArray(r?.items);
          const from = r?.from ?? 0;
          const useful = items.filter((it) => slashText.slice(0, from) + it.insert !== slashText);
          setArgRes(useful.length > 0 ? { items: useful, from } : null);
          setActive(0);
        })
        .catch(() => {});
    }, 120);
    return () => {
      live = false;
      clearTimeout(debounceRef.current);
    };
  }, [invocations.length, slashText]);

  // --- @ file references (token at the caret — tl2409 触发放宽 R6b/c) ---
  // atToken 以光标为锚返回起止位置：token 不再要求位于全文末尾（后接空白
  // 或换行同样触发），识别与替换共用同一段范围。atDir is its path up to the
  // last "/", atFrag the part after. The menu lists one directory level
  // (atDir) and filters by atFrag — descending one level per pick.
  const activeSelectionForToken = invocations.length > 0 ? richSelection : plainSelection;
  const activeAtToken = useMemo(
    () => activeFileReferenceToken(text, activeSelectionForToken.start),
    [text, activeSelectionForToken.start],
  );
  const atTokenRange = activeAtToken ? { start: activeAtToken.start, end: activeAtToken.end, raw: activeAtToken.raw } : null;
  const atRaw = activeAtToken?.raw ?? null;
  const atDir = activeAtToken?.dir ?? "";
  const atFrag = activeAtToken?.frag ?? "";
  const pastChatToken = useMemo(
    () => activePastChatTokenAt(text, activeSelectionForToken.start),
    [text, activeSelectionForToken.start],
  );
  const pastChatTokenQuery = pastChatToken?.query ?? null;

  const [entries, setEntries] = useState<DirEntry[]>([]);
  const [searchEntries, setSearchEntries] = useState<DirEntry[]>([]);
  const dirCache = useRef<Record<string, DirEntry[]>>({});
  const searchCache = useRef<Record<string, FileRefSearchCacheEntry>>({});
  const fileRefTabId = tabId ?? "";
  const fileRefScopeKey = workspaceScopeKey ?? `${fileRefTabId}\u0000${cwd ?? ""}`;

  const clearFileRefState = useCallback(() => {
    dirCache.current = {};
    searchCache.current = {};
    setEntries([]);
    setSearchEntries([]);
    setShowPastChats(false);
    setPastChats([]);
    setPastChatQuery("");
    setLoadingPastChats(false);
    setShowSessionPointers(false);
    setSessionPointerRows([]);
    setSessionPointerQuery("");
    setLoadingSessionPointers(false);
    setActive(0);
    setDismissed(false);
  }, []);

  // Controller/session changes invalidate @ mention state even when tab and
  // workspace identities stay the same (saved-session rebinds and rebuilds).
  const prevFileRefScopeRef = useRef(fileRefScopeKey);
  useEffect(() => {
    if (prevFileRefScopeRef.current === fileRefScopeKey) return;
    prevFileRefScopeRef.current = fileRefScopeKey;
    clearFileRefState();
  }, [clearFileRefState, fileRefScopeKey]);

  const prevFileRefRefreshKeyRef = useRef(fileRefRefreshKey);
  useEffect(() => {
    if (prevFileRefRefreshKeyRef.current === fileRefRefreshKey) return;
    prevFileRefRefreshKeyRef.current = fileRefRefreshKey;
    clearFileRefState();
  }, [clearFileRefState, fileRefRefreshKey]);

  useEffect(() => {
    if (atRaw === null) return;
    const cached = dirCache.current[atDir];
    if (cached) {
      setEntries(cached);
    } else {
      setEntries([]);
    }
    let live = true;
    app
      .ListDirForTab(fileRefTabId, unescapeRefPath(atDir))
      .then((es) => {
        const list = asArray(es);
        if (!live) return;
        dirCache.current[atDir] = list;
        setEntries(list);
      })
      .catch(() => {});
    return () => {
      live = false;
    };
    // Re-fetch when the menu opens, the directory level changes, or the
    // workspace tree refreshes; cached data is only a fast first paint.
  }, [atRaw === null, atDir, fileRefRefreshKey, fileRefScopeKey, fileRefTabId]);
  useEffect(() => {
    if (atRaw === null || atDir !== "" || atFrag === "") {
      setSearchEntries([]);
      return;
    }
    const cached = searchCache.current[atFrag];
    if (cached) {
      setSearchEntries(cached.entries);
      if (Date.now() - cached.cachedAt < FILE_REF_SEARCH_CACHE_TTL_MS) return;
    } else {
      setSearchEntries([]);
    }
    let live = true;
    app
      .SearchFileRefsForTab(fileRefTabId, atFrag)
      .then((es) => {
        const list = asArray(es);
        if (!live) return;
        searchCache.current[atFrag] = { entries: list, cachedAt: Date.now() };
        setSearchEntries(list);
      })
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [atRaw === null, atDir, atFrag, fileRefRefreshKey, fileRefScopeKey, fileRefTabId]);
  const atMatches = useMemo(
    () => {
      if (atRaw === null) return [];
      return filterAtMatches(entries, searchEntries, atFrag);
    },
    [atRaw, atFrag, entries, searchEntries],
  );

  // Unified menu item model for the @ menu. "past:chats" and "sessions:"
  // (tl2173) are real selectable items, not an active===0 special case.
  type AtMenuItem =
    | { kind: "pastChats" }
    | { kind: "sessionPointers" }
    | { kind: "file"; entry: DirEntry };

  const includePastChatsItem = atRaw !== null && atDir === "" && (atFrag === "" || PAST_CHATS_MENU_ITEM.startsWith(atFrag));
  const includeSessionPointersItem = atRaw !== null && atDir === "" && (atFrag === "" || SESSION_POINTERS_MENU_ITEM.startsWith(atFrag));

  const atMenuItems = useMemo<AtMenuItem[]>(
    () => [
      ...(includePastChatsItem ? [{ kind: "pastChats" as const }] : []),
      ...(includeSessionPointersItem ? [{ kind: "sessionPointers" as const }] : []),
      ...atMatches.map((entry) => ({ kind: "file" as const, entry })),
    ],
    [includePastChatsItem, includeSessionPointersItem, atMatches],
  );
  const atMenuItemKey = useCallback(
    (item: AtMenuItem) => item.kind === "pastChats" ? "past:chats" : item.kind === "sessionPointers" ? "sessions:" : (item.entry.isDir ? "d:" : "f:") + (item.entry.path || item.entry.name),
    [],
  );

  // --- which menu (if any) is open --- (slash command names win; then slash
  // arguments; then @-refs — they're rarely valid at once)
  const menuMode: "slash" | "slasharg" | "at" | "pastChats" | "quickCommands" | null =
    directPastChats
      ? "pastChats"
      : quickCommandMatches.length > 0 && !dismissed
        ? "quickCommands"
        : slashMatches.length > 0 && !dismissed
        ? "slash"
        : argRes && argRes.items.length > 0 && !dismissed
          ? "slasharg"
          : atRaw !== null && !dismissed
            ? "at"
            : null;
  const menuOpen = menuMode !== null;
  // Live menu-mode mirror for non-React listeners (the raw textarea blur
  // handler below, tl 1273 blur-dismiss).
  const menuModeRef = useRef<typeof menuMode>(null);
  menuModeRef.current = menuMode;
  useLayoutEffect(() => {
    if (!menuOpen) return;
    const anchor = composerWrapRef.current;
    if (!anchor) return;
    return observeComposerMenuViewport(anchor);
  }, [menuOpen]);
  const countBase =
    menuMode === "slash"
      ? slashMatches.length
      : menuMode === "slasharg"
        ? argRes!.items.length
        : menuMode === "at"
          ? atMenuItems.length
          : menuMode === "pastChats"
            ? pastChats.length
            : menuMode === "quickCommands"
              ? quickCommandMatches.length
              : 0;

  // Reset highlight + un-dismiss whenever the active query changes.
  useEffect(() => {
    // tl 1273 disambiguation: the quick-command list opens with NO item
    // highlighted — an explicit ArrowDown/ArrowUp/hover selection is required
    // before Enter may consume the token. Every other menu keeps the legacy
    // first-item highlight.
    setActive(quickCommandQueryKey === "" ? 0 : -1);
    setDismissed(false);
  }, [slashQueryKey, atRaw, pastChatTokenQuery, quickCommandQueryKey]);

  useEffect(() => {
    if (transientDismissSignal === undefined || transientDismissSignal === lastTransientDismissSignal.current) return;
    lastTransientDismissSignal.current = transientDismissSignal;
    setDismissed(true);
  }, [transientDismissSignal]);

  const takeSelfDispatchedGuidance = useCallback((text: string, targetDraftKey: string): boolean => {
    const selfDispatched = selfDispatchedGuidanceByDraftRef.current[targetDraftKey] ?? [];
    const idx = selfDispatched.findIndex((queued) => guidanceTextMatches(queued, text));
    if (idx < 0) return false;
    selfDispatched.splice(idx, 1);
    if (selfDispatched.length === 0) delete selfDispatchedGuidanceByDraftRef.current[targetDraftKey];
    return true;
  }, []);

  useEffect(() => {
    if (guidanceDraftKey !== draftKey || !guidanceConsumedKey) return;
    if (guidanceConsumedKey === lastGuidanceConsumedKeyByDraftRef.current[draftKey]) return;
    lastGuidanceConsumedKeyByDraftRef.current[draftKey] = guidanceConsumedKey;
    const consumed = (guidanceConsumedText ?? "").trim();
    if (guidanceConsumedItemId) {
      guidanceReceiptTrackerRef.current?.recordConsumed(draftKey, guidanceConsumedItemId);
    }
    if (!guidanceConsumedItemId && consumed && takeSelfDispatchedGuidance(consumed, draftKey)) return;
    updatePendingGuidanceForDraft(draftKey, (items) => {
      if (items.length === 0) return items;
      const byID = guidanceConsumedItemId
        ? items.findIndex((item) => item.id === guidanceConsumedItemId)
        : -1;
      const idx = guidanceConsumedItemId ? byID : consumed
        ? items.findIndex((item) => guidanceTextMatches(item.submitText, consumed) || guidanceTextMatches(item.text, consumed))
        : -1;
      // Only remove on a real match. Steer notices also fire for guidance this
      // client never queued (another window, bot bridge, turn-end flush) —
      // falling back to dropping items[0] silently deleted unrelated queued
      // guidance (#6238).
      if (idx < 0) return items;
      return items.filter((_, index) => index !== idx);
    });
  }, [draftKey, guidanceDraftKey, guidanceConsumedKey, guidanceConsumedItemId, guidanceConsumedText, takeSelfDispatchedGuidance]);

  // When the @ trigger disappears (user deleted the @), close the past:chats
  // and sessions: sub-menus and reset related state. Without this, showPastChats
  // can outlive the @ token and leave the session list visible with no way to
  // dismiss it.
  useEffect(() => {
    if (menuMode !== "at" && menuMode !== "pastChats" && showPastChats) {
      setShowPastChats(false);
      setPastChatQuery("");
      setActive(0);
    }
    if (menuMode !== "at" && showSessionPointers) {
      setShowSessionPointers(false);
      setSessionPointerQuery("");
      setActive(0);
    }
  }, [menuMode]);

  useEffect(() => {
    if (menuMode && menuMode !== "pastChats") setContentMenuOpen(false);
  }, [menuMode]);

  // A starting run closes the transient content surfaces. Without this the
  // popover state survives the run (its open prop gates on !running) and the
  // menu would pop back unprompted the moment the turn finishes.
  useEffect(() => {
    if (!running) return;
    setContentMenuOpen(false);
    setDirectPastChats(false);
    setShowPastChats(false);
    setPastChatQuery("");
    setShowSessionPointers(false);
    setSessionPointerQuery("");
    if (pastChatToken) setDismissed(true);
  }, [pastChatToken, running]);

  const resetPromptHistoryNavigation = () => {
    if (historyIndexRef.current === -1) return;
    historyIndexRef.current = -1;
    setHistoryIndex(-1);
  };

  const syncPromptHistoryGeneration = () => {
    const nextGeneration = cacheGeneration();
    if (historyGenerationRef.current === nextGeneration) return;
    historyGenerationRef.current = nextGeneration;
    historyEntriesRef.current = [];
    historyLoadRef.current = null;
    historyIndexRef.current = -1;
    setHistoryIndex(-1);
  };

  const ensurePromptHistoryIndex = async (index: number): Promise<boolean> => {
    if (index < historyEntriesRef.current.length) return true;
    if (historyLoadRef.current) await historyLoadRef.current;
    while (index >= historyEntriesRef.current.length) {
      let loaded = 0;
      const task = loadOlder().then((entries) => {
        loaded = entries.length;
        if (loaded > 0) {
          historyEntriesRef.current = historyEntriesRef.current.concat(entries);
        }
      });
      historyLoadRef.current = task;
      await task;
      historyLoadRef.current = null;
      if (loaded === 0) return index < historyEntriesRef.current.length;
    }
    return true;
  };

  const prefetchPromptHistoryTail = () => {
    if (historyLoadRef.current) return;
    void ensurePromptHistoryIndex(historyEntriesRef.current.length);
  };

  // Task 261: history picker loading. Serves the picker from the same tape the
  // arrow navigation uses, so opening it after ArrowUp browsing reuses pages
  // and the generation invalidation stays in one place.
  const loadHistoryPickerPage = async () => {
    setHistoryPickerLoading(true);
    try {
      syncPromptHistoryGeneration();
      const target = Math.max(historyEntriesRef.current.length, 0) + 50;
      await ensurePromptHistoryIndex(Math.max(target - 1, 0));
      setHistoryPickerEntries(historyEntriesRef.current.slice());
      setHistoryPickerHasMore(hasMoreOlder());
    } finally {
      setHistoryPickerLoading(false);
    }
  };

  const openHistoryPicker = () => {
    if (!historyPickerEnabled) return;
    setHistoryPickerOpen(true);
    void loadHistoryPickerPage();
  };

  const closeHistoryPicker = () => {
    setHistoryPickerOpen(false);
  };

  // Picking inserts the entry at the caret (an active selection is consumed,
  // nothing else) - the unsent draft is never discarded. Recorded as an edit
  // transaction, so Ctrl+Z walks straight back to the pre-pick draft.
  const pickHistoryEntry = (entryText: string) => {
    const targetDraftKey = activeDraftKeyRef.current;
    const beforeEdit = composerEditSnapshot(targetDraftKey);
    const selection = getComposerSelection();
    const current = textRef.current;
    const start = Math.min(selection.start, current.length);
    const end = Math.min(selection.end, current.length);
    const next = current.slice(0, start) + entryText + current.slice(Math.max(end, start));
    textRef.current = next;
    setText(next);
    const caret = start + entryText.length;
    setComposerSelection(caret);
    recordComposerEdit(
      targetDraftKey,
      beforeEdit,
      composerEditSnapshot(targetDraftKey, { start: caret, end: caret }),
    );
    setHistoryPickerOpen(false);
    requestActiveDraftFrame(focusComposerInput);
  };

  // 任务 276 修复 b（有界兜底重试）：focus() 在目标瞬时 disabled / 同帧重挂
  // 时会静默失败，此后没有任何机制把焦点还回来。focus 后确认 activeElement
  // 真的落位；未落位则在下一帧重试（上限 COMPOSER_FOCUS_RETRY_FRAMES），期
  // 间草稿切换即放弃（不跨草稿抢焦点，与 epoch 守卫同语义）。重试耗尽仍失败
  // 落探针日志，复发时与探针 1/3 对链。
  const COMPOSER_FOCUS_RETRY_FRAMES = 3;
  const focusComposerInput = (attempt = 0) => {
    const epochAtSchedule = draftActivationEpochRef.current;
    const target = invocationsRef.current.length > 0 ? richInputRef.current : taRef.current;
    target?.focus();
    if (document.activeElement === target) return;
    if (attempt >= COMPOSER_FOCUS_RETRY_FRAMES) {
      reportFrontendLog(
        "composer-focus",
        "focus restore exhausted retries",
        `attempt=${attempt + 1} target=${invocationsRef.current.length > 0 ? "rich" : "plain"}`,
      );
      return;
    }
    requestAnimationFrame(() => {
      if (draftActivationEpochRef.current !== epochAtSchedule) return;
      focusComposerInput(attempt + 1);
    });
  };

  const requestActiveDraftFrame = (callback: () => void) => {
    const activationEpoch = draftActivationEpochRef.current;
    const scheduledKey = activeDraftKeyRef.current;
    requestAnimationFrame(() => {
      if (draftActivationEpochRef.current !== activationEpoch) {
        // 任务 276 探针 3：排定的焦点/选区恢复被草稿切换连坐取消。与探针 1
        // 的 bump 记录按时间对齐即可确认这条链是否为失焦元凶。
        reportFrontendLog(
          "composer-focus",
          "focus restore cancelled by draft epoch",
          `${scheduledKey || "(empty)"} -> ${activeDraftKeyRef.current || "(empty)"}`,
        );
        return;
      }
      callback();
    });
  };

  // 任务 276 修复 b / tl 1910（禁用翻转自愈）：runtimeState.unknown 等瞬时态把
  // textarea 置 disabled 时，现代 Chromium（WebView2）与新版 JSDOM 均按 HTML
  // 焦点修正规则把焦点逐至 body 并异步派发 blur（ta.disabled === true 且
  // relatedTarget == null）。仅在非禁用逐焦的 blur（用户主动离开或焦点显式
  // 转往其他控件）时清曾聚焦标记；重新可用且当前焦点空闲（body 或仍停在输入
  // 框自身）时在帧内有界重试归还，绝不与用户抢焦点。
  const COMPOSER_INPUT_DISABLE_HEAL_FRAMES = 3;
  const composerInputWasFocusedRef = useRef(false);
  const composerInputWasDisabledRef = useRef(false);
  const composerInputDisabled = Boolean(disabled || readOnly);
  useEffect(() => {
    const ta = taRef.current;
    if (!ta) return;
    if (document.activeElement === ta) {
      composerInputWasFocusedRef.current = true;
    }
    const onFocus = () => { composerInputWasFocusedRef.current = true; };
    const onBlur = (event: FocusEvent) => {
      // tl 1910：区分「禁用逐焦 blur」与「用户主动失焦 blur」——目标处于禁用态
      // 且无新焦点目标（relatedTarget == null）为浏览器/JSDOM 禁用逐焦，保留
      // 曾聚焦标记待重新可用时自愈；其余 blur 均清标记。
      const isDisableEviction = ta.disabled && event.relatedTarget == null;
      if (!isDisableEviction) {
        composerInputWasFocusedRef.current = false;
      }
      // tl 1273: blurring the composer dismisses the quick-command popup the
      // same way Esc does. Raw DOM listener because React's synthetic blur
      // does not deliver when React boots with canUseDOM=false (the test
      // harness); menu rows pick on mousedown (focus never leaves the
      // textarea), so mouse selection is unaffected.
      if (menuModeRef.current === "quickCommands") setDismissed(true);
    };
    ta.addEventListener("focus", onFocus);
    ta.addEventListener("blur", onBlur);
    return () => {
      ta.removeEventListener("focus", onFocus);
      ta.removeEventListener("blur", onBlur);
    };
    // invocations 0↔n 会卸载/重挂普通 textarea，监听器跟着重挂。
  }, [invocations.length]);
  useEffect(() => {
    if (composerInputDisabled) {
      composerInputWasDisabledRef.current = true;
      return;
    }
    if (!composerInputWasDisabledRef.current) return;
    composerInputWasDisabledRef.current = false;
    if (!composerInputWasFocusedRef.current) return;
    // 只看 body 与普通 textarea 自身（rich input 永不被禁用，无翻转自愈面；
    // richInputRef 是 imperative handle，不能与 activeElement 比较）。
    const active = document.activeElement;
    if (active && active !== document.body && active !== taRef.current) {
      // 用户已在禁用期间切走焦点，立即清旧标记避免后续禁用循环误抢焦点。
      composerInputWasFocusedRef.current = false;
      return;
    }
    composerInputWasFocusedRef.current = false;
    const epochAtHeal = draftActivationEpochRef.current;
    let attempt = 0;
    const tryRefocus = () => {
      // 任务 913盲区②：自愈放弃路径原先零痕迹——耗尽/被 epoch 连坐取消都查
      // 无日志，复发时与成功探针一样静默，无法区分「没发生」与「发生了但
      // 自愈失败」。放弃必须留痕，走同一 composer-focus 通道。
      if (draftActivationEpochRef.current !== epochAtHeal) {
        reportFrontendLog("composer-focus", "disable-flip heal cancelled by draft epoch");
        return;
      }
      const target = invocationsRef.current.length > 0 ? richInputRef.current : taRef.current;
      target?.focus();
      if (document.activeElement === target) {
        if (target === taRef.current) {
          // 快翻周期中焦点若未离开 textarea，target.focus() 不重发 focus 事件，
          // 显式补回标记保证连续下一次禁用翻转仍可自愈。
          composerInputWasFocusedRef.current = true;
        }
        reportFrontendLog("composer-focus", "focus restored after disable flip");
        return;
      }
      if (attempt >= COMPOSER_INPUT_DISABLE_HEAL_FRAMES) {
        reportFrontendLog("composer-focus", "disable-flip heal exhausted retries", `attempt=${attempt + 1}`);
        return;
      }
      attempt += 1;
      requestAnimationFrame(tryRefocus);
    };
    requestAnimationFrame(tryRefocus);
  }, [composerInputDisabled]);

  const getComposerSelection = () => {
    if (invocationsRef.current.length > 0) return richInputRef.current?.getSelection() ?? richSelection;
    const ta = taRef.current;
    const start = ta?.selectionStart ?? textRef.current.length;
    const end = ta?.selectionEnd ?? start;
    return { start: Math.min(start, end), end: Math.max(start, end) };
  };

  const setComposerSelection = (start: number, end = start, afterInvocationId?: string) => {
    const nextSelection = { start, end, afterInvocationId };
    lastSelectionRef.current = { start, end };
    if (invocationsRef.current.length === 0) setPlainSelection(nextSelection);
    requestActiveDraftFrame(() => {
      if (invocationsRef.current.length > 0) {
        richInputRef.current?.setSelectionRange(start, end, afterInvocationId);
        return;
      }
      const ta = taRef.current;
      if (!ta) return;
      ta.focus();
      ta.setSelectionRange(start, end);
    });
  };

  const focusComposerFromContentBlank = (event: ReactMouseEvent<HTMLDivElement>) => {
    if (event.target !== event.currentTarget || disabled || readOnly) return;
    event.preventDefault();
    setComposerSelection(textRef.current.length);
  };

  const setTextCaretEnd = (next: string, trackEdit = true) => {
    const targetDraftKey = activeDraftKeyRef.current;
    const beforeEdit = trackEdit ? composerEditSnapshot(targetDraftKey) : null;
    textRef.current = next;
    setText(next);
    setComposerSelection(next.length);
    if (beforeEdit) {
      recordComposerEdit(
        targetDraftKey,
        beforeEdit,
        composerEditSnapshot(targetDraftKey, { start: next.length, end: next.length }),
      );
    }
  };

  const setTextForDraft = (targetDraftKey: string, next: string) => {
    if (targetDraftKey === activeDraftKeyRef.current) {
      setTextCaretEnd(next);
      return;
    }
    const draft = cloneComposerDraft(draftsBySessionRef.current[targetDraftKey] ?? emptyComposerDraft());
    draft.text = next;
    draftsBySessionRef.current[targetDraftKey] = draft;
  };

  const rememberCaret = () => {
    caretEverTouchedRef.current = true;
    if (invocationsRef.current.length > 0) {
      const selection = richInputRef.current?.getSelection();
      if (selection) lastSelectionRef.current = { start: selection.start, end: selection.end };
      return;
    }
    const ta = taRef.current;
    if (!ta) return;
    const nextSelection = { start: ta.selectionStart ?? text.length, end: ta.selectionEnd ?? text.length };
    lastSelectionRef.current = nextSelection;
    setPlainSelection(nextSelection);
  };

  const insertNewlineAtCaret = () => {
    const selection = getComposerSelection();
    const targetDraftKey = activeDraftKeyRef.current;
    const beforeEdit = composerEditSnapshot(targetDraftKey, selection);
    const updated = insertComposerNewline(textRef.current, invocationsRef.current, selection);
    textRef.current = updated.text;
    invocationsRef.current = updated.invocations;
    setText(updated.text);
    setInvocations(updated.invocations);
    const caret = selection.start + 1;
    setComposerSelection(caret);
    recordComposerEdit(
      targetDraftKey,
      beforeEdit,
      composerEditSnapshot(targetDraftKey, { start: caret, end: caret }),
    );
  };

  const insertTextAtCaret = (snippet: string) => {
    const selection = getComposerSelection();
    const targetDraftKey = activeDraftKeyRef.current;
    const beforeEdit = composerEditSnapshot(targetDraftKey, selection);
    const start = selection.start;
    const end = selection.end;
    const current = textRef.current;
    const before = current.slice(0, start);
    const after = current.slice(end);
    const leading = before.length === 0 || before.endsWith("\n\n") ? "" : before.endsWith("\n") ? "\n" : "\n\n";
    const body = snippet.trimEnd();
    const trailing = after.length === 0 ? "\n" : after.startsWith("\n") ? "" : "\n\n";
    const inserted = leading + body + trailing;
    const pos = before.length + inserted.length;
    const updated = replaceInvocationTextRange(current, invocationsRef.current, start, end, inserted);
    textRef.current = updated.text;
    invocationsRef.current = updated.invocations;
    setText(updated.text);
    setInvocations(updated.invocations);
    setComposerSelection(pos);
    recordComposerEdit(
      targetDraftKey,
      beforeEdit,
      composerEditSnapshot(targetDraftKey, { start: pos, end: pos }),
    );
  };

  // 任务 869：emoji 紧凑插入——替换选区、无片段式空行分隔，光标落在插入
  // 内容之后；经 replaceInvocationTextRange 保持 @调用 偏移一致，并记录撤销
  // 快照与 insertTextAtCaret 同规。组合 emoji（ZWJ/肤色修饰符）是普通
  // UTF-16 码元序列，slice 拼接天然不截断。
  const insertEmojiAtCaret = (emoji: string) => {
    const selection = getComposerSelection();
    const targetDraftKey = activeDraftKeyRef.current;
    const beforeEdit = composerEditSnapshot(targetDraftKey, selection);
    const updated = replaceInvocationTextRange(
      textRef.current,
      invocationsRef.current,
      selection.start,
      selection.end,
      emoji,
    );
    const pos = selection.start + emoji.length;
    textRef.current = updated.text;
    invocationsRef.current = updated.invocations;
    setText(updated.text);
    setInvocations(updated.invocations);
    setComposerSelection(pos);
    recordComposerEdit(
      targetDraftKey,
      beforeEdit,
      composerEditSnapshot(targetDraftKey, { start: pos, end: pos }),
    );
  };

  const replaceComposerText = (next: string) => {
    clearComposerEditHistory(activeDraftKeyRef.current);
    clearAttachments();
    setWorkspaceRefs([]);
    setSessionRefs([]);
    selectedTextRefsRef.current = [];
    setSelectedTextRefs([]);
    pastedBlocksRef.current = [];
    setPastedBlocks([]);
    setOpenPastedLabels([]);
    setTextCaretEnd(next, false);
  };

  const addWorkspaceReference = (ref: WorkspaceReference) => {
    setWorkspaceRefs((prev) => {
      const key = workspaceReferenceKey(ref);
      if (prev.some((item) => workspaceReferenceKey(item) === key)) return prev;
      const next = [...prev, ref];
      workspaceRefsRef.current = next;
      return next;
    });
    requestActiveDraftFrame(focusComposerInput);
  };

  useEffect(() => {
    if (!insertRequest || insertRequest.id === consumedInsertIdByDraftRef.current[draftKey]) return;
    consumedInsertIdByDraftRef.current[draftKey] = insertRequest.id;
    if (insertRequest.mode === "replace") {
      replaceComposerText(insertRequest.text);
      return;
    }
    if (insertRequest.mode === "prefix") {
      const prefix = `${insertRequest.text.trimEnd()} `;
      const current = textRef.current;
      setTextCaretEnd(current ? prefix + current : prefix);
      return;
    }
    const ref = parseWorkspaceReference(insertRequest.text);
    if (ref) {
      if (!attachmentInputEnabled) return;
      addWorkspaceReference(ref);
      return;
    }
    insertTextAtCaret(insertRequest.text);
  }, [draftKey, insertRequest]);

  useEffect(() => {
    if (!selectedTextRequest || selectedTextRequest.id === consumedSelectedTextIdByDraftRef.current[draftKey]) return;
    consumedSelectedTextIdByDraftRef.current[draftKey] = selectedTextRequest.id;
    const normalized = normalizeSelectedText(selectedTextRequest.text);
    if (!normalized.text) return;
    if (normalized.truncated) showToast(t("composer.selectedTextTruncated"), "warn");
    const path = selectedTextRequest.path;
    const source = selectedTextRequest.source;
    const duplicate = selectedTextRefsRef.current.some(
      (reference) => reference.text === normalized.text
        && (reference.path ?? "") === (path ?? "")
        && (reference.source ?? "") === (source ?? ""),
    );
    if (!duplicate) {
      const next = [
        ...selectedTextRefsRef.current,
        {
          id: `${path ? "code" : source === "terminal" ? "terminal" : "chat"}-selection-${selectedTextRequest.id}`,
          text: normalized.text,
          ...(path ? { path } : {}),
          ...(source ? { source } : {}),
        },
      ];
      selectedTextRefsRef.current = next;
      setSelectedTextRefs(next);
    }
    requestActiveDraftFrame(focusComposerInput);
  }, [draftKey, selectedTextRequest, showToast, t]);

  const expandPastedBlocks = (displayText: string, blocks = pastedBlocksRef.current): string => {
    let expanded = displayText;
    for (const block of blocks) {
      if (expanded.includes(block.label)) {
        expanded = expanded.split(block.label).join(renderPastedBlock(block));
      }
    }
    return expanded;
  };

  const rememberAttachment = (path: string, key: AttachmentDedupKey) => {
    attachmentDedupRef.current.add(key.hash, key.source);
    attachmentDedupKeysRef.current[path] = key;
  };

  const forgetAttachment = (path: string) => {
    const key = attachmentDedupKeysRef.current[path];
    if (key) {
      attachmentDedupRef.current.forget(key.hash, key.source);
      delete attachmentDedupKeysRef.current[path];
    }
  };

  const clearAttachments = () => {
    attachmentsRef.current = [];
    setAttachments([]);
    attachmentDedupRef.current.clear();
    attachmentDedupKeysRef.current = {};
  };

  const removeAttachment = (path: string) => {
    forgetAttachment(path);
    setAttachments(attachmentsRef.current.filter((x) => x.path !== path));
    requestActiveDraftFrame(focusComposerInput);
  };

  const attachmentSeenInDraft = (targetDraftKey: string, key: AttachmentDedupKey): boolean => {
    if (targetDraftKey === activeDraftKeyRef.current) return attachmentDedupRef.current.seen(key.hash, key.source);
    const draft = draftsBySessionRef.current[targetDraftKey];
    return draft ? draftHasAttachmentDedupKey(draft, key) : false;
  };

  const addAttachmentToDraft = (targetDraftKey: string, attachment: Attachment, key: AttachmentDedupKey): boolean => {
    if (targetDraftKey === activeDraftKeyRef.current) {
      if (attachmentDedupRef.current.seen(key.hash, key.source)) return false;
      rememberAttachment(attachment.path, key);
      const next = [...attachmentsRef.current, attachment];
      attachmentsRef.current = next;
      setAttachments(next);
      return true;
    }
    const draft = cloneComposerDraft(draftsBySessionRef.current[targetDraftKey] ?? emptyComposerDraft());
    if (draftHasAttachmentDedupKey(draft, key)) return false;
    draft.attachmentDedupKeys[attachment.path] = key;
    draft.attachments = [...draft.attachments, attachment];
    draftsBySessionRef.current[targetDraftKey] = draft;
    return true;
  };

  const addWorkspaceReferenceToDraft = (targetDraftKey: string, ref: WorkspaceReference) => {
    if (targetDraftKey === activeDraftKeyRef.current) {
      addWorkspaceReference(ref);
      return;
    }
    const draft = cloneComposerDraft(draftsBySessionRef.current[targetDraftKey] ?? emptyComposerDraft());
    const key = workspaceReferenceKey(ref);
    if (draft.workspaceRefs.some((item) => workspaceReferenceKey(item) === key)) return;
    draft.workspaceRefs = [...draft.workspaceRefs, ref];
    draftsBySessionRef.current[targetDraftKey] = draft;
  };

  // tl1465 D：回填缺预览的附件 chip 缩略图——持久化层只存 path（群聊 Hub
  // 面板写入/重启恢复的 chip 均无 previewUrl），channelMode 下用群读桥补齐，
  // 切 tab 后粘图以缩略图在场（此前是文件名 chip）。会话模式的恢复形态
  // （文件名 chip）保持不变，本效果只作用于群聊。
  useEffect(() => {
    if (!channelMode) return;
    if (typeof app.ChannelAttachmentDataURL !== "function") return;
    const missing = attachments.filter((a) => !a.previewUrl);
    if (missing.length === 0) return;
    let alive = true;
    for (const item of missing) {
      attachmentPreviewRouted(item.path).then((url) => {
        if (!alive || !url) return;
        if (attachmentsRef.current.some((a) => a.path === item.path && a.previewUrl)) return;
        const next = attachmentsRef.current.map((a) => (a.path === item.path ? { ...a, previewUrl: url } : a));
        attachmentsRef.current = next;
        setAttachments(next);
      }).catch(() => { /* 缺预览=文件名 chip，不阻断 */ });
    }
    return () => { alive = false; };
  }, [attachments, channelMode, attachmentPreviewRouted]);

  // tl2612：受理清空与草稿落盘竞态。清空过去只完成内存态：持久层删除被延后
  // 到当前会话 effect + 150ms 防抖，后台会话甚至没有删除路径（切走时的立即
  // 快照写反而把旧稿固化）。受理后立即强退（更新重启/进程终止，不触发
  // pagehide）或受理窗口切会话后台回执，重启后旧稿回流输入框。因此受理清空
  // 必须同步失效持久层：按提交时的持久化快照立即删除并登记代次守卫（指纹拦
  // 截迟到的旧写复活），不依赖该会话此刻是否 active、不等防抖、不等退出事件。
  // 无快照的调用面退化为纯删除（不设守卫）。
  const clearSubmittedDraft = (targetDraftKey: string, submittedPersisted?: PersistedComposerDraft) => {
    clearComposerEditHistory(targetDraftKey);
    if (targetDraftKey === activeDraftKeyRef.current) {
      textRef.current = "";
      setText("");
      invocationsRef.current = [];
      setInvocations([]);
      setRichSlashQuery(null);
      historyIndexRef.current = -1;
      setHistoryIndex(-1);
      clearAttachments();
      workspaceRefsRef.current = [];
      setWorkspaceRefs([]);
      sessionRefsRef.current = [];
      setSessionRefs([]);
      sessionPointersRef.current = [];
      setSessionPointers([]);
      selectedTextRefsRef.current = [];
      setSelectedTextRefs([]);
      pastedBlocksRef.current = [];
      setPastedBlocks([]);
      openPastedLabelsRef.current = [];
      setOpenPastedLabels([]);
      savedTextRef.current = "";
    } else {
      const draft = cloneComposerDraft(draftsBySessionRef.current[targetDraftKey] ?? emptyComposerDraft());
      draft.text = "";
      draft.invocations = [];
      draft.attachments = [];
      draft.workspaceRefs = [];
      draft.pastedBlocks = [];
      draft.openPastedLabels = [];
      draft.sessionRefs = [];
      draft.sessionPointers = [];
      draft.selectedTextRefs = [];
      draft.attachmentDedupKeys = {};
      draft.historyIndex = -1;
      draft.savedText = "";
      draftsBySessionRef.current[targetDraftKey] = draft;
    }
    // tl2612：两分支共同收口——持久层同步失效。active 分支此后 effect 会以空
    // 内容写一次（异指纹解除守卫）；background 分支没有 effect，本次立即删除
    // 就是它唯一的持久层清空机会。
    if (submittedPersisted) invalidatePersistedComposerDraftForSubmitted(targetDraftKey, submittedPersisted);
    else deletePersistedComposerDraft(targetDraftKey);
  };

  const clearIntentCloseTimer = useCallback(() => {
    if (intentCloseTimerRef.current === null) return;
    window.clearTimeout(intentCloseTimerRef.current);
    intentCloseTimerRef.current = null;
  }, []);

  // Hover timers only touch refs — no useCallback cross-deps (avoids TDZ on HMR).
  const clearHoverTimer = (timerRef: { current: number | null }) => {
    if (timerRef.current == null) return;
    window.clearTimeout(timerRef.current);
    timerRef.current = null;
  };

  const closeIntentMenu = useCallback((afterClose?: () => void) => {
    clearIntentCloseTimer();
    clearHoverTimer(intentHoverTimerRef);
    setIntentMenuClosing(true);
    window.requestAnimationFrame(() => setIntentMenuOpen(false));
    const reduceMotion = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    intentCloseTimerRef.current = window.setTimeout(() => {
      intentCloseTimerRef.current = null;
      setIntentMenuClosing(false);
      afterClose?.();
    }, reduceMotion ? 0 : ANCHORED_POPOVER_CLOSE_MS);
  }, [clearIntentCloseTimer]);

  useEffect(() => () => {
    clearIntentCloseTimer();
    clearHoverTimer(intentHoverTimerRef);
  }, [clearIntentCloseTimer]);

  const fileDedupKey = async (file: File): Promise<AttachmentDedupKey> => ({
    hash: await sha256(file),
    source: `file:${file.name}:${file.size}:${file.lastModified}`,
  });

  const planModeOn = collaborationMode === "plan";
  const activeGoal = (goal ?? "").trim();
  const goalModeOn = collaborationMode === "goal";
  // 任务 465 两维矩阵：autopilot 是第一维裸旗，不再从合成标签推导——
  // goal × autopilot 同开时标签是 "goal"，只有这面旗能点亮模式条第四档。
  const autopilotModeOn = Boolean(autopilotOn);
  const warnImageInputFallback = useCallback((message?: string) => {
    const text = message ?? t("composer.imageInputUnsupported");
    showToast(text, "warn");
  }, [showToast, t]);

  const followupDraftFingerprint = (key: string): string => {
    const draft = key === activeDraftKeyRef.current ? {
      text: textRef.current, invocations: invocationsRef.current, attachments: attachmentsRef.current,
      workspaceRefs: workspaceRefsRef.current, sessionRefs: sessionRefsRef.current,
      sessionPointers: sessionPointersRef.current,
      selectedTextRefs: selectedTextRefsRef.current, pastedBlocks: pastedBlocksRef.current,
    } : draftsBySessionRef.current[key] ?? emptyComposerDraft();
    return JSON.stringify([draft.text, draft.invocations, draft.attachments, draft.workspaceRefs,
      draft.sessionRefs, draft.sessionPointers, draft.selectedTextRefs, draft.pastedBlocks]);
  };

  // 任务 1024：草稿优化——把当前草稿交给辅助模型改写（结构化+无歧义），
  // 结果回填输入框、绝不自动发送（用户确认后才走正常 submit）。原稿被 setText
  // 覆盖即持久化层已接管；改写失败/超时/空结果一律静默降级为「不改写」。
  // 任务 1052：入口改为先弹档位弹窗，选档后带 contextBudgetKB 发起改写。
  // tl1427：请求带代际（draftRewriteSeqRef）——取消/新一轮发起后，迟到的旧
  // 结果按代际校验丢弃（绝不覆盖用户新输入）；取消不打断在途网络层（Wails
  // 调用不可 abort，Go 侧 60s 超时自然收口），只是前端不再消费。收尾经
  // traceDraftRewrite 落一条 trajectoryOnly 轨迹记录（只进轨迹台账，不进
  // transcript，记录不含草稿正文）。
  const rewriteDraft = async (contextBudgetKB: number) => {
    if (!draftRewriteOn || draftRewriting) return;
    const current = textRef.current.trim();
    if (!current) return;
    const seq = ++draftRewriteSeqRef.current;
    const startedAt = Date.now();
    draftRewriteStartedAtRef.current = startedAt;
    setDraftRewriting(true);
    try {
      const budgetBytes = (contextBudgetKB > 0 ? contextBudgetKB : 10) * 1024;
      // tl1441 ③：channelMode 走群聊改写链——上下文=群尾窗（rewriteContextProvider
      // 提供），辅助模型借首个就绪会话控制器（RewriteDraftForChannel）；失败
      // 静默降级为「不改写」，与既有合同一致。
      let recent = "";
      let rewritten = "";
      if (channelMode) {
        recent = rewriteContextProvider ? await rewriteContextProvider() : "";
        if (recent.length > budgetBytes) recent = recent.slice(-budgetBytes);
        rewritten = await app.RewriteDraftForChannel(current, recent, contextBudgetKB);
      } else {
        // 取本 tab 最近若干条消息的文本尾巴：前端按所选档位裁剪（与 Go 侧
        // DraftRewriteMaxBudgetBytes 同一数字口径的第二道闸，0=默认 10KB）。
        const page = await app.HistoryPageForTab(tabId ?? "", 0, 8);
        recent = (page.messages ?? [])
          .map((m) => (m.role === "user" ? `用户：${m.content}` : `助手：${m.content}`))
        .join("\n")
          .slice(-budgetBytes);
        rewritten = await app.RewriteDraftForTab(tabId ?? "", current, recent, contextBudgetKB);
      }
      // tl1427 竞态钉：本请求已被取消（或已有新一轮在途）时，迟到结果整体
      // 丢弃——不回填、不记轨迹（取消路径已记）、不复位按钮态。
      if (seq !== draftRewriteSeqRef.current) return;
      if (typeof rewritten === "string" && rewritten.trim() && rewritten.trim() !== current) {
        setText(rewritten);
      }
      traceDraftRewrite(tabId, "done", Date.now() - startedAt);
    } catch {
      if (seq === draftRewriteSeqRef.current) {
        // 静默降级：草稿保持原样，不打断输入。轨迹记一次失败调用。
        traceDraftRewrite(tabId, "failed", Date.now() - startedAt);
      }
    } finally {
      if (seq === draftRewriteSeqRef.current) setDraftRewriting(false);
    }
  };

  // tl1427：增强中可取消（对齐 zcode「Cancel enhance」双态第二态）——取消=
  // 代际失效（在途结果回来即丢弃）+ 恢复输入态；草稿不丢；不改写已发生的
  // 网络/后端状态，只是前端不再消费。给一条 toast 确认（对齐 zcode
  // cancelled 提示语义）与一条轨迹记录。
  const cancelDraftRewrite = () => {
    if (!draftRewriting) return;
    draftRewriteSeqRef.current += 1;
    setDraftRewriting(false);
    showToast(t("composer.rewriteCancelled"), "info");
    traceDraftRewrite(tabId, "cancelled", Date.now() - draftRewriteStartedAtRef.current);
  };

  // 任务 1052：改写按钮点击——空草稿弹提示不发请求（tl1427：从静默 return
  // 改为提示，语义对齐 zcode "Type a prompt before enhancing it"，走我方三语
  // toast 体系）；有草稿弹档位选择弹窗（选档才改写，取消=零请求）。档位读写
  // 在弹窗组件内（localStorage 持久化）。
  const openDraftRewritePicker = () => {
    if (!draftRewriteOn || draftRewriting) return;
    if (!textRef.current.trim()) {
      showToast(t("composer.rewriteDraftEmpty"), "info");
      return;
    }
    setDraftRewritePickerOpen(true);
  };

  const chooseDraftRewriteBudget = (kb: number) => {
    setDraftRewritePickerOpen(false);
    void rewriteDraft(kb);
  };

  // tl2679 方案A：mode 缺省 "queue"（主按钮/Enter=真排队）；"steer-now" 由
  // 「插入当前轮」独立控件传入（tl2485 r2 当轮 steer 即时注入，不进队列）。
  const submit = async (mode: "queue" | "steer-now" = "queue") => {
    const composerStarted = bootSurface ? Date.now() : undefined;
    // Task 181: while a queued guidance entry is loaded in the composer, the send
    // key saves that edit (in place, or as a new tail entry when it is already
    // delivering) instead of submitting a fresh message — one composer, two modes.
    if (guidanceCompose) {
      await saveGuidanceCompose();
      return;
    }
    const submitDraftKey = activeDraftKeyRef.current;
    const submitPendingKey = pendingKey;
    const submitTabId = tabId;
    // tl2612：受理等待前的持久化形态快照——受理清空时据此立即失效持久层旧稿
    // 并登记代次守卫指纹。必须在本函数任何 await 与分支（含 pendingFollowups
    // 确认分支）之前捕获：此刻内存即提交内容。
    const submittedPersistedDraft = draftToPersistedComposerDraft(snapshotComposerDraft());
    const ownsDraft = () => activeDraftKeyRef.current !== submitDraftKey || activeTargetRef.current.pendingKey === submitPendingKey;
    if (draftIsSubmitting(submitDraftKey)) {
      // tl1162：受理慢（runtime 重建窗口可达数十秒）时 submitting latch 挂着，
      // Enter 重发此前在这里被静默吞掉——用户看到的是「发了没反应」。改发一条
      // 提示后返回，latch 语义不变。
      showToast(t("composer.submitInFlight"), "info");
      return;
    }
    const unresolved = pendingFollowups.get(submitPendingKey);
    if (pendingFollowup !== unresolved) return;
    if (unresolved) {
      if (receiptUnavailable) {
        showToast(t("composer.receiptUnavailable"), "warn");
        return;
      }
      updateSubmittingForDraft(submitDraftKey, true);
      try {
        await confirmFollowup(app, unresolved);
        if (ownsDraft() && pendingFollowups.get(submitPendingKey) === unresolved && followupDraftFingerprint(submitDraftKey) === unresolved.draft) clearSubmittedDraft(submitDraftKey, submittedPersistedDraft);
        pendingFollowups.clear(submitPendingKey, unresolved);
        setGuidanceRetryNonce(value => value + 1);
      } catch {
        showToast(t("runtime.unconfirmed"), "warn");
      } finally {
        updateSubmittingForDraft(submitDraftKey, false);
      }
      return;
    }
    if (draftWait || (running && isStopSettling())) {
      showToast(draftWait || t("composer.draftStopping"), "info");
      return;
    }
    if (disabled || (!running && submitDisabled) || readOnly) {
      // Never swallow a deliberate send: the button is already disabled for these
      // states, so reaching here means Enter was pressed - say why instead.
      const blockedReason = readOnly
        ? (readOnlyNotice || t("composer.readOnlyChannel"))
        : disabled
          ? t("composer.blockedDisabled")
          : submitDisabledReason;
      if (blockedReason) showToast(blockedReason, "warn");
      return;
    }
    const currentText = textRef.current;
    const rawDraft = trimInvocationDraft(currentText, invocationsRef.current);
    const typedGoalDraft = goalModeOn && !activeGoal && rawDraft.invocations.length === 0
      ? typedStructuredInvocationDraft(rawDraft.text, commands)
      : null;
    const trimmedDraft = typedGoalDraft ?? rawDraft;
    const trimmedText = trimmedDraft.text;
    if (draftHasPendingPaste(submitDraftKey)) return;
    if (!attachmentInputEnabled && (attachmentsRef.current.length > 0 || workspaceRefsRef.current.length > 0)) return;
    if (!imageInputEnabled && !imageUnderstandingEnabled && hasImageAttachments(attachmentsRef.current)) {
      warnImageInputFallback();
    }
    // 任务 1008：门未开时音频附件不进请求，提交前如实提醒（后端注记同口径）。
    if (!audioInputEnabled && hasAudioAttachments(attachmentsRef.current)) {
      showToast(t("composer.audioInputDisabled"), "warn");
    }
    // tl1767：门未开时视频附件不进请求（后端注记同口径），提交前如实提醒。
    if (!videoInputEnabled && hasVideoAttachments(attachmentsRef.current)) {
      showToast(t("composer.videoInputDisabled"), "warn");
    }
    const currentAttachments = attachmentsRef.current;
    const currentWorkspaceRefs = workspaceRefsRef.current;
    const inlineInvocationCount = trimmedDraft.invocations.filter((invocation) => invocation.command.kind === "skill").length;
    const subagentInvocationCount = trimmedDraft.invocations.filter((invocation) => invocation.command.kind === "subagent").length;
    if (goalModeOn && !activeGoal && trimmedDraft.invocations.length > 0 && !trimmedText) {
      // Goal setup still needs task text when a structured invocation is
      // present. Attachments and workspace refs remain valid task-only input.
      setComposerPrompt(t("composer.goalInputRequired"));
      requestActiveDraftFrame(focusComposerInput);
      return;
    }
    if (!trimmedText && currentAttachments.length === 0 && currentWorkspaceRefs.length === 0 && inlineInvocationCount === 0) {
      if (goalModeOn && !activeGoal) {
        setComposerPrompt(t("composer.goalInputRequired"));
        requestActiveDraftFrame(focusComposerInput);
      } else if (subagentInvocationCount > 0) {
        setComposerPrompt(t("composer.subagentTaskRequired"));
        requestActiveDraftFrame(focusComposerInput);
      }
      return;
    }
    setComposerPrompt(null);
    updateSubmittingForDraft(submitDraftKey, true);
    const submittedDraft = followupDraftFingerprint(submitDraftKey);
    const currentSessionRefs = sessionRefsRef.current;
    const currentSessionPointers = sessionPointersRef.current;
    const currentSelectedTextRefs = selectedTextRefsRef.current;
    const currentPastedBlocks = [...pastedBlocksRef.current];
    // tl2409（R8）：正文出现 {N} 而无对应条目 → 发送前提示一次，不阻塞、
    // 不改写（占位符无来源标识，无法分清用户意图）。
    const danglingSlots = danglingPlaceholderSlots(trimmedText, currentSessionPointers);
    if (danglingSlots.length > 0) showToast(t("composer.referenceDanglingWarning"), "warn");
    try {
      if (finishing && !submitPendingKey) throw new Error("reasonix_error:inbox_not_submitted");
      const target = finishing && app.CaptureInboxTarget
        ? await app.CaptureInboxTarget(submitTabId || "", inboxSessionPath || "") : undefined;
      const orderedAttachments = sortComposerAttachments(currentAttachments);
      const refs = [
        ...currentWorkspaceRefs.map((ref) => formatWorkspaceReference(ref.path, ref.isDir)),
        ...orderedAttachments.map((a) => `@${a.path}`),
      ].join(" ");
      const displayRefs = [
        ...currentWorkspaceRefs.map((ref) => formatWorkspaceReference(ref.displayPath || ref.path, ref.isDir)),
        ...orderedAttachments.map(formatAttachmentDisplayReference),
        ...currentSelectedTextRefs.map(formatSelectionLabel),
      ].join(" ");
      const displayText = [trimmedText, displayRefs].filter(Boolean).join(trimmedText && displayRefs ? " " : "");
      // PR-B: when past:chats refs are attached, prepend their formatted transcript
      // to submitText only (displayText stays unchanged so the user still sees their
      // original prompt in the input preview). With no refs we keep the original
      // submitText verbatim — no header, no rewording, byte-identical to pre-PR-B.
      // tl2173: pointer-only refs (sessions:) prepend a self-describing pointer
      // block ahead of any transcript — no content injection, no PreviewSession
      // call by design; displayText stays untouched (PR-B precedent).
      // tl2409（R9/A7/A8）：编号引用段经统一格式化入口 formatNumberedReferenceBlock
      // （每行 {N} + 条目文案，含 @ 可逆编码）；无条目时输出空串，与原流程
      // 逐字一致。
      const sessionPointerContext = formatNumberedReferenceBlock(currentSessionPointers, t);
      const pointerPrefix = sessionPointerContext ? `${sessionPointerContext}\n\n` : "";
      // tl2413（批 B）A24/A32：同一批已规整字段一次产出只读摘要（R2）——
      // 条目卡（编号对象）+ 附带对话卡（每会话一张，不编号）。
      const sessionContextResult = currentSessionRefs.length === 0 ? { text: "", perRef: [] as SessionContextRefStats[] } : await buildSessionContext(currentSessionRefs, t);
      const sessionContext = sessionContextResult.text;
      const selectedTextContext = formatSelectedTextContext(currentSelectedTextRefs);
      const invocationText = serializeInvocationSubmit(trimmedText, trimmedDraft.invocations);
      const baseSubmitText = [expandPastedBlocks(invocationText, currentPastedBlocks), refs].filter(Boolean).join(" ");
      const submitBase = sessionContext ? `${pointerPrefix}${sessionContext}${baseSubmitText}` : `${pointerPrefix}${baseSubmitText}`;
      const submitText = [submitBase, selectedTextContext].filter(Boolean).join("\n\n");
      const structuredInput = [expandPastedBlocks(trimmedText, currentPastedBlocks), refs].filter(Boolean).join(" ");
      const structured = trimmedDraft.invocations.length > 0 ? {
        display: [invocationText, displayRefs].filter(Boolean).join(invocationText && displayRefs ? " " : ""),
        input: [sessionContext ? `${pointerPrefix}${sessionContext}${structuredInput}` : `${pointerPrefix}${structuredInput}`, selectedTextContext].filter(Boolean).join("\n\n"),
        invocations: invocationRequests(trimmedDraft.invocations),
      } satisfies StructuredInvocationSubmit : undefined;
      // tl2413（批 B）R2/R5：气泡内即时摘要。卡面副标题与复制取原值（批 A 的
      // @ 编码不进卡面）；附带对话卡按 A32 三态如实显示。
      const refSummary = buildRefSummary(
        currentSessionPointers.map((p) => {
          const kind = referenceEntryKindOf(p);
          const title = p.title ?? "";
          const id = p.contactId || p.topicId || "";
          return {
            slot: p.slot,
            kind,
            title,
            subtitle: kind === "session"
              ? t("msg.refCardSessionSubtitle", { id: shortRefId(id) })
              : kind === "topicGroup"
                ? (p.projectName ? t("msg.refCardTopicGroupSubtitle", { project: p.projectName }) : t("msg.refCardTopicGroupNoProjectSubtitle"))
                : kind === "project"
                  ? (p.projectRoot ? t("msg.refCardProjectSubtitle", { path: p.projectRoot }) : t("msg.refCardProjectNoRootSubtitle"))
                  : t("msg.refCardProjectGroupSubtitle"),
            copyValue: kind === "session" ? (p.contactId || undefined) : (kind === "project" ? (p.projectRoot || undefined) : undefined),
          };
        }),
        sessionContextResult.perRef.map((r) => ({
          title: r.title,
          transcriptState: (r.failed ? "failed" : r.count > 0 ? "attached" : "empty") as "failed" | "attached" | "empty",
          attachedCount: r.count,
        })),
      );
      if (running) {
        // An entity-only submit has an empty displayText (entities live
        // outside the text model); fall back to the serialized slash form so
        // the queue shows the invocation instead of silently dropping it
        // while clearSubmittedDraft wipes the composer.
        const guidanceText = displayText.trim() || (structured?.display.trim() ?? "");
        const guidanceSubmitText = submitText.trim();
        if (guidanceText) {
          // tl2679 方案A（用户 20270102 17:35 拍板）：busy 提交的两个去向——
          //   默认「加入队列」= 真排队：durable followup 队列，条目留在
          //   ComposerGuidanceShelf（带时间戳行）可管理，正文不立即出现；轮
          //   空闲后由既有轮末泵派发（task 221 合并组/tl2413 机制复用，多条
          //   排队合并注入，不退回逐条串行慢注入）。
          //   「插入当前轮」（steer-now，独立控件）= tl2485 r2 当轮 steer
          //   即时注入，不进队列——transcript 气泡即其回执面。
          if (!finishing && !localDurableGuidance && onSteer) {
            try {
              // tl2485 r2: structured（上方一次构造）同参递交；纯文本 steer 传
              // undefined 保持原文。
              await onSteer(guidanceSubmitText, submitTabId, structured);
              // tl1162：steer 受理也可能慢（runtime 重建窗口）。返回时草稿已被
              // 用户改写就不再清——与下方主分支同一指纹守卫。
              if (followupDraftFingerprint(submitDraftKey) === submittedDraft) clearSubmittedDraft(submitDraftKey, submittedPersistedDraft);
            } catch (error) {
              showToast(formatInboxError(error, locale), "warn");
            }
            return;
          }
          // tl2679：「插入当前轮」显式入口（与上方 opt-out 分支同一 tl2485 r2
          // 路径，语义不动只加独立入口）。onSteer 缺失的 surface 退回下方
          // durable 排队——消息不丢优先于注入时机。
          if (mode === "steer-now" && !finishing && onSteer) {
            try {
              await onSteer(guidanceSubmitText, submitTabId, structured);
              if (followupDraftFingerprint(submitDraftKey) === submittedDraft) clearSubmittedDraft(submitDraftKey, submittedPersistedDraft);
            } catch (error) {
              showToast(formatInboxError(error, locale), "warn");
            }
            return;
          }
          // Durable follow-up (真排队): only clear the composer after a durable receipt.
          const receiptTracker = guidanceReceiptTrackerRef.current;
          receiptTracker?.start(submitDraftKey);
          let unresolvedRequest: PendingFollowup | undefined;
          try {
            const { enqueueInboxGuidance } = await import("../lib/inboxGuidanceSubmit");
            const request: PendingFollowup = { key: `followup-${crypto.randomUUID()}`, target,
              tabId: submitTabId || "", display: guidanceText, submit: guidanceSubmitText, structured, draft: submittedDraft };
            if (finishing) {
              unresolvedRequest = request;
              pendingFollowups.set(submitPendingKey, request);
            }
            const receipt = finishing
              ? target && app.EnqueueInboxFollowupForTarget
                ? await app.EnqueueInboxFollowupForTarget(target, guidanceText, guidanceSubmitText, structured?.invocations ?? [], request.key)
                : await enqueueInboxGuidance(app, submitTabId || "", guidanceText, guidanceSubmitText, structured, { idempotency: request.key, turnKey: stopKey })
              // tl2679 方案A：busy 排队不再绑定当轮——原 enqueueInboxGuidanceForActiveTurn
              // 的 steer fence（EnqueueInboxSteerForTurn）让条目即刻被当轮消费，
              // 正是「按下即注入、shelf 恒空」的根因；改走 durable followup
              // 队列等轮空闲泵派发。
              : await enqueueInboxGuidance(app, submitTabId || "", guidanceText, guidanceSubmitText, structured, { turnKey: stopKey });
            if (receipt?.error) throw new Error(receipt.error);
            // An in-flight duplicate is not evidence of durable admission.
            const duplicate = Boolean((receipt as { duplicate?: boolean } | undefined)?.duplicate);
            if (!receipt?.itemId) throw new Error("Follow-up receipt unconfirmed");
            const itemId = receipt.itemId;
            const consumedBeforeReceipt = receiptTracker?.takeConsumed(submitDraftKey, itemId) ?? false;
            // tl2679 方案A：排队条目一律留在 shelf（带时间戳行，行内编辑/丢弃/
            // 排序/多选批量可用），不再折进 transcript 气泡——Task 258 的
            // 「Enter follow-up=气泡不占 shelf」语义由本任务反转为「Enter
            // follow-up=shelf 行」；气泡面只留给「插入当前轮」与行级 steer。
            // 竞态兜底：receipt 到来前条目已被泵消费（consumedBeforeReceipt）
            // 则正文已在 transcript，不再补挂 shelf 行（不重）。
            if (!duplicate && !consumedBeforeReceipt) {
              updatePendingGuidanceForDraft(submitDraftKey, (items) => {
                const next = items.map((item) => receipt.paused ? { ...item, paused: true } : item);
                if (next.some((item) => item.id === itemId)) return next;
                return [...next, {
                  id: itemId,
                  text: guidanceText.slice(0, 120),
                  submitText: "",
                  intent: "followup",
                  state: "queued",
                  source: "desktop",
                  paused: Boolean(receipt.paused),
                  structured,
                  // 任务998：receipt 时刻即入队时刻——时间戳行用提交瞬间，不等
                  // 快照回读。
                  createdAt: Date.now(),
                }];
              });
            }
            if (ownsDraft() && (!finishing || pendingFollowups.get(submitPendingKey) === request) && followupDraftFingerprint(submitDraftKey) === submittedDraft) clearSubmittedDraft(submitDraftKey, submittedPersistedDraft);
            if (finishing) {
              pendingFollowups.clear(submitPendingKey, request);
              setGuidanceRetryNonce(value => value + 1);
            }
            if (finishing) showToast(t("runtime.queued"), "info");
          } catch (error) {
            if (unresolvedRequest && followupNotSubmitted(error)) pendingFollowups.clear(submitPendingKey, unresolvedRequest);
            showToast(formatInboxError(error, locale), "warn");
            // Keep draft on durable failure.
          } finally {
            receiptTracker?.finish(submitDraftKey);
          }
        }
        return;
      }
      await onSend(displayText, submitText, submitTabId, structured, refSummary, composerStarted);
      // tl1162（切模型后输入丢失+重发无响应）：非 running 主分支的受理等待没
      // 有上界——切模型/切 effort 触发 runtime 重建时（desktop.log 2026-10-25
      // 23:34 事故：set-effort fallback 重建 61s，controller_submit 阻塞 27s），
      // await onSend 挂起的窗口内用户可能已切走会话又切回，或在输入框重写了
      // 新内容。迟到的无条件 clearSubmittedDraft 会把此刻输入框里的新内容一并
      // 吞掉（followup/steer/durable 分支均有指纹守卫，唯独这条最高频路径漏
      // 了）。只在草稿仍是提交时的那份（指纹一致）才清；已被改写则保留用户
      // 当前输入，由用户自行决定重发或丢弃。
      if (followupDraftFingerprint(submitDraftKey) === submittedDraft) clearSubmittedDraft(submitDraftKey, submittedPersistedDraft);
    } catch (error) {
      showToast(formatInboxError(error, locale), "warn");
    } finally {
      updateSubmittingForDraft(submitDraftKey, false);
    }
  };

  const sendQueuedGuidance = async (
    item: PendingGuidance,
    targetDraftKey = activeDraftKeyRef.current,
    targetTabId = tabId,
  ) => {
    // Batch-6 addendum (258 phase 1, absorbed from the MiMo AB side): every
    // entry refusal below used to return silently — the row stayed put and
    // the click looked dead, and a latch leaked by a batch/unmount path
    // silenced every later send forever. Each refusal now says why, and the
    // stale sending-latch self-heals so one stuck row cannot mute the shelf.
    // Input-side refusals only: the receipt-side steer/follow-up bubble flow
    // added by 258 stays toast-free (no double messaging on rejected steers).
    if (targetDraftKey !== activeDraftKeyRef.current) {
      showToast(t("composer.guidanceWrongDraft"), "warn");
      return;
    }
    if (disabled || readOnly) {
      showToast(t("composer.guidanceNotWritable"), "warn");
      return;
    }
    if (guidanceSendingIdRef.current !== null) {
      // A previous send left the latch held (batch path, unmounted mid-send).
      // Clear it so one stuck row cannot silence every later click.
      const staleId = guidanceSendingIdRef.current;
      guidanceSendingIdRef.current = null;
      updateGuidanceSendingIdForDraft(targetDraftKey, null);
      if (staleId !== item.id) {
        showToast(t("composer.guidanceSendBusyRetry"), "warn");
      }
    }
    const durable = !item.id.startsWith("local-");
    if (running && item.structured) {
      showToast(t("composer.guidanceStructuredBusy"), "warn");
      return;
    }
    updateGuidanceSendingIdForDraft(targetDraftKey, item.id);
    try {
      if (durable && guidanceNeedsRetry(item.state)) {
        await app.RetryInboxItem(targetTabId || "", item.id);
        updatePendingGuidanceForDraft(targetDraftKey, (items) => markGuidanceQueued(items, item.id));
        setGuidanceRetryNonce((value) => value + 1);
        // Idle retries dispatch a new turn in the Controller. Busy retries are
        // requeued first, then admitted to the active turn below.
        if (!running || item.structured) return;
      }
      if (durable && !running) return await kickIdleGuidance(app.SetInboxPaused, targetTabId || "", () => setGuidanceRetryNonce((value) => value + 1));
      if (running && durable) {
        const receipt = await steerInboxItemForActiveTurn(app, targetTabId || "", item.id, turnId);
        if (receipt?.error) throw new Error(receipt.error);
        // Task 258: BOTH dispositions retire the row. The message is durable
        // now — an accepted steer is consumed by the agent, a rejected one is
        // a queued follow-up the Controller dispatches later — so the shelf
        // must not resurrect the row on the next snapshot refresh (that
        // flash-and-return is the reported "click does nothing" no-op).
        submittedGuidanceIdsRef.current.add(item.id);
        updatePendingGuidanceForDraft(targetDraftKey, (items) => items.filter((queued) => queued.id !== item.id));
        // The bubble carries the full body; the shelf preview is 120 chars.
        let bubbleText = item.text.trim();
        try {
          const env = await app.ReadInboxItem(targetTabId || "", item.id);
          bubbleText = (env.displayText || env.submitText || bubbleText).trim() || bubbleText;
        } catch { /* preview-only shelf text */ }
        // 任务998：队列行本身带 createdAt（快照入队时刻）——气泡沿用它，不退
        // 化为发送瞬间（同一 item 的两个面时间一致）。
        onQueueGuidanceBubble?.(bubbleText, item.id, item.createdAt);
        if (receipt?.disposition !== "steer_accepted") {
          // Rejected steers are follow-ups on disk now; let nonce consumers
          // re-read scope (the row stays suppressed by the submitted set).
          setGuidanceRetryNonce((value) => value + 1);
        }
        return;
      }
      if (durable) return;
      // Prefer durable inbox paths: load body by id only when needed.
      let displayText = item.text.trim();
      let submitText = item.submitText.trim();
      if (!submitText || submitText === displayText) {
        try {
          const env = await app.ReadInboxItem(targetTabId || "", item.id);
          displayText = (env.displayText || env.submitText || displayText).trim();
          submitText = (env.submitText || displayText).trim();
        } catch {
          // Fall back to preview-only shelf text.
        }
      }
      if (!displayText || !submitText) return;
      const attemptedSteer = running && onSteer !== undefined;
      const selfDispatched = selfDispatchedGuidanceByDraftRef.current[targetDraftKey] ?? [];
      selfDispatched.push(submitText);
      selfDispatchedGuidanceByDraftRef.current[targetDraftKey] = selfDispatched;
      if (attemptedSteer) {
        await onSteer(submitText, targetTabId);
        updatePendingGuidanceForDraft(targetDraftKey, (items) => items.filter((queued) => queued.id !== item.id));
      } else {
        await onSend(displayText, submitText, targetTabId, item.structured);
        updatePendingGuidanceForDraft(targetDraftKey, (items) => items.filter((queued) => queued.id !== item.id));
      }
      window.setTimeout(() => {
        takeSelfDispatchedGuidance(submitText, targetDraftKey);
      }, 5000);
    } catch (error) {
      showToast(formatInboxError(error, locale), "warn");
    } finally {
      const current = targetDraftKey === activeDraftKeyRef.current
        ? guidanceSendingIdRef.current
        : draftsBySessionRef.current[targetDraftKey]?.guidanceSendingId;
      if (current === item.id) updateGuidanceSendingIdForDraft(targetDraftKey, null);
    }
  };

  const dismissQueuedGuidance = async (item: PendingGuidance) => {
    const targetDraftKey = activeDraftKeyRef.current;
    const targetTabId = tabId || "";
    try {
      if (!item.id.startsWith("local-")) {
        await app.DeleteInboxItem(targetTabId, item.id);
      }
      updatePendingGuidanceForDraft(
        targetDraftKey,
        (items) => items.filter((queued) => queued.id !== item.id),
      );
    } catch (error) {
      if (isInboxItemMissing(error)) {
        updatePendingGuidanceForDraft(
          targetDraftKey,
          (items) => items.filter((queued) => queued.id !== item.id),
        );
        return;
      }
      showToast(formatInboxError(error, locale), "warn");
    }
  };

  // Task 221#6: multi-select batch send/dismiss. Sends run one at a time through
  // the same per-entry path as the single button (so needsRetry rows get retried
  // and structured rows are skipped on an active turn), then the selection exits.
  // Dismiss collects the durable deletions that landed before removing rows from
  // the shelf — a failed delete keeps its row visible instead of vanishing from
  // the UI while surviving on disk.
  const [guidanceSelectMode, setGuidanceSelectMode] = useState(false);
  const [guidanceSelectedIds, setGuidanceSelectedIds] = useState<string[]>([]);
  const toggleGuidanceSelectMode = () => {
    setGuidanceSelectMode((value) => !value);
    setGuidanceSelectedIds([]);
  };
  const toggleGuidanceSelect = (item: PendingGuidance) => {
    setGuidanceSelectedIds((ids) =>
      ids.includes(item.id) ? ids.filter((id) => id !== item.id) : [...ids, item.id]);
  };
  // Task 466: select-all sweep / clear (the shelf's tri-state checkbox). The
  // all-or-none decision reads the same selectable list the checkbox renders
  // from, so the box's checked state and this handler can never disagree:
  // fully selected (or indeterminate) → clear; otherwise → select every
  // selectable row, hidden ones included.
  const toggleGuidanceSelectAll = (selectable: PendingGuidance[]) => {
    setGuidanceSelectedIds((ids) => {
      const allSelected = selectable.length > 0 && selectable.every((item) => ids.includes(item.id));
      return allSelected ? [] : selectable.map((item) => item.id);
    });
  };
  const batchSendGuidance = async (batch: PendingGuidance[]) => {
    for (const item of batch) {
      await sendQueuedGuidance(item);
    }
    setGuidanceSelectedIds([]);
    setGuidanceSelectMode(false);
  };
  const batchDismissGuidance = async (batch: PendingGuidance[]) => {
    const targetDraftKey = activeDraftKeyRef.current;
    const targetTabId = tabId || "";
    const dismissed = new Set<string>();
    for (const item of batch) {
      try {
        if (!item.id.startsWith("local-")) {
          await app.DeleteInboxItem(targetTabId, item.id);
        }
        dismissed.add(item.id);
      } catch (error) {
        if (isInboxItemMissing(error)) {
          dismissed.add(item.id);
          continue;
        }
        showToast(formatInboxError(error, locale), "warn");
      }
    }
    if (dismissed.size > 0) {
      updatePendingGuidanceForDraft(
        targetDraftKey,
        (items) => items.filter((queued) => !dismissed.has(queued.id)),
      );
    }
    setGuidanceSelectedIds((ids) => {
      const kept = ids.filter((id) => !dismissed.has(id));
      return kept;
    });
  };

  // Task 181 reorder: MoveInboxItem persists the durable queue order (backend +
  // bridge already existed; this is the UI half). The shelf mirrors optimistically
  // only after the backend confirms, and a local (unsent) row never moves — it has
  // no queue position to persist against.
  const moveGuidance = async (item: PendingGuidance, toIndex: number) => {
    const targetDraftKey = activeDraftKeyRef.current;
    const targetTabId = tabId || "";
    const queue = pendingGuidanceRef.current;
    const from = queue.findIndex((queued) => queued.id === item.id);
    if (from < 0 || toIndex < 0 || toIndex >= queue.length || toIndex === from) return;
    if (item.id.startsWith("local-")) return;
    try {
      await app.MoveInboxItem(targetTabId, item.id, toIndex);
      updatePendingGuidanceForDraft(targetDraftKey, (items) => {
        const next = [...items];
        const [moved] = next.splice(from, 1);
        next.splice(toIndex, 0, moved);
        return next;
      });
    } catch (error) {
      showToast(formatInboxError(error, locale), "warn");
    }
  };

  // Task 221#6: mailbox unread badge. Read-only probe refreshed alongside the
  // guidance queue; the seen cursor is never advanced by asking.
  const [guidanceUnread, setGuidanceUnread] = useState(0);
  useEffect(() => {
    let cancelled = false;
    const targetTabId = tabId || "";
    // The badge is a read-only probe: an app binding without the method (task
    // 221#6 landed after this harness's stub surface; also serve/remote shells)
    // must read as "no unread" instead of throwing inside the mount effect.
    if (!targetTabId || typeof app.UnreadMailCount !== "function") {
      setGuidanceUnread(0);
      return () => { cancelled = true; };
    }
    void app.UnreadMailCount(targetTabId)
      .then((count) => { if (!cancelled) setGuidanceUnread(count); })
      .catch(() => { if (!cancelled) setGuidanceUnread(0); });
    return () => { cancelled = true; };
  }, [tabId, guidanceRetryNonce]);

  // Task 153: merge this entry with the one right after it. The merged body is
  // written to the FIRST entry's durable row (it keeps its id and queue
  // position); the second row is deleted — but its text survives verbatim in
  // the merged body, so nothing is lost. Local (unsent) rows only change the
  // shelf state. This never triggers a send: the merged row waits for the user.
  const mergeQueuedGuidance = async (item: PendingGuidance) => {
    const targetDraftKey = activeDraftKeyRef.current;
    const targetTabId = tabId || "";
    const queue = pendingGuidanceRef.current;
    const index = queue.findIndex((queued) => queued.id === item.id);
    const next = index >= 0 ? queue[index + 1] : undefined;
    if (!next) return;
    try {
      // tl2413（批 B）R4/A28：读全失败 → 不更新、不删除、不重排（用预览合并
      // 会把截断稿写回完整原件）。
      const currentBody = item.id.startsWith("local-")
        ? (item.submitText.trim() || item.text.trim())
        : await readGuidanceBodyFull(item);
      const nextBody = next.id.startsWith("local-")
        ? (next.submitText.trim() || next.text.trim())
        : await readGuidanceBodyFull(next);
      if (currentBody === null || nextBody === null) {
        showToast(t("composer.guidanceReadFailed"), "warn");
        return;
      }
      // tl2409（R15）：含 {N} 编号引用的项不手工合并——合并产物会出现两个
      // 同号定义。（自动合并路径由 mergeGuidanceWithNext 的守卫统一覆盖。）
      if (guidanceTextHasNumberedReference(currentBody) || guidanceTextHasNumberedReference(nextBody)) {
        showToast(t("composer.referenceMergeBlocked"), "warn");
        return;
      }
      const merged = mergeGuidanceTexts(currentBody, nextBody);
      if (!item.id.startsWith("local-")) {
        await app.UpdateInboxItem(targetTabId, item.id, merged, merged);
      }
      if (!next.id.startsWith("local-")) {
        await app.DeleteInboxItem(targetTabId, next.id);
      }
      updatePendingGuidanceForDraft(targetDraftKey, (queued) => mergeGuidanceWithNext(queued, item.id));
    } catch (error) {
      if (isInboxItemMissing(error)) {
        // A row vanished mid-merge (picked up by another surface): refresh the
        // shelf from the backend on the next nonce bump and let the user retry.
        setGuidanceRetryNonce((value) => value + 1);
        return;
      }
      showToast(formatInboxError(error, locale), "warn");
    }
  };

  // Task 181: a queued guidance body is multi-line (cross-session replies carry a
  // header plus prose), and the shelf's one-line input could only ever show a
  // truncated preview of it. The pencil now loads the entry into the main
  // composer — a textarea built for multi-line editing — while the draft that was
  // already there is stashed, so the two bodies never overwrite each other.
  const [guidanceCompose, setGuidanceCompose] = useState<{ id: string; tabId: string } | null>(null);
  const guidanceComposeStashRef = useRef<ComposerDraft | null>(null);

  // tl2413（批 B）R4/A28：读全双态。ReadInboxItem 失败 = 读全失败 → 返回
  // null；调用方允许看预览，但**不得用预览覆盖原件**（更新 / 删除 / 重排全停）。
  const readGuidanceBodyFull = async (item: PendingGuidance): Promise<string | null> => {
    const preview = item.submitText.trim() || item.text.trim();
    if (item.id.startsWith("local-")) return preview;
    try {
      const env = await app.ReadInboxItem(tabId || "", item.id);
      return (env.submitText || env.displayText || preview).trim() || preview;
    } catch {
      return null;
    }
  };

  // 纯预览读（只读不写）：读全失败回退预览文本——预览展示的诚实回退
  // （A28「允许看预览」），任何改写路径不得使用本函数。
  const readGuidancePreview = async (item: PendingGuidance): Promise<string> => {
    const full = await readGuidanceBodyFull(item);
    return full ?? (item.submitText.trim() || item.text.trim());
  };

  const beginGuidanceCompose = async (item: PendingGuidance) => {
    if (guidanceCompose) return;
    const body = await readGuidanceBodyFull(item);
    if (body === null) {
      // 读全失败：预览可以看（队列预览语义），但带着预览进编辑器、保存时就会
      // 用截断稿覆盖完整原件（A28 的「不允许用预览覆盖」）。直接拒绝打开编辑。
      showToast(t("composer.guidanceReadFailed"), "warn");
      return;
    }
    const stash = snapshotComposerDraft();
    guidanceComposeStashRef.current = stash;
    restoreComposerDraft({ ...stash, text: body });
    setGuidanceCompose({ id: item.id, tabId: tabId || "" });
  };

  const cancelGuidanceCompose = () => {
    const stash = guidanceComposeStashRef.current;
    guidanceComposeStashRef.current = null;
    setGuidanceCompose(null);
    if (stash) restoreComposerDraft(stash);
  };

  const saveGuidanceCompose = async () => {
    const target = guidanceCompose;
    if (!target) return;
    const body = textRef.current.trim();
    if (!body) {
      showToast(t("composer.guidanceEditEmptyBody"), "warn");
      return;
    }
    const targetDraftKey = activeDraftKeyRef.current;
    const item = pendingGuidanceRef.current.find((queued) => queued.id === target.id);
    const localItem = target.id.startsWith("local-");
    if (!localItem && (guidanceIsInFlight(item?.state) || guidanceIsDelivering(item?.state))) {
      // The entry left the queue while it was being edited. Appending to the tail
      // leaves the delivery already in motion alone and still lands the edit.
      const requeue = window.confirm(`${t("composer.guidanceRequeueTitle")}\n\n${t("composer.guidanceRequeueMessage")}`);
      if (!requeue) return;
      try {
        await app.EnqueueInboxFollowup(target.tabId, body, body, `guidance-requeue-${target.id}-${Date.now()}`);
        setGuidanceRetryNonce((value) => value + 1);
      } catch (error) {
        showToast(formatInboxError(error, locale), "warn");
        return;
      }
      cancelGuidanceCompose();
      return;
    }
    if (!localItem) {
      try {
        await app.UpdateInboxItem(target.tabId, target.id, body, body);
        updatePendingGuidanceForDraft(targetDraftKey, (items) =>
          items.map((queued) => queued.id === target.id ? { ...queued, text: body, submitText: body } : queued),
        );
        if (item && guidanceNeedsRetry(item.state)) {
          await app.RetryInboxItem(target.tabId, target.id);
          updatePendingGuidanceForDraft(targetDraftKey, (items) => markGuidanceQueued(items, target.id));
          setGuidanceRetryNonce((value) => value + 1);
        }
      } catch (error) {
        showToast(formatInboxError(error, locale), "warn");
        return;
      }
    }
    cancelGuidanceCompose();
  };

  const readFileAsDataURL = (file: File) =>
    new Promise<string>((resolve, reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(String(reader.result));
      reader.onerror = () => reject(reader.error);
      reader.readAsDataURL(file);
    });

  const attachImageFiles = async (files: File[], sourceDraftKey: string) => {
    if (!attachmentInputEnabled) return;
    const images = files.filter((f) => f.type.startsWith("image/"));
    if (images.length === 0) return;
    for (const file of images) {
      // tl2277：File 对象入口在 base64 编码前预检（与 audio/video 同构）——
      // 超 50MiB 直接拒收并给诚实提示，不落盘不进草稿。
      if (file.size > IMAGE_ATTACHMENT_MAX_BYTES) {
        showToast(t("composer.imageTooLarge"), "warn");
        continue;
      }
      updatePendingPasteForDraft(sourceDraftKey, 1);
      try {
        const key = await fileDedupKey(file);
        if (attachmentSeenInDraft(sourceDraftKey, key)) continue;
        const dataUrl = await readFileAsDataURL(file);
        const path = await savePastedImageRouted(dataUrl);
        const previewUrl = await attachmentPreviewRouted(path);
        addAttachmentToDraft(sourceDraftKey, { path, previewUrl, displayName: file.name }, key);
      } catch (error) {
        console.warn("[composer] failed to attach pasted image", error);
        // tl2277：后端闸兜底拒收（预检与后端闸之间的窗口）按错误文本分类，
        // 给出与预检一致的诚实提示而非笼统「图片粘贴失败」。
        if (isImageTooLargeError(error)) showToast(t("composer.imageTooLarge"), "warn");
        else showToast(t("composer.attachImageFailed"), "warn");
        // non-fatal: a failed image attach must not block normal text input
      } finally {
        updatePendingPasteForDraft(sourceDraftKey, -1);
      }
    }
  };

  // 任务 1008：音频粘贴/拖拽走专用保存链（SavePastedAudio，五格式 + 50MB），
  // 大于 4MiB 给 999 口径的软提醒（不阻断）。
  const attachAudioFiles = async (files: File[], sourceDraftKey: string) => {
    if (!attachmentInputEnabled) return;
    // tl1441 ③：音频不在群聊六件能力清单内，且会话保存链锚活动工作区——
    // 群聊态直接跳过（无文案=无不可兑现承诺）。
    if (channelMode) return;
    const audios = files.filter(isAudioFile);
    if (audios.length === 0) return;
    // tl1803：门控关（audioInputEnabled=false）时本函数此前在 attachFiles
    // 调用点被整个跳过，attachOtherFiles 的过滤器又明确排除音频——音频四路
    // 全不收、零提示静默丢弃（tl1767r3 报告申报的同类）。此处补 toast 如实
    // 提示。channelMode 静默跳过是 tl1441 ③ 有意设计（群聊六件能力清单无
    // 音频，提示去开 audio 不可兑现），保持不变。>50MB 文件同走本提示而非
    // audioTooLarge：门控关时文件不会被添加，尺寸检查无意义，「超 50MB 上
    // 限」会误导用户以为瘦身即可用（实际模型根本收不了音频）。
    if (!audioInputEnabled) {
      showToast(t("composer.audioInputDisabledHint"), "warn");
      return;
    }
    for (const file of audios) {
      updatePendingPasteForDraft(sourceDraftKey, 1);
      try {
        if (file.size > AUDIO_ATTACHMENT_MAX_BYTES) {
          showToast(t("composer.audioTooLarge"), "warn");
          continue;
        }
        const key = await fileDedupKey(file);
        if (attachmentSeenInDraft(sourceDraftKey, key)) continue;
        const dataUrl = await readFileAsDataURL(file);
        const path = tabId
          ? await app.SavePastedAudioForTab(tabId, file.name, dataUrl)
          : await app.SavePastedAudio(file.name, dataUrl);
        addAttachmentToDraft(sourceDraftKey, { path, displayName: file.name }, key);
        if (file.size > AUDIO_SOFT_REMIND_BYTES) showToast(t("composer.audioLargeHint"), "warn");
      } catch (error) {
        console.warn("[composer] failed to attach audio file", error);
        showToast(t("composer.attachAudioFailed"), "warn");
        // non-fatal: a failed audio attach must not block normal text input
      } finally {
        updatePendingPasteForDraft(sourceDraftKey, -1);
      }
    }
  };

  // tl1767：视频粘贴/拖拽走专用保存链（SavePastedVideo，五格式 + 50MB），
  // 与音频同构；>4MiB 给软提醒（不阻断）。视频渠道无独立能力时也能附——
  // 后端注记与 fail-closed 投影保证请求不失败。
  const attachVideoFiles = async (files: File[], sourceDraftKey: string) => {
    if (!attachmentInputEnabled) return;
    if (channelMode) return;
    const videos = files.filter(isVideoFile);
    if (videos.length === 0) return;
    // tl1767r3：门控关（videoInputEnabled=false）时本函数此前在 attachFiles
    // 调用点被整个跳过，attachOtherFiles 的过滤器又明确排除视频——视频四路
    // 全不收、零提示静默丢弃（用户真机包113 现象：46MB mp4 添加无反应）。
    // 此处补 toast 如实提示。channelMode 静默跳过是 tl1441 ③ 有意设计（群聊
    // 六件能力清单无视频，提示去开 video 不可兑现），保持不变。>50MB 文件
    // 同走本提示而非 videoTooLarge：门控关时文件不会被添加，尺寸检查无意义，
    // 「超 50MB 上限」会误导用户以为瘦身即可用（实际模型根本收不了视频）。
    if (!videoInputEnabled) {
      showToast(t("composer.videoInputDisabledHint"), "warn");
      return;
    }
    for (const file of videos) {
      updatePendingPasteForDraft(sourceDraftKey, 1);
      try {
        if (file.size > VIDEO_ATTACHMENT_MAX_BYTES) {
          showToast(t("composer.videoTooLarge"), "warn");
          continue;
        }
        const key = await fileDedupKey(file);
        if (attachmentSeenInDraft(sourceDraftKey, key)) continue;
        const dataUrl = await readFileAsDataURL(file);
        const path = tabId
          ? await app.SavePastedVideoForTab(tabId, file.name, dataUrl)
          : await app.SavePastedVideo(file.name, dataUrl);
        addAttachmentToDraft(sourceDraftKey, { path, displayName: file.name }, key);
        if (file.size > VIDEO_SOFT_REMIND_BYTES) showToast(t("composer.videoLargeHint"), "warn");
      } catch (error) {
        console.warn("[composer] failed to attach video file", error);
        showToast(t("composer.attachVideoFailed"), "warn");
        // non-fatal: a failed video attach must not block normal text input
      } finally {
        updatePendingPasteForDraft(sourceDraftKey, -1);
      }
    }
  };

  // Non-image pastes (PDFs, docs): the clipboard hands us bytes, not a path, so
  // the kernel stores them and we reference the saved path — attached, not ignored.
  const attachOtherFiles = async (files: File[], sourceDraftKey: string) => {
    if (!attachmentInputEnabled) return;
    // tl1441 ③：普通文件同音频口径——不在群聊六件清单内，群聊态跳过。
    if (channelMode) return;
    const others = files.filter((f) => !f.type.startsWith("image/") && !isAudioFile(f) && !isVideoFile(f));
    if (others.length === 0) return;
    for (const file of others) {
      updatePendingPasteForDraft(sourceDraftKey, 1);
      try {
        const key = await fileDedupKey(file);
        if (attachmentSeenInDraft(sourceDraftKey, key)) continue;
        const dataUrl = await readFileAsDataURL(file);
        const path = tabId
          ? await app.SavePastedFileForTab(tabId, file.name, dataUrl)
          : await app.SavePastedFile(file.name, dataUrl);
        addAttachmentToDraft(sourceDraftKey, { path, displayName: file.name }, key);
      } catch {
        console.warn("[composer] failed to attach pasted file");
        showToast(t("composer.attachFileFailed"), "warn");
        // non-fatal: a failed attach must not block normal text input
      } finally {
        updatePendingPasteForDraft(sourceDraftKey, -1);
      }
    }
  };

  const attachFiles = (files: File[]) => {
    if (!attachmentInputEnabled) return;
    const sourceDraftKey = activeDraftKeyRef.current;
    void attachImageFiles(files, sourceDraftKey);
    // tl1803：audio 无条件进本路，门控判定在 attachAudioFiles 内——门控关
    // 时出「未开启音频输入」提示而非静默；门控开时行为与旧守卫逐字节一致。
    void attachAudioFiles(files, sourceDraftKey);
    // tl1767r3：video 无条件进本路，门控判定在 attachVideoFiles 内——门控关
    // 时出「未开启视频输入」提示而非静默；门控开时行为与旧守卫逐字节一致。
    void attachVideoFiles(files, sourceDraftKey);
    void attachOtherFiles(files, sourceDraftKey);
  };

  const attachNativeClipboardImage = async (notifyOnError: boolean, sourceDraftKey: string) => {
    if (!attachmentInputEnabled) return;
    updatePendingPasteForDraft(sourceDraftKey, 1);
    try {
      // tl1465 D：channelMode 走群聊附件目录（全局工作区锚点）——此前原生
      // 剪贴板回退分支锚活动会话工作区，chip 有预览但群消息引用了群外文件，
      // 接收方永远读不到。
      const path = channelMode
        ? await app.SaveChannelClipboardImage()
        : tabId
          ? await app.SaveClipboardImageForTab(tabId)
          : await app.SaveClipboardImage();
      const previewUrl = await attachmentPreviewRouted(path);
      const key = { hash: await dataURLHash(previewUrl), source: `native-clipboard:${path}` };
      if (attachmentSeenInDraft(sourceDraftKey, key)) return;
      addAttachmentToDraft(sourceDraftKey, { path, previewUrl }, key);
    } catch (error) {
      console.warn("[composer] failed to read native clipboard image", error);
      // tl2277：原生剪贴板图片没有 File.size 预检，后端闸拒收（如 50MiB+ 巨图）
      // 按错误文本分类，给出诚实提示而非笼统「未能读取剪贴簿图片」。
      if (notifyOnError) {
        if (isImageTooLargeError(error)) showToast(t("composer.imageTooLarge"), "warn");
        else showToast(t("composer.pasteImageFailed"), "warn");
      }
    } finally {
      updatePendingPasteForDraft(sourceDraftKey, -1);
    }
  };

  // OS file drops arrive as absolute paths through the native bridge (the webview
  // withholds them from the HTML drop event); the kernel resolves each into a
  // workspace @reference or a stored attachment.
  const attachDroppedPaths = async (paths: string[], sourceDraftKey = activeDraftKeyRef.current) => {
    setDragOver(false);
    if (!attachmentInputEnabled) return;
    for (const path of paths) {
      updatePendingPasteForDraft(sourceDraftKey, 1);
      try {
        const key = { hash: "", source: `path:${path}` };
        if (attachmentSeenInDraft(sourceDraftKey, key)) continue;
        const item = tabId
          ? await app.AttachDroppedForTab(tabId, path)
          : await app.AttachDropped(path);
        if (item.kind === "workspace") {
          addWorkspaceReferenceToDraft(sourceDraftKey, { path: item.path, isDir: item.isDir, displayPath: item.displayPath });
        } else {
          addAttachmentToDraft(sourceDraftKey, { path: item.path, previewUrl: item.previewUrl, displayName: baseName(path) }, key);
        }
      } catch (error) {
        console.warn("[composer] failed to attach dropped file", error);
        // tl2277：OS 路径拖拽的图片被闸拒收（AttachDropped 不再静默降级）时
        // 按错误文本分类，给出诚实提示而非笼统「拖放文件附加失败」。
        if (isImageTooLargeError(error)) showToast(t("composer.imageTooLarge"), "warn");
        else showToast(t("composer.attachDropFailed"), "warn");
        // non-fatal: a failed drop attach must not block normal text input
      } finally {
        updatePendingPasteForDraft(sourceDraftKey, -1);
      }
    }
  };

  useEffect(() => {
    if (!attachmentInputEnabled) return;
    return onFilesDropped((paths) => void attachDroppedPaths(paths, activeDraftKeyRef.current));
  }, [attachmentInputEnabled]);

  const onPaste = (e: ClipboardEvent<HTMLTextAreaElement | HTMLDivElement>) => {
    clearNativeClipboardPasteTimer();
    const files = clipboardFiles(e.clipboardData);
    if (files.length > 0) {
      e.preventDefault();
      if (attachmentInputEnabled) attachFiles(files);
      return;
    }

    const pasted = e.clipboardData.getData("text");
    const hasImageHint = clipboardHasImageHint(e.clipboardData);
    if (hasImageHint || pasted === "") {
      e.preventDefault();
      if (attachmentInputEnabled) void attachNativeClipboardImage(hasImageHint, activeDraftKeyRef.current);
      return;
    }

    // Always prevent the browser default paste so React's controlled-input
    // reconciliation cannot race with the native DOM update and lose the
    // pasted content (WebView2 / Windows). We insert the text manually below.
    e.preventDefault();
    const selection = getComposerSelection();
    const start = selection.start;
    const end = selection.end;
    const sourceDraftKey = activeDraftKeyRef.current;
    const beforeEdit = composerEditSnapshot(sourceDraftKey, selection);

    // Normalize CRLF from Windows clipboard so caret offsets match the
    // textarea's normalized value. The raw text (with CRLF) is preserved
    // in the PastedBlock for long pastes so block content is lossless.
    const normalizedPasted = pasted.replace(/\r\n/g, "\n");
    let caret: number;

    if (shouldFoldPaste(pasted)) {
      // Long paste: fold into a collapsible block so the composer stays compact.
      const id = nextPasteId.current++;
      const lines = lineCount(pasted);
      const label = t("composer.pastedLabel", { id, lines });
      const block: PastedBlock = { label, text: pasted }; // keep raw text (CRLF preserved)
      const next = replaceInvocationTextRange(
        textRef.current,
        invocationsRef.current,
        start,
        end,
        label,
        selection.afterInvocationId,
      );
      pastedBlocksRef.current = [...pastedBlocksRef.current, block];
      setPastedBlocks((prev) => [...prev, block]);
      textRef.current = next.text;
      invocationsRef.current = next.invocations;
      setText(next.text);
      setInvocations(next.invocations);
      caret = start + label.length;
      setComposerSelection(caret);
    } else {
      // The paste event is intentionally prevented above, so the browser
      // cannot add this edit to its native undo history. Record the complete
      // programmatic edit below while leaving ordinary typing in the native
      // history.
      resetPromptHistoryNavigation();
      const next = replaceInvocationTextRange(
        textRef.current,
        invocationsRef.current,
        start,
        end,
        normalizedPasted,
        selection.afterInvocationId,
      );
      textRef.current = next.text;
      invocationsRef.current = next.invocations;
      setText(next.text);
      setInvocations(next.invocations);
      caret = start + normalizedPasted.length;
      setComposerSelection(caret);
    }
    recordComposerEdit(
      sourceDraftKey,
      beforeEdit,
      composerEditSnapshot(sourceDraftKey, { start: caret, end: caret }),
    );
  };

  const getInputSelection = () => {
    const selection = getComposerSelection();
    const start = selection.start;
    const end = selection.end;
    const from = Math.min(start, end);
    const to = Math.max(start, end);
    return {
      from,
      to,
      selected: textRef.current.slice(from, to),
      afterInvocationId: start === end ? selection.afterInvocationId : undefined,
    };
  };

  const focusInputRange = (start: number, end = start, afterInvocationId?: string) => {
    setComposerSelection(start, end, afterInvocationId);
  };

  const replaceInputRange = (
    value: string,
    start: number,
    end: number,
    targetDraftKey = activeDraftKeyRef.current,
    afterInvocationId?: string,
  ) => {
    if (targetDraftKey === activeDraftKeyRef.current) {
      const current = textRef.current;
      const next = replaceInvocationTextRange(
        current,
        invocationsRef.current,
        start,
        end,
        value,
        afterInvocationId,
      );
      textRef.current = next.text;
      invocationsRef.current = next.invocations;
      setText(next.text);
      setInvocations(next.invocations);
      focusInputRange(start + value.length);
      return;
    }
    const draft = cloneComposerDraft(draftsBySessionRef.current[targetDraftKey] ?? emptyComposerDraft());
    const next = replaceInvocationTextRange(
      draft.text,
      draft.invocations,
      start,
      end,
      value,
      afterInvocationId,
    );
    draft.text = next.text;
    draft.invocations = next.invocations;
    draftsBySessionRef.current[targetDraftKey] = draft;
  };

  const insertPastedText = (
    pasted: string,
    start: number,
    end: number,
    targetDraftKey = activeDraftKeyRef.current,
    afterInvocationId?: string,
  ) => {
    const normalizedPasted = pasted.replace(/\r\n/g, "\n");
    const beforeEdit = composerEditSnapshot(targetDraftKey, { start, end, afterInvocationId });
    let caret: number;
    if (targetDraftKey !== activeDraftKeyRef.current) {
      const draft = cloneComposerDraft(draftsBySessionRef.current[targetDraftKey] ?? emptyComposerDraft());
      let inserted: string;
      if (shouldFoldPaste(pasted)) {
        const id = draft.nextPasteId++;
        const lines = lineCount(pasted);
        const label = t("composer.pastedLabel", { id, lines });
        draft.pastedBlocks = [...draft.pastedBlocks, { label, text: pasted }];
        inserted = label;
        caret = start + label.length;
      } else {
        draft.historyIndex = -1;
        inserted = normalizedPasted;
        caret = start + normalizedPasted.length;
      }
      const next = replaceInvocationTextRange(
        draft.text,
        draft.invocations,
        start,
        end,
        inserted,
        afterInvocationId,
      );
      draft.text = next.text;
      draft.invocations = next.invocations;
      draftsBySessionRef.current[targetDraftKey] = draft;
      recordComposerEdit(targetDraftKey, beforeEdit, composerEditSnapshot(targetDraftKey, { start: caret, end: caret }));
      return;
    }

    if (shouldFoldPaste(pasted)) {
      const id = nextPasteId.current++;
      const lines = lineCount(pasted);
      const label = t("composer.pastedLabel", { id, lines });
      const block: PastedBlock = { label, text: pasted };
      const next = replaceInvocationTextRange(
        textRef.current,
        invocationsRef.current,
        start,
        end,
        label,
        afterInvocationId,
      );
      pastedBlocksRef.current = [...pastedBlocksRef.current, block];
      setPastedBlocks((prev) => [...prev, block]);
      textRef.current = next.text;
      invocationsRef.current = next.invocations;
      setText(next.text);
      setInvocations(next.invocations);
      caret = start + label.length;
      focusInputRange(caret);
    } else {
      resetPromptHistoryNavigation();
      const next = replaceInvocationTextRange(
        textRef.current,
        invocationsRef.current,
        start,
        end,
        normalizedPasted,
        afterInvocationId,
      );
      textRef.current = next.text;
      invocationsRef.current = next.invocations;
      setText(next.text);
      setInvocations(next.invocations);
      caret = start + normalizedPasted.length;
      focusInputRange(caret);
    }
    recordComposerEdit(targetDraftKey, beforeEdit, composerEditSnapshot(targetDraftKey, { start: caret, end: caret }));
  };

  const copyComposerSelection = async (cut = false) => {
    const selection = getInputSelection();
    const sourceDraftKey = activeDraftKeyRef.current;
    setInputMenuPoint(null);
    if (!selection.selected) {
      focusInputRange(selection.from, selection.to, selection.afterInvocationId);
      return;
    }
    try {
      await navigator.clipboard.writeText(selection.selected);
    } catch {
      // Fall back to Wails desktop runtime, then execCommand
      try {
        if (typeof window !== "undefined" && (await window.runtime?.ClipboardSetText?.(selection.selected))) {
          /* ok */
        } else if (!fallbackCopyText(selection.selected)) {
          // Every clipboard path failed. Cutting now would delete text that
          // never reached the clipboard, so keep the draft intact.
          if (sourceDraftKey === activeDraftKeyRef.current) {
            focusInputRange(selection.from, selection.to, selection.afterInvocationId);
          }
          return;
        }
      } catch {
        if (sourceDraftKey === activeDraftKeyRef.current) {
          focusInputRange(selection.from, selection.to, selection.afterInvocationId);
        }
        return;
      }
    }
    if (cut) {
      const beforeEdit = composerEditSnapshot(sourceDraftKey, { start: selection.from, end: selection.to });
      if (sourceDraftKey === activeDraftKeyRef.current) resetPromptHistoryNavigation();
      replaceInputRange("", selection.from, selection.to, sourceDraftKey);
      recordComposerEdit(
        sourceDraftKey,
        beforeEdit,
        composerEditSnapshot(sourceDraftKey, { start: selection.from, end: selection.from }),
      );
    } else if (sourceDraftKey === activeDraftKeyRef.current) {
      focusInputRange(selection.from, selection.to, selection.afterInvocationId);
    }
  };

  const pasteIntoComposer = async () => {
    const selection = getInputSelection();
    const sourceDraftKey = activeDraftKeyRef.current;
    setInputMenuPoint(null);

    // Try reading clipboard items for image detection (no event in menu path)
    try {
      const items = await navigator.clipboard.read();
      if (attachmentInputEnabled && items.some((item) => item.types.some((t) => t.startsWith("image/")))) {
        void attachNativeClipboardImage(true, sourceDraftKey);
        return;
      }
    } catch {
      /* clipboard.read() not supported or permission denied; fall through */
    }

    if (!navigator.clipboard?.readText) {
      if (sourceDraftKey === activeDraftKeyRef.current) {
        focusInputRange(selection.from, selection.to, selection.afterInvocationId);
      }
      return;
    }
    try {
      const pasted = await navigator.clipboard.readText();
      if (pasted === "") {
        // Match the keyboard paste handler: an empty text read means "nothing
        // to insert" (empty clipboard, files, or unsupported types) — never
        // replace the current selection with nothing. An image may still be
        // attachable through the native clipboard path.
        if (sourceDraftKey === activeDraftKeyRef.current) {
          focusInputRange(selection.from, selection.to, selection.afterInvocationId);
        }
        if (attachmentInputEnabled) void attachNativeClipboardImage(false, sourceDraftKey);
        return;
      }
      insertPastedText(
        pasted,
        selection.from,
        selection.to,
        sourceDraftKey,
        selection.afterInvocationId,
      );
    } catch {
      if (sourceDraftKey === activeDraftKeyRef.current) {
        focusInputRange(selection.from, selection.to, selection.afterInvocationId);
      }
    }
  };

  const selectAllComposerText = () => {
    setInputMenuPoint(null);
    focusInputRange(0, text.length);
  };

  const openInputMenu = (event: ReactMouseEvent<HTMLElement>) => {
    event.preventDefault();
    event.stopPropagation();
    rememberCaret();
    setInputMenuPoint(contextMenuPointFromEvent(event));
  };

  // tl2029: stable onClose identity. An inline arrow here rebuilt per render,
  // which re-fired ContextMenu's [open, onClose] passive effect on every host
  // re-render and fed the #185 nested-update storm (see ContextMenu.tsx tl2029
  // note); setInputMenuPoint is a stable setter so the closure is effect-free.
  const closeInputMenu = useCallback(() => setInputMenuPoint(null), []);

  const hasWorkspaceReferenceDrag = (dataTransfer: DataTransfer): boolean =>
    Array.from(dataTransfer.types).includes(WORKSPACE_REF_DRAG_TYPE);

  // ── tl2409 批 A：对象引用拖入（R3/R4/R5/R7）───────────────────────────────

  // referenceEntryKey：条目卡片 React key 与移除三选一的命中键（编号优先，
  // 旧式无号指针回退 contactId——tl2173 形态）。
  const referenceEntryKey = (pointer: SessionPointer): string =>
    Number.isInteger(pointer.slot) && (pointer.slot ?? 0) > 0 ? `slot:${pointer.slot}` : `contact:${pointer.contactId}`;

  // nextReferenceSlot（R4 编号规则）：当前最大编号 + 1——删除留空洞，新条
  // 目永不重排既有编号。
  const nextReferenceSlot = (pointers: SessionPointer[]): number =>
    pointers.reduce(
      (max, pointer) => Math.max(max, Number.isInteger(pointer.slot) && (pointer.slot ?? 0) > 0 ? (pointer.slot as number) : 0),
      0,
    ) + 1;

  // findReusableReferenceEntry（R4 去重复用）：会话按可靠主题 ID（拖入载荷
  // 必带）、其他对象按类型 + 稳定 ID；命中即沿用已有编号，不新增条目。
  const findReusableReferenceEntry = (pointers: SessionPointer[], payload: ObjectRefDragPayload): SessionPointer | null => {
    for (const pointer of pointers) {
      if (referenceEntryKindOf(pointer) !== payload.kind) continue;
      if (payload.kind === "session") {
        if ((pointer.topicId ?? "").trim() !== "" && (pointer.topicId ?? "").trim() === (payload.topicId ?? "").trim()) return pointer;
        continue;
      }
      if ((pointer.refId ?? pointer.groupId ?? "") === payload.id) return pointer;
    }
    return null;
  };

  // applyContactLookup：异步 contact_id 回填（R4/A23）。守卫=同草稿 + 编号
  // + 对象（topicId）三要素同时匹配、且该条目仍无联系人——「删除并复用
  // 最高号」「切标签」之后迟到的旧回调不得串写（不能只看编号）。
  const applyContactLookup = (
    targetDraftKey: string,
    topicId: string,
    slot: number,
    hit: { contactId: string; title: string; open?: boolean } | null,
    failed: boolean,
  ) => {
    const update = (pointers: SessionPointer[]): SessionPointer[] =>
      pointers.map((pointer) => {
        if (referenceEntryKindOf(pointer) !== "session") return pointer;
        if (pointer.slot !== slot || (pointer.topicId ?? "").trim() !== topicId) return pointer;
        if ((pointer.contactId ?? "").trim() !== "") return pointer;
        if (hit) {
          return {
            ...pointer,
            contactId: hit.contactId,
            ...(hit.title ? { title: sanitizeEntryTitle(hit.title) || pointer.title } : {}),
            ...(hit.open !== undefined ? { open: hit.open } : {}),
            contactState: undefined,
          };
        }
        // 未命中保持 missing；查询失败如实降级 unverified（R4）。
        return { ...pointer, contactState: failed ? "unverified" : pointer.contactState };
      });
    if (targetDraftKey === activeDraftKeyRef.current) {
      const next = update(sessionPointersRef.current);
      sessionPointersRef.current = next;
      setSessionPointers(next);
      return;
    }
    const draft = cloneComposerDraft(draftsBySessionRef.current[targetDraftKey] ?? emptyComposerDraft());
    draft.sessionPointers = update(draft.sessionPointers);
    draftsBySessionRef.current[targetDraftKey] = draft;
  };

  // scheduleContactLookup：drop 时按 topicId 查通讯录——复用 @ sessions:
  // 子面板的同一数据源（ListAddressableSessions），不另造映射（R4）。
  const scheduleContactLookup = (targetDraftKey: string, topicId: string, slot: number) => {
    void (async () => {
      try {
        const rows = await app.ListAddressableSessions();
        const list = asArray<{ contactId?: string; title?: string; topicId?: string; open?: boolean }>(rows);
        const row = list.find((candidate) =>
          (candidate?.topicId ?? "") === topicId
          && typeof candidate?.contactId === "string"
          && candidate.contactId.trim() !== "");
        applyContactLookup(
          targetDraftKey,
          topicId,
          slot,
          row ? { contactId: (row.contactId as string).trim(), title: (row.title ?? "").trim(), open: row.open } : null,
          false,
        );
      } catch {
        applyContactLookup(targetDraftKey, topicId, slot, null, true);
      }
    })();
  };

  // acceptObjectRefDrag：拖入 → 注册条目（或命中复用）→ 光标处行内插入
  // {N}，一次 recordComposerEdit 覆盖文字 + 条目 + 编号（R5 撤销语义）。
  // 引用注册是纯前端动作：不读盘、不成附件、不受 attachmentInputEnabled
  // 限制（R3）。
  const acceptObjectRefDrag = (payload: ObjectRefDragPayload) => {
    const targetDraftKey = activeDraftKeyRef.current;
    const beforeEdit = composerEditSnapshot(targetDraftKey);
    const hasCaretRecord = caretEverTouchedRef.current;
    const selection = getComposerSelection();
    const current = textRef.current;
    const start = hasCaretRecord ? Math.max(0, Math.min(selection.start, current.length)) : current.length;
    const end = hasCaretRecord ? Math.max(start, Math.min(selection.end, current.length)) : current.length;

    let slot: number;
    const existing = findReusableReferenceEntry(sessionPointersRef.current, payload);
    if (existing && Number.isInteger(existing.slot) && (existing.slot ?? 0) > 0) {
      // 复用插入：条目不动，只插本次文字——撤销=只撤文字。
      slot = existing.slot as number;
    } else {
      slot = nextReferenceSlot(sessionPointersRef.current);
      // R7 尾条：删最高号后再复用该号（正文残留 {N}）→ 复用前提示可能改指。
      if (countPlaceholderHits(current, slot) > 0) {
        showToast(t("composer.referenceSlotReuseWarning"), "warn");
      }
      const entryTitle = sanitizeEntryTitle(payload.title) || payload.title;
      const entry: SessionPointer = { contactId: "", title: entryTitle, kind: payload.kind, slot };
      if (payload.kind === "session") {
        entry.topicId = payload.topicId;
        entry.contactState = "missing";
      } else {
        entry.refId = payload.id;
        if (payload.kind === "topicGroup") {
          entry.groupId = payload.id;
          entry.groupTitle = entryTitle;
        }
      }
      if (payload.projectName) entry.projectName = sanitizeEntryTitle(payload.projectName) || payload.projectName;
      if (payload.projectRoot) entry.projectRoot = payload.projectRoot.replace(/[\r\n\t]+/gu, " ").trim();
      const next = [...sessionPointersRef.current, entry];
      sessionPointersRef.current = next;
      setSessionPointers(next);
      if (payload.kind === "session" && entry.topicId) scheduleContactLookup(targetDraftKey, entry.topicId, slot);
    }

    const insert = buildPlaceholderInsert(current, start, end, slot);
    const updated = replaceInvocationTextRange(current, invocationsRef.current, start, end, insert);
    const caret = start + insert.length;
    textRef.current = updated.text;
    invocationsRef.current = updated.invocations;
    setText(updated.text);
    setInvocations(updated.invocations);
    setComposerSelection(caret);
    recordComposerEdit(
      targetDraftKey,
      beforeEdit,
      composerEditSnapshot(targetDraftKey, { start: caret, end: caret }),
    );
    requestActiveDraftFrame(focusComposerInput);
  };

  // 分组手势（R2）经 window 事件落点通知——handler 经 ref 转接，监听只挂一次。
  const acceptObjectRefDragRef = useRef<(payload: ObjectRefDragPayload) => void>(() => {});
  acceptObjectRefDragRef.current = acceptObjectRefDrag;
  useEffect(() => onObjectRefDrop((payload) => acceptObjectRefDragRef.current(payload)), []);

  // removeReferenceEntry：按本草稿的具体条目删除（R4 删除口径——不按联系
  // 人批删）。可选联动删除正文占位符，一笔事务（一次撤销全恢复）。
  const removeReferenceEntry = (target: SessionPointer, mode: "entry" | "entryAndText") => {
    const targetDraftKey = activeDraftKeyRef.current;
    const beforeEdit = composerEditSnapshot(targetDraftKey);
    const slotMatches = (pointer: SessionPointer) =>
      Number.isInteger(target.slot) && pointer.slot === target.slot
      && referenceEntryKindOf(pointer) === referenceEntryKindOf(target)
      && (pointer.topicId ?? "") === (target.topicId ?? "")
      && (pointer.refId ?? "") === (target.refId ?? "");
    const nextPointers = sessionPointersRef.current.filter((pointer) => !slotMatches(pointer));
    sessionPointersRef.current = nextPointers;
    setSessionPointers(nextPointers);
    let caret = textRef.current.length;
    if (mode === "entryAndText" && Number.isInteger(target.slot) && (target.slot ?? 0) > 0) {
      const updated = removePlaceholderHits(textRef.current, target.slot as number);
      if (updated.removed > 0) {
        const next = replaceInvocationTextRange(textRef.current, invocationsRef.current, 0, textRef.current.length, updated.text);
        textRef.current = next.text;
        invocationsRef.current = next.invocations;
        setText(next.text);
        setInvocations(next.invocations);
        caret = next.text.length;
      }
    }
    recordComposerEdit(
      targetDraftKey,
      beforeEdit,
      composerEditSnapshot(targetDraftKey, { start: Math.min(caret, textRef.current.length), end: Math.min(caret, textRef.current.length) }),
    );
    setPointerRemovePrompt(null);
    if (mode === "entry") {
      // R7：仅移除 → 正文悬空 {N} 按 R8 提醒一次。
      const slotValue = Number.isInteger(target.slot) ? (target.slot as number) : 0;
      if (slotValue > 0 && countPlaceholderHits(textRef.current, slotValue) > 0) {
        showToast(t("composer.referenceDanglingWarning"), "warn");
      }
    }
  };

  // beginReferenceRemove（R7 三选一入口）：先数正文精确命中——有命中先弹
  // 三项（同时删除正文 N 处 / 仅移除条目 / 取消），无命中直接移除。
  const beginReferenceRemove = (target: SessionPointer) => {
    const slotValue = Number.isInteger(target.slot) ? (target.slot as number) : 0;
    if (slotValue <= 0) {
      // 旧式无号指针（tl2173 形态）：维持直接移除，正文无占位符可言。
      const nextPointers = sessionPointersRef.current.filter((pointer) => pointer !== target);
      sessionPointersRef.current = nextPointers;
      setSessionPointers(nextPointers);
      return;
    }
    const hits = countPlaceholderHits(textRef.current, slotValue);
    if (hits === 0) {
      removeReferenceEntry(target, "entry");
      return;
    }
    setPointerRemovePrompt({ key: referenceEntryKey(target), count: hits });
  };

  const hasFileDrag = (dataTransfer: DataTransfer): boolean =>
    Array.from(dataTransfer.items).some((it) => it.kind === "file") || dataTransfer.files.length > 0;

  const fileDragItems = (dataTransfer: DataTransfer): DataTransferItem[] =>
    Array.from(dataTransfer.items).filter((item) => item.kind === "file");

  const getWebkitFileEntry = (item: DataTransferItem): WebkitFileEntry | null => {
    const getAsEntry = (item as DataTransferItem & { webkitGetAsEntry?: () => WebkitFileEntry | null }).webkitGetAsEntry;
    return typeof getAsEntry === "function" ? getAsEntry.call(item) : null;
  };

  const hasPathlessFileDrop = (dataTransfer: DataTransfer): boolean => {
    const items = fileDragItems(dataTransfer);
    if (items.length === 0) return dataTransfer.files.length > 0;
    return items.some((item) => getWebkitFileEntry(item) === null);
  };

  const clearWailsDropTarget = () => {
    document.querySelectorAll(".wails-drop-target-active").forEach((el) => el.classList.remove("wails-drop-target-active"));
  };

  const stopNativeFileDrop = (e: DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    e.stopPropagation();
    e.nativeEvent.stopImmediatePropagation();
    clearWailsDropTarget();
  };

  const onFileDropCapture = (e: DragEvent<HTMLDivElement>) => {
    // tl2409（R3/B5）：新对象引用类型首行放行——不得被文件拖放路径拦截。
    if (hasWorkspaceReferenceDrag(e.dataTransfer) || hasObjectRefDrag(e.dataTransfer) || !hasFileDrag(e.dataTransfer)) return;
    e.preventDefault();
    if (!attachmentInputEnabled) {
      stopNativeFileDrop(e);
      setDragOver(false);
      return;
    }
    if (!hasPathlessFileDrop(e.dataTransfer)) return;
    const files = Array.from(e.dataTransfer.files);
    if (files.length === 0) return;
    stopNativeFileDrop(e);
    setDragOver(false);
    attachFiles(files);
  };

  const onDrop = (e: DragEvent<HTMLDivElement>) => {
    // tl2409（R3）：对象引用分支最先——先同步阻止浏览器默认插入（会话行
    // 同时携带 text/plain=topicID，不拦会把裸 ID 插进正文）并隔离外层拖放，
    // 再做载荷校验与注册；无效载荷不降级插入裸 ID。
    if (hasObjectRefDrag(e.dataTransfer)) {
      stopNativeFileDrop(e);
      setDragOver(false);
      const payload = readObjectRefDrag(e.dataTransfer);
      if (!payload) return;
      acceptObjectRefDrag(payload);
      return;
    }

    const droppedWorkspaceRef = readWorkspaceReferenceDrag(e.dataTransfer);
    if (droppedWorkspaceRef) {
      e.preventDefault();
      setDragOver(false);
      if (!attachmentInputEnabled) return;
      addWorkspaceReference(droppedWorkspaceRef);
      return;
    }

    // OS file drops deliver no usable bytes/paths here; the native bridge
    // (onFilesDropped -> AttachDropped) handles them. Prevent webview navigation.
    if (hasFileDrag(e.dataTransfer)) {
      e.preventDefault();
      setDragOver(false);
    }
  };

  const onDragOver = (e: DragEvent<HTMLDivElement>) => {
    // tl2409（R3）：识别新类型 → preventDefault + copy + 拖入高亮。引用注册
    // 不受附件开关限制，dropEffect 恒 copy。
    if (hasObjectRefDrag(e.dataTransfer)) {
      e.preventDefault();
      e.dataTransfer.dropEffect = "copy";
      setDragOver(true);
      return;
    }
    if (!hasWorkspaceReferenceDrag(e.dataTransfer) && !hasFileDrag(e.dataTransfer)) return;
    e.preventDefault(); // required for the drop event to fire
    e.dataTransfer.dropEffect = attachmentInputEnabled ? "copy" : "none";
    setDragOver(attachmentInputEnabled);
  };

  const onDragLeave = () => setDragOver(false);
  // handleCancel stops the in-flight turn; if it was cancelled before the server
  // replied, the just-sent text is handed back so we drop it back into the input.
  const handleCancel = async () => {
    // 任务510（a 保出口）：unknown 不再硬早退。投影未知只说明快照可能过期，停止
    // 请求走控制通道仍能送达；此前 unknown 把出口整个吞掉，turn 在远端继续跑而
    // 用户无从停止。finishing 与「快照明确不可取消」的防误操作语义保持不变
    // （P7 三级终止的阶梯语义未动：首按仍是 L1，超时后照常武装强制停止）。
    // tl1765：cancellable=false 的否决再收窄一档——本地 reducer 仍在跑
    // （running=true）而投影说引擎空闲，正是 turn_done 断链的分叉现场；
    // 此刻按投影禁用会把三档阶梯整体锁死（按钮渲染但点击无声吞掉，20261122
    // GC专员截图形态）。分叉态放行：Cancel 对无活轮的 controller 幂等无害
    // （cancelTurnLocked 快进快出），后续 reconcile 收敛后按钮自然回 idle。
    if (finishing || (!runtimeState.unknown && runtimeState.cancellable === false && !running)) return;
    const targetDraftKey = activeDraftKeyRef.current;
    if (isStopSettling()) return;
    const request = beginStop();
    const ownsStop = () => request.isCurrent() && (targetDraftKey !== activeDraftKeyRef.current ||
      (pendingKey === activeTargetRef.current.pendingKey && tabId === activeTargetRef.current.tabId));
    const ownedGuidance = pendingGuidanceRef.current.filter((item) => item.id.startsWith("local-") || item.source === "desktop");
    const durableItemIDs = ownedGuidance
      .map((item) => item.id)
      .filter((id) => !id.startsWith("local-"));
    if (goalModeOn && activeGoal) onClearGoal();
    // tl1931 档①: bound the delivery round-trip. The cancel chain below
    // (useController.cancelTab) catches its own errors, but the Wails invoke
    // itself can reject or never settle (bridge wedged with the very turn
    // being stopped) — then cancelSettling never cleared and the stop exit
    // disabled itself silently. A timeout or rejection is reported once and
    // the gate releases; stopInitiatedAt stays armed so a retry re-issues the
    // same targeted stop (tl2567: idempotent — same handling status, no
    // escalation; the confirmation bound surfaces 状态待确认 if the wedge
    // outlives the backend's auto-finalization window).
    const deliveryTimeoutMs = stopDeliveryTimeoutMs ?? STOP_DELIVERY_TIMEOUT_MS;
    let deliveryFailed = false;
    let deliveryTimer: ReturnType<typeof setTimeout> | undefined;
    try {
      const outcome = await Promise.race<CancelOutcome>([
        Promise.resolve(onCancel(durableItemIDs, stopTurn))
          .then((res): CancelOutcome => res ?? { discardedItemIds: [] })
          .catch((): CancelOutcome => {
            deliveryFailed = true;
            return { discardedItemIds: [] };
          }),
        new Promise<CancelOutcome>((resolve) => {
          deliveryTimer = setTimeout(() => {
            deliveryFailed = true;
            resolve({ discardedItemIds: [] });
          }, deliveryTimeoutMs);
        }),
      ]);
      clearTimeout(deliveryTimer);
      if (!ownsStop()) return;
      if (deliveryFailed || outcome.failed) {
        showToast(outcome.error || t("composer.stopDeliveryFailed"), "warn", { durationMs: 8000 });
      }
      const discarded = new Set(outcome.discardedItemIds);
      const restorable = ownedGuidance.filter((item) => item.id.startsWith("local-") || discarded.has(item.id));
      // Task 237: durable rows reach the shelf as a 120-rune single-line
      // preview (DefaultPreviewRunes); restoring item.text silently truncates
      // the message and the model then receives the cut. Read the full body by
      // id on the restore path (upstream #10640; upstream #10626 fixed it by
      // keeping the queue instead — fork has no InboxQueueForTarget and its
      // stop flow restores in place, so it reads the body). structured.display
      // and local rows are already full text; failures fall back to preview.
      const queued = (
        await Promise.all(
          restorable.map(async (item) => {
            const structuredDisplay = item.structured?.display;
            if (structuredDisplay) return structuredDisplay;
            if (!item.id.startsWith("local-")) {
              try {
                const env = await app.ReadInboxItem(tabId || "", item.id);
                const full = env.displayText || env.submitText || env.rawText;
                if (full && full.trim()) return full;
              } catch {
                // Fall back to the preview text below.
              }
            }
            return item.text;
          }),
        )
      ).filter((part) => part.trim() !== "");
      if (!ownsStop()) return;
      const restoredIDs = new Set(restorable.map((item) => item.id));
      if (restoredIDs.size > 0) {
        updatePendingGuidanceForDraft(targetDraftKey, (items) => items.filter((item) => !restoredIDs.has(item.id)));
      }
      const draftText = targetDraftKey === activeDraftKeyRef.current
        ? textRef.current
        : (draftsBySessionRef.current[targetDraftKey]?.text ?? "");
      const currentDraft = outcome.restoredText?.trim() === draftText.trim() ? "" : draftText;
      const nextText = [outcome.restoredText, currentDraft, ...queued]
        .filter((part): part is string => Boolean(part?.trim()))
        .join("\n");
      if (nextText && nextText !== draftText) setTextForDraft(targetDraftKey, nextText);
      if (targetDraftKey === activeDraftKeyRef.current && restorable.length > 0) setGuidanceExpanded(false);
    } finally {
      clearTimeout(deliveryTimer);
      request.finish();
    }
  };

  const pickCommand = (c: CommandInfo) => {
    const query = activeSlashQuery;
    if (!query || slashCommandDisabled(c)) return;
    if (!commandUsesStructuredInvocation(c)) {
      if (invocationsRef.current.length > 0 && richSlashQuery) {
        richInputRef.current?.replaceRange(`/${c.name} `, richSlashQuery.from, richSlashQuery.to);
      } else {
        const targetDraftKey = activeDraftKeyRef.current;
        const beforeEdit = composerEditSnapshot(targetDraftKey, { start: query.from, end: query.to });
        const next = replaceInvocationTextRange(
          textRef.current,
          invocationsRef.current,
          query.from,
          query.to,
          `/${c.name} `,
        );
        const caret = query.from + c.name.length + 2;
        textRef.current = next.text;
        setText(next.text);
        setComposerSelection(caret);
        recordComposerEdit(
          targetDraftKey,
          beforeEdit,
          composerEditSnapshot(targetDraftKey, { start: caret, end: caret }),
        );
      }
      return;
    }
    if (invocationsRef.current.length > 0 && richSlashQuery) {
      richInputRef.current?.insertInvocation(c, richSlashQuery);
      setRichSlashQuery(null);
      return;
    }
    const targetDraftKey = activeDraftKeyRef.current;
    const beforeEdit = composerEditSnapshot(targetDraftKey, { start: query.from, end: query.to });
    const invocation: ComposerInvocation = {
      id: `composer-invocation-${nextInvocationId.current++}`,
      offset: query.from,
      command: c,
    };
    const next = replaceInvocationTextRange(
      textRef.current,
      invocationsRef.current,
      query.from,
      query.to,
      "",
    );
    textRef.current = next.text;
    invocationsRef.current = [invocation];
    setText(next.text);
    setInvocations([invocation]);
    setRichSlashQuery(null);
    recordComposerEdit(
      targetDraftKey,
      beforeEdit,
      composerEditSnapshot(targetDraftKey, {
        start: query.from,
        end: query.from,
        afterInvocationId: invocation.id,
      }),
    );
    requestActiveDraftFrame(() => richInputRef.current?.setSelectionRange(
      query.from,
      query.from,
      invocation.id,
    ));
  };

  const activePastedBlocks = pastedBlocks.filter((block) => text.includes(block.label));
  // tl1274: a leading "!!" is the quick-command picker trigger (task 593), not
  // shell — the backend routes it as a normal turn, so the composer must not
  // flip into terminal mode ($ caret / shell styling) for it.
  const trimmedHead = text.trimStart();
  const shellModeActive = trimmedHead.startsWith("!") && !trimmedHead.startsWith("!!");

  const removeWorkspaceReference = (target: WorkspaceReference) => {
    const key = workspaceReferenceKey(target);
    setWorkspaceRefs((prev) => prev.filter((ref) => workspaceReferenceKey(ref) !== key));
    requestActiveDraftFrame(focusComposerInput);
  };

  const togglePastedPreview = (label: string) => {
    setOpenPastedLabels((prev) => {
      const next = prev.includes(label) ? prev.filter((x) => x !== label) : [...prev, label];
      openPastedLabelsRef.current = next;
      return next;
    });
  };

  const replacePastedBlockLabel = (block: PastedBlock, replacement: string): number | null => {
    const current = textRef.current;
    const start = current.indexOf(block.label);
    if (start < 0) return null;
    const next = replaceInvocationTextRange(
      current,
      invocationsRef.current,
      start,
      start + block.label.length,
      replacement,
    );
    textRef.current = next.text;
    invocationsRef.current = next.invocations;
    setText(next.text);
    setInvocations(next.invocations);
    setComposerSelection(next.text.length);
    return next.text.length;
  };

  const removePastedBlock = (block: PastedBlock) => {
    const targetDraftKey = activeDraftKeyRef.current;
    const beforeEdit = composerEditSnapshot(targetDraftKey);
    const nextBlocks = pastedBlocksRef.current.filter((x) => x.label !== block.label);
    const nextOpenLabels = openPastedLabelsRef.current.filter((x) => x !== block.label);
    pastedBlocksRef.current = nextBlocks;
    openPastedLabelsRef.current = nextOpenLabels;
    setPastedBlocks(nextBlocks);
    setOpenPastedLabels(nextOpenLabels);
    const caret = replacePastedBlockLabel(block, "");
    if (caret !== null) {
      recordComposerEdit(
        targetDraftKey,
        beforeEdit,
        composerEditSnapshot(targetDraftKey, { start: caret, end: caret }),
      );
    }
  };

  const expandPastedBlock = (block: PastedBlock) => {
    const targetDraftKey = activeDraftKeyRef.current;
    const beforeEdit = composerEditSnapshot(targetDraftKey);
    const nextBlocks = pastedBlocksRef.current.filter((x) => x.label !== block.label);
    const nextOpenLabels = openPastedLabelsRef.current.filter((x) => x !== block.label);
    pastedBlocksRef.current = nextBlocks;
    openPastedLabelsRef.current = nextOpenLabels;
    setPastedBlocks(nextBlocks);
    setOpenPastedLabels(nextOpenLabels);
    const caret = replacePastedBlockLabel(block, block.text);
    if (caret !== null) {
      recordComposerEdit(
        targetDraftKey,
        beforeEdit,
        composerEditSnapshot(targetDraftKey, { start: caret, end: caret }),
      );
    }
  };

  useEffect(() => {
	// A hidden or minimised window reports a collapsed innerHeight, so the clamp's ceiling
	// collapses with it: a remembered height gets flattened to the minimum and the save effect
	// then persists that. Keep the height while the ceiling cannot hold it, and let a later
	// real resize clamp it normally - a genuinely small window still reaches that path once its
	// viewport is large enough to express a ceiling above the minimum.
	const onResize = () => setComposerHeight((height) => {
		if (height === null) return null;
		if (composerMaxHeight() <= COMPOSER_MIN_HEIGHT && height > COMPOSER_MIN_HEIGHT) return height;
		return clampComposerHeight(height);
	});
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, []);

  // tl1777：附件区（.composer-context）在场判定——与下方条件渲染同一表达式
  // （单一事实源），同时作共用重测 effect 的重挂键与测量的重跑键：条挂载/
  // 卸载本身不经任何 RO/resize/text 触发面，必须靠键变化强制重测清零/建档。
  const hasContextArea = attachments.length > 0 || workspaceRefs.length > 0 || sessionRefs.length > 0 || sessionPointers.length > 0 || selectedTextRefs.length > 0;
  const composerContextRef = useRef<HTMLDivElement | null>(null);
  const measureTextareaAutoHeight = useCallback(() => {
    // tl1578 修③：meta 实测增量先于 scrollHeight 早退持久化——卡片高度写手
    // （effectiveComposerHeight，render 侧）经 composerReservedHeight 与本测量
    // 共用同一预留值；jsdom（scrollHeight 恒 0）早退也不丢卡高修正。
    const metaHeight = composerMetaRef.current?.offsetHeight ?? 0;
    const metaExtraHeight = metaHeight > 0 ? Math.max(0, metaHeight - COMPOSER_META_NOMINAL_HEIGHT) : 0;
    setComposerMetaExtraHeight((current) => (current === metaExtraHeight ? current : metaExtraHeight));
    // tl1777：卡外附件区占高实测（offsetHeight + marginBottom——条自带
    // margin-bottom 8px，offsetHeight 不含外边距；jsdom computedStyle 为空
    // → 0，读数确定性）。同 meta 增量：先于早退持久化，卸载（ref 空）即归零。
    const contextArea = composerContextRef.current;
    let contextExtraHeight = 0;
    if (contextArea) {
      const marginFallback = (value: string) => {
        const parsed = Number.parseFloat(value);
        return Number.isFinite(parsed) ? parsed : 0;
      };
      let marginBottom = 0;
      try {
        marginBottom = marginFallback(window.getComputedStyle(contextArea).marginBottom);
      } catch {
        marginBottom = 0;
      }
      contextExtraHeight = contextArea.offsetHeight + marginBottom;
    }
    setComposerContextExtraHeight((current) => (current === contextExtraHeight ? current : contextExtraHeight));
    const richHeight = invocationsRef.current.length > 0 ? richInputRef.current?.scrollHeight() : 0;
    const scrollHeight = richHeight || measureTaRef.current?.scrollHeight || 0;
    if (!scrollHeight) return;
    // tl1508 修①（分割线不压钮）：reservedHeight 不再是固定 58——meta 行折两行
    // 时真实高度（≈81px）比单行名义值（≈43px）多出的部分必须从输入区可用高度
    // 里扣掉，textarea 高度约束随实测收紧、overflow 翻 auto 内滚，文字不再越过
    // 分割线压到按钮区（tl1333 只治了命中序，本修治几何根因）。jsdom 里
    // offsetHeight 恒 0 → 回退原常量，既有测量读数逐字节不变。
    const reservedHeight = composerReservedHeight(COMPOSER_AUTO_RESERVED_HEIGHT, metaExtraHeight);
    const sizing = resolveComposerContentSizing({
      contentHeight: scrollHeight,
      manualLogicalHeight: composerHeight,
      // tl1777：上限用纵向预算（窗口预算 − 卡外附件区实测占高）——条占的
      // 高度不再被输入无限挤占，wrap 总高回归窗口预算（条在场时输入提前
      // 翻内滚；不在场时与 composerMaxHeight() 同值）。
      maxLogicalHeight: composerBudgetedMaxHeight(),
      reservedHeight,
    });
    setTextareaAutoHeight((current) => (current === sizing.inputHeight ? current : sizing.inputHeight));
    setTextareaAutoOverflow((current) => (current === sizing.overflow ? current : sizing.overflow));
  }, [composerHeight, invocations.length, hasContextArea, composerContextExtraHeight]);

  // tl1508 修①：折行判定（实测 offsetHeight 形态，661px 教训——不设宽度阈值）。
  const measureComposerMetaWrap = useCallback(() => {
    const meta = composerMetaRef.current;
    if (!meta) return;
    const wrapped = meta.offsetHeight > COMPOSER_META_ONE_ROW_MAX_HEIGHT;
    setMetaTworow((prev) => (prev === wrapped ? prev : wrapped));
  }, []);

  // Read the full strip, including wrapped diagnostics at large text sizes.
  const composerRunStripRef = useRef<HTMLDivElement | null>(null);
  const measureRunStrip = useCallback(() => {
    const strip = composerRunStripRef.current;
    if (strip) setRunStripHeight(strip.offsetHeight);
  }, []);

  useLayoutEffect(() => {
    measureTextareaAutoHeight();
  }, [text, measureTextareaAutoHeight]);

  useEffect(() => {
    let frame = 0;
    const update = () => {
      if (frame) window.cancelAnimationFrame(frame);
      frame = window.requestAnimationFrame(() => {
        frame = 0;
        measureTextareaAutoHeight();
        measureComposerMetaWrap();
        // tl1508b 修①：窗口宽度变化（不经卡片观察者的路径）也重测状态行同排形态。
        measureRunStrip();
      });
    };
    window.addEventListener("resize", update);
    const observer = new MutationObserver(update);
    observer.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["data-text-size", "data-font-family", "data-mono-font-family", "style"],
    });
    // 任务 939：侧边栏展开/收起改变的是 layout 元素的 --sidebar-expanded-width，
    // 既不是 window resize 也不改 documentElement 属性——上面两个触发器都捕获
    // 不到；输入区变窄后文本换行增多、真实 scrollHeight 变大，而 inline 高度
    // 停留在旧测量值（偏低），resized 固定高度卡片里就出现输入框下方的错排
    // 空白（低分屏聊天列更窄，最先踩到）。拖动改高度能「恢复」正是因为
    // composerHeight 变化迫使本 effect 重跑并重测。补一个对卡片宽度的
    // ResizeObserver：只在宽度变化时重测——高度变化多是我们自己写出来的
    // 测量结果，忽略以避免「测量→写高度→再测量」回环。
    // tl1508 修①联动：meta 行自身再挂一个观察者——右侧边栏自动展开等宽度突变
    // 会立刻改变 meta 行的可用宽度，折行/收行即高度突变，此处不设宽度去抖、
    // 每次回调都重测（measure 两个写路径都收敛：输入高度与 tworow 类均
    // 「同值不写」，自身引发的回调二次进入时不再产生新写入，无回环）。
    const card = composerCardRef.current;
    let lastCardWidth = card ? Math.round(card.getBoundingClientRect().width) : 0;
    const sizeObserver = typeof ResizeObserver === "function" && card
      ? new ResizeObserver(() => {
          const width = card ? Math.round(card.getBoundingClientRect().width) : 0;
          if (width === lastCardWidth) return;
          lastCardWidth = width;
          update();
        })
      : null;
    if (sizeObserver && card) sizeObserver.observe(card);
    const meta = composerMetaRef.current;
    const metaObserver = typeof ResizeObserver === "function" && meta
      ? new ResizeObserver(() => {
          update();
        })
      : null;
    if (metaObserver && meta) metaObserver.observe(meta);
    // tl1777：附件区（卡外条）高度观察者——图片 previewUrl 异步回填切换 chip
    // 变体/重排、侧栏收窄改变条内换行数，条高变化不经窗口 resize/卡宽/meta
    // 任何既有触发面；条不在场时观察者缺席（条件渲染，effect 以 hasContextArea
    // 为键重挂）。测量写路径收敛（输入高度与 contextExtra 均「同值不写」），
    // 自身引发的回调二次进入不再产生新写入，无回环（meta 观察者同判例）。
    const contextArea = composerContextRef.current;
    const contextObserver = typeof ResizeObserver === "function" && contextArea
      ? new ResizeObserver(() => {
          update();
        })
      : null;
    if (contextObserver && contextArea) contextObserver.observe(contextArea);
    return () => {
      if (frame) window.cancelAnimationFrame(frame);
      window.removeEventListener("resize", update);
      observer.disconnect();
      metaObserver?.disconnect();
      contextObserver?.disconnect();
      sizeObserver?.disconnect();
    };
  }, [composerHeight, measureTextareaAutoHeight, measureComposerMetaWrap, measureRunStrip, hasContextArea]);

  const saveComposerHeight = (height: number) => {
    saveLayoutSize("composerHeight", height, clampComposerHeight);
  };

  const resetComposerHeight = () => {
    setComposerHeight(clampComposerHeight(COMPOSER_DEFAULT_HEIGHT));
    clearLayoutSize("composerHeight");
  };

  const onComposerResizeStart = (e: ReactPointerEvent<HTMLButtonElement>) => {
    if (e.button !== 0) return;
    const card = composerCardRef.current;
    if (!card) return;

    e.preventDefault();
    const startY = e.clientY;
    const startHeight = Math.max(composerHeight ?? COMPOSER_MIN_HEIGHT, composerLogicalHeight(card));
    let nextHeight = clampComposerHeight(startHeight);
    let moved = false;
    card.style.setProperty("--composer-height", `${nextHeight}px`);
    e.currentTarget.setAttribute("aria-valuenow", String(nextHeight));
    const liveResize = createRafResizeUpdater({
      target: card,
      separator: e.currentTarget,
      cssVar: "--composer-height",
    });
    setComposerResizing(true);
    document.body.classList.add("composer-resizing");

    const onMove = (event: PointerEvent) => {
      moved = true;
      nextHeight = clampComposerHeight(startHeight + startY - event.clientY);
      liveResize.schedule(nextHeight);
    };
    const onUp = () => {
      liveResize.flush();
      setComposerResizing(false);
      document.body.classList.remove("composer-resizing");
      if (moved) {
        setComposerHeight(nextHeight);
        saveComposerHeight(nextHeight);
      }
      document.removeEventListener("pointermove", onMove);
      document.removeEventListener("pointerup", onUp);
      document.removeEventListener("pointercancel", onUp);
    };

    document.addEventListener("pointermove", onMove);
    document.addEventListener("pointerup", onUp);
    document.addEventListener("pointercancel", onUp);
  };

  const onComposerResizeKeyDown = (e: KeyboardEvent<HTMLButtonElement>) => {
    const card = composerCardRef.current;
    const current = Math.max(
      composerHeight ?? COMPOSER_MIN_HEIGHT,
      card ? composerLogicalHeight(card) : COMPOSER_MIN_HEIGHT,
    );
    const step = e.shiftKey ? 32 : 16;
    let next: number | null = null;
    if (e.key === "ArrowUp" || e.key === "PageUp") next = current + step;
    else if (e.key === "ArrowDown" || e.key === "PageDown") next = current - step;
    else if (e.key === "Home") next = COMPOSER_MIN_HEIGHT;
    else if (e.key === "End") next = composerMaxHeight();
    if (next === null) return;
    e.preventDefault();
    const height = clampComposerHeight(next);
    setComposerHeight(height);
    saveComposerHeight(height);
  };

  const pickEntry = (e: DirEntry) => {
    // tl2409（R6c/A29）：按 token 起止切片替换，前后文本逐字保留；范围过期
    // （菜单开着时改稿，token 已不在）→ 取消本次选择，不删新输入。目录
    // 补全尾随 "/"、文件补全尾随空格的既有语义不变。
    const token = atTokenRange;
    if (!token) return;
    if (textRef.current.slice(token.start, token.end + 1) !== `@${token.raw}`) return;
    const refPath = dirEntrySubmitPath(e, atDir);
    const targetDraftKey = activeDraftKeyRef.current;
    const beforeEdit = composerEditSnapshot(targetDraftKey, { start: token.start, end: token.end });
    const workspaceRef = e.path || e.displayPath
      ? { path: refPath, isDir: e.isDir, displayPath: e.displayPath }
      : undefined;
    const insert = workspaceRef ? "" : "@" + escapeRefPath(refPath) + (e.isDir ? "/" : " ");
    const next = replaceInvocationTextRange(textRef.current, invocationsRef.current, token.start, token.end, insert);
    const caret = token.start + insert.length;
    textRef.current = next.text;
    invocationsRef.current = next.invocations;
    setText(next.text);
    setInvocations(next.invocations);
    setComposerSelection(caret);
    recordComposerEdit(
      targetDraftKey,
      beforeEdit,
      composerEditSnapshot(targetDraftKey, { start: caret, end: caret }),
    );
    if (workspaceRef) addWorkspaceReference(workspaceRef);
  };

  // --- past:chats session reference ---
  const openPastChats = useCallback(async (initialQuery = "") => {
    const snapshotCwd = cwdRef.current;
    const sourceDraftKey = activeDraftKeyRef.current;
    setShowPastChats(true);
    setActive(0);
    setPastChatQuery(initialQuery);
    setLoadingPastChats(true);
    try {
      const sessions = await app.ListSessions();
      // Discard stale response if workspace changed while the request was in-flight.
      if (cwdRef.current !== snapshotCwd || activeDraftKeyRef.current !== sourceDraftKey) return;
      const sorted = asArray(sessions)
        .filter((s) => !s.current)
        .sort((a, b) => {
          const at = a.lastActivityAt || a.modTime || a.createdAt || 0;
          const bt = b.lastActivityAt || b.modTime || b.createdAt || 0;
          return bt - at;
        })
        .slice(0, 50);
      setPastChats(sorted);
    } catch {
      if (cwdRef.current !== snapshotCwd || activeDraftKeyRef.current !== sourceDraftKey) return;
      setPastChats([]);
    } finally {
      if (cwdRef.current === snapshotCwd && activeDraftKeyRef.current === sourceDraftKey) setLoadingPastChats(false);
    }
  }, []);

  useEffect(() => {
    if (!pastChatToken || directPastChats || dismissed || running || disabled || readOnly) return;
    setDirectPastChats(true);
    void openPastChats(pastChatToken.query);
  }, [directPastChats, disabled, dismissed, openPastChats, pastChatToken, readOnly, running]);

  const clearDirectPastChatToken = () => {
    const current = textRef.current;
    const token = activePastChatTokenAt(current, lastSelectionRef.current.start) ?? activePastChatTokenAt(current, current.length);
    if (!token) return current.length;
    // tl2409（R6c）：只删 [from, to) 的 #token 本体，后文逐字保留——不再
    // 按全文末尾吞到行尾。
    const next = replaceInvocationTextRange(current, invocationsRef.current, token.from, token.to, "");
    textRef.current = next.text;
    invocationsRef.current = next.invocations;
    setText(next.text);
    setInvocations(next.invocations);
    return token.from;
  };

  const dismissDirectPastChats = () => {
    // Keep the literal token text — "#6310" may be an issue number or a
    // heading, not a session query. Dismissing only closes the panel;
    // `dismissed` suppresses reopening until the query changes, the same
    // contract as the slash and @ menus. Selecting a session (pickSession)
    // is the only path that consumes the token.
    setDismissed(true);
    setDirectPastChats(false);
    setShowPastChats(false);
    setPastChatQuery("");
    setActive(0);
    requestActiveDraftFrame(focusComposerInput);
  };

  // The typed panel follows the live token: typing in the composer extends
  // the query, and deleting the token (or ending it with whitespace) closes
  // the panel instead of leaving it open on a stale query.
  useEffect(() => {
    if (!directPastChats) return;
    if (pastChatTokenQuery === null) {
      setDirectPastChats(false);
      setShowPastChats(false);
      setPastChatQuery("");
      setActive(0);
      return;
    }
    setPastChatQuery(pastChatTokenQuery);
  }, [directPastChats, pastChatTokenQuery]);

  const insertContentTrigger = (trigger: "@" | "#" | "/") => {
    const selection = getInputSelection();
    const targetDraftKey = activeDraftKeyRef.current;
    const beforeEdit = composerEditSnapshot(targetDraftKey, {
      start: selection.from,
      end: selection.to,
      afterInvocationId: selection.afterInvocationId,
    });
    const current = textRef.current;
    const needsSpace = selection.from > 0 && !/\s/.test(current.charAt(selection.from - 1));
    const value = `${needsSpace ? " " : ""}${trigger}`;
    setContentMenuOpen(false);
    setDirectPastChats(false);
    setShowPastChats(false);
    setShowSessionPointers(false);
    setDismissed(false);
    replaceInputRange(
      value,
      selection.from,
      selection.to,
      targetDraftKey,
      selection.afterInvocationId,
    );
    const caret = selection.from + value.length;
    recordComposerEdit(
      targetDraftKey,
      beforeEdit,
      composerEditSnapshot(targetDraftKey, { start: caret, end: caret }),
    );
    if (trigger === "#") {
      setDirectPastChats(true);
      void openPastChats();
    }
  };

  const openContentMenu = () => {
    if (intentMenuOpen || intentMenuClosing) closeIntentMenu();
    setDirectPastChats(false);
    setShowPastChats(false);
    setShowSessionPointers(false);
    setDismissed(true);
    setContentMenuOpen(true);
  };

  const chooseAttachmentFiles = () => {
    setContentMenuOpen(false);
    if (!attachmentInputEnabled) return;
    fileInputRef.current?.click();
  };

  // PR-C1: client-side filter for the past:chats list. Matches against the
  // human-visible fields (title, topic, preview, path, workspace) so users
  // can narrow long session lists without a backend round-trip. Lowercased
  // substring match keeps the behaviour predictable across locales.
  const filteredPastChats = useMemo(() => {
    const q = pastChatQuery.trim().toLowerCase();
    if (!q) return pastChats;
    return pastChats.filter((session) =>
      [
        session.title,
        session.topicTitle,
        session.preview,
        session.path,
        session.workspaceRoot,
      ]
        .map((value) => String(value ?? "").toLowerCase())
        .some((value) => value.includes(q)),
    );
  }, [pastChats, pastChatQuery]);

  // tl2173: client-side filter for the sessions: list (title/purpose/short-id
  // substring match, same predictable lowercase contract as past:chats).
  const filteredSessionPointers = useMemo(() => {
    const q = sessionPointerQuery.trim().toLowerCase();
    if (!q) return sessionPointerRows;
    return sessionPointerRows.filter((row) =>
      [row.title, row.purpose, shortContactId(row.contactId)]
        .map((value) => String(value ?? "").toLowerCase())
        .some((value) => value.includes(q)),
    );
  }, [sessionPointerRows, sessionPointerQuery]);

  // Final menu item count: when the past:chats or sessions: list is open,
  // count the filtered sessions instead of file entries + the top-level rows.
  const count = (menuMode === "at" && showPastChats) || menuMode === "pastChats"
    ? filteredPastChats.length
    : menuMode === "at" && showSessionPointers
      ? filteredSessionPointers.length
      : countBase;

  // Clamp active index when the menu item count changes (e.g. switching
  // between file list and past:chats list, or filtering sessions).
  useEffect(() => {
    if (menuMode === "slash") {
      if (!slashSelectableIndices.includes(active)) {
        setActive(slashSelectableIndices[0] ?? 0);
      }
      return;
    }
    const maxIdx = Math.max(0, count - 1);
    // tl 1273: an overflowing quick-command highlight returns to "no
    // selection" (-1), matching the list's default-unselected contract.
    setActive((prev) => (prev > maxIdx ? (menuMode === "quickCommands" ? -1 : 0) : prev));
  }, [active, count, menuMode, slashSelectableIndices]);

  // tl2409（R6c）：@token 删除改按当前光标 token 的起止范围——句中触发的
  // 选中只吃掉 token 本体，前后文本逐字保留（B10 对偶）。
  const removeAtToken = (value: string) => {
    const caret = lastSelectionRef.current.start;
    const token = activeRefTokenAt(value, caret) ?? activeRefTokenAt(value, value.length);
    if (!token) return value;
    return value.slice(0, token.start) + value.slice(token.end);
  };

  const pickSession = (session: SessionMeta) => {
    setSessionRefs((prev) => {
      if (prev.some((x) => x.path === session.path)) {
        return prev;
      }
      return [
        ...prev,
        {
          path: session.path,
          title: session.title || session.topicTitle || session.preview || "Untitled",
          preview: session.preview,
          turns: session.turns,
          turnsState: session.turnsState,
          createdAt: session.createdAt,
          lastActivityAt: session.lastActivityAt,
        },
      ];
    });
    const caret = directPastChats ? clearDirectPastChatToken() : null;
    if (!directPastChats) setText((prev) => removeAtToken(prev));
    setDirectPastChats(false);
    setPastChatQuery("");
    setShowPastChats(false);
    setActive(0);
    setComposerSelection(caret ?? textRef.current.length);
  };

  const removeSessionRef = (path: string) => {
    setSessionRefs((prev) => prev.filter((ref) => ref.path !== path));
  };

  // --- sessions: pointer-only references (tl2173) ---
  // Data source is the address-book (ListAddressableSessions, covering
  // global/project/archived). The full roster is fed into the shared
  // collabContactNames cache (15s TTL) so name resolution elsewhere never
  // re-requests; rows carry their own title for the list itself.
  const openSessionPointers = useCallback(async () => {
    const snapshotCwd = cwdRef.current;
    const sourceDraftKey = activeDraftKeyRef.current;
    setShowSessionPointers(true);
    setActive(0);
    setSessionPointerQuery("");
    setLoadingSessionPointers(true);
    try {
      const rows = await app.ListAddressableSessions();
      // Discard stale response if workspace changed while the request was in-flight.
      if (cwdRef.current !== snapshotCwd || activeDraftKeyRef.current !== sourceDraftKey) return;
      const list = asArray<{ contactId: string; purpose?: string; title?: string; topicId?: string; open?: boolean }>(rows)
        .filter((row) => typeof row?.contactId === "string" && row.contactId.trim() !== "");
      rememberCollabContactNames(list.map((row) => ({ contactId: row.contactId, title: row.title })));
      const pointers: SessionPointer[] = list
        .map((row) => ({
          contactId: row.contactId,
          topicId: row.topicId,
          title: (row.title ?? "").trim() || shortContactId(row.contactId),
          purpose: (row.purpose ?? "").trim() || undefined,
          open: row.open,
        }));
      pointers.sort((a, b) => a.title.localeCompare(b.title));
      setSessionPointerRows(pointers);
    } catch {
      if (cwdRef.current !== snapshotCwd || activeDraftKeyRef.current !== sourceDraftKey) return;
      setSessionPointerRows([]);
    } finally {
      if (cwdRef.current === snapshotCwd && activeDraftKeyRef.current === sourceDraftKey) setLoadingSessionPointers(false);
    }
  }, []);

  const pickSessionPointer = (pointer: SessionPointer) => {
    setSessionPointers((prev) => {
      // Dedup key = contact_id (user decision ③: unlimited picks, removable).
      if (prev.some((x) => x.contactId === pointer.contactId)) {
        return prev;
      }
      // tl2409（R4 统一模型）：@ sessions: 选中的指针也进编号引用模型（分配
      // slot，卡片升级同一形态）；正文仍按 tl2173「menu-only」删除 @token
      // 不留 {N}（R6d 的原位替换不在批 A 交付面，行为变更留待确认）。
      const slot = prev.reduce(
        (max, item) => Math.max(max, Number.isInteger(item.slot) && (item.slot ?? 0) > 0 ? (item.slot as number) : 0),
        0,
      ) + 1;
      return [...prev, { ...pointer, kind: pointer.kind ?? "session", slot }];
    });
    setShowSessionPointers(false);
    setSessionPointerQuery("");
    setActive(0);
    setText((prev) => removeAtToken(prev));
    setComposerSelection(textRef.current.length);
  };

  // tl2409（R4/R7）：移除入口改走三选一（beginReferenceRemove）；旧式无号
  // 指针在 beginReferenceRemove 内保持直接移除。

  // pickArg replaces just the current token with the suggestion. A "descend" item
  // (e.g. "/skill show ") ends with a space, so the effect re-fetches the next
  // level; a terminal item leaves the menu (next fetch returns nothing).
  const pickArg = (it: SlashArgItem) => {
    if (!argRes) return;
    setTextCaretEnd(slashText.slice(0, argRes.from) + it.insert);
  };

  // Task 593: choosing a snippet from the "!!" picker consumes the whole
  // line-head token — the "!!" prefix never reaches the model. Same edit
  // recording contract as pickCommand so undo steps over the substitution.
  const pickQuickCommandToken = (snippet: string) => {
    const token = quickCommandToken;
    if (!token) return;
    const targetDraftKey = activeDraftKeyRef.current;
    const beforeEdit = composerEditSnapshot(targetDraftKey, { start: token.from, end: token.to });
    const next = replaceInvocationTextRange(
      textRef.current,
      invocationsRef.current,
      token.from,
      token.to,
      snippet,
    );
    const caret = token.from + snippet.length;
    textRef.current = next.text;
    invocationsRef.current = next.invocations;
    setText(next.text);
    setInvocations(next.invocations);
    setComposerSelection(caret);
    recordComposerEdit(
      targetDraftKey,
      beforeEdit,
      composerEditSnapshot(targetDraftKey, { start: caret, end: caret }),
    );
  };

  const pickActive = () => {
    if (menuMode === "slash") {
      const item = slashMatches[active];
      if (item && !slashCommandDisabled(item)) pickCommand(item);
      return;
    }
    if (menuMode === "slasharg" && argRes) {
      const item = argRes.items[active];
      if (item) pickArg(item);
      return;
    }
    if (menuMode === "quickCommands") {
      const entry = quickCommandMatches[active];
      if (entry) pickQuickCommandToken(entry.text);
      return;
    }
    if (menuMode === "at" || menuMode === "pastChats") {
      if (showPastChats) {
        const session = filteredPastChats[active];
        if (session) pickSession(session);
        return;
      }
      if (showSessionPointers) {
        const pointer = filteredSessionPointers[active];
        if (pointer) pickSessionPointer(pointer);
        return;
      }
      if (menuMode === "pastChats") return;
      const item = atMenuItems[active];
      if (!item) return;
      if (item.kind === "pastChats") {
        void openPastChats();
        return;
      }
      if (item.kind === "sessionPointers") {
        void openSessionPointers();
        return;
      }
      pickEntry(item.entry);
    }
  };

  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement | HTMLDivElement>) => {
    const composing = isImeKeyEvent(e.nativeEvent, composingRef.current, lastCompositionEndAt.current);
    const native = e.nativeEvent as globalThis.KeyboardEvent & {
      keyCode?: number;
      which?: number;
      code?: string;
    };
    const fnKey = isFnKeyEvent(native);
    const historyDirection = promptHistoryDirectionFromEvent({
      key: e.key,
      code: native.code,
      keyCode: native.keyCode,
      which: native.which,
    });

    if (e.key === "Enter" && composing) return;
    // tl 1087: while the screenshot overlay is up, Esc belongs to it (cancel
    // the capture, no side effects) — swallow the key here so it never reaches
    // the composer's stop shortcut underneath the overlay.
    if (e.key === "Escape" && screenshotOverlayOpen) {
      e.preventDefault();
      e.stopPropagation();
      closeScreenshotOverlay();
      return;
    }
    // Task 181: Esc leaves guidance-edit mode and restores the stashed draft. It
    // must not also reach the composer's stop shortcut, so it returns here.
    if (e.key === "Escape" && guidanceCompose && !composing) {
      e.preventDefault();
      e.stopPropagation();
      cancelGuidanceCompose();
      return;
    }
    if (fnKey) return;

    if (attachmentInputEnabled && isPasteShortcut(e) && !composing) {
      clearNativeClipboardPasteTimer();
      const sourceDraftKey = activeDraftKeyRef.current;
      nativeClipboardPasteTimerRef.current = window.setTimeout(() => {
        nativeClipboardPasteTimerRef.current = null;
        void attachNativeClipboardImage(false, sourceDraftKey);
      }, 160);
    }

    // Shift+Tab toggles plan mode only. Tool access is deliberately changed via
    // the access menu so keyboard cycling never crosses a permission boundary.
    if (e.key === "Tab" && e.shiftKey && !composing) {
      e.preventDefault();
      onCycleMode();
      return;
    }

    if (
      !composing
      && !isReservedComposerHistoryShortcut(e.nativeEvent, shortcutPlatform)
      && matchesShortcut(e.nativeEvent, "toolApproval.yolo", shortcutPlatform)
    ) {
      e.preventDefault();
      onToggleYoloApprovalMode();
      return;
    }

    syncPromptHistoryGeneration();

    const inputSelection = getComposerSelection();
    const inputValue = textRef.current;

    const canUseCurrentPromptHistory = () => canUsePromptHistory({
      direction: historyDirection,
      menuOpen: Boolean(menuMode),
      composing,
      altKey: e.altKey,
      ctrlKey: e.ctrlKey,
      metaKey: e.metaKey,
      shiftKey: e.shiftKey,
      fnKey,
      value: inputValue,
      selectionStart: inputSelection.start,
      selectionEnd: inputSelection.end,
      historyIndex: historyIndexRef.current,
      // Task 261: with the picker experiment on, plain ArrowUp only starts
      // history browsing from an empty composer - editing text always moves
      // the caret (upstream #10425: caret-at-start used to flip the draft).
      upStartsOnlyFromEmpty: historyPickerEnabled,
    }) && invocationsRef.current.length === 0;

    // Prompt history navigation: plain ↑/↓ only. Fn/Page/Home/End are left to
    // the native textarea/OS so macOS dictation and text navigation keep working.

    // When navigating history, any other key (letter, Backspace, etc.) resets
    // back to the saved draft when another key is used.
    if (historyIndexRef.current !== -1 && !canUseCurrentPromptHistory()) {
      historyIndexRef.current = -1;
      setHistoryIndex(-1);
    }

    if (canUseCurrentPromptHistory()) {
      e.preventDefault();
      const sourceDraftKey = activeDraftKeyRef.current;
      void (async () => {
        // Keep the navigation result with the draft where the key was pressed;
        // loading older history may outlive a tab switch.
        if (historyIndexRef.current === -1) {
          savedTextRef.current = text; // save current draft
        }
        const sourceIndex = historyIndexRef.current;
        const target =
          historyDirection === "up"
            ? sourceIndex + 1
            : historyDirection === "down"
              ? sourceIndex - 1
              : sourceIndex;
        if (target >= historyEntriesRef.current.length && !(await ensurePromptHistoryIndex(target))) {
          return;
        }
        const next =
          historyDirection === "up"
            ? Math.min(target, historyEntriesRef.current.length - 1)
            : historyDirection === "down"
              ? Math.max(target, -1)
              : sourceIndex;
        const historyText = next === -1 ? null : historyEntriesRef.current[next]?.text ?? "";
        if (sourceDraftKey === activeDraftKeyRef.current) {
          historyIndexRef.current = next;
          setHistoryIndex(next);
          setTextCaretEnd(historyText ?? savedTextRef.current);
        } else {
          const beforeEdit = composerEditSnapshot(sourceDraftKey);
          const draft = cloneComposerDraft(draftsBySessionRef.current[sourceDraftKey] ?? emptyComposerDraft());
          draft.historyIndex = next;
          draft.text = historyText ?? draft.savedText;
          draftsBySessionRef.current[sourceDraftKey] = draft;
          recordComposerEdit(
            sourceDraftKey,
            beforeEdit,
            composerEditSnapshot(sourceDraftKey, { start: draft.text.length, end: draft.text.length }),
          );
        }
        if (historyDirection === "up" && historyEntriesRef.current.length - 1 - next <= PROMPT_HISTORY_PREFETCH_REMAINING) {
          prefetchPromptHistoryTail();
        }
      })();
      return;
    }

    if (menuMode && !composing) {
      if (e.key === "ArrowDown" && count > 0) {
        e.preventDefault();
        if (menuMode === "slash") {
          if (slashSelectableIndices.length > 0) {
            setActive((current) => {
              const currentPosition = slashSelectableIndices.indexOf(current);
              return slashSelectableIndices[(currentPosition + 1) % slashSelectableIndices.length];
            });
          }
        } else {
          setActive((i) => (i + 1) % count);
        }
        return;
      }
      if (e.key === "ArrowUp" && count > 0) {
        e.preventDefault();
        if (menuMode === "slash") {
          if (slashSelectableIndices.length > 0) {
            setActive((current) => {
              const currentPosition = slashSelectableIndices.indexOf(current);
              const previousPosition = currentPosition < 0 ? 0 : currentPosition - 1;
              return slashSelectableIndices[
                (previousPosition + slashSelectableIndices.length) % slashSelectableIndices.length
              ];
            });
          }
        } else {
          // From the no-selection state (-1, tl 1273) ArrowUp jumps to the
          // last item; otherwise wrap backwards as usual.
          setActive((i) => (i < 0 ? count - 1 : (i - 1 + count) % count));
        }
        return;
      }
      if (e.key === "Enter" || e.key === "Tab") {
        if (menuMode === "quickCommands" && active < 0) {
          // tl 1273 disambiguation: nothing highlighted yet — only an explicit
          // selection consumes the token. Enter falls through to the normal
          // send path (the literal text goes out untouched) and Tab to regular
          // focus movement, so an incidental "!!" at a line head can never
          // block sending the draft.
        } else {
          e.preventDefault();
          pickActive();
          return;
        }
      }
      if (e.key === "Escape") {
        e.preventDefault();
        if (menuMode === "pastChats") {
          dismissDirectPastChats();
        } else if (showPastChats) {
          setPastChatQuery("");
          setShowPastChats(false);
          setActive(0);
        } else if (showSessionPointers) {
          setSessionPointerQuery("");
          setShowSessionPointers(false);
          setActive(0);
        } else {
          setDismissed(true);
        }
        return;
      }
    }

    // The send chord (default Enter) sends and the newline chord (default
    // Shift+Enter) breaks the line — both configurable in Settings →
    // Shortcuts. The default send layout retains legacy modified-Enter send
    // aliases; explicit custom bindings are exact. `composing` guards IME confirms.
    if (e.key === "Enter" && !composing) {
      const enterAction = composerEnterAction(e.nativeEvent, shortcutPlatform);
      if (enterAction === "newline-insert") {
        e.preventDefault();
        insertNewlineAtCaret();
        return;
      }
      if (enterAction === "send") {
        e.preventDefault();
        if (!e.repeat) void submit();
        return;
      }
      if (enterAction !== "newline-native") {
        e.preventDefault();
        return;
      }
      // "newline-native" falls through so the input inserts the break itself.
    }
    // Esc interrupts the in-flight turn (matches the Stop button's hint), and
    // restores the text if the server hadn't replied yet.
    if (composerEscapeAction(e.nativeEvent, running, composing) === "cancel") {
      e.preventDefault();
      if (!e.repeat) void handleCancel();
    }

    // Browser undo owns ordinary DOM edits, while programmatic composer edits
    // live in the per-draft transaction stacks. Native barriers preserve the
    // real ordering even when later browser edits happen to return to the same
    // text (for example type then Backspace).
    const undoShortcut = matchesShortcut(e.nativeEvent, "composer.undo", shortcutPlatform);
    const redoShortcut = matchesShortcut(e.nativeEvent, "composer.redo", shortcutPlatform)
      || (
        shortcutPlatform !== "darwin"
        && e.ctrlKey
        && !e.metaKey
        && !e.altKey
        && !e.shiftKey
        && e.key.toLowerCase() === "y"
      );
    if (!composing && (undoShortcut || redoShortcut)) {
      const targetDraftKey = activeDraftKeyRef.current;
      const history = editHistoryForDraft(targetDraftKey);
      const current = composerEditSnapshot(targetDraftKey);

      if (undoShortcut) {
        const transaction = history.undo[history.undo.length - 1];
        if (history.undoNativeBarrier) return;
        if (!transaction) return;
        if (!composerEditStateMatches(current, transaction.after)) {
          // A programmatic owner changed state without joining either history.
          // Do not let a stale browser entry mutate that unknown boundary.
          e.preventDefault();
          return;
        }
        e.preventDefault();
        undoComposerEdit(targetDraftKey);
        return;
      }

      const transaction = history.redo[history.redo.length - 1];
      if (history.redoNativeBarrier) return;
      if (!transaction) {
        // A custom edit is a new branch and invalidates native redo entries
        // that the browser cannot see. With no custom history, native redo
        // remains fully browser-owned.
        if (history.undo.length > 0) e.preventDefault();
        return;
      }
      if (!composerEditStateMatches(current, transaction.before)) {
        e.preventDefault();
        return;
      }
      e.preventDefault();
      redoComposerEdit(targetDraftKey);
    }
  };

  // Keydown handler for the past:chats search <input>. The search input is a
  // sibling of the <textarea>, so keyboard events never reach the textarea's
  // onKeyDown. We intercept navigation keys here and delegate to the same
  // menu logic. Regular typing keys (letters, Backspace, etc.) pass through
  // so the user can type a search query.
  const onPastChatSearchKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    const composing = isImeKeyEvent(
      e.nativeEvent,
      pastChatSearchComposingRef.current,
      pastChatSearchLastCompositionEndAt.current,
    );
    if (composerMenuKeyAction(e.nativeEvent, composing) === "handle") {
      e.preventDefault();
      e.stopPropagation();
      if (e.key === "ArrowDown" && count > 0) {
        setActive((i) => (i + 1) % count);
      } else if (e.key === "ArrowUp" && count > 0) {
        setActive((i) => (i - 1 + count) % count);
      } else if (e.key === "Enter" || e.key === "Tab") {
        pickActive();
      } else if (e.key === "Escape") {
        if (menuMode === "pastChats") dismissDirectPastChats();
        else {
          setPastChatQuery("");
          setShowPastChats(false);
          setActive(0);
        }
      }
    }
  };

  // tl2173: same delegation contract as the past:chats search input, pointed
  // at the sessions: panel (the composer textarea never sees these keys).
  const onSessionPointerSearchKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    const composing = isImeKeyEvent(
      e.nativeEvent,
      sessionPointerSearchComposingRef.current,
      sessionPointerSearchLastCompositionEndAt.current,
    );
    if (composerMenuKeyAction(e.nativeEvent, composing) === "handle") {
      e.preventDefault();
      e.stopPropagation();
      if (e.key === "ArrowDown" && count > 0) {
        setActive((i) => (i + 1) % count);
      } else if (e.key === "ArrowUp" && count > 0) {
        setActive((i) => (i - 1 + count) % count);
      } else if (e.key === "Enter" || e.key === "Tab") {
        pickActive();
      } else if (e.key === "Escape") {
        setSessionPointerQuery("");
        setShowSessionPointers(false);
        setActive(0);
      }
    }
  };

  // When the run strip is visible inside a user-resized card, the card grows
  // by the strip's reserved height so the meta row stays fully visible.
  // --composer-height stays in logical card-height space. It may be the saved
  // manual floor or a larger content-derived height; the run-strip reservation
  // remains separate so the live resize writer uses the same coordinate space.
  const waitingPrompt = suspendedByDecision
    ? null
    : pendingApprovalLabel
      ? "approval"
      : pendingAsk
        ? "ask"
        : null;
  // Q1 2026-10-04: ordinary running counts as a strip-visible state again.
  // be45fd729 narrowed the strip to attention states and moved the run
  // readings into the context-ring popover, leaving the composer without any
  // throughput readout (user-reported regression). Following upstream
  // 196dd3bae, the running strip returns and renders the readings inline.
  const readStatusText = readStatusLabel(readStatuses, t);
  const showRunStrip = Boolean(
    (running && !suspendedByDecision) || retry || connecting || waitingPrompt || finishing || runtimeState.unknown ||
    runtimeState.kind === "background_job" || runtimeState.kind === "cancelling" || turnRuntimeState === "stopping" || readStatusText
  );
  useLayoutEffect(() => {
    const strip = composerRunStripRef.current;
    if (!strip) return;
    measureRunStrip();
    if (typeof ResizeObserver !== "function") return;
    const observer = new ResizeObserver(measureRunStrip);
    observer.observe(strip);
    return () => observer.disconnect();
  }, [showRunStrip, runStripExpanded, measureRunStrip]);
  const stripReservation = runStripHeight > 0
    ? Math.max(COMPOSER_RUN_STRIP_RESERVED, runStripHeight)
    : runStripExpanded ? COMPOSER_RUN_STRIP_EXPANDED_RESERVED : COMPOSER_RUN_STRIP_RESERVED;
  const effectiveComposerHeight = composerHeight === null
    ? null
    : resolveComposerContentSizing({
        contentHeight: textareaAutoHeight ?? 0,
        manualLogicalHeight: composerHeight,
        // tl1777：与输入测量共用纵向预算（窗口预算 − 卡外附件区实测占高）。
        // 条在场时卡随预算让位（条+卡总高回归窗口预算），不再把 footer 顶出
        // 中栏网格行（tl1578 形态②同一溢出通道的条高面）。
        maxLogicalHeight: composerBudgetedMaxHeight(),
        // tl1578 修③：与输入测量共用 meta 感知预留（此前裸 58，meta 折行时
        // 卡高比内容矮、卡底内容下溢盖状态栏）。
        reservedHeight: composerReservedHeight(COMPOSER_AUTO_RESERVED_HEIGHT, composerMetaExtraHeight),
      }).logicalHeight;
  const composerCardStyle = effectiveComposerHeight === null
    ? undefined
    : ({
        "--composer-height": `${effectiveComposerHeight}px`,
        "--composer-run-strip-reserved": `${showRunStrip ? stripReservation : 0}px`,
      } as CSSProperties);
  const textareaStyle = !composerResizing && textareaAutoHeight !== null
    ? ({ height: `${textareaAutoHeight}px`, overflowY: textareaAutoOverflow ? "auto" : "hidden" } as CSSProperties)
    : undefined;
  const composerAutoExpanded = composerHeight === null && textareaAutoHeight !== null && textareaAutoHeight > 40;
  // Autosize mode flips overflow-y to auto once content exceeds the max
  // height; the card modifier restores a thin scrollbar for exactly that
  // state so long drafts expose their scrollability (#8494/#8742/#9019).
  const composerAutoOverflow = composerHeight === null && textareaAutoOverflow;
  const composerResizeValue = effectiveComposerHeight ?? clampComposerHeight((textareaAutoHeight ?? 0) + composerReservedHeight(COMPOSER_AUTO_RESERVED_HEIGHT, composerMetaExtraHeight));
  // tl1777r2：卡高写手落定对齐——pointer 拖动手势经 lib/resizeDrag 的
  // createRafResizeUpdater 绕过 React 直写卡片 --composer-height（拖动帧性能
  // 通道）；松手 setComposerHeight 触发的 render 若算出与上一帧 prop 相同的值
  // （长草稿在场时 logicalHeight 不随手动目标变——floor-not-cap 语义
  // logicalHeight=max(手动, 内容+预留)，手动从 360 改到 160 时内容需要
  // 302+58 仍把 logicalHeight 顶回 360），React style diff 判定「无变化」跳过
  // DOM 写入，var 停在手势直写残值（160px）——卡定高残值与 textarea inline
  // 高（302px，内容需要）分裂，overflow:visible + 透明背景输入框把文字伸出
  // 卡底（真浏览器 Edge 探针实测 taBottom 1011 > cardBottom 860，用户复现=
  // 「主动调小高度后长文本输入溢出卡外」）。本 effect 在手势结束与写手值变化
  // 时绕过 diff 强制对齐 DOM var：值异即权威终写、值同则同值幂等；手势中
  // 早退保 liveResize 独占拖动帧写权（layout effect 在 commit 后同步跑，
  // 落定帧无闪烁）。渲染期 style prop 保留（首帧与 SSR 一致性），DOM 终态以
  // 本写手为准；写 DOM 不触发 render，无回环。键盘 resize/双击复位不直写
  // DOM（纯 setState→render diff），本写手对它们只是同值幂等补写。
  useLayoutEffect(() => {
    if (composerResizing) return;
    const card = composerCardRef.current;
    if (!card || effectiveComposerHeight === null) return;
    card.style.setProperty("--composer-height", `${effectiveComposerHeight}px`);
  }, [composerResizing, effectiveComposerHeight]);
  void onSetMode;
  const chooseApprovalMode = (nextMode: ToolApprovalMode) => {
    onSetToolApprovalMode(nextMode);
    requestActiveDraftFrame(focusComposerInput);
  };
  const chooseTaskMode = (nextMode: CollaborationMode) => {
    setContentMenuOpen(false);
    closeIntentMenu(() => {
      if (nextMode !== collaborationMode) onSetCollaborationMode(nextMode);
      requestActiveDraftFrame(focusComposerInput);
    });
  };
  const chooseQualityFloor = (floor: QualityFloor) => {
    if (floor === qualityFloor) return;
    onSetQualityFloor?.(floor);
  };
  const stopGoalMode = () => {
    setContentMenuOpen(false);
    closeIntentMenu(() => {
      onClearGoal();
      requestActiveDraftFrame(focusComposerInput);
    });
  };
  // 任务 465 两维矩阵：徽章只承载第二维（计划/目标）；autopilot 由模式条
  // 第四档呈现，两个维度同开时互不遮蔽。
  const taskModeShortKey = collaborationMode === "plan"
    ? "composer.taskModePlanShort"
    : "composer.taskModeGoalShort";
  const TaskModeIcon = collaborationMode === "plan"
    ? Lightbulb
    : Target;
  const taskModeTriggerLabel = `${t("common.close")} ${t(taskModeShortKey)}`;
  const taskModeTooltipLabel = taskModeTriggerLabel;
  const effortOptions = asArray(effort?.options);
  const effortLabel = (id: string) => id === "auto" ? t("common.auto") : effortOptions.find((option) => option.id === id)?.name || id;
  // Task 301 (user ruling, MiMo): the composer picker joins the four honest
  // tiers from lib/effortTiers.ts (task 254). The wire still carries all
  // eight levels — minimal/xhigh/max/ultra are MiMo compatibility aliases —
  // but this display surface folds them (foldEffortMenu): stored=xhigh shows
  // as high and the aliases are never offered. Wire normalization is
  // untouched.
  // Task 331: folding only applies to the MiMo vocabulary itself — deepseek's
  // disabled/low/high/max (and GLM's enabled/disabled) are honest levels, not
  // aliases, so they pass through with their order intact.
  // Task effortfix2 (A-line P2): the trigger is now the backend's identity
  // mark (EffortInfo.aliasFold, set only by the MiMo capability) rather than
  // a vocabulary shape sniff — honest xhigh/max sets (anthropic-family,
  // luna) can never be folded — and the current level follows the same rule.
  const rawEffortLevels = effort?.options ? effortOptions.map((option) => option.id) : asArray(effort?.levels);
  const aliasFold = Boolean(effort?.aliasFold);
  // tl1925 I4-2: strip any "auto" already in the raw levels before prepending
  // the canonical top-level "auto" option so remote hosts that omit `options`
  // can never produce duplicate "自动" menu items.
  const menuEffortLevels = foldEffortMenu(rawEffortLevels, aliasFold).filter((level) => level !== "auto");
  const effortLevels = (effort?.options || rawEffortLevels.includes("auto"))
    ? ["auto", ...menuEffortLevels]
    : menuEffortLevels;
  const currentEffort = foldEffortCurrent(rawEffortLevels, effort?.current || "auto", aliasFold);
  const defaultEffortLabel = effort?.default
    ? effortLabel(foldEffortCurrent(rawEffortLevels, effort.default, aliasFold))
    : "";
  const effortAutoTitle = defaultEffortLabel ? t("status.effortAutoTitle", { def: defaultEffortLabel }) : undefined;
  const hasEffort = Boolean(effort?.supported && effortLevels.length > 0);
  // tl2319 两态拆分：值级缺失（EffortInfo 整体未推——evict 切回/runtime 重建/
  // hydrate 空窗；远端=首个权威 status 未落）→ 占位恒显，控件不消失，数据到位
  // 填值无布局跳动。后端实证：EffortForTab 恒返回有值对象（entry 解析失败也回
  // supported:false，app_effort.go effortForTabDirect），故 undefined 严格=取数
  // 在飞；supported=false 或词汇空=词汇表级缺失，维持隐藏（zcode
  // ThoughtLevelCycleControl 同款：词汇表缺失才 return null，值缺失显占位）。
  const effortPending = !hasEffort && effort === undefined;
  const chooseEffortLevel = (level: string) => {
    if (level !== currentEffort) onSetEffort(level);
  };
  // Run-strip state machine: retry > waiting-approval > waiting-ask > streaming.
  // Decision surfaces own the "waiting on user" UI; while suspendedByDecision
  // is true we still pause the work clock but do not render a waiting strip.
  const pauseWorkClock = suspendedByDecision || Boolean(waitingPrompt);
  // Decision surfaces hide the whole composer, so mode controls stay disabled.
  // Legacy tests that pass pendingApprovalLabel without suspendedByDecision
  // still keep the approval bar usable mid-prompt.
  const approvalBarDisabled = Boolean(disabled) && !(pendingApprovalLabel && !suspendedByDecision);
  // Waiting on the user is not model work. Approval/ask wait is owned by the
  // per-tab controller (turnWaitAccumMs + promptWaitStartedAt) so background
  // tabs keep accumulating. Composer only tracks local pauses for surfaces the
  // controller does not know about (clear-context, legacy strip tests).
  const controllerTracksWait = typeof promptWaitStartedAt === "number" && promptWaitStartedAt > 0;
  const controllerWaitMs = Math.max(0, turnWaitAccumMs || 0)
    + (controllerTracksWait ? Math.max(0, now - promptWaitStartedAt) : 0);
  const trackLocalPause = pauseWorkClock && !controllerTracksWait;
  const [localWaitAccumMs, setLocalWaitAccumMs] = useState(0);
  // Task 269 B: the collapse-all chevron. Hidden in deep (deep keeps work
  // processes open by design — the button would be a no-op), never disabled
  // while running (running is exactly the pain scenario), and a brief
  // after-click gray-out reads as "already collapsed".
  const experience = useSessionExperience();
  // 任务 463：按钮方向的唯一事实源——transcript 上报的真实折叠状态聚合。
  // 全部折叠时按钮变「展开全部工作过程」+ 向上图标，否则保持原有「收起」。
  const workProcessFoldAggregate = useWorkProcessFoldAggregate();
  const allFoldsCollapsed = workProcessFoldAggregate.allCollapsed;
  // 任务 1082：运行态也能看见「本轮动了什么」——run strip 右侧的轻量汇总
  // （12 工具 · 3 文件 · 1 检索）。数据是 transcript 随折叠状态上报的整轮
  // items（工作过程折叠头的 displayItems 超集，工具计数同源同口径）；零
  // 工具轮返回 null，纯对话不制造噪音。折叠头文案与改动前逐字一致。
  const runTallyLabel = turnTallyLabel(workProcessFoldAggregate.activeItems ?? [], t);
  const foldToggleLabel = allFoldsCollapsed ? t("composer.expandAll") : t("composer.collapseAll");
  const [collapseFlashed, setCollapseFlashed] = useState(false);
  const localPauseSinceRef = useRef<number | null>(null);
  useEffect(() => {
    localPauseSinceRef.current = null;
    setLocalWaitAccumMs(0);
    if (trackLocalPause) localPauseSinceRef.current = Date.now();
    // trackLocalPause is read from the render that changed draft/turn.
    // eslint-disable-next-line react-hooks/exhaustive-deps -- intentional scope-only reset
  }, [draftKey, turnStartAt]);
  useEffect(() => {
    if (trackLocalPause) {
      if (localPauseSinceRef.current == null) localPauseSinceRef.current = Date.now();
      return;
    }
    if (localPauseSinceRef.current == null) return;
    const delta = Date.now() - localPauseSinceRef.current;
    localPauseSinceRef.current = null;
    if (delta > 0) setLocalWaitAccumMs((total) => total + delta);
  }, [trackLocalPause]);
  const localOpenWaitMs = localPauseSinceRef.current != null
    ? Math.max(0, now - localPauseSinceRef.current)
    : 0;
  const waitAccumMs = controllerWaitMs + localWaitAccumMs + localOpenWaitMs;
  // Close menus/popovers while a decision surface owns the footer.
  useEffect(() => {
    if (!suspendedByDecision) return;
    setDismissed(true);
    setContentMenuOpen(false);
    setDirectPastChats(false);
    setShowPastChats(false);
    closeIntentMenu();
  }, [suspendedByDecision, closeIntentMenu]);
  // Live text+reasoning dual-density token estimate for the run-strip TPS fallback.
  // Reads through the live store's own subscription so stream deltas re-render only
  // this component — the controller's bump path stays text-delta-free.
  const subscribeLiveText = useCallback(
    (cb: () => void) => liveStore?.subscribe(tabId, cb) ?? (() => {}),
    [liveStore, tabId],
  );
  const liveTextRawTokens = useSyncExternalStore(
    subscribeLiveText,
    () => {
      const live = liveStore?.getSnapshot(tabId);
      return live
        ? estimateRawTokensFromText(live.text) + estimateRawTokensFromText(live.reasoning)
        : 0;
    },
  );
  const liveModelActiveAt = useSyncExternalStore(
    subscribeLiveText,
    () => liveStore?.getModelActiveAt?.(tabId),
  );
  const turnPhaseLabel = turnPhaseStatusLabel(turnPhase, t);
  // 任务1015：排队态（queued_followup）与 running 可区分——run strip 与
  // placeholder 呈现排队文案，停止按钮/steer 形态保持（turn 真在跑）。
  const queuedFollowup = turnRuntimeState === "queued_followup";
  // 任务1015：长工具链心跳——最后一个 turn 活动事件距现在的秒数（无输出期
  // 也不呈现为静止）。任务1020：lastTurnEventAt 与 now 均为 epoch 毫秒；
  // 缺失/非有限/时钟倒挂/超 24h 时为 null，渲染兜底为「—」，单位错不得
  // 静默呈现为大数（曾出现「最后事件 1792460705s 前」）。
  const heartbeatSeconds = running ? turnHeartbeatSeconds(now, lastTurnEventAt) : null;
  // Run-strip state word (任务1055/G1): the connecting and retry faces come
  // FIRST — retry visibility must not be short-circuited by runtimeState
  // unknown/finishing/cancelling (the "worked N minutes with no explanation"
  // incident). A runtime label only speaks when no network-retry face is live.
  // The local stop intent precedes the throttled runtime projection.
  const runStateText = connecting
    ? t("status.connectingAttempt", { attempt: connecting.attempt })
    : retry
      ? recoveryStatusText(t, retry, now)
      : runtimeState.unknown ? t("runtime.unknown")
        : finishing ? t("runtime.finishing")
          : runtimeState.kind === "cancelling" || stopRunning || turnRuntimeState === "stopping" ? t("status.jobStopping")
            : runtimeState.kind === "background_job" ? t("runtime.background", { count: runtimeState.state?.backgroundJobs ?? 0 })
              : waitingPrompt === "approval" ? t("composer.runWaitingApproval", { tool: pendingApprovalLabel ?? "" })
                : waitingPrompt === "ask" ? t("composer.runWaitingAsk")
                  : queuedFollowup ? t("composer.queuedStrip") : null;
  const runLabel = readStatusText || runStateText || (running && !suspendedByDecision
    ? (currentToolLabel ? t("composer.executingTool", { tool: currentToolLabel }) : turnPhaseLabel)
    : null);
  // Only the visible row ticks. The live region follows state transitions.
  const lastActivity = !runStateText && !readStatusText && running && lastTurnEventAt
    ? (heartbeatSeconds != null ? t("composer.lastEventAgo", { n: formatRelativeAgeLabel(heartbeatSeconds, t) }) : "—")
    : null;
  const announcement = !readStatusText && !connecting && retry ? recoveryStatusText(t, retry) : runLabel;
  const runStripWarning = readStatusText
    ? Object.values(readStatuses ?? {}).some((status) => status.active && isPausedRead(status))
    : !connecting && Boolean(retry || runtimeState.unknown || (!finishing && (runtimeState.kind === "cancelling" || stopRunning || turnRuntimeState === "stopping")));
  const runMetrics = turnStartAt && (running || turnDoneAt)
    ? (() => {
        const metricsNow = turnDoneAt || now;
        const elapsedMs = Math.max(0, metricsNow - turnStartAt - (turnDoneAt ? lastTurnWaitAccumMs ?? waitAccumMs : waitAccumMs));
        const usageTokens = turnTokens ?? 0;
        // Include streaming tool-call args in the estimate so TPS stays
        // meaningful while the model streams a write_file / long tool body.
        // Tool-call deviation caliber (tl1913): provider billing templates add
        // ~40-60 tokens (1 tool) / ~70-80 tokens (2 tools) server-side; we count
        // streamed arg chars without fabricating template overhead and disclose
        // this in composer.runStripEstimateHint.
        const usageEstBaseline = turnOutputEstAtUsage !== undefined
          ? turnOutputEstAtUsage
          : estimateRawTokensFromChars(turnOutputCharsAtUsage ?? 0);
        const inFlightRawTokens = Math.max(0, liveTextRawTokens - usageEstBaseline)
          + estimateRawTokensFromChars(turnArgChars ?? 0);
        // tl1911/tl1913 唯一真相源：双密度折算只经 lib/tokenEstimate（禁裸 `/ 4`）。
        const estimatedChars = !turnDoneAt ? roundEstimatedTokens(inFlightRawTokens)
          : Math.max(0, (lastTurnOutputTokens ?? turnOutputTokens ?? 0) - (turnOutputTokens ?? 0));
        const liveTokens = usageTokens + estimatedChars;
        const outTok: number = (turnOutputTokens ?? 0) + estimatedChars;
        const modelActiveAt = liveModelActiveAt ?? turnModelActiveAt;
        const modelElapsedMs = Math.max(0, turnModelActiveMs + (modelActiveAt && modelActiveAt > 0 ? Math.max(0, metricsNow - modelActiveAt) : 0));
        const tps = outTok > 0 && modelElapsedMs >= 500 ? Math.round(outTok / (modelElapsedMs / 1000)) : null;
        // tl1911 契约 C1：在飞 = 估算（~）；结算后仅当收尾含估算成分
        // （lastTurnOutputEstimated）才保留 ~，usage 全量校准的结算面为裸真值。
        const estimatedFace = !turnDoneAt || lastTurnOutputEstimated;
        const mark = estimatedFace ? "~" : "";
        return { elapsed: fmtElapsed(elapsedMs, t), tokens: liveTokens > 0 ? `${mark}${formatTokens(liveTokens)} ${t("status.tokens")}` : null, tps: tps !== null ? `${mark}${tps} tokens/s` : null };
      })()
    : null;
  const submitEmpty = !text.trim() && attachments.length === 0 && workspaceRefs.length === 0 &&
    !invocations.some((invocation) => invocation.command.kind === "skill");
  const receipt = guidanceCompose ? undefined : pendingFollowup;
  const waiting = receipt || guidanceCompose ? undefined : draftWait;
  const submitGate = pendingPaste > 0 || disabled || (!running && submitDisabled) || readOnly || Boolean(waiting);
  const submitBlocked = submitting || (receipt ? Boolean(receiptUnavailable) : submitGate || (submitEmpty && !(goalModeOn && !activeGoal)));
  const plainSend = !running && !submitting && !pendingFollowup && !guidanceCompose && !submitGate;
  useLayoutEffect(() => {
    reportBootComposer(bootSurface, !composerInputDisabled && !suspendedByDecision,
      plainSend, !submitBlocked && !submitEmpty);
  }, [bootSurface, composerInputDisabled, suspendedByDecision, plainSend, submitBlocked, submitEmpty]);
  // The hint must cover every refusal, not just the idle one: a read-only channel tab
  // is refused while a turn runs too, and staying silent there reads as "sending is not
  // supported" (reported 2026-09-15). Read-only wins because it explains the tab, not
  // the moment.
  const submitUnavailableHint = receipt ? undefined : readOnly
    ? (readOnlyNotice || t("composer.readOnlyChannel"))
    : !running && submitDisabled
      ? submitDisabledReason
      : undefined;
  const previousInterrupted = !running && runtimeState.known &&
    (runtimeState.state?.turnStatus === "interrupted" || runtimeState.state?.turnStatus === "recovery_required");
  const submitStatus = receipt ? [draftWait, t(receiptUnavailable ? "composer.receiptUnavailable" : "composer.receiptOnly")].filter(Boolean).join(" ")
    : waiting || (previousInterrupted && !guidanceCompose && !submitGate ? t("composer.previousInterrupted") : undefined);
  const submitLabel = guidanceCompose ? t("common.save")
    : receipt ? t("runtime.checkReceipt")
    : waiting ? t(turnUnconfirmed ? "composer.waitForConfirmation" : "composer.waitForStop")
    : t(running ? "composer.queueGuidance" : "composer.send");
  // tl2586-r1（1259 装机打回）：六态文案离开按钮本体，全部走 Tooltip 悬浮卡片。
  // 卡片主行仍按 r0 语义选择——可执行时是「动作（快捷键）」，不可执行时是原因
  // 文案（只读/禁用/等待/回执不可用，不悬空承诺快捷键）；status 说明（未确认/
  // 回执/已中断）并入卡片第二行。submitTooltipText 是同一内容的纯文本版，
  // 供 aria-description（读屏拿到的信息与卡片逐字一致）。
  const submitActionLine = t("composer.actionShortcut", { action: submitLabel, combo: sendComboLabel });
  const submitTooltipHead = submitUnavailableHint || waiting || (receipt && receiptUnavailable
    ? t("composer.receiptUnavailable") : submitActionLine);
  const submitTooltipTail = !submitUnavailableHint && !waiting && !(receipt && receiptUnavailable)
    ? submitStatus : undefined;
  const submitTooltipText = submitTooltipTail ? `${submitTooltipHead} ${submitTooltipTail}` : submitTooltipHead;
  const submitTooltip: ReactNode = submitTooltipTail
    ? (<span className="composer-submit-tip">
        <span className="composer-submit-tip__action">{submitTooltipHead}</span>
        <span className="composer-submit-tip__note">{submitTooltipTail}</span>
      </span>)
    : submitTooltipHead;
  const composerPlaceholder = readOnly
    ? (readOnlyNotice || t("composer.readOnlyChannel"))
    : waiting || receipt ? submitLabel
    : disabled
      ? t("common.loading")
      : queuedFollowup
        ? t("composer.queuedPlaceholder")
        : running
          ? t("composer.steerPlaceholder", { combo: sendComboLabel })
          : goalModeOn && !activeGoal
            ? t("composer.goalInputPlaceholder")
            : planModeOn
              ? t("composer.planInputPlaceholder")
              : t("composer.placeholder");
  const hasRunDetails = Boolean(runMetrics?.tps || runMetrics?.tokens || runTallyLabel);
  const composerMetaClass = [
    "composer-meta composer-meta--unified",
    hasEffort ? "composer-meta--has-effort" : "composer-meta--no-effort",
    // tl1508 修①：折两行实测形态（measureComposerMetaWrap 以 offsetHeight 判定）
    // ——CSS 侧只做第二行右对齐（模型组 margin-left:auto），不改条目宽度。
    metaTworow ? "composer-meta--tworow" : "",
  ].filter(Boolean).join(" ");

  const inputSelection = getInputSelection();
  const hasInputSelection = inputSelection.from !== inputSelection.to;
  // Platform-correct hint: ⌘ on macOS, Ctrl elsewhere — same formatter the
  // shortcut settings UI uses.
  const editMenuShortcut = (key: string) =>
    formatShortcutCombo(
      shortcutPlatform === "darwin" ? { key, meta: true } : { key, ctrl: true },
      shortcutPlatform,
    );
  const inputMenuItems: ContextMenuItem[] = [
    {
      key: "undo",
      label: t("shortcuts.action.composerUndo"),
      shortcut: undoComboLabel,
      disabled: disabled || !canUndoComposerEdit(activeDraftKeyRef.current),
      onSelect: () => {
        setInputMenuPoint(null);
        undoComposerEdit(activeDraftKeyRef.current);
      },
    },
    {
      key: "redo",
      label: t("shortcuts.action.composerRedo"),
      shortcut: redoComboLabel,
      disabled: disabled || !canRedoComposerEdit(activeDraftKeyRef.current),
      onSelect: () => {
        setInputMenuPoint(null);
        redoComposerEdit(activeDraftKeyRef.current);
      },
    },
    {
      type: "separator",
      key: "edit-history-separator",
    },
    {
      key: "cut",
      label: t("common.cut"),
      shortcut: editMenuShortcut("x"),
      disabled: disabled || !hasInputSelection,
      onSelect: () => void copyComposerSelection(true),
    },
    {
      key: "copy",
      label: t("common.copy"),
      shortcut: editMenuShortcut("c"),
      disabled: !hasInputSelection,
      onSelect: () => void copyComposerSelection(),
    },
    {
      key: "paste",
      label: t("common.paste"),
      shortcut: editMenuShortcut("v"),
      disabled,
      onSelect: () => void pasteIntoComposer(),
    },
    {
      key: "select-all",
      label: t("common.selectAll"),
      shortcut: editMenuShortcut("a"),
      disabled: text.length === 0,
      onSelect: selectAllComposerText,
    },
  ];

  return (
    <>
    <div
      ref={composerWrapRef}
      className={[
        "composer-wrap",
        decisionPending ? "composer-wrap--decision-pending" : "",
      ].filter(Boolean).join(" ")}
      style={attachmentInputEnabled ? { "--wails-drop-target": "drop" } as CSSProperties : undefined}
      onDropCapture={onFileDropCapture}
    >
      <input
        ref={fileInputRef}
        className="composer-content-file-input"
        type="file"
        multiple
        disabled={!attachmentInputEnabled}
        tabIndex={-1}
        aria-hidden="true"
        onChange={(event) => {
          const files = Array.from(event.currentTarget.files ?? []);
          event.currentTarget.value = "";
          if (files.length > 0) attachFiles(files);
          requestActiveDraftFrame(() => taRef.current?.focus());
        }}
      />
      <AnchoredPopover
        // Task 594: the popover stays reachable mid-turn — pure text inserts
        // (quick commands, @/#/ triggers) must stay available while running;
        // per-item gates own the rest instead of a blanket close.
        open={(contentMenuOpen || intentMenuOpen) && !disabled && !readOnly}
        anchorRef={contentMenuOpen ? contentMenuAnchorRef : intentMenuAnchorRef}
        onClose={() => { setContentMenuOpen(false); closeIntentMenu(); }}
        className="composer-access-menu composer-content-menu composer-intent-menu composer-menu-surface"
        align="start"
      >
        <ComposerContentMenuActions
          attachmentInputEnabled={attachmentInputEnabled}
          textPresent={text.trim().length > 0}
          onChooseAttachment={chooseAttachmentFiles}
          onInsertTrigger={insertContentTrigger}
          quickCommands={enabledQuickCommands}
          onChooseQuickCommand={onInsertQuickCommand ? (text) => {
            onInsertQuickCommand(text);
            setContentMenuOpen(false);
            closeIntentMenu();
            requestActiveDraftFrame(focusComposerInput);
          } : undefined}
          // Task 721: handing over to the manager dialog closes the whole
          // popover — the dialog is a portal above the composer, and leaving
          // the menu open behind its backdrop would just be visual noise.
          onManageQuickCommands={onManageQuickCommands ? () => {
            setContentMenuOpen(false);
            closeIntentMenu();
            onManageQuickCommands();
          } : undefined}
        />
        <div
          className="composer-access-menu__section"
          role="menu"
          aria-label={t("composer.intentMenuTitle")}
        >
          <div className="composer-access-menu__label">{t("composer.intentMenuTitle")}</div>
          <button
            type="button"
            role="menuitemradio"
            aria-checked={planModeOn}
            className={`composer-access-menu__item composer-intent-menu__item${planModeOn ? " composer-access-menu__item--active" : ""}`}
            onClick={() => chooseTaskMode(planModeOn ? "normal" : "plan")}
            disabled={disabled || running}
            title={running ? t("composer.runningGateHint") : undefined}
          >
            <List size={16} />
            <span className="composer-access-menu__copy">
              <span className="composer-access-menu__title">{t("composer.taskModePlan")}</span>
            </span>
            {planModeOn && <Check className="composer-intent-menu__check" size={16} aria-hidden="true" />}
          </button>
          <button
            type="button"
            role="menuitemradio"
            aria-checked={goalModeOn}
            className={`composer-access-menu__item composer-intent-menu__item${goalModeOn ? " composer-access-menu__item--active" : ""}`}
            onClick={() => chooseTaskMode(goalModeOn && !activeGoal ? "normal" : "goal")}
            disabled={disabled || running}
            title={running ? t("composer.runningGateHint") : (activeGoal || undefined)}
          >
            <Target size={16} />
            <span className="composer-access-menu__copy">
              <span className="composer-access-menu__title">{t("composer.taskModeGoal")}</span>
            </span>
            {goalModeOn && <Check className="composer-intent-menu__check" size={16} aria-hidden="true" />}
          </button>
          {/* 任务 465 两维矩阵：autopilot 移入模式条第四档（第一维），执行方式
              菜单只承载第二维（计划/目标）。原菜单 autopilot 项的关闭路径走
              "normal" 档，两维独立后不再关旗，故整个入口撤出避免静默失效。 */}
            {goalModeOn && activeGoal && (
            <div className="composer-intent-menu__goal-actions">
              <div className="composer-intent-menu__goal-runtime">
                {goalRuntime && (
                  <span className="composer-intent-menu__goal-runtime-line">
                    {t("composer.goalRuntimeLine", {
                      turnsUsed: goalRuntime.turnsUsed,
                      tokensUsed: formatTokens(goalRuntime.tokensUsed),
                      requestsUsed: goalRuntime.requestsUsed ?? 0,
                      workTime: formatGoalWorkTime(goalRuntime.workDurationMs, t),
                    })}
                  </span>
                )}
                {goalStatus === "blocked" && !goalRuntime?.stopCause && (
                  <span className="composer-intent-menu__goal-runtime-line composer-intent-menu__goal-runtime-line--blocked">
                    {t("composer.goalBlocked")}
                  </span>
                )}
                {goalStatus === "blocked" && goalRuntime?.stopCause && (
                  <span className="composer-intent-menu__goal-runtime-line composer-intent-menu__goal-runtime-line--paused">
                    {t("composer.goalPaused")}
                    {goalRuntime.lastReason ? ` — ${goalRuntime.lastReason}` : ""}
                  </span>
                )}
              </div>
              {goalStatus === "blocked" ? (
                <button
                  type="button"
                  className="composer-intent-menu__stop"
                  onClick={onResumeGoal}
                  disabled={disabled}
                >
                  {t("composer.taskModeResumeGoal")}
                </button>
              ) : (
                <button
                  type="button"
                  className="composer-intent-menu__stop"
                  onClick={onPauseGoal}
                  disabled={disabled || running}
                >
                  {t("composer.taskModePauseGoal")}
                </button>
              )}
              <button
                type="button"
                className="composer-intent-menu__stop"
                onClick={stopGoalMode}
                disabled={disabled || running}
              >
                {t("composer.taskModeStopGoal")}
              </button>
            </div>
          )}
        </div>
        <div className="composer-access-menu__section" role="menu" aria-label={t("composer.qualityFloor")} data-inferred={floorInferred || undefined}>
          <div className="composer-access-menu__label">{t("composer.qualityFloor")}</div>
            <button type="button" role="menuitemcheckbox"
              aria-checked={qualityFloor === "delivery"}
              className={`composer-access-menu__item${qualityFloor === "delivery" ? " composer-access-menu__item--active" : ""}`}
              disabled={approvalBarDisabled || !onSetQualityFloor}
              onClick={() => { chooseQualityFloor(qualityFloor === "delivery" ? "standard" : "delivery"); setContentMenuOpen(false); closeIntentMenu(); }}>
              <ShieldCheck size={18} aria-hidden="true" />
              <span className="composer-access-menu__copy"><span className="composer-access-menu__title">{t("composer.qualityFloorDelivery")}</span></span>
              {qualityFloor === "delivery" && <Check size={14} aria-hidden="true" />}
            </button>
        </div>
      </AnchoredPopover>
      {menuMode === "slash" && (
        <SlashMenu
          items={slashMatches}
          activeIndex={active}
          onPick={pickCommand}
          onHover={setActive}
          isDisabled={slashCommandDisabled}
          disabledReason={t("slash.startOnly")}
        />
      )}
      {menuMode === "slasharg" && argRes && (
        <ArgMenu items={argRes.items} activeIndex={active} onPick={pickArg} onHover={setActive} />
      )}
      {menuMode === "quickCommands" && (
        <QuickCommandMenu
          items={quickCommandMatches}
          activeIndex={active}
          onPick={pickQuickCommandToken}
          onHover={setActive}
        />
      )}
      {(menuMode === "at" || menuMode === "pastChats") && (
        showSessionPointers ? (
          // tl2173: sessions: sub-panel — address-book roster, pointer-only picks.
          // Same skeleton as the past:chats panel (search box, keyboard nav via
          // active index, hover preview); rows never read session content.
          <div className="slashmenu" role="listbox">
            {loadingSessionPointers ? (
              <div className="slashmenu__item slashmenu__item--empty">
                <span className="slashmenu__name">{t("composer.sessionPointersLoading")}</span>
              </div>
            ) : sessionPointerRows.length === 0 ? (
              <div className="slashmenu__item slashmenu__item--empty">
                <span className="slashmenu__name">{t("composer.sessionPointersEmpty")}</span>
              </div>
            ) : (
              <>
                <div className="slashmenu__item slashmenu__item--search" onMouseDown={(ev) => ev.preventDefault()}>
                  <Search size={13} className="filemenu__icon" />
                  <input
                    className="slashmenu__search"
                    type="text"
                    placeholder={t("composer.sessionPointersSearch")}
                    value={sessionPointerQuery}
                    // @-flow only (no inline token): focus lives in the search
                    // box, same contract as the past:chats @-subpanel.
                    autoFocus
                    onChange={(ev) => {
                      setSessionPointerQuery(ev.target.value);
                      setActive(0);
                    }}
                    onCompositionStart={() => {
                      sessionPointerSearchComposingRef.current = true;
                    }}
                    onCompositionEnd={() => {
                      sessionPointerSearchComposingRef.current = false;
                      sessionPointerSearchLastCompositionEndAt.current = Date.now();
                    }}
                    onBlur={() => {
                      sessionPointerSearchComposingRef.current = false;
                    }}
                    onKeyDown={onSessionPointerSearchKeyDown}
                  />
                </div>
                {filteredSessionPointers.length === 0 ? (
                  <div className="slashmenu__item slashmenu__item--empty">
                    <span className="slashmenu__name">{t("composer.sessionPointersNoMatches")}</span>
                  </div>
                ) : (
                  filteredSessionPointers.map((row, i) => {
                    const shortId = shortContactId(row.contactId);
                    const statusLabel = row.open === undefined
                      ? ""
                      : row.open ? t("composer.sessionPointerStatusOpen") : t("composer.sessionPointerStatusClosed");
                    const tooltipLabel = (
                      <div className="past-chat-hover">
                        <div className="past-chat-hover__title">{row.title}</div>
                        {row.purpose && (
                          <div className="past-chat-hover__preview">{truncatePreview(row.purpose, 120)}</div>
                        )}
                        <div className="past-chat-hover__path">contact_id: {row.contactId}{row.topicId ? ` · topic_id: ${row.topicId}` : ""}</div>
                      </div>
                    );
                    return (
                      <Tooltip key={row.contactId} block label={tooltipLabel}>
                        <button
                          className={`slashmenu__item ${i === active ? "slashmenu__item--active" : ""}`}
                          onMouseDown={(ev) => {
                            ev.preventDefault();
                            pickSessionPointer(row);
                          }}
                          onMouseMove={() => setActive(i)}
                        >
                          <Users size={13} className="filemenu__icon" />
                          <span className="slashmenu__name slashmenu__name--file">
                            {row.title}
                            {statusLabel ? ` (${statusLabel})` : ""}
                            {shortId ? ` · ${shortId}` : ""}
                          </span>
                        </button>
                      </Tooltip>
                    );
                  })
                )}
              </>
            )}
            <button
              className="slashmenu__item slashmenu__item--back"
              onMouseDown={(ev) => {
                ev.preventDefault();
                setSessionPointerQuery("");
                setShowSessionPointers(false);
                setActive(0);
              }}
            >
              <span className="slashmenu__name">{t("composer.backToFiles")}</span>
            </button>
          </div>
        ) : showPastChats ? (
          <div className="slashmenu" role="listbox">
            {loadingPastChats ? (
              <div className="slashmenu__item slashmenu__item--empty">
                <span className="slashmenu__name">{t("composer.pastChatsLoading")}</span>
              </div>
            ) : pastChats.length === 0 ? (
              <div className="slashmenu__item slashmenu__item--empty">
                <span className="slashmenu__name">{t("composer.pastChatsEmpty")}</span>
              </div>
            ) : (
              <>
                <div className="slashmenu__item slashmenu__item--search" onMouseDown={(ev) => ev.preventDefault()}>
                  <Search size={13} className="filemenu__icon" />
                  <input
                    className="slashmenu__search"
                    type="text"
                    placeholder={t("composer.pastChatsSearch")}
                    value={pastChatQuery}
                    // In the token-driven flows (typed "#" or the content-menu
                    // action) focus must stay in the composer: typing there
                    // extends the token and filters the list, and stealing
                    // focus mid-word hijacks ordinary "#123" text. Only the
                    // @-flow subpanel, which has no composer token to type
                    // into, moves focus here.
                    autoFocus={!directPastChats}
                    onChange={(ev) => {
                      setPastChatQuery(ev.target.value);
                      setActive(0);
                    }}
                    onCompositionStart={() => {
                      pastChatSearchComposingRef.current = true;
                    }}
                    onCompositionEnd={() => {
                      pastChatSearchComposingRef.current = false;
                      pastChatSearchLastCompositionEndAt.current = Date.now();
                    }}
                    onBlur={() => {
                      pastChatSearchComposingRef.current = false;
                    }}
                    onKeyDown={onPastChatSearchKeyDown}
                  />
                </div>
                {filteredPastChats.length === 0 ? (
                  <div className="slashmenu__item slashmenu__item--empty">
                    <span className="slashmenu__name">{t("composer.pastChatsNoMatches")}</span>
                  </div>
                ) : (
                  filteredPastChats.map((session, i) => {
                    // Hover preview stays on SessionMeta and never reads the transcript.
                    const turnsLabel = sessionTurnsLabel(session, t);
                    const ts = session.lastActivityAt || session.modTime || session.createdAt;
                    const preview = truncatePreview(session.preview);
                    const pathText = session.workspaceRoot || session.path;
                    const tooltipLabel =
                      turnsLabel || ts || preview || pathText ? (
                        <div className="past-chat-hover">
                          <div className="past-chat-hover__title">{pastChatTitle(session)}</div>
                          {preview && <div className="past-chat-hover__preview">{preview}</div>}
                          {(turnsLabel || ts) && (
                            <div className="past-chat-hover__meta">
                              {turnsLabel && <span>{turnsLabel}</span>}
                              {ts && <span>· {fmtSessionTime(ts)}</span>}
                            </div>
                          )}
                          {pathText && <div className="past-chat-hover__path">{pathText}</div>}
                        </div>
                      ) : null;
                    return (
                      <Tooltip key={session.path} block label={tooltipLabel}>
                        <button
                          className={`slashmenu__item ${i === active ? "slashmenu__item--active" : ""}`}
                          onMouseDown={(ev) => {
                            ev.preventDefault();
                            pickSession(session);
                          }}
                          onMouseMove={() => setActive(i)}
                        >
                          <MessageSquare size={13} className="filemenu__icon" />
                          <span className="slashmenu__name slashmenu__name--file">
                            {pastChatTitle(session)}
                            {turnsLabel ? ` (${turnsLabel})` : ""}
                          </span>
                        </button>
                      </Tooltip>
                    );
                  })
                )}
              </>
            )}
            <button
              className="slashmenu__item slashmenu__item--back"
              onMouseDown={(ev) => {
                ev.preventDefault();
                if (menuMode === "pastChats") dismissDirectPastChats();
                else {
                  setPastChatQuery("");
                  setShowPastChats(false);
                  setActive(0);
                }
              }}
            >
              <span className="slashmenu__name">
                {menuMode === "pastChats" ? t("composer.contentCloseSessions") : t("composer.backToFiles")}
              </span>
            </button>
          </div>
        ) : menuMode === "at" && atMenuItems.length === 0 && atDir !== "" ? (
          // tl2214 R2: a directory-form @token (@D:\ , @D:\1.workspace\) with
          // zero entries shows a reason line instead of an empty panel (空列表
          // 禁止静默). Bare-name search (@foo) keeps its existing no-panel
          // behavior untouched — the atDir check is what separates the two.
          <div className="slashmenu" role="listbox">
            <div className="slashmenu__item slashmenu__item--empty">
              <Folder size={13} className="filemenu__icon filemenu__icon--dir" />
              <span className="slashmenu__name">{t("composer.atDirEmptyEntries", { dir: atDir })}</span>
            </div>
          </div>
        ) : menuMode === "at" ? (
          <VirtualMenu
            items={atMenuItems}
            activeIndex={active}
            itemKey={atMenuItemKey}
            renderItem={(it, i) =>
              it.kind === "pastChats" ? (
                <button
                  className={`slashmenu__item${i === active ? " slashmenu__item--active" : ""}`}
                  onMouseDown={(ev) => {
                    ev.preventDefault();
                    void openPastChats();
                  }}
                  onMouseMove={() => setActive(i)}
                >
                  <MessageSquare size={13} className="filemenu__icon" />
                  <span className="slashmenu__name">{PAST_CHATS_MENU_ITEM}</span>
                </button>
              ) : it.kind === "sessionPointers" ? (
                <button
                  className={`slashmenu__item${i === active ? " slashmenu__item--active" : ""}`}
                  onMouseDown={(ev) => {
                    ev.preventDefault();
                    void openSessionPointers();
                  }}
                  onMouseMove={() => setActive(i)}
                >
                  <Users size={13} className="filemenu__icon" />
                  <span className="slashmenu__name">{SESSION_POINTERS_MENU_ITEM}</span>
                </button>
              ) : (
                <button
                  role="option"
                  aria-selected={i === active}
                  className={`slashmenu__item ${i === active ? "slashmenu__item--active" : ""}`}
                  onMouseDown={(ev) => {
                    ev.preventDefault();
                    pickEntry(it.entry);
                  }}
                  onMouseMove={() => setActive(i)}
                >
                  {it.entry.isDir ? (
                    <Folder size={13} className="filemenu__icon filemenu__icon--dir" />
                  ) : (
                    <FileText size={13} className="filemenu__icon" />
                  )}
                  <span className="slashmenu__name slashmenu__name--file">
                    {dirEntryMenuLabel(it.entry)}
                    {it.entry.isDir ? "/" : ""}
                  </span>
                </button>
              )
            }
          />
        ) : null
      )}
      {parkedStartupDraftKeys.includes(draftKey) && (
        <div className={`composer-guidance-edit-banner composer-parked-draft-banner`} role="status" aria-live="polite">
          <span className="composer-guidance-edit-banner__label">
            {t("composer.parkedStartupDraftBanner")}
          </span>
          <button
            className="composer-guidance-edit-banner__cancel"
            type="button"
            onClick={reclaimParkedStartupDraft}
          >
            {t("composer.parkedDraftReclaim")}
          </button>
          <button
            className="composer-guidance-edit-banner__cancel"
            type="button"
            onClick={discardParkedStartupDraft}
          >
            {t("composer.parkedDraftDiscard")}
          </button>
        </div>
      )}
      {guidanceCompose && (
        <div className="composer-guidance-edit-banner" role="status" aria-live="polite">
          <span className="composer-guidance-edit-banner__label">
            {t("composer.guidanceEditingBanner", { n: Math.max(1, pendingGuidance.findIndex((queued) => queued.id === guidanceCompose.id) + 1) })}
          </span>
          <button
            className="composer-guidance-edit-banner__cancel"
            type="button"
            onClick={cancelGuidanceCompose}
          >
            {t("composer.guidanceCancelEdit")}
          </button>
        </div>
      )}
      {cascadeWaitActive && (
        // tl2671: guidance-banner class reused verbatim (same strip shape, zero new CSS); testid = harness handle.
        // tl2681: the delegate tab's cancel entry — same strip, existing stop path, composer.stop label (no new keys).
        <div className="composer-guidance-edit-banner" role="status" aria-live="polite" data-testid="composer-cascade-wait-banner">
          <span className="composer-guidance-edit-banner__label">
            {t("composer.cascadeWaitBanner", { elapsed: cascadeWaitElapsedText })}
          </span>
          <button
            className="composer-guidance-edit-banner__cancel"
            type="button"
            onClick={() => void handleCancel()}
            disabled={isStopSettling()}
          >
            {t("composer.stop")}
          </button>
        </div>
      )}
      {pendingGuidance.length > 0 && (
        <Suspense fallback={null}>
          <ComposerGuidanceShelf
            recovery={pendingGuidance[0]?.paused && !pendingGuidance.some((item) => guidanceIsInFlight(item.state)) ? {
              draftKey,
              tabId: tabId || "",
              count: pendingGuidance[0].recoveredCount || pendingGuidance.length,
              recovered: Boolean(pendingGuidance[0].recoveredCount),
            } : null}
            recoveryDisabled={Boolean(disabled || readOnly)}
            items={pendingGuidance}
            expanded={guidanceExpanded}
            running={running}
            disabled={Boolean(disabled)}
            readOnly={readOnly}
            sendingId={guidanceSendingId}
            editingId={guidanceCompose?.id ?? null}
            unreadMailCount={guidanceUnread}
            selectMode={guidanceSelectMode}
            selectedIds={guidanceSelectedIds}
            onToggleSelectMode={toggleGuidanceSelectMode}
            onToggleSelect={toggleGuidanceSelect}
            onToggleSelectAll={toggleGuidanceSelectAll}
            onBatchSend={(batch) => void batchSendGuidance(batch)}
            onBatchDismiss={(batch) => void batchDismissGuidance(batch)}
            onMove={(item, toIndex) => void moveGuidance(item, toIndex)}
            onReview={() => setGuidanceExpanded(true)}
            onRecoveryResumed={() => setGuidanceRetryNonce((value) => value + 1)}
            onRecoveryError={(error) => showToast(formatInboxError(error, locale), "warn")}
            onToggleExpanded={() => setGuidanceExpanded((value) => !value)}
            onSend={(item) => void sendQueuedGuidance(item)}
            onDismiss={(item) => void dismissQueuedGuidance(item)}
            onMergeNext={collabGuidanceMergeEnabled ? (item) => void mergeQueuedGuidance(item) : undefined}
            mergeMode={inboxMergeMode}
            onEdit={(item) => void beginGuidanceCompose(item)}
            onPreviewText={(item) => readGuidancePreview(item)}
          />
        </Suspense>
      )}
      <ComposerPinnedFilesShelf tabId={tabId || ""} pinnedFiles={pinnedFiles} />
      {hasContextArea && (
        <div className="composer-context" aria-label={t("composer.contextItems")} ref={composerContextRef}>
          {sortComposerAttachments(attachments).map((a) => {
            const imageOnly = Boolean(a.previewUrl) && attachments.every((item) => item.previewUrl) && workspaceRefs.length === 0 && sessionRefs.length === 0;
            return (
              <ComposerContextCard
                key={a.path}
                variant="attachment"
                tooltipLabel={a.previewUrl ? `${t("imageViewer.clickToPreview")} — ${a.path}` : a.path}
                removeLabel={t("composer.removeImage")}
                onRemove={() => removeAttachment(a.path)}
                previewUrl={a.previewUrl}
                onImageClick={a.previewUrl ? () => openComposerImageViewer(a.previewUrl!, attachmentName(a)) : undefined}
                imageOnly={imageOnly}
                name={attachmentName(a)}
                meta={attachmentExt(attachmentName(a)) || t("msg.fileAttachment")}
              />
            );
          })}
          {workspaceRefs.map((ref) => (
            <ComposerContextCard
              key={workspaceReferenceKey(ref)}
              variant="workspace"
              tooltipLabel={ref.displayPath ? formatWorkspaceReference(ref.displayPath, ref.isDir) : formatWorkspaceReference(ref.path, ref.isDir)}
              removeLabel={t("composer.removeReference")}
              onRemove={() => removeWorkspaceReference(ref)}
              folder={Boolean(ref.isDir)}
              label={ref.isDir ? `${baseName(ref.displayPath || ref.path)}/` : baseName(ref.displayPath || ref.path)}
            />
          ))}
          {sessionRefs.map((ref) => (
            <div
              className="composer-context__item composer-context__item--session"
              key={ref.path}
            >
              <Tooltip label={ref.preview || ref.title}>
                <span className="composer-context__label">
                  <MessageSquare size={15} />
                  <span>
                    {ref.title}
                    {sessionTurnsLabel(ref, t) ? ` (${sessionTurnsLabel(ref, t)})` : ""}
                  </span>
                </span>
              </Tooltip>
              <Tooltip label={t("composer.removeSessionReference")}>
                <button
                  type="button"
                  onClick={() => removeSessionRef(ref.path)}
                >
                  <X size={13} />
                </button>
              </Tooltip>
            </div>
          ))}
          {sessionPointers.map((ref) => {
            // tl2409（R4）：卡片升级为编号引用形态——{N} + 类型图标 + 标题 +
            // 后果副标题，悬停显示 id；移除走 R7 三选一。
            const kind = referenceEntryKindOf(ref);
            const slotValue = Number.isInteger(ref.slot) && (ref.slot ?? 0) > 0 ? (ref.slot as number) : null;
            const entryIcon = kind === "session" ? Users : kind === "topicGroup" ? Folder : kind === "project" ? FolderOpen : FolderInput;
            const identityLabel = kind === "session"
              ? `contact_id: ${ref.contactId}${ref.topicId ? ` · topic_id: ${ref.topicId}` : ""}`
              : `${ref.refId ?? ref.groupId ?? ""}${ref.projectName ? ` · ${ref.projectName}` : ""}`;
            const removePrompt = pointerRemovePrompt && pointerRemovePrompt.key === referenceEntryKey(ref) ? pointerRemovePrompt : null;
            return (
              <div
                className="composer-context__item composer-context__item--session"
                key={referenceEntryKey(ref)}
              >
                <Tooltip label={identityLabel}>
                  <span className="composer-context__label">
                    {slotValue !== null && <span className="composer-context__slot">{`{${slotValue}}`}</span>}
                    {(() => { const Icon = entryIcon; return <Icon size={15} />; })()}
                    <span>{ref.title}</span>
                    <span className="composer-context__meta">{t("composer.referenceCardAddressSubtitle")}</span>
                  </span>
                </Tooltip>
                <Tooltip label={t("composer.removeSessionPointer")}>
                  <button
                    type="button"
                    onClick={() => beginReferenceRemove(ref)}
                  >
                    <X size={13} />
                  </button>
                </Tooltip>
                {removePrompt && (
                  <div className="composer-context__remove-actions" role="group" aria-label={t("composer.removeSessionPointer")}>
                    <button
                      type="button"
                      onClick={() => removeReferenceEntry(ref, "entryAndText")}
                    >
                      {t("composer.referenceRemoveWithBody", { count: removePrompt.count })}
                    </button>
                    <button
                      type="button"
                      onClick={() => removeReferenceEntry(ref, "entry")}
                    >
                      {t("composer.referenceRemoveEntryOnly")}
                    </button>
                    <button
                      type="button"
                      onClick={() => setPointerRemovePrompt(null)}
                    >
                      {t("common.cancel")}
                    </button>
                  </div>
                )}
              </div>
            );
          })}
          {selectedTextRefs.map((reference) => (
            <ComposerContextCard
              key={reference.id}
              variant="selection"
              tooltipLabel={reference.path
                ? <CodeViewer value={reference.text} language={languageFor(reference.path)} maxHeight={240} />
                : reference.source === "terminal"
                  ? <CodeViewer value={reference.text} language="console" maxHeight={240} />
                  : <Markdown text={reference.text} />}
              removeLabel={t("composer.removeSelectedText")}
              onRemove={() => {
                const next = selectedTextRefsRef.current.filter((item) => item.id !== reference.id);
                selectedTextRefsRef.current = next;
                setSelectedTextRefs(next);
                requestActiveDraftFrame(focusComposerInput);
              }}
              name={reference.path ? reference.path.split("/").filter(Boolean).pop() ?? reference.path : selectedTextSnippet(reference.text)}
              meta={reference.path
                ? t("composer.selectedCode")
                : reference.source === "terminal"
                  ? t("composer.selectedTerminal")
                  : t("composer.selectedText")}
              icon={reference.path
                ? <FileText size={20} />
                : <MessageSquare size={20} />}
            />
          ))}
        </div>
      )}
      {imageViewer.open && (
        <Suspense fallback={null}>
          <ImageViewer
            open={imageViewer.open}
            imageUrl={imageViewer.url}
            imageName={imageViewer.name}
            onClose={closeComposerImageViewer}
          />
        </Suspense>
      )}
      {screenshotOverlayOpen && (
        <Suspense fallback={null}>
          <ScreenshotOverlay
            open={screenshotOverlayOpen}
            onClose={closeScreenshotOverlay}
            onConfirm={(dataUrl) => void onScreenshotConfirmed(dataUrl)}
            tabId={tabId}
          />
        </Suspense>
      )}
      {activePastedBlocks.length > 0 && (
        <div className="composer__pasted">
          {activePastedBlocks.map((block) => {
            const open = openPastedLabels.includes(block.label);
            return (
              <div className="composer__pasted-block" key={block.label}>
                <div className="composer__pasted-head">
                  <FileText size={15} />
                  <span className="composer__pasted-label">{block.label}</span>
                  <div className="composer__pasted-actions">
                    <Tooltip label={t(open ? "composer.pastedHidePreview" : "composer.pastedShowPreview")}>
                      <button type="button" onClick={() => togglePastedPreview(block.label)}>
                        <Eye size={14} />
                      </button>
                    </Tooltip>
                    <Tooltip label={t("composer.pastedExpand")}>
                      <button type="button" onClick={() => expandPastedBlock(block)}>
                        {t("composer.pastedExpand")}
                      </button>
                    </Tooltip>
                    <Tooltip label={t("composer.pastedRemove")}>
                      <button type="button" onClick={() => removePastedBlock(block)}>
                        <Trash2 size={14} />
                      </button>
                    </Tooltip>
                  </div>
                </div>
                {open && <pre className="composer__pasted-preview">{block.text}</pre>}
              </div>
            );
          })}
        </div>
      )}
      {retry?.recovery?.waiting && <Suspense fallback={null}><RecoveryWaitBanner key={stopKey} retry={retry} now={now} onStop={() => void handleCancel()} stopDisabled={isStopSettling()} /></Suspense>}
      {pendingFollowup && <div className="composer-guidance-item" role="status">
        <span className="composer-guidance-item__text" title={pendingFollowup.display}>{pendingFollowup.display}</span>
        <span className="composer-guidance-item__unconfirmed">{t("runtime.unconfirmed")}</span>
      </div>}
      {submitStatus && <div className="composer-submit-status" role="status">{submitStatus}</div>}
      <div
        className={`composer-card${composerHeight !== null || composerResizing ? " composer-card--resized" : ""}${composerAutoExpanded ? " composer-card--autosized" : ""}${composerAutoOverflow ? " composer-card--auto-overflow" : ""}${composerResizing ? " composer-card--resizing" : ""}${running && !finishing && !runtimeState.unknown ? (waitingPrompt ? " composer-card--waiting" : " composer-card--running") : ""}`}
        // tl2409（R2）：会话分组指针手势的落点判定标记——松手命中本标记的
        // 祖先 = 输入框落点，走只复制分支（树不变）。
        data-object-ref-drop-zone="true"
        ref={composerCardRef}
        style={composerCardStyle}
      >
        {running && !waitingPrompt && !retry?.recovery?.waiting && (
          <span className="composer-glowring" aria-hidden="true"><i /></span>
        )}
        <button
          className="composer-resize-handle"
          type="button"
          role="separator"
          aria-orientation="horizontal"
          aria-label={t("composer.resize")}
          aria-valuemin={COMPOSER_MIN_HEIGHT}
          aria-valuemax={composerMaxHeight()}
          aria-valuenow={composerResizeValue}
          title={t("composer.resize")}
          onPointerDown={onComposerResizeStart}
          onKeyDown={onComposerResizeKeyDown}
          onDoubleClick={resetComposerHeight}
        />
        {showRunStrip && runLabel && (
          <div ref={composerRunStripRef} className={`composer-run-strip${waitingPrompt ? " composer-run-strip--waiting" : ""}`}
            data-warning={runStripWarning || undefined}>
            <div className="composer-run-strip__main">
              {!finishing && !runtimeState.unknown && <span className="composer-run-strip__dot" aria-hidden="true" />}
              <span className="composer-run-strip__text">{runLabel}{lastActivity && ` · ${lastActivity}`}</span>
              {hasRunDetails && (
                <button
                  type="button"
                  className="composer-run-strip__more"
                  aria-expanded={runStripExpanded}
                  aria-controls={runDetailId}
                  aria-label={t("composer.runStripDetails")}
                  title={t("composer.runStripDetails")}
                  onClick={() => setComposerRunStripExpanded(!runStripExpanded)}
                >
                  ⋯ {t("composer.runStripDetails")}
                </button>
              )}
            </div>
            <div id={runDetailId} className="composer-run-strip__detail" hidden={!runStripExpanded || !hasRunDetails}>
              {runMetrics && (runMetrics.tps || runMetrics.tokens) && <span className="composer-run-strip__metrics" title={t("composer.runStripEstimateHint")}>{`${runMetrics.elapsed}${runMetrics.tokens ? ` · ${runMetrics.tokens}` : ""}${runMetrics.tps ? ` · ${runMetrics.tps}` : ""}`}</span>}
              {/* 任务 1082：本轮工具/文件/检索汇总。零工具轮（纯对话）
                  runTallyLabel 为 null，整段不渲染。tl1508：移入展开层后是该
                  信息的唯一在场，撤掉原 aria-hidden（折叠头之外的唯一可见面）。 */}
              {runTallyLabel && (
                <span className="composer-run-strip__tally">{runTallyLabel}</span>
              )}
            </div>
          </div>
        )}
        <span className="sr-only" role="status">{announcement}</span>
        <div
          className={`composer${invocations.length > 0 ? " composer--has-invocation" : ""}${dragOver ? " composer--dragover" : ""}${disabled || readOnly ? " composer--disabled" : ""}${shellModeActive ? " composer--shell" : ""}`}
          onDrop={onDrop}
          onDragOver={onDragOver}
          onDragLeave={onDragLeave}
        >
          {/* tl1487 二组③：发送目标下拉框位置改分栏下方——959② 开启态的下拉
              框自底部 meta 控制行迁至分栏（聊天主/副栏）正下方的独立条，紧贴
              它所靶向的栏；目标语义与 onSplitTargetChange 回调同链路不变。
              铁律 2：默认按钮组态（开关关）渲染路径零变化——按钮组仍留在
              meta 控制行原位（下方 !sendTargetSelectOn 分支）。 */}
          {!channelMode && splitActive && sendTargetSelectOn && (
            <div className="composer-send-target-strip">
              <SettingsSelect
                className="composer-send-target-select"
                value={splitTarget}
                title={t("composer.splitTargetMenuTitle")}
                aria-label={t("composer.splitTargetMenuTitle")}
                onValueChange={(next) => onSplitTargetChange?.(next as "primary" | "secondary" | "both")}
                options={[
                  { value: "primary", label: t("composer.splitTargetPrimary") },
                  { value: "secondary", label: t("composer.splitTargetSecondary") },
                  { value: "both", label: t("composer.splitTargetBoth") },
                ]}
              />
            </div>
          )}
          <div className="composer__input-row">
            <span className="composer__caret">{shellModeActive ? "$" : "›"}</span>
            <div className="composer__content" onMouseDown={focusComposerFromContentBlank}>
              {invocations.length > 0 ? (
                <RichComposerInput
                  ref={richInputRef}
                  text={text}
                  invocations={invocations}
                  placeholder={composerPlaceholder}
                  disabled={disabled || readOnly}
                  style={textareaStyle}
                  onChange={(
                    nextText,
                    nextInvocations,
                    origin: RichComposerChangeOrigin,
                  ) => {
                    const targetDraftKey = activeDraftKeyRef.current;
                    const beforeEdit = origin.source === "programmatic"
                      ? composerEditSnapshot(targetDraftKey, origin.beforeSelection)
                      : null;
                    resetPromptHistoryNavigation();
                    const hadInvocations = invocationsRef.current.length > 0;
                    textRef.current = nextText;
                    invocationsRef.current = nextInvocations;
                    setText(nextText);
                    setInvocations(nextInvocations);
                    if (beforeEdit) {
                      recordComposerEdit(
                        targetDraftKey,
                        beforeEdit,
                        composerEditSnapshot(targetDraftKey, origin.afterSelection),
                      );
                    } else {
                      syncComposerNativeHistory(targetDraftKey, origin.inputType);
                    }
                    if (composerPrompt) setComposerPrompt(null);
                    if (hadInvocations && nextInvocations.length === 0) {
                      // Removing the last entity unmounts the rich input and
                      // swaps the plain textarea back in; without an explicit
                      // handoff the focused editable disappears and the next
                      // keystrokes land on <body>. RichComposerInput reports
                      // the removal caret through onSelectionChange before
                      // this onChange fires.
                      setComposerSelection(Math.min(lastSelectionRef.current.start, nextText.length));
                    }
                  }}
                  onSelectionChange={(selection, query) => {
                    setRichSelection(selection);
                    setRichSlashQuery(query);
                    caretEverTouchedRef.current = true;
                    lastSelectionRef.current = { start: selection.start, end: selection.end };
                  }}
                  onKeyDown={onKeyDown}
                  onContextMenu={openInputMenu}
                  onPaste={onPaste}
                  onBlur={() => {
                    // tl 1273: same blur-dismiss contract as the plain
                    // textarea — losing focus closes the quick-command popup.
                    if (menuMode === "quickCommands") setDismissed(true);
                  }}
                  onCompositionStart={() => {
                    composingRef.current = true;
                  }}
                  onCompositionEnd={() => {
                    composingRef.current = false;
                    lastCompositionEndAt.current = Date.now();
                  }}
                />
              ) : (
                <>
                  <textarea
                    id="composer-input"
                    ref={taRef}
                    className="composer__input"
                    aria-label={t("composer.placeholder")} spellCheck={false} autoCorrect="off" autoCapitalize="off"
                    value={composingRef.current ? undefined : text}
                    onInputCapture={(e) => {
                      pendingNativeInputTypeRef.current = (e.nativeEvent as InputEvent).inputType;
                    }}
                    onChange={(e) => {
                      const targetDraftKey = activeDraftKeyRef.current;
                      const inputType = (e.nativeEvent as InputEvent).inputType
                        || pendingNativeInputTypeRef.current;
                      pendingNativeInputTypeRef.current = undefined;
                      trackImeInputChange(e.nativeEvent as InputEvent, inputType, e.target.value);
                      resetPromptHistoryNavigation();
                      textRef.current = e.target.value;
                      setText(e.target.value);
                      const nextSelection = {
                        start: e.target.selectionStart ?? e.target.value.length,
                        end: e.target.selectionEnd ?? e.target.value.length,
                      };
                      lastSelectionRef.current = nextSelection;
                      setPlainSelection(nextSelection);
                      syncComposerNativeHistory(targetDraftKey, inputType);
                      if (composerPrompt) setComposerPrompt(null);
                    }}
                    onSelect={rememberCaret}
                    onClick={rememberCaret}
                    onKeyUp={rememberCaret}
                    onFocus={rememberCaret}
                    onContextMenu={openInputMenu}
                    onPaste={onPaste}
                    onKeyDown={onKeyDown}
                    style={textareaStyle}
                    placeholder={composerPlaceholder}
                    rows={1}
                    disabled={disabled || readOnly}
                  />
                  <textarea
                    ref={measureTaRef} className="composer__input composer__input--measure"
                    value={text} readOnly aria-hidden="true" tabIndex={-1}
                  />
                </>
              )}
            </div>
            {composerPrompt && (
              <span className="composer__prompt" role="status">
                {composerPrompt}
              </span>
            )}
          </div>
        </div>
        <ContextMenu
          open={inputMenuPoint !== null}
          point={inputMenuPoint}
          items={inputMenuItems}
          className="context-menu--composer-input"
          minWidth={64}
          ariaLabel={t("composer.inputActions")}
          onClose={closeInputMenu}
        />
        <div className={composerMetaClass} ref={composerMetaRef}>
          <div className="composer-meta__params">
            {!channelMode && (
              <div className="composer-meta__control composer-meta__control--capsule">
                {/* 任务 447 胶囊：悬浮窗面板——运行中任务 + 已结束子代理目录 + 子代理历史查看。
                    任务 440：面板列出全部运行中子代理/后台命令（跨 tab+分离会话）并按 tab 停止。 */}
                <Suspense fallback={null}>
                  <CapsuleIndicator
                    jobs={capsuleJobs}
                    runtimes={capsuleRuntimes}
                    subagents={capsuleSubagents}
                    subagentProgress={capsuleSubagentProgress}
                    onCancelJob={onCapsuleCancelJob}
                    onCancelRuntimeJob={onCapsuleCancelRuntimeJob}
                    onCancelSubagent={onCapsuleCancelSubagent}
                    onJobOutput={onCapsuleJobOutput}
                    sessionPath={capsuleSessionPath}
                    onListSubagents={onCapsuleListSubagents}
                    onReadSubagent={onCapsuleReadSubagent}
                    onDeleteSubagent={onCapsuleDeleteSubagent}
                    onClearEndedSubagents={onCapsuleClearEndedSubagents}
                    workflowRuns={capsuleWorkflowRuns}
                    workflowRecentRuns={capsuleWorkflowRecentRuns}
                    onOpenWorkflowRun={onCapsuleOpenWorkflowRun}
                  />
                </Suspense>
              </div>
            )}
            {!channelMode && (
              <div className="composer-meta__control composer-meta__control--content">
                <Tooltip label={t("composer.contentMenuTitle")} disabled={contentMenuOpen}>
                  <button
                    ref={contentMenuAnchorRef}
                    type="button"
                    className={`composer-content-trigger${contentMenuOpen ? " composer-content-trigger--open" : ""}`}
                    onClick={() => (contentMenuOpen ? setContentMenuOpen(false) : openContentMenu())}
                    // Task 594: the + menu must answer mid-turn — quick-command
                    // and reference inserts are draft-only and stay usable
                    // while running; per-item gates give the feedback.
                    disabled={disabled || readOnly}
                    aria-haspopup="menu"
                    aria-expanded={contentMenuOpen}
                    aria-label={t("composer.contentMenuTitle")}
                  >
                    <Plus size={17} strokeWidth={1.8} aria-hidden="true" />
                  </button>
                </Tooltip>
              </div>
            )}
            {/* 任务 465 两维矩阵：徽章只标第二维（计划/目标）。第一维 autopilot
                在右侧模式条第四档呈现；两维同开时徽章与档位同时可见。 */}
            {!channelMode && (planModeOn || goalModeOn) && (
              <div className="composer-meta__control composer-meta__control--intent">
                <Tooltip label={taskModeTooltipLabel} disabled={intentMenuOpen || intentMenuClosing}>
                  <button
                    ref={intentMenuAnchorRef}
                    type="button"
                    className="composer-task-mode-trigger composer-task-mode-trigger--removable"
                    onClick={() => { if (goalModeOn && activeGoal) stopGoalMode(); else chooseTaskMode("normal"); }}
                    disabled={disabled || running}
                    aria-label={taskModeTriggerLabel}
                    title={intentMenuOpen || intentMenuClosing ? undefined : taskModeTriggerLabel}
                  >
                    <span className="composer-task-mode-trigger__icon"><TaskModeIcon size={16} aria-hidden="true" /><X className="composer-task-mode-trigger__remove" size={14} aria-hidden="true" /></span>
                    <span className="composer-task-mode-trigger__value">{t(taskModeShortKey)}</span>
                  </button>
                </Tooltip>
              </div>
            )}
            {!channelMode && (
              <div className={`composer-meta__control composer-meta__control--approval${approvalSelectOn ? " composer-meta__control--approval--select" : ""}`}>
                {/* A pending tool approval disables the composer, but the approval
                    bar stays usable so mode changes remain possible mid-prompt;
                    the approval card explains that the pending request still needs
                    an explicit decision. */}
                {/* 任务 940 两态：开关开＝下拉框（zcode 同款紧凑形态，省出原
                    264px 按钮条空间）。档位语义与按钮组同链路——ask/auto/yolo
                    走 chooseApprovalMode（含 595 原子离 autopilot），autopilot
                    走 chooseTaskMode（465 两维矩阵第四档同源）。开关关（默
                    认）＝下方按钮组逐字节零变化（铁律 2）。 */}
                {approvalSelectOn ? (
                  <SettingsSelect
                    className={`composer-approval-select composer-approval-select--${autopilotModeOn ? "autopilot" : toolApprovalMode}`}
                    value={autopilotModeOn ? "autopilot" : toolApprovalMode}
                    disabled={approvalBarDisabled}
                    title={t("composer.accessMenuTitle", { shortcut: yoloComboLabel })}
                    aria-label={t("composer.accessMenuTitle", { shortcut: yoloComboLabel })}
                    onValueChange={(next) => {
                      if (next === "autopilot") { chooseTaskMode("autopilot"); return; }
                      chooseApprovalMode(next as ToolApprovalMode);
                    }}
                    options={[
                      { value: "ask", label: t("composer.modeAsk"), hint: t("composer.accessAskTitle") },
                      { value: "auto", label: t("composer.modeNormal"), hint: t("composer.accessAutoTitle") },
                      { value: "yolo", label: t("composer.modeYolo"), hint: t("composer.accessYoloTitle", { shortcut: yoloComboLabel }) },
                      // tl1796 r2：autopilot 档恒显（装机实测打回 opt-in 门：
                      // 「任何时候都应该出现」），无键可关。
                      { value: "autopilot", label: t("composer.taskModeAutopilot"), hint: t("composer.taskModeAutopilotHint") },
                    ]}
                  />
                ) : (
                <div
                  className="composer-modebar composer-modebar--approval"
                  data-mode={autopilotModeOn ? "autopilot" : toolApprovalMode}
                  data-autopilot="on"
                  title={t("composer.accessMenuTitle", { shortcut: yoloComboLabel })}
                >
                  <span className="composer-modebar__thumb" aria-hidden="true" />
                  <button
                    type="button"
                    className={`composer-modebar__item composer-modebar__item--ask${!autopilotModeOn && toolApprovalMode === "ask" ? " composer-modebar__item--active" : ""}`}
                    onClick={() => chooseApprovalMode("ask")}
                    disabled={approvalBarDisabled}
                    aria-pressed={!autopilotModeOn && toolApprovalMode === "ask"}
                    title={t("composer.accessAskTitle")}
                  >
                    <Shield size={14} />
                    <span>{t("composer.modeAsk")}</span>
                  </button>
                  <button
                    type="button"
                    className={`composer-modebar__item composer-modebar__item--auto${!autopilotModeOn && toolApprovalMode === "auto" ? " composer-modebar__item--active" : ""}`}
                    onClick={() => chooseApprovalMode("auto")}
                    disabled={approvalBarDisabled}
                    aria-pressed={!autopilotModeOn && toolApprovalMode === "auto"}
                    title={t("composer.accessAutoTitle")}
                  >
                    <ShieldCheck size={14} />
                    <span>{t("composer.modeNormal")}</span>
                  </button>
                  <button
                    type="button"
                    className={`composer-modebar__item composer-modebar__item--yolo${!autopilotModeOn && toolApprovalMode === "yolo" ? " composer-modebar__item--active" : ""}`}
                    onClick={() => chooseApprovalMode("yolo")}
                    disabled={approvalBarDisabled}
                    aria-pressed={!autopilotModeOn && toolApprovalMode === "yolo"}
                    title={t("composer.accessYoloTitle", { shortcut: yoloComboLabel })}
                  >
                    <ShieldAlert size={14} />
                    <span>{t("composer.modeYolo")}</span>
                  </button>
                  {/* 任务 465 两维矩阵：第四档 autopilot（第一维）。审批姿态档位
                      运行中可切（审批条在待批时仍可用），补上「+」菜单运行中
                      不可点导致的中途开 autopilot 缺口。autopilot 隐含 yolo：
                      后端自动满足 325 前置并留痕，此处只发档位切换。 */}
                  {/* tl1796 r2：显隐门随撤开关退役——第四档恒显。 */}
                  <button
                    type="button"
                    className={`composer-modebar__item composer-modebar__item--autopilot${autopilotModeOn ? " composer-modebar__item--active" : ""}`}
                    onClick={() => chooseTaskMode("autopilot")}
                    disabled={approvalBarDisabled}
                    aria-pressed={autopilotModeOn}
                    title={t("composer.taskModeAutopilotHint")}
                  >
                    <Zap size={14} />
                    <span>{t("composer.taskModeAutopilot")}</span>
                  </button>
                </div>
                )}
              </div>
            )}
            {!channelMode && splitActive && !sendTargetSelectOn && (
              <div className="composer-meta__control composer-meta__control--target">
                {/* One composer, three targets (task 70, B) -- the same three-state
                    capsule the approval bar uses, so styling and keyboard behaviour are
                    the ones already in the app. */}
                {/* 任务 959 ②两态：开关开＝下拉框（复用 940 形态机制——仓内
                    select 家族 SettingsSelect，不新造组件）。tl1487 二组③：开启
                    态下拉框迁至分栏下方独立条（composer-send-target-strip，见
                    composer 根部）；本行只剩默认按钮组态（开关关），渲染路径
                    与引入前逐字节一致（铁律 2）。 */}
                <div className="composer-modebar composer-modebar--split-target" data-target={splitTarget}>
                  <span className="composer-modebar__thumb" aria-hidden="true" />
                  <button
                    type="button"
                    className={`composer-modebar__item${splitTarget === "primary" ? " composer-modebar__item--active" : ""}`}
                    onClick={() => onSplitTargetChange?.("primary")}
                    aria-pressed={splitTarget === "primary"}
                    title={t("composer.splitTargetPrimary")}
                  >
                    <Columns2 size={14} />
                    <span>{t("composer.splitTargetPrimary")}</span>
                  </button>
                  <button
                    type="button"
                    className={`composer-modebar__item${splitTarget === "secondary" ? " composer-modebar__item--active" : ""}`}
                    onClick={() => onSplitTargetChange?.("secondary")}
                    aria-pressed={splitTarget === "secondary"}
                    title={t("composer.splitTargetSecondary")}
                  >
                    <Columns2 size={14} />
                    <span>{t("composer.splitTargetSecondary")}</span>
                  </button>
                  <button
                    type="button"
                    className={`composer-modebar__item${splitTarget === "both" ? " composer-modebar__item--active" : ""}`}
                    onClick={() => onSplitTargetChange?.("both")}
                    aria-pressed={splitTarget === "both"}
                    title={t("composer.splitTargetBoth")}
                  >
                    <Columns2 size={14} />
                    <span>{t("composer.splitTargetBoth")}</span>
                  </button>
                </div>
              </div>
            )}
            {!channelMode && qualityFloor === "delivery" && (
              <div className="composer-meta__control composer-meta__control--delivery">
                <Tooltip label={`${t("common.close")} ${t("composer.qualityFloorDelivery")}`}>
                  <button type="button"
                    className="composer-task-mode-trigger composer-task-mode-trigger--removable composer-delivery-trigger"
                    aria-label={`${t("common.close")} ${t("composer.qualityFloorDelivery")}`}
                    disabled={approvalBarDisabled || !onSetQualityFloor}
                    onClick={() => { chooseQualityFloor("standard"); requestActiveDraftFrame(focusComposerInput); }}>
                    <span className="composer-task-mode-trigger__icon"><ShieldCheck size={16} aria-hidden="true" /><X className="composer-task-mode-trigger__remove" size={14} aria-hidden="true" /></span>
                    <span className="composer-task-mode-trigger__value">{t("composer.qualityFloorDelivery")}</span>
                  </button>
                </Tooltip>
              </div>
            )}
            {experience !== "deep" && (
              <div className="composer-meta__control composer-meta__control--fold">
                <Tooltip label={foldToggleLabel}>
                  <button
                    type="button"
                    className="composer-meta__collapse-all"
                    aria-label={foldToggleLabel}
                    title={foldToggleLabel}
                    // 任务 463：双向开关。allCollapsed 来自 transcript 的真实折叠
                    // 状态上报（workProcessFoldState store），手动折叠/展开部分块
                    // 后按钮方向随之纠正，不出现「显示收起但已全折叠」的错位。
                    data-fold-state={allFoldsCollapsed ? "collapsed" : "expanded"}
                    disabled={collapseFlashed}
                    onClick={() => {
                      // Task 269 B + 任务 463：one window event; the transcript pins
                      // every fold (userOverridden) so the running reconcile tick
                      // cannot spring them back (R3 reset) — 展开方向同理。
                      window.dispatchEvent(new CustomEvent(
                        allFoldsCollapsed ? "reasonix:expand-all-folds" : "reasonix:collapse-all-folds",
                      ));
                      setCollapseFlashed(true);
                      window.setTimeout(() => setCollapseFlashed(false), 1600);
                    }}
                  >
                    {allFoldsCollapsed
                      ? <ChevronsUp size={16} aria-hidden="true" />
                      : <ChevronsDown size={16} aria-hidden="true" />}
                  </button>
                </Tooltip>
              </div>
            )}
            {/* tl1441 ②：模型/effort/上下文环是会话专属槽位——群聊模式整块
                隐藏（验收 3「零展示」是结构性门控，不依赖挂载点不传 props）。 */}
            {!channelMode && <div className="composer-meta__control composer-meta__control--model">
              {(
                <ContextWindowRing
                  enabled
                  turnMetrics={runMetrics ?? undefined}
                  context={context}
                  tabId={tabId}
                  turnCost={turnCost}
                  turnCostByCurrency={turnCostByCurrency}
                  turnRateBand={turnRateBand}
                  usageEstimated={usageEstimated}
                  sessionCost={sessionCost}
                  currency={currency}
                  cacheHitTokens={cacheHitTokens}
                  cacheMissTokens={cacheMissTokens}
                  balance={balance}
                  refreshContextForTab={refreshContextForTab}
                />
              )}
              <Suspense fallback={<span className="modelsw__label">{formatModelCompactTrigger(modelLabel)}</span>}><ModelSwitcher composerMenu label={modelLabel} tabId={tabId} ready={ready} sessionKey={sessionKey} onPick={onSwitchModel} onManage={() => {
                useAppNavigationStore.getState().setSettingsFocus({ target: "model-access" });
                useAppNavigationStore.getState().setSettingsTarget("models");
              }} /></Suspense>
              {/* tl1389：fallback 重建在飞（recovery-fork 会话实测 12.3s）——模型名旁过渡态提示，落定由 tab:meta 推送/runtime:rebuilt 清除。复用 effort 的 applying 样式类，零新 UI 载体。 */}
              {modelApplying && <span className="composer-effort-applying" role="status">{t("composer.modelApplying")}</span>}
              {/* tl2319：值级缺失（effortPending）占位恒显——同载体 ComposerChoice、
                  同结构（icon+label+chevron）保证数据到位填值零布局跳动；禁交互，
                  title/aria 走「正在加载」文案。词汇表级缺失整体不渲染（维持现状）。 */}
              {(hasEffort || effortPending) && <div className="composer-effort-control">
                {hasEffort ? <ComposerChoice key={`effort-${tabId}`} label={effortLabel(currentEffort)}
                  title={currentEffort === "auto" ? effortAutoTitle : undefined}
                  ariaLabel={`${t("status.effortTitle")}: ${effortLabel(currentEffort)}`}
                  icon={<Brain size={16} />} showChevron
                  value={currentEffort} disabled={disabled || readOnly || running || effortApplying}
                  onPick={chooseEffortLevel}
                  options={effortLevels.map(level => ({ value: level, label: effortLabel(level), title: level === "auto" ? effortAutoTitle : undefined }))} />
                : <ComposerChoice key={`effort-pending-${tabId}`} label={t("composer.effortPlaceholder")}
                  title={t("composer.effortLoading")}
                  ariaLabel={t("composer.effortLoading")}
                  icon={<Brain size={16} />} showChevron
                  value="" options={[]} disabled onPick={() => {}} />}
                {/* 任务1301：fallback 重建在飞（recovery-fork 会话实测 ~2.4s）——控件旁过渡态提示，重建完成由 settle/runtime:rebuilt 清除。 */}
                {effortApplying && <span className="composer-effort-applying" role="status">{t("composer.effortApplying")}</span>}
              </div>}
            </div>}
            {/* tl1718：toolsDefaultFold 开时挂 --tools-default-fold 修饰类——
                CSS 侧复用窄宽折叠的同一组规则（四钮 display:none + 折叠入口
                display:inline-flex），宽窗口同样保持折叠为单图标；关时不挂类，
                规则不命中，折叠行为与引入前逐字节一致（铁律 2）。 */}
            <div className={`composer-toolbar-send${submitUnavailableHint ? " composer-toolbar-send--unavailable" : ""}${toolsDefaultFold ? " composer-toolbar-send--tools-default-fold" : ""}`}>
              {/* tl1508 修②①：「⋯ 工具」折叠入口——窄（meta 容器 ≤559px，CSS
                  容器断点）时表情/截图/历史/改写四钮 display:none 折进本菜单
                  （demo 方案B 定稿）；宽屏入口不渲染显示（display:none 默认态）。
                  菜单本体经 AnchoredPopover portal 到 body，不吃 meta 行
                  overflow:hidden 的裁剪（任务529 同路线）；菜单项与平铺钮同一
                  事件链，零新机制。 */}
              {(
                <div className="composer-tools-fold">
                  <Tooltip label={t("composer.toolsMenu")} disabled={toolsMenuOpen}>
                    <button
                      ref={toolsMenuAnchorRef}
                      type="button"
                      className={`composer__btn${toolsMenuOpen ? " composer__btn--on" : ""}`}
                      onClick={() => setToolsMenuOpen((open) => !open)}
                      aria-label={t("composer.toolsMenu")}
                      aria-haspopup="menu"
                      aria-expanded={toolsMenuOpen}
                    >
                      <span aria-hidden="true" className="composer-tools-fold__glyph">⋯</span>
                    </button>
                  </Tooltip>
                  <AnchoredPopover
                    open={toolsMenuOpen}
                    anchorRef={toolsMenuAnchorRef}
                    onClose={() => setToolsMenuOpen(false)}
                    className="composer-tools-menu composer-menu-surface"
                    align="end"
                  >
                    <div className="composer-tools-menu__items" role="menu" aria-label={t("composer.toolsMenu")}>
                      <button
                        type="button"
                        role="menuitem"
                        className="composer-access-menu__item composer-tools-menu__item"
                        onClick={() => { setToolsMenuOpen(false); setEmojiPickerOpen(true); }}
                      >
                        <Smile size={16} aria-hidden="true" />
                        <span className="composer-access-menu__copy"><span className="composer-access-menu__title">{t("composer.emojiPickerTitle")}</span></span>
                      </button>
                      {attachmentInputEnabled && (
                        <button
                          type="button"
                          role="menuitem"
                          className="composer-access-menu__item composer-tools-menu__item"
                          onClick={() => { setToolsMenuOpen(false); setScreenshotOverlayOpen(true); }}
                        >
                          <Crop size={16} aria-hidden="true" />
                          <span className="composer-access-menu__copy"><span className="composer-access-menu__title">{t("composer.screenshotButton")}</span></span>
                        </button>
                      )}
                      {historyPickerEnabled && (
                        <button
                          type="button"
                          role="menuitem"
                          className="composer-access-menu__item composer-tools-menu__item"
                          onClick={() => { setToolsMenuOpen(false); openHistoryPicker(); }}
                        >
                          <Clock size={16} aria-hidden="true" />
                          <span className="composer-access-menu__copy"><span className="composer-access-menu__title">{t("composer.historyPicker")}</span></span>
                        </button>
                      )}
                      {draftRewriteOn && (
                        <button
                          type="button"
                          role="menuitem"
                          className="composer-access-menu__item composer-tools-menu__item"
                          onClick={() => { setToolsMenuOpen(false); openDraftRewritePicker(); }}
                        >
                          <Wand2 size={16} aria-hidden="true" />
                          <span className="composer-access-menu__copy"><span className="composer-access-menu__title">{t("composer.rewriteDraft")}</span></span>
                        </button>
                      )}
                    </div>
                  </AnchoredPopover>
                </div>
              )}
              {/* 任务 869：emoji 面板入口。与历史提示词时钟同一弹层语义
                  （AnchoredPopover portal 到 body，Esc/外点关闭）；面板 lazy
                  加载，首开有一次 Suspense 占位。 */}
              {(
                <div className="composer-emoji-picker">
                  <Tooltip label={t("composer.emojiPickerTitle")} disabled={emojiPickerOpen}>
                    <button
                      ref={emojiPickerAnchorRef}
                      type="button"
                      className={`composer__btn${emojiPickerOpen ? " composer__btn--on" : ""}`}
                      onClick={() => setEmojiPickerOpen((open) => !open)}
                      aria-label={t("composer.emojiPickerTitle")}
                      aria-haspopup="dialog"
                      aria-expanded={emojiPickerOpen}
                    >
                      <Smile size={14} />
                    </button>
                  </Tooltip>
                  <AnchoredPopover
                    open={emojiPickerOpen}
                    anchorRef={emojiPickerAnchorRef}
                    // tl1840：折叠态（窄宽断点或 tools-default-fold）把本钮容器
                    // display:none，锚 rect 全零 → 弹层落到窗口左上角。主锚不可
                    // 测时换锚到工具组折叠按钮（⋯），未折叠主锚可见=行为零变化。
                    fallbackAnchorRef={toolsMenuAnchorRef}
                    onClose={() => setEmojiPickerOpen(false)}
                    className="composer-emoji-popover composer-menu-surface"
                    align="end"
                  >
                    <Suspense fallback={<div className="composer-emoji-menu__loading" aria-hidden="true">…</div>}>
                      {emojiPickerOpen && (
                        <EmojiPicker
                          t={t}
                          onPick={insertEmojiAtCaret}
                          onClose={() => setEmojiPickerOpen(false)}
                        />
                      )}
                    </Suspense>
                  </AnchoredPopover>
                </div>
              )}
              {/* tl 1087：输入框工具栏的「截图」按钮（只做按钮，不做全局快捷键）。
                  点击 → 后端抓鼠标所在屏全屏 → 覆盖层框选+标注 → 双击确认进附件。
                  与上面的「+」菜单同族：draft-only 编辑动作，运行中仍可用。
                  tl 1130：从左侧「+」号旁移到输入栏右侧（emoji 按钮右边）。 */}
              {attachmentInputEnabled && (
                <div className="composer-screenshot-picker">
                  <Tooltip label={t("composer.screenshotButtonHint")}>
                    <button
                      type="button"
                      className={`composer__btn composer-screenshot-trigger${screenshotOverlayOpen ? " composer__btn--on" : ""}`}
                      onClick={() => setScreenshotOverlayOpen(true)}
                      disabled={disabled || readOnly}
                      aria-label={t("composer.screenshotButton")}
                      aria-pressed={screenshotOverlayOpen}
                    >
                      <Crop size={14} aria-hidden="true" />
                    </button>
                  </Tooltip>
                </div>
              )}
              {/* Task 261: explicit history picker - picking never replaces the
                  unsent draft (insert-at-caret), unlike the legacy ArrowUp path. */}
              {historyPickerEnabled && (
                <div className="composer-history-picker">
                  <Tooltip label={t("composer.historyPicker")}>
                    <button
                      ref={historyPickerAnchorRef}
                      className={`composer__btn${historyPickerOpen ? " composer__btn--on" : ""}`}
                      type="button"
                      onClick={() => (historyPickerOpen ? closeHistoryPicker() : openHistoryPicker())}
                      aria-label={t("composer.historyPicker")}
                      aria-haspopup="dialog"
                      aria-expanded={historyPickerOpen}
                    >
                      <Clock size={14} />
                    </button>
                  </Tooltip>
                  {/* 任务529：面板经 AnchoredPopover portal 到 body（与同区
                      effort/model 弹层同路）。原先的 absolute 定位面板被
                      .composer-meta 的 overflow:hidden 裁剪成不可见，点击看似
                      无反应；portal 后脱离该裁剪上下文。外点/Esc 关闭由
                      AnchoredPopover 统一承接，backdrop 随之移除。 */}
                  <AnchoredPopover
                    open={historyPickerOpen}
                    anchorRef={historyPickerAnchorRef}
                    // tl1840：折叠态本钮容器 display:none → 锚 rect 全零 → 弹层
                    // 落窗口左上角（用户 20261127 报障）。主锚不可测时换锚到工
                    // 具组折叠按钮（⋯），未折叠主锚可见=行为零变化。
                    fallbackAnchorRef={toolsMenuAnchorRef}
                    onClose={closeHistoryPicker}
                    className="composer-history-menu composer-menu-surface"
                    align="end"
                  >
                    {historyPickerOpen && (
                      <Suspense fallback={null}>
                        <PromptHistoryPicker
                          entries={historyPickerEntries}
                          hasMore={historyPickerHasMore}
                          loading={historyPickerLoading}
                          onPick={pickHistoryEntry}
                          onLoadMore={() => void loadHistoryPickerPage()}
                          onClose={closeHistoryPicker}
                          t={t}
                        />
                      </Suspense>
                    )}
                  </AnchoredPopover>
                </div>
              )}
              {/* 任务 1024：草稿优化改写按钮（实验特性默认关=不渲染，
                  工具栏与引入前逐字节一致）。任务 1052：点击先弹上下文长度档位
                  弹窗（2/5/10/20KB 四档+取消），选档后交辅助模型改写、回填输入
                  框；不自动发送。tl 1115：与停止按钮位置互换——改写在左、
                  停止紧邻发送键（用户 2026-10-24 要求）。 */}
              {draftRewriteOn && (
                <Tooltip label={t(draftRewriting ? "composer.rewriteDraftCancel" : "composer.rewriteDraft")}>
                  <button
                    className={`composer__btn composer__btn--rewrite${draftRewriting ? " composer__btn--rewrite-cancel" : ""}`}
                    type="button"
                    onClick={draftRewriting ? cancelDraftRewrite : openDraftRewritePicker}
                    disabled={readOnly}
                    aria-label={t(draftRewriting ? "composer.rewriteDraftCancel" : "composer.rewriteDraft")}
                  >
                    {draftRewriting ? <RefreshCw size={14} className="composer__rewrite-spin" /> : <Wand2 size={14} />}
                  </button>
                </Tooltip>
              )}
              {/* 任务510（a 保出口）：unknown 降级态不再隐藏停止按钮——降级提示
                  （run strip「连接中断／状态待同步」+ 输入禁用）保留，但安全出口
                  必须始终在场。unknown 下 tooltip/aria 明示状态未知，点击照常
                  发出停止请求；disabled 只由「非 unknown 的明确不可取消」触发。
                  tl1420 档位显形 → tl2567 停止简化：主反馈在按钮本体——
                  停止中（琥珀）→ 状态待确认（steady）→ 已终止（定格）。
                  tl1582 按钮紧凑化：完整档位文案不再上按钮（溢出根因——
                  nowrap 长文案在可被压缩的 tooltip-trigger 里画出按钮边界）。
                  tl1847 去文字（tl1420-r2，用户 2026-11-27）：按钮上不再有
                  任何文字——状态只靠颜色/动画区分，hover 足以说明：状态说明
                  挂原生 title（stopNormal/stopStoppingHint/stopUnconfirmedHint），
                  完整说明走既有 Tooltip 载体的 hover 卡片（当前态高亮）；
                  aria-label 保留完整状态文案（屏幕阅读不受视觉去字影响）；
                  退役档位的 i18n 键全数保留不删（防回滚）。
                  tl1765：cancellable=false 的否决收窄为「本地同样不在跑」——
                  分叉现场（本地 reducer running=true 而投影已翻引擎 idle，
                  turn_done 断链形态，20261122 GC专员截图）不再锁死停止出口；
                  Cancel 对无活轮 controller 幂等无害，与 handleCancel 的守卫
                  收窄同源。
                  tl2567：每一次点击都走同一条幂等停止入口（handleCancel →
                  定向 InterruptTurn/CancelStop）——后端对同一回合只发一次
                  取消，重复点击/跨端重复投递/超时重试返回同一处理状态，
                  不再逐级升级，超时由执行器单一期限自动收尾。 */}
              {(running && !finishing) || (stopView.phase === "settled" && !runtimeState.unknown) ? (
                <Tooltip label={runtimeState.unknown && stopView.phase !== "settled" ? t("composer.stopUnknownState") : stopHoverCard(stopView.phase)}>
                  <button key={stopKey}
                    className={`composer__btn composer__btn--stop${stopTier ? ` composer__btn--stop-${stopTier}` : ""}`}
                    type="button"
                    onClick={() => {
                      // tl2567: every press rides the same idempotent stop
                      // entry — the backend cancels the pinned turn once and
                      // answers repeats with the same handling status. The
                      // settle gate above collapses accidental double fires.
                      void handleCancel();
                    }}
                    disabled={stopView.phase === "settled" || (!runtimeState.unknown && runtimeState.cancellable === false && !running) || isStopSettling()}
                    aria-label={runtimeState.unknown && stopView.phase !== "settled" ? t("composer.stopUnknownState") : stopButtonLabel}
                    title={stopTitle}
                  >
                    <Square size={12} fill="currentColor" />
                  </button>
                </Tooltip>
              ) : null}
              {/* tl2586-r1（1259 装机打回，承接 tl1847 停止钮同款纪律）：按钮
                  回归纯图标、固定方形——r0 把六态文案当文本节点铺在按钮上，
                  宽度随文案伸缩，真实布局下与状态行重叠（en+300px+xxlarge
                  还有 tl2587 记录在案的裁切）。六态图标：空闲 ArrowUp /
                  运行 CornerDownRight / 查回执 Search（r0 三枚不变）+
                  等待 Clock / 引导保存 Check（既有 imports，不新增图标
                  资源）。文案承载位：hover 卡片（submitTooltip，含快捷键
                  与状态说明第二行）+ aria-label/aria-description（读屏
                  不受视觉去字影响）。CSS 侧 max-width 物理上限是回归护栏。 */}
              <Tooltip key={receipt?.key} label={submitTooltip} className="composer-submit-trigger">
                <button
                  type="button"
                  className={`composer__btn composer__btn--send${running ? " composer__btn--steer" : ""}`}
                  onClick={(e) => { if (e.detail <= 1) void submit(); }}
                  disabled={submitBlocked}
                  aria-label={submitLabel}
                  aria-description={submitTooltipText}
                  aria-busy={submitting}
                >
                  {guidanceCompose ? <Check size={16} />
                    : receipt ? <Search size={16} />
                    : waiting ? <Clock size={16} />
                    : running ? <CornerDownRight size={16} />
                    : <ArrowUp size={16} />}
                </button>
              </Tooltip>
              {/* tl2679 方案A：「插入当前轮」独立控件——tl2485 r2 当轮 steer
                  即时注入，不进队列。与「加入队列」主按钮（running 时语义=
                  真排队）并排；只在运行中在场：轮空闲时当轮 steer 无对象，
                  该钮随 running 面一起退场，排队即主按钮本义。 */}
              {running && !guidanceCompose && !receipt && !waiting && (
                <Tooltip label={t("composer.steerNow")} className="composer-submit-trigger">
                  <button
                    type="button"
                    className="composer__btn composer__btn--steer-now"
                    onClick={(e) => { if (e.detail <= 1) void submit("steer-now"); }}
                    disabled={submitBlocked}
                    aria-label={t("composer.steerNow")}
                  >
                    <Zap size={16} />
                  </button>
                </Tooltip>
              )}
              {submitUnavailableHint && <span className="composer-toolbar-send__hint">{submitUnavailableHint}</span>}
            </div>
          </div>
        </div>
      </div>
    </div>
    {/* 任务 1052：草稿优化档位弹窗——portal 到 body（529 教训：composer 内
        overflow 裁剪），选档/取消由组件自管。 */}
    {draftRewriteOn && draftRewritePickerOpen && (
      <Suspense fallback={null}>
        <DraftRewriteBudgetDialog
          t={t}
          busy={draftRewriting}
          onChoose={chooseDraftRewriteBudget}
          onClose={() => setDraftRewritePickerOpen(false)}
        />
      </Suspense>
    )}
    </>
  );
}
