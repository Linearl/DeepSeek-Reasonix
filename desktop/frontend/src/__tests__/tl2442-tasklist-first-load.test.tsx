// Run: node scripts/tsx-test.mjs src/__tests__/tl2442-tasklist-first-load.test.tsx
//
// tl2442 验收 ③（任务列表落点）—— 任务面板首次加载与手动刷新的等待反馈
// 回归保护（验收矩阵第 1/3 行）：
//   ① 首载在途 → tl-loading 提示当帧可见（不白屏不空转）；
//   ② 慢响应 → 提示持续（「在等什么」= 任务库读取）；
//   ③ 失败 → tl-error 错误卡（真实原因）+ 重试钮（带 testid，真实下一步）；
//   ④ 重试成功 → 错误清除、卡片渲染（失败恢复闭环）；
//   ⑤ 手动刷新 → 刷新钮忙碌表态（内容在场时也有等待反馈，不再只有首载
//      才有 loading 提示）；
//   ⑥ 旧请求晚到 → 过期回包零写入（seq fence 回归保护）；
//   ⑦ 关闭时请求未完 → 卸载后落空，零 React 警告；
//   ⑧ 三语 key：tasklist.refreshing 三方言齐备。
//
// 破坏即红锚：摘掉 tl-refresh 的忙碌置位 → ⑤ 红；摘掉重试钮 testid → ③ 红。

import { JSDOM } from "jsdom";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

import { act } from "react";
import { createRoot } from "react-dom/client";
import { TasklistPanel, type TasklistPanelBindings } from "../components/TasklistPanel";
import type { TasklistOverview, TasklistQueryResult } from "../lib/bridge";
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
  globalThis.HTMLInputElement = dom.window.HTMLInputElement;
  globalThis.Event = dom.window.Event;
  globalThis.KeyboardEvent = dom.window.KeyboardEvent;
  globalThis.MouseEvent = dom.window.MouseEvent;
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

interface Deferred {
  promise: Promise<TasklistOverview>;
  resolve: (v: TasklistOverview) => void;
  reject: (e: unknown) => void;
}
function defer(): Deferred {
  let resolve!: Deferred["resolve"];
  let reject!: Deferred["reject"];
  const promise = new Promise<TasklistOverview>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

const FIXTURE_OVERVIEW: TasklistOverview = {
  path: "D:/fixture/tasklist.db",
  total: 7, pending: 4, done: 2, cancelled: 1,
  byStatus: [
    { key: "done", count: 1 }, { key: "verified", count: 1 }, { key: "cancelled", count: 1 },
    { key: "pending", count: 1 }, { key: "blocked", count: 1 }, { key: "partial", count: 1 }, { key: "watching", count: 1 },
  ],
  byDomain: [{ key: "UI与交互", count: 3 }, { key: "记忆", count: 2 }],
  byPriority: [{ key: "P1", count: 2 }, { key: "P2", count: 2 }, { key: "", count: 1 }],
  openByDomain: [{ key: "记忆", count: 2 }, { key: "UI与交互", count: 1 }],
  openByPriority: [{ key: "P1", count: 1 }, { key: "", count: 1 }],
  generatedAt: "2026-11-22T08:00:00+08:00",
  cached: false,
};

function baseBindings(getOverview: TasklistPanelBindings["getOverview"]): TasklistPanelBindings {
  return {
    getOverview,
    queryTasks: () => Promise.resolve({ path: "", total: 0, limited: false, elapsedMs: 0, rows: [] } as TasklistQueryResult),
    settings: () => Promise.resolve({ tasklistDbPath: "" } as TasklistPanelBindings extends never ? never : never),
    openBoard: () => Promise.resolve({ path: "", stale: false, opened: true, error: "", refreshed: false, refreshMs: 0, refreshError: "" }),
    getTaskDetail: () => Promise.reject(new Error("not wired in this fixture")),
    saveTask: () => Promise.reject(new Error("not wired in this fixture")),
    addTask: () => Promise.resolve({ ok: true, error: "", output: "", num: 0 }),
    probeWrite: () => Promise.resolve({ available: true, reason: "", python: "python", scriptPath: "tl.py" }),
    listVersions: () => Promise.resolve({ path: "", hasTable: false, versions: [] }),
  };
}

async function mountPanel(bindings: TasklistPanelBindings) {
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);
  await act(async () => {
    root.render(
      <LocaleProvider>
        <TasklistPanel open onClose={() => {}} bindings={bindings} />
      </LocaleProvider>,
    );
    await flush();
  });
  return root;
}

function refreshBtn(): HTMLButtonElement {
  const el = document.querySelector<HTMLButtonElement>('[data-testid="tl-refresh"]');
  if (!el) throw new Error("tl-refresh button missing");
  return el;
}

console.log("\ntl2442 tasklist first load: loading hint + error retry + busy refresh + stale fence");

// ── ⑧ 三语 key 同步 ────────────────────────────────────────────────
section("⑧ 三语 key 同步");
{
  const en = read("src/locales/en.ts");
  const zh = read("src/locales/zh.ts");
  const zhTw = read("src/locales/zh-TW.ts");
  let okAll = true;
  for (const key of ["tasklist.refreshing"]) {
    for (const [name, src] of [["en", en], ["zh", zh], ["zh-TW", zhTw]] as const) {
      if (!src.includes(`"${key}"`)) {
        okAll = false;
        process.stdout.write(`        missing ${key} in ${name}\n`);
      }
    }
  }
  ok(okAll, "tasklist.refreshing 三方言齐备（en/zh/zh-TW）");
}

