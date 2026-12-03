// Task 495: in-memory subagent directory for the right-dock "子代理" tab.
//
// The session transcript already carries every subagent card (live progress
// preview on newly dispatched tools, name+status on cards hydrated from
// history — the in-memory progress preview itself is never persisted). This
// module projects those tool items into the zcode-style two-section shape the
// dock panel renders: a running section and an ended section, newest first.
// Pure and synchronous on purpose: the data source is the transcript the
// window already holds, so no backend paging endpoint is needed — the
// 20-per-page rule (task 495 ④) applies to what the panel reveals, not to
// what has to be fetched.

import { parseSubagentOutcomeText } from "./subagentOutcome";
import { lookupSubagentLiveProgress, resolveSubagentTps, type SubagentLiveProgressMap } from "./subagentLiveStream";
import type { ForegroundSubagentView, JobView, SubagentArtifactView } from "./types";
import { isTerminalSubagentPhase, type Item, type SubagentPhase, type ToolStatus } from "./useController";

export type SubagentDirectoryItem = Extract<Item, { kind: "tool" }>;

// Superset of the transcript's subagent card names: the progress-card tools
// (useController's private SUBAGENT_PROGRESS_TOOLS) plus the agent-shaped
// tools ToolCard presents with subagent chrome (ToolCard's SUBAGENT_TOOLS).
const SUBAGENT_DIRECTORY_TOOLS: readonly string[] = [
  "task", "read_only_task", "parallel_tasks", "fleet",
  "run_skill", "explore", "research", "review", "security_review",
];

export function isSubagentToolName(name: string | undefined): boolean {
  return !!name && SUBAGENT_DIRECTORY_TOOLS.includes(name);
}

// tl1664: the bare dispatch tool names — profile names that carry ZERO
// identity for the row title (every child of that tool would read the same).
// "explore"/"research"/"review" are named profiles and stay informative; the
// bare ones fall through to the row-level unnamed fallback instead of
// rendering a column of identical "task" titles.
const BARE_SUBAGENT_TOOL_NAMES: readonly string[] = ["task", "read_only_task", "parallel_tasks", "fleet"];

export function isBareSubagentToolName(name: string | undefined): boolean {
  return !!name && BARE_SUBAGENT_TOOL_NAMES.includes(name);
}

/** tl1664: the dispatch label a row should carry, or "" when nothing
 *  informative exists (the panel then renders the unnamed fallback).
 *  `description` is the dispatch line; `name`/`kind` are profile-ish labels
 *  that only help when they are not bare tool names. */
export function subagentRowLabel(description: string | undefined, ...names: (string | undefined)[]): string {
  const desc = (description ?? "").trim();
  if (desc) return desc;
  for (const candidate of names) {
    const value = (candidate ?? "").trim();
    if (value && !isBareSubagentToolName(value)) return value;
  }
  return "";
}

/** Task 495 ④: the ended list starts at 20 rows; "show more" reveals +20. */
export const SUBAGENT_DIRECTORY_PAGE_SIZE = 20;

/** tl1435: how often the mounted panel re-pulls the persisted directory while
 *  nothing else triggers it. The transcript-count trigger cannot see a
 *  workflow-dispatched child (no session transcript card → no ended-count
 *  move), so this interval is what makes its running row appear — and its
 *  move to the ended section happen — live.
 *  tl1677 缺陷②: 5s → 2s，对齐 dock 详情转录的 live 轮询节奏
 *  （SUBAGENT_DOCK_LIVE_POLL_MS）——计数/状态转换的滞后从「最多 5s」压到
 *  「最多 2s」。选型仍为轮询而非事件推送：ListSubagentsByParent 返回全量投
 *  影，re-pull 即增量（tl1537/tl1434 同一论证），零新接口零新事件契约；事件
 *  推送需要 desktop→前端的新 Wails 通道，面大收益同。 */
export const SUBAGENTS_PERSISTED_POLL_MS = 2000;

/** tl1447（缺陷①）：运行行静默警示阈值——超过该时长无任何可观测活动（进度
 *  管道零事件）即视为「疑似失活」，行内出心跳警示徽章（异常先发声）。默认
 *  5 分钟，与 tl1447 验收口径（建议 5-10 分钟静默）取下限；panel/测试可经
 *  now 注入与 props 覆盖，不设后端开关（纯展示判定面，前端单一真相）。 */
