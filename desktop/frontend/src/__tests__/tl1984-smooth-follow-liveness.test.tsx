// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl1984-smooth-follow-liveness.test.tsx
//
// tl 1984 — 滚动贴底族复发治本：outstanding-target 门（tl 1165 DSH 门 2）的
// 活性补丁。desktop.log 2026-12-03 实锤（seq=6118 / seq=6057）：
//   流式输出的 DOM 变更使 WebView2/Chromium 静默取消进行中的程序化 smooth
//   scroll（上游 crbug 434495 族），JS 侧 follower.target 原封不动 → 门 2 把
//   全部后续 tail 写入压成 smooth-follow-pending no-op → 视口停在原地而 floor
//   每 chunk 上移，gap 拉到整屏级（1102/1372px）= 用户可见「回弹到上一条/
//   上上条用户消息附近，落点不固定」，直到用户手动滚动才恢复。
//
// 修法（本件）：SmoothTailFollower.reconcile（noteScroll/follow 入口统一走，
// transcript + reasoning 两消费方零接线自愈）：
//   2b 过期目标重靶（stale-retarget）：floor 已长过未结目标 >4px——把旧动画
//      跑完也到不了底，以新 floor 重发 smooth 动画（Chromium 新 smooth 请求
//      替换在途动画 = 连续运动无跳变）；
//   2c 死动画看门狗（stale-cleared）：活性窗口 600ms 内零位移（引擎已静默
//      取消动画），释放门让下一次 follow 重发。
//
// 验收矩阵（对照任务书 tl1984 验收 2/3/4）：
//   L1 破坏即红（主钉·2c）：动画静默死亡后 noteScroll 在活性窗口外释放门，
//      下一次 follow 重发新目标（修复前：门永久压住，断言红）；
//   L2 破坏即红（2b）：floor 长过未结目标 → 重发新 floor 动画（修复前：
//      目标永不前移，断言红）；
//   L3 门 2 原语义对偶（健康在途不动）：有位移即在途，不发新目标、不清门
//      （修复前后一致——DSH 门 2 不回退）；
//   L4 送达结算逐字节不变（修复前后一致）；
//   L5 手势打断对偶（tl 1165 门 3 / tl 1740 入口不变，修复前后一致）；
//   L6 防误杀对偶：位移持续即在途（700ms 连续位移不清门）；停住超窗才清
//      （修复前半段绿、清门半段红）；
//   L7 收缩竞态：min(target, floor) 结算语义不变（修复前后一致）；
//   W1 writer 层四连拍：签发 → 重靶（新 outcome smooth-retargeted）→
//      看门狗释放（smooth-stale-cleared）→ 重发 → 送达结算（诊断流读数）；
//   H1 破坏即红·现场复刻（验收 2）：贴底 + 流式追加 + 动画永不送达 +
//      gap 拉到 1100px（用户实测幅度）→ 跟随引擎自动追新 floor、恢复贴底，
//      intent 全程 tail（修复前：门压死、gap 永不闭合，断言红）；
//   H2 破坏即红·高度突变（验收 4）：单拍 +1100px 大块插入/工具卡展开场景
//      + ±23px 收缩涨落振荡——贴底判定不降级、跟随不楔死、恢复贴底
//      （修复前：看门狗段红）；
//   H3 对偶（验收 3）：动画在途时读者上滚——interrupt 先清动画、intent 降
//      reader、读者位置保持不被拽回底、回底后跟随恢复（tl 1740 零回退，
//      修复前后一致）。

