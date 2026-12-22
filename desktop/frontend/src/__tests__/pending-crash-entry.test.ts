// Run: tsx src/__tests__/pending-crash-entry.test.ts
// Task 663 gap ④: a real crash (Go panic) leaves a pending queue file for the
// next launch; the startup entry paints that boot snapshot as an explicit
// banner with the shared one-click analysis flow, instead of the old silent
// ship-or-drop. Dismissal persists for the current run (sessionStorage).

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

const newestPayload = JSON.stringify({
  schemaVersion: 2,
  kind: "crash",
  source: "go",
  label: "scheduler.tick",
  message: "[go panic] scheduler.tick\n\npanic: runtime error",
  errorType: "runtime error",
  errorMessage: "Go panic captured at scheduler.tick.",
});

let snapshot: Record<string, unknown> | null = { count: 1, reports: [newestPayload] };
let startCalls: Array<[string, string]> = [];
let clearCalls = 0;
// When true, the clear binding rejects — used to pin the failure path (button
// stays enabled, the reason surfaces in the note, banner stays up).
let clearRejects = false;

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
        // Task 1051: 「清空」binding — returns the dropped count like the Go side.
        ClearPendingCrashReports: async () => {
          clearCalls += 1;
          if (clearRejects) throw new Error("clear failed: disk locked");
          snapshot = { count: 0 };
          return 1;
        },
      },
    },
  };
}

const {
  installPendingCrashAnalysisEntry,
  shouldSurfacePendingCrash,
  pendingCrashPreview,
  pendingCrashDismissedThisRun,
  resetPendingCrashEntryForTest,
} = await import("../lib/pendingCrashEntry");

// tl2423: the three locale dictionaries are read directly so the new
// performance-copy assertions stay in lockstep with the actual dictionary
// values instead of restating them.
const { en } = await import("../locales/en");
const { zh } = await import("../locales/zh");
const { zhTW } = await import("../locales/zh-TW");
const { resetNotifyArchiveForTest, listNotifications } = await import("../lib/notifyArchive");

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

console.log("\npending-crash startup entry (task 663 gap ④)");

// Pure surface decision.
ok(shouldSurfacePendingCrash({ count: 1, reports: [newestPayload] }, { dismissed: false }) === true, "a non-empty snapshot surfaces the banner");
ok(shouldSurfacePendingCrash({ count: 0 }, { dismissed: false }) === false, "an empty queue never surfaces");
ok(shouldSurfacePendingCrash({ count: 1, reports: [newestPayload] }, { dismissed: true }) === false, "a dismissed banner stays down for the run");
ok(shouldSurfacePendingCrash(null, { dismissed: false }) === false, "a null snapshot never surfaces");

// Preview: the newest payload's error line, clipped.
ok(pendingCrashPreview({ count: 1, reports: [newestPayload] }).includes("Go panic captured at scheduler.tick."), "the preview names the panic");
ok(
  pendingCrashPreview({ count: 1, reports: [JSON.stringify({ message: "x".repeat(400) })] }).length === 241,
  "the preview clips long messages",
);
ok(pendingCrashPreview({ count: 1 }) === "", "a snapshot without reports previews empty");

// Install flow: probe → banner → shared gates → StartCrashAnalysis("crash", payload).
installBindings();
resetPendingCrashEntryForTest();
installPendingCrashAnalysisEntry();
await tick();
await tick();
let host = document.getElementById("pending-crash-entry");
ok(host !== null, "the banner mounts at startup");
ok(host?.querySelector(".pending-crash__title")?.textContent?.includes("（1）") === true, "the banner names the report count");
ok(host?.querySelector(".pending-crash__body")?.textContent?.includes("scheduler.tick") === true, "the banner previews the newest payload");
ok(
  (host?.querySelector(".pending-crash__body")?.previousElementSibling?.textContent ?? "").includes(
    "Panic summary captured by the previous run (kept verbatim)",
  ),
  "the verbatim panic block carries a caption line (task 695)",
);

