// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl1928-subagent-live-three-surfaces.test.tsx
//
// tl1928 live3 acceptance matrix — three surfaces × {incremental streaming, real-time TPS, fold behavior}
// + ≥1500-char plain-text streaming sample across all 3 surfaces + per-surface dual-fail guards:
//   Surface ①: Conversation ToolCard + ProcessFoldHeader (collapsed & expanded)
//   Surface ②: Right-dock SubagentsDockPanel (ListSubagentsByParent wire enrichment + inline row & split detail)
//   Surface ③: Composer CapsuleIndicator (running rows + live detail view + pre-snapshot openability + polling)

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
globalThis.SVGElement = dom.window.SVGElement;
globalThis.Element = dom.window.Element;
globalThis.Node = dom.window.Node;
globalThis.Range = dom.window.Range;
globalThis.Event = dom.window.Event;
globalThis.CustomEvent = dom.window.CustomEvent;
globalThis.MouseEvent = dom.window.MouseEvent;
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
const { applyLabFlags } = await import("../lib/labFlags");
const { hydrateSessionExperience } = await import("../lib/sessionExperience");
const {
  buildSubagentDirectory,
  registryRunningEntries,
  enrichRunningSubagentsWithLiveProgress,
} = await import("../lib/subagentDirectory");
const { ToolCard } = await import("../components/ToolCard");
const { ProcessFoldHeader } = await import("../components/ProcessFoldHeader");
const { SubagentsDockPanel, setDockLivePollMsForTests } = await import("../components/SubagentsDockPanel");
const { CapsuleIndicator, setCapsuleLivePollMsForTests } = await import("../components/CapsulePanel");
const { LocaleProvider } = await import("../lib/i18n");
const { createRoot } = await import("react-dom/client");
const { act } = await import("react");

import type { Item, State } from "../lib/useController";
import type { HistoryMessage, SubagentArtifactView, WireEvent } from "../lib/types";
import type { SegmentModel } from "../lib/transcriptRows";

type ToolItem = Extract<Item, { kind: "tool" }>;

function dispatch(s: State, events: WireEvent[]): State {
  return events.reduce((acc, ev) => reducer(acc, { type: "event", e: ev }), s);
}

function toolById(s: State, id: string): ToolItem {
  const found = s.items.find((it): it is ToolItem => it.kind === "tool" && it.id === id);
  if (!found) throw new Error(`missing tool card ${id}`);
  return found;
}

const flush = async (ms = 20) => {
  await act(async () => {
    await new Promise((r) => setTimeout(r, ms));
  });
};

async function waitFor(predicate: () => boolean, rounds = 40, stepMs = 15): Promise<boolean> {
  for (let i = 0; i < rounds; i += 1) {
    if (predicate()) return true;
    await flush(stepMs);
  }
  return predicate();
}

// Construct a deterministic ≥1500-char plain-text stream split into 6 chunks
// so all three surfaces can be verified chunk-by-chunk end-to-end.
const LONG_STREAM_CHUNKS: readonly string[] = [
  "【第一段·背景盘点】本次子代理流式输出专项验证构造超过一千五百字的连续纯文本流，用来模拟模型在不调用外部工具时的长文生成场景。过去三处入口只等落盘轮询或未接内存态进度通道，导致用户在漫长的生成窗口内看到空白或静态占位，无法判断子代理究竟是在稳定产出还是已经卡死。".repeat(2),
  "\n【第二段·事件层节奏】Go 侧 subagentProgressMerger 已将内容增量与相位防抖拆窗：文本与思考 delta 走 50ms 窗口逐段刷出，相位变更保留 250ms 防抖避免闪烁，同时 progressRateSampler 在 3 秒滑动窗口内按双密度估算实时吞吐并通过状态心跳携带 tokensPerSec。".repeat(2),
  "\n【第三段·内存态复用】前端不再造第二套流式机制，而是在 useController 的唯一 wire 事件入口把所有 reasonix.subagent.* 增量同步写入卡片与 tab 级 subagentLiveProgress 映射表，统一由 subagentLiveStream.ts 提供 resolveSubagentLiveStream、lookupSubagentLiveProgress 与 formatSubagentTps。".repeat(2),
  "\n【第四段·对话流工具卡】对话流中的 task、read_only_task、explore、research、review 等子代理工具卡与折叠区共享这份内存态：展开态通过 SubagentPreview 实时追加并自动贴底跟随；折叠态在 ProcessFoldHeader 呈现实时吞吐与最新尾行摘要，避免用户反复展开确认进度。".repeat(2),
  "\n【第五段·右侧任务面板】右侧任务与子代理面板合并了转录卡、ListSubagentsByParent 落盘列表与注册表快照，现在通过 enrichRunningSubagentsWithLiveProgress 补齐 wire 内存态：即便只有 sidecar 运行中条目，行状态、默认行内展开区与详情页都能即时看到逐段流式内容与实时 tok/s。".repeat(2),
  "\n【第六段·输入框胶囊入口】输入框底部任务与子代理胶囊同样接入同一份 subagentLiveProgress：运行中行显示实时吞吐与尾行流式预览，首快照尚未落盘的运行中子代理也能直接点开详情页，经 Transcript 原生 live 通道与 2 秒自动落盘跟进完成无闪烁平滑衔接。".repeat(2) + "收尾标记#TL1928-LONG-END。",
];
const FULL_LONG_TEXT = LONG_STREAM_CHUNKS.join("");
ok(FULL_LONG_TEXT.length >= 1500, `long plain-text sample length >= 1500 chars (actual=${FULL_LONG_TEXT.length})`);

