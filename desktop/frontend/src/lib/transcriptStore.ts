// transcriptStore is the per-session record store behind the transcript view
// (Phase C of the session-switch/history refactor). It replaces the old
// "convert a whole HistoryPage on every call" flow with windowed paging over
// HistorySliceForTab:
//
//   - Records keyed by stable backend entryId, kept sorted by (order, entryId)
//     and merged a page at a time (replace / prepend / append) — no full
//     re-sort on each op; pages are contiguous suffixes/prefixes.
//   - Item projection derives Item ids from entryIds, so ids stay stable
//     across page merges (the old h<startTurn>-<seq> scheme renumbered every
//     item on prepend). Cross-page tool call/result pairs merge exactly like
//     the single-shot historyMessagesToItems conversion: a result row that
//     paged in before its call converts standalone first and is folded into
//     the call's tool item (same item id: the toolCallId) when the call's
//     page arrives.
//   - Weighted LRU: at most maxResidentSessions sessions keep records
//     resident; history body bytes and the parsed-markdown cache each have a
//     byte budget. Sessions whose tab is active, running, or mid-turn are
//     pinned out of eviction. Eviction only releases memory — records are
//     re-fetchable from the backend via HistorySliceForTab.
//   - Generation binding: every in-flight slice/content request carries the
//     session generation it started under. Switching away, evicting, or
//     starting a newer load bumps the generation; late responses are
//     discarded (Wails calls are not abortable).
//   - Lazy content: entries carrying refs[] keep preview text inline;
//     requestFullContent fetches and assembles HistoryContentForTab chunks on
//     demand (and automatically for refs in the newest page). A stale chunk
//     marks the ref stale and keeps the preview.
//
// Rendering consumes the store through TranscriptProjection (items + paging
// state); useController dispatches projections into per-tab reducer state.
import { asArray } from "./array";
import { historicalResultNotice } from "./completionResultState";
import { app } from "./bridge";
import { noteHistoryPage, registerTranscriptCacheDiagnostics } from "./sessionDiagnostics";
import { noteEviction, noteResidentBudgetOver } from "./sessionMonitor";
import { TranscriptMarkdownCache, type ParsedMarkdownValue } from "./transcriptMarkdownCache";
export type { ParsedMarkdownValue } from "./transcriptMarkdownCache";
import { historySearchAndAnswer } from "./searchTranscript";
import { fileDiffFromWire, summarizeFileDiff } from "./tools";
import {
  historyToolError,
  isReadOnlyTool,
  type Item,
} from "./useController";
import { historyNoticeItems } from "./controllerNotices";
import {
  currentResourceBudgetSnapshot,
  type ResourceBudgetSnapshotVersioned,
} from "./resourceBudgets";
import type {
  HistoryContentChunk,
  HistoryContentRef,
  HistoryEntry,
  HistoryMessage,
  HistorySlice,
  HistorySliceRequest,
  MemoryCitation,
} from "./types";

export interface TranscriptBackend {
  HistorySliceForTab(tabID: string, req: HistorySliceRequest): Promise<HistorySlice>;
  HistoryContentForTab(tabID: string, ref: HistoryContentRef, chunkIndex: number): Promise<HistoryContentChunk>;
}

/** Grace window after a tab stops being active before its sessions become eviction candidates. */
const DEFAULT_EVICT_COOLDOWN_MS = 5 * 60_000;

/**
 * Task 190-M1 (hydrate veto context): a tab that left the active slot within
 * this window is exempt from eviction entirely. Task 196 traced "switch back
 * to a large session, full reload" to the byte budget breaching on that
 * session alone: once its cooldown lapsed, the budget loop evicted it no
 * matter how recently it was active. The exemption keeps a recently-active
 * large session resident across a switch-away/switch-back. It is deliberately
 * hard — budgets may run over while it holds — because the window itself
 * closes the loop: every tab ages out and then evicts as usual. Default 30
 * minutes.
 */
const DEFAULT_RECENT_ACTIVE_EXEMPT_MS = 30 * 60_000;

export interface TranscriptStoreOptions {
  /** Resident sessions with records (unpinned). Default 3. */
  maxResidentSessions?: number;
  /** Total inline history body bytes across resident sessions. Default 64MiB. */
  historyBodyBudgetBytes?: number;
  /** Parsed-markdown cache budget. Default 32MiB. */
  markdownBudgetBytes?: number;
  /**
   * Grace window (ms) after a tab stops being the active tab before its
   * sessions may be evicted. Guards the "switch to a busy tab, switch back,
   * scroll up" flow: without it the freshly left session is the first FIFO
   * victim and its scroll anchor is lost mid-browse. Default 5 minutes.
   */
  evictCooldownMs?: number;
  /**
   * Task 190-M1: a tab that left the active slot within this window is exempt
   * from both eviction loops (count and byte budget). The exemption is hard —
   * budgets may run over while it holds — because the window itself closes
   * the loop: every tab ages out and then evicts as usual. Default 30 minutes.
   */
  recentActiveExemptMs?: number;
  /**
   * Task 192: active-tab residency policy (experimental_active_tab_resident).
   * Off (default) keeps today's semantics byte-for-byte. On exempts at most
   * ACTIVE_RESIDENT_EXEMPT_LIMIT pinned/running tabs (oldest released first)
   * and lets the switch-away release retain the active/running tab's state —
   * the 1.34 second-switch feel.
   */
  activeTabResident?: boolean;
}

export interface TranscriptProjection {
  items: Item[];
  startTurn: number;
  endTurn: number;
  totalTurns: number;
  hasOlder: boolean;
  revision: number;
  revisionKnown: boolean;
  digest: string;
}

export interface LoadOlderResult extends TranscriptProjection {
  /** "prepend": page older items; "reload": cursor went stale, full latest replace;
   *  "exhausted": the store itself says nothing older exists (task 255). */
  kind: "prepend" | "reload" | "exhausted";
  /** Items contributed by the older page (kind === "prepend"). */
  prependItems: Item[];
  /** Existing item ids superseded by cross-page tool merges (kind === "prepend"). */
  removeIds: string[];
}

export interface TranscriptContentChange {
  tabId: string;
  /** Re-converted items keyed by their stable item id. */
  patches: Record<string, Item>;
}

interface TranscriptRecord {
  entryId: string;
  turn: number;
  order: number;
  message: HistoryMessage;
  refs: HistoryContentRef[];
  /** field -> full content once fetched; also applied into message. */
  resolved?: Record<string, string>;
  /** field -> true when the backend reported the ref stale; preview is kept. */
  staleRefs?: Record<string, true>;
  bytes: number;
  /**
   * tl2313 状态②：本条目落页时刻的字节量（截断预览形态）。bytes 会随 ref 全文
   * 折入而变化（applyResolvedField 改写 message 后重算），不能作跨读身份比对；
   * cutBytes 冻结落页形态，供「仅尾部追加」证明的重叠锚逐字节核对。
   */
  cutBytes: number;
}

interface RecordConversion {
  items: Item[];
  /** Result records this record's tool calls consumed (entryIds). */
  claims: string[];
  /** ID-based calls converted without a result (toolCallIds). */
  unresolvedIds: string[];
  /** Positional (id-less) call indexes still unmatched. */
  pendingPositional: number[];
  /** callIndex -> result record entryId for matched calls (re-conversion input). */
  matches: Map<number, string>;
}

interface SessionTranscript {
  key: string;
  tabId: string;
  sessionPath: string;
  records: TranscriptRecord[];
  byId: Map<string, TranscriptRecord>;
  /** toolCallId -> result record entryId (first record wins, like resultByID). */
  toolResultOwners: Map<string, string>;
  /** entryId -> projected items of that record ([] when consumed). */
  contributions: Map<string, Item[]>;
  /** Result record entryIds folded into a call's tool item. */
  consumed: Set<string>;
  /** result entryId -> claimer (assistant) entryId. */
  consumedBy: Map<string, string>;
  /** toolCallId -> assistant record entryId whose call still lacks a result. */
  unresolvedCalls: Map<string, string>;
  /** assistant entryId -> unmatched positional call indexes. */
  pendingPositional: Map<string, number[]>;
  /** assistant entryId -> callIndex -> result entryId (for re-conversion). */
  matchTables: Map<string, Map<number, string>>;
  itemsCache: Item[] | null;
  nextCursor: string;
  hasOlder: boolean;
  totalTurns: number;
  startTurn: number;
  endTurn: number;
  revision: number;
  revisionKnown: boolean;
  digest: string;
  /** Rewrite epoch the resident records were cut under (任务 523): equality
   *  across pages proves the persisted prefix is unchanged, so a revision bump
   *  is append-only tail growth and an older-page cursor stays valid. */
  epoch: number;
  generation: number;
  bodyBytes: number;
  olderInFlight: boolean;
  pendingContent: Map<string, { generation: number; promise: Promise<string | undefined> }>;
}

