#!/usr/bin/env node
// metrics-trend.mjs —— tl1980 观测基建二期模块 1：metrics 趋势查询入口。
//
//   node scripts/metrics-trend.mjs --file <trend.jsonl 或目录> [--days N] [--compare <dateA>,<dateB>]
//
// 输入 = desktop 侧进程级累计计数行（applog.TrendRow，cumulative-since-boot，
// 见 docs/OBSERVABILITY_LOG_SCHEMA.md §8）。输出统一 JSON（stdout）：
//   - boots:   按 boot 分段的每 boot 终值（终行累计）
//   - days:    按天汇总的增量（每行增量 = 本行累计 − 本 boot 上一行累计，
//              归入本行日期桶；跨天 boot 的隔夜增量归后一天）
//   - compare: --compare 指定的两天逐指标对比（dateA, dateB, delta）
//   - spikes:  突增标记——指标当日增量 ≥ max(3 × 前 ≤7 天中位数, 下限 3)
//             （任务书「skip 计数突增」告警的最小确定性实现）
// 无匹配行时退出码 6（显式空，不静默假装成功）。

import { readFileSync, readdirSync, statSync } from "node:fs";
import { join } from "node:path";
import { pathToFileURL } from "node:url";

// TREND_METRICS 是参与日汇总/对比/突增检测的计数器清单（TrendRow 字段名）。
export const TREND_METRICS = [
  "turns", "wire", "bridge", "sub", "commit", "flush",
  "fenceDrops", "replaySkips",
  "gapLt50", "gapLt200", "gapLt1000", "gapGe1000",
  "lockWaits", "hydrateCount",
];

export function fail(code, message) {
  process.stderr.write(`metrics-trend: ERROR: ${message}\n`);
  process.exit(code);
}

export function parseArgs(argv) {
  const args = { file: [], days: 0, compare: "" };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === "--file") {
      const v = argv[++i];
      if (v) args.file.push(v);
    } else if (a === "--days") args.days = Number(argv[++i] ?? 0);
    else if (a === "--compare") args.compare = argv[++i] ?? "";
    else fail(2, `未知参数 ${a}（支持 --file/--days/--compare）`);
  }
  if (args.file.length === 0) fail(2, "缺少数据源：--file <trend.jsonl 或目录>");
  return args;
}

export function expandInputs(inputs) {
  const files = [];
  for (const input of inputs) {
    const st = statSync(input, { throwIfNoEntry: false });
    if (st?.isDirectory()) {
      const names = readdirSync(input).filter((n) => /^trend\.jsonl(\.\d+)?$/.test(n)).sort();
      if (names.length === 0) fail(2, `目录 ${input} 里没有 trend.jsonl* 文件`);
      for (const n of names) files.push(join(input, n));
    } else if (st?.isFile()) {
      files.push(input);
    } else {
      fail(2, `路径不存在：${input}`);
    }
  }
  return files;
}

// loadRows 读全部文件并解析行；损坏行显式报错（不静默跳过）。
export function loadRows(files) {
  const rows = [];
  for (const file of files) {
    const text = readFileSync(file, "utf8");
    const lines = text.split(/\r?\n/).filter((l) => l.trim() !== "");
    for (const line of lines) {
      let row;
      try {
        row = JSON.parse(line);
      } catch (err) {
        fail(3, `趋势行解析失败 ${file}：${String(err?.message ?? err)}`);
      }
      if (typeof row.boot !== "number" || typeof row.ts !== "number") {
        fail(3, `趋势行缺 boot/ts 键 ${file}：${line.slice(0, 80)}`);
      }
      rows.push(row);
    }
  }
  rows.sort((a, b) => a.boot - b.boot || a.ts - b.ts);
  return rows;
}

