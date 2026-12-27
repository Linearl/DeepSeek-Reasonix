import { useEffect, useState } from "react";
import { CircleAlert, RefreshCw } from "lucide-react";
import { useI18n, type DictKey } from "../lib/i18n";
import {
  planPercentLabel,
  planFiveHourExhausted,
  planUsageNoteText,
  planUsageReadout,
  planUsageTone,
  planWindowLabelKey,
} from "../lib/planUsage";
import { resetCountdown } from "../lib/opencodeGoUsage";
import { ensurePlanUsagePolling, usePlanUsageStore } from "../store/planUsage";

// Task 287 — the plan-usage block of the right-dock overview (显示位 a).
// Task 666 — display condition: the card renders only while the tab's CURRENT
// model resolves to a plan-capable provider (the Go side answers unsupported
// for anything else); the quota shown is that provider's own key.
//
// Data lives in the global plan-usage store (polled every 60s against the
// visible tab); this card is a pure view over it, reporting its tab so a
// switch re-queries immediately. An unsupported answer renders nothing at
// all — hidden, never an error (task 287 fallback rule). The refresh button
// is the manual refresh path alongside the polling.
//
// Task 872: a hot model switch flips the store to `switching` — the card
// renders a skeleton for that handover window instead of the outgoing
// provider's quota, so it can never coexist with the incoming provider's
// card.

export function PlanUsageCard({ tabId }: { tabId?: string }) {
  const { t } = useI18n();
  const view = usePlanUsageStore((s) => s.view);
  const matchesTab = usePlanUsageStore((s) => s.tabId === tabId);
  const loading = usePlanUsageStore((s) => s.loading);
  const switching = usePlanUsageStore((s) => s.switching);
  // fix-provider-poll-bound 刀①：暂停态与失败计数——轮询连续失败达上限后
  // store.paused=true（tick 零调用），本卡渲染三语暂停标记；换 tab /
  // 切模型 / 目录变更事件 / 手动刷新成功即恢复。
  const paused = usePlanUsageStore((s) => s.paused);
  const failStreak = usePlanUsageStore((s) => s.failStreak);
  const refresh = usePlanUsageStore((s) => s.refresh);
  const reportTab = usePlanUsageStore((s) => s.reportTab);

  // Start the shared poll from the first mounted surface (idempotent) and
  // target it at this tab — the store re-queries when the tab changes.
  useEffect(() => {
    ensurePlanUsagePolling();
  }, []);
  useEffect(() => {
    reportTab(tabId);
  }, [reportTab, tabId]);

  // The countdown lines re-render every 30s off the same fetched resetsAt
  // values (same cadence as the OpenCode Go card).
  const [tick, setTick] = useState(0);
  const hasResets = view?.windows.some((w) => w.resetsAt) ?? false;
  useEffect(() => {
    if (!hasResets) return;
    const timer = window.setInterval(() => setTick((value) => value + 1), 30_000);
    return () => window.clearInterval(timer);
  }, [hasResets]);

  // Task 872: during a model-switch handover the outgoing provider's snapshot
  // is already gone and the incoming answer is in flight — a skeleton holds
  // the slot so the card never shows stale quota next to the other provider's
  // card (the "double quota" misreading in the user report).
  if (!matchesTab || switching) {
    return (
      <section className="context-panel__section plan-usage" data-testid="plan-usage-card-skeleton" aria-busy="true">
        <header className="context-panel__section-head">
          <h3>{t("planUsage.title")}</h3>
        </header>
        <div className="plan-usage__skeleton" aria-hidden="true">
          <span className="plan-usage__skeleton-bar" />
          <span className="plan-usage__skeleton-bar plan-usage__skeleton-bar--short" />
        </div>
      </section>
    );
  }

  // fix-provider-poll-bound 刀①：查询暂停时标记必须可见——即使尚无任何
  // 受支持快照（首轮即连续失败，view 为空）也不静默消失，改渲染只含标题 +
  // 暂停行 + 手动刷新入口的暂停壳（独立 testid，不冒充配额卡）。
  if (!view || !view.supported) {
    if (!paused && !failStreak) return null;
    return (
      <section className="context-panel__section plan-usage" data-testid={paused ? "plan-usage-card-paused" : "plan-usage-card-unavailable"}>
        <header className="context-panel__section-head">
          <h3>{t("planUsage.title")}</h3>
          <button
            type="button"
            className="plan-usage__refresh"
            disabled={loading}
            aria-label={t("planUsage.refresh")}
            title={t("planUsage.refresh")}
            onClick={() => void refresh()}
          >
            <RefreshCw size={13} />
          </button>
        </header>
        {paused ? (
          <p className="plan-usage__note plan-usage__note--paused" data-testid="plan-usage-paused">
            {t("planUsage.paused", { count: failStreak })}
          </p>
        ) : <p className="plan-usage__note">{t("planUsage.note.failed")}</p>}
      </section>
    );
  }

  const { windows } = planUsageReadout(view, paused || failStreak > 0);
  const noteText = planUsageNoteText(view.note || (failStreak ? "network" : ""), t, view.provider);
  const exhausted = windows.length > 0 && planFiveHourExhausted(view);
  const providerLabel = [view.provider, view.region?.toUpperCase()].filter(Boolean).join(" · ");

  return (
    <section className="context-panel__section plan-usage" data-testid="plan-usage-card">
      <header className="context-panel__section-head">
        <h3>{t("planUsage.title")}</h3>
        {providerLabel && <span className="plan-usage__provider">{providerLabel}</span>}
        <button
          type="button"
          className="plan-usage__refresh"
          disabled={loading}
          aria-label={t("planUsage.refresh")}
          title={t("planUsage.refresh")}
          onClick={() => void refresh()}
        >
          <RefreshCw size={13} data-tick={tick} />
        </button>
      </header>
      {paused && (
        <p className="plan-usage__note plan-usage__note--paused" data-testid="plan-usage-paused">
          {t("planUsage.paused", { count: failStreak })}
        </p>
      )}
      {noteText && windows.length === 0 ? (
        <p className="plan-usage__note">{noteText}</p>
      ) : windows.length > 0 ? (
        <div className="plan-usage__rows">
          {windows.map((w) => {
            const tone = planUsageTone(w.percent);
            const labelKey = planWindowLabelKey(w.window) as DictKey;
            const barPct = Math.min(100, w.percent);
            return (
              <div key={w.window} className="plan-usage__row" data-window={w.window}>
                <div className="plan-usage__row-head">
                  <span className="plan-usage__window">{t(labelKey)}</span>
                  <strong className={tone ? `plan-usage__alert plan-usage__percent--${tone}` : undefined}>
                    {tone && <CircleAlert size={12} aria-hidden="true" />}
                    {planPercentLabel(w.percent)}
                  </strong>
                </div>
                <div className="plan-usage__track" aria-hidden="true">
                  <span className={`plan-usage__fill${tone ? ` plan-usage__fill--${tone}` : ""}`} style={{ width: `${barPct}%` }} />
                </div>
                <span className="plan-usage__reset">
                  {/* tick participates so the interval re-render refreshes this line */}
                  {w.resetsAt ? `${t("planUsage.resetsIn")} ${resetCountdown(w.resetsAt, Date.now(), t) || "—"}` : ""}
                </span>
              </div>
            );
          })}
          {exhausted && <p className="plan-usage__exhausted">{t("planUsage.exhausted")}</p>}
        </div>
      ) : (
        <p className="plan-usage__note">{t("planUsage.note.empty")}</p>
      )}
    </section>
  );
}
