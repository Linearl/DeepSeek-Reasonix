// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2131-restore-bottom-park-guard.test.tsx
//
// tl2131 根治件（贴底族第 6 波，20261216 desktop.log 实锤 + 根因报告
// `docs/reasonix/issues/reports/滚动回弹-writer-restore根因定位-20261216.md`）：
//   流式期间 passive restore（owner=restore）反复把「贴底/近底停驻」的读者拉回
//   流式开始前的旧锚位——writer.restore seq=298：读者 18:00:01 滚轮到底
//   （gap=0），流式长高把测量 gap 漂到 ≈50px（>4px 阈值），18:00:09 restore
//   把 top 从 10015 拉回旧锚位 9618.5（-396.5px，离开底部）；seq=299/300/301
//   同路径把停在 gap≈80-210 的读者反复拽回 10112.5。tl2017 的贴底保护拦不住：
//   实测贴底腿（gap<=4）被长高漂移打掉，tailFloor/tailDeliveryTop witness 全是
//   读者接管前的旧 follow 纪录（读者自己滚到底，writer 没有送他下去）。
//
// 修法（本件）：TranscriptKernel.correctAnchor 贴底保护加「近底停驻腿」——
//   测量 gap <= TRANSCRIPT_BOTTOM_PARK_TOLERANCE_PX(96) 的读者视作贴边停驻：
//   向上的 restore 不得执行——事务以 `bottom-park-guard` 取消，**零位移**，
//   并按 753 stale 分支同款语义把锚重锚到读者实际所看块（下一轮流式 restore
//   收敛为 no-op，299→301 的反复拽回模式终结）。与 tl2017 钉死腿的差异：
//   钉死读者要的是底部（重钉 tail），近底停驻读者要的是自己位置被_hold住
//   （拒写 + 重锚，tl2131 验收「阅读态流式长高视口零位移」）。
//
// 验收矩阵（对照 tl2131 任务书验收 1/2/3 + 1216 根因报告修复方向）：
//   P1 主钉（破坏即红）：近底停驻（gap=50，witness 全失效）+ passive restore
//      上拉 346.5px → 拒写、零位移、重锚到所看块、bottom-park-guard 落 trace
//      （修复前：restore 落地，视口被拉到锚位，红）；
//   P2 边界：gap=96（容差线上）拒写；gap=97（容差线外）照常落锚位；
//   P3 收敛（299-301 形态）：P1 拒写重锚后，下一轮流式 restore 以新锚运行
//      → no-op 落地、零位移、不再产生第二笔 bottom-park-guard；
//   P4 对偶（tl2017 零回退）：严格贴底（gap=0）→ 仍走 at-bottom-guard 重钉
//      tail（2017 语义逐字节）；
//   P5 对偶（reader 远停驻）：gap=629 → restore 照常落锚位（753/双向保护零
//      回退）；
//   P6 对偶（tl1740 逃生窗）：近底 + 新鲜上滚 wheel → 不拦；窗口过后 → 拦；
//   P7 对偶（下行修正）：锚位在读者当前位之下 → 不拦照常写；
//   P8 对偶（新鲜锚 no-op）：锚与当前位在容差内 → 正常 no-op 落地、守卫不
//      误报（无 flip 噪声）；
//   P9 对偶（viewport 缺席路径）：correctAnchor 无 viewport（restoreLanding
//      block 腿形态）→ 守卫不参与、写照常（既有语义逐字节）；
//   P10 对偶（tail 类写零回归）：流式长高 tail follow 照常落新底（tl1984）。

import { JSDOM } from "jsdom";
import {
  TranscriptKernel,
  TRANSCRIPT_BOTTOM_PARK_TOLERANCE_PX,
  type ScrollTransaction,
} from "../lib/transcriptKernel";
import { TranscriptViewportWriter } from "../lib/transcriptViewportWriter";
import { createScrollBounceTracer } from "../lib/scrollBounceTrace";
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

