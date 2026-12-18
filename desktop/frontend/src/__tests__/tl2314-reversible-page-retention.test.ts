// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2314-reversible-page-retention.test.ts
// Guards the prerequisite for reversible history paging: retained transcript
// blocks remain the source for find, including distant repeated questions.
import assert from "node:assert/strict";
import { buildTranscriptFindIndex, searchTranscriptFind } from "../lib/transcriptFind";
import type { TimelineBlock } from "../lib/transcriptTimeline";
import type { TranscriptRow } from "../lib/transcriptRows";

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

console.log("PASS tl2314 retained-page find integrity (80 retained, clipped control 3)");
