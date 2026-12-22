// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2256-durable-id-admission.test.ts
//
// tl2256 持久消息 id 下沉数据层——验收矩阵（任务书四态 + 破坏即红对偶）：
//
//   A1 同一消息经 live+重放双通道到达 → 只绘一次
//      入列方向：页面行（hydrate，messageId=X）在屏 → 重放 user_input(messageId=X)
//      被拒。页面到达方向：live announce（messageId=X）在屏 → rebase 页携
//      同 id 行 → live 面按 id 折叠（身份判定，文本可不同=显示变换形态）。
//   A2 无 id 旧数据 → 行为与现状逐字节一致（golden）
//      无 messageId 事件/页面行：tl2216 尾邻同文折叠照旧折叠；非尾邻照旧物化
//      （2 行）；前缀同文扫描照旧折叠。即：K9 不在场时一切现状路径原样。
//   A3 id 跨重启/切 tab 稳定 → hydrate 页行携带与 live 同一 id
//      historyMessagesToItems 透传断言 + pageMessageIdSet 派生。
//   A4 user 行三键并存 → 以 id 为准
//      行携带 messageId+inboxItemId（+hostAnnounced 面分开验证）；事件带同
//      messageId 但不同 itemId 仍被拒（id 优先于 K7 键）。
//   R1 破坏即红：去掉 id 后双绘用例必红——同一形态剥掉 messageId → 第二行物化
//      （证明 K9 的拒收判定真由 id 驱动，不是摆设）。
//   R2 带 id 重复投递被拒：judge 单测 reason=durable_message_idempotent。
//
// sidecar 红线（硬约束）对照说明：id 只上 wire 投影面（eventwire messageId /
// HistoryMessage messageId）与前端内存行，provider transcript 与全部 digest
// 输入（messageForSessionIdentity fold）零变化——本文件不触及任何持久化口径。

import { historyMessagesToItems, initialState, reducer, type Item, type State } from "../lib/useController";
import { judgeDurableUserMessageArrival, liveRowPageTwinByID, pageMessageIdSet, surfaceRowFacts } from "../lib/surfaceAdmission";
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
const userRows = (s: State): Extract<Item, { kind: "user" }>[] => s.items.filter((i): i is Extract<Item, { kind: "user" }> => i.kind === "user");

const MSG_ID = "01JZTL2256AAAAAAAAAAAAAAAA";

// user_input 事件（带/不带 durable id 双形态构造）。tl2356：fixtures 一律走
// wire 真键 `messageId`（eventwire event.go `json:"messageId"`）——不再用前端
// 曾误写的 `msgId` 旧键（那会让 fixtures 与前端同错自洽、真通道假绿）。
function userInput(text: string, opts: { messageId?: string; itemId?: string; seq?: number } = {}): WireEvent {
  const ev: Record<string, unknown> = { kind: "user_input", turnId: "turn-tl2256", text, seq: opts.seq };
  if (opts.itemId) ev.itemId = opts.itemId;
  if (opts.messageId) ev.messageId = opts.messageId;
  if ("msgId" in ev) throw new Error("fixture 形态破坏：user_input 事件不得携带旧键 msgId（wire 真键=messageId）");
  return ev as unknown as WireEvent;
}

// A3 前半：hydrate 转换器透传（页行携带 durable id；无 id 页行保持 undefined）。
console.log("\nA3: historyMessagesToItems 透传 durable messageId");
{
  const messages: HistoryMessage[] = [
    { role: "user", content: "persisted question", messageId: MSG_ID },
    { role: "assistant", content: "answer" },
    { role: "user", content: "legacy question" },
  ];
  const { items } = historyMessagesToItems(messages, "h0-", 0);
  const users = items.filter((i): i is Extract<Item, { kind: "user" }> => i.kind === "user");
  eq(users.length, 2, "两条 user 消息 → 两行");
  eq(users[0]?.messageId, MSG_ID, "带 id 页行透传 messageId");
  eq(users[1]?.messageId, undefined, "无 id 旧页行 messageId 保持 undefined（两形态读取）");
  eq(pageMessageIdSet(items).has(MSG_ID), true, "pageMessageIdSet 派生含页行 id");
  eq(pageMessageIdSet(items).size, 1, "pageMessageIdSet 恰 1（无 id 行不入集）");
}