const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", { url: "http://localhost/" });
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
globalThis.HTMLElement = dom.window.HTMLElement;

type StubScroller = {
  el: HTMLElement;
  setHeight: (value: number) => void;
  setTop: (value: number) => void;
};

// 现场形态（根因报告 seq=298，20261216 18:00:09.668）：读者 18:00:01 滚轮到
// 底后流式长高把 gap 漂到 50px；旧锚位块 top=9618.5；pull = 9965-9618.5 = 346.5px。
const CLIENT = 1_045;
const HEIGHT = 11_060; // floor = 10015
const FLOOR = HEIGHT - CLIENT; // 10015
const ANCHOR_TOP = 9_618.5;
// 读者实际所看块（视口顶 9965 落在其中）——重锚断言用。
const EDGE_VIEW = { key: "edge-view", top: 9_890, bottom: 10_080 };

function makeScroller(): StubScroller {
  const el = document.createElement("div");
  let top = 0;
  let currentHeight = HEIGHT;
  Object.defineProperty(el, "clientHeight", { configurable: true, value: CLIENT });
  Object.defineProperty(el, "scrollHeight", {
    configurable: true,
    get: () => currentHeight,
    set: (value: number) => { currentHeight = value; },
  });
  Object.defineProperty(el, "scrollTop", {
    configurable: true,
    get: () => top,
    set: (value: number) => { top = value; },
  });
  document.body.appendChild(el);
  return { el, setHeight: (value: number) => { currentHeight = value; }, setTop: (value: number) => { top = value; } };
}

type Harness = {
  clock: TranscriptTestClock;
  kernel: TranscriptKernel;
  writer: TranscriptViewportWriter;
  scroller: StubScroller;
  flips: { source: string; outcome?: string }[];
};

function makeHarness(): Harness {
  const clock = new TranscriptTestClock();
  const flips: Harness["flips"] = [];
  const tracer = createScrollBounceTracer({
    now: () => clock.time,
    reportLog: () => undefined,
    recordDiagnostic: (type, fields) => {
      if (type === "at-bottom-flip") {
        flips.push({
          source: String(fields.source ?? ""),
          outcome: fields.outcome === undefined ? undefined : String(fields.outcome),
        });
      }
    },
  });
  const kernel = new TranscriptKernel({ clock, emit: () => undefined, trace: tracer });
  const writer = new TranscriptViewportWriter({ trace: tracer, now: () => clock.time, smoothFollow: () => false });
  const sc = makeScroller();
  kernel.replaceSurface("s");
  writer.attach(sc.el, kernel.generation);
  kernel.connectWriter(writer.write);
  return { clock, kernel, writer, scroller: sc, flips };
}

function requireTransaction(tx: ScrollTransaction | null, label: string): ScrollTransaction {
  if (!tx) {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
    process.exitCode = 1;
    return { id: -1, generation: 0, geometryRevision: 0, kind: "restore", status: "cancelled" };
  }
  return tx;
}

// beginAnchorRestore 的 reader 分支同型：passive restore，锚随调用（未传则用
// kernel.anchor）。production 里流式触发面永远走这条。
function beginPassiveRestore(harness: Harness, blockKey = "stale-anchor"): ScrollTransaction {
  return requireTransaction(harness.kernel.begin(
    "restore",
    { kind: "block", blockKey, offsetPx: 0 },
    { passive: true },
  ), `beginPassiveRestore(${blockKey}): the restore transaction began`);
}

// settle pass 同型 viewport：全几何三元组 + 可见块 + writer witness 输入。
function settleViewport(harness: Harness, tailFloor: number | null) {
  const sc = harness.scroller;
  return {
    scrollTop: sc.el.scrollTop,
    scrollHeight: sc.el.scrollHeight,
    clientHeight: CLIENT,
    visibleBlocks: [
      { key: "stale-anchor", top: ANCHOR_TOP, bottom: ANCHOR_TOP + 200 },
      { key: EDGE_VIEW.key, top: EDGE_VIEW.top, bottom: EDGE_VIEW.bottom },
    ],
    tailFloor,
  };
}

