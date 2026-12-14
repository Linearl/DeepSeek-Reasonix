// Run: node scripts/tsx-test.mjs src/__tests__/remote-panel-paged-tl2188r5.test.tsx
//
// tl2188r5 S1 策略面 frontend pins: paged listing + user-paced 加载更多.
//
// ① done=false page 1 renders entries AND the 加载更多 continuation row.
// ② clicking 加载更多 fetches the next page, appends + re-sorts (dirs first).
// ③ the final page (done=true) removes the continuation row.
// ④ a done=true first page (small dir) shows NO continuation row — small-dir
//    UX is byte-identical to the pre-R5 full listing.
// ⑤ a failed loadMore keeps the loaded prefix and renders the retryable
//    error row (r4 C3 semantics on the continuation path).
// ⑥ collapsing a dir calls CloseRemoteDirListing (releases the server-side
//    handle early) and clears the has-more affordance.
// ⑦ the legacy listDir test seam wraps as a single done page (the tl2199r2
//    53-sentinel file keeps passing untouched through the same component).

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
import type { RemoteDirEntry, RemoteDirPageView } from "../lib/types";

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

function fileEntry(name: string): RemoteDirEntry {
  return { name, path: `./${name}`, isDir: false, size: 8, mtimeUnix: 1_700_000_000, symlink: false };
}
function dirEntry(name: string): RemoteDirEntry {
  return { name, path: `./${name}`, isDir: true, size: 0, mtimeUnix: 1_700_000_000, symlink: false };
}

function rowTexts(host: HTMLElement): string[] {
  return Array.from(host.querySelectorAll<HTMLElement>(".remote-tree__row")).map((r) => r.textContent ?? "");
}
function textIncludes(host: HTMLElement, text: string): boolean {
  return rowTexts(host).some((t) => t.includes(text));
}
function moreRow(host: HTMLElement): HTMLElement | null {
  return host.querySelector<HTMLElement>(".remote-tree__more");
}

async function mountListDirPage(
  listDirPage: (hostId: string, path: string) => Promise<RemoteDirPageView>,
  closeDirListing?: (hostId: string, path: string) => void,
) {
  const host = document.createElement("div");
  document.body.appendChild(host);
  const root = createRoot(host);
  await act(async () => {
    root.render(
      <LocaleProvider>
        <RemoteFilesTab hostId="box" connected={true} listDirPage={listDirPage} closeDirListing={closeDirListing} />
      </LocaleProvider>,
    );
  });
  await flush();
  return { host, root };
}

