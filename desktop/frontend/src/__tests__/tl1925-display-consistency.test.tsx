// Run: npx tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl1925-display-consistency.test.tsx
// tl1925 综合验收与对偶「破坏即红」守卫：覆盖四族统一收口核心契约
//   ① 字节单位（formatBytes / pickBytesUnit / formatBytesInUnit / ResourcePanel WS+RSS+合计行 / PinnedFilesShelf / crash.ts / en.ts HeapAlloc）
//   ② 百分比四档（resolveContextDisplayMetrics 四面同源 + 不截顶 >100% / directoryWarnPercent 同量纲 / 缓存 1 位小数+80/60 色阶 / OpenCode Go 已用%+honest null）
//   ③ 模型名三档（parseModelRef 多斜杠保护 / formatModelRefFull / formatModelNameOnly / formatModelCompactTrigger / formatModelTriggerTooltip / ModelSwitcher 裸 ID 命中 displayName）
//   ④ effort 档位（sortEffortLevels 规范阶梯 / 远程双 auto 消除 / 设置页默认模型内置协议可选 / ToolCard i18n）

import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { formatBytes, formatBytesInUnit, pickBytesUnit } from "../lib/format";
import { directoryWarnPercent } from "../lib/contextWindow";
import {
  cacheHitPercentTone,
  cacheHitRateTone,
  formatCacheHitRate,
  resolveContextDisplayMetrics,
} from "../lib/contextPanelUtils";
import { formatPerformanceContext } from "../lib/crash";
import { sortEffortLevels } from "../lib/effortTiers";
import {
  formatModelCompactTrigger,
  formatModelNameOnly,
  formatModelRefFull,
  formatModelTriggerTooltip,
  parseModelRef,
  registerModelRefLabels,
} from "../lib/modelRefLabel";
import { normalizedEffortSelection } from "../lib/providerModelDraft";
import { tabHoverCardModel } from "../lib/tabHoverCard";
import { LocaleProvider, preloadLocale } from "../lib/i18n";
import type { Translator } from "../lib/i18n";
import { en } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";
import { ResourcePanel } from "../components/ResourcePanel";
import { PinnedFilesShelf } from "../components/PinnedFilesShelf";
import { ModelSwitcher } from "../components/ModelSwitcher";
import { OpenCodeGoUsageSidebarCard } from "../components/OpenCodeGoUsageSidebarCard";
import { ModelsSection } from "../components/SettingsPanel";
import { Composer } from "../components/Composer";
import { ToolCard } from "../components/ToolCard";
import type { ResourceSnapshotView } from "../lib/bridge";
import type { ModelInfo, SettingsView, TabMeta } from "../lib/types";
import type { Item } from "../lib/useController";

type ToolItem = Extract<Item, { kind: "tool" }>;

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

function makeTranslator(dict: Record<string, string>): Translator {
  return ((key: keyof typeof en, vars?: Record<string, string | number>) => {
    let text = dict[key as string] ?? String(key);
    if (vars) {
      for (const [k, v] of Object.entries(vars)) text = text.replaceAll(`{${k}}`, String(v));
    }
    return text;
  }) as Translator;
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
  return dom;
}

const flush = () => new Promise((resolve) => setTimeout(resolve, 0));

