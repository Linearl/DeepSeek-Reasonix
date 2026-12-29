// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2413-edit-replay-dom.test.tsx
//
// tl2413（批 B）A26 的 DOM 面：编辑重发 replay 退化的停靠——不回退、不提交、
// 编辑稿保留、警示条出现、两个显式选择可用。竞态/偶发类路径同条件 ×3（A26
// 「失败重试」形态归偶发族）。

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import React from "react";
import type { AppBindings } from "../lib/bridge";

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
  MutationObserver: dom.window.MutationObserver,
  localStorage: dom.window.localStorage,
  requestAnimationFrame: dom.window.requestAnimationFrame.bind(dom.window),
  cancelAnimationFrame: dom.window.cancelAnimationFrame.bind(dom.window),
});
Object.defineProperty(dom.window.HTMLElement.prototype, "scrollIntoView", { configurable: true, value: () => {} });
Object.defineProperty(dom.window.HTMLElement.prototype, "attachEvent", { configurable: true, value: () => {} });
Object.defineProperty(dom.window.HTMLElement.prototype, "detachEvent", { configurable: true, value: () => {} });
(dom.window as unknown as { matchMedia: unknown }).matchMedia = () => ({
  matches: true, addEventListener() {}, removeEventListener() {}, dispatchEvent: () => false,
});
// Message 组件经 app 桥读附件图；编辑场景不触发，但挂载面要存在。
const attachmentBridge: Pick<AppBindings, "AttachmentDataURL" | "ChannelAttachmentDataURL"> = {
  AttachmentDataURL: async () => "data:,",
  ChannelAttachmentDataURL: async () => "data:,",
};
Object.assign(dom.window, {
  go: {
    main: {
      App: new Proxy(attachmentBridge, {
        get: (target, prop: PropertyKey) => (prop in target ? Reflect.get(target, prop) : async () => null),
      }),
    },
  },
});

async function flush() {
  await new Promise((resolve) => setTimeout(resolve, 0));
}

const { LocaleProvider } = await import("../lib/i18n");
const { UserMessage } = await import("../components/Message");

const zhDict = ((await import("../locales/zh")) as unknown as { zh: Record<string, string> }).zh;
const POINTER = zhDict["composer.sessionPointerEntry"]
  .replace("{title}", "联网调研1").replace("{contactId}", "sc_1").replace("{topicId}", "topic_1");

let root: Root | null = null;

interface EditHarness {
  onEditCalls: Array<{ turn: number; display: string; submit?: string }>;
  onVisibleCalls: Array<{ display: string; submit: string }>;
  textarea: () => HTMLTextAreaElement;
  warning: () => Element | null;
  submitButton: () => HTMLButtonElement | null;
  stayButton: () => HTMLButtonElement | null;
  visibleOnlyButton: () => HTMLButtonElement | null;
  close: () => Promise<void>;
}

async function mountEditor(params: { display: string; submit: string }): Promise<EditHarness> {
  document.getElementById("root")!.innerHTML = "";
  const container = document.createElement("div");
  document.getElementById("root")!.appendChild(container);
  root = createRoot(container);
  const harness: EditHarness = {
    onEditCalls: [],
    onVisibleCalls: [],
    textarea: () => document.querySelector(".msg-edit__input") as HTMLTextAreaElement,
    warning: () => document.querySelector('[data-testid="edit-replay-degraded"]'),
    submitButton: () => Array.from(document.querySelectorAll(".msg-edit__btn--primary")).pop() as HTMLButtonElement | null,
    stayButton: () => Array.from(document.querySelectorAll(".msg-edit__replay-warning-actions button"))
      .find((b) => b.textContent === zhDict["msg.editReplayStayEditing"]) as HTMLButtonElement | undefined ?? null,
    visibleOnlyButton: () => Array.from(document.querySelectorAll(".msg-edit__replay-warning-actions button"))
      .find((b) => b.textContent === zhDict["msg.editReplaySendVisibleOnly"]) as HTMLButtonElement | undefined ?? null,
    close: async () => {
      await act(async () => { root?.unmount(); });
      root = null;
    },
  };
  const el = React.createElement(
    LocaleProvider,
    null,
    React.createElement(UserMessage, {
      text: params.display,
      submitText: params.submit,
      turn: 3,
      onEdit: (turn: number, display: string, submit?: string) => {
        harness.onEditCalls.push({ turn, display, submit });
        return true;
      },
      onSendVisibleOnly: (display: string, submit: string) => {
        harness.onVisibleCalls.push({ display, submit });
        return true;
      },
    } as never),
  );
  await act(async () => {
    root!.render(el);
    await flush();
  });
  // 进入编辑态（铅笔钮）。
  const pencil = Array.from(document.querySelectorAll("button")).find((b) => (b.getAttribute("aria-label") ?? b.textContent ?? "").includes("编辑") || b.querySelector("svg.lucide-pencil"));
  ok(pencil !== null, "编辑入口（铅笔钮）可见");
  await act(async () => {
    pencil!.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    await flush();
  });
  ok(harness.textarea() !== null, "编辑区 textarea 挂载");
  return harness;
}

