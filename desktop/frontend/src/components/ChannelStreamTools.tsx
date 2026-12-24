// tl2109：群聊/协作中心聊天面板交互补强共用件（ChannelChatPanel 群聊 +
// CollabChatView 对话链单聊双视图同用，单一实现杜绝双写）。
//
// 两项能力：
//   1. 跳到底部（useChatStreamScroll + ChatJumpBottomButton）：
//      - 独立滚动容器判定（不碰主会话 Transcript 贴底族，零回归冲突）；
//      - 滚离底部（> BOTTOM_THRESHOLD_PX）→ 悬浮圆形向下箭头钮出现；
//      - 点击 → 回到底部且钮消失；
//      - 回底后新消息到达 → 自动贴底；用户停在历史位置时新消息到达不抢滚。
//   2. 关键字搜索消息（filterChatSearchItems + ChatMessageSearchBar）：
//      - 纯前端大小写不敏感过滤（首档非目标：服务端全文索引）；
//      - 空关键字 / 无命中均给明确空态；
//      - 命中列表关键词高亮（<mark>），点击命中项回调宿主定位+高亮该条。

import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode, type RefObject } from "react";
import { ArrowDown, Search, X } from "lucide-react";
import { getLocale, useT } from "../lib/i18n";
import { scrollBehavior } from "../lib/motion";
import { formatMessageTimestamp, formatTimestampMs } from "../lib/messageTimestamp";

/** 距底部 ≤ 36px 视为已贴底（与常见聊天窗口回底容差一致）。 */
export const CHAT_STREAM_BOTTOM_THRESHOLD_PX = 36;

export interface ChatSearchItem {
  id: string;
  senderLabel: string;
  text: string;
  at: number;
}

/** 纯前端关键字过滤（大小写不敏感，空关键字返回空数组）。 */
export function filterChatSearchItems(items: ChatSearchItem[], rawQuery: string): ChatSearchItem[] {
  const needle = rawQuery.trim().toLowerCase();
  if (!needle) return [];
  return items.filter((item) => item.text.toLowerCase().includes(needle));
}

/** tl2148：命中闪高亮时长（2.6s）。单一语义收口：群聊消息闪高亮
 *  （ChannelChatPanel）与主转录行内子串闪高亮（Transcript）共用同一常量，
 *  两面对齐不许各自再写字面量。 */
export const SEARCH_HIGHLIGHT_FLASH_MS = 2600;

/** 将文本按关键字（大小写不敏感）切分为普通片段与高亮 <mark> 片段。 */
export function renderSearchHighlightedText(text: string, rawQuery: string): ReactNode {
  const needle = rawQuery.trim();
  if (!needle) return text;
  const lowerText = text.toLowerCase();
  const lowerNeedle = needle.toLowerCase();
  const parts: ReactNode[] = [];
  let cursor = 0;
  let matchIndex = lowerText.indexOf(lowerNeedle, cursor);
  let keyIndex = 0;
  while (matchIndex !== -1) {
    if (matchIndex > cursor) {
      parts.push(text.slice(cursor, matchIndex));
    }
    const end = matchIndex + needle.length;
    parts.push(
      <mark key={`m-${keyIndex++}`} className="collab-search__mark">
        {text.slice(matchIndex, end)}
      </mark>,
    );
    cursor = end;
    matchIndex = lowerText.indexOf(lowerNeedle, cursor);
  }
  if (cursor < text.length) {
    parts.push(text.slice(cursor));
  }
  return parts.length > 0 ? parts : text;
}

/**
 * 独立聊天流滚动控制（群聊 / 单聊双视图共用）：
 * - 滚离底部 → showJumpBottom = true；
 * - jumpToBottom() → 滚到底部 + atBottom = true + showJumpBottom = false；
 * - 新消息到达（messageCount 增长）且处于贴底态 → 自动贴底；
 * - 切换会话（resetKey 变化）→ 重置为贴底态并滚动到底部。
 */
export function useChatStreamScroll(
  streamRef: RefObject<HTMLDivElement | null>,
  opts: { resetKey: string | null; messageCount: number },
) {
  const { resetKey, messageCount } = opts;
  const [showJumpBottom, setShowJumpBottom] = useState(false);
  const atBottomRef = useRef(true);
  const prevCountRef = useRef(messageCount);
  const prevResetKeyRef = useRef(resetKey);

  const syncScrollState = useCallback(() => {
    const el = streamRef.current;
    if (!el) return;
    const distance = el.scrollHeight - el.scrollTop - el.clientHeight;
    const nearBottom = distance <= CHAT_STREAM_BOTTOM_THRESHOLD_PX;
    atBottomRef.current = nearBottom;
    const scrollable = el.scrollHeight > el.clientHeight + CHAT_STREAM_BOTTOM_THRESHOLD_PX;
    setShowJumpBottom(!nearBottom && scrollable);
  }, [streamRef]);

  const jumpToBottom = useCallback(() => {
    const el = streamRef.current;
    if (el) {
      el.scrollTop = el.scrollHeight;
    }
    atBottomRef.current = true;
    setShowJumpBottom(false);
  }, [streamRef]);

  // 切换群聊/对话链时重置为贴底态并滚到底部。
  useEffect(() => {
    if (prevResetKeyRef.current !== resetKey) {
      prevResetKeyRef.current = resetKey;
      prevCountRef.current = messageCount;
      atBottomRef.current = true;
      setShowJumpBottom(false);
      const el = streamRef.current;
      if (el) {
        el.scrollTop = el.scrollHeight;
      }
    }
  }, [resetKey, messageCount, streamRef]);

  // 新消息到达时：若当前贴底，自动贴底；若用户已上滚看历史，不抢滚。
  useEffect(() => {
    const prev = prevCountRef.current;
    prevCountRef.current = messageCount;
    if (messageCount > prev && atBottomRef.current) {
      const el = streamRef.current;
      if (el) {
        el.scrollTop = el.scrollHeight;
      }
      setShowJumpBottom(false);
    }
  }, [messageCount, streamRef]);

  return {
    showJumpBottom,
    onStreamScroll: syncScrollState,
    jumpToBottom,
  };
}

