// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2056r2-fence-timeout-release.test.tsx
// tl2056 R2（recovery fence 无超时释放·三层结构）前端面验收。
// 权威源：tl show 2056 body「R2 返修」章节（三层：①fence 超时兜底 ②UI 消费
// watchdog 标记 ③确认链插桩——③为纯 Go 观测面，Go 侧测试钉）。
//
// 本文件钉前端半：
//   R2-2 fired（tool_settle_watchdog，Detail 带 call=<id>）→ 该卡 unknown 态
//        离开 running spinner 翻「结果待核验」黄牌（卡级定向，回合级不动——
//        回合可能仍在合法跑后续轮次）；
//   R2-1 released（tool_settle_fence_released）→ 回合级共面翻态（r1 翻态面
//        复用）只落在「回合已收+残留工作面」形态，活回合守卫拒翻。
// 破坏即红对偶：摘 notice case 接线本文件必红（实测读数见交付报告）。

import { JSDOM } from "jsdom";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost/" });
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
try {
  Object.defineProperty(dom.window.navigator, "language", { value: "zh-CN", configurable: true });
} catch {
  /* fall back to en dict */
}

let passed = 0;
let failed = 0;
function ok(cond: boolean, label: string) {
  if (cond) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}
function eq(actual: unknown, expected: unknown, label: string) {
  const match = actual === expected;
  if (!match) process.stdout.write(`        expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`);
  ok(match, label);
}

const { initialState, reducer, applyFinalizeStallFlip, maybeApplyFenceReleasedFlip, TOOL_SETTLE_FENCE_RELEASED_NOTICE_CODE, TOOL_SETTLE_WATCHDOG_NOTICE_CODE, turnWorkingFacesPresent } = await import("../lib/useController");
import type { Item, State } from "../lib/useController";
import type { WireEvent } from "../lib/types";

type ToolItem = Extract<Item, { kind: "tool" }>;

const userItem = { kind: "user", id: "u-1", text: "干个活" } as Item;
const runningTool = { kind: "tool", id: "t-1", name: "bash", args: "{}", readOnly: false, status: "running" } as Item;
const runningTool2 = { kind: "tool", id: "t-2", name: "edit_file", args: "{}", readOnly: false, status: "running" } as Item;

function dispatch(state: State, e: WireEvent): State {
  return reducer(state, { type: "event", e });
}

function firedNotice(id: string): WireEvent {
  return { kind: "notice", code: TOOL_SETTLE_WATCHDOG_NOTICE_CODE, level: "warn", text: "tool bash result still unverified after 45s", detail: `settle_watchdog_fired call=${id}` };
}
function releasedNotice(): WireEvent {
  return { kind: "notice", code: TOOL_SETTLE_FENCE_RELEASED_NOTICE_CODE, level: "info", text: "tool bash result stayed unverified; its pending review record was released automatically", detail: "settle_watchdog_timeout" };
}

// ── wire 契约钉 ──────────────────────────────────────────────
eq(TOOL_SETTLE_FENCE_RELEASED_NOTICE_CODE, "tool_settle_fence_released", "wire contract: release code literal matches Go side");
eq(TOOL_SETTLE_WATCHDOG_NOTICE_CODE, "tool_settle_watchdog", "wire contract: fired code literal matches Go side");

// ── R2-2：fired notice → 卡级定向翻黄牌（回合级不动）──────────────
{
  const before = { ...initialState, running: true, turnActive: true, items: [userItem, runningTool, runningTool2] };
  const after = dispatch(before, firedNotice("t-1"));
  const flipped = after.items.find((it) => it.id === "t-1") as ToolItem;
  const untouched = after.items.find((it) => it.id === "t-2") as ToolItem;
  eq(flipped.status, "unverified", "R2-2: fired card flips to unverified (黄牌出现)");
  eq(untouched.status, "running", "R2-2: sibling running card untouched (卡级定向)");
  eq(after.running, true, "R2-2: turn-level faces untouched (回合可能仍在合法跑)");
  eq(after.turnActive, true, "R2-2: turnActive untouched");
  eq(after.finalizeStall, undefined, "R2-2: no episode marker on a live turn");
  const noticeItems = after.items.filter((it) => it.kind === "notice" && (it as { code?: string }).code === TOOL_SETTLE_WATCHDOG_NOTICE_CODE);
  eq(noticeItems.length, 1, "R2-2: fired notice line still renders");
}
// fired 无 call 关联字段 → 零翻态（防御）。
{
  const before = { ...initialState, running: true, items: [userItem, runningTool] };
  const after = dispatch(before, { kind: "notice", code: TOOL_SETTLE_WATCHDOG_NOTICE_CODE, level: "warn", text: "no call id" });
  const card = after.items.find((it) => it.id === "t-1") as ToolItem;
  eq(card.status, "running", "R2-2: fired without call= must not flip");
}
// fired 指向未知 id / 非运行卡 → 零翻态。
{
  const settled = { ...initialState, running: false, items: [userItem, { kind: "tool", id: "t-9", name: "bash", args: "{}", readOnly: false, status: "done" } as Item] };
  const after = dispatch(settled, firedNotice("t-9"));
  const card = after.items.find((it) => it.id === "t-9") as ToolItem;
  eq(card.status, "done", "R2-2: terminal card untouched by fired flip");
}

