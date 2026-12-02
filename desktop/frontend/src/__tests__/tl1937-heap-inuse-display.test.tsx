// Run: npx tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl1937-heap-inuse-display.test.tsx
// tl1937 验收矩阵与破坏即红对偶用例：HeapInuseMB 指标呈现（PerfMemorySection 双曲线 + ResourcePanel Go 运行时格）
//   S1 双曲线正常态（WS + Go HeapInuse 同轴绘制、formatBytes / formatBytesInUnit、1 位小数占比、峰值）
//   S2 超 100% 换页态（HeapInuse > WS 时 Y 轴抬升不裁切、占比诚实 >100% 不硬截顶）
//   S3 破坏即红①：heapInuseMb 缺失/0/NaN/负数时绝不画 0 贴底假线、图例诚实显「—」、不显 0.0%
//   S4 破坏即红②：WS 缺失（非 Windows OSCounters=false）时退化为 HeapInuse 单曲线、Y 轴按堆定界不画死 0 线
//   S5 局部缺口分段 + 单有效点圆点标注
//   S6 破坏即红③：数据源断流（Promise reject）显 role="alert" 诚实报错；全无效点降级无有效读数且零 NaN 坐标
//   R2/R3 ResourcePanel 堆在用（HeapInuse）正常呈现 + 缺失/0 降级「—」
//   三语（en/zh/zh-TW）完备性 + 零 KiB/MiB/GiB + heapAlloc/heapInuse/heapSys 文案互异

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot } from "react-dom/client";

import {
  buildMemorySeriesSegments,
  buildPerfMemoryChartModel,
  PerfMemorySection,
} from "../components/PerfMemorySection";
import { ResourcePanel } from "../components/ResourcePanel";
import { app, type PerfPoint, type PerfTimeSeriesView, type ResourceSnapshotView } from "../lib/bridge";
import { formatRatioPercent } from "../lib/format";
import { LocaleProvider } from "../lib/i18n";
import { en } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";

let passed = 0;
let failed = 0;

function ok(condition: boolean, label: string) {
  if (condition) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

function eq<T>(actual: T, expected: T, label: string) {
  if (actual === expected) ok(true, label);
  else ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

const flush = () => new Promise<void>((resolve) => setTimeout(resolve, 0));

function installDom() {
  const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', {
    pretendToBeVisual: true,
    url: "http://localhost/",
  });
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.window = dom.window as unknown as Window & typeof globalThis;
  globalThis.document = dom.window.document;
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  globalThis.Node = dom.window.Node;
  globalThis.HTMLElement = dom.window.HTMLElement;
  globalThis.HTMLButtonElement = dom.window.HTMLButtonElement;
  globalThis.HTMLInputElement = dom.window.HTMLInputElement;
  globalThis.Event = dom.window.Event;
  globalThis.KeyboardEvent = dom.window.KeyboardEvent;
  globalThis.MouseEvent = dom.window.MouseEvent;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  Object.defineProperty(dom.window.HTMLElement.prototype, "attachEvent", { configurable: true, value: () => {} });
  Object.defineProperty(dom.window.HTMLElement.prototype, "detachEvent", { configurable: true, value: () => {} });
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: () => ({
      matches: true,
      media: "(prefers-reduced-motion: reduce)",
      onchange: null,
      addEventListener() {},
      removeEventListener() {},
      addListener() {},
      removeListener() {},
      dispatchEvent: () => false,
    }),
  });
  return dom;
}

function makePoint(overrides: Partial<PerfPoint> = {}): PerfPoint {
  return {
    ts: "2026-12-03T10:00:00Z",
    workingSetMb: 512,
    heapInuseMb: 256,
    goroutines: 40,
    handles: 400,
    cpuPercent: 5,
    eventsMb: 12,
    ...overrides,
  };
}

const noopApply = async (fn: () => Promise<unknown>) => {
  await fn();
  return true;
};