export const SUBAGENT_SILENCE_ALERT_MS = 5 * 60 * 1000;

/** 子代理运行行的静默时长（ms）。无活跃面（lastActivityAt 缺省）返回 0——
 *  「不知道它静默多久」不等于「静默」，绝不虚报。 */
export function subagentSilenceMs(entry: Pick<SubagentDirectoryEntry, "lastActivityAt">, now: number): number {
  if (!entry.lastActivityAt) return 0;
  return Math.max(0, now - entry.lastActivityAt);
}

/** 是否越静默警示阈值（仅运行行应调用；终态行调用方自行排除）。 */
export function isSubagentEntrySilent(entry: Pick<SubagentDirectoryEntry, "lastActivityAt">, now: number): boolean {
  return subagentSilenceMs(entry, now) >= SUBAGENT_SILENCE_ALERT_MS;
}

export type SubagentDirectoryEntry = {
  item: SubagentDirectoryItem;
  running: boolean;
  phase?: SubagentPhase;
  status: ToolStatus;
  /** 任务440: the child's persisted transcript ref, when one is known —
   *  running entries latch it from the progress preview stream, ended entries
   *  from the result's subagent outcome. The dock live view reads the
   *  transcript through it; undefined (ephemeral run, ref never seen) keeps
   *  the entry preview-only. */
  ref?: string;
  /** tl1361: the transcript call id under which the child's live tool events
   *  are re-parented (nested_sink.go: Tool.ParentID = <dispatch call id>).
   *  The detail view's running tool stream looks the events up by it.
   *  Undefined means "the item id is the lookup key" — the transcript
   *  projection's case, where item.id IS the dispatch call id — and for a
   *  registry row whose source carries no call id (bash jobs) the lookup
   *  finds nothing and the detail stays preview-only. tl1387 二轮: task/fleet
   *  job rows stamp it too (JobView.parentToolCallId), so a background child
   *  whose transcript card is missing still gets the live work-process
   *  stream. */
  callId?: string;
  /** tl1447: 子代理最后一次可观测活动的时刻（unix ms，desktop 前台登记表
   *  维护——lifecycle 活相打起点，进度事件逐次刷新）。运行行静默时长 =
   *  now - lastActivityAt，越 SUBAGENT_SILENCE_ALERT_MS 即心跳警示徽章。
   *  transcript 卡经 mergeRegistryRunningSubagents 与登记孪行碰撞时继承
   *  该值；缺省（job 行/transcript 卡无孪行）= 无活跃面，不参与静默判定。 */
  lastActivityAt?: number;
  /** tl1928 live3: live streaming throughput (tok/s) from wire
   *  SubagentProgress or background JobView.tps; omitted when zero/terminal. */
  tps?: number;
  /** tl1950: execution round count when multiple rounds share one persisted
   *  ref (either multiple transcript invocations or sidecar meta.round > 1).
   *  Omitted for single-round entries. */
  rounds?: number;
};

export type SubagentDirectory = {
  running: SubagentDirectoryEntry[];
  ended: SubagentDirectoryEntry[];
};

/** Terminal phase wins over a stale running status (useController reconciles
 *  the two, but the directory must not depend on event ordering). */
function entryRunning(item: SubagentDirectoryItem): boolean {
  if (item.subagentProgress && isTerminalSubagentPhase(item.subagentProgress.phase)) return false;
  return item.status === "running";
}

const byStartedDesc = (a: SubagentDirectoryEntry, b: SubagentDirectoryEntry): number =>
  (b.item.startedAt ?? 0) - (a.item.startedAt ?? 0);

// 任务495 剩余项: a hydrated (post-restart) card carries no live ref fields —
// but the persisted tool RESULT text still holds the "Subagent reference:"
// header (lib/subagentOutcome), so the ref is recoverable client-side. This
// keeps hydrated entries dedupe-able against the persisted directory and lets
// the 507 plan-A detail read their transcript through the 440 bridge.
function entryRef(item: SubagentDirectoryItem): string | undefined {
  return item.subagentProgress?.ref || item.subagentOutcome?.[0] || parseSubagentOutcomeText(item.output)?.[0] || undefined;
}

