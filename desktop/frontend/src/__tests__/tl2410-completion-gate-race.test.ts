// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2410-completion-gate-race.test.ts
//
// tl2410 回归钉：completion notice 挂载门判定口径不一致（P2，竞态类）——
// 「本轮结果」卡回合进行中弹出、与「工作中」同屏（用户报障 2026-12-21）。
// 产品契约：completionResultState.ts「工作中」与「本轮结果」never share the screen。
//
// H1（双真相源，已实锤）：withLiveTurnResult 旧门只读 s.turnActive，而「工作中」
//   面判定 turnWorkingFacesPresent 是 running||turnActive||live 三信号——reset 擦
//   turnActive 而 delta 在途重建 live 时，completion_summary 走 !turnActive 分支
//   直接挂卡与「工作中」同屏（G5 tl2216 修了 strip 面、live 面未同步同源判定）。
//   修复：live 门改读同一三信号判据（与 stripLiveCompletionNotices 调用方实参同源）。
// H2（事件序竞态，已实锤）：turn_done 挂卡后续段 delta 先行（ensureAssistant 把
//   assistantSegmentOrdinal 0→1），turn_status queued / turn_phase 把 activeTurnId
//   对齐并置 turnActive=true → 同轮 turn_started 的 startsNewTurn 三分支全不命中
//   → 摘卡被整体跳过 → 上一轮卡当运行中轮 footer 同屏。注意与任务书表述的偏差：
//   delta 不置 turnActive（只置 ordinal+1 与 live），turnActive 需由 turn_status /
//   turn_phase 置位——以代码实况为准。修复：turn_started 摘卡无条件化，统一走
//   stripLiveCompletionNotices(fresh.items, true)（与 hydration 面同一函数）。
// 竞态类 ×3（20261216 用户拍板口径）：H2 同路径 ×3 全过才算过。

import { initialState, reducer, turnWorkingFacesPresent, type Item, type State } from "../lib/useController";
import { withLiveTurnResult, withRunningChecks } from "../lib/completionResultState";
import type { TurnChanges, WireCompletionReceipt, WireCompletionSummary, WireEvent } from "../lib/types";

let passed = 0;
let failed = 0;

