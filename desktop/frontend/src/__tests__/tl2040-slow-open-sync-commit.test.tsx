// tl 2040（b 机制②残余）验收 harness：数据 promise 消费后内容必须在同一任务
// 内上屏（flushSync 同帧提交）。
//
// 机制（20261030 例：骨架 359ms 画出、内容 17.2s 后到；20261205 08:38 例：
// 后端 4.5s 就绪、前端 11.8s 才消费）：数据 promise 的消费续体被 transcript
// hydrate 长任务风暴饿——IPC 投递排在风暴任务后面，这段前端物理无解（任务
// 队列 FIFO），由 tl2040（c）归因锚交给启动线；但「消费→内容上屏」这段过去
// 还要再过一次 React 调度器 macrotask（scheduler 的 MessageChannel 消息照常
// 排队）——风暴余量继续吃掉它。tl2040 b 修后 reload 用 flushSync 在消费续体
// 同一任务里提交骨架→内容，这段空窗上界=同步渲染耗时本身（实测 20-50ms），
// 任务书验收「数据就绪后内容渲染延迟 <500ms」由同帧提交结构性满足。
//
// 破坏即红（对偶）：本测试在 resolve 之后【只排空微任务、不过任何 macrotask
// 边界】就断言内容已上屏——React 渲染若回到调度器 macrotask（删除 flushSync
// 或改回普通 setS），内容此时必然还没提交，断言必红。jsdom/Node 下 React
// scheduler 走 MessageChannel/setTimeout macrotask，与本断言形成可判读差。
//
// 附带钉（c 的门）：正常快路径（dataReadyMs<2s）不得产生 slow attribution 行。
//
// Run: node scripts/tsx-test.mjs src/__tests__/tl2040-slow-open-sync-commit.test.tsx

import * as React from "react"; // tsconfig exclude 了 __tests__，classic JSX 需显式绑定
import { JSDOM } from "jsdom";

const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/", pretendToBeVisual: true });
Object.assign(globalThis, {
  window: dom.window,
  document: dom.window.document,
  Element: dom.window.Element,
  HTMLElement: dom.window.HTMLElement,
  Node: dom.window.Node,
  Event: dom.window.Event,
  CustomEvent: dom.window.CustomEvent,
  localStorage: dom.window.localStorage,
  sessionStorage: dom.window.sessionStorage,
  IS_REACT_ACT_ENVIRONMENT: true,
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
// @ts-expect-error test harness global
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}

// ── bridge 打桩：Settings 返回手工控制 resolve 的 deferred（模拟「数据 promise
// ── 已 resolve、等待消费续体」的现场）；Proxy 兜底其余方法。 ──
const fixture = { experimentalToolOptimizations: true, desktopLanguage: "zh" };
const clone = () => JSON.parse(JSON.stringify(fixture)) as Record<string, unknown>;
type Deferred = { promise: Promise<unknown>; resolve: (v: unknown) => void };
let deferred: Deferred | null = null;
const newDeferred = (): Deferred => {
  let resolve!: (v: unknown) => void;
  const promise = new Promise((r) => { resolve = r; });
  return { promise, resolve };
};
Object.assign(dom.window, {
  go: {
    main: {
      App: new Proxy({
        Settings: () => {
          deferred = newDeferred();
          return deferred.promise;
        },
        GetModelSettingsApplication: async () => ({ application: "current" as const }),
      }, {
        get(target, prop: string) {
          if (prop in target) return (target as Record<string, unknown>)[prop];
          return async () => null;
        },
      }),
    },
  },
});

const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { LocaleProvider } = await import("../lib/i18n");
const { SettingsPanel } = await import("../components/SettingsPanel");
// 预热 SettingsPanel 内部的 lazy chunk（同一 ESM 缓存，promise 立即就绪）。
await import("../components/ExperimentalLabSection");
const { drainFrontendLogRing } = await import("../lib/frontendLog");

const container = document.getElementById("root")!;
let root: ReturnType<typeof createRoot> | null = null;
const renderPanel = () => act(async () => {
  root = createRoot(container);
  root.render(
    <LocaleProvider>
      <SettingsPanel
        initialTab="general"
        desktopPlatform="windows"
        onClose={() => {}}
        onChanged={() => {}}
        onUseSubagent={() => {}}
      />
    </LocaleProvider>,
  );
});
const unmountPanel = () => act(async () => { root?.unmount(); root = null; });
// 只排空微任务：绝不跨 macrotask 边界（React scheduler 的 MessageChannel 消息
// 与 timer 都不许跑）——这是本对偶的判读窗。
const drainMicrotasksOnly = async (rounds = 60) => {
  for (let i = 0; i < rounds; i += 1) await Promise.resolve();
};
const skeletonEl = () => document.querySelector(".empty");

console.log("\ntl 2040 settings data-ready -> content same-task commit (flushSync)");

await renderPanel();
ok(skeletonEl() !== null, "mount shows skeleton before data arrives (needsSettings && !s branch)");
ok(deferred !== null, "reload issued the settings request (deferred captured)");

// ── 对偶断言：resolve 后只排微任务，内容必须已在 DOM（同帧提交）。 ──
// 删掉 reload 里的 flushSync（改回普通 setS）→ React 渲染排进 scheduler
// macrotask → 此刻 .empty 骨架必然还在 → 本断言红（不治理必超的机制态）。
await act(async () => {
  deferred!.resolve(clone());
  await drainMicrotasksOnly();
  ok(skeletonEl() === null, "content committed in the SAME task as promise consumption (no scheduler macrotask crossed)");
});

// ── 快路径门：本次 dataReadyMs 处于正常档（<2s），不得落 slow attribution 行。 ──
// （drain 是排空语义——一次取走，分别过滤，不能排两次。）
const drained = drainFrontendLogRing();
const attributionLines = drained.filter((line) => line.includes("settings slow attribution"));
ok(attributionLines.length === 0, `fast open (<2s) emits no slow-attribution lines (got ${attributionLines.length})`);
const dataReadyLines = drained.filter((line) => line.includes("settings data ready"));
ok(dataReadyLines.length === 1, `fast open still reports its data-ready line (got ${dataReadyLines.length})`);

await unmountPanel();

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
console.log("PASS tl2040 b: data promise consumption commits skeleton->content in the same task (flushSync); fast path stays under the 2s attribution gate");