// All three ceilings were raised together (8/64MiB/128MiB -> 24/192MiB/256MiB) after a
// long session reported several seconds on every tab switch. Each one costs something
// different to miss, and all three were being missed: with eight resident sessions, a
// long session evicted its neighbour, and switching back re-fetched and re-parsed.
//
// The markdown cache is the one that must be generous. It holds parse results, and a
// parse costs CPU: when the budget is exceeded the LRU evicts entries the view is
// about to ask for again, and the transcript re-parses on every switch. It is also the
// more expensive of the two per entry - text*2 + selectionText*2 + the HAST walk
// (48 bytes per node) runs several times the source text.
//
// The body budget is cheaper to miss - dropped history is re-fetched from a paged
// store rather than recomputed, so running out of it costs I/O, not CPU - but that I/O
// is exactly the "takes a few seconds to load" the switch is judged on, and it is the
// ceiling a single large session hits on its own. Each budget is a global ceiling
// shared by all resident sessions, not a per-session allowance.
//
// Task 137: the numeric ceilings live in resourceBudgets so preview/DOM/diagnostics
// read the same source. Values are unchanged.
// Task 161: effective accessors honor user overrides (Settings → 缓存大小调整).
// tl2311: instances no longer freeze these at module init (that raced the
// preferences sync and left instance/config/diagnostics reading three
// different numbers). Construction reads the live snapshot exit, and runtime
// pushes flow through applyBudgetSnapshot() with out-of-order rejection.

function sessionKeyFor(tabId: string, sessionPath: string): string {
  return `${tabId}\n${sessionPath}`;
}

/**
 * tl2313 状态②「仅尾部追加」证明的尾窗试读预算：最后未闭合回合重取 + 1 个
 * 重叠锚回合。证明成立时这次轻读替代整页重取（读字节下降的对证口径）；证明
 * 不成立即弃用试读结果、走正常页读取（省 0 可接受）。turns 计可见用户回合，
 * 后端 normalize 只对 <=0 设默认下限，2 原样生效。
 */
const TAIL_APPEND_PROBE_TURNS = 2;

function sliceRevisionKnown(slice: Pick<HistorySlice, "revision" | "revisionKnown">): boolean {
  // Compatibility with the first HistorySlice contract: positive revisions
  // were already canonical, but revisionKnown was not exposed yet.
  return slice.revisionKnown ?? (slice.revision ?? 0) > 0;
}

function compareRecords(a: Pick<TranscriptRecord, "order" | "entryId">, b: Pick<TranscriptRecord, "order" | "entryId">): number {
  if (a.order !== b.order) return a.order - b.order;
  return a.entryId < b.entryId ? -1 : a.entryId > b.entryId ? 1 : 0;
}

import { recordBytes } from "./transcriptRecordBytes";

function entryToRecord(entry: HistoryEntry): TranscriptRecord {
  const bytes = recordBytes(entry.message);
  return {
    entryId: entry.entryId,
    turn: entry.turn,
    order: entry.order,
    message: entry.message,
    refs: asArray<HistoryContentRef>(entry.refs),
    bytes,
    cutBytes: bytes,
  };
}

// itemIdForToolCall mirrors the single-shot conversion: id-addressed tool
// items take the toolCallId whether they come from the call or from a
// standalone result row, so a late-merging pair keeps one stable item id.
function itemIdForToolCall(tcId: string, fallback: string): string {
  return tcId || fallback;
}

// Convert one record into its items. Mirrors historyMessagesToItems per role,
// with tool results resolved through the session-wide view instead of a
// page-local map. priorMatches/priorClaims carry a re-conversion's earlier
// positional assignments so they reproduce exactly.
function convertRecord(
  rec: TranscriptRecord,
  view: { records: TranscriptRecord[]; indexOf: Map<string, number>; toolResultOwners: Map<string, string> },
  consumed: Set<string>,
  priorMatches?: Map<number, string>,
): RecordConversion {
  const items: Item[] = [];
  const claims: string[] = [];
  const unresolvedIds: string[] = [];
  const pendingPositional: number[] = [];
  const matches = new Map<number, string>(priorMatches);
  const m = rec.message;
  const id = `he:${rec.entryId}`;

  if (m.role === "system") return { items, claims, unresolvedIds, pendingPositional, matches };
  if (m.role === "phase") {
    if (m.content.trim() !== "") items.push({ kind: "phase", id, text: m.content });
    return { items, claims, unresolvedIds, pendingPositional, matches };
  }
  if (m.role === "notice") {
    if (m.completionReceipt || m.completionSummary) {
      const result = historicalResultNotice(m, id);
      if (result) items.push(result);
      return { items, claims, unresolvedIds, pendingPositional, matches };
    }
    return { items: historyNoticeItems(m, id), claims, unresolvedIds, pendingPositional, matches };
  }
  if (m.role === "compaction") {
    items.push({
      kind: "compaction",
      id,
      pending: Boolean(m.pending),
      trigger: m.trigger ?? "",
      messages: m.messages ?? 0,
      summary: m.summary ?? "",
      archive: m.archive ?? "",
      done: m.done ?? 0,
      total: m.total ?? 0,
      // tl2146: 水合墙钟锚透传（可选字段，缺省 undefined=旧载荷降级不显示；
      // wire HistoryMessage.createdAt 本就存在，只读不改）。
      createdAt: m.createdAt,
    });
    return { items, claims, unresolvedIds, pendingPositional, matches };
  }
  if (m.role === "user") {
    if (m.content.trim() !== "") {
      // tl2256: durable message identity passthrough（与 historyMessagesToItems
      // 同一语义——水合行携带三通道同一 id，准入闸按身份裁决）。
      items.push({ kind: "user", id, text: m.content, submitText: m.submitText, createdAt: m.createdAt, checkpointTurn: m.checkpointTurn, historyTurn: rec.turn > 0 ? rec.turn : undefined, messageId: m.messageId });
    }
    return { items, claims, unresolvedIds, pendingPositional, matches };
  }

  if (m.role === "assistant") {
    const memoryCitations = asArray<MemoryCitation>(m.memoryCitations);
    items.push(...historySearchAndAnswer(id, {
      content: m.content,
      reasoning: m.reasoning,
      workDurationMs: m.workDurationMs,
      createdAt: m.createdAt,
      memoryCitations: memoryCitations.length > 0 ? memoryCitations : undefined,
      serverSearch: m.serverSearch,
    }));
    const toolCalls = m.toolCalls ?? [];
    // Positional scan cursor: id-less calls consume the following unconsumed
    // id-less tool rows in order, stopping at the first non-tool record —
    // the same run positionalToolResults walks in the single-shot pass.
    let scan = (view.indexOf.get(rec.entryId) ?? -1) + 1;
    for (let callIndex = 0; callIndex < toolCalls.length; callIndex += 1) {
      const tc = toolCalls[callIndex];
      let result: HistoryMessage | undefined;
      let resultEntryId: string | undefined;
      const prior = matches.get(callIndex);
      if (prior) {
        resultEntryId = prior;
        result = view.records[view.indexOf.get(prior) ?? -1]?.message;
      } else if (tc.id) {
        const owner = view.toolResultOwners.get(tc.id);
        if (owner) {
          resultEntryId = owner;
          result = view.records[view.indexOf.get(owner) ?? -1]?.message;
        } else {
          unresolvedIds.push(tc.id);
        }
      } else {
        while (scan < view.records.length) {
          const candidate = view.records[scan];
          if (candidate.message.role !== "tool") break;
          scan += 1;
          if (candidate.message.toolCallId || consumed.has(candidate.entryId)) continue;
          resultEntryId = candidate.entryId;
          result = candidate.message;
          break;
        }
        if (!resultEntryId) pendingPositional.push(callIndex);
      }
      if (resultEntryId) {
        matches.set(callIndex, resultEntryId);
        claims.push(resultEntryId);
        consumed.add(resultEntryId);
      }
      const archived = Boolean(tc.argumentsArchived || result?.toolResultArchived);
      const output = result?.toolResultArchived ? undefined : result?.content ?? "";
      const error = result?.toolResultError || (output ? historyToolError(output) : undefined);
      const fileDiff = fileDiffFromWire(tc);
      items.push({
        kind: "tool",
        id: itemIdForToolCall(tc.id, `he:${rec.entryId}:tc${callIndex}`),
        name: tc.name,
        args: tc.arguments ?? "",
        readOnly: typeof tc.resolvedReadOnly === "boolean" ? tc.resolvedReadOnly : isReadOnlyTool(tc.name),
        resolvedName: tc.resolvedName,
        capabilityId: tc.capabilityId,
        status: result ? (error ? "error" : "done") : "stopped",
        output,
        error,
        dataArchived: archived || undefined,
        subject: tc.subject,
        summary: summarizeFileDiff(fileDiff) || tc.summary,
        fileDiff,
        isShell: tc.name === "bash" || (tc.id || "").startsWith("shell-"),
        execution: result?.execution,
      });
    }
    return { items, claims, unresolvedIds, pendingPositional, matches };
  }

  if (m.role === "tool") {
    if (consumed.has(rec.entryId)) return { items, claims, unresolvedIds, pendingPositional, matches };
    const output = m.toolResultArchived ? undefined : m.content;
    const error = m.toolResultError || (output ? historyToolError(output) : undefined);
    items.push({
      kind: "tool",
      id: itemIdForToolCall(m.toolCallId ?? "", id),
      name: m.toolName || "tool",
      args: "",
      readOnly: isReadOnlyTool(m.toolName || "tool"),
      status: error ? "error" : "done",
      output,
      error,
      dataArchived: m.toolResultArchived || undefined,
      isShell: (m.toolName || "") === "bash" || (m.toolCallId || "").startsWith("shell-"),
      execution: m.execution,
    });
    return { items, claims, unresolvedIds, pendingPositional, matches };
  }

  return { items, claims, unresolvedIds, pendingPositional, matches };
}

