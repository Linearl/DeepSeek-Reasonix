import type { ModelSettingsBindings } from "./modelSettingsBridge";
import type { StorageSettingsBindings } from "./storageSettingsBridge";
// Wails and the browser mock share this React-to-Go contract.
// @ts-ignore generated locally; fresh checkouts use the disabled drift check below.
import type * as GeneratedApp from "../../wailsjs/go/main/App";
// @ts-ignore generated locally (same fresh-checkout tolerance as the import above).
import type { appstate as GeneratedAppstate } from "../../wailsjs/go/models";
import type { InvocationRequest } from "./invocationDisplay";
import type { PlanUsageResult } from "./planUsage";
import type { FollowupBindings } from "./pendingFollowup";
import type { ACPListenStatusView, OutputStyleListView, QuickCommandEntry } from "./settingsViewTypes";
import type {
  WorkflowTemplateHistoryEntry,
  WorkflowTemplateList,
  WorkflowTemplateRunPreview,
  WorkflowTemplateRunStart,
  WorkflowTemplateSaveResult,
  WorkflowTemplateSource,
  WorkflowTemplateValidation,
} from "./workflowTypes";
import { addBreadcrumb, noteActivity } from "./breadcrumbs";
import { maybeShare } from "./queryCoalesce";
import type { HistoryCatalogBindings } from "./historyCatalogBridge";
import type { TaskCatalogBindings } from "./taskCatalogBridge";
import type { BlankProjectBindings } from "./blankProjectBridge";
import type { QualityFloorBindings } from "./deliveryFloorBridge";
import { modeHasAutoApproveTools, normalizeToolApprovalMode } from "./types";
import type { SessionTitleBindings } from "./mockSessionTitle";
import type { RemoteProjectBindings } from "./remoteProjectBridge";
import type { ToolRecoveryBindings } from "./toolRecovery";
import type { ScrollDiagnosticBindings } from "./scrollDiagnosticBridge";
import type { MCPAppBindings } from "./mcpAppBridge";
import type { PinnedContextBindings } from "./pinnedContextBridge";
import type {
  BatchMoveToGroupResult,
  BatchTopicArchiveResult,
  SessionOccupancyInfo,
  TurnChanges,
  TurnFileChange,
  RemoteHostView,
  RemoteHostInput,
  RemoteConnectionStatus,
  RemoteDirEntry,
  RemoteDirPageView,
  RemoteFilePreview,
  RemoteFileInfoView,
  RemoteWriteResult,
  RemoteForwardInput,
  RemoteForwardView,
  RemoteServerView,
  RemoteForwardsEvent,
  RemoteLegacyWorkbenchData,
  BalanceInfo,
  UsageStatsRange,
  UsageStatsRequest,
  BotConnectionDiagnostic,
  BotInstallPollResult,
  BotInstallStartResult,
  BotRuntimeStatusView,
  BotSettingsView,
  CapabilitiesView,
  CapabilityDiagnosticsReport,
  CrashAnalysisAvailabilityReport,
  CrashAnalysisProgressReport,
  CrashPendingDiagnosticsReport,
  HangAnalysisAvailabilityReport,
  PendingCrashSnapshotReport,
  RuntimeDoctorReport,
  CheckpointMeta,
  CommandInfo,
  ControlResult,
  ContextInfo,
  CompactionStateView,
  ContextPanelInfo,
  DirEntry,
  DesktopStartupSettingsView,
  DeliveryWorktreeAvailability,
  DeliveryWorktreeOpenResult,
  WorktreeMergeInspection,
  WorktreeMergeRequest,
  WorktreeMergeResult,
  WorktreeCleanupRequest,
  WorktreeCleanupResult,
  WorkspaceFileOpsResult,
  CloseMergedWorktreeTabRequest,
  CloseMergedWorktreeTabResult,
  DroppedItem,
  EffortInfo,
  ExtensionActionView,
  FilePreview,
  ExternalOpenersView,
  HistoryMessage,
  HistoryPage,
  HistoryContentChunk,
  HistoryContentRef,
  HistorySlice,
  HistorySliceRequest,
  TabMetaRefreshEvent,
  TopicActivationEvent,
  TopicActivationRequest,
  TopicActivationTicket,
  HookConfigView,
  HooksSettingsView,
  JobView,
  SubagentArtifactView,
  SubagentSendReceiptView,
  ActiveWorkView,
  BackgroundRuntimeView,
  ForegroundSubagentView,
  JobCancelBatchView,
  JobOutputView,
  WorkspaceConflictView,
  MCPMarketplaceEntry,
  MCPServerInput,
  MCPInstallResult,
  MCPMarketplaceView,
  MCPToolView,
  MemoryFact,
  MemorySuggestion,
  MemorySuggestionsView,
  MemoryView,
  Meta,
  Mode,
  ModelInfo,
  NetworkView,
  PluginInstallOptions,
  PluginView,
  ProjectNode,
  ProjectTreeOrganizationBindings,
  RecoveryLineageView,
  RecoveryCleanupRequest,
  RecoveryCleanupResult,
  SessionCatalogBindings,
  PromptHistoryResult,
  ProviderModelCapabilityView,
  ProviderModelCatalogUpdate,
  ProviderView,
  QuestionAnswer,
  ServerView,
  SessionMeta,
  SessionRecoveryFailedEvent,
  SessionRecoveryEvent,
  ShellInstallResult,
  SkillsSettingsView,
  AgentImportScanView,
  AgentImportRequestView,
  AgentImportReceiptView,
  SkillSuggestion,
  EffortDomainView,
  TaskEvent,
  TaskSnapshot,
  SlashArgsResult,
  SubagentProfileInput,
  TabMeta,
  TerminalSessionView,
  TerminalWorkspaceView,
  TopicMeta,
  ToolApprovalMode,
  TurnEventReplayView,
  ForkReleaseList,
  UpdateInfo,
  UpdateProgress,
  WireEvent,
  WireWorkflowRun,
  WorkspaceChangeDetailView,
  WorkspaceChangesView,
  WorkspaceRevisions,
  GitCommitView,
  GitCommitDetailView,
  WorkspaceView,
  SessionClearResult,
  LastSessionWorkspaceInfo,
  ManageSessionsListResult,
  ManageSessionsGroupResult,
} from "./types";
export * from "./remoteTabEvents";
export const COMPACT_RATIO_MIN_PERCENT = 30, COMPACT_RATIO_MAX_PERCENT = 85;

// SessionEventsEntry/SessionEventsInventoryView/SessionEventsCompactResult
// carry the task-333 storage panel's event-log statistic card and compact run.
/** tl1696: 派发四态面板读面（与 internal/collabinbox/dispatch.go 的 json tag 对齐）。 */
export interface CollabSentDispatchRow {
  id: string;
  fromContactId: string;
  toContactId: string;
  fromRole?: string;
  toRole?: string;
  toTitle?: string;
  preview: string;
  delivery?: string;
  requireReply?: boolean;
  at: number;
  status: string;
  statusAt?: number;
  statusDetail?: string;
  replyPreview?: string;
  replyAt?: number;
}

export interface CollabSentDispatchSnapshot {
  rows: CollabSentDispatchRow[];
  total: number;
  returned: number;
  truncated: boolean;
  degraded?: boolean;
}

export interface SessionEventsEntry {
  path: string;
  name: string;
  eventsBytes: number;
  liveBytes: number;
  ratio: number;
  overLimit: boolean;
  open: boolean;
  busy: boolean;
  reclaimBytes: number;
  liveOverCap: boolean;
}

export interface SessionEventsInventoryView {
  entries: SessionEventsEntry[];
  overCount: number;
  mode: string;
  factor: number;
  capMB: number;
  /** task 1073: auto mode with cap=0 means the idle sweep is off — the panel
      shows an explicit notice instead of silently disabling maintenance. */
  idleSweepOff: boolean;
}

export interface SessionEventsCompactResult {
  path: string;
  name: string;
  round: number;
  before: number;
  after: number;
  freed: number;
  elapsedMs: number;
  skipped: boolean;
  error?: string;
}

// Task 338: monitoring-panel memory pages — WS time series points and the
// post-sample heap pie breakdown.
export interface PerfPoint {
  ts: string;
  workingSetMb: number;
  heapInuseMb: number;
  goroutines: number;
  handles: number;
  cpuPercent: number;
  // 任务 932: events 体量展示件——概览面板最下方 events 大小行读采样器
  // 落盘的 eventsMb（walkProjectsBytesMB 同一遍 walk 的读数）。
  eventsMb: number;
}

export interface PerfTimeSeriesView {
  enabled: boolean;
  available: boolean;
  intervalSeconds: number;
  points: PerfPoint[];
}

export interface HeapCategory {
  key: string;
  name: string;
  bytes: number;
  percent: number;
}

export interface HeapBreakdownView {
  path: string;
  sampledAt: string;
  totalBytes: number;
  categories: HeapCategory[];
}

// tl1456 资源管理器（命令面板 → 工具与诊断）的桥契约。字段以
// desktop/resource_snapshot.go 为准；Measured/Available=false 的语义是
// 「平台没答上来」，不是 0——面板照此显示「—/未提供」。
export interface ResourceProcessRow {
  name: string;
  pid: number;
  memoryBytes: number;
  uptimeSeconds: number;
  kind: string; // "main" | "child" | "grandchild" | "descendant"
  measured: boolean;
}

export interface ResourceRuntimeMemory {
  heapAllocBytes: number;
  heapInuseBytes?: number;
  heapSysBytes: number;
  heapObjects: number;
  sysBytes: number;
  goroutines: number;
  numGC: number;
  lastGCPauseMs: number;
}

export interface ResourceSystemMemory {
  totalBytes: number;
  availableBytes: number;
  available: boolean;
}

export interface ResourceSubagentRow {
  ref: string;
  name?: string;
  description?: string;
  origin?: string;
  startedAt: number; // unix milliseconds
}

export interface ResourceSnapshotView {
  ts: string;
  uptimeSeconds: number;
  memoryMetric?: string;
  main: ResourceProcessRow;
  children: ResourceProcessRow[];
  runtime: ResourceRuntimeMemory;
  system: ResourceSystemMemory;
  subagents: ResourceSubagentRow[];
}

// ConsolidationReport summarizes one "merge recovery copies" run.
export interface ConsolidationReport {
  mainPath: string;
  winnerPath: string;
  promoted: boolean;
  blockedByDivergence: boolean;
  /** tl1987: the default (auto-winner) merge declined — the main lineage was last written by a newer app instance. */
  blockedByNewerGeneration: boolean;
  normalizedMain: boolean;
  mainMessageCount: number;
  winnerMessageCount: number;
  trashed: string[];
  skippedNotCovered: string[];
  // notCoveredDetail explains each skippedNotCovered entry: how many events the
  // canonical transcript already holds and how many belong to that copy alone. A
  // copy with a large unique count is work a plain "merged" toast would hide.
  notCoveredDetail?: { path: string; shared: number; unique: number; reason?: string }[];
  skippedUnloadable: string[];
  /** Turns of the losing chain grafted onto the new main (task 90). */
  prefixed?: number;
  /** Where the losing chain rejoined, for the UI to explain which part was kept. */
  forkIndex?: number;
}

/** RecoveryCopyView is one recovery copy beside a conversation, with the split
 *  that decides whether merging it is housekeeping or a rescue. */
export interface RecoveryCopyView {
  path: string;
  /** label is the topic title the user gave this conversation; the filename is an
   *  internal id they never see, so it is only the fallback. */
  label: string;
  /** bytes and modified come straight from the directory entry, so the list can
   *  show them without opening anything. */
  bytes: number;
  modified: string;
  /** messages/shared/unique are only meaningful once scanned is true: measuring
   *  them means reading whole transcripts, which is why the list does not. */
  messages: number;
  shared: number;
  unique: number;
  scanned: boolean;
  /** tl1415 点10: user-turn count from the same measurement replay as messages;
   *  zero on an unscanned copy means "not measured", not "no turns". */
  turns: number;
  /** orphan marks a copy whose canonical transcript is gone: another line rather
   *  than a fork, so it cannot be merged. */
  orphan?: boolean;
}

export interface RecoveryCopyGroupView {
  mainPath: string;
  mainLabel: string;
  directory: string;
  mainExists: boolean;
  mainMessages: number;
  /** tl1415 点10: the main transcript's user-turn count, measured by the same
   *  scan; zero before the first scan. The summary row's turns column shows
   *  this (it used to show mainMessages under a turns header). */
  mainTurns: number;
  /** The canonical transcript's own size and mtime, so the table can show it on
   *  the same row the copies are read against. */
  mainBytes: number;
  mainModified: string;
  copies: RecoveryCopyView[];
}

/** RecoveryChainView is one candidate chain a merge could promote: a transcript as
 *  seen from one of its heads. a schema-2 log is a parent-pointer append log, each head names one chain tip
 *  chain back to the root, and a copy is a whole file that forked off - so a chain
 *  is complete on its own and "longest" is a number, not a guess. */
export interface RecoveryChainView {
  path: string;
  headId: string;
  label: string;
  isMain: boolean;
  selected: boolean;
  covered: boolean;
  messageCount: number;
  turns: number;
  lastActivity: string;
  bytes: number;
  preview: string;
  /** 任务 1019：超出面板重放预算的病态大会话降级行——只有文件身份读数，计数全零。 */
  degraded?: boolean;
}

/** In-memory preview of one candidate chain for the merge picker dialog.
 *  Mirrors agent.RecoveryChainPreview field for field. */
export interface RecoveryChainPreview {
  path: string;
  isMain: boolean;
  messageCount: number;
  turns: number;
  firstUserText: string;
  tailLines: string[];
  sharedWithMain: number;
  uniqueToChain: number;
  lastActivity: string;
  /** True when built by the tolerant loader (unnormalized/damaged copy): counts come from the summary pass. */
  degraded: boolean;
}

/** One flattened message of the full conversation-style preview feed. */
export interface RecoveryChainPreviewMessage {
  role: string;
  text: string;
}

export interface RecoveryChainSet {
  mainPath: string;
  mainLabel: string;
  chains: RecoveryChainView[];
  /** The chain with the most turns (message count only breaks ties). */
  longestPath: string;
  longestHead: string;
  /** 任务 1123：the chain with the most recent lastActivity, computed
   *  independently of longestPath/longestHead — a chain can be "longer"
   *  without being "newer" (or vice versa), so the panel labels each fact
   *  on its own row instead of folding them into one "且" claim. */
  newestPath: string;
  newestHead: string;
}

// 任务 1011 — 会话健康与自愈（设置页「工作阶段版本与修复」分区）。
/** One head of a schema-2 session log (mirrors agent.SessionHead). */
export interface SessionHeadView {
  id: string;
  kind: string;
  name?: string;
  parentHead?: string;
  forkFrom?: string;
  writer?: string;
  createdAt: string;
  lastActivity: string;
  retired: boolean;
  selected: boolean;
  covered: boolean;
  messageCount: number;
  turns?: number;
  preview?: string;
}
/** One multi-head conversation for the versions panel (需求 E). */
export interface SessionVersionGroupView {
  mainPath: string;
  mainLabel: string;
  directory: string;
  headCount: number;
  selected: string;
  suggest?: string;
  heads: SessionHeadView[];
}
/** tl1572: one pre-repair self-heal backup directory (<stem>.pre-repair-<stamp>)
 *  beside a session — the panel's 改写前备份 section lists these read-only.
 *  transcript is the backed-up main transcript inside the dir (empty when the
 *  backup was cleared); ownerPath is the live sibling session (empty when the
 *  owner is gone — an orphan backup, listed the same as any other).
 *  tl1646 (user ruling 2026-11-16): the tl1603 deletable/blockReason verdict
 *  fields are retired — orphan backups are deletable (the confirm dialog
 *  warns "only surviving copy, unrecoverable"), so the listing carries no
 *  per-row gate anymore. The delete bridge keeps its authoritative health
 *  gate, which the listing cannot afford. */
export interface PreRepairBackupView {
  dir: string;
  transcript?: string;
  ownerPath?: string;
  /** tl1787: the owner transcript sits inside a .trash bucket (the archive
   *  chain moved the host and its backups together) — an archived artifact,
   *  not a live session. The row is labeled and the delete gate lets it
   *  through; merging is refused until the conversation is restored. */
  ownerArchived?: boolean;
  /** tl1787 续作: the backup is registered in the owner's splice ledger
   *  (background autosplice or the manual merge) — the long chain is
   *  queryable from the ledger. */
  spliced?: boolean;
  /** tl1674b 阶段二: which trigger registered it — "auto" (background
   *  self-heal) or "manual" (the panel entry). Empty on legacy ledger files
   *  written before the source marker existed; the badge stays plain then. */
  splicedBy?: string;
  /** tl117A/包117-A: the degraded read-side marker of this registration
   *  (tl1674c semantics: "owner"/"backup"/"owner backup"; empty = both sides
   *  strict). Non-empty means the splice was registered as pure metadata on a
   *  load-repaired view — no projection was regenerated — so the badge must
   *  disclose "degraded" and state that a degraded registration can be
   *  registered but not merged again. */
  splicedDegraded?: string;
  label: string;
  stamp: string;
  bytes: number;
  files: number;
  modifiedAt: string;
}

/** tl1787 件3/B: the merge-back receipt — how many of the backup's unique
 *  leading turns were grafted onto the live owner main (graft only adds:
 *  existing lines stay byte-for-byte), and the owner's message count after
 *  the merge so the "history is queryable" check has an on-screen number.
 *  merged=false means the owner already contains every turn (nothing to do). */
export interface PreRepairMergeView {
  merged: boolean;
  grafted: number;
  ownerPath: string;
  afterMessages: number;
}

/** tl1919: read-only dry-run mergeability verdict for one pre-repair backup dir.
 *  Evaluated by the exact same backend target gate + agent.PlanGraftSessionExternalPrefix
 *  decision core as MergePreRepairBackup so scan verdicts and actual merge outcomes
 *  stay 1:1 consistent. */
export interface PreRepairMergeCheckView {
  dir: string;
  status: string;
  grafted: number;
  ownerMessages: number;
  ownerPath?: string;
  degraded?: string;
  side?: string;
  reasonCode?: string;
  reasonDetail?: string;
  /** tl2004: splice point for the merge preview. 0 = the whole backup chain
   *  prepends at the head (kinship/anchor channel); n>0 = the main line
   *  already holds the first n backup messages; -1 on blocked verdicts. */
  forkIndex?: number;
  /** tl2004: verdict came from the directory-kinship channel (backup directory
   *  name ties the backup to this main line; content-level admission passed). */
  kinship?: boolean;
}

/** tl1674b 阶段二: the manual-splice chain preview — the criteria verdict plus
 *  the segmented structure (shared prefix / lost old-chain segment / main-line
 *  continuation) the user confirms before registering. splicable=false means
 *  nothing to register (covered, no anchor…); reason then says why in plain
 *  language. ownerHealthy/healthCodes are a NOTICE, not a gate: a splice is a
 *  metadata-only operation and stays available for an unhealthy owner. */
export interface PreRepairSplicePreviewView {
  splicable: boolean;
  reason?: string;
  kind?: string;
  sharedPrefix?: number;
  splicePoint?: number;
  segmentStart?: number;
  segmentEnd: number;
  segmentMessages: number;
  ownerMessages: number;
  backupMessages: number;
  repairAt?: number;
  ownerHealthy: boolean;
  healthCodes?: string[];
  alreadyRegistered?: boolean;
  /** tl1674c: 降级读侧说明（折叠正本 dirty 降级时非空；空=两侧严格快照） */
  degraded?: string;
  ownerPath: string;
  backupDir: string;
}

/** tl1674b 阶段二: the manual-splice receipt. registered=false carries the
 *  reason (a legitimate covered/nothing-to-do outcome, not an error);
 *  registered=true carries the ledger readouts with source="manual" so the
 *  receipt is distinguishable from the background autosplice. */
export interface PreRepairSpliceReceiptView {
  registered: boolean;
  reason?: string;
  kind?: string;
  /** tl1674c: 降级读侧说明（与判据同口径，登记如实带同值） */
  degraded?: string;
  source?: string;
  splicePoint?: number;
  segmentMessages?: number;
  ownerMessages?: number;
  ownerPath: string;
  backupDir: string;
}

/** tl1603: one refusal line of the batch cleanup receipt. reason is a stable
 *  token the panel localizes; detail carries the raw backend text.
 *  tl1646: the "sole-copy" token is retired with the gate it named.
 *  tl1658: "permanent-only" — the tree cannot enter the recycle bin (over
 *  MAX_PATH and short-path staging infeasible); the only way out is an
 *  explicit user-confirmed permanent delete of that single item. */
export type PreRepairCleanupFailureReason =
  | "owner-unhealthy"
  | "gone"
  | "invalid"
  | "trash-failed"
  | "permanent-only";

export interface PreRepairCleanupFailureView {
  dir: string;
  label: string;
  reason: PreRepairCleanupFailureReason;
  detail?: string;
}

/** tl1603: the batch cleanup receipt — how many dirs went to the OS recycle
 *  bin (with their bytes) and which ones were refused, one line each.
 *  tl1658: staged counts the trashed items that went through the short-path
 *  transit (their recycle-bin restore lands in the staging dir, not the
 *  original location — the receipt discloses that when staged > 0). */
export interface PreRepairBatchCleanupView {
  trashed: number;
  trashedBytes: number;
  staged: number;
  failed: number;
  failures: PreRepairCleanupFailureView[];
}

/** tl1658: the single-delete verdict — the three states the panel copy must
 *  match exactly. trashed = it went to the recycle bin (viaStaging marks the
 *  short-path transit, whose restore location differs); permanentOnly =
 *  nothing was deleted, the recycle semantics is unreachable and the panel
 *  must offer the explicit "permanent delete is unrecoverable" dialog before
 *  calling DeletePreRepairBackupPermanent; anything else arrives as an error. */
export interface PreRepairDeleteView {
  trashed: boolean;
  viaStaging?: boolean;
  permanentOnly?: boolean;
  detail?: string;
}
/** One startup-scan finding (badge data; strictly read-only detection). */
export interface SessionHealthFindingView {
  path: string;
  label: string;
  codes: string[];
  detail: string;
  healed?: boolean;
  suggestHead?: string;
}
/** Read-only five-criteria readings (mirrors agent.SessionHealthReport). */
export interface SessionHealthReportView {
  path: string;
  healthy: boolean;
  issues?: { code: string; detail: string; suggestedAction?: string }[];
  heads?: SessionHeadView[];
  suggestedHeadId?: string;
  selectedHeadId?: string;
  projectionTokens?: number;
  windowTokens?: number;
  materializedMsgs?: number;
  eventChainMsgs?: number;
  logSchema?: number;
  headCount?: number;
  loadTimeout?: boolean;
  loadMillis?: number;
  /** tl1938 Diet 判定三值打点透出（omitempty，仅超窗评估时携带） */
  actualContextTokens?: number;
  estimatedProjectionTokens?: number;
  /** tl2015 验收③：估算段被禁用作裁剪依据的判定透出（omitempty） */
  estimateDisqualifiedForCut?: boolean;
}
/** One executed/skipped repair step. */
export interface SelfHealActionView {
  action: string;
  status: string;
  detail?: string;
}
/**
 * 任务 1116 件 1: the repair refilled the checkpoint (hydrate=done) but the
 * diet never ran and the projection is still over the model window. The panel
 * must not report a clean fix — it tells the user to rerun with Diet checked.
 */
export interface SelfHealOverflowWarningView {
  code: string;
  detail: string;
  suggestedAction: string;
  projectionTokens: number;
  windowTokens: number;
  dietActionNotRun: boolean;
  hydrateActionDone: boolean;
}
/** What one repair run produced (mirrors agent.SelfHealReport). */
export interface SelfHealReportView {
  path: string;
  backupDir?: string;
  actions: SelfHealActionView[];
  headFrom?: string;
  headTo?: string;
  healthy: boolean;
  repaired: boolean;
  /** 任务 1116 件 1: present when the repair left an over-window projection behind. */
  warning?: SelfHealOverflowWarningView;
}
/** One repair-log line (mirrors agent.RepairRecord). */
export interface SessionRepairRecordView {
  at: string;
  path: string;
  backupDir?: string;
  actions: SelfHealActionView[];
  before: string;
  after: string;
}

// 任务 1065：合成一次的参与分支读数（mirrors agent.HeadSynthesisItem）。
export interface HeadSynthesisItemView {
  path: string;
  unique: number;
  shared: number;
  uniqueToHead: number;
  archived: boolean;
}
// 任务 1065：合成结果报告（mirrors agent.HeadSynthesisReport）。
export interface HeadSynthesisReport {
  mainPath: string;
  headId?: string;
  winnerPath?: string;
  promoted: boolean;
  prefixed?: number;
  trashed: string[];
  items: HeadSynthesisItemView[];
  afterMessages: number;
  afterTurns: number;
  skipped: string[];
  // 任务 1146 返修2：v3-only 形态的生效读数——主线切到的 head（空=无需切换）
  // 与被清理（retire 标记）的落败 head 列表。
  switchedTo?: string;
  retiredHeads?: string[];
}

export interface DesktopShellStatusView {
  trayState: "probing" | "ready" | "unavailable";
  backgroundCloseAvailable: boolean;
  reason?: string;
}
// 任务 1006 — 实验室批量开关（范围×行为两轴）。Skipped 的 reason 码：
// danger_gate / precondition / not_bool_switch / no_bulk_setter。
export interface LabBulkSkipView {
  id: string;
  reason: string;
}
export interface LabBulkPlanView {
  scope: string;
  on: boolean;
  targets: string[];
  stableInScope: string[];
  skippedStable: string[];
  skipped: LabBulkSkipView[];
  /** 仅执行回执非空；预览为 null。 */
  applied?: string[];
  /** 恒 true：配置已写入，下次启动生效（987 需重启明示 → 重启两选项）。 */
  needsRestart: boolean;
}
import type { MarkdownImageView } from "./markdownImage";