// ── R2-1：released notice → 回合级共面翻态（仅回合已收+残留工作面）────
{
  const residual: State = { ...initialState, running: false, turnActive: false, items: [userItem, runningTool] };
  ok(turnWorkingFacesPresent(residual), "precondition: residual running tool item is a working face");
  const after = dispatch(residual, releasedNotice());
  const tool = after.items.find((it) => it.id === "t-1") as ToolItem;
  eq(tool.status, "unverified", "R2-1: residual running card falls to unverified");
  eq(after.running, false, "R2-1: running stays false");
  eq(after.cancellable, false, "R2-1: cancellable falls to false");
  eq(after.finalizeStall, true, "R2-1: finalizeStall episode marker set");
  eq(turnWorkingFacesPresent(after), false, "R2-1: no working face left (fold header leaves 工作中)");
  const noticeItems = after.items.filter((it) => it.kind === "notice" && (it as { code?: string }).code === TOOL_SETTLE_FENCE_RELEASED_NOTICE_CODE);
  eq(noticeItems.length, 1, "R2-1: release notice line still renders");
}
// 活回合守卫：running=true（回合仍在跑，fence 只是它早前一轮的残留）→ 拒翻。
{
  const live = { ...initialState, running: true, turnActive: true, items: [userItem, runningTool] };
  const after = dispatch(live, releasedNotice());
  const tool = after.items.find((it) => it.id === "t-1") as ToolItem;
  eq(tool.status, "running", "R2-1: live turn guard holds (card untouched)");
  eq(after.finalizeStall, undefined, "R2-1: live turn guard holds (no episode marker)");
}
// 正常收尾（无残留工作面）→ 零翻态。
{
  const settled = { ...initialState, running: false, turnActive: false, items: [userItem, { kind: "tool", id: "t-2", name: "bash", args: "{}", readOnly: false, status: "done" } as Item] };
  const after = dispatch(settled, releasedNotice());
  eq(after.finalizeStall, undefined, "R2-1: settled turn untouched");
  eq(after.running, false, "R2-1: settled state stays settled");
}
// 用户门豁免：approval 挂起时拒翻。
{
  const gated: State = { ...initialState, running: false, turnActive: false, approval: { id: "p-1", kind: "approval" } as State["approval"], items: [userItem, runningTool] };
  const after = dispatch(gated, releasedNotice());
  const tool = after.items.find((it) => it.id === "t-1") as ToolItem;
  eq(tool.status, "running", "R2-1: user gate holds (card untouched)");
}
// 其它 code 零误伤。
{
  const before = { ...initialState, running: false, turnActive: false, items: [userItem, runningTool] };
  const after = dispatch(before, { kind: "notice", code: "some_other_notice", level: "info", text: "普通通知" });
  const tool = after.items.find((it) => it.id === "t-1") as ToolItem;
  eq(tool.status, "running", "unrelated notice must not flip");
  eq(after.finalizeStall, undefined, "unrelated notice must not mark episode");
}
// 幂等：released 二次到达（工作面已收）→ no-op。
{
  const residual: State = { ...initialState, running: false, turnActive: false, items: [userItem, runningTool] };
  const once = dispatch(residual, releasedNotice());
  const twice = dispatch(once, releasedNotice());
  eq(twice === once || (twice.finalizeStall === true && turnWorkingFacesPresent(twice) === false), true, "second release notice is a no-op");
}

// ── 共面同构：released 翻态与 turn_finalize_stall case 走同一面 ──────────
{
  const collectedStuck: State = { ...initialState, running: false, turnActive: false, items: [userItem, runningTool] };
  const viaCase = reducer(collectedStuck, { type: "turn_finalize_stall", reason: "sweep" });
  const viaNotice = maybeApplyFenceReleasedFlip(collectedStuck, TOOL_SETTLE_FENCE_RELEASED_NOTICE_CODE);
  eq(viaNotice.running, viaCase.running, "shared flip: running equal");
  eq(viaNotice.turnActive, viaCase.turnActive, "shared flip: turnActive equal");
  eq(viaNotice.finalizeStall, viaCase.finalizeStall, "shared flip: episode marker equal");
  const noticeTool = viaNotice.items.find((it) => it.id === "t-1") as ToolItem;
  const caseTool = viaCase.items.find((it) => it.id === "t-1") as ToolItem;
  eq(noticeTool.status, caseTool.status, "shared flip: tool card face equal");
  eq(noticeTool.status, "unverified", "shared flip: tool card is unverified via both triggers");
}

// ── 纯函数直钉：翻态保 user/notice 条目不动 ──────────────────
{
  const state: State = { ...initialState, running: false, turnActive: false, items: [userItem, runningTool, { kind: "notice", id: "n-1", level: "info", text: "释放行" } as Item] };
  const flipped = applyFinalizeStallFlip(state);
  eq(flipped.items.some((it) => it.id === "n-1"), true, "flip preserves the notice line");
  eq(flipped.items.some((it) => it.id === "u-1"), true, "flip preserves the user entry");
}

// ── R2-2 DOM 级证据：fired 翻态后的卡渲染「结果待核验」徽标（包142 面）────
{
  console.log("\n[DOM] R2-2 fired-flip end state renders the unverified badge");
  const { createTranscriptHarness } = await import("./transcript-dom-harness");
  const harness = await createTranscriptHarness();
  try {
    try {
      Object.defineProperty(harness.dom.window.navigator, "language", { value: "zh-CN", configurable: true });
    } catch { /* en fallback: badge testid is locale-independent */ }
    const flippedItems: Item[] = [userItem, { ...runningTool, status: "unverified" } as Item];
    await harness.render(flippedItems, { running: false });
    ok(harness.container.querySelector('[data-testid="tool-card-unverified"]') !== null, "DOM: fired-flipped card renders 结果待核验 badge (包142 testid)");
  } finally {
    await harness.unmount();
    await harness.close();
  }
}

process.stdout.write(`\ntl2056r2 fence-timeout-release: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
