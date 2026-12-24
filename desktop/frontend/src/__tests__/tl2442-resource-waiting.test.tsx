// Run: node scripts/tsx-test.mjs src/__tests__/tl2442-resource-waiting.test.tsx
//
// tl2442 验收 ③（资源管理器落点）—— 等待即界面的一部分：
//   ① 按下即忙：手动/首载刷新在请求在途时按钮给忙碌反馈（下一绘制帧，
//      data-busy + aria-busy + 图标旋转），不等结果回来才表态；
//   ② 快操作无占位闪烁：立即回包 → 忙碌态当帧清除，时间戳更新；
//   ③ 慢操作可辨：回包悬置 → 忙碌态持续（「在等什么」= 快照读取）；
//   ④ 后台刷新失败：旧快照保留可读、失败行内可见（role=alert）、不抢焦点；
//   ⑤ 失败有真实可用的下一步：错误旁重试按钮发起真请求，成功后恢复；
//   ⑥ 旧响应不覆盖当前数据：晚到的过期回包零写入（既有 generation fence
//      的回归保护）；
//   ⑦ 关闭时请求未完：面板卸载后在途回包落空，无 React 警告无副作用；
//   ⑧ 三语同步：refreshing/retry 两个新 key 三方言齐备。
//
// 破坏即红锚：摘掉 refresh() 的忙碌置位 → ①③ 红；摘掉错误框重试钮 → ⑤ 红。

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
    value: () => ({
      matches: true,
      media: "(prefers-reduced-motion: reduce)",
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

/** setInterval 记录垫片：只登记不真跑，fire() 手动触发单次 tick（后台刷新）。 */
function installIntervalShim() {
  type Timer = { id: number; ms: number; cb: () => void; cleared: boolean };
  const timers: Timer[] = [];
  let nextId = 1;
  const w = window as unknown as {
    setInterval: (cb: () => void, ms?: number) => number;
    clearInterval: (id: number) => void;
  };
  w.setInterval = (cb: () => void, ms?: number) => {
    const id = nextId;
    nextId += 1;
    timers.push({ id, ms: ms ?? 0, cb, cleared: false });
    return id;
  };
  w.clearInterval = (id: number) => {
    const t = timers.find((x) => x.id === id);
    if (t) t.cleared = true;
  };
  return {
    timers,
    fire(id: number) {
      const t = timers.find((x) => x.id === id);
      if (t && !t.cleared) t.cb();
    },
  };
}

interface Deferred {
  promise: Promise<ResourceSnapshotView>;
  resolve: (v: ResourceSnapshotView) => void;
  reject: (e: unknown) => void;
}
function defer(): Deferred {
  let resolve!: Deferred["resolve"];
  let reject!: Deferred["reject"];
  const promise = new Promise<ResourceSnapshotView>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

const MB = 1024 * 1024;
function mkFrame(tag: string): ResourceSnapshotView {
  return {
    ts: `2026-11-06T10:00:00.000Z`,
    uptimeSeconds: 120,
    main: { name: `reasonix-${tag}.exe`, pid: 4117, memoryBytes: 220 * MB, uptimeSeconds: 120, kind: "main", measured: true },
    children: [],
    runtime: { heapAllocBytes: 123 * MB, heapSysBytes: 256 * MB, heapObjects: 1_500_000, sysBytes: 400 * MB, goroutines: 88, numGC: 42, lastGCPauseMs: 0.5 },
    system: { totalBytes: 8 * 1024 * 1024 * 1024, availableBytes: 3 * 1024 * 1024 * 1024, available: true },
    subagents: [],
  };
}

/** 受控 load：每次调用入队一个 Deferred，用例手动决定回包时序。 */
function controlledLoad() {
  const queue: Deferred[] = [];
  const load = () => {
    const d = defer();
    queue.push(d);
    return d.promise;
  };
  return { queue, load };
}

async function mountPanel(load: () => Promise<ResourceSnapshotView>) {
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);
  await act(async () => {
    root.render(
      <LocaleProvider>
        <ResourcePanel open onClose={() => {}} load={load} />
      </LocaleProvider>,
    );
    await flush();
  });
  return root;
}

function refreshBtn(): HTMLButtonElement {
  const el = document.querySelector<HTMLButtonElement>('[data-testid="res-refresh"]');
  if (!el) throw new Error("res-refresh button missing");
  return el;
}

console.log("\ntl2442 resource panel waiting feedback: busy-on-press + failure recovery + stale fence");

// ── ⑧ 三语同步（源码钉，无需 DOM） ─────────────────────────────────
section("⑧ 三语 key 同步");
{
  const en = read("src/locales/en.ts");
  const zh = read("src/locales/zh.ts");
  const zhTw = read("src/locales/zh-TW.ts");
  let okAll = true;
  for (const key of ["resourcePanel.refreshing", "resourcePanel.retry"]) {
    for (const [name, src] of [["en", en], ["zh", zh], ["zh-TW", zhTw]] as const) {
      if (!src.includes(`"${key}"`)) {
        okAll = false;
        process.stdout.write(`        missing ${key} in ${name}\n`);
      }
    }
  }
  ok(okAll, "refreshing/retry 两个 key 三方言齐备（en/zh/zh-TW）");
}

// ── ① 按下即忙 + ② 快操作清忙 + ③ 慢操作持续忙 ────────────────────
section("①②③ 忙碌反馈三态");
{
  const dom = installDom();
  const { queue, load } = controlledLoad();
  const root = await mountPanel(load);

  ok(queue.length === 1, "opening pulls exactly one snapshot (首载也在途)");
  ok(refreshBtn().getAttribute("data-busy") === "true" && refreshBtn().getAttribute("aria-busy") === "true",
    "① 首载在途时按钮已是忙碌态（不等回包才表态）");

  await act(async () => {
    queue[0].resolve(mkFrame("v1"));
    await flush();
  });
  ok(refreshBtn().getAttribute("data-busy") === "false" || refreshBtn().getAttribute("data-busy") === null,
    "② 快操作回包当帧清忙（无占位残留）");
  ok(document.querySelector('[data-testid="res-panel-updated-at"]') !== null, "② 回包后时间戳可见");

  await act(async () => {
    refreshBtn().click();
    await flush();
  });
  ok(queue.length === 2, "手动刷新发起第二笔请求");
  ok(refreshBtn().getAttribute("data-busy") === "true", "③ 按下即忙（下一绘制帧可见）");
  await act(async () => { await flush(); await flush(); });
  ok(refreshBtn().getAttribute("data-busy") === "true", "③ 慢操作忙碌态持续（等待可辨）");

  await act(async () => {
    queue[1].resolve(mkFrame("v2"));
    await flush();
  });
  ok(refreshBtn().getAttribute("data-busy") !== "true", "② 结果到达忙碌清除");

  await act(async () => { root.unmount(); });
  dom.window.close();
}

// ── ④⑤ 后台刷新失败：旧内容保留 + 失败可见 + 不抢焦点 + 重试可用 ──
section("④⑤ 失败恢复与不抢焦点");
{
  const dom = installDom();
  const shim = installIntervalShim();
  const { queue, load } = controlledLoad();
  const root = await mountPanel(load);
  await act(async () => {
    queue[0].resolve(mkFrame("v1"));
    await flush();
  });
  ok(document.querySelector('[data-testid="res-system"]') !== null, "首包成功，内容面渲染");

  refreshBtn().focus();
  const focusBefore = document.activeElement;

  // 后台 tick 发起刷新并失败。
  let tickId = -1;
  await act(async () => {
    const t = shim.timers[shim.timers.length - 1];
    tickId = t ? t.id : -1;
    if (tickId >= 0) shim.fire(tickId);
    await flush();
  });
  ok(queue.length === 2, "后台 tick 发起第二笔请求");
  await act(async () => {
    queue[1].reject(new Error("backend busy"));
    await flush();
  });
  const errorBox = document.querySelector('[data-testid="res-error"]');
  ok(errorBox !== null, "④ 刷新失败行内可见（res-error）");
  ok((errorBox?.textContent ?? "").includes("backend busy"), "④ 失败原因真实可读（不吞不虚构）");
  ok(document.querySelector('[data-testid="res-system"]') !== null, "④ 旧快照保留可读（后台失败不清内容面）");
  ok(document.activeElement === focusBefore, "④ 失败不抢焦点（焦点留在原处）");

  // ⑤ 重试 = 真实可用的下一步：点重试发起真请求；失败上下文保留到成功
  // 或新一轮失败（不因重试就抹掉失败事实），忙碌态并行表态。
  const retryBtn = document.querySelector<HTMLButtonElement>('[data-testid="res-retry"]');
  ok(retryBtn !== null, "⑤ 错误旁提供重试按钮");
  if (retryBtn) {
    await act(async () => {
      retryBtn.click();
      await flush();
    });
    ok(queue.length === 3, "⑤ 重试发起真请求");
    ok(document.querySelector('[data-testid="res-error"]') !== null, "⑤ 重试在途保留失败上下文（错误条不清）");
    ok(refreshBtn().getAttribute("data-busy") === "true", "⑤ 重试在途忙碌态并行表态");
    if (queue[2]) {
      await act(async () => {
        queue[2].resolve(mkFrame("v3"));
        await flush();
      });
    }
    ok(document.querySelector('[data-testid="res-error"]') === null, "⑤ 成功后错误清除");
    ok((document.querySelector('[data-testid="res-row-main"]')?.textContent ?? "").includes("reasonix-v3"),
      "⑤ 成功后内容更新为新快照");
  } else {
    ok(false, "⑤ 重试发起真请求（重试按钮缺席，无法继续）");
    ok(false, "⑤ 重试在途保留失败上下文（重试按钮缺席）");
    ok(false, "⑤ 重试在途忙碌态并行表态（重试按钮缺席）");
    ok(false, "⑤ 成功后错误清除（重试按钮缺席）");
    ok(false, "⑤ 成功后内容更新为新快照（重试按钮缺席）");
  }

  await act(async () => { root.unmount(); });
  dom.window.close();
}

// ── ⑥ 旧响应不覆盖当前数据（generation fence 回归保护） ────────────
section("⑥ 过期回包零写入");
{
  const dom = installDom();
  const shim = installIntervalShim();
  const { queue, load } = controlledLoad();
  const root = await mountPanel(load);

  // 手动刷新 A 在途；后台 tick 插队 B。
  await act(async () => {
    refreshBtn().click();
    await flush();
  });
  await act(async () => {
    const t = shim.timers[shim.timers.length - 1];
    if (t) shim.fire(t.id);
    await flush();
  });
  ok(queue.length === 3, "A（手动）+ B（tick）两笔在途");

  await act(async () => {
    queue[2].resolve(mkFrame("lateB"));
    await flush();
  });
  ok((document.querySelector('[data-testid="res-row-main"]')?.textContent ?? "").includes("reasonix-lateB"),
    "⑥ 新回包 B 先到，内容落 B");

  await act(async () => {
    queue[1].resolve(mkFrame("staleA"));
    await flush();
  });
  ok((document.querySelector('[data-testid="res-row-main"]')?.textContent ?? "").includes("reasonix-lateB"),
    "⑥ 晚到的过期回包 A 零写入（内容仍为 B）");
  ok(document.querySelector('[data-testid="res-error"]') === null, "⑥ 过期回包不触发错误条");

  await act(async () => { root.unmount(); });
  dom.window.close();
}

// ── ⑦ 关闭时请求未完：卸载后在途回包落空，零警告 ──────────────────
section("⑦ 卸载后在途请求安全");
{
  const dom = installDom();
  const { queue, load } = controlledLoad();
  const errors: string[] = [];
  const origError = console.error;
  console.error = (...args: unknown[]) => {
    errors.push(args.map(String).join(" "));
  };
  const root = await mountPanel(load);
  await act(async () => { root.unmount(); });
  await act(async () => {
    queue[0].resolve(mkFrame("ghost"));
    await flush();
  });
  console.error = origError;
  ok(errors.length === 0, `⑦ 卸载后回包落位零 React 警告（got ${errors.length} 条）`);
  dom.window.close();
}

process.stdout.write(`\ntl2442 resource waiting: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exitCode = 1;
