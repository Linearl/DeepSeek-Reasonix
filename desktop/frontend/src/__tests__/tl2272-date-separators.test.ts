// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2272-date-separators.test.ts
//
// tl2272 消息日期分隔（date separator）——纯行模型契约（DOM 形态见
// tl2272-date-separator-dom.test.tsx）。验收矩阵（任务书四条 + 派生行边界）：
//
//   A1 跨天出条：3 个日组的转录恰出 3 条（=跨日数，逐回合出条或漏条都红）
//   A2 同日不重复：同日多回合只出 1 条，落在当日第一个回合
//   A3 三形态：今天/昨天/YYYY-MM-DD 由 tl1924 formatDayLabel 同源给出
//   A4（虚拟列表不漂移的行模型半边）：派生行计入块行模型、块键/行键稳定，
//      重建（同一 items 再构建）逐字节一致
//   A6 tl2256 边界：分隔行无 item/messageId——durable-id 准入面不可达；
//      historyEntryIdForRow=undefined；find 文本空；selection 不染
//   R1 破坏即红对偶：A1 的计数断言本身即对偶（退化=数不等即红）
//   R2 对偶：date-separator 永不进 Ctrl+F 索引

import {
  buildTranscriptRows,
  buildTurnModels,
  EMPTY_FOLDS,
  estimateTranscriptRowSize,
  historyEntryIdForRow,
  transcriptRowMeasurementVersion,
  type TranscriptRowWithLayout,
  type UserItem,
} from "../lib/transcriptRows";
import {
  computeDateSeparators,
  dateSeparatorLabel,
  dateSeparatorRowKey,
  turnDateAnchorMs,
} from "../lib/transcriptDateSeparators";
import { extractRowFindText } from "../lib/transcriptFind";
import { transcriptSelectableRows } from "../lib/transcriptSelectionText";
import { formatCalendarDate } from "../lib/messageTimestamp";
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

// Deterministic anchors pinned on fixed local dates — no clock dependence.
// Local noon on 2026-12-10/13/16 (the last being "today" only for label tests
// that pass an explicit now; grouping itself never reads the clock).
const DAY_A = new Date(2026, 11, 10, 12, 0, 0).getTime();
const DAY_B = new Date(2026, 11, 13, 12, 0, 0).getTime();
const DAY_C = new Date(2026, 11, 16, 12, 0, 0).getTime();
const KEY_A = "2026-12-10";
const KEY_B = "2026-12-13";
const KEY_C = "2026-12-16";

let seq = 0;
function turn(text: string, createdAt?: number, answer = `answer ${text}`): Item[] {
  const user: UserItem = { kind: "user", id: `u${seq}`, text, ...(createdAt !== undefined ? { createdAt } : {}) };
  seq += 1;
  return [user, { kind: "assistant", id: `a${seq}`, text: answer, reasoning: "", streaming: false, ...(createdAt !== undefined ? { createdAt } : {}) }];
}

const rowOptions = { folds: EMPTY_FOLDS, hasOlderHistory: false, turnForUser: () => undefined } as const;

console.log("\ntl2272 date separators — row model contract");

{
  const items = [
    ...turn("day A", DAY_A),
    ...turn("day A again", DAY_A),
    ...turn("day B", DAY_B),
    ...turn("day C", DAY_C),
    ...turn("day C again", DAY_C),
  ];
  const models = buildTurnModels(items);
  const separators = computeDateSeparators(models);
  eq(separators.filter(Boolean).length, 3, "A1: three day groups produce exactly three separators (= 跨日数)");
  // Five turns across three days: separators only on each day's first turn.
  eq(separators.map((s) => s?.dayKey ?? "-").join(","), `${KEY_A},-,${KEY_B},${KEY_C},-`, "A1: separators land on each day's FIRST turn only");
  const dayB = separators.find((s) => s?.dayKey === KEY_B);
  eq(dayB?.atMs, DAY_B, "A1: anchor timestamp is the day-opening turn's createdAt");
}

