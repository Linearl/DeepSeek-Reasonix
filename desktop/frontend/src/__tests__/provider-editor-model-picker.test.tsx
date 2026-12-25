import { settingsOptionValues } from "./settingsSelectTestUtils";
// Run: tsx src/__tests__/provider-editor-model-picker.test.tsx

import { JSDOM } from "jsdom";

import { act } from "react";
import type { ProviderModelCapabilityView, ProviderModelOverrideView, ProviderView } from "../lib/types";
// tl1794：数据源一致性钉的直接读数侧——badge DOM 必须与这些助手同值。
import { audioInputModeForModel, audioInputModes, audioInputState } from "../lib/providerAudioInput";
import { modelCapabilityForModel } from "../lib/providerImageInput";
import { videoInputModeForModel, videoInputModes, videoInputState } from "../lib/providerVideoInput";

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

function flushPromises(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 0));
}

const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
globalThis.Node = dom.window.Node;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.Event = dom.window.Event;
globalThis.CustomEvent = dom.window.CustomEvent;
globalThis.KeyboardEvent = dom.window.KeyboardEvent;
globalThis.MouseEvent = dom.window.MouseEvent;
globalThis.localStorage = dom.window.localStorage;
globalThis.sessionStorage = dom.window.sessionStorage;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
window.scrollTo = () => {};
window.matchMedia = (() => ({matches: true, addEventListener(){}, removeEventListener(){}})) as any;
const { createRoot } = await import("react-dom/client");
const { LocaleProvider } = await import("../lib/i18n");
const { ProviderEditor, ProviderEditorModelPicker, providerSupportsServerWebSearch, providerSupportsServerWebSearchForView, providerVisionCapabilityForView } = await import("../components/SettingsPanel");
function editDisplayName() {
  const input = rootEl!.querySelector<HTMLInputElement>(".provider-name-input")!;
  Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, "value")!.set!.call(input, "Display label");
  input.dispatchEvent(new window.Event("input", { bubbles: true }));
}

function renderPicker(
  candidates: string[],
  options: {
    visionModels?: string[];
    visionModelsConfigured?: boolean;
    visionCapability?: "configurable" | "unsupported";
    modelCapabilities?: ProviderModelCapabilityView[];
    modelOverrides?: ProviderModelOverrideView[];
  } = {},
) {
  const {
    visionModels = [],
    visionModelsConfigured = false,
    visionCapability = "configurable",
    modelCapabilities = [],
    modelOverrides = [],
  } = options;
  return (
    <LocaleProvider>
      <ProviderEditorModelPicker
        candidates={candidates}
        selectedModels={[]}
        visionModels={visionModels}
        visionModelsConfigured={visionCapability === "unsupported"}
        modelCapabilities={modelCapabilities.length > 0 ? modelCapabilities : candidates.map(model => ({ model, state: visionModels.includes(model) ? "supported" : "unsupported" }))}
        modelOverrides={modelOverrides}
        contextWindows={{}}
        disabled={false}
        onToggleModel={() => undefined}
        onContextWindowChange={() => undefined}
        onSelectAll={() => undefined}
        onClear={() => undefined}
      />
    </LocaleProvider>
  );
}

console.log("\nprovider editor model picker");

const rootEl = document.getElementById("root");
if (!rootEl) throw new Error("missing root");
const root = createRoot(rootEl);

let threw = false;
try {
  await act(async () => {
    root.render(renderPicker([]));
    await flushPromises();
  });
  await act(async () => {
    root.render(renderPicker(["zen-v1", "zen-v1-pro"]));
    await flushPromises();
  });
} catch (error) {
  threw = true;
  process.stdout.write(`  ERROR ${String(error)}\n`);
}

ok(!threw, "model picker can render after async model fetch returns candidates");
ok(rootEl.textContent?.includes("zen-v1") === true, "model picker shows fetched custom provider models");

