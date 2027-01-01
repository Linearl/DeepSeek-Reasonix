// Run: tsx src/__tests__/tl2181-context-unknown.test.tsx

// tl2181（面2 破坏即红① 显示面）：后端 noReading=true 时——
//   1) resolveContextDisplayMetrics 报 readoutUnknown（单一权威判定）；
//   2) 容量卡显「未知/Unknown」，不渲染 0%、不渲染「距压缩 0」；
//   3) 窗口环百分比 chip 显「未知/Unknown」而非 0%。
// 20261211 22:12 现场：evict→重建窗口读数归 0 被渲染成 0%，与「无读数」
// 是两个语义。

import { JSDOM } from "jsdom";

import { act, type ReactNode } from "react";
import { createRoot } from "react-dom/client";
import { ContextPanel } from "../components/ContextPanel";
import { ContextWindowRing } from "../components/ContextWindowRing";
import { resolveContextDisplayMetrics } from "../lib/contextPanelUtils";
import { LocaleProvider } from "../lib/i18n";
import { stopPlanUsagePollingForTest } from "../store/planUsage";
import type { ContextInfo, ContextPanelInfo } from "../lib/types";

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

function wait(ms = 0): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

class TestResizeObserver {
  observe() {}
  unobserve() {}
  disconnect() {}
}

function installDom() {
  const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
    pretendToBeVisual: true,
    url: "http://localhost/",
  });
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.window = dom.window as unknown as Window & typeof globalThis;
  globalThis.document = dom.window.document;
  globalThis.Node = dom.window.Node;
  globalThis.HTMLElement = dom.window.HTMLElement;
  globalThis.Event = dom.window.Event;
  globalThis.ResizeObserver = TestResizeObserver;
  return dom;
}

function emptyPanelInfo(): ContextPanelInfo {
  return {
    usedTokens: 0,
    windowTokens: 0,
    promptTokens: 0,
    completionTokens: 0,
    totalTokens: 0,
    reasoningTokens: 0,
    cacheHitTokens: 0,
    cacheMissTokens: 0,
    sessionCacheHitTokens: 0,
    sessionCacheMissTokens: 0,
    sessionCompletionTokens: 0,
    requestCount: 0,
    elapsedMs: 0,
    sessionCost: 0,
    readFiles: [],
    changedFiles: [],
  };
}

console.log("\ntl2181 context unknown readout");

// ── 单元面：resolveContextDisplayMetrics 的权威判定 ──
{
  const unknown = resolveContextDisplayMetrics({ used: 0, window: 0, noReading: true } as ContextInfo, null);
  eq(unknown.readoutUnknown, true, "metrics mark readoutUnknown when the backend reports noReading");
  const legacyZero = resolveContextDisplayMetrics({ used: 0, window: 0 } as ContextInfo, null);
  eq(legacyZero.readoutUnknown, false, "legacy zero payload (no flag) keeps the current zero-fill behavior");
  const healthy = resolveContextDisplayMetrics({ used: 55_200, window: 1_000_000 } as ContextInfo, null);
  eq(healthy.readoutUnknown, false, "healthy readout never reports unknown");
}

const dom = installDom();
try {
  (window as unknown as { go: { main: { App: { ContextPanel: () => Promise<ContextPanelInfo> } } } }).go = {
    main: { App: { ContextPanel: async () => emptyPanelInfo() } },
  };
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const mountEl: HTMLElement = rootEl;

  async function renderScenario(node: ReactNode): Promise<ReturnType<typeof createRoot>> {
    const scenarioRoot = createRoot(mountEl);
    await act(async () => {
      scenarioRoot.render(<LocaleProvider>{node}</LocaleProvider>);
      await wait();
    });
    return scenarioRoot;
  }

  async function unmountScenario(scenarioRoot: ReturnType<typeof createRoot>) {
    await act(async () => {
      scenarioRoot.unmount();
    });
  }

  // ── 容量卡面：noReading → 「未知」，且无 0% / 距压缩 0 ──
  {
    const root = await renderScenario(
      <ContextPanel tabId="tab-tl2181" context={{ used: 0, window: 0, noReading: true, sessionTokens: 0 } as ContextInfo} />,
    );
    const capacity = document.querySelector(".context-panel__capacity-card");
    ok(capacity != null, "capacity card renders");
    const statusText = capacity?.querySelector(".context-panel__capacity-status")?.textContent ?? "";
    ok(["未知", "Unknown"].includes(statusText), `capacity status shows unknown (got ${JSON.stringify(statusText)})`);
    const figure = capacity?.querySelector(".context-panel__capacity-top strong")?.textContent ?? "";
    ok(!figure.includes("0"), `used/window figure must not render zeros (got ${JSON.stringify(figure)})`);
    const remaining = capacity?.querySelector(".context-panel__capacity-remaining strong")?.textContent ?? "";
    ok(remaining !== "0", `compact-remaining must not render 0 (got ${JSON.stringify(remaining)})`);
    const usedPin = capacity?.querySelector(".context-panel__capacity-pin--used")?.textContent ?? "";
    ok(!usedPin.includes("0%"), `usage pin must not render 0% (got ${JSON.stringify(usedPin)})`);
    await unmountScenario(root);
  }

  // ── 窗口环面：noReading → 百分比 chip 显「未知」而非 0% ──
  {
    const root = await renderScenario(
      <ContextWindowRing
        tabId="tab-tl2181-ring"
        context={{ used: 0, window: 0, noReading: true, sessionTokens: 0 } as ContextInfo}
      />,
    );
    const chip = document.querySelector(".context-ring__percent")?.textContent ?? "";
    ok(["未知", "Unknown"].includes(chip), `ring percent chip shows unknown (got ${JSON.stringify(chip)})`);
    await unmountScenario(root);
  }

  // ── 健康读数回归钉：noReading 缺席时一切照旧 ──
  {
    const root = await renderScenario(
      <ContextPanel
        tabId="tab-tl2181-healthy"
        context={{ used: 55_200, window: 1_000_000, compactRatio: 0.8, sessionTokens: 55_200 } as ContextInfo}
      />,
    );
    const capacity = document.querySelector(".context-panel__capacity-card");
    const statusText = capacity?.querySelector(".context-panel__capacity-status")?.textContent ?? "";
    ok(!["未知", "Unknown"].includes(statusText), `healthy readout keeps the normal status (got ${JSON.stringify(statusText)})`);
    const figure = capacity?.querySelector(".context-panel__capacity-top strong")?.textContent ?? "";
    ok(/\d/.test(figure), `healthy readout keeps numeric figures (got ${JSON.stringify(figure)})`);
    await unmountScenario(root);
  }
} finally {
  // ContextPanel starts a process-wide poll. Unmounting its React root
  // does not end that timer, so this standalone test must release it.
  stopPlanUsagePollingForTest();
  dom.window.close();
}

console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