const analyze = host?.querySelector(".pending-crash__analyze") as HTMLButtonElement;
// Task 1051: the banner now renders three action buttons — 查看 / 清空 / 关闭 —
// with 「清空」 immediately right of 「关闭」's left neighbour, i.e. the middle slot
// of [查看, 清空, 关闭].
const clearBtn = host?.querySelector(".pending-crash__clear") as HTMLButtonElement;
const dismissBtn = host?.querySelector(".pending-crash__dismiss") as HTMLButtonElement;
ok(Boolean(analyze && clearBtn && dismissBtn), "the banner renders all three action buttons (查看/清空/关闭)");
ok(
  clearBtn.previousElementSibling === analyze && dismissBtn.previousElementSibling === clearBtn,
  "「清空」 sits between 查看 and 关闭 (right of nothing but preceding 关闭)",
);
ok(clearBtn.textContent === "Clear all", "the clear button carries the en locale copy");

analyze.click();
// Task 674 (d8bd8959f) removed the spend confirmation from analyzeEntryButton:
// the availability probe is the only async gate and the click then starts the
// analysis directly — "say what is about to happen and go". One click, one
// start; the queued payload travels to StartCrashAnalysis verbatim.
await tick();
await tick();
await tick();
await tick();
ok(startCalls.length === 1, "the analyze click starts exactly one analysis (task 674 removed the spend confirmation)");
ok(startCalls[0]?.[0] === "crash", "the started analysis carries the crash kind");
ok(startCalls[0]?.[1] === newestPayload, "the queued payload travels to StartCrashAnalysis verbatim");

// Task 694: the banner paints before LocaleProvider settles the locale at boot
// (imperative DOM, painted once), so it must re-render when <html lang> flips.
// zh rides the real lazy-loaded dictionary via preloadLocale — the same path
// the provider uses — so this exercises the exact boot race end to end.
const { preloadLocale } = await import("../lib/i18n");
await preloadLocale("zh");
document.documentElement.lang = "zh-CN";
await tick();
await tick();
host = document.getElementById("pending-crash-entry");
ok(
  host?.querySelector(".pending-crash__title")?.textContent === "检测到上次运行遗留的崩溃报告（1）",
  "a locale flip re-renders the banner title in the settled locale",
);
ok(
  host?.querySelector(".pending-crash__dismiss")?.textContent === "关闭",
  "the dismiss button re-renders localized instead of freezing in English",
);
ok(
  host?.querySelector(".pending-crash__clear")?.textContent === "清空",
  "the clear button re-renders localized (zh) too",
);
ok(
  (host?.querySelector(".pending-crash__body")?.previousElementSibling?.textContent ?? "").includes("技术原文保留"),
  "the panic caption re-renders localized while the verbatim block stays original (task 695)",
);
ok(
  host?.querySelector(".pending-crash__body")?.textContent?.includes("scheduler.tick") === true,
  "the panic preview itself stays verbatim across a locale flip",
);

// Dismiss persists for the run: a second install does not re-paint.
const dismiss = host?.querySelector(".pending-crash__dismiss") as HTMLButtonElement;
dismiss.click();
ok(document.getElementById("pending-crash-entry") === null, "dismiss removes the banner");
ok(pendingCrashDismissedThisRun(), "dismiss persists in sessionStorage");
document.documentElement.lang = "zh-TW";
await tick();
ok(document.getElementById("pending-crash-entry") === null, "a locale flip does not resurrect a dismissed banner");
installPendingCrashAnalysisEntry();
await tick();
ok(document.getElementById("pending-crash-entry") === null, "a dismissed run does not re-paint");

// No queue: no banner.
snapshot = { count: 0 };
resetPendingCrashEntryForTest();
installPendingCrashAnalysisEntry();
await tick();
ok(document.getElementById("pending-crash-entry") === null, "an empty queue paints nothing");