async function typeDraft(harness: EditHarness, value: string): Promise<void> {
  // React 19 + jsdom 的合成 input 事件在 IE polyfill 分支上不稳定（实测：
  // attachEvent stub 下 getNodeFromInstance 抛 null.tag，裸 input/key 序列
  // 时灵时不灵）。这里直接调 fiber 的 onChange——受控更新与真实输入同一条
  // 代码路径（updateDraftText → setDraftText），只绕过事件分发本身。真实
  // 键入路径由 Windows 桌面真机验收覆盖（A26 真机段）。
  const area = harness.textarea();
  const fiberKey = Object.keys(area as unknown as Record<string, unknown>).find((k) => k.startsWith("__reactFiber$"));
  ok(Boolean(fiberKey), "textarea fiber 可达");
  const fiber = (area as unknown as Record<string, { memoizedProps?: { onChange?: (event: { target: { value: string } }) => void } }>)[fiberKey!];
  const onChange = fiber?.memoizedProps?.onChange;
  ok(typeof onChange === "function", "textarea onChange prop 可达");
  // target 必须是真实 textarea 节点（React 受控恢复会读它的 _valueTracker），
  // DOM value 用原生 setter 同步。
  const setter = Object.getOwnPropertyDescriptor(dom.window.HTMLTextAreaElement.prototype, "value")!.set!;
  setter.call(area, value);
  await act(async () => {
    onChange?.({ target: area });
    await flush();
  });
}

const ALIAS_DISPLAY = "问 @D:/docs/";
const ALIAS_SUBMIT = `{1} ${POINTER}\n\n问 @token/docs/`;
// degraded 形态（纯函数层 tl2413-edit-replay 验证）：转录内容含第二个 footer
// 伪分隔——剥头切分不可证（R2 红线不猜边界）→ replaySubmitTextEx 返回
// degraded，DOM 必须停靠（onEdit=0、警示条、编辑稿保留）。
const HEADER = zhDict["composer.sessionContextHeader"];
const FOOTER = zhDict["composer.sessionContextFooter"];
const PSEUDO_DISPLAY = "问 @D:/docs/";
const PSEUDO_SUBMIT = `{1} ${POINTER}\n\n${HEADER}\n\n中途提到 ${FOOTER} 伪行\n\n---\n\n${FOOTER}\n问 @token/docs/`;
const EXACT_DISPLAY = "问 {1}";
const EXACT_SUBMIT = `{1} ${POINTER}\n\n问 {1}`;