// AppBindings is the hand-written mirror of the Wails-generated Go → TS method
// signatures. One doctrine since tl1842 (supersedes the earlier "generate is
// disabled, align by hand" notes inline): after ANY change to a bound App method,
// run `wails generate module` in desktop/ to refresh the gitignored wailsjs,
// mirror the change here, and let `pnpm typecheck` (its pretypecheck runs
// scripts/check-bridge-signatures.mjs) prove Go ↔ wailsjs ↔ AppBindings agree -
// a stale wailsjs or an unmirrored signature turns that check red.
//
// Types for native-feel bindings, used only by AppBindings and the dev mock.

/** InstalledVersion from desktop/version_switch.go: one pickable version tree (task 210). */
export interface VersionEntry {
  version: string;
  active: boolean;
  modTimeUnix: number;
  /** task 1259: a live process still executes from this tree - never delete/prune it. */
  occupied?: boolean;
  occupiedPIDs?: number[];
}

/** ForkNoticeState from desktop/fork_notice.go: the first-launch notice gate (task 670). */
export interface ForkNoticeState {
  shouldShow: boolean;
  version: string;
  enabled: boolean;
  muted: boolean;
}

/** Task 320: one row of the unified cross-session mail table (collabinbox.Entry). */
export interface CollabMailEntryView {
  id: string;
  from: string;
  fromSession?: string;
  to: string;
  toTitle?: string;
  at: number;
  threadId: string;
  hop?: number;
  cardId?: string;
  approver?: string;
  requireReply?: boolean;
  delivery?: string;
  bucket: string;
  /** Task 349n1: group-source stamp — the channel this mail was fanned out from (empty = point-to-point). */
  channel?: string;
  preview: string;
  delivered: boolean;
  read: boolean;
  dismissed?: boolean;
  decidedBy?: string;
  decidedAt?: number;
  pendingMe?: boolean;
  mine?: boolean;
  /** 任务 1016 增强项②: authoritative md behind a notification (reveal action). */
  refPath?: string;
  /** 任务461 P8③: identical-mail fold - 0/1 = no duplicates. */
  duplicateCount?: number;
}

/** Task 320: revision-stamped snapshot (collabinbox.Snapshot) — contract ①. */
export interface CollabMailSnapshotView {
  revision: string;
  /** 任务 464: cleanupRule = 会话删除时的清理语义（never|sender|receiver|both）。 */
  settings: { retention: string; cleanupRule?: string };
  total: number;
  returned: number;
  truncated: boolean;
  /** tl2231: 全库条目数（含已隐藏，与筛选无关）——信件页计数「筛选命中/全库总数」
   *  的分母；分子 = total。Go 侧无 omitempty，恒随快照返回。 */
  allTotal: number;
  entries: CollabMailEntryView[];
  /** 任务511: 锁繁忙时的降级读标记（degraded read）——空面板此时不是「没信」。 */
  degraded?: boolean;
}

/** 任务 980 ③: one entry's on-demand full-body view (collabinbox.MailDetail) —
 * the list stays preview-only, the detail popup fetches the complete text. */
export interface CollabMailDetailView {
  id: string;
  from: string;
  fromSession?: string;
  to: string;
  toTitle?: string;
  at: number;
  threadId: string;
  bucket: string;
  channel?: string;
  preview: string;
  /** 任务 1016 增强项②: mirrors the list entry's file reference (reveal action). */
  refPath?: string;
  /** Complete mail body, untruncated. */
  body: string;
}

/** Task 320 g: one conversation chain (collabinbox.Chain). */
export interface CollabMailChainView {
  threadId: string;
  participants: string[];
  count: number;
  firstAt: number;
  lastAt: number;
  preview: string;
  /** 任务 1016: mirrors the first entry's file reference (same reveal action). */
  refPath?: string;
  entries: CollabMailEntryView[];
}

/** Task 320 g: the chain view snapshot (collabinbox.ChainSnapshot). */
export interface CollabMailChainsView {
  revision: string;
  /** 任务 464: cleanupRule = 会话删除时的清理语义（never|sender|receiver|both）。 */
  settings: { retention: string; cleanupRule?: string };
  total: number;
  chains: CollabMailChainView[];
}

/** 任务 620: 立即清理的结果（desktop.CollabInboxCleanResult）——物理移除数 + 清理后的默认视图快照。 */
export interface CollabInboxCleanNowView {
  removed: number;
  snapshot: CollabMailSnapshotView;
}

// ── 任务 409: 群聊式协作视图（只读观察窗）─────────────────────────────
// 全部字段来自现有数据源（desktop.CollabView*）：状态词汇与 get_session_status
// 完全一致（running|queued|idle|unknown），不新造状态。

/** 409: 会话当前任务卡（进度维度复用任务卡状态机）。 */
export interface CollabViewCardView {
  id: string;
  title: string;
  status: string;
  updatedAt: number;
}

/** 409: 最近一条已投递往来（队列中的发送不算往来，与 320 契约 ② 同口径）。 */
export interface CollabViewExchangeView {
  from: string;
  to: string;
  preview: string;
  at: number;
  threadId?: string;
}

/** 409: 一行群聊名册（谁、什么状态、在办哪件事）。 */
export interface CollabViewSessionView {
  contactId: string;
  topicId?: string;
  title: string;
  purpose?: string;
  identityType?: string;
  state: string;
  lastActivity: number;
  unreadInbox: number;
  card?: CollabViewCardView;
  lastExchange?: CollabViewExchangeView;
}

/** 409: 一张总览快照（sessions 可为空——空目录渲染空态，不是错误）。 */
export interface CollabViewOverviewView {
  sessions: CollabViewSessionView[];
  generatedAt: number;
}

// 任务 419: run journal 读口视图（与 desktop/run_journal_app.go 的 JSON 形状
// 一一对应；运行日志=单会话流水线的持久记录）。
export interface RunJournalRunSummaryView {
  id: string;
  parentSession: string;
  tool: string;
  label: string;
  status: string;
  total: number;
  createdAt: number;
  endedAt: number;
}

export interface RunJournalMemberView {
  idx: number;
  memberId: string;
  label: string;
  profile: string;
  status: string;
  ref: string;
  error: string;
  preview: string;
  startedAt: number;
  endedAt: number;
}

export interface RunJournalHealthView {
  terminal: boolean;
  lastProgressAt: number;
  consecutiveFailures: number;
  leftoverRunning: number;
  membersTerminal: number;
  membersTotal: number;
}

export interface RunJournalTimelineEntryView {
  seq: number;
  at: number;
  kind: string;
  memberIdx: number;
  memberLabel: string;
  status: string;
  detail: string;
}

export interface RunJournalArtifactView {
  id: string;
  kind: string;
  title: string;
  ref: string;
  memberIdx: number;
  version: number;
  primary: boolean;
  publishedAt: number;
}

export interface RunJournalRunListResult {
  runs: RunJournalRunSummaryView[];
  generatedAt: number;
  error?: string;
}

export interface RunJournalRunDetailResult {
  run: RunJournalRunSummaryView;
  members: RunJournalMemberView[];
  health: RunJournalHealthView;
  timeline: RunJournalTimelineEntryView[];
  artifacts: RunJournalArtifactView[];
  error?: string;
}

/** 409/349: 频道名册一行。 */
export interface CollabChannelView {
  id: string;
  name: string;
  topic?: string;
  createdAt: number;
  hourlyLimit: number;
  members: string[];
  messages: number;
  // 803 additive（老群无主时缺省）：群主与逐成员明细——微信式群列表的
  // 群主标、详情页的类型徽标都以这两个字段为准。
  ownerType?: string;
  ownerId?: string;
  /** 任务 856 ⑤: 单副管理员（缺省=无）；仅 human 群主可任命，拥有邀请权。 */
  deputyId?: string;
  /** tl2099: 人类免扰开关（true=该群消息不产生人类通知；打开群仍可读全部记录）。 */
  humanMuted?: boolean;
  /** tl1721: 消息清空墓碑（缺省 0/undefined=未清空）；恢复后归零。 */
  clearedAt?: number;
  memberDetails?: CollabChannelMemberView[];
}

/** 803: 频道成员明细一行（type = "session" | "human"）。 */
export interface CollabChannelMemberView {
  contact: string;
  type: string;
  joinedAt: number;
}

/** 349: 每成员投递行（delivered/read 按成员各算，永不合并）。 */
export interface CollabChannelFanoutCellView {
  messageId: string;
  member: string;
  fanoutId: string;
  state: string;
  error?: string;
  deliveredAt?: number;
  readAt?: number;
}

/** 409: 频道内一行消息 + 其每成员投递标注。 */
export interface CollabChannelMessageView {
  id: string;
  sender: string;
  body: string;
  at: number;
  // 802: 取消墓碑时间（缺省 0/undefined=未撤回）——撤回后渲染「已取消」行。
  cancelledAt?: number;
  fanout?: CollabChannelFanoutCellView[];
  // tl1406 发布期路由注记：仅在发送返回值上出现（历史读零污染）。
  // routedTo=实际排队投递的成员；deputyless=true=human 群无副管理员且未 @，
  // 本次零投递（前端据此提示「没人收到」）。
  routedTo?: string[];
  deputyless?: boolean;
}

/** 任务 856 ③: 对话链（会话↔会话协作流）聚合一行——pairId 为稳定无序对键。 */
export interface CollabDirectChainPairView {
  pairId: string;
  a: string;
  b: string;
  count: number;
  firstAt: number;
  lastAt: number;
  preview: string;
}

/** 任务 856 ③: 对话链列表快照（revision 戳；human 端点与频道信不出现）。 */
export interface CollabDirectChainSnapshotView {
  revision: string;
  total: number;
  pairs: CollabDirectChainPairView[];
}

/** tl2147: one replay row — the inbox entry view plus the mail's full
 * untruncated body. The replay is a read surface (bubble text and the search
 * index both need the complete text); the list faces keep the 160-rune
 * triage preview untouched. Old backends may omit `body` → consumers fall
 * back to `preview` (读路径两形态兼容). */
export type CollabDirectChainEntryView = CollabMailEntryView & { body?: string };

/** 任务 856 ③: 一条对话链的只读回放（双向时间线，旧→新，来源 intact）。 */
export interface CollabDirectChainReadView {
  pairId: string;
  a: string;
  b: string;
  entries: CollabDirectChainEntryView[];
}

/** 409: 一次频道读取（频道头 + 最近消息，旧→新）。 */
export interface CollabChannelReadView {
  channel: CollabChannelView;
  messages: CollabChannelMessageView[];
}

/** 802: 一次撤回的结果（349 Cancel 墓碑语义的 JSON 形状）。 */
export interface CollabChannelCancelResultView {
  messageId: string;
  channel: string;
  cancelledAt: number;
  cancelledQueued: number;
  alreadyDelivered: number;
  alreadyCancelled: boolean;
}

/** tl1721: 一次消息清空的结果（ClearHistory 软删除墓碑的 JSON 形状）。 */
export interface CollabChannelClearResultView {
  channel: string;
  clearedAt: number;
  clearedMessages: number;
  cancelledQueued: number;
  alreadyDelivered: number;
  /** true=墓碑已存在且本次前移（恢复后再清空=全新清空，false）。 */
  wasCleared: boolean;
}

interface NativeConfirmRequest {
  title: string;
  message: string;
  detail: string;
  confirmLabel: string;
  cancelLabel: string;
  destructive: boolean;
}

interface DesktopWindowState {
  width: number;
  height: number;
  x: number;
  y: number;
  maximised: boolean;
}
// 任务 805: the storage migration views (shared shape over the v4 backfill
// and the v5 import; the panel renders both with one two-step confirm flow).
export interface SessionStorageMigrationEntryView {
  sessionId: string;
  status: string;
  reason?: string;
  targetPath?: string;
  mapping?: string;
  fromCount?: number;
  toCount?: number;
  deltaCount?: number;
  title?: string;
}

export interface SessionStorageMigrationPlanView {
  kind: "v4-backfill" | "v5-import";
  mode?: string;
  sourceRoot: string;
  v5StoreFound: boolean;
  entries: SessionStorageMigrationEntryView[];
  skipCount: number;
  appendCount: number;
  rebuildCount: number;
  conflictCount: number;
  failCount: number;
  totalDeltaMessages: number;
  generatedAt: string;
  // tl1287④: v5 registry pre-check — the panel warns BEFORE the confirm when
  // the registry is missing or unreadable (every session then falls back to
  // the default directory).
  registryFile?: string;
  registryFound?: boolean;
  registryError?: string;
}

export interface SessionStorageMigrationReportView {
  kind: "v4-backfill" | "v5-import";
  verified: boolean;
  sourceUnmoved: boolean;
  backup: { dir?: string; files?: number; bytes?: number };
  appendCount: number;
  rebuildCount: number;
  skipCount: number;
  conflictCount: number;
  failCount: number;
  touchedFiles: number;
  accounting: string;
  losses: string[];
  finishedAt: string;
  entries?: SessionStorageMigrationEntryView[];
}

// tl1227: one schema-2 session as the lab action card sees it. Status is
// pending / active (open in this app, will be skipped) / migrated / skipped /
// failed; active never gets a silent retry, it asks the user to close the tab.
export interface EventLogMigrationSessionView {
  sessionPath: string;
  label: string;
  logBytes: number;
  messages: number;
  status: "pending" | "active" | "migrated" | "skipped" | "failed";
  detail?: string;
  active?: boolean;
}

export interface EventLogMigrationScanView {
  sessions: EventLogMigrationSessionView[];
  scanned: number;
  /** Self-heal *.pre-repair-* snapshot trees, deliberately excluded. */
  backups: number;
  elapsedMs: number;
  error?: string;
}

export interface EventLogMigrationRunView {
  sessions: EventLogMigrationSessionView[];
  migrated: number;
  active: number;
  skipped: number;
  failed: number;
  elapsedMs: number;
}

// tl1287⑤: 迁移备份（*.dagbak-tl1227）清理——plan 只读给清单与体量，run
// 现算清单执行（不信任 plan 时刻的列表）。
export interface EventLogBackupCleanupPlanView {
  backups: { path: string; bytes: number; modifiedAt: number }[];
  deletable: { path: string; bytes: number; modifiedAt: number }[];
  keepPath?: string;
  keepBytes?: number;
  deleteBytes: number;
  /** >0 时清理被拒绝：仍有会话未迁移。 */
  remainingMigrations: number;
  error?: string;
}

export interface EventLogBackupCleanupRunView {
  deleted: number;
  deletedBytes: number;
  failed: number;
  keptPath?: string;
  details?: string[];
  // tl1573-r2 缺陷③：逐行结局（保留份在最前，其余按删除顺序=时间从新到旧）。
  // 可选：旧包（包92 及更早）的后端不带 rows——结果面板用 plan 清单合成行兜底。
  rows?: EventLogBackupCleanupRunRow[];
}

/** tl1573-r2 缺陷③：结果表格的行——一份备份的执行结局。 */
export interface EventLogBackupCleanupRunRow {
  path: string;
  bytes: number;
  /** unix millis */
  modifiedAt: number;
  outcome: "deleted" | "failed" | "kept";
  /** 仅 failed 时给一行原因。 */
  detail?: string;
}

export interface AppBindings extends ModelSettingsBindings, SessionCatalogBindings, ProjectTreeOrganizationBindings, HistoryCatalogBindings, TaskCatalogBindings, BlankProjectBindings, QualityFloorBindings, SessionTitleBindings, ScrollDiagnosticBindings, RemoteProjectBindings, MCPAppBindings, PinnedContextBindings, FollowupBindings {
  /** Task 36 Phase 1: answer an app:takeover-request prompt; false when stale. */
  ResolveTakeoverDecision(marker: string, accept: boolean): Promise<boolean>;
  // 892A 分组嵌套+会话整理（ManageSessions 工具族）：手写契约补全——wailsjs 生成物已有
  // 这 11 个方法，_CheckGenToApp 防线抓出 AppBindings 缺声明（出包构建红现场补，892B 前端片
  // 接 UI 时可按需把宽类型细化为结构类型）。
  AgentManageSessions(action: string, payload: string): Promise<string>;
  ManageSessions(action: string, payload: string): Promise<string>;
  ManageSessionsList(): Promise<ManageSessionsListResult>;
  CreateProjectGroup(scope: string, workspaceRoot: string, title: string): Promise<ManageSessionsGroupResult>;
  CreateSessionGroup(scope: string, workspaceRoot: string, topicId: string, title: string, parentId: string): Promise<ManageSessionsGroupResult>;
  DeleteProjectGroup(groupId: string, cascade: boolean, confirm: boolean): Promise<ManageSessionsGroupResult>;
  SetProjectGroup(workspaceRoot: string, groupId: string): Promise<ManageSessionsGroupResult>;
  DeleteSessionGroup(scope: string, workspaceRoot: string, groupId: string, dryRun: boolean, cascade: boolean): Promise<ManageSessionsGroupResult>;
  RenameProjectGroup(groupId: string, title: string): Promise<ManageSessionsGroupResult>;
  RenameSessionGroup(scope: string, workspaceRoot: string, groupId: string, title: string): Promise<ManageSessionsGroupResult>;
  // 参数名对齐 Go 签名（manage_sessions.go: ReorderTopicInGroup(scope,
  // workspaceRoot, topicID, groupID, index)）——旧声明把 groupId/topicId 名字
  // 写反（位置类型相同不影响 wails 调用，但按名传参会踩坑），任务 950 接线时修正。
  ReorderTopicInGroup(scope: string, workspaceRoot: string, topicId: string, groupId: string, index: number): Promise<ManageSessionsGroupResult>;
  RollbackManageOperation(opId: string): Promise<ManageSessionsGroupResult>;
// AppBindings is the hand-written React-to-Go contract. _CheckGeneratedBindings
// catches generated methods missing here; update this interface and typecheck.
  // Fire-and-forget diagnostic from the transcript controller: how long a switch-tab
  // stage actually took. Breadcrumbs already measure these but never leave memory, so a
  // slow switch could not be diagnosed from desktop.log (see desktop/tab_timing.go).
  ReportTabSwitchTiming(tabID: string, stage: string, ms: number): Promise<void>;
  // General form of the same channel: one line per fork-feature event the frontend wants in
  // desktop.log. The fork's features are mostly frontend-side and had no way to reach the log.
  ReportFrontendLog(feature: string, level: string, message: string, detail: string): Promise<void>;
  // tl2310 分层关联计时回传：一次 hydrate 的前端段（validity/assemble/viewport）
  // + 实测数①②③ 打包成 JSON payload 一次性带回，Go 侧与该 tab 最近一次
  // SetActiveTab 的 backend 段合并输出单行聚合日志（desktop/switch_trace.go）。
  // Optional: 测试替身与旧后端没有该方法（调用点用 ?.，诊断不反噬功能）。
  ReportSwitchTrace?(tabID: string, payload: string): Promise<void>;
  // Task 360: one frontend jank event (label + reason + performance snapshot +
  // sampled frames + breadcrumbs) as a JSON object string; the backend appends
  // it to logs/perf/jank-YYYYMMDD.jsonl. Optional: older backends drop it
  // silently (the call sites use ?. so diagnostics never break features).
  ReportJankRecord?(record: string): Promise<void>;
  // Serve pool remote gateway (Settings → 集成与连接 → 本地服务器服务).
  // lan_hosts (tl1536): phone-reachable IPv4 addresses, best-first — the QR
  // block builds http://<host>:<port>?token=<token> from these.
  ServePoolStatus(): Promise<{ enabled: boolean; running: boolean; bind: string; addr: string; port: number; token: string; listen: string; lan_hosts: string[]; base_override: string }>;
  SetServePoolEnabled(enabled: boolean): Promise<void>;
  // tl1539: persist the QR connect base override (config key
  // serve_connect_base_override; empty = default lan mode). Storage-only -
  // the gateway neither reads it nor restarts on change.
  SetServePoolConnectBase(base: string): Promise<void>;
  GatewayToken(): Promise<string>;
  ServePoolAddress(): Promise<string>;
  AddAuthorizedWriteDir(scope: 0 | 1, dir: string): Promise<void>;
  AddAuthorizedWriteDirForTab(tabId: string, scope: 0 | 1, dir: string): Promise<void>;
  // One selectable session for the write-directory panel's session picker
  // (#9623): the tab to target, a display title, its session roots, and
  // whether it is the active tab (the picker default).
  ListSessionWriteDirs(): Promise<{ tabId: string; title: string; session: string[]; active: boolean }[]>;
  RemoveAuthorizedWriteDirForTab(tabId: string, scope: 0 | 1, dir: string): Promise<void>;
  // User-global common directories (Settings → Permissions): honored for every
  // project/session without approval, including subdirectories.
  AddGlobalWriteDir(dir: string): Promise<void>;
  // winnerPath: empty lets the backend take the fullest loadable copy; a path picked
  // from the chain list names that branch as the winner explicitly.
  ConsolidateSessionRecoveryCopies(path: string, winnerPath?: string): Promise<ConsolidationReport>;
  ConsolidateTopicRecoveryCopies(scope: string, workspaceRoot: string, topicID: string): Promise<ConsolidationReport>;
  ForceConsolidateSessionRecoveryCopies(path: string, winnerPath?: string): Promise<ConsolidationReport>;
  // Task 203: is this conversation open in two live tabs of this window? The
  // merge surface refuses while it is, so the dual writer is resolved first.
  IsConversationDualOpen(sessionPath: string): Promise<boolean>;
  PreviewRecoveryChain(mainPath: string, chainPath: string): Promise<RecoveryChainPreview>;
  PreviewRecoveryChainMessages(mainPath: string, chainPath: string, limit?: number): Promise<RecoveryChainPreviewMessage[]>;
  ForceConsolidateTopicRecoveryCopies(scope: string, workspaceRoot: string, topicID: string): Promise<ConsolidationReport>;
  ListRecoveryCopyGroups(): Promise<RecoveryCopyGroupView[]>;
  ScanRecoveryCopyGroup(mainPath: string): Promise<RecoveryCopyGroupView>;
  ListRecoveryChains(mainPath: string): Promise<RecoveryChainSet>;
  // tl1572: 版本与副本面板的「改写前备份」分区——自愈/Diet 改写前的整目录
  // 备份（<stem>.pre-repair-<stamp>）枚举，纯目录读数（见 Go pre_repair_backups.go）。
  ListPreRepairBackups(): Promise<PreRepairBackupView[]>;
  // tl1603: 改写前备份的手动清理——先过宿主健康闸，通过后整目录送 OS 回收
  // 站（可从系统回收站原位还原）；拒绝即人话原因。
  // tl1658: 返回裁决视图（trashed / viaStaging / permanentOnly）——超长路径
  // 收不进桶且短路径中转也不可行时，裁决交前端出「永久删除不可恢复」明示
  // 弹窗，确认后才走 DeletePreRepairBackupPermanent。
  // tl1834 件4: force=true 旁路健康闸——前端对失败清单明示确认（强制删除
  // 弹窗）后才传入；gone/trash-failed 等物理失败 force 也照实拒绝。
  DeletePreRepairBackup(dir: string, force: boolean): Promise<PreRepairDeleteView>;
  DeletePreRepairBackupPermanent(dir: string, force: boolean): Promise<void>;
  DeletePreRepairBackups(dirs: string[], force: boolean): Promise<PreRepairBatchCleanupView>;
  // tl1787 件3/B: 把改写前备份里主线缺失的独有历史接回活宿主主线（1.34
  // graft 合并体系同一执行核：只增不改，纯本地零 token）；宿主已归档/孤儿
  // 备份拒绝并给人话原因。
  MergePreRepairBackup(dir: string): Promise<PreRepairMergeView>;
  // tl1919: 只读 dry-run 预判单条 pre-repair 备份可合并性（与 MergePreRepairBackup
  // 共用同一目标闸与 agent.PlanGraftSessionExternalPrefix 判定原语，零写入）。
  CheckPreRepairMergeability(dir: string): Promise<PreRepairMergeCheckView>;
  // tl1674b 阶段二: 手动拼接入口（自动自愈之外的人工路径）——链预览（纯读
  // 数：判据分段结构+健康提示+幂等读数）与手动登记（同一判据/同一档案袋，
  // 登记 source=manual，与自动可观测区分）。纯元信息操作：主线转录与事件
  // 日志逐字节不动。
  PreviewPreRepairSplice(dir: string): Promise<PreRepairSplicePreviewView>;
  MergePreRepairSplice(dir: string): Promise<PreRepairSpliceReceiptView>;
  // 任务 1011: session health / self-heal / versions panel (需求 E).
  ListSessionVersionGroups(): Promise<SessionVersionGroupView[]>;
  ListSessionHealthFindings(): Promise<SessionHealthFindingView[]>;
  InspectSessionHealthFor(path: string): Promise<SessionHealthReportView>;
  RepairSessionFor(path: string, promoteHead: boolean, hydrate: boolean, diet: boolean): Promise<SelfHealReportView>;
  ListSessionRepairRecordsFor(path: string): Promise<SessionRepairRecordView[]>;
  PickGlobalWriteDir(): Promise<string>;
  // Authorized write-directory management (#9167).
  QueryAuthorizedWriteDirs(): Promise<{ project: string[]; global: string[]; session: string[] }>;
  RemoveAuthorizedWriteDir(scope: 0 | 1, dir: string): Promise<void>;
  RemoveGlobalWriteDir(dir: string): Promise<void>;
  // Optimistic-concurrency write mode (#9213): when enabled, path-bound file
  // writers skip the whole-path serialization wait and use write-if-unchanged
  // stale-content detection instead.
  /** Task 374fix: returns a restart-effect warning when the live rebuild is
   * deferred — the save itself has landed and must not be bounced. */
  SetOptimisticWrite(enabled: boolean): Promise<string>;
  TrashTopicForce(topicID: string): Promise<void>;
  AnswerQuestionForTab(tabID: string, id: string, answers: QuestionAnswer[]): Promise<void>;
  // 任务806 要素①: the ask panel's first selection/typed edit signals the
  // backend to stop the autopilot auto-decide timer. No-op on the backend for
  // every prompt class without a timer.
  NotifyAskInteractionForTab(tabID: string, id: string): Promise<void>;
  // 任务844: the ask panel's hover (mousemove, throttled by the caller)
  // signals the backend to reset the auto-decide window, bounded by the
  // backend's absolute hover budget. No-op without a timer.
  NotifyAskActivityForTab(tabID: string, id: string): Promise<void>;
  // 任务849: the ask panel's takeover toggle. true parks the auto-decide
  // timer and its absolute hover budget outright (the user declared
  // themselves present; the ask waits indefinitely), false releases it and
  // re-arms a fresh window. Resolves false when no timed ask consumed the
  // toggle — the frontend rolls its button state back on that.
  NotifyAskTakeoverForTab(tabID: string, id: string, taking: boolean): Promise<boolean>;
  // 任务991: the background-ask toast's click hop. Re-arms a fresh
  // auto-decide window + fresh hover budget (the task-178 re-presented
  // semantics) — deliberately NOT the 806 stop-the-timer signal: a click
  // that switches tabs must not hang the run if the user walks away.
  // No-op for unknown tabs and prompt classes without a timer.
  NotifyAskReattachForTab(tabID: string, id: string): Promise<void>;
  // Task 333: event-log rotation gate + storage panel actions. The mode/threshold
  // setters write config and push into the agent save path immediately (no restart).
  SetEventsAutoRotation(mode: string): Promise<void>;
  SetEventsRotation(factor: number, capMB: number): Promise<void>;
  SessionEventsInventory(): Promise<SessionEventsInventoryView>;
  CompactSessionEvents(path: string): Promise<SessionEventsCompactResult>;
  CompactAllSessionEvents(maxRounds: number): Promise<SessionEventsCompactResult[]>;
  // 任务 997: 概览 events 卡片的「当前对话」读数——本 tab 会话自身 events
  // 日志的字节数（Go 侧单文件 stat，零遍历）。0 = 无会话/读不到（前端渲染
  // 为「-」，不冒充零大小）。
  TabSessionEventsSize(tabID: string): Promise<number>;
  // Task 447 capsule: read-only directory of the persisted sub-agent
  // transcripts owned by one parent session (newest first, capped).
  ListSubagentsByParent(sessionPath: string): Promise<SubagentArtifactView[]>;
  // Task 447 capsule: one sub-agent transcript through the same preview
  // pipeline as PreviewSession (same HistoryMessage shape).
  ReadSubagentSession(sessionPath: string, ref: string): Promise<HistoryMessage[]>;
  // Task 558 capsule: remove one ended sub-agent record (transcript, sidecars,
  // and metadata — the files, not just the row), and clear every ended record
  // at once (running invocations kept; resolves how many were removed).
  DeleteSubagentRecord(sessionPath: string, ref: string): Promise<void>;
  ClearEndedSubagents(sessionPath: string): Promise<number>;
  // 任务616 capsule: persist-first message send into one sub-agent's mailbox,
  // steered immediately when that sub-agent is running in this process.
  SendSubagentMessage(sessionPath: string, ref: string, summary: string, text: string): Promise<SubagentSendReceiptView>;
  // tl1447 缺陷②: 「继续」续轮桥——静默子代理的活性处置通道（固定载荷
  // persist-first；不挂 experimental_subagent_messaging 开关）。
  ContinueSubagentForSession(sessionPath: string, ref: string): Promise<SubagentSendReceiptView>;
  SetSwitchTraceSampling(enabled: boolean): Promise<void>;
  SwitchTraceSamplingEnabled(): Promise<boolean>;
}

