import type { RuntimeMetaSnapshot } from "./runtimeMeta";
import type { QuickCommandEntry } from "./settingsViewTypes";
import type { SessionGroup } from "./sessionCatalogTypes";
import type { ProviderCatalog } from "./providerCatalogTypes";
export type { SettingsView } from "./settingsViewTypes";
export type { ProviderProtocolEndpoint, ProviderCatalog, ProviderPresetView } from "./providerCatalogTypes";
import type { WireReadStatus } from "./readStatus";
export type { WireReadStatus } from "./readStatus";
import type { RecoveryEventFields } from "./recoveryStatus";
// Wire contract — mirrors desktop/wire.go (itself mirroring internal/serve/wire.go).
// One event channel carries every kind; `kind` discriminates the payload.
import type { HistoryServerSearch } from "./searchSources";
import type { Todo } from "./tools";
import type { ContextBudgetInfo, ContextMaintenanceInfo, WireContextMaintenance } from "./contextMaintenanceTypes";
import type { WireApproval } from "./approvalTypes";
import type { RemoteProjectNodeFields, RemoteSessionMetaFields, RemoteTabMetaFields } from "./remoteTypes";
import type { PinnedFileInfo } from "./pinnedContextBridge";
import type { RecoveryLineageView } from "./sessionRecoveryTypes";
export * from "./remoteTypes";
export type { ContextBudgetInfo, ContextMaintenanceInfo, ContextMaintenanceReceipt, WireContextMaintenance } from "./contextMaintenanceTypes";
export type { DeleteGroupsPlan, ManageSessionsGroupResult, ManageSessionsGroupView, ManageSessionsListResult, ManageSessionsProjectGroupView, ManageSessionsSessionView, ManageSessionsTopicView, ProjectGroupsSnapshot, ProjectRuntimeTopic, ProjectTopicKey, ProjectTopicPage, ProjectTopicPageRequest, ProjectTreeChangedV2, ProjectTreeOrganizationBindings, ProjectTreeReloadResult, ProjectTreeRuntimeSnapshot, ProjectTreeSnapshot, SessionCatalogBindings, SessionCatalogStatus, SessionGroup, SessionGroupMigrationResult, SessionPointer, SessionReference, SessionTopicMigrationResult } from "./sessionCatalogTypes";
export type EventKind =
  | "turn_started"
  | "reasoning"
  | "text"
  | "message"
  | "tool_dispatch"
  | "tool_result"
  | "tool_result_preview"
  | "turn_status"
  | "prompt_answered" | "prompt_closed" | "session_changed"
  | "mcp_interaction"
  | "tool_progress"
  | "usage"
  | "notice"
  | "phase"
  | "approval_request"
  | "ask_request"
  | "turn_done"
  | "compaction_started"
  | "compaction_done"
  | "compaction_progress"
  | "mcp_surface_ready"
  | "retrying"
  /** 任务1055-A1: one HTTP attempt started (dial/connect phase). attempt 0 = phase-end clear frame. */
  | "connecting"
  | "steer"
  | "guardian_assessment"
  | "extension_surface"
  | "extension_status"
  | "stream_attempt"
  | "context_maintenance"
  | "workspace_changed"
  | "turn_phase"
  | "completion_summary"
  | "read_status"
  | "tool_started"
  | "provider_unreachable"
  /** 任务580: durable inbox item consumed as a new turn's input (Text=display text, itemId=inbox item id). */
  | "user_input"
  /** 任务685: one workflow DAG node state transition (payload: workflow). */
  | "workflow_node";
export type StreamAttemptAction = "begin" | "discard" | "commit";
export type TurnStatus = "queued" | "in_progress" | "waiting_user" | "cancelling" | "completed" | "interrupted" | "failed" | "protocol_failed" | "recovery_required";
export interface TurnEventEnvelope {
  turnId: string;
  seq: number;
  status: TurnStatus | string;
  runtimeEpoch?: string;
  submissionId?: string;
  transcriptRevision?: number;
  transcriptDigest?: string;
  event: WireEvent;
}
export interface TurnEventReplayView {
  events: TurnEventEnvelope[];
  floorSeq: number;
  latestSeq: number;
  nextAfterSeq: number;
  hasMore: boolean;
  resetRequired: boolean;
  transcriptRevision?: number;
  transcriptDigest?: string;
  runtimeEpoch?: string;
}
export interface WireStreamAttempt {
  id: string;
  action: StreamAttemptAction;
  attempt?: number;
  max?: number;
  /** Fixed enum only: connection_reset | premature_eof | idle_timeout */
  reason?: string;
}
// tl2105b 增量3: one fragment's live state within a chunked compaction pass —
// the pending card's hover popover renders 分几段/几段在压/每段长度/每段进度
// from it. Counts and statuses only, never transcript content.
// tl2370: "reused" = the incremental carry served this digest without a
// re-send; parent links a child to the segment it was split from (absent/0 =
// plan root). The list itself arrives in source order (children insert at the
// parent's position).
export interface CompactionSegmentView {
  index: number; // 1-based, oldest fragment = 1
  status: "pending" | "running" | "done" | "split" | "reused";
  messages?: number; // fragment body message count
  tokens?: number; // fragment body size (planner-ruler estimate — same caliber as the split plan)
  outputTokens?: number; // digest output so far (chars÷4-style estimate)
  parent?: number; // tl2370: the segment this one was split from
}

// tl2370: one compaction pass's (or session's) request accounting. Categories
// are mutually exclusive except retryRequests, a DECLARED subset of
// segmentRequests+mergeRequests.
export interface WireCompactionRunStats {
  plannedSegments?: number;
  splitCount?: number;
  segmentRequests?: number;
  mergeRequests?: number;
  retryRequests?: number;
  reusedSegments?: number;
}

export interface WireCompaction {
  trigger?: string; // "auto" | "manual"
  messages?: number; // done: how many messages were folded into the summary
  summary?: string; // done: the briefing (empty on an aborted pass)
  archive?: string; // done: archive path, if any
  done?: number; // progress: fragments summarized so far
  total?: number; // progress: total fragments in the chunked pass
  // 任务 556: compaction_progress-only live readout — backend-estimated
  // summarizer output tokens (chars÷4, same ratio as the run-strip fallback)
  // and cumulative tokens/second since the pass began. 0/absent = hide.
  tokens?: number;
  tokensPerSec?: number;
  // tl2105b 增量3: progress-only per-fragment states (pending-card hover
  // popover). Absent = legacy sender or single-summary pass (no popover).
  segments?: CompactionSegmentView[];
  // 任务 867: done-only outcome classification. "failed" turns the historical
  // silent card removal into a visible failed card; "ok" stamps success;
  // "aborted"/absent keeps the legacy drop-the-empty-card behavior.
  outcome?: string;
  attempt?: number; // failed: 1-based consecutive-failure counter
  reason?: string; // failed: short display-safe classification
  // 任务 1021: 1-based pass number inside ONE compression session — rides
  // compaction_started/progress/done. Absent/0 = legacy sender or outside a
  // tracked session; the reducer keeps the card pending across a session's
  // earlier passes so「上下文已压缩」never shows while a pass still runs.
  pass?: number;
  // tl1648 (failed-only): whether a valid projection already serves the wire.
  // false = this pass installed nothing — the token reading will not drop
  // until a later pass succeeds; true = the reading reflects a previous fold.
  foldInstalled?: boolean;
  // tl1648 (failed-only): unix millis of the last successful fold install in
  // this session; absent/0 = unknown (no success recorded).
  lastSuccessAt?: number;
  // tl1689 补强 (done-ok only): the release metrics the terminal card's hover
  // states — 释放量 (source vs projection billed tokens), 摘要输入 (summarizer
  // cache hit/miss split), 耗时 (pass begin→Done wall ms). absent/0 = not
  // carried (legacy sender) — the hover hides those rows.
  sourceTokens?: number;
  projectionTokens?: number;
  summaryHitTokens?: number;
  summaryMissTokens?: number;
  // tl1914 (done-ok only): provider-reported completion tokens of the
  // summarizer request for estimate-vs-actual reconciliation (contract C3).
  summaryOutputTokens?: number;
  durationMs?: number;
  // tl2157 (failed-only): closed failure-class token ("merge" | "compress" |
  // …) — the same class the backend telemetry prints after err_type=. The
  // failed card's expandable err_type line renders it; absent = legacy sender.
  errType?: string;
  // tl2370 (progress + done): the chunked pass's stage — "segments" |
  // "segments_done" | "merging" | "committing". absent = legacy sender or a
  // single-summary pass (the card keeps its historical label).
  stage?: string;
  // tl2370 (progress + done): THIS pass's request accounting. absent =
  // legacy sender / single-summary pass — rows hide (未知), never inferred
  // from the segment count.
  stats?: WireCompactionRunStats;
  // tl2370 (progress + done): the compression session's cumulative
  // accounting — absolute values, replaced on every event (replay-safe).
  sessionStats?: WireCompactionRunStats;
  // tl2370 (done-ok only): the installed digest carries the provider
  // truncation tail marker — the terminal card states 摘要缺尾.
  summaryTruncated?: boolean;
}
export interface WireProfile {
  model?: string;
  effort?: string;
}

export interface WireShellExecution {
  kind?: string;
  shell?: string;
  shellVersion?: string;
  platform?: string;
  supportsAndAnd?: boolean;
  state?: string;
  failurePhase?: string;
  exitCode?: number;
  outputTail?: string;
  mutationRisk?: string;
  verification?: string;
  durationMs?: number;
}

export interface WireTool {
  heartbeatReceipt?: import("./heartbeatReceipt").HeartbeatReceipt;
  diagnostic?: import("./readStatus").OperationDiagnostic;
	verifying?: boolean;
  // tl2056: host-side execution evidence (provider.ToolRunState via eventwire
  // "runState"). "unknown" on a tool_result = the call finished and produced a
  // result, but the settle confirmation never arrived — the card must show a
  // distinct「结果待核验」face, never a plain success or a spinner.
  runState?: string;
  id?: string;
  name: string;
  args?: string;
  resolvedName?: string;
  capabilityId?: string;
  output?: string;
  err?: string;
  readOnly: boolean;
  /** Registered static safety metadata (task 426 single source); absent for dynamic tools. */
  riskLevel?: "low" | "medium" | "high";
  destructive?: boolean;
  truncated?: boolean;
  durationMs?: number;
  partial?: boolean; // an early dispatch (name only) — a full one with args follows
  argChars?: number; // partial only: cumulative argument chars streamed so far
  argsPreview?: string; // tl1475 partial only: bounded head+tail excerpt of the still-streaming args; display-only, dropped when the full dispatch lands
  refreshed?: boolean; // same-ID full dispatch with a preview recomputed after an earlier write
	parentId?: string; // set on a sub-agent's calls — the parent `task` call's id
  /** Host-local stream_attempt id for speculative parent partials only. */
  attemptId?: string;
  diff?: string;
  added?: number;
  removed?: number; subagentRef?: string; subagentStatus?: string; subagentErrorCode?: string; subagentRetryable?: boolean;
  profile?: WireProfile; // subagent model/effort resolved for this call
  execution?: WireShellExecution; // local shell metadata; never provider-visible
  tokensPerSec?: number; // subagent progress heartbeat: estimated streaming output rate
}

export interface WireCacheDiagnostics {
  prefixHash: string;
  prefixChanged: boolean;
  prefixChangeReasons?: string[];
  systemHash: string;
  toolsHash: string;
  logRewriteVersion: number;
  toolSchemaTokens: number;
  cacheMissTokens: number;
  cacheHitTokens: number;
  sessionContext?: import("./sessionContextTypes").WireSessionContextDiagnostics;
}
export interface WireUsage {
  promptTokens: number;
  completionTokens: number;
  totalTokens: number;
  cacheHitTokens: number;
  cacheMissTokens: number;
  reasoningTokens?: number;
  estimated?: boolean;
  source?: string;
  cacheDiagnostics?: WireCacheDiagnostics;
  // Session-cumulative cache tokens — the status bar shows the aggregate
  // hit-rate (Σhit/Σ(hit+miss)), steadier than the single-turn cacheHitTokens.
  sessionCacheHitTokens: number;
  sessionCacheMissTokens: number;
  /** Latest single-request shape for context gauges; omit → use billable totals. */
  contextPromptTokens?: number;
  contextCompletionTokens?: number;
  contextReasoningTokens?: number;
  contextCacheHitTokens?: number;
  contextCacheMissTokens?: number;
  cost?: number;
  currency?: string;
  currencyCode?: string;
  // Deprecated compatibility alias. Prefer cost + currencyCode / costQuote.
  costUsd?: number;
  costComplete?: boolean;
  displayComplete?: boolean;
  displayStatus?: string;
  aggregateMode?: string;
  originalTotals?: Money[];
  /** Host-side structured quote; prefer over cost/currency aliases. */
  costQuote?: CostQuote;
}

export interface Money {
  amount: string;
  currency: string;
}

export interface CostQuote {
  original: Money;
  originalTotals?: Money[];
  valuations?: Record<string, {
    money: Money;
    basis: string;
    source: string;
    asOf: string;
    rateSnapshot?: { base: string; quote: string; rate: number; source: string; asOf: string; stale?: boolean };
    stale?: boolean;
  }>;
  selected?: Money;
  billingMode?: string;
  estimated: boolean;
  costComplete?: boolean;
  displayComplete?: boolean;
  complete: boolean;
  displayStatus?: "matched" | "fallback_original" | "bucketed" | "unavailable" | string;
  aggregateMode?: "single_currency" | "common_valuation" | "currency_buckets" | string;
  modelRef?: string;
  usageSource?: string;
  pricingFingerprint?: string;
  rateDate?: string;
  rateBand?: "peak" | "off_peak" | "mixed" | string;
  ratedAt?: string;
  incompleteReason?: string;
  legacyEstimate?: boolean;
  catalogSource?: string;
  // tl1379 口径：聚合内按 0 计的无定价段数。>0 时 displayStatus 为
  // partial_priced，金额仍是权威总额（含 0 元段）；旧宿主省略=无零价段。
  partialPricedCount?: number;
}

export interface WireRecoveryApproval {
  source_agent?: string;
  failed_tool?: string;
  failed_summary?: string;
  diagnosis?: string;
  next_tool?: string;
  next_action?: string;
  change_kind?: string;
  change_rationale?: string;
  review_rationale?: string;
  plan_before?: string;
  plan_after?: string;
  can_grant_task?: boolean;
  task_grant_scope?: string;
}

export type { WireApproval, WireWriteAccessApproval } from "./approvalTypes";