await act(async () => {
  root.render(renderPicker(["deepseek-v4-flash"], {
    modelCapabilities: [{
      model: "deepseek-v4-flash",
      inputModalities: ["text"],
      state: "unsupported",
      source: "adapter",
    }],
  }));
  await flushPromises();
});
ok(rootEl.querySelectorAll(".provider-model-draft__capabilities span").length === 0, "known text-only models omit redundant capability badges");
ok(rootEl.querySelectorAll('input[type="checkbox"]').length === 1, "text-only model card does not render a second image checkbox");
await act(async () => {
  root.render(renderPicker(["deepseek-v4-flash-vision-exp"], {
    visionModels: ["deepseek-v4-flash-vision-exp"],
    visionModelsConfigured: true,
  }));
  await flushPromises();
});
ok(rootEl.textContent?.includes("No image input") !== true, "pinned DeepSeek vision SKU does not show the text-only image label");
ok(rootEl.querySelectorAll('input[type="checkbox"]').length === 1, "pinned DeepSeek vision SKU does not render a configurable image checkbox");
await act(async () => {
  root.render(renderPicker(
    ["deepseek-v4-flash", "deepseek-v4-flash-vision-exp"],
    {
      modelCapabilities: [
        {
          model: "deepseek-v4-flash",
          inputModalities: ["text"],
          state: "unsupported",
          source: "adapter",
        },
        {
          model: "deepseek-v4-flash-vision-exp",
          inputModalities: ["text", "image"],
          state: "supported",
          source: "adapter",
        },
      ],
    },
  ));
  await flushPromises();
});
ok(rootEl.querySelectorAll('input[type="checkbox"]').length === 2, "model capabilities remain read-only rather than introducing image-input checkboxes");
ok(rootEl.textContent?.includes("No image input") !== true, "configurable DeepSeek models do not use the read-only image-unsupported label");
ok(providerSupportsServerWebSearch("responses", "https://api.deepseek.com"), "DeepSeek Responses exposes server-side web search");
ok(providerSupportsServerWebSearch("anthropic", "https://api.deepseek.com/anthropic"), "DeepSeek Anthropic exposes server-side web search");
ok(providerSupportsServerWebSearch("openai", "https://api.deepseek.com"), "DeepSeek Chat Completions exposes independent web search");
ok(providerSupportsServerWebSearch("openai", "https://api.deepseek.com/v1"), "versioned official Chat Completions supports independent search");
ok(!providerSupportsServerWebSearch("openai", "https://gateway.example/v1"), "custom Chat Completions is not assumed to support search");
ok(!providerSupportsServerWebSearch("responses", "https://relay.deepseek.com"), "DeepSeek-like subdomains do not inherit official defaults");
ok(!providerSupportsServerWebSearch("responses", "https://api.deepseek.com/anthropic"), "Responses rejects the Anthropic base path");
ok(!providerSupportsServerWebSearch("anthropic", "https://api.deepseek.com"), "Anthropic requires its documented base path");
ok(!providerSupportsServerWebSearch("responses", "http://api.deepseek.com"), "insecure DeepSeek URLs do not inherit official defaults");
ok(
  providerSupportsServerWebSearchForView({
    kind: "anthropic",
    baseUrl: "https://gateway.example/anthropic",
    serverWebSearchCapability: true,
  }),
  "backend verification can enable server-side web search for future curated endpoints",
);
ok(
  !providerSupportsServerWebSearchForView({
    kind: "anthropic",
    baseUrl: "https://api.deepseek.com/anthropic",
    serverWebSearchCapability: false,
  }),
  "backend capability overrides endpoint inference when explicitly unsupported",
);
ok(
  providerSupportsServerWebSearchForView({ kind: "anthropic", baseUrl: "https://api.deepseek.com/anthropic" }),
  "older backend payloads retain the exact DeepSeek endpoint fallback",
);
ok(
  !providerSupportsServerWebSearchForView({ kind: "anthropic", baseUrl: "https://gateway.example/anthropic" }),
  "older backend payloads do not infer support for arbitrary compatible endpoints",
);
ok(
  providerVisionCapabilityForView({ kind: "openai", baseUrl: "https://custom.example/v1", visionCapability: "unsupported" }) === "unsupported",
  "backend vision capability overrides frontend endpoint inference",
);
ok(
  providerVisionCapabilityForView({ kind: "openai", baseUrl: "https://api.deepseek.com" }) === "configurable",
  "official DeepSeek Settings uses the same image-input checkboxes as other providers",
);
ok(
  providerVisionCapabilityForView({ kind: "anthropic", baseUrl: "https://eu.deepseek.com/anthropic" }) === "configurable",
  "regional DeepSeek Settings also expose per-model image-input checkboxes",
);
ok(
  providerVisionCapabilityForView({ kind: "responses", baseUrl: "https://deepseek.com" }) === "configurable",
  "the DeepSeek apex does not inherit official vision restrictions",
);
ok(
  providerVisionCapabilityForView({ kind: "openai", baseUrl: "https://deepseek.com.example/v1" }) === "configurable",
  "lookalike domains with a DeepSeek prefix do not inherit official vision restrictions",
);
ok(
  providerVisionCapabilityForView({ kind: "openai", baseUrl: "https://api.deepseek.com.example/v1" }) === "configurable",
  "lookalike domains with an official-host prefix remain configurable",
);

