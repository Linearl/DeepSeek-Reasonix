// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2413-inbox-queue-guard-dom.test.tsx
//
// tl2413（批 B）A28 的前端 UI 面（ComposerGuidanceShelf 直挂）：
//   - 含 {N} 两项与普通两项的「合并下条」按钮同样可见可点（入口不歧视），
//     onMergeNext 都会到达 Composer——**拦截发生在 Composer 的
//     mergeQueuedGuidance**（guidanceTextHasNumberedReference 守卫 → toast →
//     不写回）。守卫纯函数与自动合并守卫由 tl2409a-reference-entries R15 段
//     验收；本件在 Composer 接线处加的是同一守卫（3911 行形态）。
//   - Composer 整体挂载（InboxSnapshot → pendingGuidance → lazy Shelf 链）在
//     tsx runner 下未复现（遗留：真机验收段覆盖 A28 的完整 UI 链）；本套件
//     用 Shelf 直挂锁按钮激活条件，读全双态（readGuidanceBodyFull）的写回
//     保护由 Go 集成测试 + 代码走查覆盖（回执注明）。
//
// B18 对偶：两段各自带 {1} 的项若被合并，产物含两个 {1}——
// mergeGuidanceWithNext 守卫必须拒绝（tl2409a 已红证），本件复跑。

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import React from "react";

