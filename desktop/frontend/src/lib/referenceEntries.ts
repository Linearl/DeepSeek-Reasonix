// tl2409 批 A：引用条目模型纯函数层——统一格式化入口（R9）、动态字段
// 单行规整（R4）、`@` 可逆编码（R9/A27，防后端 parseRefTokens 把自动生成
// 字段里的半角 @ 当文件引用去读盘）、正文 {N} 占位符计数与悬空检测
// （R7/R8）。
//
// 本层不碰组件状态、不发桥调用；卡片显示、复制、标题取材一律用原值，
// 编码只发生在「发送时组装条目行」这一处（R9 我方调整拍板）。

import type { Translator } from "./i18n";
import type { SessionPointer } from "./sessionCatalogTypes";
import { formatSessionPointerEntryLine } from "./sessionPointerLines";

// ── `@` 可逆字段编码（R9，GPT 规则原文）────────────────────────────────────
//
// 编码：对原字段单次扫描——半角 `@` 写成字面量 `\u0040`；原文已含字面量
// `\u0040` 或 `\u005c` 时，只把其起始反斜杠编码为 `\u005c`；其他普通路径
// 分隔符（含 `\` 后接其他字符）不动。`\@` 不可用（仍含半角符号）。
//   例：`a@b` → `a\u0040b`；字面量 `a\u0040b` → `a\u005cu0040b`。
// 解码：只遍历一次，不递归——解码产物不再参与匹配。
// 不变量：encode 后的串不含半角 `@`；decode(encode(x)) === x。

const ESCAPE_AT = "\\u0040";
const ESCAPE_BACKSLASH = "\\u005c";

export function encodeRefEntryField(value: string): string {
  let out = "";
  let i = 0;
  while (i < value.length) {
    const rest = value.slice(i);
    if (value[i] === "@") {
      out += ESCAPE_AT;
      i += 1;
      continue;
    }
    if (value[i] === "\\" && (rest.startsWith(ESCAPE_AT) || rest.startsWith(ESCAPE_BACKSLASH))) {
      // 字面转义串的起始反斜杠才编码；`\` 后接其他字符（Windows 分隔符
      // 等）保持原样——这正是「其他普通路径分隔符不动」的含义。
      out += ESCAPE_BACKSLASH;
      i += 1;
      continue;
    }
    out += value[i];
    i += 1;
  }
  return out;
}

export function decodeRefEntryField(value: string): string {
  let out = "";
  let i = 0;
  while (i < value.length) {
    if (value.startsWith(ESCAPE_AT, i)) {
      out += "@";
      i += ESCAPE_AT.length;
      continue;
    }
    if (value.startsWith(ESCAPE_BACKSLASH, i)) {
      out += "\\";
      i += ESCAPE_BACKSLASH.length;
      continue;
    }
    out += value[i];
    i += 1;
  }
  return out;
}

// ── 字段规整（R4/R9 统一格式化入口的输入净化）──────────────────────────────
//
// 自动生成的条目字段限定单行：换行/制表符 → 空格；内层「」→『』（外层
// 模板用「{title}」包裹，内层必须换深引号）；去反引号（防 Markdown 注入
// 进提交头）；压缩连续空白。ID 另有形态校验。

export function sanitizeEntryTitle(value: string): string {
  return value
    .replace(/[\r\n\t]+/gu, " ")
    .replace(/[「」]/gu, "『")
    .replace(/『』/gu, "")
    .replace(/`/gu, "")
    .replace(/\s{2,}/gu, " ")
    .trim();
}

export function sanitizeEntryPath(value: string): string {
  return value.replace(/[\r\n\t]+/gu, " ").replace(/`/gu, "").trim();
}

// isPlausibleReferenceId：条目稳定标识的形态闸（R4「校验 ID」）。非空、
// 无空白、无控制字符、长度有界。含 `@` 不拒绝——发送时经编码兜底。
export function isPlausibleReferenceId(value: string): boolean {
  return value.length > 0 && value.length <= 300 && !/[\s\u0000-\u001f]/u.test(value);
}

// ── 引用条目统一格式化入口（R9）───────────────────────────────────────────
//
// 四类条目的动态字段（title / projectName / projectRoot / 各 ID）都经
// formatReferenceEntryLine 这一个入口规整 + 编码后交给三语模板；批 B
// （tl2413）在这个入口上追加只读显示摘要，不得另起第二套。
//
// 返回 null = 该条目不产出可发送行（session 且连降级条件都不满足时）。

export type ReferenceEntryKind = NonNullable<SessionPointer["kind"]>;

export function referenceEntryKindOf(pointer: SessionPointer): ReferenceEntryKind {
  // 缺 kind 视为 session（旧草稿兼容，R4/R10）。
  return pointer.kind ?? "session";
}