// ---------------------------------------------------------------------------
// 0. Reducer: cardless ListSubagentsByParent wire events & all subagent tools
// ---------------------------------------------------------------------------
process.stdout.write("\n0. Reducer: cardless wire liveProgress map & all subagent tools\n");
{
  // Cardless wire stream (e.g. workflow child or post-hydrate persisted entry):
  // no tool_dispatch card in s.items, yet subagentLiveProgress captures every
  // 50ms delta + TPS indexed by both callId and ref:<ref>.
  let s = dispatch(initialState, [
    { kind: "tool_progress", tool: { id: "wf-call-1", name: SUBAGENT_PROGRESS_STATUS, output: "responding", readOnly: true, tokensPerSec: 48, subagentRef: "sa_cardless_1" } },
    { kind: "tool_progress", tool: { id: "wf-call-1", name: SUBAGENT_PROGRESS_TEXT, output: LONG_STREAM_CHUNKS[0], readOnly: true, subagentRef: "sa_cardless_1" } },
  ]);
  eq(s.items.length, 0, "cardless wire progress never injects ghost cards into transcript items");
  eq(s.subagentLiveProgress?.["wf-call-1"]?.liveText, LONG_STREAM_CHUNKS[0], "cardless wire progress stored under callId");
  eq(s.subagentLiveProgress?.["ref:sa_cardless_1"]?.tokensPerSec, 48, "cardless wire progress stored under ref:<ref> with live TPS");

  // Built-in named subagent profile tools (explore/review/run_skill) now initialize subagentProgress.
  s = dispatch(s, [
    { kind: "tool_dispatch", tool: { id: "exp-1", name: "explore", args: '{"prompt":"scan repo"}', readOnly: true } },
    { kind: "tool_progress", tool: { id: "exp-1", name: SUBAGENT_PROGRESS_STATUS, output: "responding", readOnly: true, tokensPerSec: 52, subagentRef: "sa_exp_1" } },
    { kind: "tool_progress", tool: { id: "exp-1", name: SUBAGENT_PROGRESS_TEXT, output: "explore live chunk", readOnly: true } },
  ]);
  eq(toolById(s, "exp-1").subagentProgress?.liveText, "explore live chunk", "explore tool card receives live streaming text");
  eq(toolById(s, "exp-1").subagentProgress?.tokensPerSec, 52, "explore tool card receives live TPS");
}

