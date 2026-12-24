// tl2413（批 B）R2/R6：气泡内引用卡的即时摘要（refSummary）。
//
// 发送现场由统一格式化入口的同一批已规整字段一次产出（「摘要随现有本地用
// 户消息走，仅含编号、类型、必要的显示字段及附带结果」）：不复制转录、不
// 写第二份可编辑列表、不参与模型输入、不进历史持久化（useController 内存
// 字段）。摘要以版本前缀 + 单行 JSON 随 user 行挂载，行内消费——身份绑定
// 沿 tl2256 R4 的 submissionId → messageId 链（R6：不另造第三种键，不按
// 正文相同补挂，A31/B21）。
//
// 卡面与复制一律取原值（批 A 的 `@` 编码不进卡面，R9 我方拍板）。

import { describeSubmitHeadRefLine, parseSubmitHeadRefBlock, type RefHeadLineInfo, type SubmitHeadRefBlock } from "./submitHeadRefBlock";
import type { Translator } from "./i18n";

export type RefBubbleKind = "session" | "topicGroup" | "project" | "projectGroup" | "transcript";

export interface RefBubbleCard {
  /** 编号（1 起；附带对话卡无编号）。 */
  slot?: number;
  kind: RefBubbleKind;
  /** 卡面主标题（原值）。 */
  title: string;
  /** 副标题（R5 说明文案；仅地址卡=「仅提供地址」及短 ID）。 */
  subtitle: string;
  /** 显式复制按钮取的原值（完整 ID / 完整路径）；无则不提供复制。 */
  copyValue?: string;
  /** 附带对话卡的结果态（A32：attached/empty/failed 三态如实显示）。 */
  transcriptState?: "attached" | "empty" | "failed";
  /** 附带对话卡的实际纳入条数。 */
  attachedCount?: number;
  /** 附带对话卡截断标志（A32：如实标注「可能未含全部」，不翻译成「已省略 N 条」）。 */
  truncated?: boolean;
}

const SUMMARY_PREFIX = "rv1|";

export interface BuildRefSummaryEntry {
  slot?: number;
  kind: Exclude<RefBubbleKind, "transcript">;
  title: string;
  subtitle: string;
  copyValue?: string;
}

export interface BuildRefSummaryTranscript {
  title: string;
  transcriptState: "attached" | "empty" | "failed";
  attachedCount?: number;
}

/**
 * 组装摘要（发送现场一次产出）。编号卡升序去重由调用方保证（批 A 条目
 * 模型 slot 唯一）；附带对话卡不编号、每会话一张（`# past:chats` 可多个会话）。
 * 产物以 `\n` 分隔行拼接——每行一条版本化 JSON，行数=卡数。
 */
export function buildRefSummary(entries: BuildRefSummaryEntry[], transcripts: BuildRefSummaryTranscript[]): string {
  const lines: string[] = [];
  for (const entry of [...entries].sort((a, b) => (a.slot ?? 0) - (b.slot ?? 0))) {
    lines.push(SUMMARY_PREFIX + JSON.stringify(entry));
  }
  for (const transcript of transcripts) lines.push(SUMMARY_PREFIX + JSON.stringify({ kind: "transcript", ...transcript }));
  return lines.join("\n");
}

