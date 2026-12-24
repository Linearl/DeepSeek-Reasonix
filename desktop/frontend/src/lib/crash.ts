// Last-resort crash surface: a React render error with no boundary unmounts the
// whole tree (blank window), and global errors/rejections leave no trace either.

import { addBreadcrumb, dumpBreadcrumbs, snapshotActivity, snapshotBreadcrumbs, type ActivityEntry, type Breadcrumb } from "./breadcrumbs";
import { writeClipboardText } from "./clipboard";
import { app, installStreamActivityTap } from "./bridge";
import { formatBytes } from "./format";
import { t } from "./i18n";
import { sessionPipelineDiagnostics, type SessionPipelineDiagnostics } from "./sessionDiagnostics";
import { isWailsRuntimeOnlyCrashEvent } from "./wailsRuntimeCrash";
import { buildCrashIssueSkeleton } from "./crashIssue";
import { FORK_ISSUES_URL } from "./forkLinks";
import { recordNotification } from "./notifyArchive";
import { isNotifyKindEnabled } from "./notifyDisplayPrefs";
// 任务 910：性能/卡顿/崩溃入口三面共用的 .rt-notice 骨架挂载器。
import { rtNoticeCollapseToggle, rtNoticeHead, rtNoticeHost, rtNoticeMount } from "./rtNotice";
import type { CrashAnalysisAvailabilityReport } from "./types";
declare const __BUILD_COMMIT__: string;
declare const __BUILD_CHANNEL__: string;

export type CrashKind = "crash" | "exception" | "feedback" | "performance" | "bot";

export type PerformanceSnapshot = {
  reason: string;
  uptimeMs: number;
  visibility: string;
  focused: boolean;
  online: boolean;
  hardwareConcurrency: number;
  deviceMemoryGb?: number;
  jsHeap?: {
    usedMb: number;
    totalMb: number;
    limitMb: number;
    usagePercent?: number;
  };
  eventLoopLag?: {
    currentMs: number;
    maxMs: number;
    avgMs: number;
    samples: number;
  };
  longTasks?: {
    count: number;
    totalMs: number;
    maxMs: number;
    recent: { startMs: number; durationMs: number; attribution?: string }[];
  };
  longTaskFrames?: { label: string; samples: number }[];
  // tl1417 (issue #82 gap 1): the max-duration window gets its own frame bucket so
  // a 16s stall is not blended with the six 100ms tasks around it. Additive: the
  // merged longTaskFrames above keeps its meaning for every existing consumer.
  longTaskMaxFrames?: LongTaskMaxProfile;
  // tl1417: honest sampling density. Chromium coerces the nominal 10ms interval
  // (16ms on the API, ~30ms measured on Windows) and a buffer that fills mid-task
  // stops sampling silently — the reader must see how much of the window was
  // actually covered instead of assuming 10ms precision.
  profilerSampling?: ProfilerSamplingSummary;
  // tl1417 (issue #82 gap 2): what the app was doing right before the trigger —
  // bridge method names, stream event kinds and DOM event types with uptime
  // stamps, coalesced. Never arguments, payloads or content (breadcrumbs.ts).
  recentActivity?: ActivityEntry[];
  connection?: {
    effectiveType?: string;
    downlinkMbps?: number;
    rttMs?: number;
    saveData?: boolean;
  };
  // Session-switch/history pipeline diagnostics (Phase F): last activation
  // timings, last HistorySlice page stats with index hit/miss, virtual mounted
  // rows, markdown worker counters, transcript cache weights. All optional —
  // absent before the first switch/page or when a provider never registered.
  sessionPipeline?: SessionPipelineDiagnostics;
};

export type CrashPayload = {
  schemaVersion: 2;
  source: "frontend" | "frontend.react" | "frontend.global" | "frontend.performance" | "frontend.hang" | "frontend.mock" | "bot.runtime";
  kind: CrashKind;
  label: string;
  message: string;
  errorType: string;
  errorMessage: string;
  stack?: string;
  componentStack?: string;
  topFrame?: string;
  // Optional, non-display grouping context for otherwise opaque WebView errors.
  // It is deliberately restricted to build/view/breadcrumb categories and never
  // contains breadcrumb messages, tab IDs, paths, or user content.
  fingerprintHint?: string;
  // Task 642: lab-simulated reports only. The flag travels the whole real
  // pipeline (own channel / pending queue / issue skeleton / analysis
  // instruction) so the receiving end can tell the drill from a real failure.
  testMock?: boolean;
  buildCommit: string;
  channel: string;
  language: string;
  view: string;
  breadcrumbs: Breadcrumb[];
  occurredAt: string;
};

type NormalizedError = {
  errorType: string;
  errorMessage: string;
  stack?: string;
};

type LongTaskSample = {
  startMs: number;
  durationMs: number;
  attribution?: string;
};

// WICG JS Self-Profiling API (https://wicg.github.io/js-self-profiling/), available
// in Chromium WebViews when the document is served with `Document-Policy: js-profiling`.
export type ProfilerTrace = {
  resources?: string[];
  frames?: { name?: string; resourceId?: number; line?: number; column?: number }[];
  stacks?: { frameId: number; parentId?: number }[];
  samples?: { timestamp: number; stackId?: number }[];
};

type ProfilerLike = {
  stop(): Promise<ProfilerTrace>;
  addEventListener?: (type: string, listener: () => void) => void;
};

type ProfilerConstructor = new (options: { sampleInterval: number; maxBufferSize: number }) => ProfilerLike;

export type LongTaskFrame = { label: string; samples: number };

// tl1417: self-time frames of the single longest window, with the slice of that
// window the sampler actually covered (offsets from the task start). A 16587ms
// task "sampled 0ms..310ms" says the buffer filled 0.3s in — the frames describe
// the opening of the stall, not the whole of it.
export type LongTaskMaxProfile = {
  startMs: number;
  durationMs: number;
  samples: number;
  sampledFromMs?: number;
  sampledToMs?: number;
  frames: LongTaskFrame[];
};

export type ProfilerSamplingSummary = {
  nominalIntervalMs: number;
  // Median gap between consecutive samples in the collected traces — the real
  // cadence (≈30ms on Windows), not the configured one.
  medianGapMs?: number;
  traces: number;
  samples: number;
  firstMs?: number;
  lastMs?: number;
  inWindow: number;
};

export type LongTaskProfileSummary = {
  frames: LongTaskFrame[];
  maxTask?: LongTaskMaxProfile;
  sampling: ProfilerSamplingSummary;
};

type BrowserPerformanceMemory = {
  usedJSHeapSize?: number;
  totalJSHeapSize?: number;
  jsHeapSizeLimit?: number;
};

type BrowserNavigator = Navigator & {
  deviceMemory?: number;
  connection?: {
    effectiveType?: string;
    downlink?: number;
    rtt?: number;
    saveData?: boolean;
  };
};

const LONG_TASK_WINDOW_MS = 60_000;
const LONG_TASK_PROMPT_MS = 800;
// Streaming renders routinely accumulate ~1.5s of 70-240ms tasks per minute without
// user-visible jank, so the cumulative prompt only fires past half of that budget spent blocked.
const LONG_TASK_TOTAL_PROMPT_MS = 3_000;
const EVENT_LOOP_LAG_PROMPT_MS = 1_200;
const EVENT_LOOP_LAG_CONSECUTIVE_SAMPLES = 2;
const STARTUP_GRACE_MS = 15_000;
const PROMPT_COOLDOWN_MS = 10 * 60_000;
const MAX_LAG_SAMPLES = 60;
const VISIBILITY_RESUME_GRACE_MS = 5_000;

const longTasks: LongTaskSample[] = [];
const lagSamples: number[] = [];
let performanceMonitorInstalled = false;
let lastPerformancePromptAt = 0;

// Rolling self-profiling sampler (Chromium WebViews only; requires the asset server
// to send `Document-Policy: js-profiling`, see jsProfilingMiddleware on the Go side).
//
// tl1417 (issue #82, bench/profiler-density.mjs on Chromium 147/Windows): the
// nominal 10ms is NOT the cadence the trace carries. Chromium coerces it to 16ms
// (the Profiler's sampleInterval attribute reads 16) and the Windows timer
// granularity stretches the real gap to ~30ms, idle time is sampled too (stackless
// samples still take buffer slots), so the 6000-slot buffer fills every ~3 minutes
// regardless of load. A full buffer stops sampling SILENTLY, and when it fills in
// the middle of a long task the samplebufferfull event — queued behind the stall —
// runs before the longtask observer callback: the rollover below threw the full
// trace away and the report collected a fresh, empty profiler (0 in-window
// samples, measured). That is how a 20s stall came back with 24 samples.
//
// Fix: roll the profiler over on a timer instead of on buffer-full. A timer
// callback only runs when the main thread is free, so by construction it never
// lands inside a long task; the buffer (6000 × 16ms = 96s at the API interval)
// comfortably holds one 45s period plus the longest stall that may start at its
// end. The previous period's trace is kept (one trace, bounded) so a report still
// attributes tasks that happened before the last rollover — two periods cover the
// 60s long-task window. samplebufferfull stays as the backstop for stalls longer
// than the remaining room; it now keeps the full trace too instead of dropping it.
const PROFILER_SAMPLE_INTERVAL_MS = 10;
const PROFILER_MAX_BUFFER_SAMPLES = LONG_TASK_WINDOW_MS / PROFILER_SAMPLE_INTERVAL_MS;
const PROFILER_ROLLOVER_MS = 45_000;
let activeProfiler: ProfilerLike | null = null;
// Trace of the previous rollover period (or of the profiler a backstop rollover
// just stopped). A promise because stop() resolves off-thread and the next
// report can arrive one task later.
let previousTrace: Promise<ProfilerTrace | null> | null = null;
// tl1417: the stop() a collect is currently awaiting. After every big stall two
// triggers arrive back to back — the overdue 1s lag tick and the longtask
// observer callback — and whichever came second used to find activeProfiler
// null and report with no frames at all (issue #37's contention, one pair
// left). The second trigger now re-aggregates the same traces for its own
// windows instead of giving up.
let inFlightTraces: Promise<ProfilerTrace[] | null> | null = null;

