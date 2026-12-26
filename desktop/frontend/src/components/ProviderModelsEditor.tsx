import { useProviderT as useT } from "../lib/providerSettingsLocale";
import { Suspense, lazy, useEffect, useMemo, useRef, useState } from "react";
import type { ModelDetailsDraft } from "./ProviderModelDialog";
import { Plus, Plug, RefreshCw, Search, SlidersHorizontal, Sparkles, Trash2 } from "lucide-react";

import type { ProviderModelCapabilityView, ProviderModelOverrideView, ProviderView } from "../lib/types";
import { formatTokens } from "../lib/format";
import { formatModelNameOnly } from "../lib/modelRefLabel";
import { applyModelDraft } from "../lib/providerModelDraft";
import { invertModelSelection, subtractModelSelection, unionModelSelection } from "../lib/providerModelSelection";
import { ProviderModelBatchTools } from "./ProviderModelBatchTools";
import { providerVisionModelsForView } from "../lib/providerVisionCapability";
import { capabilitySuggestionForModel } from "../lib/modelCapabilitySuggestion";
import { ModelImageInputControl } from "./ModelImageInputControl";
import { imageInputModeForModel, imageInputModes, mergeImageInputModes, modelCapabilityForModel, matchingModelKey } from "../lib/providerImageInput";
import { ProviderDialog } from "./ProviderDialog";

// tl 1104: 上区（ProviderEditorModelPicker）与本组件是同一「模型设置」入口的两个挂载点，
// 编辑弹窗统一为功能更多的 ProviderModelDialog（含音频输入 / 高速模型）。lazy 与上区
// 同款——弹窗代码不进启动包。
const ProviderModelDialog = lazy(() => import("./ProviderModelDialog"));

// #33: what the probe measures on top of connectivity. Zero timing means the
// endpoint did not stream, so the row keeps showing plain success.
export type ModelProbeResult = {
  ok: boolean; ttftMs?: number; generationMs?: number; outputTokens?: number; tps?: number; preview?: string; error?: string;
};

