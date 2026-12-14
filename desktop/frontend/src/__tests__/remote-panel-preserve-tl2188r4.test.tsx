// Run: node scripts/tsx-test.mjs src/__tests__/remote-panel-preserve-tl2188r4.test.tsx
//
// tl2188r4 C3 acceptance pins: partial result preservation (tree not cleared
// on reconnect/error).
//
// ① loadDir failure preserves old entries: when a re-listing fails, the tree
//    keeps showing the last known entries instead of a partial new listing.
//    (Production: reconnect → refreshAll → loadDir fails mid-stream → 74K
//    tree collapses to 400 entries.)
// ② refreshAll does not clear dirErrs upfront: errors persist until the
//    re-listing succeeds.
// ③ loadDir success clears the error and updates entries.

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

function mountedTextIncludes(text: string): boolean {
  return mountedRowTexts().some((t) => t.includes(text));
}

async function main() {
  await preloadDetectedLocale();

  // ── ① loadDir failure preserves old entries ──
  {
    let callCount = 0;
    const listDir = async (_hostId: string, _path: string) => {
      callCount++;
      if (callCount === 1) {
        // First call: return 10 entries.
        return makeEntries(10);
      }
      // Second call: fail (simulates a failed re-listing after reconnect).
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

    // First listing succeeded: 10 entries rendered.
    ok(mountedTextIncludes("entry-0"), "preserve: first listing renders entries");
    ok(mountedTextIncludes("entry-9"), "preserve: first listing renders all entries");

    // Simulate disconnect→connect transition: connected goes false then true.
    // This triggers refreshAll → loadDir (second call, which fails).
    await act(async () => {
      root.render(
        <LocaleProvider>
          <RemoteFilesTab hostId="box" connected={false} listDir={listDir} />
        </LocaleProvider>,
      );
    });
    await flush();
    await act(async () => {
      root.render(
        <LocaleProvider>
          <RemoteFilesTab hostId="box" connected={true} listDir={listDir} />
        </LocaleProvider>,
      );
    });
    await flush();

    // The failed re-listing must NOT clear the old entries.
    ok(mountedTextIncludes("entry-0"), "preserve: failed re-listing keeps old entries (entry-0 still visible)");
    ok(mountedTextIncludes("entry-9"), "preserve: failed re-listing keeps old entries (entry-9 still visible)");
    // The error should be shown.
    const errRow = host.querySelector(".remote-tree__error-row, .remote-panel__error");
    ok(Boolean(errRow), "preserve: error row renders after failed re-listing");

    root.unmount();
  }

  // ── ② loadDir success clears error and updates entries ──
  {
    let callCount = 0;
    const listDir = async (_hostId: string, _path: string) => {
      callCount++;
      if (callCount === 1) {
        return makeEntries(5, "old");
      }
      if (callCount === 2) {
        throw new Error("connection lost: EOF");
      }
      // Third call: succeed with new entries.
      return makeEntries(3, "new");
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

    ok(mountedTextIncludes("old-0"), "clear-error: first listing renders old entries");

    // Disconnect→connect: triggers refreshAll (second call, fails).
    await act(async () => {
      root.render(
        <LocaleProvider>
          <RemoteFilesTab hostId="box" connected={false} listDir={listDir} />
        </LocaleProvider>,
      );
    });
    await flush();
    await act(async () => {
      root.render(
        <LocaleProvider>
          <RemoteFilesTab hostId="box" connected={true} listDir={listDir} />
        </LocaleProvider>,
      );
    });
    await flush();

    ok(mountedTextIncludes("old-0"), "clear-error: failed re-listing keeps old entries");

    // Disconnect→connect again: triggers refreshAll (third call, succeeds).
    await act(async () => {
      root.render(
        <LocaleProvider>
          <RemoteFilesTab hostId="box" connected={false} listDir={listDir} />
        </LocaleProvider>,
      );
    });
    await flush();
    await act(async () => {
      root.render(
        <LocaleProvider>
          <RemoteFilesTab hostId="box" connected={true} listDir={listDir} />
        </LocaleProvider>,
      );
    });
    await flush();

    // Successful re-listing updates entries and clears the error.
    ok(mountedTextIncludes("new-0"), "clear-error: successful re-listing renders new entries");
    ok(!mountedTextIncludes("old-0"), "clear-error: successful re-listing replaces old entries");
    const errRow = host.querySelector(".remote-tree__error-row, .remote-panel__error");
    ok(!errRow, "clear-error: successful re-listing clears the error row");

    root.unmount();
  }

  process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
  if (failed > 0) process.exit(1);
}

await main();
