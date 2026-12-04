#!/usr/bin/env node
// turn-trace.mjs —— tl1979 观测基建一期：desktop.log 的 turn-trace span 行
// → Chrome Trace Event JSON（chrome://tracing / ui.perfetto.dev 直接打开看
// 瀑布图）。任务书验收 2/5 的执行体。
//
// 用法：
//   node scripts/turn-trace.mjs --turn <turn_id> --log <desktop.log> [更多 log 文件...] [--out <file.json>]
//   --log 也可传目录：读其中的 desktop.log 与 desktop.log.N（滚动件）。
//
// 输入行（两种形态，schema 见 docs/OBSERVABILITY_LOG_SCHEMA.md）：
//   Go 侧：    time=<RFC3339> level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=<id> span=<stage> phase=begin|end dur_ms=<n> deltas=<n>
//   前端侧：   time=<RFC3339> level=INFO msg="desktop: frontend span" feature=turn-trace detail="phase=begin trace_id=<id> span=<stage> ts=<unix-ms> dur_ms=<n> deltas=<n>"
//
// 破坏即红（验收 5）：feature=turn-trace 的行缺 trace_id / 字段损坏 /
// begin 无配对 end / 指定 turn 无任何 span —— 一律显式报错、非零退出、
// 不输出错误图。唯一例外（tl1979r2 防御层）：同 trace_id+span 的 end 且
// dur_ms/deltas 与上一条已配对 end 逐值相同 → 按重复落行 WARN 跳过；
// 数值不同仍红。时间轴：Go stage 用 slog 行时间，前端 stage 用行内 ts=
// （前端钟；binding 异步不能借用 Go 落盘钟）。ts 单位毫秒 ×1000 → 微秒。

import { readFileSync, readdirSync, statSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { pathToFileURL } from "node:url";

const STAGES = ["wire-arrive", "bridge-enqueue", "subscription-deliver", "reducer-commit", "render-flush"];

function fail(code, message) {
  process.stderr.write(`turn-trace: ERROR: ${message}\n`);
  process.exit(code);
}

function parseArgs(argv) {
  const args = { logs: [], turn: "", out: "" };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === "--turn") args.turn = argv[++i] ?? "";
    else if (a === "--log") {
      const v = argv[++i];
      if (v) args.logs.push(v);
    } else if (a === "--out") args.out = argv[++i] ?? "";
    else fail(2, `未知参数 ${a}（支持 --turn/--log/--out）`);
  }
  if (!args.turn) fail(2, "缺少 --turn <turn_id>");
  if (args.logs.length === 0) fail(2, "缺少 --log <desktop.log 路径或目录>");
  return args;
}

// expandLogInputs 把目录展开为 desktop.log + desktop.log.N（N 升序）。
function expandLogInputs(inputs) {
  const files = [];
  for (const input of inputs) {
    const st = statSync(input, { throwIfNoEntry: false });
    if (st?.isDirectory()) {
      const names = readdirSync(input).filter((n) => /^desktop\.log(\.\d+)?$/.test(n));
      names.sort((a, b) => {
        const na = a === "desktop.log" ? -1 : Number(a.slice("desktop.log.".length));
        const nb = b === "desktop.log" ? -1 : Number(b.slice("desktop.log.".length));
        return na - nb;
      });
      if (names.length === 0) fail(2, `目录 ${input} 里没有 desktop.log*`);
      for (const n of names) files.push(join(input, n));
    } else if (st?.isFile()) {
      files.push(input);
    } else {
      fail(2, `日志路径不存在：${input}`);
    }
  }
  return files;
}

// tokenizeSlogLine 把 slog TextHandler 行拆成 {key: value}；值支持带引号
// （含 \" 转义）与裸 token。
export function tokenizeSlogLine(line) {
  const out = {};
  let i = 0;
  const n = line.length;
  while (i < n) {
    while (i < n && /\s/.test(line[i])) i++;
    if (i >= n) break;
    let key = "";
    while (i < n && line[i] !== "=" && !/\s/.test(line[i])) key += line[i++];
    if (line[i] !== "=") {
      // 无 = 的散串（不该出现在 slog 行）：记录为裸片段供损坏检测。
      out[""] = (out[""] ?? "") + " " + key;
      continue;
    }
    i++; // skip '='
    if (line[i] === '"') {
      i++;
      let value = "";
      while (i < n && line[i] !== '"') {
        if (line[i] === "\\" && i + 1 < n) {
          value += line[i + 1];
          i += 2;
        } else value += line[i++];
      }
      i++; // closing quote
      out[key] = value;
    } else {
      let value = "";
      while (i < n && !/\s/.test(line[i])) value += line[i++];
      out[key] = value;
    }
  }
  return out;
}

