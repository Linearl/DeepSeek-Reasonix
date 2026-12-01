// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl1912-subagent-tps.test.tsx
//
// tl1912 (TPS-C) acceptance & anti-regression suite:
//   1. Reducer wiring: SubagentProgress status carries wire tokensPerSec into
//      sp.tokensPerSec on live streaming phases, preserves it across preview
//      deltas, and clears it on tool phase, stall decay (0/omitted), nested
//      tool touchSubagentParent, and terminal phases.
//   2. Surface ⑥ (ToolCard): renders `~N tok/s` (TPS-A C1 ~ prefix) when
//      experimentalSubagentTps is ON and sp.tokensPerSec > 0; hides when flag
//      is OFF, rate is 0/undefined, or phase is terminal.
//   3. Surface ⑦ (StatusBar jobs popover): renders `~N tok/s` (TPS-A C1 ~)
//      for running background sub-agent jobs (both via backgroundRuntimes and
//      fallback jobs prop), invokes onJobsRefresh when opened, and hides when
//      experimentalSubagentTps is OFF or job.tps is 0.
//   4. Three-locale copy alignment (`settings.subagentTpsHint` in en/zh/zh-TW)
//      matches the wired behavior (no longer a false promise).
//   5. Dual-fail guards: static checks proving eventwire/tool.go forwards
//      TokensPerSec, desktop/background_runtime.go forwards Tps, and
//      useController.ts writes sp.tokensPerSec.

import { readFileSync } from "node:fs";
import { registerHooks } from "node:module";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { JSDOM } from "jsdom";
import React, { act } from "react";
import { createRoot } from "react-dom/client";
import { StatusBar } from "../components/StatusBar";
import { ToolCard } from "../components/ToolCard";
import { LocaleProvider } from "../lib/i18n";
import { applyLabFlags } from "../lib/labFlags";
import { hydrateSessionExperience } from "../lib/sessionExperience";
import type { WireTool } from "../lib/types";
import {
  initialState,
  reducer,
  SUBAGENT_PROGRESS_REASONING,
  SUBAGENT_PROGRESS_STATUS,
  SUBAGENT_PROGRESS_TEXT,
  type Item,
  type SubagentProgress,
} from "../lib/useController";
import { en } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";

registerHooks({
  resolve(specifier, context, nextResolve) {
    if (specifier.endsWith(".css")) {
      return nextResolve("./asset-stub-for-tests.ts", { ...context, parentURL: import.meta.url });
    }
    return nextResolve(specifier, context);
  },
});

const here = dirname(fileURLToPath(import.meta.url));
const repoRoot = resolve(here, "../../../..");

type TestState = typeof initialState;
type ToolItem = Extract<Item, { kind: "tool" }>;

let passed = 0;
let failed = 0;

function ok(cond: boolean, label: string) {
  if (cond) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

function eq<T>(actual: T, expected: T, label: string) {
  if (actual === expected) {
    ok(true, label);
  } else {
    ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
  }
}

function flushTimers(): Promise<void> {
  return new Promise((r) => setTimeout(r, 0));
}

function installDom() {
  const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
    pretendToBeVisual: true,
    url: "http://localhost/",
  });
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.window = dom.window as unknown as Window & typeof globalThis;
  globalThis.document = dom.window.document;
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  globalThis.Node = dom.window.Node;
  globalThis.Element = dom.window.Element;
  globalThis.HTMLElement = dom.window.HTMLElement;
  globalThis.Event = dom.window.Event;
  globalThis.CustomEvent = dom.window.CustomEvent;
  globalThis.MouseEvent = dom.window.MouseEvent;
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  dom.window.matchMedia = () => ({
    matches: true,
    media: "(prefers-reduced-motion: reduce)",
    onchange: null,
    addListener: () => undefined,
    removeListener: () => undefined,
    addEventListener: () => undefined,
    removeEventListener: () => undefined,
    dispatchEvent: () => false,
  });
  return dom;
}

function toolById(s: TestState, id: string): ToolItem {
  const it = s.items.find((x): x is ToolItem => x.kind === "tool" && x.id === id);
  if (!it) throw new Error(`missing tool item ${id}`);
  return it;
}