export interface WireGuardian {
  id: string;
  tool: string;
  subject: string;
  outcome: string;
  risk_level?: string;
  user_authorization?: string;
  rationale?: string;
  duration_ms?: number;
  usage?: WireUsage;
}

export interface WireDecisionReceipt {
  id: string;
  kind: string;
  tool?: string;
  subject?: string;
  outcome: string;
}

export interface WireAskOption {
  label: string;
  description?: string;
}

export type PromptKind = "ask" | "approval" | "plan" | "recovery" | "mcp";
export interface PromptIdentity {
  promptId: string;
  turnId?: string;
  runtimeEpoch?: string;
  kind: PromptKind;
}
export type PromptLifecycle = "pending" | "submitting" | "resolved" | "expired";

export interface WireAskQuestion {
  id: string;
  header?: string;
  prompt: string;
  options: WireAskOption[];
  multi?: boolean;
}

export interface WireAsk {
  id: string;
  questions: WireAskQuestion[];
  turnId?: string;
  runtimeEpoch?: string;
}

export type { MCPAppInstanceView, MCPAppPresentation } from "./mcpAppProtocol";

// One server-initiated MCP elicitation awaiting accept/decline/cancel. Form
// mode carries a flat primitive JSON schema; url mode a credential-free target.
export interface WireMCPInteraction {
  id: string;
  server: string;
  mode: "form" | "url";
  message: string;
  requestedSchema?: unknown;
  url?: string;
  elicitationId?: string;
  turnId?: string;
  runtimeEpoch?: string;
}

// Extension UI surfaces (stage 8a) — structured-only documents published by
// extension sidecars through the host UI hub. Exactly one sub-struct is set,
// selected by `kind`.
export interface WireExtensionStatus {
  label: string;
  detail?: string;
  severity?: string; // "info" | "warn" | "error"
  progress?: number;
}

export interface WireExtensionKeyValue {
  key: string;
  value: string;
}

export interface WireExtensionActionRef {
  actionId: string;
  label: string;
}

export interface WireExtensionCard {
  title?: string;
  markdown?: string;
  text?: string;
  fields?: WireExtensionKeyValue[];
  progress?: number;
  actions?: WireExtensionActionRef[];
}

export interface WireExtensionFormField {
  key: string;
  label?: string;
  kind?: string; // "confirm" | "input" | "select" | "multiselect"
  options?: string[];
  default?: unknown;
  required?: boolean;
}

export interface WireExtensionForm {
  title?: string;
  message?: string;
  fields: WireExtensionFormField[];
}

export interface WireExtensionNotification {
  title: string;
  body?: string;
  severity?: string; // "info" | "warn" | "error"
}

export interface WireExtensionSurface {
  pluginId: string;
  surfaceId: string;
  sessionId?: string;
  generation?: number;
  kind: string; // "status" | "card" | "form" | "notification"
  status?: WireExtensionStatus;
  card?: WireExtensionCard;
  form?: WireExtensionForm;
  notification?: WireExtensionNotification;
}

// ExtensionActionView is one handshake-declared extension UI action, the JSON
// twin of desktop's ExtensionActionView (stage 8b2). Slash is the public
// invocation name, "/<plugin>:<action>".
export interface ExtensionActionView {
  plugin: string;
  action: string;
  slash: string;
  description?: string;
}

// QuestionAnswer is the reply for one question, sent back via AnswerQuestion.
export interface QuestionAnswer {
  questionId: string;
  selected: string[];
}

// WireAskRecord is one durable ask transcript row (tl2498): kind "question"
// (the prompt) or "answer" (the final decision), correlated with its pair by
// askId so a reloaded transcript can rebuild the ask card. questions is echoed
// on both rows so each stands alone for search and generic renderers.
export interface WireAskRecord {
  askId: string;
  kind: "question" | "answer";
  questions?: WireAskQuestion[];
  answers?: QuestionAnswer[];
  outcome?: string;
  createdAt?: number;
}

export interface MemoryCitation {
  id?: string;
  source: string;
  lineStart?: number;
  lineEnd?: number;
  note?: string;
  kind?: string;
}

export interface WireEvent extends RecoveryEventFields {
	receipt?: WireCompletionReceipt;
	readPause?: import("./readPause").WireReadPause;
  kind: EventKind;
  /** 任务461-P16: backend wall clock (unix ms) at wire serialization; the
   * frontend subtracts it from receive time to log the delivery lag per
   * ask receipt (shared channel: ask popup delay / no-popup / P17). */
  emittedAt?: number;
  readStatus?: WireReadStatus;
  /** session_changed: the transcript was replaced under the same path (head switch, clear). */
  sessionReset?: boolean;
  promptId?: string;
  promptKind?: "ask" | "approval" | "plan" | "recovery" | "mcp" | string;
  promptLegacy?: boolean;
  turnId?: string;
  seq?: number;
  status?: TurnStatus;
  text?: string;
  detail?: string;
  // Stable notice id for localization; empty/absent = localize by text match.
  code?: string;
  // 任务1079：notice 的可选「怎么办」行——与 detail 同级、常显（不折叠），
  // 空值省略时前端完全不渲染该行（与改动前逐字一致）。
  suggestion?: string;
  reasoning?: string;
  memoryCitations?: MemoryCitation[];
  level?: "info" | "warn";
  tool?: WireTool;
  usage?: WireUsage;
  approval?: WireApproval;
  ask?: WireAsk;
  mcpInteraction?: WireMCPInteraction;
  compaction?: WireCompaction;
  maintenance?: WireContextMaintenance;
  guardian?: WireGuardian;
  decisionReceipt?: WireDecisionReceipt;
  extension?: WireExtensionSurface;
  err?: string;
  checkpointTurn?: number; // Authoritative TurnDone rewind target; zero is valid.
  submissionId?: string; // Opaque correlation for the exact optimistic user submission.
  outcome?: "completed" | "partial" | "blocked" | "final_readiness" | "recovery_paused" | "completion_uncertain" | "incomplete_read";
  readiness?: WireFinalReadiness;
  protocolRecovery?: { id: string };
  diagnostic?: { kind: string; status?: number; traceId?: string; providerId?: string; providerDisplayName?: string; protocol?: string; requestPath?: string };
  /** Optional: "connect" | "headers" | "stream" | "protocol". Older clients ignore unknown fields. */
  retryScope?: "connect" | "headers" | "stream" | "protocol";
  streamAttempt?: WireStreamAttempt;
  /** Durable session-inbox item id for steer / TurnDone correlation. */
  itemId?: string;
  /** tl2256: the transcript message's durable id for the row this event
   * materializes (user_input announce). Live emission, the ledger replay and
   * the hydrate page (HistoryMessage.messageId) carry the SAME id, so the
   * admission gate adjudicates duplicates by identity instead of content
   * twins. Absent on older backends and emitters that cannot know the id yet
   * — consumers fall back to the existing heuristics (消费侧兼容两形态).
   * tl2356: key renamed msgId→messageId to mirror the wire 1:1
   * (eventwire.Event.MessageID `json:"messageId"`); the old key never existed
   * on the wire, so consumers reading msgId saw undefined on every real event
   * and the K9 identity gate silently degraded to legacy heuristics. */
  messageId?: string;
  /** tl 1152: the payload's durable domain time (unix ms) — user_input carries
   * the inbox item's enqueue wall clock. Stamped by the backend emitter, NOT
   * the wire-serialization instant (that's emittedAt, re-stamped on replays);
   * it persists inside the turn-event ledger, so a replay batch keeps each
   * message's own send time instead of collapsing onto the replay instant.
   * Absent on older backends — consumers keep their existing fallback. */
  at?: number;
  /** tl2151: the merged carrier's structured segments stamp
   * (Extra["mergedSegmentsV1"] JSON, a [{id,source,intent,createdAtMs}]
   * array). Only merged user_input events carry it; absent on non-merged
   * inputs, steer notices, history rows and older backends — consumers fall
   * back to the existing text-split path (两形态兼容). Persists inside the
   * turn-event ledger, so replays keep it like `at` does. */
  mergedSegments?: string;
  /** tl2355: turn_started carries the user message that opens the turn so the
   * frontend can render the user's own row immediately instead of waiting for
   * a history hydrate. Absent (key omitted) on payload-free frames — host
   * generated turns keep the exact legacy shape. `id` is the transcript
   * message's durable id when minted before emission (inbox/bot/ACP chains);
   * empty on the serve submission path (id mints at append time) — dedupe by
   * content/time there. timestamp is unix ms. */
  userMessage?: { id?: string; role: string; content: string; timestamp?: number };
  sessionPath?: string; // Serve multi-session routing tag; absent locally.
  workspace?: WireWorkspaceChanged;
  /** turn_phase: working | checking | verifying | reviewing */
  phase?: string;
  /** completion_summary: content-free quality summary for role settings */
  completion?: WireCompletionSummary;
  /** workflow_node: one DAG node state transition (任务685). */
  workflow?: WireWorkflowNode;
  tabId?: string; // Go's tabEventSink tags events for the correct per-tab reducer.
  runtimeEpoch?: string; sessionGeneration?: number;
  /** Unix milliseconds recorded by the desktop host when this turn began. */
  turnStartedAt?: number;
  sessionHitTokens?: number;
  sessionMissTokens?: number;
  sessionCost?: number;
  sessionCurrency?: string;
  // Deprecated compatibility alias. Prefer sessionCost + sessionCurrency.
  sessionCostUsd?: number;
}

export interface WireCompletionSummary {
	/** Local projection fields, preserved with the historical result card. */
	receipt?: WireCompletionReceipt;
	turnId?: string;
	checkpointTurn?: number;
	checking?: boolean;
	liveChecks?: { toolCallId: string; command: string; output?: string }[];
  preset: string;
  verdict: string;
	mutations: number;
	changed_files?: number;
  checks_passed: number;
  checks_failed: number;
  checks_suppressed: number;
  review: string;
  gap_kinds?: string[];
  constraint_degraded: boolean;
  /** Turn-time policy floor. Missing on historical events. */
  floor?: "standard" | "delivery" | string;
  /** Backend decision; authoritative when floor is present. */
  attention?: boolean;
}

export type { TurnFileChange, TurnChanges, WireCompletionReceipt } from "./turnResultTypes";
import type { WireCompletionReceipt } from "./turnResultTypes";
export type { WorkflowNodeState, WireWorkflowNode, WorkflowRunLiveState, WireRunDagNode, WireRunDagEdge, WireRunDag, WireRunNode, WireWorkflowRun } from "./workflowTypes";
import type { WireWorkflowNode } from "./workflowTypes";

export type WorkspaceWatchState = "active" | "degraded" | "unavailable";
export type WorkspaceChangeOp = "create" | "write" | "remove" | "rename" | "unknown";

export interface WorkspaceRevisions {
  content: number;
  tree: number;
  workingTree: number;
  gitMeta: number;
  session: number;
}

export interface WorkspacePathChange {
  path: string;
  oldPath?: string;
  op: WorkspaceChangeOp;
}

export interface WireWorkspaceChanged {
  revisions: WorkspaceRevisions;
  changes: WorkspacePathChange[];
  allPaths: boolean;
  source: "agent" | "filesystem" | "git" | "mixed" | "reconcile";
  watchState: WorkspaceWatchState;
}

export type SessionRuntimePhase = "starting" | "ready" | "lease_blocked" | "failed" | "closing";

export interface SessionRuntimeIssue {
  // tl 1266: "session_missing" = 会话实体（.jsonl）查无（被删/清理待执行/
  // 来自已销毁旧实例），tab 投影为「已断开」而非 running 残影。
  code: "session_lease_held" | "startup_failed" | "session_missing";
  message: string;
  retryable: boolean;
  holderPid?: number;
  holderHost?: string;
  acquiredAt?: string;
}

export interface SessionRuntimeView {
  phase: SessionRuntimePhase;
  epoch: string;
  issue?: SessionRuntimeIssue;
}

/** Occupancy report for a session a local serve holds; drives the takeover dialog. */
export interface SessionTakeoverView {
  available: boolean;
  reason?: string;
  sessionPath?: string;
  // "desktop-local" is the task-456 fallback: the local lease record names a
  // runtime on this machine (this window's own leftover, or a dead holder)
  // instead of a resident serve.
  holder?: "serve" | "external" | "other" | "free" | "desktop-local";
  remoteAttached?: boolean;
  running?: boolean;
  mirrored?: boolean;
  holderPid?: number;
  holderHost?: string;
}

export interface WireFinalReadiness {
  attempts?: number;
  missing?: string[];
}

// Tab management types (desktop/tabs.go).
export interface TabMeta extends RemoteTabMetaFields, RuntimeMetaSnapshot {
  id: string;
  tabType?: "session" | "file";
  scope: string;
  workspaceRoot: string;
  workspaceName: string;
  workspacePath?: string;
  gitBranch?: string;
  isolatedWorktree?: boolean;
  topicId: string;
  topicTitle: string;
  sessionPath?: string;
  sessionRevision?: number;
  sessionDigest?: string;
  sessionGeneration?: number;
  readOnly?: boolean;
  /** Remote tab whose session a local runtime on the serve host took over. */
  takenOver?: boolean;
  filePath?: string;
  projectColor?: string;
  label: string;
  ready: boolean;
  runtime?: SessionRuntimeView;
  turnStatus?: TurnStatus;
  mode: Mode;
  collaborationMode?: CollaborationMode;
  toolApprovalMode?: ToolApprovalMode;
  /** Raw first-axis autopilot flag (task 465 two-axis matrix) — the synthesized
   *  collaborationMode label orders plan>goal>(autopilot)>normal, so a
   *  goal × autopilot tab reports "goal" and only this flag keeps the
   *  unattended state visible. Absent on old hosts. */
  autopilot?: boolean;
  tokenMode?: TokenMode;
  agentPreset?: AgentPreset; // canonical role; prefer qualityFloor
  qualityFloor?: QualityFloor; // absent means standard
  floorInferred?: boolean; // facts, not user choice, put the session at delivery
  goal?: string;
  goalStatus?: GoalStatus;
  recovered?: boolean;
  recoveryReason?: string;
  recoveryDigest?: string;
  recoveryParentId?: string;
  versionKind?: "normal" | "recovery" | "subagent" | string;
  versionState?: "active" | "pending" | "resolved" | "trashed" | string;
  parentVersionId?: string;
  startupErr?: string;
  /** tl2024: checkpoint 外部改动漂移判定（读侧提示，实验开关默认关）。
   *  Absent = 无漂移/检测关/未评估。 */
  sessionCheckpointDrift?: SessionCheckpointDriftInfo;
  active: boolean;
  cwd: string;
}

