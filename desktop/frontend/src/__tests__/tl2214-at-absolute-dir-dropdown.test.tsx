// Run: node scripts/tsx-test.mjs src/__tests__/tl2214-at-absolute-dir-dropdown.test.tsx
//
// tl2214 R2 (板面 20261215-0820 定谳) — DOM-level break-to-red for the
// input-time @ dropdown. R1 fixed the backend listing for a hand-typed absolute
// directory (@D:\) and the user still saw no list: the frontend never asked the
// backend for "D:\" because the token split only recognised "/", so "@D:\" was
// treated as the bare-name search "d:\". ref-token.test.tsx pins that split as a
// pure function; this suite mounts the real Composer and asserts the dropdown
// itself:
//   ① ListDirForTab is asked for the drive root ("D:\"), not "" for that token;
//   ② the bare-name search is never invoked for a directory-form token;
//   ③ the rendered listbox shows the entries the backend returned.
// Dual (防误伤): "@foo" keeps its existing shape — ListDirForTab("") for the
// workspace root plus SearchFileRefsForTab("foo") — so the fix cannot leak into
// bare-name search. Revert lastPathSeparatorIndex to slash-only and ①–③ go red
// while the @foo case stays green. An empty/unreadable directory shows a reason
// line instead of a blank panel (空列表禁止静默).
//
// jsdom note (same contract as composer-quick-command-bang.test.tsx): the DOM
// is installed at module top so React boots with canUseDOM=false and its
// keyup-driven change polyfill; that polyfill is only reliable for a document's
// first mount, so every scenario below shares one composer instance and restarts
// from a known text. The virtual menu measures its viewport through
// clientHeight/getBoundingClientRect, which jsdom leaves at 0 (no layout engine)
// — the stubs below give the menu a viewport so rows actually mount.

import { JSDOM } from "jsdom";

import { act } from "react";
import { createRoot } from "react-dom/client";
import { Composer } from "../components/Composer";
import { LocaleProvider } from "../lib/i18n";
import { ToastProvider } from "../lib/toast";
import type { CollaborationMode, DirEntry, ToolApprovalMode } from "../lib/types";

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

const menuRect = (height: number) => ({
  top: 0, left: 0, bottom: height, right: 360, width: 360, height, x: 0, y: 0, toJSON: () => {},
});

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
globalThis.FocusEvent = dom.window.FocusEvent;
globalThis.MouseEvent = dom.window.MouseEvent;
globalThis.PointerEvent = dom.window.MouseEvent as unknown as typeof PointerEvent;
globalThis.MutationObserver = dom.window.MutationObserver;
globalThis.File = dom.window.File;
globalThis.FileReader = dom.window.FileReader;
globalThis.localStorage = dom.window.localStorage;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
globalThis.ResizeObserver = TestResizeObserver;
// Layout stubs: jsdom has no layout engine, so the virtual menu would otherwise
// measure a 0px viewport and mount no rows (see composer-quick-command-bang).
Object.defineProperty(dom.window.HTMLElement.prototype, "getBoundingClientRect", {
  configurable: true,
  value(this: HTMLElement) {
    if (this.classList.contains("slashmenu")) return menuRect(360);
    if (this.classList.contains("slashmenu__row")) return menuRect(34);
    return menuRect(0);
  },
});
Object.defineProperty(dom.window.HTMLElement.prototype, "offsetWidth", {
  configurable: true,
  get: () => 600,
});
Object.defineProperty(dom.window.HTMLElement.prototype, "offsetHeight", {
  configurable: true,
  get(this: HTMLElement) {
    if (this.classList.contains("slashmenu")) return 360;
    if (this.classList.contains("slashmenu__row")) return 34;
    return 0;
  },
});
Object.defineProperty(dom.window.HTMLElement.prototype, "clientHeight", {
  configurable: true,
  get(this: HTMLElement) {
    if (this.classList.contains("slashmenu")) return 360;
    if (this.classList.contains("slashmenu__row")) return 34;
    return 0;
  },
});
Object.defineProperty(dom.window.HTMLElement.prototype, "clientWidth", {
  configurable: true,
  get: () => 360,
});
Object.defineProperty(dom.window.HTMLElement.prototype, "attachEvent", {
  configurable: true,
  value: () => {},
});
Object.defineProperty(dom.window.HTMLElement.prototype, "detachEvent", {
  configurable: true,
  value: () => {},
});
Object.defineProperty(dom.window.HTMLElement.prototype, "scrollIntoView", {
  configurable: true,
  value: () => {},
});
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

