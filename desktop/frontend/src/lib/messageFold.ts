// Task 436: line estimation for the fold gate — moved out of
// components/Message.tsx so lightweight consumers (task 446's hover peek in
// ComposerGuidanceShelf) can reuse the estimator without dragging the whole
// Message/Markdown module graph into the shelf's lazy chunk.
//
// Threshold 14 estimated lines: a user bubble renders ≈22px per line, so 14
// lines ≈ 300px — well above the 200px clamp (folding has to visibly pay off)
// while staying inside the 12–16 line band where anything readable on one
// screen is never folded. Estimated lines weight CJK/fullwidth chars double
// because they render ≈2× wider than Latin glyphs at the bubble's font size.
export const USER_MSG_FOLD_LINE_THRESHOLD = 14;
const USER_MSG_FOLD_UNITS_PER_LINE = 110;

// 任务 705: the cross-session auto-fold collapses the body into a summary bar
// (sender + first line + expand toggle), so folding pays off much earlier than
// task 436's height clamp (which keeps 200px visible). 8 estimated lines ≈
// a quarter screen of bubble text — visibly spammy, while anything shorter
// still reads at a glance unfolded. Same unit weighting as the estimator
// below (CJK counts double).
export const COLLAB_MSG_FOLD_LINE_THRESHOLD = 8;

/** First display line for the 705 summary bar (trimmed; collapse whitespace
 * runs so the preview stays one clean line). Empty text yields "". */
export function firstDisplayLine(text: string): string {
  const first = text.split(/\r?\n/, 1)[0] ?? "";
  return first.trim().replace(/\s{2,}/g, " ");
}

export function estimateUserMessageLines(text: string): number {
  if (!text) return 0;
  let total = 0;
  for (const line of text.split(/\r?\n/)) {
    let units = 0;
    for (const ch of line) units += ch.charCodeAt(0) > 0x2e7f ? 2 : 1;
    total += Math.max(1, Math.ceil(units / USER_MSG_FOLD_UNITS_PER_LINE));
  }
  return total;
}

// tl2125（用户拍板通用口径）: 「不管是用户消息还是协作消息或者别的，长消息都
// 应该能够折叠」——折叠判定唯一真相源就是本文件的估算器 + 阈值常量，本函数
// 只把「估算 ≥ 阈值」这一比较收敛成一处写法，供通用底门的各接线点共用；
// 705 早折叠的历史公式行（Message.tsx 的 collabFoldCandidate）按 task705
// 源码钉保持原样，不走本函数。
//
// 阈值分档说明（同一估算器，按折叠形态分两档，不再有第三种取值）：
// - 摘要条轨（内容离 DOM，只露首行+展开钮）：通用底门 = USER_MSG_FOLD_LINE_
//   THRESHOLD（14 估算行，任意来源常开，tl2125）；collab 705 开关开启时该面
//   提前到 COLLAB_MSG_FOLD_LINE_THRESHOLD（8 估算行，历史语义保留）。
//   channel 面既有折叠（tl2035）同为 8 行，属其自有契约不随本件改动。
// - clamp 轨（内容留在 DOM，视觉高度 200px 截断+渐隐）：USER_MSG_FOLD_LINE_
//   THRESHOLD（14 估算行）——用户行普通长文（Task 436 现状）、steer 纯文本
//   气泡与 unapplied_steer notice 体（tl2125 新接）。
// - 合并载体轨：parseMergedMessage 命中即默认折叠（MergedMessageCard 自身
//   语义，tl2108；tl2125 扩展到 imSource 卡内正文命中形态），不依赖阈值。
export function shouldFoldLongMessage(text: string, threshold: number = USER_MSG_FOLD_LINE_THRESHOLD): boolean {
  return estimateUserMessageLines(text) >= threshold;
}