// ── Family ①: Byte units & memory transparency ──────────────────────────────
console.log("\ntl1925 ① bytes & memory units");
{
  eq(formatBytes(0), "—", "formatBytes(0) keeps em-dash default");
  eq(formatBytes(0, { zeroLabel: "0 B" }), "0 B", "formatBytes supports explicit zeroLabel for progress readouts");
  eq(pickBytesUnit(15_257.6 * 1024 * 1024), "GB", "15257.6 MB upgrades axis scale to GB");
  eq(formatBytesInUnit(15_257.6 * 1024 * 1024, "GB"), "14.9 GB", "15257.6 MB formats as 14.9 GB on GB axis");
  eq(en["resourcePanel.runtime.heapAlloc"], "Heap allocated (live)", "en.ts fixes HeapAlloc mistranslation (not Heap in use)");

  const perfText = formatPerformanceContext({
    reason: "test",
    uptimeMs: 1000,
    visibility: "visible",
    focused: true,
    online: true,
    hardwareConcurrency: 8,
    jsHeap: { usedMb: 120, totalMb: 256, limitMb: 2048, usagePercent: 5.9 },
    sessionPipeline: {
      history: { entries: 10, inlineBytes: 4096, durationMs: 12, source: "disk", stale: false, pages: 1, staleCount: 0, indexHits: 1, indexMisses: 0 },
      transcriptCache: { residentSessions: 1, maxResidentSessions: 4, bodyBytes: 2 * 1024 * 1024, bodyBudgetBytes: 192 * 1024 * 1024, markdownBytes: 512 * 1024, markdownBudgetBytes: 256 * 1024 * 1024, historyEvictions: 0, markdownEvictions: 0, budgetVersion: 0 },
    },
  });
  ok(!/\b(?:KiB|MiB|GiB)\b/.test(perfText), "crash.ts performance context emits zero KiB/MiB/GiB units");
  ok(perfText.includes("4.0 KB inline"), `crash.ts history inline uses formatBytes (got: ${perfText})`);
  ok(perfText.includes("2.0 GB limit"), "crash.ts jsHeap auto-steps up to GB");

  // ResourcePanel WS header + process tree total row
  const dom = installDom();
  const MB = 1024 * 1024;
  const frame: ResourceSnapshotView = {
    ts: "2026-12-02T10:00:00.000Z",
    uptimeSeconds: 120,
    memoryMetric: "ws",
    main: { name: "reasonix.exe", pid: 100, memoryBytes: 200 * MB, uptimeSeconds: 120, kind: "main", measured: true },
    children: [
      { name: "webview2.exe", pid: 200, memoryBytes: 300 * MB, uptimeSeconds: 90, kind: "grandchild", measured: true },
      { name: "unmeasured.exe", pid: 201, memoryBytes: 0, uptimeSeconds: 0, kind: "child", measured: false },
    ],
    runtime: { heapAllocBytes: 64 * MB, heapSysBytes: 128 * MB, heapObjects: 1000, sysBytes: 200 * MB, goroutines: 20, numGC: 5, lastGCPauseMs: 0.2 },
    system: { totalBytes: 16 * 1024 * MB, availableBytes: 8 * 1024 * MB, available: true },
    subagents: [],
  };
  const root = createRoot(document.getElementById("root")!);
  await act(async () => {
    root.render(<LocaleProvider><ResourcePanel open onClose={() => {}} load={async () => frame} /></LocaleProvider>);
    await flush();
  });
  const memHeader = document.querySelector('[data-testid="res-col-memory"]');
  ok((memHeader?.textContent ?? "").includes("WS"), `ResourcePanel labels Windows memory column as WS (got ${memHeader?.textContent})`);
  const totalCell = document.querySelector('[data-testid="res-total-memory"]');
  eq(totalCell?.textContent, "500 MB", "ResourcePanel process tree total sums measured main + descendant rows");

  // PinnedFilesShelf formats file.sizeBytes via formatBytes (never raw "153600 B")
  await act(async () => {
    root.render(
      <LocaleProvider>
        <PinnedFilesShelf tabId="t1" pinnedFiles={[{ path: "src/app.ts", sizeBytes: 153600, tokenEstimate: 500 }]} />
      </LocaleProvider>,
    );
    await flush();
  });
  const chipTitle = document.querySelector<HTMLElement>(".pinned-files-shelf__item")?.getAttribute("title") ?? "";
  ok(chipTitle.includes("150 KB") && !chipTitle.includes("153600 B"), `PinnedFilesShelf formats byte size with formatBytes (got ${chipTitle})`);
  await act(async () => root.unmount());
  dom.window.close();
}

