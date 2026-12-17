// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2287-tab-switch-instant-landing.test.tsx
//
// tl2287 — 切换非活跃 tab 必然触发滚底动画：tail 恢复落底改瞬时定位。
//
// 病灶（desktop.log 20261216 实锤）：切到一个非活跃（不在流式输出）的 tab，
// 该 tab 内容本来就在底部，但切换后必见一次「从上方某个位置往下滚到底」的
// 动画——seq=334 `writer.tail-follow top=7932→12333 moved=4401 anim=1`、
// seq=338 `moved=661 anim=1`（history rebase 形态）。对照：正常流式跟随
// seq=339/340 moved=52/20（小幅无感）。动画只在切换后首帧出现。
//
// 根因：tab 切换恢复链（replaceSurface → restoreLanding，tl1187/tl1204/tl1341
// 协议）的 tail 落底写与流式跟随写共用同一 writer 写形态（owner=tail-follow、
// offset=∞）。tl1165 smooth follow 只看「isTailClass && smoothOn &&
// floorGap>4」就把这类写 smooth 化——tl1187 template 的原始语义是
// 「lands on the bottom synchronously」，smooth 动画属于流式跟随场景，切换
// 恢复被误伤。两条日志形态对应两条恢复路线：
//   慢路径（P1）：mount 后 deferred restoreLanding（tl1341 链 b）tail 写；
//   快路径钳制（P2）：switch tick restoreLanding 被 defer 门拦住，settle
//   Geometry 的 tail-sync subsidy 首笔写（seq=334 形态）。
//
// 修法：kernel 一次性 armed（tailLandingPending）——replaceSurface 恢复锚=
// tail（或 restoreLanding measured demotion）时置位，由第一笔 accepted
// tail-class 写消费（该写 request.landing=true，writer 跳过 smooth 门直接
// 瞬时落位）；读者真位移 / scrollToTail / detach 提前解除。语义=
// 「上次在底 → 切回瞬时在底」；第二笔起的流式跟随写恢复 tl1165 smooth。
//
// 验收（任务书）：①切非活跃 tab 无动画直接呈底；②离开时在中部切回恢复中
// 部不拉底；③流式中 tab 切换/切回行为不回归；④流式 smooth 语义不受影响。
// 本文件同时钉住红证形态：摘掉 writer 的 landing 豁免 → P1/P2 红（动画发起）。
//
// R2（20261217 用户实测证伪 R1 后拍板）：「恢复瞬时落底」只对真贴底 tab
// 成立；未贴底 tab（阅读位 M 在中间）切过去被拉底=第二条无条件滚底路径，
// 包158 返修1053。两条切面伪影拉底路径（P8 破坏即红）：
//   P8a tl1241 measured demotion——hydrate 帧 restoreLanding 实测「贴底」
//       （实为出向遗留 scrollTop/钳制伪影）→ block 锚被降级归 tail 且存储
//       锚被覆盖（此后每次切回都拉底）；
//   P8b tl2017/tl2131 guard——settle 带 viewport 事实，伪影贴底被读成「读者
//       钉在底」→ restore 被 cancel + tail re-pin。
// R2 修法：demotion 删除（实测入参移除）+ 两 guard 对切面恢复首笔校正退出
// （surfaceRestoreFirst scope）。R2 语义=tab 滚动位置按 tab 记忆恢复：两路
// 径都必须恢复 M（scrollTop≈M 且 !=底）、零 tail 写、零动画、armed 不置位。

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { useTranscriptKernel } from "../lib/useTranscriptKernel";
import { applyLabFlags } from "../lib/labFlags";
import type { TranscriptKernel, TranscriptViewportSnapshot } from "../lib/transcriptKernel";
import type { TranscriptScrollWriteRecord } from "../lib/transcriptScrollProbe";

let passed = 0;
let failed = 0;
function ok(condition: unknown, label: string) {
  if (condition) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}
