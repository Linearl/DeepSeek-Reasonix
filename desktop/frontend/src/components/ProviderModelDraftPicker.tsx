import { useDeferredValue, useEffect, useMemo, useState } from "react";
import { useT } from "../lib/i18n";
import type { ProviderModelCapabilityView } from "../lib/types";
import { providerModelVisionCapability } from "../lib/providerVisionCapability";
import { ProviderModelBatchTools } from "./ProviderModelBatchTools";

// tl2494: extracted verbatim from SettingsPanel.tsx (repolint 800-line ratchet)
// and extended: the post-refresh draft picker gains invert, scope-aware batch
// actions and the shared pill switch rows.
export type ProviderModelDraft = {
  baseURL?: string;
  providerIdentity?: string;
  stale?: boolean;
  providerName: string;
  candidates: string[];
  selected: string[];
  visionModels: string[];
  visionModelsConfigured: boolean;
  visionCapability?: "configurable" | "unsupported";
  modelCapabilities: ProviderModelCapabilityView[];
  highSpeedModels: string[];
};

export function ProviderModelDraftPicker({
  draft,
  editorDirty = false,
  busy,
  fetching,
  onToggle,
  onSelectAll,
  onClear,
  onInvert,
  onCancel,
  onSave,
  onRefresh,
}: {
  draft: ProviderModelDraft;
  editorDirty?: boolean;
  busy: boolean;
  fetching: boolean;
  onToggle: (model: string) => void;
  onSelectAll: (scope: string[]) => void;
  onClear: (scope: string[]) => void;
  onInvert: (scope: string[]) => void;
  onCancel: () => void;
  onSave: () => void;
  onRefresh?: () => void;
}) {
  const t = useT();
  const [query, setQuery] = useState("");
  const [debouncedQuery, setDebouncedQuery] = useState("");
  // Debounce search to avoid expensive filtering on every keystroke
  useEffect(() => {
    const timer = setTimeout(() => setDebouncedQuery(query), 150);
    return () => clearTimeout(timer);
  }, [query]);
  const selected = new Set(draft.selected);
  const q = debouncedQuery.trim().toLowerCase();
  const visibleCandidates = useMemo(
    () => (q ? draft.candidates.filter((model) => model.toLowerCase().includes(q)) : draft.candidates),
    [draft.candidates, q],
  );
  const deferredCandidates = useDeferredValue(visibleCandidates);
  // tl2494: batch actions disable while the debounce or the deferred list is
  // still settling, so an in-flight query can never apply to the stale list.
  const batchPending = query !== debouncedQuery || deferredCandidates !== visibleCandidates;
  const disabled = busy || fetching || Boolean(draft.stale);

  return (
    <div className="provider-model-draft">
      <div className="provider-model-draft__head">
        <div>
          <span>{t("settings.modelCandidatesSelected", { n: draft.selected.length })}</span>
        </div>
        {/* tl2494: select-all / clear / invert beside the count, scoped to the
            matched candidates while a search is active. */}
        <ProviderModelBatchTools
          selected={draft.selected}
          scope={visibleCandidates}
          filtered={q !== ""}
          disabled={disabled}
          pending={batchPending}
          onSelect={onSelectAll}
          onClear={onClear}
          onInvert={onInvert}
        />
      </div>
      <input
        className="mem-input provider-model-draft__search"
        placeholder={t("settings.modelCandidateSearch")}
        value={query}
        disabled={disabled}
        onChange={(e) => setQuery(e.target.value)}
      />
      <div className="provider-model-draft__list" role="list" aria-label={t("settings.modelList")}>
        {deferredCandidates.length > 0 ? deferredCandidates.map((model) => {
          const enabled = selected.has(model);
          const capability = providerModelVisionCapability(
            { visionModelsConfigured: draft.visionModelsConfigured, modelCapabilities: draft.modelCapabilities },
            model,
            draft.visionModels,
          );
          return (
            <div className="provider-model-draft__option" key={model} role="listitem">
              {/* tl2494: row enablement rides the shared pill switch face —
                  native input, role=switch, stable accessible name from the
                  model ID; clicking the name toggles exactly once. */}
              <label className="provider-model-draft__model">
                <input
                  className="provider-capability-row__switch"
                  type="checkbox"
                  role="switch"
                  aria-label={t("settings.modelEnabledToggle", { model })}
                  checked={enabled}
                  disabled={disabled}
                  onChange={() => onToggle(model)}
                />
                <span>{model}</span>
              </label>
              <div className="provider-model-draft__capabilities" aria-label={t("settings.modelCapabilitiesAria", { model })}>
                <span>{t("settings.textInput")}</span>
                <span>{capability === "supported"
                  ? t("settings.visionModel")
                  : capability === "unsupported"
                    ? t("settings.imageInputUnsupported")
                    : t("settings.imageInputUnknown")}</span>
              </div>
            </div>
          );
        }) : (
          <div className="provider-model-draft__empty">{t("settings.noMatchingCandidateModels")}</div>
        )}
      </div>
      {(draft.stale || editorDirty) && (
        <div className="provider-card-status provider-card-status--warn" role="alert">
          {t(draft.stale ? "settings.modelDraftStale" : "settings.modelDraftDirty")}
        </div>
      )}
      <div className="provider-model-draft__actions">
        <button type="button" className="btn btn--small" disabled={busy || fetching} onClick={onCancel}>
          {t("common.cancel")}
        </button>
        {draft.stale ? (
          <button type="button" className="btn btn--primary btn--small" disabled={busy || fetching || !onRefresh} onClick={onRefresh}>
            {t(fetching ? "settings.fetchingModels" : "settings.fetchModels")}
          </button>
        ) : (
          <button type="button" className="btn btn--primary btn--small" disabled={disabled || editorDirty || draft.selected.length === 0} onClick={onSave}>
            {t("settings.saveEnabledModels")}
          </button>
        )}
      </div>
    </div>
  );
}
