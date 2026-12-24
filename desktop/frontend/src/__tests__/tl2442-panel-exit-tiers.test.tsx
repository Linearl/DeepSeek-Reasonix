// Run: node scripts/tsx-test.mjs src/__tests__/tl2442-panel-exit-tiers.test.tsx
//
// tl2442 验收 ②/④ —— 面板进退场档位统一（tl2438 palette 试点拍板的承接）：
//   会话墙 / 工作流 / 任务列表 / 资源管理器四面板退场统一 fast 档（120ms），
//   组件侧 useMountTransition 用 motion.ts DUR_FAST（与 CSS palette-out
//   var(--dur-fast) 同源对齐，面板与遮罩同档收场）；历史面板私有 240ms 漂移
//   收编 normal 档（与 backdrop-out var(--dur-normal) 同源）。入场维持 0.16s
//   （评审建议值，与 palette 一致，本契约不锁入场面）。
//   palette 选择器与 CommandPalette 组件归 tl2438，本契约不触碰。
//
// 行为面（ResourcePanel 代表件，open 受控可复现整条退场链）：
//   ① 关闭 → data-state="closing" 当帧出现，退场期节点仍在 DOM；
//   ② 退场计时 = fast 档（~120ms 后卸载，不再等 200ms）；
//   ③ 快速重开：退场中途翻回 open → 复用活节点，无卸载闪烁；
//   ④ 减动 → 退场延时塌缩为 0，直接卸载（直接定位语义）。
//
// 破坏即红锚：退场档改回 var(--dur-normal)/200 → ②红+源码契约红；240 回潮 → 契约红。

import { JSDOM } from "jsdom";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

import { act } from "react";
import { createRoot } from "react-dom/client";
import { ResourcePanel } from "../components/ResourcePanel";
import type { ResourceSnapshotView } from "../lib/bridge";
import { LocaleProvider } from "../lib/i18n";

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

function section(label: string) {
  process.stdout.write(`\n== ${label}\n`);
}

async function flush() {
  await new Promise((resolve) => setTimeout(resolve, 0));
}

const here = fileURLToPath(new URL(".", import.meta.url));
const frontendRoot = `${here}../..`;
const read = (rel: string) => readFileSync(`${frontendRoot}/${rel}`, "utf8");

let reducedMotion = false;
function installDom() {
  const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', {
    pretendToBeVisual: true,
    url: "http://localhost/",
  });
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.window = dom.window as unknown as Window & typeof globalThis;
  globalThis.document = dom.window.document;
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  globalThis.Node = dom.window.Node;
  globalThis.HTMLElement = dom.window.HTMLElement;
  globalThis.HTMLButtonElement = dom.window.HTMLButtonElement;
  globalThis.Event = dom.window.Event;
  globalThis.KeyboardEvent = dom.window.KeyboardEvent;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  Object.defineProperty(dom.window.HTMLElement.prototype, "attachEvent", { configurable: true, value: () => {} });
  Object.defineProperty(dom.window.HTMLElement.prototype, "detachEvent", { configurable: true, value: () => {} });
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: (query: string) => ({
      matches: reducedMotion && query.includes("prefers-reduced-motion"),
      media: query,
      onchange: null,
      addEventListener() {},
      removeEventListener() {},
      addListener() {},
      removeListener() {},
      dispatchEvent: () => false,
    }),
  });
  return dom;
}

const SNAPSHOT: ResourceSnapshotView = {
  ts: "2026-11-06T10:00:00.000Z",
  uptimeSeconds: 0,
  main: { name: "reasonix.exe", pid: 1, memoryBytes: 0, uptimeSeconds: 0, kind: "main", measured: false },
  children: [],
  runtime: { heapAllocBytes: 0, heapSysBytes: 0, heapObjects: 0, sysBytes: 0, goroutines: 0, numGC: 0, lastGCPauseMs: 0 },
  system: { totalBytes: 0, availableBytes: 0, available: false },
  subagents: [],
};

console.log("\ntl2442 panel exit tiers: fast-tier exit + shared-timer alignment + rapid reopen");

