// tl2434 验收：分清「改动文件」（真实差异记录）与「工具记录」（调用计数）。
//
// 验收矩阵第 1 行：15 次无路径调用 + 部分差异 2 文件 +62 −0，再测仅读取、
// 完整零改动、完全无记录——两个来源可区分；只有完整记录足以证实时才表示
// 零改动；无证据不写零。
// 反例守卫：把路径 0 显示为「改动 0 文件」或恢复「已统计 N 个文件」措辞时，
// 混合样本断言必须报错。
//
// Run: node scripts/tsx-test.mjs src/__tests__/tl2434-turn-source-labels.test.ts

import assert from "node:assert/strict";
import { preloadLocale, tFor } from "../lib/i18n";
import { turnTally, turnTallyText } from "../lib/turnToolTally";
import { mergeTurnResult, turnChangeText, turnCheckState, turnCheckText } from "../lib/turnResult";
import { buildTurnEditList, turnEditListHeader } from "../lib/turnEditList";
import type { Item } from "../lib/useController";
import type { TurnChanges } from "../lib/types";

await preloadLocale("zh");
await preloadLocale("en");
const zhT = tFor("zh");
const enT = tFor("en");

let passed = 0;
let failed = 0;
function check(label: string, fn: () => void) {
  try {
    fn();
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } catch (err) {
    process.stdout.write(`  FAIL  ${label}\n      ${err}\n`);
    failed += 1;
  }
}

let toolSeq = 0;
function tool(name: string, args: Record<string, unknown> = {}): Item {
  toolSeq += 1;
  return { kind: "tool", id: `t${toolSeq}`, name, args: JSON.stringify(args), readOnly: false, status: "done" };
}

// 15 次无路径调用：exec/bash 类改文件不走 path 参数——工具参数里提取不到
// 路径，不构成「改动 0 文件」的证据。
const noPathCalls: Item[] = Array.from({ length: 15 }, (_, i) => tool("exec_command", { command: `patch -p${i} < fix.patch` }));

// 部分差异记录：2 个文件 +62 −0，coverage=partial（归属不全）。
const partialDiff: TurnChanges = {
  id: "0:2", turn: 2, coverage: "partial", added: 62, removed: 0,
  files: [
    { path: "src/a.ts", kind: "modify", added: 60, removed: 0 },
    { path: "src/b.ts", kind: "create", added: 2, removed: 0 },
  ],
  reasons: ["unattributed"],
};
const partialSummary = mergeTurnResult(undefined, { verdict: "partial", diff: partialDiff, verifications: [] }, "turn-2", 2);

console.log("\ntl2434 turn source labels");

// ── 混合样本：15 次无路径调用 × 部分差异 2 文件 ─────────────────────────────

check("混合样本：工具统计计 15 工具、识别路径 0", () => {
  const tally = turnTally(noPathCalls);
  assert.equal(tally.tools, 15);
  assert.equal(tally.files, 0, "工具参数提取不到路径（识别数 0，不是改动 0）");
  assert.equal(tally.searches, 0);
});

check("混合样本：工具统计文案不写「文件」不写「路径」——无证据不写零改动", () => {
  const text = turnTallyText(turnTally(noPathCalls), zhT)!;
  assert.equal(text, "15 工具 · 0 检索");
  assert.ok(!text.includes("文件"), `统计文案不得出现「文件」段（识别 0 路径时整段省略）：${text}`);
  assert.ok(!text.includes("路径"), `未识别到路径时不得出现「路径」段：${text}`);
  assert.ok(!text.includes("改动"), `工具统计不是改动记录，不得用「改动」：${text}`);
});

check("混合样本：结果行写「已记录改动 2 个文件」且保留「记录不完整」", () => {
  const text = turnChangeText(partialSummary, zhT);
  assert.equal(text, "已记录改动 2 个文件 · +62 −0 · 记录不完整");
  assert.ok(text.includes("已记录改动"), `结果行必须写明「已记录改动」：${text}`);
  assert.ok(text.includes("记录不完整"), `记录不全必须保留「记录不完整」：${text}`);
  assert.ok(!text.includes("已统计"), `「已统计」是旧口径，不得回归：${text}`);
});

check("混合样本：两个来源可区分（词汇面不相交）", () => {
  const tallyText = turnTallyText(turnTally(noPathCalls), zhT)!;
  const resultText = turnChangeText(partialSummary, zhT);
  assert.ok(resultText.includes("改动") && !tallyText.includes("改动"), "「改动」只属于结果行（差异记录）");
  assert.ok(tallyText.includes("工具") && !resultText.includes("工具"), "「工具」只属于统计行（调用计数）");
  assert.notEqual(tallyText, resultText);
});

