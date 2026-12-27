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
const { ProviderEditorModelPicker: Picker } = await import("../components/SettingsPanel");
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
const renderDialog = (initial?: ModelDetailsDraft) => root.render(<LocaleProvider>
  <ProviderModelDialog
    candidates={["gpt-image-2"]} contextDefault={undefined} highSpeedSwitchOn={false} busy={false}
    initial={initial}
    onClose={() => undefined}
    onApply={(value) => { draft = value; }}
  />
</LocaleProvider>);
const dialog = () => document.querySelector("dialog");
const submit = async () => act(async () => { dialog()!.querySelector("form")!.dispatchEvent(new dom.window.Event("submit", { bubbles: true, cancelable: true })); });
const openDialog = async (initial?: Record<string, unknown>) => {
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

await openDialog({ model: "gpt-image-2", contextWindow: "", maxOutputTokens: 0, vision: null, audio: null, video: null, highSpeed: false, efforts: [], textOut: null, imageOut: true, audioOut: null });
ok(dialog()!.textContent?.includes("Image-generation model"), "declared image model gets the neutral image-gen note instead of 未识别");
const outImageChecked = outputChip("Image");
ok(outImageChecked?.checked === true, "declared state round-trips into the dialog");
await act(async () => { outImageChecked?.click(); });
await submit();
ok(draft?.imageOut === false, "unchecking persists as explicit false (not a silent reset)");

await act(async () => { root.unmount(); });
dom.window.close();
process.stdout.write(`\n${passed} passed, ${failed} failed, ${passed + failed} total\n`);
if (failed > 0) process.exit(1);