// extractSpanLine 从一条已 token 化的 slog 行取 span 记录；返回
// {trace_id, span, phase, dur_ms, deltas, tsMs, source} 或 null（非 span 行）
// 或 {corrupt: reason}（turn-trace 行但字段损坏——验收 5 必须显式红）。
export function extractSpanLine(tokens, source) {
  const feature = tokens.feature;
  const msg = tokens.msg ?? "";
  const isGoSpan = feature === "turn-trace" && msg === "desktop: turn trace span";
  const isFrontendSpan = feature === "turn-trace" && msg === "desktop: frontend span";
  if (!isGoSpan && !isFrontendSpan) return null;
  let span = tokens.span;
  let phase = tokens.phase;
  let durMs = tokens.dur_ms;
  let deltas = tokens.deltas;
  let traceId = tokens.trace_id;
  let tsMs = null;
  if (isFrontendSpan) {
    // 前端形态：字段（含 trace_id）在 detail 的 k=v 串里。
    const inner = tokenizeSlogLine(tokens.detail ?? "");
    span = inner.span;
    phase = inner.phase;
    durMs = inner.dur_ms;
    deltas = inner.deltas;
    traceId = inner.trace_id ?? traceId;
    tsMs = inner.ts;
  }
  if (!traceId) return { corrupt: `trace_id 缺失（${source}）` };
  if (!STAGES.includes(span)) return { corrupt: `span 名不在枚举内：${span}（${source}）` };
  if (phase !== "begin" && phase !== "end") return { corrupt: `phase 非法：${phase}（${source}）` };
  const dur = Number(durMs);
  const deltasN = Number(deltas);
  if (!Number.isFinite(dur) || dur < 0) return { corrupt: `dur_ms 损坏：${durMs}（${source}）` };
  if (!Number.isFinite(deltasN) || deltasN < 0) return { corrupt: `deltas 损坏：${deltas}（${source}）` };
  let lineTsMs = Date.parse(tokens.time ?? "");
  if (Number.isNaN(lineTsMs)) lineTsMs = null;
  let beginMs;
  if (isFrontendSpan) {
    beginMs = Number(tsMs);
    if (!Number.isFinite(beginMs) || beginMs <= 0) return { corrupt: `前端行 ts 损坏：${tsMs}（${source}）` };
  } else {
    if (lineTsMs === null) return { corrupt: `Go 行 time 不可解析：${tokens.time}（${source}）` };
    beginMs = lineTsMs;
  }
  return { trace_id: traceId, span, phase, durMs: dur, deltas: deltasN, tsMs: beginMs, source };
}

// collectSpans 读全部日志行，产出目标 turn 的 span 记录列表；任何损坏行
// / 缺 trace_id / 无配对 都抛错（验收 5）。
export function collectSpans(files, turnId) {
  const records = [];
  for (const file of files) {
    const text = readFileSync(file, "utf8");
    const lines = text.split(/\r?\n/);
    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      if (!line.includes("feature=turn-trace")) continue;
      const source = `${file}:${i + 1}`;
      const tokens = tokenizeSlogLine(line);
      const rec = extractSpanLine(tokens, source);
      if (rec === null) {
        // feature=turn-trace 但 msg 不认识的行——schema 漂移，显式红。
        throw new Error(`无法识别的 turn-trace 行（msg=${tokens.msg ?? "?"}）：${source}`);
      }
      if (rec.corrupt) throw new Error(rec.corrupt);
      if (rec.trace_id === turnId) records.push(rec);
    }
  }
  return records;
}

