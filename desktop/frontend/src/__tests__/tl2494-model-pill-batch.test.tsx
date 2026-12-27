// tl2494 acceptance (DOM level): pill switches + scope-aware batch actions.
//   A. locale parity — the four new keys exist in en/zh/zh-TW with equal key sets;
//   B. editor picker — 60-model pill rows: role=switch, stable accessible name,
//      click-once toggles exactly once (dual: one click must not write twice),
//      focusable; filtered batch actions pass exactly the matched scope,
//      debounce/deferred settling disables the cluster, zero matches disable;
//   C. draft picker — invert present, pill rows, filtered scope;
//   D. discovery dialog — append-only: invert/select/clear stage only
//      un-added candidates, already-added rows stay locked and never join the
//      pending set (dual: invert touching locked rows), repeated IDs add once;
//   E. provider group toggle — the connection row rides role=switch, toggling
//      writes provider_toggle per member (disable then re-enable restores).
//
// Run: node scripts/tsx-test.mjs src/__tests__/tl2494-model-pill-batch.test.tsx

import { JSDOM } from "jsdom";
import { act } from "react";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { en, type DictKey } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";
import type { ProviderModelCapabilityView, ProviderView, SettingsView } from "../lib/types";

const dom = new JSDOM('<!doctype html><div id="workspace"><button id="opener">Settings</button></div><div id="root"></div>', { url: "http://localhost", pretendToBeVisual: true });
Object.assign(globalThis, {
  window: dom.window, document: dom.window.document, localStorage: dom.window.localStorage,
  sessionStorage: dom.window.sessionStorage, Node: dom.window.Node, HTMLElement: dom.window.HTMLElement,
  Event: dom.window.Event, KeyboardEvent: dom.window.KeyboardEvent, MouseEvent: dom.window.MouseEvent, CustomEvent: dom.window.CustomEvent,
  requestAnimationFrame: dom.window.requestAnimationFrame.bind(dom.window),
  cancelAnimationFrame: dom.window.cancelAnimationFrame.bind(dom.window),
  IS_REACT_ACT_ENVIRONMENT: true,
});
(window as unknown as { matchMedia: unknown }).matchMedia = () => ({ matches: true, addEventListener() {}, removeEventListener() {} });
(window as unknown as { scrollTo: unknown }).scrollTo = () => {};
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
window.HTMLDialogElement.prototype.showModal = function () { this.setAttribute("open", ""); this.querySelector("input")?.focus(); };

const { createRoot } = await import("react-dom/client");
const { LocaleProvider } = await import("../lib/i18n");
const { ProviderEditorModelPicker, SettingsPanel } = await import("../components/SettingsPanel");
const { ProviderModelDraftPicker } = await import("../components/ProviderModelDraftPicker");
const { ProviderModelsEditor } = await import("../components/ProviderModelsEditor");
// 弹窗为 lazy import——预先加载，避免 act() 期间 Suspense 悬挂。
await import("../components/ProviderModelDialog");
const root = createRoot(document.getElementById("root")!);

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
const flush = async () => { for (let i = 0; i < 4; i++) await act(async () => { await sleep(0); }); };
const setInput = async (input: HTMLInputElement, value: string) => {
  await act(async () => {
    Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value")!.set!.call(input, value);
    input.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
  });
};
const batchButtons = () => Array.from(document.querySelectorAll<HTMLButtonElement>(".provider-model-batch button"));
const batchButton = (label: string) => {
  const button = batchButtons().find((item) => item.textContent?.trim() === label);
  assert.ok(button, `batch button "${label}" rendered`);
  return button!;
};

// ── A. locale parity（三语键互等） ──────────────────────────────────────────
{
  const enKeys = Object.keys(en).sort();
  assert.deepEqual(Object.keys(zh).sort(), enKeys, "zh key set mirrors en exactly");
  assert.deepEqual(Object.keys(zhTW).sort(), enKeys, "zh-TW key set mirrors en exactly");
  const keys: DictKey[] = ["settings.invertModelSelection", "settings.invertMatchedModels", "settings.modelSelectionMatched", "settings.modelEnabledToggle"];
  for (const key of keys) {
    assert.ok(en[key] && zh[key] && zhTW[key], `${key} present in all three locales`);
  }
  assert.equal(en["settings.invertMatchedModels"], "Invert matched");
  assert.equal(zh["settings.invertMatchedModels"], "反选匹配项");
  console.log("PASS A: locale parity for the four tl2494 keys (en/zh/zh-TW key sets equal)");
}

