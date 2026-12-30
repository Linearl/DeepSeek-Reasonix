import { useId, useLayoutEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { LockKeyhole, RotateCcw } from "lucide-react";
import { useProviderT as useT } from "../lib/providerSettingsLocale";
import { imageInputHardBlocked, imageInputState } from "../lib/providerImageInput";
import { audioInputHardBlocked, audioInputState } from "../lib/providerAudioInput";
import { videoInputHardBlocked, videoInputState } from "../lib/providerVideoInput";
import { EFFORT_PRESETS, sortEffortLevels } from "../lib/effortTiers";
import { ModalCloseButton } from "./ModalCloseButton";
import type { ProviderModelCapabilityView } from "../lib/types";
import { modelDraftError, outputTextChecked } from "../lib/providerModelDraft";

// Task 1053: `efforts` carries the per-model effort vocabulary declared in
// this dialog. `connectionEfforts` is the connection-level vocabulary the
// model inherits when it declares none — the model > connection > auto
// precedence the backend resolves the same way.
export interface ModelDetailsDraft { model: string; contextWindow: string; maxOutputTokens: number; vision: boolean | null; audio: boolean | null; video: boolean | null; highSpeed: boolean; efforts?: string[]; textOut: boolean | null; imageOut: boolean | null; audioOut: boolean | null; }
export default function ProviderModelDialog({ initial, candidates, contextDefault, capability, baseURL, connectionEfforts, highSpeedSwitchOn, busy, onClose, onApply, onDelete }: {
  initial?: ModelDetailsDraft; candidates: string[]; contextDefault?: number;
  capability?: ProviderModelCapabilityView; baseURL?: string; connectionEfforts?: string[]; highSpeedSwitchOn: boolean; busy: boolean; onClose: () => void; onApply: (draft: ModelDetailsDraft) => void;
  onDelete?: () => void;
}) {
  const t = useT(), titleId = useId();
  const dialog = useRef<HTMLDialogElement>(null);
  const [model, setModel] = useState(initial?.model ?? "");
  const [context, setContext] = useState(initial?.contextWindow ?? "");
  const [output, setOutput] = useState(initial?.maxOutputTokens ? String(Math.max(-1, initial.maxOutputTokens)) : "");
  const [vision, setVision] = useState(initial?.vision == null ? "auto" : String(initial.vision));
  const [audio, setAudio] = useState(initial?.audio == null ? "auto" : String(initial.audio));
  const [video, setVideo] = useState(initial?.video == null ? "auto" : String(initial.video));
  // tl2526：输出能力声明（null=未声明）。文本的 checked 是派生的展示值（见
  // outputTextChecked）：普通模型默认参与对话，图片/音频输出显式为真的模型不再
  // 隐式勾文本。state 只在用户显式触碰复选框时才写入 true/false，未触碰的保持 null。
  const [textOut, setTextOut] = useState<boolean | null>(initial?.textOut ?? null);
  const [imageOut, setImageOut] = useState<boolean | null>(initial?.imageOut ?? null);
  const [audioOut, setAudioOut] = useState<boolean | null>(initial?.audioOut ?? null);
  const [highSpeed, setHighSpeed] = useState(initial?.highSpeed ?? false);
  // Task 1053: per-model effort vocabulary draft. An empty selection means
  // "inherit the connection vocabulary"; a saved list overrides it for this
  // model alone. Normalization (case/whitespace, never "auto") happens in the
  // apply chain (normalizedEffortSelection), keeping the dialog dumb.
  const [efforts, setEfforts] = useState<string[]>(initial?.efforts ?? []);
  const [error, setError] = useState(false);
  useLayoutEffect(() => {
    const previous = document.activeElement as HTMLElement | null;
    dialog.current?.showModal();
    dialog.current?.querySelector<HTMLInputElement>("input:not(:disabled)")?.focus();
    return () => { if (previous?.isConnected) previous.focus(); };
  }, []);
  const validation = modelDraftError({model, contextWindow: context || "0", maxOutputTokens: output === "" ? -1 : Number(output)}, candidates, initial?.model);
  const imageBlocked = imageInputHardBlocked(baseURL, model, capability);
  const imageState = imageBlocked ? "unsupported" : imageInputState(vision === "auto" ? "auto" : vision === "true" ? "on" : "off", capability);
  // 任务 1008：音频三态仿图片；协议黑名单（audioInputEnableAllowed=false）置灰。
  const audioBlocked = audioInputHardBlocked(capability);
  const audioState = audioBlocked ? "unsupported" : audioInputState(audio === "auto" ? "auto" : audio === "true" ? "on" : "off", capability);
  // tl1767：视频三态同构；协议黑名单（videoInputEnableAllowed=false）置灰。
  // ADAPTER 门（端点协议能否携带 video_url）不在此处：后端 wire 层 fail-closed
  // 转文本占位，所以勾选只代表 MODEL 门（模型声明视频输入）。
  const videoBlocked = videoInputHardBlocked(capability);
  const videoState = videoBlocked ? "unsupported" : videoInputState(video === "auto" ? "auto" : video === "true" ? "on" : "off", capability);
  return createPortal(<dialog ref={dialog} className="provider-model-dialog" aria-labelledby={titleId}
    onCancel={event => { event.preventDefault(); if (!busy) onClose(); }}>
    <form onSubmit={event => { event.preventDefault(); if (validation) { setError(true); return; } onApply({ model:model.trim(), contextWindow:context.trim(), maxOutputTokens:Number(output) || 0, vision:vision === "auto" ? null : !imageBlocked && vision === "true", audio:audio === "auto" ? null : !audioBlocked && audio === "true", video:video === "auto" ? null : !videoBlocked && video === "true", highSpeed, efforts, textOut, imageOut, audioOut }); }}>
      <header><h2 id={titleId}>{t(initial ? "settings.modelDialog.edit" : "settings.models.add")}</h2><ModalCloseButton label={t("common.close")} disabled={busy} onClick={onClose}/></header>
      <label className="provider-model-dialog__id">{t("settings.modelDialog.id")}
        {initial ? <span><LockKeyhole size={16}/>{model}</span> : <input autoFocus className="mem-input" value={model} disabled={busy} onChange={e=>setModel(e.target.value)} placeholder="deepseek-v4-flash"/>}
      </label>
      <div className="provider-model-dialog__columns">
        <section><h3>{t("settings.modelDialog.parameters")}</h3>
          <label htmlFor={`${titleId}-context`}>{t("settings.modelContextWindow")}<button type="button" className="btn provider-icon-action" title={t("settings.modelDialog.reset")} aria-label={t("settings.modelDialog.resetContext")} disabled={busy} onClick={()=>setContext("")}><RotateCcw size={16}/></button>
            <input id={`${titleId}-context`} className="mem-input" type="number" min={1} value={context} disabled={busy} placeholder={t("settings.models.inherit")} onChange={e=>setContext(e.target.value)}/>
          </label>
          <p>{t("settings.models.inherit")}{contextDefault ? ` · ${contextDefault.toLocaleString()}` : ""}</p>
          <label htmlFor={`${titleId}-output`}>{t("settings.modelDialog.outputLimit")}<button type="button" className="btn provider-icon-action" title={t("settings.modelDialog.reset")} aria-label={t("settings.modelDialog.resetOutput")} disabled={busy} onClick={()=>setOutput("")}><RotateCcw size={16}/></button>
            <input id={`${titleId}-output`} className="mem-input" type="number" min={-1} value={output} disabled={busy} placeholder={t("settings.models.inherit")} onChange={e=>setOutput(e.target.value)}/>
          </label>
          <p>{t("settings.modelDialog.outputHint")}</p>
          {/* Task 1053: per-model effort vocabulary (segmented presets +
              custom levels). Lives in the parameters column; the aside keeps
              its exact disabled-checkbox census (tl 1104 harness). Buttons
              stay outside <label> so the upper-zone harness's
              "section label button" sweep never hits them. */}
          <div className="provider-model-dialog__capability-title">{t("settings.modelEffortLevels")}</div>
          <div className="provider-add-segmented" role="group" aria-label={t("settings.modelEffortLevels")}>
            {EFFORT_PRESETS.map((level) => (
              <button key={level} type="button" aria-selected={efforts.includes(level)}
                className={`provider-add-segmented__item${efforts.includes(level) ? " provider-add-segmented__item--active" : ""}`}
                disabled={busy}
                onClick={() => setEfforts((prev) => sortEffortLevels(prev.includes(level) ? prev.filter((item) => item !== level) : [...prev, level], { excludeAuto: true }))}>
                {level}
              </button>
            ))}
          </div>
          {efforts.filter((level) => !EFFORT_PRESETS.includes(level)).map((level) => (
            <label key={level} className="set-check">
              <input type="checkbox" checked disabled={busy} onChange={() => setEfforts((prev) => prev.filter((item) => item !== level))} />
              {level}
            </label>
          ))}
          <input className="mem-input" placeholder={t("settings.supportedEffortsCustomPlaceholder")} disabled={busy}
            onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); const normalized = e.currentTarget.value.toLowerCase().trim(); if (normalized && normalized !== "auto" && !efforts.includes(normalized)) setEfforts((prev) => sortEffortLevels([...prev, normalized], { excludeAuto: true })); e.currentTarget.value = ""; } }} />
          <small>{efforts.length ? t("settings.modelEffortLevelsCustom") : connectionEfforts?.length ? t("settings.modelEffortLevelsInherit", { levels: connectionEfforts.join(" | ") }) : t("settings.modelEffortLevelsNone")}</small>
        </section>
        <aside><h3>{t("settings.modelDialog.capabilities")}</h3>
          <div className="provider-model-dialog__capability-title">{t("settings.modelDialog.input")}</div>
          <div className="provider-model-dialog__chips">
            <label><input type="checkbox" checked disabled/>{t("settings.textInput")}<LockKeyhole size={14}/></label>
            <label><input type="checkbox" checked={imageState === "supported"} disabled={busy || imageBlocked} onChange={event=>setVision(String(event.target.checked))}/>{t("settings.modelDialog.image")}</label>
            <label title={audioBlocked ? t("settings.modelDialog.audioBlocked") : undefined}><input type="checkbox" checked={audioState === "supported"} disabled={busy || audioBlocked} onChange={event=>setAudio(String(event.target.checked))}/>{t("settings.modelDialog.audio")}</label>
            <label title={videoBlocked ? t("settings.modelDialog.videoBlocked") : undefined}><input type="checkbox" checked={videoState === "supported"} disabled={busy || videoBlocked} onChange={event=>setVideo(String(event.target.checked))}/>{t("settings.modelDialog.video")}</label>
            <label title={t("settings.modelDialog.unavailable")}><input type="checkbox" checked={false} disabled/>PDF</label>
          </div>
          <p>{t("settings.modelDialog.unavailable")}</p>
          {/* tl2526：输出枚举补齐（文本/图片/音频）——图片/音频是生图与 TTS 的
              能力声明入口（勾选即判定权威），文本默认参与对话、可取消（纯输出
              模型）。声明是草稿，随连接保存落库。文本的 checked 是派生的展示值
              （outputTextChecked），不等于 state：仅声明图片/音频的模型不隐式勾
              文本，但未触碰的 textOut 仍以 null 提交（tl2526-r4）。 */}
          <div className="provider-model-dialog__capability-title">{t("settings.modelDialog.output")}</div>
          <div className="provider-model-dialog__chips">
            <label><input type="checkbox" checked={outputTextChecked(textOut, imageOut, audioOut)} disabled={busy} onChange={event=>setTextOut(event.target.checked)}/>{t("settings.modelDialog.outputTextLabel")}</label>
            <label><input type="checkbox" checked={imageOut === true} disabled={busy} onChange={event=>setImageOut(event.target.checked)}/>{t("settings.modelDialog.outputImageLabel")}</label>
            <label><input type="checkbox" checked={audioOut === true} disabled={busy} onChange={event=>setAudioOut(event.target.checked)}/>{t("settings.modelDialog.outputAudioLabel")}</label>
          </div>
          <p>{t("settings.modelDialog.outputHintCapability")}</p>
          <dl><div><dt>{t("settings.modelDialog.source")}</dt><dd>{imageOut === true ? t("settings.modelDialog.imageGenNote") : vision !== "auto" ? t("settings.modelDialog.manual") : capability ? t("settings.modelDialog.metadata") : t("settings.imageInputUnknown")}</dd></div></dl>
          <button type="button" className="btn" disabled={busy || vision === "auto"} onClick={()=>setVision("auto")}>{t("settings.modelDialog.restore")}</button>
          <p>{t("settings.modelDialog.overrideHint")}</p>
          {/* Task 468: the high-speed mark is user-maintained (a "flash" id is
              not high TPS by itself). Draft state like vision — it lands with
              the connection save via the provider save chain. The whole block
              stays hidden while the 318.1 master switch is off (off = marks
              are never injected, so the entry would be a dead switch). */}
          {highSpeedSwitchOn && <>
            <div className="provider-model-dialog__capability-title">{t("settings.highSpeedModel")}</div>
            {/* tl2496: the high-speed mark rides the shared pill switch face
                (tl2493/tl2494). Still a draft — the toggle only moves local
                state; the connection save chain persists it. */}
            <label className="pill-check-row" title={t("settings.highSpeedModelLabHint")}>
              <input className="provider-capability-row__switch" type="checkbox" role="switch" aria-label={t("settings.highSpeedModel")} data-testid="high-speed-model-toggle" checked={highSpeed} disabled={busy} onChange={event=>setHighSpeed(event.target.checked)}/>
              <span>⚡ {t("settings.highSpeedModel")}</span>
            </label>
          </>}
        </aside>
      </div>
      {error && validation && <p role="alert">{t(`providerUI.validation.${validation}`)}</p>}
      <footer>{initial && onDelete && <button type="button" className="btn btn--danger" disabled={busy} onClick={onDelete}>{t("providerUI.deleteModel")}</button>}<small>{t("settings.modelDialog.draftHint")}</small><button type="button" className="btn" disabled={busy} onClick={onClose}>{t("common.cancel")}</button><button className="btn btn--primary" disabled={busy}>{t(initial ? "settings.modelDialog.apply" : "settings.modelDialog.add")}</button></footer>
    </form>
  </dialog>, document.body);
}
