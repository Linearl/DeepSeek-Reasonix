// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2256r3-assistant-body-dual-render.test.ts
//
// tl2256 R3（包161 装机 2127 复验复发）：assistant 回复正文同屏双绘——同文本
// 两份 `msg__body < msg--assistant < transcript__row` 同构气泡（role=message，
// 非嵌套非引用卡）。与用户原报障同路径（rx 装机验证者自己的汇报消息双份）。
//
// 机制根因（本件定位，修复见 surfaceAdmission/useController/transcriptStore/
// searchTranscript 四点）：合并点（history_rebase / history_prepend）上，live
// 尾区的 assistant 行与水合页面的 assistant 行没有任何跨链判定——
//   • tool 行两链共享 toolCallId（retainedLiveTail 的 task-316 id 并集天然去重）；
//   • user 行有孪生折叠（tl1712/tl1902 同文 + tl2256 R1 K9 身份）；
//   • assistant 行：live 面 `a:<turnId>:<ordinal>` 与页行 `he:<entryId>`/
//     `h<seq>` id 永不碰撞（id 并集全保留），页行也不带 messageId（wire 有、
//     Item 无），孪生折叠判定又只裁 kind==="user" → 唯一双面共存行种。
// 触发链（与现场一致）：turn 结算（turn_done 清 activeTurnId/live/
// currentAssistant，a: 行留在尾区）→ 投影器 reset/epoch 翻代/tl2313 空闲刷新
// → resetTurnEventProjection 派 history_rebase（useController:5720）→ 页含
// 已结算 assistant 内容 + retainedTail 保留全部 a: 行 → 同文双面。
//
// 验收（任务书 R3 段四条）：
//   R3-A 同屏单份：结算轮 rebase 后 assistant 正文恰一份（修前红=两份）。
//   R3-B 双源收敛同持久 id：水合 assistant 行携带 messageId（三通道同一 id
//        的水合半边）；签名孪生按「增长证据」折叠（tl1902 同构）——新判定
//        单测面随修复笔同 commit 补入（assistantRowSignature/
//        assistantPageTwinGrowth/assistantLiveRowPageTwin）。
//   R3-C 破坏即红：双源并发（live 结算行 + 页行同文）断单份；对偶
//        （异文不误折 / 无增长证据不折 / 流中行不折 / multiset 上限）。
//   R3-D 渲染不因源而异：折叠只移除 live 面，页面行字段原样保留（DOM 面
//        见 tl2256r3-assistant-body-dom.test.tsx）。

import { historyMessagesToItems, initialState, reducer, type Item, type State } from "../lib/useController";
import { assistantLiveRowPageTwin, assistantLiveRowPageTwinByID, assistantPageTwinGrowth, assistantRowSignature, pageMessageIdSet } from "../lib/surfaceAdmission";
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
const assistantRows = (s: State): Extract<Item, { kind: "assistant" }>[] => s.items.filter((i): i is Extract<Item, { kind: "assistant" }> => i.kind === "assistant");
const userRows = (s: State): Extract<Item, { kind: "user" }>[] => s.items.filter((i): i is Extract<Item, { kind: "user" }> => i.kind === "user");
const bodiesWithText = (s: State, text: string): Extract<Item, { kind: "assistant" }>[] =>
  assistantRows(s).filter((i) => i.text === text);

const TURN_ID = "turn-tl2256r3";
const MSG_ID = "01JZTL2256R3AAAAAAAAAAAAAAA";
const USER_MSG_ID = "01JZTL2256R3BBBBBBBBBBBBBBB";
const PROMPT = "出包前把装机验证清单过一遍";
const BODY = "包161 验证收口：8 项高频路径 5 过 1 返修 2 待实测，证据已归档 tmp/cdp-161。";
const REASONING = "先核对六步装机链，再逐件对照 handoff 条目。";

// live 面：announce user 行 → turn_started（建空 a: 气泡）→ 流式增量 → turn_done
// （就地结算：streaming=false、清 activeTurnId/live/currentAssistant——a: 行留在尾区）。
function settledLiveTurn(s: State, opts: { messageId?: string; userText?: string; body?: string; reasoning?: string } = {}): State {
  const userText = opts.userText ?? PROMPT;
  const body = opts.body ?? BODY;
  const reasoning = opts.reasoning ?? REASONING;
  // tl2356：fixture 走 wire 真键 messageId（eventwire `json:"messageId"`）。
  const ev: Record<string, unknown> = { kind: "user_input", turnId: TURN_ID, text: userText, seq: 100 };
  if (opts.messageId) ev.messageId = opts.messageId;
  if ("msgId" in ev) throw new Error("fixture 形态破坏：user_input 事件不得携带旧键 msgId（wire 真键=messageId）");
  s = reducer(s, { type: "event", e: ev as unknown as WireEvent });
  s = reducer(s, { type: "event", e: { kind: "turn_started", turnId: TURN_ID, seq: 101 } as unknown as WireEvent });
  s = reducer(s, { type: "stream_batch", segments: [{ kind: "reasoning", delta: reasoning, seq: 102 }, { kind: "text", delta: body, seq: 103 }] });
  s = reducer(s, { type: "event", e: { kind: "turn_done", turnId: TURN_ID, seq: 104 } as unknown as WireEvent });
  return s;
}