// ---------------------------------------------------------------------------
// 1. Surface ①: Conversation ToolCard + ProcessFoldHeader (collapsed & expanded)
// ---------------------------------------------------------------------------
process.stdout.write("\n1. Surface ①: ToolCard + ProcessFoldHeader (streaming / TPS / fold)\n");
{
  applyLabFlags({ subagentTps: true });
  hydrateSessionExperience("standard");

  const host = document.createElement("div");
  document.body.appendChild(host);
  const root = createRoot(host);

  let s = dispatch(initialState, [
    { kind: "tool_dispatch", tool: { id: "task-long-1", name: "task", args: '{"description":"长文流式样本"}', readOnly: true } },
    { kind: "tool_progress", tool: { id: "task-long-1", name: SUBAGENT_PROGRESS_STATUS, output: "reasoning", readOnly: true, tokensPerSec: 48, subagentRef: "sa_long_1" } },
    { kind: "tool_progress", tool: { id: "task-long-1", name: SUBAGENT_PROGRESS_REASONING, output: "先规划六段输出结构", readOnly: true } },
    { kind: "tool_progress", tool: { id: "task-long-1", name: SUBAGENT_PROGRESS_STATUS, output: "responding", readOnly: true, tokensPerSec: 48, subagentRef: "sa_long_1" } },
    { kind: "tool_progress", tool: { id: "task-long-1", name: SUBAGENT_PROGRESS_TEXT, output: LONG_STREAM_CHUNKS[0], readOnly: true } },
  ]);

  const renderTool = async (item: ToolItem) => {
    await act(async () => {
      root.render(createElement(LocaleProvider, null, createElement(ToolCard, { item })));
    });
  };

  await renderTool(toolById(s, "task-long-1"));
  ok(await waitFor(() => Boolean(host.querySelector('[data-subagent-live-text="true"]'))), "① ToolCard mounts live text preview immediately on chunk 1");
  ok((host.querySelector(".tool__subagent-chip")?.textContent ?? "").includes("~48 tok/s"), "① ToolCard chip shows live ~48 tok/s");
  ok((host.querySelector('[data-subagent-live-text="true"]')?.textContent ?? "").includes("【第一段·背景盘点】"), "① ToolCard shows chunk 1 text");

  // Stream remaining chunks 2..6 (≥1500 chars total) with TPS update 48 -> 64.
  for (let i = 1; i < LONG_STREAM_CHUNKS.length; i += 1) {
    s = dispatch(s, [
      { kind: "tool_progress", tool: { id: "task-long-1", name: SUBAGENT_PROGRESS_STATUS, output: "responding", readOnly: true, tokensPerSec: 64, subagentRef: "sa_long_1" } },
      { kind: "tool_progress", tool: { id: "task-long-1", name: SUBAGENT_PROGRESS_TEXT, output: LONG_STREAM_CHUNKS[i], readOnly: true } },
    ]);
    await renderTool(toolById(s, "task-long-1"));
  }
  const toolText = host.querySelector('[data-subagent-live-text="true"] pre')?.textContent ?? "";
  eq(toolText.length, FULL_LONG_TEXT.length, `① ToolCard streamed full >=1500-char text incrementally (${toolText.length} chars)`);
  ok(toolText.includes("#TL1928-LONG-END"), "① ToolCard displays final chunk marker");
  ok((host.querySelector(".tool__subagent-chip")?.textContent ?? "").includes("~64 tok/s"), "① ToolCard chip updates to live ~64 tok/s");

  // Collapse ToolCard via header button -> body unmounts, chip keeps live TPS; re-expand restores body.
  await act(async () => {
    host.querySelector<HTMLButtonElement>(".tool__head")?.click();
  });
  eq(host.querySelector('[data-subagent-live-text="true"]'), null, "① ToolCard manual collapse hides preview body");
  ok((host.querySelector(".tool__subagent-chip")?.textContent ?? "").includes("~64 tok/s"), "① ToolCard collapsed head still displays live ~64 tok/s");
  await act(async () => {
    host.querySelector<HTMLButtonElement>(".tool__head")?.click();
  });
  ok(Boolean(host.querySelector('[data-subagent-live-text="true"]')), "① ToolCard manual re-expand restores live stream body");

  // Concise mode: manual expand of ToolCard still reveals live reasoning & text.
  hydrateSessionExperience("concise");
  await renderTool(toolById(s, "task-long-1"));
  ok(Boolean(host.querySelector('[data-subagent-live-text="true"]')), "① ToolCard in concise mode keeps manually expanded live stream visible");

  // Fold header (ProcessFoldHeader): concise collapsed shows live tail + TPS; standard collapsed shows TPS without [data-live-status].
  const makeSegment = (item: ToolItem): SegmentModel => ({
    key: "seg-long-1",
    processItems: [item],
    outsideItems: [],
    displayItems: [item],
    hasOutsideContent: false,
    foldActive: true,
    hasRunningWork: true,
    durationMs: 4000,
    labelStyle: "full",
    turnActive: true,
  });

  const foldHost = document.createElement("div");
  document.body.appendChild(foldHost);
  const foldRoot = createRoot(foldHost);

  hydrateSessionExperience("concise");
  await act(async () => {
    foldRoot.render(createElement(LocaleProvider, null, createElement(ProcessFoldHeader, {
      segment: makeSegment(toolById(s, "task-long-1")),
      open: false,
      onToggle: () => {},
    })));
  });
  ok((foldHost.querySelector(".turn-collapse__live-action")?.textContent ?? "").includes("~64 tok/s"), "① ProcessFoldHeader (concise collapsed) shows live ~64 tok/s");
  ok((foldHost.querySelector('[data-subagent-fold-live="true"]')?.textContent ?? "").includes("#TL1928-LONG-END"), "① ProcessFoldHeader (concise collapsed) shows streaming tail excerpt");

  hydrateSessionExperience("standard");
  await act(async () => {
    foldRoot.render(createElement(LocaleProvider, null, createElement(ProcessFoldHeader, {
      segment: makeSegment(toolById(s, "task-long-1")),
      open: false,
      onToggle: () => {},
    })));
  });
  eq(foldHost.querySelector("[data-live-status]"), null, "① ProcessFoldHeader (standard collapsed) preserves tl1141 contract (no [data-live-status])");
  ok((foldHost.querySelector(".turn-collapse__label")?.textContent ?? "").includes("~64 tok/s"), "① ProcessFoldHeader (standard collapsed) surfaces live ~64 tok/s on fold header label");

  // Dual-fail ①: without subagentProgress on item, ToolCard shows neither live text nor tok/s.
  const bareItem: ToolItem = { ...toolById(s, "task-long-1"), subagentProgress: undefined };
  await renderTool(bareItem);
  eq(host.querySelector('[data-subagent-live-text="true"]'), null, "① dual-fail: without subagentProgress ToolCard renders no live stream");
  eq(host.querySelector(".tool__subagent-chip"), null, "① dual-fail: without subagentProgress ToolCard renders no TPS chip");

  await act(async () => {
    foldRoot.unmount();
    root.unmount();
  });
  foldHost.remove();
  host.remove();
}

