// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2256r4-identity-chain.test.ts
//
// tl2256 R4（切回运行中会话后主问题与同轮补充重复渲染——补齐两条消息身份链
// 并防同文误删）身份矩阵 + 恢复矩阵（状态数组面；实际 DOM 断言见
// tl2256r4-identity-chain-dom.test.tsx）。
//
// B1 桌面直发身份链：受理同一提交只分配一次 messageId（后端 mint-once，Go
// 侧单测钉住）；submissionId→messageId 经受理回执（turn_admitted）与受理帧
// （turn_started userMessage.id）两条通道回送原标签——乐观行补身份（更新
// 不追加）；历史先到时映射到达补执行一次合并；键=submissionId 精确相等，
// 失败/取消/重试/旧会话迟到回执不串线。
//
// B2 同轮补充身份链（reducer 面）：Steer 事件带 itemId+messageId；回执气泡
// 按队列项号补身份后再去重（不能因「已显示」直接返回）；水合 SteerRows
// （透传 messageId+code=steer，Go 侧钉住）先行时按身份去重。
//
// B3 统一判定顺序（三位置）：removeIds 前置过滤（duplicateLiveItemIds）、
// 助手签名二次判定（assistantLiveRowPageTwin 严格身份优先）、待确认早退
// （pendingUser===text 只对无 id 事件生效）——双侧 ID 一致只留权威行、双侧
// ID 不同绝不按正文折叠、仅缺身份走旧兼容。
//
// 破坏即红对偶（验收门槛 4 +「异 ID 不退回文本比较」门槛 2）：
//   ① 撤 turn_admitted/turn_started 的标签回送 → R4-B1 族红；
//   ② 撤 historyNoticeItems 的 messageId 透传 → R4-B2 历史先到族红；
//   ③ tagSteerNoticeMessageId 改 no-op → R4-B2 回执补身份族红；
//   ④ userLiveRowPageTwin 摘 !item.messageId 守卫 → 「异 ID 同文」族红
//     （诊断报告实证：退回文本比较 3/3 只剩 M1=漏显）。
//
// sidecar 红线：本文件只触及前端内存行与 wire 投影可选字段；transcript
// 身份/digest 口径零变化（agent 包 TestSteerMessageIDDigestInvariant 钉）。

