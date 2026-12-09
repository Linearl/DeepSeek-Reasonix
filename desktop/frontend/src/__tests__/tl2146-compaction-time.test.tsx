// Run: node scripts/tsx-test.mjs src/__tests__/tl2146-compaction-time.test.tsx
//
// tl2146（tl2129 盘点 #5·时间戳补面）：压缩卡数据面此前没有任何墙钟字段
// （CompactionItem 只有 startedAt/endedAt 内存戳且水合卡不携带）——「这次压缩
// 在几点」无锚。修法=可选字段只加不改（tl2126 Segments 同款 wire/数据面
// 新增可选字段形态）：
//  ① live：compaction_started 内存戳 createdAt（973 startedAt 同约定），
//    done/failed 重建随卡携带；
//  ② 水合：wire HistoryMessage.createdAt（既有共享可选字段，user/assistant
//    已在用）在两条水合路径透传；Go legacy 回放读时填充（读路径兼容，持久化
//    零变化，sidecar 零变化）；
//  ③ 显示：终局/失败卡卡下 compaction__time 行（998 三档契约同一 CardTime）。
//
// 破坏即红对偶：缺字段旧载荷（wire 无 createdAt / 无 started 卡的 done）
// → item 无 createdAt → 卡面零新增元素，与改动前逐字节一致。

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { LocaleProvider } from "../lib/i18n";
import { CompactionCard } from "../components/TranscriptCards";
import { initialState, reducer, historyMessagesToItems, type Item, type State } from "../lib/useController";
import type { HistoryMessage } from "../lib/types";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
    process.exitCode = 1;
  }
}
function eq(actual: unknown, expected: unknown, label: string) {
  ok(actual === expected, `${label}${actual === expected ? "" : `: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`}`);
}

type CompactionItem = Extract<Item, { kind: "compaction" }>;

function lastCompaction(s: State): CompactionItem {
  const found = [...s.items].reverse().find((it): it is CompactionItem => it.kind === "compaction");
  if (!found) throw new Error("no compaction item in state");
  return found;
}

const ev = (kind: string, compaction: Record<string, unknown>) =>
  ({ type: "event", e: { kind, compaction } }) as never;

// ── ① live 数据面：started 戳 → done/failed 携带 ─────────────────────────────
{
  const realNow = Date.now;
  const STAMP = 1_765_300_000_000;
  const LATER = STAMP + 26_000;
  Date.now = () => STAMP;
  try {
    let s = reducer(initialState, ev("compaction_started", { trigger: "auto" }));
    let card = lastCompaction(s);
    eq(card.createdAt, STAMP, "compaction_started 内存戳 createdAt");

    Date.now = () => LATER;
    s = reducer(s, ev("compaction_done", { trigger: "auto", outcome: "ok", summary: "- kept", messages: 7 }));
    card = lastCompaction(s);
    ok(!card.pending, "done 后卡为终局态");
    eq(card.createdAt, STAMP, "终局卡携带 started 同刻 createdAt");

    // 失败重建：failed 卡保留 started 时刻锚（回到 STAMP 起 pass，LATER 时刻失败）。
    Date.now = () => STAMP;
    s = reducer(initialState, ev("compaction_started", { trigger: "manual" }));
    Date.now = () => LATER;
    s = reducer(s, ev("compaction_done", { trigger: "manual", outcome: "failed", attempt: 1, reason: "summarizer request failed" }));
    card = lastCompaction(s);
    ok(card.failed === true, "失败卡成立");
    eq(card.createdAt, STAMP, "失败卡携带 createdAt");

    // 破坏即红对偶：无 pending 卡的 done（legacy at<0 形态）→ 无 createdAt。
    s = reducer(initialState, ev("compaction_done", { trigger: "auto", outcome: "ok", summary: "- kept" }));
    card = lastCompaction(s);
    eq(card.createdAt, undefined, "legacy 直落终局卡无 createdAt（缺字段形态）");
  } finally {
    Date.now = realNow;
  }
}

