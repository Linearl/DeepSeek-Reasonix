// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2131-reader-gap-guard.test.tsx
//
// tl 2131 — 流式输出界面向上回弹（未贴底也回弹）：贴底补偿未区分贴底态与阅读态（P2）。
//
// 现场机制（desktop.log scroll-follow 近 1h 7+ 条 WARN，用户报障 20261209）：
//   1. 贴底 tail 视图流式输出，读者小幅上滚进入阅读位（gap 6.7~90px）——
//      手势租约过期的动量尾部 / 被 writeTop 与 reflow 抑制吞掉的位移观察
//      使 intentValue 仍停留在 "tail"。
//   2. 下一拍流式长高（+90px）：tail-sync 补贴照常发尾写，把视口拽回新
//      floor（位移≈长高量）——读者正在阅读位，体感=内容向上回弹一小段。
//   3. 随后的观察把 intent 翻成 reader（tail-demoted-after-growth WARN），
//      smooth-pending-stall 的积压拖拽是同一场景的次生形态。
//
// 修法（本件）：correctAnchor 尾腿的 tail-sync 写入前过「阅读态贴底门」：
//   见证四腿（复用既有状态机，零新状态源）——测得在底 / tl1776 floor 见证 /
//   tl1776c smooth transit 见证 / tl2131 writer 最近送达位。全腿不中=读者已
//   真实离开：降级 intent→reader（块锚取自可见内容，atBottom=false），记录
//   reader-gap-guard flip，拒绝写入（零位移）。composer-resize/display-change
//   （宽度重排族，tl1699 冻结事实语义）与无 viewport 的 restoreLanding 落地
//   豁免，语义逐字节保持。
//
// 验收矩阵：
//   G1 贴底态（top 坐在 floor 上）流式长高：补贴照常写入、贴底跟随不回归、
//      无 reader-gap-guard（贴底态合法翻转保留）。
//   G2 阅读态（gap 90px、intent 仍 tail）流式长高：视口零位移、intent 降
//      reader、atBottom=false、flip 落诊断流（本件主钉；拆掉阅读态门此块必红
//      ——尾写会把视口拽回新 floor）。
//   G3 降级后流式继续：补贴不再触发（intent=reader），位置持续保持（停跟
//      是读者态的正确语义，可经 G4 手势回底恢复）。
//   G4 手势回底：位移观察翻回 tail 后流式长高照常跟随（修复不锁死跟随）。
//   T1 平滑跟随 transit 稳态（tl1776c 场景）：pending 腿钉住，写被门放行后
//      照旧 defer/追新 floor——修复不打破 tl1776-S1（动画在途≠读者离开）。
//   W1 读者上滚（intent 未及观察）+ 宽度重排：composer-resize 豁免，读者
//      位置保持（tl1776-M 语义在门在场时零回退）。

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import type { useTranscriptKernel as useTranscriptKernelType } from "../lib/useTranscriptKernel"; // 别名：:179 动态 import 解构同名本地绑定（TL2440）
import { setTranscriptScrollDiagnosticSink } from "../lib/transcriptScrollProbe";
import { applyLabFlags } from "../lib/labFlags";
import { TranscriptTestClock } from "./transcript-test-clock";

