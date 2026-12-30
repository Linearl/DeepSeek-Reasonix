import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { useTranscriptRowRenderer } from "../components/useTranscriptRowRenderer";
import { ToolCard } from "../components/ToolCard";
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
}

// ---------------------------------------------------------------------------
// tl2320 r3（20261230 装机返修）：现场形态=模型经能力代理看图。Go 侧发出点：
// internal/agent/agent.go:3664-3687 emitResolvedToolDispatch 与
// internal/agent/execute_batch_audit.go:16-36 emitBatchToolResult——Name 保持
// 提供方可见的 use_capability，Args 是信封 {action, capability_id, arguments:{path}}，
// 真实目标只写在宿主解析出的 resolvedName/capabilityId 里。list/search/inspect 走
// resolveDiscovery（usecapability_inspect.go:16-55）不设 TargetName；不可用走
// resolveUnavailable（usecapability.go:622-628）设 TargetName 但 resolved_skip.go:31-33
// 带 errMsg→前端 status=error。
const proxyCall = (id: string, envelope: Record<string, unknown>, extra: Partial<Tool> = {}): Tool => ({
  kind: "tool", id, name: "use_capability", readOnly: true, status: "done", args: JSON.stringify(envelope), output: "", ...extra,
});
const VIEWED = { resolvedName: "view_image", capabilityId: "tool:view_image" } as const;
const VIEWED_OUTPUT = (path: string) => `[image: image/png, 2x2] ${path}`;
const proxyItems: Item[] = [
  proxyCall("proxy-1", { action: "call", capability_id: "tool:view_image", arguments: { path: "proxy-1.png" } }, VIEWED),
  imageTool("direct-1", "direct-1.png"),
  { kind: "tool", id: "proxy-read", name: "read_file", readOnly: true, status: "done", args: '{"path":"note.txt"}', output: "ordinary tool output" },
  proxyCall("proxy-2", { action: "call", capability_id: "tool:view_image", arguments: { path: "proxy-2.png" } }, VIEWED),
  // Go 侧已真实分发成功的宿主自愈形态：参数铺在信封顶层（task 457 spread）；
  // capability_id 嵌在 arguments 里被提升（task 728）；action 大小写/空白被规整（parseUseCapabilityArgs:559）。
  proxyCall("proxy-spread", { action: "call", capability_id: "tool:view_image", path: "spread.png" }, VIEWED),
  proxyCall("proxy-nested", { action: "call", arguments: { capability_id: "tool:view_image", path: "nested.png" } }, VIEWED),
  proxyCall("proxy-casing", { action: " Call ", capability_id: "tool:view_image", arguments: { path: "casing.png" } }, VIEWED),
  proxyCall("proxy-missing", { action: "call", capability_id: "tool:view_image", arguments: { path: "proxy-missing.png" } }, VIEWED),
  // 信封被宿主改写、arguments 里取不到 path 的两种自愈：双层信封解包（task 212，
  // usecapability.go:352-359）与键名内控制字符清洗（tl1310，parseUseCapabilityArgs:627-630）。
  // 宿主结果行 viewimage.go:100 仍记录真正读过的文件，缩略图以它为准。
  proxyCall("proxy-double", { action: "call", capability_id: "tool:view_image", arguments: { action: "call", arguments: { path: "double.png" } } }, { ...VIEWED, output: `${VIEWED_OUTPUT("double.png")}\nNote: unwrapped a double-enveloped arguments value one level before dispatch.` }),
  proxyCall("proxy-crkey", { action: "call", capability_id: "tool:view_image", arguments: { "pa\rth": "crkey.png" } }, { ...VIEWED, output: VIEWED_OUTPUT("crkey.png") }),
  // 以下全部不得出缩略图：能力检查 / 其他工具 / 失败 / 缺路径 / 未经宿主解析 / 非代理工具。
  proxyCall("proxy-inspect", { action: "inspect", capability_id: "tool:view_image" }, { capabilityId: "tool:view_image", output: "{\"name\":\"view_image\",\"schema\":{}}" }),
  proxyCall("proxy-other", { action: "call", capability_id: "tool:read_file", arguments: { path: "other.png" } }, { resolvedName: "read_file", capabilityId: "tool:read_file", output: "file text" }),
  proxyCall("proxy-error", { action: "call", capability_id: "tool:view_image", arguments: { path: "proxy-error.png" } }, { ...VIEWED, status: "error", error: "capability unavailable: tool \"view_image\" is not registered in this session" }),
  proxyCall("proxy-nopath", { action: "call", capability_id: "tool:view_image", arguments: {} }, VIEWED),
  // 模型自称看图、结果行也像看图，但宿主没有解析记录（无 resolvedName）——不得显示。
  proxyCall("proxy-spoof", { action: "call", capability_id: "tool:view_image", arguments: { path: "spoof.png" } }, { capabilityId: "tool:view_image", output: VIEWED_OUTPUT("spoof.png") }),
  { kind: "tool", id: "proxy-foreign", name: "web_fetch", readOnly: true, status: "done", args: '{"url":"https://example.invalid/x.png"}', output: "<html></html>", resolvedName: "view_image" },
];
const FORBIDDEN_THUMBS = ["other.png", "proxy-error.png", "spoof.png"];
const proxyModels = buildTurnModels([
  { kind: "user", id: "u-proxy", text: "look via proxy" },
  ...proxyItems,
  { kind: "assistant", id: "a-proxy", text: "done", reasoning: "", streaming: false },
]);
const proxyRows = buildTranscriptRows(proxyModels, {
  folds: EMPTY_FOLDS,
  foldPreference: "expanded",
  hasOlderHistory: false,
  turnForUser: () => undefined,
});
const proxyBatchRow = proxyRows.find((row) => row.kind === "tool-batch");
assert.ok(proxyBatchRow && proxyBatchRow.kind === "tool-batch", "proxied view_image calls land in the production read-only batch");

