// turn-trace.mjs 单测（node --test scripts/turn-trace.test.mjs）。
// 覆盖：slog 两种形态解析（Go 原生 attrs / 前端 detail k=v）、配对、
// Chrome trace JSON 结构，以及验收 5 的破坏即红四态（缺 trace_id /
// 字段损坏 / begin 无 end / 指定 turn 无 span——CLI 非零退出）。
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync, statSync, readFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { collectSpans, extractSpanLine, pairSpans, toChromeTrace, tokenizeSlogLine } from "./turn-trace.mjs";

const scriptPath = fileURLToPath(new URL("./turn-trace.mjs", import.meta.url));

const GO_BEGIN = 'time=2026-12-03T22:00:00.123+08:00 level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=turn_abc span=wire-arrive phase=begin dur_ms=0 deltas=0';
const GO_END = 'time=2026-12-03T22:00:08.246+08:00 level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=turn_abc span=wire-arrive phase=end dur_ms=8123 deltas=42';
const GO_BRIDGE_BEGIN = 'time=2026-12-03T22:00:00.130+08:00 level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=turn_abc span=bridge-enqueue phase=begin dur_ms=0 deltas=0';
const GO_BRIDGE_END = 'time=2026-12-03T22:00:08.100+08:00 level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=turn_abc span=bridge-enqueue phase=end dur_ms=7970 deltas=42';
// 前端行：字段在 detail 的 k=v 串里，ts 用前端钟（unix ms）。
const FE_SUB_BEGIN = 'time=2026-12-03T22:00:00.140+08:00 level=INFO msg="desktop: frontend span" feature=turn-trace detail="phase=begin trace_id=turn_abc span=subscription-deliver ts=1793714400145 dur_ms=0 deltas=0"';
const FE_SUB_END = 'time=2026-12-03T22:00:08.400+08:00 level=INFO msg="desktop: frontend span" feature=turn-trace detail="phase=end trace_id=turn_abc span=subscription-deliver ts=1793714408402 dur_ms=8257 deltas=42"';
const FE_COMMIT_BEGIN = 'time=2026-12-03T22:00:00.150+08:00 level=INFO msg="desktop: frontend span" feature=turn-trace detail="phase=begin trace_id=turn_abc span=reducer-commit ts=1793714400152 dur_ms=0 deltas=0"';
const FE_COMMIT_END = 'time=2026-12-03T22:00:08.390+08:00 level=INFO msg="desktop: frontend span" feature=turn-trace detail="phase=end trace_id=turn_abc span=reducer-commit ts=1793714408395 dur_ms=8243 deltas=42"';
const FE_FLUSH_BEGIN = 'time=2026-12-03T22:00:00.170+08:00 level=INFO msg="desktop: frontend span" feature=turn-trace detail="phase=begin trace_id=turn_abc span=render-flush ts=1793714400170 dur_ms=0 deltas=0"';
const FE_FLUSH_END = 'time=2026-12-03T22:00:08.450+08:00 level=INFO msg="desktop: frontend span" feature=turn-trace detail="phase=end trace_id=turn_abc span=render-flush ts=1793714408450 dur_ms=8280 deltas=12"';

function writeFixture(lines) {
  const dir = mkdtempSync(join(tmpdir(), "turn-trace-"));
  writeFileSync(join(dir, "desktop.log"), lines.join("\n") + "\n", "utf8");
  return dir;
}

test("tokenize 处理带引号/转义/裸值三种形态", () => {
  const tokens = tokenizeSlogLine('time=2026-12-03T22:00:00.123+08:00 level=INFO msg="a \\"b\\" c" feature=turn-trace deltas=7');
  assert.equal(tokens.time, "2026-12-03T22:00:00.123+08:00");
  assert.equal(tokens.level, "INFO");
  assert.equal(tokens.msg, 'a "b" c');
  assert.equal(tokens.feature, "turn-trace");
  assert.equal(tokens.deltas, "7");
});