{
  const items = [
    ...turn("t1", DAY_C),
    ...turn("t2", DAY_C),
    ...turn("t3", DAY_C),
    ...turn("t4", DAY_C),
    ...turn("t5", DAY_C),
  ];
  const separators = computeDateSeparators(buildTurnModels(items));
  eq(separators.filter(Boolean).length, 1, "A2: five same-day turns produce exactly one separator");
  eq(separators[0]?.dayKey, KEY_C, "A2: the separator sits on the day's first turn");
}

{
  // Untimed turns join the running day segment: they never open a separator
  // and never shift the boundary for later turns.
  const items = [
    ...turn("timed A", DAY_A),
    ...turn("untimed mid"),
    ...turn("timed A late", DAY_A),
    ...turn("timed B", DAY_B),
    ...turn("untimed tail"),
  ];
  const separators = computeDateSeparators(buildTurnModels(items));
  eq(separators.map((s) => s?.dayKey ?? "-").join(","), `${KEY_A},-,-,${KEY_B},-`, "untimed turns inherit the running day segment");
  const untimed = buildTurnModels([...turn("no clock at all")]);
  eq(computeDateSeparators(untimed).filter(Boolean).length, 0, "a fully untimed transcript renders no separator");
  eq(turnDateAnchorMs(untimed[0]), undefined, "untimed turn anchor is undefined");
}

{
  // Turn without a user message (prelude-ish assistant/notice stretch) anchors
  // on its first timed item.
  const prelude: Item[] = [
    { kind: "notice", id: "n0", level: "info", text: "welcome", createdAt: DAY_A },
    { kind: "assistant", id: "a0", text: "hi", reasoning: "", streaming: false, createdAt: DAY_A },
    ...turn("day B", DAY_B),
  ];
  const separators = computeDateSeparators(buildTurnModels(prelude));
  eq(separators.map((s) => s?.dayKey ?? "-").join(","), `${KEY_A},${KEY_B}`, "userless turn anchors on its first timed item");
}

{
  // Integration: the strip is the FIRST row of the day-opening block, keyed by
  // day, and the block carries it through buildTranscriptRowBlocks.
  const items = [
    ...turn("day A", DAY_A),
    ...turn("day A again", DAY_A),
    ...turn("day B", DAY_B),
  ];
  const blocks = buildTranscriptRows(buildTurnModels(items), rowOptions);
  const separatorRows = blocks.filter((row): row is TranscriptRowWithLayout & { kind: "date-separator" } => row.kind === "date-separator");
  eq(separatorRows.length, 2, "row model carries one strip per day group");
  eq(separatorRows.map((row) => row.key).join(","), `${dateSeparatorRowKey(KEY_A)},${dateSeparatorRowKey(KEY_B)}`, "strip keys are day-unique (d:<dayKey>)");
  // Position: the strip must precede its block's user row (first row of the
  // day-opening turn).
  const firstUserIndex = blocks.findIndex((row) => row.kind === "user" && row.item.id === items[0].id);
  const stripIndex = blocks.findIndex((row) => row.kind === "date-separator");
  eq(stripIndex, firstUserIndex - 1, "strip renders directly above the day-opening user row");
  eq(separatorRows[0]?.dayKey, KEY_A, "strip dayKey matches the anchor's local calendar day");
}

{
  // A4 half: rebuild determinism — the same items rebuild byte-identical strip
  // rows (virtual window keys stay stable across streaming rebuilds).
  const items = [...turn("day A", DAY_A), ...turn("day B", DAY_B)];
  const first = buildTranscriptRows(buildTurnModels(items), rowOptions).filter((row) => row.kind === "date-separator");
  const second = buildTranscriptRows(buildTurnModels(items), rowOptions).filter((row) => row.kind === "date-separator");
  eq(JSON.stringify(first), JSON.stringify(second), "A4: rebuilds reproduce identical separator rows");
}