// ── ② 水合透传：wire HistoryMessage.createdAt → item ────────────────────────
{
  const base = { role: "compaction", trigger: "manual", messages: 6, summary: "- kept", archive: "/tmp/a.jsonl" };
  const withTime = historyMessagesToItems([{ ...base, createdAt: 1_765_300_000_000 }] as HistoryMessage[], "h", 0);
  const hydrated = withTime.items.find((it): it is CompactionItem => it.kind === "compaction")!;
  eq(hydrated.createdAt, 1_765_300_000_000, "水合透传 createdAt（tl2146 新字段）");

  // tl2126 Segments 先例同款 JSON shape 断言：缺字段旧载荷逐字段不变——
  // 除 createdAt === undefined 外，item 键集合与旧形态完全一致。
  const legacy = historyMessagesToItems([{ ...base }] as HistoryMessage[], "h", 0);
  const legacyItem = legacy.items.find((it): it is CompactionItem => it.kind === "compaction")!;
  eq(legacyItem.createdAt, undefined, "缺字段旧载荷 createdAt=undefined");
  const legacyShape = JSON.stringify({ ...legacyItem, createdAt: undefined });
  const filledShape = JSON.stringify({ ...hydrated, createdAt: undefined });
  eq(legacyShape, filledShape, "旧载荷与新载荷剥掉 createdAt 后 JSON shape 逐字节一致（只加不改）");

  const failedHydrated = historyMessagesToItems([
    { role: "compaction", failed: true, attempt: 2, reason: "x", trigger: "manual", createdAt: 1_765_300_000_001 },
  ] as HistoryMessage[], "h", 0);
  const failedItem = failedHydrated.items.find((it): it is CompactionItem => it.kind === "compaction")!;
  ok(failedItem.failed === true, "水合失败卡成立");
  eq(failedItem.createdAt, 1_765_300_000_001, "水合失败卡透传 createdAt");
}

// ── ③ 渲染层：终局/失败卡卡下时间行 ──────────────────────────────────────────
{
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
  globalThis.localStorage = dom.window.localStorage;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  // 静态三档断言件：useTick 的 1s interval 钉成 no-op（tick 行为本件不断言）。
  dom.window.setInterval = (() => 0) as typeof dom.window.setInterval;
  dom.window.clearInterval = (() => undefined) as typeof dom.window.clearInterval;

  const realNow = Date.now;
  Date.now = () => new Date(2026, 11, 9, 10, 30, 0).getTime();
  const container = dom.window.document.getElementById("root") as HTMLElement;
  let root: Root | null = null;
  try {
    root = createRoot(container);
    const renderCard = (item: CompactionItem) => {
      act(() => {
        root!.render(<LocaleProvider><CompactionCard item={item} /></LocaleProvider>);
      });
    };

    // 终局卡带 createdAt → 卡下时间行（同日档）。
    renderCard({ kind: "compaction", id: "c1", pending: false, trigger: "auto", messages: 7, summary: "- kept", archive: "", createdAt: new Date(2026, 11, 9, 9, 12).getTime() });
    let time = container.querySelector(".compaction__time > .msg-meta__time")?.textContent?.trim();
    eq(time, "09:12", "终局卡卡下时间行 = 09:12");

    // 跨天档。
    renderCard({ kind: "compaction", id: "c2", pending: false, trigger: "auto", messages: 7, summary: "- kept", archive: "", createdAt: new Date(2026, 11, 5, 22, 9).getTime() });
    time = container.querySelector(".compaction__time > .msg-meta__time")?.textContent?.trim();
    eq(time, "12-05 22:09", "终局卡跨天档 = 12-05 22:09");

    // 破坏即红对偶：无 createdAt（旧水合卡）→ 无时间行 DOM，卡头零变化。
    renderCard({ kind: "compaction", id: "c3", pending: false, trigger: "auto", messages: 7, summary: "- kept", archive: "" });
    eq(container.querySelector(".compaction__time"), null, "无 createdAt 终局卡零时间行（卡面逐字节一致）");

    // 失败卡带 createdAt → 卡下时间行；无则不渲染。
    renderCard({ kind: "compaction", id: "c4", pending: false, failed: true, attempt: 1, reason: "summarizer request failed", trigger: "manual", messages: 0, summary: "", archive: "", createdAt: new Date(2026, 11, 9, 8, 1).getTime() });
    time = container.querySelector(".compaction__time > .msg-meta__time")?.textContent?.trim();
    eq(time, "08:01", "失败卡卡下时间行 = 08:01");
    renderCard({ kind: "compaction", id: "c5", pending: false, failed: true, attempt: 1, reason: "x", trigger: "manual", messages: 0, summary: "", archive: "" });
    eq(container.querySelector(".compaction__time"), null, "无 createdAt 失败卡零时间行");

    // pending 卡零变化对偶：进行中卡（live 已有「已 Xs」活读数锚）不带时间行。
    renderCard({ kind: "compaction", id: "c6", pending: true, trigger: "auto", messages: 0, summary: "", archive: "", startedAt: Date.now() - 5_000, createdAt: Date.now() });
    eq(container.querySelector(".compaction__time"), null, "pending 卡不渲染卡下时间行（卡面零变化）");

    await act(async () => {
      root?.unmount();
      root = null;
    });
  } catch (err) {
    ok(false, `component test threw: ${err}`);
  } finally {
    Date.now = realNow;
    if (root) {
      try { root.unmount(); } catch { /* already gone */ }
    }
  }
}

console.log(`\ntl2146 compaction time: ${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
