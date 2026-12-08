// Feedback inbox (task 121): the experimental panel that lists notes the agent
// wrote through submit_feedback. Read-only view over the local JSONL inbox;
// the Settings switch that enables the panel is the same one that documents
// the tool's existence.

import { useEffect, useState } from "react";
import { createPortal } from "react-dom";
import { app } from "../lib/bridge";
import { reportFrontendLog } from "../lib/frontendLog";
import { useT } from "../lib/i18n";
import { formatIsoTimestamp } from "../lib/messageTimestamp";

export type FeedbackEntry = {
  at: string;
  kind: string;
  text: string;
  tags?: string[];
  session?: string;
  model?: string;
};

import {
  isFeedbackOpen,
  onFeedbackOpenChange,
  setFeedbackEnabled,
  setFeedbackOpen,
} from "../lib/feedbackState";
export { isFeedbackOpen, onFeedbackOpenChange, setFeedbackEnabled, setFeedbackOpen };

// tl1758：本地 formatTime 并入 lib/messageTimestamp.formatIsoTimestamp（ISO 串形态，
// 非法输入回显原文，行为逐字节不变）。
const formatTime = formatIsoTimestamp;

export function FeedbackPanel() {
  const t = useT();
  const [open, setOpen] = useState(isFeedbackOpen);
  const [entries, setEntries] = useState<FeedbackEntry[]>([]);
  const [busy, setBusy] = useState(false);

  useEffect(() => onFeedbackOpenChange((next) => setOpen(next)), []);

  useEffect(() => {
    if (!open) return;
    let cancelled = false;
    const refresh = () => {
      void app
        .ListFeedbackEntries(200)
        .then((rows) => {
          if (!cancelled) setEntries(Array.isArray(rows) ? rows : []);
        })
        .catch(() => {});
    };
    refresh();
    const timer = setInterval(refresh, 4000);
    return () => {
      cancelled = true;
      clearInterval(timer);
    };
  }, [open]);

  if (!open) return null;

  const clear = async () => {
    setBusy(true);
    try {
      await app.ClearFeedbackEntries();
      setEntries([]);
    } finally {
      setBusy(false);
    }
  };

  // Task 172: reveal the on-disk inbox in the file manager. The backend
  // binding creates the directory when missing; the reveal itself rides the
  // existing RevealPath binding (explorer /select on Windows) — no raw exec.
  const openFolder = async () => {
    try {
      const dir = await app.GetFeedbackInboxPath();
      if (dir) await app.RevealPath(dir);
    } catch (e) {
      reportFrontendLog("session-monitor", "feedback open folder failed", String(e));
    }
  };

  return createPortal(
    <div className="feedback-panel" role="dialog" aria-label={t("feedbackInbox.title")}>
      <div className="feedback-panel__head">
        <span className="feedback-panel__title">{t("feedbackInbox.title")}</span>
        <div className="feedback-panel__actions">
          <button type="button" className="btn btn--secondary btn--small" onClick={() => void openFolder()}>
            {t("feedbackInbox.openDir")}
          </button>
          <button type="button" className="btn btn--small" disabled={busy || entries.length === 0} onClick={() => void clear()}>
            {t("feedbackInbox.clear")}
          </button>
          <button type="button" className="btn btn--small" onClick={() => setFeedbackOpen(false)}>
            {t("feedbackInbox.close")}
          </button>
        </div>
      </div>
      {entries.length === 0 ? (
        <div className="feedback-panel__empty">{t("feedbackInbox.empty")}</div>
      ) : (
        <div className="feedback-panel__rows">
          {entries.map((entry, index) => (
            <div key={`${entry.at}-${index}`} className="feedback-panel__row">
              <div className="feedback-panel__meta">
                <span className={`feedback-panel__kind feedback-panel__kind--${entry.kind}`}>{t(`feedbackInbox.kind.${entry.kind}` as "feedbackInbox.kind.bug")}</span>
                <span className="feedback-panel__time">{formatTime(entry.at)}</span>
                {entry.tags?.map((tag) => (
                  <span key={tag} className="feedback-panel__tag">{tag}</span>
                ))}
              </div>
              <div className="feedback-panel__text">{entry.text}</div>
            </div>
          ))}
        </div>
      )}
    </div>,
    document.body,
  );
}
