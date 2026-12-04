// Run: node scripts/tsx-test.mjs src/__tests__/tl2023-fold-map.test.tsx
//
// tl2023 验收（前端半）：折叠地图最小形态——折叠回执卡片 #n 源位置可点、
// 点击滚动可达原文段。
//  A) 纯函数 splitFoldNoteRefs / foldNoteRefNumbers：#数字 引用切分；
//     #非数字（标题/十六进制/锚链接）保持原文（假阳性防线）。
//  B) 纯函数 foldSegmentSpan / foldSegmentContentIds：段区间 = 上一张
//     折叠/压缩卡（含 pending/failed 形态）之后到本卡；首卡 = 会话开头；
//     卡不在流中 → null（诚实不跳）。
//  C) 纯函数 findFirstFoldSegmentRowHit：单行/批量行命中；无内容行 → null。
//  D) 破坏即红（渲染接线）：CompactionCard 展开态把 #n 渲染为可点按钮
//     （data-fold-ref），点击回调携卡触发；删掉 #n 接线（无回调 → 纯文本、
//     无按钮无 hint）即红。collapsed 态零 DOM 变化（准则 9 默认视图零改动）。
//  E) 三语 locale 键齐：compaction.foldMapHint / foldMapRefTitle。

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { JSDOM } from "jsdom";
import React from "react";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { LocaleProvider } from "../lib/i18n";
import { CompactionCard } from "../components/TranscriptCards";
import {
  findFirstFoldSegmentRowHit,
  foldNoteRefNumbers,
  foldSegmentContentIds,
  foldSegmentSpan,
  splitFoldNoteRefs,
} from "../lib/compactionFoldMap";
import type { Item } from "../lib/useController";
import { en } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";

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

function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) ok(true, label);
  else ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

type CompactionItem = Extract<Item, { kind: "compaction" }>;

function card(id: string, summary: string): CompactionItem {
  return { kind: "compaction", id, pending: false, trigger: "auto", messages: 3, summary, archive: "" };
}
function user(id: string): Item {
  return { kind: "user", id, text: `user ${id}` };
}
function assistant(id: string): Item {
  return { kind: "assistant", id, text: `answer ${id}`, reasoning: "", streaming: false };
}
function notice(id: string): Item {
  return { kind: "notice", id, level: "info", text: `notice ${id}` };
}

// ── Part A: 引用切分 ──────────────────────────────────────────────────────────

{
  process.stdout.write("splitFoldNoteRefs: #n 引用切分\n");
  const note = "- used auth retry logic #7\n- kept the schema dump #9";
  const segments = splitFoldNoteRefs(note);
  eq(foldNoteRefNumbers(note).join(","), "7,9", "refs parsed and sorted");
  eq(segments.filter((s) => s.kind === "ref").map((s) => (s.kind === "ref" ? s.n : -1)).join(","), "7,9", "segments carry ref values");
  eq(segments.map((s) => (s.kind === "text" ? s.text : `#${s.n}`)).join(""), note, "round-trip reconstructs the note verbatim");
}

{
  process.stdout.write("splitFoldNoteRefs: 非引用 # 保持原文（假阳性防线）\n");
  const tricky = "### header\ncolor #ff0000\nsee docs#readme\nreal ref #12";
  const segments = splitFoldNoteRefs(tricky);
  const refs = segments.filter((s) => s.kind === "ref").map((s) => (s.kind === "ref" ? s.n : -1));
  eq(refs.join(","), "12", "only bare #digits become refs");
  eq(segments.map((s) => (s.kind === "text" ? s.text : `#${s.n}`)).join(""), tricky, "round-trip verbatim on tricky text");
  eq(foldNoteRefNumbers("").length, 0, "empty note has no refs");
}

// ── Part B: 段区间 ────────────────────────────────────────────────────────────

