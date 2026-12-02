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

import { isTerminalSubagentPhase, type Item, type LiveStream, type SubagentProgress } from "./useController";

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