/** True when a report can still obtain frames: a live profiler, or a collect
 * in flight whose traces the report can share. */
function longTaskProfileAvailable(): boolean {
  return activeProfiler !== null || inFlightTraces !== null;
}

function startLongTaskProfiler(): void {
  const ProfilerCtor = (globalThis as { Profiler?: ProfilerConstructor }).Profiler;
  if (!ProfilerCtor) return;
  try {
    const profiler = new ProfilerCtor({
      sampleInterval: PROFILER_SAMPLE_INTERVAL_MS,
      maxBufferSize: PROFILER_MAX_BUFFER_SAMPLES,
    });
    // Backstop only (see the timer rollover above): a full buffer has already
    // stopped sampling, so roll over — but keep the trace, it holds the opening
    // of whatever stall filled it.
    profiler.addEventListener?.("samplebufferfull", () => {
      if (activeProfiler !== profiler) return;
      rolloverLongTaskProfiler();
    });
    activeProfiler = profiler;
  } catch {
    // Document policy missing or the API is disabled in this WebView.
    activeProfiler = null;
  }
}

function rolloverLongTaskProfiler(): void {
  const profiler = activeProfiler;
  activeProfiler = null;
  if (profiler) previousTrace = profiler.stop().catch(() => null);
  startLongTaskProfiler();
}

async function collectLongTaskFrames(
  windows: { startMs: number; durationMs: number }[],
): Promise<LongTaskProfileSummary | null> {
  const profiler = activeProfiler;
  if (!profiler) {
    // A sibling trigger is already stopping the profiler: share its traces.
    const shared = inFlightTraces ? await inFlightTraces : null;
    return shared ? aggregateLongTaskProfiles(shared, windows) : null;
  }
  activeProfiler = null;
  const previous = previousTrace;
  previousTrace = null;
  const collecting = (async (): Promise<ProfilerTrace[] | null> => {
    try {
      const [current, prior] = await Promise.all([profiler.stop(), previous ?? Promise.resolve(null)]);
      // The current trace becomes the "previous" of the restarted profiler so a
      // second trigger moments later (lag after long task) still sees these windows.
      previousTrace = Promise.resolve(current);
      const traces: ProfilerTrace[] = [];
      if (prior) traces.push(prior);
      traces.push(current);
      return traces;
    } catch {
      return null;
    } finally {
      startLongTaskProfiler();
    }
  })();
  inFlightTraces = collecting;
  try {
    const traces = await collecting;
    return traces ? aggregateLongTaskProfiles(traces, windows) : null;
  } finally {
    if (inFlightTraces === collecting) inFlightTraces = null;
  }
}

const PERF_REPORTED_STORAGE_KEY = "reasonix:perf-reported";

// Idempotent per pressure label: once a category is reported (persisted per build) or
// dismissed (session only), stop re-surfacing it so a steady slowdown can't spam prompts.
const dismissedPerfLabels = new Set<string>();
let reportedPerfLabels: Set<string> | null = null;

function currentBuildCommit(): string {
  return typeof __BUILD_COMMIT__ === "string" ? __BUILD_COMMIT__ : "dev";
}

export function parseReportedPerf(raw: string | null, build: string): Set<string> {
  if (!raw) return new Set();
  try {
    const parsed = JSON.parse(raw) as { build?: string; labels?: unknown };
    if (parsed.build !== build || !Array.isArray(parsed.labels)) return new Set();
    return new Set(parsed.labels.filter((label): label is string => typeof label === "string"));
  } catch {
    return new Set();
  }
}

export function serializeReportedPerf(labels: ReadonlySet<string>, build: string): string {
  return JSON.stringify({ build, labels: [...labels] });
}

function getReportedPerfLabels(): Set<string> {
  if (reportedPerfLabels) return reportedPerfLabels;
  let raw: string | null = null;
  try {
    raw = typeof localStorage !== "undefined" ? localStorage.getItem(PERF_REPORTED_STORAGE_KEY) : null;
  } catch {
    raw = null;
  }
  reportedPerfLabels = parseReportedPerf(raw, currentBuildCommit());
  return reportedPerfLabels;
}

function markPerfReported(label: string): void {
  const set = getReportedPerfLabels();
  if (set.has(label)) return;
  set.add(label);
  try {
    if (typeof localStorage !== "undefined") {
      localStorage.setItem(PERF_REPORTED_STORAGE_KEY, serializeReportedPerf(set, currentBuildCommit()));
    }
  } catch {
    // localStorage can throw (private mode / quota); the session-level set still dedups.
  }
}

function clip(s: string, n: number): string {
  return s.length > n ? s.slice(0, n) : s;
}

function safeStringify(value: unknown): string {
  try {
    return JSON.stringify(value);
  } catch {
    return String(value);
  }
}

export function normalizeCrashError(err: unknown): NormalizedError {
  if (err instanceof Error) {
    return {
      errorType: err.name || "Error",
      errorMessage: err.message || String(err),
      stack: err.stack,
    };
  }
  if (typeof err === "string") {
    return { errorType: "string", errorMessage: err };
  }
  if (err && typeof err === "object") {
    const obj = err as { name?: unknown; message?: unknown; stack?: unknown; constructor?: { name?: string } };
    const errorType = typeof obj.name === "string" && obj.name ? obj.name : obj.constructor?.name || "object";
    const errorMessage =
      typeof obj.message === "string" && obj.message ? obj.message : clip(safeStringify(err), 1000);
    return {
      errorType,
      errorMessage,
      stack: typeof obj.stack === "string" ? obj.stack : undefined,
    };
  }
  return { errorType: typeof err, errorMessage: String(err) };
}

export function topFrameFromStack(stack?: string): string {
  if (!stack) return "";
  const lines = stack
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean);
  return lines.find((l) => /\b(src|assets|wails|frontend)\b|\.tsx?:|\.jsx?:/.test(l)) ?? lines[1] ?? lines[0] ?? "";
}

function currentView(): string {
  if (typeof window === "undefined") return "";
  const { protocol, host, pathname, hash } = window.location;
  const safeHash = hash && hash.length < 80 ? hash : "";
  return clip(`${protocol}//${host}${pathname}${safeHash}`, 180);
}

function kindForLabel(label: string): CrashKind {
  return label === "unhandledrejection" ? "exception" : "crash";
}

function sourceForLabel(label: string): CrashPayload["source"] {
  if (label === "react") return "frontend.react";
  if (label === "window.error" || label === "unhandledrejection") return "frontend.global";
  return "frontend";
}

function formatText(label: string, normalized: NormalizedError, extra?: string): string {
  const detail = normalized.stack || normalized.errorMessage;
  const crumbs = dumpBreadcrumbs();
  const buildCommit = typeof __BUILD_COMMIT__ === "string" ? __BUILD_COMMIT__ : "dev";
  return [`[${label}]`, detail, extra?.trim(), crumbs && `--- breadcrumbs ---\n${crumbs}`, `build ${buildCommit}`]
    .filter(Boolean)
    .join("\n\n");
}

function fmtNumber(n: number, digits = 0): string {
  return Number.isFinite(n) ? n.toFixed(digits) : "0";
}

function fmtBytesFromMb(mb: number): string {
  return formatBytes(mb * 1024 * 1024, { zeroLabel: "0 B" });
}

function readHeapSnapshot(): PerformanceSnapshot["jsHeap"] | undefined {
  if (typeof performance === "undefined") return undefined;
  const memory = (performance as Performance & { memory?: BrowserPerformanceMemory }).memory;
  if (!memory?.usedJSHeapSize || !memory.totalJSHeapSize || !memory.jsHeapSizeLimit) return undefined;
  const usedMb = memory.usedJSHeapSize / 1024 / 1024;
  const totalMb = memory.totalJSHeapSize / 1024 / 1024;
  const limitMb = memory.jsHeapSizeLimit / 1024 / 1024;
  return {
    usedMb,
    totalMb,
    limitMb,
    usagePercent: limitMb > 0 ? (usedMb / limitMb) * 100 : undefined,
  };
}

function pruneLongTasks(now = performance.now()): void {
  while (longTasks.length && now - longTasks[0].startMs > LONG_TASK_WINDOW_MS) longTasks.shift();
}

function longTaskSummary(now = performance.now()): PerformanceSnapshot["longTasks"] {
  pruneLongTasks(now);
  if (!longTasks.length) return undefined;
  const totalMs = longTasks.reduce((sum, t) => sum + t.durationMs, 0);
  const maxMs = Math.max(...longTasks.map((t) => t.durationMs));
  return {
    count: longTasks.length,
    totalMs,
    maxMs,
    recent: longTasks.slice(-5),
  };
}

function eventLoopLagSummary(currentMs = 0): PerformanceSnapshot["eventLoopLag"] {
  const samples = lagSamples.filter((n) => n > 0);
  if (!samples.length && currentMs <= 0) return undefined;
  const all = currentMs > 0 ? [...samples, currentMs] : samples;
  const total = all.reduce((sum, n) => sum + n, 0);
  return {
    currentMs,
    maxMs: Math.max(...all),
    avgMs: total / all.length,
    samples: all.length,
  };
}

function networkSnapshot(): PerformanceSnapshot["connection"] {
  if (typeof navigator === "undefined") return undefined;
  const connection = (navigator as BrowserNavigator).connection;
  if (!connection) return undefined;
  return {
    effectiveType: connection.effectiveType,
    downlinkMbps: connection.downlink,
    rttMs: connection.rtt,
    saveData: connection.saveData,
  };
}

