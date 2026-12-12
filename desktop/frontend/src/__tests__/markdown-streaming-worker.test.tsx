// Run: tsx src/__tests__/markdown-streaming-worker.test.tsx
//
// Streaming integration (tl2158): the committed prefix of a live answer is
// parsed by the shared markdown worker (same pipeline and client as the
// history path) and rendered through hastBlockToJsx — the main thread never
// runs micromark/normalizeMath during streaming. A fast-arriving commit only
// ever replaces the queued snapshot (cancelIfQueued), never an in-flight
// worker parse. When the stream COMPLETES, the final full parse routes
// through the markdown worker client into MarkdownHistory, and the
// worker-parsed blocks swap in.
//
// Loads the component through a middleware-mode vite server (like the
// transcript harness) so the lazy MarkdownRenderer/MarkdownHistory chunks —
// including the katex stylesheet — resolve under tsx.

import { readFileSync } from "node:fs";
import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { createServer } from "vite";
import type { MarkdownParseResult } from "../lib/markdownPipeline";
import type { MarkdownWorkerClient as MarkdownWorkerClientType } from "../lib/markdownWorkerClient";

let passed = 0;
let failed = 0;

function ok(value: unknown, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) ok(true, label);
  else ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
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
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);

const flush = () => act(async () => {
  await new Promise((resolve) => setTimeout(resolve, 20));
});

// Lazy module resolution is I/O, not a twenty-millisecond rendering contract.
// Drain React/event-loop work until the observable worker handshake completes;
// the deadline is only a failure bound, never the success condition.
async function until(condition: () => boolean) {
  const deadline = Date.now() + 5_000;
  while (!condition()) {
    if (Date.now() >= deadline) throw new Error("Markdown worker handshake did not settle");
    await act(async () => { await new Promise<void>((resolve) => setImmediate(resolve)); });
  }
}

const server = await createServer({
  appType: "custom",
  logLevel: "silent",
  server: { middlewareMode: true },
});
const { Markdown } = await server.ssrLoadModule("/src/components/Markdown.tsx");
const { default: MarkdownRenderer } = await server.ssrLoadModule("/src/components/MarkdownRenderer.tsx");
// Preload the lazy chunks so runtime React.lazy imports resolve from the
// module-runner cache instead of racing renders against fetchModule.
await server.ssrLoadModule("/src/components/MarkdownHistory.tsx");
const workerModule = await server.ssrLoadModule("/src/lib/markdownWorkerClient.ts");
const pipeline = await server.ssrLoadModule("/src/lib/markdownPipeline.ts");

const rootEl = document.getElementById("root");
if (!rootEl) throw new Error("missing root");

type FakeRequest = { id: number; text: string };

/** A fake worker that answers with the REAL pipeline parse (off-cycle), the
 *  way the real worker thread would — or stays silent for manual tests. */
function pipelineWorker(autoRespond: boolean) {
  const worker = {
    onmessage: null as ((event: { data: unknown }) => void) | null,
    onerror: null as ((event: unknown) => void) | null,
    sent: [] as FakeRequest[],
    respondError: null as string | null,
    postMessage(request: FakeRequest) {
      worker.sent.push(request);
      if (!autoRespond) return;
      if (worker.respondError !== null) {
        const id = request.id;
        const error = worker.respondError;
        queueMicrotask(() => worker.onmessage?.({ data: { id, error } }));
        return;
      }
      const id = request.id;
      const result = pipeline.parseMarkdown(request.text) as MarkdownParseResult;
      queueMicrotask(() => worker.onmessage?.({ data: { id, result } }));
    },
    terminate() {},
  };
  return worker;
}

console.log("\nstreaming committed prefix parses on the worker (tl2158)");

