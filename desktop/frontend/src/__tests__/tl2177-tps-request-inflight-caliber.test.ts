// Run: node scripts/tsx-test.mjs src/__tests__/tl2177-tps-request-inflight-caliber.test.ts
//
// tl2177 (P2·UI与交互): run-strip TPS caliber unification — the denominator
// becomes the MODEL REQUEST IN-FLIGHT wall clock (user ruling 2026-12-11 21:12):
//   - numerator stays the full-output caliber (usage tokens + streamed
//     tool-argument estimate) — unchanged bookkeeping;
//   - denominator counts every stretch where a model request is in flight
//     (from `connecting` attempt>=1, i.e. dial start, until the round's
//     message/usage settlement), accumulated across requests;
//   - tool-execution waits between requests are NOT counted (no request in
//     flight), which also covers foreground tool blocking without any explicit
//     foreground/background tool classification.
//
// Red-before-green anchors (破坏即红对偶):
//   T3 (subagent arg streaming) and T4 (TTFT) reproduce the incident shape —
//   under the old delta-driven activity caliber these stretches were dropped
//   from the denominator while the numerator kept their tokens, producing the
//   ~35873 tokens/s reading from the obsidian 57-tool turn. They must fail
//   before the fix and pass after it.
//   T1/T2 pin the ruling's quantitative anchors (200 tokens over 2s in flight
//   + 58s tool wait => 100 tok/s, not 3.3; a 30s foreground wait between two
//   requests stays out of the denominator).
//   T5 proves the fallback (delta-driven begin) keeps plain text turns
//   identical to the old readings when `connecting` is absent (legacy hosts).
//   T6/T7 pin the backoff and cancel faces: neither may inflate the divisor.

import assert from "node:assert/strict";
import { initialState, reducer, type State } from "../lib/useController";

const originalNow = Date.now;
let now = 1_000_000;
Date.now = () => now;
const t0 = now;

const ev = (s: State, e: unknown) => reducer(s, { type: "event", e } as never);
const started = () => ev({ ...initialState }, { kind: "turn_started", turnStartedAt: t0 });
const inflight = (s: State) =>
  s.turnModelActiveAt !== undefined && s.turnModelActiveAt > 0
    ? Math.max(0, now - s.turnModelActiveAt)
    : 0;
/** Total denominator as Composer.tsx composes it: closed segments + open one. */
const modelElapsedMs = (s: State) => Math.max(0, s.turnModelActiveMs) + inflight(s);

const delta = (s: State, text: string) => ev(s, { kind: "text", text });
const usage = (s: State, completionTokens: number) => ev(s, {
  kind: "usage",
  usage: {
    promptTokens: 100, completionTokens, totalTokens: 100 + completionTokens,
    cacheHitTokens: 0, cacheMissTokens: 100,
  },
});
const connect = (s: State, attempt: number) => ev(s, { kind: "connecting", retryAttempt: attempt, retryMax: 3 });

let passed = 0;
let failed = 0;
function run(label: string, body: () => void) {
  try {
    body();
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } catch (err) {
    process.stdout.write(`  FAIL  ${label}\n      ${(err as Error).message}\n`);
    failed += 1;
  }
}

