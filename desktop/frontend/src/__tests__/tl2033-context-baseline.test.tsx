// Run: node scripts/tsx-test.mjs src/__tests__/tl2033-context-baseline.test.tsx
//
// tl2033 验收逐条钉：侧栏对话行 hover 显示该对话「上次实测上下文长度」
// （持久化上次实测数据，非实时估算；classic 悬浮卡专用行 + workbench 原生
// title 双出口，tl1960 纪律）。
//   ① 缓存语义（lib/sessionContextBaseline）：未加载=undefined+未 loaded；
//     拉到值/无实测(=null) 都记 loaded；值/状态真变化才 notify（hover 不引发
//     无谓整树重渲染——侧栏性能红线）；失败不落失败态（旧值继续显示）；
//     节流入口 ensure（30s/路径至多一次真读，拖刷多行不逐行读 sidecar）；
//   ② 文案拼装（projectTreeContextBaselineLine）：在途不渲染（空串）；
//     无实测显「暂无实测数据」不拿 0 冒充（验收②）；值+测量时刻一行
//     （1012/1547 契约 YYYY-MM-DD HH:mm）；采样戳缺失只显值；三语逐字节钉；
//   ③ ProjectTree 接线源码钉：行进节流预拉 + 开卡真读 / 订阅补现 /
//     classic 卡专用行 + workbench title 拼行；
//   ④ CSS 行钉（anywhere 断长词不裁剪）；
//   ⑤ 三语键齐备（zh/zh-TW/en）。
//
// 破坏即红对偶：
//   - ①的「仅真变化才 notify」红掉 = hover 每次开卡都重渲染整树（性能红线破）；
//   - ①的「节流」红掉 = 拖刷侧栏=逐行 sidecar 读（性能红线破）；
//   - ②的「无实测=暂无实测数据」红掉 = 0/估算冒充实测（用户口径破）；
//   - ③的「开卡真读」红掉 = 活会话读数永久停留首拉值（上次实测口径破）。

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { JSDOM } from "jsdom";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost/", pretendToBeVisual: true });
(globalThis as unknown as { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
(globalThis as unknown as { Node: unknown }).Node = dom.window.Node;
(globalThis as unknown as { Element: unknown }).Element = dom.window.Element;
(globalThis as unknown as { HTMLElement: unknown }).HTMLElement = dom.window.HTMLElement;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });

