import type { PreRepairBackupView, PreRepairMergeCheckView } from "./bridge";
import type { Translator } from "./i18n";

export type PreRepairScanStatus = "mergeable" | "covered" | "blocked";

export type PreRepairScanSummary = {
  scanned: number;
  mergeable: number;
  blocked: number;
  covered: number;
  mergeableViews: PreRepairBackupView[];
};

type PreRepairReasonKey = Parameters<Translator>[0];

const REASON_CODE_TO_KEY: Record<string, PreRepairReasonKey> = {
  orphan: "settings.recoveryCopiesPreRepairReasonOrphan",
  "owner-archived": "settings.recoveryCopiesPreRepairReasonOwnerArchived",
  "transcript-missing": "settings.recoveryCopiesPreRepairReasonTranscriptMissing",
  "invalid-path": "settings.recoveryCopiesPreRepairReasonInvalidPath",
  "not-pre-repair": "settings.recoveryCopiesPreRepairReasonInvalidPath",
  "outside-session-dirs": "settings.recoveryCopiesPreRepairReasonInvalidPath",
  "owner-damaged": "settings.recoveryCopiesPreRepairReasonOwnerDamaged",
  "backup-damaged": "settings.recoveryCopiesPreRepairReasonBackupDamaged",
  "both-damaged": "settings.recoveryCopiesPreRepairReasonBothDamaged",
  "owner-unreadable": "settings.recoveryCopiesPreRepairReasonOwnerUnreadable",
  "backup-unreadable": "settings.recoveryCopiesPreRepairReasonBackupUnreadable",
  "both-unreadable": "settings.recoveryCopiesPreRepairReasonBothUnreadable",
  "owner-dirty": "settings.recoveryCopiesPreRepairReasonOwnerDirty",
  "backup-dirty": "settings.recoveryCopiesPreRepairReasonBackupDirty",
  "both-dirty": "settings.recoveryCopiesPreRepairReasonBothDirty",
  "owner-digest-failed": "settings.recoveryCopiesPreRepairReasonOwnerDigestFailed",
  "backup-digest-failed": "settings.recoveryCopiesPreRepairReasonBackupDigestFailed",
  "both-digest-failed": "settings.recoveryCopiesPreRepairReasonBothDigestFailed",
  "both-refused": "settings.recoveryCopiesPreRepairReasonBothRefused",
  unrelated: "settings.recoveryCopiesPreRepairReasonUnrelated",
};

/** normalizePreRepairScanStatus maps a backend verdict's status string into the
 *  closed three-state union. Unknown statuses fail closed to "blocked" so the
 *  one-click merge button can never pick an unverified item. */
export function normalizePreRepairScanStatus(status: string | undefined): PreRepairScanStatus {
  if (status === "mergeable") return "mergeable";
  if (status === "covered") return "covered";
  return "blocked";
}

/** formatPreRepairScanReason converts a backend reasonCode (from
 *  CheckPreRepairMergeability) into localized, human-readable text. Raw English
 *  internal error strings are never rendered in the UI. */
export function formatPreRepairScanReason(verdict: PreRepairMergeCheckView, t: Translator): string {
  const code = (verdict.reasonCode ?? "").trim().toLowerCase();
  const key = REASON_CODE_TO_KEY[code];
  if (key) return t(key);
  return t("settings.recoveryCopiesPreRepairReasonFallback");
}

/** formatPreRepairScanBadge returns the concise inline row badge text for a
 *  scanned pre-repair backup. */
export function formatPreRepairScanBadge(verdict: PreRepairMergeCheckView, t: Translator): string {
  const status = normalizePreRepairScanStatus(verdict.status);
  if (status === "mergeable") {
    return t("settings.recoveryCopiesPreRepairVerdictMergeable").replace("{n}", String(verdict.grafted ?? 0));
  }
  if (status === "covered") {
    return t("settings.recoveryCopiesPreRepairVerdictCovered");
  }
  return t("settings.recoveryCopiesPreRepairVerdictBlocked").replace(
    "{reason}",
    formatPreRepairScanReason(verdict, t),
  );
}

/** summarizePreRepairScan aggregates scanned verdicts over the currently loaded
 *  pre-repair list and returns the exact mergeable subset for one-click merge. */
export function summarizePreRepairScan(
  results: ReadonlyMap<string, PreRepairMergeCheckView>,
  preRepairs: readonly PreRepairBackupView[],
): PreRepairScanSummary {
  let scanned = 0;
  let mergeable = 0;
  let blocked = 0;
  let covered = 0;
  const mergeableViews: PreRepairBackupView[] = [];
  for (const view of preRepairs) {
    const verdict = results.get(view.dir);
    if (!verdict) continue;
    scanned += 1;
    const status = normalizePreRepairScanStatus(verdict.status);
    if (status === "mergeable") {
      mergeable += 1;
      mergeableViews.push(view);
    } else if (status === "covered") {
      covered += 1;
    } else {
      blocked += 1;
    }
  }
  return { scanned, mergeable, blocked, covered, mergeableViews };
}
