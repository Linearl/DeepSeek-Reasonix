// tl2413（批 B）：提交稿头部引用段解析器。
//
// 批 A 组装的提交稿开头是「编号条目段」（每行 `{N} ` + 条目文案，统一格式化
// 入口 formatReferenceEntryLine 产出；更早的历史消息是无编号的 [会话指针] 行
// 块），随后一个空行，再接转录块（可选）与正文。本模块从提交稿**开头**识别
// 这段结构化头部，供两条链路共用（R2 重开识别 / R3 编辑重发剥头恢复）：
//   - 重开识别：识别结果只作只读对照，证据不足宁少画（不删字、不改写）。
//   - 编辑重发：剥出头部后把正文区间替换为编辑稿，隐藏前缀保真拼回（A26）。
//
// 识别规则（R2 摘录）：
//   - 只认**连续合法**的行，到首个空行即停（兼容 LF / CRLF）；
//   - 行号须为唯一正安全整数（允许 1,3 留空洞）；不接受 0、重复号；
//   - 三语按发送时可能使用的模板匹配（不能只认当前界面语言）；
//   - 一个块内形态必须一致（全编号行 or 全裸指针行）——混合形态视为拼接
//     痕迹，整体拒绝；
//   - 头部解析预算 8 KiB（初始值，可按实测调整）：预算内没等到块终点（空
//     行）就整体放弃，不截断发送；
//   - 互证（R2「像引用≠系统生成」）：剥出的行若出现在原显示稿中，说明它是
//     正文伪头（显示稿=正文本身），整体拒绝——宁少画，不剥字。
//   - 转录块内部分段一律不碰（R2 红线）：正文与转录块的切分只信「当前用户
//     问题：」footer 的**唯一**出现（同语言配对）；出现 0 次（截断）或 ≥2 次
//     （转录内容含伪分隔）都判不可恢复，不猜。

import { en } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";

/** 头部解析预算（字符数，初始值 8 KiB；任务书 §R2：可按实测调整）。 */
export const SUBMIT_HEAD_PARSE_BUDGET = 8 * 1024;

type Dict = Record<string, string>;

// 批 A 条目行模板键（三语同键）。骨架形态固定，动态字段单行。
const ENTRY_TEMPLATE_KEYS = [
  "composer.sessionPointerEntry",
  "composer.sessionPointerEntryNoTopic",
  "composer.sessionPointerEntryNoContact",
  "composer.sessionPointerEntryUnverified",
  "composer.referenceEntryTopicGroup",
  "composer.referenceEntryTopicGroupNoProject",
  "composer.referenceEntryProject",
  "composer.referenceEntryProjectNoRoot",
  "composer.referenceEntryProjectGroup",
] as const;

const TRANSCRIPT_HEADER_KEY = "composer.sessionContextHeader";
const TRANSCRIPT_FOOTER_KEY = "composer.sessionContextFooter";

// 模板占位符 → 宽松单行匹配段（非贪婪，模板尾部骨架锚定终点）。
// 两步法：先把占位符换成哨兵（\u0000）再转义——直接转义后 `{` 变 `\{`，
// 占位符模式就再也匹配不上了。
const PLACEHOLDER_RE = /\{(title|contactId|topicId|projectName|projectRoot)\}/g;
const PLACEHOLDER_SENTINEL = "\u0000";

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

/** 模板字符串 → 整行匹配正则（^...$）。 */
function templateToRegExp(template: string): RegExp {
  const body = escapeRegExp(template.replace(PLACEHOLDER_RE, PLACEHOLDER_SENTINEL))
    .split(PLACEHOLDER_SENTINEL)
    .join("[^\\n]*?");
  return new RegExp(`^${body}$`, "u");
}

interface TranscriptTemplates {
  header: string;
  footer: string;
}

// 同语言 header/footer 配对（三语各一对；header 缺失的语言整对剔除）。
let ENTRY_LINE_REGEXPS: RegExp[] | null = null;
let TRANSCRIPT_TEMPLATE_PAIRS: TranscriptTemplates[] | null = null;

function locales(): readonly Dict[] {
  return [zh as unknown as Dict, en as unknown as Dict, zhTW as unknown as Dict];
}

function entryLineRegexps(): RegExp[] {
  if (!ENTRY_LINE_REGEXPS) {
    const list: RegExp[] = [];
    for (const locale of locales()) {
      for (const key of ENTRY_TEMPLATE_KEYS) {
        const template = locale[key];
        if (template) list.push(templateToRegExp(template));
      }
    }
    ENTRY_LINE_REGEXPS = list;
  }
  return ENTRY_LINE_REGEXPS;
}

function transcriptTemplatePairs(): TranscriptTemplates[] {
  if (!TRANSCRIPT_TEMPLATE_PAIRS) {
    const pairs: TranscriptTemplates[] = [];
    for (const locale of locales()) {
      const header = locale[TRANSCRIPT_HEADER_KEY];
      const footer = locale[TRANSCRIPT_FOOTER_KEY];
      if (header && footer) pairs.push({ header, footer });
    }
    TRANSCRIPT_TEMPLATE_PAIRS = pairs;
  }
  return TRANSCRIPT_TEMPLATE_PAIRS;
}