// ── Family ②: Percentage four-tier alignment ────────────────────────────────
console.log("\ntl1925 ② percentage calibers");
{
  // Degraded canonical override (>30% underread) yields identical 145% across all surfaces
  const degradedCtx = {
    used: 23_000,
    window: 100_000,
    compactRatio: 0.8,
    maintenance: {
      projectedTokens: 23_000,
      canonicalTokens: 145_000,
      projectionValid: false,
      triggerTokens: 80_000,
    },
  };
  const metrics = resolveContextDisplayMetrics(degradedCtx);
  eq(metrics.displayUsedTokens, 145_000, "resolveContextDisplayMetrics switches to canonical on stale >30% underread");
  eq(metrics.rawUsagePct, 145, "over-limit context stays un-clamped at 145%");
  eq(metrics.displayUsagePct, 100, "bar width fill clamps to 100%");
  eq(metrics.tokensUntilCompact, 0, "tokensUntilCompact floors at 0 when over trigger");

  const tZh = makeTranslator(zh as unknown as Record<string, string>);
  const hoverTab: TabMeta = { id: "t1", scope: "project", workspaceName: "ws", topicTitle: "topic", ready: true, running: false } as TabMeta;
  const hoverModel = tabHoverCardModel(hoverTab, { context: degradedCtx }, tZh, Date.now());
  const ctxRow = hoverModel.consumptionRows.find((r) => r.key === "context")?.value ?? "";
  ok(ctxRow.includes("145%") && !ctxRow.includes("100%"), `tabHoverCard shares degraded 145% without 100% hard cap (got ${ctxRow})`);

  // P5: 64KB directory warn line converts bytes -> estimated tokens before dividing by windowTokens
  const warnPct128k = directoryWarnPercent(65_536, 128_000);
  ok(warnPct128k > 10 && warnPct128k < 20, `64KB warn line on 128K window sits at ~15.4% (got ${warnPct128k.toFixed(1)}%), never 51.2%`);

  // Cache hit rate: 1 decimal + 80/60 thresholds
  eq(formatCacheHitRate(852, 148), "85.2%", "cache hit rate unified at 1 decimal place");
  eq(formatCacheHitRate(0, 0, { empty: "—" }), "—", "cache hit rate supports custom empty symbol");
  eq(cacheHitPercentTone(80), "good", "80% is good");
  eq(cacheHitPercentTone(60), "notice", "60% is notice");
  eq(cacheHitPercentTone(55), "warn", "55% is warn (aligned 80/60, not old StatusBar 80/50)");
  eq(cacheHitRateTone(55, 45), "warn", "cacheHitRateTone aligns 55% to warn");

  // OpenCodeGoUsageSidebarCard honest null (never 0%)
  const dom = installDom();
  (window as unknown as { go: unknown }).go = {
    main: {
      App: {
        GetActivePlanFamily: async () => "opencode-go",
        GetOpenCodeGoUsage: async () => ({
          tiers: [{ window: "rolling", percent: null as unknown as number, resetsAt: "" }],
          note: "",
        }),
      },
    },
  };
  const root = createRoot(document.getElementById("root")!);
  await act(async () => {
    root.render(<LocaleProvider><OpenCodeGoUsageSidebarCard tabId="tab-null-quota" /></LocaleProvider>);
    await flush();
    await flush();
  });
  const quotaStrong = document.querySelector(".plan-usage__row-head strong")?.textContent;
  eq(quotaStrong, "—", "OpenCodeGoUsageSidebarCard renders — for null percent, never fake 0%");
  await act(async () => root.unmount());
  dom.window.close();
}

