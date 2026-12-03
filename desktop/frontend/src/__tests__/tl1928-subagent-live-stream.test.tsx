// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl1928-subagent-live-stream.test.tsx
// tl1928: sub-agent panel detail & main-area replay live streaming output.
//
// Acceptance matrix covered:
//   1. Reducer per-turn live stream state machine (liveReasoning/liveText/liveTurnSeq/
//      liveTurnSettled): incremental deltas accumulate per turn, hold across tool/retry
//      boundaries (no blank gap during autosave window), reset on the next turn without
//      duplicating earlier turns, clear on terminal, and keep tl1912 TPS untouched.
//   2. Pure synthesizer (resolveSubagentLiveStream / appendSubagentLiveItem):
//      pre-snapshot streaming, mid-run overlay, deduplication once autosave persists
//      the turn (including 8 KiB tail trim), followedByTool guard against false
//      dedup on new-turn opening tokens, and terminal/legacy-fixture compatibility.
//   3. DOM streaming in SubagentsDockPanel detail view and SubagentReplaySurface:
//      incremental chunks render live inside Transcript before/between 2s polls,
//      never duplicate persisted Turn 1 text when Turn 2 streams, and settle cleanly.
//   4. Dual-fail wiring guards across Go and frontend files.

import { readFileSync } from "node:fs";
import { registerHooks } from "node:module";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { createElement } from "react";
import { JSDOM } from "jsdom";