// 页面面：真实水合转换（user+assistant 都带 durable id；无 id 形态单独构造）。
function pageItems(opts: { withMessageId?: boolean; body?: string; reasoning?: string } = {}): Item[] {
  const messages: HistoryMessage[] = [
    { role: "user", content: PROMPT, ...(opts.withMessageId === false ? {} : { messageId: USER_MSG_ID }) },
    { role: "assistant", content: opts.body ?? BODY, reasoning: opts.reasoning ?? REASONING, ...(opts.withMessageId === false ? {} : { messageId: MSG_ID }) },
  ] as unknown as HistoryMessage[];
  return historyMessagesToItems(messages, "h", 0).items;
}

// ── R3-A：复现（修前红）——结算轮 rebase 后 assistant 正文恰一份 ────────────
console.log("\nR3-A: 结算轮 + rebase（投影器 reset / 空闲刷新重建面）→ assistant 正文单份");
{
  let s: State = reducer(initialState, { type: "reset" });
  s = settledLiveTurn(s);
  eq(bodiesWithText(s, BODY).length, 1, "live 结算后正文恰一份（a: 行，streaming 已收）");
  eq(assistantRows(s)[0]?.streaming, false, "turn_done 就地结算（streaming=false）");

  s = reducer(s, { type: "history_rebase", items: pageItems(), startTurn: 0, totalTurns: 3, hasOlder: false });
  eq(bodiesWithText(s, BODY).length, 1, "R3-A：rebase 后同文本 msg__body 恰一份（修前=2 双绘红）");
  eq(userRows(s).length, 1, "R3-A：user 行照旧单份（孪生折叠不回退）");
  ok(assistantRows(s)[0]?.id?.startsWith("h"), "R3-A：留存面 = 页面行（durable 身份在页行上）");
  eq(assistantRows(s)[0]?.messageId, MSG_ID, "R3-B：页面行携带 durable messageId（水合半边透传）");

  // 变体：前缀页已落（prev 非空）→ 页增长结算轮 → 同判（tl1902 增长证据形态）。
  const olderPage = historyMessagesToItems([
    { role: "user", content: "更早轮的问题" },
    { role: "assistant", content: "更早轮的回复", reasoning: "" },
  ] as unknown as HistoryMessage[], "h", 0).items;
  let s2: State = reducer(initialState, { type: "reset" });
  s2 = reducer(s2, { type: "history_replace", items: olderPage, startTurn: 0, totalTurns: 2, hasOlder: false, revision: 8001, digest: "d-r3-a" });
  s2 = settledLiveTurn(s2, { userText: "第二轮的独立问题", body: BODY, reasoning: REASONING });
  s2 = reducer(s2, { type: "history_rebase", items: [...olderPage, ...pageItems()].map((it, i) => ({ ...it, id: `h2-${i}` })), startTurn: 0, totalTurns: 3, hasOlder: false, revision: 8002, digest: "d-r3-a2" });
  eq(bodiesWithText(s2, BODY).length, 1, "R3-A 变体：前缀非空 + 页增长同文 → 恰一份（增长证据折叠）");
}

// ── R3-B：双源收敛同持久 id——水合 assistant 行 id 半边 ─────────────────────
console.log("\nR3-B: 水合 assistant 行 messageId 透传（修前红：Item 无 id）");
{
  const { items } = historyMessagesToItems([
    { role: "assistant", content: "answer body", reasoning: "why", messageId: MSG_ID },
    { role: "assistant", content: "legacy answer" },
  ] as unknown as HistoryMessage[], "h", 0);
  const rows = items.filter((i): i is Extract<Item, { kind: "assistant" }> => i.kind === "assistant");
  eq(rows[0]?.messageId, MSG_ID, "带 id 页行透传 messageId（historyMessagesToItems）");
  eq(rows[1]?.messageId, undefined, "无 id 旧页行保持 undefined（两形态读取）");
  eq(pageMessageIdSet(items).has(MSG_ID), true, "pageMessageIdSet 派生含 assistant 页行 id（K9 事实源扩展）");
}

