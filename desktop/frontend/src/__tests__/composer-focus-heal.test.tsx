// Run: node scripts/tsx-test.mjs src/__tests__/composer-focus-heal.test.tsx
//
// 任务 276 修复 b / tl 1910（composer 焦点自愈）行为验收：
//  1) 用户主动失焦（enabled 态 blur 在案）后，禁用翻转不归还焦点——自愈绝不和
//     用户抢焦点；
//  2) 禁用→恢复可用循环（含 readOnly 翻转与连续双周期）：现代 Chromium 与新版
//     JSDOM 均在 disabled 时把焦点逐至 body 并异步派发 blur（ta.disabled===true
//     且 relatedTarget==null）；onBlur 区分禁用逐焦与用户失焦，enable 后焦点
//     自愈归位并落 composer-focus 探针；
//  3) 破坏即红对偶用例：
//     3a) 禁用期间用户点到其他控件→启用时让位且清旧标记（后续禁用翻转不误抢）；
//     3b) 禁用态下显式焦点转移（relatedTarget !== null）不算禁用逐焦，清标记；
//     3c) 初始 disabled=true 挂载后翻 false（从未聚焦）不抢焦点；
//  4) 三探针与修复点在源码落位（412 同款源码锚点检查，desktop.log 走
//     reportFrontendLog 的 4MB 滚动通道）。

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { Composer } from "../components/Composer";
import { drainFrontendLogRing, peekFrontendLogRing } from "../lib/frontendLog";
import { LocaleProvider } from "../lib/i18n";
import { ToastProvider } from "../lib/toast";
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
  }
}

function flushTimers(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 0));
}

async function frames(n: number): Promise<void> {
  for (let i = 0; i < n; i += 1) {
    await act(async () => {
      await new Promise((resolve) => requestAnimationFrame(() => resolve(undefined)));
      await flushTimers();
    });
  }
}

class TestResizeObserver {
  observe() {}
  unobserve() {}
  disconnect() {}
}

function focusHealLogs(): string[] {
  return peekFrontendLogRing()
    .filter((line) => line.startsWith("[frontend:composer-focus] "))
    .map((line) => line.slice("[frontend:composer-focus] ".length));
}

