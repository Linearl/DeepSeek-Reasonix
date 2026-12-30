// Run: tsx src/__tests__/tl2370-progress-card.test.tsx
//
// tl2370 分段压缩保底③（前端半）验收：进度卡区分计划段、实际请求和最终应用结果。
//  1) reducer 面：progress 携带 stage/stats/sessionStats 替换写入（重放不累加）；
//     迟到 progress 无 pending 卡即丢弃（终态不复活）；ok/failed Done 终值继承；
//     旧事件缺字段兼容（字段 undefined，卡面 legacy 形态）。
//  2) DOM 面：CompactionSegmentsCard 统计行（初始计划/拆分/分段请求/合并/重试/
//     复用/整次累计）+ 父子段链接（父「已拆为 #a、#b」/子「属 #n」）+ 标题与
//     明细一致（标题只数有效段）；pending 卡阶段词（合并中/待提交/分段完成）；
//     终局卡摘要缺尾行；metrics 卡计数行；三语 locale；行宽约束类（窄宽
//     省略号截断的载体——jsdom 无真实布局，宽度类+既有 tl2156 CSS 兜底，
//     视觉证据归装机复验）。

import React from "react";
import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { LocaleProvider, preloadLocale, tFor } from "../lib/i18n";
import { CompactionCard, CompactionSegmentsCard } from "../components/TranscriptCards";
import { CompactionMetricsCard, compactionHasMetrics } from "../components/CompactionMetricsCard";
import { initialState, reducer, type Item, type State } from "../lib/useController";
import type { CompactionSegmentView, WireEvent } from "../lib/types";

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

type CompactionItem = Extract<Item, { kind: "compaction" }>;

function lastCompaction(s: State): CompactionItem {
  const found = [...s.items].reverse().find((it): it is CompactionItem => it.kind === "compaction");
  if (!found) throw new Error("no compaction item in state");
  return found;
}

function installDom() {
  const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
    pretendToBeVisual: true,
    url: "http://localhost/",
  });
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.window = dom.window as unknown as Window & typeof globalThis;
  globalThis.document = dom.window.document;
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  globalThis.Node = dom.window.Node;
  globalThis.Element = dom.window.Element;
  globalThis.HTMLElement = dom.window.HTMLElement;
  globalThis.Event = dom.window.Event;
  globalThis.MouseEvent = dom.window.MouseEvent;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  return dom;
}

const dom = installDom();

// 语言注入：LocaleProvider 的 locale 由 navigator.language 派生（readPref 恒 ""），
// 每次渲染前重定义 navigator.language 即可切三语。
function setLang(tag: string) {
  Object.defineProperty(globalThis, "navigator", {
    configurable: true,
    value: Object.create(dom.window.navigator, { language: { value: tag } }),
  });
}

// 字典懒加载：三语显式预载（tFor/DOM 断言前必须完成，否则 translate 落回 key 原文）。
await Promise.all([preloadLocale("en"), preloadLocale("zh"), preloadLocale("zh-TW")]);
setLang("en");

// 字典懒加载：三语显式预载（tFor/DOM 断言前必须完成，否则 translate 落回 key 原文）。
await Promise.all([preloadLocale("en"), preloadLocale("zh"), preloadLocale("zh-TW")]);
const container = dom.window.document.getElementById("root") as HTMLElement;

let root: Root | null = null;

function render(node: React.ReactNode): string {
  if (!root) root = createRoot(container);
  act(() => {
    root!.render(<LocaleProvider>{node}</LocaleProvider>);
  });
  return container.innerHTML;
}

const ev = (kind: WireEvent["kind"], compaction: WireEvent["compaction"]): WireEvent => ({ kind, compaction });
const dispatch = (state: State, event: WireEvent): State => reducer(state, { type: "event", e: event });