function applyResolvedField(rec: TranscriptRecord, ref: HistoryContentRef, data: string): boolean {
  const m = rec.message;
  switch (ref.field) {
    case "content": rec.message = { ...m, content: data }; return true;
    case "reasoning": rec.message = { ...m, reasoning: data }; return true;
    case "submitText": rec.message = { ...m, submitText: data }; return true;
    case "detail": rec.message = { ...m, detail: data }; return true;
    case "code": rec.message = { ...m, code: data }; return true;
    case "summary": rec.message = { ...m, summary: data }; return true;
    case "archive": rec.message = { ...m, archive: data }; return true;
    case "toolResultError": rec.message = { ...m, toolResultError: data }; return true;
    case "toolArguments":
    case "toolSubject":
    case "toolSummary":
    case "toolDiff": {
      const toolCalls = (m.toolCalls ?? []).map((tc) => {
        if (tc.id !== ref.toolCallId) return tc;
        if (ref.field === "toolArguments") return { ...tc, arguments: data };
        if (ref.field === "toolSubject") return { ...tc, subject: data };
        if (ref.field === "toolSummary") return { ...tc, summary: data };
        return { ...tc, diff: data };
      });
      rec.message = { ...m, toolCalls };
      return true;
    }
    default:
      return false;
  }
}

export class TranscriptStore {
  private readonly backend: TranscriptBackend;
  private maxResidentSessions: number;
  private historyBodyBudgetBytes: number;
  /**
   * tl2311: version of the budget snapshot this instance last applied. Seeded
   * from the live snapshot at construction; applyBudgetSnapshot() only accepts
   * strictly newer versions, so a stale (out-of-order) push can never overwrite
   * a newer budget.
   */
  private appliedBudgetVersion: number;
  /** Insertion-ordered (oldest first); touch re-inserts at the end. */
  private readonly sessions = new Map<string, SessionTranscript>();
  private readonly tabPins = new Map<string, { live: boolean; active: boolean }>();
  private readonly listeners = new Map<string, Set<(change: TranscriptContentChange) => void>>();
  private readonly markdown: TranscriptMarkdownCache;
  private historyEvictions = 0;
  /**
   * tl2313 三态验证计数器（实例内存诊断，同 historyEvictions 模式，非持久化）：
   * - historyStaleExits：loadLatest 连续两次 stale 的报告退出次数（矩阵第三态
   *   失效条件——不发布过期结果不忙循环）；
   * - historyIncrementalMerges / historyIncrementalFallbacks：尾部追加证明成立
   *   的增量复用命中 / 证明不足回退正常页读取（读量对证的分母分子）。
   */
  private historyStaleExits = 0;
  private historyIncrementalMerges = 0;
  private historyIncrementalFallbacks = 0;
  private readonly evictCooldownMs: number;
  private readonly recentActiveExemptMs: number;
  private readonly lastActiveAt = new Map<string, number>();
  /**
   * Task 192: how many tabs may hold the residency exemption while the
   * experimental policy is on — the hard stop that keeps "never evict the
   * running tab" from turning into unbounded growth. Oldest exempt tabs are
   * released first; the policy off keeps the unbounded status quo.
   */
  private static readonly ResidentExemptLimit = 2;
  /** Task 192: experimental_active_tab_resident, applied via setResidentPolicy. */
  private residentPolicy = false;

  constructor(backend: TranscriptBackend, options: TranscriptStoreOptions = {}) {
    this.backend = backend;
    // tl2311: the applied budget snapshot is the single truth source. Options
    // (test seams / embedders) still win per-field at construction, but a
    // runtime snapshot push always supersedes them.
    const defaults = currentResourceBudgetSnapshot();
    this.appliedBudgetVersion = defaults.version;
    this.maxResidentSessions = Math.max(1, options.maxResidentSessions ?? defaults.maxResidentSessions);
    this.historyBodyBudgetBytes = Math.max(0, options.historyBodyBudgetBytes ?? defaults.historyBodyBudgetBytes);
    this.markdown = new TranscriptMarkdownCache(Math.max(0, options.markdownBudgetBytes ?? defaults.markdownBudgetBytes));
    this.evictCooldownMs = Math.max(0, options.evictCooldownMs ?? DEFAULT_EVICT_COOLDOWN_MS);
    this.recentActiveExemptMs = Math.max(0, options.recentActiveExemptMs ?? DEFAULT_RECENT_ACTIVE_EXEMPT_MS);
    this.residentPolicy = Boolean(options.activeTabResident);
  }

  /** tl2311: version of the last applied budget snapshot (diagnostics/prefetch admission). */
  get budgetVersion(): number {
    return this.appliedBudgetVersion;
  }

  /**
   * tl2311: apply a versioned budget snapshot in place — ceilings update, the
   * markdown cache and the body pool shrink their releasable parts (pinned
   * selections, the active tab, cooldown/recent-active exemptions all
   * survive), no store rebuild, no selection loss. Rejects versions older
   * than or equal to the applied one, so an out-of-order push is a no-op.
   * Returns whether the snapshot was applied.
   */
  applyBudgetSnapshot(snapshot: ResourceBudgetSnapshotVersioned): boolean {
    const version = Number(snapshot?.version ?? 0);
    if (!Number.isFinite(version) || version <= this.appliedBudgetVersion) return false;
    this.appliedBudgetVersion = version;
    this.maxResidentSessions = Math.max(1, Math.floor(snapshot.maxResidentSessions));
    this.historyBodyBudgetBytes = Math.max(0, Math.floor(snapshot.historyBodyBudgetBytes));
    this.markdown.setBudgetBytes(Math.floor(snapshot.markdownBudgetBytes));
    this.enforceBudgets();
    return true;
  }

  /** Task 192: flip the residency policy at runtime (settings hydrate, no restart). */
  setResidentPolicy(on: boolean): void {
    this.residentPolicy = on;
  }

