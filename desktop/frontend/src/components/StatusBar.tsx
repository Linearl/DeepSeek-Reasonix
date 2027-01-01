import { lazy, Suspense, useEffect, useRef, useState, type ReactNode } from "react";
import { Activity, CircleDollarSign, CircleGauge, Database, FileOutput, Folder, Gauge, GitBranch, HardDrive, Layers, Percent, PieChart, Puzzle, RefreshCw, Repeat, RotateCw, Server, Settings, Square, Timer, Unplug, Wallet, Zap, CircleAlert } from "lucide-react";
import { AnchoredPopover } from "./AnchoredPopover";
import { Tooltip } from "./Tooltip";
import { cacheHitPercentTone, cacheHitRatePercent, formatCacheHitRate, resolveContextDisplayMetrics } from "../lib/contextPanelUtils";
import { useI18n, type DictKey, type Translator } from "../lib/i18n";
import { summarizeMcpServers, type McpStatusSummary } from "../lib/mcpStatus";
import { resolveSessionCostReadout, resolveTurnCostReadout } from "../lib/costReadout";
import { normalizeStatusBarItems, type StatusBarItemId } from "../lib/statusBarItems";
import { useSessionMetricsSnapshot, type SessionMetricsSnapshot } from "../lib/sessionMetricsSnapshot";
import { formatDurationLabel } from "../lib/durationFormat";
import { isRemoteDegradedWarning, isRemoteHostKeyMismatch, isRemoteTerminalFailure, remoteConnectionErrorSummaryKey } from "../lib/remoteErrors";
import { planFiveHourExhausted, planPercentLabel, planUsageNoteText, planUsageReadout, planUsageTone, planWindowLabelKey } from "../lib/planUsage";
import { ensurePlanUsagePolling, usePlanUsageStore } from "../store/planUsage";
import { resetCountdown } from "../lib/opencodeGoUsage";
import type { ExtensionStatusEntry } from "../lib/useController";
import { type BackgroundRuntimeView, type BalanceInfo, type ContextInfo, type JobView, type RemoteConnectionStatus, type RemoteHostView, type UsageSourceStats, type WireUsage } from "../lib/types";
import { useMcpStatusStore } from "../store/mcpStatus";
import { useRemoteStore } from "../store/remote";

const LazyMcpFailureAdvicePopover = lazy(() =>
  import("./McpFailureAdvicePopover").then((m) => ({ default: m.McpFailureAdvicePopover })),
);
// tl2115: the key-mismatch dialog loads on first open. The mount component
// awaits the lazy module, then renders it inside Suspense — the async gap is
// observable (a microtask/rAF settle), so tests and users see the dialog
// without the chunk sitting in the initial shell bundle.
const LazyRemoteConnectionErrorDialog = lazy(() =>
  import("./RemoteConnectionErrorDialog").then((m) => ({ default: m.RemoteConnectionErrorDialog })),
);

function RemoteConnectionErrorDialogMount(props: {
  host: RemoteHostView;
  status: RemoteConnectionStatus;
  onClose: () => void;
  onManage?: () => void;
  onRetry?: () => void;
}) {
  const [phase, setPhase] = useState<"idle" | "loading" | "ready">("idle");
  useEffect(() => {
    let cancelled = false;
    setPhase("loading");
    void import("./RemoteConnectionErrorDialog").then(() => {
      if (!cancelled) setPhase("ready");
    });
    return () => {
      cancelled = true;
    };
  }, []);
  if (phase !== "ready") return null;
  return (
    <Suspense fallback={null}>
      <LazyRemoteConnectionErrorDialog
        host={props.host}
        status={props.status}
        onClose={props.onClose}
        onManage={props.onManage}
        onRetry={props.onRetry}
      />
    </Suspense>
  );
}

type StatusBarLabelStyle = "icon" | "text";

function formatRate(hit: number, miss: number): string | null {
  const pct = cacheHitRatePercent(hit, miss);
  return pct !== null ? pct.toFixed(1) : null;
}

// nowRate is the SINGLE-TURN prompt cache-hit % (latest turn) — the higher,
// steeper number on a non-compacting DeepSeek session. null when nothing yet.
function nowRate(u?: WireUsage): string | null {
  if (!u) return null;
  return formatRate(u.cacheHitTokens, u.cacheMissTokens);
}

// avgRate is the SESSION-AGGREGATE cache-hit % — Σhit/Σ(hit+miss) across every
// turn — but scoped to the EXECUTOR agent only: the wire session counters come
// from the main agent and exclude subagent/planner/auxiliary requests. It is
// only the pre-first-refresh fallback; the authoritative all-sources number is
// contextAvgRate below, so the "session average" label reports one scope.
function avgRate(u?: WireUsage): string | null {
  if (!u) return null;
  return formatRate(u.sessionCacheHitTokens, u.sessionCacheMissTokens);
}

// contextAvgRate computes the session-aggregate cache-hit % from ContextInfo
// cache tokens — the tab telemetry that accumulates ALL request sources
// (executor, subagents, planner, auxiliary calls), refreshed at turn
// boundaries. Preferred over avgRate: it matches the 会话费用 tooltip's
// "includes main model, subagents and auxiliary calls" scope.
function contextAvgRate(ctx: ContextInfo): string | null {
  return formatRate(ctx.cacheHitTokens ?? 0, ctx.cacheMissTokens ?? 0);
}

function rateValueClass(rate: string | null): string {
  if (rate === null) return "stat__value--empty";
  const tone = cacheHitPercentTone(Number.parseFloat(rate));
  if (tone === "good") return "statusbar__rate-value--good";
  if (tone === "notice") return "statusbar__rate-value--notice";
  if (tone === "warn") return "statusbar__rate-value--critical";
  return "";
}

function formatTokenCount(tokens?: number): string {
  if (typeof tokens !== "number" || tokens <= 0) return "-";
  return tokens.toLocaleString();
}

function formatTurnCount(turns: number | undefined, t: Translator): string {
  if (typeof turns !== "number" || turns < 0) return "-";
  return t(turns === 1 ? "history.turnOne" : "history.turnOther", { n: turns });
}
// tl1911 契约 C1：速率族估算值统一 `~` 前缀（真值裸值）——与子代理读数
// （~N tok/s）及压缩/run-strip 读数面同一符号族；token/费用计数芯片的 ≈
// 属另一既有标注族，不在此改（契约 docs/superpowers/specs/2026-12-01-
// tps-dual-caliber-contract.md）。
function formatTps(tps?: number | null, estimated = false): string | null {
  if (!tps || tps <= 0) return null;
  const prefix = estimated ? "~" : "";
  if (tps < 1) return `${prefix}<1 t/s`;
  return `${prefix}${Math.round(tps)} t/s`;
}

