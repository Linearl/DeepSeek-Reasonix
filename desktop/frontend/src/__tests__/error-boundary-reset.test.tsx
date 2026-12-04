// Run: node scripts/tsx-test.mjs src/__tests__/error-boundary-reset.test.tsx
//
// tl2030 破坏即红（error boundary 可重置化）：
//   1) 子树渲染错误 → 边界兜住（子树卸载、崩溃面画出、初始横幅无恢复按钮）；
//   2) UI_RECOVERY_EVENT → 边界重置：子树整体重挂载（挂载 effect 重跑=
//      tab.hydrate 全链重走的单元级对应物），重启绑定零调用（引擎与后台任务
//      不动）；
//   3) 恢复后同帧再崩 → 边界再次兜住（子树卸载、崩溃面重画）——报告面在
//      crash-restore-ui.test.ts 钉「无恢复按钮」防死循环；
//   4) 守卫过期（test seam）后再恢复 → 子树第三次挂载成功。
// 破坏即红：撤掉边界 resetKey 重挂载（恢复后子树不回来）或删事件接线即红。

import { JSDOM } from "jsdom";

import { act, useEffect } from "react";
import { createRoot } from "react-dom/client";
import { ErrorBoundary } from "../components/ErrorBoundary";

let passed = 0;
let failed = 0;
function ok(cond: unknown, label: string) {
  process.stdout.write(`  ${cond ? "PASS" : "FAIL"}  ${label}\n`);
  if (cond) passed += 1; else failed += 1;
}

function flushTimers(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 0));
}

const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
globalThis.Node = dom.window.Node;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.CustomEvent = dom.window.CustomEvent;
globalThis.Event = dom.window.Event;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });

let restartCalls = 0;
(window as unknown as { go?: unknown }).go = {
  main: {
    App: {
      RestartDesktop: async () => {
        restartCalls += 1;
      },
    },
  },
};

const { UI_RECOVERY_EVENT, resetUiRecoveryGuardForTest } = await import("../lib/crash");

let mountCount = 0;
let bombArmed = false;
function Probe() {
  useEffect(() => {
    mountCount += 1;
  }, []);
  if (bombArmed) throw new Error("probe bomb: structured render fault");
  return <div className="probe">alive</div>;
}

async function main() {
  const rootEl = document.getElementById("root")!;
  const root = createRoot(rootEl);
  const renderTree = async () => {
    await act(async () => {
      root.render(<ErrorBoundary><Probe /></ErrorBoundary>);
      await flushTimers();
    });
  };

  console.log("\ntl2030 error boundary 可重置化（恢复=重挂载子树，引擎不动，同帧再崩回退报告模式）");

  // 1) 正常挂载。
  await renderTree();
  ok(mountCount === 1, "initial mount runs the hydrate-equivalent effect once");
  ok(Boolean(document.querySelector(".probe")), "probe subtree alive");

  // 2) 渲染错误 → 边界兜住 + 初始崩溃面无恢复按钮。
  bombArmed = true;
  await renderTree();
  ok(document.querySelector(".probe") === null, "crash unmounts the subtree");
  const overlay1 = document.getElementById("crash-overlay");
  ok(Boolean(overlay1), "crash face painted");
  ok(overlay1!.querySelector(".crash-overlay__restore") === null, "initial banner has no restore button");
  ok(restartCalls === 0, "crash itself never restarts the engine");

  // 3) 恢复事件 → 重挂载（hydrate 链重跑），引擎零重启调用。
  //    先解除致错源（对应真实恢复：故障面已被修/不再触发），否则重挂载即再炸
  //    ——那正是第 4 步要单测的同帧再崩分支。
  bombArmed = false;
  await act(async () => {
    window.dispatchEvent(new CustomEvent(UI_RECOVERY_EVENT));
    await flushTimers();
  });
  ok(mountCount === 2, "recovery remounts the subtree (mount effect re-runs = hydrate chain replay)");
  ok(Boolean(document.querySelector(".probe")), "subtree alive again after recovery");

  // 4) 同帧再崩 → 边界再次兜住（崩溃面重画；按钮面由 crash-restore-ui 钉死）。
  bombArmed = true;
  await renderTree();
  ok(document.querySelector(".probe") === null, "same-frame re-crash unmounts the subtree again");
  ok(Boolean(document.getElementById("crash-overlay")), "crash face repainted after re-crash");

  // 5) 守卫过期后再恢复 → 第三次挂载。
  resetUiRecoveryGuardForTest();
  bombArmed = false;
  await act(async () => {
    window.dispatchEvent(new CustomEvent(UI_RECOVERY_EVENT));
    await flushTimers();
  });
  ok(mountCount === 3, "post-guard recovery remounts once more");
  ok(Boolean(document.querySelector(".probe")), "subtree alive after second recovery");
  ok(restartCalls === 0, "both recoveries left the engine untouched (zero restart calls)");

  process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
  if (failed > 0) process.exit(1);
}

await main().catch((err) => {
  process.stdout.write(`FATAL ${err?.stack ?? err}\n`);
  process.exit(1);
});
