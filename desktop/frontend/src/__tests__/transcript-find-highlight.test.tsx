// Run: tsx src/__tests__/transcript-find-highlight.test.tsx
// Task 399: find highlight rides context down to rows — hit set + active row
// render as data attributes/classes; closed bar (null) renders neither.

import { JSDOM } from "jsdom";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost" });
(globalThis as unknown as { document: Document }).document = dom.window.document;
(globalThis as unknown as { window: Window }).window = dom.window as unknown as Window;
if (!("navigator" in globalThis)) {
  Object.defineProperty(globalThis, "navigator", {
    value: dom.window.navigator,
    configurable: true,
    writable: true,
  });
}

import { TranscriptBlockView } from "../components/TranscriptBlockView";
import { TranscriptFindContext } from "../components/TranscriptFindContext";
import { TranscriptRowRendererProvider } from "../components/TranscriptRowRendererContext";
import { renderSearchHighlightedText, SEARCH_HIGHLIGHT_FLASH_MS } from "../components/ChannelStreamTools";
import type { SegmentModel, ToolItem, TranscriptRow } from "../lib/transcriptRows";
import type { TimelineBlock } from "../lib/transcriptTimeline";
import {
  buildTranscriptFindIndex,
  foldBodyRowKeys,
  searchTranscriptFind,
  type TranscriptFindHighlight,
} from "../lib/transcriptFind";
import { collectFindMatchDescriptors, peekTranscriptFindFlash, setTranscriptFindFlash, watchTranscriptFindFlash } from "../lib/transcriptFindMark";
import { isValidElement, type ReactNode } from "react";