// A1 入列方向 + R2：页面行（带 id）在屏 → 同 id 重放被拒。
console.log("\nA1/R2: 入列方向单键幂等（页面在屏 → 同 id 重放被拒）");
{
  const page = historyMessagesToItems([{ role: "user", content: "What caused the outage?", messageId: MSG_ID } as unknown as HistoryMessage], "h5-", 0);
  let s: State = reducer(initialState, { type: "reset" });
  s = reducer(s, { type: "history_replace", items: page.items, startTurn: 5, totalTurns: 20, hasOlder: false, revision: 7506, digest: "d1" });
  eq(userRows(s).length, 1, "落页后 user 行恰 1（页面行带 id）");
  eq(userRows(s)[0]?.messageId, MSG_ID, "页面行携带 durable id");

  const verdict = judgeDurableUserMessageArrival(s, MSG_ID);
  eq(verdict.admit, false, "R2：judge 拒收同 id 重投");
  ok(!verdict.admit && verdict.reason === "durable_message_idempotent", "R2：拒收由因 = durable_message_idempotent");

  // live 通道首达 + 重放通道同 id 再达：只绘一次。
  s = reducer(s, { type: "event", e: userInput("What caused the outage?", { messageId: MSG_ID, itemId: "inbox-1", seq: 452901 }) });
  eq(userRows(s).length, 1, "A1：同 id 重放物化被拒——user 行仍恰 1");

  eq(judgeDurableUserMessageArrival(s, undefined).admit, true, "无 id 判定放行（回退现状路径）");
}

// A1 页面到达方向：live announce 在屏，rebase 页携同 id（显示文本可不同）→ id 折叠。
console.log("\nA1: 页面到达方向 id 折叠（rebase；身份判定不依赖同文）");
{
  let s: State = reducer(initialState, { type: "reset" });
  // live announce：无 itemId 直提形态，带 durable messageId；文本=原始内容。
  s = reducer(s, { type: "event", e: userInput("summarize the incident", { messageId: MSG_ID, seq: 101 }) });
  eq(userRows(s).length, 1, "announce 行物化（u<seq>，带 messageId）");
  eq(userRows(s)[0]?.messageId, MSG_ID, "物化行携带 messageId");
  eq(userRows(s)[0]?.hostAnnounced, true, "announce 形态 hostAnnounced 标记保持");

  // 页面行：同一消息的持久化面，显示文本经 display 变换（与 live 原文不同文）
  // ——文本孪生判不到的形态，身份判定必折。
  const pageItems: Item[] = [{ kind: "user", id: "h0-0", text: "summarize the incident (display form)", messageId: MSG_ID }];
  s = reducer(s, { type: "history_rebase", items: pageItems, startTurn: 0, totalTurns: 1, hasOlder: false });
  eq(userRows(s).length, 1, "A1：rebase 后只保页面面——live 面按 id 折叠（恰 1 行）");
  ok(userRows(s)[0]?.id?.startsWith("h"), "A1：留存行 = 页面行（durable 身份在页行上）");
}

