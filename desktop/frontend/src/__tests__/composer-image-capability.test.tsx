// Run: tsx src/__tests__/composer-image-capability.test.tsx

import { JSDOM } from "jsdom";

import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { Composer } from "../components/Composer";
import { UserMessage } from "../components/Message";
// Preload React.lazy MessageAttachments module so JSDOM renders do not race the dynamic import.
import "../components/MessageAttachments";
import { LocaleProvider } from "../lib/i18n";
import { ToastProvider } from "../lib/toast";
import { setCollabContactDirectory } from "../lib/collabContactNames";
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

async function waitFor(check: () => boolean, attempts = 10): Promise<void> {
  for (let i = 0; i < attempts; i++) {
    if (check()) return;
    await act(async () => {
      await flushTimers();
    });
  }
}

// tl2117 把 ImageViewer 转 React.lazy——jsdom 单进程内 chunk 解析与 act 重入
// 竞争偶不落定（Suspense 恒 fallback），挂树前预触发动态 import 落模块缓存
// （rot154 批3；emoji-picker 同款对冲；生产路径 chunk 行为不变）。
async function preloadLazyChunks(): Promise<void> {
  await import("../components/ImageViewer");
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
  globalThis.File = dom.window.File;
  globalThis.FileReader = dom.window.FileReader;
  globalThis.PointerEvent = dom.window.MouseEvent as unknown as typeof PointerEvent;
  globalThis.MutationObserver = dom.window.MutationObserver;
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

// 任务1121: UserMessage 内 useCollabContactNames hook 会调用
// Directory.ListAddressableSessions（462/758 既有逻辑）——本测试此前未 stub
// Directory，历史用例未触达 UserMessage 渲染路径所以未暴露；1121 gallery
// 选择器同步后新增的 UserMessage 渲染用例触发该 hook，与 tl1066/tl1092/
// tl1121 测试同一注入形态（setCollabContactDirectory 覆盖 directory 默认值）。
setCollabContactDirectory({ ListAddressableSessions: async () => [] });

function installBridgeApp(methods: Record<string, unknown>) {
  // tl2193 桥面路由：本套件 renderComposer 挂 tabId（single-surface-tab），
  // 附件落盘/预览走 SavePastedImageForTab / AttachmentDataURLForTab——在助手层
  // 统一委托到同名 legacy stub，位点免逐个补名（20261213 tl1902 全量回归活捉
  // 的存量红，根因 e289312f9d，非 tl1902 改面）。
  const routed: Record<string, unknown> = { ...methods };
  if (typeof methods.SavePastedImage === "function" && typeof methods.SavePastedImageForTab !== "function") {
    routed.SavePastedImageForTab = (_tabId: unknown, dataUrl: string) => (methods.SavePastedImage as (d: string) => Promise<string> | string)(dataUrl);
  }
  if (typeof methods.AttachmentDataURL === "function" && typeof methods.AttachmentDataURLForTab !== "function") {
    routed.AttachmentDataURLForTab = (_tabId: unknown, path: string) => (methods.AttachmentDataURL as (p: string) => Promise<string> | string)(path);
  }
  (window as unknown as { go: { main: { App: Record<string, unknown> } } }).go = {
    main: {
      App: {
        Commands: async () => [],
        Models: async () => [],
        ModelsForTab: async () => [],
        ...routed,
      },
      // 任务1121: UserMessage 内 useCollabContactNames hook 会调用
      // Directory.ListAddressableSessions（462/758 既有逻辑）——本测试此前
      // 只 stub 了 App，未 stub Directory，历史用例未触达 UserMessage 渲染路径
      // 所以未暴露；1121 gallery 选择器同步后新增的 UserMessage 渲染用例
      // 触发该 hook，补 stub 让测试闭环（与 tl1066/tl1092/tl1121 测试同一
      // installBridgeApp 形态）。
      Directory: {
        ListAddressableSessions: async () => [],
      },
    },
  };
}

async function renderComposer(props: Partial<Parameters<typeof Composer>[0]> = {}) {
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);
  let currentProps: Parameters<typeof Composer>[0] = {
    running: false,
    collaborationMode: "normal",
    toolApprovalMode: "ask" as ToolApprovalMode,

    goal: "",
    cwd: "/repo",
    modelLabel: "DeepSeek-R1",
    imageInputEnabled: true,
    tabId: "single-surface-tab",
    sessionKey: "session:project:/repo:topic-a:session-a",
    onSend: () => {},
    onCancel: async () => ({ discardedItemIds: [] }),
    onCycleMode: () => {},
    onSetMode: () => {},
    onSetCollaborationMode: (_mode: CollaborationMode) => {},
    onSetToolApprovalMode: () => {},
    onToggleYoloApprovalMode: () => {},
    onClearGoal: () => {},
    onSwitchModel: () => {},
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
            <div className="chat-pane">
              <Composer {...currentProps} />
            </div>
          </ToastProvider>
        </LocaleProvider>,
      );
      await flushTimers();
    });
  };
  await paint();
  return { root, rerender: paint };
}