const blockTopOf = (key: string) => (key === "stale-anchor" ? ANCHOR_TOP : key === EDGE_VIEW.key ? EDGE_VIEW.top : undefined);

process.stdout.write("\n[tl2131] restore 入口近底停驻保护（kernel 单元层）\n");

// ── P1 主钉（破坏即红）：近底停驻（gap=50）+ restore 上拉 → 拒写零位移 ──
{
  const harness = makeHarness();
  harness.scroller.setTop(FLOOR - 50); // gap=50：长高把读者漂出 4px 实测阈值
  const transaction = beginPassiveRestore(harness);
  const atBottomBefore = harness.kernel.atBottom;
  eq(harness.kernel.intent, "reader", "P1: the passive block restore demoted the intent to reader (现场形态)");
  const synced = harness.kernel.correctAnchor(transaction, blockTopOf, settleViewport(harness, 8_600));
  eq(synced, false, "P1: the near-floor pullback restore is refused (修复前: accepted,红)");
  eq(harness.scroller.el.scrollTop, FLOOR - 50, "P1: the viewport keeps the reader's parked position (零位移)");
  eq(harness.kernel.intent, "reader", "P1: the reader intent is preserved (不劫持为贴底)");
  // tl1241：atBottom 是条件快照（只有真实位移观测改写它）。守卫拒写不产生
  // 位移，因此不改写它——保持修正前原值（harness 无观测即构造默认 true）。
  eq(harness.kernel.atBottom, atBottomBefore, "P1: the park branch leaves the conditional bottom snapshot untouched (tl1241)");
  eq(transaction.status, "cancelled", "P1: the restore transaction finished cancelled");
  ok(harness.flips.some((flip) => flip.source === "kernel.bottom-park-guard" && flip.outcome === "bottom-park-guard"),
    "P1: the bottom-park-guard refusal is traced (非静默)");
  // 重锚：kernel 锚 = 读者实际所看块（753 stale 分支同款语义）。
  eq(harness.kernel.anchor.kind, "block", "P1: the anchor stays a block anchor");
  if (harness.kernel.anchor.kind === "block") {
    eq(harness.kernel.anchor.blockKey, EDGE_VIEW.key, "P1: the anchor re-anchored to the block the reader is looking at");
    eq(harness.kernel.anchor.offsetPx, (FLOOR - 50) - EDGE_VIEW.top, "P1: the re-anchored offset names the parked view");
  }
}

// ── P2 边界：容差线上拒写 / 线外照常 ─────────────────────────────────────
{
  const inside = makeHarness();
  inside.scroller.setTop(FLOOR - TRANSCRIPT_BOTTOM_PARK_TOLERANCE_PX); // gap=96
  const tx = beginPassiveRestore(inside);
  const synced = inside.kernel.correctAnchor(tx, blockTopOf, settleViewport(inside, 8_600));
  eq(synced, false, "P2: gap exactly at the tolerance is refused (边界含端点)");
  eq(inside.scroller.el.scrollTop, FLOOR - TRANSCRIPT_BOTTOM_PARK_TOLERANCE_PX, "P2: the parked position is kept");

  const outside = makeHarness();
  outside.scroller.setTop(FLOOR - TRANSCRIPT_BOTTOM_PARK_TOLERANCE_PX - 1); // gap=97
  const tx2 = beginPassiveRestore(outside);
  const synced2 = outside.kernel.correctAnchor(tx2, blockTopOf, settleViewport(outside, 8_600));
  eq(synced2, true, "P2: one px past the tolerance the restore lands (不扩大化)");
  eq(outside.scroller.el.scrollTop, ANCHOR_TOP, "P2: the stale anchor lands past the band (753 语义)");
}

