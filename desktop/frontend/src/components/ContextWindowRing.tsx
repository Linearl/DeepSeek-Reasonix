import { useCallback, useEffect, useRef, useState } from "react";
import { ChevronRight } from "lucide-react";
import { app } from "../lib/bridge";
import { contextWindowPercentages } from "../lib/contextWindow";
import { contextReadoutSourceResolved, contextReadoutSourceKey } from "../lib/contextPanelUtils";
import { useI18n } from "../lib/i18n";
import type { DictKey } from "../locales/en";
import { formatMoneyBuckets, formatMoneyLocalized } from "../lib/money";
import { formatDurationLabel } from "../lib/durationFormat";
import { appendRateBand, rateBandLabel } from "../lib/costRateBand";
import type { BalanceInfo, ContextInfo, ContextPanelInfo } from "../lib/types";
import { AnchoredPopover } from "./AnchoredPopover";
import { useConfirmDialog } from "./ConfirmDialog";
import { contextWindowStatus, formatCacheHitRate } from "../lib/contextPanelUtils";
import { compositionSegments, compositionThreeSections, isOpencodeGoProvider, requestContextOverview } from "../lib/contextGaugePopup";
import {
  OPENCODE_GO_OFFICIAL_BASE,
  OPENCODE_GO_WINDOW_KEYS,
  resetCountdown,
  usageNoteText,
  type OpenCodeGoUsageResult,
} from "../lib/opencodeGoUsage";

// tl1224 阶段二：明细视图勾选状态按 tabId 会话内保持（切走再切回不丢；
// 不跨应用重启持久化——显示偏好不值得进存储）。模块级 Map 即可：组件随
// tab 卸载重建，Map 与应用同生命周期。
const detailViewByTab = new Map<string, boolean>();

// tl1224 阶段二：能力目录注入的 64KB 警告线（与 Go 侧
// capability.DirectoryWarnBytes 同源的字面量；字节口径，非 token）。
const DIRECTORY_WARN_BYTES = 64 * 1024;

// tl1736: 对称防抖窗口——tl1239③ 只治「勾选后浮层重定位」的浮层侧 leave，
// 普通打开路径同样存在遮挡回路：浮层（或其数据异步加载后 AnchoredPopover
// 自动重定位）覆盖指针所在环带 → 浏览器对静止指针补发 mouseleave →
// onLeave 120ms 后关 → 指针重新 enter → 200ms 后再开，形成出现-消失回路
// （实测周期 ~300ms；靠右时浮层向左展开不压指针故不断路）。浮层打开瞬间
// 武装对称护栏：窗口内触发区 leave 被忽略，窗口后真移出照常关（防永久
// 锁死）。N 值标定见 tl1736 报告：400ms 覆盖「open 后数据回来重定位」的
// 补发窗口（enter 延迟 200ms + 本地 IPC 加载尾部）并留余量，与 tl1239③
// 豁免窗同值。
const OPEN_LEAVE_GUARD_MS = 400;

interface ContextWindowRingProps {
  turnMetrics?: { elapsed: string; tokens: string | null; tps: string | null };
  enabled?: boolean;
  context?: ContextInfo;
  tabId?: string;
  turnCost?: number;
  turnRateBand?: string;
  currency?: string;
  cacheHitTokens?: number;
  cacheMissTokens?: number;
  balance?: BalanceInfo;
}

const RING = 18;
const RING_R = (RING - 2) / 2;
const RING_C = 2 * Math.PI * RING_R;

function fmtCompact(n: number): string {
  if (n <= 0) return "0";
  if (n >= 1_000_000) return (n / 1_000_000).toFixed(1).replace(/\.0$/, "") + "M";
  if (n >= 1_000) return (n / 1_000).toFixed(1).replace(/\.0$/, "") + "k";
  return String(Math.round(n));
}

// tl1299：运行时长改走统一格式化（≥1h → "H小时M分S秒"，≥1d → "D天H小时"），
// 替代旧的无小时形态（长回合曾显示 "4507分46秒"）。ms<=0 的 "-" 兜底保持；
// 与 ContextPanel 同名函数仅取整口径不同（此处 floor、彼处 round），维持原状。
function fmtDuration(ms: number, t: ReturnType<typeof useI18n>['t']): string {
  if (ms <= 0) return "-";
  const totalSeconds = Math.floor(ms / 1000);
  return formatDurationLabel(totalSeconds, t);
}