// tl1361: the child's own live tool-call stream. The backend re-parents a
// running sub-agent's real tool events under the dispatching task call's id
// (internal/agent/nested_sink.go: Tool.ParentID = <task call id>, call ids
// namespaced as "<parent id>/<child id>"), so the transcript the window
// already holds carries the child's work process — the dock detail can render
// it without any backend change. Pure projection in transcript order; the
// running entry's own card never matches (its parentId points at the parent
// turn's assistant item, not at itself).
export function subagentChildTools(items: readonly Item[] | undefined, callId: string): SubagentDirectoryItem[] {
  if (!callId) return [];
  const out: SubagentDirectoryItem[] = [];
  for (const item of items ?? []) {
    if (item.kind !== "tool" || item.parentId !== callId) continue;
    out.push(item);
  }
  return out;
}

export function buildSubagentDirectory(items: readonly Item[] | undefined): SubagentDirectory {
  const running: SubagentDirectoryEntry[] = [];
  const ended: SubagentDirectoryEntry[] = [];
  // tl1950: group ref-bearing transcript cards by ref so continuing/waking the
  // same sub-agent never leaves duplicate rows across running and ended.
  const byRef = new Map<string, SubagentDirectoryEntry[]>();
  for (const item of items ?? []) {
    if (item.kind !== "tool") continue;
    if (!item.subagentProgress && !isSubagentToolName(item.name)) continue;
    const isRunning = entryRunning(item);
    const phase = item.subagentProgress?.phase;
    const ref = entryRef(item);
    const entry: SubagentDirectoryEntry = {
      item,
      running: isRunning,
      // tl1677 缺陷④: 状态单一生真源——已结束行的 phase 只保留终态值。残
      // 留的运行中相位（tool_result 只翻转 status、progress 流没发终态事件的
      // 收尾窗口）不再把图标和文案拉回「运行中」口径。
      phase: isRunning || isTerminalSubagentPhase(phase) ? phase : undefined,
      status: item.status,
      ref,
      ...(isRunning && item.subagentProgress?.tokensPerSec && item.subagentProgress.tokensPerSec > 0
        ? { tps: item.subagentProgress.tokensPerSec }
        : {}),
    };
    if (!ref) {
      (entry.running ? running : ended).push(entry);
      continue;
    }
    const group = byRef.get(ref);
    if (group) {
      group.push(entry);
    } else {
      byRef.set(ref, [entry]);
    }
  }
  for (const group of byRef.values()) {
    const rounds = group.length;
    const runningInGroup = group.filter((entry) => entry.running);
    const pool = runningInGroup.length > 0 ? runningInGroup : group;
    // Prefer the newest entry in the winning state (highest startedAt, tie-break
    // by later transcript order).
    let winner = pool[pool.length - 1]!;
    for (const candidate of pool) {
      if ((candidate.item.startedAt ?? 0) > (winner.item.startedAt ?? 0)) {
        winner = candidate;
      }
    }
    const merged: SubagentDirectoryEntry = rounds > 1 ? { ...winner, rounds } : winner;
    (merged.running ? running : ended).push(merged);
  }
  running.sort(byStartedDesc);
  ended.sort(byStartedDesc);
  return { running, ended };
}

// 任务495 剩余项: a persisted-only ended entry. The synthesized tool item is a
// view-model — it never enters the transcript — carrying exactly the fields
// the dock rows/detail already read (subject → title, summary → outcome,
// startedAt/durationMs from the sidecar timestamps). The "persisted:" id
// prefix namespaces it away from real card ids.
// tl1433: the prefix is a named constant — sidecarOnlyRunningEntries keys on
// it, so the projection and the predicate must share one source of truth.
const PERSISTED_ENTRY_ID_PREFIX = "persisted:";