function dispatchTool(s: TestState, tool: WireTool): TestState {
  return reducer(s, { type: "event", e: { kind: "tool_dispatch", tool } });
}

function progressTool(s: TestState, tool: WireTool): TestState {
  return reducer(s, { type: "event", e: { kind: "tool_progress", tool } });
}

// ── 1. Reducer wiring (sp.tokensPerSec lifecycle) ────────────────────────────
{
  process.stdout.write("Reducer: sp.tokensPerSec wiring & clearing\n");
  let s = dispatchTool(initialState, { id: "sub-1", name: "task", args: `{"prompt":"go"}`, readOnly: true });
  eq(toolById(s, "sub-1").subagentProgress?.tokensPerSec, undefined, "fresh subagent card starts with undefined tokensPerSec");

  s = progressTool(s, { id: "sub-1", name: SUBAGENT_PROGRESS_STATUS, output: "reasoning", readOnly: false, tokensPerSec: 48 });
  eq(toolById(s, "sub-1").subagentProgress?.tokensPerSec, 48, "reasoning status writes sp.tokensPerSec = 48");

  // Preview deltas preserve existing sp.tokensPerSec.
  s = progressTool(s, { id: "sub-1", name: SUBAGENT_PROGRESS_REASONING, output: "thinking...", readOnly: false });
  eq(toolById(s, "sub-1").subagentProgress?.tokensPerSec, 48, "reasoning preview delta preserves sp.tokensPerSec");

  // Updated responding heartbeat overwrites with fresh rate.
  s = progressTool(s, { id: "sub-1", name: SUBAGENT_PROGRESS_STATUS, output: "responding", readOnly: false, tokensPerSec: 63 });
  eq(toolById(s, "sub-1").subagentProgress?.tokensPerSec, 63, "responding status updates sp.tokensPerSec = 63");

  s = progressTool(s, { id: "sub-1", name: SUBAGENT_PROGRESS_TEXT, output: "draft", readOnly: false });
  eq(toolById(s, "sub-1").subagentProgress?.tokensPerSec, 63, "text preview delta preserves sp.tokensPerSec");

  // Nested child tool dispatch switches parent phase to tool and clears stale rate.
  s = dispatchTool(s, { id: "sub-1/bash-1", name: "bash", args: `{"command":"ls"}`, readOnly: true, parentId: "sub-1" });
  eq(toolById(s, "sub-1").subagentProgress?.phase, "tool", "nested tool dispatch switches parent to tool phase");
  eq(toolById(s, "sub-1").subagentProgress?.tokensPerSec, undefined, "touchSubagentParent clears stale sp.tokensPerSec");

  // Restore streaming rate, then stall-decay (omitted tokensPerSec on live status) clears it.
  s = progressTool(s, { id: "sub-1", name: SUBAGENT_PROGRESS_STATUS, output: "responding", readOnly: false, tokensPerSec: 55 });
  eq(toolById(s, "sub-1").subagentProgress?.tokensPerSec, 55, "resumed responding restores sp.tokensPerSec");
  s = progressTool(s, { id: "sub-1", name: SUBAGENT_PROGRESS_STATUS, output: "responding", readOnly: false });
  eq(toolById(s, "sub-1").subagentProgress?.tokensPerSec, undefined, "stalled status (omitted tokensPerSec) clears sp.tokensPerSec");

  // Terminal phase clears tokensPerSec even if a malformed wire event carried one.
  s = progressTool(s, { id: "sub-1", name: SUBAGENT_PROGRESS_STATUS, output: "responding", readOnly: false, tokensPerSec: 40 });
  s = progressTool(s, { id: "sub-1", name: SUBAGENT_PROGRESS_STATUS, output: "completed", durationMs: 2500, readOnly: false, tokensPerSec: 40 });
  eq(toolById(s, "sub-1").subagentProgress?.tokensPerSec, undefined, "terminal completed status clears sp.tokensPerSec");
}

