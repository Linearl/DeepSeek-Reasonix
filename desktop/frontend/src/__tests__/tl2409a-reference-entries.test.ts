// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2409a-reference-entries.test.ts
//
// tl2409 批 A 纯函数层验收——A4/A7/A8/A13/A18（载荷校验段）+ A27/B3 的前端
// 解析器段 + B1/B12 对偶 + R15 合并守卫 + 草稿持久化双向。组件接线走
// tl2409a-object-ref-compose / tl2409a-group-gesture-drop 两个 DOM 套件。

import {
  encodeRefEntryField,
  decodeRefEntryField,
  formatReferenceEntryLine,
  formatNumberedReferenceBlock,
  countPlaceholderHits,
  removePlaceholderHits,
  buildPlaceholderInsert,
  danglingPlaceholderSlots,
  sanitizeEntryTitle,
  isPlausibleReferenceId,
  guidanceTextHasNumberedReference,
} from "../lib/referenceEntries";
import { mergeGuidanceWithNext } from "../lib/composerInboxQueue";
import {
  loadPersistedComposerDraft,
  persistComposerDraft,
  type PersistedComposerDraft,
} from "../lib/composerDraftPersistence";
import {
  OBJECT_REF_DRAG_TYPE,
  parseObjectRefDragPayload,
  writeObjectRefDrag,
  readObjectRefDrag,
  hasObjectRefDrag,
} from "../lib/objectRefDrag";
import { parseWorkspaceReference } from "../lib/workspaceDrag";
import { formatSessionPointerEntryLine } from "../lib/sessionPointerLines";
import type { SessionPointer } from "../lib/types";
import { zh } from "../locales/zh";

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

const t = (key: string, vars?: Record<string, string | number>): string => {
  let s = (zh as Record<string, string>)[key] ?? key;
  for (const [k, v] of Object.entries(vars ?? {})) s = s.split(`{${k}}`).join(String(v));
  return s;
};

console.log("\ntl2409a A27/B3 @ 可逆字段编码");

eq(encodeRefEntryField("a@b"), "a\\u0040b", "半角 @ → 字面量 \\u0040（GPT 例 1）");
eq(encodeRefEntryField("a\\u0040b"), "a\\u005cu0040b", "原文字面转义串 → 起始反斜杠编码（GPT 例 2）");
eq(encodeRefEntryField("a\\u005cb"), "a\\u005cu005cb", "原文字面 \\u005c → 起始反斜杠编码");
eq(encodeRefEntryField("D:\\repo@scope\\pkg"), "D:\\repo\\u0040scope\\pkg", "Windows 分隔符不动、真 @ 编码");
eq(encodeRefEntryField("plain-title"), "plain-title", "无特殊字符=恒等变换（A8 同源前提）");
ok(!encodeRefEntryField("a@b\\u0040c").includes("@"), "红（A27/B3）：编码产物不含半角 @", encodeRefEntryField("a@b\\u0040c"));

// 往返：GPT 穷举形态的关键抽样——@、反斜杠、u0040、u005c、两种完整转义串、
// D:\ 与普通名称的交错。
const roundtripSamples = [
  "",
  "@",
  "a@b",
  "\\",
  "\\u0040",
  "\\u005c",
  "@\\u0040",
  "\\u0040@",
  "\\u005c\\u0040@x",
  "D:\\1.workspace\\proj@tag\\sub",
  "项目@scope分组",
  "a@b@c\\u005c@d",
];
let rtFailed = 0;
for (const sample of roundtripSamples) {
  const encoded = encodeRefEntryField(sample);
  if (encoded.includes("@") || decodeRefEntryField(encoded) !== sample) rtFailed += 1;
}
eq(rtFailed, 0, "往返不变量：decode(encode(x))===x 且编码后无半角 @（关键组合抽样）");
eq(decodeRefEntryField(encodeRefEntryField("混合 @ 中文 \\u0040 D:\\path")), "混合 @ 中文 \\u0040 D:\\path", "混合形态往返");

console.log("\ntl2409a B3 四类条目字段代入前端文件引用解析器必须为 null");

// parseWorkspaceReference 只认「整段恰为一个 @token」——条目文案（含空格、
// 中文、花括号）天然不命中；此处再以含 @ 的标题验证文案不会被误读为路径。
const entryTitles = [
  "标题含@fixture.txt",
  "项目 D:\\x@y\\z（D:\\x@y\\z）",
  "分组「1.@常用」",
  "{1} [会话指针] 会话「a@b」（contact_id: sc_1；topic_id: t_1）",
];
let parseHits = 0;
for (const title of entryTitles) parseHits += parseWorkspaceReference(title) ? 1 : 0;
eq(parseHits, 0, "红（B3）：四类条目文案代入 parseWorkspaceReference 全部为 null");

