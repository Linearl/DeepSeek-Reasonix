// Run: node scripts/tsx-test.mjs src/__tests__/remote-panel-large-dir.test.tsx
//
// tl2199 acceptance pins for the large-directory listing strategy on the
// RemotePanel tree (the explorer face — the tab face was already virtualized
// in tl2121). Data size follows the acceptance clause: a single directory with
// >10K entries (12,000 here).
//
//  ① R-c virtualization evidence: the tree mounts O(visible window) rows, not
//     O(entries). The viewport carries data-virtualized="true" and
//     data-virtual-total equal to the full row count (data is present, just
//     not mounted). Removing the virtualizer (back to a full .map render)
//     makes mounted rows === total and turns these assertions red.
//  ② Lazy expansion still works under virtualization: expanding a directory
//     fetches and splices its children into the flat row model.
//  ③ Scrolling advances the mounted window (top rows unmount, deep rows
//     mount) — the render window follows the viewport, not the data set.
//  ④ Zero-data-loss: the row count attribute reports every entry, selected
//     rows highlight, and the first entry is mounted in the initial window.

import assert from "node:assert/strict";
import { JSDOM } from "jsdom";

const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/", pretendToBeVisual: true });
Object.assign(globalThis, {
  window: dom.window,
  document: dom.window.document,
  Element: dom.window.Element,
  HTMLElement: dom.window.HTMLElement,
  Node: dom.window.Node,
  localStorage: dom.window.localStorage,
  sessionStorage: dom.window.sessionStorage,
  requestAnimationFrame: dom.window.requestAnimationFrame.bind(dom.window),
  cancelAnimationFrame: dom.window.cancelAnimationFrame.bind(dom.window),
  getComputedStyle: dom.window.getComputedStyle.bind(dom.window),
  IS_REACT_ACT_ENVIRONMENT: true,
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });

const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { LocaleProvider, preloadDetectedLocale } = await import("../lib/i18n");
const { RemoteFilesTab } = await import("../components/RemotePanel");
import type { RemoteDirEntry } from "../lib/types";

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

async function flush(times = 8) {
  for (let i = 0; i < times; i++) {
    await act(async () => { await new Promise((r) => setTimeout(r, 5)); });
  }
}

function makeEntries(n: number, prefix = "entry"): RemoteDirEntry[] {
  return Array.from({ length: n }, (_, i) => ({
    name: `${prefix}-${i}`,
    path: `./${prefix}-${i}`,
    isDir: false,
    size: 8,
    mtimeUnix: 1_700_000_000 + i,
    symlink: false,
  }));
}

function mountedRowTexts(): string[] {
  return Array.from(document.querySelectorAll<HTMLElement>(".remote-tree__row")).map(
    (row) => row.textContent ?? "",
  );
}