import { duplicateLiveItemIds } from "../lib/hydrateHistoryApply";
import {
  assistantLiveRowPageTwin,
  assistantPageTwinGrowth,
  durableRowPageTwinByID,
  judgeDurableUserMessageArrival,
  pageMessageIdKinds,
  pageMessageIdSet,
  steerNoticeWithMessageIdRendered,
  surfaceRowFacts,
  MESSAGE_ROLE_NOTICE,
  MESSAGE_ROLE_USER,
  messageRoleRendered,
} from "../lib/surfaceAdmission";
import { historyMessagesToItems, initialState, reducer, STEER_NOTICE_PREFIX, type Item, type State } from "../lib/useController";
import { historyNoticeItems } from "../lib/controllerNotices";
import type { HistoryMessage, WireEvent } from "../lib/types";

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
function eqJSON(actual: unknown, expected: unknown, label: string) {
  const a = JSON.stringify(actual);
  const e = JSON.stringify(expected);
  if (a === e) { process.stdout.write(`  PASS  ${label}
`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}: expected ${e}, got ${a}
`); failed += 1; process.exitCode = 1; }
}
const userRows = (s: State): Extract<Item, { kind: "user" }>[] => s.items.filter((i): i is Extract<Item, { kind: "user" }> => i.kind === "user");
const noticeRows = (s: State): Extract<Item, { kind: "notice" }>[] => s.items.filter((i): i is Extract<Item, { kind: "notice" }> => i.kind === "notice");
const steerRows = (s: State): Extract<Item, { kind: "notice" }>[] => noticeRows(s).filter((i) => i.text.startsWith(STEER_NOTICE_PREFIX));

const PROMPT = "拉取 main 后把引用删除的三选一菜单做出来 @[clipboard.png](.reasonix/attachments/a.png) @[chart.png](.reasonix/attachments/b.png)";
// 历史稿：同一消息落盘后的显示形态（图片标记还原为裸路径，逐字与显示稿不同
// ——诊断报告 §三.2 现场条件，文本孪生因此失效，身份链是唯一判据）。
const PROMPT_PERSISTED = "拉取 main 后把引用删除的三选一菜单做出来 @.reasonix/attachments/a.png @.reasonix/attachments/b.png";
const STEER_TEXT = "补一张时序图佐证";
const MSG_MAIN = "01JZR4MAINAAAAAAAAAAAAAAAAAAA";
const MSG_STEER = "01JZR4STEERAAAAAAAAAAAAAAAAAAA";

function optimisticSend(s: State, seq: number, submissionId: string, text = PROMPT): State {
  return reducer(s, { type: "user", text, seq, submissionId } as never);
}
function turnAdmitted(s: State, submissionId: string, messageId?: string): State {
  return reducer(s, { type: "turn_admitted", turnId: "turn-r4", submissionId, messageId } as never);
}
function turnStartedFrame(s: State, submissionId: string, messageId: string | undefined): State {
  const e: Record<string, unknown> = { kind: "turn_started", turnId: "turn-r4", submissionId };
  if (messageId) e.userMessage = { id: messageId, role: "user", content: PROMPT };
  return reducer(s, { type: "event", e: e as unknown as WireEvent });
}
function pageUser(id: string, text: string, messageId?: string): Item {
  return { kind: "user", id, text, ...(messageId ? { messageId } : {}) } as Item;
}
function rebaseWith(items: Item[], revision = 2): never {
  return { type: "history_rebase", items, startTurn: 1, totalTurns: 3, hasOlder: false, revision } as never;
}
function prependWith(items: Item[], revision = 2): never {
  return { type: "history_prepend", items, removeIds: [], startTurn: 1, totalTurns: 3, hasOlder: false, revision } as never;
}
function replaceWith(items: Item[], revision = 2): never {
  return { type: "history_replace", items, startTurn: 1, totalTurns: 3, hasOlder: false, revision } as never;
}
function steerEvent(s: State, itemId: string, messageId: string | undefined): State {
  const e: Record<string, unknown> = { kind: "steer", text: STEER_TEXT, itemId, seq: 500 };
  if (messageId) e.messageId = messageId;
  return reducer(s, { type: "event", e: e as unknown as WireEvent });
}

// ── B1 桌面直发身份链 ────────────────────────────────────────────────────────

console.log("\nB1-1: 受理回执通道——乐观行补身份（更新不追加）");
{
  let s = optimisticSend(reducer(initialState, { type: "reset" }), 7, "sub-1");
  eq(userRows(s).length, 1, "乐观行上屏");
  eq(userRows(s)[0]?.messageId, undefined, "乐观行此时无 durable id（受理前形态）");
  s = turnAdmitted(s, "sub-1", MSG_MAIN);
  eq(userRows(s).length, 1, "回执到达后仍只有一行（更新临时行不再追加）");
  eq(userRows(s)[0]?.messageId, MSG_MAIN, "乐观行就地拿到 durable id");
  eq(userRows(s)[0]?.submissionId, "sub-1", "submissionId 保留（对账键不动）");
  s = turnAdmitted(s, "sub-1", MSG_MAIN);
  eq(userRows(s).length, 1, "重复回执幂等（同 submissionId 同 messageId 零变化）");
}

console.log("\nB1-2: 受理帧通道（turn_started userMessage.id）——第二身份回送路径");
{
  let s = optimisticSend(reducer(initialState, { type: "reset" }), 7, "sub-2");
  s = turnStartedFrame(s, "sub-2", MSG_MAIN);
  eq(userRows(s).length, 1, "帧通道同样只更新不追加");
  eq(userRows(s)[0]?.messageId, MSG_MAIN, "帧通道补上 durable id");
  // 两条通道幂等互备：回执先到、帧后到（或反之）零重复零漂移。
  s = turnAdmitted(s, "sub-2", MSG_MAIN);
  eq(userRows(s).length, 1, "回执+帧双通道到达仍单行");
}

console.log("\nB1-3: 历史先到——映射到达补执行一次合并（切回已重复的形态就地收敛）");
{
  let s = optimisticSend(reducer(initialState, { type: "reset" }), 7, "sub-3");
  // 历史页先落（含同一消息的水合行）：此时刻乐观行尚无 id——正是现场重复的
  // 成因。显示稿≠历史稿（附件写法漂移），文本孪生失效，重复成立。
  s = reducer(s, rebaseWith([pageUser("he:1", PROMPT_PERSISTED, MSG_MAIN)]));
  eq(userRows(s).length, 2, "修前形态：乐观行 + 水合行同屏两份（异文无共同键，切回=rebase 形态）");
  // 映射（受理回执）后到：补身份后立即折叠乐观行——补执行一次合并。
  s = turnAdmitted(s, "sub-3", MSG_MAIN);
  eq(userRows(s).length, 1, "映射到达补合并：只剩权威行（水合页面行）");
  eq(userRows(s)[0]?.id, "he:1", "保留的是页面权威行");
  eq(userRows(s)[0]?.messageId, MSG_MAIN, "权威行携带 durable id");
}

console.log("\nB1-4: 切回 rebase——已标签乐观行按身份折叠（现场报障路径主判据）");
{
  let s = optimisticSend(reducer(initialState, { type: "reset" }), 7, "sub-4");
  s = turnAdmitted(s, "sub-4", MSG_MAIN);
  // 切走→切回：历史页倒回，页内含同一消息（2 图主问题）；live 尾=乐观行。
  s = reducer(s, rebaseWith([
    pageUser("he:0", PROMPT, MSG_MAIN),
    { kind: "assistant", id: "he:1", text: "回答 A", reasoning: "", streaming: false, messageId: "01JZR4ANSWAAAAAAAAAAAAAAAAAAA" } as Item,
  ]));
  eq(userRows(s).length, 1, "rebase 后主问题单份（身份折叠，不退回文本比较）");
  eq(userRows(s)[0]?.id, "he:0", "权威面=页面行");
  // 页面行照常落位（rebase 折叠只动 live 尾，不动页行）。
  eq(s.items.filter((i) => i.kind === "assistant").length, 1, "页面助手行照常落位（折叠只动 live 尾）");
}

console.log("\nB1-5: 串线防护——不同 submissionId 的回执/旧会话迟到回执不落到当前行");
{
  let s = optimisticSend(reducer(initialState, { type: "reset" }), 7, "sub-5");
  s = turnAdmitted(s, "sub-OTHER", MSG_MAIN);
  eq(userRows(s)[0]?.messageId, undefined, "他人回执不标签（submissionId 精确相等才算同一次提交）");
  eq(userRows(s).length, 1, "串线回执不追加任何行");
  // 重发（重试）= 新 submissionId = 新行；旧提交的映射永不串到新提交。
  s = optimisticSend(s, 8, "sub-5-retry");
  s = turnAdmitted(s, "sub-5", MSG_MAIN);
  const rows = userRows(s);
  eq(rows.length, 2, "重试行保留（旧回执不吞新行）");
  eq(rows[0]?.messageId, MSG_MAIN, "旧行被自己的回执标签");
  eq(rows[1]?.messageId, undefined, "重试行不被旧提交的回执污染");
}

// ── B2 同轮补充身份链（reducer 面）─────────────────────────────────────────

console.log("\nB2-1: 回执先到——Steer 事件按队列项号补身份后再去重");
{
  let s = reducer(initialState, { type: "reset" });
  s = reducer(s, { type: "guidance_bubble", text: STEER_TEXT, inboxItemId: "item-1", createdAt: 1000 } as never);
  eq(steerRows(s).length, 1, "回执气泡上屏");
  eq(steerRows(s)[0]?.messageId, undefined, "回执气泡无 id（受理时落盘未发生）");
  s = steerEvent(s, "item-1", MSG_STEER);
  eq(steerRows(s).length, 1, "消费事件到达：不追加第二条 ↪");
  eq(steerRows(s)[0]?.messageId, MSG_STEER, "回执气泡被补身份（补身份后再去重，不是因已显示直接返回）");
  eq(steerRows(s)[0]?.inboxItemId, "item-1", "队列项号保留（R2 配对主键不动）");
}

console.log("\nB2-2: 历史先到——水合 steer 行（SteerRows 透传）在场，事件按身份去重");
{
  let s = reducer(initialState, { type: "reset" });
  const steerHistory: HistoryMessage = { role: "notice", content: `${STEER_NOTICE_PREFIX}${STEER_TEXT}`, code: "steer", messageId: MSG_STEER, createdAt: 900 };
  const { items } = historyMessagesToItems([steerHistory], "h0-", 0);
  eq((items[0] as Extract<Item, { kind: "notice" }>).messageId, MSG_STEER, "水合 notice 行透传 messageId（B2 前端半）");
  eq((items[0] as Extract<Item, { kind: "notice" }>).code, "steer", "水合 notice 行透传明确 steer 类型");
  // transcriptStore 水合通道同语义（convertRecord notice 分支 → historyNoticeItems）：
  // 同一 HistoryMessage 从 store 通道转换也携带身份与类型。
  const storeRows = historyNoticeItems(steerHistory, "he:s0");
  eq((storeRows[0] as Extract<Item, { kind: "notice" }>).messageId, MSG_STEER, "水合通道 historyNoticeItems 透传 messageId（真切换回页的转换面）");
  eq((storeRows[0] as Extract<Item, { kind: "notice" }>).code, "steer", "水合通道透传明确 steer 类型");
  s = reducer(s, replaceWith(items));
  s = steerEvent(s, "item-9", MSG_STEER);
  eq(steerRows(s).length, 1, "历史已按身份显示该补充：事件不再物化第二份");
  eq(steerRows(s)[0]?.id, items[0].id, "保留水合行");
}

console.log("\nB2-3: 事件先到——live notice 带 id，历史后到按身份折叠 live 面");
{
  let s = steerEvent(reducer(initialState, { type: "reset" }), "item-2", MSG_STEER);
  eq(steerRows(s).length, 1, "消费事件物化 ↪ 行");
  eq(steerRows(s)[0]?.messageId, MSG_STEER, "事件行携带 durable id");
  s = reducer(s, rebaseWith([{ kind: "notice", id: "he:2", text: `${STEER_NOTICE_PREFIX}${STEER_TEXT}`, code: "steer", messageId: MSG_STEER, createdAt: 900 } as Item]));
  eq(steerRows(s).length, 1, "rebase 后 ↪ 行单份（notice 面身份折叠）");
  eq(steerRows(s)[0]?.id, "he:2", "权威面=水合行");
}

console.log("\nB2-4: 历史先到 + 回执后到——回执先入列（现状），事件重放到达补身份并折叠");
{
  let s = reducer(initialState, { type: "reset" });
  const { items } = historyMessagesToItems([{ role: "notice", content: `${STEER_NOTICE_PREFIX}${STEER_TEXT}`, code: "steer", messageId: MSG_STEER, createdAt: 900 }], "h0-", 0);
  s = reducer(s, replaceWith(items));
  // 回执后到（同文异附件写法也不该靠文本拦）：现状允许入列（无共同键）。
  s = reducer(s, { type: "guidance_bubble", text: STEER_TEXT, inboxItemId: "item-late", createdAt: 1100 } as never);
  eq(steerRows(s).length, 2, "修中形态：回执气泡与水合行暂两份（无共同键，不凭文本拦）");
  // 事件（重放/消费）到达：补身份 + 前缀同 id 在场 → 折叠回执气泡。
  s = steerEvent(s, "item-late", MSG_STEER);
  eq(steerRows(s).length, 1, "映射到达补合并：回执气泡折叠，只补水合行");
  eq(steerRows(s)[0]?.id, items[0].id, "保留水合行");
}

console.log("\nB2-5: 类型边界——宿主引导/未应用通知（无 steer 身份）不被身份判定吞噬");
{
  let s = reducer(initialState, { type: "reset" });
  // 宿主引导（HostGuidanceRows 无 MessageID）与 steer 水合行同文前缀也不互折。
  const { items } = historyMessagesToItems([
    { role: "notice", content: `${STEER_NOTICE_PREFIX}readiness catch-up`, createdAt: 800 },
    { role: "notice", content: `${STEER_NOTICE_PREFIX}${STEER_TEXT}`, code: "steer", messageId: MSG_STEER, createdAt: 900 },
  ], "h0-", 0);
  s = reducer(s, replaceWith(items));
  s = steerEvent(s, "item-3", MSG_STEER);
  eq(noticeRows(s).filter((i) => i.messageId === MSG_STEER).length, 1, "只有 steer 身份面在屏（宿主引导行不含 id，不入类）");
  eq(s.items.filter((i) => i.kind === "notice").length, 2, "宿主引导行原样保留（↪ 形不改其非 steer 身份）");
}

console.log("\nB2-6: 通知延后转新一轮（R2 配对完整）——user_input 物化不被同 id notice 面误拒");
{
  let s = reducer(initialState, { type: "reset" });
  s = steerEvent(s, "item-4", MSG_STEER);
  // steer 未消费、转新一轮：user_input 与 notice 同 id（不同展示角色）。
  const e: Record<string, unknown> = { kind: "user_input", turnId: "turn-r4b", text: STEER_TEXT, itemId: "item-4", messageId: MSG_STEER, seq: 600 };
  s = reducer(s, { type: "event", e: e as unknown as WireEvent });
  eq(userRows(s).length, 1, "转新一轮实体行物化成功（K9 角色感知：notice 面不拒 user 面）");
  eq(steerRows(s).length, 1, "↪ 气泡保留（降级占位由 R2 配对处理，不因身份误删）");
  eq(steerRows(s)[0]?.steerDeferred, true, "气泡降级为 sent·handled 占位（723 设计不变）");
  eq(userRows(s)[0]?.messageId, MSG_STEER, "实体行携带同一 durable id");
}

// ── B3 统一判定顺序：三位置 + 身份矩阵 ─────────────────────────────────────

console.log("\nB3-1: 异 ID 同文——绝不按正文折叠（防同文误删承重墙）");
{
  let s = optimisticSend(reducer(initialState, { type: "reset" }), 7, "sub-7");
  s = turnAdmitted(s, "sub-7", "01JZR4M2BBBBBBBBBBBBBBBBBBBBBB");
  // 页内 M1（用户 10 分钟前发的同文历史消息），实时行 M2（本轮新提交）。
  s = reducer(s, rebaseWith([pageUser("he:0", PROMPT, MSG_MAIN)]));
  const rows = userRows(s);
  eq(rows.length, 2, "异 ID 同文：两条独立消息都渲染（M1 历史 + M2 本轮）");
  eq(rows.filter((r) => r.messageId === "01JZR4M2BBBBBBBBBBBBBBBBBBBBBB").length, 1, "本轮行不被历史同文行吞掉（漏显防线）");
}

console.log("\nB3-2: 同 ID 异文——身份权威折叠（ref patch 后文本漂移不影响判定）");
{
  let s = optimisticSend(reducer(initialState, { type: "reset" }), 7, "sub-8");
  s = turnAdmitted(s, "sub-8", MSG_MAIN);
  s = reducer(s, rebaseWith([pageUser("he:0", PROMPT + "（显示变换：附件名还原为裸路径）", MSG_MAIN)]));
  eq(userRows(s).length, 1, "同 ID 异文：同一消息的两面，折 live 保页面");
}

console.log("\nB3-3: 连续同文两次主动提交——页内 M1 实时 M2 都保留（1712 族钉 + 身份）");
{
  let s = reducer(initialState, { type: "reset" });
  const { items } = historyMessagesToItems([{ role: "user", content: PROMPT, messageId: MSG_MAIN }], "h0-", 0);
  s = reducer(s, replaceWith(items));
  s = optimisticSend(s, 7, "sub-9");
  s = turnAdmitted(s, "sub-9", "01JZR4M2BBBBBBBBBBBBBBBBBBBBBB");
  s = reducer(s, rebaseWith([pageUser("he:0", PROMPT, MSG_MAIN), pageUser("he:9", PROMPT, "01JZR4M2BBBBBBBBBBBBBBBBBBBBBB")]));
  eq(userRows(s).length, 2, "两条都在页内：连续同文两条都渲染");
}

console.log("\nB3-4: 旧消息无 ID——文本孪生兼容路径行为不变（golden）");
{
  // 双侧都无 id：tl1902 孪生在场证据路径照旧（乐观行无 id + 页行无 id 同文）。
  let s = optimisticSend(reducer(initialState, { type: "reset" }), 7, "sub-10");
  s = reducer(s, rebaseWith([pageUser("he:0", PROMPT)]));
  eq(userRows(s).length, 1, "无 id 旧数据：现状文本孪生照旧折叠（golden）");
  // 页行无 id 而 live 行带 id：身份裁决（不折叠）——只缺一側身份不判同。
  let s2 = optimisticSend(reducer(initialState, { type: "reset" }), 7, "sub-11");
  s2 = turnAdmitted(s2, "sub-11", "01JZR4M2BBBBBBBBBBBBBBBBBBBBBB");
  s2 = reducer(s2, rebaseWith([pageUser("he:0", PROMPT)]));
  eq(userRows(s2).length, 2, "单侧缺身份不判同：带 id 行不被无 id 页行文本折掉");
}

console.log("\nB3-5: 位置 3 待确认早退——带 messageId 的事件不因 pendingUser 同文丢行");
{
  let s = optimisticSend(reducer(initialState, { type: "reset" }), 7, "sub-12"); // pendingUser=PROMPT
  const e: Record<string, unknown> = { kind: "user_input", turnId: "turn-r4c", text: PROMPT, itemId: "item-12", messageId: "01JZR4M3CCCCCCCCCCCCCCCCCCCCCC", seq: 700 };
  s = reducer(s, { type: "event", e: e as unknown as WireEvent });
  eq(userRows(s).length, 2, "身份放行的事件物化（K9 之后不再被同文早退吞掉）");
  // 无 id 事件同文早退保持现状。
  let s2 = optimisticSend(reducer(initialState, { type: "reset" }), 7, "sub-13");
  const e2: Record<string, unknown> = { kind: "user_input", turnId: "turn-r4d", text: PROMPT, seq: 701 };
  s2 = reducer(s2, { type: "event", e: e2 as unknown as WireEvent });
  eq(userRows(s2).length, 1, "无 id 事件：pendingUser 同文早退保持现状");
}

console.log("\nB3-6: 位置 2 助手签名二次判定——异 ID 同签名不退回正文比较");
{
  const growth = assistantPageTwinGrowth([], [
    { kind: "assistant", id: "he:1", text: "同文回答", reasoning: "", streaming: false, messageId: MSG_MAIN } as Item,
  ]);
  const consumed = new Map<string, number>();
  const liveM2 = { kind: "assistant", id: "a:t:0", text: "同文回答", reasoning: "", streaming: false, messageId: "01JZR4M2BBBBBBBBBBBBBBBBBBBBBB" } as Item;
  eq(assistantLiveRowPageTwin(liveM2, growth, consumed, pageMessageIdSet([{ kind: "assistant", id: "he:1", text: "同文回答", reasoning: "", streaming: false, messageId: MSG_MAIN } as Item])), false, "异 ID 同签名：签名孪生不折（身份已裁决）");
  const liveM1 = { kind: "assistant", id: "a:t:1", text: "同文回答", reasoning: "", streaming: false, messageId: MSG_MAIN } as Item;
  eq(assistantLiveRowPageTwin(liveM1, growth, new Map(), pageMessageIdSet([{ kind: "assistant", id: "he:1", text: "同文回答", reasoning: "", streaming: false, messageId: MSG_MAIN } as Item])), true, "同 ID：身份折叠照旧");
}

console.log("\nB3-7: 位置 1 removeIds 前置过滤——duplicateLiveItemIds 身份判定");
{
  // removeIds 匹配「页尾 ↔ live 头」的后缀对齐（首页落空前缀形态），
  // fixture 取页尾恰为该 user 行的最小形态。
  const pageTail = [pageUser("he:0", PROMPT, MSG_MAIN)];
  // 异 ID 同文：非空旧页前插不得把老问题认作新提交（预删防线）。
  eqJSON(duplicateLiveItemIds(pageTail, [pageUser("u1", PROMPT, "01JZR4M2BBBBBBBBBBBBBBBBBBBBBB")]), [], "异 ID 同文：不预删");
  // 单侧缺身份：不判同（保留 live 行交合并层裁决）。
  eqJSON(duplicateLiveItemIds(pageTail, [{ kind: "user", id: "u1", text: PROMPT } as Item]), [], "单侧缺身份：不预删");
  // 同 ID：预删照旧（同一消息两面）。
  eqJSON(duplicateLiveItemIds(pageTail, [pageUser("u1", PROMPT, MSG_MAIN)]), ["u1"], "同 ID：预删（removeIds 主路径保持）");
  // 双侧无 id：内容签名兼容（现状）。
  eqJSON(duplicateLiveItemIds([{ kind: "user", id: "he:0", text: PROMPT } as Item], [{ kind: "user", id: "u1", text: PROMPT } as Item]), ["u1"], "双侧无 id：签名兼容照旧");
}

console.log("\nB3-8: 角色感知 K9 单元面——judge 与映射派生");
{
  const items: Item[] = [
    { kind: "user", id: "u1", text: "x", messageId: MSG_MAIN } as Item,
    { kind: "notice", id: "n1", level: "info", text: `${STEER_NOTICE_PREFIX}y`, messageId: MSG_STEER } as Item,
  ];
  const kinds = pageMessageIdKinds(items);
  eq(messageRoleRendered(kinds, MSG_MAIN, MESSAGE_ROLE_USER), true, "user 面在场");
  eq(messageRoleRendered(kinds, MSG_MAIN, MESSAGE_ROLE_NOTICE), false, "同 id 的 notice 面不在场（角色位区分）");
  eq(messageRoleRendered(kinds, MSG_STEER, MESSAGE_ROLE_NOTICE), true, "notice 面在场");
  const sState = { items } as unknown as State;
  eq(judgeDurableUserMessageArrival(sState, MSG_MAIN).admit, false, "K9：user 面 id 在屏拒（现状语义）");
  eq(steerNoticeWithMessageIdRendered(sState, MSG_STEER), true, "steer 历史先到判定：notice 面 id 在屏");
  eq(durableRowPageTwinByID(items[1], kinds), true, "notice 行同角色同 id 折叠判定成立");
  eq(durableRowPageTwinByID(items[0], pageMessageIdKinds([items[1]])), false, "user 行对 notice-only 页面不折（跨角色不互折）");
  eq(surfaceRowFacts(items).renderedMessageIds.size, 2, "renderedMessageIds 兼容视图保持");
}

// ── 恢复矩阵（状态数组面；DOM 断言见 tsx 文件）──────────────────────────────

console.log("\n恢复矩阵: rebase / 首页空前缀补页 / 非空前缀拉旧页 / 替换后重放 / 长会话窗口缩小");
{
  // ① 首页落空前缀（tl2016 重启形态）：已标签乐观行 + 首页同 id 行 → 折叠。
  let s = optimisticSend(reducer(initialState, { type: "reset" }), 7, "sub-r1");
  s = turnAdmitted(s, "sub-r1", MSG_MAIN);
  s = reducer(s, prependWith([pageUser("he:0", PROMPT, MSG_MAIN)]));
  eq(userRows(s).length, 1, "① 首页空前缀补页：身份折叠单份");
  eq(s.historyPrefixCount, 1, "① 前缀计数正确");

  // ② 非空前缀拉旧页（loadOlder）：同文异 ID 的老消息不得预删在途行。
  // 先 rebase 落一页（前缀非空、在途行留尾区、页行异 ID 同文），再 prepend 更老的页。
  let s2 = optimisticSend(reducer(initialState, { type: "reset" }), 7, "sub-r2");
  s2 = turnAdmitted(s2, "sub-r2", "01JZR4M2BBBBBBBBBBBBBBBBBBBBBB");
  s2 = reducer(s2, rebaseWith([pageUser("he:5", PROMPT_PERSISTED, MSG_MAIN)]));
  eq(userRows(s2).filter((r) => r.messageId === "01JZR4M2BBBBBBBBBBBBBBBBBBBBBB").length, 1, "② 前置：rebase 后在途行留尾区（异 ID 同文不折）");
  const before = s2.items.length;
  s2 = reducer(s2, prependWith([{ kind: "assistant", id: "he:old", text: "更早的回答", reasoning: "" } as Item]));
  eq(userRows(s2).filter((r) => r.messageId === "01JZR4M2BBBBBBBBBBBBBBBBBBBBBB").length, 1, "② 非空前缀拉旧页：在途行原样保留");
  ok(s2.items.length === before + 1, "② 旧页行数只增不删");

  // ③ 替换后重放：投影器 reset → history_replace → 重放 user_input 带同 id。
  let s3 = reducer(initialState, { type: "reset" });
  const e: Record<string, unknown> = { kind: "user_input", turnId: "turn-r4", text: PROMPT, itemId: "item-rp", messageId: MSG_MAIN, seq: 800 };
  s3 = reducer(s3, { type: "event", e: e as unknown as WireEvent }); // 先物化（无页）
  s3 = reducer(s3, replaceWith([pageUser("he:0", PROMPT, MSG_MAIN)])); // 页落后
  s3 = reducer(s3, { type: "event", e: e as unknown as WireEvent }); // 重放同 id
  eq(userRows(s3).length, 1, "③ 替换后重放：同 id 重放被 K9 拒（单份，漏显=失败）");

  // ④ 长会话窗口缩小：rebase 页不再含 live 尾的 id → 全部保留（无丢失）。
  let s4 = optimisticSend(reducer(initialState, { type: "reset" }), 7, "sub-r4");
  s4 = turnAdmitted(s4, "sub-r4", "01JZR4M2BBBBBBBBBBBBBBBBBBBBBB");
  s4 = reducer(s4, rebaseWith([pageUser("he:0", "更早的问题", "01JZR4OLDAAAAAAAAAAAAAAAAAAAA")]));
  const rows4 = userRows(s4);
  eq(rows4.length, 2, "④ 窗口缩小：页外行原样保留（无丢失）");
  eq(rows4[1]?.messageId, "01JZR4M2BBBBBBBBBBBBBBBBBBBBBB", "④ 窗口缩小：id 保留");
}

process.stdout.write(`\ntl2256r4 identity chain: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
process.exit(0);