// ── tl1746 phase 1: 任务面板只读直读视图类型（手写，与 Go JSON 同构）────
// 口径与 tl.py 对齐：优先级 = prio_mark 列；待办 = 非 done/verified/cancelled；
// 完成 = done+verified。分布按原值分组（空串桶前端显示「未标」）。

/** One distribution bucket (status / domain / priority). */
export interface TasklistCount {
  key: string;
  count: number;
}

/** 总览 tab：四统计卡 + 分布（cached=true 表示 30s 窗口内缓存命中）。 */
export interface TasklistOverview {
  path: string;
  total: number;
  pending: number;
  done: number;
  cancelled: number;
  byStatus: TasklistCount[];
  byDomain: TasklistCount[];
  byPriority: TasklistCount[];
  openByDomain: TasklistCount[];
  openByPriority: TasklistCount[];
  generatedAt: string;
  cached: boolean;
}

/** 任务列表 tab 单行。 */
export interface TasklistTaskRow {
  num: number;
  title: string;
  status: string;
  priority: string;
  domain: string;
  createdAt: string;
  doneAt: string;
  leftover: string;
  blockReason: string;
  groupTag: string;
  /** tl2160 第12项：commit_ref 备注列（watching 行观察期解析源——
   *  「观察期 20261216→20261230」现行格式；其余行为普通备注前端零消费）。 */
  note: string;
  /** tl2420：排期目标包号。0 = 未排期（旧库无列恒 0，读侧 Go 降级）。 */
  targetPack?: number;
}

/** 任务列表 tab 筛选（全部可省略 = 不过滤）。offset：tl2159 懒加载续载分页。
 *  targetPack（tl2420）：0=不过滤；-1=仅未排期；>0=精确包号。 */
export interface TasklistQueryFilters {
  status?: string;
  priority?: string;
  domain?: string;
  search?: string;
  createdFrom?: string;
  createdTo?: string;
  limit?: number;
  offset?: number;
  targetPack?: number;
}

/** 任务列表 tab 结果（rows 已在 Go 侧保证非 null 空数组）。limited（tl2159
 * 批次语义）= 本页之后还有更多行（滚动到底续载下一批 offset）。 */
export interface TasklistQueryResult {
  path: string;
  rows: TasklistTaskRow[];
  total: number;
  limited: boolean;
  elapsedMs: number;
}

/** tl2159 详情弹窗：body + 完整元数据 + notes 时间线 + 可编辑字段内容哈希
 * （护栏2 比对基准——保存请求带回，Go 重读比对不一致拒写）。 */
export interface TasklistTimelineEntry {
  at: string;
  field: string;
  from: string;
  to: string;
}

export interface TasklistTaskDetail {
  num: number;
  title: string;
  status: string;
  priority: string;
  domain: string;
  createdAt: string;
  doneAt: string;
  leftover: string;
  blockReason: string;
  commitRef: string;
  body: string;
  groupTag: string;
  /** tl2420：排期目标包号；0 = 未排期（旧库无列恒 0）。 */
  targetPack?: number;
  hash: string;
  timeline: TasklistTimelineEntry[];
}

/** tl2420：versions 表一行（包级元数据）。status=released → target 锁定
 * （tl.py set --target 拒改），前端下拉据此置灰。 */
export interface TasklistVersion {
  pack: number;
  version: string;
  releaseDate: string;
  status: string;
  note: string;
}

/** tl2420：ListTasklistVersions payload。旧库无 versions 表 → hasTable=false
 * + 空数组（前端下拉退化为「未排期」单项，不报错）。 */
export interface TasklistVersionsResult {
  path: string;
  hasTable: boolean;
  versions: TasklistVersion[];
}

/** tl2159 编辑保存请求（六字段送编辑器全量态；Go diff 后只传变化字段给
 * tl.py——零变化不 spawn）。targetPack（tl2420）：0=未排期；变化走
 * tl.py set --target（released 拒改在 tl.py 兜底）。 */
export interface TasklistTaskSaveRequest {
  path: string;
  num: number;
  baseHash: string;
  title: string;
  body: string;
  status: string;
  priority: string;
  domain: string;
  targetPack?: number;
}

/** tl2159 保存结果：conflict=true（护栏2）时前端保持编辑器并提示外部修改；
 * ok=false（护栏3）时 error 携带 tl.py stderr 原文，编辑内容保留可重试。 */
export interface TasklistTaskSaveResult {
  ok: boolean;
  conflict: boolean;
  error: string;
  output: string;
  num: number;
}

/** tl2159 护栏1：python+tl.py 可用性探测（面板加载时调用；不可用 → 编辑
 * 按钮置灰只读，优雅降级）。 */
export interface TasklistWriteProbe {
  available: boolean;
  reason: string;
  python: string;
  scriptPath: string;
}

/** tl2160 第10项：面板内新建请求（title/domain/prio 必填——tl.py add
 * 20261205 令；body 可选）。编号由 tl.py 自增分配（claims 台账语义单点）。
 * status（tl2292）：初始状态，"" = tl.py 默认 pending；Go 侧白名单仅
 * 面板三态 pending/in_progress/blocked（终态不入新建）。 */
export interface TasklistTaskAddRequest {
  path: string;
  title: string;
  body: string;
  priority: string;
  domain: string;
  status: string;
}

/** tl2160 第10项：新建结果。num=tl.py 分配的编号（回执解析失败时 0，
 * 不阻塞 ok）；error 携带校验/tl.py stderr 原文。 */
export interface TasklistTaskAddResult {
  ok: boolean;
  error: string;
  output: string;
  num: number;
}

/** 实验室「测试连接」结果（readOnly 恒 true——探测句柄同样 mode=ro）。 */
export interface TestTasklistDBResult {
  path: string;
  ok: boolean;
  tasks: number;
  error: string;
  readOnly: boolean;
}

/** tl1775「浏览器打开」结果（tl2363 兜底刷新：缺失/过期先跑 export --no-xlsx，
 * 失败不拦截打开——refreshError 带回原因提示已打开旧看板）。 */
export interface TasklistBoardOpenResult {
  path: string;
  stale: boolean;
  opened: boolean;
  error: string;
  /** tl2363: true = 本次点击实际跑了 tl.py export。 */
  refreshed: boolean;
  /** tl2363: 刷新耗时毫秒（未触发/未成功为 0）。 */
  refreshMs: number;
  /** tl2363: 刷新失败原因（空=成功或未触发）。 */
  refreshError: string;
}

/** tl2573：对话本地链接目标一次可信解析的可区分结果（对齐 Go LocalLinkTargetView）。 */
export interface LocalLinkTargetView {
  status: "exists" | "missing" | "no-root" | "outside" | "invalid" | "denied" | "unknown";
  /** 规范化绝对路径（exists / missing / denied 给出，其余为空串）。 */
  path: string;
  isDir: boolean;
  /** 存在且通过 opener 门禁（可执行目标存在但不可用默认应用打开）。 */
  openable: boolean;
}