// R1 破坏即红：同一形态剥掉 id → 双绘必红。
console.log("\nR1: 破坏即红对偶（去 id → 双绘）");
{
  // 形态 1（入列方向）：页面行不带 id，页尾 user 行与重放不同文（tl2216 尾邻
  // 判定不命中）→ 现状即双绘；带 id 时同一消息（页行=同 id，显示文本可不同）
  // 由 K9 单绘。
  {
    let s: State = reducer(initialState, { type: "reset" });
    const noIdPage: Item[] = [
      { kind: "user", id: "h5-0", text: "Earlier question" },
      { kind: "user", id: "h5-1", text: "A different later question" },
    ];
    s = reducer(s, { type: "history_replace", items: noIdPage, startTurn: 5, totalTurns: 20, hasOlder: false, revision: 7507, digest: "d2" });
    eq(userRows(s).length, 2, "无 id 页行落页（恰 2 user 行）");
    s = reducer(s, { type: "event", e: userInput("What caused the outage?", { itemId: "inbox-9", seq: 452902 }) });
    eq(userRows(s).length, 3, "R1：去 id 后重放物化第二条（双绘=红，证明拦它的只能是 id 闸）");

    // 对照：同形态带 id（页行与重放同一消息，显示文本不同——文本启发式拦不到的
    // 形态）→ 单绘（K9 生效）。
    let s2: State = reducer(initialState, { type: "reset" });
    const idPage = historyMessagesToItems([
      { role: "user", content: "Earlier question" },
      { role: "user", content: "What caused the outage? (display form)", messageId: MSG_ID },
    ] as unknown as HistoryMessage[], "h5-", 0);
    s2 = reducer(s2, { type: "history_replace", items: idPage.items, startTurn: 5, totalTurns: 20, hasOlder: false, revision: 7508, digest: "d3" });
    s2 = reducer(s2, { type: "event", e: userInput("What caused the outage?", { itemId: "inbox-9", messageId: MSG_ID, seq: 452903 }) });
    eq(userRows(s2).length, 2, "对照：带 id 同形态单绘（页行+无新增=2，id 是生效判定依据）");
  }
  // 形态 2（页面到达方向）：live 行不带 id + 页面携「同消息」行（显示文本不同）
  // → 文本孪生判不到 → 双绘；带 id 时 K9 折叠单绘。
  {
    let s: State = reducer(initialState, { type: "reset" });
    s = reducer(s, { type: "event", e: userInput("summarize the incident", { seq: 201 }) });
    eq(userRows(s).length, 1, "无 id announce 物化");
    const displayPage: Item[] = [{ kind: "user", id: "h0-0", text: "summarize the incident (display form)" }];
    s = reducer(s, { type: "history_rebase", items: displayPage, startTurn: 0, totalTurns: 1, hasOlder: false });
    eq(userRows(s).length, 2, "R1：去 id 双面共存（双绘=红）");

    let s2: State = reducer(initialState, { type: "reset" });
    s2 = reducer(s2, { type: "event", e: userInput("summarize the incident", { messageId: MSG_ID, seq: 202 }) });
    s2 = reducer(s2, { type: "history_rebase", items: [{ kind: "user", id: "h0-0", text: "summarize the incident (display form)", messageId: MSG_ID }], startTurn: 0, totalTurns: 1, hasOlder: false });
    eq(userRows(s2).length, 1, "对照：带 id 单绘（K9 身份折叠生效）");
  }
}

