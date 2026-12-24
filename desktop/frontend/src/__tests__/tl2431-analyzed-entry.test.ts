// Run: tsx src/__tests__/tl2431-analyzed-entry.test.ts
// tl2431: the startup pending-crash banner must distinguish an ALREADY
// ANALYZED report (the backend keeps the queue file forever in the fork
// default, so the same eventId can reach the banner twice — fork issue #132
// read one of those as a second incident). Face: a「已分析」status line plus
// the「再次分析」button wording; re-analysis stays explicitly allowed. The
// identity precedence (eventId first, dedupKey fallback) is locked to the Go
// side crashAnalyzedKey by a source-level assertion, same lockstep pattern as
// tl2423's R5.

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { JSDOM } from "jsdom";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost/" });
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
globalThis.CustomEvent = dom.window.CustomEvent;
globalThis.Event = dom.window.Event;
globalThis.MutationObserver = dom.window.MutationObserver;
globalThis.sessionStorage = dom.window.sessionStorage;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });

const EVENT_ID = "d63a5947feedface0000000000000000000000000000000000000097ff48";
const DEDUP_KEY = "5f1b2c3d4e5f607172737475767778797a7b7c7d7e7f80818283848586878889";

const replayPayload = JSON.stringify({
  schemaVersion: 2,
  kind: "crash",
  source: "go",
  label: "scheduler.tick",
  message: "[go panic] scheduler.tick",
  errorType: "runtime error",
  errorMessage: "Go panic captured at scheduler.tick.",
  analysisReplay: true,
  eventId: EVENT_ID,
  dedupKey: DEDUP_KEY,
});

let snapshot: Record<string, unknown> | null = null;
let startCalls: Array<[string, string]> = [];

function installBindings() {
  (window as unknown as { go?: unknown }).go = {
    main: {
      App: {
        CrashAnalysisAvailability: async () => ({
          sourceReady: true,
          ghAuthenticated: true,
          workspaceReady: true,
          ready: true,
        }),
        PendingCrashSnapshot: async () => (snapshot ? { ...snapshot } : Promise.reject(new Error("probe failed"))),
        StartCrashAnalysis: async (kind: string, detail: string) => {
          startCalls.push([kind, detail]);
          return "YOLO 分析会话已启动";
        },
        ClearPendingCrashReports: async () => 0,
      },
    },
  };
}

const { installPendingCrashAnalysisEntry, pendingCrashAnalyzedKey, resetPendingCrashEntryForTest } = await import(
  "../lib/pendingCrashEntry"
);

const { en } = await import("../locales/en");
const { zh } = await import("../locales/zh");
const { zhTW } = await import("../locales/zh-TW");

const testDir = dirname(fileURLToPath(import.meta.url));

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

async function paintBanner(snapshotBody: Record<string, unknown>) {
  snapshot = snapshotBody;
  installBindings();
  resetPendingCrashEntryForTest();
  document.documentElement.lang = "";
  installPendingCrashAnalysisEntry();
  await tick();
  await tick();
  return document.getElementById("pending-crash-entry");
}

const badgeText = (host: Element | null): string => {
  let text = "";
  host?.querySelectorAll(".pending-crash__intro").forEach((node) => {
    if (node.textContent === en["pendingCrash.analyzedBadge"] || node.textContent === zh["pendingCrash.analyzedBadge"]) {
      text = node.textContent ?? "";
    }
  });
  return text;
};

console.log("\ntl2431 analyzed-marker banner face");

// ── key identity, mirror of the Go side crashAnalyzedKey ────────────────────
ok(pendingCrashAnalyzedKey(replayPayload) === EVENT_ID, "the key helper prefers eventId");
ok(pendingCrashAnalyzedKey(JSON.stringify({ dedupKey: DEDUP_KEY })) === DEDUP_KEY, "the key helper falls back to dedupKey");
ok(pendingCrashAnalyzedKey("{}") === "", "a payload without identity yields an empty key");
ok(pendingCrashAnalyzedKey("{broken json") === "", "an unparseable payload yields an empty key (never throws)");

