// tl1928: synthesize the in-flight streaming assistant turn for sub-agent
// Transcript surfaces (dock detail view + main-area replay surface).
//
// Why this exists: ReadSubagentSession polls the child's on-disk autosave
// transcript, which only grows after a full LLM response commits to
// run.Session (every 1.5s autosave + 2s poll). Meanwhile, real-time
// SubagentProgress deltas arrive every 50ms. Feeding the active turn's
// in-memory `liveReasoning`/`liveText` through Transcript's native `live`
// channel gives sub-agent details the exact same incremental streaming
// rendering as the main conversation while preventing duplicate bubbles once
// autosave lands the committed turn on disk.

import type { BackgroundRuntimeView, JobView } from "./types";
import type { Item, LiveStream, SubagentProgress } from "./useController";

export function isTerminalSubagentPhase(phase: string | undefined): boolean {
  return phase === "completed" || phase === "partial" || phase === "failed" || phase === "cancelled";
}

type AssistantItem = Extract<Item, { kind: "assistant" }>;

function findLastAssistantAfterUser(items: readonly Item[]): { item: AssistantItem; followedByTool: boolean } | undefined {
  let followedByTool = false;
  for (let i = items.length - 1; i >= 0; i -= 1) {
    const it = items[i];
    if (it.kind === "tool") {
      followedByTool = true;
      continue;
    }
    if (it.kind === "assistant") {
      return { item: it, followedByTool };
    }
    if (it.kind === "user") {
      return undefined;
    }
  }
  return undefined;
}

function isChunkAlreadyPersisted(persisted: string, liveChunk: string): boolean {
  const liveTrimmed = liveChunk.trim();
  if (!liveTrimmed) return false;
  const persistedTrimmed = persisted.trim();
  if (!persistedTrimmed) return false;
  if (persistedTrimmed === liveTrimmed || persistedTrimmed.endsWith(liveTrimmed)) return true;
  // Survive 8 KiB tail trimming on long streaming turns without duplicating the
  // committed assistant message once it lands on disk.
  return liveTrimmed.length >= 32 && persistedTrimmed.includes(liveTrimmed);
}

/**
 * Computes the active `LiveStream` overlay for a running sub-agent transcript.
 * Returns `undefined` when the child is not running, has no in-flight turn
 * deltas, or its settled turn has already been persisted into `baseItems`.
 */
export function resolveSubagentLiveStream(
  baseItems: readonly Item[],
  progress: SubagentProgress | undefined,
  running: boolean,
  idPrefix: string,
): LiveStream | undefined {
  if (!running || !progress || isTerminalSubagentPhase(progress.phase)) {
    return undefined;
  }
  const rawReasoning = progress.liveReasoning ?? "";
  const rawText = progress.liveText ?? "";
  if (!rawReasoning && !rawText) {
    return undefined;
  }

  let liveReasoning = rawReasoning;
  let liveText = rawText;

  const last = findLastAssistantAfterUser(baseItems);
  // Only compare against the last persisted assistant message when it can
  // plausibly represent this turn (either the turn just settled into a tool
  // call, or no tool call has appeared after that assistant message yet). If
  // tools already ran after `last.item` and the child is actively streaming a
  // new turn, `last.item` belongs to the previous turn and must never shadow
  // the new turn's opening deltas.
  const canMatchCurrentTurn = Boolean(last && (progress.liveTurnSettled || !last.followedByTool));
  if (canMatchCurrentTurn && last) {
    if (liveText && isChunkAlreadyPersisted(last.item.text, liveText)) {
      liveText = "";
    }
    if (liveReasoning && isChunkAlreadyPersisted(last.item.reasoning, liveReasoning)) {
      liveReasoning = "";
    }
  }

  if (!liveReasoning && !liveText) {
    return undefined;
  }

  // While the status channel is still debouncing (250ms) behind the faster
  // 50ms content delta window, a running/queued phase with reasoning deltas
  // and no answer text yet is still actively reasoning; any answer text or
  // settled/tool phase completes the reasoning segment.
  const reasoningComplete =
    Boolean(liveText) ||
    Boolean(progress.liveTurnSettled) ||
    (progress.phase !== "reasoning" && progress.phase !== "running" && progress.phase !== "queued");

  return {
    id: `${idPrefix}-live-${progress.liveTurnSeq ?? 0}`,
    text: liveText,
    reasoning: liveReasoning,
    reasoningComplete,
  };
}

export type SubagentLiveProgressMap = Readonly<Record<string, SubagentProgress>>;

export function subagentLiveProgressRefKey(ref: string): string {
  return `ref:${ref}`;
}

/**
 * Resolves the freshest in-memory `SubagentProgress` for a sub-agent across
 * transcript-projected cards, persisted `ListSubagentsByParent` records, and
 * registry rows (`JobsForTab` / `RunningSubagents`).
 *
 * Lookup order: persisted `ref`, dispatch `callId`, and card `itemId`, then
 * reconciled against `fallback` by `lastActivityAt` so a fresher wire delta
 * always wins without breaking reference stability when nothing changed.
 */
export function lookupSubagentLiveProgress(
  liveMap: SubagentLiveProgressMap | undefined,
  keys: { ref?: string; callId?: string; itemId?: string },
  fallback?: SubagentProgress,
): SubagentProgress | undefined {
  let matched: SubagentProgress | undefined;
  if (liveMap) {
    if (keys.ref) matched = liveMap[subagentLiveProgressRefKey(keys.ref)] ?? liveMap[keys.ref];
    if (!matched && keys.callId) matched = liveMap[keys.callId];
    if (!matched && keys.itemId) matched = liveMap[keys.itemId];
  }
  if (!matched) return fallback;
  if (!fallback) return matched;
  if (matched === fallback) return fallback;
  return matched.lastActivityAt >= fallback.lastActivityAt ? matched : fallback;
}