// pairSpans 把 begin/end 配成 duration 区间；先后进先出配对（重放产生的
// 第二组 begin/end 也各自成对）。缺 end 的 begin 显式报错。
//
// tl1979r2 防御层：无配对 begin 的 end 若与本键上一条已配对 end 的
// dur_ms/deltas 逐值相同，按「同一 span end 重复落行」跳过（stderr WARN，
// 非 fatal——真实事故 turn_0fc6…：打点侧已修，但滚动日志里的历史双行仍需
// 能导出）；数值不同则仍是真孤儿，照旧显式红。
export function pairSpans(records) {
  const open = new Map(); // `${trace_id}|${span}` -> [beginRec, ...]
  const lastEnd = new Map(); // `${trace_id}|${span}` -> 最后一条已配对 end 记录
  const spans = [];
  let skippedDuplicateEnds = 0;
  for (const rec of records) {
    const key = `${rec.trace_id}|${rec.span}`;
    if (rec.phase === "begin") {
      if (!open.has(key)) open.set(key, []);
      open.get(key).push(rec);
    } else {
      const queue = open.get(key);
      const begin = queue?.shift();
      if (!begin) {
        const prev = lastEnd.get(key);
        if (prev && prev.durMs === rec.durMs && prev.deltas === rec.deltas) {
          skippedDuplicateEnds++;
          process.stderr.write(
            `turn-trace: WARN: 重复 end 行按重复跳过：span=${rec.span} trace_id=${rec.trace_id} dur_ms=${rec.durMs} deltas=${rec.deltas}（${rec.source}）\n`,
          );
          continue;
        }
        throw new Error(`span ${rec.span} 的 end 行没有配对 begin（trace_id=${rec.trace_id}，${rec.source}）`);
      }
      lastEnd.set(key, rec);
      spans.push({ span: rec.span, begin, end: rec });
    }
  }
  for (const [key, queue] of open) {
    if (queue.length > 0) {
      const b = queue[0];
      throw new Error(`span ${b.span} 的 begin 没有配对 end（trace_id=${b.trace_id}，${b.source}）——回合未收口？`);
    }
  }
  if (skippedDuplicateEnds > 0) {
    process.stderr.write(`turn-trace: WARN: 共跳过 ${skippedDuplicateEnds} 条重复 end 行\n`);
  }
  return spans;
}

// toChromeTrace 输出 Chrome Trace Event 格式（ph=X duration events）。
// tid 用 stage 序号固定槽位，瀑布图各 stage 恒定行位。
export function toChromeTrace(spans, turnId) {
  const events = spans.map(({ span, begin, end }) => {
    const dur = end.tsMs - begin.tsMs;
    return {
      name: span,
      cat: "turn",
      ph: "X",
      ts: begin.tsMs * 1000,
      dur: Math.max(0, dur) * 1000,
      pid: 1,
      tid: STAGES.indexOf(span),
      args: {
        trace_id: begin.trace_id,
        deltas_end: end.deltas,
        dur_ms_reported_end: end.durMs,
        begin_source: begin.source,
        end_source: end.source,
      },
    };
  });
  events.sort((a, b) => a.ts - b.ts || a.tid - b.tid);
  return { traceEvents: events, displayTimeUnit: "ms", otherData: { trace_id: turnId, span_count: events.length } };
}

function main() {
  const args = parseArgs(process.argv.slice(2));
  const files = expandLogInputs(args.logs);
  let records;
  try {
    records = collectSpans(files, args.turn);
  } catch (err) {
    fail(5, String(err?.message ?? err));
  }
  if (records.length === 0) {
    fail(6, `日志中没有任何 trace_id=${args.turn} 的 turn-trace span 行（turn 不在这些日志里，或日志已滚出）`);
  }
  let spans;
  try {
    spans = pairSpans(records);
  } catch (err) {
    fail(7, String(err?.message ?? err));
  }
  const trace = toChromeTrace(spans, args.turn);
  const body = JSON.stringify(trace, null, 2);
  if (args.out) {
    writeFileSync(args.out, body + "\n", "utf8");
    process.stdout.write(`turn-trace: wrote ${spans.length} spans → ${args.out}\n`);
  } else {
    process.stdout.write(body + "\n");
  }
}

// 只在直接执行时跑 main（测试走 import）。
const isMain = Boolean(process.argv[1]) && import.meta.url === pathToFileURL(process.argv[1]).href;
if (isMain || process.env.TURN_TRACE_FORCE_MAIN === "1") {
  main();
}