// Task 1051: the clear path — a failure keeps the banner up and the button live,
// then a success wipes the queue and closes with the same tail as dismiss.
resetPendingCrashEntryForTest();
snapshot = { count: 1, reports: [newestPayload] };
clearCalls = 0;
installPendingCrashAnalysisEntry();
await tick();
await tick();
ok(document.getElementById("pending-crash-entry") !== null, "the banner paints for the clear-path scenario");

clearRejects = true;
const clearFail = document.querySelector(".pending-crash__clear") as HTMLButtonElement;
clearFail.click();
await tick();
await tick();
ok(clearCalls === 1, "the clear button calls ClearPendingCrashReports exactly once per click");
ok(document.getElementById("pending-crash-entry") !== null, "a failed clear keeps the banner up");
ok(clearFail.disabled === false, "a failed clear re-enables the button for a retry");
ok(
  (document.querySelector(".pending-crash__note")?.textContent ?? "").includes("disk locked"),
  "a failed clear surfaces the backend reason in the note",
);

clearRejects = false;
const clearOkBtn = document.querySelector(".pending-crash__clear") as HTMLButtonElement;
clearOkBtn.click();
await tick();
await tick();
ok(clearCalls === 2, "the retry calls the binding again");
ok(document.getElementById("pending-crash-entry") === null, "a successful clear removes the banner");
ok(pendingCrashDismissedThisRun(), "a successful clear persists the dismissed marker (no repaint this run)");
installPendingCrashAnalysisEntry();
await tick();
ok(document.getElementById("pending-crash-entry") === null, "a cleared run does not re-paint");

// Task 1051: no clear binding (older backend) — the button still renders but
// says so instead of throwing into the boot path.
resetPendingCrashEntryForTest();
snapshot = { count: 1, reports: [newestPayload] };
installBindings();
delete ((window as unknown as { go?: { main?: { App?: Record<string, unknown> } } }).go?.main?.App as Record<string, unknown>).ClearPendingCrashReports;
installPendingCrashAnalysisEntry();
await tick();
await tick();
const noBindBtn = document.querySelector(".pending-crash__clear") as HTMLButtonElement;
ok(Boolean(noBindBtn), "the clear button renders even without the backend binding");
noBindBtn?.click();
await tick();
ok(
  (document.querySelector(".pending-crash__note")?.textContent ?? "").includes("not available in this version"),
  "a missing binding surfaces the 'not available' copy instead of throwing",
);
ok(document.getElementById("pending-crash-entry") !== null, "a missing binding leaves the banner up");

// ===== tl2423: the banner copy follows the report kind =====

// 真实形态样本（20261222 本机遗留报告：window restore 12s 超时，无 panic）。
const perfPayload = JSON.stringify({
  schemaVersion: 2,
  kind: "performance",
  source: "native.window",
  label: "windows.window_restore.timeout",
  errorType: "DesktopWindowRestoreFailure",
  errorMessage: "Desktop window restore timed out after 12s.",
});

