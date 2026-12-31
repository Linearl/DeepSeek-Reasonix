import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import type { ModelDetailsDraft } from "../components/ProviderModelDialog";
import type { ProviderModelCapabilityView, ProviderModelOverrideView, ProviderView } from "../lib/types";

// tl2526 生图能力调通返修批：输出能力声明（capability-driven）+ 智能识别按钮。
// 判定权威=勾选（弹窗输出枚举），名称特征只做智能识别的**预填默认值**，
// 纯手动按钮触发（刷新/启用/添加/开弹窗零隐式识别）。

const dom = new JSDOM('<!doctype html><div id="root"></div>', { url: "http://localhost", pretendToBeVisual: true });
Object.assign(globalThis, { window: dom.window, document: dom.window.document, HTMLElement: dom.window.HTMLElement, Node: dom.window.Node, localStorage: dom.window.localStorage, requestAnimationFrame: dom.window.requestAnimationFrame.bind(dom.window), cancelAnimationFrame: dom.window.cancelAnimationFrame.bind(dom.window), IS_REACT_ACT_ENVIRONMENT: true });
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
await import("react-dom/client");
const englishNavigator = Object.create(dom.window.navigator);
Object.defineProperty(englishNavigator, "language", { value: "en-US" });
Object.defineProperty(globalThis, "navigator", { configurable: true, value: englishNavigator });
window.HTMLDialogElement.prototype.showModal = function () { this.setAttribute("open", ""); this.querySelector("input")?.focus(); };
const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { LocaleProvider } = await import("../lib/i18n");
await import("../components/ProviderModelDialog");
const { default: ProviderModelDialog } = await import("../components/ProviderModelDialog");
const { capabilitySuggestionForModel } = await import("../lib/modelCapabilitySuggestion");
const { applyModelDraft } = await import("../lib/providerModelDraft");
const { ProviderModelsEditor } = await import("../components/ProviderModelsEditor");
const { ProviderEditorModelPicker: Picker, ProviderEditor } = await import("../components/SettingsPanel");
const root = createRoot(document.getElementById("root")!);

let passed = 0;
let failed = 0;
const ok = (value: boolean, label: string) => {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
};

// ── 1. 智能识别纯函数：三类命中 + 不命中（破坏即红三条）──
const imageSuggestion = capabilitySuggestionForModel("gpt-image-2");
ok(imageSuggestion?.outputImage === true, "gpt-image-2 suggests image OUTPUT (break-on-red #1)");
const ttsSuggestion = capabilitySuggestionForModel("gpt-4o-tts");
ok(ttsSuggestion?.outputAudio === true, "gpt-4o-tts suggests audio OUTPUT (break-on-red #2)");
const asrSuggestion = capabilitySuggestionForModel("whisper-asr");
ok(asrSuggestion?.inputAudio === true, "whisper-asr suggests audio INPUT (break-on-red #3)");
ok(capabilitySuggestionForModel("deepseek-v4-flash") === null, "non-matching name gets no suggestion (zero touch)");
ok(capabilitySuggestionForModel("") === null && capabilitySuggestionForModel("  ") === null, "blank names get no suggestion");
ok(capabilitySuggestionForModel("GPT-Image-2")?.outputImage === true, "match is case-insensitive");

// ── 2. 草稿链：applyModelDraft 携带输出声明（下区弹窗 apply 路径）──
const existing = { model: "m", contextWindow: 0, maxOutputTokens: 0, vision: null, audio: null, video: null, reasoningProtocol: "", supportedEfforts: [], defaultEffort: "" };
const applied = applyModelDraft([existing], { model: "m", contextWindow: "", maxOutputTokens: 0, vision: null, audio: null, video: null, textOut: null, imageOut: true, audioOut: null }, "m")[0];
ok(applied.outputImage === true && applied.outputText === null && applied.outputAudio === null, "applyModelDraft carries the output declarations");
ok(applied.vision === null && applied.audio === null, "output declarations do not touch input capabilities");

