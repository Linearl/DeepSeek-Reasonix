// Run: npx tsx src/__tests__/tl2016-restart-turn-boundary.test.ts
//
// tl2016: restart_update 重启后「回合边界混渲染」——重启前回合尾部与重启后
// 新内容渲染在同一个回合里，切 tab 才恢复。
//
// 机理（tl2016 排查结论）：磁盘边界在 tl1585 排队机制下是正确的（重启只在
// 回合干净终结+落盘后的边界触发）；病在前端首绘竞态——resume 通报行
// （emitBackendSubmittedUserInput 的 user_input 广播）先于启动 hydrate 页面
// 落到表面时，hydratedHistoryApplyMode 对「有行无史底、回合未 active」的
// 表面判 "replace"，history_replace 整表替换把 announce 行抹掉；resume 回合
// 随后流式的行没有 user 行可分组（buildTurnGroups 只认 user 行），并入重启
// 前回合的视觉组。修复（F1）：无史底有行 → 判 "rebase"，live 尾保留
// （task 316 稳定 id 并集）+ tl1902 同文折孪生（晚到页面已含落盘行也不双显）。
//
// 两形态 fixture（任务书验收③）：autopilot 形态=goal resume 文案
// （tabs.go maybeResumeAutopilotTab），长回合中途重启形态=roster resume 文案
// （autonomous_update_resume.go resumeRosterSession）——两者在前端汇入同一条
// user_input 通道与同一个 apply-mode 判定，fixture 按文案区分逐形态钉。

import { buildTurnGroups } from "../lib/transcriptGrouping";
import { hydratedHistoryApplyMode } from "../lib/hydrateHistoryApply";
import { initialState, reducer } from "../lib/useController";
import type { Item, State } from "../lib/useController";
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
    process.exitCode = 1;
  }
}

function ev(e: Record<string, unknown>): { type: "event"; e: WireEvent } {
  return { type: "event", e: { turnId: "t1", ...e } as unknown as WireEvent };
}

function userRows(s: State): Array<Extract<Item, { kind: "user" }>> {
  return s.items.filter((it): it is Extract<Item, { kind: "user" }> => it.kind === "user");
}

// 两形态的注入文案（与后端 production 文案逐字一致）：
// autopilot 形态 —— tabs.go autopilotResumePrompt；
// 长回合 roster 形态 —— autonomous_update_resume.go autonomousUpdateResumePrompt
// （+版本后缀变体，tl1615 ②）。
const AUTOPILOT_RESUME_PROMPT = "The process restarted while this autopilot goal was running. Continue it from where it stopped; do not restate the plan or wait for input.";
const ROSTER_RESUME_PROMPT = "The app updated and restarted itself while this autopilot session was working. Continue from where it stopped; do not restate the plan or wait for input. The app now runs version v1.38.3.";

// 启动 hydrate 页面 fixture：重启前最后若干回合（含 user 行 id h<turn>-<n>
// 的历史命名系）——announce 行的 u<seq> 活行 id 与之永不碰撞（tl1712）。
function restartTailPage(): Item[] {
  return [
    { kind: "user", id: "h84-1", text: "重启前第 84 回合输入" } as Item,
    { kind: "assistant", id: "h84-2", text: "重启前第 84 回合回复" } as Item,
    { kind: "user", id: "h85-1", text: "重启前第 85 回合输入" } as Item,
    { kind: "assistant", id: "h85-2", text: "重启前第 85 回合回复" } as Item,
    { kind: "user", id: "h86-1", text: "重启前第 86 回合输入（旧回合尾部）" } as Item,
    { kind: "assistant", id: "h86-2", text: "重启前第 86 回合回复（旧回合尾部）" } as Item,
  ];
}

// apply-mode 判据的表面 fixture：HydrateLiveState.items 只声明 kind/streaming/
// status 三个判据字段，announce 行的 id/text 为可读性保留（断言面收窄投影）。
function announceSurface(text: string, id: string): { items: ReadonlyArray<{ kind: string }>; historyPrefixCount: number } {
  return {
    items: [{ kind: "user", id, text }] as unknown as ReadonlyArray<{ kind: string }>,
    historyPrefixCount: 0,
  };
}

console.log("\ntl2016 restart 回合边界（announce 行 × 启动 hydrate 竞态）");