console.log("\ntl2409a 字段规整与 ID 闸");

eq(sanitizeEntryTitle("组「A」内\n新行`x`"), "组『A』内 新行x", "内层「」→『』、换行→空格、去反引号（R4）");
eq(sanitizeEntryTitle("a  b"), "a b", "连续空白压缩");
ok(isPlausibleReferenceId("topic_123"), "ID 闸放行常规 id");
ok(!isPlausibleReferenceId("a b"), "红：ID 含空白拒绝（R4 校验 ID）");
ok(!isPlausibleReferenceId(""), "红：ID 空串拒绝");

console.log("\ntl2409a R5 插入补空格（B1 对偶：不补换行）");

eq(buildPlaceholderInsert("hello", 5, 5, 3), " {3}", "句尾追加=前补一空格");
eq(buildPlaceholderInsert("", 0, 0, 3), "{3}", "行首=不补前空格");
// 插入串带补位空格；拼接结果断言（B1 对偶：两侧各恰一空格、行数不变）。
{
  const insert = buildPlaceholderInsert("ab", 1, 1, 3);
  eq(insert, " {3} ", "句中插入串=两侧各恰一空格");
  eq(`ab`.slice(0, 1) + insert + `ab`.slice(1), "a {3} b", "句中拼接结果");
  const lineInsert = buildPlaceholderInsert("a\n", 2, 2, 3);
  eq(lineInsert, "{3}", "行尾（换行后）=不补前空格");
  eq("a\n" + lineInsert, "a\n{3}", "行尾拼接结果（行数不变）");
}
eq(buildPlaceholderInsert("text", 0, 4, 3), "{3}", "选区替换=无空格逻辑干扰");

console.log("\ntl2409a A8 条目文案同源与降级变体");

const pointerBase: SessionPointer = { contactId: "sc_contact_0001", topicId: "topic_123", title: "联网调研1", kind: "session", slot: 1 };
eq(
  formatReferenceEntryLine(pointerBase, t),
  formatSessionPointerEntryLine(pointerBase, t),
  "红（A8）：会话条目文案与 formatSessionPointerEntryLine 输出逐字相等",
);
ok(formatReferenceEntryLine(pointerBase, t)!.includes("[会话指针]"), "会话条目带 tl2173 标记头");

const noContact: SessionPointer = { contactId: "", topicId: "topic_9", title: "会话甲", kind: "session", slot: 2, contactState: "missing" };
eq(
  formatReferenceEntryLine(noContact, t),
  t("composer.sessionPointerEntryNoContact", { title: "会话甲", topicId: "topic_9" }),
  "降级①（名单缺失）走 sessionPointerEntryNoContact",
);
const unverified: SessionPointer = { contactId: "", topicId: "topic_9", title: "会话甲", kind: "session", slot: 2, contactState: "unverified" };
eq(
  formatReferenceEntryLine(unverified, t),
  t("composer.sessionPointerEntryUnverified", { title: "会话甲", topicId: "topic_9" }),
  "降级②（查询失败）走 sessionPointerEntryUnverified",
);
const standardTail = "——如需内容请自行用 session_hub 的 tail 动作读取。";
ok(
  formatReferenceEntryLine(noContact, t)!.startsWith("[会话指针] 会话「会话甲」（topic_id: topic_9；contact_id: 未查到联系人）")
  && formatReferenceEntryLine(noContact, t)!.endsWith(standardTail),
  "红（A8）：降级变体前缀与提示语逐字不变",
);
eq(formatReferenceEntryLine({ contactId: "", title: "x", kind: "session", slot: 3 }, t), null, "session 无 contactId 且无 topicId=不产出行");

console.log("\ntl2409a 三类对象条目文案（R4）");

eq(
  formatReferenceEntryLine({ contactId: "", title: "1.常用", kind: "topicGroup", slot: 3, groupTitle: "1.常用", projectName: "Global" }, t),
  "项目 Global 的分组「1.常用」",
  "topicGroup 文案=项目 {projectName} 的分组「{title}」",
);
eq(
  formatReferenceEntryLine({ contactId: "", title: "1.常用", kind: "topicGroup", slot: 3 }, t),
  "分组「1.常用」",
  "无 projectName → 省略所属项目段（不输出空括号）",
);
eq(
  formatReferenceEntryLine({ contactId: "", title: "Global", kind: "project", slot: 4 }, t),
  "项目 Global",
  "无 projectRoot → 只留项目名",
);
eq(
  formatReferenceEntryLine({ contactId: "", title: "我的项目", kind: "project", slot: 5, projectRoot: "D:\\1.workspace\\proj@x" }, t),
  "项目 我的项目（D:\\1.workspace\\proj\\u0040x）",
  "project 文案带 projectRoot 且路径里的 @ 已编码（A27）",
);
eq(
  formatReferenceEntryLine({ contactId: "", title: "前端组", kind: "projectGroup", slot: 6 }, t),
  "项目分组「前端组」",
  "projectGroup 文案",
);

