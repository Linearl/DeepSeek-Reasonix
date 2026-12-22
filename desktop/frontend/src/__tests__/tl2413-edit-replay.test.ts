// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2413-edit-replay.test.ts
//
// tl2413（批 B）A26：编辑重发引用保真——§2.4 五格表逐格断言（重发后原引用
// 恰好一份、正文按编辑结果变化）+ 剥头恢复（restored）+ 不可还原停靠
// （degraded：submit=""，调用方必须停）+ B17 对偶（退回裸显示稿/重复拼头/
// 先回退再检查 必须红）。

import { replaySubmitText, replaySubmitTextEx, replaySubmitTextPreservingSelectedContext } from "../lib/editReplay";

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

const zh = (await import("../locales/zh")) as unknown as Record<string, Record<string, string>>;
const zhDict = zh.zh as unknown as Record<string, string>;
const POINTER = zhDict["composer.sessionPointerEntry"]
  .replace("{title}", "联网调研1").replace("{contactId}", "sc_1").replace("{topicId}", "topic_1");
const HEADER = zhDict["composer.sessionContextHeader"];
const FOOTER = zhDict["composer.sessionContextFooter"];
const TRANSCRIPT = `${HEADER}\n\n用户：甲\n助手：乙\n\n---\n\n${FOOTER}\n`;

console.log("\nA26 §2.4 格1：都是 问 {1}（不改 / 改再问）→ 原引用恰好一份");
{
  const display = "问 {1}";
  const originalSubmit = `{1} ${POINTER}\n\n${TRANSCRIPT}问 {1}`;

  const out1 = replaySubmitTextEx(originalSubmit, display, display, display);
  eq(out1.fidelity, "exact", "格1a 不改=exact（直通分支）");
  eq(out1.submit, originalSubmit, "格1a 输出=原提交逐字");

  const out2 = replaySubmitTextEx(originalSubmit, display, "再问 {1}", "再问 {1}");
  eq(out2.fidelity, "exact", "格1b 改再问=exact（尾部匹配分支）");
  eq(out2.submit, `{1} ${POINTER}\n\n${TRANSCRIPT}再问 {1}`, "格1b 隐藏头逐字保留+正文按编辑变化");
  eq(out2.submit.split(POINTER).length - 1, 1, "格1b 指针恰好一份");
}

console.log("\nA26 §2.4 格2：两边均含 @docs/a.md → 都在");
{
  const display = "问 @docs/a.md";
  const originalSubmit = `{1} ${POINTER}\n\n问 @docs/a.md`;
  const out = replaySubmitTextEx(originalSubmit, display, "再问 @docs/a.md", "再问 @docs/a.md");
  eq(out.fidelity, "exact", "格2 exact");
  eq(out.submit, `{1} ${POINTER}\n\n再问 @docs/a.md`, "格2 隐藏头保留、正文按编辑变化");
}

console.log("\nA26 §2.4 格3：路径别名（此前丢失，现剥头恢复）");
{
  const display = "问 @D:/docs/";
  const originalSubmit = `{1} ${POINTER}\n\n${TRANSCRIPT}问 @token/docs/`;
  const out = replaySubmitTextEx(originalSubmit, display, "再问 @D:/docs/", "再问 @D:/docs/");
  eq(out.fidelity, "restored", "格3 restored（剥头恢复）");
  eq(out.submit, `{1} ${POINTER}\n\n${TRANSCRIPT}再问 @D:/docs/`,
    "格3 隐藏头（编号段+转录块）逐字保留、正文区间=编辑稿提交形态");
  ok(out.submit.includes(POINTER) && out.submit.split(POINTER).length - 1 === 1, "格3 指针恰好一份");
  ok(out.submit.includes("当前用户问题"), "格3 转录块保留");
  eq(out.submit.split("\n\n\n").length, 1, "格3 无重复拼头痕迹（B17 对偶之一）");
}

console.log("\nA26 §2.4 格4：粘贴块展开（此前丢失，现剥头恢复）");
{
  const expanded = "第一行\n第二行\n第三行\n第四行\n第五行";
  const display = "总结 [已粘贴文本 #1 · 5 行]";
  const originalSubmit = `{1} ${POINTER}\n\n总结 ${expanded}`;
  const out = replaySubmitTextEx(originalSubmit, display, "再总结 [已粘贴文本 #1 · 5 行]", "再总结 [已粘贴文本 #1 · 5 行]");
  eq(out.fidelity, "restored", "格4 restored");
  eq(out.submit, `{1} ${POINTER}\n\n再总结 [已粘贴文本 #1 · 5 行]`, "格4 头保留、正文=编辑稿");
  ok(!out.submit.includes("第一行"), "格4 旧展开内容被编辑稿替换（不重复堆积）");
}