// ── B. editor picker：60 模型药丸行 + 筛选匹配批量 ─────────────────────────
{
  const candidates = Array.from({ length: 60 }, (_, i) => `model-${String(i + 1).padStart(2, "0")}`);
  // 8 个候选名含 "vision"，其中 2 个已入选。
  const visionModels = Array.from({ length: 8 }, (_, i) => `vision-model-${i + 1}`);
  const all = [...candidates, ...visionModels];
  let toggles = 0;
  let invertScope: string[] | null = null;
  let selectAllScope: string[] | null = null;
  let clearScope: string[] | null = null;
  const renderPicker = (selectedModels: string[]) => {
    toggles = 0; invertScope = null; selectAllScope = null; clearScope = null;
    return (
      <LocaleProvider>
        <ProviderEditorModelPicker
          providerName="prov"
          candidates={all}
          selectedModels={selectedModels}
          visionModels={[]}
          visionModelsConfigured={false}
          modelCapabilities={[]}
          contextWindows={{}}
          disabled={false}
          onToggleModel={() => { toggles += 1; }}
          onSelectAll={(scope) => { selectAllScope = scope; }}
          onClear={(scope) => { clearScope = scope; }}
          onInvert={(scope) => { invertScope = scope; }}
        />
      </LocaleProvider>
    );
  };
  await act(async () => { root.render(renderPicker(["vision-model-1", "vision-model-2"])); });
  await flush();

  // 药丸行 DOM：role=switch + 类面 + 稳定可访问名（模型 ID）。
  const rows = document.querySelectorAll<HTMLElement>(".provider-model-draft__option");
  assert.equal(rows.length, 68, "all 68 candidates render");
  const pill = rows[0].querySelector<HTMLInputElement>("input[role='switch']");
  assert.ok(pill, "row enablement renders as a role=switch pill");
  assert.equal(pill!.className, "provider-capability-row__switch", "pill rides the shared tl2493 switch face");
  assert.equal(pill!.getAttribute("aria-label"), "Enable model-01", "stable accessible name from the model ID");
  assert.equal(pill!.type, "checkbox", "native input preserved");

  // 对偶「点一次写两次」：点药丸一次 → 恰好一次 toggle；点行内模型名一次 → 恰好一次。
  await act(async () => { pill!.click(); });
  assert.equal(toggles, 1, "dual: one pill click toggles exactly once");
  await act(async () => { (rows[1].querySelector("span") as HTMLSpanElement).click(); });
  assert.equal(toggles, 2, "clicking the model name forwards exactly one toggle (no double write)");
  pill!.focus();
  assert.equal(document.activeElement, pill, "pill is keyboard-focusable (Space toggles the native checkbox)");

  // 筛选匹配 8：防抖未定期间批量禁用；稳定后反选=匹配 8 项。
  const search = document.querySelector<HTMLInputElement>(".provider-model-draft__search")!;
  await setInput(search, "vision");
  const pendingButtons = batchButtons();
  assert.ok(pendingButtons.every((button) => button.disabled), "batch actions disabled while the search debounce is settling");
  await act(async () => { await sleep(220); });
  const settledButtons = batchButtons();
  assert.ok(settledButtons.every((button) => !button.disabled), "batch actions enable once the matched list settles");
  assert.ok(document.querySelector(".provider-model-batch__matched")!.textContent!.includes("8"), "matched count shows 8");
  assert.equal(batchButton("Invert matched").textContent?.trim(), "Invert matched", "filtered invert advertises the matched scope");
  await act(async () => { batchButton("Invert matched").click(); });
  assert.deepEqual(invertScope, visionModels, "filtered invert passes exactly the 8 matched models");

  // 反选两倍经同一 scope 回到原集合（DOM 面上的恒等钉）。
  await act(async () => { batchButton("Invert matched").click(); });
  assert.deepEqual(invertScope, visionModels, "double invert acts on the same matched scope");

  // 清空匹配项：scope 只含匹配，隐藏选中不受影响（对偶：隐藏项被清空）。
  await act(async () => { batchButton("Clear").click(); });
  assert.deepEqual(clearScope, visionModels, "filtered clear passes only the matched scope");

  // 零匹配：批量禁用。
  await setInput(search, "no-such-model-xyz");
  await act(async () => { await sleep(220); });
  assert.ok(batchButtons().every((button) => button.disabled), "zero matches disable every batch action");

  // 清空搜索 → 无筛选文案与全列表 scope。
  await setInput(search, "");
  await act(async () => { await sleep(220); });
  assert.equal(batchButtons().find((button) => button.textContent?.trim() === "Invert")?.textContent?.trim(), "Invert", "unfiltered invert label returns to plain invert");
  await act(async () => { batchButton("Select all").click(); });
  assert.equal(selectAllScope!.length, 68, "unfiltered select-all covers the full list");

  await act(async () => { root.render(<div />); });
  await flush();
  console.log("PASS B: editor picker pill rows, click-once dual, filtered scope and pending disable");
}