// A2 golden：无 id 旧数据走现状启发式，行为逐字节一致。
console.log("\nA2: 无 id 旧数据 golden（现状启发式原样）");
{
  // tl2216 G4 形态：页面尾邻同文 user 行（无 id）→ 重放物化折叠（1 行）。
  let s: State = reducer(initialState, { type: "reset" });
  s = reducer(s, { type: "history_replace", items: [{ kind: "user", id: "h5-1", text: "What caused the outage?" }], startTurn: 5, totalTurns: 20, hasOlder: false, revision: 7509, digest: "d4" });
  s = reducer(s, { type: "event", e: userInput("What caused the outage?", { itemId: "inbox-item-1", seq: 452904 }) });
  eq(userRows(s).length, 1, "A2：尾邻同文折叠照旧（tl2216 G4 语义保持，恰 1 行）");

  // 非尾邻同文（页尾 user 行不同文）→ 照旧物化。
  let s2: State = reducer(initialState, { type: "reset" });
  s2 = reducer(s2, { type: "history_replace", items: [
    { kind: "user", id: "h5-1", text: "Earlier question" },
    { kind: "assistant", id: "h5-2", text: "answer", reasoning: "", streaming: false },
    { kind: "user", id: "h5-3", text: "A different later question" },
  ], startTurn: 5, totalTurns: 20, hasOlder: false, revision: 7510, digest: "d5" });
  s2 = reducer(s2, { type: "event", e: userInput("What caused the outage?", { itemId: "inbox-item-2", seq: 452905 }) });
  eq(userRows(s2).length, 3, "A2：尾邻不同文 → 物化照旧（现状语义，恰 3 行）");
  const before = userRows(s2).length;
  s2 = reducer(s2, { type: "event", e: userInput("What caused the outage?", { itemId: "inbox-item-2", seq: 452906 }) });
  eq(userRows(s2).length, before, "A2：K7 inboxItemId 幂等照旧（重复投递原样拒）");

  // 无 messageId announce 的前缀同文折叠（tl1712 form-1）照旧。
  let s3: State = reducer(initialState, { type: "reset" });
  s3 = reducer(s3, { type: "history_replace", items: [{ kind: "user", id: "h0-0", text: "The app updated" }], startTurn: 0, totalTurns: 1, hasOlder: false, revision: 7511, digest: "d6" });
  s3 = reducer(s3, { type: "event", e: userInput("The app updated", { seq: 301 }) });
  eq(userRows(s3).length, 1, "A2：无 itemId announce 的前缀同文折叠照旧（恰 1 行）");
}

// A4：三键并存以 id 为准。
console.log("\nA4: id 优先于其余键");
{
  let s: State = reducer(initialState, { type: "reset" });
  s = reducer(s, { type: "history_replace", items: historyMessagesToItems([{ role: "user", content: "one question", messageId: MSG_ID } as unknown as HistoryMessage], "h2-", 0).items, startTurn: 2, totalTurns: 9, hasOlder: false, revision: 7512, digest: "d7" });
  eq(userRows(s)[0]?.messageId, MSG_ID, "行带 messageId");
  // 同 messageId 但不同 itemId 的重投：id 闸先裁（不靠 K7）。
  s = reducer(s, { type: "event", e: userInput("one question", { messageId: MSG_ID, itemId: "a-different-inbox-item", seq: 452907 }) });
  eq(userRows(s).length, 1, "A4：同 id 不同 itemId 仍被拒——id 优先于 inboxItemId 键");

  // liveRowPageTwinByID 单测：id 相等即折，无 id 行不折。
  const page: Item[] = [{ kind: "user", id: "h2-0", text: "x", messageId: MSG_ID }];
  eq(liveRowPageTwinByID({ kind: "user", id: "u9", text: "x", messageId: MSG_ID }, pageMessageIdSet(page)), true, "liveRowPageTwinByID：同 id = 折叠");
  eq(liveRowPageTwinByID({ kind: "user", id: "u9", text: "x" }, pageMessageIdSet(page)), false, "liveRowPageTwinByID：无 id = 回退文本孪生（false）");
  eq(liveRowPageTwinByID({ kind: "user", id: "u9", text: "x", messageId: "another-id" }, pageMessageIdSet(page)), false, "liveRowPageTwinByID：异 id = 不同消息（不折）");
}