function performanceSnapshot(reason: string, currentLagMs = 0): PerformanceSnapshot {
  const nav = typeof navigator === "undefined" ? undefined : (navigator as BrowserNavigator);
  const doc = typeof document === "undefined" ? undefined : document;
  const pipeline = sessionPipelineDiagnostics();
  const recentActivity = snapshotActivity();
  return {
    reason,
    uptimeMs: typeof performance !== "undefined" ? performance.now() : 0,
    visibility: doc?.visibilityState ?? "",
    focused: doc?.hasFocus?.() ?? false,
    online: nav?.onLine ?? true,
    hardwareConcurrency: nav?.hardwareConcurrency ?? 0,
    deviceMemoryGb: nav?.deviceMemory,
    jsHeap: readHeapSnapshot(),
    eventLoopLag: eventLoopLagSummary(currentLagMs),
    longTasks: typeof performance !== "undefined" ? longTaskSummary() : undefined,
    connection: networkSnapshot(),
    sessionPipeline: Object.keys(pipeline).length > 0 ? pipeline : undefined,
    recentActivity: recentActivity.length > 0 ? recentActivity : undefined,
  };
}

export function formatPerformanceContext(snapshot: PerformanceSnapshot): string {
  const lines = [
    `reason: ${snapshot.reason}`,
    `uptime: ${fmtNumber(snapshot.uptimeMs / 1000, 1)}s`,
    `visibility: ${snapshot.visibility || "unknown"}`,
    `focused: ${snapshot.focused ? "true" : "false"}`,
    `online: ${snapshot.online ? "true" : "false"}`,
    `hardware concurrency: ${snapshot.hardwareConcurrency || "unknown"}`,
  ];
  if (snapshot.deviceMemoryGb) lines.push(`device memory: ${snapshot.deviceMemoryGb} GB`);
  if (snapshot.jsHeap) {
    const pct =
      snapshot.jsHeap.usagePercent !== undefined ? `, ${fmtNumber(snapshot.jsHeap.usagePercent)}% of limit` : "";
    lines.push(
      `js heap: ${fmtBytesFromMb(snapshot.jsHeap.usedMb)} used, ${fmtBytesFromMb(snapshot.jsHeap.totalMb)} allocated, ${fmtBytesFromMb(snapshot.jsHeap.limitMb)} limit${pct}`,
    );
  }
  if (snapshot.eventLoopLag) {
    lines.push(
      `event loop lag: current ${fmtNumber(snapshot.eventLoopLag.currentMs)}ms, max ${fmtNumber(snapshot.eventLoopLag.maxMs)}ms, avg ${fmtNumber(snapshot.eventLoopLag.avgMs)}ms over ${snapshot.eventLoopLag.samples} samples`,
    );
  }
  if (snapshot.longTasks) {
    const recent = snapshot.longTasks.recent
      .map(
        (t) =>
          `${fmtNumber(t.durationMs)}ms @ ${fmtNumber(t.startMs / 1000, 1)}s${t.attribution ? ` (${t.attribution})` : ""}`,
      )
      .join("; ");
    lines.push(
      `long tasks: ${snapshot.longTasks.count} in the last 60s, max ${fmtNumber(snapshot.longTasks.maxMs)}ms, total ${fmtNumber(snapshot.longTasks.totalMs)}ms`,
    );
    if (recent) lines.push(`recent long tasks: ${recent}`);
  }
  if (snapshot.longTaskFrames?.length) {
    lines.push("long task top frames (sampled):");
    for (const frame of snapshot.longTaskFrames) lines.push(`  ${frame.samples}x ${frame.label}`);
  }
  // tl1417: the longest window on its own, with the slice of it the sampler covered.
  const maxTask = snapshot.longTaskMaxFrames;
  if (maxTask) {
    const covered =
      maxTask.sampledFromMs !== undefined && maxTask.sampledToMs !== undefined
        ? `sampled ${fmtNumber(maxTask.sampledFromMs / 1000, 1)}s..${fmtNumber(maxTask.sampledToMs / 1000, 1)}s of ${fmtNumber(maxTask.durationMs / 1000, 1)}s, ${maxTask.samples} samples`
        : "no samples inside it";
    lines.push(`max long task ${fmtNumber(maxTask.durationMs)}ms @ ${fmtNumber(maxTask.startMs / 1000, 1)}s top frames (${covered}):`);
    for (const frame of maxTask.frames) lines.push(`  ${frame.samples}x ${frame.label}`);
  }
  const sampling = snapshot.profilerSampling;
  if (sampling) {
    const parts = [`nominal ${sampling.nominalIntervalMs}ms`];
    if (sampling.medianGapMs !== undefined) parts.push(`measured ~${fmtNumber(sampling.medianGapMs)}ms between samples`);
    parts.push(`${sampling.traces} trace${sampling.traces === 1 ? "" : "s"}`);
    const span =
      sampling.firstMs !== undefined && sampling.lastMs !== undefined
        ? `${sampling.samples} samples covering ${fmtNumber(sampling.firstMs / 1000, 1)}s..${fmtNumber(sampling.lastMs / 1000, 1)}s`
        : `${sampling.samples} samples`;
    parts.push(span, `${sampling.inWindow} in long-task windows`);
    lines.push(`profiler sampling: ${parts.join(", ")}`);
  }
  // tl1417: the activity lane, then the one line a triage actually wants — what
  // ran last before the longest stall began (the trigger-source question #82
  // could not answer from a 33s crumb gap).
  const activity = snapshot.recentActivity;
  if (activity?.length) {
    lines.push("recent activity (names only, coalesced; @ uptime):");
    for (const entry of activity) lines.push(`  ${formatActivityEntry(entry)}`);
    const maxStart = maxLongTaskStartMs(snapshot);
    if (maxStart !== undefined) {
      const before = lastActivityBefore(activity, maxStart);
      lines.push(
        before
          ? `last activity before max long task @ ${fmtNumber(maxStart / 1000, 1)}s: ${formatActivityEntry(before)} (${fmtNumber(Math.max(0, maxStart - Math.min(before.last, maxStart)) / 1000, 1)}s earlier)`
          : `no recorded activity before max long task @ ${fmtNumber(maxStart / 1000, 1)}s`,
      );
    }
  }
  if (snapshot.connection) {
    const parts = [
      snapshot.connection.effectiveType,
      snapshot.connection.rttMs !== undefined ? `${snapshot.connection.rttMs}ms rtt` : "",
      snapshot.connection.downlinkMbps !== undefined ? `${snapshot.connection.downlinkMbps} Mbps` : "",
      snapshot.connection.saveData !== undefined ? `saveData ${snapshot.connection.saveData ? "true" : "false"}` : "",
    ].filter(Boolean);
    if (parts.length) lines.push(`connection: ${parts.join(", ")}`);
  }
  const pipeline = snapshot.sessionPipeline;
  if (pipeline?.activation) {
    const a = pipeline.activation;
    const parts = [`request ${a.requestId}`];
    if (a.tabId) parts.push(`tab ${a.tabId}`);
    if (a.ticketToStartingMs !== undefined) parts.push(`ticket→starting ${fmtNumber(a.ticketToStartingMs)}ms`);
    if (a.startingToReadyMs !== undefined) parts.push(`starting→ready ${fmtNumber(a.startingToReadyMs)}ms`);
    if (a.totalMs !== undefined) parts.push(`total ${fmtNumber(a.totalMs)}ms`);
    if (a.outcome) parts.push(`outcome ${a.outcome}`);
    if (a.failureClass) parts.push(`failure ${a.failureClass}`);
    lines.push(`activation: ${parts.join(", ")}`);
  }
  if (pipeline?.history) {
    const h = pipeline.history;
    lines.push(
      `history page: ${h.entries} entries, ${formatBytes(h.inlineBytes, { zeroLabel: "0 B" })} inline, ${fmtNumber(h.durationMs)}ms, source ${h.source || "unknown"}${h.stale ? ", stale" : ""} ` +
        `(pages ${h.pages}, stale ${h.staleCount}, index hits ${h.indexHits}, misses ${h.indexMisses})`,
    );
  }
  if (pipeline?.mountedRows) {
    lines.push(`mounted rows: ${pipeline.mountedRows.mounted} of ${pipeline.mountedRows.total}`);
  }
  if (pipeline?.markdownWorker) {
    const w = pipeline.markdownWorker;
    lines.push(
      `markdown worker: ${w.pending} pending, ${w.completed} parsed, avg ${fmtNumber(w.avgParseMs, 1)}ms, max ${fmtNumber(w.maxParseMs)}ms` +
        `${w.fallbackActive ? ", fallback active" : ""}${w.workerFailures > 0 ? `, ${w.workerFailures} worker failures` : ""}`,
    );
  }
  if (pipeline?.transcriptCache) {
    const c = pipeline.transcriptCache;
    lines.push(
      `transcript cache: ${c.residentSessions}/${c.maxResidentSessions} resident sessions, ` +
        `bodies ${formatBytes(c.bodyBytes, { zeroLabel: "0 B" })} of ${formatBytes(c.bodyBudgetBytes, { zeroLabel: "0 B" })}, ` +
        `markdown ${formatBytes(c.markdownBytes, { zeroLabel: "0 B" })} of ${formatBytes(c.markdownBudgetBytes, { zeroLabel: "0 B" })}, ` +
        `evictions ${c.historyEvictions} history + ${c.markdownEvictions} markdown`,
    );
  }
  return lines.join("\n");
}

function formatActivityEntry(entry: ActivityEntry): string {
  const span = entry.n > 1 ? `..${fmtNumber(entry.last / 1000, 1)}s` : "";
  const count = entry.n > 1 ? ` x${entry.n}` : "";
  return `@ ${fmtNumber(entry.t / 1000, 1)}s${span} ${entry.kind} ${entry.name}${count}`;
}