check("混合样本：文件明细列表头同样写「已记录改动」+「记录不完整」", () => {
  const model = buildTurnEditList(partialDiff)!;
  assert.equal(turnEditListHeader(model, zhT), "已记录改动 2 个文件 · +62 −0 · 记录不完整");
});

check("混合样本（en）：文案同语义——recorded / incomplete，不写零文件", () => {
  const tallyText = turnTallyText(turnTally(noPathCalls), enT)!;
  assert.equal(tallyText, "15 tools · 0 searches");
  assert.ok(!/file/i.test(tallyText), `en tally must not mention files: ${tallyText}`);
  const resultText = turnChangeText(partialSummary, enT);
  assert.equal(resultText, "Recorded changes to 2 files · +62 −0 · incomplete records");
  assert.match(resultText, /Recorded changes to 2 files/);
  assert.match(resultText, /incomplete/i);
});

// ── 仅读取：路径可识别 → 写「识别 N 个工具路径」，仍不写「改动」 ────────────

const readOnlyCalls: Item[] = [
  tool("read_file", { path: "a.ts" }),
  tool("read_file", { path: "b.ts" }),
  tool("grep", { pattern: "TODO", path: "src" }),
  tool("read_file", { path: "a.ts" }),
];

check("仅读取：统计文案写「识别 N 个工具路径」，不写「改动」不写「文件」", () => {
  const tally = turnTally(readOnlyCalls);
  assert.equal(tally.files, 2, "grep 的范围参数不计；a.ts 去重后识别 2 路径");
  const text = turnTallyText(tally, zhT)!;
  assert.equal(text, "4 工具 · 识别 2 个工具路径 · 1 检索");
  assert.ok(text.includes("识别") && text.includes("工具路径"), `必须写「识别到的工具路径」：${text}`);
  assert.ok(!text.includes("改动"), `工具记录不是改动记录，不得用「改动」：${text}`);
  assert.ok(!/文件/.test(text), `统计行不得保留旧「N 文件」措辞：${text}`);
});

check("仅读取（en）：identified tool paths", () => {
  const text = turnTallyText(turnTally(readOnlyCalls), enT)!;
  assert.equal(text, "4 tools · identified 2 tool paths · 1 searches");
});

// ── 完整零改动：只有完整记录足以证实时才表示零 ─────────────────────────────

const zeroDiff: TurnChanges = { id: "0:3", turn: 3, coverage: "complete", added: 0, removed: 0, files: [], reasons: [] };
const zeroSummary = mergeTurnResult(undefined, { verdict: "success", diff: zeroDiff, verifications: [] }, "turn-3", 3);

check("完整零改动：完整记录可以写实「无文件净改动」（唯一的零声明场景）", () => {
  const text = turnChangeText(zeroSummary, zhT);
  assert.equal(text, "无文件净改动");
});

check("部分但零文件：不得写「无文件净改动」也不写「0 个文件」", () => {
  const summary = mergeTurnResult(undefined, { verdict: "partial", diff: { ...zeroDiff, coverage: "partial" }, verifications: [] }, "turn-3b", 3);
  const text = turnChangeText(summary, zhT);
  assert.equal(text, "改动统计不完整");
  assert.ok(!text.includes("无文件净改动"), `零文件+记录不全 ≠ 净零改动：${text}`);
  assert.ok(!text.includes("0 个文件"), `不得写「0 个文件」：${text}`);
});

// ── 完全无记录：不推断零，也不推断有 ────────────────────────────────────────

check("完全无记录：结果行为「改动统计不可用」，无任何零读数", () => {
  const text = turnChangeText(mergeTurnResult(), zhT);
  assert.equal(text, "改动统计不可用");
  assert.ok(!text.includes("0"), `无记录不得写零：${text}`);
});

check("完全无记录（en）：unavailable，不写零", () => {
  const text = turnChangeText(mergeTurnResult(), enT);
  assert.equal(text, "Change statistics unavailable");
});

// ── 检查记录与文件数互不替代（验收第 4 行的「文件数不替代检查结果」） ────────

check("混合样本：文件数 2 与「未记录检查」并存，互不替代", () => {
  const state = turnCheckState(partialSummary);
  assert.equal(state.status, "none");
  assert.equal(turnCheckText(partialSummary, zhT), "未记录检查");
  assert.equal(turnChangeText(partialSummary, zhT), "已记录改动 2 个文件 · +62 −0 · 记录不完整");
});

if (failed > 0) {
  process.stdout.write(`\n${failed} failed, ${passed} passed\n`);
  process.exit(1);
}
process.stdout.write(`\n  PASS  tl2434 turn source labels suite (${passed} assertions)\n`);