// ── P3 收敛（299-301 形态）：拒写重锚后下一轮流式 restore 收敛 no-op ────
{
  const harness = makeHarness();
  harness.scroller.setTop(FLOOR - 50);
  const tx = beginPassiveRestore(harness);
  harness.kernel.correctAnchor(tx, blockTopOf, settleViewport(harness, 8_600));
  const flipsAfterFirst = harness.flips.filter((flip) => flip.source === "kernel.bottom-park-guard").length;
  eq(flipsAfterFirst, 1, "P3: the first refusal is traced once");
  // 下一块流式长高（floor 10015→10065），读者未动；beginAnchorRestore 以
  // kernel.anchor（已重锚到所看块）开新 restore——settle pass 同型。
  harness.scroller.setHeight(HEIGHT + 50);
  const tx2 = harness.kernel.begin("restore", harness.kernel.anchor, { passive: true });
  const synced2 = requireTransaction(tx2, "P3: the converged restore transaction began");
  const written = harness.kernel.correctAnchor(synced2, blockTopOf, settleViewport(harness, 8_600));
  eq(written, true, "P3: the converged restore lands (no-op write accepted)");
  eq(harness.scroller.el.scrollTop, FLOOR - 50, "P3: the converged restore moves nothing (零位移)");
  const flipsAfterSecond = harness.flips.filter((flip) => flip.source === "kernel.bottom-park-guard").length;
  eq(flipsAfterSecond, 1, "P3: no second bottom-park-guard (反复拽回模式终结)");
}

// ── P4 对偶（tl2017 零回退）：严格贴底仍走 at-bottom-guard 重钉 tail ────
{
  const harness = makeHarness();
  harness.scroller.setTop(FLOOR); // gap=0 实测贴底
  const tx = beginPassiveRestore(harness);
  const synced = harness.kernel.correctAnchor(tx, blockTopOf, settleViewport(harness, null));
  eq(synced, false, "P4: the pinned restore is refused (2017 语义保持)");
  eq(harness.scroller.el.scrollTop, FLOOR, "P4: the viewport stays pinned at the floor");
  eq(harness.kernel.intent, "tail", "P4: the intent re-pins to tail");
  eq(harness.kernel.atBottom, true, "P4: the bottom verdict reads pinned");
  ok(harness.flips.some((flip) => flip.source === "kernel.at-bottom-guard" && flip.outcome === "at-bottom-guard"),
    "P4: the at-bottom-guard flip is traced (2017 路径未回退)");
}

// ── P5 对偶（reader 远停驻）：gap=629 → restore 照常落锚位 ──────────────
{
  const harness = makeHarness();
  const readerTop = FLOOR - 629;
  harness.scroller.setTop(readerTop);
  const tx = beginPassiveRestore(harness);
  const synced = harness.kernel.correctAnchor(tx, blockTopOf, settleViewport(harness, 8_600));
  eq(synced, true, "P5: a reader parked away from the floor keeps the restore (双向保护)");
  eq(harness.scroller.el.scrollTop, ANCHOR_TOP, "P5: the anchor position is honored");
  eq(harness.kernel.intent, "reader", "P5: the reader intent stays untouched");
}

// ── P6 对偶（tl1740 逃生窗）：近底 + 新鲜上滚 wheel → 不拦；过窗 → 拦 ───
{
  const fresh = makeHarness();
  fresh.scroller.setTop(FLOOR - 50);
  fresh.kernel.noteWheelScrollUp(); // 读者刚刚表达上滚意图
  const tx = beginPassiveRestore(fresh);
  const synced = fresh.kernel.correctAnchor(tx, blockTopOf, settleViewport(fresh, 8_600));
  eq(synced, true, "P6: a fresh upward wheel keeps the tl1740 escape hatch");
  eq(fresh.scroller.el.scrollTop, ANCHOR_TOP, "P6: the restore lands for the escaping reader");

  const stale = makeHarness();
  stale.scroller.setTop(FLOOR - 50);
  stale.kernel.noteWheelScrollUp();
  stale.clock.advance(321); // > WHEEL_INTENT_WINDOW_MS(320)
  const tx2 = beginPassiveRestore(stale);
  const synced2 = stale.kernel.correctAnchor(tx2, blockTopOf, settleViewport(stale, 8_600));
  eq(synced2, false, "P6: past the window the park guard is armed again");
  eq(stale.scroller.el.scrollTop, FLOOR - 50, "P6: the parked position survives the expired window");
}