function maxLongTaskStartMs(snapshot: PerformanceSnapshot): number | undefined {
  if (snapshot.longTaskMaxFrames) return snapshot.longTaskMaxFrames.startMs;
  const recent = snapshot.longTasks?.recent;
  if (!recent?.length) return undefined;
  let longest = recent[0];
  for (const task of recent) if (task.durationMs > longest.durationMs) longest = task;
  return longest.startMs;
}

// The event that triggered a stall is noted at the stall's START (its handler
// IS the stall), so entries up to a short slack past the start still count as
// "before"; among those, the one that ran latest wins.
const ACTIVITY_TRIGGER_SLACK_MS = 50;

export function lastActivityBefore(activity: readonly ActivityEntry[], startMs: number): ActivityEntry | undefined {
  let best: ActivityEntry | undefined;
  for (const entry of activity) {
    if (entry.t > startMs + ACTIVITY_TRIGGER_SLACK_MS) continue;
    if (!best || entry.last > best.last) best = entry;
  }
  return best;
}

export function performanceLabelForReason(reason: string): string {
  const normalized = reason.trim().toLowerCase();
  if (normalized.startsWith("event loop lag")) return "performance.lag";
  if (normalized.startsWith("long task")) return "performance.longtask";
  if (normalized.startsWith("js heap")) return "performance.heap";
  return "performance.pressure";
}

export function performanceFingerprintHintForReason(reason: string): string | undefined {
  const normalized = reason.trim().toLowerCase();
  if (!normalized.startsWith("js heap")) return undefined;
  const match = normalized.match(/(\d+(?:\.\d+)?)%/);
  const percent = match ? Number(match[1]) : Number.NaN;
  if (!Number.isFinite(percent)) return "frontend.performance.heap.unknown";
  return percent >= 95
    ? "frontend.performance.heap.critical"
    : "frontend.performance.heap.high";
}

export function shouldRecordLongTaskSample(
  startMs: number,
  durationMs: number,
  graceUntilMs: number,
  visibilityHidden = false,
  visibleSinceMs = 0,
  focused = true,
): boolean {
  if (!focused) return false;
  if (visibilityHidden) return false;
  return durationMs >= 50 && startMs >= graceUntilMs && startMs - visibleSinceMs >= VISIBILITY_RESUME_GRACE_MS;
}

export function shouldPromptForLongTasks(summary: { count: number; totalMs: number; maxMs: number }): boolean {
  return summary.maxMs >= LONG_TASK_PROMPT_MS || (summary.count >= 3 && summary.totalMs >= LONG_TASK_TOTAL_PROMPT_MS);
}

// Task 692 (issue #36): the trigger reason must carry the cumulative window,
// not just the max. "long task 507ms" reads as one 507ms stall, but the report
// it names actually fired on the cumulative branch (26 tasks / total 3050ms in
// the 60s window) — the prefix stays "long task" so the pressure label mapping
// in performanceLabelForReason is unchanged.
export function formatLongTaskReason(summary: { count: number; totalMs: number; maxMs: number }): string {
  return `long task ${summary.count} in ${LONG_TASK_WINDOW_MS / 1000}s, max ${fmtNumber(summary.maxMs)}ms, total ${fmtNumber(summary.totalMs)}ms`;
}

export function shouldPromptForEventLoopLag(
  samples: readonly number[],
  longTask?: { count: number; totalMs: number; maxMs: number },
): boolean {
  const recent = samples.slice(-EVENT_LOOP_LAG_CONSECUTIVE_SAMPLES);
  const sustained =
    recent.length === EVENT_LOOP_LAG_CONSECUTIVE_SAMPLES &&
    recent.every((sample) => sample >= EVENT_LOOP_LAG_PROMPT_MS);
  const current = samples.length ? samples[samples.length - 1] : 0;
  const corroborated = current >= EVENT_LOOP_LAG_PROMPT_MS && Boolean(longTask && shouldPromptForLongTasks(longTask));
  return sustained || corroborated;
}

type TaskAttributionLike = {
  containerType?: string;
  containerName?: string;
  containerId?: string;
  containerSrc?: string;
};

// Longtask entries carry no stacks, only a culprit descriptor ("self", "same-origin",
// iframe container, ...). "self" and "unknown" are the expected no-signal cases, so
// only anomalies (cross-context culprits, named containers) make it into the report.
export function formatLongTaskAttribution(entryName?: string, attribution?: TaskAttributionLike[]): string {
  const parts: string[] = [];
  if (entryName && entryName !== "unknown" && entryName !== "self") parts.push(entryName);
  const culprit = attribution?.[0];
  if (culprit) {
    const container = culprit.containerName || culprit.containerId || culprit.containerSrc || "";
    const containerType = culprit.containerType && culprit.containerType !== "window" ? culprit.containerType : "";
    const detail = [containerType, container].filter(Boolean).join(":");
    if (detail) parts.push(detail);
  }
  return parts.join(" ");
}

// Self-time view of a self-profiling trace: count each sample that landed inside a
// long-task window against its leaf frame, so the report names the code that was
// actually on-CPU while the UI was blocked.
export function aggregateLongTaskProfile(
  trace: ProfilerTrace,
  windows: { startMs: number; durationMs: number }[],
  maxFrames = 8,
): LongTaskFrame[] {
  if (!windows.length) return [];
  return topFrames(leafCountsByLabel(trace, windows), maxFrames);
}

type LongTaskWindow = { startMs: number; durationMs: number };

function sampleInWindows(timestamp: number, windows: readonly LongTaskWindow[]): boolean {
  for (const w of windows) {
    if (timestamp >= w.startMs && timestamp <= w.startMs + w.durationMs) return true;
  }
  return false;
}

// Leaf-frame counts keyed by the formatted label (not the per-trace frame id) so
// counts from two traces — whose frame tables are independent — can be merged.
function leafCountsByLabel(
  trace: ProfilerTrace,
  windows: readonly LongTaskWindow[],
  into = new Map<string, number>(),
): Map<string, number> {
  const byFrame = new Map<number, number>();
  for (const sample of trace.samples ?? []) {
    if (sample.stackId === undefined) continue;
    if (!sampleInWindows(sample.timestamp, windows)) continue;
    const stack = trace.stacks?.[sample.stackId];
    if (!stack) continue;
    byFrame.set(stack.frameId, (byFrame.get(stack.frameId) ?? 0) + 1);
  }
  for (const [frameId, samples] of byFrame) {
    const label = formatProfilerFrame(trace, frameId);
    into.set(label, (into.get(label) ?? 0) + samples);
  }
  return into;
}

function topFrames(counts: Map<string, number>, maxFrames: number): LongTaskFrame[] {
  return [...counts.entries()]
    .sort((a, b) => b[1] - a[1])
    .slice(0, maxFrames)
    .map(([label, samples]) => ({ label, samples }));
}

// tl1417 (issue #82 gap 1): one aggregation over every trace the sampler kept
// (previous period + current), producing (a) the merged frame list every
// consumer already reads, (b) a separate bucket for the single longest window —
// the 16587ms stall no longer shares its top-8 with the 100ms tasks around it —
// and (c) the sampling density so the reader can tell "the stall was idle-free
// React work" from "the buffer filled 0.3s in and nothing after was sampled".
export function aggregateLongTaskProfiles(
  traces: readonly ProfilerTrace[],
  windows: readonly LongTaskWindow[],
  maxFrames = 8,
): LongTaskProfileSummary {
  const sampling: ProfilerSamplingSummary = {
    nominalIntervalMs: PROFILER_SAMPLE_INTERVAL_MS,
    traces: traces.length,
    samples: 0,
    inWindow: 0,
  };
  const gaps: number[] = [];
  for (const trace of traces) {
    let prev: number | undefined;
    for (const sample of trace.samples ?? []) {
      sampling.samples += 1;
      sampling.firstMs = sampling.firstMs === undefined ? sample.timestamp : Math.min(sampling.firstMs, sample.timestamp);
      sampling.lastMs = sampling.lastMs === undefined ? sample.timestamp : Math.max(sampling.lastMs, sample.timestamp);
      if (prev !== undefined && sample.timestamp > prev) gaps.push(sample.timestamp - prev);
      prev = sample.timestamp;
      if (sample.stackId !== undefined && sampleInWindows(sample.timestamp, windows)) sampling.inWindow += 1;
    }
  }
  if (gaps.length) {
    gaps.sort((a, b) => a - b);
    sampling.medianGapMs = Math.round(gaps[Math.floor(gaps.length / 2)] * 10) / 10;
  }
  if (!windows.length) return { frames: [], sampling };

  const merged = new Map<string, number>();
  for (const trace of traces) leafCountsByLabel(trace, windows, merged);

  let longest = windows[0];
  for (const w of windows) if (w.durationMs > longest.durationMs) longest = w;
  const maxWindow: LongTaskWindow[] = [longest];
  const maxCounts = new Map<string, number>();
  let maxSamples = 0;
  let sampledFrom: number | undefined;
  let sampledTo: number | undefined;
  for (const trace of traces) {
    leafCountsByLabel(trace, maxWindow, maxCounts);
    for (const sample of trace.samples ?? []) {
      if (sample.stackId === undefined || !sampleInWindows(sample.timestamp, maxWindow)) continue;
      maxSamples += 1;
      const offset = sample.timestamp - longest.startMs;
      sampledFrom = sampledFrom === undefined ? offset : Math.min(sampledFrom, offset);
      sampledTo = sampledTo === undefined ? offset : Math.max(sampledTo, offset);
    }
  }
  const maxTask: LongTaskMaxProfile = {
    startMs: longest.startMs,
    durationMs: longest.durationMs,
    samples: maxSamples,
    ...(sampledFrom !== undefined ? { sampledFromMs: Math.round(sampledFrom) } : {}),
    ...(sampledTo !== undefined ? { sampledToMs: Math.round(sampledTo) } : {}),
    frames: topFrames(maxCounts, maxFrames),
  };
  return { frames: topFrames(merged, maxFrames), maxTask, sampling };
}