// prepend 形态：首页落空前缀 id 折叠 + 旧区 prepend scope 纪律保持。
console.log("\nprepend: id 折叠（空前缀形态）+ scope（旧区 prepend 不展开）");
{
  // 空前缀：announce 在屏 → 首页携同 id（显示文本不同）→ id 折叠。
  let s: State = reducer(initialState, { type: "reset" });
  s = reducer(s, { type: "event", e: userInput("summarize the incident", { messageId: MSG_ID, seq: 401 }) });
  s = reducer(s, { type: "history_prepend", items: [{ kind: "user", id: "h0-0", text: "summarize the incident (display form)", messageId: MSG_ID }], removeIds: [], startTurn: 0, totalTurns: 1, hasOlder: false });
  eq(userRows(s).length, 1, "prepend 空前缀：同 id 页行折叠 live 面（恰 1 行）");

  // 旧区 prepend（前缀非空）：身份判定不展开（scope 纪律与文本孪生一致）。
  let s2: State = reducer(initialState, { type: "reset" });
  s2 = reducer(s2, { type: "history_replace", items: [{ kind: "user", id: "h0-0", text: "older turn" }], startTurn: 0, totalTurns: 3, hasOlder: true, revision: 7513, digest: "d8" });
  s2 = reducer(s2, { type: "event", e: userInput("summarize the incident", { messageId: MSG_ID, seq: 402 }) });
  s2 = reducer(s2, { type: "history_prepend", items: [{ kind: "user", id: "h0-9", text: "even older turn", messageId: "01JZTL2256BBBBBBBBBBBBBBBBBBBBBBBB" }], removeIds: [], startTurn: 0, totalTurns: 3, hasOlder: false });
  eq(userRows(s2).length, 3, "旧区 prepend：live 行保留（身份判定不越过替换区，现状 scope 一致）");
}

// surfaceRowFacts 派生完整性（K9 事实源的守卫面）。
console.log("\nfacts: renderedMessageIds 派生");
{
  const items: Item[] = [
    { kind: "user", id: "u1", text: "a", messageId: MSG_ID },
    { kind: "user", id: "u2", text: "b" },
    { kind: "notice", id: "n1", level: "info", text: "c", inboxItemId: "inbox-x" },
  ];
  const facts = surfaceRowFacts(items);
  eq(facts.renderedMessageIds.size, 1, "只有带 id user 行入集");
  eq(facts.noticeInboxItemIds.has("inbox-x"), true, "K7 notice 键派生不受影响");
  eq(facts.userInboxItemIds.size, 0, "user 键集不含 notice 键（语义分面不变）");
  // 引用 memo：同数组引用命中缓存（结果一致性由构造保证，此处只验幂等）。
  eq(surfaceRowFacts(items) === facts, true, "同引用 memo 命中（O(1) 形态保持）");
}

// R3（tl2356）wire 键形钉死：事件只携 wire 真键 `messageId`（绝无 `msgId`），
// K9 全链（入列拒收→物化行带 id→页面到达方向 id 折叠）必须由该键驱动。
// 撤消费侧对齐（e.messageId 改回 e.msgId）→ 物化行丢 id → 折叠失效双绘 → 本块红。
console.log("\nR3: wire 键=messageId 钉死（撤对齐即红）");
{
  const ev = userInput("pin the wire key", { messageId: MSG_ID, seq: 501 }) as unknown as Record<string, unknown>;
  ok(!("msgId" in ev), "R3：事件形态不含旧键 msgId（fixtures 与 wire 真键一致）");
  ok(ev.messageId === MSG_ID, "R3：事件携带 wire 真键 messageId");

  let s: State = reducer(initialState, { type: "reset" });
  s = reducer(s, { type: "event", e: userInput("pin the wire key", { messageId: MSG_ID, seq: 502 }) });
  eq(userRows(s).length, 1, "R3：announce 物化 1 行");
  eq(userRows(s)[0]?.messageId, MSG_ID, "R3：物化行 id 来自 wire 键 messageId（e.msgId 读不到=恒走 legacy 的形态必红）");
  s = reducer(s, { type: "history_rebase", items: [{ kind: "user", id: "h0-0", text: "pin the wire key (display form)", messageId: MSG_ID }], startTurn: 0, totalTurns: 1, hasOlder: false });
  eq(userRows(s).length, 1, "R3：页面到达方向按 id 折叠（K9 全链由 messageId 键驱动）");
}

console.log(`\ntl2256 durable-id admission: ${passed} passed, ${failed} failed`);
if (failed > 0) process.exitCode = 1;
