import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { useTranscriptRowRenderer } from "../components/useTranscriptRowRenderer";
import { LocaleProvider, preloadLocale } from "../lib/i18n";
import { buildTranscriptRows, buildTurnModels, EMPTY_FOLDS } from "../lib/transcriptRows";
import type { Item } from "../lib/useController";
import { isReadOnlyTool } from "../lib/useController";

type Tool = Extract<Item, { kind: "tool" }>;
const wait = () => new Promise<void>((resolve) => setImmediate(resolve));
const imageTool = (id: string, path: string, status: Tool["status"] = "done"): Tool => ({
  kind: "tool", id, name: "view_image", readOnly: true, status,
  args: JSON.stringify({ path }), output: `[image: image/png, 2x2] ${path}`,
});

const dom = new JSDOM("<!doctype html><html><body><div id='root'></div></body></html>", { url: "http://localhost/", pretendToBeVisual: true });
Object.assign(globalThis, {
  window: dom.window, document: dom.window.document, Node: dom.window.Node,
  Element: dom.window.Element, HTMLElement: dom.window.HTMLElement,
  MouseEvent: dom.window.MouseEvent, Event: dom.window.Event,
  IS_REACT_ACT_ENVIRONMENT: true,
  requestAnimationFrame: dom.window.requestAnimationFrame.bind(dom.window),
  cancelAnimationFrame: dom.window.cancelAnimationFrame.bind(dom.window),
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
let failures = new Set(["missing.png"]);
const reads: string[] = [];
const copied: ClipboardItem[] = [];
const saved: Array<{ path: string; payload: string; base64: boolean }> = [];
let mediaFetchFails = false;
class ClipboardItemMock {
  constructor(readonly items: Record<string, Blob>) { }
}
Object.assign(globalThis, {
  ClipboardItem: ClipboardItemMock,
  createImageBitmap: async () => ({ width: 2, height: 2, close() { } }),
  fetch: async () => ({
    ok: !mediaFetchFails, status: mediaFetchFails ? 404 : 200,
    headers: { get: (name: string) => name.toLowerCase() === "content-type" ? "image/jpeg" : null },
    blob: async () => new Blob(["jpeg-source"], { type: "image/jpeg" }),
    arrayBuffer: async () => new TextEncoder().encode("original-jpeg-bytes").buffer,
  }),
});
Object.defineProperty(dom.window.navigator, "clipboard", { configurable: true, value: { write: async (items: ClipboardItem[]) => { copied.push(...items); } } });
Object.defineProperty(dom.window.HTMLCanvasElement.prototype, "getContext", { configurable: true, value: () => ({ drawImage() { } }) });
Object.defineProperty(dom.window.HTMLCanvasElement.prototype, "toBlob", { configurable: true, value: (callback: (blob: Blob) => void, type: string) => callback(new Blob(["png-copy"], { type })) });
const go = window as unknown as { go?: unknown };
const previousGo = go.go;
go.go = { main: { App: { PickExportFile: async (name: string) => `C:\\saved\\${name}`, SaveExportFile: async (path: string, payload: string, base64: boolean) => { saved.push({ path, payload, base64 }); }, ReadFileForTab: async (_tab: string, path: string) => {
  reads.push(path);
  if (failures.has(path)) return { path, body: "", size: 0, truncated: false, binary: false, err: "not found" };
  return { path, body: "", size: 1, truncated: false, binary: true, kind: "image", mime: "image/jpeg", url: `/__reasonix_workspace_media/token/${path}` };
} } } };

const root = createRoot(document.getElementById("root")!);
const items: Item[] = [];
for (let i = 0; i < 5; i++) {
  items.push(imageTool(`image-${i}`, `image-${i}.png`));
  if (i < 4) items.push({ kind: "tool", id: `read-${i}`, name: "read_file", readOnly: true, status: "done", args: '{"path":"note.txt"}', output: "ordinary tool output" });
}
items.push(imageTool("missing", "missing.png"));
items.push({ ...imageTool("error-image", "error.png", "error"), error: "read rejected" });
items.push(imageTool("running-image", "running.png", "running"));

const models = buildTurnModels([
  { kind: "user", id: "u-preview", text: "inspect images" },
  ...items,
  { kind: "assistant", id: "a-preview", text: "done", reasoning: "", streaming: false },
]);
const rows = buildTranscriptRows(models, {
  folds: EMPTY_FOLDS,
  foldPreference: "expanded",
  hasOlderHistory: false,
  turnForUser: () => undefined,
});
const batchRow = rows.find((row) => row.kind === "tool-batch");
const runningRow = rows.find((row) => row.kind === "tool" && row.item.id === "running-image");
assert.ok(batchRow && batchRow.kind === "tool-batch", "the production transcript row builder groups adjacent read-only calls");

function ProductionTranscriptBatch() {
  const renderRow = useTranscriptRowRenderer({
    tabId: "tab-1",
    checkpoints: [],
    subcallsByParent: new Map(),
    running: false,
    actionPending: false,
    rewindDisabled: true,
    lastTurn: undefined,
    onFoldToggle: () => {},
    onReasoningManualOpen: () => {},
    reasoningFoldIntent: () => undefined,
    onReasoningFoldIntent: () => {},
    onPrompt: () => {},
  });
  return <>{renderRow(batchRow!)}{runningRow ? renderRow(runningRow) : null}</>;
}
try {
  await preloadLocale("en");
  assert.equal(isReadOnlyTool("view_image"), true, "legacy persisted view_image calls are classified read-only");
  await act(async () => {
    root.render(createElement(LocaleProvider, null, createElement(ProductionTranscriptBatch)));
    await import("../components/ViewedImage");
    await wait();
  });
  assert.ok(document.querySelector('[data-viewed-image-batch="collapsed"]'), "collapsed production tool batch exposes its aggregate image gallery outside the hidden body");
  assert.equal(document.querySelectorAll('[data-viewed-image-batch="collapsed"]').length, 1, "scattered view_image calls share one collapsed gallery");
  assert.equal(document.querySelectorAll(".readonly-batch__body .tool__viewed-images").length, 0, "collapsed batch does not duplicate per-row galleries inside the hidden body");
  assert.equal(document.querySelectorAll("[data-viewed-image=true] img").length, 4, "first four successful images appear inline");
  assert.ok(document.querySelector(".tool__viewed-image-more")?.textContent?.includes("+2"), "images beyond the first four fold behind +N");
  assert.equal(document.querySelectorAll(".tool__viewed-images-title")[0]?.textContent, "Viewed 6 image(s)", "gallery title reports actual image count, including unreadable paths");
  assert.ok(document.querySelector(".tool__viewed-image-details"), "grouped image calls retain expandable original tool details");
  assert.ok(document.body.textContent?.includes("read rejected"), "failed invocation remains visible as its tool card");
  assert.ok(document.body.textContent?.includes("running.png"), "running invocation remains on the ordinary tool card path");
  const readHead = () => document.querySelector<HTMLButtonElement>('.readonly-batch__body .tool[data-entrance="read-0"] > .tool__head')!;
  assert.ok(readHead().parentElement?.querySelector(".tool__body")?.textContent?.includes("ordinary tool output"), "ordinary output stays in its folded tool card");
  assert.equal(document.querySelector('.tool__viewed-image img[alt="error.png"]'), null, "error invocations never render image thumbnails");
  assert.equal(document.querySelector('.tool__viewed-image img[alt="running.png"]'), null, "running invocations never render image thumbnails");
  assert.equal(reads.length, 6, "running/error invocations are not preview-loaded");
  await act(async () => { document.querySelector<HTMLButtonElement>(".tool__viewed-image-more")!.click(); await wait(); });
  assert.equal(document.querySelectorAll("[data-viewed-image=true] img").length, 5, "expanding +N shows every image");
  assert.ok([...document.querySelectorAll(".tool__viewed-image-failed")].some((el) => el.textContent?.includes("missing.png")), "failed reads keep a filename placeholder");
  await act(async () => { document.querySelector<HTMLButtonElement>(".readonly-batch > .reasoning__head")!.click(); await wait(); });
  assert.equal(document.querySelector('[data-viewed-image-batch="collapsed"]'), null, "expanded production tool batch removes its aggregate gallery");
  assert.equal([...document.querySelectorAll(".readonly-batch .tool__viewed-images-title")].filter((el) => el.textContent === "Viewed 1 image(s)").length, 6, "expanded production tool batch shows each view_image thumbnail in its own tool row");
  assert.equal(document.querySelectorAll(".readonly-batch__body .tool__viewed-images").length, 6, "expanded batch contains exactly one preview per successful image row");
  await act(async () => { document.querySelector<HTMLButtonElement>(".tool__viewed-image-button")!.click(); await import("../components/ImageViewer"); await wait(); });
  assert.ok(document.querySelector(".image-viewer-backdrop"), "thumbnail click opens the shared image viewer");
  assert.ok(document.querySelector(".image-viewer__zoom"), "shared viewer exposes zoom controls");
  const viewerImage = document.querySelector<HTMLImageElement>(".image-viewer__image")!;
  await act(async () => { viewerImage.dispatchEvent(new dom.window.MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 40, clientY: 50 })); await wait(); });
  assert.equal(document.querySelectorAll('.image-viewer__context-menu [role="menuitem"]').length, 2, "right-click menu offers copy and save");
  await act(async () => { document.querySelector<HTMLButtonElement>('.image-viewer__context-menu [role="menuitem"]')!.click(); await wait(); });
  assert.ok(copied[0] instanceof ClipboardItemMock, "copy writes a ClipboardItem");
  assert.equal(Object.keys((copied[0] as unknown as ClipboardItemMock).items)[0], "image/png", "JPEG clipboard source is converted to PNG");
  await act(async () => { viewerImage.dispatchEvent(new dom.window.MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 40, clientY: 50 })); await wait(); });
  await act(async () => { document.querySelectorAll<HTMLButtonElement>('.image-viewer__context-menu [role="menuitem"]')[1]!.click(); await wait(); });
  assert.equal(saved.length, 1, "save action calls the existing native save bridge");
  assert.equal(saved[0]?.base64, true, "save preserves original image bytes instead of clipboard PNG bytes");
  assert.equal(saved[0]?.payload, Buffer.from("original-jpeg-bytes").toString("base64"), "relative media URL saves original JPEG bytes");
  mediaFetchFails = true;
  await act(async () => { viewerImage.dispatchEvent(new dom.window.MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 40, clientY: 50 })); await wait(); });
  await act(async () => { document.querySelectorAll<HTMLButtonElement>('.image-viewer__context-menu [role="menuitem"]')[1]!.click(); await wait(); });
  assert.equal(saved.length, 1, "media fetch errors do not invoke save with empty or fabricated content");
  mediaFetchFails = false;
  await act(async () => { document.querySelector<HTMLButtonElement>(".image-viewer__zoom button:last-child")!.click(); for (let i = 1; i < 25; i++) document.querySelector<HTMLButtonElement>(".image-viewer__zoom button:last-child")!.click(); });
  assert.equal(document.querySelector(".image-viewer__zoom")?.textContent?.match(/\d+%/)?.[0], "300%", "zoom-in clamps at 300%");
  await act(async () => { for (let i = 0; i < 30; i++) document.querySelector<HTMLButtonElement>(".image-viewer__zoom button:first-child")!.click(); });
  assert.equal(document.querySelector(".image-viewer__zoom")?.textContent?.match(/\d+%/)?.[0], "50%", "zoom-out clamps at 50%");
  await act(async () => { viewerImage.dispatchEvent(new dom.window.MouseEvent("dblclick", { bubbles: true })); await wait(); });
  assert.equal(document.querySelector(".image-viewer__zoom")?.textContent?.match(/\d+%/)?.[0], "100%", "double-click resets zoom");
  await act(async () => { document.querySelector<HTMLButtonElement>(".image-viewer__close")!.click(); await wait(); });
  failures = new Set();
  await act(async () => { document.querySelector<HTMLButtonElement>(".tool__viewed-image-failed button")!.click(); await wait(); });
  assert.ok(document.querySelector('img[src="/__reasonix_workspace_media/token/missing.png"]'), "retry recovers a failed preview");
  const batchHead = document.querySelector<HTMLButtonElement>(".readonly-batch > .reasoning__head")!;
  await act(async () => { readHead().click(); await wait(); });
  assert.equal(readHead().getAttribute("aria-expanded"), "true", "ordinary tool details open on demand");
  await act(async () => { batchHead.click(); await wait(); });
  assert.equal(batchHead.getAttribute("aria-expanded"), "false");
  await act(async () => { batchHead.click(); await wait(); });
  assert.equal(batchHead.getAttribute("aria-expanded"), "true");
  assert.equal(readHead().getAttribute("aria-expanded"), "true", "folding and reopening a mixed batch preserves ordinary tool expansion");
  await act(async () => { await wait(); await wait(); await wait(); });
  console.log("tl2320 DOM image gallery: PASS");
} finally {
  await act(async () => root.unmount());
  go.go = previousGo;
  dom.window.close();
}
