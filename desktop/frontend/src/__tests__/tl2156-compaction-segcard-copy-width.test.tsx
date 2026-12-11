// Run: tsx src/__tests__/tl2156-compaction-segcard-copy-width.test.tsx
//
// tl2156（用户报障四问之 1+3）分段进度悬浮卡三点验收（前端半）：
//  ① 文案去 tokens 冗余：segTokens/segOutput 三语模板无「tokens」字样
//    （用户口径「输入约 xxK 就行，不需要写 tokens，输出也一样」）；
//  ② 完成态实测：done 段输出行走 segOutputDone——无「约」无「~」（Go 半已把
//    provider completion tokens 回填进 segmentDone）；非 done 段保持「约」；
//    输入侧恒为 planner 体量估计（无实测替代），保留「约/~」——估计不冒充实测；
//  ③ 宽度约束：行挂 tooltip__segments-row / 标题挂 tooltip__segments-title，
//    styles.css 对应规则以 max-width:0 钳断 min-content 传播 + 单行省略号
//    截断，行永不溢出 .tooltip 卡边（20261210 用户截图的溢出重叠现场）。
//    jsdom/node 渲染无布局引擎（scrollWidth 恒 0，DOM 级断言恒真=假绿），
//    宽度验收以「挂类断言 + CSS 规则源断言」组合钉住：摘任一半即红。
//  locale 口径：renderToStaticMarkup 环境下 detectLocale 读 node navigator
//  （en-US）→ 行为断言以 en 渲染为准；三语「约/~」存在性在模板层（locale
//  对象）逐条钉。分支选键逻辑与 locale 无关，en 断言已覆盖。
//  回归：tl2157 失败态（err_type 行）/tl2146 时间行/tl2134 标题状态机与本件
//  正交——本件只改 CompactionSegmentsCard 文案与行类，独立复跑三套件即证。
// 破坏即红对偶：
//  - 恢复旧模板（segTokens/segOutput 含 tokens）→ ①红；
//  - done 行回退 segOutput（恒带约/~）→ ②红；
//  - 摘行类或删 CSS 规则 → ③红。

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import type { CompactionItem } from "../lib/transcriptRows";
import { CompactionSegmentsCard } from "../components/TranscriptCards";
import { LocaleProvider } from "../lib/i18n";
import { en } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";

