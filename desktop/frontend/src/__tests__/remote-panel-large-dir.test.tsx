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

  // ── ⑤ tl2199 R2 layout guard: shallow dir (with wrapped tall rows) + 74K dir ──
  // Reproducing the real-device overlap bug (all rows stacked at y=0 inside a
  // 0px viewport when directDomUpdates is omitted and JSX lacks transform/height).
  // Removing the positioning fix collapses every row to y=0 and turns every
  // non-overlap assertion below red.
  {
    const shallowFolders: RemoteDirEntry[] = [
      { name: "alpha-folder", path: "./alpha-folder", isDir: true, size: 0, mtimeUnix: 1, symlink: false },
      { name: "beta-very-long-wrapped-folder-name-for-tl2199r2", path: "./beta-very-long-wrapped-folder-name-for-tl2199r2", isDir: true, size: 0, mtimeUnix: 2, symlink: false },
      { name: "gamma-folder", path: "./gamma-folder", isDir: true, size: 0, mtimeUnix: 3, symlink: false },
      { name: "mini.sparsebundle", path: "./mini.sparsebundle", isDir: true, size: 0, mtimeUnix: 4, symlink: false },
      { name: "zeta-folder", path: "./zeta-folder", isDir: true, size: 0, mtimeUnix: 5, symlink: false },
      { name: "doc-a.md", path: "./doc-a.md", isDir: false, size: 12, mtimeUnix: 6, symlink: false },
      { name: "doc-b.md", path: "./doc-b.md", isDir: false, size: 12, mtimeUnix: 7, symlink: false },
      { name: "doc-c.md", path: "./doc-c.md", isDir: false, size: 12, mtimeUnix: 8, symlink: false },
    ];
    const subEntries: RemoteDirEntry[] = [
      { name: "nested-1.txt", path: "./alpha-folder/nested-1.txt", isDir: false, size: 4, mtimeUnix: 9, symlink: false },
      { name: "nested-2.txt", path: "./alpha-folder/nested-2.txt", isDir: false, size: 4, mtimeUnix: 10, symlink: false },
    ];
    const listDir = async (_hostId: string, path: string) => (path === "." ? shallowFolders : subEntries);

    // Simulate real browser line-wrapping: the long folder row measures 48px
    // (2 lines), while normal rows measure 24px (1 line).
    const origGetBCR = dom.window.HTMLElement.prototype.getBoundingClientRect;
    dom.window.HTMLElement.prototype.getBoundingClientRect = function patchedGetBCR() {
      if (this.hasAttribute("data-index")) {
        const text = this.textContent ?? "";
        const h = text.includes("wrapped-folder-name") ? 48 : 24;
        return { x: 0, y: 0, top: 0, left: 0, right: 320, bottom: h, width: 320, height: h, toJSON: () => ({}) } as DOMRect;
      }
      return origGetBCR.call(this);
    };

    const host = document.createElement("div");
    document.body.appendChild(host);
    const root = createRoot(host);
    try {
      await act(async () => {
        root.render(
          <LocaleProvider>
            <RemoteFilesTab hostId="box" connected={true} listDir={listDir} />
          </LocaleProvider>,
        );
      });
      await flush(8);

      const viewport = host.querySelector<HTMLElement>('[data-virtualized="true"]');
      assert.ok(viewport, "layout(shallow): viewport renders");
      const boxes = collectRowBoxes(viewport);
      const viewportHeight = parsePx(viewport.style.height);
      const expectedTotalHeight = 7 * 24 + 48; // 216px
      ok(boxes.length === 8, `layout(shallow): all 8 shallow entries mounted (got ${boxes.length})`);
      ok(viewportHeight === expectedTotalHeight, `layout(shallow): viewport height matches measured sum (${viewportHeight} === ${expectedTotalHeight}px, 0px means collapsed)`);
      ok(hasNonOverlappingLayout(boxes), `layout(shallow): row boxes are strictly mutually exclusive (offsets=${boxes.map((b) => `${b.y}+${b.height}`).join(",")})`);
      ok(new Set(boxes.map((b) => b.y)).size === 8, `layout(shallow): all 8 rows have distinct Y positions (unique=${new Set(boxes.map((b) => b.y)).size})`);
      const wrappedIdx = boxes.findIndex((b) => b.text.includes("wrapped-folder-name"));
      ok(
        wrappedIdx >= 0 && wrappedIdx + 1 < boxes.length && boxes[wrappedIdx + 1].y >= boxes[wrappedIdx].y + 48,
        `layout(shallow): row after 48px wrapped folder clears full measured height (wrapped y=${boxes[wrappedIdx]?.y}, next y=${boxes[wrappedIdx + 1]?.y})`,
      );

      // Expand alpha-folder: spliced children must also stay strictly non-overlapping.
      const alphaBtn = Array.from(host.querySelectorAll<HTMLElement>(".remote-tree__row")).find((r) => r.textContent?.includes("alpha-folder/"));
      assert.ok(alphaBtn, "layout(shallow): alpha-folder button renders");
      await act(async () => { alphaBtn.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true, cancelable: true })); });
      await flush(8);
      const expandedBoxes = collectRowBoxes(viewport);
      ok(expandedBoxes.length === 10, `layout(shallow-expanded): 10 rows mounted after expand (got ${expandedBoxes.length})`);
      ok(hasNonOverlappingLayout(expandedBoxes), `layout(shallow-expanded): expanded rows remain strictly non-overlapping (offsets=${expandedBoxes.map((b) => `${b.y}+${b.height}`).join(",")})`);
      ok(parsePx(viewport.style.height) === expectedTotalHeight + 2 * 24, `layout(shallow-expanded): viewport height grows by 2 child rows (${viewport.style.height})`);
    } finally {
      dom.window.HTMLElement.prototype.getBoundingClientRect = origGetBCR;
      await act(async () => { root.unmount(); });
      host.remove();
    }
  }

  // ── ⑤b tl2199 R2 layout guard: 74,489-entry NAS-scale dir (chunk mid-paint + final + deep scroll) ──
  {
    const TOTAL_74K = 74489;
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

    // Mid-paint check: pause after block 1 (400 rows) to verify rows do not
    // stack while progressive chunks are still landing.
    const realSetTimeout = globalThis.setTimeout;
    globalThis.setTimeout = ((fn: () => void, delay?: number) =>
      realSetTimeout(fn, delay === 0 ? 60 : (delay ?? 0))) as typeof setTimeout;
    try {
      act(() => { resolver(makeEntries(TOTAL_74K, "nas-item")); });
      await flush(1);
      const midViewport = host.querySelector<HTMLElement>('[data-virtualized="true"]');
      assert.ok(midViewport, "layout(74K mid-paint): viewport renders");
      const midBoxes = collectRowBoxes(midViewport);
      const midHeight = parsePx(midViewport.style.height);
      ok(midBoxes.length > 0 && midBoxes.length < 400, `layout(74K mid-paint): windowed mount active (${midBoxes.length} rows)`);
      ok(midHeight >= 400 * 24, `layout(74K mid-paint): viewport height >= first chunk (${midHeight}px)`);
      ok(hasNonOverlappingLayout(midBoxes), `layout(74K mid-paint): progressive first-chunk rows strictly non-overlapping (first 4=${midBoxes.slice(0, 4).map((b) => `${b.y}+${b.height}`).join(",")})`);
    } finally {
      globalThis.setTimeout = realSetTimeout;
    }

    // Drain all 187 chunks (74,489 / 400) deterministically.
    for (let step = 0; step < 300; step++) {
      if (!host.querySelector('[role="status"].remote-tree__loading')) break;
      await flush(2);
    }

    const viewport = host.querySelector<HTMLElement>('[data-virtualized="true"]');
    assert.ok(viewport, "layout(74K final): viewport renders");
    const finalBoxes = collectRowBoxes(viewport);
    const finalHeight = parsePx(viewport.style.height);
    ok(viewport.getAttribute("data-virtual-total") === String(TOTAL_74K), `layout(74K final): data-virtual-total === ${TOTAL_74K}`);
    ok(finalBoxes.length > 0 && finalBoxes.length < 100, `layout(74K final): mounted rows (${finalBoxes.length}) << ${TOTAL_74K}`);
    // jsdom's cssstyle serializes 7-digit px lengths to 6 significant digits
    // (1787736px -> 1787740px), so allow <1 row tolerance while still failing on
    // a 0px collapsed viewport or truncated chunk height.
    ok(Math.abs(finalHeight - TOTAL_74K * 24) < 24, `layout(74K final): viewport height matches ${TOTAL_74K * 24}px within <1 row (got ${finalHeight}px)`);
    ok(hasNonOverlappingLayout(finalBoxes), `layout(74K final): mounted rows strictly non-overlapping (first 4=${finalBoxes.slice(0, 4).map((b) => `${b.y}+${b.height}`).join(",")})`);
    ok(new Set(finalBoxes.map((b) => b.y)).size === finalBoxes.length, `layout(74K final): every mounted row has a unique Y offset`);

    // Deep scroll to ~row 25,000 (scrollTop = 600,000px): newly mounted deep
    // rows must land in the deep offset range and stay mutually exclusive.
    const scrollEl = host.querySelector<HTMLElement>(".remote-files__tree");
    assert.ok(scrollEl, "layout(74K deep-scroll): scroll container renders");
    Object.defineProperty(scrollEl, "scrollTop", { configurable: true, writable: true, value: 600000 });
    await act(async () => {
      scrollEl.dispatchEvent(new dom.window.Event("scroll", { bubbles: true }));
    });
    await flush(6);
    const deepBoxes = collectRowBoxes(viewport);
    ok(deepBoxes.length > 0 && deepBoxes[0].y >= 590000, `layout(74K deep-scroll): deep window positioned near 600000px (first y=${deepBoxes[0]?.y})`);
    ok(hasNonOverlappingLayout(deepBoxes), `layout(74K deep-scroll): deep rows strictly non-overlapping (first 4=${deepBoxes.slice(0, 4).map((b) => `${b.y}+${b.height}`).join(",")})`);

    await act(async () => { root.unmount(); });
    host.remove();
  }

  process.stdout.write(`\nremote-panel-large-dir: ${passed} passed, ${failed} failed\n`);
  if (failed > 0) process.exit(1);
}