// ── 1. Pure ratio & dual-series model assertions ────────────────────────────
console.log("\ntl1937 ① formatRatioPercent & buildPerfMemoryChartModel");
{
  eq(formatRatioPercent(180, 256), "70.3%", "normal ratio renders with 1 decimal place");
  eq(formatRatioPercent(14573, 7637), "190.8%", "paging overrun (>100%) stays honest and unclamped");
  eq(formatRatioPercent(0, 256), null, "zero numerator returns null (never 0.0%)");
  eq(formatRatioPercent(180, 0), null, "zero denominator returns null (never Infinity%)");
  eq(formatRatioPercent(undefined, 256), null, "undefined numerator returns null");
  eq(formatRatioPercent(Number.NaN, 256), null, "NaN numerator returns null");
  eq(formatRatioPercent(-10, 256), null, "negative numerator returns null");

  // S1: dual series share one Y-axis
  const s1 = buildPerfMemoryChartModel([
    makePoint({ workingSetMb: 400, heapInuseMb: 200 }),
    makePoint({ workingSetMb: 600, heapInuseMb: 350 }),
    makePoint({ workingSetMb: 500, heapInuseMb: 300 }),
  ]);
  eq(s1.hasPlottableData, true, "S1 dual-series has plottable data");
  eq(s1.minMb, 200, "S1 shared Y min comes from HeapInuse minimum (200 MB)");
  eq(s1.maxMb, 600, "S1 shared Y max comes from WS maximum (600 MB)");
  eq(s1.ws.latestMb, 500, "S1 WS latest reading is last point");
  eq(s1.heapInuse.latestMb, 300, "S1 HeapInuse latest reading is last point");
  eq(s1.heapWsShare, "60.0%", "S1 HeapInuse/WS share uses latest paired sample (300/500)");
  eq(s1.ws.segments.length, 1, "S1 WS renders 1 continuous polyline");
  eq(s1.heapInuse.segments.length, 1, "S1 HeapInuse renders 1 continuous polyline");

  // S2: paging incident (2026-10-05: WS 7637 MB, HeapInuse 14573 MB)
  const s2 = buildPerfMemoryChartModel([
    makePoint({ workingSetMb: 4096, heapInuseMb: 6144 }),
    makePoint({ workingSetMb: 7637, heapInuseMb: 14573 }),
  ]);
  eq(s2.maxMb, 14573, "S2 shared Y max lifts to HeapInuse peak (14573 MB) so curve is not clipped");
  eq(s2.heapWsShare, "190.8%", "S2 HeapInuse/WS share honestly exceeds 100%");

  // S3 (破坏即红①): missing / zero / NaN / negative heapInuseMb
  const s3 = buildPerfMemoryChartModel([
    makePoint({ workingSetMb: 500, heapInuseMb: 0 }),
    makePoint({ workingSetMb: 600, heapInuseMb: Number.NaN }),
    makePoint({ workingSetMb: 550, heapInuseMb: -5 }),
  ]);
  eq(s3.hasPlottableData, true, "S3 WS-only series remains plottable");
  eq(s3.heapInuse.hasData, false, "S3 missing/invalid HeapInuse marks hasData=false");
  eq(s3.heapInuse.segments.length, 0, "S3 missing/invalid HeapInuse draws zero SVG segments");
  eq(s3.heapInuse.latestMb, null, "S3 missing/invalid HeapInuse latestMb is null");
  eq(s3.heapWsShare, null, "S3 missing HeapInuse emits null share (never 0.0%)");
  eq(s3.minMb, 500, "S3 Y-axis min stays at WS min (not pulled to 0)");

  // S4 (破坏即红②): non-Windows / OSCounters=false (WS all 0, HeapInuse valid)
  const s4 = buildPerfMemoryChartModel([
    makePoint({ workingSetMb: 0, heapInuseMb: 120 }),
    makePoint({ workingSetMb: 0, heapInuseMb: 180 }),
  ]);
  eq(s4.hasPlottableData, true, "S4 HeapInuse-only series remains plottable on non-Windows");
  eq(s4.ws.hasData, false, "S4 zero WS marks ws.hasData=false");
  eq(s4.ws.segments.length, 0, "S4 zero WS draws zero SVG segments");
  eq(s4.minMb, 120, "S4 Y-axis min scales to HeapInuse (120 MB, not 0)");
  eq(s4.maxMb, 180, "S4 Y-axis max scales to HeapInuse (180 MB)");
  eq(s4.heapWsShare, null, "S4 zero WS omits HeapInuse/WS share (never Infinity%)");

  // S5: partial gap splits polyline on real X slots; single point renders dot
  const gapSegments = buildMemorySeriesSegments([100, null, 200, 300], 100, 300);
  eq(gapSegments.length, 2, "S5 gap splits series into 2 segments (dot + polyline)");
  ok(gapSegments[0]?.point !== undefined && gapSegments[0].point.x === 0, "S5 isolated first point becomes single marker at x=0");
  ok(gapSegments[1]?.polyline.startsWith("400.0,") && gapSegments[1].polyline.includes("600.0,"), "S5 trailing segment keeps real X slots (400, 600)");
  const singleSeg = buildMemorySeriesSegments([150], 150, 150);
  eq(singleSeg.length, 1, "S5 single-sample window produces 1 marker");
  ok(singleSeg[0]?.point?.x === 300 && singleSeg[0]?.point?.y === 60, "S5 single-sample marker centers at (300, 60)");

  // S6: all metrics invalid
  const s6 = buildPerfMemoryChartModel([
    makePoint({ workingSetMb: 0, heapInuseMb: 0 }),
    makePoint({ workingSetMb: Number.NaN, heapInuseMb: -1 }),
  ]);
  eq(s6.hasPlottableData, false, "S6 all-zero/invalid points mark hasPlottableData=false");
  eq(s6.ws.segments.length + s6.heapInuse.segments.length, 0, "S6 draws zero SVG segments");
}

