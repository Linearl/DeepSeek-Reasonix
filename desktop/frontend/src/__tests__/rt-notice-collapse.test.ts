// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/rt-notice-collapse.test.ts
// tl2341: the rt-notice family (performance prompt / hang prompt / pending
// crash entry) must all carry the collapse affordance, painted by ONE factory
// living in the rtNotice host layer — a new family card gets the toggle for
// free, and a card missing it turns this suite red. Contract pinned here:
//   - all three diagnostic hosts contain .crash-collapse-toggle (family guard:
//     every [data-kind="diagnostic"] host, so a fourth card is covered too);
//   - collapse is a CSS-class toggle on the host — every child stays in the
//     DOM, so expanded content round-trips byte-identical (an in-flight
//     analysis note survives collapsed), same contract as task 674;
//   - the toggle captions come from the shared common.collapse/common.expand
//     keys (one caption pair for the whole family);
//   - styles.css carries the collapsed capsule rules for all three cards
//     (display:block + children hidden + head padding so the capsule clears
//     the composer area), pinned statically to keep CSS drift red.

import { JSDOM } from "jsdom";
import { readFileSync } from "node:fs";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost/" });
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
globalThis.CustomEvent = dom.window.CustomEvent;
globalThis.Event = dom.window.Event;
globalThis.MutationObserver = dom.window.MutationObserver;
globalThis.sessionStorage = dom.window.sessionStorage;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });

const newestPayload = JSON.stringify({
  schemaVersion: 2,
  kind: "crash",
  source: "go",
  label: "scheduler.tick",
  message: "[go panic] scheduler.tick\n\npanic: runtime error",
  errorType: "runtime error",
  errorMessage: "Go panic captured at scheduler.tick.",
});

(window as unknown as { go?: unknown }).go = {
  main: {
    App: {
      CrashAnalysisAvailability: async () => ({ sourceReady: true, ghAuthenticated: true, workspaceReady: true, ready: true }),
      HangAnalysisAvailability: async () => ({ sessionPath: "…", verdict: "silent", detail: "ledger silent 8m", hung: true, ready: true }),
      StartHangAnalysis: async () => "hang analysis started",
      StartCrashAnalysis: async () => "crash analysis started",
      PendingCrashSnapshot: async () => ({ count: 1, reports: [newestPayload] }),
    },
  },
};

const { paintPerformancePromptForTest } = await import("../lib/crash");
const { paintHangPromptForTest } = await import("../lib/hangPrompt");
const { installPendingCrashAnalysisEntry, resetPendingCrashEntryForTest } = await import("../lib/pendingCrashEntry");
const { clearRtNoticeAutoDismiss } = await import("../lib/rtNotice");
const { t } = await import("../lib/i18n");

let passed = 0;
let failed = 0;

