import type { Translator } from "../lib/i18n";
import type { WireApproval } from "../lib/types";
import { DecisionConfirmBar } from "./PromptShelf";

export type DecisionAction = {
  key: string;
  label: string;
  desc: string;
  tone?: "default" | "danger";
  primary?: boolean;
  // tl2440: for select-then-confirm approvals the confirm button repeats the
  // selected choice's validity ("Confirm: this call only" / "… until this
  // session ends" / "… and save to project" / "Confirm deny"), so the user
  // can tell duration and consequence from the button itself. Surfaces that
  // don't set it keep the generic confirm label.
  confirmLabel?: string;
  // Plan revision and plan guidance open inline editors instead of submitting.
  // Other recovery actions use direct-click submit (no select-then-confirm).
  kind: "submit" | "toggle-revision" | "toggle-guidance" | "direct";
  run?: () => void;
};

export function writeAccessDecisionActions(
  t: Translator,
  onAnswer: (allow: boolean, session: boolean, persist: boolean, feedback?: string) => void,
): DecisionAction[] {
  return [
    {
      key: "1",
      label: t("approval.writeAccessOnce"),
      desc: t("approval.writeAccessOnceDesc"),
      confirmLabel: t("approval.writeAccessConfirmOnce"),
      kind: "submit",
      run: () => onAnswer(true, false, false),
    },
    {
      key: "2",
      label: t("approval.writeAccessSession"),
      desc: t("approval.writeAccessSessionDesc"),
      confirmLabel: t("approval.writeAccessConfirmSession"),
      kind: "submit",
      run: () => onAnswer(true, true, false),
    },
    {
      key: "3",
      label: t("approval.writeAccessProject"),
      desc: t("approval.writeAccessProjectDesc"),
      confirmLabel: t("approval.writeAccessConfirmProject"),
      kind: "submit",
      run: () => onAnswer(true, true, true),
    },
    {
      key: "4",
      label: t("approval.deny"),
      desc: t("approval.denyDesc"),
      confirmLabel: t("approval.writeAccessConfirmDeny"),
      tone: "danger",
      kind: "submit",
      run: () => onAnswer(false, false, false),
    },
  ];
}

export function WriteAccessApprovalDetails({
  approval,
  subject,
  reason,
  reasonOpen,
  t,
}: {
  approval: WireApproval;
  subject: string;
  reason: string;
  reasonOpen: boolean;
  t: Translator;
}) {
  const writeAccess = approval.write_access;
  const directories = writeAccess?.display_directories?.length
    ? writeAccess.display_directories
    : writeAccess?.directories ?? [];
  return (
    <div className="approval-details">
      {subject && <pre className="approval-subject">{subject}</pre>}
      {directories.length > 0 && (
        <div className="approval-reason">
          <strong>{t("approval.writeAccessDirsLabel")}: </strong>
          {/* One directory per line, wrapping anywhere, so long paths stay
              fully readable instead of being clipped or ellipsised (tl2440). */}
          <ul className="approval-dir-list">
            {directories.map((d) => (
              <li key={d}>
                <code>{d}</code>
              </li>
            ))}
          </ul>
        </div>
      )}
      {writeAccess?.justification && (
        <div className="approval-reason">
          <strong>{t("approval.writeAccessJustificationLabel")}: </strong>
          {writeAccess.justification}
        </div>
      )}
      {/* tl2440: the whole-home warning deliberately does NOT render here —
          it must sit right next to the confirm button even on narrow windows.
          See WriteAccessHomeWarning + the footer wiring in ApprovalModal. */}
      {writeAccess?.ordinary_permission_needed && (
        <div className="approval-reason">{t("approval.writeAccessMergedHint")}</div>
      )}
      {reasonOpen && reason && <div className="approval-reason">{reason}</div>}
    </div>
  );
}

// Whole-home write risk: rendered adjacent to the confirm bar (never inside
// the collapsible details) so the warning is impossible to confirm past
// without seeing it, at any window width.
export function WriteAccessHomeWarning({ t }: { t: Translator }) {
  return (
    <div className="approval-home-warning" role="alert">
      {t("approval.writeAccessHomeWarning")}
    </div>
  );
}

// tl2440 footer for write-access approvals: without the whole-home flag this
// renders the bare confirm bar byte-identically; with it, the warning shares
// the confirm bar's container so the two stay adjacent at any window width.
export function WriteAccessConfirmFooter({
  approval,
  t,
  hint,
  confirmLabel,
  onConfirm,
  disabled,
  danger,
}: {
  approval: WireApproval;
  t: Translator;
  hint: string;
  confirmLabel: string;
  onConfirm: () => void;
  disabled: boolean;
  danger: boolean;
}) {
  const bar = (
    <DecisionConfirmBar hint={hint} confirmLabel={confirmLabel} onConfirm={onConfirm} disabled={disabled} danger={danger} />
  );
  if (!approval.write_access?.broad_home_access) return bar;
  return (
    <div className="write-access-confirm-footer">
      <WriteAccessHomeWarning t={t} />
      {bar}
    </div>
  );
}
