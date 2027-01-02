// Run: tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl2671-cascade-wait-banner.test.tsx
//
// tl2671: the composer-top cascade-wait strip. markCascadeWaitBegin stamps
// TurnWaitingUser into the ledger while deliberately skipping the live
// stream, so the runtime snapshot (turnStatus="waiting_user" with NO pending
// prompt) is the only local signal — pinned here through the real store →
// useRuntimeSession → Composer path:
// ① delegated wait (waiting_user + pendingPrompt=false) → the strip appears
//    with the localized copy (what it waits on / elapsed / free to do else);
// ② the turn leaves waiting_user → the strip disappears (no sticky residue);
// ③ a local ask (same status, pendingPrompt=true, panel on screen) → no strip
//    (the two waiting faces must not blur);
// ④ no runtime projection at all → no strip.
//
// 挂载/桥桩模式与 composer-audio-gate-toast.test.tsx 同款（window.go.main.App
// 直挂 + Proxy 兜底）；runtime 投影直接 commit 进生产单例 runtimeStateStore
// 后 flush（batchMs=400 的合批窗口对同步断言不可用）。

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
  // 文案断言走 zh：覆写 navigator.language 让 detectLocale 落 zh-CN（同
  // composer-audio-gate-toast 的做法）。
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
  // 挂载路径的其余桥调用（per-tab 状态、修复会话目录等）Proxy 兜底 async
  // no-op——断言只落在 runtimeStateStore 驱动的 banner 渲染上。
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
    epoch: "tl2671",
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

// runtimeStateStore 是生产单例（batchMs=400）且跨场景存活——每个场景挂载前
// 先清成空投影，上一场景的 session（同名 tabId）不得污染下一场景的挂载态。
async function clearProjection() {
  await commitProjection({ epoch: "tl2671-empty", revision: 0, sessions: [], topics: [] });
}

function bannerLabel(): string | undefined {
  return document.querySelector("[data-testid=\"composer-cascade-wait-banner\"] .composer-guidance-edit-banner__label")?.textContent ?? undefined;
}

// ── ④ 初始无投影 → 无状态条 ──────────────────────────────────────────
{
  const dom = installDom();
  await preloadLocale("zh");
  stubBridge();
  await clearProjection();
  const { root } = await renderComposer();
  ok(bannerLabel() === undefined, "no runtime projection → no cascade-wait strip");
  await act(async () => root.unmount());
  dom.window.close();
}

// ── ① 级联等待快照 → 状态条出现且文案齐三语义 ────────────────────────
{
  const dom = installDom();
  await preloadLocale("zh");
  stubBridge();
  await clearProjection();
  const { root } = await renderComposer();
  await commitProjection(cascadeProjection("waiting_user", false));
  const label = bannerLabel();
  ok(Boolean(label), "delegated wait (waiting_user, no pending prompt) → the strip appears");
  ok(Boolean(label?.includes("正在等待上级会话审批")), `strip says what the turn waits on → ${label}`);
  ok(Boolean(label?.includes("已等待")), `strip carries the elapsed reading → ${label}`);
  ok(Boolean(label?.includes("10 分钟")), `strip carries the ~10 min bound (DefaultCascadeAskWait 口径) → ${label}`);
  ok(Boolean(label?.includes("可先做别的")), `strip says the user may do something else → ${label}`);
  await act(async () => root.unmount());
  dom.window.close();
}

// ── ② turnStatus 离开 waiting_user → 状态条消失（无粘性残留）─────────
{
  const dom = installDom();
  await preloadLocale("zh");
  stubBridge();
  await clearProjection();
  const { root } = await renderComposer();
  await commitProjection(cascadeProjection("waiting_user", false));
  ok(Boolean(bannerLabel()), "delegated wait → strip appears");
  await commitProjection(cascadeProjection("in_progress", false));
  ok(bannerLabel() === undefined, "turn resumed (in_progress) → strip gone, no sticky residue");
  await commitProjection(cascadeProjection("waiting_user", false));
  ok(Boolean(bannerLabel()), "a second delegated wait lights the strip again");
  await commitProjection(cascadeProjection("done", false));
  ok(bannerLabel() === undefined, "turn terminal → strip gone");
  await act(async () => root.unmount());
  dom.window.close();
}

// ── ③ 本地 ask（同状态、有面板）→ 不误报状态条 ──────────────────────
{
  const dom = installDom();
  await preloadLocale("zh");
  stubBridge();
  await clearProjection();
  const { root } = await renderComposer();
  await commitProjection(cascadeProjection("waiting_user", true));
  ok(bannerLabel() === undefined, "local ask (pendingPrompt=true, panel on screen) → no strip (两等待面不混淆)");
  await act(async () => root.unmount());
  dom.window.close();
}

process.stdout.write(`\ntl2671-cascade-wait-banner: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exitCode = 1;
