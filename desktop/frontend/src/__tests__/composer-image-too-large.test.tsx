// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/composer-image-too-large.test.tsx
//
// tl2277 acceptance harness（图片附件单件 50MiB 预算闸）：
//  ① 粘贴 >50MiB 图片文件（size 覆写伪造，不真分配 51MB）→ imageTooLarge
//     warn toast，SavePastedImage 零调用（不落盘不进草稿）；
//  ② 粘贴正常小图 → SavePastedImage 调一次、无 imageTooLarge toast（<50MiB
//     行为与现状一致）；
//  ③ File.size 预检与后端闸之间的窗口：SavePastedImage 拒收（sentinel 文本
//     "50 MB inline limit"）→ imageTooLarge toast（诚实提示，非笼统
//     attachImageFailed）；
//  ④ SavePastedImage 其他错误 → 仍走 attachImageFailed（分类不误伤）；
//  ⑤ OS 路径拖拽：AttachDropped 拒收（sentinel）→ imageTooLarge toast
//     （desktop 端 no-fallthrough 修复后错误直报）；其他错误 → attachDropFailed；
//  ⑥ 三语文案齐备：zh/zh-TW/en 都有 composer.imageTooLarge 且含 50 MB 上限。
//
// 挂载/桥桩模式与 composer-video-gate-toast.test.tsx 同款。

import { JSDOM } from "jsdom";

import { act } from "react";
import { createRoot } from "react-dom/client";
import { Composer } from "../components/Composer";
import { LocaleProvider, preloadLocale } from "../lib/i18n";
import { ToastProvider } from "../lib/toast";
import type { CollaborationMode, ToolApprovalMode } from "../lib/types";

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    ok_failed(label);
  }
}