test("两种形态的 span 行都解析出 schema 字段", () => {
  const go = extractSpanLine(tokenizeSlogLine(GO_BEGIN), "f:1");
  assert.equal(go.corrupt, undefined);
  assert.equal(go.span, "wire-arrive");
  assert.equal(go.trace_id, "turn_abc");
  assert.equal(go.deltas, 0);
  // Go 行时间 = slog time（东八区 22:00:00.123 → unix ms）。
  assert.equal(go.tsMs, Date.parse("2026-12-03T22:00:00.123+08:00"));

  const fe = extractSpanLine(tokenizeSlogLine(FE_SUB_END), "f:2");
  assert.equal(fe.corrupt, undefined);
  assert.equal(fe.span, "subscription-deliver");
  assert.equal(fe.phase, "end");
  assert.equal(fe.tsMs, 1793714408402); // 前端钟 ts
  assert.equal(fe.durMs, 8257);
  assert.equal(fe.deltas, 42);
});

test("端到端：五 stage 全配对 → Chrome trace JSON 结构正确", () => {
  const dir = writeFixture([
    "noise line before",
    GO_BEGIN,
    GO_BRIDGE_BEGIN,
    FE_SUB_BEGIN,
    FE_COMMIT_BEGIN,
    FE_FLUSH_BEGIN,
    GO_BRIDGE_END,
    GO_END,
    FE_SUB_END,
    FE_COMMIT_END,
    FE_FLUSH_END,
    "noise after",
  ]);
  try {
    const records = collectSpans([join(dir, "desktop.log")], "turn_abc");
    assert.equal(records.length, 10);
    const spans = pairSpans(records);
    assert.equal(spans.length, 5);
    const trace = toChromeTrace(spans, "turn_abc");
    assert.equal(trace.displayTimeUnit, "ms");
    assert.equal(trace.traceEvents.length, 5);
    for (const ev of trace.traceEvents) {
      assert.equal(ev.ph, "X");
      assert.equal(ev.cat, "turn");
      assert.ok(Number.isFinite(ev.ts) && ev.ts > 0);
      assert.ok(ev.dur >= 0);
      assert.ok(ev.args.trace_id === "turn_abc");
    }
    const byName = Object.fromEntries(trace.traceEvents.map((e) => [e.name, e]));
    assert.ok(byName["wire-arrive"].dur > 8_000_000); // ~8.1s 的流式时长（微秒）
    assert.equal(byName["render-flush"].args.deltas_end, 12);
    // tid 恒定槽位 = stage 序号。
    assert.equal(byName["wire-arrive"].tid, 0);
    assert.equal(byName["render-flush"].tid, 4);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("验收5-①：feature=turn-trace 行缺 trace_id → collectSpans 抛错", () => {
  const dir = writeFixture([
    'time=2026-12-03T22:00:00.123+08:00 level=INFO msg="desktop: turn trace span" feature=turn-trace span=wire-arrive phase=begin dur_ms=0 deltas=0',
  ]);
  try {
    assert.throws(() => collectSpans([join(dir, "desktop.log")], "turn_abc"), /trace_id 缺失/);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("验收5-②：字段损坏（span 名不在枚举 / dur_ms 负数 / 前端 ts 缺失）→ 显式抛错", () => {
  const collect = (lines) => {
    const dir = writeFixture(lines);
    try {
      return collectSpans([join(dir, "desktop.log")], "t");
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  };
  assert.throws(
    () => collect(['time=2026-12-03T22:00:00.123+08:00 level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=t span=wire phase=begin dur_ms=0 deltas=0']),
    /span 名不在枚举内/,
  );
  assert.throws(
    () => collect(['time=2026-12-03T22:00:00.123+08:00 level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=t span=wire-arrive phase=begin dur_ms=-5 deltas=0']),
    /dur_ms 损坏/,
  );
  assert.throws(
    () => collect(['time=2026-12-03T22:00:00.123+08:00 level=INFO msg="desktop: frontend span" feature=turn-trace detail="phase=begin trace_id=t span=wire-arrive"']),
    /损坏/, // 缺 ts/dur_ms 的前端行落在哪个字段检查都属显式报错
  );
});

test("验收5-③：begin 无配对 end / end 无 begin → pairSpans 抛错", () => {
  assert.throws(() => pairSpans([
    extractSpanLine(tokenizeSlogLine(GO_BEGIN), "f:1"),
  ]), /没有配对 end/);
  assert.throws(() => pairSpans([
    extractSpanLine(tokenizeSlogLine(GO_END), "f:1"),
  ]), /没有配对 begin/);
});

// tl1979r2 防御层对偶：同一 span end 落两行（真实事故 turn_0fc6…：ledger
// turn_done Observe 与 desktop TakeTurnSummary 各落一条逐字节相同的 end）。
const GO_END_DUP = GO_END.replace("08:246", "08:535"); // 落行时刻不同、数值全同
const GO_END_DIFF = GO_END.replace("dur_ms=8123 deltas=42", "dur_ms=8124 deltas=43");

test("r2 防御层-容忍侧：同键同 dur/deltas 的第二条 end → WARN 跳过非 fatal", () => {
  const spans = pairSpans([
    extractSpanLine(tokenizeSlogLine(GO_BEGIN), "f:1"),
    extractSpanLine(tokenizeSlogLine(GO_END), "f:2"),
    extractSpanLine(tokenizeSlogLine(GO_END_DUP), "f:3"),
  ]);
  assert.equal(spans.length, 1);
  assert.equal(spans[0].end.durMs, 8123);
  assert.equal(spans[0].end.source, "f:2"); // 保留首条，重复条不进 trace
});

test("r2 防御层-仍红侧：同键不同 dur/deltas 的第二条 end → 真孤儿照旧 fatal", () => {
  assert.throws(() => pairSpans([
    extractSpanLine(tokenizeSlogLine(GO_BEGIN), "f:1"),
    extractSpanLine(tokenizeSlogLine(GO_END), "f:2"),
    extractSpanLine(tokenizeSlogLine(GO_END_DIFF), "f:3"),
  ]), /没有配对 begin/);
});

test("r2 防御层-CLI 端到端：含重复 end 的日志仍导出成功（wrote 1 span）", () => {
  const dir = writeFixture([GO_BEGIN, GO_END, GO_END_DUP]);
  const out = join(dir, "out.json");
  try {
    const stdout = execFileSync(process.execPath, [scriptPath, "--turn", "turn_abc", "--log", join(dir, "desktop.log"), "--out", out], { encoding: "utf8" });
    assert.match(stdout, /wrote 1 spans/);
    const parsed = JSON.parse(readFileSync(out, "utf8"));
    assert.equal(parsed.traceEvents.length, 1);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("验收5-④：CLI 端到端——指定 turn 无 span → 非零退出不输出 JSON", () => {
  const dir = writeFixture([GO_BEGIN, GO_END]);
  const out = join(dir, "out.json");
  try {
    assert.throws(
      () => execFileSync(process.execPath, [scriptPath, "--turn", "turn_missing", "--log", join(dir, "desktop.log"), "--out", out], { encoding: "utf8" }),
      (err) => err.status !== 0,
      "指定 turn 无 span 必须非零退出",
    );
    assert.ok(!statSyncSafe(out), "不得产出错误图文件");
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

function statSyncSafe(p) {
  try {
    statSync(p);
    return true;
  } catch {
    return false;
  }
}

test("CLI 端到端：正常路径写出 JSON 且含 traceEvents", () => {
  const dir = writeFixture([GO_BEGIN, GO_END, FE_FLUSH_BEGIN, FE_FLUSH_END]);
  const out = join(dir, "out.json");
  try {
    const stdout = execFileSync(process.execPath, [scriptPath, "--turn", "turn_abc", "--log", join(dir, "desktop.log"), "--out", out], { encoding: "utf8" });
    assert.match(stdout, /wrote 2 spans/);
    const parsed = JSON.parse(readFileSync(out, "utf8"));
    assert.equal(parsed.traceEvents.length, 2);
    assert.equal(parsed.otherData.trace_id, "turn_abc");
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
