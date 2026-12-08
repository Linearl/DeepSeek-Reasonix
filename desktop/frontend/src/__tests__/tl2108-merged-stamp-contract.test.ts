// Run: npx tsx src/__tests__/tl2108-merged-stamp-contract.test.ts
//
// tl2108 验收 3 —— 双端契约对偶（破坏即红）。Go 侧 writer
// (internal/control/inbox_merge.go mergeInboxEnvelope) 与 TS 侧 parser
// (components/MergedMessageCard.tsx parseMergedMessage) 是两处独立手写的
// 字面（标题行 + 分段头前缀）——字节级双真相源。golden 文件
// (internal/control/testdata/merged-message-stamp-golden.json) 收录 Go
// writer 的真实输出字节（多分段带来源/无来源/混合多行/嵌套载体重合并展平），
// 本测试把每个 golden body 喂进 parseMergedMessage：Go 侧改 stamp 格式 →
// Go golden 比对测试红；TS 侧改正则/前缀 → 本测试红。任一侧漂移即红，
// 禁止在 TS 正则上打容错变体补丁（修法纪律）。

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

import { parseMergedMessage } from "../components/Message";

const goldenPath = join(dirname(fileURLToPath(import.meta.url)), "..", "..", "..", "..", "internal", "control", "testdata", "merged-message-stamp-golden.json");
const golden = JSON.parse(readFileSync(goldenPath, "utf8")) as {
  comment: string;
  cases: { name: string; count: number; body: string }[];
};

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

console.log("\ntl2108 merged stamp contract (Go writer bytes -> TS parse)");

for (const golden_case of golden.cases) {
  const parsed = parseMergedMessage(golden_case.body);
  ok(parsed !== null, `[${golden_case.name}] Go writer bytes are recognised by TS parseMergedMessage`);
  assert.ok(parsed, `case ${golden_case.name} must parse`);
  ok(parsed.title === golden_case.body.split("\n", 1)[0]?.trim(),
    `[${golden_case.name}] title row round-trips verbatim (${parsed.title})`);
  ok(parsed.count === golden_case.count,
    `[${golden_case.name}] parsed count ${parsed.count} == golden count ${golden_case.count}`);
  ok(parsed.segments.length === golden_case.count,
    `[${golden_case.name}] every golden segment is split out (${parsed.segments.length})`);
  ok(parsed.segments.every((segment) => segment.header.startsWith("── 合并自 inbox 条目 ")),
    `[${golden_case.name}] every segment header keeps the Go 合并自 inbox 条目 prefix`);
  ok(parsed.segments.every((segment) => !segment.body.includes("[合并消息 ×")),
    `[${golden_case.name}] no nested title line survives flattening`);
  ok(parsed.segments.every((segment) => segment.body.trim().length > 0),
    `[${golden_case.name}] every segment keeps its verbatim body`);
}

// 护栏（tl2108 验收 5）：非合并形态绝不误折——普通 14 行 clamp 轨与
// collab 卡片轨都依赖 parseMergedMessage 对普通/跨会话文本返回 null。
ok(parseMergedMessage("ordinary user text") === null, "ordinary user text never parses as merged");
ok(parseMergedMessage("[跨会话消息] 来自 contact_id=sc_a → 发至 contact_id=sc_b\n正文") === null,
  "a collab-stamped delivery never parses as merged (collab card rail owns it)");
ok(parseMergedMessage("[合并消息 ×2]\n\n── 合并自 inbox 条目 x ──\n正文")?.count === 1,
  "stale title count is replaced by the real segment count");

console.log(`\n${passed} checks passed, ${failed} failed`);
if (failed > 0) process.exit(1);