function ok(cond: unknown, label: string) {
  if (cond) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

const tick = () => new Promise((resolve) => setTimeout(resolve, 0));
const styles = readFileSync(new URL("../styles.css", import.meta.url), "utf8");
const stylesNoComment = styles.replace(/\/\*[\s\S]*?\*\//g, " ");
// Family rules share one selector list (#perf, #hang, #pending { … }) — parse
// rule blocks and match any selector within the list, not just "selector {".
function ruleBodies(selector: string): string[] {
  const bodies: string[] = [];
  const pattern = /([^{}]+)\{([^{}]*)\}/g;
  for (const match of stylesNoComment.matchAll(pattern)) {
    const selectors = match[1].split(",").map((s) => s.trim());
    if (selectors.includes(selector)) bodies.push(match[2]);
  }
  return bodies;
}

function toggleOf(host: HTMLElement): HTMLButtonElement {
  return host.querySelector(".crash-collapse-toggle") as HTMLButtonElement;
}

// The toggle's own caption flips between collapse/expand labels — that is the
// control, not content. Compare everything except the toggle so the assertion
// pins "no face content was unmounted".
function contentWithoutToggle(host: HTMLElement): string {
  const clone = host.cloneNode(true) as HTMLElement;
  clone.querySelector(".crash-collapse-toggle")?.remove();
  return clone.textContent ?? "";
}

function roundTrip(host: HTMLElement, label: string) {
  const before = contentWithoutToggle(host);
  const toggle = toggleOf(host);
  ok(Boolean(toggle), `${label}: carries the collapse toggle`);
  if (!toggle) return;
  ok(toggle.getAttribute("aria-expanded") === "true", `${label}: toggle starts expanded`);
  toggle.click();
  ok(host.classList.contains("crash-face--collapsed"), `${label}: collapse toggles the host class`);
  ok(contentWithoutToggle(host) === before, `${label}: content survives collapsed (nothing unmounted)`);
  ok(toggle.getAttribute("aria-expanded") === "false", `${label}: aria tracks the collapsed state`);
  toggle.click();
  ok(!host.classList.contains("crash-face--collapsed"), `${label}: expand removes the class`);
  ok(contentWithoutToggle(host) === before, `${label}: round trip restores identical content`);
  ok(toggle.textContent === t("common.collapse"), `${label}: expanded caption is the shared common.collapse key`);
}

console.log("\nrt-notice family collapse unification (tl2341)");

console.log("\npaint all three diagnostic cards");
{
  resetPendingCrashEntryForTest();
  installPendingCrashAnalysisEntry();
  await tick();
  await tick();
  paintHangPromptForTest({ sessionPath: "…", verdict: "silent", detail: "ledger silent 8m", hung: true, ready: true } as never);
  const payload = (await import("../lib/crash")).buildCrashPayload("performance", new TypeError("jank"), "");
  paintPerformancePromptForTest(payload, {
    reason: "event-loop-lag",
    uptimeMs: 120_000,
    visibility: "visible",
    focused: true,
    online: true,
    hardwareConcurrency: 8,
  });
}

const pending = document.getElementById("pending-crash-entry");
const hang = document.getElementById("hang-analysis-prompt");
const perf = document.getElementById("performance-report-prompt");
ok(pending !== null, "pending-crash-entry painted");
ok(hang !== null, "hang-analysis-prompt painted");
ok(perf !== null, "performance-report-prompt painted");

console.log("\nfamily guard: every diagnostic host carries the toggle");
{
  const family = Array.from(document.querySelectorAll<HTMLElement>('.rt-notice[data-kind="diagnostic"]'));
  ok(family.length === 3, `the family has exactly three diagnostic hosts (got ${family.length})`);
  const missing = family.filter((host) => !host.querySelector(".crash-collapse-toggle"));
  ok(missing.length === 0, `every family host carries .crash-collapse-toggle (missing: ${missing.map((h) => h.id).join(", ") || "none"})`);
}

console.log("\nround trips (CSS-only toggle, content survives)");
if (pending) {
  const note = pending.querySelector(".pending-crash__note");
  if (note) note.textContent = "已启动分析会话 —— 进行中提示必须在折叠后存活。";
  roundTrip(pending, "pending-crash-entry");
}
if (hang) {
  const note = hang.querySelector(".hang-analysis__note");
  if (note) note.textContent = "已启动卡顿分析 —— 进行中提示必须在折叠后存活。";
  roundTrip(hang, "hang-analysis-prompt");
}
ok(Boolean(pending && toggleOf(pending)) && Boolean(hang && toggleOf(hang)) && Boolean(perf && toggleOf(perf)),
  "all three toggles present before caption pins");
if (perf) {
  ok(toggleOf(perf).textContent === t("common.collapse"), "perf caption is the shared common.collapse key too");
}
if (pending && hang && perf) {
  const toggles = [pending, hang, perf].map((h) => toggleOf(h));
  if (toggles.every(Boolean)) {
    const captions = toggles.map((b) => b.textContent);
    ok(new Set(captions).size === 1, `all three toggles share one caption pair (got ${JSON.stringify(captions)})`);
  } else {
    ok(false, "all three toggles share one caption pair (a toggle is missing)");
  }
}

console.log("\nstyles.css: collapsed capsule rules for the whole family");
{
  for (const id of ["pending-crash-entry", "hang-analysis-prompt", "performance-report-prompt"]) {
    const collapsed = ruleBodies(`#${id}.crash-face--collapsed`);
    ok(collapsed.length >= 1, `#${id}.crash-face--collapsed has a capsule rule`);
    ok(collapsed.some((b) => b.includes("display: block")), `#${id} collapsed switches the grid skeleton back to block`);
    const hidden = stylesNoComment.includes(`#${id}.crash-face--collapsed > :not(.crash-collapse-toggle)`);
    ok(hidden, `#${id} collapsed hides every child except the toggle`);
    const headPad = ruleBodies(`#${id} .rt-notice__head`).some((b) => b.includes("64px"));
    ok(headPad, `#${id} head reserves room for the capsule (padding-right 64px)`);
  }
}

// Hang prompt armed a 30s auto-dismiss timer; clear it so the test process
// does not linger waiting on it.
if (hang) clearRtNoticeAutoDismiss(hang);
for (const host of [pending, hang, perf]) host?.remove();

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
