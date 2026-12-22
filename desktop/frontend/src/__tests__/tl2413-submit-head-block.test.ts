// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2413-submit-head-block.test.ts
//
// tl2413（批 B）B-1：提交稿头部引用段解析器（R2 规则的可执行形态 + A26 剥头
// 恢复的底座）。三语模板、编号唯一性、空行停、预算、互证、形态一致性、转录
// 切分唯一 footer。

import {
  parseSubmitHeadRefBlock,
  splitTranscriptFromRemainder,
  hasTranscriptHeader,
  SUBMIT_HEAD_PARSE_BUDGET,
} from "../lib/submitHeadRefBlock";
import { zh } from "../locales/zh";
import { en } from "../locales/en";

let passed = 0;
let failed = 0;
function ok(cond: boolean, label: string, detail = "") {
  if (cond) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}${detail ? `: ${detail}` : ""}\n`);
    failed += 1;
  }
}
function eq(a: unknown, b: unknown, label: string) {
  const same = JSON.stringify(a) === JSON.stringify(b);
  ok(same, label, same ? "" : `expected ${JSON.stringify(b)}, got ${JSON.stringify(a)}`);
}

const zhPointer = (zh as Record<string, string>)["composer.sessionPointerEntry"]
  .replace("{title}", "联网调研1").replace("{contactId}", "sc_1").replace("{topicId}", "topic_1");
const zhGroup = (zh as Record<string, string>)["composer.referenceEntryTopicGroup"]
  .replace("{projectName}", "Global").replace("{title}", "1.常用");
const enPointer = (en as Record<string, string>)["composer.sessionPointerEntry"]
  .replace("{title}", "Research").replace("{contactId}", "sc_2").replace("{topicId}", "topic_2");

console.log("\ntl2413 头部解析：编号块基本形态");
{
  const submit = `{1} ${zhPointer}\n{3} ${zhGroup}\n\n对照 {{1}} 检查 {{3}}，结论再回到 {{1}}。`.replace(/\{\{/g, "{").replace(/\}\}/g, "}");
  const parsed = parseSubmitHeadRefBlock(submit);
  ok(parsed !== null, "批 A 组装形态可解析");
  eq(parsed?.lines, [`{1} ${zhPointer}`, `{3} ${zhGroup}`], "剥出两行（1,3 留空洞合法）");
  eq(parsed?.slots, [1, 3], "编号升序");
  eq(parsed?.remainder, "对照 {1} 检查 {3}，结论再回到 {1}。", "remainder=空行后的正文");
  eq(parsed?.numbered, true, "编号形态标记");
}

console.log("\ntl2413 头部解析：CRLF 兼容");
{
  const submit = `{1} ${zhPointer}\r\n\r\n问 {{1}}`.replace(/\{\{/g, "{").replace(/\}\}/g, "}");
  const parsed = parseSubmitHeadRefBlock(submit);
  ok(parsed !== null && parsed.remainder === "问 {1}", "CRLF 空行停兼容");
}

console.log("\ntl2413 头部解析：非法形态全部拒绝");
{
  eq(parseSubmitHeadRefBlock(`{0} ${zhPointer}\n\n正文`), null, "编号 0 拒绝");
  eq(parseSubmitHeadRefBlock(`{1} ${zhPointer}\n{1} ${zhGroup}\n\n正文`), null, "重复编号拒绝");
  eq(parseSubmitHeadRefBlock(`{1} 不是任何模板的行\n\n正文`), null, "编号行内容非模板拒绝");
  eq(parseSubmitHeadRefBlock(`随便一段正文\n\n第二段`), null, "纯正文=无头部");
  eq(parseSubmitHeadRefBlock(`{1} ${zhPointer}\n正文直接开始`), null, "头部后无空行终点=不可判定");
  eq(parseSubmitHeadRefBlock(`{1} ${zhPointer}\n${enPointer}\n\n正文`), null, "编号行与裸指针行混拼拒绝");
  eq(parseSubmitHeadRefBlock(""), null, "空文本=无头部");
}

console.log("\ntl2413 头部解析：三语模板");
{
  const zhSubmit = `{1} ${zhPointer}\n\n正文`;
  const enSubmit = `{1} ${enPointer}\n\nbody`;
  ok(parseSubmitHeadRefBlock(zhSubmit) !== null, "简中模板识别");
  ok(parseSubmitHeadRefBlock(enSubmit) !== null, "英文模板识别（发送时语言≠当前界面语言也认）");
}

console.log("\ntl2413 头部解析：旧式裸指针块");
{
  const bare = `${zhPointer}\n\n问 {{1}}`.replace(/\{\{/g, "{").replace(/\}\}/g, "}");
  const parsed = parseSubmitHeadRefBlock(bare);
  ok(parsed !== null && parsed.numbered === false && parsed.slots.length === 0, "旧式无编号指针块识别");
  eq(parsed?.lines, [zhPointer], "裸块单行");
}

console.log("\ntl2413 头部解析：互证（伪头拒绝）");
{
  // 伪头行出现在显示稿中 → 正文的一部分，剥掉会吃字。
  const submit = `{2} ${zhGroup}\n\n正文`;
  const display = `{2} ${zhGroup}\n\n正文`;
  eq(parseSubmitHeadRefBlock(submit, { displayText: display }), null, "红（R2）：伪头行在显示稿中=拒绝剥");
  // 隐藏头不在显示稿中 → 放行。
  const display2 = "问 {1}";
  ok(parseSubmitHeadRefBlock(`{1} ${zhPointer}\n\n问 {{1}}`.replace(/\{\{/g, "{").replace(/\}\}/g, "}"), { displayText: display2 }) !== null, "隐藏头不在显示稿=放行");
}

console.log("\ntl2413 头部解析：8 KiB 预算");
{
  const filler = "x".repeat(SUBMIT_HEAD_PARSE_BUDGET);
  // 预算内无空行终点（头部一直延续到预算外）→ 截断不可判定 → null。
  const huge = `{1} ${zhPointer}\n{2} ${zhGroup}\n${filler}`;
  eq(parseSubmitHeadRefBlock(huge), null, "红：超预算且无块终点=放弃（不截断发送）");
  // 预算内完成解析 → 正常。
  const okCase = `${filler.slice(0, SUBMIT_HEAD_PARSE_BUDGET - 10)}\n\n正文`;
  eq(parseSubmitHeadRefBlock(okCase), null, "纯正文超预算=无头部（正文不受预算影响）");
  const withBlock = `{1} ${zhPointer}\n\n${"y".repeat(SUBMIT_HEAD_PARSE_BUDGET * 2)}`;
  const parsed = parseSubmitHeadRefBlock(withBlock);
  ok(parsed !== null && parsed.slots.length === 1, "头部在预算内、正文超预算=正常解析");
}

console.log("\ntl2413 转录切分：唯一 footer 才切");
{
  const header = (zh as Record<string, string>)["composer.sessionContextHeader"];
  const footer = (zh as Record<string, string>)["composer.sessionContextFooter"];
  const remainder = `${header}\n\n用户：甲\n\n---\n\n${footer}\n正文提交形态`;
  const split = splitTranscriptFromRemainder(remainder);
  ok(split !== null, "唯一 footer=可切分");
  eq(split?.transcriptPart, `${header}\n\n用户：甲\n\n---\n\n${footer}\n`, "转录块逐字保留（含 footer 及其换行）");
  eq(split?.bodyPart, "正文提交形态", "正文区间定位");
  ok(hasTranscriptHeader(remainder), "转录块头检测（zh）");
  ok(!hasTranscriptHeader("普通正文"), "无转录块头");

  // 伪分隔：转录内容里再出现一次 footer → 不可判。
  const pseudo = `${header}\n\n中途 ${footer} 出现\n\n---\n\n${footer}\n正文`;
  eq(splitTranscriptFromRemainder(pseudo), null, "红（R2 红线）：footer 两次出现=不可判（不靠伪分隔分段）");
  // 截断：footer 缺失 → 不可判。
  eq(splitTranscriptFromRemainder(`${header}\n\n内容未完`), null, "footer 缺失（截断）=不可判");
  // 无转录块 → null（调用方用 hasTranscriptHeader 区分）。
  eq(splitTranscriptFromRemainder("纯正文"), null, "无转录块=null");
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
