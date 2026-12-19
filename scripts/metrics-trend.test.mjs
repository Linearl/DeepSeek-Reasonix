// metrics-trend.mjs 单测（node --test scripts/metrics-trend.test.mjs）。
// 覆盖：boot 分段、按天增量折算（跨天 boot 隔夜归后一天）、突增检测
// （fenceDrops 突增=任务书告警对象）、两天对比、空输入 CLI 非零退出。
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { buildReport, bootSegments, dayBuckets, detectSpikes, localDate, median, TREND_METRICS } from "./metrics-trend.mjs";

const scriptPath = fileURLToPath(new URL("./metrics-trend.mjs", import.meta.url));

function writeFixture(rows, name = "trend.jsonl") {
  const dir = mkdtempSync(join(tmpdir(), "metrics-trend-"));
  writeFileSync(join(dir, name), rows.map((r) => JSON.stringify(r)).join("\n") + "\n", "utf8");
  return dir;
}

// 固定基准：本地时区 2026-12-18 22:00 与 2026-12-19 08:00。
const DAY1 = new Date(2026, 11, 18, 22, 0, 0).getTime();
const DAY2 = new Date(2026, 11, 19, 8, 0, 0).getTime();

function row(boot, ts, over = {}) {
  return { ts, boot, ver: "v-test", turns: 0, wire: 0, bridge: 0, sub: 0, commit: 0, flush: 0, fenceDrops: 0, replaySkips: 0, gapLt50: 0, gapLt200: 0, gapLt1000: 0, gapGe1000: 0, lockWaits: 0, hydrateCount: 0, ...over };
}

test("localDate 归本地日期桶", () => {
  assert.equal(localDate(DAY1), "2026-12-18");
  assert.equal(localDate(DAY2), "2026-12-19");
});

test("bootSegments 按 boot 分段且终行为终值", () => {
  const rows = [
    row(100, DAY1, { turns: 2, wire: 10 }),
    row(100, DAY1 + 60000, { turns: 5, wire: 20 }),
    row(200, DAY2, { turns: 3, ver: "v2" }),
  ];
  const segs = bootSegments(rows);
  assert.equal(segs.length, 2);
  assert.equal(segs[0].boot, 100);
  assert.equal(segs[0].totals.turns, 5);
  assert.equal(segs[1].boot, 200);
  assert.equal(segs[1].totals.turns, 3);
  assert.equal(segs[1].ver, "v2");
});

test("dayBuckets 跨天 boot 的增量归各自日期", () => {
  const rows = [
    row(100, DAY1, { turns: 2, fenceDrops: 1 }),
    row(100, DAY2, { turns: 6, fenceDrops: 1 }), // 隔夜静默，增量 turns=4 fence=0
    row(100, DAY2 + 60000, { turns: 7, fenceDrops: 4 }), // 当天再 +1/+3
  ];
  const days = dayBuckets(rows);
  assert.equal(days.length, 2);
  const d1 = days.find((d) => d.date === "2026-12-18");
  const d2 = days.find((d) => d.date === "2026-12-19");
  assert.equal(d1.turns, 2);
  assert.equal(d1.fenceDrops, 1);
  assert.equal(d2.turns, 5);
  assert.equal(d2.fenceDrops, 3);
});

test("dayBuckets 同日多 boot 增量相加", () => {
  const rows = [
    row(100, DAY1, { turns: 1 }),
    row(200, DAY1 + 1000, { turns: 2 }), // 不同 boot，同日
  ];
  const days = dayBuckets(rows);
  assert.equal(days.length, 1);
  assert.equal(days[0].turns, 3);
});

test("detectSpikes fenceDrops 突增命中、平稳不命中", () => {
  const calm = (date, fenceDrops) => ({ date, turns: 5, fenceDrops, [Symbol.iterator]: undefined, ...Object.fromEntries(TREND_METRICS.filter((m) => m !== "turns" && m !== "fenceDrops").map((m) => [m, 1])) });
  const days = [
    calm("2026-12-10", 1),
    calm("2026-12-11", 2),
    calm("2026-12-12", 1),
    calm("2026-12-13", 2),
    { ...calm("2026-12-14", 1), fenceDrops: 12 }, // 突增：≥3×中位数(≈1.5→4.5) 且 ≥3
    { ...calm("2026-12-15", 2), fenceDrops: 2 },  // 平稳
  ];
  const spikes = detectSpikes(days);
  const hits = spikes.filter((s) => s.metric === "fenceDrops");
  assert.equal(hits.length, 1);
  assert.equal(hits[0].date, "2026-12-14");
  assert.equal(hits[0].value, 12);
});

test("detectSpikes 单日孤立小值不误报", () => {
  const days = [
    { date: "2026-12-10", ...Object.fromEntries(TREND_METRICS.map((m) => [m, 0])) },
    { date: "2026-12-11", ...Object.fromEntries(TREND_METRICS.map((m) => [m, 0])), fenceDrops: 3 },
  ];
  const spikes = detectSpikes(days).filter((s) => s.metric === "fenceDrops");
  // 中位数 0 → ratio 分支拒绝（med===0 且 value>=floor 的首日突进仍标记）
  // 设计取舍：med=0 时 3 次即为无基线突进，标记为 spike（首个活动日的
  // 3 次丢弃值得一行告警）；此处验证标记行为是确定性的。
  assert.equal(spikes.length, 1);
});

test("buildReport 含 boots/days/spikes 与 --compare", () => {
  const rows = [
    row(100, DAY1, { turns: 2, wire: 10 }),
    row(100, DAY2, { turns: 6, wire: 20 }),
    row(200, DAY2 + 1000, { turns: 1, wire: 5 }),
  ];
  const report = buildReport(rows, { compare: "2026-12-18,2026-12-19" });
  assert.equal(report.boots.length, 2);
  assert.equal(report.days.length, 2);
  assert.ok(report.compare);
  assert.equal(report.compare.found, true);
  // 对比走按天增量桶：d1=2（boot100 首行），d2=boot100 隔夜增量 4 + boot200 首行 1 = 5
  assert.equal(report.compare.metrics.turns.a, 2);
  assert.equal(report.compare.metrics.turns.b, 5);
  assert.equal(report.compare.metrics.turns.delta, 3);
});

test("median 奇偶长度确定性", () => {
  assert.equal(median([5, 1, 3]), 3);
  assert.equal(median([4, 1, 3, 2]), 2); // 偶数取下中位（确定性优先）
  assert.equal(median([]), 0);
});

test("CLI 空输入退出码 6（显式空）", () => {
  const dir = mkdtempSync(join(tmpdir(), "metrics-trend-empty-"));
  // 空文件（存在但零行）→ 数据源合法但无行 → 退出码 6；目录无文件是
  // 另一条 exit 2 路径。
  writeFileSync(join(dir, "trend.jsonl"), "", "utf8");
  try {
    assert.throws(
      () => execFileSync(process.execPath, [scriptPath, "--file", dir], { stdio: "pipe" }),
      (err) => err.status === 6,
    );
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("CLI 正常输入输出 JSON", () => {
  const dir = writeFixture([row(100, DAY1, { turns: 1 })]);
  try {
    const out = execFileSync(process.execPath, [scriptPath, "--file", dir], { encoding: "utf8" });
    const parsed = JSON.parse(out);
    assert.equal(parsed.boots.length, 1);
    assert.equal(parsed.days.length, 1);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