export interface SubmitHeadRefBlock {
  /** 剥出的头部原始行（按原文顺序，保留 `{N} ` 前缀）。 */
  lines: string[];
  /** 编号行升序去重后的编号集合（裸指针块为空数组）。 */
  slots: number[];
  /** 头部是否为编号形态（true=批 A `{N} ` 行；false=旧式裸 [会话指针] 行）。 */
  numbered: boolean;
  /** 头部之后、首个空行之后的全部剩余（保留原文，含转录块与正文）。 */
  remainder: string;
}

export interface ParseSubmitHeadRefBlockOptions {
  /** 原显示稿（互证用）：剥出的行若出现在其中 → 判伪头，整体拒绝。 */
  displayText?: string;
  /** 头部解析预算（字符数）。默认 SUBMIT_HEAD_PARSE_BUDGET。 */
  budget?: number;
}

function displayLineSet(displayText: string): Set<string> {
  return new Set(displayText.split(/\r?\n/).map((line) => line.trim()));
}

function headLinesConflictWithDisplay(headLines: readonly string[], displayText: string | undefined): boolean {
  if (displayText === undefined) return false;
  const displayLines = displayLineSet(displayText);
  return headLines.some((line) => displayLines.has(line.trim()));
}

/**
 * 从提交稿开头解析引用段头部。返回 null = 无可证头部（不剥、不改写）。
 *
 * 判定失败一律返回 null 而不是部分结果——调用方（编辑重发/重开识别）都以
 * 「宁少画」为失败方向，半截头部没有任何安全用途。
 */
export function parseSubmitHeadRefBlock(
  submitText: string,
  options: ParseSubmitHeadRefBlockOptions = {},
): SubmitHeadRefBlock | null {
  const budget = options.budget ?? SUBMIT_HEAD_PARSE_BUDGET;
  const truncated = submitText.length > budget;
  const source = truncated ? submitText.slice(0, budget) : submitText;
  const lines = source.split(/\r?\n/);
  const slots = new Set<number>();
  const headLines: string[] = [];
  let numberedForm: boolean | null = null;
  const regexps = entryLineRegexps();

  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i];
    if (line.trim() === "") {
      // 首个空行=块终点。空行后的剩余从下一行起。
      if (headLines.length === 0) return null; // 开头就是空行=无头部
      if (headLinesConflictWithDisplay(headLines, options.displayText)) return null;
      return {
        lines: headLines,
        slots: [...slots].sort((a, b) => a - b),
        numbered: numberedForm === true,
        remainder: lines.slice(i + 1).join("\n"),
      };
    }
    const numberedMatch = line.match(/^\{(\d+)\} (.+)$/);
    if (numberedMatch) {
      if (numberedForm === false) return null; // 形态混拼=拒绝
      const slot = Number(numberedMatch[1]);
      if (!Number.isSafeInteger(slot) || slot <= 0 || slots.has(slot)) return null;
      const content = numberedMatch[2];
      if (!regexps.some((re) => re.test(content))) return null;
      slots.add(slot);
      headLines.push(line);
      numberedForm = true;
      continue;
    }
    if (regexps.some((re) => re.test(line))) {
      if (numberedForm === true) return null; // 形态混拼=拒绝
      headLines.push(line);
      numberedForm = false;
      continue;
    }
    return null; // 非模板行=头部到此为止且无空行终点=不可判定
  }
  // 整份文本都是头部（没有空行结尾）。仅在未截断时接受，remainder 为空。
  if (headLines.length === 0) return null;
  if (truncated) return null; // 预算截断且没等到块终点：不可判定，放弃
  if (headLinesConflictWithDisplay(headLines, options.displayText)) return null;
  return { lines: headLines, slots: [...slots].sort((a, b) => a - b), numbered: numberedForm === true, remainder: "" };
}

export interface TranscriptSplit {
  /** 转录块部分（含尾部 footer 与其后的换行）。 */
  transcriptPart: string;
  /** footer 之后的原正文提交形态。 */
  bodyPart: string;
}

/**
 * 在剥头后的剩余文本中定位转录块与正文的边界。
 *
 * 返回 null 有两种语义（调用方用 hasTranscriptHeader 区分）：
 *   - 无转录块（正常：remainder 就是正文提交形态）；
 *   - 有转录块但边界不可证（footer 0 次/≥2 次出现）——R2 红线：不猜。
 */
export function splitTranscriptFromRemainder(remainder: string): TranscriptSplit | null {
  const pairs = transcriptTemplatePairs();
  for (const pair of pairs) {
    const headerIndex = remainder.indexOf(pair.header);
    if (headerIndex < 0) continue;
    const first = remainder.indexOf(pair.footer, headerIndex);
    if (first < 0) return null; // 截断（同语言 footer 缺失）→ 不可判
    if (remainder.indexOf(pair.footer, first + 1) >= 0) return null; // 伪分隔 → 不可判
    // transcriptPart 含 footer 行及其后的一个换行（组装以 `${footer}\n` 收尾；
    // 保留换行让「转录块逐字拼回」后正文另起一行）。
    let transcriptEnd = first + pair.footer.length;
    if (remainder.startsWith("\r\n", transcriptEnd)) transcriptEnd += 2;
    else if (remainder.startsWith("\n", transcriptEnd)) transcriptEnd += 1;
    return { transcriptPart: remainder.slice(0, transcriptEnd), bodyPart: remainder.slice(transcriptEnd) };
  }
  return null; // 无转录块
}

/** 三语任一转录块头是否出现在文本中。 */
export function hasTranscriptHeader(text: string): boolean {
  return transcriptTemplatePairs().some((pair) => text.includes(pair.header));
}
