import { makeMockModelSettingsBindings, type ModelSettingsBindings } from "./modelSettingsBridge";
import { mockProviderTemplate, mockPreset, mockBundlePreset, mockKimiAPIModels, mockLongCatModels, mockTokenRhythmModels, mockTokenRhythmModelOverrides, mockMiMoV25Models, mockMiniMaxModels, mockGLMAPIModels, mockGLMCodingModels, mockGLMAnthropicModels, mockQwenAPIModels, mockQwenPlanModels, mockQwenPlanVisionModels, mockStepFunModels, mockOpenCodeGoModels, mockNovitaModels, mockGMIModels, mockVercelModels, mockOllamaCloudModels } from "./mockProviderTemplates";
// Wails and the browser mock share this React-to-Go contract.
// @ts-ignore generated locally; fresh checkouts use the disabled drift check below.
import type * as GeneratedApp from "../../wailsjs/go/main/App";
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
import { FORK_RELEASES_URL } from "./forkLinks";
import { maybeShare } from "./queryCoalesce";
import { makeMockSessionCatalogBindings } from "./sessionCatalogBridge";
import { makeMockHistoryCatalogBindings, type HistoryCatalogBindings } from "./historyCatalogBridge";
import { makeMockTaskCatalogBindings, type TaskCatalogBindings } from "./taskCatalogBridge";
import { makeMockBlankProjectBindings, type BlankProjectBindings } from "./blankProjectBridge";
import { makeMockQualityFloorBindings, type QualityFloorBindings } from "./deliveryFloorBridge";
import { t } from "./i18n";
import { makeMockForkBindings } from "./forkWorktree";
import { makeMockWorktreeMergeBindings } from "./worktreeMergeMock";
import { providerIsConfigured, providerRequiresKey, removeProviderAccessesForMock } from "./providerModels";
import { DEFAULT_STATUS_BAR_ITEMS } from "./statusBarItems";
import { registerTrustedThemeBackgroundURLs } from "./themePack";
import { modeHasAutoApproveTools, modeHasPlan, modeWithAutoApproveTools, modeWithPlan, normalizeCollaborationMode, normalizeMode, normalizeToolApprovalMode } from "./types";
import { makeMockProjectTreeOrganizationBindings } from "./mockProjectTreeOrganization";
import { decisionSurfaceMockFromInput, isLongDecisionOptionsMockInput } from "./decisionSurfaceMock";
import { mockWorkspaceFile } from "./mockWorkspaceFile";
import { mockAIRenameSession, type SessionTitleBindings } from "./mockSessionTitle";
import { mockHistoryContentField, mockHistorySlice } from "./bridgeHistoryFixtures";
import { createMockModelScopePreset, type MockProviderPresetTemplate } from "./mockModelScopePreset";
import { createMockRemoteProjects } from "./mockRemoteProjects";
import { mockRemoteHostView } from "./mockRemoteHosts";
import type { RemoteProjectBindings } from "./remoteProjectBridge";
import type { ToolRecoveryBindings } from "./toolRecovery";
import type { ScrollDiagnosticBindings } from "./scrollDiagnosticBridge";
import { makeMockMCPAppBindings, type MCPAppBindings } from "./mcpAppBridge";
import { makeMockPinnedContextBindings, type PinnedContextBindings } from "./pinnedContextBridge";
import { createDesktopPreferencesMock } from "./desktopPreferencesMock";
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
  RemoteFilePreview,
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
  PromptHistoryEntry,
  PromptHistoryResult,
  ProviderModelCapabilityView,
  ProviderModelCatalogUpdate,
  ProviderPresetView,
  ProviderView,
  QuestionAnswer,
  ServerView,
  SessionMeta,
  SessionRecoveryFailedEvent,
  SessionRecoveryEvent,
  SettingsView,
  ShellInstallResult,
  SkillsSettingsView,
  AgentImportScanView,
  AgentImportRequestView,
  AgentImportReceiptView,
  SkillRootView,
  SkillSuggestion,
  SkillView,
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
import { browserPreviewShellSupport } from "./shellSupportPreview";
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
const GLOBAL_PROJECT_ORDER_KEY = "__global__";

function stripLegacyGoalBudgetFlags(arg: string): string {
  const parts = arg.trim().split(/\s+/).filter(Boolean);
  while (parts.length > 0) {
    const flag = parts[0].toLowerCase();
    if (flag !== "--research" && flag !== "--auto-research" && flag !== "--deep" && flag !== "--simple" && flag !== "--no-research") break;
    parts.shift();
  }
  return parts.join(" ");
}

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

/** 任务 856 ③: 一条对话链的只读回放（双向时间线，旧→新，来源 intact）。 */
export interface CollabDirectChainReadView {
  pairId: string;
  a: string;
  b: string;
  entries: CollabMailEntryView[];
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
}

/** 任务列表 tab 筛选（全部可省略 = 不过滤）。 */
export interface TasklistQueryFilters {
  status?: string;
  priority?: string;
  domain?: string;
  search?: string;
  createdFrom?: string;
  createdTo?: string;
  limit?: number;
}

/** 任务列表 tab 结果（rows 已在 Go 侧保证非 null 空数组）。 */
export interface TasklistQueryResult {
  path: string;
  rows: TasklistTaskRow[];
  total: number;
  limited: boolean;
  elapsedMs: number;
}

/** 实验室「测试连接」结果（readOnly 恒 true——探测句柄同样 mode=ro）。 */
export interface TestTasklistDBResult {
  path: string;
  ok: boolean;
  tasks: number;
  error: string;
  readOnly: boolean;
}

/** tl1775 面板头部「浏览器打开」结果：打开 tl.py export 静态看板
 * （tasklist.html，与 db 同目录）。stale=true = 导出早于数据库（可能过期，
 * 只提示不拦截——Go 侧不自动跑 export）。 */
export interface TasklistBoardOpenResult {
  path: string;
  stale: boolean;
  opened: boolean;
  error: string;
}

export interface AppBindings extends ToolRecoveryBindings, ModelSettingsBindings, SessionCatalogBindings, ProjectTreeOrganizationBindings, HistoryCatalogBindings, TaskCatalogBindings, BlankProjectBindings, QualityFloorBindings, SessionTitleBindings, ScrollDiagnosticBindings, RemoteProjectBindings, MCPAppBindings, PinnedContextBindings, FollowupBindings {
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
  StartTurnForTab?(tabID: string, input: string, submissionID: string): Promise<{ turnId: string; status: string; disposition?: "turn_started" | "management_handled"; runtimeEpoch?: string; submissionId?: string }>;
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
  AttachmentDataURLForTab?(tabID: string, path: string): Promise<string>;
  EnqueueInboxSteer(tabID: string, display: string, submit: string, idempotency: string): Promise<{ itemId: string; disposition: string; position: number; paused: boolean; idempotent?: boolean; error?: string }>;
  EnqueueInboxSteerForTurn?(tabID: string, turnID: string, display: string, submit: string, idempotency: string): Promise<{ itemId: string; disposition: string; position: number; paused: boolean; idempotent?: boolean; error?: string }>;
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
  SavePastedImage(dataUrl: string): Promise<string>;
  SaveClipboardImage(): Promise<string>;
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
  SetExperimentalCapabilityGroups(enabled: boolean): Promise<void>;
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
  // 任务 1070: Standard 流续跑总闸（普通对话续跑通道开闸；re-applied on
  // settings save + live controller mirror, next run applies）。
  SetStandardContinuation(enabled: boolean): Promise<void>;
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
  // Task 130: Settings → 本地服务 page (experimental).
  SetExperimentalLocalServer(enabled: boolean): Promise<void>;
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
  // 任务 1069：模型提前结束判定器续轮提醒（stalled_intent_nudge，默认关）。
  SetStalledIntentNudge(enabled: boolean): Promise<void>;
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
  SetSessionCollabHopLimit(limit: number): Promise<void>;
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
  StorageSettings(): Promise<{ defaultWorkspace: string; statePath: string; cachePath: string; extensionsPath: string }>;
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
  ReportCrash(kind: string, detail: string): Promise<void>;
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
  ReadRemoteFile(hostId: string, path: string): Promise<RemoteFilePreview>;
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
const EVENT_CHANNEL = "agent:event";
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
function getMock(): AppBindings {
  if (!mockSingleton) mockSingleton = makeMockApp();
  return mockSingleton;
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
export function onTabsRestored(cb: () => void): () => void {
  if (realApp() && typeof window !== "undefined" && window.runtime) {
    return window.runtime.EventsOn("tabs:restored", () => cb());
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
    const target = realApp() ?? getMock();
    const v = (target as unknown as Record<string, unknown>)[String(prop)];
    if (typeof v !== "function") return v;
    return (...args: unknown[]) => {
      const method = String(prop), crumb = bridgeBreadcrumb(method);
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

// --- browser dev mock --------------------------------------------------------

const listeners = new Set<(e: WireEvent) => void>();
let mockScopedTabId: string | undefined;
let mockPendingTopicActivation: { requestId: string; tabId: string } | undefined;
let mockTopicActivationCounter = 0;
// tl1424 预存红清理④: mock CreateTopic 的 id 不能只用 Date.now() —— 同毫秒内
// 连续创建(如 tl1240 ③ 桥接契约测试)会生成相同 id,第二个 topic 覆盖第一个,
// BatchTrashTopics 随即报 per-topic 失败。加单调计数器保证 id 唯一。
let mockTopicIdCounter = 0;
let mockWriteDirsProject: string[] = [];
let mockWriteDirsSession: string[] = [];
let mockWriteDirsOther: string[] = [];
let mockWriteDirsGlobal: string[] = [];

function mockSubscribe(cb: (e: WireEvent) => void): () => void {
  listeners.add(cb);
  return () => {
    listeners.delete(cb);
  };
}

function emit(e: WireEvent) {
  const event = mockScopedTabId && !e.tabId ? { ...e, tabId: mockScopedTabId } : e;
  listeners.forEach((l) => l(event));
}

export function mockToolApprovalModeAfterModeChange(current: string | undefined, nextMode: Mode): ToolApprovalMode {
  if (modeHasAutoApproveTools(nextMode)) return "yolo";
  const currentMode = normalizeToolApprovalMode(current);
  return currentMode === "yolo" ? "ask" : currentMode;
}

async function withMockTabScope<T>(tabId: string, fn: () => Promise<T>): Promise<T> {
  const previous = mockScopedTabId;
  mockScopedTabId = tabId || previous;
  try {
    return await fn();
  } finally {
    mockScopedTabId = previous;
  }
}

// Updater progress has its own listener set so the browser dev mock can stream a
// fake download/install flow through onUpdaterProgress.
const updaterListeners = new Set<(p: UpdateProgress) => void>();

function emitUpdater(p: UpdateProgress) {
  updaterListeners.forEach((l) => l(p));
}

// Test seam for the browser-dev updater state machine. Production Wails builds
// receive the same payloads through runtime.EventsOn("updater:progress").
export function __emitMockUpdater(p: UpdateProgress): void {
  emitUpdater(p);
}

function delay(ms: number): Promise<void> {
  return new Promise((r) => setTimeout(r, ms));
}

function baseName(path: string): string {
  return path.replace(/[/\\]+$/, "").split(/[/\\]/).filter(Boolean).pop() ?? path;
}

function browserPlatformOverride(): "darwin" | "windows" | "linux" | "" {
  if (typeof window === "undefined" || window.runtime) return "";
  const value = new URLSearchParams(window.location.search).get("platform");
  return value === "darwin" || value === "windows" || value === "linux" ? value : "";
}

function browserMockDesktopLayoutStyle(): "classic" | "workbench" {
  if (typeof window === "undefined" || window.go?.main?.App) return "workbench";
  const value = new URLSearchParams(window.location.search).get("layout");
  // tl1450: creation retired — the legacy ?layout=creation preview param reads
  // as workbench, mirroring the Go normalize mapping.
  return value === "classic" ? "classic" : "workbench";
}

function browserPreviewBashSandboxMode(): "enforce" | "off" {
  return browserPlatformOverride() === "windows" ? "off" : "enforce";
}

// tl2085 bench hook (`?bench-tabs=1`, browser mock only): surfaces the todo
// sidebar experiment flag through the mock DesktopStartupSettings so DOM
// benches can render the 8-tab wrap strip (the experiment is off by default
// and the real flag is a boot snapshot from the kernel config). Guarded on
// `window.go` absence the same way browserMockDesktopLayoutStyle is — the
// packaged app never reads this param.
function browserBenchTodoSidebarTabs(): boolean {
  if (typeof window === "undefined" || window.go?.main?.App) return false;
  return new URLSearchParams(window.location.search).get("bench-tabs") === "1";
}

function browserPreviewEffectiveShell(prefer = "auto"): "bash" | "git-bash" | "powershell" | "pwsh" {
  const normalized = prefer.trim().toLowerCase();
  if (normalized === "powershell" || normalized === "pwsh") return normalized;
  return browserPlatformOverride() === "windows" ? "git-bash" : "bash";
}

function mockScenario(): "demo" | "fresh" | "running" | "guidance" | "recovery" | "sandbox_escape" | "notice" | "deepseek_upgrade" | "bench" {
  if (typeof window === "undefined") return "demo";
  const value = new URLSearchParams(window.location.search).get("mock")?.trim().toLowerCase();
  if (value === "fresh" || value === "empty" || value === "first-run") return "fresh";
  if (typeof import.meta.env !== "undefined" && import.meta.env.DEV && (value === "recovery" || value === "inbox-recovery")) return "recovery"; if (value === "guidance" || value === "guide" || value === "steer") return "guidance";
  if (value === "running" || value === "busy" || value === "streaming") return "running";
  if (value === "sandbox_escape" || value === "sandbox-escape" || value === "sandboxescape") return "sandbox_escape";
  if (value === "notice" || value === "notices" || value === "notice-preview") return "notice";
  if (value === "deepseek_upgrade" || value === "deepseek-upgrade") return "deepseek_upgrade";
  if (value === "bench" || value === "benchmark" || value === "perf") return "bench";
  return "demo";
}


const mockProviderPresetTemplates: MockProviderPresetTemplate[] = [
  mockBundlePreset(
    "opencode-go-recommended",
    "OpenCode Go (Recommended)",
    "One key, three safe routes: Chat, Anthropic Messages, and Responses. Defaults use a low-cost effort and a 32K output cap.",
    "OPENCODE_GO_API_KEY",
    [
      mockProviderTemplate({ name: "opencode-go", kind: "openai", baseUrl: "https://opencode.ai/zen/go/v1", models: mockOpenCodeGoModels, visionModels: ["kimi-k3"], default: "glm-5.3", apiKeyEnv: "OPENCODE_GO_API_KEY", contextWindow: 128000, modelOverrides: [{ model: "glm-5.3", reasoningProtocol: "openai", supportedEfforts: ["low", "high", "max"], defaultEffort: "low", maxOutputTokens: 32768 }, { model: "kimi-k3", reasoningProtocol: "openai", supportedEfforts: ["high", "max"], defaultEffort: "max", contextWindow: 1048576, maxOutputTokens: 32768 }] }),
      mockProviderTemplate({ name: "opencode-go-anthropic", kind: "anthropic", baseUrl: "https://opencode.ai/zen/go", models: ["qwen3.8-max", "qwen3.7-plus", "qwen3.7-max", "qwen3.6-plus", "minimax-m3", "minimax-m2.7", "minimax-m2.5"], visionModels: ["qwen3.8-max", "qwen3.7-plus", "qwen3.6-plus"], default: "qwen3.7-plus", apiKeyEnv: "OPENCODE_GO_API_KEY", thinking: "adaptive", contextWindow: 262144 }),
      mockProviderTemplate({ name: "opencode-go-responses", kind: "responses", baseUrl: "https://opencode.ai/zen/go/v1", models: ["grok-4.5", "gpt-5.6-luna", "muse-spark-1.2-contributor"], visionModels: ["grok-4.5", "gpt-5.6-luna", "muse-spark-1.2-contributor"], default: "grok-4.5", apiKeyEnv: "OPENCODE_GO_API_KEY", contextWindow: 500000, supportedEfforts: ["low", "medium", "high"], defaultEffort: "low" }),
    ],
    { recommended: true, billingMode: "subscription_equivalent", displayGroup: "opencode", displaySection: "go", displayTier: "primary", routeKind: "bundle", displayOrder: 0 },
  ),
  mockPreset("deepseek-responses", "DeepSeek Official Responses API", "Official stateless DeepSeek Responses API for Flash and Pro with server-side web search.", "DEEPSEEK_API_KEY", mockProviderTemplate({ name: "deepseek-responses", kind: "responses", baseUrl: "https://api.deepseek.com", models: ["deepseek-v4-flash", "deepseek-v4-pro"], default: "deepseek-v4-flash", apiKeyEnv: "DEEPSEEK_API_KEY", balanceUrl: "https://api.deepseek.com/user/balance", webSearch: true, serverWebSearchCapability: true, contextWindow: 1000000, modelOverrides: [{ model: "deepseek-v4-flash", reasoningProtocol: "", supportedEfforts: ["disabled", "low", "high", "max"], defaultEffort: "high" }, { model: "deepseek-v4-pro", reasoningProtocol: "", supportedEfforts: ["disabled", "high", "max"], defaultEffort: "high" }] })),
  mockPreset("longcat-openai", "LongCat OpenAI", "LongCat Platform OpenAI-compatible endpoint for LongCat-2.0.", "LONGCAT_API_KEY", mockProviderTemplate({ name: "longcat-openai", kind: "openai", baseUrl: "https://api.longcat.chat/openai/v1", modelsUrl: "https://api.longcat.chat/openai/v1/models", models: mockLongCatModels, default: "LongCat-2.0", apiKeyEnv: "LONGCAT_API_KEY", contextWindow: 131072, thinking: "enabled", supportedEfforts: ["enabled", "disabled"], defaultEffort: "enabled" })),
  mockPreset("longcat-anthropic", "LongCat Anthropic", "LongCat Platform Anthropic-compatible Messages endpoint for LongCat-2.0.", "LONGCAT_API_KEY", mockProviderTemplate({ name: "longcat-anthropic", kind: "anthropic", baseUrl: "https://api.longcat.chat/anthropic", modelsUrl: "https://api.longcat.chat/anthropic/v1/models", models: mockLongCatModels, default: "LongCat-2.0", apiKeyEnv: "LONGCAT_API_KEY", authHeader: true, contextWindow: 131072, thinking: "enabled", supportedEfforts: ["enabled", "disabled"], defaultEffort: "enabled" })),
  mockPreset("token-rhythm", "Token Rhythm", "Token Rhythm (基元律动) multi-model OpenAI-compatible gateway.", "TOKEN_RHYTHM_API_KEY", mockProviderTemplate({ name: "token-rhythm", kind: "openai", baseUrl: "https://tokenrhythm.studio/v1", modelsUrl: "https://tokenrhythm.studio/v1/models", models: mockTokenRhythmModels, visionModels: ["kimi-k2.5", "kimi-k2.6", "kimi-k2.7-code"], default: "deepseek-v4-flash", apiKeyEnv: "TOKEN_RHYTHM_API_KEY", contextWindow: 1000000, modelOverrides: mockTokenRhythmModelOverrides })),
  mockPreset("kimi-cn", "Kimi CN API", "Moonshot Kimi China OpenAI-compatible API.", "KIMI_API_KEY", mockProviderTemplate({ name: "kimi-cn", kind: "openai", baseUrl: "https://api.moonshot.cn/v1", models: mockKimiAPIModels, visionModels: mockKimiAPIModels, default: "kimi-k2.7-code", apiKeyEnv: "KIMI_API_KEY", balanceUrl: "https://api.moonshot.cn/v1/users/me/balance", contextWindow: 262144, reasoningProtocol: "none", modelOverrides: [{ model: "kimi-k3", reasoningProtocol: "openai", supportedEfforts: ["low", "high", "max"], defaultEffort: "max", contextWindow: 1048576 }] })),
  mockPreset("kimi-global", "Kimi Global API", "Moonshot Kimi international OpenAI-compatible API.", "MOONSHOT_API_KEY", mockProviderTemplate({ name: "kimi-global", kind: "openai", baseUrl: "https://api.moonshot.ai/v1", models: mockKimiAPIModels, visionModels: mockKimiAPIModels, default: "kimi-k2.7-code", apiKeyEnv: "MOONSHOT_API_KEY", balanceUrl: "https://api.moonshot.ai/v1/users/me/balance", contextWindow: 262144, reasoningProtocol: "none", modelOverrides: [{ model: "kimi-k3", reasoningProtocol: "openai", supportedEfforts: ["low", "high", "max"], defaultEffort: "max", contextWindow: 1048576 }] })),
  mockPreset("kimi-coding-plan", "Kimi Coding Plan", "Kimi Coding Plan via its dedicated Anthropic-compatible endpoint.", "KIMI_CODING_API_KEY", mockProviderTemplate({ name: "kimi-coding-plan", kind: "anthropic", baseUrl: "https://api.kimi.com/coding/", models: ["kimi-for-coding"], visionModels: ["kimi-for-coding"], default: "kimi-for-coding", apiKeyEnv: "KIMI_CODING_API_KEY", headers: { "User-Agent": "claude-code/0.1.0" }, thinking: "adaptive", contextWindow: 262144 })),
  mockPreset("mimo-api", "MiMo API", "Xiaomi MiMo direct API with text and vision-capable models.", "MIMO_API_KEY", mockProviderTemplate({ name: "mimo-api", kind: "openai", baseUrl: "https://api.xiaomimimo.com/v1", models: mockMiMoV25Models, visionModels: ["mimo-v2.5"], default: "mimo-v2.5-pro", apiKeyEnv: "MIMO_API_KEY", contextWindow: 1048576 })),
  mockPreset("mimo-anthropic", "MiMo Anthropic", "Xiaomi MiMo direct Anthropic-compatible endpoint.", "MIMO_API_KEY", mockProviderTemplate({ name: "mimo-anthropic", kind: "anthropic", baseUrl: "https://api.xiaomimimo.com/anthropic", models: mockMiMoV25Models, visionModels: ["mimo-v2.5"], default: "mimo-v2.5-pro", apiKeyEnv: "MIMO_API_KEY", thinking: "adaptive", contextWindow: 1048576 })),
  mockPreset("mimo-token-plan-cn", "MiMo Token Plan CN", "Xiaomi MiMo token-plan China endpoint.", "MIMO_TOKEN_PLAN_API_KEY", mockProviderTemplate({ name: "mimo-token-plan-cn", kind: "openai", baseUrl: "https://token-plan-cn.xiaomimimo.com/v1", models: mockMiMoV25Models, visionModels: ["mimo-v2.5"], default: "mimo-v2.5-pro", apiKeyEnv: "MIMO_TOKEN_PLAN_API_KEY", contextWindow: 1048576 })),
  mockPreset("mimo-token-plan-cn-anthropic", "MiMo Token Plan CN Anthropic", "Xiaomi MiMo token-plan China Anthropic-compatible endpoint.", "MIMO_TOKEN_PLAN_API_KEY", mockProviderTemplate({ name: "mimo-token-plan-cn-anthropic", kind: "anthropic", baseUrl: "https://token-plan-cn.xiaomimimo.com/anthropic", models: mockMiMoV25Models, visionModels: ["mimo-v2.5"], default: "mimo-v2.5-pro", apiKeyEnv: "MIMO_TOKEN_PLAN_API_KEY", thinking: "adaptive", contextWindow: 1048576 })),
  mockPreset("mimo-token-plan-sgp", "MiMo Token Plan SGP", "Xiaomi MiMo token-plan Singapore endpoint.", "MIMO_TOKEN_PLAN_API_KEY", mockProviderTemplate({ name: "mimo-token-plan-sgp", kind: "openai", baseUrl: "https://token-plan-sgp.xiaomimimo.com/v1", models: mockMiMoV25Models, visionModels: ["mimo-v2.5"], default: "mimo-v2.5-pro", apiKeyEnv: "MIMO_TOKEN_PLAN_API_KEY", contextWindow: 1048576 })),
  mockPreset("mimo-token-plan-sgp-anthropic", "MiMo Token Plan SGP Anthropic", "Xiaomi MiMo token-plan Singapore Anthropic-compatible endpoint.", "MIMO_TOKEN_PLAN_API_KEY", mockProviderTemplate({ name: "mimo-token-plan-sgp-anthropic", kind: "anthropic", baseUrl: "https://token-plan-sgp.xiaomimimo.com/anthropic", models: mockMiMoV25Models, visionModels: ["mimo-v2.5"], default: "mimo-v2.5-pro", apiKeyEnv: "MIMO_TOKEN_PLAN_API_KEY", thinking: "adaptive", contextWindow: 1048576 })),
  mockPreset("mimo-token-plan-ams", "MiMo Token Plan AMS", "Xiaomi MiMo token-plan Amsterdam endpoint.", "MIMO_TOKEN_PLAN_API_KEY", mockProviderTemplate({ name: "mimo-token-plan-ams", kind: "openai", baseUrl: "https://token-plan-ams.xiaomimimo.com/v1", models: mockMiMoV25Models, visionModels: ["mimo-v2.5"], default: "mimo-v2.5-pro", apiKeyEnv: "MIMO_TOKEN_PLAN_API_KEY", contextWindow: 1048576 })),
  mockPreset("mimo-token-plan-ams-anthropic", "MiMo Token Plan AMS Anthropic", "Xiaomi MiMo token-plan Amsterdam Anthropic-compatible endpoint.", "MIMO_TOKEN_PLAN_API_KEY", mockProviderTemplate({ name: "mimo-token-plan-ams-anthropic", kind: "anthropic", baseUrl: "https://token-plan-ams.xiaomimimo.com/anthropic", models: mockMiMoV25Models, visionModels: ["mimo-v2.5"], default: "mimo-v2.5-pro", apiKeyEnv: "MIMO_TOKEN_PLAN_API_KEY", thinking: "adaptive", contextWindow: 1048576 })),
  mockPreset("minimax-cn-api", "MiniMax CN API", "MiniMax China OpenAI-compatible M-series API endpoint.", "MINIMAX_API_KEY", mockProviderTemplate({ name: "minimax-cn-api", kind: "openai", baseUrl: "https://api.minimaxi.com/v1", models: mockMiniMaxModels, visionModels: ["MiniMax-M3"], default: "MiniMax-M3", apiKeyEnv: "MINIMAX_API_KEY", extraBody: { reasoning_split: true }, contextWindow: 1048576, thinking: "adaptive", supportedEfforts: ["disabled", "adaptive"], defaultEffort: "adaptive" })),
  mockPreset("minimax-global-api", "MiniMax Global API", "MiniMax international OpenAI-compatible M-series API endpoint.", "MINIMAX_API_KEY", mockProviderTemplate({ name: "minimax-global-api", kind: "openai", baseUrl: "https://api.minimax.io/v1", models: mockMiniMaxModels, visionModels: ["MiniMax-M3"], default: "MiniMax-M3", apiKeyEnv: "MINIMAX_API_KEY", extraBody: { reasoning_split: true }, contextWindow: 1048576, thinking: "adaptive", supportedEfforts: ["disabled", "adaptive"], defaultEffort: "adaptive" })),
  mockPreset("minimax-cn-anthropic", "MiniMax CN Anthropic", "MiniMax China Anthropic-compatible M-series endpoint.", "MINIMAX_PLAN_API_KEY", mockProviderTemplate({ name: "minimax-cn-anthropic", kind: "anthropic", baseUrl: "https://api.minimaxi.com/anthropic", models: mockMiniMaxModels, visionModels: ["MiniMax-M3"], default: "MiniMax-M3", apiKeyEnv: "MINIMAX_PLAN_API_KEY", authHeader: true, contextWindow: 1048576, thinking: "adaptive", supportedEfforts: ["disabled", "adaptive"], defaultEffort: "adaptive" })),
  mockPreset("minimax-global-anthropic", "MiniMax Global Anthropic", "MiniMax international Anthropic-compatible endpoint with Bearer auth.", "MINIMAX_API_KEY", mockProviderTemplate({ name: "minimax-global-anthropic", kind: "anthropic", baseUrl: "https://api.minimax.io/anthropic", models: mockMiniMaxModels, visionModels: ["MiniMax-M3"], default: "MiniMax-M3", apiKeyEnv: "MINIMAX_API_KEY", authHeader: true, contextWindow: 1048576, thinking: "adaptive", supportedEfforts: ["disabled", "adaptive"], defaultEffort: "adaptive" })),
  mockPreset("glm-cn", "GLM CN API", "Zhipu GLM China OpenAI-compatible API with thinking controls.", "GLM_API_KEY", mockProviderTemplate({ name: "glm-cn", kind: "openai", baseUrl: "https://open.bigmodel.cn/api/paas/v4", models: mockGLMAPIModels, visionModels: ["glm-5v-turbo"], default: "glm-5.2", apiKeyEnv: "GLM_API_KEY", contextWindow: 1000000, thinking: "enabled", supportedEfforts: ["auto", "disabled", "low", "medium", "high", "max"], defaultEffort: "auto" })),
  mockPreset("zai-global", "Z.AI Global API", "Z.AI international OpenAI-compatible GLM API.", "ZAI_API_KEY", mockProviderTemplate({ name: "zai-global", kind: "openai", baseUrl: "https://api.z.ai/api/paas/v4", models: mockGLMAPIModels, visionModels: ["glm-5v-turbo"], default: "glm-5.2", apiKeyEnv: "ZAI_API_KEY", contextWindow: 1000000, thinking: "enabled", supportedEfforts: ["auto", "disabled", "low", "medium", "high", "max"], defaultEffort: "auto" })),
  mockPreset("glm-coding-plan-cn", "GLM Coding Plan CN", "Zhipu GLM China coding-plan endpoint.", "GLM_PLAN_API_KEY", mockProviderTemplate({ name: "glm-coding-plan-cn", kind: "openai", baseUrl: "https://open.bigmodel.cn/api/coding/paas/v4", models: mockGLMCodingModels, default: "glm-5.2", apiKeyEnv: "GLM_PLAN_API_KEY", contextWindow: 1000000, thinking: "enabled", supportedEfforts: ["auto", "disabled", "low", "medium", "high", "max"], defaultEffort: "auto" })),
  mockPreset("glm-coding-plan-cn-anthropic", "GLM Coding Plan CN Anthropic", "Zhipu GLM China coding-plan Anthropic-compatible endpoint.", "GLM_PLAN_API_KEY", mockProviderTemplate({ name: "glm-coding-plan-cn-anthropic", kind: "anthropic", baseUrl: "https://open.bigmodel.cn/api/anthropic", models: mockGLMAnthropicModels, default: "glm-5.2", apiKeyEnv: "GLM_PLAN_API_KEY", authHeader: true, thinking: "adaptive", contextWindow: 1000000 })),
  mockPreset("zai-coding-plan-global", "Z.AI Coding Plan Global", "Z.AI international coding-plan endpoint.", "ZAI_CODING_API_KEY", mockProviderTemplate({ name: "zai-coding-plan-global", kind: "openai", baseUrl: "https://api.z.ai/api/coding/paas/v4", models: mockGLMCodingModels, default: "glm-5.2", apiKeyEnv: "ZAI_CODING_API_KEY", contextWindow: 1000000, thinking: "enabled", supportedEfforts: ["auto", "disabled", "low", "medium", "high", "max"], defaultEffort: "auto" })),
  mockPreset("zai-coding-plan-global-anthropic", "Z.AI Coding Plan Global Anthropic", "Z.AI international coding-plan Anthropic-compatible endpoint.", "ZAI_CODING_API_KEY", mockProviderTemplate({ name: "zai-coding-plan-global-anthropic", kind: "anthropic", baseUrl: "https://api.z.ai/api/anthropic", models: mockGLMAnthropicModels, default: "glm-5.2", apiKeyEnv: "ZAI_CODING_API_KEY", authHeader: true, thinking: "adaptive", contextWindow: 1000000 })),
  mockPreset("opencode-go", "OpenCode Go", "OpenCode Go relay with per-model capability overrides.", "OPENCODE_GO_API_KEY", mockProviderTemplate({ name: "opencode-go", kind: "openai", baseUrl: "https://opencode.ai/zen/go/v1", models: mockOpenCodeGoModels, visionModels: ["kimi-k3"], default: "glm-5.2", apiKeyEnv: "OPENCODE_GO_API_KEY", contextWindow: 128000, modelOverrides: [{ model: "glm-5.3", reasoningProtocol: "openai", supportedEfforts: ["low", "high", "max"], defaultEffort: "high" }, { model: "glm-5.2", reasoningProtocol: "openai", supportedEfforts: ["high", "max"], defaultEffort: "high" }, { model: "kimi-k3", reasoningProtocol: "openai", supportedEfforts: ["high", "max"], defaultEffort: "max", contextWindow: 1048576 }, { model: "hy3", reasoningProtocol: "openai", supportedEfforts: ["none", "low", "high"], defaultEffort: "high" }] }), { displayGroup: "opencode", displaySection: "go", displayTier: "compatibility", routeKind: "chat", displayOrder: 90 }),
  mockPreset("opencode-go-anthropic", "OpenCode Go Anthropic", "OpenCode Go subscription Anthropic-compatible route for Qwen and MiniMax.", "OPENCODE_GO_API_KEY", mockProviderTemplate({ name: "opencode-go-anthropic", kind: "anthropic", baseUrl: "https://opencode.ai/zen/go", models: ["qwen3.8-max", "qwen3.7-plus", "qwen3.7-max", "qwen3.6-plus", "minimax-m3", "minimax-m2.7", "minimax-m2.5"], visionModels: ["qwen3.8-max", "qwen3.7-plus", "qwen3.6-plus"], default: "qwen3.7-plus", apiKeyEnv: "OPENCODE_GO_API_KEY", thinking: "adaptive", contextWindow: 262144 }), { displayGroup: "opencode", displaySection: "go", displayTier: "advanced", routeKind: "anthropic", displayOrder: 20 }),
  mockPreset("opencode-go-responses", "OpenCode Go Responses", "OpenCode Go Responses API route for Grok 4.5, GPT 5.6 Luna, and Muse Spark.", "OPENCODE_GO_API_KEY", mockProviderTemplate({ name: "opencode-go-responses", kind: "responses", baseUrl: "https://opencode.ai/zen/go/v1", models: ["grok-4.5", "gpt-5.6-luna", "muse-spark-1.2-contributor"], visionModels: ["grok-4.5", "gpt-5.6-luna", "muse-spark-1.2-contributor"], default: "grok-4.5", apiKeyEnv: "OPENCODE_GO_API_KEY", contextWindow: 500000, supportedEfforts: ["low", "medium", "high"], defaultEffort: "high", modelOverrides: [{ model: "grok-4.5", reasoningProtocol: "", supportedEfforts: ["low", "medium", "high"], defaultEffort: "high", contextWindow: 500000 }, { model: "gpt-5.6-luna", reasoningProtocol: "", supportedEfforts: ["none", "low", "medium", "high", "xhigh", "max"], defaultEffort: "high", contextWindow: 1050000 }, { model: "muse-spark-1.2-contributor", reasoningProtocol: "", supportedEfforts: ["minimal", "low", "medium", "high", "xhigh"], defaultEffort: "high", contextWindow: 1048576 }] }), { displayGroup: "opencode", displaySection: "go", displayTier: "advanced", routeKind: "responses", displayOrder: 30 }),
  mockPreset("opencode-go-deepseek-anthropic", "OpenCode Go DeepSeek Anthropic", "OpenCode Go Anthropic Messages route for DeepSeek Flash with server-side web search.", "OPENCODE_GO_API_KEY", mockProviderTemplate({ name: "opencode-go-deepseek-anthropic", kind: "anthropic", baseUrl: "https://opencode.ai/zen/go", models: ["deepseek-v4-flash"], default: "deepseek-v4-flash", apiKeyEnv: "OPENCODE_GO_API_KEY", thinking: "adaptive", webSearch: true, serverWebSearchCapability: true, contextWindow: 262144, supportedEfforts: ["disabled", "high", "max"], defaultEffort: "high" }), { displayGroup: "opencode", displaySection: "go", displayTier: "advanced", routeKind: "search-anthropic", optional: true, displayOrder: 40 }),
  mockPreset("opencode-go-deepseek-responses", "OpenCode Go DeepSeek Responses", "OpenCode Go stateless Responses API route for DeepSeek Flash with server-side web search.", "OPENCODE_GO_API_KEY", mockProviderTemplate({ name: "opencode-go-deepseek-responses", kind: "responses", baseUrl: "https://opencode.ai/zen/go/v1", models: ["deepseek-v4-flash"], default: "deepseek-v4-flash", apiKeyEnv: "OPENCODE_GO_API_KEY", webSearch: true, serverWebSearchCapability: true, contextWindow: 1000000, supportedEfforts: ["disabled", "high", "max"], defaultEffort: "high" }), { displayGroup: "opencode", displaySection: "go", displayTier: "advanced", routeKind: "search-responses", optional: true, displayOrder: 50 }),
  mockPreset("opencode-zen-anthropic", "OpenCode Zen Anthropic", "OpenCode Zen Anthropic-compatible route for Claude and Qwen models.", "OPENCODE_API_KEY", mockProviderTemplate({ name: "opencode-zen-anthropic", kind: "anthropic", baseUrl: "https://opencode.ai/zen", models: ["claude-sonnet-4-6", "claude-opus-4-8", "claude-haiku-4-5", "qwen3.6-plus", "qwen3.5-plus", "qwen3.6-plus-free"], visionModels: ["claude-sonnet-4-6", "claude-opus-4-8", "claude-haiku-4-5"], default: "claude-sonnet-4-6", apiKeyEnv: "OPENCODE_API_KEY", contextWindow: 262144 }), { displayGroup: "opencode", displaySection: "zen", displayTier: "primary", routeKind: "zen-anthropic", displayOrder: 100 }),
  mockPreset("qwen-cn", "Qwen CN API", "Alibaba DashScope China standard OpenAI-compatible endpoint.", "QWEN_API_KEY", mockProviderTemplate({ name: "qwen-cn", kind: "openai", baseUrl: "https://dashscope.aliyuncs.com/compatible-mode/v1", models: mockQwenAPIModels, visionModels: ["qwen3.7-plus", "qwen3.6-plus", "qwen3.5-plus", "kimi-k2.5"], default: "qwen3.7-plus", apiKeyEnv: "QWEN_API_KEY" })),
  mockPreset("qwen-global", "Qwen Global API", "Alibaba DashScope international standard OpenAI-compatible endpoint.", "QWEN_API_KEY", mockProviderTemplate({ name: "qwen-global", kind: "openai", baseUrl: "https://dashscope-intl.aliyuncs.com/compatible-mode/v1", models: mockQwenAPIModels, visionModels: ["qwen3.7-plus", "qwen3.6-plus", "qwen3.5-plus", "kimi-k2.5"], default: "qwen3.7-plus", apiKeyEnv: "QWEN_API_KEY" })),
  mockPreset("qwen-coding-plan-cn", "Qwen Coding Plan CN", "Alibaba Cloud Qwen Coding Plan China endpoint.", "QWEN_CODING_API_KEY", mockProviderTemplate({ name: "qwen-coding-plan-cn", kind: "openai", baseUrl: "https://coding.dashscope.aliyuncs.com/v1", models: mockQwenPlanModels, visionModels: mockQwenPlanVisionModels, default: "qwen3.7-plus", apiKeyEnv: "QWEN_CODING_API_KEY" })),
  mockPreset("qwen-coding-plan-cn-anthropic", "Qwen Coding Plan CN Anthropic", "Alibaba Cloud Qwen Coding Plan China Anthropic-compatible endpoint.", "QWEN_CODING_API_KEY", mockProviderTemplate({ name: "qwen-coding-plan-cn-anthropic", kind: "anthropic", baseUrl: "https://coding.dashscope.aliyuncs.com/apps/anthropic", models: mockQwenPlanModels, visionModels: mockQwenPlanVisionModels, default: "qwen3.7-plus", apiKeyEnv: "QWEN_CODING_API_KEY", thinking: "adaptive" })),
  mockPreset("qwen-coding-plan-global", "Qwen Coding Plan Global", "Alibaba Cloud Qwen Coding Plan international endpoint.", "QWEN_CODING_API_KEY", mockProviderTemplate({ name: "qwen-coding-plan-global", kind: "openai", baseUrl: "https://coding-intl.dashscope.aliyuncs.com/v1", models: mockQwenPlanModels, visionModels: mockQwenPlanVisionModels, default: "qwen3.7-plus", apiKeyEnv: "QWEN_CODING_API_KEY" })),
  mockPreset("qwen-coding-plan-global-anthropic", "Qwen Coding Plan Global Anthropic", "Alibaba Cloud Qwen Coding Plan international Anthropic-compatible endpoint.", "QWEN_CODING_API_KEY", mockProviderTemplate({ name: "qwen-coding-plan-global-anthropic", kind: "anthropic", baseUrl: "https://coding-intl.dashscope.aliyuncs.com/apps/anthropic", models: mockQwenPlanModels, visionModels: mockQwenPlanVisionModels, default: "qwen3.7-plus", apiKeyEnv: "QWEN_CODING_API_KEY", thinking: "adaptive" })),
  mockPreset("stepfun", "StepFun", "StepFun coding-plan OpenAI-compatible endpoint.", "STEPFUN_API_KEY", mockProviderTemplate({ name: "stepfun", kind: "openai", baseUrl: "https://api.stepfun.com/step_plan/v1", models: mockStepFunModels, default: "step-3.7-flash", apiKeyEnv: "STEPFUN_API_KEY", supportedEfforts: ["low", "medium", "high"], defaultEffort: "medium" })),
  mockPreset("stepfun-anthropic", "StepFun Anthropic", "StepFun coding-plan Anthropic-compatible endpoint.", "STEPFUN_API_KEY", mockProviderTemplate({ name: "stepfun-anthropic", kind: "anthropic", baseUrl: "https://api.stepfun.com/step_plan", models: mockStepFunModels, default: "step-3.7-flash", apiKeyEnv: "STEPFUN_API_KEY", thinking: "adaptive", supportedEfforts: ["low", "medium", "high"], defaultEffort: "medium" })),
  mockPreset("stepfun-responses", "StepFun Responses API", "StepFun Responses API endpoint with reasoning effort and tool calls (step-3.7-flash).", "STEPFUN_API_KEY", mockProviderTemplate({ name: "stepfun-responses", kind: "responses", baseUrl: "https://api.stepfun.com/v1", models: ["step-3.7-flash"], default: "step-3.7-flash", apiKeyEnv: "STEPFUN_API_KEY", supportedEfforts: ["low", "medium", "high"], defaultEffort: "medium" })),
  mockPreset("stepfun-api", "StepFun API Pay-as-you-go", "StepFun pay-as-you-go OpenAI-compatible API with vision on step-3.7-flash.", "STEPFUN_API_KEY", mockProviderTemplate({ name: "stepfun-api", kind: "openai", baseUrl: "https://api.stepfun.com/v1", models: mockStepFunModels, visionModels: ["step-3.7-flash"], default: "step-3.7-flash", apiKeyEnv: "STEPFUN_API_KEY", supportedEfforts: ["low", "medium", "high"], defaultEffort: "medium" })),
  mockPreset("stepfun-api-anthropic", "StepFun API Anthropic Pay-as-you-go", "StepFun pay-as-you-go Anthropic-compatible Messages API with automatic prefix caching.", "STEPFUN_API_KEY", mockProviderTemplate({ name: "stepfun-api-anthropic", kind: "anthropic", baseUrl: "https://api.stepfun.com", models: mockStepFunModels, default: "step-3.7-flash", apiKeyEnv: "STEPFUN_API_KEY", thinking: "adaptive", supportedEfforts: ["low", "medium", "high"], defaultEffort: "medium" })),
  mockPreset("novita", "NovitaAI", "NovitaAI OpenAI-compatible multi-model gateway.", "NOVITA_API_KEY", mockProviderTemplate({ name: "novita", kind: "openai", baseUrl: "https://api.novita.ai/openai/v1", models: mockNovitaModels, default: "zai-org/glm-5.2", apiKeyEnv: "NOVITA_API_KEY" })),
  mockPreset("gmi", "GMI Cloud", "GMI Cloud direct multi-model OpenAI-compatible gateway.", "GMI_API_KEY", mockProviderTemplate({ name: "gmi", kind: "openai", baseUrl: "https://api.gmi-serving.com/v1", models: mockGMIModels, default: "zai-org/GLM-5.2-FP8", apiKeyEnv: "GMI_API_KEY", headers: { "User-Agent": "Reasonix" } })),
  mockPreset("vercel-ai-gateway", "Vercel AI Gateway", "Vercel AI Gateway via Anthropic-compatible Messages API.", "AI_GATEWAY_API_KEY", mockProviderTemplate({ name: "vercel-ai-gateway", kind: "anthropic", baseUrl: "https://ai-gateway.vercel.sh", models: mockVercelModels, visionModels: ["anthropic/claude-sonnet-4.6", "anthropic/claude-opus-4.8", "openai/gpt-5.4", "openai/gpt-5.4-pro", "moonshotai/kimi-k2.7-code"], default: "anthropic/claude-sonnet-4.6", apiKeyEnv: "AI_GATEWAY_API_KEY", authHeader: true, contextWindow: 1000000 })),
  mockPreset("huggingface", "HuggingFace Router", "HuggingFace Inference Router OpenAI-compatible endpoint.", "HF_TOKEN", mockProviderTemplate({ name: "huggingface", kind: "openai", baseUrl: "https://router.huggingface.co/v1", models: ["zai-org/GLM-5.2", "deepseek-ai/DeepSeek-V3.2", "Qwen/Qwen3.5-72B-Instruct"], default: "zai-org/GLM-5.2", apiKeyEnv: "HF_TOKEN" })),
  mockPreset("nvidia", "NVIDIA NIM", "NVIDIA NIM OpenAI-compatible accelerated inference endpoint.", "NVIDIA_API_KEY", mockProviderTemplate({ name: "nvidia", kind: "openai", baseUrl: "https://integrate.api.nvidia.com/v1", models: ["nvidia/nemotron-3-nano-30b-a3b", "nvidia/nemotron-3-super-120b-a12b", "nvidia/nemotron-3-ultra-550b-a55b", "deepseek-ai/deepseek-v4-pro", "qwen/qwen3.5-397b-a17b"], default: "nvidia/nemotron-3-nano-30b-a3b", apiKeyEnv: "NVIDIA_API_KEY" })),
  mockPreset("kilocode", "KiloCode", "Kilo Code gateway OpenAI-compatible endpoint.", "KILOCODE_API_KEY", mockProviderTemplate({ name: "kilocode", kind: "openai", baseUrl: "https://api.kilo.ai/api/gateway", models: ["kilo/auto"], default: "kilo/auto", apiKeyEnv: "KILOCODE_API_KEY" })),
  createMockModelScopePreset(mockProviderTemplate, mockPreset),
  mockPreset("ollama-cloud", "Ollama Cloud", "Hosted Ollama Cloud OpenAI-compatible endpoint with max reasoning effort.", "OLLAMA_API_KEY", mockProviderTemplate({ name: "ollama-cloud", kind: "openai", baseUrl: "https://ollama.com/v1", models: mockOllamaCloudModels, default: "glm-5.2", apiKeyEnv: "OLLAMA_API_KEY" })),
  mockPreset("scnet", "SCNet", "SCNet (National Supercomputing Internet) OpenAI-compatible token-plan API.", "SCNET_API_KEY", mockProviderTemplate({ name: "scnet", kind: "openai", baseUrl: "https://api.scnet.cn/api/llm/v1", modelsUrl: "https://api.scnet.cn/api/llm/v1/models", models: ["GLM-5.2", "GLM-5", "GLM-5.1", "Kimi-K3", "Kimi-K2.7-Code", "Kimi-K2.6", "Kimi-K2.5", "DeepSeek-V4-Flash", "DeepSeek-V3.2", "MiniMax-M3", "MiniMax-M2.7", "MiniMax-M2.5", "MiMo-V2.5-Pro"], visionModels: ["Kimi-K2.6", "Kimi-K2.5"], default: "MiniMax-M2.5", apiKeyEnv: "SCNET_API_KEY", modelOverrides: [{ model: "DeepSeek-V4-Flash", reasoningProtocol: "openai", supportedEfforts: ["high", "max"], defaultEffort: "high" }] })),
  mockPreset("scnet-anthropic", "SCNet Anthropic", "SCNet (National Supercomputing Internet) Anthropic-compatible token-plan endpoint with Bearer auth.", "SCNET_API_KEY", mockProviderTemplate({ name: "scnet-anthropic", kind: "anthropic", baseUrl: "https://api.scnet.cn/api/llm/anthropic", models: ["GLM-5.2", "GLM-5", "GLM-5.1", "Kimi-K3", "Kimi-K2.7-Code", "Kimi-K2.6", "Kimi-K2.5", "DeepSeek-V4-Flash", "DeepSeek-V3.2", "MiniMax-M3", "MiniMax-M2.7", "MiniMax-M2.5", "MiMo-V2.5-Pro"], visionModels: ["Kimi-K2.6", "Kimi-K2.5"], default: "MiniMax-M2.5", apiKeyEnv: "SCNET_API_KEY", authHeader: true })),
];

let mockCatalogLoad: Promise<void> | undefined;
let mockCatalogs: Record<string, NonNullable<ProviderPresetView["catalog"]>> = {};
function loadMockProviderCatalog(): Promise<void> {
  return mockCatalogLoad ??= import("./providerCatalog.generated.json").then(({default: data}) => {
    mockCatalogs = data.catalogs;
    for (const template of data.templates) {
      if (!mockProviderPresetTemplates.some(p => p.id === template.id)) {
        mockProviderPresetTemplates.push(mockPreset(template.id, template.label, template.description, template.keyEnv, mockProviderTemplate(template.provider)));
      }
    }
  });
}

function mockProviderPresetViews(): ProviderPresetView[] {
  return [...mockProviderPresetTemplates].sort((a, b) => mockProviderPresetDisplayRank(a.id) - mockProviderPresetDisplayRank(b.id)).map((template) => ({
    catalog: mockCatalogs[template.id],
    id: template.id,
    label: template.label,
    description: template.description,
    keyEnv: template.keyEnv,
    recommended: Boolean(template.recommended),
    billingMode: template.billingMode,
    displayGroup: template.displayGroup,
    displaySection: template.displaySection,
    displayTier: template.displayTier,
    routeKind: template.routeKind,
    optional: Boolean(template.optional),
    displayOrder: template.displayOrder,
    providerNames: [...(template.providers ?? [template.provider]).map((provider) => provider.name)],
    models: [...(template.providers ?? [template.provider]).flatMap((provider) => provider.models)],
    added: false,
    status: "available",
    statusProviderNames: [],
    keySet: false,
    requiresKey: true,
    configured: false,
  }));
}

function mockProviderPresetDisplayRank(id: string): number {
  if (id === "opencode-go-recommended") return -3;
  if (id === "deepseek-responses") return -2;
  if (id === "glm-cn" || id === "zai-global" || id.startsWith("glm-coding-plan-") || id.startsWith("zai-coding-plan-")) return 0;
  if (id.startsWith("longcat-")) return 1;
  if (id === "token-rhythm") return 1;
  if (id.startsWith("kimi-")) return 2;
  if (id.startsWith("minimax-")) return 3;
  return 4;
}

function cloneMockProviderTemplates(id: string, key: string): ProviderView[] | undefined {
  const template = mockProviderPresetTemplates.find((candidate) => candidate.id === id);
  if (!template) return undefined;
  return (template.providers ?? [template.provider]).map((provider) => ({
    ...JSON.parse(JSON.stringify(provider)) as ProviderView,
    keySet: Boolean(key.trim()),
  }));
}

const mockPreviewImageDataURL =
  "data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='160' height='120' viewBox='0 0 160 120'%3E%3Cdefs%3E%3ClinearGradient id='g' x1='0' y1='0' x2='1' y2='1'%3E%3Cstop offset='0' stop-color='%23f97316'/%3E%3Cstop offset='1' stop-color='%232563eb'/%3E%3C/linearGradient%3E%3C/defs%3E%3Crect width='160' height='120' rx='14' fill='url(%23g)'/%3E%3Ccircle cx='44' cy='38' r='16' fill='%23fff7ed' opacity='.9'/%3E%3Cpath d='M18 96 62 58l24 22 18-16 38 32z' fill='%23ffffff' opacity='.9'/%3E%3C/svg%3E";

function mockExternalOpenerIconDataURL(color: string, label: string): string {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" rx="14" fill="${color}"/><text x="32" y="40" text-anchor="middle" font-family="system-ui" font-size="25" font-weight="700" fill="white">${label}</text></svg>`;
  return `data:image/svg+xml,${encodeURIComponent(svg)}`;
}
function makeMockApp(): AppBindings {
  const scenario = mockScenario();
  // 938：浏览器 dev mock 的会话职责存档（Get/SetSessionPurpose 往返用）。
  const mockSessionPurposes = new Map<string, string>();
  // Both bridge families publish into the same catalog, as ListTabs does in
  // the desktop backend. A remote event is not a second source of tab state.
  const remoteProjects = createMockRemoteProjects({
    get: id => { const tab = mockTabs.find(item => item.id === id); return tab && { ...tab }; },
    publish: tab => {
      const existing = mockTabs.some(item => item.id === tab.id);
      mockTabs = mockTabs.map(item => item.id === tab.id ? { ...tab } : tab.active ? { ...item, active: false } : item);
      if (!existing) mockTabs.push({ ...tab });
    },
    remove: id => {
      if (!mockTabs.some(tab => tab.id === id)) return;
      if (mockTabs.length === 1) throw new Error("cannot close the last tab");
      const index = mockTabs.findIndex(tab => tab.id === id), active = mockTabs[index].active;
      mockTabs = mockTabs.filter(tab => tab.id !== id);
      if (active) setMockActiveTab(mockTabs[Math.min(index, mockTabs.length - 1)].id);
    },
  });
  const freshMock = scenario === "fresh";
  const guidanceMock = scenario === "guidance", recoveryMock = typeof import.meta.env !== "undefined" && import.meta.env.DEV && scenario === "recovery";
  const runningMock = scenario === "running" || guidanceMock;
  const sandboxEscapeMock = scenario === "sandbox_escape";
  const noticePreviewMock = scenario === "notice";
  const deepSeekUpgradeMock = scenario === "deepseek_upgrade";
  const benchMock = scenario === "bench";
  // tl1332 bench stale mode (`?mock=bench&staleMeta=1`): every meta read
  // advances the mock ledger fingerprint — the bench stand-in for the
  // multi-writer sessions whose fingerprints always move (保存/fork/inbox 轮
  // 背后持续写). Switch-backs then take the resident-stale branch, and on the
  // 3.2k-message tools session the degraded tail-first + background-fill
  // shape runs under the bench long-task collector (tl1083 §6.4 evidence).
  const benchStaleMeta = benchMock
    && typeof window !== "undefined"
    && new URLSearchParams(window.location.search).get("staleMeta") === "1";
  let benchMetaRevision = 0;
  const mockAttachmentDataURLs = new Map<string, string>();
  let cancelled = false;
  let pendingAskPreview = false, pendingApprovalPreview = false;
  // Mirrors the last emitted approval preview so mode switches can mirror the
  // backend drain contract: only non-fresh tools auto-allow; plan/sandbox
  // escape prompts stay pending and visible.
  let pendingApprovalPreviewPrompt: { id: string; tool: string } | undefined;
  const globalWorkspaceRoot = "~/Library/Application Support/reasonix/global-workspace";
  let cwd = freshMock ? globalWorkspaceRoot : "~/projects/joyquant-db"; // mutable so PickWorkspace is visible in dev
  let workspaces = freshMock ? [] : ["~/projects/joyquant-db", "~/projects/joyquant-sys", "~/projects/reasonix", "~/projects/blade"];
  let mockEffort = "auto";
  let mockDesktopZoomFactor = 1.0;
  let mockActiveThemeId = "";
  let mockBaseStyle = "graphite";
  // tl1359：初值必须与 settings.desktopTheme（下方 "auto"）一致——旧值 "dark"
  // 让 GetThemeExperience 在未写盘前返回 dark，与 Settings/DesktopStartupSettings
  // 的 auto 分歧，浏览器 mock 下启动即被 applyExperienceToDOM 钉成深色。
  let mockThemeMode: "auto" | "light" | "dark" = "auto";
  let mockHeartbeatRevision = 0;
  let mockHeartbeatTasks: unknown[] = [];
  // Vite rewrites these literal asset URLs in both dev and production builds.
  // Keeping them on the browser mock makes local visual acceptance match the
  // Wails bridge, whose ListThemePacks response carries the same two URLs.
  const mockOfficialThemeAssets = {
    "official-rose-dawn": {
      previewUrl: new URL("../../../themes/official/official-rose-dawn/preview.webp", import.meta.url).href,
      backgroundUrl: new URL("../../../themes/official/official-rose-dawn/background.webp", import.meta.url).href,
    },
    "official-fortune-forge": {
      previewUrl: new URL("../../../themes/official/official-fortune-forge/preview.webp", import.meta.url).href,
      backgroundUrl: new URL("../../../themes/official/official-fortune-forge/background.webp", import.meta.url).href,
    },
    "official-crimson-horizon": {
      previewUrl: new URL("../../../themes/official/official-crimson-horizon/preview.webp", import.meta.url).href,
      backgroundUrl: new URL("../../../themes/official/official-crimson-horizon/background.webp", import.meta.url).href,
    },
    "official-sage-breeze": {
      previewUrl: new URL("../../../themes/official/official-sage-breeze/preview.webp", import.meta.url).href,
      backgroundUrl: new URL("../../../themes/official/official-sage-breeze/background.webp", import.meta.url).href,
    },
    "official-spark-notebook": {
      previewUrl: new URL("../../../themes/official/official-spark-notebook/preview.webp", import.meta.url).href,
      backgroundUrl: new URL("../../../themes/official/official-spark-notebook/background.webp", import.meta.url).href,
    },
    "official-violet-starlight": {
      previewUrl: new URL("../../../themes/official/official-violet-starlight/preview.webp", import.meta.url).href,
      backgroundUrl: new URL("../../../themes/official/official-violet-starlight/background.webp", import.meta.url).href,
    },
    "official-cyan-stage": {
      previewUrl: new URL("../../../themes/official/official-cyan-stage/preview.webp", import.meta.url).href,
      backgroundUrl: new URL("../../../themes/official/official-cyan-stage/background.webp", import.meta.url).href,
    },
    "official-noir-gold": {
      previewUrl: new URL("../../../themes/official/official-noir-gold/preview.webp", import.meta.url).href,
      backgroundUrl: new URL("../../../themes/official/official-noir-gold/background.webp", import.meta.url).href,
    },
  } as const;
  registerTrustedThemeBackgroundURLs(Object.values(mockOfficialThemeAssets).map((asset) => asset.backgroundUrl));
  let mockThemePacks: import("./themePack").ThemePackView[] = [
    { id: "graphite", name: "Graphite", author: "Reasonix", baseStyle: "graphite", builtin: true, kind: "base", active: false, hasBackground: false, tokens: {}, recipes: { density: "comfortable", corners: "soft" } },
    { id: "aurora", name: "Aurora", author: "Reasonix", baseStyle: "aurora", builtin: true, kind: "base", active: false, hasBackground: false, tokens: {}, recipes: { density: "comfortable", corners: "soft" } },
    { id: "slate", name: "Slate", author: "Reasonix", baseStyle: "slate", builtin: true, kind: "base", active: false, hasBackground: false, tokens: {}, recipes: { density: "comfortable", corners: "soft" } },
    { id: "carbon", name: "Carbon", author: "Reasonix", baseStyle: "carbon", builtin: true, kind: "base", active: false, hasBackground: false, tokens: {}, recipes: { density: "comfortable", corners: "soft" } },
    { id: "nocturne", name: "Nocturne", author: "Reasonix", baseStyle: "nocturne", builtin: true, kind: "base", active: false, hasBackground: false, tokens: {}, recipes: { density: "comfortable", corners: "soft" } },
    { id: "amber", name: "Amber", author: "Reasonix", baseStyle: "amber", builtin: true, kind: "base", active: false, hasBackground: false, tokens: {}, recipes: { density: "comfortable", corners: "soft" } },
    { ...mockOfficialThemeAssets["official-rose-dawn"], id: "official-rose-dawn", name: "Rose Dawn", author: "Reasonix Contributors", license: "MIT", baseStyle: "graphite", builtin: true, kind: "official", active: false, hasBackground: true, nameKey: "settings.themes.official.official-rose-dawn.name", descriptionKey: "settings.themes.official.official-rose-dawn.description", tokens: { light: { bg: "#FFF7F8", fg: "#3A252C", accent: "#B43F65" }, dark: { bg: "#1E1419", fg: "#FFF3F6", accent: "#E26D91" } }, recipes: { density: "comfortable", corners: "round" }, background: { focusX: 0.72, focusY: 0.43, safeArea: "left", homeOpacity: 1, taskOpacity: 0.2, overlayStrength: 0.68, paneOpacity: 0.50 } },
    { ...mockOfficialThemeAssets["official-fortune-forge"], id: "official-fortune-forge", name: "Fortune Forge", author: "Reasonix Contributors", license: "MIT", baseStyle: "amber", builtin: true, kind: "official", active: false, hasBackground: true, nameKey: "settings.themes.official.official-fortune-forge.name", descriptionKey: "settings.themes.official.official-fortune-forge.description", tokens: { light: { bg: "#FFF8E8", fg: "#382116", accent: "#A92D22" }, dark: { bg: "#1D140D", fg: "#FFF2D1", accent: "#E8AD38" } }, recipes: { density: "comfortable", corners: "soft" }, background: { focusX: 0.74, focusY: 0.44, safeArea: "left", homeOpacity: 1, taskOpacity: 0.2, overlayStrength: 0.7, paneOpacity: 0.50 } },
    { ...mockOfficialThemeAssets["official-crimson-horizon"], id: "official-crimson-horizon", name: "Crimson Horizon", author: "Reasonix Contributors", license: "MIT", baseStyle: "graphite", builtin: true, kind: "official", active: false, hasBackground: true, nameKey: "settings.themes.official.official-crimson-horizon.name", descriptionKey: "settings.themes.official.official-crimson-horizon.description", tokens: { light: { bg: "#FFF8F7", fg: "#301D1D", accent: "#B92B38" }, dark: { bg: "#190D11", fg: "#FFF1F2", accent: "#FF6772" } }, recipes: { density: "comfortable", corners: "soft" }, background: { focusX: 0.75, focusY: 0.45, safeArea: "left", homeOpacity: 0.98, taskOpacity: 0.22, overlayStrength: 0.66, paneOpacity: 0.50 } },
    { ...mockOfficialThemeAssets["official-sage-breeze"], id: "official-sage-breeze", name: "Sage Breeze", author: "Reasonix Contributors", license: "MIT", baseStyle: "slate", builtin: true, kind: "official", active: false, hasBackground: true, nameKey: "settings.themes.official.official-sage-breeze.name", descriptionKey: "settings.themes.official.official-sage-breeze.description", tokens: { light: { bg: "#F7F7EF", fg: "#26332D", accent: "#47735F" }, dark: { bg: "#101814", fg: "#EEF6F0", accent: "#84CBA7" } }, recipes: { density: "comfortable", corners: "soft" }, background: { focusX: 0.73, focusY: 0.44, safeArea: "left", homeOpacity: 1, taskOpacity: 0.2, overlayStrength: 0.68, paneOpacity: 0.50 } },
    { ...mockOfficialThemeAssets["official-spark-notebook"], id: "official-spark-notebook", name: "Spark Notebook", author: "Reasonix Contributors", license: "MIT", baseStyle: "aurora", builtin: true, kind: "official", active: false, hasBackground: true, nameKey: "settings.themes.official.official-spark-notebook.name", descriptionKey: "settings.themes.official.official-spark-notebook.description", tokens: { light: { bg: "#FFF9ED", fg: "#2B2F35", accent: "#007B78" }, dark: { bg: "#14171A", fg: "#F8F5E9", accent: "#42D1C6" } }, recipes: { density: "comfortable", corners: "round" }, background: { focusX: 0.74, focusY: 0.46, safeArea: "left", homeOpacity: 0.98, taskOpacity: 0.2, overlayStrength: 0.68, paneOpacity: 0.50 } },
    { ...mockOfficialThemeAssets["official-violet-starlight"], id: "official-violet-starlight", name: "Violet Starlight", author: "Reasonix Contributors", license: "MIT", baseStyle: "nocturne", builtin: true, kind: "official", active: false, hasBackground: true, nameKey: "settings.themes.official.official-violet-starlight.name", descriptionKey: "settings.themes.official.official-violet-starlight.description", tokens: { light: { bg: "#F7F4FF", fg: "#251F3C", accent: "#6242C7" }, dark: { bg: "#0C1022", fg: "#F4F2FF", accent: "#9B86FF" } }, recipes: { density: "comfortable", corners: "round" }, background: { focusX: 0.73, focusY: 0.44, safeArea: "left", homeOpacity: 0.96, taskOpacity: 0.18, overlayStrength: 0.72, paneOpacity: 0.50 } },
    { ...mockOfficialThemeAssets["official-cyan-stage"], id: "official-cyan-stage", name: "Cyan Stage", author: "Reasonix Contributors", license: "MIT", baseStyle: "carbon", builtin: true, kind: "official", active: false, hasBackground: true, nameKey: "settings.themes.official.official-cyan-stage.name", descriptionKey: "settings.themes.official.official-cyan-stage.description", tokens: { light: { bg: "#F1FCFD", fg: "#173238", accent: "#007C92" }, dark: { bg: "#07181D", fg: "#E9FCFF", accent: "#37D7E4" } }, recipes: { density: "comfortable", corners: "round" }, background: { focusX: 0.74, focusY: 0.45, safeArea: "left", homeOpacity: 0.96, taskOpacity: 0.18, overlayStrength: 0.72, paneOpacity: 0.50 } },
    { ...mockOfficialThemeAssets["official-noir-gold"], id: "official-noir-gold", name: "Noir Gold", author: "Reasonix Contributors", license: "MIT", baseStyle: "carbon", builtin: true, kind: "official", active: false, hasBackground: true, nameKey: "settings.themes.official.official-noir-gold.name", descriptionKey: "settings.themes.official.official-noir-gold.description", tokens: { light: { bg: "#FCF8EE", fg: "#2A241B", accent: "#7A5A16" }, dark: { bg: "#0D0B09", fg: "#F8F1DF", accent: "#D9B45B" } }, recipes: { density: "comfortable", corners: "soft" }, background: { focusX: 0.73, focusY: 0.43, safeArea: "left", homeOpacity: 0.94, taskOpacity: 0.18, overlayStrength: 0.74, paneOpacity: 0.50 } },
    // Media presets (token-only editorial group) mirror desktop/themes/media.
    { id: "media-broadsheet-rose", name: "Financial Times", author: "yinji", license: "MIT", baseStyle: "graphite", builtin: true, kind: "media", active: false, hasBackground: false, nameKey: "settings.themes.media.media-broadsheet-rose.name", descriptionKey: "settings.themes.media.media-broadsheet-rose.description", tokens: { light: { bg: "#FFF1E5", bgSoft: "#F8E7D7", bgElev: "#FFF8F0", panel: "#FFF8F0", sidebar: "#F7E5D4", chat: "#FFFBF6", workspace: "#FFF8F0", workspaceFiles: "#FAEDE0", border: "#E0C7B2", borderSoft: "#F1DDCB", fg: "#33302E", fgDim: "#665C55", fgFaint: "#877A72", accent: "#990F3D", accentFg: "#FFF1E5", ok: "#256B45", warn: "#96650B", err: "#C0301F" }, dark: { bg: "#1B1614", bgSoft: "#241D1A", bgElev: "#2C2420", panel: "#261F1B", sidebar: "#211A17", chat: "#1E1917", workspace: "#2C2420", workspaceFiles: "#241D1A", border: "#46362F", borderSoft: "#332722", fg: "#F3E9DF", fgDim: "#C6B7AA", fgFaint: "#97887C", accent: "#C9355C", accentFg: "#FFF1E5", ok: "#4FBF86", warn: "#E0A24A", err: "#E86A5A" } }, recipes: { density: "comfortable", corners: "square" } },
    // tl1362 media presets mirror desktop/themes/media/<id>/theme.json field-for-field.
    { id: "media-no44-cream", name: "Cream", author: "yinji", license: "MIT", baseStyle: "graphite", builtin: true, kind: "media", active: false, hasBackground: false, nameKey: "settings.themes.media.media-no44-cream.name", descriptionKey: "settings.themes.media.media-no44-cream.description", tokens: { light: { bg: "#FFF5F0", bgSoft: "#F8E7D6", bgElev: "#FFF9F4", panel: "#FFF9F4", sidebar: "#F9EDE3", chat: "#FFFBF7", workspace: "#FFF9F4", workspaceFiles: "#FAEFE7", border: "#EAD3C2", borderSoft: "#F4E3D6", fg: "#7A5A45", fgDim: "#9A7A64", fgFaint: "#B79C88", accent: "#A96426", accentFg: "#FFF8F0", ok: "#4E7D45", warn: "#A87E22", err: "#C25A42" }, dark: { bg: "#241B15", bgSoft: "#332A21", bgElev: "#3A2F26", panel: "#362B22", sidebar: "#282019", chat: "#261E17", workspace: "#3A2F26", workspaceFiles: "#2E241C", border: "#4C3B2F", borderSoft: "#3A2D24", fg: "#F1E3D5", fgDim: "#C3AA96", fgFaint: "#97816E", accent: "#D08B52", accentFg: "#241B15", ok: "#A0BF6E", warn: "#DCAF55", err: "#E08A72" } }, recipes: { density: "comfortable", corners: "soft" } },
    { id: "media-no48-economist", name: "The Economist", author: "yinji", license: "MIT", baseStyle: "graphite", builtin: true, kind: "media", active: false, hasBackground: false, nameKey: "settings.themes.media.media-no48-economist.name", descriptionKey: "settings.themes.media.media-no48-economist.description", tokens: { light: { bg: "#FFFFFF", bgSoft: "#F6F5F2", bgElev: "#FFFFFF", panel: "#FAF9F7", sidebar: "#F2F0EC", chat: "#FFFFFF", workspace: "#FAF9F7", workspaceFiles: "#F5F3F0", border: "#D6D2CA", borderSoft: "#E7E4DE", fg: "#2B2B29", fgDim: "#55534F", fgFaint: "#7D7B76", accent: "#E3120B", accentFg: "#FFFFFF", ok: "#1E6B3C", warn: "#8F6B12", err: "#AF1A0E" }, dark: { bg: "#211A18", bgSoft: "#2A2220", bgElev: "#342B28", panel: "#2E2623", sidebar: "#261F1D", chat: "#241D1B", workspace: "#342B28", workspaceFiles: "#2A2220", border: "#4E403B", borderSoft: "#3A2F2B", fg: "#EDE9E6", fgDim: "#B4ACA5", fgFaint: "#897F78", accent: "#FF5566", accentFg: "#2B1013", ok: "#74BE8F", warn: "#E0B34C", err: "#FF8A80" } }, recipes: { density: "comfortable", corners: "square" } },
    { id: "media-no46-ikea", name: "IKEA", author: "yinji", license: "MIT", baseStyle: "graphite", builtin: true, kind: "media", active: false, hasBackground: false, nameKey: "settings.themes.media.media-no46-ikea.name", descriptionKey: "settings.themes.media.media-no46-ikea.description", tokens: { light: { bg: "#FFFFFF", bgSoft: "#F5F4F0", bgElev: "#FFFFFF", panel: "#FAF9F5", sidebar: "#FCEDA8", chat: "#FDFDFB", workspace: "#FAF9F5", workspaceFiles: "#F4F3EE", border: "#D4D2CB", borderSoft: "#E5E3DD", fg: "#333333", fgDim: "#666666", fgFaint: "#8D8D8D", accent: "#0058A3", accentFg: "#FFFFFF", ok: "#2E7D4F", warn: "#8A6900", err: "#C43A2C" }, dark: { bg: "#16202B", bgSoft: "#1D2833", bgElev: "#25313E", panel: "#212D3A", sidebar: "#131C25", chat: "#18222C", workspace: "#25313E", workspaceFiles: "#1D2833", border: "#3B4957", borderSoft: "#2B3743", fg: "#E8E6E3", fgDim: "#A2AEB9", fgFaint: "#77828C", accent: "#5BA3D9", accentFg: "#0F2231", ok: "#74BE8F", warn: "#D9A400", err: "#E8796E" } }, recipes: { density: "comfortable", corners: "square" } },
    { id: "media-no36-forest", name: "Forest Journal", author: "yinji", license: "MIT", baseStyle: "graphite", builtin: true, kind: "media", active: false, hasBackground: false, nameKey: "settings.themes.media.media-no36-forest.name", descriptionKey: "settings.themes.media.media-no36-forest.description", tokens: { light: { bg: "#F5F1E6", bgSoft: "#ECEAD8", bgElev: "#FAF8F0", panel: "#F7F5EB", sidebar: "#E6EAD6", chat: "#F9F6EC", workspace: "#F7F5EB", workspaceFiles: "#EFEDE0", border: "#D2D2BC", borderSoft: "#E2E2CF", fg: "#4A3A2C", fgDim: "#7A6A5B", fgFaint: "#9C8D7E", accent: "#3D6B3C", accentFg: "#F5F1E6", ok: "#4E7B50", warn: "#977B2E", err: "#A8543C" }, dark: { bg: "#1C231B", bgSoft: "#242C22", bgElev: "#2D362B", panel: "#283126", sidebar: "#20281F", chat: "#1E261D", workspace: "#2D362B", workspaceFiles: "#242C22", border: "#45503E", borderSoft: "#333D2E", fg: "#EDE7DA", fgDim: "#A8A191", fgFaint: "#7E786C", accent: "#90B48B", accentFg: "#1C231B", ok: "#9DC497", warn: "#D3B96B", err: "#DE8D77" } }, recipes: { density: "comfortable", corners: "soft" } },
  ];
  const day = 86_400_000;
  const t0 = Date.now();
  // Mutable so MCP add/remove/retry are observable in browser dev.
  let capServers: ServerView[] = [
    {
      name: "project-knowledge",
      transport: "http",
      status: "connected",
      configured: true,
      autoStart: true,
      tier: "background",
      source: "project",
      configSource: "reasonix.toml",
      url: "https://mcp.example.test/project",
      tools: 3,
      prompts: 0,
      resources: 1,
      toolList: [
        { name: "search_knowledge", description: "Search the project knowledge base.", readOnlyHint: true },
        { name: "get_document", description: "Read a knowledge-base document.", readOnlyHint: true },
        { name: "list_topics", description: "List available knowledge topics.", readOnlyHint: true },
      ],
    },
    {
      name: "github",
      transport: "stdio",
      status: "connected",
      configured: true,
      autoStart: true,
      tier: "background",
      command: "npx",
      args: ["-y", "@modelcontextprotocol/server-github"],
      tools: 4,
      prompts: 2,
      resources: 0,
      toolList: [
        { name: "issue_read", description: "Read GitHub issue details and comments.", readOnlyHint: true },
        { name: "pull_request_read", description: "Read pull request metadata, files, and review threads.", readOnlyHint: true },
        { name: "search_issues", description: "Search issues and pull requests.", readOnlyHint: true },
        { name: "issue_write", description: "Create or update GitHub issues." },
      ],
    },
    {
      name: "linear",
      transport: "http",
      status: "initializing",
      configured: true,
      autoStart: true,
      tier: "background",
      url: "https://mcp.linear.app/mcp",
      authStatus: "possible",
      authUrl: "https://mcp.linear.app/mcp",
      tools: 8,
      prompts: 0,
      resources: 0,
      toolList: [
        { name: "list_issues", description: "List and filter Linear issues." },
        { name: "get_issue", description: "Fetch a Linear issue by id or key." },
        { name: "create_issue", description: "Create a Linear issue." },
        { name: "update_issue", description: "Update status, assignee, priority, or labels." },
        { name: "list_projects", description: "List Linear projects." },
        { name: "get_project", description: "Fetch project details." },
        { name: "list_teams", description: "List Linear teams." },
        { name: "search", description: "Search Linear workspace objects." },
      ],
    },
    { name: "figma", transport: "http", status: "failed", configured: true, autoStart: true, tier: "background", url: "https://mcp.figma.com/mcp", authStatus: "required", authUrl: "https://mcp.figma.com/mcp", tools: 0, prompts: 0, resources: 0, error: "connect: 401 unauthorized" },
  ];
  const capSkills: SkillView[] = [
    {
      name: "explore", description: "Investigate the codebase in an isolated subagent", scope: "builtin", runAs: "subagent", enabled: true,
      allowedTools: ["read_file", "ls", "glob", "grep", "code_index"], invocation: "/explore", invocationMode: "auto",
      configuredModel: "deepseek/deepseek-v4-pro", configuredEffort: "high",
    },
    { name: "research", description: "Combine web_fetch + code reading in an isolated subagent", scope: "builtin", runAs: "subagent", enabled: true, allowedTools: ["read_file", "ls", "glob", "grep", "code_index", "web_fetch"], invocation: "/research", invocationMode: "auto" },
    { name: "review", description: "Review the staged diff", scope: "project", sourceDir: "~/projects/reasonix/.reasonix/skills", runAs: "inline", enabled: false, invocation: "/review" },
    { name: "init", description: "Scaffold a REASONIX.md for this repo", scope: "builtin", runAs: "inline", enabled: true, invocation: "/init" },
    {
      name: "my-formatter", description: "Formats code the way I like it", scope: "global", sourceDir: "~/.reasonix/skills", runAs: "subagent", enabled: true,
      model: "deepseek-pro", effort: "high", allowedTools: ["read_file", "edit_file"], color: "amber", invocation: "/my-formatter", invocationMode: "manual",
      body: "You are a code formatting assistant. Reformat the given file to match project style without changing behavior.",
    },
  ];
  let capSkillRoots: SkillRootView[] = [
    { dir: "~/projects/reasonix/.reasonix/skills", scope: "project", priority: 1, status: "missing", enabled: true, configured: false, removable: true, skills: 0 },
    {
      dir: "~/my-skills",
      scope: "custom",
      priority: 5,
      status: "ok",
      enabled: true,
      configured: true,
      removable: true,
      skills: 1,
      skillItems: [{ name: "review", description: "Review the staged diff", scope: "custom", runAs: "inline" }],
    },
    {
      dir: "~/.reasonix/skills",
      scope: "global",
      priority: 6,
      status: "ok",
      enabled: true,
      configured: false,
      removable: true,
      skills: 2,
      skillItems: [
        { name: "explore", description: "Investigate the codebase in an isolated subagent", scope: "global", runAs: "subagent" },
        { name: "init", description: "Scaffold a REASONIX.md for this repo", scope: "global", runAs: "inline" },
      ],
    },
  ];
  let capPlugins: PluginView[] = [];
  const mockSwitchWorkspace = async (path: string) => {
    cwd = path || "~";
    workspaces = [cwd, ...workspaces.filter((p) => p !== cwd)].slice(0, 12);
    if (!mockProjectTree.some((node) => node.kind === "project" && node.root === cwd)) {
      mockProjectTree.unshift({
        key: `project_${cwd}`,
        kind: "project",
        label: baseName(cwd),
        root: cwd,
        children: [],
      });
    }
    return cwd;
  };
  // Mutable so delete/rename are observable in browser dev.
  const sessions: SessionMeta[] = [
    { path: "/mock/sessions/a.jsonl", preview: "fix the login bug in auth.go", turns: 12, createdAt: t0 - 2 * day, lastActivityAt: t0 - 3_600_000, modTime: t0 - 3_600_000, current: true, open: true },
    { path: "/mock/sessions/b-recovery-0123456789abcdef.jsonl", preview: "refactor the payment module", turns: 5, createdAt: t0 - 3 * day, lastActivityAt: t0 - 6 * 3_600_000, modTime: t0 - 6 * 3_600_000, current: false, open: true, recovered: true, recoveryCopy: true },
    { path: "/mock/sessions/c.jsonl", preview: "write the README and badges", turns: 8, createdAt: t0 - 4 * day, lastActivityAt: t0 - day - 3_600_000, modTime: t0 - day - 3_600_000, current: false, open: false },
    { path: "/mock/sessions/d.jsonl", preview: "explain the plugin host design", turns: 3, createdAt: t0 - 5 * day, lastActivityAt: t0 - 4 * day, modTime: t0 - 4 * day, current: false, open: false },
  ];
  const trashedSessions: SessionMeta[] = [
    {
      path: "/mock/sessions/.trash/trash-dev-standard.jsonl",
      title: t("mock.trashDevStandardTitle"),
      preview: t("mock.trashDevStandardPreview"),
      turns: 4,
      createdAt: t0 - 8 * day,
      lastActivityAt: t0 - 7 * day,
      modTime: t0 - 7 * day,
      deletedAt: t0 - 20 * 60_000,
      current: false,
      open: false,
      scope: "project",
      workspaceRoot: "~/projects/joyquant-db",
      topicId: "topic_dev_standard",
      topicTitle: t("mock.trashDevStandardTitle"),
    },
    {
      path: "/mock/sessions/.trash/trash-p3a-review.jsonl",
      title: t("mock.trashP3aTitle"),
      preview: t("mock.trashP3aPreview"),
      turns: 7,
      createdAt: t0 - 6 * day,
      lastActivityAt: t0 - 5 * day,
      modTime: t0 - 5 * day,
      deletedAt: t0 - 2 * 3_600_000,
      current: false,
      open: false,
      scope: "project",
      workspaceRoot: "~/projects/joyquant-sys",
      topicId: "topic_p3a_pd",
      topicTitle: t("mock.trashP3aTitle"),
    },
    {
      path: "/mock/sessions/.trash/trash-global-product.jsonl",
      title: t("mock.trashGlobalProductTitle"),
      preview: t("mock.trashGlobalProductPreview"),
      turns: 2,
      createdAt: t0 - 4 * day,
      lastActivityAt: t0 - 3 * day,
      modTime: t0 - 3 * day,
      deletedAt: t0 - day,
      current: false,
      open: false,
      scope: "global",
      topicId: "topic_product",
      topicTitle: t("mock.trashGlobalProductTitle"),
      recovered: true,
      recoveryCopy: true,
    },
  ];
  if (freshMock) {
    sessions.splice(0);
    trashedSessions.splice(0);
  }
  // Mutable settings so the Settings panel's edits are observable in browser dev.
  const settings: SettingsView = {
    modelSettingsFingerprint: "mock-model-settings-0",
    defaultModel: "deepseek",
    defaultEffortLevels: ["auto", "disabled", "low", "high", "max"],
    defaultEffortAliasFold: false,
    plannerModel: "",
    guardianModel: "",
    // tl1741：autopilot 偏好随撤开关退役（fixture 不再携带）。
    autopilotMaxRuntime: "",
    autopilotApprovalGrace: "",
    experimentalAutopilotAskTimeout: false,
    autopilotAskWaitSeconds: 15,
    experimentalAutopilotAskAutoContinue: false,
    // 任务 1084：高风险操作授权清单 + ask 轮次上限（默认全不勾/默认 3）。
    authorizeOutboundSend: false,
    authorizeDataMigrationDelete: false,
    authorizeDestructiveChange: false,
    authorizeNewTechRoute: false,
    authorizePaidQuotaAlloc: false,
    experimentalAskRoundLimit: false,
    askRoundLimit: 3,
    visionModel: "",
    webSearchModel: "auto",
    webSearchModels: ["deepseek/deepseek-v4-flash", "deepseek/deepseek-v4-pro"],
    webSearchModelStatus: "ready",
    subagentModel: "",
    subagentEffort: "",
    // 任务 1151：mock 域取默认连接的声明词表（dev 兜底；真实后端按能力映射过滤）。
    subagentEffortLevels: ["auto", "disabled", "low", "high", "max"],
    subagentEffortAliasFold: false,
    subagentEffortApplies: true,
    autoPlan: "off",
    providers: [
      { name: "deepseek", builtIn: true, added: deepSeekUpgradeMock, kind: "openai", baseUrl: "https://api.deepseek.com", modelsUrl: "", models: ["deepseek-v4-flash"], visionModels: [], visionModelsConfigured: false, default: "deepseek-v4-flash", apiKeyEnv: "DEEPSEEK_API_KEY", headers: deepSeekUpgradeMock ? { "X-Route": "official-custom" } : undefined, keySet: true, balanceUrl: "https://api.deepseek.com/user/balance", contextWindow: 1_000_000, reasoningProtocol: "", thinking: "enabled", webSearch: true, serverWebSearchCapability: true, supportedEfforts: ["disabled", "low", "high", "max"], defaultEffort: "high", recommendedUpgradeAvailable: false },
    ],
    officialProviders: [
      { name: "deepseek", builtIn: true, added: false, kind: "openai", baseUrl: "https://api.deepseek.com", modelsUrl: "", models: ["deepseek-v4-flash", "deepseek-v4-pro"], visionModels: [], visionModelsConfigured: false, default: "deepseek-v4-flash", apiKeyEnv: "DEEPSEEK_API_KEY", keySet: true, balanceUrl: "https://api.deepseek.com/user/balance", contextWindow: 1_000_000, reasoningProtocol: "", thinking: "enabled", webSearch: true, serverWebSearchCapability: true, supportedEfforts: ["disabled", "low", "high", "max"], defaultEffort: "high" },
    ],
    providerPresets: mockProviderPresetViews(),
    permissions: { mode: "ask", allow: ["ls", "read_file"], ask: [], deny: ["Bash(rm:*)"] },
    sandbox: { bash: browserPreviewBashSandboxMode(), network: true, workspaceRoot: "", allowWrite: [], effectiveWorkspaceRoot: cwd, effectiveWriteRoots: [cwd], shell: "auto", effectiveShell: browserPreviewEffectiveShell("auto"), resolvedShell: browserPreviewEffectiveShell("auto"), shellReloadRequired: false, ...browserPreviewShellSupport(browserPlatformOverride()) },
    network: {
      proxyMode: "auto",
      proxyUrl: "",
      noProxy: "",
      proxy: { type: "socks5", server: "127.0.0.1", port: 7890, username: "", password: "" },
    },
    agent: { temperature: 0.2, maxSteps: 0, plannerMaxSteps: 0, maxSubagentDepth: 2, maxSubagentConcurrency: 6, maxParallelWriters: 3, systemPrompt: "You are Reasonix, a coding agent.", reasoningLanguage: "auto", compactRatio: 0.8 },
    bot: {
      enabled: !freshMock,
      model: "",
      toolApprovalMode: "ask",
      maxSteps: 0,
      debounceMs: 1500,
      queueMode: "steer",
      queueCap: 20,
      queueDrop: "summarize",
      ignoreSelfMessages: true,
      selfUserIds: {
        qq: [],
        feishu: [],
        weixin: [],
        dingtalk: [],
      },
      control: {
        enabled: false,
        addr: "127.0.0.1:37913",
        tokenEnv: "REASONIX_BOT_CONTROL_TOKEN",
      },
      pairing: {
        enabled: true,
        requestTtlMinutes: 60,
        maxPendingPerPlatform: 3,
      },
      routes: [],
      allowlist: {
        enabled: true,
        allowAll: false,
        qqUsers: [],
        feishuUsers: freshMock ? [] : ["ou_mock_user_001"],
        weixinUsers: freshMock ? [] : ["wxid_mock_user_001"],
        qqApprovers: [],
        feishuApprovers: [],
        weixinApprovers: [],
        qqAdmins: [],
        feishuAdmins: [],
        weixinAdmins: [],
        qqGroups: [],
        feishuGroups: [],
        weixinGroups: [],
        dingtalkUsers: [],
        dingtalkApprovers: [],
        dingtalkAdmins: [],
        dingtalkGroups: [],
      },
      qq: { enabled: false, appId: "", appSecretEnv: "QQ_BOT_APP_SECRET", secretSet: false, sandbox: false, model: "", toolApprovalMode: "ask", workspaceRoot: "", access: { enabled: true, allowAll: false, pairingEnabled: true, users: [], groups: [], approvers: [], admins: [] } },
      feishu: {
        enabled: false,
        domain: "feishu",
        appId: "",
        appSecretEnv: "FEISHU_BOT_APP_SECRET",
        secretSet: false,
        verificationToken: "",
        mode: "webhook",
        webhookPort: 8080,
        requireMention: true,
      },
      weixin: {
        enabled: false,
        accountId: "default",
        tokenEnv: "WEIXIN_BOT_TOKEN",
        tokenSet: false,
        apiBase: "https://ilinkai.weixin.qq.com",
      },
      dingtalk: {
        enabled: false,
        clientId: "",
        clientSecretEnv: "DINGTALK_CLIENT_SECRET",
        secretSet: false,
        botName: "",
        requireMention: true,
        model: "",
        toolApprovalMode: "",
        workspaceRoot: "",
        access: { enabled: true, allowAll: false, pairingEnabled: true, users: [], groups: [], approvers: [], admins: [] },
      },
      connections: freshMock ? [] : [
        {
          id: "mock-lark-kun",
          provider: "feishu",
          domain: "lark",
          label: "kun",
          enabled: true,
          status: "connected",
	          model: "",
	          toolApprovalMode: "",
	          workspaceRoot: "",
	          access: { enabled: true, allowAll: false, pairingEnabled: true, users: ["ou_mock_user_001"], groups: [], approvers: [], admins: [] },
	          credential: {
            appId: "cli_mock_lark",
            appSecretEnv: "FEISHU_BOT_APP_SECRET",
            accountId: "",
            tokenEnv: "",
            secretSet: true,
          },
          sessionMappings: [
            {
              remoteId: "ou_mock_user_001",
              sessionId: "topic:topic_product",
              sessionSource: "",
              chatType: "",
              userId: "",
              threadId: "",
              scope: "global",
              workspaceRoot: "",
              updatedAt: new Date(Date.now() - 4 * 60_000).toISOString(),
            },
          ],
          lastError: "",
          createdAt: new Date(Date.now() - 86_400_000).toISOString(),
          updatedAt: new Date(Date.now() - 4 * 60_000).toISOString(),
        },
        {
          id: "mock-weixin-kun",
          provider: "weixin",
          domain: "weixin",
          label: "kun",
          enabled: true,
          status: "connected",
	          model: "",
	          toolApprovalMode: "",
	          workspaceRoot: "",
	          access: { enabled: true, allowAll: false, pairingEnabled: true, users: ["wxid_mock_user_001"], groups: [], approvers: [], admins: [] },
	          credential: {
            appId: "",
            appSecretEnv: "",
            accountId: "default",
            tokenEnv: "WEIXIN_BOT_TOKEN",
            secretSet: true,
          },
          sessionMappings: [
            {
              remoteId: "wxid_mock_user_001",
              sessionId: "topic:topic_ai",
              sessionSource: "",
              chatType: "",
              userId: "",
              threadId: "",
              scope: "global",
              workspaceRoot: "",
              updatedAt: new Date(Date.now() - 12 * 60_000).toISOString(),
            },
          ],
          lastError: "",
          createdAt: new Date(Date.now() - 86_400_000).toISOString(),
          updatedAt: new Date(Date.now() - 12 * 60_000).toISOString(),
        },
      ],
    },
    desktopLanguage: "",
    desktopCurrency: "",
    desktopLayoutStyle: browserMockDesktopLayoutStyle(),
    desktopTheme: "auto",
    desktopThemeStyle: "graphite",
    desktopTerminalTheme: "auto",
    conversationWidth: "standard",
    closeBehavior: "background",
    displayMode: "standard", sessionExperience: "standard", reasoningDisplayMode: "auto", reasoningDisplayModeExplicit: false,
    statusBarStyle: "icon",
    statusBarItems: [...DEFAULT_STATUS_BAR_ITEMS],
    quickCommands: [],
    defaultToolApprovalMode: "auto",
    checkUpdates: true,
    beaconTelemetry: true,
    updateChannel: "stable",
    configPath: "~/.reasonix/config.toml",
    shadowedByPath: "~/projects/reasonix/reasonix.toml",
    providerKinds: ["openai", "anthropic", "responses"],
    autoApproveTools: false,
    bypass: false,
  };
  const hookEvents = ["PreToolUse", "PostToolUse", "UserPromptSubmit", "Stop", "PostLLMCall", "SessionStart", "SessionEnd", "SubagentStop", "Notification", "PreCompact"];
  const hookSettings: Record<string, HooksSettingsView> = {
    global: {
      scope: "global",
      path: "~/.reasonix/settings.json",
      projectRoot: "",
      trusted: true,
      events: hookEvents,
      hooks: [
        { event: "Stop", command: "echo turn done", description: "Notify after each turn" },
      ],
    },
    project: {
      scope: "project",
      path: "./.reasonix/settings.json",
      projectRoot: "/mock/project",
      trusted: false,
      events: hookEvents,
      hooks: [],
    },
  };
  settings.providers = settings.providers.map((provider) =>
    provider.apiKeyEnv === "DEEPSEEK_API_KEY" ? { ...provider, keySet: !freshMock } : provider,
  );
  if (freshMock) {
    settings.configPath = "~/.reasonix/config.toml";
    settings.shadowedByPath = "";
  }
  const mockNow = Date.now();
  const mockProjectTree: ProjectNode[] = freshMock ? [] : benchMock ? [
    {
      key: "project_~/projects/reasonix",
      kind: "project",
      label: "reasonix",
      root: "~/projects/reasonix",
      projectColor: "purple",
      children: [
        { key: "topic_bench_markdown", kind: "topic", label: "● bench:markdown-46t", root: "~/projects/reasonix", topicId: "topic_bench_markdown", projectColor: "purple", turns: 46, lastActivityAt: mockNow - 60_000, open: true },
        { key: "topic_bench_tools", kind: "topic", label: "● bench:tools-38t", root: "~/projects/reasonix", topicId: "topic_bench_tools", projectColor: "blue", turns: 38, lastActivityAt: mockNow - 120_000, open: true },
        { key: "topic_bench_small", kind: "topic", label: "bench:small-6t", root: "~/projects/reasonix", topicId: "topic_bench_small", projectColor: "green", turns: 6, lastActivityAt: mockNow - 180_000 },
        { key: "topic_bench_giant_turn", kind: "topic", label: "bench:giant-turn", root: "~/projects/reasonix", topicId: "topic_bench_giant_turn", projectColor: "amber", turns: 1, lastActivityAt: mockNow - 240_000 },
        { key: "topic_bench_windowed", kind: "topic", label: "bench:windowed-1000t", root: "~/projects/reasonix", topicId: "topic_bench_windowed", projectColor: "blue", turns: 1000, lastActivityAt: mockNow - 270_000 },
        { key: "topic_bench_reported_long_turn", kind: "topic", label: "bench:reported-long-turn", root: "~/projects/reasonix", topicId: "topic_bench_reported_long_turn", projectColor: "amber", turns: 1, lastActivityAt: mockNow - 300_000 },
        { key: "topic_bench_geometry_contract", kind: "topic", label: "bench:geometry-blocks", root: "~/projects/reasonix", topicId: "topic_bench_geometry_contract", projectColor: "amber", turns: 1, lastActivityAt: mockNow - 330_000 },
        { key: "topic_bench_storm", kind: "topic", label: "bench:storm-40t", root: "~/projects/reasonix", topicId: "topic_bench_storm", projectColor: "red", turns: 40, lastActivityAt: mockNow - 360_000 },
        { key: "topic_bench_selection_table", kind: "topic", label: "bench:selection-table", root: "~/projects/reasonix", topicId: "topic_bench_selection_table" },
      ],
    },
  ] : [
    {
      key: "project_~/projects/joyquant-db",
      kind: "project",
      label: t("mock.projectJoyquantDb"),
      root: "~/projects/joyquant-db",
      projectColor: "blue",
      children: [
        { key: "topic_dev_standard", kind: "topic", label: `● ${t("mock.topicDevStandard")}`, root: "~/projects/joyquant-db", topicId: "topic_dev_standard", projectColor: "blue", turns: 18, createdAt: mockNow - 3 * 24 * 60 * 60_000, lastActivityAt: mockNow - 8 * 60_000, open: true, running: runningMock },
        { key: "topic_db_maint", kind: "topic", label: t("mock.topicDbMaint"), root: "~/projects/joyquant-db", topicId: "topic_db_maint", projectColor: "blue", turns: 7, createdAt: mockNow - 2 * 24 * 60 * 60_000, lastActivityAt: mockNow - 2 * 60 * 60_000 },
        { key: "topic_env", kind: "topic", label: t("mock.topicEnv"), root: "~/projects/joyquant-db", topicId: "topic_env", projectColor: "blue", turns: 3, createdAt: mockNow - 24 * 60 * 60_000, lastActivityAt: mockNow - 26 * 60 * 60_000 },
      ],
    },
    {
      key: "project_~/projects/joyquant-sys",
      kind: "project",
      label: t("mock.projectJoyquantSys"),
      root: "~/projects/joyquant-sys",
      projectColor: "purple",
      children: [
        { key: "topic_p3b_pd", kind: "topic", label: `● ${t("mock.topicP3b")}`, root: "~/projects/joyquant-sys", topicId: "topic_p3b_pd", projectColor: "purple", turns: 11, lastActivityAt: mockNow - 3 * 24 * 60 * 60_000, status: runningMock ? "streaming" : undefined },
        { key: "topic_p3a_pd", kind: "topic", label: t("mock.topicP3a"), root: "~/projects/joyquant-sys", topicId: "topic_p3a_pd", projectColor: "purple", turns: 9, lastActivityAt: mockNow - 4 * 24 * 60 * 60_000, status: runningMock ? "thinking" : undefined },
        { key: "topic_hotfix", kind: "topic", label: t("mock.topicHotfix"), root: "~/projects/joyquant-sys", topicId: "topic_hotfix", projectColor: "purple", turns: 4, lastActivityAt: mockNow - 5 * 24 * 60 * 60_000, status: runningMock ? "thinking" : undefined },
        { key: "topic_sys_coord", kind: "topic", label: t("mock.topicSysCoord"), root: "~/projects/joyquant-sys", topicId: "topic_sys_coord", projectColor: "purple", turns: 14, lastActivityAt: mockNow - 6 * 24 * 60 * 60_000, status: runningMock ? "waiting_confirmation" : undefined },
        { key: "topic_sys_standard", kind: "topic", label: t("mock.topicSysStandard"), root: "~/projects/joyquant-sys", topicId: "topic_sys_standard", projectColor: "purple", turns: 6, lastActivityAt: mockNow - 7 * 24 * 60 * 60_000, status: "paused" },
        { key: "topic_sys_exception", kind: "topic", label: t("mock.topicSysException"), root: "~/projects/joyquant-sys", topicId: "topic_sys_exception", projectColor: "purple", turns: 2, lastActivityAt: mockNow - 8 * 24 * 60 * 60_000, status: "error" },
      ],
    },
    {
      key: "global_folder",
      kind: "global_folder",
      label: "Global",
      root: globalWorkspaceRoot,
      children: [
        { key: "global_topic_product", kind: "global_topic", label: t("mock.topicProduct"), topicId: "topic_product", turns: 5, lastActivityAt: mockNow - 8 * 24 * 60 * 60_000 },
        { key: "global_topic_ai", kind: "global_topic", label: t("mock.topicAi"), topicId: "topic_ai", turns: 8, lastActivityAt: mockNow - 10 * 24 * 60 * 60_000 },
        { key: "global_topic_lab", kind: "global_topic", label: t("mock.topicLab"), topicId: "topic_lab", turns: 2, lastActivityAt: mockNow - 12 * 24 * 60 * 60_000 },
      ],
    },
  ];
  const ensureMockGlobalFolder = (): ProjectNode => {
    let node = mockProjectTree.find((item) => item.kind === "global_folder");
    if (!node) {
      node = {
        key: "global_folder",
        kind: "global_folder",
        label: "Global",
        root: globalWorkspaceRoot,
        children: [],
      };
      mockProjectTree.push(node);
    }
    return node;
  };
  const mockProjectTreeForDisplay = () => {
    const pinnedProjects = mockProjectTree.filter((node) => node.kind === "project" && node.pinned);
    if (pinnedProjects.length === 0) return mockProjectTree;
    const rest = mockProjectTree.filter((node) => !(node.kind === "project" && node.pinned));
    return [...pinnedProjects, ...rest];
  };
  const cloneProjectTree = () => {
    if (mockProjectTree.length === 0) ensureMockGlobalFolder();
    return remoteProjects.appendToTree(JSON.parse(JSON.stringify(mockProjectTreeForDisplay())) as ProjectNode[]);
  };
  const projectChildren = (node: ProjectNode): ProjectNode[] => Array.isArray(node.children) ? node.children : [];
  const findMockTopic = (topicId: string): ProjectNode | null => {
    for (const parent of mockProjectTree) {
      const found = projectChildren(parent).find((child) => child.topicId === topicId);
      if (found) return found;
    }
    return null;
  };
  const setMockTopicPinned = (topicId: string, pinned: boolean) => {
    for (const parent of mockProjectTree) {
      const children = projectChildren(parent);
      const index = children.findIndex((child) => child.topicId === topicId);
      if (index < 0) continue;
      const topic = { ...children[index], pinned: pinned || undefined };
      if (!pinned) {
        parent.children = children.map((child, i) => (i === index ? topic : child));
        return;
      }
      const remaining = children.filter((_, i) => i !== index);
      parent.children = [topic, ...remaining];
      return;
    }
  };
  const setMockProjectPinned = (workspaceRoot: string, pinned: boolean) => {
    const index = mockProjectTree.findIndex((node) => node.kind === "project" && node.root === workspaceRoot);
    if (index < 0) return;
    mockProjectTree[index] = { ...mockProjectTree[index], pinned: pinned || undefined };
  };
  const deleteMockTopic = (topicId: string) => {
    for (const parent of mockProjectTree) {
      parent.children = projectChildren(parent).filter((child) => child.topicId !== topicId);
    }
  };
  const topicLabel = (topicId: string, fallback: string) => (findMockTopic(topicId)?.label || fallback).replace(/^●\s*/, "");
  const mockTopicStatus = (topicId: string) => findMockTopic(topicId)?.status ?? "";
  const mockTopicIsRunning = (topicId: string) => {
    const status = mockTopicStatus(topicId);
    return status === "streaming" || status === "thinking" || status === "waiting_confirmation";
  };
  const mockTopicIsBlank = (topicId: string) => {
    const topic = findMockTopic(topicId);
    return Boolean(topic && topic.label === t("mock.newSession") && !topic.turns && !topic.lastActivityAt && !topic.status);
  };
  const mockTopicRunsInScenario = (topicId: string) => runningMock && mockTopicIsRunning(topicId);
  const mockLongTranscriptHistory = (): HistoryMessage[] => {
    const out: HistoryMessage[] = [];
    for (let i = 1; i <= 18; i++) {
      out.push({
        role: "user",
        content: `第 ${i} 轮：检查聊天滚动定位，切换会话后应该自动停在最新消息底部。`,
        createdAt: t0 - (19 - i) * 15 * 60_000,
      });
      if (i === 4) {
        out.push({ role: "phase", content: "复现切换会话后的滚动位置" });
      }
      if (i === 8) {
        const toolID = "mock-scroll-layout-check";
        out.push({
          role: "assistant",
          content: "我会先读取滚动容器尺寸，再确认是否存在动态高度变化导致的底部偏移。",
          reasoning: "旧实现只重置 stick 标志，没有主动等待布局稳定；AskCard、Approval、Todo 这类卡片可能在下一帧改变高度。",
          toolCalls: [{ id: toolID, name: "bash", arguments: JSON.stringify({ command: "npm run check:css && pnpm typecheck" }) }],
        });
        out.push({
          role: "tool",
          toolCallId: toolID,
          toolName: "bash",
          content: "CSS syntax check passed\nz-index token check passed\ntsc --noEmit passed\n",
        });
        continue;
      }
      if (i === 13) {
        out.push({ role: "notice", level: "info", content: "模拟提示：用户向上查看历史后，右下角应出现跳到底部按钮。" });
      }
      out.push({
        role: "assistant",
        content: [
          `第 ${i} 轮结果：当前滚动契约会在切换会话或 reveal 信号到达后执行强制贴底。`,
          "它会先立即设置 scrollTop 到 scrollHeight，再连续几个 animation frame 复查，避免动态内容把底部再次推走。",
          "如果用户主动向上滚动，普通 streaming 不会强行拉回；只有点击跳到底部按钮或显式切换会话才会重新贴底。",
        ].join("\n\n"),
      });
    }
    out.push({
      role: "compaction",
      content: "",
      trigger: "manual",
      messages: 36,
      summary: "Mock 长会话用于验证桌面端 Transcript 自动贴底、多帧布局修正和跳到底部按钮。",
      archive: "mock-scroll-preview",
    });
    out.push({
      role: "assistant",
      content: "最终状态：这条消息应该位于真实底部。向上滚动后，右下角会显示跳到底部按钮；点击按钮后应回到这里。",
    });
    return out;
  };
  // Benchmark fixtures (?mock=bench) live in a lazily imported module: the
  // generators build ~1MiB of mock content and must stay out of the eager
  // bundle (initial-chunk gzip budget). See bridgeBenchFixtures.ts.
  const benchFixturesPromise = benchMock ? import("./bridgeBenchFixtures") : null;
	  const mockTopicHistory = (topicId: string): HistoryMessage[] => {
	    switch (topicId) {
      case "topic_product":
        return [
          {
            role: "user",
            content: [
              "[[reasonix-im]]",
              "provider=lark",
              "label=Feishu / Lark",
              "sender=ou_mock_user_001",
              "chat=p2p 会话",
              "[[/reasonix-im]]",
              "你可以做什么",
            ].join("\n"),
          },
          {
            role: "assistant",
            content: "这是 Global 范围下的 IM 会话。我可以先处理不依赖项目文件的问答、计划和信息整理；需要进入项目时，再由桌面端显式绑定或迁移到项目话题。",
          },
        ];
      case "topic_ai":
        return [
          {
            role: "user",
            content: [
              "[[reasonix-im]]",
              "provider=weixin",
              "label=微信",
              "sender=wxid_mock_user_001",
              "chat=单聊",
              "[[/reasonix-im]]",
              "帮我整理一下今天要做的事",
            ].join("\n"),
          },
          {
            role: "assistant",
            content: "可以。我会先在 Global 范围里整理任务清单；如果某条任务需要读取项目文件，再切到你授权的项目话题处理。",
          },
        ];
      case "topic_dev_standard":
        return mockLongTranscriptHistory();
      case "topic_p3b_pd":
        return [
          { role: "user", content: "把 p3b P&D 的范围和风险重新整理成可执行计划。" },
          { role: "phase", content: "分析需求范围" },
        ];
      case "topic_p3a_pd":
        return [
          { role: "user", content: "复盘 p3a 的技术方案，先不要写文件，先说明你的判断。" },
        ];
      case "topic_hotfix":
        return [
          { role: "user", content: "检查 post-p3-hotfix 的回归风险，重点看最近的 shell 输出和 git 改动。" },
          { role: "assistant", content: "", reasoning: "我先定位最近一次 hotfix 的上下文，然后用只读命令检查状态；左侧保持“思考中”，工具细节在这里展开。" },
        ];
      case "topic_sys_coord":
        return [
          { role: "user", content: "准备执行 joyquant-sys 的同步脚本，但需要我确认后再运行。" },
          { role: "assistant", content: "", reasoning: "这个动作会运行脚本并可能刷新本地缓存，所以需要先等用户确认。" },
        ];
      case "topic_sys_standard":
        return [
          { role: "user", content: "继续制定 SYS 项目开发规范，先停在当前检查点。" },
          { role: "assistant", content: "已暂停在规范整理阶段。当前保留了目录约定、分支策略和待确认的发布检查项；继续时可以从这里恢复。" },
          { role: "notice", level: "info", content: "会话已暂停：未继续执行命令，等待用户恢复或切换任务。" },
        ];
      case "topic_sys_exception":
        return [
          { role: "user", content: "演练异常处理流程，看看失败时界面怎么提示。" },
          { role: "assistant", content: "我尝试校验恢复脚本时遇到异常，已停止继续执行。" },
          { role: "notice", level: "warn", content: "运行异常：恢复脚本缺少必要环境变量 JOYQUANT_SYS_TOKEN。请补齐配置后重试。" },
        ];
      default:
        return [];
	    }
	  };
	  const mockHistoryPage = (messages: HistoryMessage[], beforeTurn = 0, limit = 60): HistoryPage => {
	    const totalTurns = messages.reduce((count, message) => count + (message.role === "user" ? 1 : 0), 0);
	    const safeLimit = Math.max(1, Math.min(200, Math.floor(limit || 60)));
	    const endTurn = beforeTurn > 0 && beforeTurn <= totalTurns ? beforeTurn : totalTurns;
	    const startTurn = Math.max(0, endTurn - safeLimit);
	    let turn = -1;
	    const pageMessages = messages.filter((message) => {
	      if (message.role === "user") turn += 1;
	      if (turn < 0) return startTurn === 0;
	      return turn >= startTurn && turn < endTurn;
	    });
	    return { messages: pageMessages, startTurn, endTurn, totalTurns, hasOlder: startTurn > 0 };
	  };
	  const mockRuntimeInjected = new Set<string>();
  const queueMockTopicRuntime = (tab: TabMeta) => {
    if (!runningMock) return;
    const status = mockTopicStatus(tab.topicId);
    if (status !== "streaming" && status !== "thinking" && status !== "waiting_confirmation") return;
    const key = `${tab.id}:${tab.topicId}:${status}`;
    if (mockRuntimeInjected.has(key)) return;
    mockRuntimeInjected.add(key);
    window.setTimeout(() => {
      void withMockTabScope(tab.id, async () => {
        emitMockTurnStarted();
        await delay(120);
        if (tab.topicId === "topic_p3b_pd") {
          const text = "我会先把范围拆成三层：目标、依赖、风险。当前已经确认 p3b 的交付边界，接下来补充每个模块的验收口径...";
          for (const ch of text) {
            emit({ kind: "text", text: ch });
            await delay(5);
          }
          return;
        }
        if (tab.topicId === "topic_p3a_pd") {
          emit({ kind: "reasoning", text: "我正在对比 p3a 和 p3b 的差异：先看约束，再看变更风险，最后判断是否需要拆成独立任务。\n\n" });
          await delay(220);
          emit({ kind: "reasoning", text: "当前倾向：先保留 p3a 的兼容路径，不急于删除旧逻辑。" });
          return;
        }
        if (tab.topicId === "topic_hotfix") {
          const id = "mock-hotfix-shell";
          emit({ kind: "tool_dispatch", tool: { id, name: "bash", args: JSON.stringify({ command: "git status --short && npm test" }), readOnly: true } });
          await delay(180);
          emit({ kind: "tool_progress", tool: { id, name: "bash", readOnly: true, output: "$ git status --short\n M internal/sys/runner.go\n\n$ npm test\nrunning targeted regression tests...\n" } });
          return;
        }
        if (tab.topicId === "topic_sys_coord") {
          pendingApprovalPreview = true;
          pendingApprovalPreviewPrompt = { id: "mock-sys-confirm", tool: "bash" };
          emit({ kind: "reasoning", text: "我已经准备好执行同步脚本，但这个操作会影响本地 workspace，需要用户确认。" });
          await delay(160);
          emit({
            kind: "approval_request",
            approval: {
              id: "mock-sys-confirm",
              tool: "bash",
              subject: "npm run sync:joyquant-sys\n\n该命令会同步 SYS 项目配置并刷新本地缓存。",
            },
          });
        }
      });
    }, 180);
  };
  const setMockActiveTab = (tabId: string) => {
    mockTabs = mockTabs.map((tab) => ({ ...tab, active: tab.id === tabId }));
  };
  // Single-surface prunes stash removed tabs so a later re-activation restores
  // the SAME tab identity (the real backend "opens or reuses" the topic's
  // tab), keeping the transcript store's (tabId, sessionPath) cache warm.
  const mockPrunedTabs = new Map<string, TabMeta>();
  const mockTabGraveyardKey = (tab: Pick<TabMeta, "scope" | "workspaceRoot" | "topicId">) =>
    `${tab.scope}:${tab.workspaceRoot}:${tab.topicId}`;
  const pruneMockTabsTo = (keepTabId: string) => {
    for (const tab of mockTabs) {
      if (tab.id !== keepTabId) mockPrunedTabs.set(mockTabGraveyardKey(tab), tab);
    }
    mockTabs = mockTabs.filter((item) => item.id === keepTabId).map((item) => ({ ...item, active: true }));
  };
  const restoreMockPrunedTab = (scope: string, workspaceRoot: string, topicId: string): TabMeta | undefined => {
    const key = mockTabGraveyardKey({ scope, workspaceRoot, topicId });
    const tab = mockPrunedTabs.get(key);
    if (!tab) return undefined;
    mockPrunedTabs.delete(key);
    return tab;
  };
  const currentMockTurnTabId = () => mockScopedTabId || mockTabs.find((tab) => tab.active)?.id;
  const setMockTabRunning = (tabId: string | undefined, running: boolean) => {
    if (!tabId) return;
    mockTabs = mockTabs.map((tab) => (tab.id === tabId ? { ...tab, running } : tab));
  };
  const emitMockTurnStarted = (submissionId?: string) => {
    setMockTabRunning(currentMockTurnTabId(), true);
    emit({ kind: "turn_started", submissionId });
  };
  const emitMockTurnDone = (submissionId?: string) => {
    setMockTabRunning(currentMockTurnTabId(), false);
    emit({ kind: "turn_done", submissionId });
  };
  // Fresh user decisions never auto-allow on a posture switch (mirrors the
  // backend's requiresFreshApprovalTool set).
  const mockFreshApprovalTools = new Set(["exit_plan_mode", "sandbox_escape", "memory_remember", "memory_forget", "managed_config_write"]);
  // Mirrors the backend drain contract for the mode-switch bindings: returns
  // the prompt ids the new posture auto-allowed; fresh prompts stay pending.
  const drainMockApprovalPreviews = (toolApprovalMode: string): string[] => {
    if (toolApprovalMode !== "auto" && toolApprovalMode !== "yolo") return [];
    const prompt = pendingApprovalPreviewPrompt;
    if (!pendingApprovalPreview || !prompt || mockFreshApprovalTools.has(prompt.tool)) return [];
    pendingApprovalPreview = false;
    pendingApprovalPreviewPrompt = undefined;
    emit({ kind: "message", text: `approval preview auto-allowed (${toolApprovalMode})` });
    emitMockTurnDone();
    return [prompt.id];
  };
  let mockTabs: TabMeta[] = benchMock ? [
    // Phase F benchmark scenario: the two heaviest sessions pre-opened, the
    // markdown-heavy one active (cold open renders the 500KiB answer).
    // tl1332 stale mode: the tabs carry a session path so a switch-back is a
    // same-session hydrate (preserveCachedHistory → 任务580 freshness gate);
    // without an identity every open is a replace-surface reload and the
    // resident-stale branch can never fire in the mock.
    {
      id: "tab_bench_markdown",
      scope: "project",
      workspaceRoot: "~/projects/reasonix",
      workspaceName: "reasonix",
      workspacePath: "~/projects/reasonix",
      gitBranch: "bench",
      ...(benchStaleMeta ? { sessionPath: "~/sessions/bench-markdown-46t.jsonl" } : {}),
      topicId: "topic_bench_markdown",
      topicTitle: "bench:markdown-46t",
      projectColor: "purple",
      label: "DeepSeek-R1",
      ready: true,
      running: false,
      mode: "normal",
      collaborationMode: "normal",
      toolApprovalMode: "ask",
      tokenMode: "full",
      active: true,
      cwd: "~/projects/reasonix",
    },
    {
      id: "tab_bench_tools",
      scope: "project",
      workspaceRoot: "~/projects/reasonix",
      workspaceName: "reasonix",
      workspacePath: "~/projects/reasonix",
      gitBranch: "bench",
      ...(benchStaleMeta ? { sessionPath: "~/sessions/bench-tools-38t.jsonl" } : {}),
      topicId: "topic_bench_tools",
      topicTitle: "bench:tools-38t",
      projectColor: "blue",
      label: "DeepSeek-R1",
      ready: true,
      running: false,
      mode: "normal",
      collaborationMode: "normal",
      toolApprovalMode: "ask",
      tokenMode: "full",
      active: false,
      cwd: "~/projects/reasonix",
    },
  ] : noticePreviewMock ? [
    {
      id: "tab_notice_preview",
      scope: "project",
      workspaceRoot: "~/projects/reasonix",
      workspaceName: "reasonix",
      workspacePath: "~/projects/reasonix",
      gitBranch: "codex/compact-chat-notices-i18n",
      topicId: "topic_notice_preview",
      topicTitle: "Compact notice preview",
      projectColor: "green",
      label: "DeepSeek-R1",
      ready: true,
      running: false,
      mode: "normal",
      collaborationMode: "normal",
      toolApprovalMode: "ask",
      tokenMode: "full",
      active: true,
      cwd: "~/projects/reasonix",
    },
  ] : freshMock ? [
    {
      id: "tab_global",
      scope: "global",
      workspaceRoot: globalWorkspaceRoot,
      workspaceName: "Global",
      workspacePath: globalWorkspaceRoot,
      topicId: "",
      topicTitle: "Global",
      label: "DeepSeek-R1",
      ready: true,
      running: false,
      mode: "normal",
      collaborationMode: "normal",
      toolApprovalMode: "ask",
      tokenMode: "full",
      active: true,
      cwd: globalWorkspaceRoot,
    },
  ] : [
    {
      id: "tab_joyquant_db",
      scope: "project",
      workspaceRoot: "~/projects/joyquant-db",
      workspaceName: "joyquant-db",
      workspacePath: "~/projects/joyquant-db",
      gitBranch: "main",
      topicId: "topic_dev_standard",
      topicTitle: t("mock.trashDevStandardTitle"),
      projectColor: "blue",
      label: "DeepSeek-R1",
      ready: true,
      running: false,
      mode: "normal",
      collaborationMode: "normal",
      toolApprovalMode: "ask",
      tokenMode: "full",
      active: !guidanceMock,
      cwd: "~/projects/joyquant-db",
    },
    {
      id: "tab_joyquant_sys",
      scope: "project",
      workspaceRoot: "~/projects/joyquant-sys",
      workspaceName: "joyquant-sys",
      workspacePath: "~/projects/joyquant-sys",
      gitBranch: "feature/p3b",
      topicId: "topic_p3b_pd",
      topicTitle: "p3b P&D",
      projectColor: "purple",
      label: "DeepSeek-R1",
      ready: true,
      running: runningMock && mockTopicIsRunning("topic_p3b_pd"),
      mode: "normal",
      collaborationMode: "normal",
      toolApprovalMode: "ask",
      tokenMode: "full",
      active: guidanceMock,
      cwd: "~/projects/joyquant-sys",
    },
    {
      id: "tab_global",
      scope: "global",
      workspaceRoot: globalWorkspaceRoot,
      workspaceName: "Global",
      workspacePath: globalWorkspaceRoot,
      topicId: "topic_global",
      topicTitle: "Global",
      label: "DeepSeek-R1",
      ready: true,
      running: false,
      mode: "normal",
      collaborationMode: "normal",
      toolApprovalMode: "ask",
      tokenMode: "full",
      active: false,
      cwd: globalWorkspaceRoot,
    },
  ];
  if (sandboxEscapeMock) {
    window.setTimeout(() => {
      if (pendingApprovalPreview) return;
      pendingApprovalPreview = true;
      pendingApprovalPreviewPrompt = { id: "mock-sandbox-escape-preview", tool: "sandbox_escape" };
      emitMockTurnStarted();
      emit({ kind: "reasoning", text: t("mock.sandboxEscapeReasoning") });
      emit({
        kind: "approval_request",
        approval: {
          id: "mock-sandbox-escape-preview",
          tool: "sandbox_escape",
          subject: t("mock.sandboxEscapeSubject"),
          reason: t("mock.sandboxEscapeReason"),
        },
      });
    }, 800);
  }
  const mockModelCatalog = [
    { ref: "deepseek/deepseek-v4-flash", provider: "deepseek", model: "deepseek-v4-flash" },
    { ref: "deepseek/deepseek-v4-pro", provider: "deepseek", model: "deepseek-v4-pro" },
  ];
  const defaultMockModelRef = mockModelCatalog[0].ref;
  const mockModelRef = (name: string): string => {
    const trimmed = name.trim();
    if (!trimmed || trimmed === "DeepSeek-R1") return defaultMockModelRef;
    const exact = mockModelCatalog.find((model) => model.ref === trimmed);
    if (exact) return exact.ref;
    const byModel = mockModelCatalog.find((model) => model.model === trimmed);
    return byModel?.ref ?? trimmed;
  };
  const mockModelLabel = (ref: string): string => {
    const found = mockModelCatalog.find((model) => model.ref === mockModelRef(ref))?.model;
    if (found) return found;
    const slash = ref.indexOf("/");
    return slash > 0 ? ref.slice(slash + 1) : ref;
  };
  const mockTabModelRef = (tab?: TabMeta): string => mockModelRef(tab?.label ?? "");
  let mockTerminalSessions: TerminalSessionView[] = [];
  const mockTerminalOutput = new Map<string, string>();
  const mockTerminalTabIDs = new Map<string, string>();
  const mockTerminalBytes = (text: string): string => {
    if (typeof btoa === "function") return btoa(unescape(encodeURIComponent(text)));
    return "";
  };
  const setMockTabModel = (tabID: string | undefined, name: string) => {
    const ref = mockModelRef(name);
    const label = mockModelLabel(ref);
    let applied = false;
    mockTabs = mockTabs.map((tab) => {
      const match = tabID ? tab.id === tabID : tab.active;
      if (!match) return tab;
      applied = true;
      return { ...tab, label };
    });
    if (!applied && mockTabs.length > 0) {
      mockTabs = mockTabs.map((tab, index) => (index === 0 ? { ...tab, label } : tab));
    }
  };
  // @ts-expect-error mock is a diagnostics-only object; the newest Go methods are intentionally unimplemented — real bridge delegates to wails at runtime. (type bridge 2026-09-24; still used with wailsjs present: suppresses mock gaps for methods newer than the mock)
  return {
    ...makeMockSessionCatalogBindings(cloneProjectTree),
    ...makeMockBlankProjectBindings(),
    // Diagnostic only - the mock has no backend log to write to.
    async ReportTabSwitchTiming() {},
    async ReportFrontendLog() {},
    // Task 47 stubs: the desktop mock has no folder picker, so the picker reports a
    // cancel and the move applies straight to the in-memory tree.
    async PickProjectFolder(_currentRoot: string) {
      return "";
    },
    async RelocateProject(oldRoot: string, newRoot: string) {
      const node = mockProjectTree.find((item) => item.root === oldRoot);
      if (node) node.root = newRoot;
    },
    async RestartAndUpdate(_sourceDir: string, _version: string) {
      throw new Error("RestartAndUpdate is unavailable in the preview build");
    },
    async ListInstalledVersions() {
      // Preview mock: a static spread so the picker renders in dev previews.
      const now = Math.floor(Date.now() / 1000);
      return [
        { version: "v1.38.3-20260922-0100", active: false, modTimeUnix: now - 3600 },
        { version: "v1.38.3", active: true, modTimeUnix: now - 86400 },
        { version: "v1.37.0", active: false, modTimeUnix: now - 14 * 86400 },
      ];
    },
    async SwitchToVersion(_version: string) {
      throw new Error("SwitchToVersion is unavailable in the preview build");
    },
    async DeleteInstalledVersion(_version: string) {
      throw new Error("DeleteInstalledVersion is unavailable in the preview build");
    },
    async ServePoolStatus() {
      return { enabled: false, running: false, bind: "", addr: "", port: 18789, token: "mock-gateway-token", listen: "0.0.0.0:18789", lan_hosts: ["192.168.1.10"], base_override: "" };
    },
    async SetServePoolEnabled() {
      // dev mock: no-op
    },
    async SetServePoolConnectBase() {
      // tl1539 dev mock: no-op (preview never persists a connect base)
    },
    async GatewayToken() {
      return "mock-gateway-token";
    },
    async ServePoolAddress() {
      return "0.0.0.0:18789";
    },
    async MinimiseMainWindow() {
      console.info("mock MinimiseMainWindow");
    },
    async ToggleMaximiseMainWindow() {
      console.info("mock ToggleMaximiseMainWindow");
    },
    async IsMainWindowMaximised() {
      return false;
    },
    async CloseMainWindow() {
      console.info("mock CloseMainWindow");
    },
    async SetOptimisticWrite(_enabled: boolean) { return "";
      // Mock hook kept for browser-preview API compatibility (#9213).
    },
    async QueryAuthorizedWriteDirs() {
      return { project: [...mockWriteDirsProject], global: [...mockWriteDirsGlobal], session: [...mockWriteDirsSession] };
    },
    async ListSessionWriteDirs() {
      const sessions = [
        { tabId: "mock-tab-active", title: "Active mock session", session: [...mockWriteDirsSession], active: true },
        { tabId: "mock-tab-other", title: "Second mock session", session: [...mockWriteDirsOther], active: false },
      ];
      return sessions;
    },
    async AddAuthorizedWriteDirForTab(tabId: string, scope: 0 | 1, dir: string) {
      if (!dir?.trim()) throw new Error("directory is required");
      const list = tabId === "mock-tab-other" ? mockWriteDirsOther : mockWriteDirsSession;
      if (scope === 1) {
        if (!list.includes(dir)) list.push(dir);
      } else {
        if (!mockWriteDirsProject.includes(dir)) mockWriteDirsProject.push(dir);
      }
    },
    async RemoveAuthorizedWriteDirForTab(tabId: string, scope: 0 | 1, dir: string) {
      if (!dir?.trim()) throw new Error("directory is required");
      if (scope === 1) {
        const list = tabId === "mock-tab-other" ? mockWriteDirsOther : mockWriteDirsSession;
        const next = list.filter((d) => d !== dir);
        list.length = 0;
        list.push(...next);
      } else {
        mockWriteDirsProject = mockWriteDirsProject.filter((d) => d !== dir);
      }
    },
    async AddAuthorizedWriteDir(scope: 0 | 1, dir: string) {
      if (!dir?.trim()) throw new Error("directory is required");
      if (scope === 1) {
        if (!mockWriteDirsSession.includes(dir)) mockWriteDirsSession.push(dir);
      } else {
        if (!mockWriteDirsProject.includes(dir)) mockWriteDirsProject.push(dir);
      }
    },
    async RemoveAuthorizedWriteDir(scope: 0 | 1, dir: string) {
      if (!dir?.trim()) throw new Error("directory is required");
      if (scope === 1) mockWriteDirsSession = mockWriteDirsSession.filter((d) => d !== dir);
      else mockWriteDirsProject = mockWriteDirsProject.filter((d) => d !== dir);
    },
    async AddGlobalWriteDir(dir: string) {
      if (!dir?.trim()) throw new Error("directory is required");
      if (!mockWriteDirsGlobal.includes(dir)) mockWriteDirsGlobal.push(dir);
    },
    async RemoveGlobalWriteDir(dir: string) {
      if (!dir?.trim()) throw new Error("directory is required");
      mockWriteDirsGlobal = mockWriteDirsGlobal.filter((d) => d !== dir);
    },
    async PickGlobalWriteDir() {
      return "C:/tmp";
    },
    async ConsolidateSessionRecoveryCopies(path: string, _winnerPath?: string): Promise<ConsolidationReport> {
      return {
        mainPath: path, winnerPath: path, promoted: false,
        blockedByDivergence: false, blockedByNewerGeneration: false, normalizedMain: false,
        mainMessageCount: 0, winnerMessageCount: 0,
        trashed: [], skippedNotCovered: [], skippedUnloadable: [],
      };
    },
    async ConsolidateTopicRecoveryCopies(_scope: string, _workspaceRoot: string, topicID: string): Promise<ConsolidationReport> {
      return this.ConsolidateSessionRecoveryCopies(`mock://topics/${topicID}`);
    },
    async PreviewRecoveryChainMessages(_mainPath: string, _chainPath: string, _limit?: number): Promise<RecoveryChainPreviewMessage[]> {
      return [];
    },
    async PreviewRecoveryChain(mainPath: string, chainPath: string): Promise<RecoveryChainPreview> {
      return {
        path: chainPath, isMain: chainPath === mainPath, messageCount: 0, turns: 0,
        firstUserText: "", tailLines: [], sharedWithMain: 0, uniqueToChain: 0, lastActivity: "", degraded: false,
      };
    },
    async ForceConsolidateSessionRecoveryCopies(path: string, winnerPath?: string): Promise<ConsolidationReport> {
      return this.ConsolidateSessionRecoveryCopies(path, winnerPath);
    },
    /* replaced-force */
    async ListRecoveryCopyGroups(): Promise<RecoveryCopyGroupView[]> {
      return [];
    },
    async ListPreRepairBackups(): Promise<PreRepairBackupView[]> {
      return [];
    },
    async DeletePreRepairBackup(_dir: string, _force: boolean): Promise<PreRepairDeleteView> {
      // mock: cleanup is a no-op in browser-dev mode
      return { trashed: true };
    },
    async DeletePreRepairBackupPermanent(_dir: string, _force: boolean): Promise<void> {
      // mock: cleanup is a no-op in browser-dev mode
    },
    async DeletePreRepairBackups(_dirs: string[], _force: boolean): Promise<PreRepairBatchCleanupView> {
      return { trashed: 0, trashedBytes: 0, staged: 0, failed: 0, failures: [] };
    },
    async MergePreRepairBackup(_dir: string): Promise<PreRepairMergeView> {
      // mock: merge is a no-op in browser-dev mode (nothing to merge into)
      return { merged: false, grafted: 0, ownerPath: "", afterMessages: 0 };
    },
    async CheckPreRepairMergeability(dir: string): Promise<PreRepairMergeCheckView> {
      // mock: dry-run check returns covered in browser-dev mode
      return { dir, status: "covered", grafted: 0, ownerMessages: 0, forkIndex: -1, kinship: false };
    },
    async PreviewPreRepairSplice(dir: string): Promise<PreRepairSplicePreviewView> {
      // mock: browser-dev preview with a plausible diverged shape
      return {
        splicable: true, kind: "diverged-long-chain", sharedPrefix: 2, splicePoint: 2,
        segmentStart: 2, segmentEnd: 4, segmentMessages: 2, ownerMessages: 4, backupMessages: 4,
        ownerHealthy: true, ownerPath: dir, backupDir: dir,
      };
    },
    async MergePreRepairSplice(dir: string): Promise<PreRepairSpliceReceiptView> {
      // mock: registration is a no-op in browser-dev mode
      return { registered: true, kind: "diverged-long-chain", source: "manual", splicePoint: 2, segmentMessages: 2, ownerMessages: 4, ownerPath: dir, backupDir: dir };
    },
    async ListRecoveryChains(mainPath: string): Promise<RecoveryChainSet> {
      return { mainPath, mainLabel: mainPath, chains: [], longestPath: "", longestHead: "", newestPath: "", newestHead: "" };
    },
    async ListSessionVersionGroups(): Promise<SessionVersionGroupView[]> {
      return [];
    },
    async ListSessionHealthFindings(): Promise<SessionHealthFindingView[]> {
      return [];
    },
    async InspectSessionHealthFor(path: string): Promise<SessionHealthReportView> {
      return { path, healthy: true };
    },
    async RepairSessionFor(path: string): Promise<SelfHealReportView> {
      return { path, actions: [], healthy: true, repaired: false };
    },
    async ListSessionRepairRecordsFor(_path: string): Promise<SessionRepairRecordView[]> {
      return [];
    },
    async ScanRecoveryCopyGroup(_mainPath: string): Promise<RecoveryCopyGroupView> {
      return { mainPath: "", mainLabel: "", directory: "", mainExists: false, mainMessages: 0, mainTurns: 0, mainBytes: 0, mainModified: "", copies: [] };
    },
    async ForceConsolidateTopicRecoveryCopies(_scope: string, _workspaceRoot: string, topicID: string): Promise<ConsolidationReport> {
      return this.ForceConsolidateSessionRecoveryCopies(`mock://topics/${topicID}`);
    },
    async TrashTopicForce(_topicID: string) {
      // mock: force-trash is a no-op in browser-dev mode
    },
    async Platform() {
      const override = browserPlatformOverride();
      if (override) return override;
      // Mirror the OS the browser dev mock runs on.
      const ua = typeof navigator !== "undefined" ? navigator.userAgent : "";
      if (/Win/i.test(ua)) return "windows";
      if (/Mac/i.test(ua)) return "darwin";
      return "linux";
    },
        async Submit(input, submissionID?: string) {
          cancelled = false;
      emitMockTurnStarted(submissionID);
      const trimmedInput = input.trim().toLowerCase();
      // Deterministic browser QA for the real recovery/source components.
      if (trimmedInput === "/mock-protocol-recovery") {
        setMockTabRunning(currentMockTurnTabId(), false);
        emit({kind:"turn_done",err:"上游拒绝了请求，但未提供具体原因",protocolRecovery:{id:"mock-protocol-once"}});
        return;
      }
      if (trimmedInput === "/recover-context mock-protocol-once") {
        await delay(1500);
        if (cancelled) return;
        emit({kind:"tool_dispatch",tool:{id:"mock-search",name:"web_search",args:'{"query":"OpenCode documentation"}',readOnly:true}});
        emit({kind:"tool_result",tool:{id:"mock-search",name:"web_search",args:'{"query":"OpenCode documentation"}',readOnly:true,output:JSON.stringify({summary:"搜索摘要仍然可读。",sources:[],sources_status:"not_provided"})}});
        emit({kind:"notice",level:"info",code:"search_sources_not_provided",text:"搜索已完成，供应商未提供可用的结构化来源"});
        emitMockTurnDone(submissionID);
        return;
      }
      const decisionSurfaceMock = decisionSurfaceMockFromInput(trimmedInput);
      const goalMatch = /^\/goal(?:\s+([\s\S]*))?$/.exec(input.trim());
      if (goalMatch) {
        const arg = stripLegacyGoalBudgetFlags((goalMatch[1] ?? "").trim());
        const lowered = arg.toLowerCase();
        const active = mockTabs.find((tab) => tab.active);
        if (!arg || lowered === "status") {
          emit({ kind: "notice", level: "info", text: active?.goal ? `goal: ${active.goal}` : "goal: none" });
          emitMockTurnDone(submissionID);
          return;
        }
        if (["clear", "off", "stop", "done"].includes(lowered)) {
          mockTabs = mockTabs.map((tab) => (tab.active ? { ...tab, goal: "", goalStatus: "stopped", collaborationMode: "normal" } : tab));
          emit({ kind: "notice", level: "info", text: "goal cleared" });
          emitMockTurnDone(submissionID);
          return;
        }
        mockTabs = mockTabs.map((tab) => (tab.active ? { ...tab, goal: arg, goalStatus: "running", collaborationMode: "goal" } : tab));
        emit({ kind: "notice", level: "info", text: `goal set: ${arg}` });
        await delay(350);
        if (cancelled) return;
        const reply = `Autonomous goal run started for: **${arg}**\n\nMock run completed.\n\n[goal:complete]`;
        emit({ kind: "message", text: reply });
        mockTabs = mockTabs.map((tab) => (tab.active ? { ...tab, goal: "", goalStatus: "complete", collaborationMode: "normal" } : tab));
        emit({ kind: "notice", level: "info", text: "goal complete" });
        emitMockTurnDone(submissionID);
        return;
      }
      if (decisionSurfaceMock === "mcp_interaction") return (await import("./mockMCPInteraction")).showMockMCPInteraction(delay, () => cancelled, emit);
      if (decisionSurfaceMock === "tool_approval") {
        pendingApprovalPreview = true;
        pendingApprovalPreviewPrompt = { id: "mock-approval-preview", tool: "bash" };
        await delay(250);
        if (cancelled) return;
        emit({
          kind: "approval_request",
          approval: {
            id: "mock-approval-preview",
            tool: "bash",
            subject: t("mock.approvalSubject"),
          },
        });
        return;
      }
      if (trimmedInput === "/recovery-preview" || trimmedInput === "recovery preview" || trimmedInput === "恢复预览") {
        pendingApprovalPreview = true;
        pendingApprovalPreviewPrompt = { id: "mock-recovery-preview", tool: "write_file" };
        await delay(250);
        if (cancelled) return;
        emit({
          kind: "approval_request",
          approval: {
            id: "mock-recovery-preview",
            tool: "write_file",
            subject: "internal/recovery/gate.go",
            reason: "The proposed recovery changes the implementation method after a failing verification.",
            fresh: true,
            kind: "recovery",
            recovery: {
              source_agent: "root",
              failed_tool: "bash",
              failed_summary: "go test ./internal/recovery failed",
              diagnosis: "The failure is isolated to recovery state persistence.",
              next_tool: "write_file",
              next_action: "Update internal/recovery/gate.go",
              change_kind: "strategy",
              change_rationale: "The proposed edit changes the recovery method and needs a fresh decision.",
              plan_before: [
                "1. Keep the existing Auto execution path [in_progress]",
                "2. Add execution-risk approval prompts [pending]",
                "3. Run the recovery regression suite [pending]",
              ].join("\n"),
              plan_after: [
                "1. Keep the existing Auto execution path [in_progress]",
                "2. Ask only when strategy or scope changes [pending]",
                "3. Show the old and proposed plan before deciding [pending]",
                "4. Run the recovery regression suite [pending]",
              ].join("\n"),
            },
          },
        });
        return;
      }
      if (
        trimmedInput === "/sandbox-escape-preview" ||
        trimmedInput === "sandbox escape preview" ||
        trimmedInput === "sandbox_escape preview" ||
        trimmedInput === "sandbox escape预览"
      ) {
        pendingApprovalPreview = true;
        pendingApprovalPreviewPrompt = { id: "mock-sandbox-escape-preview", tool: "sandbox_escape" };
        await delay(250);
        if (cancelled) return;
        emit({
          kind: "approval_request",
          approval: {
            id: "mock-sandbox-escape-preview",
            tool: "sandbox_escape",
            subject: t("mock.sandboxEscapeSubject"),
            reason: t("mock.sandboxEscapeReason"),
          },
        });
        return;
      }
      if (decisionSurfaceMock === "plan_approval") {
        pendingApprovalPreview = true;
        pendingApprovalPreviewPrompt = { id: "mock-plan-approval-preview", tool: "exit_plan_mode" };
        await delay(250);
        if (cancelled) return;
        emit({
          kind: "approval_request",
          approval: {
            id: "mock-plan-approval-preview",
            tool: "exit_plan_mode",
            subject: "",
          },
        });
        return;
      }
      if (isLongDecisionOptionsMockInput(trimmedInput)) {
        pendingAskPreview = true;
        await delay(250);
        if (cancelled) return;

        const longDescription = (...parts: string[]) => [...parts, ...parts, ...parts].join(" ");
        const longLabel = (...parts: string[]) => [...parts, ...parts, ...parts].join(" · ");
        const q1Option1Description = t("mock.askQ1Opt1Desc");
        const q1Option2Description = t("mock.askQ1Opt2Desc");
        const q1Option3Description = t("mock.askQ1Opt3Desc");
        const q2Option1Description = t("mock.askQ2Opt1Desc");
        const q2Option2Description = t("mock.askQ2Opt2Desc");
        const q2Option3Description = t("mock.askQ2Opt3Desc");
        const allowOnceDescription = t("approval.allowOnceDesc");
        const denyDescription = t("approval.denyDesc");

        emit({
          kind: "ask_request",
          ask: {
            id: "mock-long-options",
            questions: [
              {
                id: "long-options",
                header: `${t("mock.askQ1Header")} · QA`,
                prompt: `${t("mock.askQ1Prompt")} ${t("mock.askQ2Prompt")}`,
                options: [
                  {
                    label: t("mock.askQ1Opt1Label"),
                    description: longDescription(q1Option1Description, q2Option1Description, allowOnceDescription),
                  },
                  {
                    label: t("mock.askQ1Opt2Label"),
                    description: longDescription(q1Option2Description, q2Option2Description, denyDescription),
                  },
                  {
                    label: t("mock.askQ1Opt3Label"),
                    description: longDescription(q1Option3Description, q2Option3Description, allowOnceDescription),
                  },
                  {
                    // Deliberately omit description here: this exercises the
                    // legacy/malformed payload fallback where the complete
                    // decision was placed in label instead of split into a
                    // short label plus supporting description.
                    label: longLabel(
                      t("mock.askQ2Opt1Label"),
                      t("mock.askQ1Opt3Label"),
                      t("mock.askQ2Opt3Label"),
                      t("mock.askQ1Opt1Label"),
                    ),
                  },
                  {
                    label: t("mock.askQ2Opt2Label"),
                    description: longDescription(
                      q2Option2Description,
                      "DecisionSurfacePreviewWithAnExtremelyLongUnbrokenIdentifierForOverflowVerification0123456789",
                      q1Option1Description,
                    ),
                  },
                  {
                    label: t("mock.askQ2Opt3Label"),
                    description: longDescription(q2Option3Description, q1Option1Description, q2Option2Description),
                  },
                  {
                    label: t("approval.deny"),
                    description: longDescription(denyDescription, q1Option2Description, q2Option1Description),
                  },
                ],
              },
            ],
          },
        });
        return;
      }
      if (decisionSurfaceMock === "ask") {
        pendingAskPreview = true;
        await delay(250);
        if (cancelled) return;
        emit({
          kind: "ask_request",
          ask: {
            id: `mock-ask-preview-${Date.now()}`,
            questions: [
              {
                id: "q1",
                header: t("mock.askQ1Header"),
                prompt: t("mock.askQ1Prompt"),
                options: [
                  { label: t("mock.askQ1Opt1Label"), description: t("mock.askQ1Opt1Desc") },
                  { label: t("mock.askQ1Opt2Label"), description: t("mock.askQ1Opt2Desc") },
                  { label: t("mock.askQ1Opt3Label"), description: t("mock.askQ1Opt3Desc") },
                ],
              },
              {
                id: "q2",
                header: t("mock.askQ2Header"),
                prompt: t("mock.askQ2Prompt"),
                options: [
                  { label: t("mock.askQ2Opt1Label"), description: t("mock.askQ2Opt1Desc") },
                  { label: t("mock.askQ2Opt2Label"), description: t("mock.askQ2Opt2Desc") },
                  { label: t("mock.askQ2Opt3Label"), description: t("mock.askQ2Opt3Desc") },
                ],
              },
            ],
          },
        });
        return;
      }
      if (trimmedInput === "/todo-preview" || trimmedInput === "todo preview" || trimmedInput === "todo预览") {
        await delay(250);
        if (cancelled) return;
        emit({
          kind: "tool_dispatch",
          tool: {
            id: "mock-todo-preview",
            name: "todo_write",
            args: JSON.stringify({
              todos: [
                { content: t("mock.todo1"), status: "completed" },
                { content: t("mock.todo2"), activeForm: t("mock.todo2ActiveForm"), status: "in_progress" },
                { content: t("mock.todo3"), status: "pending" },
              ],
            }),
            readOnly: false,
          },
        });
        await delay(150);
        emit({
          kind: "tool_result",
          tool: {
            id: "mock-todo-preview",
            name: "todo_write",
            args: JSON.stringify({
              todos: [
                { content: t("mock.todo1"), status: "completed" },
                { content: t("mock.todo2"), activeForm: t("mock.todo2ActiveForm"), status: "in_progress" },
                { content: t("mock.todo3"), status: "pending" },
              ],
            }),
            output: "todo list updated",
            readOnly: false,
            durationMs: 150,
          },
        });
        emitMockTurnDone(submissionID);
        return;
      }
      if (trimmedInput === "/process-preview" || trimmedInput === "process preview" || trimmedInput === "过程预览") {
        await delay(200);
        if (cancelled) return;
        emit({ kind: "phase", text: "Preparing context" });
        await delay(120);
        emit({ kind: "notice", level: "info", text: "Loaded project instructions from AGENTS.md." });
        await delay(120);
        emit({ kind: "notice", level: "warn", text: "Network access is enabled; external results may change over time." });
        await delay(120);
        emit({ kind: "compaction_started", compaction: { trigger: "manual" } });
        await delay(320);
        emit({
          kind: "compaction_done",
          compaction: {
            trigger: "manual",
            messages: 6,
            summary: "Preserved the active task, relevant files, and UI decisions while trimming earlier exploratory context.",
          },
        });
        emit({ kind: "message", text: "Process card preview complete." });
        emitMockTurnDone(submissionID);
        return;
      }
      if (trimmedInput === "/nested-preview" || trimmedInput === "nested preview" || trimmedInput === "嵌套预览") {
        const parentId = "mock-nested-explore";
        await delay(180);
        if (cancelled) return;
        emit({
          kind: "reasoning",
          text: "我先快速探索相关文件，再整理这个工具行的视觉层级。",
        });
        emit({
          kind: "message",
          text: "",
          reasoning: "我先快速探索相关文件，再整理这个工具行的视觉层级。",
        });
        emit({
          kind: "tool_dispatch",
          tool: {
            id: parentId,
            name: "explore",
            args: JSON.stringify({ task: "在 Reasonix 前端中检查工具调用图标和嵌套调用展示" }),
            readOnly: true,
            profile: { model: "mock-reasonix", effort: "high" },
          },
        });
        for (let i = 1; i <= 30; i += 1) {
          if (cancelled) return;
          const id = `mock-nested-${i}`;
          const isSearch = i % 3 === 0;
          const name = isSearch ? "grep" : "read_file";
          const args = isSearch
            ? { pattern: i % 2 === 0 ? "tool__nested-count" : "explore", path: "desktop/frontend/src" }
            : { path: `desktop/frontend/src/${i % 2 === 0 ? "components/ToolCard.tsx" : "styles.css"}`, offset: i * 10, limit: 40 };
          emit({ kind: "tool_dispatch", tool: { id, name, args: JSON.stringify(args), readOnly: true, parentId } });
          emit({
            kind: "tool_result",
            tool: {
              id,
              name,
              readOnly: true,
              output: isSearch ? "3 matches" : "read 40 lines",
              durationMs: 24 + i,
            },
          });
          await delay(18);
        }
        emit({
          kind: "tool_result",
          tool: {
            id: parentId,
            name: "explore",
            readOnly: true,
            output: "已读 20 个文件 · 搜索 10 个文件",
            durationMs: 61510,
          },
        });
        emit({
          kind: "message",
          text: "Mock nested tool preview complete. The explore row now shows the compass count marker.",
        });
        emitMockTurnDone(submissionID);
        return;
      }
      // Simulate the server's pre-first-token latency so the deferred user bubble
      // and the "un-send on Esc before any reply" path are observable in browser
      // dev. Bail if cancelled during the wait — nothing was streamed yet.
      await delay(700);
      if (cancelled) return;
      const reasoningChunks = [
        "我先判断这是浏览器预览环境，所以不会调用真实 kernel。\n",
        "接着模拟 provider 的 reasoning delta：先展示思考过程，再切到正式回复。\n",
        "完成后前端应该把过程区折叠成“已工作 N 秒”。\n",
      ];
      for (const chunk of reasoningChunks) {
        if (cancelled) return;
        emit({ kind: "reasoning", reasoning: chunk });
        await delay(520);
      }
      if (cancelled) return;
      await delay(260);
      const reply =
        `You said: **${input}**\n\n` +
        "This is the browser dev mock — the real reply comes from the kernel " +
        "inside the Wails shell. Here's a fenced block to exercise the editor seam:\n\n" +
        "```go\nfunc main() {\n    println(\"hello from the mock\")\n}\n```\n";
      for (const ch of reply) {
        if (cancelled) break;
        emit({ kind: "text", text: ch });
        await delay(6);
      }
      emit({ kind: "message", text: reply });
      emit({
        kind: "tool_dispatch",
        tool: {
          id: "t1",
          name: "edit_file",
          args: '{"path":"main.go","old_string":"println(\\"hi\\")","new_string":"println(\\"hello\\")"}',
          readOnly: false,
        },
      });
      await delay(350);
      emit({
        kind: "tool_result",
        tool: { id: "t1", name: "edit_file", output: "edited main.go", readOnly: false, durationMs: 350 },
      });
      emit({
        kind: "usage",
        usage: {
          promptTokens: 1280,
          completionTokens: 64,
          totalTokens: 1344,
          cacheHitTokens: 1024,
          cacheMissTokens: 256,
          sessionCacheHitTokens: 1024,
          sessionCacheMissTokens: 256,
          cost: 0.0064,
          currency: "¥",
          currencyCode: "CNY",
          costComplete: true,
          displayComplete: true,
          displayStatus: "matched",
          costQuote: {
            original: { amount: "0.0064", currency: "CNY" },
            selected: { amount: "0.0064", currency: "CNY" },
            estimated: true,
            costComplete: true,
            displayComplete: true,
            complete: true,
            displayStatus: "matched",
            aggregateMode: "single_currency",
            rateBand: "off_peak",
            ratedAt: "2026-08-17T00:30:00Z",
          },
        },
      });
          emitMockTurnDone(submissionID);
        },
        async SubmitToTab(_tabID, input) { await withMockTabScope(_tabID, () => this.Submit(input)); },
        async SubmitToTabWithID(_tabID, input, submissionID) { const submit = this.Submit as (value: string, id?: string) => Promise<void>; await withMockTabScope(_tabID, () => submit(input, submissionID)); },
        async SubmitDisplay(_display, input) { await this.Submit(input); },
        async SubmitDisplayToTab(_tabID, display, input) { await withMockTabScope(_tabID, () => this.SubmitDisplay(display, input)); },
        async SubmitDisplayToTabWithID(_tabID, _display, input, submissionID) { await this.SubmitToTabWithID(_tabID, input, submissionID); },
        async SubmitDeliveryRecoveryToTab(_tabID, display, input) { await withMockTabScope(_tabID, () => this.SubmitDisplay(display, input)); },
        async SubmitDeliveryRecoveryToTabWithID(_tabID, _display, input, submissionID) { await this.SubmitToTabWithID(_tabID, input, submissionID); },
        async SubmitInvocationsToTab(_tabID, display, input, _invocations) { await withMockTabScope(_tabID, () => this.SubmitDisplay(display, input)); },
        async SubmitInvocationsToTabWithID(_tabID, _display, input, _invocations, submissionID) { await this.SubmitToTabWithID(_tabID, input, submissionID); },
        async SubmitInitialGoalToTab(
          _tabID,
          goal,
          display,
          input,
          invocations,
          _collaborationMode,
          _toolApprovalMode,
        ) {
          return await withMockTabScope(_tabID, async () => {
            await this.SetGoalForTab(_tabID, goal);
            if (invocations.length > 0) {
              await this.SubmitInvocationsToTab(_tabID, display, input, invocations);
              return [];
            }
            await this.SubmitDisplayToTab(_tabID, display, input);
            return [];
          });
        },
        async SubmitInitialGoalToTabWithID(_tabID, goal, display, input, invocations, _collaborationMode, _toolApprovalMode, submissionID) { await this.SetGoalForTab(_tabID, goal); if (invocations.length > 0) await this.SubmitInvocationsToTabWithID(_tabID, display, input, invocations, submissionID); else await this.SubmitDisplayToTabWithID(_tabID, display, input, submissionID); return []; },
        async SubmitEditedDisplayToTab(_tabID, display, input, _original) { await withMockTabScope(_tabID, () => this.SubmitDisplay(display, input)); },
        async SubmitEditedDisplayToTabWithID(_tabID, display, input, _original, submissionID) { await this.SubmitDisplayToTabWithID(_tabID, display, input, submissionID); },
        async RunShell(command) {
          cancelled = false;
          emitMockTurnStarted();
          await delay(100);
          if (cancelled) return;
          const id = `shell-${command.slice(0, 32)}`;
          emit({ kind: "tool_dispatch", tool: { id, name: "bash", args: JSON.stringify({ command }), readOnly: false } });
          await delay(200);
          if (cancelled) return;
          emit({ kind: "tool_progress", tool: { id, name: "bash", output: `$ ${command}\n(mock output)\n`, readOnly: false } });
          await delay(100);
          if (cancelled) return;
          emit({ kind: "tool_result", tool: { id, name: "bash", output: `$ ${command}\n(mock output)\n`, readOnly: false, durationMs: 300 } });
          emitMockTurnDone();
        },
        async RunShellForTab(_tabID, command) {
          await withMockTabScope(_tabID, () => this.RunShell(command));
        },
        async Steer(_text) {
          // Mock: emit a steer event as confirmation in the transcript.
          emit({ kind: "steer", text: _text });
        },
        async SteerForTab(_tabID, _text) {
          await this.Steer(_text);
        },
        async InboxSnapshot(_tabID) { if (recoveryMock) return (await import("./inboxRecoveryPreview")).inboxRecoveryPreviewSnapshot();
          return {
            revision: 0,
            paused: false,
            recovered: false, sessionPath: "",
            items: [],
            itemsCount: 0,
            bytes: 0,
            maxItems: 64,
            maxBytes: 64 * 1024 * 1024,
          };
        },
        async EnqueueInboxFollowup(_tabID: string, _display: string, _submit: string, _idempotency: string) {
          return { itemId: `mock-${Date.now()}`, disposition: "queued_followup", position: 1, paused: false };
        },
        // _invocations uses the wire shape of generated InvocationRequest (kind: string);
        // the local union-typed alias would fail contravariance against typeof GeneratedApp.
        async EnqueueInboxFollowupWithInvocations(_tabID: string, _display: string, _submit: string, _invocations: Array<{ name: string; kind: string; offset: number }>, _idempotency: string) {
          return { itemId: `mock-invocation-${Date.now()}`, disposition: "queued_followup", position: 1, paused: false };
        },
        async EnqueueInboxSteer(_tabID, display, submit, _idempotency) {
          const itemId = `mock-steer-${Date.now()}`;
          emit({ kind: "steer", text: submit || display, itemId });
          return { itemId, disposition: "steer_accepted", position: 1, paused: false };
        },
        async SteerInboxItem(_tabID, itemID) {
          emit({ kind: "steer", itemId: itemID });
          return { itemId: itemID, disposition: "steer_accepted", position: 1, paused: false };
        },
        async ReadInboxItem(_tabID, id) {
          return { id, displayText: "", rawText: "", submitText: "" };
        },
        async UpdateInboxItem() {},
        async DeleteInboxItem() {},
        async MoveInboxItem() {},
        async GetCollabInboxMergeMode() { return "off"; },
        async SetStagingDir() {},
        async UnreadMailCount() { return 0; },
        async SetInboxPaused(_tabID, paused) { if (recoveryMock) (await import("./inboxRecoveryPreview")).setInboxRecoveryPreviewPaused(paused); },
        async RetryInboxItem() {},
        async RefreshInboxItem() {},
        async InboxHasItems() { return recoveryMock; },
        async IsConversationDualOpen() { return false; },
        async Cancel() {
          cancelled = true;
          emitMockTurnDone();
        },
        async CancelTab(_tabID) {
          await withMockTabScope(_tabID, () => this.Cancel());
        },
        async CancelTabWithResult(_tabID) {
          await withMockTabScope(_tabID, () => this.Cancel());
          return { tabId: _tabID, cancelled: true, ownerElsewhere: false, noRunningTurn: false };
        },
        async ClearGoalForHeartbeatTopic(_topicID) {},
        async TestProviderModelTimed(_p, _model, _key) {
          return { ok: true, ttftMs: 123, generationMs: 400, outputTokens: 17, tps: 42.5, preview: "1 2 3 …" };
        },
        async CancelTabWithInboxItems(_tabID, _itemIDs) {
          await withMockTabScope(_tabID, () => this.Cancel());
        },
        async CancelTabWithInboxItemsResult(_tabID, itemIDs) { await withMockTabScope(_tabID, () => this.Cancel()); return { discardedItemIds: [...itemIDs] }; },
        async Approve(_id, allow, session, persist) {
          if (!pendingApprovalPreview) return;
          pendingApprovalPreview = false;
          pendingApprovalPreviewPrompt = undefined;
          const suffix = persist ? "grant saved" : session ? "grant active this session" : "allowed once";
          const detail = allow ? suffix : "denied";
          emit({
            kind: "message",
            text: `approval preview answered: ${detail}`,
          });
          emitMockTurnDone();
        },
        async ApproveTab(_tabID, id, allow, session, persist) {
          await withMockTabScope(_tabID, () => this.Approve(id, allow, session, persist));
        },
        async ResolvePlanDecision(id, action) {
          const active = mockTabs.find((tab) => tab.active);
          await this.ResolvePlanDecisionTab(active?.id ?? "", id, action);
        },
        async ResolvePlanDecisionTab(_tabID, id, action) {
          await withMockTabScope(_tabID, async () => {
            void id;
            pendingApprovalPreview = false;
            pendingApprovalPreviewPrompt = undefined;
            emit({
              kind: "message",
              text: `plan preview answered: ${action}`,
            });
            emitMockTurnDone();
          });
        },
        async ResolveRecovery(id, action, feedback) {
          const active = mockTabs.find((tab) => tab.active);
          await this.ResolveRecoveryTab(active?.id ?? "", id, action, feedback);
        },
        async ResolveRecoveryTab(_tabID, id, action, feedback) {
          void id;
          void feedback;
          pendingApprovalPreview = false;
          pendingApprovalPreviewPrompt = undefined;
          emit({
            kind: "message",
            text: `recovery preview answered: ${action}`,
          });
          emitMockTurnDone();
        },
        async SetRecoveryCheckpointEnabled(_enabled) {},
        async SetRecoveryCheckpointEnabledTab(_tabID, _enabled) {},
        async RecoveryCheckpointEnabled() {
          return true;
        },
        async RecoveryCheckpointEnabledTab(_tabID) {
          return true;
        },
        async AnswerQuestion(_id, answers) {
      if (!pendingAskPreview) return;
      pendingAskPreview = false;
      const summary = answers
        .map((answer) => `${answer.questionId}: ${(answer.selected ?? []).join(", ") || "(no answer)"}`)
        .join("\n");
      emit({ kind: "message", text: `ask preview answered:\n\n${summary}` });
          emitMockTurnDone();
        },
        async AnswerMCPInteractionForTab(_tabID, id, _action, _content) {
          if (!cancelled && (await import("./mockMCPInteraction")).consumeMockMCPInteraction(id)) await withMockTabScope(_tabID, async () => { emit({ kind: "prompt_answered", itemId: id }); emitMockTurnDone(); });
        },
        ...makeMockMCPAppBindings(), ...makeMockPinnedContextBindings(),
        async AnswerQuestionForTab(_tabID, id, answers) {
          await withMockTabScope(_tabID, () => this.AnswerQuestion(id, answers));
        },
        // 任务806 要素①: dev mock has no backend timer to stop; a resolved
        // promise keeps the panel's fire-and-forget signal harmless.
        async NotifyAskInteractionForTab(_tabID, _id) {},
        // 任务844: dev mock has no auto-decide window to reset; same
        // fire-and-forget posture as the interaction hop above.
        async NotifyAskActivityForTab(_tabID, _id) {},
        // 任务849: dev mock has no auto-decide to park either; resolving true
        // keeps the takeover toggle fully walkable in the dev shell.
        async NotifyAskTakeoverForTab(_tabID, _id, _taking) {
          return true;
        },
        // 任务991: dev mock has no auto-decide window to re-arm; the toast
        // click's fire-and-forget hop stays harmless the same way.
        async NotifyAskReattachForTab(_tabID, _id) {},
        async ResolvePromptForTab(tabID, promptID, _turnID, _runtimeEpoch, kind, answer) {
          await withMockTabScope(tabID, async () => {
            if (kind === "ask") return this.AnswerQuestion(promptID, answer.questions ?? []);
            if (kind === "approval") return this.Approve(promptID, Boolean(answer.allow), Boolean(answer.session), Boolean(answer.persist));
            if (kind === "plan") return this.ResolvePlanDecisionTab(tabID, promptID, (answer.action ?? "exit_plan") as "start_execution" | "revise_plan" | "exit_plan");
            if (kind === "recovery") return this.ResolveRecoveryTab(tabID, promptID, answer.action ?? "revise", answer.feedback ?? "");
            if (kind === "mcp") return this.AnswerMCPInteractionForTab(tabID, promptID, (answer.action ?? "cancel") as "accept" | "decline" | "cancel", answer.content ?? null);
            throw new Error(`unsupported prompt kind: ${kind}`);
          });
        },
        async ReplayPendingPrompts() {},
        async ReplayPendingPromptsForTab(_tabID) {},
        // tl1541 mock：dev shell 无后端 prompt 注册表，恒零放弃（同 PendingDecisionCardsForTab 先例）。
        async AcknowledgePendingPromptsForTab(_tabID) { return 0; },
        // 任务408 mock：无持久队列，恒空 + 撤回 no-op。
        async PendingDecisionCardsForTab(_tabID) { return []; },
        async WithdrawPendingCardForTab(_tabID, _promptID) {},
        async ConfirmAction(req) {
          void req;
          return false;
        },
        async SetPlanMode(on) {
          const active = mockTabs.find((tab) => tab.active);
          if (active) await this.SetModeForTab(active.id, modeWithPlan(normalizeMode(active.mode), on));
        },
        async SetMode(mode) {
          const active = mockTabs.find((tab) => tab.active);
          if (active) await this.SetModeForTab(active.id, mode);
        },
        async SetModeForTab(tabID, mode) {
          const nextMode = normalizeMode(mode);
          let nextToolApprovalMode: ToolApprovalMode | "" = "";
          mockTabs = mockTabs.map((tab) => {
            if (tab.id !== tabID) return tab;
            nextToolApprovalMode = mockToolApprovalModeAfterModeChange(tab.toolApprovalMode, nextMode);
            return {
              ...tab,
              mode: nextMode,
              collaborationMode: normalizeCollaborationMode(undefined, tab.goal, nextMode),
              toolApprovalMode: nextToolApprovalMode,
            };
          });
          return drainMockApprovalPreviews(nextToolApprovalMode);
        },
        async SetCollaborationMode(mode) {
          const active = mockTabs.find((tab) => tab.active);
          if (active) await this.SetCollaborationModeForTab(active.id, mode);
        },
        async SetCollaborationModeForTab(tabID, mode) {
          const next = normalizeCollaborationMode(mode);
          mockTabs = mockTabs.map((tab) => {
            if (tab.id !== tabID) return tab;
            const toolMode = normalizeToolApprovalMode(tab.toolApprovalMode, normalizeMode(tab.mode));
            // 任务 465 两维矩阵（镜像 Go 侧语义）：autopilot 档自动满足 yolo、
            // 保留 goal；第二维切换（plan/goal/normal）不动 autopilot 旗。
            if (next === "autopilot") {
              const plan = modeHasPlan(normalizeMode(tab.mode));
              return {
                ...tab,
                collaborationMode: plan ? "plan" : tab.goal ? "goal" : "autopilot",
                toolApprovalMode: "yolo" as ToolApprovalMode,
                autopilot: true,
                goal: tab.goal,
                mode: modeWithPlan(modeWithAutoApproveTools(normalizeMode(tab.mode), true), plan),
              };
            }
            return {
              ...tab,
              collaborationMode: next,
              goal: next === "normal" || next === "plan" ? "" : tab.goal,
              mode: modeWithPlan(modeWithAutoApproveTools(normalizeMode(tab.mode), toolMode === "yolo" || Boolean(tab.autopilot)), next === "plan"),
            };
          });
        },
        async SetToolApprovalMode(mode) {
          const active = mockTabs.find((tab) => tab.active);
          if (active) await this.SetToolApprovalModeForTab(active.id, mode);
        },
        async SetToolApprovalModeForTab(tabID, mode) {
          const next = normalizeToolApprovalMode(mode);
          settings.autoApproveTools = next === "yolo";
          settings.bypass = next === "yolo";
          mockTabs = mockTabs.map((tab) =>
            tab.id === tabID
              ? {
                  ...tab,
                  toolApprovalMode: next,
                  // 任务 465：325 反向联动——审批离开 yolo 即关 autopilot。
                  autopilot: tab.autopilot && next === "yolo",
                  mode: modeWithAutoApproveTools(normalizeMode(tab.mode), next === "yolo"),
                }
              : tab,
          );
          return drainMockApprovalPreviews(next);
        },
        async SetApprovalTierForTab(tabID, tier) {
          // 任务 595 四档单选：任一档一键直达；普通档在 autopilot 持有时同调用
          // 内离开 autopilot（yolo 档=普通 yolo），autopilot 档走 collaboration
          // 通道自动假设 yolo。
          if (String(tier).trim().toLowerCase() === "autopilot") {
            await this.SetCollaborationModeForTab(tabID, "autopilot");
            return [];
          }
          const next = normalizeToolApprovalMode(tier);
          return this.SetToolApprovalModeForTab(tabID, next).then((drained) => {
            mockTabs = mockTabs.map((tab) =>
              tab.id === tabID ? { ...tab, autopilot: false } : tab,
            );
            return drained;
          });
        },
        async SetComposerProfileForTab(tabID, collaborationMode, toolApprovalMode, goal) {
          const nextCollaboration = normalizeCollaborationMode(collaborationMode);
          const nextToolApproval = normalizeToolApprovalMode(toolApprovalMode);
          const nextGoal = goal.trim();
          settings.autoApproveTools = nextToolApproval === "yolo";
          settings.bypass = nextToolApproval === "yolo";
          mockTabs = mockTabs.map((tab) => {
            if (tab.id !== tabID) return tab;
            const plan = !nextGoal && nextCollaboration === "plan";
            // 任务 465：镜像 SetComposerProfileForTab 的 325 反向联动——
            // profile 审批离开 yolo 即关 autopilot（fail-closed）。
            const autopilot = tab.autopilot && nextToolApproval === "yolo";
            return {
              ...tab,
              collaborationMode: nextGoal ? "goal" : plan ? "plan" : "normal",
              toolApprovalMode: nextToolApproval,
              autopilot,
              goal: nextGoal,
              goalStatus: nextGoal ? "running" : "stopped",
              mode: modeWithAutoApproveTools(modeWithPlan(normalizeMode(tab.mode), plan), nextToolApproval === "yolo"),
            };
          });
          return drainMockApprovalPreviews(nextToolApproval);
        },
        async SetGoal(goal) {
          const active = mockTabs.find((tab) => tab.active);
          if (active) await this.SetGoalForTab(active.id, goal);
        },
        async SetGoalForTab(tabID, goal) {
          const nextGoal = goal.trim();
          mockTabs = mockTabs.map((tab) =>
            tab.id === tabID
              ? {
                  ...tab,
                  goal: nextGoal,
                  goalStatus: nextGoal ? "running" : "stopped",
                  collaborationMode: nextGoal ? "goal" : "normal",
                  mode: modeWithPlan(normalizeMode(tab.mode), false),
                }
              : tab,
          );
        },
        async ResumeGoalForTab(tabID) {
          let resumed = false;
          mockTabs = mockTabs.map((tab) => {
            if (tab.id !== tabID || !tab.goal || tab.goalStatus === "complete") return tab;
            resumed = true;
            return { ...tab, goalStatus: "running", collaborationMode: "goal", goalRuntime: undefined };
          });
          return resumed;
        },
        async PauseGoalForTab(tabID) {
          let paused = false;
          mockTabs = mockTabs.map((tab) => {
            if (tab.id !== tabID || !tab.goal || tab.goalStatus !== "running") return tab;
            paused = true;
            return { ...tab, goalStatus: "blocked", goalRuntime: undefined };
          });
          return paused;
        },
        async ClearGoal() {
          await this.SetGoal("");
        },
        async ClearGoalForTab(tabID) {
          await this.SetGoalForTab(tabID, "");
        },
        async Compact() {},
        async CompactForTab() {},
        async CompactForTabWithFocus() {},
        async NewSession() {},
        async NewSessionForTab() {},
        async ClearSession() { return { sessionPath: "", sessionGeneration: 0 }; },
        async ClearSessionForTab() { return { sessionPath: "", sessionGeneration: 0 }; },
        async ClearSessionCost() {},
        async ClearSessionCostForTab() {},
    async Checkpoints() {
      return [
        { turn: 0, prompt: "你好呀", files: ["src/App.tsx"], fileCount: 1, turnFileCount: 1, time: Date.now() - 30_000, canCode: true, canConversation: true },
      ];
    },
    async CheckpointsForTab() {
      return this.Checkpoints();
    },
    async UnfiledInputs() {
      return [];
    },
    async UnfiledInputsForTab() {
      return [];
    },
    async Rewind() {},
    async RewindForTab() {},
    async PreviewRewindForTab() {
      return { ok: true, canFiles: true, canConversation: true, planId: "mock", fileCount: 0 };
    },
    async CommitRewindForTab() {
      return { ok: true, undoAvailable: true, transactionId: "mock-tx" };
    },
    async EditAndResendForTab() {
      return { ok: true, branch: "mock-branch" };
    },
    async UndoRewindForTab() {
      return { ok: true, undoAvailable: false };
    },
    async PreviewWorkspaceFileRevertForTab(_tabID, path) {
      return { ok: true, canFiles: true, path, planId: "mock-file" };
    },
    async CommitWorkspaceFileRevertForTab() {
      return { ok: true, undoAvailable: true, transactionId: "mock-file-tx" };
    },
    ...makeMockForkBindings(
      () => mockTabs,
      (tabs) => { mockTabs = tabs; },
      t("rewind.fork"),
    ),
    async SummarizeFrom() {},
    async SummarizeFromForTab() {},
    async SummarizeUpTo() {},
    async SummarizeUpToForTab() {},
    async RewriteDraftForTab(_tabID: string, draft: string) {
      // 浏览器 mock：原样回显，测试与 web 预览都能看到"改写生效"链路。
      return draft;
    },
        async History() {
          return [];
        },
        async HistoryForTab(tabID?: string) {
          const tab = mockTabs.find((item) => item.id === tabID) ?? mockTabs.find((item) => item.active);
          if (tab?.topicId) {
            queueMockTopicRuntime(tab);
            if (benchFixturesPromise) {
              const fixtures = await benchFixturesPromise;
              const history = fixtures.benchTopicHistory(tab.topicId);
              if (history) return history;
            }
            return mockTopicHistory(tab.topicId);
          }
          return this.History();
        },
        async HistoryPage(beforeTurn = 0, limit = 60) {
          return mockHistoryPage(await this.History(), beforeTurn, limit);
        },
        async HistoryPageForTab(tabID: string, beforeTurn = 0, limit = 60) {
          return mockHistoryPage(await this.HistoryForTab(tabID), beforeTurn, limit);
        },
        async HistoryCheckpointTurnsForTab(tabID: string) {
          const turns: number[] = [];
          for (const message of await this.HistoryForTab(tabID)) {
            if (message.role !== "user") continue;
            turns.push(message.checkpointTurn ?? turns.length);
          }
          return turns;
        },
        async HistorySliceForTab(tabID: string, req: HistorySliceRequest) {
          return mockHistorySlice(tabID, await this.HistoryForTab(tabID), req, benchMock, benchStaleMeta ? benchMetaRevision : 0);
        },
        async HistoryLoadPhase(_tabID: string) {
          return "";
        },
        async HistoryContentForTab(tabID: string, ref: HistoryContentRef, chunkIndex: number): Promise<HistoryContentChunk> {
          const out: HistoryContentChunk = { entryId: ref.entryId, field: ref.field, chunk: Math.max(0, chunkIndex), chunks: 1, data: "", done: true, stale: false };
          const match = /:m(\d+):o\d+$/.exec(ref.entryId);
          if (!match) return out;
          const messages = await this.HistoryForTab(tabID);
          const message = messages[Number(match[1])];
          if (benchMock && message?.content?.includes("ASYNC LAYOUT EXPANSION COMPLETE")) await delay((await benchFixturesPromise)!.benchHydrationDelay());
          // Storm fixture: pace ref resolutions deterministically by entry
          // index so opening the session produces a seconds-long patch storm
          // instead of a single burst (#8657).
          if (benchMock && (message?.content?.includes("BENCH STORM HYDRATION RESOLVED") || message?.reasoning?.includes("BENCH STORM HYDRATION RESOLVED"))) {
            await delay(50 + (Number(match[1]) % 24) * 120);
          }
          if (!message) return { ...out, stale: true };
          out.data = mockHistoryContentField(message, ref);
          out.chunks = 1;
          return out;
        },
    async ListSessions() {
      return sessions.map((s) => ({ ...s }));
    },
    async ListSessionsForTab() {
      return sessions.map((s) => ({ ...s }));
    },
    async SessionTailExcerpts(_sessionPath: string) {
      // Mock sessions have no real transcript behind them: no excerpts, the
      // card falls back to the native title exactly like an unreadable file.
      return [];
    },
    async SessionTailAgentReply(_sessionPath: string) {
      // Same mock contract: no transcript, no closing reply.
      return "";
    },
    ...makeMockHistoryCatalogBindings(sessions),
    async ListTrashedSessions() {
      return trashedSessions.map((s) => ({ ...s }));
    },
    async ResumeSession(path: string) {
      sessions.forEach((s) => {
        s.current = s.path === path;
        s.open = s.open || s.path === path;
      });
      return [
        { role: "user", content: `(mock) resumed ${path}` },
        { role: "assistant", content: "This is a mock resumed transcript — the real one comes from the kernel." },
      ];
    },
    async ResumeSessionForTab(_tabID: string, path: string) {
      return this.ResumeSession(path);
    },
    async ResumeSessionPage(path: string, limit = 60) {
	      return mockHistoryPage(await this.ResumeSession(path), 0, limit);
	    },
	    async ResumeSessionPageForTab(_tabID: string, path: string, limit = 60) {
	      return this.ResumeSessionPage(path, limit);
	    },
	    async OpenChannelSessionForTab(tabID: string, path: string) {
	      mockTabs = mockTabs.map((tab) => tab.id === tabID ? { ...tab, sessionPath: path, readOnly: true } : tab);
	      return this.ResumeSession(path);
	    },
	    async OpenChannelSessionPageForTab(tabID: string, path: string, limit = 60) {
	      return mockHistoryPage(await this.OpenChannelSessionForTab(tabID, path), 0, limit);
	    },
	    async QuerySessionTakeover(_tabId: string) {
      return { available: false, reason: "mock" } as import("./types").SessionTakeoverView;
    },
    async TakeoverSession(_tabId: string, _mode: "wait" | "interrupt") {},
    async PreviewSession(path: string) {
      const s = sessions.find((x) => x.path === path) ?? trashedSessions.find((x) => x.path === path);
      return [
        { role: "user", content: s?.preview || `(mock) preview ${path}` },
        { role: "phase", content: "Preparing read-only preview" },
        {
          role: "assistant",
          content: "This is a read-only mock preview. The active conversation is unchanged.",
          reasoning: "Preview reads the saved session without resuming it.",
        },
        { role: "notice", level: "info", content: "Preview mode keeps the active conversation untouched." },
        { role: "compaction", content: "", trigger: "manual", messages: 3, summary: "Mock preview preserved the latest task, tool result, and answer summary." },
      ];
    },
    // Task 447 capsule: browser dev mock has no persisted sub-agent store,
    // so the ended-sub-agents directory is always empty here.
    async ListSubagentsByParent() {
      return [];
    },
    async ReadSubagentSession(_sessionPath: string, ref: string) {
      return [
        { role: "user", content: `(mock) sub-agent ${ref} transcript` },
        { role: "assistant", content: "Mock transcript: the browser preview has no persisted sub-agent files." },
      ];
    },
    // Task 558 capsule: the browser dev mock has no persisted sub-agent
    // records, so the delete surface is a silent no-op here.
    async DeleteSubagentRecord() {},
    async ClearEndedSubagents() {
      return 0;
    },
    // 任务616 capsule: the browser dev mock has no mailbox either — every
    // send reports disabled so the composer renders the switch-off notice.
    async SendSubagentMessage() {
      return { messageId: "", disposition: "disabled" };
    },
    // tl1447: dev mock——无运行句柄，回 parked（排队语义），不谎报 steered。
    async ContinueSubagentForSession() {
      return { messageId: "", disposition: "parked" };
    },
    async DeleteSession(path: string) {
      const i = sessions.findIndex((s) => s.path === path);
      if (i >= 0) {
        const [s] = sessions.splice(i, 1);
        trashedSessions.unshift({
          ...s,
          current: false,
          open: false,
          path: s.path.replace("/mock/sessions/", "/mock/sessions/.trash/"),
          deletedAt: Date.now(),
        });
      }
    },
    async DeleteRecoveryCopy(path: string) {
      return this.DeleteSession(path);
    },
    // 任务 1064：dev mock 里「删除分支」与删除副本同义——mock 没有回收站可言，
    // 两个入口都从列表里摘掉该会话即可。
    async DeleteRecoveryBranch(path: string) {
      return this.DeleteSession(path);
    },
    async DeleteSessionVersionHead() {},
    async ClearSessionMergeHistory(_mainPath: string) {
      // mock: the browser-dev meta sidecars do not exist; nothing to reset.
    },
    // 任务 1368：dev mock 里整对话删除与删会话同义（mock 无回收站），回执
    // 报「主线已入回收站 + 副本数 0」——mock 组没有真副本文件。
    async DeleteConversationWithCopies(mainPath: string) {
      await this.DeleteSession(mainPath);
      return { mainTrashed: true, copiesArchived: 0 };
    },
    async GetRecoveryLineage(key) {
      const topic = findMockTopic(key.topicId);
      return {
        groupId: key.topicId,
        state: topic?.recoveryState ?? "normal",
        branchCount: topic?.recoveryBranchCount ?? 0,
        unresolved: topic?.recoveryUnresolvedCount ?? 0,
        cleanupEligible: topic?.recoveryCleanupEligibleCount ?? 0,
        members: [],
      };
    },
    async GetSessionVersionState(key) {
      const lineage = await this.GetRecoveryLineage(key);
      return { conversationId: key.topicId, canContinue: true, requiresChoice: lineage.state === "diverged" && lineage.unresolved > 0, lineage };
    },
    async SetActiveSessionVersion() {},
    // 任务 1065：dev mock 的合成是一次性的假读数——mock 没有真实分支可折，
    // 报告空 items 让面板走「无可合成」分支，不假装成功。
    async SynthesizeSessionHeads(mainPath: string): Promise<HeadSynthesisReport> {
      return {
        mainPath,
        promoted: false,
        trashed: [],
        items: [],
        afterMessages: 0,
        afterTurns: 0,
        skipped: [],
      };
    },
    async RetrySessionRecovery() {},
    async ReconcileRecoveryVersions() {},
    async ChooseRecoveryBranch() {},
    async RenameSessionHead() {},
    async CleanRecoveryLineage(request) {
      const topic = findMockTopic(request.topicId);
      const eligible = topic?.recoveryCleanupEligibleCount ?? 0;
      if (request.apply && topic) topic.recoveryCleanupEligibleCount = 0;
      return { eligible, moved: request.apply ? eligible : 0, busy: 0, kept: 0, dryRun: !request.apply, items: [] };
    },
    async RestoreSession(path: string) {
      const i = trashedSessions.findIndex((s) => s.path === path);
      if (i >= 0) {
        const [s] = trashedSessions.splice(i, 1);
        sessions.unshift({
          ...s,
          path: s.path.replace("/mock/sessions/.trash/", "/mock/sessions/"),
          deletedAt: undefined,
        });
      }
    },
    async PurgeTrashedSession(path: string) {
      const i = trashedSessions.findIndex((s) => s.path === path);
      if (i >= 0) trashedSessions.splice(i, 1);
    },
    async PurgeRecoveryCopy(path: string) {
      return this.PurgeTrashedSession(path);
    },
    async RenameSession(path: string, title: string) {
      const s = sessions.find((x) => x.path === path);
      if (s) s.title = title.trim() || undefined;
    },
	    async ScanPromptHistory(nonce: string) {
	      // Dev mock returns a static set of sample prompts for UI development.
	      const entries: PromptHistoryEntry[] = [
	        { text: "Explain the architecture of this project", at: Date.now() - 60000, sessionPath: "/mock/sessions/arch.jsonl", turn: 0 },
	        { text: "Fix the login button styling", at: Date.now() - 120000, sessionPath: "/mock/sessions/arch.jsonl", turn: 1 },
	        { text: "What is the capital of France?", at: Date.now() - 300000, sessionPath: "/mock/sessions/general.jsonl", turn: 0 },
	      ];
	      return { entries, nonce: "mock-" + nonce, olderCursor: "", hasOlder: false };
	    },
    async ListWorkspaces() {
      return mockProjectTree
        .filter((node) => node.kind === "project" && node.root)
        .map((node) => ({
          path: node.root!,
          name: node.label || baseName(node.root!),
          current: node.root === cwd,
        }));
    },
    async PickWorkspace() {
      // Browser dev has no native dialog; simulate picking a folder and re-root so
      // the topbar folder chip visibly changes.
      return mockSwitchWorkspace(cwd.endsWith("another-project") ? "~/projects/reasonix" : "~/projects/another-project");
    },
    async SwitchWorkspace(path: string) {
      return mockSwitchWorkspace(path);
    },
    async RemoveWorkspace(path: string) {
      workspaces = workspaces.filter((p) => p !== path);
      const index = mockProjectTree.findIndex((node) => node.root === path);
      if (index >= 0) mockProjectTree.splice(index, 1);
    },
        async ContextUsage() {
          return {
            used: 42124,
            window: 128000,
            sessionTokens: 34479,
            compactRatio: 0.8,
            sessionCost: 0.1287,
            sessionCurrency: "CNY",
            sessionCostQuote: {
              original: { amount: "0.1287", currency: "CNY" },
              selected: { amount: "0.1287", currency: "CNY" },
              estimated: true,
              costComplete: true,
              displayComplete: true,
              complete: true,
              displayStatus: "matched",
              aggregateMode: "single_currency",
              rateBand: "mixed",
            },
          };
        },
        async ContextUsageForTab() {
          return this.ContextUsage();
        },
        async CompactionStateForTab() {
          // Browser dev mock has no compaction pass; nothing to reconcile.
          return { running: false, trigger: "", pass: 0, tokens: 0, tokensPerSec: 0, done: 0, total: 0 };
        },
        async Balance() {
      // Mirror the active mock provider: deepseek-flash carries a balance_url.
      const p = settings.providers.find((x) => x.name === settings.defaultModel);
      if (!p?.balanceUrl) return { available: false, display: "" };
          return { available: true, display: "¥128.50" };
        },
        async BalanceForTab() {
          return this.Balance();
        },
        async UsageStats() {
          // Browser dev mock has no stats files; the panel does not consume
          // provider aggregates, so keep this initial-bundle fallback lean.
          return { from: "", to: "", tokens: 0, requests: 0, turns: 0, cacheHit: 0, cacheMiss: 0, activeDays: 0, topModel: "", daily: [], models: [] } as unknown as UsageStatsRange;
        },
        async Jobs() {
          return []; // browser dev mock has no background jobs
        },
        async JobsForTab() {
          return this.Jobs();
        },
        async CancelJob() {
          return false;
        },
        async CancelJobForTab(_tabID, jobID) {
          return this.CancelJob(jobID);
        },
        async CancelJobsForTab(_tabID, jobIDs) {
          return { cancelled: [], notRunning: [...jobIDs] };
        },
        async JobOutputForTab() {
          // Browser dev mock has no background jobs: report the job as gone so
          // the output detail closes quietly instead of showing a fake log.
          return { text: "", status: "done", found: false };
        },
        async CancelSubagentForTab() {
          return false; // browser dev mock has no live sub-agent runs
        },
        async ActiveWorkForTab() {
          return { running: false, pendingPrompt: false, cancellable: false, jobs: [] };
        },
        async BackgroundRuntimes() {
          return [];
        },
        async RunningSubagents() {
          return []; // browser dev mock has no live sub-agent runs
        },
        async RevealBackgroundRuntime() {
          throw new Error("background runtime is unavailable in browser preview");
        },
        async WorkspaceConflictForTab() {
          return {
            state: "none", ownerWork: { running: false, pendingPrompt: false, cancellable: false, jobs: [] },
            canReveal: false, canCreateWorktree: false,
          };
        },
        async RevealWorkspaceWriterForTab() {
          throw new Error("workspace writer is unavailable in browser preview");
        },
        async CloseTabWithPolicy(tabID) {
          return this.CloseTab(tabID);
        },
        async ToolResultForTab() {
          return null;
        },
        async Meta() {
          const active = mockTabs.find((tab) => tab.active) ?? mockTabs[0];
          const toolApprovalMode = normalizeToolApprovalMode(active?.toolApprovalMode, active ? normalizeMode(active.mode) : "normal", settings.autoApproveTools);
          const autoApproveTools = toolApprovalMode === "yolo";
          const collaborationMode = normalizeCollaborationMode(active?.collaborationMode, active?.goal, active ? normalizeMode(active.mode) : "normal");
          const workspacePath = active?.workspacePath || active?.workspaceRoot || active?.cwd || cwd;
          return {
            label: active?.label ?? "DeepSeek-R1",
            ready: active?.ready ?? true,
            eventChannel: EVENT_CHANNEL,
            cwd: active?.cwd || cwd,
            workspaceRoot: active?.workspaceRoot || workspacePath,
            workspaceName: active?.workspaceName,
            workspacePath,
            sandboxPath: settings.sandbox.workspaceRoot,
            gitBranch: active?.gitBranch || (active?.scope === "project" ? "main" : ""),
            imageInputEnabled: true,
            autoApproveTools,
            bypass: autoApproveTools,
            collaborationMode,
            toolApprovalMode,
            autopilot: Boolean(active?.autopilot),
            goal: active?.goal ?? "",
            goalStatus: active?.goalStatus ?? (active?.goal ? "running" : "stopped"),
          };
        }, async DismissTodoBatchForTab() {},
        async MetaForTab(tabID) {
          const tab = mockTabs.find((item) => item.id === tabID) ?? mockTabs.find((item) => item.active) ?? mockTabs[0];
          const toolApprovalMode = normalizeToolApprovalMode(tab?.toolApprovalMode, tab ? normalizeMode(tab.mode) : "normal", settings.autoApproveTools);
          const autoApproveTools = toolApprovalMode === "yolo";
          const collaborationMode = normalizeCollaborationMode(tab?.collaborationMode, tab?.goal, tab ? normalizeMode(tab.mode) : "normal");
          const workspacePath = tab?.workspacePath || tab?.workspaceRoot || tab?.cwd || cwd;
          return {
            label: tab?.label ?? "DeepSeek-R1",
            ready: tab?.ready ?? true,
            eventChannel: EVENT_CHANNEL,
            ...(benchStaleMeta ? { sessionRevision: ++benchMetaRevision, sessionDigest: "bench-stale" } : {}),
            cwd: tab?.cwd || cwd,
            workspaceRoot: tab?.workspaceRoot || workspacePath,
            workspaceName: tab?.workspaceName,
            workspacePath,
            sandboxPath: settings.sandbox.workspaceRoot,
            gitBranch: tab?.gitBranch || (tab?.scope === "project" ? "main" : ""),
            autoApproveTools,
            bypass: autoApproveTools,
            collaborationMode,
            toolApprovalMode,
            autopilot: Boolean(tab?.autopilot),
            goal: tab?.goal ?? "",
            goalStatus: tab?.goalStatus ?? (tab?.goal ? "running" : "stopped"),
          };
        },
    async Commands() {
      const commands: CommandInfo[] = [
        { name: "new", description: "start new session; save transcript", kind: "builtin" as const, group: "actions" },
        { name: "clear", description: "discard current context", kind: "builtin" as const, group: "actions" },
        { name: "compact", description: "compact context [focus]", kind: "builtin" as const, group: "actions" },
        { name: "model", description: "Switch model", kind: "builtin" as const, group: "actions" },
        { name: "effort", description: "Set reasoning effort", kind: "builtin" as const, group: "actions" },
        { name: "skill", description: "List skills", kind: "builtin" as const, group: "skills" },
        { name: "mcp", description: "Manage MCP servers", kind: "builtin" as const, group: "integrations" },
        { name: "plugins", description: "Manage plugin packages", kind: "builtin" as const, group: "integrations" },
        { name: "review", description: "Review the staged diff", hint: "[focus]", kind: "custom" as const, group: "skills" },
      ];
      const seen = new Set(commands.map((command) => command.name));
      for (const skill of capSkills) {
        if (skill.enabled === false) continue;
        const name = (skill.invocation || `/${skill.name}`).replace(/^\/+/, "");
        if (!name || seen.has(name)) continue;
        seen.add(name);
        commands.push({
          name,
          description: skill.description,
          kind: skill.runAs === "subagent" ? "subagent" : "skill",
          group: skill.runAs === "subagent" ? "subagents" : "skills",
          color: skill.color,
        });
      }
      return commands;
    },
    async Capabilities() {
      return {
        servers: capServers.map((s) => ({ ...s })),
        skills: capSkills.map((s) => ({ ...s })),
        skillRoots: capSkillRoots.map((s) => ({ ...s })),
        plugins: capPlugins.map((p) => ({ ...p })),
      };
    },
    async MCPServers() {
      return capServers.map((s) => ({ ...s }));
    },
    async MCPCapabilityMatrix() {
      return { views: [], hostProfile: "desktop-apps-2026-01-26-v1" };
    },
    async MCPMarketplace(query: string) {
      const servers = [
        {
          name: "io.modelcontextprotocol/server-filesystem",
          suggestedName: "server-filesystem",
          title: "Filesystem",
          description: "Secure file operations through MCP.",
          version: "1.0.0",
          installable: true,
          transport: "stdio",
          command: "npx",
          args: ["-y", "@modelcontextprotocol/server-filesystem@1.0.0"],
        },
        {
          name: "io.example/manual",
          suggestedName: "manual",
          title: "Manual setup example",
          description: "Requires an API key before installation.",
          version: "1.0.0",
          installable: false,
          unavailableReason: "package requires environment variables or arguments",
          args: [],
        },
      ];
      const normalized = query.trim().toLowerCase();
      return {
        servers: normalized ? servers.filter((entry) => [entry.name, entry.title, entry.description].join(" ").toLowerCase().includes(normalized)) : servers,
        cached: false,
      } as MCPMarketplaceView;
    },
    async MCPMarketplaceResolve(registryName: string) {
      const result = await this.MCPMarketplace(registryName);
      const entry = result.servers.find((candidate) => candidate.name.toLowerCase() === registryName.trim().toLowerCase());
      if (!entry) throw new Error(`MCP Registry has no server named ${JSON.stringify(registryName)}`);
      return entry;
    },
    async SkillsSettings() {
      return {
        skills: capSkills.map((s) => ({ ...s })),
        skillRoots: capSkillRoots.map((s) => ({ ...s })),
        allowImplicitInvocation: true,
      };
    },
    async AgentImportScan(): Promise<AgentImportScanView> {
      // tl1422 browser mock: one detected source plus one undetected, so the
      // panel's empty/badge states stay visible outside the desktop shell.
      return {
        sources: [
          { tool: "claude", detected: true, items: 1, paths: { command: "~/.claude/commands", skill: "~/.claude/skills", mcp: "~/.claude.json" } },
          { tool: "codex", detected: true, items: 1, paths: { mcp: "~/.codex/config.toml" } },
          { tool: "opencode", detected: false, note: "not detected", items: 0 },
        ],
        items: [
          {
            id: "claude:command:review",
            tool: "claude",
            kind: "command",
            name: "review",
            description: "Review code",
            sourcePath: "~/.claude/commands/review.md",
            preview: ["---", "description: Review code", "---", "", "Review $ARGUMENTS."].join("\n"),
            conflict: false,
            nativelyActive: true,
            recommended: true,
          },
          {
            id: "codex:mcp:codegraph",
            tool: "codex",
            kind: "mcp",
            name: "codegraph",
            description: "codegraph serve --mcp",
            preview: ['{', '  "name": "codegraph",', '  "command": "codegraph",', '  "args": [ "serve", "--mcp" ]', '}'].join("\n"),
            conflict: false,
            nativelyActive: false,
            recommended: true,
          },
        ],
      };
    },
    async AgentImportImport(requests: AgentImportRequestView[]) {
      return {
        imported: requests.length,
        skipped: 0,
        failed: 0,
        items: requests.map((r) => ({ id: r.id, tool: r.id.split(":")[0] ?? "", kind: r.id.split(":")[1] ?? "", name: r.id.split(":").slice(2).join(":"), status: "imported" as const })),
        skillsRefreshed: true,
        commandsReloaded: true,
      };
    },
    async RuntimeDoctor() {
      return {
        text: "runtime status: mock\nrecoverability: clean=true irreversible=false\nresume: allow=true cleanRollback=true\n",
        publishedGeneration: 0,
        allowResume: true,
        cleanRollback: true,
        hasIrreversible: false,
        noOpRebuilds: 0,
        fullRebuilds: 0,
        subgraphRebuilds: 0,
        staleDrops: 0,
        admissionRejected: 0, runtimeOwnerFallbacks: 0,
      };
    },
    async CapabilityDiagnostics(includeSessionRuntime: boolean) {
      const report: CapabilityDiagnosticsReport = {
        schema_version: 1,
        root: "<workspace>",
        live: false,
        summary: {
          errors: 0,
          warnings: 1,
          infos: includeSessionRuntime ? 1 : 0,
          instructions: 1,
          skills: capSkills.length,
          commands: 0,
          hooks: 0,
          plugins: capPlugins.length,
          mcp_servers: capServers.length,
        },
        instructions: { docs: [{ path: "<workspace>/AGENTS.md", scope: "project", directory: "<workspace>", depth: 0, order: 1 }] },
        skills: {
          roots: [{ path: "<workspace>/.reasonix/skills", scope: "project", status: "ok" }],
          entries: capSkills.map((s) => ({
            name: s.name,
            description: s.description,
            scope: s.scope,
            path: "(mock)",
            status: "winner",
            run_as: s.runAs,
          })),
          winners: capSkills.length,
          shadowed: 0,
        },
        commands: { roots: [], entries: [], winners: 0, shadowed: 0 },
        hooks: { trusted_project: true, project_defines_hooks: false, sources: [], entries: [] },
        plugins: {
          packages: capPlugins.map((p) => ({
            name: p.name,
            enabled: p.enabled,
            root: p.root || "<external>/plugin",
            skills: p.skills ?? 0,
            commands: 0,
            hooks: p.hooks ?? 0,
            mcp_servers: p.mcpServers ?? 0,
            status: p.enabled ? "ok" : "disabled",
          })),
        },
        mcp: {
          servers: capServers.map((s) => ({
            name: s.name,
            transport: s.transport || "stdio",
            start_intent: s.startIntent === "off" ? "off" : "automatic",
            source: "toml",
            runtime_status: includeSessionRuntime ? s.status || "connected" : undefined,
            tool_count: s.tools,
            env_keys: s.envKeys ?? [],
            header_keys: s.headerKeys ?? [],
          })),
        },
        issues: [
          {
            severity: "warning",
            code: "skill.missing_description",
            subsystem: "skills",
            name: "example",
            message: "mock warning for browser harness",
            remediation: "Add a description frontmatter field",
            settings_tab: "skills",
          },
          ...(includeSessionRuntime
            ? [{
                severity: "info" as const,
                code: "mcp.runtime_unavailable",
                subsystem: "mcp",
                message: "browser mock has no live Host; runtime fields are synthetic",
                settings_tab: "mcp",
              }]
            : []),
        ],
      };
      return JSON.parse(JSON.stringify(report)) as CapabilityDiagnosticsReport;
    },
    async Plugins() {
      return capPlugins.map((p) => ({ ...p }));
    },
    async PlanPluginInstall(source: string, options: PluginInstallOptions) {
      const name = options.name || source.split("/").filter(Boolean).pop()?.replace(/\.git$/, "") || "plugin";
      return JSON.stringify({
        ok: true,
        status: "planned",
        kind: "plugin",
        actions: [{ kind: "plugin", action: "install_plugin_package", name, source, status: "planned" }],
      });
    },
    async InstallPlugin(source: string, options: PluginInstallOptions) {
      const name = options.name || source.split("/").filter(Boolean).pop()?.replace(/\.git$/, "") || "plugin";
      const existing = capPlugins.findIndex((p) => p.name === name);
      const view: PluginView = {
        name,
        version: "dev",
        description: "Mock plugin",
        source,
        root: `~/.reasonix/plugins/${name}`,
        manifestKind: "reasonix",
        enabled: true,
        skills: 1,
        hooks: 0,
        mcpServers: 0,
        skillDetails: [{ name: "plan", description: "Plan work before implementation", invocation: "/plan", runAs: "inline" }],
      };
      if (existing >= 0) capPlugins[existing] = view;
      else capPlugins.push(view);
      return JSON.stringify({ ok: true, status: "done", kind: "plugin", actions: [{ kind: "plugin", name }] });
    },
    async RemovePlugin(name: string) {
      capPlugins = capPlugins.filter((p) => p.name !== name);
    },
    async SetPluginEnabled(name: string, enabled: boolean) {
      capPlugins = capPlugins.map((p) => p.name === name ? { ...p, enabled } : p);
    },
    async UpdatePlugin(name: string) {
      capPlugins = capPlugins.map((p) => p.name === name ? { ...p, version: p.version || "dev" } : p);
      return JSON.stringify({ ok: true, status: "done", kind: "plugin", name });
    },
    async PluginDoctor(name: string) {
      return capPlugins.find((p) => p.name === name) || {
        name,
        root: "",
        enabled: false,
        skills: 0,
        hooks: 0,
        mcpServers: 0,
        error: "plugin is not installed",
      };
    },
    async InstallMCPServer(input: MCPServerInput) {
      const tools = input.transport === "stdio" ? 3 : 5;
      capServers.push({
        name: input.name,
        transport: input.transport,
        status: "connected",
        configured: true,
        autoStart: true,
        tier: "background",
        command: input.command,
        args: input.args,
        url: input.url,
        envKeys: input.env ? Object.keys(input.env).sort() : undefined,
        headerKeys: input.headers ? Object.keys(input.headers).sort() : undefined,
        tools,
        prompts: 0,
        resources: 0,
        toolList: Array.from({ length: tools }, (_, i) => ({
          name: `${input.name}_tool_${i + 1}`,
          description: `Mock tool ${i + 1} exposed by ${input.name}.`,
        })),
      });
      return { name: input.name, state: "ready" as const, toolCount: tools, action: "none" as const, message: `${input.name} is ready` };
    },
    async UpdateMCPServer(name: string, input: MCPServerInput) {
      capServers = capServers.map((s) => {
        if (s.name !== name) return s;
        const connected = s.status === "connected" || s.status === "failed" || s.autoStart !== false;
        const nextStatus = s.status === "disabled" ? "disabled" : connected ? "connected" : "deferred";
        const nextTools = nextStatus === "connected" ? s.tools || (input.transport === "stdio" ? 3 : 5) : 0;
        return {
          ...s,
          transport: input.transport,
          status: nextStatus,
          command: input.transport === "stdio" ? input.command : "",
          args: input.transport === "stdio" ? input.args : [],
          url: input.transport === "stdio" ? "" : input.url,
          envKeys: input.env ? Object.keys(input.env).sort() : s.envKeys,
          headerKeys: input.headers ? Object.keys(input.headers).sort() : s.headerKeys,
          tools: nextTools,
          error: undefined,
          authStatus: nextStatus !== "connected" && input.transport !== "stdio" ? "possible" : undefined,
          authUrl: nextStatus !== "connected" && input.transport !== "stdio" ? input.url : undefined,
        };
      });
    },
    async RemoveMCPServer(name: string) {
      capServers = capServers.filter((s) => s.name !== name);
    },
    async AuthenticateMCPServer(name: string) {
      capServers = capServers.map((s) => s.name === name
        ? { ...s, status: "connected", runtimeState: "ready", tools: s.tools || 4, error: undefined, authStatus: "none", authUrl: undefined }
        : s);
    },
    async ReconnectMCPServer(name: string) {
      capServers = capServers.map((s) =>
        s.name === name
          ? { ...s, status: "initializing", error: undefined, authStatus: undefined, authUrl: undefined }
          : s,
      );
      await new Promise((r) => setTimeout(r, 400));
      capServers = capServers.map((s) =>
        s.name === name ? { ...s, status: "connected", tools: s.tools || 4 } : s,
      );
    },
    async ClearMCPServerAuthentication(name: string) {
      capServers = capServers.map((s) =>
        s.name === name
          ? {
              ...s,
              status: s.autoStart === false ? "disabled" : "initializing",
              tools: 0,
              error: undefined,
              authStatus: s.transport !== "stdio" ? "possible" : undefined,
              authUrl: s.transport !== "stdio" ? s.url : undefined,
              authConfigured: undefined,
            }
          : s,
      );
    },
    async PickSkillFolder() {
      return "~/my-skills";
    },
    async PickPluginFolder() {
      return "~/plugins/superpowers";
    },
    async AddSkillPath(path: string) {
      const dir = path.trim() || "~/my-skills";
      if (!capSkillRoots.some((r) => r.scope === "custom" && r.dir === dir)) {
        capSkillRoots.push({
          dir,
          scope: "custom",
          priority: capSkillRoots.length + 1,
          status: "ok",
          enabled: true,
          configured: true,
          removable: true,
          skills: 1,
          skillItems: [{ name: "local-dev", description: "Local custom development workflow", scope: "custom", runAs: "inline" }],
        });
      }
      if (!capSkills.some((s) => s.name === "local-dev")) {
        capSkills.push({ name: "local-dev", description: "Local custom development workflow", scope: "custom", runAs: "inline", enabled: true });
      }
    },
    async RemoveSkillPath(path: string) {
      capSkillRoots = capSkillRoots.filter((r) => r.dir !== path);
      if (!capSkillRoots.some((r) => r.scope === "custom")) {
        const idx = capSkills.findIndex((s) => s.name === "local-dev");
        if (idx >= 0) capSkills.splice(idx, 1);
      }
    },
    async SetSkillPathEnabled(path: string, enabled: boolean) {
      const root = capSkillRoots.find((r) => r.dir === path);
      if (root) {
        root.enabled = enabled;
        root.status = enabled ? "ok" : "disabled";
        root.skills = enabled ? (root.skillItems?.length ?? 0) : 0;
      }
    },
    async RefreshSkills() {},
    async ReloadCommands() {},
    async SetSkillEnabled(name: string, enabled: boolean) {
      const skill = capSkills.find((s) => s.name === name);
      if (skill) skill.enabled = enabled;
    },
    async SetSkillImplicitInvocation(_enabled: boolean) {},
    async AvailableSubagentTools() {
      return [
        { name: "read_file", description: "Read a file's contents", readOnlyHint: true },
        { name: "ls", description: "List a directory", readOnlyHint: true },
        { name: "glob", description: "Find files by name pattern", readOnlyHint: true },
        { name: "grep", description: "Search file contents", readOnlyHint: true },
        { name: "code_index", description: "Look up symbol definitions and file outlines", readOnlyHint: true },
        { name: "edit_file", description: "Edit an existing file" },
        { name: "write_file", description: "Write a new file" },
        { name: "bash", description: "Run a shell command" },
        { name: "web_fetch", description: "Fetch a URL" },
      ];
    },
    async CreateSubagentProfile(input: SubagentProfileInput) {
      const name = input.name.trim();
      const builtinNames = ["init", "explore", "research", "install-capability", "review", "security-review", "test"];
      if (builtinNames.includes(name)) throw new Error(`"${name}" is a built-in subagent name and cannot be reused`);
      if (capSkills.some((s) => s.name === name)) throw new Error(`"${name}" already exists`);
      capSkills.push({
        name, description: input.description, scope: input.scope === "project" ? "project" : "global",
        runAs: "subagent", enabled: true, model: input.model, effort: input.effort,
        allowedTools: input.allowedTools, color: input.color, invocation: `/${name}`, invocationMode: "manual",
      });
      return `~/.reasonix/skills/${name}/SKILL.md`;
    },
    async UpdateSubagentProfile(name: string, scope: string, input: SubagentProfileInput) {
      const skill = capSkills.find((s) => s.name === name && s.scope === scope);
      if (!skill) throw new Error(`"${name}" resolves at a different scope — refusing to update`);
      skill.description = input.description;
      skill.color = input.color;
      skill.model = input.model;
      skill.effort = input.effort;
      skill.allowedTools = input.allowedTools;
    },
    async DeleteSubagentProfile(name: string, scope: string) {
      const idx = capSkills.findIndex((s) => s.name === name && s.scope === scope);
      if (idx < 0) throw new Error(`"${name}" resolves at a different scope — refusing to delete`);
      capSkills.splice(idx, 1);
    },
    async SetSubagentProfileModel(name: string, ref: string) {
      const skill = capSkills.find((s) => s.name === name);
      if (skill) skill.configuredModel = ref || undefined;
    },
    async SetSubagentProfileEffort(name: string, level: string) {
      const skill = capSkills.find((s) => s.name === name);
      if (skill) skill.configuredEffort = level || undefined;
    },
    async CancelTrySubagentProfile() {},
    async TrySubagentProfile(input: SubagentProfileInput, task: string) {
      if (!task.trim()) throw new Error("task is required");
      if (!input.systemPrompt.trim()) throw new Error("system prompt is required");
      await new Promise((resolve) => setTimeout(resolve, 400));
      return `[mock run of "${input.name || "draft"}"]\n\nTask: ${task}\n\n(This is a dev-mode mock response — the real backend runs an isolated subagent loop against your configured model.)`;
    },
    async SetMCPServerEnabled(name: string, enabled: boolean) {
      capServers = capServers.map((s) =>
        s.name === name
          ? {
              ...s,
              status: enabled ? "connected" : "disabled",
              autoStart: s.builtIn ? enabled : s.autoStart,
              tools: enabled ? s.tools || 4 : 0,
              error: undefined,
              authStatus: !enabled && s.transport !== "stdio" ? "possible" : undefined,
              authUrl: !enabled && s.transport !== "stdio" ? s.url : undefined,
            }
          : s,
      );
    },
    async SlashArgs(input: string) {
      // Mirror a slice of the real arg hints so the menu is exercisable in browser dev.
      const from = input.lastIndexOf(" ") + 1;
      const cur = input.slice(from);
      const cmd = input.slice(0, input.indexOf(" ") < 0 ? input.length : input.indexOf(" "));
      const subs: Record<string, { label: string; insert: string; hint: string; descend?: boolean }[]> = {
        "/skill": [
          { label: "list", insert: "list", hint: "list skills" },
          { label: "show", insert: "show ", hint: "show a skill's body", descend: true },
          { label: "enable", insert: "enable ", hint: "enable a disabled skill", descend: true },
          { label: "disable", insert: "disable ", hint: "disable an enabled skill", descend: true },
          { label: "new", insert: "new ", hint: "scaffold a new skill" },
          { label: "paths", insert: "paths", hint: "show discovery paths" },
        ],
        "/hooks": [
          { label: "list", insert: "list", hint: "list active hooks" },
        ],
        "/model": [
          { label: "deepseek/deepseek-v4-flash", insert: "deepseek/deepseek-v4-flash", hint: "current" },
          { label: "deepseek/deepseek-v4-pro", insert: "deepseek/deepseek-v4-pro", hint: "" },
        ],
        "/effort": [
          { label: "auto", insert: "auto", hint: "use the model default" },
          { label: "high", insert: "high", hint: "deeper reasoning" },
          { label: "max", insert: "max", hint: "maximum reasoning" },
        ],
      };
      const items = (subs[cmd] ?? [])
        .filter((it) => it.label.toLowerCase().startsWith(cur.toLowerCase()))
        .map((it) => ({ label: it.label, insert: it.insert, hint: it.hint, descend: it.descend ?? false }));
      return { items, from };
    },
    async ListDir(rel: string) {
      // A tiny fake tree so the @ menu is navigable in browser dev.
      if (rel === "" || rel === "./") {
        return [
          { name: "internal", isDir: true },
          { name: "desktop", isDir: true },
          { name: "README.md", isDir: false },
          { name: "go.mod", isDir: false },
        ];
      }
      if (rel === "internal/") {
        return [
          { name: "control", isDir: true },
          { name: "boot", isDir: true },
          { name: "event.go", isDir: false },
        ];
      }
      return [{ name: "file.go", isDir: false }];
    },
    async ListDirForTab(_tabID: string, rel: string) {
      return this.ListDir(rel);
    },
    async SearchFileRefs(query: string) {
      const q = query.toLowerCase();
      return ["desktop/frontend/src/lib/bridge.ts", "frontend/wailsjs/runtime/runtime.js", "internal/control/refs.go"]
        .filter((path) => path.split("/").pop()?.toLowerCase().includes(q))
        .map((name) => ({ name, isDir: false }));
    },
    async SearchFileRefsForTab(_tabID: string, query: string) {
      return this.SearchFileRefs(query);
    },
    async ReadFile(rel: string) {
      return mockWorkspaceFile(rel);
    },
    async ReadFileForTab(_tabID: string, rel: string) {
      return this.ReadFile(rel);
    },
    async ResolveMarkdownImageForTab(_tabID: string, source: string) {
      return { url: source, openHref: source };
    },
    async WorkspaceRevisionForTab(_tabID: string) {
      return { revisions: { content: 0, tree: 0, workingTree: 0, gitMeta: 0, session: 0 }, watchState: "active" as const };
    },
    async WorkspaceChanges(_tabID: string) {
      return {
        gitAvailable: true,
        gitBranch: "main",
        files: [
          {
            path: "desktop/frontend/src/components/WorkspacePanel.tsx",
            sources: ["session", "git"],
            gitStatus: "M",
            turns: [0, 2],
            latestPrompt: "Mock session edited the workspace panel.",
            latestTime: Date.now() - 60_000,
          },
          { path: "README.md", sources: ["git"], gitStatus: "??" },
          { path: "internal/control/controller.go", sources: ["session"], turns: [1], latestTime: Date.now() - 120_000 },
        ],
      };
    },
    async WorkspaceTurnChanges(_tabID: string, _sessionPath: string, turn: number, _resultID: string) {
      return { turn, coverage: "unknown" as const, files: [], reasons: [], added: 0, removed: 0 };
    },
    async WorkspaceTurnChangeDetail() { return null; },
    async TurnCheckLog() { return null; },
    async WorkspaceChangeDetail(_tabID: string, path: string) {
      return {
        source: "git" as const,
        added: 2,
        removed: 1,
        diff: `diff --git a/${path} b/${path}\n--- a/${path}\n+++ b/${path}\n@@ -1,2 +1,3 @@\n-old line\n+new line\n context\n+another line`,
      };
    },
    async GitBranches() {
      return ["main", "dev", "feature/branch-switcher"];
    },
    async GitCheckout(_branch: string) {
      console.info("mock GitCheckout", _branch);
    },
    async WorkspaceGitHistory(_tabID: string, path: string) {
      return [
        { hash: "abcdef123456", author: "Mock Author", date: new Date().toISOString(), message: "Mock commit message for " + path },
      ];
    },
    async WorkspaceGitCommitDetail(_tabID: string, _hash: string, path: string) {
      if (path) {
        return { diff: "--- a/mock\n+++ b/mock\n@@ -1,1 +1,1 @@\n-mock\n+mock diff" };
      }
      return { files: ["mock_file_1.ts", "mock_file_2.ts"] };
    },
    async OpenWorkspacePath(rel: string) {
      console.info("mock OpenWorkspacePath", rel);
    },
    async OpenLocalPath(path: string) {
      console.info("mock OpenLocalPath", path);
    },
    // tl1565：mock 无本地盘内容，返回空串=复制内容空结果（诚实降级，不造假数据）。
    async ReadLocalTextFile(_path: string) { return ""; },
    async OpenWorkspacePathForTab(_tabID: string, rel: string) {
      await this.OpenWorkspacePath(rel);
    },
    async SaveRemoteWorkspaceFileForTab(_tabID: string, rel: string) {
      console.info("mock SaveRemoteWorkspaceFileForTab", rel);
      return "";
    },
    async ResolveWorkspacePathForTab(_tabID: string, rel: string) { return `${cwd.replace(/[\\/]+$/, "")}/${rel.replace(/^[/\\]+/, "").replace(/[\\/]+$/, "")}`; },
    // 任务 1060：mock 无本地盘判定，返回空串=选中菜单不显示路径两项（安全默认）。
    async ResolveOpenablePathForTab(_tabID: string, _path: string) { return ""; },
    // tl1641：mock 同安全默认——reveal 探针空串=「在文件管理器中显示/在内置终端打开」不显示。
    async ResolveRevealablePathForTab(_tabID: string, _path: string) { return ""; },
    async RenameWorkspaceEntryForTab(_tabID: string, rel: string, newName: string) {
      const parent = rel.replace(/\/$/, "").split("/").slice(0, -1).join("/");
      return `${parent}${parent ? "/" : ""}${newName}`;
    },
    async TrashWorkspaceEntriesForTab(_tabID: string, rels: string[]) {
      console.info("mock TrashWorkspaceEntriesForTab", rels);
      return { succeeded: [...rels], failed: [] };
    },
    async DeleteWorkspaceEntriesPermanentForTab(_tabID: string, rels: string[]) {
      console.info("mock DeleteWorkspaceEntriesPermanentForTab", rels);
      return { succeeded: [...rels], failed: [] };
    },
    async ExternalOpeners() {
      return {
        openers: [
          { id: "vscode", name: "VS Code", kind: "editor", iconDataUrl: mockExternalOpenerIconDataURL("#1684d6", "V") },
          { id: "cursor", name: "Cursor", kind: "editor", iconDataUrl: mockExternalOpenerIconDataURL("#25262a", "C") },
          { id: "finder", name: "Finder", kind: "file-manager", iconDataUrl: mockExternalOpenerIconDataURL("#36aaf4", "F") },
          { id: "ghostty", name: "Ghostty", kind: "terminal", iconDataUrl: mockExternalOpenerIconDataURL("#264db6", ">") },
        ],
        preferred: "vscode",
      } as ExternalOpenersView;
    }, async ExternalOpenersForTab(_tabID: string) { return { ...(await this.ExternalOpeners()), workspaceOpenable: true }; },
    async SetPreferredExternalOpener(_id: string) {},
    async OpenWorkspaceInExternalOpener(_id: string) {},
    async OpenWorkspaceInExternalOpenerForTab(_tabID: string, id: string) {
      await this.OpenWorkspaceInExternalOpener(id);
    }, async OpenLocalPathInExternalOpener(path: string, id: string) { console.info("mock OpenLocalPathInExternalOpener", path, id); }, async SaveLocalPathAs(path: string) { console.info("mock SaveLocalPathAs", path); return path; },
    async RevealWorkspacePath(rel: string) {
      console.info("mock RevealWorkspacePath", rel);
    },
    async RevealWorkspacePathForTab(_tabID: string, rel: string) {
      await this.RevealWorkspacePath(rel);
    },
    async RevealPath(path: string) {
      console.info("mock RevealPath", path);
    },
    async SavePastedImage(dataUrl: string) {
      const path = `.reasonix/attachments/mock-${mockAttachmentDataURLs.size + 1}.png`;
      mockAttachmentDataURLs.set(path, dataUrl);
      return path;
    },
    // tl1441 ③ mock：群聊附件落全局附件目录（mock 形态=带 channel- 前缀的
    // 绝对形状路径，读回原样放行，与真实桥的包含校验面一致）。
    async SaveChannelAttachment(dataUrl: string) {
      const path = `/mock-global/.reasonix/attachments/channel-${mockAttachmentDataURLs.size + 1}.png`;
      mockAttachmentDataURLs.set(path, dataUrl);
      return path;
    },
    // tl1465 D mock：原生剪贴板图片同锚全局附件目录（绝对形状路径）。
    async SaveChannelClipboardImage() {
      const path = `/mock-global/.reasonix/attachments/clipboard-${mockAttachmentDataURLs.size + 1}.png`;
      mockAttachmentDataURLs.set(path, mockPreviewImageDataURL);
      return path;
    },
    async ChannelAttachmentDataURL(path: string) {
      return mockAttachmentDataURLs.get(path) ?? mockPreviewImageDataURL;
    },
    async RewriteDraftForChannel(draft: string) {
      // 浏览器 dev mock：原样返回（不自动发送，仅回填输入框语义）。
      return draft.trim();
    },
    async SaveClipboardImage() {
      const path = `.reasonix/attachments/mock-clipboard-${mockAttachmentDataURLs.size + 1}.png`;
      mockAttachmentDataURLs.set(path, mockPreviewImageDataURL);
      return path;
    },
    async SavePastedFile(name: string, dataUrl: string) {
      const path = `.reasonix/attachments/mock-${name}`;
      mockAttachmentDataURLs.set(path, dataUrl);
      return path;
    },
    async SavePastedAudio(name: string, dataUrl: string) {
      const path = `.reasonix/attachments/mock-${name}`;
      mockAttachmentDataURLs.set(path, dataUrl);
      return path;
    },
    async SavePastedVideo(name: string, dataUrl: string) {
      const path = `.reasonix/attachments/mock-${name}`;
      mockAttachmentDataURLs.set(path, dataUrl);
      return path;
    },
    async PickExportFile(defaultFilename: string, _mimeType: string) {
      return defaultFilename;
    },
    async SaveExportFile(path: string, payload: string, base64Encoded: boolean) {
      const a = document.createElement("a");
      let url = "";
      if (base64Encoded) {
        url = `data:application/octet-stream;base64,${payload}`;
      } else {
        url = URL.createObjectURL(new Blob([payload], { type: "text/plain;charset=utf-8" }));
      }
      a.href = url;
      a.download = path;
      document.body.appendChild(a);
      a.click();
      a.remove();
      if (!base64Encoded) URL.revokeObjectURL(url);
    },
    async SaveExportImageFiles(path: string, payloads: string[]) {
      if (payloads.length === 0) throw new Error("No image payloads to export");
      const slash = Math.max(path.lastIndexOf("/"), path.lastIndexOf("\\"));
      const dot = path.lastIndexOf(".");
      const extensionStart = dot > slash ? dot : path.length;
      const stem = path.slice(0, extensionStart);
      const extension = path.slice(extensionStart);
      for (let index = 0; index < payloads.length; index++) {
        const partPath = payloads.length > 1
          ? `${stem}-${index + 1}-of-${payloads.length}${extension}`
          : path;
        await this.SaveExportFile(partPath, payloads[index], true);
      }
    },
    async AttachDropped(path: string) {
      const name = path.split(/[/\\]/).filter(Boolean).pop() ?? path;
      const hasExt = /\.\w{1,6}$/i.test(name);
      if (!hasExt) {
        const tokenName = name.replace(/[^\w.-]+/g, "-") || "folder";
        return { kind: "workspace" as const, path: `__reasonix_external_folder/mock/${tokenName}`, isDir: true, displayPath: path };
      }
      const attachmentPath = `.reasonix/attachments/mock-${name}`;
      mockAttachmentDataURLs.set(attachmentPath, mockPreviewImageDataURL);
      return { kind: "attachment" as const, path: attachmentPath };
    },
    // tl 1087 browser dev mock: the "screen" is a fixed-size SVG so the
    // overlay's selection→pixel mapping is exercisable without a real display.
    async CaptureScreenshotAtCursor() {
      const path = `.reasonix/attachments/mock-screen-${mockAttachmentDataURLs.size + 1}.png`;
      mockAttachmentDataURLs.set(path, mockPreviewImageDataURL);
      return { path, width: 160, height: 120, x: 0, y: 0 };
    },
    async CaptureScreenshotVirtualDesktop() {
      const path = `.reasonix/attachments/mock-screen-virtual-${mockAttachmentDataURLs.size + 1}.png`;
      mockAttachmentDataURLs.set(path, mockPreviewImageDataURL);
      // A two-monitor virtual desktop: the second display sits to the right.
      return { path, width: 320, height: 120, x: 0, y: 0 };
    },
    // tl 1370 browser-dev mock: a single fixed display identity, so the
    // cursor-follow loop samples a stable monitor and never spuriously
    // re-captures in the dev browser.
    async ScreenshotCursorMonitor() {
      return { device: "\\\\.\\DISPLAY1", x: 0, y: 0, width: 160, height: 120 };
    },
    async ReleaseScreenshotCapture(_path: string) {},
    async SaveScreenshotAttachment(dataUrl: string) {
      const path = `.reasonix/attachments/mock-screenshot-${mockAttachmentDataURLs.size + 1}.png`;
      mockAttachmentDataURLs.set(path, dataUrl);
      return path;
    },
    async SaveScreenshotToPath(path: string, dataUrl: string) {
      await this.SaveExportFile(path, dataUrl.slice(dataUrl.indexOf(",") + 1), true);
    },
    async PickScreenshotExportFile() {
      return "screenshot-mock.png";
    },
    async CopyScreenshotToClipboard(_dataUrl: string) {},
    async ScreenshotPreviewDataURL(path: string) {
      // tl 1167 browser-dev mock: the mock capture bindings hand out mock
      // attachment paths (the real bridge's absolute-path guard is a Go-side
      // concern), so serve the same fixture map the overlay used to read.
      return mockAttachmentDataURLs.get(path) ?? mockPreviewImageDataURL;
    },
    async AttachmentDataURL(path: string) {
      return mockAttachmentDataURLs.get(path) ?? mockPreviewImageDataURL;
    },
        async Models() {
          const active = mockTabs.find((tab) => tab.active) ?? mockTabs[0];
          const current = mockTabModelRef(active);
          return mockModelCatalog.map((model) => ({ ...model, current: model.ref === current }));
        },
        async ModelsForTab(tabID) {
          const tab = mockTabs.find((item) => item.id === tabID) ?? mockTabs.find((item) => item.active) ?? mockTabs[0];
          const current = mockTabModelRef(tab);
          return mockModelCatalog.map((model) => ({ ...model, current: model.ref === current }));
        },
        async SetModel(name) {
          setMockTabModel(undefined, name);
        },
        async SetModelForTab(tabID, name) {
          setMockTabModel(tabID, name);
        },
        async Effort() {
          return { supported: true, current: mockEffort, default: "high", levels: ["auto", "high", "max"] };
        },
        async EffortForTab() {
          return this.Effort();
        },
        // 任务 1151：mock 域 = mock 主模型的声明词表；真实后端按能力映射逐档过滤。
        async EffortDomainForRef(_ref: string) {
          return { supported: true, levels: ["auto", "high", "max"], aliasFold: false };
        },
        async SetEffort(level: string) {
          mockEffort = level || "auto";
        },
        async SetEffortForTab(_tabID, level) {
          await this.SetEffort(level);
        },
        async ReloadRuntime(_tabID) {},
    async Memory() {
      return {
        available: true,
        storeDir: "~/.reasonix/projects/-mock/memory",
        storeGlobalDir: "~/.reasonix/memory/global",
        docs: [
          {
            path: "REASONIX.md",
            scope: "project",
            directory: ".",
            body: "# Reasonix project memory\n\nMock doc shown in the browser dev seam.\n\n## Notes\n\n- prefers concise replies",
            imports: [],
            depth: 0,
            order: 0,
            precedence: 0,
          },
          {
            path: "~/.reasonix/REASONIX.md",
            scope: "user",
            body: t("mock.memoryBody"),
            imports: [],
            depth: -1,
            order: 1,
            precedence: 1,
          },
        ],
        instructionDiagnostics: [],
        facts: [
          {
            name: "prefers-tabs",
            description: "User prefers tabs",
            type: "user",
            scope: "project",
            body: "Indent with tabs.",
            freshness: "fresh",
          },
        ],
        archives: [
          {
            name: "old-plan",
            description: "Superseded planning note",
            type: "project",
            scope: "project",
            body: "This plan was archived after the implementation changed.",
            path: "~/.reasonix/projects/-mock/memory/.archive/20260612-021500.000-old-plan.md",
            archivedAt: "2026-06-12T02:15:00Z",
            freshness: "current",
          },
        ],
        scopes: [
          { scope: "user", path: "~/.reasonix/REASONIX.md" },
          { scope: "project", path: "REASONIX.md" },
          { scope: "local", path: "REASONIX.local.md" },
        ],
        conflicts: [],
        lastRecall: {
          query: "",
          hits: [],
          omitted: 0,
          charBudget: 2400,
          usedChars: 0,
          suppressed: "no user turn yet",
        },
      };
    },
    async MemorySuggestions() {
      return {
        memories: [
          {
            id: "memory-prefers-concise-replies",
            name: "prefers-concise-replies",
            title: "Prefers concise replies",
            description: "User prefers concise replies unless detail is requested.",
            type: "user",
            scope: "project",
            body: "User prefers concise replies unless detail is requested.\n\n**Why:** Suggested from recent local history.\n**How to apply:** Keep answers brief by default.",
            reason: "future-facing preference",
            evidence: ["mock-session: always keep replies concise"],
          },
        ],
        skills: [
          {
            id: "skill-reasonix-pr-followup",
            name: "reasonix-pr-followup",
            description: "Review or update a Reasonix GitHub PR, address feedback, verify, and publish safely.",
            scope: "project",
            body: "# Reasonix PR Followup\n\nUse this skill for repeated Reasonix PR work.\n\n## Workflow\n\n1. Confirm branch and PR state.\n2. Inspect the diff.\n3. Fix actionable feedback.\n4. Verify and update the PR.\n",
            reason: "recent history repeatedly touched PR workflows",
            evidence: ["mock-pr-session: 提交到pr，并更新内容", "mock-review-session: 解决该pr下机器人提出来的问题"],
          },
        ],
        generatedAt: new Date().toISOString(),
        available: true,
        source: "mock",
      };
    },
    async AcceptMemorySuggestion(suggestion: MemorySuggestion) {
      emit({ kind: "notice", level: "info", text: `saved suggested memory → ${suggestion.name}` });
      return `${suggestion.name}.md`;
    },
    async AcceptSkillSuggestion(suggestion: SkillSuggestion) {
      emit({ kind: "notice", level: "info", text: `created suggested skill → ${suggestion.name}` });
      return `.reasonix/skills/${suggestion.name}/SKILL.md`;
    },
    async MemorySuggestionsForTab(_tabID: string) {
      return this.MemorySuggestions();
    },
    async AcceptMemorySuggestionForTab(_tabID: string, suggestion: MemorySuggestion) {
      return this.AcceptMemorySuggestion(suggestion);
    },
    async AcceptSkillSuggestionForTab(_tabID: string, suggestion: SkillSuggestion) {
      return this.AcceptSkillSuggestion(suggestion);
    },
    async MemoryForTab(_tabID: string) {
      return this.Memory();
    },
    async MemoryRevisions(_ref: string) {
      return [];
    },
    async MemoryRevisionsForTab(_tabID: string, ref: string) {
      return this.MemoryRevisions(ref);
    },
    async RestoreMemoryRevision(ref: string, revision: number) {
      emit({ kind: "notice", level: "info", text: `restored revision → ${ref}@${revision}` });
      return {
        id: ref,
        revision: revision + 1,
        name: ref,
        description: "Restored memory revision",
        type: "project",
        scope: "project",
        body: "Restored guidance.",
        freshness: "fresh",
      };
    },
    async RestoreMemoryRevisionForTab(_tabID: string, ref: string, revision: number) {
      return this.RestoreMemoryRevision(ref, revision);
    },
    async Remember(_scope: string, _note: string) {
      emit({ kind: "notice", level: "info", text: `remembered → ${_scope}` });
      return `${_scope} REASONIX.md (mock): ${_note}`;
    },
    async RememberForTab(_tabID: string, scope: string, note: string) {
      return this.Remember(scope, note);
    },
    async Forget(_name: string) {
      emit({ kind: "notice", level: "info", text: `forgot → ${_name}` });
    },
    async ForgetForTab(_tabID: string, name: string) {
      return this.Forget(name);
    },
    async RestoreArchivedMemory(archivePath: string) {
      emit({ kind: "notice", level: "info", text: `restored → ${archivePath}` });
      return {
        id: "mock-restored-memory",
        revision: 2,
        name: "restored-memory",
        description: "Recovered archived memory",
        type: "project",
        scope: "project",
        body: "Recovered guidance.",
        freshness: "fresh",
      };
    },
    async RestoreArchivedMemoryForTab(_tabID: string, archivePath: string) {
      return this.RestoreArchivedMemory(archivePath);
    },
    async SaveDoc(_path: string, _body: string) {
      emit({ kind: "notice", level: "info", text: `saved → ${_path}` });
      return _path;
    },
    async SaveDocForTab(_tabID: string, path: string, body: string) {
      return this.SaveDoc(path, body);
    },
    async DesktopStartupSettings() {
      const { bot, desktopLanguage, desktopLayoutStyle, desktopTheme, desktopThemeStyle, desktopTerminalTheme, displayMode, sessionExperience, reasoningDisplayMode, reasoningDisplayModeExplicit, statusBarStyle, statusBarItems, checkUpdates, conversationWidth } = settings;
      return JSON.parse(JSON.stringify({
        bot,
        desktopLanguage,
        desktopLayoutStyle,
        desktopTheme,
        desktopThemeStyle,
        desktopTerminalTheme,
        displayMode, sessionExperience, reasoningDisplayMode, reasoningDisplayModeExplicit,
        statusBarStyle,
        statusBarItems,
        checkUpdates,
        conversationWidth,
        // tl2053 B2：task-369 gate 快照项随撤开关退役（悬浮卡恒开）。
        // tl1817: the MiMo TTS speak gate rides the same boot snapshot.
        experimentalMimoTts: settings.experimentalMimoTts === true,
        // tl2085: bench-only hook — ?bench-tabs=1 renders the 8-tab wrap strip
        // in browser mock benches (real builds take the kernel config value,
        // which this fixture does not carry).
        experimentalTodoSidebar: browserBenchTodoSidebarTabs(),
      })) as DesktopStartupSettingsView;
    },
    ...makeMockModelSettingsBindings(settings, loadMockProviderCatalog, mockProviderPresetViews),
    async StorageSettings() { return { defaultWorkspace: cwd, statePath: `${cwd}/.reasonix`, cachePath: `${cwd}/.reasonix/cache`, extensionsPath: `${cwd}/.reasonix/plugins` }; },
    // Task 846 mocks: browser mode never migrates anything; the six risk ids
    // mirror internal/homemigrate/risks.go so the wizard flow is exercisable.
    async HomePointerStatus() {
      return { experimentalEnabled: false, pointerPath: `${cwd}/.reasonix/home-pointer.json`, activeHome: `${cwd}/.reasonix`, defaultHome: `${cwd}/.reasonix`, pointerActive: false, pointerError: "", migrationLockActive: false };
    },
    async HomeMigrationPreview(target: string) {
      const risks = [
        { id: "dual-home-split", severity: "warn", detailKey: "settings.homePointer.risk.dualHomeSplit" },
        { id: "pointer-corrupt-fallback", severity: "warn", detailKey: "settings.homePointer.risk.pointerCorruptFallback" },
        { id: "interrupted-migration", severity: "warn", detailKey: "settings.homePointer.risk.interruptedMigration" },
        { id: "concurrent-instance", severity: "error", detailKey: "settings.homePointer.risk.concurrentInstance" },
        { id: "onedrive-lock", severity: "error", detailKey: "settings.homePointer.risk.oneDriveLock" },
        { id: "credential-env", severity: "warn", detailKey: "settings.homePointer.risk.credentialEnv" },
      ];
      if (!target || target === `${cwd}/.reasonix`) return { valid: false, source: `${cwd}/.reasonix`, target, warnings: [], error: "target equals the current home", risks };
      const warnings = /onedrive/i.test(target) ? ["target-path-onedrive"] : [];
      return { valid: true, source: `${cwd}/.reasonix`, target, warnings, error: "", risks };
    },
    async HomeMigrationExecute(_target: string, acknowledged: string[]) {
      if (acknowledged.length < 6) return { success: false, phase: "aborted", detail: "migration risks not acknowledged (mock)" };
      return { success: true, phase: "done", detail: "mock migration completed (no files touched)" };
    },
    async HomeMigrationResetToDefault() {},
    // Task 333: the mock keeps the gate settings on the shared settings view so
    // the storage detail card sees its own writes like the real backend does.
    async SetEventsAutoRotation(mode: string) { settings.eventsAutoRotation = mode; },
    async SetEventsRotation(factor: number, capMB: number) { settings.eventsRotationFactor = factor; settings.eventsRotationCapMB = capMB; },
    async SessionEventsInventory() {
      const capMB = settings.eventsRotationCapMB ?? 0;
      return { entries: [], overCount: 0, mode: settings.eventsAutoRotation ?? "manual", factor: settings.eventsRotationFactor ?? 4, capMB,
        idleSweepOff: (settings.eventsAutoRotation ?? "manual") === "auto" && capMB === 0 };
    },
    async CompactSessionEvents(path: string) { return { path, name: "", round: 1, before: 0, after: 0, freed: 0, elapsedMs: 0, skipped: false }; },
    async CompactAllSessionEvents() { return []; },
    // 任务 997: dev shell 无会话——诚实 0（面板渲染为「-」）。
    async TabSessionEventsSize() { return 0; },
    async HooksSettings(scope: string) {
      const key = scope === "project" ? "project" : "global";
      return JSON.parse(JSON.stringify(hookSettings[key])) as HooksSettingsView;
    },
    async SaveHooksSettings(scope: string, hooks: HookConfigView[]) {
      const key = scope === "project" ? "project" : "global";
      hookSettings[key].hooks = JSON.parse(JSON.stringify(hooks)) as HookConfigView[];
    },
    async SaveHooksSettingsForRoot(scope: string, _projectRoot: string, hooks: HookConfigView[]) {
      const key = scope === "project" ? "project" : "global";
      hookSettings[key].hooks = JSON.parse(JSON.stringify(hooks)) as HookConfigView[];
    },
    async TrustProjectHooks() {
      // Compatibility no-op: project hooks are enabled automatically.
    },
    async TrustProjectHooksForRoot(_projectRoot: string) {
      // Compatibility no-op: project hooks are enabled automatically.
    },
    async SetDefaultModel(ref: string) {
      settings.defaultModel = ref;
    },
    async SetPlannerModel(ref: string) {
      settings.plannerModel = ref;
    },
    async SetGuardianModel(ref: string) {
      settings.guardianModel = ref;
    },
    async SetWebSearchModel(ref: string) {
      if (ref && ref !== "auto" && !(settings.webSearchModels ?? []).includes(ref)) throw new Error("Search model unavailable");
      settings.webSearchModel = ref || "auto";
      settings.effectiveWebSearchModel = settings.webSearchModel;
      settings.webSearchModelStatus = "ready";
      settings.webSearchModelReason = "";
    },
    async SetVisionModel(ref: string) {
      settings.visionModel = ref;
    },
    async SetSubagentModel(ref: string) {
      settings.subagentModel = ref;
    },
    async SetSubagentEffort(level: string) {
      settings.subagentEffort = level;
    },
    async SetMaxSubagentDepth(depth: number) {
      settings.agent = { ...settings.agent, maxSubagentDepth: depth <= 1 ? 1 : 2 };
    },
    async SetMaxSubagentConcurrency(n: number) {
      const total = Math.max(1, Math.min(32, Math.floor(n) || 6));
      const writers = Math.min(total, Math.max(1, settings.agent.maxParallelWriters || 3));
      settings.agent = { ...settings.agent, maxSubagentConcurrency: total, maxParallelWriters: writers };
    },
    async SetMaxParallelWriters(n: number) {
      const total = Math.max(1, Math.min(32, settings.agent.maxSubagentConcurrency || 6));
      const writers = Math.max(1, Math.min(total, Math.floor(n) || 3));
      settings.agent = { ...settings.agent, maxParallelWriters: writers };
    },
    async SetAutoPlan(mode: string) {
      if (mode !== "off") throw new Error("Automatic plan mode has been retired; use Plan Mode explicitly.");
      settings.autoPlan = "off";
    },
    async SetDefaultToolApprovalMode(mode: string) {
      settings.defaultToolApprovalMode = normalizeToolApprovalMode(mode);
    },
    async SetExperimentalRestartUpdate() {},
    async SetExperimentalAutonomousUpdate() {},
    async SetUpdateChime() {},
    async SetUpdateChimeTune() {},
    async SetExperimentalFullAccess() {},
    async SetExperimentalToolOptimizations() {},
    async SetExperimentalMultiEditInjection() {},
    async SetExperimentalMultiEditErrorDetail() {},
    async SetExperimentalMultiEditEvidenceNarrow() {},
    async SetExperimentalMultiEditSkipFailed() {},
    async SetExperimentalCapabilityGroups() {},
    async SetExperimentalEditEvidenceRelaxed() {},
    async SetAutonomousUpdateResume() {},
    async ResolveTakeoverDecision() { return false; },
    async SetExperimentalSessionMonitor() {},
    async SetExperimentalSplitView() {},
    async SetExperimentalSessionCollabAutoFold() {},
    async SetExperimentalTrajectoryView() {},
    async SetExperimentalTodoSidebar() {},
    async SetExperimentalPromptHistoryPicker() {},
    async SetExperimentalTabCompress() {},
    async SetExperimentalSidebarHoverLeft() {},
    async SetExperimentalSidebarHoverRight() {},
    async SetExperimentalApprovalSelect() {},
    async SetExperimentalTableWrap() {},
    async SetExperimentalSendTargetSelect() {},
    async SetExperimentalSmoothScrollFollow() {},
    async SetExperimentalDraftRewrite() {},
    async SetExperimentalEditResend() {},
    // tl1718: composer 工具组默认折叠 mock（浏览器 dev 无桌面桥）。
    async SetExperimentalComposerToolsFold() {},
    // tl1855：SetExperimentalStartupSplash mock 随撤开关退役（件①）。
    async SetStandardContinuation() {},
    // tl1741：SetExperimentalWorkflowPanel mock 随撤开关退役。
    // 任务 934：浏览器 dev mock 无工作流服务，给诚实的空表/不可中止。
    async WorkflowRunsSnapshot() {
      return [] as WireWorkflowRun[];
    },
    async WorkflowResumeRun() {
      return false;
    },
    async WorkflowCancelRun() {
      return false;
    },
    // tl1335：浏览器 dev mock 无运行登记，暂停钮诚实返回未命中。
    async WorkflowPauseRun() {
      return false;
    },
    // tl1434：浏览器 dev mock 无工作流运行登记，诚实给空表——详情面走
    // 「无已登记记录」降级文案，不伪造过程回放。
    async ReadWorkflowNodeSubagent() {
      return [] as HistoryMessage[];
    },
    // tl1454：浏览器 dev mock 无工作流服务——清单诚实空表，写/运行明确拒绝。
    // tl1741：SetExperimentalWorkflowTemplates mock 随撤开关退役。
    async WorkflowTemplates() {
      return { templates: [], invalid: [] } as WorkflowTemplateList;
    },
    async WorkflowTemplateSource() {
      throw new Error("workflow templates are not available in this preview");
    },
    async WorkflowTemplateInvalidSource() {
      throw new Error("workflow templates are not available in this preview");
    },
    async WorkflowTemplateValidate() {
      return { ok: false, diagnostic: { kind: "syntax", message: "workflow templates are not available in this preview" } } as WorkflowTemplateValidation;
    },
    async WorkflowTemplateSave() {
      throw new Error("workflow templates are not available in this preview");
    },
    async WorkflowTemplateHistory() {
      return [] as WorkflowTemplateHistoryEntry[];
    },
    async WorkflowTemplateVersionSource() {
      throw new Error("workflow templates are not available in this preview");
    },
    async WorkflowTemplateRunPreview() {
      throw new Error("workflow templates are not available in this preview");
    },
    async WorkflowTemplateRun() {
      throw new Error("workflow templates are not available in this preview");
    },
    // tl1300：浏览器 dev mock 无工作流存储——删除/改名明确拒绝（不伪造成功）。
    async WorkflowTemplateDelete() {
      throw new Error("workflow templates are not available in this preview");
    },
    async WorkflowTemplateRename() {
      throw new Error("workflow templates are not available in this preview");
    },
    async SetTabPermissionIndicator() {},
    async SetExperimentalCompactionParallel() {},
    async SetExperimentalContextBudget() {},
    async SetExperimentalResearchBudget() {},
    async SetPreapproveManagedPaths() {},
    async SetExperimentalQuestionSearch() {},
    // 任务 1006：mock 面给出诚实的空目标计划（浏览器 dev 无配置可写）。
    async LabBulkPlan(scope: string, on: boolean) {
      return { scope, on, targets: [], stableInScope: [], skippedStable: [], skipped: [], needsRestart: true };
    },
    async LabBulkApply(scope: string, on: boolean) {
      return { scope, on, targets: [], stableInScope: [], skippedStable: [], skipped: [], applied: [], needsRestart: true };
    },
    async SetExperimentalActiveTabResident() {},
    async SetExperimentalBashHeavyGuard() {},
    async SetExperimentalReasoningOnlyContinuation() {},
    async GetOpenCodeGoUsage() { return { tiers: [], note: "no-key" }; },
    // Task 287: unsupported in the browser mock — plan surfaces stay hidden.
    async GetProviderPlanUsage(_tabID?: string) { return { supported: false, provider: "", region: "", windows: [], note: "unsupported", queriedAt: 0 }; },
    // Task 799: no plan family in the browser mock — the OpenCode Go card stays hidden too.
    async GetActivePlanFamily(_tabID?: string) { return ""; },
    async SetExperimentalCompletionSummary() {},
    async SetExperimentalCDPDebugPort() {},
    async SetCDPDebugPort() {},
    async SetExperimentalACPListen() {},
    async SetACPListenPort() {},
    async ACPListenStatus() {
      return { enabled: false, port: 0, running: false, addr: "", err: "" };
    },
    async SetExperimentalOutputStyleUI() {},
    async SetOutputStyle() { return ""; },
    // Browser mock: no real directory to reveal; the button still no-ops safely.
    async GetOutputStylesDir() { return ""; },
    // Honest built-in-only payload: the dev shell discovers nothing on disk.
    async ListOutputStyles() {
      return {
        active: "",
        options: [
          { name: "concise", description: "Terse replies: minimal prose, code and bullets only", builtin: true, keepCoding: true, path: "", active: false },
          { name: "explanatory", description: "Explain non-obvious implementation choices as you go", builtin: true, keepCoding: true, path: "", active: false },
          { name: "learning", description: "Collaborate and leave TODO(human) stubs for the user to complete", builtin: true, keepCoding: true, path: "", active: false },
        ],
        issues: [],
        dirs: [],
      };
    },
    async SetExperimentalQuickCommands() {},
    async SetSessionStorage() {},
    // Browser mock: nothing to migrate; the panel shows an empty plan.
    async PlanSessionV4Backfill() {
      return { kind: "v4-backfill", sourceRoot: "", v5StoreFound: false, entries: [], skipCount: 0, appendCount: 0, rebuildCount: 0, conflictCount: 0, failCount: 0, totalDeltaMessages: 0, generatedAt: new Date().toISOString() };
    },
    async RunSessionV4Backfill() {
      return { kind: "v4-backfill", verified: true, sourceUnmoved: true, backup: {}, appendCount: 0, rebuildCount: 0, skipCount: 0, conflictCount: 0, failCount: 0, touchedFiles: 0, accounting: "mock", losses: [], finishedAt: new Date().toISOString() };
    },
    async SessionV5StoreAvailable() { return false; },
    async SessionV5StoreLocation() { return ""; },
    async PlanSessionV5Import() {
      return { kind: "v5-import", sourceRoot: "", v5StoreFound: false, entries: [], skipCount: 0, appendCount: 0, rebuildCount: 0, conflictCount: 0, failCount: 0, totalDeltaMessages: 0, generatedAt: new Date().toISOString(), registryFound: false };
    },
    async RunSessionV5Import() {
      return { kind: "v5-import", verified: true, sourceUnmoved: true, backup: {}, appendCount: 0, rebuildCount: 0, skipCount: 0, conflictCount: 0, failCount: 0, touchedFiles: 0, accounting: "mock", losses: [], finishedAt: new Date().toISOString() };
    },
    async RestartDesktop() {},
    async SetExperimentalFeedback() {},
    async SetExperimentalFeedbackNudge() {},
    async SetExperimentalLocalServer() {},
    async SetExperimentalHomePointer() {},
    async SetExperimentalJsonlZstd() {},
    async SetExperimentalCacheTuning() {},
    async SetTranscriptCacheTuning() {},
    async SetSessionGraphCacheCapacity() {},
    async SetSessionGraphCacheMaxMB() {},
    async SetSessionGraphCacheEntryMaxMB() {},
    async SetExperimentalColdCacheCompact() {},
    async SetExperimentalCurateContext() {},
    async SetExperimentalReviewHint() {},
    async SetColdCacheCompactMinBytes() {},
    async SetColdCacheCompactIdleMinutes() {},
    async SetExperimentalTraceAsState() {},
    async SetStalledIntentNudge() {},
    async SetGoalBudgetConfirm() {},
    async SetGoalTokenBudget() {},
    async SetGoalTokenBudgetForTab() {},
    async SetExperimentalDecisionPatterns() {},
    async SetExperimentalDecisionPatternsLayered() {},
    async SetExperimentalPinnedIndex() {},
    async SetMemoryIndexSlim() {},
    async SetDecisionPatternFilePath() {},
    async SetDecisionPatternThreshold() {},
    async SetDecisionPatternAutoApprove() {},
    async SetBackgroundJobWakeIdleSession() {},
    async SetExperimentalPerfMonitor() {},
    async SetExperimentalHeapHighProfile() {},
    async SetPerfMonitorIntervalSeconds() {},
    async SetPerfMonitorHeapHighThresholdMB() {},
    async SaveHeapProfile() { return ""; },
    // Task 338 mocks: honest empty states (the dev shell has no sampler).
    async PerfTimeSeries() { return { enabled: false, available: false, intervalSeconds: 5, points: [] }; },
    async SampleHeapBreakdown() {
      return { path: "", sampledAt: "", totalBytes: 0, categories: [
        { key: "transcript", name: "Transcript", bytes: 0, percent: 0 },
        { key: "snapshot", name: "Snapshot", bytes: 0, percent: 0 },
        { key: "sessionGraph", name: "Session graph", bytes: 0, percent: 0 },
        { key: "frontendCache", name: "Frontend cache", bytes: 0, percent: 0 },
        { key: "other", name: "Other", bytes: 0, percent: 0 },
      ] };
    },
    async HeapBreakdownPath() { return ""; },
    // tl1456 mock: one honest static frame (browser dev shell has no real
    // process table); available=false keeps the system strip in its
    // "platform didn't answer" state instead of fake numbers.
    async ResourceSnapshot() {
      return {
        ts: new Date().toISOString(),
        uptimeSeconds: 0,
        main: { name: "reasonix (dev)", pid: 0, memoryBytes: 0, uptimeSeconds: 0, kind: "main", measured: false },
        children: [],
        runtime: { heapAllocBytes: 0, heapInuseBytes: 0, heapSysBytes: 0, heapObjects: 0, sysBytes: 0, goroutines: 0, numGC: 0, lastGCPauseMs: 0 },
        system: { totalBytes: 0, availableBytes: 0, available: false },
        subagents: [],
      };
    },
    async SetSafetyIdleTerminate() {},
    async SetSafetyLoopStreakNote() {},
    async SetSafetyEventWaitRecheck() {},
    async SetSentinelPenetrationGuard() {},
    async HeartbeatRotationStatus() { return { enabled: true, path: "", err: "" }; },
    async SetHeartbeatRotationEnabled() {},
    async SetExperimentalOrphanHandling() {},
    async SetExperimentalOrphanLeaseReclaim() {},
    async SetExperimentalRecoveryOrphanSweep() {},
    async SetSessionCollabHopLimit() {},
    async SetDetachedIdleReleaseMinutes() {},
    async SetGCPercent() {},
    async SetDesktopAlertLogRetentionDays() {},
    async SetDesktopAlertLogMaxTotalMB() {},
    async AlertLogUsage() { return { bytes: 0, files: 0, dir: "" }; },
    async OpenLogDir() { console.info("mock OpenLogDir"); },
    async ExportLogs() { return "~/.reasonix/export-log/reasonix-logs-mock/reasonix-logs-mock.zip"; },
    // tl1746: 任务面板 mock——空总览（错误卡面走 GetTasklistOverview reject
    // 路径在真机才有意义；dev mock 给空数据面板即空态，不造假读数）。
    async GetTasklistOverview() {
      return { path: "", total: 0, pending: 0, done: 0, cancelled: 0, byStatus: [], byDomain: [], byPriority: [], openByDomain: [], openByPriority: [], generatedAt: "", cached: false };
    },
    async QueryTasks() { return { path: "", rows: [], total: 0, limited: false, elapsedMs: 0 }; },
    async TestTasklistDB() { return { path: "", ok: false, tasks: 0, error: "browser mock has no tasklist database", readOnly: true }; },
    async CreateTasklistDB() { return ""; },
    async OpenTasklistDBLocation() { console.info("mock OpenTasklistDBLocation"); },
    async OpenTasklistBoard() { console.info("mock OpenTasklistBoard"); return { path: "", stale: false, opened: false, error: "browser mock cannot open the exported board" }; },
    async SetTasklistDBPath() {},
    async ScanEventLogMigration() { return { sessions: [], scanned: 0, backups: 0, elapsedMs: 0 }; },
    async RunEventLogMigration() { return { sessions: [], migrated: 0, active: 0, skipped: 0, failed: 0, elapsedMs: 0 }; },
    async PlanEventLogBackupCleanup() { return { backups: [], deletable: [], deleteBytes: 0, remainingMigrations: 0 }; },
    async RunEventLogBackupCleanup() { return { deleted: 0, deletedBytes: 0, failed: 0, rows: [] }; },
    async SetSessionCollabGates() {},
    async SetSessionCollabBackground() {},
    async SetSessionCollabReplyNudge() {},
    async SetSessionCollabMailDefaults() {},
    async SetExperimentalCascadeApproval() {},
    async SetExperimentalFallbackModel() {},
    async SetFallbackModel() {},
    async SetCompactModel() {},
    async SetColdBatchCompactIdleHours() {},
    async SetColdBatchCompactMinBytes() {},
    async CompactColdSessionsForProject() {},
    async CompactColdSessionsGlobal() {},
    async SetExperimentalHighSpeedModel() {},
    async SetProviderModelHighSpeed() {},
    async SetExperimentalProactiveCompact() {},
    async SetProactiveCompactCooldownMinutes() {},
    async SetExperimentalRangesCompact() {},
    async SetExperimentalModelRangesCompact() {},
    async SetModelRangesFoldWindowMinutes() {},
    async SetModelRangesFoldWindowMax() {},
    async SetRangesFoldThresholdTokens() {},
    async SetRangesVetoCooldownTurns() {},
    async SetExperimentalPrepairAutosplice() {},
    async SetExperimentalCheckpointDrift() {},
    async RunSelectionSideQuery() { return ""; },
    // tl1817 mocks: browser/dev shell has no MiMo credential store — status
    // reports unavailable and synthesis rejects, so the speak path degrades
    // to the system chain (the safe default everywhere).
    async SetExperimentalMimoTts() {},
    async MimoTtsStatus() { return { available: false, endpoint: "", keyEnv: "" }; },
    async MimoTtsSynthesize() { throw new Error("mimo tts: not available in browser shell"); },
    async SetExperimentalAutoLoadOlder() {},
    // Task 670 mocks: dev shell has no versioned install, so the gate stays silent.
    async GetForkNoticeState() { return { shouldShow: false, version: "", enabled: true, muted: false }; },
    async AcknowledgeForkNotice(_version: string) {},
    async DismissForkNoticeForever() {},
    async SetDesktopForkNotice(_enabled: boolean) {},
    async SetCollabInboxMerge() {},
    async SetCollabGuidanceMerge() {},
    async ListAddressableSessions() { return []; },
    // 938：内存往返即可——mock 没有 sidecar，职责随会话路径存取。
    async GetSessionPurpose(sessionPath: string) { return mockSessionPurposes.get(sessionPath) ?? ""; },
    async SetSessionPurpose(sessionPath: string, purpose: string) {
      const key = sessionPath.trim();
      if (!key) throw new Error("session path is required");
      const next = purpose.trim();
      if (next) mockSessionPurposes.set(key, next);
      else mockSessionPurposes.delete(key);
    },
    // tl2033：浏览器 dev 无落盘实测，答 null（诚实显示「暂无实测数据」，不造假值）。
    async GetSessionContextBaseline(_sessionPath: string) { return null; },
    async DrainSessionCollabMail() { return { delivered: 0, refused: 0, targets: [] }; },
    async CreateDecisionPatternHeartbeatTask() { return false; },
    async SetServePoolPort() {},
    async ListFeedbackEntries() { return []; },
    async ClearFeedbackEntries() {},
    async GetFeedbackInboxPath() { return ""; },
    // Task 320 mocks: honest empty states (the dev shell has no mailbox).
    async ListCollabSentMail() {
      return { rows: [], total: 0, returned: 0, truncated: false };
    },
    async ListCollabMail() {
      return { revision: "0.0.0", settings: { retention: "7d" }, total: 0, returned: 0, truncated: false, entries: [] };
    },
    async ListCollabMailChains() {
      return { revision: "0.0.0", settings: { retention: "7d" }, total: 0, chains: [] };
    },
    async ReadCollabMail(id: string) {
      // dev shell has no mailbox — an honest not-found, same shape as the real
      // backend's ReadMail miss (the detail popup renders its failure state).
      throw new Error(`collab mail detail: mail "${id}" not found`);
    },
    async CountUnreadCollabMail() {
      return 0; // dev shell has no mailbox — an honest empty badge
    },
    async DismissCollabMail() {
      return { revision: "0.0.0", settings: { retention: "7d" }, total: 0, returned: 0, truncated: false, entries: [] };
    },
    async MarkCollabMailRead() {
      return { revision: "0.0.0", settings: { retention: "7d" }, total: 0, returned: 0, truncated: false, entries: [] };
    },
    async UndismissCollabMail() {
      return { revision: "0.0.0", settings: { retention: "7d" }, total: 0, returned: 0, truncated: false, entries: [] };
    },
    async MarkCollabMailDecided() {
      return { revision: "0.0.0", settings: { retention: "7d" }, total: 0, returned: 0, truncated: false, entries: [] };
    },
    async SetCollabMailRetention() {
      return { revision: "0.0.0", settings: { retention: "7d" }, total: 0, returned: 0, truncated: false, entries: [] };
    },
    async SetCollabMailCleanupRule(rule: string) {
      return { revision: "0.0.0", settings: { retention: "7d", cleanupRule: rule }, total: 0, returned: 0, truncated: false, entries: [] };
    },
    async CleanCollabMailNow() {
      // dev shell has no mailbox — an honest "nothing to clean" result
      return {
        removed: 0,
        snapshot: { revision: "0.0.0", settings: { retention: "7d" }, total: 0, returned: 0, truncated: false, entries: [] },
      };
    },
    // 任务 856 ②: the dev shell deletes nothing — same honest empty archive.
    async DeleteCollabMail() {
      return { revision: "0.0.0", settings: { retention: "7d" }, total: 0, returned: 0, truncated: false, entries: [] };
    },
    async ClearAllCollabMail() {
      return {
        removed: 0,
        snapshot: { revision: "0.0.0", settings: { retention: "7d" }, total: 0, returned: 0, truncated: false, entries: [] },
      };
    },
    // 任务 856 ③: the dev shell has no archive — an honest empty chain list.
    async ListCollabDirectChains() {
      return { revision: "0.0.0", total: 0, pairs: [] };
    },
    async ReadCollabDirectChain(pairId: string) {
      return { pairId, a: "", b: "", entries: [] };
    },
    // 任务 409 mocks: the dev shell has no collaboration either — an honest
    // empty roster, so the panel renders its empty state in the dev shell.
    async GetCollabViewOverview() {
      return { sessions: [], generatedAt: 0 };
    },
    async ListCollabChannels() {
      return [];
    },
    async ReadCollabChannel(_ref: string, _limit: number) {
      return { channel: { id: "", name: "", createdAt: 0, hourlyLimit: 0, members: [], messages: 0 }, messages: [] };
    },
    // 任务 419 mocks: dev shell 没有运行日志——诚实的空目录（409 先例：不造假数据）。
    async ListRunJournalRuns(_parentSession: string, _limit: number) {
      return { runs: [], generatedAt: Date.now() };
    },
    async GetRunJournalRunDetail(_runID: string) {
      return {
        run: { id: "", parentSession: "", tool: "", label: "", status: "", total: 0, createdAt: 0, endedAt: 0 },
        members: [],
        health: { terminal: false, lastProgressAt: 0, consecutiveFailures: 0, leftoverRunning: 0, membersTerminal: 0, membersTotal: 0 },
        timeline: [],
        artifacts: [],
      };
    },
    // 任务 802 mocks: dev shell 没有频道实体——诚实的空群目录与失败写路径，
    // 让微信式 UI 在 dev shell 渲染空态而不是假数据。
    async ChannelCreateForHuman(_name: string, _topic: string, _hourlyLimit: number) {
      throw new Error("channel storage is unavailable in the dev shell");
    },
    async ChannelJoinHuman(_ref: string) {
      throw new Error("channel storage is unavailable in the dev shell");
    },
    async ChannelLeaveHuman(_ref: string) {
      throw new Error("channel storage is unavailable in the dev shell");
    },
    async ChannelDissolveForHuman(_ref: string) {
      throw new Error("channel storage is unavailable in the dev shell");
    },
    async ChannelClearHistoryForHuman(_ref: string) {
      throw new Error("channel storage is unavailable in the dev shell");
    },
    async ChannelRestoreHistoryForHuman(_ref: string) {
      throw new Error("channel storage is unavailable in the dev shell");
    },
    async ChannelSendFromHuman(_ref: string, _body: string) {
      throw new Error("channel storage is unavailable in the dev shell");
    },
    async ChannelInvite(_ref: string, _contactIDs: string[]) {
      throw new Error("channel storage is unavailable in the dev shell");
    },
    // tl1883：15 必选方法的第 15 个（Go/wailsjs 两层都有，漏实现=dev shell
    // 「移除成员」按钮 TypeError——判例「频道面板会断」活体）。
    async ChannelRemoveMember(_ref: string, _contactID: string) {
      throw new Error("channel storage is unavailable in the dev shell");
    },
    async ChannelSetDeputy(_ref: string, _contactID: string) {
      throw new Error("channel storage is unavailable in the dev shell");
    },
    async ChannelSetHumanMuted(_ref: string, _muted: boolean) {
      throw new Error("channel storage is unavailable in the dev shell");
    },
    async ChannelMessagesForHuman(_ref: string, _sinceMs: number, _limit: number) {
      return { channel: { id: "", name: "", createdAt: 0, hourlyLimit: 0, members: [], messages: 0 }, messages: [] };
    },
    async ChannelCancelFromHuman(_ref: string, _messageID: string) {
      throw new Error("channel storage is unavailable in the dev shell");
    },
    async SetDesktopAutopilotAskTimeout(enabled: boolean, seconds: number) {
      if (enabled && seconds !== 0 && (!Number.isFinite(seconds) || !Number.isInteger(seconds) || seconds < 1 || seconds > 3600)) {
        throw new Error(`autopilot ask timeout must be between 1 and 3600 seconds, got ${seconds}`);
      }
      settings.experimentalAutopilotAskTimeout = enabled;
      if (enabled && seconds !== 0) {
        settings.autopilotAskWaitSeconds = Math.trunc(seconds);
      }
    },
    async SetDesktopAutopilotAskAutoContinue(enabled: boolean) {
      settings.experimentalAutopilotAskAutoContinue = enabled;
    },
    // 任务 1084：高风险操作授权清单 + ask 轮次上限。
    async SetAuthorizeOutboundSend(enabled: boolean) {
      settings.authorizeOutboundSend = enabled;
    },
    async SetAuthorizeDataMigrationDelete(enabled: boolean) {
      settings.authorizeDataMigrationDelete = enabled;
    },
    async SetAuthorizeDestructiveChange(enabled: boolean) {
      settings.authorizeDestructiveChange = enabled;
    },
    async SetAuthorizeNewTechRoute(enabled: boolean) {
      settings.authorizeNewTechRoute = enabled;
    },
    async SetAuthorizePaidQuotaAlloc(enabled: boolean) {
      settings.authorizePaidQuotaAlloc = enabled;
    },
    async SetExperimentalAskRoundLimit(enabled: boolean) {
      settings.experimentalAskRoundLimit = enabled;
    },
    async SetAskRoundLimit(limit: number) {
      if (limit !== 0 && (!Number.isFinite(limit) || !Number.isInteger(limit) || limit < 2 || limit > 100)) {
        throw new Error(`ask_round_limit must be 0 (unlimited) or 2..100, got ${limit}`);
      }
      settings.askRoundLimit = Math.trunc(limit);
    },
    async SetDefaultAutoRecoveryCheckpoint(_enabled: boolean) {
      // Legacy no-op; Auto Guard is always built into Auto.
    },
    async SetConnectionKey(name: string, value: string) {
      const p = settings.providers.find(p => p.name === name);
      if (!p) throw new Error("Connection not found");
      p.apiKeyEnv = `REASONIX_CONNECTION_${crypto.randomUUID().replaceAll("-", "")}_KEY`;
      p.keySet = Boolean(value.trim());
      return "";
    },
    async AddProviderConnectionWithOptions(_presetID: string, sourceName: string, key: string, baseURL: string, kind: string) {
      const source = settings.providers.find(p => p.name === sourceName);
      if (!source) throw new Error("Connection template unavailable in preview");
      settings.providers.push({...source, kind:kind || source.kind, baseUrl:baseURL || source.baseUrl, requestUrl:"", chatUrl:"", modelsUrl:"", name:`${source.name}-${crypto.randomUUID()}`, builtIn:false, added:true, apiKeyEnv:`REASONIX_CONNECTION_${crypto.randomUUID().replaceAll("-", "")}_KEY`, keySet:Boolean(key.trim())});
      return "";
    },
    async AddProviderConnectionWithURL(_presetID: string, sourceName: string, key: string, baseURL: string) {
      const source = settings.providers.find(p => p.name === sourceName);
      if (!source) throw new Error("Connection template unavailable in preview");
      settings.providers.push({...source, baseUrl:baseURL, requestUrl:"", chatUrl:"", modelsUrl:"", name:`${source.name}-${crypto.randomUUID()}`, builtIn:false, added:true, apiKeyEnv:`REASONIX_CONNECTION_${crypto.randomUUID().replaceAll("-", "")}_KEY`, keySet:Boolean(key.trim())});
      return "";
    },
    async AddProviderConnection(_presetID: string, sourceName: string, key: string) {
      const source = settings.providers.find(p => p.name === sourceName);
      if (!source) throw new Error("Connection template unavailable in preview");
      settings.providers.push({...source, name:`${source.name}-${crypto.randomUUID()}`, builtIn:false, added:true, apiKeyEnv:`REASONIX_CONNECTION_${crypto.randomUUID().replaceAll("-", "")}_KEY`, keySet:Boolean(key.trim())});
      return "";
    },
    async RenameProviderConnections(names: string[], displayName: string) {
      for (const name of names) if (!settings.providers.some(p => p.name === name)) throw new Error(`Provider ${name} not found`);
      settings.providers = settings.providers.map(p => names.includes(p.name) ? {...p, displayName: displayName.trim()} : p);
    },
    async SaveProvider(p: ProviderView) {
      p.added = true;
      const i = settings.providers.findIndex((x) => x.name === p.name);
      if (i >= 0) settings.providers[i] = { ...settings.providers[i], ...p };
      else settings.providers.push(p);
    },
    async SetProviderWebSearch(names: string[], enabled: boolean) {
      const requested = new Set(names);
      settings.providers = settings.providers.map((provider) => (
        requested.has(provider.name) ? { ...provider, webSearch: enabled } : provider
      ));
    },
    async SaveProviderModelCatalogs(updates: ProviderModelCatalogUpdate[]) {
      const applied: string[] = [];
      for (const update of updates) {
        const i = settings.providers.findIndex((provider) => provider.name === update.name);
        if (i < 0) continue;
        const current = settings.providers[i];
        if (!update.expectedFingerprint || current.modelCatalogFingerprint !== update.expectedFingerprint) continue;
        settings.providers[i] = {
          ...current,
          models: [...update.models],
          default: update.default,
          visionModels: [...update.visionModels],
          modelCatalogFingerprint: `${update.expectedFingerprint}:updated`,
        };
        applied.push(update.name);
      }
      return applied;
    },
    async SaveProviderWithKey(p: ProviderView, key: string) {
      p.added = true;
      p.keySet = Boolean(key.trim()) || p.keySet;
      const i = settings.providers.findIndex((x) => x.name === p.name);
      if (i >= 0) settings.providers[i] = p;
      else settings.providers.push(p);
      return "";
    },
    async AddOfficialProviderAccess(kind: string, key: string) {
      const templates: Record<string, ProviderView> = {
        deepseek: { name: "deepseek", builtIn: true, added: true, kind: "openai", baseUrl: "https://api.deepseek.com", modelsUrl: "", models: ["deepseek-v4-flash", "deepseek-v4-pro"], visionModels: [], visionModelsConfigured: false, default: "deepseek-v4-flash", apiKeyEnv: "DEEPSEEK_API_KEY", keySet: !!key.trim(), balanceUrl: "https://api.deepseek.com/user/balance", contextWindow: 1_000_000, reasoningProtocol: "", thinking: "enabled", webSearch: true, serverWebSearchCapability: true, supportedEfforts: [], defaultEffort: "", modelOverrides: [{ model: "deepseek-v4-flash", reasoningProtocol: "", supportedEfforts: ["disabled", "low", "high", "max"], defaultEffort: "high" }, { model: "deepseek-v4-pro", reasoningProtocol: "", supportedEfforts: ["disabled", "high", "max"], defaultEffort: "high" }] },
      };
      const next = templates[kind];
      if (!next) throw new Error(`unknown official provider template ${kind}`);
      const i = settings.providers.findIndex((x) => x.name === next.name);
      if (i >= 0) settings.providers[i] = { ...settings.providers[i], ...next, keySet: next.keySet || settings.providers[i].keySet };
      else settings.providers.push(next);
      return "";
    },
    async UpgradeDeepSeekProviderAccess(name: string) {
      const family = new Set(["deepseek", "deepseek-flash", "deepseek-pro"]);
      let changed = false;
      settings.providers = settings.providers.map((provider) => {
        if ((name === "deepseek" ? family.has(provider.name) : provider.name === name) && provider.recommendedUpgradeAvailable) {
          changed = true;
          return {
            ...provider,
            kind: "anthropic",
            baseUrl: "https://api.deepseek.com/anthropic",
            thinking: provider.thinking || "enabled",
            webSearch: provider.webSearch ?? true,
            serverWebSearchCapability: true,
            recommendedUpgradeAvailable: false,
          };
        }
        return provider;
      });
      if (!changed) throw new Error(`DeepSeek provider ${name} is not eligible for upgrade`);
      return "";
    },
    async AddProviderPresetAccess(id: string, key: string) {
      const preset = settings.providerPresets.find((p) => p.id === id);
      if (!preset) throw new Error(`unknown provider preset ${id}`);
      const next = cloneMockProviderTemplates(id, key);
      if (!next) throw new Error(`unknown provider preset ${id}`);
      for (const provider of next) {
        const i = settings.providers.findIndex((x) => x.name === provider.name);
        if (i >= 0) settings.providers[i] = { ...settings.providers[i], ...provider, keySet: provider.keySet || settings.providers[i].keySet };
        else settings.providers.push(provider);
      }
      preset.added = true;
      preset.status = "installed";
      preset.statusProviderNames = [...preset.providerNames];
      preset.keySet = preset.keySet || !!key.trim();
      preset.configured = !preset.requiresKey || preset.keySet;
      return "";
    },
    async ResetProviderPresetAccess(id: string) {
      const preset = settings.providerPresets.find((p) => p.id === id);
      if (!preset) throw new Error(`unknown provider preset ${id}`);
      const next = cloneMockProviderTemplates(id, "");
      if (!next) throw new Error(`unknown provider preset ${id}`);
      for (const provider of next) {
        const i = settings.providers.findIndex((x) => x.name === provider.name);
        if (i < 0) throw new Error(`provider preset ${id} cannot be reset because no same-name provider exists`);
        const existing = settings.providers[i];
        settings.providers[i] = {
          ...provider,
          added: true,
          keySet: existing.apiKeyEnv === provider.apiKeyEnv ? existing.keySet : provider.keySet,
        };
      }
      preset.added = true;
      preset.status = "installed";
      preset.statusProviderNames = [...preset.providerNames];
      preset.keySet = preset.keySet || next.every((provider) => settings.providers.some((item) => item.name === provider.name && item.keySet));
      preset.configured = !preset.requiresKey || preset.keySet;
    },
    async FetchProviderModels(p: ProviderView) {
      if (!p.baseUrl.trim()) throw new Error(t("settings.fetchModelsMissingBaseUrl"));
      if (providerRequiresKey(p) && !p.apiKeyEnv.trim()) throw new Error(t("settings.fetchModelsMissingKeyEnv"));
      await delay(350);
      if (p.baseUrl.includes("deepseek")) return ["deepseek-v4-flash", "deepseek-v4-pro"];
      if (p.baseUrl.includes("token-plan")) return ["mimo-v2.5", "mimo-v2.5-pro"];
      if (p.baseUrl.includes("xiaomimimo")) return ["mimo-v2.5-pro", "mimo-v2.5"];
      return ["gpt-5", "gpt-5-mini", "qwen3-coder"];
    },
    async FetchProviderModelCatalogDraft(p: ProviderView, _key: string) {
      return this.FetchProviderModelCatalog(p);
    },
    async TestProviderModel(_p: ProviderView, _model: string, _key: string) {},
    async FetchProviderModelCatalog(p: ProviderView) {
      const models = await this.FetchProviderModels(p);
      return models.map((model) => ({
        model,
        inputModalities: p.modelCapabilities?.find((item) => item.model === model)?.inputModalities ?? [],
        state: p.modelCapabilities?.find((item) => item.model === model)?.state ?? "unknown",
        source: "adapter",
      }));
    },
    async FetchAllProviderModels(providers: ProviderView[]) {
      const out: Record<string, string[]> = {};
      for (const p of providers) {
        try {
          out[p.name] = await this.FetchProviderModels(p);
        } catch {
          out[p.name] = [];
        }
      }
      return out;
    },
    async FetchAllProviderModelCatalogs(providers: ProviderView[]) {
      const out: Record<string, ProviderModelCapabilityView[]> = {};
      for (const p of providers) {
        try {
          out[p.name] = await this.FetchProviderModelCatalog(p);
        } catch {
          out[p.name] = [];
        }
      }
      return out;
    },
    async DeleteProvider(name: string) {
      settings.providers = settings.providers.filter((p) => p.name !== name);
    },
    async RemoveProviderAccess(name: string) { settings.providers = removeProviderAccessesForMock(settings.providers, [name]); },
    async RemoveProviderAccesses(names: string[]) { settings.providers = removeProviderAccessesForMock(settings.providers, names); },
    async SaveProviderKey(apiKeyEnv: string, _value: string) {
      settings.providers.forEach((p) => {
        if (p.apiKeyEnv === apiKeyEnv) p.keySet = true;
      });
      return "";
    },
    async SetProviderKey(apiKeyEnv: string, _value: string) {
      settings.providers.forEach((p) => {
        if (p.apiKeyEnv === apiKeyEnv) p.keySet = true;
      });
      return "";
    },
    async ClearProviderKey(apiKeyEnv: string) {
      settings.providers.forEach((p) => {
        if (p.apiKeyEnv === apiKeyEnv) p.keySet = false;
      });
    },
    async SetPermissionMode(mode: string) {
      settings.permissions.mode = mode;
    },
    async AddPermissionRule(list: string, rule: string) {
      const k = list as "allow" | "ask" | "deny";
      if (settings.permissions[k] && !settings.permissions[k].includes(rule)) settings.permissions[k].push(rule);
    },
    async RemovePermissionRule(list: string, rule: string) {
      const k = list as "allow" | "ask" | "deny";
      settings.permissions[k] = settings.permissions[k].filter((r) => r !== rule);
    },
        async ReloadSettings() {},
        async SetShellPreference(prefer: string) {
          const sb = settings.sandbox;
          if (!sb) return;
          sb.shell = prefer;
          sb.resolvedShell = browserPreviewEffectiveShell(prefer);
          sb.shellReloadRequired = sb.resolvedShell !== sb.effectiveShell;
        },
        async InstallShellSupport(id: string): Promise<ShellInstallResult> {
          if (id !== "git-for-windows") throw new Error(`unknown shell support action ${id}`);
          if (browserPlatformOverride() !== "windows") return { status: "unsupported_platform", reason: "shell helper install is only available on Windows" };
          return {
            status: "manual_required",
            reason: "automatic installation is disabled because Git for Windows cannot reliably honor user scope",
            manualUrl: "https://git-scm.com/download/win",
          };
        },
        async CancelShellInstall() {},
        async SetSandbox(bash: string, network: boolean, workspaceRoot: string, allowWrite: string[], shell: string) {
          const effectiveWorkspaceRoot = workspaceRoot.trim() || cwd;
          const prev = settings.sandbox;
          const effectiveShell = browserPreviewEffectiveShell(shell);
          const shellSupport = browserPreviewShellSupport(browserPlatformOverride());
          settings.sandbox = { bash, network, workspaceRoot, allowWrite, effectiveWorkspaceRoot, effectiveWriteRoots: [effectiveWorkspaceRoot, ...allowWrite], shell, effectiveShell,
            resolvedShell: effectiveShell, shellReloadRequired: false,
            shellCapabilities: prev?.shellCapabilities ?? shellSupport.shellCapabilities, shellInstallAction: prev?.shellInstallAction ?? shellSupport.shellInstallAction,
            shellRepairGuidance: prev?.shellRepairGuidance ?? shellSupport.shellRepairGuidance,
            gitCapability: prev?.gitCapability ?? shellSupport.gitCapability, gitRepairGuidance: prev?.gitRepairGuidance ?? shellSupport.gitRepairGuidance };
        },
        async SetNetwork(n: NetworkView) {
          settings.network = n;
        },
        async SetBotSettings(b: BotSettingsView) {
          settings.bot = JSON.parse(JSON.stringify(b)) as BotSettingsView;
        },
        async SetBotConnectionToolApprovalMode(connID, mode) {
          const conn = settings.bot.connections.find((c) => c.id === connID);
          if (conn) conn.toolApprovalMode = mode as any;
        },
        async SetBotDingtalkToolApprovalMode(mode) {
          settings.bot.dingtalk.toolApprovalMode = mode as any;
        },
        async SetBotSecret(envName: string, _value: string) {
          const name = envName.trim();
          if (settings.bot.qq.appSecretEnv === name) settings.bot.qq.secretSet = true;
          if (settings.bot.feishu.appSecretEnv === name) settings.bot.feishu.secretSet = true;
          if (settings.bot.weixin.tokenEnv === name) settings.bot.weixin.tokenSet = true;
          settings.bot.connections = settings.bot.connections.map((connection) => ({
            ...connection,
            credential: connection.credential.appSecretEnv === name || connection.credential.tokenEnv === name
              ? { ...connection.credential, secretSet: true }
              : connection.credential,
          }));
        },
        async ClearBotSecret(envName: string) {
          const name = envName.trim();
          if (settings.bot.qq.appSecretEnv === name) settings.bot.qq.secretSet = false;
          if (settings.bot.feishu.appSecretEnv === name) settings.bot.feishu.secretSet = false;
          if (settings.bot.weixin.tokenEnv === name) settings.bot.weixin.tokenSet = false;
          settings.bot.connections = settings.bot.connections.map((connection) => ({
            ...connection,
            credential: connection.credential.appSecretEnv === name || connection.credential.tokenEnv === name
              ? { ...connection.credential, secretSet: false }
              : connection.credential,
          }));
        },
        async BotRuntimeStatus() {
          const qqRunning = settings.bot.qq.enabled && settings.bot.qq.appId.trim() && settings.bot.qq.secretSet;
          const runningConnections = (qqRunning ? 1 : 0) + settings.bot.connections.filter((connection) => connection.enabled && connection.status === "connected").length;
          const dingtalkRunning = Boolean(settings.bot.dingtalk.enabled && settings.bot.dingtalk.clientId.trim() && settings.bot.dingtalk.secretSet);
          const running = settings.bot.enabled && runningConnections > 0;
          return {
            running,
            status: running ? "running" : "stopped",
            message: running ? `${runningConnections} bot connection(s) running` : "bot runtime is not started",
            connections: runningConnections,
            startedAt: running ? new Date(t0).toISOString() : "",
            platforms: {
              dingtalk: dingtalkRunning ? "running" : settings.bot.dingtalk.clientId.trim() ? "configured" : "",
              qq: qqRunning ? "running" : settings.bot.qq.appId.trim() ? "configured" : "",
              ...Object.fromEntries(settings.bot.connections
                .filter((connection) => connection.provider !== "qq")
                .map((connection) => [connection.provider, connection.enabled && connection.status === "connected" ? "running" : connection.credential.secretSet ? "configured" : ""])),
            },
          };
        },
        async StartBotConnectionInstall(provider: string, domain: string) {
          const normalizedProvider = provider === "weixin" ? "weixin" : "feishu";
          const normalizedDomain = normalizedProvider === "weixin" ? "weixin" : domain === "lark" ? "lark" : "feishu";
          return {
            ok: true,
            provider: normalizedProvider,
            domain: normalizedDomain,
            installId: `mock-${normalizedProvider}-${normalizedDomain}`,
            url: "https://example.com/reasonix-bot-qr",
            deviceCode: "MOCKDEVICE",
            userCode: normalizedProvider === "weixin" ? "" : "MOCK-CODE",
            interval: 3,
            expireIn: 300,
            message: "",
          };
        },
        async PollBotConnectionInstall(installID: string) {
          const isWeixin = installID.includes("weixin");
          const domain = installID.includes("lark") ? "lark" : isWeixin ? "weixin" : "feishu";
          const provider = isWeixin ? "weixin" : "feishu";
          const connection = {
            id: `${provider}-${domain}`,
            provider,
            domain,
            label: domain === "lark" ? "Lark" : domain === "weixin" ? "微信" : "飞书",
            enabled: true,
            status: "connected",
	            model: "",
	            toolApprovalMode: "",
	            workspaceRoot: "",
	            access: { enabled: true, allowAll: false, pairingEnabled: true, users: [provider === "weixin" ? "wxid_mock_user_001" : "ou_mock_user_001"], groups: [], approvers: [], admins: [] },
	            credential: {
              appId: provider === "feishu" ? "cli_mock" : "",
              appSecretEnv: provider === "feishu" ? (domain === "lark" ? "LARK_BOT_APP_SECRET" : "FEISHU_BOT_APP_SECRET") : "",
              accountId: provider === "weixin" ? "mock-account" : "",
              tokenEnv: provider === "weixin" ? "WEIXIN_BOT_TOKEN" : "",
              secretSet: true,
            },
            sessionMappings: [],
            lastError: "",
            createdAt: new Date().toISOString(),
            updatedAt: new Date().toISOString(),
          };
          settings.bot.connections = [...settings.bot.connections.filter((c) => c.id !== connection.id), connection];
          return { done: true, connection, status: "connected", message: "connected", error: "" };
        },
        async DiagnoseBotConnection(id: string) {
          const connection = settings.bot.connections.find((c) => c.id === id);
          const occurredAt = new Date().toISOString();
          return connection
            ? { id, label: connection.label, status: connection.enabled ? "ok" : "disabled", message: connection.enabled ? "连接配置已保存。" : "连接已保存但未启用。", messageId: "", phase: "config", code: connection.enabled ? "config_ok" : "connection_disabled", reportKind: "", reportDetail: "", occurredAt }
            : { id, label: "", status: "missing", message: "未找到连接。", messageId: "", phase: "config", code: "connection_missing", reportKind: "bot", reportDetail: JSON.stringify({ schemaVersion: 2, kind: "bot", source: "bot.runtime", label: "bot.mock.config", message: "mock missing bot connection", errorType: "BotConnectionDiagnostic", errorMessage: "bot connection record was not found", topFrame: "bot.config", occurredAt }), occurredAt };
        },
        async TestBotConnection(id: string, target?: string) {
          const diag = await this.DiagnoseBotConnection(id);
          if (target?.trim()) return { ...diag, message: `Mock test sent to ${target.trim()}`, messageId: "mock-message-id" };
          return diag;
        },
        async TestDingtalkBot() {
          const occurredAt = new Date().toISOString();
          return { id: "dingtalk", label: "DingTalk", status: "ok", message: "Mock dingtalk test sent", messageId: "mock-dingtalk-id", phase: "send", code: "dingtalk_test_send_ok", reportKind: "", reportDetail: "", occurredAt };
        },
        ...createDesktopPreferencesMock(settings),
        async SetDesktopAppearance(theme: string, style: string) {
          settings.desktopTheme = theme === "auto" || theme === "light" ? theme : "dark";
          settings.desktopThemeStyle = style;
          mockThemeMode = settings.desktopTheme as "auto" | "light" | "dark";
          if (["graphite","aurora","slate","carbon","nocturne","amber"].includes(style)) {
            mockBaseStyle = style;
          }
        },
        async SetDesktopTerminalTheme(theme: string) {
          settings.desktopTerminalTheme = theme === "dark" || theme === "light" ? theme : "auto";
        },
        async ListThemePacks() {
          const baseActive = !mockActiveThemeId;
          return mockThemePacks.map((p) => {
            const kind = p.kind || (p.builtin ? "base" : "user");
            let active = false;
            if (kind === "base") active = baseActive && p.id === mockBaseStyle;
            else active = p.id === mockActiveThemeId;
            return { ...p, active, tokens: { light: { ...(p.tokens.light || {}) }, dark: { ...(p.tokens.dark || {}) } }, recipes: { ...p.recipes } };
          });
        },
        async GetActiveThemePack() {
          // Base style ids are never active packs in the redesigned model.
          const pack = mockActiveThemeId && !["graphite","aurora","slate","carbon","nocturne","amber"].includes(mockActiveThemeId)
            ? mockThemePacks.find((p) => p.id === mockActiveThemeId)
            : null;
          return { activeThemeId: pack ? mockActiveThemeId : "", pack: pack ? { ...pack, active: true } : null };
        },
        async GetThemeExperience() {
          const pack = mockActiveThemeId && !["graphite","aurora","slate","carbon","nocturne","amber"].includes(mockActiveThemeId)
            ? mockThemePacks.find((p) => p.id === mockActiveThemeId)
            : null;
          return {
            themeMode: mockThemeMode,
            baseStyle: mockBaseStyle,
            effectiveStyle: pack?.baseStyle || mockBaseStyle,
            activeThemeId: pack ? mockActiveThemeId : "",
            activePack: pack ? { ...pack, active: true } : null,
          };
        },
        async ActivateThemePack(id: string) {
          const next = String(id || "").trim();
          if (["graphite","aurora","slate","carbon","nocturne","amber"].includes(next)) {
            throw new Error(`base style ${next} is not a theme pack; use ActivateBaseStyle`);
          }
          mockActiveThemeId = next;
        },
        async ActivateBaseStyle(style: string) {
          const s = String(style || "").trim().toLowerCase();
          if (!["graphite","aurora","slate","carbon","nocturne","amber"].includes(s)) {
            throw new Error(`unknown base style ${s}`);
          }
          mockBaseStyle = s;
          mockActiveThemeId = "";
        },
        async DisableThemePack() {
          mockActiveThemeId = "";
        },
        async RestoreGraphiteAppearance() {
          mockBaseStyle = "graphite";
          mockActiveThemeId = "";
        },
        async ResetThemePack() {
          mockActiveThemeId = "";
        },
        async SaveThemePack(input: import("./themePack").ThemeSaveInput) {
          const pack: import("./themePack").ThemePackView = {
            id: input.id,
            name: input.name,
            author: input.author,
            description: input.description,
            license: input.license,
            baseStyle: input.baseStyle,
            builtin: false,
            kind: "user",
            active: Boolean(input.activate),
            hasBackground: Boolean(
              (input.background && (input.backgroundDataUrl || input.background.image)) ||
              (input.taskBackground && (input.taskBackgroundDataUrl || input.taskBackground.image)),
            ),
            backgroundUrl: input.backgroundDataUrl || "",
            taskBackgroundUrl: input.taskBackgroundDataUrl || "",
            tokens: input.tokens || {},
            recipes: input.recipes || { density: "comfortable", corners: "soft" },
            background: input.background ?? undefined,
            taskBackground: input.taskBackground ?? undefined,
          };
          const idx = mockThemePacks.findIndex((p) => p.id === pack.id);
          if (idx >= 0) mockThemePacks[idx] = pack;
          else mockThemePacks.push(pack);
          if (input.activate) mockActiveThemeId = pack.id;
          return pack;
        },
        async DeleteThemePack(id: string) {
          mockThemePacks = mockThemePacks.filter((p) => p.id !== id || p.builtin);
          if (mockActiveThemeId === id) mockActiveThemeId = "";
        },
        async CopyThemePack(sourceID: string, newID: string, newName: string) {
          const src = mockThemePacks.find((p) => p.id === sourceID);
          if (!src) throw new Error("source theme not found");
          const pack: import("./themePack").ThemePackView = {
            ...src,
            id: newID,
            name: newName || `${src.name} Copy`,
            builtin: false,
            kind: "user",
            nameKey: undefined,
            descriptionKey: undefined,
            active: false,
          };
          mockThemePacks.push(pack);
          return pack;
        },
        async ImportThemePack(_sourcePath: string, replace: boolean) {
          if (replace) {
            return { pack: mockThemePacks[0], replaced: true };
          }
          // Simulate conflict path without re-prompting for a file on confirm.
          return { pack: mockThemePacks[0], replaced: false, needsReplace: true, pendingId: "pending-mock" };
        },
        async ExportThemePack(_id: string, _destPath: string) {
          return "";
        },
        async PickThemeBackground() {
          return "";
        },
        async SetDesktopLayoutStyle(style: string) {
          // tl1450: creation retired — the mock mirrors the Go setter, which
          // persists only classic|workbench.
          settings.desktopLayoutStyle = style === "classic" ? "classic" : "workbench";
        },
        async SetDesktopZoomFactor(factor: number) {
          mockDesktopZoomFactor = Math.min(2.0, Math.max(0.5, Number.isFinite(factor) ? factor : 1.0));
        },
        async GetDesktopZoomFactor() {
          return mockDesktopZoomFactor;
        },
        async RestartApplication() {
          // no-op in mock
        },
        async ReportDesktopWebViewReady() {
          // no-op in mock
        },
        async GetDesktopShellStatus() {
          return { trayState: "ready", backgroundCloseAvailable: true } as DesktopShellStatusView;
        },
    async SetAgentParams(temperature: number, maxSteps: number, plannerMaxSteps: number, systemPrompt: string) {
      settings.agent = { ...settings.agent, temperature, maxSteps, plannerMaxSteps, systemPrompt };
    },
    async SetCompactRatio(ratio: number) {
      if (!Number.isFinite(ratio)
        || ratio < COMPACT_RATIO_MIN_PERCENT / 100
        || ratio > COMPACT_RATIO_MAX_PERCENT / 100) {
        throw new Error(`compact ratio must be between ${COMPACT_RATIO_MIN_PERCENT / 100} and ${COMPACT_RATIO_MAX_PERCENT / 100}`);
      }
      settings.agent = { ...settings.agent, compactRatio: ratio };
    },
    async SetReasoningLanguage(lang: string) {
      const normalized = lang === "zh" || lang === "en" ? lang : "auto";
      settings.agent = { ...settings.agent, reasoningLanguage: normalized };
    },
    // ── Heartbeat mock ──
    async HeartbeatListTasks() { return mockHeartbeatTasks; },
    async HeartbeatReloadTasks() { return mockHeartbeatTasks; },
    async HeartbeatSaveTasks(tasks: unknown) { mockHeartbeatTasks = Array.isArray(tasks) ? tasks : []; },
    async HeartbeatReloadConfig() { return { revision: mockHeartbeatRevision, etag: `mock-${mockHeartbeatRevision}`, tasks: mockHeartbeatTasks }; },
    async HeartbeatSaveConfig(update: unknown) {
      const tasks = (update as { tasks?: unknown[] } | null)?.tasks;
      mockHeartbeatTasks = Array.isArray(tasks) ? tasks : [];
      mockHeartbeatRevision += 1;
      return { revision: mockHeartbeatRevision, etag: `mock-${mockHeartbeatRevision}`, tasks: mockHeartbeatTasks };
    },
    async HeartbeatTriggerNow(_id: string) {},
    async HeartbeatGenerateID() { return "mock-" + Date.now().toString(36); },
    async ListTasks() { return []; },
    async CurrentTaskSessionID() { return ""; },
    async ListTasksForSession() { return []; },
    async GetTask() { return null; },
    async ListTaskEvents() { return []; },
    async StopTask() { return { schema_version: 1, command: "stop", task_id: "", accepted: false, idempotent: false, error: { code: "mock", message: "not available in browser mock" } }; },
    async CancelTask() { return { schema_version: 1, command: "cancel", task_id: "", accepted: false, idempotent: false, error: { code: "mock", message: "not available in browser mock" } }; },
    async RequeueTask() { return { schema_version: 1, command: "requeue", task_id: "", accepted: false, idempotent: false, error: { code: "mock", message: "not available in browser mock" } }; },
    async OpenTaskSession() { return { schema_version: 1, command: "open_session", task_id: "", accepted: false, idempotent: false, error: { code: "mock", message: "not available in browser mock" } }; },
    async ListTasksForTab() { return []; },
    ...makeMockTaskCatalogBindings(),
    async ListTaskEventsForTab() { return []; },
    async StopTaskForTab() { return { schema_version: 1, command: "stop", task_id: "", accepted: false, idempotent: false, error: { code: "mock", message: "not available in browser mock" } }; },
    async CancelTaskForTab() { return { schema_version: 1, command: "cancel", task_id: "", accepted: false, idempotent: false, error: { code: "mock", message: "not available in browser mock" } }; },
    async RequeueTaskForTab() { return { schema_version: 1, command: "requeue", task_id: "", accepted: false, idempotent: false, error: { code: "mock", message: "not available in browser mock" } }; },
    async OpenTaskSessionForTab() { return { schema_version: 1, command: "open_session", task_id: "", accepted: false, idempotent: false, error: { code: "mock", message: "not available in browser mock" } }; },
    async SetTrayLocale(_locale: "en" | "zh" | "zh-TW") {},
    async SetAutoApproveTools(on: boolean) {
      await this.SetToolApprovalMode(on ? "yolo" : "ask");
    },
    async SetBypass(on: boolean) {
      await this.SetAutoApproveTools(on);
    },
    async BuildTime() {
      return "unknown";
    },
    async Version() {
      return "v1.0.0 (browser dev)";
    },
    async CheckUpdate(channel: string) {
      void channel;
      // Keep the default browser preview focused on the primary product surface.
      // Updater methods remain mocked for explicit updater-flow tests.
      return {
        available: false,
        current: "v1.0.0",
        latest: "v1.0.0",
        notes: "",
        channel: "stable",
        canSelfUpdate: false,
        manualOnly: true,
        installMode: "manual",
        manualReason: "browser preview",
        downloaded: false,
        downloadUrl: "",
        assetSize: 0,
      };
    },
    async ForkListReleases() {
      // Browser preview: an empty list hides the version page's release section.
      return { releases: [], failed: false };
    },
    async ApplyUpdateRequest(channel: string, expectedVersion: string, requestId: string) {
      void channel;
      const selectedChannel = "stable";
      const total = 12_345_678;
      for (let r = 0; r <= total; r += 1_800_000) {
        emitUpdater({ requestId, version: expectedVersion, channel: selectedChannel, phase: "downloading", received: Math.min(r, total), total });
        await delay(120);
      }
      emitUpdater({ requestId, version: expectedVersion, channel: selectedChannel, phase: "verifying", received: total, total });
      await delay(300);
      emitUpdater({ requestId, version: expectedVersion, channel: selectedChannel, phase: "installing", received: total, total });
      await delay(300);
      emitUpdater({ requestId, version: expectedVersion, channel: selectedChannel, phase: "relaunching", received: 0, total: 0 });
    },
    // tl1680: the fork one-click update rides the same progress phases, so the
    // browser mock mirrors ForkApplyUpdate with the identical phase sequence.
    async ForkApplyUpdate(expectedVersion: string, requestId: string) {
      const selectedChannel = "stable";
      const total = 12_345_678;
      for (let r = 0; r <= total; r += 1_800_000) {
        emitUpdater({ requestId, version: expectedVersion, channel: selectedChannel, phase: "downloading", received: Math.min(r, total), total });
        await delay(120);
      }
      emitUpdater({ requestId, version: expectedVersion, channel: selectedChannel, phase: "verifying", received: total, total });
      await delay(300);
      emitUpdater({ requestId, version: expectedVersion, channel: selectedChannel, phase: "installing", received: total, total });
      await delay(300);
      emitUpdater({ requestId, version: expectedVersion, channel: selectedChannel, phase: "relaunching", received: 0, total: 0 });
    },
    async AbandonPendingUpdate() {},
    async OpenDownloadPage() {
      if (typeof window !== "undefined") {
        window.open(FORK_RELEASES_URL, "_blank", "noopener");
      }
    },
    async OpenUserConfigPath() {},
    async ReloadUserConfig() {
      return { configWarnings: [], configWarningsRevision: 0, configPath: "" };
    },
    // Dev seam: match the backend's provider-agnostic onboarding predicate.
    async NeedsOnboarding() {
      return !settings.providers.some((p) => p.models.length > 0 && providerIsConfigured(p));
    },
    async ConnectKey(apiKey: string) {
      if (!apiKey.trim()) throw new Error("key is required");
      // Match the production onboarding path: saving a DeepSeek key also
      // restores the current official provider template instead of merely
      // marking a possibly stale legacy entry as configured.
      await this.AddOfficialProviderAccess("deepseek", apiKey);
      await delay(300);
      return "";
    },
    async ReportCrash() { await delay(300); },
    async CrashPendingDiagnostics() { return { count: 0, capacity: 10, retentionDays: 14, atCapacity: false }; },
    async CrashAnalysisAvailability() { return { sourceReady: false, ghAuthenticated: false, workspaceReady: false, ready: false }; },
    async StartCrashAnalysis() { throw new Error("one-click analysis is unavailable in the browser mock"); },
    async HangAnalysisAvailability() { return { verdict: "unknown", hung: false, ready: false }; },
    async StartHangAnalysis() { throw new Error("hang analysis is unavailable in the browser mock"); },
    async CrashAnalysisProgress() { return { active: false, running: false, done: false }; },
    async PendingCrashSnapshot() { return { count: 0 }; },
    async ClearPendingCrashReports() { return 0; },
    async RecordUIPerf() {},
    // Tab management mocks.
    async ListTabs() {
      return mockTabs.map((tab) => ({ ...tab }));
    },
    async OpenProjectTab(workspaceRoot: string, _topicID: string) {
      const existing = mockTabs.find((tab) => tab.scope === "project" && tab.workspaceRoot === workspaceRoot && tab.topicId === _topicID);
      if (existing) {
        const active = { ...existing, active: true, running: mockTopicRunsInScenario(_topicID) };
        mockTabs = mockTabs.map((tab) => (tab.id === existing.id ? active : { ...tab, active: false }));
        return { ...active };
      }
      const pruned = restoreMockPrunedTab("project", workspaceRoot, _topicID);
      if (pruned) {
        const restored = { ...pruned, active: true, running: mockTopicRunsInScenario(_topicID) };
        mockTabs = [...mockTabs.map((item) => ({ ...item, active: false })), restored];
        return { ...restored };
      }
      const defaultToolApprovalMode = normalizeToolApprovalMode(settings.defaultToolApprovalMode);
      const tab: TabMeta = {
        id: "tab_" + Date.now(),
        scope: "project",
        workspaceRoot,
        workspaceName: workspaceRoot.split("/").filter(Boolean).pop() ?? workspaceRoot,
        workspacePath: workspaceRoot,
        gitBranch: "main",
        topicId: _topicID,
        topicTitle: topicLabel(_topicID, t("mock.newSession")),
        sessionPath: `/mock/sessions/${_topicID}.jsonl`,
        projectColor: mockProjectTree.find((node) => node.root === workspaceRoot)?.projectColor,
        label: mockModelLabel(settings.defaultModel),
        ready: true,
        running: mockTopicRunsInScenario(_topicID),
        mode: modeWithAutoApproveTools("normal", defaultToolApprovalMode === "yolo"),
        collaborationMode: "normal",
        toolApprovalMode: defaultToolApprovalMode,
        tokenMode: "full",
        active: true,
        cwd: workspaceRoot,
      };
      mockTabs = [...mockTabs.map((item) => ({ ...item, active: false })), tab];
      return { ...tab };
    },
    async IsolatedWorktreeAvailability(workspaceRoot: string) {
      return workspaceRoot
        ? { available: true, repoRoot: workspaceRoot, branch: "main", sourceDirty: false }
        : { available: false, reason: "project folder is required" };
    },
    async DeliveryWorktreeAvailability(workspaceRoot: string) {
      return this.IsolatedWorktreeAvailability(workspaceRoot);
    },
    ...makeMockQualityFloorBindings(() => mockTabs, (next) => { mockTabs = next; }),
    async SetAgentPreset(_preset: string) {},
    async SetAgentPresetForTab(_tabID: string, _preset: string) {},
    async SetTokenMode(_mode: string) {},
    async SetTokenModeForTab(_tabID: string, _mode: string) {},
    async CreateIsolatedWorktree(workspaceRoot: string) {
      if (!workspaceRoot) throw new Error("project folder is required");
      const suffix = Date.now().toString(36);
      const isolatedRoot = `/mock/reasonix-worktrees/${suffix}/${workspaceRoot.split("/").filter(Boolean).pop() ?? "project"}`;
      const topicID = `topic_worktree_${suffix}`;
      const tab = await this.OpenProjectTab(isolatedRoot, topicID);
      tab.isolatedWorktree = true;
      tab.gitBranch = `reasonix/isolated-${suffix}`;
      mockTabs = mockTabs.map((candidate) => candidate.id === tab.id ? { ...tab } : candidate);
      return {
        workspaceRoot: isolatedRoot,
        worktreeRoot: isolatedRoot,
        sourceRoot: workspaceRoot,
        branch: tab.gitBranch,
        sourceDirty: false,
        tab,
      };
    },
    async CreateDeliveryWorktree(workspaceRoot: string) {
      return this.CreateIsolatedWorktree(workspaceRoot);
    },
    ...makeMockWorktreeMergeBindings(() => mockTabs, (next) => { mockTabs = next; }),
    async OpenGlobalTab(_topicID: string) {
      const existing = mockTabs.find((tab) => tab.scope === "global" && tab.topicId === _topicID);
      if (existing) {
        setMockActiveTab(existing.id);
        return { ...existing, active: true };
      }
      const defaultToolApprovalMode = normalizeToolApprovalMode(settings.defaultToolApprovalMode);
      const tab: TabMeta = {
        id: "tab_" + Date.now(),
        scope: "global",
        workspaceRoot: globalWorkspaceRoot,
        workspaceName: "Global",
        workspacePath: globalWorkspaceRoot,
        topicId: _topicID,
        topicTitle: topicLabel(_topicID, "Global"),
        sessionPath: `/mock/sessions/${_topicID}.jsonl`,
        label: mockModelLabel(settings.defaultModel),
        ready: true,
        running: false,
        mode: modeWithAutoApproveTools("normal", defaultToolApprovalMode === "yolo"),
        collaborationMode: "normal",
        toolApprovalMode: defaultToolApprovalMode,
        tokenMode: "full",
        active: true,
        cwd: globalWorkspaceRoot,
      };
      mockTabs = [...mockTabs.map((item) => ({ ...item, active: false })), tab];
      return { ...tab };
    },
    async OpenTopicSession(scope: string, workspaceRoot: string, topicID: string, sessionPath: string) {
      const tab = scope === "project"
        ? await this.OpenProjectTab(workspaceRoot, topicID)
        : await this.OpenGlobalTab(topicID);
      const active = { ...tab, sessionPath };
      mockTabs = mockTabs.map((item) => (item.id === tab.id ? active : item));
      return { ...active };
    },
    async EnsureBlankTab(scope: string, workspaceRoot: string) {
      const targetScope = scope === "project" && workspaceRoot ? "project" : "global";
      const targetRoot = targetScope === "project" ? workspaceRoot : "";
      const existing = mockTabs.find((tab) =>
        tab.scope === targetScope &&
        (targetScope === "global" || tab.workspaceRoot === targetRoot) &&
        !tab.running &&
        mockTopicIsBlank(tab.topicId)
      );
      if (existing) {
        setMockActiveTab(existing.id);
        return { ...existing, active: true };
      }
      const topic = await this.CreateTopic(targetScope, targetRoot, "");
      return targetScope === "global" ? this.OpenGlobalTab(topic.id) : this.OpenProjectTab(targetRoot, topic.id);
    },
    async ActivateTopic(scope: string, workspaceRoot: string, topicID: string, sessionPath: string) {
      const tab = sessionPath
        ? await this.OpenTopicSession(scope, workspaceRoot, topicID, sessionPath)
        : scope === "project"
          ? await this.OpenProjectTab(workspaceRoot, topicID)
          : await this.OpenGlobalTab(topicID);
      pruneMockTabsTo(tab.id);
      return { ...mockTabs[0] };
    },
    async StartTopicActivation(req: TopicActivationRequest): Promise<TopicActivationTicket> {
      // Mirror the real two-phase contract: the surface switches synchronously
      // (same open + single-tab prune as ActivateTopic), the terminal event
      // lands asynchronously on the mock "topic:activation" listeners, and a
      // superseded pending activation is cancelled at supersede time.
      const tab = req.sessionPath
        ? await this.OpenTopicSession(req.scope, req.workspaceRoot, req.topicId, req.sessionPath)
        : req.scope === "project"
          ? await this.OpenProjectTab(req.workspaceRoot, req.topicId)
          : await this.OpenGlobalTab(req.topicId);
      pruneMockTabsTo(tab.id);
      const requestId = req.requestId?.trim() || `mock-act-${++mockTopicActivationCounter}`;
      const previous = mockPendingTopicActivation;
      mockPendingTopicActivation = { requestId, tabId: tab.id };
      if (previous && previous.requestId !== requestId) {
        __emitMockTopicActivation({ requestId: previous.requestId, tabId: previous.tabId, phase: "cancelled" });
      }
      __emitMockTopicActivation({ requestId, tabId: tab.id, phase: "starting" });
      const meta = { ...mockTabs[0] };
      window.setTimeout(() => {
        if (mockPendingTopicActivation?.requestId !== requestId) return;
        mockPendingTopicActivation = undefined;
        __emitMockTopicActivation({ requestId, tabId: tab.id, phase: "ready" });
      }, 0);
      return { requestId, tabId: tab.id, meta };
    },
    async EnsureBlankSurface(scope: string, workspaceRoot: string) {
      const tab = await this.EnsureBlankTab(scope, workspaceRoot);
      pruneMockTabsTo(tab.id);
      return { ...mockTabs[0] };
    },
    async SetActiveTab(_tabID: string) {
      const tab = mockTabs.find((item) => item.id === _tabID);
      if (!tab) throw new Error(`tab ${_tabID} not found`);
      setMockActiveTab(_tabID);
      if (!tab.remote) queueMockTopicRuntime(tab);
    },
    async ReorderTabs(_tabIDs: string[]) {
      const byId = new Map(mockTabs.map((tab) => [tab.id, tab]));
      const ordered = _tabIDs.map((id) => byId.get(id)).filter((tab): tab is TabMeta => Boolean(tab));
      if (ordered.length === mockTabs.length) mockTabs = ordered;
    },
    async CloseTab(_tabID: string) {
      if (mockTabs.length <= 1) return;
      const terminalIDs = mockTerminalSessions
        .filter((session) => mockTerminalTabIDs.get(session.id) === _tabID)
        .map((session) => session.id);
      mockTerminalSessions = mockTerminalSessions.filter((session) => !terminalIDs.includes(session.id));
      terminalIDs.forEach((id) => {
        mockTerminalOutput.delete(id);
        mockTerminalTabIDs.delete(id);
        __emitMockTerminalExit({ id, exitCode: 0, removed: true });
      });
      const wasActive = mockTabs.some((tab) => tab.id === _tabID && tab.active);
      mockTabs = mockTabs.filter((tab) => tab.id !== _tabID);
      if (wasActive && mockTabs.length > 0 && !mockTabs.some((tab) => tab.active)) {
        mockTabs[mockTabs.length - 1] = { ...mockTabs[mockTabs.length - 1], active: true };
      }
    },
    async TerminalWorkspaceForTab(tabID: string) {
      const tab = mockTabs.find((candidate) => candidate.id === tabID) ?? mockTabs.find((candidate) => candidate.active);
      const sessions = tab ? mockTerminalSessions.filter((session) => mockTerminalTabIDs.get(session.id) === tab.id) : [];
      return {
        available: true,
        readOnly: Boolean(tab?.readOnly),
        sessions: sessions.map((session) => ({ ...session })),
        shells: [
          { id: "default", label: "Default shell" },
          { id: "bash", label: "bash" },
          { id: "zsh", label: "zsh" },
        ],
      };
    },
    async TerminalOutputForTab(tabID: string, sessionID: string) {
      if (mockTerminalTabIDs.get(sessionID) !== tabID) return "";
      return mockTerminalOutput.get(sessionID) ?? "";
    },
    async CreateTerminalForTab(tabID: string, relativePath: string, shellID: string) {
      const tab = mockTabs.find((candidate) => candidate.id === tabID) ?? mockTabs.find((candidate) => candidate.active);
      if (tab?.readOnly) throw new Error("channel session is read-only");
      const id = `term-mock-${Date.now()}-${Math.random().toString(16).slice(2)}`;
      const session: TerminalSessionView = {
        id,
        title: shellID || "Default shell",
        shell: shellID || "default",
        cwd: `${tab?.cwd || cwd}/${relativePath || "."}`.replace(/\/\.\/?$/, ""),
        createdAt: Date.now(),
        running: true,
      };
      mockTerminalSessions = [...mockTerminalSessions, session];
      mockTerminalOutput.set(id, "Reasonix terminal ready\r\n");
      mockTerminalTabIDs.set(id, tabID);
      window.setTimeout(() => __emitMockTerminalOutput({ id, data: mockTerminalBytes("Reasonix terminal ready\r\n") }), 0);
      return { ...session };
    },
    async WriteTerminalForTab(_tabID: string, sessionID: string, data: string) {
      const session = mockTerminalSessions.find((candidate) => candidate.id === sessionID);
      if (!session?.running) throw new Error("terminal session has exited");
      mockTerminalOutput.set(sessionID, `${mockTerminalOutput.get(sessionID) ?? ""}${data}`);
      window.setTimeout(() => __emitMockTerminalOutput({ id: sessionID, data: mockTerminalBytes(data) }), 0);
    },
    async ResizeTerminalForTab() {},
    async CloseTerminalForTab(_tabID: string, sessionID: string) {
      mockTerminalSessions = mockTerminalSessions.filter((session) => session.id !== sessionID);
      mockTerminalOutput.delete(sessionID);
      mockTerminalTabIDs.delete(sessionID);
      __emitMockTerminalExit({ id: sessionID, exitCode: 0, removed: true });
    },
    async RenameTerminalForTab(_tabID: string, sessionID: string, title: string) {
      mockTerminalSessions = mockTerminalSessions.map((session) => session.id === sessionID ? { ...session, title } : session);
    },
    async ListProjectTree() {
      return cloneProjectTree();
    },
    async RenameProject(workspaceRoot: string, title: string) {
      const node = workspaceRoot
        ? mockProjectTree.find((item) => item.root === workspaceRoot)
        : mockProjectTree.find((item) => item.kind === "global_folder");
      if (node) node.label = title.trim() || (node.kind === "global_folder" ? "Global" : node.label);
    },
    async SetProjectColor(workspaceRoot: string, color: string) {
      const node = workspaceRoot
        ? mockProjectTree.find((item) => item.root === workspaceRoot)
        : mockProjectTree.find((item) => item.kind === "global_folder");
      if (!node) return;
      node.projectColor = color || undefined;
      for (const child of projectChildren(node)) child.projectColor = node.projectColor;
      mockTabs = mockTabs.map((tab) =>
        (workspaceRoot ? tab.workspaceRoot === workspaceRoot : tab.scope === "global")
          ? { ...tab, projectColor: node.projectColor }
        : tab,
      );
    },
    async SetProjectPinned(workspaceRoot: string, pinned: boolean) {
      setMockProjectPinned(workspaceRoot, pinned);
    },
    async ReorderProjects(workspaceRoots: string[]) {
      const projects = mockProjectTree.filter((node) => node.kind === "project");
      const globals = mockProjectTree.filter((node) => node.kind === "global_folder");
      if (!workspaceRoots.includes(GLOBAL_PROJECT_ORDER_KEY)) {
        if (workspaceRoots.length !== projects.length) return;
        const byRoot = new Map(projects.map((node) => [node.root, node]));
        const ordered = workspaceRoots.map((root) => byRoot.get(root)).filter((node): node is ProjectNode => Boolean(node));
        if (ordered.length !== projects.length) return;
        mockProjectTree.splice(0, mockProjectTree.length, ...globals, ...ordered);
        return;
      }
      const byKey = new Map<string, ProjectNode>();
      for (const node of projects) {
        if (node.root) byKey.set(node.root, node);
      }
      for (const node of globals) byKey.set(GLOBAL_PROJECT_ORDER_KEY, node);
      const seen = new Set<string>();
      const ordered: ProjectNode[] = [];
      for (const key of workspaceRoots) {
        if (seen.has(key)) return;
        const node = byKey.get(key);
        if (!node) return;
        seen.add(key);
        ordered.push(node);
      }
      if (ordered.length !== projects.length + globals.length) return;
      mockProjectTree.splice(0, mockProjectTree.length, ...ordered);
    },
    async RequestOwnershipFromRemote(_workspaceRoot: string, _topicID: string) {
      // mock: no-op
    },
    async LatestSessionWorkspace() {
      // mock: browser dev has no session stores; the option stays hidden.
      return { path: "", usable: false, sessionTitle: "", lastActivityAt: 0 };
    },
    async CreateTopic(_scope: string, _workspaceRoot: string, title: string) {
      const now = Date.now();
      const id = "topic_" + now + "_" + (++mockTopicIdCounter);
      const topicTitle = title.trim() || t("mock.newSession");
      const parent = _scope === "global"
        ? ensureMockGlobalFolder()
        : mockProjectTree.find((node) => node.root === _workspaceRoot);
      if (parent) {
        const global = parent.kind === "global_folder";
        parent.children = [{
          key: parent.kind === "global_folder" ? "global_topic_" + id : "topic_" + id,
          kind: global ? "global_topic" : "topic",
          label: topicTitle,
          root: parent.root,
          topicId: id,
          projectColor: parent.projectColor,
          createdAt: now,
        }, ...projectChildren(parent)];
      }
      return { id, title: topicTitle, createdAt: now };
    },
    async RenameTopic(topicID: string, title: string) {
      const topic = findMockTopic(topicID);
      const nextTitle = title.trim();
      if (!topic || !nextTitle) return;
      const activePrefix = topic.label?.startsWith("● ") ? "● " : "";
      topic.label = `${activePrefix}${nextTitle}`;
      mockTabs = mockTabs.map((tab) =>
        tab.topicId === topicID ? { ...tab, topicTitle: nextTitle } : tab,
      );
    },
    async AIRenameSession(topicID: string) { return mockAIRenameSession(findMockTopic(topicID)); },
    async DeleteTopic(topicID: string) {
      deleteMockTopic(topicID);
    },
    async TrashTopic(topicID: string) {
      deleteMockTopic(topicID);
    },
    // tl1367: browser-dev mock — probes never busy, same no-gating stance as
    // the mock archive endpoints.
    async ProbeSessionOccupancy(_sessionPath: string): Promise<SessionOccupancyInfo> {
      return { busy: false };
    },
    // tl1240: browser mock — same shape as the Go endpoint, no gating.
    async BatchTrashTopics(topicIDs: string[]) {
      const items = topicIDs.map((topicID) => {
        const known = findMockTopic(topicID) != null;
        if (known) deleteMockTopic(topicID);
        return { topicId: topicID, ok: known, ...(known ? {} : { error: "topic not found" }) };
      });
      return {
        items,
        succeeded: items.filter((item) => item.ok).length,
        failed: items.filter((item) => !item.ok).length,
        totalMs: 0,
      };
    },
    async BatchMoveToGroup(_scope: string, _workspaceRoot: string, topicIDs: string[], groupID: string, groupTitle: string) {
      const id = groupID || `collab-${groupTitle.toLowerCase()}`;
      const items = topicIDs.map((topicID) => ({ topicId: topicID, ok: true }));
      return {
        items,
        succeeded: items.length,
        failed: 0,
        group: { id, title: groupTitle || id, topicIds: [...topicIDs] },
      };
    },
    async SetTopicPinned(topicID: string, pinned: boolean) {
      setMockTopicPinned(topicID, pinned);
    },
    ...makeMockProjectTreeOrganizationBindings(mockProjectTree),
    async SaveWindowState(_state) {
      // no-op in browser dev — no real window geometry to persist
    },
    async ContextPanel(_tabID: string) {
      const now = Date.now();
      const currency = "¥";
      const cost = (usd: number) => currency === "¥" ? Number((usd * 7.15).toFixed(4)) : usd;
      return {
        usedTokens: 42124,
        windowTokens: 128000,
        promptTokens: 22134,
        completionTokens: 12345,
        totalTokens: 34479,
        reasoningTokens: 7521,
        cacheHitTokens: 87000,
        cacheMissTokens: 13000,
        sessionCacheHitTokens: 87000,
        sessionCacheMissTokens: 13000,
        sessionCompletionTokens: 12345,
        requestCount: 10,
        elapsedMs: 33 * 60 * 1000,
        sessionCost: cost(0.018),
        sessionCurrency: currency,
        sessionCostUsd: cost(0.018),
        sessionCostQuote: {
          original: { amount: String(cost(0.018)), currency: "CNY" },
          selected: { amount: String(cost(0.018)), currency: "CNY" },
          estimated: true,
          costComplete: true,
          displayComplete: true,
          complete: true,
          displayStatus: "matched",
          aggregateMode: "single_currency",
          rateBand: "mixed",
        },
        sources: {
          executor: {
            promptTokens: 24100,
            completionTokens: 8300,
            totalTokens: 32400,
            reasoningTokens: 5200,
            cacheHitTokens: 76000,
            cacheMissTokens: 9000,
            requestCount: 4,
            sessionCost: cost(0.0124),
            sessionCurrency: currency,
            sessionCostUsd: cost(0.0124),
          },
          planner: {
            promptTokens: 1800,
            completionTokens: 600,
            totalTokens: 2400,
            reasoningTokens: 420,
            cacheHitTokens: 3400,
            cacheMissTokens: 700,
            requestCount: 1,
            sessionCost: cost(0.0011),
            sessionCurrency: currency,
            sessionCostUsd: cost(0.0011),
          },
          subagent: {
            promptTokens: 4200,
            completionTokens: 2100,
            totalTokens: 6300,
            reasoningTokens: 1500,
            cacheHitTokens: 6100,
            cacheMissTokens: 2100,
            requestCount: 2,
            sessionCost: cost(0.0032),
            sessionCurrency: currency,
            sessionCostUsd: cost(0.0032),
          },
          compaction: {
            promptTokens: 2600,
            completionTokens: 700,
            totalTokens: 3300,
            reasoningTokens: 260,
            cacheHitTokens: 1100,
            cacheMissTokens: 900,
            requestCount: 1,
            sessionCost: cost(0.0009),
            sessionCurrency: currency,
            sessionCostUsd: cost(0.0009),
          },
          classifier: {
            promptTokens: 900,
            completionTokens: 120,
            totalTokens: 1020,
            reasoningTokens: 70,
            cacheHitTokens: 300,
            cacheMissTokens: 250,
            requestCount: 1,
            sessionCost: cost(0.0003),
            sessionCurrency: currency,
            sessionCostUsd: cost(0.0003),
          },
          title: {
            promptTokens: 420,
            completionTokens: 80,
            totalTokens: 500,
            reasoningTokens: 20,
            cacheHitTokens: 100,
            cacheMissTokens: 50,
            requestCount: 1,
            sessionCost: cost(0.0001),
            sessionCurrency: currency,
            sessionCostUsd: cost(0.0001),
          },
        },
        mock: true,
        readFiles: [
          { path: "README.md", turn: 2, time: now - 34 * 60 * 1000 },
          { path: "go.mod", turn: 3, time: now - 30 * 60 * 1000 },
          { path: "desktop/file.go", turn: 5, time: now - 13 * 60 * 1000, offset: 0, limit: 180 },
          { path: "internal/event.go", turn: 6, time: now - 4 * 60 * 1000, offset: 120, limit: 80, truncated: true },
        ],
        changedFiles: [
          { path: t("mock.changedFile1Path"), sources: ["session"], gitStatus: "modified", turns: [5, 6], latestPrompt: t("mock.changedFile1Prompt"), latestTime: now - 2 * 60 * 1000 },
          { path: t("mock.changedFile2Path"), sources: ["session"], gitStatus: "added", turns: [6], latestPrompt: t("mock.changedFile2Prompt"), latestTime: now - 60 * 1000 },
        ],
      };
    },
    // ── Remote (SSH) mock ──
    async RemoteHosts() {
      return mockRemoteHosts.slice();
    },
    async AddRemoteHost(input) {
      const view = mockRemoteHostView(input.label, input);
      mockRemoteHosts = [...mockRemoteHosts.filter((h) => h.id !== view.id), view];
      return view;
    },
    async UpdateRemoteHost(id, input) {
      const previous = mockRemoteHosts.find((h) => h.id === id);
      const view = mockRemoteHostView(id, input, previous);
      mockRemoteHosts = mockRemoteHosts.map((h) => (h.id === id ? view : h));
      return view;
    },
    async RemoveRemoteHost(id) {
      mockRemoteHosts = mockRemoteHosts.filter((h) => h.id !== id);
      delete mockRemoteConn[id];
    },
    async ScanSSHConfig() {
      return [
        { label: "gpu-box", host: "gpu-box", port: 0, user: "", identityFile: "", proxyJump: "", defaultWorkspace: "", serveInstall: "auto", credentialMode: "remote", useSSHConfig: true, preserveExistingSettings: true },
      ];
    },
    async ConnectRemoteHost(id) {
      mockRemoteConn[id] = "connecting";
      __emitMockRemote("status", { hostId: id, state: "connecting" });
      setTimeout(() => {
        mockRemoteConn[id] = "connected";
        __emitMockRemote("status", { hostId: id, state: "connected" });
      }, 300);
    },
    async DisconnectRemoteHost(id) {
      mockRemoteConn[id] = "stopped";
      __emitMockRemote("status", { hostId: id, state: "stopped" });
    },
    async RemoteConnectionStatuses() {
      return Object.entries(mockRemoteConn).map(([hostId, state]) => ({ hostId, state: state as RemoteConnectionStatus["state"] }));
    },
    async ConfirmRemoteHostKey(hostId, accept) {
      mockRemoteConn[hostId] = accept ? "connected" : "stopped";
      __emitMockRemote("status", { hostId, state: mockRemoteConn[hostId] });
    },
    async ConfirmRemoteSecret(hostId, _promptId, _secret, accept) {
      mockRemoteConn[hostId] = accept ? "connected" : "stopped";
      __emitMockRemote("status", { hostId, state: mockRemoteConn[hostId] });
    },
    async ListRemoteDir(_hostId, path) {
      const base = path.replace(/\/$/, "");
      return [
        { name: "src", path: `${base}/src`, isDir: true, size: 0, mtimeUnix: 1_700_000_000, symlink: false },
        { name: "README.md", path: `${base}/README.md`, isDir: false, size: 1024, mtimeUnix: 1_700_000_500, symlink: false },
      ];
    },
    async ReadRemoteFile(_hostId, path) {
      return { path, body: `# Mock remote file\n${path}\n`, size: 40, mtimeUnix: 1_700_000_500, truncated: false, binary: false };
    },
    async WriteRemoteFile(_hostId, _path, _body, _expectMtimeUnix) {
      return { ok: true, conflict: false, newMtimeUnix: 1_700_000_900 };
    },
    async MkdirRemote() {},
    async RenameRemotePath() {},
    async DeleteRemotePath() {},
    async RemoteForwards(hostId) {
      return mockRemoteForwards[hostId] ?? [];
    },
    async AddRemoteForward(hostId, input) {
      const view: RemoteForwardView = { id: `L:${input.localPort}`, hostId, ...input, state: "active" };
      mockRemoteForwards[hostId] = [...(mockRemoteForwards[hostId] ?? []), view];
      __emitMockRemote("forwards", { hostId, forwards: mockRemoteForwards[hostId] });
      return view;
    },
    async RemoveRemoteForward(hostId, forwardId) {
      mockRemoteForwards[hostId] = (mockRemoteForwards[hostId] ?? []).filter((f) => f.id !== forwardId);
      __emitMockRemote("forwards", { hostId, forwards: mockRemoteForwards[hostId] });
    },
    async OpenRemoteWorkspace() {},
    async PickRemoteIdentityFile() { return "~/.ssh/id_ed25519"; },
    async CheckRemotePlatform() {},
    async StopRemoteServer(hostId, workspace) {
      __emitMockRemote("server", { hostId, workspace, state: "stopped" });
    },
    async RemoteServerStatus(hostId, workspace) {
      return { hostId, workspace, state: "stopped" };
    },
    async RemoteServerLogs() {
      return "mock serve log line 1\nmock serve log line 2\n";
    },
    async RemoteLastWorkspace() {
      return "~/app";
    },
    async ScanRemoteLegacyWorkbenchData() {
      return { mirrorCount: 0, mirrorBytes: 0, trustFile: false };
    },
    async ExtensionActions() {
      return [];
    },
    async InvokeExtensionAction() {
      return "";
    },
    async SubmitExtensionForm() {},
    ...remoteProjects.bindings,
    async CleanRemoteLegacyWorkbenchData() {},
  };
}
let mockRemoteHosts: RemoteHostView[] = [
  { id: "demo", label: "demo", host: "192.168.1.10", port: 22, user: "dev", identityFile: "", proxyJump: "", defaultWorkspace: "~/app", serveInstall: "auto", credentialMode: "remote", useSSHConfig: false },
];
const mockRemoteConn: Record<string, RemoteConnectionStatus["state"]> = { demo: "connected" };
const mockRemoteForwards: Record<string, RemoteForwardView[]> = {};
