import { Component, Fragment, useCallback, useEffect, useState, type ReactNode } from "react";
import { Copy, Check, Folder } from "lucide-react";
import { app } from "../lib/bridge";
import { useT } from "../lib/i18n";
import { useRevealLocation } from "../lib/revealLocation";
import { formatBytesInUnit } from "../lib/format";
import { RecoveryCopiesSection } from "./RecoveryCopiesSection";

import type { StorageSettingsView } from "../lib/storageSettingsBridge";

/** SectionBoundary keeps one storage page section's crash local (任务 1039r).
 *
 * The settings surface boundary one level up is fail-closed by design: any
 * throw anywhere in the settings tree used to replace the whole page - path
 * fields, both panels and everything they had loaded - with a dead-end
 * 「设置加载失败。重试」 (the 1039 face, seen again in the 0715 retest). No
 * bridge rejection can land there (every expand path catches its own promises),
 * so the survivor of such a crash is only this local bound: the failing
 * section renders a reason banner with a retry that remounts just that
 * section, and the rest of the page - including the untouched section's state
 * - stays exactly as the user left it.
 */
export class SectionBoundary extends Component<
  { children: ReactNode },
  { failed: boolean; reason: string; attempt: number }
> {
  state = { failed: false, reason: "", attempt: 0 };

  static getDerivedStateFromError(error: unknown) {
    return { failed: true, reason: error instanceof Error ? error.message : String(error) };
  }

  render() {
    if (this.state.failed) {
      return (
        <SectionFailure
          reason={this.state.reason}
          onRetry={() =>
            this.setState((current) => ({ failed: false, reason: "", attempt: current.attempt + 1 }))
          }
        />
      );
    }
    // Keyed so a retry remounts the section from scratch: a crashed subtree may
    // have failed mid-load, and a clean mount is the honest retry.
    return <Fragment key={this.state.attempt}>{this.props.children}</Fragment>;
  }
}

function SectionFailure({ reason, onRetry }: { reason: string; onRetry: () => void }) {
  const t = useT();
  return (
    <div className="banner banner--error" role="alert" data-testid="settings-section-failure">
      <span>{t("settings.loadFailed")}</span>
      {/* 原因随横幅走（1039 首轮教训）：只有死话时用户与日志都定位不到断点。 */}
      <span className="rc-failed-reason">{reason}</span>
      <button className="btn btn--secondary btn--small" type="button" onClick={onRetry}>
        {t("common.retry")}
      </button>
    </div>
  );
}