/** tl2024: checkpoint 外部改动漂移 wire 形状（desktop SessionCheckpointDriftView）。
 *  两侧条数+两文件时间；digest 全值只在 desktop 日志。 */
export interface SessionCheckpointDriftInfo {
  replayMessages: number;
  checkpointMessages: number;
  checkpointMtimeUnix?: number;
  eventsMtimeUnix?: number;
}

export interface TerminalSessionView {
  id: string;
  title: string;
  shell: string;
  cwd: string;
  createdAt: number;
  exitCode?: number;
  running: boolean;
}

export interface TerminalShellView {
  id: string;
  label: string;
}

export interface TerminalWorkspaceView {
  available: boolean;
  readOnly: boolean;
  reason?: string;
  sessions: TerminalSessionView[];
  shells: TerminalShellView[];
}

// tl1240: batch topic archive wire types — mirrors of the Go JSON shapes in
// desktop/topic_archive_batch.go (BatchTrashTopics) and
// desktop/project_tree_organization.go (BatchMoveToGroup). One bridge call per
// batch; per-topic outcomes ride back in `items` so the UI can build the
// N/M progress + failure list without a second round trip.
export interface BatchTopicArchiveItem {
  topicId: string;
  ok: boolean;
  /** true = the failure is from the family TrashTopicForce can clear
   * (active-work gate, session-lease busy) — the batch UI shows these as
   * "running/blocked, skipped" rather than plain failures. */
  forceable?: boolean;
  error?: string;
}

export interface BatchTopicArchiveResult {
  items: BatchTopicArchiveItem[];
  succeeded: number;
  failed: number;
  totalMs: number;
}

// tl1367 line 1: read-only occupancy preflight (desktop/session_occupancy_probe.go).
// The frontend calls it when the user STARTS a delete/close so the occupancy
// question — and WHO holds the session — surfaces before any refusal.
export interface SessionOccupancyInfo {
  busy: boolean;
  /** self | zombie | reused | live | unknown */
  class?: string;
  pid?: number;
  /** Holder process image base name and full path (not a session path). */
  name?: string;
  path?: string;
  hostname?: string;
  /** RFC3339 (UTC). */
  acquiredAt?: string;
  writerId?: string;
  /** Pre-rendered English refusal sentence; fallback for old renderers. */
  detail?: string;
}

export interface BatchMoveToGroupItem {
  topicId: string;
  ok: boolean;
  /** true = the topic was already only in the target group; nothing written. */
  alreadyFiled?: boolean;
  error?: string;
}

export interface BatchMoveToGroupResult {
  items: BatchMoveToGroupItem[];
  succeeded: number;
  failed: number;
  group: SessionGroup;
}

export interface ProjectNode extends RemoteProjectNodeFields {
  key: string;
  kind: "project" | "topic" | "session" | "global_folder" | "global_topic" | "global_session";
  label: string;
  root?: string;
  topicId?: string;
  recoveryPath?: string;
  sessionPath?: string;
  /** Task 274 ①: the session's current model on the sidebar row (absent when the runtime is invisible).
   *  tl1547 (A2): the sibling `provider` field is gone — its inline-tag consumer retired with tl1387,
   *  and the hover resolves display names from the ref itself. */
  modelRef?: string;
  /** tl1387: the session sidecar's creation-time model, stamped only when the runtime probe saw no live value. Hover annotates it 「创建时」; never rendered inline. */
  metaModel?: string;
  preview?: string;
  projectColor?: string;
  turns?: number;
  turnsState?: "unknown" | "valid" | "corrupt" | string;
  health?: "ok" | "missing" | "corrupt" | "degraded" | string;
  createdAt?: number;
  lastActivityAt?: number;
  open?: boolean;
  running?: boolean;
  status?: ProjectTopicStatus;
  pinned?: boolean;
  sortOrder?: number;
  recovered?: boolean;
  recoveryReason?: string;
  recoveryDigest?: string;
  recoveryParentId?: string;
  recoveryState?: "normal" | "repairing" | "adopted" | "preferred" | "diverged" | "recovery_only" | string;
  recoveryBranchCount?: number;
  recoveryUnresolvedCount?: number;
  recoveryCleanupEligibleCount?: number;
  recoveryCopyCount?: number; // Deprecated: ordinary trees hide physical copies.
  isolatedWorktree?: boolean;
  runtimeOnly?: boolean;
  children?: ProjectNode[];
}

export type { RecoveryLineageMember, RecoveryLineageView } from "./sessionRecoveryTypes";

export interface RecoveryCleanupRequest {
  scope: string;
  workspaceRoot?: string;
  topicId: string;
  apply: boolean;
}

export interface RecoveryPreferenceRequest {
  scope: string;
  workspaceRoot?: string;
  topicId: string;
  path: string;
  /** Head inside a schema-2 log; empty for file-based recovery versions. */
  headId?: string;
}

export interface RecoveryCleanupItem {
  path: string;
  status: "eligible" | "moved" | "busy" | "kept" | string;
  error?: string;
}

export interface RecoveryCleanupResult {
  eligible: number;
  moved: number;
  busy: number;
  kept: number;
  dryRun: boolean;
  items: RecoveryCleanupItem[];
}


export interface DeliveryWorktreeAvailability {
  available: boolean;
  reason?: string;
  repoRoot?: string;
  branch?: string;
  sourceDirty?: boolean;
}

export interface DeliveryWorktreeOpenResult {
  workspaceRoot: string;
  worktreeRoot: string;
  sourceRoot: string;
	branch: string;
	sourceDirty: boolean;
	sourceRevision?: string;
	taskId?: string;
	conversationId?: string;
	tab: TabMeta;
}

export * from "./worktreeMergeTypes";

export type ProjectTopicStatus = "thinking" | "streaming" | "finishing" | "cancelling" | "unknown" | "waiting_confirmation" | "background_job" | "paused" | "awaiting_delivery" | "error" | "diverged_recovery";

export interface TopicMeta {
  id: string;
  title: string;
  createdAt: number;
}

/** 任务546：最近一次活动会话的工作目录（新建会话「沿用最近会话的目录」选项载荷）。
 * path 为空 = 没有可沿用的会话（前端不显示选项）；usable=false = 目录已失效
 * （被删/移动/他机同步路径），选择后须回落默认目录并可见提示。 */
export interface LastSessionWorkspaceInfo {
  path: string;
  usable: boolean;
  sessionTitle: string;
  lastActivityAt: number;
}

export interface SessionRecoveryEvent {
	conversationId?: string;
	activeVersionId?: string;
	recoveryVersionId?: string;
  originalPath?: string;
  recoveryPath: string;
  scope?: string;
  workspaceRoot?: string;
  topicId?: string;
  topicTitle?: string;
  recoveryReason?: string;
  recoveryDigest?: string;
  recoveryParentId?: string;
	existing?: boolean;
	baseRevision?: number;
	diskRevision?: number;
	canContinue?: boolean;
	requiresChoice?: boolean;
}

export interface SessionVersionStateView {
  conversationId?: string;
  activeVersionId?: string;
  activePath?: string;
  recoveryVersionId?: string;
  canContinue: boolean;
  requiresChoice: boolean;
  lineage: RecoveryLineageView;
}

export interface SessionRecoveryFailedEvent {
  reason?: "lease_held" | "lease_unavailable" | string;
  conversationId?: string;
  topicId?: string;
  canContinue?: boolean;
  recoveryPending?: boolean;
  recoveryPath?: string;
  workspaceRoot?: string;
}

export interface ContextPanelInfo {
  usedTokens: number;
  windowTokens: number;
  promptTokens: number;
  completionTokens: number;
  totalTokens: number;
  reasoningTokens: number;
  cacheHitTokens: number;
  cacheMissTokens: number;
  estimated?: boolean;
  sessionCacheHitTokens: number;
  sessionCacheMissTokens: number;
  sessionCompletionTokens: number;
  // Session-cumulative reasoning subset of sessionCompletionTokens (task 443).
  // Absent on older hosts; consumers fall back to 0 = "not reported".
  sessionReasoningTokens?: number;
  sessionEstimated?: boolean;
  requestCount?: number;
  elapsedMs?: number;
  sessionCost?: number;
  sessionCurrency?: string;
  // Deprecated compatibility alias. Prefer sessionCost + sessionCurrency.
  sessionCostUsd?: number;
  sessionCostComplete?: boolean;
  sessionCostEstimated?: boolean;
  sessionBillingMode?: string;
  sessionCostQuote?: CostQuote;
  sources?: Record<string, UsageSourceStats>;
  mock?: boolean;
  readFiles: ReadFileRecord[];
  changedFiles: ChangedFileInfo[];
  contextBudget?: ContextBudgetInfo;
  // Task 442: live-view composition segments for the gauge popup's segmented
  // bar. Absent when the host predates the accessor — the bar then hides.
  composition?: ContextCompositionInfo;
  // Task 442: the active session's provider name (model ref's provider half),
  // used for provider-conditional quota cards (opencode-go shows only there).
  providerName?: string;
}

// Task 442: composition segments. Shares are frontend-normalized to 100% so
// rounding can never make the segmented bar disagree with itself.
export interface ContextCompositionInfo {
  systemPromptTokens: number;
  builtinToolTokens: number;
  skillTokens: number;
  mcpToolTokens: number;
  messageTokens: number;
  /** 任务1040: resolution-derived image price as its own bucket; absent on older hosts (treated as 0). */
  imageTokens?: number;
  totalTokens: number;
  // tl1224 阶段二三段式明细：协议三大段的子项归属（旧宿主省略=0）。
  // 跨会话记忆/能力目录/运行时快照随 <session-context> 信封走 host 生成
  // user 消息；每轮召回随最新 user 消息尾部。四者与 messageTokens 同级，
  // Σ(全部字段) = totalTokens。
  standingMemoryTokens?: number;
  catalogTokens?: number;
  runtimeTokens?: number;
  recallTokens?: number;
  /** tl1224 阶段二：末次渲染的能力目录块字节数——64K 警告线的比较量；0=未渲染。 */
  directoryBytes?: number;
}

export interface UsageSourceStats {
  promptTokens: number;
  completionTokens: number;
  totalTokens: number;
  reasoningTokens: number;
  cacheHitTokens: number;
  cacheMissTokens: number;
  estimated?: boolean;
  requestCount: number;
  sessionCost?: number;
  sessionCurrency?: string;
  sessionCostUsd?: number;
  costQuote?: CostQuote;
}

export interface ReadFileRecord {
  path: string;
  turn: number;
  time: number;
  offset?: number;
  limit?: number;
  truncated?: boolean;
}

export interface ChangedFileInfo {
  path: string;
  oldPath?: string;
  sources: string[];
  gitStatus?: string;
  turns: number[];
  latestPrompt?: string;
  latestTime?: number;
}

// ReadCompletion and CompletedRead live here rather than in the generated desktop
// contract: that contract is produced for the Electron shell, and the fork is still on
// Wails, so ../generated/desktopContract.generated does not exist here. Shapes copied
// from upstream's generated file so the wire payload stays the same.
export interface CompletedRead {
  read_id: string;
  path: string;
  snapshot?: string;
  intent: string;
  verdict: string;
  covered: number[][];
  source_end?: number | null;
}

export interface ReadCompletion {
  id: string;
  reads: CompletedRead[];
  omitted?: number;
}

// Bound-method payloads (desktop/app.go).
export interface HistoryMessage {
	completionReceipt?: WireCompletionReceipt;
	completionSummary?: WireCompletionSummary;
	readCompletion?: ReadCompletion;
	turnId?: string;
	/** tl2256: the transcript message's durable id (provider Message.ID) —
	 * hydrate pages carry the SAME id the live announce and the ledger replay
	 * did. Empty/absent on legacy rows and pre-id backends: consumers fall
	 * back to the existing content-twin heuristics (两形态读取). */
	messageId?: string;
	readPause?: import("./readPause").WireReadPause;
  role: string;
  content: string;
  detail?: string;
  code?: string;
  // 任务1079：历史重放的 notice 同样携带「怎么办」行（与新 notice 一条路径）。
  suggestion?: string;
  submitText?: string;
  checkpointTurn?: number;
  createdAt?: number;
  reasoning?: string;
  workDurationMs?: number;
  memoryCitations?: MemoryCitation[];
  level?: "info" | "warn";
  toolCalls?: HistoryToolCall[];
  toolCallId?: string;
  toolName?: string;
  toolResultArchived?: boolean;
  toolResultError?: string;
  heartbeatReceipt?: import("./heartbeatReceipt").HeartbeatReceipt;
  execution?: WireShellExecution;
  pending?: boolean;
  trigger?: string;
  messages?: number;
  summary?: string;
  archive?: string;
  done?: number;
  total?: number;
  // tl1648: compaction-card failure face from the archived Done event
  // (outcome=failed). Older archived rows omit the fields and decode as the
  // legacy terminal/empty shape.
  failed?: boolean;
  attempt?: number;
  reason?: string;
  foldInstalled?: boolean;
  lastSuccessAt?: number;
  decisionReceipt?: WireDecisionReceipt;
  /** tl2498: durable ask question/answer row (kind question|answer, askId pairs the rows). */
  askRecord?: WireAskRecord;
  readiness?: WireFinalReadiness;
  protocolRecovery?: { id: string };
  diagnostic?: { kind: string; status?: number; traceId?: string; providerId?: string; providerDisplayName?: string; protocol?: string; requestPath?: string };
  serverSearch?: HistoryServerSearch[];
}

export interface HistoryToolCall {
  id: string;
  name: string;
  arguments: string;
  resolvedName?: string;
  capabilityId?: string;
  resolvedReadOnly?: boolean;
  subject?: string;
  summary?: string;
  diff?: string;
  added?: number;
  removed?: number;
  argumentsArchived?: boolean;
}

export interface HistoryPage {
  messages: HistoryMessage[];
  startTurn: number;
  endTurn: number;
  totalTurns: number;
  hasOlder: boolean;
  revision?: number;
  digest?: string;
}

// ── Windowed history paging (desktop/history_slice.go) ──────────────────────
// HistorySliceForTab pages toward older history with an opaque cursor; the
// first call uses cursor "" for the newest page. Entry IDs are stable for the
// life of a session revision (s<file>:r<epoch>:m<msgIndex>:o<subOrder>).

export interface HistorySliceRequest {
  cursor: string; // "" = newest page; pass nextCursor to page older
  turns?: number;
  entries?: number;
  bytes?: number;
  // tl2657 cross-page question jump: cap the page's newest visible turn, so
  // one request lands a page on the target question's neighbourhood instead
  // of paging linearly toward it. 0/absent = uncapped (latest page).
  beforeTurn?: number;
}