let passed = 0;
let failed = 0;
function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`);
    failed += 1;
  }
}

const rows = [
  { kind: "user", key: "u:1", item: { kind: "user", id: "1", text: "first" }, turn: 0, layoutVariant: "text-flow" },
  { kind: "answer", key: "a:1", item: { kind: "assistant", id: "1", text: "second", reasoning: "", streaming: false }, layoutVariant: "text-flow" },
  { kind: "answer", key: "a:2", item: { kind: "assistant", id: "2", text: "third", reasoning: "", streaming: false }, layoutVariant: "text-flow" },
] as unknown as TranscriptRow[];

const block: TimelineBlock = {
  key: "b1",
  phase: "completed",
  rows: rows as TimelineBlock["rows"],
  contentRevision: 1,
  measurementRevision: "1",
};

async function render(find: TranscriptFindHighlight) {
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  await act(async () => {
    root.render(
      <TranscriptFindContext.Provider value={find}>
        <TranscriptRowRendererProvider renderRow={(row) => <span>{row.kind}</span>}>
          <TranscriptBlockView block={block} />
        </TranscriptRowRendererProvider>
      </TranscriptFindContext.Provider>,
    );
  });
  return {
    container,
    unmount: async () => {
      await act(async () => root.unmount());
      container.remove();
    },
    rowAttrs: (key: string) => {
      const el = container.querySelector(`[data-row-key="${key}"]`);
      return {
        found: el !== null,
        hit: el?.getAttribute("data-find-hit") ?? null,
        active: el?.getAttribute("data-find-active") ?? null,
        className: el?.getAttribute("className") ?? el?.className ?? "",
      };
    },
  };
}

console.log("\ntranscript find highlight (task 399)");

// 1. Bar closed → no highlight attributes anywhere
{
  const h = await render(null);
  eq(h.rowAttrs("u:1").hit, null, "closed bar: first row has no hit marker");
  eq(h.rowAttrs("a:1").active, null, "closed bar: no active marker");
  eq(String(h.rowAttrs("u:1").className).includes("transcript__row--find"), false, "closed bar: no find class");
  await h.unmount();
}

// 2. Active hit is also a hit; non-active hits are hits only
{
  const h = await render({ hits: new Set(["u:1", "a:2"]), active: "a:2", query: "", flash: new Set() });
  eq(h.rowAttrs("u:1").hit, "true", "hit row carries data-find-hit");
  eq(h.rowAttrs("u:1").active, null, "hit row is not active");
  eq(String(h.rowAttrs("u:1").className).includes("transcript__row--find"), true, "hit row gets the find class");
  eq(h.rowAttrs("a:2").hit, "true", "active row also counts as a hit");
  eq(h.rowAttrs("a:2").active, "true", "active row carries data-find-active");
  eq(String(h.rowAttrs("a:2").className).includes("transcript__row--find-active"), true, "active row gets the active class");
  eq(h.rowAttrs("a:1").hit, null, "miss row stays untouched");
  await h.unmount();
}

// 3. Hit set with no active row (cursor between queries)
{
  const h = await render({ hits: new Set(["a:1"]), active: null, query: "", flash: new Set() });
  eq(h.rowAttrs("a:1").hit, "true", "hit still renders without an active row");
  eq(h.rowAttrs("a:1").active, null, "no active marker when active is null");
  await h.unmount();
}

// ── tl2148: substring flash + granularity unification ────────────────────────

function countGroupChatMarks(text: string, query: string): string[] {
  const out = renderSearchHighlightedText(text, query);
  if (!Array.isArray(out)) return [];
  const marks: string[] = [];
  for (const part of out as ReactNode[]) {
    if (isValidElement(part) && (part.props as { className?: string }).className === "collab-search__mark") {
      marks.push(String((part.props as { children?: unknown }).children));
    }
  }
  return marks;
}

// 4. tl2148 ①: an active hit row flashes the needle's occurrences inside its
// rendered content, with EXACTLY the granularity the group-chat list
// highlighter produces for the same text+query (granularity alignment).
{
  const text = "deploy DONE, deploy again, DEPLOY";
  const needle = "deploy";
  const flashRowKey = "u:flash";
  const rows = [
    { kind: "user", key: flashRowKey, item: { kind: "user", id: "flash", text }, turn: 0, layoutVariant: "text-flow" },
  ] as unknown as TranscriptRow[];
  const flashBlock: TimelineBlock = {
    key: "b-flash",
    phase: "completed",
    rows: rows as TimelineBlock["rows"],
    contentRevision: 1,
    measurementRevision: "1",
  };
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  await act(async () => {
    root.render(
      <TranscriptFindContext.Provider value={{ hits: new Set([flashRowKey]), active: flashRowKey, query: needle, flash: new Set([flashRowKey]) }}>
        <TranscriptRowRendererProvider renderRow={() => <span>{text}</span>}>
          <TranscriptBlockView block={flashBlock} />
        </TranscriptRowRendererProvider>
      </TranscriptFindContext.Provider>,
    );
  });
  const rowEl = container.querySelector(`[data-row-key="${flashRowKey}"]`);
  eq(rowEl?.getAttribute("data-find-flash") ?? null, "true", "flashed row carries data-find-flash");
  const descriptors = peekTranscriptFindFlash(flashRowKey);
  const transcriptWords = descriptors.map((d) => d.text);
  const groupChatWords = countGroupChatMarks(text, needle);
  eq(transcriptWords.length, 3, "transcript flash locates all three mixed-case occurrences");
  eq(transcriptWords.join("|"), groupChatWords.join("|"), "transcript flash granularity === group-chat list mark granularity");
  eq(transcriptWords.join("|"), "deploy|deploy|DEPLOY", "flash keeps the rendered case, matches case-insensitively");
  const first = descriptors[0];
  eq((first.startNode.nodeValue ?? "").slice(first.startOffset, first.startOffset + needle.length), "deploy", "first descriptor offsets slice out the exact occurrence");
  await act(async () => root.unmount());
  container.remove();
  eq(peekTranscriptFindFlash(flashRowKey).length, 0, "unmount clears the flash registry entry");
}

// 5. Flash registry add/clear round-trip (paint bookkeeping works without the
// Custom Highlight API too — jsdom has none; row-level classes stay honest).
{
  const holder = document.createElement("div");
  holder.textContent = "anything at all";
  const found = collectFindMatchDescriptors(holder, "anything");
  eq(found.length, 1, "descriptor collection works on a detached tree");
  setTranscriptFindFlash("u:stale", found);
  eq(peekTranscriptFindFlash("u:stale").length, 1, "registry keeps the row's descriptors");
  setTranscriptFindFlash("u:stale", []);
  eq(peekTranscriptFindFlash("u:stale").length, 0, "clearing drops the registry entry");
}

// 6. Flash duration semantic: the transcript and the group chat share ONE
// constant — neither face may grow its own literal again.
{
  eq(SEARCH_HIGHLIGHT_FLASH_MS, 2600, "flash duration constant is the group-chat 2.6s");
}

// 5b. tl2148 ② second fold family: folded cards owning their expand locally
// (merged card / compaction card) mount body text WITHOUT a row re-render —
// the flash watcher repaints when the body mounts inside the window.
{
  const holder = document.createElement("div");
  holder.innerHTML = "<span>needle here</span>";
  document.body.appendChild(holder);
  const stop = watchTranscriptFindFlash(holder, "u:localfold", "needle");
  eq(peekTranscriptFindFlash("u:localfold").length, 0, "watcher alone does not paint (paint on commit/observer)");
  setTranscriptFindFlash("u:localfold", collectFindMatchDescriptors(holder, "needle"));
  eq(peekTranscriptFindFlash("u:localfold").length, 1, "commit paint lands before body mounts");
  const body = document.createElement("div");
  body.textContent = "and needle again";
  holder.appendChild(body);
  await new Promise((resolve) => setTimeout(resolve, 20));
  eq(peekTranscriptFindFlash("u:localfold").length, 2, "watcher repaints when folded body mounts inside the window");
  stop();
  setTranscriptFindFlash("u:localfold", []);
  eq(peekTranscriptFindFlash("u:localfold").length, 0, "cleanup drops the watcher entry");
  holder.remove();
}

// 7. tl2148 ②: fold-expansion consistency (破坏即红) — the needle that hit a
// CLOSED fold's header (row model carries the segment text) must re-land on
// the expanded body rows, and those are exactly the rows the flash hands over.
{
  const toolItem: ToolItem = {
    kind: "tool", id: "t1", name: "grep", args: "scan the needle here", readOnly: true, status: "done",
    output: "needle found in log",
  };
  const segment: SegmentModel = {
    key: "seg1", processItems: [toolItem], outsideItems: [], displayItems: [toolItem],
    hasOutsideContent: false, foldActive: false, hasRunningWork: false,
    durationMs: 0, labelStyle: "counts", turnActive: false,
  };
  const header = (open: boolean): TranscriptRow => ({ kind: "process-header", key: "ph:seg1", segment, open, layoutVariant: "static" });
  const bodyRow: TranscriptRow = { kind: "tool", key: "t:t1", item: toolItem, layoutVariant: "tool-collapsed" };
  const closedBlock: TimelineBlock = { key: "b-closed", phase: "completed", rows: [header(false)] as TimelineBlock["rows"], contentRevision: 1, measurementRevision: "1" };
  const openBlock: TimelineBlock = { key: "b-open", phase: "completed", rows: [header(true), bodyRow] as TimelineBlock["rows"], contentRevision: 2, measurementRevision: "2" };

  const closedHits = searchTranscriptFind(buildTranscriptFindIndex([closedBlock]), "needle");
  eq(closedHits.hits.length, 1, "closed fold: the header row carries the segment text to search");
  eq(closedHits.hits[0].rowKey, "ph:seg1", "closed fold: hit lands on the header row");

  const openHits = searchTranscriptFind(buildTranscriptFindIndex([openBlock]), "needle");
  const bodyKeys = foldBodyRowKeys([openBlock], "ph:seg1");
  eq(bodyKeys.join(","), "t:t1", "expansion handoff maps the header to exactly its body rows");
  eq(openHits.hits.some((hit) => bodyKeys.includes(hit.rowKey)), true, "expanded fold: the same needle now hits the body rows (word-level highlight reachable)");
  eq(openHits.hits.some((hit) => hit.rowKey === "ph:seg1"), false, "expanded fold: header contributes nothing (no double count)");
  eq(foldBodyRowKeys([openBlock], "ph:missing").length, 0, "unknown header yields no body keys");
  eq(foldBodyRowKeys([closedBlock], "ph:seg1").length, 0, "still-closed fold yields no body keys (handoff waits for the structural commit)");
  // And the handoff only counts body rows that actually match the needle.
  const hitKeys = new Set(openHits.hits.map((hit) => hit.rowKey));
  eq(bodyKeys.filter((key) => hitKeys.has(key)).length > 0, true, "handoff flash set intersects the fresh hit set");
}

console.log(`\n${passed}/${passed + failed} passed`);
if (failed > 0) process.exit(1);