/** 悬浮「跳到底部」按钮（圆形向下箭头，参照 .transcript__jump-bottom 视觉契约）。 */
export function ChatJumpBottomButton({
  visible,
  onClick,
}: {
  visible: boolean;
  onClick: () => void;
}) {
  const t = useT();
  if (!visible) return null;
  const label = t("collabChat.jumpToBottom");
  return (
    <button
      type="button"
      className="collab-stream__jump-bottom"
      onClick={onClick}
      aria-label={label}
      title={label}
    >
      <ArrowDown size={18} strokeWidth={2.2} aria-hidden="true" />
    </button>
  );
}

/**
 * 定位并高亮流内某条消息的共用辅助：
 * 通过 data-message-id 在容器内查找节点，scrollIntoView 居中可见。
 */
export function scrollStreamToMessage(
  container: HTMLElement | null,
  messageId: string,
): HTMLElement | null {
  if (!container || !messageId) return null;
  const rows = container.querySelectorAll<HTMLElement>("[data-message-id]");
  let target: HTMLElement | null = null;
  for (const row of rows) {
    if (row.getAttribute("data-message-id") === messageId) {
      target = row;
      break;
    }
  }
  if (!target) return null;
  if (typeof target.scrollIntoView === "function") {
    // tl2442: 消息定位消费减动判断——高亮由调用方同步置位，两种档位下
    // 目标高亮均保留。
    target.scrollIntoView({ behavior: scrollBehavior(), block: "center" });
  }
  return target;
}

/** 面板内关键字搜索条 + 命中列表（类微信查找聊天记录，纯前端过滤）。 */
export function ChatMessageSearchBar({
  items,
  query,
  onQueryChange,
  onSelectMessage,
  onClose,
}: {
  items: ChatSearchItem[];
  query: string;
  onQueryChange: (next: string) => void;
  onSelectMessage: (messageId: string) => void;
  onClose: () => void;
}) {
  const t = useT();
  const trimmed = query.trim();
  const matches = useMemo(() => filterChatSearchItems(items, query), [items, query]);

  return (
    <div className="collab-search" role="region" aria-label={t("collabChat.search.label")}>
      <div className="collab-search__bar">
        <Search size={14} className="collab-search__icon" aria-hidden="true" />
        <input
          type="text"
          className="collab-search__input"
          value={query}
          placeholder={t("collabChat.search.placeholder")}
          aria-label={t("collabChat.search.placeholder")}
          autoFocus
          onChange={(e) => onQueryChange(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Escape") {
              e.preventDefault();
              onClose();
            }
          }}
        />
        {query && (
          <button
            type="button"
            className="collab-search__clear"
            aria-label={t("collabChat.search.clear")}
            title={t("collabChat.search.clear")}
            onClick={() => onQueryChange("")}
          >
            <X size={13} aria-hidden="true" />
          </button>
        )}
        <button
          type="button"
          className="btn btn--small collab-search__close"
          onClick={onClose}
        >
          {t("collabGroup.close")}
        </button>
      </div>

      {!trimmed ? (
        <div className="collab-search__empty" data-search-state="empty-query">
          {t("collabChat.search.emptyQuery")}
        </div>
      ) : matches.length === 0 ? (
        <div className="collab-search__empty" data-search-state="no-match">
          {t("collabChat.search.noMatch", { query: trimmed })}
        </div>
      ) : (
        <div className="collab-search__results">
          <div className="collab-search__count">
            {t("collabChat.search.matchCount", { n: matches.length })}
          </div>
          <div className="collab-search__list" role="listbox" aria-label={t("collabChat.search.resultsLabel")}>
            {matches.map((item) => (
              <button
                key={item.id}
                type="button"
                role="option"
                className="collab-search__item"
                data-message-id={item.id}
                onClick={() => onSelectMessage(item.id)}
              >
                <span className="collab-search__itemhead">
                  <span className="collab-search__itemsender">{item.senderLabel}</span>
                  {item.at > 0 && (
                    <span className="collab-search__itemtime" title={formatTimestampMs(item.at)}>
                      {formatMessageTimestamp(new Date(item.at), new Date(), getLocale())}
                    </span>
                  )}
                </span>
                <span className="collab-search__itembody">
                  {renderSearchHighlightedText(item.text, trimmed)}
                </span>
              </button>
            ))}
          </div>
        </div>
      )}
    </div>
  );
}