async function main() {
  await preloadDetectedLocale();

  // ── ① + ② + ③: paged listing, continuation row, append + re-sort, done removes row ──
  {
    const pages: RemoteDirPageView[] = [
      { entries: [fileEntry("page1-a"), fileEntry("page1-b")], done: false },
      // page 2 carries a DIR whose name sorts before page-1 files: after the
      // merge, dirs-first re-sorting must surface it at the top.
      { entries: [dirEntry("aaa-dir")], done: true },
    ];
    let call = 0;
    const listDirPage = async () => pages[call++] ?? { entries: [], done: true };
    const { host, root } = await mountListDirPage(listDirPage);

    ok(textIncludes(host, "page1-a"), "paged: page 1 renders");
    ok(Boolean(moreRow(host)), "paged: done=false renders the 加载更多 row");

    const row = moreRow(host);
    ok(Boolean(row && row.textContent?.includes("2")), "paged: continuation row shows the loaded count");
    await act(async () => {
      row!.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    });
    await flush();

    ok(textIncludes(host, "aaa-dir"), "paged: page 2 entries appended");
    const texts = rowTexts(host);
    const dirIdx = texts.findIndex((t) => t.includes("aaa-dir"));
    const fileIdx = texts.findIndex((t) => t.includes("page1-a"));
    ok(dirIdx !== -1 && fileIdx !== -1 && dirIdx < fileIdx, "paged: merged listing re-sorted dirs-first");
    ok(!moreRow(host), "paged: done=true removes the continuation row");

    root.unmount();
    host.remove();
  }

  // ── ④: done=true first page shows no continuation row (small dir unchanged) ──
  {
    const listDirPage = async (): Promise<RemoteDirPageView> => ({
      entries: [fileEntry("only-file")],
      done: true,
    });
    const { host, root } = await mountListDirPage(listDirPage);
    ok(textIncludes(host, "only-file"), "small: entry renders");
    ok(!moreRow(host), "small: done=true first page has no 加载更多 row");
    root.unmount();
    host.remove();
  }

  // ── ⑤: failed loadMore keeps the loaded prefix + error row ──
  {
    let call = 0;
    const listDirPage = async (): Promise<RemoteDirPageView> => {
      call++;
      if (call === 1) return { entries: [fileEntry("kept-a"), fileEntry("kept-b")], done: false };
      throw new Error("connection lost: EOF");
    };
    const { host, root } = await mountListDirPage(listDirPage);
    const row = moreRow(host);
    await act(async () => {
      row!.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    });
    await flush();

    ok(textIncludes(host, "kept-a"), "more-error: loaded prefix kept after failed continuation");
    ok(textIncludes(host, "kept-b"), "more-error: loaded prefix kept (second entry)");
    const errRow = host.querySelector(".remote-tree__error-row, .remote-panel__error");
    ok(Boolean(errRow), "more-error: retryable error row renders");
    // The continuation row is still offered (more pages may exist) — retry
    // re-arms a fresh pager.
    ok(Boolean(moreRow(host)), "more-error: continuation still offered for retry");
    root.unmount();
    host.remove();
  }

  // ── ⑥: collapse calls CloseRemoteDirListing and clears the affordance ──
  {
    const closed: string[] = [];
    const pages: RemoteDirPageView[] = [
      // Root: one dir + one file, more pages exist.
      { entries: [dirEntry("big-dir"), fileEntry("root-file")], done: false },
      // big-dir page 1: also paged.
      { entries: [fileEntry("inner-1")], done: false },
    ];
    let call = 1; // root already consumed by mount
    const listDirPage = async (_hostId: string, path: string) => {
      if (path === ".") return pages[0];
      return pages[call++] ?? { entries: [], done: true };
    };
    const closeDirListing = (_hostId: string, path: string) => closed.push(path);
    const { host, root } = await mountListDirPage(listDirPage, closeDirListing);

    ok(Boolean(moreRow(host)), "collapse: root has-more renders");
    // Expand big-dir (click its row).
    const dirRow = Array.from(host.querySelectorAll<HTMLElement>(".remote-tree__row")).find((r) =>
      (r.textContent ?? "").includes("big-dir"),
    );
    ok(Boolean(dirRow), "collapse: dir row renders");
    await act(async () => {
      dirRow!.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    });
    await flush();
    ok(textIncludes(host, "inner-1"), "collapse: expanded dir loads its page");

    // Collapse big-dir.
    const dirRow2 = Array.from(host.querySelectorAll<HTMLElement>(".remote-tree__row")).find((r) =>
      (r.textContent ?? "").includes("big-dir"),
    );
    await act(async () => {
      dirRow2!.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    });
    await flush();

    ok(closed.includes("./big-dir"), `collapse: CloseRemoteDirListing called with the dir path (${JSON.stringify(closed)})`);
    root.unmount();
    host.remove();
  }

  // ── ⑦: legacy listDir seam wraps as one done page (53-sentinel compat) ──
  {
    const listDir = async () => [fileEntry("legacy-a"), fileEntry("legacy-b")];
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
    ok(textIncludes(host, "legacy-a"), "legacy: listDir seam still renders");
    ok(!moreRow(host), "legacy: listDir seam wraps as done page (no continuation row)");
    root.unmount();
    host.remove();
  }

  process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
  if (failed > 0) process.exit(1);
}

await main();
