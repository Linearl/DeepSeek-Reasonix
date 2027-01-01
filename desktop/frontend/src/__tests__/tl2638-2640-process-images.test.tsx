import assert from "node:assert/strict";
import { test } from "node:test";
import { JSDOM } from "jsdom";
import { act, Fragment, useState } from "react";
import { createRoot } from "react-dom/client";
import { useTranscriptRowRenderer } from "../components/useTranscriptRowRenderer";
import { LocaleProvider, preloadLocale } from "../lib/i18n";
import { compactArchivedToolItems } from "../lib/archivedToolItems";
import { hydrateSessionExperience } from "../lib/sessionExperience";
import { buildTranscriptRows, buildTurnModels, EMPTY_FOLDS, type ToolItem } from "../lib/transcriptRows";

const dom = new JSDOM("<!doctype html><div id='root'></div>", { url: "http://localhost/", pretendToBeVisual: true });
Object.assign(globalThis, {
  window: dom.window, document: dom.window.document, Node: dom.window.Node,
  Element: dom.window.Element, HTMLElement: dom.window.HTMLElement,
  CustomEvent: dom.window.CustomEvent, IS_REACT_ACT_ENVIRONMENT: true,
  requestAnimationFrame: dom.window.requestAnimationFrame.bind(dom.window),
  cancelAnimationFrame: dom.window.cancelAnimationFrame.bind(dom.window),
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
Object.defineProperty(dom.window.navigator, "language", { configurable: true, value: "zh-CN" });
const reads: string[][] = [];
const archived = new Map<string, { args: string; output: string }>();
const lookups: string[][] = [];
const missing = new Set<string>();
Object.assign(dom.window, { go: { main: { App: {
  ToolResultForTab: async (tab: string, id: string) => {
    lookups.push([tab, id]);
    return archived.get(id) ?? null;
  },
  ReadFileForTab: async (tab: string, path: string) => {
    reads.push([tab, path]);
    if (missing.has(path)) return { err: "not found" };
    return { kind: "image", url: "/media/" + path };
  },
} } } });
const root = createRoot(document.getElementById("root")!);
const viewed = (path: string, extra: Partial<ToolItem> = {}): ToolItem => ({
  kind: "tool", id: path, name: "view_image", status: "done", readOnly: true,
  args: JSON.stringify({ path }), ...extra,
});
const generated = (path: string, extra: Partial<ToolItem> = {}): ToolItem => ({
  kind: "tool", id: "gen-" + path, name: "generate_image", status: "done", readOnly: false,
  args: "{}", output: "generated-image: " + path, ...extra,
});

function ProcessRows({ tools, grouped }: { tools: ToolItem[]; grouped: boolean }) {
  const [folds, setFolds] = useState(EMPTY_FOLDS);
  const rows = buildTranscriptRows(buildTurnModels([
    { kind: "user", id: "user", text: "inspect" },
    { kind: "assistant", id: "before", text: "", reasoning: "before", streaming: false },
    ...tools,
    { kind: "assistant", id: "answer", text: "see above", reasoning: "after", streaming: false },
  ]), {
    folds, sessionExperience: "concise", toolGroupingEnabled: grouped,
    hasOlderHistory: false, turnForUser: () => undefined,
  });
  const renderRow = useTranscriptRowRenderer({
    tabId: "preview-tab", checkpoints: [], subcallsByParent: new Map(),
    running: false, actionPending: false, rewindDisabled: true, lastTurn: undefined,
    onFoldToggle: (key, open) => setFolds(new Map([[key, { open: !open, userOverridden: true, running: false }]])),
    onReasoningManualOpen: () => {}, reasoningFoldIntent: () => undefined,
    onReasoningFoldIntent: () => {}, onPrompt: () => {},
  });
  return <>{rows.map((row) => (
    row.kind === "process-header" || row.kind === "tool" || row.kind === "tool-batch"
      ? <Fragment key={row.key}>{renderRow(row)}</Fragment> : null
  ))}</>;
}

async function render(tools: ToolItem[], grouped = true) {
  reads.length = 0;
  lookups.length = 0;
  await act(async () => {
    root.render(<LocaleProvider><ProcessRows key={tools[0].id} tools={tools} grouped={grouped} /></LocaleProvider>);
    await import("../components/ViewedImage");
  });
}
async function click(selector = ".turn-collapse > .reasoning__head") {
  const button = document.querySelector<HTMLButtonElement>(selector);
  assert.ok(button, selector);
  await act(async () => button.click());
}
const previews = () => [...document.querySelectorAll<HTMLImageElement>("[data-viewed-image] img")].map((img) => img.alt);

try {
  await Promise.all([preloadLocale("zh"), import("../components/editors/HljsCode")]);
  hydrateSessionExperience("concise");
  await test("tl2638: the same single preview survives closing, reopening and reclosing the process fold", async () => {
    await render([viewed("one.png")], false);
    await click();
    assert.deepEqual(previews(), ["one.png"]);
    assert.ok(document.querySelector(".tool [data-viewed-image]"));
    await click();
    assert.equal(document.querySelector(".tool, .readonly-batch"), null);
    assert.deepEqual(previews(), ["one.png"], "closed process retains the preview without mounting its rows");
    assert.ok(document.querySelector(".turn-collapse [data-viewed-image]"));
    assert.deepEqual(reads[reads.length - 1], ["preview-tab", "one.png"]);
    await click();
    assert.deepEqual(previews(), ["one.png"]);
    assert.equal(document.querySelector(".turn-collapse [data-viewed-image]"), null);
    await click();
    assert.deepEqual(previews(), ["one.png"]);
  });

  await test("tl2638: legacy proxy aliases use host resolution for the expanded tool subject", async () => {
    for (const alias of ["ability_id", "capabilityId"]) {
      await render([viewed(alias, {
        name: "use_capability", resolvedName: "view_image",
        args: JSON.stringify({ action: "call", [alias]: "tool:view_image", arguments: { path: "legacy.png" } }),
      })], false);
      assert.deepEqual(previews(), ["legacy.png"]);
      await click();
      assert.equal(document.querySelector(".tool__subject")?.textContent, "view_image");
      assert.deepEqual(previews(), ["legacy.png"]);
    }
  });

  await test("tl2638: completed direct and host-resolved calls share the closed fold, live status survives", async () => {
    await render([
      ...["a", "b", "c", "d"].map((path) => viewed(path + ".png")),
      viewed("proxy", { name: "use_capability", resolvedName: "view_image",
        args: '{"action":"call","arguments":{"path":"e.png"}}' }),
      viewed("busy.png", { status: "running" }),
    ]);
    assert.ok(document.querySelector("[data-live-status]"));
    assert.equal(document.querySelectorAll("[data-viewed-image]").length, 1);
    assert.deepEqual(previews(), ["a.png", "b.png", "c.png", "d.png"]);
    assert.equal(document.querySelector(".tool__viewed-image-more")?.textContent, "+1");
    await click(".tool__viewed-image-more");
    assert.deepEqual(previews(), ["a.png", "b.png", "c.png", "d.png", "e.png"]);
    assert.equal(document.querySelector(".readonly-batch, .tool"), null);
  });

  await test("tl2320+2638: mixed proxy tools expose only confirmed view_image results in both fold states", async () => {
    const tool = (resolvedName: string, path: string) => viewed(resolvedName, {
      name: "use_capability", resolvedName,
      args: JSON.stringify({ action: "call", capability_id: "tool:" + resolvedName, arguments: { path } }),
    });
    missing.add("expired.png");
    await render([
      tool("screenshot", "capture.png"), tool("run_skill", "skill.png"),
      tool("view_image", "inspected.png"), viewed("expired.png"),
    ], false);
    assert.deepEqual(previews(), ["inspected.png"]);
    assert.ok(document.querySelector(".tool__viewed-image-failed")?.textContent?.includes("expired.png"));
    await click();
    assert.deepEqual(previews(), ["inspected.png"]);
    assert.ok(document.querySelector(".tool [data-viewed-image] img[alt='inspected.png']"));
    assert.ok(document.querySelector(".tool .tool__viewed-image-failed")?.textContent?.includes("expired.png"));
    await act(async () => {
      document.querySelector<HTMLButtonElement>(".tool__viewed-image-button")!.click();
      await import("../components/ImageViewer");
    });
    assert.equal(document.querySelector(".image-viewer__image")?.getAttribute("src"), "/media/inspected.png");
    await click(".image-viewer__close");
    assert.ok(reads.every(([id, file]) => id === "preview-tab" && ["inspected.png", "expired.png"].includes(file)));
    await click();
    assert.deepEqual(previews(), ["inspected.png"]);
    missing.delete("expired.png");
    await click(".tool__viewed-image-failed button");
    assert.deepEqual(previews(), ["inspected.png", "expired.png"]);
  });

  await test("tl2638: ordinary, malformed, failed, running and unresolved tools mount no gallery", async () => {
    await render([
      viewed("shell", { name: "bash", readOnly: false }), viewed("empty", { args: "{}" }),
      viewed("broken", { args: "{" }), viewed("failed.png", { status: "error" }),
      viewed("spoof", { name: "use_capability", args: '{"action":"call","capability_id":"tool:view_image","path":"x.png"}' }),
      viewed("running.png", { status: "running" }),
    ]);
    assert.ok(document.querySelector("[data-live-status]"));
    assert.equal(document.querySelector(".turn-collapse__body, .tool__viewed-images, [data-viewed-image]"), null);
    assert.deepEqual(reads, []);
  });

  await test("tl2640: generated results have one large surface outside tool details, separate from views", async () => {
    const output = "generated-image: saved.png\ngenerated-image: saved.png\ngenerated-image: <save failed: full>";
    await render([generated("saved.png", { output }), viewed("saved.png")]);
    const check = () => {
      assert.equal(document.querySelectorAll(".tool__generated-images img").length, 1);
      assert.equal(document.querySelectorAll(".tool__body [data-viewed-image]").length, 0);
      assert.deepEqual(previews(), ["saved.png", "saved.png"]);
      assert.deepEqual([...document.querySelectorAll(".tool__viewed-images-title")].map((el) => el.textContent),
        ["已生成 1 张图像", "已查看 1 张图像"]);
      assert.equal(document.querySelector(".tool__generated-images img")?.getAttribute("loading"), "lazy");
    };
    check();
    await click();
    assert.ok(document.querySelector(".tool > .tool__generated-images"));
    check();
    await click(".tool[data-entrance='gen-saved.png'] > .tool__head");
    check();
    await click();
    check();
  });

  await test("tl2640: paths, legacy path and resolved proxy aggregate in order and retry a missing file", async () => {
    const multi = viewed("multi", { args: '{"paths":["one.png","two.png"]}' });
    const proxy = viewed("proxy-many", { name: "use_capability", resolvedName: "view_image",
      args: '{"action":"call","arguments":{"paths":["four.png","lost.png","six.png"]}}' });
    missing.add("lost.png");
    await render([multi, viewed("three.png"), proxy]);
    for (const container of [".turn-collapse", ".readonly-batch"]) {
      if (container === ".readonly-batch") await click();
      assert.equal(document.querySelectorAll("[data-viewed-image]").length, 1);
      assert.equal(document.querySelector(container + " .tool__viewed-images-title")?.textContent, "已查看 6 张图像");
      assert.deepEqual(previews(), ["one.png", "two.png", "three.png", "four.png"]);
      assert.equal(document.querySelector(".tool__viewed-image-more")?.textContent, "+2");
      await click(".tool__viewed-image-more");
      assert.ok(document.querySelector(".tool__viewed-image-failed")?.textContent?.includes("lost.png"));
    }
    missing.clear();
    await click(".tool__viewed-image-failed button");
    assert.deepEqual(previews(), ["one.png", "two.png", "three.png", "four.png", "lost.png", "six.png"]);
    await click(".readonly-batch > .reasoning__head");
    assert.deepEqual([...document.querySelectorAll(".tool__viewed-images-title")].map((el) => el.textContent),
      ["已查看 2 张图像", "已查看 1 张图像", "已查看 3 张图像"]);
    assert.equal(document.querySelectorAll(".readonly-batch__body img").length, 6);
  });

  await test("tl2640: only successful image calls and host-confirmed proxies produce results", async () => {
    const proxy = generated("good.png", { name: "use_capability", resolvedName: "generate_image",
      args: '{"action":"call","arguments":{}}', readOnly: true });
    await render([
      proxy, generated("spoof.png", { name: "use_capability", capabilityId: "tool:generate_image" }),
      generated("foreign.png", { name: "bash", resolvedName: "generate_image" }),
      generated("failed.png", { status: "error" }), generated("busy.png", { status: "running" }),
      generated("empty", { output: "generated-image: <save failed: full>" }),
      ...["{}", '{"paths":[]}', '{"paths":null}', '{"paths":"x.png"}', '{"paths":[null,3," "]}']
        .map((args) => viewed(args, { args })),
    ]);
    assert.deepEqual(reads, [["preview-tab", "good.png"]]);
    await click();
    assert.ok(document.querySelector(".readonly-batch [data-viewed-image-batch] .tool__generated-images img"));
    assert.deepEqual(previews(), ["good.png"]);
    await click(".readonly-batch > .reasoning__head");
    assert.deepEqual(previews(), ["good.png"]);
    assert.ok(document.querySelector(".readonly-batch__body .tool__generated-images img"));
  });

  await test("tl2640: local compaction and history restore just the missing image receipts", async () => {
    const long = "dir/".repeat(55) + "a.png";
    const tools = [
      generated("out.png"), viewed("long", { args: JSON.stringify({ paths: [long, "b.png"] }) }),
      viewed("short.png"), viewed("history", { name: "use_capability", resolvedName: "view_image",
        args: '{"action":"call","arguments":{"paths":["c.png","d.png"]}}' }),
      viewed("ordinary", { name: "read_file" }), viewed("failed", { status: "error" }),
    ];
    for (const tool of tools) archived.set(tool.id, { args: tool.args, output: tool.output ?? "" });
    const compacted = compactArchivedToolItems(tools).filter((item): item is ToolItem => item.kind === "tool");
    compacted[3] = { ...tools[3], args: "", dataArchived: true };
    assert.equal(compacted[0].output, undefined);
    assert.ok(compacted[1].args.endsWith("…"));
    await render(compacted);
    assert.deepEqual(lookups.map(([, id]) => id).sort(), ["history"]);
    assert.ok(lookups.every(([tab]) => tab === "preview-tab"));
    assert.equal(document.querySelectorAll(".tool, .readonly-batch").length, 0);
    assert.deepEqual(previews(), ["out.png", "a.png", "b.png", "short.png", "c.png"]);
    await click();
    assert.deepEqual(previews(), ["out.png", "a.png", "b.png", "short.png", "c.png"]);
    await click(".readonly-batch > .reasoning__head");
    assert.deepEqual(previews(), ["out.png", "a.png", "b.png", "short.png", "c.png", "d.png"]);
    assert.equal(lookups.some(([, id]) => id === "ordinary" || id === "failed"), false);
  });

  await test("tl2640: restored generation and healed contact sheet use host paths, preserving duplicate cells", async () => {
    archived.set("cold", { args: "{}", output: "generated-image: cold.png" });
    const output = "[contact sheet: image/png, 8x6, 2 columns x 1 rows]\n1. (row 1, column 1) same.png\n2. (row 1, column 2) same.png\nNote: repaired envelope";
    await render([
      generated("cold.png", { id: "cold", args: "", output: undefined, dataArchived: true }),
      viewed("sheet", { name: "use_capability", resolvedName: "view_image", args: '{"action":"call","arguments":{}}', output }),
      viewed("inspect", { name: "use_capability", args: '{"action":"inspect"}', output }),
    ], false);
    assert.deepEqual(lookups, [["preview-tab", "cold"]]);
    assert.deepEqual(previews(), ["cold.png", "same.png", "same.png"]);
    await click();
    assert.deepEqual(previews(), ["cold.png", "same.png", "same.png"]);
    assert.equal(document.querySelectorAll(".tool__generated-images").length, 1);
  });
} finally {
  await act(async () => root.unmount());
  dom.window.close();
}