export interface AppBindings extends ToolRecoveryBindings, ModelSettingsBindings, StorageSettingsBindings, SessionCatalogBindings, ProjectTreeOrganizationBindings, HistoryCatalogBindings, TaskCatalogBindings, BlankProjectBindings, QualityFloorBindings, SessionTitleBindings, ScrollDiagnosticBindings, RemoteProjectBindings, MCPAppBindings, PinnedContextBindings, FollowupBindings {
  /** Task 36 Phase 1: answer an app:takeover-request prompt; false when stale. */
  ResolveTakeoverDecision(marker: string, accept: boolean): Promise<boolean>;
  Platform(): Promise<string>;
  AnswerPromptForTab?(tabID: string, turnID: string, id: string, answers: QuestionAnswer[]): Promise<void>;
  SteerInboxItemForTurn?(tabID: string, turnID: string, itemID: string): Promise<{ itemId: string; disposition: string; error?: string; paused?: boolean }>;
  EnqueueInboxSteerForTurn?(tabID: string, turnID: string, display: string, submit: string, idempotency: string): Promise<{ itemId: string; disposition: string; position: number; paused: boolean; idempotent?: boolean; error?: string }>;
  MinimiseMainWindow(): Promise<void>;
  ToggleMaximiseMainWindow(): Promise<void>;
  IsMainWindowMaximised(): Promise<boolean>;
  CloseMainWindow(): Promise<void>;
  // ── Heartbeat ──
  HeartbeatListTasks(): Promise<unknown>;
  /** tl1206: 开轮仲裁记账查询——某会话最近一次开轮结果与跳过原因。
   *  生成物（App.d.ts）有、手写契约现场补齐（_CheckGenToApp 防线，L894 同先例）。 */
  WakeLedgerFor(sessionPath: string): Promise<GeneratedAppstate.WakeLedgerEntry | boolean>;
  HeartbeatReloadTasks(): Promise<unknown>;
  HeartbeatSaveTasks(tasks: unknown): Promise<void>;
  HeartbeatReloadConfig(): Promise<unknown>;
  HeartbeatSaveConfig(update: unknown): Promise<unknown>;
  HeartbeatTriggerNow(id: string): Promise<void>;
  HeartbeatGenerateID(): Promise<string>;
  Submit(input: string): Promise<void>;
  SubmitToTab(tabID: string, input: string): Promise<void>;
  SubmitToTabWithID(tabID: string, input: string, submissionID: string): Promise<void>;
  StartTurnForTab?(tabID: string, input: string, submissionID: string): Promise<{ turnId: string; status: string; disposition?: "turn_started" | "management_handled"; runtimeEpoch?: string; submissionId?: string; /** tl2256 R4 B1: the admission-time minted transcript id for this submission; the optimistic row adopts it before any history page lands. */ messageId?: string }>;
  SubmitDisplay(display: string, input: string): Promise<void>;
  SubmitDisplayToTab(tabID: string, display: string, input: string): Promise<void>;
  SubmitDisplayToTabWithID(tabID: string, display: string, input: string, submissionID: string): Promise<void>;
  SubmitDeliveryRecoveryToTab(tabID: string, display: string, input: string): Promise<void>;
  SubmitDeliveryRecoveryToTabWithID(tabID: string, display: string, input: string, submissionID: string): Promise<void>;
  SubmitInvocationsToTab(tabID: string, display: string, input: string, invocations: InvocationRequest[]): Promise<void>;
  SubmitInvocationsToTabWithID(tabID: string, display: string, input: string, invocations: InvocationRequest[], submissionID: string): Promise<void>;
  SubmitInitialGoalToTab(
    tabID: string,
    goal: string,
    display: string,
    input: string,
    invocations: InvocationRequest[],
    collaborationMode: string,
    toolApprovalMode: string,
  ): Promise<string[]>;
  SubmitInitialGoalToTabWithID(tabID: string, goal: string, display: string, input: string, invocations: InvocationRequest[], collaborationMode: string, toolApprovalMode: string, submissionID: string): Promise<string[]>;
  SubmitEditedDisplayToTab(tabID: string, display: string, input: string, original: string): Promise<void>;
  SubmitEditedDisplayToTabWithID(tabID: string, display: string, input: string, original: string, submissionID: string): Promise<void>;
  RunShell(command: string): Promise<void>;
  RunShellForTab(tabID: string, command: string): Promise<void>;
  Steer(text: string): Promise<void>;
  SteerForTab(tabID: string, text: string): Promise<void>;
  InboxSnapshot(tabID: string): Promise<{
    revision: number;
    paused: boolean;
    recovered: boolean;
    recoveredCount?: number; sessionPath?: string;
    items: Array<{
      id: string;
      intent: string;
      state: string;
      preview: string;
      byteSize: number;
      source?: string;
      position: number;
      blockReason?: string;
      /** 任务998：inbox CreatedAt（RFC3339 UTC，time.Time JSON）——队列行入
       *  队时刻；旧宿主缺此字段时前端不渲染时间。 */
      createdAt?: string;
    }>;
    itemsCount: number;
    bytes: number;
    maxItems: number;
    maxBytes: number;
  }>;
  // Task 234 (upstream #10547): optional attachment-reader bridges. The
  // desktop host may not expose them (this fork has no draft-credential or
  // session-attachment store); MessageAttachments guards each call with a
  // typeof check and degrades to the workspace attachment path.
  ReadDraftImageForTab?(tabID: string, token: string): Promise<string>;
  ReadSessionAttachmentForTab?(tabID: string, digest: string, offset: number): Promise<{ data?: string; nextOffset: number; done: boolean }>;
  // tl2193: promoted from the optional Task-234 family to a required member —
  // the desktop host now exposes the tab-scoped reader (owning-tab root, same
  // single-source contract as the ForTab save family below).
  AttachmentDataURLForTab(tabID: string, path: string): Promise<string>;
  EnqueueInboxSteer(tabID: string, display: string, submit: string, idempotency: string): Promise<{ itemId: string; disposition: string; position: number; paused: boolean; idempotent?: boolean; error?: string }>;
  EnqueueInboxSteerForTurn?(tabID: string, turnID: string, display: string, submit: string, idempotency: string): Promise<{ itemId: string; disposition: string; position: number; paused: boolean; idempotent?: boolean; error?: string }>;
  /** tl2485 r2: structured steer 走同一 EnqueueInbox 注入点；旧宿主缺此绑定。 */
  EnqueueInboxSteerWithInvocations?(tabID: string, display: string, submit: string, invocations: InvocationRequest[], idempotency: string): Promise<{ itemId: string; disposition: string; position: number; paused: boolean; idempotent?: boolean; error?: string }>;
  EnqueueInboxSteerForTurnWithInvocations?(tabID: string, turnID: string, display: string, submit: string, invocations: InvocationRequest[], idempotency: string): Promise<{ itemId: string; disposition: string; position: number; paused: boolean; idempotent?: boolean; error?: string }>;
  SteerInboxItem(tabID: string, itemID: string): Promise<{
    itemId: string; disposition: string; position: number; paused: boolean; idempotent?: boolean; error?: string;
  }>;
  SteerInboxItemForTurn?(tabID: string, turnID: string, itemID: string): Promise<{
    itemId: string; disposition: string; position: number; paused: boolean; idempotent?: boolean; error?: string;
  }>;
  ReadInboxItem(tabID: string, id: string): Promise<{ id: string; displayText: string; rawText: string; submitText: string }>;
  UpdateInboxItem(tabID: string, id: string, display: string, submit: string): Promise<void>;
  DeleteInboxItem(tabID: string, id: string): Promise<void>;
  MoveInboxItem(tabID: string, id: string, toIndex: number): Promise<void>;
  /** Task 221#6: cross-session mailbox unread count for this tab's session
   * (mailbox badge semantics; read-only probe, never advances the seen cursor). */
  /** Task 366: the drain-merge tier (off | same_sender | all) the shelf's
   * cross-hint needs to explain why manual merge-next is unavailable. */
  GetCollabInboxMergeMode(): Promise<string>;
  /** Task 381: the fast-switch staging directory override (empty = default). */
  SetStagingDir(dir: string): Promise<void>;
  UnreadMailCount(tabID: string): Promise<number>;
  SetInboxPaused(tabID: string, paused: boolean): Promise<void>;
  RetryInboxItem(tabID: string, id: string): Promise<void>;
  RefreshInboxItem(tabID: string, id: string): Promise<void>;
  InboxHasItems(tabID: string): Promise<boolean>;
  Cancel(): Promise<void>;
  CancelTab(tabID: string): Promise<void>;
  CancelTabWithResult(tabID: string): Promise<{ tabId: string; cancelled: boolean; ownerElsewhere: boolean; noRunningTurn: boolean }>;
  /** 任务461-P7 三级终止: each press advances one level (graceful → force
   * grace → force). Optional: hosts without it fall back to CancelTab. */
  CancelStopForTab?(tabID: string): Promise<void>;
  // Fork: clear a heartbeat task's goal once it stops being goal-driven (#31).
  ClearGoalForHeartbeatTopic(topicID: string): Promise<void>;
  // Fork: connectivity probe plus TTFT/TPS measurements (#33).
  TestProviderModelTimed(p: ProviderView, model: string, key: string): Promise<{ ok: boolean; ttftMs?: number; generationMs?: number; outputTokens?: number; tps?: number; preview?: string; error?: string }>;
  CancelTabWithInboxItems(tabID: string, itemIDs: string[]): Promise<void>;
  CancelTabWithInboxItemsResult?(tabID: string, itemIDs: string[]): Promise<{ discardedItemIds: string[]; warning?: string }>;
  InterruptTurnForTab?(tabID: string, turnID: string): Promise<void>;
  InterruptTurnWithInboxItemsForTab?(tabID: string, turnID: string, itemIDs: string[]): Promise<{ discardedItemIds: string[]; warning?: string }>;
  TurnEventsForTab?(tabID: string, afterSeq: number): Promise<TurnEventReplayView>;
  Approve(id: string, allow: boolean, session: boolean, persist: boolean): Promise<void>;
  ApproveTab(tabID: string, id: string, allow: boolean, session: boolean, persist: boolean): Promise<void>;
  ApproveTabForTurn?(tabID: string, turnID: string, runtimeEpoch: string, id: string, allow: boolean, session: boolean, persist: boolean): Promise<void>;
  ResolvePlanDecision(id: string, action: "start_execution" | "revise_plan" | "exit_plan"): Promise<void>;
  ResolvePlanDecisionTab(tabID: string, id: string, action: "start_execution" | "revise_plan" | "exit_plan"): Promise<void>;
  ResolvePlanDecisionTabForTurn?(tabID: string, turnID: string, runtimeEpoch: string, id: string, action: "start_execution" | "revise_plan" | "exit_plan"): Promise<void>;
  ResolveRecovery(id: string, action: string, feedback: string): Promise<void>;
  ResolveRecoveryTab(tabID: string, id: string, action: string, feedback: string): Promise<void>;
  ResolveRecoveryTabForTurn?(tabID: string, turnID: string, runtimeEpoch: string, id: string, action: string, feedback: string): Promise<void>;
  SetRecoveryCheckpointEnabled(enabled: boolean): Promise<void>;
  SetRecoveryCheckpointEnabledTab(tabID: string, enabled: boolean): Promise<void>;
  RecoveryCheckpointEnabled(): Promise<boolean>;
  RecoveryCheckpointEnabledTab(tabID: string): Promise<boolean>;
  AnswerQuestion(id: string, answers: QuestionAnswer[]): Promise<void>;
  AnswerMCPInteractionForTab(
    tabID: string,
    id: string,
    action: "accept" | "decline" | "cancel",
    content: Record<string, unknown> | null,
  ): Promise<void>;
  AnswerMCPInteractionForTurn?(tabID: string, turnID: string, runtimeEpoch: string, id: string, action: "accept" | "decline" | "cancel", content: Record<string, unknown> | null): Promise<void>;
  AnswerPromptForTab?(tabID: string, turnID: string, id: string, answers: QuestionAnswer[]): Promise<void>;
  ResolvePromptForTab?(tabID: string, promptID: string, turnID: string, runtimeEpoch: string, kind: string, answer: {
    questions?: QuestionAnswer[]; allow?: boolean; session?: boolean; persist?: boolean;
    action?: string; feedback?: string; content?: Record<string, unknown> | null;
  }): Promise<void>;
  PendingPromptIdentitiesForTab?(tabID: string): Promise<Array<{ promptId: string; turnId: string; runtimeEpoch?: string; kind: string }>>;
  ReplayPendingPromptIdentitiesForTab?(tabID: string): Promise<Array<{ promptId: string; turnId: string; runtimeEpoch?: string; kind: string }>>;
  /** tl1541「已确认/知道了」：放弃该 tab 全部 pending prompt（徽章+卡片同源清，活回合后端配对取消）。返回放弃数。 */
  AcknowledgePendingPromptsForTab?(tabID: string): Promise<number>;
  ReplayPendingPrompts(): Promise<void>;
  ReplayPendingPromptsForTab(tabID: string): Promise<void>;
  // 任务408 异步决策点回访：持久待批卡片（回归汇总 + 撤回臂）。
  PendingDecisionCardsForTab?(tabID: string): Promise<Array<{ id: string; kind: string; summary: string; turnId?: string; createdAt: string; state: string; outcome?: string }>>;
  WithdrawPendingCardForTab?(tabID: string, promptID: string): Promise<void>;
  SetPlanMode(on: boolean): Promise<void>;
  SetMode(mode: string): Promise<void>;
  // Returns auto-allowed prompt ids; unlisted prompts remain pending (#6432).
  SetModeForTab(tabID: string, mode: string): Promise<string[] | void>;
  SetAutoApproveTools(on: boolean): Promise<void>;
  SetCollaborationMode(mode: string): Promise<void>;
  SetCollaborationModeForTab(tabID: string, mode: string): Promise<void>;
  SetToolApprovalMode(mode: string): Promise<void>;
  // Same drained-prompt-id contract as SetModeForTab.
  SetToolApprovalModeForTab(tabID: string, mode: string): Promise<string[] | void>;
  // Task 595 four-tier single-select (ask|auto|yolo|autopilot): picking an
  // attended tier while autopilot holds leaves autopilot in the same call.
  SetApprovalTierForTab(tabID: string, tier: string): Promise<string[] | void>;
  // Atomically applies the controller-facing composer profile and reports any
  // approval prompts drained by the resulting tool-approval posture.
  SetComposerProfileForTab(tabID: string, collaborationMode: string, toolApprovalMode: string, goal: string): Promise<string[] | void>;
  SetGoal(goal: string): Promise<void>;
  SetGoalForTab(tabID: string, goal: string): Promise<void>;
  ResumeGoalForTab(tabID: string): Promise<boolean>;
  PauseGoalForTab(tabID: string): Promise<boolean>;
  ClearGoal(): Promise<void>;
  ClearGoalForTab(tabID: string): Promise<void>;
  Compact(): Promise<void>;
  CompactForTab(tabID: string): Promise<void>;
  /** tl1723：focus 透传变体——focus 字符串直送压缩核心（对齐斜杠 /compact <focus> 语义），trigger 仍为 ui。 */
  CompactForTabWithFocus(tabID: string, focus: string): Promise<void>;
  NewSession(): Promise<void>;
  NewSessionForTab(tabID: string): Promise<void>;
  ClearSession(): Promise<SessionClearResult>;
  ClearSessionForTab(tabID: string): Promise<SessionClearResult>;
  /** tl1379：重置会话费用——只清费用记账（ledger+标量+分来源），token 统计不动；契约对齐 desktop App.ResetSessionCostForTab（手写契约；桥变更后 regenerate 同步，见 AppBindings 头注）。 */
  ClearSessionCost(): Promise<void>;
  ClearSessionCostForTab(tabID?: string): Promise<void>;
  History(): Promise<HistoryMessage[]>;
  HistoryForTab(tabID: string): Promise<HistoryMessage[]>;
  HistoryPage(beforeTurn: number, limit: number): Promise<HistoryPage>;
  HistoryPageForTab(tabID: string, beforeTurn: number, limit: number): Promise<HistoryPage>;
  // Windowed history paging (supersedes HistoryPageForTab for tab history).
  HistorySliceForTab(tabID: string, req: HistorySliceRequest): Promise<HistorySlice>;
  // 任务 560：会话加载分阶段文案——该 tab 正在执行的 history 读阶段名（既有
  // 埋点名，如 live-index-load / cold-eventlog）；空串=无进行中的读或阶段未知。
  // 纯内存读（sync.Map），无任何 IO。
  HistoryLoadPhase(tabID: string): Promise<string>;
  HistoryContentForTab(tabID: string, ref: HistoryContentRef, chunkIndex: number): Promise<HistoryContentChunk>;
  HistoryCheckpointTurnsForTab(tabID: string): Promise<number[]>;
  Checkpoints(): Promise<CheckpointMeta[]>;
  CheckpointsForTab(tabID: string): Promise<CheckpointMeta[]>;
  // 任务 1023：未入档输入对账（只读）——checkpoint 里有、transcript 里没有的 user 输入。
  // UnfiledInputs 是活跃 tab 的无参版本；1023 阶段0 漏声明，出包构建基于新 wailsjs
  // 重新生成后被 _CheckGenToApp 防线抓出，此处补齐。
  UnfiledInputs(): Promise<import("./types").UnfiledInputView[]>;
  UnfiledInputsForTab(tabID: string): Promise<import("./types").UnfiledInputView[]>;
  Rewind(turn: number, scope: string): Promise<void>;
  RewindForTab(tabID: string, turn: number, scope: string): Promise<void>;
  PreviewRewindForTab(tabID: string, turn: number, scope: string): Promise<import("./types").RewindPlanView>;
  CommitRewindForTab(tabID: string, planID: string, turn: number, scope: string): Promise<import("./types").RewindResultView>;
  EditAndResendForTab(tabID: string, turn: number, display: string, input: string, original: string): Promise<{ ok: boolean; error?: string; branch?: string; tabId?: string; tab?: TabMeta }>;
  UndoRewindForTab(tabID: string, transactionID: string): Promise<import("./types").RewindResultView>;
  PreviewWorkspaceFileRevertForTab(tabID: string, path: string): Promise<import("./types").RewindPlanView>;
  CommitWorkspaceFileRevertForTab(tabID: string, planID: string, resolution: string): Promise<import("./types").RewindResultView>;
  Fork(turn: number): Promise<TabMeta>;
  ForkForTab(tabID: string, turn: number): Promise<TabMeta>;
  ForkWorktreeForTab(tabID: string, turn: number): Promise<import("./forkWorktree").ForkWorktreeResultView>;
  SummarizeFrom(turn: number): Promise<void>;
  SummarizeFromForTab(tabID: string, turn: number): Promise<void>;
  SummarizeUpTo(turn: number): Promise<void>;
  SummarizeUpToForTab(tabID: string, turn: number): Promise<void>;
  // 任务 1024：草稿优化——辅助模型改写输入栏草稿（结构化+无歧义），
  // 成功返回改写文本，失败/超时由 Go 侧静默降级返回空串。
  // 任务 1052：contextBudgetKB 是用户在弹窗里选的上下文长度档
  // （2/5/10/20KB；0 = 默认 10KB，Go 侧守 20KB 上界）。
  RewriteDraftForTab(tabID: string, draft: string, context: string, contextBudgetKB: number): Promise<string>;
  ListSessions(): Promise<SessionMeta[]>;
  ListSessionsForTab(tabID: string): Promise<SessionMeta[]>;
  // tl-1177b 方案B：图墙卡片 hover 时按需取最近用户消息摘录（尾窗实时计算，
  // 不依赖列表字段；空数组 = 该会话无可识别摘录，前端回落原生 title）。
  SessionTailExcerpts(sessionPath: string): Promise<string[]>;
  // tl-1188 返修：hover 浮层补结尾 agent 消息（只渲染用户摘录没有信息量）。
  // 尾窗同源实时计算；空串 = 尾窗内无可显示的 assistant 回复。
  SessionTailAgentReply(sessionPath: string): Promise<string>;
  ListTrashedSessions(): Promise<SessionMeta[]>;
  ResumeSession(path: string): Promise<HistoryMessage[]>;
  ResumeSessionForTab(tabID: string, path: string): Promise<HistoryMessage[]>;
  ResumeSessionPage(path: string, limit: number): Promise<HistoryPage>;
  ResumeSessionPageForTab(tabID: string, path: string, limit: number): Promise<HistoryPage>;
  OpenChannelSessionForTab(tabID: string, path: string): Promise<HistoryMessage[]>;
  OpenChannelSessionPageForTab(tabID: string, path: string, limit: number): Promise<HistoryPage>;
  PreviewSession(path: string): Promise<HistoryMessage[]>;
  QuerySessionTakeover(tabId: string): Promise<import("./types").SessionTakeoverView | null>;
  TakeoverSession(tabId: string, mode: "wait" | "interrupt"): Promise<void>;
  DeleteSession(path: string): Promise<void>;
  DeleteRecoveryCopy(path: string): Promise<void>;
  /** 任务 1064：版本面板手动删除分支（用户显式选择，不要求覆盖证明，落回收站）。 */
  DeleteRecoveryBranch(path: string): Promise<void>;
  /** 任务 1064：版本面板删除 v3 head（retire 标记；当前选中 head 后端拒绝）。 */
  DeleteSessionVersionHead(mainPath: string, headId: string): Promise<void>;
  /** tl1415 点9：清空合并历史——把 meta 头镜像（head_id/head_count）复位为
   *  单链默认；纯账面重置，转录/事件日志/副本文件零触碰。tl1280 头重放退役
   *  后该字段无人维护，合并完的会话靠它清掉陈旧的「N 版本」徽标。 */
  ClearSessionMergeHistory(mainPath: string): Promise<void>;
  /** 任务 1368：整对话级删除——主文件（含 v3 事件日志与侧车）入会话回收站
   *  （RestoreSession 可整体还原），全部副本+副本侧车入可恢复 .trash（1064
   *  forced 归档链路）。mainTrashed=false 表示主线本就不在（orphan 组）。 */
  DeleteConversationWithCopies(mainPath: string): Promise<{ mainTrashed: boolean; copiesArchived: number }>;
  GetRecoveryLineage(key: { scope: string; workspaceRoot?: string; topicId: string; path?: string; recordClassification?: boolean }): Promise<RecoveryLineageView>;
  GetSessionVersionState(key: { scope: string; workspaceRoot?: string; topicId: string; path?: string; recordClassification?: boolean }): Promise<import("./types").SessionVersionStateView>;
  SetActiveSessionVersion(request: import("./types").RecoveryPreferenceRequest): Promise<void>;
  /** 任务 1065：选 HEAD 反向合成最长链（继承 1.34 合并规则：轮次优先推荐 +
   *  tail 预览 + 选定 HEAD 后把其余分支独有事件并入主线，重复事件零双份）。 */
  SynthesizeSessionHeads(mainPath: string, headId: string): Promise<HeadSynthesisReport>;
  RetrySessionRecovery(request: import("./types").RecoveryPreferenceRequest): Promise<void>;
  ReconcileRecoveryVersions(key: { scope: string; workspaceRoot?: string; topicId: string; path?: string }): Promise<void>;
  ChooseRecoveryBranch(request: import("./types").RecoveryPreferenceRequest): Promise<void>;
  CleanRecoveryLineage(request: RecoveryCleanupRequest): Promise<RecoveryCleanupResult>;
  RestoreSession(path: string): Promise<void>;
  PurgeTrashedSession(path: string): Promise<void>;
  PurgeRecoveryCopy(path: string): Promise<void>;
  RenameSession(path: string, title: string): Promise<void>;
  RenameSessionHead(path: string, headId: string, name: string): Promise<void>;
  ScanPromptHistory(nonce: string): Promise<PromptHistoryResult>;
  ListWorkspaces(): Promise<WorkspaceView[]>;
  PickWorkspace(): Promise<string>;
  SwitchWorkspace(path: string): Promise<string>;
  RemoveWorkspace(path: string): Promise<void>;
  ContextUsage(): Promise<ContextInfo>;
  ContextUsageForTab(tabID: string): Promise<ContextInfo>;
  // tl1657: in-flight compaction pass snapshot for pending-card reconciliation —
  // a pass that opened before the webview attached (resume-triggered compaction)
  // never delivered CompactionStarted, so the refresh batch polls this and
  // synthesizes the card. running=false → build nothing.
  CompactionStateForTab(tabID: string): Promise<CompactionStateView>;
  Balance(): Promise<BalanceInfo>;
  BalanceForTab(tabID: string): Promise<BalanceInfo>;
  UsageStats(req: UsageStatsRequest): Promise<UsageStatsRange>;
  Jobs(): Promise<JobView[]>;
  ListTasks(): Promise<TaskSnapshot[]>;
  CurrentTaskSessionID(): Promise<string>;
  ListTasksForSession(sessionID: string): Promise<TaskSnapshot[]>;
  GetTask(taskID: string): Promise<TaskSnapshot | null>;
  ListTaskEvents(taskID: string, afterSequence: number): Promise<TaskEvent[]>;
  StopTask(taskID: string, expectedVersion: number, reason: string, idemKey: string): Promise<ControlResult>;
  CancelTask(taskID: string, expectedVersion: number, reason: string, idemKey: string): Promise<ControlResult>;
  RequeueTask(taskID: string, expectedVersion: number, idemKey: string): Promise<ControlResult>;
  OpenTaskSession(taskID: string): Promise<ControlResult>;
  ListTasksForTab(tabID: string): Promise<TaskSnapshot[]>;
  ListTaskEventsForTab(tabID: string, taskID: string, afterSequence: number): Promise<TaskEvent[]>;
  StopTaskForTab(tabID: string, taskID: string, expectedVersion: number, reason: string, idemKey: string): Promise<ControlResult>;
  CancelTaskForTab(tabID: string, taskID: string, expectedVersion: number, reason: string, idemKey: string): Promise<ControlResult>;
  RequeueTaskForTab(tabID: string, taskID: string, expectedVersion: number, idemKey: string): Promise<ControlResult>;
  OpenTaskSessionForTab(tabID: string, taskID: string): Promise<ControlResult>;
  JobsForTab(tabID: string): Promise<JobView[]>;
  CancelJob(jobID: string): Promise<boolean>;
  CancelJobForTab(tabID: string, jobID: string): Promise<boolean>;
  CancelJobsForTab(tabID: string, jobIDs: string[]): Promise<JobCancelBatchView>;
  // tl1479: one background job's recent output for the capsule's bash output
  // detail — the non-consuming snapshot read (bash_output's cursor untouched).
  JobOutputForTab(tabID: string, jobID: string): Promise<JobOutputView>;
  // tl1209: terminate ONE running foreground (synchronous) sub-agent by
  // transcript ref; the child unwinds with a cancelled outcome while the turn
  // keeps running. Background jobs keep stopping through CancelJobForTab.
  CancelSubagentForTab(tabID: string, ref: string): Promise<boolean>;
  ActiveWorkForTab(tabID: string): Promise<ActiveWorkView>;
  BackgroundRuntimes(): Promise<BackgroundRuntimeView[]>;
  // Task 557: running foreground (synchronous) sub-agents across all tabs and
  // detached runtimes — the third running-work source next to jobs and the
  // background runtime list.
  RunningSubagents(): Promise<ForegroundSubagentView[]>;
  RevealBackgroundRuntime(tabID: string): Promise<TabMeta>;
  WorkspaceConflictForTab(tabID: string): Promise<WorkspaceConflictView>;
  RevealWorkspaceWriterForTab(tabID: string): Promise<TabMeta>;
  CloseTabWithPolicy(tabID: string, policy: "keep_running" | "stop_and_close"): Promise<void>;
  ToolResultForTab(tabID: string, toolID: string): Promise<{ args: string; output: string; execution?: import("./types").WireShellExecution; mcpApp?: import("./types").MCPAppPresentation } | null>;
  Meta(): Promise<Meta>;
  MetaForTab(tabID: string): Promise<Meta>; DismissTodoBatchForTab(tabID: string, batchKey: string): Promise<void>;
  Commands(): Promise<CommandInfo[]>;
  Capabilities(): Promise<CapabilitiesView>;
  MCPServers(): Promise<ServerView[]>;
  MCPCapabilityMatrix(): Promise<{
    views: Array<{ id: string; layer: string; state: string; negotiated: boolean; detail: string }>;
    hostProfile: string;
  }>;
  MCPMarketplace(query: string): Promise<MCPMarketplaceView>;
  MCPMarketplaceResolve(registryName: string): Promise<MCPMarketplaceEntry>;
  SkillsSettings(): Promise<SkillsSettingsView>;
  // tl1422: external agent one-click import (commands/skills/MCP).
  AgentImportScan(): Promise<AgentImportScanView>;
  AgentImportImport(requests: AgentImportRequestView[]): Promise<AgentImportReceiptView>;
  CapabilityDiagnostics(includeSessionRuntime: boolean): Promise<CapabilityDiagnosticsReport>;
  RuntimeDoctor(): Promise<RuntimeDoctorReport>;
  Plugins(): Promise<PluginView[]>;
  PlanPluginInstall(source: string, options: PluginInstallOptions): Promise<string>;
  InstallPlugin(source: string, options: PluginInstallOptions): Promise<string>;
  RemovePlugin(name: string): Promise<void>;
  SetPluginEnabled(name: string, enabled: boolean): Promise<void>;
  UpdatePlugin(name: string): Promise<string>;
  PluginDoctor(name: string): Promise<PluginView>;
  // Extension UI (stage 8b2): enumerate handshake-declared extension actions
  // for the command palette, invoke one, and deliver a form surface's values
  // (or {cancelled: true} on dismissal) back to the owning sidecar.
  ExtensionActions(tabID: string): Promise<ExtensionActionView[]>;
  InvokeExtensionAction(tabID: string, name: string, args: Record<string, string>): Promise<string>;
  SubmitExtensionForm(tabID: string, pluginID: string, surfaceID: string, values: Record<string, unknown>): Promise<void>;
  InstallMCPServer(input: MCPServerInput): Promise<MCPInstallResult>;
  UpdateMCPServer(name: string, input: MCPServerInput): Promise<void>;
  RemoveMCPServer(name: string): Promise<void>;
  AuthenticateMCPServer(name: string): Promise<void>;
  ReconnectMCPServer(name: string): Promise<void>;
  ClearMCPServerAuthentication(name: string): Promise<void>;
  PickSkillFolder(): Promise<string>;
  PickPluginFolder(): Promise<string>;
  AddSkillPath(path: string): Promise<void>;
  RemoveSkillPath(path: string): Promise<void>;
  SetSkillPathEnabled(path: string, enabled: boolean): Promise<void>;
  RefreshSkills(): Promise<void>;
  ReloadCommands(): Promise<void>;
  SetSkillEnabled(name: string, enabled: boolean): Promise<void>;
  SetSkillImplicitInvocation(enabled: boolean): Promise<void>;
  AvailableSubagentTools(): Promise<MCPToolView[]>;
  CreateSubagentProfile(input: SubagentProfileInput): Promise<string>;
  UpdateSubagentProfile(name: string, scope: string, input: SubagentProfileInput): Promise<void>;
  DeleteSubagentProfile(name: string, scope: string): Promise<void>;
  SetSubagentProfileModel(name: string, ref: string): Promise<void>;
  SetSubagentProfileEffort(name: string, level: string): Promise<void>;
  TrySubagentProfile(input: SubagentProfileInput, task: string): Promise<string>;
  CancelTrySubagentProfile(): Promise<void>;
  SetMCPServerEnabled(name: string, enabled: boolean): Promise<void>;
  SlashArgs(input: string): Promise<SlashArgsResult>;
  ListDir(rel: string): Promise<DirEntry[]>;
  ListDirForTab(tabID: string, rel: string): Promise<DirEntry[]>;
  SearchFileRefs(query: string): Promise<DirEntry[]>;
  SearchFileRefsForTab(tabID: string, query: string): Promise<DirEntry[]>;
  ReadFile(rel: string): Promise<FilePreview>;
  ReadFileForTab(tabID: string, rel: string): Promise<FilePreview>;
  ResolveMarkdownImageForTab(tabID: string, source: string): Promise<MarkdownImageView>;
  WorkspaceRevisionForTab(tabID: string): Promise<{ revisions: WorkspaceRevisions; watchState: "active" | "degraded" | "unavailable" }>;
  WorkspaceChanges(tabID: string): Promise<WorkspaceChangesView>;
  WorkspaceChangeDetail(tabID: string, path: string): Promise<WorkspaceChangeDetailView>;
  WorkspaceTurnChanges(tabID: string, sessionPath: string, turn: number, resultID: string): Promise<TurnChanges>;
  WorkspaceTurnChangeDetail(tabID: string, sessionPath: string, turn: number, resultID: string, path: string): Promise<TurnFileChange | null>;
  TurnCheckLog(tabID: string, sessionPath: string, toolID: string, resultID: string): Promise<{ output: string; truncated: boolean } | null>;
  GitBranches(): Promise<string[]>;
  GitCheckout(branch: string): Promise<void>;
  WorkspaceGitHistory(tabID: string, path: string): Promise<GitCommitView[]>;
  WorkspaceGitCommitDetail(tabID: string, hash: string, path: string): Promise<GitCommitDetailView>;
  OpenWorkspacePath(rel: string): Promise<void>;
  OpenWorkspacePathForTab(tabID: string, rel: string): Promise<void>;
  SaveRemoteWorkspaceFileForTab(tabID: string, rel: string): Promise<string>;
  ResolveWorkspacePathForTab(tabID: string, rel: string): Promise<string>;
  /** 任务 1060：转录选中路径菜单的存在性探针——返回可开的绝对路径，空串=不显示两项；契约对齐 desktop App.ResolveOpenablePathForTab（手写契约；桥变更后 regenerate 同步，见 AppBindings 头注）。 */
  ResolveOpenablePathForTab(tabID: string, path: string): Promise<string>;
  /** tl1641：产物栏 dock 行菜单「在文件管理器中显示/在内置终端打开」的 reveal 探针——与 open 探针共用解析+存在性判定面，但不套 opener 可执行门禁（reveal/cd 不执行目标，.ps1 等类型同样可用）；空串=不显示两项。契约对齐 desktop App.ResolveRevealablePathForTab（手写对齐）。 */
  ResolveRevealablePathForTab(tabID: string, path: string): Promise<string>;
  RenameWorkspaceEntryForTab(tabID: string, rel: string, newName: string): Promise<string>;
  TrashWorkspaceEntriesForTab(tabID: string, rels: string[]): Promise<WorkspaceFileOpsResult>;
  DeleteWorkspaceEntriesPermanentForTab(tabID: string, rels: string[]): Promise<WorkspaceFileOpsResult>;
  ExternalOpeners(): Promise<ExternalOpenersView>; ExternalOpenersForTab(tabID: string): Promise<ExternalOpenersView>;
  SetPreferredExternalOpener(id: string): Promise<void>;
  OpenWorkspaceInExternalOpener(id: string): Promise<void>;
  OpenWorkspaceInExternalOpenerForTab(tabID: string, id: string): Promise<void>; OpenLocalPathInExternalOpener(path: string, id: string): Promise<void>; SaveLocalPathAs(path: string): Promise<string>;
  RevealWorkspacePath(rel: string): Promise<void>;
  RevealWorkspacePathForTab(tabID: string, rel: string): Promise<void>;
  RevealPath(path: string): Promise<void>;
  OpenLocalPath(path: string): Promise<void>;
  /** tl1565：附件卡片「复制内容」读桥——opener 家族读侧延伸（normalize +
   *  可执行拒绝 + symlink 落点门禁同 OpenLocalPath；目录/二进制/超 2MiB 诚实
   *  报错不截断）。契约对齐 desktop App.ReadLocalTextFile（手写声明；桥变更后
   *  regenerate 同步，见 AppBindings 头注）。 */
  ReadLocalTextFile(path: string): Promise<string>;
  /** tl2573：对话本地链接目标的存在性探针——逐态可区分（exists / missing /
   *  no-root / outside / invalid / denied / unknown），旧探针的空串不再兼任
   *  「不存在」与「无法确认」两种语义；openable 与 exists 分别判定。契约对齐
   *  desktop App.ResolveLocalLinkTargetForTab（手写契约；桥变更后 regenerate
   *  同步，见 AppBindings 头注）。 */
  ResolveLocalLinkTargetForTab(tabID: string, path: string): Promise<LocalLinkTargetView>;
  SavePastedImage(dataUrl: string): Promise<string>;
  SaveClipboardImage(): Promise<string>;
  /** tl2193：tab 作用域附件落盘/预览读——根=「消息所属 tab 的 workspace
   *  root」，与 rx 读侧同源（单一真相源）；不再锚后端活动 tab（20261212 启动
   *  激活竞态曾把 Global 会话的粘贴落进 Harry_Potter 项目目录）。未知 tab /
   *  无根 tab 拒绝报错，不静默猜测。契约对齐 desktop App.SavePastedImageForTab
   *  等一族（手写声明；桥变更后 regenerate 同步，见 AppBindings 头注）。 */
  SavePastedImageForTab(tabID: string, dataUrl: string): Promise<string>;
  SaveClipboardImageForTab(tabID: string): Promise<string>;
  SavePastedFileForTab(tabID: string, name: string, dataUrl: string): Promise<string>;
  SavePastedAudioForTab(tabID: string, name: string, dataUrl: string): Promise<string>;
  SavePastedVideoForTab(tabID: string, name: string, dataUrl: string): Promise<string>;
  /** tl2193/153候：截图确认保存的 tab 作用域形态——根=所属 tab 的 workspace
   *  root（与粘贴链 ForTab 家族同一真相源），未知/无根 tab 报错拒绝不猜测。
   *  ScreenshotOverlay confirm 有 tabId 时走本槽。 */
  SaveScreenshotAttachmentForTab(tabID: string, dataUrl: string): Promise<string>;
  AttachDroppedForTab(tabID: string, path: string): Promise<DroppedItem>;
  /** tl1441 ③：群聊附件落盘——全局工作区 .reasonix/attachments 锚点（群聊
   *  无活动工作区可锚，会话附件链落的是当前活动会话的项目目录）；返回绝对
   *  路径（消息体 @引用需跨工作区可解析）。契约对齐 desktop
   *  App.SaveChannelAttachment（手写声明；桥变更后 regenerate 同步，见
   *  AppBindings 头注）。 */
  SaveChannelAttachment(dataUrl: string): Promise<string>;
  /** tl1465 D：原生剪贴板图片落群聊附件目录（全局工作区锚点）——粘贴链的
   *  无文件载荷回退分支（截图工具等 image-hint 剪贴板）此前锚活动会话工作
   *  区，chip 有预览但群消息引用了群外文件。返回绝对路径，契约对齐 desktop
   *  App.SaveChannelClipboardImage（手写声明）。 */
  SaveChannelClipboardImage(): Promise<string>;
  /** tl1441 ③：群聊附件预览读回——只认解析后落在全局工作区
   *  .reasonix/attachments 内的路径（tl1421 探针惯例，逃出即拒）。契约对齐
   *  desktop App.ChannelAttachmentDataURL（手写声明）。 */
  ChannelAttachmentDataURL(path: string): Promise<string>;
  SavePastedFile(name: string, dataUrl: string): Promise<string>;
  /** 任务 1008：音频附件保存（五格式白名单 + 50MB 上限）；手写契约对齐 desktop App.SavePastedAudio（桥变更后 regenerate 同步，见 AppBindings 头注）。 */
  SavePastedAudio(name: string, dataUrl: string): Promise<string>;
  /** tl1767：视频附件保存（mp4/mov/webm/mkv/avi 白名单 + 50MB 上限）；手写契约对齐 desktop App.SavePastedVideo（桥变更后 regenerate 同步，见 AppBindings 头注）。 */
  SavePastedVideo(name: string, dataUrl: string): Promise<string>;
  PickExportFile(defaultFilename: string, mimeType: string): Promise<string>;
  SaveExportFile(path: string, payload: string, base64Encoded: boolean): Promise<void>;
  SaveExportImageFiles(path: string, payloads: string[]): Promise<void>;
  // tl 1087 desktop screenshot: full-screen capture at the cursor's monitor,
  // temp-file lifecycle, attachment save, and Ctrl+S file save. Hand-written
  // contract; backend App methods live in
  // desktop/screenshot_app.go.
  CaptureScreenshotAtCursor(): Promise<{ path: string; width: number; height: number; x: number; y: number }>;
  /** tl 1088: capture the whole virtual desktop so a selection can span displays. */
  CaptureScreenshotVirtualDesktop(): Promise<{ path: string; width: number; height: number; x: number; y: number }>;
  /** tl 1370: which monitor holds the cursor right now — a pure query, no
   *  capture side effect. Device (a \\.\DISPLAYn name) is the stable identity
   *  the overlay's cursor-follow loop compares across polls. Contract aligned
   *  with desktop App.ScreenshotCursorMonitor (hand-written; regenerate after
   *  bridge changes). */
  ScreenshotCursorMonitor(): Promise<{ device: string; x: number; y: number; width: number; height: number }>;
  ReleaseScreenshotCapture(path: string): Promise<void>;
  /** tl2193/153候 之前的旧链（保留）：锚后端活动 tab 的 workspace root。仅
   *  无 tabId 的表面（inbox 等）走此槽；有 tabId 必须走 SaveScreenshotAttachmentForTab。 */
  SaveScreenshotAttachment(dataUrl: string): Promise<string>;
  /** tl1441 ③：群聊改写草稿——借首个就绪会话控制器的辅助模型通道（改写是
   *  纯辅助模型调用，contextTail 显式传入，无会话上下文渗漏）；失败/超时/
   *  空结果一律空串，前端静默降级为「不改写」。契约对齐 desktop
   *  App.RewriteDraftForChannel（手写声明）。 */
  RewriteDraftForChannel(draft: string, contextTail: string, contextBudgetKB: number): Promise<string>;
  SaveScreenshotToPath(path: string, dataUrl: string): Promise<void>;
  PickScreenshotExportFile(): Promise<string>;
  /** tl 1088: put the final PNG on the OS clipboard as a real image. */
  CopyScreenshotToClipboard(dataUrl: string): Promise<void>;
  /** tl 1167: 截图预览专用桥——抓帧临时 PNG 是 os.MkdirTemp 绝对路径，AttachmentDataURL
   *  只服务 .reasonix/attachments 相对路径（安全不变量，勿放宽），喂绝对路径会被拒，
   *  且旧代码把错误吞成空串把覆盖层 paint 成黑屏。Go 侧判据：绝对路径 + 父目录名
   *  reasonix-screenshot- 前缀（与 ReleaseScreenshotCapture 同判据）+ 位于
   *  os.TempDir() 之下 + 图片扩展名白名单 + 字节级格式探测；违规返回明确错误，
   *  绝不静默空串。契约对齐 desktop App.ScreenshotPreviewDataURL（手写契约；
   *  桥变更后 regenerate 同步，见 AppBindings 头注）。 */
  ScreenshotPreviewDataURL(path: string): Promise<string>;
  AttachDropped(path: string): Promise<DroppedItem>;
  AttachmentDataURL(path: string): Promise<string>;
  Models(): Promise<ModelInfo[]>;
  SetModel(name: string): Promise<void>;
  ModelsForTab(tabID: string): Promise<ModelInfo[]>;
  SetModelForTab(tabID: string, name: string): Promise<void>;
  Effort(): Promise<EffortInfo>;
  SetEffort(level: string): Promise<void>;
  EffortForTab(tabID: string): Promise<EffortInfo>;
  SetEffortForTab(tabID: string, level: string): Promise<void>;
  // 任务 1151：一个模型引用的 effort 菜单域（子代理 profile 编辑器按选中模型
  // 渲染档位）；空 ref 解析继承链（agent.subagent_model → 主模型）。
  EffortDomainForRef(ref: string): Promise<EffortDomainView>;
  // ReloadRuntime rebuilds the tab's agent runtime in place (tools, skills,
  // commands, hooks, providers, MCP servers) via boot.Rebuild, keeping the
  // session. Busy tabs queue one reload for when they go idle.
  ReloadRuntime(tabID: string): Promise<void>;
  Memory(): Promise<MemoryView>;
  MemorySuggestions(): Promise<MemorySuggestionsView>;
  AcceptMemorySuggestion(suggestion: MemorySuggestion): Promise<string>;
  AcceptSkillSuggestion(suggestion: SkillSuggestion): Promise<string>;
  MemoryForTab(tabID: string): Promise<MemoryView>;
  MemoryRevisions(ref: string): Promise<MemoryFact[]>;
  MemoryRevisionsForTab(tabID: string, ref: string): Promise<MemoryFact[]>;
  RestoreMemoryRevision(ref: string, revision: number): Promise<MemoryFact>;
  RestoreMemoryRevisionForTab(tabID: string, ref: string, revision: number): Promise<MemoryFact>;
  MemorySuggestionsForTab(tabID: string): Promise<MemorySuggestionsView>;
  AcceptMemorySuggestionForTab(tabID: string, suggestion: MemorySuggestion): Promise<string>;
  AcceptSkillSuggestionForTab(tabID: string, suggestion: SkillSuggestion): Promise<string>;
  // Task 670: fork first-launch notice — pin the version the dialog fired for
  // (write-before-show), so the same tree never prompts twice.
  AcknowledgeForkNotice(version: string): Promise<void>;
  // Task 670: the resolved notice gate for this launch (switch + mute + version).
  GetForkNoticeState(): Promise<ForkNoticeState>;
  Remember(scope: string, note: string): Promise<string>;
  RememberForTab(tabID: string, scope: string, note: string): Promise<string>;
  Forget(name: string): Promise<void>;
  ForgetForTab(tabID: string, name: string): Promise<void>;
  RestoreArchivedMemory(archivePath: string): Promise<MemoryFact>;
  RestoreArchivedMemoryForTab(tabID: string, archivePath: string): Promise<MemoryFact>;
  SaveDoc(path: string, body: string): Promise<string>;
  SaveDocForTab(tabID: string, path: string, body: string): Promise<string>;
  DesktopStartupSettings(): Promise<DesktopStartupSettingsView>;
  HooksSettings(scope: string): Promise<HooksSettingsView>;
  SaveHooksSettings(scope: string, hooks: HookConfigView[]): Promise<void>;
  SaveHooksSettingsForRoot(scope: string, projectRoot: string, hooks: HookConfigView[]): Promise<void>;
  TrustProjectHooks(): Promise<void>;
  TrustProjectHooksForRoot(projectRoot: string): Promise<void>;
  SetDefaultModel(ref: string): Promise<void>;
  SetPlannerModel(ref: string): Promise<void>;
  SetGuardianModel(ref: string): Promise<void>;
  SetVisionModel(ref: string): Promise<void>;
  SetWebSearchModel(ref: string): Promise<void>;
  SetSubagentModel(ref: string): Promise<void>;
  SetSubagentEffort(level: string): Promise<void>;
  SetMaxSubagentDepth(depth: number): Promise<void>;
  SetMaxSubagentConcurrency(n: number): Promise<void>;
  SetMaxParallelWriters(n: number): Promise<void>;
  SetAutoPlan(mode: string): Promise<void>;
  SetDefaultToolApprovalMode(mode: string): Promise<void>;
  /** Task 477: the experimental ask-timeout sub-option (off = the built-in terminal stop). */
  SetDesktopAutopilotAskTimeout(enabled: boolean, seconds: number): Promise<void>;
  /** Task 544: the experimental ask auto-continue sub-option (off = the idle stop after an answered ask). */
  SetDesktopAutopilotAskAutoContinue(enabled: boolean): Promise<void>;
  // 任务 1084：高风险操作授权清单 + ask 轮次上限。
  SetAuthorizeOutboundSend(enabled: boolean): Promise<void>;
  SetAuthorizeDataMigrationDelete(enabled: boolean): Promise<void>;
  SetAuthorizeDestructiveChange(enabled: boolean): Promise<void>;
  SetAuthorizeNewTechRoute(enabled: boolean): Promise<void>;
  SetAuthorizePaidQuotaAlloc(enabled: boolean): Promise<void>;
  SetExperimentalAskRoundLimit(enabled: boolean): Promise<void>;
  SetAskRoundLimit(limit: number): Promise<void>;
  // Task 81: the Settings switch for the restart-and-update action. Same preference the
  // restart_update tool's set_target+execute path reads, so one enables both.
  SetExperimentalRestartUpdate(enabled: boolean): Promise<void>;
  // Task 254: the Settings switch for the agent-facing restart_update tool. Registration
  // reads the boot snapshot, so the flip applies on the next restart.
  SetExperimentalAutonomousUpdate(enabled: boolean): Promise<void>;
  // Task 277: update-complete chime switch (lab → automatic update group).
  SetUpdateChime(enabled: boolean): Promise<void>;
  // Task 512: update-chime melody dial ("nokia" | "mario").
  SetUpdateChimeTune(tune: string): Promise<void>;
  // Task 257: the full-access (yolo) lab switch. Boot resolves it into the
  // writable-root set and the bash spec — the flip applies on the next restart.
  SetExperimentalFullAccess(enabled: boolean): Promise<void>;
  // 任务 603: the 工具优化 lab family (edit readBack + evidence gate
  // linkage). Boot lights the tool surface — restart to apply. 任务 943:
  // the family split — this setter now only governs the readBack face.
  SetExperimentalToolOptimizations(enabled: boolean): Promise<void>;
  // 任务 943: multi_edit injection, split out of the 工具优化 family —
  // while on, multi_edit joins the model-visible tools. Boot snapshot,
  // restart to apply.
  SetExperimentalMultiEditInjection(enabled: boolean): Promise<void>;
  // tl-1218: multi_edit three enhancements (richer error detail / narrowed
  // evidence-gate collateral / skip-failed batch mode — independent switches,
  // default off, restart to apply).
  SetExperimentalMultiEditErrorDetail(enabled: boolean): Promise<void>;
  SetExperimentalMultiEditEvidenceNarrow(enabled: boolean): Promise<void>;
  SetExperimentalMultiEditSkipFailed(enabled: boolean): Promise<void>;
  // 任务 979: capability-group disclosure layer (tasks 953/954/955 shared
  // switch: use_capability group rows + group cards, session_hub L0
  // aggregation entry, standing-directory group attribution). Boot snapshot,
  // restart to apply.
  // Task 789: relaxed edit evidence gate (工具优化 companion; restart to
  // apply). Task 815: settings-page entry for the registration window.
  SetExperimentalEditEvidenceRelaxed(enabled: boolean): Promise<void>;
  // Task 254: the auto-resume scope dial ("off" | "goal_autopilot" | "all").
  // Takes effect live; execute reads it when it fires.
  SetAutonomousUpdateResume(mode: string): Promise<void>;
  // Task 123: left-rail session monitor board (experimental).
  SetExperimentalSessionMonitor(enabled: boolean): Promise<void>;
  // Task 70-1: tab-bar split view (experimental).
  SetExperimentalSplitView(enabled: boolean): Promise<void>;
  // tl2041: SetExperimentalCollabGroupView retired with the legacy task-677
  // key (no panel caller, no Go view field; SetExperimentalCollabHub precedent).
  // Task 705: cross-session message auto-fold switch (experimental; pure display pref).
  SetExperimentalSessionCollabAutoFold(enabled: boolean): Promise<void>;
  // Task 704: trajectory view switch (experimental; pure frontend gate).
  SetExperimentalTrajectoryView(enabled: boolean): Promise<void>;
  // Task 259: right-dock todo tab + tab visibility/wrap settings (experimental; boot snapshot).
  SetExperimentalTodoSidebar(enabled: boolean): Promise<void>;
  // Task 495: right-dock subagent tab + default-collapsed ended subagent cards
  // in deep mode (experimental; boot snapshot).
  // Task 261: composer history picker + narrowed ArrowUp trigger (experimental; boot snapshot).
  SetExperimentalPromptHistoryPicker(enabled: boolean): Promise<void>;
  // Task 506: tab-strip adaptive compression (tiered width once >8 tabs; re-applied on settings save).
  SetExperimentalTabCompress(enabled: boolean): Promise<void>;
  // Task 826: left-sidebar / right-dock hover-to-expand (300ms mis-touch
  // guard, 15s delayed re-collapse of hover-made expansions only;
  // re-applied on settings save).
  SetExperimentalSidebarHoverLeft(enabled: boolean): Promise<void>;
  SetExperimentalSidebarHoverRight(enabled: boolean): Promise<void>;
  // 任务 940: composer 权限选择器形态二选一（off=现按钮组 / on=下拉框；
  // re-applied on settings save, no restart).
  SetExperimentalApprovalSelect(enabled: boolean): Promise<void>;
  // 任务 959 ①: transcript markdown-table re-flow (off = wide-table layout
  // unchanged, on = cells wrap to the pane width; re-applied on settings save,
  // no restart).
  SetExperimentalTableWrap(enabled: boolean): Promise<void>;
  // 任务 959 ②: composer split-pane send-target picker form (off = three
  // button group unchanged, on = dropdown; re-applied on settings save, no
  // restart).
  SetExperimentalSendTargetSelect(enabled: boolean): Promise<void>;
  // tl 1165: smooth streaming scroll follow (off = instant tail positioning
  // unchanged, on = native smooth scrollTo behind the DSH ScrollFollow guards;
  // re-applied on settings save, no restart).
  SetExperimentalSmoothScrollFollow(enabled: boolean): Promise<void>;
  // 任务 1024: composer 草稿优化（发送左侧改写按钮；re-applied on settings
  // save, no restart）。
  SetExperimentalDraftRewrite(enabled: boolean): Promise<void>;
  SetExperimentalEditResend(enabled: boolean): Promise<void>;
  // tl1718: composer 工具组默认折叠（宽窗口同样折叠为单图标，复用既有「⋯
  // 工具」二级菜单；re-applied on settings save, no restart）。
  SetExperimentalComposerToolsFold(enabled: boolean): Promise<void>;
  // tl1855：SetExperimentalStartupSplash 随撤开关退役（遮罩恒显，件①）。
  // tl2462：SetStandardContinuation 随常开收口退役（普通对话续跑恒开，
  // 桥接声明、mock、readback 三层同件摘除）。
  // tl1741：SetExperimentalWorkflowPanel 随撤开关退役（面板入口常显）。
  // 任务 934: workflow runs feed — panel 全量拉取（推送走 "workflow:runs"
  // 运行时通道）与运行中止。
  WorkflowRunsSnapshot(): Promise<WireWorkflowRun[]>;
  WorkflowCancelRun(runId: string): Promise<boolean>;
  // tl1335: 面板暂停钮——节点边界优雅挂起（在飞节点跑完才生效），run 落
  // paused 可续态；与停止钮（立即砍）互补。
  WorkflowPauseRun(runId: string): Promise<boolean>;
  // 任务1316: 面板续跑钮——从断点续跑一次 interrupted run（服务侧校验可续性）。
  WorkflowResumeRun(runId: string): Promise<boolean>;
  // tl1434: 节点详情「工作过程」——只读回放某节点第 occurrence 次（1-based）
  // 子代理执行的 transcript（服务侧两道归属证明；只读，绝不唤醒子代理会话）。
  ReadWorkflowNodeSubagent(runId: string, nodeId: string, occurrence: number): Promise<HistoryMessage[]>;
  // tl1741：SetExperimentalWorkflowTemplates 随撤开关退役（模板面常开）。
  WorkflowTemplates(): Promise<WorkflowTemplateList>;
  WorkflowTemplateSource(name: string): Promise<WorkflowTemplateSource>;
  WorkflowTemplateInvalidSource(file: string): Promise<string>;
  WorkflowTemplateValidate(doc: string): Promise<WorkflowTemplateValidation>;
  WorkflowTemplateSave(doc: string, expectedVersion: string): Promise<WorkflowTemplateSaveResult>;
  WorkflowTemplateHistory(name: string): Promise<WorkflowTemplateHistoryEntry[]>;
  WorkflowTemplateVersionSource(name: string, version: string): Promise<string>;
  WorkflowTemplateRunPreview(name: string): Promise<WorkflowTemplateRunPreview>;
  WorkflowTemplateRun(name: string): Promise<WorkflowTemplateRunStart>;
  // tl1300: definition catalogue management (definitions tab) — delete
  // removes the head file + version history; rename rewrites the document
  // name and moves the stored file + history. Server-side self-checks the
  // workflow-templates switch (same write face as save).
  WorkflowTemplateDelete(name: string): Promise<void>;
  WorkflowTemplateRename(name: string, newName: string): Promise<void>;
  // 任务 742: heartbeat background mode (runs park their tab detached after
  // submit; call-time gate, next scheduled run applies it).
  SetExperimentalHeartbeatBackground(enabled: boolean): Promise<void>;
  // Task 651: tab permission indicator three-mode setting (badge | off |
  // background; re-applied on settings save).
  SetTabPermissionIndicator(mode: string): Promise<void>;
  // Task 265 lab intake: nil-means-on switches (experimental; boot snapshot).
  SetExperimentalCompactionParallel(enabled: boolean): Promise<void>;
  SetExperimentalContextBudget(enabled: boolean): Promise<void>;
  SetExperimentalResearchBudget(enabled: boolean): Promise<void>;
  // Task 231: managed-path pre-approval — master switch + four checkboxes in
  // one write so a settings save can never land half-applied (all default off).
  SetPreapproveManagedPaths(enabled: boolean, skills: boolean, hooks: boolean, sessionStores: boolean, bashEscape: boolean): Promise<void>;
  // Task 192: active-tab residency policy (ships off).
  SetExperimentalActiveTabResident(enabled: boolean): Promise<void>;
  // Task 575: heavy-bash write guard under optimistic_write (ships off).
  // Task 815: lab optimistic-parallel card entry.
  SetExperimentalBashHeavyGuard(enabled: boolean): Promise<void>;
  // tl-1166: reasoning-only final repair (ships on; restart to apply).
  SetExperimentalReasoningOnlyContinuation(enabled: boolean): Promise<void>;
  // tl1487 四组：OpenCode Go 用量「不提供开关、始终打开」——setter 随键退役；
  // 用量查询保留（baseUrl host 侧白名单，无键时不发网络请求）。
  GetOpenCodeGoUsage(baseUrl: string): Promise<{ tiers: { window: string; percent: number | null; resetsAt: string }[]; note: string }>;
  // Task 287: provider plan usage (coding/token plan quota). Task 666: the
  // arg is the visible tab's id — the Go side resolves the provider behind
  // that tab's CURRENT model (multi-key brands each query their own quota);
  // anything not plan-capable returns supported:false with zero network I/O.
  GetProviderPlanUsage(tabID?: string): Promise<PlanUsageResult>;
  // Task 799: which plan family the visible tab's CURRENT model resolves to —
  // "zhipu" | "kimi" | "minimax" | "opencode-go", or "" = none (zero I/O).
  // Plan usage cards gate their DOM and polling on this per-family answer.
  GetActivePlanFamily(tabID?: string): Promise<string>;
  SetExperimentalQuestionSearch(enabled: boolean): Promise<void>;
  SetExperimentalCompletionSummary(enabled: boolean): Promise<void>;
  // 任务 1006 — 实验室批量开关：Plan=确认前预览（纯读），Apply=单事务写入
  // （回执带 applied + needsRestart，前端据此给重启两选项）。
  LabBulkPlan(scope: string, on: boolean): Promise<LabBulkPlanView>;
  LabBulkApply(scope: string, on: boolean): Promise<LabBulkPlanView>;
  // Task 342 / tl1901: the WebView2 CDP debug endpoint switch is back (ships
  // off; endpoint arms at desktop boot — restart to apply). Lives on the
  // Local-server settings page, below the resident ACP listener.
  // Task 790: resident ACP listener (lab switch; listener arms at boot).
  SetExperimentalCDPDebugPort(enabled: boolean): Promise<void>;
  // tl2061: the CDP endpoint port preference — 0 = random ephemeral loopback
  // port (shipped default), 1-65535 = fixed loopback port (occupied falls
  // back to random with a WARN log). Read once at desktop boot.
  SetCDPDebugPort(port: number): Promise<void>;
  SetExperimentalACPListen(enabled: boolean): Promise<void>;
  SetACPListenPort(port: number): Promise<void>;
  ACPListenStatus(): Promise<ACPListenStatusView>;
  // Task 385a: lab 回答风格 — the UI gate, the persisted selection (validates
  // against outputstyle.List; unknown names reject), and the selector payload
  // (loadable styles + files that failed to load, surfaced never silent).
  // 385b: SetOutputStyle also rebuilds the active session immediately and
  // returns a warning string when the refresh is deferred (streaming turn),
  // rendered by the settings banner (SetOptimisticWrite pattern).
  SetExperimentalOutputStyleUI(enabled: boolean): Promise<void>;
  SetOutputStyle(name: string): Promise<string>;
  ListOutputStyles(): Promise<OutputStyleListView>;
  // Task 770: the user-level output-styles dir for the panel's open-directory
  // action — highest-priority home convention dir that exists, else the
  // .reasonix fallback created on demand; pair with RevealPath (FeedbackPanel
  // 172 pattern; explorer starts detached, never blocks the UI).
  GetOutputStylesDir(): Promise<string>;
  // Task 262: gates the whole quick-commands surface (experimental; boot snapshot).
  SetExperimentalQuickCommands(enabled: boolean): Promise<void>;
  /** Conversation store: "legacy" (default) or "v4" (experimental; needs a restart). */
  SetSessionStorage(mode: string): Promise<void>;
  // 任务 805 storage migration: the plan is the first confirm step's payload,
  // the run receipt doubles as the restore guidance (backup dir + losses).
  PlanSessionV4Backfill(): Promise<SessionStorageMigrationPlanView>;
  RunSessionV4Backfill(): Promise<SessionStorageMigrationReportView>;
  SessionV5StoreAvailable(): Promise<boolean>;
  SessionV5StoreLocation(): Promise<string>;
  PlanSessionV5Import(): Promise<SessionStorageMigrationPlanView>;
  RunSessionV5Import(): Promise<SessionStorageMigrationReportView>;
  // tl1227: schema-2 → schema-1 one-shot migration (lab action card,
  // storage group). Scan is read-only; Run skips sessions this app has open.
  ScanEventLogMigration(): Promise<EventLogMigrationScanView>;
  RunEventLogMigration(): Promise<EventLogMigrationRunView>;
  PlanEventLogBackupCleanup(): Promise<EventLogBackupCleanupPlanView>;
  RunEventLogBackupCleanup(): Promise<EventLogBackupCleanupRunView>;
  /**
   * Relaunch the desktop so boot-time settings take effect. Not the same as
   * RestartAndUpdate: this publishes nothing, it only reopens what is on disk.
   */
  RestartDesktop(): Promise<void>;
  // Task 121: agent submit_feedback tool + feedback inbox panel (experimental).
  SetExperimentalFeedback(enabled: boolean): Promise<void>;
  // Task 172: feedback touchpoint dial (T1 completion + T2 steer); boot snapshot.
  SetExperimentalFeedbackNudge(enabled: boolean): Promise<void>;
  // tl2493：SetExperimentalLocalServer 桥接声明随入口常显退役（Go 绑定方法
  // 已删，声明回潮=对偶钉红）。
  // Task 846: change-data-home lab card gate (experimental; wizard write path re-checks).
  SetExperimentalHomePointer(enabled: boolean): Promise<void>;
  // tl-1174: cold-session transcript zstd archive gate (experimental; sweep reads per tick).
  SetExperimentalJsonlZstd(enabled: boolean): Promise<void>;
  // Task 161: transcript cache-size tuning (experimental).
  SetExperimentalCacheTuning(enabled: boolean): Promise<void>;
  SetTranscriptCacheTuning(maxCachedTabs: number, historyBodyBudgetMb: number, markdownBudgetMb: number): Promise<void>;
  SetSessionGraphCacheCapacity(capacity: number): Promise<void>;
  SetSessionGraphCacheMaxMB(maxMB: number): Promise<void>;
  SetSessionGraphCacheEntryMaxMB(maxMB: number): Promise<void>;
  SetExperimentalColdCacheCompact(enabled: boolean): Promise<void>;
  /** tl1378: curate_context fine-grained tier (boot snapshot, restart to apply). */
  SetExperimentalCurateContext(enabled: boolean): Promise<void>;
  /** tl1378: review-hint prompt layer (boot snapshot, restart to apply). */
  SetExperimentalReviewHint(enabled: boolean): Promise<void>;
  SetColdCacheCompactMinBytes(bytes: number): Promise<void>;
  SetColdCacheCompactIdleMinutes(minutes: number): Promise<void>;
  // Task 60: Trace-as-State compaction (experimental).
  SetExperimentalTraceAsState(enabled: boolean): Promise<void>;
  // tl2462：SetStalledIntentNudge 随常开收口退役（stalled 修复经续跑闸恒开）。
  // tl1835：goalMode 激活确认弹窗开关（goal_budget_confirm，默认关）+
  // 默认 goal token 预算（goal_token_budget，裸 token——M 换算只在 UI 层）。
  // ForTab 变体在持久化之外把新预算 mirror 进该 tab 的运行中 controller，
  // 确认弹窗用；设置页行用无 tab 的 config-only 变体。
  SetGoalBudgetConfirm(enabled: boolean): Promise<void>;
  SetGoalTokenBudget(tokens: number): Promise<void>;
  SetGoalTokenBudgetForTab(tabId: string, tokens: number): Promise<void>;
  // Task 801: decision-pattern extraction + solidification (experimental).
  SetExperimentalDecisionPatterns(enabled: boolean): Promise<void>;
  // tl1772: injection-layering companion switch (experimental; the injection
  // face reads config live per submission, so a flip applies on the next
  // autopilot message; off = legacy full-content injection byte-for-byte).
  SetExperimentalDecisionPatternsLayered(enabled: boolean): Promise<void>;
  // tl1193b: plan-E pinned standing-tier index mode (experimental; boot
  // resolves the saved switch, so a flip applies on restart).
  SetExperimentalPinnedIndex(enabled: boolean): Promise<void>;
  // tl1733: 记忆注入瘦身 (experimental; boot resolves the saved switch, so a
  // flip applies on restart).
  SetMemoryIndexSlim(enabled: boolean): Promise<void>;
  // Task 801: solidified decision-patterns file location (empty = default
  // global-workspace/docs/decision-patterns.md; must be a .md path).
  SetDecisionPatternFilePath(path: string): Promise<void>;
  // Task 801: heartbeat consolidation threshold (config clamps 1..500).
  SetDecisionPatternThreshold(n: number): Promise<void>;
  // Task 801: skip the approval gate before the heartbeat writes (default off).
  SetDecisionPatternAutoApprove(enabled: boolean): Promise<void>;
  /** tl1688: 后台任务完成时唤醒空闲会话续轮（默认关）。 */
  SetBackgroundJobWakeIdleSession(enabled: boolean): Promise<void>;
  SetExperimentalPerfMonitor(enabled: boolean): Promise<void>;
  // Task 501: threshold-triggered heap snapshot (experimental, default off).
  SetExperimentalHeapHighProfile(enabled: boolean): Promise<void>;
  SetPerfMonitorIntervalSeconds(seconds: number): Promise<void>;
  // Task 528: heap-high trigger threshold in MiB (config layer clamps
  // explicit values into 1024..131072; 0 restores the 6GB default).
  SetPerfMonitorHeapHighThresholdMB(mb: number): Promise<void>;
  // tl2164: 60s heap-pool rolling size (config layer clamps explicit values
  // into 1..180; 0 restores the built-in 15 default).
  SetPerfMonitorHeapKept(kept: number): Promise<void>;
  SaveHeapProfile(): Promise<string>;
  // Task 338: monitoring-panel memory pages (WS series + heap pie).
  PerfTimeSeries(windowMinutes: number): Promise<PerfTimeSeriesView>;
  SampleHeapBreakdown(): Promise<HeapBreakdownView>;
  HeapBreakdownPath(): Promise<string>;
  // tl1456 资源管理器：一次按需读内存总览+本产品形态进程表（面板开着才轮询，
  // 关闭即零成本——Go 侧无采样器无定时器）。
  ResourceSnapshot(): Promise<ResourceSnapshotView>;
  // 任务 517 → tl1816: the merged safety/cost master switch retired — the
  // fine-grained sub-switch declarations below are the only surface.
  // 任务 722: fine-grained safety/cost sub-switch overrides.
  SetSafetyIdleTerminate(enabled: boolean): Promise<void>;
  SetSafetyLoopStreakNote(enabled: boolean): Promise<void>;
  SetSafetyEventWaitRecheck(enabled: boolean): Promise<void>;
  // 任务 895: sentinel 穿透封堵实验开关（sentinel_penetration_guard，即时生效）。
  SetSentinelPenetrationGuard(enabled: boolean): Promise<void>;
  // 任务 727: heartbeat session rotation — bridge heartbeat-rotation.json enabled.
  HeartbeatRotationStatus(): Promise<{ enabled: boolean; path: string; err: string }>;
  SetHeartbeatRotationEnabled(enabled: boolean): Promise<void>;
  // Task 449: the merged orphan switch (folds task 244 B5 lease reclaim +
  // B4 recovery sweep). The two pre-449 setters stay declared because the
  // generated bindings still export them; both delegate to the merged key.
  SetExperimentalOrphanHandling(enabled: boolean): Promise<void>;
  SetExperimentalOrphanLeaseReclaim(enabled: boolean): Promise<void>;
  SetExperimentalRecoveryOrphanSweep(enabled: boolean): Promise<void>;
  // Task 308-O4: detached idle runtime release threshold (minutes; 0 = never).
  SetDetachedIdleReleaseMinutes(minutes: number): Promise<void>;
  // tl1286: GC-strategy dial (0 = follow the Go default, equivalent to 100;
  // hot-applied, always revertible by setting 100).
  SetGCPercent(percent: number): Promise<void>;
  // tl 1097: WARN/ERROR alert-log retention dial (days; 0 = default 7; -1 = forever).
  SetDesktopAlertLogRetentionDays(days: number): Promise<void>;
  // tl 1097: WARN/ERROR alert-log total size ceiling in MB (0 = default 100; -1 = unlimited).
  SetDesktopAlertLogMaxTotalMB(mb: number): Promise<void>;
  // tl 1097: current on-disk usage of the alert-log family (bytes + file count).
  AlertLogUsage(): Promise<{ bytes: number; files: number; dir: string }>;
  // tl 1097: open logs/desktop in the system file manager (non-blocking).
  OpenLogDir(): Promise<void>;
  // tl2113: package local logs + diagnostics snapshots into a zip under export-log/.
  ExportLogs(): Promise<string>;
  // ── tl1746 phase 1: 任务面板只读直读（tasklist.db mode=ro）──────────
  // 手写契约（wails generate 产物已核）：path 空串 = 内置默认库；refresh=true
  // 绕过 30s 总览缓存（面板手动刷新按钮）。只读红线：Go 侧 DSN 恒 mode=ro、
  // 仅 SELECT/PRAGMA 读——写仍走 tl.py（SSOT），本契约不提供任何写方法。
  GetTasklistOverview(path: string, refresh: boolean): Promise<TasklistOverview>;
  QueryTasks(path: string, filters: TasklistQueryFilters): Promise<TasklistQueryResult>;
  TestTasklistDB(path: string): Promise<TestTasklistDBResult>;
  // tl1872: 面板错误卡「创建任务库」——建空库文件（幂等，不插任务行）。
  CreateTasklistDB(path: string): Promise<string>;
  OpenTasklistDBLocation(path: string): Promise<void>;
  // tl1775: 在系统默认浏览器打开 tl.py export 静态看板（非阻塞、无终端窗口）。
  OpenTasklistBoard(path: string): Promise<TasklistBoardOpenResult>;
  SetTasklistDBPath(path: string): Promise<void>;
  // ── tl2159 批1：详情弹窗 + 写通道（tl.py 子进程）─────────────────
  // 写语义 SSOT 仍是 tl.py（8 态/prio_mark 归一/changelog）；本契约只暴露
  // 白名单化的字段保存入口——Go 侧子进程拼装、枚举校验、哈希冲突拒写
  // （护栏2）、stderr 原文回传（护栏3）都在 tasklist_write.go。
  GetTasklistTaskDetail(path: string, num: number): Promise<TasklistTaskDetail>;
  SaveTasklistTask(req: TasklistTaskSaveRequest): Promise<TasklistTaskSaveResult>;
  /** tl2160 第10项：面板内新建（tl.py add 通道；编号自增语义单点在 tl.py）。 */
  AddTasklistTask(req: TasklistTaskAddRequest): Promise<TasklistTaskAddResult>;
  ProbeTasklistWrite(): Promise<TasklistWriteProbe>;
  /** tl2420：versions 表全量（pack 倒序）——目标版本列/筛选下拉数据源。 */
  ListTasklistVersions(path: string): Promise<TasklistVersionsResult>;
  // tl1796 r2：SetExperimentalAutopilotComposer 随撤开关退役（autopilot 档
  // 恒显）——生成面与手写契约同步收口，_CheckGenToApp 防漂移面两侧一致。
  // Task 173: the collaboration panel gates (settings → 实验特性 → 跨会话通信).
  SetSessionCollabGates(allowDelete: boolean, allowRequireReply: boolean, allowReadTail: boolean, allowCreate: boolean, allowSteer: boolean, dailySendLimit: number): Promise<void>;
  // Task 264: background-woken sessions stay out of the tab bar (detached
  // stand-up; delivery unchanged). Live per drain pass — no restart needed.
  SetSessionCollabBackground(enabled: boolean): Promise<void>;
  // Task 530: turn-closure reply reminder dial (boot snapshot; restart to
  // apply). Reminds once per require_reply mail still unanswered at a clean
  // turn close.
  SetSessionCollabReplyNudge(enabled: boolean): Promise<void>;
  // Task 309: mailbox defaults for talk_to_session (idempotency default,
  // read-receipt default, default delivery channel).
  SetSessionCollabMailDefaults(idempotent: boolean, receiptDefault: boolean, defaultDelivery: string): Promise<void>;
  // Task 225: cascade approval to the autopilot parent.
  SetExperimentalCascadeApproval(enabled: boolean): Promise<void>;
  // Task 242: quota fallback switch + provider/model target.
  SetExperimentalFallbackModel(enabled: boolean): Promise<void>;
  SetFallbackModel(model: string): Promise<void>;
  // 任务 707: economic compaction switch + provider/model target.
  SetCompactModel(model: string): Promise<void>;
  // tl2001: cold-batch thresholds (advanced run settings under the compact
  // model row) + the project context-menu batch entry itself.
  SetColdBatchCompactIdleHours(hours: number): Promise<void>;
  SetColdBatchCompactMinBytes(bytes: number): Promise<void>;
  CompactColdSessionsForProject(workspaceRoot: string): Promise<void>;
  // tl2038: the Global-view (whole-library) batch entry — waves of ≤5 with a
  // pause between waves; an unarmed compact model serves by the conversation
  // model (tl2036 R4 口径) instead of refusing.
  CompactColdSessionsGlobal(): Promise<void>;
  // Task 318: lab internal optimizations (three switches + cooldown minutes).
  SetExperimentalHighSpeedModel(enabled: boolean): Promise<void>;
  // Task 468: provider-level high-speed mark (ProviderView.highSpeedModels).
  // The model dialog saves through the provider save chain; this is the
  // direct setter (tests / programmatic callers).
  SetProviderModelHighSpeed(provider: string, model: string, enabled: boolean): Promise<void>;
  SetExperimentalProactiveCompact(enabled: boolean): Promise<void>;
  SetProactiveCompactCooldownMinutes(minutes: number): Promise<void>;
  // tl1787 件⑤/A: tl1397/tl1419 ranges 主动局部压缩族的设置面写通道（此前
  // 只有 config 键，设置页点击无桥=写不进）。
  SetExperimentalRangesCompact(enabled: boolean): Promise<void>;
  SetExperimentalModelRangesCompact(enabled: boolean): Promise<void>;
  SetModelRangesFoldWindowMinutes(minutes: number): Promise<void>;
  SetModelRangesFoldWindowMax(maxFolds: number): Promise<void>;
  // tl1957/tl1992: ranges 组卡两控件写通道——折叠阈值（0=默认，钳 [20K,100K]）
  // 与拒绝冷却轮数（0=默认，钳 [1,20]）。tl1992: SetRangesFoldReminderVeto
  // 退役（模型始终有选择权）。
  SetRangesFoldThresholdTokens(tokens: number): Promise<void>;
  SetRangesVetoCooldownTurns(turns: number): Promise<void>;
  // tl1787 续作: pre-repair 分叉后台元信息拼接开关（events idle sweep 独立
  // pass；默认关）。
  SetExperimentalPrepairAutosplice(enabled: boolean): Promise<void>;
  /** tl2024: checkpoint 外部改动漂移检测开关（读侧提示，默认关）。 */
  SetExperimentalCheckpointDrift(enabled: boolean): Promise<void>;
  /** tl1817: read-aloud MiMo TTS transport switch (live flip, no restart). */
  SetExperimentalMimoTts(enabled: boolean): Promise<void>;
  /** tl2473: generate_image tool registration gate (boot snapshot; restart
   * to apply). */
  SetExperimentalImageGen(enabled: boolean): Promise<void>;
  // tl2528: generate_speech tool registration gate (boot snapshot).
  SetExperimentalTTS(enabled: boolean): Promise<void>;
  /** tl1817: MiMo TTS availability probe (settings lab card hint; key never
   * crosses the bridge — endpoint/slot names only). */
  MimoTtsStatus(): Promise<{ available: boolean; endpoint: string; keyEnv: string }>;
  /** tl1817: synthesize `text` via the MiMo chat/completions TTS transport;
   * resolves base64 wav, rejects with a typed key-free error (the caller
   * degrades to system TTS). */
  MimoTtsSynthesize(text: string): Promise<string>;
  /** Task 369: one-shot no-turn side query for selection quick-actions
   * (translate/explain). Never touches the transcript or the turn ledger. */
  RunSelectionSideQuery(action: string, text: string, contextText: string): Promise<string>;
  // Fork task 160: load older history by scrolling up at the transcript top (experimental).
  SetExperimentalAutoLoadOlder(enabled: boolean): Promise<void>;
  // Task 221: inbox drain merge tri-state (off | same_sender | all).
  SetCollabInboxMerge(mode: string): Promise<void>;
  // Task 153: guidance shelf manual "merge next" button.
  SetCollabGuidanceMerge(enabled: boolean): Promise<void>;
  // Task 19: sessions that can be addressed by contact_id.
  ListAddressableSessions(): Promise<{ contactId: string; purpose?: string; title?: string; topicId?: string; sessionPath: string; scope?: string; workspaceRoot?: string; open: boolean }[]>;
  // 938: hover/编辑弹窗按需读一个会话登记的职责（sidecar purpose；缺失=空串）。
  GetSessionPurpose(sessionPath: string): Promise<string>;
  // tl2033: hover 卡按需读一个会话的上次实测上下文长度（context_baseline sidecar
  // 记录，tl1570 落盘口径；无实测/新会话=null，前端显「暂无实测数据」不冒充）。
  GetSessionContextBaseline(sessionPath: string): Promise<{ promptTokens: number; completionTokens: number; coveredChars: number; imageTokens: number; providerName: string; modelRef: string; sampledAtMs: number } | null>;
  // 938: 「编辑职责」弹窗保存（空串=清除登记；identity/duties 结构化字段不动）。
  SetSessionPurpose(sessionPath: string, purpose: string): Promise<void>;
  // Task 19: run one collaboration delivery pass.
  DrainSessionCollabMail(): Promise<{ delivered: number; refused: number; targets: { tabId: string; contactId: string; delivered: number; refused: number; error?: string }[] }>;
  // Task 801: ensure the daily decision-pattern consolidation heartbeat exists
  // (reuse-session mode). Returns true when a new task was appended.
  CreateDecisionPatternHeartbeatTask(): Promise<boolean>;
  /** Persist the serve-pool gateway port and restart the gateway when enabled (task 130). */
  SetServePoolPort(port: number): Promise<void>;
  ListFeedbackEntries(limit: number): Promise<{ at: string; kind: string; text: string; tags?: string[]; session?: string; model?: string }[]>;
  ClearFeedbackEntries(): Promise<void>;
  // Task 172: the inbox directory (created when missing) for the panel's open-folder action.
  GetFeedbackInboxPath(): Promise<string>;
  // Task 320: cross-session inbox panel — every call answers a
  // revision-stamped snapshot (contract ①), so dismiss/decide/retention
  // return the NEW state directly.
  ListCollabMail(bucket: string, from: string, to: string, state: string, limit: number, includeDismissed: boolean, order: string): Promise<CollabMailSnapshotView>;
  /** tl1696: 派发四态面板的读面——全机发件日志聚合（读持久层，重启仍在）。 */
  ListCollabSentMail(limit: number): Promise<CollabSentDispatchSnapshot>;
  ListCollabMailChains(bucket: string, limit: number): Promise<CollabMailChainsView>;
  /** 任务 980 ③: one entry's full body for the detail popup (list stays preview-only). */
  ReadCollabMail(id: string): Promise<CollabMailDetailView>;
  // 任务 320 遗留 #1：图标行未读徽标的只读计数（不应用保留期，零副作用）。
  CountUnreadCollabMail(): Promise<number>;
  DismissCollabMail(ids: string[]): Promise<CollabMailSnapshotView>;
  // Task 670: 「下次不提醒」 — persist the mute across future version swaps.
  DismissForkNoticeForever(): Promise<void>;
  // 任务 461 P8 ③：批量已读——折叠条目结算整个重复簇，返回新快照。
  MarkCollabMailRead(ids: string[]): Promise<CollabMailSnapshotView>;
  UndismissCollabMail(ids: string[]): Promise<CollabMailSnapshotView>;
  MarkCollabMailDecided(messageID: string, by: string): Promise<CollabMailSnapshotView>;
  SetCollabMailRetention(retention: string): Promise<CollabMailSnapshotView>;
  /** 任务 464: 会话删除语义四选一（never|sender|receiver|both），设置即生效。 */
  SetCollabMailCleanupRule(rule: string): Promise<CollabMailSnapshotView>;
  /** 任务 620: 立即清理——按当前保留期与清理规则立即执行一次清理，返回物理移除数与新快照。 */
  CleanCollabMailNow(): Promise<CollabInboxCleanNowView>;
  /** 任务 856 ②: 批量删除——物理移除所选留档（对话留档语义：不影响已注入内容）。 */
  DeleteCollabMail(ids: string[]): Promise<CollabMailSnapshotView>;
  /** 任务 856 ②: 清空全部——物理清空全部留档（含已处理），返回移除数与新快照。 */
  ClearAllCollabMail(): Promise<CollabInboxCleanNowView>;
  // 任务 856 ③: 对话链读口（方案 B）——仅会话↔会话点对点信聚合（human 端点
  // 与频道信不出现，v2 返工口径）；回放旧→新、只读。
  ListCollabDirectChains(limit: number): Promise<CollabDirectChainSnapshotView>;
  ReadCollabDirectChain(pairId: string, limit: number): Promise<CollabDirectChainReadView>;
  // 任务 409: 群聊式协作视图（只读观察窗）— 聚合通讯录/共享忙闲判定/任务卡/
  // 已投递往来，全部现有数据源，无新协议。
  GetCollabViewOverview(): Promise<CollabViewOverviewView>;
  ListCollabChannels(): Promise<CollabChannelView[]>;
  ReadCollabChannel(ref: string, limit: number): Promise<CollabChannelReadView>;
  // 任务 419: 运行日志读口（单会话多 agent 流水线的运行记录/花名册/时间线/产物
  // 投影；签名以 desktop/run_journal_app.go 为准）。Degraded reads return the
  // empty shape WITH error set — the panel can say "journal unavailable"
  // instead of pretending the history is empty.
  ListRunJournalRuns(parentSession: string, limit: number): Promise<RunJournalRunListResult>;
  GetRunJournalRunDetail(runID: string): Promise<RunJournalRunDetailResult>;
  // 任务 802: 群聊微信级 UI 的绑定面（803 wails API 族 + 802 撤回口）。
  // 签名以 desktop/collab_channel_app.go / collab_channel_cancel_app.go 为准：
  // ref 一律接受群名或群 id；join/invite/remove 返回更新后的 Channel 免二次拉取；
  // ChannelMessagesForHuman 读到即标记 human 已读（UI 可见即已读）。
  ChannelCreateForHuman(name: string, topic: string, hourlyLimit: number): Promise<CollabChannelView>;
  ChannelJoinHuman(ref: string): Promise<CollabChannelView>;
  ChannelLeaveHuman(ref: string): Promise<void>;
  /** tl1217: 解散群聊（仅 human 群主；硬删成员/消息，前端两击确认防误触）。 */
  ChannelDissolveForHuman(ref: string): Promise<void>;
  /** tl1721: 消息清空（聊天-详情入口；仅群主；软删除墓碑，全体成员共享可见变化）。 */
  ChannelClearHistoryForHuman(ref: string): Promise<CollabChannelClearResultView>;
  /** tl1721: 恢复被清空的历史（墓碑归零，全量回归；仅群主，幂等）——「怎么退」。 */
  ChannelRestoreHistoryForHuman(ref: string): Promise<CollabChannelView>;
  ChannelSendFromHuman(ref: string, body: string): Promise<CollabChannelMessageView>;
  ChannelInvite(ref: string, contactIDs: string[]): Promise<CollabChannelView>;
  ChannelRemoveMember(ref: string, contactID: string): Promise<CollabChannelView>;
  /** 任务 856 ⑤: 任命单副管理员（仅 human 群主；目标须为群内会话成员）。
   *  tl2099 折叠：contactID 传空串=撤销任命（幂等），绑定壳收敛为一个方法。 */
  ChannelSetDeputy(ref: string, contactID: string): Promise<CollabChannelView>;
  /** tl2099: 人类免扰开关（Agent 建群默认开；抽屉可关=恢复通知；幂等）。 */
  ChannelSetHumanMuted(ref: string, muted: boolean): Promise<CollabChannelView>;
  ChannelMessagesForHuman(ref: string, sinceMs: number, limit: number): Promise<CollabChannelReadView>;
  ChannelCancelFromHuman(ref: string, messageID: string): Promise<CollabChannelCancelResultView>;
  SetDefaultAutoRecoveryCheckpoint(enabled: boolean): Promise<void>;

