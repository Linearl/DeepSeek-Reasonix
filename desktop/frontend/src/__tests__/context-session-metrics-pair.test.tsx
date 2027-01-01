// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/context-session-metrics-pair.test.tsx
//
// tl2344 验收钉：右侧栏概览「会话指标」卡两两配对自适应布局——
//   ① 结构：前四项（命中/费用/时间/请求数）两两装进两个 summary-pair；
//      累计 tokens 保持 rows 直接子（通栏），可选项（分组/恢复）原顺序在
//      pair 之外，不挤占前两对。
//   ② 读数完整：五个常规读数在 DOM 中逐字完整（不截断不省略的 DOM 层证据；
//      视觉层换行行为由 bench/context-metrics-layout.mjs 真浏览器实测）。
//   ③ 交互挂点：费用 interactive 项仍落在 pair1 第二位（SessionCostStat
//      结构零触碰，tl1557 行为零回退）。
//
// 骨架照 context-session-cost-reset.test.tsx（jsdom + window.go 代理桩 +
// LocaleProvider zh 字典 preload 等待）。

import { JSDOM } from "jsdom";

const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
globalThis.localStorage = dom.window.localStorage;
localStorage.setItem("reasonix-session-metrics-fold", "expanded");
globalThis.Node = dom.window.Node;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.Event = dom.window.Event;
globalThis.CustomEvent = dom.window.CustomEvent;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
// 断言用简中 label 匹配（cost-reset 同款）：detectLocale 读 navigator.language；
// zh 字典动态 preload，挂载后 flush 一次再断言。
Object.defineProperty(dom.window.navigator, "language", { configurable: true, value: "zh-CN" });
Object.defineProperty(window, "matchMedia", {
  configurable: true,
  value: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
});
class TestResizeObserver { observe() {} unobserve() {} disconnect() {} }
(globalThis as unknown as { ResizeObserver: unknown }).ResizeObserver = TestResizeObserver;

const panelInfo = {
  usedTokens: 1200, windowTokens: 8000, promptTokens: 900, completionTokens: 300,
  totalTokens: 1200, reasoningTokens: 0, cacheHitTokens: 700, cacheMissTokens: 300,
  sessionCacheHitTokens: 700, sessionCacheMissTokens: 300, sessionCompletionTokens: 300,
  requestCount: 7, elapsedMs: 81_000,
  readFiles: [], changedFiles: [],
};
(dom.window as unknown as { go?: unknown }).go = {
  main: {
    App: new Proxy({}, {
      get: (_target, prop) => () => {
        if (prop === "ContextPanel") return Promise.resolve(panelInfo);
        return Promise.resolve(null);
      },
    }),
  },
};

const unhandled: unknown[] = [];
process.on("unhandledRejection", (reason) => { unhandled.push(reason); });

const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { LocaleProvider } = await import("../lib/i18n");
const { ContextPanel } = await import("../components/ContextPanel");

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

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

document.body.innerHTML = "<div id=\"root\"></div>";
const root = createRoot(document.getElementById("root")!);
await act(async () => {
  root.render(<LocaleProvider><ContextPanel tabId="tab-1" /></LocaleProvider>);
  // zh 字典动态 preload 落定后再断言（label 用中文匹配）。
  await sleep(50);
});
// 字典 preload 完成后 provider 会 bump dictionaryVersion 重渲染；固定 sleep
// 在慢机上可能不足，轮询到首个中文 label 出现（上限 2s）再进入结构断言。
for (let i = 0; i < 40 && document.querySelector(".context-panel__mini-stat-label")?.textContent !== "平均命中"; i++) {
  await act(async () => { await sleep(50); });
}

const section = document.querySelector<HTMLElement>(".context-panel__session-section");
ok(section !== null, "the session metrics card renders");

const rows = section?.querySelector<HTMLElement>(".context-panel__summary-rows");
ok(rows !== null, "the summary rows container renders");

// ── ① pair 结构 ──────────────────────────────────────────────────────────
const pairs = rows ? Array.from(rows.querySelectorAll<HTMLElement>(":scope > .context-panel__summary-pair")) : [];
ok(pairs.length === 2, `the first four stats are grouped into exactly two pairs (got ${pairs.length})`);