{
  const fakeWorker = pipelineWorker(true);
  (globalThis as { Worker?: unknown }).Worker = class {};
  const client: MarkdownWorkerClientType = new workerModule.MarkdownWorkerClient({
    createWorker: () => Promise.resolve(fakeWorker),
  });
  workerModule.setMarkdownWorkerClientForTest(client);

  const streamed = "# Live title\n\nFirst paragraph with **bold**.\n\n";
  const root = createRoot(rootEl);

  await act(async () => {
    root.render(<Markdown text={streamed} streaming />);
  });
  await until(() => fakeWorker.sent.length > 0);
  ok(true, "streaming routes the committed prefix through the parse worker");
  await until(() => Boolean(rootEl.querySelector("h1")));
  eq(rootEl.querySelector("h1")?.textContent, "Live title", "the worker-parsed heading renders live");
  ok(Boolean(rootEl.querySelector("strong")), "worker-parsed emphasis renders live");

  // Append a paragraph mid-stream; a later commit parses the grown prefix and
  // the formatted DOM advances. Wait out the streaming commit interval.
  const grown = `${streamed}Second paragraph with *emphasis*.\n\n`;
  await act(async () => {
    root.render(<Markdown text={grown} streaming />);
    await new Promise((resolve) => setTimeout(resolve, 150));
  });
  await until(() => rootEl.querySelector(".md--stream-tail") === null);
  await until(() => Boolean(rootEl.querySelector("em")));
  ok(fakeWorker.sent.some((request) => request.text === grown), "a later commit parses the grown prefix");

  // Byte-for-byte: the streaming face and the history face render the same
  // pipeline blocks through the same hastBlockToJsx path.
  const streamingHTML = rootEl.querySelector(".md")?.innerHTML ?? "";
  ok(streamingHTML.includes("<em>") && streamingHTML.includes("<h1>"), "the streaming face renders formatted blocks");
  await act(async () => root.unmount());
  workerModule.disposeMarkdownWorkerClient();

  const historyWorker = pipelineWorker(true);
  const historyClient: MarkdownWorkerClientType = new workerModule.MarkdownWorkerClient({
    createWorker: () => Promise.resolve(historyWorker),
  });
  workerModule.setMarkdownWorkerClientForTest(historyClient);
  const historyRoot = createRoot(rootEl);
  await act(async () => {
    historyRoot.render(<div className="transcript"><Markdown text={grown} streaming={false} wasStreamed cacheKey="tl2158:consistency" /></div>);
  });
  await until(() => Boolean(rootEl.querySelector("[data-markdown-blocks]")));
  const historyHTML = rootEl.querySelector("[data-markdown-blocks]")?.innerHTML ?? "";
  eq(historyHTML, streamingHTML, "the streaming worker render matches the history worker render byte for byte");
  ok(historyWorker.sent.some((request) => request.text === grown), "the final history parse receives the complete text");

  await act(async () => historyRoot.unmount());
  workerModule.disposeMarkdownWorkerClient();
  delete (globalThis as { Worker?: unknown }).Worker;
}

console.log("\nlatest-wins: queued snapshots merge, in-flight parses never restart the worker");

{
  const fakeWorker = pipelineWorker(false);
  (globalThis as { Worker?: unknown }).Worker = class {};
  const client: MarkdownWorkerClientType = new workerModule.MarkdownWorkerClient({
    createWorker: () => Promise.resolve(fakeWorker),
  });
  workerModule.setMarkdownWorkerClientForTest(client);

  const root = createRoot(rootEl);
  await act(async () => {
    root.render(<MarkdownRenderer text={"commit one"} />);
  });
  await flush();
  eq(fakeWorker.sent.length, 1, "the first commit parses on the worker");
  eq(fakeWorker.sent[0].text, "commit one", "the first snapshot is the committed text");

  await act(async () => {
    root.render(<MarkdownRenderer text={"commit one\n\ncommit two"} />);
  });
  await flush();
  eq(fakeWorker.sent.length, 1, "a fast second commit queues without posting");
  await act(async () => {
    root.render(<MarkdownRenderer text={"commit one\n\ncommit two\n\ncommit three"} />);
  });
  await flush();
  eq(fakeWorker.sent.length, 1, "superseded queued snapshots never reach the worker");
  eq(fakeWorker.sent[0].text, "commit one", "the in-flight parse was never terminated or reposted");

  // The in-flight parse finishes; only the LATEST snapshot is parsed next.
  fakeWorker.onmessage?.({
    data: {
      id: fakeWorker.sent[0].id,
      result: pipeline.parseMarkdown("commit one") as MarkdownParseResult,
    },
  });
  await flush();
  eq(fakeWorker.sent.length, 2, "the worker drains exactly one queued snapshot after the in-flight parse");
  eq(fakeWorker.sent[1].text, "commit one\n\ncommit two\n\ncommit three", "the latest-wins queue parses the newest committed text");

  await act(async () => root.unmount());
  workerModule.disposeMarkdownWorkerClient();
  delete (globalThis as { Worker?: unknown }).Worker;
}