// HistoryContentRef marks a string field replaced inline by a ≤4KiB preview;
// the full value is fetchable in chunks via HistoryContentForTab.
export interface HistoryContentRef {
  entryId: string;
  field: string; // content|reasoning|submitText|detail|code|summary|archive|toolResultError|toolArguments|toolSubject|toolSummary|toolDiff
  size: number;
  chunks: number;
  toolCallId?: string;
  revision: number;
  revKnown?: boolean;
  digest: string;
}

export interface HistoryEntry {
  entryId: string;
  turn: number; // 1-based visible turn (0 = before the first turn)
  order: number; // absolute provider-message index
  message: HistoryMessage;
  refs: HistoryContentRef[];
}

export interface SessionClearResult { sessionPath: string; sessionRevision?: number; sessionDigest?: string; sessionGeneration: number }

export interface HistorySlice {
  entries: HistoryEntry[];
  nextCursor: string; // toward older; empty when none
  hasOlder: boolean;
  totalTurns: number;
  startTurn: number;
  endTurn: number;
  stale: boolean; // cursor bound to an older session revision: discard + reload
  revision: number;
  revisionKnown?: boolean;
  digest?: string;
  // 任务 523: rewrite epoch the page was cut under. Equality across pages
  // proves the persisted prefix is unchanged, so a revision bump is tail
  // growth and older-page cursors stay valid (absent = 0, strict legacy).
  epoch?: number;
  // Diagnostic read path: index|scan|event-log|live-index|live-fallback.
  source?: string;
  error?: string; // failed read; empty entries alone are not an error
}

export interface HistoryContentChunk {
  entryId: string;
  field: string;
  chunk: number;
  chunks: number;
  data: string;
  done: boolean;
  stale: boolean;
}

// ── Two-phase topic activation (desktop/topic_activation.go) ────────────────

export interface TopicActivationRequest {
  scope: string;
  workspaceRoot: string;
  topicId: string;
  sessionPath: string;
  requestId?: string;
}

export interface TopicActivationTicket {
  requestId: string;
  tabId: string;
  meta: TabMeta;
}

export type TopicActivationPhase = "starting" | "ready" | "failed" | "cancelled";

export interface TopicActivationEvent {
  requestId: string;
  tabId: string;
  phase: TopicActivationPhase;
  error?: string;
}

// tab:meta channel: a full refreshed Meta pushed after the background refresh
// of the expensive MetaForTab fields (git branch, image-input capability).
export interface TabMetaRefreshEvent {
  tabId: string;
  meta: Meta;
}

export interface PromptHistoryEntry {
  text: string;
  at: number;          // unix ms
  sessionPath: string;
  turn: number;
}

export interface PromptHistoryResult {
  entries: PromptHistoryEntry[] | null;
  nonce: string;
  olderCursor?: string;
  hasOlder?: boolean;
}

// CheckpointMeta is one rewind point (a user turn) for the rewind UI.
export interface CheckpointMeta {
  turn: number;
  prompt: string;
  files: string[];
  fileCount?: number;
  filesTruncated?: boolean;
  turnFileCount?: number;
  time: number; // unix ms
  canCode?: boolean;
  canConversation?: boolean;
  coverage?: string;
  coverageGaps?: string[];
  expiredFilePayload?: boolean;
  activeWriters?: number;
  legacy?: boolean;
  canUndoFiles?: boolean;
  disabledReason?: string;
}

// UnfiledInputView is one checkpoint-recovered prompt that never entered the
// transcript (task 1023 phase 0). The backend reconciliation is read-only;
// marking an entry handled stays frontend-local state.
export interface UnfiledInputView {
  turn: number;
  msgIndex: number;
  time: number; // unix ms; 0 when unknown
  prompt: string;
  anchorIndex: number;
  anchorMessageId?: string;
  // tl1372 A2 桶分类：后端实验开关默认关（不发该字段=单桶「未进入对话」）；
  // "pending_recovery" = 原文在 recovery 副本中的 CAS 拒档形态，按「待恢复」
  // 文案呈现。
  class?: "unfiled" | "pending_recovery";
}

export type { RewindPlanView } from "./rewindTypes";

export interface RewindResultView {
  ok?: boolean;
  transactionId?: string;
  undoAvailable?: boolean;
  written?: string[];
  deleted?: string[];
  conversationOk?: boolean;
  conversationForked?: boolean;
  operationId?: string;
  branch?: string;
  partial?: boolean;
  tabId?: string;
  tab?: TabMeta;
  error?: string;
  conflicts?: string[];
  coverage?: string;
}

export type { SessionMeta } from "./sessionMetaTypes";

export type { HistoryIndexStatus, HistorySearchContextLine, HistorySearchContextRequest, HistorySearchHit, HistorySearchPage, HistorySearchRequest, HistorySessionPage, HistorySessionPageRequest } from "./historyCatalogTypes";

export interface WorkspaceView {
  path: string;
  name: string;
  current: boolean;
}

export interface ContextInfo {
  used: number;
  window: number;
  /** tl2181: true = 后端本轮无可信读数（控制器重建窗/读超时），UI 显「未知」不显 0%。 */
  noReading?: boolean;
  sessionTokens: number;
  compactRatio?: number;
  sessionCost?: number;
  sessionCurrency?: string;
  cacheHitTokens?: number;
  cacheMissTokens?: number;
  estimated?: boolean;
  sessionCostComplete?: boolean;
  sessionCostQuote?: CostQuote;
  sources?: Record<string, UsageSourceStats>;
  maintenance?: ContextMaintenanceInfo;
  contextBudget?: ContextBudgetInfo;
}

// tl1657: in-flight compaction pass snapshot (desktop CompactionStateForTab).
// Same readout shape the CompactionProgress wire events carry, so a pending
// card synthesized from this snapshot attaches seamlessly to the live stream.
// running=false = no pass in flight — build nothing.
export interface CompactionStateView {
  running: boolean;
  trigger: string;
  pass: number;
  tokens: number;
  tokensPerSec: number;
  done: number;
  total: number;
  // tl2126 (Q2): per-fragment states from the same live meter — the tab
  // switch-back reconcile rebuilds the 段进度悬浮卡 with it. Absent = legacy
  // backend or single-summary pass.
  segments?: CompactionSegmentView[];
  // tl2370: stage + request accounting — the tab switch-back rebuilds the
  // card with the same 阶段/计数 rows the live stream carried.
  stage?: string;
  stats?: WireCompactionRunStats;
}

export interface Meta extends RemoteSessionMetaFields {
  label: string;
  ready: boolean;
  runtime?: SessionRuntimeView;
  startupErr?: string;
  eventChannel: string;
  sessionPath?: string;
  sessionRevision?: number;
  sessionDigest?: string;
  sessionGeneration?: number;
  sessionCheckpointDrift?: SessionCheckpointDriftInfo;
  cwd: string;
  workspaceRoot?: string;
  workspaceName?: string;
  workspacePath?: string;
  gitBranch?: string;
  imageInputEnabled?: boolean;
  /** 任务 1008：当前模型接受直接音频输入时才放开 composer 音频附件入口。 */
  audioInputEnabled?: boolean;
  /** tl1767：当前模型接受直接视频输入时才放开 composer 视频附件入口。 */
  videoInputEnabled?: boolean;
  visionFallbackEnabled?: boolean;
  autoApproveTools?: boolean;
  bypass?: boolean; // legacy JSON key for YOLO/full-access tool auto-approval
  collaborationMode?: CollaborationMode;
  toolApprovalMode?: ToolApprovalMode;
  /** Raw first-axis autopilot flag (task 465); see TabMeta.autopilot. */
  autopilot?: boolean;
  tokenMode?: TokenMode;
  agentPreset?: AgentPreset; // canonical role; prefer qualityFloor
  qualityFloor?: QualityFloor; // absent means standard
  floorInferred?: boolean; // facts, not user choice, put the session at delivery
  goal?: string;
  goalStatus?: GoalStatus;
  goalRuntime?: GoalRuntime;
  /** tl1472 目标对象化：对象视图（整理后摘要 + phase + activation 双显）。 */
  goalObject?: GoalObjectInfo;
  canonicalTodos?: Todo[]; dismissedTodoBatches?: string[]; pinnedFiles?: PinnedFileInfo[];
}
/** tl1472 目标对象化 wire form（desktop Meta.goalObject）。 */
export interface GoalObjectInfo {
  goal?: string;
  summary?: string;
  phase: GoalPhase;
  activation: GoalActivation;
  stopCause?: string;
}
export type GoalPhase = "active" | "paused" | "blocked" | "complete" | "budget_limited" | "";
export type GoalActivation = "armed" | "disarmed" | "";
export type CollaborationMode = "normal" | "plan" | "goal" | "autopilot";
export type ToolApprovalMode = "ask" | "auto" | "yolo";
// TokenMode is the dual-write wire value for the session quality floor.
// The floor itself is standard|delivery; light and its aliases fold to
// standard, and full/economy remain one compatibility version of old values.
export type TokenMode = "full" | "economy" | "delivery" | "light" | "balanced";
export type AgentPreset = "light" | "balanced" | "delivery";
export type QualityFloor = "standard" | "delivery";
export type GoalStatus = "running" | "complete" | "blocked" | "stopped";
// Optional Goal runtime summary; absent for old hosts or when no goal is active.
export interface GoalRuntime {
  turnsUsed: number;
  turnsLimit: number; // Deprecated: Goal exposes no turn limit and returns 0.
  tokensUsed: number;
  requestsUsed?: number;
  workDurationMs?: number;
  /** @deprecated Goal has no hard token limit; retained as 0 for old hosts/clients. */
  tokensLimit: number;
  noProgressTurns: number;
  /** @deprecated No longer enforced; retained for old hosts/clients. */
  noProgressLimit: number;
  lastReason?: string;
  stopCause?: string;
  // tl1459: why the Goal last left running (complete, report_blocked,
  // durability_failure, stop_requested, cleared, ...). Observational only.
  lastStopCause?: string;
  budgetExtensions: number; // Deprecated: resumes no longer extend a numeric quota.
}
export function normalizeCollaborationMode(mode?: string, goal?: string, legacyMode?: Mode): CollaborationMode {
  // "autopilot" must survive normalization: the composer's autopilot indicator
  // is derived from the profile value, and stripping it here (X4 断点 B, the
  // frontend half) flipped every meta-driven profile rebuild back to "normal"
  // even after the backend started reporting the flag.
  if (mode === "plan" || mode === "goal" || mode === "autopilot" || mode === "normal") return mode;
  if (legacyMode && modeHasPlan(legacyMode)) return "plan";
  if ((goal ?? "").trim()) return "goal";
  return "normal";
}

export function normalizeToolApprovalMode(
  mode?: string,
  legacyMode?: Mode,
  legacyAutoApproveTools?: boolean,
  fallbackMode?: ToolApprovalMode,
): ToolApprovalMode {
  const normalized = typeof mode === "string" ? mode.trim().toLowerCase() : "";
  if (normalized === "auto" || normalized === "yolo" || normalized === "ask") return normalized as ToolApprovalMode;
  if (legacyAutoApproveTools || (legacyMode && modeHasAutoApproveTools(legacyMode))) return "yolo";
  if (fallbackMode === "auto" && normalized === "") return "auto";
  return "ask";
}

export function normalizeTokenMode(mode?: string): TokenMode {
  const m = (mode ?? "").trim().toLowerCase();
  if (m === "economy" || m === "light" || m === "lite" || m === "eco") return "economy";
  if (m === "delivery" || m === "deliver" || m === "quality") return "delivery";
  // balanced | full | empty | unknown → balanced wire value "full"
  return "full";
}

// Mode is the compatibility string for two independent composer axes:
// plan (plan-first workflow) and yolo (tool auto-approval).
export type Mode = "normal" | "plan" | "yolo" | "plan-yolo";

export function normalizeMode(mode?: string): Mode {
  if (mode === "plan" || mode === "yolo" || mode === "plan-yolo" || mode === "yolo-plan") {
    return mode === "yolo-plan" ? "plan-yolo" : mode;
  }
  return "normal";
}

export function modeHasPlan(mode: Mode): boolean {
  return mode === "plan" || mode === "plan-yolo";
}

export function modeHasAutoApproveTools(mode: Mode): boolean {
  return mode === "yolo" || mode === "plan-yolo";
}

export function modeFromAxes(plan: boolean, autoApproveTools: boolean): Mode {
  if (plan && autoApproveTools) return "plan-yolo";
  if (plan) return "plan";
  if (autoApproveTools) return "yolo";
  return "normal";
}

export function modeWithPlan(mode: Mode, plan: boolean): Mode {
  return modeFromAxes(plan, modeHasAutoApproveTools(mode));
}

export function modeWithAutoApproveTools(mode: Mode, autoApproveTools: boolean): Mode {
  return modeFromAxes(modeHasPlan(mode), autoApproveTools);
}

export interface CommandInfo {
  name: string; // without the leading slash
  description: string;
  hint?: string;
  kind: "builtin" | "custom" | "mcp" | "skill" | "subagent";
  group?: "actions" | "management" | "subagents" | "skills" | "integrations";
  plugin?: string;
  color?: string;
}

export interface DirEntry {
  name: string;
  path?: string;
  isDir: boolean;
  displayName?: string;
  displayPath?: string;
}

export interface WorkspaceFileOpFailure {
  path: string;
  err: string;
}

export interface WorkspaceFileOpsResult {
  succeeded: string[];
  failed: WorkspaceFileOpFailure[];
}

export interface DroppedItem {
  kind: "workspace" | "attachment";
  path: string;
  isDir?: boolean;
  displayPath?: string;
  previewUrl?: string;
}

export interface FilePreview {
  path: string;
  body: string;
  size: number;
  truncated: boolean;
  binary: boolean;
  kind?: "image" | "video" | "audio" | "pdf" | "html"; // tl2528: audio rides the same media route
  mime?: string;
  url?: string;
  err?: string;
}

export interface WorkspaceChangeView {
  path: string;
  oldPath?: string;
  sources: string[];
  gitStatus?: string;
  turns?: number[];
  latestPrompt?: string;
  latestTime?: number;
  canSessionRevert?: boolean;
}

export interface WorkspaceChangesView {
  files: WorkspaceChangeView[];
  gitAvailable: boolean;
  gitErr?: string;
  gitBranch?: string;
}

export interface WorkspaceChangeDetailView {
  diff?: string;
  source?: "git" | "session";
  added?: number;
  removed?: number;
  binary?: boolean;
  truncated?: boolean;
}