  RenameProviderConnections: typeof GeneratedApp.RenameProviderConnections;
  SaveProvider(p: ProviderView): Promise<void>;
  SetProviderWebSearch(names: string[], enabled: boolean): Promise<void>;
  SaveProviderModelCatalogs(updates: ProviderModelCatalogUpdate[]): Promise<string[]>;
  SaveProviderWithKey(p: ProviderView, key: string): Promise<string>;
  AddOfficialProviderAccess(kind: string, key: string): Promise<string>;
  UpgradeDeepSeekProviderAccess(name: string): Promise<string>;
  AddProviderPresetAccess(id: string, key: string): Promise<string>;
  ResetProviderPresetAccess(id: string): Promise<void>;
  FetchProviderModels(p: ProviderView): Promise<string[]>;
  FetchProviderModelCatalog(p: ProviderView): Promise<ProviderModelCapabilityView[]>;
  FetchProviderModelCatalogDraft(p: ProviderView, key: string): Promise<ProviderModelCapabilityView[]>;
  TestProviderModel(p: ProviderView, model: string, key: string): Promise<void>;
  FetchAllProviderModelCatalogs(providers: ProviderView[]): Promise<Record<string, ProviderModelCapabilityView[]>>;
  FetchAllProviderModels(providers: ProviderView[]): Promise<Record<string, string[]>>;
  DeleteProvider(name: string): Promise<void>;
  RemoveProviderAccess(name: string): Promise<void>;
  RemoveProviderAccesses(names: string[]): Promise<void>;
  SaveProviderKey(apiKeyEnv: string, value: string): Promise<string>;
  SetConnectionKey(name: string, value: string): Promise<string>;
  AddProviderConnectionWithOptions(presetID: string, sourceName: string, key: string, baseURL: string, kind: string): Promise<string>;
  AddProviderConnectionWithURL(presetID: string, sourceName: string, key: string, baseURL: string): Promise<string>;
  AddProviderConnection(presetID: string, sourceName: string, key: string): Promise<string>;
  SetProviderKey(apiKeyEnv: string, value: string): Promise<string>;
  ClearProviderKey(apiKeyEnv: string): Promise<void>;
  SetPermissionMode(mode: string): Promise<void>;
  AddPermissionRule(list: string, rule: string): Promise<void>;
  RemovePermissionRule(list: string, rule: string): Promise<void>;
  ReloadSettings(): Promise<void>;
  SetShellPreference(prefer: string): Promise<void>;
  InstallShellSupport(id: string): Promise<ShellInstallResult>;
  CancelShellInstall(): Promise<void>;
  SetSandbox(bash: string, network: boolean, workspaceRoot: string, allowWrite: string[], shell: string): Promise<void>;
  SetNetwork(n: NetworkView): Promise<void>;
  SetBotSettings(b: BotSettingsView): Promise<void>;
  SetBotConnectionToolApprovalMode(connID: string, mode: string): Promise<void>;
  SetBotDingtalkToolApprovalMode(mode: string): Promise<void>;
  SetBotSecret(envName: string, value: string): Promise<void>;
  ClearBotSecret(envName: string): Promise<void>;
  StartBotConnectionInstall(provider: string, domain: string): Promise<BotInstallStartResult>;
  PollBotConnectionInstall(installID: string): Promise<BotInstallPollResult>;
  BotRuntimeStatus(): Promise<BotRuntimeStatusView>;
  DiagnoseBotConnection(id: string): Promise<BotConnectionDiagnostic>;
  TestBotConnection(id: string, target?: string): Promise<BotConnectionDiagnostic>;
  TestDingtalkBot(): Promise<BotConnectionDiagnostic>;
  SetCloseBehavior(mode: string): Promise<void>;
  SetSessionExperience(mode: "standard" | "deep" | "concise"): Promise<void>;
  SetDisplayMode(mode: string): Promise<void>;
  SetStatusBarStyle(style: string): Promise<void>;
  SetStatusBarItems(items: string[]): Promise<void>; SetQuickCommands(entries: QuickCommandEntry[]): Promise<void>; SetReasoningDisplayMode(mode: "hidden" | "summary" | "auto" | "expanded"): Promise<void>;
  SetDesktopLanguage(lang: string): Promise<void>;
  SetDesktopCurrency(currency: string): Promise<void>;
  SetDesktopAppearance(theme: string, style: string): Promise<void>;
  SetDesktopTerminalTheme(theme: string): Promise<void>;
  ListThemePacks(): Promise<import("./themePack").ThemePackView[]>;
  GetActiveThemePack(): Promise<import("./themePack").ThemeActiveView>;
  GetThemeExperience(): Promise<import("./themeExperience").ThemeExperienceView>;
  ActivateThemePack(id: string): Promise<void>;
  ActivateBaseStyle(style: string): Promise<void>;
  DisableThemePack(): Promise<void>;
  RestoreGraphiteAppearance(): Promise<void>;
  ResetThemePack(): Promise<void>;
  SaveThemePack(input: import("./themePack").ThemeSaveInput): Promise<import("./themePack").ThemePackView>;
  DeleteThemePack(id: string): Promise<void>;
  CopyThemePack(sourceID: string, newID: string, newName: string): Promise<import("./themePack").ThemePackView>;
  ImportThemePack(sourcePath: string, replace: boolean): Promise<import("./themePack").ThemeImportResult>;
  ExportThemePack(id: string, destPath: string): Promise<string>;
  PickThemeBackground(): Promise<string>;
  SetDesktopLayoutStyle(style: string): Promise<void>;
  SetDesktopZoomFactor(factor: number): Promise<void>;
  // Task 670: the lab switch (default on per user ruling); re-enabling clears the mute.
  SetDesktopForkNotice(enabled: boolean): Promise<void>;
  GetDesktopZoomFactor(): Promise<number>;
  RestartApplication(): Promise<void>;
  ReportDesktopWebViewReady(): Promise<void>;
  GetDesktopShellStatus(): Promise<DesktopShellStatusView>;
  SetDesktopCheckUpdates(enabled: boolean): Promise<void>;
  // tl1998: anonymous install beacon switch (boot/daily/counters).
  SetDesktopBeaconTelemetry(enabled: boolean): Promise<void>;
  SetDesktopUpdateChannel(channel: string): Promise<void>;
  SetExpandThinking(on: boolean): Promise<void>;
  SetDesktopConversationWidth(width: string): Promise<void>;
  MigrateDesktopPreferences(language: string, theme: string, style: string): Promise<void>;
  SetAgentParams(temperature: number, maxSteps: number, plannerMaxSteps: number, systemPrompt: string): Promise<void>;
  SetCompactRatio(ratio: number): Promise<void>;
  SetReasoningLanguage(lang: string): Promise<void>;
  SetTrayLocale(locale: "en" | "zh" | "zh-TW"): Promise<void>;
  // SetBypass is the legacy Wails name for YOLO/full-access tool auto-approval
  // (ask questions and plan approvals still wait; deny rules still apply).
  // Runtime-only.
  SetBypass(on: boolean): Promise<void>;
  Version(): Promise<string>;
  /** Build timestamp stamped by the build script; shown under the version (task: update confirmation). */
  BuildTime(): Promise<string>;
  CheckUpdate(channel: string): Promise<UpdateInfo | null>;
  /** tl1693: the fork channel's published releases for the version page list; failed=true degrades silently. */
  ForkListReleases(): Promise<ForkReleaseList>;
  /** v1.20+ single-action update: download, verify, install, relaunch. */
  ApplyUpdateRequest(channel: string, expectedVersion: string, requestId: string): Promise<void>;
  /**
   * tl1680: the fork's own one-action seamless update — download the pinned
   * fork release artifact, stage the release unit, publish through the
   * restart-and-update path, relaunch. The fork UI's only apply face.
   */
  ForkApplyUpdate(expectedVersion: string, requestId: string): Promise<void>;
  /** Discard a stuck previous update transaction so the next install can proceed. */
  AbandonPendingUpdate?(): Promise<void>;
  OpenDownloadPage(): Promise<void>;
  OpenUserConfigPath?(): Promise<void>;
  ReloadUserConfig?(): Promise<{ configWarnings?: string[]; configWarningsRevision?: number; configPath?: string } | null>;
  // Task 846: change-data-home wizard (lab feature; write path gated by
  // experimental_home_pointer on the Go side too).
  HomePointerStatus(): Promise<{ experimentalEnabled: boolean; pointerPath: string; activeHome: string; defaultHome: string; pointerActive: boolean; pointerError: string; migrationLockActive: boolean }>;
  HomeMigrationPreview(target: string): Promise<{ valid: boolean; source: string; target: string; warnings: string[]; error: string; risks: Array<{ id: string; severity: string; detailKey: string }> }>;
  HomeMigrationExecute(target: string, acknowledged: string[]): Promise<{ success: boolean; phase: string; detail: string }>;
  HomeMigrationResetToDefault(): Promise<void>;
  NeedsOnboarding(): Promise<boolean>;
  ConnectKey(apiKey: string): Promise<string>;
  // Crash overlay "Send report" (desktop/crash_app.go): scrubs user paths, attaches
  // version/os/arch, POSTs to the collection endpoint. Only ever sent on user click.
  // tl2262: with no configured crash_report_endpoint this archives the report
  // into the local pending queue instead — no network request is attempted.
  ReportCrash(kind: string, detail: string): Promise<void>;
  // tl2262: whether any crash-report upload path can fire (config
  // crash_report_endpoint set). False — the default — greys the lab mock send
  // button out; every backend path fails closed regardless of the UI.
  // Optional: absent on backends older than tl2262.
  CrashReportEndpointConfigured?(): Promise<boolean>;
  // Task 642 lab mock-crash drill (desktop/crash_mock.go): runs the synthetic
  // report through the same real channel, queueing it in crash-pending on
  // upload failure. Returns "uploaded" or "queued" so the UI can say which leg
  // the drill exercised. Optional: absent on backends older than 642.
  ReportMockCrash?(kind: string, detail: string): Promise<string>;
  // Task 618: diagnostics-settings view of the local crash-pending queue so a
  // stuck upstream (count pinned at capacity) is visible to the user.
  CrashPendingDiagnostics(): Promise<CrashPendingDiagnosticsReport>;
  // Task 617 route B: one-click analysis. Availability probes the route-B
  // prerequisites (source checkout / gh auth) without side effects;
  // workspaceReady is informational only (task 687: the analysis self-hosts in
  // a fresh Global-scope tab — task 672: it never files under the active
  // project — so no live workspace is required). StartCrashAnalysis opens that
  // tab and submits the analysis instruction there. Returns a short summary on
  // success.
  CrashAnalysisAvailability(): Promise<CrashAnalysisAvailabilityReport>;
  StartCrashAnalysis(kind: string, detail: string): Promise<string>;
  // Task 663 gap ①/⑥: the hang face of the same analysis family. Availability
  // probes the active session's doctor responsiveness verdict; Start refuses
  // explicitly unless the verdict is a hang state.
  HangAnalysisAvailability(): Promise<HangAnalysisAvailabilityReport>;
  StartHangAnalysis(): Promise<string>;
  // Task 663 gap ②: progress read model for the analysis poller (the overlay
  // notes poll this while an analysis runs and paint the completion).
  CrashAnalysisProgress(): Promise<CrashAnalysisProgressReport>;
  // Task 663 gap ④: the boot-time pending-crash snapshot behind the startup
  // analysis entry (survives flushPendingCrash shipping or dropping the files).
  PendingCrashSnapshot(): Promise<PendingCrashSnapshotReport>;
  // 任务 1051: 横幅「清空」—— 真删本地待上报的崩溃报告（队列目录 + legacy 文件），
  // 一次性告别 14 天保留期内每次启动重弹；返回删掉的报告数。
  ClearPendingCrashReports(): Promise<number>;
  RecordUIPerf(signals: Record<string, string>): Promise<void>;
  ListTabs(): Promise<TabMeta[]>;
  OpenProjectTab(workspaceRoot: string, topicID: string): Promise<TabMeta>;
  IsolatedWorktreeAvailability(workspaceRoot: string): Promise<DeliveryWorktreeAvailability>;
  CreateIsolatedWorktree(workspaceRoot: string): Promise<DeliveryWorktreeOpenResult>;
  InspectWorktreeMerge(tabID: string): Promise<WorktreeMergeInspection>;
  GetWorktreeStatus(tabID: string): Promise<WorktreeMergeInspection>;
  PrepareWorktreeMerge(tabID: string): Promise<WorktreeMergeInspection>;
  MergeWorktreeBack(request: WorktreeMergeRequest): Promise<WorktreeMergeResult>;
  RegisterNavigationIntent(token: string): Promise<void>;
  CloseMergedWorktreeTab(request: CloseMergedWorktreeTabRequest): Promise<CloseMergedWorktreeTabResult>;
  FinalizeWorktreeMerge(request: WorktreeCleanupRequest): Promise<WorktreeCleanupResult>;
  // Deprecated one-version aliases kept bound for older desktop clients.
  DeliveryWorktreeAvailability(workspaceRoot: string): Promise<DeliveryWorktreeAvailability>;
  CreateDeliveryWorktree(workspaceRoot: string): Promise<DeliveryWorktreeOpenResult>;
  SetAgentPreset(preset: string): Promise<void>;
  SetAgentPresetForTab(tabID: string, preset: string): Promise<void>;
  SetTokenMode(mode: string): Promise<void>;
  SetTokenModeForTab(tabID: string, mode: string): Promise<void>;
  OpenGlobalTab(topicID: string): Promise<TabMeta>;
  OpenTopicSession(scope: string, workspaceRoot: string, topicID: string, sessionPath: string): Promise<TabMeta>;
  EnsureBlankTab(scope: string, workspaceRoot: string): Promise<TabMeta>;
  ActivateTopic(scope: string, workspaceRoot: string, topicID: string, sessionPath: string): Promise<TabMeta>;
  // Two-phase ticketed topic activation (supersedes ActivateTopic for topic
  // navigation): returns a ticket after the surface switch; completion lands
  // on the "topic:activation" channel.
  StartTopicActivation(req: TopicActivationRequest): Promise<TopicActivationTicket>;
  EnsureBlankSurface(scope: string, workspaceRoot: string): Promise<TabMeta>;
  SetActiveTab(tabID: string): Promise<void>;
  ReorderTabs(tabIDs: string[]): Promise<void>;
  CloseTab(tabID: string): Promise<void>;
  TerminalWorkspaceForTab(tabID: string): Promise<TerminalWorkspaceView>;
  TerminalOutputForTab(tabID: string, sessionID: string): Promise<string>;
  CreateTerminalForTab(tabID: string, relativePath: string, shellID: string): Promise<TerminalSessionView>;
  WriteTerminalForTab(tabID: string, sessionID: string, data: string): Promise<void>;
  ResizeTerminalForTab(tabID: string, sessionID: string, cols: number, rows: number): Promise<void>;
  CloseTerminalForTab(tabID: string, sessionID: string): Promise<void>;
  RenameTerminalForTab(tabID: string, sessionID: string, title: string): Promise<void>;
  ListProjectTree(): Promise<ProjectNode[]>;
  RenameProject(workspaceRoot: string, title: string): Promise<void>;
  SetProjectColor(workspaceRoot: string, color: string): Promise<void>;
  /** PickProjectFolder opens the folder picker for a project move (task 47). */
  PickProjectFolder(currentRoot: string): Promise<string>;
  /** RelocateProject repoints a project at a folder it was moved to (task 47). */
  RelocateProject(oldRoot: string, newRoot: string): Promise<void>;
  /** RestartAndUpdate publishes a local build as a new version and relaunches (task 81). */
  RestartAndUpdate(sourceDir: string, version: string): Promise<void>;
  /** ListInstalledVersions reports the version trees under versions/ (task 210). */
  ListInstalledVersions(): Promise<VersionEntry[]>;
  /** SwitchToVersion moves current.json onto an existing version and relaunches (task 210). */
  SwitchToVersion(version: string): Promise<void>;
  /** DeleteInstalledVersion removes one non-active version tree (task 411); the Go side refuses the current.json target. */
  DeleteInstalledVersion(version: string): Promise<void>;
  SetProjectPinned(workspaceRoot: string, pinned: boolean): Promise<void>;
  ReorderProjects(workspaceRoots: string[]): Promise<void>;
  RequestOwnershipFromRemote(workspaceRoot: string, topicID: string): Promise<void>;
  CreateTopic(scope: string, workspaceRoot: string, title: string): Promise<TopicMeta>;
  /** 任务546：最近一次活动会话的工作目录（新建会话「沿用最近会话的目录」）。
   * path 为空 = 无候选；usable=false = 目录已失效，调用方须可见回落。 */
  LatestSessionWorkspace(): Promise<LastSessionWorkspaceInfo>;
  RenameTopic(topicID: string, title: string): Promise<void>;
  DeleteTopic(topicID: string): Promise<void>;
  TrashTopic(topicID: string): Promise<void>;
  /** tl1367 line 1: read-only occupancy preflight for a session path — busy
   * plus WHO holds it (holder class, pid, process name/path, host, acquire
   * time, runtime id). Advisory only; the archive still re-checks authoritatively. */
  ProbeSessionOccupancy(sessionPath: string): Promise<SessionOccupancyInfo>;
  /** tl1240: batch archive — the whole selection in one call so the backend
   * takes its mutation gates once. Per-topic failures are isolated in items;
   * a fully-busy gate declines the whole batch with the same busy error the
   * single-topic path uses. */
  BatchTrashTopics(topicIDs: string[]): Promise<BatchTopicArchiveResult>;
  /** tl1240: batch move-to-group — ONE read-modify-write of the groups file
   * (N single-topic CAS calls would race each other). Same task-170 semantics
   * per topic: leave every other group, join the target. */
  BatchMoveToGroup(scope: string, workspaceRoot: string, topicIDs: string[], groupID: string, groupTitle: string): Promise<BatchMoveToGroupResult>;
  SetTopicPinned(topicID: string, pinned: boolean): Promise<void>;
  ContextPanel(tabID: string): Promise<ContextPanelInfo>;
  // New native-feel bindings (added with the desktop native-feel plan).
  ConfirmAction(req: NativeConfirmRequest): Promise<boolean>;
  SaveWindowState(state: DesktopWindowState): Promise<void>;
  // ── Remote (SSH) ──
  RemoteHosts(): Promise<RemoteHostView[]>;
  AddRemoteHost(input: RemoteHostInput): Promise<RemoteHostView>;
  UpdateRemoteHost(id: string, input: RemoteHostInput): Promise<RemoteHostView>;
  RemoveRemoteHost(id: string): Promise<void>;
  ScanSSHConfig(): Promise<RemoteHostInput[]>;
  ConnectRemoteHost(id: string): Promise<void>;
  DisconnectRemoteHost(id: string): Promise<void>;
  RemoteConnectionStatuses(): Promise<RemoteConnectionStatus[]>;
  ConfirmRemoteHostKey(hostId: string, accept: boolean): Promise<void>;
  ConfirmRemoteSecret(hostId: string, promptId: string, secret: string, accept: boolean): Promise<void>;
  ListRemoteDir(hostId: string, path: string): Promise<RemoteDirEntry[]>;
  /** tl2188r5 S1 策略面: one paged listing chunk (400/页). done=true means
   * the listing is complete. CloseRemoteDirListing frees the server-side
   * handle when the explorer collapses the dir or navigates away. */
  ListRemoteDirPage(hostId: string, path: string): Promise<RemoteDirPageView>;
  CloseRemoteDirListing(hostId: string, path: string): Promise<void>;
  ReadRemoteFile(hostId: string, path: string): Promise<RemoteFilePreview>;
  /** tl2167 explorer right-click: download one remote file via a native Save
   * dialog; resolves the chosen local path. */
  DownloadRemoteFile(hostId: string, remotePath: string): Promise<string>;
  /** tl2167 explorer right-click: file properties (size/permission/mtime). */
  RemoteFileInfo(hostId: string, remotePath: string): Promise<RemoteFileInfoView>;
  WriteRemoteFile(hostId: string, path: string, body: string, expectMtimeUnix: number): Promise<RemoteWriteResult>;
  MkdirRemote(hostId: string, path: string): Promise<void>;
  RenameRemotePath(hostId: string, oldPath: string, newPath: string): Promise<void>;
  DeleteRemotePath(hostId: string, path: string, recursive: boolean): Promise<void>;
  RemoteForwards(hostId: string): Promise<RemoteForwardView[]>;
  AddRemoteForward(hostId: string, input: RemoteForwardInput): Promise<RemoteForwardView>;
  RemoveRemoteForward(hostId: string, forwardId: string): Promise<void>;
  OpenRemoteWorkspace(hostId: string, workspace: string): Promise<void>;
  PickRemoteIdentityFile(): Promise<string>;
  CheckRemotePlatform(hostId: string): Promise<void>;
  StopRemoteServer(hostId: string, workspace: string): Promise<void>;
  RemoteServerStatus(hostId: string, workspace: string): Promise<RemoteServerView>;
  RemoteServerLogs(hostId: string, workspace: string, tailLines: number): Promise<string>;
  RemoteLastWorkspace(hostId: string): Promise<string>;
  ScanRemoteLegacyWorkbenchData(): Promise<RemoteLegacyWorkbenchData>;
  CleanRemoteLegacyWorkbenchData(target: "mirrors" | "trust"): Promise<void>;

