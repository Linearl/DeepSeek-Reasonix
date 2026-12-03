// Run: npx tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl1975-model-trigger-stale-provider.test.tsx
// tl1975 验收与对偶「破坏即红」守卫：composer 模型胶囊 provider 陈旧显示。
//   ① cur 与 label 不同模型时 tooltip 不得拼 cur 的 providerLabel（去 extraProvider）
//   ② cur 匹配 label 时仍显示 {connectionLabel}/{modelName}（tl1925 I3-1 零回归）
//   ③ catalog 为空/未加载：不崩溃、不显示陈旧 provider
//   ④ 切 tab 瞬间快照：catalog 的 current 指向上个 tab 模型 A、label 指向 B 时，
//      ModelSwitcher 按 label 精确匹配优先解析（解析顺序反转），trigger 不得含 A 的连接名

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot } from "react-dom/client";
import {
  formatModelTriggerTooltip,
  registerModelRefLabels,
} from "../lib/modelRefLabel";
import { LocaleProvider } from "../lib/i18n";
import { ModelSwitcher } from "../components/ModelSwitcher";
import type { ModelInfo } from "../lib/types";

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
function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) ok(true, label);
  else ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

class TestResizeObserver {
  observe() {}
  unobserve() {}
  disconnect() {}
}

function installDom() {
  const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', {
    pretendToBeVisual: true,
    url: "http://localhost/",
  });
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.window = dom.window as unknown as Window & typeof globalThis;
  globalThis.document = dom.window.document;
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  globalThis.Node = dom.window.Node;
  globalThis.HTMLElement = dom.window.HTMLElement;
  globalThis.HTMLButtonElement = dom.window.HTMLButtonElement;
  globalThis.HTMLInputElement = dom.window.HTMLInputElement;
  globalThis.Event = dom.window.Event;
  globalThis.KeyboardEvent = dom.window.KeyboardEvent;
  globalThis.MouseEvent = dom.window.MouseEvent;
  globalThis.MutationObserver = dom.window.MutationObserver;
  globalThis.localStorage = dom.window.localStorage;
  globalThis.ResizeObserver = TestResizeObserver as unknown as typeof ResizeObserver;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  return dom;
}

const flush = () => new Promise((resolve) => setTimeout(resolve, 0));

// 用户现场复刻：上个 tab 是 MiMo TP 端点（mimo-v2.6-pro），当前 tab 是
// GLM CP3 端点的 glm-5.4；catalog 尚未刷新，current 仍标在 A 上。
const staleCatalog: ModelInfo[] = [
  { ref: "mimo/mimo-v2.6-pro", provider: "mimo", providerLabel: "MiMo TP", displayName: "MiMo V2.6 Pro", model: "mimo-v2.6-pro", current: true },
  { ref: "glm/glm-5.4", provider: "glm", providerLabel: "GLM CP3", model: "glm-5.4", current: false },
];

// ── 对偶①：cur 与 label 不同模型 → 不得拼 cur 的 providerLabel ──────────────
console.log("\ntl1975 ① mismatched cur never leaks its providerLabel");
{
  registerModelRefLabels(staleCatalog);
  eq(
    formatModelTriggerTooltip("glm-5.4", { currentModel: staleCatalog[0] }),
    "glm-5.4",
    "tooltip for glm-5.4 with stale MiMo current is bare glm-5.4, never 'glm-5.4 · MiMo TP'",
  );
  ok(
    !formatModelTriggerTooltip("glm-5.4", { currentModel: staleCatalog[0] }).includes("MiMo TP"),
    "stale providerLabel MiMo TP never appears in mismatched tooltip",
  );
  eq(
    formatModelTriggerTooltip("glm-5.4", { currentModel: staleCatalog[0], detailLabel: "高强度" }),
    "glm-5.4 · 高强度",
    "detailLabel still appends after the bare model on mismatch",
  );
}

// ── 验收2 零回归：cur 匹配 label 时仍显示 {connectionLabel}/{modelName} ─────
console.log("\ntl1975 ② matching cur keeps tl1925 I3-1 disambiguation");
{
  eq(
    formatModelTriggerTooltip("glm-5.4", { currentModel: staleCatalog[1] }),
    "GLM CP3/glm-5.4",
    "matching cur still renders {connectionLabel}/{modelName}",
  );
  eq(
    formatModelTriggerTooltip("glm/glm-5.4", { currentModel: staleCatalog[1] }),
    "GLM CP3/glm-5.4",
    "matching cur via full ref renders the same non-duplicated form",
  );
}

// ── 对偶③：catalog 为空/未加载 → 不崩溃、无陈旧 provider ────────────────────
console.log("\ntl1975 ③ empty catalog degrades safely");
{
  registerModelRefLabels([]);
  const tooltip = formatModelTriggerTooltip("glm/glm-5.4", { currentModel: null });
  ok(typeof tooltip === "string" && tooltip.length > 0, `empty catalog tooltip renders without crash (got ${tooltip})`);
  ok(!tooltip.includes("MiMo TP"), "empty catalog tooltip never shows a stale provider");
  ok(!tooltip.includes(" · "), "empty catalog tooltip has no provider segment to duplicate");
}

// ── 对偶④：切 tab 瞬间快照（catalog current=A，label=B）→ 解析顺序反转 ─────
console.log("\ntl1975 ④ tab-switch snapshot resolves label first");
{
  const dom = installDom();
  (window as unknown as { go: unknown }).go = { main: { App: { ModelsForTab: async () => staleCatalog } } };
  const root = createRoot(document.getElementById("root")!);
  await act(async () => {
    root.render(<LocaleProvider><ModelSwitcher label="glm-5.4" tabId="tab-1975" onPick={() => true} /></LocaleProvider>);
    await flush();
    await flush();
  });
  const aria = document.querySelector(".modelsw__trigger")?.getAttribute("aria-label") ?? "";
  eq(aria, "GLM CP3/glm-5.4", "trigger aria-label resolves the label-matched model (GLM CP3/glm-5.4) despite stale current=A");
  ok(!aria.includes("MiMo TP"), "trigger never shows the previous tab's MiMo TP");
  eq(document.querySelector(".modelsw__label")?.textContent, "glm-5.4", "trigger label shows the label-matched model short name");

  // 零回归对照：同一 catalog 形状、current=B 时行为不变。
  const freshCatalog: ModelInfo[] = staleCatalog.map((m) => ({ ...m, current: m.ref === "glm/glm-5.4" }));
  await act(async () => {
    (window as unknown as { go: { main: { App: { ModelsForTab: unknown } } } }).go.main.App.ModelsForTab = async () => freshCatalog;
    root.render(<LocaleProvider><ModelSwitcher label="glm-5.4" tabId="tab-1975b" onPick={() => true} /></LocaleProvider>);
    await flush();
    await flush();
  });
  eq(
    document.querySelector(".modelsw__trigger")?.getAttribute("aria-label"),
    "GLM CP3/glm-5.4",
    "fresh catalog keeps the same GLM CP3/glm-5.4 display (zero regression)",
  );
  await act(async () => root.unmount());
  dom.window.close();
}

process.stdout.write(`\ntl1975-model-trigger-stale-provider: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