const pairLabels = (pair: HTMLElement | undefined) =>
  pair ? Array.from(pair.querySelectorAll(":scope > .context-panel__mini-stat > .context-panel__mini-stat-head > .context-panel__mini-stat-label")).map((el) => el.textContent) : [];
const pair1Labels = pairLabels(pairs[0]);
const pair2Labels = pairLabels(pairs[1]);
ok(pair1Labels.length === 2 && pair1Labels[0] === "平均命中" && pair1Labels[1] === "会话费用",
  `pair 1 groups cache-hit + session cost (got ${JSON.stringify(pair1Labels)})`);
ok(pair2Labels.length === 2 && pair2Labels[0] === "运行时间" && pair2Labels[1] === "请求数",
  `pair 2 groups elapsed time + request count (got ${JSON.stringify(pair2Labels)})`);

// ── 通栏与可选项不在 pair 内（原顺序保留，不挤占前两对） ─────────────────
const directStats = rows ? Array.from(rows.querySelectorAll(":scope > .context-panel__mini-stat")) : [];
const directLabels = directStats.map((el) => el.querySelector(".context-panel__mini-stat-label")?.textContent);
ok(directLabels.includes("累计 tokens"),
  `the cumulative token stat stays a full-width direct child of rows (got ${JSON.stringify(directLabels)})`);
ok(directStats.every((el) => !el.classList.contains("context-panel__summary-pair")),
  "no pair element leaks into the direct-child stat list");
const rowsChildren = rows ? Array.from(rows.children).map((el) => el.className) : [];
ok(rowsChildren[0]?.includes("summary-pair") && rowsChildren[1]?.includes("summary-pair"),
  "the two pairs keep the original head order (no optional row jumps ahead of them)");
ok(rowsChildren.slice(2).every((cn) => cn.includes("mini-stat")),
  "rows after the pairs are plain full-width stats");

// ── ② 读数逐字完整（DOM 全文存在；fixture 固定值对照） ────────────────────
function valueOf(labelText: string): string | null {
  const stat = rows ? Array.from(rows.querySelectorAll(".context-panel__mini-stat")).find((el) => el.querySelector(".context-panel__mini-stat-label")?.textContent === labelText) : undefined;
  return stat?.querySelector("strong")?.textContent ?? null;
}
// fixture：hit 700/miss 300 → 70.0%；elapsed 81s → 1分21秒；requests 7；tokens 1200。
ok(valueOf("平均命中")?.includes("70.0%") === true, `cache hit readout is fully rendered (got ${JSON.stringify(valueOf("平均命中"))})`);
ok(valueOf("运行时间") === "1分21秒", `elapsed readout is fully rendered (got ${JSON.stringify(valueOf("运行时间"))})`);
ok(valueOf("请求数") === "7", `request count readout is fully rendered (got ${JSON.stringify(valueOf("请求数"))})`);
const tokensValue = valueOf("累计 tokens");
ok(tokensValue !== null && tokensValue.replace(/[≈~\s,]/g, "").includes("1200") === true,
  `cumulative token readout is fully rendered (got ${JSON.stringify(tokensValue)})`);
ok(valueOf("会话费用") !== null, "the session cost readout renders inside pair 1");

// ── ③ 交互挂点零回退 ─────────────────────────────────────────────────────
const interactive = rows?.querySelector<HTMLElement>(".context-panel__mini-stat--interactive");
ok(interactive !== null, "the cost stat keeps its interactive class");
ok(interactive?.parentElement?.classList.contains("context-panel__summary-pair") === true,
  "the interactive cost stat is the second item of pair 1");
ok(pair1Labels[1] === "会话费用" && interactive?.querySelector(".context-panel__mini-stat-label")?.textContent === "会话费用",
  "the interactive slot still belongs to the session cost item");

await act(async () => root.unmount());
dom.window.close();

const noise = unhandled.filter((reason) => !(reason instanceof Error && /ContextPanel|PlanUsage|OpenCodeGo|bridge/i.test(String((reason as Error).message))));
console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total${noise.length ? `, ${noise.length} unhandled bridge rejections` : ""}`);
if (failed > 0) process.exit(1);
if (noise.length > 0) {
  for (const reason of noise) console.error("  unhandled rejection:", reason);
  process.exit(1);
}