type TestWindow = Window & typeof globalThis & {
  HTMLTextAreaElement: typeof HTMLTextAreaElement;
  InputEvent: typeof InputEvent;
  KeyboardEvent: typeof KeyboardEvent;
};
const win = dom.window as unknown as TestWindow;

// Backend stubs: record what the @ flow asks for, answer by directory. Installed
// through defineProperty: the Wails global typing declares window.go as the full
// binding surface, and this suite only needs the two @ methods.
const listCalls: { tabId: string; rel: string }[] = [];
const searchCalls: { tabId: string; query: string }[] = [];
const DRIVE_ROOT: DirEntry[] = [
  { name: "1.workspace", isDir: true, path: "D:\\1.workspace", displayPath: "D:\\1.workspace" },
  { name: "notes.md", isDir: false, path: "D:\\notes.md", displayPath: "D:\\notes.md" },
];
const SUBDIR: DirEntry[] = [
  { name: "demo.ts", isDir: false, path: "D:\\1.workspace\\demo.ts", displayPath: "D:\\1.workspace\\demo.ts" },
];
Object.defineProperty(win, "go", {
  configurable: true,
  writable: true,
  value: {
    main: {
      App: {
        Commands: async () => [],
        Models: async () => [],
        ModelsForTab: async () => [],
        SlashArgs: async () => ({ items: [], from: 0 }),
        ListDirForTab: async (tabId: string, rel: string): Promise<DirEntry[]> => {
          listCalls.push({ tabId, rel });
          if (rel === "D:\\") return DRIVE_ROOT;
          if (rel === "D:\\1.workspace\\") return SUBDIR;
          return [];
        },
        SearchFileRefsForTab: async (tabId: string, query: string): Promise<DirEntry[]> => {
          searchCalls.push({ tabId, query });
          if (query === "foo") return [{ name: "foobar.txt", isDir: false }];
          return [];
        },
      },
    },
  },
});

function listRels(): string {
  return listCalls.map((call) => call.rel).join("|");
}

function searchQueries(): string {
  return searchCalls.map((call) => call.query).join("|");
}

function atRows(): string {
  return [...document.querySelectorAll<HTMLElement>(".slashmenu [role=\"option\"]")]
    .map((node) => node.textContent ?? "")
    .join("|");
}

function emptyHint(): string {
  return document.querySelector(".slashmenu__item--empty")?.textContent ?? "";
}

function composerTextarea(): HTMLTextAreaElement {
  const ta = document.querySelector<HTMLTextAreaElement>("#composer-input");
  if (!ta) throw new Error("plain composer textarea did not render");
  return ta;
}

// React's value tracker only reports a change (and fires onChange) when the DOM
// value moved outside its patched setter — same helper as the IME suite.
function setNativeValue(ta: HTMLTextAreaElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(win.HTMLTextAreaElement.prototype, "value")?.set;
  if (!setter) throw new Error("native textarea value setter unavailable");
  setter.call(ta, value);
}

async function typeText(ta: HTMLTextAreaElement, value: string) {
  await act(async () => {
    ta.focus();
    setNativeValue(ta, value);
    ta.setSelectionRange(value.length, value.length);
    ta.dispatchEvent(new win.InputEvent("input", { bubbles: true, data: value, inputType: "insertText", isComposing: false }));
    ta.dispatchEvent(new win.KeyboardEvent("keyup", { key: "@", bubbles: true }));
    await flushTimers();
  });
}

