// Run: tsx src/__tests__/tl2105b-compaction-segments.test.tsx
//
// tl2105b 增量3 验收（前端半）：分块压缩的每段状态（段索引/状态/长度/已输出
// tokens）随 CompactionProgress 结构化下发后——
//  1) reducer：compaction_progress 把 segments 写上 pending 卡；无 segments
//     的后续事件不清掉已有值（c.segments ?? cur.segments）；
//  2) 组件：带 segments 的 pending 卡渲染悬浮提示腿（Tooltip 载体），无
//     segments 的 pending 卡（legacy/单发载荷）卡面无该腿——默认视图零改动
//     的破坏即红对偶。

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { LocaleProvider } from "../lib/i18n";
import { CompactionCard } from "../components/TranscriptCards";
import { initialState, reducer, type Item, type State } from "../lib/useController";
import type { WireEvent } from "../lib/types";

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
const container = dom.window.document.getElementById("root") as HTMLElement;

const segmentsFixture: import("../lib/types").CompactionSegmentView[] = [
  { index: 1, status: "done", messages: 12, tokens: 45600, outputTokens: 890 },
  { index: 2, status: "running", messages: 9, tokens: 38200 },
  { index: 3, status: "pending", messages: 15, tokens: 51200 },
];

// ── Part A: reducer ──────────────────────────────────────────────────────────

{
  process.stdout.write("reducer: compaction_progress carries segments onto the pending card\n");
  let s: State = initialState;
  s = reducer(s, { type: "event", e: { kind: "compaction_started", compaction: { trigger: "auto" } } as unknown as WireEvent });
  s = reducer(s, { type: "event", e: { kind: "compaction_progress", compaction: { trigger: "auto", done: 1, total: 3, tokens: 890, segments: segmentsFixture } } as unknown as WireEvent });
  const card = lastCompaction(s);
  ok(Array.isArray(card.segments) && card.segments.length === 3, "progress: segments written to the pending card");
  ok(card.segments?.[0]?.status === "done" && card.segments?.[0]?.outputTokens === 890, "progress: segment fields survive the reducer");
}

{
  process.stdout.write("reducer: a segment-less progress event keeps existing segments\n");
  let s: State = initialState;
  s = reducer(s, { type: "event", e: { kind: "compaction_started", compaction: { trigger: "auto" } } as unknown as WireEvent });
  s = reducer(s, { type: "event", e: { kind: "compaction_progress", compaction: { trigger: "auto", done: 1, total: 3, segments: segmentsFixture } } as unknown as WireEvent });
  s = reducer(s, { type: "event", e: { kind: "compaction_progress", compaction: { trigger: "auto", done: 2, total: 3, tokens: 1200 } } as unknown as WireEvent });
  const card = lastCompaction(s);
  ok(Array.isArray(card.segments) && card.segments.length === 3, "segment-less progress does not clear segments");
  ok(card.tokens === 1200 && card.done === 2, "segment-less progress still updates the readout legs");
}

// ── Part B: 组件渲染 ────────────────────────────────────────────────────────

let root: Root | null = null;

function renderCard(item: CompactionItem): string {
  if (!root) root = createRoot(container);
  act(() => {
    root!.render(<LocaleProvider><CompactionCard item={item} /></LocaleProvider>);
  });
  const html = container.innerHTML;
  return html;
}

{
  process.stdout.write("component: pending card with segments renders the hover hint leg\n");
  const item: CompactionItem = { kind: "compaction", id: "cs1", pending: true, trigger: "auto", messages: 0, summary: "", archive: "", done: 1, total: 3, segments: segmentsFixture };
  const html = renderCard(item);
  ok(html.includes("Hover for segment progress"), "hover hint leg present (en locale)");
  ok(html.includes("compaction--pending"), "card stays the pending shape");
}

{
  process.stdout.write("component: pending card WITHOUT segments stays byte-shaped (破坏即红对偶)\n");
  const item: CompactionItem = { kind: "compaction", id: "cs2", pending: true, trigger: "auto", messages: 0, summary: "", archive: "", done: 1, total: 3 };
  const html = renderCard(item);
  ok(!html.includes("Hover for segment progress"), "no hover hint leg on legacy payloads");
  ok(!html.includes("segmentsTitle"), "no popover content on legacy payloads");
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);

// tl2234 增量（tl2105b TIMEOUT 装置修，包154 定性=环境型 process-not-exiting）：
// 套件尾显式卸载 root 并关闭 jsdom window——pending 卡 useTick（workStatus.ts
// setInterval 1s + visibilitychange listener）的 cleanup 只在 unmount 时跑，
// 不卸载则 timer 常驻使进程永不退出（满载盘点 TIMEOUT 根因）。断言语义零改动。
if (root) {
  act(() => {
    root!.unmount();
  });
  root = null;
}
dom.window.close();

if (failed > 0) process.exit(1);