  /** Task 192: expose the policy so the switch-away release can retain state. */
  get activeTabResident(): boolean {
    return this.residentPolicy;
  }

  /**
   * Task 192: should the switch-away release keep this tab's whole live state
   * (subscriptions, projector, store)? On with an active/live pin: yes — the
   * tab comes back with zero reload. Off: the caller releases exactly as today.
   */
  shouldRetainOnSwitch(tabId: string): boolean {
    if (!this.residentPolicy) return false;
    const pins = this.tabPins.get(tabId);
    return Boolean(pins?.live || pins?.active);
  }

  // ── session identity / LRU ────────────────────────────────────────────────

  private newSession(key: string, tabId: string, sessionPath: string): SessionTranscript {
    return {
      key,
      tabId,
      sessionPath,
      records: [],
      byId: new Map(),
      toolResultOwners: new Map(),
      contributions: new Map(),
      consumed: new Set(),
      consumedBy: new Map(),
      unresolvedCalls: new Map(),
      pendingPositional: new Map(),
      matchTables: new Map(),
      itemsCache: null,
      nextCursor: "",
      hasOlder: false,
      totalTurns: 0,
      startTurn: 0,
      endTurn: 0,
      revision: 0,
      revisionKnown: false,
      digest: "",
      epoch: 0,
      generation: 0,
      bodyBytes: 0,
      olderInFlight: false,
      pendingContent: new Map(),
    };
  }

  private touch(session: SessionTranscript): void {
    this.sessions.delete(session.key);
    this.sessions.set(session.key, session);
  }

  private isPinned(session: SessionTranscript): boolean {
    const pins = this.tabPins.get(session.tabId);
    const pinned = Boolean(pins?.live || pins?.active);
    if (!pinned || !this.residentPolicy) return pinned;
    // Task 192 (policy on): the exemption is real but bounded. Keep the two
    // most recently active pinned/running tabs — anything older loses the pin
    // and returns to the normal eviction pools, so "never evict what is
    // running" can never grow past ACTIVE_RESIDENT_EXEMPT_LIMIT (acceptance:
    // exceeding the cap releases the oldest exemption). Off returns the line
    // above: today's unbounded pin semantics, byte-for-byte.
    const pinnedTabs: { tabId: string; at: number }[] = [];
    for (const [tabId, p] of this.tabPins) {
      if (!p.live && !p.active) continue;
      // Recency order: the current active tab is by definition the newest
      // (lastActiveAt only stamps tabs that LEFT the slot), departed tabs
      // carry their leave stamp, and a never-active live tab is the oldest.
      const at = p.active ? Number.MAX_SAFE_INTEGER : (this.lastActiveAt.get(tabId) ?? 0);
      pinnedTabs.push({ tabId, at });
    }
    if (pinnedTabs.length <= TranscriptStore.ResidentExemptLimit) return true;
    pinnedTabs.sort((a, b) => b.at - a.at); // newest first
    const kept = new Set(
      pinnedTabs.slice(0, TranscriptStore.ResidentExemptLimit).map((entry) => entry.tabId),
    );
    return kept.has(session.tabId);
  }

  /** Pin/unpin a tab with live or in-flight turn state out of the LRU. */
  setPinned(tabId: string, pinned: boolean): void {
    const pins = this.tabPins.get(tabId) ?? { live: false, active: false };
    if (pins.live === pinned) return;
    this.tabPins.set(tabId, { ...pins, live: pinned });
  }

  /**
   * The visible tab changed: pin the new active tab out of eviction and drop
   * the previous tab's active pin. Generations are NOT bumped here — a
   * background tab's in-flight load still completes into its own state (and
   * the store); generations move on session switch (fresh loadLatest), evict,
   * and unload only.
   */
  noteActiveTab(tabId: string | undefined, previousTabId?: string): void {
    if (previousTabId && previousTabId !== tabId) {
      const pins = this.tabPins.get(previousTabId) ?? { live: false, active: false };
      if (pins.active) {
        this.tabPins.set(previousTabId, { ...pins, active: false });
        // Start the eviction cooldown for the freshly deactivated tab: its
        // scroll anchor is still live in the composer/transcript and the user
        // may switch right back (see evictable()'s cooldown filter).
        this.lastActiveAt.set(previousTabId, Date.now());
      }
    }
    if (tabId) {
      const pins = this.tabPins.get(tabId) ?? { live: false, active: false };
      if (!pins.active) this.tabPins.set(tabId, { ...pins, active: true });
    }
  }

  /** Drop all sessions of a tab (pruned surface, closed tab). */
  evictTab(tabId: string): void {
    for (const [key, session] of Array.from(this.sessions.entries())) {
      if (session.tabId === tabId) this.sessions.delete(key);
    }
    this.tabPins.delete(tabId);
    this.lastActiveAt.delete(tabId);
  }

  private evictSession(
    session: SessionTranscript,
    reason: "lru" | "budget",
    pressure?: { residentSessions: number; totalBodyBytes: number },
  ): void {
    session.generation += 1; // in-flight responses discard against a missing/stale session
    this.sessions.delete(session.key);
    this.historyEvictions += 1;
    // Task 123: evictions were counted but never named, so desktop.log could not
    // say which tab lost its transcript or why. Record it for the monitor board.
    // Task 196: also record the pressure that triggered it, so "why is the cache
    // cold" is answerable from the log instead of only from the veto it causes.
    noteEviction({
      tabId: session.tabId,
      sessionPath: session.sessionPath,
      reason,
      records: session.records.length,
      bodyBytes: session.bodyBytes,
      residentSessions: pressure?.residentSessions,
      totalBodyBytes: pressure?.totalBodyBytes,
    });
  }

  /** True when the tab left the active slot inside the recent-active window. */
  private recentlyActive(tabId: string, now: number): boolean {
    if (this.recentActiveExemptMs <= 0) return false;
    const at = this.lastActiveAt.get(tabId);
    return at !== undefined && now - at < this.recentActiveExemptMs;
  }

  private enforceBudgets(): void {
    const now = Date.now();
    const evictable = (): SessionTranscript[] =>
      Array.from(this.sessions.values()).filter(
        (s) =>
          s.records.length > 0 &&
          !this.isPinned(s) &&
          // Eviction cooldown: a tab that just stopped being active keeps its
          // scroll anchor live for a grace window — the user may switch right
          // back and scroll (see noteActiveTab's lastActiveAt stamp).
          now - (this.lastActiveAt.get(s.tabId) ?? 0) >= this.evictCooldownMs &&
          // Task 190-M1: a tab that left the active slot inside the
          // recentActiveExemptMs window is exempt outright. Task 196 traced
          // "switch back to a large session, full reload" to the byte budget
          // breaching on that session alone: once its cooldown lapsed the
          // budget loop evicted it no matter how recently it was active. The
          // exemption is deliberately hard — budgets may run over while it
          // holds — because the window itself closes the loop: every tab
          // ages out of it, and then evicts as usual, oldest first.
          !this.recentlyActive(s.tabId, now),
      );
    let candidates = evictable();
    // Task 123 phase 2: weighted LRU. Keep pure recency order as the primary
    // key, but among the oldest half prefer the smallest body so an expensive
    // large transcript stays resident a bit longer when a cheap victim exists.
    let resident = candidates.length;
    while (resident > this.maxResidentSessions && candidates.length > 0) {
      const searchWindow = Math.max(1, Math.ceil(candidates.length / 2));
      let victimIdx = 0;
      for (let i = 1; i < searchWindow; i += 1) {
        if (candidates[i].bodyBytes < candidates[victimIdx].bodyBytes) victimIdx = i;
      }
      const victim = candidates.splice(victimIdx, 1)[0];
      if (!victim) break;
      this.evictSession(victim, "lru", {
        residentSessions: this.sessions.size,
        totalBodyBytes: this.totalBodyBytes(),
      });
      resident -= 1;
    }
    let total = 0;
    for (const session of this.sessions.values()) total += session.bodyBytes;
    candidates = evictable();
    while (total > this.historyBodyBudgetBytes && candidates.length > 0) {
      const victim = candidates.shift();
      if (!victim) break;
      total -= victim.bodyBytes;
      this.evictSession(victim, "budget", {
        residentSessions: this.sessions.size,
        totalBodyBytes: total + victim.bodyBytes,
      });
    }
    // Task 192 (190 collaboration): with the residency policy on, the exempt
    // set may hold the store above the global byte budget on purpose. Name the
    // overrun once per breach instead of letting it grow silently — the
    // exemptions are counted in the total, they are just not evictable.
    if (this.residentPolicy && total > this.historyBodyBudgetBytes) {
      noteResidentBudgetOver(total, this.historyBodyBudgetBytes);
    }
  }

