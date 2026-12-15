// Run: node scripts/tsx-test.mjs src/__tests__/remote-panel-dir-unavailable-tl2188r6.test.tsx
//
// tl2188r6 frontend pins: a directory the SERVER refuses to list reads as a
// plain-language state, never as a wire error.
//
// 定谳 (NAS 取证 20261215): specific paths make the UGREEN sftp-server
// process die on first touch; the backend now reports it as
// remote.ErrDirListingUnavailable instead of "connection lost: read header:
// EOF" (the shape the user saw on 08:12/08:14).
//
// ① first page refused → the dedicated copy (no raw error text anywhere),
//    Retry still offered.
// ② 加载更多 refused after a good first page → loaded entries stay on
//    screen, the copy carries the loaded count, no raw error text.
// ③ an ordinary failure keeps the generic "Failed to load: {err}" shape
//    (the dedicated copy must not swallow unrelated errors).
//
// The dedicated copy is asserted through t() itself, so the pin is
// locale-independent. The mock error text mirrors remote.ErrDirListingUnavailable
// (cross-language contract documented in lib/remoteErrors.ts).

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
const { LocaleProvider, preloadLocale, t } = await import("../lib/i18n");
const { isRemoteDirUnavailable, REMOTE_DIR_UNAVAILABLE_MARK } = await import("../lib/remoteErrors");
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

function rowTexts(host: HTMLElement): string[] {
  return Array.from(host.querySelectorAll<HTMLElement>(".remote-tree__row")).map((r) => r.textContent ?? "");
}
function errorTexts(host: HTMLElement): string[] {
  return Array.from(host.querySelectorAll<HTMLElement>(".remote-panel__error")).map((r) => r.textContent ?? "");
}
function moreRow(host: HTMLElement): HTMLElement | null {
  return host.querySelector<HTMLElement>(".remote-tree__more");
}

// The production verdict message shape (internal/remote/client.go
// dirKillerError): "<sentinel>: <dir>: the server closed the SFTP channel on
// first access to this directory (its other directories are unaffected)".
function verdictError(dir: string): Error {
  return new Error(
    `remote: ${REMOTE_DIR_UNAVAILABLE_MARK}: ${dir}: the server closed the SFTP channel on first access to this directory (its other directories are unaffected)`,
  );
}

async function mount(listDirPage: (hostId: string, path: string) => Promise<RemoteDirPageView>) {
  const host = document.createElement("div");
  document.body.appendChild(host);
  const root = createRoot(host);
  await act(async () => {
    root.render(
      <LocaleProvider>
        <RemoteFilesTab hostId="box" connected={true} listDirPage={listDirPage} />
      </LocaleProvider>,
    );
  });
  await flush();
  return { host, root };
}

async function unmount(root: ReturnType<typeof createRoot>, host: HTMLElement) {
  await act(async () => { root.unmount(); });
  host.remove();
}

const RAW_MARKS = ["read header", "EOF", "connection lost", "sftp channel", "remote:"];

async function main() {
  // Pin one locale so the expectations below are stable on any machine.
  await preloadLocale("zh");

  // ── contract: the recognizer keys off the sentinel the backend emits ──
  ok(isRemoteDirUnavailable(verdictError("anc_data/1.程序代码")), "recognizer: production verdict shape is recognized");
  ok(!isRemoteDirUnavailable(new Error("connection lost: read header: EOF")), "recognizer: a wire error is NOT the verdict");
  ok(!isRemoteDirUnavailable(undefined) && !isRemoteDirUnavailable(""), "recognizer: empty values are not the verdict");

  // ── ① first page refused ──
  {
    const { host, root } = await mount(async () => { throw verdictError("."); });
    const errs = errorTexts(host);
    const wantCopy = t("remote.tree.dirUnavailable");
    ok(errs.length > 0, "first-refused: an error surface renders");
    ok(errs.every((x) => x === wantCopy), `first-refused: dedicated copy shown (${wantCopy})`);
    const all = host.textContent ?? "";
    ok(RAW_MARKS.every((m) => !all.includes(m)), "first-refused: no raw error text anywhere");
    ok(!all.includes(t("remote.tree.loadError", { err: "x" }).split(":")[0]), "first-refused: generic 'load failed' prefix not used");
    ok(Array.from(host.querySelectorAll("button")).some((b) => b.textContent === t("remote.tree.retry")), "first-refused: Retry still offered");
    await unmount(root, host);
  }

  // ── ② 加载更多 refused after a good first page ──
  {
    let call = 0;
    const { host, root } = await mount(async () => {
      call += 1;
      if (call === 1) return { entries: [fileEntry("kept-a"), fileEntry("kept-b")], done: false } as RemoteDirPageView;
      throw verdictError(".");
    });
    const texts = rowTexts(host);
    ok(texts.some((x) => x.includes("kept-a")) && texts.some((x) => x.includes("kept-b")), "more-refused: loaded prefix stays on screen");
    const row = moreRow(host);
    ok(Boolean(row), "more-refused: continuation row present before the click");
    if (row) row.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    await flush();
    const after = rowTexts(host);
    ok(after.some((x) => x.includes("kept-a")) && after.some((x) => x.includes("kept-b")), "more-refused: loaded prefix kept after the refusal");
    const wantCopy = t("remote.tree.dirUnavailableMore", { n: 2 });
    const errs = errorTexts(host);
    ok(errs.length > 0 && errs.every((x) => x === wantCopy), `more-refused: copy carries the loaded count (${wantCopy})`);
    ok(wantCopy.includes("2"), "more-refused: expected copy really contains the count");
    const all = host.textContent ?? "";
    ok(RAW_MARKS.every((m) => !all.includes(m)), "more-refused: no raw error text anywhere");
    await unmount(root, host);
  }

  // ── ③ an ordinary failure keeps the generic shape ──
  {
    const { host, root } = await mount(async () => { throw new Error("connection lost: read header: EOF"); });
    const errs = errorTexts(host);
    // dirErrs stores String(e) — JS renders an Error as "Error: <message>".
    const generic = t("remote.tree.loadError", { err: String(new Error("connection lost: read header: EOF")) });
    ok(errs.length > 0 && errs.every((x) => x === generic), `ordinary: generic copy unchanged (${generic})`);
    ok(!errs.some((x) => x === t("remote.tree.dirUnavailable")), "ordinary: dedicated copy not used for unrelated errors");
    await unmount(root, host);
  }

  process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
  if (failed > 0) process.exit(1);
}

await main();
