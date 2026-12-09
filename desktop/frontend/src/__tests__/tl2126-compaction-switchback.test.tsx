// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2126-compaction-switchback.test.tsx
//
// tl2126 Q2 验收矩阵（切 tab 丢压缩状态卡的恢复面，reducer 层三态）：
// ① 无卡合成（切走后 pass 才开始 / released 表面）：reconcile 合成的
//    compaction_started 带 live 全读数（done/total/tokens/tps/segments）→
//    pending 卡带真实进度+段进度悬浮卡数据源，后续 Progress/Done 正常挂卡；
// ② 冻结卡刷新（retained 表面）：切走前已在压的卡停留在旧读数（detach 窗口
//    的 Progress 事件丢失）→ reconcile 合成的 compaction_progress 用 live
//    快照就地刷新——不再被「已有 pending 卡」短路成失明；
// ③ 零回退守护：后端裸 started（无进度字段，正常 emit 形态）行为逐字节
//    不变——卡仍从 zero-state 起步，tl1657 的 reset 语义保持。
// reconcileCompactionStateForTab 的接线（switchTab hydration 后 fire）由
// tsc + useController 审查保证（同 tl1657 的守卫口径）；Go 侧 wire 映射
// （TabCompactionState.Segments）由 desktop 包编译+映射单测钉。

import { initialState, reducer, type Item, type State } from "../lib/useController";
import type { WireEvent } from "../lib/types";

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

function lastCompaction(s: State): CompactionItem {
  const found = [...s.items].reverse().find((it): it is CompactionItem => it.kind === "compaction");
  if (!found) throw new Error("no compaction item in state");
  return found;
}

// reconcile 合成形态（tl2126）：started 带 live 全读数+段状态。
function synthesizedStarted(live: {
  trigger?: string; pass?: number; done?: number; total?: number;
  tokens?: number; tokensPerSec?: number;
  segments?: Array<{ index: number; status: string; messages?: number; tokens?: number; outputTokens?: number }>;
}): WireEvent {
  return { kind: "compaction_started", compaction: { trigger: live.trigger ?? "pressure", ...live } } as unknown as WireEvent;
}

// reconcile 合成形态（tl2126 冻结卡刷新）：progress 带 live 全读数。
function synthesizedProgress(live: {
  trigger?: string; pass?: number; done?: number; total?: number;
  tokens?: number; tokensPerSec?: number;
  segments?: Array<{ index: number; status: string; messages?: number; tokens?: number; outputTokens?: number }>;
}): WireEvent {
  return { kind: "compaction_progress", compaction: { trigger: live.trigger ?? "pressure", ...live } } as unknown as WireEvent;
}

function backendStarted(pass?: number, trigger = "pressure"): WireEvent {
  return { kind: "compaction_started", compaction: { trigger, pass } } as unknown as WireEvent;
}

// ── 态①：无卡合成——切回即见真实进度+段进度悬浮卡数据源 ────────────────────
{
  process.stdout.write("reducer: reconcile-synthesized started pre-loads the live readout and segments\n");
  let s: State = initialState;
  s = reducer(s, { type: "event", e: synthesizedStarted({
    trigger: "pressure", pass: 1, done: 3, total: 8, tokens: 21400, tokensPerSec: 33,
    segments: [
      { index: 1, status: "done", messages: 40, tokens: 120000, outputTokens: 3200 },
      { index: 2, status: "running", messages: 38, tokens: 118000, outputTokens: 1500 },
      { index: 3, status: "pending" },
    ],
  }) });
  const card = lastCompaction(s);
  eq(card.pending, true, "synthesized started: pending card built");
  eq(card.done, 3, "synthesized started: fold done pre-loaded");
  eq(card.total, 8, "synthesized started: fold total pre-loaded");
  eq(card.tokens, 21400, "synthesized started: tokens pre-loaded");
  eq(card.tokensPerSec, 33, "synthesized started: tps pre-loaded");
  eq(card.pass, 1, "synthesized started: pass carried");
  eq(card.segments?.length, 3, "synthesized started: segment states on the card (悬浮卡数据源)");
  eq(card.segments?.[0].status, "done", "segments: first fragment done");
  eq(card.segments?.[1].status, "running", "segments: mid fragment running");
  eq(card.segments?.[2].status, "pending", "segments: tail fragment pending");

  // 后续真实 Progress/Done 正常挂卡（生命周期与 wire 卡汇合）。
  s = reducer(s, { type: "event", e: { kind: "compaction_progress", compaction: { trigger: "pressure", pass: 1, done: 4, total: 8, tokens: 26000, tokensPerSec: 35 } } as unknown as WireEvent });
  const live = lastCompaction(s);
  eq(live.pending, true, "later progress attaches to the synthesized card");
  eq(live.done, 4, "later progress refreshes fold done");
  s = reducer(s, { type: "event", e: { kind: "compaction_done", compaction: { trigger: "pressure", pass: 1, outcome: "ok", messages: 96, summary: "the digest" } } as unknown as WireEvent });
  const done = lastCompaction(s);
  eq(done.pending, false, "done resolves the synthesized card");
  eq(done.summary, "the digest", "done carries the summary");
}

