import { memo, useEffect, useDeferredValue, useState, type ReactNode } from "react";
import { useT } from "../lib/i18n";
import type { ProviderModelCapabilityView, ProviderModelOverrideView } from "../lib/types";
import { formatModelNameOnly } from "../lib/modelRefLabel";
import { formatTokens } from "../lib/format";
import { SlidersHorizontal } from "lucide-react";
import { providerModelVisionCapability } from "../lib/providerVisionCapability";
import { modelCapabilityForModel } from "../lib/providerImageInput";
import { audioInputModeForModel, audioInputModes, audioInputState } from "../lib/providerAudioInput";
import { videoInputModeForModel, videoInputModes, videoInputState } from "../lib/providerVideoInput";
import { ProviderModelBatchTools } from "./ProviderModelBatchTools";

// tl2494: extracted verbatim from SettingsPanel.tsx (repolint 800-line ratchet —
// the file was 41 lines over its grandfathered budget after the batch/pill
// work landed). Re-exported from SettingsPanel for the existing test imports.
export const ProviderEditorModelPicker = memo(function ProviderEditorModelPicker({
  providerName,
  actions,
  candidates,
  selectedModels,
  visionModels,
  visionModelsConfigured,
  highSpeedModels = [],
  modelCapabilities,
  modelOverrides = [],
  contextWindows,
  inheritedContextWindow,
  disabled,
  onToggleModel,
  onEditModel,
  onSelectAll,
  onClear,
  onInvert,
}: {
  providerName?: string;
  actions?: ReactNode;
  candidates: string[];
  selectedModels: string[];
  visionModels: string[];
  visionModelsConfigured: boolean;
  /** Task 468: draft high-speed marks — the row badge reflects the dialog
   * checkbox in real time, before the connection save lands. */
  highSpeedModels?: string[];
  modelCapabilities: ProviderModelCapabilityView[];
  /** tl1794: video/audio row badges resolve through the same helpers the
   * model dialog (and, mirrored, the backend resolver) uses — override mode
   * plus detected capability, never a parallel capability field. */
  modelOverrides?: ProviderModelOverrideView[];
  contextWindows: Record<string, string>;
  inheritedContextWindow?: number;
  disabled: boolean;
  onToggleModel: (model: string) => void;
  onEditModel?: (model: string) => void;
  /** tl2494: batch actions receive the actionable scope (matched + editable
   * after filtering) instead of a bare no-op — the picker owns the search
   * state, the caller owns the selection set. */
  onSelectAll: (scope: string[]) => void;
  onClear: (scope: string[]) => void;
  onInvert: (scope: string[]) => void;
}) {
  const t = useT();
  const [query, setQuery] = useState("");
  const [debouncedQuery, setDebouncedQuery] = useState("");
  useEffect(() => {
    const timer = setTimeout(() => setDebouncedQuery(query), 150);
    return () => clearTimeout(timer);
  }, [query]);
  const q = debouncedQuery.trim().toLowerCase();
  const visibleCandidates = q
    ? candidates.filter((model) => model.toLowerCase().includes(q))
    : candidates;
  const deferredCandidates = useDeferredValue(visibleCandidates);
  // tl2494: batch actions disable while the debounce or the deferred list is
  // still settling, so an in-flight query can never apply to the stale list.
  const batchPending = query !== debouncedQuery || deferredCandidates !== visibleCandidates;
  const selected = new Set(selectedModels);
  const highSpeedSet = new Set(highSpeedModels);
  // tl1794: same source of truth as the dialog checkboxes — the resolved
  // video/audio states come from the tl1767 / task-1008 helpers fed by the
  // user's overrides plus the detected capability view.
  const videoModes = videoInputModes(modelOverrides);
  const audioModes = audioInputModes(modelOverrides);
  return (
    <div className="provider-model-draft provider-model-draft--inline">
      <div className="provider-model-draft__head provider-model-toolbar">
        <strong>{t("settings.modelList")}</strong>
        <span>{t("settings.modelCandidatesSelected", { n: selectedModels.length })}</span>
        {/* tl2494: batch actions sit beside the selection count (direct access
            on narrow screens, out of the former "more" menu), scoped to the
            matched candidates while a search is active. */}
        <ProviderModelBatchTools
          selected={selectedModels}
          scope={visibleCandidates}
          filtered={q !== ""}
          disabled={disabled}
          pending={batchPending}
          onSelect={onSelectAll}
          onClear={onClear}
          onInvert={onInvert}
        />
        <div className="provider-model-draft__tools">
          {actions}
        </div>
      </div>

      {candidates.length > 8 && (
        <input
          className="mem-input provider-model-draft__search"
          placeholder={t("settings.modelCandidateSearch")}
          value={query}
          disabled={disabled}
          onChange={(e) => setQuery(e.target.value)}
        />
      )}
      <div className="provider-model-draft__list" role="list" aria-label={t("settings.modelList")}>
        {deferredCandidates.length > 0 ? deferredCandidates.map((model) => {
          const enabled = selected.has(model);
          const capability = providerModelVisionCapability(
            { visionModelsConfigured, modelCapabilities },
            model,
            visionModels,
          );
          // tl2526：声明 输出=图片 的生图模型——行内亮「生图」徽章，并压掉
          // 「图片能力未识别」（该标签描述的是图片输入能力，对生图模型误导）。
          const declaredImageOut = modelOverrides?.find(item => item.model === model)?.outputImage === true;
          // tl1794: resolved video/audio states — override mode first, then
          // the detected capability view (protocol blacklist respected), the
          // same precedence the attachment chain gates on.
          const meta = modelCapabilityForModel(modelCapabilities, model);
          const videoState = videoInputState(videoInputModeForModel(videoModes, model), meta);
          const audioState = audioInputState(audioInputModeForModel(audioModes, model), meta);
          const modelDisplay = formatModelNameOnly(providerName ? `${providerName}/${model}` : model);
          const resolvedContextWindow = Number(contextWindows[model]) || inheritedContextWindow;
          return (
            <div className="provider-model-draft__option" key={model} role="listitem">
              {/* tl2494: row enablement rides the shared pill switch face —
                  native input, role=switch, stable accessible name from the
                  model ID; clicking the name toggles exactly once. */}
              <label className="provider-model-draft__model" title={modelDisplay !== model ? model : undefined}>
                <input
                  className="provider-capability-row__switch"
                  type="checkbox"
                  role="switch"
                  aria-label={t("settings.modelEnabledToggle", { model })}
                  checked={enabled}
                  disabled={disabled}
                  onChange={() => onToggleModel(model)}
                />
                <span>{modelDisplay}</span>
              </label>
              <div className="provider-model-draft__capabilities" aria-label={t("settings.modelCapabilitiesAria", { model })}>
                {declaredImageOut && <span data-testid="imagegen-row-badge">{t("settings.imageGenModel")}</span>}
                {capability === "supported" && <span>{t("settings.visionModel")}</span>}
                {capability === "unknown" && !declaredImageOut && <span>{t("settings.imageInputUnknown")}</span>}
                {videoState === "supported" && <span>{t("settings.videoModel")}</span>}
                {audioState === "supported" && <span>{t("settings.audioModel")}</span>}
                {highSpeedSet.has(model) && (
                  <span className="provider-model-draft__highspeed-badge" data-testid="high-speed-row-badge" aria-label={t("settings.highSpeedModel")}>
                    ⚡ {t("settings.highSpeedModel")}
                  </span>
                )}
              </div>
              <span className="provider-context-badge">{resolvedContextWindow ? formatTokens(resolvedContextWindow) : t("settings.models.inherit")}</span>
              <button type="button" className="btn provider-icon-action" title={t("settings.models.options")} aria-label={`${t("settings.models.options")}: ${model}`} aria-haspopup="dialog" disabled={disabled || !onEditModel} onClick={()=>onEditModel?.(model)}><SlidersHorizontal size={17}/></button>
            </div>
          );
        }) : (
          <div className="provider-model-draft__empty">{t("settings.noMatchingCandidateModels")}</div>
        )}
      </div>
    </div>
  );
});