let passed = 0;
let failed = 0;
function ok(condition: unknown, label: string) {
  if (condition) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; process.exitCode = 1; }
}
function eq(actual: unknown, expected: unknown, label: string) {
  const good = actual === expected;
  ok(good, good ? label : `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

// ── DOM 全局（动态 import hook 之前就位，tl 1776 同款）────────────────
const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", { url: "http://localhost/" });
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
globalThis.HTMLElement = dom.window.HTMLElement;

type FrameCallback = (time: number) => void;
let frameCallbacks: FrameCallback[] = [];
globalThis.requestAnimationFrame = (callback: FrameCallback): number => {
  frameCallbacks.push(callback);
  return frameCallbacks.length;
};
globalThis.cancelAnimationFrame = (handle: number): void => {
  frameCallbacks = frameCallbacks.filter((_, index) => index !== handle - 1);
};
function bumpFrame(): void {
  const callbacks = frameCallbacks;
  frameCallbacks = [];
  callbacks.forEach((callback) => callback(0));
}

// ── 手控 ResizeObserver（jsdom 无布局；hook 的 RO 效果由这里驱动）────────
type ROEntry = { target: Element; contentRect: { width: number; height: number } };
class FakeResizeObserver {
  static all: FakeResizeObserver[] = [];
  private callback: (entries: ROEntry[]) => void;
  private observed = new Set<Element>();
  constructor(callback: (entries: ROEntry[]) => void) {
    this.callback = callback;
    FakeResizeObserver.all.push(this);
  }
  observe(element: Element): void { this.observed.add(element); }
  unobserve(element: Element): void { this.observed.delete(element); }
  disconnect(): void { this.observed.clear(); }
  fire(width: number, height: number): void {
    for (const element of this.observed) this.callback([{ target: element, contentRect: { width, height } }]);
  }
  static fireAll(width: number, height: number): void {
    FakeResizeObserver.all.forEach((observer) => observer.fire(width, height));
  }
  static reset(): void { FakeResizeObserver.all = []; }
}
(globalThis as unknown as { ResizeObserver: unknown }).ResizeObserver = FakeResizeObserver;

// ── 诊断流收集（reader-gap-guard flip 读数来源）───────────────────────
type DiagnosticEvent = { type: string; source?: string; outcome?: string; prevIntent?: string; nextIntent?: string; nextAtBottom?: boolean };
const diagnostics: DiagnosticEvent[] = [];
setTranscriptScrollDiagnosticSink((type, fields) => {
  diagnostics.push({
    type,
    source: fields.source as string | undefined,
    outcome: fields.outcome as string | undefined,
    prevIntent: fields.prevIntent as string | undefined,
    nextIntent: fields.nextIntent as string | undefined,
    nextAtBottom: fields.nextAtBottom as boolean | undefined,
  });
});

// ── 滚动容器几何 stub（tl 1776 同款）────────────────────────────────
type BlockGeom = { top: number; height: number };
const ORIGINAL_BLOCKS: Record<string, BlockGeom> = {
  "blk-a": { top: 0, height: 1000 },
  "blk-b": { top: 1000, height: 3000 },
};
const geom = {
  client: 500,
  clientW: 800,
  height: 4000,
  top: 0,
  blocks: ORIGINAL_BLOCKS as Record<string, BlockGeom>,
};
const bottomOf = (): number => geom.height - geom.client;
const bottomDistance = (): number => geom.height - geom.client - geom.top;
function resetGeom(): void {
  geom.client = 500;
  geom.clientW = 800;
  geom.height = 4000;
  geom.top = 0;
  geom.blocks = ORIGINAL_BLOCKS;
}

function rect(top: number, height: number): DOMRect {
  return { top, bottom: top + height, left: 0, right: geom.clientW, width: geom.clientW, height, x: 0, y: top, toJSON: () => ({}) } as DOMRect;
}
const smoothScrollCalls: { top: number; behavior: string }[] = [];
const geomBound = new WeakSet<Element>();
function ensureScrollerStubs(node: HTMLDivElement): void {
  if (geomBound.has(node)) return;
  geomBound.add(node);
  for (const key of Object.keys(geom.blocks)) {
    const block = document.createElement("div");
    block.dataset.transcriptBlockKey = key;
    block.getBoundingClientRect = () => rect(geom.blocks[key]!.top - geom.top, geom.blocks[key]!.height);
    node.appendChild(block);
  }
  node.dataset.transcriptBlockCount = String(Object.keys(geom.blocks).length);
  Object.defineProperties(node, {
    clientHeight: { configurable: true, get: () => geom.client },
    clientWidth: { configurable: true, get: () => geom.clientW },
    scrollHeight: { configurable: true, get: () => geom.height },
    scrollTop: {
      configurable: true,
      get: () => geom.top,
      set: (value: number) => { geom.top = value; },
    },
  });
  (node as unknown as Record<string, unknown>).scrollTo = (arg: { top: number; behavior?: string }) => {
    const behavior = String(arg.behavior ?? "auto");
    smoothScrollCalls.push({ top: arg.top, behavior });
    if (behavior !== "smooth") node.scrollTop = arg.top;
  };
  node.getBoundingClientRect = () => rect(0, geom.client);
}

// ── harness：真实 useTranscriptKernel + TranscriptTestClock ─────────────
type HookHandle = ReturnType<typeof useTranscriptKernelType>;
let hookRef: { current: HookHandle | null } = { current: null };
let clock: TranscriptTestClock = new TranscriptTestClock();

const rootElement = document.getElementById("root");
if (!rootElement) throw new Error("missing root");
let root: Root | null = null;

const { TranscriptKernelClockContext, useTranscriptKernel } = await import("../lib/useTranscriptKernel");

function Harness({ sessionKey, geometryRevision }: { sessionKey: string; geometryRevision: string }) {
  const hook = useTranscriptKernel({ sessionKey, geometryRevision });
  return <div
    ref={(node) => {
      if (node) ensureScrollerStubs(node);
      hook.setScroller(node);
      if (node) hookRef.current = hook;
    }}
  />;
}

async function mount(sessionKey: string): Promise<void> {
  hookRef.current = null;
  const container = document.createElement("div");
  rootElement!.appendChild(container);
  root = createRoot(container);
  await act(async () => {
    root!.render(<TranscriptKernelClockContext.Provider value={clock}>
      <Harness key={sessionKey} sessionKey={sessionKey} geometryRevision="rev-1" />
    </TranscriptKernelClockContext.Provider>);
  });
}
async function unmount(): Promise<void> {
  await act(async () => { root?.unmount(); });
  root = null;
  hookRef.current = null;
}
function flushAll(): void {
  let guard = 0;
  while (clock.frames.size > 0 && guard < 32) {
    clock.flushFrames();
    guard += 1;
  }
}
/** 生产语义：observe() 后 ResizeObserver 总先交付一次初始尺寸（分类=无变化）。 */
async function fireInitialObservation(): Promise<void> {
  await act(async () => { FakeResizeObserver.fireAll(geom.clientW, geom.client); });
  flushAll();
}

/**
 * 流式追加的一拍（生产顺序，tl 1776 同款）：内容在尾写之间长出（follow-lag
 * 窗口），echo 观察恰在此刻读几何。增量长在最后一个块的内容流里。
 */
async function streamAppendEchoObservation(growthPx: number): Promise<void> {
  bumpFrame();
  geom.height += growthPx;
  const lastKey = Object.keys(geom.blocks)[Object.keys(geom.blocks).length - 1]!;
  geom.blocks[lastKey] = { top: geom.blocks[lastKey]!.top, height: geom.blocks[lastKey]!.height + growthPx };
  await act(async () => { hookRef.current!.onScroll(); });
}

/** 宽度重排的一帧（tl 1699 生产顺序，tl 1776 同款）。 */
async function widthRewrapFrame(width: number): Promise<void> {
  bumpFrame();
  await act(async () => { FakeResizeObserver.fireAll(width, geom.client); });
}

process.stdout.write("\n[tl 2131] the streaming tail subsidy must not drag a reading-position viewport (reader-gap guard)\n");

// ── G1: 贴底态流式长高——补贴照常跟随（贴底态合法翻转保留）──────────────
{
  resetGeom();
  clock = new TranscriptTestClock();
  FakeResizeObserver.reset();
  diagnostics.length = 0;
  await mount("t2131-g1");
  flushAll();
  await fireInitialObservation();
  eq(bottomDistance(), 0, "G1: the view starts pinned at the bottom");
  eq(hookRef.current!.kernel.intent, "tail", "G1: the intent is tail");

  // 流式追加 +90（echo 落在 follow-lag 窗口，scrollTop 仍坐在 floor 上），
  // 随后的 settle 补贴必须照常追新 floor。
  await streamAppendEchoObservation(90);
  eq(bottomDistance(), 90, "G1: the append leaves the follow-lag gap");
  await act(async () => { hookRef.current!.commitViewportGeometry(); });
  flushAll();
  bumpFrame();
  flushAll();
  eq(bottomDistance(), 0, `G1: the bottom state still follows streaming (bottomDistance=${bottomDistance()})`);
  eq(hookRef.current!.kernel.intent, "tail", "G1: the intent stays tail");
  ok(!diagnostics.some((event) => event.outcome === "reader-gap-guard"),
    "G1: no reader-gap-guard fired for a floor-pinned viewport");
  await unmount();
}

// ── G2: 阅读态流式长高——零位移 + 降级 reader（本件主钉；破坏即红载体）──
{
  resetGeom();
  clock = new TranscriptTestClock();
  FakeResizeObserver.reset();
  diagnostics.length = 0;
  await mount("t2131-g2");
  flushAll();
  await fireInitialObservation();
  eq(bottomDistance(), 0, "G2: the view starts pinned at the bottom");

  // 读者动量尾部（租约已过期）：真实上滚 90px 进入阅读位。观察被
  // userGesture 闸吞掉（与 tl1776-M 同构）——intentValue 仍是 tail，
  // 这正是现场「贴底补偿不区分贴底态/阅读态」的起跑态。
  bumpFrame();
  geom.top -= 90;
  await act(async () => { hookRef.current!.onScroll(); });
  eq(bottomDistance(), 90, "G2: the reader sits 90px off the floor");
  eq(hookRef.current!.kernel.intent, "tail", "G2: the unobserved travel leaves the tail belief standing");

  // 流式长高 +90：修复前的补贴在这里把视口拽回新 floor（+90 位移=回弹）。
  await streamAppendEchoObservation(90);
  await act(async () => { hookRef.current!.commitViewportGeometry(); });
  flushAll();
  eq(geom.top, 3500 - 90, `G2: ZERO viewport displacement — the subsidy is refused (top=${geom.top}, expected ${3500 - 90})`);
  eq(bottomDistance(), 180, `G2: the reading gap is preserved (bottomDistance=${bottomDistance()})`);
  eq(hookRef.current!.kernel.intent, "reader", "G2: the stale tail belief is demoted to reader");
  eq(hookRef.current!.kernel.atBottom, false, "G2: the bottom verdict follows the measured gap");
  ok(diagnostics.some((event) => event.type === "kernel" && event.outcome === "reader-gap-guard"),
    "G2: the guard cancellation is on the diagnostic stream (kernel outcome=reader-gap-guard)");
  const flip = diagnostics.find((event) => event.type === "at-bottom-flip" && event.source === "kernel.reader-gap-guard");
  ok(flip != null, "G2: the intent flip is recorded (at-bottom-flip source=kernel.reader-gap-guard)");
  eq(flip?.prevIntent, "tail", "G2: the flip names the demoted tail belief");
  eq(flip?.nextIntent, "reader", "G2: the flip lands on reader");
  eq(flip?.nextAtBottom, false, "G2: the flip carries the measured bottom verdict");
  await unmount();
}

// ── G3: 降级后流式继续——补贴不再触发，位置持续保持 ─────────────────────
{
  resetGeom();
  clock = new TranscriptTestClock();
  FakeResizeObserver.reset();
  diagnostics.length = 0;
  await mount("t2131-g3");
  flushAll();
  await fireInitialObservation();
  bumpFrame();
  geom.top -= 90;
  await act(async () => { hookRef.current!.onScroll(); });
  await streamAppendEchoObservation(90);
  await act(async () => { hookRef.current!.commitViewportGeometry(); });
  flushAll();
  eq(hookRef.current!.kernel.intent, "reader", "G3: the guard demoted the intent (setup)");
  eq(geom.top, 3410, `G3: setup kept the reading position (top=${geom.top})`);

  // 流式继续：intent=reader 下补贴闸不再开门——继续零位移（停跟是读者态的
  // 正确语义；跟随经 G4 的手势回底恢复）。
  await streamAppendEchoObservation(90);
  await act(async () => { hookRef.current!.commitViewportGeometry(); });
  flushAll();
  bumpFrame();
  flushAll();
  eq(geom.top, 3410, `G3: the demoted reader keeps the position through continued streaming (top=${geom.top})`);
  await unmount();
}

// ── G4: 手势回底——位移观察翻回 tail 后跟随恢复（修复不锁死跟随）────────
{
  resetGeom();
  clock = new TranscriptTestClock();
  FakeResizeObserver.reset();
  diagnostics.length = 0;
  await mount("t2131-g4");
  flushAll();
  await fireInitialObservation();
  bumpFrame();
  geom.top -= 90;
  await act(async () => { hookRef.current!.onScroll(); });
  await streamAppendEchoObservation(90);
  await act(async () => { hookRef.current!.commitViewportGeometry(); });
  flushAll();
  eq(hookRef.current!.kernel.intent, "reader", "G4: the guard demoted the intent (setup)");

  // 读者滚回底：手势租约下的真实位移观察把 intent 翻回 tail。
  await act(async () => { hookRef.current!.onWheelCapture(); });
  bumpFrame();
  geom.top = bottomOf();
  await act(async () => { hookRef.current!.onScroll(); });
  eq(hookRef.current!.kernel.intent, "tail", "G4: returning to the bottom restores the tail intent");

  // 租约到期，随后的流式长高照常跟随。
  clock.advance(400);
  await streamAppendEchoObservation(90);
  await act(async () => { hookRef.current!.commitViewportGeometry(); });
  flushAll();
  bumpFrame();
  flushAll();
  eq(bottomDistance(), 0, `G4: streaming follows again after the reader returns (bottomDistance=${bottomDistance()})`);
  await unmount();
}

// ── T1: 平滑跟随 transit 稳态——pending 腿钉住，修复不打破 tl1776-S1 ────
{
  resetGeom();
  clock = new TranscriptTestClock();
  FakeResizeObserver.reset();
  diagnostics.length = 0;
  smoothScrollCalls.length = 0;
  applyLabFlags({ smoothScrollFollow: true });
  await mount("t2131-t1");
  flushAll();
  await fireInitialObservation();
  bumpFrame();
  geom.top = bottomOf();
  await act(async () => { hookRef.current!.onScroll(); });
  eq(bottomDistance(), 0, "T1: the view starts pinned at the bottom (animation arrival)");

  // 建立 transit 稳态：追加 + 尾写 → 动画在途（目标=新 floor，scrollTop 未动）。
  await streamAppendEchoObservation(600);
  await act(async () => { hookRef.current!.commitViewportGeometry(); });
  flushAll();
  eq(hookRef.current!.writer.smoothFollowPending, true, "T1: the smooth follow holds an outstanding target");
  eq(geom.top, 3500, "T1: the transit keeps the viewport at the delivered position");

  // 快速流式第二拍：floor 再长 600，scrollTop 已不在 tailFloor 上——
  // pending 腿必须钉住（写照旧 defer），门不得误降级。
  await streamAppendEchoObservation(600);
  await act(async () => { hookRef.current!.commitViewportGeometry(); });
  flushAll();
  eq(hookRef.current!.kernel.intent, "tail", "T1: the transit steady state is not demoted to reader");
  eq(hookRef.current!.writer.smoothFollowPending, true, "T1: the write is deferred as before (outstanding-target gate)");
  ok(!diagnostics.some((event) => event.outcome === "reader-gap-guard"),
    "T1: no reader-gap-guard fired for writer-owned transit");

  // 动画送达旧目标后（delivery 位），写路径必须照旧追新 floor。
  bumpFrame();
  geom.top = smoothScrollCalls[smoothScrollCalls.length - 1]!.top;
  await act(async () => { hookRef.current!.onScroll(); });
  await act(async () => { hookRef.current!.commitViewportGeometry(); });
  flushAll();
  eq(smoothScrollCalls[smoothScrollCalls.length - 1]?.top, bottomOf(),
    `T1: after settling, the follow engine chases the grown floor (last target=${smoothScrollCalls[smoothScrollCalls.length - 1]?.top}, expected=${bottomOf()})`);
  bumpFrame();
  geom.top = bottomOf();
  await act(async () => { hookRef.current!.onScroll(); });
  await act(async () => { hookRef.current!.commitViewportGeometry(); });
  flushAll();
  eq(bottomDistance(), 0, `T1: the view re-pins the bottom (bottomDistance=${bottomDistance()})`);
  eq(hookRef.current!.kernel.intent, "tail", "T1: the intent stays tail through the recovery");
  await unmount();
  applyLabFlags({});
}

// ── W1: 读者上滚（intent 未及观察）+ 宽度重排——composer-resize 豁免 ────
{
  resetGeom();
  clock = new TranscriptTestClock();
  FakeResizeObserver.reset();
  diagnostics.length = 0;
  await mount("t2131-w1");
  flushAll();
  await fireInitialObservation();
  bumpFrame();
  geom.top -= 120;
  await act(async () => { hookRef.current!.onScroll(); });
  eq(hookRef.current!.kernel.intent, "tail", "W1: the unobserved travel leaves the tail belief standing");

  // 宽度重排：冻结事实语义（tl1699）走块锚保持读者位置——门在此族豁免，
  // 不得降级、不得回底（tl1776-M 在门在场时零回退）。
  await widthRewrapFrame(620);
  flushAll();
  eq(bottomDistance(), 120, `W1: the width compensation keeps the reader position (bottomDistance=${bottomDistance()})`);
  ok(bottomDistance() !== 0, "W1: the reader is NOT dragged back to the bottom");
  ok(!diagnostics.some((event) => event.outcome === "reader-gap-guard"),
    "W1: no reader-gap-guard fired inside the width-reflow family");
  await unmount();
}

process.stdout.write(`\n[tl 2131] passed=${passed} failed=${failed}\n`);
if (failed > 0) process.exit(1);