const builtInProvider: ProviderView = {
  name: "deepseek",
  builtIn: true,
  added: true,
  kind: "openai",
  baseUrl: "https://api.deepseek.com",
  models: ["deepseek-chat"],
  visionModels: [],
  visionModelsConfigured: false,
  modelsUrl: "",
  default: "deepseek-chat",
  apiKeyEnv: "",
  keySet: false,
  balanceUrl: "",
  contextWindow: 128_000,
  reasoningProtocol: "deepseek",
  thinking: "",
  supportedEfforts: [],
  defaultEffort: "",
};

const deepSeekResponsesProvider: ProviderView = {
  ...builtInProvider,
  name: "deepseek-responses",
  builtIn: false,
  kind: "responses",
  models: ["deepseek-v4-flash"],
  default: "deepseek-v4-flash",
  webSearch: true,
  serverWebSearchCapability: true,
  modelCapabilities: [{
    model: "deepseek-v4-flash",
    inputModalities: ["text"],
    state: "unsupported",
    source: "adapter",
  }],
};

const longCatAnthropicProvider: ProviderView = {
  ...builtInProvider,
  name: "longcat-anthropic",
  builtIn: false,
  kind: "anthropic",
  baseUrl: "https://api.longcat.chat/anthropic",
  models: ["LongCat-2.0"],
  default: "LongCat-2.0",
  serverWebSearchCapability: false,
};

const backendUnsupportedCustomProvider: ProviderView = {
  ...builtInProvider,
  name: "deepseek-regional",
  builtIn: false,
  baseUrl: "https://eu.deepseek.com/v1",
  models: ["deepseek-v4-pro"],
  default: "deepseek-v4-pro",
  modelCapabilities: [
    { model: "deepseek-v4-pro", inputModalities: ["text"], state: "unsupported", source: "adapter" },
  ],
};

const legacyChatURLProvider: ProviderView = {
  ...backendUnsupportedCustomProvider,
  name: "legacy-chat-url",
  chatUrl: "https://legacy.example.com/chat/completions/",
};

const mismatchedDeepSeekProvider: ProviderView = {
  ...builtInProvider,
  name: "deepseek-anthropic",
  displayName: "Deepseek2",
  builtIn: false,
  presetId: "deepseek-anthropic",
  kind: "openai",
  baseUrl: "https://api.deepseek.com/anthropic/v1",
  requestUrl: "https://api.deepseek.com/anthropic/v1/chat/completions",
  catalog: {
    brandId: "deepseek", brandLabel: "DeepSeek", region: "global", product: "api", format: "anthropic", baseUrl: "https://api.deepseek.com/anthropic",
    protocols: {
      openai: { baseUrl: "https://api.deepseek.com/v1", source: "fixture", checkedOn: "2026-09-08" },
      responses: { baseUrl: "https://api.deepseek.com", source: "fixture", checkedOn: "2026-09-08" },
      anthropic: { baseUrl: "https://api.deepseek.com/anthropic", source: "fixture", checkedOn: "2026-09-08" },
    },
  },
};