export function formatReferenceEntryLine(pointer: SessionPointer, t: Translator): string | null {
  const kind = referenceEntryKindOf(pointer);
  const title = encodeRefEntryField(sanitizeEntryTitle(pointer.title ?? ""));
  if (kind === "session") {
    const topicId = encodeRefEntryField((pointer.topicId ?? "").trim());
    const contactId = (pointer.contactId ?? "").trim();
    if (contactId) {
      // 与 @ sessions: 逐字同源（A8）：字段无特殊字符时编码是恒等变换，
      // 输出与 formatSessionPointerEntryLine 逐字相等。
      return formatSessionPointerEntryLine(
        { ...pointer, contactId: encodeRefEntryField(contactId), topicId, title: title || encodeRefEntryField(contactId) },
        t,
      );
    }
    if (!topicId) return null;
    // 降级变体：前缀与提示语逐字不变，只如实写联系人状态（R4）。
    const shownTitle = title || topicId;
    return pointer.contactState === "unverified"
      ? t("composer.sessionPointerEntryUnverified", { title: shownTitle, topicId })
      : t("composer.sessionPointerEntryNoContact", { title: shownTitle, topicId });
  }
  if (kind === "topicGroup") {
    const groupName = title || encodeRefEntryField(sanitizeEntryTitle(pointer.groupTitle ?? ""));
    if (!groupName) return null;
    const projectName = encodeRefEntryField(sanitizeEntryTitle(pointer.projectName ?? ""));
    // 无 projectName → 省略所属项目段（R4 字段规整）。
    return projectName
      ? t("composer.referenceEntryTopicGroup", { title: groupName, projectName })
      : t("composer.referenceEntryTopicGroupNoProject", { title: groupName });
  }
  if (kind === "project") {
    if (!title) return null;
    const projectRoot = encodeRefEntryField(sanitizeEntryPath(pointer.projectRoot ?? ""));
    // 无 projectRoot → 只留项目名，不输出空括号。
    return projectRoot
      ? t("composer.referenceEntryProject", { title, projectRoot })
      : t("composer.referenceEntryProjectNoRoot", { title });
  }
  // projectGroup
  if (!title) return null;
  return t("composer.referenceEntryProjectGroup", { title });
}

// formatNumberedReferenceBlock：发送组装的编号引用段——每行 `{N} ` + 条目
// 文案（R9 示例形态）。无 slot（理论上恢复后必有）回退无前缀行；无条目
// 返回空串（调用方保持原流程逐字一致）。
export function formatNumberedReferenceBlock(pointers: SessionPointer[], t: Translator): string {
  const lines: string[] = [];
  for (const pointer of pointers) {
    const line = formatReferenceEntryLine(pointer, t);
    if (!line) continue;
    lines.push(Number.isInteger(pointer.slot) && (pointer.slot ?? 0) > 0 ? `{${pointer.slot}} ${line}` : line);
  }
  return lines.join("\n");
}

// ── 正文 {N} 占位符（R5/R7/R8）────────────────────────────────────────────

// countPlaceholderHits：正文里 {N} 的精确命中数——{1} 不匹配 {10}
// （\{1\} 要求 } 紧跟 1，天然不命中 {10}/{11}）。
export function countPlaceholderHits(text: string, slot: number): number {
  if (!Number.isInteger(slot) || slot <= 0) return 0;
  const matches = text.match(new RegExp(`\\{${slot}\\}`, "gu"));
  return matches ? matches.length : 0;
}

// placeholderSlotSet：正文中实际出现的编号集合（含悬空）。
export function placeholderSlotSet(text: string): Set<number> {
  const slots = new Set<number>();
  for (const match of text.matchAll(/\{(\d+)\}/gu)) {
    const slot = Number(match[1]);
    if (Number.isInteger(slot) && slot > 0) slots.add(slot);
  }
  return slots;
}

// danglingPlaceholderSlots：正文 {N} 而无对应条目（R8 悬空检测）。
export function danglingPlaceholderSlots(text: string, pointers: readonly SessionPointer[]): number[] {
  const assigned = new Set(pointers.map((p) => p.slot).filter((slot): slot is number => Number.isInteger(slot ?? NaN) && (slot ?? 0) > 0));
  return [...placeholderSlotSet(text)].filter((slot) => !assigned.has(slot)).sort((a, b) => a - b);
}

// removePlaceholderHits：从后往前删除全部精确命中（不碰 {10} 这类相邻
// 编号），返回 { text, removed }。
export function removePlaceholderHits(text: string, slot: number): { text: string; removed: number } {
  if (!Number.isInteger(slot) || slot <= 0) return { text, removed: 0 };
  const pattern = new RegExp(`\\{${slot}\\}`, "gu");
  let removed = 0;
  const next = text.replace(pattern, () => {
    removed += 1;
    return "";
  });
  return { text: next, removed };
}

// ── 插入位置补空格（R5：句中插入两侧各恰一个空格；不补换行）───────────────

// buildPlaceholderInsert：在 [start,end) 选区位置插入 {N}。仅当前一字符
// 既非空白也非行首时补一个空格，后一字符既非空白也非结尾时补一个空格；
// 选区有内容时被替换。返回插入串（不含定位）。
export function buildPlaceholderInsert(text: string, start: number, end: number, slot: number): string {
  const before = text.slice(0, Math.max(0, Math.min(start, text.length)));
  const after = text.slice(Math.max(start, Math.min(end, text.length)));
  const token = `{${slot}}`;
  const needsLeading = before.length > 0 && !/\s$/u.test(before);
  const needsTrailing = after.length > 0 && !/^\s/u.test(after);
  return `${needsLeading ? " " : ""}${token}${needsTrailing ? " " : ""}`;
}

// ── 队列合并守卫（R15：含编号引用的项不合并）──────────────────────────────

// guidanceTextHasNumberedReference：正文/提交体含 {N} 占位符。
export function guidanceTextHasNumberedReference(text: string): boolean {
  return /\{\d+\}/u.test(text);
}