console.log("\ntl2409a A7 编号引用段组装");

const entries: SessionPointer[] = [
  { contactId: "sc_1", topicId: "topic_1", title: "联网调研1", kind: "session", slot: 1 },
  { contactId: "", title: "1.常用", kind: "topicGroup", slot: 2, projectName: "Global" },
];
const block = formatNumberedReferenceBlock(entries, t);
eq(block.split("\n").length, 2, "每条目一行");
ok(block.startsWith("{1} [会话指针]"), "红（A7）：每行 {N} 前缀（示例形态）", block.split("\n")[0]);
ok(block.split("\n")[1].startsWith("{2} 项目 Global 的分组"), "第二行 {2} 前缀");
eq(formatNumberedReferenceBlock([], t), "", "无条目=空串（调用方与原流程逐字一致，A7）");
ok(!formatNumberedReferenceBlock(entries, t).includes("undefined"), "无 undefined 泄漏");

console.log("\ntl2409a A4/B12 编号精确计数与悬空检测");

eq(countPlaceholderHits("请解释正则 a{1}，再问 {1}", 1), 2, "A5 前置：a{1} 与 {1} 都算 {1} 命中（精确匹配语义）");
eq(countPlaceholderHits("看 {10} 和 {1}", 1), 1, "红（B20）：{1} 不命中 {10}");
eq(countPlaceholderHits("看 {11}", 1), 0, "{1} 不命中 {11}");
const removed = removePlaceholderHits("a {1} b {10} c {1}", 1);
eq(removed.removed, 2, "只删所示次数");
eq(removed.text, "a  b {10} c ", "红（B20）：删除后 {10} 逐字保留");

console.log("\ntl2409a R8 悬空检测");

eq(danglingPlaceholderSlots("{1} ok {3} 末尾 {2}", [{ contactId: "", title: "x", kind: "session", slot: 1 }, { contactId: "", title: "y", kind: "project", slot: 2 }]), [3], "正文 {3} 无条目=悬空");

console.log("\ntl2409a R15 合并守卫");

const queue = [
  { id: "a", text: "关于 {1} 的讨论", submitText: "关于 {1} 的讨论" },
  { id: "b", text: "下一条正文", submitText: "下一条正文" },
];
eq(mergeGuidanceWithNext(queue, "a"), queue, "红（R15）：首项含 {1} → 合并被跳过，两行原样保留");
const queue2 = [
  { id: "a", text: "普通正文", submitText: "普通正文" },
  { id: "b", text: "看 {2} 里", submitText: "看 {2} 里" },
];
eq(mergeGuidanceWithNext(queue2, "a"), queue2, "红（R15）：次项含 {2} → 同样不合并");
const queue3 = [
  { id: "a", text: "普通甲", submitText: "普通甲" },
  { id: "b", text: "普通乙", submitText: "普通乙" },
];
eq(mergeGuidanceWithNext(queue3, "a").length, 1, "无编号引用时合并照常（既有语义不变）");
ok(guidanceTextHasNumberedReference("问 {1}") && !guidanceTextHasNumberedReference("问 {}"), "编号引用检测形态");

console.log("\ntl2409a A18 载荷校验（不降级）");

ok(parseObjectRefDragPayload({ kind: "session", id: "topic_1", topicId: "topic_1", title: "x" }) !== null, "合法 session 载荷通过");
ok(parseObjectRefDragPayload({ kind: "session", id: "tab-xyz", title: "无主题身份" }) === null, "红（R1）：session 无 topicId=无效（标签 ID ≠ 会话 ID）");
ok(parseObjectRefDragPayload({ kind: "tab", id: "x", title: "x" }) === null, "红：未知 kind 拒绝（不造第二种键）");
ok(parseObjectRefDragPayload({ kind: "project", id: "", title: "x" }) === null, "红：空 id 拒绝");
ok(parseObjectRefDragPayload({ kind: "project", id: "k", title: "" }) === null, "红：空 title 拒绝");
ok(parseObjectRefDragPayload({ kind: "project", id: "k".repeat(501), title: "x" }) === null, "红：超长字段拒绝");
ok(parseObjectRefDragPayload("application/json") === null, "红：非对象载荷拒绝");
ok(parseObjectRefDragPayload({ kind: "projectGroup", id: "g1", title: "组" }) !== null, "projectGroup 载荷通过");