// tl1500: session elapsed for the status bar chip — same face as the overview
// card's fmtDuration (components/ContextPanel.tsx): ms<=0 stays "-", seconds
// quantize through lib/durationFormat so both surfaces render identical bands.
function formatSessionElapsed(ms: number | undefined, t: Translator): string {
  if (typeof ms !== "number" || !Number.isFinite(ms) || ms <= 0) return "-";
  return formatDurationLabel(Math.max(1, Math.round(ms / 1_000)), t);
}

function formatSessionRequests(count: number | undefined): string {
  return typeof count === "number" && Number.isFinite(count) && count > 0 ? String(count) : "-";
}

const STATUS_SOURCE_ORDER = ["executor", "planner", "subagent", "compaction", "classifier", "title"];

function sourceLabel(source: string, t: Translator): string {
  switch (source) {
    case "executor": return t("context.sourceExecutor");
    case "planner": return t("context.sourcePlanner");
    case "subagent": return t("context.sourceSubagent");
    case "compaction": return t("context.sourceCompaction");
    case "classifier": return t("context.sourceClassifier");
    case "title": return t("context.sourceTitle");
    default: return source;
  }
}

function sourceRows(sources?: Record<string, UsageSourceStats>): Array<{ source: string; stats: UsageSourceStats }> {
  return Object.entries(sources ?? {})
    .filter(([, stats]) =>
      (stats.requestCount ?? 0) > 0 ||
      (stats.promptTokens ?? 0) > 0 ||
      (stats.completionTokens ?? 0) > 0 ||
      (stats.cacheHitTokens ?? 0) > 0 ||
      (stats.cacheMissTokens ?? 0) > 0
    )
    .sort(([a], [b]) => {
      const ia = STATUS_SOURCE_ORDER.indexOf(a);
      const ib = STATUS_SOURCE_ORDER.indexOf(b);
      if (ia >= 0 || ib >= 0) return (ia >= 0 ? ia : STATUS_SOURCE_ORDER.length) - (ib >= 0 ? ib : STATUS_SOURCE_ORDER.length);
      return a.localeCompare(b);
    })
    .map(([source, stats]) => ({ source, stats }));
}

function sourceCacheTooltip(t: Translator, title: string, context: ContextInfo): ReactNode {
  const rows = sourceRows(context.sources);
  if (rows.length === 0) return title;
  return (
    <span className="statusbar__tooltip-stack">
      <span>{title}</span>
      {rows.map(({ source, stats }) => {
        const rate = formatCacheHitRate(stats.cacheHitTokens, stats.cacheMissTokens, { empty: t("context.cacheNotReported") });
        return (
          <span key={source}>
            {sourceLabel(source, t)}: {rate} · {t("context.sourceInput")} {formatTokenCount(stats.promptTokens)}
            {" · "}{t("context.sourceOutput")} {formatTokenCount(stats.completionTokens)}
            {" · "}{t("context.sourceRequests", { count: stats.requestCount ?? 0 })}
          </span>
        );
      })}
    </span>
  );
}

function MetricLabel({ style, icon, label }: { style: StatusBarLabelStyle; icon: ReactNode; label: string }) {
  return (
    style === "icon"
      ? <span className="stat__label stat__label--icon" role="img" aria-label={label}>{icon}</span>
      : <span className="stat__label stat__label--text">{label}</span>
  );
}

function compactPath(path?: string, fallback?: string): string {
  const value = (path || fallback || "").trim();
  if (!value) return "";
  const normalized = value.replace(/\\/g, "/");
  const homeMatch = normalized.match(/^~\/?(.+)?$/);
  const parts = (homeMatch ? homeMatch[1] ?? "" : normalized).split("/").filter(Boolean);
  if (parts.length === 0) return normalized;
  if (parts.length === 1) return parts[0];
  return `…/${parts.slice(-2).join("/")}`;
}

function workspaceTooltip(t: Translator, displayPath: string, workspacePath?: string, gitBranch?: string) {
  const workspace = (workspacePath || displayPath).trim();
  const branch = (gitBranch || "").trim();
  if (branch) {
    return (
      <span className="statusbar__tooltip-stack">
        {workspace && <span>{t("status.workspaceTitle")}: {workspace}</span>}
        {branch && <span>{t("status.gitBranchTitle")}: {branch}</span>}
      </span>
    );
  }
  return `${t("status.workspaceTitle")}: ${workspace}`;
}