// localDate 把行 ts 归入本地日期桶（YYYY-MM-DD）。
export function localDate(ts) {
  const d = new Date(ts);
  const pad = (n) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

// dayBuckets 把累计行折算成按天增量：每行增量 = 本行累计 − 同 boot 上一行
// 累计（boot 首行减 0），归入本行日期。计数只在活动时前进，隔夜静默窗口
// 的增量为 0，归后一天无害。
export function dayBuckets(rows) {
  const days = new Map();
  let prevBoot = null;
  let prev = null;
  for (const row of rows) {
    if (prevBoot !== row.boot) {
      prevBoot = row.boot;
      prev = null;
    }
    const date = localDate(row.ts);
    const bucket = days.get(date) ?? newDayBucket(date);
    for (const m of TREND_METRICS) {
      const cur = row[m] ?? 0;
      const delta = cur - (prev ? (prev[m] ?? 0) : 0);
      if (delta > 0) bucket[m] += delta;
    }
    days.set(date, bucket);
    prev = row;
  }
  return [...days.values()].sort((a, b) => (a.date < b.date ? -1 : 1));
}

function newDayBucket(date) {
  const bucket = { date };
  for (const m of TREND_METRICS) bucket[m] = 0;
  return bucket;
}

// bootSegments 按 boot 分段：每段终行即该 boot 的终值累计。
export function bootSegments(rows) {
  const byBoot = new Map();
  for (const row of rows) {
    const seg = byBoot.get(row.boot) ?? { boot: row.boot, ver: row.ver ?? "", firstTs: row.ts, lastTs: row.ts, totals: {} };
    seg.lastTs = Math.max(seg.lastTs, row.ts);
    if (row.ts < seg.firstTs) seg.firstTs = row.ts;
    for (const m of TREND_METRICS) seg.totals[m] = row[m] ?? 0;
    seg.ver = row.ver || seg.ver;
    byBoot.set(row.boot, seg);
  }
  return [...byBoot.values()].sort((a, b) => a.boot - b.boot);
}

// median 取中位数（偶数个取下中位——确定性优先）。
export function median(values) {
  if (values.length === 0) return 0;
  const sorted = [...values].sort((a, b) => a - b);
  return sorted[Math.floor((sorted.length - 1) / 2)];
}

const SPIKE_FLOOR = 3;
const SPIKE_RATIO = 3;
const SPIKE_WINDOW = 7;

// detectSpikes 突增检测：当日增量 ≥ max(SPIKE_RATIO × 前 ≤7 天中位数,
// SPIKE_FLOOR) 记一次。历史不足 2 天不判（无基线）。
export function detectSpikes(days) {
  const spikes = [];
  for (let i = 1; i < days.length; i++) {
    const day = days[i];
    const prev = days.slice(Math.max(0, i - SPIKE_WINDOW), i);
    if (prev.length === 0) continue;
    for (const m of TREND_METRICS) {
      const value = day[m];
      if (value <= 0) continue;
      const med = median(prev.map((d) => d[m]));
      if (value >= SPIKE_FLOOR && value >= SPIKE_RATIO * med && !(med === 0 && value < SPIKE_FLOOR)) {
        spikes.push({ date: day.date, metric: m, value, medianPrev: med, ratio: med > 0 ? Number((value / med).toFixed(2)) : null });
      }
    }
  }
  return spikes;
}

// compareDays 输出两天逐指标对比（dateA→dateB 增量）。
export function compareDays(days, dateA, dateB) {
  const find = (d) => days.find((x) => x.date === d) ?? null;
  const a = find(dateA);
  const b = find(dateB);
  if (!a || !b) return { dateA, dateB, found: Boolean(a && b), metrics: {} };
  const metrics = {};
  for (const m of TREND_METRICS) metrics[m] = { a: a[m], b: b[m], delta: b[m] - a[m] };
  return { dateA, dateB, found: true, metrics };
}

export function buildReport(rows, opts = {}) {
  const allDays = dayBuckets(rows);
  let days = allDays;
  if (opts.days && opts.days > 0) days = allDays.slice(-opts.days);
  const report = {
    boots: bootSegments(rows),
    days,
    spikes: detectSpikes(allDays),
  };
  if (opts.compare) {
    const [dateA, dateB] = opts.compare.split(",").map((s) => s.trim());
    if (dateA && dateB) report.compare = compareDays(allDays, dateA, dateB);
  }
  return report;
}

function main() {
  const args = parseArgs(process.argv.slice(2));
  const rows = loadRows(expandInputs(args.file));
  if (rows.length === 0) {
    fail(6, "没有趋势行（趋势文件未落盘或已滚动淘汰）");
  }
  process.stdout.write(JSON.stringify(buildReport(rows, args), null, 2) + "\n");
}

const isMain = Boolean(process.argv[1]) && import.meta.url === pathToFileURL(process.argv[1]).href;
if (isMain || process.env.METRICS_TREND_FORCE_MAIN === "1") {
  main();
}
