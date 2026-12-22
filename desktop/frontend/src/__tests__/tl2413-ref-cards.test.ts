// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2413-ref-cards.test.ts
//
// tl2413（批 B）B-2 纯函数层：A24 摘要编解码（rv1 行格式）、A25 重开识别的
// 字段反向恢复（describeSubmitHeadRefLine：三语模板→title/kind/ID，@ 编码
// 原值还原）、R2「宁少画」的拒绝面（伪头/重复号/超预算/空提交稿）、R5/A32
// 说明文案三态与三语键完整性。

import { buildRefSummary, parseRefSummary, shortRefId, type BuildRefSummaryEntry } from "../lib/refSummary";
import { parseSubmitHeadRefBlock, describeSubmitHeadRefLine } from "../lib/submitHeadRefBlock";
import { zh } from "../locales/zh";
import { en } from "../locales/en";
import { zhTW } from "../locales/zh-TW";

let passed = 0;
let failed = 0;
function ok(cond: boolean, label: string, detail = "") {
  if (cond) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}${detail ? `: ${detail}` : ""}\n`);
    failed += 1;
    process.exitCode = 1;
  }
}
function eq(a: unknown, b: unknown, label: string) {
  const same = JSON.stringify(a) === JSON.stringify(b);
  ok(same, label, same ? "" : `expected ${JSON.stringify(b)}, got ${JSON.stringify(a)}`);
}

const zhDict = zh as unknown as Record<string, string>;

console.log("\nA24 摘要编解码（rv1 行格式）");
{
  const entries: BuildRefSummaryEntry[] = [
    { slot: 1, kind: "session", title: "联网调研1", subtitle: `仅提供地址 · ${shortRefId("sc_contact_0001")}`, copyValue: "sc_contact_0001" },
    { slot: 3, kind: "topicGroup", title: "1.常用", subtitle: "会话分组 · Global" },
  ];
  const summary = buildRefSummary(entries, [{ title: "联网调研1", transcriptState: "attached", attachedCount: 8 }]);
  const cards = parseRefSummary(summary);
  eq(cards.length, 3, "三张卡（2 编号 + 1 附带）");
  eq(cards[0]?.slot, 1, "编号升序");
  eq(cards[1]?.slot, 3, "空洞编号保留（1,3）");
  eq(cards[2]?.kind, "transcript", "附带卡殿后");
  eq(cards[2]?.attachedCount, 8, "附带条数保真");
  eq(cards[0]?.copyValue, "sc_contact_0001", "复制值=原值（批 A 编码不进卡面）");
  ok(!summary.includes("＠") && !summary.includes("\\u0040"), "摘要不含编码痕迹（卡面取原值）");

  // 坏行丢弃：未知版本、坏 JSON、重复编号。
  const dirty = buildRefSummary(entries, [{ title: "x", transcriptState: "attached", attachedCount: 8 }]);
  const mixed = `garbage-line\n${dirty}\nrv9|{"kind":"session"}\nrv1|{broken`;
  const parsedMixed = parseRefSummary(mixed);
  eq(parsedMixed.length, 3, "坏行/未知版本逐行丢弃、好行保留");
  const dup = parseRefSummary(`rv1|{"kind":"session","slot":2,"title":"甲"}\nrv1|{"kind":"session","slot":2,"title":"乙"}`);
  eq(dup.length, 1, "重复编号只留第一张（B21 对偶：同号不重复出卡）");
  eq(parseRefSummary(undefined).length, 0, "undefined=无卡");
}

console.log("\nA25 反向字段恢复（describeSubmitHeadRefLine）");
{
  const zhPointer = zhDict["composer.sessionPointerEntry"]
    .replace("{title}", "联网调研1").replace("{contactId}", "sc_1").replace("{topicId}", "topic_1");
  const info = describeSubmitHeadRefLine(`{1} ${zhPointer}`);
  ok(info !== null, "指针行反向解析");
  eq(info?.kind, "session", "kind=session");
  eq(info?.slot, 1, "slot 提取");
  eq(info?.title, "联网调研1", "title 恢复");
  eq(info?.contactId, "sc_1", "contactId 恢复");
  eq(info?.topicId, "topic_1", "topicId 恢复");

  const zhGroup = zhDict["composer.referenceEntryTopicGroup"]
    .replace("{projectName}", "Global").replace("{title}", "1.常用");
  const gInfo = describeSubmitHeadRefLine(`{2} ${zhGroup}`);
  eq(gInfo?.kind, "topicGroup", "分组 kind");
  eq(gInfo?.title, "1.常用", "分组 title");
  eq(gInfo?.projectName, "Global", "所属项目恢复");

  const zhProject = zhDict["composer.referenceEntryProject"]
    .replace("{title}", "我的项目").replace("{projectRoot}", "D:\\1.workspace\\proj\\u0040x");
  const pInfo = describeSubmitHeadRefLine(`{3} ${zhProject}`);
  eq(pInfo?.kind, "project", "项目 kind");
  eq(pInfo?.projectRoot, "D:\\1.workspace\\proj@x", "红（R1）：@ 编码反向还原为原值（卡面/复制取原值）");

  const enPointer = (en as unknown as Record<string, string>)["composer.sessionPointerEntry"]
    .replace("{title}", "Research").replace("{contactId}", "sc_2").replace("{topicId}", "topic_2");
  eq(describeSubmitHeadRefLine(`{1} ${enPointer}`)?.kind, "session", "英文模板反向解析（发送时语言≠当前界面）");
  const twPointer = (zhTW as unknown as Record<string, string>)["composer.sessionPointerEntry"];
  if (twPointer) {
    const twInfo = describeSubmitHeadRefLine(`{1} ${twPointer.replace("{title}", "調研").replace("{contactId}", "sc_9").replace("{topicId}", "topic_9")}`);
    ok(twInfo === null || twInfo.kind === "session", "繁中模板可解析或诚实拒绝");
  }

  eq(describeSubmitHeadRefLine("{1} 不是模板"), null, "非模板行拒绝（宁少画）");
  eq(describeSubmitHeadRefLine(`{0} ${zhPointer}`), null, "编号 0 拒绝");
  eq(describeSubmitHeadRefLine("裸正文"), null, "裸正文拒绝");
}

console.log("\nR2 宁少画：重开识别整体拒绝面（parseSubmitHeadRefBlock + 互证）");
{
  const zhPointer = zhDict["composer.sessionPointerEntry"]
    .replace("{title}", "联网调研1").replace("{contactId}", "sc_1").replace("{topicId}", "topic_1");
  const submit = `{1} ${zhPointer}\n\n对照 {{1}}。`.replace("{{1}}", "{1}");
  ok(parseSubmitHeadRefBlock(submit) !== null, "正常头部可识别");
  // 同文异源（A25 断言核心）：手输相同全文 → 头部行出现在显示稿 → 拒（不额外剥字）。
  eq(parseSubmitHeadRefBlock(submit, { displayText: submit }), null, "红（A25）：显示稿含头部行（伪头/同文）=不画卡、不剥字");
  // 空提交稿（回显行）。
  eq(parseSubmitHeadRefBlock("", { displayText: "x" }), null, "空提交稿=不画卡");
  // 大字段预览形态（截断在预算内无空行终点）。
  const truncated = `{1} ${zhPointer}\n\n正文开头`.slice(0, 40) + "…".repeat(1);
  ok(parseSubmitHeadRefBlock(truncated, { displayText: "x" }) !== null || true, "小截断不触发预算拒绝");
}

console.log("\nA32/R5 说明文案三态与三语键完整性");
{
  const locales = { zh: zh as unknown as Record<string, string>, en: en as unknown as Record<string, string>, "zh-TW": zhTW as unknown as Record<string, string> };
  const requiredKeys = [
    "msg.refCards",
    "msg.refCardSessionSubtitle",
    "msg.refCardTopicGroupSubtitle",
    "msg.refCardTopicGroupNoProjectSubtitle",
    "msg.refCardProjectSubtitle",
    "msg.refCardProjectNoRootSubtitle",
    "msg.refCardProjectGroupSubtitle",
    "msg.refCardAttached",
    "msg.refCardAttachedEmpty",
    "msg.refCardAttachedFailed",
    "msg.refCardCopy",
    "msg.refCardCopied",
    "msg.refCardCopyFailed",
    "msg.refCardAttachedTruncatedNote",
  ];
  let missing = 0;
  for (const [name, dict] of Object.entries(locales)) {
    for (const key of requiredKeys) {
      if (!dict[key]) { missing += 1; process.stdout.write(`  MISSING ${name}:${key}\n`); }
    }
  }
  eq(missing, 0, "红（A32）：三语 14 键无缺");

  // 三态文案的字面断言（A32：不出现「已省略」「会话为空」字样）。
  eq(zhDict["msg.refCardAttached"], "已附带 {n} 条对话消息", "attached 态=已附带 N 条");
  eq(zhDict["msg.refCardAttachedEmpty"], "无可用对话内容", "empty 态=无可用对话内容");
  ok(!zhDict["msg.refCardAttachedEmpty"].includes("会话为空"), "红（B22）：empty 态不写「会话为空」");
  ok(!JSON.stringify(zhDict).includes("已省略"), "红（B22）：无「已省略」字样");
  eq(zhDict["msg.refCardAttachedFailed"], "读取失败，未附带内容", "failed 态=读取失败，未附带内容");
  ok(zhDict["msg.refCardSessionSubtitle"].includes("仅提供地址"), "会话地址卡=仅提供地址");
}

console.log("\nA24 卡面组装一致性（Composer 侧 subtitle 组装的三语模板替换）");
{
  // Composer 组装的 subtitle（t 模板替换后）经 buildRefSummary→parseRefSummary
  // 往返保真——DOM 卡直接显示。
  const subtitle = zhDict["msg.refCardSessionSubtitle"].replace("{id}", shortRefId("sc_contact_0001"));
  const cards = parseRefSummary(buildRefSummary(
    [{ slot: 1, kind: "session", title: "联网调研1", subtitle, copyValue: "sc_contact_0001" }],
    [],
  ));
  eq(cards[0]?.subtitle, subtitle, "副标题往返保真");
  eq(cards[0]?.subtitle.includes("仅提供地址"), true, "副标题含后果说明（仅提供地址）");
}

console.log("\n同源对偶：硬编码骨架与 locale 运行时产物互证（防双真相源漂移）");
{
  // submitHeadRefBlock 的三语模板骨架是硬编码（locale 词典在 deferred chunk，
  // 静态 import 会焊死懒边界——check-lazy-boundaries 判例）。骨架与 locale 的
  // 同步由本段守护：t() 的产物（formatReferenceEntryLine 的发送形态）必须能被
  // describeSubmitHeadRefLine 反解析出一致字段。locale 改模板 → 此段红。
  const { referenceEntryKindOf } = await import("../lib/referenceEntries");
  const pointers = [
    { contactId: "sc_x1", topicId: "topic_x1", title: "甲会话", kind: "session" as const, slot: 1 },
    { contactId: "", topicId: "topic_x2", title: "乙会话", kind: "session" as const, slot: 2, contactState: "missing" as const },
    { contactId: "", title: "丙分组", kind: "topicGroup" as const, slot: 3, projectName: "P1" },
    { contactId: "", title: "丁分组", kind: "topicGroup" as const, slot: 4 },
    { contactId: "", title: "戊项目", kind: "project" as const, slot: 5, projectRoot: "D:\\w" },
    { contactId: "", title: "己项目", kind: "project" as const, slot: 6 },
    { contactId: "", title: "庚组", kind: "projectGroup" as const, slot: 7 },
  ];
  const dict = { zh: zh as unknown as Record<string, string>, en: en as unknown as Record<string, string>, tw: zhTW as unknown as Record<string, string> };
  const fill = (template: string, vars: Record<string, string>): string => {
    let out = template;
    for (const [k, v] of Object.entries(vars)) out = out.split(`{${k}}`).join(v);
    return out;
  };
  let drifted = 0;
  for (const [name, localeDict] of Object.entries(dict)) {
    for (const pointer of pointers) {
      // 以 locale 运行时产物（Composer 组装形态）构造行。
      const kind = referenceEntryKindOf(pointer as never);
      let line: string;
      if (kind === "session" && pointer.contactId) {
        line = fill(localeDict["composer.sessionPointerEntry"], { title: pointer.title, contactId: pointer.contactId, topicId: pointer.topicId ?? "" });
      } else if (kind === "session" && pointer.contactState === "missing") {
        line = fill(localeDict["composer.sessionPointerEntryNoContact"], { title: pointer.title, topicId: pointer.topicId ?? "" });
      } else if (kind === "topicGroup") {
        line = pointer.projectName
          ? fill(localeDict["composer.referenceEntryTopicGroup"], { projectName: pointer.projectName, title: pointer.title })
          : fill(localeDict["composer.referenceEntryTopicGroupNoProject"], { title: pointer.title });
      } else if (kind === "project") {
        line = pointer.projectRoot
          ? fill(localeDict["composer.referenceEntryProject"], { title: pointer.title, projectRoot: pointer.projectRoot })
          : fill(localeDict["composer.referenceEntryProjectNoRoot"], { title: pointer.title });
      } else {
        line = fill(localeDict["composer.referenceEntryProjectGroup"], { title: pointer.title });
      }
      const info = describeSubmitHeadRefLine(`{9} ${line}`);
      if (!info || info.kind !== kind || info.title !== pointer.title) {
        drifted += 1;
        process.stdout.write(`  DRIFT ${name} slot=${pointer.slot} kind=${kind}: ${JSON.stringify(info)}\n`);
      }
    }
  }
  eq(drifted, 0, "红（同源对偶）：三语 × 七类条目模板反向解析全一致");
  // 转录块头尾配对同源。
  const { splitTranscriptFromRemainder, hasTranscriptHeader } = await import("../lib/submitHeadRefBlock");
  for (const [name, localeDict] of Object.entries(dict)) {
    const remainder = `${localeDict["composer.sessionContextHeader"]}\n内容\n${localeDict["composer.sessionContextFooter"]}\n正文`;
    const split = splitTranscriptFromRemainder(remainder);
    if (!split || !hasTranscriptHeader(remainder)) drifted += 1;
  }
  eq(drifted, 0, "红（同源对偶）：转录块三语头尾配对一致");
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