function persistedDirectoryEntry(view: SubagentArtifactView): SubagentDirectoryEntry {
  const status: ToolStatus = view.status === "failed" ? "error" : view.status === "interrupted" ? "stopped" : "done";
  // tl1664: description-first; bare tool names ("task") no longer stand in as
  // the label — an unlabelled record falls through to the row-level unnamed
  // fallback instead of a column of identical titles.
  const label = subagentRowLabel(view.description, view.name, view.kind);
  const item: SubagentDirectoryItem = {
    kind: "tool",
    id: `${PERSISTED_ENTRY_ID_PREFIX}${view.ref}`,
    name: label || "task",
    args: "",
    readOnly: true,
    status,
    startedAt: view.createdAt || undefined,
    durationMs: view.updatedAt && view.createdAt ? Math.max(0, view.updatedAt - view.createdAt) : undefined,
    subject: label || undefined,
    summary: view.outcome || undefined,
  };
  return {
    item,
    running: false,
    status,
    ref: view.ref,
    ...(view.round && view.round > 1 ? { rounds: view.round } : {}),
  };
}

/**
 * 任务495 剩余项 (已结束列表在右栏的可见性): fold the persisted sidecar
 * directory (desktop ListSubagentsByParent — survives restart, compaction and
 * archived outputs) into the transcript-projected ended section. Transcript
 * entries win: they carry the richer in-memory state, so a view whose ref is
 * already represented is dropped; a view with no transcript entry (compacted
 * card, archived output) is appended as a persisted-only row. Still-running
 * records never enter the ended list — the running section owns live state.
 * tl1950: any ref actively running in `directory.running` (unless it is a
 * persisted-only row whose sidecar view has now flipped terminal) is excluded
 * from `ended` so a woken ref never dual-ghosts across both sections.
 * Pure: returns a new directory, input untouched.
 */
export function mergeEndedSubagentRecords(directory: SubagentDirectory, views: readonly SubagentArtifactView[] | undefined): SubagentDirectory {
  const viewByRef = new Map<string, SubagentArtifactView>();
  for (const view of views ?? []) {
    if (view.ref) viewByRef.set(view.ref, view);
  }
  const activeRunningRefs = new Set<string>();
  for (const entry of directory.running) {
    if (!entry.ref) continue;
    // Allow single-source running→ended transition tests (tl1435) where a
    // persisted-only running row is paired with a newer terminal view feed.
    const view = viewByRef.get(entry.ref);
    if (entry.item.id.startsWith(PERSISTED_ENTRY_ID_PREFIX) && view && view.status !== "running") {
      continue;
    }
    activeRunningRefs.add(entry.ref);
  }
  let endedChanged = false;
  const filteredEnded: SubagentDirectoryEntry[] = [];
  for (const entry of directory.ended) {
    if (entry.ref && activeRunningRefs.has(entry.ref)) {
      endedChanged = true;
      continue;
    }
    const viewRound = entry.ref ? viewByRef.get(entry.ref)?.round : undefined;
    if (viewRound && viewRound > (entry.rounds ?? 1)) {
      endedChanged = true;
      filteredEnded.push({ ...entry, rounds: viewRound });
      continue;
    }
    filteredEnded.push(entry);
  }
  const knownRefs = new Set(filteredEnded.map((entry) => entry.ref).filter(Boolean) as string[]);
  const persisted = (views ?? [])
    .filter((view) => view.status !== "running" && !knownRefs.has(view.ref) && !activeRunningRefs.has(view.ref))
    .map(persistedDirectoryEntry);
  if (persisted.length === 0 && !endedChanged) return directory;
  const ended = [...filteredEnded, ...persisted].sort(byStartedDesc);
  return { running: directory.running, ended };
}