{
  // Older history prepend of the SAME earlier day: the strip moves to the new
  // first turn of that day and the total count is unchanged.
  const current = [...turn("day B", DAY_B)];
  const before = buildTranscriptRows(buildTurnModels(current), rowOptions).filter((row) => row.kind === "date-separator");
  const withOlder = [...turn("day A", DAY_A), ...turn("day A older", DAY_A), ...current];
  const after = buildTranscriptRows(buildTurnModels(withOlder), rowOptions).filter((row) => row.kind === "date-separator");
  eq(after.length, before.length + 1, "prepending an OLDER day adds exactly one strip");
  eq(after.map((row) => (row as { dayKey: string }).dayKey).join(","), `${KEY_A},${KEY_B}`, "same-day prepend keeps one strip per day (no duplicate)");
}

{
  // A6 tl2256 boundary: the derived row never enters the durable-id surface.
  const rows = buildTranscriptRows(buildTurnModels([...turn("day A", DAY_A)]), rowOptions);
  const strip = rows.find((row): row is TranscriptRowWithLayout & { kind: "date-separator" } => row.kind === "date-separator");
  ok(strip, "strip row exists for boundary checks");
  if (strip) {
    eq("item" in strip, false, "A6: strip carries no item (no messageId to adjudicate)");
    eq(historyEntryIdForRow(strip), undefined, "A6: no history-entry id (no lazy-content resolution)");
    eq(extractRowFindText(strip), "", "R2: strip contributes no find text (never a Ctrl+F hit)");
    const selectable = transcriptSelectableRows(rows);
    eq(selectable.some((row) => row.rowKey === strip.key), false, "A6: strip is not selectable");
  }
}

{
  // Measurement contract: version keyed on day identity, estimate is a sane
  // one-line height.
  const a = { kind: "date-separator", key: dateSeparatorRowKey(KEY_A), dayKey: KEY_A, atMs: DAY_A, layoutVariant: "static" } as const;
  const a2 = { ...a };
  const b = { kind: "date-separator", key: dateSeparatorRowKey(KEY_B), dayKey: KEY_B, atMs: DAY_B, layoutVariant: "static" } as const;
  eq(transcriptRowMeasurementVersion(a), transcriptRowMeasurementVersion(a2), "equal strips share a measurement version");
  ok(transcriptRowMeasurementVersion(a) !== transcriptRowMeasurementVersion(b), "different days never inherit a stale height");
  const size = estimateTranscriptRowSize(a);
  ok(size >= 24 && size <= 64, `strip estimate stays one-line (${size}px)`);
}

{
  // A3: the label is tl1924 formatDayLabel — three deterministic forms with an
  // explicit translator + now (no clock/locale dependence here; the DOM test
  // pins the real i18n copy).
  const t = (key: string) => (key === "history.today" ? "TODAY" : key === "history.yesterday" ? "YESTERDAY" : key);
  const now = new Date(2026, 11, 16, 9, 0, 0);
  const DAY_YESTERDAY = new Date(2026, 11, 15, 12, 0, 0).getTime();
  eq(dateSeparatorLabel(DAY_C, t, now), "TODAY", "A3: same local day renders the today bucket");
  eq(dateSeparatorLabel(DAY_YESTERDAY, t, now), "YESTERDAY", "A3: one calendar day back renders the yesterday bucket");
  eq(dateSeparatorLabel(DAY_A, t, now), KEY_A, "A3: older days render the absolute YYYY-MM-DD form (= dayKey)");
  // Half an hour after midnight, the previous calendar day is still「昨天」by
  // the calendar bucket — a naive rolling-24h delta would call it today.
  eq(dateSeparatorLabel(DAY_A, t, new Date(2026, 11, 11, 0, 30)), "YESTERDAY", "A3: bucketing follows calendar days, not rolling 24h");
  eq(formatCalendarDate(DAY_A), KEY_A, "day key and label share one calendar convention");
}

console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