// ── ①② 首载在途提示 + ③ 失败卡重试 ────────────────────────────────
section("①②③④ 首载等待与失败恢复");
{
  const dom = installDom();
  const queue: Deferred[] = [];
  const bindings = baseBindings(() => {
    const d = defer();
    queue.push(d);
    return d.promise;
  });
  const root = await mountPanel(bindings);

  ok(queue.length >= 1, "打开即发起总览查询");
  ok(document.querySelector('[data-testid="tl-loading"]') !== null, "① 首载在途 loading 提示当帧可见");
  await act(async () => { await flush(); await flush(); });
  ok(document.querySelector('[data-testid="tl-loading"]') !== null, "② 慢响应提示持续（等待可辨）");

  // 失败：错误卡 + 重试钮（真实下一步）。
  await act(async () => {
    queue[queue.length - 1].reject(new Error("tasklist db locked"));
    await flush();
  });
  const errCard = document.querySelector('[data-testid="tl-error"]');
  ok(errCard !== null, "③ 失败渲染错误卡（不白屏）");
  ok((errCard?.textContent ?? "").includes("tasklist db locked"), "③ 错误卡携带真实原因");
  const retryBtn = document.querySelector<HTMLButtonElement>('[data-testid="tl-error-retry"]');
  ok(retryBtn !== null, "③ 错误卡提供重试按钮（tl-error-retry）");

  // 重试成功：错误清除、卡片渲染。
  const queueLenBeforeRetry = queue.length;
  await act(async () => {
    retryBtn?.click();
    await flush();
  });
  if (retryBtn && queue.length > queueLenBeforeRetry) {
    ok(true, "④ 重试发起真请求");
    await act(async () => {
      queue[queue.length - 1].resolve({ ...FIXTURE_OVERVIEW });
      await flush();
    });
    ok(document.querySelector('[data-testid="tl-error"]') === null, "④ 成功后错误清除");
    ok(document.querySelector('[data-testid="tl-cards"]') !== null, "④ 恢复后统计卡片渲染");
  } else {
    ok(false, "④ 重试发起真请求（重试钮缺席或未入队）");
    ok(false, "④ 成功后错误清除（重试链路未走通）");
    ok(false, "④ 恢复后统计卡片渲染（重试链路未走通）");
  }

  await act(async () => { root.unmount(); });
  dom.window.close();
}

// ── ⑤ 手动刷新忙碌表态 + ⑥ 旧请求晚到 ─────────────────────────────
section("⑤⑥ 刷新忙碌与过期回包");
{
  const dom = installDom();
  const queue: Deferred[] = [];
  const bindings = baseBindings(() => {
    const d = defer();
    queue.push(d);
    return d.promise;
  });
  const root = await mountPanel(bindings);
  await act(async () => {
    queue[queue.length - 1].resolve({ ...FIXTURE_OVERVIEW });
    await flush();
  });
  ok(document.querySelector('[data-testid="tl-cards"]') !== null, "首包成功卡片渲染");

  // 手动刷新：按钮忙碌表态（内容在场时也有等待反馈）。
  await act(async () => {
    refreshBtn().click();
    await flush();
  });
  ok(refreshBtn().getAttribute("data-busy") === "true" && refreshBtn().getAttribute("aria-busy") === "true",
    "⑤ 手动刷新按下即忙（下一绘制帧可见）");
  await act(async () => { await flush(); await flush(); });
  ok(refreshBtn().getAttribute("data-busy") === "true", "⑤ 慢响应忙碌持续");

  // 旧请求晚到：再点一次刷新（seq 更新），让第 2 笔回包先到、第 1 笔晚到。
  await act(async () => {
    refreshBtn().click();
    await flush();
  });
  ok(queue.length >= 3, "⑥ 两笔刷新在途");
  const last = queue[queue.length - 1];
  const prev = queue[queue.length - 2];
  await act(async () => {
    last.resolve({ ...FIXTURE_OVERVIEW, total: 9 });
    await flush();
  });
  const cardsText = document.querySelector('[data-testid="tl-cards"]')?.textContent ?? "";
  ok(cardsText.includes("9"), "⑥ 新回包落位（total=9）");
  await act(async () => {
    prev.reject(new Error("late arrival"));
    await flush();
  });
  ok(document.querySelector('[data-testid="tl-error"]') === null, "⑥ 过期回包晚到零写入（不触发错误卡）");
  const cardsText2 = document.querySelector('[data-testid="tl-cards"]')?.textContent ?? "";
  ok(cardsText2.includes("9"), "⑥ 内容仍为新回包（不被旧回包覆盖）");

  await act(async () => {
    queue[queue.length - 1].resolve({ ...FIXTURE_OVERVIEW, total: 9 });
    await flush();
  });
  ok(refreshBtn().getAttribute("data-busy") !== "true", "⑤ 全部回包落定忙碌清除");

  await act(async () => { root.unmount(); });
  dom.window.close();
}

// ── ⑦ 关闭时请求未完：卸载后在途回包落空，零警告 ──────────────────
section("⑦ 卸载后在途请求安全");
{
  const dom = installDom();
  const queue: Deferred[] = [];
  const bindings = baseBindings(() => {
    const d = defer();
    queue.push(d);
    return d.promise;
  });
  const errors: string[] = [];
  const origError = console.error;
  console.error = (...args: unknown[]) => {
    errors.push(args.map(String).join(" "));
  };
  const root = await mountPanel(bindings);
  await act(async () => { root.unmount(); });
  await act(async () => {
    queue[0].resolve({ ...FIXTURE_OVERVIEW });
    await flush();
  });
  console.error = origError;
  ok(errors.length === 0, `⑦ 卸载后回包落位零 React 警告（got ${errors.length} 条）`);
  dom.window.close();
}

process.stdout.write(`\ntl2442 tasklist first load: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exitCode = 1;
