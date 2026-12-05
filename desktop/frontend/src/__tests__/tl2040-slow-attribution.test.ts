// tl 2040（c 慢例自动归因）验收 harness：settingsLoadTimeline 的归因合成契约。
//
// 任务书验收：人为构造 >2s 慢例（单测模拟），日志新增归因行能直接区分两成分
// 「后端慢 vs 排队饿」，打点自身开销可忽略。本测试用受控双时钟（Date.now 偏移
// 驱动 epoch 轴、performance.now 偏移驱动与 long task 条目同轴的 perf 轴）+
// 打桩 PerformanceObserver 构造四个慢例，逐行断言：
//   ① 排队饿（同窗 longtask 覆盖率 ≥60%）→ verdictHint=queueStarved，
//      longtasks 行带 count/totalMs/top（时长@相对发起偏移+归因串）；
//   ② 后端慢（窗口内无 longtask）→ verdictHint=backendSlow + count=0 行，
//      paint 未到时 ready->paint=pending；
//   ③ 覆盖率居中 → mixed；无 resolve → unresolved；
//   ④ 每条时间线只归因一次（重试/延迟拍不重复上报）；
//   ⑤ 观测器必须以 buffered:true 安装（能回放安装前浏览器持有的条目）；
//   ⑥ 阈值常量对齐任务书 2000ms。
//
// Run: node scripts/tsx-test.mjs src/__tests__/tl2040-slow-attribution.test.ts

import { JSDOM } from "jsdom";

const dom = new JSDOM('<!doctype html><div id="root"></div>', { url: "http://localhost", pretendToBeVisual: true });
Object.assign(globalThis, { window: dom.window, document: dom.window.document, HTMLElement: dom.window.HTMLElement, Node: dom.window.Node });

// ── bridge 打桩：reportFrontendLog 的 desktop.log 出口（可选，失败静默）。 ──
let reportCalls = 0;
Object.assign(dom.window, {
  go: {
    main: {
      App: new Proxy({ ReportFrontendLog: async () => { reportCalls += 1; } }, {
        get(target, prop: string) {
          if (prop in target) return (target as Record<string, unknown>)[prop];
          return async () => null;
        },
      }),
    },
  },
});

// ── 打桩 PerformanceObserver：必须在模块导入前就位（观测器在导入帧安装）。 ──
const observeInits: unknown[] = [];
class FakePerformanceObserver {
  static supported = true;
  private cb: (list: { getEntries(): PerformanceEntry[] }) => void;
  constructor(cb: (list: { getEntries(): PerformanceEntry[] }) => void) { this.cb = cb; }
  observe(init: { type?: string; buffered?: boolean }) { observeInits.push(init); }
  disconnect() {}
  takeRecords() { return []; }
  // 供后续用例经回调注入迟到条目（本测试主要走 recordLongTaskSample 缝）。
  emit(entries: PerformanceEntry[]) { this.cb({ getEntries: () => entries }); }
}
// @ts-expect-error test harness global
globalThis.PerformanceObserver = FakePerformanceObserver;

// ── 受控双时钟：epoch 轴（Date.now）与 perf 轴（performance.now）独立偏移。 ──
const realNow = Date.now;
let epochOffsetMs = 0;
Date.now = () => realNow() + epochOffsetMs;
const realPerfNow = performance.now.bind(performance);
let perfOffsetMs = 0;
const wrappedPerf = { now: () => realPerfNow() + perfOffsetMs } as Performance;
Object.defineProperty(globalThis, "performance", { configurable: true, value: wrappedPerf });

const { beginSettingsLoadTimeline, noteSettingsResponseArrived, noteSettingsDataReady, noteSettingsFirstPaint,
  reportSlowSettingsAttribution, recordLongTaskSample, SETTINGS_SLOW_OPEN_MS } = await import("../lib/settingsLoadTimeline");
const { drainFrontendLogRing } = await import("../lib/frontendLog");

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}
const attributionLines = () => drainFrontendLogRing().filter((line) => line.includes("settings slow attribution"));

console.log("\ntl 2040 settings slow-open auto-attribution");

// ⑥ 阈值与安装形态
ok(SETTINGS_SLOW_OPEN_MS === 2_000, "slow gate constant matches the taskbook threshold (2000ms)");
ok(observeInits.length === 1 && (observeInits[0] as { type?: string; buffered?: boolean }).type === "longtask"
  && (observeInits[0] as { buffered?: boolean }).buffered === true,
  "longtask observer installed with {type:'longtask', buffered:true} at module load");