// Task 442: the quota cards reuse the settings card's window labels — same
// wire keys (rolling/weekly/monthly), same subscription, one wording.
const QUOTA_WINDOW_LABEL: Record<string, DictKey> = {
  rolling: "settings.opencodeGoUsage.window.rolling",
  weekly: "settings.opencodeGoUsage.window.weekly",
  monthly: "settings.opencodeGoUsage.window.monthly",
};

// tl1730（方案块1）: turn-cache authority/shadow 对照判决——权威=usage 事件
// 线的实时对（上下文环显示的唯一来源），对照=ContextPanelInfo 快照对（遥测
// 时钟，只作 debug 级对照，永不参与显示、永不取均值）。返回值即处置结果：
//   "none"    快照对未上报（无对照可做）；
//   "absent"  权威对未上报（新会话首轮桥接窗——已记录的正常空窗，不告警）；
//   "agree"   两钟一致 → debug 对照行；
//   "diverge" 两钟分歧 → 结构化告警（console 双通道：debug 对照 + warn 分歧，
//              同 reportShellLabelFlap「slog + 可见信号」形态），显示仍用
//              权威值——读数分歧要可见，不可调和。
export type TurnCacheShadowVerdict = "none" | "absent" | "agree" | "diverge";

export function reportTurnCacheShadow(
  authority: { hit: number; miss: number },
  shadow: { hit: number; miss: number } | null,
): TurnCacheShadowVerdict {
  if (!shadow || shadow.hit + shadow.miss <= 0) return "none";
  if (authority.hit + authority.miss <= 0) return "absent";
  if (authority.hit === shadow.hit && authority.miss === shadow.miss) {
    console.debug("[context-ring] turn cache shadow check agrees with the live event pair", { authority, shadow });
    return "agree";
  }
  console.warn(
    "[context-ring] turn cache authority/shadow mismatch — display keeps the live event pair",
    {
      authority,
      shadow,
      action: "displaying the event pair",
      hint: "if the ring rate disagrees with the status bar chip, please report it",
    },
  );
  return "diverge";
}