export function StatusBar({
  context,
  usage,
  balance,
  sessionTurns,
  restartUpdateAvailable = false,
  onRestartUpdate,
  sessionTokens,
  turnTokens,
  lastTurnOutputTokens,
  lastTurnModelMs,
  lastTurnOutputEstimated = false,
  lastRequestTps,
  turnCost,
  turnCostByCurrency,
  turnRateBand,
  cost,
  currency,
  labelStyle = "icon",
  items,
  workspacePath,
  workspaceName,
  gitBranch,
  onConnectRemote,
  onDisconnectRemote,
  onManageRemote,
  onOpenRemote,
  onOpenRemoteWorkspace,
  onOpenMcp,
  remoteHosts = [],
  remoteStatuses = {},
  jobs = [],
  onCancelJob,
  onJobsRefresh,
  backgroundRuntimes = [],
  onCancelRuntimeJob,
  onRevealRuntime,
  extensionStatuses = [],
  tabId,
  sessionMetrics: sessionMetricsOverride,
}: {
  context: ContextInfo;
  usage?: WireUsage;
  balance?: BalanceInfo;
  running: boolean;
  sessionTurns?: number;
  sessionTokens?: number;
  turnTokens?: number;
  lastTurnOutputTokens?: number;
  lastTurnModelMs?: number;
  lastTurnOutputEstimated?: boolean;
  lastRequestTps?: number | null; // Null means the latest request was not measurable.
  turnCost?: number;
  turnCostByCurrency?: Record<string, number>;
  turnRateBand?: string;
  cost?: number;
  currency?: string;
  labelStyle?: StatusBarLabelStyle;
  items?: readonly string[];
  workspacePath?: string;
  workspaceName?: string;
  gitBranch?: string;
  onConnectRemote?: (host: RemoteHostView) => void;
  onDisconnectRemote?: (hostId: string) => void;
  onManageRemote?: () => void;
  /** Restart-and-update (task 81): the button shows only while the experiment is on. */
  restartUpdateAvailable?: boolean;
  onRestartUpdate?: () => void;
  onOpenRemote?: (hostId: string) => void;
  onOpenRemoteWorkspace?: (host: RemoteHostView) => void;
  // Task 559: opens the MCP management page when the failed-MCP chip is clicked.
  onOpenMcp?: () => void;
  remoteHosts?: RemoteHostView[];
  remoteStatuses?: Record<string, RemoteConnectionStatus>;
  jobs?: JobView[];
  onCancelJob?: (jobID: string) => Promise<boolean>;
  // Re-pulls the active tab's job table so the popover shows live elapsed and
  // the sub-agent TPS heartbeat (#9521) when it opens.
  onJobsRefresh?: () => void;
  backgroundRuntimes?: BackgroundRuntimeView[];
  onCancelRuntimeJob?: (tabID: string, jobID: string) => Promise<boolean>;
  onRevealRuntime?: (tabID: string) => Promise<void>;
  // Extension-published status surfaces (stage 8b2), one per surface key.
  extensionStatuses?: ExtensionStatusEntry[];
  // Task 666: the visible tab — the plan usage poll targets its current
  // model so the quota shown always belongs to the provider actually in use.
  tabId?: string;
  // tl1500: pre-fetched snapshot override for the session_requests/session_elapsed
  // chips. Present = the chips render from it and no ContextPanel read is made
  // (tests inject it; a future App-side feed can too). Absent = the gated
  // self-fetch in lib/sessionMetricsSnapshot applies.
  sessionMetrics?: SessionMetricsSnapshot;
}) {
  const { locale, t } = useI18n();
  const contextMetrics = resolveContextDisplayMetrics(context);
  const pct = !contextMetrics.readoutUnknown && contextMetrics.windowTokens > 0 ? contextMetrics.rawUsagePct : null;
  const compactPct = context.compactRatio ? contextMetrics.compactPct : null;
  const compactNear = pct !== null && compactPct !== null && pct >= Math.max(0, compactPct - 10);
  const compactReached = pct !== null && compactPct !== null && pct >= compactPct;
  const nowPct = nowRate(usage);
  // All-sources telemetry first; the executor-only live counters only bridge
  // the gap before the first ContextInfo refresh of a fresh session.
  const avgPct = contextAvgRate(context) ?? avgRate(usage);
  const turnEstimated = usage?.estimated === true;
  const sessionEstimated = context.estimated === true;
  const markEstimated = (value: string, estimated: boolean) => estimated && value !== "-" ? `≈${value}` : value;
  // tl1922 (Cost-A / Cost-B): unified projection via lib/costReadout.ts so
  // StatusBar matches ContextPanel, ContextWindowRing, and TabHoverCard.
  const turnCostReadout = resolveTurnCostReadout(
    { turnCost, turnCostByCurrency, currency, turnRateBand, usage, slot: "compact", appendRateBandText: true },
    t,
    locale,
  );
  const turnCostLabel = turnCostReadout.text;
  const displayWorkspacePath = (workspacePath || workspaceName || "").trim();
  const workspaceLabel = compactPath(displayWorkspacePath, workspaceName);
  const branchLabel = (gitBranch || "").trim();
  const workspaceTitle = workspaceTooltip(t, displayWorkspacePath, workspacePath, branchLabel);
  const turnLabel = formatTurnCount(sessionTurns, t);
  const tokenLabel = markEstimated(formatTokenCount(sessionTokens), sessionEstimated);
  const turnTokenLabel = markEstimated(formatTokenCount(turnTokens), turnEstimated);
  const sessionCostReadout = resolveSessionCostReadout(
    { context, sessionCost: cost, sessionCurrency: currency, slot: "compact", appendRateBandText: true },
    t,
    locale,
  );
  const statusCostLabel = sessionCostReadout.text;
  const turnCostTooltip = turnCostReadout.tooltip;
  const sessionCostTooltip = sessionCostReadout.tooltip;
  const balanceLabel = balance?.available && balance.display ? balance.display : "-";
  const balanceTitle = balance?.available
    ? (balance.detail
      ? `${t("status.balanceTitle")}: ${balance.detail}`
      : t("status.balanceTitle"))
    : t("status.balanceTitle");
  // Never paint the outgoing tab's quota before reportTab runs.
  const planView = usePlanUsageStore((s) => s.view);
  const planMatchesTab = usePlanUsageStore((s) => s.tabId === tabId);
  // Show failed or paused reads even without a usable snapshot.
  const planPaused = usePlanUsageStore((s) => s.paused);
  const planFailed = usePlanUsageStore((s) => s.failStreak > 0);
  const reportPlanUsageTab = usePlanUsageStore((s) => s.reportTab);
  useEffect(() => {
    ensurePlanUsagePolling();
  }, []);
  useEffect(() => {
    reportPlanUsageTab(tabId);
  }, [reportPlanUsageTab, tabId]);
  const { windows: planWindows, primary: planPrimary } = planUsageReadout(planView, planFailed || planPaused);
  const planTone = planUsageTone(planPrimary?.percent);
  const planExhausted = planWindows.length > 0 && planFiveHourExhausted(planView);
  const planNote = planUsageNoteText(planView?.note || (planFailed ? "network" : ""), t, planView?.provider);
  const tpsLabel = lastRequestTps === undefined
    ? formatTps(lastTurnOutputTokens && lastTurnModelMs ? lastTurnOutputTokens / (lastTurnModelMs / 1_000) : null, lastTurnOutputEstimated)
    : formatTps(lastRequestTps, Boolean(usage?.estimated));
  const formatUsageToken = (value: number) => `${usage?.estimated ? "≈" : ""}${value.toLocaleString()}`;
  const outputTokensLabel = usage && typeof usage.completionTokens === "number"
    ? formatUsageToken(usage.completionTokens)
    : "-";
  const cacheHit = usage?.cacheHitTokens;
  const cacheMiss = usage?.cacheMissTokens;
  const hasCacheTokens = typeof cacheHit === "number" || typeof cacheMiss === "number";
  const metricLabelStyle = labelStyle === "text" ? "text" : "icon";
  const visibleItems = normalizeStatusBarItems(items);
  // tl1500: the two session-metric chips read the SAME ContextPanel snapshot
  // as the right-dock overview card (identical RPC fields, no derived 口径).
  // The gated fetch runs only while one of them is visible and no snapshot
  // was injected — hidden chips cost zero IPC.
  const sessionMetricsVisible = visibleItems.includes("session_requests") || visibleItems.includes("session_elapsed");
  const liveSessionMetrics = useSessionMetricsSnapshot({
    tabId,
    enabled: sessionMetricsVisible && sessionMetricsOverride === undefined,
    activity: context,
  });
  const sessionMetrics = sessionMetricsOverride ?? liveSessionMetrics;
  const sessionRequestsLabel = formatSessionRequests(sessionMetrics?.requestCount);
  const sessionElapsedLabel = formatSessionElapsed(sessionMetrics?.elapsedMs, t);
  // Task 559: the MCP chip renders only while the fleet is not fully settled.
  // The null must happen at this record level — an element is always truthy, so
  // a null returned INSIDE the component would still leave an empty wrapper.
  const mcpServers = useMcpStatusStore((state) => state.servers);
  const mcpSummary = summarizeMcpServers(mcpServers);
  // A failed snapshot needs an exit even when the optional monitor is off.
  // Reuse this subscription without mounting the chip's polling effects.
  const mcpWarning = mcpSummary.state === "failed" && !visibleItems.includes("mcp")
    ? t("status.mcpFailed", { count: mcpSummary.failed }) : null;
  const cacheTooltip = sourceCacheTooltip(t, t("status.cacheTitle"), context);
  const avgCacheTooltip = sourceCacheTooltip(t, t("status.cacheAvgTitle"), context);
  const itemRenderers: Record<StatusBarItemId, ReactNode> = {
    workspace: branchLabel || workspaceLabel ? (
      <Tooltip label={workspaceTitle} className="statusbar__metric statusbar__metric--workspace">
        <span className="stat statusbar__workspace">
          <span className="stat__label stat__label--icon" aria-hidden="true">{branchLabel ? <GitBranch size={12} /> : <Folder size={12} />}</span>
          <b>{branchLabel || workspaceLabel}</b>
        </span>
      </Tooltip>
    ) : null,
    cache: (
      <Tooltip label={cacheTooltip} className="statusbar__metric statusbar__metric--cache">
        <span className="stat statusbar__cache">
          <MetricLabel style={metricLabelStyle} icon={<Percent size={12} />} label={t("status.cacheLabel")} />
          <b className={rateValueClass(nowPct) || undefined}>{nowPct !== null ? `${nowPct}%` : "-"}</b>
        </span>
      </Tooltip>
    ),
    cache_avg: (
      <Tooltip label={avgCacheTooltip} className="statusbar__metric statusbar__metric--avg">
        <span className="stat statusbar__avg">
          <MetricLabel style={metricLabelStyle} icon={<Activity size={12} />} label={t("status.cacheAvgLabel")} />
          <b className={rateValueClass(avgPct) || undefined}>{avgPct !== null ? `${avgPct}%` : "-"}</b>
        </span>
      </Tooltip>
    ),
    session_tokens: (
      <Tooltip label={t("status.sessionTokensTitle")} className="statusbar__metric statusbar__metric--tokens">
        <span className="stat statusbar__tokens">
          <MetricLabel style={metricLabelStyle} icon={<Database size={12} />} label={t("status.sessionTokensLabel")} />
          <b className={tokenLabel === "-" ? "stat__value--empty" : undefined}>{tokenLabel}</b>
        </span>
      </Tooltip>
    ),
    turn_tokens: (
      <Tooltip label={t("status.turnTokensTitle")} className="statusbar__metric statusbar__metric--turn-tokens">
        <span className="stat statusbar__turn-tokens">
          <MetricLabel style={metricLabelStyle} icon={<Zap size={12} />} label={t("status.turnTokensLabel")} />
          <b className={turnTokenLabel === "-" ? "stat__value--empty" : undefined}>{turnTokenLabel}</b>
        </span>
      </Tooltip>
    ),
    turn_cost: (
      <Tooltip label={turnCostTooltip} className="statusbar__metric statusbar__metric--turn-cost">
        <span className="stat statusbar__turn-cost">
          <MetricLabel style={metricLabelStyle} icon={<CircleDollarSign size={12} />} label={t("status.turnCostLabel")} />
          <b className={turnCostReadout.isEmpty ? "stat__value--empty" : undefined}>{turnCostLabel}</b>
        </span>
      </Tooltip>
    ),
    session_turns: (
      <Tooltip label={t("status.sessionTurnsTitle")} className="statusbar__metric statusbar__metric--turns">
        <span className="stat statusbar__turns">
          <MetricLabel style={metricLabelStyle} icon={<RefreshCw size={12} />} label={t("status.sessionTurnsLabel")} />
          <b className={turnLabel === "-" ? "stat__value--empty" : undefined}>{turnLabel}</b>
        </span>
      </Tooltip>
    ),
    turn_tps: (
      <Tooltip label={t("status.tpsTitle")} className="statusbar__metric statusbar__metric--tps">
        <span className="stat statusbar__tps">
          <MetricLabel style={metricLabelStyle} icon={<Gauge size={12} />} label={t("status.tpsLabel")} />
          <b className={tpsLabel === null ? "stat__value--empty" : undefined}>{tpsLabel ?? "-"}</b>
        </span>
      </Tooltip>
    ),
    turn_output_tokens: (
      <Tooltip label={t("status.outputTokensTitle")} className="statusbar__metric statusbar__metric--output-tokens">
        <span className="stat statusbar__output-tokens">
          <MetricLabel style={metricLabelStyle} icon={<FileOutput size={12} />} label={t("status.outputTokensLabel")} />
          <b className={outputTokensLabel === "-" ? "stat__value--empty" : undefined}>{outputTokensLabel}</b>
        </span>
      </Tooltip>
    ),
    turn_cache_tokens: (
      <Tooltip label={t("status.cacheTokensTitle")} className="statusbar__metric statusbar__metric--cache-tokens">
        <span className="stat statusbar__cache-tokens">
          <MetricLabel style={metricLabelStyle} icon={<HardDrive size={12} />} label={t("status.cacheTokensLabel")} />
          {hasCacheTokens ? (
            <>
              <span>{t("status.cacheHitShort")} </span><b>{formatUsageToken(typeof cacheHit === "number" && cacheHit > 0 ? cacheHit : 0)}</b>
              <span className="statusbar__cache-sep">|</span>
              <span>{t("status.cacheMissShort")} </span><b>{formatUsageToken(typeof cacheMiss === "number" && cacheMiss > 0 ? cacheMiss : 0)}</b>
            </>
          ) : (
            <b className="stat__value--empty">-</b>
          )}
        </span>
      </Tooltip>
    ),
    context: (
      <Tooltip label={t("status.ctxTitle")} className="statusbar__metric statusbar__metric--ctx">
        <span className="stat statusbar__ctx">
          <MetricLabel style={metricLabelStyle} icon={<CircleGauge size={12} />} label={t("status.ctxLabel")} />
          <b className={pct === null && !contextMetrics.readoutUnknown ? "stat__value--empty" : undefined}>
            {contextMetrics.readoutUnknown ? t("context.readoutUnknown") : pct !== null ? `${pct}%` : "-"}
          </b>
        </span>
      </Tooltip>
    ),
    compact: (
      <Tooltip label={t("status.compactTitle")} className="statusbar__metric statusbar__metric--compact">
        <span className="stat statusbar__compact">
          <MetricLabel style={metricLabelStyle} icon={<Layers size={12} />} label={t("status.compactLabel")} />
          <b
            className={[
              compactPct === null ? "stat__value--empty" : undefined,
              compactReached ? "statusbar__compact-value--critical" : compactNear ? "statusbar__compact-value--warn" : undefined,
            ].filter(Boolean).join(" ") || undefined}
          >
            {compactPct !== null ? `${compactPct}%` : "-"}
          </b>
        </span>
      </Tooltip>
    ),
    cost: (
      <Tooltip label={sessionCostTooltip} className="statusbar__metric statusbar__metric--cost">
        <span className="stat statusbar__cost">
          <MetricLabel style={metricLabelStyle} icon={<CircleDollarSign size={12} />} label={t("status.costLabel")} />
          <b className={sessionCostReadout.isEmpty ? "stat__value--empty" : undefined}>{statusCostLabel}</b>
        </span>
      </Tooltip>
    ),
    balance: (
      <Tooltip label={balanceTitle} className="statusbar__metric statusbar__metric--balance">
        <span className="stat stat--balance statusbar__balance">
          <MetricLabel style={metricLabelStyle} icon={<Wallet size={12} />} label={t("status.balanceLabel")} />
          <b className={balanceLabel === "-" ? "stat__value--empty" : undefined}>{balanceLabel}</b>
        </span>
      </Tooltip>
    ),
    plan: !planMatchesTab || (!planView?.supported && !planPaused && !planFailed) ? null : (
      <Tooltip
        label={
          <span className="statusbar__tooltip-stack">
            <span>{t("status.planTitle")}{planView?.provider ? `: ${planView.provider}${planView.region ? ` (${planView.region.toUpperCase()})` : ""}` : ""}</span>
            {planWindows.map((w) => (
              <span key={w.window}>
                {t(planWindowLabelKey(w.window) as DictKey)}: {planPercentLabel(w.percent)}
                {w.resetsAt ? ` · ${t("planUsage.resetsIn")} ${resetCountdown(w.resetsAt, Date.now(), t) || "—"}` : ""}
              </span>
            ))}
            {planExhausted && <span>{t("planUsage.exhausted")}</span>}
            {!planPrimary && !planPaused && <span>{planNote || t("planUsage.note.empty")}</span>}
            {planPaused && <span>{t("planUsage.pausedShort")}</span>}
          </span>
        }
        className="statusbar__metric statusbar__metric--plan"
      >
        <span className="stat stat--plan statusbar__plan">
          <MetricLabel style={metricLabelStyle} icon={<PieChart size={12} />} label={t("status.planLabel")} />
          <b className={planTone ? `plan-usage__alert statusbar__plan-value--${planTone}` : undefined}>
            {planTone && <CircleAlert size={12} aria-hidden="true" />}
            {planPrimary && planPrimary.window !== "five_hour" && `${t(planWindowLabelKey(planPrimary.window) as DictKey)} `}
            {planPrimary ? planPercentLabel(planPrimary.percent) : planPaused ? t("planUsage.pausedShort") : "—"}
          </b>
        </span>
      </Tooltip>
    ),
    mcp: mcpSummary.state === "hidden" ? null : <McpStatusBarItem summary={mcpSummary} onOpen={onOpenMcp} />,
    // tl1500: 对话请求数 / 运行时间 — same numbers as the overview card's
    // 会话指标 card; empty reads stay "-" (stat__value--empty) like the
    // other telemetry chips.
    session_requests: (
      <Tooltip label={t("status.requestsTitle")} className="statusbar__metric statusbar__metric--requests">
        <span className="stat statusbar__requests">
          <MetricLabel style={metricLabelStyle} icon={<Repeat size={12} />} label={t("status.requestsLabel")} />
          <b className={sessionRequestsLabel === "-" ? "stat__value--empty" : undefined}>{sessionRequestsLabel}</b>
        </span>
      </Tooltip>
    ),
    session_elapsed: (
      <Tooltip label={t("status.elapsedTitle")} className="statusbar__metric statusbar__metric--elapsed">
        <span className="stat statusbar__elapsed">
          <MetricLabel style={metricLabelStyle} icon={<Timer size={12} />} label={t("status.elapsedLabel")} />
          <b className={sessionElapsedLabel === "-" ? "stat__value--empty" : undefined}>{sessionElapsedLabel}</b>
        </span>
      </Tooltip>
    ),
  };
  const renderedItems = visibleItems
    .map((id) => ({ id, node: itemRenderers[id] }))
    .filter(({ node }) => node !== null && node !== undefined && node !== false);
  const statusbarRef = useRef<HTMLDivElement>(null);
  // React's onWheel is a passive listener, so preventDefault() there would be
  // a no-op (plus a console warning). Register a native non-passive listener
  // instead so wheel-panning the status bar also stops page scroll.
  useEffect(() => {
    const el = statusbarRef.current;
    if (!el) return;
    const onWheel = (e: WheelEvent) => {
      if (e.ctrlKey || e.deltaX || el.scrollWidth <= el.clientWidth) return;
      e.preventDefault();
      el.scrollLeft += e.deltaY;
    };
    el.addEventListener("wheel", onWheel, { passive: false });
    return () => el.removeEventListener("wheel", onWheel);
  }, []);
  return (
    <div
      className={`statusbar statusbar--${metricLabelStyle}`}
      ref={statusbarRef}
      role="region"
      aria-label={t("status.barSummary")}
      tabIndex={0}
    >
      <div className="statusbar__group statusbar__group--items">
        {mcpWarning && (
          <span className="statusbar__warning" role="status">
            {onOpenMcp ? (
              <button type="button" className="stat statusbar__mcp statusbar__mcp--failed"
                aria-label={`${mcpWarning} · ${t("status.openMcpSettings")}`}
                title={t("status.openMcpSettings")} onClick={onOpenMcp}>
                <CircleAlert size={12} aria-hidden="true" />
                <b>{mcpWarning}</b>
              </button>
            ) : <span className="stat statusbar__mcp statusbar__mcp--failed">{mcpWarning}</span>}
          </span>
        )}
        <RemoteStatusBarChip
          hosts={remoteHosts}
          statuses={remoteStatuses}
          onOpen={onOpenRemote}
          onOpenWorkspace={onOpenRemoteWorkspace}
          onConnect={onConnectRemote}
          onDisconnect={onDisconnectRemote}
          onManage={onManageRemote}
        />
        {restartUpdateAvailable && (
          <button
            type="button"
            className="statusbar__jobs-trigger"
            title={t("status.restartUpdateTitle")}
            aria-label={t("status.restartUpdateTitle")}
            onClick={() => onRestartUpdate?.()}
          >
            <RotateCw size={12} aria-hidden="true" />
            <span>{t("status.restartUpdate")}</span>
          </button>
        )}
        <JobsStatusBarChip
          jobs={jobs}
          activeJobsRemote={false}
          onCancelJob={onCancelJob}
          onJobsRefresh={onJobsRefresh}
          runtimes={backgroundRuntimes}
          onCancelRuntimeJob={onCancelRuntimeJob}
          onRevealRuntime={onRevealRuntime}
        />
        <ExtensionStatusBarChips statuses={extensionStatuses} />
        {renderedItems.map(({ id, node }) => (
          <span className="statusbar__item" data-statusbar-item={id} key={id}
            data-warning={(id === "mcp" && mcpSummary.state === "failed") || undefined}>
            {node}
          </span>
        ))}
      </div>
    </div>
  );
}