// 明细样例：4 段计划，#2 运行时拆分为 #5/#6，#7 复用（增量 carry），其余 done。
const segments: CompactionSegmentView[] = [
  { index: 1, status: "done", messages: 12, tokens: 125000, outputTokens: 890 },
  { index: 2, status: "split", messages: 24, tokens: 250000 },
  { index: 3, status: "running", messages: 10, tokens: 120000 },
  { index: 4, status: "reused", messages: 8, tokens: 64000, outputTokens: 700 },
  { index: 5, status: "done", messages: 12, tokens: 125000, outputTokens: 430, parent: 2 },
  { index: 6, status: "pending", messages: 12, tokens: 125000, parent: 2 },
];
const stats = { plannedSegments: 4, splitCount: 1, segmentRequests: 5, mergeRequests: 0, retryRequests: 1, reusedSegments: 1 };
const sessionStats = { plannedSegments: 12, splitCount: 3, segmentRequests: 14, mergeRequests: 3, retryRequests: 2, reusedSegments: 2 };

// ── Part A: reducer 面 ───────────────────────────────────────────────────────

{
  process.stdout.write("reducer: progress carries stage/stats/sessionStats (replace, replay does not accumulate)\n");
  let s: State = initialState;
  s = dispatch(s, ev("compaction_started", { trigger: "slash", pass: 1 }));
  s = dispatch(s, ev("compaction_progress", { trigger: "slash", pass: 1, done: 3, total: 4, tokens: 1200, tokensPerSec: 60, stage: "segments", stats, sessionStats, segments }));
  let card = lastCompaction(s);
  ok(card.stage === "segments" && card.stats?.plannedSegments === 4 && card.sessionStats?.plannedSegments === 12, "stage/stats/sessionStats land on the pending card");
  ok(card.segments?.length === 6 && card.segments[4]?.parent === 2, "source-ordered segment list with parent links");
  // 重放同一事件：替换语义，值不翻倍。
  const before = JSON.stringify(card.stats);
  s = dispatch(s, ev("compaction_progress", { trigger: "slash", pass: 1, done: 3, total: 4, tokens: 1200, tokensPerSec: 60, stage: "segments", stats, sessionStats, segments }));
  card = lastCompaction(s);
  ok(JSON.stringify(card.stats) === before && card.stats?.segmentRequests === 5, "replayed progress replaces the readout (重放事件不重复累加)");
  // 阶段推进。
  s = dispatch(s, ev("compaction_progress", { trigger: "slash", pass: 1, done: 4, total: 4, stage: "segments_done", stats: { ...stats, segmentRequests: 5 }, sessionStats }));
  s = dispatch(s, ev("compaction_progress", { trigger: "slash", pass: 1, stage: "merging", stats: { ...stats, segmentRequests: 5, mergeRequests: 1 }, sessionStats }));
  s = dispatch(s, ev("compaction_progress", { trigger: "slash", pass: 1, stage: "committing", stats: { ...stats, segmentRequests: 5, mergeRequests: 1 }, sessionStats }));
  ok(lastCompaction(s).stage === "committing", "stage ladder advances to committing (待提交)");
}

{
  process.stdout.write("reducer: late progress after Done must NOT resurrect the terminal card\n");
  let s: State = initialState;
  s = dispatch(s, ev("compaction_started", { trigger: "slash", pass: 1 }));
  s = dispatch(s, ev("compaction_done", { trigger: "slash", pass: 1, outcome: "ok", messages: 40, summary: "the briefing", stats, sessionStats }));
  ok(lastCompaction(s).pending === false, "pre-condition: card resolved");
  s = dispatch(s, ev("compaction_progress", { trigger: "slash", pass: 1, done: 4, total: 4, tokens: 999, tokensPerSec: 99, stage: "merging", stats: { plannedSegments: 99, segmentRequests: 99 }, sessionStats, segments }));
  const card = lastCompaction(s);
  ok(card.pending === false && card.summary === "the briefing", "late progress dropped — no terminal→running flip (迟到事件不改写终态)");
  ok(card.tokens === undefined || card.tokens !== 999, "stale readout not applied");
}