// ── 3. 智能识别按钮（ProviderModelsEditor）+ 无隐式触发钉 ──
let provider: ProviderView = {
  name: "relay", kind: "openai", baseUrl: "https://relay.example.com/v1",
  builtIn: false, added: true, models: ["gpt-6", "gpt-image-2", "deepseek-v4-flash"],
  modelOverrides: [], modelCapabilities: [], visionModels: [], visionModelsConfigured: false, visionCapability: "configurable", modelsUrl: "", default: "gpt-6", apiKeyEnv: "", keySet: false, balanceUrl: "", contextWindow: 200000, reasoningProtocol: "", thinking: "", supportedEfforts: [], defaultEffort: "",
};
let changes = 0;
let resolveFetch: ((value: ProviderModelCapabilityView[]) => void) | undefined;
let lastModels: string[] | undefined;
let lastOverrides: ProviderModelOverrideView[] | undefined;
const render = () => root.render(<LocaleProvider><ProviderModelsEditor provider={provider} disabled={false} canFetch
  onFetch={() => new Promise((resolve) => { resolveFetch = resolve; })}
  onTest={() => new Promise(() => undefined)}
  onChange={(models, modelOverrides, modelCapabilities) => { changes++; lastModels = models; lastOverrides = modelOverrides; provider = { ...provider, models, modelOverrides, modelCapabilities }; render(); }}
/></LocaleProvider>);
const clickButton = async (testId: string) => {
  const button = document.querySelector<HTMLButtonElement>(`[data-testid="${testId}"]`);
  assert.ok(button, `button ${testId}`);
  await act(async () => { button.focus(); button.click(); });
};
await act(async () => render());

// 无隐式触发（破坏即红）：渲染后（=启用行/打开编辑器的等效静态态）零能力改动。
ok(changes === 0 && !lastOverrides, "render enables nothing implicitly (no-implicit-trigger pin)");

// 点按钮：只对已启用行补勾，命中才改，未命中零改动。
await clickButton("smart-fill-button");
const smartChanges = changes;
ok(smartChanges === 1, "smart fill is the only capability writer so far");
const imageOverride = lastOverrides?.find((item) => item.model === "gpt-image-2");
ok(imageOverride?.outputImage === true, "smart fill declares 输出=图片 on the enabled gpt-image-2 row");
const chatOverride = lastOverrides?.find((item) => item.model === "gpt-6");
const plainOverride = lastOverrides?.find((item) => item.model === "deepseek-v4-flash");
ok(chatOverride === undefined && plainOverride === undefined, "non-matching enabled rows stay untouched (add-only, no reset)");
ok((lastModels ?? []).length === 3, "smart fill never changes the enabled set");
ok(document.querySelector('[data-testid="smart-fill-feedback"]')?.textContent?.includes("1") ?? false, "feedback reports the prefilled count");

// 识别后行内一眼可见：输出徽章出现。
await act(async () => render());
ok(document.querySelector('[data-testid="row-output-image"]')?.textContent === "Output: image", "row shows the 输出：图片 badge after smart fill");

// 刷新模型：只拉列表，零能力匹配（用户令 20261226 第四条纠正③）。
await act(async () => {
  const refresh = Array.from(document.querySelectorAll("button")).find((b) => b.textContent?.includes("Fetch models"));
  refresh?.click();
});
await act(async () => { resolveFetch?.([]); });
ok(changes === smartChanges, "refresh triggers zero capability writes (no-implicit-trigger pin)");
ok(!(provider.modelOverrides ?? []).some((item) => item.model === "deepseek-v4-flash"), "refresh adds no capability declarations (no-implicit-trigger pin)");

// ── 4. 上区列表行徽章：声明 → 生图徽章压掉「未识别」；未声明 → 原样 ──
const renderPicker = (overrides: ProviderModelOverrideView[]) => root.render(
  <LocaleProvider><Picker
    candidates={["gpt-image-2", "deepseek-v4-flash"]}
    selectedModels={[]}
    visionModels={[]}
    visionModelsConfigured={false}
    modelCapabilities={[]}
    modelOverrides={overrides}
    contextWindows={{}}
    disabled={false}
    onToggleModel={() => undefined}
    onSelectAll={() => undefined}
    onClear={() => undefined}
    onInvert={() => undefined}
  /></LocaleProvider>);
const badgeTexts = () => Array.from(document.querySelectorAll(".provider-model-draft__capabilities span")).map((span) => span.textContent?.trim());
await act(async () => renderPicker([{ model: "gpt-image-2", reasoningProtocol: "", supportedEfforts: [], defaultEffort: "", outputImage: true }]));
const badges = badgeTexts();
ok(badges.filter((b) => b === "Image gen").length === 1, "declared row shows the 生图 badge");
ok(badges.filter((b) => b === "Image capability unknown").length === 1, "the declared row suppresses 未识别 while the undeclared row keeps its own");
await act(async () => renderPicker([]));
const plainBadges = badgeTexts();
ok(!plainBadges.includes("Image gen"), "undeclared rows never show the 生图 badge");

