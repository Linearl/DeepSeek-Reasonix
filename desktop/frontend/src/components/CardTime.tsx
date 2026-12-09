// 任务998：卡片时间戳元素——createdAt（epoch ms）→ 三档绝对时间，title 保留
// 完整本地化日期兜底（与 Message.tsx 气泡同款契约）。useTick 只在有时间戳
// 时挂（跨档只在跨天那一刻需要重绘）。
//
// tl2151: 从 TranscriptCards.tsx 平移成独立模块——MergedMessageCard 的合并卡
// 分段要接同一时间戳（tl2146 CardTime 已在单条渲染道，本件继承到分段），而
// TranscriptCards 反向 import MergedMessageCard（tl2108 合并折叠卡），直接
// 引用会成环。TranscriptCards 原位 re-export，全部既有 import 点零改动；
// 函数体逐字节平移，单一真相源不另起一份。
import { getLocale } from "../lib/i18n";
import { formatMessageTimestamp, formatTimestampMs } from "../lib/messageTimestamp";
import { useTick } from "../lib/workStatus";

export function CardTime({ createdAt, className }: { createdAt: number | undefined; className: string }) {
  const sentAt = createdAt == null ? null : new Date(createdAt);
  const now = useTick(sentAt !== null);
  if (!sentAt) return null;
  return (
    <time className={className} dateTime={sentAt.toISOString()} title={formatTimestampMs(sentAt.getTime())}>
      {formatMessageTimestamp(sentAt, new Date(now), getLocale())}
    </time>
  );
}