// The listing arrives over a promise and the virtualizer mounts rows on a later
// tick, so poll (inside act) until the scenario's settle condition holds. The
// settle condition is itself a key fact of the scenario (e.g. "the backend was
// asked for D:\"), so it is asserted rather than thrown on: a regression then
// reports every red assertion in one run and still reaches the @foo dual.
async function typeAndSettle(ta: HTMLTextAreaElement, text: string, settled: () => boolean, label: string) {
  await typeText(ta, text);
  for (let attempt = 0; attempt < 200 && !settled(); attempt += 1) {
    await act(async () => {
      await new Promise<void>((resolve) => setTimeout(resolve, 10));
    });
  }
  ok(settled(), label);
}

function resetCalls() {
  listCalls.length = 0;
  searchCalls.length = 0;
}

async function main() {
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);
  const props: Parameters<typeof Composer>[0] = {
    running: false,
    collaborationMode: "normal" as CollaborationMode,
    toolApprovalMode: "ask" as ToolApprovalMode,
    goal: "",
    cwd: "/repo",
    tabId: "tab-a",
    modelLabel: "reasonix",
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
    onSwitchModel: async () => true,
    onSetEffort: () => {},
    ready: true,
  };
  await act(async () => {
    root.render(
      <LocaleProvider>
        <ToastProvider>
          <Composer {...props} />
        </ToastProvider>
      </LocaleProvider>,
    );
    await flushTimers();
  });

  const ta = composerTextarea();

  console.log("\ntl2214 R2 @D:\\ input-time dropdown");

  // ①–③ drive root: the literal @D:\ case from the board pass.
  await typeAndSettle(ta, "@D:\\", () => listRels() === "D:\\", "ListDirForTab(D:\\)");
  eq(listRels(), "D:\\", "① @D:\\ asks ListDirForTab for the drive root (not \"\")");
  eq(searchQueries(), "", "② a directory-form token never reaches bare-name search");
  await typeAndSettle(ta, "@D:\\", () => atRows() === "1.workspace/|notes.md", "drive-root rows");
  eq(atRows(), "1.workspace/|notes.md", "③ the dropdown lists the drive root's entries");
  ok(listCalls.every((call) => call.tabId === "tab-a"), "directory requests stay scoped to the composer tab");

  // ④ subdirectory: the @D:\1.workspace\ case.
  resetCalls();
  await typeAndSettle(ta, "@D:\\1.workspace\\", () => listRels() === "D:\\1.workspace\\", "ListDirForTab(D:\\1.workspace\\)");
  await typeAndSettle(ta, "@D:\\1.workspace\\", () => atRows() === "demo.ts", "subdir rows");
  eq(listRels(), "D:\\1.workspace\\", "④ @D:\\1.workspace\\ lists that directory");
  eq(searchQueries(), "", "④ subdirectory token never reaches bare-name search");
  eq(atRows(), "demo.ts", "④ the dropdown lists the subdirectory's entries");

  // Dual: @foo (bare name) is untouched by the separator fix.
  resetCalls();
  await typeAndSettle(ta, "@foo", () => searchQueries() === "foo", "SearchFileRefsForTab(foo)");
  await typeAndSettle(ta, "@foo", () => atRows() === "foobar.txt", "@foo rows");
  eq(listRels(), "", "dual: @foo still lists the workspace root (rel \"\")");
  eq(searchQueries(), "foo", "dual: @foo still goes to bare-name search");
  eq(atRows(), "foobar.txt", "dual: @foo dropdown shows the search hit");
  eq(emptyHint(), "", "dual: @foo shows no directory placeholder");

  // 空列表禁止静默: a directory-form token whose listing is empty shows why.
  resetCalls();
  await typeAndSettle(ta, "@Z:\\", () => listRels() === "Z:\\", "ListDirForTab(Z:\\)");
  await typeAndSettle(ta, "@Z:\\", () => emptyHint() !== "", "empty-directory placeholder");
  eq(atRows(), "", "empty directory lists no entries");
  ok(emptyHint().includes("Z:\\"), "empty directory shows a reason line naming the directory");

  await act(async () => {
    root.unmount();
    await flushTimers();
  });
  dom.window.close();

  process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
  if (failed > 0) process.exit(1);
}

main().catch((error: unknown) => {
  process.stderr.write(`\nFAIL  tl2214-at-absolute-dir-dropdown: ${error instanceof Error ? error.stack ?? error.message : String(error)}\n`);
  dom.window.close();
  process.exit(1);
});
