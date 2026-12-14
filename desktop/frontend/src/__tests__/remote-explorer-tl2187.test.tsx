// tl2187 hard-acceptance tests: the right-dock remote panel must never
// swallow tails of long content. Run:
//   node scripts/tsx-test.mjs src/__tests__/remote-explorer-tl2187.test.tsx
//
// Pins, per the task acceptance list:
//  1. an over-long load-error string renders in FULL (both the top-level
//     load-error banner and the per-directory inline error) — the old
//     nowrap+ellipsis pair on `.remote-tree__error-row .remote-panel__error`
//     (tl2199 rename; the selector was `.remote-tree__item--error` before the
//     recursive ul/li tree became the tl2199 virtualized flat-row tree)
//     force-cut "加载失败:Error: connection lost: E…" (user report 20261212);
//  2. an over-long file name renders in FULL with title={path} hover (rows
//     wrap; they are never hard-cut and never JS-sliced);
//  3. with no file preview open the tree owns the full panel height (no
//     mid-row fold above a blank pane); opening a preview restores the 45%
//     cap split;
//  4. breaking-red guards: the visual truncation mechanism lives in CSS, so
//     the test re-reads styles.css rule blocks — re-adding nowrap/ellipsis to
//     the guarded selectors, removing the wrap guarantees, dropping
//     title={path}, or re-capping the tree at 45% unconditionally must all
//     turn these tests red.

import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot } from "react-dom/client";

import { RemotePanel } from "../components/RemotePanel";
import { LocaleProvider, preloadDetectedLocale } from "../lib/i18n";
import type { AppBindings } from "../lib/bridge";
import type { RemoteDirEntry } from "../lib/types";
import { useRemoteStore } from "../store/remote";
import { ToastProvider } from "../lib/toast";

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
globalThis.Event = dom.window.Event;
globalThis.MouseEvent = dom.window.MouseEvent;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);

const flush = (ms = 0) => new Promise((resolve) => setTimeout(resolve, ms));

async function waitFor(label: string, predicate: () => boolean, timeoutMs = 1500) {
  const start = Date.now();
  while (Date.now() - start < timeoutMs) {
    if (predicate()) return;
    await act(async () => {
      await flush(20);
    });
  }
  ok(false, `${label} (timed out)`);
}

// ── CSS rule-block reader (the truncation mechanism is CSS-level) ──

const STYLES_CSS = readFileSync(fileURLToPath(new URL("../styles.css", import.meta.url)), "utf8");

/** Bodies of every rule whose selector ends with the given selector text. */
function cssBlocks(selector: string): string[] {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const re = new RegExp(`(^|[}\\s,])(${escaped})\\s*\\{([^}]*)\\}`, "g");
  const bodies: string[] = [];
  for (const match of STYLES_CSS.matchAll(re)) bodies.push(match[3]);
  return bodies;
}

// ── RemotePanel harness (same shape as remote-explorer-tl2167) ──

interface TestHarness {
  calls: { list: string[] };
  render(): Promise<void>;
  unmount(): Promise<void>;
}

async function installHarness(listResults: Array<RemoteDirEntry[] | string> = []) {
  await preloadDetectedLocale();
  const calls = { list: [] as string[] };
  let results = listResults;
  window.go = {
    main: {
      App: {
        ListRemoteDir: async (_hostId: string, path: string) => {
          calls.list.push(path);
          const item = results[calls.list.length - 1] ?? [];
          if (typeof item === "string") throw new Error(item);
          return item;
        },
        ReadRemoteFile: async (_hostId: string, path: string) => ({
          path,
          body: "",
          size: 1,
          mtimeUnix: 1_700_000_000,
          truncated: false,
          binary: false,
        }),
        DisconnectRemoteHost: async () => {},
        // tl2188r5: the component fetches paged listings through this binding;
        // wrap the same tape so existing list-tape assertions stay exact.
        ListRemoteDirPage: async (hostId: string, path: string) => {
          const app = window.go?.main?.App as unknown as { ListRemoteDir(h: string, p: string): Promise<RemoteDirEntry[]> };
          const entries = await app.ListRemoteDir(hostId, path);
          return { entries, done: true };
        },
        CloseRemoteDirListing: async () => {},
      } as Partial<AppBindings> as AppBindings,
    },
  };

  useRemoteStore.setState({
    explorerHostId: "box",
    explorerTab: "files",
    hosts: [{ id: "box", label: "Build box", host: "example.test", port: 22, user: "dev" } as never],
    statuses: { box: { hostId: "box", state: "connected" } as never },
  });

  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);
  const harness: TestHarness = {
    calls,
    async render() {
      await act(async () => {
        root.render(
          <ToastProvider>
            <LocaleProvider>
              <RemotePanel onClose={() => {}} />
            </LocaleProvider>
          </ToastProvider>,
        );
        await flush(20);
      });
    },
    async unmount() {
      await act(async () => {
        root.unmount();
      });
    },
  };
  return harness;
}

function rowByName(name: string): HTMLElement | null {
  return Array.from(document.querySelectorAll<HTMLElement>(".remote-tree__row")).find(
    (row) => row.textContent?.includes(name),
  ) ?? null;
}