  // [drift-check repair, 2026-09-24] generated methods with no handwritten twin —
  // property form keeps signatures auto-synced with wailsjs (task-264 build fix).
  AIRenameSession: typeof GeneratedApp.AIRenameSession;
  AcceptDelivery: typeof GeneratedApp.AcceptDelivery;
  AcceptDeliveryToTab: typeof GeneratedApp.AcceptDeliveryToTab;
  CancelTaskByKey: typeof GeneratedApp.CancelTaskByKey;
  CaptureInboxTarget: typeof GeneratedApp.CaptureInboxTarget;
  CreateBlankProject: typeof GeneratedApp.CreateBlankProject;
  DismissTodoBatchForTab: typeof GeneratedApp.DismissTodoBatchForTab;
  EnqueueInboxFollowup: typeof GeneratedApp.EnqueueInboxFollowup;
  EnqueueInboxFollowupForTarget: typeof GeneratedApp.EnqueueInboxFollowupForTarget;
  EnqueueInboxFollowupWithInvocations: typeof GeneratedApp.EnqueueInboxFollowupWithInvocations;
  ExportScrollDiagnostics: typeof GeneratedApp.ExportScrollDiagnostics;
  GetHistoryIndexStatus: typeof GeneratedApp.GetHistoryIndexStatus;
  DeleteWorkspaceEntriesPermanent: typeof GeneratedApp.DeleteWorkspaceEntriesPermanent;
  RenameWorkspaceEntry: typeof GeneratedApp.RenameWorkspaceEntry;
  TrashWorkspaceEntries: typeof GeneratedApp.TrashWorkspaceEntries;
  GetHistorySearchContext: typeof GeneratedApp.GetHistorySearchContext;
  GetPinnedFilesForTab: typeof GeneratedApp.GetPinnedFilesForTab;
  GetTaskCatalogStatus: typeof GeneratedApp.GetTaskCatalogStatus;
  GetToolRecoveryForTab: typeof GeneratedApp.GetToolRecoveryForTab;
  ListHistorySessions: typeof GeneratedApp.ListHistorySessions;
  ListTaskEventPage: typeof GeneratedApp.ListTaskEventPage;
  ListTaskPage: typeof GeneratedApp.ListTaskPage;
  LookupInboxFollowupForTarget: typeof GeneratedApp.LookupInboxFollowupForTarget;
  MCPAppCallTool: typeof GeneratedApp.MCPAppCallTool;
  MCPAppCallToolForTab: typeof GeneratedApp.MCPAppCallToolForTab;
  MCPAppResourceDigest: typeof GeneratedApp.MCPAppResourceDigest;
  MCPAppResourceDigestForTab: typeof GeneratedApp.MCPAppResourceDigestForTab;
  MCPCloseAppInstance: typeof GeneratedApp.MCPCloseAppInstance;
  MCPCloseAppInstanceForTab: typeof GeneratedApp.MCPCloseAppInstanceForTab;
  MCPOpenAppInstance: typeof GeneratedApp.MCPOpenAppInstance;
  MCPOpenAppInstanceForTab: typeof GeneratedApp.MCPOpenAppInstanceForTab;
  MCPOpenAppLink: typeof GeneratedApp.MCPOpenAppLink;
  MCPOpenAppLinkForTab: typeof GeneratedApp.MCPOpenAppLinkForTab;
  OpenLocalPathInExternalOpener: typeof GeneratedApp.OpenLocalPathInExternalOpener;
  OpenTaskSessionByKey: typeof GeneratedApp.OpenTaskSessionByKey;
  OpenTopicSessionDetached: typeof GeneratedApp.OpenTopicSessionDetached;
  PickBlankProjectParent: typeof GeneratedApp.PickBlankProjectParent;
  PinFileForTab: typeof GeneratedApp.PinFileForTab;
  RebuildHistoryIndex: typeof GeneratedApp.RebuildHistoryIndex;
  RebuildTaskCatalog: typeof GeneratedApp.RebuildTaskCatalog;
  RequeueTaskByKey: typeof GeneratedApp.RequeueTaskByKey;
  ResolveOpenablePathForTab: typeof GeneratedApp.ResolveOpenablePathForTab;
  ResolveRevealablePathForTab: typeof GeneratedApp.ResolveRevealablePathForTab;
  ResolveToolRecoveryForTab: typeof GeneratedApp.ResolveToolRecoveryForTab;
  SaveLocalPathAs: typeof GeneratedApp.SaveLocalPathAs;
  SearchHistoryContent: typeof GeneratedApp.SearchHistoryContent;
  SetQualityFloor: typeof GeneratedApp.SetQualityFloor;
  SetQualityFloorForTab: typeof GeneratedApp.SetQualityFloorForTab;
  SetQuickCommands: typeof GeneratedApp.SetQuickCommands;
  StopTaskByKey: typeof GeneratedApp.StopTaskByKey;
  UnpinFileForTab: typeof GeneratedApp.UnpinFileForTab;

}
// Compile-time drift check. Exclude<A, B> extracts keys in A that are missing
// from B. If that set is non-empty, AssertNever<non-never> fails with
// "Type 'X' does not satisfy the constraint 'never'".
// _CheckGenToApp errors mean a generated Go method has no TS counterpart.
// These compare method *names* only; full signature checking isn't possible here
// because local types (types.ts) use plain interfaces while generated types
// (models.ts) use classes with a convertValues prototype method. The structural
// mismatch would produce false positives. Method-arity and parameter-order drift
// are caught at the call sites by tsc when components invoke app.<method>(...).
type AssertNever<T extends never> = T;
type GeneratedAppKeys = keyof typeof GeneratedApp;
type GeneratedAppMissing =
  string extends GeneratedAppKeys ? true :
  number extends GeneratedAppKeys ? true :
  symbol extends GeneratedAppKeys ? true :
  false;