{
  process.stdout.write("foldSegmentSpan: 首卡=会话开头，链卡递进\n");
  const items: Item[] = [
    user("u1"), assistant("a1"), user("u2"), assistant("a2"),
    card("c1", "fold one #5"),                 // 段1 = [0,4)
    user("u3"), assistant("a3"),
    card("c2", "fold two #8 #9"),              // 段2 = [5,7)
    notice("n1"),
    card("c3", "fold three #11"),              // 段3 = [8,9) — 状态行不算内容
  ];
  const c1 = items[4] as CompactionItem;
  const c2 = items[7] as CompactionItem;
  const c3 = items[9] as CompactionItem;
  const span1 = foldSegmentSpan(items, c1);
  eq(span1 ? `${span1.start},${span1.end}` : "null", "0,4", "first card spans from session start");
  const span2 = foldSegmentSpan(items, c2);
  eq(span2 ? `${span2.start},${span2.end}` : "null", "5,7", "second card spans after the first card");
  const span3 = foldSegmentSpan(items, c3);
  eq(span3 ? `${span3.start},${span3.end}` : "null", "8,9", "third card spans after the second card");
  const content3 = foldSegmentContentIds(items, span3!);
  eq(content3.size, 0, "span with only status rows has no content ids");
}

{
  process.stdout.write("foldSegmentSpan: pending/failed 卡也圈定边界；卡缺席 → null\n");
  const pendingCard: CompactionItem = { kind: "compaction", id: "cp", pending: true, trigger: "auto", messages: 0, summary: "", archive: "" };
  const items: Item[] = [user("u1"), pendingCard, user("u2"), card("c1", "note #3")];
  const span = foldSegmentSpan(items, items[3] as CompactionItem);
  eq(span ? `${span.start},${span.end}` : "null", "2,3", "pending card counts as a segment boundary");
  eq(foldSegmentSpan(items.filter((it) => it.id !== "c1"), items[3] as CompactionItem), null, "card absent from items → null (no fake jump)");
}

// ── Part C: 落点行命中 ────────────────────────────────────────────────────────

{
  process.stdout.write("findFirstFoldSegmentRowHit: 单行/批量行/无命中\n");
  const contentIds = new Set(["u1", "a2", "t1"]);
  const rows = [
    { kind: "notice", key: "r0", item: { id: "n0" } },
    { kind: "user", key: "r1", item: { id: "u1" } },
    { kind: "tool-batch", key: "r2", items: [{ id: "tx" }, { id: "t1" }] },
  ];
  const hit = findFirstFoldSegmentRowHit(rows, contentIds);
  eq(hit?.itemId, "u1", "first content row wins in document order");
  eq(hit?.row?.key, "r1", "hit carries the row for rowKey resolution");
  const batchHit = findFirstFoldSegmentRowHit([{ kind: "tool-group", key: "rb", items: [{ id: "tx" }, { id: "t1" }] }], contentIds);
  eq(batchHit?.itemId, "t1", "batch rows match per member");
  eq(findFirstFoldSegmentRowHit([{ kind: "notice", key: "r0", item: { id: "n0" } }], contentIds), null, "no content rows → null");
}

// ── Part D: 渲染接线（破坏即红） ──────────────────────────────────────────────

const dom = new JSDOM("<!doctype html><html><body><div id='root'></div></body></html>", { pretendToBeVisual: true, url: "http://localhost/" });
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
globalThis.Node = dom.window.Node;
globalThis.Element = dom.window.Element;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);

const container = dom.window.document.getElementById("root") as HTMLElement;
let root: Root | null = null;

function renderCard(node: React.ReactNode) {
  if (!root) root = createRoot(container);
  act(() => { root!.render(<LocaleProvider>{node}</LocaleProvider>); });
}

{
  process.stdout.write("CompactionCard: 展开态 #n 渲染为可点按钮，点击回调携卡触发\n");
  const clicks: CompactionItem[] = [];
  const item = card("c1", "- used auth retry #7\n- kept schema #9\nplain tail without refs");
  root = createRoot(container);
  renderCard(<CompactionCard item={item} onFoldRefClick={(c) => { clicks.push(c); }} />);
  const head = container.querySelector(".compaction__head") as HTMLButtonElement;
  ok(Boolean(head), "head renders");
  act(() => { head.click(); });
  const refs = [...container.querySelectorAll("button.compaction__ref[data-fold-ref]")];
  eq(refs.length, 2, "two #n buttons render (7 and 9)");
  eq(refs.map((b) => b.getAttribute("data-fold-ref")).join(","), "7,9", "data-fold-ref carries the ref numbers");
  const hint = container.querySelector(".compaction__foldmap-hint");
  ok(Boolean(hint), "fold-map hint line renders inside the expanded body");
  act(() => { (refs[0] as HTMLButtonElement).click(); });
  eq(clicks.length, 1, "click invokes the callback once");
  eq(clicks[0]?.id, "c1", "callback receives the card item");
}

