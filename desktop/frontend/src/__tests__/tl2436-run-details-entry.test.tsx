// Run: tsx src/__tests__/tl2436-run-details-entry.test.tsx
//
// tl2436 验收②：「⋯ 6」一类不明入口明确为「运行详情」。
//   - run strip 展开开关的可见文本不再是裸计数（/^⋯\s*\d+$/），而是
//     「⋯ 运行详情」（en 字典 Run details，三语键 composer.runStripDetails 既有）。
//   - aria-label/title 既有「运行详情」语义保持；展开/折叠记忆（localStorage
//     单键）不回归——tl1508b 既有行为钉住。

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { Composer } from "../components/Composer";
import { LocaleProvider } from "../lib/i18n";
import { ToastProvider } from "../lib/toast";
import {
  __resetComposerRunStripPreferenceForTests,
  getComposerRunStripExpanded,
} from "../lib/composerRunStripPreference";
import type { CollaborationMode, ToolApprovalMode } from "../lib/types";

const STORAGE_KEY = "reasonix-composer-run-strip-expanded";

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
  static instances: TestResizeObserver[] = [];
  constructor() {
    TestResizeObserver.instances.push(this);
  }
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
  TestResizeObserver.instances = [];
  globalThis.ResizeObserver = TestResizeObserver as unknown as typeof ResizeObserver;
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

type ComposerProps = Parameters<typeof Composer>[0];

async function renderComposer(props: Partial<ComposerProps> = {}) {
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);
  const currentProps: ComposerProps = {
    running: true,
    turnStartAt: Date.now(),
    turnTokens: 150,
    currentToolLabel: "write_file",
    collaborationMode: "normal" as CollaborationMode,
    toolApprovalMode: "ask" as ToolApprovalMode,
    goal: "",
    cwd: "/repo",
    modelLabel: "DeepSeek-R1",
    onSend: () => {},
    onCancel: async () => ({ discardedItemIds: [] }),
    onCycleMode: () => {},
    onSetMode: () => {},
    onSetCollaborationMode: () => {},
    onSetToolApprovalMode: () => {},
    onToggleYoloApprovalMode: () => {},
    onClearGoal: () => {},
    onPauseGoal: () => {},
    onResumeGoal: () => {},
    onSwitchModel: () => true,
    onSetEffort: () => {},
    ready: true,
    ...props,
  };
  await act(async () => {
    root.render(
      <LocaleProvider>
        <ToastProvider>
          <Composer {...currentProps} />
        </ToastProvider>
      </LocaleProvider>,
    );
    await flushTimers();
  });
  return { root };
}

function queryMore() {
  return document.querySelector(".composer-run-strip__more") as HTMLButtonElement | null;
}

console.log("\ntl2436 运行详情入口明确化（⋯ N → ⋯ 运行详情）");

// ① 可见文本明确为「运行详情」，不再是裸计数。
{
  const dom = installDom();
  __resetComposerRunStripPreferenceForTests();
  const { root } = await renderComposer();

  const more = queryMore();
  ok(more !== null, "运行中 strip 渲染展开开关");
  const text = more?.textContent ?? "";
  ok(/Run details/i.test(text), `可见文本含「运行详情」（en: Run details），实际="${text}"`);
  ok(!/^⋯\s*\d+$/.test(text), "反例：不再是「⋯ 数字」裸计数形态");
  ok(
    more?.getAttribute("aria-label") === "Run details",
    "aria-label 仍是「运行详情」（既有键不动）",
  );
  ok(more?.getAttribute("title") === "Run details", "title 仍是「运行详情」");

  // ② 开关开合行为不回归（展开记忆路径复验，tl1508b 既有语义）。
  await act(async () => {
    more?.click();
    await flushTimers();
  });
  ok(more?.getAttribute("aria-expanded") === "true", "点击展开（aria-expanded=true）");
  ok(localStorage.getItem(STORAGE_KEY) === "expanded", "展开选择落盘（localStorage 单键不变）");
  ok(getComposerRunStripExpanded() === true, "store 读出展开态");
  await act(async () => {
    more?.click();
    await flushTimers();
  });
  ok(localStorage.getItem(STORAGE_KEY) === "folded", "折叠选择同样落盘");

  await act(async () => {
    root.unmount();
  });
  dom.window.close();
}

process.stdout.write(`\n${passed} passed, ${failed} failed, ${passed + failed} total\n`);
if (failed > 0) process.exitCode = 1;
