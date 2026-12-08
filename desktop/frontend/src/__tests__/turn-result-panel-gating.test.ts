// Run: tsx src/__tests__/turn-result-panel-gating.test.ts
// 任务522 回归钉：「本轮结果」面板（notice variant "completion"）只允许在
// 轮次结束后出现——进行中不出（completion_summary / verifying / 运行中检查）、
// 自动续轮开新轮时上一轮面板必须摘掉、结束后正常出现、关闭态零行为。
// tl2102 回归钉：hydration 旁路同判——mid-turn partial summary 持久化进
// history notice 后，切 tab 全量重建（history_replace）/ 切回 rebase /
// 首页 prepend / remote history 重建都不得直出卡；「卡跟着自己的轮走」
// （上一轮已收尾卡在边界之前，新轮进行中重建仍保留）。

import { applyLabFlags } from "../lib/labFlags";
import { historyMessagesToItems, initialState, reducer, type Item, type State } from "../lib/useController";
import { withLiveTurnResult, withRunningChecks } from "../lib/completionResultState";
import type { HistoryMessage, TurnChanges, WireCompletionReceipt, WireCompletionSummary } from "../lib/types";

let passed = 0;
let failed = 0;

function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`);
    failed += 1;
  }
}

function completionNotices(s: State): Extract<Item, { kind: "notice" }>[] {
  return s.items.filter((item): item is Extract<Item, { kind: "notice" }> => item.kind === "notice" && item.variant === "completion");
}

const diff: TurnChanges = {
  id: "0:1", turn: 0, coverage: "partial",
  files: [{ path: "tmp/new521_crash.py", kind: "create", added: 259, removed: 0 }],
  added: 259, removed: 0, reasons: ["部分文件未纳入统计"],
};
const receipt: WireCompletionReceipt = { verdict: "partial", diff };
const liveSummary: WireCompletionSummary = {
  preset: "", verdict: "continue", mutations: 3,
  checks_passed: 0, checks_failed: 0, checks_suppressed: 0,
  review: "none", constraint_degraded: false,
};

function submit(s: State, text: string, seq: number): State {
  return reducer(s, { type: "user", text, seq, submissionId: `s${seq}` });
}

console.log("\n任务522：轮次未结束不出「本轮结果」面板");

{
  // 触发条件 A：上一轮面板在自动续轮（无新 user 气泡）开始时必须摘掉。
  let s = submit(initialState, "round one", 0);
  s = reducer(s, { type: "event", e: { kind: "turn_started", turnId: "t1" } });
  s = reducer(s, { type: "event", e: { kind: "completion_summary", turnId: "t1", completion: liveSummary } });
  eq(completionNotices(s).length, 0, "进行中收到 completion_summary 不出面板");
  eq(s.completionSummary?.mutations, 3, "进行中 completion_summary 仍更新状态（dock 入口不受影响）");

  s = reducer(s, { type: "event", e: { kind: "turn_done", turnId: "t1", checkpointTurn: 0, receipt } });
  eq(completionNotices(s).length, 1, "turn_done 后正常出现面板");
  eq(s.completionSummary?.receipt?.diff?.files.length, 1, "turn_done 面板携带 receipt 差异统计");

  // 自动续轮：无新 user 气泡直接开下一轮（readiness 重试 / inbox followup 等）。
  s = reducer(s, { type: "event", e: { kind: "turn_started", turnId: "t2" } });
  eq(completionNotices(s).length, 0, "新轮次开始即摘掉上一轮面板（工作中不与「本轮结果」同屏）");
  eq(s.completionSummary, undefined, "新轮次清空 summary 状态");

  s = reducer(s, { type: "event", e: { kind: "completion_summary", turnId: "t2", completion: liveSummary } });
  eq(completionNotices(s).length, 0, "续轮进行中 completion_summary 仍不出面板");
  s = reducer(s, { type: "event", e: { kind: "turn_phase", turnId: "t2", phase: "verifying" } });
  eq(completionNotices(s).length, 0, "进行中 verifying 阶段不出面板");
  eq(s.completionSummary?.checking, true, "verifying 阶段检查态照常进入状态");
  s = reducer(s, { type: "event", e: { kind: "turn_done", turnId: "t2", checkpointTurn: 1, receipt } });
  eq(completionNotices(s).length, 1, "续轮结束后面板再次出现");
}

{
  // withRunningChecks：进行中不挂面板，且摘掉遗留面板；收尾后不摘。
  const mounted = withLiveTurnResult({ ...initialState, turnActive: false }, { ...liveSummary, receipt });
  eq(completionNotices(mounted).length, 1, "withLiveTurnResult 收尾后（迟到事件）保持 turn_done 挂载语义");
  const tool: Item = { kind: "tool", id: "c1", name: "exec_command", args: '{"command":"go test ./..."}', readOnly: false, status: "running", verifying: true };
  const live = withRunningChecks({ ...mounted, turnActive: true, completionSummary: { ...liveSummary, receipt, checking: true } });
  eq(completionNotices(live).length, 0, "withRunningChecks 进行中摘掉遗留面板");
  eq(live.completionSummary?.checking, false, "withRunningChecks 无运行中工具时检查态归零（状态仍更新）");
  const settled = withRunningChecks({ ...mounted, turnActive: false });
  eq(completionNotices(settled).length, 1, "收尾后迟到的检查事件不摘面板");
  const withTools = withRunningChecks({ ...mounted, turnActive: true, items: [tool] });
  eq(completionNotices(withTools).length, 0, "有运行中检查工具时进行中同样不出面板");
  eq(withTools.completionSummary?.liveChecks?.length, 1, "运行中检查照常进入 liveChecks");
}

{
  // 关闭态零行为：completionSummary lab 关闭时不挂任何面板，状态仍更新。
  applyLabFlags({ completionSummary: false });
  try {
    let s = submit(initialState, "round one", 0);
    s = reducer(s, { type: "event", e: { kind: "turn_started", turnId: "t1" } });
    s = reducer(s, { type: "event", e: { kind: "completion_summary", turnId: "t1", completion: liveSummary } });
    s = reducer(s, { type: "event", e: { kind: "turn_done", turnId: "t1", checkpointTurn: 0, receipt } });
    eq(completionNotices(s).length, 0, "关闭态 turn_done 不出面板");
    eq(s.completionSummary?.receipt?.diff?.files.length, 1, "关闭态状态仍更新（dock/CLI 回执不受影响）");
    s = reducer(s, { type: "event", e: { kind: "turn_started", turnId: "t2" } });
    eq(completionNotices(s).length, 0, "关闭态新轮次无面板可摘、无副作用");
  } finally {
    applyLabFlags({});
  }
}

console.log("\ntl2102：hydration 旁路同判（回合进行中重建不出卡，收尾卡照常）");

// mid-turn partial summary 的持久化形态：notice role + completionSummary/receipt
// 已写进 session 文件，页（re）build 经 historicalResultNotice 会挂卡——
// 门必须在状态边界（turnActive）收口。
const persistedPartialPage: HistoryMessage[] = [
  { role: "user", content: "round one" },
  { role: "assistant", content: "working on it" },
  { role: "notice", content: "", turnId: "t1", completionSummary: liveSummary, completionReceipt: receipt },
];

function hydrateReplacePage(s: State, messages: HistoryMessage[]): State {
  const page = historyMessagesToItems(messages, "h0-", 0);
  return reducer(s, { type: "history_replace", items: page.items, startTurn: 0, totalTurns: 1, hasOlder: false });
}

{
  // 场景①：bash 长跑 / reasoning 流式中切 tab 全量重建（tl2102 截图现场）。
  let s = submit(initialState, "round one", 0);
  s = reducer(s, { type: "event", e: { kind: "turn_started", turnId: "t1" } });
  s = hydrateReplacePage(s, persistedPartialPage);
  eq(completionNotices(s).length, 0, "回合进行中切 tab 全量重建（history_replace）不出卡");
  eq(s.turnActive, true, "重建不打断进行中轮次状态");
  // 验收②：回合结束后 turn_done 照常挂完整卡。
  s = reducer(s, { type: "event", e: { kind: "turn_done", turnId: "t1", checkpointTurn: 0, receipt } });
  eq(completionNotices(s).length, 1, "回合结束后 turn_done 照常挂卡");
  eq(s.completionSummary?.receipt?.diff?.files.length, 1, "turn_done 卡携带完整统计");
}

{
  // 场景②：切回 rebase（tl1636 漂移主通道）与后台 replay reconcile 同形态。
  let s = submit(initialState, "round one", 0);
  s = reducer(s, { type: "event", e: { kind: "turn_started", turnId: "t1" } });
  const page = historyMessagesToItems(persistedPartialPage, "h0-", 0);
  s = reducer(s, { type: "history_rebase", items: page.items, startTurn: 0, totalTurns: 1, hasOlder: false });
  eq(completionNotices(s).length, 0, "回合进行中切回 rebase 不出卡");
  // 场景③：首页 prepend（首页落在回合进行中）同判。
  s = reducer(s, { type: "history_prepend", items: page.items, removeIds: [], startTurn: 0, totalTurns: 1, hasOlder: false });
  eq(completionNotices(s).length, 0, "回合进行中首页 prepend 不直出卡");
  // 场景④：remote history 重建同判。
  s = reducer(s, { type: "history", messages: persistedPartialPage, remote: true });
  eq(completionNotices(s).length, 0, "回合进行中 remote history 重建不出卡");
}

{
  // 场景⑤（对偶护栏）：收尾回合的历史卡在非进行中重建照常挂载——门不得过度收窄。
  let s = hydrateReplacePage(initialState, persistedPartialPage);
  eq(completionNotices(s).length, 1, "turnActive=false 的重建照常挂历史卡");
}

{
  // 场景⑥（tl1636 共用判定）：上一轮已收尾卡在边界之前，新轮进行中重建保留；
  // 页尾当前轮 partial 卡（边界之后）被摘——「卡跟着自己的轮走」，非一刀切。
  const settledThenLive: HistoryMessage[] = [
    { role: "user", content: "round one" },
    { role: "notice", content: "", turnId: "t1", completionSummary: liveSummary, completionReceipt: receipt },
    { role: "user", content: "round two" },
    { role: "notice", content: "", turnId: "t2", completionSummary: liveSummary, completionReceipt: receipt },
  ];
  let s = submit(initialState, "round one", 0);
  s = reducer(s, { type: "event", e: { kind: "turn_started", turnId: "t1" } });
  s = reducer(s, { type: "event", e: { kind: "turn_done", turnId: "t1", checkpointTurn: 0, receipt } });
  s = submit(s, "round two", 2);
  s = reducer(s, { type: "event", e: { kind: "turn_started", turnId: "t2" } });
  s = hydrateReplacePage(s, settledThenLive);
  eq(completionNotices(s).length, 1, "新轮进行中重建：上一轮收尾卡保留（边界之前）");
  eq(s.items.findIndex((item) => item.kind === "notice" && item.variant === "completion") < s.items.findIndex((item) => item.kind === "user" && item.text === "round two"), true, "保留的卡位于上一轮块尾（新轮 user 分界之前）");
}

console.log(`\nturn-result panel gating: ${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
