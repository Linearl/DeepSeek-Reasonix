// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2017-sticky-bottom-guard.test.tsx
//
// tl2017 A 腿——贴底保护兜底（贴底族第 4 次复发，20261204 desktop.log 实锤）：
//   流式期间 tl1992 折叠写入族（compaction 卡结算 / 投影刷新 / turn_actions
//   重渲染）触发 passive restore（owner=restore，block anchor=折叠锚位
//   13051.3），把贴底视口（wheel gap=-0.7）拉离 777.7px；仲裁唯一闸是 753
//   漂移门（容差 max(320, clientHeight=1045) > 777）→ `winner=writer:restore
//   outcome=accepted` 压过 intent=reader 贴底意图，五次 bounce 全落同一锚位。
//
// 修法（本件）：TranscriptKernel.correctAnchor 贴底保护——修正前视口处于贴底
//   态（实测判定 ∨ tl1776 tailFloor witness；写入只在无手势时落地，贴底视口
//   = 读者本人而非瞬时手势）时，向上的 restore 不得压过贴底：事务以
//   `at-bottom-guard` 取消，tail 重钉同一 tick 落地（restore 后立即恢复贴底）。
//
// 验收矩阵（对照任务书 tl2017 验收 1/3）：
//   G1 主钉（破坏即红）：贴底 + passive block-anchor restore 上拉 777px →
//      仍贴底、intent 回 tail、tail 写落地（修复前：视口被拉到锚位,红）；
//   G2 witness 腿主钉：scrollHeight 缺席、视口钉在 tailFloor（follow-lag
//      形态）→ 同样拦下（修复前红）；
//   G3 对偶（reader 双向保护）：读者已上滚停在历史位（离底远）→ restore
//      照常落锚位（753/1255 leg E 语义零回退）；
//   G4 对偶（下行/容差内）：restore 目标在当前位之下 → 不拦、照常写；
//   G5 对偶（tl1740 逃生窗）：新鲜上滚 wheel 在窗口内 → 不拦（上滚逃离不被
//      拽回，tl1740 强制重启事故形态零回退）；
//   G6 日志面：at-bottom-guard 翻转落 bounce 诊断流（可观测、非静默）；
//   G7 tl1984 零回归对偶：tail 类写在守卫前后路径逐字节一致（贴底写入
//      no-op、流式增高 tail follow 照常）。

import { JSDOM } from "jsdom";
import { TranscriptKernel, TRANSCRIPT_BOTTOM_THRESHOLD_PX, type ScrollTransaction } from "../lib/transcriptKernel";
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

// 现场形态（诊断报告 16:05:52 bounce seq=1306）：h≈14874 / ch≈1045 / floor=13829，
// 折叠锚位 block top=13051.3（≈ fold plan start=928 的段边界），pullback=777.7px。
const SCENE_HEIGHT = 14_874;
const SCENE_CLIENT = 1_045;
const SCENE_FLOOR = SCENE_HEIGHT - SCENE_CLIENT; // 13829
const FOLD_ANCHOR_TOP = 13_051.3;

function makeScroller(height: number, clientHeight: number): StubScroller {
  const el = document.createElement("div");
  let top = 0;
  let currentHeight = height;
  Object.defineProperty(el, "clientHeight", { configurable: true, value: clientHeight });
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
  flips: { source: string; outcome?: string; prevIntent?: string; nextIntent?: string }[];
};

function makeHarness(scroller?: StubScroller): Harness {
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
          prevIntent: fields.prevIntent === undefined ? undefined : String(fields.prevIntent),
          nextIntent: fields.nextIntent === undefined ? undefined : String(fields.nextIntent),
        });
      }
    },
  });
  const kernel = new TranscriptKernel({ clock, emit: () => undefined, trace: tracer });
  const writer = new TranscriptViewportWriter({ trace: tracer, now: () => clock.time, smoothFollow: () => false });
  const sc = scroller ?? makeScroller(SCENE_HEIGHT, SCENE_CLIENT);
  kernel.replaceSurface("s");
  writer.attach(sc.el, kernel.generation);
  kernel.connectWriter(writer.write);
  return { clock, kernel, writer, scroller: sc, flips };
}

// begin 的非空收窄：本 harness 无手势、无在飞事务，begin 不应返回 null；
// 万一为 null 记一次失败并返回哨兵事务（correctAnchor 按 id 不匹配安全空转），
// 后续断言各自记录真实读数。
function requireTransaction(tx: ScrollTransaction | null, label: string): ScrollTransaction {
  if (!tx) {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
    process.exitCode = 1;
    return { id: -1, generation: 0, geometryRevision: 0, kind: "restore", status: "cancelled" };
  }
  return tx;
}