function renderProviderEditor(initial?: ProviderView, onSave: (provider: ProviderView) => void | Promise<void> = () => undefined) {
  return (
    <LocaleProvider>
      <ProviderEditor
        key={initial?.name ?? "new-provider"}
        initial={initial}
        kinds={["openai"]}
        busy={false}
        onCancel={() => undefined}
        onSave={onSave}
      />
    </LocaleProvider>
  );
}

let editorThrew = false;
try {
  await act(async () => {
    root.render(renderProviderEditor(builtInProvider));
    await flushPromises();
  });
  await act(async () => {
    root.render(renderProviderEditor());
    await flushPromises();
  });
} catch (error) {
  editorThrew = true;
  process.stdout.write(`  ERROR ${String(error)}\n`);
}

ok(!editorThrew, "provider editor can switch from built-in to custom without changing hook order");
ok(rootEl.textContent?.includes("Chat Completions (/chat/completions)") === true, "provider editor renders the custom provider fields after the switch");
ok((await settingsOptionValues(rootEl.querySelector<HTMLButtonElement>('button[aria-label="Model capability mode"]')!)).includes("kimi-k3"), "custom provider editor exposes the explicit Kimi K3 reasoning protocol");
const providerUrlInput = rootEl.querySelector<HTMLInputElement>(".provider-url-input");
ok(rootEl.querySelectorAll('input[type="radio"]:not(.sr-only)').length === 0, "custom provider editor exposes only one API address input");
ok(providerUrlInput?.value === "", "new custom providers start with an empty exact request address");
const providerUrlLabel = Array.from(rootEl.querySelectorAll<HTMLLabelElement>("label")).find(
  (label) => label.htmlFor === providerUrlInput?.id,
);
ok(Boolean(providerUrlLabel) && providerUrlInput?.getAttribute("aria-describedby") !== null, "provider URL input has a programmatic label and description");
ok(rootEl.textContent?.includes("uses it unchanged") === true, "provider URL helper explains exact request behavior");
ok(rootEl.querySelector<HTMLInputElement>('input[placeholder="e.g. my-proxy"]')?.disabled !== true, "new custom provider name stays editable");
ok(rootEl.querySelector<HTMLInputElement>('input[placeholder="e.g. my-proxy"]')?.nextElementSibling?.classList.contains("mem-hint") !== true, "new custom provider editor omits the rename hint");

await act(async () => {
  root.render(<div />);
  await flushPromises();
});
await act(async () => {
  root.render(renderProviderEditor(deepSeekResponsesProvider));
  await flushPromises();
});
const webSearchSwitch = rootEl.querySelector<HTMLInputElement>('.provider-capabilities input[role="switch"]');
ok(rootEl.textContent?.includes("Server-side web search") === true, "DeepSeek Responses editor separates service capabilities from model selection");
ok(webSearchSwitch?.checked === true, "curated DeepSeek Responses capability is enabled in the editor");
ok(rootEl.querySelectorAll('.provider-model-draft__option input[type="checkbox"]').length === 1, "DeepSeek Responses exposes one model-selection checkbox");
// a05ecf898(model image capabilities explicit,2026-09-05)+fork 5c048217b(去 SKU 硬表)
// 后,图像输入不再是只读标签而是 ModelImageInputControl 三态控件:metadata 判
// unsupported → 状态行如实显示「No image input」,但档位仍可手动开(用户覆写决定)。
// 原钉「不出现只读 image-unsupported 标签」的意图(配置性不丢失)改钉控件三形态。
const deepseekImageMode = rootEl.querySelector<HTMLInputElement>('input[type="radio"][value="on"][name]:not(.sr-only), .provider-image-input input[value="on"]');
ok(Boolean(rootEl.querySelector('.provider-image-input')), "DeepSeek Responses editor renders the image-input tri-state control");
ok(deepseekImageMode?.disabled === false, "DeepSeek Responses image input stays user-decidable despite unsupported metadata");
ok(rootEl.textContent?.includes("No image input") === true, "unsupported metadata is reported honestly in the status line");

await act(async () => {
  root.render(renderProviderEditor(longCatAnthropicProvider));
  await flushPromises();
});
ok(rootEl.textContent?.includes("Server-side web search") === false, "unverified LongCat Anthropic endpoint hides server-side web search");
ok(rootEl.querySelector<HTMLInputElement>('.provider-capabilities input[role="switch"]') === null, "unverified LongCat endpoint exposes no recommended web-search switch");

