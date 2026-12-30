// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2302-table-header-min-width.test.ts
//
// tl2305（并入 tl2302 合批④）：表格换行态短中文表头断行修复的静态断言。
// 旧行为：换行规则挂在 `.transcript-shell--table-wrap .md th/td`（当时由
// 实验室开关 experimental_table_wrap 决定是否挂类），表头无最小宽度——长说明
// 列挤压下「代价」「极低」类两字表头被任意断行拆成两行。
// 修复：换行态表头保底 `min-width: calc(2em + 22px)`（两字+内边距+边框）。
// tl2594：开关退役、换行恒开——作用域前缀改为正文外壳 `.transcript-shell`
// 本身（不再有条件类），本钉的选择器随之换代；「短表头被挤成单字」由
// tl2594-table-wrap-layout-browser.test.ts 在真实浏览器里验收。
// JSDOM 无表格布局引擎，沿 context-metrics-narrow-css.test.ts（tl1129 同族）
// 的静态样式断言：规则存在性 + 作用域边界 + 破坏即红形态。

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const testDir = dirname(fileURLToPath(import.meta.url));
// Strip comments so declaration parsing never matches prose inside them.
const styles = readFileSync(resolve(testDir, "../styles.css"), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}
function eq(actual: unknown, expected: unknown, label: string) {
  ok(Object.is(actual, expected), `${label} (actual=${String(actual)}, expected=${String(expected)})`);
}

function blocksWithSelector(selector: string): string[] {
  const blocks: string[] = [];
  const rule = /([^{}]+)\{([^{}]*)\}/g;
  let match: RegExpExecArray | null;
  while ((match = rule.exec(styles)) !== null) {
    const selectors = match[1].split(",").map((part) => part.trim());
    if (selectors.includes(selector)) blocks.push(match[2]);
  }
  return blocks;
}

console.log("\ntl2305 table header min-width (换行态短表头保底；tl2594 起换行恒开)");

// ── 前提：换行态 anywhere 组仍在（长说明/长链接仍可换行）──────────────────
const wrapThTd = blocksWithSelector(".transcript-shell .md th")
  .filter((b) => /overflow-wrap:\s*anywhere/.test(b));
ok(wrapThTd.length > 0, "换行态 anywhere 组存在（长说明仍可换行的前提）");

// tl2594：专用条件类随开关退役——样式表代码面不得再有该类名。
ok(!/transcript-shell--table-wrap/.test(styles), "tl2594：专用条件类 transcript-shell--table-wrap 自样式表消失（换行恒开，直接挂正文外壳作用域）");

// ── 核心：换行态表头 min-width 保底 ──────────────────────────────────────
const thMinWidthBlocks = blocksWithSelector(".transcript-shell .md th")
  .filter((b) => /min-width:\s*calc\(\s*2em\s*\+\s*22px\s*\)/.test(b));
eq(thMinWidthBlocks.length, 1, "换行态表头挂 min-width: calc(2em + 22px)（两字+内边距+边框保底）");

// 破坏即红形态：该 min-width 只允许出现在正文外壳作用域——外壳之外的 .md
// （导出、独立渲染器）与数据格零变化。
const plainTh = blocksWithSelector(".md th").filter((b) => /min-width/.test(b));
eq(plainTh.length, 0, "外壳作用域外的 .md th 无 min-width（非对话 .md 零变化）");

const tdMinWidth = blocksWithSelector(".transcript-shell .md td")
  .filter((b) => /min-width:\s*calc/.test(b));
eq(tdMinWidth.length, 0, "数据格不带 min-width 保底（十列/长链接用例不因数据格被撑宽）");

// 虚拟化路径不动：.md-table-virtual th 保持 flex 压缩布局（min-width: 0）。
const virtualTh = blocksWithSelector(".md-table-virtual th").join("\n");
ok(/min-width:\s*0/.test(virtualTh), "虚拟化表头保持 min-width:0（不改虚拟化布局）");
const virtualWrap = styles.match(/\.md-table-virtual th[^{]*\{[^}]*min-width:\s*calc/);
ok(virtualWrap === null, "换行态保底规则未泄漏进虚拟化作用域");

console.log(`\n${passed} passed, ${failed} failed`);
process.exit(failed === 0 ? 0 : 1);