console.log("\nA26 §2.4 格5：仅保留 再问（删除文字不撤销已附带上下文）");
{
  const display = "问 {1}";
  const originalSubmit = `{1} ${POINTER}\n\n问 {1}`;
  const out = replaySubmitTextEx(originalSubmit, display, "再问", "再问");
  eq(out.fidelity, "exact", "格5 exact");
  eq(out.submit, `{1} ${POINTER}\n\n再问`, "格5 头保留（删除文字不撤销附带上下文）");
}

console.log("\nA26 附加：转录伪分隔 → degraded 停靠（不猜边界）");
{
  const display = "问 @D:/docs/";
  const originalSubmit = `{1} ${POINTER}\n\n${HEADER}\n\n中途提到 ${FOOTER} 伪行\n\n---\n\n${FOOTER}\n问 @token/docs/`;
  const out = replaySubmitTextEx(originalSubmit, display, "再问 @D:/docs/", "再问 @D:/docs/");
  eq(out.fidelity, "degraded", "伪分隔=degraded");
  eq(out.submit, "", "红（A26）：degraded 的 submit 必须为空串（不得拿退化稿提交）");
  ok(out.visibleOnly.includes("再问 @D:/docs/") && !out.visibleOnly.includes(POINTER), "visibleOnly=可见正文（无隐藏上下文）");
}

console.log("\nA26 附加：互证失败（伪头）→ degraded");
{
  // 提交≠显示（粘贴展开），但「头部」行其实是正文伪头（不出现在显示稿中截断
  // 形态：显示稿被折叠截断时）。用互证直接命中的形态：头部行出现在显示稿。
  const display = `{1} ${POINTER}\n\n问 x`;
  const originalSubmit = `{1} ${POINTER}\n\n问 x\n（展开略）`;
  const out = replaySubmitTextEx(originalSubmit, display, "问 y", "问 y");
  eq(out.fidelity, "degraded", "互证冲突=degraded（不剥正文）");
}

console.log("\nA26 附加：无隐藏头（提交=显示）→ fallback 即全部，exact");
{
  const out = replaySubmitTextEx("问 甲", "问 甲", "问 乙", "问 乙");
  eq(out.fidelity, "exact", "无隐藏头=exact");
  eq(out.submit, "问 乙", "普通编辑照常");
}

console.log("\nA26 附加：选区上下文保持（含 restored 路径）");
{
  const display = "问 {1}";
  const originalSubmit = `{1} ${POINTER}\n\n问 @token/alias`;
  // 真实选区上下文块形态（formatSelectedTextContext 产物；拆分器只认这个）。
  const selectionBlock = `<reasonix-selected-chat-context>\nThe JSON array below contains text selected by the user.\n[{"text":"内容甲"}]\n</reasonix-selected-chat-context>`;
  const selected = replaySubmitTextPreservingSelectedContext(
    `${originalSubmit}\n\n${selectionBlock}`,
    display, "再问 {1}", "再问 {1}",
  );
  eq(selected, `{1} ${POINTER}\n\n再问 {1}\n\n${selectionBlock}`, "剥头恢复+选区块逐字拼回");
}

console.log("\nA26 附加：选区块拆不出（防吃）→ degraded 停靠");
{
  // 开标记在但完整块拆不出（截断形态）——restored 不得把选区内容当正文吃掉。
  const display = "问 @D:/docs/";
  const brokenSelection = "<reasonix-selected-chat-context>\n[{\"text\":\"未闭合";
  const originalSubmit = `{1} ${POINTER}\n\n问 @token/docs/\n\n${brokenSelection}`;
  const out = replaySubmitTextEx(originalSubmit, display, "再问 @D:/docs/", "再问 @D:/docs/");
  eq(out.fidelity, "degraded", "红：选区块拆不出=degraded（不猜、不丢选区）");
  eq(out.submit, "", "degraded 不产出提交稿");
}

console.log("\nB17 对偶：旧路径 replaySubmitText 裸退行为保持可见（对照面）");
{
  // 旧函数仍返回退化稿（这是本件要消灭的行为，保留旧函数是为了不动其他调用
  // 点；此断言钉住「旧函数退化=新函数 degraded」的等价关系）。
  const display = "问 @D:/docs/";
  const legacy = replaySubmitText(`{1} ${POINTER}\n\n问 @token/docs/`, display, "再问 @D:/docs/", "再问 @D:/docs/");
  eq(legacy, "再问 @D:/docs/", "对照：旧函数在此形态=裸退（新函数 degraded+restored 覆盖）");
}

console.log("\nB17 对偶：重复拼头必须红");
{
  const display = "问 @D:/docs/";
  const originalSubmit = `{1} ${POINTER}\n\n问 @token/docs/`;
  const out = replaySubmitTextEx(originalSubmit, display, "再问 @D:/docs/", "再问 @D:/docs/");
  const head = `{1} ${POINTER}`;
  ok(out.submit.split(head).length - 1 === 1, "红（B17）：头部恰好一份（不重复拼）");
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