// ── 1. apply-mode：无史底有行 → rebase（修前 replace，抹行即红）──────────────
{
  const mode = hydratedHistoryApplyMode;
  // 形态A：autopilot resume announce 先落、启动页面后到（回合未 active——
  // turn_started 尚未到达的窗口，现场 mode=replace 的形态）。
  ok(
    mode(false, true, false, announceSurface(AUTOPILOT_RESUME_PROMPT, "u1"), { items: restartTailPage(), revision: 12 }) === "rebase",
    "tl2016 形态A（autopilot announce 先于启动页）：无史底有行必须 rebase 保留 announce 行（修前 replace 抹行）",
  );
  // 形态B：长回合中途重启的 roster resume announce 同型。
  ok(
    mode(false, true, false, announceSurface(ROSTER_RESUME_PROMPT, "u2"), { items: restartTailPage(), revision: 12 }) === "rebase",
    "tl2016 形态B（长回合 roster announce）：同判 rebase（两形态同机制各钉）",
  );
  // 对照（既有行为不得回归）：空表面照旧 replace。
  ok(mode(false, true, false, { items: [] }, { items: restartTailPage(), revision: 12 }) === "replace", "对照：空表面照旧 replace（既有行为零漂移）");
  // 对照：已有史底的驻留页照旧走原 replace/skip 判定（prefix>0 不进新分支）。
  ok(
    mode(false, true, false, { items: restartTailPage(), historyPrefixCount: 6, historyRevision: 12 }, { items: restartTailPage(), revision: 12 }) === "replace",
    "对照：有史底驻留页照旧 replace（新分支只管无史底行）",
  );
  // 对照：stale 驻留页 skip 保留（防 Retry/clear 回滚的原判据在前）。
  ok(
    mode(false, true, false, { items: [{ kind: "user" }] as unknown as ReadonlyArray<{ kind: string }>, historyPrefixCount: 1, historyRevision: 12 }, { items: [], revision: 12 }) === "skip",
    "对照：stale 驻留页 skip 判据仍在前（tl1705 语义不变）",
  );
  // 对照（判据收紧钉）：prefix 未经统计但页面指纹在（historyRevision/digest 落地
  // =有史底，hydrate-history-apply 的 liveIdle 形态）→ 照旧 replace，绝不误进
  // rebase 分支把驻留页判成无史底。
  ok(
    mode(false, true, false, { items: restartTailPage(), historyRevision: 10, historyDigest: "rev-10" }, { items: restartTailPage(), revision: 11, digest: "rev-11" }) === "replace",
    "对照：带页面指纹的驻留页（prefix 未统计）照旧 replace（判据=prefix 与指纹双缺才 rebase）",
  );
}

// ── 2. reducer 端到端：announce 行穿过 rebase 活在页面上（无切 tab 自愈）─────
{
  // 现场时序：announce（user_input 广播）→ 启动 hydrate 页面（rebase 落地）。
  let s = reducer(initialState, ev({ kind: "user_input", text: AUTOPILOT_RESUME_PROMPT }));
  ok(userRows(s).length === 1, "announce 行先落表面（getOrCreateState 吸收早到事件）");
  s = reducer(s, { type: "history_rebase", items: restartTailPage(), startTurn: 79, totalTurns: 86, hasOlder: true, revision: 12 });
  const rows = userRows(s);
  ok(
    rows.some((r) => r.text === AUTOPILOT_RESUME_PROMPT),
    "announce 行穿过启动页活下来（修前 history_replace 抹行=混渲染根因）",
  );
  ok(s.historyPrefixCount === restartTailPage().length, "页面落为史底前缀（live 尾独立在外）");

  // ── 3. 新回合分组断言（任务书验收①「重启后新内容渲染在新回合」）────────────
  const groups = buildTurnGroups(s.items);
  const last = groups[groups.length - 1];
  const lastUser = last?.userItem;
  ok(
    lastUser?.kind === "user" && lastUser.text === AUTOPILOT_RESUME_PROMPT,
    "最后回合组以 announce 行为界（重启后新内容有独立分组锚）",
  );
  ok(
    (last?.startIdx ?? 0) >= restartTailPage().length,
    "新组起点在页面前缀之后（不与重启前回合同组）",
  );

  // resume 回合流式行落在 announce 行之后、仍在同一新组内（不并入旧回合）。
  // turn_started 预创建 assistant 气泡（useController case "turn_started"）。
  s = reducer(s, ev({ kind: "turn_started", turnId: "t87", turnStartedAt: Date.now() }));
  const groupsAfterStream = buildTurnGroups(s.items);
  ok(
    groupsAfterStream.length === groups.length,
    "resume 回合流式行不产生也不并入别的分组锚（仍在 announce 新组内）",
  );
}

// ── 4. 双胞胎不双显：晚到页面已含同文落盘行 → 恰一行 ─────────────────────────
{
  // 时序变体：announce 落表面后，页面才取到（此时 resume 提示已落盘进页）。
  let s = reducer(initialState, ev({ kind: "user_input", text: ROSTER_RESUME_PROMPT }));
  const latePage = [...restartTailPage(), { kind: "user", id: "h87-1", text: ROSTER_RESUME_PROMPT } as Item, { kind: "assistant", id: "h87-2", text: "resume 回合回复（已落盘）" } as Item];
  s = reducer(s, { type: "history_rebase", items: latePage, startTurn: 79, totalTurns: 87, hasOlder: false, revision: 13 });
  const twins = userRows(s).filter((r) => r.text === ROSTER_RESUME_PROMPT);
  ok(twins.length === 1, "晚到页面已含同文落盘行时恰一行（tl1902 userLiveRowPageTwin 折孪生，修前双显面）");
  ok(s.items.length === latePage.length, "折孪生后行数=页面行数（live 活行无残留）");
}

process.stdout.write(`\ntl2016: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exitCode = 1;
