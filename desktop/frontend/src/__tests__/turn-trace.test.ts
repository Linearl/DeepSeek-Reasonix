// tl1979 前端三环节 span 对偶测试（tsx 顶层脚本范式，ok/eq 断言）。
// 覆盖五组：
//   A. subscription-deliver span——delta 计数、begin/end 两行、schema 字段
//      （trace_id/span/dur_ms），增删埋点即红；
//   B. reducer-commit + render-flush——rAF 帧边界冲刷计数、turn_done 收口
//      时三 stage end 行 + turn-metrics 汇总行一次齐全；
//   C. 丢弃计数——fence drop / replay skip 并入汇总（skip 计数可查）；
//   D. 纪律钉——delta 不逐条刷行（全回合 span 行数上限断言）；
//   E. 接线行源码钉——useController.ts 四处独立打点行被删即红。
import { readFileSync } from "node:fs";
import { join, dirname } from "node:path";
import { fileURLToPath } from "node:url";
import {
  configureTurnTrace,
  noteCommit,
  noteFenceDrop,
  noteReplaySkip,
  noteWire,
  resetTurnTraceForTest,
  TURN_TRACE_SPANS,
  type TurnTraceEnv,
  type WireEventLite,
} from "../lib/turnTrace";

function ok(cond: unknown, msg: string): void {
  if (!cond) throw new Error(`FAIL: ${msg}`);
}
function eq(actual: unknown, expected: unknown, msg: string): void {
  if (actual !== expected) throw new Error(`FAIL: ${msg}: got ${String(actual)}, want ${String(expected)}`);
}

interface RecordedLine {
  feature: string;
  message: string;
  detail: string;
}

function makeEnv() {
  const lines: RecordedLine[] = [];
  let clock = 1_000_000;
  let rafQueue: Array<() => void> = [];
  const env: TurnTraceEnv = {
    now: () => clock,
    raf: (cb) => {
      rafQueue.push(cb);
      return rafQueue.length;
    },
    caf: () => {},
    report: (feature, message, detail) => {
      lines.push({ feature, message, detail: detail ?? "" });
    },
  };
  return {
    env,
    lines,
    spans: () => lines.filter((l) => l.feature === "turn-trace"),
    metrics: () => lines.filter((l) => l.feature === "turn-metrics"),
    advance: (ms: number) => {
      clock += ms;
    },
    pumpFrames: () => {
      const q = rafQueue;
      rafQueue = [];
      for (const cb of q) cb();
    },
  };
}

function wireEvent(kind: string, turnId: string): WireEventLite {
  return { kind, turnId, tabId: "tab-1" } as WireEventLite;
}

// ── A. subscription-deliver span：计数 + begin/end 两行 + schema 字段 ────────
{
  resetTurnTraceForTest();
  const h = makeEnv();
  configureTurnTrace(h.env);
  noteWire(wireEvent("turn_started", "turn_f1"), "tab-1");
  h.advance(10);
  noteWire(wireEvent("text", "turn_f1"), "tab-1");
  h.advance(20);
  noteWire(wireEvent("reasoning", "turn_f1"), "tab-1");
  h.advance(30);
  noteWire(wireEvent("turn_done", "turn_f1"), "tab-1");
  h.pumpFrames(); // 收口在帧边界（生产语义：turn_done 排帧 → 帧上 finalize）

  const sub = h.spans().filter((l) => l.detail.includes("span=subscription-deliver"));
  eq(sub.length, 2, "subscription-deliver 全回合恰 begin+end 两行（delta 不逐条打行）");
  const begin = sub.find((l) => l.detail.includes("phase=begin"));
  const end = sub.find((l) => l.detail.includes("phase=end"));
  ok(begin && end, "begin/end 行都在");
  for (const line of [begin!, end!]) {
    ok(line.detail.includes("trace_id=turn_f1"), "schema 字段 trace_id 在行上");
    ok(line.detail.includes("dur_ms="), "schema 字段 dur_ms 在行上");
    ok(line.detail.includes("ts="), "前端钟 ts 在行上");
  }
  ok(end!.detail.includes("deltas=2"), "end 行携带 delta 计数");
  ok(end!.detail.includes("dur_ms=60"), "end 行 dur_ms=last-begin（60ms）");
}