{
  process.stdout.write("reducer: ok Done inherits final stats/sessionStats/summaryTruncated; failed keeps both too\n");
  let s: State = initialState;
  s = dispatch(s, ev("compaction_started", { trigger: "auto", pass: 1 }));
  s = dispatch(s, ev("compaction_done", { trigger: "auto", pass: 1, outcome: "ok", messages: 40, summary: "briefing", stats, sessionStats, summaryTruncated: true }));
  let card = lastCompaction(s);
  ok(card.pending === false && card.stats?.plannedSegments === 4 && card.sessionStats?.plannedSegments === 12, "terminal card carries the final accounting");
  ok(card.summaryTruncated === true, "summary tail missing rides the ok card (摘要缺尾)");

  let s2: State = initialState;
  s2 = dispatch(s2, ev("compaction_started", { trigger: "auto", pass: 1 }));
  s2 = dispatch(s2, ev("compaction_progress", { trigger: "auto", pass: 1, done: 15, total: 15, stats, sessionStats, segments }));
  s2 = dispatch(s2, ev("compaction_done", { trigger: "auto", pass: 1, outcome: "failed", attempt: 1, reason: "merge recovery exhausted", errType: "merge", foldInstalled: false, stats: { ...stats, mergeRequests: 29 }, sessionStats }));
  const failed = lastCompaction(s2);
  ok(failed.failed === true && failed.stats?.mergeRequests === 29, "failed card keeps 15/15+29-send facts distinct (段数≠请求数)");
  ok(failed.stage === undefined, "no stage on a failed card");
}

{
  process.stdout.write("reducer: legacy events without the new fields keep the historical card face\n");
  let s: State = initialState;
  s = dispatch(s, { kind: "compaction_started", compaction: { trigger: "slash", pass: 1 } });
  s = dispatch(s, { kind: "compaction_progress", compaction: { trigger: "slash", pass: 1, done: 2, total: 2, tokens: 500, tokensPerSec: 30 } });
  const card = lastCompaction(s);
  ok(card.stage === undefined && card.stats === undefined && card.sessionStats === undefined && card.summaryTruncated === undefined, "legacy payload → fields absent (行不渲染=未知)");
}

// ── Part B: DOM 面 ───────────────────────────────────────────────────────────

{
  process.stdout.write("component: CompactionSegmentsCard stat rows + parent/child links, three locales\n");
  const needles: Array<[string, string[]]> = [
    ["zh", ["5 段 · 1 段在压 · 3 段完成", "初始计划 4 段", "运行时拆分 1 次", "实际分段请求 5", "其中重试 1", "复用不重发 1 段", "整次累计 12 段 · 17 请求", "已拆为 #5、#6", "属 #2"]],
    ["en", ["5 segments · 1 compacting · 3 done", "planned 4 segments", "1 runtime splits", "5 segment requests sent", "1 retries", "1 segments reused (no re-send)", "session total 12 segments · 17 requests", "split into #5, #6", "of #2"]],
    ["zh-TW", ["5 段 · 1 段在壓 · 3 段完成", "初始計劃 4 段", "運行時拆分 1 次", "實際分段請求 5", "其中重試 1", "復用不重發 1 段", "整次累計 12 段 · 17 請求", "已拆為 #5、#6", "屬 #2"]],
  ];
  for (const [tag, list] of needles) {
    setLang(tag);
    const html = render(<CompactionSegmentsCard segments={segments} stats={stats} sessionStats={sessionStats} />);
    for (const needle of list) {
      ok(html.includes(needle), `${tag}: ${needle} (标题与明细一致/来源顺序/父子链接)`);
    }
  }
  setLang("en");
}