  // ── projection ────────────────────────────────────────────────────────────

  private rebuildProjection(session: SessionTranscript): Item[] {
    const items: Item[] = [];
    for (const rec of session.records) {
      const contribution = session.contributions.get(rec.entryId);
      if (contribution) items.push(...contribution);
    }
    session.itemsCache = items;
    return items;
  }

  private projectionOf(session: SessionTranscript): TranscriptProjection {
    return {
      items: session.itemsCache ?? this.rebuildProjection(session),
      startTurn: session.startTurn,
      endTurn: session.endTurn,
      totalTurns: session.totalTurns,
      hasOlder: session.hasOlder,
      revision: session.revision,
      revisionKnown: session.revisionKnown,
      digest: session.digest,
    };
  }

  /** Synchronous projection for an LRU-resident session; undefined on a miss. */
  peek(tabId: string, sessionPath: string): TranscriptProjection | undefined {
    const session = this.sessions.get(sessionKeyFor(tabId, sessionPath));
    if (!session || session.records.length === 0) return undefined;
    this.touch(session);
    return this.projectionOf(session);
  }

  /** Test/diagnostic introspection. */
  isResident(tabId: string, sessionPath: string): boolean {
    const session = this.sessions.get(sessionKeyFor(tabId, sessionPath));
    return Boolean(session && session.records.length > 0);
  }

  /**
   * Per-session cache snapshot for the monitor board (task 123): what this tab
   * holds right now, so "the switch is slow" can be read as "this tab is
   * resident with N records" or "this tab was evicted and must re-fetch".
   */
  sessionStats(tabId: string, sessionPath: string) {
    const session = this.sessions.get(sessionKeyFor(tabId, sessionPath));
    if (!session || session.records.length === 0) return undefined;
    return {
      resident: true,
      records: session.records.length,
      bodyBytes: session.bodyBytes,
      items: session.itemsCache?.length ?? 0,
      startTurn: session.startTurn,
      endTurn: session.endTurn,
      totalTurns: session.totalTurns,
      generation: session.generation,
      pinned: this.isPinned(session),
      recentlyActive: this.recentlyActive(session.tabId, Date.now()),
    };
  }

  /** Every resident session of one tab (a tab can hold more than one path). */
  sessionsForTab(tabId: string) {
    const out = [];
    for (const session of this.sessions.values()) {
      if (session.tabId !== tabId || session.records.length === 0) continue;
      out.push({
        sessionPath: session.sessionPath,
        records: session.records.length,
        bodyBytes: session.bodyBytes,
        items: session.itemsCache?.length ?? 0,
        totalTurns: session.totalTurns,
        pinned: this.isPinned(session),
        recentlyActive: this.recentlyActive(session.tabId, Date.now()),
      });
    }
    return out;
  }

  residentSessionCount(): number {
    let count = 0;
    for (const session of this.sessions.values()) if (session.records.length > 0) count += 1;
    return count;
  }

  totalBodyBytes(): number {
    let total = 0;
    for (const session of this.sessions.values()) total += session.bodyBytes;
    return total;
  }

  /** Cache-weight snapshot for diagnostics (sessionDiagnostics/crash context). */
  stats() {
    return {
      residentSessions: this.residentSessionCount(),
      maxResidentSessions: this.maxResidentSessions,
      bodyBytes: this.totalBodyBytes(),
      bodyBudgetBytes: this.historyBodyBudgetBytes,
      markdownBytes: this.markdown.bytes,
      markdownBudgetBytes: this.markdown.budgetBytes,
      historyEvictions: this.historyEvictions,
      markdownEvictions: this.markdown.evictions,
      historyStaleExits: this.historyStaleExits,
      historyIncrementalMerges: this.historyIncrementalMerges,
      historyIncrementalFallbacks: this.historyIncrementalFallbacks,
      budgetVersion: this.appliedBudgetVersion,
    };
  }

  // fetchSlice times one backend page request and records the content-free
  // page stats (entries, inline bytes, duration, stale, read-path source).
  private async fetchSlice(tabId: string, req: HistorySliceRequest): Promise<HistorySlice> {
    const startedAt = typeof performance !== "undefined" ? performance.now() : Date.now();
    const slice = await this.backend.HistorySliceForTab(tabId, req);
    const endedAt = typeof performance !== "undefined" ? performance.now() : Date.now();
    if (slice.error?.trim()) throw new Error(slice.error.trim());
    const entries = asArray<HistoryEntry>(slice.entries);
    let inlineBytes = 0;
    for (const entry of entries) inlineBytes += recordBytes(entry.message);
    noteHistoryPage({
      entries: entries.length,
      inlineBytes,
      durationMs: Math.max(0, endedAt - startedAt),
      stale: Boolean(slice.stale),
      source: slice.source ?? "",
    });
    return slice;
  }

  generationOf(tabId: string, sessionPath: string): number | undefined {
    return this.sessions.get(sessionKeyFor(tabId, sessionPath))?.generation;
  }

  // ── record merge ops ──────────────────────────────────────────────────────

  private viewOf(records: TranscriptRecord[]): {
    records: TranscriptRecord[];
    indexOf: Map<string, number>;
    toolResultOwners: Map<string, string>;
  } {
    const indexOf = new Map<string, number>();
    const toolResultOwners = new Map<string, string>();
    records.forEach((rec, index) => {
      indexOf.set(rec.entryId, index);
      const toolCallId = rec.message.role === "tool" ? rec.message.toolCallId : undefined;
      if (toolCallId && !toolResultOwners.has(toolCallId)) toolResultOwners.set(toolCallId, rec.entryId);
    });
    return { records, indexOf, toolResultOwners };
  }

  private trackConversion(session: SessionTranscript, rec: TranscriptRecord, conversion: RecordConversion): void {
    session.contributions.set(rec.entryId, conversion.items);
    session.matchTables.set(rec.entryId, conversion.matches);
    for (const claimed of conversion.claims) session.consumedBy.set(claimed, rec.entryId);
    for (const toolCallId of conversion.unresolvedIds) session.unresolvedCalls.set(toolCallId, rec.entryId);
    if (conversion.pendingPositional.length > 0) session.pendingPositional.set(rec.entryId, conversion.pendingPositional);
    else session.pendingPositional.delete(rec.entryId);
  }

  private replaceRecords(session: SessionTranscript, entries: HistoryEntry[]): void {
    const records = entries.map(entryToRecord);
    const view = this.viewOf(records);
    const consumed = new Set<string>();
    session.records = records;
    session.byId = new Map(records.map((rec) => [rec.entryId, rec]));
    session.toolResultOwners = view.toolResultOwners;
    session.contributions = new Map();
    session.consumed = consumed;
    session.consumedBy = new Map();
    session.unresolvedCalls = new Map();
    session.pendingPositional = new Map();
    session.matchTables = new Map();
    session.bodyBytes = 0;
    for (const rec of records) {
      session.bodyBytes += rec.bytes;
      const conversion = convertRecord(rec, view, consumed);
      this.trackConversion(session, rec, conversion);
    }
    session.itemsCache = null;
    this.rebuildProjection(session);
  }