export function ProviderModelsEditor({ provider, disabled, canFetch, onChange, onFetch, onTest, probeKey }: {
  provider: ProviderView; probeKey?: string; disabled: boolean; canFetch: boolean;
  onChange: (models: string[], overrides: ProviderModelOverrideView[], capabilities: ProviderModelCapabilityView[]) => void;
  onFetch: () => Promise<ProviderModelCapabilityView[]>;
  onTest: (model: string) => Promise<ModelProbeResult>;
}) {
  const t = useT();
  const [editor, setEditor] = useState<{ original?: string } | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [discovery, setDiscovery] = useState<ProviderModelCapabilityView[] | null>(null);
  const [selection, setSelection] = useState<string[]>([]);
  const [query, setQuery] = useState("");
  const [fetching, setFetching] = useState(false);
  const [tests, setTests] = useState<Record<string, { busy: boolean; error?: string; probe?: ModelProbeResult }>>({});
  // An endpoint/key/parameter edit invalidates every in-flight result for this draft.
  const identity = JSON.stringify([provider, probeKey]);
  const identityRef = useRef(identity); identityRef.current = identity;
  const epoch = useRef(0);
  useEffect(() => { epoch.current += 1; setFetching(false); setTests({}); setDiscovery(null); setError(null); }, [identity]);
  useEffect(() => () => { epoch.current += 1; }, []);
  const filteredDiscovery = discovery?.filter((item) => item.model.toLowerCase().includes(query.trim().toLowerCase())) ?? [];
  // tl2494: the discovery dialog only ever appends. Batch actions act on the
  // matched candidates that are not added yet; already-added rows stay locked
  // (their checkbox is disabled) and never join the pending addition set.
  const addedModels = new Set(provider.models);
  const editableDiscovery = filteredDiscovery.filter((item) => !addedModels.has(item.model)).map((item) => item.model);
  const overrides = provider.modelOverrides ?? [];
  const capabilities = provider.modelCapabilities ?? [];
  const vision = providerVisionModelsForView(provider);
  // Task 1053: the connection-level vocabulary a model inherits when it does
  // not declare its own supported_efforts — same precedence the backend
  // applies (model override > connection entry > protocol default).
  const connectionLevels = useMemo(
    () => (provider.supportedEfforts ?? []).filter((level) => level.trim() && level.trim().toLowerCase() !== "auto"),
    [provider.supportedEfforts],
  );
  const effortLevelsFor = (model: string): string[] => {
    const key = matchingModelKey(overrides.map((item) => item.model), model);
    const override = key ? overrides.find((item) => item.model === key) : undefined;
    return override?.supportedEfforts?.length ? override.supportedEfforts : connectionLevels;
  };
  const openEditor = (model?: string) => {
    setError(null);
    setEditor({ original: model });
  };
  const contextWindowOf = (model: string) => {
    const override = overrides.find((item) => item.model === matchingModelKey(overrides.map((item) => item.model), model));
    return override?.contextWindow ? String(override.contextWindow) : "";
  };
  const outputTokensOf = (model: string) => {
    const override = overrides.find((item) => item.model === matchingModelKey(overrides.map((item) => item.model), model));
    return override?.maxOutputTokens ?? 0;
  };
  const visionOf = (model: string): boolean | null => overrides.find((item) => item.model === matchingModelKey(overrides.map((item) => item.model), model))?.vision ?? null;
  const audioOf = (model: string): boolean | null => overrides.find((item) => item.model === matchingModelKey(overrides.map((item) => item.model), model))?.audio ?? null;
  const videoOf = (model: string): boolean | null => overrides.find((item) => item.model === matchingModelKey(overrides.map((item) => item.model), model))?.video ?? null;
  const supportedEffortsOf = (model: string): string[] => overrides.find((item) => item.model === matchingModelKey(overrides.map((item) => item.model), model))?.supportedEfforts ?? [];
  const outputOf = (model: string, key: "outputText" | "outputImage" | "outputAudio"): boolean | null => overrides.find((item) => item.model === matchingModelKey(overrides.map((item) => item.model), model))?.[key] ?? null;
  // tl2526 智能识别：纯手动按钮（无任何隐式触发——刷新/启用/添加/开弹窗都不
  // 识别），只对「已启用、在本列表里」的行按名称特征**补勾**能力（只加不清，
  // 用户已有勾选不动）。改动走 onChange 草稿链，与手勾同语义——点「保存更改」
  // 才落库（tl2496 同款）。判定权威仍是能力勾选，名称只是预填默认值。
  const [smartFilled, setSmartFilled] = useState<number | null>(null);
  const smartFillTimer = useRef<number | null>(null);
  useEffect(() => () => { if (smartFillTimer.current !== null) window.clearTimeout(smartFillTimer.current); }, []);
  const smartFill = () => {
    const next = [...overrides];
    let count = 0;
    for (const model of provider.models) {
      const suggestion = capabilitySuggestionForModel(model ?? "");
      if (!suggestion) continue;
      const index = next.findIndex((item) => item.model === model);
      const previous = index >= 0 ? next[index] : undefined;
      const merged: ProviderModelOverrideView = {
        reasoningProtocol: previous?.reasoningProtocol ?? "", supportedEfforts: previous?.supportedEfforts ?? [], defaultEffort: previous?.defaultEffort ?? "",
        ...previous, model,
        outputImage: suggestion.outputImage ? true : previous?.outputImage ?? null,
        outputAudio: suggestion.outputAudio ? true : previous?.outputAudio ?? null,
        audio: suggestion.inputAudio ? true : previous?.audio ?? null,
      };
      if (index >= 0) next[index] = merged; else next.push(merged);
      count += 1;
    }
    if (count === 0) return;
    onChange(provider.models, next, capabilities);
    setSmartFilled(count);
    if (smartFillTimer.current !== null) window.clearTimeout(smartFillTimer.current);
    smartFillTimer.current = window.setTimeout(() => setSmartFilled(null), 2500);
  };
  const fetchModels = async () => {
    const generation = epoch.current, fingerprint = identity;
    setFetching(true); setError(null);
    try {
      const items = await onFetch();
      if (generation !== epoch.current || identityRef.current !== fingerprint) return;
      setDiscovery(Array.from(new Map(items.map((item) => [item.model, item])).values()));
      setSelection([]); setQuery("");
    } catch (e) {
      if (generation === epoch.current && identityRef.current === fingerprint) setError(String((e as Error).message ?? e));
    } finally { if (generation === epoch.current && identityRef.current === fingerprint) setFetching(false); }
  };
  const test = async (model: string) => {
    const generation = epoch.current, fingerprint = identity;
    setTests((prev) => ({ ...prev, [model]: { busy: true } }));
    try {
      const probe = await onTest(model);
      if (generation === epoch.current && identityRef.current === fingerprint) setTests((prev) => ({ ...prev, [model]: { busy: false, probe } }));
    } catch (e) {
      if (generation === epoch.current && identityRef.current === fingerprint) setTests((prev) => ({ ...prev, [model]: { busy: false, error: String((e as Error).message ?? e) } }));
    }
  };
  // tl 1104：与上区 applyModelDetails 同语义的应用——模型 ID 改名时，发现的
  // capability 描述属于旧 ID（远端描述不能随 ID 搬运），丢弃它。
  const applyModel = (draft: ModelDetailsDraft) => {
    if (!editor) return;
    const model = draft.model.trim();
    const models = editor.original ? provider.models.map((name) => name === editor.original ? model : name) : [...provider.models, model];
    const nextCapabilities = model !== editor.original ? capabilities.filter((item) => item.model !== editor.original) : capabilities;
    onChange(models, applyModelDraft(overrides, draft, editor.original), nextCapabilities);
    setEditor(null); setError(null);
  };
  return <section className="provider-models-editor">
    <div className="provider-models-editor__head"><strong>{t("settings.modelList")}</strong><div>
      {/* tl2526 智能识别：本列表头左侧首位的纯手动预填按钮（作用域=已启用行）。 */}
      <button type="button" className="btn btn--secondary btn--small" data-testid="smart-fill-button" title={t("providerUI.smartFillTitle")} aria-label={t("providerUI.smartFill")} disabled={disabled || !provider.models.length} onClick={smartFill}><Sparkles size={14} />{t("providerUI.smartFill")}</button>
      {smartFilled !== null && <span role="status" data-testid="smart-fill-feedback" className="provider-fetch-status provider-fetch-status--ok">{t("providerUI.smartFillDone", { n: smartFilled })}</span>}
      <button type="button" className="btn btn--secondary btn--small" disabled={disabled || fetching || !canFetch} onClick={() => void fetchModels()}><RefreshCw size={14} className={fetching ? "provider-spinning" : undefined} />{t(fetching ? "settings.fetchingModels" : "settings.fetchModels")}</button>
      <button type="button" className="btn btn--secondary btn--small" disabled={disabled} onClick={() => openEditor()}><Plus size={14} />{t("providerUI.manualAdd")}</button>
    </div></div>
    {!editor && error && <p role="alert" className="provider-fetch-status provider-fetch-status--warn">{error}</p>}
    {!provider.models.length && <p className="provider-models-editor__empty">{t("providerUI.emptyModels")}</p>}
    <div className="provider-models-editor__list">
      {provider.models.map((model) => {
        const override = overrides.find((item) => item.model === matchingModelKey(overrides.map((item) => item.model), model ?? ""));
        const result = tests[model];
        const modelEfforts = effortLevelsFor(model);
        const modelDisplay = formatModelNameOnly(provider.name ? `${provider.name}/${model}` : model);
        return <div className="provider-model-row" key={model}>
          <div className="provider-model-row__main"><span className="provider-model-row__name" title={modelDisplay !== model ? model : undefined}>{modelDisplay}</span>
            <span className="badge badge--neutral" title={t("providerUI.context")}>{override?.contextWindow ? formatTokens(override.contextWindow) : t("providerUI.auto")}</span>
            <span className="badge badge--neutral" title={t(override?.supportedEfforts?.length ? "settings.modelEffortLevelsCustom" : modelEfforts.length ? "settings.modelEffortLevelsInheritTitle" : "settings.modelEffortLevelsNone")}>{modelEfforts.length ? modelEfforts.join(" | ") : t("settings.modelEffortLevelsUnset")}</span>
            <span className="badge badge--neutral">{t(vision.includes(model) ? "providerUI.image" : "providerUI.text")}</span>
            {/* tl2526：输出声明徽章——智能识别/弹窗勾选后行内一眼可见（只显示
                已声明的输出能力；未声明行零变化）。 */}
            {override?.outputImage === true && <span className="badge badge--neutral" data-testid="row-output-image">{t("providerUI.imageOutput")}</span>}
            {override?.outputAudio === true && <span className="badge badge--neutral" data-testid="row-output-audio">{t("providerUI.audioOutput")}</span>}
            <button type="button" className="btn btn--small" aria-label={`${t("providerUI.test")} ${model}`} title={t("providerUI.test")} disabled={disabled || !canFetch || result?.busy} onClick={() => void test(model)}><Plug size={14} /></button>
            {/* tl 1104: 图标/tooltip 与上区 ProviderEditorModelPicker 对齐——
                SlidersHorizontal 17 + 「模型设置」，弹窗为 ProviderModelDialog。 */}
            <button type="button" className="btn provider-icon-action" title={t("settings.models.options")} aria-label={`${t("settings.models.options")}: ${model}`} aria-haspopup="dialog" disabled={disabled} onClick={() => openEditor(model)}><SlidersHorizontal size={17}/></button>
            <button type="button" className="btn btn--small" aria-label={`${t("common.delete")} ${model}`} title={t("common.delete")} disabled={disabled} onClick={() => onChange(provider.models.filter((name) => name !== model), overrides.filter((item) => item.model !== model), capabilities.filter((item) => item.model !== model))}><Trash2 size={14} /></button>
          </div>
          <ModelImageInputControl model={model} baseURL={provider.baseUrl} capability={modelCapabilityForModel(capabilities, model)} mode={imageInputModeForModel(imageInputModes(overrides), model)} disabled={disabled}
            onChange={(mode) => onChange(provider.models, mergeImageInputModes(overrides, provider.models, { ...imageInputModes(overrides), [model]: mode }), capabilities)} />
          {result && <div role="status" className={`provider-fetch-status provider-fetch-status--${result.error ? "warn" : "ok"}`}>{result.busy ? t("providerUI.testing") : result.error || (result.probe?.ttftMs
              ? (result.probe.tps
                ? (result.probe.outputTokens
                  ? t("providerUI.testTimingFull", { ttft: result.probe.ttftMs, tps: result.probe.tps.toFixed(1), tokens: result.probe.outputTokens, gen: result.probe.generationMs ?? 0 })
                  : t("providerUI.testTiming", { ttft: result.probe.ttftMs, tps: result.probe.tps.toFixed(1) }))
                : t("providerUI.testTimingTTFT", { ttft: result.probe.ttftMs }))
              : result.probe
                ? t("providerUI.testNoTiming")
                : t("providerUI.testSuccess"))}</div>}
        </div>;
      })}
    </div>
    {editor && <Suspense fallback={null}><ProviderModelDialog
      baseURL={provider.baseUrl} candidates={provider.models} contextDefault={provider.contextWindow || undefined}
      initial={editor.original ? { model: editor.original, contextWindow: contextWindowOf(editor.original), maxOutputTokens: outputTokensOf(editor.original), vision: visionOf(editor.original), audio: audioOf(editor.original), video: videoOf(editor.original), highSpeed: (provider.highSpeedModels ?? []).includes(editor.original), efforts: supportedEffortsOf(editor.original), textOut: outputOf(editor.original, "outputText"), imageOut: outputOf(editor.original, "outputImage"), audioOut: outputOf(editor.original, "outputAudio") } : undefined}
      // Task 1053: 弹窗内 effort 编辑区的继承基准——连接级词表（模型级未声明时
      // 沿用它，与后端 model > connection > auto 的优先级一致）。
      connectionEfforts={connectionLevels}
      // 高速模型是上区 318.1 实验开关（318.1 off 时整个条目隐藏）维护的标记；下区没有
      // 那个开关，关掉本弹窗的高速入口避免出现「能勾、但存不到连接草稿」的假开关。
      highSpeedSwitchOn={false}
      capability={editor.original ? modelCapabilityForModel(capabilities, editor.original) : undefined}
      busy={disabled}
      onClose={() => { setEditor(null); setError(null); }}
      onApply={applyModel} />
    </Suspense>}
    {discovery && <ProviderDialog title={t("settings.fetchModels")} onClose={() => setDiscovery(null)}>
      <label className="provider-catalog-search"><Search size={15} /><input className="mem-input" placeholder={t("settings.modelCandidateSearch")} value={query} onChange={(e) => setQuery(e.target.value)} /></label>
      {/* tl2494: batch actions here stage additions only — the scope excludes
          every already-added model, so select-all/clear/invert can never
          un-add or re-touch locked rows. Checkboxes and full-row clicks stay
          (this dialog picks what to add, it does not enable models). */}
      <ProviderModelBatchTools
        selected={selection}
        scope={editableDiscovery}
        filtered={query.trim() !== ""}
        disabled={disabled}
        pending={false}
        onSelect={(scope) => setSelection((prev) => unionModelSelection(prev, scope))}
        onClear={(scope) => setSelection((prev) => subtractModelSelection(prev, scope))}
        onInvert={(scope) => setSelection((prev) => invertModelSelection(prev, scope))}
      />
      <div className="provider-discovery-list">{filteredDiscovery.map((item) => <label key={item.model} className="provider-discovery-row"><input type="checkbox" disabled={provider.models.includes(item.model)} checked={provider.models.includes(item.model) || selection.includes(item.model)} onChange={(e) => setSelection((prev) => e.target.checked ? [...prev, item.model] : prev.filter((name) => name !== item.model))} /><span>{item.model}</span>{provider.models.includes(item.model) && <small>{t("providerUI.alreadyAdded")}</small>}</label>)}{!filteredDiscovery.length && <p>{t(discovery.length ? "settings.noMatchingCandidateModels" : "providerUI.noDiscoveredModels")}</p>}</div>
      <p className="mem-hint">{t("providerUI.discoveryHint")}</p>
      <footer><span>{t("providerUI.selected", { n: selection.length })}</span><button className="btn btn--small" onClick={() => setDiscovery(null)}>{t("common.cancel")}</button><button className="btn btn--primary btn--small" disabled={disabled || !selection.length} onClick={() => {
        // tl2494: belt-and-braces dedupe — a repeated model ID adds exactly once.
        const added = [...new Set(selection)].filter((name) => !provider.models.includes(name));
        onChange([...provider.models, ...added], overrides, [...capabilities.filter((item) => !added.includes(item.model)), ...discovery.filter((item) => added.includes(item.model))]);
        setDiscovery(null);
      }}>{t("providerUI.addSelected")}</button></footer>
    </ProviderDialog>}
  </section>;
}