try {
  // ── T1 破坏即红① quantitative anchor (task book acceptance #2) ──────────
  // Request in flight 2s producing 200 tokens, then a 58s tool-execution wait,
  // then a second request in flight 2s producing 0 extra usage tokens here.
  // Ruling: tps denominator = 2s (first request) => 100 tok/s. The full-turn
  // caliber would give 200/60≈3; the old delta-only caliber drops the second
  // request's TTFT and the first request's pre-delta stretch.
  run("T1 请求在途 2s+2s、工具等待 58s：分母=两段在途和=4s（tps=100 锚）", () => {
    let s = started();
    now = t0 + 100;
    s = connect(s, 1); // dial starts — request in flight
    now = t0 + 2_100; // 2s later: first tokens stream
    s = delta(s, "answer");
    now = t0 + 2_200;
    s = usage(s, 200); // round settles: 200 completion tokens over 2.1s in flight
    assert.equal(s.turnModelActiveMs, 2_100, "first request closes with its full in-flight stretch (dial->settlement)");
    // tool runs for 58s
    now = t0 + 2_300;
    s = ev(s, { kind: "tool_dispatch", tool: { id: "tool-1", name: "bash", args: "{}" } });
    now = t0 + 60_300;
    s = ev(s, { kind: "tool_result", tool: { id: "tool-1", name: "bash", output: "ok", durationMs: 58_000 } });
    assert.equal(modelElapsedMs(s), 2_100, "58s tool wait adds nothing to the denominator while idle");
    now = t0 + 60_400;
    s = connect(s, 2); // second request dials
    now = t0 + 62_500; // 2.1s in flight
    s = delta(s, "more");
    now = t0 + 62_600;
    s = usage(s, 10);
    // stretch 1: dial t0+100 -> settle t0+2200 = 2.1s; stretch 2: dial t0+60400
    // -> settle t0+62600 = 2.2s. Total 4.3s; the 58s wait between them excluded.
    assert.equal(s.turnModelActiveMs, 4_300, "denominator accumulates both in-flight stretches (4.3s), 58s wait excluded");
    assert.equal(s.turnModelActiveAt, undefined, "no open segment left after settlement");
  });

  // ── T2 破坏即红② foreground wait between two requests (acceptance #3) ───
  // A foreground tool blocks 30s between request 1 and request 2; the 30s must
  // not enter the denominator (no request in flight while the tool runs).
  run("T2 两请求间前台工具等待 30s：30s 不进分母", () => {
    let s = started();
    now = t0;
    s = connect(s, 1);
    now = t0 + 1_000;
    s = delta(s, "x");
    now = t0 + 1_500;
    s = usage(s, 50);
    now = t0 + 1_600;
    s = ev(s, { kind: "tool_dispatch", tool: { id: "tool-a", name: "write_file", args: "{\"p\":\"q\"}" } });
    now = t0 + 31_600;
    s = ev(s, { kind: "tool_result", tool: { id: "tool-a", name: "write_file", output: "done", durationMs: 30_000 } });
    now = t0 + 31_700;
    s = connect(s, 2);
    now = t0 + 32_200;
    s = delta(s, "y");
    now = t0 + 32_700;
    s = usage(s, 20);
    // in-flight stretches: 1.5s + 1.0s = 2.5s; the 30s wait between them is excluded
    assert.ok(Math.abs(s.turnModelActiveMs - 2_500) <= 1, `denominator = 1.5s + 1.0s = 2.5s (got ${s.turnModelActiveMs})`);
  });

  // ── T3 修前红：subagent (parentId) argument streaming enters denominator ─
  // Incident shape (obsidian 57-tool turn): the model streams a sub-agent
  // dispatch's arguments for 12s. The numerator counts those arg chars
  // (turnArgChars), but the old caliber never opened an activity segment for
  // parentId partials — the wall clock vanished from the denominator while its
  // tokens stayed in the numerator. After the fix the partial proves the
  // request is in flight and the stretch must be counted.
  run("T3 修前红：parentId 子代理参数流式 12s 计入分母", () => {
    let s = started();
    now = t0;
    s = connect(s, 1);
    now = t0 + 100;
    // sub-agent dispatch partial streams for 12s (throttled re-emits)
    now = t0 + 200;
    s = ev(s, { kind: "tool_dispatch", tool: { id: "sub-1", name: "task", partial: true, parentId: "parent-1", argChars: 2000 } });
    now = t0 + 6_200;
    s = ev(s, { kind: "tool_dispatch", tool: { id: "sub-1", name: "task", partial: true, parentId: "parent-1", argChars: 9000 } });
    now = t0 + 12_200;
    s = ev(s, { kind: "tool_dispatch", tool: { id: "sub-1", name: "task", args: "{\"prompt\":\"...9k chars...\"}", parentId: "parent-1" } });
    // A parentId full dispatch does not settle the assistant (existing
    // semantics — sibling partials may still follow); the round closes at the
    // executor usage event, which is where the segment must land.
    now = t0 + 12_300;
    s = usage(s, 3_000);
    assert.ok(
      s.turnModelActiveMs >= 12_000,
      `arg-streaming wall clock (12s+) must be counted, got turnModelActiveMs=${s.turnModelActiveMs} (old caliber dropped it)`,
    );
  });

  // ── T4 修前红：TTFT (dial -> first token) enters denominator ─────────────
  // Old caliber opened the segment at the first delta, silently dropping the
  // time-to-first-token. With request-driven open, the dial marks the start.
  run("T4 修前红：TTFT 3s（拨号→首 token）计入分母", () => {
    let s = started();
    now = t0;
    s = connect(s, 1);
    now = t0 + 3_000; // 3s of prefill silence
    s = delta(s, "late answer");
    now = t0 + 4_000;
    s = usage(s, 80);
    assert.ok(
      s.turnModelActiveMs >= 4_000,
      `denominator must include the 3s TTFT + 1s stream = 4s, got ${s.turnModelActiveMs}`,
    );
  });

  // ── T5 fallback: plain text turn without `connecting` reads as before ────
  // Legacy hosts never emit `connecting`; the delta-driven begin stays as the
  // fallback so normal chat turns keep today's readings (acceptance #4).
  run("T5 兜底：无 connecting 的纯文本轮与现读数一致", () => {
    let s = started();
    now = t0;
    s = delta(s, "hello ");
    now = t0 + 1_000;
    s = delta(s, "world");
    now = t0 + 2_000;
    s = usage(s, 30);
    assert.equal(s.turnModelActiveMs, 2_000, "delta-open fallback closes 2s exactly as the old caliber did");
  });

  // ── T6 retry backoff stays out of the denominator ─────────────────────────
  // Attempt 1 dies after 1s, the provider backs off 10s, attempt 2 succeeds.
  // Backoff has no request in flight — the segment must close at the retry
  // notice and reopen at the next dial.
  run("T6 重试 backoff 10s 不进分母", () => {
    let s = started();
    now = t0;
    s = connect(s, 1);
    now = t0 + 1_000;
    s = delta(s, "partial");
    now = t0 + 2_000;
    s = ev(s, { kind: "retrying", retryAttempt: 2, retryMax: 3 });
    assert.equal(s.turnModelActiveAt, undefined, "retry notice closes the in-flight segment");
    now = t0 + 12_000; // 10s backoff
    assert.equal(modelElapsedMs(s), 2_000, "backoff adds nothing");
    now = t0 + 12_100;
    s = connect(s, 2);
    now = t0 + 13_100;
    s = delta(s, " after retry");
    now = t0 + 14_100;
    s = usage(s, 40);
    assert.ok(Math.abs(s.turnModelActiveMs - 4_000) <= 1, `two in-flight stretches sum to 4s (got ${s.turnModelActiveMs})`);
  });

  // ── T7 cancelling closes the open segment immediately ─────────────────────
  // User presses stop mid-stream; the request dies with it. The open segment
  // must close at the cancelling status so the frozen readout stops inflating
  // while the backend unwinds (incident: held_for=1.614s with no feedback).
  run("T7 cancelling 立即关段：停止后的墙钟不进分母", () => {
    let s = started();
    now = t0;
    s = connect(s, 1);
    now = t0 + 1_000;
    s = delta(s, "long strea");
    now = t0 + 2_000;
    s = ev(s, { kind: "turn_status", status: "cancelling" });
    assert.equal(s.turnModelActiveAt, undefined, "cancelling closes the open segment");
    now = t0 + 40_000; // backend unwind takes ages
    assert.equal(modelElapsedMs(s), 2_000, "post-stop wall clock never enters the denominator");
    now = t0 + 41_000;
    s = ev(s, { kind: "turn_done" });
    assert.equal(s.lastTurnModelMs, 2_000, "turn telemetry snapshots the capped denominator");
  });

  // ── T8 stash feeds lastRequestTps with the request-in-flight caliber ──────
  // The usage event consumes pendingRequestModelMs for the per-request readout
  // (tl2120r3/tl2156 provider-usage alignment): 200 tokens over 2s => 100.
  run("T8 lastRequestTps 分母=请求在途段（provider usage 同源）", () => {
    let s = started();
    now = t0;
    s = connect(s, 1);
    now = t0 + 2_000;
    s = delta(s, "answer");
    now = t0 + 2_050;
    s = usage(s, 200);
    // dial t0 -> settle t0+2050 = 2.05s in flight => ~97.6 tok/s (fixture span,
    // not exactly 2.0s); the guard is "hundreds, not tens of thousands".
    assert.ok(s.lastRequestTps !== null && Math.abs((s.lastRequestTps ?? 0) - 100) < 3, `per-request tps ≈ 200/2.05s (got ${s.lastRequestTps})`);
    assert.equal(s.pendingRequestModelMs, undefined, "stash consumed after settlement");
  });

  console.log(`tl2177 tps request-in-flight caliber: ${passed} passed, ${failed} failed`);
  if (failed > 0) process.exit(1);
} finally {
  Date.now = originalNow;
}
