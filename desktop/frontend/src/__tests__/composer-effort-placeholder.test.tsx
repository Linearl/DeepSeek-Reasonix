// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/composer-effort-placeholder.test.tsx
//
// tl2319 (P2): the composer effort control used to vanish entirely whenever
// EffortInfo had not landed yet (evict → switch back, runtime rebuild,
// hydration gap) — deepseek-class models visibly lost the control for seconds
// and it popped back in ("完成初始化就加载出来了"). The fix splits the old
// single hasEffort gate into two states, mirroring zcode's
// ThoughtLevelCycleControl (value missing → placeholder stays; vocabulary
// missing → return null):
//   1. value-level absence (effort === undefined — the backend ALWAYS returns
//      a defined EffortInfo, `supported:false` on unresolved entries, so
//      undefined strictly means "fetch in flight"): the control renders as a
//      disabled placeholder ("—", loading title) and NEVER disappears; when
//      the data lands the same container fills with the real value (破坏即红:
//      delayed EffortInfo injection asserts placeholder presence, then the
//      fill);
//   2. vocabulary-level absence (supported:false, or supported with an empty
//      vocabulary): the control stays hidden — an empty control on a model
//      that cannot do effort is noise.
// Suite 4 pins the three-locale copy for both new keys.

import { JSDOM } from "jsdom";

import { act } from "react";
import { createRoot } from "react-dom/client";
import { Composer } from "../components/Composer";
import { LocaleProvider } from "../lib/i18n";
import { ToastProvider } from "../lib/toast";
import { en } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";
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

function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) ok(true, label);
  else ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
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
      removeListener() {},
      addListener() {},
      dispatchEvent: () => false,
    }),
  });
  return dom;
}

async function renderComposer(props: Partial<Parameters<typeof Composer>[0]> = {}) {
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);
  let currentProps: Parameters<typeof Composer>[0] = {
    running: false,
    collaborationMode: "normal" as CollaborationMode,
    toolApprovalMode: "ask" as ToolApprovalMode,
    goal: "",
    cwd: "/repo",
    modelLabel: "deepseek-v4",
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
  const paint = async (nextProps: Partial<Parameters<typeof Composer>[0]> = {}) => {
    currentProps = { ...currentProps, ...nextProps };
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
  await paint();
  return { root, rerender: paint };
}

const deepseekEffortOptions = [
  { id: "low", name: "Low" },
  { id: "high", name: "High" },
];

// ── 1. 破坏即红·值级缺失：EffortInfo 强制延迟注入——占位全程可见，到位填值 ──
{
  const dom = installDom();
  const { root, rerender } = await renderComposer({
    // effort deliberately omitted: the init gap (evict → switch back / runtime
    // rebuild) — this is the exact shape the bug report captures.
  });

  // 空窗期：控件存在且是占位形态（不消失）。
  const container = document.querySelector(".composer-effort-control");
  ok(Boolean(container), "init gap: effort control EXISTS while EffortInfo is pending (was the bug: it vanished)");
  const trigger = document.querySelector<HTMLButtonElement>(".composer-effort-control button");
  ok(Boolean(trigger), "init gap: placeholder trigger renders");
  eq(trigger?.textContent?.trim(), en["composer.effortPlaceholder"], "init gap: trigger label is the placeholder mark");
  eq(trigger?.getAttribute("title"), en["composer.effortLoading"], "init gap: hover title announces the loading copy");
  eq(trigger?.getAttribute("aria-label"), en["composer.effortLoading"], "init gap: aria-label announces the loading copy");
  ok(trigger?.disabled ?? false, "init gap: placeholder is non-interactive");
  await act(async () => { trigger?.click(); await flushTimers(); });
  eq(document.querySelectorAll('[role="menuitemradio"]').length, 0, "init gap: clicking the placeholder never opens a menu");

  // 数据到位（延迟注入落定）：同一容器填值，控件不重挂。
  await rerender({ effort: { supported: true, current: "high", default: "high", levels: [], options: deepseekEffortOptions } });
  const filled = document.querySelector(".composer-effort-control");
  ok(filled === container, "value lands: SAME control container persists (no unmount/remount, no layout jump)");
  const liveTrigger = document.querySelector<HTMLButtonElement>(".composer-effort-control button");
  eq(liveTrigger?.textContent?.trim(), "High", "value lands: trigger shows the real level");
  ok(!(liveTrigger?.textContent?.includes(en["composer.effortPlaceholder"]) ?? true), "value lands: placeholder mark is gone");
  ok(!liveTrigger?.disabled, "value lands: control is interactive again");
  eq(liveTrigger?.getAttribute("title") ?? "", "", "value lands: loading title cleared (non-auto has no title)");

  // 值态菜单仍可用（回归护栏）。
  await act(async () => { liveTrigger?.click(); await flushTimers(); });
  eq(document.querySelectorAll('[role="menuitemradio"]').length, 3, "value lands: menu opens with auto + the two levels");

  await act(async () => root.unmount());
  dom.window.close();
}

// ── 2. 值级缺失的真身退场：注入 supported=false 后占位让位（如实隐藏）───────
{
  const dom = installDom();
  const { root, rerender } = await renderComposer();
  ok(Boolean(document.querySelector(".composer-effort-control")), "pending state renders the placeholder");
  // 空窗落定，模型根本不支持（entry 解析失败也回 supported:false）——占位退场。
  await rerender({ effort: { supported: false, current: "auto", default: "auto", levels: [] } });
  eq(document.querySelector(".composer-effort-control"), null, "unsupported model: placeholder steps aside once the truth arrives");
  await act(async () => root.unmount());
  dom.window.close();
}

// ── 3. 词汇表级缺失：维持隐藏（两个分支：supported=false / 词汇空）──────────
{
  const dom = installDom();
  const { root, rerender } = await renderComposer({
    effort: { supported: false, current: "auto", default: "auto", levels: [] },
  });
  eq(document.querySelector(".composer-effort-control"), null, "vocabulary-level absence (supported:false): control hidden");

  // supported=true 但词汇表为空（无 levels 无 options）——同样隐藏，不挂空控件。
  await rerender({ effort: { supported: true, current: "auto", default: "auto", levels: [] } });
  eq(document.querySelector(".composer-effort-control"), null, "vocabulary-level absence (supported with empty vocabulary): control hidden");

  await act(async () => root.unmount());
  dom.window.close();
}

// ── 4. 三语 locale：占位与「正在加载」文案齐 ────────────────────────────────
{
  for (const key of ["composer.effortPlaceholder", "composer.effortLoading"]) {
    const enValue = (en as Record<string, string>)[key];
    const zhValue = (zh as Record<string, string>)[key];
    const zhTWValue = (zhTW as Record<string, string>)[key];
    ok(typeof enValue === "string" && enValue.length > 0, `en has ${key}`);
    ok(typeof zhValue === "string" && zhValue.length > 0, `zh has ${key}`);
    ok(typeof zhTWValue === "string" && zhTWValue.length > 0, `zh-TW has ${key}`);
  }
  const zhLoading = (zh as Record<string, string>)["composer.effortLoading"];
  const zhTWLoading = (zhTW as Record<string, string>)["composer.effortLoading"];
  eq(zhLoading, "正在加载推理力度…", "zh loading copy matches the task wording");
  eq(zhTWLoading, "正在載入推理力度…", "zh-TW loading copy matches the task wording");
  eq((en as Record<string, string>)["composer.effortPlaceholder"], "—", "placeholder mark is the dash in en");
  eq(zhLoading.endsWith("…") && zhTWLoading.endsWith("…"), true, "loading copies end with the ellipsis (in-flight tone)");
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
