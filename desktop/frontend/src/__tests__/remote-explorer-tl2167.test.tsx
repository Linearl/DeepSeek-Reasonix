// tl2167 hard-acceptance tests for the remote explorer (RemotePanel Files
// tab). Run: node scripts/tsx-test.mjs src/__tests__/remote-explorer-tl2167.test.tsx
//
// Pins, per the task acceptance list:
//  1. right-click on a remote file row opens the menu with exactly the
//     download + properties pair (previously zero context menu);
//  2. a failed directory expansion renders an actionable retry + reconnect
//     hint instead of a silent empty list;
//  3. a remote image preview renders the media proxy <img> instead of the
//     "Binary file — not editable" dead end, and the over-cap variant steers
//     to download;
//  4. "Properties" shows size / permission / modified time from StatPath.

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

interface TestHarness {
  calls: { list: string[]; info: string[]; download: string[] };
  setListResults(results: Array<RemoteDirEntry[] | string>): void;
  setReadResult(result: Record<string, unknown>): void;
  render(): Promise<void>;
  unmount(): Promise<void>;
}

async function installHarness(listResults: Array<RemoteDirEntry[] | string> = [], readResult: Record<string, unknown> = {}) {
  await preloadDetectedLocale();
  const calls = { list: [] as string[], info: [] as string[], download: [] as string[] };
  let results = listResults;
  let read = readResult;
  window.go = {
    main: {
      App: {
        ListRemoteDir: async (_hostId: string, path: string) => {
          calls.list.push(path);
          const item = results[calls.list.length - 1] ?? [];
          if (typeof item === "string") throw new Error(item);
          return item;
        },
        ReadRemoteFile: async (_hostId: string, path: string) => {
          return { path, body: "", size: 1, mtimeUnix: 1_700_000_000, truncated: false, binary: false, ...read };
        },
        DownloadRemoteFile: async (_hostId: string, remotePath: string) => {
          calls.download.push(remotePath);
          return `/tmp/${remotePath.split("/").pop() ?? "file"}`;
        },
        RemoteFileInfo: async (_hostId: string, remotePath: string) => {
          calls.info.push(remotePath);
          return {
            path: remotePath,
            name: remotePath.split("/").pop() ?? "file",
            size: 123456,
            mtimeUnix: 1_700_000_500,
            modeString: "-rw-r--r--",
            isDir: false,
            symlink: false,
          };
        },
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
    setListResults(next) {
      results = next;
      calls.list = [];
    },
    setReadResult(next) {
      read = next;
    },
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

function fireContextMenu(row: HTMLElement) {
  row.dispatchEvent(new dom.window.MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 40, clientY: 40 }));
}

async function main() {
  // ── 1. right-click menu: file → download + properties; folder → properties
  {
    const h = await installHarness([
      [
        { name: "notes.txt", path: "./notes.txt", isDir: false, size: 12, mtimeUnix: 1_700_000_000, symlink: false },
        { name: "sub", path: "./sub", isDir: true, size: 0, mtimeUnix: 1_700_000_000, symlink: false },
      ],
    ]);
    await h.render();
    await waitFor("root dir listed", () => rowByName("notes.txt") !== null);

    const fileRow = rowByName("notes.txt");
    ok(fileRow !== null, "file row renders");
    await act(async () => {
      fireContextMenu(fileRow!);
      await flush(10);
    });
    const menu = document.querySelector(".floating-menu");
    ok(menu !== null, "right-click on a remote file opens a context menu (was: zero menu)");
    ok(menu?.textContent?.includes("Download to this machine") === true, "file menu offers download-to-local");
    ok(menu?.textContent?.includes("Properties") === true, "file menu offers properties");

    // Folder row: properties only (recursive folder download is a non-goal).
    await act(async () => {
      document.body.click();
      await flush(10);
      fireContextMenu(rowByName("sub/")!);
      await flush(10);
    });
    const folderMenu = document.querySelector(".floating-menu");
    ok(folderMenu?.textContent?.includes("Properties") === true, "folder menu offers properties");
    ok(folderMenu?.textContent?.includes("Download to this machine") === false, "folder menu hides download (non-goal)");

    await act(async () => {
      document.body.click();
      await flush(10);
    });
    await h.unmount();
  }

  // ── 2. failed expansion: actionable retry + reconnect hint, no silence
  {
    const h = await installHarness(["connection lost: EOF"]);
    await h.render();
    await waitFor("failure banner appears", () => document.querySelector(".remote-tree__load-error") !== null);
    const banner = document.querySelector(".remote-tree__load-error");
    ok(banner?.textContent?.includes("Failed to load") === true, "load failure surfaces the error text");
    ok(banner?.textContent?.includes("Retry") === true, "failure banner offers Retry");
    ok(banner?.textContent?.includes("disconnect and reconnect") === true, "failure banner carries the reconnect hint");

    // Retry succeeds → banner clears.
    h.setListResults([
      [{ name: "a.md", path: "./a.md", isDir: false, size: 3, mtimeUnix: 1, symlink: false }],
    ]);
    const retryButton = Array.from(banner?.querySelectorAll("button") ?? []).find((b) => b.textContent?.includes("Retry"));
    await act(async () => {
      retryButton?.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
      await flush(20);
    });
    await waitFor("banner clears after retry", () => document.querySelector(".remote-tree__load-error") === null);
    ok(rowByName("a.md") !== null, "retry lists the directory contents");
    await h.unmount();
  }

  // ── 3. image preview: media <img> instead of the binary dead end
  {
    const h = await installHarness(
      [[{ name: "chart.png", path: "./chart.png", isDir: false, size: 900, mtimeUnix: 1, symlink: false }]],
      { binary: true, kind: "image", mime: "image/png", url: "/__reasonix_workspace_media/tok/chart.png" },
    );
    await h.render();
    await waitFor("image row listed", () => rowByName("chart.png") !== null);
    await act(async () => {
      rowByName("chart.png")!.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
      await flush(20);
    });
    await waitFor("media image renders", () => document.querySelector(".remote-file-view__media img") !== null);
    const img = document.querySelector<HTMLImageElement>(".remote-file-view__media img");
    ok(img?.getAttribute("src") === "/__reasonix_workspace_media/tok/chart.png", "image src uses the media proxy URL");
    ok(document.body.textContent?.includes("Binary file — not editable.") === false, "binary dead-end text is gone for images");
    await h.unmount();
  }

  // ── 3b. over-cap image: download guidance instead of a dead end
  {
    const h = await installHarness(
      [[{ name: "big.png", path: "./big.png", isDir: false, size: 99_000_000, mtimeUnix: 1, symlink: false }]],
      { binary: true, kind: "image", mime: "image/png", mediaTooLarge: true },
    );
    await h.render();
    await waitFor("big image row listed", () => rowByName("big.png") !== null);
    await act(async () => {
      rowByName("big.png")!.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
      await flush(20);
    });
    await waitFor("over-cap hint appears", () => document.body.textContent?.includes("exceeds the preview size limit") === true);
    ok(document.querySelector(".remote-file-view__media img") === null, "over-cap image does not render an img");
    await h.unmount();
  }

  // ── 4. properties card shows size / permission / mtime
  {
    const h = await installHarness([
      [{ name: "run.sh", path: "./run.sh", isDir: false, size: 900, mtimeUnix: 1, symlink: false }],
    ]);
    await h.render();
    await waitFor("properties row listed", () => rowByName("run.sh") !== null);
    await act(async () => {
      fireContextMenu(rowByName("run.sh")!);
      await flush(10);
    });
    const propsButton = Array.from(document.querySelectorAll<HTMLButtonElement>(".floating-menu button")).find(
      (b) => b.textContent?.includes("Properties"),
    );
    await act(async () => {
      propsButton?.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
      await flush(20);
    });
    const card = document.querySelector(".remote-properties");
    ok(card !== null, "properties card opens");
    ok(card?.textContent?.includes("-rw-r--r--") === true, "properties card shows the permission bits");
    // tl2187 预存红修复：f67ff64a72 把属性浮卡从本地 IEC 单位（KiB）切到共享
    // formatBytes（KB/MB/GB 口径）但漏改本断言——基线 848700049a 上即红。
    // mock size=123456 → formatBytes → "121 KB"。
    ok(card?.textContent?.includes("121 KB") === true, "properties card shows the size");
    ok(card?.textContent?.includes("Modified") === true, "properties card shows the modified time");
    ok(h.calls.info.includes("./run.sh") === true, "properties calls RemoteFileInfo with the row path");
    await h.unmount();
  }

  process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
  process.exit(failed === 0 ? 0 : 1);
}

await main();
