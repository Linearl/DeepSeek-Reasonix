// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2256r2-steer-rebuild-pairing.test.ts
//
// tl2256 R2（包159/2030 观察期内复发）：同屏双绘新形态——完整多工具份 + 缩略份
// （↪ 引导气泡，含附件缩略图）。数据层 user 单条 = 纯前端双源渲染。
//
// 通道隔离缺口（本件定位）：steer/引导消费时刻的 723 配对只认 inboxItemId，
// 而历史通道的 steer 行（desktop/internal/desktop/history/history_notice_rows.go
// SteerRows → HistoryMessage{Role:"notice", Content:"↪ "+text}）**既不带
// inboxItemId 也不带 messageId**。表面重建（切 tab / 投影器 reset / tl2313
// 空闲刷新 → history_replace/rebase）后，收据时刻气泡（guidance_bubble，带
// inboxItemId）被整表抹掉、页内 steer notice 无任何持久键——注入未消费的
// steer 转下回合输入时（任务723 的 injected-but-unconsumed 形态），配对脱靶：
// ↪ 气泡不降级（全文+附件缩略图 = 缩略份）+ user_input 物化实体行（完整份）
// 同屏双份。K9（tl2256 R1）只覆盖 user 行 id 面，notice 通道不在其内——
// 第二条渲染通道未走同一闸。
//
// 验收（tl2256 R2 追加 + 本件落地面）：
//   R2-A 重建面配对兜底：页内 steer notice（无 inboxItemId，同文）+ 消费
//        user_input(itemId,messageId) → notice 降级（steerDeferred）+ 实体行
//        steerProvenance + user 行恰 1 —— 单份全文渲染。
//   R2-B 破坏即红对偶：同形态但页内 notice 异文 → 不跨文配对（另一条消息
//        的 ↪ 气泡绝不因本次消费被降级），实体行无 ↪ 标。
//   R2-C 主键回归：live 收据气泡（带 inboxItemId）→ 同 id 消费 → 降级照旧
//        （现状语义逐字节，主键优先于兜底）。
//   R2-D 不抢配：同文 ↪ 气泡带**别的** inboxItemId → 本次消费不降级它
//        （文本永不偷配带 id 气泡）；typed 重复（无 itemId）不入配对路径。
//   R2-E DOM 形态：降级后的 ↪ 占位不渲染正文与附件缩略图（单份渲染的
//        视觉面）；未降级气泡渲染正文（附件缩略图仅随全文份出现的现场形态）。
//   R1 回归锚：announce(messageId) → rebase 同 id display-form 页行 → 单挂
//        （tl2256 身份闸不回退）。

import { initialState, reducer, type Item, type State } from "../lib/useController";
import type { WireEvent } from "../lib/types";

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
const steerNotices = (s: State): Extract<Item, { kind: "notice" }>[] => s.items.filter((i): i is Extract<Item, { kind: "notice" }> => i.kind === "notice" && i.text.startsWith("↪ "));

const MSG_ID = "01JZTL2256R2AAAAAAAAAAAAAAA";
const ITEM_ID = "inbox-item-tl2256r2";
const STEER_BODY = "补一张截图佐证 @[screenshot](.reasonix/attachments/20261217-230612.png) 然后继续";

// tl2356：fixture 走 wire 真键 messageId（eventwire `json:"messageId"`），不走前端曾误写的 msgId。
function userInput(text: string, opts: { messageId?: string; itemId?: string; seq?: number } = {}): WireEvent {
  const ev: Record<string, unknown> = { kind: "user_input", turnId: "turn-tl2256r2", text, seq: opts.seq };
  if (opts.itemId) ev.itemId = opts.itemId;
  if (opts.messageId) ev.messageId = opts.messageId;
  if ("msgId" in ev) throw new Error("fixture 形态破坏：user_input 事件不得携带旧键 msgId（wire 真键=messageId）");
  return ev as unknown as WireEvent;
}