// ── B. reducer-commit + render-flush：帧冲刷计数 + turn_done 收口一次齐全 ────
{
  resetTurnTraceForTest();
  const h = makeEnv();
  configureTurnTrace(h.env);
  noteWire(wireEvent("turn_started", "turn_f2"), "tab-1");
  noteWire(wireEvent("text", "turn_f2"), "tab-1");
  noteCommit("tab-1", { type: "stream_batch", segments: [{}, {}] });
  noteCommit("tab-1", { type: "stream_batch", segments: [{}] });
  h.pumpFrames(); // 第一帧冲刷：render-flush begin + 计数 1
  h.advance(5);
  noteWire(wireEvent("turn_done", "turn_f2"), "tab-1");
  noteCommit("tab-1", { type: "event", e: { kind: "turn_done", turnId: "turn_f2" } });
  h.pumpFrames(); // 收口帧：三 stage end + turn-metrics

  const commit = h.spans().filter((l) => l.detail.includes("span=reducer-commit"));
  ok(commit.some((l) => l.detail.includes("phase=begin")), "reducer-commit begin 行在");
  const commitEnd = commit.find((l) => l.detail.includes("phase=end"));
  ok(commitEnd && commitEnd.detail.includes("deltas=3"), "reducer-commit end 携带 3 段计数");
  const flush = h.spans().filter((l) => l.detail.includes("span=render-flush"));
  ok(flush.some((l) => l.detail.includes("phase=begin")), "render-flush begin 行在");
  const flushEnd = flush.find((l) => l.detail.includes("phase=end"));
  ok(
    flushEnd && flushEnd.detail.includes("deltas=2"),
    "render-flush end 携带 2 次冲刷计数（delta 帧 + turn_done 帧）",
  );

  const summary = h.metrics();
  eq(summary.length, 1, "收口恰发一行 turn-metrics");
  ok(summary[0].detail.includes("trace_id=turn_f2"), "汇总携带 trace_id");
  ok(summary[0].detail.includes("tab=tab-1"), "汇总携带 tab（Go 侧归并键）");
  ok(summary[0].detail.includes("sub_deltas=1"), "汇总 sub_deltas");
  ok(summary[0].detail.includes("commit_deltas=3"), "汇总 commit_deltas");
  ok(summary[0].detail.includes("flush_count=2"), "汇总 flush_count（delta 帧+turn_done 帧）");
  ok(summary[0].detail.includes("fence_drops=0"), "汇总 fence_drops 缺省 0");
  ok(summary[0].detail.includes("replay_skips=0"), "汇总 replay_skips 缺省 0");
}

// ── C. fence drop / replay skip 计数并入汇总（skip 计数可查） ────────────────
{
  resetTurnTraceForTest();
  const h = makeEnv();
  configureTurnTrace(h.env);
  noteWire(wireEvent("turn_started", "turn_f3"), "tab-1");
  noteWire(wireEvent("text", "turn_f3"), "tab-1");
  noteFenceDrop("tab-1", "turn_f3");
  noteFenceDrop("tab-1", "turn_f3");
  noteReplaySkip("tab-1", "turn_f3");
  noteWire(wireEvent("turn_done", "turn_f3"), "tab-1");
  noteCommit("tab-1", { type: "event", e: { kind: "turn_done", turnId: "turn_f3" } });
  h.pumpFrames();

  const summary = h.metrics();
  eq(summary.length, 1, "丢弃计数走同一汇总行");
  ok(summary[0].detail.includes("fence_drops=2"), "fence skip 计数=2");
  ok(summary[0].detail.includes("replay_skips=1"), "replay skip 计数=1");
}

// ── D. 纪律钉：百 delta 回合全回合 span 行数 = 三 stage × 2 ──────────────────
{
  resetTurnTraceForTest();
  const h = makeEnv();
  configureTurnTrace(h.env);
  noteWire(wireEvent("turn_started", "turn_f4"), "tab-1");
  for (let i = 0; i < 100; i += 1) {
    noteWire(wireEvent("text", "turn_f4"), "tab-1");
    noteCommit("tab-1", { type: "stream_batch", segments: [{}] });
    if (i % 10 === 0) h.pumpFrames();
  }
  noteWire(wireEvent("turn_done", "turn_f4"), "tab-1");
  noteCommit("tab-1", { type: "event", e: { kind: "turn_done", turnId: "turn_f4" } });
  h.pumpFrames();
  eq(h.spans().length, TURN_TRACE_SPANS.length * 2, "100 delta 回合仍只 6 行 span（3 stage × begin/end）");
  eq(h.metrics().length, 1, "恰一行汇总");
}

// ── E. 接线行源码钉：useController 四处独立打点行被删即红 ─────────────────────
{
  const here = dirname(fileURLToPath(import.meta.url));
  const src = readFileSync(join(here, "..", "lib", "useController.ts"), "utf8");
  ok(src.includes("noteWire(e, targetTabId)"), "handleWireEvent 入口 noteWire 接线在");
  ok(src.includes("noteFenceDrop(targetTabId, e.turnId)"), "fence drop 计数接线在");
  ok(src.includes("noteReplaySkip(targetTabId, e.turnId)"), "replay skip 计数接线在");
  ok(src.includes("noteCommit(tabId, action)"), "dispatchTo noteCommit 接线在");
}

console.log("turn-trace.test.ts: all assertions passed");
