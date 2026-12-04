// tl2023: 折叠地图最小形态——折叠回执卡片 #n 源位置可点、点击滚动可达原文段。
//
// 语义与几何（先读）：
// - ranges 小折的笔记 bullet 尾部带 #n 源引用（tl1992 E7，折叠时模型可见视图
//   坐标；tl1993/tl2007 证明它与 canonical 坐标错位，且助手消息无 CreatedAt
//   ——逐条 ref 精确锚定在本机数据面上不可靠）。
// - 回执卡片在转录 items 流中的位置天然界定本折原文段：上一张折叠/压缩卡
//   （含 pending/failed 形态，凡 kind:"compaction" 均为段边界）之后、本卡
//   之前的全部内容行。点击任一 #n 落到该段首个内容行——段级可达，正是
//   验收语义「#n 点击滚动可达原文段」；不伪造逐条精度（诚实形态）。
// - 这是 tl1993 区间映射（tl2007 FoldRangeRecord：ref 区间↔本折原文段）的
//   UI 消费面：对应关系由卡片顺序承载，零新 wire 字段、零 Go 改动、零新
//   页面（复用 compaction 回执展示面，non-goals：不做独立折叠地图面板）。
//
// 本文件保持纯数据逻辑（399 先例）：不 import React，测试无渲染环境可跑。

import type { Item } from "./useController";

/** 笔记文本里一个 #n 源引用的切分片段：原文或引用。 */
export type FoldNoteSegment = { kind: "text"; text: string } | { kind: "ref"; n: number };

/**
 * 把笔记（卡片 summary）按 #n 源引用切开。引用形态 = # 后紧跟十进制数字
 * （tl1992 指令「End every bullet with its source message index in #n
 * format」的产出面）；# 后非数字（标题、十六进制色、锚链接）保持原文。
 */
export function splitFoldNoteRefs(text: string): FoldNoteSegment[] {
  const segments: FoldNoteSegment[] = [];
  const pattern = /#(\d+)/g;
  let cursor = 0;
  let match: RegExpExecArray | null;
  while ((match = pattern.exec(text)) !== null) {
    if (match.index > cursor) segments.push({ kind: "text", text: text.slice(cursor, match.index) });
    segments.push({ kind: "ref", n: Number(match[1]) });
    cursor = match.index + match[0].length;
  }
  if (cursor < text.length) segments.push({ kind: "text", text: text.slice(cursor) });
  return segments;
}

/** 笔记里出现的源引用去重升序（#n 按钮渲染顺序无关，这里供测试/调试）。 */
export function foldNoteRefNumbers(text: string): number[] {
  const seen = new Set<number>();
  for (const segment of splitFoldNoteRefs(text)) {
    if (segment.kind === "ref") seen.add(segment.n);
  }
  return [...seen].sort((a, b) => a - b);
}

export interface FoldSegmentSpan {
  /** 原文段在 items 中的闭区间 [start, end)：start = 上一张折叠卡之后，
   *  end = 本卡自身的下标（不含——本卡是回执，不是原文）。 */
  start: number;
  end: number;
}

/**
 * 本折叠卡原文段在 items 流中的区间。card 必须是 items 里那张卡（按 id 定位
 * ——行投影不保留对象同一性，id 是稳定锚）；找不到卡时返回 null（不可跳，
 * 诚实降级为纯文本展示）。段边界 = 任意 kind:"compaction" 卡（pending 卡
 * 在折叠完成前也占位，失败卡同样圈定上一段的终点）。
 */
export function foldSegmentSpan(items: readonly Item[], card: Item): FoldSegmentSpan | null {
  if (card.kind !== "compaction") return null;
  const cardIndex = items.findIndex((candidate) => candidate.kind === "compaction" && candidate.id === card.id);
  if (cardIndex < 0) return null;
  let start = 0;
  for (let i = cardIndex - 1; i >= 0; i -= 1) {
    if (items[i].kind === "compaction") {
      start = i + 1;
      break;
    }
  }
  return { start, end: cardIndex };
}

/** 段内可作为跳转落点的内容行 item id（user / assistant / tool——转录里
 * 真正承载原文的三类行；notice/phase/compaction 是状态行不作落点）。 */
export function foldSegmentContentIds(items: readonly Item[], span: FoldSegmentSpan): ReadonlySet<string> {
  const ids = new Set<string>();
  for (let i = span.start; i < span.end && i < items.length; i += 1) {
    const item = items[i];
    if (item.kind === "user" || item.kind === "assistant" || item.kind === "tool") ids.add(item.id);
  }
  return ids;
}

/** 跳落点解析所需的最小行结构（转录行的形状子集；用 TranscriptRow 传入即可）。 */
export interface FoldSegmentRowLike {
  kind: string;
  /** 行 key（data-row-key 面，Transcript 层定位滚动用）。 */
  key?: string;
  item?: { id: string };
  items?: ReadonlyArray<{ id: string }>;
}

export interface FoldSegmentJumpTarget {
  /** 落点行所在 item id（Transcript 层用它反查 blockKey/rowKey）。 */
  itemId: string;
  /** 落点行自身（Transcript 层取 rowKey；纯结构传入时可能缺 key）。 */
  row?: FoldSegmentRowLike;
}

/**
 * 按文档顺序找段内第一个内容行命中（blocks 已是文档序）。批量行
 * （tool-batch/tool-group）逐成员匹配。返回 null = 段内无可落点内容行
 * （如整段只有状态行）——调用方诚实不跳。
 */
export function findFirstFoldSegmentRowHit(
  rows: readonly FoldSegmentRowLike[],
  contentIds: ReadonlySet<string>,
): FoldSegmentJumpTarget | null {
  for (const row of rows) {
    if (row.item && contentIds.has(row.item.id)) return { itemId: row.item.id, row };
    if (row.items) {
      for (const member of row.items) {
        if (contentIds.has(member.id)) return { itemId: member.id, row };
      }
    }
  }
  return null;
}