// ---------------------------------------------------------------------------
// 2. Surface ②: Right-dock SubagentsDockPanel (ListSubagentsByParent + wire live)
// ---------------------------------------------------------------------------
process.stdout.write("\n2. Surface ②: SubagentsDockPanel (ListSubagentsByParent wire enrichment / TPS / fold)\n");
{
  applyLabFlags({ subagentTps: true });
  setDockLivePollMsForTests(50_000);

  // Build wire-only live progress (no transcript card in directory!) for a
  // ListSubagentsByParent running artifact.
  const persistedView: SubagentArtifactView = {
    ref: "sa_dock_long",
    createdAt: Date.now() - 10_000,
    updatedAt: Date.now() - 1_000,
    status: "running",
    kind: "task",
    name: "task",
    description: "右侧面板长文子代理",
    parentToolCallId: "dock-call-1",
    hasTranscript: false,
    pendingMail: 0,
  };

  let s = dispatch(initialState, [
    { kind: "tool_progress", tool: { id: "dock-call-1", name: SUBAGENT_PROGRESS_STATUS, output: "responding", readOnly: true, tokensPerSec: 48, subagentRef: "sa_dock_long" } },
    { kind: "tool_progress", tool: { id: "dock-call-1", name: SUBAGENT_PROGRESS_TEXT, output: LONG_STREAM_CHUNKS[0], readOnly: true, subagentRef: "sa_dock_long" } },
  ]);

  // Verify registryRunningEntries also preserves background JobView.tps.
  const bgReg = registryRunningEntries({
    jobs: [{ id: "job-tps-1", kind: "task", label: "后台吞吐任务", status: "running", startedAt: Date.now() - 4_000, tps: 37 }],
  }, "tab-1");
  eq(bgReg[0]?.tps, 37, "② registryRunningEntries preserves background JobView.tps");

  // 2A. Default plan-C mode (detailEnabled=false): collapsed row shows live TPS,
  // expanding row inline streams all ≥1500 chars incrementally from liveProgressByKey!
  const hostC = document.createElement("div");
  document.body.appendChild(hostC);
  const rootC = createRoot(hostC);

  const renderDockC = async (liveMap: State["subagentLiveProgress"]) => {
    await act(async () => {
      rootC.render(createElement(LocaleProvider, null, createElement(SubagentsDockPanel, {
        directory: buildSubagentDirectory([]),
        detailEnabled: false,
        sessionPath: "C:/session.jsonl",
        onListPersisted: async () => [persistedView],
        liveProgressByKey: liveMap,
      })));
    });
  };

  await renderDockC(s.subagentLiveProgress);
  ok(await waitFor(() => (hostC.textContent ?? "").includes("右侧面板长文子代理")), "② ListSubagentsByParent running row renders");
  eq(hostC.querySelector('[data-subagents-row-live="true"]'), null, "② default folded row hides inline live stream until expanded");
  ok((hostC.querySelector(".subagents-panel__row-status")?.textContent ?? "").includes("~48 tok/s"), "② collapsed ListSubagentsByParent row displays live ~48 tok/s");

  // Expand inline row fold -> chunk 1 streams immediately.
  await act(async () => {
    hostC.querySelector<HTMLButtonElement>(".subagents-panel__row")?.click();
  });
  ok(Boolean(hostC.querySelector('[data-subagents-row-live="true"]')), "② expanding row mounts inline live stream block");
  ok((hostC.querySelector('[data-subagent-row-detail-tps="true"]')?.textContent ?? "").includes("~48 tok/s"), "② inline expanded meta displays live ~48 tok/s");
  ok((hostC.querySelector('[data-subagents-row-live-text="true"]')?.textContent ?? "").includes("【第一段·背景盘点】"), "② inline row shows chunk 1");

  // Stream chunks 2..6 (≥1500 chars) + TPS 48 -> 64.
  for (let i = 1; i < LONG_STREAM_CHUNKS.length; i += 1) {
    s = dispatch(s, [
      { kind: "tool_progress", tool: { id: "dock-call-1", name: SUBAGENT_PROGRESS_STATUS, output: "responding", readOnly: true, tokensPerSec: 64, subagentRef: "sa_dock_long" } },
      { kind: "tool_progress", tool: { id: "dock-call-1", name: SUBAGENT_PROGRESS_TEXT, output: LONG_STREAM_CHUNKS[i], readOnly: true, subagentRef: "sa_dock_long" } },
    ]);
    await renderDockC(s.subagentLiveProgress);
  }
  const inlineText = hostC.querySelector('[data-subagents-row-live-text="true"] pre')?.textContent ?? "";
  eq(inlineText.length, FULL_LONG_TEXT.length, `② dock inline row streamed full >=1500-char text (${inlineText.length} chars)`);
  ok(inlineText.includes("#TL1928-LONG-END"), "② dock inline row contains final chunk marker");
  ok((hostC.querySelector(".subagents-panel__row-status")?.textContent ?? "").includes("~64 tok/s"), "② dock row updates to live ~64 tok/s");

  // Re-collapse row fold cleanly hides inline stream while keeping row TPS.
  await act(async () => {
    hostC.querySelector<HTMLButtonElement>(".subagents-panel__row")?.click();
  });
  eq(hostC.querySelector('[data-subagents-row-live="true"]'), null, "② re-collapsing row hides inline live stream");

  // 2B. Split detail view (detailEnabled=true): ListSubagentsByParent row with
  // pending on-disk transcript streams full ≥1500 chars live inside Transcript + shows detail TPS.
  const hostA = document.createElement("div");
  document.body.appendChild(hostA);
  const rootA = createRoot(hostA);
  await act(async () => {
    rootA.render(createElement(LocaleProvider, null, createElement(SubagentsDockPanel, {
      directory: buildSubagentDirectory([]),
      detailEnabled: true,
      sessionPath: "C:/session.jsonl",
      onListPersisted: async () => [persistedView],
      onReadSubagent: async () => { throw new Error('subagent transcript "sa_dock_long" has not been saved yet'); },
      liveProgressByKey: s.subagentLiveProgress,
    })));
  });
  ok(await waitFor(() => Boolean(hostA.querySelector(".subagents-panel__row"))), "② split list renders ListSubagentsByParent row");
  await act(async () => {
    hostA.querySelector<HTMLButtonElement>(".subagents-panel__row")?.click();
  });
  ok(await waitFor(() => (hostA.textContent ?? "").includes("#TL1928-LONG-END")), "② split detail view streams >=1500-char text for ListSubagentsByParent row before disk snapshot");
  ok((hostA.querySelector("[data-subagent-detail-tps]")?.textContent ?? "").includes("~64 tok/s"), "② split detail meta displays live ~64 tok/s");

  // Dual-fail ②: omitting liveProgressByKey on a ListSubagentsByParent-only row
  // leaves no live stream and no TPS (proving wire enrichment is load-bearing).
  const unenriched = enrichRunningSubagentsWithLiveProgress(
    [{
      item: { kind: "tool", id: "persisted:sa_dock_long", name: "task", args: "", readOnly: true, status: "running" },
      running: true,
      status: "running",
      ref: "sa_dock_long",
      callId: "dock-call-1",
    }],
    undefined,
  );
  eq(unenriched[0]?.item.subagentProgress, undefined, "② dual-fail: without liveProgressByKey persisted row has no subagentProgress");
  eq(unenriched[0]?.tps, undefined, "② dual-fail: without liveProgressByKey persisted row has no live TPS");

  await act(async () => {
    rootC.unmount();
    rootA.unmount();
  });
  hostC.remove();
  hostA.remove();
  setDockLivePollMsForTests(2000);
}

