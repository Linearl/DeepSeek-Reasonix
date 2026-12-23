import { ChevronRight, ClipboardList } from "lucide-react";
import { useT } from "../lib/i18n";
import type { CompletionReportFields } from "../lib/completionReport";
import { Markdown } from "./Markdown";

const FIELD_ORDER: Array<{ key: keyof CompletionReportFields; labelKey: "completionReport.deliverables" | "completionReport.changes" | "completionReport.verification" | "completionReport.remaining" }> = [
  { key: "deliverables", labelKey: "completionReport.deliverables" },
  { key: "changes", labelKey: "completionReport.changes" },
  { key: "verification", labelKey: "completionReport.verification" },
  { key: "remaining", labelKey: "completionReport.remaining" },
];

/**
 * Task 112: structured hand-off card rendered at the end of a finished turn.
 * tl2436: the card defaults to a one-line collapsible header so the answer
 * tail doesn't stack a second full card next to the turn-result notice line —
 * the four fields stay reachable via the native details/summary toggle
 * (keyboard operable, fold state per mount like the notice cards).
 */
export function CompletionReportCard({ fields, id }: { fields: CompletionReportFields; id?: string }) {
  const t = useT();
  return (
    <details className="completion-report" data-entrance={id} aria-label={t("completionReport.title")}>
      <summary className="completion-report__summary">
        <ClipboardList size={14} aria-hidden="true" />
        <span>{t("completionReport.title")}</span>
        <ChevronRight size={14} className="completion-report__chevron" aria-hidden="true" />
      </summary>
      <div className="completion-report__body" role="note">
        <dl className="completion-report__fields">
          {FIELD_ORDER.map(({ key, labelKey }) => {
            const value = fields[key];
            return (
              <div key={key} className={`completion-report__row${value ? "" : " completion-report__row--empty"}`}>
                <dt>{t(labelKey)}</dt>
                <dd>
                  {value
                    ? <Markdown text={value} cacheKey={id ? `${id}-${key}` : undefined} />
                    : t("completionReport.none")}
                </dd>
              </div>
            );
          })}
        </dl>
      </div>
    </details>
  );
}