// ── 2. PerfMemorySection DOM rendering & break-is-red degradation ───────────
console.log("\ntl1937 ② PerfMemorySection DOM rendering + degradation");
{
  const origHeapBreakdownPath = app.HeapBreakdownPath;
  app.HeapBreakdownPath = async () => "";

  async function renderSection(loader: (minutes: number) => Promise<PerfTimeSeriesView>) {
    const dom = installDom();
    const rootEl = document.getElementById("root")!;
    const root = createRoot(rootEl);
    await act(async () => {
      root.render(
        <LocaleProvider>
          <PerfMemorySection busy={false} apply={noopApply} loadPerfSeries={loader} />
        </LocaleProvider>,
      );
      await flush();
    });
    return {
      dom,
      cleanup: async () => {
        await act(async () => {
          root.unmount();
        });
        dom.window.close();
      },
    };
  }

  // S1 + S2 combined: dual curve with GB auto-scaling and >100% honest share
  {
    const { cleanup } = await renderSection(async () => ({
      enabled: true,
      available: true,
      intervalSeconds: 5,
      points: [
        makePoint({ workingSetMb: 4096, heapInuseMb: 6144 }),
        makePoint({ workingSetMb: 7637, heapInuseMb: 14573 }),
      ],
    }));
    const wsLine = document.querySelector('polyline[data-series="ws"]');
    const heapLine = document.querySelector('polyline[data-series="heapInuse"]');
    ok(wsLine !== null, "DOM S1/S2 renders WS polyline");
    ok(heapLine !== null, "DOM S1/S2 renders Go HeapInuse polyline");
    eq(wsLine?.getAttribute("stroke"), "var(--accent)", "DOM WS polyline uses var(--accent)");
    eq(heapLine?.getAttribute("stroke"), "var(--ok)", "DOM HeapInuse polyline uses var(--ok)");
    eq(heapLine?.getAttribute("stroke-dasharray"), "5 3", "DOM HeapInuse polyline is dashed for visual differentiation");
    const yaxisText = document.querySelector('[data-testid="perf-chart-yaxis"]')?.textContent ?? "";
    ok(yaxisText.includes("14.2 GB") && yaxisText.includes("4.0 GB"), `DOM shared Y-axis auto-scales to GB (got: ${yaxisText})`);
    const wsVal = document.querySelector('[data-testid="perf-legend-ws-value"]')?.textContent ?? "";
    const heapVal = document.querySelector('[data-testid="perf-legend-heap-value"]')?.textContent ?? "";
    const shareText = document.querySelector('[data-testid="perf-legend-heap-share"]')?.textContent ?? "";
    eq(wsVal, "7.5 GB", "DOM WS legend formats latest value via formatBytes");
    eq(heapVal, "14.2 GB", "DOM HeapInuse legend formats latest value via formatBytes");
    ok(shareText.includes("190.8%"), `DOM share legend honestly renders >100% ratio (got: ${shareText})`);
    ok(!document.body.textContent?.includes("NaN") && !document.body.textContent?.includes("Infinity"), "DOM contains no NaN/Infinity");
    await cleanup();
  }

  // S3 (破坏即红① DOM): heapInuseMb absent/0 degrades cleanly without fake 0 curve
  {
    const { cleanup } = await renderSection(async () => ({
      enabled: true,
      available: true,
      intervalSeconds: 5,
      points: [
        makePoint({ workingSetMb: 200, heapInuseMb: 0 }),
        makePoint({ workingSetMb: 300, heapInuseMb: 0 }),
      ],
    }));
    ok(document.querySelector('polyline[data-series="ws"]') !== null, "DOM S3 keeps WS polyline");
    eq(document.querySelectorAll('[data-series="heapInuse"]').length, 0, "DOM S3 draws zero HeapInuse SVG elements when missing");
    eq(document.querySelector('[data-testid="perf-legend-heap-value"]')?.textContent, "—", "DOM S3 HeapInuse legend degrades to em-dash");
    eq(document.querySelector('[data-testid="perf-legend-heap-share"]'), null, "DOM S3 omits HeapInuse/WS share when HeapInuse absent");
    await cleanup();
  }

  // S4 (破坏即红② DOM): non-Windows WS=0 degrades to HeapInuse single curve
  {
    const { cleanup } = await renderSection(async () => ({
      enabled: true,
      available: true,
      intervalSeconds: 5,
      points: [
        makePoint({ workingSetMb: 0, heapInuseMb: 128 }),
        makePoint({ workingSetMb: 0, heapInuseMb: 256 }),
      ],
    }));
    eq(document.querySelectorAll('[data-series="ws"]').length, 0, "DOM S4 draws zero WS SVG elements when OS counters absent");
    ok(document.querySelector('polyline[data-series="heapInuse"]') !== null, "DOM S4 renders HeapInuse polyline");
    eq(document.querySelector('[data-testid="perf-legend-ws-value"]')?.textContent, "—", "DOM S4 WS legend degrades to em-dash");
    eq(document.querySelector('[data-testid="perf-legend-heap-value"]')?.textContent, "256 MB", "DOM S4 HeapInuse legend shows real reading");
    eq(document.querySelector('[data-testid="perf-legend-heap-share"]'), null, "DOM S4 omits share when WS absent");
    const yaxisText = document.querySelector('[data-testid="perf-chart-yaxis"]')?.textContent ?? "";
    ok(yaxisText.includes("256.0 MB") && yaxisText.includes("128.0 MB"), `DOM S4 Y-axis scales to HeapInuse bounds (got: ${yaxisText})`);
    await cleanup();
  }

  // S6a (破坏即红③ DOM): data source disconnects / rejects
  {
    const { cleanup } = await renderSection(async () => {
      throw new Error("bridge disconnected");
    });
    const alert = document.querySelector('[data-testid="perf-chart-error"]');
    ok(alert !== null && alert.getAttribute("role") === "alert", "DOM S6a shows role=alert error banner on data source failure");
    ok(alert?.textContent?.includes("bridge disconnected") === true, "DOM S6a surfaces rejection reason");
    eq(document.querySelector('[data-testid="perf-chart-empty"]'), null, "DOM S6a does not falsely show no-samples hint on disconnect");
    eq(document.querySelector(".perf-memory-section__chart"), null, "DOM S6a renders no chart SVG on disconnect");
    await cleanup();
  }

  // S6b (破坏即红③ DOM): available=true but all metrics 0/NaN
  {
    const { cleanup } = await renderSection(async () => ({
      enabled: true,
      available: true,
      intervalSeconds: 5,
      points: [
        makePoint({ workingSetMb: 0, heapInuseMb: 0 }),
        makePoint({ workingSetMb: Number.NaN, heapInuseMb: 0 }),
      ],
    }));
    ok(document.querySelector('[data-testid="perf-chart-no-valid-metrics"]') !== null, "DOM S6b shows honest no-valid-metrics degradation");
    eq(document.querySelector(".perf-memory-section__chart"), null, "DOM S6b skips broken SVG rendering");
    await cleanup();
  }

  // Generation fence: slow 1h load superseded by 6h switch never overwrites newer window
  {
    const resolvers: Record<number, (v: PerfTimeSeriesView) => void> = {};
    const { cleanup } = await renderSection(
      (minutes) =>
        new Promise<PerfTimeSeriesView>((resolve) => {
          resolvers[minutes] = resolve;
        }),
    );
    const buttons = [...document.querySelectorAll<HTMLButtonElement>(".perf-memory-section__windows button")];
    ok(buttons.length === 4, "window selector renders 4 steps");
    await act(async () => {
      buttons[1]?.click(); // switch to 6h (360)
      await flush();
    });
    await act(async () => {
      resolvers[360]?.({
        enabled: true,
        available: true,
        intervalSeconds: 5,
        points: [
          makePoint({ workingSetMb: 800, heapInuseMb: 400 }),
          makePoint({ workingSetMb: 900, heapInuseMb: 450 }),
        ],
      });
      await flush();
    });
    eq(document.querySelector('[data-testid="perf-legend-heap-value"]')?.textContent, "450 MB", "newer 6h response renders 450 MB");
    await act(async () => {
      // Stale 1h response resolves AFTER 6h already painted
      resolvers[60]?.({
        enabled: true,
        available: true,
        intervalSeconds: 5,
        points: [
          makePoint({ workingSetMb: 100, heapInuseMb: 50 }),
          makePoint({ workingSetMb: 120, heapInuseMb: 60 }),
        ],
      });
      await flush();
    });
    eq(document.querySelector('[data-testid="perf-legend-heap-value"]')?.textContent, "450 MB", "stale 1h response is fenced out and never overwrites 6h state");
    await cleanup();
  }

  app.HeapBreakdownPath = origHeapBreakdownPath;
}

