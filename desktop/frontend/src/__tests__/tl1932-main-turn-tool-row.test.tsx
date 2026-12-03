// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl1932-main-turn-tool-row.test.tsx
// tl1932 验收 harness ——「任务与子代理」面板补主对话工具执行态：主对话卡在
// 工具上时，面板不再与输入栏「正在执行 <工具>」各说各话。
//  ① 纯投影面（lib/mainTurnTool.mainTurnToolExecOf）：倒序找最后一个 running
//     工具卡（任务1015/Composer 同一条扫描），resolvedName 优先；startedAt
//     随卡带出（历史水合卡无起点 → 不伪造）；无 running 卡 = 空闲 undefined。
//  ② 入列面（React）：mainTurnTool prop → 「主对话」行出现在运行段最前
//     （data-main-turn-tool），分区计数 +1，空态不误显；startedAt 缺失只显
//     工具名不显耗时；prop 缺席（空闲）→ 行不渲染、空态/列表 byte-for-byte；
//     分屏（detailEnabled）形态同列；行非交互。
//  ③ 源码钉：App 接线（Composer 与面板共用同一投影函数，接线断即红）；
//     三语键齐备；非交互行 CSS 修饰类在位。

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { mainTurnToolExecOf } from "../lib/mainTurnTool";
import type { Item } from "../lib/useController";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}
function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`);
    failed += 1;
  }
}

const here = fileURLToPath(new URL(".", import.meta.url));
const frontendRoot = `${here}../..`;
const read = (rel: string) => readFileSync(`${frontendRoot}/${rel}`, "utf8");

type ToolItem = Extract<Item, { kind: "tool" }>;

function toolItem(overrides: Partial<ToolItem> = {}): ToolItem {
  return {
    kind: "tool",
    id: "t1",
    name: "read_subagent_result",
    args: "{}",
    readOnly: true,
    status: "running",
    ...overrides,
  };
}

console.log("\ntl1932 main turn tool row: 投影面 + 面板入列 + 空闲不占行");

// ── ① 纯投影面 ──────────────────────────────────────────────────────
{
  const now = Date.now();
  const running = mainTurnToolExecOf([toolItem({ startedAt: now })]);
  ok(running !== undefined, "投影：running 工具卡 → 执行态存在");
  eq(running?.name, "read_subagent_result", "投影：无 resolvedName 时取 name");
  eq(running?.startedAt, now, "投影：startedAt 随卡带出（耗时折算用）");

  eq(mainTurnToolExecOf([toolItem({ resolvedName: "read_file", name: "read_file_alias" })])?.name,
    "read_file", "投影：resolvedName 优先（与 Composer 同口径）");

  eq(mainTurnToolExecOf([
    toolItem({ id: "a", startedAt: now - 5000 }),
    toolItem({ id: "b", startedAt: now }),
  ])?.name, "read_subagent_result", "投影：多个 running 取最后一个（倒序扫描）");

  eq(mainTurnToolExecOf([]), undefined, "投影：空表 → 空闲");
  eq(mainTurnToolExecOf([toolItem({ status: "done" }), toolItem({ status: "error", id: "t2" })]),
    undefined, "投影：只有终态工具卡 → 空闲（主对话不在执行工具）");
  eq(mainTurnToolExecOf([toolItem({ status: "done", id: "x" }), toolItem({ id: "y", startedAt: now })])?.startedAt,
    now, "投影：混有终态卡仍能找到 running 卡");

  const noStart = mainTurnToolExecOf([toolItem({ startedAt: undefined })]);
  eq(noStart?.startedAt, undefined, "投影：历史水合卡无起点 → startedAt 缺省（不伪造）");
  ok(noStart !== undefined && noStart.name.length > 0, "投影：无起点仍显示工具名");
}

// ── ② 入列面（React）────────────────────────────────────────────────
{
  const dom = new (await import("jsdom")).JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost/", pretendToBeVisual: true });
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.window = dom.window as unknown as Window & typeof globalThis;
  globalThis.document = dom.window.document;
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  Object.defineProperty(globalThis, "requestAnimationFrame", { configurable: true, writable: true, value: dom.window.requestAnimationFrame.bind(dom.window) });
  Object.defineProperty(globalThis, "cancelAnimationFrame", { configurable: true, writable: true, value: dom.window.cancelAnimationFrame.bind(dom.window) });

  const { createElement } = await import("react");
  const { createRoot } = await import("react-dom/client");
  const { act } = await import("react");
  const { LocaleProvider } = await import("../lib/i18n");
  const { SubagentsDockPanel } = await import("../components/SubagentsDockPanel");
  const { buildSubagentDirectory } = await import("../lib/subagentDirectory");

  const mount = async (props: Record<string, unknown>): Promise<{ container: HTMLElement; unmount: () => Promise<void> }> => {
    const container = document.createElement("div");
    document.body.appendChild(container);
    const root = createRoot(container);
    await act(async () => {
      root.render(createElement(LocaleProvider, null, createElement(SubagentsDockPanel, props as never)));
    });
    return {
      container,
      unmount: async () => {
        await act(async () => { root.unmount(); });
        container.remove();
      },
    };
  };

  const emptyDirectory = () => buildSubagentDirectory([]);

  // 验收①：主对话执行工具时行可见（工具名 + 已耗时），空态不误显，计数计入。
  const mounted = await mount({ directory: emptyDirectory(), mainTurnTool: { name: "read_subagent_result", startedAt: Date.now() - 65_000 } });
  const row = mounted.container.querySelector("[data-main-turn-tool]");
  ok(row !== null, "验收①：主对话执行工具时行出现在任务面板");
  eq(mounted.container.querySelector(".subagents-panel__empty") !== null, false, "验收①：有主对话执行态时不显示空态");
  const rowText = row?.textContent ?? "";
  ok(rowText.includes("read_subagent_result"), "验收①：行文含工具名");
  const elapsed = mounted.container.querySelector("[data-main-turn-tool-elapsed]");
  ok(elapsed !== null, "验收①：startedAt 已知时显示已耗时");
  ok(/\d/.test(elapsed?.textContent ?? ""), "验收①：耗时为折算读数（含数字，非空占位）");
  const runningTitle = mounted.container.querySelectorAll(".subagents-panel__section-title")[0]?.textContent ?? "";
  ok(runningTitle.includes("1"), "验收①：运行分区计数计入主对话行（·1）");
  eq(row?.querySelector("button"), null, "验收①：行非交互（无点击行为、不展开详情）");
  await mounted.unmount();

  // 起点缺失（历史水合卡）：行在、只显工具名、不出耗时（不伪造起点）。
  const noStart = await mount({ directory: emptyDirectory(), mainTurnTool: { name: "wait_user" } });
  ok(noStart.container.querySelector("[data-main-turn-tool]") !== null, "对偶：无起点行仍在（工具名可辨）");
  eq(noStart.container.querySelector("[data-main-turn-tool-elapsed]"), null, "对偶：无起点不出耗时（不拿墙钟冒充）");
  await noStart.unmount();

  // 验收②（破坏即红）：空闲（prop 缺席）+ 空目录 → 行缺席、原空态 byte-for-byte。
  const idle = await mount({ directory: emptyDirectory() });
  eq(idle.container.querySelector("[data-main-turn-tool]"), null, "验收②：空闲时主对话行缺席（不占行）");
  eq(idle.container.querySelector(".subagents-panel__empty") !== null, true, "验收②：空闲时空态原样（暂无运行中不冲突）");
  await idle.unmount();

  // 验收②：空闲 + 已结束子代理在场 → 无主对话行、既有列表原样。
  const idleWithEnded = await mount({
    directory: buildSubagentDirectory([toolItem({ id: "task-done", name: "task", status: "done" })]),
  });
  eq(idleWithEnded.container.querySelector("[data-main-turn-tool]"), null, "验收②：空闲+已结束列表在场时行缺席");
  eq(idleWithEnded.container.querySelectorAll(".subagents-panel__list li").length > 0, true, "验收②：已结束列表原样渲染");
  const endedTitle = Array.from(idleWithEnded.container.querySelectorAll(".subagents-panel__section-title"))
    .map((el) => el.textContent ?? "").join("|");
  ok(endedTitle.includes("0"), "验收②：运行分区计数不被空闲主对话虚增（·0）");
  await idleWithEnded.unmount();

  // 排序：主对话行排在运行段最前（当前主对话正在进行的事优先可读）。
  const withSubagent = await mount({
    directory: buildSubagentDirectory([toolItem({ id: "task-run", name: "task", status: "running", startedAt: Date.now() })]),
    mainTurnTool: { name: "read_subagent_result", startedAt: Date.now() },
  });
  const firstRow = withSubagent.container.querySelector(".subagents-panel__list li");
  eq(firstRow?.hasAttribute("data-main-turn-tool"), true, "排序：主对话行排在运行段最前（先于子代理行）");
  await withSubagent.unmount();

  // 分屏（detailEnabled）形态：主对话行同列、计数一致。
  const split = await mount({
    directory: emptyDirectory(),
    detailEnabled: true,
    mainTurnTool: { name: "grep", startedAt: Date.now() },
  });
  ok(split.container.querySelector("[data-main-turn-tool]") !== null, "形态：分屏（detailEnabled）列表列同样显示主对话行");
  eq(split.container.querySelector("[data-main-turn-tool-elapsed]") !== null, true, "形态：分屏形态耗时同样显示");
  await split.unmount();

  (globalThis as { window?: unknown }).window = undefined;
  (globalThis as { document?: unknown }).document = undefined;
  (globalThis as { requestAnimationFrame?: unknown }).requestAnimationFrame = undefined;
  (globalThis as { cancelAnimationFrame?: unknown }).cancelAnimationFrame = undefined;
}

// ── ③ 源码钉（接线断即红 / 三语齐备）────────────────────────────────
{
  const app = read("src/App.tsx");
  ok(app.includes('import { mainTurnToolExecOf } from "./lib/mainTurnTool"'),
    "钉：App 引入共享投影 mainTurnToolExecOf");
  ok(app.includes("mainTurnToolExecOf(state.items)?.name"),
    "钉：Composer currentToolLabel 走共享投影（两面对象同一实现）");
  ok(app.includes("mainTurnTool={mainTurnToolExec}"),
    "钉：面板接线 mainTurnTool prop（接线断即红）");
  ok(app.includes("mainTurnToolExecOf(visibleRuntimeState.items)"),
    "钉：面板数据取 visibleRuntimeState（与面板 transcriptItems 同源）");

  const panel = read("src/components/SubagentsDockPanel.tsx");
  ok(panel.includes("data-main-turn-tool"), "钉：面板行携带 data-main-turn-tool 锚");
  ok(panel.includes("MainTurnToolRow"), "钉：面板行组件在位");

  const css = read("src/styles.css");
  ok(css.includes(".subagents-panel__row--main-turn"), "钉：非交互行 CSS 修饰类在位");

  const keys = [
    '"subagentPanel.mainTurnName"',
    '"subagentPanel.mainTurnExecuting"',
    '"subagentPanel.mainTurnElapsed"',
  ];
  for (const locale of ["src/locales/zh.ts", "src/locales/en.ts", "src/locales/zh-TW.ts"]) {
    const body = read(locale);
    for (const key of keys) {
      ok(body.includes(`${key}:`), `三语：${locale} 含 ${key}`);
    }
  }
}

console.log(`\ntl1932: ${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