// ── 5. 弹窗输出枚举：默认态 + 勾图片 apply 携带声明 + 声明态中性文案 ──
let draft: ModelDetailsDraft | undefined;
// onApply 触发次数：每次提交断言都顺带证明「这次 submit 确实走到了 onApply」
// （校验拦下时 onApply 不触发，旧值会被误读成新结果）。
let applies = 0;
const renderDialog = (initial?: ModelDetailsDraft) => root.render(<LocaleProvider>
  <ProviderModelDialog
    candidates={["gpt-image-2"]} contextDefault={undefined} highSpeedSwitchOn={false} busy={false}
    initial={initial}
    onClose={() => undefined}
    onApply={(value) => { draft = value; applies += 1; }}
  />
</LocaleProvider>);
const dialog = () => document.querySelector("dialog");
const submit = async () => act(async () => { dialog()!.querySelector("form")!.dispatchEvent(new dom.window.Event("submit", { bubbles: true, cancelable: true })); });
// 提交一次，返回这次 submit 是否恰好触发了一次 onApply。
const applyOnce = async () => { const before = applies; await submit(); return applies - before === 1; };
const openDialog = async (initial?: ModelDetailsDraft) => {
  await act(async () => renderDialog(initial));
  for (let i = 0; i < 50 && !dialog(); i++) await new Promise((r) => setTimeout(r, 10));
};
// 输出区=aside 第二个 chips 组（第一组是输入区，标签文本同名不能混选）。
const outputChip = (labelText: string) => {
  const groups = dialog()!.querySelectorAll("aside .provider-model-dialog__chips");
  const group = groups[groups.length - 1];
  return Array.from(group.querySelectorAll("label")).find((item) => item.textContent?.trim() === labelText)?.querySelector<HTMLInputElement>("input");
};
await openDialog({ model: "gpt-image-2", contextWindow: "", maxOutputTokens: 0, vision: null, audio: null, video: null, highSpeed: false, efforts: [], textOut: null, imageOut: null, audioOut: null });
ok(Array.from(dialog()!.querySelectorAll("aside .provider-model-dialog__capability-title")).some((item) => item.textContent === "Output"), "dialog has an Output capability section");
const outText = outputChip("Text");
const outImage = outputChip("Image");
const outAudio = outputChip("Audio");
ok(outText?.checked === true && !outText?.disabled, "output Text defaults checked and is unforced (output-only models may uncheck)");
ok(outImage?.checked === false && !outImage?.disabled, "output Image defaults unchecked and editable");
ok(outAudio?.checked === false && !outAudio?.disabled, "output Audio defaults unchecked and editable");
await act(async () => { outImage?.click(); });
await submit();
ok(draft?.imageOut === true && draft?.textOut === null && draft?.audioOut === null, "apply carries 输出=图片 and leaves untouched outputs null");

// tl2526-r4：原先下面这次 openDialog 只是重渲染同一个组件，证明不了「关闭重开」。
// 这里先真正卸载（portal 的 <dialog> 随组件移除），把上一步的提交结果经
// applyModelDraft 落库，再用落库后的数据重新挂载。
const storedAfterFirstApply = applyModelDraft([{ model: "gpt-image-2", reasoningProtocol: "", supportedEfforts: [], defaultEffort: "" }], draft!, "gpt-image-2").find((item) => item.model === "gpt-image-2");
ok(storedAfterFirstApply?.outputText === null && storedAfterFirstApply?.outputImage === true, "applyModelDraft stores the untouched text as null next to a true image");
await act(async () => { root.render(null); });
ok(dialog() === null, "unmount removes the dialog node (the reopen below is a real remount, not a rerender)");
await openDialog({ model: "gpt-image-2", contextWindow: "", maxOutputTokens: 0, vision: null, audio: null, video: null, highSpeed: false, efforts: [], textOut: storedAfterFirstApply?.outputText ?? null, imageOut: storedAfterFirstApply?.outputImage ?? null, audioOut: storedAfterFirstApply?.outputAudio ?? null });
ok(dialog()!.textContent?.includes("Image-generation model"), "declared image model gets the neutral image-gen note instead of 未识别");
// tl2526-r4：重开后两个复选框都核对——只勾图片，文本不得隐式勾选。
const outImageChecked = outputChip("Image");
ok(outImageChecked?.checked === true, "declared state round-trips into the dialog");
ok(outputChip("Text")?.checked === false, "reopen: an image-only model shows ONLY Image checked (text is not implicitly checked)");
// 重开后不触碰任何输出复选框直接应用：提交字段与落库值一致（不漂移、不改写成 false）。
ok(await applyOnce() && draft?.textOut === null && draft?.imageOut === true && draft?.audioOut === null, "reopen: an untouched apply resubmits the stored fields unchanged (text stays null)");
await act(async () => { outImageChecked?.click(); });
await submit();
ok(draft?.imageOut === false, "unchecking persists as explicit false (not a silent reset)");

