// Run: tsx src/__tests__/tl1990-provider-label-search.test.tsx
// tl1990: the model switcher search must also match the CONNECTION display
// name tier (providerLabel, e.g. "GLM CP1", "MiMo TP") — the group headers
// show that tier, so searching by the visible connection name used to report
// "no matching models". Fixtures deliberately keep the acceptance keywords
// ("cp1", the phrase "mimo tp") OUT of the provider id / model id tiers, so
// the keyword can only pass via providerLabel: a regression here turns this
// file red (破坏即红).

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { ModelSwitcher } from "../components/ModelSwitcher";
import { LocaleProvider } from "../lib/i18n";
import type { ModelInfo } from "../lib/types";

class TestResizeObserver {
  observe() {}
  disconnect() {}
}

const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
globalThis.Event = dom.window.Event;
globalThis.KeyboardEvent = dom.window.KeyboardEvent;
globalThis.MouseEvent = dom.window.MouseEvent;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.Node = dom.window.Node;
globalThis.ResizeObserver = TestResizeObserver as unknown as typeof ResizeObserver;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
Object.defineProperty(dom.window.HTMLElement.prototype, "attachEvent", { configurable: true, value: () => {} });
Object.defineProperty(dom.window.HTMLElement.prototype, "detachEvent", { configurable: true, value: () => {} });
Object.defineProperty(window, "matchMedia", {
  configurable: true,
  value: () => ({
    matches: true,
    media: "(prefers-reduced-motion: reduce)",
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  }),
});

const catalog: ModelInfo[] = [
  // provider id "opencode-go" and model ids avoid the "cp1" substring on
  // purpose: searching "cp1" can only succeed via providerLabel "GLM CP1".
  { ref: "opencode-go/glm-5.2", provider: "opencode-go", providerLabel: "GLM CP1", model: "glm-5.2", current: true },
  { ref: "opencode-go/glm-5.2-air", provider: "opencode-go", providerLabel: "GLM CP1", model: "glm-5.2-air", current: false },
  // provider id keeps the plan tier ("mimo-token-plan"), so the two-word
  // phrase "mimo tp" exists ONLY in providerLabel "MiMo TP".
  { ref: "mimo-token-plan/mimo-v5", provider: "mimo-token-plan", providerLabel: "MiMo TP", model: "mimo-v5", current: false },
  { ref: "deepseek/deepseek-v4", provider: "deepseek", providerLabel: "DeepSeek Official", model: "deepseek-v4", displayName: "DeepSeek V4 Chat", current: false },
];

(window as unknown as { go: { main: { App: Record<string, unknown> } } }).go = {
  main: {
    App: {
      ModelsForTab: async () => catalog,
    },
  },
};

const root = createRoot(document.getElementById("root")!);
await act(async () => {
  root.render(
    <LocaleProvider>
      <ModelSwitcher label="opencode-go/glm-5.2" tabId="tab-tl1990" onPick={() => true} />
    </LocaleProvider>,
  );
});
await act(async () => {
  (document.querySelector(".modelsw__trigger") as HTMLButtonElement).click();
  await new Promise((resolve) => setTimeout(resolve, 0));
});

const searchInput = () => document.querySelector<HTMLInputElement>(".modelsw__search-input");
if (!searchInput()) throw new Error("search input did not render");

// tl1456 harness note: react-dom loads before the JSDOM install here, so React
// falls back to keyup-driven change detection — native setter + input event +
// trailing keyup is what actually reaches onChange.
const setQuery = async (value: string) => {
  await act(async () => {
    const input = searchInput()!;
    input.focus();
    const setter = Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value")!.set!;
    setter.call(input, value);
    input.dispatchEvent(new Event("input", { bubbles: true }));
    input.dispatchEvent(new KeyboardEvent("keyup", { key: "Process", bubbles: true }));
    await new Promise((resolve) => setTimeout(resolve, 0));
  });
};

const optionTexts = () =>
  Array.from(document.querySelectorAll<HTMLElement>("[role='option']")).map((item) => item.textContent?.trim() ?? "");
const groupLabels = () =>
  Array.from(document.querySelectorAll<HTMLElement>(".modelsw__group-label")).map((item) => item.textContent?.trim() ?? "");

// Full catalog first (no keyword): sanity-check the fixture layout.
const all = optionTexts();
if (all.join("|") !== "glm-5.2|glm-5.2-air|mimo-v5|DeepSeek V4 Chat") {
  throw new Error(`fixture catalog did not render as expected: ${all.join("|")}`);
}

// Acceptance 1a: keyword "cp1" (and uppercase "CP1") lists every model under
// the "GLM CP1" connection — only possible via providerLabel.
for (const keyword of ["cp1", "CP1"]) {
  await setQuery(keyword);
  const options = optionTexts();
  if (options.join("|") !== "glm-5.2|glm-5.2-air") {
    throw new Error(`search "${keyword}" did not list all GLM CP1 models: ${options.join("|")}`);
  }
  if (groupLabels().join("|") !== "GLM CP1") {
    throw new Error(`search "${keyword}" group header mismatch: ${groupLabels().join("|")}`);
  }
}
await setQuery("");

// Acceptance 1b: keyword "MiMo" lists the MiMo TP model.
await setQuery("MiMo");
const mimoOptions = optionTexts();
if (mimoOptions.join("|") !== "mimo-v5") {
  throw new Error(`search "MiMo" did not list the MiMo TP model: ${mimoOptions.join("|")}`);
}
if (groupLabels().join("|") !== "MiMo TP") {
  throw new Error(`search "MiMo" group header mismatch: ${groupLabels().join("|")}`);
}
await setQuery("");

// Acceptance 3 (破坏即红): the providerLabel tier is case/space-insensitive —
// the phrase "mimo tp" only exists in providerLabel "MiMo TP", so both
// keyword casings must match through the same toLowerCase pipeline.
for (const keyword of ["mimo tp", "MIMO TP", "MiMo TP"]) {
  await setQuery(keyword);
  const options = optionTexts();
  if (options.join("|") !== "mimo-v5") {
    throw new Error(`providerLabel phrase search "${keyword}" failed: ${options.join("|")}`);
  }
}
await setQuery("");

// Acceptance 2: legacy tiers keep matching — model id, displayName, provider id.
await setQuery("glm-5.2-air");
if (optionTexts().join("|") !== "glm-5.2-air") {
  throw new Error(`model id search regressed: ${optionTexts().join("|")}`);
}
await setQuery("DeepSeek V4 Chat");
if (optionTexts().join("|") !== "DeepSeek V4 Chat") {
  throw new Error(`displayName search regressed: ${optionTexts().join("|")}`);
}
await setQuery("deepseek");
if (optionTexts().join("|") !== "DeepSeek V4 Chat") {
  throw new Error(`provider id search regressed: ${optionTexts().join("|")}`);
}
await setQuery("");

// Empty-state copy is unchanged: a keyword that matches nothing (no tier
// contains it) still renders the existing modelSwitcher.noMatches text.
await setQuery("zzz-no-hit");
const empty = document.querySelector<HTMLElement>(".modelsw__empty")?.textContent?.trim();
if (!empty || !empty.includes("没有匹配的模型") && !empty.includes("No matching models")) {
  throw new Error(`no-matches copy changed unexpectedly: ${empty ?? "missing"}`);
}
await setQuery("");

await act(async () => root.unmount());
console.log("tl1990 providerLabel search: PASS");
