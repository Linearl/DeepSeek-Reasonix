// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2314-reversible-page-retention.test.ts
// Guards the prerequisite for reversible history paging: retained transcript
// blocks remain the source for find, including distant repeated questions.
import assert from "node:assert/strict";
import { TranscriptStore, type TranscriptBackend } from "../lib/transcriptStore";
import { buildTranscriptFindIndex, searchTranscriptFind } from "../lib/transcriptFind";
import { buildTranscriptRowBlocks, buildTurnModels } from "../lib/transcriptRows";
import { EMPTY_FOLDS } from "../lib/transcriptRows";
import { historyMessagesToItems } from "../lib/useController";
import type { TimelineBlock } from "../lib/transcriptTimeline";
import type { TranscriptRow } from "../lib/transcriptRows";
import type { HistoryEntry, HistoryMessage, HistorySlice, HistorySliceRequest } from "../lib/types";

function block(turn: number): TimelineBlock {
  const answer = `unique answer ${String(turn).padStart(3, "0")}`;
  const rows: TranscriptRow[] = [
    { kind: "user", key: `u:${turn}`, item: { kind: "user", id: `u${turn}`, text: "same question" }, turn, layoutVariant: "text-flow" },
    { kind: "answer", key: `a:${turn}`, item: { kind: "assistant", id: `a${turn}`, text: answer, reasoning: "", streaming: false }, layoutVariant: "text-flow" },
    { kind: "tool", key: `t:${turn}`, item: { kind: "tool", id: `t${turn}`, name: "read_file", args: `file-${turn}`, readOnly: true, status: "done", output: `tool output ${turn}` } },
  ];
  // Search blocks are the production find model's input. Keep the prompt and
  // answer together as one complete turn, just like TimelineProjection.
  return { key: `turn:${turn}`, turn, phase: "completed", rows, contentRevision: 1, measurementRevision: "1" };
}

const retained = Array.from({ length: 80 }, (_, index) => block(index + 1));
const fullIndex = buildTranscriptFindIndex(retained);
const fullRepeated = searchTranscriptFind(fullIndex, "same question");
assert.equal(fullRepeated.hits.length, 80, "all repeated prompts remain independently searchable");
assert.equal(searchTranscriptFind(fullIndex, "unique answer 080").hits.length, 1, "the farthest page answer remains searchable");
assert.equal(searchTranscriptFind(fullIndex, "read_file").hits.length, 80, "tools from all pages remain searchable by tool name");

const clippedIndex = buildTranscriptFindIndex(retained.slice(38, 41));
assert.equal(searchTranscriptFind(clippedIndex, "same question").hits.length, 3, "clipped-page control demonstrates lost repeated prompts");
assert.equal(searchTranscriptFind(clippedIndex, "unique answer 080").hits.length, 0, "clipped-page control exposes the distant-page search hole");

// Exercise the production TranscriptStore merge and rendering-model path with
// the same slice backend shape used by transcript-store.test.ts.
const pageMessages: HistoryMessage[] = [];
for (let turn = 1; turn <= 80; turn += 1) {
  pageMessages.push({ role: "user", content: "same question" });
  pageMessages.push({ role: "assistant", content: `unique answer ${String(turn).padStart(3, "0")}` });
}
const entries: HistoryEntry[] = pageMessages.map((message, index) => ({
  entryId: `tl2314:r0:m${index}:o0`, turn: Math.floor(index / 2) + 1, order: index, message, refs: [],
}));
const backend: TranscriptBackend = {
  async HistorySliceForTab(_tabId: string, request: HistorySliceRequest): Promise<HistorySlice> {
    const before = request.cursor ? Number(atob(request.cursor)) : entries.length;
    const lo = Math.max(0, before - 40);
    const selected = entries.slice(lo, before);
    return { entries: selected, nextCursor: lo > 0 ? btoa(String(lo)) : "", hasOlder: lo > 0,
      totalTurns: 80, startTurn: Math.floor(lo / 2) + 1, endTurn: Math.ceil(before / 2),
      stale: false, revision: 1, revisionKnown: true, digest: "tl2314" };
  },
  async HistoryContentForTab() { throw new Error("content refs not used"); },
} as unknown as TranscriptBackend;
const store = new TranscriptStore(backend);
let projection = await store.loadLatest("tl2314", "/tl2314.jsonl", { turns: 20 });
assert.ok(projection);
while (projection.hasOlder) {
  const page = await store.loadOlder("tl2314", "/tl2314.jsonl", { turns: 20 });
  assert.ok(page);
  projection = page;
}
const reference = historyMessagesToItems(pageMessages, "history").items;
assert.deepEqual(projection.items.map((item) => item.kind === "user" ? item.text : item.kind === "assistant" ? item.text : item.kind),
  reference.map((item) => item.kind === "user" ? item.text : item.kind === "assistant" ? item.text : item.kind), "store paging equals single-shot history conversion");