{
  // dataTransfer mock 往返。
  const store = new Map<string, string>();
  const dataTransfer = {
    types: [OBJECT_REF_DRAG_TYPE, "text/plain"],
    setData: (type: string, value: string) => { store.set(type, value); },
    getData: (type: string) => store.get(type) ?? "",
  } as unknown as DataTransfer;
  writeObjectRefDrag(dataTransfer, { kind: "topicGroup", id: "g-1", title: "1.常用", projectName: "Global" });
  ok(hasObjectRefDrag(dataTransfer), "hasObjectRefDrag 只看类型名");
  const read = readObjectRefDrag(dataTransfer);
  ok(read !== null && read.kind === "topicGroup" && read.id === "g-1", "write→read 往返保真");
  const badStore = new Map<string, string>([[OBJECT_REF_DRAG_TYPE, "{not json"]]);
  ok(readObjectRefDrag({ types: [OBJECT_REF_DRAG_TYPE], getData: (t: string) => badStore.get(t) ?? "" } as unknown as DataTransfer) === null, "红（R3）：坏 JSON 载荷=无效，不降级");
}

console.log("\ntl2409a A13/A4 草稿持久化双向");

{
  // localStorage stub。
  const store = new Map<string, string>();
  (globalThis as { localStorage?: unknown }).localStorage = {
    getItem: (key: string) => store.get(key) ?? null,
    setItem: (key: string, value: string) => { store.set(key, value); },
    removeItem: (key: string) => { store.delete(key); },
  };
  const draft: PersistedComposerDraft = {
    text: "",
    pastedBlocks: [],
    attachments: [],
    attachmentDedupKeys: {},
    workspaceRefs: [],
    referenceEntries: [
      { kind: "session", slot: 1, topicId: "topic_1", title: "会话甲", contactState: "missing" },
      { kind: "project", slot: 3, refId: "root-1", title: "项目甲", projectRoot: "D:\\p" },
    ],
  };
  persistComposerDraft("key-pure-ref", draft, true);
  const loaded = loadPersistedComposerDraft("key-pure-ref");
  ok(loaded !== null, "红（R10）：纯引用草稿也算非空——落盘后可读回");
  eq(loaded?.referenceEntries?.length, 2, "条目数保真");
  eq(loaded?.referenceEntries?.[0]?.slot, 1, "slot 随草稿持久化（A4：恢复后编号不变）");
  eq(loaded?.referenceEntries?.[1]?.kind, "project", "kind 保真");

  // 旧形态（无 referenceEntries 字段）读回不报错、条目为空——不注解 PersistedComposerDraft
  // 是刻意的：fixture 模拟的是该字段成为必填之前的落盘形态，读回兼容由形态闸承担。
  const legacy = {
    text: "旧草稿",
    pastedBlocks: [],
    attachments: [],
    attachmentDedupKeys: {},
    workspaceRefs: [],
  };
  persistComposerDraft("key-legacy", legacy as unknown as PersistedComposerDraft, true);
  const loadedLegacy = loadPersistedComposerDraft("key-legacy");
  ok(loadedLegacy !== null && loadedLegacy.text === "旧草稿", "旧版本草稿读回不报错");
  eq(loadedLegacy?.referenceEntries?.length, 0, "旧草稿条目面=空数组");

  // 坏条目（无 slot）被形态闸丢弃。
  const dirty: PersistedComposerDraft = {
    text: "",
    pastedBlocks: [],
    attachments: [],
    attachmentDedupKeys: {},
    workspaceRefs: [],
    referenceEntries: [{ kind: "session" } as unknown as { slot?: number }, { slot: 2, title: "好条目" }] as PersistedComposerDraft["referenceEntries"],
  };
  persistComposerDraft("key-dirty", dirty, true);
  eq(loadPersistedComposerDraft("key-dirty")?.referenceEntries?.length, 1, "红：无 slot 的坏条目被逐项形态闸丢弃");
}

console.log("\ntl2409a 旧草稿补编号（normalizeReferenceEntries 语义在组件内，此处以格式化面验收空洞保留）");

const withHoles: SessionPointer[] = [
  { contactId: "sc_1", title: "甲", kind: "session", slot: 1 },
  { contactId: "sc_3", title: "丙", kind: "session", slot: 3 },
];
const holeBlock = formatNumberedReferenceBlock(withHoles, t);
ok(holeBlock.includes("{1}") && holeBlock.includes("{3}") && !holeBlock.includes("{2}"), "红（A4/B12）：删除留空洞，其余编号不重排", holeBlock);

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