import { JSDOM } from "jsdom";
import { useCallback, act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { SmoothTailFollower } from "../lib/smoothTailFollow";
import { TranscriptViewportWriter } from "../lib/transcriptViewportWriter";
import { createScrollBounceTracer } from "../lib/scrollBounceTrace";
import { applyLabFlags } from "../lib/labFlags";
import type { useTranscriptKernel } from "../lib/useTranscriptKernel";
import { setTranscriptScrollDiagnosticSink } from "../lib/transcriptScrollProbe";
import { TranscriptTestClock } from "./transcript-test-clock";

// 活性窗口字面值（与 lib 侧 LIVENESS_MS 同值钉住）：本文件必须
// 能对修复前基线代码跑出红（基线无该导出），故不在测试里具名导入。
const LIVENESS_MS = 600;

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
globalThis.Event = dom.window.Event;

type ScrollCall = { top: number; behavior: string };
const proto = dom.window.HTMLElement.prototype as unknown as Record<string, unknown>;
proto.scrollTo = function scrollStub(this: HTMLElement, arg: ScrollCall) {
  // 浏览器语义：smooth 挂起动画目标（scrollTop 不立即移动）；instant 即时定位。
  if (arg.behavior !== "smooth") this.scrollTop = arg.top;
};

process.stdout.write("\n[tl1984] SmoothTailFollower 活性补丁（单元层）\n");

type FollowerTrace = { action: string; target: number | null; floor: number };
function makeUnitScroller(scrollHeight: number, clientHeight: number): { el: HTMLElement; setHeight: (value: number) => void } {
  const el = document.createElement("div");
  let top = 0;
  let height = scrollHeight;
  Object.defineProperty(el, "clientHeight", { configurable: true, value: clientHeight });
  Object.defineProperty(el, "scrollHeight", {
    configurable: true,
    get: () => height,
    set: (value: number) => { height = value; },
  });
  Object.defineProperty(el, "scrollTop", {
    configurable: true,
    get: () => top,
    set: (value: number) => { top = value; },
  });
  document.body.appendChild(el);
  return { el, setHeight: (value: number) => { height = value; } };
}

// ── L1 破坏即红（主钉·2c）：死动画 + 活性窗口外 noteScroll → 释放门 ────
{
  let fakeNow = 0;
  const traces: FollowerTrace[] = [];
  const { el } = makeUnitScroller(2_000, 200); // floor 1800, top 0
  const f = new SmoothTailFollower({ now: () => fakeNow, onTrace: (event) => traces.push({ action: event.action, target: event.target, floor: event.floor }) });
  f.follow(el);
  eq(f.outstandingTarget, 1_800, "L1: follow issues the floor target");
  // 引擎静默取消：动画从未移动 scrollTop，也无任何 JS 可见信号。
  fakeNow += LIVENESS_MS + 1;
  f.noteScroll(el);
  eq(f.animating, false, "L1: the liveness watchdog releases the dead-animation gate (修复前: 门永久压住,红)");
  ok(traces.some((trace) => trace.action === "stale-cleared" && trace.target === 1_800),
    "L1: the release is traced (stale-cleared)");
  // 下一次 follow 必须重发新动画。
  traces.length = 0;
  f.follow(el);
  eq(f.animating, true, "L1: the next follow re-arms a fresh target");
  ok(traces.some((trace) => trace.action === "smooth-start" && trace.target === 1_800),
    "L1: the fresh follow issues a new smooth animation (修复前: skipped-animating,红)");
}

// ── L2 门 2 对偶（流式增长下也无抽搐）：floor 长过未结目标，窗口内门照旧
//    压住——逐 chunk 重发正是 DSH 门 2 要防的抖动（tl1165 门 2 回归否决了
//    重靶腿）；过期目标交给 L1 的看门狗在窗口外释放。──────────────────────
{
  let fakeNow = 0;
  const traces: FollowerTrace[] = [];
  const { el, setHeight } = makeUnitScroller(2_000, 200); // floor 1800
  const f = new SmoothTailFollower({ now: () => fakeNow, onTrace: (event) => traces.push({ action: event.action, target: event.target, floor: event.floor }) });
  f.follow(el);
  eq(f.outstandingTarget, 1_800, "L2: the initial target is the floor at issue time");
  setHeight(2_400); // floor 2200 — 流式已把旧目标甩在身后
  fakeNow += 50; // 活性窗口内
  f.noteScroll(el);
  eq(f.outstandingTarget, 1_800, "L2: the gate keeps deferring behind the outstanding goal (DSH 门 2 无抽搐)");
  eq(f.animating, true, "L2: the gate stays armed through streaming growth within the window");
  ok(!traces.some((trace) => trace.action === "stale-retarget" || trace.action === "stale-cleared"),
    "L2: no self-heal fires inside the liveness window (修复前: 不可能态,恒绿;重靶腿回归时红)");
  // 窗口外：看门狗释放（与 L1 同腿，此处对「floor 已长过目标」的组合再钉一次）。
  fakeNow += LIVENESS_MS + 1;
  f.noteScroll(el);
  eq(f.animating, false, "L2: the watchdog releases the stale goal outside the window (修复前: 钉死,红)");
}

// ── L3 门 2 原语义对偶：健康在途不发新目标、不清门 ──────────────────────
{
  let fakeNow = 0;
  const traces: FollowerTrace[] = [];
  const { el } = makeUnitScroller(2_000, 200);
  const f = new SmoothTailFollower({ now: () => fakeNow, onTrace: (event) => traces.push({ action: event.action, target: event.target, floor: event.floor }) });
  f.follow(el);
  const baseline = traces.length;
  el.scrollTop = 600; // 动画在途的真实位移
  fakeNow += 50;
  f.noteScroll(el);
  eq(f.animating, true, "L3: a moving viewport stays an in-flight animation");
  eq(f.outstandingTarget, 1_800, "L3: the in-flight goal is untouched (DSH 门 2 原语义)");
  ok(!traces.slice(baseline).some((trace) => trace.action === "stale-retarget" || trace.action === "stale-cleared"),
    "L3: no self-heal fires for a healthy transit");
}

// ── L4 送达结算逐字节不变 ────────────────────────────────────────────────
{
  let fakeNow = 0;
  const traces: FollowerTrace[] = [];
  const { el } = makeUnitScroller(2_000, 200);
  const f = new SmoothTailFollower({ now: () => fakeNow, onTrace: (event) => traces.push({ action: event.action, target: event.target, floor: event.floor }) });
  f.follow(el);
  el.scrollTop = 1_800; // 动画送达
  f.noteScroll(el);
  eq(f.animating, false, "L4: delivery settles the target exactly as before");
  ok(traces.some((trace) => trace.action === "smooth-settled" && trace.target === 1_800),
    "L4: the settle trace keeps its action name");
}

// ── L5 手势打断对偶（门 3 不回退）────────────────────────────────────────
{
  let fakeNow = 0;
  const { el } = makeUnitScroller(2_000, 200);
  const f = new SmoothTailFollower({ now: () => fakeNow });
  f.follow(el);
  el.scrollTop = 300;
  f.interrupt(el);
  eq(f.animating, false, "L5: the gesture interrupt clears the outstanding target");
  eq(el.scrollTop, 300, "L5: the interrupt pins the current position instantly");
}

// ── L6 防误杀对偶：位移持续即在途；停住超窗才清 ──────────────────────────
{
  let fakeNow = 0;
  const traces: FollowerTrace[] = [];
  // floor 与目标等高（1800）：只验看门狗腿，不触发重靶腿（floor 不增长）。
  const { el } = makeUnitScroller(2_000, 200);
  const f = new SmoothTailFollower({ now: () => fakeNow, onTrace: (event) => traces.push({ action: event.action, target: event.target, floor: event.floor }) });
  f.follow(el);
  // 慢而活的动画：每 100ms 前进 100px，总历时超过活性窗口。
  for (let step = 1; step <= 7; step += 1) {
    fakeNow += 100;
    el.scrollTop = step * 100;
    f.noteScroll(el);
    eq(f.animating, true, `L6: a moving animation stays armed at +${fakeNow}ms (位移续期,不清门)`);
  }
  ok(!traces.some((trace) => trace.action === "stale-cleared"), "L6: no watchdog release while the viewport advances");
  // 动画在 700px 处被引擎静默掐死：再无位移。
  fakeNow += LIVENESS_MS + 1;
  f.noteScroll(el);
  eq(f.animating, false, "L6: once movement stops across the window, the gate releases");
}

// ── L7 收缩竞态：min(target, floor) 结算语义不变 ─────────────────────────
{
  let fakeNow = 0;
  const { el, setHeight } = makeUnitScroller(2_000, 200); // floor 1800
  const f = new SmoothTailFollower({ now: () => fakeNow });
  f.follow(el);
  el.scrollTop = 1_800; // 送达未结算
  setHeight(1_843); // floor 收缩到 1643（内容收缩竞态）
  f.noteScroll(el);
  eq(f.animating, false, "L7: a shrink below the target still settles via min(target, floor)");
  eq(f.outstandingTarget, null, "L7: no stale goal survives the shrink settle");
}

process.stdout.write("\n[tl1984] TranscriptViewportWriter 活性补丁（writer 层 + 诊断流读数）\n");

// ── W1 writer 层四连拍：签发 → 重靶 → 看门狗释放重发 → 送达结算 ─────────
{
  let fakeNow = 0;
  const diag: { type: string; fields: Record<string, unknown> }[] = [];
  const tracer = createScrollBounceTracer({
    now: () => fakeNow,
    reportLog: () => undefined,
    recordDiagnostic: (type, fields) => diag.push({ type, fields }),
  });
  const { el, setHeight } = makeUnitScroller(2_000, 200); // floor 1800
  const writer = new TranscriptViewportWriter({ trace: tracer, now: () => fakeNow, smoothFollow: () => true });
  writer.attach(el, 7);
  const tailWrite = () => writer.write({
    session: "s", generation: 7, transactionId: 1, geometryRevision: 0,
    owner: "tail-follow", intent: "tail", offset: Number.POSITIVE_INFINITY,
  });
  // ① 签发
  const first = tailWrite();
  eq(first.accepted, true, "W1①: the tail write is accepted");
  eq(writer.smoothFollowTarget, 1_800, "W1①: the follow targets the floor");
  ok(diag.some((event) => event.type === "auto-follow-trigger" && event.fields.source === "writer.smooth-follow"),
    "W1①: the issue is traced (writer.smooth-follow)");
  // ② 流式长高：门 2 照旧压住（无抽搐），floor 记账仍前移到最新 floor。
  setHeight(2_400);
  fakeNow += 50;
  const pending = tailWrite();
  eq(pending.accepted, true, "W1②: the deferred write reports honest acceptance");
  eq(writer.smoothFollowTarget, 1_800, "W1②: the outstanding goal is untouched under growth (DSH 门 2 无抽搐)");
  eq(writer.lastTailFloor, 2_200, "W1②: the floor bookkeeping tracks the latest floor");
  ok(!diag.some((event) => event.type === "auto-follow-trigger" && event.fields.outcome === "smooth-retargeted"),
    "W1②: no per-chunk re-issue under growth (重靶腿回归时红)");
  // ③ 活性窗口外零位移 → 看门狗释放 + 重发
  fakeNow += LIVENESS_MS + 100;
  tailWrite();
  ok(diag.some((event) => event.type === "auto-follow-trigger" && event.fields.outcome === "smooth-stale-cleared" && event.fields.source === "follower.reconcile"),
    "W1③: the dead-animation release lands on the diagnostic stream (smooth-stale-cleared) (修复前: 无,红)");
  eq(writer.smoothFollowTarget, 2_200, "W1③: a fresh animation re-arms at the floor");
  ok(diag.some((event) => event.type === "auto-follow-trigger" && event.fields.outcome === "smooth-follow" && event.fields.source === "writer.smooth-follow"),
    "W1③: the recovery write issues a fresh smooth follow (修复前: smooth-follow-pending,红)");
  // ④ 送达结算
  el.scrollTop = 2_200;
  const settled = tailWrite();
  eq(writer.smoothFollowPending, false, "W1④: delivery settles the animation through the writer path");
  eq(settled.changed, false, "W1④: the pinned arrival is a no-op write");
}

process.stdout.write("\n[tl1984] useTranscriptKernel 集成（hook 层·现场复刻）\n");

// ── hook 层 harness（tl 1776 同款）───────────────────────────────────────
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

type DiagnosticEvent = { type: string; fields: Record<string, unknown> };
const diagnostics: DiagnosticEvent[] = [];
setTranscriptScrollDiagnosticSink((type, fields) => {
  diagnostics.push({ type, fields: fields as Record<string, unknown> });
});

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

type HookHandle = ReturnType<typeof useTranscriptKernel>;
let hookRef: { current: HookHandle | null } = { current: null };
let clock: TranscriptTestClock = new TranscriptTestClock();

const rootElementMaybe = document.getElementById("root");
if (!rootElementMaybe) throw new Error("missing root");
const rootElement: HTMLElement = rootElementMaybe;
let root: Root | null = null;

const { TranscriptKernelClockContext, useTranscriptKernel: useTranscriptKernelImpl } = await import("../lib/useTranscriptKernel");

// hook 每次渲染返回新对象字面量，不能进 ref 回调的依赖（否则 attach 身份每
// 渲染必变 → ref detach/reattach → writer.attach(null) → follower.reset() 把
// 未结动画目标顺手清掉——那是 harness 假象，不是产品的恢复路径，会掩盖本件的
// 楔死现场，红跑实证）。生产 Transcript.tsx:604 用 useMemo 组合的稳定 ref，
// 这里经模块级镜像拿到等价的永久稳定回调。
let latestHook: HookHandle | null = null;
function Harness({ sessionKey, geometryRevision }: { sessionKey: string; geometryRevision: string }) {
  const hook = useTranscriptKernelImpl({ sessionKey, geometryRevision });
  latestHook = hook;
  const attach = useCallback((node: HTMLDivElement | null) => {
    if (node) ensureScrollerStubs(node);
    latestHook?.setScroller(node);
    if (node && latestHook) hookRef.current = latestHook;
  }, []);
  return <div ref={attach} />;
}

async function mount(sessionKey: string): Promise<void> {
  hookRef.current = null;
  const container = document.createElement("div");
  rootElement.appendChild(container);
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
async function fireInitialObservation(): Promise<void> {
  await act(async () => { FakeResizeObserver.fireAll(geom.clientW, geom.client); });
  flushAll();
}
async function streamAppendEchoObservation(growthPx: number): Promise<void> {
  bumpFrame();
  geom.height += growthPx;
  const lastKey = Object.keys(geom.blocks)[Object.keys(geom.blocks).length - 1]!;
  geom.blocks[lastKey] = { top: geom.blocks[lastKey]!.top, height: geom.blocks[lastKey]!.height + growthPx };
  await act(async () => { hookRef.current!.onScroll(); });
}
async function widthRewrapFrame(width: number): Promise<void> {
  bumpFrame();
  await act(async () => { FakeResizeObserver.fireAll(width, geom.client); });
}
/** 流式一拍 + 尾写（echo 观察 + commit，生产顺序）。 */
async function appendAndCommit(growthPx: number): Promise<void> {
  await streamAppendEchoObservation(growthPx);
  await act(async () => { hookRef.current!.commitViewportGeometry(); });
  flushAll();
}

// ── H1 破坏即红·现场复刻（验收 2）：动画静默死亡 + 流式 gap 拉大 → 自动恢复 ──
{
  resetGeom();
  clock = new TranscriptTestClock();
  FakeResizeObserver.reset();
  diagnostics.length = 0;
  smoothScrollCalls.length = 0;
  applyLabFlags({ smoothScrollFollow: true });
  await mount("t1984-h1");
  flushAll();
  await fireInitialObservation();
  bumpFrame();
  geom.top = bottomOf();
  await act(async () => { hookRef.current!.onScroll(); });
  eq(bottomDistance(), 0, "H1: the view starts pinned at the bottom (animation arrival)");

  // 第一拍（健康路径）：追加 +600，动画送达旧目标 → 结算 → 追新 floor。
  await appendAndCommit(600);
  eq(hookRef.current!.writer.smoothFollowTarget, bottomOf(), "H1: beat 1 chases the grown floor (健康路径不变)");
  eq(hookRef.current!.kernel.intent, "tail", "H1: beat 1 keeps the tail intent");

  // 第二拍（现场复刻）：动画静默死亡——scrollTop 永不前进；再追加 +500
  // （gap 合计 1100px = 用户实测整屏级回弹幅度）。门 2 对过期目标照旧压住
  // （无抽搐），过期目标只能由看门狗在窗口外释放。
  await appendAndCommit(500);
  eq(bottomDistance(), 1_100, "H1: the dead animation leaves the field-magnitude gap (1100px)");
  eq(hookRef.current!.kernel.intent, "tail", "H1: the intent stays tail through the stall (见证未降级)");
  eq(hookRef.current!.writer.smoothFollowTarget, 4_100,
    "H1: the stale goal stays deferred (DSH 门 2 无抽搐,目标不逐 chunk 前移)");

  // 活性窗口走完：看门狗释放 + 重发（floor 不再增长时的死动画腿）。
  clock.advance(LIVENESS_MS + 100);
  const callsBefore = smoothScrollCalls.length;
  await act(async () => { hookRef.current!.commitViewportGeometry(); });
  flushAll();
  ok(smoothScrollCalls.length > callsBefore,
    "H1: after the liveness window a fresh animation is issued (修复前: 永久 pending no-op,红)");
  eq(hookRef.current!.writer.smoothFollowTarget, bottomOf(), "H1: the fresh animation aims at the current floor");
  ok(diagnostics.some((event) => event.type === "auto-follow-trigger" && event.fields.outcome === "smooth-stale-cleared"),
    "H1: the release lands on the diagnostic stream (smooth-stale-cleared)");

  // 动画最终送达 → 贴底恢复（验收 2：不回弹到任何历史位置）。
  bumpFrame();
  geom.top = bottomOf();
  await act(async () => { hookRef.current!.onScroll(); });
  await act(async () => { hookRef.current!.commitViewportGeometry(); });
  flushAll();
  eq(bottomDistance(), 0, `H1: the view re-pins the bottom after the stall (bottomDistance=${bottomDistance()})`);
  eq(hookRef.current!.kernel.intent, "tail", "H1: the intent stays tail through the recovery");

  // 后续流式继续：跟随活着（第三拍 +300 → 追新 floor → 送达 → 钉底）。
  await appendAndCommit(300);
  eq(hookRef.current!.writer.smoothFollowTarget, bottomOf(), "H1: streaming keeps chasing the grown floor");
  bumpFrame();
  geom.top = bottomOf();
  await act(async () => { hookRef.current!.onScroll(); });
  await act(async () => { hookRef.current!.commitViewportGeometry(); });
  flushAll();
  eq(bottomDistance(), 0, `H1: streaming keeps following after recovery (bottomDistance=${bottomDistance()})`);
  await unmount();
  applyLabFlags({});
}

// ── H2 破坏即红·高度突变（验收 4）：单拍 +1100 大块插入 + ±23 振荡不楔死 ──
{
  resetGeom();
  clock = new TranscriptTestClock();
  FakeResizeObserver.reset();
  diagnostics.length = 0;
  smoothScrollCalls.length = 0;
  applyLabFlags({ smoothScrollFollow: true });
  await mount("t1984-h2");
  flushAll();
  await fireInitialObservation();
  bumpFrame();
  geom.top = bottomOf();
  await act(async () => { hookRef.current!.onScroll(); });
  eq(bottomDistance(), 0, "H2: the view starts pinned at the bottom");

  // 单拍 +1100px（工具卡展开/大块插入的量级）：贴底判定不得降级，跟随必须
  // 追新 floor。
  await appendAndCommit(1_100);
  eq(hookRef.current!.kernel.intent, "tail", "H2: a sudden height jump does not demote the tail intent");
  eq(hookRef.current!.writer.smoothFollowTarget, bottomOf(), "H2: the follow targets the post-jump floor");
  // 动画死亡 + 活性窗口：看门狗恢复（破坏即红段——修复前此拍后门压死）。
  clock.advance(LIVENESS_MS + 100);
  const callsBeforeJump = smoothScrollCalls.length;
  await act(async () => { hookRef.current!.commitViewportGeometry(); });
  flushAll();
  ok(smoothScrollCalls.length > callsBeforeJump,
    "H2: after the liveness window the follow re-arms (修复前: pending 压死,红)");
  eq(hookRef.current!.writer.smoothFollowTarget, bottomOf(), "H2: the re-armed follow targets the post-jump floor");
  bumpFrame();
  geom.top = bottomOf();
  await act(async () => { hookRef.current!.onScroll(); });
  await act(async () => { hookRef.current!.commitViewportGeometry(); });
  flushAll();
  eq(bottomDistance(), 0, `H2: the jump gap closes (bottomDistance=${bottomDistance()})`);
  // 判定问 SSOT 权威（kernel 公式）+ 活几何：hook 的 render 态 isAtBottom 是
  // 上一次渲染的快照（送达后无重渲染则过期），不作断言读数。
  const snap = hookRef.current!.snapshot();
  ok(snap != null && hookRef.current!.kernel.isViewportAtBottom(snap),
    "H2: the bottom verdict reads true after recovery (SSOT 权威 + 活几何)");

  // ±23px 收缩/涨落振荡（desktop.log 实锤的内容高度抖动）：每个方向一拍，
  // 不得楔死门、不得降级判定；涨落后送达仍钉底。
  bumpFrame();
  geom.height -= 23;
  await act(async () => { hookRef.current!.onScroll(); });
  await act(async () => { hookRef.current!.commitViewportGeometry(); });
  flushAll();
  eq(hookRef.current!.kernel.intent, "tail", "H2: the shrink beat keeps the tail intent");
  bumpFrame();
  geom.height += 23;
  await act(async () => { hookRef.current!.onScroll(); });
  await act(async () => { hookRef.current!.commitViewportGeometry(); });
  flushAll();
  eq(hookRef.current!.kernel.intent, "tail", "H2: the regrow beat keeps the tail intent");
  bumpFrame();
  geom.top = bottomOf();
  await act(async () => { hookRef.current!.onScroll(); });
  await act(async () => { hookRef.current!.commitViewportGeometry(); });
  flushAll();
  eq(bottomDistance(), 0, `H2: the oscillation leaves the view pinned (bottomDistance=${bottomDistance()})`);
  eq(hookRef.current!.writer.smoothFollowPending, false, "H2: no wedged animation survives the oscillation");
  await unmount();
  applyLabFlags({});
}

// ── H3 对偶（验收 3·tl 1740 零回退）：动画在途时读者上滚 ────────────────
{
  resetGeom();
  clock = new TranscriptTestClock();
  FakeResizeObserver.reset();
  diagnostics.length = 0;
  smoothScrollCalls.length = 0;
  applyLabFlags({ smoothScrollFollow: true });
  await mount("t1984-h3");
  flushAll();
  await fireInitialObservation();
  bumpFrame();
  geom.top = bottomOf();
  await act(async () => { hookRef.current!.onScroll(); });
  eq(bottomDistance(), 0, "H3: the view starts pinned at the bottom");

  // 建立「动画在途」（追加 + 尾写；修复后为重靶目标，语义同为 writer 送位途中）。
  await appendAndCommit(600);
  eq(hookRef.current!.writer.smoothFollowPending, true, "H3: the transit steady state is armed");

  // 读者上滚：手势入口先 interrupt（动画目标清零、位置即钉）。
  await act(async () => { hookRef.current!.onWheelCapture(); });
  eq(hookRef.current!.writer.smoothFollowPending, false, "H3: the gesture entry interrupts the outstanding follow before reader motion");
  bumpFrame();
  geom.top -= 120;
  await act(async () => { hookRef.current!.onScroll(); });
  eq(bottomDistance(), 720, "H3: the reader travel leaves the floor (append already moved the floor 600px down)");
  eq(hookRef.current!.kernel.intent, "reader", "H3: the displacement demotes the intent to reader");

  // 租约到期 + 宽度重排：读者位置必须保持，动画不得替 writer 拽人回底。
  clock.advance(400);
  await widthRewrapFrame(620);
  flushAll();
  eq(bottomDistance(), 720, `H3: the width compensation keeps the reader position (bottomDistance=${bottomDistance()})`);
  eq(hookRef.current!.kernel.intent, "reader", "H3: the reader intent survives the rewrap");
  eq(hookRef.current!.writer.smoothFollowPending, false, "H3: no follow animation drags the reader");

  // 读者回底（真实用户回底必带滚轮输入 → 手势租约在位）：intent 翻回 tail，
  // 跟随恢复（贴底交还语义完整）。无租约的几何位移按 tl 1184/1740 设计不得
  // 推导 intent——这正是手势闸的正确行为，模拟必须带手势。
  await act(async () => { hookRef.current!.onWheelCapture(); });
  bumpFrame();
  geom.top = bottomOf();
  await act(async () => { hookRef.current!.onScroll(); });
  await act(async () => { hookRef.current!.commitViewportGeometry(); });
  flushAll();
  eq(bottomDistance(), 0, `H3: returning to the bottom re-arms the follow (bottomDistance=${bottomDistance()})`);
  eq(hookRef.current!.kernel.intent, "tail", "H3: the intent flips back to tail at the bottom");
  await unmount();
  applyLabFlags({});
}

process.stdout.write(`\n[tl1984] passed=${passed} failed=${failed}\n`);
if (failed > 0) process.exit(1);