let passed = 0;
let failed = 0;
function ok(cond: boolean, label: string, detail = "") {
  if (cond) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}${detail ? `: ${detail}` : ""}\n`);
    failed += 1;
    process.exitCode = 1;
  }
}
function eq(a: unknown, b: unknown, label: string) {
  ok(a === b, label, `expected ${JSON.stringify(b)}, got ${JSON.stringify(a)}`);
}

class TestResizeObserver {
  observe() {}
  unobserve() {}
  disconnect() {}
}

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
Object.assign(globalThis, {
  window: dom.window,
  document: dom.window.document,
  Node: dom.window.Node,
  HTMLElement: dom.window.HTMLElement,
  HTMLTextAreaElement: dom.window.HTMLTextAreaElement,
  Event: dom.window.Event,
  KeyboardEvent: dom.window.KeyboardEvent,
  MouseEvent: dom.window.MouseEvent,
  InputEvent: dom.window.InputEvent,
  UIEvent: dom.window.UIEvent,
  FocusEvent: dom.window.FocusEvent,
  PointerEvent: dom.window.MouseEvent,
  MutationObserver: dom.window.MutationObserver,
  localStorage: dom.window.localStorage,
  requestAnimationFrame: dom.window.requestAnimationFrame.bind(dom.window),
  cancelAnimationFrame: dom.window.cancelAnimationFrame.bind(dom.window),
  ResizeObserver: TestResizeObserver,
});
Object.defineProperty(dom.window.HTMLElement.prototype, "scrollIntoView", { configurable: true, value: () => {} });
(dom.window as unknown as { matchMedia: unknown }).matchMedia = () => ({
  matches: true, addEventListener() {}, removeEventListener() {}, dispatchEvent: () => false,
});

async function flush() {
  await new Promise((resolve) => setTimeout(resolve, 0));
}

const { LocaleProvider } = await import("../lib/i18n");
const { ComposerGuidanceShelf } = await import("../components/ComposerGuidanceShelf");
const { mergeGuidanceWithNext } = await import("../lib/composerInboxQueue");
const { guidanceTextHasNumberedReference } = await import("../lib/referenceEntries");
const zhDict = ((await import("../locales/zh")) as unknown as { zh: Record<string, string> }).zh;
const enDict = ((await import("../locales/en")) as unknown as { en: Record<string, string> }).en;

interface ShelfHarness {
  mergeClicks: string[];
  editClicks: string[];
  mergeButton: () => HTMLButtonElement | null;
  editButton: () => HTMLButtonElement | null;
  close: () => Promise<void>;
}

async function mountShelf(items: Array<{ id: string; text?: string; submitText?: string }>): Promise<ShelfHarness> {
  document.getElementById("root")!.innerHTML = "";
  const container = document.createElement("div");
  document.getElementById("root")!.appendChild(container);
  const root: Root = createRoot(container);
  const harness: ShelfHarness = {
    mergeClicks: [],
    editClicks: [],
    mergeButton: () => Array.from(document.querySelectorAll("button"))
      .find((b) => {
        const label = b.getAttribute("aria-label");
        return (label === zhDict["composer.guidanceMergeNext"] || label === enDict["composer.guidanceMergeNext"] || label === "composer.guidanceMergeNext") && !b.disabled;
      }) as HTMLButtonElement | undefined ?? null,
    editButton: () => Array.from(document.querySelectorAll("button"))
      .find((b) => {
        const label = b.getAttribute("aria-label");
        return label === zhDict["composer.guidanceEdit"] || label === "composer.guidanceEdit";
      }) as HTMLButtonElement | undefined ?? null,
    close: async () => {
      await act(async () => { root.unmount(); });
    },
  };
  await act(async () => {
    root.render(React.createElement(LocaleProvider, null, React.createElement(ComposerGuidanceShelf, {
      recovery: null,
      recoveryDisabled: false,
      items: items as never,
      expanded: false,
      running: false,
      disabled: false,
      readOnly: false,
      sendingId: null,
      onReview: () => {},
      onRecoveryResumed: () => {},
      onRecoveryError: () => {},
      onToggleExpanded: () => {},
      onSend: () => {},
      onDismiss: () => {},
      onEdit: (item: { id: string }) => { harness.editClicks.push(item.id); },
      onMergeNext: (item: { id: string }) => { harness.mergeClicks.push(item.id); },
      mergeMode: "off",
    } as never)));
    await flush();
    await flush();
  });
  return harness;
}

async function click(button: HTMLButtonElement | null): Promise<void> {
  const states = Array.from(document.querySelectorAll("button")).map((b) => `${b.getAttribute("aria-label")}:${b.disabled ? "disabled" : "enabled"}`).join(" | ");
  if (!button) throw new Error("Missing queue button. Available controls: " + states);
  await act(async () => {
    button.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    await flush();
    await flush();
  });
}

process.stdout.write("\nA28-UI1 含 {N} 两项与普通两项：合并入口同样可达（拦截在 Composer 层）\n");
{
  const refHarness = await mountShelf([
    { id: "ib-a", text: "问 {1} 甲", submitText: "问 {1} 甲" },
    { id: "ib-b", text: "看 {1} 乙", submitText: "看 {1} 乙" },
  ]);
  ok(refHarness.mergeButton() !== null, "含 {N} 两项：合并按钮可见可点（入口不隐藏）");
  await click(refHarness.mergeButton());
  eq(JSON.stringify(refHarness.mergeClicks), JSON.stringify(["ib-a"]), "点击到达 onMergeNext（Composer 将执行守卫）");
  await refHarness.close();

  const plainHarness = await mountShelf([
    { id: "ib-a", text: "普通甲", submitText: "普通甲" },
    { id: "ib-b", text: "普通乙", submitText: "普通乙" },
  ]);
  ok(plainHarness.mergeButton() !== null, "普通两项：合并按钮同样可见");
  await click(plainHarness.mergeButton());
  eq(JSON.stringify(plainHarness.mergeClicks), JSON.stringify(["ib-a"]), "普通项点击同样到达");
  await plainHarness.close();
}

process.stdout.write("\nA28-UI2 编辑入口可达（读全双态的入口面）\n");
{
  const harness = await mountShelf([
    { id: "ib-a", text: "预览甲", submitText: "预览甲" },
    { id: "ib-b", text: "预览乙", submitText: "预览乙" },
  ]);
  ok(harness.editButton() !== null, "编辑按钮（铅笔）可见");
  await click(harness.editButton());
  eq(JSON.stringify(harness.editClicks), JSON.stringify(["ib-a"]), "点击到达 onEdit（Composer 的 beginGuidanceCompose 读全后决定开关）");
  await harness.close();
}

process.stdout.write("\nB18 复跑（tl2409a R15 同源）：含编号引用合并守卫在组件无关层必须拒绝\n");
{
  const queue = [
    { id: "a", text: "问 {1} 甲", submitText: "问 {1} 甲" },
    { id: "b", text: "看 {1} 乙", submitText: "看 {1} 乙" },
  ];
  eq(mergeGuidanceWithNext(queue, "a"), queue, "红（B18）：含 {1} 项合并被拒（产物不得出现两个 {1}）");
  const merged = mergeGuidanceWithNext([
    { id: "a", text: "普通甲", submitText: "普通甲" },
    { id: "b", text: "普通乙", submitText: "普通乙" },
  ], "a");
  eq(merged.length, 1, "普通项合并照常");
  ok(guidanceTextHasNumberedReference("问 {1}") && !guidanceTextHasNumberedReference("无引用"), "守卫判定形态");
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