// ExtensionStatusBarChips renders extension-published status surfaces next to
// the built-in chips. A surface persists until the owning sidecar replaces it
// (same surface key) or the runtime rebuilds; severity drives the accent color.
function ExtensionStatusBarChips({ statuses }: { statuses: ExtensionStatusEntry[] }) {
  const { t } = useI18n();
  if (statuses.length === 0) return null;
  return (
    <>
      {statuses.map((status) => {
        const severity = status.severity === "error" ? "error" : status.severity === "warn" ? "warn" : "info";
        const pct = typeof status.progress === "number" ? Math.round(Math.max(0, Math.min(1, status.progress)) * 100) : undefined;
        return (
          <span className="statusbar__item" data-statusbar-item="extension" key={`${status.pluginId}:${status.surfaceId}`}>
            <Tooltip
              label={
                <span className="statusbar__tooltip-stack">
                  <span>{t("status.extensionTitle")}: {status.pluginId}</span>
                  {status.detail ? <span>{status.detail}</span> : null}
                  {pct !== undefined ? <span>{t("ext.card.progress")}: {pct}%</span> : null}
                </span>
              }
            >
              <span className={`stat statusbar__extension statusbar__extension--${severity}`}>
                <Puzzle size={12} aria-hidden="true" />
                <span className="statusbar__extension-label">{status.label}</span>
                {pct !== undefined ? <b>{pct}%</b> : null}
              </span>
            </Tooltip>
          </span>
        );
      })}
    </>
  );
}

