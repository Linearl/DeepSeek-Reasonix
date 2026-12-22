// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2409a-object-ref-compose.test.tsx
//
// tl2409 批 A Composer DOM 套件——对象引用拖入（A1/A2/A3）、移除三选一
// （A5）、手打复用与发送（A6/A7）、首次插入撤销（A22 段）、悬空提醒不阻塞
// （A12）。拖出源与分组手势见 tl2409a-group-gesture-drop；纯函数层见
// tl2409a-reference-entries。

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import React from "react";
import { flushSync } from "react-dom";

import { Composer } from "../components/Composer";
import type { StructuredInvocationSubmit } from "../lib/invocationDisplay";
import { OBJECT_REF_DRAG_TYPE } from "../lib/objectRefDrag";
import type { CollaborationMode, ToolApprovalMode } from "../lib/types";
import { LocaleProvider } from "../lib/i18n";
import { ToastProvider } from "../lib/toast";

let passed = 0;
let failed = 0;

function ok(cond: boolean, label: string, detail = "") {
  if (cond) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}${detail ? `: ${detail}` : ""}\n`);
    failed += 1;
  }
}

function eq(a: unknown, b: unknown, label: string) {
  const same = JSON.stringify(a) === JSON.stringify(b);
  ok(same, label, same ? "" : `expected ${JSON.stringify(b)}, got ${JSON.stringify(a)}`);
}

class TestResizeObserver {
  observe() {}
  unobserve() {}
  disconnect() {}
}

let dom: JSDOM | null = null;

function installDom() {
  const d = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', {
    pretendToBeVisual: true,
    url: "http://localhost/",
  });
  dom = d;
  (globalThis as unknown as { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.window = d.window as unknown as Window & typeof globalThis;
  globalThis.document = d.window.document;
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: d.window.navigator });
  globalThis.Node = d.window.Node;
  globalThis.HTMLElement = d.window.HTMLElement;
  globalThis.HTMLTextAreaElement = d.window.HTMLTextAreaElement;
  globalThis.Event = d.window.Event;
  globalThis.CustomEvent = d.window.CustomEvent;
  globalThis.KeyboardEvent = d.window.KeyboardEvent;
  globalThis.MouseEvent = d.window.MouseEvent;
  globalThis.PointerEvent = d.window.MouseEvent as unknown as typeof PointerEvent;
  globalThis.MutationObserver = d.window.MutationObserver;
  globalThis.localStorage = d.window.localStorage;
  globalThis.requestAnimationFrame = d.window.requestAnimationFrame.bind(d.window);
  globalThis.cancelAnimationFrame = d.window.cancelAnimationFrame.bind(d.window);
  globalThis.ResizeObserver = TestResizeObserver;
  Object.defineProperty(d.window.HTMLElement.prototype, "attachEvent", { configurable: true, value: () => {} });
  Object.defineProperty(d.window.HTMLElement.prototype, "detachEvent", { configurable: true, value: () => {} });
  Object.defineProperty(d.window.HTMLElement.prototype, "scrollIntoView", { configurable: true, value: () => {} });
  Object.defineProperty(d.window, "matchMedia", {
    configurable: true,
    value: () => ({ matches: true, addEventListener() {}, removeEventListener() {}, dispatchEvent: () => false }),
  });
  return d;
}

async function flush() {
  await new Promise((resolve) => setTimeout(resolve, 0));
}

async function flushTimers(frames = 4) {
  for (let i = 0; i < frames; i += 1) {
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 0));
    });
  }
}

interface ComposeHarness {
  root: Root;
  calls: { send: string[]; submit: (string | undefined)[]; structured: (StructuredInvocationSubmit | undefined)[] };
  dropObjectRef: (payload: unknown) => void;
  textarea: () => HTMLTextAreaElement;
  rerender: (props?: Record<string, unknown>) => Promise<void>;
  close: () => Promise<void>;
}

async function renderCompose(appOverrides: Record<string, unknown> = {}): Promise<ComposeHarness> {
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);
  const calls: ComposeHarness["calls"] = { send: [], submit: [], structured: [] };
  const bindings: Record<string, unknown> = {
    Commands: async () => [],
    Models: async () => [],
    ModelsForTab: async () => [],
    SlashArgs: async () => ({ items: [], from: 0 }),
    ListAddressableSessions: async () => [
      { contactId: "sc_addr_1", topicId: "topic_drag_1", title: "拖入会话甲", open: true },
    ],
    ListSessions: async () => [],
    ListDirForTab: async () => [],
    SearchFileRefsForTab: async () => [],
    InboxSnapshot: async () => ({ items: [] }),
    UnreadMailCount: async () => 0,
    GetCollabInboxMergeMode: async () => "off",
    ContextInfo: async () => null,
    HistoryPageForTab: async () => ({ messages: [] }),
    ...appOverrides,
  };
  const w = window as unknown as { go?: unknown };
  w.go = { main: { App: new Proxy(bindings, {
    get: (target, prop: string) => {
      if (prop in target) return target[prop];
      return async () => null;
    },
  }) } };

  let currentProps: Record<string, unknown> = {
    running: false,
    collaborationMode: "normal" as CollaborationMode,
    toolApprovalMode: "ask" as ToolApprovalMode,
    goal: "",
    cwd: "/repo",
    tabId: "tab-a",
    modelLabel: "test-model",
    ready: true,
    onSend: (displayText: string, submitText?: string, _tabId?: string, structured?: StructuredInvocationSubmit) => {
      calls.send.push(displayText);
      calls.submit.push(submitText);
      calls.structured.push(structured);
    },
    onCancel: async () => ({ discardedItemIds: [] }),
    onCycleMode: () => {},
    onSetMode: () => {},
    onSetCollaborationMode: () => {},
    onSetToolApprovalMode: () => {},
    onToggleYoloApprovalMode: () => {},
    onClearGoal: () => {},
    onResumeGoal: () => {},
    onPauseGoal: () => {},
    onSwitchModel: () => false,
    onSetEffort: () => {},
  };
  const paint = async (nextProps: Record<string, unknown> = {}) => {
    currentProps = { ...currentProps, ...nextProps };
    await act(async () => {
      root.render(
        React.createElement(
          LocaleProvider,
          null,
          React.createElement(
            ToastProvider,
            null,
            React.createElement(Composer, currentProps as never),
          ),
        ),
      );
      await flush();
    });
  };
  await paint();
  const dropObjectRef = (payload: unknown) => {
    const composerEl = document.querySelector(".composer");
    if (!(composerEl instanceof HTMLElement)) throw new Error("composer element did not render");
    const store = new Map<string, string>([[OBJECT_REF_DRAG_TYPE, JSON.stringify(payload)]]);
    const event = new window.MouseEvent("drop", { bubbles: true, cancelable: true });
    Object.defineProperty(event, "dataTransfer", {
      value: {
        types: [OBJECT_REF_DRAG_TYPE],
        getData: (type: string) => store.get(type) ?? "",
        dropEffect: "copy",
      },
    });
    composerEl.dispatchEvent(event);
  };
  const textarea = () => {
    const ta = document.querySelector("textarea#composer-input") as HTMLTextAreaElement | null;
    if (!ta) throw new Error("composer textarea did not render");
    return ta;
  };
  return {
    root,
    calls,
    dropObjectRef,
    textarea,
    rerender: paint,
    close: async () => {
      await act(async () => root.unmount());
    },
  };
}

// touchCaret：把光标放到 position（用户触碰语义——onKeyUp 走 rememberCaret）。
async function touchCaret(harness: ComposeHarness, position: number) {
  const ta = harness.textarea();
  await act(async () => {
    ta.focus();
    ta.setSelectionRange(position, position);
    ta.dispatchEvent(new window.KeyboardEvent("keyup", { bubbles: true, key: "ArrowLeft" }));
    await flush();
  });
}

function pointerSlots(): string[] {
  return [...document.querySelectorAll(".composer-context__item--session")].map((item) => item.textContent ?? "");
}

console.log("\ntl2409a 对象引用拖入（A1/A2/A3）与撤销（A22）");

{
  installDom();
  const harness = await renderCompose();

  // A2-句尾：无光标记录 → 追加末尾。
  await harness.rerender({ insertRequest: { id: 1, text: "关于压缩问题", mode: "replace" } });
  harness.dropObjectRef({ kind: "session", id: "topic_drag_1", topicId: "topic_drag_1", title: "拖入会话甲", projectName: "Global" });
  await flushTimers();
  const ta = harness.textarea();
  eq(ta.value, "关于压缩问题 {1}", "A2-句尾：无光标记录 → 追加末尾且前补一空格");
  eq(ta.value.split("\n").length, 1, "A2：行数不变（B1 对偶——不补换行）");
  const slots1 = pointerSlots();
  eq(slots1.length, 1, "A1：上方引用段出现一张条目卡");
  ok(slots1[0].includes("{1}") && slots1[0].includes("拖入会话甲"), "A1：卡片带 {N} 徽标与标题", slots1[0]);
  ok(slots1[0].includes("Address only"), "A1/R4：卡片带后果副标题（地址类=只给地址不读取）", slots1[0]);

  // A3：同一对象再次拖入 → 条目数不变、复用同号。
  harness.dropObjectRef({ kind: "session", id: "topic_drag_1", topicId: "topic_drag_1", title: "拖入会话甲" });
  await flushTimers();
  eq(pointerSlots().length, 1, "A3：同一对象再拖 → 条目数不变（复用）");
  ok(harness.textarea().value.includes("{1} {1}") || harness.textarea().value.endsWith("{1} {1}"), "A3：光标处插入同一 {1}", harness.textarea().value);

  // 异步 contact_id 回填（A1 可寻址段）。
  await flushTimers(8);
  ok(
    harness.calls.send.length === 0,
    "拖入本身不触发发送",
  );
  const addressable = (window as unknown as { app?: { ListAddressableSessions?: { mockCalls?: number } } }).app;
  void addressable;
  ok(pointerSlots().length === 1, "回填窗口内条目不重复");

  // A2-句中：光标放句中 → 两侧各恰一空格。
  await touchCaret(harness, 2);
  harness.dropObjectRef({ kind: "projectGroup", id: "pg-1", title: "前端组" });
  await flushTimers();
  eq(pointerSlots().length, 2, "第二类对象新增条目");
  ok(harness.textarea().value.includes("关于 {2} 压缩问题"), "A2-句中：两侧各恰一空格", harness.textarea().value);
  eq(harness.textarea().value.split("\n").length, 1, "A2：句中插入仍不改行数");

  // A22：首次插入（{2} 项目分组）撤销 = 文字与条目一起还原。
  const beforeUndo = harness.textarea().value;
  await act(async () => {
    harness.textarea().dispatchEvent(new window.KeyboardEvent("keydown", {
      key: "z", ctrlKey: true, bubbles: true, cancelable: true,
    }));
    await flush();
  });
  const afterUndo = harness.textarea().value;
  ok(afterUndo.includes("{2}") === false, "A22：复用类插入撤销后 {2} 消失", afterUndo);
  ok(pointerSlots().length === 1, "A22：对应条目一并还原", JSON.stringify(pointerSlots().length));
  void beforeUndo;

  await harness.close();
  (dom as unknown as JSDOM | undefined)?.window.close();
}

console.log("\ntl2409a A5 移除三选一 / A6 手打复用 / A12 悬空提醒");

{
  installDom();
  const harness = await renderCompose();
  // A5 场景：正文 `请解释正则 a{1}，再问 {1}` + 一条 slot=1 的条目。
  await harness.rerender({ insertRequest: { id: 10, text: "请解释正则 a{1}，再问 {1}", mode: "replace" } });
  // 直接以 slot=1 注册（模拟此前拖入后正文被改写的形态）：先拖入再改正文。
  harness.dropObjectRef({ kind: "session", id: "topic_drag_1", topicId: "topic_drag_1", title: "拖入会话甲" });
  await flushTimers(6);
  await harness.rerender({ insertRequest: { id: 11, text: "请解释正则 a{1}，再问 {1}", mode: "replace" } });
  eq(pointerSlots().length, 1, "A5 前置：条目在场");

  // 点条目移除按钮 → 正文两处命中 → 三选一出现。
  const removeButton = document.querySelector(".composer-context__item--session button") as HTMLButtonElement | null;
  ok(removeButton !== null, "A5 前置：移除按钮在场");
  await act(async () => {
    removeButton?.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
    await flush();
  });
  const actions = document.querySelector(".composer-context__remove-actions");
  ok(actions !== null, "A5：正文有命中 → 三选一出现（不新增独立弹窗）");
  const actionText = actions?.textContent ?? "";
  ok(actionText.includes("delete 2 in text"), "A5：计数=实际命中数 2（{10} 不会被 {1} 命中）", actionText);
  ok(actionText.includes("Remove entry only") && actionText.includes("Cancel"), "A5：三选一齐全");

  // 选「取消」→ 零改动。
  const buttons = [...(actions?.querySelectorAll("button") ?? [])];
  await act(async () => {
    buttons[2]?.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
    await flush();
  });
  eq(harness.textarea().value, "请解释正则 a{1}，再问 {1}", "A5：取消=零改动");
  eq(pointerSlots().length, 1, "A5：取消=条目保留");
  ok(document.querySelector(".composer-context__remove-actions") === null, "A5：取消后提示收回");

  // 选「仅移除条目」→ 正文逐字不变 + 悬空提醒。
  await act(async () => {
    (document.querySelector(".composer-context__item--session button") as HTMLButtonElement | null)
      ?.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
    await flush();
  });
  const actions2 = document.querySelector(".composer-context__remove-actions");
  const buttons2 = [...(actions2?.querySelectorAll("button") ?? [])];
  await act(async () => {
    buttons2[1]?.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
    await flushTimers();
  });
  eq(harness.textarea().value, "请解释正则 a{1}，再问 {1}", "A5：仅移除=正文逐字不变");
  eq(pointerSlots().length, 0, "A5：条目已移除");
  ok(
    document.body.textContent?.includes("no matching entry") === true,
    "A5/R8：仅移除后出现悬空提醒",
  );

  // A6/A12：手打 {9}（无条目）发送 → 悬空提醒一次、发送不阻塞。
  await harness.rerender({ insertRequest: { id: 12, text: "手打 {9} 测试", mode: "replace" } });
  const sendButton = document.querySelector(".composer__send") as HTMLButtonElement | null;
  const submitViaKey = async () => {
    await act(async () => {
      const ta = harness.textarea();
      ta.focus();
      ta.dispatchEvent(new window.KeyboardEvent("keydown", { key: "Enter", keyCode: 13, bubbles: true, cancelable: true }));
      await flushTimers(6);
    });
  };
  await submitViaKey();
  void sendButton;
  ok(harness.calls.send.length === 1, "A12：含悬空占位符的发送不被阻塞", String(harness.calls.send.length));
  ok(Boolean(harness.calls.submit[0]?.includes("手打 {9} 测试")), "A6/A7：正文含占位符原样进入提交文本", harness.calls.submit[0] ?? "");
  ok(harness.calls.submit[0]?.startsWith("{1} [会话指针]") === false, "条目已移除 → 引用段不前置");

  await harness.close();
  (dom as unknown as JSDOM | undefined)?.window.close();
}

console.log("\ntl2409a A7 发送组装（引用段前置 + 每行 {N} 前缀）+ A23 基线读数");

{
  installDom();
  let addressableCalls = 0;
  const harness = await renderCompose({
    ListAddressableSessions: async () => {
      addressableCalls += 1;
      return [{ contactId: "sc_addr_1", topicId: "topic_drag_1", title: "拖入会话甲", open: true }];
    },
  });
  await harness.rerender({ insertRequest: { id: 20, text: "关于压缩问题，你可以去找一下 {1}", mode: "replace" } });
  harness.dropObjectRef({ kind: "session", id: "topic_drag_1", topicId: "topic_drag_1", title: "拖入会话甲" });
  await flushTimers(10);
  await act(async () => {
    const ta = harness.textarea();
    ta.focus();
    ta.dispatchEvent(new window.KeyboardEvent("keydown", { key: "Enter", keyCode: 13, bubbles: true, cancelable: true }));
    await flushTimers(8);
  });
  const submit = harness.calls.submit[0] ?? "";
  ok(submit.startsWith("{1} [Session pointer] Session \"拖入会话甲\" (contact_id: sc_addr_1"), "A7：引用段前置、每行 {N} 前缀、contact_id 已回填", submit.slice(0, 90));
  ok(submit.includes("read it yourself via the session_hub tail action"), "A7/A8：条目文案与 @ sessions: 同源（tail 提示逐字）");
  ok(submit.includes("关于压缩问题，你可以去找一下 {1}"), "A7：正文含占位符且顺序不变");
  ok(addressableCalls === 1, "A23 基线读数：单一注册恰好一次通讯录查询（延迟回填不重复）", String(addressableCalls));

  // A23 撤销后再拖同对象：迟到的回填只对仍存在且无联系人的条目生效。
  await harness.close();
  (dom as unknown as JSDOM | undefined)?.window.close();
}

void flushSync;
process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