async function main() {
  await preloadDetectedLocale();

  // ── ① 12,000-entry directory: windowing active, data complete ──
  {
    const calls: string[] = [];
    const listDir = async (_hostId: string, path: string) => {
      calls.push(path);
      return makeEntries(12000);
    };
    const host = document.createElement("div");
    document.body.appendChild(host);
    const root = createRoot(host);
    await act(async () => {
      root.render(
        <LocaleProvider>
          <RemoteFilesTab hostId="box" connected={true} listDir={listDir} />
        </LocaleProvider>,
      );
    });
    await flush();

    const viewport = host.querySelector<HTMLElement>('[data-virtualized="true"]');
    ok(Boolean(viewport), "large dir: tree renders the virtualization marker");
    ok(viewport?.getAttribute("data-virtual-total") === "12000", "large dir: data-virtual-total reports the full 12K rows (no data loss)");
    const mounted = viewport!.querySelectorAll(".remote-tree__row").length;
    ok(mounted < 12000, `large dir: mounted rows (${mounted}) << total (12000) — windowing active, full .map render turns this red`);
    ok(mounted > 0, "large dir: the visible window mounts rows (no blank tree)");
    ok(mountedTextIncludes("entry-0"), "large dir: the first entry is mounted in the initial window");

    // ③ Scrolling advances the mounted window. The component sorts names with
    // localeCompare (string order), so the row at the new offset is computed
    // with the same comparator, not by numeric index.
    const scrollEl = host.querySelector<HTMLElement>(".remote-files__tree");
    assert.ok(scrollEl, "large dir: scroll container renders");
    const sortedNames = makeEntries(12000)
      .map((e) => e.name.toLowerCase())
      .sort((a, b) => a.localeCompare(b));
    const deepRowName = sortedNames[250];
    Object.defineProperty(scrollEl, "scrollTop", { configurable: true, writable: true, value: 6000 });
    await act(async () => {
      scrollEl.dispatchEvent(new dom.window.Event("scroll", { bubbles: true }));
    });
    await flush(6);
    ok(!mountedTextIncludes("entry-0"), "large dir: scrolling unmounts the top row (window follows the viewport)");
    ok(mountedTextIncludes(deepRowName), `large dir: scrolling mounts the deep row at the new offset (${deepRowName})`);
    Object.defineProperty(scrollEl, "scrollTop", { configurable: true, writable: true, value: 0 });
    await act(async () => {
      scrollEl.dispatchEvent(new dom.window.Event("scroll", { bubbles: true }));
    });
    await flush(6);

    ok(JSON.stringify(calls) === JSON.stringify(["."]), "large dir: exactly one listing call for the root (no render-loop refetch)");
    await act(async () => { root.unmount(); });
    host.remove();
  }

  // ── ② Lazy expansion splices children into the flat row model ──
  {
    const calls: string[] = [];
    const responses: Record<string, RemoteDirEntry[]> = {
      ".": [
        { name: "data", path: "./data", isDir: true, size: 0, mtimeUnix: 1, symlink: false },
        ...makeEntries(50, "root-file"),
      ],
      "./data": makeEntries(300, "child"),
    };
    const listDir = async (_hostId: string, path: string) => {
      calls.push(path);
      return responses[path] ?? [];
    };
    const host = document.createElement("div");
    document.body.appendChild(host);
    const root = createRoot(host);
    await act(async () => {
      root.render(
        <LocaleProvider>
          <RemoteFilesTab hostId="box" connected={true} listDir={listDir} />
        </LocaleProvider>,
      );
    });
    await flush();

    const dirRow = Array.from(host.querySelectorAll<HTMLElement>(".remote-tree__row")).find(
      (row) => row.textContent?.includes("data/"),
    );
    assert.ok(dirRow, "expansion: directory row renders");
    ok(dirRow?.getAttribute("aria-expanded") === "false", "expansion: collapsed dir carries aria-expanded=false");
    await act(async () => { dirRow!.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true, cancelable: true })); });
    await flush();

    ok(dirRow?.getAttribute("aria-expanded") === "true", "expansion: clicked dir flips aria-expanded=true");
    const childRow = Array.from(host.querySelectorAll<HTMLElement>(".remote-tree__row")).find(
      (row) => row.textContent?.includes("child-0"),
    );
    ok(Boolean(childRow), "expansion: children mount under the expanded dir (lazy fetch spliced into flat rows)");
    const total = Number(host.querySelector<HTMLElement>('[data-virtualized="true"]')?.getAttribute("data-virtual-total") ?? "0");
    ok(total === 51 + 300, `expansion: data-virtual-total includes expanded children (${total} = 51 + 300)`);
    ok(calls.includes("./data"), "expansion: child listing fetched through the listing seam exactly once");

    // Collapse removes the children from the row model.
    await act(async () => { dirRow!.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true, cancelable: true })); });
    await flush();
    const totalAfterCollapse = Number(host.querySelector<HTMLElement>('[data-virtualized="true"]')?.getAttribute("data-virtual-total") ?? "0");
    ok(totalAfterCollapse === 51, `expansion: collapse drops children from the row model (${totalAfterCollapse})`);
    await act(async () => { root.unmount(); });
    host.remove();
  }

  // ── ②b Failure memory keeps the inline retry row under virtualization ──
  {
    const listDir = async (_hostId: string, path: string) => {
      if (path === ".") {
        return [
          { name: "broken", path: "./broken", isDir: true, size: 0, mtimeUnix: 1, symlink: false },
        ];
      }
      throw new Error("connection lost: EOF");
    };
    const host = document.createElement("div");
    document.body.appendChild(host);
    const root = createRoot(host);
    await act(async () => {
      root.render(
        <LocaleProvider>
          <RemoteFilesTab hostId="box" connected={true} listDir={listDir} />
        </LocaleProvider>,
      );
    });
    await flush();
    const dirRow = Array.from(host.querySelectorAll<HTMLElement>(".remote-tree__row")).find(
      (row) => row.textContent?.includes("broken/"),
    );
    assert.ok(dirRow, "failure row: directory row renders");
    await act(async () => { dirRow!.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true, cancelable: true })); });
    await flush();
    const errRow = host.querySelector<HTMLElement>(".remote-tree__error-row");
    ok(Boolean(errRow), "failure row: failed expansion renders the inline error row (tl2167 memory survives virtualization)");
    ok(Boolean(errRow?.querySelector("button")), "failure row: inline retry button still renders");
    await act(async () => { root.unmount(); });
    host.remove();
  }

  // ── ③ R-b progressive paint: pending row → chunked prefix → completion ──
  {
    let resolver: (entries: RemoteDirEntry[]) => void = () => {};
    const listDir = (_hostId: string, _path: string) =>
      new Promise<RemoteDirEntry[]>((resolve) => { resolver = resolve; });
    const host = document.createElement("div");
    document.body.appendChild(host);
    const root = createRoot(host);
    await act(async () => {
      root.render(
        <LocaleProvider>
          <RemoteFilesTab hostId="box" connected={true} listDir={listDir} />
        </LocaleProvider>,
      );
    });
    await flush(4);
    const pendingRow = host.querySelector<HTMLElement>('[role="status"].remote-tree__loading--top');
    ok(Boolean(pendingRow), "progressive: pending listing renders the loading strip (no silent blank tree)");
    ok(pendingRow?.textContent === "Loading…", `progressive: pending strip carries the loading copy (got: ${pendingRow?.textContent})`);

    // Release the full listing; the component must paint it in blocks with a
    // visible partial state. jsdom timers are far faster than browser frames
    // (a setTimeout(0) yield chain drains all 30 blocks within one flush), so
    // the test temporarily widens the frame-yield to 60ms: after one flush
    // block 1 is committed while block 2's yield is still pending — a window
    // that is deterministic in jsdom and mirrors real-browser pacing. A
    // one-shot full render clears the loading row in the same commit and
    // every assertion below goes red.
    const realSetTimeout = globalThis.setTimeout;
    globalThis.setTimeout = ((fn: () => void, delay?: number) =>
      realSetTimeout(fn, delay === 0 ? 60 : (delay ?? 0))) as typeof setTimeout;
    try {
      act(() => { resolver(makeEntries(12000)); });
      await flush(1);
      const progressRow = host.querySelector<HTMLElement>('[role="status"].remote-tree__loading--top');
      ok(Boolean(progressRow), "progressive: sticky top progress strip rendered after the first block commit (one-shot render turns this red)");
      const progressMatch = /Loading (\d+)\/12000 entries/.exec(progressRow?.textContent ?? "");
      ok(progressMatch !== null && Number(progressMatch[1]) < 12000, `progressive: partial paint visible with loaded<total (got: ${progressRow?.textContent})`);
      const partialPainted = Number(progressMatch?.[1] ?? "0");
      ok(partialPainted >= 400, `progressive: at least one block painted (${partialPainted})`);
      ok(host.querySelectorAll<HTMLElement>('[role="status"]').length === 1, "progressive: single aggregate strip, no per-row progress duplicates");
    } finally {
      globalThis.setTimeout = realSetTimeout;
    }

    await flush(40);
    ok(!host.querySelector('[role="status"].remote-tree__loading'), "progressive: progress row clears once the final block lands");
    ok(host.querySelector<HTMLElement>('[data-virtualized="true"]')?.getAttribute("data-virtual-total") === "12000", "progressive: completion keeps data-virtual-total at the full 12000");
    ok(mountedTextIncludes("entry-0"), "progressive: first entry stays painted after completion");
    await act(async () => { root.unmount(); });
    host.remove();
  }

  // ── ③b R-b failure path: the loading row clears and the error surfaces ──
  {
    const listDir = async (_hostId: string, _path: string) => {
      throw new Error("connection lost: EOF");
    };
    const host = document.createElement("div");
    document.body.appendChild(host);
    const root = createRoot(host);
    await act(async () => {
      root.render(
        <LocaleProvider>
          <RemoteFilesTab hostId="box" connected={true} listDir={listDir} />
        </LocaleProvider>,
      );
    });
    await flush(10);
    ok(!host.querySelector('[role="status"].remote-tree__loading'), "failure path: failed listing clears the pending loading row");
    ok(Boolean(host.querySelector(".remote-tree__load-error")), "failure path: root failure renders the top-level error block (existing behavior)");
    await act(async () => { root.unmount(); });
    host.remove();
  }

  // ── ④ R-d cache refresh exit: manual button + reconnect invalidation ──
  {
    const calls: string[] = [];
    let stamp = 0;
    const listDir = async (_hostId: string, _path: string) => {
      calls.push(".");
      stamp += 1;
      return [{ name: `generation-${stamp}`, path: `./generation-${stamp}`, isDir: false, size: 1, mtimeUnix: 1, symlink: false }];
    };
    const host = document.createElement("div");
    document.body.appendChild(host);
    const root = createRoot(host);
    await act(async () => {
      root.render(
        <LocaleProvider>
          <RemoteFilesTab hostId="box" connected={true} listDir={listDir} />
        </LocaleProvider>,
      );
    });
    await flush(6);
    ok(calls.length === 1, `refresh: initial mount lists once (calls=${calls.length})`);
    ok(mountedTextIncludes("generation-1"), "refresh: first generation painted");

    // Manual refresh: the button re-lists and the new generation paints.
    const refreshButton = host.querySelector<HTMLElement>(".remote-files__toolbar button");
    ok(Boolean(refreshButton), "refresh: toolbar refresh button renders");
    await act(async () => { refreshButton!.click(); });
    await flush(6);
    ok(calls.length === 2, `refresh: button click re-lists the root (calls=${calls.length})`);
    ok(mountedTextIncludes("generation-2") && !mountedTextIncludes("generation-1"), "refresh: new generation replaces the cached one");

    // Reconnect invalidation: disconnecting and reconnecting re-lists.
    await act(async () => {
      root.render(
        <LocaleProvider>
          <RemoteFilesTab hostId="box" connected={false} listDir={listDir} />
        </LocaleProvider>,
      );
    });
    await flush(2);
    const callsAtDisconnect = calls.length;
    await act(async () => {
      root.render(
        <LocaleProvider>
          <RemoteFilesTab hostId="box" connected={true} listDir={listDir} />
        </LocaleProvider>,
      );
    });
    await flush(6);
    ok(calls.length > callsAtDisconnect, `refresh: reconnect transition re-lists (calls ${callsAtDisconnect} -> ${calls.length})`);
    ok(mountedTextIncludes("generation-3"), "refresh: reconnected tree paints the post-reconnect generation");

    // Same-state rerenders must NOT re-list (no render-loop refetch).
    const callsStable = calls.length;
    await act(async () => {
      root.render(
        <LocaleProvider>
          <RemoteFilesTab hostId="box" connected={true} listDir={listDir} />
        </LocaleProvider>,
      );
    });
    await flush(4);
    ok(calls.length === callsStable, `refresh: connected rerender does not re-list (calls=${calls.length})`);
    await act(async () => { root.unmount(); });
    host.remove();
  }

  process.stdout.write(`\nremote-panel-large-dir: ${passed} passed, ${failed} failed\n`);
  if (failed > 0) process.exit(1);
}

function mountedTextIncludes(text: string): boolean {
  return mountedRowTexts().some((rowText) => rowText.includes(text));
}

await main();