export interface GitCommitView {
  hash: string;
  author: string;
  date: string;
  message: string;
}

export interface GitCommitDetailView {
  diff?: string;
  files?: string[];
}

export interface ComposerInsertRequest {
  id: number;
  text: string;
  mode?: "insert" | "replace" | "prefix";
}

// MCP & Skills drawer (desktop/app.go Capabilities) — the GUI counterpart to
// /mcp + /skill: connected/failed servers and discoverable skills.
export interface ServerView {
  name: string;
  transport: string;
  status: "connected" | "deferred" | "failed" | "initializing" | "disabled";
  /** @deprecated derived from enabled */
  startIntent?: "off" | "automatic" | string;
  runtimeState?: "idle" | "connecting" | "ready" | "issue" | string;
  protocolVersion?: string;
  sessionState?: "connecting" | "listening" | "ready" | "reconnecting" | "failed" | "closed" | string;
  reconnectAttempts?: number;
  errorKind?: "auth_required" | "session_missing" | "stream_closed" | "timeout" | "protocol" | "transport" | string;
  /** Product availability: available_on_demand | starting | connected | auth_required | project_auth_changed | start_failed | disabled */
  availability?: string;
  enabled?: boolean;
  installed?: boolean;
  action?: "none" | "authenticate" | "authorize" | "retry" | string;
  source?: "project" | "user" | "plugin" | "builtin" | string;
  configSource?: string;
  builtIn?: boolean;
  configured?: boolean;
  /** @deprecated same as enabled */
  autoStart: boolean;
  /** @deprecated ignored by runtime */
  tier?: "background" | "eager" | string;
  command?: string;
  args?: string[];
  url?: string;
  envKeys?: string[];
  headerKeys?: string[];
  tools: number;
  toolCount?: number;
  prompts: number;
  resources: number;
  hasTools?: boolean;
  error?: string;
  toolList?: MCPToolView[];
  callTimeoutSeconds?: number;
  toolTimeoutSeconds?: Record<string, number>;
  requiresLaunchApproval?: boolean;
  authStatus?: "none" | "possible" | "required" | string;
  authUrl?: string;
  authConfigured?: boolean;
  managedByPlugin?: string;
}
export interface MCPToolView {
  name: string;
  description: string;
  readOnlyHint?: boolean;
  destructiveHint?: boolean;
  schemaError?: string;
}
export interface SkillView {
  name: string;
  description: string;
  scope: string;
  sourceDir?: string;
  runAs: string;
  enabled: boolean;
  plugin?: string;
  model?: string;
  effort?: string;
  allowedTools?: string[];
  readOnly?: boolean;
  color?: string;
  invocation?: string;
  invocationMode?: string;
  body?: string;
  configuredModel?: string;
  configuredEffort?: string;
  // 任务 1151：该 profile 生效模型（per-name 覆盖 → frontmatter model → 继承链）
  // 的 effort 合法档位域（含 composer 的 auto，wire 非法档已过滤）；
  // effortAliasFold 为 MiMo 身份标记；effortApplies=false 表示已保存档位会被
  // 运行时丢弃。缺字段（旧 mock/测试夹具）时前端回退静态四档。
  effortLevels?: string[];
  effortAliasFold?: boolean;
  effortApplies?: boolean;
}

/** 任务 1151：EffortDomainForRef 的返回形状——一个模型引用的 effort 菜单域。 */
export interface EffortDomainView {
  supported: boolean;
  levels: string[];
  aliasFold?: boolean;
}
export interface SkillRootSkillView {
  name: string;
  description: string;
  scope: string;
  runAs: string;
  plugin?: string;
  model?: string;
  effort?: string;
  allowedTools?: string[];
  color?: string;
  invocation?: string;
}
export interface SkillRootView {
  dir: string;
  scope: string;
  priority: number;
  status: string;
  enabled: boolean;
  configured: boolean;
  removable: boolean;
  skills: number;
  skillItems?: SkillRootSkillView[];
  warning?: string;
}
export interface CapabilitiesView {
  servers: ServerView[];
  skills: SkillView[];
  skillRoots: SkillRootView[];
  plugins: PluginView[];
  allowImplicitInvocation?: boolean;
}
// tl1422: external agent one-click import (commands/skills/MCP) wire shapes.
export interface AgentImportSourceView {
  tool: string;
  detected: boolean;
  paths?: Record<string, string>;
  note?: string;
  items: number;
}
export interface AgentImportItemView {
  id: string;
  tool: string;
  kind: "command" | "skill" | "mcp" | string;
  name: string;
  description?: string;
  sourcePath?: string;
  preview?: string;
  conflict: boolean;
  nativelyActive: boolean;
  recommended: boolean;
  notes?: string[];
}
export interface AgentImportScanView {
  sources?: AgentImportSourceView[];
  items?: AgentImportItemView[];
}
export interface AgentImportRequestView {
  id: string;
  policy: "skip" | "overwrite" | "rename" | string;
}
export interface AgentImportOutcomeView {
  id: string;
  tool: string;
  kind: string;
  name: string;
  status: "imported" | "renamed" | "skipped" | "failed" | string;
  detail?: string;
}
export interface AgentImportReceiptView {
  imported: number;
  skipped: number;
  failed: number;
  items?: AgentImportOutcomeView[];
  skillsRefreshed?: boolean;
  commandsReloaded?: boolean;
}
export interface SkillsSettingsView {
  skills: SkillView[];
  skillRoots: SkillRootView[];
  allowImplicitInvocation?: boolean;
}
export interface SubagentProfileInput {
  name: string;
  description: string;
  systemPrompt: string;
  color?: string;
  model?: string;
  effort?: string;
  allowedTools?: string[];
  readOnly?: boolean;
  scope?: "project" | "global";
}
export interface PluginView {
  name: string;
  version?: string;
  description?: string;
  source?: string;
  root: string;
  manifestKind?: string;
  enabled: boolean;
  skills: number;
  commands?: number;
  hooks: number;
  mcpServers: number;
  agents?: number;
  compatibility?: "full" | "partial" | "none" | string;
  mappedCapabilities?: string[];
  skippedCapabilities?: PluginCompatibilityIssue[];
  skillDetails?: PluginSkillView[];
  agentDetails?: PluginAgentView[];
  commandDetails?: PluginCommandView[];
  hookDetails?: PluginHookView[];
  mcpServerDetails?: PluginMCPServerView[];
  warnings?: string[];
  error?: string;
}
export interface PluginCompatibilityIssue {
  capability: string;
  path?: string;
  reason: string;
}
export interface PluginAgentView {
  name: string;
  description?: string;
  path?: string;
  invocation?: string;
  model?: string;
  allowedTools?: string[];
}
export interface PluginSkillView {
  name: string;
  description?: string;
  path?: string;
  invocation?: string;
  runAs?: string;
}
export interface PluginCommandView {
  name: string;
  description?: string;
  argHint?: string;
  path?: string;
  invocation?: string;
  shadowed?: boolean;
  shadowedByPlugin?: string;
}
export interface PluginHookView {
  event: string;
  match?: string;
  command?: string;
  contextFile?: string;
  description?: string;
}
export interface PluginMCPServerView {
  name: string;
  displayName?: string;
  description?: string;
  transport?: string;
  command?: string;
  url?: string;
  autoStart?: boolean;
}
export interface PluginInstallOptions {
  dryRun?: boolean;
  link?: boolean;
  replace?: boolean;
  name?: string;
}
export interface MCPServerInput {
  name: string;
  transport: string; // stdio | http | sse
  command: string;
  args: string[];
  url: string;
  env?: Record<string, string> | null;
  headers?: Record<string, string> | null;
  autoStart?: boolean | null;
  callTimeoutSeconds?: number | null;
  toolTimeoutSeconds?: Record<string, number> | null;
}

export interface MCPInstallResult {
  name: string;
  state: "ready" | "action_required" | "issue";
  toolCount: number;
  action: "none" | "authenticate" | "authorize" | "retry";
  message: string;
}

export interface MCPMarketplaceEntry {
  name: string;
  suggestedName: string;
  title?: string;
  description?: string;
  version?: string;
  repositoryUrl?: string;
  installable: boolean;
  unavailableReason?: string;
  transport?: "stdio" | "http" | "sse" | string;
  command?: string;
  args: string[];
  url?: string;
}

export interface MCPMarketplaceView {
  servers: MCPMarketplaceEntry[];
  cached: boolean;
  warning?: string;
}

export interface ModelInfo {
  displayName?: string;
  /** tl1547 (A1): the connection's display label (settings displayName);
   *  display-only — `provider` stays the stable routing identity. */
  providerLabel?: string;
  ref: string; // "provider/model" — pass to SetModel
  provider: string;
  model: string;
  current: boolean;
  contextWindow?: number;
  vision?: boolean;
}

export interface EffortInfo {
  options?: { id: string; name: string; description?: string }[];
  supported: boolean;
  current: string; // adapter-owned ID; "auto" inherits the configured default
  default: string;
  levels: string[];
  // Task effortfix2: MiMo identity mark — the composer folds the four honest
  // tiers ONLY when this is true (never by sniffing the vocabulary shape).
  aliasFold?: boolean;
}

// Slash sub-command / argument completion (desktop/app.go SlashArgs). Mirrors the
// CLI's arg hints so the composer can suggest e.g. /skill → list/show/new/paths.
export interface SlashArgItem {
  label: string;
  insert: string; // token to place at the current position
  hint: string;
  descend: boolean; // re-open the menu one level deeper after accepting
}
export interface SlashArgsResult {
  items: SlashArgItem[];
  from: number; // byte offset where the current token begins
}

// Memory panel payloads (desktop/app.go MemoryView).
export interface MemoryDoc {
  path: string;
  scope: string; // "user" | "ancestor" | "project" | "local"
  directory?: string;
  body: string;
  imports: Array<{ path: string; sourcePath: string }>;
  depth: number;
  order: number;
  precedence: number;
}

export interface InstructionDiagnostic {
  code: string;
  path: string;
  sourcePath?: string;
  line?: number;
  message: string;
}

export interface MemoryFact {
  id?: string;
  revision?: number;
  createdAt?: string;
  updatedAt?: string;
  name: string;
  title?: string;
  description: string;
  type: string; // "user" | "feedback" | "project" | "reference"
  scope: string; // "project" | "global"
  body: string;
  freshness: string; // "fresh" | "current" | "stale"
}

export interface MemoryConflict {
  key: string;
  projectId: string;
  projectName: string;
  globalId: string;
  globalName: string;
  resolution: "project_over_global";
}

export interface MemoryRecallHit {
  id: string;
  revision: number;
  name: string;
  title?: string;
  type: string;
  scope: string;
  score: number;
  freshness: string;
  reason: string;
  snippet: string;
}

export interface MemoryRecallTrace {
  query: string;
  hits: MemoryRecallHit[];
  omitted: number;
  charBudget: number;
  usedChars: number;
  suppressed?: string;
}

export interface MemoryArchive extends MemoryFact {
  path: string;
  archivedAt?: string;
}

export interface MemoryScope {
  scope: string; // "user" | "project" | "local"
  path: string;
}

export interface MemorySuggestion {
  id: string;
  name: string;
  title: string;
  description: string;
  type: string;
  scope: string; // "project" | "global"
  body: string;
  reason: string;
  evidence: string[];
}

export interface SkillSuggestion {
  id: string;
  name: string;
  description: string;
  scope: string;
  body: string;
  reason: string;
  evidence: string[];
}

export interface MemorySuggestionsView {
  memories: MemorySuggestion[];
  skills: SkillSuggestion[];
  generatedAt: string;
  available: boolean;
  source: string;
}

export interface MemoryView {
  docs: MemoryDoc[];
  facts: MemoryFact[];
  archives: MemoryArchive[];
  scopes: MemoryScope[];
  instructionDiagnostics: InstructionDiagnostic[];
  conflicts: MemoryConflict[];
  lastRecall: MemoryRecallTrace;
  storeDir: string;
  storeGlobalDir?: string;
  available: boolean;
}

// SettingsTab is the top-level navigation item in the Settings Centre modal.
export type SettingsTab = "general" | "models" | "model-stats" | "providers" | "bots" | "mcp" | "remote" | "localserver" | "skills" | "subagents" | "plugins" | "experimental" | "memory" | "hooks" | "diagnostics" | "shortcuts" | "permissions" | "sandbox" | "network" | "appearance" | "storage" | "updates";

/** Crash-pending queue state from App.CrashPendingDiagnostics (task 618).
 * AtCapacity means the queue hit its cap — expected only while uploads keep
 * failing (e.g. the 2026-10-08 upstream 503), so the UI uses it as the
 * "uploads are stuck" hint. */
export interface CrashPendingDiagnosticsReport {
  count: number;
  capacity: number;
  retentionDays: number;
  oldestAt?: string;
  newestAt?: string;
  atCapacity: boolean;
}

/** One-click analysis prerequisite probes from App.CrashAnalysisAvailability
 * (task 617 route B). Each failed flag maps to one distinct user notice;
 * StartCrashAnalysis re-checks all of them before starting. Task 687:
 * workspaceReady is informational only — the analysis self-hosts in a fresh
 * Global tab, so it no longer gates the flow. */
export interface CrashAnalysisAvailabilityReport {
  sourceReady: boolean;
  sourceDir?: string;
  ghAuthenticated: boolean;
  ghCheckDetail?: string;
  workspaceReady: boolean;
  ready: boolean;
}

/** Task 663 gap ①/⑥: hang-side probe from App.HangAnalysisAvailability. The
 * verdict is the doctor responsiveness classification (task 370); `hung` is
 * the backend's explicit gate (silent, or first_response_wait past the
 * silence threshold) so the UI never re-implements the state machine. */
export interface HangAnalysisAvailabilityReport {
  sessionPath?: string;
  verdict: string;
  detail?: string;
  hung: boolean;
  ready: boolean;
}

/** Task 663 gap ②: read model for the analysis progress poller
 * (App.CrashAnalysisProgress). Active=false before the first analysis run of
 * this process; done means the analysis turn settled or its hosting tab is
 * gone. */
export interface CrashAnalysisProgressReport {
  active: boolean;
  sessionPath?: string;
  startedAt?: string;
  running: boolean;
  done: boolean;
  doneAt?: string;
}

/** Task 663 gap ④: the boot-time pending-crash snapshot behind the startup
 * analysis entry (App.PendingCrashSnapshot). Reports are schema-2 payload
 * JSONs (newest first) ready to hand to StartCrashAnalysis verbatim. */
