import { useState } from "react";
import { SendHorizontal } from "lucide-react";
import { useT, type DictKey } from "../lib/i18n";
import type { SubagentSendReceiptView } from "../lib/types";

// 任务616 / tl1927: shared message composer for one sub-agent, used by both
// the left-side task capsule (CapsulePanel) and the right-dock Tasks detail
// view (SubagentsDockPanel). Persist-first: the backend writes the mailbox
// file before attempting the live steer, so every receipt (steered / queued /
// parked) means the message is on disk; disabled means the messaging switch
// is off and nothing was written.
export function SubagentMailComposer({
  sessionPath,
  targetRef,
  onSendMessage,
  onSent,
}: {
  sessionPath?: string;
  targetRef: string;
  onSendMessage?: (sessionPath: string, ref: string, summary: string, text: string) => Promise<SubagentSendReceiptView>;
  onSent?: (receipt: SubagentSendReceiptView) => void;
}) {
  const t = useT();
  const [summary, setSummary] = useState("");
  const [text, setText] = useState("");
  const [sending, setSending] = useState(false);
  const [receipt, setReceipt] = useState<SubagentSendReceiptView | null>(null);
  const [error, setError] = useState<string | null>(null);
  const canSend = Boolean(onSendMessage && sessionPath && targetRef && text.trim() && !sending);
  const send = async () => {
    if (!onSendMessage || !sessionPath || !targetRef || !text.trim() || sending) return;
    setSending(true);
    setError(null);
    try {
      const view = await onSendMessage(sessionPath, targetRef, summary.trim(), text.trim());
      setReceipt(view);
      if (view.disposition !== "disabled") setText("");
      setSummary("");
      onSent?.(view);
    } catch (e) {
      setReceipt(null);
      setError(String((e as Error)?.message ?? e));
    } finally {
      setSending(false);
    }
  };
  const receiptKey: DictKey | null = receipt
    ? receipt.disposition === "steered" ? "composer.capsuleMailSteered"
    : receipt.disposition === "resumed_background" ? "composer.capsuleMailResumed"
    : receipt.disposition === "queued" ? "composer.capsuleMailQueued"
    : receipt.disposition === "parked" ? "composer.capsuleMailParked"
    : "composer.capsuleMailDisabled"
    : null;
  return (
    <div className="capsule-panel__mail" data-capsule-mail-target={targetRef}>
      <div className="capsule-panel__mail-row">
        <input
          type="text"
          className="capsule-panel__mail-summary"
          value={summary}
          placeholder={t("composer.capsuleMailSummary")}
          aria-label={t("composer.capsuleMailSummary")}
          disabled={sending}
          onChange={(e) => setSummary(e.target.value)}
        />
      </div>
      <div className="capsule-panel__mail-row">
        <textarea
          className="capsule-panel__mail-text"
          value={text}
          rows={2}
          placeholder={t("composer.capsuleMailPlaceholder")}
          aria-label={t("composer.capsuleMailSend")}
          disabled={sending}
          onChange={(e) => setText(e.target.value)}
        />
        <button
          type="button"
          className="capsule-panel__mail-send"
          disabled={!canSend}
          aria-label={t("composer.capsuleMailSend")}
          title={t("composer.capsuleMailSend")}
          onClick={() => void send()}
        >
          <SendHorizontal size={13} aria-hidden="true" />
          <span>{sending ? t("composer.capsuleMailSending") : t("composer.capsuleMailSend")}</span>
        </button>
      </div>
      {receiptKey && (
        <div className="capsule-panel__mail-receipt" role="status" data-capsule-mail-disposition={receipt?.disposition}>
          {t(receiptKey)}
        </div>
      )}
      {error && (
        <div className="capsule-panel__mail-receipt capsule-panel__mail-receipt--error" role="alert">
          {t("composer.capsuleMailError")} {error}
        </div>
      )}
    </div>
  );
}