registerHooks({
  resolve(specifier, context, nextResolve) {
    if (specifier.endsWith(".css") || specifier.endsWith(".svg") || specifier.endsWith(".png")) {
      return nextResolve("./asset-stub-for-tests.ts", { ...context, parentURL: import.meta.url });
    }
    return nextResolve(specifier, context);
  },
});

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost/" });
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
globalThis.ResizeObserver = class ResizeObserver {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver;
globalThis.requestAnimationFrame = ((cb: FrameRequestCallback) =>
  setTimeout(() => cb(Date.now()), 0) as unknown as number) as typeof requestAnimationFrame;
globalThis.cancelAnimationFrame = ((id: number) => clearTimeout(id as unknown as ReturnType<typeof setTimeout>)) as typeof cancelAnimationFrame;
globalThis.window.requestAnimationFrame = globalThis.requestAnimationFrame;
globalThis.window.cancelAnimationFrame = globalThis.cancelAnimationFrame;
globalThis.getComputedStyle = dom.window.getComputedStyle.bind(dom.window);
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.Element = dom.window.Element;
globalThis.Node = dom.window.Node;
globalThis.Range = dom.window.Range;
if (!globalThis.window.matchMedia) {
  globalThis.window.matchMedia = (() => ({
    matches: false,
    media: "",
    onchange: null,
    addListener() {},
    removeListener() {},
    addEventListener() {},
    removeEventListener() {},
    dispatchEvent() { return false; },
  })) as unknown as typeof window.matchMedia;
}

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
function ok(value: unknown, label: string) {
  eq(Boolean(value), true, label);
}

const {
  reducer,
  initialState,
  SUBAGENT_PROGRESS_STATUS,
  SUBAGENT_PROGRESS_REASONING,
  SUBAGENT_PROGRESS_TEXT,
} = await import("../lib/useController");
const { resolveSubagentLiveStream, appendSubagentLiveItem } = await import("../lib/subagentLiveStream");
const { buildSubagentDirectory } = await import("../lib/subagentDirectory");
const { SubagentsDockPanel, setDockLivePollMsForTests } = await import("../components/SubagentsDockPanel");
const { SubagentReplaySurface } = await import("../components/SubagentReplaySurface");
const { LocaleProvider } = await import("../lib/i18n");
const { createRoot } = await import("react-dom/client");
const { act } = await import("react");

import type { Item, State, SubagentProgress } from "../lib/useController";
import type { HistoryMessage, WireEvent } from "../lib/types";

type ToolItem = Extract<Item, { kind: "tool" }>;

function toolById(s: State, id: string): ToolItem {
  const found = s.items.find((it): it is ToolItem => it.kind === "tool" && it.id === id);
  if (!found) throw new Error(`missing tool card ${id}`);
  return found;
}

function dispatch(s: State, events: WireEvent[]): State {
  return events.reduce((acc, ev) => reducer(acc, { type: "event", e: ev }), s);
}

function subagentTool(overrides: Partial<ToolItem> = {}): ToolItem {
  return {
    kind: "tool",
    id: "sub-call-1",
    name: "task",
    args: '{"description":"抓仓库主页并搜索"}',
    readOnly: true,
    status: "running",
    startedAt: 10_000,
    subject: "抓仓库主页并搜索",
    ...overrides,
  };
}

const flush = async (ms = 20) => {
  await act(async () => {
    await new Promise((r) => setTimeout(r, ms));
  });
};

async function waitForText(container: HTMLElement, needle: string, rounds = 30): Promise<boolean> {
  for (let i = 0; i < rounds; i += 1) {
    if ((container.textContent ?? "").includes(needle)) return true;
    await flush(15);
  }
  return (container.textContent ?? "").includes(needle);
}

// ---------------------------------------------------------------------------
// 1. Reducer: per-turn live streaming buffers & TPS coexistence
// ---------------------------------------------------------------------------
process.stdout.write("1. Reducer: per-turn live buffers, turn reset, and TPS coexistence\n");
{
  let s = dispatch(initialState, [
    { kind: "tool_dispatch", tool: { id: "sub-1", name: "task", args: "{}", readOnly: true } },
    { kind: "tool_progress", tool: { id: "sub-1", name: SUBAGENT_PROGRESS_STATUS, output: "reasoning", readOnly: true, tokensPerSec: 45, subagentRef: "sa_1928" } },
    { kind: "tool_progress", tool: { id: "sub-1", name: SUBAGENT_PROGRESS_REASONING, output: "先查主页", readOnly: true } },
    { kind: "tool_progress", tool: { id: "sub-1", name: SUBAGENT_PROGRESS_REASONING, output: "再看目录", readOnly: true } },
  ]);
  let sp = toolById(s, "sub-1").subagentProgress!;
  eq(sp.liveReasoning, "先查主页再看目录", "turn 1 reasoning deltas accumulate in liveReasoning");
  eq(sp.tokensPerSec, 45, "tl1912 tokensPerSec preserved alongside liveReasoning deltas");

  s = dispatch(s, [
    { kind: "tool_progress", tool: { id: "sub-1", name: SUBAGENT_PROGRESS_STATUS, output: "responding", readOnly: true, tokensPerSec: 60 } },
    { kind: "tool_progress", tool: { id: "sub-1", name: SUBAGENT_PROGRESS_TEXT, output: "仓库主页已抓到。", readOnly: true } },
    { kind: "tool_progress", tool: { id: "sub-1", name: SUBAGENT_PROGRESS_TEXT, output: "接下来获取文件树。", readOnly: true } },
  ]);
  sp = toolById(s, "sub-1").subagentProgress!;
  eq(sp.liveText, "仓库主页已抓到。接下来获取文件树。", "turn 1 text deltas accumulate in liveText");
  eq(sp.tokensPerSec, 60, "tl1912 tokensPerSec preserved alongside liveText deltas");

  // Nested tool dispatch marks turn settled WITHOUT wiping liveText immediately
  // (holds the bubble until autosave+poll catches up).
  s = dispatch(s, [
    { kind: "tool_dispatch", tool: { id: "sub-1/read-1", name: "read_file", args: "{}", readOnly: true, parentId: "sub-1" } },
  ]);
  sp = toolById(s, "sub-1").subagentProgress!;
  eq(sp.phase, "tool", "nested tool dispatch moves parent to tool phase");
  eq(sp.liveTurnSettled, true, "nested tool dispatch marks turn 1 settled");
  eq(sp.liveText, "仓库主页已抓到。接下来获取文件树。", "settled turn 1 text held across autosave gap");
  eq(sp.tokensPerSec, undefined, "tl1912 tokensPerSec cleared on tool phase");

  // Turn 2 starts: live buffers reset cleanly and liveTurnSeq increments, while
  // legacy cumulative `text` still retains history for SubagentPreview.
  s = dispatch(s, [
    { kind: "tool_progress", tool: { id: "sub-1", name: SUBAGENT_PROGRESS_TEXT, output: "文件树已拿到。", readOnly: true } },
  ]);
  sp = toolById(s, "sub-1").subagentProgress!;
  eq(sp.liveText, "文件树已拿到。", "turn 2 text delta resets liveText without turn 1 bleed");
  eq(sp.liveReasoning, "", "turn 2 text delta resets stale turn 1 liveReasoning");
  eq(sp.liveTurnSettled, false, "turn 2 clears settled flag");
  eq(sp.liveTurnSeq, 1, "turn 2 bumps liveTurnSeq");
  ok(sp.text.includes("仓库主页已抓到。") && sp.text.includes("文件树已拿到。"), "legacy cumulative preview text kept intact");

  // Reasoning after text (without an intervening tool) also starts a new turn.
  s = dispatch(s, [
    { kind: "tool_progress", tool: { id: "sub-1", name: SUBAGENT_PROGRESS_REASONING, output: "第三轮思考", readOnly: true } },
  ]);
  sp = toolById(s, "sub-1").subagentProgress!;
  eq(sp.liveReasoning, "第三轮思考", "reasoning after text resets per-turn buffer for new turn");
  eq(sp.liveText, "", "reasoning after text clears previous turn liveText");
  eq(sp.liveTurnSeq, 2, "turn 3 bumps liveTurnSeq");

  // Terminal clears live buffers.
  s = dispatch(s, [
    { kind: "tool_progress", tool: { id: "sub-1", name: SUBAGENT_PROGRESS_STATUS, output: "completed", readOnly: true, durationMs: 2500 } },
  ]);
  sp = toolById(s, "sub-1").subagentProgress!;
  eq(sp.liveReasoning, undefined, "terminal status clears liveReasoning");
  eq(sp.liveText, undefined, "terminal status clears liveText");
  eq(sp.liveTurnSettled, undefined, "terminal status clears liveTurnSettled");
}

// ---------------------------------------------------------------------------
// 2. Pure synthesizer: overlay, dedup, tail-trim, and followedByTool guard
// ---------------------------------------------------------------------------
process.stdout.write("2. Synthesizer: resolveSubagentLiveStream & appendSubagentLiveItem\n");
{
  const makeProgress = (over: Partial<SubagentProgress> = {}): SubagentProgress => ({
    phase: "responding",
    reasoning: "",
    text: "",
    notice: "",
    lastActivityAt: 11_000,
    truncated: false,
    startedAt: 10_000,
    ref: "sa_1928",
    ...over,
  });

  // Legacy static fixture (only reasoning/text, no live* fields) yields undefined.
  eq(
    resolveSubagentLiveStream([], makeProgress({ reasoning: "旧字段", text: "旧文本" }), true, "subagent-dock"),
    undefined,
    "legacy static fixture without live* fields yields no live overlay",
  );

  // Pre-snapshot streaming while status is still "running" (50ms delta beat 250ms status):
  const earlyReasoning = resolveSubagentLiveStream(
    [],
    makeProgress({ phase: "running", liveReasoning: "先读 README" }),
    true,
    "subagent-dock",
  );
  ok(earlyReasoning !== undefined, "pre-snapshot reasoning delta produces live stream immediately");
  eq(earlyReasoning?.reasoning, "先读 README", "live stream carries reasoning text");
  eq(earlyReasoning?.reasoningComplete, false, "running phase with reasoning-only stays reasoningComplete=false");

  // Once text arrives, reasoningComplete flips true even before status debounces.
  const midText = resolveSubagentLiveStream(
    [],
    makeProgress({ phase: "reasoning", liveReasoning: "先读 README", liveText: "仓库主页已抓到。" }),
    true,
    "subagent-dock",
  );
  eq(midText?.reasoningComplete, true, "first answer text marks reasoningComplete=true immediately");
  eq(midText?.text, "仓库主页已抓到。", "live stream carries incremental text");

  // Dedup: settled turn 1 persisted on disk (followed by a tool card) must NOT duplicate.
  const persistedTurn1: Item[] = [
    { kind: "user", id: "u-1", text: "去调研" },
    { kind: "assistant", id: "a-1", text: "仓库主页已抓到。", reasoning: "先读 README", streaming: false, reasoningComplete: true },
    { kind: "tool", id: "t-1", name: "read_file", args: "{}", readOnly: true, status: "done" },
  ];
  eq(
    resolveSubagentLiveStream(
      persistedTurn1,
      makeProgress({ phase: "tool", liveReasoning: "先读 README", liveText: "仓库主页已抓到。", liveTurnSettled: true }),
      true,
      "subagent-dock",
    ),
    undefined,
    "dual-fail dedup: persisted turn 1 is suppressed once autosave lands on disk",
  );

  // Dual-fail guard: Turn 2 opening delta that happens to match Turn 1's suffix
  // MUST NOT be falsely suppressed when Turn 1 is followed by a tool call.
  const turn2SameSuffix = resolveSubagentLiveStream(
    persistedTurn1,
    makeProgress({ phase: "responding", liveText: "抓到。", liveTurnSeq: 1, liveTurnSettled: false }),
    true,
    "subagent-dock",
  );
  ok(turn2SameSuffix !== undefined && turn2SameSuffix.text === "抓到。",
    "dual-fail guard: followedByTool prevents turn 1 from shadowing turn 2 opening delta");

  // 8 KiB tail-trimmed liveText still deduplicates against full persisted text.
  const fullPersisted = `${"前文".repeat(3000)}尾部稳定锚点文本足够超过三十二个字符用于验证去重逻辑生效`;
  const trimmedTail = "尾部稳定锚点文本足够超过三十二个字符用于验证去重逻辑生效";
  const persistedLong: Item[] = [
    { kind: "assistant", id: "a-long", text: fullPersisted, reasoning: "", streaming: false, reasoningComplete: true },
  ];
  eq(
    resolveSubagentLiveStream(
      persistedLong,
      makeProgress({ phase: "tool", liveText: trimmedTail, liveTurnSettled: true }),
      true,
      "subagent-dock",
    ),
    undefined,
    "8 KiB tail-trimmed liveText deduplicates against full persisted assistant text",
  );

  // Terminal/not-running never produces a live overlay.
  eq(
    resolveSubagentLiveStream([], makeProgress({ phase: "completed", liveText: "残留" }), false, "subagent-dock"),
    undefined,
    "ended entry never emits live stream",
  );

  // appendSubagentLiveItem returns baseItems unchanged when liveId is undefined.
  eq(appendSubagentLiveItem(persistedTurn1, undefined, false), persistedTurn1, "appendSubagentLiveItem preserves identity when no live stream");
  const appended = appendSubagentLiveItem(persistedTurn1, "subagent-dock-live-1", true);
  eq(appended.length, persistedTurn1.length + 1, "appendSubagentLiveItem appends one placeholder assistant item");
  eq(appended[appended.length - 1]?.kind, "assistant", "appended item is an assistant item");
}

// ---------------------------------------------------------------------------
// 3. DOM: SubagentsDockPanel detail view streams incrementally before & between polls
// ---------------------------------------------------------------------------
process.stdout.write("3. DOM: SubagentsDockPanel detail streams incrementally\n");
{
  setDockLivePollMsForTests(600_000); // park polling so every visible text update MUST come from live deltas
  const restorePoll = () => setDockLivePollMsForTests(2000);
  let readPayload: HistoryMessage[] = [];
  const onReadSubagent = async () => readPayload;

  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);

  const renderWithProgress = async (progress: SubagentProgress, running = true) => {
    const card = subagentTool({
      status: running ? "running" : "done",
      subagentProgress: progress,
    });
    await act(async () => {
      root.render(createElement(LocaleProvider, null, createElement(SubagentsDockPanel, {
        directory: buildSubagentDirectory([card]),
        detailEnabled: true,
        sessionPath: "parent.jsonl",
        onReadSubagent,
      })));
    });
  };

  try {
    // Mount with first incremental delta before any on-disk snapshot exists.
    await renderWithProgress({
      phase: "responding",
      reasoning: "",
      text: "仓库主页已抓到。",
      notice: "",
      lastActivityAt: 11_000,
      truncated: false,
      startedAt: 10_000,
      ref: "sa_1928",
      liveText: "仓库主页已抓到。",
      liveTurnSeq: 0,
      liveTurnSettled: false,
    });
    await flush();
    await act(async () => {
      (container.querySelector(".subagents-panel__row") as HTMLButtonElement).click();
    });

    const sawChunk1 = await waitForText(container, "仓库主页已抓到。");
    ok(sawChunk1, "dock detail renders chunk 1 live before first disk snapshot");
    eq((container.querySelector(".subagents-panel__live") as HTMLElement)?.getAttribute("data-subagents-live-state"), "ready",
      "dock detail flips to ready as soon as streaming deltas arrive");

    // Second incremental delta arrives (poll is parked at 600s, so readPayload is still empty).
    await renderWithProgress({
      phase: "responding",
      reasoning: "",
      text: "仓库主页已抓到。接下来获取完整文件树。",
      notice: "",
      lastActivityAt: 11_050,
      truncated: false,
      startedAt: 10_000,
      ref: "sa_1928",
      liveText: "仓库主页已抓到。接下来获取完整文件树。",
      liveTurnSeq: 0,
      liveTurnSettled: false,
    });
    const sawChunk2 = await waitForText(container, "接下来获取完整文件树。");
    ok(sawChunk2, "dock detail advances incrementally on chunk 2 without waiting for 2s poll");

    // Child finishes: running -> ended triggers one final read and settles cleanly.
    readPayload = [
      { role: "user", content: "去调研" },
      { role: "assistant", content: "仓库主页已抓到。接下来获取完整文件树。最终结论完成。" },
    ] as HistoryMessage[];
    await renderWithProgress({
      phase: "completed",
      reasoning: "",
      text: "仓库主页已抓到。接下来获取完整文件树。",
      notice: "",
      lastActivityAt: 12_000,
      truncated: false,
      startedAt: 10_000,
      durationMs: 2000,
      ref: "sa_1928",
    }, false);
    const sawFinal = await waitForText(container, "最终结论完成。");
    ok(sawFinal, "ended transition loads final persisted transcript cleanly");
  } finally {
    await act(async () => { root.unmount(); });
    container.remove();
    restorePoll();
  }
}