// 贴底 + passive restore 事务（beginAnchorRestore 的 reader 分支同型）。
function beginPassiveRestore(harness: Harness): ScrollTransaction {
  return requireTransaction(harness.kernel.begin(
    "restore",
    { kind: "block", blockKey: "fold-anchor", offsetPx: 0 },
    { passive: true },
  ), "beginPassiveRestore: the restore transaction began");
}

// 直接 begin 形态的共用包装（G4/G5/G6 用）。
function beginRestore(harness: Harness, blockKey: string): ScrollTransaction {
  return requireTransaction(harness.kernel.begin(
    "restore",
    { kind: "block", blockKey, offsetPx: 0 },
    { passive: true },
  ), `beginRestore(${blockKey}): the restore transaction began`);
}

const blockTopFoldAnchor = () => FOLD_ANCHOR_TOP;

process.stdout.write("\n[tl2017] A 腿：correctAnchor 贴底保护（kernel 单元层）\n");

// ── G1 主钉（破坏即红）：贴底 + restore 上拉 777px → 仍贴底 ─────────────
{
  const harness = makeHarness();
  harness.scroller.setTop(SCENE_FLOOR); // 贴底（gap=0）
  const transaction = beginPassiveRestore(harness);
  eq(harness.kernel.intent, "reader", "G1: the passive block restore demoted the intent to reader (现场形态)");
  const synced = harness.kernel.correctAnchor(transaction, blockTopFoldAnchor, {
    scrollTop: SCENE_FLOOR,
    scrollHeight: SCENE_HEIGHT,
    clientHeight: SCENE_CLIENT,
    visibleBlocks: [{ key: "fold-anchor", top: FOLD_ANCHOR_TOP, bottom: FOLD_ANCHOR_TOP + 200 }],
    tailFloor: SCENE_FLOOR,
  });
  eq(synced, false, "G1: the restore correction is refused (修复前: accepted,红)");
  eq(harness.scroller.el.scrollTop, SCENE_FLOOR, "G1: the viewport stays pinned at the bottom (贴底不丢)");
  eq(harness.kernel.intent, "tail", "G1: the intent returns to tail (跟随恢复)");
  eq(harness.kernel.atBottom, true, "G1: the bottom verdict reads pinned");
  // restore 后立即恢复贴底：同一 tick 内 tail 写已落地（sync instant path）。
  eq(harness.scroller.el.scrollTop, SCENE_FLOOR, "G1: the tail re-pin landed in the same tick");
  ok(harness.flips.some((flip) => flip.source === "kernel.at-bottom-guard" && flip.outcome === "at-bottom-guard"
    && flip.prevIntent === "reader" && flip.nextIntent === "tail"),
    "G1: the guard flip is traced reader->tail (非静默)");
  // 事务以 at-bottom-guard 收场（诊断流可查，bounce 打点本体未动）。
  eq(transaction?.status, "cancelled", "G1: the restore transaction finished cancelled");
}

// ── G2 witness 腿主钉：scrollHeight 缺席 + 视口钉在 tailFloor ────────────
{
  const harness = makeHarness();
  harness.scroller.setTop(SCENE_FLOOR);
  const transaction = beginPassiveRestore(harness);
  const synced = harness.kernel.correctAnchor(transaction, blockTopFoldAnchor, {
    scrollTop: SCENE_FLOOR,
    clientHeight: SCENE_CLIENT,
    visibleBlocks: [{ key: "fold-anchor", top: FOLD_ANCHOR_TOP, bottom: FOLD_ANCHOR_TOP + 200 }],
    tailFloor: SCENE_FLOOR,
  });
  eq(synced, false, "G2: the tail-floor witness alone pins the guard (修复前红)");
  eq(harness.scroller.el.scrollTop, SCENE_FLOOR, "G2: the viewport stays at the floor");
  eq(harness.kernel.intent, "tail", "G2: tail intent restored");
}

// ── G3 对偶（验收 3 reader 双向保护）：读者已停在历史位 → restore 照常 ──
{
  const harness = makeHarness();
  const readerTop = 13_200; // 读者停驻位（离底 629px——合法停驻，非贴底）
  harness.scroller.setTop(readerTop);
  const transaction = beginPassiveRestore(harness);
  const synced = harness.kernel.correctAnchor(transaction, blockTopFoldAnchor, {
    scrollTop: readerTop,
    scrollHeight: SCENE_HEIGHT,
    clientHeight: SCENE_CLIENT,
    visibleBlocks: [{ key: "fold-anchor", top: FOLD_ANCHOR_TOP, bottom: FOLD_ANCHOR_TOP + 200 }],
    tailFloor: SCENE_FLOOR,
  });
  eq(synced, true, "G3: a reader parked in history keeps the anchor restore (753 语义零回退)");
  eq(harness.scroller.el.scrollTop, FOLD_ANCHOR_TOP, "G3: the anchor position is honored");
  eq(harness.kernel.intent, "reader", "G3: the reader intent stays untouched");
}