await act(async () => {
  root.render(renderProviderEditor(backendUnsupportedCustomProvider));
  await flushPromises();
});
ok(
  rootEl.querySelectorAll(".provider-model-draft__capabilities span").length === 0,
  "backend text-only metadata omits image badges outside the legacy endpoint heuristic",
);
const displayedRequestURL = (input: HTMLInputElement | null) =>
  input?.value;
const customProviderUrlInput = rootEl.querySelector<HTMLInputElement>(".provider-url-input");
// 地址模式选择器退场的保证仍在:可见 radio 数为 0。sr-only radio 现归属
// ModelImageInputControl 的三态 radiogroup(a05ecf898),不是地址模式选择器,
// 故改钉可见 radio(排除 sr-only)并正向钉控件自身的 radiogroup 存在。
ok(rootEl.querySelectorAll('input[type="radio"]:not(.sr-only)').length === 0, "existing custom providers no longer expose a visible address mode selector");
ok(Boolean(rootEl.querySelector('.provider-image-input [role="radiogroup"]')), "the only radios are the image-input mode group");
ok(customProviderUrlInput?.value === "https://eu.deepseek.com/v1/chat/completions", "legacy base-only providers display their previously effective request URL");
ok(rootEl.querySelector<HTMLInputElement>(".provider-name-input")?.disabled === false, "existing connection display name remains editable");
ok(rootEl.querySelector("code")?.textContent === backendUnsupportedCustomProvider.name, "stable provider identity remains separate from display name");

let migratedProvider: ProviderView | undefined;
await act(async () => {
  root.render(renderProviderEditor(legacyChatURLProvider, (provider) => {
    migratedProvider = provider;
  }));
  await flushPromises();
});
const legacyProviderUrlInput = rootEl.querySelector<HTMLInputElement>(".provider-url-input");
ok( displayedRequestURL(legacyProviderUrlInput) === "https://legacy.example.com/chat/completions", "legacy OpenAI chat URLs display their historically normalized effective endpoint");
const saveButton = Array.from(rootEl.querySelectorAll<HTMLButtonElement>("button")).find(
  (button) => button.textContent?.trim() === "Save changes",
);
await act(async () => editDisplayName());
await act(async () => {
  saveButton?.click();
  await flushPromises();
});
ok(migratedProvider?.requestUrl === "https://legacy.example.com/chat/completions" && migratedProvider?.baseUrl === legacyChatURLProvider.baseUrl, "saving migrates the legacy effective address without rewriting its baseUrl");
ok(migratedProvider?.chatUrl === migratedProvider?.requestUrl, "saving mirrors the normalized legacy OpenAI endpoint for previous releases");

let exactProvider: ProviderView | undefined;
await act(async () => {
  root.render(renderProviderEditor({
    ...legacyChatURLProvider,
    name: "exact-request-url",
    requestUrl: "https://exact.example.com/custom/?token=1",
  }, (provider) => {
    exactProvider = provider;
  }));
  await flushPromises();
});
const exactSaveButton = Array.from(rootEl.querySelectorAll<HTMLButtonElement>("button")).find(
  (button) => button.textContent?.trim() === "Save changes",
);
await act(async () => editDisplayName());
await act(async () => {
  exactSaveButton?.click();
  await flushPromises();
});
ok(exactProvider?.requestUrl === "https://exact.example.com/custom/?token=1" && exactProvider?.baseUrl === legacyChatURLProvider.baseUrl, "saving preserves an explicit requestUrl and independent baseUrl exactly");
ok(exactProvider?.chatUrl === exactProvider?.requestUrl, "saving mirrors the exact OpenAI request URL for previous releases");