// ── 6. tl2526-r4 验收矩阵：仅声明图片时不得隐式勾文本（展示 / 提交 / 重开分别断言）──
// 根因=文本复选框把未声明的 null 渲染成勾选（图片/音频只在显式为真时勾）。
// 修前红：行 1 打开即勾文本、行 2 新增勾图片后文本仍勾；行 3 是保护既有默认值的对偶钉。
const outputState = () => ({ text: outputChip("Text")?.checked, image: outputChip("Image")?.checked, audio: outputChip("Audio")?.checked });
const inputChip = (labelText: string) => {
  const group = dialog()!.querySelectorAll("aside .provider-model-dialog__chips")[0];
  return Array.from(group.querySelectorAll("label")).find((item) => item.textContent?.trim() === labelText)?.querySelector<HTMLInputElement>("input");
};
const modelInput = () => dialog()!.querySelector<HTMLInputElement>(".provider-model-dialog__id input");
const baseDraft = (patch: Partial<ModelDetailsDraft> = {}): ModelDetailsDraft => ({ model: "gpt-image-2", contextWindow: "", maxOutputTokens: 0, vision: null, audio: null, video: null, highSpeed: false, efforts: [], textOut: null, imageOut: null, audioOut: null, ...patch });
// 落库：对话框提交 → applyModelDraft → 取回该模型的已存覆写。
const emptyLibrary: ProviderModelOverrideView[] = [{ model: "gpt-image-2", reasoningProtocol: "", supportedEfforts: [], defaultEffort: "" }];
const store = (applied: ModelDetailsDraft) => applyModelDraft(emptyLibrary, applied, applied.model).find((item) => item.model === applied.model)!;
const unmountAll = async () => { await act(async () => { root.render(null); }); };
// 真正的关闭重开：卸载整棵树（断言对话框节点已移除）→ 用已保存的数据重新挂载。
// 不清空 draft：applyOnce 会证明每次提交都是新触发的一次 onApply，旧值不会被误读。
const reopenWith = async (initial?: ModelDetailsDraft) => { await unmountAll(); if (dialog() !== null) throw new Error("reopen precondition: the previous dialog must be unmounted first"); await openDialog(initial); };
const changeInput = async (input: HTMLInputElement, value: string) => {
  const setter = Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, "value")!.set!;
  await act(async () => { setter.call(input, value); input.dispatchEvent(new dom.window.Event("input", { bubbles: true })); });
};

// 矩阵行 1：智能填充或编辑仅图片模型（图片为真、文本未声明）。
await reopenWith(baseDraft({ imageOut: true }));
ok(outputState().text === false && outputState().image === true && outputState().audio === false, "row1 display: an image-only model opens with ONLY Image checked (r4 break-on-red)");
ok(outputChip("Text")?.disabled === false && outputChip("Image")?.disabled === false, "row1 display: both output checkboxes stay editable (not locked to hide the bug)");
ok(await applyOnce() && draft?.textOut === null && draft?.imageOut === true && draft?.audioOut === null, "row1 submit: untouched text is submitted as null (never rewritten to false) beside a true image");
ok(draft?.vision === null && draft?.audio === null && draft?.video === null, "row1 submit: input capabilities are untouched by output editing");
const row1Stored = store(draft!);
ok(row1Stored.outputText === null && row1Stored.outputImage === true && row1Stored.outputAudio === null, "row1 store: the saved override keeps outputText null + outputImage true");
await reopenWith(baseDraft({ textOut: row1Stored.outputText ?? null, imageOut: row1Stored.outputImage ?? null, audioOut: row1Stored.outputAudio ?? null }));
ok(outputState().text === false && outputState().image === true && outputState().audio === false, "row1 reopen: the saved image-only model reopens with ONLY Image checked");
ok(await applyOnce() && draft?.textOut === null && draft?.imageOut === true && draft?.audioOut === null, "row1 reload: a second untouched apply submits identical fields (no drift)");