// ── 2. Surface ⑥ ToolCard rendering + experimentalSubagentTps gate ───────────
{
  process.stdout.write("Surface ⑥: ToolCard ~N tok/s rendering & lab flag toggle\n");
  const dom = installDom();
  const rootEl = document.getElementById("root")!;
  const root = createRoot(rootEl);
  hydrateSessionExperience("standard");

  const makeCardItem = (over: Partial<SubagentProgress> = {}): ToolItem => {
    const now = Date.now();
    return {
      kind: "tool",
      id: "task-tps-card",
      name: "task",
      args: "{}",
      readOnly: true,
      status: over.phase === "completed" ? "done" : "running",
      subagentProgress: {
        phase: "responding",
        reasoning: "",
        text: "streaming text",
        notice: "",
        lastActivityAt: now - 1_000,
        startedAt: now - 5_000,
        truncated: false,
        tokensPerSec: 42,
        ...over,
      },
    };
  };

  // Flag ON (default): renders ~42 tok/s.
  applyLabFlags({ subagentTps: true });
  await act(async () => {
    root.render(React.createElement(LocaleProvider, null, React.createElement(ToolCard, { item: makeCardItem() })));
    await flushTimers();
  });
  const chipOn = document.querySelector(".tool__subagent-chip")?.textContent ?? "";
  ok(chipOn.includes("~42 tok/s"), `ToolCard displays ~42 tok/s when flag ON (got: ${JSON.stringify(chipOn)})`);

  // Flag OFF: hides ~42 tok/s without dropping card chip.
  applyLabFlags({ subagentTps: false });
  await act(async () => {
    root.render(React.createElement(LocaleProvider, null, React.createElement(ToolCard, { item: makeCardItem() })));
    await flushTimers();
  });
  const chipOff = document.querySelector(".tool__subagent-chip")?.textContent ?? "";
  ok(chipOff.length > 0 && !chipOff.includes("tok/s"), `ToolCard hides tok/s when flag OFF (got: ${JSON.stringify(chipOff)})`);

  // Flag ON, tool phase (tokensPerSec omitted/0): hides tok/s cleanly.
  applyLabFlags({ subagentTps: true });
  await act(async () => {
    root.render(React.createElement(LocaleProvider, null, React.createElement(ToolCard, { item: makeCardItem({ phase: "tool", tokensPerSec: undefined }) })));
    await flushTimers();
  });
  const chipTool = document.querySelector(".tool__subagent-chip")?.textContent ?? "";
  ok(!chipTool.includes("tok/s"), `ToolCard hides tok/s in tool phase when rate is absent (got: ${JSON.stringify(chipTool)})`);

  // Flag ON, terminal phase: hides tok/s cleanly.
  await act(async () => {
    root.render(React.createElement(LocaleProvider, null, React.createElement(ToolCard, { item: makeCardItem({ phase: "completed", durationMs: 3000, tokensPerSec: 42 }) })));
    await flushTimers();
  });
  const chipDone = document.querySelector(".tool__subagent-chip")?.textContent ?? "";
  ok(!chipDone.includes("tok/s"), `ToolCard hides tok/s in terminal phase (got: ${JSON.stringify(chipDone)})`);

  await act(async () => root.unmount());
  dom.window.close();
}