export interface PendingCrashSnapshotReport {
  count: number;
  reports?: string[];
  /** tl2431: keys (eventId, falling back to dedupKey — same precedence as the
   * Go side crashAnalyzedKey) of already-analyzed reports. The banner checks
   * the newest payload's identity against this list to paint the 已分析 ·
   * 再次分析 face; re-analysis stays allowed, this only makes it distinct.
   * Absent/empty = nothing analyzed (a corrupt backend list fails open the
   * same way), so the field is optional. */
  analyzedKeys?: string[];
}

/** Extension runtime doctor report from App.RuntimeDoctor. */
export interface RuntimeDoctorReport {
  text: string;
  publishedGeneration: number;
  allowResume: boolean;
  cleanRollback: boolean;
  hasIrreversible: boolean;
  noOpRebuilds: number;
  fullRebuilds: number;
  subgraphRebuilds: number;
  staleDrops: number;
  admissionRejected: number; runtimeOwnerFallbacks: number;
}

/** Capability diagnostics report from App.CapabilityDiagnostics (capdiag.Report). */
export interface CapabilityDiagnosticsReport {
  schema_version: number;
  root: string;
  live: boolean;
  summary: {
    errors: number;
    warnings: number;
    infos: number;
    instructions: number;
    skills: number;
    commands: number;
    hooks: number;
    plugins: number;
    mcp_servers: number;
  };
  instructions: { docs: Array<{ path: string; scope: string; directory?: string; depth: number; order: number }> };
  skills: CapabilityAssetReport;
  commands: CapabilityAssetReport;
  hooks: {
    trusted_project: boolean;
    project_defines_hooks: boolean;
    sources: Array<{ scope: string; path: string; status: string; hook_count: number; parse_error?: string }>;
    entries: Array<{
      event: string;
      match?: string;
      command?: string;
      context_file?: string;
      description?: string;
      timeout_ms?: number;
      scope: string;
      source: string;
      blocking: boolean;
    }>;
  };
  plugins: {
    state_path?: string;
    packages: Array<{
      name: string;
      enabled: boolean;
      version?: string;
      root: string;
      manifest_kind?: string;
      skills: number;
      commands: number;
      hooks: number;
      mcp_servers: number;
      warnings?: string[];
      status: string;
    }>;
  };
  mcp: {
    servers: Array<{
      name: string;
      source?: string;
      package_owner?: string;
      transport: string;
      start_intent: string;
      command?: string;
      url_host?: string;
      env_keys?: string[];
      header_keys?: string[];
      runtime_status?: string;
      tool_count?: number;
      tools?: Array<{ name: string; read_only_hint?: boolean }>;
      error?: string;
    }>;
  };
  issues: CapabilityIssue[];
}

export interface CapabilityAssetReport {
  roots: Array<{ path: string; scope?: string; status: string }>;
  entries: Array<{
    name: string;
    description?: string;
    scope?: string;
    path: string;
    status: string;
    winner_path?: string;
    error?: string;
    run_as?: string;
  }>;
  winners: number;
  shadowed: number;
  disabled?: number;
  parse_errors?: number;
}

export interface CapabilityIssue {
  severity: "error" | "warning" | "info" | string;
  code: string;
  subsystem: string;
  name?: string;
  source?: string;
  message: string;
  remediation?: string;
  settings_tab?: string;
}
// Settings panel payloads (desktop/settings_app.go).
export interface ProviderView {
  displayName?: string;
  hidden?: boolean; // kept out of every picker; refs still resolve
  name: string;
  presetId?: string; // stable curated identity; read-only in the connection editor
  catalog?: ProviderCatalog; // protocol routes for this installed connection, including hidden legacy presets
  builtIn: boolean;
  added: boolean;
  kind: string;
  baseUrl: string;
  chatUrl?: string; // legacy OpenAI chat endpoint override; preserved for old-config compatibility
  requestUrl?: string; // exact provider request URL written by the current settings UI
  models: string[];
  visionModels: string[]; // legacy subset; new UI derives capability from modelOverrides
  visionModelsConfigured: boolean; // legacy explicit-list marker retained for old configs
  visionCapability?: "configurable" | "unsupported"; // backend authority; absent on older Wails payloads
  highSpeedModels?: string[]; // subset of models the user marked as high-throughput
  modelsUrl: string; // optional override for model discovery; empty derives from baseUrl
  default: string;
  apiKeyEnv: string;
  headers?: Record<string, string> | null; // optional extra request headers for compatible gateways
  extraBody?: Record<string, unknown> | null; // optional extra top-level request body fields for compatible gateways
  authHeader?: boolean; // Anthropic-compatible: send Authorization: Bearer instead of x-api-key
  noProxy?: boolean; // reach this provider's endpoint directly, bypassing the configured/system proxy
  keySet: boolean; // the env var currently resolves to a value
  requiresKey?: boolean; // false for explicit no-auth providers
  configured?: boolean; // selectable: key is set or no key is required
  keySource?: string;
  keySourcePath?: string;
  balanceUrl: string; // optional wallet-balance endpoint; "" disables the readout
  contextWindow: number;
  reasoningProtocol: string; // auto|deepseek|glm|kimi-k3|openai|none; empty = auto/model registry
  thinking: string; // provider-specific thinking override: ""|enabled|disabled|adaptive
  webSearch?: boolean; // expose a provider-executed web search tool when supported
  serverWebSearchCapability?: boolean; // backend-verified provider capability; absent on older Wails payloads
  supportedEfforts: string[]; // custom /effort levels; empty = use built-in Kind/BaseURL default
  defaultEffort: string; // /effort level when user picks "auto" or unset; "" = supportedEfforts[0]
  modelOverrides?: ProviderModelOverrideView[] | null;
  modelCapabilities?: ProviderModelCapabilityView[] | null;
  recommendedUpgradeAvailable?: boolean; // official legacy OpenAI entry can switch to recommended Anthropic access
  modelCatalogFingerprint?: string; // opaque compare-and-apply token for background model discovery
}

export interface ProviderModelCatalogUpdate {
  name: string;
  expectedFingerprint: string;
  models: string[];
  default: string;
  visionModels: string[];
  modelCapabilities?: ProviderModelCapabilityUpdate[];
}

export interface ProviderModelCapabilityView {
	automaticState?: string;
	automaticSource?: string;
	imageInputEnableAllowed?: boolean;
	imageInputBlockReason?: string;
  // 任务 1008：音频输入的协议门（false=硬置灰，如 Anthropic 协议）与原因。
  audioInputEnableAllowed?: boolean;
  audioInputBlockReason?: string;
  // tl1767：视频输入的协议门（false=硬置灰，如 Anthropic 协议）与原因。
  videoInputEnableAllowed?: boolean;
  videoInputBlockReason?: string;
  model: string;
  inputModalities: string[];
  state: "supported" | "unsupported" | "unknown" | string;
  source: string;
}

export interface ProviderModelCapabilityUpdate {
  model: string;
  inputModalities: string[];
}



export interface ProviderModelOverrideView {
  model: string;
  reasoningProtocol: string;
  supportedEfforts: string[];
  defaultEffort: string;
  vision?: boolean | null;
  /** 任务 1008：音频输入三态（null=auto，跟随能力探测）。 */
  audio?: boolean | null;
  /** tl1767：视频输入三态（null=auto，跟随能力探测）。 */
  video?: boolean | null;
  /** tl2526：输出能力声明三态（null=未声明，弹窗展示默认）。勾「图片」供 generate_image 使用；勾「音频」为 TTS 预留；文本默认参与对话。 */
  outputText?: boolean | null;
  outputImage?: boolean | null;
  outputAudio?: boolean | null;
  contextWindow?: number;
  maxOutputTokens?: number;
}

// BalanceInfo is the wallet-balance readout (desktop/app.go Balance). available
// is false when the provider declares no balanceUrl or a fetch failed; display is
// the formatted amount in an original wallet currency; no implicit FX conversion.
export interface BalanceInfo {
  available: boolean;
  display: string;
  detail?: string;
  complete?: boolean;
  rateDate?: string;
  approx?: boolean;
  currencies?: string[];
  primaryCurrency?: string;
  costDisplayCurrency?: string;
  multiCurrency?: boolean;
  err?: string;
}

// ── Usage statistics (desktop/stats_app.go) ────────────────────────────────

// UsageStatsRequest selects the aggregation range and optional entry-point
// filter for the usage statistics panel. Range is "7" | "14" | "30" | "90" |
// "custom"; custom requires from/to as "2006-01-02" (inclusive, local dates).
// Source "" or "all" aggregates every entry point; "desktop" | "cli" | "serve"
// | "bot" | "remote" filters to that source's records.
export interface UsageStatsRequest {
  range: string;
  from?: string;
  to?: string;
  source?: string;
}

// DailyTokenUsage is one day's token total, per-model split and turn count in
// the daily trend series.
export interface DailyTokenUsage {
  day: string; // "2006-01-02"
  total: number;
  byModel: Record<string, number>; // model ref -> tokens
  byProvider: Record<string, number>; // provider name -> tokens
  requests: number; // API calls that day
  turns: number;
  cacheHit: number; // cached input tokens that day
  cacheMiss: number; // uncached input tokens that day
}

// ModelTokenUsage is one model's aggregate within the range.
export interface ModelTokenUsage {
  model: string; // canonical "provider/model"
  provider: string;
  tokens: number;
  percent: number; // 0..100
}

// ProviderTokenUsage is one provider's aggregate within the range.
export interface ProviderTokenUsage {
  provider: string;
  tokens: number;
  percent: number;
}

// UsageStatsRange is the full aggregate the settings panel renders.
export interface UsageStatsRange {
  from: string;
  to: string;
  tokens: number;
  requests: number; // API calls
  turns: number; // completed turns
  cacheHit: number;
  cacheMiss: number;
  activeDays: number;
  topModel: string;
  topProvider: string;
  daily: DailyTokenUsage[];
  models: ModelTokenUsage[];
  providers: ProviderTokenUsage[];
}

// JobView is one running background job (desktop/app.go Jobs) for the status bar.
export interface JobView {
  id: string;
  kind: string; // "bash" | "task"
  label: string;
  // tl1033: untruncated source text behind label (a bash job's full command).
  // The capsule hover card prefers it and falls back to label when absent.
  detail?: string;
  status: string; // "running"
  startedAt: number; // unix milliseconds
  tps?: number; // sub-agent streaming rate in tok/s (#9521 popover heartbeat); omitted when unknown
  // tl1387 二轮: the dispatching task/fleet call id — nested_sink.go re-parents
  // the background child's live tool events under it, so the dock panel's
  // registry job row can project the child's work process even while the
  // transcript card itself is missing. Absent for bash jobs.
  parentToolCallId?: string;
  // tl1950: links a background task/wake job to its persisted sub-agent ref
  // and execution generation so the directory merges woken runs cleanly by ref.
  subagentRef?: string;
  executionId?: string;
}

// tl1479: one background job's recent output for the capsule's bash output
// detail (desktop/job_output_app.go JobOutputForTab). Text is the bounded
// tail snapshot the jobs manager serves — non-consuming, so bash_output's
// incremental cursor is untouched. found=false means the id is unknown (the
// job already left the manager or the tab has no controller).
export interface JobOutputView {
  text: string;
  status: string;
  found: boolean;
}

// SubagentArtifactView is one persisted sub-agent transcript owned by the
// current session (desktop/subagents_app.go ListSubagentsByParent, task 447
// capsule). Whitelisted projection of the on-disk sidecar metadata.
export interface SubagentArtifactView {
  ref: string;
  createdAt: number; // unix milliseconds
  updatedAt: number; // unix milliseconds
  status: string; // "running" | "completed" | "failed" | "interrupted"
  outcome?: string;
  kind?: string; // "task" | "skill"
  name?: string;
  // tl1209: dispatch line the parent model passed with the call. Panels
  // prefer it over name — same-profile records ("ask", "task") are
  // otherwise indistinguishable.
  description?: string;
  model?: string;
  parentSession?: string;
  // tl1664: the dispatch call id (agent.SubagentMeta.ParentToolCallID). The
  // dock's running section dedupes the sidecar row against the transcript
  // card by it — the card's item.id IS this call id — closing the
  // dispatch→first-progress window where the card had no ref yet and both
  // sources counted the same child.
  parentToolCallId?: string;
  hasTranscript: boolean; // false = meta survived without its jsonl; not openable
  // 任务616: messages persisted in the sub-agent's mailbox but not yet
  // delivered (badge in the capsule directory; delivered at the next
  // tool-round gap when running, or the next continue_from when parked).
  pendingMail: number;
  // tl1950: latest execution generation and round count for woken/resumed runs.
  executionId?: string;
  round?: number;
}

// SubagentSendReceiptView is the delivery outcome of one capsule mailbox send
// (desktop/subagent_send_app.go): steered = injected mid-turn;
// resumed_background = terminal sub-agent woken to resume in the background;
// queued = the run is finishing; parked = no live controller, kept on disk;
// disabled = the messaging switch is off.
export interface SubagentSendReceiptView {
  messageId: string;
  disposition: "steered" | "queued" | "parked" | "resumed_background" | "disabled";
  jobId?: string;
  executionId?: string;
  ref?: string;
}

export interface ActiveWorkView {
  running: boolean;
  pendingPrompt: boolean;
  cancellable: boolean;
  jobs: JobView[];
}

export interface JobCancelBatchView {
  cancelled: string[];
  notRunning: string[];
}

export interface BackgroundRuntimeView {
  tabId: string;
  title: string;
  detached: boolean;
  running: boolean;
  pendingPrompt: boolean;
  jobs: JobView[];
}

// ForegroundSubagentView is one running foreground (synchronous) sub-agent
// (desktop/foreground_subagents.go RunningSubagents, task 557). Foreground
// children block inside the parent turn and never register as jobs, so the
// capsule's job-based running list cannot see them — this is the third
// running-work source. Background sub-agents never appear here (they are
// represented by their job row), so the two sources are disjoint.
export interface ForegroundSubagentView {
  tabId: string;
  title?: string; // owning tab display title; empty when the tab is unknown
  ref: string;
  executionId?: string;
  name?: string; // skill/worker name; the row falls back to the ref
  // tl1209: dispatch line the parent model passed with the call; panels
  // prefer it over name for the same reason as SubagentArtifactView.
  description?: string;
  startedAt: number; // unix milliseconds
  parentToolCallId?: string; // dispatch-batch key shared by one parallel call (task 667; capsule UI ignores it)
  // tl1447: 子代理最后一次可观测活动的时刻（unix ms；desktop 前台登记表维护，
  // 进度事件逐次刷新）。缺省 = 无活跃面（旧行），静默判定按 0 处理（不虚报）。
  lastActivityAt?: number;
}