  /**
   * Prepend an older page. Returns the page's contributed items plus the ids
   * of existing standalone tool items now folded into a call from this page.
   */
  private prependRecords(session: SessionTranscript, entries: HistoryEntry[]): { items: Item[]; removeIds: string[] } {
    const fresh: TranscriptRecord[] = [];
    for (const entry of entries) {
      if (session.byId.has(entry.entryId)) continue; // contract guard: never duplicate
      fresh.push(entryToRecord(entry));
    }
    if (fresh.length === 0) return { items: [], removeIds: [] };
    const combined = [...fresh, ...session.records];
    if (session.records.length > 0 && compareRecords(fresh[fresh.length - 1], session.records[0]) > 0) {
      // Backend contract violation (pages must be contiguous prefixes): fall
      // back to one full sort rather than corrupting the order.
      combined.sort(compareRecords);
    }
    const view = this.viewOf(combined);
    const consumed = new Set(session.consumed);
    const removeIds: string[] = [];
    const prependItems: Item[] = [];
    for (const rec of fresh) {
      const before = new Set(consumed);
      const conversion = convertRecord(rec, view, consumed);
      for (const claimed of conversion.claims) {
        if (before.has(claimed)) continue;
        const existing = session.contributions.get(claimed);
        if (existing && existing.length > 0) {
          // An existing standalone tool row is now folded into this call.
          for (const item of existing) removeIds.push(item.id);
          session.contributions.set(claimed, []);
        }
      }
      this.trackConversion(session, rec, conversion);
      prependItems.push(...conversion.items);
      session.bodyBytes += rec.bytes;
    }
    session.records = combined;
    session.byId = new Map(combined.map((rec) => [rec.entryId, rec]));
    session.toolResultOwners = view.toolResultOwners;
    session.consumed = consumed;
    const removeSet = new Set(removeIds);
    const base = session.itemsCache ?? this.rebuildProjection(session);
    session.itemsCache = removeSet.size > 0 ? [...prependItems, ...base.filter((item) => !removeSet.has(item.id))] : [...prependItems, ...base];
    return { items: prependItems, removeIds };
  }

  /**
   * Append newer entries (live tail / fresh suffix). Results arriving for
   * calls that paged in unresolved fold into the call's tool item. Returns the
   * appended records' contributed items. Rendering/virtual-list phases can use
   * this to stream new rows into a resident session without a full reload.
   */
  appendEntries(tabId: string, sessionPath: string, entries: HistoryEntry[]): Item[] {
    const session = this.sessions.get(sessionKeyFor(tabId, sessionPath));
    if (!session || session.records.length === 0) return [];
    const items = this.appendRecords(session, entries);
    // A live-append refreshes the LRU position too: a busy session whose tab
    // was just deactivated must not be the first FIFO eviction victim while
    // its stream is still delivering.
    this.touch(session);
    this.enforceBudgets();
    return items;
  }

  /** Append newer entries (live tail / fresh suffix). */
  private appendRecords(session: SessionTranscript, entries: HistoryEntry[]): Item[] {
    const fresh: TranscriptRecord[] = [];
    for (const entry of entries) {
      if (session.byId.has(entry.entryId)) continue;
      fresh.push(entryToRecord(entry));
    }
    if (fresh.length === 0) return [];
    const combined = [...session.records, ...fresh];
    if (session.records.length > 0 && compareRecords(session.records[session.records.length - 1], fresh[0]) > 0) {
      combined.sort(compareRecords);
    }
    const view = this.viewOf(combined);
    const consumed = new Set(session.consumed);
    const appendedItems: Item[] = [];
    let dirty = false;

    session.records = combined;
    session.byId = new Map(combined.map((rec) => [rec.entryId, rec]));
    session.toolResultOwners = view.toolResultOwners;

    // Resolve existing calls whose results only arrive now (a page cut between
    // a call and its result, or a live tail landing after the call).
    for (const rec of fresh) {
      const toolCallId = rec.message.role === "tool" ? rec.message.toolCallId : undefined;
      if (!toolCallId) continue;
      const owner = session.unresolvedCalls.get(toolCallId);
      if (!owner) continue;
      const ownerRec = session.byId.get(owner);
      if (!ownerRec) continue;
      session.unresolvedCalls.delete(toolCallId);
      const reconverted = convertRecord(ownerRec, view, consumed, session.matchTables.get(owner));
      this.trackConversion(session, ownerRec, reconverted);
      dirty = true;
    }
    for (const rec of fresh) {
      const conversion = convertRecord(rec, view, consumed);
      this.trackConversion(session, rec, conversion);
      appendedItems.push(...conversion.items);
      session.bodyBytes += rec.bytes;
    }
    session.consumed = consumed;
    if (dirty || session.itemsCache === null) {
      this.rebuildProjection(session);
    } else {
      session.itemsCache = [...session.itemsCache, ...appendedItems];
    }
    return appendedItems;
  }

  // ── paging API ────────────────────────────────────────────────────────────

  /**
   * Load the newest page. preferResident serves an LRU-resident session
   * synchronously-equivalent projection without a backend round trip.
   * Returns undefined when the load was superseded/evicted mid-flight.
   */
  async loadLatest(
    tabId: string,
    sessionPath: string,
    options: {
      turns?: number;
      entries?: number;
      bytes?: number;
      preferResident?: boolean;
      expectedRevision?: number;
      expectedDigest?: string;
      // 任务 451 分相打点：把 loadLatest 内部的候选阶段（后端往返 bridge /
      // 记录换转 convert）逐段报给调用方。可选；只计时不改行为。
      onPhase?: (phase: "bridge" | "bridge-retry" | "convert", ms: number) => void;
    } = {},
  ): Promise<TranscriptProjection | undefined> {
    const key = sessionKeyFor(tabId, sessionPath);
    const existing = this.sessions.get(key);
    // tl2313 状态②准入：驻留快照在手且调用方指纹已前进（驻留过期刷新）时，
    // 先试「仅尾部追加」证明读；指纹一致的复用（状态①）与无驻留/身份未知的
    // 加载保持原路径字节不动。
    let residentBase: SessionTranscript | undefined;
    if (options.preferResident && existing && existing.records.length > 0) {
      // The resident shortcut must still honour the caller's fingerprint. Serving the page
      // without checking it means a session rewritten while the tab was away - a new turn, a
      // recap, another window's compaction - keeps answering with the stale projection and the
      // stale paging cursor that travels with it, which is how "load earlier" starts failing
      // instead of fetching what changed. An absent expectation still means "no opinion".
      const revisionMatches =
        options.expectedRevision === undefined || existing.revision === options.expectedRevision;
      const digestMatches =
        options.expectedDigest === undefined || existing.digest === options.expectedDigest;
      if (revisionMatches && digestMatches) {
        this.touch(existing);
        return this.projectionOf(existing);
      }
      // Fingerprint advanced: fall through and refetch against the settled revision.
      // 身份未知（revision 不带 known 标记）的驻留页给不出证明，直接走正常页
      // 读取（矩阵第三态：身份未知禁止旧页当新页，连试读都不花）。
      if (existing.revisionKnown) residentBase = existing;
    }
    const session = existing ?? this.newSession(key, tabId, sessionPath);
    session.tabId = tabId;
    session.sessionPath = sessionPath;
    // A fresh load supersedes every in-flight request of the previous load.
    session.generation += 1;
    const generation = session.generation;
    this.sessions.set(key, session);
    this.touch(session);

    const { turns, entries, bytes } = options;
    const nowMs = () => (typeof performance !== "undefined" ? performance.now() : Date.now());
    // tl2123: performance.now() yields sub-millisecond floats (DOMHighResTimeStamp);
    // round durations at the source so phase timings carry integer milliseconds
    // consistently into both ReportTabSwitchTiming and the session monitor.
    const roundPhaseMs = (elapsed: number): number =>
      Number.isFinite(elapsed) && elapsed > 0 ? Math.round(elapsed) : 0;
    let phaseStartedAt = nowMs();

    // ── tl2313 状态②：尾窗试读 + 读前后双验证（读前=residentBase 指纹与
    // cutBytes 身份锚，读后=tailAppendProven）。证明成立→保留已验证稳定前缀、
    // 仅按 entryId 身份并入尾增量；证明不足→弃用试读结果、走正常页读取。 ──
    if (residentBase) {
      phaseStartedAt = nowMs();
      const probe = await this.fetchSlice(tabId, {
        cursor: "",
        turns: TAIL_APPEND_PROBE_TURNS,
        entries,
        bytes,
      });
      options.onPhase?.("bridge", roundPhaseMs(nowMs() - phaseStartedAt));
      if (this.sessions.get(key) !== session || session.generation !== generation) return undefined;
      if (this.tailAppendProven(residentBase, probe)) {
        this.appendRecords(session, asArray<HistoryEntry>(probe.entries));
        // 驻留窗口翻页态（nextCursor/hasOlder/startTurn）原样保留——窗口底没动，
        // loadOlder 的续页语义不变；身份与回合水位按试读页推进。
        session.revision = probe.revision ?? session.revision;
        session.revisionKnown = sliceRevisionKnown(probe);
        session.digest = probe.digest ?? session.digest;
        session.epoch = probe.epoch ?? session.epoch;
        session.totalTurns = Math.max(session.totalTurns, probe.totalTurns ?? 0);
        session.endTurn = Math.max(session.endTurn, probe.endTurn ?? 0);
        this.historyIncrementalMerges += 1;
        this.autoFetchRefs(session);
        this.enforceBudgets();
        if (this.sessions.get(key) !== session) return undefined; // evicted by the budget
        return this.projectionOf(session);
      }
      this.historyIncrementalFallbacks += 1;
      phaseStartedAt = nowMs();
    }

    let slice = await this.fetchSlice(tabId, { cursor: "", turns, entries, bytes });
    options.onPhase?.("bridge", roundPhaseMs(nowMs() - phaseStartedAt));
    if (this.sessions.get(key) !== session || session.generation !== generation) return undefined;
    if (slice.stale) {
      // cursor "" cannot bind a stale identity, but a concurrent rewrite may
      // still report one — retry once against the settled revision.
      phaseStartedAt = nowMs();
      slice = await this.fetchSlice(tabId, { cursor: "", turns, entries, bytes });
      options.onPhase?.("bridge-retry", roundPhaseMs(nowMs() - phaseStartedAt));
      if (this.sessions.get(key) !== session || session.generation !== generation) return undefined;
      if (slice.stale) {
        // tl2313 状态③失效条件：连续两次过期 = 校验重读仍未就绪。报告退出：
        // 不发布过期结果（旧路径会把 stale 页的空 entries replaceRecords 成
        // 错误空白、抹掉驻留内容），不忙循环——下一步归调用方的有界自动重试，
        // 预算耗尽落手动重试横幅（未就绪保留草稿 + 明确状态）。
        this.historyStaleExits += 1;
        return undefined;
      }
    }
    phaseStartedAt = nowMs();
    this.replaceRecords(session, asArray<HistoryEntry>(slice.entries));
    options.onPhase?.("convert", roundPhaseMs(nowMs() - phaseStartedAt));
    session.nextCursor = slice.nextCursor ?? "";
    session.hasOlder = Boolean(slice.hasOlder);
    session.totalTurns = slice.totalTurns ?? 0;
    session.startTurn = slice.startTurn ?? 0;
    session.endTurn = slice.endTurn ?? 0;
    session.revision = slice.revision ?? 0;
    session.revisionKnown = sliceRevisionKnown(slice);
    session.digest = slice.digest ?? "";
    session.epoch = slice.epoch ?? session.epoch;
    this.autoFetchRefs(session);
    this.enforceBudgets();
    if (this.sessions.get(key) !== session) return undefined; // evicted by the budget
    return this.projectionOf(session);
  }

