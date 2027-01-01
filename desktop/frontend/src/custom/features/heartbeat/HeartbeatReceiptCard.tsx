import { Clock3 } from "lucide-react";
import type { TaskCardReceipt } from "../../../lib/heartbeatReceipt";
import { useAutomationDraftStore } from "../../../store/automationDrafts";
import { useHeartbeatT } from "./heartbeat.i18n";
import { formatInterval } from "./heartbeat.presentation";
import "./heartbeatReceipt.css";

export default function HeartbeatReceiptCard({ receipt, onOpen }: {
  receipt: TaskCardReceipt;
  onOpen?: (receipt: TaskCardReceipt) => void;
}) {
  const t = useHeartbeatT();
  const current = useAutomationDraftStore(({ entries }) => {
    const entry = entries[receipt.taskId];
    return entry?.baseline?.createdAt === receipt.createdAt && !entry.missing
      && (entry.taskRevision ?? 0) >= receipt.revision ? entry.baseline : undefined;
  });
  const { title, interval, enabled } = current ?? receipt;
  return <div className="heartbeat-receipt">
    <Clock3 size={18} aria-hidden="true" />
    <div className="heartbeat-receipt__body">
      <strong title={title}>{title}</strong>
      <span>{t(receipt.action === "created" ? "heartbeat.cardCreated" : "heartbeat.cardUpdated")} · {formatInterval(interval, t)} · {t(enabled ? "heartbeat.cardEnabled" : "heartbeat.cardPaused")}</span>
    </div>
    <button type="button" className="btn btn--secondary btn--small" disabled={!onOpen}
      onMouseDown={(event) => event.preventDefault()} onClick={() => onOpen?.(receipt)}>{t("heartbeat.cardOpen")}</button>
  </div>;
}