// ---------------------------------------------------------------------------
// 4. DOM: SubagentReplaySurface streams incrementally when liveProgress updates
// ---------------------------------------------------------------------------
process.stdout.write("4. DOM: SubagentReplaySurface streams incrementally\n");
{
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  const onReadSubagent = async (): Promise<HistoryMessage[]> => [
    { role: "user", content: "调研任务" },
    { role: "assistant", content: "第一轮已完成。" },
  ] as HistoryMessage[];

  try {
    const baseProgress: SubagentProgress = {
      phase: "responding",
      reasoning: "",
      text: "第一轮已完成。第二轮增量A",
      notice: "",
      lastActivityAt: 12_000,
      truncated: false,
      startedAt: 10_000,
      ref: "sa_replay",
      liveText: "第二轮增量A",
      liveTurnSeq: 1,
      liveTurnSettled: false,
    };
    await act(async () => {
      root.render(createElement(LocaleProvider, null, createElement(SubagentReplaySurface, {
        target: { sessionPath: "parent.jsonl", ref: "sa_replay", title: "回放测试", running: true },
        liveProgress: baseProgress,
        onReadSubagent,
        onClose: () => {},
      })));
    });
    ok(await waitForText(container, "第一轮已完成。"), "replay surface renders persisted turn 1");
    ok(await waitForText(container, "第二轮增量A"), "replay surface renders live turn 2 delta A");

    await act(async () => {
      root.render(createElement(LocaleProvider, null, createElement(SubagentReplaySurface, {
        target: { sessionPath: "parent.jsonl", ref: "sa_replay", title: "回放测试", running: true },
        liveProgress: { ...baseProgress, liveText: "第二轮增量A→增量B" },
        onReadSubagent,
        onClose: () => {},
      })));
    });
    ok(await waitForText(container, "第二轮增量A→增量B"), "replay surface advances incrementally to delta B");
    const fullText = container.textContent ?? "";
    eq(fullText.split("第一轮已完成。").length - 1, 1, "dual-fail: persisted turn 1 is rendered exactly once (never duplicated)");
  } finally {
    await act(async () => { root.unmount(); });
    container.remove();
  }
}