/** 解析摘要（行内消费）。坏行/未知版本逐行丢弃——宁少画。 */
export function parseRefSummary(raw: string | undefined): RefBubbleCard[] {
  if (!raw) return [];
  const cards: RefBubbleCard[] = [];
  const seenSlots = new Set<number>();
  for (const line of raw.split("\n")) {
    if (!line.startsWith(SUMMARY_PREFIX)) continue;
    let parsed: unknown;
    try {
      parsed = JSON.parse(line.slice(SUMMARY_PREFIX.length));
    } catch {
      continue;
    }
    if (!parsed || typeof parsed !== "object") continue;
    const record = parsed as Record<string, unknown>;
    if (typeof record.kind !== "string") continue;
    if (typeof record.title !== "string" || !record.title) continue;
    if (record.slot !== undefined) {
      const slot = Number(record.slot);
      if (!Number.isSafeInteger(slot) || slot <= 0 || seenSlots.has(slot)) continue;
      seenSlots.add(slot);
      cards.push({
        slot,
        kind: record.kind as RefBubbleKind,
        title: record.title,
        subtitle: typeof record.subtitle === "string" ? record.subtitle : "",
        copyValue: typeof record.copyValue === "string" ? record.copyValue : undefined,
        transcriptState: typeof record.transcriptState === "string" ? (record.transcriptState as RefBubbleCard["transcriptState"]) : undefined,
        attachedCount: typeof record.attachedCount === "number" ? record.attachedCount : undefined,
      });
      continue;
    }
    if (record.kind !== "transcript") continue;
    cards.push({
      kind: "transcript",
      title: record.title,
      subtitle: typeof record.subtitle === "string" ? record.subtitle : "",
      transcriptState: typeof record.transcriptState === "string" ? (record.transcriptState as RefBubbleCard["transcriptState"]) : undefined,
      attachedCount: typeof record.attachedCount === "number" ? record.attachedCount : undefined,
    });
  }
  // 编号卡升序、附带对话卡殿后（R1 排列形态）。
  return cards.sort((a, b) => (a.slot ?? Number.POSITIVE_INFINITY) - (b.slot ?? Number.POSITIVE_INFINITY));
}

/** 短 ID：完整 ID 过长时卡面截断显示（复制仍取原值）。 */
export function shortRefId(value: string): string {
  if (value.length <= 14) return value;
  return `${value.slice(0, 10)}…`;
}

// ── tl2467：提交稿头块 → 引用卡（单一映射源）─────────────────────────────
//
// 卡片数据只认提交稿头部结构（tl2413 B16 对偶：不做「全文找 {1}」，不从
// 转录标题推断附带成功）。两条消费面共用同一映射，防第二真相源：
//   - 重开识别（useTranscriptRowRenderer，tl2413 A25：有显示稿可互证）；
//   - steer 气泡（TranscriptCards.SteerCard，tl2467：notice 文本=提交稿形态，
//     无第二显示面可互证——头部结构全验（三语模板+唯一正整数号+空行终点+
//     8KiB 预算，parseSubmitHeadRefBlock 全量判定）即画，失败宁少画不删字）。

function refHeadCardSubtitle(info: RefHeadLineInfo, t: Translator): string {
  if (info.kind === "session") {
    const id = info.contactId || info.topicId || "";
    return t("msg.refCardSessionSubtitle", { id });
  }
  if (info.kind === "topicGroup") {
    return info.projectName ? t("msg.refCardTopicGroupSubtitle", { project: info.projectName }) : t("msg.refCardTopicGroupNoProjectSubtitle");
  }
  if (info.kind === "project") {
    return info.projectRoot ? t("msg.refCardProjectSubtitle", { path: info.projectRoot }) : t("msg.refCardProjectNoRootSubtitle");
  }
  return t("msg.refCardProjectGroupSubtitle");
}

/** 提交稿头块 → 引用卡（只认编号行；识别失败宁少画）。 */
export function refCardsFromHeadBlock(head: SubmitHeadRefBlock, t: Translator): RefBubbleCard[] {
  const cards: RefBubbleCard[] = [];
  for (const line of head.lines) {
    const info = describeSubmitHeadRefLine(line);
    if (!info || info.slot === undefined) continue;
    cards.push({
      slot: info.slot,
      kind: info.kind,
      title: info.title,
      subtitle: refHeadCardSubtitle(info, t),
      copyValue: info.contactId || info.projectRoot || undefined,
    });
  }
  return cards;
}

/**
 * 重开识别（tl2413 A25 语义原样上移）：从提交稿开头解析连续合法编号行，
 * 与原显示稿互证（剥出的行出现在显示稿=伪头，整体拒绝）。证据不足一律
 * 空数组——宁少画、不删字、不改写。
 */
export function detectReopenRefCards(submitText: string | undefined, displayText: string, t: Translator): RefBubbleCard[] {
  if (!submitText || !submitText.trim()) return [];
  const head = parseSubmitHeadRefBlock(submitText, { displayText });
  if (!head) return [];
  return refCardsFromHeadBlock(head, t);
}