function ProxyTranscriptBatch() {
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
  return <>{renderRow(proxyBatchRow!)}</>;
}

const proxyRoot = createRoot(document.getElementById("root")!);
let soloRoot: ReturnType<typeof createRoot> | undefined;
try {
  failures = new Set(["proxy-missing.png"]);
  reads.length = 0;
  go.go = { main: { App: { ReadFileForTab: async (_tab: string, path: string) => {
    reads.push(path);
    if (failures.has(path)) return { path, body: "", size: 0, truncated: false, binary: false, err: "not found" };
    return { path, body: "", size: 1, truncated: false, binary: true, kind: "image", mime: "image/png", url: `/__reasonix_workspace_media/token/${path}` };
  } } } };
  await act(async () => {
    proxyRoot.render(createElement(LocaleProvider, null, createElement(ProxyTranscriptBatch)));
    await import("../components/ViewedImage");
    await wait();
  });
  // 折叠态：集中一处「已查看 N 张图像」+ 缩略图，数量=成功的真实看图调用数（代理 8 + 直接 1），不重复。
  assert.equal(document.querySelectorAll('[data-viewed-image-batch="collapsed"]').length, 1, "collapsed batch exposes exactly one aggregate gallery for proxied calls");
  assert.equal(document.querySelectorAll(".tool__viewed-images-title")[0]?.textContent, "Viewed 9 image(s)", "gallery title counts successful real view calls (proxy + direct), excluding inspect/other/error/no-path/spoof");
  assert.equal(document.querySelectorAll("[data-viewed-image=true] img").length, 4, "first four thumbnails render inline (proxy and direct interleaved)");
  assert.deepEqual(
    [...document.querySelectorAll("[data-viewed-image=true] img")].map((img) => img.getAttribute("alt")),
    ["proxy-1.png", "direct-1.png", "proxy-2.png", "spread.png"],
    "thumbnail order follows call order across proxy and direct calls",
  );
  assert.ok(document.querySelector(".tool__viewed-image-more")?.textContent?.includes("+5"), "images beyond the first four fold behind +N");
  assert.equal(document.querySelectorAll(".readonly-batch__body .tool__viewed-images").length, 0, "collapsed batch does not duplicate per-row galleries for proxied calls");
  for (const alt of FORBIDDEN_THUMBS) {
    assert.equal(document.querySelector(`.tool__viewed-image img[alt="${alt}"]`), null, `${alt}: non-view calls never render thumbnails`);
    assert.equal(reads.includes(alt), false, `${alt}: non-view calls are never preview-loaded`);
  }
  assert.equal(reads.length, 9, "only the nine successful real view calls are preview-loaded");
  assert.equal(reads.includes("double.png") && reads.includes("crkey.png"), true, "host-healed envelopes resolve the viewed file from the host result line");
  // 工具详情仍可读：代理调用的原始工具卡保留在「查看工具详情」里。
  const proxyDetails = document.querySelector(".tool__viewed-image-details");
  assert.ok(proxyDetails, "collapsed batch keeps the proxied tool details reachable");
  assert.ok(proxyDetails?.textContent?.includes("use_capability"), "proxied tool details keep the provider-visible tool name");
  assert.ok(proxyDetails?.textContent?.includes("tool:view_image"), "proxied tool details keep the capability id subject");
  assert.ok(document.body.textContent?.includes("is not registered in this session"), "failed proxied call stays visible as its tool card");
  // 点「+N」展开：逐项可见，含失效文件的占位框。
  await act(async () => { document.querySelector<HTMLButtonElement>(".tool__viewed-image-more")!.click(); await wait(); });
  assert.equal(document.querySelectorAll("[data-viewed-image=true] img").length, 8, "expanding +N shows every readable image");
  assert.ok([...document.querySelectorAll(".tool__viewed-image-failed")].some((el) => el.textContent?.includes("proxy-missing.png")), "proxied call whose file is gone keeps a filename placeholder");
  // 展开批次：每个成功看图调用各出自己的缩略图（8 代理 + 1 直接）。
  await act(async () => { document.querySelector<HTMLButtonElement>(".readonly-batch > .reasoning__head")!.click(); await wait(); });
  assert.equal(document.querySelector('[data-viewed-image-batch="collapsed"]'), null, "expanded batch removes its aggregate gallery");
  assert.equal(document.querySelectorAll(".readonly-batch__body .tool__viewed-images").length, 9, "expanded batch shows exactly one gallery per successful view row");
  assert.equal([...document.querySelectorAll(".readonly-batch__body .tool__viewed-images-title")].filter((el) => el.textContent === "Viewed 1 image(s)").length, 9, "each expanded view row reports one image");
  for (const id of ["proxy-inspect", "proxy-other", "proxy-nopath", "proxy-spoof", "proxy-foreign"]) {
    assert.equal(document.querySelector(`.readonly-batch__body .tool[data-entrance="${id}"] .tool__viewed-images`), null, `${id}: non-view rows render no gallery when expanded`);
  }
  // 点击可读的代理缩略图能开大图。
  await act(async () => { document.querySelector<HTMLButtonElement>('.readonly-batch__body .tool[data-entrance="proxy-2"] .tool__viewed-image-button')!.click(); await import("../components/ImageViewer"); await wait(); });
  assert.ok(document.querySelector(".image-viewer-backdrop"), "clicking a proxied thumbnail opens the shared image viewer");
  assert.ok(document.querySelector(".image-viewer__image"), "shared viewer shows the proxied image");
  await act(async () => { document.querySelector<HTMLButtonElement>(".image-viewer__close")!.click(); await wait(); });
  // 成功调用后文件失效：保留文件名、占位框，重试可恢复。
  failures = new Set();
  await act(async () => { [...document.querySelectorAll<HTMLButtonElement>(".tool__viewed-image-failed button")].find((el) => el.parentElement?.textContent?.includes("proxy-missing.png"))!.click(); await wait(); });
  assert.ok(document.querySelector('img[src="/__reasonix_workspace_media/token/proxy-missing.png"]'), "retry recovers a failed proxied preview");
  await act(async () => { document.querySelector<HTMLButtonElement>(".readonly-batch > .reasoning__head")!.click(); await wait(); });
  assert.equal(document.querySelectorAll("[data-viewed-image=true] img").length, 4, "refolded batch aggregates the readable images behind the shared four-up fold");
  assert.ok(document.querySelector(".tool__viewed-image-more")?.textContent?.includes("+5"), "refolded batch folds the remaining five behind +N");
  assert.deepEqual([...document.querySelectorAll(".tool__viewed-images-title")].map((el) => el.textContent), ["Viewed 9 image(s)"], "refolded batch has exactly one gallery title with the full count");
  await act(async () => { document.querySelector<HTMLButtonElement>(".tool__viewed-image-more")!.click(); await wait(); });
  assert.equal(document.querySelectorAll("[data-viewed-image=true] img").length, 9, "expanding +N after the retry shows all nine readable images");
  assert.equal(document.querySelectorAll(".tool__viewed-image-failed").length, 0, "no placeholder remains after the retried file became readable");
  assert.equal(document.querySelectorAll(".tool__viewed-image-more").length, 0, "no +N control remains once expanded");
  // 单卡路径（未进批次/分组关闭时）：一张图单独成卡。
  await act(async () => proxyRoot.unmount());
  const solo = createRoot(document.getElementById("root")!);
  soloRoot = solo;
  await act(async () => {
    solo.render(createElement(LocaleProvider, null, createElement(ToolCard, { item: proxyCall("solo", { action: "call", capability_id: "tool:view_image", arguments: { path: "solo.png" } }, VIEWED), tabId: "tab-1" })));
    await wait();
  });
  assert.equal(document.querySelector(".tool__viewed-images-title")?.textContent, "Viewed 1 image(s)", "a lone proxied call renders a single-image gallery on its own card");
  assert.equal(document.querySelector('.tool__viewed-image img[alt="solo.png"]') !== null, true, "a lone proxied call renders its thumbnail");
  assert.equal(document.querySelectorAll("[data-viewed-image=true] img").length, 1, "a lone proxied call renders exactly one thumbnail");
  for (const [id, item] of [
    ["inspect", proxyCall("solo-inspect", { action: "inspect", capability_id: "tool:view_image" }, { capabilityId: "tool:view_image" })],
    ["spoof", proxyCall("solo-spoof", { action: "call", capability_id: "tool:view_image", arguments: { path: "spoof.png" } }, { capabilityId: "tool:view_image", output: VIEWED_OUTPUT("spoof.png") })],
    ["no-path", proxyCall("solo-nopath", { action: "call", capability_id: "tool:view_image", arguments: {} }, VIEWED)],
    ["no-path-plain-output", proxyCall("solo-plain", { action: "call", capability_id: "tool:view_image", arguments: {} }, { ...VIEWED, output: "image viewed" })],
    ["error", proxyCall("solo-error", { action: "call", capability_id: "tool:view_image", arguments: { path: "err.png" } }, { ...VIEWED, status: "error", error: "read rejected" })],
    ["running", proxyCall("solo-running", { action: "call", capability_id: "tool:view_image", arguments: { path: "running.png" } }, { ...VIEWED, status: "running" })],
    ["other-target", proxyCall("solo-other", { action: "call", capability_id: "tool:read_file", arguments: { path: "x.png" } }, { resolvedName: "read_file", capabilityId: "tool:read_file" })],
  ] as Array<[string, Tool]>) {
    await act(async () => {
      solo.render(createElement(LocaleProvider, null, createElement(ToolCard, { item, tabId: "tab-1" })));
      await wait();
    });
    assert.equal(document.querySelector(".tool__viewed-images"), null, `${id}: a lone non-view card renders no gallery`);
  }
  await act(async () => {
    solo.render(createElement(LocaleProvider, null, createElement(ToolCard, { item: imageTool("solo-direct", "solo-direct.png"), tabId: "tab-1" })));
    await wait();
  });
  assert.equal(document.querySelector('.tool__viewed-image img[alt="solo-direct.png"]') !== null, true, "direct view_image calls keep their thumbnail on a lone card");
  console.log("tl2320 proxied view_image gallery: PASS");
} finally {
  if (soloRoot) await act(async () => soloRoot!.unmount());
  go.go = previousGo;
  dom.window.close();
}