export interface WorkspaceConflictView {
  state: "none" | "local" | "external";
  ownerTabId?: string; ownerTitle?: string;
  ownerScope?: string; ownerLabel?: string;
  ownerWork: ActiveWorkView;
  canReveal: boolean;
  canCreateWorktree: boolean;
}

export interface PermissionsView {
  mode: string; // "ask" | "allow" | "deny"
  allow: string[];
  ask: string[];
  deny: string[];
}

export interface SandboxView {
  bash: string; // "enforce" | "off"
  network: boolean;
  workspaceRoot: string;
  allowWrite: string[];
  optimisticWrite?: boolean; // optimistic-concurrency write mode (#9213)
  effectiveWorkspaceRoot: string;
  effectiveWriteRoots: string[];
  shell: string; // "auto" | "bash" | "powershell" | "pwsh"
  effectiveShell?: string; // bound shell: "bash" | "zsh" | "sh" | "git-bash" | "powershell" | "pwsh"
  resolvedShell?: string; // shell a reload would pick now
  shellReloadRequired?: boolean;
  shellCapabilities: ShellCapabilityView[];
  gitCapability?: ShellCapabilityView | null;
  shellInstallAction?: ShellInstallActionView | null;
  shellRepairGuidance?: { manager: string; command?: string } | null;
  gitRepairGuidance?: { manager: string; command?: string } | null;
}
// One discovered interpreter: usable on this host, where, and why not.
export interface ShellCapabilityView {
  id: string; // "bash" | "zsh" | "sh" | "git-bash" | "powershell" | "pwsh"
  variant?: string;
  available: boolean;
  path?: string;
  source?: string;
  reason?: string;
}
// Optional manual repair action the sandbox section may offer (Windows only).
export interface ShellInstallActionView {
  id: string; // "git-for-windows"
  mode: string; // "manual"
  available: boolean;
  manualUrl?: string;
}
// Structured outcome of InstallShellSupport.
export interface ShellInstallResult {
  status: string; // "manual_required" | "unsupported_platform"
  path?: string;
  reason?: string;
  manualUrl?: string;
}

export interface NetworkProxyView {
  type: string;
  server: string;
  port: number;
  username: string;
  password: string;
}

export interface NetworkView {
  proxyMode: string; // "auto" | "custom" | "off" (backend may still return legacy "env")
  proxyUrl: string;
  noProxy: string;
  proxy: NetworkProxyView;
}

export interface AgentView {
  temperature: number;
  maxSteps: number;
  plannerMaxSteps: number;
  maxSubagentDepth: number;
  maxSubagentConcurrency: number;
  maxParallelWriters: number;
  systemPrompt: string;
  reasoningLanguage: string; // "auto" | "zh" | "en"
  compactRatio?: number; // Advanced global default; older backends omit it.
  effectiveCompactRatio?: number; // Active local session after project overrides.
  compactRatioOverridden?: boolean;
}

export interface BotAllowlistView {
  enabled: boolean;
  allowAll: boolean;
  qqUsers: string[];
  feishuUsers: string[];
  weixinUsers: string[];
  qqApprovers: string[];
  feishuApprovers: string[];
  weixinApprovers: string[];
  qqAdmins: string[];
  feishuAdmins: string[];
  weixinAdmins: string[];
  qqGroups: string[];
  feishuGroups: string[];
  weixinGroups: string[];
  dingtalkUsers: string[];
  dingtalkApprovers: string[];
  dingtalkAdmins: string[];
  dingtalkGroups: string[];
}

export interface BotAccessView {
  enabled: boolean;
  allowAll: boolean;
  pairingEnabled: boolean;
  users: string[];
  groups: string[];
  approvers: string[];
  admins: string[];
}

export interface BotSelfUserIDsView {
  qq: string[];
  feishu: string[];
  weixin: string[];
  dingtalk: string[];
}

export interface BotPairingView {
  enabled: boolean;
  requestTtlMinutes: number;
  maxPendingPerPlatform: number;
}

export interface BotControlView {
  enabled: boolean;
  addr: string;
  tokenEnv: string;
}

export interface BotRouteView {
  connectionId: string;
  platform: string;
  chatType: string;
  chatId: string;
  userId: string;
  threadId: string;
  model: string;
  toolApprovalMode: ToolApprovalMode | "" | string;
  workspaceRoot: string;
}

export interface QQBotView {
  enabled: boolean;
  appId: string;
  appSecretEnv: string;
  secretSet: boolean;
  sandbox: boolean;
  model: string;
  toolApprovalMode: ToolApprovalMode | "" | string;
  workspaceRoot: string;
  access: BotAccessView;
}

export interface FeishuBotView {
  enabled: boolean;
  domain: string;
  appId: string;
  appSecretEnv: string;
  secretSet: boolean;
  verificationToken: string;
  mode: string;
  webhookPort: number;
  requireMention: boolean;
}

export interface WeixinBotView {
  enabled: boolean;
  accountId: string;
  tokenEnv: string;
  tokenSet: boolean;
  apiBase: string;
}

export interface DingtalkBotView {
  enabled: boolean;
  clientId: string;
  clientSecretEnv: string;
  secretSet: boolean;
  botName: string;
  requireMention: boolean;
  model: string;
  toolApprovalMode: string;
  workspaceRoot: string;
  access: BotAccessView;
}

export interface BotConnectionCredentialView {
  appId: string;
  appSecretEnv: string;
  accountId: string;
  tokenEnv: string;
  secretSet: boolean;
}

export interface BotConnectionSessionMappingView {
  remoteId: string;
  sessionId: string;
  sessionSource: string;
  chatType: string;
  userId: string;
  threadId: string;
  scope: "global" | "project" | string;
  workspaceRoot: string;
  updatedAt: string;
}

export interface BotConnectionView {
  id: string;
  provider: "qq" | "feishu" | "weixin" | string;
  domain: "qq" | "feishu" | "lark" | "weixin" | string;
  label: string;
  enabled: boolean;
  status: "disconnected" | "pending" | "connected" | "error" | string;
  model: string;
  toolApprovalMode: ToolApprovalMode | "" | string;
  workspaceRoot: string;
  access: BotAccessView;
  credential: BotConnectionCredentialView;
  sessionMappings: BotConnectionSessionMappingView[];
  lastError: string;
  createdAt: string;
  updatedAt: string;
}

export interface BotSettingsView {
  enabled: boolean;
  model: string;
  toolApprovalMode: ToolApprovalMode | "" | string;
  maxSteps: number;
  debounceMs: number;
  queueMode: string;
  queueCap: number;
  queueDrop: string;
  ignoreSelfMessages: boolean;
  selfUserIds: BotSelfUserIDsView;
  control: BotControlView;
  pairing: BotPairingView;
  routes: BotRouteView[];
  allowlist: BotAllowlistView;
  qq: QQBotView;
  feishu: FeishuBotView;
  weixin: WeixinBotView;
  dingtalk: DingtalkBotView;
  connections: BotConnectionView[];
}

export interface BotRuntimeStatusView {
  running: boolean;
  status: string;
  message: string;
  connections: number;
  startedAt: string;
  platforms: Record<string, string>;
}

export interface BotInstallStartResult {
  ok: boolean;
  provider: string;
  domain: string;
  installId: string;
  url: string;
  deviceCode: string;
  userCode: string;
  interval: number;
  expireIn: number;
  message: string;
}

export interface BotInstallPollResult {
  done: boolean;
  connection: BotConnectionView;
  status: string;
  message: string;
  error: string;
}

export interface HookConfigView {
  event: string;
  match?: string;
  command: string;
  description?: string;
  timeout?: number;
  cwd?: string;
}

export interface HooksSettingsView {
  scope: string;
  path: string;
  projectRoot: string;
  trusted: boolean;
  hooks: HookConfigView[];
  events: string[];
}

export interface BotConnectionDiagnostic {
  id: string;
  label: string;
  status: string;
  message: string;
  messageId: string;
  phase: string;
  code: string;
  reportKind: string;
  reportDetail: string;
  occurredAt: string;
}

export type { ModelSettingsChange, ModelSettingsResult } from "./modelSettingsTypes";