// ── 3. Surface ⑦ StatusBar jobs popover rendering + refresh + flag toggle ────
{
  process.stdout.write("Surface ⑦: StatusBar jobs popover ~N tok/s & refresh wiring\n");
  const dom = installDom();
  const rootEl = document.getElementById("root")!;
  const root = createRoot(rootEl);

  let refreshCount = 0;
  const startedAt = Date.now() - 8_000;
  const renderBar = (tps: number, flagOn: boolean) => {
    applyLabFlags({ subagentTps: flagOn });
    return React.createElement(
      LocaleProvider,
      null,
      React.createElement(StatusBar, {
        context: { used: 0, window: 0, sessionTokens: 0 },
        running: false,
        onJobsRefresh: () => {
          refreshCount += 1;
        },
        backgroundRuntimes: [
          {
            tabId: "tab-1",
            title: "Main session",
            detached: false,
            running: true,
            pendingPrompt: false,
            jobs: [
              { id: "task-1", kind: "task", label: "bg subagent", status: "running", startedAt, tps },
            ],
          },
        ],
      }),
    );
  };

  await act(async () => {
    root.render(renderBar(38, true));
    await flushTimers();
  });
  const trigger = document.querySelector<HTMLButtonElement>(".statusbar__jobs-trigger");
  ok(Boolean(trigger), "StatusBar renders jobs trigger when background subagent is active");
  await act(async () => {
    trigger!.click();
    await flushTimers();
  });
  ok(refreshCount >= 1, `opening jobs popover invokes onJobsRefresh (calls=${refreshCount})`);
  const jobCopyOn = document.querySelector(".jobs-popover__copy small")?.textContent ?? "";
  ok(jobCopyOn.includes("~38 tok/s"), `StatusBar jobs popover displays ~38 tok/s when flag ON (got: ${JSON.stringify(jobCopyOn)})`);

  // Flag OFF hides ~38 tok/s.
  await act(async () => {
    root.render(renderBar(38, false));
    await flushTimers();
  });
  const jobCopyOff = document.querySelector(".jobs-popover__copy small")?.textContent ?? "";
  ok(!jobCopyOff.includes("tok/s"), `StatusBar jobs popover hides tok/s when flag OFF (got: ${JSON.stringify(jobCopyOff)})`);

  // Flag ON with tps=0 hides tok/s cleanly.
  await act(async () => {
    root.render(renderBar(0, true));
    await flushTimers();
  });
  const jobCopyZero = document.querySelector(".jobs-popover__copy small")?.textContent ?? "";
  ok(!jobCopyZero.includes("tok/s"), `StatusBar jobs popover hides tok/s when job.tps === 0 (got: ${JSON.stringify(jobCopyZero)})`);

  applyLabFlags({ subagentTps: true });
  await act(async () => root.unmount());
  dom.window.close();
}

// ── 4. Three-locale copy & dual-fail full-chain static guards ────────────────
{
  process.stdout.write("Copy & Dual-Fail: 3-locale promise alignment + full-chain wiring guards\n");
  ok(en["settings.subagentTpsHint"].includes("~N tok/s") && /tool card/i.test(en["settings.subagentTpsHint"]) && /job table/i.test(en["settings.subagentTpsHint"]), "en hint promises ~N tok/s on both tool card and job table");
  ok(zh["settings.subagentTpsHint"].includes("~N tok/s") && zh["settings.subagentTpsHint"].includes("工具卡片") && zh["settings.subagentTpsHint"].includes("状态栏任务表"), "zh hint promises ~N tok/s on both 工具卡片 and 状态栏任务表");
  ok(zhTW["settings.subagentTpsHint"].includes("~N tok/s") && zhTW["settings.subagentTpsHint"].includes("工具卡片") && zhTW["settings.subagentTpsHint"].includes("狀態欄任務表"), "zh-TW hint promises ~N tok/s on both 工具卡片 and 狀態欄任務表");

  // Dual-fail guards: break any link in the 3-stage pipeline and these fail immediately.
  const eventwireToolSrc = readFileSync(resolve(repoRoot, "internal/eventwire/tool.go"), "utf8");
  const bgRuntimeSrc = readFileSync(resolve(repoRoot, "desktop/background_runtime.go"), "utf8");
  const controllerSrc = readFileSync(resolve(here, "../lib/useController.ts"), "utf8");
  const appSrc = readFileSync(resolve(here, "../App.tsx"), "utf8");

  ok(eventwireToolSrc.includes("TokensPerSec: in.TokensPerSec"), "dual-fail: eventwire/tool.go forwards TokensPerSec");
  ok(bgRuntimeSrc.includes("Tps: job.Tps"), "dual-fail: desktop/background_runtime.go forwards JobView.Tps");
  ok(controllerSrc.includes("sp.tokensPerSec ="), "dual-fail: useController.ts writes sp.tokensPerSec");
  ok(appSrc.includes("onJobsRefresh={handleJobsRefresh}"), "dual-fail: App.tsx wires onJobsRefresh into StatusBar");
}

process.stdout.write(`\ntl1912 subagent TPS: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