function textarea(): HTMLTextAreaElement {
  const node = document.querySelector("textarea") as HTMLTextAreaElement | null;
  if (!node) throw new Error("composer textarea did not render");
  return node;
}

function sendButton(): HTMLButtonElement {
  const node = document.querySelector(".composer__btn--send") as HTMLButtonElement | null;
  if (!node) throw new Error("send button did not render");
  return node;
}

function contextItemCount(): number {
  return document.querySelectorAll(".composer-context__item").length;
}

function toastText(): string {
  const items = Array.from(document.querySelectorAll(".toast__text"));
  return (items.at(-1)?.textContent ?? "").trim();
}

function imagePasteEvent(file: File): Event {
  const event = new Event("paste", { bubbles: true, cancelable: true });
  Object.defineProperty(event, "clipboardData", {
    configurable: true,
    value: {
      files: [file],
      items: [],
      types: [file.type],
      getData: () => "",
    },
  });
  return event;
}

function imageViewerOpen(): boolean {
  return Boolean(document.querySelector(".image-viewer-backdrop .image-viewer__image"));
}

function renderUserMessage(text: string, props: Partial<Parameters<typeof UserMessage>[0]> = {}) {
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);
  const paint = async () => {
    await act(async () => {
      root.render(
        <LocaleProvider>
          <div className="chat-pane">
            <UserMessage text={text} {...props} />
          </div>
        </LocaleProvider>,
      );
      await flushTimers();
    });
  };
  return { root, paint };
}

console.log("\ncomposer image capability");

{
  const dom = installDom();
  await preloadLazyChunks();
  let saveCalls = 0;
  installBridgeApp({
    SavePastedImage: async () => {
      saveCalls += 1;
      return ".reasonix/attachments/mock.png";
    },
    AttachmentDataURL: async () => "data:image/png;base64,iVBORw0KGgo=",
  });
  const { root } = await renderComposer({ imageInputEnabled: false });
  const file = new File(["img"], "photo.png", { type: "image/png", lastModified: 1 });

  await act(async () => {
    textarea().dispatchEvent(imagePasteEvent(file));
    await flushTimers();
    await flushTimers();
  });
  await waitFor(() => contextItemCount() === 1);

  eq(saveCalls, 1, "text-only model stores pasted image attachments as tool-readable refs");
  eq(contextItemCount(), 1, "text-only model keeps the pasted image attachment in the draft");
  eq(toastText(), "", "text-only image attach does not warn before send");
  eq(document.querySelector(".composer__prompt") === null, true, "image attach warning does not render inside the composer layout");

  await act(async () => {
    root.unmount();
  });
  dom.window.close();
}

{
  const dom = installDom();
  await preloadLazyChunks();
  const sent: Array<{ display: string; submit?: string }> = [];
  installBridgeApp({
    SavePastedImage: async () => ".reasonix/attachments/mock.png",
    AttachmentDataURL: async () => "data:image/png;base64,iVBORw0KGgo=",
  });
  const { root, rerender } = await renderComposer({
    imageInputEnabled: true,
    onSend: (display, submit) => sent.push({ display, submit }),
  });
  const file = new File(["img"], "photo.png", { type: "image/png", lastModified: 1 });

  await act(async () => {
    textarea().dispatchEvent(imagePasteEvent(file));
    await flushTimers();
    await flushTimers();
  });
  await waitFor(() => contextItemCount() === 1);
  eq(contextItemCount(), 1, "vision-capable model keeps the pasted image attachment");

  await rerender({ imageInputEnabled: false, insertRequest: { id: 1, text: "describe this image", mode: "insert" } });
  eq(toastText(), "", "model switch alone does not show a warning toast");
  await act(async () => {
    sendButton().click();
    await flushTimers();
  });

  eq(sent.length, 1, "switching to a text-only model still sends the image ref for tool use");
  ok(toastText().includes("image-understanding model") || toastText().includes("图片理解模型"), "text-only send points to the image-understanding setting");
  eq(document.querySelector(".composer__prompt") === null, true, "image-input warning does not render inside the composer layout");
  ok(sent[0]?.submit?.includes("@.reasonix/attachments/mock.png") === true, "submitted text retains the local image attachment ref");

  await act(async () => {
    root.unmount();
  });
  dom.window.close();
}

