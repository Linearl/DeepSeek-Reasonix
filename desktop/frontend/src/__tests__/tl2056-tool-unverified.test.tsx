// Run: tsx src/__tests__/tl2056-tool-unverified.test.tsx
// tl2056（工具调用结果 settle 卡死缺看门狗）前端面验收：
//   修复三件套② unknown 态 UI 可见化——「结果待核验」真实态与进行中转圈、
//   普通完成三者 DOM 级可区分（验收③要求 data-testid/类名差异，勿只测 props）。
//   验收④ 正常路径回归：runState 缺省/正常的 tool_result 行为零变化。
// 分钉：
//   1. reducer：runState="unknown" 的 tool_result → 卡 unverified（不再转圈）；
//   2. reducer 对照：正常结果 → done；err 结果 → error（回归不破）；
//   3. reducer：turn_done 后 unverified 卡保留（不被翻 stopped）——48 分钟静默
//      窗口的卡片必须一直带着「结果待核验」标记；
//   4. DOM：unverified 卡渲染 data-testid="tool-card-unverified" + 根节点
//      data-unverified + 无 data-running；running 卡对照（data-running、无
//      testid）；done 卡对照（无 testid 无 data-running）。
// 骨架与 tl1387-row-livetools.test.tsx 同款（jsdom + zh 词典预载 + act）。

import { createElement } from "react";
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

const { initialState, reducer } = await import("../lib/useController");
import type { State, Item } from "../lib/useController";
import type { WireEvent } from "../lib/types";

type ToolItem = Extract<Item, { kind: "tool" }>;
await import("react");
const { createRoot } = await import("react-dom/client");
const { act } = await import("react");
const { LocaleProvider, preloadLocale } = await import("../lib/i18n");
await preloadLocale("zh");
const { ToolCard } = await import("../components/ToolCard");

function ev(e: Record<string, unknown>): { type: "event"; e: WireEvent } {
  return { type: "event", e: { turnId: "t1", ...e } as unknown as WireEvent };
}

function toolItem(state: State, id: string): ToolItem | undefined {
  return state.items.find((it): it is ToolItem => it.kind === "tool" && it.id === id);
}

function driveDispatch(state: State, id: string): State {
  return reducer(state, ev({ kind: "tool_dispatch", tool: { id, name: "bash", args: '{"command":"node assert.mjs"}', readOnly: false } }));
}

console.log("\ntl2056 tool result unverified (结果待核验 face)");

// 1. 现场形态：runState="unknown" 的 tool_result —— 卡片落 unverified，
//    不再与 running 无法区分（当时 UI 就是这一步丢了）。
{
  let s = reducer(initialState, ev({ kind: "turn_started", status: "in_progress" }));
  s = driveDispatch(s, "call-1");
  s = reducer(s, ev({ kind: "tool_result", tool: { id: "call-1", name: "bash", output: "partial output", runState: "unknown" } }));
  const card = toolItem(s, "call-1");
  ok(card?.status === "unverified", "reducer: runState=unknown 的结果卡落 unverified");
}

// 2. 对照（验收④正常路径回归）：正常结果照旧 done，出错照旧 error。
{
  let s = reducer(initialState, ev({ kind: "turn_started", status: "in_progress" }));
  s = driveDispatch(s, "call-ok");
  s = reducer(s, ev({ kind: "tool_result", tool: { id: "call-ok", name: "bash", output: "all passed" } }));
  ok(toolItem(s, "call-ok")?.status === "done", "reducer: 无 runState 的正常结果照旧 done（回归）");

  let s2 = reducer(initialState, ev({ kind: "turn_started", status: "in_progress" }));
  s2 = driveDispatch(s2, "call-err");
  s2 = reducer(s2, ev({ kind: "tool_result", tool: { id: "call-err", name: "bash", err: "exit 1" } }));
  ok(toolItem(s2, "call-err")?.status === "error", "reducer: 出错结果照旧 error（回归）");
}

// 3. turn_done 后 unverified 卡保留——回合收尾清理只翻 running 卡。
{
  let s = reducer(initialState, ev({ kind: "turn_started", status: "in_progress" }));
  s = driveDispatch(s, "call-1");
  s = reducer(s, ev({ kind: "tool_result", tool: { id: "call-1", name: "bash", output: "partial output", runState: "unknown" } }));
  s = reducer(s, ev({ kind: "turn_done" }));
  ok(toolItem(s, "call-1")?.status === "unverified", "reducer: turn_done 不翻掉 unverified 卡（48分钟窗口的标记必须常驻）");
}

// 4. DOM 级三态对照（验收③）。
async function renderCard(item: ToolItem): Promise<{ container: HTMLElement; unmount: () => Promise<void> }> {
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  await act(async () => {
    root.render(createElement(LocaleProvider, null, createElement(ToolCard, { item } as never)));
  });
  return {
    container,
    unmount: async () => {
      await act(async () => { root.unmount(); });
      container.remove();
    },
  };
}

{
  const unverified: ToolItem = { kind: "tool", id: "call-u", name: "bash", args: '{"command":"node assert.mjs"}', readOnly: false, status: "unverified", output: "partial output" };
  const unverifiedCard = await renderCard(unverified);
  ok(unverifiedCard.container.querySelector('[data-testid="tool-card-unverified"]') !== null, "DOM: unverified 卡渲染 data-testid=tool-card-unverified");
  ok(unverifiedCard.container.querySelector(".tool[data-unverified]") !== null, "DOM: unverified 卡根节点带 data-unverified 属性");
  ok(unverifiedCard.container.querySelector('[data-testid="tool-card-unverified"]')?.textContent === "结果待核验", "DOM: 徽标显示「结果待核验」");
  ok(unverifiedCard.container.querySelector(".tool__head[data-running]") === null, "DOM: unverified 卡无 data-running（与进行中转圈可区分）");
  ok(unverifiedCard.container.querySelector(".tool__dot--unverified") !== null, "DOM: unverified 卡带专属圆点形态");
  await unverifiedCard.unmount();
}
{
  const running: ToolItem = { kind: "tool", id: "call-r", name: "bash", args: '{"command":"node assert.mjs"}', readOnly: false, status: "running", startedAt: Date.now() };
  const runningCard = await renderCard(running);
  ok(runningCard.container.querySelector('[data-testid="tool-card-unverified"]') === null, "DOM: running 卡无 unverified testid（三态可区分）");
  ok(runningCard.container.querySelector(".tool__head[data-running]") !== null, "DOM: running 卡保留 data-running 形态");
  await runningCard.unmount();
}
{
  const done: ToolItem = { kind: "tool", id: "call-d", name: "bash", args: '{"command":"node assert.mjs"}', readOnly: false, status: "done", output: "ok", durationMs: 1200 };
  const doneCard = await renderCard(done);
  ok(doneCard.container.querySelector('[data-testid="tool-card-unverified"]') === null, "DOM: done 卡无 unverified testid");
  ok(doneCard.container.querySelector(".tool[data-unverified]") === null, "DOM: done 卡无 data-unverified 属性");
  await doneCard.unmount();
}

process.stdout.write(`\ntl2056 tool unverified: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
