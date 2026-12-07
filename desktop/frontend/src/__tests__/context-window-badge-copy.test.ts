// Run: tsx src/__tests__/context-window-badge-copy.test.ts
// tl2057 守护：上下文窗口徽章文案精简（A 组 6 态缩 2~3 字 + C 组「回退全量」，
// 用户 20261206 拍板方案一「直白系」）。双态验证——
//   ① 文案映射：三语言 locale 值 = 定稿短文案（改回旧文案/漏改语言此处必红）；
//   ② 判定与 tone：contextWindowStatus 逐态 {tone,key} 不变（改判定条件、
//      短路顺序或 tone 此处必红）。
// 另守：title 全称键存在且携带全称/进度/条件（短徽章不丢信息）；C 组解释
// title 原文保留（口径信息不丢）。

import { contextWindowStatus } from "../lib/contextPanelUtils";
import { en, type DictKey } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";

let passed = 0;
let failed = 0;

function eq(a: unknown, b: unknown, label: string) {
  if (JSON.stringify(a) === JSON.stringify(b)) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}: expected ${JSON.stringify(b)}, got ${JSON.stringify(a)}\n`);
    failed += 1;
  }
}

function ok(condition: boolean, label: string) {
  if (condition) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

console.log("\ncontext window badge copy (tl2057)");

// ── ① 判定与 tone 不变：逐态 + 边界（compactPct=80 示例） ──────────────
eq(contextWindowStatus(33, 80), { tone: "good", key: "context.windowStatusHealthy" }, "healthy stays the fallback state");
eq(contextWindowStatus(69, 80), { tone: "good", key: "context.windowStatusHealthy" }, "just below watch band (compact line - 11) stays healthy");
eq(contextWindowStatus(70, 80), { tone: "notice", key: "context.windowStatusWatch" }, "watch boundary: usage = compact line - 10");
eq(contextWindowStatus(79, 80), { tone: "notice", key: "context.windowStatusWatch" }, "one below compact line keeps notice tone");
eq(contextWindowStatus(80, 80), { tone: "warn", key: "context.windowStatusPastCompact" }, "compact-line boundary flips to warn");
eq(contextWindowStatus(89, 80), { tone: "warn", key: "context.windowStatusPastCompact" }, "below 90 keeps past-compact key");
eq(contextWindowStatus(90, 80), { tone: "warn", key: "context.windowStatusNearLimit" }, "near-limit boundary: usage = 90");
eq(contextWindowStatus(100, 80), { tone: "warn", key: "context.windowStatusNearLimit" }, "usage = 100 is still near-limit: over-limit is strict > 100");
eq(contextWindowStatus(101, 80), { tone: "warn", key: "context.windowStatusOverLimit" }, "over-limit boundary: usage > 100");
eq(contextWindowStatus(140, 80), { tone: "warn", key: "context.windowStatusOverLimit" }, "over-limit state keeps warn tone");

// ── ② A 组短文案逐态（zh / en / zh-TW，方案一「直白系」定稿） ────────────
const shortCopy: Array<{ key: DictKey; zh: string; en: string; zhTW: string; maxLength: number }> = [
  { key: "context.windowStatusHealthy", zh: "充足", en: "OK", zhTW: "充足", maxLength: 3 },
  { key: "context.windowStatusWatch", zh: "待压缩", en: "Soon", zhTW: "待壓縮", maxLength: 3 },
  { key: "context.windowStatusPastCompact", zh: "到阈值", en: "At line", zhTW: "到閾值", maxLength: 3 },
  { key: "context.windowStatusNearLimit", zh: "近上限", en: "Near cap", zhTW: "近上限", maxLength: 3 },
  { key: "context.windowStatusOverLimit", zh: "已超限", en: "Over", zhTW: "已超限", maxLength: 3 },
  // 压缩中：进度 N/M 挪进 title，徽章恒短（总数未知与已知同文案）。
  { key: "context.windowStatusCompacting", zh: "压缩中", en: "Compacting", zhTW: "壓縮中", maxLength: 3 },
];
for (const row of shortCopy) {
  eq(zh[row.key], row.zh, `zh ${row.key} = 「${row.zh}」`);
  eq(en[row.key], row.en, `en ${row.key} = "${row.en}"`);
  eq(zhTW[row.key], row.zhTW, `zhTW ${row.key} = 「${row.zhTW}」`);
  ok([...zh[row.key]].length <= row.maxLength, `zh ${row.key} is within ${row.maxLength} chars`);
}

// ── ③ hover title 全称（短徽章不丢信息） ──────────────────────────────
const titlePresence: Array<{ key: DictKey; full: string }> = [
  { key: "context.windowStatusHealthyTitle", full: "上下文充足" },
  { key: "context.windowStatusWatchTitle", full: "即将压缩" },
  { key: "context.windowStatusPastCompactTitle", full: "已到压缩阈值" },
  { key: "context.windowStatusNearLimitTitle", full: "接近窗口上限" },
  { key: "context.windowStatusOverLimitTitle", full: "已超过窗口上限" },
];
for (const row of titlePresence) {
  ok(zh[row.key].startsWith(row.full), `zh ${row.key} carries the full name「${row.full}」`);
  ok(zhTW[row.key].length > 0 && en[row.key].length > 0, `en/zhTW ${row.key} exist`);
}
eq(zh["context.windowStatusPastCompactTitle"], "已到压缩阈值：窗口 × 压缩比", "zh past-compact title matches the approved wording");
eq(zh["context.windowStatusCompactingTitle"], "正在压缩…{done}/{total}", "zh compacting title carries the N/M progress");
eq(zh["context.windowStatusCompactingTitleUnknown"], "正在压缩", "zh compacting-unknown title carries the full name");
ok(en["context.windowStatusCompactingTitle"].includes("{done}/{total}"), "en compacting title carries the N/M progress");
ok(zhTW["context.windowStatusCompactingTitle"].includes("{done}/{total}"), "zhTW compacting title carries the N/M progress");

// ── ④ C 组「回退全量」+ 解释 title 保留（口径信息不丢） ─────────────────
eq(zh["context.projectionInvalid"], "回退全量", "zh projection badge = 「回退全量」");
eq(zhTW["context.projectionInvalid"], "回退全量", "zhTW projection badge = 「回退全量」");
eq(en["context.projectionInvalid"], "Fallback", "en projection badge = \"Fallback\"");
eq(zh["context.projectionInvalidTitle"], "投影失效中：读数为未投影的全量记录（{canonical}），下轮自动重建", "zh projection explanation title is preserved verbatim");
eq(zhTW["context.projectionInvalidTitle"], "投影失效中：讀數為未投影的全量記錄（{canonical}），下輪自動重建", "zhTW projection explanation title is preserved verbatim");
eq(en["context.projectionInvalidTitle"], "Projection invalid: the readout is the unprojected full transcript ({canonical}); it rebuilds automatically", "en projection explanation title is preserved verbatim");

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