// 矩阵行 2：新增时手选图片，再取消或改选文本。（新增态的模型 ID 不能撞上候选
// 列表里的 gpt-image-2，否则查重先拦下、走不到 onApply。）
await reopenWith(undefined);
assert.ok(modelInput(), "the add dialog exposes the model ID input");
await changeInput(modelInput()!, "new-image-model");
ok(outputState().text === true && outputState().image === false && outputState().audio === false, "row2 display: a brand-new model defaults to Text checked, Image and Audio unchecked");
await act(async () => { outputChip("Image")?.click(); });
ok(outputState().image === true && outputState().text === false, "row2 linkage: checking Image drops the implicit Text check (r4 break-on-red)");
ok(await applyOnce() && draft?.imageOut === true && draft?.textOut === null && draft?.audioOut === null, "row2 submit: after choosing Image the untouched text is submitted as null (not false)");
// 改选文本：在图片之上显式勾文本 → 图片 + 文本共存（真实混合输出）。
await act(async () => { outputChip("Text")?.click(); });
ok(outputState().text === true && outputState().image === true, "row2 explicit-on: Text and Image coexist when the user checks Text on purpose");
ok(await applyOnce() && draft?.textOut === true && draft?.imageOut === true, "row2 submit: explicit Text=true is kept alongside Image=true");
const row2Mixed = store(draft!);
await reopenWith(baseDraft({ model: row2Mixed.model, textOut: row2Mixed.outputText ?? null, imageOut: row2Mixed.outputImage ?? null, audioOut: row2Mixed.outputAudio ?? null }));
ok(outputState().text === true && outputState().image === true, "row2 reopen: the mixed-output model reopens with BOTH checked");
// 显式关：在图片模型上把文本点成显式 false → 保存 false。
await act(async () => { outputChip("Text")?.click(); });
ok(outputState().text === false && outputState().image === true, "row2 explicit-off: unchecking Text on an image model keeps it unchecked");
ok(await applyOnce() && draft?.textOut === false && draft?.imageOut === true, "row2 submit: explicit Text=false is stored as false (the user's choice is kept)");
await reopenWith(baseDraft({ textOut: false, imageOut: true }));
ok(outputState().text === false && outputState().image === true, "row2 reopen: an explicit false reopens unchecked");
// 取消图片：新增流程里勾了图片又取消 → 图片落显式 false，文本回到普通模型的默认勾选。
await reopenWith(undefined);
await changeInput(modelInput()!, "flux-pro");
await act(async () => { outputChip("Image")?.click(); });
await act(async () => { outputChip("Image")?.click(); });
ok(outputState().image === false && outputState().text === true, "row2 cancel-image: unchecking Image restores the default Text check");
ok(await applyOnce() && draft?.imageOut === false && draft?.textOut === null, "row2 submit: a cancelled Image persists as explicit false while the untouched text stays null");
await reopenWith(baseDraft({ model: "flux-pro", imageOut: false }));
ok(outputState().image === false && outputState().text === true, "row2 reopen: an explicit Image=false reopens with Text back on");