{
  const dom = installDom();
  await preloadLazyChunks();
  const sent: string[] = [];
  installBridgeApp({
    SavePastedImage: async () => ".reasonix/attachments/mock.png",
    AttachmentDataURL: async () => "data:image/png;base64,iVBORw0KGgo=",
  });
  const { root } = await renderComposer({
    imageInputEnabled: false,
    imageUnderstandingEnabled: true,
    onSend: (display) => sent.push(display),
  });
  const file = new File(["img"], "photo.png", { type: "image/png", lastModified: 1 });

  await act(async () => {
    textarea().dispatchEvent(imagePasteEvent(file));
    await flushTimers();
    await flushTimers();
  });
  await waitFor(() => contextItemCount() === 1);
  await act(async () => {
    sendButton().click();
    await flushTimers();
  });
  eq(sent.length, 1, "configured image-understanding fallback still sends the image turn");
  eq(toastText(), "", "configured image-understanding fallback suppresses the obsolete warning");

  await act(async () => {
    root.unmount();
  });
  dom.window.close();
}

{
  const dom = installDom();
  await preloadLazyChunks();
  installBridgeApp({
    SavePastedImage: async () => ".reasonix/attachments/mock.png",
    AttachmentDataURL: async () => "data:image/png;base64,iVBORw0KGgo=",
  });
  const { root } = await renderComposer({ imageInputEnabled: true });
  const file = new File(["img"], "photo.png", { type: "image/png", lastModified: 1 });

  await act(async () => {
    textarea().dispatchEvent(imagePasteEvent(file));
    await flushTimers();
    await flushTimers();
  });
  await waitFor(() => Boolean(document.querySelector(".composer-context__thumb img")));
  const thumb = document.querySelector(".composer-context__thumb") as HTMLElement | null;
  if (!thumb) throw new Error("missing composer image thumbnail");
  await act(async () => {
    thumb.click();
    await flushTimers();
  });
  await waitFor(imageViewerOpen);
  ok(imageViewerOpen(), "composer image thumbnail opens the image viewer");

  await act(async () => {
    document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    await flushTimers();
  });
  await waitFor(() => !document.querySelector(".image-viewer-backdrop"));
  ok(!document.querySelector(".image-viewer-backdrop"), "composer image viewer closes on Escape");

  await act(async () => {
    root.unmount();
  });
  dom.window.close();
}

{
  const dom = installDom();
  await preloadLazyChunks();
  installBridgeApp({
    AttachmentDataURL: async () => "data:image/png;base64,iVBORw0KGgo=",
  });
  const { root, paint } = renderUserMessage("check @[photo.png](.reasonix/attachments/mock.png)");
  await paint();
  await waitFor(() => Boolean(document.querySelector(".msg-attachment--image img")));
  const thumb = document.querySelector(".msg-attachment--image") as HTMLElement | null;
  if (!thumb) throw new Error("missing message image thumbnail");
  await act(async () => {
    thumb.click();
    await flushTimers();
  });
  await waitFor(() => Boolean(document.querySelector(".chat-pane > .image-viewer-backdrop")));
  ok(Boolean(document.querySelector(".chat-pane > .image-viewer-backdrop")), "sent message image preview portals into the chat pane");

  const close = document.querySelector(".image-viewer__close") as HTMLButtonElement | null;
  if (!close) throw new Error("missing image viewer close button");
  await act(async () => {
    close.click();
    await flushTimers();
  });
  await waitFor(() => !document.querySelector(".image-viewer-backdrop"));
  ok(!document.querySelector(".image-viewer-backdrop"), "sent message image viewer closes from the close button");

  await act(async () => {
    root.unmount();
  });
  dom.window.close();
}

{
  const dom = installDom();
  await preloadLazyChunks();
  installBridgeApp({
    AttachmentDataURL: async () => "data:image/png;base64,iVBORw0KGgo=",
  });
  const { root, paint } = renderUserMessage("check @[photo.png](.reasonix/attachments/mock.png)", {
    turn: 1,
    onEdit: () => true,
  });
  await paint();
  await waitFor(() => Boolean(document.querySelector(".msg-attachment--image img")));
  const edit = document.querySelector("button.msg-meta__btn:not(.msg-meta__copy)") as HTMLButtonElement | null;
  if (!edit) throw new Error("missing message edit button");
  await act(async () => {
    edit.click();
    await flushTimers();
  });
  await waitFor(() => Boolean(document.querySelector(".msg-edit .composer-context__thumb img")));
  const thumb = document.querySelector(".msg-edit .composer-context__thumb") as HTMLElement | null;
  if (!thumb) throw new Error("missing edit image thumbnail");
  await act(async () => {
    thumb.click();
    await flushTimers();
  });
  await waitFor(imageViewerOpen);
  ok(imageViewerOpen(), "edit message image thumbnail opens the image viewer");

  await act(async () => {
    root.unmount();
  });
  dom.window.close();
}

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