await act(async () => {
  root.render(renderProviderEditor(mismatchedDeepSeekProvider));
  await flushPromises();
});
const mismatchAlert = rootEl.querySelector<HTMLElement>('[role="alert"]');
const mismatchSave = Array.from(rootEl.querySelectorAll<HTMLButtonElement>("button")).find((button) => button.textContent?.trim() === "Save changes");
const useRecommended = Array.from(rootEl.querySelectorAll<HTMLButtonElement>("button")).find((button) => button.textContent?.trim() === "Apply" && button.title === "https://api.deepseek.com/v1/chat/completions");
ok(mismatchAlert?.textContent?.includes("does not match") === true && mismatchSave?.disabled === true, "protocol mismatch is a blocking editor error");
await act(async () => { useRecommended?.click(); await flushPromises(); });
ok(rootEl.querySelector<HTMLInputElement>(".provider-url-input")?.value === "https://api.deepseek.com/v1/chat/completions", "recommended action applies the catalog request URL");
ok(rootEl.querySelector<HTMLElement>('[role="alert"]') === null, "recommended route clears the mismatch gate");

await act(async () => {
  root.render(renderProviderEditor({ ...legacyChatURLProvider, name: "save-failure" }, () => { throw new Error("storage unavailable"); }));
  await flushPromises();
});
const failedSaveButton = Array.from(rootEl.querySelectorAll<HTMLButtonElement>("button")).find((button) => button.textContent?.trim() === "Save changes");
await act(async () => editDisplayName());
await act(async () => { failedSaveButton?.click(); await flushPromises(); });
ok(rootEl.textContent?.includes("storage unavailable") === true, "save errors remain visible in the provider form");
ok(rootEl.querySelector<HTMLInputElement>(".provider-url-input")?.value === "https://legacy.example.com/chat/completions" && rootEl.querySelector(".provider-model-draft__option") !== null, "failed save retains connection and model drafts");

// ---- tl1794：视频/音频输入行 badge（与附件链门控同源）----
// 数据源钉：badge 读数 = videoInputState/audioInputState(override 模式, 探测
// 能力视图) —— 与模型弹窗勾选、后端 resolver(mergeModalityOverride +
// stripModality → Video/AudioInputEnabled) 同一判定链，不另起能力字段。
const overrideBase = { reasoningProtocol: "", supportedEfforts: [], defaultEffort: "" } as const;
const badgeTexts = () =>
  Array.from(rootEl.querySelectorAll(".provider-model-draft__capabilities span")).map((span) => span.textContent?.trim());

// 探测能力含 video（auto 档跟随探测）→ badge 出现；音频未声明 → 不出现。
await act(async () => {
  root.render(renderPicker(["m-detect"], {
    modelCapabilities: [{ model: "m-detect", inputModalities: ["text", "video"], state: "supported", source: "adapter" }],
  }));
  await flushPromises();
});
ok(badgeTexts().includes("Video input"), "detected video modality renders the video-input row badge");
ok(!badgeTexts().includes("Audio input"), "absent audio modality renders no audio-input badge");

// 勾选语义（override video=true，探测无 video）→ badge 出现：用户覆写优先。
await act(async () => {
  root.render(renderPicker(["m-ovr"], {
    modelCapabilities: [{ model: "m-ovr", inputModalities: ["text"], state: "unsupported", source: "adapter" }],
    modelOverrides: [{ ...overrideBase, model: "m-ovr", video: true }],
  }));
  await flushPromises();
});
ok(badgeTexts().includes("Video input"), "video=true override renders the video-input badge (dialog check-in flows to the row)");

// 取消语义（override video=false，探测仍声明 video）→ badge 消失。
await act(async () => {
  root.render(renderPicker(["m-off"], {
    modelCapabilities: [{ model: "m-off", inputModalities: ["text", "video"], state: "supported", source: "adapter" }],
    modelOverrides: [{ ...overrideBase, model: "m-off", video: false }],
  }));
  await flushPromises();
});
ok(!badgeTexts().includes("Video input"), "video=false override removes the video-input badge (dialog uncheck flows to the row)");

// 协议硬门（Anthropic 黑名单 videoInputEnableAllowed=false）压过 override
// ——与后端 resolver stripModality 同一裁决：覆写不得越过协议门。
await act(async () => {
  root.render(renderPicker(["m-blocked"], {
    modelCapabilities: [{ model: "m-blocked", inputModalities: ["text", "video"], state: "supported", source: "adapter", videoInputEnableAllowed: false }],
    modelOverrides: [{ ...overrideBase, model: "m-blocked", video: true }],
  }));
  await flushPromises();
});
ok(!badgeTexts().includes("Video input"), "protocol blacklist suppresses the video badge even with a video=true override");