// R5 同源锁定：横幅面的 kind 判定与 Go 侧会话标题映射 crashAnalysisTitleBase
// （desktop/crash_analysis.go）必须同源——任一侧把 performance 判定改掉而
// 另一侧未跟，此断言即红。
const goAnalysisSource = readFileSync(resolve(testDir, "../../../crash_analysis.go"), "utf8");
ok(
  /func crashAnalysisTitleBase\([\s\S]{0,200}?"performance"[\s\S]{0,200}卡顿分析[\s\S]{0,200}崩溃分析/.test(goAnalysisSource),
  "R5 lockstep: the Go session-title map still keys on kind==performance → 卡顿分析",
);

// A8/B6: 三语新键齐全且逐字非空（zh/zhTW 的键集由 Record<DictKey, string> 在
// tsc 编译门锁定；这里再锁运行时值本身，删键/清值即红）。
const dicts: Array<[string, Record<string, string>]> = [
  ["en", en],
  ["zh", zh],
  ["zh-TW", zhTW],
];
for (const [name, dict] of dicts) {
  ok(
    (dict["pendingCrash.titlePerformance"] ?? "").length > 0 &&
      (dict["pendingCrash.introPerformance"] ?? "").length > 0 &&
      (dict["pendingCrash.previewNotePerformance"] ?? "").length > 0,
    `A8: ${name} carries all three performance-copy keys`,
  );
}

// A1/B1: 纯卡顿队列 → 卡顿话术（en 默认 locale 下先断言 en 文案）。
installBindings();
resetPendingCrashEntryForTest();
resetNotifyArchiveForTest();
snapshot = { count: 1, reports: [perfPayload] };
startCalls = [];
document.documentElement.lang = "";
installPendingCrashAnalysisEntry();
await tick();
await tick();
host = document.getElementById("pending-crash-entry");
ok(host !== null, "A1: the all-performance queue paints the banner");
ok(
  host?.querySelector(".pending-crash__title")?.textContent === `${en["pendingCrash.titlePerformance"]}（1）`,
  "A1: an all-performance queue titles as responsiveness, not crash (B1 reds if the crash copy is hardcoded)",
);
ok(
  host?.querySelector(".pending-crash__intro")?.textContent === en["pendingCrash.introPerformance"],
  "A1: the intro line switches to the performance copy",
);
ok(
  (host?.querySelector(".pending-crash__body")?.previousElementSibling?.textContent ?? "") ===
    en["pendingCrash.previewNotePerformance"],
  "A1/R3: the preview caption follows the previewed payload's kind (event summary, not panic)",
);
ok(
  host?.querySelector(".pending-crash__body")?.textContent?.includes("Desktop window restore timed out after 12s.") ===
    true,
  "A1: the preview body stays the payload's own verbatim line",
);
ok(
  host?.dataset.level === "danger" && host?.dataset.kind === "diagnostic",
  "A10: the banner keeps the danger level on the pending-crash-entry host",
);
const archived = listNotifications().find((e) => e.source === "rt-notice");
ok(
  archived !== undefined && archived.text === host?.querySelector(".pending-crash__title")?.textContent,
  "A7/R6: the notification archive records the banner title verbatim",
);
ok(archived?.level === "error", "R6: the archive level stays error");

// A5/N3: the analysis entry still starts with the crash kind and the raw payload.
const perfAnalyze = host?.querySelector(".pending-crash__analyze") as HTMLButtonElement;
perfAnalyze.click();
await tick();
await tick();
await tick();
await tick();
ok(
  startCalls.length === 1 && startCalls[0]?.[0] === "crash" && startCalls[0]?.[1] === perfPayload,
  'A5: the analyze click still calls StartCrashAnalysis("crash", reports[0]) unchanged',
);

// R2 多份全卡顿队列同样走卡顿话术（every 语义，崩溃优先规则不误伤纯卡顿多份）。
resetPendingCrashEntryForTest();
snapshot = { count: 2, reports: [perfPayload, perfPayload] };
installPendingCrashAnalysisEntry();
await tick();
await tick();
host = document.getElementById("pending-crash-entry");
ok(
  host?.querySelector(".pending-crash__title")?.textContent === `${en["pendingCrash.titlePerformance"]}（2）`,
  "R2: an all-performance multi-report queue keeps the performance wording",
);
// 不 dismiss：这条双卡顿横幅留在屏上，直接作为 A6 locale-flip 的重渲染载体。

// A6/B5: 卡顿队列下的 locale flip——zh、zh-TW 逐跳重渲染，判定不随语言漂移。
await preloadLocale("zh");
document.documentElement.lang = "zh-CN";
await tick();
await tick();
host = document.getElementById("pending-crash-entry");
ok(
  host?.querySelector(".pending-crash__title")?.textContent === `${zh["pendingCrash.titlePerformance"]}（2）`,
  "A6: the zh flip re-renders the performance title (卡顿报告 wording)",
);
ok(
  host?.querySelector(".pending-crash__intro")?.textContent === zh["pendingCrash.introPerformance"],
  "A6/B5: the zh intro re-renders in the performance copy instead of freezing",
);
await preloadLocale("zh-TW");
document.documentElement.lang = "zh-TW";
await tick();
await tick();
host = document.getElementById("pending-crash-entry");
ok(
  host?.querySelector(".pending-crash__title")?.textContent === `${zhTW["pendingCrash.titlePerformance"]}（2）` &&
    host?.querySelector(".pending-crash__intro")?.textContent === zhTW["pendingCrash.introPerformance"],
  "A6: the zh-TW flip re-renders both lines in the performance copy",
);
(host?.querySelector(".pending-crash__dismiss") as HTMLButtonElement).click();

// A3(a): 最新一份是崩溃、其余卡顿 → 崩溃优先：标题/说明句逐字崩溃文案，预览说明为 panic 版（zh 面）。
installBindings();
resetPendingCrashEntryForTest();
snapshot = { count: 2, reports: [newestPayload, perfPayload] };
document.documentElement.lang = "zh-CN";
installPendingCrashAnalysisEntry();
await tick();
await tick();
host = document.getElementById("pending-crash-entry");
ok(
  host?.querySelector(".pending-crash__title")?.textContent === `${zh["pendingCrash.title"]}（2）` &&
    host?.querySelector(".pending-crash__intro")?.textContent === zh["pendingCrash.intro"],
  "A3a/B2: a mixed queue with a newest crash keeps the crash title and intro verbatim",
);
ok(
  (host?.querySelector(".pending-crash__body")?.previousElementSibling?.textContent ?? "") === zh["pendingCrash.previewNote"],
  "A3a: the preview caption stays the panic wording when the previewed payload is a crash",
);
(host?.querySelector(".pending-crash__dismiss") as HTMLButtonElement).click();

// A3(b)/B3: 最新一份是卡顿、其余含崩溃 → 标题仍为崩溃文案，预览说明跟随最新一份（事件摘要版）。
resetPendingCrashEntryForTest();
snapshot = { count: 2, reports: [perfPayload, newestPayload] };
installPendingCrashAnalysisEntry();
await tick();
await tick();
host = document.getElementById("pending-crash-entry");
ok(
  host?.querySelector(".pending-crash__title")?.textContent === `${zh["pendingCrash.title"]}（2）` &&
    host?.querySelector(".pending-crash__intro")?.textContent === zh["pendingCrash.intro"],
  "A3b/B3: a mixed queue with a newest performance report still titles as crash (crash-first rule)",
);
ok(
  (host?.querySelector(".pending-crash__body")?.previousElementSibling?.textContent ?? "") ===
    zh["pendingCrash.previewNotePerformance"],
  "A3b: the preview caption follows the newest (performance) payload — event summary wording",
);
(host?.querySelector(".pending-crash__dismiss") as HTMLButtonElement).click();

// A4(a): reports[0] 非法 JSON → 崩溃文案，不抛异常，横幅照常渲染。
resetPendingCrashEntryForTest();
snapshot = { count: 1, reports: ["{broken json"] };
installPendingCrashAnalysisEntry();
await tick();
await tick();
host = document.getElementById("pending-crash-entry");
ok(
  host !== null &&
    host?.querySelector(".pending-crash__title")?.textContent === `${zh["pendingCrash.title"]}（1）` &&
    host?.querySelector(".pending-crash__intro")?.textContent === zh["pendingCrash.intro"],
  "A4/B4: an unparseable newest payload falls back to the crash copy without throwing",
);
(host?.querySelector(".pending-crash__dismiss") as HTMLButtonElement).click();

// A4(b): reports 缺失（count>0）→ 崩溃文案（R2 保守取向：宁可叫崩溃，不淡化）。
resetPendingCrashEntryForTest();
snapshot = { count: 1 };
installPendingCrashAnalysisEntry();
await tick();
await tick();
host = document.getElementById("pending-crash-entry");
ok(
  host !== null && host?.querySelector(".pending-crash__title")?.textContent === `${zh["pendingCrash.title"]}（1）`,
  "A4: a snapshot without reports keeps the crash title (conservative, never soften to 卡顿)",
);
(host?.querySelector(".pending-crash__dismiss") as HTMLButtonElement).click();

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