// Task 559: MCP connection chip body — mounted only while the fleet is not
// fully settled: a spinner with "连接中 n/N" while servers are connecting, a
// clickable ⚠ "MCP 失败 m" entry when any failed. Whether to render at all is
// decided in StatusBar's item record (hidden when everything is connected).
// tl1481: a failed-fleet click opens the failure-advice popover (suggestions
// per failure kind, then raw error details one hop down); the management
// page stays reachable from the popover footer, so the display itself and
// the reachable actions are unchanged — only the click now drills first.
function McpStatusBarItem({ summary, onOpen }: { summary: McpStatusSummary & { state: "connecting" | "failed" }; onOpen?: () => void }) {
  const { t } = useI18n();
  const refresh = useMcpStatusStore((state) => state.refresh);
  const servers = useMcpStatusStore((state) => state.servers);
  // tl1496b（两裁定·失败有界）：连续失败达上限后 store 置 paused——固定节拍
  // 停发，快照冻结在最后一次成功读数，tooltip 追加暂停标注；单发路径（焦点
  // 重查 / 重挂载 / 管理页发布）不被 paused 拦截，任一次成功即恢复节拍。
  const mcpPaused = useMcpStatusStore((state) => state.paused);
  const [adviceOpen, setAdviceOpen] = useState(false);
  const adviceAnchorRef = useRef<HTMLButtonElement>(null);
  const failedServers = servers.filter((server) => server.status === "failed");
  // Controlled refresh: a fixed cadence only while the chip is visible
  // (connecting polls faster than a failed fleet). Nothing polls per
  // conversation turn; the store additionally floors overlapping re-reads.
  // tl1496b: the cadence itself is bounded — paused issues zero timed calls
  // and only the mount/focus single-shots re-verify.
  const pollMs = summary.state === "connecting" ? 2500 : 10000;
  useEffect(() => {
    void refresh();
    if (mcpPaused) return undefined;
    const id = window.setInterval(() => void refresh(), pollMs);
    return () => window.clearInterval(id);
  }, [pollMs, refresh, mcpPaused]);
  useEffect(() => {
    // tl1496b: a paused cadence still needs an escape hatch that does not
    // wait for a settings-page publish — one single-shot re-verify per
    // window focus; a success clears the store's pause, a failure keeps it.
    const onFocus = () => {
      if (useMcpStatusStore.getState().paused) void refresh();
    };
    window.addEventListener("focus", onFocus);
    return () => window.removeEventListener("focus", onFocus);
  }, [refresh]);
  useEffect(() => {
    // A fleet that settles (or a snapshot without failures) must not leave an
    // advice popover anchored to a chip that no longer renders.
    if (failedServers.length === 0) setAdviceOpen(false);
  }, [failedServers.length]);
  if (summary.state === "failed") {
    const title = t("status.mcpFailedTitle");
    return (
      <>
        <Tooltip label={<span className="statusbar__tooltip-stack"><span>{title}</span>{mcpPaused && <span>{t("status.mcpPaused")}</span>}</span>} className="statusbar__metric">
          <button
            ref={adviceAnchorRef}
            type="button"
            className="stat statusbar__mcp statusbar__mcp--failed"
            onClick={() => setAdviceOpen((value) => !value)}
            aria-haspopup="dialog"
            aria-expanded={adviceOpen}
            aria-label={title}
            title={title}
          >
            <CircleAlert size={12} aria-hidden="true" />
            <b>{t("status.mcpFailed", { count: summary.failed })}</b>
          </button>
        </Tooltip>
        {adviceOpen && (
          <Suspense fallback={null}>
            <LazyMcpFailureAdvicePopover
              open={adviceOpen}
              anchorRef={adviceAnchorRef}
              onClose={() => setAdviceOpen(false)}
              servers={failedServers}
              onOpenManager={onOpen}
            />
          </Suspense>
        )}
      </>
    );
  }
  const connectingTitle = t("status.mcpConnectingTitle", { connected: summary.connected, total: summary.total });
  return (
    <Tooltip label={<span className="statusbar__tooltip-stack"><span>{connectingTitle}</span>{mcpPaused && <span>{t("status.mcpPaused")}</span>}</span>} className="statusbar__metric">
      <span className="stat statusbar__mcp" title={connectingTitle}>
        <RefreshCw size={12} aria-hidden="true" className="statusbar__mcp-spinner" />
        <b>{t("status.mcpConnecting", { connecting: summary.connecting, total: summary.total })}</b>
      </span>
    </Tooltip>
  );
}

