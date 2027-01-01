// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2343-source-summary.test.tsx

import { JSDOM } from "jsdom";

const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as typeof globalThis.window;
globalThis.document = dom.window.document;
globalThis.localStorage = dom.window.localStorage;
globalThis.Node = dom.window.Node;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.Event = dom.window.Event;
globalThis.CustomEvent = dom.window.CustomEvent;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
Object.defineProperty(globalThis, "navigator", {
  configurable: true,
  value: { language: "en-US", languages: ["en-US"], userAgent: "Mozilla/5.0 test-runner" },
});
class TestResizeObserver { observe() {} unobserve() {} disconnect() {} }
(globalThis as unknown as { ResizeObserver: unknown }).ResizeObserver = TestResizeObserver;

const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { ContextPanel } = await import("../components/ContextPanel");
const { LocaleProvider, preloadLocale, tFor } = await import("../lib/i18n");
const { stopPlanUsagePollingForTest } = await import("../store/planUsage");
const { resolveSourceCostReadout } = await import("../lib/costReadout");
import type { ContextPanelInfo, CostQuote, UsageSourceStats } from "../lib/types";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}
function eq(actual: unknown, expected: unknown, label: string) {
  ok(actual === expected, actual === expected ? label : `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}
const wait = (ms = 0) => new Promise((resolve) => setTimeout(resolve, ms));

const baseInfo: ContextPanelInfo = {
  usedTokens: 1200, windowTokens: 8000, promptTokens: 900, completionTokens: 300,
  totalTokens: 1200, reasoningTokens: 0, cacheHitTokens: 700, cacheMissTokens: 300,
  sessionCacheHitTokens: 700, sessionCacheMissTokens: 300, sessionCompletionTokens: 300,
  requestCount: 4, elapsedMs: 12000, readFiles: [], changedFiles: [],
};
let panelInfo = baseInfo;
let renderNumber = 0;
(window as unknown as { go: { main: { App: { ContextPanel: () => Promise<ContextPanelInfo> } } } }).go = {
  main: { App: { ContextPanel: async () => panelInfo } },
};

async function render(info: ContextPanelInfo) {
  panelInfo = info;
  const host = document.getElementById("root");
  if (!host) throw new Error("missing root");
  const root = createRoot(host);
  await act(async () => {
    root.render(<LocaleProvider><ContextPanel tabId={`tl2343-${++renderNumber}`} context={{ used: 1200, window: 8000, sessionTokens: 1200 }} /></LocaleProvider>);
    await wait(30);
  });
  return root;
}
async function unmount(root: ReturnType<typeof createRoot>) {
  await act(async () => root.unmount());
}
function summaryRows() { return [...document.querySelectorAll<HTMLElement>(".context-panel__source-summary")]; }
function metric(summary: Element, index: number) {
  return summary.querySelectorAll<HTMLElement>(".context-panel__source-metric")[index]?.querySelector("strong") ?? null;
}

console.log("\ntl2343 source summary");
const bucketQuote: CostQuote = {
  original: { amount: "0", currency: "" },
  originalTotals: [{ amount: "1234567.89", currency: "USD" }, { amount: "1234567.89", currency: "CNY" }],
  estimated: true, costComplete: true, displayComplete: false, complete: false,
  displayStatus: "bucketed", aggregateMode: "currency_buckets",
};
const sources: Record<string, UsageSourceStats> = {
  executor: { requestCount: 2, promptTokens: 1234567, completionTokens: 123, totalTokens: 1234690, reasoningTokens: 0, cacheHitTokens: 1234, cacheMissTokens: 567, sessionCost: 1.2345, sessionCurrency: "USD" },
  subagent: { requestCount: 1, promptTokens: 200, completionTokens: 300, totalTokens: 500, reasoningTokens: 0, cacheHitTokens: 0, cacheMissTokens: 0, costQuote: bucketQuote },
  compaction: { requestCount: 1, promptTokens: 10, completionTokens: 5, totalTokens: 15, reasoningTokens: 0, cacheHitTokens: 0, cacheMissTokens: 0, sessionCost: 0.0148, sessionCurrency: "CNY" },
  classifier: { requestCount: 1, promptTokens: 2, completionTokens: 1, totalTokens: 3, reasoningTokens: 0, cacheHitTokens: 0, cacheMissTokens: 0 },
};
await preloadLocale("en");
const root = await render({ ...baseInfo, sources });
const rows = summaryRows();
eq(rows.length, 4, "summary remains one card per usage source");
const first = rows[0];
const total = first ? metric(first, 0) : null;
ok(total?.classList.contains("context-panel__metric-value") === true, "source total uses the responsive metric value");
ok((total?.querySelectorAll("span.context-panel__metric-unit").length ?? 0) === 1, "token total has one indivisible readout unit");
ok((total?.querySelectorAll("span.context-panel__metric-group").length ?? 0) > 0, "token total is grouped into non-breaking segments");
ok((total?.querySelectorAll("wbr").length ?? 0) > 0, "thousands separators expose legal break points");
ok(`${total?.textContent ?? ""} ${total?.getAttribute("title") ?? ""}`.replace(/\D/g, "").includes("1234690"), "large exact token total remains available without abbreviation");
const cost = first ? metric(first, 2) : null;
ok(cost?.classList.contains("context-panel__metric-value") === true, "source cost uses the responsive metric value");
eq(cost?.textContent, resolveSourceCostReadout({ cost: 1.2345, currency: "USD" }, (key) => key, document.documentElement.lang).text, "single currency text keeps shared cost formatting");
const firstRow = document.querySelector<HTMLElement>(".context-panel__source-row");
const details = firstRow?.querySelector("details");
ok(details instanceof HTMLElement, "source breakdown disclosure remains available");
ok(!!details && !details.open && details.contains(first), "duplicate source totals are inside the closed breakdown");
ok(!!details?.querySelector("summary")?.textContent?.includes(tFor("en")("context.sourceExecutor")), "source disclosures name their source");
if (details instanceof HTMLElement) {
  await act(async () => { details.open = true; details.dispatchEvent(new Event("toggle", { bubbles: true })); await wait(); });
}
eq(details?.querySelectorAll(".context-panel__source-metrics .context-panel__source-metric").length, 4, "expanded breakdown metrics stay intact");
const multiCost = rows[1] ? metric(rows[1], 2) : null;
ok((multiCost?.querySelectorAll("span.context-panel__metric-unit").length ?? 0) === 2, "large mixed-currency cost keeps two separate currency units");
ok((multiCost?.textContent ?? "").includes(" + "), "mixed currencies retain the literal plus separator");
ok((multiCost?.querySelectorAll("span.context-panel__metric-group").length ?? 0) >= 2, "mixed-currency amounts retain grouped break segments");
eq(multiCost?.textContent, resolveSourceCostReadout({ costQuote: bucketQuote }, (key) => key, document.documentElement.lang).text, "mixed-currency text matches the shared source cost readout");
ok((multiCost?.textContent ?? "").includes(".89"), "decimal fraction remains attached to its currency amount");
ok([...multiCost?.querySelectorAll("span.context-panel__metric-group") ?? []].some((group) => group.textContent?.endsWith(".89")), "final decimal digits share the final indivisible metric group");
const smallCost = rows[2] ? metric(rows[2], 2) : null;
ok((smallCost?.textContent ?? "").includes("0.0148"), "small source fee preserves all four decimal places");
const moreSources = document.querySelector<HTMLDetailsElement>("details.context-panel__source-more");
ok(moreSources !== null, "fourth source is placed in the more-sources disclosure");
if (moreSources) await act(async () => { moreSources.open = true; moreSources.dispatchEvent(new Event("toggle", { bubbles: true })); await wait(); });
eq(document.querySelectorAll(".context-panel__source-more .context-panel__source-row").length, 1, "opening more sources reveals the fourth source card");
ok(document.querySelector(".context-panel__source-more .context-panel__source-summary .context-panel__metric-value") !== null, "fourth source keeps its summary readout when expanded");
const missingCost = rows[3] ? metric(rows[3], 2) : null;
eq(missingCost?.textContent, "-", "unknown source cost remains a dash");
const thirdRow = document.querySelectorAll<HTMLElement>(".context-panel__source-row")[2];
const missingCache = thirdRow?.querySelectorAll(".context-panel__source-metric")[1];
eq(missingCache?.querySelector("strong")?.textContent, tFor("en")("context.cacheNotReported"), "unreported cache equals the translated unavailable value, beyond its label");
await unmount(root);

for (const [lang, locale] of [["zh-CN", "zh"], ["zh-TW", "zh-TW"], ["en-US", "en"]] as const) {
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: { language: lang, languages: [lang], userAgent: "Mozilla/5.0 test-runner" } });
  await preloadLocale(locale);
  const localeRoot = await render({ ...baseInfo, sources });
  eq(document.documentElement.lang, locale === "en" ? "en" : lang, `${locale} selects the expected document language`);
  eq(summaryRows().length, 4, `${locale} renders source summaries`);
  const cacheMetric = document.querySelectorAll<HTMLElement>(".context-panel__source-row")[2]?.querySelectorAll(".context-panel__source-metric")[1];
  eq(cacheMetric?.querySelector("strong")?.textContent, tFor(locale)("context.cacheNotReported"), `${locale} cache value equals t(context.cacheNotReported)`);
  ok((cacheMetric?.textContent ?? "").trim() !== tFor(locale)("context.cacheNotReported"), `${locale} unavailable cache includes a value in addition to the label`);
  await unmount(localeRoot);
}

Object.defineProperty(globalThis, "navigator", { configurable: true, value: { language: "en-US", languages: ["en-US"], userAgent: "Mozilla/5.0 test-runner" } });
await preloadLocale("en");
const emptyBuckets: CostQuote = { ...bucketQuote, originalTotals: [] };
const emptyBucketRoot = await render({ ...baseInfo, sources: { subagent: { ...sources.subagent, costQuote: emptyBuckets } } });
const emptyBucketCost = metric(summaryRows()[0], 2);
eq(emptyBucketCost?.textContent, "Multiple currencies", "empty bucket quote keeps the English summary text");
eq(emptyBucketCost?.querySelectorAll("span.context-panel__metric-unit").length, 0, "empty bucket summary is not wrapped in a currency unit");
eq(emptyBucketCost?.querySelectorAll("span.context-panel__metric-group").length, 0, "empty bucket summary is not wrapped in a non-breaking metric group");
await unmount(emptyBucketRoot);

stopPlanUsagePollingForTest();
process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed) process.exitCode = 1;