let passed = 0;
let failed = 0;
function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`);
    failed += 1;
    process.exitCode = 1;
  }
}
function ok(value: boolean, label: string) {
  eq(Boolean(value), true, label);
}
function contains(haystack: string, needle: string, label: string) {
  ok(haystack.includes(needle), label);
}

const here = dirname(fileURLToPath(import.meta.url));
const baselineLib = await import("../lib/sessionContextBaseline");
const { projectTreeContextBaselineLine, topicActivityExactTimeLabel } = await import("../lib/projectTreeTopic");
const { tFor, preloadLocale } = await import("../lib/i18n");
// zh/zh-TW 词典懒加载（DICTS 只预装 en）——断言中文案前必须先装。
await preloadLocale("zh");
await preloadLocale("zh-TW");

// ── ① 缓存语义（window.go 注入走生产读取路径，不经 mock 单例）──
console.log("\ncontext baseline cache (tl2033) — lib semantics");
{
  // 隔离一套注入后端：逐用例可改答案/可抛错。
  let answer: unknown = null;
  let failWith: Error | null = null;
  let calls = 0;
  (dom.window as unknown as { go: unknown }).go = {
    main: {
      App: {
        async GetSessionContextBaseline(_sessionPath: string) {
          calls += 1;
          if (failWith) throw failWith;
          return answer;
        },
      },
    },
  };

  // 未加载态：undefined（区别于「加载过且无实测」），loaded=false。
  eq(baselineLib.cachedSessionContextBaseline("/s/fresh"), undefined, "cache: an unseen path answers undefined");
  eq(baselineLib.sessionContextBaselineLoaded("/s/fresh"), false, "cache: an unseen path is not loaded");

  // 订阅计数（仅真变化才 notify 的钉子）。
  let notified = 0;
  const off = baselineLib.subscribeSessionContextBaselines(() => { notified += 1; });

  // 首拉到值：缓存+loaded+notify 一次。
  answer = { promptTokens: 941000, completionTokens: 1200, coveredChars: 3700000, imageTokens: 800, providerName: "deepseek", modelRef: "deepseek-chat", sampledAtMs: 1 };
  await baselineLib.loadSessionContextBaseline("/s/a");
  eq(baselineLib.cachedSessionContextBaseline("/s/a")?.promptTokens, 941000, "load: the fetched measurement is cached");
  eq(baselineLib.sessionContextBaselineLoaded("/s/a"), true, "load: the path counts as loaded");
  eq(notified, 1, "load: the first fetch notifies (late-arrival seam)");
  eq(calls, 1, "load: the backend was consulted once");

  // 重拉同值：backend 再读（活会话实测会前进）但零 notify（性能红线）。
  await baselineLib.loadSessionContextBaseline("/s/a");
  eq(calls, 2, "reload: every card open re-reads (live sessions advance)");
  eq(notified, 1, "reload: an unchanged measurement is silent (no tree re-render per hover)");

  // 重拉变化值：notify（读数前进即时补现）。
  answer = { ...answer as Record<string, number>, promptTokens: 950000 };
  await baselineLib.loadSessionContextBaseline("/s/a");
  eq(baselineLib.cachedSessionContextBaseline("/s/a")?.promptTokens, 950000, "reload: an advanced measurement replaces the cache");
  eq(notified, 2, "reload: a changed measurement notifies");

  // 拉到无实测（null）：清缓存+loaded 保持+notify 一次（值→无是状态变化）。
  answer = null;
  await baselineLib.loadSessionContextBaseline("/s/a");
  eq(baselineLib.cachedSessionContextBaseline("/s/a"), undefined, "no data: the cache clears");
  eq(baselineLib.sessionContextBaselineLoaded("/s/a"), true, "no data: the path still counts as loaded (暂无 ≠ 未拉)");
  eq(notified, 3, "no data: value→none is a state change and notifies");
  await baselineLib.loadSessionContextBaseline("/s/a");
  eq(notified, 3, "no data: an unchanged no-data answer is silent");

  // 拉取失败：不落失败态，已缓存旧值继续显示（它本就是「上次」口径）。
  answer = { promptTokens: 1000, completionTokens: 0, coveredChars: 4000, imageTokens: 0, providerName: "p", modelRef: "m", sampledAtMs: 5 };
  await baselineLib.loadSessionContextBaseline("/s/b");
  failWith = new Error("sidecar locked");
  const survived = await baselineLib.loadSessionContextBaseline("/s/b");
  eq(baselineLib.cachedSessionContextBaseline("/s/b")?.promptTokens, 1000, "failure: the previously cached value survives");
  eq(survived?.promptTokens ?? null, 1000, "failure: the call answers the stale value instead of throwing");
  eq(notified, 4, "failure: no state change, no notify");
  failWith = null;

  // 空路径：null 应答，不产生缓存条目。
  eq(await baselineLib.loadSessionContextBaseline("   "), null, "blank path: answers null");
  eq(baselineLib.cachedSessionContextBaseline("   "), undefined, "blank path: no phantom cache entry");

  // 退订后不再通知。
  off();
  await baselineLib.loadSessionContextBaseline("/s/c");
  eq(notified, 4, "unsubscribe stops notifications");

  // ── 节流入口（行 mouseEnter 用，30s/路径至多一次真读）──
  let ensureNotified = 0;
  const on2 = baselineLib.subscribeSessionContextBaselines(() => { ensureNotified += 1; });
  answer = { promptTokens: 7800, completionTokens: 0, coveredChars: 30000, imageTokens: 0, providerName: "p", modelRef: "m", sampledAtMs: 9 };
  const before = calls;
  await baselineLib.ensureSessionContextBaseline("/s/d");
  eq(calls, before + 1, "ensure: an unseen path does a real read");
  eq(baselineLib.cachedSessionContextBaseline("/s/d")?.promptTokens, 7800, "ensure: the fresh read is cached");
  eq(ensureNotified, 1, "ensure: a first read notifies");
  await baselineLib.ensureSessionContextBaseline("/s/d");
  eq(calls, before + 1, "ensure: a fresh path (within throttle) skips the backend (拖刷多行不逐行读 sidecar)");
  eq(ensureNotified, 1, "ensure: a throttled re-entry is silent");
  await baselineLib.ensureSessionContextBaseline("/s/d", 0);
  eq(calls, before + 2, "ensure: maxAgeMs=0 forces a real read (卡开缝可显式绕过)");
  eq(ensureNotified, 1, "ensure: an unchanged forced re-read is silent (零重渲染)");
  eq(await baselineLib.ensureSessionContextBaseline("   "), null, "ensure: a blank path answers null");
  on2();
  eq(ensureNotified, 1, "ensure unsubscribe stops notifications");
}

// ── ② 文案拼装 ──
console.log("\ncontext baseline line (tl2033) — display copy");
{
  const zh = tFor("zh");
  const zhTW = tFor("zh-TW");
  const en = tFor("en");
  // 本地时区构造，逐字节钉时刻格式（1012/1547 契约 YYYY-MM-DD HH:mm）。
  const sampledAt = new Date(2026, 11, 5, 3, 27).getTime();
  eq(topicActivityExactTimeLabel(sampledAt), "2026-12-05 03:27", "time: the measurement stamp uses the hover exact-time contract");

  // 在途（loaded=false）：空串=不渲染行（不留 flex gap 空缝）。
  eq(projectTreeContextBaselineLine(undefined, false, zh), "", "in flight: no line renders");
  eq(projectTreeContextBaselineLine({ promptTokens: 5, sampledAtMs: sampledAt }, false, zh), "", "in flight: even with a value no line renders");

  // 拉过且无实测：「暂无实测数据」——不拿 0/估算冒充（验收②）。
  eq(projectTreeContextBaselineLine(null, true, zh), "暂无实测数据", "missing: zh shows the no-measurement copy");
  eq(projectTreeContextBaselineLine(null, true, zhTW), "暫無實測數據", "missing: zh-TW shows the no-measurement copy");
  eq(projectTreeContextBaselineLine(null, true, en), "No measured data yet", "missing: en shows the no-measurement copy");
  eq(projectTreeContextBaselineLine({ promptTokens: 0, sampledAtMs: 0 }, true, zh), "暂无实测数据", "missing: a zero prompt count never masquerades as a measurement");
  eq(projectTreeContextBaselineLine({ promptTokens: -5, sampledAtMs: 0 }, true, zh), "暂无实测数据", "missing: a negative count never masquerades either");

  // 有实测：值+时刻一行。
  const reading = { promptTokens: 941000, sampledAtMs: sampledAt };
  eq(projectTreeContextBaselineLine(reading, true, zh), "上下文 941K tokens · 上次实测 2026-12-05 03:27", "value: zh renders count+stamp on one line");
  eq(projectTreeContextBaselineLine(reading, true, zhTW), "上下文 941K tokens · 上次實測 2026-12-05 03:27", "value: zh-TW renders count+stamp on one line");
  eq(projectTreeContextBaselineLine(reading, true, en), "941K tokens in context · measured 2026-12-05 03:27", "value: en renders count+stamp on one line");

  // 采样戳缺失（persist 链今天总会盖戳，防御位）：只显值。
  eq(projectTreeContextBaselineLine({ promptTokens: 1500, sampledAtMs: 0 }, true, zh), "上下文 1.5K tokens", "no stamp: the value alone renders");
}

// ── ③ ProjectTree 接线源码钉 ──
console.log("\ncontext baseline hover wiring (tl2033)");
{
  const treeSource = readFileSync(resolve(here, "../components/ProjectTree.tsx"), "utf8");
  contains(treeSource, "loadSessionContextBaseline(node.sessionPath)", "hover: the card open does a real read (350ms debounced, non-hover = zero queries)");
  contains(treeSource, "ensureSessionContextBaseline(node.sessionPath)", "hover: row mouseEnter primes the cache under a 30s/path throttle (拖刷不逐行读)");
  contains(treeSource, "subscribeSessionContextBaselines", "hover: a cache subscription re-renders the card when a late fetch lands");
  contains(treeSource, "projectTreeContextBaselineLine(", "hover: the classic card renders through the shared line builder");
  contains(treeSource, "project-tree__hover-card-context", "hover: the classic card carries a dedicated context line");
  contains(treeSource, "sessionContextBaselineLoaded(hoverCard.sessionPath)", "hover: loaded vs in-flight is distinguished (暂无 ≠ 未拉)");
  contains(treeSource, "cachedSessionContextBaseline(hoverCard.sessionPath)", "hover: the line reads the live cache");
  contains(treeSource, "rowContextLine", "hover: the workbench native title carries the same line (tl1960 双出口：原生 title 与 classic 卡)");
}

// ── ④ CSS 行钉 ──
console.log("\ncontext baseline css (tl2033)");
{
  const css = readFileSync(resolve(here, "../styles.css"), "utf8");
  const block = css.slice(css.indexOf(".project-tree__hover-card-context"));
  contains(block, "overflow-wrap: anywhere", "css: the context line breaks long words (no clipping, duty/preview line discipline)");
  ok(block.indexOf("}") > 0 && block.slice(0, block.indexOf("}")).includes("font-size: var(--text-xs)"), "css: the context line uses the hover-card text scale");
}

// ── ⑤ 三语键齐备 ──
console.log("\ncontext baseline locales (tl2033)");
for (const locale of ["zh", "zh-TW", "en"] as const) {
  const source = readFileSync(resolve(here, `../locales/${locale}.ts`), "utf8");
  for (const key of ["projectTree.contextBaselineValue", "projectTree.contextBaselineLine", "projectTree.contextBaselineMissing"]) {
    ok(source.includes(`"${key}"`), `${locale}: ${key} exists`);
  }
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