// ---------------------------------------------------------------------------
// 5. Dual-fail wiring guards across Go & frontend sources
// ---------------------------------------------------------------------------
process.stdout.write("5. Dual-fail wiring guards\n");
{
  const testDir = dirname(fileURLToPath(import.meta.url));
  const repoRoot = resolve(testDir, "../../../..");
  const read = (rel: string) => readFileSync(resolve(repoRoot, rel), "utf-8");

  const goProgress = read("internal/agent/subagent_progress.go");
  ok(goProgress.includes("subagentProgressDeltaWindow"), "Go: subagentProgressDeltaWindow defined");
  ok(goProgress.includes("m.clock.Now().Add(subagentProgressDeltaWindow)"), "Go: deltaEvent schedules on fast delta window");

  const dockSrc = read("desktop/frontend/src/components/SubagentsDockPanel.tsx");
  ok(dockSrc.includes("resolveSubagentLiveStream") && dockSrc.includes("live={liveStream}"), "DockPanel: wires live={liveStream} into LazyTranscript");

  const replaySrc = read("desktop/frontend/src/components/SubagentReplaySurface.tsx");
  ok(replaySrc.includes("resolveSubagentLiveStream") && replaySrc.includes("live={liveStream}"), "ReplaySurface: wires live={liveStream} into LazyTranscript");

  const appSrc = read("desktop/frontend/src/App.tsx");
  ok(
    appSrc.includes("liveProgress={activeReplayTab.liveProgress}") &&
      appSrc.includes("resolveSubagentReplayLiveProgress(") &&
      appSrc.includes("replayDirectoryEntry?.item.subagentProgress"),
    "App.tsx: forwards liveProgress to the replay tab through the thin adapter (tl1953 r2 re-pin)",
  );
}

process.stdout.write(`\ntl1928 subagent live stream: ${passed} passed, ${failed} failed\n`);
process.exit(failed === 0 ? 0 : 1);
