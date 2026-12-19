#!/usr/bin/env node
// turn-trace.mjs —— tl1979 观测基建一期：desktop.log 的 turn-trace span 行
// → Chrome Trace Event JSON（chrome://tracing / ui.perfetto.dev 直接打开看
// 瀑布图）。任务书验收 2/5 的执行体。tl1980 二期扩为跨进程合并：多来源
// （desktop.log + serve.log）按 trace_id 归并同一瀑布，serve-send/serve-recv
// 传输 span 与 trace_link 关联边一并呈现。
//
// 用法：
//   node scripts/turn-trace.mjs --turn <turn_id|req_id> --log <desktop.log> [--serve-log <serve.log 目录>] [--out <file.json>]
//   --log/--serve-log 也可传目录：分别展开 desktop.log* / serve.log*（滚动件）。
//   --turn 接受任意 trace 身份（turn_id 或跨进程 req_id）；关联边（links）
//   按 trace_id 或 parent 双向匹配输出。
//
// 输入行（schema 见 docs/OBSERVABILITY_LOG_SCHEMA.md）：
//   Go 侧：    time=<RFC3339> level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=<id> span=<stage|hop> phase=begin|end dur_ms=<n> deltas=<n> [status=<enum>]
//   前端侧：   time=<RFC3339> level=INFO msg="desktop: frontend span" feature=turn-trace detail="phase=begin trace_id=<id> span=<stage> ts=<unix-ms> dur_ms=<n> deltas=<n>"
//   关联行：   time=<RFC3339> level=INFO msg="desktop: turn trace link" feature=turn-trace trace_id=<child> relation=<enum> parent=<id>
//
// 破坏即红（验收 5）：feature=turn-trace 的行缺 trace_id / 字段损坏 /
// begin 无配对 end / 指定 turn 无任何 span —— 一律显式报错、非零退出、
// 不输出错误图。唯一例外（tl1979r2 防御层）：同 trace_id+span 的 end 且
// dur_ms/deltas 与上一条已配对 end 逐值相同 → 按重复落行 WARN 跳过；
// 数值不同仍红。跨进程合并（tl1980）：同一条 span 行经多来源重复出现时按
// 逐值全同去重（同源双计防）；时间轴 = 各来源行时间/行内 ts（同机同墙钟）。

import { readFileSync, readdirSync, statSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { pathToFileURL } from "node:url";

const STAGES = ["wire-arrive", "bridge-enqueue", "subscription-deliver", "reducer-commit", "render-flush"];
// tl1980 传输 span（desktop→serve HTTP 跳两端；internal/turntrace 同名单）。
const HOP_SPANS = ["serve-send", "serve-recv"];
const ALL_SPANS = [...STAGES, ...HOP_SPANS];

function fail(code, message) {
  process.stderr.write(`turn-trace: ERROR: ${message}\n`);
  process.exit(code);
}

function parseArgs(argv) {
  const args = { logs: [], serveLogs: [], turn: "", out: "" };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === "--turn") args.turn = argv[++i] ?? "";
    else if (a === "--log") {
      const v = argv[++i];
      if (v) args.logs.push(v);
    } else if (a === "--serve-log") {
      const v = argv[++i];
      if (v) args.serveLogs.push(v);
    } else if (a === "--out") args.out = argv[++i] ?? "";
    else fail(2, `未知参数 ${a}（支持 --turn/--log/--serve-log/--out）`);
  }
  if (!args.turn) fail(2, "缺少 --turn <turn_id|req_id>");
  if (args.logs.length === 0 && args.serveLogs.length === 0) {
    fail(2, "缺少 --log <desktop.log 路径或目录>（跨进程时再加 --serve-log <serve.log 目录>）");
  }
  return args;
}

// expandNamedLogs 把目录按文件名前缀展开为 <name>.log + <name>.log.N（N 升序）。
function expandNamedLogs(inputs, name) {
  const re = new RegExp(`^${name}\\.log(\\.\\d+)?$`);
  const files = [];
  for (const input of inputs) {
    const st = statSync(input, { throwIfNoEntry: false });
    if (st?.isDirectory()) {
      const names = readdirSync(input).filter((n) => re.test(n));
      names.sort((a, b) => {
        const na = a === `${name}.log` ? -1 : Number(a.slice(name.length + 5));
        const nb = b === `${name}.log` ? -1 : Number(b.slice(name.length + 5));
        return na - nb;
      });
      if (names.length === 0) fail(2, `目录 ${input} 里没有 ${name}.log*`);
      for (const n of names) files.push(join(input, n));
    } else if (st?.isFile()) {
      files.push(input);
    } else {
      fail(2, `日志路径不存在：${input}`);
    }
  }
  return files;
}

const expandLogInputs = (inputs) => expandNamedLogs(inputs, "desktop");
const expandServeLogInputs = (inputs) => expandNamedLogs(inputs, "serve");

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
// {trace_id, span, phase, dur_ms, deltas, tsMs, source, status} 或 null（非
// span 行）或 {corrupt: reason}（turn-trace 行但字段损坏——验收 5 必须显式红）。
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
  let status = tokens.status ?? "";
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
    status = inner.status ?? status;
  }
  if (!traceId) return { corrupt: `trace_id 缺失（${source}）` };
  if (!ALL_SPANS.includes(span)) return { corrupt: `span 名不在枚举内：${span}（${source}）` };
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
  return { trace_id: traceId, span, phase, durMs: dur, deltas: deltasN, tsMs: beginMs, status, source };
}

