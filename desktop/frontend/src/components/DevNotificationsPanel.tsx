import React from "react";
import {
  DevActionExecutors,
  DevNotification,
  DevNotifySnapshot,
  executeDevNotificationAction,
} from "../lib/devNotifications";

export interface DevNotificationsPanelProps {
  snapshot: DevNotifySnapshot;
  onMarkRead: (uuid: string) => void;
  onVote: (pollId: string, optionId: string) => void;
  actionExecutors?: DevActionExecutors;
}

/**
 * Lightweight developer notifications & polls panel (tl2116).
 * Renders null when disabled or empty so default views stay untouched.
 */
export const DevNotificationsPanel: React.FC<DevNotificationsPanelProps> = ({
  snapshot,
  onMarkRead,
  onVote,
  actionExecutors = {},
}) => {
  if (!snapshot.enabled) return null;
  if (snapshot.notifications.length === 0 && snapshot.polls.length === 0) return null;

  const handleAccept = (n: DevNotification) => {
    if (n.accept) {
      executeDevNotificationAction(n.accept, actionExecutors);
    }
    onMarkRead(n.uuid);
  };

  return (
    <section className="dev-notify-panel" data-testid="dev-notify-panel">
      {snapshot.notifications.length > 0 && (
        <div className="dev-notify-list" data-testid="dev-notify-list">
          {snapshot.notifications.map((n) => (
            <article key={n.uuid} className="dev-notify-card" data-testid={`dev-notify-${n.uuid}`}>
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
          ))}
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