// ── C. 刷新草稿选择器：反选在位 + 药丸行 + 筛选 scope ──────────────────────
{
  const candidates = Array.from({ length: 60 }, (_, i) => `draft-${String(i + 1).padStart(2, "0")}`);
  const draft = {
    providerName: "prov",
    candidates,
    selected: candidates.slice(0, 57),
    visionModels: [],
    visionModelsConfigured: false,
    modelCapabilities: [],
    highSpeedModels: [],
  };
  let invertScope: string[] | null = null;
  await act(async () => {
    root.render(
      <LocaleProvider>
        <ProviderModelDraftPicker
          draft={draft}
          busy={false}
          fetching={false}
          onToggle={() => undefined}
          onSelectAll={() => undefined}
          onClear={() => undefined}
          onInvert={(scope) => { invertScope = scope; }}
          onCancel={() => undefined}
          onSave={() => undefined}
        />
      </LocaleProvider>,
    );
  });
  await flush();
  const pill = document.querySelector<HTMLInputElement>(".provider-model-draft__option input[role='switch']");
  assert.ok(pill, "draft rows render the pill switch");
  assert.equal(pill!.getAttribute("aria-label"), "Enable draft-01", "draft pill carries the stable accessible name");
  const invert = batchButton("Invert");
  await act(async () => { invert.click(); });
  assert.deepEqual(invertScope, candidates, "unfiltered draft invert covers all 60 candidates");

  const search = document.querySelector<HTMLInputElement>(".provider-model-draft__search")!;
  await setInput(search, "draft-0");
  await act(async () => { await sleep(220); });
  assert.ok(document.querySelector(".provider-model-batch__matched")!.textContent!.includes("9"), "draft matched count shows 9 (draft-01..draft-09)");
  await act(async () => { batchButton("Invert matched").click(); });
  assert.deepEqual(invertScope, candidates.filter((model) => model.includes("draft-0")), "draft invert scope narrows to the matched candidates");
  await act(async () => { root.render(<div />); });
  await flush();
  console.log("PASS C: draft picker invert, pill rows and filtered scope");
}