{
  process.stdout.write("CompactionCard: 无回调/无引用 = 纯文本（删 #n 接线即红）\n");
  const item = card("c1", "- used auth retry #7");
  act(() => { root!.render(null); });
  renderCard(<CompactionCard item={item} />);
  act(() => { (container.querySelector(".compaction__head") as HTMLButtonElement).click(); });
  eq(container.querySelectorAll("button.compaction__ref").length, 0, "no handler → refs stay plain text (wiring removed = red)");
  eq(Boolean(container.querySelector(".compaction__foldmap-hint")), false, "no handler → no hint");
  ok((container.querySelector(".compaction__body")?.textContent ?? "").includes("#7"), "summary text intact");

  const noRefs = card("c2", "full-compaction briefing without any refs");
  act(() => { root!.render(null); });
  renderCard(<CompactionCard item={noRefs} onFoldRefClick={() => {}} />);
  act(() => { (container.querySelector(".compaction__head") as HTMLButtonElement).click(); });
  eq(container.querySelectorAll("button.compaction__ref").length, 0, "no refs in note → plain body");
  eq(Boolean(container.querySelector(".compaction__foldmap-hint")), false, "no refs → no hint");
}

{
  process.stdout.write("CompactionCard: collapsed 态零变化\n");
  const item = card("c1", "- ref #7 inside");
  act(() => { root!.render(null); });
  renderCard(<CompactionCard item={item} onFoldRefClick={() => {}} />);
  eq(container.querySelectorAll("button.compaction__ref").length, 0, "collapsed: no ref buttons");
  eq(Boolean(container.querySelector(".compaction__foldmap-hint")), false, "collapsed: no hint");
  eq(Boolean(container.querySelector(".compaction__body")), false, "collapsed: no body (unchanged)");
}

// ── Part E′: 接线存在源码断言（删任一环即红） ─────────────────────────────────

{
  process.stdout.write("wiring: 卡→渲染器→Transcript 三环接线在场\n");
  const testDir = dirname(fileURLToPath(import.meta.url));
  const cards = readFileSync(resolve(testDir, "../components/TranscriptCards.tsx"), "utf8");
  const renderer = readFileSync(resolve(testDir, "../components/useTranscriptRowRenderer.tsx"), "utf8");
  const transcript = readFileSync(resolve(testDir, "../components/Transcript.tsx"), "utf8");
  ok(cards.includes("data-fold-ref={segment.n}") && cards.includes("onFoldRefClick?.(item)"), "card renders clickable #n wired to the callback");
  ok(renderer.includes("onFoldRefClick?: (item: CompactionItem) => void") && renderer.includes("onFoldRefClick={onFoldRefClick}"), "row renderer threads onFoldRefClick into CompactionCard");
  ok(transcript.includes("onFoldRefClick: jumpToFoldSegment") && transcript.includes("foldSegmentSpan(items, item)"), "Transcript implements the segment jump and hands it to the renderer");
}

// ── Part E: 三语 locale 键 ────────────────────────────────────────────────────

{
  process.stdout.write("locale: foldMapHint / foldMapRefTitle 三语键齐\n");
  for (const [name, dict] of [["en", en], ["zh", zh], ["zh-TW", zhTW]] as const) {
    const hint = (dict as Record<string, string>)["compaction.foldMapHint"];
    const title = (dict as Record<string, string>)["compaction.foldMapRefTitle"];
    ok(typeof hint === "string" && hint.includes("#n"), `${name}: foldMapHint present`);
    ok(typeof title === "string" && title.includes("#n"), `${name}: foldMapRefTitle present`);
  }
}

process.stdout.write(`\ntl2023-fold-map: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