// tl1924: job elapsed routes through the unified three-locale formatDurationLabel
// (same band contract as the status bar's session elapsed chip).
function formatJobElapsed(startedAt: number, now: number, t: Translator): string {
  const total = Math.max(0, Math.floor((now - startedAt) / 1000));
  return formatDurationLabel(total, t);
}

function JobsStatusBarChip({
  jobs,
  activeJobsRemote,
  onCancelJob,
  onJobsRefresh,
  runtimes,
  onCancelRuntimeJob,
  onRevealRuntime,
}: {
  jobs: JobView[];
  activeJobsRemote: boolean;
  onCancelJob?: (jobID: string) => Promise<boolean>;
  onJobsRefresh?: () => void;
  runtimes: BackgroundRuntimeView[];
  onCancelRuntimeJob?: (tabID: string, jobID: string) => Promise<boolean>;
  onRevealRuntime?: (tabID: string) => Promise<void>;
}) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [stopping, setStopping] = useState<Set<string>>(() => new Set());
  const [now, setNow] = useState(() => Date.now());
  const triggerRef = useRef<HTMLButtonElement>(null);
  // Live elapsed + TPS heartbeat: refresh the job table when the popover
  // opens and every second while it stays open (a cheap in-memory read), so
  // the elapsed clock ticks and the sub-agent TPS stays fresh (#9521).
  useEffect(() => {
    if (!open) return;
    const tick = () => {
      onJobsRefresh?.();
      setNow(Date.now());
    };
    tick();
    const timer = window.setInterval(tick, 1000);
    return () => window.clearInterval(timer);
  }, [open, onJobsRefresh]);
  const groups = runtimes.filter((runtime) => runtime.running || runtime.pendingPrompt || runtime.jobs.length > 0);
  // BackgroundRuntimes is process-local, while jobs from the active controller
  // snapshot may come from another runtime. Keep both sources visible.
  if (jobs.length > 0 && (activeJobsRemote || !groups.some((runtime) => runtime.jobs.length > 0))) {
    groups.push({ tabId: "", title: "", detached: false, running: false, pendingPrompt: false, jobs });
  }
  const totalActivity = groups.reduce(
    (total, runtime) => total + Math.max(1, runtime.jobs.length),
    0,
  );

  useEffect(() => {
    if (totalActivity === 0) setOpen(false);
  }, [totalActivity]);
  if (totalActivity === 0) return null;

  const stop = async (tabID: string, jobID: string) => {
    const key = `${tabID}:${jobID}`;
    const handler = tabID ? onCancelRuntimeJob : onCancelJob;
    if (!handler || stopping.has(key)) return;
    setStopping((current) => new Set(current).add(key));
    try {
      if (tabID && onCancelRuntimeJob) await onCancelRuntimeJob(tabID, jobID);
      else if (onCancelJob) await onCancelJob(jobID);
    } finally {
      setStopping((current) => {
        const next = new Set(current);
        next.delete(key);
        return next;
      });
    }
  };

  return (
    <span className="statusbar__jobs">
      <button
        ref={triggerRef}
        type="button"
        className="statusbar__jobs-trigger"
        aria-label={`${t("status.jobsTitle")}: ${t("status.jobs", { n: totalActivity })}`}
        aria-expanded={open}
        aria-haspopup="dialog"
        title={t("status.jobsTitle")}
        onClick={() => setOpen((value) => !value)}
      >
        <Activity size={12} aria-hidden="true" />
        <b>{totalActivity}</b>
      </button>
      <AnchoredPopover open={open} anchorRef={triggerRef} onClose={() => setOpen(false)} className="jobs-popover" align="start">
        <section role="dialog" aria-label={t("status.jobsTitle")}>
          <header className="jobs-popover__header">{t("status.jobsTitle")}</header>
          <div className="jobs-popover__list">
            {groups.map((runtime) => (
              <div className="jobs-popover__runtime" key={runtime.tabId || "active"}>
                {runtime.tabId && (
                  <div className="jobs-popover__runtime-header">
                    <strong>{runtime.title || t("runtime.unknownTask")}</strong>
                    {onRevealRuntime && (
                      <button type="button" className="btn btn--secondary btn--small" onClick={() => void onRevealRuntime(runtime.tabId)}>
                        {t("status.jobOpenTask")}
                      </button>
                    )}
                  </div>
                )}
                {runtime.jobs.length === 0 && (
                  <div className="jobs-popover__job">
                    <span className="jobs-popover__copy">
                      <strong>{runtime.pendingPrompt ? t("status.runtimePendingPrompt") : t("status.runtimeRunning")}</strong>
                    </span>
                  </div>
                )}
                {runtime.jobs.map((job) => {
                  const pending = stopping.has(`${runtime.tabId}:${job.id}`);
                  const canStop = runtime.tabId ? Boolean(onCancelRuntimeJob) : Boolean(onCancelJob);
                  return (
                    <div className="jobs-popover__job" key={`${runtime.tabId}:${job.id}`}>
                      <span className="jobs-popover__copy">
                        {/* tl1250: the status bar jobs popover hover card reads
                            job.detail (the untruncated full text shipped
                            alongside the display-sized label since tl1033);
                            jobs without one fall back to the label. */}
                        <Tooltip label={job.detail || job.label || job.kind} wrap fill>
                          <strong>{job.label || job.kind}</strong>
                        </Tooltip>
                        <small>
                          {job.kind} · {job.status}
                          {open ? ` · ${formatJobElapsed(job.startedAt, now, t)}` : ""}
                          {/* tl2053 B1：读数恒显（subagentTps 开关退役，false 分支删除）。 */}
                          {job.tps ? ` · ~${job.tps} tok/s` : ""}
                        </small>
                      </span>
                      <button
                        type="button"
                        className="btn btn--primary btn--small jobs-popover__stop"
                        disabled={pending || !canStop}
                        onClick={() => void stop(runtime.tabId, job.id)}
                      >
                        <Square size={11} aria-hidden="true" />
                        {pending ? t("status.jobStopping") : t("status.jobStop")}
                      </button>
                    </div>
                  );
                })}
              </div>
            ))}
          </div>
        </section>
      </AnchoredPopover>
    </span>
  );
}