export type _CheckGenToApp = AssertNever<
  GeneratedAppMissing extends true ? never : Exclude<GeneratedAppKeys, keyof AppBindings>
>;

interface WailsRuntime {
  EventsOn(name: string, cb: (...data: unknown[]) => void): () => void;
  BrowserOpenURL(url: string): void;
  WindowSetSystemDefaultTheme?(): void;
  WindowSetLightTheme?(): void;
  WindowSetDarkTheme?(): void;
  WindowSetBackgroundColour?(r: number, g: number, b: number, a: number): void;
  WindowGetSize?(): Promise<{ w: number; h: number }>;
  WindowGetPosition?(): Promise<{ x: number; y: number }>;
  WindowIsMaximised?(): Promise<boolean>;
  ClipboardSetText?(text: string): Promise<boolean>;
  ClipboardGetText?(): Promise<string>;
  // Native OS file drop; useDropTarget gates delivery to --wails-drop-target elements. Absent in browser mocks.
  OnFileDrop?(cb: (x: number, y: number, paths: string[]) => void, useDropTarget: boolean): void;
  OnFileDropOff?(): void;
}

declare global {
  interface Window {
    runtime?: WailsRuntime;
    go?: { main?: { App?: AppBindings } };
  }
}

// Must match desktop/app.go's eventChannel constant.
export const EVENT_CHANNEL = "agent:event";
const RECENT_NATIVE_FILE_DRAG_MS = 2000;
const WAILS_NON_FILE_DRAG_MESSAGE = "additional File object is not a file on the disk";
const UNCAUGHT_ERROR_PREFIX_RE = /^Uncaught(?:\s+\(in promise\))?(?:\s+\w*Error)?:\s*/i;
const WAILS_IPC_CONNECTING_RE = /Failed to execute 'send' on 'WebSocket': Still in CONNECTING state/i;
const WAILS_IPC_NULL_SEND_RE = /Cannot read properties of null \(reading 'send'\)/i;

// Resolve the Wails binding at CALL time, not module-load time: in dev the Wails
// runtime can inject window.go AFTER this module first evaluates, so snapshotting
// once would pin the browser mock for the whole session (and show fake data — the
// dev mock's model list leaking into the real app was exactly this bug).
function realApp(): AppBindings | undefined {
  return typeof window !== "undefined" ? window.go?.main?.App : undefined;
}

let mockSingleton: AppBindings | null = null;
let mockLoadPromise: Promise<AppBindings> | null = null;
function loadBrowserMockApp(): Promise<AppBindings> {
  if (mockSingleton) return Promise.resolve(mockSingleton);
  if (!mockLoadPromise) {
    mockLoadPromise = import("./bridgeBrowserMock").then(({ makeMockApp }) => {
      mockSingleton = makeMockApp({ emit: emitMockEvent, emitUpdater });
      return mockSingleton;
    });
  }
  return mockLoadPromise;
}

// onEvent subscribes to the agent's typed event stream; returns an unsubscribe.
export function onEvent(cb: (e: WireEvent) => void): () => void {
  if (realApp() && typeof window !== "undefined" && window.runtime) {
    return window.runtime.EventsOn(EVENT_CHANNEL, (payload) => cb(payload as WireEvent));
  }
  return mockSubscribe(cb);
}

export interface TerminalOutputEvent {
  id: string;
  data: string;
}

export interface TerminalExitEvent {
  id: string;
  exitCode: number;
  removed?: boolean;
}

function terminalEventPayload<T>(payload: unknown): T | null {
  if (!payload || typeof payload !== "object") return null;
  return payload as T;
}

export function onTerminalOutput(cb: (event: TerminalOutputEvent) => void): () => void {
  if (realApp() && typeof window !== "undefined" && window.runtime) {
    return window.runtime.EventsOn("terminal:output", (payload) => {
      const event = terminalEventPayload<TerminalOutputEvent>(payload);
      if (event?.id && typeof event.data === "string") cb(event);
    });
  }
  mockTerminalOutputListeners.add(cb);
  return () => mockTerminalOutputListeners.delete(cb);
}

export function onTerminalExit(cb: (event: TerminalExitEvent) => void): () => void {
  if (realApp() && typeof window !== "undefined" && window.runtime) {
    return window.runtime.EventsOn("terminal:exit", (payload) => {
      const event = terminalEventPayload<TerminalExitEvent>(payload);
      if (event?.id && typeof event.exitCode === "number") cb(event);
    });
  }
  mockTerminalExitListeners.add(cb);
  return () => mockTerminalExitListeners.delete(cb);
}

const mockTerminalOutputListeners = new Set<(event: TerminalOutputEvent) => void>();
const mockTerminalExitListeners = new Set<(event: TerminalExitEvent) => void>();

export function __emitMockTerminalOutput(event: TerminalOutputEvent): void {
  mockTerminalOutputListeners.forEach((listener) => listener(event));
}

export function __emitMockTerminalExit(event: TerminalExitEvent): void {
  mockTerminalExitListeners.forEach((listener) => listener(event));
}

// onUpdaterProgress subscribes to the auto-updater's progress events (a separate
// channel from the agent stream); returns an unsubscribe. Must match the event
// name emitted in desktop/updater_app.go.
export function onUpdaterProgress(cb: (p: UpdateProgress) => void): () => void {
  if (realApp() && typeof window !== "undefined" && window.runtime) {
    return window.runtime.EventsOn("updater:progress", (p) => cb(p as UpdateProgress));
  }
  updaterListeners.add(cb);
  return () => {
    updaterListeners.delete(cb);
  };
}

function errorMessage(err: unknown): string {
  if (err && typeof err === "object" && "message" in err) {
    const msg = (err as { message?: unknown }).message;
    if (typeof msg === "string") return msg;
  }
  return String(err);
}

export function isWailsNonFileDragError(err: unknown, recentNativeFileDrag = false): boolean {
  const msg = errorMessage(err).trim().replace(UNCAUGHT_ERROR_PREFIX_RE, "");
  if (msg.includes(WAILS_NON_FILE_DRAG_MESSAGE)) return true;
  return recentNativeFileDrag && msg.toLowerCase() === "invalid argument";
}

export function isWailsNonFileDragErrorEvent(
  event: Pick<ErrorEvent, "error" | "message">,
  recentNativeFileDrag = false,
): boolean {
  if (isWailsNonFileDragError(event.error ?? event.message, recentNativeFileDrag)) return true;
  return event.error != null && isWailsNonFileDragError(event.message, recentNativeFileDrag);
}

