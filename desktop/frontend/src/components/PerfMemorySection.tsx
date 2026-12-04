import { useCallback, useEffect, useRef, useState } from "react";

import { app, type HeapBreakdownView, type PerfPoint, type PerfTimeSeriesView } from "../lib/bridge";
import { formatBytes, formatBytesInUnit, formatRatioPercent, pickBytesUnit } from "../lib/format";
import { useT } from "../lib/i18n";
import { SettingsOptions } from "./SettingsOptions";

if (import.meta.env?.MODE) void import("./PerfMemorySection.css");

type ApplyFn = (fn: () => Promise<unknown>) => Promise<boolean>;

const MB_BYTES = 1024 * 1024;

const WINDOWS = [
  { minutes: 60, labelKey: "settings.perfMonitor.window.1h" },
  { minutes: 360, labelKey: "settings.perfMonitor.window.6h" },
  { minutes: 1440, labelKey: "settings.perfMonitor.window.24h" },
  { minutes: 2880, labelKey: "settings.perfMonitor.window.48h" },
] as const;

// HeapCatKey mirrors the backend's five fixed bucket keys so the locale lookup
// stays a concrete union (the maps are strongly typed; a plain string would
// widen the template literal). The server always returns exactly these keys.
type HeapCatKey = "transcript" | "snapshot" | "sessionGraph" | "frontendCache" | "other";

// Five fixed palette slots, all existing theme tokens (check:theme-token safe).
const CATEGORY_COLORS: Record<string, string> = {
  transcript: "var(--accent)",
  snapshot: "var(--ok)",
  sessionGraph: "var(--warn)",
  frontendCache: "var(--danger)",
  other: "var(--fg-dim)",
};

function validMetricMb(value: unknown): number | null {
  return typeof value === "number" && Number.isFinite(value) && value > 0 ? value : null;
}

/** wsPolyline maps the series onto the 600x120 viewBox (min..max padded). */
function wsPolyline(points: number[], minOverride?: number, maxOverride?: number): string {
  if (points.length === 0) return "";
  const min = minOverride ?? Math.min(...points);
  const max = maxOverride ?? Math.max(...points);
  const span = max - min;
  const step = points.length > 1 ? 600 / (points.length - 1) : 0;
  return points
    .map((value, index) => {
      const x = (index * step).toFixed(1);
      const y = (span > 0 ? 114 - ((value - min) / span) * 108 : 60).toFixed(1);
      return `${x},${y}`;
    })
    .join(" ");
}

export interface MemorySeriesSegment {
  polyline: string;
  point?: { x: number; y: number };
}

export interface MemorySeriesSummary {
  hasData: boolean;
  latestMb: number | null;
  minMb: number | null;
  maxMb: number | null;
  segments: MemorySeriesSegment[];
}

export interface PerfMemoryChartModel {
  hasPlottableData: boolean;
  minMb: number;
  maxMb: number;
  ws: MemorySeriesSummary;
  heapInuse: MemorySeriesSummary;
  heapWsShare: string | null;
}

/**
 * Project a nullable metric series onto the 600x120 chart viewBox while
 * preserving true X-slot alignment across gaps (missing / non-positive /
 * non-finite values never pull the line down to zero).
 */
export function buildMemorySeriesSegments(
  values: (number | null)[],
  min: number,
  max: number,
): MemorySeriesSegment[] {
  const n = values.length;
  if (n === 0) return [];
  if (n >= 2 && values.every((v): v is number => v !== null)) {
    return [{ polyline: wsPolyline(values, min, max) }];
  }
  const span = max - min;
  const step = n > 1 ? 600 / (n - 1) : 0;
  const toX = (index: number) => (n > 1 ? index * step : 300);
  const toY = (value: number) => (span > 0 ? 114 - ((value - min) / span) * 108 : 60);

  const segments: MemorySeriesSegment[] = [];
  let run: { index: number; value: number }[] = [];
  const flushRun = () => {
    if (run.length >= 2) {
      segments.push({
        polyline: run
          .map(({ index, value }) => `${toX(index).toFixed(1)},${toY(value).toFixed(1)}`)
          .join(" "),
      });
    } else if (run.length === 1) {
      segments.push({
        polyline: "",
        point: {
          x: Number(toX(run[0].index).toFixed(1)),
          y: Number(toY(run[0].value).toFixed(1)),
        },
      });
    }
    run = [];
  };
  for (let i = 0; i < n; i += 1) {
    const v = values[i];
    if (v === null) flushRun();
    else run.push({ index: i, value: v });
  }
  flushRun();
  return segments;
}