// ── R2-A：重建面配对兜底（修前红）────────────────────────────────────────────
console.log("\nR2-A: 重建面（页内 steer notice 无 inboxItemId）→ 消费降级不脱靶");
{
  let s: State = reducer(initialState, { type: "reset" });
  // 收据时刻：live ↪ 气泡（带 inboxItemId）。
  s = reducer(s, { type: "guidance_bubble", text: STEER_BODY, inboxItemId: ITEM_ID } as never);
  eq(steerNotices(s).length, 1, "收据气泡上屏（live，带 inboxItemId）");
  eq(steerNotices(s)[0]?.inboxItemId, ITEM_ID, "live 气泡携带配对键");

  // 表面重建：注入未消费的 steer 已持久化为 steer 消息 → 页内 notice 行
  // （SteerRows 形态：Content "↪ "+text，无 inboxItemId / 无 messageId），
  // 整表 replace 抹掉 live 气泡。页内无 user 行（steer 未成为回合输入）。
  const rebuiltPage: Item[] = [{ kind: "notice", id: "h7-0", level: "info", text: `↪ ${STEER_BODY}` }];
  s = reducer(s, { type: "history_replace", items: rebuiltPage, startTurn: 7, totalTurns: 40, hasOlder: false, revision: 8100, digest: "d-r2a" });
  eq(steerNotices(s).length, 1, "重建后页内 ↪ notice 在屏（无配对键）");
  eq(steerNotices(s)[0]?.inboxItemId, undefined, "页内 steer notice 不带 inboxItemId（SteerRows 现状形态）");

  // 消费：该 inbox 项转下回合输入（announce 带 itemId+messageId）。
  s = reducer(s, { type: "event", e: userInput(STEER_BODY, { itemId: ITEM_ID, messageId: MSG_ID, seq: 453100 }) });
  eq(userRows(s).length, 1, "实体行物化（恰 1 条 user 行）");
  eq(steerNotices(s)[0]?.steerDeferred, true, "R2-A：页内 ↪ 气泡降级为占位（修前红：脱靶不降级=全文+实体行双份）");
  eq(userRows(s)[0]?.steerProvenance, true, "实体行带 ↪ 出处标（配对命中语义保持）");
  eq(userRows(s)[0]?.messageId, MSG_ID, "实体行携带 durable id");
}

// ── R2-B：破坏即红对偶（异文不跨配）──────────────────────────────────────────
console.log("\nR2-B: 破坏即红对偶（页内 notice 异文 → 不降级、实体行无 ↪ 标）");
{
  let s: State = reducer(initialState, { type: "reset" });
  const rebuiltPage: Item[] = [{ kind: "notice", id: "h8-0", level: "info", text: "↪ 另一条完全不同的引导：把构建脚本换成独立缓存" }];
  s = reducer(s, { type: "history_replace", items: rebuiltPage, startTurn: 8, totalTurns: 40, hasOlder: false, revision: 8101, digest: "d-r2b" });
  s = reducer(s, { type: "event", e: userInput(STEER_BODY, { itemId: ITEM_ID, messageId: MSG_ID, seq: 453101 }) });
  ok(steerNotices(s)[0]?.steerDeferred !== true, "R2-B：异文 notice 不被本次消费降级（另一条消息的气泡保持全貌）");
  eq(userRows(s)[0]?.steerProvenance, undefined, "R2-B：实体行无 ↪ 标（无配对证据不强贴）");
  eq(userRows(s).length, 1, "R2-B：实体行照常物化（恰 1）");
}