{
  process.stdout.write("component: stat rows hidden entirely on legacy payloads (未知≠0)\n");
  const html = render(<CompactionSegmentsCard segments={segments.slice(0, 3)} />);
  ok(!html.includes("初始计划") && !html.includes("整次累计"), "no stat rows without stats (不据段数推算)");
  ok(!html.includes("已拆为") && !html.includes("属 #"), "no parent links on legacy list");
}

{
  process.stdout.write("component: pending card stage words replace the running label; legacy label unchanged\n");
  const base: CompactionItem = { kind: "compaction", id: "p1", pending: true, trigger: "slash", messages: 0, summary: "", archive: "", done: 4, total: 4, startedAt: Date.now() };
  ok(render(<CompactionCard item={base} />).includes("Compacting chunk 4/4"), "legacy pending label byte-identical (973 精确串钉)");
  const stageNeedles: Array<[string, string, string]> = [
    ["zh", "分段完成", "合并中"],
    ["en", "Segments done", "Merging"],
    ["zh-TW", "分段完成", "合併中"],
  ];
  for (const [tag, done, merging] of stageNeedles) {
    setLang(tag);
    const commit = tFor(tag as "zh" | "en" | "zh-TW")("compaction.stageCommitting");
    ok(render(<CompactionCard item={{ ...base, stage: "segments_done" }} />).includes(done), `${tag}: 分段完成 stage word`);
    ok(render(<CompactionCard item={{ ...base, stage: "merging" }} />).includes(merging), `${tag}: 合并中 stage word`);
    ok(render(<CompactionCard item={{ ...base, stage: "committing" }} />).includes(commit), `${tag}: 待提交 stage word`);
  }
  setLang("en");
}

{
  process.stdout.write("component: terminal card tail-missing row, three locales\n");
  const term: CompactionItem = { kind: "compaction", id: "t1", pending: false, trigger: "auto", messages: 40, summary: "briefing", archive: "" };
  ok(!render(<CompactionCard item={term} />).includes("Summary tail missing") && !render(<CompactionCard item={term} />).includes("摘要缺尾"), "no tail-missing row on complete digests");
  const tailNeedles: Array<[string, string]> = [
    ["zh", "摘要缺尾"],
    ["en", "Summary tail missing"],
    ["zh-TW", "摘要缺尾"],
  ];
  for (const [tag, needle] of tailNeedles) {
    setLang(tag);
    ok(render(<CompactionCard item={{ ...term, summaryTruncated: true }} />).includes(needle), `${tag}: tail-missing row visible`);
  }
  setLang("en");
}

{
  process.stdout.write("component: metrics card carries plan/request/session rows, three locales\n");
  const term: CompactionItem = { kind: "compaction", id: "m1", pending: false, trigger: "auto", messages: 40, summary: "briefing", archive: "", stats, sessionStats, durationMs: 26600 };
  ok(compactionHasMetrics(term), "metrics gate admits the stats rows");
  const metricsNeedles: Array<[string, string, string, string, string]> = [
    ["zh", "初始计划", "4 段（运行时拆分 1 次）", "分段 5 · 合并 0（重试 1）", "12 段 · 17 请求"],
    ["en", "Initial plan", "4 segments (1 runtime splits)", "5 segment · 0 merge (1 retries)", "12 segments · 17 requests"],
    ["zh-TW", "初始計劃", "4 段（運行時拆分 1 次）", "分段 5 · 合併 0（重試 1）", "12 段 · 17 請求"],
  ];
  for (const [tag, plan, planVal, reqVal, sessVal] of metricsNeedles) {
    setLang(tag);
    const html = render(<CompactionMetricsCard item={term} />);
    ok(html.includes(plan) && html.includes(planVal), `${tag}: plan row with split count`);
    ok(html.includes(reqVal), `${tag}: requests row with the retry subset`);
    ok(html.includes(sessVal), `${tag}: session row`);
  }
  setLang("en");
  const legacy: CompactionItem = { kind: "compaction", id: "m2", pending: false, trigger: "auto", messages: 40, summary: "briefing", archive: "" };
  ok(!compactionHasMetrics(legacy), "legacy payload without any metrics → Tooltip not mounted");
}

