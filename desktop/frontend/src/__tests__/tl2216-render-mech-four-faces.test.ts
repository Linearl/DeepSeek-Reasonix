// Run: tsx src/__tests__/tl2216-render-mech-four-faces.test.ts
//
// tl2216 渲染层机制统一修复——四面各一「破坏即红」守护（承接 tl2215 A/B 双线
// 调研结论）。族谱 tl1739→1802→1902→1970 四代全修在消费端补偿层，投递活性契约
// 本体 + 重放重灌跨路径不变量从未被修；本件统一修 + 各面一条「样本只有该机制能
// 拦」的对偶用例（拆掉修复即红，装回即绿）。
//
// 四面 → 机制 → 本文件钉法：
//   A 重复渲染（G2+G4）：reset→history_replace 落页含同文 user 行→重放重灌该轮
//     user_input。旧=K7 对不带 inboxItemId 的页面行永不命中→物化第二条 u<seq>。
//     钉：user 行恰 1。拆 G4（replayUserPageTwin）+拆 G2（游标回拨）任一即红。
//   B 顺序错乱（G5）：open-topic reset（turnActive=false）→history_replace 落页含
//     进行中轮 mid-turn partial 结果卡。旧=strip 读 reset 残值 turnActive=false→
//     no-op→卡落屏。钉：卡不落屏（被裁）。拆 G5 即红。
//   C 流式缺失（P0-1 gap-stuck）：投影器 gap 队列滞留超阈（G-04 死锁形态）。
//     旧=永久静默（fence/水位线/守卫全在到达之后，无事件可裁）。钉：checkDeliveryStall
//     触发 pull 自愈回调。拆 P0-1 即红。
//   D 漏渲染（P0-1 ledger-ahead-stalled）：账本 latest 前进 ∧ 前端游标停滞超阈。
//     旧=push 链死后无人知（20261214 face1/face4 的 G1 投影）。钉：触发 pull 自愈
//     （自动化「关 tab 重开」恢复表面）。拆 P0-1 即红。

import assert from "node:assert/strict";
import { initialState, reducer, type Item, type State } from "../lib/useController";
import { replayUserPageTwin } from "../lib/surfaceAdmission";
import { stripLiveCompletionNotices as stripFromCompletion } from "../lib/completionResultState";
import { TurnEventProjector, __setDeliveryStallThresholdsForTest, GAP_STALL_MS, DELIVERY_STALL_MS } from "../lib/turnEventProjection";
import type { WireEvent, WireCompletionSummary } from "../lib/types";