export function isTransientWailsIPCError(err: unknown): boolean {
  const msg = errorMessage(err).trim().replace(UNCAUGHT_ERROR_PREFIX_RE, "");
  return WAILS_IPC_CONNECTING_RE.test(msg) || WAILS_IPC_NULL_SEND_RE.test(msg);
}

function dataTransferLooksLikeFileDrag(dt: DataTransfer | null): boolean {
  if (!dt) return false;
  if (dt.files?.length > 0) return true;
  return Array.from(dt.types ?? []).includes("Files");
}

let wailsDragSuppressionRefs = 0;
let wailsDragSuppressionUninstall: (() => void) | null = null;
let lastNativeFileDragAt = 0;

export function installWailsNonFileDragErrorSuppression(): () => void {
  if (typeof window === "undefined") return () => {};

  wailsDragSuppressionRefs += 1;
  if (!wailsDragSuppressionUninstall) {
    const markNativeFileDrag = (e: DragEvent) => {
      if (dataTransferLooksLikeFileDrag(e.dataTransfer)) lastNativeFileDragAt = Date.now();
    };
    const hasRecentNativeFileDrag = () => Date.now() - lastNativeFileDragAt <= RECENT_NATIVE_FILE_DRAG_MS;
    const suppressNonFileDragError = (e: ErrorEvent) => {
      if (isWailsNonFileDragErrorEvent(e, hasRecentNativeFileDrag()) || isTransientWailsIPCError(e.error ?? e.message)) {
        e.preventDefault();
      }
    };
    const suppressNonFileDragRejection = (e: PromiseRejectionEvent) => {
      if (isWailsNonFileDragError(e.reason, hasRecentNativeFileDrag()) || isTransientWailsIPCError(e.reason)) {
        e.preventDefault();
      }
    };

    window.addEventListener("dragenter", markNativeFileDrag, true);
    window.addEventListener("dragover", markNativeFileDrag, true);
    window.addEventListener("drop", markNativeFileDrag, true);
    window.addEventListener("error", suppressNonFileDragError);
    window.addEventListener("unhandledrejection", suppressNonFileDragRejection);
    wailsDragSuppressionUninstall = () => {
      window.removeEventListener("dragenter", markNativeFileDrag, true);
      window.removeEventListener("dragover", markNativeFileDrag, true);
      window.removeEventListener("drop", markNativeFileDrag, true);
      window.removeEventListener("error", suppressNonFileDragError);
      window.removeEventListener("unhandledrejection", suppressNonFileDragRejection);
      lastNativeFileDragAt = 0;
    };
  }

  let disposed = false;
  return () => {
    if (disposed) return;
    disposed = true;
    wailsDragSuppressionRefs = Math.max(0, wailsDragSuppressionRefs - 1);
    if (wailsDragSuppressionRefs === 0 && wailsDragSuppressionUninstall) {
      wailsDragSuppressionUninstall();
      wailsDragSuppressionUninstall = null;
    }
  };
}

// onFilesDropped subscribes to native OS file drops landing on the composer (the
// --wails-drop-target element); the callback gets the dropped files' absolute
// paths. No-op in the browser dev mock, where the runtime is absent.
export function onFilesDropped(cb: (paths: string[]) => void): () => void {
  const rt = typeof window !== "undefined" ? window.runtime : undefined;
  if (!rt?.OnFileDrop) return () => {};

  // Wails' internal ResolveFilePaths throws when a non-file object (e.g. the
  // window icon) is dragged onto the webview. The error is uncaught and crashes
  // the app. Intercept it here so only real file drops reach the callback.
  const uninstallDragSuppression = installWailsNonFileDragErrorSuppression();

  rt.OnFileDrop((_x, _y, paths) => {
    if (Array.isArray(paths) && paths.length > 0) cb(paths);
  }, true);
  return () => {
    rt.OnFileDropOff?.();
    uninstallDragSuppression();
  };
}

// onReady subscribes to the agent:ready event fired when boot.Build completes.
// The frontend re-fetches Meta/Context/History when this lands.
// onRuntimeRebuilt fires when a tab's controller is replaced in place
// (model/effort/token-mode switch, clear-while-running). The rebuilt
// controller restarts prompt ids, so per-tab id-keyed state must reset.
export function onRuntimeRebuilt(cb: (tabId?: string, runtimeEpoch?: string) => void): () => void {
  if (realApp() && typeof window !== "undefined" && window.runtime) {
    return window.runtime.EventsOn("runtime:rebuilt", (tabId?: unknown, runtimeEpoch?: unknown) =>
      cb(
        typeof tabId === "string" ? tabId : undefined,
        typeof runtimeEpoch === "string" ? runtimeEpoch : undefined,
      )
    );
  }
  return () => {};
}

// onEffortApplying fires when an effort switch took the fallback rebuild path
// (task 1301): the composer shows the "applying reasoning effort" transition
// beside the effort control. Since tl1388 the rebuild runs in the background
// (the call returns at once), so the transition stays up until the rebuild's
// runtime:rebuilt fence or the effort:settled event clears it. The fast
// paths never emit, so normal sessions never see the transition.
export function onEffortApplying(cb: (tabId?: string) => void): () => void {
  if (realApp() && typeof window !== "undefined" && window.runtime) {
    return window.runtime.EventsOn("effort:applying", (tabId?: unknown) =>
      cb(typeof tabId === "string" ? tabId : undefined)
    );
  }
  return () => {};
}

// onEffortSettled fires when a tab's background effort rebuild finished one
// way or another (tl1388): the swap's runtime:rebuilt fence is the primary
// clear, but an exit that never swaps — the switch turned out already
// applied, or the rebuild failed — emits no fence and would leave the
// "applying reasoning effort" transition lit forever. This event is that
// exit's settle signal; the listener clears unconditionally.
export function onEffortSettled(cb: (tabId?: string) => void): () => void {
  if (realApp() && typeof window !== "undefined" && window.runtime) {
    return window.runtime.EventsOn("effort:settled", (tabId?: unknown) =>
      cb(typeof tabId === "string" ? tabId : undefined)
    );
  }
  return () => {};
}

// onModelApplying fires when a model switch took the fallback rebuild path
// (tl1389, the effort seam carried to the model side): the composer shows
// the "applying model" transition beside the switcher until the
// SetModelForTab call settles (the settled tab:meta push and the
// runtime:rebuilt fence clear it). The fast paths never emit, so normal
// sessions never see the transition.
export function onModelApplying(cb: (tabId?: string) => void): () => void {
  if (realApp() && typeof window !== "undefined" && window.runtime) {
    return window.runtime.EventsOn("model:applying", (tabId?: unknown) =>
      cb(typeof tabId === "string" ? tabId : undefined)
    );
  }
  return () => {};
}

// tl2001: one row of the cold-batch compact result list (mirrors the Go
// coldBatchSessionResult shape).
export interface ColdBatchCompactSessionResult {
  path: string;
  title: string;
  status: "compacted" | "skipped" | "failed";
  reason?: string;
  bytesBefore: number;
  bytesAfter?: number;
  durationMs?: number;
}

// tl2001: terminal payload of the project cold-batch compact (mirrors the Go
// coldBatchCompactDonePayload shape) — counts, the serving compact model,
// the per-session result list and the batch's billable request count.
export interface ColdBatchCompactDonePayload {
  workspaceRoot: string;
  compacted: number;
  skipped: number;
  failed: number;
  model: string;
  durationMs: number;
  results: ColdBatchCompactSessionResult[];
  usageRequests: number;
}

// onColdBatchCompactDone fires when the project cold-batch compact finishes
// (tl2001): the batch runs in the background after the context-menu click,
// so this event is the only summary channel. Fired exactly once per batch.
export function onColdBatchCompactDone(cb: (payload: ColdBatchCompactDonePayload) => void): () => void {
  if (realApp() && typeof window !== "undefined" && window.runtime) {
    return window.runtime.EventsOn("coldBatchCompact:done", (payload?: unknown) =>
      cb(payload as ColdBatchCompactDonePayload)
    );
  }
  return () => {};
}

export function onReady(cb: (tabId?: string) => void): () => void {
  if (realApp() && typeof window !== "undefined" && window.runtime) {
    return window.runtime.EventsOn("agent:ready", (tabId?: unknown) => cb(typeof tabId === "string" ? tabId : undefined));
  }
  // In dev mock, fire immediately since there's no real boot sequence.
  cb();
  return () => {};
}

export function onProjectTreeChanged(cb: () => void): () => void {
  if (realApp() && typeof window !== "undefined" && window.runtime) {
    return window.runtime.EventsOn("project-tree:changed", (payload?: unknown) => (payload as { reason?: unknown } | undefined)?.reason !== "runtime" && (payload as { reason?: unknown } | undefined)?.reason !== "catalog-v2" && cb());
  }
  return () => {};
}

// 任务 619: the backend emits "tabs:restored" once the persisted tab skeleton
// (desktop-tabs.json) is published — ListTabs then carries every restored
// tab's title, long before any controller build finishes. The frontend uses
// it to render the tab bar immediately instead of waiting for agent:ready.
// No dev-mock fire: in mock mode the tab list is already static.
// tl153候选（启动激活竞态根治）: the payload carries the backend's authoritative
// activeTabID ({activeTabId}) so the frontend can discard any in-flight
// remembered-tab provisional choice and re-align to the single source of truth.
export interface TabsRestoredEvent {
  activeTabId?: string;
}

export function onTabsRestored(cb: (event: TabsRestoredEvent) => void): () => void {
  if (realApp() && typeof window !== "undefined" && window.runtime) {
    return window.runtime.EventsOn("tabs:restored", (payload?: unknown) => {
      let event: TabsRestoredEvent = {};
      if (payload && typeof payload === "object") {
        const raw = payload as TabsRestoredEvent;
        if (typeof raw.activeTabId === "string") event = { activeTabId: raw.activeTabId };
      }
      cb(event);
    });
  }
  return () => {};
}

// Task 688: the backend emits "tab:backend-activated" when it opens AND
// activates a tab outside any frontend navigation (today: the one-click
// analysis family). The frontend follows it with the same navigation a tab
// click takes, so the content area moves to the new tab instead of staying on
// the previous conversation.
export interface BackendTabActivatedEvent {
  tabId: string;
  reason: string;
}

export function onBackendTabActivated(cb: (event: BackendTabActivatedEvent) => void): () => void {
  if (realApp() && typeof window !== "undefined" && window.runtime) {
    return window.runtime.EventsOn("tab:backend-activated", (payload?: unknown) => {
      if (payload && typeof payload === "object") {
        const event = payload as BackendTabActivatedEvent;
        if (typeof event.tabId === "string" && event.tabId) cb(event);
      }
    });
  }
  return () => {};
}

// onTopicActivation subscribes to the "topic:activation" channel carrying the
// lifecycle of ticketed StartTopicActivation requests (starting/ready/failed/
// cancelled). Returns an unsubscribe.
export function onTopicActivation(cb: (event: TopicActivationEvent) => void): () => void {
  if (realApp() && typeof window !== "undefined" && window.runtime) {
    return window.runtime.EventsOn("topic:activation", (payload?: unknown) => {
      if (payload && typeof payload === "object") cb(payload as TopicActivationEvent);
    });
  }
  mockTopicActivationListeners.add(cb);
  return () => mockTopicActivationListeners.delete(cb);
}

// onTabMeta subscribes to the "tab:meta" channel: a full refreshed Meta pushed
// after the backend recomputes the expensive MetaForTab fields (git branch,
// image-input capability) in the background.
export function onTabMeta(cb: (event: TabMetaRefreshEvent) => void): () => void {
  if (realApp() && typeof window !== "undefined" && window.runtime) {
    return window.runtime.EventsOn("tab:meta", (payload?: unknown) => {
      if (payload && typeof payload === "object") cb(payload as TabMetaRefreshEvent);
    });
  }
  // Mock (browser dev) mode: the only tab:meta emitter was the dev-only mock
  // bridge removed with the tl1826 first batch; registration is a no-op now.
  return () => {};
}

const mockTopicActivationListeners = new Set<(event: TopicActivationEvent) => void>();

export function __emitMockTopicActivation(event: TopicActivationEvent): void {
  mockTopicActivationListeners.forEach((listener) => listener(event));
}

export function onSessionRecovered(cb: (payload: SessionRecoveryEvent) => void): () => void {
  if (realApp() && typeof window !== "undefined" && window.runtime) {
    return window.runtime.EventsOn("session:recovered", (payload?: unknown) => cb((payload ?? {}) as SessionRecoveryEvent));
  }
  return () => {};
}

// 任务991: the background-tab ask reminder. The backend fires this only when
// an AskRequest provably lands on a non-active tab; waitMs is the same-source
// auto-decide window (0 = attended ask, toast persists until answered or
// dismissed), so the toast expires with the decision instead of racing a
// hardcoded copy of it.
export interface AskBackgroundNotice {
  tabId: string;
  askId: string;
  waitMs: number;
  summary: string;
}

export function onAskBackground(cb: (payload: AskBackgroundNotice) => void): () => void {
  if (realApp() && typeof window !== "undefined" && window.runtime) {
    return window.runtime.EventsOn("ask:background", (payload?: unknown) => cb((payload ?? {}) as AskBackgroundNotice));
  }
  return () => {};
}

export function onSessionActiveVersionChanged(cb: (payload: SessionRecoveryEvent) => void): () => void {
  if (typeof window === "undefined" || !window.runtime?.EventsOn) return () => {};
  return window.runtime.EventsOn("session:active-version-changed", (payload?: unknown) => cb((payload ?? {}) as SessionRecoveryEvent));
}

// tl1402: the versions panel's synthesis/merge rewrites the main transcript in
// place; the backend emits this once per successful run (the merge path from
// recovery_consolidate.go, the synthesis path from recovery_head_synthesize.go).
// Open tabs holding mainPath reload their transcript projection instead of
// serving the pre-synthesis in-memory snapshot (the 20261105 "opened
// conversation looks like it lost its history" report).
export interface SessionConsolidatedEvent {
  mainPath?: string;
}

export function onSessionConsolidated(cb: (payload: SessionConsolidatedEvent) => void): () => void {
  if (typeof window === "undefined" || !window.runtime?.EventsOn) return () => {};
  return window.runtime.EventsOn("session:consolidated", (payload?: unknown) => cb((payload ?? {}) as SessionConsolidatedEvent));
}

export function onSessionRecoveryFailed(cb: (payload: SessionRecoveryFailedEvent) => void): () => void {
  if (realApp() && typeof window !== "undefined" && window.runtime) {
    return window.runtime.EventsOn("session:recovery-failed", (payload?: unknown) => cb((payload ?? {}) as SessionRecoveryFailedEvent));
  }
  return () => {};
}

export function onRemoteStatus(cb: (s: RemoteConnectionStatus) => void): () => void {
  if (realApp() && typeof window !== "undefined" && window.runtime) {
    return window.runtime.EventsOn("remote:status", (payload?: unknown) => cb((payload ?? {}) as RemoteConnectionStatus));
  }
  return registerMockRemoteListener("status", cb as (v: unknown) => void);
}

export function onRemoteForwards(cb: (e: RemoteForwardsEvent) => void): () => void {
  if (realApp() && typeof window !== "undefined" && window.runtime) {
    return window.runtime.EventsOn("remote:forwards", (payload?: unknown) => cb((payload ?? {}) as RemoteForwardsEvent));
  }
  return registerMockRemoteListener("forwards", cb as (v: unknown) => void);
}

export function onRemoteServer(cb: (s: RemoteServerView) => void): () => void {
  if (realApp() && typeof window !== "undefined" && window.runtime) {
    return window.runtime.EventsOn("remote:server", (payload?: unknown) => cb((payload ?? {}) as RemoteServerView));
  }
  return registerMockRemoteListener("server", cb as (v: unknown) => void);
}

// Mock event fan-out so browser-dev and tsx tests can drive remote:* events
// without a Wails runtime.
type MockRemoteChannel = "status" | "forwards" | "server";
const mockRemoteListeners: Record<MockRemoteChannel, Set<(v: unknown) => void>> = {
  status: new Set(),
  forwards: new Set(),
  server: new Set(),
};
function registerMockRemoteListener(ch: MockRemoteChannel, cb: (v: unknown) => void): () => void {
  mockRemoteListeners[ch].add(cb);
  return () => mockRemoteListeners[ch].delete(cb);
}
export function __emitMockRemote(ch: MockRemoteChannel, payload: unknown): void {
  for (const cb of mockRemoteListeners[ch]) cb(payload);
}

// app proxies each call to the live binding (or the dev mock only when truly
// outside the shell), so a late-injected window.go is picked up transparently.
function bridgeBreadcrumb(method: string): string {
  if (method === "ReportCrash" || method === "RecordUIPerf") return "";
  if (/^(Submit|SubmitDisplay|RunShell|Steer|Cancel|Approve|AnswerQuestion|ReplayPendingPrompts)/.test(method))
    return `turn ${method}`;
  if (/^(SetModel|SetEffort|SetDefaultModel|SetPlannerModel|SetGuardianModel|SetVisionModel|SetWebSearchModel|SetSubagentModel|SetSubagentEffort|SetMaxSubagentDepth|SetMaxSubagentConcurrency|SetMaxParallelWriters)/.test(method))
    return `model ${method}`;
  if (/^(SetDesktop|SetCloseBehavior|SetDisplayMode|SetStatusBar|SetReasoningDisplayMode|SetExpandThinking|SetAutoPlan|SetDefaultToolApprovalMode|SetCompactRatio|SetReasoningLanguage)/.test(method))
    return `settings ${method}`;
  if (/^(SetConnectionKey|AddProviderConnection|RenameProviderConnections|SaveProvider|SetProviderWebSearch|SaveProviderModelCatalogs|AddOfficialProviderAccess|UpgradeDeepSeekProviderAccess|AddProviderPresetAccess|ResetProviderPresetAccess|RemoveProviderAccess|RemoveProviderAccesses|DeleteProvider|SaveProviderKey|SetProviderKey|ClearProviderKey|TestProviderModel|FetchProviderModelCatalog|FetchAllProviderModelCatalogs|FetchProviderModels|FetchAllProviderModels|ConnectKey)/.test(method))
    return `provider ${method}`;
  if (/^(CheckUpdate|ApplyUpdateRequest|ForkApplyUpdate|OpenDownloadPage|OpenUserConfigPath|ReloadUserConfig)/.test(method)) return `update ${method}`;
  if (/^(InstallMCPServer|UpdateMCPServer|RemoveMCPServer|AuthenticateMCPServer|ReconnectMCPServer|ClearMCPServerAuthentication|SetMCPServer)/.test(method))
    return `mcp ${method}`;
  if (/^(AddSkillPath|RemoveSkillPath|SetSkillPathEnabled|RefreshSkills|SetSkillEnabled|SetSkillImplicitInvocation|AcceptSkillSuggestion|AvailableSubagentTools|CreateSubagentProfile|UpdateSubagentProfile|DeleteSubagentProfile|SetSubagentProfileModel|SetSubagentProfileEffort|TrySubagentProfile|CancelTrySubagentProfile)/.test(method))
    return `skill ${method}`;
  if (/^(MinimiseMainWindow|ToggleMaximiseMainWindow|IsMainWindowMaximised|CloseMainWindow)$/.test(method)) return `window ${method}`;
  if (/^(OpenProjectTab|OpenGlobalTab|OpenTopicSession|EnsureBlankTab|ActivateTopic|StartTopicActivation|EnsureBlankSurface|SetActiveTab|CloseTab|RegisterNavigationIntent|CloseMergedWorktreeTab|ReorderTabs|CreateTopic|RenameTopic|DeleteTopic|TrashTopic|RenameProject|RemoveWorkspace|SwitchWorkspace|PickWorkspace|IsolatedWorktreeAvailability|CreateIsolatedWorktree|InspectWorktreeMerge|GetWorktreeStatus|PrepareWorktreeMerge|ReconcileRecoveryVersions|MergeWorktreeBack|FinalizeWorktreeMerge|DeliveryWorktreeAvailability|CreateDeliveryWorktree)/.test(method))
    return `nav ${method}`;
  return "";
}

function elapsedMs(startedAt: number): number {
  const now = typeof performance !== "undefined" ? performance.now() : Date.now();
  return Math.max(0, Math.round(now - startedAt));
}

export const app: AppBindings = new Proxy({} as AppBindings, {
  get(_t, prop) {
    const target = realApp();
    const method = String(prop);
    if (target) {
      const v = (target as unknown as Record<string, unknown>)[method];
      if (typeof v !== "function") return v;
      return (...args: unknown[]) => {
        const crumb = bridgeBreadcrumb(method);
        const startedAt = crumb ? (typeof performance !== "undefined" ? performance.now() : Date.now()) : 0;
        if (crumb) addBreadcrumb("bridge", crumb);
        // tl1417: every call, name only, into the activity lane — the curated
        // crumb above stays as it is; this is what fills the 33s gap of issue #82.
        noteActivity("bridge", method);
        try {
          const result = maybeShare(method, args, () => (v as (...a: unknown[]) => unknown).apply(target, args));
          if (result && typeof (result as Promise<unknown>).then === "function") {
            return (result as Promise<unknown>).then(
              (value) => {
                if (crumb) addBreadcrumb("bridge", `${crumb} done ms=${elapsedMs(startedAt)}`);
                noteActivity("bridge.done", method);
                return value;
              },
              (err) => {
                if (crumb) addBreadcrumb("bridge.error", `${method} ms=${elapsedMs(startedAt)}`);
                noteActivity("bridge.error", method);
                throw err;
              },
            );
          }
          if (crumb) addBreadcrumb("bridge", `${crumb} done ms=${elapsedMs(startedAt)}`);
          noteActivity("bridge.done", method);
          return result;
        } catch (err) {
          if (crumb) addBreadcrumb("bridge.error", `${method} ms=${elapsedMs(startedAt)}`);
          noteActivity("bridge.error", method);
          throw err;
        }
      };
    }
    // Browser dev / test mock: lazy-load bridgeBrowserMock.ts on first call.
    // Production Wails builds always have realApp() non-null and never fetch this chunk.
    return (...args: unknown[]) => {
      const crumb = bridgeBreadcrumb(method);
      const startedAt = crumb ? (typeof performance !== "undefined" ? performance.now() : Date.now()) : 0;
      if (crumb) addBreadcrumb("bridge", crumb);
      noteActivity("bridge", method);
      return (maybeShare(method, args, () =>
        loadBrowserMockApp().then((mockTarget) => {
          const v = (mockTarget as unknown as Record<string, unknown>)[method];
          if (typeof v !== "function") return v;
          return (v as (...a: unknown[]) => unknown).apply(mockTarget, args);
        }),
      ) as Promise<unknown>).then(
        (value: unknown) => {
          if (crumb) addBreadcrumb("bridge", `${crumb} done ms=${elapsedMs(startedAt)}`);
          noteActivity("bridge.done", method);
          return value;
        },
        (err: unknown) => {
          if (crumb) addBreadcrumb("bridge.error", `${method} ms=${elapsedMs(startedAt)}`);
          noteActivity("bridge.error", method);
          throw err;
        },
      );
    };
  },
});

// tl1417: one subscription per runtime channel feeding the activity lane with
// the event kind (agent:event) or the channel name — never the payload. Taps
// are installed once, by the performance monitor, and only when the Wails
// runtime is present; the dev mock has no runtime and gets nothing.
const ACTIVITY_TAP_CHANNELS = [
  "agent:ready", "ask:background", "effort:applying", "effort:settled", "model:applying", "project-tree:changed",
  "remote:forwards", "remote:server", "remote:status", "runtime:rebuilt", "session:active-version-changed",
  "session:consolidated", "session:recovered", "session:recovery-failed", "tab:backend-activated", "tab:meta",
  "tabs:restored", "terminal:exit", "terminal:output", "topic:activation", "updater:progress",
] as const;
let streamActivityTapInstalled = false;

export function installStreamActivityTap(): void {
  if (streamActivityTapInstalled || typeof window === "undefined" || !window.runtime?.EventsOn) return;
  streamActivityTapInstalled = true;
  try {
    window.runtime.EventsOn(EVENT_CHANNEL, (payload) => {
      const kind = (payload as { kind?: unknown } | undefined)?.kind;
      noteActivity("stream", typeof kind === "string" && kind ? kind : "event");
    });
    for (const channel of ACTIVITY_TAP_CHANNELS) {
      window.runtime.EventsOn(channel, () => noteActivity("stream", channel));
    }
  } catch {
    // A tap must never break the app; the lane simply stays empty for streams.
  }
}

/** Test seam: the tap is install-once module state. */
export function resetStreamActivityTapForTest(): void {
  streamActivityTapInstalled = false;
}

// openExternal opens a URL in the system browser (so links in rendered markdown
// don't navigate the webview away from the app). Falls back to window.open in the
// browser dev mock.
export function openExternal(url: string): void {
  if (typeof window !== "undefined" && window.runtime?.BrowserOpenURL) {
    window.runtime.BrowserOpenURL(url);
  } else if (typeof window !== "undefined") {
    window.open(url, "_blank", "noopener");
  }
}

// --- browser dev mock plumbing (implementation lazy-loaded from ./bridgeBrowserMock) ---

const listeners = new Set<(e: WireEvent) => void>();

function mockSubscribe(cb: (e: WireEvent) => void): () => void {
  listeners.add(cb);
  return () => {
    listeners.delete(cb);
  };
}

function emitMockEvent(e: WireEvent): void {
  listeners.forEach((l) => l(e));
}

export function mockToolApprovalModeAfterModeChange(current: string | undefined, nextMode: Mode): ToolApprovalMode {
  if (modeHasAutoApproveTools(nextMode)) return "yolo";
  const currentMode = normalizeToolApprovalMode(current);
  return currentMode === "yolo" ? "ask" : currentMode;
}

const updaterListeners = new Set<(p: UpdateProgress) => void>();

function emitUpdater(p: UpdateProgress): void {
  updaterListeners.forEach((l) => l(p));
}

export function __emitMockUpdater(p: UpdateProgress): void {
  emitUpdater(p);
}