// ── D. 发现模型弹窗：只追加、已添加锁定、重复 ID 只加一次 ───────────────────
{
  let resolveFetch: ((value: ProviderModelCapabilityView[]) => void) | undefined;
  let provider: ProviderView = { name: "test", kind: "openai", baseUrl: "https://example.test/v1", builtIn: false, added: true, models: ["added-a", "added-b"], modelOverrides: [], modelCapabilities: [], visionModels: [], visionModelsConfigured: false, visionCapability: "configurable", modelsUrl: "", default: "added-a", apiKeyEnv: "", keySet: false, balanceUrl: "", contextWindow: 1000, reasoningProtocol: "", thinking: "", supportedEfforts: [], defaultEffort: "" };
  let savedModels: string[] | null = null;
  const renderEditor = () => root.render(
    <LocaleProvider><ProviderModelsEditor provider={provider} disabled={false} canFetch
      onFetch={() => new Promise((resolve) => { resolveFetch = resolve; })}
      onTest={async () => ({ ok: true })}
      onChange={(models, overrides, capabilities) => { savedModels = models; provider = { ...provider, models, modelOverrides: overrides, modelCapabilities: capabilities }; renderEditor(); }}
    /></LocaleProvider>,
  );
  await act(async () => { renderEditor(); });
  const refresh = async () => {
    const button = Array.from(document.querySelectorAll("button")).find((item) => item.textContent?.trim() === "Refresh models")!;
    await act(async () => { button.click(); });
    await act(async () => { resolveFetch!(["added-a", "added-b", ...Array.from({ length: 6 }, (_, i) => `new-${i + 1}`), "new-1"].map((model) => ({ model, inputModalities: ["text"], state: "supported", source: "test" }))); });
    await flush();
  };
  await refresh();
  const dialog = document.querySelector('[role="dialog"]')!;
  assert.ok(dialog, "discovery dialog opens");
  const checkboxes = dialog.querySelectorAll<HTMLInputElement>("input[type='checkbox']");
  assert.equal(checkboxes.length, 8, "8 discovered rows (2 locked + 6 fresh)");
  assert.equal(checkboxes[0].disabled && checkboxes[1].disabled, true, "already-added rows are locked");
  assert.equal(checkboxes[0].checked && checkboxes[1].checked, true, "already-added rows show as added");

  // 反选：只作用 6 个未添加候选，锁定项不动（对偶：反选误动锁定项）。
  await act(async () => { batchButton("Invert").click(); });
  const afterInvert = Array.from(dialog.querySelectorAll<HTMLInputElement>("input[type='checkbox']"));
  assert.equal(afterInvert[0].checked && afterInvert[1].checked, true, "dual: locked rows keep their added state through invert");
  assert.equal(afterInvert[0].disabled && afterInvert[1].disabled, true, "locked rows stay disabled");
  const staged = afterInvert.slice(2).filter((input) => input.checked).length;
  assert.equal(staged, 6, "invert stages exactly the 6 un-added candidates");

  // 清空 → 反选 → 反选：集合恢复（未添加 6 个回到未选）。
  await act(async () => { batchButton("Clear").click(); });
  assert.equal(Array.from(dialog.querySelectorAll<HTMLInputElement>("input[type='checkbox']")).slice(2).filter((input) => input.checked).length, 0, "clear empties the staged additions");
  await act(async () => { batchButton("Invert").click(); });
  await act(async () => { batchButton("Invert").click(); });
  assert.equal(Array.from(dialog.querySelectorAll<HTMLInputElement>("input[type='checkbox']")).slice(2).filter((input) => input.checked).length, 0, "double invert on empty restores empty (set identity)");

  // 取消零副作用。
  await act(async () => { batchButton("Invert").click(); });
  const cancel = Array.from(dialog.querySelectorAll("button")).find((item) => item.textContent?.trim() === "Cancel")!;
  await act(async () => { cancel.click(); });
  await flush();
  assert.equal(document.querySelector('[role="dialog"]'), null, "cancel closes without side effects");
  assert.equal(savedModels, null, "cancel never writes the model list");

  // 重开 → 全选未添加 6 个 → 添加：重复 ID 只加一次，锁定项保留。
  await refresh();
  const reopened = document.querySelector('[role="dialog"]')!;
  await act(async () => { batchButton("Select all").click(); });
  const add = Array.from(reopened.querySelectorAll("button")).find((item) => item.textContent?.trim() === "Add selected models")!;
  await act(async () => { add.click(); });
  await flush();
  assert.deepEqual(savedModels, ["added-a", "added-b", "new-1", "new-2", "new-3", "new-4", "new-5", "new-6"], "add lands each fresh model exactly once (duplicate catalog ID deduped), locked models preserved");

  await act(async () => { root.render(<div />); });
  await flush();
  console.log("PASS D: discovery dialog append-only batch actions, locked rows, dedupe add");
}