  /**
   * Page toward older history. On a stale cursor the records are dropped and
   * the latest page is reloaded (kind "reload": callers replace, not prepend).
   */
  async loadOlder(
    tabId: string,
    sessionPath: string,
    options: { turns?: number; entries?: number; bytes?: number } = {},
  ): Promise<LoadOlderResult | undefined> {
    const key = sessionKeyFor(tabId, sessionPath);
    const session = this.sessions.get(key);
    if (!session || session.records.length === 0) {
      // Evicted or never loaded: re-prime from the newest page; callers must
      // replace rather than prepend.
      const projection = await this.loadLatest(tabId, sessionPath, options);
      return projection ? { ...projection, kind: "reload", prependItems: [], removeIds: [] } : undefined;
    }
    if (session.olderInFlight) return undefined;
    if (!session.hasOlder || !session.nextCursor) {
      // Task 255: the store is the single source of truth for "nothing older".
      // Returning undefined here read as a failure while the UI layer still
      // believed hasOlder (the two flags come from different backend objects),
      // so a retry re-entered this early-out forever - the millis-failure loop.
      // Report the authoritative projection instead; the controller maps it to
      // history_older_exhausted and the two layers resync.
      return { ...this.projectionOf(session), kind: "exhausted", prependItems: [], removeIds: [] };
    }
    session.olderInFlight = true;
    const generation = session.generation;
    try {
      const slice = await this.fetchSlice(tabId, { cursor: session.nextCursor, ...options });
      if (this.sessions.get(key) !== session || session.generation !== generation) return undefined;
      if (slice.stale) {
        const projection = await this.loadLatest(tabId, sessionPath, options);
        return projection ? { ...projection, kind: "reload", prependItems: [], removeIds: [] } : undefined;
      }
      if (!this.sameFingerprint(session, slice)) {
        // A backend that raced a rewrite may return a fresh page instead of a
        // stale marker. Never prepend rows from a different canonical state.
        const projection = await this.loadLatest(tabId, sessionPath, options);
        return projection ? { ...projection, kind: "reload", prependItems: [], removeIds: [] } : undefined;
      }
      const { items, removeIds } = this.prependRecords(session, asArray<HistoryEntry>(slice.entries));
      session.nextCursor = slice.nextCursor ?? "";
      session.hasOlder = Boolean(slice.hasOlder);
      session.totalTurns = slice.totalTurns ?? session.totalTurns;
      session.startTurn = slice.startTurn ?? session.startTurn;
      session.revision = slice.revision ?? session.revision;
      session.revisionKnown = sliceRevisionKnown(slice);
      session.digest = slice.digest ?? session.digest;
      session.epoch = slice.epoch ?? session.epoch;
      this.enforceBudgets();
      if (this.sessions.get(key) !== session) return undefined;
      return { ...this.projectionOf(session), kind: "prepend", prependItems: items, removeIds };
    } finally {
      session.olderInFlight = false;
    }
  }

  private sameFingerprint(session: SessionTranscript, slice: HistorySlice): boolean {
    // 任务 523: history is append-only at the tail. A same-epoch slice whose
    // ledger revision moved forward is tail growth over an unchanged prefix —
    // the backend already re-validated the cursor against it (v2 epoch check;
    // a rewrite bumps the epoch and comes back stale or reloaded) — so it
    // prepends instead of collapsing into a latest-page reload. That collapse
    // is what made every mid-turn "load earlier" request fail. Equal
    // revisions fall through to the strict check below, which still compares
    // the digest: same revision + different digest stays a rewrite.
    const sliceEpoch = slice.epoch ?? 0;
    if (session.epoch === sliceEpoch && (slice.revision ?? 0) > session.revision) return true;
    return session.revision === (slice.revision ?? 0) &&
      session.revisionKnown === sliceRevisionKnown(slice) &&
      session.digest === (slice.digest ?? "");
  }

  /**
   * tl2313 状态②「仅尾部追加」证明——增量复用的前提断言（读前后双验证的读后
   * 半；读前半=residentBase 的指纹与 cutBytes 身份锚）。全部成立才允许把试读
   * 页并入驻留前缀，任何一条不成立=证明不足→调用方走正常页读取（省 0 可接
   * 受）。只用读侧已有证据，单凭页变大/mtime 不算证明（DP-0032：不新增持久
   * 化索引，不放松既有身份校验）：
   *
   *  ① 试读页未标 stale（后端身份校验的显式否决）；
   *  ② 双侧身份已知——revision 不可知的会话给不出证明，走矩阵第三态；
   *  ③ rewrite epoch 相同：改写/压缩替换必 bump epoch（entryId 的 r 分量同源，
   *     同 epoch=无改写落盘；与 Go cursorMatchesPrefix 的 lineage 论证同源）；
   *  ④ ledger revision 单调不回退；等 revision 必等 digest（同 revision 异
   *     digest=改写，即「相同大小替换」类伪装的读侧判据）；
   *  ⑤ 重叠锚：试读页与驻留记录按 entryId 相交 ≥1，且相交条目 turn/order 一致、
   *     cutBytes 逐字节相等——同 id 异内容（同路径换绑/旧记录被改/跨页工具结果
   *     改内容）在这里现形；零重叠=前缀证明不足。
   */
  private tailAppendProven(base: SessionTranscript, slice: HistorySlice): boolean {
    if (!base || base.records.length === 0) return false;
    if (slice.stale) return false;
    if (!base.revisionKnown || !sliceRevisionKnown(slice)) return false;
    if ((slice.epoch ?? 0) !== base.epoch) return false;
    const sliceRevision = slice.revision ?? 0;
    if (sliceRevision < base.revision) return false;
    if (sliceRevision === base.revision && (slice.digest ?? "") !== base.digest) return false;
    const entries = asArray<HistoryEntry>(slice.entries);
    if (entries.length === 0) return false;
    let overlap = 0;
    for (const entry of entries) {
      const rec = base.byId.get(entry.entryId);
      if (!rec) continue;
      if (rec.turn !== entry.turn || rec.order !== entry.order) return false;
      if (rec.cutBytes !== recordBytes(entry.message)) return false;
      overlap += 1;
    }
    return overlap > 0;
  }