console.log("\nworker failure keeps the plain-text fallback and retries on the next commit");

{
  const fakeWorker = pipelineWorker(true);
  fakeWorker.respondError = "parse exploded";
  (globalThis as { Worker?: unknown }).Worker = class {};
  const client: MarkdownWorkerClientType = new workerModule.MarkdownWorkerClient({
    createWorker: () => Promise.resolve(fakeWorker),
  });
  workerModule.setMarkdownWorkerClientForTest(client);

  const root = createRoot(rootEl);
  await act(async () => {
    root.render(<MarkdownRenderer text={"**broken** parse"} />);
  });
  await flush();
  eq(rootEl.textContent, "**broken** parse", "a failed worker parse keeps the raw text visible without crashing");
  eq(rootEl.querySelector("strong"), null, "the failed parse does not render formatted output");

  // A later commit retries; when the worker recovers, blocks swap in.
  fakeWorker.respondError = null;
  await act(async () => {
    root.render(<MarkdownRenderer text={"**recovered** parse\n\n"} />);
    await new Promise((resolve) => setTimeout(resolve, 30));
  });
  await until(() => Boolean(rootEl.querySelector("strong")));
  eq(rootEl.querySelector("strong")?.textContent, "recovered", "a later commit retries the worker parse");

  await act(async () => root.unmount());
  workerModule.disposeMarkdownWorkerClient();
  delete (globalThis as { Worker?: unknown }).Worker;
}

console.log("\ntl2158 guard: the streaming renderer must not parse on the main thread");

{
  // Breaking either guard resurrects the performance.longtask 1127ms face
  // (issue #119): react-markdown would run micromark synchronously for every
  // streaming commit, and normalizeMath would scan the full text per frame.
  const rendererSource = readFileSync(new URL("../components/MarkdownRenderer.tsx", import.meta.url), "utf8");
  ok(!rendererSource.includes("from \"react-markdown\""), "the streaming renderer no longer imports react-markdown");
  ok(!rendererSource.includes("normalizeMath("), "no main-thread normalizeMath full-text scan in the streaming renderer");
}

console.log("\ntl2185 guard: main-thread cache writes must not walk the AST");

{
  // The worker parses AND weights the document (parseMarkdown → result.bytes);
  // main-thread callers only copy that number into the transcript cache.
  // Re-importing estimateHastBytes to recompute the weight would walk the full
  // HAST tree on the main thread again — the fork issue #120 335ms longtask
  // face — so both production writers of ParsedMarkdownValue are pinned here.
  const historySource = readFileSync(new URL("../components/MarkdownHistory.tsx", import.meta.url), "utf8");
  ok(!historySource.includes("estimateHastBytes"), "MarkdownHistory copies result.bytes instead of re-walking the AST");
  const selectionSource = readFileSync(new URL("../lib/transcriptSelectionText.ts", import.meta.url), "utf8");
  ok(!selectionSource.includes("estimateHastBytes"), "transcriptSelectionText copies result.bytes instead of re-walking the AST");
}

console.log("\nstreaming code fence tail styling");