function formatProfilerFrame(trace: ProfilerTrace, frameId: number): string {
  const frame = trace.frames?.[frameId];
  if (!frame) return `frame#${frameId}`;
  const name = frame.name || "(anonymous)";
  const resource = frame.resourceId !== undefined ? trace.resources?.[frame.resourceId] : undefined;
  if (!resource) return name;
  const line = frame.line !== undefined ? `:${frame.line}${frame.column !== undefined ? `:${frame.column}` : ""}` : "";
  return `${name} (${resource}${line})`;
}

export function shouldRecordEventLoopLagSample(
  visibilityHidden: boolean,
  msSinceVisible: number,
  focused = true,
  msSinceFocused = msSinceVisible,
): boolean {
  if (!focused) return false;
  if (visibilityHidden) return false;
  return msSinceVisible >= VISIBILITY_RESUME_GRACE_MS && msSinceFocused >= VISIBILITY_RESUME_GRACE_MS;
}

export function buildPerformancePayload(snapshot: PerformanceSnapshot): CrashPayload {
  const buildCommit = typeof __BUILD_COMMIT__ === "string" ? __BUILD_COMMIT__ : "dev";
  const context = formatPerformanceContext(snapshot);
  const crumbs = dumpBreadcrumbs();
  const label = performanceLabelForReason(snapshot.reason);
  const errorMessage = "UI responsiveness degraded because the app observed long tasks, event-loop lag, or high JS heap pressure.";
  return {
    schemaVersion: 2,
    source: "frontend.performance",
    kind: "performance",
    label,
    message: [
      `[${label}]`,
      errorMessage,
      `--- performance context ---\n${context}`,
      crumbs && `--- breadcrumbs ---\n${crumbs}`,
      `build ${buildCommit}`,
    ]
      .filter(Boolean)
      .join("\n\n"),
    errorType: "PerformancePressure",
    errorMessage,
    topFrame: "frontend.performance",
    fingerprintHint: performanceFingerprintHintForReason(snapshot.reason),
    buildCommit,
    channel: typeof __BUILD_CHANNEL__ === "string" ? __BUILD_CHANNEL__ : "",
    language: typeof navigator !== "undefined" ? navigator.language || "" : "",
    view: currentView(),
    breadcrumbs: snapshotBreadcrumbs(),
    occurredAt: new Date().toISOString(),
  };
}

export function buildCrashPayload(label: string, err: unknown, extra?: string): CrashPayload {
  const normalized = normalizeCrashError(err);
  const buildCommit = typeof __BUILD_COMMIT__ === "string" ? __BUILD_COMMIT__ : "dev";
  return {
    schemaVersion: 2,
    source: sourceForLabel(label),
    kind: kindForLabel(label),
    label,
    message: formatText(label, normalized, extra),
    errorType: normalized.errorType,
    errorMessage: normalized.errorMessage,
    stack: normalized.stack,
    componentStack: extra?.trim() || undefined,
    topFrame: topFrameFromStack(normalized.stack || extra),
    buildCommit,
    channel: typeof __BUILD_CHANNEL__ === "string" ? __BUILD_CHANNEL__ : "",
    language: typeof navigator !== "undefined" ? navigator.language || "" : "",
    view: currentView(),
    breadcrumbs: snapshotBreadcrumbs(),
    occurredAt: new Date().toISOString(),
  };
}