// tl1435: a persisted-only RUNNING entry. Same view-model convention as
// persistedDirectoryEntry (never enters the transcript; the "persisted:" id
// prefix keeps the row's React key stable when the same ref later flips to a
// terminal status and moves to the ended section), but projected as a running
// row: the sidecar meta now lands on disk at dispatch (agent.PrepareFresh
// saveMeta, PrepareContinue precedent), so the persisted directory carries
// live state too — and it is the ONLY source that sees a child whose dispatch
// never produces a session-transcript card (workflow node execution:
// internal/workflow runner.go calls TaskTool.Execute outside any turn, so
// neither the transcript projection nor the turn-scoped foreground registry
// ever sees it while running).
function persistedRunningDirectoryEntry(view: SubagentArtifactView): SubagentDirectoryEntry {
  // tl1664: same label discipline as the ended twin, plus the dispatch call
  // id — the transcript card's item.id IS view.parentToolCallId, so the
  // running merge can dedupe the twin even while the card has not latched a
  // progress ref yet (the ghost-row window).
  const label = subagentRowLabel(view.description, view.name, view.kind);
  const item: SubagentDirectoryItem = {
    kind: "tool",
    id: `${PERSISTED_ENTRY_ID_PREFIX}${view.ref}`,
    name: label || "task",
    args: "",
    readOnly: true,
    status: "running",
    startedAt: view.createdAt || undefined,
    subject: label || undefined,
  };
  return {
    item,
    running: true,
    status: "running",
    ref: view.ref,
    ...(view.parentToolCallId ? { callId: view.parentToolCallId } : {}),
    ...(view.round && view.round > 1 ? { rounds: view.round } : {}),
  };
}

/** tl1435 (运行中区收工作流子代理) + tl1950 (跨栏按 ref 归并): fold RUNNING
 *  persisted sidecar views into the running section and filter any matching
 *  running ref out of the ended section so waking an ended sub-agent never
 *  leaves a stale twin in `ended`. Transcript entries win on ref collisions;
 *  round counts propagate from sidecar `view.round` or prior ended entries.
 *  Pure: returns the input directory when there is nothing to change. */
export function mergePersistedRunningSubagents(directory: SubagentDirectory, views: readonly SubagentArtifactView[] | undefined): SubagentDirectory {
  const runningViews = (views ?? []).filter((view) => view.status === "running" && view.ref);
  if (runningViews.length === 0) return directory;
  const viewByRef = new Map<string, SubagentArtifactView>();
  for (const view of runningViews) {
    viewByRef.set(view.ref, view);
  }
  const endedByRef = new Map<string, SubagentDirectoryEntry>();
  for (const entry of directory.ended) {
    if (entry.ref) endedByRef.set(entry.ref, entry);
  }
  const known = new Set<string>();
  let enriched = false;
  const nextRunning = directory.running.map((entry) => {
    if (entry.ref) known.add(entry.ref);
    known.add(entry.item.id);
    const view = entry.ref ? viewByRef.get(entry.ref) : undefined;
    const nextRounds = view?.round && view.round > (entry.rounds ?? 1) ? view.round : entry.rounds;
    if (nextRounds !== entry.rounds) {
      enriched = true;
      return { ...entry, rounds: nextRounds };
    }
    return entry;
  });
  const extra = runningViews
    // tl1664: a view whose dispatch call id is already represented (the
    // transcript card's item.id) is the same child — dedupe it even though
    // the card has not latched a progress ref yet.
    .filter((view) => !known.has(view.ref) && !(view.parentToolCallId && known.has(view.parentToolCallId)))
    .map((view) => {
      const projected = persistedRunningDirectoryEntry(view);
      const prevEnded = endedByRef.get(view.ref);
      const computedRounds = Math.max(
        projected.rounds ?? 1,
        prevEnded ? (view.round && view.round > 1 ? view.round : (prevEnded.rounds ?? 1) + 1) : 1,
      );
      return computedRounds > 1 ? { ...projected, rounds: computedRounds } : projected;
    });
  const activeRefs = new Set<string>(viewByRef.keys());
  for (const entry of nextRunning) {
    if (entry.ref) activeRefs.add(entry.ref);
  }
  const filteredEnded = directory.ended.filter((entry) => !(entry.ref && activeRefs.has(entry.ref)));
  const endedChanged = filteredEnded.length !== directory.ended.length;
  if (extra.length === 0 && !enriched && !endedChanged) return directory;
  return {
    running: extra.length > 0 ? [...extra, ...nextRunning] : nextRunning,
    ended: endedChanged ? filteredEnded : directory.ended,
  };
}

/** 任务495 剩余项 (用法引导): the dock tab label surfaces the ended count so
 *  ended content is visible at the entry before the tab is opened. */
export function subagentsTabLabel(base: string, endedCount: number): string {
  return endedCount > 0 ? `${base} · ${endedCount}` : base;
}