  // ── lazy content ──────────────────────────────────────────────────────────

  private sessionForEntry(tabId: string, entryId: string): SessionTranscript | undefined {
    for (const session of this.sessions.values()) {
      if (session.tabId === tabId && session.byId.has(entryId)) return session;
    }
    return undefined;
  }

  /**
   * Fetch the full value of a ref-replaced field, chunk by chunk, and fold it
   * into the record. Late (generation-stale) responses are discarded; a stale
   * chunk marks the ref stale and keeps the inline preview.
   */
  async requestFullContent(tabId: string, entryId: string, field: string): Promise<string | undefined> {
    const session = this.sessionForEntry(tabId, entryId);
    const rec = session?.byId.get(entryId);
    if (!session || !rec) return undefined;
    if (rec.resolved?.[field]) return rec.resolved[field];
    const ref = rec.refs.find((candidate) => candidate.field === field);
    if (!ref) return undefined;
    const pendingKey = `${entryId}${field}`;
    // Dedupe only within the same generation: a request started before a
    // session switch/evict is doomed to discard, never join it.
    const pending = session.pendingContent.get(pendingKey);
    if (pending && pending.generation === session.generation) return pending.promise;

    const generation = session.generation;
    const request = (async (): Promise<string | undefined> => {
      let data = "";
      const chunks = Math.max(1, ref.chunks);
      for (let index = 0; index < chunks; index += 1) {
        const chunk = await this.backend.HistoryContentForTab(tabId, ref, index);
        if (this.sessions.get(session.key) !== session || session.generation !== generation) return undefined;
        if (chunk.stale) {
          rec.staleRefs = { ...rec.staleRefs, [field]: true };
          return undefined;
        }
        data += chunk.data ?? "";
        if (chunk.done) break;
      }
      if (!applyResolvedField(rec, ref, data)) return undefined;
      const previousBytes = rec.bytes;
      rec.bytes = recordBytes(rec.message);
      session.bodyBytes += rec.bytes - previousBytes;
      rec.resolved = { ...rec.resolved, [field]: data };
      this.reconvertAndNotify(session, rec);
      this.enforceBudgets();
      return data;
    })();
    const entry = { generation, promise: request };
    request.finally(() => {
      if (session.pendingContent.get(pendingKey) === entry) session.pendingContent.delete(pendingKey);
    });
    session.pendingContent.set(pendingKey, entry);
    return request;
  }

  /**
   * Resolve every unresolved ref field of an entry. The rendering layer calls
   * this when a history-backed row mounts (mount implies near-viewport with
   * the virtual list's overscan); entries without refs no-op.
   */
  requestEntryFullContent(tabId: string | undefined, entryId: string): void {
    if (!tabId) return;
    const session = this.sessionForEntry(tabId, entryId);
    const rec = session?.byId.get(entryId);
    if (!session || !rec) return;
    for (const ref of rec.refs) {
      if (rec.resolved?.[ref.field] || rec.staleRefs?.[ref.field]) continue;
      void this.requestFullContent(session.tabId, entryId, ref.field).catch(() => {});
    }
  }

  private reconvertAndNotify(session: SessionTranscript, rec: TranscriptRecord): void {
    // A resolved field on a CONSUMED tool-result row shows up in the claiming
    // call's tool item, so re-convert the claimer instead of the row.
    const targetId = session.consumedBy.get(rec.entryId) ?? rec.entryId;
    const target = session.byId.get(targetId);
    if (!target) return;
    // Re-convert with the record's established claims so tool results stay put.
    const view = this.viewOf(session.records);
    const consumed = new Set(session.consumed);
    for (const claimed of session.matchTables.get(targetId)?.values() ?? []) consumed.delete(claimed);
    const conversion = convertRecord(target, view, consumed, session.matchTables.get(targetId));
    session.consumed = consumed;
    this.trackConversion(session, target, conversion);
    session.itemsCache = null;
    this.rebuildProjection(session);
    const listeners = this.listeners.get(session.tabId);
    if (!listeners || listeners.size === 0) return;
    const patches: Record<string, Item> = {};
    for (const item of conversion.items) patches[item.id] = item;
    const change: TranscriptContentChange = { tabId: session.tabId, patches };
    for (const listener of listeners) listener(change);
  }

  /** Newest-page refs resolve eagerly so the visible transcript is complete. */
  private autoFetchRefs(session: SessionTranscript): void {
    for (const rec of session.records) {
      for (const ref of rec.refs) {
        void this.requestFullContent(session.tabId, rec.entryId, ref.field).catch(() => {});
      }
    }
  }

  // ── markdown cache (populated by the rendering/worker phase) ──────────────
  //
  // entryId is accepted for callers' convenience but is not part of the key: the
  // cached value is a pure function of the source text, and the revision already
  // fingerprints that text (see TranscriptMarkdownCache.key). Callers whose rows
  // carry no stable id - remote/serve `h<seq>` rows, or any row read after a
  // recovery copy was promoted - now still hit the cache.

  getMarkdown(entryId: string | undefined, revision: number): ParsedMarkdownValue | undefined {
    return this.markdown.get(entryId, revision);
  }

  setMarkdown(entryId: string | undefined, revision: number, value: ParsedMarkdownValue): void {
    this.markdown.set(entryId, revision, value);
  }

  pinMarkdown(entryId: string | undefined, revision: number): () => void {
    return this.markdown.pin(entryId, revision);
  }

  markdownCacheSize(): number {
    return this.markdown.size();
  }

  // ── subscriptions ─────────────────────────────────────────────────────────

  /** Notified when a record's projected items change (content resolution). */
  subscribe(tabId: string, listener: (change: TranscriptContentChange) => void): () => void {
    let set = this.listeners.get(tabId);
    if (!set) {
      set = new Set();
      this.listeners.set(tabId, set);
    }
    set.add(listener);
    return () => {
      set.delete(listener);
      if (set.size === 0) this.listeners.delete(tabId);
    };
  }
}

// Bridge-backed singleton: resolves window.go.main.App at call time through
// the app proxy, so test/dev mocks install whenever they appear.
let singleton: TranscriptStore | undefined;

export function getTranscriptStore(): TranscriptStore {
  if (!singleton) {
    singleton = new TranscriptStore({
      HistorySliceForTab: (tabID, req) => app.HistorySliceForTab(tabID, req),
      HistoryContentForTab: (tabID, ref, chunkIndex) => app.HistoryContentForTab(tabID, ref, chunkIndex),
    });
  }
  return singleton;
}

// Diagnostics provider: cache weights flow to the crash/perf context without
// crash.ts importing this module's bridge-backed graph. The no-instance
// fallback reads the live snapshot exit — never a module-init copy (tl2311).
registerTranscriptCacheDiagnostics(() => {
  if (singleton) return singleton.stats();
  const snapshot = currentResourceBudgetSnapshot();
  return {
    residentSessions: 0,
    maxResidentSessions: snapshot.maxResidentSessions,
    bodyBytes: 0,
    bodyBudgetBytes: snapshot.historyBodyBudgetBytes,
    markdownBytes: 0,
    markdownBudgetBytes: snapshot.markdownBudgetBytes,
    historyEvictions: 0,
    markdownEvictions: 0,
    historyStaleExits: 0,
    historyIncrementalMerges: 0,
    historyIncrementalFallbacks: 0,
    budgetVersion: snapshot.version,
  };
});