/**
 * Single source of truth for resolving a running sub-agent's live TPS across
 * all three UI surfaces (ToolCard/ProcessFoldHeader, SubagentsDockPanel, and
 * Composer CapsuleIndicator). Prefers the wire `SubagentProgress.tokensPerSec`
 * heartbeat and falls back to the fresh 1s-polled background `JobView.tps`
 * when wire status heartbeats have not landed yet or after history rehydration.
 * Terminal / non-running sub-agents never report a live rate.
 */
export function resolveSubagentTps(
  progress: SubagentProgress | undefined,
  fallbackJobTps?: number,
  running = true,
): number | undefined {
  if (!running || (progress && isTerminalSubagentPhase(progress.phase))) {
    return undefined;
  }
  if (typeof progress?.tokensPerSec === "number" && Number.isFinite(progress.tokensPerSec) && progress.tokensPerSec > 0) {
    return progress.tokensPerSec;
  }
  if (typeof fallbackJobTps === "number" && Number.isFinite(fallbackJobTps) && fallbackJobTps > 0) {
    return fallbackJobTps;
  }
  return undefined;
}

/**
 * Merges the active tab's 1s-polled `BackgroundRuntimes` job list with the
 * event-driven `state.jobs` snapshot so every surface (ToolCard, right dock
 * panel, composer capsule) reads fresh live `job.tps` values without waiting
 * for a `turn_done` or `notice` event.
 */
export function mergeActiveTabJobs(
  stateJobs: readonly JobView[] | undefined,
  runtimes: readonly BackgroundRuntimeView[] | undefined,
  activeTabId: string | undefined,
): readonly JobView[] {
  const fallback = stateJobs ?? [];
  if (!activeTabId || !runtimes || runtimes.length === 0) return fallback;
  const runtime = runtimes.find((entry) => entry.tabId === activeTabId);
  if (!runtime || runtime.jobs.length === 0) return fallback;
  return runtime.jobs;
}

/**
 * Finds the matching running non-bash background job's live TPS by dispatch
 * `callId` (`JobView.parentToolCallId`) or `jobId`.
 */
export function findMatchingJobTps(
  jobs: readonly JobView[] | undefined,
  keys: { callId?: string; jobId?: string },
): number | undefined {
  if (!jobs || jobs.length === 0) return undefined;
  for (const job of jobs) {
    if (!job || job.kind === "bash") continue;
    const matched =
      (keys.callId && job.parentToolCallId === keys.callId)
      || (keys.jobId && job.id === keys.jobId);
    if (matched && typeof job.tps === "number" && Number.isFinite(job.tps) && job.tps > 0) {
      return job.tps;
    }
  }
  return undefined;
}

/**
 * Formats the live sub-agent throughput readout (`~N tok/s`, TPS-A C1 contract).
 * tl2053 B1：`subagentTps` lab flag 随子代理页移除退役——读数恒显（原
 * `enabled` 形参与其 false 分支删除）。Returns `""` for zero/invalid values.
 */
export function formatSubagentTps(
  tps: number | undefined,
): string {
  if (typeof tps !== "number" || !Number.isFinite(tps) || tps <= 0) {
    return "";
  }
  return `~${Math.round(tps)} tok/s`;
}

/**
 * Extracts a single-line bounded tail excerpt from an active sub-agent's live
 * streaming turn for compact surfaces (collapsed conversation fold header,
 * composer capsule rows). Reuses `resolveSubagentLiveStream` as the single
 * source of truth.
 */
export function subagentLivePreviewTail(
  progress: SubagentProgress | undefined,
  running: boolean,
  maxChars = 160,
): string {
  if (!running || !progress || isTerminalSubagentPhase(progress.phase)) {
    return "";
  }
  const stream = resolveSubagentLiveStream([], progress, running, "preview");
  const raw = stream?.text || stream?.reasoning || progress.text || progress.reasoning || "";
  if (!raw) return "";
  const lines = raw.split(/\r?\n/);
  let tail = "";
  for (let i = lines.length - 1; i >= 0; i -= 1) {
    const trimmed = lines[i].trim();
    if (trimmed) {
      tail = trimmed;
      break;
    }
  }
  if (!tail) return "";
  if (tail.length <= maxChars) return tail;
  const pts = Array.from(tail);
  if (pts.length <= maxChars) return tail;
  return `…${pts.slice(pts.length - (maxChars - 1)).join("")}`;
}

/**
 * Appends a placeholder streaming assistant item bound to `liveId` onto
 * `baseItems`. Keep this separate from `resolveSubagentLiveStream` so callers
 * can memoize on `(baseItems, live?.id, live?.reasoningComplete)` — keeping
 * the `items` array identity stable across every 50ms token delta.
 */
export function appendSubagentLiveItem(
  baseItems: readonly Item[],
  liveId: string | undefined,
  reasoningComplete: boolean,
): Item[] {
  if (!liveId) return baseItems as Item[];
  return [
    ...baseItems,
    {
      kind: "assistant",
      id: liveId,
      text: "",
      reasoning: "",
      streaming: true,
      reasoningComplete,
    },
  ];
}