// tl1387: a second, backend-owned running source for the dock panel (the
// zcode form: the directory's running list must never depend on one data
// path). The transcript projection above is the rich source (progress
// preview, nested tool stream, terminate) — but it only knows about a child
// while the session transcript holds its dispatch card, and that card is a
// live-reducer artifact: a gap repair stall, a tail-first hydration window or
// a speculative-rollback can leave the panel blind while the child is
// demonstrably running (the capsule's job/foreground registries see it —
// tl1387 第一层/第二层两层都断在「列表只读转录」这一单源上). The registries
// the capsule already merges (mergeCapsuleWork: controller jobs + the
// process-local foreground registry from emitSubagentLifecycle telemetry)
// are the same breadth the 557/440 contract gives the capsule — projected
// here as preview-only running rows.

/** RegistryRunningSource is what App already holds for the ACTIVE tab: the
 *  controller's background sub-agent jobs plus the foreground registry rows
 *  bound to the same tab. bash jobs are not sub-agents and never enter. */
export interface RegistryRunningSource {
  jobs?: readonly JobView[];
  foreground?: readonly ForegroundSubagentView[];
}

// tl1433: named so the job-twin guard (sidecarOnlyRunningEntries) keys on the
// same string the projection below writes.
const REGISTRY_JOB_ID_PREFIX = "registry:job:";

/** One registry-projected running entry. `ref` is stamped only for
 *  foreground rows (the child's real transcript ref — the same string
 *  CancelSubagentForTab and ReadSubagentSession take); background job rows
 *  carry the job id as the item id only, so they render without a terminate
 *  button or a transcript read instead of aiming those bridges at a job id
 *  that is not a ref. tl1361: a foreground row whose lifecycle telemetry
 *  carried the dispatch call id (ForegroundSubagentView.parentToolCallId,
 *  task 667) stamps it as `callId`, so the detail view's running tool stream
 *  can look the child's re-parented tool events up in the transcript even
 *  while the card itself is missing (the stall this registry row exists
 *  for). tl1387 二轮: task/fleet job rows stamp the same dispatch call id
 *  (JobView.parentToolCallId, jobs.View.ParentToolCallID) — the backend now
 *  carries it, so a background child whose card is missing gets the live
 *  work-process stream too; bash jobs never do. */
export function registryRunningEntries(source: RegistryRunningSource | undefined, tabId: string): SubagentDirectoryEntry[] {
  const out: SubagentDirectoryEntry[] = [];
  if (!source) return out;
  const seen = new Set<string>();
  const push = (id: string, label: string, startedAt: number | undefined, ref: string | undefined, callId?: string, lastActivityAt?: number, tps?: number) => {
    if (!id || seen.has(id)) return;
    seen.add(id);
    // tl1664: a bare tool name ("task") is not a label — leave the item
    // unnamed so the row renders the unnamed fallback instead of a column
    // of identical titles.
    const named = subagentRowLabel(label);
    const item: SubagentDirectoryItem = {
      kind: "tool",
      id,
      name: named || "task",
      args: "",
      readOnly: true,
      status: "running",
      startedAt: startedAt || undefined,
      subject: named || undefined,
    };
    out.push({
      item,
      running: true,
      status: "running",
      ...(ref ? { ref } : {}),
      ...(callId ? { callId } : {}),
      // tl1447: 活跃面只来自前台登记行（Go lastActivity 权威）；job 行无此面，
      // 不参与静默判定（后台任务自有一族看门狗链）。
      ...(lastActivityAt ? { lastActivityAt } : {}),
      ...(tps && tps > 0 ? { tps } : {}),
    });
  };
  for (const job of source.jobs ?? []) {
    if (!job || job.kind === "bash") continue;
    push(`${REGISTRY_JOB_ID_PREFIX}${job.id}`, job.label, job.startedAt, job.subagentRef || undefined, job.parentToolCallId || undefined, undefined, job.tps);
  }
  for (const entry of source.foreground ?? []) {
    if (!entry) continue;
    // Only the active tab's rows belong in this session's directory; foreign
    // tabs carry their origin in the capsule instead (task 557 contract).
    if (tabId && entry.tabId && entry.tabId !== tabId) continue;
    // tl1664: the raw ref is no longer a label fallback — an unlabelled
    // child renders the unnamed fallback (named row when a description or a
    // named profile exists).
    push(`registry:fg:${entry.ref}`, entry.description || entry.name || "", entry.startedAt, entry.ref, entry.parentToolCallId || undefined, entry.lastActivityAt);
  }
  return out;
}

