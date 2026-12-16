// Run: LANG=en node scripts/tsx-test.mjs src/__tests__/tl2272-date-separator-dom.test.tsx
//
// tl2272 消息日期分隔（date separator）——DOM 契约（jsdom harness，行模型纯
// 函数半边见 tl2272-date-separators.test.ts）：
//
//   A1 跨天出条 + 破坏即红：跨 3 日的转录恰渲染 3 条分隔条（数=跨日数）——
//      退化为逐回合出条 → 数>3 红；丢条/漏日 → 数<3 红。
//   A2 同日不重复：同日 5 回合只出 1 条，且是所在块的首行。
//   A3 三形态：Today / Yesterday / YYYY-MM-DD（LANG=en 钉住英文拷贝）。
//   A4 虚拟列表不漂移：windowed 模式（>100 completed turns）下，滚动往返后
//      每个挂载分隔条仍是所在块首行、dayKey 仍等于块内 user 行的日历日。
//   A5 重建稳定：同一 items 连续 render，分隔集合（数+dayKey 序列）不变。

import { createTranscriptHarness } from "./transcript-dom-harness";
import { formatCalendarDate } from "../lib/messageTimestamp";
import type { UserItem } from "../lib/transcriptRows";
import type { Item } from "../lib/useController";

let passed = 0;
let failed = 0;