// This entry remains visible whenever an SSH host is configured. The popover
// owns quick connection actions; remote files and services live in the dock.
const REMOTE_STATE_SEVERITY: Record<string, number> = {
  error: 5,
  reconnecting: 4,
  pending_hostkey: 4,
  pending_secret: 4,
  connecting: 3,
  degraded: 2,
  connected: 1,
  stopped: 0,
};

function RemoteStatusBarChip({
  hosts,
  statuses,
  onOpen,
  onOpenWorkspace,
  onConnect,
  onDisconnect,
  onManage,
}: {
  hosts: RemoteHostView[];
  statuses: Record<string, RemoteConnectionStatus>;
  onOpen?: (hostId: string) => void;
  onOpenWorkspace?: (host: RemoteHostView) => void;
  onConnect?: (host: RemoteHostView) => void;
  onDisconnect?: (hostId: string) => void;
  onManage?: () => void;
}) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [detailHostId, setDetailHostId] = useState<string | null>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const revealRequest = useRemoteStore((state) => state.statusPopoverRequest);
  const clearRevealRequest = useRemoteStore((state) => state.clearStatusPopoverRequest);

  useEffect(() => {
    if (!revealRequest || !hosts.some((host) => host.id === revealRequest.hostId)) return;
    setOpen(true);
    clearRevealRequest(revealRequest);
  }, [clearRevealRequest, hosts, revealRequest]);

  if (hosts.length === 0) return null;

  const entries = hosts.map((host) => statuses[host.id] ?? { hostId: host.id, state: "stopped" as const });
  const worst = entries.reduce((a, b) => {
    const aSeverity = isRemoteTerminalFailure(a) ? 6 : REMOTE_STATE_SEVERITY[a.state] ?? 0;
    const bSeverity = isRemoteTerminalFailure(b) ? 6 : REMOTE_STATE_SEVERITY[b.state] ?? 0;
    return bSeverity > aSeverity ? b : a;
  });
  const worstHost = hosts.find((host) => host.id === worst.hostId) ?? hosts[0];
  const triggerState = isRemoteTerminalFailure(worst) ? "error" : worst.state;
  const triggerStatus = isRemoteTerminalFailure(worst) ? t("remote.status.failed") : t(`remote.status.${worst.state}`);
  const idleDisconnected = worst.state === "stopped" && !worst.error;
  const triggerLabel = idleDisconnected ? t("remote.statusBar.disconnected") : t("remote.statusBar.summary", { host: worstHost.label, status: triggerStatus });
  const triggerText = idleDisconnected ? "SSH" : triggerState === "connected" ? worstHost.label : triggerLabel;

  return (
    <span className="statusbar__remote-wrap">
      <button
        ref={triggerRef}
        type="button"
        className={`statusbar__remote remote-chip remote-chip--${triggerState}${idleDisconnected ? " statusbar__remote--idle" : ""}`}
        onClick={() => setOpen((value) => !value)}
        aria-label={triggerLabel}
        aria-haspopup="dialog"
        aria-expanded={open}
        title={triggerLabel}
      >
        {triggerState === "connected" ? <span className="statusbar__remote-state-dot" aria-hidden="true" /> : <Server size={11} aria-hidden="true" />}
        <span className="statusbar__remote-label">{triggerText}</span>
      </button>
      <AnchoredPopover
        open={open}
        anchorRef={triggerRef}
        onClose={() => setOpen(false)}
        className="remote-switcher"
        align="start"
      >
        <section role="dialog" aria-label={t("remote.switcher.title")}>
          <header className="remote-switcher__header">{t("remote.switcher.title")}</header>
          <div className="remote-switcher__section-label">{t("remote.switcher.hosts")}</div>
          <div className="remote-switcher__hosts">
            {hosts.map((host) => {
              const status = statuses[host.id] ?? { hostId: host.id, state: "stopped" as const };
              const connected = status.state === "connected" || status.state === "degraded";
              const busy = status.state === "connecting" || status.state === "reconnecting" || status.state === "pending_hostkey" || status.state === "pending_secret";
              const terminalFailure = isRemoteTerminalFailure(status);
              const degradedWarning = isRemoteDegradedWarning(status);
              const stateClass = terminalFailure ? "error" : status.state;
              const stateLabel = terminalFailure ? t("remote.status.failed") : t(`remote.status.${status.state}`);
              const errorSummary = status.error ? t(remoteConnectionErrorSummaryKey(status), { host: host.label }) : "";
              const target = `${host.user ? `${host.user}@` : ""}${host.host}${host.port && host.port !== 22 ? `:${host.port}` : ""}`;
              return (
                <div className={`remote-switcher__host remote-switcher__host--${stateClass}`} key={host.id}>
                  <button
                    type="button"
                    className="remote-switcher__host-main"
                    onClick={() => {
                      setOpen(false);
                      onOpen?.(host.id);
                    }}
                  >
                    <span className={`remote-switcher__state remote-switcher__state--${stateClass}`} aria-hidden="true" />
                    <span className="remote-switcher__copy">
                      <strong>{host.label}</strong>
                      <small>{stateLabel} · {host.defaultWorkspace || target}</small>
                    </span>
                  </button>
                    <span className="remote-switcher__actions">
                    <button
                      type="button"
                      className="btn btn--small btn--primary"
                      disabled={busy}
                      onClick={() => {
                        if (connected) {
                          setOpen(false);
                          onOpenWorkspace?.(host);
                        } else {
                          setOpen(false);
                          onConnect?.(host);
                        }
                      }}
                    >
                      {connected ? t("remote.openWorkspace") : busy ? stateLabel : terminalFailure ? t("remote.error.retry") : t("remote.connectAndOpen")}
                    </button>
                    {connected && (
                      <button
                        type="button"
                        className="remote-switcher__disconnect"
                        onClick={() => onDisconnect?.(host.id)}
                        aria-label={t("remote.disconnectHost", { host: host.label })}
                        title={t("remote.disconnect")}
                      >
                        <Unplug size={13} aria-hidden="true" />
                      </button>
                    )}
                  </span>
                  {(terminalFailure || degradedWarning) && (
                    <div className={`remote-switcher__error-card ${degradedWarning ? "remote-switcher__error-card--warning" : ""}`} role="alert">
                      <strong>{t(degradedWarning ? "remote.status.degraded" : "remote.status.failed")}</strong>
                      <span>{errorSummary}</span>
                      <div className="remote-switcher__error-actions">
                        <button
                          type="button"
                          className="btn btn--secondary btn--small"
                          onClick={() => {
                            setOpen(false);
                            setDetailHostId(host.id);
                          }}
                        >
                          {t(isRemoteHostKeyMismatch(status) ? "remote.error.hostKeyDetails" : "remote.error.details")}
                        </button>
                        <button
                          type="button"
                          className="btn btn--secondary btn--small"
                          onClick={() => {
                            setOpen(false);
                            onManage?.();
                          }}
                        >
                          {t("remote.error.manage")}
                        </button>
                      </div>
                    </div>
                  )}
                </div>
              );
            })}
          </div>
          <button
            type="button"
            className="remote-switcher__manage"
            onClick={() => {
              setOpen(false);
              onManage?.();
            }}
          >
            <Settings size={13} aria-hidden="true" />
            {t("remote.switcher.manage")}
          </button>
        </section>
      </AnchoredPopover>
      {detailHostId && (() => {
        const host = hosts.find((item) => item.id === detailHostId);
        const status = statuses[detailHostId];
        if (!host || !status?.error) return null;
        return (
          <RemoteConnectionErrorDialogMount
            host={host}
            status={status}
            onClose={() => setDetailHostId(null)}
            onManage={onManage}
            onRetry={() => onConnect?.(host)}
          />
        );
      })()}
    </span>
  );
}