{
  process.stdout.write("component: rows carry the width-constraint class (窄宽省略号载体; tl2156 CSS)\n");
  const html = render(<CompactionSegmentsCard segments={segments} stats={stats} sessionStats={sessionStats} />);
  ok(html.includes("tooltip__segments-stats"), "stat rows ride the constrained row class (ellipsis at 320px cap)");
}

// ── Part C: 三语 ─────────────────────────────────────────────────────────────

{
  process.stdout.write("i18n: stage/stat/parent-link keys resolve in zh / en / zh-TW\n");
  const checks: Array<[string, string, string[]]> = [
    ["zh", "zh", ["分段完成", "合并中", "待提交", "复用", "已拆为 #5、#6", "初始计划 4 段"]],
    ["en", "en", ["Segments done", "Merging", "Pending commit", "reused", "split into #5, #6", "planned 4 segments"]],
    ["zh-TW", "zh-TW", ["分段完成", "合併中", "待提交", "復用", "已拆為 #5、#6", "初始計劃 4 段"]],
  ];
  for (const [, locale, needles] of checks) {
    const tt = tFor(locale as "zh" | "en" | "zh-TW");
    for (const needle of needles) {
      const resolved = needle
        .replace("分段完成", tt("compaction.stageSegmentsDone"))
        .replace("合併中", tt("compaction.stageMerging"))
        .replace("合并中", tt("compaction.stageMerging"))
        .replace("待提交", tt("compaction.stageCommitting"))
        .replace("复用", tt("compaction.segReused"))
        .replace("復用", tt("compaction.segReused"))
        .replace("已拆为 #5、#6", tt("compaction.segSplitTo", { a: 5, b: 6 }))
        .replace("已拆為 #5、#6", tt("compaction.segSplitTo", { a: 5, b: 6 }))
        .replace("split into #5, #6", tt("compaction.segSplitTo", { a: 5, b: 6 }))
        .replace("初始计划 4 段", tt("compaction.statPlanned", { n: 4 }))
        .replace("初始計劃 4 段", tt("compaction.statPlanned", { n: 4 }))
        .replace("planned 4 segments", tt("compaction.statPlanned", { n: 4 }));
      ok(resolved === needle, `${locale}: ${needle}`);
    }
  }
}

// ── Part D: 迟到事件 + 终态停表（DOM 复核）───────────────────────────────────

{
  process.stdout.write("dom: resolved card never renders a live readout or pending shape after late events\n");
  let s: State = initialState;
  s = dispatch(s, ev("compaction_started", { trigger: "slash", pass: 1 }));
  s = dispatch(s, ev("compaction_progress", { trigger: "slash", pass: 1, done: 4, total: 4, tokens: 900, tokensPerSec: 40, stage: "committing", stats, sessionStats, segments }));
  s = dispatch(s, ev("compaction_done", { trigger: "slash", pass: 1, outcome: "ok", messages: 40, summary: "briefing", stats, sessionStats }));
  s = dispatch(s, ev("compaction_progress", { trigger: "slash", pass: 1, done: 4, total: 4, tokens: 901, tokensPerSec: 41, stage: "merging", segments }));
  const html = render(<CompactionCard item={lastCompaction(s)} />);
  ok(!html.includes("compaction--pending"), "no pending shape");
  ok(!container.textContent?.includes("tokens/s"), "the collapsed card no longer shows a live rate");
  const terminal = lastCompaction(s);
  ok(terminal.tokensPerSec === 40 && terminal.tokens === 900, "late progress cannot rewrite terminal metrics");
  const metrics = render(<CompactionMetricsCard item={terminal} />);
  ok(metrics.includes("~40 tokens/s") && !metrics.includes("~41 tokens/s"), "the metrics tooltip retains the final accepted rate");
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