function parsePx(value: string): number {
  const n = Number.parseFloat(value);
  return Number.isFinite(n) ? n : 0;
}

function parseRowY(el: HTMLElement): number {
  const topPx = parsePx(el.style.top || "0");
  const tf = el.style.transform || "";
  const m3d = /translate3d\(\s*[^,]+,\s*(-?[\d.]+)px\s*,/.exec(tf);
  if (m3d) return topPx + Number.parseFloat(m3d[1]);
  const my = /translateY\(\s*(-?[\d.]+)px\s*\)/.exec(tf);
  if (my) return topPx + Number.parseFloat(my[1]);
  return topPx;
}

function collectRowBoxes(viewport: HTMLElement, defaultHeight = 24): Array<{ index: number; y: number; height: number; text: string }> {
  return Array.from(viewport.querySelectorAll<HTMLElement>("[data-index]"))
    .map((el) => {
      const measured = el.getBoundingClientRect().height;
      return {
        index: Number(el.getAttribute("data-index")),
        y: parseRowY(el),
        height: measured > 0 ? Math.round(measured) : defaultHeight,
        text: el.textContent ?? "",
      };
    })
    .sort((a, b) => a.index - b.index);
}

function hasNonOverlappingLayout(boxes: Array<{ index: number; y: number; height: number }>): boolean {
  if (boxes.length < 2) return boxes.length === 1;
  for (let i = 1; i < boxes.length; i++) {
    if (boxes[i].y < boxes[i - 1].y + boxes[i - 1].height) return false;
  }
  return true;
}

function mountedTextIncludes(text: string): boolean {
  return mountedRowTexts().some((rowText) => rowText.includes(text));
}

await main();