/** tl1387: fold registry-projected running rows into the transcript
 *  projection. Transcript entries win on ref collisions (they carry the
 *  richer live state); a registry row whose ref (or id, for ref-less job
 *  rows) is not represented is appended. tl1361: a registry row's `callId`
 *  (the dispatch call id) also dedupes against a transcript card's item id —
 *  a card that lost its progress-preview ref (hydration window) still means
 *  "this child is represented", so the registry twin must not double the
 *  row. tl1447: 碰撞时存活卡继承登记孪行的 lastActivityAt（登记表是活跃面
 *  唯一权威——转录卡自身无时间戳，静默判定因此覆盖有卡子代理）。纯函数：
 *  无新增行且无活跃面可继承时原样返回输入。 */
export function mergeRegistryRunningSubagents(directory: SubagentDirectory, registry: readonly SubagentDirectoryEntry[] | undefined): SubagentDirectory {
  if (!registry || registry.length === 0) return directory;
  const twinByKey = new Map<string, SubagentDirectoryEntry>();
  for (const entry of registry) {
    if (entry.ref) twinByKey.set(entry.ref, entry);
    if (entry.callId) twinByKey.set(entry.callId, entry);
    twinByKey.set(entry.item.id, entry);
  }
  let enriched = false;
  const running = directory.running.map((entry) => {
    const twin = (entry.ref && twinByKey.get(entry.ref))
      || (entry.callId && twinByKey.get(entry.callId))
      || twinByKey.get(entry.item.id);
    const nextLastActivity = twin?.lastActivityAt && twin.lastActivityAt !== entry.lastActivityAt
      ? twin.lastActivityAt
      : entry.lastActivityAt;
    const nextTps = entry.item.subagentProgress?.tokensPerSec
      ?? entry.tps
      ?? twin?.tps;
    if (nextLastActivity !== entry.lastActivityAt || nextTps !== entry.tps) {
      enriched = true;
      return {
        ...entry,
        ...(nextLastActivity !== undefined ? { lastActivityAt: nextLastActivity } : {}),
        ...(nextTps !== undefined ? { tps: nextTps } : {}),
      };
    }
    return entry;
  });
  const known = new Set<string>();
  for (const entry of running) {
    if (entry.ref) known.add(entry.ref);
    // tl1664: the callId is a merge key too — a sidecar row folded in by
    // mergePersistedRunningSubagents carries the dispatch call id, and the
    // job/foreground twin of the same child must not double it (the job row
    // carries no ref, so the ref check never matched it).
    if (entry.callId) known.add(entry.callId);
    known.add(entry.item.id);
  }
  const endedByRef = new Map<string, SubagentDirectoryEntry>();
  for (const entry of directory.ended) {
    if (entry.ref) endedByRef.set(entry.ref, entry);
  }
  const extra = registry
    .filter((entry) => {
      if (entry.ref && known.has(entry.ref)) return false;
      if (entry.callId && known.has(entry.callId)) return false;
      return !known.has(entry.item.id);
    })
    .map((entry) => {
      const prevEnded = entry.ref ? endedByRef.get(entry.ref) : undefined;
      if (!prevEnded) return entry;
      const rounds = Math.max(entry.rounds ?? 1, (prevEnded.rounds ?? 1) + 1);
      return rounds > 1 ? { ...entry, rounds } : entry;
    });
  const nextRunning = extra.length > 0 ? [...extra, ...running] : running;
  const activeRefs = new Set<string>();
  for (const entry of nextRunning) {
    if (entry.ref) activeRefs.add(entry.ref);
  }
  const filteredEnded = directory.ended.filter((entry) => !(entry.ref && activeRefs.has(entry.ref)));
  const endedChanged = filteredEnded.length !== directory.ended.length;
  if (extra.length === 0 && !enriched && !endedChanged) return directory;
  return { running: nextRunning, ended: endedChanged ? filteredEnded : directory.ended };
}