// R5 同源锁定：键优先级必须与 Go 侧 crashAnalyzedKey（desktop/crash_analyzed.go）
// 同源——任一侧改了 eventId/dedupKey 优先级而另一侧未跟，此断言即红。
const goAnalyzedSource = readFileSync(resolve(testDir, "../../../crash_analyzed.go"), "utf8");
ok(
  /func crashAnalyzedKey\([\s\S]{0,200}?r\.EventID[\s\S]{0,200}?r\.DedupKey/.test(goAnalyzedSource),
  "lockstep: the Go marker key still reads eventId first, dedupKey fallback",
);

// ── three-locale keys present and equal-count (删键/清值即红) ───────────────
for (const [name, dict] of [
  ["en", en],
  ["zh", zh],
  ["zh-TW", zhTW],
] as Array<[string, Record<string, string>]>) {
  ok(
    (dict["pendingCrash.analyzedBadge"] ?? "").length > 0 && (dict["pendingCrash.analyzeAgain"] ?? "").length > 0,
    `${name} carries both tl2431 keys with non-empty copy`,
  );
}

// ── the analyzed face ────────────────────────────────────────────────────────
// 破坏即红对偶之一（标记丢失即红）: analyzedKeys 命中最新 payload 的 eventId
// → 徽标行 + 按钮换「再次分析」话术。后端不再下发 analyzedKeys（标记链路断）
// 时此断言红。
let host = await paintBanner({ count: 1, reports: [replayPayload], analyzedKeys: [EVENT_ID] });
ok(host !== null, "the analyzed banner paints");
ok(badgeText(host) === en["pendingCrash.analyzedBadge"], "the 已分析 status line renders (en face)");
ok(
  (host?.querySelector(".pending-crash__analyze") as HTMLButtonElement | null)?.textContent ===
    en["pendingCrash.analyzeAgain"],
  "the analyze button reads 再次分析 when the report is already analyzed",
);

// dedupKey-only identity also hits (fallback precedence on the banner face).
host = await paintBanner({
  count: 1,
  reports: [JSON.stringify({ schemaVersion: 2, kind: "crash", dedupKey: DEDUP_KEY })],
  analyzedKeys: [DEDUP_KEY],
});
ok(badgeText(host) === en["pendingCrash.analyzedBadge"], "a dedupKey-only identity still paints the analyzed face");
(host?.querySelector(".pending-crash__dismiss") as HTMLButtonElement).click();

// 破坏即红对偶之二（误标即红）: analyzedKeys 缺席/为空/不含该 key → 普通面。
// 损坏的 Go 侧清单 fail-open 为空清单，横幅必须回到普通「Analyze」面，
// 不得假读成已分析。
host = await paintBanner({ count: 1, reports: [replayPayload] });
ok(
  badgeText(host) === "" &&
    (host?.querySelector(".pending-crash__analyze") as HTMLButtonElement | null)?.textContent === en["crash.analyze"],
  "an absent analyzedKeys list paints the plain face (fail-open, no false 已分析)",
);
(host?.querySelector(".pending-crash__dismiss") as HTMLButtonElement).click();

host = await paintBanner({ count: 1, reports: [replayPayload], analyzedKeys: ["some-other-event"] });
ok(
  badgeText(host) === "" &&
    (host?.querySelector(".pending-crash__analyze") as HTMLButtonElement | null)?.textContent === en["crash.analyze"],
  "a non-member key keeps the plain face",
);
(host?.querySelector(".pending-crash__dismiss") as HTMLButtonElement).click();

host = await paintBanner({ count: 1, reports: [replayPayload], analyzedKeys: [] });
ok(
  badgeText(host) === "" &&
    (host?.querySelector(".pending-crash__analyze") as HTMLButtonElement | null)?.textContent === en["crash.analyze"],
  "an empty analyzedKeys list keeps the plain face",
);
(host?.querySelector(".pending-crash__dismiss") as HTMLButtonElement).click();

// ── re-analysis stays allowed (再次分析不拦截) ──────────────────────────────
startCalls = [];
host = await paintBanner({ count: 1, reports: [replayPayload], analyzedKeys: [EVENT_ID] });
const again = host?.querySelector(".pending-crash__analyze") as HTMLButtonElement;
again.click();
await tick();
await tick();
await tick();
await tick();
ok(startCalls.length === 1, "the 再次分析 click still starts exactly one analysis");
ok(startCalls[0]?.[1] === replayPayload, "the 再次分析 click submits the payload verbatim (re-run unblocked)");

// ── locale flip re-renders the analyzed face ────────────────────────────────
const { preloadLocale } = await import("../lib/i18n");
await preloadLocale("zh");
document.documentElement.lang = "zh-CN";
await tick();
await tick();
host = document.getElementById("pending-crash-entry");
ok(
  badgeText(host) === zh["pendingCrash.analyzedBadge"] &&
    (host?.querySelector(".pending-crash__analyze") as HTMLButtonElement | null)?.textContent ===
      zh["pendingCrash.analyzeAgain"],
  "a zh flip re-renders the analyzed face (badge + button) in zh",
);
(host?.querySelector(".pending-crash__dismiss") as HTMLButtonElement).click();

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
