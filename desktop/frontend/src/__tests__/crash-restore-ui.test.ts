// Run: node scripts/tsx-test.mjs src/__tests__/crash-restore-ui.test.ts
//
// tl2030 破坏即红（崩溃屏 DOM 面）：恢复界面按钮的定位与守卫。
//   1) 初始横幅（title + 一键分析/复制）无恢复按钮（20261205 现场定版：两级
//      结构不回退）——破坏即红：把恢复按钮加回初始面即红；
//   2) 展开报告面（一键分析后的进度页）恢复按钮存在，且位于「重启 Reasonix」
//      左侧（恢复=轻动作在前）；
//   3) 点击恢复 → 派发 UI_RECOVERY_EVENT + overlay 撤下（重挂载成功后界面即回）；
//   4) 同帧守卫：恢复尝试后守卫窗内再崩 → 重画的报告面无恢复按钮（防重挂载
//      死循环），重启按钮仍在（全屏报告模式）；
//   5) 守卫窗过期（test seam 复位）→ 恢复按钮回归。

import { JSDOM } from "jsdom";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost/" });
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
globalThis.CustomEvent = dom.window.CustomEvent;
globalThis.Event = dom.window.Event;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });

let startCalls: string[] = [];
let restartCalls = 0;
function installBindings() {
  (window as unknown as { go?: unknown }).go = {
    main: {
      App: {
        CrashAnalysisAvailability: async () => ({ sourceReady: true, ghAuthenticated: true, workspaceReady: true, ready: true }),
        StartCrashAnalysis: async (kind: string, detail: string) => {
          startCalls.push(JSON.stringify({ kind, detail }));
          return "YOLO analysis session started";
        },
        CrashAnalysisProgress: async () => ({ active: true, running: true, done: false }),
        RestartDesktop: async () => {
          restartCalls += 1;
        },
      },
    },
  };
}

const { reportCrash, UI_RECOVERY_EVENT, resetUiRecoveryGuardForTest } = await import("../lib/crash");

let passed = 0;
let failed = 0;
function ok(cond: unknown, label: string) {
  if (cond) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

const tick = () => new Promise((resolve) => setTimeout(resolve, 0));

function paintOverlay(): HTMLElement {
  const error = new TypeError("renderer fault");
  error.stack = "TypeError: renderer fault\n    at render (src/App.tsx:12:3)";
  reportCrash("react", error);
  return document.getElementById("crash-overlay") as HTMLElement;
}

async function clickAnalyze(overlay: HTMLElement) {
  (overlay.querySelector(".crash-overlay__analyze") as HTMLButtonElement).click();
  await tick();
  await tick();
  await tick();
}

const restoreBtn = (overlay: HTMLElement) => overlay.querySelector<HTMLElement>(".crash-overlay__restore");
const restartBtn = (overlay: HTMLElement) =>
  [...overlay.querySelectorAll<HTMLElement>("button")].find((b) => b.textContent === "Restart Reasonix") ?? null;

async function main() {
  console.log("\ntl2030 崩溃屏恢复界面按钮（初始横幅无恢复 / 进度面重启旁居左 / 同帧守卫回退全屏报告）");
  installBindings();
  let recoveryEvents = 0;
  window.addEventListener(UI_RECOVERY_EVENT, () => {
    recoveryEvents += 1;
  });

  // 1) 初始横幅无恢复按钮。
  let overlay = paintOverlay();
  ok(Boolean(overlay.querySelector(".crash-overlay__analyze")), "initial banner offers analyze");
  ok(restoreBtn(overlay) === null, "initial banner has NO restore button (two-level structure kept)");

  // 2) 进度面：恢复按钮存在且在重启左侧。
  await clickAnalyze(overlay);
  const restore = restoreBtn(overlay);
  const restart = restartBtn(overlay);
  ok(Boolean(restore), "progress face carries the restore button");
  ok(Boolean(restart), "progress face carries the restart button");
  const actions = restore?.parentElement;
  ok(actions?.firstElementChild === restore, "restore sits LEFT of restart (lighter action first)");

  // 3) 点击恢复：派发恢复事件 + overlay 撤下。
  const restoreAt = Date.now();
  restore!.click();
  await tick();
  ok(recoveryEvents === 1, "restore click broadcasts exactly one UI_RECOVERY_EVENT");
  ok(document.getElementById("crash-overlay") === null, "restore click dismisses the overlay");
  ok(restartCalls === 0, "restore path never touches RestartDesktop");

  // 4) 同帧守卫：守卫窗内再画报告面 → 无恢复按钮（防死循环），重启仍在。
  overlay = paintOverlay();
  await clickAnalyze(overlay);
  ok(restoreBtn(overlay) === null, "same-frame re-crash face withholds restore (plain report mode)");
  ok(Boolean(restartBtn(overlay)), "same-frame re-crash face keeps restart");

  // 5) 守卫过期 → 恢复按钮回归。
  if (Date.now() - restoreAt < 1500) await new Promise((r) => setTimeout(r, 1500 - (Date.now() - restoreAt) + 10));
  overlay = paintOverlay();
  await clickAnalyze(overlay);
  ok(Boolean(restoreBtn(overlay)), "restore returns after the guard window expires");

  // Test seam 直接复位（不依赖真实时钟）——后续套件互不拖挂。
  overlay.remove();
  resetUiRecoveryGuardForTest();
  overlay = paintOverlay();
  await clickAnalyze(overlay);
  ok(Boolean(restoreBtn(overlay)), "test-seam guard reset re-arms restore immediately");

  // 收尾必须显式退出：最后画的进度面带着 3s 进度轮询 interval（生产语义=
  // overlay 存活期持续轮询），jsdom 进程的事件循环不排空会把 spawnSync 串行
  // 的后续套件全部卡死。摘除 overlay + 显式 exit。
  overlay.remove();
  process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
  if (failed > 0) process.exit(1);
  process.exit(0);
}

await main().catch((err) => {
  process.stdout.write(`FATAL ${err?.stack ?? err}\n`);
  process.exit(1);
});