const models = buildTurnModels(projection.items, { id: "", hasAnswerText: false, hasReasoning: false, reasoningComplete: false }, false);
const blocks = buildTranscriptRowBlocks(models, { folds: EMPTY_FOLDS, sessionExperience: "standard", hasOlderHistory: false, creationMode: false,
  turnForUser: (item) => (item.historyTurn ?? 1) - 1 });
const storedIndex = buildTranscriptFindIndex(blocks);
assert.equal(searchTranscriptFind(storedIndex, "same question").hits.length, 80, "TranscriptStore projection keeps every repeated question searchable");
assert.ok(searchTranscriptFind(storedIndex, "unique answer 080").hits.length > 0, "TranscriptStore projection can find the far page");

const pairedMessages: HistoryMessage[] = [
  { role: "user", content: "call/result boundary" },
  { role: "assistant", content: "", toolCalls: [{ id: "pair-1", name: "bash", arguments: "ls" }] },
  { role: "tool", toolCallId: "pair-1", toolName: "bash", content: "paired output" },
  { role: "user", content: "tail" },
  { role: "assistant", content: "done" },
];
const pairedEntries: HistoryEntry[] = pairedMessages.map((message, index) => ({ entryId: `pair:r0:m${index}:o0`, turn: index < 3 ? 1 : 2, order: index, message, refs: [] }));
const pairBackend: TranscriptBackend = {
  async HistorySliceForTab(_tabId: string, request: HistorySliceRequest): Promise<HistorySlice> {
    const sliceEntries = request.cursor ? pairedEntries.slice(0, 2) : pairedEntries.slice(2);
    return { entries: sliceEntries, nextCursor: request.cursor ? "" : btoa("2"), hasOlder: !request.cursor,
      totalTurns: 2, startTurn: request.cursor ? 1 : 1, endTurn: 2, stale: false, revision: 1, revisionKnown: true, digest: "pair" };
  },
  async HistoryContentForTab() { throw new Error("content refs not used"); },
} as unknown as TranscriptBackend;
const pairStore = new TranscriptStore(pairBackend);
const pairFirst = await pairStore.loadLatest("pair", "/pair.jsonl", { turns: 12 });
assert.equal(pairFirst?.items.filter((item) => item.kind === "tool").length, 1, "cross-page tool result starts as one standalone item");
const pairOlder = await pairStore.loadOlder("pair", "/pair.jsonl", { turns: 12 });
const mergedTools = pairOlder?.items.filter((item) => item.kind === "tool") ?? [];
assert.equal(mergedTools.length, 1, "cross-page tool call/result remains one item");
const mergedTool = mergedTools[0];
assert.equal(mergedTool?.kind === "tool" ? mergedTool.output : undefined, "paired output", "cross-page pairing retains tool result body");
assert.deepEqual(pairOlder?.items.map((item) => {
  if (item.kind === "tool") return [item.kind, item.args, item.output];
  if (item.kind === "user" || item.kind === "assistant") return [item.kind, item.text];
  return [item.kind];
}),
  historyMessagesToItems(pairedMessages, "history").items.map((item) => {
    if (item.kind === "tool") return [item.kind, item.args, item.output];
    if (item.kind === "user" || item.kind === "assistant") return [item.kind, item.text];
    return [item.kind];
  }).map((item) => item),
  "cross-page tool merge matches single-shot conversion");

console.log("PASS tl2314 retained-page find integrity (80 retained, clipped control 3)");