// 音频对称：勾选出现、取消消失。
await act(async () => {
  root.render(renderPicker(["m-audio"], {
    modelCapabilities: [{ model: "m-audio", inputModalities: ["text"], state: "unsupported", source: "adapter" }],
    modelOverrides: [{ ...overrideBase, model: "m-audio", audio: true }],
  }));
  await flushPromises();
});
ok(badgeTexts().includes("Audio input"), "audio=true override renders the audio-input badge (task 1008 surface)");
await act(async () => {
  root.render(renderPicker(["m-audio"], {
    modelCapabilities: [{ model: "m-audio", inputModalities: ["text", "audio"], state: "supported", source: "adapter" }],
    modelOverrides: [{ ...overrideBase, model: "m-audio", audio: false }],
  }));
  await flushPromises();
});
ok(!badgeTexts().includes("Audio input"), "audio=false override removes the audio-input badge");

// 图片零回退 + 多模态并存：同一行 image/video/audio 三 badge 同列。
await act(async () => {
  root.render(renderPicker(["m-all"], {
    modelCapabilities: [{ model: "m-all", inputModalities: ["text", "image", "video", "audio"], state: "supported", source: "adapter" }],
  }));
  await flushPromises();
});
const allBadges = badgeTexts();
ok(allBadges.includes("Image input"), "image-input badge keeps rendering alongside the new modalities");
ok(allBadges.includes("Video input") && allBadges.includes("Audio input"), "image, video and audio badges render together on one row");

// 数据源一致性钉：行 badge 的出现与否 ⇔ 同一 fixture 上
// videoInputState/audioInputState === "supported"（badge 不另起读数）。
const consistencyCases: Array<{
  model: string;
  capabilities: ProviderModelCapabilityView[];
  overrides: ProviderModelOverrideView[];
}> = [
  {
    model: "m-detect",
    capabilities: [{ model: "m-detect", inputModalities: ["text", "video"], state: "supported", source: "adapter" }],
    overrides: [],
  },
  {
    model: "m-ovr",
    capabilities: [{ model: "m-ovr", inputModalities: ["text"], state: "unsupported", source: "adapter" }],
    overrides: [{ ...overrideBase, model: "m-ovr", video: true }],
  },
  {
    model: "m-off",
    capabilities: [{ model: "m-off", inputModalities: ["text", "video"], state: "supported", source: "adapter" }],
    overrides: [{ ...overrideBase, model: "m-off", video: false }],
  },
  {
    model: "m-blocked",
    capabilities: [{ model: "m-blocked", inputModalities: ["text", "video"], state: "supported", source: "adapter", videoInputEnableAllowed: false }],
    overrides: [{ ...overrideBase, model: "m-blocked", video: true }],
  },
  {
    model: "m-audio",
    capabilities: [{ model: "m-audio", inputModalities: ["text"], state: "unsupported", source: "adapter" }],
    overrides: [{ ...overrideBase, model: "m-audio", audio: true }],
  },
];
for (const testCase of consistencyCases) {
  await act(async () => {
    root.render(renderPicker([testCase.model], {
      modelCapabilities: testCase.capabilities,
      modelOverrides: testCase.overrides,
    }));
    await flushPromises();
  });
  const meta = modelCapabilityForModel(testCase.capabilities, testCase.model);
  const resolvedVideo = videoInputState(videoInputModeForModel(videoInputModes(testCase.overrides), testCase.model), meta);
  const resolvedAudio = audioInputState(audioInputModeForModel(audioInputModes(testCase.overrides), testCase.model), meta);
  const domVideo = badgeTexts().includes("Video input");
  const domAudio = badgeTexts().includes("Audio input");
  ok(
    domVideo === (resolvedVideo === "supported") && domAudio === (resolvedAudio === "supported"),
    `badge DOM matches the shared resolved-state helpers for ${testCase.model}`,
  );
}

await act(async () => {
  root.unmount();
});
dom.window.close();

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