// ── 源码契约：CSS 退场档 + 组件计时同源 ─────────────────────────────
section("源码契约：退场档位统一");
{
  const css = read("src/styles.css");
  ok(/\.session-wall\[data-state="closing"\]\s*\{[^}]*var\(--dur-fast\)/.test(css),
    "session-wall 退场 = var(--dur-fast)（fast 档 120ms）");
  ok(/\.wf-panel-backdrop\[data-state="closing"\] \.wf-panel\s*\{[^}]*var\(--dur-fast\)/.test(css),
    "wf-panel 退场 = var(--dur-fast)（fast 档 120ms）");
  ok(css.includes('.drawer-backdrop:has(> .session-wall)[data-state="closing"]')
    && css.includes('.drawer-backdrop:has(> .wf-panel)[data-state="closing"]'),
    "两类遮罩退场与面板同档（animation-duration override 在场）");
  ok(!/\.session-wall\[data-state="closing"\]\s*\{[^}]*var\(--dur-normal\)/.test(css)
    && !/\.wf-panel-backdrop\[data-state="closing"\] \.wf-panel\s*\{[^}]*var\(--dur-normal\)/.test(css),
    "两面板退场不再挂 normal 档");

  const panels = [
    "src/components/TasklistPanel.tsx",
    "src/components/ResourcePanel.tsx",
    "src/components/WorkflowPanel.tsx",
    "src/components/SessionWallPanel.tsx",
  ];
  let okAll = true;
  for (const f of panels) {
    const src = read(f);
    if (!src.includes("useMountTransition(open, DUR_FAST)") || src.includes("useMountTransition(open, 200)")) {
      okAll = false;
      process.stdout.write(`        ${f} 未挂 DUR_FAST 或 200 字面量回潮\n`);
    }
  }
  ok(okAll, "四面板组件卸载计时 = motion.ts DUR_FAST（无 200 私有字面量）");

  const hist = read("src/components/HistoryPanel.tsx");
  ok(hist.includes("useDeferredClose(onClose, DUR_NORMAL)") && !/useDeferredClose\(onClose,\s*240\)/.test(hist),
    "历史面板 240ms 私有漂移收编 DUR_NORMAL（与 backdrop-out var(--dur-normal) 同源）");

  // palette 归 tl2438：其退场规则本契约不锁定也不触碰（只自证未改坏）。
  ok(css.includes(".palette[data-state=\"closing\"]"), "palette 选择器仍由 tl2438 辖区持有（本件未动）");
}

// ── 行为面：退场链 + 快速重开 + 减动直卸 ────────────────────────────
section("行为面：退场计时与快速重开");
{
  const dom = installDom();
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);
  const render = async (open: boolean) => {
    await act(async () => {
      root.render(
        <LocaleProvider>
          <ResourcePanel open={open} onClose={() => {}} load={() => Promise.resolve(SNAPSHOT)} />
        </LocaleProvider>,
      );
      await flush();
    });
  };

  reducedMotion = false;
  await render(true);
  ok(document.querySelector('[data-testid="res-panel"]') !== null, "面板挂载");

  await render(false);
  const backdrop = document.querySelector<HTMLElement>(".drawer-backdrop");
  ok(backdrop !== null && backdrop.getAttribute("data-state") === "closing",
    "① 关闭当帧 data-state=closing，退场期节点仍在 DOM");

  // ③ 快速重开：退场中途翻回 open → 复用活节点。
  await render(true);
  ok(document.querySelector('[data-testid="res-panel"]') !== null, "③ 退场中途快速重开复用活节点（无卸载闪烁）");

  // ② 退场计时 = fast 档：再次关闭后 ~120ms 卸载（预留 rAF/act 余量，上限压在
  //    旧 200ms 档之内以证档位切换真实生效）。
  await render(false);
  ok(document.querySelector('[data-testid="res-panel"]') !== null, "② 关闭后立即检查仍在退场");
  await new Promise((r) => setTimeout(r, 160));
  await act(async () => { await flush(); });
  ok(document.querySelector('[data-testid="res-panel"]') === null,
    "② ~160ms 时已卸载（fast 档 120ms 生效；若仍挂载=档位未切）");

  // ④ 减动：退场延时塌缩为 0（wait=0 走 setTimeout(0)，一个宏任务 tick 后卸载）。
  reducedMotion = true;
  await render(true);
  ok(document.querySelector('[data-testid="res-panel"]') !== null, "④ 减动下挂载正常");
  await render(false);
  await act(async () => { await flush(); });
  ok(document.querySelector('[data-testid="res-panel"]') === null,
    "④ 减动退场直卸（延时 ~0，无强制等待）");

  await act(async () => { root.unmount(); });
  dom.window.close();
}

process.stdout.write(`\ntl2442 panel exit tiers: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exitCode = 1;