// An unclosed fence stays in the streaming tail (never committed early) and
// renders with code-block styling until the closing fence arrives (#8843).
{
  const fakeWorker = pipelineWorker(false);
  const client: MarkdownWorkerClientType = new workerModule.MarkdownWorkerClient({
    createWorker: () => Promise.resolve(fakeWorker),
  });
  workerModule.setMarkdownWorkerClientForTest(client);

  const root = createRoot(rootEl);

  await act(async () => {
    root.render(<Markdown text={"intro\n\n"} streaming />);
    await flush();
  });

  await act(async () => {
    root.render(<Markdown text={"intro\n\n```js\nconst a = 1;"} streaming />);
    await flush();
  });
  const tail = rootEl.querySelector(".md--stream-tail");
  ok(tail, "an open code fence keeps the uncommitted tail mounted");
  const pre = tail?.querySelector("pre.code.md--stream-tail-code");
  ok(pre, "an open code fence renders with code styling before the closing fence arrives");
  eq(pre?.getAttribute("data-lang"), "js", "the streaming code block carries the fence language");
  eq(pre?.textContent, "const a = 1;", "the streaming code block shows the fence body without the opener line");

  await act(async () => {
    root.render(<Markdown text={"intro\n\n```js\nconst a = 1;\nconst b = 2;"} streaming />);
    await flush();
  });
  eq(rootEl.querySelector(".md--stream-tail pre code")?.textContent, "const a = 1;\nconst b = 2;", "the streaming code body grows in place");

  await act(async () => {
    root.render(<Markdown text={"intro\n\n```js\nconst a = 1;\nconst b = 2;\n```\ndone"} streaming />);
    await new Promise((resolve) => setTimeout(resolve, 120));
  });
  // The closed fence commits on the next animation frame after the parse
  // budget; let that frame run inside act before asserting.
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 60));
  });
  const settledTail = rootEl.querySelector(".md--stream-tail");
  ok(!settledTail?.querySelector("pre.md--stream-tail-code"), "a closed fence leaves the code styling to the parsed renderer");
  eq(settledTail?.textContent, "done", "text after the closing fence rides the plain tail");

  await act(async () => root.unmount());
  workerModule.disposeMarkdownWorkerClient();
}

console.log("\nlive-footer → virtual row remount fallback");

{
  const fakeWorker = pipelineWorker(true);
  (globalThis as { Worker?: unknown }).Worker = class {};
  const client: MarkdownWorkerClientType = new workerModule.MarkdownWorkerClient({
    createWorker: () => Promise.resolve(fakeWorker),
  });
  workerModule.setMarkdownWorkerClientForTest(client);

  const text = "# Final title\n\n**formatted**\n\n| A | B |\n|---|---|\n| 1 | 2 |";
  const renderRow = () => (
    <div className="transcript">
      <Markdown text={text} streaming={false} wasStreamed cacheKey="a:handoff:0:answer" />
    </div>
  );
  const first = createRoot(rootEl);
  await act(async () => {
    first.render(renderRow());
    await new Promise((resolve) => setTimeout(resolve, 20));
  });
  ok(rootEl.querySelector("h1")?.textContent === "Final title", "completed live row keeps its formatted heading while worker parsing is pending");
  ok(rootEl.querySelector("strong")?.textContent === "formatted", "completed live row keeps formatted emphasis");
  ok(Boolean(rootEl.querySelector("table")), "completed live row keeps a formatted table");

  await act(async () => first.unmount());
  const second = createRoot(rootEl);
  await act(async () => {
    second.render(renderRow());
    await new Promise((resolve) => setTimeout(resolve, 20));
  });
  const scroller = rootEl.querySelector(".transcript") as HTMLElement;
  Object.defineProperty(scroller, "clientHeight", { configurable: true, value: 200 });
  Object.defineProperty(scroller, "scrollHeight", { configurable: true, value: 1_000 });
  Object.defineProperty(scroller, "scrollTop", { configurable: true, value: 100 });
  ok(fakeWorker.sent.length >= 2, "remount requests parsing under the same stable cache key");
  ok(rootEl.querySelector("h1")?.textContent === "Final title", "off-bottom remount never falls back to raw heading source");
  ok(rootEl.querySelector("strong")?.textContent === "formatted", "off-bottom remount preserves emphasis formatting");
  ok(Boolean(rootEl.querySelector("table")), "off-bottom remount preserves table formatting");

  await act(async () => second.unmount());
  workerModule.disposeMarkdownWorkerClient();
  delete (globalThis as { Worker?: unknown }).Worker;
}

await server.close();
dom.window.close();

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