// ── 3. ResourcePanel Go runtime HeapInuse stat item ─────────────────────────
console.log("\ntl1937 ③ ResourcePanel Go runtime HeapInuse + degradation");
{
  const MB = 1024 * 1024;
  const GB = 1024 * 1024 * 1024;

  async function renderResource(frame: ResourceSnapshotView) {
    const dom = installDom();
    const rootEl = document.getElementById("root")!;
    const root = createRoot(rootEl);
    await act(async () => {
      root.render(
        <LocaleProvider>
          <ResourcePanel open onClose={() => {}} load={() => Promise.resolve(frame)} />
        </LocaleProvider>,
      );
      await flush();
    });
    return {
      cleanup: async () => {
        await act(async () => {
          root.unmount();
        });
        dom.window.close();
      },
    };
  }

  // R2: HeapInuseBytes populated -> formatted via formatBytes + HeapSys ratio in title
  {
    const { cleanup } = await renderResource({
      ts: "2026-12-03T10:00:00Z",
      uptimeSeconds: 120,
      memoryMetric: "ws",
      main: { name: "reasonix.exe", pid: 100, memoryBytes: 300 * MB, uptimeSeconds: 120, kind: "main", measured: true },
      children: [],
      runtime: {
        heapAllocBytes: 120 * MB,
        heapInuseBytes: 180 * MB,
        heapSysBytes: 256 * MB,
        heapObjects: 1000,
        sysBytes: 320 * MB,
        goroutines: 42,
        numGC: 8,
        lastGCPauseMs: 0.4,
      },
      system: { totalBytes: 16 * GB, availableBytes: 8 * GB, available: true },
      subagents: [],
    });
    const item = document.querySelector('[data-testid="res-runtime-heap-inuse"]');
    ok(item !== null, "R2 ResourcePanel renders res-runtime-heap-inuse stat item");
    ok(item?.textContent?.includes("180 MB") === true, `R2 HeapInuse formats via formatBytes (got: ${item?.textContent})`);
    ok(item?.getAttribute("title")?.includes("70.3%") === true, `R2 HeapInuse title carries 1-decimal HeapInuse/HeapSys share (got: ${item?.getAttribute("title")})`);
    await cleanup();
  }

  // R3 (破坏即红④): missing / undefined heapInuseBytes degrades honestly to "—"
  {
    const { cleanup } = await renderResource({
      ts: "2026-12-03T10:00:00Z",
      uptimeSeconds: 120,
      memoryMetric: "ws",
      main: { name: "reasonix.exe", pid: 100, memoryBytes: 300 * MB, uptimeSeconds: 120, kind: "main", measured: true },
      children: [],
      runtime: {
        heapAllocBytes: 120 * MB,
        heapSysBytes: 256 * MB,
        heapObjects: 1000,
        sysBytes: 320 * MB,
        goroutines: 42,
        numGC: 8,
        lastGCPauseMs: 0.4,
      },
      system: { totalBytes: 16 * GB, availableBytes: 8 * GB, available: true },
      subagents: [],
    });
    const item = document.querySelector('[data-testid="res-runtime-heap-inuse"]');
    const val = item?.querySelector(".res-panel__stat-value")?.textContent;
    eq(val, "—", "R3 missing heapInuseBytes degrades honestly to em-dash (never 0 B)");
    ok(!item?.getAttribute("title")?.includes("%"), `R3 missing heapInuseBytes omits percentage in title (got: ${item?.getAttribute("title")})`);
    await cleanup();
  }
}