// ── 态②：冻结卡刷新——retained 表面的旧读数被 live 快照就地刷新 ────────────
{
  process.stdout.write("reducer: frozen pending card is refreshed in place by the reconcile progress\n");
  let s: State = initialState;
  // 切走前：pass 开跑，卡停在 1/4。
  s = reducer(s, { type: "event", e: backendStarted(1) });
  s = reducer(s, { type: "event", e: { kind: "compaction_progress", compaction: { trigger: "pressure", pass: 1, done: 1, total: 4, tokens: 400, tokensPerSec: 12 } } as unknown as WireEvent });
  eq(lastCompaction(s).done, 1, "fixture: card frozen at the pre-detach readout");
  // 切回：reconcile 查询 live（已到 3/8 + 新 segments）→ 合成 progress 刷新。
  s = reducer(s, { type: "event", e: synthesizedProgress({
    trigger: "pressure", pass: 1, done: 3, total: 8, tokens: 21400, tokensPerSec: 33,
    segments: [
      { index: 1, status: "done", messages: 40, tokens: 120000, outputTokens: 3200 },
      { index: 2, status: "running", messages: 38, tokens: 118000, outputTokens: 1500 },
    ],
  }) });
  const refreshed = lastCompaction(s);
  eq(refreshed.pending, true, "reconcile progress: card stays pending");
  eq(refreshed.done, 3, "reconcile progress: frozen done refreshed to live");
  eq(refreshed.total, 8, "reconcile progress: frozen total refreshed to live");
  eq(refreshed.tokens, 21400, "reconcile progress: frozen tokens refreshed");
  eq(refreshed.tokensPerSec, 33, "reconcile progress: frozen tps refreshed");
  eq(refreshed.segments?.length, 2, "reconcile progress: segment states refreshed (悬浮卡复活)");
  eq(s.items.filter((it) => it.kind === "compaction").length, 1, "reconcile progress: refresh is in place, no duplicate card");
}

// ── 态③：零回退守护——后端裸 started 行为逐字节不变 ────────────────────────
{
  process.stdout.write("reducer: backend-emitted bare started keeps the historical zero-state card\n");
  let s: State = initialState;
  s = reducer(s, { type: "event", e: backendStarted(2) });
  const card = lastCompaction(s);
  eq(card.pending, true, "bare started: pending card built");
  eq(card.done, 0, "bare started: done stays 0 (no pre-load)");
  eq(card.total, 0, "bare started: total stays 0");
  eq(card.tokens, 0, "bare started: tokens stay 0");
  eq(card.tokensPerSec, 0, "bare started: tps stays 0");
  eq(card.segments, undefined, "bare started: no segment states");
  // 重试轮清零语义（tl1657 钉过的行为）也不回退。
  s = reducer(s, { type: "event", e: { kind: "compaction_progress", compaction: { trigger: "pressure", pass: 2, done: 2, total: 6, tokens: 9000, tokensPerSec: 20 } } as unknown as WireEvent });
  s = reducer(s, { type: "event", e: { kind: "compaction_done", compaction: { trigger: "pressure", pass: 2, outcome: "failed", reason: "r", attempt: 1 } } as unknown as WireEvent });
  s = reducer(s, { type: "event", e: backendStarted(3) });
  const restarted = lastCompaction(s);
  eq(restarted.pending, true, "bare restart: card flips back to pending");
  eq(restarted.tokens, 0, "bare restart: live readout reset for the new pass (tl1657 semantics kept)");
  eq(restarted.segments, undefined, "bare restart: segment states cleared with the pass");
}

process.stdout.write(`\ntl2126 compaction switchback: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