// ── ① 排队饿：等待窗 11000ms，两条 longtask 共 7000ms 覆盖（63.6% ≥60%）──
epochOffsetMs = 0; perfOffsetMs = 0;
const tlStarved = beginSettingsLoadTimeline("prefetch", Date.now());
const firedEpoch = tlStarved.startedAt.epoch;
const p0 = tlStarved.startedAt.perfMs; // perf 轴是进程 uptime，样本起点相对它记
perfOffsetMs = 1000;
recordLongTaskSample(p0 + 200, 3500, "index-*.js:2:496745"); // 覆盖 p0+200 ~ p0+3700
perfOffsetMs = 4000;
recordLongTaskSample(p0 + 4000, 3500, "useTranscriptKernel hydrate"); // p0+4000 ~ p0+7500
epochOffsetMs = 11_000; perfOffsetMs = 11_000;
noteSettingsResponseArrived(tlStarved);
epochOffsetMs = 11_003; perfOffsetMs = 11_003;
noteSettingsDataReady(tlStarved);
epochOffsetMs = 11_020; perfOffsetMs = 11_020;
noteSettingsFirstPaint(tlStarved);
reportSlowSettingsAttribution(tlStarved, { dataReadyMs: 11_003 });
const starvedLines = attributionLines();
ok(starvedLines.length === 2, `queueStarved case emits timeline + longtasks lines (got ${starvedLines.length})`);
const timelineLine = starvedLines[0] ?? "";
ok(timelineLine.includes("phase=timeline"), "first line is the timeline phase");
ok(timelineLine.includes("dataReadyMs=11003"), "timeline line carries the dataReadyMs it was triggered on");
ok(timelineLine.includes("source=prefetch"), "timeline line carries the load source");
ok(timelineLine.includes("fired->resolved=11000ms"), "fired->resolved segment rendered");
ok(timelineLine.includes("resolved->ready=3ms"), "resolved->ready segment rendered");
ok(timelineLine.includes("ready->paint=17ms"), "ready->paint segment rendered");
ok(timelineLine.includes("verdictHint=queueStarved"), "coverage >=60% reads as queueStarved (排队饿)");
ok(timelineLine.includes('backendAnchor="desktop: settings view loaded"'), "backend anchor names the greppable Go log line");
ok(timelineLine.includes(`epochs fired=${firedEpoch}`) && timelineLine.includes("resolved=null") === false,
  "epochs carry absolute wall-clock values pairable with desktop.log timestamps");
const longtaskLine = starvedLines[1] ?? "";
ok(longtaskLine.includes("phase=longtasks count=2 totalMs=7000"), "longtasks line carries count and covered total");
ok(longtaskLine.includes("3500ms@+200ms(index-*.js:2:496745)") && longtaskLine.includes("3500ms@+4000ms(useTranscriptKernel hydrate)"),
  "top tasks carry duration @ offset-from-fire with attribution script");

// ── ② 后端慢：窗口内无 longtask（主线程闲着），paint 未回填 → pending ──
epochOffsetMs = 60_000; perfOffsetMs = 60_000;
const tlBackend = beginSettingsLoadTimeline("direct", Date.now());
epochOffsetMs = 71_000; perfOffsetMs = 71_000;
noteSettingsResponseArrived(tlBackend);
epochOffsetMs = 71_004; perfOffsetMs = 71_004;
noteSettingsDataReady(tlBackend);
reportSlowSettingsAttribution(tlBackend, { dataReadyMs: 71_004 });
const backendLines = attributionLines();
ok(backendLines.length === 2, `backendSlow case emits both lines (got ${backendLines.length})`);
ok((backendLines[0] ?? "").includes("verdictHint=backendSlow"), "empty longtask window reads as backendSlow (后端慢)");
ok((backendLines[0] ?? "").includes("source=direct") && (backendLines[0] ?? "").includes("ready->paint=pending"),
  "direct-path load marked, missing paint reported as pending (提交后渲染机会被饿的证据)");
ok((backendLines[1] ?? "").includes("phase=longtasks count=0"), "empty window explains itself (observer or genuinely idle)");

// ── ③ 覆盖率居中 → mixed ──
epochOffsetMs = 120_000; perfOffsetMs = 120_000;
const tlMixed = beginSettingsLoadTimeline("direct", Date.now());
recordLongTaskSample(tlMixed.startedAt.perfMs + 500, 5000, "mid.js"); // 5000/11000 = 45%
epochOffsetMs = 131_000; perfOffsetMs = 131_000;
noteSettingsResponseArrived(tlMixed);
epochOffsetMs = 131_002; perfOffsetMs = 131_002;
noteSettingsDataReady(tlMixed);
reportSlowSettingsAttribution(tlMixed, { dataReadyMs: 131_002 });
ok((attributionLines()[0] ?? "").includes("verdictHint=mixed"), "mid coverage reads as mixed (hint only, epochs decide)");

// ── ③b 无 resolve（请求悬死）→ unresolved，不炸 ──
epochOffsetMs = 200_000; perfOffsetMs = 200_000;
const tlUnresolved = beginSettingsLoadTimeline("direct", Date.now());
reportSlowSettingsAttribution(tlUnresolved, { dataReadyMs: 3_000 });
const unresolvedLine = attributionLines()[0] ?? "";
ok(unresolvedLine.includes("fired->resolved=nullms") && unresolvedLine.includes("verdictHint=unresolved"),
  "unresolved request composes a null-segment line instead of throwing");

// ── ④ 每条时间线只归因一次 ──
reportSlowSettingsAttribution(tlStarved, { dataReadyMs: 11_003 });
ok(attributionLines().length === 0, "second report on the same timeline is a no-op (retry/deferred-tick dedupe)");

// ── 打点开销可忽略：合成是纯同步读缓冲 + 两条 fire-and-forget 上报，无定时器/无观测面新增 ──
ok(reportCalls >= 8, "reports went through the desktop.log binding (fire-and-forget)");

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
console.log("PASS tl2040 c: slow open auto-attributes queueStarved vs backendSlow with segment timings, longtask top list, backend anchor epochs; single-shot; buffered observer");