function ok(cond: unknown, label: string) {
  if (cond) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

function eq<T>(actual: T, expected: T, label: string) {
  if (actual === expected) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`);
    failed += 1;
  }
}

// Today-anchored local dates at 10:00 (calendar buckets, not rolling 24h —
// formatDayLabel says "today" for any later-today timestamp).
const now = new Date();
const dayMs = (back: number) => new Date(now.getFullYear(), now.getMonth(), now.getDate() - back, 10, 0, 0).getTime();
const todayKey = formatCalendarDate(Date.now());

let seq = 0;
function turnAt(ms: number, text: string): Item[] {
  const user: UserItem = { kind: "user", id: `u${seq}`, text, createdAt: ms };
  const assistant: Item = { kind: "assistant", id: `a${seq}`, text: `reply: ${text}`, reasoning: "", streaming: false, createdAt: ms };
  seq += 1;
  return [user, assistant];
}

// dayKey of each user item id — the windowed drift check maps mounted blocks
// back through this (block keys embed the user id).
function dayIndexByUser(items: Item[]): Map<string, string> {
  const map = new Map<string, string>();
  for (const item of items) {
    if (item.kind === "user" && item.createdAt != null) map.set(item.id, formatCalendarDate(item.createdAt));
  }
  return map;
}

function separatorRows(container: HTMLElement): Array<HTMLElement> {
  return Array.from(container.querySelectorAll<HTMLElement>('[data-row-kind="date-separator"]'));
}

// The strip card (data-day-key/role/label) is a CHILD of the generic row
// wrapper (`transcript__row[data-row-kind]`).
function stripCard(row: HTMLElement): HTMLElement | null {
  return row.querySelector<HTMLElement>(".date-sep");
}

// The invariant that must survive every scroll/rebuild: each mounted strip is
// the FIRST row of a transcript block, and its dayKey equals the calendar day
// of that block's user turn (or of the strip itself for userless preludes).
function checkWindowedInvariants(harness: Awaited<ReturnType<typeof createTranscriptHarness>>, expected: Map<string, string>, label: string) {
  const { container } = harness;
  const rows = separatorRows(container);
  ok(rows.length > 0, `${label}: mounted separators exist`);
  let allFirstRow = true;
  let allAnchored = true;
  for (const row of rows) {
    const block = row.parentElement;
    if (!block || !block.hasAttribute("data-transcript-block-key") || block.firstElementChild !== row) allFirstRow = false;
    const blockKey = block?.getAttribute("data-transcript-block-key") ?? "";
    const userId = blockKey.startsWith("turn:") ? blockKey.slice(5).split("@")[0] : "";
    const cardDay = stripCard(row)?.dataset.dayKey;
    const expectedDay = expected.get(userId) ?? cardDay;
    if (expectedDay === undefined || cardDay !== expectedDay) allAnchored = false;
  }
  ok(allFirstRow, `${label}: every strip is the first row of its block`);
  ok(allAnchored, `${label}: every strip stays pinned to its own day's turn (no drift)`);
  const mountedBlocks = container.querySelectorAll("[data-transcript-block-key]").length;
  ok(mountedBlocks <= 40, `${label}: window stays within the mounted-block budget (${mountedBlocks})`);
  return rows;
}

console.log("\ntl2272 date separators — DOM contract");

{
  const harness = await createTranscriptHarness();
  const { container } = harness;
  try {
    // A1: three day groups — older(absolute) / yesterday / today.
    const items = [
      ...turnAt(dayMs(4), "older one"),
      ...turnAt(dayMs(4), "older two"),
      ...turnAt(dayMs(1), "yesterday only"),
      ...turnAt(dayMs(0), "today one"),
      ...turnAt(dayMs(0), "today two"),
    ];
    // The i18n dictionary loads through a dynamic import; preload it through
    // the same SSR module instance the harness renders with, so the strips
    // carry real copy on first paint (labels asserted below).
    const i18n = await harness.loadModule<{ preloadDetectedLocale: (pref?: string) => Promise<void> }>("/src/lib/i18n.tsx");
    await i18n.preloadDetectedLocale("");
    await harness.render(items);
    // Belt and braces: every strip label must be resolved copy, never a raw key.
    await harness.waitFor(
      () => Array.from(container.querySelectorAll(".date-sep__label")).every((el) => !el.textContent?.startsWith("history.")),
      "i18n dictionary loaded",
    );
    const rows = separatorRows(container);
    eq(rows.length, 3, "A1/R1: separator count = cross-day count (3) — per-turn degradation or missed days go red");
    const dayKeys = () => rows.map((row) => stripCard(row)?.dataset.dayKey ?? "").join(",");
    eq(dayKeys(), `${formatCalendarDate(dayMs(4))},${formatCalendarDate(dayMs(1))},${todayKey}`, "A1: strips ascend with day order, one per day");

    // A3: three label forms (LANG=en).
    const labelOf = (row: HTMLElement) => row.querySelector(".date-sep__label")?.textContent ?? "";
    eq(labelOf(rows[2]), "Today", "A3: today strip reads the today bucket");
    eq(labelOf(rows[1]), "Yesterday", "A3: yesterday strip reads the yesterday bucket");
    const olderLabel = labelOf(rows[0]);
    ok(new RegExp(`^${formatCalendarDate(dayMs(4))}$`).test(olderLabel), `A3: older strip reads the absolute date (${olderLabel})`);
    ok(rows.every((row) => stripCard(row)?.getAttribute("role") === "separator"), "A3: strips expose role=separator");

    // A5: the same items re-render → identical separator set.
    await harness.render(items);
    await harness.waitFor(
      () => Array.from(container.querySelectorAll(".date-sep__label")).every((el) => !el.textContent?.startsWith("history.")),
      "i18n dictionary loaded after re-render",
    );
    const rowsAgain = separatorRows(container);
    const dayKeysAgain = () => rowsAgain.map((row) => stripCard(row)?.dataset.dayKey ?? "").join(",");
    eq(dayKeysAgain(), dayKeys(), "A5: re-render keeps the separator set stable");
    eq(rowsAgain.length, rows.length, "A5: re-render keeps the separator count");
  } finally {
    await harness.unmount();
    await harness.close();
  }
}

{
  // A2: five same-day turns → exactly one strip, first row of the first block.
  const harness = await createTranscriptHarness();
  const { container } = harness;
  try {
    const items = [
      ...turnAt(dayMs(0), "s1"),
      ...turnAt(dayMs(0), "s2"),
      ...turnAt(dayMs(0), "s3"),
      ...turnAt(dayMs(0), "s4"),
      ...turnAt(dayMs(0), "s5"),
    ];
    await harness.render(items);
    const rows = separatorRows(container);
    eq(rows.length, 1, "A2: five same-day turns render exactly one strip");
    const block = rows[0]?.parentElement;
    eq(rows[0]?.parentElement?.firstElementChild === rows[0], true, "A2: the strip is the first row of the day's first block");
    ok((block?.querySelector('.transcript__row[data-row-kind="user"]')?.textContent ?? "").includes("s1"), "A2: the strip leads the day's first turn (s1)");
  } finally {
    await harness.unmount();
    await harness.close();
  }
}

{
  // A4: virtual window (120 turns > 100 threshold → windowed), one turn per
  // day. Scroll round-trips must not drift the strips off their days.
  const harness = await createTranscriptHarness({ deterministic: true, viewportHeight: 800, rowHeight: 24 });
  const { container } = harness;
  const { act } = await import("react");
  try {
    const items: Item[] = [];
    for (let back = 119; back >= 0; back -= 1) items.push(...turnAt(dayMs(back), `day -${back}`));
    const expectedDays = dayIndexByUser(items);
    await harness.render(items);
    await harness.waitFor(() => Boolean(container.querySelector('[data-transcript-render-mode="windowed"]')), "window adapter loaded");
    await harness.settle();
    const mode = container.querySelector('[data-transcript-render-mode="windowed"]');
    ok(mode != null, "A4: 120 completed turns engage the virtual window");
    const rows = checkWindowedInvariants(harness, expectedDays, "A4 initial");
    ok(rows.length > 0, "A4: strips present before scroll");

    const reader = harness.scrollElement();
    // Reader takeover to the middle of the history, then settle — the mounted
    // set changes completely; the invariants must hold on the new subset.
    // (Two separate act() calls mirror transcript-viewport: wheel and the
    // native scroll it drives belong to different tasks on a real browser.)
    await act(async () => {
      reader.dispatchEvent(new harness.dom.window.WheelEvent("wheel", { deltaY: -1000, bubbles: true }));
    });
    await harness.flush();
    await act(async () => {
      reader.scrollTop = Math.floor(reader.scrollHeight / 2);
      reader.dispatchEvent(new Event("scroll"));
    });
    await harness.settle();
    checkWindowedInvariants(harness, expectedDays, "A4 mid-scroll");

    await act(async () => {
      reader.dispatchEvent(new harness.dom.window.WheelEvent("wheel", { deltaY: -1000, bubbles: true }));
    });
    await harness.flush();
    await act(async () => {
      reader.scrollTop = 0;
      reader.dispatchEvent(new Event("scroll"));
    });
    await harness.settle();
    const topRows = checkWindowedInvariants(harness, expectedDays, "A4 top-scroll");
    ok(topRows.length >= 1, "A4: the oldest day's strip is mounted at the top of history");
    eq(stripCard(topRows[0])?.dataset.dayKey, formatCalendarDate(dayMs(119)), "A4: the first mounted strip is the oldest day (-119)");
  } finally {
    await harness.unmount();
    await harness.close();
  }
}

console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