// 矩阵行 3：普通文本模型、全未声明、音频模型——既有合法默认值与编辑能力不变。
await reopenWith(baseDraft({ model: "gpt-6", textOut: true }));
ok(outputState().text === true && outputState().image === false && outputState().audio === false, "row3 plain text model (explicit true) keeps Text checked");
await reopenWith(baseDraft({ model: "gpt-6" }));
ok(outputState().text === true, "row3 all-undeclared keeps the Text default checked (ordinary text models keep their default)");
// 输入侧音频模型（ASR：音频输入开，输出全未声明）：文本仍默认勾，输入声明不被输出编辑改动。
await reopenWith(baseDraft({ model: "whisper-asr", audio: true, vision: false }));
ok(outputState().text === true && outputState().audio === false, "row3 audio-INPUT model keeps the Text default (input modalities are not output declarations)");
ok(inputChip("Image")?.checked === false && inputChip("Audio")?.checked === true, "row3 input chips echo the saved input declarations");
ok(await applyOnce() && draft?.audio === true && draft?.vision === false && draft?.textOut === null, "row3 submit: input audio/vision round-trip untouched, text stays null");
// 显式关文本的普通模型：不勾，且能再勾回（编辑能力不变）。
await reopenWith(baseDraft({ model: "gpt-6", textOut: false }));
ok(outputState().text === false, "row3 explicit Text=false stays unchecked");
await act(async () => { outputChip("Text")?.click(); });
ok(outputState().text === true, "row3 the unchecked Text box can be re-checked (still editable)");
ok(await applyOnce() && draft?.textOut === true, "row3 submit: re-checking stores an explicit true");
// 专用音频输出（TTS，智能填充只给 outputAudio）与图片同一条规则：不隐式勾文本。
await reopenWith(baseDraft({ model: "gpt-4o-tts", audioOut: true }));
ok(outputState().audio === true && outputState().text === false && outputState().image === false, "row3 audio-OUTPUT (TTS) model opens with ONLY Audio checked (same rule as image)");

// ── 7. 下区入口 ProviderModelsEditor：编辑仅图片行 → 不触碰保存 → 换 key 卸载重挂 → 重开 ──
{
  let lower: ProviderView = {
    name: "relay", kind: "openai", baseUrl: "https://relay.example.com/v1", builtIn: false, added: true,
    models: ["gpt-6", "gpt-image-2"], default: "gpt-6", apiKeyEnv: "", keySet: false, balanceUrl: "", modelsUrl: "",
    contextWindow: 200000, reasoningProtocol: "", thinking: "", supportedEfforts: [], defaultEffort: "",
    modelCapabilities: [], visionModels: [], visionModelsConfigured: false, visionCapability: "configurable",
    modelOverrides: [{ model: "gpt-image-2", reasoningProtocol: "", supportedEfforts: [], defaultEffort: "", outputImage: true, vision: false }],
  };
  let lowerChanges = 0, lowerModels: string[] = [], lowerOverrides: ProviderModelOverrideView[] = [], lowerCapabilities: ProviderModelCapabilityView[] = [];
  let lowerKey = 0;
  const renderLower = (p: ProviderView) => root.render(<LocaleProvider><ProviderModelsEditor key={`lower-${lowerKey++}`} provider={p} disabled={false} canFetch={false}
    onFetch={() => Promise.resolve([])} onTest={() => new Promise(() => undefined)}
    onChange={(models, modelOverrides, modelCapabilities) => { lowerChanges++; lowerModels = models; lowerOverrides = modelOverrides; lowerCapabilities = modelCapabilities; lower = { ...lower, models, modelOverrides, modelCapabilities }; }}
  /></LocaleProvider>);
  const openRowEditor = async (model: string) => {
    const button = Array.from(document.querySelectorAll<HTMLButtonElement>('.provider-model-row button[aria-haspopup="dialog"]')).find((item) => item.getAttribute("aria-label")?.endsWith(`: ${model}`));
    assert.ok(button, `row editor button for ${model}`);
    await act(async () => { button.click(); });
    for (let i = 0; i < 50 && !dialog(); i++) await new Promise((r) => setTimeout(r, 10));
    assert.ok(dialog(), "the lower-zone editor opens the model dialog");
    assert.ok(dialog()!.querySelector(".provider-model-dialog__id")?.textContent?.includes(model), `the dialog edits ${model}`);
  };
  await unmountAll();
  await act(async () => renderLower(lower));
  ok(document.querySelectorAll(".provider-model-row").length === 2, "lower entry: both rows render before editing");
  await openRowEditor("gpt-image-2");
  ok(outputState().text === false && outputState().image === true, "lower entry display: the image-only row opens with ONLY Image checked (r4 break-on-red)");
  ok(inputChip("Image")?.checked === false, "lower entry display: the input Image chip echoes the saved vision=false");
  const changesBeforeApply = lowerChanges;
  await submit();
  ok(lowerChanges === changesBeforeApply + 1 && lowerModels.length === 2 && lowerModels.includes("gpt-image-2"), "lower entry submit: one onChange, model list unchanged");
  const lowerStored = lowerOverrides.find((item) => item.model === "gpt-image-2");
  ok(lowerStored?.outputText === null && lowerStored?.outputImage === true && lowerStored?.outputAudio === null, "lower entry submit: the submitted override keeps outputText null + outputImage true");
  ok(lowerStored?.vision === false, "lower entry submit: the input vision override is untouched by output editing");
  ok(Array.isArray(lowerCapabilities) && lowerCapabilities.length === 0, "lower entry submit: the model capability descriptors are untouched by output editing");
  ok(dialog() === null, "lower entry: applying closes the dialog");
  await act(async () => renderLower(lower));
  ok(document.querySelectorAll(".provider-model-row").length === 2 && document.querySelector('[data-testid="row-output-image"]')?.textContent === "Output: image", "lower entry: the model list keeps both rows and the image-output badge");
  await act(async () => renderLower(lower)); // 换 key = 卸载后用 onChange 吐出的数据重新挂载
  await openRowEditor("gpt-image-2");
  ok(outputState().text === false && outputState().image === true, "lower entry reopen: the image-only row reopens with ONLY Image checked");
  ok(inputChip("Image")?.checked === false, "lower entry reopen: the input Image chip still echoes vision=false");
}