function summarizeSeries(values: (number | null)[], min: number, max: number): MemorySeriesSummary {
  let latestMb: number | null = null;
  let minMb: number | null = null;
  let maxMb: number | null = null;
  for (let i = 0; i < values.length; i += 1) {
    const v = values[i];
    if (v === null) continue;
    latestMb = v;
    if (minMb === null || v < minMb) minMb = v;
    if (maxMb === null || v > maxMb) maxMb = v;
  }
  return {
    hasData: latestMb !== null,
    latestMb,
    minMb,
    maxMb,
    segments: latestMb !== null ? buildMemorySeriesSegments(values, min, max) : [],
  };
}

/**
 * Pure dual-series projection for WS + Go HeapInuse over `PerfTimeSeries` points
 * (tl1937): both curves share one Y-axis scale so WS vs HeapInuse comparison is
 * visually honest, while absent/zero metrics degrade cleanly without drawing
 * fake zero baselines.
 */
export function buildPerfMemoryChartModel(points: PerfPoint[]): PerfMemoryChartModel {
  const wsValues = points.map((point) => validMetricMb(point.workingSetMb));
  const heapValues = points.map((point) => validMetricMb(point.heapInuseMb));
  let minMb = Infinity;
  let maxMb = -Infinity;
  for (const v of wsValues) {
    if (v === null) continue;
    if (v < minMb) minMb = v;
    if (v > maxMb) maxMb = v;
  }
  for (const v of heapValues) {
    if (v === null) continue;
    if (v < minMb) minMb = v;
    if (v > maxMb) maxMb = v;
  }
  const hasPlottableData = Number.isFinite(minMb) && Number.isFinite(maxMb);
  const axisMin = hasPlottableData ? minMb : 0;
  const axisMax = hasPlottableData ? maxMb : 0;

  let latestPairWsMb: number | null = null;
  let latestPairHeapMb: number | null = null;
  for (let i = points.length - 1; i >= 0; i -= 1) {
    if (wsValues[i] !== null && heapValues[i] !== null) {
      latestPairWsMb = wsValues[i];
      latestPairHeapMb = heapValues[i];
      break;
    }
  }

  return {
    hasPlottableData,
    minMb: axisMin,
    maxMb: axisMax,
    ws: summarizeSeries(wsValues, axisMin, axisMax),
    heapInuse: summarizeSeries(heapValues, axisMin, axisMax),
    heapWsShare: formatRatioPercent(latestPairHeapMb, latestPairWsMb),
  };
}

/** pieArc describes one slice of the 120x120 pie (r=50, clockwise from 12 o'clock). */
function pieArc(startPercent: number, endPercent: number): string {
  const toXY = (percent: number) => {
    const angle = (percent / 100) * 2 * Math.PI - Math.PI / 2;
    return [60 + 50 * Math.cos(angle), 60 + 50 * Math.sin(angle)];
  };
  const [x1, y1] = toXY(startPercent);
  const [x2, y2] = toXY(endPercent);
  // Task 361: the SVG large-arc flag means ">half the circle", and our inputs
  // are PERCENT — half a circle is 50, not 0.5. The old 0.5 (ratio-era value)
  // flagged every slice ≥0.6% as a major arc, so tiny slices wrapped the long
  // way round and visually burst out of the pie (user capture 0929).
  const largeArc = endPercent - startPercent > 50 ? 1 : 0;
  return `M60,60 L${x1.toFixed(2)},${y1.toFixed(2)} A50,50 0 ${largeArc} 1 ${x2.toFixed(2)},${y2.toFixed(2)} Z`;
}

/**
 * PerfMemorySection is the task-338 / tl1937 memory observability block inside
 * the monitoring detail card: a dual-series WS + Go HeapInuse time series over
 * the existing perf samples (read-only, no sampling cost) and a heap pie
 * rendered right after the sample button runs, with the pprof file kept for
 * export.
 */