export function StorageSettingsPage() {
  const t = useT();
  const [view, setView] = useState<StorageSettingsView | null>(null);
  const [loading, setLoading] = useState(true);
  const [failed, setFailed] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    setFailed(false);
    try {
      setView(await app.StorageSettings());
    } catch {
      setView(null);
      setFailed(true);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  if (loading) return <div className="empty">{t("settings.loading")}</div>;
  if (failed || !view) {
    return (
      <div className="banner banner--error settings-load-error" role="alert">
        <span>{t("settings.loadFailed")}</span>
        <button className="btn btn--secondary btn--small" type="button" onClick={() => void load()}>{t("common.retry")}</button>
      </div>
    );
  }

  return (
    <section className="settings-section">
      <div className="settings-section__head">
        <div>
          <div className="settings-section__title">{t("settings.storageTitle")}</div>
          <div className="settings-section__desc">{t("settings.storageHint")}</div>
        </div>
      </div>
      <div className="settings-section__body">
        <StoragePathField label={t("settings.defaultWorkspace")} hint={t("settings.defaultWorkspaceHint")} value={view.defaultWorkspace} />
        <StoragePathField label={t("settings.storageState")} value={view.statePath} />
        <StoragePathField label={t("settings.storageCache")} value={view.cachePath} />
        <StoragePathField label={t("settings.storageExtensions")} value={view.extensionsPath} />
        {view.historySearchMaxMb !== undefined && <HistorySearchBudgetField view={view} onSaved={setView} />}
      </div>
        {/* 任务 1039r：分区各自局部兜底——分区渲染抛错降级为该分区的
            原因横幅+重试，不再上抛给设置 surface 的整页 fail-closed 边界
            （「设置加载失败。重试」吞掉路径区与另一分区的实测形态）。
            任务 1063：两个版本分区（副本扫描 + v3 events heads）合并为一个，
            原 1011 需求 E 的「工作阶段版本与修复」分区随之并入此面板的展开
            行内，不再单独渲染。 */}
        <SectionBoundary>
          <RecoveryCopiesSection />
        </SectionBoundary>
</section>
  );
}

function HistorySearchBudgetField({ view, onSaved }: {
  view: StorageSettingsView;
  onSaved: (result: StorageSettingsView) => void;
}) {
  const t = useT();
  const [draft, setDraft] = useState(String(view.historySearchMaxMb));
  const [busy, setBusy] = useState(false);
  const [status, setStatus] = useState<"saved" | "failed" | null>(null);
  const valid = /^\d+$/.test(draft) && Number(draft) >= 1 && Number(draft) <= 1048576;

  const save = async (mb: number) => {
    if (busy) return;
    setBusy(true);
    setStatus(null);
    try {
      await app.SetHistorySearchMaxMB(mb);
      const result = await app.StorageSettings();
      const expected = mb === 0 ? 256 : mb;
      if (result.historySearchMaxMb !== expected) throw new Error("history index limit readback mismatch");
      onSaved(result);
      setDraft(String(expected));
      setStatus("saved");
    } catch {
      setStatus("failed");
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="settings-field">
      <div className="settings-field__copy">
        <div className="settings-field__label">{t("settings.historySearchBudget")}</div>
        <div className="settings-field__hint" id="history-search-budget-hint">
          <span className="settings-field__hint-line">{t("settings.historySearchBudgetHint")}</span>
          {typeof view.historySearchSizeBytes === "number" && (
            <span className="settings-field__hint-line">{t("settings.historySearchUsage", { size: formatBytesInUnit(view.historySearchSizeBytes, "MB") })}</span>
          )}
          {!!view.historySearchActiveMb && (
            <span className="settings-field__hint-line">{t("settings.historySearchActive", { size: view.historySearchActiveMb })}</span>
          )}
        </div>
        {!valid && <div id="history-search-budget-error" role="alert">{t("settings.historySearchRange")}</div>}
        {status === "saved" && <div role="status">{t("settings.historySearchSaved")}</div>}
        {status === "failed" && <div role="alert">{t("settings.historySearchSaveFailed")}</div>}
      </div>
      <div className="settings-field__control history-search-budget">
        <input className="mem-input" type="text" inputMode="numeric" value={draft} disabled={busy}
          aria-label={t("settings.historySearchBudget")} aria-invalid={!valid}
          aria-describedby={valid ? "history-search-budget-hint" : "history-search-budget-error"}
          onChange={(event) => { setDraft(event.target.value); setStatus(null); }} />
        <span>MB</span>
        <button className="btn btn--secondary btn--small" type="button" disabled={busy || !valid}
          onClick={() => void save(Number(draft))}>{t("common.save")}</button>
        <button className="btn btn--secondary btn--small" type="button" disabled={busy}
          onClick={() => void save(0)}>{t("settings.historySearchReset")}</button>
      </div>
    </div>
  );
}

function StoragePathField({ label, hint, value }: { label: ReactNode; hint?: ReactNode; value: string }) {
  const t = useT();
  const [copied, setCopied] = useState(false);
  const [copyError, setCopyError] = useState(false);
  // tl1663：只读路径行的「打开位置」。探针空串（文件/目录缺失）时按钮置灰
  // 并给出缺失提示——不给点了没反应的死按钮。
  const reveal = useRevealLocation(value);
  const revealMissing = value.trim() !== "" && reveal.target === "";
  return (
    <div className="settings-field">
      <div className="settings-field__copy">
        <div className="settings-field__label">{label}</div>
        {hint && <div className="settings-field__hint"><span className="settings-field__hint-line">{hint}</span></div>}
      </div>
      <div className="settings-field__control settings-path-value">
        <input className="mem-input" value={value} placeholder={t("common.none")} aria-label={String(label)} readOnly />
        <button
          className="btn settings-icon-button"
          type="button"
          disabled={!value.trim() || reveal.target === ""}
          title={revealMissing ? t("settings.revealLocationMissing") : t("settings.revealLocation")}
          aria-label={`${t("settings.revealLocation")}: ${String(label)}`}
          onClick={() => { void reveal.reveal().catch((error) => console.error("reveal location failed", error)); }}
        >
          <Folder size={16} />
        </button>
        <button className="btn settings-icon-button" disabled={!value} title={t(copied ? "richLink.copied" : "common.copy")} aria-label={`${t("common.copy")}: ${String(label)}`} onClick={async () => { try { await navigator.clipboard.writeText(value); setCopied(true); setCopyError(false); } catch { setCopyError(true); } }}>{copied ? <Check size={16} /> : <Copy size={16} />}</button>
        {copyError && <span role="alert">{t("settings.hooksJsonClipboardUnavailable")}</span>}
      </div>
    </div>
  );
}
