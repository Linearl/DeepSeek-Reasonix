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
//     demand (tl2312: no automatic fetch — mount-driven requestEntryFullContent
//     covers visible rows; speculative/background loads never pull full text).
//     A stale chunk marks the ref stale and keeps the preview.
//
// Rendering consumes the store through TranscriptProjection (items + paging
// state); useController dispatches projections into per-tab reducer state.
import { asArray } from "./array";
import { historicalResultNotice } from "./completionResultState";
import { historyHeartbeatReceipt } from "./heartbeatReceipt";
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
import { historyNoticeItems, retractSupersededStaleWriteAuthorityNotices } from "./controllerNotices";
import { earlierPositionOf, type SearchSession } from "./transcriptSearchPosition";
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
   *  "exhausted": the store itself says nothing older exists (task 255);
   *  "jump": tl2657 cross-page direct jump — the resident window was REPLACED
   *  by a page cut around the target turn; the gap between the page and the
   *  latest content is preserved (never stitched). */
  kind: "prepend" | "reload" | "exhausted" | "jump";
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

/** tl2657: on-demand excerpt for a question outside the resident window —
 *  the question text plus its first visible assistant reply ("" when none). */
export interface QuestionTurnPreview {
  turn: number;
  text: string;
  response: string;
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

interface SessionTranscript extends SearchSession {
  key: string;
  tabId: string;
  sessionPath: string;
  records: TranscriptRecord[];
  /** toolCallId -> result record entryId (first record wins, like resultByID). */
  toolResultOwners: Map<string, string>;
  /** Result record entryIds folded into a call's tool item. */
  consumed: Set<string>;
  /** toolCallId -> assistant record entryId whose call still lacks a result. */
  unresolvedCalls: Map<string, string>;
  /** assistant entryId -> unmatched positional call indexes. */
  pendingPositional: Map<string, number[]>;
  /** assistant entryId -> callIndex -> result entryId (for re-conversion). */
  matchTables: Map<string, Map<number, string>>;
  itemsCache: Item[] | null;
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
  bodyBytes: number;
  olderInFlightGeneration?: number;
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

import { recordBytes } from "./transcriptRecordBytes";
import { applyResolvedField, entryToRecord, type TranscriptRecord } from "./transcriptRecord";
import { compareRecords, sameFingerprint, sliceRevisionKnown, tailAppendProven, TAIL_APPEND_PROBE_TURNS } from "./transcriptLineage";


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
      // tl2256 R3: durable message identity passthrough（与 useController
      // historyMessagesToItems 同一语义——水合行携带三通道同一 id；无 id 旧
      // 数据缺省 undefined，两形态读取）。
      messageId: m.messageId,
      memoryCitations: memoryCitations.length > 0 ? memoryCitations : undefined,
      serverSearch: m.serverSearch,
    }));
    const toolCalls = m.toolCalls ?? [];
    // Positional matches mirror the single-shot pass, but cannot authorize a receipt.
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
        name: tc.name, ...(m.turnId && !result ? { turnId: m.turnId } : {}),
        args: tc.arguments ?? "",
        readOnly: typeof tc.resolvedReadOnly === "boolean" ? tc.resolvedReadOnly : isReadOnlyTool(tc.name),
        resolvedName: tc.resolvedName,
        capabilityId: tc.capabilityId,
        status: result ? (error ? "error" : "done") : "stopped",
        heartbeatReceipt: historyHeartbeatReceipt(tc, result),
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
      searchIdentity: {},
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

  /** Drop the tab on close, or only the rebound path while retaining tab pins. */
  evictTab(tabId: string, sessionPath?: string): void {
    for (const [key, session] of Array.from(this.sessions.entries())) {
      if (session.tabId !== tabId || (sessionPath !== undefined && session.sessionPath !== sessionPath)) continue;
      this.sessions.delete(key);
      // tl2312: an in-flight content request can retain the old session
      // until the next chunk boundary. Release its records immediately.
      this.releaseSessionRecords(session);
    }
    if (sessionPath !== undefined) return;
    this.tabPins.delete(tabId);
    this.lastActiveAt.delete(tabId);
  }

  /**
   * tl2312（面①，报告 §2.2 修法）：同一代记录撤出时同步检查并松开全部持有面
   * ——store 记录数组、身份/归属/匹配索引、投影缓存、挂起全文请求。记账
   * （bodyBytes/eviction 事件）先行读数，随后才松引用；Markdown 缓存按
   * revision 内容寻址、不随会话撤出（预算 LRU 自治），正文与可见选区保护
   * 由其 pin 机制继续承担。
   */
  private releaseSessionRecords(session: SessionTranscript): void {
    session.records = [];
    session.byId = new Map();
    session.toolResultOwners = new Map();
    session.contributions = new Map();
    session.consumed = new Set();
    session.consumedBy = new Map();
    session.unresolvedCalls = new Map();
    session.pendingPositional = new Map();
    session.matchTables = new Map();
    session.itemsCache = null;
    session.pendingContent = new Map();
    session.bodyBytes = 0;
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
    // 读数先取（records/bodyBytes），随后松引用（releaseSessionRecords）。
    noteEviction({
      tabId: session.tabId,
      sessionPath: session.sessionPath,
      reason,
      records: session.records.length,
      bodyBytes: session.bodyBytes,
      residentSessions: pressure?.residentSessions,
      totalBodyBytes: pressure?.totalBodyBytes,
    });
    this.releaseSessionRecords(session);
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
    // tl2443: write-authority heal 互斥（批量成对）——落盘记录里红绿对都在
    // （append-only 事件流不动），重投影时按同一互斥语义收敛，杜绝重载/翻页后
    // 「未被受理」未遂红与「已恢复」绿在历史视图里复活并存。与 live/水合逐条
    // 通路（retractStaleWriteAuthorityForRecovery）读数一致。
    session.itemsCache = retractSupersededStaleWriteAuthorityNotices(items);
    return session.itemsCache;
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

  /**
   * tl2310 实测数②：切换时刻的 resident 字节快照——最近两个视口（recency
   * 最新两个）与一个最久空闲会话各占的记录字节。纯只读遍历（不 touch、
   * 不驱逐、不改 LRU 序），零行为变化；字节口径与驱逐预算用的 bodyBytes
   * 一致。
   */
  switchResidencySnapshot(): { top1Bytes: number; top2Bytes: number; idleBytes: number } {
    const resident: SessionTranscript[] = [];
    for (const session of this.sessions.values()) {
      if (session.records.length > 0) resident.push(session);
    }
    if (resident.length === 0) return { top1Bytes: 0, top2Bytes: 0, idleBytes: 0 };
    // Map 迭代序 = 插入序，touch 把最近用的移尾：尾 = 最新，头 = 最老。
    const top1 = resident[resident.length - 1];
    const top2 = resident.length >= 2 ? resident[resident.length - 2] : undefined;
    const idle = resident.length >= 3 ? resident[0] : undefined;
    return {
      top1Bytes: top1.bodyBytes,
      top2Bytes: top2?.bodyBytes ?? 0,
      idleBytes: idle?.bodyBytes ?? 0,
    };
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
      markdownOversizedSkips: this.markdown.oversizedSkips,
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

  earlierPosition(tabId: string, sessionPath: string, entryId?: string) {
    return earlierPositionOf(this.sessions.get(sessionKeyFor(tabId, sessionPath)), entryId);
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
    const merged = removeSet.size > 0 ? [...prependItems, ...base.filter((item) => !removeSet.has(item.id))] : [...prependItems, ...base];
    // tl2443: heal 互斥（增量 prepend 面）——红绿对可跨新旧段边界（绿在已驻留
    // 段、其未遂红随更早历史翻入），拼接结果统一成对收敛；返回的新贡献 items
    // 与 removeIds 同步剔除被撤条目，保持与 itemsCache 一致。
    const converged = retractSupersededStaleWriteAuthorityNotices(merged);
    session.itemsCache = converged;
    if (converged === merged) {
      return { items: prependItems, removeIds };
    }
    const kept = new Set(converged.map((item) => item.id));
    const mutualRemoveIds: string[] = [];
    for (const item of merged) {
      if (!kept.has(item.id) && !removeSet.has(item.id)) mutualRemoveIds.push(item.id);
    }
    return { items: prependItems.filter((item) => kept.has(item.id)), removeIds: [...removeIds, ...mutualRemoveIds] };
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
      // tl2443: heal 互斥（增量 append 面）——新落盘段携带绿（write_authority_
      // auto_recovered）时对拼接结果成对收敛撤红；无绿时批量函数原引用返回，
      // 行为与改动前逐字一致（快路径零额外成本）。
      const merged = [...session.itemsCache, ...appendedItems];
      const converged = retractSupersededStaleWriteAuthorityNotices(merged);
      session.itemsCache = converged;
      if (converged !== merged) {
        const kept = new Set(converged.map((item) => item.id));
        return appendedItems.filter((item) => kept.has(item.id));
      }
    }
    return appendedItems;
  }

  // ── paging API ────────────────────────────────────────────────────────────

  /**
   * Load the newest page. preferResident serves an LRU-resident session
   * synchronously-equivalent projection without a backend round trip.
   * Returns undefined when the load was superseded/evicted mid-flight.
   * tl2312（面②）：同一身份 + 同一页形状的在途读合并为一次底层读——点击
   * 路径加入在途预取（共用一次读取），不同形状/旧代次的调用方照旧自起新读
   * 并取代在途请求（重入取代语义逐字节保留）。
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
    // tl2312（面②）：在途合并门。join 键 = 身份 + 页形状（turns/entries/bytes）；
    // expectedRevision/expectedDigest 不进 join 键——它们只裁决 resident 快捷道，
    // 真正的抓取路径两种指纹下返回的都是权威新页。校验在途条目仍是当前会话的
    // 当前代次：被更新取代（generation 已进）或已被逐出的在途读不可加入。
    const joinKey = `${key}\n${options.turns ?? 0}\n${options.entries ?? 0}\n${options.bytes ?? 0}`;
    const current = this.sessions.get(key);
    const inFlight = this.latestInFlight.get(joinKey);
    if (
      inFlight &&
      current &&
      inFlight.session === current &&
      inFlight.generation === current.generation
    ) {
      this.touch(current);
      return inFlight.promise;
    }
    const session = existing ?? this.newSession(key, tabId, sessionPath);
    session.tabId = tabId;
    session.sessionPath = sessionPath;
    // A fresh load supersedes every in-flight request of the previous load.
    session.generation += 1;
    const generation = session.generation;
    this.sessions.set(key, session);
    this.touch(session);

    const request = this.fetchLatestPage(tabId, key, session, generation, residentBase, options);
    this.latestInFlight.set(joinKey, { session, generation, promise: request });
    // 结讫清理：只清自己仍是登记者的条目（被更新形状/代次顶掉的不动）。
    // then(onOk, onErr) 而非 finally——finally 的派生 promise 会在读失败时
    // 变成无人处理的 rejection；这里两条路都走清理且派生 promise 落定。
    const cleanupJoinEntry = () => {
      if (this.latestInFlight.get(joinKey)?.promise === request) this.latestInFlight.delete(joinKey);
    };
    void request.then(cleanupJoinEntry, cleanupJoinEntry);
    return request;
  }

  /** tl2312（面②）：在途最新页读登记（join 门与结讫清理见 loadLatest）。 */
  private readonly latestInFlight = new Map<
    string,
    { session: SessionTranscript; generation: number; promise: Promise<TranscriptProjection | undefined> }
  >();

  // ── tl2645: deferred latest-page read for the background fill ─────────────
  //
  // The resident-stale background fill paints the full-depth page in chunks
  // AFTER fetching it. If the fetch committed the resident session outright
  // (loadLatest), the store cursor would jump to the page start while the
  // surface still shows only the painted chunks — an interrupted fill (live
  // turn, user prompt, eviction) would then leave manual "load earlier"
  // paging on a cursor the user never saw. loadLatestDeferred fetches the
  // page without touching the resident session; the returned commit()
  // publishes records and cursor together, and only while the session that
  // was resident at fetch time is STILL resident — an evicted session is
  // never resurrected by a fill completing in the background.
  async loadLatestDeferred(
    tabId: string,
    sessionPath: string,
    options: { turns?: number; entries?: number; bytes?: number } = {},
  ): Promise<{ projection: TranscriptProjection; commit: () => boolean } | undefined> {
    const key = sessionKeyFor(tabId, sessionPath);
    const session = this.sessions.get(key);
    // No resident session to defer against: the tail page this fill was
    // supposed to extend is gone (evicted between decision and fetch).
    if (!session || session.records.length === 0) return undefined;
    session.generation += 1;
    const generation = session.generation;
    const slice = await this.fetchSlice(tabId, { cursor: "", turns: options.turns, entries: options.entries, bytes: options.bytes });
    if (this.sessions.get(key) !== session || session.generation !== generation) return undefined;
    if (slice.stale) {
      // Same contract as fetchLatestPage: one retry against the settled
      // identity, then report the exit instead of publishing a stale page.
      const retry = await this.fetchSlice(tabId, { cursor: "", turns: options.turns, entries: options.entries, bytes: options.bytes });
      if (this.sessions.get(key) !== session || session.generation !== generation) return undefined;
      if (retry.stale) {
        this.historyStaleExits += 1;
        return undefined;
      }
      return this.deferredPageOf(session, generation, key, retry);
    }
    return this.deferredPageOf(session, generation, key, slice);
  }

  /**
   * Standalone conversion of a fetched slice into a projection plus a commit
   * thunk. The conversion runs outside the session so the resident records,
   * cursor and projection cache stay exactly as the painted tail page left
   * them until commit() runs.
   */
  private deferredPageOf(
    session: SessionTranscript,
    generation: number,
    key: string,
    slice: HistorySlice,
  ): { projection: TranscriptProjection; commit: () => boolean } {
    const entries = asArray<HistoryEntry>(slice.entries);
    const records = entries.map(entryToRecord);
    const view = this.viewOf(records);
    const consumed = new Set<string>();
    const items: Item[] = [];
    for (const rec of records) {
      items.push(...convertRecord(rec, view, consumed).items);
    }
    const projection: TranscriptProjection = {
      items: retractSupersededStaleWriteAuthorityNotices(items),
      startTurn: slice.startTurn ?? 0,
      endTurn: slice.endTurn ?? 0,
      totalTurns: slice.totalTurns ?? 0,
      hasOlder: Boolean(slice.hasOlder),
      revision: slice.revision ?? 0,
      revisionKnown: sliceRevisionKnown(slice),
      digest: slice.digest ?? "",
    };
    return {
      projection,
      commit: () => {
        // Only the session that was resident at fetch time may adopt the
        // page — eviction or a newer read must never be resurrected here.
        if (this.sessions.get(key) !== session || session.generation !== generation) return false;
        this.replaceRecords(session, entries);
        session.nextCursor = slice.nextCursor ?? "";
        session.hasOlder = Boolean(slice.hasOlder);
        session.totalTurns = slice.totalTurns ?? 0;
        session.startTurn = slice.startTurn ?? 0;
        session.endTurn = slice.endTurn ?? 0;
        session.revision = slice.revision ?? 0;
        session.revisionKnown = sliceRevisionKnown(slice);
        session.digest = slice.digest ?? "";
        session.epoch = slice.epoch ?? session.epoch;
        this.enforceBudgets();
        return this.sessions.get(key) === session;
      },
    };
  }

  private async fetchLatestPage(
    tabId: string,
    key: string,
    session: SessionTranscript,
    generation: number,
    // tl2313 状态②准入（loadLatest 捕获、此处消费）：指纹已前进且身份已知的
    // 驻留页——尾窗试读的证明基座。tl2312×tl2313 滚合随件：抓取体抽取成
    // fetchLatestPage 后经参数穿线，作用域断修复、语义不变。
    residentBase: SessionTranscript | undefined,
    options: {
      turns?: number;
      entries?: number;
      bytes?: number;
      onPhase?: (phase: "bridge" | "bridge-retry" | "convert", ms: number) => void;
    },
  ): Promise<TranscriptProjection | undefined> {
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
      if (tailAppendProven(residentBase, probe)) {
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
        // tl2312 面③：推测全文拉取已切断——合并条目的 refs 按需经
        // requestEntryFullContent 拉取（用户看见/展开/复制时），此处不再自动取全文。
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
    // tl2312（面③，报告 §5.2 全文行）：切断推测读取触发的全文请求——最新页
    // 返回后不再遍历 refs 自动取全文。全文只在用户看见（TranscriptBlockView
    // 挂载 → requestEntryFullContent）、展开/复制/检索/导出（requestFullContent
    // 原契约）时按需取；去重（pendingContent）与旧代拒收（generation 守卫）不变。
    // 预取/后台加载由此不再产生未展示的全文传输与持有。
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
    if (session.olderInFlightGeneration === session.generation) return undefined;
    if (!session.hasOlder || !session.nextCursor) {
      // Task 255: the store is the single source of truth for "nothing older".
      // Returning undefined here read as a failure while the UI layer still
      // believed hasOlder (the two flags come from different backend objects),
      // so a retry re-entered this early-out forever - the millis-failure loop.
      // Report the authoritative projection instead; the controller maps it to
      // history_older_exhausted and the two layers resync.
      return { ...this.projectionOf(session), kind: "exhausted", prependItems: [], removeIds: [] };
    }
    const generation = session.generation;
    session.olderInFlightGeneration = generation;
    try {
      const slice = await this.fetchSlice(tabId, { cursor: session.nextCursor, ...options });
      if (this.sessions.get(key) !== session || session.generation !== generation) return undefined;
      if (slice.stale) {
        const projection = await this.loadLatest(tabId, sessionPath, options);
        return projection ? { ...projection, kind: "reload", prependItems: [], removeIds: [] } : undefined;
      }
      if (!sameFingerprint(session, slice)) {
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
      if (session.olderInFlightGeneration === generation) session.olderInFlightGeneration = undefined;
    }
  }

  /**
   * tl2657 跨页直达：一次请求切出目标回合附近的页并替换驻留窗口。
   *
   * 后端 BeforeTurn 把页窗口的上界压到目标问——距离不再线性换请求数与正文
   * 装载量。窗口替换天然保留跨页空档语义（目标页与最新内容之间不拼接）；
   * 向老方向沿用页面的 nextCursor，回底方向走 loadLatest。身份防护逐条复用
   * loadOlder 的链：generation 捕获、stale → loadLatest reload、同指纹校验、
   * olderInFlightGeneration 单飞——过期响应一律丢弃，绝不覆盖在用窗口。
   * 失败路径不 publish（调用方正文与分页入口原样保留）。
   */
  async loadPageNearTurn(
    tabId: string,
    sessionPath: string,
    targetTurn: number,
    options: { turns?: number; entries?: number; bytes?: number } = {},
  ): Promise<LoadOlderResult | undefined> {
    if (!Number.isInteger(targetTurn) || targetTurn < 0) return undefined;
    const key = sessionKeyFor(tabId, sessionPath);
    const session = this.sessions.get(key);
    if (!session || session.records.length === 0) {
      // Evicted or never loaded: there is no reading position to protect, so
      // the direct page still lands — as a fresh replace.
      const slice = await this.fetchSlice(tabId, { cursor: "", beforeTurn: targetTurn + 1, ...options });
      if (slice.stale) return undefined;
      const fresh = this.newSession(key, tabId, sessionPath);
      fresh.generation += 1;
      const generation = fresh.generation;
      this.sessions.set(key, fresh);
      const { projection, commit } = this.deferredPageOf(fresh, generation, key, slice);
      if (!commit()) return undefined;
      return { ...projection, kind: "jump", prependItems: [], removeIds: [] };
    }
    if (session.olderInFlightGeneration === session.generation) return undefined;
    const generation = session.generation;
    session.olderInFlightGeneration = generation;
    try {
      // beforeTurn = target+1：后端可见回合 1-based，窗口上界是「最后一个
      // 可见回合 <= beforeTurn」——目标问自身必须留在页内。
      const slice = await this.fetchSlice(tabId, { cursor: "", beforeTurn: targetTurn + 1, ...options });
      if (this.sessions.get(key) !== session || session.generation !== generation) return undefined;
      if (slice.stale) {
        const projection = await this.loadLatest(tabId, sessionPath, options);
        return projection ? { ...projection, kind: "reload", prependItems: [], removeIds: [] } : undefined;
      }
      if (!sameFingerprint(session, slice)) {
        // The backend raced a rewrite. Never replace the reading window with
        // rows from a different canonical state — reload latest instead.
        const projection = await this.loadLatest(tabId, sessionPath, options);
        return projection ? { ...projection, kind: "reload", prependItems: [], removeIds: [] } : undefined;
      }
      const { projection, commit } = this.deferredPageOf(session, generation, key, slice);
      if (!commit()) return undefined;
      return { ...projection, kind: "jump", prependItems: [], removeIds: [] };
    } finally {
      if (session.olderInFlightGeneration === generation) session.olderInFlightGeneration = undefined;
    }
  }

  // tl2657 逐问预览的按需摘录缓存：窗口外的问悬停时读一小段，LRU 有界。
  private readonly previewCache = new Map<string, QuestionTurnPreview>();
  private readonly previewInFlight = new Map<string, Promise<QuestionTurnPreview | undefined>>();
  private static readonly PREVIEW_CACHE_LIMIT = 32;

  /**
   * tl2657 逐问预览：窗口外目标问的小预算摘录（提问 + 首条可见回复）。
   *
   * 只读不驻留——slice 不 commit 进任何会话窗口，浏览候选永远不改变阅读
   * 位置；不解码不相干的大工具结果（entries/bytes 双预算）。同一目标的
   * 在途读单飞；缓存按 (tab,turn) LRU 32 条。切标签后的迟到响应由调用方
   * 以 hover 状态驱动丢弃；store 层只保证不再写入已替换目标。
   */
  async previewTurnSnapshot(tabId: string, sessionPath: string, turn: number): Promise<QuestionTurnPreview | undefined> {
    if (!Number.isInteger(turn) || turn < 0) return undefined;
    const cacheKey = `${sessionKeyFor(tabId, sessionPath)}\n${turn}`;
    const cached = this.previewCache.get(cacheKey);
    if (cached) {
      this.previewCache.delete(cacheKey);
      this.previewCache.set(cacheKey, cached);
      return { ...cached };
    }
    const inFlight = this.previewInFlight.get(cacheKey);
    if (inFlight) return inFlight;
    const request = (async (): Promise<QuestionTurnPreview | undefined> => {
      // 2 回合 × 小条目预算：只取目标问自身的最小邻域，绝不预载正文。
      const slice = await this.fetchSlice(tabId, {
        cursor: "", beforeTurn: turn + 1, turns: 2, entries: 12, bytes: 96 * 1024,
      });
      if (slice.stale) return undefined;
      let text = "";
      let response = "";
      for (const entry of asArray<HistoryEntry>(slice.entries)) {
        if (entry.turn !== turn + 1) continue;
        const content = (entry.message.content ?? "").replace(/\s+/g, " ").trim();
        if (!text && entry.message.role === "user") text = content;
        else if (!response && entry.message.role === "assistant" && content !== "") response = content;
        if (text && response) break;
      }
      if (!text) return undefined;
      const snapshot: QuestionTurnPreview = { turn, text, response };
      this.previewCache.set(cacheKey, { turn, text, response });
      while (this.previewCache.size > TranscriptStore.PREVIEW_CACHE_LIMIT) {
        const oldest = this.previewCache.keys().next().value;
        if (oldest === undefined) break;
        this.previewCache.delete(oldest);
      }
      return snapshot;
    })();
    this.previewInFlight.set(cacheKey, request);
    const settled = await request.finally(() => {
      if (this.previewInFlight.get(cacheKey) === request) this.previewInFlight.delete(cacheKey);
    });
    return settled;
  }

  /** Drop cached preview excerpts for one session (identity changed). */
  dropPreviewCache(sessionPath: string): void {
    for (const key of Array.from(this.previewCache.keys())) {
      if (key.includes(sessionPath)) this.previewCache.delete(key);
    }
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

  // tl2312（面③）：autoFetchRefs（最新页 refs 自动取全文）已删除——推测性
  // 全文拉取切断，见 loadLatest 内注释；按需入口 = requestEntryFullContent
  // （挂载，用户看见）+ requestFullContent（展开/复制/检索/导出，原契约）。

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