export function PerfMemorySection({
  busy,
  apply,
  loadPerfSeries,
}: {
  busy: boolean;
  apply: ApplyFn;
  /** Optional series loader override for tests; defaults to app.PerfTimeSeries. */
  loadPerfSeries?: (windowMinutes: number) => Promise<PerfTimeSeriesView>;
}) {
  const t = useT();
  const [windowMinutes, setWindowMinutes] = useState(60);
  const [series, setSeries] = useState<PerfTimeSeriesView | null>(null);
  const [seriesError, setSeriesError] = useState("");
  const [breakdown, setBreakdown] = useState<HeapBreakdownView | null>(null);
  const [exportPath, setExportPath] = useState("");
  const [heapError, setHeapError] = useState("");
  const seriesReqSeqRef = useRef(0);
  const mountedRef = useRef(false);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      seriesReqSeqRef.current += 1;
    };
  }, []);

  const loadSeries = useCallback(async (minutes: number) => {
    const seq = ++seriesReqSeqRef.current;
    setSeriesError("");
    try {
      const next = loadPerfSeries
        ? await loadPerfSeries(minutes)
        : await app.PerfTimeSeries(minutes);
      if (!mountedRef.current || seq !== seriesReqSeqRef.current) return;
      setSeries(next);
    } catch (err) {
      if (!mountedRef.current || seq !== seriesReqSeqRef.current) return;
      setSeries(null);
      setSeriesError(err instanceof Error ? err.message : String(err));
    }
  }, [loadPerfSeries]);

  useEffect(() => {
    void loadSeries(windowMinutes);
  }, [windowMinutes, loadSeries]);

  useEffect(() => {
    void (async () => {
      try {
        setExportPath(await app.HeapBreakdownPath());
      } catch {
        setExportPath("");
      }
    })();
  }, []);

  const sampleHeap = () =>
    void apply(async () => {
      setHeapError("");
      try {
        const view = await app.SampleHeapBreakdown();
        setBreakdown(view);
        setExportPath(view.path);
      } catch (err) {
        // A failed sample keeps the panel usable: show why instead of a blank pie.
        setBreakdown(null);
        setHeapError(String(err));
      }
    });

  const chartModel = buildPerfMemoryChartModel(series?.points ?? []);
  const wsMin = chartModel.minMb;
  const wsMax = chartModel.maxMb;
  const wsMaxBytes = wsMax * MB_BYTES;
  const wsMidBytes = ((wsMax + wsMin) / 2) * MB_BYTES;
  const wsMinBytes = wsMin * MB_BYTES;
  const wsUnit = pickBytesUnit(Math.max(wsMaxBytes, MB_BYTES));
  const wsMaxLabel = formatBytesInUnit(wsMaxBytes, wsUnit);
  const wsMidLabel = formatBytesInUnit(wsMidBytes, wsUnit);
  const wsMinLabel = formatBytesInUnit(wsMinBytes, wsUnit);
  const categories = (breakdown?.categories ?? []).filter((category) => category.bytes > 0);

  return (
    <div className="perf-memory-section">
      {/* --- WS + Go HeapInuse time series (read-only over existing samples) --- */}
      <div className="perf-memory-section__block">
        <div className="perf-memory-section__head">
          <span className="settings-field__hint-line">{t("settings.perfMonitor.chartTitle")}</span>
          <span className="perf-memory-section__actions">
            <SettingsOptions layout="field" className="set-seg perf-memory-section__windows">
              {WINDOWS.map((entry) => (
                <button
                  key={entry.minutes}
                  type="button"
                  className={`set-seg__btn${windowMinutes === entry.minutes ? " set-seg__btn--on" : ""}`}
                  disabled={busy}
                  onClick={() => setWindowMinutes(entry.minutes)}
                >
                  {t(entry.labelKey)}
                </button>
              ))}
            </SettingsOptions>
            <button type="button" className="btn btn--secondary btn--small" disabled={busy} onClick={() => void loadSeries(windowMinutes)}>
              {t("settings.perfMonitor.chartRefresh")}
            </button>
          </span>
        </div>
        {seriesError ? (
          <p className="settings-field__hint-line" role="alert" data-testid="perf-chart-error">
            {t("settings.perfMonitor.chartLoadFailed", { error: seriesError })}
          </p>
        ) : null}
        {!seriesError && series && !series.enabled ? (
          <p className="settings-field__hint-line">{t("settings.perfMonitor.chartSamplerOff")}</p>
        ) : null}
        {seriesError ? null : !series || !series.available || series.points.length === 0 ? (
          <p className="settings-field__hint-line" data-testid="perf-chart-empty">{t("settings.perfMonitor.chartNoSamples")}</p>
        ) : !chartModel.hasPlottableData ? (
          <p className="settings-field__hint-line" data-testid="perf-chart-no-valid-metrics">
            {t("settings.perfMonitor.chartNoValidMetrics")}
          </p>
        ) : (
          <>
            <div className="perf-memory-section__series-legend" data-testid="perf-series-legend">
              <span className="perf-memory-section__series-item" data-testid="perf-legend-ws">
                <span className="perf-memory-section__series-line perf-memory-section__series-line--ws" aria-hidden="true" />
                <span className="perf-memory-section__series-name">{t("settings.perfMonitor.seriesWs")}</span>
                <span className="perf-memory-section__series-value" data-testid="perf-legend-ws-value">
                  {chartModel.ws.latestMb !== null ? formatBytes(chartModel.ws.latestMb * MB_BYTES) : "—"}
                </span>
                {chartModel.ws.maxMb !== null ? (
                  <span className="perf-memory-section__series-peak">
                    {t("settings.perfMonitor.seriesPeak", { value: formatBytes(chartModel.ws.maxMb * MB_BYTES) })}
                  </span>
                ) : null}
              </span>
              <span className="perf-memory-section__series-item" data-testid="perf-legend-heap">
                <span className="perf-memory-section__series-line perf-memory-section__series-line--heap" aria-hidden="true" />
                <span className="perf-memory-section__series-name">{t("settings.perfMonitor.seriesHeapInuse")}</span>
                <span className="perf-memory-section__series-value" data-testid="perf-legend-heap-value">
                  {chartModel.heapInuse.latestMb !== null ? formatBytes(chartModel.heapInuse.latestMb * MB_BYTES) : "—"}
                </span>
                {chartModel.heapWsShare !== null ? (
                  <span className="perf-memory-section__series-share" data-testid="perf-legend-heap-share">
                    {t("settings.perfMonitor.seriesHeapShare", { percent: chartModel.heapWsShare })}
                  </span>
                ) : null}
                {chartModel.heapInuse.maxMb !== null ? (
                  <span className="perf-memory-section__series-peak">
                    {t("settings.perfMonitor.seriesPeak", { value: formatBytes(chartModel.heapInuse.maxMb * MB_BYTES) })}
                  </span>
                ) : null}
              </span>
            </div>
            <div className="perf-memory-section__chart-row">
              {/* Task 355: Y axis (max / mid / min) beside the curves, shared
                  across WS and Go HeapInuse so the two series compare honestly. */}
              <div className="perf-memory-section__yaxis" aria-hidden="true" data-testid="perf-chart-yaxis">
                <span>{wsMaxLabel}</span>
                <span>{wsMidLabel}</span>
                <span>{wsMinLabel}</span>
              </div>
              <svg className="perf-memory-section__chart" viewBox="0 0 600 120" preserveAspectRatio="none" role="img" aria-label={t("settings.perfMonitor.chartTitle")}>
                <line className="perf-memory-section__grid" x1="0" y1="6" x2="600" y2="6" vectorEffect="non-scaling-stroke" />
                <line className="perf-memory-section__grid" x1="0" y1="60" x2="600" y2="60" vectorEffect="non-scaling-stroke" />
                {chartModel.ws.segments.map((seg, idx) =>
                  seg.polyline ? (
                    <polyline
                      key={`ws-${idx}`}
                      data-series="ws"
                      points={seg.polyline}
                      fill="none"
                      stroke="var(--accent)"
                      strokeWidth={2}
                      vectorEffect="non-scaling-stroke"
                    />
                  ) : seg.point ? (
                    <circle
                      key={`ws-pt-${idx}`}
                      data-series="ws"
                      cx={seg.point.x}
                      cy={seg.point.y}
                      r={3}
                      fill="var(--accent)"
                    />
                  ) : null,
                )}
                {chartModel.heapInuse.segments.map((seg, idx) =>
                  seg.polyline ? (
                    <polyline
                      key={`heap-${idx}`}
                      data-series="heapInuse"
                      points={seg.polyline}
                      fill="none"
                      stroke="var(--ok)"
                      strokeWidth={2}
                      strokeDasharray="5 3"
                      vectorEffect="non-scaling-stroke"
                    />
                  ) : seg.point ? (
                    <circle
                      key={`heap-pt-${idx}`}
                      data-series="heapInuse"
                      cx={seg.point.x}
                      cy={seg.point.y}
                      r={3}
                      fill="var(--ok)"
                    />
                  ) : null,
                )}
              </svg>
            </div>
            <div className="perf-memory-section__axis">
              <span>{`max ${wsMaxLabel}`}</span>
              <span>{`${series.points.length} × ${series.intervalSeconds}s`}</span>
              <span>{`min ${wsMinLabel}`}</span>
            </div>
          </>
        )}
      </div>

      {/* --- Heap pie (sample → render, pprof kept for export) --- */}
      <div className="perf-memory-section__block">
        <div className="perf-memory-section__head">
          <span className="settings-field__hint-line">{t("settings.perfMonitor.heapPieTitle")}</span>
          <button type="button" className="btn btn--secondary btn--sm" disabled={busy} onClick={sampleHeap}>
            {t("settings.perfHeap.sampleAndChart")}
          </button>
        </div>
        {heapError ? (
          <p className="settings-field__hint-line" role="alert">
            {t("settings.perfHeap.sampleFailed", { error: heapError })}
          </p>
        ) : null}
        {breakdown && categories.length > 0 ? (
          <div className="perf-memory-section__pie-row">
            <svg className="perf-memory-section__pie" viewBox="0 0 120 120" width="120" height="120" preserveAspectRatio="xMidYMid meet" role="img" aria-label={t("settings.perfMonitor.heapPieTitle")}>
              {(() => {
                // Task 361: the sample's percent field rounds independently
                // (0.6+53.4+0.6+45.5 = 100.1 in the user's capture), so a raw
                // cumulative cursor overshoots 100 and the last slice never
                // closes. Normalize to the real total: slice angles then span
                // exactly 0..100 and the 12-o'clock seam meets precisely.
                const total = categories.reduce((sum, c) => sum + c.percent, 0) || 1;
                let cursor = 0;
                return categories.map((category, index) => {
                  const start = (cursor / total) * 100;
                  cursor += category.percent;
                  const end = index === categories.length - 1 ? 100 : (cursor / total) * 100;
                  return (
                    <path key={category.key} d={pieArc(start, end)} fill={CATEGORY_COLORS[category.key] ?? "var(--fg-dim)"} stroke="var(--bg-elev)" strokeWidth={1}>
                      <title>{`${category.name} ${category.percent.toFixed(1)}%`}</title>
                    </path>
                  );
                });
              })()}
            </svg>
            <ul className="perf-memory-section__legend">
              {categories.map((category) => (
                <li key={category.key} className="perf-memory-section__legend-row">
                  <span className="perf-memory-section__swatch" style={{ background: CATEGORY_COLORS[category.key] ?? "var(--fg-dim)" }} />
                  <span className="perf-memory-section__legend-name">
                    {t(`settings.perfHeap.cat.${category.key as HeapCatKey}`)}
                  </span>
                  <span className="perf-memory-section__legend-value">{`${category.percent.toFixed(1)}% · ${formatBytes(category.bytes)}`}</span>
                </li>
              ))}
            </ul>
          </div>
        ) : (
          <p className="settings-field__hint-line">{t("settings.perfHeap.noData")}</p>
        )}
        {exportPath ? (
          <p className="settings-field__hint-line perf-memory-section__export" title={exportPath}>
            {t("settings.perfHeap.exported", { path: exportPath })}
          </p>
        ) : null}
      </div>
    </div>
  );
}