// ── R3-C：破坏即红对偶 ───────────────────────────────────────────────────────
console.log("\nR3-C1: 异文不误折（不同消息各保一面——文本孪生绝不跨文）");
{
  let s: State = reducer(initialState, { type: "reset" });
  s = settledLiveTurn(s, { body: "完全不同的另一条回复" });
  s = reducer(s, { type: "history_rebase", items: pageItems(), startTurn: 0, totalTurns: 3, hasOlder: false });
  eq(bodiesWithText(s, BODY).length, 1, "页面行照常落屏");
  eq(bodiesWithText(s, "完全不同的另一条回复").length, 1, "异文 live 行保留（distinct 消息不折）");
}

console.log("\nR3-C2: 无增长证据不折（tl1902 零份防线对偶——持平页到达，live 独立消息保留）");
{
  // prev 前缀已含同文行；页面与前缀持平（取页先于本轮落盘的形态）→ 增长为空
  // → live 同文行保留（它是重复 prompt 的独立新消息，页面行是旧消息的面）。
  let s: State = reducer(initialState, { type: "reset" });
  s = reducer(s, { type: "history_replace", items: pageItems(), startTurn: 0, totalTurns: 2, hasOlder: false, revision: 8101, digest: "d-r3-c2" });
  s = settledLiveTurn(s);
  s = reducer(s, { type: "history_rebase", items: pageItems(), startTurn: 0, totalTurns: 2, hasOlder: false, revision: 8101, digest: "d-r3-c2" });
  eq(bodiesWithText(s, BODY).length, 2, "持平页到达：页行 1 + live 独立新消息 1（=2；误折成 1 即零份红）");
}

console.log("\nR3-C3: 判定单测——流中行不折 / id 通道 / 增长对齐 / multiset 配额");
{
  // 本 harness 的调用 text 恒非空 → assistantRowSignature 必返回签名（?? "" 仅为类型收窄）。
  const sigOf = (text: string, reasoning: string) => assistantRowSignature({ kind: "assistant", id: "x", text, reasoning } as Extract<Item, { kind: "assistant" }>) ?? "";
  const sig = sigOf(BODY, REASONING);
  // 签名派生：text+reasoning 全等才是同一签名。
  eq(sigOf(BODY, REASONING), sig, "同文同 reasoning=同签名");
  ok(sigOf(BODY, "r2") !== sig, "reasoning 异=异签名");
  ok(sigOf("b2", REASONING) !== sig, "text 异=异签名");
  eq(assistantRowSignature({ kind: "assistant", id: "x", text: "  ", reasoning: "" } as Extract<Item, { kind: "assistant" }>), undefined, "空正文行不参与折叠");

  // 漏流式硬护栏：streaming 行即使签名撞也不折。
  const growth = new Map<string, number>([[sig, 1]]);
  const streaming: Item = { kind: "assistant", id: "a:turn:0", text: BODY, reasoning: REASONING, streaming: true, wasStreamed: true };
  eq(assistantLiveRowPageTwin(streaming, growth, new Map(), new Set()), false, "streaming=true → 不折（页覆盖可能残缺）");
  const settled: Item = { kind: "assistant", id: "a:turn:0", text: BODY, reasoning: REASONING, streaming: false, wasStreamed: true };
  eq(assistantLiveRowPageTwin(settled, growth, new Map(), new Set()), true, "settled 行 + 增长证据 → 折");
  eq(assistantLiveRowPageTwin({ kind: "user", id: "u1", text: BODY } as Item, growth, new Map(), new Set()), false, "user 行不入 assistant 判定（行种分面）");

  // id 通道（双端带 id 的收敛通道；身份权威先于签名）。
  const pageIds = new Set([MSG_ID]);
  eq(assistantLiveRowPageTwinByID({ kind: "assistant", id: "a:t:0", text: "x", messageId: MSG_ID } as Extract<Item, { kind: "assistant" }>, pageIds), true, "同 id=折（显示文本可不同——身份判定不依赖同文）");
  eq(assistantLiveRowPageTwinByID({ kind: "assistant", id: "a:t:0", text: "x" } as Extract<Item, { kind: "assistant" }>, pageIds), false, "无 id=回退签名孪生（false）");
  eq(assistantLiveRowPageTwinByID({ kind: "assistant", id: "a:t:0", text: "x", messageId: "other-id" } as Extract<Item, { kind: "assistant" }>, pageIds), false, "异 id=不同消息（不折）");
  eq(assistantLiveRowPageTwin({ kind: "assistant", id: "a:t:0", text: "显示变换后的文本", reasoning: "", streaming: false, messageId: MSG_ID } as Extract<Item, { kind: "assistant" }>, new Map(), new Map(), pageIds), true, "id 命中时签名不等也折（身份权威）");

  // 增长=multiset 差集：页=[old, X]、prev=[old] → 增长={X}；prev=[X]、页=[X,Y]
  // → 增长={Y}（未增长的 X 不入候选——尾锚对齐法的误计形态）；持平 → 空。
  const oldSig = sigOf("旧轮回复", "");
  const prevItems: Item[] = [{ kind: "assistant", id: "p1", text: "旧轮回复", reasoning: "", streaming: false }];
  const grownPage: Item[] = [{ kind: "assistant", id: "q1", text: "旧轮回复", reasoning: "", streaming: false }, { kind: "assistant", id: "q2", text: BODY, reasoning: REASONING, streaming: false }];
  eq((assistantPageTwinGrowth(prevItems, grownPage).get(sig) ?? 0), 1, "差集：增长区含新结算轮签名");
  const prevX: Item[] = [{ kind: "assistant", id: "p2", text: BODY, reasoning: REASONING, streaming: false }];
  const pageXY: Item[] = [{ kind: "assistant", id: "q3", text: BODY, reasoning: REASONING, streaming: false }, { kind: "assistant", id: "q4", text: "另一条", reasoning: "", streaming: false }];
  eq((assistantPageTwinGrowth(prevX, pageXY).get(sig) ?? 0), 0, "未增长的同文行不入候选（差集精确于尾锚对齐）");
  eq((assistantPageTwinGrowth(prevX, pageXY).get(sigOf("另一条", "")) ?? 0), 1, "真增长行入候选");
  eq((assistantPageTwinGrowth(prevItems, prevItems).get(oldSig) ?? 0), 0, "页与 prev 持平 → 增长为空（零份防线）");

  // multiset 配额：页增长 N 份至多折 N 份。
  const consumed = new Map<string, number>();
  const row = (id: string): Item => ({ kind: "assistant", id, text: BODY, reasoning: REASONING, streaming: false, wasStreamed: true });
  eq(assistantLiveRowPageTwin(row("a:t:0"), growth, consumed, new Set()), true, "第 1 份同文：折（配额 1）");
  eq(assistantLiveRowPageTwin(row("a:t:1"), growth, consumed, new Set()), false, "第 2 份同文：配额耗尽不折（独立消息面保留）");
}