// ── E. 服务商组总开关药丸：role=switch + provider_toggle ───────────────────
{
  // 面板在 SettingsPanel 内按单 provider 建卡（id=connection:<name>），每行的
  // 开关只写自己的 provider_toggle；本段断言真实接线语义（role=switch、稳定
  // 可访问名、写Hidden 机制、逐行互不影响）。多成员循环路径与 task279 的
  // Hidden 端到端钉由 task279-provider-disable 面件承载。
  const mkProvider = (name: string, hidden: boolean) => ({
    name, displayName: `Connection ${name}`, kind: "openai", baseUrl: "https://api.test/v1",
    models: ["m-one", "m-two"], default: "m-one", keySet: true, apiKeyEnv: "KEY",
    builtIn: false, added: true, hidden, visionModels: [], visionModelsConfigured: false,
  });
  const providers = [mkProvider("prov-a", false), mkProvider("prov-b", false)];
  const base = {
    modelSettingsFingerprint: "fp-1", defaultModel: "", plannerModel: "", guardianModel: "",
    autopilotMaxRuntime: "", visionModel: "", subagentModel: "", subagentEffort: "", autoPlan: "off",
    providers,
    officialProviders: [], providerPresets: [],
    permissions: { mode: "ask", allow: [], ask: [], deny: [] },
  } as unknown as SettingsView;
  const toggleCalls: { kind: string; name?: string; enabled?: boolean }[] = [];
  const app = new Proxy({}, {
    get(_target, prop) {
      if (prop === "Settings") return async () => base;
      if (prop === "ApplyModelSettings") return async (change: { kind: string; name?: string; enabled?: boolean }) => {
        if (change.kind === "provider_toggle") {
          toggleCalls.push(change);
          const target = (base as unknown as { providers: { name: string; hidden?: boolean }[] }).providers.find((p) => p.name === change.name);
          if (target) target.hidden = !change.enabled;
        }
        return { persisted: true, revision: base.modelSettingsFingerprint, appliedCatalogs: [], issues: [] };
      };
      if (prop === "FetchAllProviderModels") return async () => ({});
      if (prop === "SetExperimentalToolOptimizations") return async () => undefined;
      if (typeof prop === "string" && /^[A-Z]/.test(prop)) return async () => undefined;
      return undefined;
    },
  });
  (window as unknown as { go: unknown }).go = { main: { App: app } };

  const opener = document.getElementById("opener")!;
  opener.focus();
  const { useManagementWorkspace } = await import("../lib/useManagementWorkspace");
  const { useAppNavigationStore } = await import("../store/appNavigation");
  const workspaceRef = { current: document.getElementById("workspace") as HTMLDivElement };
  useAppNavigationStore.getState().openPage({ kind: "settings", tab: "providers" });
  function WorkspaceBoundary({ children }: { children: React.ReactNode }) { useManagementWorkspace(workspaceRef, true); return children; }
  function RoutedSettings() {
    const route = useAppNavigationStore((state) => state.page);
    return <SettingsPanel initialTab={route.kind === "settings" ? route.tab : undefined} desktopPlatform="linux" onClose={() => {}} onChanged={() => {}} onUseSubagent={() => {}} onNavigate={() => {}} />;
  }
  await act(async () => {
    root.render(<LocaleProvider><WorkspaceBoundary><RoutedSettings /></WorkspaceBoundary></LocaleProvider>);
  });
  await flush();

  const groupSwitch = document.querySelector<HTMLInputElement>(".provider-enabled-row input[role='switch']");
  assert.ok(groupSwitch, "provider group toggle renders as a role=switch pill");
  assert.equal(groupSwitch!.getAttribute("aria-label"), "Enabled", "group pill carries the stable accessible name");
  assert.equal(groupSwitch!.className, "provider-capability-row__switch", "group pill rides the shared switch face");
  const label = groupSwitch!.closest("label")!;
  assert.ok(label, "group pill sits inside its label (whole label forwards the click)");
  // 44px 热区是样式表层约定——jsdom 不解析 CSS，直接钉样式源。
  const stylesCss = readFileSync(fileURLToPath(new URL("../styles.css", import.meta.url)), "utf8");
  assert.match(stylesCss, /\.provider-enabled-row__label \{[^}]*min-height: 44px/s, "provider group label keeps the >=44px hit zone");
  assert.match(stylesCss, /\.provider-model-draft__model \{[^}]*min-height: 44px/s, "model row label keeps the >=44px hit zone");

  // 关闭第一行开关 → 恰好一条 provider_toggle（沿用 Hidden 机制），另一行不受影响。
  await act(async () => { groupSwitch!.click(); });
  for (let i = 0; i < 40 && toggleCalls.length < 1; i++) await act(async () => { await sleep(10); });
  assert.equal(toggleCalls.length, 1, "one row click writes exactly one provider_toggle (no double write)");
  assert.equal(toggleCalls[0].name, "prov-a", "the clicked row's provider is targeted");
  assert.equal(toggleCalls[0].enabled, false, "disable writes enabled=false");

  // 部分成员语义：另一行开关保持开启（禁用行按排序沉底，按勾选态定位）。
  const switches = Array.from(document.querySelectorAll<HTMLInputElement>(".provider-enabled-row input[role='switch']"));
  assert.equal(switches.length, 2, "each connection card carries its own pill switch");
  const offSwitches = switches.filter((input) => !input.checked);
  const onSwitches = switches.filter((input) => input.checked);
  assert.equal(offSwitches.length, 1, "exactly the disabled row shows off");
  assert.equal(onSwitches.length, 1, "the untouched row keeps its enabled state (partial members stay as-is)");

  // 重新启用恢复。
  toggleCalls.length = 0;
  await act(async () => { offSwitches[0].click(); });
  for (let i = 0; i < 40 && toggleCalls.length < 1; i++) await act(async () => { await sleep(10); });
  assert.equal(toggleCalls.length, 1, "re-enable writes exactly one provider_toggle");
  assert.deepEqual([toggleCalls[0].name, toggleCalls[0].enabled], ["prov-a", true], "re-enable targets the same provider with enabled=true (restore path)");

  await act(async () => { root.unmount(); });
  console.log("PASS E: provider group pill switch — role=switch, single provider_toggle per click, partial-member independence, restore");
}

dom.window.close();
console.log("PASS tl2494: pill switches + scope-aware batch actions (DOM acceptance)");