// ── R2-C：主键回归（live 带键气泡 → 同 id 消费，现状语义）───────────────────
console.log("\nR2-C: 主键回归（live 气泡带 inboxItemId → 消费降级照旧）");
{
  let s: State = reducer(initialState, { type: "reset" });
  s = reducer(s, { type: "guidance_bubble", text: STEER_BODY, inboxItemId: ITEM_ID } as never);
  // 重建后 live 键气泡与另一条页内同文无键 notice 并存的形态：
  // 主键必须优先、兜底不得双降级。
  const page: Item[] = [
    { kind: "notice", id: "h9-0", level: "info", text: `↪ ${STEER_BODY}` },
    { kind: "notice", id: "h9-1", level: "info", text: `↪ ${STEER_BODY}`, inboxItemId: ITEM_ID },
  ];
  s = reducer(s, { type: "history_replace", items: page, startTurn: 9, totalTurns: 40, hasOlder: false, revision: 8102, digest: "d-r2c" });
  s = reducer(s, { type: "event", e: userInput(STEER_BODY, { itemId: ITEM_ID, messageId: MSG_ID, seq: 453102 }) });
  eq(steerNotices(s).filter((n) => n.steerDeferred).length, 1, "R2-C：主键命中只降级带同 id 的气泡（恰 1）");
  eq(steerNotices(s).find((n) => n.id === "h9-1")?.steerDeferred, true, "R2-C：降级的是带 inboxItemId 的页行");
  ok(steerNotices(s).find((n) => n.id === "h9-0")?.steerDeferred !== true, "R2-C：同文无键页行不被兜底二次降级（主键在场即裁决）");
}

// ── R2-D：不抢配（同文气泡带别的 itemId；typed 重复不入路径）────────────────
console.log("\nR2-D: 不抢配（带 id 气泡属别的项不偷配；typed 重复不入路径）");
{
  // 场景 1：页内同文 ↪ 气泡带**别的** inboxItemId → 本次消费不降级它。
  let s: State = reducer(initialState, { type: "reset" });
  const page: Item[] = [{ kind: "notice", id: "h10-0", level: "info", text: `↪ ${STEER_BODY}`, inboxItemId: "inbox-item-another" }];
  s = reducer(s, { type: "history_replace", items: page, startTurn: 10, totalTurns: 40, hasOlder: false, revision: 8103, digest: "d-r2d" });
  s = reducer(s, { type: "event", e: userInput(STEER_BODY, { itemId: ITEM_ID, messageId: MSG_ID, seq: 453103 }) });
  ok(steerNotices(s)[0]?.steerDeferred !== true, "R2-D：同文但带他项 id 的气泡不被文本偷配降级");
  eq(userRows(s)[0]?.steerProvenance, undefined, "R2-D：实体行无 ↪ 标（无配对命中）");

  // 场景 2：无 itemId（backend 直提 announce 形态）→ 不进配对路径。
  let s2: State = reducer(initialState, { type: "reset" });
  const page2: Item[] = [{ kind: "notice", id: "h11-0", level: "info", text: `↪ ${STEER_BODY}` }];
  s2 = reducer(s2, { type: "history_replace", items: page2, startTurn: 11, totalTurns: 40, hasOlder: false, revision: 8104, digest: "d-r2d2" });
  const beforeNotices = steerNotices(s2).length;
  s2 = reducer(s2, { type: "event", e: userInput(STEER_BODY, { messageId: "01JZTL2256R2BBBBBBBBBBBBBBB", seq: 453104 }) });
  eq(steerNotices(s2).length, beforeNotices, "R2-D：无 itemId 消费不触发任何降级（typed/direct 面）");
  eq(userRows(s2).length, 1, "R2-D：无 itemId 实体行照常物化");
}

// ── R1 回归锚：身份闸不回退（tl2256 既有形态重放）────────────────────────────
console.log("\nR1 锚: announce(messageId) → rebase 同 id display-form 页行 → 单挂");
{
  let s: State = reducer(initialState, { type: "reset" });
  s = reducer(s, { type: "event", e: userInput("summarize the incident", { messageId: MSG_ID, seq: 453105 }) });
  const pageItems: Item[] = [{ kind: "user", id: "h0-0", text: "summarize the incident (display form)", messageId: MSG_ID }];
  s = reducer(s, { type: "history_rebase", items: pageItems, startTurn: 0, totalTurns: 1, hasOlder: false });
  eq(userRows(s).length, 1, "R1 锚：K9 身份折叠单挂（tl2256 语义保持）");
}

console.log(`\ntl2256r2 steer-rebuild pairing: ${passed} passed, ${failed} failed`);
if (failed > 0) process.exitCode = 1;