// tl1433 四缺口③：「仅 sidecar 可见」的运行中条目——工作流派发的子代理就是
// 这一类（tl1435：不进会话转录、不进轮次登记表，只有 sidecar running meta）。
// 判定 = 由 sidecar 投影（persisted: 前缀）+ 不是会话自己派发的孪生：
//   - 前台登记表里有同 ref 的（转录卡片缺窗的前台子代理）不算；
//   - 后台 job 行不带 ref，按「同一次派发同时落 job 与 sidecar meta」认孪生：
//     有运行中的非 bash job 起点与该条目派发时刻相差在窗口内，就当它是那个
//     job 的子代理（宁可平铺，不错挂到工作流下）。

/** job 与其 sidecar meta 同次派发落地的时刻差上限（jobs.Manager 起 job →
 *  goroutine 内 PrepareFresh 落 meta，实测毫秒级；取 3s 容余，误差方向只会
 *  让工作流子代理留在顶层，不会错挂）。 */
export const JOB_TWIN_WINDOW_MS = 3000;

/** 派发时刻是否贴着某个运行中后台 job 的起点（= 该 job 的孪生记录）。 */
export function hasJobTwin(createdAt: number | undefined, jobStarts: readonly number[]): boolean {
  if (!createdAt) return false;
  return jobStarts.some((start) => Boolean(start) && Math.abs(start - createdAt) <= JOB_TWIN_WINDOW_MS);
}

export function sidecarOnlyRunningEntries(
  running: readonly SubagentDirectoryEntry[],
  registry: readonly SubagentDirectoryEntry[] | undefined,
): SubagentDirectoryEntry[] {
  const registryRefs = new Set<string>();
  const jobStarts: number[] = [];
  for (const entry of registry ?? []) {
    if (entry.ref) registryRefs.add(entry.ref);
    if (entry.item.id.startsWith(REGISTRY_JOB_ID_PREFIX) && entry.item.startedAt) jobStarts.push(entry.item.startedAt);
  }
  return running.filter((entry) =>
    entry.running
    && entry.item.id.startsWith(PERSISTED_ENTRY_ID_PREFIX)
    && !(entry.ref && registryRefs.has(entry.ref))
    && !hasJobTwin(entry.item.startedAt, jobStarts));
}

/**
 * tl1928 live3: enriches running directory entries (including persisted
 * `ListSubagentsByParent` sidecar rows and registry rows that lack a live
 * transcript card) with the real-time wire `SubagentProgress` and live TPS
 * from the active controller's in-memory progress map. Pure: returns the input
 * array unchanged when no entry changes.
 */
export function enrichRunningSubagentsWithLiveProgress(
  running: readonly SubagentDirectoryEntry[],
  liveProgressByKey: SubagentLiveProgressMap | undefined,
): SubagentDirectoryEntry[] {
  if (!liveProgressByKey || running.length === 0) return running as SubagentDirectoryEntry[];
  let changed = false;
  const next = running.map((entry) => {
    const progress = lookupSubagentLiveProgress(
      liveProgressByKey,
      { ref: entry.ref, callId: entry.callId, itemId: entry.item.id },
      entry.item.subagentProgress,
    );
    if (!progress) return entry;
    const isTerminal = isTerminalSubagentPhase(progress.phase);
    const nextRunning = entry.running && !isTerminal;
    const nextPhase = nextRunning || isTerminal ? progress.phase : entry.phase;
    const nextRef = entry.ref ?? progress.ref;
    const nextTps = resolveSubagentTps(progress, entry.tps, nextRunning);
    if (
      progress === entry.item.subagentProgress
      && nextRunning === entry.running
      && nextPhase === entry.phase
      && nextRef === entry.ref
      && nextTps === entry.tps
    ) {
      return entry;
    }
    changed = true;
    return {
      ...entry,
      item: progress === entry.item.subagentProgress ? entry.item : { ...entry.item, subagentProgress: progress },
      running: nextRunning,
      phase: nextPhase,
      ref: nextRef,
      tps: nextTps,
    };
  });
  return changed ? next : (running as SubagentDirectoryEntry[]);
}
