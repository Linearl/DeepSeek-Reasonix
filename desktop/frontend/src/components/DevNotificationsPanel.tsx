import React, { useLayoutEffect } from "react";
import {
  DevActionExecutors,
  DevNotification,
  DevNotifySnapshot,
  executeDevNotificationAction,
} from "../lib/devNotifications";
import {
  clearFamilyNotices,
  dismissNoticesWhere,
  enqueueNotice,
  useNoticeQueue,
  type NoticeEntry,
} from "../lib/noticeQueue";

export interface DevNotificationsPanelProps {
  snapshot: DevNotifySnapshot;
  onMarkRead: (uuid: string) => void;
  onVote: (pollId: string, optionId: string) => void;
  actionExecutors?: DevActionExecutors;
}

/** dev 族条目 id：uuid 去重键（snapshot 重复 uuid 只渲染一张卡，tl2274 §4）。 */
function devNoticeId(uuid: string): string {
  return `dev:${uuid}`;
}

/**
 * Lightweight developer notifications & polls panel (tl2116).
 * Renders null when disabled or empty so default views stay untouched.
 *
 * tl2274：通知列表的队列本体迁统一通知队列 store（lib/noticeQueue dev 族）——
 * snapshot 仍是权威数据面（面板 reconcile 效应把 snapshot 同步进 store：同 id
 * 去重、收缩对账），本组件只保留 UI 外壳（DOM/testid 零改动）。TTL 关闭：
 * expiresAt 语义由后端裁决（前端提前收走 = 行为变更，违反零改动）。
 */
export const DevNotificationsPanel: React.FC<DevNotificationsPanelProps> = ({
  snapshot,
  onMarkRead,
  onVote,
  actionExecutors = {},
}) => {
  const { notices } = useNoticeQueue<DevNotification>("dev");

  // snapshot → store 对账（useLayoutEffect：首帧 paint 前完成，零闪烁）。
  // upsert 保首见顺序（原地刷新）；snapshot 收缩 → store 同步清（markRead 后
  // 父层 refetch 的权威对账路）；enabled=false 等价空 snapshot。
  useLayoutEffect(() => {
    const seen = new Set<string>();
    for (const n of snapshot.notifications) {
      if (!n?.uuid || seen.has(n.uuid)) continue;
      seen.add(n.uuid);
      enqueueNotice<DevNotification>({
        id: devNoticeId(n.uuid),
        family: "dev",
        text: n.title,
        level: "info",
        payload: n,
      });
    }
    dismissNoticesWhere("dev", (entry: NoticeEntry<DevNotification>) => !seen.has(entry.payload.uuid));
  }, [snapshot]);

  // 卸载清场：活族条目是本面板的展示态（与 ask-bg 族同一契约）。
  useLayoutEffect(() => () => clearFamilyNotices("dev"), []);

  if (!snapshot.enabled) return null;
  if (notices.length === 0 && snapshot.polls.length === 0) return null;

  const handleAccept = (n: DevNotification) => {
    if (n.accept) {
      executeDevNotificationAction(n.accept, actionExecutors);
    }
    onMarkRead(n.uuid);
  };

  return (
    <section className="dev-notify-panel" data-testid="dev-notify-panel">
      {notices.length > 0 && (
        <div className="dev-notify-list" data-testid="dev-notify-list">
          {notices.map((entry) => {
            const n = entry.payload;
            return (
              <article key={entry.id} className="dev-notify-card" data-testid={`dev-notify-${n.uuid}`}>
                <h4 className="dev-notify-title">{n.title}</h4>
                <p className="dev-notify-content">{n.content}</p>
                <div className="dev-notify-actions">
                  {n.accept && (
                    <button
                      type="button"
                      data-testid={`dev-notify-accept-${n.uuid}`}
                      onClick={() => handleAccept(n)}
                    >
                      打开
                    </button>
                  )}
                  <button
                    type="button"
                    data-testid={`dev-notify-dismiss-${n.uuid}`}
                    onClick={() => onMarkRead(n.uuid)}
                  >
                    {n.dismiss || "知道了"}
                  </button>
                </div>
              </article>
            );
          })}
        </div>
      )}

      {snapshot.polls.length > 0 && (
        <div className="dev-poll-list" data-testid="dev-poll-list">
          {snapshot.polls.map((poll) => {
            const selected = snapshot.pendingVotes[poll.id] || poll.myVote || "";
            const isPending = Boolean(snapshot.pendingVotes[poll.id]);
            return (
              <article key={poll.id} className="dev-poll-card" data-testid={`dev-poll-${poll.id}`}>
                <h4 className="dev-poll-title">{poll.title}</h4>
                {poll.description && <p className="dev-poll-desc">{poll.description}</p>}
                <div className="dev-poll-options">
                  {poll.options.map((opt) => (
                    <button
                      key={opt.id}
                      type="button"
                      aria-pressed={selected === opt.id}
                      data-testid={`dev-poll-opt-${poll.id}-${opt.id}`}
                      onClick={() => onVote(poll.id, opt.id)}
                    >
                      {opt.label}
                      {typeof opt.votes === "number" ? ` (${opt.votes})` : ""}
                    </button>
                  ))}
                </div>
                {isPending && (
                  <span className="dev-poll-pending" data-testid={`dev-poll-pending-${poll.id}`}>
                    已记录，将于下次轮询捎带提交
                  </span>
                )}
              </article>
            );
          })}
        </div>
      )}
    </section>
  );
};