// ── R3-E：prepend 形态（首页落空前缀折叠；旧区 prepend scope 纪律）────────────
console.log("\nR3-E: prepend 形态");
{
  let s: State = reducer(initialState, { type: "reset" });
  s = settledLiveTurn(s);
  s = reducer(s, { type: "history_prepend", items: pageItems(), removeIds: [], startTurn: 0, totalTurns: 3, hasOlder: false });
  eq(bodiesWithText(s, BODY).length, 1, "prepend 空前缀：同文页行折叠 live 面（恰一份）");

  let s2: State = reducer(initialState, { type: "reset" });
  s2 = reducer(s2, { type: "history_replace", items: pageItems(), startTurn: 0, totalTurns: 2, hasOlder: false, revision: 8201, digest: "d-r3-e" });
  s2 = settledLiveTurn(s2, { userText: "旧区 prepend 场景的独立问题" });
  s2 = reducer(s2, { type: "history_prepend", items: [{ kind: "assistant", id: "h9-0", text: "更旧区的历史回复", reasoning: "", streaming: false }], removeIds: [], startTurn: 0, totalTurns: 3, hasOlder: false });
  eq(bodiesWithText(s2, BODY).length, 2, "旧区 prepend（页在替换区之前落位）：live 行保留（scope 纪律——页行+live 独立消息=2，误折成 1 即越界红）");
}

// ── R3-D：渲染不因源而异——折叠只移除 live 面，页面行字段原样 ────────────────
console.log("\nR3-D: 页面行字段保真（附件/检索面不因折叠受损）");
{
  let s: State = reducer(initialState, { type: "reset" });
  s = settledLiveTurn(s);
  const richPage = historyMessagesToItems([
    { role: "user", content: PROMPT, messageId: USER_MSG_ID },
    { role: "assistant", content: BODY, reasoning: REASONING, messageId: MSG_ID, workDurationMs: 42000, createdAt: 1_766_000_000_000 },
  ] as unknown as HistoryMessage[], "h", 0).items;
  s = reducer(s, { type: "history_rebase", items: richPage, startTurn: 0, totalTurns: 3, hasOlder: false });
  const kept = assistantRows(s)[0];
  eq(kept?.workDurationMs, 42000, "页面行 workDurationMs 原样（渲染数据不因源而异）");
  eq(kept?.createdAt, 1_766_000_000_000, "页面行 createdAt 原样");
  eq(kept?.messageId, MSG_ID, "页面行 durable id 原样");
}

console.log(`\ntl2256r3 assistant body dual-render: ${passed} passed, ${failed} failed`);
if (failed > 0) process.exitCode = 1;