export function ContextWindowRing({ enabled = true, context, tabId, turnCost, turnRateBand, currency, cacheHitTokens, cacheMissTokens, balance, turnMetrics }: ContextWindowRingProps) {
  const { locale, t } = useI18n();
  const [open, setOpen] = useState(false);
  const [info, setInfo] = useState<ContextPanelInfo | null>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const loadingTabRef = useRef<string | null>(null);
  const requestSeq = useRef(0);
  const enterTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const leaveTimer = useRef<ReturnType<typeof setTimeout> | null>(null);

  const used = context?.used ?? 0;
  const windowTokens = context?.window ?? 0;
  const usagePercentages = contextWindowPercentages(used, windowTokens);
  const rawUsagePct = usagePercentages.raw;
  const usagePct = usagePercentages.display;
  const compactRatio = context?.compactRatio && context.compactRatio > 0 ? context.compactRatio : 0.80;
  const compactPct = Math.round(compactRatio * 100);
  const status = contextWindowStatus(rawUsagePct, compactPct);

  const loadInfo = useCallback((force = false) => {
    if (!enabled || !tabId) return;
    if (!force && loadingTabRef.current === tabId) return;
    const requestTab = tabId;
    const seq = requestSeq.current + 1;
    requestSeq.current = seq;
    loadingTabRef.current = requestTab;
    app.ContextPanel(requestTab).then((next) => {
      if (requestSeq.current === seq) setInfo(next);
    }).catch(() => {}).finally(() => {
      if (requestSeq.current === seq) loadingTabRef.current = null;
    });
  }, [enabled, tabId]);

  // tl1379 功能层：重置会话费用入口——费用记账清零、token 统计不动。
  // 破坏性动作走既有确认框；确认后立即重拉 ContextPanel 让读数归零上屏。
  const { confirm, dialog: resetCostDialog } = useConfirmDialog();
  const [resettingCost, setResettingCost] = useState(false);
  const requestResetCost = useCallback(async () => {
    if (!tabId || resettingCost) return;
    const confirmed = await confirm({
      title: t("context.sessionCostResetTitle"),
      message: t("context.sessionCostResetMessage"),
      confirmLabel: t("context.sessionCostResetConfirm"),
      cancelLabel: t("common.cancel"),
      tone: "danger",
    });
    if (!confirmed) return;
    setResettingCost(true);
    try {
      await app.ClearSessionCostForTab(tabId);
      loadInfo(true);
    } finally {
      setResettingCost(false);
    }
  }, [confirm, resettingCost, tabId, t, loadInfo]);

  // Reset when tabId changes so an older panel request cannot paint a new session.
  useEffect(() => {
    requestSeq.current += 1;
    loadingTabRef.current = null;
    setInfo(null);
    if (!enabled) setOpen(false);
  }, [enabled, tabId]);

  // Task 442: the quota cards are provider-conditional — shown whenever the
  // session's provider is opencode-go (a lab switch would make this a feature
  // flag; it is not one). One query per provider while the popup is open; the
  // settings card keeps owning refresh, this popup shows the snapshot it read
  // when it opened. A provider without an opencode-go half issues no call.
  const [quota, setQuota] = useState<OpenCodeGoUsageResult | null>(null);
  const quotaProviderRef = useRef<string | null>(null);
  const providerName = info?.providerName ?? "";
  const quotaEligible = isOpencodeGoProvider(providerName);

  useEffect(() => {
    if (!quotaEligible) {
      quotaProviderRef.current = null;
      setQuota(null);
      return;
    }
    if (!open || quotaProviderRef.current === providerName) return;
    quotaProviderRef.current = providerName;
    let cancelled = false;
    app.GetOpenCodeGoUsage(OPENCODE_GO_OFFICIAL_BASE)
      .then((result) => {
        if (!cancelled) setQuota(result);
      })
      .catch(() => {
        // Network/parse failures degrade to the same note the settings card
        // shows — the popup never throws out of a quota read.
        if (!cancelled) setQuota({ tiers: [], note: "failed" });
      });
    return () => {
      cancelled = true;
    };
  }, [open, providerName, quotaEligible]);

  // Task 442: the segmented bar reads the host's composition; absent when the
  // host predates the accessor, and then the whole block hides.
  const segments = compositionSegments(info?.composition);
  // tl1224 阶段二：协议三大段明细视图——勾选「明细」才启用；默认视图（平铺
  // 四项）零改动。目录块超 64KB 警告线时圆环与浮层着警告色（被动可见，无
  // 弹窗、无档位、无闩锁）。
  const [detailView, setDetailView] = useState(() => (tabId ? detailViewByTab.get(tabId) === true : false));
  useEffect(() => {
    setDetailView(tabId ? detailViewByTab.get(tabId) === true : false);
  }, [tabId]);
  const toggleDetailView = useCallback((checked: boolean) => {
    if (tabId) detailViewByTab.set(tabId, checked);
    setDetailView(checked);
  }, [tabId]);
  const sections = detailView ? compositionThreeSections(info?.composition) : [];
  const directoryBytes = info?.composition?.directoryBytes ?? 0;
  const overInjectLine = directoryBytes > DIRECTORY_WARN_BYTES;
  const injectPct = windowTokens > 0 ? Math.min(100, (DIRECTORY_WARN_BYTES / windowTokens) * 100) : 0;

  useEffect(() => () => {
    requestSeq.current += 1;
    if (enterTimer.current != null) clearTimeout(enterTimer.current);
    if (leaveTimer.current != null) clearTimeout(leaveTimer.current);
  }, []);

  // tl1736: 对称防抖（窗口常量 OPEN_LEAVE_GUARD_MS 见模块级定义）。
  const openLeaveGuardUntil = useRef(0);
  const armOpenLeaveGuard = useCallback(() => {
    openLeaveGuardUntil.current = Date.now() + OPEN_LEAVE_GUARD_MS;
  }, []);

  const onEnter = useCallback(() => {
    if (enterTimer.current != null) clearTimeout(enterTimer.current);
    if (leaveTimer.current != null) clearTimeout(leaveTimer.current);
    loadInfo();
    enterTimer.current = setTimeout(() => {
      armOpenLeaveGuard();
      setOpen(true);
    }, 200);
  }, [loadInfo, armOpenLeaveGuard]);

  const onLeave = useCallback(() => {
    // tl1736: 浮层打开后 N ms 内忽略触发区 leave（对称防抖，堵遮挡回路）。
    if (Date.now() < openLeaveGuardUntil.current) return;
    if (enterTimer.current != null) clearTimeout(enterTimer.current);
    leaveTimer.current = setTimeout(() => setOpen(false), 120);
  }, []);

  const onPopoverEnter = useCallback(() => {
    if (leaveTimer.current != null) clearTimeout(leaveTimer.current);
  }, []);

  // tl1239③: 勾选「明细」会让浮层内容高度变化（平铺↔三段式），AnchoredPopover
  // 自动重定位可能把浮层从指针下方移开——浏览器对静止指针补发 mouseleave，
  // 面板被误关、必须重新 hover。勾选交互（按下/按键）后短暂忽略 mouseleave
  // 关闭；之后真移出时的下一次 mouseleave 照常关闭。勾选状态本身按 tabId
  // 保持（tl1224 既有机制，此处只治「被误关」）。
  const detailToggleGuardUntil = useRef(0);
  const guardDetailToggle = useCallback(() => {
    detailToggleGuardUntil.current = Date.now() + 400;
  }, []);

  const onPopoverLeave = useCallback(() => {
    if (Date.now() < detailToggleGuardUntil.current) return;
    setOpen(false);
  }, []);

  // tl1730（方案块1 前端落地）: the per-turn cache rate has ONE authority —
  // the live event pair the composer receives from the usage stream (the same
  // numbers the status bar's turn chip reads). The hover-time ContextPanelInfo
  // snapshot no longer bridges silently: the old per-field `??` could mix a
  // live hit with a stale miss inside one rate, and the snapshot's telemetry
  // clock could contradict the live chips. No live pair reported → "-"
  // (honest absence), never a snapshot value. Ring rendering untouched (the
  // popover readout row only).
  const turnCacheHit = cacheHitTokens ?? 0;
  const turnCacheMiss = cacheMissTokens ?? 0;
  const turnCacheRate = formatCacheHitRate(turnCacheHit, turnCacheMiss);
  // tl1730 对照读数：旧第二来源（ContextPanelInfo 快照对，遥测时钟）降级为
  // debug 级对照——不参与显示、不取均值；弹层打开且权威对已上报时比对一次，
  // 分歧发结构化告警（console debug 对照行 + warn 分支行，同
  // reportShellLabelFlap 双通道形态）。权威对缺席（新会话首轮桥接窗）是已
  // 记录的正常空窗，不告警。
  const shadowHit = info?.cacheHitTokens ?? 0;
  const shadowMiss = info?.cacheMissTokens ?? 0;
  const shadowHasPair = shadowHit + shadowMiss > 0;
  useEffect(() => {
    if (!enabled || !open) return;
    reportTurnCacheShadow({ hit: turnCacheHit, miss: turnCacheMiss }, shadowHasPair ? { hit: shadowHit, miss: shadowMiss } : null);
  }, [enabled, open, turnCacheHit, turnCacheMiss, shadowHasPair, shadowHit, shadowMiss]);

  if (!enabled) return null;

  const compactTokens = windowTokens > 0 ? Math.round(windowTokens * compactRatio) : 0;
  const tokensToCompact = compactTokens > used ? compactTokens - used : 0;
  const ringOffset = RING_C * (1 - usagePct / 100);
  // 任务1025: 读数来源标记——「实测」=上次响应已校准；「估算」=新会话首轮/
  // 切 provider 首轮。与右栏容量卡同一权威值口径与标记。
  // tl1752 单源收口：maintenance.readoutMeasured 与环读数（used，同一锚覆盖
  // 链）同源——重启后锚自盘回读即翻「实测」；旧后端回退 legacy observedPrompt。
  const observedPrompt = info?.contextBudget?.observedPrompt ?? context?.contextBudget?.observedPrompt ?? context?.maintenance?.contextBudget?.observedPrompt ?? 0;
  const readoutSource = contextReadoutSourceResolved(context?.maintenance?.readoutMeasured, observedPrompt);
  const readoutSourceLabel = t(contextReadoutSourceKey(readoutSource));
  const readoutSourceTitle = t("context.readoutSourceTitle");
  const elapsed = info?.elapsedMs && info.elapsedMs > 0 ? fmtDuration(info.elapsedMs, t) : undefined;
  const quoteStatus = info?.sessionCostQuote?.displayStatus;
  const sessionCostBucketed = quoteStatus === "bucketed" || info?.sessionCostQuote?.aggregateMode === "currency_buckets";
  const sessionCostFallback = quoteStatus === "fallback_original";
  const sessionCostComplete = (sessionCostFallback || info?.sessionCostComplete !== false) && quoteStatus !== "unavailable";
  // tl1379 口径：无定价按 0 段是权威金额——0 也要上屏。tl1386：显示简化，
  // 弹层不再给 partial 态单独的「含 N 条无定价按 0」行标签（并入估算行），
  // 0 元权威总额渲染 ¥0.00 而非「≈-」；数据层（partialPricedCount）不动。
  const sessionCostPartial = quoteStatus === "partial_priced" || (info?.sessionCostQuote?.partialPricedCount ?? 0) > 0;
  // tl1556: 混合币种吞数字修复——bucketed 时用分桶金额逐币种上屏
  // （"≈$0.01 + ¥0.85"），数字不再被静态「多币种」标签整体替换。
  const sessionCostBucketsLabel = sessionCostBucketed
    ? formatMoneyBuckets(info?.sessionCostQuote?.originalTotals, { locale })
    : undefined;
  const sessionCostRaw = info?.sessionCostQuote?.selected
    ? Number(info.sessionCostQuote.selected.amount)
    : info?.sessionCost;
  const sessionCostCurrency = info?.sessionCostQuote?.selected?.currency || info?.sessionCurrency;
  const sessionCost =
    sessionCostBucketed
      ? sessionCostBucketsLabel && sessionCostBucketsLabel !== "-"
        ? `≈${sessionCostBucketsLabel}`
        : undefined
      : sessionCostComplete && typeof sessionCostRaw === "number" && (sessionCostRaw > 0 || ((sessionCostPartial || info?.sessionCostQuote?.complete === true) && info?.sessionCostQuote?.selected))
        ? `≈${(sessionCostRaw > 0
            ? formatMoneyLocalized(sessionCostRaw, sessionCostCurrency, { locale })
            : formatMoneyLocalized(0, sessionCostCurrency, { locale, fractionDigits: 2 })
          ).replace(/^≈/, "")}`
        : undefined;
  const sessionCostHint =
    info?.sessionBillingMode === "subscription_equivalent"
        ? "payg_equivalent"
        : sessionCostFallback
          ? "fallback_original"
        : sessionCost
          ? "estimated"
        : undefined;
  const turnCostLabel = appendRateBand(formatMoneyLocalized(turnCost, info?.sessionCurrency || currency, { locale, empty: "dash" }), turnRateBand, t);
  const sessionCostLabel = sessionCost ? appendRateBand(sessionCost, info?.sessionCostQuote?.rateBand, t) : undefined;
  const turnRateBandTitle = rateBandLabel(turnRateBand, t) ? t("billing.rateBand.tooltip") : undefined;
  const sessionRateBandTitle = rateBandLabel(info?.sessionCostQuote?.rateBand, t) ? t("billing.rateBand.tooltip") : undefined;

  return (
    <>
      <button
        ref={triggerRef}
        type="button"
        className={`context-ring${open ? " context-ring--open" : ""} context-ring--${status.tone}${overInjectLine ? " context-ring--overinject" : ""}`}
        onMouseEnter={onEnter}
        onMouseLeave={onLeave}
        onFocus={onEnter}
        onBlur={onLeave}
        onClick={() => {
          if (enterTimer.current != null) clearTimeout(enterTimer.current);
          if (leaveTimer.current != null) clearTimeout(leaveTimer.current);
          loadInfo();
          armOpenLeaveGuard();
          setOpen(true);
        }}
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-label={t("context.windowUsageSummary", { used: String(used), window: String(windowTokens), pct: rawUsagePct })}
      >
        <svg width={RING} height={RING} viewBox={`0 0 ${RING} ${RING}`} className="context-ring__svg">
          <circle className="context-ring__track" cx={RING / 2} cy={RING / 2} r={RING_R} fill="none" strokeWidth={2} />
          <circle
            className="context-ring__arc"
            cx={RING / 2} cy={RING / 2} r={RING_R}
            fill="none" strokeWidth={2}
            strokeLinecap="round"
            strokeDasharray={RING_C}
            strokeDashoffset={ringOffset}
            transform={`rotate(-90 ${RING / 2} ${RING / 2})`}
          />
        </svg>
        <span className="context-ring__percent">{rawUsagePct}%</span>
      </button>
      <AnchoredPopover
        open={open}
        anchorRef={triggerRef}
        onClose={() => {
          if (enterTimer.current != null) clearTimeout(enterTimer.current);
          setOpen(false);
        }}
        className={`context-ring-popover context-ring-popover--${status.tone}${overInjectLine ? " context-ring-popover--overinject" : ""} composer-menu-surface`}
        align="end"
        placement="auto"
      >
        <div className="context-ring-popover__inner" role="dialog" aria-label={t("context.windowUsageSummary", { used: String(used), window: String(windowTokens), pct: rawUsagePct })} onMouseEnter={onPopoverEnter} onMouseLeave={onPopoverLeave}>
          <div className="context-ring-popover__header">
            <span className="context-ring-popover__title">
              {fmtCompact(used)} / {fmtCompact(windowTokens)}
            </span>
            {/* 任务1025: 读数来源标记——「实测」/「估算」，与右栏容量卡同一口径。 */}
            <span className="context-ring-popover__readout-source" title={readoutSourceTitle}>
              {readoutSourceLabel}
            </span>
            <span className="context-ring-popover__pct">{rawUsagePct}%</span>
            {/* tl1239①: 明细开关移到头部行右端空白处（用户验收反馈：色条下方
                独立行不顺手）。仅在有构成数据时出现（与明细视图同进退）；
                勾选行为与会话内状态保持逻辑不变。 */}
            {(segments.length > 0 || sections.length > 0) && (
              <label
                className="context-composition__detail-toggle context-composition__detail-toggle--header"
                title={t("context.detailToggleTitle")}
                onMouseDown={guardDetailToggle}
                onKeyDown={guardDetailToggle}
              >
                <input
                  type="checkbox"
                  className="context-composition__detail-checkbox"
                  data-testid="composition-detail-toggle"
                  checked={detailView}
                  onChange={(event) => toggleDetailView(event.currentTarget.checked)}
                />
                <span>{t("context.detailToggle")}</span>
              </label>
            )}
          </div>
          <div className="context-ring-popover__gauge">
            <div className="context-ring-popover__bar">
              <span className="context-ring-popover__fill" style={{ width: `${usagePct}%` }} />
              <span className="context-ring-popover__mark context-ring-popover__mark--compact" style={{ left: `${compactPct}%` }} title={t("context.windowCompactThresholdTitle")} />
              <span className="context-ring-popover__mark context-ring-popover__mark--attention" style={{ left: `30%` }} />
              {/* tl1224 阶段二：64K 注入警告线刻度——复用距压缩刻度的视觉语言；
                  目录块字节（非 token）与 64KB 警告线比较，超线时圆环变色。 */}
              {directoryBytes > 0 && (
                <span
                  className={`context-ring-popover__mark context-ring-popover__mark--inject${overInjectLine ? " context-ring-popover__mark--inject-over" : ""}`}
                  style={{ left: `${injectPct}%` }}
                  title={t("context.injectMarkTitle", { size: fmtCompact(directoryBytes), line: "64k" })}
                />
              )}
            </div>
          </div>
          {/* tl1224 阶段二：明细开关原置于此（tl1239① 移至头部行右端）。
              US-A：默认视图（未勾选）= 现状平铺四项零改动；US-B：勾选后切协议
              三大段（横线分割+彩色子项）。无构成数据时整块隐藏。 */}
          {(segments.length > 0 || sections.length > 0) && (
            <div className="context-composition" role="group" aria-label={t("context.compositionTitle")}>
              {detailView ? (
                <div className="context-composition__sections" data-testid="composition-sections">
                  <div className="context-composition__bar" aria-hidden="true">
                    {sections.map((section) => (
                      <span
                        key={section.key}
                        className={`context-composition__seg context-composition__seg--section-${section.key}`}
                        style={{ width: `${section.share}%` }}
                      />
                    ))}
                  </div>
                  {sections.map((section) => (
                    <div className="context-composition__section" key={section.key}>
                      <div className="context-composition__section-head">
                        <span className={`context-composition__dot context-composition__dot--section-${section.key}`} aria-hidden="true" />
                        <span className="context-composition__section-name">{t(section.labelKey)}</span>
                        <span className="context-composition__tokens">{fmtCompact(section.tokens)}</span>
                        <span className="context-composition__share">{section.share.toFixed(1)}%</span>
                      </div>
                      <ul className="context-composition__section-items">
                        {section.items.map((item) => (
                          <li className="context-composition__section-item" key={item.key}>
                            <span className={`context-composition__dot context-composition__dot--item-${item.key}`} aria-hidden="true" />
                            {/* tl1239④: 跨会话记忆行挂内容源解释（用户读成「跨会话
                                消息」；Go 侧归属确为 BackgroundDataBlock 记忆索引）。 */}
                            <span
                              className="context-composition__label"
                              title={item.titleKey ? t(item.titleKey) : undefined}
                            >
                              {t(item.labelKey)}
                            </span>
                            <span className="context-composition__tokens">{fmtCompact(item.tokens)}</span>
                            <span className="context-composition__share">{item.share.toFixed(1)}%</span>
                          </li>
                        ))}
                      </ul>
                    </div>
                  ))}
                </div>
              ) : (
                <>
              <div className="context-composition__bar" aria-hidden="true">
                {segments.map((seg) => (
                  <span
                    key={seg.key}
                    className={`context-composition__seg context-composition__seg--${seg.key}`}
                    style={{ width: `${seg.share}%` }}
                  />
                ))}
              </div>
              <ul className="context-composition__legend">
                {segments.map((seg) => (
                  <li className="context-composition__legend-item" key={seg.key}>
                    <span className={`context-composition__dot context-composition__dot--${seg.key}`} aria-hidden="true" />
                    <span className="context-composition__label">{t(seg.labelKey)}</span>
                    <span className="context-composition__tokens">{fmtCompact(seg.tokens)}</span>
                    <span className="context-composition__share">{seg.share.toFixed(1)}%</span>
                  </li>
                ))}
              </ul>
                </>
              )}
            </div>
          )}
          <div className="context-ring-popover__rows">
            <div className="context-ring-popover__row">
              <span className="context-ring-popover__label">{t("context.windowCompactDistance")}</span>
              <span className="context-ring-popover__value">{fmtCompact(tokensToCompact)}</span>
            </div>
            {info?.requestCount != null && info.requestCount > 0 && (
              <div className="context-ring-popover__row">
                <span className="context-ring-popover__label">{t("context.requests")}</span>
                <span className="context-ring-popover__value">{info.requestCount}</span>
              </div>
            )}
            {elapsed && (
              <div className="context-ring-popover__row">
                <span className="context-ring-popover__label">{t("context.sessionTime")}</span>
                <span className="context-ring-popover__value">{elapsed}</span>
              </div>
            )}
            {turnMetrics && <div className="context-ring-popover__turn-metrics" title={t("composer.runStripEstimateHint")}>
              {[[t("context.turnTime"), turnMetrics.elapsed], [t("status.tpsLabel"), turnMetrics.tps], [t("status.turnTokensLabel"), turnMetrics.tokens]].map(([label, value]) => value && (
                <div className="context-ring-popover__row" key={label}>
                  <span className="context-ring-popover__label">{label}</span>
                  <span className="context-ring-popover__value">{value}</span>
                </div>
              ))}
            </div>}
            <div className="context-ring-popover__row">
              <span className="context-ring-popover__label">{t("status.cacheLabel")}</span>
              <span className="context-ring-popover__value">{turnCacheRate}</span>
            </div>
            {/* Task 442: the session-wide average sits beside the per-turn
                number — one is "this request", this one is "the session". */}
            <div className="context-ring-popover__row">
              <span className="context-ring-popover__label">{t("context.avgCacheHitRate")}</span>
              <span className="context-ring-popover__value">
                {formatCacheHitRate(info?.sessionCacheHitTokens ?? 0, info?.sessionCacheMissTokens ?? 0)}
              </span>
            </div>
            {turnCost != null && turnCost > 0 && (
              <div className="context-ring-popover__row">
                <span className="context-ring-popover__label">{t("status.turnCostLabel")}</span>
                <span className="context-ring-popover__value" title={turnRateBandTitle}>{turnCostLabel}</span>
              </div>
            )}
            {sessionCostLabel && (
              <div className="context-ring-popover__row">
                <span className="context-ring-popover__label">
                  {sessionCostHint === "payg_equivalent"
                    ? t("context.sessionCostPaygEquivalent")
                    : sessionCostHint === "fallback_original"
                      ? t("context.sessionCostFallback")
                    : t("context.sessionCostEstimated")}
                </span>
                <span className="context-ring-popover__value" title={sessionRateBandTitle}>{sessionCostLabel}</span>
              </div>
            )}
            {!sessionCost && sessionCostBucketed && (
              <div className="context-ring-popover__row">
                <span className="context-ring-popover__label">{t("context.sessionCost")}</span>
                <span className="context-ring-popover__value">{t("context.sessionCostBucketed")}</span>
              </div>
            )}
            {!sessionCost && !sessionCostBucketed && info?.sessionCostComplete === false && (
              <div className="context-ring-popover__row">
                <span className="context-ring-popover__label">{t("context.sessionCostEstimated")}</span>
                <span className="context-ring-popover__value">—</span>
              </div>
            )}
            {balance?.available && balance.display && (
              <div className="context-ring-popover__row">
                <span className="context-ring-popover__label">{t("status.balanceLabel")}</span>
                <span className="context-ring-popover__value context-ring-popover__value--accent">{balance.display}</span>
              </div>
            )}
          </div>
          {/* Task 442: multi-channel quota cards. Only opencode-go has a
              quota endpoint today, and it shows only for its own providers —
              the card list grows when another channel gains a data source. */}
          {quotaEligible && quota && quota.tiers.length > 0 && (
            <div className="context-quota" role="group" aria-label={t("context.quotaTitle")}>
              <div className="context-quota__head">{t("context.quotaTitle")}</div>
              <div className="context-quota__cards">
                {OPENCODE_GO_WINDOW_KEYS.map((windowKey) => {
                  const tier = quota.tiers.find((candidate) => candidate.window === windowKey);
                  if (!tier) return null;
                  const used = tier.percent ?? null;
                  const left = used == null ? null : Math.max(0, Math.round(100 - used));
                  const labelKey: DictKey = QUOTA_WINDOW_LABEL[windowKey] ?? "settings.opencodeGoUsage.window.monthly";
                  return (
                    <div className="context-quota__card" key={windowKey} data-window={windowKey}>
                      <span className="context-quota__window">{t(labelKey)}</span>
                      <span className="context-quota__value">
                        {left == null ? "—" : `${t("context.quotaRemaining")} ${left}%`}
                      </span>
                      <span className="context-quota__resets">
                        {tier.resetsAt
                          ? `${t("settings.opencodeGoUsage.resetsIn")} ${resetCountdown(tier.resetsAt, Date.now(), t) || "—"}`
                          : ""}
                      </span>
                    </div>
                  );
                })}
              </div>
            </div>
          )}
          {quotaEligible && quota && quota.tiers.length === 0 && quota.note && (
            <p className="context-quota__note">{usageNoteText(quota.note, t)}</p>
          )}
          <button
            type="button"
            className="context-ring-popover__more"
            onClick={() => {
              requestContextOverview();
              setOpen(false);
            }}
          >
            <span>{t("context.moreDetail")}</span>
            <ChevronRight size={12} aria-hidden="true" />
          </button>
          <button
            type="button"
            className="context-ring-popover__reset"
            onClick={() => { void requestResetCost(); }}
            disabled={resettingCost}
          >
            <span>{t("context.sessionCostReset")}</span>
          </button>
        </div>
      </AnchoredPopover>
      {resetCostDialog}
    </>
  );
}