// ── Family ③: Model name 3-tier display ─────────────────────────────────────
console.log("\ntl1925 ③ model ref 3-tier labels");
{
  const parsedMulti = parseModelRef("openrouter/anthropic/claude-sonnet-4");
  assert.deepEqual(parsedMulti, { provider: "openrouter", model: "anthropic/claude-sonnet-4" }, "parseModelRef preserves multi-slash IDs");

  const catalog: ModelInfo[] = [
    { ref: "deepseek/deepseek-v4", provider: "deepseek", providerLabel: "我的DS", displayName: "DS V4", model: "deepseek-v4", current: true },
    { ref: "openrouter/anthropic/claude-sonnet-4", provider: "openrouter", providerLabel: "OpenRouter", model: "anthropic/claude-sonnet-4", current: false },
  ];
  registerModelRefLabels(catalog);
  eq(formatModelRefFull("deepseek/deepseek-v4"), "我的DS/DS V4", "Tier C1 full form resolves connection + model displayName");
  eq(formatModelNameOnly("openrouter/anthropic/claude-sonnet-4"), "anthropic/claude-sonnet-4", "Tier C2 short form never truncates multi-slash OpenRouter ID");
  eq(formatModelCompactTrigger("deepseek-v4", { currentModel: catalog[0], catalog }), "DS V4", "Tier C3 trigger resolves per-model displayName from bare entry.Model");
  eq(formatModelTriggerTooltip("deepseek-v4", { currentModel: catalog[0] }), "我的DS/DS V4", "Trigger tooltip never duplicates connection label");
  eq(
    formatModelCompactTrigger("deepseek-v4 + planner deepseek/deepseek-v4", { currentModel: catalog[0], catalog }),
    "DS V4 + planner DS V4",
    "Tier C3 preserves and resolves planner suffix",
  );

  // Multi-connection same name — 20261209 用户拍板：trigger 恒纯模型名，
  // 不再加 provider 前缀（消歧由下拉分组头与 tooltip 承载，见 :296 aria-label）。
  const dupCatalog: ModelInfo[] = [
    { ref: "ds-1/deepseek-v4", provider: "ds-1", providerLabel: "主号DS", displayName: "DS V4", model: "deepseek-v4", current: true },
    { ref: "ds-2/deepseek-v4", provider: "ds-2", providerLabel: "备号DS", displayName: "DS V4", model: "deepseek-v4", current: false },
  ];
  registerModelRefLabels(dupCatalog);
  eq(
    formatModelCompactTrigger("deepseek-v4", { currentModel: dupCatalog[0], catalog: dupCatalog }),
    "DS V4",
    "Tier C3 trigger shows bare model name even when two connections share it (20261209 user decision)",
  );

  // ModelSwitcher component renders per-model displayName on trigger even when prop `label` is bare ID
  const dom = installDom();
  (window as unknown as { go: unknown }).go = { main: { App: { ModelsForTab: async () => catalog } } };
  const root = createRoot(document.getElementById("root")!);
  await act(async () => {
    root.render(<LocaleProvider><ModelSwitcher label="deepseek-v4" tabId="tab-ms" onPick={() => true} /></LocaleProvider>);
    await flush();
  });
  eq(document.querySelector(".modelsw__label")?.textContent, "DS V4", "ModelSwitcher trigger displays per-model displayName when given bare entry.Model");
  eq(document.querySelector(".modelsw__trigger")?.getAttribute("aria-label"), "我的DS/DS V4", "ModelSwitcher aria-label shows non-duplicated connection/model");
  await act(async () => root.unmount());
  dom.window.close();
}