process.stdout.write("\nA26-DOM restored：剥头保真重发（§2.4 格3 路径别名形态，×3）\n");
for (let round = 1; round <= 3; round += 1) {
  const harness = await mountEditor({ display: ALIAS_DISPLAY, submit: ALIAS_SUBMIT });
  await typeDraft(harness, "再问 @D:/docs/");
  await act(async () => {
    harness.submitButton()!.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    await flush();
  });
  eq(harness.onEditCalls.length, 1, `#${round} restored：onEdit（回退重发通道）恰好一次`);
  eq(harness.onEditCalls[0]?.submit, `{1} ${POINTER}\n\n再问 @D:/docs/`, `#${round} 红（A26）：提交稿=隐藏头逐字+编辑稿正文（原引用恰好一份）`);
  ok(harness.warning() === null, `#${round} restored：无警示条`);
  await harness.close();
}

process.stdout.write("\nA26-DOM degraded（转录伪分隔）：停靠——onEdit=0、警示条在、编辑稿保留（×3）\n");
for (let round = 1; round <= 3; round += 1) {
  const harness = await mountEditor({ display: PSEUDO_DISPLAY, submit: PSEUDO_SUBMIT });
  await typeDraft(harness, "再问 @D:/docs/");
  await act(async () => {
    harness.submitButton()!.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    await flush();
  });
  eq(harness.onEditCalls.length, 0, `#${round} 红（A26）：回退/提交调用=0（onEdit 未被调用）`);
  ok(harness.warning() !== null, `#${round} 警示条出现`);
  // 受控编辑区的真实形态：@D:/docs/ 被剥到附件卡显示，textarea 只持正文
  // 「再问」——「编辑稿保留」= 正文 + 附件卡两处合起来完整。
  eq(harness.textarea().value, "再问", `#${round} 编辑稿保留（正文部分）`);
  eq(document.querySelectorAll(".msg-edit__attachments").length > 0, true, `#${round} 编辑稿保留（附件卡仍在）`);
  ok(harness.stayButton() !== null, `#${round} 「留在编辑」按钮可见`);
  ok(harness.visibleOnlyButton() !== null, `#${round} 「以新消息仅发送可见正文」按钮可见`);
  await harness.close();
}

process.stdout.write("\nA26-DOM degraded：点「留在编辑」→ 警示条收起、编辑态保持\n");
{
  const harness = await mountEditor({ display: PSEUDO_DISPLAY, submit: PSEUDO_SUBMIT });
  await typeDraft(harness, "再问 @D:/docs/");
  await act(async () => {
    harness.submitButton()!.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    await flush();
  });
  await act(async () => {
    harness.stayButton()!.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    await flush();
  });
  eq(harness.onEditCalls.length, 0, "仍无提交");
  ok(harness.warning() === null, "警示条收起");
  ok(harness.textarea() !== null, "编辑态保持（textarea 仍在）");
  await harness.close();
}

process.stdout.write("\nA26-DOM degraded：「以新消息仅发送可见正文」→ 不回退通道、可见正文提交\n");
{
  const harness = await mountEditor({ display: PSEUDO_DISPLAY, submit: PSEUDO_SUBMIT });
  await typeDraft(harness, "再问 @D:/docs/");
  await act(async () => {
    harness.submitButton()!.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    await flush();
  });
  await act(async () => {
    harness.visibleOnlyButton()!.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    await flush();
  });
  eq(harness.onEditCalls.length, 0, "onEdit（回退重发通道）仍=0");
  eq(harness.onVisibleCalls.length, 1, "可见正文新消息恰好一次");
  eq(harness.onVisibleCalls[0]?.submit, "再问 @D:/docs/", "visibleOnly=可见正文（无隐藏上下文）");
  await harness.close();
}

process.stdout.write("\nA26-DOM exact：普通保真编辑照常（onEdit 走回退重发通道）\n");
{
  const harness = await mountEditor({ display: EXACT_DISPLAY, submit: EXACT_SUBMIT });
  await typeDraft(harness, "再问 {1}");
  await act(async () => {
    harness.submitButton()!.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    await flush();
  });
  eq(harness.onEditCalls.length, 1, "exact：onEdit 恰好一次");
  eq(harness.onEditCalls[0]?.submit, `{1} ${POINTER}\n\n再问 {1}`, "exact：提交稿保真（隐藏头逐字）");
  ok(harness.warning() === null, "exact：无警示条");
  await harness.close();
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