// ── P7 对偶（下行修正）：锚位在读者当前位之下 → 不拦 ────────────────────
{
  const harness = makeHarness();
  harness.scroller.setTop(FLOOR - 50);
  const tx = beginPassiveRestore(harness, "below-block");
  const belowTop = FLOOR - 15; // 10000 > 9965：目标在读者下方（更靠近底）
  const synced = harness.kernel.correctAnchor(tx, (key) => (key === "below-block" ? belowTop : undefined), settleViewport(harness, 8_600));
  eq(synced, true, "P7: a downward correction writes normally (不拦)");
  eq(harness.scroller.el.scrollTop, belowTop, "P7: the downward target landed");
}

// ── P8 对偶（新鲜锚 no-op）：锚与当前位在容差内 → 守卫不误报 ────────────
{
  const harness = makeHarness();
  harness.scroller.setTop(FLOOR - 50);
  // 新鲜锚：offsetPx 命名读者停驻位（9965-9890=75），target==当前位 → no-op。
  const fresh = requireTransaction(harness.kernel.begin(
    "restore",
    { kind: "block", blockKey: EDGE_VIEW.key, offsetPx: (FLOOR - 50) - EDGE_VIEW.top },
    { passive: true },
  ), "P8: the fresh-anchor restore transaction began");
  const synced = harness.kernel.correctAnchor(fresh, (key) => (key === EDGE_VIEW.key ? EDGE_VIEW.top : undefined), settleViewport(harness, 8_600));
  eq(synced, true, "P8: a fresh-anchor no-op correction is not a pullback (守卫不误报)");
  eq(harness.scroller.el.scrollTop, FLOOR - 50, "P8: the no-op moves nothing");
  eq(harness.flips.filter((flip) => flip.source === "kernel.bottom-park-guard").length, 0, "P8: no guard flip noise on no-op pulls");
}

// ── P9 对偶（viewport 缺席路径）：restoreLanding block 腿形态零回退 ─────
{
  const harness = makeHarness();
  harness.scroller.setTop(FLOOR - 50);
  const tx = beginPassiveRestore(harness);
  // 无 viewport（tl1204 restoreLanding 的 block 腿同型）：守卫无事实可用，
  // 既有语义逐字节——写照常。
  const synced = harness.kernel.correctAnchor(tx, blockTopOf);
  eq(synced, true, "P9: a viewport-less correction keeps the pre-existing semantics (restoreLanding 面零回退)");
  eq(harness.scroller.el.scrollTop, ANCHOR_TOP, "P9: the anchor position landed");
}

// ── P10 对偶（tail 类写零回归）：流式长高 tail follow 照常落新底 ────────
{
  const harness = makeHarness();
  harness.scroller.setTop(FLOOR);
  const landed = harness.kernel.scrollToTail();
  eq(landed, true, "P10: the tail-class write path is untouched (逐字节)");
  eq(harness.scroller.el.scrollTop, FLOOR, "P10: tail follow lands at the floor as before");
  harness.scroller.setHeight(HEIGHT + 500);
  const landed2 = harness.kernel.scrollToTail();
  eq(landed2, true, "P10: growth + tail write still lands the new floor");
  eq(harness.scroller.el.scrollTop, FLOOR + 500, "P10: the new floor is honored");
}

process.stdout.write(`\n[tl2131] restore 入口近底停驻保护：${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exitCode = 1;