let passed = 0;
let failed = 0;
function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`); failed += 1; process.exitCode = 1; }
}
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; process.exitCode = 1; }
}
const userRows = (s: State): Extract<Item, { kind: "user" }>[] => s.items.filter((i): i is Extract<Item, { kind: "user" }> => i.kind === "user");
const completionCards = (s: State): Extract<Item, { kind: "notice" }>[] => s.items.filter((i): i is Extract<Item, { kind: "notice" }> => i.kind === "notice" && i.variant === "completion");

// 页面行（h*，不带 inboxItemId）——G4 的 K7 盲区形态。
const pageUser = (text: string): Extract<Item, { kind: "user" }> => ({ kind: "user", id: "h5-1", text, historyTurn: 6 });

console.log("\ntl2216 face A：重复渲染（G2 游标不回拨 + G4 重放方向同文互认）");
{
  // reset → history_replace 落页（含同文 user 行，不带 inboxItemId）→ 重放重灌
  // 该轮 user_input（带原 inboxItemId）。
  let s: State = reducer(initialState, { type: "reset" });
  eq(userRows(s).length, 0, "reset 后表面为空");
  s = reducer(s, {
    type: "history_replace",
    items: [pageUser("What caused the outage?")],
    startTurn: 5, totalTurns: 20, hasOlder: false, revision: 7506, digest: "d1",
  });
  eq(userRows(s).length, 1, "history_replace 落页后 user 行恰 1（页面行）");

  // 重放方向：user_input 带原 inboxItemId 物化。G4 判定：页面尾邻同文即孪生，折叠。
  ok(replayUserPageTwin(s, "What caused the outage?", "inbox-item-1") === true,
    "G4 判定：页面尾邻同文 user 行 = 重放物化孪生（应折叠）");
  s = reducer(s, {
    type: "event",
    e: { kind: "user_input", turnId: "turn-ca1a1d77", text: "What caused the outage?", itemId: "inbox-item-1", seq: 452901 },
  });
  eq(userRows(s).length, 1, "重放物化被折叠——user 行仍恰 1（无第二条 u<seq>）");

  // 对偶（防误杀）：不同文 user_input 不折叠（重复 prompt/不同消息不误杀）。
  ok(replayUserPageTwin(s, "A different question?", "inbox-item-2") === false,
    "G4 对偶：页面尾邻不同文 → 不折叠（零份面不误杀）");
  s = reducer(s, {
    type: "event",
    e: { kind: "user_input", turnId: "turn-ca1a1d77", text: "A different question?", itemId: "inbox-item-2", seq: 452902 },
  });
  eq(userRows(s).length, 2, "不同文 user_input 照常物化（恰 2）");
}

console.log("\ntl2216 face B：顺序错乱（G5 strip 判定改权威信号）");
{
  // mid-turn partial 结果卡（carries checking/liveChecks 标记）。
  const partialSummary: WireCompletionSummary = {
    preset: "delivery", verdict: "incomplete", mutations: 1, checks_passed: 0,
    checks_failed: 0, checks_suppressed: 0, review: "", constraint_degraded: false,
    checking: true, liveChecks: [{ toolCallId: "t1", command: "npm test" }], turnId: "turn-live",
  };
  const partialCard: Item = { kind: "notice", id: "h5-9", level: "info", variant: "completion", action: "open_changes", title: "本轮结果", text: "partial", completionSummary: partialSummary };
  const pageItems: Item[] = [pageUser("Mid-turn question"), partialCard];

  // 旧形态：reset 后 turnActive=false → strip no-op → 卡落屏（顺序错乱=卡漂入）。
  // 但 G5 收紧：mid-turn partial 卡无条件裁（标记随卡存活），不论 turnLive。
  const strippedAfterReset = stripFromCompletion(pageItems, false);
  eq(strippedAfterReset.length, 1, "G5：reset 后（turnLive=false）mid-turn partial 卡仍被裁（不再直出）");
  ok(!strippedAfterReset.some((i) => i.kind === "notice" && i.variant === "completion"),
    "G5：mid-turn partial 卡不落屏（顺序错乱主因消除）");

  // turnLive=true 时同样裁（原有 tl2102 语义保持）。
  const strippedLive = stripFromCompletion(pageItems, true);
  eq(strippedLive.length, 1, "G5：turnLive=true 时 mid-turn partial 卡裁（tl2102 语义保持）");

  // 对偶（防误杀）：已结算轮的卡（非 partial、无 checking）在 turnLive=false 时保留。
  const settledSummary: WireCompletionSummary = {
    preset: "delivery", verdict: "complete", mutations: 2, checks_passed: 1,
    checks_failed: 0, checks_suppressed: 0, review: "ok", constraint_degraded: false, turnId: "turn-done",
  };
  const settledCard: Item = { kind: "notice", id: "h5-10", level: "info", variant: "completion", action: "open_changes", title: "本轮结果", text: "done", completionSummary: settledSummary };
  const settledPage: Item[] = [pageUser("Settled question"), settledCard];
  const settledKept = stripFromCompletion(settledPage, false);
  eq(settledKept.length, 2, "G5 对偶：已结算轮的非 partial 卡在 turnLive=false 时保留（不误杀）");

  // 对偶：卡位于 user 分界之前（上一轮块）恒保留（tl1636「卡跟自己的轮走」）。
  const prevTurn: Item[] = [settledCard, pageUser("Next turn question")];
  eq(stripFromCompletion(prevTurn, true).length, 2, "G5 对偶：user 分界之前的卡恒保留（tl1636）");
}

console.log("\ntl2216 face C+D：流式缺失/漏渲染（P0-1 投递活性对账 → pull 自愈）");
{
  // 投影器需要 binding 才能构造 gap 形态；用最小 stub。
  __setDeliveryStallThresholdsForTest(50, 50);

  // ---- face C：gap 滞留（G-04 死锁形态）→ checkDeliveryStall 触发自愈 ----
  const heals: { tabId: string; reason: string }[] = [];
  const pC = new TurnEventProjector();
  pC.onDeliveryStall((tabId, reason) => heals.push({ tabId, reason }));
  pC.bind(() => {});
  // 观测到 latest=10，游标播种到 10；随后 acceptLive 收到 seq=20（缺口）→ 入 gap 队列。
  pC.observeRuntime("tab-c", "epoch-c", 10, 10, true);
  const acceptedC = pC.acceptLive("tab-c", { kind: "text", seq: 20, runtimeEpoch: "epoch-c" }, "epoch-c");
  eq(acceptedC, false, "face C：缺口事件不投递（入 gap 队列）");
  // 未到阈值：不触发。
  eq(pC.checkDeliveryStall("tab-c", Date.now()), undefined, "face C：阈值内不触发自愈");
  // 超阈值：触发 gap_repair_stuck 自愈。
  const reasonC = pC.checkDeliveryStall("tab-c", Date.now() + GAP_STALL_MS + 10);
  eq(reasonC, "gap_repair_stuck", "face C：gap 滞留超阈 → 判定为 gap_repair_stuck");
  eq(heals.length, 1, "face C：checkDeliveryStall 触发 pull 自愈回调恰 1 次");
  eq(heals[0].reason, "gap_repair_stuck", "face C：自愈回调携带 gap_repair_stuck 由");

  // ---- face D：账本前进 ∧ 前端游标停滞（G1 投递死）→ 自愈 ----
  const healsD: { tabId: string; reason: string }[] = [];
  const pD = new TurnEventProjector();
  pD.onDeliveryStall((tabId, reason) => healsD.push({ tabId, reason }));
  pD.bind(() => {});
  // 播种游标到 5；账本 latest 推进到 8（observeRuntime 触发 requestReplay，
  // 但 binding 为 noop/失败 → 游标不前进）。advancedAt 记录在播种时。
  pD.observeRuntime("tab-d", "epoch-d", 5, 5, true);
  // latest 前进到 8（但 surface 不消费——没有 acceptLive 推进游标）。
  pD.observeRuntime("tab-d", "epoch-d", 8, 5, true);
  eq(pD.checkDeliveryStall("tab-d", Date.now()), undefined, "face D：阈值内不触发");
  const reasonD = pD.checkDeliveryStall("tab-d", Date.now() + DELIVERY_STALL_MS + 10);
  eq(reasonD, "ledger_ahead_surface_stalled", "face D：账本前进∧前端停滞超阈 → ledger_ahead_surface_stalled");
  eq(healsD.length, 1, "face D：checkDeliveryStall 触发 pull 自愈（自动化「关 tab 重开」恢复表面）恰 1 次");

  // 幂等：同一 episode 不重复触发（checkDeliveryStall 重置节拍）。
  eq(pD.checkDeliveryStall("tab-d", Date.now() + DELIVERY_STALL_MS + 10), undefined,
    "P0-1 幂等：自愈后同 episode 不重复触发（节拍已重置）");
  void GAP_STALL_MS; void DELIVERY_STALL_MS;
}

console.log(`\ntl2216 render-mech four faces: ${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