// ── 8. 上区入口 ProviderEditor（SettingsPanel.applyModelDetails）：同一条路径，同样三段断言 ──
{
  const upperBase: ProviderView = {
    name: "custom", kind: "openai", baseUrl: "https://example.com/v1", builtIn: false, added: true,
    models: ["gpt-image-2", "gpt-6"], default: "gpt-6", apiKeyEnv: "TEST_KEY", keySet: true, balanceUrl: "", modelsUrl: "",
    contextWindow: 1000000, reasoningProtocol: "", thinking: "", supportedEfforts: [], defaultEffort: "",
    modelCapabilities: [], visionModels: [], visionModelsConfigured: false, visionCapability: "configurable",
    modelOverrides: [{ model: "gpt-image-2", reasoningProtocol: "", supportedEfforts: [], defaultEffort: "", outputImage: true, vision: false }],
  };
  let savedUpper: ProviderView | undefined;
  // onSave 触发次数（见 saveOnce）：证明每次读到的都是这次保存的结果。
  let upperSaves = 0;
  let upperKey = 0;
  const renderUpper = (initial: ProviderView) => root.render(<LocaleProvider><ProviderEditor key={`upper-${upperKey++}`} initial={initial} kinds={["openai"]} busy={false} onCancel={() => undefined} onSave={async (p) => { savedUpper = p; upperSaves += 1; }} /></LocaleProvider>);
  const openUpperEditor = async (model: string) => {
    const row = Array.from(document.querySelectorAll(".provider-model-draft__option")).find((item) => item.textContent?.includes(model));
    assert.ok(row, `upper-zone row for ${model}`);
    await act(async () => { (row.querySelector("button") as HTMLButtonElement).click(); await new Promise((r) => setTimeout(r, 30)); });
    for (let i = 0; i < 50 && !dialog(); i++) await new Promise((r) => setTimeout(r, 10));
    assert.ok(dialog(), "the upper-zone editor opens the model dialog");
    assert.ok(dialog()!.querySelector(".provider-model-dialog__id")?.textContent?.includes(model), `the upper-zone dialog edits ${model}`);
  };
  const upperSave = () => document.querySelector<HTMLButtonElement>(".provider-editor-footer .btn--primary")!;
  // 点「保存」并返回这次点击是否恰好触发了一次 onSave（证明读到的是这次的结果）。
  const saveOnce = async () => { const before = upperSaves; await act(async () => upperSave().click()); return upperSaves - before === 1; };
  await unmountAll();
  await act(async () => renderUpper(upperBase));
  await openUpperEditor("gpt-image-2");
  ok(outputState().text === false && outputState().image === true, "upper entry display: the image-only row opens with ONLY Image checked (r4 break-on-red)");
  ok(inputChip("Image")?.checked === false, "upper entry display: the input Image chip echoes the saved vision=false");
  await submit();
  ok(upperSave().disabled === false, "upper entry: applying makes the connection saveable");
  ok(await saveOnce(), "upper entry: the connection save fires once");
  const upperSaved = savedUpper;
  assert.ok(upperSaved, "upper entry: the connection saved");
  const upperStored = upperSaved.modelOverrides?.find((item) => item.model === "gpt-image-2");
  ok(upperStored?.outputText === null && upperStored?.outputImage === true && upperStored?.outputAudio === null, "upper entry submit: the saved override keeps outputText null + outputImage true");
  ok(upperStored?.vision === false, "upper entry submit: the input vision override is untouched by output editing");
  ok(upperSaved.models.includes("gpt-image-2"), "upper entry: the saved model list keeps the image model");
  await act(async () => renderUpper(upperSaved)); // 换 key = 卸载后用已保存数据重新挂载
  await openUpperEditor("gpt-image-2");
  ok(outputState().text === false && outputState().image === true, "upper entry reopen: the saved image-only row reopens with ONLY Image checked");
  ok(inputChip("Image")?.checked === false, "upper entry reopen: the input Image chip still echoes vision=false");
  // 上区列表行的生图徽章不因本次修复改变（取消对话框后看行）。
  await act(async () => { dialog()!.dispatchEvent(new dom.window.Event("cancel", { cancelable: true })); });
  ok(document.querySelector('[data-testid="imagegen-row-badge"]')?.textContent === "Image gen", "upper entry: the saved picker row keeps its Image-gen badge");

  // 8b. 真实父组件里的智能填充 + 下区入口。ProviderEditor 同时挂着下区
  // ProviderModelsEditor，而它收到的 provider.modelOverrides 正是
  // mergeProviderModelContextWindows 的产物。既有夹具（含上面第 7 段）直接渲染
  // ProviderModelsEditor 并自行回灌 overrides，绕过了这一层；这里经真实父组件走
  // 「智能填充 → 下区行打开 → 保存 → 重载 → 重开」。
  const lowerRowButton = () => Array.from(document.querySelectorAll<HTMLButtonElement>('.provider-model-row button[aria-haspopup="dialog"]')).find((item) => item.getAttribute("aria-label")?.endsWith(": gpt-image-2"));
  const openLowerInParent = async () => {
    const button = lowerRowButton();
    assert.ok(button, "lower-zone row editor inside the real parent");
    await act(async () => { button.click(); });
    for (let i = 0; i < 50 && !dialog(); i++) await new Promise((r) => setTimeout(r, 10));
    assert.ok(dialog(), "the lower-zone editor opens the model dialog inside the real parent");
  };
  await act(async () => renderUpper({ ...upperBase, modelOverrides: [] }));
  const smartFill = document.querySelector<HTMLButtonElement>('[data-testid="smart-fill-button"]');
  assert.ok(smartFill, "smart-fill button inside the real parent");
  await act(async () => { smartFill.click(); });
  ok(document.querySelector('[data-testid="row-output-image"]')?.textContent === "Output: image", "smart fill (real parent): the image-output badge survives the parent's re-render (r4 break-on-red)");
  await openLowerInParent();
  ok(outputState().text === false && outputState().image === true, "smart fill → lower entry display: opens with ONLY Image checked (r4 break-on-red)");
  ok(dialog()!.textContent?.includes("Image-generation model"), "smart fill → the dialog shows the image-gen note instead of 未识别");
  await submit();
  ok(await saveOnce(), "smart fill → the connection save fires once");
  const smartSaved = savedUpper;
  assert.ok(smartSaved, "the connection saved after smart fill");
  const smartStored = smartSaved.modelOverrides?.find((item) => item.model === "gpt-image-2");
  ok(smartStored?.outputText === null && smartStored?.outputImage === true && smartStored?.outputAudio === null, "smart fill → save: the connection save keeps outputText null + outputImage true (r4 break-on-red)");
  ok(smartStored?.vision === null && smartStored?.audio === null, "smart fill → save: input capabilities stay undeclared (the suggestion only declares outputImage)");
  await act(async () => renderUpper(smartSaved));
  ok(document.querySelector('[data-testid="row-output-image"]')?.textContent === "Output: image", "smart fill → reload: the badge is still on the row after remounting with the saved data");
  await openLowerInParent();
  ok(outputState().text === false && outputState().image === true, "smart fill → reopen: the saved row reopens with ONLY Image checked");
}

await act(async () => { root.unmount(); });
dom.window.close();
process.stdout.write(`\n${passed} passed, ${failed} failed, ${passed + failed} total\n`);
if (failed > 0) process.exit(1);
