import { Fragment, useEffect, useId, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { ChevronDown, ChevronRight, Folder, RefreshCw } from "lucide-react";
import { app } from "../lib/bridge";
import { useT, type Translator } from "../lib/i18n";
import {
  coveredDays, defaultUsageFilters, localStamp, projectUsage, unusedDays, usageBuckets, usageColumns,
  usageResults, usageStates, usageWindows, type SkillUsageItem, type SkillUsageReport, type UsageFilters, type UsageRow,
} from "../lib/skillUsage";
import { ModalCloseButton } from "./ModalCloseButton";
import { SettingsOptions } from "./SettingsOptions";
import { SettingsSelect } from "./SettingsSelect";
import "./SkillUsageDialog.css";

function sourceLabel(item: SkillUsageItem, t: Translator) {
  if (item.plugin) return t("skillUsage.plugin", { name: item.plugin });
  switch (item.scope) {
    case "project": return t("caps.skillScopeProject");
    case "global": return t("caps.skillScopeGlobal");
    case "builtin": return t("caps.skillScopeBuiltin");
    case "custom": return t("caps.skillScopeCustom");
    default: return item.scope;
  }
}

export default function SkillUsageDialog({ onClose }: { onClose: () => void }) {
  const t = useT();
  const title = useId();
  const dialog = useRef<HTMLDivElement>(null);
  const close = useRef<HTMLButtonElement>(null);
  const [report, setReport] = useState<SkillUsageReport | null>(null);
  const [revision, setRevision] = useState(0);
  const [failed, setFailed] = useState(false);
  const [loading, setLoading] = useState(true);
  const [filters, setFilters] = useState(defaultUsageFilters);
  const refresh = () => {
    setReport(null);
    setLoading(true);
    setFailed(false);
    setRevision(n => n + 1);
  };

  useEffect(() => {
    const previous = document.activeElement;
    close.current?.focus();
    const onKey = (event: KeyboardEvent) => {
      const node = dialog.current;
      if (!node || event.isComposing || node.querySelector('[aria-haspopup="listbox"][aria-expanded="true"]')) return;
      if (event.key === "Escape") {
        event.stopPropagation();
        event.preventDefault();
        onClose();
      } else if (event.key === "Tab") {
        const focusable = node.querySelectorAll<HTMLElement>("button:enabled, input:enabled, summary");
        const first = focusable[0], last = focusable[focusable.length - 1];
        if (event.shiftKey ? document.activeElement === first : document.activeElement === last) {
          event.preventDefault();
          (event.shiftKey ? last : first)?.focus();
        }
      }
    };
    document.addEventListener("keydown", onKey, true);
    return () => {
      document.removeEventListener("keydown", onKey, true);
      if (previous instanceof HTMLElement && previous.isConnected) previous.focus();
    };
  }, [onClose]);

  useEffect(() => {
    let current = true;
    void (async () => {
      try {
        const next = await app.SkillUsage();
        if (!next?.started || !Array.isArray(next.items)) throw new Error("Missing skill usage history");
        if (current) setReport(next);
      } catch {
        if (current) {
          setFailed(true);
          setReport(null);
        }
      } finally {
        if (current) setLoading(false);
      }
    })();
    return () => { current = false; };
  }, [revision]);

  return createPortal(
    <div className="modal-backdrop skill-usage-backdrop" onClick={onClose}>
      <div className="modal skill-usage" ref={dialog} role="dialog" aria-modal="true" aria-labelledby={title} onClick={e => e.stopPropagation()}>
        <header className="skill-usage__header">
          <h2 id={title}>{t("skillUsage.title")}</h2>
          <strong>{t("skillUsage.threshold", { days: unusedDays })}</strong>
          <button type="button" className="btn btn--sm" disabled={loading} onClick={refresh}>
            <RefreshCw size={14} aria-hidden="true" /> {t(failed ? "common.retry" : "skillUsage.refresh")}
          </button>
          <ModalCloseButton ref={close} label={t("common.close")} onClick={onClose} />
        </header>
        <div className="skill-usage__body" aria-busy={loading}>
          <p>{t("skillUsage.local")}</p>
          {loading && <p role="status">{t("common.loading")}</p>}
          {failed && <p role="alert">{t("skillUsage.error")}</p>}
          {report && <UsageOverview report={report} filters={filters} setFilters={setFilters} />}
        </div>
      </div>
    </div>, document.body,
  );
}

function UsageOverview({ report, filters, setFilters }: {
  report: SkillUsageReport; filters: UsageFilters; setFilters: (next: UsageFilters) => void;
}) {
  const t = useT();
  const view = useMemo(() => projectUsage(report, filters, item => sourceLabel(item, t)), [report, filters, t]);
  const update = (changes: Partial<UsageFilters>) => setFilters({ ...filters, ...changes });
  const start = view.from ? localStamp(view.from) : localStamp(report.started);
  const range = (days: number) => days ? t("skillUsage.rangeDays", { days }) : t("skillUsage.all");
  const top = view.ranking.slice(0, 5);
  const others = view.total - top.reduce((sum, row) => sum + row.count, 0);
  return <>
    <div className="skill-usage__meta">
      <span>{t("skillUsage.started", { date: localStamp(report.started) })}</span>
      <strong>{t("skillUsage.coverage", { days: coveredDays(report.since, report.last) })}</strong>
      <details>
        <summary>{t("skillUsage.explain")}</summary>
        <p>{t("skillUsage.period", { version: report.version || "—", start: localStamp(report.since), end: localStamp(report.last), count: report.unattributed })}</p>
        <p>{t("skillUsage.paths")}</p>
        <p>{t("skillUsage.limits")}</p>
        <p>{t("skillUsage.continuity")}</p>
      </details>
    </div>
    {report.gap > 0 && <p className="skill-usage__warning">{t("skillUsage.gap", { date: localStamp(report.gap) })}</p>}
    {!report.items.some(item => item.calls.length) && <p role="status">{t("skillUsage.empty")}</p>}
    {view.archived > 0 && view.archived === report.items.length && filters.state !== "archived" && (
      <button type="button" className="btn btn--sm" onClick={() => setFilters({ ...defaultUsageFilters, range: filters.range, state: "archived" })}>
        {t("skillUsage.archivedCount", { count: view.archived })}
      </button>
    )}
    <div className="skill-usage__range">
      <SettingsOptions aria-label={t("skillUsage.range")}>
        {usageWindows.map(days => <button key={days} aria-pressed={filters.range === days} onClick={() => update({ range: days })}>{range(days)}</button>)}
      </SettingsOptions>
      <input type="search" className="mem-input" aria-label={t("skillUsage.search")} placeholder={t("skillUsage.search")}
        value={filters.search} onChange={e => update({ search: e.target.value })} />
    </div>
    <div className="skill-usage__filters">
      <SettingsSelect aria-label={t("skillUsage.source")} value={filters.source} onValueChange={source => update({ source })}>
        <option value="">{t("skillUsage.allSources")}</option>
        {view.sources.map(source => <option key={source} value={source}>{source}</option>)}
      </SettingsSelect>
      <SettingsSelect aria-label={t("skillUsage.state")} value={filters.state} onValueChange={state => update({ state: state as UsageFilters["state"] })}>
        <option value="">{t("skillUsage.allStates")}</option>
        {usageStates.map(state => <option key={state} value={state}>{state === "archived" ? t("skillUsage.archivedCount", { count: view.archived }) : t(`skillUsage.${state}`)}</option>)}
      </SettingsSelect>
      <SettingsSelect aria-label={t("skillUsage.trigger")} value={filters.trigger} onValueChange={trigger => update({ trigger: trigger as UsageFilters["trigger"] })}>
        <option value="">{t("skillUsage.allTriggers")}</option>
        <option value="explicit">{t("skillUsage.explicit")}</option>
        <option value="auto">{t("skillUsage.auto")}</option>
      </SettingsSelect>
      <SettingsSelect aria-label={t("skillUsage.result")} value={filters.result} onValueChange={result => update({ result: result as UsageFilters["result"] })}>
        <option value="">{t("skillUsage.allResults")}</option>
        {usageResults.map(result => <option key={result} value={result}>{t(`skillUsage.${result}`)}</option>)}
      </SettingsSelect>
      <button type="button" className="btn btn--sm" onClick={() => setFilters({ ...defaultUsageFilters, range: filters.range })}>{t("skillUsage.clear")}</button>
    </div>
    <p className="skill-usage__hint">{t("skillUsage.bounds", { start, end: localStamp(view.until) })}</p>
    <div className="skill-usage__charts">
      <section aria-label={t("skillUsage.ranking")}>
        <h3>{t("skillUsage.ranking")}<span>{t("skillUsage.total", { count: view.total })}</span></h3>
        {!top.length && <p>{t("skillUsage.noCalls")}</p>}
        {top.map(row => (
          <div className="skill-usage__bar" key={row.key} title={row.item.path}>
            <span>{row.name} · {row.source}</span>
            <div aria-hidden="true"><i style={{ width: `${100 * row.count / top[0].count}%` }} /></div>
            <strong>{row.count}</strong>
            <Breakdown row={row} />
          </div>
        ))}
        {others > 0 && <div className="skill-usage__pair"><span>{t("skillUsage.others", { count: view.ranking.length - top.length })}</span><strong>{others}</strong></div>}
      </section>
      <section aria-label={t("skillUsage.distribution")}>
        <h3>{t("skillUsage.distribution")}<span>{t("skillUsage.skills", { count: view.rows.length })}</span></h3>
        {usageBuckets.map(bucket => (bucket === "archived") === (filters.state === "archived") && (
          <div className="skill-usage__pair" key={bucket}>
            <span>{t(`skillUsage.${bucket}`)}</span><strong>{view.buckets[bucket]}</strong>
          </div>
        ))}
      </section>
    </div>
    <h3>{t("skillUsage.details")}</h3>
    <div className="skill-usage__table">
      <table aria-label={t("skillUsage.details")}>
        <thead><tr>{usageColumns.map(sort => (
          <th key={sort} aria-sort={filters.sort === sort ? filters.descending ? "descending" : "ascending" : "none"}>
            <button type="button" onClick={() => update({ sort, descending: filters.sort === sort ? !filters.descending : sort !== "name" && sort !== "source" })}>
              {t(`skillUsage.${sort}`)}{filters.sort === sort && <span aria-hidden="true">{filters.descending ? " ↓" : " ↑"}</span>}
            </button>
          </th>
        ))}<th>{t("skillUsage.state")}</th></tr></thead>
        <tbody>{view.rows.map(row => <Detail key={row.key} row={row} last={report.last} />)}</tbody>
      </table>
      {!view.rows.length && <p>{t("caps.noSkillMatches")}</p>}
    </div>
  </>;
}

function Breakdown({ row }: { row: UsageRow }) {
  const t = useT();
  const labels = ["explicit", "auto", ...usageResults] as const;
  return <span className="skill-usage__breakdown">{labels
    .filter(key => !["cancelled", "unfinished"].includes(key) || row.counts[key])
    .map(key => `${t(`skillUsage.${key}`)} ${row.counts[key]}`).join(" · ")}</span>;
}

function Detail({ row, last }: { row: UsageRow; last: number }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const [failed, setFailed] = useState(false);
  const [locating, setLocating] = useState(false);
  const request = useRef(0);
  useEffect(() => () => { request.current++; }, []);
  const { item } = row;
  const reveal = async () => {
    const id = ++request.current;
    setLocating(true);
    setFailed(false);
    try {
      // SkillUsage stats the literal absolute file. Chat-link resolution
      // expands %NAME% even inside filenames and can select another file.
      const fresh = await app.SkillUsage();
      if (request.current !== id) return;
      const matches = fresh.items.some(candidate =>
        candidate.visible && candidate.available && candidate.path === item.path &&
        candidate.name === item.name && candidate.scope === item.scope && candidate.plugin === item.plugin);
      if (!matches || !item.path || item.path.trim() !== item.path) throw new Error("Original changed");
      await app.RevealPath(item.path);
    } catch {
      if (request.current === id) setFailed(true);
    } finally {
      if (request.current === id) setLocating(false);
    }
  };
  const Icon = open ? ChevronDown : ChevronRight;
  const status = row.state === "disabled" && !row.latest ? "disabledNever" : row.state;
  return <Fragment>
    <tr>
      <td><button type="button" aria-expanded={open} onClick={() => {
        request.current++;
        setLocating(false);
        setOpen(!open);
      }} title={item.path}>
        <Icon size={14} aria-hidden="true" />{item.name}
      </button></td>
      <td>{row.source}</td>
      <td><strong>{row.count}</strong></td>
      <td>{localStamp(row.latest)}</td>
      <td>{row.days ?? "—"}</td>
      <td>{t(`skillUsage.${status}`)}{item.shadowed && <> · {t("skillUsage.shadowed")}</>}</td>
    </tr>
    {open && <tr><td colSpan={6}>
      <div className="skill-usage__detail">
        <Breakdown row={row} />
        <span>{t("skillUsage.coverage", { days: coveredDays(item.since, last) })}</span>
        <code>{item.path}</code>
        {item.visible && item.available ? (
          <button type="button" className="btn btn--sm" disabled={locating} onClick={() => void reveal()}><Folder size={14} aria-hidden="true" /> {t("skillUsage.locate")}</button>
        ) : <span>{t(item.scope === "builtin" ? "skillUsage.embedded" : "skillUsage.unavailable")}</span>}
        {failed && <span role="alert">{t("skillUsage.revealFailed")}</span>}
      </div>
    </td></tr>}
  </Fragment>;
}
