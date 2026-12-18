import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { ReadOnlyBatch } from "../components/ReadOnlyBatch";
import { LocaleProvider, preloadLocale } from "../lib/i18n";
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
const go = window as unknown as { go?: unknown };
const previousGo = go.go;
go.go = { main: { App: { ReadFileForTab: async (_tab: string, path: string) => {
  reads.push(path);
  if (failures.has(path)) return { path, body: "", size: 0, truncated: false, binary: false, err: "not found" };
  return { path, body: "", size: 1, truncated: false, binary: true, kind: "image", mime: "image/png", url: `data:image/png;base64,${path}` };
} } } };

const root = createRoot(document.getElementById("root")!);
const items = Array.from({ length: 5 }, (_, i) => imageTool(`image-${i}`, `image-${i}.png`));
items.push(imageTool("missing", "missing.png"));
items.push({ ...imageTool("error-image", "error.png", "error"), error: "read rejected" });
items.push(imageTool("running-image", "running.png", "running"));
items.push({ kind: "tool", id: "other", name: "read_file", readOnly: true, status: "done", args: '{"path":"note.txt"}', output: "ordinary tool output" });
try {
  await preloadLocale("en");
  assert.equal(isReadOnlyTool("view_image"), true, "legacy persisted view_image calls are classified read-only");
  await act(async () => {
    root.render(createElement(LocaleProvider, null, createElement(ReadOnlyBatch, { items, subcalls: new Map(), tabId: "tab-1" })));
    await wait();
  });
  assert.equal(document.querySelectorAll("[data-viewed-image=true] img").length, 4, "first four successful images appear inline");
  assert.ok(document.querySelector(".tool__viewed-image-more")?.textContent?.includes("+2"), "images beyond the first four fold behind +N");
  assert.equal(document.querySelectorAll(".tool__viewed-images-title")[0]?.textContent, "Viewed 6 image(s)", "gallery title reports actual image count, including unreadable paths");
  assert.ok(document.querySelector(".tool__viewed-image-details"), "grouped image calls retain expandable original tool details");
  assert.ok(document.body.textContent?.includes("read rejected"), "failed invocation remains visible as its tool card");
  assert.ok(document.body.textContent?.includes("running.png"), "running invocation remains on the ordinary tool card path");
  assert.ok(document.body.textContent?.includes("ordinary tool output"), "non-image tools remain unchanged");
  assert.equal(document.querySelector('img[src="data:image/png;base64,error.png"]'), null, "error invocations never render image thumbnails");
  assert.equal(document.querySelector('img[src="data:image/png;base64,running.png"]'), null, "running invocations never render image thumbnails");
  assert.equal(reads.length, 6, "running/error invocations are not preview-loaded");
  await act(async () => { document.querySelector<HTMLButtonElement>(".tool__viewed-image-more")!.click(); await wait(); });
  assert.equal(document.querySelectorAll("[data-viewed-image=true] img").length, 5, "expanding +N shows every image");
  assert.ok([...document.querySelectorAll(".tool__viewed-image-failed")].some((el) => el.textContent?.includes("missing.png")), "failed reads keep a filename placeholder");
  await act(async () => { document.querySelector<HTMLButtonElement>(".tool__viewed-image-button")!.click(); await wait(); });
  assert.ok(document.querySelector(".image-viewer-backdrop"), "thumbnail click opens the shared image viewer");
  assert.ok(document.querySelector(".image-viewer__zoom"), "shared viewer exposes zoom controls");
  const viewerImage = document.querySelector<HTMLImageElement>(".image-viewer__image")!;
  await act(async () => { viewerImage.dispatchEvent(new dom.window.MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 40, clientY: 50 })); await wait(); });
  assert.equal(document.querySelectorAll('.image-viewer__context-menu [role="menuitem"]').length, 2, "right-click menu offers copy and save");
  await act(async () => { document.querySelector<HTMLButtonElement>(".image-viewer__zoom button:last-child")!.click(); for (let i = 1; i < 25; i++) document.querySelector<HTMLButtonElement>(".image-viewer__zoom button:last-child")!.click(); });
  assert.equal(document.querySelector(".image-viewer__zoom")?.textContent?.match(/\d+%/)?.[0], "300%", "zoom-in clamps at 300%");
  await act(async () => { for (let i = 0; i < 30; i++) document.querySelector<HTMLButtonElement>(".image-viewer__zoom button:first-child")!.click(); });
  assert.equal(document.querySelector(".image-viewer__zoom")?.textContent?.match(/\d+%/)?.[0], "50%", "zoom-out clamps at 50%");
  await act(async () => { viewerImage.dispatchEvent(new dom.window.MouseEvent("dblclick", { bubbles: true })); await wait(); });
  assert.equal(document.querySelector(".image-viewer__zoom")?.textContent?.match(/\d+%/)?.[0], "100%", "double-click resets zoom");
  await act(async () => { document.querySelector<HTMLButtonElement>(".image-viewer__close")!.click(); await wait(); });
  failures = new Set();
  await act(async () => { document.querySelector<HTMLButtonElement>(".tool__viewed-image-failed button")!.click(); await wait(); });
  assert.ok(document.querySelector('img[src="data:image/png;base64,missing.png"]'), "retry recovers a failed preview");
  await act(async () => { await wait(); await wait(); await wait(); });
  console.log("tl2320 DOM image gallery: PASS");
} finally {
  await act(async () => root.unmount());
  go.go = previousGo;
  dom.window.close();
}