export interface DesktopStartupSettingsView {
  /** Restart-and-update experiment switch (task 81); off unless the user opts in. */
  experimentalRestartUpdate?: boolean;
  /** Fork first-launch notice switch (task 670), resolved; default on per user ruling. */
  forkNotice?: boolean;
  /** Agent-facing restart_update tool switch (task 254); off unless the user opts in; boot snapshot. */
  experimentalAutonomousUpdate?: boolean;
  /** Auto-resume scope after an update restart (task 254): off | goal_autopilot | all. */
  autonomousUpdateResume?: string;
  /** Update-complete chime (task 277): plays once on the first launch after a version swap; off by default. */
  updateChime?: boolean;
  /** Update-chime melody (task 512): "nokia" | "mario", normalized server-side; empty reads nokia. */
  updateChimeTune?: string;
  /** Session-monitor board experiment switch (task 123); off unless the user opts in. */
  experimentalSessionMonitor?: boolean;
  /** Split-view experiment switch (task 70-1); off unless the user opts in. */
  experimentalSplitView?: boolean;
  // tl2041：experimentalCollabGroupView（task-677 legacy）类型残留随键退役——
  // config [desktop] 字段、config/App/bridge 三层 setter 链全拆，恒 undefined
  // 的死类型残留不再保留（tl1741x experimentalCollabHub 同款口径）。
  // tl1741x：experimentalCollabHub（856③）镜像字段随撤开关退役——协作中心
  // 入口常显，Go view 侧已无此字段（settings_app.go tl1741 注记），恒
  // undefined 的死类型残留不再保留。
  /** Cross-session message auto-fold (task 705): collapse over-long collab messages into a summary bar; off = render in full. */
  experimentalSessionCollabAutoFold?: boolean;
  /** Trajectory view switch (task 704): gates the topicbar transcript|trajectory switch and the trajectory surface; off = transcript only. */
  experimentalTrajectoryView?: boolean;
  /** Feedback inbox experiment switch (task 121); off unless the user opts in. */
  experimentalFeedback?: boolean;
  /** Feedback touchpoint dial (task 172); off unless the user opts in; boot snapshot. */
  experimentalFeedbackNudge?: boolean;
  /** Todo-sidebar experiment switch (task 259); off unless the user opts in; boot snapshot. */
  experimentalTodoSidebar?: boolean;
  // tl2053 B1：experimentalSubagentPanel 视图字段随子代理页移除退役（恒开）。
  /** Session graph wall (task 505); off unless the user opts in; boot snapshot. */
  experimentalSessionWall?: boolean;
  /** Composer history picker + narrowed ArrowUp (task 261); off by default; boot snapshot. */
  experimentalPromptHistoryPicker?: boolean;
  /** Tab-strip adaptive compression (task 506); off by default; tiered tab width once >8 tabs. */
  experimentalTabCompress?: boolean;
  /** Left-sidebar hover-to-expand (task 826): 300ms mis-touch guard, folds back 15s after the pointer leaves, reclaiming only hover-made expansions; off by default. */
  experimentalSidebarHoverLeft?: boolean;
  /** Right-dock hover-to-expand (task 826): the left switch's counterpart, fully independent; off by default. */
  experimentalSidebarHoverRight?: boolean;
  /** Composer 权限选择器形态二选一（任务 940）：off（默认）=现分段按钮组，on=zcode 同款下拉框（省空间）；纯前端门，保存即生效。 */
  experimentalApprovalSelect?: boolean;
  // tl1796 r2：experimentalAutopilotComposer（tl1796 一期显隐门字段）随撤
  // 开关退役——autopilot 档恒显（composer 模式条第四档无门）。
  // 任务 959 ①（experimentalTableWrap）：tl2594 随开关退役——表格按栏宽换行恒开，
  // 线面类型不再携带该字段。
  /** composer 发送目标选择器形态二选一（任务 959 ②）：off（默认）= 三按钮组（左栏/右栏/同时发送）不变，on = 下拉框（复用 940 形态机制）；纯前端门，保存即生效。 */
  experimentalSendTargetSelect?: boolean;
  /** 流式滚动平滑跟随（tl 1165，DSH ScrollFollow 同款四条防线）：off（默认）= 每次流式尾部写入瞬移定位不变，on = 原生平滑 scrollTo（未完成目标不发新请求/手势取消/reduced-motion 退化）；纯前端门，保存即生效。 */
  experimentalSmoothScrollFollow?: boolean;
  // tl1855：experimentalStartupSplash 随撤开关退役（遮罩恒显，件①）。
  // tl1741：experimentalWorkflowPanel / experimentalWorkflowTemplates 随撤开关
  // 退役——面板与模板常显（键退役，deprecated 清单承接）。
  /** 心跳任务后台化（任务 742）；默认关；开启后心跳触发不进标签栏（264 detached 语义）。 */
  experimentalHeartbeatBackground?: boolean;
  // tl2053 B1：experimentalSubagentDetail 视图字段随页移除退役（恒走增强形态）。
  /** Tab permission indicator (task 651): badge (default) | off | background — resolved server-side, legacy 504 tint bool folds in. */
  tabPermissionIndicator?: string;
  /** Task 265 lab intake: nil-means-on switches resolved server-side; boot snapshots. */
  experimentalCompactionParallel?: boolean;
  experimentalContextBudget?: boolean;
  experimentalResearchBudget?: boolean;
  experimentalQuestionSearch?: boolean;
  // tl2053 B1：experimentalSubagentTps 视图字段随页移除退役（读数恒显）。
  experimentalCompletionSummary?: boolean;
  /** tl1787 件⑤/A: tl1397/tl1419 ranges 主动局部压缩族（此前仅 config 键，
   *  无设置面读数）。两开关默认关；窗口两键 0 = 内置默认。 */
  experimentalRangesCompact?: boolean;
  experimentalModelRangesCompact?: boolean;
  modelRangesFoldWindowMinutes?: number;
  modelRangesFoldWindowMax?: number;
  /** tl1957/tl1992: ranges 组卡两控件读数——折叠阈值（0=内置默认 50K，存储
   *  值钳 [20K,100K]）与拒绝冷却轮数（0=内置默认 3，钳 [1,20]）。tl1992:
   *  rangesFoldReminderVeto 退役（模型始终有选择权）。 */
  rangesFoldThresholdTokens?: number;
  rangesVetoCooldownTurns?: number;
  /** tl1787 续作: pre-repair 分叉后台元信息拼接开关（events idle sweep 独立
   *  pass；默认关=登记面与引入前逐字节一致）。 */
  experimentalPrepairAutosplice?: boolean;
  /** tl2024: checkpoint 外部改动漂移检测开关读数（实验档默认关，读侧提示）。 */
  experimentalCheckpointDrift?: boolean;
  /** Task 262: gates the whole quick-commands surface; ships off; boot snapshot. */
  experimentalQuickCommands?: boolean;
  /** Task 342 / tl1901: WebView2 CDP debug endpoint (loopback-only random port); ships off; restart to apply. */
  experimentalCDPDebugPort?: boolean;
  /** tl2061: CDP endpoint port preference — 0 = random ephemeral loopback port (shipped default), 1-65535 = fixed loopback port; restart to apply. */
  cdpDebugPort?: number;
  /** Task 385a: lab 回答风格 gate; ships off; UI surface only. */
  experimentalOutputStyleUI?: boolean;
  /** Task 385a: persisted [agent] output_style ("" = default, no style). */
  outputStyle?: string;
  /** Task 231: managed-path pre-approval — master switch + four checkboxes; all ship off; boot snapshot. */
  experimentalPreapproveManagedPaths?: boolean;
  preapproveSkills?: boolean;
  preapproveHooks?: boolean;
  preapproveSessionStores?: boolean;
  preapproveBashEscape?: boolean;
  /** Task 192: active-tab residency policy; ships off; boot snapshot. */
  experimentalActiveTabResident?: boolean;
  /** tl2432: Task 161 cache-tuning readback. The Go view fields existed from
   * day one but were never populated on the boot path (and the only consumer
   * was a hook with zero production callers), so the persisted tuning never
   * reached the live budgets. Optional: a backend older than the fill simply
   * reports undefined and the entry falls back to the shipped defaults. */
  experimentalCacheTuning?: boolean;
  maxCachedTabs?: number;
  historyBodyBudgetMb?: number;
  markdownBudgetMb?: number;
  /** Task 575: heavy-bash write guard under optimistic_write; ships off. Task 815: lab optimistic-parallel card entry. */
  experimentalBashHeavyGuard?: boolean;
  /** tl1487 四组：OpenCode Go 用量开关随「不提供开关、始终打开」退役移除。 */
  /** Task 257: full access (yolo) — all declared write dirs pass, bash unwrapped; ships off; restart to apply. */
  experimentalFullAccess?: boolean;
  /** 任务 603: 工具优化 family (edit readBack + gate linkage + 任务 915 multi_edit 直注); restart to apply. 任务 915：*bool——键未写入时 JSON 报 null，面板默认开渲染并自动写入 true。任务 943：族拆两卡——本键收窄为 readBack 面。 */
  experimentalToolOptimizations?: boolean | null;
  /** 任务 943: multi_edit 直注独立键（原族键第二效果拆出）。*bool——键缺省回落族键 experimental_tool_optimizations（迁移兼容）。 */
  experimentalMultiEditInjection?: boolean | null;
  /** Task 789: relaxed edit evidence gate (工具优化 companion); ships off; restart to apply. Task 815: settings-page entry. */
  experimentalEditEvidenceRelaxed?: boolean;
  /** tl-1218: multi_edit 三条增强（①错误详情增强 ②证据门连坐收窄 ③跳过失败项模式；工具优化卡成员行；全部默认关，重启生效）。 */
  experimentalMultiEditErrorDetail?: boolean;
  experimentalMultiEditEvidenceNarrow?: boolean;
  experimentalMultiEditSkipFailed?: boolean;
  // tl2493：experimentalLocalServer 随入口常显退役（页面恒显，键消亡）。
  /** Task 846: change-data-home lab switch; gates the migration wizard write path. */
  experimentalHomePointer?: boolean;
  /** Trace-as-State compaction experiment (task 60); off unless the user opts in. */
  experimentalTraceAsState?: boolean;
  /** Task 801: decision-pattern extraction + solidification; off unless the user opts in. */
  experimentalDecisionPatterns?: boolean;
  /** tl1772: injection-layering companion switch (default off = legacy
   * full-content injection byte-for-byte; live-read per submission). */
  experimentalDecisionPatternsLayered?: boolean;
  /** Task 801: resolved decision-patterns file path (default global-workspace/docs). */
  decisionPatternFilePath?: string;
  /** Task 801: heartbeat consolidation threshold (0 = default 5). */
  decisionPatternThreshold?: number;
  /** Task 801: skip the approval gate before writing (default off). */
  decisionPatternAutoApprove?: boolean;
  /** tl1688: 后台任务完成时唤醒空闲会话续轮（tl553 机制；默认关，铁律 2 反循环预算绑定）。 */
  backgroundJobWakeIdleSession?: boolean;
  /** 任务 1024: composer 草稿优化（改写按钮）；默认关（铁律 2——off 时无按钮、布局零变化）。 */
  experimentalDraftRewrite?: boolean;
  // tl2595：experimentalEditResend 镜像字段随「运行中编辑重发」实验退役删除
  // （运行中编辑恒拒绝，键消亡）。
  /** tl1718: composer 工具组默认折叠；默认关（off = 折叠仍只由宽度驱动，与引入前逐字节一致）。 */
  experimentalComposerToolsFold?: boolean;
  /** Task 979: capability-group disclosure layer (tasks 953/954/955 shared switch); off unless the user opts in. */
  // tl1741x：experimentalSessionCollab 镜像字段随撤开关退役——跨会话协作
  // 常开，家族子键（hop 限/后台化/allow 门等）各自独立生效。
  /** tl1816: the task-517 master switch retired — the three task-722 sub-switch overrides below are the only surface. */
  /** 任务 722: fine-grained sub-switch overrides (null = absent; reads off after the tl1816 master retirement). */
  safetyIdleTerminate?: boolean | null;
  safetyLoopStreakNote?: boolean | null;
  safetyEventWaitRecheck?: boolean | null;
  /** 任务 895: sentinel 穿透封堵实验开关的生效值（缺省开）。 */
  sentinelPenetrationGuard?: boolean;
  /** tl1923: [sentinel].disabled_rules 集合只读回读（空/缺省 = 未禁用）。 */
  sentinelDisabledRules?: string[];
  /** merged orphan switch (task 449; folds task 244 B5 lease reclaim + B4 recovery sweep); off unless the user opts in. */
  experimentalOrphanHandling?: boolean;
  // tl1741x：experimentalRuntimeReuse 镜像字段随撤开关退役——运行时复用池
  // 无条件启用，池冷热是唯一变量。
  /** Task 308-O4: detached idle runtime release threshold in minutes (0 = never release). */
  detachedIdleReleaseMinutes?: number;
  /** tl1286: GC-strategy dial (0 config renders as the effective 100; replaces the retired go_mem_limit_mb). */
  gcPercent?: number;
  /** tl 1097: WARN/ERROR alert-log retention dial (days; 0 = default 7; -1 = forever). */
  desktopAlertLogRetentionDays?: number;
  /** tl 1097: WARN/ERROR alert-log total size ceiling in MB (0 = default 100; -1 = unlimited). */
  desktopAlertLogMaxTotalMB?: number;
  /** Fork task 160: scroll-driven "load older" trigger at the transcript top. */
  experimentalAutoLoadOlder?: boolean;
  /** Task 221: inbox drain merge tri-state (off | same_sender | all). */
  collabInboxMerge?: string;
  /** Task 153: guidance shelf manual "merge next" button. */
  collabGuidanceMerge?: boolean;

  // Task 173: the collaboration panel gates (settings -> 实验特性 -> 跨会话通信).
  sessionCollabAllowDelete?: boolean;
  sessionCollabAllowRequireReply?: boolean;
  sessionCollabAllowReadTail?: boolean;
  sessionCollabAllowCreate?: boolean;
  sessionCollabAllowSteer?: boolean;
  sessionCollabBackground?: boolean;
  sessionCollabDailySendLimit?: number;
  // Task 530: the turn-closure reply reminder dial (boot snapshot).
  sessionCollabReplyNudge?: boolean;
  // Task 309: mailbox defaults for talk_to_session.
  sessionCollabMailIdempotentDefault?: boolean;
  sessionCollabMailReceiptDefault?: boolean;
  sessionCollabDefaultDelivery?: string;
  // Task 225: cascade approval to the autopilot parent.
  experimentalCascadeApproval?: boolean;
  // Task 242: quota fallback switch + provider/model target.
  experimentalFallbackModel?: boolean;
  fallbackModel?: string;
  // 任务 707/tl2002: the cold-compaction target (retired lab switch no longer
  // ships — 常驻化, always-visible model preference).
  compactModel?: string;
  // tl2001: cold-batch thresholds (advanced run settings under the compact
  // model row). Effective values — defaults 144h / 400 KiB.
  coldBatchCompactIdleHours?: number;
  coldBatchCompactMinBytes?: number;
  // Task 318: lab internal optimizations (three switches default off).
  experimentalHighSpeedModel?: boolean;
  experimentalProactiveCompact?: boolean;
  proactiveCompactCooldownMinutes?: number;
  // tl2053 B2：experimentalComposerDraft 视图字段随页移除退役（草稿恒持久化）。
  // Task 514: task-369 selection quick-actions gate on the boot snapshot —
  // without it the preference store resets to off on every restart while the
  // settings switch (full Settings() view) still reads on.
  // tl2053 B2：experimentalSelectionActions 视图字段随页移除退役（悬浮卡恒开）。
  /** tl1817: read-aloud MiMo TTS speak gate on the boot snapshot (task 514 rule). */
  experimentalMimoTts?: boolean;
  /** tl2473: generate_image tool registration gate (boot snapshot). */
  experimentalImageGen?: boolean;
  /** tl2528: generate_speech tool registration gate (boot snapshot). */
  experimentalTts?: boolean;
  bot: BotSettingsView;
  desktopLanguage: string; // "" | "en" | "zh"; empty = auto
  desktopLayoutStyle: string; // "classic" | "workbench" (tl1450: retired creation reads as workbench)
  desktopTheme: string; // "auto" | "dark" | "light"
  desktopThemeStyle: string;
  desktopTerminalTheme: string; // "auto" follows app | "dark" | "light"
  displayMode: string; sessionExperience?: "standard" | "deep" | "concise"; reasoningDisplayMode: string; reasoningDisplayModeExplicit?: boolean;
  statusBarStyle: string; // "icon" | "text"
  statusBarItems: string[]; // ordered visible status bar item ids
  quickCommands?: QuickCommandEntry[]; // user-defined composer snippets (#18)
  // tl1741x：autopilot 偏好镜像字段随撤主键退役（desktop.autopilot 已入
  // deprecated 清单；Go 启动视图同款收场无字段）——新会话恒默认 unattended，
  // composer 模式条 autopilot 档恒显（tl1796 r2）。
  checkUpdates: boolean; // check for new versions on startup
  updateChannel: string; // compatibility field; always "stable"
  conversationWidth?: string; // "standard" | "full"; absent from older Wails payloads
  configWarnings?: string[]; configWarningsRevision?: number; // load recovery notices and async delivery barrier
  configPath?: string;
}

export type ExternalOpenerKind = "file-manager" | "editor" | "terminal";

export interface ExternalOpenerView {
  id: string;
  name: string;
  kind: ExternalOpenerKind;
  iconDataUrl?: string;
}

export interface ExternalOpenersView {
  openers: ExternalOpenerView[];
  preferred: string; workspaceOpenable?: boolean;
}

// Auto-updater payloads (desktop/updater.go). UpdateInfo drives the update banner;
// UpdateProgress streams on the "updater:progress" event during download/install.
export interface UpdateInfo {
  available: boolean;
  current: string;
  latest: string;
  notes: string;
  channel: string;
  canSelfUpdate: boolean; // macOS true only for signed/notarized builds
  manualOnly?: boolean;
  manualReason?: string;
  installMode?: "portable" | "deb" | "manual" | string;
  requiresElevation?: boolean;
  downloaded: boolean;
  downloadUrl: string; // human-facing releases page (macOS path / fallback link)
  assetSize: number; // running platform's artifact size, for the progress bar
  err?: string; // set when the check itself failed (both endpoints down)
  // tl1680: fork-channel lookup could not complete (dead endpoint, rate limit,
  // transport failure). A failed check is not a failed update — the UI shows a
  // neutral "check skipped" line instead of the error banner the issue #96
  // user could never get rid of.
  checkFailed?: boolean;
}

// tl1693: the version page's release list — the fork channel's published
// releases, newest first, with the running version's row marked. Failed
// carries a channel lookup that could not complete; the UI hides the list
// instead of erroring (same silent-degrade face as the check).
export interface ForkReleaseAsset {
  name: string;
  url: string;
  size: number;
}

export interface ForkReleaseItem {
  tag: string;
  version: string;
  notes: string;
  published: string; // RFC3339; "" when the channel did not report one
  current: boolean;
  assets: ForkReleaseAsset[];
}

export interface ForkReleaseList {
  releases: ForkReleaseItem[];
  failed: boolean;
}

export interface UpdateProgress {
  requestId: string;
  version: string;
  channel: "stable" | "preview" | string;
  phase: "downloading" | "verifying" | "downloaded" | "authorizing" | "recovering" | "installing" | "relaunching" | "done" | "error";
  received: number;
  total: number;
  err?: string;
}

// Task Monitor panel types (internal/taskmonitor).

export type TaskState =
  | "queued"
  | "running"
  | "waiting"
  | "succeeded"
  | "failed"
  | "cancelled"
  | "stale"
  | string; // forward-compat

export type RuntimeState = "unknown" | "alive" | "exited" | string;

export interface TaskSnapshot {
  schema_version: number;
  task_id: string;
  job_id?: string; // jobs.Manager-local runtime identifier
  session_id: string;
  state: TaskState;
  runtime_state?: RuntimeState; // absent in snapshots written before this field existed
  version: number;
  created_at: string; // ISO 8601
  updated_at: string; // ISO 8601
  error_code?: string;
  error_summary?: string;
}

export type { TaskActionRequest, TaskCatalogItem, TaskCatalogStatus, TaskEventPage, TaskEventPageRequest, TaskPage, TaskPageRequest } from "./taskCatalogTypes";

export interface ControlResult {
  schema_version: number;
  command: string;
  task_id: string;
  session_id?: string;
  state?: TaskState;
  runtime_state?: RuntimeState;
  version?: number;
  accepted: boolean;
  idempotent: boolean;
  error?: { code: string; message: string };
}

export interface TaskEvent {
  sequence: number;
  timestamp: string; // ISO 8601
  event_type: string;
  task_id: string;
  session_id: string;
  state: TaskState;
  runtime_state?: RuntimeState;
  error_code?: string;
  error_summary?: string;
}