// ── G4 对偶：restore 目标在当前位之下（下行）→ 不拦 ─────────────────────
{
  const harness = makeHarness();
  harness.scroller.setTop(12_900); // 锚位在读者当前位之下：下行修正
  const transaction = beginPassiveRestore(harness);
  const synced = harness.kernel.correctAnchor(transaction, blockTopFoldAnchor, {
    scrollTop: 12_900,
    scrollHeight: SCENE_HEIGHT,
    clientHeight: SCENE_CLIENT,
    visibleBlocks: [{ key: "fold-anchor", top: FOLD_ANCHOR_TOP, bottom: FOLD_ANCHOR_TOP + 200 }],
    tailFloor: SCENE_FLOOR,
  });
  eq(synced, true, "G4: a downward restore writes normally (不拦)");
  eq(harness.scroller.el.scrollTop, FOLD_ANCHOR_TOP, "G4: the downward target landed");
}

// ── G5 对偶（tl1740 逃生窗）：新鲜上滚 wheel → 不拦 ─────────────────────
{
  const harness = makeHarness();
  harness.scroller.setTop(SCENE_FLOOR);
  harness.kernel.noteWheelScrollUp(); // 读者刚刚表达上滚意图
  const transaction = beginPassiveRestore(harness);
  const synced = harness.kernel.correctAnchor(transaction, blockTopFoldAnchor, {
    scrollTop: SCENE_FLOOR,
    scrollHeight: SCENE_HEIGHT,
    clientHeight: SCENE_CLIENT,
    visibleBlocks: [{ key: "fold-anchor", top: FOLD_ANCHOR_TOP, bottom: FOLD_ANCHOR_TOP + 200 }],
    tailFloor: SCENE_FLOOR,
  });
  eq(synced, true, "G5: a fresh upward wheel keeps the tl1740 escape hatch (不拽回底)");
  eq(harness.scroller.el.scrollTop, FOLD_ANCHOR_TOP, "G5: the restore lands for the escaping reader");
  // 窗口过后同样的场景必须被拦（守卫回到岗位）。
  const harness2 = makeHarness();
  harness2.scroller.setTop(SCENE_FLOOR);
  harness2.kernel.noteWheelScrollUp();
  harness2.clock.advance(321); // > WHEEL_INTENT_WINDOW_MS(320)
  const transaction2 = beginPassiveRestore(harness2);
  const synced2 = harness2.kernel.correctAnchor(transaction2, blockTopFoldAnchor, {
    scrollTop: SCENE_FLOOR,
    scrollHeight: SCENE_HEIGHT,
    clientHeight: SCENE_CLIENT,
    visibleBlocks: [{ key: "fold-anchor", top: FOLD_ANCHOR_TOP, bottom: FOLD_ANCHOR_TOP + 200 }],
    tailFloor: SCENE_FLOOR,
  });
  eq(synced2, false, "G5: past the tl1740 window the guard is armed again");
  eq(harness2.scroller.el.scrollTop, SCENE_FLOOR, "G5: the viewport stays pinned after the window");
}

// ── G6 容差对偶：目标在容差内的上拉不算 pullback ─────────────────────────
{
  const harness = makeHarness();
  harness.scroller.setTop(SCENE_FLOOR);
  const transaction = beginRestore(harness, "near-block");
  const nearTop = SCENE_FLOOR - TRANSCRIPT_BOTTOM_THRESHOLD_PX; // 恰在容差线上
  const synced = harness.kernel.correctAnchor(transaction, () => nearTop, {
    scrollTop: SCENE_FLOOR,
    scrollHeight: SCENE_HEIGHT,
    clientHeight: SCENE_CLIENT,
    visibleBlocks: [{ key: "near-block", top: nearTop, bottom: nearTop + 200 }],
    tailFloor: SCENE_FLOOR,
  });
  eq(synced, true, "G6: an within-tolerance upward correction is not a pullback (不拦)");
}

// ── G7 tail 类写零回归对偶（tl1984 语义不回退）───────────────────────────
{
  const harness = makeHarness();
  // 流式增高 + tail follow 照常落底。
  harness.scroller.setTop(SCENE_FLOOR);
  const landed = harness.kernel.scrollToTail();
  eq(landed, true, "G7: the tail-class write path is untouched (逐字节)");
  eq(harness.scroller.el.scrollTop, SCENE_FLOOR, "G7: tail follow lands at the floor as before");
  harness.scroller.setHeight(SCENE_HEIGHT + 500);
  const landed2 = harness.kernel.scrollToTail();
  eq(landed2, true, "G7: growth + tail write still lands the new floor");
  eq(harness.scroller.el.scrollTop, SCENE_FLOOR + 500, "G7: the new floor is honored");
}

process.stdout.write(`\n[tl2017] A 腿：${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exitCode = 1;