function installDom() {
  drainFrontendLogRing();
  const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div><button id=\"elsewhere\" type=\"button\">elsewhere</button></body></html>", {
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
  globalThis.HTMLTextAreaElement = dom.window.HTMLTextAreaElement;
  globalThis.Event = dom.window.Event;
  globalThis.FocusEvent = dom.window.FocusEvent;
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

type ComposerProps = Parameters<typeof Composer>[0];

async function renderComposer(initial?: Partial<ComposerProps>) {
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);
  let currentProps: ComposerProps = {
    running: false,
    collaborationMode: "normal" as CollaborationMode,
    toolApprovalMode: "ask" as ToolApprovalMode,
    goal: "",
    cwd: "/repo",
    modelLabel: "mimo-v2.6",
    onSend: () => {},
    onCancel: () => undefined,
    onCycleMode: () => {},
    onSetMode: () => {},
    onSetCollaborationMode: () => {},
    onSetToolApprovalMode: () => {},
    onToggleYoloApprovalMode: () => {},
    onClearGoal: () => {},
    onSwitchModel: () => {},
    onSetEffort: () => {},
    ready: true,
    ...initial,
  };
  const rerender = async (next?: Partial<ComposerProps>) => {
    currentProps = { ...currentProps, ...next };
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
  };
  await rerender();
  return { root, rerender };
}

function composerInput(): HTMLTextAreaElement {
  const ta = document.getElementById("composer-input");
  if (!(ta instanceof HTMLTextAreaElement)) throw new Error("composer textarea missing");
  return ta;
}

function elsewhereButton(): HTMLButtonElement {
  const btn = document.getElementById("elsewhere");
  if (!(btn instanceof HTMLButtonElement)) throw new Error("elsewhere button missing");
  return btn;
}

async function focusElement(el: HTMLElement): Promise<void> {
  await act(async () => {
    el.focus();
    await flushTimers();
  });
}

async function blurElement(el: HTMLElement): Promise<void> {
  await act(async () => {
    el.blur();
    await flushTimers();
  });
}

console.log("\n任务 276 / tl 1910 composer 焦点自愈（禁用逐焦区分 + disable-flip）");

// 1) 用户主动 blur 后，禁用循环不抢焦点。
{
  const dom = installDom();
  const { rerender } = await renderComposer();
  const ta = composerInput();
  await focusElement(ta);
  ok(document.activeElement === ta, "focus lands on the composer textarea");
  await blurElement(ta); // 用户离开：enabled 态 blur 事件在案，wasFocused=false
  await rerender({ disabled: true });
  await rerender({ disabled: false });
  await frames(4);
  ok(document.activeElement !== ta, "no focus steal after a user-initiated blur + disable cycle");
  ok(
    !focusHealLogs().includes("focus restored after disable flip"),
    "no disable-flip heal probe logged after a user-initiated blur",
  );
  dom.window.close();
}

// 2) 禁用→恢复可用循环：即便 JSDOM/Chromium 在 disabled 时逐焦到 body 并派发
//    blur（ta.disabled===true, relatedTarget===null），enable 后焦点仍自愈归位。
{
  const dom = installDom();
  const { rerender } = await renderComposer();
  const ta = composerInput();
  await focusElement(ta);
  await rerender({ disabled: true });
  await frames(2);
  ok(composerInput().disabled, "disable cycle takes effect on the textarea");
  ok(document.activeElement === document.body, "disable evicts focus to body in jsdom (reproducing browser focus-fixup)");
  await rerender({ disabled: false });
  await frames(4);
  ok(document.activeElement === composerInput(), "focus stays on the composer across a disable cycle");
  ok(
    focusHealLogs().includes("focus restored after disable flip"),
    "disable-flip heal emits composer-focus restore probe",
  );
  dom.window.close();
}

// 2b) readOnly 翻转同样将 textarea 置 disabled，恢复后自愈归位。
{
  const dom = installDom();
  const { rerender } = await renderComposer();
  const ta = composerInput();
  await focusElement(ta);
  await rerender({ readOnly: true });
  await frames(2);
  ok(composerInput().disabled && document.activeElement === document.body, "readOnly disables textarea and evicts focus to body");
  await rerender({ readOnly: false });
  await frames(4);
  ok(document.activeElement === composerInput(), "focus heals after a readOnly flip cycle");
  ok(
    focusHealLogs().includes("focus restored after disable flip"),
    "readOnly-flip heal emits composer-focus restore probe",
  );
  dom.window.close();
}

// 2c) 连续两次禁用翻转循环：第 1 次自愈后聚焦标记保持有效，第 2 次同样自愈。
{
  const dom = installDom();
  const { rerender } = await renderComposer();
  const ta = composerInput();
  await focusElement(ta);
  await rerender({ disabled: true });
  await frames(2);
  await rerender({ disabled: false });
  await frames(4);
  ok(document.activeElement === composerInput(), "focus heals on the first disable cycle");
  await rerender({ disabled: true });
  await frames(2);
  ok(document.activeElement === document.body, "second disable cycle also evicts focus to body");
  await rerender({ disabled: false });
  await frames(4);
  ok(document.activeElement === composerInput(), "focus heals on the second consecutive disable cycle");
  ok(
    focusHealLogs().filter((msg) => msg === "focus restored after disable flip").length === 2,
    "two consecutive disable cycles emit two restore probes",
  );
  dom.window.close();
}

// 3a) 对偶用例（破坏即红）：禁用期间用户点到其他控件 → 启用时让位，且立即清
//     掉旧曾聚焦标记，确保用户随后离开该控件再遇到下一次禁用翻转时绝不误抢。
{
  const dom = installDom();
  const { rerender } = await renderComposer();
  const ta = composerInput();
  const btn = elsewhereButton();
  await focusElement(ta);
  await rerender({ disabled: true });
  await frames(2);
  await focusElement(btn);
  await rerender({ disabled: false });
  await frames(4);
  ok(document.activeElement === btn, "yields to another control focused while disabled");
  ok(
    !focusHealLogs().includes("focus restored after disable flip"),
    "no restore probe when yielding to another control",
  );
  await blurElement(btn);
  ok(document.activeElement === document.body, "after leaving the other control focus rests on body");
  await rerender({ disabled: true });
  await frames(2);
  await rerender({ disabled: false });
  await frames(4);
  ok(document.activeElement !== composerInput(), "cleared stale focus mark prevents focus steal on a later disable cycle");
  ok(
    !focusHealLogs().includes("focus restored after disable flip"),
    "no stale restore probe on a later disable cycle after yielding",
  );
  dom.window.close();
}

// 3b) 对偶用例（破坏即红）：禁用态下焦点显式转往其他控件（blur 带非空
//     relatedTarget）不视作禁用逐焦，必须清掉曾聚焦标记。
{
  const dom = installDom();
  const { rerender } = await renderComposer();
  const ta = composerInput();
  const btn = elsewhereButton();
  await focusElement(ta);
  await rerender({ disabled: true });
  await frames(2);
  // 模拟禁用瞬窗内焦点明确移交至其他交互控件（relatedTarget !== null），
  // 随后该控件又离开使 activeElement 回到 body。
  await act(async () => {
    ta.dispatchEvent(new FocusEvent("blur", { relatedTarget: btn }));
    await flushTimers();
  });
  await rerender({ disabled: false });
  await frames(4);
  ok(
    document.activeElement !== composerInput(),
    "blur with explicit relatedTarget while disabled clears focus mark (no focus steal)",
  );
  ok(
    !focusHealLogs().includes("focus restored after disable flip"),
    "no restore probe after explicit relatedTarget handoff while disabled",
  );
  dom.window.close();
}

// 3c) 初始 disabled=true 挂载（从未聚焦）→ 翻 false 时绝不抢焦点。
{
  const dom = installDom();
  const { rerender } = await renderComposer({ disabled: true });
  await rerender({ disabled: false });
  await frames(4);
  ok(document.activeElement !== composerInput(), "no focus steal when enabling a composer that mounted disabled");
  ok(
    !focusHealLogs().includes("focus restored after disable flip"),
    "no restore probe when enabling an unfocused composer",
  );
  dom.window.close();
}

// 4) 源码锚点：三探针 + 兜底重试 + 禁用自愈全部落位（grep composer-focus 即可对链）。
{
  const here = fileURLToPath(new URL(".", import.meta.url));
  const read = (p: string) => readFileSync(here + "../" + p, "utf8").replace(/\r\n/g, "\n");
  const composerSrc = read("components/Composer.tsx");
  const guardSrc = read("lib/useComposerImeGuard.ts");
  const has = (src: string, needle: string) => src.includes(needle);

  ok(has(composerSrc, "\"composer-focus\""), "probe channel feature=composer-focus (desktop.log)");
  ok(has(composerSrc, "draft epoch bumped"), "probe 1: epoch bump logged with from -> to keys");
  ok(has(composerSrc, "focus restore cancelled by draft epoch"), "probe 3: restore-cancelled logged");
  ok(has(guardSrc, "ime composition interrupted by focus loss"), "probe 2a: composition broken by focus loss");
  ok(has(guardSrc, "ime composition interrupted by unmount"), "probe 2b: composition broken by unmount");
  ok(has(composerSrc, "focus restore exhausted retries"), "fix b: bounded retry exhaust probe");
  ok(has(composerSrc, "focus restored after disable flip"), "fix b: disable-flip heal probe");
  ok(has(composerSrc, "reportFrontendLog"), "probes route through reportFrontendLog (4MB rolling channel)");
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
