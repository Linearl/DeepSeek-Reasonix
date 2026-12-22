// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2413-ref-summary-identity.test.ts
//
// tl2413（批 B）A31：消息身份关联（reducer 面）——发送现场的只读摘要
// （refSummary）挂在乐观行上，随 tl2256 R4 贯通的 submissionId → messageId
// 链原位迁移（tagOptimisticUserMessageId spread 保留），确认替换临时行不串
// 给下一条相同正文。
//
// B21 对偶：①不按「最后一条正文相同」补卡——同文两条只有带摘要那条有
// refSummary，reducer 不给无摘要行补挂；②不用「目标标签+正文摘要」当绑定键
// ——键=submissionId/messageId（行内字段），不存在第三种键。

import { initialState, reducer, type Item, type State } from "../lib/useController";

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

const SAME_TEXT = "对照 {1} 检查 {3}，结论再回到 {1}。";
const SUMMARY_A = "v1|2|session:topic_1:联网调研1:addr|project:g1:常用组";
const SUB_A = "sub-a";
const SUB_B = "sub-b";
const MSG_A = "01JZR4REFBAAAAAAAAAAAAAAAAAAA";
const MSG_B = "01JZR4REFBBBBBBBBBBBBBBBBBBBB";

process.stdout.write("\nA31 基线记录：tl2256 R4 已滚合（864dd55f8e 在 main-v2-stable），本测试基线=wt 起点 f2db3be562\n");

process.stdout.write("\nA31-1 摘要随乐观行挂载；同文两条只有带摘要那条有\n");
{
  // 先发一条带摘要的（正文含 {1}），再发一条正文完全相同但不带摘要的。
  let s = reducer(initialState, { type: "reset" });
  s = reducer(s, { type: "user", text: SAME_TEXT, seq: 0, submissionId: SUB_A, refSummary: SUMMARY_A } as never);
  s = reducer(s, { type: "user", text: SAME_TEXT, seq: 1, submissionId: SUB_B } as never);
  const rows = userRows(s);
  eq(rows.length, 2, "同文两条都物化（tl2256：不同 submissionId 的同文连续发送合法）");
  eq(rows[0].refSummary, SUMMARY_A, "带摘要那条挂 refSummary");
  eq(rows[1].refSummary, undefined, "红（B21）：无摘要行不得按同文补挂 refSummary");
}

process.stdout.write("\nA31-2 受理回执后摘要随 messageId 原位迁移（不追加、不串行）\n");
{
  let s = reducer(initialState, { type: "reset" });
  s = reducer(s, { type: "user", text: SAME_TEXT, seq: 0, submissionId: SUB_A, refSummary: SUMMARY_A } as never);
  s = reducer(s, { type: "user", text: SAME_TEXT, seq: 1, submissionId: SUB_B } as never);
  s = reducer(s, { type: "turn_admitted", turnId: "turn-a", submissionId: SUB_A, messageId: MSG_A } as never);
  let rows = userRows(s);
  eq(rows.length, 2, "确认替换=原位更新不追加");
  eq(rows[0].messageId, MSG_A, "第一行拿到 messageId");
  eq(rows[0].refSummary, SUMMARY_A, "摘要随行保留（messageId 迁移载体）");
  eq(rows[1].messageId, undefined, "第二行不受第一行受理影响");

  s = reducer(s, { type: "turn_admitted", turnId: "turn-b", submissionId: SUB_B, messageId: MSG_B } as never);
  rows = userRows(s);
  eq(rows.length, 2, "两条各自受理后仍两行");
  eq(rows[0].messageId, MSG_A, "第一行身份不变");
  eq(rows[0].refSummary, SUMMARY_A, "第一行摘要不变");
  eq(rows[1].messageId, MSG_B, "第二行拿到自己的 messageId");
  eq(rows[1].refSummary, undefined, "红（B21）：第二行摘要不得从第一行串过来");
}

process.stdout.write("\nA31-3 无摘要行受理后同样不补挂（键=submissionId 精确相等）\n");
{
  let s = reducer(initialState, { type: "reset" });
  s = reducer(s, { type: "user", text: SAME_TEXT, seq: 0, submissionId: SUB_B } as never);
  s = reducer(s, { type: "turn_admitted", turnId: "turn-b", submissionId: SUB_B, messageId: MSG_B } as never);
  const rows = userRows(s);
  eq(rows[0].messageId, MSG_B, "无摘要行正常受理");
  eq(rows[0].refSummary, undefined, "无摘要行受理后依旧无摘要（不虚构）");
}

process.stdout.write("\nA31-4 迟到回执键不匹配=不串线（失败/取消/旧会话回执形态）\n");
{
  let s = reducer(initialState, { type: "reset" });
  s = reducer(s, { type: "user", text: SAME_TEXT, seq: 0, submissionId: SUB_A, refSummary: SUMMARY_A } as never);
  s = reducer(s, { type: "turn_admitted", turnId: "turn-x", submissionId: "sub-stale-epoch", messageId: "01JZSTALEAAAAAAAAAAAAAAAAAA" } as never);
  const rows = userRows(s);
  eq(rows[0].messageId, undefined, "迟到回执不命中任何行");
  eq(rows[0].refSummary, SUMMARY_A, "摘要未被迟到回执扰动");
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