// extractLinkLine 取 tl1980 关联行（desktop: turn trace link）；非 link 行
// 返回 null。
export function extractLinkLine(tokens, source) {
  if (tokens.feature !== "turn-trace" || tokens.msg !== "desktop: turn trace link") return null;
  const traceId = tokens.trace_id;
  const relation = tokens.relation ?? "";
  const parent = tokens.parent ?? "";
  if (!traceId) return { corrupt: `link 行缺 trace_id（${source}）` };
  if (!relation) return { corrupt: `link 行缺 relation（${source}）` };
  let tsMs = Date.parse(tokens.time ?? "");
  if (Number.isNaN(tsMs)) tsMs = null;
  return { trace_id: traceId, relation, parent, tsMs, source };
}

// collectTraces 读全部日志行，产出目标 trace 身份（turn_id 或 req_id）的
// span 记录与关联边。任何损坏行/缺 trace_id/无配对都抛错（验收 5）。
// 跨进程合并语义（tl1980）：
//   - 记录按逐值全同去重（同一物理行经 desktop.log+serve.log 双源重复出现
//     的防御），数值不同的重复 begin 保留（重放双组各自成对的既有语义）；
//   - 合并后按 tsMs 排序再配对（跨来源行序不再保证时间序）。
export function collectTraces(files, traceId) {
  const records = [];
  const links = [];
  const seen = new Set();
  for (const file of files) {
    const text = readFileSync(file, "utf8");
    const lines = text.split(/\r?\n/);
    for (let i = 0; i < lines.length; i++) {
      const line = lines[i];
      if (!line.includes("feature=turn-trace")) continue;
      const source = `${file}:${i + 1}`;
      const tokens = tokenizeSlogLine(line);
      const link = extractLinkLine(tokens, source);
      if (link?.corrupt) throw new Error(link.corrupt);
      if (link) {
        if (link.trace_id === traceId || link.parent === traceId) links.push(link);
        continue;
      }
      const rec = extractSpanLine(tokens, source);
      if (rec === null) {
        // feature=turn-trace 但 msg 不认识的行——schema 漂移，显式红。
        throw new Error(`无法识别的 turn-trace 行（msg=${tokens.msg ?? "?"}）：${source}`);
      }
      if (rec.corrupt) throw new Error(rec.corrupt);
      if (rec.trace_id !== traceId) continue;
      const key = `${rec.trace_id}|${rec.span}|${rec.phase}|${rec.tsMs}|${rec.durMs}|${rec.deltas}|${rec.status ?? ""}`;
      if (seen.has(key)) {
        process.stderr.write(`turn-trace: WARN: 跨源重复行按同一条跳过：span=${rec.span} phase=${rec.phase}（${rec.source}）\n`);
        continue;
      }
      seen.add(key);
      records.push(rec);
    }
  }
  records.sort((a, b) => a.tsMs - b.tsMs || (a.phase === b.phase ? 0 : a.phase === "begin" ? -1 : 1));
  return { records, links };
}

// collectSpans 兼容一期调用面（测试/脚本既有用法）：只返回 span 记录。
export function collectSpans(files, turnId) {
  return collectTraces(files, turnId).records;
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
// tid 用固定槽位：五环节 0-4，传输 span 5+（瀑布图各 stage 恒定行位）。
// links 作为关联边进 otherData（面板/人工读关联树）。
export function toChromeTrace(spans, turnId, links = []) {
  const events = spans.map(({ span, begin, end }) => {
    const dur = end.tsMs - begin.tsMs;
    const stageIdx = STAGES.indexOf(span);
    const hopIdx = HOP_SPANS.indexOf(span);
    return {
      name: span,
      cat: stageIdx >= 0 ? "turn" : "cross-process",
      ph: "X",
      ts: begin.tsMs * 1000,
      dur: Math.max(0, dur) * 1000,
      pid: 1,
      tid: stageIdx >= 0 ? stageIdx : STAGES.length + hopIdx,
      args: {
        trace_id: begin.trace_id,
        deltas_end: end.deltas,
        dur_ms_reported_end: end.durMs,
        status_end: end.status ?? "",
        begin_source: begin.source,
        end_source: end.source,
      },
    };
  });
  events.sort((a, b) => a.ts - b.ts || a.tid - b.tid);
  return {
    traceEvents: events,
    displayTimeUnit: "ms",
    otherData: { trace_id: turnId, span_count: events.length, links },
  };
}

function main() {
  const args = parseArgs(process.argv.slice(2));
  const files = [...expandLogInputs(args.logs), ...expandServeLogInputs(args.serveLogs)];
  let traces;
  try {
    traces = collectTraces(files, args.turn);
  } catch (err) {
    fail(5, String(err?.message ?? err));
  }
  if (traces.records.length === 0) {
    fail(6, `日志中没有任何 trace_id=${args.turn} 的 turn-trace span 行（turn 不在这些日志里，或日志已滚出；跨进程场景检查 --serve-log 是否给出 serve.log 目录）`);
  }
  let spans;
  try {
    spans = pairSpans(traces.records);
  } catch (err) {
    fail(7, String(err?.message ?? err));
  }
  const trace = toChromeTrace(spans, args.turn, traces.links);
  const body = JSON.stringify(trace, null, 2);
  if (args.out) {
    writeFileSync(args.out, body + "\n", "utf8");
    process.stdout.write(`turn-trace: wrote ${spans.length} spans, ${traces.links.length} links → ${args.out}\n`);
  } else {
    process.stdout.write(body + "\n");
  }
}

// 只在直接执行时跑 main（测试走 import）。
const isMain = Boolean(process.argv[1]) && import.meta.url === pathToFileURL(process.argv[1]).href;
if (isMain || process.env.TURN_TRACE_FORCE_MAIN === "1") {
  main();
}
