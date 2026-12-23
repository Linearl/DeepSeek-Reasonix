// tl2430：发送现场展示面（refSendFace）跨管线收敛——引用卡形态振荡修复的
// 数据层过户件（档2 前端面，与 surfaceAdmission 同族：页面到达方向的行源
// 收敛判定）。消费方=useController 五个页面到达 case（history / history_page
// replace / history_replace / history_rebase / history_prepend）。
//
// 现场定谳（20261223 包167 装机 B 组三截图 + desktop.log twin_fold_by_id 埋点
// + 磁盘 transcript/.display.json 三方互证）：同一消息行在不同时刻由不同行源
// 接管——乐观行（带 refSummary，卡片态）回合结束被 history_rebase 按 id 折叠
// 进页面行（无 refSummary，卡片存亡落到重开识别 fallback；fallback 又对页面
// 行 text 形态敏感——sidecar 命中=token 形态成、未命中=raw 形态被互证判伪头
// ——而 sidecar 写在回合收尾，与前端拉页存在时序窗）→ 卡片形态随行源来回
// 振荡。根子在数据层：refSummary 是发送现场一次产出的内存字段，折叠/换页把
// 行换掉时字段跟着丢。
//
// 收敛口径（单一数据源，不造第二种键——A31/B21/R6 纪律沿用）：发送现场的
// 只读展示面（refSummary + 显示稿 text）只在发送现场产出一次；页面行接管同一
// 消息时（且仅当 messageId 身份精确相等）把被替换行上的发送面**随身份过户**
// 给页面行。text 一并过户的原因：sidecar 时序窗内的 raw 形态页行（条目行内联）
// 与发送现场 token 形态是同一消息的两个显示读法，过户后行数据同构（任务书档2
// 「禁止缓存行/重建行字段分叉」），否则出现「卡片+条目行内联」第三形态。
// text 分叉只发生在带引用的行上（普通消息 RawContent==显示稿，无分叉），故
// 过户面与摘要面同门（仅带 refSummary 的行），爆炸半径不扩大。不同步 Go 持久
// 化（tl2256 R4 已拍板「内存字段，不进历史持久化」；重启后由 fallback 在
// sidecar 已落盘的 token 形态行上确定性出卡，两形态读取兼容）。只认 messageId，
// 绝不按正文同文补挂（同文不同消息合法，A31/B21）。
//
// non-goals：不动 detectReopenRefCards/parseSubmitHeadRefBlock 保守语义
// （A24/A25 原样）；不动行数据模型与 {N} 编号；不动卡片布局（tl2429 面）。

import type { Item } from "./useController";

/** 发送现场只读展示面（摘要+显示稿），按 durable messageId 索引。 */
export interface RefSendFace {
  refSummary: string;
  displayText: string;
}

/** 收集被替换行上的发送现场展示面（仅带 refSummary+messageId 的 user 行）。 */
export function refSendFacesByMessageId(items: readonly Item[]): Map<string, RefSendFace> {
  const out = new Map<string, RefSendFace>();
  for (const item of items) {
    if (item.kind !== "user" || !item.refSummary || !item.messageId) continue;
    out.set(item.messageId, { refSummary: item.refSummary, displayText: item.text });
  }
  return out;
}

/**
 * 页面行接管时按身份回填发送面：行自带摘要优先（不被覆盖）；无 id/无匹配不动；
 * text 仅在摘要随过户一并缺失时采纳发送面显示稿（同消息两个显示读法收敛为
 * 发送现场形态，消灭「卡片+条目行内联」第三形态）。
 */
export function backfillRefSendFaces<T extends Item>(items: readonly T[], faces: ReadonlyMap<string, RefSendFace>): T[] {
  if (faces.size === 0) return [...items];
  return items.map((item) => {
    if (item.kind !== "user" || item.refSummary || !item.messageId) return item;
    const face = faces.get(item.messageId);
    if (!face) return item;
    return { ...item, refSummary: face.refSummary, text: face.displayText };
  });
}