function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`);
    failed += 1;
    process.exitCode = 1;
  }
}

function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
    process.exitCode = 1;
  }
}

function completionNotices(s: State): Extract<Item, { kind: "notice" }>[] {
  return s.items.filter((item): item is Extract<Item, { kind: "notice" }> => item.kind === "notice" && item.variant === "completion");
}

function noticesPastLastUser(s: State): number {
  const lastUser = s.items.reduce((acc, it, index) => (it.kind === "user" ? index : acc), -1);
  return completionNotices(s).filter((n) => s.items.indexOf(n) > lastUser).length;
}

function submit(s: State, text: string, seq: number): State {
  return reducer(s, { type: "user", text, seq, submissionId: `s${seq}` });
}

const diff: TurnChanges = {
  id: "0:1", turn: 0, coverage: "partial",
  files: [{ path: "tmp/new.py", kind: "create", added: 119, removed: 6 }],
  added: 119, removed: 6, reasons: ["部分文件未纳入统计"],
};
const receipt: WireCompletionReceipt = { verdict: "partial", diff };
const liveSummary: WireCompletionSummary = {
  preset: "", verdict: "partial", mutations: 5,
  checks_passed: 0, checks_failed: 0, checks_suppressed: 0,
  review: "none", constraint_degraded: false,
};

console.log("\ntl2410 H1：reset 擦 turnActive + delta 在途（live 重建）+ completion_summary 不挂卡");

{
  // 事件序形态（用户报障同构）：回合进行中 reset（切 tab / 开新会话 dispatch
  // reset，同会话事件 gen 不变照常投递）→ 后端不知情，delta 尾流重建 live
  // 「工作中」面 → mid-turn completion_summary 到达。
  let s = submit(initialState, "round one", 0);
  s = reducer(s, { type: "event", e: { kind: "turn_started", turnId: "t1" } });
  s = reducer(s, { type: "reset" });
  eq(s.turnActive, false, "reset 擦 turnActive（H1 前提）");
  s = reducer(s, { type: "event", e: { kind: "text", text: "tail segment delta" } });
  eq(turnWorkingFacesPresent(s), true, "delta 在途重建 live → 「工作中」面在场");
  s = reducer(s, { type: "event", e: { kind: "completion_summary", turnId: "t1", completion: liveSummary } });
  eq(completionNotices(s).length, 0, "turnLive 面 completion_summary 不挂卡（同屏不可能）");
  eq(turnWorkingFacesPresent(s), true, "「工作中」面不受影响（dock 状态照常更新）");
  eq(s.completionSummary?.mutations, 5, "summary 状态仍更新（收口不误伤 dock 入口）");
}

console.log("\ntl2410 H1 直调形态枚举：withLiveTurnResult 生产调用方实参形态各测一条");

{
  // 生产调用方：completion_summary 入口 / turn_phase 入口 / withRunningChecks
  // （turn_phase checking 与 tool 事件两条）——汇合到同一门。实参形态矩阵：
  const live: Item = { kind: "assistant", id: "a:tx:0", text: "streaming", reasoning: "", streaming: true };

  // 形态 A：正常进行中（turnActive=true）——不挂卡。
  const a = withLiveTurnResult({ ...initialState, turnActive: true }, liveSummary);
  eq(completionNotices(a).length, 0, "形态 A turnActive=true：不挂卡（进行中）");

  // 形态 B：H1 修复面（turnActive=false + live 在途）——不挂卡。修复前红。
  const b = withLiveTurnResult({ ...initialState, turnActive: false, live: { id: "a1", text: "tail", reasoning: "", reasoningComplete: false }, items: [live] }, liveSummary);
  eq(completionNotices(b).length, 0, "形态 B turnActive=false + live!=undefined：不挂卡（H1）");

  // 形态 C：user optimistic 窗口（running=true + turnActive=false）——不挂卡。
  const c = withLiveTurnResult({ ...initialState, running: true, turnActive: false }, liveSummary);
  eq(completionNotices(c).length, 0, "形态 C running=true + turnActive=false：不挂卡（提交窗口）");

  // 形态 D（对偶护栏）：三信号全空的收尾态——迟到事件保持 turn_done 挂载语义。
  const d = withLiveTurnResult({ ...initialState, running: false, turnActive: false, live: undefined }, { ...liveSummary, receipt });
  eq(completionNotices(d).length, 1, "形态 D 三信号全空：收尾迟到事件照常挂卡（turn_done 语义保留）");

  // withRunningChecks 同门（tool 事件路径）：live 面形态不挂卡，收尾态不摘卡。
  const tool: Item = { kind: "tool", id: "c1", name: "exec_command", args: '{"command":"go test ./..."}', readOnly: false, status: "running", verifying: true };
  const liveChecks = withRunningChecks({ ...initialState, running: true, turnActive: false, live: { id: "a1", text: "", reasoning: "", reasoningComplete: false }, items: [tool], completionSummary: { ...liveSummary, checking: true } });
  eq(completionNotices(liveChecks).length, 0, "withRunningChecks live 面：不挂卡（同源判定）");
  eq(liveChecks.completionSummary?.liveChecks?.length, 1, "withRunningChecks liveChecks 照常进入状态");
}

console.log("\ntl2410 H2：turn_done 挂卡 → 续段 delta 先行 → 对齐事件置 turnActive → 同轮 turn_started 必摘卡（竞态 ×3）");

// H2 竞态类 ×3：同一事件路径跑三遍全过（20261216 用户拍板口径）。
for (let round = 1; round <= 3; round++) {
  let s = submit(initialState, "round one", 0);
  s = reducer(s, { type: "event", e: { kind: "turn_started", turnId: "t1" } });
  s = reducer(s, { type: "event", e: { kind: "turn_done", turnId: "t1", checkpointTurn: 0, receipt } });
  eq(completionNotices(s).length, 1, `×${round} turn_done 正常挂卡（合法基线）`);
  s = reducer(s, { type: "event", e: { kind: "text", text: "trailing segment" } });
  eq(s.assistantSegmentOrdinal > 0, true, `×${round} 续段 delta 先行把 ordinal 抬过 0（turn_done 归零失效）`);
  s = reducer(s, { type: "event", e: { kind: "turn_status", status: "queued", turnId: "t2" } });
  eq(s.turnActive && s.activeTurnId === "t2", true, `×${round} turn_status queued 对齐 activeTurnId 并置 turnActive`);
  s = reducer(s, { type: "event", e: { kind: "turn_started", turnId: "t2" } });
  eq(s.running || s.turnActive, true, `×${round} 新轮运行中`);
  eq(completionNotices(s).length, 0, `×${round} 同轮 turn_started 三分支全不命中时仍摘卡（修复前红）`);
}

{
  // H2 变体（turn_phase 形态，无 turnId 的续段帧）：turn_done 挂卡 → delta 先行
  // （ordinal 0→1）→ turn_phase 置 turnActive（activeTurnId 已被 turn_done 置空，
  // 守卫不拦）→ turn_started 不带 turnId → startsNewTurn 三分支全不命中 → 必摘卡。
  let s = submit(initialState, "round one", 0);
  s = reducer(s, { type: "event", e: { kind: "turn_started", turnId: "t1" } });
  s = reducer(s, { type: "event", e: { kind: "turn_done", turnId: "t1", checkpointTurn: 0, receipt } });
  eq(completionNotices(s).length, 1, "变体 turn_done 正常挂卡");
  s = reducer(s, { type: "event", e: { kind: "text", text: "trailing segment" } });
  s = reducer(s, { type: "event", e: { kind: "turn_phase", phase: "working" } });
  s = reducer(s, { type: "event", e: { kind: "turn_started" } });
  eq(s.turnActive, true, "变体 turn_started 后轮运行中");
  eq(completionNotices(s).length, 0, "变体（turn_phase + 无 turnId turn_started）摘卡");
}

console.log("\ntl2410 出口统一豁免钉：exit_plan_mode 审批开启时 turn_done 挂卡保留");

{
  // 出口统一 strip 的既有语义豁免（破坏即红对偶：删豁免分支 → delta 出口把
  // plan-gate 卡摘掉 → 红）。turn_done 在 exit_plan_mode 审批开启时保留挂卡
  // 是 turn_done case 的既有行为（「Plan approval can arrive before
  // turn_done...Keep that gate visible」），出口收口不得回退它。
  let s = submit(initialState, "plan turn", 0);
  s = reducer(s, { type: "event", e: { kind: "turn_started", turnId: "t1" } });
  s = reducer(s, { type: "event", e: { kind: "approval_request", turnId: "t1", itemId: "ap-1", approval: { id: "ap-1", tool: "exit_plan_mode", subject: "plan" } } });
  s = reducer(s, { type: "event", e: { kind: "turn_done", turnId: "t1", checkpointTurn: 0, receipt } });
  eq(completionNotices(s).length, 1, "plan-gate turn_done 照常挂卡（既有语义）");
  eq(s.approval?.tool === "exit_plan_mode", true, "审批门保留在场");
  s = reducer(s, { type: "event", e: { kind: "text", text: "delta during plan approval" } });
  eq(completionNotices(s).length, 1, "审批开启期间 delta 出口豁免不摘 plan-gate 卡（删豁免分支即红）");
}

console.log("\ntl2410 同屏不可能性：wire 事件池随机洗牌 ×200 序不变式");

{
  // 性质测试：任意事件序下，「工作中」面在场时最后一个 user 分界之后不得有
  // completion 卡（「工作中」与「本轮结果」互斥）。事件池含两轮生命周期与乱序
  // 注入（delta 先行 / summary 先行 / 双 started / 双 done）；每步断言不变式。
  // （reset 是 action 非 wire event，其 H1 形态已由上方独立红证钉住，不入池。）
  const pool: { type: "event"; e: WireEvent }[] = [
    { type: "event", e: { kind: "text", text: "delta" } },
    { type: "event", e: { kind: "reasoning", reasoning: "thinking" } },
    { type: "event", e: { kind: "completion_summary", turnId: "t1", completion: liveSummary } },
    { type: "event", e: { kind: "completion_summary", turnId: "t2", completion: liveSummary } },
    { type: "event", e: { kind: "turn_phase", turnId: "t1", phase: "checking" } },
    { type: "event", e: { kind: "turn_status", status: "queued", turnId: "t2" } },
    { type: "event", e: { kind: "turn_started", turnId: "t1" } },
    { type: "event", e: { kind: "turn_started", turnId: "t2" } },
    { type: "event", e: { kind: "turn_started" } },
    { type: "event", e: { kind: "turn_done", turnId: "t1", checkpointTurn: 0, receipt } },
    { type: "event", e: { kind: "turn_done", turnId: "t2", checkpointTurn: 1, receipt } },
  ];
  let violations = 0;
  let sequences = 0;
  // 确定性洗牌（mulberry32），避免 PRNG 实现差异导致 flaky。
  const rand = (seed: number) => () => {
    seed |= 0; seed = (seed + 0x6d2b79f5) | 0;
    let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
  for (let seed = 1; seed <= 200; seed++) {
    const shuffle = pool.slice();
    const next = rand(seed * 7919);
    for (let i = shuffle.length - 1; i > 0; i--) {
      const j = Math.floor(next() * (i + 1));
      [shuffle[i], shuffle[j]] = [shuffle[j], shuffle[i]];
    }
    let s = submit(initialState, "round one", 0);
    for (const a of shuffle) {
      s = reducer(s, a);
      sequences += 1;
      if (turnWorkingFacesPresent(s) && noticesPastLastUser(s) > 0) violations += 1;
    }
  }
  eq(violations, 0, `200 序 × ${sequences / 200} 步全序不变式：turnLive 面无本轮结果卡（violations=0）`);
}

console.log(`\ntl2410 completion gate race: ${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