let passed = 0;
let failed = 0;
function ok(cond: boolean, label: string) {
  if (cond) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

type Seg = NonNullable<CompactionItem["segments"]>[number];
// 现场形态复刻（20261210 截图：done 段带全列；running/pending 段 Go 侧不填
// outputTokens——wire 形态恒 absent，此处同形）。
const segments: Seg[] = [
  { index: 1, status: "done", messages: 66, tokens: 128_300, outputTokens: 3534 },
  { index: 2, status: "running", messages: 64, tokens: 192_100 },
  { index: 3, status: "pending", messages: 15, tokens: 51_200 },
];

function render(segs: Seg[]): string {
  return renderToStaticMarkup(
    React.createElement(LocaleProvider, null,
      React.createElement(CompactionSegmentsCard, { segments: segs })));
}

// ── ① 文案去 tokens 冗余（三语模板断言，破坏即红：恢复旧模板即红）─────────
{
  process.stdout.write("copy: seg templates carry no redundant 'tokens' word (zh/en/zh-TW)\n");
  for (const [name, table] of [["zh", zh], ["en", en], ["zh-TW", zhTW]] as const) {
    const t = table as unknown as Record<string, string>;
    const inTpl = t["compaction.segTokens"];
    const outTpl = t["compaction.segOutput"];
    assert.ok(typeof inTpl === "string" && inTpl.length > 0, `${name}: segTokens key exists`);
    assert.ok(typeof outTpl === "string" && outTpl.length > 0, `${name}: segOutput key exists`);
    ok(!inTpl.includes("tokens"), `${name}: segTokens has no "tokens" word (${inTpl})`);
    ok(!outTpl.includes("tokens"), `${name}: segOutput has no "tokens" word (${outTpl})`);
    ok(/\{\s*n\s*\}/.test(inTpl), `${name}: segTokens keeps the {n} slot`);
  }
  const doneKeys = [zh, en, zhTW].map((table) => (table as unknown as Record<string, string>)["compaction.segOutputDone"]);
  ok(doneKeys.every((v) => typeof v === "string" && v.length > 0), "segOutputDone key exists in all three locales");
  ok(doneKeys.every((v) => !v.includes("约") && !v.includes("~") && !v.includes("tokens")), `done key states actuals only: ${JSON.stringify(doneKeys)}`);
}

// ── ② 完成态实测：done 无约/~、进行态估计标记保持 ─────────────────────────
{
  process.stdout.write("done-actual: done row renders the actual without ~; input leg keeps the estimate marker\n");
  const html = render(segments);
  ok(html.includes("3.5K out"), `done row states the actual (3.5K out) — got: ${html.slice(0, 260)}`);
  ok(!html.includes("~3.5K"), "done row drops the ~ estimate marker on the output leg");
  ok(html.includes("~128.3K in"), `input leg keeps ~ (planner estimate): ${/~[\d.]+[KM]? in/.exec(html)?.[0]}`);
  ok(!html.includes("tokens"), "no 'tokens' word anywhere on the rendered rows");
}

// 对偶腿：running/pending 段 Go 侧不填 outputTokens（wire 恒 absent）→ 无输出列。
{
  process.stdout.write("done-actual: in-flight rows carry no output leg (wire keeps outputTokens absent until done)\n");
  const html = render(segments);
  const runningRow = /#2[\s\S]*?(?=<span class="tooltip__thoughtcard-row tooltip__segments-row"|#3)/.exec(html)?.[0] ?? "";
  ok(runningRow.length > 0 && !runningRow.includes("out<") && !runningRow.includes("输出"), "running row has no output leg");
}

// 防御对偶：万一未来非 done 段带上 outputTokens（so far 估计），仍须走「约/~」。
{
  process.stdout.write("done-actual: a hypothetical in-flight output value keeps the estimate branch; same value on done renders the actual\n");
  const runningHtml = render([{ index: 9, status: "running", messages: 5, tokens: 900, outputTokens: 120 }]);
  ok(runningHtml.includes("~120 out"), "running-with-output row keeps ~120 out (estimate branch intact)");
  const doneHtml = render([{ index: 9, status: "done", messages: 5, tokens: 900, outputTokens: 120 }]);
  ok(!doneHtml.includes("~120") && doneHtml.includes("120 out"), "same value on a done row renders the actual");
}

// ── ③ 宽度约束：挂类断言（摘类即红）─────────────────────────────────────
{
  process.stdout.write("width: rows mount the constraint classes (tooltip__segments-row / --title / --segments)\n");
  const html = render(segments);
  ok(html.includes("tooltip__thoughtcard--segments"), "container carries the --segments modifier");
  ok((html.match(/tooltip__segments-row/g) ?? []).length === 3, `all three segment rows carry tooltip__segments-row, got ${(html.match(/tooltip__segments-row/g) ?? []).length}`);
  ok(html.includes("tooltip__segments-title"), "title row carries tooltip__segments-title");
}

// CSS 规则源断言（渲染无布局引擎——scrollWidth 断言恒真=假绿；规则存在性 +
// 挂类是诚实的组合钉）。破坏即红：删规则即红。
{
  process.stdout.write("width: styles.css clamps min-content propagation and truncates with ellipsis\n");
  const css = readFileSync(new URL("../styles.css", import.meta.url), "utf8");
  const start = css.indexOf(".tooltip__segments-title,\n.tooltip__segments-row");
  ok(start >= 0, "tl2156 rule block present in styles.css");
  if (start >= 0) {
    const blockStart = css.indexOf("{", start);
    const blockEnd = css.indexOf("}", css.indexOf("text-overflow", blockStart));
    const block = css.slice(blockStart, blockEnd);
    ok(block.includes("max-width: 0"), "rule clamps intrinsic width propagation (max-width: 0)");
    ok(block.includes("min-width: 100%"), "rule restores the actual width (min-width: 100%)");
    ok(block.includes("overflow: hidden"), "rule clips overflow (overflow: hidden)");
    ok(block.includes("text-overflow: ellipsis"), "rule truncates with ellipsis");
    ok(block.includes("display: block"), "rule switches the row to a block so ellipsis applies");
  }
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