async function main() {
  // Over-long fixtures (well past the ~276px panel line; ~565px of error text
  // was previously cut at the ellipsis boundary per the user screenshot).
  const longError =
    "Error: connection lost: EOF while reading packet from remote host during directory listing 0123456789abcdef0123456789abcdef";
  const longName =
    "1.0 本体与数据流分析模块设计与实现详细设计文档最终定稿版本合计归档副本.pdf";

  // ── 1. top-level load error: full string, never cut ──
  {
    const h = await installHarness([`connection lost: ${longError}`]);
    await h.render();
    await waitFor("top load-error banner appears", () => document.querySelector(".remote-tree__load-error") !== null);
    const bannerP = document.querySelector<HTMLElement>(".remote-tree__load-error p");
    // Test env detects the en locale (same premise as remote-explorer-tl2167).
    ok(bannerP?.textContent?.includes("Failed to load:") === true, "top banner carries the load-failed prefix");
    ok(bannerP?.textContent?.includes(longError) === true, "top banner contains the FULL error string (no tail cut)");
    await act(async () => {
      await h.unmount();
    });
  }

  // ── 2. per-directory inline error: full string, never ellipsized ──
  {
    const h = await installHarness([
      [{ name: "1.程序代码", path: "./1.程序代码", isDir: true, size: 0, mtimeUnix: 1, symlink: false }],
      longError,
    ]);
    await h.render();
    await waitFor("root dir listed", () => rowByName("1.程序代码/") !== null);
    await act(async () => {
      rowByName("1.程序代码/")!.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
      await flush(20);
    });
    await waitFor("inline dir error appears", () => document.querySelector(".remote-tree__error-row .remote-panel__error") !== null);
    const inlineErr = document.querySelector<HTMLElement>(".remote-tree__error-row .remote-panel__error");
    ok(inlineErr?.textContent?.includes(longError) === true, "inline dir error contains the FULL error string (was: ellipsis tail cut)");
    ok(inlineErr?.textContent?.includes("Failed to load:") === true, "inline dir error keeps the load-failed prefix");
    // Retry affordance still co-exists with the now-wrapped error.
    ok(inlineErr?.closest(".remote-tree__error-row")?.querySelector("button") !== null, "inline dir error still offers its retry button");
    await act(async () => {
      await h.unmount();
    });
  }

  // ── 3. over-long file name: full text + title hover, no preview pane ──
  {
    const longPath = `./${longName}`;
    const h = await installHarness([
      [
        { name: longName, path: longPath, isDir: false, size: 12, mtimeUnix: 1, symlink: false },
        { name: "sub", path: "./sub", isDir: true, size: 0, mtimeUnix: 1, symlink: false },
      ],
    ]);
    await h.render();
    await waitFor("long-name row listed", () => rowByName(longName) !== null);
    const row = rowByName(longName)!;
    ok(row.textContent?.includes(longName) === true, "long file name renders in FULL text (no JS-side slice)");
    ok(row.getAttribute("title") === longPath, "row carries title={path} for the hover full name");
    const dirRow = rowByName("sub/");
    ok(dirRow?.getAttribute("title") === "./sub", "directory row also carries title={path}");
    // No preview selected: tree owns the full height, no blank pane below.
    const filesRoot = document.querySelector(".remote-files");
    ok(filesRoot?.classList.contains("remote-files--preview-open") === false, "no-preview tree state drops the preview-open modifier");
    ok(document.querySelector(".remote-files__view") === null, "empty preview pane is not rendered (no blank block below the tree)");
    // Selecting a file restores the preview split.
    await act(async () => {
      row.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
      await flush(20);
    });
    ok(document.querySelector(".remote-files--preview-open") !== null, "selecting a file re-adds the preview-open modifier");
    ok(document.querySelector(".remote-files__view") !== null, "preview pane renders once a file is selected");
    await act(async () => {
      await h.unmount();
    });
  }

  // ── 4. breaking-red CSS guards: the visual cut mechanism stays removed ──
  {
    const inlineErrBlocks = cssBlocks(".remote-tree__error-row .remote-panel__error");
    ok(inlineErrBlocks.length === 1, "exactly one rule block styles the inline dir error");
    const inlineErrCss = inlineErrBlocks.join("\n");
    ok(!/text-overflow/.test(inlineErrCss), "RED GUARD: inline dir error block has no text-overflow (ellipsis re-add turns red)");
    ok(!/white-space:\s*nowrap/.test(inlineErrCss), "RED GUARD: inline dir error block has no nowrap");
    ok(/overflow-wrap:\s*anywhere/.test(inlineErrCss), "inline dir error block wraps long tokens");

    const rowBlocks = cssBlocks(".remote-tree__row");
    ok(rowBlocks.length === 1, "exactly one base rule block styles tree rows");
    const rowCss = rowBlocks.join("\n");
    ok(!/text-overflow/.test(rowCss), "RED GUARD: tree row block has no text-overflow");
    ok(/overflow-wrap:\s*anywhere/.test(rowCss), "RED GUARD: tree row block keeps the wrap guarantee (removal turns red)");

    const bannerPCss = cssBlocks(".remote-tree__load-error p").join("\n");
    ok(/overflow-wrap:\s*anywhere/.test(bannerPCss), "RED GUARD: top banner keeps overflow-wrap (removal turns red)");

    const treeBase = cssBlocks(".remote-files__tree").join("\n");
    ok(/flex:\s*1\s+1\s+auto/.test(treeBase), "RED GUARD: tree grows to the full body height when no preview is open");
    ok(/max-height:\s*none/.test(treeBase), "RED GUARD: tree has no unconditional 45% cap");
    const treeSplit = cssBlocks(".remote-files--preview-open .remote-files__tree").join("\n");
    ok(/max-height:\s*45%/.test(treeSplit), "preview-open state keeps the 45% split cap");
  }

  process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
  process.exit(failed === 0 ? 0 : 1);
}

await main();