// ---------------------------------------------------------------------------
// 3. Surface ③: Composer CapsuleIndicator (rows + detail + pre-snapshot + fold)
// ---------------------------------------------------------------------------
process.stdout.write("\n3. Surface ③: CapsuleIndicator (streaming / TPS / pre-snapshot / fold)\n");
{
  applyLabFlags({ subagentTps: true });
  setCapsuleLivePollMsForTests(60);

  const runningArtifact: SubagentArtifactView = {
    ref: "sa_cap_long",
    createdAt: Date.now() - 8_000,
    updatedAt: Date.now() - 1_000,
    status: "running",
    kind: "task",
    name: "task",
    description: "胶囊长文子代理",
    parentToolCallId: "cap-call-1",
    hasTranscript: false, // Pre-first-snapshot on disk!
    pendingMail: 0,
  };
  const endedArtifact: SubagentArtifactView = {
    ref: "sa_cap_ended",
    createdAt: Date.now() - 30_000,
    updatedAt: Date.now() - 20_000,
    status: "completed",
    kind: "task",
    name: "task",
    description: "历史已完成子代理",
    hasTranscript: true,
    pendingMail: 0,
  };

  let s = dispatch(initialState, [
    { kind: "tool_progress", tool: { id: "cap-call-1", name: SUBAGENT_PROGRESS_STATUS, output: "responding", readOnly: true, tokensPerSec: 48, subagentRef: "sa_cap_long" } },
    { kind: "tool_progress", tool: { id: "cap-call-1", name: SUBAGENT_PROGRESS_TEXT, output: LONG_STREAM_CHUNKS[0], readOnly: true, subagentRef: "sa_cap_long" } },
  ]);

  let readAttempts = 0;
  let diskMessages: HistoryMessage[] | null = null;
  const onReadSubagent = async () => {
    readAttempts += 1;
    if (diskMessages === null) {
      throw new Error('subagent transcript "sa_cap_long" has not been saved yet');
    }
    return diskMessages;
  };

  const host = document.createElement("div");
  document.body.appendChild(host);
  const root = createRoot(host);

  const renderCapsule = async (liveMap: State["subagentLiveProgress"]) => {
    await act(async () => {
      root.render(createElement(LocaleProvider, null, createElement(CapsuleIndicator, {
        jobs: [{ id: "bg-job-1", kind: "task", label: "后台吞吐任务", status: "running", startedAt: Date.now() - 5_000, tps: 33 }],
        subagents: [{ tabId: "", title: "", ref: "sa_cap_long", name: "task", description: "胶囊长文子代理", startedAt: Date.now() - 8_000, parentToolCallId: "cap-call-1" }],
        subagentProgress: liveMap,
        sessionPath: "C:/session.jsonl",
        onListSubagents: async () => [runningArtifact, endedArtifact],
        onReadSubagent,
      })));
    });
  };

  await renderCapsule(s.subagentLiveProgress);
  await act(async () => {
    host.querySelector<HTMLButtonElement>(".capsule__trigger")?.click();
  });
  ok(await waitFor(() => Boolean(document.querySelector('[data-capsule-running-id="sa_cap_long"]'))), "③ Capsule opens and renders running subagent artifact row");

  // Ended directory starts collapsed while running live rows stay expanded.
  eq(document.querySelector('[data-capsule-group="ended"]')?.getAttribute("data-capsule-ended-expanded"), "false", "③ Capsule ended fold starts collapsed while running rows stay open");
  ok((document.querySelector('[data-capsule-job-id="bg-job-1"] .capsule-panel__elapsed')?.textContent ?? "").includes("~33 tok/s"), "③ Capsule background job row displays JobView ~33 tok/s");
  ok((document.querySelector('[data-capsule-job-id="sa_cap_long"] .capsule-panel__elapsed')?.textContent ?? "").includes("~48 tok/s"), "③ Capsule foreground agent row displays live ~48 tok/s");
  ok((document.querySelector('[data-capsule-live-preview="sa_cap_long"]')?.textContent ?? "").includes("【第一段·背景盘点】"), "③ Capsule running row displays live streaming preview excerpt");

  // Pre-snapshot running artifact (hasTranscript=false) is openable when live progress is active!
  const runningArtBtn = document.querySelector<HTMLButtonElement>('[data-capsule-running-id="sa_cap_long"] .capsule-panel__row-main');
  eq(runningArtBtn?.disabled, false, "③ Capsule pre-snapshot running artifact button is enabled when live wire stream is active");
  ok((document.querySelector('[data-capsule-running-id="sa_cap_long"] [data-capsule-tps]')?.textContent ?? "").includes("~48 tok/s"), "③ Capsule running artifact row displays live ~48 tok/s");

  // Click into capsule detail view before disk snapshot -> streams live instead of failing!
  await act(async () => {
    runningArtBtn?.click();
  });
  ok(await waitFor(() => (document.querySelector('[data-capsule-history="sa_cap_long"]')?.textContent ?? "").includes("【第一段·背景盘点】")), "③ Capsule detail streams chunk 1 live before first disk snapshot");
  eq(document.querySelector('[data-capsule-history="sa_cap_long"]')?.getAttribute("data-capsule-history-state"), "ready", "③ Capsule detail enters ready state instead of red failed on pre-snapshot sentinel");
  ok((document.querySelector("[data-capsule-detail-tps]")?.textContent ?? "").includes("~48 tok/s"), "③ Capsule detail header displays live ~48 tok/s");

  // Stream chunks 2..6 (≥1500 chars) + TPS 48 -> 64 while detail is open!
  for (let i = 1; i < LONG_STREAM_CHUNKS.length; i += 1) {
    s = dispatch(s, [
      { kind: "tool_progress", tool: { id: "cap-call-1", name: SUBAGENT_PROGRESS_STATUS, output: "responding", readOnly: true, tokensPerSec: 64, subagentRef: "sa_cap_long" } },
      { kind: "tool_progress", tool: { id: "cap-call-1", name: SUBAGENT_PROGRESS_TEXT, output: LONG_STREAM_CHUNKS[i], readOnly: true, subagentRef: "sa_cap_long" } },
    ]);
    await renderCapsule(s.subagentLiveProgress);
  }
  ok(await waitFor(() => (document.querySelector('[data-capsule-history="sa_cap_long"]')?.textContent ?? "").includes("#TL1928-LONG-END")), "③ Capsule detail streams full >=1500-char text incrementally");
  ok((document.querySelector("[data-capsule-detail-tps]")?.textContent ?? "").includes("~64 tok/s"), "③ Capsule detail header updates to live ~64 tok/s");
  ok(await waitFor(() => readAttempts >= 2, 30, 25), `③ Capsule running detail polls ReadSubagentSession while open (attempts=${readAttempts})`);

  // Disk autosave lands full text -> deduplicates cleanly (no duplicate bubble!).
  diskMessages = [{ role: "assistant", content: FULL_LONG_TEXT }];
  ok(await waitFor(() => {
    const text = document.querySelector('[data-capsule-history="sa_cap_long"]')?.textContent ?? "";
    const firstIdx = text.indexOf("#TL1928-LONG-END");
    const lastIdx = text.lastIndexOf("#TL1928-LONG-END");
    return firstIdx >= 0 && firstIdx === lastIdx;
  }, 30, 25), "③ Capsule detail deduplicates cleanly after disk autosave catches up");

  // Back button exits detail -> expand/collapse ended fold still works cleanly.
  await act(async () => {
    document.querySelector<HTMLButtonElement>(".capsule-panel__back")?.click();
  });
  eq(document.querySelector('[data-capsule-history]'), null, "③ Capsule back button returns to list view");
  await act(async () => {
    document.querySelector<HTMLButtonElement>(".capsule-panel__ended-toggle")?.click();
  });
  eq(document.querySelectorAll("[data-capsule-ended-id]").length, 1, "③ Capsule ended fold expands cleanly alongside live rows");

  await act(async () => root.unmount());
  host.remove();

  // Dual-fail ③: without subagentProgress, pre-snapshot running artifact is disabled and has no live preview or TPS.
  const hostNoLive = document.createElement("div");
  document.body.appendChild(hostNoLive);
  const rootNoLive = createRoot(hostNoLive);
  await act(async () => {
    rootNoLive.render(createElement(LocaleProvider, null, createElement(CapsuleIndicator, {
      jobs: [],
      subagents: [],
      sessionPath: "C:/session.jsonl",
      onListSubagents: async () => [runningArtifact],
      onReadSubagent,
    })));
  });
  await act(async () => {
    hostNoLive.querySelector<HTMLButtonElement>(".capsule__trigger")?.click();
  });
  ok(await waitFor(() => Boolean(document.querySelector('[data-capsule-running-id="sa_cap_long"]'))), "③ dual-fail setup: renders running artifact without liveProgress");
  eq(document.querySelector<HTMLButtonElement>('[data-capsule-running-id="sa_cap_long"] .capsule-panel__row-main')?.disabled, true, "③ dual-fail: without subagentProgress pre-snapshot artifact stays disabled");
  eq(document.querySelector('[data-capsule-live-preview="sa_cap_long"]'), null, "③ dual-fail: without subagentProgress no live preview renders");
  eq(document.querySelector('[data-capsule-running-id="sa_cap_long"] [data-capsule-tps]'), null, "③ dual-fail: without subagentProgress no TPS renders");

  await act(async () => rootNoLive.unmount());
  hostNoLive.remove();
  setCapsuleLivePollMsForTests(2000);
}