function ok_failed(label: string) {
  process.stdout.write(`  FAIL  ${label}\n`);
  failed += 1;
  process.exitCode = 1;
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

// Sentinel 文本与 internal/control/attachments.go 的
// ErrImageAttachmentTooLarge 保持逐字一致（Composer 的 isImageTooLargeError
// 用子串 "50 MB inline limit" 分类）。
const GATE_SENTINEL = "image attachment exceeds the 50 MB inline limit";

type BridgeCalls = { pastedImages: string[]; droppedPaths: string[] };
let calls!: BridgeCalls;
let savePastedImageImpl: (dataUrl: string) => Promise<string>;
let attachDroppedImpl: (path: string) => Promise<unknown>;
let fileDropSink: ((x: number, y: number, paths: string[]) => void) | null;

function stubBridge() {
  calls = { pastedImages: [], droppedPaths: [] };
  fileDropSink = null;
  const w = window as unknown as {
    go?: { main?: { App?: unknown } };
    runtime?: Record<string, unknown>;
  };
  w.go = {
    main: {
      App: {
        Commands: async () => [],
        Models: async () => [],
        ModelsForTab: async () => [],
        SlashArgs: async () => ({ items: [], from: 0 }),
        SavePastedImage: async (dataUrl: string) => {
          calls.pastedImages.push(dataUrl);
          return savePastedImageImpl(dataUrl);
        },
        AttachDropped: async (path: string) => {
          calls.droppedPaths.push(path);
          return attachDroppedImpl(path);
        },
        AttachmentDataURL: async () => "data:image/png;base64,AAAA",
      },
    },
  };
  w.runtime = {
    OnFileDrop: (cb: (x: number, y: number, paths: string[]) => void) => {
      fileDropSink = cb;
      return () => {};
    },
    OnFileDropOff: () => {},
    EventsOn: (_name: string, _cb: (...args: unknown[]) => void) => () => {},
    EventsOff: () => {},
  };
}

type ComposerProps = Partial<Parameters<typeof Composer>[0]>;

async function renderComposer(props: ComposerProps = {}) {
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);
  const currentProps: Parameters<typeof Composer>[0] = {
    running: false,
    collaborationMode: "normal" as CollaborationMode,
    toolApprovalMode: "ask" as ToolApprovalMode,
    goal: "",
    cwd: "/repo",
    modelLabel: "mimo-v2.6",
    onSend: () => {},
    onPauseGoal: () => {},
    onResumeGoal: () => {},
    onCancel: async () => ({ discardedItemIds: [] }),
    onCycleMode: () => {},
    onSetMode: () => {},
    onSetCollaborationMode: () => {},
    onSetToolApprovalMode: () => {},
    onToggleYoloApprovalMode: () => {},
    onClearGoal: () => {},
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

function filePasteEvent(files: File[]): Event {
  const event = new window.Event("paste", { bubbles: true, cancelable: true });
  Object.defineProperty(event, "clipboardData", {
    configurable: true,
    value: { files, items: [], types: ["Files"], getData: () => "" },
  });
  return event;
}

async function pasteFiles(files: File[]) {
  const ta = document.querySelector("textarea");
  if (!ta) throw new Error("composer textarea not found");
  await act(async () => {
    ta.dispatchEvent(filePasteEvent(files));
    for (let i = 0; i < 6; i++) await new Promise((resolve) => setTimeout(resolve, 20));
  });
}

async function dropNativePaths(paths: string[]) {
  await act(async () => {
    fileDropSink?.(0, 0, paths);
    for (let i = 0; i < 6; i++) await new Promise((resolve) => setTimeout(resolve, 20));
  });
}

function warnToastTexts(): string[] {
  return [...document.querySelectorAll(".toast--warn .toast__text")].map((el) => el.textContent ?? "");
}

function imageFile(name: string, sizeOverride?: number): File {
  const file = new window.File([new Uint8Array(1024)], name, { type: "image/png" });
  if (sizeOverride !== undefined) {
    // jsdom 的 Blob.size 是原型 getter——实例覆写伪造超大文件，不真分配 51MB。
    Object.defineProperty(file, "size", { configurable: true, value: sizeOverride });
  }
  return file;
}

const TOO_LARGE_ZH = "图片超过 50 MB";
const TOO_LARGE_EN = "50 MB inline limit";
const ATTACH_FAILED_ZH = "图片粘贴失败";
const DROP_FAILED_ZH = "拖放文件附加失败";
const hasTooLargeToast = (texts: string[]) => texts.some((t) => t.includes(TOO_LARGE_ZH) || t.includes(TOO_LARGE_EN));
const hasAttachFailedToast = (texts: string[]) => texts.some((t) => t.includes(ATTACH_FAILED_ZH));
const hasDropFailedToast = (texts: string[]) => texts.some((t) => t.includes(DROP_FAILED_ZH));

// ── ① 粘贴 >50MiB 图片 → imageTooLarge toast、SavePastedImage 零调用 ──
{
  const dom = installDom();
  await preloadLocale("zh");
  stubBridge();
  savePastedImageImpl = async () => "C:\\mock\\attachments\\x.png";
  attachDroppedImpl = async () => ({ Kind: "attachment", Path: "x.png" });
  const { root } = await renderComposer();
  await pasteFiles([imageFile("huge.png", 51 * 1024 * 1024)]);
  const texts = warnToastTexts();
  ok(hasTooLargeToast(texts), "oversized paste: the imageTooLarge warn toast appears (诚实提示)");
  eq(calls.pastedImages.length, 0, "oversized paste: SavePastedImage is never called (不落盘不进草稿)");
  await act(async () => root.unmount());
  dom.window.close();
}

// ── ② 粘贴正常小图 → 落盘链原样、无超限 toast（<50MiB 行为与现状一致）──
{
  const dom = installDom();
  await preloadLocale("zh");
  stubBridge();
  savePastedImageImpl = async () => "C:\\mock\\attachments\\small.png";
  attachDroppedImpl = async () => ({ Kind: "attachment", Path: "small.png" });
  const { root } = await renderComposer();
  await pasteFiles([imageFile("small.png")]);
  const texts = warnToastTexts();
  ok(!hasTooLargeToast(texts), "small paste: no imageTooLarge toast");
  eq(calls.pastedImages.length, 1, "small paste: SavePastedImage is called exactly once (行为与现状一致)");
  await act(async () => root.unmount());
  dom.window.close();
}

// ── ③ 预检-后端窗口：后端 sentinel 拒收 → imageTooLarge（非笼统失败）──
{
  const dom = installDom();
  await preloadLocale("zh");
  stubBridge();
  savePastedImageImpl = async () => {
    throw new Error(`pasted image must be between 1 byte and 50 MB: ${GATE_SENTINEL}`);
  };
  attachDroppedImpl = async () => ({ Kind: "attachment", Path: "x.png" });
  const { root } = await renderComposer();
  await pasteFiles([imageFile("race.png")]);
  const texts = warnToastTexts();
  ok(hasTooLargeToast(texts), "backend gate refusal: the imageTooLarge toast appears (错误文本分类)");
  ok(!hasAttachFailedToast(texts), "backend gate refusal: the generic attachImageFailed toast does not");
  await act(async () => root.unmount());
  dom.window.close();
}

// ── ④ 后端其他错误 → 仍走 attachImageFailed（分类不误伤）──────────────
{
  const dom = installDom();
  await preloadLocale("zh");
  stubBridge();
  savePastedImageImpl = async () => {
    throw new Error("disk full");
  };
  attachDroppedImpl = async () => ({ Kind: "attachment", Path: "x.png" });
  const { root } = await renderComposer();
  await pasteFiles([imageFile("other.png")]);
  const texts = warnToastTexts();
  ok(hasAttachFailedToast(texts), "non-gate backend error: the generic attachImageFailed toast appears");
  ok(!hasTooLargeToast(texts), "non-gate backend error: no imageTooLarge toast (分类不误伤)");
  await act(async () => root.unmount());
  dom.window.close();
}

// ── ⑤ OS 路径拖拽：AttachDropped sentinel 拒收 → imageTooLarge ────────
{
  const dom = installDom();
  await preloadLocale("zh");
  stubBridge();
  savePastedImageImpl = async () => "C:\\mock\\attachments\\x.png";
  attachDroppedImpl = async () => {
    throw new Error(GATE_SENTINEL);
  };
  const { root } = await renderComposer();
  await dropNativePaths(["C:\\repo\\huge.png"]);
  const texts = warnToastTexts();
  ok(hasTooLargeToast(texts), "native drop gate refusal: the imageTooLarge toast appears");
  ok(!hasDropFailedToast(texts), "native drop gate refusal: the generic attachDropFailed toast does not");
  eq(calls.droppedPaths.length, 1, "native drop gate refusal: AttachDropped was called once");
  await act(async () => root.unmount());
  dom.window.close();
}

// ── ⑥ 三语文案齐备：三语 dict 都有 composer.imageTooLarge 且含 50 MB ──
{
  const [{ zh }, { zhTW }, enMod] = await Promise.all([
    import("../locales/zh"),
    import("../locales/zh-TW"),
    import("../locales/en"),
  ]);
  const dicts: Record<string, string | undefined> = {
    zh: zh["composer.imageTooLarge"],
    "zh-TW": zhTW["composer.imageTooLarge"],
    en: (enMod as { en: Record<string, string> }).en["composer.imageTooLarge"],
  };
  for (const k of Object.keys(dicts)) {
    const value = dicts[k];
    ok(typeof value === "string" && value.length > 0, `three-dialect copy: ${k} has composer.imageTooLarge`);
    ok(typeof value === "string" && value.includes("50 MB"), `three-dialect copy: ${k} names the 50 MB ceiling`);
    ok(typeof value === "string" && /压缩|壓縮|compress/.test(value ?? ""), `three-dialect copy: ${k} names an existing next step (压缩后再试)`);
  }
}

process.stdout.write(`\ncomposer-image-too-large: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exitCode = 1;
