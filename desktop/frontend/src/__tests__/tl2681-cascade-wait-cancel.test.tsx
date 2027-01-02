// Run: tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl2681-cascade-wait-cancel.test.tsx
//
// tl2681: the cascade-wait strip (tl2671) gains the delegate tab's cancel
// entry — a forwarded approval's bounded wait must be cancellable from the
// tab it parks on (tl2644 验收矩阵「委托等待有明确去向和取消入口」). The
// button rides the existing guidance-banner strip shape, the existing stop
// path (handleCancel → onCancel prop → targeted stop) and the existing
// composer.stop label — zero new dictionary keys, zero new CSS.
// ① delegated wait (waiting_user + pendingPrompt=false) → the strip carries
//    a cancel affordance labelled with the existing stop copy;
// ② clicking it drives the same cancel entry as the stop button (onCancel);
// ③ a local ask (pendingPrompt=true) → still no strip, hence no cancel entry
//    (the two waiting faces stay distinct).

import { JSDOM } from "jsdom";

import { act } from "react";
import type { CancelOutcome } from "../lib/inboxCancel";
import { createRoot } from "react-dom/client";
import { Composer } from "../components/Composer";
import { LocaleProvider, preloadLocale } from "../lib/i18n";
import { runtimeStateStore, type RuntimeProjection } from "../lib/runtimeStateStore";
import type { CollaborationMode, ToolApprovalMode } from "../lib/types";

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
    process.exitCode = 1;
  }
}

function flushTimers(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 0));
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
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  Object.defineProperty(dom.window.navigator, "language", { configurable: true, value: "zh-CN" });
  globalThis.Node = dom.window.Node;
  globalThis.HTMLElement = dom.window.HTMLElement;
  globalThis.HTMLTextAreaElement = dom.window.HTMLTextAreaElement;
  globalThis.Event = dom.window.Event;
  globalThis.CustomEvent = dom.window.CustomEvent;
  globalThis.KeyboardEvent = dom.window.KeyboardEvent;
  globalThis.InputEvent = dom.window.InputEvent;
  globalThis.MouseEvent = dom.window.MouseEvent;
  globalThis.PointerEvent = dom.window.MouseEvent as unknown as typeof PointerEvent;
  globalThis.MutationObserver = dom.window.MutationObserver;
  globalThis.File = dom.window.File;
  globalThis.FileReader = dom.window.FileReader;
  globalThis.localStorage = dom.window.localStorage;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  globalThis.ResizeObserver = TestResizeObserver;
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

function stubBridge() {
  const w = window as unknown as { go?: { main?: { App?: unknown } } };
  const base: Record<string, unknown> = {
    Commands: async () => [],
    Models: async () => [],
    ModelsForTab: async () => [],
    SlashArgs: async () => ({ items: [], from: 0 }),
  };
  w.go = { main: { App: new Proxy(base, { get: (target, key) => (typeof key === "string" && key in target ? target[key] : async () => ({})) }) } };
}

type ComposerProps = Partial<Parameters<typeof Composer>[0]>;

async function renderComposer(props: ComposerProps = {}) {
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);
  const currentProps: Parameters<typeof Composer>[0] = {
    running: true,
    tabId: "tab-cascade",
    collaborationMode: "normal" as CollaborationMode,
    toolApprovalMode: "ask" as ToolApprovalMode,
    goal: "",
    cwd: "/repo",
    modelLabel: "mimo-v2.6",
    onSend: () => {},
    onCancel: async () => ({ discardedItemIds: [] }) satisfies CancelOutcome,
    onCycleMode: () => {},
    onSetMode: () => {},
    onSetCollaborationMode: async (_mode: unknown) => true,
    onSetToolApprovalMode: () => {},
    onToggleYoloApprovalMode: () => {},
    onClearGoal: () => {},
    onSwitchModel: async (_name: string) => true,
    onSetEffort: () => {},
    ready: true,
    ...props,
  };
  await act(async () => {
    root.render(
      <LocaleProvider>
        <Composer {...currentProps} />
      </LocaleProvider>,
    );
    await flushTimers();
  });
  return { root };
}

function cascadeProjection(turnStatus: string, pendingPrompt: boolean): RuntimeProjection {
  return {
    epoch: "tl2681",
    revision: 1,
    sessions: [{
      tabId: "tab-cascade",
      scope: "",
      workspaceRoot: "",
      topicId: "",
      sessionPath: "",
      sessionGeneration: 1,
      open: true,
      remote: false,
      freshness: "synced" as const,
      state: {
        schemaVersion: 1, runtimeEpoch: "e", revision: 1, phase: "executing" as const, running: true,
        turnId: "turn-1", turnStatus, turnEventSeq: 1, pendingPrompt,
        cancelRequested: false, cancellable: true, backgroundJobs: 0, activity: "thinking",
      },
    }],
    topics: [],
  };
}

async function commitProjection(projection: RuntimeProjection) {
  await act(async () => {
    runtimeStateStore.commit(projection);
    runtimeStateStore.flush();
    await flushTimers();
  });
}

async function clearProjection() {
  await commitProjection({ epoch: "tl2681-empty", revision: 0, sessions: [], topics: [] });
}

function bannerButton(): HTMLButtonElement | undefined {
  return document.querySelector<HTMLButtonElement>("[data-testid=\"composer-cascade-wait-banner\"] .composer-guidance-edit-banner__cancel") ?? undefined;
}

function clickButton(button: HTMLButtonElement) {
  button.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
}

// ── ① delegated wait → strip with the cancel affordance (existing stop copy) ──
{
  const dom = installDom();
  await preloadLocale("zh");
  stubBridge();
  await clearProjection();
  const cancelCalls: string[][] = [];
  const { root } = await renderComposer({
    onCancel: async (itemIds: string[]) => {
      cancelCalls.push([...itemIds]);
      return { discardedItemIds: [] } satisfies CancelOutcome;
    },
  });
  await commitProjection(cascadeProjection("waiting_user", false));
  const button = bannerButton();
  ok(Boolean(button), "delegated wait → the strip carries a cancel button");
  ok(button?.textContent?.includes("停止") === true, `cancel entry reuses the existing stop copy → ${button?.textContent}`);
  ok(button?.disabled === false, "cancel entry is armed while the wait is cancellable");

  // ── ② clicking it drives the same cancel entry as the stop button ──
  await act(async () => {
    clickButton(button!);
    await flushTimers();
  });
  ok(cancelCalls.length === 1, `clicking the strip's cancel entry fires the stop path exactly once → ${cancelCalls.length} call(s)`);

  await act(async () => root.unmount());
  dom.window.close();
}

// ── ③ local ask (pendingPrompt=true) → no strip, hence no cancel entry ──
{
  const dom = installDom();
  await preloadLocale("zh");
  stubBridge();
  await clearProjection();
  const { root } = await renderComposer();
  await commitProjection(cascadeProjection("waiting_user", true));
  ok(bannerButton() === undefined, "local ask (panel on screen) → no strip and no cancel entry (两等待面不混淆)");
  await act(async () => root.unmount());
  dom.window.close();
}

process.stdout.write(`\ntl2681-cascade-wait-cancel: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exitCode = 1;