function eq(actual: unknown, expected: unknown, label: string) {
  const good = actual === expected;
  ok(good, good ? label : `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", { pretendToBeVisual: true, url: "http://localhost/" });
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);

// tl1984 同款浏览器语义 stub：smooth 挂起动画目标（scrollTop 不立即移动），
// instant 即时定位——动画是否发起由 scrollTop 是否移动 + follower 目标判定。
type ScrollCall = { top: number; behavior: string };
const proto = dom.window.HTMLElement.prototype as unknown as Record<string, unknown>;
proto.scrollTo = function scrollStub(this: HTMLElement, arg: ScrollCall) {
  if (arg.behavior !== "smooth") this.scrollTop = arg.top;
};

const writes: TranscriptScrollWriteRecord[] = [];
(window as unknown as { __REASONIX_TRANSCRIPT_SCROLL_WRITE__?: (write: TranscriptScrollWriteRecord) => void })
  .__REASONIX_TRANSCRIPT_SCROLL_WRITE__ = (write) => writes.push(write);

// 复用滚动容器：scrollTop 保留上一个会话的值（真实 tab 切换语义）。
const geom = { height: 0, client: 500, top: 0, heightReady: true };
function attachGeometry(el: HTMLElement): void {
  Object.defineProperty(el, "clientHeight", { configurable: true, get: () => geom.client });
  Object.defineProperty(el, "scrollHeight", { configurable: true, get: () => (geom.heightReady ? geom.height : Number.NaN) });
  Object.defineProperty(el, "scrollTop", {
    configurable: true,
    get: () => geom.top,
    set: (value: number) => { geom.top = value; },
  });
  // tl2287 P8: jsdom has no layout, so the hook's blockTop() (and the settle
  // blank check) need a fake transcript block spanning the whole content plus
  // a viewport rect whose top mirrors the live scrollTop — blockTop("blk-0")
  // then answers 0 (the content coordinate), and the switch-back block
  // restore can WRITE the stored position M through the writer instead of
  // dying on "anchor-missing" against an empty DOM.
  const fakeBlock = {
    dataset: { transcriptBlockKey: "blk-0" },
    getBoundingClientRect: () => ({ top: 0, left: 0, bottom: geom.height, right: 800, width: 800, height: geom.height }),
  } as unknown as HTMLElement;
  const elWithDom = el as unknown as {
    querySelectorAll: (selector: string) => Element[];
    getBoundingClientRect: () => { top: number; left: number; bottom: number; right: number; width: number; height: number };
  };
  elWithDom.querySelectorAll = (selector: string) => (selector === "[data-transcript-block-key]" ? [fakeBlock] : []);
  elWithDom.getBoundingClientRect = () => ({ top: geom.top, left: 0, bottom: geom.top + geom.client, right: 800, width: 800, height: geom.client });
}
const bottomOf = () => geom.height - geom.client;

type Handle = {
  kernel: TranscriptKernel;
  writer: { smoothFollowTarget: number | null; smoothFollowPending: boolean };
  restoreLanding: () => boolean;
  commitViewportGeometry: (covered?: boolean, beforePaint?: boolean) => void;
  scrollToBottom: () => void;
};
let handle: Handle | null = null;
const geomBound = new WeakSet<Element>();

function Harness({ sessionKey, geometryRevision }: { sessionKey: string; geometryRevision: string }) {
  const hook = useTranscriptKernel({ sessionKey, geometryRevision });
  handle = {
    kernel: hook.kernel,
    writer: hook.writer,
    restoreLanding: hook.restoreLanding,
    commitViewportGeometry: hook.commitViewportGeometry,
    scrollToBottom: hook.scrollToBottom,
  };
  return <div
    ref={(node) => {
      hook.scrollRef.current = node;
      if (node && !geomBound.has(node)) { geomBound.add(node); attachGeometry(node); }
    }}
  />;
}

const rootElement = document.getElementById("root");
if (!rootElement) throw new Error("missing root");
const root: Root = createRoot(rootElement);

async function render(sessionKey: string, revision: string): Promise<void> {
  await act(async () => { root.render(<Harness sessionKey={sessionKey} geometryRevision={revision} />); });
}
async function flushFrames(count = 3): Promise<void> {
  for (let index = 0; index < count; index += 1) {
    await act(async () => { await new Promise<void>((resolve) => dom.window.requestAnimationFrame(() => resolve())); });
  }
}

function snap(top: number, height: number): TranscriptViewportSnapshot {
  return { scrollTop: top, scrollHeight: height, clientHeight: geom.client, visibleBlocks: [{ key: "blk-0", top: 0, bottom: height }] };
}
function parkAtBottom(kernel: TranscriptKernel, height: number): void {
  const top = height - geom.client;
  kernel.beginUserGesture(snap(top, height), "native");
  kernel.observeNativeScroll(snap(top, height));
  kernel.endUserGesture();
}
function scrollUpTo(kernel: TranscriptKernel, top: number, height: number): void {
  kernel.beginUserGesture(snap(top, height), "native");
  kernel.observeNativeScroll(snap(top, height));
  kernel.endUserGesture();
}
/** smooth 动画是否在本次写入窗口内发起（发起=产生 smooth-follow 记录）。 */
const smoothWritesSince = (from: number) =>
  writes.slice(from).filter((write) => write.outcome === "smooth-follow" || write.outcome === "smooth-follow-pending");

process.stdout.write("\n[tl2287] tab-switch restore landing must be instant (hook layer, smooth flag ON)\n");
applyLabFlags({ smoothScrollFollow: true });

// --- P1 主钉（破坏即红）：慢路径两段式 —— mount 后 deferred landing 写必须
//     瞬时落底，不发起 smooth 动画（tl1341 L1/L2 场景 + flag 开 + gap>4）。 ---
{
  writes.length = 0;
  geom.heightReady = true;
  geom.height = 10000; geom.top = 9500;
  await render("tab:A", "rev-a");
  parkAtBottom(handle!.kernel, 10000);
  eq(handle!.kernel.intent, "tail", "P1: A parked at the bottom owns the tail");

  geom.height = 2000; geom.top = 1500;
  await render("tab:B", "rev-b");
  parkAtBottom(handle!.kernel, 2000);

  // 切回 A：commit 1（切面，scroller 仍是 B 的几何）。
  writes.length = 0;
  geom.height = 2000; geom.top = 1500;
  await render("tab:A", "rev-b2");
  eq(handle!.kernel.tailLandingPending, true, "P1: the tail restore arms the one-shot instant landing");
  eq(smoothWritesSince(0).length, 0, "P1: the switch commit issues no smooth write against the outgoing geometry");

  // commit 2（A 的块窗口挂载）：scrollHeight 变 A 的真实高度，scrollTop 保留
  // 在 B 的底（1500）——落底写 gap=8000，修复前=smooth 动画（用户所见 4401px
  // 动画同形态）。
  geom.height = 10000;
  const writesBeforeMount = writes.length;
  await render("tab:A", "rev-b2");
  await act(async () => { handle!.commitViewportGeometry(undefined, true); });
  const mountWrites = writes.slice(writesBeforeMount);
  const landing = mountWrites.find((write) => write.kind === "pinTail" && write.outcome === "accepted");
  ok(landing != null, "P1: the mount commit lands through the single writer");
  eq(landing?.owner, "tail-follow", "P1: the landing owner is tail-follow");
  eq(geom.top, bottomOf(), "P1: the view IS at the bottom in the same commit (instant, not animating)");
  eq(smoothWritesSince(writesBeforeMount).length, 0, "P1: no smooth follow write was issued on the landing path");
  eq(handle!.writer.smoothFollowTarget, null, "P1: no outstanding smooth target survives the landing");
  eq(handle!.kernel.tailLandingPending, false, "P1: the arming is consumed by exactly the landing write");

  const writesBeforeFlush = writes.length;
  await flushFrames(3);
  eq(smoothWritesSince(writesBeforeFlush).length, 0, "P1: flushing fallback frames issues no second-stage animation");
  eq(geom.top, bottomOf(), "P1: still parked at the bottom after the flush");
}

// --- P2 主钉：快路径钳制形态（desktop.log seq=334 实锤形态）—— 切面几何即
//     真实几何但 scrollTop 被钳在 400（rebase 钳制）。switch tick 的 chain-a
//     同步 restoreLanding 直接读到本 surface 的真实 extent（geometryVersion
//     仍为 0 的旧快照语义），修复前这笔写 smooth 动画拉底；修复后瞬时落底，
//     且切面写（version=0）不消费 armed —— 交付判定留到首次几何观察之后。 ---
{
  writes.length = 0;
  geom.height = 10000; geom.top = 9500;
  await render("tab:C", "rev-c");
  parkAtBottom(handle!.kernel, 10000);

  geom.height = 2000; geom.top = 1500;
  await render("tab:D", "rev-d");
  parkAtBottom(handle!.kernel, 2000);

  // 切回 C：切面时刻几何已是 C 的真实 extent（同布局复用），但 scrollTop 被
  // 内容重排钳制到 400 —— gap=9100。
  writes.length = 0;
  geom.height = 10000; geom.top = 400;
  await render("tab:C", "rev-c2");
  eq(geom.top, bottomOf(), "P2: the switch tick's chain-a landing puts the view at the bottom INSTANTLY");
  eq(smoothWritesSince(0).length, 0, "P2: no smooth follow write on the switch tick (seq=334 形态消除)");
  eq(handle!.writer.smoothFollowTarget, null, "P2: no outstanding smooth target");
  eq(handle!.kernel.tailLandingPending, true, "P2: a version-0 (switch-tick) write does not consume the arming");

  // 首次几何观察（settle pass, version=1）后的首笔写消费 armed。
  await act(async () => { handle!.commitViewportGeometry(undefined, true); });
  eq(handle!.kernel.tailLandingPending, false, "P2: the first post-observation write consumes the arming");
  eq(geom.top, bottomOf(), "P2: still parked at the bottom after the settle pass");
  eq(smoothWritesSince(0).length, 0, "P2: the whole fast-path round trip stays animation-free");
}

// --- P3 任务书验收 2 对偶：离开时在中部（block 锚）→ 切回恢复中部位置，
//     不强制拉底（tl1341 L4 红线 + flag 开）。 ---
{
  writes.length = 0;
  geom.height = 2000; geom.top = 400;
  await render("tab:R", "rev-r");
  scrollUpTo(handle!.kernel, 400, 2000);
  eq(handle!.kernel.intent, "reader", "P3: R parked as reader");
  eq(handle!.kernel.tailLandingPending, false, "P3: a block-anchor restore never arms the tail landing");

  geom.height = 1200; geom.top = 300;
  await render("tab:B", "rev-b");
  await flushFrames(2);

  const writesBeforeReturn = writes.length;
  geom.height = 2000; geom.top = 400;
  await render("tab:R", "rev-r");
  await flushFrames(3);
  eq(geom.top, 400, "P3: the returning reader keeps its exact position (not yanked to the bottom)");
  eq(handle!.kernel.intent, "reader", "P3: intent stays reader after the round trip");
  ok(!writes.slice(writesBeforeReturn).some((write) => write.kind === "pinTail" && write.outcome === "accepted"),
    "P3: no tail write exists on the reader's restore path");
  eq(handle!.writer.smoothFollowTarget, null, "P3: no smooth target on the reader restore path");
}

// --- P4 对偶（tl1165/tl1984 流式 smooth 语义）：armed 消费后的流式增长
//     tail 写仍走 smooth follow —— 修复只豁免切换恢复那一笔。 ---
{
  writes.length = 0;
  geom.height = 2000; geom.top = 1500;
  await render("tab:S", "rev-s");
  parkAtBottom(handle!.kernel, 2000);
  // 首次几何观察后的 settle 首写消费 armed（此后进入流式常态）。
  await act(async () => { handle!.commitViewportGeometry(undefined, true); });
  eq(handle!.kernel.tailLandingPending, false, "P4: the streaming follow runs with the arming already consumed");

  geom.height = 2400; // 流式 chunk 增长 400 → floor 1900
  const writesBeforeStream = writes.length;
  await act(async () => { handle!.commitViewportGeometry(undefined, true); });
  eq(handle!.writer.smoothFollowTarget, bottomOf(), "P4: a streaming growth write rides the smooth follow");
  eq(handle!.writer.smoothFollowPending, true, "P4: the follow animation is outstanding (streaming steady state)");
  eq(geom.top, 1500, "P4: the smooth animation suspends the target (scrollTop stays until the engine animates)");
  ok(smoothWritesSince(writesBeforeStream).length >= 1, "P4: the smooth write is visible on the diagnostic stream");
}

// --- P5 对偶（scrollToTail 用户滚底）：显式滚底保留 tl1165 动画体验 ---
{
  writes.length = 0;
  geom.heightReady = true;
  geom.height = 800; geom.top = 300;
  await render("tab:Q", "rev-q");
  parkAtBottom(handle!.kernel, 800);
  // 初始挂载/首会话的 armed 已被 settle 首写消费（瞬时落底=首帧语义）。
  eq(handle!.kernel.tailLandingPending, false, "P5: the initial session's arming is consumed by its settle write");
  // 模拟内容长高 + 视口停在中部（读者刚回底按钮前被钳/滚离）。
  geom.height = 2400; geom.top = 150;
  const writesBeforeJump = writes.length;
  await act(async () => { handle!.scrollToBottom(); });
  eq(handle!.writer.smoothFollowTarget, bottomOf(), "P5: the explicit jump keeps its smooth animation");
  ok(smoothWritesSince(writesBeforeJump).length >= 1, "P5: the jump write rode the smooth follow");
}

// --- P6 对偶（gap≤4 近底容差）：切回时已在底 —— 首笔写 no-op/≤4 gap 瞬时
//     落定（tl1165 既有容差不变），无 smooth 目标。 ---
{
  writes.length = 0;
  geom.height = 2000; geom.top = 1500;
  await render("tab:F", "rev-f");
  parkAtBottom(handle!.kernel, 2000);

  geom.height = 2400; geom.top = 1900;
  await render("tab:G", "rev-g");
  parkAtBottom(handle!.kernel, 2400);

  // 切回 F：几何即真实几何，视口已在其底（gap=0）。
  writes.length = 0;
  geom.height = 2000; geom.top = 1500;
  await render("tab:F", "rev-f2");
  await flushFrames(2);
  eq(geom.top, bottomOf(), "P6: the view stays at its own bottom");
  ok(!smoothWritesSince(0).some((write) => write.outcome === "smooth-follow" || write.outcome === "smooth-follow-pending"),
    "P6: no smooth follow write issued for an at-bottom switch-back (near-bottom instant path unchanged)");
}

// --- P7 对偶（flag 关）：与现状逐字节一致（全部 instant）—— 修复不触
//     switch-off 路径。 ---
{
  applyLabFlags({});
  writes.length = 0;
  geom.height = 10000; geom.top = 9500;
  await render("tab:U", "rev-u");
  parkAtBottom(handle!.kernel, 10000);

  geom.height = 2000; geom.top = 1500;
  await render("tab:V", "rev-v");
  parkAtBottom(handle!.kernel, 2000);

  writes.length = 0;
  geom.height = 10000; geom.top = 400;
  await render("tab:U", "rev-u2");
  await act(async () => { handle!.commitViewportGeometry(undefined, true); });
  eq(geom.top, bottomOf(), "P7: flag-off lands the clamped view instantly (pre-tl2287 behavior)");
  ok(!smoothWritesSince(0).some((write) => write.outcome === "smooth-follow" || write.outcome === "smooth-follow-pending"),
    "P7: flag-off never touches the smooth layer (no smooth write on the diagnostic stream)");
  applyLabFlags({ smoothScrollFollow: true });
}

// --- P8 破坏即红（R2 本体，两条切面伪影拉底路径）：未贴底 tab（阅读位
//     M=4000）切走再切回，切面时刻 scrollTop 是出向 surface 的遗留值——
//     遗留比入向 extent 深，被浏览器钳到入向底（9500）=钳制伪影形态。
//     R1 前语义下两条路径都把读者拉到底（包158 返修1053）；R2 语义=tab
//     自身记忆赢，两路径都必须恢复 M 且 !=底。 ---
// 公共编排：读者 tab 在 M 驻留 → 切到贴底出向 tab → 切回（伪影 scrollTop）。
async function setupReaderSwitchBack(readerTab: string, otherTab: string, readerRev: string, otherRev: string): Promise<void> {
  geom.heightReady = true;
  geom.height = 10000; geom.top = 4000;
  await render(readerTab, readerRev);
  scrollUpTo(handle!.kernel, 4000, 10000);
  geom.top = 4000; // the mount's tail landing write put the view on the floor first; the reader scrolled up to M
  eq(handle!.kernel.intent, "reader", `${readerTab}: parked as reader at M`);
  eq(handle!.kernel.anchor.kind, "block", `${readerTab}: the reading position lives in the block anchor`);

  geom.height = 2000; geom.top = 1500;
  await render(otherTab, otherRev);
  parkAtBottom(handle!.kernel, 2000);
  await act(async () => { handle!.commitViewportGeometry(undefined, true); });

  // 切回：切面时刻 scrollTop=入向底 9500（钳制伪影），非读者阅读位。
  geom.height = 10000; geom.top = 9500;
  writes.length = 0;
  await render(readerTab, `${otherRev}-back`);
}

// P8a：tl1241 measured demotion 路径——hydrate 帧的 restoreLanding 带实测
// 几何（伪影实测=底）。R2 前：block 锚被降级归 tail+存储锚被覆盖（红形态
// =top 停在伪影底 9500、anchor=tail、pinTail 写存在）；R2 后：恢复 M。
{
  await setupReaderSwitchBack("tab:RA", "tab:RB", "rev-ra", "rev-rb");
  const kernel = handle!.kernel;
  eq(kernel.tailLandingPending, false, "P8a: a block-anchor restore never arms the tail landing");

  await act(async () => { handle!.restoreLanding(); });
  eq(geom.top, 4000, "P8a: the reader's own position M is restored (not the artifact floor)");
  ok(geom.top !== bottomOf(), "P8a: scrollTop != scrollHeight (not yanked to the bottom)");
  eq(kernel.anchor.kind, "block", "P8a: the per-tab block anchor survives (memory not overwritten by a measurement)");
  eq(kernel.intent, "reader", "P8a: intent stays reader");
  ok(!writes.some((write) => write.kind === "pinTail" && write.outcome === "accepted"),
    "P8a: no tail write exists on the switch-back restore path");
  eq(smoothWritesSince(0).length, 0, "P8a: no smooth animation on the restore path");
  await flushFrames(2);
  eq(geom.top, 4000, "P8a: still at M after flushing fallback frames");
  ok(!smoothWritesSince(0).some((write) => write.outcome === "smooth-follow" || write.outcome === "smooth-follow-pending"),
    "P8a: no second-stage animation after the restore");
}

// P8b：tl2017/tl2131 guard 路径——settle 带 viewport 事实（伪影贴底被读成
// 「读者钉在底」+ restore 目标在其上方=restorePullGuard）。R2 前：
// at-bottom-guard cancel restore + 归 tail + 同 tick re-pin（红形态=top 停
// 9500、anchor=tail、pinTail 写存在）；R2 后：surfaceRestoreFirst scope 让
// 切面恢复首笔校正照常写 M，流式 passive restore 的 guard 语义不变。
{
  await setupReaderSwitchBack("tab:RC", "tab:RD", "rev-rc", "rev-rd");
  const kernel = handle!.kernel;
  eq(kernel.tailLandingPending, false, "P8b: a block-anchor restore never arms the tail landing");

  await act(async () => { handle!.commitViewportGeometry(undefined, true); });
  eq(geom.top, 4000, "P8b: the settle pass restores M instead of re-pinning the artifact floor");
  ok(geom.top !== bottomOf(), "P8b: scrollTop != scrollHeight (the at-bottom guard did not fire)");
  eq(kernel.anchor.kind, "block", "P8b: the anchor stays block (guards scoped out of the surface-restore first correction)");
  eq(kernel.intent, "reader", "P8b: intent stays reader");
  ok(!writes.some((write) => write.kind === "pinTail" && write.outcome === "accepted"),
    "P8b: no tail re-pin write exists");
  eq(smoothWritesSince(0).length, 0, "P8b: no smooth animation on the guarded path");
  await flushFrames(2);
  eq(geom.top, 4000, "P8b: still at M after flushing fallback frames");
}

await act(async () => { root.unmount(); });
dom.window.close();

process.stdout.write(`\n[tl2287] passed=${passed} failed=${failed}\n`);
if (failed > 0) process.exit(1);
