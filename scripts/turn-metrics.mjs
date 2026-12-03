#!/usr/bin/env node
// turn-metrics.mjs —— tl1979 观测基建一期：turn 级计数查询入口（验收 3 的
// 「脚本可查，非 grep 人肉」执行体）。
//
// 两个来源，任选其一：
//   1) telemetry.json（主源，结构化落盘）：
//      node scripts/turn-metrics.mjs --telemetry <session.telemetry.json> [更多...] [--turn <turn_id>]
//      输出每回合的 delta 计数（wire/bridge/前端三 stage）、间隔桶、
//      fence/replay skip 计数，以及文件级 iostate（锁等待）累计。
//   2) desktop.log（兜底源，前端 turn-metrics 回传行，app 崩溃前 telemetry
//      未落时用）：
//      node scripts/turn-metrics.mjs --log <desktop.log> [更多...] [--turn <turn_id>]
//
// 输出统一 JSON（stdout）。--turn 过滤单回合；无匹配时退出码 6（显式空，
// 不静默假装成功）。

import { readFileSync, readdirSync, statSync } from "node:fs";
import { join } from "node:path";
import { pathToFileURL } from "node:url";

function fail(code, message) {
  process.stderr.write(`turn-metrics: ERROR: ${message}\n`);
  process.exit(code);
}

function parseArgs(argv) {
  const args = { telemetry: [], logs: [], turn: "" };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === "--telemetry") {
      const v = argv[++i];
      if (v) args.telemetry.push(v);
    } else if (a === "--log") {
      const v = argv[++i];
      if (v) args.logs.push(v);
    } else if (a === "--turn") args.turn = argv[++i] ?? "";
    else fail(2, `未知参数 ${a}（支持 --telemetry/--log/--turn）`);
  }
  if (args.telemetry.length === 0 && args.logs.length === 0) {
    fail(2, "缺少数据源：--telemetry <file...> 或 --log <file...>");
  }
  return args;
}

function expandInputs(inputs, pattern) {
  const files = [];
  for (const input of inputs) {
    const st = statSync(input, { throwIfNoEntry: false });
    if (st?.isDirectory()) {
      const names = readdirSync(input).filter((n) => pattern.test(n));
      if (names.length === 0) fail(2, `目录 ${input} 里没有匹配 ${pattern} 的文件`);
      for (const n of names) files.push(join(input, n));
    } else if (st?.isFile()) {
      files.push(input);
    } else {
      fail(2, `路径不存在：${input}`);
    }
  }
  return files;
}

// fromTelemetry 把一份 telemetry.json 规整成统一记录列表。
export function fromTelemetry(file, json) {
  const block = json?.turnTrace;
  const out = { file, turns: [], iostate: null };
  if (block && Array.isArray(block.turns)) {
    for (const t of block.turns) {
      if (!t?.turnId) continue;
      out.turns.push({
        turnId: t.turnId,
        wireDeltas: t.wireDeltas ?? 0,
        bridgeDeltas: t.bridgeDeltas ?? 0,
        subDeltas: t.subDeltas ?? 0,
        commitDeltas: t.commitDeltas ?? 0,
        flushCount: t.flushCount ?? 0,
        fenceDrops: t.fenceDrops ?? 0,
        replaySkips: t.replaySkips ?? 0,
        gapBuckets: Array.isArray(t.gapBuckets) ? t.gapBuckets : undefined,
        wireBeginMs: t.wireBeginMs,
        wireLastMs: t.wireLastMs,
        bridgeBeginMs: t.bridgeBeginMs,
        bridgeLastMs: t.bridgeLastMs,
      });
    }
  }
  if (block?.iostate) out.iostate = block.iostate;
  return out;
}

// fromLog 解析 desktop.log 的前端 turn-metrics 回传行（兜底源）。
// 行形如：... msg="desktop: frontend turn" feature=turn-metrics detail="trace_id=... tab=... sub_deltas=3 ..."
export function fromLog(file, text) {
  const out = { file, turns: [] };
  const byTurn = new Map();
  for (const line of text.split(/\r?\n/)) {
    if (!line.includes("feature=turn-metrics")) continue;
    const tokens = tokenizeSlogLine(line);
    if (tokens.feature !== "turn-metrics") continue;
    const inner = tokenizeSlogLine(tokens.detail ?? "");
    const turnId = inner.trace_id ?? tokens.trace_id;
    if (!turnId) throw new Error(`turn-metrics 行缺 trace_id：${file}`);
    const num = (k) => {
      const v = Number(inner[k]);
      return Number.isFinite(v) && v >= 0 ? v : 0;
    };
    const rec = byTurn.get(turnId) ?? {
      turnId,
      wireDeltas: 0,
      bridgeDeltas: 0,
      subDeltas: 0,
      commitDeltas: 0,
      flushCount: 0,
      fenceDrops: 0,
      replaySkips: 0,
    };
    rec.subDeltas += num("sub_deltas");
    rec.commitDeltas += num("commit_deltas");
    rec.flushCount += num("flush_count");
    rec.fenceDrops += num("fence_drops");
    rec.replaySkips += num("replay_skips");
    byTurn.set(turnId, rec);
  }
  out.turns = [...byTurn.values()];
  return out;
}

// slog 行 token 化（与 turn-trace.mjs 同规则；此处内联避免脚本间耦合）。
export function tokenizeSlogLine(line) {
  const out = {};
  let i = 0;
  const n = line.length;
  while (i < n) {
    while (i < n && /\s/.test(line[i])) i++;
    if (i >= n) break;
    let key = "";
    while (i < n && line[i] !== "=" && !/\s/.test(line[i])) key += line[i++];
    if (line[i] !== "=") continue;
    i++;
    if (line[i] === '"') {
      i++;
      let value = "";
      while (i < n && line[i] !== '"') {
        if (line[i] === "\\" && i + 1 < n) {
          value += line[i + 1];
          i += 2;
        } else value += line[i++];
      }
      i++;
      out[key] = value;
    } else {
      let value = "";
      while (i < n && !/\s/.test(line[i])) value += line[i++];
      out[key] = value;
    }
  }
  return out;
}

function main() {
  const args = parseArgs(process.argv.slice(2));
  const sources = [];
  if (args.telemetry.length > 0) {
    for (const file of expandInputs(args.telemetry, /\.telemetry\.json$/)) {
      let json;
      try {
        json = JSON.parse(readFileSync(file, "utf8"));
      } catch (err) {
        fail(3, `telemetry.json 解析失败 ${file}：${String(err?.message ?? err)}`);
      }
      sources.push(fromTelemetry(file, json));
    }
  }
  if (args.logs.length > 0) {
    for (const file of expandInputs(args.logs, /^desktop\.log(\.\d+)?$/)) {
      let out;
      try {
        out = fromLog(file, readFileSync(file, "utf8"));
      } catch (err) {
        fail(3, String(err?.message ?? err));
      }
      sources.push(out);
    }
  }
  if (args.turn) {
    for (const s of sources) s.turns = s.turns.filter((t) => t.turnId === args.turn);
  }
  const total = sources.reduce((n, s) => n + s.turns.length, 0);
  if (total === 0) {
    fail(6, `没有${args.turn ? ` trace_id=${args.turn} 的` : ""}turn 计数记录（telemetry 未落盘或日志已滚出）`);
  }
  process.stdout.write(JSON.stringify(sources, null, 2) + "\n");
}

const isMain = Boolean(process.argv[1]) && import.meta.url === pathToFileURL(process.argv[1]).href;
if (isMain || process.env.TURN_METRICS_FORCE_MAIN === "1") {
  main();
}