// ── Family ④: Effort levels & dead-code guards ──────────────────────────────
console.log("\ntl1925 ④ effort levels & i18n");
{
  assert.deepEqual(
    sortEffortLevels(["max", "low", "adaptive", "medium", "low"]),
    ["low", "medium", "max", "adaptive"],
    "sortEffortLevels enforces canonical ladder order and preserves custom tail",
  );
  assert.deepEqual(
    normalizedEffortSelection(["max", "none", "low", "auto"], "max"),
    { supportedEfforts: ["none", "low", "max"], defaultEffort: "max" },
    "normalizedEffortSelection stores efforts in canonical ladder order, never click order",
  );

  // SettingsPanel default-model effort enabled for built-in protocol-default provider via defaultEffortLevels
  const dom = installDom();
  const settingsFixture = {
    defaultModel: "deepseek/deepseek-v4-flash",
    defaultEffort: "",
    defaultEffortLevels: ["auto", "disabled", "low", "high", "max"],
    defaultEffortAliasFold: false,
    plannerModel: "",
    guardianModel: "",
    visionModel: "auto",
    webSearchModel: "auto",
    webSearchModels: [],
    subagentModel: "",
    subagentEffort: "",
    subagentEffortLevels: ["auto", "disabled", "low", "high", "max"],
    subagentEffortAliasFold: false,
    subagentEffortApplies: true,
    autoPlan: "off",
    providers: [{
      name: "deepseek",
      builtIn: true,
      added: true,
      kind: "openai",
      baseUrl: "https://api.deepseek.com",
      modelsUrl: "",
      models: ["deepseek-v4-flash"],
      visionModels: [],
      default: "deepseek-v4-flash",
      apiKeyEnv: "DEEPSEEK_API_KEY",
      keySet: true,
      balanceUrl: "",
      contextWindow: 128000,
      supportedEfforts: [], // built-in protocol default stores empty!
      defaultEffort: "",
      modelOverrides: [],
    }],
    officialProviders: [],
    providerPresets: [],
    providerKinds: ["openai"],
    permissions: { mode: "ask", allow: [], ask: [], deny: [] },
    sandbox: {},
    network: {},
    agent: { temperature: 0, maxSteps: 0, plannerMaxSteps: 0, maxSubagentDepth: 2, maxSubagentConcurrency: 6, maxParallelWriters: 3, systemPrompt: "", reasoningLanguage: "auto", compactRatio: 0.8 },
    bot: {},
    autopilotMaxRuntime: "",
    autopilotApprovalGrace: "",
  } as unknown as SettingsView;

  const root = createRoot(document.getElementById("root")!);
  await act(async () => {
    root.render(
      <LocaleProvider>
        <ModelsSection
          s={settingsFixture}
          busy={false}
          subtab="usage"
          apply={async (fn) => { await fn(); return true; }}
          backgroundApply={async (fn) => { await fn(); }}
        />
      </LocaleProvider>,
    );
    await flush();
  });
  const defaultEffortBtn = document.querySelector<HTMLButtonElement>('button[aria-label="Reasoning effort"],button[aria-label="推理力度"]');
  ok(Boolean(defaultEffortBtn) && !defaultEffortBtn!.disabled, "built-in protocol-default provider is selectable in Settings default-model effort");

  // Remote Composer effort with levels:["auto","low","high"] and NO options renders single "auto" + activates effortAutoTitle
  await act(async () => {
    root.render(
      <LocaleProvider>
        <Composer
          tabId="tab-remote-effort"
          ready
          running={false}
          disabled={false}
          readOnly={false}
          goal=""
          cwd="/repo"
          modelLabel="deepseek-v4"
          effort={{ supported: true, current: "auto", default: "high", levels: ["auto", "low", "high"] }}
          collaborationMode="normal"
          toolApprovalMode="auto"
          qualityFloor="standard"
          onSend={() => {}}
          onCancel={async () => ({ discardedItemIds: [] })}
          onCycleMode={() => {}}
          onSetMode={() => {}}
          onSwitchModel={() => true}
          onSetEffort={() => {}}
          onSetCollaborationMode={() => {}}
          onSetToolApprovalMode={() => {}}
          onToggleYoloApprovalMode={() => {}}
          onPauseGoal={() => {}}
          onResumeGoal={() => {}}
          onClearGoal={() => {}}
        />
      </LocaleProvider>,
    );
    await flush();
  });
  const effortTrigger = document.querySelector<HTMLButtonElement>(".composer-effort-control .composer-choice");
  ok(Boolean(effortTrigger), "Composer renders remote effort trigger");
  ok((effortTrigger?.getAttribute("title") ?? "").includes("high"), `Composer activates status.effortAutoTitle showing model default (got ${effortTrigger?.getAttribute("title")})`);
  await act(async () => {
    effortTrigger?.click();
    await flush();
  });
  const autoItems = Array.from(document.querySelectorAll<HTMLElement>('[role="menuitemradio"]')).filter((el) => el.dataset.value === "auto");
  eq(autoItems.length, 1, "remote effort menu has exactly one auto option (no duplicate 自动)");

  // ToolCard localizes effort label (no bare English `effort high` in zh)
  await preloadLocale("zh");
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: { language: "zh-CN" } });
  const subagentItem: ToolItem = {
    id: "tc-1",
    kind: "tool",
    name: "task",
    args: "{}",
    readOnly: false,
    status: "done",
    profile: { model: "deepseek/deepseek-v4", effort: "high" },
  };
  await act(async () => {
    root.render(<LocaleProvider key="zh-toolcard"><ToolCard item={subagentItem} /></LocaleProvider>);
    await flush();
  });
  const cardText = document.body.textContent ?? "";
  ok(cardText.includes("力度 high") && !cardText.includes("effort high"), `ToolCard localizes subagent effort label in zh (got ${cardText})`);

  // Verify zh & zh-TW terminology consistency
  eq(zh["subagents.effort"], "推理力度", "zh subagents.effort uses 推理力度");
  eq(zh["settings.subagentReasoning"], "子代理推理力度", "zh settings.subagentReasoning uses 子代理推理力度");
  eq(zhTW["settings.subagentReasoning"], "子代理推理力度", "zh-TW settings.subagentReasoning eliminates 子智慧體推理強度");

  await act(async () => root.unmount());
  dom.window.close();
}

process.stdout.write(`\ntl1925-display-consistency: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