export function opaqueScriptFingerprintHint(
  rawView = currentView(),
  breadcrumbs = snapshotBreadcrumbs(),
  buildCommit = currentBuildCommit(),
): string {
  const view = rawView
    .replace(/[?#].*$/, "")
    .replace(/\b[0-9a-f]{8,}\b/gi, "_")
    .replace(/\/\d+(?=\/|$)/g, "/_");
  const categories = breadcrumbs
    .slice(-8)
    .map((crumb) => crumb.cat?.trim().toLowerCase().replace(/[^a-z0-9_.-]+/g, "_") ?? "")
    .filter(Boolean)
    .join(">");
  return clip(`build:${buildCommit.slice(0, 16)}|view:${view}|cats:${categories || "none"}`, 300);
}

// Task 674: route A now ends on the issue tracker itself — copy the skeleton,
// then the browser opens the fork's issue list so the paste-and-submit loop is
// one step shorter. Plain constant (not config): same repo as the backend's
// crashAnalysisRepo route-B target.
// tl1665: URL 值迁到 lib/forkLinks.ts（fork 官方链接单一真相源）。该模块零
// 依赖，不引入 bridge —— 本文件的「最后手段」语义不受影响。
const ISSUE_TRACKER_URL = FORK_ISSUES_URL;

// Task 674: open the issue tracker in the system browser without importing the
// bridge module — the last-resort faces must stay usable when the rest of the
// app (and its imports) is broken, so the runtime binding is resolved at call
// time, same philosophy as the window.go bindings below.
export function openIssueTracker(url = ISSUE_TRACKER_URL): void {
  try {
    if (typeof window !== "undefined" && window.runtime?.BrowserOpenURL) {
      window.runtime.BrowserOpenURL(url);
    } else if (typeof window !== "undefined") {
      window.open(url, "_blank", "noopener");
    }
  } catch {
    // Opening the browser must never throw into the global crash handler.
  }
}

// Task 674: collapse/expand for the last-resort faces. While an analysis runs
// the face must not block ongoing work. tl2341: the toggle factory moved to the
// rtNotice host layer (rtNoticeCollapseToggle) so the whole rt-notice family
// shares one implementation — behavior unchanged: collapsing only toggles a CSS
// class on the host, every child stays in the DOM (display:none via CSS), the
// exact content (including an in-flight analysis note) is restored on expand,
// and the collapsed capsule sits clear of the composer input area.

// Task 642: the lab mock drill keeps its send button — ReportMockCrash runs the
// same real channel and queues the report on upload failure like a native
// panic, so the lab can verify the report channel end to end. The real faces
// dropped their send buttons in task 674: the upstream upload endpoint is down
// (618), and a button that cannot complete its job must not sit in the way of
// the useful ones.
function mockSendButton(
  payload: CrashPayload,
  className = "crash-overlay__send",
  onSent?: () => void,
): HTMLButtonElement | null {
  // Resolved at click time via window.go, not the bridge module: this overlay must
  // stay usable even when the rest of the app (and its imports) is broken.
  const report = window.go?.main?.App?.ReportMockCrash;
  if (!report) return null;
  const send = document.createElement("button");
  send.className = className;
  send.textContent = t("crash.mockSend");
  // tl2262: uploads fail closed without a configured crash_report_endpoint.
  // The gate binding greys the button out with the local-archive notice; the
  // click path stays safe either way — ReportMockCrash queues locally and
  // never dials the retired upstream domain. Resolved at paint time like the
  // overlay's other bindings; an older backend without the binding (or a
  // rejected check) keeps the button as-is.
  void Promise.resolve(window.go?.main?.App?.CrashReportEndpointConfigured?.())
    .then((configured) => {
      if (configured === false && !send.disabled) {
        send.disabled = true;
        send.textContent = t("crash.mockSendDisabled");
        send.title = t("crash.mockSendDisabled");
      }
    })
    .catch(() => {
      // Gate check unavailable: the backend gate (fail-closed) still holds.
    });
  send.onclick = async () => {
    send.disabled = true;
    send.textContent = t("crash.sending");
    try {
      const status = await report(payload.kind, JSON.stringify(payload));
      send.textContent = t(status === "queued" ? "crash.mockQueued" : "crash.mockSent");
      onSent?.();
    } catch (err) {
      send.textContent = t("crash.mockSendFailed");
      send.title = err instanceof Error ? err.message : String(err);
      send.disabled = false;
    }
  };
  return send;
}

const COPY_FEEDBACK_MS = 2_000;

// Task 617 route B: one-click analyze. The click runs the prerequisite probes
// (gh auth / live workspace) and — per the task 674 interaction spec — starts
// the analysis immediately when they pass, with no second confirmation click.
// A missing source checkout is no longer a hard gate either: the backend clones
// the fork repo automatically before hosting the analysis. Task 687: the
// live-workspace check is gone too — the analysis self-hosts in a fresh Global
// tab (task 672), so it starts with nothing open and no project expanded.
// Each hard failure still paints its own distinct notice into `note` and route
// B stops, pointing at route A (Copy). Like the send button, both bindings are
// resolved at click time off window.go so the overlay keeps working when the
// rest of the app is broken. Task 663: one gate order and one
// progress/completion face are shared by the whole analysis family (hang
// entry, pending-crash entry, performance prompt) — every caller goes through
// the shared analyzeEntryButton below.
function analyzeButton(
  payload: CrashPayload,
  className: string,
  note: HTMLDivElement,
  onStarted?: () => void,
): HTMLButtonElement | null {
  return analyzeEntryButton(
    className,
    note,
    () => {
      const start = window.go?.main?.App?.StartCrashAnalysis;
      if (!start) return Promise.reject(new Error("StartCrashAnalysis unavailable"));
      return start(payload.kind, JSON.stringify(payload));
    },
    onStarted,
  );
}

export function analyzeEntryButton(
  className: string,
  note: HTMLDivElement,
  onStart: () => Promise<string>,
  onStarted?: () => void,
  // tl2431: idle-state label override. The pending-crash banner passes the
  // 「再次分析」 face when the report's eventId/dedupKey is already in the
  // backend's analyzed list — the button stays fully usable (re-analysis is
  // explicitly allowed), only the wording changes. Callers without a marker
  // omit it and get the plain crash.analyze face. Pre-translated by the
  // caller (the banner translates against <html lang>, not the module
  // mirror), so a concrete string rather than a DictKey.
  label?: string,
): HTMLButtonElement | null {
  const probe = window.go?.main?.App?.CrashAnalysisAvailability;
  if (!probe) return null;
  const idleLabel = label ?? t("crash.analyze");
  const analyze = document.createElement("button");
  analyze.className = className;
  analyze.textContent = idleLabel;
  analyze.onclick = async () => {
    analyze.disabled = true;
    analyze.textContent = t("crash.analyzeChecking");
    let report: CrashAnalysisAvailabilityReport | null = null;
    try {
      report = await probe();
    } catch {
      report = null;
    }
    analyze.disabled = false;
    analyze.textContent = idleLabel;
    if (!report) {
      note.textContent = t("crash.analyzeNoWorkspace");
      return;
    }
    if (!report.ghAuthenticated) {
      // Task 643: the backend detail tells not-found apart from an auth
      // failure (the 2026-10-08 false alarm was a PATH-only miss reported as
      // "not authenticated"); surface it verbatim under the localized notice.
      const detail = typeof report.ghCheckDetail === "string" ? report.ghCheckDetail.trim() : "";
      note.textContent = detail ? `${t("crash.analyzeNoGh")}\n${detail}` : t("crash.analyzeNoGh");
      return;
    }
    // Task 674: no spend confirmation and no source gate — the backend clones
    // the fork checkout when it is missing, so say what is about to happen and
    // go. The start summary (which reports the clone) lands in the same note.
    // The button stays disabled for the whole start (the clone can take a
    // while) so an impatient second click cannot spawn two analysis sessions.
    analyze.disabled = true;
    if (!report.sourceReady) {
      analyze.textContent = t("crash.analyzeCloning");
      note.textContent = t("crash.analyzeCloning");
    } else {
      analyze.textContent = t("crash.analyzeStarting");
      note.textContent = t("crash.analyzeStarting");
    }
    try {
      const summary = await onStart();
      // Task 663 ②: a started analysis must stay visible — the note switches
      // to the live progress face (running elapsed / done) instead of a
      // one-shot line the user cannot tell from a dead click. (Kept under the
      // task 674 start semantics: no spend confirmation, auto-clone notice.)
      paintAnalysisProgress(note, className, summary);
      // Task 674: starting the analysis counts as handling the label — the
      // performance prompt must not re-surface for the same jank fingerprint.
      onStarted?.();
    } catch (err) {
      note.textContent = `${t("crash.analyzeFailed")}\n${err instanceof Error ? err.message : String(err)}`;
    } finally {
      analyze.disabled = false;
      analyze.textContent = idleLabel;
    }
  };
  return analyze;
}

// ── tl2030: recoverable crash face ──────────────────────────────────────────
// A React render crash leaves the Go engine untouched — jobs, streams and
// sessions keep running in the backend, so a restart is the heavy hammer. The
// recovery action resets the top-level ErrorBoundary (see ErrorBoundary.tsx),
// which remounts the whole React subtree: the same chain a fresh boot runs
// (bridge bindings rebind, tab.hydrate replays, stream subscriptions and
// cursors re-establish from engine snapshots) while the engine keeps working.
// Structure (20261205 现场定版): the initial banner stays analysis/copy only —
// recovery rides the expanded report face beside the restart button, recovery
// first (the lighter action on the left). Same-frame guard: a recovery attempt
// followed by another crash inside the guard window means the tree cannot come
// back on a remount — the face falls back to plain report mode (restore button
// hidden) so a remount loop can never churn.

export const UI_RECOVERY_EVENT = "reasonix:ui-recovery";
const RECOVERY_RETRY_GUARD_MS = 1500;
let lastRecoveryAttemptAt = 0;

export function uiRecoveryBlocked(): boolean {
  return Date.now() - lastRecoveryAttemptAt < RECOVERY_RETRY_GUARD_MS;
}

/** Test seam: clear the guard window between blocks. */
export function resetUiRecoveryGuardForTest(): void {
  lastRecoveryAttemptAt = 0;
}

export function recoveryButton(): HTMLButtonElement {
  const button = document.createElement("button");
  // Own class only — the restart button is located via the shared
  // `crash-overlay__analyze` class in tests and styles; never share it here.
  button.className = "crash-overlay__restore";
  button.textContent = t("crash.restoreUi");
  button.onclick = () => {
    lastRecoveryAttemptAt = Date.now();
    window.dispatchEvent(new CustomEvent(UI_RECOVERY_EVENT));
    // Optimistic dismissal: a successful reset brings the UI back; a re-crash
    // re-paints this overlay through reportCrash anyway.
    document.getElementById("crash-overlay")?.remove();
  };
  return button;
}

// Task 663 ②: the progress face. Polls CrashAnalysisProgress while the note is
// attached; the polling backend state machine classifies done (turn settled,
// terminal status, or hosting tab gone), so a fast failure can never read as
// an endless "running". The restart button (gap ③) rides along from the start
// — the analysis conclusion usually wants an app restart to take effect.
// tl2030: recovery precedes it (restore left of restart); while the same-frame
// guard is live the restore button is withheld — plain report mode, no loop.
function paintAnalysisProgress(note: HTMLDivElement, className: string, summary: string) {
  const started = document.createElement("span");
  started.textContent = `${t("crash.analyzeStarted")}\n${summary}`;
  const status = document.createElement("span");
  status.textContent = t("crash.analyzeRunning");
  const actions = document.createElement("span");
  if (!uiRecoveryBlocked()) actions.append(recoveryButton());
  const restart = restartButton(className, note);
  if (restart) actions.append(restart);
  note.replaceChildren(started, status, actions);

  const startedAtMs = Date.now();
  const progress = window.go?.main?.App?.CrashAnalysisProgress;
  if (!progress) return; // older backend: keep the static started face
  const formatElapsed = (secs: number) =>
    `${Math.floor(secs / 60)}:${String(secs % 60).padStart(2, "0")}`;
  const timer = window.setInterval(async () => {
    if (!note.isConnected) {
      window.clearInterval(timer);
      return;
    }
    try {
      const state = await progress();
      if (!state?.active) return;
      if (state.done) {
        window.clearInterval(timer);
        status.textContent = t("crash.analyzeDone");
        return;
      }
      const secs = Math.max(0, Math.floor((Date.now() - startedAtMs) / 1000));
      status.textContent = `${t("crash.analyzeRunning")} ${formatElapsed(secs)}`;
    } catch {
      // Keep the last painted state; a single failed poll is not a failure.
    }
  }, 3_000);
}

// Task 663 ③: the restart face of the analysis family, riding the restart
// pipeline (App.RestartDesktop → restartActiveVersionExempt: grace window,
// cancel-with-resume-marker, launcher handoff). Resolved at click time like
// every overlay binding. The confirm is painted into `note` — a plain restart
// interrupts running conversations, so it must never fire from one click.
export function restartButton(className: string, note: HTMLDivElement): HTMLButtonElement | null {
  const restart = window.go?.main?.App?.RestartDesktop;
  if (!restart) return null;
  const button = document.createElement("button");
  button.className = className;
  button.textContent = t("crash.restart");
  button.onclick = () => {
    const text = document.createElement("span");
    text.textContent = t("crash.restartConfirm");
    const actions = document.createElement("span");
    const go = document.createElement("button");
    go.className = className;
    go.textContent = t("crash.restartGo");
    const cancel = document.createElement("button");
    cancel.className = className;
    cancel.textContent = t("crash.analyzeCancel");
    actions.append(go, cancel);
    go.onclick = async () => {
      go.disabled = true;
      cancel.disabled = true;
      note.textContent = t("crash.restarting");
      try {
        await restart();
        // The process quits shortly after; keep the notice as-is.
      } catch (err) {
        // Explicit failure (e.g. a portable build has no launcher): the note
        // names it instead of a dead button.
        note.textContent = `${t("crash.restartFailed")}\n${err instanceof Error ? err.message : String(err)}`;
      }
    };
    cancel.onclick = () => {
      note.textContent = "";
    };
    note.replaceChildren(text, actions);
  };
  return button;
}

// Task 769: exported for the hang prompt — its analyzeFailed note names the
//「复制」escape hatch, so the hang face must carry the same button (674 layout).
export function copyButton(text: string, className: string): HTMLButtonElement {
  const copy = document.createElement("button");
  copy.className = className;
  copy.textContent = t("crash.copy");
  copy.title = t("crash.copyOpensTracker");
  copy.onclick = async () => {
    copy.disabled = true;
    let copied = false;
    // The crash overlay is the last-resort surface, so the button must re-enable
    // even if the clipboard path throws unexpectedly — a stuck disabled Copy is
    // exactly the #6388 unresponsive symptom. Catch so a rejection can't escape as
    // an unhandledrejection into the global crash handler either.
    try {
      copied = await writeClipboardText(text);
    } catch {
      copied = false;
    } finally {
      copy.textContent = copied ? t("crash.copied") : t("crash.copyFailed");
      copy.disabled = false;
      if (copied) openIssueTracker();
      window.setTimeout(() => {
        copy.textContent = t("crash.copy");
      }, COPY_FEEDBACK_MS);
    }
  };
  return copy;
}

function paintPerformancePrompt(payload: CrashPayload, snapshot: PerformanceSnapshot) {
  if (typeof document === "undefined") return;
  // tl1458：性能提示落通知留档（accent=非故障强调 → info 档）。留档≠拦截——
  // tl1464 C 类开关关闭时留档照写，只跳过下面的 rt-notice 面。
  recordNotification({ level: "info", source: "rt-notice", text: t("performanceReport.title") });
  if (!isNotifyKindEnabled("diagnosticAlerts")) return;
  // 任务 910：性能强调=accent 档（橙，非故障强调——语义固定，见 rtNotice.ts）。
  const host = rtNoticeHost("performance-report-prompt", "accent");
  const title = document.createElement("div");
  title.className = "performance-report__title rt-notice__title";
  title.textContent = t("performanceReport.title");
  const body = document.createElement("pre");
  body.className = "performance-report__body rt-notice__body";
  body.textContent = formatPerformanceContext(snapshot);
  const actions = document.createElement("div");
  actions.className = "performance-report__actions rt-notice__actions";
  // Task 674 button layout: [一键分析][复制][关闭] — analyze takes the slot the
  // unusable "发送报告" button used to hold, and the send button is gone from
  // the real face entirely (the upstream upload endpoint is down, 618; the lab
  // mock face keeps its drill button via paintCrashOverlay).
  // Task 617 route A: copy a paste-ready GitHub issue skeleton, not the bare
  // diagnostic text — the upstream endpoint is down (618) and this is the
  // zero-dependency feedback path.
  // 任务 910：主按钮带严重度描边（rt-btn--primary），普通按钮统一 rt-btn。
  const copy = copyButton(buildCrashIssueSkeleton(payload), "performance-report__copy rt-btn");
  const analysisNote = document.createElement("div");
  analysisNote.className = "performance-report__analysis rt-notice__analysis";
  const analyze = analyzeButton(payload, "performance-report__analyze rt-btn rt-btn--primary", analysisNote, () =>
    markPerfReported(payload.label),
  );
  const dismiss = document.createElement("button");
  dismiss.className = "performance-report__dismiss rt-btn";
  dismiss.textContent = t("performanceReport.dismiss");
  // 头行关闭 × 与动作行「关闭」走同一收口（demo 提案节两处并存）。
  const closePrompt = () => {
    dismissedPerfLabels.add(payload.label);
    host.remove();
  };
  dismiss.onclick = closePrompt;
  if (analyze) actions.append(analyze);
  actions.append(copy);
  actions.append(dismiss);
  const note = document.createElement("div");
  note.className = "performance-report__note rt-notice__note";
  note.textContent = t("performanceReport.privacyNote");
  const head = rtNoticeHead(title, "accent", t("common.close"), closePrompt);
  // tl2341: rtNoticeMount auto-appends the family collapse toggle
  // (common.collapse/expand captions) — collapse to a capsule so the prompt
  // stops covering the composer while the analysis runs; expanding restores
  // the exact content. No per-face append anymore.
  rtNoticeMount(host, head, body, actions, analyze ? analysisNote : null, note);
}

export function paintCrashOverlay(payload: CrashPayload, options?: { mock?: boolean }) {
  const mock = options?.mock === true;
  let host = document.getElementById("crash-overlay");
  if (!host) {
    host = document.createElement("div");
    host.id = "crash-overlay";
    document.body.appendChild(host);
  }
  const title = document.createElement("div");
  title.className = "crash-overlay__title";
  title.textContent = t("crash.title");
  if (mock) {
    // Task 642 anti-misreport marking: the lab drill must never be readable as
    // a real failure, so the badge rides on the title itself.
    const badge = document.createElement("span");
    badge.className = "crash-overlay__mock-badge";
    badge.textContent = t("crash.mockBadge");
    title.appendChild(document.createTextNode(" "));
    title.appendChild(badge);
  }
  const banner = mock
    ? (() => {
        const el = document.createElement("div");
        el.className = "crash-overlay__mock-banner";
        el.textContent = t("crash.mockBanner");
        return el;
      })()
    : null;
  const body = document.createElement("pre");
  body.className = "crash-overlay__body";
  body.textContent = payload.message;
  // Task 617 route A: copy a paste-ready GitHub issue skeleton (title,
  // sectioned body, repo link, labels) instead of the bare diagnostic text.
  const copy = copyButton(buildCrashIssueSkeleton(payload), "crash-overlay__copy");
  const actions = document.createElement("div");
  actions.className = "crash-overlay__actions";
  // Task 674: the real face loses the "发送报告" button entirely (the upstream
  // upload endpoint is down, 618, and a button that cannot do its job only
  // blocks the useful ones). The lab drill face keeps its send button — it is
  // the 642 end-to-end pipeline check and is never visible outside the lab.
  const send = mock ? mockSendButton(payload) : null;
  const analysisNote = document.createElement("div");
  analysisNote.className = "crash-overlay__analysis";
  const analyze = analyzeButton(payload, "crash-overlay__analyze", analysisNote);
  // Task 674 layout: analyze takes the first slot (where the unusable send
  // used to sit), copy follows; the mock drill face keeps send in front.
  if (send) actions.append(send);
  if (analyze) actions.append(analyze);
  actions.append(copy);
  const note = document.createElement("div");
  note.className = "crash-overlay__note";
  note.textContent = t(mock ? "crash.mockNote" : "crash.privacyNote");
  const children: HTMLElement[] = [title];
  if (banner) children.push(banner);
  children.push(body, actions);
  if (analyze) children.push(analysisNote);
  children.push(note);
  host.replaceChildren(...children);
  // Task 674: the overlay is a full-window modal, so while an analysis runs it
  // must be collapsible the same way as the performance prompt — CSS-only
  // class toggle, content preserved, capsule clear of the composer.
  // tl2341: same shared factory as the rt-notice family (one implementation);
  // this face keeps its own semantic caption keys (outside the family scope).
  host.appendChild(rtNoticeCollapseToggle(t("crash.collapse"), t("crash.expand")));
}

export function reportCrash(label: string, err: unknown, extra?: string) {
  paintCrashOverlay(buildCrashPayload(label, err, extra));
}

/** Test seam: paint the performance prompt directly — the monitor path is
 * threshold-gated (long-task counts, cooldowns), which no suite should wait
 * on. Task 674 pins the collapsed/expanded round-trip and the button layout
 * on this face. */
export function paintPerformancePromptForTest(payload: CrashPayload, snapshot: PerformanceSnapshot): HTMLElement {
  paintPerformancePrompt(payload, snapshot);
  return document.getElementById("performance-report-prompt") as HTMLElement;
}

type GlobalCrashEventLike = Pick<Event, "defaultPrevented"> & {
  message?: unknown;
  error?: unknown;
  reason?: unknown;
  filename?: unknown;
  lineno?: unknown;
  colno?: unknown;
};

const RESIZE_OBSERVER_LOOP_MESSAGE_RE = /^ResizeObserver loop (?:limit exceeded|completed with undelivered notifications\.?)$/;
const OPAQUE_SCRIPT_ERROR_MESSAGE = "Script error.";
function globalCrashEventMessages(e: GlobalCrashEventLike): string[] {
  const messages: string[] = [];
  const pushMessage = (message: string) => {
    const trimmed = message.trim();
    if (trimmed) messages.push(trimmed);
  };
  if (typeof e.message === "string") pushMessage(e.message);
  const error = e.error ?? e.reason;
  if (typeof error === "string") pushMessage(error);
  if (error && typeof error === "object" && "message" in error) {
    const msg = (error as { message?: unknown }).message;
    if (typeof msg === "string") pushMessage(msg);
  }
  return messages;
}

export function shouldReportGlobalCrashEvent(e: GlobalCrashEventLike): boolean {
  if (e.defaultPrevented) return false;
  if (globalCrashEventMessages(e).some((message) => RESIZE_OBSERVER_LOOP_MESSAGE_RE.test(message) ||
    /Minified React error #520\b/.test(message) || message.includes("status was superseded by"))) return false;
  if (isWailsRuntimeOnlyCrashEvent(e)) return false;
  return true;
}

export function isOpaqueScriptErrorEvent(e: GlobalCrashEventLike): boolean {
  return (
    (e.error === undefined || e.error === null) &&
    typeof e.message === "string" &&
    e.message.trim() === OPAQUE_SCRIPT_ERROR_MESSAGE &&
    globalScriptErrorLocation(e) === ""
  );
}

function globalScriptErrorLocation(e: GlobalCrashEventLike): string {
  const parts: string[] = [];
  if (typeof e.filename === "string" && e.filename.trim()) parts.push(`filename=${e.filename.trim()}`);
  if (typeof e.lineno === "number" && Number.isFinite(e.lineno) && e.lineno > 0) parts.push(`lineno=${e.lineno}`);
  if (typeof e.colno === "number" && Number.isFinite(e.colno) && e.colno > 0) parts.push(`colno=${e.colno}`);
  return parts.join(" ");
}

export function globalCrashReportReason(e: GlobalCrashEventLike): unknown {
  if (e.error !== undefined && e.error !== null) return e.error;
  const message = typeof e.message === "string" ? e.message.trim() : e.message;
  if (message === OPAQUE_SCRIPT_ERROR_MESSAGE) {
    const location = globalScriptErrorLocation(e);
    if (location) return `${OPAQUE_SCRIPT_ERROR_MESSAGE}\n${location}`;
  }
  return e.message;
}

export function shouldPromptForPerformanceLabel(
  alreadyHandled: boolean,
  msSinceLastPrompt: number,
  visibilityHidden: boolean,
  focused = true,
): boolean {
  if (alreadyHandled) return false;
  if (msSinceLastPrompt < PROMPT_COOLDOWN_MS) return false;
  if (visibilityHidden) return false;
  if (!focused) return false;
  return true;
}

function isPerfLabelHandled(label: string): boolean {
  return dismissedPerfLabels.has(label) || getReportedPerfLabels().has(label);
}

// ── Task 360: 卡顿事件自动落盘 ───────────────────────────────────────────────
// 弹窗详情/breadcrumb/帧采样过去只活在内存与弹窗 payload 里（breadcrumb=30 条
// 环形、desktop.log 对前端卡顿零痕迹），不点「发送报告」事后无从排障。这里把
// 三个触发源（long task / js heap / event loop lag）任一触发整理成一条 jank
// 记录，经 ReportJankRecord 落 logs/perf/jank-YYYYMMDD.jsonl（与后端
// perf-sample 同目录同天，时间轴可对齐）。

export type JankRecord = {
  recordedAt: string;
  label: string;
  reason: string;
  /** Same-label triggers folded into this record by the throttle. */
  suppressedSinceLast?: number;
  snapshot: PerformanceSnapshot;
  breadcrumbs: Breadcrumb[];
};

const JANK_LOG_COOLDOWN_MS = 60_000;
const jankLastWriteByLabel = new Map<string, number>();
const jankSuppressedByLabel = new Map<string, number>();

/** Test seam: the throttle is module state, suites reset it between blocks. */
export function resetJankRecordingForTest(): void {
  jankLastWriteByLabel.clear();
  jankSuppressedByLabel.clear();
}

/** Test seam: pretend a record was just written for `label` (the real write
 * happens inside recordJankEvent's async path). */
export function markJankRecordedForTest(label: string, now: number): void {
  jankLastWriteByLabel.set(label, now);
}

export function jankRecordingDue(label: string, now: number): boolean {
  const last = jankLastWriteByLabel.get(label) ?? 0;
  return now - last >= JANK_LOG_COOLDOWN_MS;
}

export function buildJankRecord(
  label: string,
  snapshot: PerformanceSnapshot,
  breadcrumbs: Breadcrumb[],
  suppressedSinceLast: number,
  recordedAt: string,
): JankRecord {
  return {
    recordedAt,
    label,
    reason: snapshot.reason,
    ...(suppressedSinceLast > 0 ? { suppressedSinceLast } : {}),
    snapshot,
    breadcrumbs,
  };
}

function shouldPromptForPerformance(now: number, label: string): boolean {
  const hidden = typeof document !== "undefined" && document.visibilityState === "hidden";
  const focused = typeof document === "undefined" || document.hasFocus?.() !== false;
  return shouldPromptForPerformanceLabel(isPerfLabelHandled(label), now - lastPerformancePromptAt, hidden, focused);
}

function promptPerformanceReport(reason: string, currentLagMs = 0): void {
  const now = Date.now();
  const label = performanceLabelForReason(reason);
  // Task 360: 落盘走自己的节流（每 label 60s，被抑制的触发并入下一条的
  // suppressedSinceLast），在弹窗门控之前——弹窗被冷却/隐藏压住时事件照样
  // 有本地档，事后排障不再依赖用户点「发送报告」。
  const recordDue = jankRecordingDue(label, now);
  let suppressed = 0;
  if (recordDue) {
    jankLastWriteByLabel.set(label, now);
    suppressed = jankSuppressedByLabel.get(label) ?? 0;
    jankSuppressedByLabel.set(label, 0);
  } else {
    jankSuppressedByLabel.set(label, (jankSuppressedByLabel.get(label) ?? 0) + 1);
  }
  const promptDue = shouldPromptForPerformance(now, label);
  if (!recordDue && !promptDue) return;
  if (promptDue) {
    lastPerformancePromptAt = now;
    addBreadcrumb("performance", reason);
  }
  const snapshot = performanceSnapshot(reason, currentLagMs);
  // Attribution windows shared by both paths: every recorded long task, plus
  // the lag spike itself for event-loop reports (profiler timestamps share
  // performance.now()'s origin).
  const windows = [...longTasks];
  if (currentLagMs > 0) {
    const nowMs = performance.now();
    windows.push({ startMs: Math.max(0, nowMs - currentLagMs), durationMs: currentLagMs });
  }
  if (!longTaskProfileAvailable()) {
    // Task 692: no self-profiling in this WebView — both paths finish
    // synchronously with empty frames (same face as before the shared
    // collection below).
    if (recordDue) writeJankRecord(label, snapshot, suppressed, now);
    if (promptDue) paintPerformancePrompt(buildPerformancePayload(snapshot), snapshot);
    return;
  }
  // Task 692 (issue #37): the jank sink and the prompt each used to consume
  // the module-level singleton profiler. The sink went first and nulled
  // activeProfiler, so the prompt path saw null and gave up — the local
  // archive kept its sampled frames while the reported payload lost all of
  // them. One trigger now collects once and shares the frames.
  void collectLongTaskFrames(windows)
    .then((profile) => {
      if (profile) {
        // longTaskFrames keeps its pre-tl1417 meaning (merged over every window)
        // for the jank archive, the upload text and the prompt face alike; the
        // max-task bucket and the sampling density ride along as new fields.
        if (profile.frames.length) snapshot.longTaskFrames = profile.frames;
        if (profile.maxTask) snapshot.longTaskMaxFrames = profile.maxTask;
        snapshot.profilerSampling = profile.sampling;
      }
      if (recordDue) writeJankRecord(label, snapshot, suppressed, now);
      if (promptDue) paintPerformancePrompt(buildPerformancePayload(snapshot), snapshot);
    })
    .catch(() => {});
}

// writeJankRecord is the disk sink half of promptPerformanceReport. Kept
// fault-isolated: a failing record must never take the prompt down with it.
function writeJankRecord(label: string, snapshot: PerformanceSnapshot, suppressed: number, nowMs: number): void {
  try {
    const record = buildJankRecord(label, snapshot, snapshotBreadcrumbs(), suppressed, new Date(nowMs).toISOString());
    // Optional binding: older backends drop it silently; diagnostics must
    // never break the trigger path.
    void app.ReportJankRecord?.(JSON.stringify(record))?.catch(() => {});
  } catch {
    // Never let the recorder throw into the trigger path.
  }
}

function maybePromptForHeapPressure(): void {
  const heap = readHeapSnapshot();
  if (!heap?.usagePercent) return;
  if (heap.usedMb >= 512 && heap.usagePercent >= 85) {
    promptPerformanceReport(`js heap ${fmtNumber(heap.usagePercent)}% of limit`);
  }
}

export function installPerformancePressureMonitor() {
  if (performanceMonitorInstalled || typeof window === "undefined" || typeof performance === "undefined") return;
  if (!window.runtime) return;
  performanceMonitorInstalled = true;
  // tl1417: stream taps for the activity lane live with the monitor that reads them.
  installStreamActivityTap();
  const startedAt = performance.now();
  const graceUntil = startedAt + STARTUP_GRACE_MS;
  const isHidden = () => typeof document !== "undefined" && document.visibilityState === "hidden";
  const isFocused = () => typeof document === "undefined" || document.hasFocus?.() !== false;
  let visibleSince = isHidden() ? Number.POSITIVE_INFINITY : startedAt;
  let focusedSince = isFocused() ? startedAt : Number.POSITIVE_INFINITY;
  let expected = performance.now() + 1000;
  let eventLoopLagPrimed = false;
  // When the view is shown or focused again, overdue timer callbacks can run before
  // the queued visibilitychange/focus task, so visibleSince/focusedSince may still
  // describe the previous settled period at that point. The sampler tracks hidden and
  // unfocused observations itself and restarts both windows on the first settled tick
  // instead of trusting the listener-maintained timestamps.
  let pendingResume = isHidden() || !isFocused();

  const pastGrace = () => performance.now() >= graceUntil;
  const inspectLongTasks = () => {
    if (!pastGrace()) return;
    const summary = longTaskSummary();
    if (!summary) return;
    if (shouldPromptForLongTasks(summary)) {
      promptPerformanceReport(formatLongTaskReason(summary));
    }
  };

  startLongTaskProfiler();
  // tl1417: timer-driven rollover — see the profiler section for why buffer-full
  // rollover lost the stall it was meant to capture. The interval only runs when
  // the main thread is free, so it cannot split a long task.
  if (activeProfiler) window.setInterval(rolloverLongTaskProfiler, PROFILER_ROLLOVER_MS);

  // Blur/hide park the timestamps at +Infinity so a stale read before the matching
  // resume listener has run can never satisfy the grace windows.
  const resetSamples = () => {
    const now = performance.now();
    longTasks.length = 0;
    lagSamples.length = 0;
    expected = now + 1000;
    eventLoopLagPrimed = false;
    visibleSince = isHidden() ? Number.POSITIVE_INFINITY : now;
    focusedSince = isFocused() ? now : Number.POSITIVE_INFINITY;
    pendingResume = isHidden() || !isFocused();
  };

  if (typeof document !== "undefined") {
    document.addEventListener("visibilitychange", resetSamples);
  }
  window.addEventListener("focus", resetSamples);
  window.addEventListener("blur", resetSamples);

  if (typeof PerformanceObserver !== "undefined") {
    try {
      const observer = new PerformanceObserver((list) => {
        for (const entry of list.getEntries()) {
          if (!shouldRecordLongTaskSample(entry.startTime, entry.duration, graceUntil, isHidden(), visibleSince, isFocused())) continue;
          const attribution = formatLongTaskAttribution(
            entry.name,
            (entry as PerformanceEntry & { attribution?: TaskAttributionLike[] }).attribution,
          );
          longTasks.push({
            startMs: Math.round(entry.startTime),
            durationMs: Math.round(entry.duration),
            ...(attribution ? { attribution } : {}),
          });
        }
        pruneLongTasks();
        inspectLongTasks();
      });
      observer.observe({ entryTypes: ["longtask"] });
    } catch {
      // Some WebViews expose PerformanceObserver without the longtask entry type.
    }
  }

  window.setInterval(() => {
    const now = performance.now();
    if (isHidden() || !isFocused()) {
      pendingResume = true;
    } else if (pendingResume) {
      pendingResume = false;
      visibleSince = now;
      focusedSince = now;
      longTasks.length = 0;
      lagSamples.length = 0;
      expected = now + 1000;
      eventLoopLagPrimed = false;
      return;
    }
    if (!pastGrace()) {
      expected = now + 1000;
      return;
    }
    if (!eventLoopLagPrimed) {
      expected = now + 1000;
      eventLoopLagPrimed = true;
      return;
    }
    const lagMs = Math.max(0, now - expected);
    expected = now + 1000;
    if (!shouldRecordEventLoopLagSample(isHidden(), now - visibleSince, isFocused(), now - focusedSince)) return;
    lagSamples.push(lagMs);
    if (lagSamples.length > MAX_LAG_SAMPLES) lagSamples.shift();
    if (shouldPromptForEventLoopLag(lagSamples, longTaskSummary(now))) {
      promptPerformanceReport(`event loop lag ${fmtNumber(lagMs)}ms`, lagMs);
    }
    maybePromptForHeapPressure();
  }, 1000);
}