// ── 4. Trilingual completeness & terminology hygiene ────────────────────────
console.log("\ntl1937 ④ trilingual locales & terminology");
{
  const newKeys = [
    "settings.perfMonitor.chartTitle",
    "settings.perfMonitor.chartLoadFailed",
    "settings.perfMonitor.chartNoValidMetrics",
    "settings.perfMonitor.seriesWs",
    "settings.perfMonitor.seriesHeapInuse",
    "settings.perfMonitor.seriesPeak",
    "settings.perfMonitor.seriesHeapShare",
    "resourcePanel.runtime.heapInuse",
    "resourcePanel.runtime.heapInuseTitle",
    "resourcePanel.runtime.heapInuseTooltip",
  ] as const;

  for (const [name, dict] of [["en", en], ["zh", zh], ["zh-TW", zhTW]] as const) {
    for (const key of newKeys) {
      const value = String(dict[key] ?? "");
      ok(value.trim().length > 0, `locale ${name} defines ${key}`);
      ok(!/\b(?:KiB|MiB|GiB)\b/.test(value), `locale ${name} ${key} contains zero IEC KiB/MiB/GiB`);
    }
    // heapAlloc, heapInuse, heapSys labels must be mutually distinct in every language
    const labels = new Set([
      dict["resourcePanel.runtime.heapAlloc"],
      dict["resourcePanel.runtime.heapInuse"],
      dict["resourcePanel.runtime.heapSys"],
    ]);
    eq(labels.size, 3, `locale ${name} distinguishes heapAlloc / heapInuse / heapSys with 3 distinct labels`);
  }
}

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