// ---------------------------------------------------------------------------
// 4. Static dual-fail wiring guards across all three surfaces
// ---------------------------------------------------------------------------
process.stdout.write("\n4. Static dual-fail wiring guards (all 3 surfaces)\n");
{
  const here = dirname(fileURLToPath(import.meta.url));
  const read = (rel: string) => readFileSync(resolve(here, rel), "utf8");
  const appSrc = read("../App.tsx");
  const composerSrc = read("../components/Composer.tsx");
  const toolCardSrc = read("../components/ToolCard.tsx");
  const foldHeaderSrc = read("../components/ProcessFoldHeader.tsx");
  const dockSrc = read("../components/SubagentsDockPanel.tsx");
  const capsuleSrc = read("../components/CapsulePanel.tsx");
  const controllerSrc = read("../lib/useController.ts");

  ok(controllerSrc.includes("subagentLiveProgress?: Record<string, SubagentProgress>") && controllerSrc.includes("recordSubagentLiveProgress"), "guard 0: useController maintains tab-level subagentLiveProgress map");
  ok(toolCardSrc.includes("resolveSubagentLiveStream") && toolCardSrc.includes("formatSubagentTps"), "guard ①a: ToolCard wired to subagentLiveStream & formatSubagentTps");
  ok(foldHeaderSrc.includes("subagentLivePreviewTail") && foldHeaderSrc.includes("formatSubagentTps"), "guard ①b: ProcessFoldHeader wired to subagentLivePreviewTail & formatSubagentTps");
  ok(appSrc.includes("liveProgressByKey={visibleRuntimeState.subagentLiveProgress}") && dockSrc.includes("enrichRunningSubagentsWithLiveProgress"), "guard ②: App -> SubagentsDockPanel wired with liveProgressByKey & enrichment");
  ok(appSrc.includes("capsuleSubagentProgress={visibleRuntimeState.subagentLiveProgress}") && composerSrc.includes("subagentProgress={capsuleSubagentProgress}") && capsuleSrc.includes("resolveSubagentLiveStream"), "guard ③: App -> Composer -> CapsuleIndicator wired with subagentProgress & resolveSubagentLiveStream");
}

process.stdout.write(`\ntl1928 three-surfaces live streaming: ${passed} passed, ${failed} failed\n`);
process.exit(failed === 0 ? 0 : 1);
