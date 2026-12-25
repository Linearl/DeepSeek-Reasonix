import { saveModelSettings, isModelSettingsResult } from "../lib/modelSettings";
import { scrollBehavior } from "../lib/motion";
import { ModelSettingHelp } from "./ModelSettingHelp";
import { SettingsOptions } from "./SettingsOptions";
import { SettingsSelect } from "./SettingsSelect";
import { providerProtocolLabel, providerProtocolChoices } from "../lib/providerProtocol";
import { providerSupportsServerWebSearch } from "../lib/providerSearch";
import { providerDefaultLabel, providerDisplayLabel } from "../lib/providerLabel";
import { formatBytes, formatTokens } from "../lib/format";
import { formatModelCompactTrigger, formatModelNameOnly, formatModelRefFull, parseModelRef } from "../lib/modelRefLabel";
import { CopyButton } from "./CopyButton";
import { reportFrontendLog } from "../lib/frontendLog";

// tl1496b（provider-poll 同类面 扩展·两裁定）：设置页两个状态轮询面的失败
// 有界档位——连续失败达上限即暂停定时重查（tick 零调用），单发路径（事件/
// 焦点/保存后 reload）恢复。与 planUsage 刀①的 PLAN_USAGE_FAILURE_LIMIT=3
// 同档。
const MODEL_APPLICATION_FAILURE_LIMIT = 3;
const BOT_RUNTIME_FAILURE_LIMIT = 3;

export { providerSupportsServerWebSearch } from "../lib/providerSearch";
import { ManagementPageShell } from "./ManagementPageShell";
import { useProviderT as useT } from "../lib/providerSettingsLocale";
import type { ModelDetailsDraft } from "./ProviderModelDialog";
import { normalizedEffortSelection } from "../lib/providerModelDraft";
import { ConnectionTitle } from "./ConnectionTitle";
import { ProviderConnections } from "./ProviderConnections";
import { catalogForPreset } from "../lib/providerCatalog";
import { ProviderCatalogPicker, type CatalogChoice } from "./ProviderCatalogPicker";
import { Eye, EyeOff, Files } from "lucide-react";
import { lazy, memo, Suspense, startTransition, useCallback, useDeferredValue, useEffect, useId, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type ReactNode } from "react";
import { flushSync } from "react-dom";
// tl 1134：实验室二级 chunk 拆分——外壳/注册表/布局归一自本文件下沉；实验室面板改为二级 chunk 按需加载。
import { SettingsPageShell, settingsTabLabel, type SectionProps } from "./SettingsPageShell";
import { LAB_LAYOUT_FOR_SEARCH, type ExperimentFeatureId } from "../lab/labPaneRegistry";
import { normalizeDesktopLayoutStyle, type DesktopLayoutStyle } from "../lib/desktopLayoutStyle";
const ExperimentalSection = lazy(() => import("./ExperimentalLabSection").then((module) => ({ default: module.ExperimentalSection })));
import { ArrowRight, Bell, Check, CheckCircle2, ChevronDown, ChevronUp, CircleDollarSign, Clipboard, ExternalLink, Activity, KeyRound, Languages, ListChecks, Loader2, Monitor, MoreHorizontal, PanelBottom, PanelTop, Play, Power, QrCode, RefreshCw, Send, ShieldCheck, SlidersHorizontal, Trash2, Volume2 } from "lucide-react";
import { asArray } from "../lib/array";
import { ShellInterpreterFields } from "./SettingsShellSupport";
import { CHANNEL_ICONS } from "./channelIcons";
import { botAccessEntryCount, botAccessReady, botConnectionCredentialSummary, botConnectionLabel, botConnectionScopeLabel, botConnectionSecretEnv, botConnectionSecretPatch, botInstallTargetForConnection, botInstallTargetMatchesConnection, botTargetHint, botTargetLabel, diagnosticMessage, diagnosticReportDetail, firstConnectionRemote, formatInstallTimeLeft, formatInstallUserCode, qqBotAdded, type BotInstallTarget, type BotOfficialInstallTarget } from "./botConnectionSettings";
import { app, COMPACT_RATIO_MAX_PERCENT, COMPACT_RATIO_MIN_PERCENT, onRuntimeRebuilt, openExternal } from "../lib/bridge";
import { FORK_CHANGELOG_URL, FORK_NEW_ISSUE_URL, FORK_OPEN_ISSUES_URL } from "../lib/forkLinks";
import { ForkReleasesList } from "./ForkReleasesList";
import { useRevealLocation } from "../lib/revealLocation";
import { takeSettingsViewPrefetch, invalidateSettingsViewPrefetch } from "../lib/settingsPrefetch";
import { beginSettingsLoadTimeline, noteSettingsDataReady, noteSettingsFirstPaint, noteSettingsResponseArrived, reportSlowSettingsAttribution, SETTINGS_SLOW_OPEN_MS, type SettingsLoadTimeline } from "../lib/settingsLoadTimeline";
import { settingsLoadRetry } from "../lib/settingsLoadRetry";
import { normalizeLangPref, useI18n, type DictKey, type LangPref } from "../lib/i18n";
import { createLatestRequestGate, installedProviderCatalogDraft, mergedFetchedProviderModels, mergeProviderModelContextWindows, newlyAddedProviders, providerApiKeyEnvForSave, providerDefaultModel, providerIsConfigured, providerModelCandidates, providerModelContextWindowDrafts, providerRequiresKey, reconcileManualModels } from "../lib/providerModels";
import { cachedFetchProviderModelCatalog, cachedFetchProviderModels, invalidateProviderCacheByAPIKeyEnv, providerDiscoveryIdentity, shouldSkipAutoRefresh } from "../lib/providerModelCache";
import { providerBaseURLForSave, providerEndpointMismatchDetail, providerPathShapeDetail, providerRequestURLForCatalogFormatChange, providerRequestURLFromConfig, trimmedBaseURL } from "../lib/providerEndpoint";
import { providerModelVisionCapability, providerVisionModelsForView } from "../lib/providerVisionCapability";
// tl1794：行 badge 与附件链门控同源——复用任务 1008（音频）/tl1767（视频）的
// 三态判定助手，不另起能力字段。
import { audioInputModeForModel, audioInputModes, audioInputState } from "../lib/providerAudioInput";
import { modelCapabilityForModel } from "../lib/providerImageInput";
import { videoInputModeForModel, videoInputModes, videoInputState } from "../lib/providerVideoInput";
import { useUpdater } from "../lib/useUpdater";
import {
  applyTheme,
  getTheme,
  getThemeStyle,
  normalizeThemePreference,
  normalizeThemeStyleForTheme,
  type Theme,
  type ThemeStyle,
} from "../lib/theme";
import {
  applyTerminalThemePreference,
  createTerminalThemeSaveQueue,
  getTerminalThemePreference,
  normalizeTerminalThemePreference,
  type TerminalThemePreference,
} from "../lib/terminalTheme";
import {
  applyConversationWidth,
  getCachedConversationWidth,
  normalizeConversationWidth,
  type ConversationWidth,
} from "../lib/conversationWidth";
import { applyTextSize, getTextSize, type TextSize } from "../lib/textSize";
import { snapZoom, zoomToPercent, saveRestartZoom, getRestartZoom, type ZoomLevel } from "../lib/dpiScale";
import {
  applyFontFamily,
  applyMonoFontFamily,
  getFontFamily,
  getMonoFontFamily,
  getCustomFontName,
  getCustomMonoFontName,
  setCustomFontName,
  setCustomMonoFontName,
  type FontFamily,
  type MonoFontFamily,
} from "../lib/fontFamily";
import { SessionExperienceSettings } from "./SessionExperienceSettings";
import { SettingsField, SettingsSection } from "./SettingsForm";
// tl1464：全局通知类型开关（A 操作反馈 / B 状态横幅 / C 诊断告警；默认全开，
// 关闭只抑制展示、留档照写，错误提示不受开关影响）。
import { readNotifyDisplayPrefs, setNotifyKindEnabled, subscribeNotifyDisplayPrefs, type NotifyKindKey } from "../lib/notifyDisplayPrefs";
// 任务 562: lab three-tier badges — the tier source is lib/experimentTiers
// (display mirror of the Go labFeatureTiers register in internal/config/render.go,
// xlsx 表A 47 items as of 任务 677). The rail, every pane switch and the
// ForkFeaturesIntroDialog
// picks wall read the SAME map — two views, one source.
// 任务 722/724: the lab page structure (groups / entries / member badges /
// ordering) resolves from lab-layout.yaml through the yaml mechanism; the
// built-in default is the safety-net fallback (missing/corrupt yaml). Tier
// badges ride the resolved layout, not a separate members map.
import { findLabEntry, findLabSearchHit, labEntries } from "../lab/labLayout";
// tl1791：设置页深链（#settings/lab/<卡id>）——面板挂载期间的 hashchange
// 重定位（未挂载时的开面板半边在 App 装配层，见 settingsDeepLink.ts 头注）。
import { parseLabDeepLink } from "../lib/settingsDeepLink";
import { settingsFocusRequestId, type SettingsInitialFocus } from "../lib/settingsFocus";
// 任务 775: kind:param 参数卡的值语义层（yaml 只描述结构与引用，读取/写入
// 绑定收拢在注册表——724 的 onKeys→labLightKeys 同构分层）。
// 任务 563: the picks wall reads its live on/off states through this context
// (provided below, derived from the `features` render table) — props would
// rewrite the dialog mount JSX that guard suites pin byte-for-byte.
import { normalizeStatusBarItems, type StatusBarItemId } from "../lib/statusBarItems";
import { normalizeToolApprovalMode } from "../lib/types";
import {
  comboFromKeyboardEvent,
  detectShortcutPlatform,
  formatShortcutCombo,
  onShortcutsChanged,
  resetCustomShortcuts,
  resolvedShortcutCombo,
  saveCustomShortcut,
  shortcutAcceptsCombo,
  shortcutConflict,
  shortcutDefinitions,
  type ShortcutAction,
} from "../lib/keyboardShortcuts";
import type { BotAccessView, BotAllowlistView, BotConnectionDiagnostic, BotConnectionView, BotInstallStartResult, BotRouteView, BotSettingsView, HookConfigView, HooksSettingsView, NetworkView, ProviderModelCapabilityView, ProviderModelCatalogUpdate, ProviderModelOverrideView, ProviderPresetView, ProviderView, SettingsTab, SettingsView } from "../lib/types";
import { AppearanceOverview } from "./AppearanceOverview";
import { applyConfiguredBaseAppearance, setBaseAppearance } from "../lib/themePack";
import { InlineConfirmButton } from "./InlineConfirmButton";
import { Tooltip } from "./Tooltip";
import { AnchoredPopover } from "./AnchoredPopover";
import { getGenerativePreset, setGenerativePreset, generativeMusic, type GenerativePreset } from "../lib/generative-music";
import { SoundSelect } from "./SoundSelect";
import { getSuccessPreference, setSuccessPreference, getAttentionPreference, setAttentionPreference, getNotificationVolume, setNotificationVolume as persistNotificationVolume, playSuccessChime, playAttentionChime, type SoundWavPref } from "../lib/sound";
import { NotificationVolumeSlider } from "./NotificationVolumeSlider";
import { ShortcutComboDisplay } from "./ShortcutComboDisplay";
import { SettingsNavigation, SETTINGS_NAV_TABS } from "./SettingsNavigation";
import { StatusBarItemsEditor } from "./StatusBarItemsEditor";
import { DesktopCloseBehaviorHint } from "./DesktopCloseBehaviorHint";
import { ProviderModelsEditor } from "./ProviderModelsEditor";
import type { DesktopPlatform } from "../lib/desktopPlatform";
import { loadFoldExcessSessions, saveFoldExcessSessions } from "../lib/foldExcessSessions";
// tl1791：SettingsInitialFocus 类型 + settingsFocusRequestId 判重 helper 下沉
// lib/settingsFocus.ts（零依赖 leaf）——App 装配层与 app-runtime 命令面（主
// chunk）要用 helper 这个 VALUE，从 SettingsPanel 取会把懒加载设置面板 chunk
// 拖进主包（bundle 棘轮预算不可接受）。这里转出口保持既有 import 面零改动。
export type { SettingsInitialFocus } from "../lib/settingsFocus";

const MCPServersSettingsPage = lazy(() => import("./CapabilitiesPanel").then((module) => ({ default: module.MCPServersSettingsPage })));
const RemoteHostsPage = lazy(() => import("./RemoteHostsPage").then((module) => ({ default: module.RemoteHostsPage })));
const LocalServerPage = lazy(() => import("./LocalServerPage").then((module) => ({ default: module.LocalServerPage })));
const SkillsSettingsPage = lazy(() => import("./CapabilitiesPanel").then((module) => ({ default: module.SkillsSettingsPage })));
const PluginsSettingsPage = lazy(() => import("./CapabilitiesPanel").then((module) => ({ default: module.PluginsSettingsPage })));
const MemorySettingsPage = lazy(() => import("./MemoryPanel").then((module) => ({ default: module.MemorySettingsPage })));
const SubagentsSettingsPage = lazy(() => import("./SubagentsPanel").then((module) => ({ default: module.SubagentsSettingsPage })));
const DiagnosticsSettingsPage = lazy(() => import("./DiagnosticsSettingsPage").then((module) => ({ default: module.DiagnosticsSettingsPage })));
const StorageSettingsPage = lazy(() => import("./StorageSettingsPage").then((module) => ({ default: module.StorageSettingsPage })));
const UsageStatsPanel = lazy(() => import("./UsageStatsPanel").then((module) => ({ default: module.UsageStatsPanel })));
const QRCodeSVG = lazy(() => import("qrcode.react").then((module) => ({ default: module.QRCodeSVG })));

// SettingsPanel owns a full-window settings page while the workspace stays mounted.
export function SettingsPanel({
  onClose,
  onChanged,
  initialTab,
  onNavigate,
  initialFocus,
  agentRunning = false,
  desktopPlatform,
  onUseSubagent,
  activeWorkspaceKey = "",
}: {
  onClose: () => void;
  onChanged: (settings?: SettingsView | null) => void;
  initialTab?: SettingsTab;
  onNavigate?: (tab: SettingsTab) => void;
  workspaceRef?: { readonly current: HTMLDivElement | null };
  initialFocus?: SettingsInitialFocus;
  agentRunning?: boolean;
  desktopPlatform: DesktopPlatform;
  onUseSubagent: (command: string) => void;
  activeWorkspaceKey?: string;
}) {
  const t = useT();
  const [s, setS] = useState<SettingsView | null>(null);
  const [loadingSettings, setLoadingSettings] = useState(true);
  // Task 147: this was one panel-wide flag, so a single in-flight save disabled
  // every control on every settings page and left a stuck apply with no way out.
  // Busy is now tracked per page scope (see `pageBusy` below) and saves run
  // through one queue, so narrowing the flag cannot let two saves race and
  // swallow each other's reload.
  const [settingsLoadFailed, setSettingsLoadFailed] = useState(false);
  // 任务 1098（阶段 1 补打点）：lab/设置面板「首屏可交互」计时的起点/终点。
  // reload() 里记下（从预取入口点击起算的）数据就绪耗时，等真正把面板内容
  // 渲染出来（下一次 paint 之后）再上报一次总耗时，避免只测到「数据到了」
  // 而漏掉「渲染出第一屏」这段——正是用户看到「一直加载中」时最想知道的
  // 空窗在哪一段。reportFrontendLog 同款通道（frontend:lab）。
  const labLoadReportedAt = useRef<number | null>(null);
  const labFirstPaintPending = useRef(false);
  const labDataReadyMs = useRef(0);
  // tl 1284：本次 reload 的计时起点（消费到的预取请求的发起时刻，或现拉发起
  // 时刻）。首屏上报用它——原来是再 peek 一次模块级全局时间戳，那个时间戳在
  // 消费/作废/关面板后仍留存，面板重开会把上一次点击当起点（20:01 例
  // dataReadyMs=23545 即此伪影，后端当时仅 316ms）。
  const labReloadStartRef = useRef<number | null>(null);
  // tl 2040（c）：本次 reload 的归因时间线（first-paint effect 回填 paint 时刻用）。
  const labTimelineRef = useRef<SettingsLoadTimeline | null>(null);
  const [pendingScopes, setPendingScopes] = useState<Record<string, number>>({});
  const [err, setErr] = useState<string | null>(null);
  const [warning, setWarning] = useState<string | null>(null);
  const [modelApplication, setModelApplication] = useState<import("../lib/types").ModelSettingsResult | null>(null);
  const modelApplicationSeq = useRef(0);
  // tl1496b（provider-poll 同类面 扩展，用户 2026-11-08 两裁定）：失败有界——
  // GetModelSettingsApplication 连续失败达 MODEL_APPLICATION_FAILURE_LIMIT 即
  // 暂停 2s 重查节拍（tick 零调用），横幅以暂停行标注；单发路径（runtime 重建
  // 事件 / 窗口焦点 / 保存后 reload）不被 paused 拦截，任一次成功读数即恢复
  // 节拍——planUsage 刀①同语义。无活跃不查由挂载承载：设置面板未开本组件不
  // 挂载，天然零调用（核对结论，不另加门）。
  const modelApplicationFailStreak = useRef(0);
  const [modelApplicationPaused, setModelApplicationPaused] = useState(false);
  const settingsLoadSeq = useRef(0);
  const settingsApplySeq = useRef(0);
  const [theme, setThemeState] = useState<Theme>(getTheme());
  const [themeStyle, setThemeStyleState] = useState<ThemeStyle>(() => getThemeStyle(getTheme()));
  const [terminalTheme, setTerminalThemeState] = useState<TerminalThemePreference>(getTerminalThemePreference());
  const [conversationWidth, setConversationWidth] = useState<ConversationWidth>(() => getCachedConversationWidth());
  const [textSize, setTextSizeState] = useState<TextSize>(getTextSize());
  const [zoomPct, setZoomPct] = useState<number>(zoomToPercent(getRestartZoom()));
  const [fontFamily, setFontFamilyState] = useState<FontFamily>(getFontFamily());
  const [monoFontFamily, setMonoFontFamilyState] = useState<MonoFontFamily>(getMonoFontFamily());
  const [customFontName, setCustomFontNameState] = useState<string>(getCustomFontName());
  const [customMonoFontName, setCustomMonoFontNameState] = useState<string>(getCustomMonoFontName());
  // tl1791：实验室深链落位——initialFocus.target==="lab" 时首开即落实验室页
  // （App 装配层在 openPage 时已带 experimental，这里兜住面板直接挂载的旁路
  // 场景）；entry 合法性由 ExperimentalSection 的组查找把关，未知 id 零行为。
  const [tab, setTab] = useState<SettingsTab>(initialFocus?.target === "lab" ? "experimental" : (initialTab ?? "general"));
  const settingsContentRef = useRef<HTMLElement>(null);
  const pendingSubagentCommandRef = useRef<string | null>(null);
  const requestClose = useCallback(() => {
    const command = pendingSubagentCommandRef.current;
    pendingSubagentCommandRef.current = null;
    onClose();
    if (command) onUseSubagent(command);
  }, [onClose, onUseSubagent]);
  const zoomSaveSeq = useRef(0);
  const terminalThemeSaveSeq = useRef(0);
  const terminalThemeSavePending = useRef(false);
  const terminalThemeSaveQueue = useRef<ReturnType<typeof createTerminalThemeSaveQueue> | null>(null);
  if (!terminalThemeSaveQueue.current) {
    terminalThemeSaveQueue.current = createTerminalThemeSaveQueue((next) => app.SetDesktopTerminalTheme(next));
  }

  const reload = useCallback(async (opts?: { preferPrefetch?: boolean }) => {
    const seq = ++settingsLoadSeq.current;
    const applicationSeq = ++modelApplicationSeq.current;
    // 任务 1098（阶段 1 补打点）：起点优先取「本次消费到的预取请求」的发起
    // 时刻（入口点击），没有预取（保存后 reload / TTL 过期）才退化为「本次
    // 调用发起」——两者都对应用户主观感知的「点了之后多久能看到内容」，不是
    // 组件内部的相对时间。tl 1284：起点跟请求本体走（take 返回 startedAt），
    // 不再读模块级全局——旧全局在消费/作废/关面板后不清零，面板重开会继承
    // 上一次会话的点击时刻（20:01 例 23545ms = 22s 前的旧起点，纯伪影）；
    // 22:41 例 17555ms 的起点本就正确，慢在 promise 消费被启动期 hydrate
    // 风暴饿 17.2s——那是渲染调度问题，本修只保证这类读数如实归属。
    const prefetch = opts?.preferPrefetch ? takeSettingsViewPrefetch() : null;
    const prefetchStart = prefetch?.startedAt ?? null;
    const reloadStart = prefetchStart ?? Date.now();
    // tl 2040（c）：归因时间线。prefetch 路径复用预取侧建好的（发起/resolve/
    // 消费三时刻已在预取模块记了前两个，消费帧 takeSettingsViewPrefetch 已记
    // 第三个）；direct 路径（TTL 过期/写后读现拉）此刻新建，resolve 时刻由
    // 下面每次尝试的静默钩子回填。
    const timeline = prefetch?.timeline ?? beginSettingsLoadTimeline("direct", reloadStart);
    setLoadingSettings(true);
    setSettingsLoadFailed(false);
    // tl 1307：实际发出的视图读次数，catch 里的终态打点也要读它，故提到
    // try 外声明。
    let attempts = 0;
    try {
      // 应用状态读与视图读并发（原 Promise.all 语义保留：application 读自身
      // .catch 兜底，永不牵连视图失败态）。
      const applicationPromise = Promise.resolve().then(() => app.GetModelSettingsApplication()).catch(() => null);
      // tl 1307：视图读失败 ≠ 终态。锁压力窗口（session save 族长时持锁，
      // save-path lock waited 高频时段）下单次请求可能拒绝或被多段 stage
      // slow 叠加拖垮——按 settingsLoadRetry 退避自动重试，重试期间骨架/
      // 已加载内容原样保留（不置失败态、不清 s），上限内全部失败才落横幅。
      // 重试一律现拉：预取 promise 已落定，复用只会重放同一失败；tl 739/
      // 1284 预取语义只作用于首试（attempt 0），不变。
      let view: Awaited<ReturnType<typeof app.Settings>> | null = null;
      let lastLoadError: unknown = null;
      // tl 2040（c）：direct 路径 resolve 钩子的现役标记——重试会发新请求，
      // 被取代的旧请求若迟到 resolve 不得覆盖 resolvedAt（那次数据没被消费）。
      let attemptActive = false;
      for (; attempts <= settingsLoadRetry.delaysMs.length; attempts += 1) {
        if (attempts > 0) {
          await new Promise((r) => setTimeout(r, settingsLoadRetry.delaysMs[attempts - 1]));
          if (seq !== settingsLoadSeq.current) return null;
          reportFrontendLog("lab", "settings load retry",
            `attempt=${attempts + 1} max=${settingsLoadRetry.delaysMs.length + 1} elapsedMs=${Date.now() - reloadStart}`);
        }
        const requestPromise = attempts === 0 && prefetch ? prefetch.promise : app.Settings();
        attemptActive = true;
        // resolve 时刻静默钩子（拒绝不记不 rethrow；prefetch 路径的时间线已在
        // 预取模块挂过钩，这里跳过避免重复）。
        if (!prefetch) {
          void requestPromise.then(() => {
            if (attemptActive) noteSettingsResponseArrived(timeline);
          }, () => {});
        }
        try {
          // 任务 739：入口点击时已预发请求（lib/settingsPrefetch），挂载即消费；
          // 无预取（TTL 过期 / 预取失败已弃）则照旧现拉。tl 1179：预取只服务
          // 挂载首屏读（显式 preferPrefetch）——写后读（保存/背景/错误读回）
          // 一律现拉。设置面板内切 tab 会经 openPage 钩子重新填预取缓存（写前
          // 快照留存 TTL 10s），保存后的读回若吃到它，UI/行为就停在旧态，表现
          // 为「开关点两次才生效」。
          view = await requestPromise;
          break;
        } catch (e) {
          lastLoadError = e;
          attemptActive = false;
        }
      }
      if (view == null) {
        // 上限内重试全部失败——这才是终态失败。attempts 此时就是实际尝试
        // 次数（for 的自增先于条件判定，退出值 = delaysMs.length + 1）。
        throw lastLoadError ?? new Error("settings view unavailable after retries");
      }
      const application = await applicationPromise;
      const next = normalizeSettingsView(view);
      const dataReadyMs = Date.now() - reloadStart;
      // 每次数据就绪都落一条（数据到达耗时），不区分 tab——lab 页本身也走这
      // 条 reload，且保存后 reload 同样能从这条线看出是「后端慢」还是「没变慢」。
      reportFrontendLog("lab", "settings data ready", `dataReadyMs=${dataReadyMs} prefetchStart=${prefetchStart != null}`);
      // tl 2040（c）：慢例自动归因。>2s 即把本加载的 发起/resolve/消费/就绪
      // 各时刻 + 同窗 long task 明细落 desktop.log（能区分「后端慢 vs 排队
      // 饿」，与 Go 侧 settings view loaded 行配对）。延 200ms 合成：让迟到
      // 的 longtask 观测回调与 first paint 落袋再读（timer 任务照常排队执行，
      // fire-and-forget 不回流本链路）；每条时间线只归因一次。
      noteSettingsDataReady(timeline);
      if (dataReadyMs > SETTINGS_SLOW_OPEN_MS) {
        window.setTimeout(() => reportSlowSettingsAttribution(timeline, { dataReadyMs }), 200);
      }
      if (seq !== settingsLoadSeq.current) return next;
      labDataReadyMs.current = dataReadyMs;
      labReloadStartRef.current = reloadStart;
      labTimelineRef.current = timeline;
      labFirstPaintPending.current = true;
      // tl 2040（b 机制②残余）：内容提交不进调度队列。数据 promise 的消费
      // 续体被 transcript hydrate 长任务风暴饿过（20261030 例：骨架 359ms
      // 画出、内容 17.2s 后才到；20261205 08:38 例：后端 4.5s 就绪、前端
      // 11.8s 才消费）——消费这一步物理上无法提前（任务队列 FIFO，IPC 投递
      // 排在风暴任务后面），但消费后的「内容上屏」可以不再二次排队：flushSync
      // 在消费续体的同一任务里把骨架→内容提交掉（面板内容门控是 s 本身，见
      // JSX `needsSettings && !s` 分支，loadingSettings 不参与内容门控），
      // React 调度器的 macrotask 再排队饿不到这一步。这是任务书「消费超时
      // 兜底」的强化形态：不等 N ms 超时补一帧，消费同帧直接提交，空窗上界
      // = 同步渲染耗时本身（实测 20-50ms）。正常路径零回归：渲染工作量不变，
      // 只是提交时机从「下一个调度拍」提前到「当前任务末尾」；tl 1284 起点语
      // 义、prefetch TTL/作废语义零触碰。残余边界（如实声明）：后端发出响应
      // 到渲染进程消费这段投递排队，前端侧无解，由（c）的归因锚给启动线定
      // 位——flushSync 保证的是「数据在手→内容上屏」有界。
      flushSync(() => {
        setS(next);
      });
      if (application && applicationSeq === modelApplicationSeq.current) {
        setModelApplication(application);
        // tl1496b: a landed application read (e.g. the post-save reload) is
        // success evidence — clears the bounded-retry pause exactly like the
        // single-shot refresh path.
        modelApplicationFailStreak.current = 0;
        setModelApplicationPaused(false);
      }
      return next;
    } catch (e) {
      // Task 163 fix (0926): the bare `catch {}` swallowed the rejection
      // reason, so a failing app.Settings() left the lab page blank with no
      // trace anywhere ("no log != no event"). Log it until task 304 wires
      // reportFrontendLog into this path.
      // tl 1307：走到这里 = 自动重试上限内全部失败（终态）。打一条带尝试
      // 数的 lab 线索——锁压力窗口的真实失败在 desktop.log 侧只有 stage
      // slow/save-path waited，这条让前端侧的「试了 3 次都不行」可见。
      console.error("[settings] Settings() load failed:", e);
      reportFrontendLog("lab", "settings load failed", `attempts=${Math.max(attempts, 1)} err=${e instanceof Error ? e.message : String(e)}`, "warn");
      if (seq !== settingsLoadSeq.current) return null;
      setSettingsLoadFailed(true);
      return null;
    } finally {
      if (seq === settingsLoadSeq.current) setLoadingSettings(false);
    }
  }, []);
  useEffect(() => {
    // tl 1179：只有挂载首屏读消费预取（739 收益保留）；写后读一律现拉。
    void reload({ preferPrefetch: true });
  }, [reload]);
  // 任务 1098（阶段 1 补打点）：reload() 只在「数据就绪」时打了一半（dataReady），
  // 这里在数据就绪后、内容真正画出来（下一次 paint）再补一条「首屏可交互」总
  // 耗时——从入口点击（预取发起）起算，覆盖「点击→数据→第一屏渲染」全链路。
  // 只在有内容可画（s 已就绪）时触发一次，不随 s 后续更新重复上报。
  useEffect(() => {
    if (!s || !labFirstPaintPending.current) return undefined;
    labFirstPaintPending.current = false;
    let cancelled = false;
    const raf = window.requestAnimationFrame(() => {
      if (cancelled) return;
      const readyAt = Date.now() - labDataReadyMs.current;
      // tl 1284：起点用本次 reload 自己的（与 dataReady 同源），不再 peek
      // 模块级全局——重开面板时旧全局会把上一次点击算进 totalMs。
      const firstPaintTotal = Date.now() - (labReloadStartRef.current ?? readyAt);
      // 面板页签也带上：默认 general，从 lab 入口直接开则是 experimental。
      reportFrontendLog("lab", "settings first paint", `tab=${tab} totalMs=${firstPaintTotal} dataReadyMs=${labDataReadyMs.current}`);
      // tl 2040（c）：paint 时刻回填时间线（归因行的 ready->paint 段；若归因
      // 合成先于此发生，paint 显示 pending——那本身就是提交后渲染机会被饿的
      // 证据）。
      if (labTimelineRef.current) noteSettingsFirstPaint(labTimelineRef.current);
      labLoadReportedAt.current = Date.now();
    });
    return () => {
      cancelled = true;
      window.cancelAnimationFrame(raf);
    };
  }, [s, tab]);
  // 任务 915：工具优化族键缺省时（后端 *bool nil → JSON null）面板按默认开
  // 渲染，首载即写入 true 落盘（write-on-show，670 AcknowledgeForkNotice
  // 同款 best-effort：失败不打断设置页，下次打开重试；显式关恒为 false
  // 不触发）。任务 943：拆出的 multi_edit 直注键不加播种——它的显示与
  // Go 侧同一条回落链（experimentalMultiEditInjection ?? 族键 ?? 面板默认开），
  // 族键播种 true 后回落自然解析为开，无需二次落盘；显式关了族键的存量
  // 用户回落为关，不会被面板悄悄打开注入。
  const toolOptimizationsSeeded = useRef(false);
  useEffect(() => {
    if (toolOptimizationsSeeded.current || !s || s.experimentalToolOptimizations != null) return;
    toolOptimizationsSeeded.current = true;
    void app.SetExperimentalToolOptimizations(true)
      .then(() => setS((prev) => (prev ? { ...prev, experimentalToolOptimizations: true } : prev)))
      .catch((e) => console.warn("[settings] seed toolOptimizations default-on failed:", e));
  }, [s]);
  const refreshModelApplication = useCallback(async () => {
    const seq = ++modelApplicationSeq.current;
    try {
      const result = await app.GetModelSettingsApplication();
      if (seq !== modelApplicationSeq.current) return;
      setModelApplication(result);
      // tl1496b: a landed read is success evidence — clears the bounded-retry
      // gates; the 2s cadence resumes on its own (the timer effect re-runs on
      // the paused flip).
      modelApplicationFailStreak.current = 0;
      setModelApplicationPaused(false);
    } catch {
      // tl1496b: keep the last confirmed status, but count the failure toward
      // the bounded-retry pause. A stale answer (seq mismatch) never owns the
      // verdict — only the newest query counts.
      if (seq !== modelApplicationSeq.current) return;
      const streak = modelApplicationFailStreak.current + 1;
      modelApplicationFailStreak.current = streak;
      if (streak >= MODEL_APPLICATION_FAILURE_LIMIT) setModelApplicationPaused(true);
    }
  }, []);
  useEffect(() => {
    const refresh = () => { void refreshModelApplication(); };
    const unsubscribe = onRuntimeRebuilt(refresh);
    window.addEventListener("focus", refresh);
    return () => {
      unsubscribe();
      window.removeEventListener("focus", refresh);
      modelApplicationSeq.current += 1;
    };
  }, [refreshModelApplication]);
  useEffect(() => {
    if (modelApplicationPaused) return; // tl1496b 失败有界: paused → tick 停发，零调用
    if (modelApplication?.application !== "pending" && modelApplication?.application !== "failed") return;
    const timer = window.setInterval(() => { void refreshModelApplication(); }, 2000);
    return () => window.clearInterval(timer);
  }, [modelApplication?.application, modelApplicationPaused, refreshModelApplication]);
  useEffect(() => {
    if (initialTab) setTab(initialTab);
  }, [initialTab]);
  useEffect(() => {
    if (initialFocus?.target === "model-access") setTab("providers");
    if (initialFocus?.target === "model-stats") setTab("model-stats");
  }, [initialFocus?.target, settingsFocusRequestId(initialFocus)]);
  useEffect(() => {
    const content = settingsContentRef.current;
    if (!content) return;
    content.scrollTop = 0;
    content.scrollLeft = 0;
  }, [tab]);
  useEffect(() => {
    if (!s) return;
    const nextTheme = normalizeThemePreference(s.desktopTheme);
    const nextStyle = normalizeThemeStyleForTheme(s.desktopThemeStyle, nextTheme);
    setThemeState(nextTheme);
    setThemeStyleState(nextStyle);
    if (!terminalThemeSavePending.current) {
      setTerminalThemeState(applyTerminalThemePreference(s.desktopTerminalTheme));
    }
    setConversationWidth(applyConversationWidth(s.conversationWidth));
  }, [s?.conversationWidth, s?.desktopTheme, s?.desktopThemeStyle, s?.desktopTerminalTheme]);
  useEffect(() => {
    if (desktopPlatform !== "windows") return;
    let cancelled = false;
    void (async () => {
      try {
        const persisted = await app.GetDesktopZoomFactor();
        if (cancelled || typeof persisted !== "number" || !Number.isFinite(persisted)) return;
        const snapped = snapZoom(persisted);
        saveRestartZoom(snapped);
        setZoomPct(zoomToPercent(snapped));
      } catch {
        // Older mocks or startup races can lack the binding; keep the local fallback.
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [desktopPlatform]);

  const trackScope = useCallback((scope: string, delta: number) => {
    setPendingScopes((prev) => {
      const value = (prev[scope] ?? 0) + delta;
      const next = { ...prev };
      if (value > 0) next[scope] = value;
      else delete next[scope];
      return next;
    });
  }, []);
  // Saves run one at a time: the backend rebuilds the runtime under a single lock,
  // and every save is followed by a full settings re-read, so two overlapping
  // saves only risked one of them discarding the other's reload. The panel-wide
  // busy flag used to prevent that by freezing everything; with page-scoped busy
  // the queue carries that guarantee instead (task 147).
  const applyQueueRef = useRef<Promise<boolean>>(Promise.resolve(true));
  const runApply = useCallback(async (fn: () => Promise<unknown>, scope: string): Promise<boolean> => {
    const seq = ++settingsApplySeq.current;
    // tl 1179：写盘前作废留存预取（切 tab 会经 openPage 钩子填写前快照）——
    // 防它跨越本次写盘被「关面板 10s 内重开」的挂载读复用。
    invalidateSettingsViewPrefetch();
    trackScope(scope, 1);
    setErr(null);
    setWarning(null);
    try {
      const result = await fn();
      if (seq !== settingsApplySeq.current) return isModelSettingsResult(result) ? result.persisted : true;
      if (isModelSettingsResult(result)) {
        modelApplicationSeq.current += 1;
        setModelApplication(result);
      }
      const next = await reload();
      if (seq !== settingsApplySeq.current) return isModelSettingsResult(result) ? result.persisted : true;
      onChanged(next);
      window.dispatchEvent(new Event("reasonix:model-catalog-changed"));
      if (isModelSettingsResult(result)) {
        if (!result.persisted) throw new Error(result.issues.map(issue => issue.message).join("\n"));
      }
      if (typeof result === "string" && result.trim()) {
        setWarning(result.trim());
      }
      return true;
    } catch (e) {
      if (seq !== settingsApplySeq.current) return false;
      // Settings writes can be two-phase: persistence may succeed before a
      // runtime refresh reports a real boot error. Re-read the authoritative
      // state even on failure so the UI never offers an action that already
      // committed (for example, a DeepSeek protocol upgrade).
      try {
        const next = await reload();
        if (seq !== settingsApplySeq.current) return false;
        onChanged(next);
        window.dispatchEvent(new Event("reasonix:model-catalog-changed"));
      } catch {
        // Keep the original mutation error; it is the actionable failure.
      }
      if (seq !== settingsApplySeq.current) return false;
      setErr(formatSettingsError(e, t));
      return false;
    } finally {
      trackScope(scope, -1);
    }
  }, [reload, onChanged, t, trackScope]);
  // apply runs a mutation, re-reads settings, and refreshes the topbar/model.
  // Page sections receive the page-bound `pageApply`; a call with no scope is
  // panel-wide and still disables every page.
  const apply = useCallback((fn: () => Promise<unknown>, scope: string = SETTINGS_PANEL_SCOPE): Promise<boolean> => {
    const queued = applyQueueRef.current.then(() => runApply(fn, scope), () => runApply(fn, scope));
    applyQueueRef.current = queued.then(() => true, () => false);
    return queued;
  }, [runApply]);
  const runBackgroundApply = useCallback(async (fn: () => Promise<void>) => {
    const seq = ++settingsApplySeq.current;
    // tl 1179：同 runApply——后台写盘同样作废留存预取。
    invalidateSettingsViewPrefetch();
    setErr(null);
    setWarning(null);
    try {
      await fn();
      if (seq !== settingsApplySeq.current) return;
      const next = await reload();
      if (seq !== settingsApplySeq.current) return;
      onChanged(next);
      window.dispatchEvent(new Event("reasonix:model-catalog-changed"));
    } catch (e) {
      if (seq !== settingsApplySeq.current) return;
      setErr(formatSettingsError(e, t));
      try {
        const current = await reload();
        if (seq === settingsApplySeq.current) onChanged(current);
      } catch { /* Keep the original save issue if readback is unavailable. */ }
    }
  }, [reload, onChanged, t]);
  // Never gated by busy, but still queued: it must not interleave with a save that
  // is mid-rebuild, and its own reload has to observe that save's write.
  const backgroundApply = useCallback((fn: () => Promise<void>): Promise<void> => {
    const queued = applyQueueRef.current.then(() => runBackgroundApply(fn), () => runBackgroundApply(fn));
    applyQueueRef.current = queued.then(() => true, () => false);
    return queued.then(() => undefined);
  }, [runBackgroundApply]);
  const setTerminalThemePreference = useCallback((next: TerminalThemePreference) => {
    const seq = ++terminalThemeSaveSeq.current;
    const previous = getTerminalThemePreference();
    terminalThemeSavePending.current = true;
    // tl 1179：同 runApply——写盘前作废留存预取（写后 reload 默认现拉）。
    invalidateSettingsViewPrefetch();
    setErr(null);
    setWarning(null);
    applyTerminalThemePreference(next);
    setTerminalThemeState(next);

    void terminalThemeSaveQueue.current!(next)
      .then(async () => {
        if (seq !== terminalThemeSaveSeq.current) return;
        const refreshed = await reload();
        if (seq !== terminalThemeSaveSeq.current) return;
        terminalThemeSavePending.current = false;
        onChanged(refreshed);
      })
      .catch(async (error) => {
        if (seq !== terminalThemeSaveSeq.current) return;
        const refreshed = await reload();
        if (seq !== terminalThemeSaveSeq.current) return;
        const restored = normalizeTerminalThemePreference(refreshed?.desktopTerminalTheme ?? previous);
        applyTerminalThemePreference(restored);
        setTerminalThemeState(restored);
        terminalThemeSavePending.current = false;
        setErr(formatSettingsError(error, t));
        onChanged(refreshed);
      });
  }, [onChanged, reload, t]);
  const setRestartZoom = useCallback(async (zoom: ZoomLevel) => {
    const snapped = snapZoom(zoom);
    const seq = ++zoomSaveSeq.current;
    setErr(null);
    setWarning(null);
    setZoomPct(zoomToPercent(snapped));
    try {
      await app.SetDesktopZoomFactor(snapped);
      if (seq === zoomSaveSeq.current) saveRestartZoom(snapped);
    } catch (e) {
      if (seq !== zoomSaveSeq.current) return;
      setErr(formatSettingsError(e, t));
      setZoomPct(zoomToPercent(getRestartZoom()));
    }
  }, [t]);

  // 任务 764：设置搜索覆盖实验室——从搜索点进实验室页时把命中的条目带给
  // ExperimentalSection（预选 + 展开所在组 + 滚动到可见），「搜『心跳任务
  // 后台化』能到达该条目」。非实验室页或未命中时清空（零行为）。
  // tl1791：深链落位同管道——initialFocus.target==="lab"（#settings/lab/<卡id>
  // 经 App 装配层传入）时以该卡为初始焦点；entry 合法性由 ExperimentalSection
  // 的组查找把关（不在布局中的 id 零行为，764「搜索无命中」同口径）。
  const [pendingLabEntry, setPendingLabEntry] = useState<ExperimentFeatureId | null>(
    () => (initialFocus?.target === "lab" ? (initialFocus.entry as ExperimentFeatureId) : null),
  );
  // tl2088 — 命中 pane 行锚（findLabSearchHit 的 anchor）：与 pendingLabEntry
  // 同生同灭（selectTab 每次成对重写；深链/非命中清空）。跳实验室卡的
  // 「最后一跳」消费方在 ExperimentalLabSection（命中行滚入视口）。
  const [pendingLabAnchor, setPendingLabAnchor] = useState<string | null>(null);
  const selectTab = (next: SettingsTab, query?: string) => {
    // tl2088 — 命中面一次解析出卡 id + pane 行锚（764 契约：成员/别名命中
    // 归父卡；anchor 语义见 labLayout.LabSearchHit）。
    const labHit = next === "experimental" && query?.trim()
      ? findLabSearchHit(LAB_LAYOUT_FOR_SEARCH, query, t)
      : null;
    setPendingLabEntry((labHit?.id ?? null) as ExperimentFeatureId | null);
    setPendingLabAnchor(labHit?.anchor ?? null);
    setTab(next); onNavigate?.(next);
  };
  // tl1791：面板已挂载期间的深链重定位——设置页开着时 CDP/用户改 hash
  // （如 #settings/lab/fullAccess）→ 切到实验室页并预选该卡。未知 id 零
  // 行为；同一 id 重复写不重触发 focusEntry effect（React 同值短路）。
  // 设置页未挂载半边（从工作区直接落位开面板）在 App 装配层。
  const labFocusTabRef = useRef(tab);
  labFocusTabRef.current = tab;
  useEffect(() => {
    const onLabHashChange = () => {
      const entry = parseLabDeepLink(window.location.hash);
      if (!entry || !findLabEntry(LAB_LAYOUT_FOR_SEARCH, entry)) return;
      if (labFocusTabRef.current !== "experimental") {
        setTab("experimental");
        onNavigate?.("experimental");
      }
      setPendingLabEntry(entry as ExperimentFeatureId);
      // tl2088 — 深链无查询词，无 pane 行锚（落卡顶，764 深链语义零变化）。
      setPendingLabAnchor(null);
    };
    window.addEventListener("hashchange", onLabHashChange);
    return () => window.removeEventListener("hashchange", onLabHashChange);
  }, [onNavigate]);

  // Task 147: scope busy to this page and hand its sections a page-bound apply, so
  // a save in flight here no longer freezes the other settings pages.
  const pageScope = settingsApplyScope(tab);
  const pageBusy = (pendingScopes[pageScope] ?? 0) > 0 || (pendingScopes[SETTINGS_PANEL_SCOPE] ?? 0) > 0;
  const pageApply = useCallback((fn: () => Promise<unknown>) => apply(fn, pageScope), [apply, pageScope]);

  // These pages need SettingsView; capability pages load their own data.
  // Task 163 fix (0926): experimental also needs SettingsView — its section
  // renders only when `s` is loaded, so without this entry a Settings() load
  // failure left the lab page blank with no error banner and no retry button
  // (the "设置加载失败" banner is gated on needsSettings).
  const needsSettings = tab === "general" || tab === "models" || tab === "providers" || tab === "model-stats" || tab === "bots" || tab === "subagents" || tab === "network" || tab === "permissions" || tab === "sandbox" || tab === "appearance" || tab === "updates" || tab === "experimental";
  const lazySettingsPageFallback = <div className="empty">{t("settings.loading")}</div>;
  // tl2493：本地服务页懒加载骨架——chunk 未就绪的首帧先出三张卡标题
  // （远程网关 / ACP 常驻监听 / CDP 调试端口），定位感先于数据；纯静态
  // JSX，不触碰 ServePoolStatus / ACPListenStatus（标题键与页内三卡共用，
  // 骨架→真卡标题逐字一致，切换不跳位）。
  const localServerPageFallback = (
    <div data-testid="lsp-skeleton" aria-busy="true">
      {([
        { id: "gateway", titleKey: "localserver.card.gatewayTitle" },
        { id: "acp", titleKey: "localserver.card.acpTitle" },
        { id: "cdp", titleKey: "localserver.card.cdpTitle" },
      ] as const).map((card) => (
        <section className="settings-section" key={card.id}>
          <div className="settings-section__header">
            <h3>{t(card.titleKey)}</h3>
            <p>{t("settings.loading")}</p>
          </div>
        </section>
      ))}
    </div>
  );
  // 任务 764：实验室搜索词表 = 全部组名 + 卡片名 + 成员名（翻译后）+ id，
  // 与 rail 同源布局派生（LAB_LAYOUT_FOR_SEARCH）；新增 lab 条目/成员改
  // lab-layout.yaml 即自动可搜，无需维护第二份清单。
  // 任务 1134：词表惰性构建——返回 getter 挂在 searchTerms 上，导航空查询
  // 短路不调用；首次真正过滤才解析布局并拼接 63+ 条目三语标签（缓存于闭包，
  // 语言切换随 useMemo 依赖重建 getter）。设置面板首挂零索引成本。
  const labSearchTerms = useMemo(() => {
    let cache: string | null = null;
    return () => {
      if (cache !== null) return cache;
      const parts: string[] = [];
      for (const group of LAB_LAYOUT_FOR_SEARCH.groups) parts.push(t(group.labelKey));
      for (const { entry } of labEntries(LAB_LAYOUT_FOR_SEARCH)) {
        parts.push(t(entry.labelKey), entry.id);
        // tl2069：pane 硬编码行经 searchKeys 别名入导航词表（命中器半边在
        // findLabEntryIdByQuery——两半齐备「搜到且跳得到」）。
        for (const key of entry.searchKeys ?? []) parts.push(t(key));
        for (const member of entry.members ?? []) parts.push(t(member.labelKey), member.id);
      }
      cache = parts.join(" ");
      return cache;
    };
  }, [t]);
  const settingsNavigationItems = useMemo(() => SETTINGS_NAV_TABS
    // tl2493：本地服务入口首帧常显——旧 Task 130 可见性过滤退役（s 快照
    // 就绪前入口消失、experimentalLocalServer/ACP/CDP 三标志全关时恒消失，
    // 用户开设置要等「本地服务」出现）。入口位置稳定：设置刚打开即可定位
    // 与点入，加载/失败/重试由页面按卡自展；导航渲染是纯静态映射，不得
    // 主动调用 ServePoolStatus（desktop/servepool_host.go 读取可能初始化
    // 网关令牌——meta 用 localserver.tabHint 静态文案，零 IPC）。
    .map((id) => ({
    id,
    label: settingsTabLabel(id, t),
    meta: s ? settingsTabMeta(id, s, t) : "",
    searchTerms: id === "general" ? [
      "settings.desktopLayoutStyle", "settings.language", "settings.currency", "settings.sessionExperience",
      "settings.closeBehavior",
      "settings.defaultToolApprovalMode", "settings.sound", "settings.statusBarStyle", "settings.statusBarItems",
    ].map((key) => t(key as DictKey)).join(" ")
      // 任务 764：实验室条目进入设置搜索面（搜「心跳任务后台化」命中实验室）。
      // 任务 1134：词表改惰性 getter，非搜索态不构建。
      : id === "experimental" ? labSearchTerms : "",
  })), [s, t, labSearchTerms]);

  return (
    <ManagementPageShell title={t("settings.title")} className="settings-screen" onBack={requestClose} contentRef={settingsContentRef}
      navigation={<SettingsNavigation items={settingsNavigationItems} activeTab={tab} onSelect={selectTab} />}>
      <div className="settings-page-content">
            {needsSettings && settingsLoadFailed && (
              <div className="banner banner--error settings-load-error" role="alert">
                <span>{t("settings.loadFailed")}</span>
                <button className="btn btn--secondary btn--small" type="button" onClick={() => void reload()}>{t("common.retry")}</button>
              </div>
            )}
            {needsSettings && err && <div className="banner banner--error">{err}</div>}
            {needsSettings && warning && <div className="banner banner--warning">{warning}</div>}
            {needsSettings && (tab === "models" || tab === "providers") && modelApplication && (modelApplication.application === "pending" || modelApplication.application === "failed") && (
              <div className="banner banner--warning" role="status">
                <span>{t(modelApplication.application === "pending" ? "settings.models.savedPending" : "settings.models.savedApplyFailed")}</span>
                {modelApplicationPaused && <span>{t("settings.models.applyPaused")}</span>}
                {modelApplication.issues.map((issue, index) => <span key={`${issue.code}:${index}`}>{issue.message}</span>)}
                {modelApplication.targets.filter(target => target.application === "failed").map(target => (
                  <button className="btn btn--secondary btn--small" key={target.tabId} type="button" onClick={() => void pageApply(() => app.RetryModelSettingsApplication(target.tabId))}>{t("settings.models.applyRetry")}{target.title ? ` · ${target.title}` : ""}</button>
                ))}
              </div>
            )}
            {needsSettings && !s ? (
              loadingSettings ? <div className="empty">{t("settings.loading")}</div> : null
            ) : (
              <>
                {tab === "general" && s && <SettingsPageShell key={tab} s={s} tab={tab} busy={pageBusy} apply={pageApply}><GeneralSection s={s} busy={pageBusy} apply={pageApply} agentRunning={agentRunning} /></SettingsPageShell>}
                {/* tl 1134：实验室面板 = 二级 chunk（lazy+Suspense）——点「实验室」
                    tab 才拉取/求值 3.5k 行组件与其 lab 布局解析，其余设置页首挂
                    不再承担实验室代码面。fallback 与其他 lazy 页同款空态。 */}
                {tab === "experimental" && s && <Suspense fallback={lazySettingsPageFallback}><ExperimentalSection key={tab} s={s} busy={pageBusy} apply={pageApply} focusEntry={pendingLabEntry} focusAnchor={pendingLabAnchor} /></Suspense>}
                {(tab === "models" || tab === "providers" || tab === "model-stats") && s && <SettingsPageShell key="model-pages" s={s} tab={tab} busy={pageBusy} apply={pageApply}><ModelsSection onOpenProviders={() => selectTab("providers")} s={s} busy={pageBusy} apply={pageApply} backgroundApply={backgroundApply} onboarding={initialFocus?.target === "model-access" && initialFocus.onboarding} onOnboardingComplete={onClose} subtab={tab === "providers" ? "access" : tab === "model-stats" ? "stats" : "usage"} /></SettingsPageShell>}
                {tab === "bots" && s && <SettingsPageShell key={tab} s={s} tab={tab} busy={pageBusy} apply={pageApply}><BotsSection s={s} busy={pageBusy} apply={pageApply} initialFocus={initialFocus} /></SettingsPageShell>}
                {tab === "mcp" && <SettingsPageShell key={tab} s={s} tab={tab} busy={false} apply={pageApply}><Suspense fallback={lazySettingsPageFallback}><MCPServersSettingsPage /></Suspense></SettingsPageShell>}
                {tab === "remote" && <SettingsPageShell key={tab} s={s} tab={tab} busy={false} apply={pageApply}><Suspense fallback={lazySettingsPageFallback}><RemoteHostsPage /></Suspense></SettingsPageShell>}
                {/* tl1855 件②：LocalServerPage 注入 s（ACP/CDP 行读开关态）；
                    tl2493：入口首帧常显后 s 可空成为常态（设置刚打开即点入）
                    ——页面按卡自展加载/失败/重试，未读到配置时控件不可操作；
                    骨架 fallback 先出三张卡标题。 */}
                {tab === "localserver" && <SettingsPageShell key={tab} s={s} tab={tab} busy={false} apply={pageApply}><Suspense fallback={localServerPageFallback}><LocalServerPage s={s} /></Suspense></SettingsPageShell>}
                {tab === "skills" && <SettingsPageShell key={tab} s={s} tab={tab} busy={false} apply={pageApply}><Suspense fallback={lazySettingsPageFallback}><SkillsSettingsPage activeWorkspaceKey={activeWorkspaceKey} /></Suspense></SettingsPageShell>}
                {tab === "subagents" && s && <SettingsPageShell key={tab} s={s} tab={tab} busy={pageBusy} apply={pageApply}><Suspense fallback={lazySettingsPageFallback}><SubagentsSettingsPage s={s} onUseInChat={(command) => {
                  pendingSubagentCommandRef.current = command;
                  requestClose();
                }} /></Suspense></SettingsPageShell>}
                {tab === "plugins" && <SettingsPageShell key={tab} s={s} tab={tab} busy={false} apply={pageApply}><Suspense fallback={lazySettingsPageFallback}><PluginsSettingsPage /></Suspense></SettingsPageShell>}
                {tab === "memory" && <SettingsPageShell key={tab} s={s} tab={tab} busy={false} apply={pageApply}><Suspense fallback={lazySettingsPageFallback}><MemorySettingsPage /></Suspense></SettingsPageShell>}
                {tab === "hooks" && <SettingsPageShell key={tab} s={s} tab={tab} busy={false} apply={pageApply}><HooksSection onChanged={onChanged} /></SettingsPageShell>}
                {tab === "diagnostics" && <SettingsPageShell key={tab} s={s} tab={tab} busy={false} apply={pageApply}><Suspense fallback={lazySettingsPageFallback}><DiagnosticsSettingsPage onNavigate={selectTab} /></Suspense></SettingsPageShell>}
                {tab === "shortcuts" && <SettingsPageShell key={tab} s={s} tab={tab} busy={false} apply={pageApply}><ShortcutsSection /></SettingsPageShell>}
                {tab === "permissions" && s && <SettingsPageShell key={tab} s={s} tab={tab} busy={pageBusy} apply={pageApply}><PermissionsSection s={s} busy={pageBusy} apply={pageApply} /></SettingsPageShell>}
                {tab === "sandbox" && s && <SettingsPageShell key={tab} s={s} tab={tab} busy={pageBusy} apply={pageApply}><SandboxSection s={s} busy={pageBusy} apply={pageApply} windows={desktopPlatform === "windows"} /></SettingsPageShell>}
                {tab === "network" && s && <SettingsPageShell key={tab} s={s} tab={tab} busy={pageBusy} apply={pageApply}><NetworkSection s={s} busy={pageBusy} apply={pageApply} /></SettingsPageShell>}
                {tab === "appearance" && s && (
                  <SettingsPageShell key={tab} s={s} tab={tab} busy={pageBusy} apply={pageApply}>
                    <AppearanceOverview
                      theme={theme}
                      themeStyle={themeStyle}
                      terminalTheme={terminalTheme}
                      conversationWidth={conversationWidth}
                      textSize={textSize}
                      showDisplayZoom={desktopPlatform === "windows"}
                      zoomPct={zoomPct}
                      fontFamily={fontFamily}
                      monoFontFamily={monoFontFamily}
                      customFontName={customFontName}
                      customMonoFontName={customMonoFontName}
                      onTheme={(nextTheme) => {
                        // tl1359：只做乐观镜像，持久化由 AppearanceOverview.
                        // handleThemeMode → setThemeMode 单条权威写承担。
                        // 旧实现此处再排队一次 SetDesktopAppearance，与
                        // setThemeMode 双写竞争（第二发可能带中间态 style）。
                        applyConfiguredBaseAppearance(nextTheme, themeStyle);
                        setThemeState(nextTheme);
                      }}
                      onConversationWidth={(width) => {
                        applyConversationWidth(width);
                        setConversationWidth(width);
                        void apply(() => app.SetDesktopConversationWidth(width));
                      }}
                      onThemeStyle={(style) => {
                        // AppearanceOverview already persists via ActivateBaseStyle /
                        // experience APIs. Parent only mirrors React + DOM state.
                        applyTheme(getTheme(), style, { persist: false });
                        setThemeStyleState(style);
                        setBaseAppearance(getTheme(), style);
                      }}
                      onTerminalTheme={setTerminalThemePreference}
                      onTextSize={(size) => {
                        applyTextSize(size);
                        setTextSizeState(size);
                      }}
                      onRestartZoom={setRestartZoom}
                      onFontFamily={(font) => {
                        applyFontFamily(font);
                        setFontFamilyState(font);
                      }}
                      onMonoFontFamily={(font) => {
                        applyMonoFontFamily(font);
                        setMonoFontFamilyState(font);
                      }}
                      onCustomFontNameChange={(name) => {
                        setCustomFontNameState(name);
                        setCustomFontName(name);
                        applyFontFamily("custom");
                      }}
                      onCustomMonoFontNameChange={(name) => {
                        setCustomMonoFontNameState(name);
                        setCustomMonoFontName(name);
                        applyMonoFontFamily("custom");
                      }}
                    />
                  </SettingsPageShell>
                )}
                {tab === "storage" && <SettingsPageShell key={tab} s={s} tab={tab} busy={false} apply={pageApply}><Suspense fallback={lazySettingsPageFallback}><StorageSettingsPage /></Suspense></SettingsPageShell>}
                {tab === "updates" && s && (
                  <SettingsPageShell key={tab} s={s} tab={tab} busy={pageBusy} apply={pageApply}>
                    <UpdatesSection
                      configPath={s.configPath}
                      shadowedByPath={s.shadowedByPath}
                      checkUpdates={s.checkUpdates}
                      beaconTelemetry={s.beaconTelemetry}
                      settingsBusy={pageBusy}
                      applySettings={apply}
                    />
                  </SettingsPageShell>
                )}
              </>
            )}
      </div>
    </ManagementPageShell>
  );
}

type ModelsSectionProps = SectionProps & {
  onOpenProviders?: () => void;
  onboarding?: boolean;
  onOnboardingComplete?: () => void;
  backgroundApply: (fn: () => Promise<void>) => Promise<void>;
  subtab: "usage" | "access" | "stats";
};

function settingsTabMeta(id: SettingsTab, s: SettingsView, t: ReturnType<typeof useT>): string {
  switch (id) {
    case "model-stats": return "";
    case "experimental": return t("settings.tab.experimental");
    case "models":
      return settingsModelMeta(s, t);
    case "general":
      return `${s.sessionExperience === "deep" ? t("settings.sessionExperience.deep") : s.sessionExperience === "concise" ? t("settings.sessionExperience.concise") : t("settings.sessionExperience.standard")} · ${desktopLayoutStyleLabel(normalizeDesktopLayoutStyle(s.desktopLayoutStyle), t)}`;
    case "providers":
      return t("settings.providerCount", { n: s.providers.length });
    case "bots":
      return botSettingsMeta(s.bot, t);
    case "mcp":
      return t("caps.connectorsTab");
    case "remote":
      return t("remote.tabHint");
    case "localserver":
      return t("localserver.tabHint");
    case "skills":
      return t("settings.tabSub.skills");
    case "subagents":
      return t("subagents.tabHint");
    case "plugins":
      return t("settings.tabSub.plugins");
    case "memory":
      return t("settings.tabSub.memory");
    case "hooks":
      return t("settings.tabSub.hooks");
    case "diagnostics":
      return t("settings.tabSub.diagnostics");
    case "shortcuts":
      return t("settings.tabSub.shortcuts");
    case "network":
      return proxyModeLabel(normalizeProxyMode(s.network.proxyMode), t);
    case "permissions":
      return permissionModeLabel(s.permissions.mode, t);
    case "sandbox":
      return sandboxModeLabel(s.sandbox.bash, t);
    case "appearance": return t("settings.appearanceMeta");
    case "storage": return t("settings.storageMeta");
    case "updates":
      return t("settings.updatesMeta");
  }
}

function settingsModelMeta(s: SettingsView, t: ReturnType<typeof useT>): string {
  const ref = toRef(s.defaultModel, s);
  if (!ref) return t("common.none");
  if (!ref.includes("/")) return ref;
  const [provider, ...modelParts] = ref.split("/");
  const model = modelParts.join("/") || ref;
  const providerView = s.providers.find((p) => p.name === provider);
  return `${modelProviderLabel(provider, providerView, t)} · ${model}`;
}

function botSettingsMeta(bot: BotSettingsView, t: ReturnType<typeof useT>): string {
  const normalized = normalizeBotSettings(bot);
  const connections = normalized.connections.length + (qqBotAdded(normalized.qq) ? 1 : 0);
  if (connections === 0) return t("settings.botNoConnections");
  if (!normalized.enabled) return t("settings.botDisabledWithConnections", { n: connections });
  return t("settings.botConnectionCount", { n: connections });
}

export function ShortcutsSection() {
  const t = useT();
  const [platform] = useState(() => detectShortcutPlatform());
  const [revision, setRevision] = useState(0);
  const [recording, setRecording] = useState<ShortcutAction | null>(null);
  const [conflict, setConflict] = useState<{ action: ShortcutAction; conflictAction: ShortcutAction } | null>(null);
  const [unsupportedAction, setUnsupportedAction] = useState<ShortcutAction | null>(null);

  useEffect(() => onShortcutsChanged(() => setRevision((value) => value + 1)), []);

  const definitions = shortcutDefinitions();
  const commitShortcut = (action: ShortcutAction, event: ReactKeyboardEvent<HTMLButtonElement>) => {
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      setConflict(null);
      setUnsupportedAction(null);
      setRecording(null);
      return;
    }
    const combo = comboFromKeyboardEvent(event.nativeEvent);
    if (!combo) return;
    if (!shortcutAcceptsCombo(action, combo)) {
      // Let the browser move focus before onBlur cancels recording. Updating
      // recording state synchronously here can keep focus on the re-rendered
      // button in WebKit.
      if (event.key === "Tab") {
        const recorder = event.currentTarget;
        queueMicrotask(() => {
          // Native Tab normally moves focus first. If this WebView does not,
          // release focus so the recorder cannot become a keyboard trap.
          if (document.activeElement === recorder) recorder.blur();
        });
        return;
      }
      event.preventDefault();
      event.stopPropagation();
      setConflict(null);
      setUnsupportedAction(action);
      return;
    }
    event.preventDefault();
    event.stopPropagation();
    const conflictDefinition = shortcutConflict(action, combo, platform);
    if (conflictDefinition) {
      setUnsupportedAction(null);
      setConflict({ action, conflictAction: conflictDefinition.action });
      return;
    }
    saveCustomShortcut(action, combo);
    setConflict(null);
    setUnsupportedAction(null);
    setRecording(null);
    setRevision((value) => value + 1);
  };

  return (
    <SettingsSection
      title={t("settings.shortcutsTitle")}
      description={t("settings.shortcutsHint")}
      actions={
        <button
          className="chip chip--icon"
          type="button"
          title={t("settings.shortcutsResetAll")}
          aria-label={t("settings.shortcutsResetAll")}
          onClick={() => {
            resetCustomShortcuts();
            setConflict(null);
            setUnsupportedAction(null);
            setRecording(null);
            setRevision((value) => value + 1);
          }}
        >
          <RefreshCw size={14} />
        </button>
      }
    >
      <div className="shortcuts-settings" data-revision={revision}>
        {conflict && (
          <div className="shortcuts-settings__conflict" role="alert">
            {t("settings.shortcutsConflict", {
              action: t(definitions.find((definition) => definition.action === conflict.action)?.labelKey ?? "settings.tab.shortcuts"),
              conflict: t(definitions.find((definition) => definition.action === conflict.conflictAction)?.labelKey ?? "settings.tab.shortcuts"),
            })}
          </div>
        )}
        {unsupportedAction && (
          <div className="shortcuts-settings__conflict" role="alert">
            {t("settings.shortcutsEnterOnly", {
              action: t(definitions.find((definition) => definition.action === unsupportedAction)?.labelKey ?? "settings.tab.shortcuts"),
            })}
          </div>
        )}
        {definitions.map((definition) => {
          const resolved = resolvedShortcutCombo(definition.action, platform);
          const defaultCombo = definition.defaults[platform];
          const display = formatShortcutCombo(resolved, platform);
          const isCustom = formatShortcutCombo(resolved, platform) !== formatShortcutCombo(defaultCombo, platform);
          const isRecording = recording === definition.action;
          return (
            <div className="shortcuts-settings__row" key={definition.action}>
              <div className="shortcuts-settings__copy">
                <div className="shortcuts-settings__label">{t(definition.labelKey)}</div>
                <div className="shortcuts-settings__desc">{t(definition.descriptionKey)}</div>
              </div>
              <div className="shortcuts-settings__control">
                <button
                  className={`shortcuts-settings__key${isRecording ? " shortcuts-settings__key--recording" : ""}${definition.configurable === false ? " shortcuts-settings__key--locked" : ""}`}
                  type="button"
                  data-shortcut-action={definition.action}
                  disabled={definition.configurable === false}
                  aria-label={isRecording ? t("settings.shortcutsRecording") : display}
                  aria-pressed={isRecording}
                  onClick={(event) => {
                    setRecording(definition.action);
                    setConflict(null);
                    setUnsupportedAction(null);
                    // WebKit (the desktop WKWebView) does not focus buttons on
                    // click, and the recorder listens for keys on the button —
                    // without this the recorder never receives any keydown.
                    event.currentTarget.focus();
                  }}
                  onBlur={() => {
                    if (!isRecording) return;
                    setConflict(null);
                    setUnsupportedAction(null);
                    setRecording(null);
                  }}
                  onKeyDown={(event) => isRecording && commitShortcut(definition.action, event)}
                >
                  {isRecording ? t("settings.shortcutsRecording") : <ShortcutComboDisplay combo={resolved} platform={platform} />}
                </button>
                <button
                  className="chip"
                  type="button"
                  disabled={!isCustom}
                  onClick={() => {
                    saveCustomShortcut(definition.action, null);
                    setConflict(null);
                    setUnsupportedAction(null);
                    setRecording(null);
                    setRevision((value) => value + 1);
                  }}
                >
                  {t("settings.shortcutsReset")}
                </button>
              </div>
            </div>
          );
        })}
      </div>
    </SettingsSection>
  );
}

// allRefs flattens providers into "provider/model" refs for the model selectors.
export function allRefs(s: SettingsView): string[] {
  const out: string[] = [];
  for (const p of s.providers) {
    if (!p.added || p.hidden || !providerIsConfigured(p)) continue;
    for (const m of p.models) out.push(`${p.name}/${m}`);
  }
  return out;
}

// toRef normalises a stored model id (a provider name, a bare model, or a ref) to
// a "provider/model" ref so a <select> of refs can show it selected.
export function toRef(model: string, s: SettingsView): string {
  if (!model) return "";
  if (model.includes("/")) return model;
  const byName = s.providers.find((p) => p.name === model);
  if (byName) return `${byName.name}/${byName.default || byName.models[0] || ""}`;
  const byModel = s.providers.find((p) => p.models.includes(model));
  if (byModel) return `${byModel.name}/${model}`;
  return model;
}

const PROXY_MODES = ["auto", "custom", "off"] as const;

// EFFORT_PRESETS and the alias folding live in lib/effortTiers.ts (task 254,
// user ruling on task 251: four honest tiers, wire keeps the eight-level set).
// Re-exported here because the subagent pickers import them from this module.
// 任务 1151：foldEffortMenu 支撑子代理 effort 行的动态档位域渲染。
export { EFFORT_PRESETS, normalizeEffortForMenu } from "../lib/effortTiers";
import { EFFORT_PRESETS, foldEffortCurrent, foldEffortMenu, sortEffortLevels } from "../lib/effortTiers";
const COMPACT_RATIO_PRESETS = [
  [0.7, "settings.compactRatioPreset.70", "settings.compactRatioPresetEffect.70"],
  [0.8, "settings.compactRatioPreset.80", "settings.compactRatioPresetEffect.80"],
  [0.85, "settings.compactRatioPreset.85", "settings.compactRatioPresetEffect.85"],
] as const;
const REASONING_PROTOCOLS: readonly string[] = ["", "deepseek", "glm", "kimi-k3", "openai", "none"];
const THINKING_MODES: readonly string[] = ["", "enabled", "disabled", "adaptive"];
const PROXY_TYPES = ["http", "https", "socks5", "socks5h"] as const;
const LANGUAGE_PREFS: LangPref[] = ["", "zh", "en"];
const TOOL_APPROVAL_MODES = ["ask", "auto", "yolo"] as const;
const BOT_TOOL_APPROVAL_MODES = ["", "ask", "auto", "yolo"] as const;
const BOT_QUEUE_MODES = ["steer", "followup", "collect", "interrupt"] as const;
const BOT_QUEUE_DROPS = ["summarize", "old", "new"] as const;
const BOT_ROUTE_CHAT_TYPES = ["", "dm", "group", "guild", "direct", "thread"] as const;

type ProxyMode = (typeof PROXY_MODES)[number];

function normalizeProxyMode(mode: string): ProxyMode {
  switch (mode) {
    case "custom":
      return "custom";
    case "off":
      return "off";
    default:
      return "auto";
  }
}

function normalizeNetworkView(network: NetworkView): NetworkView {
  return { ...network, proxyMode: normalizeProxyMode(network.proxyMode) };
}

function normalizeReasoningProtocol(protocol: string | undefined): string {
  return REASONING_PROTOCOLS.includes(protocol ?? "") ? protocol ?? "" : "";
}

function normalizeThinkingMode(thinking: string | undefined): string {
  const v = String(thinking ?? "").trim().toLowerCase();
  return THINKING_MODES.includes(v) ? v : "";
}

export function providerEditorEffectiveKind(isNewCustomProvider: boolean, kind: string, kinds: string[]): string {
  void isNewCustomProvider;
  const selected = kind.trim();
  return selected || kinds[0] || "openai";
}

function formatProviderHeaders(headers: Record<string, string> | null | undefined): string {
  const entries = Object.entries(headers ?? {})
    .map(([key, value]) => [key.trim(), String(value ?? "").trim()] as const)
    .filter(([key, value]) => key && value)
    .sort(([a], [b]) => a.localeCompare(b));
  return entries.map(([key, value]) => `${key}: ${value}`).join("\n");
}

function parseProviderHeaders(raw: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const line of raw.split(/\r?\n/)) {
    const trimmed = line.trim();
    if (!trimmed || trimmed.startsWith("#")) continue;
    const colon = trimmed.indexOf(":");
    const eq = trimmed.indexOf("=");
    const cut = colon >= 0 && (eq < 0 || colon < eq) ? colon : eq;
    if (cut <= 0) continue;
    const key = trimmed.slice(0, cut).trim();
    const value = trimmed.slice(cut + 1).trim();
    if (key && value) out[key] = value;
  }
  return out;
}

function sortedJSONValue(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(sortedJSONValue);
  if (value && typeof value === "object") {
    const out: Record<string, unknown> = {};
    for (const key of Object.keys(value as Record<string, unknown>).sort((a, b) => a.localeCompare(b))) {
      out[key] = sortedJSONValue((value as Record<string, unknown>)[key]);
    }
    return out;
  }
  return value;
}

function formatSettingsError(error: unknown, t: ReturnType<typeof useT>): string {
  const msg = String((error as Error)?.message ?? error ?? "").trim();
  const unknownModel = /^unknown model (.+)$/i.exec(msg);
  if (unknownModel) return t("settings.errorUnknownModel", { model: unknownModel[1] });
  const providerNotAdded = /^model (.+) is not available because provider (.+) is not added$/i.exec(msg);
  if (providerNotAdded) return t("settings.errorModelProviderMissing", { model: providerNotAdded[1], provider: providerNotAdded[2] });
  const providerNoKey = /^model (.+) is not available because provider (.+) has no key$/i.exec(msg);
  if (providerNoKey) return t("settings.errorModelProviderNoKey", { model: providerNoKey[1], provider: providerNoKey[2] });
  if (/^background session is still open; reopen or close it before upgrading the DeepSeek provider protocol$/i.test(msg)) {
    return t("settings.errorProviderDetached");
  }
  const removeAccessBusy = /^finish or cancel active work using (.+) before removing the provider access$/i.exec(msg);
  if (removeAccessBusy) return t("settings.errorRemoveAccessBusy", { provider: removeAccessBusy[1] });
  const removeAccessDetached = /^background session is still using (.+); reopen or close it before removing the provider access$/i.exec(msg);
  if (removeAccessDetached) return t("settings.errorProviderDetached");
  const removeAccessNoFallback = /^remove provider access: (.+) is in use and no other configured provider exists$/i.exec(msg);
  if (removeAccessNoFallback) return t("settings.errorRemoveProviderNoFallback", { provider: removeAccessNoFallback[1] });
  const deleteProviderNoFallback = /^remove provider: (.+) is in use and no other configured provider exists$/i.exec(msg);
  if (deleteProviderNoFallback) return t("settings.errorRemoveProviderNoFallback", { provider: deleteProviderNoFallback[1] });
  const deleteProviderBusy = /^finish or cancel active work using (.+) before deleting the provider$/i.exec(msg);
  if (deleteProviderBusy) return t("settings.errorDeleteProviderBusy", { provider: deleteProviderBusy[1] });
  const deleteProviderDetached = /^background session is still using (.+); reopen or close it before deleting the provider$/i.exec(msg);
  if (deleteProviderDetached) return t("settings.errorProviderDetached");
  const saveBeforeRemoveAccess = /^save current session before removing provider access: (.+)$/is.exec(msg);
  if (saveBeforeRemoveAccess) return t("settings.errorSaveBeforeRemoveAccess", { err: saveBeforeRemoveAccess[1] });
  const saveBeforeDeleteProvider = /^save current session before deleting provider: (.+)$/is.exec(msg);
  if (saveBeforeDeleteProvider) return t("settings.errorSaveBeforeDeleteProvider", { err: saveBeforeDeleteProvider[1] });
  const removeProviderUsed = /^remove provider: (.+) is used by open tabs and no other configured provider exists$/i.exec(msg);
  if (removeProviderUsed) return t("settings.errorRemoveProviderNoFallback", { provider: removeProviderUsed[1] });
  // Task 147: the rebuild guard refuses a write while the controller still has
  // active work (desktop/app.go rebuildBusyError). Say why, and name the next step
  // through entry points that already exist: the composer's stop control, answering
  // a pending prompt, and the task panel's per-job stop.
  if (/^active work is still running;/i.test(msg)) return t("settings.errorRebuildBusy");
  // Task 325: enabling the autopilot default while the new-session approval
  // default is ask/auto is refused (desktop/settings_app.go). The Go error
  // names the config key; the panel names the switch the user can actually
  // flip, in the user's language.
  if (/autopilot requires the yolo approval mode/i.test(msg)) return t("settings.errorAutopilotRequiresYolo");
  return msg || t("settings.errorUnknown");
}

// Task 147: one settings page is one busy scope, so a pending save only disables
// the page whose controls started it. The model pages render the same mounted
// section, so they deliberately share one scope.
const SETTINGS_PANEL_SCOPE = "panel";
function settingsApplyScope(tab: SettingsTab): string {
  if (tab === "models" || tab === "providers" || tab === "model-stats") return "page:models";
  return "page:" + tab;
}

function validateProviderExtraBodyValue(value: unknown, path = "extra_body", t?: ReturnType<typeof useT>): void {
  if (value === null) {
    throw new Error(t ? t("settings.providerExtraBodyNull", { path }) : `${path} cannot contain null`);
  }
  if (Array.isArray(value)) {
    value.forEach((item, index) => validateProviderExtraBodyValue(item, `${path}[${index}]`, t));
    return;
  }
  if (typeof value === "object") {
    for (const [key, child] of Object.entries(value as Record<string, unknown>)) {
      validateProviderExtraBodyValue(child, `${path}.${key}`, t);
    }
  }
}

export function formatProviderExtraBody(extraBody: Record<string, unknown> | null | undefined): string {
  const cleaned: Record<string, unknown> = {};
  for (const [rawKey, value] of Object.entries(extraBody ?? {})) {
    const key = rawKey.trim();
    if (!key || value === undefined) continue;
    cleaned[key] = value;
  }
  if (Object.keys(cleaned).length === 0) return "";
  return JSON.stringify(sortedJSONValue(cleaned), null, 2);
}

export function parseProviderExtraBody(raw: string, t?: ReturnType<typeof useT>): Record<string, unknown> {
  const trimmed = raw.trim();
  if (!trimmed) return {};
  const parsed = JSON.parse(trimmed) as unknown;
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
    throw new Error(t ? t("settings.providerExtraBodyObjectRequired") : "extra body must be a JSON object");
  }
  validateProviderExtraBodyValue(parsed, "extra_body", t);
  const out: Record<string, unknown> = {};
  for (const [rawKey, value] of Object.entries(parsed as Record<string, unknown>)) {
    const key = rawKey.trim();
    if (key) out[key] = value;
  }
  return out;
}

export function providerExtraBodyParseError(error: unknown, t: ReturnType<typeof useT>): string {
  if (error instanceof SyntaxError) return t("settings.providerExtraBodyError");
  const message = String((error as Error)?.message ?? error ?? "").trim();
  return message || t("settings.providerExtraBodyError");
}

function providerModelFetchFallbackMessage(error: unknown, t: ReturnType<typeof useT>): string {
  const message = String((error as Error)?.message ?? error);
  if (/\bstatus\s+(401|403)\b/i.test(message)) {
    return t("settings.fetchModelsManualFallbackAuth");
  }
  if (/\bstatus\s+(404|405)\b/i.test(message)) {
    return t("settings.fetchModelsManualFallbackUnsupported");
  }
  if (/\b(status\s+5\d\d|request failed|network|timeout|timed out|connection|deadline|fetch failed)\b/i.test(message)) {
    return t("settings.fetchModelsManualFallbackNetwork");
  }
  if (/\b(decode response|invalid character|unexpected end|unexpected format)\b/i.test(message)) {
    return t("settings.fetchModelsManualFallbackDecode");
  }
  return t("settings.fetchModelsManualFallbackGeneric", { err: message });
}

function normalizeReasoningLanguage(lang: string | undefined): string {
  const v = String(lang ?? "").trim().toLowerCase();
  return v === "zh" || v === "en" ? v : "auto";
}

function normalizeBotQueueMode(mode: unknown): string {
  const raw = String(mode ?? "").trim().toLowerCase();
  return BOT_QUEUE_MODES.includes(raw as any) ? raw : "steer";
}

function normalizeBotQueueDrop(mode: unknown): string {
  const raw = String(mode ?? "").trim().toLowerCase();
  return BOT_QUEUE_DROPS.includes(raw as any) ? raw : "summarize";
}

function normalizeBotRouteChatType(value: unknown): string {
  const raw = String(value ?? "").trim().toLowerCase();
  return BOT_ROUTE_CHAT_TYPES.includes(raw as any) ? raw : "";
}

function normalizeBotRoute(raw: any): BotRouteView {
  return {
    connectionId: String(raw?.connectionId ?? "").trim(),
    platform: String(raw?.platform ?? "").trim().toLowerCase(),
    chatType: normalizeBotRouteChatType(raw?.chatType),
    chatId: String(raw?.chatId ?? "").trim(),
    userId: String(raw?.userId ?? "").trim(),
    threadId: String(raw?.threadId ?? "").trim(),
    model: String(raw?.model ?? "").trim(),
    toolApprovalMode: normalizeBotToolApprovalMode(raw?.toolApprovalMode),
    workspaceRoot: String(raw?.workspaceRoot ?? "").trim(),
  };
}

function emptyBotRoute(): BotRouteView {
  return {
    connectionId: "",
    platform: "",
    chatType: "",
    chatId: "",
    userId: "",
    threadId: "",
    model: "",
    toolApprovalMode: "",
    workspaceRoot: "",
  };
}

function botRouteHasValue(route: BotRouteView): boolean {
  return Boolean(
    route.connectionId ||
    route.platform ||
    route.chatType ||
    route.chatId ||
    route.userId ||
    route.threadId ||
    route.model ||
    route.toolApprovalMode ||
    route.workspaceRoot
  );
}

function defaultBotSettings(): BotSettingsView {
  return {
    enabled: false,
    model: "",
    toolApprovalMode: "ask",
    maxSteps: 0,
    debounceMs: 1500,
    queueMode: "steer",
    queueCap: 20,
    queueDrop: "summarize",
    ignoreSelfMessages: true,
    selfUserIds: {
      qq: [],
      feishu: [],
      weixin: [],
      dingtalk: [],
    },
    control: {
      enabled: false,
      addr: "127.0.0.1:37913",
      tokenEnv: "REASONIX_BOT_CONTROL_TOKEN",
    },
    pairing: {
      enabled: true,
      requestTtlMinutes: 60,
      maxPendingPerPlatform: 3,
    },
    routes: [],
    allowlist: {
      enabled: true,
      allowAll: false,
      qqUsers: [],
      feishuUsers: [],
      weixinUsers: [],
      qqApprovers: [],
      feishuApprovers: [],
      weixinApprovers: [],
      qqAdmins: [],
      feishuAdmins: [],
      weixinAdmins: [],
      qqGroups: [],
      feishuGroups: [],
      weixinGroups: [],
      dingtalkUsers: [],
      dingtalkApprovers: [],
      dingtalkAdmins: [],
      dingtalkGroups: [],
    },
    qq: { enabled: false, appId: "", appSecretEnv: "QQ_BOT_APP_SECRET", secretSet: false, sandbox: false, model: "", toolApprovalMode: "ask", workspaceRoot: "", access: defaultBotAccess() },
    feishu: {
      enabled: false,
      domain: "feishu",
      appId: "",
      appSecretEnv: "FEISHU_BOT_APP_SECRET",
      secretSet: false,
      verificationToken: "",
      mode: "webhook",
      webhookPort: 8080,
      requireMention: true,
    },
    weixin: {
      enabled: false,
      accountId: "default",
      tokenEnv: "WEIXIN_BOT_TOKEN",
      tokenSet: false,
      apiBase: "https://ilinkai.weixin.qq.com",
    },
    dingtalk: {
      enabled: false,
      clientId: "",
      clientSecretEnv: "DINGTALK_CLIENT_SECRET",
      secretSet: false,
      botName: "",
      requireMention: true,
      model: "",
      toolApprovalMode: "",
      workspaceRoot: "",
      access: defaultBotAccess(),
    },
    connections: [],
  };
}

function defaultBotAccess(): BotAccessView {
  return {
    enabled: true,
    allowAll: false,
    pairingEnabled: true,
    users: [],
    groups: [],
    approvers: [],
    admins: [],
  };
}

function normalizeBotAccess(raw: any, fallback: BotAccessView = defaultBotAccess()): BotAccessView {
  const access = raw ?? fallback;
  return {
    enabled: access.enabled !== false,
    allowAll: Boolean(access.allowAll),
    pairingEnabled: access.pairingEnabled !== false,
    users: asArray(access.users),
    groups: asArray(access.groups),
    approvers: asArray(access.approvers),
    admins: asArray(access.admins),
  };
}

function normalizeBotSettings(bot: BotSettingsView | null | undefined): BotSettingsView {
  const fallback = defaultBotSettings();
  const allowlist = bot?.allowlist ?? fallback.allowlist;
  const selfUserIds = bot?.selfUserIds ?? fallback.selfUserIds;
  const control = bot?.control ?? fallback.control;
  const pairing = bot?.pairing ?? fallback.pairing;
  const mode = bot?.feishu?.mode === "websocket" ? "websocket" : "webhook";
  return {
    ...fallback,
    ...bot,
    toolApprovalMode: normalizeBotToolApprovalMode(bot?.toolApprovalMode),
    maxSteps: Math.max(0, Number(bot?.maxSteps ?? fallback.maxSteps) || 0),
    debounceMs: Number(bot?.debounceMs) || fallback.debounceMs,
    queueMode: normalizeBotQueueMode(bot?.queueMode),
    queueCap: Math.max(0, Math.floor(Number(bot?.queueCap ?? fallback.queueCap) || 0)),
    queueDrop: normalizeBotQueueDrop(bot?.queueDrop),
    ignoreSelfMessages: bot?.ignoreSelfMessages !== false,
    selfUserIds: {
      qq: asArray(selfUserIds.qq),
      feishu: asArray(selfUserIds.feishu),
      weixin: asArray(selfUserIds.weixin),
      dingtalk: asArray(selfUserIds.dingtalk),
    },
    control: {
      enabled: Boolean(control.enabled),
      addr: String(control.addr ?? fallback.control.addr),
      tokenEnv: String(control.tokenEnv ?? fallback.control.tokenEnv),
    },
    pairing: {
      enabled: pairing.enabled !== false,
      requestTtlMinutes: Math.max(0, Math.floor(Number(pairing.requestTtlMinutes ?? fallback.pairing.requestTtlMinutes) || 0)),
      maxPendingPerPlatform: Math.max(0, Math.floor(Number(pairing.maxPendingPerPlatform ?? fallback.pairing.maxPendingPerPlatform) || 0)),
    },
    routes: asArray(bot?.routes).map(normalizeBotRoute).filter(botRouteHasValue),
    allowlist: {
      ...fallback.allowlist,
      ...allowlist,
      qqUsers: asArray(allowlist.qqUsers),
      feishuUsers: asArray(allowlist.feishuUsers),
      weixinUsers: asArray(allowlist.weixinUsers),
      qqApprovers: asArray(allowlist.qqApprovers),
      feishuApprovers: asArray(allowlist.feishuApprovers),
      weixinApprovers: asArray(allowlist.weixinApprovers),
      qqAdmins: asArray(allowlist.qqAdmins),
      feishuAdmins: asArray(allowlist.feishuAdmins),
      weixinAdmins: asArray(allowlist.weixinAdmins),
      qqGroups: asArray(allowlist.qqGroups),
      feishuGroups: asArray(allowlist.feishuGroups),
      weixinGroups: asArray(allowlist.weixinGroups),
      dingtalkUsers: asArray(allowlist.dingtalkUsers),
      dingtalkApprovers: asArray(allowlist.dingtalkApprovers),
      dingtalkAdmins: asArray(allowlist.dingtalkAdmins),
      dingtalkGroups: asArray(allowlist.dingtalkGroups),
    },
    qq: {
      ...fallback.qq,
      ...bot?.qq,
      model: String(bot?.qq?.model ?? fallback.qq.model).trim(),
      toolApprovalMode: normalizeBotToolApprovalMode(bot?.qq?.toolApprovalMode),
      workspaceRoot: String(bot?.qq?.workspaceRoot ?? fallback.qq.workspaceRoot).trim(),
      access: normalizeBotAccess(bot?.qq?.access, fallback.qq.access),
    },
    feishu: { ...fallback.feishu, ...bot?.feishu, domain: bot?.feishu?.domain === "lark" ? "lark" : "feishu", mode },
    weixin: { ...fallback.weixin, ...bot?.weixin },
    dingtalk: {
      ...fallback.dingtalk,
      ...bot?.dingtalk,
      toolApprovalMode: normalizeBotToolApprovalMode(bot?.dingtalk?.toolApprovalMode),
      access: normalizeBotAccess(bot?.dingtalk?.access, fallback.dingtalk.access),
    },
    connections: asArray(bot?.connections).map(normalizeBotConnection),
  };
}

function normalizeBotConnection(raw: any) {
  const credential = raw?.credential ?? {};
  const workspaceRoot = String(raw?.workspaceRoot ?? "").trim();
  return {
    id: String(raw?.id ?? "").trim(),
    provider: String(raw?.provider ?? "").trim(),
    domain: String(raw?.domain ?? "").trim(),
    label: String(raw?.label ?? "").trim(),
    enabled: raw?.enabled !== false,
    status: String(raw?.status ?? "disconnected").trim(),
    model: String(raw?.model ?? "").trim(),
    toolApprovalMode: normalizeBotToolApprovalMode(raw?.toolApprovalMode, true),
    workspaceRoot,
    access: normalizeBotAccess(raw?.access),
    credential: {
      appId: String(credential.appId ?? "").trim(),
      appSecretEnv: String(credential.appSecretEnv ?? "").trim(),
      accountId: String(credential.accountId ?? "").trim(),
      tokenEnv: String(credential.tokenEnv ?? "").trim(),
      secretSet: Boolean(credential.secretSet),
    },
    sessionMappings: asArray(raw?.sessionMappings).map((item: any) => ({
      remoteId: String(item?.remoteId ?? "").trim(),
      sessionId: String(item?.sessionId ?? "").trim(),
      sessionSource: String(item?.sessionSource ?? "").trim(),
      chatType: String(item?.chatType ?? "").trim(),
      userId: String(item?.userId ?? "").trim(),
      threadId: String(item?.threadId ?? "").trim(),
      scope: normalizeBotMappingScope(item?.scope, item?.workspaceRoot ?? workspaceRoot),
      workspaceRoot: normalizeBotMappingScope(item?.scope, item?.workspaceRoot ?? workspaceRoot) === "project"
        ? String(item?.workspaceRoot ?? workspaceRoot).trim()
        : "",
      updatedAt: String(item?.updatedAt ?? "").trim(),
    })),
    lastError: String(raw?.lastError ?? "").trim(),
    createdAt: String(raw?.createdAt ?? "").trim(),
    updatedAt: String(raw?.updatedAt ?? "").trim(),
  };
}

function normalizeBotToolApprovalMode(mode: unknown, allowEmpty = false): "ask" | "auto" | "yolo" | "" {
  const raw = String(mode ?? "").trim().toLowerCase();
  if (raw === "") return allowEmpty ? "" : "ask";
  if (raw === "ask") return "ask";
  if (raw === "auto") return "auto";
  if (raw === "yolo" || raw === "full" || raw === "full-access" || raw === "bypass") return "yolo";
  return allowEmpty ? "" : "ask";
}

function normalizeBotMappingScope(scope: unknown, workspaceRoot: unknown): "global" | "project" {
  if (String(scope ?? "").trim() === "project") return "project";
  return String(workspaceRoot ?? "").trim() ? "project" : "global";
}

function normalizeStringMap(value: unknown): Record<string, string> {
  if (!value || typeof value !== "object" || Array.isArray(value)) return {};
  const out: Record<string, string> = {};
  for (const [rawKey, rawValue] of Object.entries(value as Record<string, unknown>)) {
    const key = rawKey.trim();
    const val = String(rawValue ?? "").trim();
    if (key && val) out[key] = val;
  }
  return out;
}

function normalizeExtraBodyMap(value: unknown): Record<string, unknown> {
  if (!value || typeof value !== "object" || Array.isArray(value)) return {};
  const out: Record<string, unknown> = {};
  for (const [rawKey, rawValue] of Object.entries(value as Record<string, unknown>)) {
    const key = rawKey.trim();
    if (key && rawValue !== undefined) out[key] = rawValue;
  }
  return out;
}

export function normalizeProviderView(p: ProviderView): ProviderView {
  const visionModels = asArray(p.visionModels);
  const highSpeedModels = asArray(p.highSpeedModels);
  const modelCapabilities = asArray(p.modelCapabilities).flatMap((item) => {
    if (!item || typeof item !== "object") return [];
    const raw = item as Partial<ProviderModelCapabilityView>;
    const model = String(raw.model ?? "").trim();
    if (!model) return [];
    return [{
      automaticState: raw.automaticState,
      automaticSource: raw.automaticSource,
      imageInputEnableAllowed: raw.imageInputEnableAllowed,
      imageInputBlockReason: raw.imageInputBlockReason,
      model,
      inputModalities: asArray(raw.inputModalities).map(String),
      state: String(raw.state ?? "unknown"),
      source: String(raw.source ?? "unknown"),
    }];
  });
  const requiresKey = providerRequiresKey(p);
  return {
    ...p,
    name: String(p.name ?? ""),
    baseUrl: String(p.baseUrl ?? ""),
    builtIn: Boolean(p.builtIn),
    added: Boolean(p.added),
    chatUrl: p.chatUrl ?? "",
    requestUrl: p.requestUrl ?? "",
    models: asArray(p.models),
    visionModels,
    modelCapabilities,
    visionModelsConfigured: Boolean(p.visionModelsConfigured ?? visionModels.length > 0),
    visionCapability: p.visionCapability === "unsupported" || p.visionCapability === "configurable"
      ? p.visionCapability
      : undefined,
    highSpeedModels,
    modelsUrl: p.modelsUrl ?? "",
    headers: normalizeStringMap(p.headers),
    extraBody: normalizeExtraBodyMap(p.extraBody),
    authHeader: Boolean(p.authHeader),
    noProxy: Boolean(p.noProxy),
    reasoningProtocol: normalizeReasoningProtocol(p.reasoningProtocol),
    thinking: normalizeThinkingMode(p.thinking),
    webSearch: Boolean(p.webSearch),
    serverWebSearchCapability: typeof p.serverWebSearchCapability === "boolean"
      ? p.serverWebSearchCapability
      : undefined,
    supportedEfforts: asArray(p.supportedEfforts),
    modelOverrides: asArray(p.modelOverrides),
    recommendedUpgradeAvailable: Boolean(p.recommendedUpgradeAvailable),
    requiresKey,
    configured: providerIsConfigured({ ...p, requiresKey }),
    keySource: p.keySource ?? "",
    keySourcePath: p.keySourcePath ?? "",
    modelCatalogFingerprint: p.modelCatalogFingerprint ?? "",
  };
}

type ProviderPresetStatus = NonNullable<ProviderPresetView["status"]> | "partial";

function normalizeProviderPresetStatus(status: ProviderPresetView["status"] | undefined, added: boolean): ProviderPresetStatus {
  if (status === "installed" || status === "installed_modified" || status === "partial" || status === "name_conflict" || status === "similar_existing") return status;
  return added ? "installed" : "available";
}

function normalizeProviderPresetView(p: ProviderPresetView): ProviderPresetView {
  const requiresKey = Boolean(p.requiresKey ?? p.keyEnv);
  const configured = Boolean(p.configured ?? (!requiresKey || p.keySet));
  const status = normalizeProviderPresetStatus(p.status, Boolean(p.added));
  return {
    ...p,
    id: String(p.id ?? "").trim(),
    label: String(p.label ?? "").trim(),
    description: String(p.description ?? "").trim(),
    keyEnv: String(p.keyEnv ?? "").trim(),
    providerNames: asArray(p.providerNames),
    models: asArray(p.models),
    added: Boolean(p.added || status === "installed" || status === "installed_modified" || status === "partial" || status === "name_conflict"),
    status,
    statusProviderNames: asArray(p.statusProviderNames),
    missingProviderNames: asArray(p.missingProviderNames),
    keySet: Boolean(p.keySet),
    requiresKey,
    configured,
    keySource: p.keySource ?? "",
    keySourcePath: p.keySourcePath ?? "",
  };
}

function normalizeSettingsView(view: SettingsView | null | undefined): SettingsView | null {
  if (!view) return null;
  const permissions = view.permissions ?? { mode: "ask", allow: [], ask: [], deny: [] };
  const sandbox = view.sandbox ?? { bash: "enforce", network: false, workspaceRoot: "", allowWrite: [], effectiveWorkspaceRoot: "", effectiveWriteRoots: [], shell: "auto", effectiveShell: "" };
  const network = view.network ?? {
    proxyMode: "auto",
    proxyUrl: "",
    noProxy: "",
    proxy: { type: "socks5", server: "", port: 0, username: "", password: "" },
  };
  const agent = view.agent ?? { temperature: 0, maxSteps: 0, plannerMaxSteps: 0, maxSubagentDepth: 2, maxSubagentConcurrency: 6, maxParallelWriters: 3, systemPrompt: "", reasoningLanguage: "auto", compactRatio: 0.80 };
  agent.plannerMaxSteps = Number.isFinite(agent.plannerMaxSteps) ? Math.max(0, Math.trunc(agent.plannerMaxSteps)) : 0;
  agent.maxSteps = Number.isFinite(agent.maxSteps) ? Math.max(0, Math.trunc(agent.maxSteps)) : 0;
  agent.maxSubagentDepth = Number.isFinite(agent.maxSubagentDepth) && agent.maxSubagentDepth <= 1 ? 1 : 2;
  agent.reasoningLanguage = normalizeReasoningLanguage(agent.reasoningLanguage);
  agent.compactRatio = Number.isFinite(agent.compactRatio) && Number(agent.compactRatio) > 0 ? Number(agent.compactRatio) : 0.80;
  agent.effectiveCompactRatio = Number.isFinite(agent.effectiveCompactRatio) && Number(agent.effectiveCompactRatio) > 0
    ? Number(agent.effectiveCompactRatio)
    : agent.compactRatio;
  agent.compactRatioOverridden = Boolean(agent.compactRatioOverridden);
  return {
    ...view,
    webSearchModel: view.webSearchModel || "auto",
    webSearchModels: asArray(view.webSearchModels).filter((ref): ref is string => typeof ref === "string"),
    providers: asArray(view.providers).map(normalizeProviderView),
    officialProviders: asArray(view.officialProviders).map(normalizeProviderView),
    providerPresets: asArray(view.providerPresets).map(normalizeProviderPresetView).filter((p) => p.id),
    providerKinds: asArray(view.providerKinds),
    permissions: {
      ...permissions,
      allow: asArray(permissions.allow),
      ask: asArray(permissions.ask),
      deny: asArray(permissions.deny),
    },
    sandbox: {
      ...sandbox,
      allowWrite: asArray(sandbox.allowWrite),
      effectiveWorkspaceRoot: String(sandbox.effectiveWorkspaceRoot ?? ""),
      effectiveWriteRoots: asArray(sandbox.effectiveWriteRoots),
      effectiveShell: String(sandbox.effectiveShell ?? sandbox.shell ?? ""),
    },
    network: {
      ...network,
      proxy: network.proxy ?? { type: "socks5", server: "", port: 0, username: "", password: "" },
    },
    agent,
    bot: normalizeBotSettings(view.bot),
    autoPlan: "off",
    defaultToolApprovalMode: normalizeToolApprovalMode(view.defaultToolApprovalMode),
    autoApproveTools: Boolean(view.autoApproveTools ?? view.bypass),
    bypass: Boolean(view.autoApproveTools ?? view.bypass),
    desktopLanguage: normalizeLangPref(view.desktopLanguage),
    desktopCurrency: normalizeDesktopCurrency(view.desktopCurrency),
    desktopLayoutStyle: normalizeDesktopLayoutStyle(view.desktopLayoutStyle),
    desktopTheme: normalizeThemePreference(view.desktopTheme),
    desktopThemeStyle: normalizeThemeStyleForTheme(view.desktopThemeStyle, normalizeThemePreference(view.desktopTheme)),
    desktopTerminalTheme: normalizeTerminalThemePreference(view.desktopTerminalTheme),
    closeBehavior: normalizeCloseBehavior(view.closeBehavior),
    sessionExperience: view.sessionExperience === "deep" ? "deep" : view.sessionExperience === "concise" ? "concise" : "standard",
    displayMode: "standard",
    statusBarStyle: normalizeStatusBarStyle(view.statusBarStyle),
    statusBarItems: normalizeStatusBarItems(view.statusBarItems),
    conversationWidth: normalizeConversationWidth(view.conversationWidth),
    checkUpdates: view.checkUpdates !== false,
    // tl1998: beacon switch defaults on (decision A); an absent field from an
    // older payload keeps the enabled default.
    beaconTelemetry: view.beaconTelemetry !== false,
    updateChannel: "stable",
  };
}

type DesktopCurrency = "" | "CNY" | "USD";

function normalizeDesktopCurrency(currency: string | undefined): DesktopCurrency {
  return currency === "CNY" || currency === "USD" ? currency : "";
}

type CloseBehavior = "background" | "quit";

function normalizeCloseBehavior(mode: string | undefined): CloseBehavior {
  return mode === "quit" ? "quit" : "background";
}

function desktopLayoutStyleLabel(style: DesktopLayoutStyle, t: ReturnType<typeof useT>): string {
  return t(`settings.desktopLayoutStyle.${style}`);
}

type StatusBarStyle = "icon" | "text";
function normalizeStatusBarStyle(style: string | undefined): StatusBarStyle {
  return style === "text" ? "text" : "icon";
}

function statusBarItemLabel(id: StatusBarItemId, t: ReturnType<typeof useT>): string {
  switch (id) {
    case "workspace":
      return t("settings.statusBarItem.workspace");
    case "cache":
      return t("status.cacheLabel");
    case "cache_avg":
      return t("status.cacheAvgLabel");
    case "session_tokens":
      return t("status.sessionTokensLabel");
    case "turn_tokens":
      return t("status.turnTokensLabel");
    case "turn_tps":
      return t("status.tpsLabel");
    case "turn_output_tokens":
      return t("status.outputTokensLabel");
    case "turn_cache_tokens":
      return t("status.cacheTokensLabel");
    case "turn_cost":
      return t("status.turnCostLabel");
    case "session_turns":
      return t("status.sessionTurnsLabel");
    case "context":
      return t("status.ctxLabel");
    case "compact":
      return t("status.compactLabel");
    case "cost":
      return t("status.costLabel");
    case "balance":
      return t("status.balanceLabel");
    case "plan":
      return t("status.planLabel");
    case "mcp":
      return t("settings.statusBarItem.mcp");
    // tl1500: the two session-metric entries reuse their chip label keys —
    // the settings row, the status bar text style and the tooltip stay one
    // wording (same reuse face as session_tokens → status.sessionTokensLabel).
    case "session_requests":
      return t("status.requestsLabel");
    case "session_elapsed":
      return t("status.elapsedLabel");
  }
}

function closeBehaviorLabel(mode: CloseBehavior, t: ReturnType<typeof useT>): string {
  return mode === "quit" ? t("settings.closeBehavior.quit") : t("settings.closeBehavior.background");
}

function permissionModeLabel(mode: string, t: ReturnType<typeof useT>): string {
  switch (mode) {
    case "allow":
      return t("settings.modeAllowShort");
    case "deny":
      return t("settings.modeDenyShort");
    default:
      return t("settings.modeAskShort");
  }
}

function sandboxModeLabel(mode: string, t: ReturnType<typeof useT>): string {
  return mode === "off" ? t("settings.bashOffShort") : t("settings.bashEnforceShort");
}

function providerKindLabel(kind: string, _t: ReturnType<typeof useT>): string {
  return providerProtocolLabel(kind);
}

function providerKindHint(kind: string, t: ReturnType<typeof useT>): string {
  if (kind === "responses" || kind === "dashscope-responses") return providerProtocolLabel(kind);
  return kind === "responses" ? t("settings.catalog.responsesHint") : kind === "anthropic" ? t("settings.providerProtocolAnthropicHint") : t("settings.providerProtocolOpenAIHint");
}

function reasoningProtocolLabel(protocol: string, t: ReturnType<typeof useT>): string {
  switch (protocol) {
    case "deepseek":
      return t("settings.reasoningProtocol.deepseek");
    case "glm": return t("settings.reasoningProtocol.glm");
    case "kimi-k3": return t("settings.reasoningProtocol.kimiK3");
    case "openai":
      return t("settings.reasoningProtocol.openai");
    case "none":
      return t("settings.reasoningProtocol.none");
    default:
      return t("settings.reasoningProtocol.auto");
  }
}

function thinkingModeLabel(mode: string, t: ReturnType<typeof useT>): string {
  switch (mode) {
    case "enabled":
      return t("settings.thinkingMode.enabled");
    case "disabled":
      return t("settings.thinkingMode.disabled");
    case "adaptive":
      return t("settings.thinkingMode.adaptive");
    default:
      return t("settings.thinkingMode.auto");
  }
}
function GeneralSection({ s, busy, apply, agentRunning }: SectionProps & { agentRunning: boolean }) {
	const [foldExcess, setFoldExcess] = useState(loadFoldExcessSessions);
  const { setPref } = useI18n();
  const t = useT();
  const closeBehavior = normalizeCloseBehavior(s.closeBehavior);
  const soundPanelId = useId();
  const defaultToolApprovalMode = normalizeToolApprovalMode(s.defaultToolApprovalMode);
  const languagePref = normalizeLangPref(s.desktopLanguage);
  const desktopCurrency = normalizeDesktopCurrency(s.desktopCurrency);
  const desktopLayoutStyle = normalizeDesktopLayoutStyle(s.desktopLayoutStyle);
  const [genMusicPreset, setGenMusicPreset] = useState<GenerativePreset>(getGenerativePreset());
  const [soundPref, setSoundPref] = useState<SoundWavPref>(getSuccessPreference());
  const [attentionPref, setAttentionPref] = useState<SoundWavPref>(getAttentionPreference());
  const [notificationVolume, setNotificationVolume] = useState(getNotificationVolume);
  const [soundExpanded, setSoundExpanded] = useState(false);
  // tl1464：通知类型开关的本地镜像（订阅模块广播，多入口切换实时联动）。
  const [notifyPrefs, setNotifyPrefs] = useState(readNotifyDisplayPrefs);
  useEffect(() => subscribeNotifyDisplayPrefs((next) => setNotifyPrefs(next)), []);
  const statusBarStyle = normalizeStatusBarStyle(s.statusBarStyle);
  const statusBarItems = normalizeStatusBarItems(s.statusBarItems);
  const soundStatus = summarizeSoundStatus(genMusicPreset, soundPref, attentionPref, notificationVolume);
  const applyStatusBarItems = (items: StatusBarItemId[]) => {
    const contentScrollTop = document.querySelector<HTMLElement>(".settings-center__content")?.scrollTop ?? 0;
    const navScrollTop = document.querySelector<HTMLElement>(".settings-center__nav")?.scrollTop ?? 0;
    const active = document.activeElement;
    if (active instanceof HTMLElement && active.closest(".status-bar-items-editor")) active.blur();
    void apply(() => app.SetStatusBarItems(items)).finally(() => {
      window.scrollTo(0, 0);
      requestAnimationFrame(() => {
        window.scrollTo(0, 0);
        const content = document.querySelector<HTMLElement>(".settings-center__content");
        const nav = document.querySelector<HTMLElement>(".settings-center__nav");
        if (content) content.scrollTop = Math.min(contentScrollTop, Math.max(0, content.scrollHeight - content.clientHeight));
        if (nav) nav.scrollTop = navScrollTop;
      });
    });
  };
  const setLanguage = (next: LangPref) => {
    setPref(next);
    void apply(() => app.SetDesktopLanguage(next));
  };
  return (
    <>
      <SettingsSection title={t("settings.general.sectionAppearance")} description={t("settings.general.sectionAppearanceHint")}>
      <SettingsField label={t("settings.desktopLayoutStyle")} hint={t("settings.desktopLayoutStyleHint")} icon={<Monitor size={18} />}>
        <SettingsOptions layout="field" className="set-seg">
          {/* tl1450: creation retired — the picker offers the two surviving
              layouts; a legacy stored creation value reads as workbench (see
              normalizeDesktopLayoutStyle). */}
          {(["workbench", "classic"] as const).map((style) => (
            <button
              key={style}
              className={`set-seg__btn${desktopLayoutStyle === style ? " set-seg__btn--on" : ""}`}
              disabled={busy}
              onClick={() => {
                // Task 412 (evidence-first): the layout switch had NO dedicated
                // timing trace — desktop.log only carries tab-switch timing, so
                // the user's "classic→workbench takes forever" could not be
                // quantified. Three probes per switch, both directions (from/to
                // recorded): started → applied (settings write chain resolved)
                // → painted (double-rAF, UI actually re-laid-out). The data
                // decides whether an optimization task is warranted.
                const from = desktopLayoutStyle;
                const t0 = performance.now();
                reportFrontendLog("layout-switch", "layout switch started", `from=${from} to=${style}`, "info");
                void apply(() => app.SetDesktopLayoutStyle(style)).then(() => {
                  reportFrontendLog("layout-switch", "layout switch applied", `from=${from} to=${style} durationMs=${Math.round(performance.now() - t0)}`, "info");
                  requestAnimationFrame(() => requestAnimationFrame(() => {
                    reportFrontendLog("layout-switch", "layout switch painted", `from=${from} to=${style} durationMs=${Math.round(performance.now() - t0)}`, "info");
                  }));
                });
              }}
            >
              {desktopLayoutStyleLabel(style, t)}
            </button>
          ))}
        </SettingsOptions>
      </SettingsField>
      <SettingsField label={t("settings.foldExcessSessions")} hint={t("settings.foldExcessSessionsHint")} icon={<Files size={18} />}>
      	<SettingsOptions layout="field" className="set-seg">
      		<button
      			key="on"
      			className={`set-seg__btn${foldExcess ? " set-seg__btn--on" : ""}`}
      			disabled={busy}
      			onClick={() => { setFoldExcess(true); saveFoldExcessSessions(true); }}
      		>
      			{t("settings.foldExcessSessionsOn")}
      		</button>
      		<button
      			key="off"
      			className={`set-seg__btn${!foldExcess ? " set-seg__btn--on" : ""}`}
      			disabled={busy}
      			onClick={() => { setFoldExcess(false); saveFoldExcessSessions(false); }}
      		>
      			{t("settings.foldExcessSessionsOff")}
      		</button>
      	</SettingsOptions>
      </SettingsField>
      <SettingsField label={t("settings.language")} hint={t("settings.languageHint")} icon={<Languages size={18} />}>
        <SettingsOptions layout="field" className="set-seg">
          {LANGUAGE_PREFS.map((pref) => (
            <button
              key={pref || "auto"}
              className={`set-seg__btn${languagePref === pref ? " set-seg__btn--on" : ""}`}
              disabled={busy}
              onClick={() => setLanguage(pref)}
            >
              {pref === "" ? t("settings.langAuto") : pref === "zh" ? "中文" : "English"}
            </button>
          ))}
        </SettingsOptions>
      </SettingsField>
      <SettingsField label={t("settings.currency")} hint={t("settings.currencyHint")} icon={<CircleDollarSign size={18} />}>
        <SettingsOptions layout="field" className="set-seg">
          {(["", "CNY", "USD"] as DesktopCurrency[]).map((currency) => (
            <button
              key={currency || "auto"}
              className={`set-seg__btn${desktopCurrency === currency ? " set-seg__btn--on" : ""}`}
              disabled={busy || agentRunning}
              onClick={() => void apply(() => app.SetDesktopCurrency(currency))}
            >
              {currency === "" ? t("settings.currencyAuto") : currency}
            </button>
          ))}
        </SettingsOptions>
      </SettingsField>
      </SettingsSection>

      {/* tl1464：全局通知类型开关。默认全开 = 默认行为零变化；关闭只抑制对应
          类的展示，通知留档（协作中心 → 通知栏）照写；错误提示不设开关。 */}
      <SettingsSection title={t("settings.notify.section")} description={t("settings.notify.sectionHint")}>
        <SettingsField label={t("settings.notify.actionFeedback")} hint={t("settings.notify.actionFeedbackHint")} icon={<Bell size={18} />}>
          <ToggleSegment
            value={notifyPrefs.actionFeedback}
            disabled={false}
            onChange={(value) => setNotifyKindEnabled("actionFeedback" satisfies NotifyKindKey, value)}
          />
        </SettingsField>
        <SettingsField label={t("settings.notify.statusBanners")} hint={t("settings.notify.statusBannersHint")} icon={<PanelTop size={18} />}>
          <ToggleSegment
            value={notifyPrefs.statusBanners}
            disabled={false}
            onChange={(value) => setNotifyKindEnabled("statusBanners" satisfies NotifyKindKey, value)}
          />
        </SettingsField>
        <SettingsField label={t("settings.notify.diagnosticAlerts")} hint={t("settings.notify.diagnosticAlertsHint")} icon={<Activity size={18} />}>
          <ToggleSegment
            value={notifyPrefs.diagnosticAlerts}
            disabled={false}
            onChange={(value) => setNotifyKindEnabled("diagnosticAlerts" satisfies NotifyKindKey, value)}
          />
        </SettingsField>
      </SettingsSection>

      <SessionExperienceSettings snapshot={s} busy={busy} apply={apply} />

      <SettingsSection title={t("settings.general.sectionSystem")} description={t("settings.general.sectionSystemHint")}>
      <SettingsField label={t("settings.closeBehavior")} hint={<DesktopCloseBehaviorHint backgroundSelected={closeBehavior === "background"} hint={t("settings.closeBehaviorHint")} unavailableHint={t("settings.closeBehaviorUnavailable")} />} icon={<Power size={18} />}>
        <SettingsOptions layout="field" className="set-seg">
          {(["background", "quit"] as const).map((mode) => (
            <button
              key={mode}
              className={`set-seg__btn${closeBehavior === mode ? " set-seg__btn--on" : ""}`}
              disabled={busy}
              onClick={() => void apply(() => app.SetCloseBehavior(mode))}
            >
              {closeBehaviorLabel(mode, t)}
            </button>
          ))}
        </SettingsOptions>
      </SettingsField>
      <SettingsField label={t("settings.defaultToolApprovalMode")} hint={t("settings.defaultToolApprovalModeHint")} icon={<ShieldCheck size={18} />}>
        <SettingsOptions layout="field" className="set-seg">
          {TOOL_APPROVAL_MODES.map((mode) => (
            <button
              key={mode}
              className={`set-seg__btn${defaultToolApprovalMode === mode ? " set-seg__btn--on" : ""}`}
              disabled={busy}
              onClick={() => void apply(() => app.SetDefaultToolApprovalMode(mode))}
            >
              {t(`settings.defaultToolApprovalMode.${mode}`)}
            </button>
          ))}
        </SettingsOptions>
      </SettingsField>
      <SettingsField label={t("settings.sound")} hint={t("settings.soundHint")} icon={<Volume2 size={18} />} stacked>
        <div className={`settings-sound-editor${soundExpanded ? " settings-sound-editor--expanded" : ""}`}>
          <div className="settings-sound-editor__summary">
            <span className={`settings-sound-editor__status settings-sound-editor__status--${soundStatus}`}>
              {t(`settings.soundStatus.${soundStatus}`)}
            </span>
            <Tooltip label={t(soundExpanded ? "settings.soundCollapse" : "settings.soundExpand")}>
              <button
                type="button"
                className="settings-sound-editor__toggle"
                aria-expanded={soundExpanded}
                aria-controls={soundPanelId}
                aria-label={t(soundExpanded ? "settings.soundCollapse" : "settings.soundExpand")}
                onClick={() => setSoundExpanded((open) => !open)}
              >
                {soundExpanded ? <ChevronUp size={15} aria-hidden="true" /> : <ChevronDown size={15} aria-hidden="true" />}
              </button>
            </Tooltip>
          </div>
          {soundExpanded && (
            <div className="settings-sound-editor__list" id={soundPanelId}>
              <div className="settings-sound-row">
                <span className="settings-sound-row__label">{t("settings.generativeMusic")}</span>
                <GenMusicSelect
                  value={genMusicPreset}
                  onChange={(next) => {
                    setGenMusicPreset(next);
                    setGenerativePreset(next);
                    if (next === "off") {
                      generativeMusic.stop();
                    } else {
                      if (generativeMusic.isRunning) {
                        generativeMusic.setPreset(next);
                      } else if (agentRunning) {
                        generativeMusic.start(next);
                      }
                      generativeMusic.playPreview(next);
                    }
                  }}
                  onPreview={() => { if (genMusicPreset !== "off") generativeMusic.playPreview(genMusicPreset); }}
                  previewDisabled={genMusicPreset === "off"}
                />
              </div>
              <div className="settings-sound-row">
                <span className="settings-sound-row__label">{t("settings.notificationVolume")}</span>
                <NotificationVolumeSlider
                  value={notificationVolume}
                  onChange={(next) => setNotificationVolume(persistNotificationVolume(next))}
                />
              </div>
              <div className="settings-sound-row">
                <span className="settings-sound-row__label">{t("settings.notificationSoundSuccess")}</span>
                <SoundSelect
                  value={soundPref}
                  onChange={(next) => {
                    setSoundPref(next);
                    setSuccessPreference(next);
                    playSuccessChime();
                  }}
                  onPreview={playSuccessChime}
                  previewDisabled={soundPref === "off"}
                />
              </div>
              <div className="settings-sound-row">
                <span className="settings-sound-row__label">{t("settings.notificationSoundAttention")}</span>
                <SoundSelect
                  value={attentionPref}
                  onChange={(next) => {
                    setAttentionPref(next);
                    setAttentionPreference(next);
                    playAttentionChime();
                  }}
                  onPreview={playAttentionChime}
                  previewDisabled={attentionPref === "off"}
                />
              </div>
            </div>
          )}
        </div>
      </SettingsField>
      <SettingsField label={t("settings.statusBarStyle")} hint={t("settings.statusBarStyleHint")} icon={<PanelBottom size={18} />}>
        <SettingsOptions layout="field" className="set-seg">
          {(["icon", "text"] as const).map((style) => (
            <button
              key={style}
              className={`set-seg__btn${statusBarStyle === style ? " set-seg__btn--on" : ""}`}
              disabled={busy}
              onClick={() => void apply(() => app.SetStatusBarStyle(style))}
            >
              {t(`settings.statusBarStyle.${style}`)}
            </button>
          ))}
        </SettingsOptions>
      </SettingsField>
      <SettingsField label={t("settings.statusBarItems")} hint={t("settings.statusBarItemsHint")} icon={<ListChecks size={18} />} className="status-bar-items-setting" stacked>
        <StatusBarItemsEditor
          items={statusBarItems}
          busy={busy}
          onChange={applyStatusBarItems}
          itemLabel={(id) => statusBarItemLabel(id, t)}
        />
      </SettingsField>
    </SettingsSection>
    </>
  );
}

const GENRE_OPTIONS: { value: GenerativePreset; labelKey: DictKey }[] = [
  { value: "off", labelKey: "settings.generativeMusic.off" },
  { value: "ethereal", labelKey: "settings.generativeMusic.presets.ethereal" },
  { value: "classic", labelKey: "settings.generativeMusic.presets.classic" },
  { value: "digital", labelKey: "settings.generativeMusic.presets.digital" },
  { value: "retro", labelKey: "settings.generativeMusic.presets.retro" },
];

function summarizeSoundStatus(
  music: GenerativePreset,
  success: SoundWavPref,
  attention: SoundWavPref,
  notificationVolume: number,
): "allOff" | "enabled" | "custom" {
  const notificationsAudible = notificationVolume > 0;
  const enabledCount = [
    music !== "off",
    notificationsAudible && success !== "off",
    notificationsAudible && attention !== "off",
  ].filter(Boolean).length;
  if (enabledCount === 0) return "allOff";
  if (enabledCount === 1) return "enabled";
  return "custom";
}

function GenMusicSelect({
  value,
  onChange,
  onPreview,
  previewDisabled,
}: {
  value: GenerativePreset;
  onChange: (v: GenerativePreset) => void;
  onPreview: () => void;
  previewDisabled?: boolean;
}) {
  const t = useT();
  return (
    <div className="sound-select">
      <SettingsSelect value={value} onValueChange={next => onChange(next as GenerativePreset)}
        aria-label={t("settings.generativeMusic")}
        options={GENRE_OPTIONS.map(option => ({ value: option.value, label: t(option.labelKey) }))} />
      {!previewDisabled && (
        <button className="chip chip--icon" type="button" title={t("settings.generativeMusicPreview")} aria-label={t("settings.generativeMusicPreview")} onClick={onPreview}>
          <Play size={13} aria-hidden="true" />
        </button>
      )}

    </div>
  );
}

function NetworkSection({ s, busy, apply }: SectionProps) {
  const t = useT();
  const savedNetwork = normalizeNetworkView(s.network);
  const [draft, setDraft] = useState<NetworkView>(savedNetwork);
  useEffect(() => setDraft(normalizeNetworkView(s.network)), [s.network]);
  const dirty = JSON.stringify(draft) !== JSON.stringify(savedNetwork);
  const setProxy = (next: Partial<NetworkView["proxy"]>) => {
    setDraft({ ...draft, proxy: { ...draft.proxy, ...next } });
  };

  return (
    <SettingsSection
      title={t("settings.tab.network")}

    >
      <SettingsField label={t("settings.proxyMode")}>
        <SettingsOptions layout="field" className="set-seg">
          {PROXY_MODES.map((mode) => (
            <button
              key={mode}
              className={`set-seg__btn${draft.proxyMode === mode ? " set-seg__btn--on" : ""}`}
              disabled={busy}
              onClick={() => setDraft({ ...draft, proxyMode: mode })}
            >
              {proxyModeLabel(mode, t)}
            </button>
          ))}
        </SettingsOptions>
      </SettingsField>

      {draft.proxyMode === "custom" && (
        <>
          <SettingsField label={t("settings.proxyType")}>
            <SettingsOptions layout="field" className="set-seg">
              {PROXY_TYPES.map((typ) => (
                <button
                  key={typ}
                  className={`set-seg__btn${draft.proxy.type === typ ? " set-seg__btn--on" : ""}`}
                  disabled={busy}
                  onClick={() => setProxy({ type: typ })}
                >
                  {typ.toUpperCase()}
                </button>
              ))}
            </SettingsOptions>
          </SettingsField>
          <SettingsField label={t("settings.proxyServer")}>
            <div className="settings-inline-controls">
            <input
              className="mem-input set-grow"
              placeholder="127.0.0.1"
              value={draft.proxy.server}
              disabled={busy || !!draft.proxyUrl.trim()}
              onChange={(e) => setProxy({ server: e.target.value })}
            />
            <label className="set-label">{t("settings.proxyPort")}</label>
            <input
              className="mem-input set-narrow"
              placeholder="7890"
              value={draft.proxy.port ? String(draft.proxy.port) : ""}
              disabled={busy || !!draft.proxyUrl.trim()}
              inputMode="numeric"
              onChange={(e) => setProxy({ port: Number(e.target.value) || 0 })}
            />
            </div>
          </SettingsField>
          <SettingsField label={t("settings.proxyUsername")}>
            <div className="settings-inline-controls">
            <input
              className="mem-input set-grow"
              value={draft.proxy.username}
              disabled={busy || !!draft.proxyUrl.trim()}
              onChange={(e) => setProxy({ username: e.target.value })}
            />
            <label className="set-label">{t("settings.proxyPassword")}</label>
            <input
              className="mem-input set-grow"
              type="password"
              value={draft.proxy.password}
              disabled={busy || !!draft.proxyUrl.trim()}
              onChange={(e) => setProxy({ password: e.target.value })}
            />
            </div>
          </SettingsField>
          <SettingsField label={t("settings.proxyUrl")} hint={t("settings.proxyUrlHint")}>
              <input
                className="mem-input set-grow"
                placeholder="socks5://127.0.0.1:7890"
                value={draft.proxyUrl}
                disabled={busy}
                onChange={(e) => setDraft({ ...draft, proxyUrl: e.target.value })}
              />
          </SettingsField>
          <SettingsField label={t("settings.noProxy")}>
            <input
              className="mem-input set-grow"
              placeholder="localhost,127.0.0.1,.local"
              value={draft.noProxy}
              disabled={busy}
              onChange={(e) => setDraft({ ...draft, noProxy: e.target.value })}
            />
          </SettingsField>
        </>
      )}
      <div className="settings-save-bar">
        <span role="status">{t(dirty ? "settings.models.unsaved" : "settings.models.saved")}</span>
        <button className="btn btn--small" disabled={busy || !dirty} onClick={() => setDraft(savedNetwork)}>{t("common.cancel")}</button>
        <button className="btn btn--primary btn--small" disabled={busy || !dirty} onClick={() => void apply(() => app.SetNetwork(draft))}>{t("settings.saveNetwork")}</button>
      </div>
    </SettingsSection>
  );
}

const BOT_ALLOWLIST_TEXT_KEYS = [
  "qqUsers",
  "feishuUsers",
  "weixinUsers",
  "qqApprovers",
  "feishuApprovers",
  "weixinApprovers",
  "qqAdmins",
  "feishuAdmins",
  "weixinAdmins",
  "qqGroups",
  "feishuGroups",
  "weixinGroups",
  "dingtalkUsers",
  "dingtalkApprovers",
  "dingtalkAdmins",
  "dingtalkGroups",
] as const;
type BotAllowlistTextKey = typeof BOT_ALLOWLIST_TEXT_KEYS[number];
type BotSelfUserTextKey = keyof BotSettingsView["selfUserIds"];
type BotInstallState = {
  target: BotInstallTarget | "";
  result: BotInstallStartResult | null;
  status: "idle" | "starting" | "showing" | "connected" | "error";
  timeLeft: number;
  message: string;
};
const BOT_INSTALL_TARGETS: BotInstallTarget[] = ["qq", "feishu", "lark", "weixin", "dingtalk"];
const BOT_INSTALL_DEFAULT_TIMEOUT_SECONDS = 300;
const BOT_INSTALL_MIN_POLL_SECONDS = 3;
const DEFAULT_QQ_SECRET_ENV = "QQ_BOT_APP_SECRET";
const QQ_CONNECTION_ID = "__qq_bot__";
const DINGTALK_CONNECTION_ID = "__dingtalk_bot__";
const BOT_PLATFORM_KEYS = ["qq", "feishu", "weixin", "dingtalk"] as const;
type BotPlatformKey = typeof BOT_PLATFORM_KEYS[number];
const BOT_ALLOWLIST_ROLES = ["Users", "Groups", "Approvers", "Admins"] as const;
type BotAllowlistRole = typeof BOT_ALLOWLIST_ROLES[number];
type BotAccessListField = "users" | "groups" | "approvers" | "admins";

function botAllowlistKey(platform: BotPlatformKey, role: BotAllowlistRole): BotAllowlistTextKey {
  return `${platform}${role}`;
}

function botConnectionPlatform(connection: BotConnectionView): BotPlatformKey {
  if (connection.provider === "weixin") return "weixin";
  if (connection.provider === "qq") return "qq";
  if (connection.provider === "dingtalk") return "dingtalk";
  return "feishu";
}

function botPlatformLabel(platform: BotPlatformKey, t: ReturnType<typeof useT>): string {
  if (platform === "qq") return "QQ";
  if (platform === "weixin") return t("settings.botWeixin");
  if (platform === "dingtalk") return t("settings.botDingtalk");
  return t("settings.botPlatformFeishuLark");
}

type BotConnectionListItem =
  | { kind: "qq" }
  | { kind: "connection"; connection: BotConnectionView };

type BotsSectionProps = SectionProps & { initialFocus?: SettingsInitialFocus };

function BotsSection({ s, busy, apply, initialFocus }: BotsSectionProps) {
  const t = useT();
  const savedBot = normalizeBotSettings(s.bot);
  const [draft, setDraft] = useState<BotSettingsView>(savedBot);
  const [allowlistText, setAllowlistText] = useState<Record<BotAllowlistTextKey, string>>(() => botAllowlistTextValues(savedBot.allowlist));
  const [selfUserText, setSelfUserText] = useState<Record<BotSelfUserTextKey, string>>(() => botSelfUserTextValues(savedBot.selfUserIds));
  const [showAllPlatforms, setShowAllPlatforms] = useState(false);
  const [installTarget, setInstallTarget] = useState<BotInstallTarget>("qq");
  const [install, setInstall] = useState<BotInstallState>({ target: "qq", result: null, status: "idle", timeLeft: 0, message: "" });
  const [diagnostics, setDiagnostics] = useState<Record<string, BotConnectionDiagnostic | string>>({});
  const [testTargets, setTestTargets] = useState<Record<string, string>>({});
  const [connectionSecrets, setConnectionSecrets] = useState<Record<string, string>>({});
  const [accessText, setAccessText] = useState<Record<string, string>>({});
  const [qqSecretValue, setQQSecretValue] = useState("");
  const [dingtalkSecretValue, setDingtalkSecretValue] = useState("");
  const [dingtalkTesting, setDingtalkTesting] = useState(false);
  const [runtimePlatforms, setRuntimePlatforms] = useState<Record<string, string>>({});
  const [expandedConnectionId, setExpandedConnectionId] = useState("");
  const [advancedMode, setAdvancedMode] = useState(false);
  const installRef = useRef(install);
  const installPollTimerRef = useRef<number | null>(null);
  const installCountdownTimerRef = useRef<number | null>(null);
  const installRequestInFlightRef = useRef(false);
  const installAttemptRef = useRef(0);
  const stepConnectRef = useRef<HTMLElement | null>(null);
  const initialFocusHandledRef = useRef("");
  const refs = allRefs(s);

  useEffect(() => {
    const nextBot = normalizeBotSettings(s.bot);
    setDraft(nextBot);
    setAllowlistText(botAllowlistTextValues(nextBot.allowlist));
    setSelfUserText(botSelfUserTextValues(nextBot.selfUserIds));
    setConnectionSecrets({});
    setAccessText({});
    setQQSecretValue("");
    setTestTargets({});
  }, [s.bot]);
  // 轮询 bot runtime 的真实平台连接状态，用于 channel 在线徽章（如钉钉黄/绿点）。
  // tl1496b（provider-poll 同类面 扩展，用户 2026-11-08 两裁定）：
  //   无活跃不查——面板未开本组件不挂载（挂载即门）；无任何 bot 渠道面
  //   （QQ 未启用、钉钉未启用、无自定义连接）时零调用；渠道面出现/消失
  //   （增删连接、启用开关）作为新查询上下文单发重查。
  //   失败有界——连续失败达 BOT_RUNTIME_FAILURE_LIMIT 即暂停 5s 节拍
  //   （tick 零调用），徽章冻结在最后一次快照并以暂停行标注；渠道面变化
  //   或任一次成功读数恢复节拍。
  const hasBotRuntimeSurface = Boolean(draft.qq.enabled || draft.dingtalk.enabled || draft.connections.length > 0);
  const [botRuntimePaused, setBotRuntimePaused] = useState(false);
  const botRuntimeFailStreak = useRef(0);
  useEffect(() => {
    if (!hasBotRuntimeSurface) {
      botRuntimeFailStreak.current = 0;
      setBotRuntimePaused(false);
      return undefined;
    }
    let cancelled = false;
    const refresh = () => {
      if (typeof app.BotRuntimeStatus !== "function") return;
      void app.BotRuntimeStatus()
        .then((status) => {
          if (cancelled) return;
          setRuntimePlatforms(status.platforms ?? {});
          // tl1496b: a landed read clears the bounded-retry gates; the effect
          // re-runs on the paused flip and resumes the cadence.
          botRuntimeFailStreak.current = 0;
          setBotRuntimePaused(false);
        })
        .catch(() => {
          if (cancelled) return;
          const streak = botRuntimeFailStreak.current + 1;
          botRuntimeFailStreak.current = streak;
          if (streak >= BOT_RUNTIME_FAILURE_LIMIT) setBotRuntimePaused(true);
        });
    };
    refresh(); // 单发重查：新查询上下文（挂载/渠道面变化）不受 paused 拦截
    if (botRuntimePaused) return () => { cancelled = true; };
    const id = window.setInterval(refresh, 5000);
    return () => {
      cancelled = true;
      window.clearInterval(id);
    };
  }, [hasBotRuntimeSurface, botRuntimePaused]);
  const focusAccessStep = () => {
    if (!expandedConnectionId && connectionItems.length > 0) {
      const first = connectionItems[0];
      if (first.kind === "qq") {
        setInstallTarget("qq");
        setExpandedConnectionId(QQ_CONNECTION_ID);
      } else {
        const nextTarget = botInstallTargetForConnection(first.connection);
        setInstallTarget(nextTarget);
        setExpandedConnectionId(first.connection.id);
      }
    }
    // tl2442: 定位档统一消费减动判断（展开动画仍在，仅滚动不再强制平滑）。
    window.setTimeout(() => stepConnectRef.current?.scrollIntoView({ block: "start", behavior: scrollBehavior() }), 60);
  };
  useEffect(() => {
    if (initialFocus?.target !== "bot-allowlist") return;
    const focusKey = `${initialFocus.target}:${initialFocus.connectionId ?? ""}`;
    if (initialFocusHandledRef.current === focusKey) return;
    initialFocusHandledRef.current = focusKey;
    focusAccessStep();
  }, [initialFocus]);
  useEffect(() => {
    installRef.current = install;
  }, [install]);
  useEffect(() => {
    installAttemptRef.current += 1;
    installRequestInFlightRef.current = false;
    clearInstallTimers();
    setInstall({ target: installTarget, result: null, status: "idle", timeLeft: 0, message: "" });
  }, [installTarget]);
  useEffect(() => () => {
    installAttemptRef.current += 1;
    clearInstallTimers();
  }, []);

  const setConnections = (mapper: (connections: BotConnectionView[]) => BotConnectionView[]) =>
    setDraft((prev) => ({ ...prev, connections: mapper(prev.connections) }));
  const persistBotDraft = async (nextDraft: BotSettingsView) => {
    const nextBot = botDraftWithDerivedGatewayState(nextDraft);
    setDraft(nextBot);
    await apply(async () => {
      await app.SetBotSettings(nextBot);
    });
  };
  const persistConnections = (mapper: (connections: BotConnectionView[]) => BotConnectionView[]) =>
    persistBotDraft({ ...draft, connections: mapper(draft.connections) });
  const updateConnection = (id: string, patch: Partial<BotConnectionView>) =>
    setConnections((items) => items.map((item) => item.id === id ? { ...item, ...patch } : item));
  const persistConnection = (id: string, patch: Partial<BotConnectionView>) =>
    persistConnections((items) => items.map((item) => item.id === id ? { ...item, ...patch } : item));
  const persistConnectionToolApprovalMode = (id: string, mode: string) => {
    const normalizedMode = normalizeBotToolApprovalMode(mode, true);
    setConnections((items) => items.map((item) => item.id === id ? { ...item, toolApprovalMode: normalizedMode } : item));
    void apply(() => app.SetBotConnectionToolApprovalMode(id, normalizedMode));
  };
  const updateConnectionCredential = (id: string, patch: Partial<BotConnectionView["credential"]>) =>
    setConnections((items) => items.map((item) => item.id === id ? { ...item, credential: { ...item.credential, ...patch } } : item));
  const persistConnectionCredential = (id: string, patch: Partial<BotConnectionView["credential"]>) =>
    persistConnections((items) => items.map((item) => item.id === id ? { ...item, credential: { ...item.credential, ...patch } } : item));
  const updateAllowlist = (patch: Partial<BotAllowlistView>) =>
    setDraft((prev) => ({ ...prev, allowlist: { ...prev.allowlist, ...patch } }));
  const persistAllowlist = (patch: Partial<BotAllowlistView>) =>
    persistBotDraft({ ...draft, allowlist: { ...draft.allowlist, ...patch } });
  const persistAllowlistText = (key: BotAllowlistTextKey, value: string) => {
    const entries = parseBotListInput(value);
    setAllowlistText((prev) => ({ ...prev, [key]: entries.join("\n") }));
    void persistAllowlist({ [key]: entries } as Partial<BotAllowlistView>);
  };
  const updateBotSettings = (patch: Partial<BotSettingsView>) =>
    setDraft((prev) => ({ ...prev, ...patch }));
  const persistBotSettings = (patch: Partial<BotSettingsView>) =>
    persistBotDraft({ ...draft, ...patch });
  const updateSelfUserText = (key: BotSelfUserTextKey, value: string) =>
    setSelfUserText((prev) => ({ ...prev, [key]: value }));
  const persistSelfUserText = (key: BotSelfUserTextKey, value: string) => {
    const entries = parseBotListInput(value);
    const nextSelfUserIds = { ...draft.selfUserIds, [key]: entries };
    setSelfUserText((prev) => ({ ...prev, [key]: entries.join("\n") }));
    void persistBotSettings({ selfUserIds: nextSelfUserIds });
  };
  const updateRoute = (index: number, patch: Partial<BotRouteView>) =>
    setDraft((prev) => ({
      ...prev,
      routes: prev.routes.map((route, routeIndex) => routeIndex === index ? normalizeBotRoute({ ...route, ...patch }) : route),
    }));
  const persistRoute = (index: number, patch: Partial<BotRouteView>) =>
    persistBotDraft({
      ...draft,
      routes: draft.routes.map((route, routeIndex) => routeIndex === index ? normalizeBotRoute({ ...route, ...patch }) : route),
    });
  const addRoute = () =>
    setDraft((prev) => ({ ...prev, routes: [...prev.routes, emptyBotRoute()] }));
  const removeRoute = (index: number) =>
    void persistBotDraft({ ...draft, routes: draft.routes.filter((_, routeIndex) => routeIndex !== index) });
  const updateQQ = (patch: Partial<BotSettingsView["qq"]>) =>
    setDraft((prev) => ({ ...prev, qq: { ...prev.qq, ...patch } }));
  const persistQQ = (patch: Partial<BotSettingsView["qq"]>) =>
    persistBotDraft({ ...draft, qq: { ...draft.qq, ...patch } });
  const updateQQAccess = (patch: Partial<BotAccessView>) =>
    updateQQ({ access: normalizeBotAccess({ ...draft.qq.access, ...patch }) });
  const persistQQAccess = (patch: Partial<BotAccessView>) =>
    persistQQ({ access: normalizeBotAccess({ ...draft.qq.access, ...patch }) });
  const updateDingtalk = (patch: Partial<BotSettingsView["dingtalk"]>) =>
    setDraft((prev) => ({ ...prev, dingtalk: { ...prev.dingtalk, ...patch } }));
  const persistDingtalk = (patch: Partial<BotSettingsView["dingtalk"]>) =>
    persistBotDraft({ ...draft, dingtalk: { ...draft.dingtalk, ...patch } });
  const updateDingtalkAccess = (patch: Partial<BotAccessView>) =>
    updateDingtalk({ access: normalizeBotAccess({ ...draft.dingtalk.access, ...patch }) });
  const persistDingtalkAccess = (patch: Partial<BotAccessView>) =>
    persistDingtalk({ access: normalizeBotAccess({ ...draft.dingtalk.access, ...patch }) });
  const updateConnectionAccess = (id: string, patch: Partial<BotAccessView>) =>
    setConnections((items) => items.map((item) => item.id === id ? { ...item, access: normalizeBotAccess({ ...item.access, ...patch }) } : item));
  const persistConnectionAccess = (connection: BotConnectionView, patch: Partial<BotAccessView>) =>
    persistConnection(connection.id, { access: normalizeBotAccess({ ...connection.access, ...patch }) });
  const accessTextKey = (id: string, field: BotAccessListField) => `${id}:${field}`;
  const accessListText = (id: string, access: BotAccessView, field: BotAccessListField) =>
    accessText[accessTextKey(id, field)] ?? access[field].join("\n");
  const setAccessListText = (id: string, field: BotAccessListField, value: string) =>
    setAccessText((prev) => ({ ...prev, [accessTextKey(id, field)]: value }));
  const persistAccessListText = (
    id: string,
    access: BotAccessView,
    field: BotAccessListField,
    value: string,
    persistAccess: (patch: Partial<BotAccessView>) => void,
  ) => {
    const entries = parseBotListInput(value);
    setAccessText((prev) => ({ ...prev, [accessTextKey(id, field)]: entries.join("\n") }));
    persistAccess({ ...access, [field]: entries } as Partial<BotAccessView>);
  };
  const removeConnection = async (connection: BotConnectionView) => {
    const nextDraft = botDraftWithDerivedGatewayState({
      ...draft,
      connections: draft.connections.filter((item) => item.id !== connection.id),
    });
    await apply(async () => {
      await app.SetBotSettings(nextDraft);
    });
  };
  const installQrURL = install.result?.url ?? "";
  const installQrIsImage = installQrURL.startsWith("data:image/");
  const isQQInstallTarget = installTarget === "qq";
  const isDingtalkInstallTarget = installTarget === "dingtalk";
  const selectedInstallLabel = botTargetLabel(installTarget, t);
  const installUserCode = install.result?.userCode && installTarget !== "weixin" ? formatInstallUserCode(install.result.userCode) : "";
  const qqSecretEnv = draft.qq.appSecretEnv.trim() || DEFAULT_QQ_SECRET_ENV;
  const qqConfigured = draft.qq.enabled && draft.qq.appId.trim() && qqSecretEnv && draft.qq.secretSet;
  const qqCanEnableAccess = botAccessReady(draft.qq.access);
  const qqCanSaveAndEnable = Boolean(draft.qq.appId.trim() && qqSecretEnv && (draft.qq.secretSet || qqSecretValue.trim()) && qqCanEnableAccess);
  const qqAdded = qqBotAdded(draft.qq);
  const nativeRuntimeAvailable = typeof window !== "undefined" && Boolean(window.runtime);
  const browserPreviewBotConfigured = !nativeRuntimeAvailable && (qqAdded || draft.connections.length > 0);
  const qqOnline = qqConfigured && nativeRuntimeAvailable;
  const dingtalkSecretEnv = draft.dingtalk.clientSecretEnv.trim() || "DINGTALK_CLIENT_SECRET";
  const dingtalkConfigured = Boolean(draft.dingtalk.enabled && draft.dingtalk.clientId.trim() && dingtalkSecretEnv && draft.dingtalk.secretSet);
  // 保存按钮仅在用户输入了新的密钥后才可点；已保存过密钥但没有新输入时置灰。
  const dingtalkCanSaveAndEnable = Boolean(draft.dingtalk.clientId.trim() && dingtalkSecretEnv && dingtalkSecretValue.trim());
  const dingtalkOnline = runtimePlatforms["dingtalk"] === "running" || runtimePlatforms["dingtalk"] === "degraded";
  const connectionItems: BotConnectionListItem[] = [
    ...(qqAdded ? [{ kind: "qq" as const }] : []),
    ...draft.connections.map((connection) => ({ kind: "connection" as const, connection })),
  ];
  const selectedInstallConnection = isQQInstallTarget || isDingtalkInstallTarget ? undefined : draft.connections.find((connection) => botInstallTargetMatchesConnection(installTarget, connection));
  const selectedChannelConfigured = isQQInstallTarget ? qqAdded : isDingtalkInstallTarget ? dingtalkConfigured : Boolean(selectedInstallConnection);
  const routeConnectionOptions = [
    ...(qqAdded ? [{ id: "qq", label: "QQ" }] : []),
    ...draft.connections.map((connection) => ({
      id: connection.id || [connection.provider, connection.domain].filter(Boolean).join("-"),
      label: connection.label || botConnectionLabel(connection, t),
    })).filter((item) => item.id),
  ];

  const saveBot = () => app.SetBotSettings(botDraftWithDerivedGatewayState(draft));
  function clearInstallTimers() {
    if (installPollTimerRef.current !== null) {
      window.clearTimeout(installPollTimerRef.current);
      installPollTimerRef.current = null;
    }
    if (installCountdownTimerRef.current !== null) {
      window.clearInterval(installCountdownTimerRef.current);
      installCountdownTimerRef.current = null;
    }
  }
  function beginInstallCountdown(attempt: number) {
    if (installCountdownTimerRef.current !== null) {
      window.clearInterval(installCountdownTimerRef.current);
    }
    installCountdownTimerRef.current = window.setInterval(() => {
      setInstall((prev) => {
        if (installAttemptRef.current !== attempt || prev.status !== "showing") return prev;
        return { ...prev, timeLeft: Math.max(0, prev.timeLeft - 1) };
      });
    }, 1000);
  }
  function scheduleInstallPoll(attempt: number, interval: number) {
    if (installPollTimerRef.current !== null) {
      window.clearTimeout(installPollTimerRef.current);
    }
    installPollTimerRef.current = window.setTimeout(() => void pollInstall(attempt), Math.max(interval || BOT_INSTALL_MIN_POLL_SECONDS, BOT_INSTALL_MIN_POLL_SECONDS) * 1000);
  }
  const startInstall = async (target: BotOfficialInstallTarget) => {
    if (installRequestInFlightRef.current) return;
    const existing = draft.connections.find((connection) => botInstallTargetMatchesConnection(target, connection));
    if (existing) {
      installAttemptRef.current += 1;
      clearInstallTimers();
      setInstall({ target, result: null, status: "connected", timeLeft: 0, message: t("settings.botInstallAlreadyConnected", { provider: botTargetLabel(target, t) }) });
      return;
    }
    clearInstallTimers();
    const attempt = installAttemptRef.current + 1;
    installAttemptRef.current = attempt;
    installRequestInFlightRef.current = true;
    setInstall({ target, result: null, status: "starting", timeLeft: 0, message: t("settings.botInstallStarting") });
    const provider = target === "weixin" ? "weixin" : "feishu";
    const domain = target === "lark" ? "lark" : target === "weixin" ? "weixin" : "feishu";
    try {
      const result = await app.StartBotConnectionInstall(provider, domain);
      if (installAttemptRef.current !== attempt) return;
      if (!result.ok) {
        setInstall({ target, result, status: "error", timeLeft: 0, message: result.message || t("settings.botInstallFailed") });
        return;
      }
      const timeLeft = result.expireIn > 0 ? result.expireIn : BOT_INSTALL_DEFAULT_TIMEOUT_SECONDS;
      setInstall({ target, result, status: "showing", timeLeft, message: result.message || t("settings.botInstallScanHint") });
      beginInstallCountdown(attempt);
      scheduleInstallPoll(attempt, result.interval);
    } catch (err) {
      if (installAttemptRef.current === attempt) {
        setInstall({ target, result: null, status: "error", timeLeft: 0, message: err instanceof Error ? err.message : t("settings.botInstallFailed") });
      }
    } finally {
      if (installAttemptRef.current === attempt) {
        installRequestInFlightRef.current = false;
      }
    }
  };
  const pollInstall = async (attempt = installAttemptRef.current) => {
    const current = installRef.current;
    if (installAttemptRef.current !== attempt || current.status !== "showing" || !current.result?.installId || !current.target) return;
    const poll = await app.PollBotConnectionInstall(current.result.installId);
    if (installAttemptRef.current !== attempt) return;
    if (poll.done) {
      clearInstallTimers();
      setDraft((prev) => ({
        ...prev,
        enabled: true,
        connections: [...prev.connections.filter((c) => c.id !== poll.connection.id), poll.connection],
      }));
      setInstall((prev) => ({ ...prev, status: "connected", timeLeft: 0, message: poll.message || t("settings.botInstallConnected") }));
      return;
    }
    if (poll.error) {
      clearInstallTimers();
      setInstall((prev) => ({ ...prev, status: "error", timeLeft: 0, message: poll.error }));
      return;
    }
    setInstall((prev) => ({ ...prev, message: poll.message || t("settings.botInstallWaiting") }));
    scheduleInstallPoll(attempt, current.result.interval);
  };
  useEffect(() => {
    if (install.status !== "showing" || install.timeLeft > 0) return;
    installAttemptRef.current += 1;
    clearInstallTimers();
    setInstall((prev) => prev.status === "showing" ? { ...prev, status: "error", message: t("settings.botInstallExpired") } : prev);
  }, [install.status, install.timeLeft]);
  const diagnoseConnection = async (id: string) => {
    const diag = await app.DiagnoseBotConnection(id);
    setDiagnostics((prev) => ({ ...prev, [id]: diag }));
    return diag;
  };
  const testConnection = async (connection: BotConnectionView) => {
    const target = (testTargets[connection.id] ?? firstConnectionRemote(connection)).trim();
    const diag = await app.TestBotConnection(connection.id, target);
    setDiagnostics((prev) => ({ ...prev, [connection.id]: diag }));
    if (diag.messageId && target) {
      const updatedAt = new Date().toISOString();
      await persistConnections((items) => items.map((item) => {
        if (item.id !== connection.id) return item;
        const scope = connection.workspaceRoot ? "project" : "global";
        const matchesTestMapping = (mapping: BotConnectionView["sessionMappings"][number]) =>
          mapping.remoteId === target &&
          !mapping.chatType.trim() &&
          !mapping.userId.trim() &&
          !mapping.threadId.trim();
        const sessionMappings = [
          ...item.sessionMappings.filter((mapping) => !matchesTestMapping(mapping)),
          { remoteId: target, sessionId: "", sessionSource: "", chatType: "", userId: "", threadId: "", scope, workspaceRoot: scope === "project" ? connection.workspaceRoot : "", updatedAt },
        ];
        return { ...item, sessionMappings, updatedAt };
      }));
    }
  };
  const testDingtalkBot = async () => {
    setDingtalkTesting(true);
    try {
      const diag = await app.TestDingtalkBot();
      setDiagnostics((prev) => ({ ...prev, dingtalk: diag }));
    } finally {
      setDingtalkTesting(false);
    }
  };
  const ensureReportableDiagnostic = async (connection: BotConnectionView) => {
    return diagnoseConnection(connection.id);
  };
  const copyConnectionDiagnostic = async (connection: BotConnectionView) => {
    const diag = await ensureReportableDiagnostic(connection);
    if (!diag.reportDetail) return;
    try {
      await navigator.clipboard.writeText(diag.reportDetail);
      setDiagnostics((prev) => ({ ...prev, [connection.id]: { ...diag, message: t("settings.botDiagnosticCopied") } }));
    } catch (err) {
      setDiagnostics((prev) => ({
        ...prev,
        [connection.id]: { ...diag, status: "error", message: err instanceof Error ? err.message : t("settings.botDiagnosticCopyFailed") },
      }));
    }
  };
  const reportConnectionDiagnostic = async (connection: BotConnectionView) => {
    const diag = await ensureReportableDiagnostic(connection);
    if (!diag.reportDetail) return;
    try {
      await app.ReportCrash(diag.reportKind || "bot", diag.reportDetail);
      setDiagnostics((prev) => ({ ...prev, [connection.id]: { ...diag, status: "ok", message: t("settings.botDiagnosticReportSent") } }));
    } catch (err) {
      setDiagnostics((prev) => ({
        ...prev,
        [connection.id]: { ...diag, status: "error", message: err instanceof Error ? err.message : t("settings.botDiagnosticReportFailed") },
      }));
    }
  };
  const saveConnectionSecret = async (connection: BotConnectionView) => {
    const env = botConnectionSecretEnv(connection).trim();
    const value = (connectionSecrets[connection.id] ?? "").trim();
    if (!env || !value) return;
    await apply(async () => {
      await saveBot();
      await app.SetBotSecret(env, value);
    });
    setConnectionSecrets((prev) => ({ ...prev, [connection.id]: "" }));
  };
  const clearConnectionSecret = async (connection: BotConnectionView) => {
    const env = botConnectionSecretEnv(connection).trim();
    if (!env) return;
    await apply(async () => {
      await saveBot();
      await app.ClearBotSecret(env);
    });
  };
  const clearQQSecret = async () => {
    const env = draft.qq.appSecretEnv.trim() || DEFAULT_QQ_SECRET_ENV;
    if (!env) return;
    await apply(async () => {
      await saveBot();
      await app.ClearBotSecret(env);
    });
    setQQSecretValue("");
  };
  const clearDingtalkSecret = async () => {
    const env = draft.dingtalk.clientSecretEnv.trim() || "DINGTALK_CLIENT_SECRET";
    if (!env) return;
    await apply(async () => {
      await saveBot();
      await app.ClearBotSecret(env);
    });
    setDingtalkSecretValue("");
  };
  const focusQQAccessSettings = () => {
    setDiagnostics((prev) => ({ ...prev, [QQ_CONNECTION_ID]: t("settings.botQQAccessRequired") }));
    setExpandedConnectionId(QQ_CONNECTION_ID);
    // tl2442: 定位档统一消费减动判断（展开动画仍在，仅滚动不再强制平滑）。
    window.setTimeout(() => stepConnectRef.current?.scrollIntoView({ block: "start", behavior: scrollBehavior() }), 60);
  };
  const saveQQAndEnable = async () => {
    if (!qqCanEnableAccess) {
      focusQQAccessSettings();
      return;
    }
    const env = draft.qq.appSecretEnv.trim() || DEFAULT_QQ_SECRET_ENV;
    const secret = qqSecretValue.trim();
    const nextDraft = botDraftWithDerivedGatewayState({
      ...draft,
      qq: {
        ...draft.qq,
        enabled: true,
        appId: draft.qq.appId.trim(),
        appSecretEnv: env,
        secretSet: draft.qq.secretSet || Boolean(secret),
      },
    });
    await apply(async () => {
      await app.SetBotSettings(nextDraft);
      if (secret) await app.SetBotSecret(env, secret);
    });
    setDraft(nextDraft);
    setQQSecretValue("");
  };
  const saveDingtalkAndEnable = async () => {
    const env = draft.dingtalk.clientSecretEnv.trim() || "DINGTALK_CLIENT_SECRET";
    const secret = dingtalkSecretValue.trim();
    const nextDraft = botDraftWithDerivedGatewayState({
      ...draft,
      dingtalk: {
        ...draft.dingtalk,
        enabled: true,
        clientId: draft.dingtalk.clientId.trim(),
        clientSecretEnv: env,
        secretSet: draft.dingtalk.secretSet || Boolean(secret),
      },
    });
    await apply(async () => {
      await app.SetBotSettings(nextDraft);
      if (secret) await app.SetBotSecret(env, secret);
    });
    setDraft(nextDraft);
    setDingtalkSecretValue("");
  };
  const removeDingtalkBot = async () => {
    const env = draft.dingtalk.clientSecretEnv.trim() || "DINGTALK_CLIENT_SECRET";
    const nextDraft = botDraftWithDerivedGatewayState({
      ...draft,
      dingtalk: { enabled: false, clientId: "", clientSecretEnv: "DINGTALK_CLIENT_SECRET", secretSet: false, botName: "", requireMention: true, model: "", toolApprovalMode: "", workspaceRoot: "", access: defaultBotAccess() },
    });
    await apply(async () => {
      await app.SetBotSettings(nextDraft);
      if (draft.dingtalk.secretSet) await app.ClearBotSecret(env);
    });
    setDraft(nextDraft);
  };
  const removeQQBot = async () => {
    const env = draft.qq.appSecretEnv.trim() || DEFAULT_QQ_SECRET_ENV;
    const nextDraft = botDraftWithDerivedGatewayState({
      ...draft,
      qq: { enabled: false, appId: "", appSecretEnv: DEFAULT_QQ_SECRET_ENV, secretSet: false, sandbox: false, model: "", toolApprovalMode: "ask", workspaceRoot: "", access: defaultBotAccess() },
    });
    await apply(async () => {
      await app.SetBotSettings(nextDraft);
      if (draft.qq.secretSet) await app.ClearBotSecret(env);
    });
    setDraft(nextDraft);
    setQQSecretValue("");
    setExpandedConnectionId("");
  };
  const selectedQQ = isQQInstallTarget && qqAdded;
  const selectedConnection = isQQInstallTarget || isDingtalkInstallTarget ? null : selectedInstallConnection ?? null;
  const selectedDingtalk = isDingtalkInstallTarget && dingtalkConfigured;
  const selectedDiagnostic = selectedConnection ? diagnostics[selectedConnection.id] : undefined;
  const selectedDiagnosticDetail = diagnosticReportDetail(selectedDiagnostic);
  const selectedConnectionRemote = selectedConnection ? firstConnectionRemote(selectedConnection) : "";
  const selectedConnectionToolApprovalMode = selectedConnection ? normalizeBotToolApprovalMode(selectedConnection.toolApprovalMode) : "ask";
  const simpleAccessMode = draft.allowlist.allowAll ? "everyone" : "trusted";
  const connectedPlatforms = new Set<BotPlatformKey>();
  if (qqAdded) connectedPlatforms.add("qq");
  for (const connection of draft.connections) connectedPlatforms.add(botConnectionPlatform(connection));
  const platformHasAllowlistText = (platform: BotPlatformKey) =>
    BOT_ALLOWLIST_ROLES.some((role) => allowlistText[botAllowlistKey(platform, role)].trim());
  const visibleAccessPlatforms = BOT_PLATFORM_KEYS.filter((platform) =>
    showAllPlatforms || connectedPlatforms.size === 0 || connectedPlatforms.has(platform) || platformHasAllowlistText(platform));
  const platformFilterAvailable = connectedPlatforms.size > 0 &&
    BOT_PLATFORM_KEYS.some((platform) => !connectedPlatforms.has(platform) && !platformHasAllowlistText(platform));
  const botChannelConnectionForTarget = (target: BotInstallTarget) =>
    target === "qq" || target === "dingtalk" ? null : draft.connections.find((connection) => botInstallTargetMatchesConnection(target, connection));
  const botChannelIsConfigured = (target: BotInstallTarget) =>
    target === "qq" ? qqAdded : target === "dingtalk" ? dingtalkConfigured : Boolean(botChannelConnectionForTarget(target));
  const openBotChannel = (target: BotInstallTarget) => {
    setInstallTarget(target);
    const connection = botChannelConnectionForTarget(target);
    setExpandedConnectionId(target === "qq" && qqAdded ? QQ_CONNECTION_ID : connection?.id || "");
  };
  const setSimpleAccessMode = (mode: "trusted" | "everyone") => {
    const patch = mode === "everyone"
      ? { enabled: false, allowAll: true }
      : { enabled: true, allowAll: false };
    updateAllowlist(patch);
    void persistAllowlist(patch);
  };
  const renderBotAccessSection = (
    id: string,
    access: BotAccessView,
    updateAccess: (patch: Partial<BotAccessView>) => void,
    persistAccess: (patch: Partial<BotAccessView>) => void,
  ) => {
    const mode = access.allowAll ? "everyone" : "trusted";
    const setMode = (nextMode: "trusted" | "everyone") => {
      const patch = nextMode === "everyone"
        ? { enabled: false, allowAll: true }
        : { enabled: true, allowAll: false };
      updateAccess(patch);
      persistAccess(patch);
    };
    return (
      <section className="bot-detail-section bot-detail-section--access">
        <div>
          <div className="bot-detail-section__head">{t("settings.botAccessControl")}</div>
          <p>{access.allowAll ? t("settings.botSimpleAccessEveryoneSummary") : t("settings.botSimpleAccessTrustedSummary", { count: botAccessEntryCount(access) })}</p>
        </div>
        <div className="bot-choice-grid bot-choice-grid--access">
          <button
            type="button"
            className={`bot-choice-card${mode === "trusted" ? " bot-choice-card--active" : ""}`}
            disabled={busy}
            onClick={() => setMode("trusted")}
          >
            <strong>{t("settings.botAccessTrusted")}</strong>
            <span>{t("settings.botAccessTrustedHint")}</span>
          </button>
          <button
            type="button"
            className={`bot-choice-card${mode === "everyone" ? " bot-choice-card--active" : ""}`}
            disabled={busy}
            onClick={() => setMode("everyone")}
          >
            <strong>{t("settings.botAccessEveryone")}</strong>
            <span>{t("settings.botAccessEveryoneHint")}</span>
          </button>
        </div>
        <div className="bot-pairing-row">
          <div>
            <strong>{t("settings.botAccessPairing")}</strong>
            <span>{t("settings.botAccessPairingHint")}</span>
          </div>
          <ToggleSegment
            value={access.pairingEnabled}
            disabled={busy}
            onChange={(pairingEnabled) => {
              updateAccess({ pairingEnabled });
              persistAccess({ pairingEnabled });
            }}
          />
        </div>
        {access.allowAll ? (
          <div className="bot-access-panel__warning">{t("settings.botAllowAllWarn")}</div>
        ) : (
          <div className="bot-access-platforms bot-access-platforms--single">
            <div className="bot-access-platform">
              <BotListInput
                label={t("settings.botListUsers")}
                value={accessListText(id, access, "users")}
                disabled={busy}
                placeholder={t("settings.botListPlaceholder")}
                onChange={(value) => setAccessListText(id, "users", value)}
                onBlur={(value) => persistAccessListText(id, access, "users", value, persistAccess)}
              />
              <BotListInput
                label={t("settings.botListGroups")}
                value={accessListText(id, access, "groups")}
                disabled={busy}
                placeholder={t("settings.botListPlaceholder")}
                onChange={(value) => setAccessListText(id, "groups", value)}
                onBlur={(value) => persistAccessListText(id, access, "groups", value, persistAccess)}
              />
            </div>
          </div>
        )}
        <details className="bot-access-panel bot-simple-roles">
          <summary className="bot-access-panel__summary">
            <span>
              <strong>{t("settings.botRoleAccess")}</strong>
              <small>{t("settings.botRoleAccessHint")}</small>
            </span>
            <ChevronDown className="bot-access-panel__chevron" size={16} aria-hidden="true" />
          </summary>
          <div className="bot-access-panel__body">
            <div className="bot-access-platforms bot-access-platforms--single">
              <div className="bot-access-platform">
                <BotListInput
                  label={t("settings.botListApprovers")}
                  value={accessListText(id, access, "approvers")}
                  disabled={busy || access.allowAll}
                  placeholder={t("settings.botListPlaceholder")}
                  onChange={(value) => setAccessListText(id, "approvers", value)}
                  onBlur={(value) => persistAccessListText(id, access, "approvers", value, persistAccess)}
                />
                <BotListInput
                  label={t("settings.botListAdmins")}
                  value={accessListText(id, access, "admins")}
                  disabled={busy || access.allowAll}
                  placeholder={t("settings.botListPlaceholder")}
                  onChange={(value) => setAccessListText(id, "admins", value)}
                  onBlur={(value) => persistAccessListText(id, access, "admins", value, persistAccess)}
                />
              </div>
            </div>
          </div>
        </details>
      </section>
    );
  };
  const qqDetailCard = (
    <article className="bot-detail-card" aria-labelledby="bot-detail-title">
      <div className="bot-detail-card__head">
        <div className="bot-detail-card__identity">
          <div className="bot-detail-card__title" id="bot-detail-title">
            QQ Bot
            <span className="badge badge--neutral">QQ</span>
            <span className={`badge ${qqOnline ? "badge--project" : qqConfigured ? "badge--feedback" : "badge--feedback"}`}>
              {qqOnline ? t("settings.botConnectionConnected") : qqConfigured ? t("settings.botConnectionConfigured") : t("settings.botConnectionDisconnected")}
            </span>
          </div>
          <div className="bot-detail-card__desc">{t("settings.botAutoSaveHint")}</div>
        </div>
      </div>

      <section className="bot-detail-section">
        <div className="bot-detail-section__head">{t("settings.botConnectionSummary")}</div>
        <div className="bot-detail-summary">
          <div>
            <span>{t("settings.botConnectionColumnChannel")}</span>
            <strong>QQ</strong>
          </div>
          <div>
            <span>{t("settings.botConnectionColumnRemote")}</span>
            <code title={draft.qq.appId.trim() || undefined}>{draft.qq.appId.trim() || "—"}</code>
          </div>
          <div>
            <span>{t("settings.botConnectionColumnScope")}</span>
            <strong>{t("settings.botScopeGlobal")}</strong>
          </div>
          <div>
            <span>{t("settings.botConnectionColumnStatus")}</span>
            <strong>{qqOnline ? t("settings.botConnectionConnected") : qqConfigured ? t("settings.botConnectionConfigured") : t("settings.botConnectionDisconnected")}{botRuntimePaused ? ` · ${t("settings.botRuntimePaused")}` : ""}</strong>
          </div>
        </div>
      </section>

      <section className="bot-detail-section">
        <SettingsField label={t("settings.botEnableBot")} hint={t("settings.botGatewayEnabled")}>
          <ToggleSegment
            value={draft.qq.enabled}
            disabled={busy}
            onChange={(enabled) => {
              if (enabled && !qqCanEnableAccess) {
                focusQQAccessSettings();
                return;
              }
              updateQQ({ enabled });
              void persistQQ({ enabled });
            }}
          />
        </SettingsField>
        <SettingsField label={t("settings.botToolApprovalMode")} hint={t("settings.botToolApprovalModeHint")}>
          <SettingsOptions className="provider-add-segmented" role="group" aria-label={t("settings.botToolApprovalMode")}>
            {TOOL_APPROVAL_MODES.map((mode) => (
              <button
                key={mode}
                type="button"
                className={normalizeBotToolApprovalMode(draft.qq.toolApprovalMode) === mode ? "provider-add-segmented__item provider-add-segmented__item--active" : "provider-add-segmented__item"}
                disabled={busy}
                onClick={() => void persistQQ({ toolApprovalMode: mode })}
              >
                {t(`settings.botToolApprovalMode.${mode}` as DictKey)}
              </button>
            ))}
          </SettingsOptions>
        </SettingsField>
        <SettingsField label={t("settings.botChannelModel")} hint={t("settings.botChannelModelHint")}>
          <ModelPicker
            s={s}
            refs={refs}
            value={toRef(draft.qq.model, s)}
            disabled={busy}
            emptyOptionLabel={t("settings.botChannelModelAuto")}
            emptyOptionHint={settingsModelMeta(s, t)}
            onPick={(model) => void persistQQ({ model })}
          />
        </SettingsField>
      </section>

      {renderBotAccessSection(QQ_CONNECTION_ID, draft.qq.access, updateQQAccess, (patch) => void persistQQAccess(patch))}

      <section className="bot-detail-section">
        <div className="bot-detail-section__head">{t("settings.botRuntimeSettings")}</div>
        <SettingsField label={t("settings.botSandbox")} hint={t("settings.botInstallQQHint")}>
          <ToggleSegment
            value={draft.qq.sandbox}
            disabled={busy}
            onLabel={t("settings.toggleOn")}
            offLabel={t("settings.toggleOff")}
            onChange={(sandbox) => {
              updateQQ({ sandbox });
              void persistQQ({ sandbox });
            }}
          />
        </SettingsField>
        <SettingsField label={t("settings.botWorkspaceRoot")} hint={t("settings.botWorkspaceRootHint")}>
          <input
            className="mem-input"
            value={draft.qq.workspaceRoot}
            disabled={busy}
            placeholder={t("settings.botWorkspaceRootPlaceholder")}
            spellCheck={false}
            onChange={(event) => updateQQ({ workspaceRoot: event.target.value })}
            onBlur={(event) => void persistQQ({ workspaceRoot: event.currentTarget.value })}
          />
        </SettingsField>
      </section>

      <section className="bot-detail-section">
        <div className="bot-detail-section__head">{t("settings.botCredential")}</div>
        <div className="bot-credential-stack">
          <div className="bot-credential-line">
            <span>{draft.qq.appId.trim() ? t("settings.botCredentialApp", { value: draft.qq.appId.trim() }) : t("settings.botCredentialConfigured")}</span>
            <strong>{draft.qq.secretSet ? t("settings.botSecretSet") : t("settings.botSecretMissing")}</strong>
          </div>
          <div className="bot-secret-row bot-secret-row--qq">
            <input
              className="mem-input"
              value={draft.qq.appId}
              disabled={busy}
              placeholder={t("settings.botAppId")}
              spellCheck={false}
              aria-label={t("settings.botAppId")}
              onChange={(event) => updateQQ({ appId: event.target.value })}
              onBlur={(event) => void persistQQ({ appId: event.currentTarget.value })}
            />
            <input
              className="mem-input"
              value={draft.qq.appSecretEnv || DEFAULT_QQ_SECRET_ENV}
              disabled={busy}
              placeholder={DEFAULT_QQ_SECRET_ENV}
              spellCheck={false}
              aria-label={t("settings.botSecretEnv")}
              onChange={(event) => updateQQ({ appSecretEnv: event.target.value })}
              onBlur={(event) => void persistQQ({ appSecretEnv: event.currentTarget.value || DEFAULT_QQ_SECRET_ENV })}
            />
            <input
              className="mem-input"
              type="password"
              value={qqSecretValue}
              disabled={busy}
              placeholder={draft.qq.secretSet ? t("settings.botSecretReplace") : t("settings.botSecretPaste")}
              aria-label={t("settings.botSecretValue")}
              onChange={(event) => setQQSecretValue(event.target.value)}
            />
            <button type="button" className="btn btn--secondary btn--small" disabled={busy || !qqCanSaveAndEnable} onClick={() => void saveQQAndEnable()}>
              {draft.qq.secretSet ? t("settings.saveKey") : t("settings.botSaveAndEnable")}
            </button>
            <button type="button" className="btn btn--secondary btn--small" disabled={busy || !draft.qq.secretSet} onClick={() => void clearQQSecret()}>
              {t("settings.clearKey")}
            </button>
          </div>
          {!qqCanEnableAccess ? <div className="bot-connect-panel__hint bot-connect-panel__hint--warning">{t("settings.botQQAccessRequired")}</div> : null}
        </div>
      </section>

      <section className="bot-detail-section bot-detail-section--danger">
        <div>
          <div className="bot-detail-section__head">{t("settings.botDangerZone")}</div>
          <p>{t("settings.deleteBotHint")}</p>
        </div>
        <InlineConfirmButton
          label={t("settings.deleteBot")}
          confirmLabel={t("settings.confirmDeleteBot")}
          cancelLabel={t("common.cancel")}
          disabled={busy}
          danger
          onConfirm={() => void removeQQBot()}
        />
      </section>
    </article>
  );

  const dingtalkDetailCard = (
    <article className="bot-detail-card" aria-labelledby="bot-detail-title">
      <div className="bot-detail-card__head">
        <div className="bot-detail-card__identity">
          <div className="bot-detail-card__title" id="bot-detail-title">
            DingTalk Bot
            <span className="badge badge--neutral">DingTalk</span>
            <span className={`badge ${dingtalkOnline ? "badge--project" : dingtalkConfigured ? "badge--feedback" : "badge--feedback"}`}>
              {dingtalkOnline ? t("settings.botConnectionConnected") : dingtalkConfigured ? t("settings.botConnectionConfigured") : t("settings.botConnectionDisconnected")}
            </span>
          </div>
          <div className="bot-detail-card__desc">{t("settings.botAutoSaveHint")}</div>
        </div>
        <div className="bot-detail-card__actions">
          <button type="button" className="btn btn--secondary btn--small" disabled={busy || !dingtalkConfigured || dingtalkTesting} onClick={() => void testDingtalkBot()}>
            {dingtalkTesting ? t("settings.botTesting") : t("settings.botTest")}
          </button>
        </div>
      </div>

      <section className="bot-detail-section">
        <div className="bot-detail-section__head">{t("settings.botConnectionSummary")}</div>
        <div className="bot-detail-summary">
          <div>
            <span>{t("settings.botConnectionColumnChannel")}</span>
            <strong>DingTalk</strong>
          </div>
          <div>
            <span>{t("settings.botDingtalkClientId")}</span>
            <code title={draft.dingtalk.clientId.trim() || undefined}>{draft.dingtalk.clientId.trim() || "—"}</code>
          </div>
          <div>
            <span>{t("settings.botConnectionColumnScope")}</span>
            <strong>{t("settings.botScopeGlobal")}</strong>
          </div>
          <div>
            <span>{t("settings.botConnectionColumnStatus")}</span>
            <strong>{dingtalkOnline ? t("settings.botConnectionConnected") : dingtalkConfigured ? t("settings.botConnectionConfigured") : t("settings.botConnectionDisconnected")}{botRuntimePaused ? ` · ${t("settings.botRuntimePaused")}` : ""}</strong>
          </div>
        </div>
      </section>

      <section className="bot-detail-section">
        <SettingsField label={t("settings.botEnableBot")} hint={t("settings.botGatewayEnabled")}>
          <ToggleSegment
            value={draft.dingtalk.enabled}
            disabled={busy}
            onChange={(enabled) => {
              updateDingtalk({ enabled });
              void persistDingtalk({ enabled });
            }}
          />
        </SettingsField>
        <SettingsField label={t("settings.botToolApprovalMode")} hint={t("settings.botToolApprovalModeHint")}>
          <SettingsOptions className="provider-add-segmented" role="group" aria-label={t("settings.botToolApprovalMode")}>
            {TOOL_APPROVAL_MODES.map((mode) => (
              <button
                key={mode}
                type="button"
                className={normalizeBotToolApprovalMode(draft.dingtalk.toolApprovalMode, true) === mode ? "provider-add-segmented__item provider-add-segmented__item--active" : "provider-add-segmented__item"}
                disabled={busy}
                onClick={() => {
                  updateDingtalk({ toolApprovalMode: mode });
                  // 热更新运行中 gateway，不重启 bot runtime（避免面板跳变）。
                  void app.SetBotDingtalkToolApprovalMode(mode).catch((e) => {
                    console.warn("set dingtalk approval mode failed", e);
                  });
                }}
              >
                {t(`settings.botToolApprovalMode.${mode}` as DictKey)}
              </button>
            ))}
          </SettingsOptions>
        </SettingsField>
        <SettingsField label={t("settings.botChannelModel")} hint={t("settings.botChannelModelHint")}>
          <ModelPicker
            s={s}
            refs={refs}
            value={toRef(draft.dingtalk.model, s)}
            disabled={busy}
            emptyOptionLabel={t("settings.botChannelModelAuto")}
            emptyOptionHint={settingsModelMeta(s, t)}
            onPick={(model) => {
              updateDingtalk({ model });
              void persistDingtalk({ model });
            }}
          />
        </SettingsField>
      </section>

      {renderBotAccessSection(DINGTALK_CONNECTION_ID, draft.dingtalk.access, updateDingtalkAccess, (patch) => void persistDingtalkAccess(patch))}

      <section className="bot-detail-section">
        <div className="bot-detail-section__head">{t("settings.botRuntimeSettings")}</div>
        <SettingsField label={t("settings.botWorkspaceRoot")} hint={t("settings.botWorkspaceRootHint")}>
          <input
            className="mem-input"
            value={draft.dingtalk.workspaceRoot}
            disabled={busy}
            placeholder={t("settings.botWorkspaceRootPlaceholder")}
            spellCheck={false}
            onChange={(event) => updateDingtalk({ workspaceRoot: event.target.value })}
            onBlur={(event) => void persistDingtalk({ workspaceRoot: event.currentTarget.value })}
          />
        </SettingsField>
        <SettingsField label={t("settings.botDingtalkBotName")} hint={t("settings.botDingtalkBotNameHint")}>
          <input
            className="mem-input"
            value={draft.dingtalk.botName}
            disabled={busy}
            placeholder={t("settings.botDingtalkBotName")}
            spellCheck={false}
            onChange={(event) => updateDingtalk({ botName: event.target.value })}
            onBlur={(event) => void persistDingtalk({ botName: event.currentTarget.value })}
          />
        </SettingsField>
        <SettingsField label={t("settings.botDingtalkRequireMention")} hint={t("settings.botDingtalkRequireMentionHint")}>
          <ToggleSegment
            value={draft.dingtalk.requireMention}
            disabled={busy}
            onLabel={t("settings.toggleOn")}
            offLabel={t("settings.toggleOff")}
            onChange={(requireMention) => {
              updateDingtalk({ requireMention });
              void persistDingtalk({ requireMention });
            }}
          />
        </SettingsField>
      </section>

      <section className="bot-detail-section">
        <div className="bot-detail-section__head">{t("settings.botCredential")}</div>
        <div className="bot-credential-stack">
          <div className="bot-credential-line">
            <span>{draft.dingtalk.clientId.trim() ? t("settings.botCredentialClientId", { value: draft.dingtalk.clientId.trim() }) : t("settings.botCredentialConfigured")}</span>
            <strong>{draft.dingtalk.secretSet ? t("settings.botSecretSet") : t("settings.botSecretMissing")}</strong>
          </div>
          <div className="bot-secret-row bot-secret-row--dingtalk">
            <input
              className="mem-input"
              value={draft.dingtalk.clientId}
              disabled={busy}
              placeholder={t("settings.botDingtalkClientId")}
              spellCheck={false}
              aria-label={t("settings.botDingtalkClientId")}
              onChange={(event) => updateDingtalk({ clientId: event.target.value })}
              onBlur={(event) => void persistDingtalk({ clientId: event.currentTarget.value })}
            />
            <input
              className="mem-input"
              value={draft.dingtalk.clientSecretEnv || "DINGTALK_CLIENT_SECRET"}
              disabled={busy}
              placeholder="DINGTALK_CLIENT_SECRET"
              spellCheck={false}
              aria-label={t("settings.botSecretEnv")}
              onChange={(event) => updateDingtalk({ clientSecretEnv: event.target.value })}
              onBlur={(event) => void persistDingtalk({ clientSecretEnv: event.currentTarget.value || "DINGTALK_CLIENT_SECRET" })}
            />
            <input
              className="mem-input"
              type="password"
              value={dingtalkSecretValue}
              disabled={busy}
              placeholder={draft.dingtalk.secretSet ? t("settings.botSecretReplace") : t("settings.botSecretPaste")}
              aria-label={t("settings.botDingtalkClientSecret")}
              onChange={(event) => setDingtalkSecretValue(event.target.value)}
            />
            <div className="bot-secret-row__actions">
              <button type="button" className="btn btn--secondary btn--small" disabled={busy || !dingtalkCanSaveAndEnable} onClick={() => void saveDingtalkAndEnable()}>
                {draft.dingtalk.secretSet ? t("settings.saveKey") : t("settings.botSaveAndEnable")}
              </button>
              <button type="button" className="btn btn--secondary btn--small" disabled={busy || !draft.dingtalk.secretSet} onClick={() => void clearDingtalkSecret()}>
                {t("settings.clearKey")}
              </button>
            </div>
          </div>
        </div>
      </section>

      {diagnosticMessage(diagnostics.dingtalk) ? (
        <div className="bot-detail-notice">
          <span>{diagnosticMessage(diagnostics.dingtalk)}</span>
        </div>
      ) : null}

      <section className="bot-detail-section bot-detail-section--danger">
        <div>
          <div className="bot-detail-section__head">{t("settings.botDangerZone")}</div>
          <p>{t("settings.deleteBotHint")}</p>
        </div>
        <InlineConfirmButton
          label={t("settings.deleteBot")}
          confirmLabel={t("settings.confirmDeleteBot")}
          cancelLabel={t("common.cancel")}
          disabled={busy}
          danger
          onConfirm={() => void removeDingtalkBot()}
        />
      </section>
    </article>
  );

  const connectionDetailCard = selectedConnection ? (
    <article className="bot-detail-card" aria-labelledby="bot-detail-title">
      <div className="bot-detail-card__head">
        <div className="bot-detail-card__identity">
          <div className="bot-detail-card__title" id="bot-detail-title">
            {selectedConnection.label || botConnectionLabel(selectedConnection, t)}
            <span className="badge badge--neutral">{botConnectionLabel(selectedConnection, t)}</span>
            <span className={`badge ${selectedConnection.status === "connected" ? "badge--project" : "badge--feedback"}`}>
              {selectedConnection.status === "connected" ? t("settings.botConnectionConnected") : selectedConnection.status || t("settings.botConnectionDisconnected")}
            </span>
          </div>
          <div className="bot-detail-card__desc">{t("settings.botAutoSaveHint")}</div>
        </div>
        <div className="bot-detail-card__actions">
          <button type="button" className="btn btn--secondary btn--small" disabled={busy} onClick={() => void diagnoseConnection(selectedConnection.id)}>
            {t("settings.botDiagnose")}
          </button>
          {(selectedConnection.provider === "feishu" || selectedConnection.provider === "weixin") ? (
            <button type="button" className="btn btn--secondary btn--small" disabled={busy || !selectedConnectionRemote} onClick={() => void testConnection(selectedConnection)}>
              {t("settings.botTest")}
            </button>
          ) : null}
        </div>
      </div>

      {diagnosticMessage(selectedDiagnostic) ? (
        <div className="bot-detail-notice">
          <span>{diagnosticMessage(selectedDiagnostic)}</span>
          {selectedDiagnosticDetail ? (
            <div className="bot-diagnostic-actions">
              <button type="button" className="btn btn--secondary btn--small" disabled={busy} onClick={() => void copyConnectionDiagnostic(selectedConnection)}>
                <Clipboard aria-hidden="true" />
                {t("settings.botCopyDiagnostic")}
              </button>
              <button type="button" className="btn btn--primary btn--small" disabled={busy} onClick={() => void reportConnectionDiagnostic(selectedConnection)}>
                <Send aria-hidden="true" />
                {t("settings.botSendDiagnostic")}
              </button>
              <small>{t("settings.botDiagnosticPrivacy")}</small>
            </div>
          ) : null}
        </div>
      ) : null}

      <section className="bot-detail-section">
        <div className="bot-detail-section__head">{t("settings.botConnectionSummary")}</div>
        <div className="bot-detail-summary">
          <div>
            <span>{t("settings.botConnectionColumnChannel")}</span>
            <strong>{botConnectionLabel(selectedConnection, t)}</strong>
          </div>
          <div>
            <span>{t("settings.botConnectionColumnRemote")}</span>
            <code title={selectedConnectionRemote || undefined}>{selectedConnectionRemote || "—"}</code>
          </div>
          <div>
            <span>{t("settings.botConnectionColumnScope")}</span>
            <strong>{botConnectionScopeLabel(selectedConnection, t)}</strong>
          </div>
          <div>
            <span>{t("settings.botConnectionColumnStatus")}</span>
            <strong>{selectedConnection.status === "connected" ? t("settings.botConnectionConnected") : selectedConnection.status || t("settings.botConnectionDisconnected")}</strong>
          </div>
        </div>
      </section>

      <section className="bot-detail-section">
        <SettingsField label={t("settings.botEnableBot")} hint={t("settings.botGatewayEnabled")}>
          <ToggleSegment
            value={selectedConnection.enabled}
            disabled={busy}
            onChange={(enabled) => void persistConnection(selectedConnection.id, { enabled })}
          />
        </SettingsField>
        <SettingsField label={t("settings.botToolApprovalMode")} hint={t("settings.botToolApprovalModeHint")}>
          <SettingsOptions className="provider-add-segmented" role="group" aria-label={t("settings.botToolApprovalMode")}>
            {TOOL_APPROVAL_MODES.map((mode) => (
              <button
                key={mode}
                type="button"
                className={selectedConnectionToolApprovalMode === mode ? "provider-add-segmented__item provider-add-segmented__item--active" : "provider-add-segmented__item"}
                disabled={busy}
                onClick={() => persistConnectionToolApprovalMode(selectedConnection.id, mode)}
              >
                {t(`settings.botToolApprovalMode.${mode}` as DictKey)}
              </button>
            ))}
          </SettingsOptions>
        </SettingsField>
        <SettingsField label={t("settings.botChannelModel")} hint={t("settings.botChannelModelHint")}>
          <ModelPicker
            s={s}
            refs={refs}
            value={toRef(selectedConnection.model, s)}
            disabled={busy}
            emptyOptionLabel={t("settings.botChannelModelAuto")}
            emptyOptionHint={settingsModelMeta(s, t)}
            onPick={(model) => void persistConnection(selectedConnection.id, { model })}
          />
        </SettingsField>
      </section>

      {renderBotAccessSection(
        selectedConnection.id,
        selectedConnection.access,
        (patch) => updateConnectionAccess(selectedConnection.id, patch),
        (patch) => void persistConnectionAccess(selectedConnection, patch),
      )}

      <section className="bot-detail-section">
        <div className="bot-detail-section__head">{t("settings.botRuntimeSettings")}</div>
        <SettingsField label={t("settings.botWorkspaceRoot")} hint={t("settings.botWorkspaceRootHint")}>
          <input
            className="mem-input"
            value={selectedConnection.workspaceRoot}
            disabled={busy}
            placeholder={t("settings.botWorkspaceRootPlaceholder")}
            spellCheck={false}
            onChange={(event) => updateConnection(selectedConnection.id, { workspaceRoot: event.target.value })}
            onBlur={(event) => void persistConnection(selectedConnection.id, { workspaceRoot: event.currentTarget.value })}
          />
        </SettingsField>
      </section>

      <section className="bot-detail-section">
        <div className="bot-detail-section__head">{t("settings.botCredential")}</div>
        <div className="bot-credential-stack">
          <div className="bot-credential-line">
            <span>{botConnectionCredentialSummary(selectedConnection, t)}</span>
            <strong>{selectedConnection.credential.secretSet ? t("settings.botSecretSet") : t("settings.botSecretMissing")}</strong>
          </div>
          {botConnectionSecretEnv(selectedConnection) ? (
            <div className="bot-secret-row">
              <input
                className="mem-input"
                value={botConnectionSecretEnv(selectedConnection)}
                disabled={busy}
                spellCheck={false}
                onChange={(event) => updateConnectionCredential(selectedConnection.id, botConnectionSecretPatch(selectedConnection, event.target.value))}
                onBlur={(event) => void persistConnectionCredential(selectedConnection.id, botConnectionSecretPatch(selectedConnection, event.currentTarget.value))}
              />
              <input
                className="mem-input"
                type="password"
                value={connectionSecrets[selectedConnection.id] ?? ""}
                disabled={busy}
                placeholder={selectedConnection.credential.secretSet ? t("settings.botSecretReplace") : t("settings.botSecretPaste")}
                onChange={(event) => setConnectionSecrets((prev) => ({ ...prev, [selectedConnection.id]: event.target.value }))}
              />
              <div className="bot-secret-row__actions">
                <button type="button" className="btn btn--secondary btn--small" disabled={busy || !(connectionSecrets[selectedConnection.id] ?? "").trim()} onClick={() => void saveConnectionSecret(selectedConnection)}>
                  {t("settings.saveKey")}
                </button>
                <button type="button" className="btn btn--secondary btn--small" disabled={busy || !selectedConnection.credential.secretSet} onClick={() => void clearConnectionSecret(selectedConnection)}>
                  {t("settings.clearKey")}
                </button>
              </div>
            </div>
          ) : null}
        </div>
      </section>

      <section className="bot-detail-section bot-detail-section--danger">
        <div>
          <div className="bot-detail-section__head">{t("settings.botDangerZone")}</div>
          <p>{t("settings.deleteBotHint")}</p>
        </div>
        <InlineConfirmButton
          label={t("settings.deleteBot")}
          confirmLabel={t("settings.confirmDeleteBot")}
          cancelLabel={t("common.cancel")}
          disabled={busy}
          danger
          onConfirm={() => removeConnection(selectedConnection)}
        />
      </section>
    </article>
  ) : null;

  const installPanelContent = (
    <>
      {isQQInstallTarget ? (
        <div className="bot-connect-panel bot-connect-panel--manual bot-connect-panel--qq">
          <div className="bot-connect-panel__body">
            <div className="bot-qq-simple__head">
              <div>
                <strong>{selectedInstallLabel}</strong>
                <p>{t("settings.botInstallManualQQ")}</p>
              </div>
              <span className={`bot-qq-simple__status${qqConfigured ? " bot-qq-simple__status--ready" : ""}`}>
                {qqConfigured ? <CheckCircle2 aria-hidden="true" /> : <KeyRound aria-hidden="true" />}
                {draft.qq.secretSet ? t("settings.botSecretSet") : t("settings.botSecretMissing")}
              </span>
            </div>
            <div className="bot-manual-form bot-manual-form--qq">
              <div className="bot-card-field">
                <span>{t("settings.botAppId")}</span>
                <div>
                  <input
                    className="mem-input"
                    aria-label={t("settings.botAppId")}
                    value={draft.qq.appId}
                    disabled={busy}
                    spellCheck={false}
                    onChange={(event) => updateQQ({ appId: event.target.value })}
                    onBlur={(event) => void persistQQ({ appId: event.currentTarget.value })}
                  />
                </div>
              </div>
              <div className="bot-card-field">
                <span>{t("settings.botAppSecret")}</span>
                <div>
                  <input
                    className="mem-input"
                    type="password"
                    value={qqSecretValue}
                    disabled={busy}
                    placeholder={draft.qq.secretSet ? t("settings.botSecretSavedOptional") : t("settings.botSecretPaste")}
                    spellCheck={false}
                    aria-label={t("settings.botSecretValue")}
                    onChange={(event) => setQQSecretValue(event.target.value)}
                  />
                </div>
              </div>
              <div className="bot-qq-simple__actions">
                <button type="button" className="btn btn--primary btn--small" disabled={busy || !qqCanSaveAndEnable} onClick={() => void saveQQAndEnable()}>
                  {t("settings.botSaveAndEnable")}
                </button>
              </div>
              {!qqCanEnableAccess ? <div className="bot-connect-panel__hint bot-connect-panel__hint--warning">{t("settings.botQQAccessRequired")}</div> : null}
            </div>
          </div>
        </div>
      ) : isDingtalkInstallTarget ? (
        <div className="bot-connect-panel bot-connect-panel--manual bot-connect-panel--dingtalk">
          <div className="bot-connect-panel__body">
            <div className="bot-qq-simple__head">
              <div>
                <strong>{selectedInstallLabel}</strong>
                <p>{t("settings.botInstallManualDingtalk")}</p>
              </div>
              <span className={`bot-qq-simple__status${dingtalkConfigured ? " bot-qq-simple__status--ready" : ""}`}>
                {dingtalkConfigured ? <CheckCircle2 aria-hidden="true" /> : <KeyRound aria-hidden="true" />}
                {draft.dingtalk.secretSet ? t("settings.botSecretSet") : t("settings.botSecretMissing")}
              </span>
            </div>
            <div className="bot-manual-form bot-manual-form--dingtalk">
              <div className="bot-card-field">
                <span>{t("settings.botDingtalkClientId")}</span>
                <div>
                  <input
                    className="mem-input"
                    aria-label={t("settings.botDingtalkClientId")}
                    value={draft.dingtalk.clientId}
                    disabled={busy}
                    spellCheck={false}
                    onChange={(event) => updateDingtalk({ clientId: event.target.value })}
                    onBlur={(event) => void persistDingtalk({ clientId: event.currentTarget.value })}
                  />
                </div>
              </div>
              <div className="bot-card-field">
                <span>{t("settings.botDingtalkClientSecret")}</span>
                <div>
                  <input
                    className="mem-input"
                    type="password"
                    value={dingtalkSecretValue}
                    disabled={busy}
                    placeholder={draft.dingtalk.secretSet ? t("settings.botSecretSavedOptional") : t("settings.botSecretPaste")}
                    spellCheck={false}
                    aria-label={t("settings.botDingtalkClientSecret")}
                    onChange={(event) => setDingtalkSecretValue(event.target.value)}
                  />
                </div>
              </div>
              <div className="bot-card-field">
                <span>{t("settings.botDingtalkBotName")}</span>
                <div>
                  <input
                    className="mem-input"
                    aria-label={t("settings.botDingtalkBotName")}
                    value={draft.dingtalk.botName}
                    disabled={busy}
                    spellCheck={false}
                    onChange={(event) => updateDingtalk({ botName: event.target.value })}
                    onBlur={(event) => void persistDingtalk({ botName: event.currentTarget.value })}
                  />
                </div>
              </div>
              <div className="bot-qq-simple__actions">
                <button type="button" className="btn btn--primary btn--small" disabled={busy || !dingtalkCanSaveAndEnable} onClick={() => void saveDingtalkAndEnable()}>
                  {t("settings.botSaveAndEnable")}
                </button>
              </div>
            </div>
          </div>
        </div>
      ) : (
        <div className="bot-connect-panel bot-connect-panel--phone">
          <div className="bot-connect-panel__qr">
            {selectedInstallConnection ? (
              <div className="bot-connect-panel__state bot-connect-panel__state--success">
                <CheckCircle2 aria-hidden="true" />
              </div>
            ) : install.status === "showing" && installQrURL ? (
              installQrIsImage ? (
                <img src={installQrURL} alt={t("settings.botInstallQrAlt")} />
              ) : (
                <Suspense fallback={<div className="bot-connect-panel__state"><QrCode aria-hidden="true" /></div>}>
                  <QRCodeSVG className="bot-connect-panel__qr-code" value={installQrURL} size={196} marginSize={1} />
                </Suspense>
              )
            ) : install.status === "starting" ? (
              <div className="bot-connect-panel__state">
                <Loader2 className="bot-spin" aria-hidden="true" />
                <span>{t("settings.botInstallStarting")}</span>
              </div>
            ) : install.status === "error" ? (
              <div className="bot-connect-panel__state bot-connect-panel__state--error">
                <RefreshCw aria-hidden="true" />
              </div>
            ) : (
              <div className="bot-connect-panel__state">
                <QrCode aria-hidden="true" />
              </div>
            )}
          </div>
          <div className="bot-connect-panel__body">
            <strong>{selectedInstallLabel}</strong>
            <p>
              {selectedInstallConnection
                ? t("settings.botInstallAlreadyConnected", { provider: selectedInstallLabel })
                : install.message || botTargetHint(installTarget, t)}
            </p>
            {install.status === "showing" && install.timeLeft > 0 ? (
              <span className="bot-connect-panel__timer">{t("settings.botInstallTimeLeft", { time: formatInstallTimeLeft(install.timeLeft) })}</span>
            ) : null}
            {installUserCode ? <code>{installUserCode}</code> : null}
            <div className="bot-connect-panel__actions">
              {!selectedInstallConnection && install.status !== "showing" && install.status !== "starting" ? (
                <button type="button" className="btn btn--primary btn--small" disabled={busy} onClick={() => void startInstall(installTarget)}>
                  {install.status === "error" ? <RefreshCw aria-hidden="true" /> : <QrCode aria-hidden="true" />}
                  {install.status === "error" ? t("settings.botInstallRetry") : t("settings.botInstallGenerate")}
                </button>
              ) : null}
              {install.status === "showing" ? (
                <button type="button" className="btn btn--secondary btn--small" disabled={busy} onClick={() => void pollInstall()}>
                  {t("settings.botInstallCheck")}
                </button>
              ) : null}
              {selectedInstallConnection ? (
                <button type="button" className="btn btn--secondary btn--small" disabled={busy} onClick={() => void diagnoseConnection(selectedInstallConnection.id)}>
                  {t("settings.botDiagnose")}
                </button>
              ) : null}
            </div>
          </div>
        </div>
      )}
    </>
  );

  const botManager = (
    <section ref={stepConnectRef} id="bot-step-connect" className="bot-channel-manager-card">
      {browserPreviewBotConfigured ? (
        <div className="bot-connection-warning">{t("settings.botBrowserPreviewWarning")}</div>
      ) : null}
      <div className="bot-channel-manager">
        <div className="bot-channel-tabs" role="tablist" aria-label={t("settings.botChannelTabsLabel")}>
          {BOT_INSTALL_TARGETS.map((target) => {
            const configured = botChannelIsConfigured(target);
            const connected = target === "qq" ? qqOnline : botChannelConnectionForTarget(target)?.status === "connected";
            return (
              <button
                key={target}
                type="button"
                role="tab"
                aria-selected={installTarget === target}
                className={`bot-channel-tab${installTarget === target ? " bot-channel-tab--active" : ""}`}
                disabled={busy || install.status === "starting"}
                onClick={() => openBotChannel(target)}
              >
                <span className="bot-channel-tab__icon" aria-hidden="true">
                  {(() => {
                    const Icon = CHANNEL_ICONS[target];
                    return <Icon className="bot-channel-tab__brand" />;
                  })()}
                </span>
                <span className="bot-channel-tab__text">
                  <strong>{botTargetLabel(target, t)}</strong>
                  <small>{botTargetHint(target, t)}</small>
                </span>
                <span className={`bot-channel-tab__dot${connected ? " bot-channel-tab__dot--online" : configured ? " bot-channel-tab__dot--configured" : ""}`} />
              </button>
            );
          })}
        </div>
        <div className="bot-channel-manager__detail" role="tabpanel" aria-label={selectedInstallLabel}>
          {!selectedChannelConfigured ? (
            <article className="bot-channel-setup-card">
              {installPanelContent}
            </article>
          ) : selectedQQ ? (
            qqDetailCard
          ) : selectedDingtalk ? (
            dingtalkDetailCard
          ) : selectedConnection ? (
            connectionDetailCard
          ) : (
            <div className="bot-manager__empty">{t("settings.botSelectBotHint")}</div>
          )}
        </div>
      </div>
    </section>
  );

  return (
    <div className="bot-phone-connect">
      {botManager}

	      <details
        id="bot-advanced-settings"
        className="bot-simple-advanced"
        open={advancedMode}
        onToggle={(event) => {
          const nextOpen = event.currentTarget.open;
          setAdvancedMode((current) => current === nextOpen ? current : nextOpen);
        }}
      >
        <summary className="bot-simple-advanced__summary">
          <span>
            <strong>{t("settings.botShowAdvancedSettings")}</strong>
            <small>{t("settings.botAdvancedSettingsHint")}</small>
          </span>
          <span className="bot-simple-advanced__toggle">
            {advancedMode ? t("common.collapse") : t("common.expand")}
            <ChevronDown aria-hidden="true" size={16} />
          </span>
	        </summary>
	        <div className="bot-simple-advanced__body">
	          <details className="bot-access-panel">
	            <summary className="bot-access-panel__summary">
	              <span>
	                <strong>{t("settings.botGlobalAllowlist")}</strong>
	                <small>{t("settings.botGlobalAllowlistHint")}</small>
	              </span>
	              <ChevronDown className="bot-access-panel__chevron" size={16} aria-hidden="true" />
	            </summary>
	            <div className="bot-access-panel__body">
	              <div className="bot-choice-grid bot-choice-grid--access">
	                <button
	                  type="button"
	                  className={`bot-choice-card${simpleAccessMode === "trusted" ? " bot-choice-card--active" : ""}`}
	                  disabled={busy}
	                  onClick={() => setSimpleAccessMode("trusted")}
	                >
	                  <strong>{t("settings.botAccessTrusted")}</strong>
	                  <span>{t("settings.botAccessTrustedHint")}</span>
	                </button>
	                <button
	                  type="button"
	                  className={`bot-choice-card${simpleAccessMode === "everyone" ? " bot-choice-card--active" : ""}`}
	                  disabled={busy}
	                  onClick={() => setSimpleAccessMode("everyone")}
	                >
	                  <strong>{t("settings.botAccessEveryone")}</strong>
	                  <span>{t("settings.botAccessEveryoneHint")}</span>
	                </button>
	              </div>
	              <div className="bot-pairing-row">
	                <div>
	                  <strong>{t("settings.botAccessPairing")}</strong>
	                  <span>{t("settings.botAccessPairingHint")}</span>
	                </div>
	                <ToggleSegment
	                  value={draft.pairing.enabled}
	                  disabled={busy}
	                  onChange={(enabled) => void persistBotSettings({ pairing: { ...draft.pairing, enabled } })}
	                />
	              </div>
	              {draft.allowlist.allowAll ? (
	                <div className="bot-access-panel__warning">{t("settings.botAllowAllWarn")}</div>
	              ) : (
	                <>
	                  <div className="bot-access-platforms">
	                    {visibleAccessPlatforms.map((platform) => (
	                      <div className="bot-access-platform" key={platform}>
	                        <div className="bot-access-platform__name">{botPlatformLabel(platform, t)}</div>
	                        <BotListInput
	                          label={t("settings.botListUsers")}
	                          value={allowlistText[botAllowlistKey(platform, "Users")]}
	                          disabled={busy}
	                          placeholder={t("settings.botListPlaceholder")}
	                          onChange={(value) => setAllowlistText((prev) => ({ ...prev, [botAllowlistKey(platform, "Users")]: value }))}
	                          onBlur={(value) => persistAllowlistText(botAllowlistKey(platform, "Users"), value)}
	                        />
	                        <BotListInput
	                          label={t("settings.botListGroups")}
	                          value={allowlistText[botAllowlistKey(platform, "Groups")]}
	                          disabled={busy}
	                          placeholder={t("settings.botListPlaceholder")}
	                          onChange={(value) => setAllowlistText((prev) => ({ ...prev, [botAllowlistKey(platform, "Groups")]: value }))}
	                          onBlur={(value) => persistAllowlistText(botAllowlistKey(platform, "Groups"), value)}
	                        />
	                      </div>
	                    ))}
	                  </div>
	                  {platformFilterAvailable ? (
	                    <button type="button" className="bot-access-platforms__toggle" onClick={() => setShowAllPlatforms((value) => !value)}>
	                      {showAllPlatforms ? t("settings.botAccessShowConnectedOnly") : t("settings.botAccessShowAllPlatforms")}
	                    </button>
	                  ) : null}
	                </>
	              )}
	              <details className="bot-access-panel bot-simple-roles">
	                <summary className="bot-access-panel__summary">
	                  <span>
	                    <strong>{t("settings.botRoleAccess")}</strong>
	                    <small>{t("settings.botRoleAccessHint")}</small>
	                  </span>
	                  <ChevronDown className="bot-access-panel__chevron" size={16} aria-hidden="true" />
	                </summary>
	                <div className="bot-access-panel__body">
	                  <div className="bot-access-platforms">
	                    {visibleAccessPlatforms.map((platform) => (
	                      <div className="bot-access-platform" key={platform}>
	                        <div className="bot-access-platform__name">{botPlatformLabel(platform, t)}</div>
	                        <BotListInput
	                          label={t("settings.botListApprovers")}
	                          value={allowlistText[botAllowlistKey(platform, "Approvers")]}
	                          disabled={busy || draft.allowlist.allowAll}
	                          placeholder={t("settings.botListPlaceholder")}
	                          onChange={(value) => setAllowlistText((prev) => ({ ...prev, [botAllowlistKey(platform, "Approvers")]: value }))}
	                          onBlur={(value) => persistAllowlistText(botAllowlistKey(platform, "Approvers"), value)}
	                        />
	                        <BotListInput
	                          label={t("settings.botListAdmins")}
	                          value={allowlistText[botAllowlistKey(platform, "Admins")]}
	                          disabled={busy || draft.allowlist.allowAll}
	                          placeholder={t("settings.botListPlaceholder")}
	                          onChange={(value) => setAllowlistText((prev) => ({ ...prev, [botAllowlistKey(platform, "Admins")]: value }))}
	                          onBlur={(value) => persistAllowlistText(botAllowlistKey(platform, "Admins"), value)}
	                        />
	                      </div>
	                    ))}
	                  </div>
	                </div>
	              </details>
	            </div>
	          </details>
	          <details className="bot-access-panel">
            <summary className="bot-access-panel__summary">
              <span>
                <strong>{t("settings.botGatewayDefaults")}</strong>
                <small>{t("settings.botGatewayDefaultsHint")}</small>
              </span>
              <ChevronDown className="bot-access-panel__chevron" size={16} aria-hidden="true" />
            </summary>
            <div className="bot-access-panel__body">
              <SettingsField label={t("settings.botRuntime")} hint={t("settings.botRuntimeHint")}>
                <div className="bot-inline-grid bot-inline-grid--runtime">
                  <label>
                    <span>{t("settings.botMaxSteps")}</span>
                    <input
                      className="mem-input"
                      type="number"
                      min={0}
                      value={draft.maxSteps}
                      disabled={busy}
                      onChange={(event) => updateBotSettings({ maxSteps: Number(event.target.value) || 0 })}
                      onBlur={(event) => void persistBotSettings({ maxSteps: Number(event.currentTarget.value) || 0 })}
                    />
                  </label>
                  <label>
                    <span>{t("settings.botDebounceMs")}</span>
                    <input
                      className="mem-input"
                      type="number"
                      min={0}
                      value={draft.debounceMs}
                      disabled={busy}
                      onChange={(event) => updateBotSettings({ debounceMs: Number(event.target.value) || 0 })}
                      onBlur={(event) => void persistBotSettings({ debounceMs: Number(event.currentTarget.value) || 0 })}
                    />
                  </label>
                  <label>
                    <span>{t("settings.botQueueCap")}</span>
                    <input
                      className="mem-input"
                      type="number"
                      min={0}
                      value={draft.queueCap}
                      disabled={busy}
                      onChange={(event) => updateBotSettings({ queueCap: Number(event.target.value) || 0 })}
                      onBlur={(event) => void persistBotSettings({ queueCap: Number(event.currentTarget.value) || 0 })}
                    />
                  </label>
                </div>
              </SettingsField>
              <SettingsField label={t("settings.botQueueModeSimple")} hint={t("settings.botQueueModeSimpleHint")}>
                <SettingsSelect
                  className="mem-select"
                  value={normalizeBotQueueMode(draft.queueMode)}
                  disabled={busy}
                  onValueChange={(value) => void persistBotSettings({ queueMode: value })}
                >
                  {BOT_QUEUE_MODES.map((mode) => (
                    <option key={mode} value={mode}>{t(`settings.botQueueMode.${mode}` as DictKey)}</option>
                  ))}
                </SettingsSelect>
              </SettingsField>
              <SettingsField label={t("settings.botQueueDropLabel")} hint={t("settings.botQueueDropHint")}>
                <SettingsSelect
                  className="mem-select"
                  value={normalizeBotQueueDrop(draft.queueDrop)}
                  disabled={busy}
                  onValueChange={(value) => void persistBotSettings({ queueDrop: value })}
                >
                  {BOT_QUEUE_DROPS.map((mode) => (
                    <option key={mode} value={mode}>{t(`settings.botQueueDrop.${mode}` as DictKey)}</option>
                  ))}
                </SettingsSelect>
              </SettingsField>
              <SettingsField label={t("settings.botIgnoreSelfMessages")} hint={t("settings.botIgnoreSelfMessagesHint")}>
                <ToggleSegment
                  value={draft.ignoreSelfMessages}
                  disabled={busy}
                  onChange={(ignoreSelfMessages) => void persistBotSettings({ ignoreSelfMessages })}
                />
              </SettingsField>
              <SettingsField label={t("settings.botSelfUserIds")} hint={t("settings.botSelfUserIdsHint")}>
                <div className="bot-list-grid">
                  <BotListInput
                    label={t("settings.botQQUsers")}
                    value={selfUserText.qq}
                    disabled={busy}
                    placeholder={t("settings.botListPlaceholder")}
                    onChange={(value) => updateSelfUserText("qq", value)}
                    onBlur={(value) => persistSelfUserText("qq", value)}
                  />
                  <BotListInput
                    label={t("settings.botFeishuLarkUsers")}
                    value={selfUserText.feishu}
                    disabled={busy}
                    placeholder={t("settings.botListPlaceholder")}
                    onChange={(value) => updateSelfUserText("feishu", value)}
                    onBlur={(value) => persistSelfUserText("feishu", value)}
                  />
                  <BotListInput
                    label={t("settings.botWeixinUsers")}
                    value={selfUserText.weixin}
                    disabled={busy}
                    placeholder={t("settings.botListPlaceholder")}
                    onChange={(value) => updateSelfUserText("weixin", value)}
                    onBlur={(value) => persistSelfUserText("weixin", value)}
                  />
                </div>
              </SettingsField>
              <SettingsField label={t("settings.botPairing")} hint={t("settings.botPairingDetailHint")}>
                <div className="bot-inline-grid bot-inline-grid--runtime">
                  <label>
                    <span>{t("settings.botPairingTTL")}</span>
                    <input
                      className="mem-input"
                      type="number"
                      min={0}
                      value={draft.pairing.requestTtlMinutes}
                      disabled={busy}
                      onChange={(event) => updateBotSettings({ pairing: { ...draft.pairing, requestTtlMinutes: Number(event.target.value) || 0 } })}
                      onBlur={(event) => void persistBotSettings({ pairing: { ...draft.pairing, requestTtlMinutes: Number(event.currentTarget.value) || 0 } })}
                    />
                  </label>
                  <label>
                    <span>{t("settings.botPairingMaxPending")}</span>
                    <input
                      className="mem-input"
                      type="number"
                      min={0}
                      value={draft.pairing.maxPendingPerPlatform}
                      disabled={busy}
                      onChange={(event) => updateBotSettings({ pairing: { ...draft.pairing, maxPendingPerPlatform: Number(event.target.value) || 0 } })}
                      onBlur={(event) => void persistBotSettings({ pairing: { ...draft.pairing, maxPendingPerPlatform: Number(event.currentTarget.value) || 0 } })}
                    />
                  </label>
                </div>
              </SettingsField>
            </div>
          </details>

          <details className="bot-access-panel">
            <summary className="bot-access-panel__summary">
              <span>
                <strong>{t("settings.botRoutes")}</strong>
                <small>{t("settings.botRoutesHint")}</small>
              </span>
              <ChevronDown className="bot-access-panel__chevron" size={16} aria-hidden="true" />
            </summary>
            <div className="bot-access-panel__body">
              {draft.routes.length === 0 ? (
                <div className="bot-route-empty">{t("settings.botRoutesEmpty")}</div>
              ) : (
                <div className="bot-route-list">
                  {draft.routes.map((route, index) => (
                    <div className="bot-route-row" key={index}>
                      <div className="bot-route-row__head">
                        <strong>{t("settings.botRouteTitle", { n: index + 1 })}</strong>
                        <button type="button" className="btn btn--secondary btn--small" disabled={busy} onClick={() => removeRoute(index)}>
                          {t("common.delete")}
                        </button>
                      </div>
                      <div className="bot-route-grid">
                        <label>
                          <span>{t("settings.botRouteConnection")}</span>
                          <SettingsSelect
                            className="mem-select"
                            value={route.connectionId}
                            disabled={busy}
                            onValueChange={(value) => {
                              updateRoute(index, { connectionId: value });
                              void persistRoute(index, { connectionId: value });
                            }}
                          >
                            <option value="">{t("settings.botRouteAny")}</option>
                            {routeConnectionOptions.map((option) => (
                              <option key={option.id} value={option.id}>{option.label} · {option.id}</option>
                            ))}
                          </SettingsSelect>
                        </label>
                        <label>
                          <span>{t("settings.botRoutePlatform")}</span>
                          <SettingsSelect
                            className="mem-select"
                            value={route.platform}
                            disabled={busy}
                            onValueChange={(value) => {
                              updateRoute(index, { platform: value });
                              void persistRoute(index, { platform: value });
                            }}
                          >
                            <option value="">{t("settings.botRouteAny")}</option>
                            <option value="qq">QQ</option>
                            <option value="feishu">{t("settings.botFeishu")}</option>
                            <option value="weixin">{t("settings.botWeixin")}</option>
                          </SettingsSelect>
                        </label>
                        <label>
                          <span>{t("settings.botRouteChatType")}</span>
                          <SettingsSelect
                            className="mem-select"
                            value={route.chatType}
                            disabled={busy}
                            onValueChange={(value) => {
                              updateRoute(index, { chatType: value });
                              void persistRoute(index, { chatType: value });
                            }}
                          >
                            {BOT_ROUTE_CHAT_TYPES.map((chatType) => (
                              <option key={chatType || "any"} value={chatType}>{t(`settings.botRouteChatType.${chatType || "any"}` as DictKey)}</option>
                            ))}
                          </SettingsSelect>
                        </label>
                        <label>
                          <span>{t("settings.botRouteChatId")}</span>
                          <input
                            className="mem-input"
                            value={route.chatId}
                            disabled={busy}
                            spellCheck={false}
                            onChange={(event) => updateRoute(index, { chatId: event.target.value })}
                            onBlur={(event) => void persistRoute(index, { chatId: event.currentTarget.value })}
                          />
                        </label>
                        <label>
                          <span>{t("settings.botRouteUserId")}</span>
                          <input
                            className="mem-input"
                            value={route.userId}
                            disabled={busy}
                            spellCheck={false}
                            onChange={(event) => updateRoute(index, { userId: event.target.value })}
                            onBlur={(event) => void persistRoute(index, { userId: event.currentTarget.value })}
                          />
                        </label>
                        <label>
                          <span>{t("settings.botRouteThreadId")}</span>
                          <input
                            className="mem-input"
                            value={route.threadId}
                            disabled={busy}
                            spellCheck={false}
                            onChange={(event) => updateRoute(index, { threadId: event.target.value })}
                            onBlur={(event) => void persistRoute(index, { threadId: event.currentTarget.value })}
                          />
                        </label>
                      </div>
                      <div className="bot-route-grid bot-route-grid--outputs">
                        <label>
                          <span>{t("settings.botWorkspaceRoot")}</span>
                          <input
                            className="mem-input"
                            value={route.workspaceRoot}
                            disabled={busy}
                            placeholder={t("settings.botWorkspaceRootPlaceholder")}
                            spellCheck={false}
                            onChange={(event) => updateRoute(index, { workspaceRoot: event.target.value })}
                            onBlur={(event) => void persistRoute(index, { workspaceRoot: event.currentTarget.value })}
                          />
                        </label>
                        <label>
                          <span>{t("settings.botChannelModel")}</span>
                          <ModelPicker
                            s={s}
                            refs={refs}
                            value={toRef(route.model, s)}
                            disabled={busy}
                            emptyOptionLabel={t("settings.botChannelModelAuto")}
                            emptyOptionHint={settingsModelMeta(s, t)}
                            onPick={(model) => void persistRoute(index, { model })}
                          />
                        </label>
                        <label>
                          <span>{t("settings.botToolApprovalMode")}</span>
                          <SettingsSelect
                            className="mem-select"
                            value={route.toolApprovalMode}
                            disabled={busy}
                            onValueChange={(value) => {
                              updateRoute(index, { toolApprovalMode: value });
                              void persistRoute(index, { toolApprovalMode: value });
                            }}
                          >
                            {BOT_TOOL_APPROVAL_MODES.map((mode) => (
                              <option key={mode || "inherit"} value={mode}>{t(`settings.botToolApprovalMode.${mode || "inherit"}` as DictKey)}</option>
                            ))}
                          </SettingsSelect>
                        </label>
                      </div>
                    </div>
                  ))}
                </div>
              )}
              <button type="button" className="btn btn--secondary btn--small bot-route-add" disabled={busy} onClick={addRoute}>
                {t("settings.botAddRoute")}
              </button>
            </div>
          </details>
        </div>
      </details>
    </div>
  );
}

function ToggleSegment({
  value,
  disabled,
  onLabel,
  offLabel,
  onChange,
}: {
  value: boolean;
  disabled: boolean;
  onLabel?: string;
  offLabel?: string;
  onChange: (value: boolean) => void;
}) {
  const t = useT();
  return (
    <SettingsOptions className="set-seg">
      <button
        type="button"
        className={`set-seg__btn${value ? " set-seg__btn--on" : ""}`}
        disabled={disabled}
        onClick={() => onChange(true)}
      >
        {onLabel ?? t("settings.toggleOn")}
      </button>
      <button
        type="button"
        className={`set-seg__btn${!value ? " set-seg__btn--on" : ""}`}
        disabled={disabled}
        onClick={() => onChange(false)}
      >
        {offLabel ?? t("settings.toggleOff")}
      </button>
    </SettingsOptions>
  );
}

function BotListInput({
  label,
  value,
  disabled,
  placeholder,
  onChange,
  onBlur,
}: {
  label: ReactNode;
  value: string;
  disabled: boolean;
  placeholder: string;
  onChange: (value: string) => void;
  onBlur: (value: string) => void;
}) {
  return (
    <label className="bot-list-input">
      <span>{label}</span>
      <textarea
        className="mem-input bot-list-input__textarea"
        value={value}
        disabled={disabled}
        placeholder={placeholder}
        spellCheck={false}
        onChange={(event) => onChange(event.target.value)}
        onBlur={(event) => onBlur(event.currentTarget.value)}
      />
    </label>
  );
}

function sanitizeBotDraft(draft: BotSettingsView): BotSettingsView {
  const bot = normalizeBotSettings(draft);
  return {
    ...bot,
    model: bot.model.trim(),
    toolApprovalMode: normalizeBotToolApprovalMode(bot.toolApprovalMode),
    maxSteps: Math.max(0, Math.floor(bot.maxSteps || 0)),
    debounceMs: Math.max(0, Math.floor(bot.debounceMs || 0)),
    queueMode: normalizeBotQueueMode(bot.queueMode),
    queueCap: Math.max(0, Math.floor(bot.queueCap || 0)),
    queueDrop: normalizeBotQueueDrop(bot.queueDrop),
    selfUserIds: {
      qq: uniqueStrings(bot.selfUserIds.qq.map((v) => v.trim())),
      feishu: uniqueStrings(bot.selfUserIds.feishu.map((v) => v.trim())),
      weixin: uniqueStrings(bot.selfUserIds.weixin.map((v) => v.trim())),
      dingtalk: uniqueStrings(bot.selfUserIds.dingtalk.map((v) => v.trim())),
    },
    control: {
      enabled: bot.control.enabled,
      addr: bot.control.addr.trim(),
      tokenEnv: bot.control.tokenEnv.trim(),
    },
    pairing: {
      enabled: bot.pairing.enabled,
      requestTtlMinutes: Math.max(0, Math.floor(bot.pairing.requestTtlMinutes || 0)),
      maxPendingPerPlatform: Math.max(0, Math.floor(bot.pairing.maxPendingPerPlatform || 0)),
    },
    routes: bot.routes.map(normalizeBotRoute).filter(botRouteHasValue),
    allowlist: {
      ...bot.allowlist,
      qqUsers: uniqueStrings(bot.allowlist.qqUsers.map((v) => v.trim())),
      feishuUsers: uniqueStrings(bot.allowlist.feishuUsers.map((v) => v.trim())),
      weixinUsers: uniqueStrings(bot.allowlist.weixinUsers.map((v) => v.trim())),
      qqApprovers: uniqueStrings(bot.allowlist.qqApprovers.map((v) => v.trim())),
      feishuApprovers: uniqueStrings(bot.allowlist.feishuApprovers.map((v) => v.trim())),
      weixinApprovers: uniqueStrings(bot.allowlist.weixinApprovers.map((v) => v.trim())),
      qqAdmins: uniqueStrings(bot.allowlist.qqAdmins.map((v) => v.trim())),
      feishuAdmins: uniqueStrings(bot.allowlist.feishuAdmins.map((v) => v.trim())),
      weixinAdmins: uniqueStrings(bot.allowlist.weixinAdmins.map((v) => v.trim())),
      qqGroups: uniqueStrings(bot.allowlist.qqGroups.map((v) => v.trim())),
      feishuGroups: uniqueStrings(bot.allowlist.feishuGroups.map((v) => v.trim())),
      weixinGroups: uniqueStrings(bot.allowlist.weixinGroups.map((v) => v.trim())),
      dingtalkUsers: uniqueStrings(bot.allowlist.dingtalkUsers.map((v) => v.trim())),
      dingtalkApprovers: uniqueStrings(bot.allowlist.dingtalkApprovers.map((v) => v.trim())),
      dingtalkAdmins: uniqueStrings(bot.allowlist.dingtalkAdmins.map((v) => v.trim())),
      dingtalkGroups: uniqueStrings(bot.allowlist.dingtalkGroups.map((v) => v.trim())),
    },
    qq: {
      ...bot.qq,
      appId: bot.qq.appId.trim(),
      appSecretEnv: bot.qq.appSecretEnv.trim(),
      model: bot.qq.model.trim(),
      toolApprovalMode: normalizeBotToolApprovalMode(bot.qq.toolApprovalMode),
      workspaceRoot: bot.qq.workspaceRoot.trim(),
      access: sanitizeBotAccess(bot.qq.access),
    },
    feishu: {
      ...bot.feishu,
      domain: bot.feishu.domain === "lark" ? "lark" : "feishu",
      appId: bot.feishu.appId.trim(),
      appSecretEnv: bot.feishu.appSecretEnv.trim(),
      verificationToken: bot.feishu.verificationToken.trim(),
      mode: bot.feishu.mode === "websocket" ? "websocket" : "webhook",
      webhookPort: Math.max(0, Math.floor(bot.feishu.webhookPort || 0)),
    },
    weixin: {
      ...bot.weixin,
      accountId: bot.weixin.accountId.trim(),
      tokenEnv: bot.weixin.tokenEnv.trim(),
      apiBase: bot.weixin.apiBase.trim().replace(/\/+$/, ""),
    },
    dingtalk: {
      ...bot.dingtalk,
      clientId: bot.dingtalk.clientId.trim(),
      clientSecretEnv: bot.dingtalk.clientSecretEnv.trim(),
      botName: bot.dingtalk.botName.trim(),
      toolApprovalMode: normalizeBotToolApprovalMode(bot.dingtalk.toolApprovalMode),
      access: sanitizeBotAccess(bot.dingtalk.access),
    },
    connections: bot.connections.map((conn) => ({ ...normalizeBotConnection(conn), access: sanitizeBotAccess(conn.access) })).filter((conn) => conn.id && conn.provider),
  };
}

function sanitizeBotAccess(access: BotAccessView): BotAccessView {
  const normalized = normalizeBotAccess(access);
  return {
    ...normalized,
    users: uniqueStrings(normalized.users.map((v) => v.trim()).filter(Boolean)),
    groups: uniqueStrings(normalized.groups.map((v) => v.trim()).filter(Boolean)),
    approvers: uniqueStrings(normalized.approvers.map((v) => v.trim()).filter(Boolean)),
    admins: uniqueStrings(normalized.admins.map((v) => v.trim()).filter(Boolean)),
  };
}

function botDraftWithDerivedGatewayState(draft: BotSettingsView): BotSettingsView {
  const bot = sanitizeBotDraft(draft);
  return {
    ...bot,
    enabled: bot.qq.enabled || bot.dingtalk.enabled || bot.connections.some((connection) => connection.enabled),
  };
}

export function ModelsSection({ s, busy, apply, backgroundApply, subtab, onboarding, onOnboardingComplete, onOpenProviders }: ModelsSectionProps) {
  const t = useT();
  const autoRefreshKeyRef = useRef("");
  const autoRefreshGenerationRef = useRef(0);
  const refs = useMemo(() => allRefs(s), [s.providers]);
  const defaultRef = toRef(s.defaultModel, s);
  const plannerRef = toRef(s.plannerModel, s);
  const guardianRef = toRef(s.guardianModel, s);
  const subagentRef = toRef(s.subagentModel, s);
  const subagentOption = modelOptionFromRef(subagentRef, s);
  const subagentOverride = subagentOption?.providerView?.modelOverrides?.find(item => item.model === subagentOption.model);
  // 任务 1151：档位菜单来自后端按生效模型（显式子代理模型，否则主模型）计算的
  // wire 合法域（config.EffortMenuDomain，与 dispatch 校验同源），MiMo 词表按
  // aliasFold 身份标记折叠；行内已有独立的 auto 选项，域透传出的 auto 去重。
  // 字段缺失（旧夹具）时退回 config 声明词表链。
  const subagentLevels = Array.isArray(s.subagentEffortLevels)
    ? foldEffortMenu(s.subagentEffortLevels, Boolean(s.subagentEffortAliasFold)).filter((level) => level !== "auto")
    : subagentRef ? (subagentOverride?.supportedEfforts?.length ? subagentOverride.supportedEfforts : subagentOption?.providerView?.supportedEfforts ?? []) : [];

  const visionRef = s.visionModel === "auto" ? "auto" : toRef(s.visionModel, s);
  const plannerSelectRef = plannerRef === defaultRef ? "" : plannerRef;
  const guardianSelectRef = guardianRef === defaultRef ? "" : guardianRef;
  const [defaultProvider] = defaultRef.split("/");
  const defaultProviderView = s.providers.find((p) => p.name === defaultProvider);
  const modelIssue = !defaultProviderView
    ? t("settings.modelUnavailable", { ref: defaultRef || t("common.none") })
    : !providerIsConfigured(defaultProviderView)
      ? t("settings.modelNeedsKey", { provider: modelProviderLabel(defaultProvider, defaultProviderView, t) })
      : "";
  const agent = s.agent ?? { temperature: 0, maxSteps: 0, plannerMaxSteps: 0, maxSubagentDepth: 2, maxSubagentConcurrency: 6, maxParallelWriters: 3, systemPrompt: "", reasoningLanguage: "auto", compactRatio: 0.80 };
  const compactRatio = agent.compactRatio ?? 0.80;
  const compactRatioPercent = Math.round(compactRatio * 1000) / 10;
  const compactRatioPreset = COMPACT_RATIO_PRESETS.find(([ratio]) => Math.abs(compactRatio - ratio) < 0.0001);
  const [compactRatioDraft, setCompactRatioDraft] = useState(() => compactRatioPreset ? "" : String(compactRatioPercent));
  const [compactRatioCustomEditing, setCompactRatioCustomEditing] = useState(false);
  // tl2001: out-of-band cold-batch threshold values are refused loudly by the
  // config setter; the refusal text shows inline beside the dials (验收 3：
  // 越界显式报错不静默).
  const [coldBatchThresholdError, setColdBatchThresholdError] = useState<string | null>(null);
  const compactRatioCustomInputRef = useRef<HTMLInputElement>(null);
  const compactRatioCancelBlurRef = useRef(false);
  const compactRatioDraftPercent = Number(compactRatioDraft);
  const compactRatioDraftValid = compactRatioDraft !== ""
    && Number.isFinite(compactRatioDraftPercent)
    && compactRatioDraftPercent >= COMPACT_RATIO_MIN_PERCENT
    && compactRatioDraftPercent <= COMPACT_RATIO_MAX_PERCENT;
  const defaultModel = defaultRef.startsWith(`${defaultProvider}/`) ? defaultRef.slice(defaultProvider.length + 1) : "";
  const modelContextWindow = defaultProviderView?.modelOverrides?.find((override) => override.model === defaultModel)?.contextWindow ?? 0;
  const effectiveContextWindow = modelContextWindow > 0 ? modelContextWindow : (defaultProviderView?.contextWindow ?? 0);
  const compactTokens = effectiveContextWindow > 0 ? Math.round(effectiveContextWindow * compactRatio) : 0;
  const compactRatioImpact = compactTokens > 0
    ? t("settings.compactRatioImpactWithTokens", { percent: compactRatioPercent, tokens: compactTokens.toLocaleString() })
    : t("settings.compactRatioImpact", { percent: compactRatioPercent });
  const compactRatioOverrideHint = agent.compactRatioOverridden
    ? t("settings.compactRatioProjectOverride", { percent: Math.round((agent.effectiveCompactRatio ?? compactRatio) * 100) })
    : "";
  const subagentDepth = Number.isFinite(agent.maxSubagentDepth) && agent.maxSubagentDepth <= 1 ? 1 : 2;
  const subagentConcurrency = Number.isFinite(agent.maxSubagentConcurrency) && agent.maxSubagentConcurrency > 0
    ? Math.max(1, Math.min(32, Math.floor(agent.maxSubagentConcurrency)))
    : 6;
  const parallelWriters = Number.isFinite(agent.maxParallelWriters) && agent.maxParallelWriters > 0
    ? Math.max(1, Math.min(subagentConcurrency, Math.floor(agent.maxParallelWriters)))
    : Math.min(3, subagentConcurrency);
  const visionRefs = useMemo(() => {
    const defaultProviderName = defaultRef.split("/")[0];
    const candidates = refs.filter((ref) => {
      const [provider, ...parts] = ref.split("/");
      const model = parts.join("/");
      const view = s.providers.find((item) => item.name === provider);
      return Boolean(view && providerVisionModelsForView(view).includes(model));
    });
    return candidates.sort((a, b) => {
      const aSame = a.startsWith(`${defaultProviderName}/`);
      const bSame = b.startsWith(`${defaultProviderName}/`);
      return aSame === bSame ? a.localeCompare(b) : aSame ? -1 : 1;
    });
  }, [defaultRef, refs, s.providers]);

  useEffect(() => {
    if (!compactRatioCustomEditing) setCompactRatioDraft(compactRatioPreset ? "" : String(compactRatioPercent));
  }, [compactRatioCustomEditing, compactRatioPercent, compactRatioPreset]);

  const persistCompactRatio = async (ratio: number) => {
    return await apply(() => app.SetCompactRatio(ratio));
  };

  const focusCompactRatioCustom = () => {
    setCompactRatioCustomEditing(true);
    requestAnimationFrame(() => compactRatioCustomInputRef.current?.focus());
  };

  const selectCompactRatioPreset = async (ratio: number) => {
    // A preset click replaces the draft; do not also persist it on blur.
    if (document.activeElement === compactRatioCustomInputRef.current) {
      compactRatioCancelBlurRef.current = true;
      compactRatioCustomInputRef.current?.blur();
    }
    setCompactRatioCustomEditing(false);
    if (Math.abs(compactRatio - ratio) < 0.0001) {
      return;
    }
    await persistCompactRatio(ratio);
  };

  const commitCompactRatioDraft = async (rawValue: string) => {
    const percent = Number(rawValue);
    const valid = rawValue !== ""
      && Number.isFinite(percent)
      && percent >= COMPACT_RATIO_MIN_PERCENT
      && percent <= COMPACT_RATIO_MAX_PERCENT;
    const dirty = valid && Math.abs(percent / 100 - compactRatio) > 0.0001;
    if (!valid && rawValue !== "") return;
    if (!valid || busy) {
      setCompactRatioCustomEditing(false);
      return;
    }
    if (dirty && !await persistCompactRatio(percent / 100)) return;
    setCompactRatioCustomEditing(false);
  };

  useEffect(() => {
    const generation = ++autoRefreshGenerationRef.current;
    let cancelled = false;
    const stale = () => cancelled || autoRefreshGenerationRef.current !== generation;
    if (subtab !== "usage") return;
    const groups = providerAccessGroups(s.providers.filter((p) => p.added && !p.hidden), t);
    const candidates = groups
      .map((group) => {
        const provider = group.providers.find((p) => providerIsConfigured(p) && p.baseUrl);
        return provider ? { group, provider } : null;
      })
      .filter((item): item is { group: ProviderAccessGroup; provider: ProviderView } => Boolean(item));
    // The backend token covers provider identity, current catalog, headers,
    // and credential revision without persisting sensitive header values in
    // sessionStorage. Older payloads without the token simply skip this
    // opportunistic background refresh; manual refresh remains available.
    if (candidates.some(({ provider }) => !provider.modelCatalogFingerprint?.trim())) return;
    const refreshKey = candidates.map(({ group, provider }) => JSON.stringify([
      group.id,
      provider.modelCatalogFingerprint!.trim(),
    ])).join("|");
    if (!refreshKey || autoRefreshKeyRef.current === refreshKey) return;

    // Session-level cooldown per provider set: reopening the panel does not
    // refetch the same providers, while a changed set refreshes immediately.
    const autoRefreshStorageKey = `settings-auto-refresh-at:${refreshKey}`;
    const lastAutoRefresh = sessionStorage.getItem(autoRefreshStorageKey);
    if (lastAutoRefresh && Date.now() - Number(lastAutoRefresh) < 30_000) return;

    // Respect slow network hints; background model-list refresh can wait.
    if (shouldSkipAutoRefresh()) return;

    autoRefreshKeyRef.current = refreshKey;
    sessionStorage.setItem(autoRefreshStorageKey, String(Date.now()));

    void backgroundApply(async () => {
      // Batch-fetch models for all candidates in one round-trip.
      const providersToFetch = candidates.map((c) => c.provider).filter((p) => p.models && p.models.length > 0);
      let batchResults: Record<string, ProviderModelCapabilityView[]> = {};
      try {
        batchResults = await app.FetchAllProviderModelCatalogs(providersToFetch);
      } catch {
        // Batch failed entirely — fall back to per-provider cached calls below.
      }
      if (stale()) return;

      const updates: ProviderModelCatalogUpdate[] = [];
      for (const { provider } of candidates) {
        if (stale()) return;
        if (!provider.models || provider.models.length === 0) continue;
        try {
          const fetched = batchResults[provider.name]?.map((item) => item.model)
            ?? await cachedFetchProviderModels((p) => app.FetchProviderModels(p), provider);
          if (stale()) return;
          if (!fetched || fetched.length === 0) continue;
          const models = mergedFetchedProviderModels(provider.models, fetched, { preserveCurated: true });
          const currentDefault = providerDefaultModel(provider.default, models);
          const visionModels = provider.visionModels.filter((model) => models.includes(model));
          if (sameStringList(provider.models, models) && provider.default === currentDefault && sameStringList(provider.visionModels, visionModels)) continue;
          const expectedFingerprint = provider.modelCatalogFingerprint?.trim() ?? "";
          if (!expectedFingerprint) continue;
          updates.push({ name: provider.name, expectedFingerprint, models, default: currentDefault, visionModels });
        } catch {
          // Background discovery is opportunistic; manual refresh shows errors.
        }
      }
      if (updates.length > 0) {
        try {
          if (stale()) return;
          // Compare and apply narrow catalog updates in one transaction.
          await saveModelSettings(s, {kind: "catalogs", catalogs: updates});
        } catch {
          // Background discovery is opportunistic; explicit edits show errors.
        }
      }
    });
    return () => {
      cancelled = true;
      if (autoRefreshGenerationRef.current === generation) autoRefreshGenerationRef.current += 1;
    };
  }, [backgroundApply, s.providers, subtab, t]);

  return (
    <>
      {subtab === "usage" ? (
        <div className="model-preferences">
          <SettingsSection className="model-assignment-section" title={t("settings.models.preferences")} description={t("settings.models.preferencesApplyHint")}>
            <div className="model-assignment-head"><span>{t("settings.modelPurpose")}</span><span>{t("settings.modelUsage")}</span><span>{t("settings.modelConnection")}</span></div>
            <SettingsField className="model-assignment-row" label={<ModelSettingHelp label={t("settings.defaultModel")} text={t("providerUI.defaultModelHelp")} />}>
              <ModelPicker
                s={s}
                refs={refs}
                value={toRef(s.defaultModel, s)}
                disabled={busy}
                ariaLabel={t("settings.defaultModel")}
                onPick={(ref) => void apply(() => saveModelSettings(s, {kind: "preference", field: "default", ref: ref}))}
              />
            <span className="model-assignment-connection">{toRef(s.defaultModel, s) && toRef(s.defaultModel, s) !== "auto" ? modelOptionMeta(modelOptionFromRef(toRef(s.defaultModel, s), s)!, t) : t("settings.connectionAutomatic")}</span>
            </SettingsField>

            {/* Task 1042 (issue #62): the default model's reasoning-effort
                level. Levels come from the connection's declared
                supported_efforts (mirrors the backend's
                config.EffortCapabilityForEntry through the existing
                ProviderView.round-trip) so a custom gateway that declares a
                vocabulary is selectable here too — the exact gap the issue
                reported. A connection with no declared vocabulary collapses
                to the disabled "auto" and points at the connection settings
                that would enable it. */}
            {(() => {
              const defaultOption = modelOptionFromRef(defaultRef, s);
              const defaultOverride = defaultOption?.providerView?.modelOverrides?.find((item) => item.model === defaultOption.model);
              // tl1925 I4-1: prefer the backend EffortMenuDomain (s.defaultEffortLevels)
              // so built-in protocol-default connections stay selectable; fall back
              // to declared supportedEfforts only for legacy fixtures without the field.
              const rawDefaultEfforts = Array.isArray(s.defaultEffortLevels)
                ? s.defaultEffortLevels
                : defaultRef
                  ? (defaultOverride?.supportedEfforts?.length ? defaultOverride.supportedEfforts : defaultOption?.providerView?.supportedEfforts ?? [])
                  : [];
              const defaultFold = Boolean(s.defaultEffortAliasFold);
              const effortLevels = foldEffortMenu(rawDefaultEfforts, defaultFold).filter((level) => level !== "auto");
              const displayedDefaultEffort = s.defaultEffort
                ? foldEffortCurrent(rawDefaultEfforts, s.defaultEffort, defaultFold)
                : "";
              return (
            <SettingsField className="model-assignment-effort" label={<ModelSettingHelp label={t("settings.modelEffort")} text={t("settings.modelEffortHint")} />}>
              <SettingsSelect
                className="mem-select set-grow"
                aria-label={t("settings.modelEffort")}
                value={displayedDefaultEffort}
                disabled={busy || effortLevels.length === 0}
                onValueChange={(value) => void apply(() => saveModelSettings(s, {kind: "preference", field: "default_effort", ref: value}))}
              >
                <option value="">{t("common.auto")}</option>
                {displayedDefaultEffort && !effortLevels.includes(displayedDefaultEffort) && <option value={displayedDefaultEffort} disabled>{displayedDefaultEffort}</option>}
                {effortLevels.map((level) => (
                  <option key={level} value={level}>
                    {level}
                  </option>
                ))}
              </SettingsSelect>
              <span className="model-assignment-connection">{effortLevels.length === 0 ? t("settings.modelEffortUnsupported") : ""}</span>
            </SettingsField>
              );
            })()}

            {/* 20261027 用户拍板：偏好面只保留默认模型一行（上方 1042 形态）。
                per-model 词表声明只在「编辑模型」弹窗（1053①）；
                已存 modelEfforts 数据保留（后端照常生效），不做 UI 入口
                （1207 的逐模型行/聚合行按此整体移除）。 */}

            <SettingsField className="model-assignment-row" label={<ModelSettingHelp label={t("settings.plannerModel")} text={t("providerUI.plannerModelHelp")} />}>
              <ModelPicker
                s={s}
                refs={refs}
                value={plannerSelectRef}
                disabled={busy}
                ariaLabel={t("settings.plannerModel")}
                includeSameDefault
                onPick={(ref) => void apply(() => saveModelSettings(s, {kind: "preference", field: "planner", ref: ref}))}
              />
            <span className="model-assignment-connection">{plannerSelectRef && plannerSelectRef !== "auto" ? modelOptionMeta(modelOptionFromRef(plannerSelectRef, s)!, t) : t("settings.connectionFollowSession")}</span>
            </SettingsField>

            <SettingsField className="model-assignment-row" label={<ModelSettingHelp label={t("settings.guardianModel")} text={t("providerUI.guardianModelHelp")} />}>
              <ModelPicker
                s={s}
                refs={refs}
                value={guardianSelectRef}
                disabled={busy}
                ariaLabel={t("settings.guardianModel")}
                includeSameDefault
                onPick={(ref) => void apply(() => saveModelSettings(s, {kind: "preference", field: "guardian", ref: ref}))}
              />
            <span className="model-assignment-connection">{guardianSelectRef && guardianSelectRef !== "auto" ? modelOptionMeta(modelOptionFromRef(guardianSelectRef, s)!, t) : t("settings.connectionFollowSession")}</span>
            </SettingsField>

            <SettingsField className="model-assignment-row" label={<ModelSettingHelp label={t("settings.imageUnderstandingModel")} text={t("providerUI.visionModelHelp")} />}>
              <ModelPicker
                s={s}
                refs={visionRefs}
                value={visionRef}
                disabled={busy}
                ariaLabel={t("settings.imageUnderstandingModel")}
                emptyOptionLabel={t("common.none")}
                autoOptionLabel={t("common.auto")}
                onPick={(ref) => void apply(() => saveModelSettings(s, {kind: "preference", field: "vision", ref: ref}))}
              />
            <span className="model-assignment-connection">{visionRef && visionRef !== "auto" ? modelOptionMeta(modelOptionFromRef(visionRef, s)!, t) : (visionRef === "auto" ? t("settings.connectionAutomatic") : t("common.none"))}</span>
            </SettingsField>


            <SettingsField className="model-assignment-row" label={<ModelSettingHelp label={t("settings.webSearchModel")} text={t("providerUI.searchModelHelp")} />}>
              <div className="web-search-assignment-control">
                <ModelPicker s={s} refs={s.webSearchModels ?? []} value={s.webSearchModel || "auto"}
                  disabled={busy} ariaLabel={t("settings.webSearchModel")} autoOptionLabel={t("common.auto")}
                  onPick={(ref) => void apply(() => saveModelSettings(s, {kind: "preference", field: "search", ref: ref}))} />
                {(s.webSearchModelStatus === "invalid" || Boolean(s.webSearchModel && s.webSearchModel !== "auto" && !(s.webSearchModels ?? []).includes(s.webSearchModel))) && <p role="status" className="web-search-assignment-hint">{t("settings.webSearchModelUnavailable")} {s.webSearchModelReason}</p>}
                {s.webSearchModelOverridden && <p className="web-search-assignment-hint">{t("settings.webSearchModelOverride", { model: s.effectiveWebSearchModel ? formatModelRefFull(s.effectiveWebSearchModel) : t("common.auto") })}</p>}
                {(s.webSearchModels ?? []).length === 0 && <p className="web-search-assignment-hint">{t("settings.webSearchModelEmpty")} {onOpenProviders && <button type="button" className="btn btn--secondary btn--small" onClick={onOpenProviders}>{t("settings.webSearchModelConnections")}</button>}</p>}
              </div>
              <span className="model-assignment-connection">{!s.webSearchModel || s.webSearchModel === "auto" ? t("settings.webSearchModelAutomatic") : (() => { const provider = parseModelRef(s.webSearchModel).provider; return providerViewLabel(s.providers.find(p => p.name === provider), provider); })()}</span>
            </SettingsField>

            {/* Task 242: the fallback target — shown only while the switch is on. */}
            {Boolean(s.experimentalFallbackModel) && (
              <SettingsField className="model-assignment-row" label={<ModelSettingHelp label={t("settings.fallbackModel")} text={t("settings.fallbackModelHelp")} />}>
                <ModelPicker
                  s={s}
                  refs={refs}
                  value={s.fallbackModel || ""}
                  disabled={busy}
                  ariaLabel={t("settings.fallbackModel")}
                  autoOptionLabel={t("settings.fallbackModel.none")}
                  onPick={(ref) => void apply(async () => { await app.SetFallbackModel(ref); })}
                />
              </SettingsField>
            )}

            {/* 任务 707/tl2002: the cold-compaction target — 恒显 (the lab
                switch is retired; 常驻化). An empty pick keeps compaction on
                the conversation model; a picked model serves only miss-shaped
                summary requests (cold-batch compaction), never the hot lane. */}
            <SettingsField className="model-assignment-row" label={<ModelSettingHelp label={t("settings.compactModelPreference")} text={t("settings.compactModelPreferenceHelp")} />}>
              <ModelPicker
                s={s}
                refs={refs}
                value={s.compactModel || ""}
                disabled={busy}
                ariaLabel={t("settings.compactModelPreference")}
                autoOptionLabel={t("settings.compactModelPreference.none")}
                onPick={(ref) => void apply(async () => { await app.SetCompactModel(ref); })}
              />
            </SettingsField>

            {/* tl2001×tl2002 合并随件: the cold-batch thresholds ride under
                the compaction model row as an advanced fold (same <details>
                shape as the subagent advanced fold above). tl2036 R4: the
                fold is ALWAYS visible — the batch no longer refuses without
                a cold compaction model (it falls back to the conversation
                model), so the dials govern that fallback batch too and
                hiding them without an armed model orphaned a real knob.
                Defaults shown are the effective values (144h / 400 KiB). */}
            <details className="settings-subagent-advanced">
                <summary>{t("settings.coldBatchAdvanced")}</summary>
                <SettingsField label={t("settings.coldBatchIdleHours")} hint={t("settings.coldBatchIdleHoursHint")}>
                  <input
                    className="mem-input"
                    type="number"
                    min={1}
                    max={720}
                    value={s.coldBatchCompactIdleHours ?? 144}
                    disabled={busy}
                    onChange={(e) => {
                      const n = Math.round(Number(e.target.value));
                      if (!Number.isFinite(n)) return;
                      void apply(async () => {
                        try {
                          setColdBatchThresholdError(null);
                          await app.SetColdBatchCompactIdleHours(n);
                        } catch (err) {
                          // Out-of-band values are refused loudly by the
                          // config setter; surface the refusal instead of
                          // swallowing it (验收 3：越界显式报错不静默).
                          setColdBatchThresholdError(String(err));
                          throw err;
                        }
                      });
                    }}
                  />
                </SettingsField>
                <SettingsField label={t("settings.coldBatchMinKB")} hint={t("settings.coldBatchMinKBHint")}>
                  <input
                    className="mem-input"
                    type="number"
                    min={1}
                    value={Math.round((s.coldBatchCompactMinBytes ?? 409600) / 1024)}
                    disabled={busy}
                    onChange={(e) => {
                      const kb = Math.round(Number(e.target.value));
                      if (!Number.isFinite(kb)) return;
                      void apply(async () => {
                        try {
                          setColdBatchThresholdError(null);
                          await app.SetColdBatchCompactMinBytes(kb * 1024);
                        } catch (err) {
                          setColdBatchThresholdError(String(err));
                          throw err;
                        }
                      });
                    }}
                  />
                </SettingsField>
                {coldBatchThresholdError && <p role="status" className="web-search-assignment-hint">{coldBatchThresholdError}</p>}
              </details>

            <SettingsField className="model-assignment-row" label={<ModelSettingHelp label={t("settings.subagentModel")} text={t("providerUI.subagentModelHelp")} />}>
              <ModelPicker
                s={s}
                refs={refs}
                value={subagentRef}
                disabled={busy}
                ariaLabel={t("settings.subagentModel")}
                emptyOptionLabel={t("settings.subagentModelDefault")}
                emptyOptionHint={t("settings.subagentModelFollowHint")}
                onPick={(ref) => void apply(() => saveModelSettings(s, {kind: "preference", field: "subagent", ref: ref}))}
              />
            <span className="model-assignment-connection">{subagentRef && subagentRef !== "auto" ? modelOptionMeta(modelOptionFromRef(subagentRef, s)!, t) : t("settings.connectionFollowParent")}</span>
            </SettingsField>

            <SettingsField className="model-assignment-effort" label={<ModelSettingHelp label={t("settings.subagentReasoning")} text={t("providerUI.subagentEffortHelp")} />}>
              {(() => {
                const displayedSubagentEffort = s.subagentEffort
                  ? foldEffortCurrent(s.subagentEffortLevels ?? [], s.subagentEffort, Boolean(s.subagentEffortAliasFold))
                  : "";
                return (
              <SettingsSelect
                className="mem-select set-grow"
                aria-label={t("settings.subagentReasoning")}
                value={displayedSubagentEffort}
                disabled={busy}
                onValueChange={(value) => void apply(() => saveModelSettings(s, {kind: "preference", field: "subagent_effort", ref: value}))}
              >
                <option value="">{t("settings.subagentEffortDefault")}</option>
                {displayedSubagentEffort && !subagentLevels.includes(displayedSubagentEffort) && <option value={displayedSubagentEffort} disabled>{displayedSubagentEffort}</option>}
                {subagentLevels.map((level) => (
                  <option key={level} value={level}>
                    {level}
                  </option>
                ))}
              </SettingsSelect>
                );
              })()}
              {/* 任务 1151：后端判定已保存档位会被 dispatch 丢弃时给出解释；
                  仍以 disabled 项保留原值——换回支持的模型会自动恢复生效。 */}
              {s.subagentEffort && s.subagentEffortApplies === false && (
                <p role="status" className="web-search-assignment-hint">{t("settings.subagentEffortUnsupported", { level: s.subagentEffort })}</p>
              )}
            </SettingsField>

            <details className="settings-subagent-advanced"><summary>{t("settings.subagentAdvanced")}</summary>
            <SettingsField label={t("settings.subagentDepth")} hint={t("settings.subagentDepthHint")}>
              <SettingsOptions className="provider-add-segmented" role="group" aria-label={t("settings.subagentDepth")}>
                {[1, 2].map((depth) => (
                  <button
                    key={depth}
                    type="button"
                    className={subagentDepth === depth ? "provider-add-segmented__item provider-add-segmented__item--active" : "provider-add-segmented__item"}
                    disabled={busy}
                    aria-pressed={subagentDepth === depth}
                    onClick={() => void apply(() => saveModelSettings(s, {kind: "preference", field: "depth", number: depth}))}
                  >
                    {depth === 1 ? t("settings.subagentDepthOne") : t("settings.subagentDepthTwo")}
                  </button>
                ))}
              </SettingsOptions>
            </SettingsField>

            <SettingsField label={t("settings.subagentConcurrency")} hint={t("settings.subagentConcurrencyHint")}>
              <input
                className="mem-input"
                type="number"
                min={1}
                max={32}
                value={subagentConcurrency}
                disabled={busy}
                onChange={(e) => {
                  const n = Number(e.target.value);
                  if (!Number.isFinite(n)) return;
                  void apply(() => saveModelSettings(s, {kind: "preference", field: "concurrency", number: n}));
                }}
              />
            </SettingsField>

            <SettingsField label={t("settings.parallelWriters")} hint={t("settings.parallelWritersHint")}>
              <input
                className="mem-input"
                type="number"
                min={1}
                max={subagentConcurrency}
                value={parallelWriters}
                disabled={busy}
                onChange={(e) => {
                  const n = Number(e.target.value);
                  if (!Number.isFinite(n)) return;
                  void apply(() => saveModelSettings(s, {kind: "preference", field: "writers", number: n}));
                }}
              />
            </SettingsField>

            {modelIssue && <div className="provider-fetch-banner provider-fetch-banner--warn">{modelIssue}</div>}
          </details>
          </SettingsSection>
          <SettingsSection className="model-runtime-preferences" title={t("settings.runtimePreferences")}>
            <SettingsField label={t("settings.reasoningLanguage")} hint={t("settings.reasoningLanguageHint")}>
              <SettingsOptions layout="field" className="set-seg" role="radiogroup" aria-label={t("settings.reasoningLanguage")}>
                {(["auto", "zh", "en"] as const).map((lang) => (
                  <button
                    key={lang}
                    type="button"
                    role="radio"
                    aria-checked={agent.reasoningLanguage === lang}
                    className={`set-seg__btn${agent.reasoningLanguage === lang ? " set-seg__btn--on" : ""}`}
                    disabled={busy}
                    onClick={() => void apply(() => app.SetReasoningLanguage(lang))}
                  >
                    {t(`settings.reasoningLanguage.${lang}`)}
                  </button>
                ))}
              </SettingsOptions>
            </SettingsField>
            <SettingsField label={t("settings.compactRatio")} hint={t("settings.compactRatioHint")} stacked>
              <div className="compact-ratio-controls">
                <fieldset className="compact-ratio-choice-list">
                  <legend className="sr-only">{t("settings.compactRatio")}</legend>
                  {COMPACT_RATIO_PRESETS.map(([ratio, labelKey, effectKey]) => {
                    const selected = Math.abs(compactRatio - ratio) < 0.0001;
                    const active = selected;
                    const [percent, name] = t(labelKey).split(" · ");
                    return (
                      <div key={ratio} className="compact-ratio-choice" data-selected={active || undefined}>
                        <label className="compact-ratio-choice__row"
                          onPointerDown={(event) => {
                            if (event.button === 0 && document.activeElement === compactRatioCustomInputRef.current) event.preventDefault();
                          }}
                          onMouseDown={(event) => {
                            // Keep focus until click so blur cannot disable the intended preset.
                            if (event.button === 0 && document.activeElement === compactRatioCustomInputRef.current) event.preventDefault();
                          }}
                          onClick={() => {
                            if (selected && !busy) void selectCompactRatioPreset(ratio);
                          }}
                        >
                          <input
                            type="radio"
                            name="settings-compact-ratio"
                            value={ratio}
                            checked={active}
                            disabled={busy}
                            aria-label={t(labelKey)}
                            onChange={() => void selectCompactRatioPreset(ratio)}
                          />
                          <span className="compact-ratio-choice__name">{name}</span>
                          <span className="compact-ratio-choice__percent">{percent}</span>
                          <span className="compact-ratio-choice__effect">— {t(effectKey)}</span>
                          {Math.abs(ratio - 0.8) < 0.0001 && <span className="compact-ratio-choice__badge">{t("settings.recommended")}</span>}
                        </label>
                      </div>
                    );
                  })}
                  <div className="compact-ratio-choice" data-selected={!compactRatioPreset || undefined}>
                    <div className="compact-ratio-choice__row compact-ratio-choice__row--custom">
                      <input
                        id="settings-compact-ratio-custom-choice"
                        type="radio"
                        name="settings-compact-ratio"
                        value="custom"
                        checked={!compactRatioPreset}
                        disabled={busy}
                        aria-label={t("settings.compactRatioCustomOption")}
                        onChange={focusCompactRatioCustom}
                      />
                      <label className="compact-ratio-choice__name" htmlFor="settings-compact-ratio-custom-choice">
                        {t("settings.typography.customized")}
                      </label>
                      <label className="compact-ratio-choice__inline-input" htmlFor="settings-compact-ratio-custom">
                        <input
                          ref={compactRatioCustomInputRef}
                          id="settings-compact-ratio-custom"
                          type="number"
                          min={COMPACT_RATIO_MIN_PERCENT}
                          max={COMPACT_RATIO_MAX_PERCENT}
                          step={0.1}
                          inputMode="decimal"
                          value={compactRatioDraft}
                          placeholder={t("settings.compactRatioCustomPlaceholder")}
                          disabled={busy}
                          aria-label={t("settings.compactRatioCustomAria")}
                          aria-invalid={compactRatioDraft !== "" && !compactRatioDraftValid}
                          onFocus={() => setCompactRatioCustomEditing(true)}
                          onInput={(event) => setCompactRatioDraft(event.currentTarget.value)}
                          onBlur={(event) => {
                            if (compactRatioCancelBlurRef.current) {
                              compactRatioCancelBlurRef.current = false;
                              return;
                            }
                            void commitCompactRatioDraft(event.currentTarget.value);
                          }}
                          onKeyDown={(event) => {
                            if (event.key === "Enter") {
                              event.preventDefault();
                              event.currentTarget.blur();
                            }
                            if (event.key === "Escape") {
                              event.preventDefault();
                              compactRatioCancelBlurRef.current = true;
                              setCompactRatioDraft(compactRatioPreset ? "" : String(compactRatioPercent));
                              setCompactRatioCustomEditing(false);
                              event.currentTarget.blur();
                            }
                          }}
                        />
                        <span aria-hidden="true">%</span>
                      </label>
                    </div>
                  </div>
                </fieldset>
                <div className="compact-ratio-impact">{compactRatioImpact}</div>
              </div>
            </SettingsField>
            {compactRatioOverrideHint && <div className="provider-fetch-banner provider-fetch-banner--warn">{compactRatioOverrideHint}</div>}
          </SettingsSection>
        </div>
      ) : null}
      <div className="model-access-page" hidden={subtab !== "access"}>
        <ProvidersSection s={s} busy={busy} apply={apply} onboarding={onboarding} onOnboardingComplete={onOnboardingComplete} />
      </div>
      {subtab === "stats" && (
        <Suspense fallback={<div className="empty">{t("settings.loading")}</div>}>
          <UsageStatsPanel />
        </Suspense>
      )}
    </>
  );
}

type ModelPickerOption = {
  ref: string;
  provider: string;
  model: string;
  providerView?: ProviderView;
};

export function ModelPicker({
  s,
  refs,
  value,
  disabled,
  includeSameDefault = false,
  ariaLabel,
  emptyOptionLabel,
  emptyOptionHint,
  autoOptionLabel,
  autoOptionHint,
  onPick,
}: {
  s: SettingsView;
  refs: string[];
  value: string;
  disabled: boolean;
  includeSameDefault?: boolean;
  ariaLabel?: string;
  emptyOptionLabel?: string;
  emptyOptionHint?: string;
  autoOptionLabel?: string;
  autoOptionHint?: string;
  onPick: (ref: string) => void;
}) {
  const t = useT();
  const emptyLabel = includeSameDefault ? t("settings.plannerNone") : emptyOptionLabel;
  const emptyHint = includeSameDefault ? t("settings.plannerNoneHint") : emptyOptionHint;
  const emptyMeta = includeSameDefault ? t("settings.plannerNoneHintShort") : emptyOptionHint;
  const autoLabel = autoOptionLabel;
  const autoHint = autoOptionHint;
  const selected = refs.includes(value) ? modelOptionFromRef(value, s) : null;
  const groups = useMemo(() => {
    const providerOrder: string[] = [];
    const providerSeen = new Set<string>();
    for (const p of s.providers) {
      if (p.hidden) continue;
      const id = p.name;
      if (!providerSeen.has(id)) {
        providerOrder.push(id);
        providerSeen.add(id);
      }
    }
    const options = refs
      .map((ref) => modelOptionFromRef(ref, s))
      .filter((opt): opt is ModelPickerOption => Boolean(opt));
    for (const opt of options) {
      const groupID = modelOptionGroupID(opt);
      if (!providerSeen.has(groupID)) {
        providerOrder.push(groupID);
        providerSeen.add(groupID);
      }
    }
    return providerOrder
      .map((groupID) => {
        const providerViews = s.providers.filter((p) => p.name === groupID);
        const firstProvider = providerViews[0];
        return {
          groupID,
          label: firstProvider ? providerDisplayLabel(firstProvider) : providerDefaultLabel(groupID),
          keySet: providerViews.some((p) => p.keySet),
          requiresKey: providerViews.every((p) => providerRequiresKey(p)),
          options: uniqueModelOptions(options.filter((opt) => modelOptionGroupID(opt) === groupID)),
        };
      })
      .filter((group) => group.options.length > 0);
  }, [refs, s, t]);

  const pickerCatalog = useMemo(
    () => groups.flatMap((group) => group.options.map((opt) => ({
      ref: opt.ref,
      provider: opt.provider,
      providerLabel: group.label,
      model: opt.model,
    }))),
    [groups],
  );
  const selectedLabel = value === "auto" && autoLabel
    ? autoLabel
    : value === "" && emptyLabel
    ? emptyLabel
    : selected
    ? formatModelCompactTrigger(selected.ref, { catalog: pickerCatalog })
    : value
    ? formatModelCompactTrigger(value, { catalog: pickerCatalog })
    : t("common.none");
  const selectedMeta = value === "auto" && autoLabel
    ? autoHint || ""
    : value === "" && emptyLabel
    ? emptyMeta || ""
    : selected
    ? modelOptionMeta(selected, t)
    : t("settings.noModelsConfigured");

  return (
    <div className="settings-model-picker">
      <SettingsSelect
        value={value}
        selectedLabel={selectedLabel}
        title={selectedMeta || undefined}
        disabled={disabled || (!emptyLabel && !autoLabel && refs.length === 0)}
        aria-label={ariaLabel}
        searchPlaceholder={t("settings.searchModels")}
        emptyLabel={t("settings.noMatchingModels")}
        onValueChange={onPick}
        options={[
          ...(emptyLabel ? [{ value: "", label: emptyLabel, hint: emptyHint }] : []),
          ...(autoLabel ? [{ value: "auto", label: autoLabel, hint: autoHint }] : []),
          ...groups.flatMap(group => group.options.map(opt => {
            const displayLabel = formatModelNameOnly(opt.ref);
            return {
              value: opt.ref,
              label: displayLabel,
              group: group.groupID,
              groupLabel: group.requiresKey && !group.keySet ? `${group.label} · ${t("settings.noKey")}` : group.label,
              searchText: `${opt.ref} ${displayLabel} ${modelProviderLabel(opt.provider, opt.providerView, t)}`,
            };
          })),
        ]}
      />
    </div>
  );
}

function modelOptionFromRef(ref: string, s: SettingsView): ModelPickerOption | null {
  if (!ref) return null;
  const { provider, model } = parseModelRef(ref);
  return {
    ref,
    provider,
    model: model || ref,
    providerView: s.providers.find((p) => p.name === provider),
  };
}

function modelOptionMeta(option: ModelPickerOption, t: ReturnType<typeof useT>): string {
  const key = option.providerView ? providerKeyStatusLabel(option.providerView, t) : t("settings.noKey");
  return `${providerViewLabel(option.providerView, option.provider)}${option.providerView && providerRequiresKey(option.providerView) && !option.providerView.keySet ? ` · ${key}` : ""}`;
}

function providerKeyStatusLabel(provider: { keySet: boolean; requiresKey?: boolean; apiKeyEnv?: string }, t: ReturnType<typeof useT>): string {
  if (!providerRequiresKey(provider)) return t("settings.noKeyRequired");
  return provider.keySet ? t("settings.keySet") : t("settings.noKey");
}

function modelProviderLabel(provider: string, providerView: ProviderView | undefined, _t: ReturnType<typeof useT>): string {
  return providerViewLabel(providerView, provider);
}

function modelOptionGroupID(option: ModelPickerOption): string {
  return option.provider;
}

function uniqueModelOptions(options: ModelPickerOption[]): ModelPickerOption[] {
  const indexByModel = new Map<string, number>();
  const out: ModelPickerOption[] = [];
  for (const option of options) {
    const existingIndex = indexByModel.get(option.model);
    if (existingIndex !== undefined) {
      const existing = out[existingIndex];
      if (!existing?.providerView?.webSearch && option.providerView?.webSearch) {
        out[existingIndex] = option;
      }
      continue;
    }
    indexByModel.set(option.model, out.length);
    out.push(option);
  }
  return out;
}

function sameStringList(a: string[], b: string[]): boolean {
  if (a.length !== b.length) return false;
  return a.every((value, i) => value === b[i]);
}

function providerModelDraftIdentity(provider: ProviderView): string {
  return JSON.stringify([providerDiscoveryIdentity(provider), provider.models, provider.modelOverrides, provider.visionModels, provider.visionModelsConfigured]);
}

function proxyModeLabel(mode: ProxyMode, t: ReturnType<typeof useT>): string {
  switch (mode) {
    case "auto":
      return t("settings.proxyMode.auto");
    case "custom":
      return t("settings.proxyMode.custom");
    case "off":
      return t("settings.proxyMode.off");
  }
}

export function ProvidersSection({ s, busy, apply, onboarding, onOnboardingComplete }: SectionProps & { onboarding?: boolean; onOnboardingComplete?: () => void }) {
  const t = useT();
  const existingConnection = s.providers.find(p => p.added);
  const [editing, setEditing] = useState<string | null>(() => onboarding ? existingConnection?.name ?? null : null);
  const [adding, setAdding] = useState<AddProviderMode>(() => onboarding && !existingConnection ? "official" : null);
  const [revealedProvider, setRevealedProvider] = useState<string | null>(() => onboarding ? existingConnection?.name ?? null : null);
  const readyConnection = s.providers.find(p => p.added && providerIsConfigured(p) && p.models.length > 0);
  const startUsing = async () => {
    if (!readyConnection) return;
    const model = providerDefaultModel(readyConnection.default, readyConnection.models);
    if (await apply(() => saveModelSettings(s, {kind: "preference", field: "default", ref: `${readyConnection.name}/${model}`}))) onOnboardingComplete?.();
  };
  const [fetchingProviders, setFetchingProviders] = useState<Set<string>>(() => new Set());
  const fetchGate = useMemo(createLatestRequestGate, []);
  const [fetchResults, setFetchResults] = useState<Record<string, ProviderFetchResult>>({});
  const [modelDrafts, setModelDrafts] = useState<Record<string, ProviderModelDraft>>({});
  // tl1654r2: bumped when an automatic fetch commits a catalog replacement.
  // The expanded detail editor snapshots the provider's models at mount; this
  // revision rides the editor key so a committed catalog swap remounts the
  // editor from the fresh provider view instead of editing against the stale
  // pre-install snapshot (and later saving it back over the live catalog).
  const [catalogRevision, setCatalogRevision] = useState(0);
  const visibleProviders = useMemo(() => s.providers
    .filter((p) => (p.added || p.name === revealedProvider))
    // Task 279: disabled (hidden) providers stay listed — they carry the
    // enable/disable switch — but sort to the bottom of the list.
    .sort((a, b) => Number(Boolean(a.hidden)) - Number(Boolean(b.hidden))), [s.providers, revealedProvider]);
  const groups = useMemo(() => visibleProviders.map(p => ({...providerAccessGroups([p], t)[0], id: `connection:${p.name}`, label: providerDisplayLabel(p)})), [visibleProviders, t]);

  useEffect(() => {
    if (revealedProvider && !s.providers.some((p) => p.name === revealedProvider)) {
      setRevealedProvider(null);
      if (editing === revealedProvider) setEditing(null);
    }
  }, [editing, revealedProvider, s.providers]);

  const setGroupFetchResult = (groupID: string, result: ProviderFetchResult | null) => {
    setFetchResults((prev) => {
      const next = { ...prev };
      if (result) next[groupID] = result;
      else delete next[groupID];
      return next;
    });
  };

  const setGroupModelDraft = (groupID: string, draft: ProviderModelDraft | null) => {
    setModelDrafts((prev) => {
      const next = { ...prev };
      if (draft) next[groupID] = draft;
      else delete next[groupID];
      return next;
    });
  };

  const beginGroupFetch = (groupID: string): number => {
    const generation = fetchGate.begin(groupID);
    setFetchingProviders((current) => {
      if (current.has(groupID)) return current;
      const next = new Set(current);
      next.add(groupID);
      return next;
    });
    return generation;
  };

  const groupFetchIsCurrent = (groupID: string, generation: number): boolean => (
    fetchGate.isCurrent(groupID, generation)
  );

  const finishGroupFetch = (groupID: string, generation: number) => {
    if (!groupFetchIsCurrent(groupID, generation)) return;
    setFetchingProviders((current) => {
      if (!current.has(groupID)) return current;
      const next = new Set(current);
      next.delete(groupID);
      return next;
    });
  };

  const cancelGroupFetch = (groupID: string) => {
    fetchGate.cancel(groupID);
    setFetchingProviders((current) => {
      if (!current.has(groupID)) return current;
      const next = new Set(current);
      next.delete(groupID);
      return next;
    });
  };

  const modelDraftForFetch = (p: ProviderView, fetched: string[], capabilities: ProviderModelCapabilityView[] = [], previous?: ProviderModelDraft): ProviderModelDraft => {
    // Always union the provider's current models into the candidate set: a
    // model hand-added via the edit form after the last fetch must stay
    // visible (and selected) instead of being dropped by the stale draft.
    const candidates = providerModelCandidates([...(previous?.candidates ?? []), ...p.models], fetched);
    const base = previous?.selected ?? mergedFetchedProviderModels(p.models, fetched, { preserveCurated: true });
    const reconciled = reconcileManualModels({ candidates, selected: base }, p.models);
    const configuredVision = providerVisionModelsForView(p, reconciled.candidates);
    return {
      highSpeedModels: previous?.highSpeedModels ?? [],
      providerName: p.name,
      baseURL: p.baseUrl,
      providerIdentity: providerModelDraftIdentity(p),
      candidates: reconciled.candidates,
      selected: reconciled.candidates.filter((model) => reconciled.selected.includes(model)),
      visionModels: configuredVision,
      visionModelsConfigured: p.visionModelsConfigured,
      modelCapabilities: capabilities,
    };
  };

  const updateModelDraftSelection = (groupID: string, nextSelected: (draft: ProviderModelDraft) => string[]) => {
    setModelDrafts((prev) => {
      const draft = prev[groupID];
      if (!draft) return prev;
      const selectedSet = new Set(nextSelected(draft));
      return {
        ...prev,
        [groupID]: {
          ...draft,
          selected: draft.candidates.filter((model) => selectedSet.has(model)),
        },
      };
    });
  };



  const refreshModels = async (groupID: string, label: string, p: ProviderView) => {
    const generation = beginGroupFetch(groupID);
    setGroupFetchResult(groupID, null);
    setGroupModelDraft(groupID, null);
    try {
      let fetched: string[];
      let fetchedCapabilities: ProviderModelCapabilityView[] = [];
      try {
        fetchedCapabilities = await cachedFetchProviderModelCatalog((provider) => app.FetchProviderModelCatalog(provider), p, true);
        fetched = fetchedCapabilities.map((item) => item.model);
      } catch (e) {
        if (!groupFetchIsCurrent(groupID, generation)) return;
        setGroupFetchResult(groupID, {
          kind: "warn",
          text: t("settings.fetchModelsFailedForProvider", { provider: label, err: String((e as Error)?.message ?? e) }),
        });
        return;
      }
      if (!groupFetchIsCurrent(groupID, generation)) return;
      if (fetched.length === 0) {
        setGroupFetchResult(groupID, {
          kind: "warn",
          text: t("settings.fetchModelsEmptyForProvider", { provider: label }),
        });
        return;
      }
      const draft = modelDraftForFetch(p, fetched, fetchedCapabilities);
      startTransition(() => {
        setGroupModelDraft(groupID, draft);
        setGroupFetchResult(groupID, {
          kind: "ok",
          text: t("settings.fetchModelsReadyForProvider", { provider: label, n: draft.candidates.length }),
        });
      });
    } finally {
      finishGroupFetch(groupID, generation);
    }
  };

  // tl1654: a preset/official install ships the curated static model list as a
  // fallback only. Right after the install save lands, fetch the endpoint's
  // live /models list once: on success the fallback is replaced through the
  // narrow catalogs update so model pickers show real models, on failure the
  // fallback stays and the readable error (auth/network/unsupported classified)
  // points at manual model-ID entry.
  const autoFetchInstalledProvider = async (p: ProviderView) => {
    const groupID = `connection:${p.name}`;
    const generation = beginGroupFetch(groupID);
    setGroupFetchResult(groupID, null);
    try {
      let fetchedCapabilities: ProviderModelCapabilityView[] = [];
      try {
        fetchedCapabilities = await cachedFetchProviderModelCatalog((provider) => app.FetchProviderModelCatalog(provider), p, true);
      } catch (e) {
        if (!groupFetchIsCurrent(groupID, generation)) return;
        setGroupFetchResult(groupID, {
          kind: "warn",
          text: `${providerModelFetchFallbackMessage(e, t)} ${t("settings.fetchModelsManualInputHint")}`,
        });
        return;
      }
      if (!groupFetchIsCurrent(groupID, generation)) return;
      const draft = installedProviderCatalogDraft(p, fetchedCapabilities.map((item) => item.model));
      if (!draft) {
        setGroupFetchResult(groupID, {
          kind: "warn",
          text: `${t("settings.fetchModelsEmptyForProvider", { provider: p.name })} ${t("settings.fetchModelsManualInputHint")}`,
        });
        return;
      }
      const expectedFingerprint = p.modelCatalogFingerprint?.trim() ?? "";
      if (!expectedFingerprint) return;
      await apply(() => saveModelSettings(s, { kind: "catalogs", catalogs: [{ name: p.name, expectedFingerprint, models: draft.models, default: draft.default, visionModels: draft.visionModels }] }));
      // tl1654r2: the catalog write above already triggers one settings
      // re-read inside apply, but that re-read's setState can be dropped when
      // a concurrent reload (mount prefetch/hydrate) wins the load-sequence
      // race or its own read fails — the write commits while the panel keeps
      // showing the pre-install model list ("picker updates, list does not").
      // Queue one no-op apply as a dedicated read-back: it enters the same
      // serialized queue last, so its reload carries the freshest load
      // sequence and lands the committed catalog on screen before the success
      // banner claims the update. Idempotent read only — no second write.
      await apply(async () => null);
      if (!groupFetchIsCurrent(groupID, generation)) return;
      // The committed list replaced the provider's models behind any open
      // editor: the expanded detail editor snapshots models at mount, so
      // bumping the catalog revision remounts it from the fresh provider view
      // — the list and its selection follow the committed catalog without a
      // page reopen, and a subsequent editor save can no longer write the
      // stale pre-install snapshot back over the live catalog.
      setCatalogRevision((n) => n + 1);
      setGroupFetchResult(groupID, {
        kind: "ok",
        text: t("settings.fetchModelsUpdatedForProvider", { provider: p.name, n: draft.models.length }),
      });
    } catch (e) {
      if (groupFetchIsCurrent(groupID, generation)) {
        setGroupFetchResult(groupID, {
          kind: "warn",
          text: `${providerModelFetchFallbackMessage(e, t)} ${t("settings.fetchModelsManualInputHint")}`,
        });
      }
    } finally {
      finishGroupFetch(groupID, generation);
    }
  };

  // The install flows mint provider names on the backend (random suffix), so
  // the caller snapshots the pre-save names and this effect resolves the
  // committed additions once the post-save provider state has landed.
  const [autoFetchPlan, setAutoFetchPlan] = useState<{ knownNames: Set<string>; replace: boolean } | null>(null);
  const providersRef = useRef(s.providers);
  providersRef.current = s.providers;
  useEffect(() => {
    if (!autoFetchPlan) return;
    setAutoFetchPlan(null);
    const label = (p: ProviderView) => providerDisplayLabel(p);
    for (const provider of newlyAddedProviders(providersRef.current, autoFetchPlan.knownNames)) {
      void (autoFetchPlan.replace
        ? autoFetchInstalledProvider(provider)
        : refreshModels(`connection:${provider.name}`, label(provider), provider));
    }
  }, [autoFetchPlan, refreshModels, s.providers]);

  const saveProviderKey = async (group: ProviderAccessGroup, apiKeyEnv: string, value: string) => {
    if (!apiKeyEnv) return;
    cancelGroupFetch(group.id);
    setGroupFetchResult(group.id, null);
    setGroupModelDraft(group.id, null);
    const saved = await apply(async () => {
      const warning = await saveModelSettings(s, {kind: "credential", names: group.providers.filter(p => p.apiKeyEnv === apiKeyEnv).map(p => p.name), key: value});
      invalidateProviderCacheByAPIKeyEnv(apiKeyEnv);
      return warning;
    });
    if (!saved) throw new Error(t("settings.models.keySaveFailed"));
  };

  const clearProviderKey = async (group: ProviderAccessGroup, apiKeyEnv: string) => {
    if (!apiKeyEnv) return;
    cancelGroupFetch(group.id);
    await apply(async () => {
      await saveModelSettings(s, {kind: "credential", names: group.providers.filter(p => p.apiKeyEnv === apiKeyEnv).map(p => p.name), key: ""});
      invalidateProviderCacheByAPIKeyEnv(apiKeyEnv);
    });
  };

  const saveProvider = async (provider: ProviderView, key: string, create = false) => {
    if (create || !s.providers.some(p => p.name === provider.name)) {
      const id = crypto.randomUUID().replaceAll("-", "");
      provider = {...provider, displayName: provider.displayName || provider.name, name: `${provider.name}-${id}`, apiKeyEnv: `REASONIX_CONNECTION_${id.toUpperCase()}_KEY`};
    }
    if (key) {
      provider = {...provider, apiKeyEnv: `REASONIX_CONNECTION_${crypto.randomUUID().replaceAll("-", "").toUpperCase()}_KEY`};
      const warning = await saveModelSettings(s, {kind: "provider_save", provider, key});
      invalidateProviderCacheByAPIKeyEnv(provider.apiKeyEnv);
      return warning;
    }
    return saveModelSettings(s, {kind: "provider_save", provider});
  };

  const saveModelDraft = async (group: ProviderAccessGroup) => {
    const draft = modelDrafts[group.id];
    const provider = draft ? group.providers.find((p) => p.name === draft.providerName) : null;
    // Safety net: models hand-added after this draft was taken are absent from
    // draft.candidates; saving the draft must never erase them.
    const manual = provider && draft ? provider.models.filter((model) => !draft.candidates.includes(model)) : [];
    const models = uniqueStrings([...(draft?.selected ?? []), ...manual]);
    if (!draft || !provider || models.length === 0 || (draft.providerIdentity && draft.providerIdentity !== providerModelDraftIdentity(provider))) return;
    let saved = false;
    await apply(async () => {
      const result = await saveModelSettings(s, {kind: "provider_save", provider: {
        ...provider,
        models,
        // Vision capability is derived from model metadata. Keep legacy
        // fields untouched so old configurations remain readable.
        default: providerDefaultModel(provider.default, models),
      }});
      saved = true;
      return result;
    });
    if (!saved) return;
    setGroupModelDraft(group.id, null);
    setGroupFetchResult(group.id, {
      kind: "ok",
      text: t("settings.enabledModelsSavedForProvider", { provider: group.label, n: models.length }),
    });
  };

  return (
    <SettingsSection
      title={t("settings.providerAccess")}
      description={t("settings.providerAccessHint")}
      actions={
        <button className="btn btn--secondary btn--small" disabled={busy || adding !== null} onClick={() => setAdding("official")}>
          {t("settings.addProvider")}
        </button>
      }
    >
      {onboarding && <div id="provider-onboarding" className="banner banner--actionable" role="status">
        <span className="banner__msg">{t(readyConnection ? "onboarding.connectionReady" : existingConnection ? "onboarding.repairConnection" : "onboarding.addConnection")}</span>
        {readyConnection && <button type="button" className="btn btn--primary" disabled={busy} onClick={() => void startUsing()}>{t("onboarding.startUsing")}</button>}
      </div>}
      <div className="provider-access-grid">
        {groups.length === 0 && adding === null && (
          <div className="provider-empty">
            <strong>{t("settings.providerAccessEmptyTitle")}</strong>
            <span>{t("settings.providerAccessEmptyHint")}</span>
            <div className="provider-empty__actions">
              <button type="button" className="btn btn--secondary btn--small" disabled={busy} onClick={() => setAdding("official")}>
                {t("settings.addProvider.officialChoice")}
              </button>
              <button type="button" className="btn btn--secondary btn--small" disabled={busy} onClick={() => setAdding("custom")}>
                {t("settings.addProvider.customChoice")}
              </button>
            </div>
          </div>
        )}
        {adding !== null && (
          <AddProviderPanel
            mode={adding}
            kinds={s.providerKinds}
            officialProviders={s.officialProviders}
            providerPresets={s.providerPresets}
            highSpeedSwitchOn={Boolean(s.experimentalHighSpeedModel)}
            busy={busy}
            onMode={setAdding}
            onCancel={() => onboarding ? onOnboardingComplete?.() : setAdding(null)}
            onAddOfficial={(kind, key, baseURL, format) => {
              const knownNames = new Set(providersRef.current.map((p) => p.name));
              return apply(() => saveModelSettings(s, {kind: "connection_add", name: s.providers.find(p => officialProviderKind(p) === kind)?.name ?? "deepseek-flash", key, baseURL, protocol: format})).then(saved => {
                if (saved) { setAdding(null); setAutoFetchPlan({ knownNames, replace: true }); }
              });
            }}
            onAddPreset={(id, key, baseURL, format) => {
              const knownNames = new Set(providersRef.current.map((p) => p.name));
              return apply(() => saveModelSettings(s, {kind: "connection_add", presetId: id, key, baseURL, protocol: format})).then(saved => {
                if (saved) { setAdding(null); setAutoFetchPlan({ knownNames, replace: true }); }
              });
            }}
            onViewPresetConflict={(providerName) => {
              setRevealedProvider(providerName);
              setEditing(providerName);
              setAdding(null);
            }}
            onResetPreset={(id) => apply(() => saveModelSettings(s, {kind: "preset_reset", presetId: id})).then(saved => { if (saved) setAdding(null); })}
            onAddCustom={(pv, key) => {
              const knownNames = new Set(providersRef.current.map((p) => p.name));
              return apply(() => saveProvider(pv, key ?? "", true)).then(saved => {
                // tl1654: hand-typed models are explicit intent — offer the live
                // list as a review draft instead of replacing the saved list.
                if (saved) { setAdding(null); setAutoFetchPlan({ knownNames, replace: false }); }
              });
            }}
          />
        )}
        <ProviderConnections groups={groups} presets={s.providerPresets} revealedProvider={revealedProvider} hidden={adding !== null} busy={busy} onAdd={() => setAdding("official")} renderDetail={(group) => (
          <>
            {/* Task 279: enable/disable switch per connection. Disabling maps
                to the stored Hidden flag, so the connection's models leave
                every model picker while saved refs keep resolving (current
                sessions are never hard-cut). */}
            <div className={`provider-enabled-row${group.providers.every((p) => p.hidden) ? " provider-enabled-row--off" : ""}`}>
              <label className="provider-enabled-row__label">
                <input
                  type="checkbox"
                  checked={!group.providers.every((p) => Boolean(p.hidden))}
                  disabled={busy}
                  onChange={(event) => {
                    const enabled = event.target.checked;
                    for (const p of group.providers) {
                      void apply(() => saveModelSettings(s, { kind: "provider_toggle", name: p.name, enabled }));
                    }
                  }}
                />
                <span>{t("settings.providerEnabled.toggle")}</span>
              </label>
              {group.providers.every((p) => p.hidden) ? (
                <span className="provider-enabled-row__badge">{t("settings.providerDisabled.badge")}</span>
              ) : null}
              <span className="provider-enabled-row__hint">{t("settings.providerDisabled.hint")}</span>
            </div>
            <ProviderAccessCard
              key={group.id}
              detail
              catalogRevision={catalogRevision}
            onCopy={() => void apply(() => saveModelSettings(s, {kind: "connection_add", name: group.providers[0].name, key: ""}))}
            onRename={(label) => apply(() => {
              if (typeof app.RenameProviderConnections !== "function") throw new Error(t("settings.connections.restartRequired"));
              return saveModelSettings(s, {kind: "rename", names: group.providers.map(p => p.name), ref: label});
            })}
            group={group}
            providerPresets={s.providerPresets}
            highSpeedSwitchOn={Boolean(s.experimentalHighSpeedModel)}
            busy={busy}
            fetching={fetchingProviders.has(group.id)}
            fetchResult={fetchResults[group.id]}
            modelDraft={modelDrafts[group.id]}
            editing={editing}
            kinds={s.providerKinds}
            onEdit={setEditing}
            onCancelEdit={() => setEditing(null)}
            onSave={(pv, key) => {
              cancelGroupFetch(group.id);
              return apply(() => saveProvider(pv, key ?? "")).then((saved) => {
                if (!saved) throw new Error(t("settings.connections.renameFailed"));
                setGroupModelDraft(group.id, null);
                // tl1654: an edit save completes configuration — fetch the live
                // model list once into the review draft; existing saved models
                // stay untouched until the draft is applied.
                void refreshModels(group.id, group.label, pv);
              });
            }}
            onRefresh={(provider) => void refreshModels(group.id, group.label, provider)}
            onToggleDraftModel={(model) => updateModelDraftSelection(group.id, (draft) => (
              draft.selected.includes(model)
                ? draft.selected.filter((candidate) => candidate !== model)
                : [...draft.selected, model]
            ))}
            onSelectAllDraftModels={() => updateModelDraftSelection(group.id, (draft) => draft.candidates)}
            onClearDraftModels={() => updateModelDraftSelection(group.id, () => [])}
            onCancelDraftModels={() => {
              setGroupModelDraft(group.id, null);
              setGroupFetchResult(group.id, null);
            }}
            onSaveDraftModels={() => void saveModelDraft(group)}
            onToggleWebSearch={(enabled) => {
              if (group.id === "custom:opencode-go") {
                const searchProviderNames = group.providers
                  .map((provider) => provider.name)
                  .filter((name) => name.startsWith("opencode-go-deepseek-"));
                if (enabled) {
                  void apply(() => saveModelSettings(s, {kind: "preset_add", presetId: "opencode-go-deepseek-responses", key: ""}));
                } else if (searchProviderNames.length > 0) {
                  void apply(() => saveModelSettings(s, {kind: "access_remove", names: searchProviderNames}));
                }
                return;
              }
              const providerNames = group.providers.map((provider) => provider.name);
              if (providerNames.length === 0) return;
              void apply(() => saveModelSettings(s, {kind: "web_search_capability", names: providerNames, enabled}));
            }}
            onUpgradeRecommended={(name) => {
              cancelGroupFetch(group.id);
              return apply(() => saveModelSettings(s, {kind: "protocol_upgrade", name})).then((upgraded) => {
                if (upgraded) {
                  setEditing(null);
                  setGroupModelDraft(group.id, null);
                }
              });
            }}
            onSaveEditorKey={(env, value) => saveProviderKey(group, env, value)}
            onClearEditorKey={(env) => clearProviderKey(group, env)}
            onDelete={(providers) => {
              cancelGroupFetch(group.id);
              const providerNames = providers.map(({ name }) => name);
              return apply(() => saveModelSettings(s, {kind: "access_remove", names: providerNames})).then(() => {
                if (revealedProvider && providerNames.includes(revealedProvider)) {
                  setRevealedProvider(null);
                  setEditing(null);
                }
              });
            }}
          />
          </>
        )} />
      </div>
    </SettingsSection>
  );
}

export type ProviderAccessGroup = {
  id: string;
  label: string;
  description: string;
  builtIn: boolean;
  providers: ProviderView[];
  apiKeyEnv: string;
  keySet: boolean;
  requiresKey: boolean;
  configured: boolean;
  keySource?: string;
  keySourcePath?: string;
  baseUrl: string;
  kind: string;
  models: string[];
  recommendedUpgradeAvailable: boolean;
};

type ProviderFetchResult = {
  kind: "ok" | "warn";
  text: string;
};

type ProviderModelDraft = {
  baseURL?: string;
  providerIdentity?: string;
  providerName: string;
  candidates: string[];
  selected: string[];
  visionModels: string[];
  visionModelsConfigured: boolean; visionCapability?: ProviderVisionCapability;
  modelCapabilities: ProviderModelCapabilityView[];
  highSpeedModels: string[];
};

type AddProviderMode = null | "official" | "custom";
type OfficialProviderKind = "deepseek";

const OFFICIAL_PROVIDER_CHOICES: Array<{ kind: OfficialProviderKind; labelKey: DictKey; descKey: DictKey; keyEnv: string }> = [
  { kind: "deepseek", labelKey: "settings.addProvider.official.deepseek", descKey: "settings.addProvider.official.deepseekDesc", keyEnv: "DEEPSEEK_API_KEY" },
];

type ProviderTemplateChoice =
  | { id: string; source: "official"; kind: OfficialProviderKind; label: string; description: string; keyEnv: string; added: boolean; keySet: boolean }
  | {
    id: string; source: "preset"; presetID: string; label: string; description: string; keyEnv: string;
    added: boolean; status: ProviderPresetStatus; statusProviderNames: string[]; missingProviderNames: string[]; keySet: boolean;
    recommended: boolean; billingMode: string; displayGroup: string; displaySection: string;
    displayTier: string; routeKind: string; optional: boolean; displayOrder: number;
  };

export function AddProviderPanel({
  mode,
  kinds,
  officialProviders,
  providerPresets,
  highSpeedSwitchOn,
  busy,
  onMode,
  onCancel,
  onAddOfficial,
  onAddPreset,
  onViewPresetConflict,
  onResetPreset,
  onAddCustom,
}: {
  mode: AddProviderMode; kinds: string[]; officialProviders: ProviderView[];
  providerPresets: ProviderPresetView[];
  highSpeedSwitchOn?: boolean;
  busy: boolean;
  onMode: (mode: AddProviderMode) => void;
  onCancel: () => void;
  onAddOfficial: (kind: OfficialProviderKind, key: string, baseURL?: string, format?: string) => Promise<void>;
  onAddPreset: (id: string, key: string, baseURL?: string, format?: string) => Promise<void>;
  onViewPresetConflict: (providerName: string) => void;
  onResetPreset: (id: string) => Promise<void>;
  onAddCustom: (p: ProviderView, key?: string) => void | Promise<void>;
}) {
  const t = useT();
  const choices: CatalogChoice[] = [
    ...OFFICIAL_PROVIDER_CHOICES.map(choice => {
      const provider = officialProviders.find(p => officialProviderKind(p) === choice.kind);

      return {
        id: `official:${choice.kind}`,
        catalog: { brandId: "deepseek", brandLabel: "DeepSeek", region: "global", product: "api", format: "anthropic", baseUrl: "https://api.deepseek.com/anthropic" },
        keyEnv: provider?.apiKeyEnv || choice.keyEnv, keySet: Boolean(provider?.keySet),
        models: provider?.models ?? ["deepseek-v4-flash", "deepseek-v4-pro"],
        canAdd: true, status: "available",
        statusLabel: "",
        actionLabel: t("settings.addProvider.confirm"),
      };
    }),
    ...providerPresets.map(preset => {
      const choice: ProviderTemplateChoice = {
        id: `preset:${preset.id}`, source: "preset", presetID: preset.id,
        label: preset.label, description: preset.description, keyEnv: preset.keyEnv,
        added: preset.added, status: normalizeProviderPresetStatus(preset.status, preset.added),
        statusProviderNames: asArray(preset.statusProviderNames), missingProviderNames: asArray(preset.missingProviderNames),
        keySet: preset.keySet, recommended: Boolean(preset.recommended), billingMode: preset.billingMode ?? "",
        displayGroup: preset.displayGroup ?? "", displaySection: preset.displaySection ?? "",
        displayTier: preset.displayTier ?? "", routeKind: preset.routeKind ?? "", optional: Boolean(preset.optional), displayOrder: preset.displayOrder ?? 0,
      };
      return {
        id: choice.id, label: preset.label,
        // Older hosts can omit the additive catalog field; their presets remain usable.
        catalog: catalogForPreset(preset),
        keyEnv: preset.keyEnv, keySet: preset.keySet, models: preset.models,
        canAdd: true, status: "available",
        statusLabel: "", actionLabel: t("settings.addProvider.confirm"),
        conflictName: undefined,
      };
    }),
  ];
  return <div className="provider-add-panel">
    <div className="provider-add-panel__head">
      <div><strong>{t("settings.addProvider.chooseTitle")}</strong><span>{t("settings.catalog.hint")}</span></div>
      <button type="button" className="btn btn--small" disabled={busy} onClick={onCancel}>{t("common.cancel")}</button>
    </div>
    <SettingsOptions className="provider-add-segmented" role="tablist" aria-label={t("settings.addProvider.chooseTitle")}>
      <button type="button" role="tab" aria-selected={mode === "official"} className="provider-add-segmented__item" disabled={busy} onClick={() => onMode("official")}>{t("settings.addProvider.officialChoice")}</button>
      <button type="button" role="tab" aria-selected={mode === "custom"} className="provider-add-segmented__item" disabled={busy} onClick={() => onMode("custom")}>{t("settings.addProvider.customChoice")}</button>
    </SettingsOptions>
    {mode === "official" && <ProviderCatalogPicker choices={choices} busy={busy}
      onConnect={(id, key, baseURL, format) => { if (id.startsWith("official:")) void onAddOfficial("deepseek", key, baseURL, format); else void onAddPreset(id.slice(7), key, baseURL, format); }}
      onView={onViewPresetConflict} onReset={id => { if (id.startsWith("preset:")) void onResetPreset(id.slice(7)); }} />}
    {mode === "custom" && <ProviderEditor kinds={kinds} highSpeedSwitchOn={highSpeedSwitchOn} busy={busy} onCancel={onCancel} onSave={onAddCustom} />}
  </div>;
}

export function ProviderAccessCard({
  detail = false,
  catalogRevision = 0,
  onCopy,
  onRename,
  group,
  providerPresets,
  highSpeedSwitchOn,
  busy,
  fetching,
  fetchResult,
  modelDraft,
  editing,
  kinds,
  onEdit,
  onCancelEdit,
  onSave,
  onRefresh,
  onToggleDraftModel,
  onSelectAllDraftModels,
  onClearDraftModels,
  onCancelDraftModels,
  onSaveDraftModels,
  onToggleWebSearch,
  onUpgradeRecommended,
  onSaveEditorKey,
  onClearEditorKey,
  onDelete,
}: {
  detail?: boolean;
  /** tl1654r2: bumps when an automatic fetch commits a catalog replacement,
   *  remounting the expanded editor from the fresh provider view. */
  catalogRevision?: number;
  onCopy?: () => void;
  onRename?: (label: string) => Promise<boolean>;
  group: ProviderAccessGroup;
  providerPresets?: ProviderPresetView[];
  highSpeedSwitchOn?: boolean;
  busy: boolean;
  fetching: boolean;
  fetchResult?: ProviderFetchResult;
  modelDraft?: ProviderModelDraft;
  editing: string | null;
  kinds: string[];
  onEdit: (name: string) => void;
  onCancelEdit: () => void;
  onSave: (p: ProviderView, key?: string) => void | Promise<void>;
  onRefresh: (p: ProviderView) => void;
  onToggleDraftModel: (model: string) => void;
  onSelectAllDraftModels: () => void;
  onClearDraftModels: () => void;
  onCancelDraftModels: () => void;
  onSaveDraftModels: () => void;
  onToggleWebSearch: (enabled: boolean) => void;
  onUpgradeRecommended: (name: string) => void | Promise<void>;
  onSaveEditorKey: (apiKeyEnv: string, value: string) => Promise<void>;
  onClearEditorKey?: (apiKeyEnv: string) => Promise<void>;
  onDelete?: (providers: ProviderView[]) => Promise<void>;
}) {
  const t = useT();
  const editableProvider = group.providers[0];
  const isOpenCodeGoConnection = group.id === "custom:opencode-go";
  const [editorRevision, setEditorRevision] = useState(0);
  const editingProvider = group.providers.find((p) => editing === p.name) ?? (detail && !isOpenCodeGoConnection ? editableProvider : undefined);
  const upgradeProvider = group.providers.find((p) => p.recommendedUpgradeAvailable);
  const primaryProviderExpanded = Boolean(editableProvider && editing === editableProvider.name);
  const supportsServerWebSearch = isOpenCodeGoConnection
    || (group.providers.length > 0 && group.providers.every(providerSupportsServerWebSearchForView));
  const webSearchEnabled = supportsServerWebSearch && (isOpenCodeGoConnection
    ? group.providers.some((provider) => provider.name.startsWith("opencode-go-deepseek-") && Boolean(provider.webSearch))
    : group.providers.every((provider) => Boolean(provider.webSearch)));
  const visibleModels = group.models.slice(0, 6);
  const hiddenModelCount = Math.max(0, group.models.length - visibleModels.length);
  const groupHighSpeedModels = providerGroupHighSpeedModels(group);
  const providerProfiles = (
    <div className="provider-profiles">
      {group.providers.map((p) => {
        const profileExpanded = editing === p.name;
        return (
          <div className="provider-profile-row" key={p.name}>
            <span>{p.name}</span>
            <span>{p.models.join(", ") || t("common.none")}</span>
            <button
              className="btn btn--secondary btn--small provider-profile-row__refresh"
              disabled={busy || fetching || !p.baseUrl || !providerIsConfigured(p)}
              onClick={() => onRefresh(p)}
            >
              {fetching ? t("settings.fetchingModels") : t("settings.fetchModels")}
            </button>
            <button
              className="btn btn--secondary btn--small provider-profile-row__configure"
              disabled={busy}
              aria-expanded={profileExpanded}
              onClick={() => profileExpanded ? onCancelEdit() : onEdit(p.name)}
            >
              {profileExpanded ? t("common.collapse") : t("settings.configureProfile")}
            </button>
          </div>
        );
      })}
    </div>
  );
  return (
    <article className={`provider-access-card${detail ? " provider-access-card--detail" : ""}${group.builtIn ? " provider-access-card--builtin" : ""}`}>
      <div className="provider-access-card__head">
        <div className="provider-access-card__identity">
          <div className="provider-access-card__title">
            {onRename ? <ConnectionTitle label={group.label} busy={busy} onSave={onRename} /> : group.label}
            {!detail && <span className={`badge ${group.builtIn ? "badge--project" : "badge--neutral"}`}>
              {group.builtIn ? t("settings.builtinProviderBadge") : t("settings.customProviderBadge")}
            </span>}
            <span className={`badge ${group.keySet ? "badge--project" : "badge--feedback"}`}>
              {providerKeyStatusLabel(group, t)}
            </span>
          </div>
        </div>
        <div className="provider-access-card__actions">
          {onCopy && <button type="button" className="btn provider-icon-action" disabled={busy} onClick={onCopy} title={t("settings.connections.copy")} aria-label={t("settings.connections.copy")}><Files size={17} /></button>}
          {editableProvider && !isOpenCodeGoConnection && !detail && (
            <button
              className="btn btn--secondary btn--small"
              disabled={busy}
              aria-expanded={primaryProviderExpanded}
              onClick={() => primaryProviderExpanded ? onCancelEdit() : onEdit(editableProvider.name)}
            >
              {primaryProviderExpanded ? t("common.collapse") : t("settings.configureProvider")}
            </button>
          )}
          {editableProvider && group.providers.length === 1 && !detail && (
            <button
              className="btn btn--secondary btn--small"
              disabled={busy || fetching || !editableProvider.baseUrl || !group.configured}
              onClick={() => onRefresh(editableProvider)}
            >
              {fetching ? t("settings.fetchingModels") : t("settings.fetchModels")}
            </button>
          )}
          {editableProvider && onDelete && (
            <ProviderAccessMoreMenu
              busy={busy}
              builtIn={group.builtIn}
              onRemove={() => onDelete(group.providers)}
            />
          )}
        </div>
      </div>
      {group.description && !editingProvider && <div className="provider-access-card__desc">{group.description}</div>}

      {upgradeProvider && (
        <div className="provider-protocol-upgrade">
          <div className="provider-protocol-upgrade__copy">
            <div className="provider-protocol-upgrade__title">
              {t("settings.providerProtocol")}: OpenAI Chat Completions
            </div>
            <div className="provider-protocol-upgrade__desc">{t("settings.addProvider.official.deepseekDesc")}</div>
          </div>
          <div className="provider-protocol-upgrade__actions">
            <InlineConfirmButton
              label={<>{t("settings.upgradeRecommendedProtocol")}<ArrowRight size={13} aria-hidden="true" /></>}
              confirmLabel={t("common.confirm")}
              cancelLabel={t("common.cancel")}
              disabled={busy}
              primary
              onConfirm={() => onUpgradeRecommended(canonicalOfficialProviderName(upgradeProvider.name))}
            />
          </div>
        </div>
      )}

      {!supportsServerWebSearch && !(detail && editingProvider) && (
        <ProviderModelSummary
          configured={group.configured}
          models={visibleModels}
          hiddenModelCount={hiddenModelCount}
          highSpeedModels={groupHighSpeedModels}
        />
      )}

      {!group.configured && group.requiresKey && (
        <div className="provider-card-status provider-card-status--warn">
          {t("settings.modelsRequireKey")}
        </div>
      )}
      {fetchResult && (
        <div className={`provider-card-status provider-card-status--${fetchResult.kind}`}>
          {fetchResult.text}
        </div>
      )}

      {modelDraft && (
        <ProviderModelDraftPicker
          draft={modelDraft}
          busy={busy}
          fetching={fetching}
          onToggle={onToggleDraftModel}
          onSelectAll={onSelectAllDraftModels}
          onClear={onClearDraftModels}
          onCancel={onCancelDraftModels}
          onSave={onSaveDraftModels}
        />
      )}

      {editableProvider && !(detail && editingProvider) && (
        <ProviderServiceCapabilities
          supported={supportsServerWebSearch}
          configured={group.configured}
          models={visibleModels}
          hiddenModelCount={hiddenModelCount}
          highSpeedModels={groupHighSpeedModels}
          showModelSummary
          enabled={webSearchEnabled}
          disabled={busy}
          onChange={onToggleWebSearch}
        />
      )}

      {!detail && <ProviderTechnicalDetails group={group} />}

      {group.providers.length > 1 && (isOpenCodeGoConnection ? (
        <details className="provider-route-settings">
          <summary>{t("settings.addProvider.manageRoutes")}</summary>
          {providerProfiles}
        </details>
      ) : providerProfiles)}

      {editingProvider && (
        <ProviderEditor
          key={`${editingProvider.name}:${editorRevision}:${catalogRevision}`}
          initial={editingProvider}
          hideConnectionName={detail}
          providerPresets={providerPresets}
          kinds={kinds}
          highSpeedSwitchOn={highSpeedSwitchOn}
          busy={busy}
          onCancel={() => { onCancelEdit(); setEditorRevision((n) => n + 1); }}
          onSave={onSave}
          onSaveKey={onSaveEditorKey}
          onClearKey={onClearEditorKey}
        />
      )}
    </article>
  );
}

function providerGroupHighSpeedModels(group: ProviderAccessGroup): string[] {
  const enabled = new Set(group.models);
  const out = new Set<string>();
  for (const p of group.providers) {
    for (const model of asArray(p.highSpeedModels)) {
      if (enabled.has(model)) out.add(model);
    }
  }
  return [...out];
}

function ProviderModelSummary({
  configured,
  models,
  hiddenModelCount,
  highSpeedModels = [],
  compact = false,
}: {
  configured: boolean;
  models: string[];
  hiddenModelCount: number;
  highSpeedModels?: string[];
  compact?: boolean;
}) {
  const t = useT();
  const label = t(configured ? "settings.enabledModels" : "settings.modelList");
  const highSpeed = new Set(highSpeedModels);
  return (
    <div className={`provider-card-block${compact ? " provider-card-block--inline" : ""}`}>
      <div className="provider-card-block__label">{label}</div>
      <div className="provider-model-chips" aria-label={label}>
        {models.length > 0 ? models.map((model) => (
          <span className={`provider-model-chip${highSpeed.has(model) ? " provider-model-chip--highspeed" : ""}`} key={model}>
            {model}
            {highSpeed.has(model) && (
              <span className="provider-model-chip__highspeed-badge" aria-label={t("settings.highSpeedModel")}>
                ⚡ {t("settings.highSpeedModel")}
              </span>
            )}
          </span>
        )) : <span className="provider-model-chip provider-model-chip--empty">{t("settings.noModelsConfigured")}</span>}
        {hiddenModelCount > 0 && (
          <span className="provider-model-chip provider-model-chip--more">
            {t("settings.moreModels", { n: hiddenModelCount })}
          </span>
        )}
      </div>
    </div>
  );
}

function ProviderTechnicalDetails({ group }: { group: ProviderAccessGroup }) {
  const t = useT();
  const imageInputUnsupported = group.providers.length > 0 && group.providers.every((provider) => providerVisionCapabilityForView(provider) === "unsupported");
  return (
    <details className="provider-technical-details">
      <summary>{t("settings.providerAccess")}</summary>
      <dl>
        {group.providers.length === 1 ? (
          <>
            <div><dt>{t("settings.providerProtocol")}</dt><dd>{providerProtocolDisplayName(group.kind)}</dd></div>
            <div><dt>{t("settings.providerBaseUrlLabel")}</dt><dd>{group.baseUrl || t("common.none")}</dd></div>
          </>
        ) : group.providers.map((provider) => (
          <div key={provider.name}><dt>{provider.name}</dt><dd>{providerProtocolDisplayName(provider.kind)} · {provider.baseUrl || t("common.none")}</dd></div>
        ))}
        <div>
          <dt>{t("settings.providerApiKeyEnv")}</dt>
          <dd>{group.apiKeyEnv || t("common.none")}</dd>
        </div>
        {imageInputUnsupported && (
          <div>
            <dt>{t("settings.visionModel")}</dt>
            <dd>{t("settings.imageInputUnsupported")}</dd>
          </div>
        )}
        {group.keySource && (
          <div>
            <dt>{t("settings.providerKey")}</dt>
            <dd title={group.keySourcePath || undefined}>{group.keySource}</dd>
          </div>
        )}
      </dl>
    </details>
  );
}

function providerProtocolDisplayName(kind: string): string {
  return providerProtocolLabel(kind);
}

function ProviderAccessMoreMenu({
  busy,
  builtIn,
  onRemove,
}: {
  busy: boolean;
  builtIn: boolean;
  onRemove: () => void | Promise<void>;
}) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const disabled = busy;
  const tooltip = t("settings.themeGallery.moreActions");

  return (
    <div className="provider-access-more">
      <Tooltip label={tooltip}>
        <button
          ref={triggerRef}
          type="button"
          className="btn btn--small provider-access-more__trigger"
          aria-label={t("settings.themeGallery.moreActions")}
          aria-haspopup="menu"
          aria-expanded={open}
          disabled={disabled}
          onClick={() => setOpen((current) => !current)}
        >
          <MoreHorizontal size={16} aria-hidden="true" />
        </button>
      </Tooltip>
      <AnchoredPopover
        open={open && !disabled}
        anchorRef={triggerRef}
        onClose={() => setOpen(false)}
        className="provider-access-more__menu"
        align="end"
        placement="bottom"
      >
        <div className="provider-access-more__items" role="menu" aria-label={t("settings.themeGallery.moreActions")}>
          <InlineConfirmButton
            label={<><Trash2 size={14} aria-hidden="true" />{t("settings.removeProviderAccess")}</>}
            confirmLabel={builtIn ? t("settings.confirmRemoveProviderAccess") : t("settings.confirmDeleteProvider")}
            cancelLabel={t("common.cancel")}
            danger={!builtIn}
            buttonRole="menuitem"
            onConfirm={async () => {
              setOpen(false);
              await onRemove();
            }}
          />
        </div>
      </AnchoredPopover>
    </div>
  );
}

function ProviderModelDraftPicker({
  draft,
  busy,
  fetching,
  onToggle,
  onSelectAll,
  onClear,
  onCancel,
  onSave,
}: {
  draft: ProviderModelDraft;
  busy: boolean;
  fetching: boolean;
  onToggle: (model: string) => void;
  onSelectAll: () => void;
  onClear: () => void;
  onCancel: () => void;
  onSave: () => void;
}) {
  const t = useT();
  const [query, setQuery] = useState("");
  const [debouncedQuery, setDebouncedQuery] = useState("");
  // Debounce search to avoid expensive filtering on every keystroke
  useEffect(() => {
    const timer = setTimeout(() => setDebouncedQuery(query), 150);
    return () => clearTimeout(timer);
  }, [query]);
  const selected = new Set(draft.selected);
  const q = debouncedQuery.trim().toLowerCase();
  const visibleCandidates = useMemo(
    () => (q ? draft.candidates.filter((model) => model.toLowerCase().includes(q)) : draft.candidates),
    [draft.candidates, q],
  );
  const deferredCandidates = useDeferredValue(visibleCandidates);
  const disabled = busy || fetching;

  return (
    <div className="provider-model-draft">
      <div className="provider-model-draft__head">
        <div>
          <span>{t("settings.modelCandidatesSelected", { n: draft.selected.length })}</span>
        </div>
        <div className="provider-model-draft__tools">
          <button type="button" className="btn btn--small" disabled={disabled || draft.selected.length === draft.candidates.length} onClick={onSelectAll} title={t("settings.selectAllModels")} aria-label={t("settings.selectAllModels")}>
            <ListChecks size={17} />
          </button>
          <button type="button" className="btn btn--small" disabled={disabled || draft.selected.length === 0} onClick={onClear} title={t("settings.clearModelSelection")} aria-label={t("settings.clearModelSelection")}>
            <Check size={17} style={{ opacity: .4 }} />
          </button>
        </div>
      </div>
      <input
        className="mem-input provider-model-draft__search"
        placeholder={t("settings.modelCandidateSearch")}
        value={query}
        disabled={disabled}
        onChange={(e) => setQuery(e.target.value)}
      />
      <div className="provider-model-draft__list" role="list" aria-label={t("settings.modelList")}>
        {deferredCandidates.length > 0 ? deferredCandidates.map((model) => {
          const enabled = selected.has(model);
          const capability = providerModelVisionCapability(
            { visionModelsConfigured: draft.visionModelsConfigured, modelCapabilities: draft.modelCapabilities },
            model,
            draft.visionModels,
          );
          return (
            <div className="provider-model-draft__option" key={model} role="listitem">
              <label className="provider-model-draft__model">
                <input
                  type="checkbox"
                  checked={enabled}
                  disabled={disabled}
                  onChange={() => onToggle(model)}
                />
                <span>{model}</span>
              </label>
              <div className="provider-model-draft__capabilities" aria-label={t("settings.modelCapabilitiesAria", { model })}>
                <span>{t("settings.textInput")}</span>
                <span>{capability === "supported"
                  ? t("settings.visionModel")
                  : capability === "unsupported"
                    ? t("settings.imageInputUnsupported")
                    : t("settings.imageInputUnknown")}</span>
              </div>
            </div>
          );
        }) : (
          <div className="provider-model-draft__empty">{t("settings.noMatchingCandidateModels")}</div>
        )}
      </div>
      <div className="provider-model-draft__actions">
        <button type="button" className="btn btn--small" disabled={disabled} onClick={onCancel}>
          {t("common.cancel")}
        </button>
        <button type="button" className="btn btn--primary btn--small" disabled={disabled || draft.selected.length === 0} onClick={onSave}>
          {t("settings.saveEnabledModels")}
        </button>
      </div>
    </div>
  );
}

function ProviderServiceCapabilities({
  supported,
  configured,
  models,
  hiddenModelCount,
  highSpeedModels,
  showModelSummary = false,
  enabled,
  disabled,
  onChange,
}: {
  supported: boolean;
  configured?: boolean;
  models: string[];
  hiddenModelCount?: number;
  highSpeedModels?: string[];
  showModelSummary?: boolean;
  enabled: boolean;
  disabled: boolean;
  onChange: (enabled: boolean) => void;
}) {
  const t = useT();
  const capabilityID = useId();
  if (!supported) return null;
  return (
    <section className="provider-capabilities" aria-labelledby={capabilityID}>
      <div className="provider-card-block__label" id={capabilityID}>
        {t("settings.providerCapabilities")}
      </div>
      {showModelSummary && (
        <ProviderModelSummary
          configured={Boolean(configured)}
          models={models}
          hiddenModelCount={hiddenModelCount ?? 0}
          highSpeedModels={highSpeedModels}
          compact
        />
      )}
      <label className="provider-capability-row">
        <span className="provider-capability-row__copy">
          <span className="provider-capability-row__title">
            {t("settings.serverWebSearch")}
            <span className="badge badge--project">{t("settings.recommended")}</span>
          </span>
          <span>{t("settings.serverWebSearchHint")}</span>
        </span>
        <input
          className="provider-capability-row__switch"
          type="checkbox"
          role="switch"
          checked={enabled}
          disabled={disabled}
          onChange={(event) => onChange(event.target.checked)}
        />
      </label>
    </section>
  );
}

export function providerAccessGroups(providers: ProviderView[], t: ReturnType<typeof useT>): ProviderAccessGroup[] {
  const groups = new Map<string, ProviderAccessGroup>();
  for (const p of providers) {
    const id = providerGroupID(p);
    const builtIn = id.startsWith("builtin:");
    const existing = groups.get(id);
    if (existing) {
      existing.providers.push(p);
      existing.keySet = existing.keySet || p.keySet;
      existing.requiresKey = existing.requiresKey && providerRequiresKey(p);
      existing.configured = existing.configured || providerIsConfigured(p);
      existing.recommendedUpgradeAvailable = existing.recommendedUpgradeAvailable || Boolean(p.recommendedUpgradeAvailable);
      if (existing.recommendedUpgradeAvailable && existing.id === "builtin:deepseek") {
        existing.description = "";
      }
      if (!existing.keySource && p.keySource) existing.keySource = p.keySource;
      if (!existing.keySourcePath && p.keySourcePath) existing.keySourcePath = p.keySourcePath;
      existing.models = uniqueStrings([...existing.models, ...p.models]);
      continue;
    }
    groups.set(id, {
      id,
      label: providerGroupLabel(p, t),
      description: providerGroupDescription(p, t),
      builtIn,
      providers: [p],
      apiKeyEnv: p.apiKeyEnv,
      keySet: p.keySet,
      requiresKey: providerRequiresKey(p),
      configured: providerIsConfigured(p),
      keySource: p.keySource,
      keySourcePath: p.keySourcePath,
      baseUrl: p.baseUrl,
      kind: p.kind,
      models: uniqueStrings(p.models),
      recommendedUpgradeAvailable: Boolean(p.recommendedUpgradeAvailable),
    });
  }
  return Array.from(groups.values());
}

function providerBaseHost(baseUrl: string): string {
  try {
    return new URL(baseUrl).hostname.toLowerCase();
  } catch {
    return "";
  }
}

type ProviderVisionCapability = "configurable" | "unsupported";



export function providerSupportsServerWebSearchForView(
  provider: Pick<ProviderView, "kind" | "baseUrl" | "serverWebSearchCapability">,
): boolean {
  if (typeof provider.serverWebSearchCapability === "boolean") {
    return provider.serverWebSearchCapability;
  }
  return providerSupportsServerWebSearch(provider.kind, provider.baseUrl);
}

export function providerVisionCapabilityForView(
  provider: Pick<ProviderView, "kind" | "baseUrl" | "visionCapability">,
): ProviderVisionCapability {
  if (provider.visionCapability === "unsupported") {
    return "unsupported";
  }
  return "configurable";
}

function canonicalOfficialProviderName(name: string): string {
  switch (name.trim()) {
    case "deepseek-flash":
    case "deepseek-pro":
      return "deepseek";
    default:
      return name.trim();
  }
}

function officialProviderKind(p: ProviderView): string {
  if (!p.builtIn) return "";
  const name = canonicalOfficialProviderName(p.name);
  const host = providerBaseHost(p.baseUrl);
  if (name === "deepseek" && host === "api.deepseek.com") return "deepseek";
  return "";
}

function providerGroupID(p: ProviderView): string {
  const official = officialProviderKind(p);
  if (official) return `builtin:${official}`;
  if (isOpenCodeGoProviderName(p.name)) return "custom:opencode-go";
  if (p.name === "opencode-zen-anthropic") return "custom:opencode-zen";
  return `custom:${p.name}`;
}

// Task 198: connection-level labels resolve through this helper so a single connection
// reads the same in the settings panel, the task editor and the model pickers
// (explicit display_name > built-in default > name). Group-level labels keep using
// providerGroupLabel, which also knows the built-in vendor families.
function providerViewLabel(providerView: ProviderView | undefined, provider: string): string {
  return providerView ? providerDisplayLabel(providerView) : providerDefaultLabel(provider);
}

function providerGroupLabel(p: ProviderView, t?: ReturnType<typeof useT>): string {
  if (p.displayName?.trim()) return p.displayName.trim();
  const id = providerGroupID(p);
  if (id === "builtin:deepseek") return t ? t("settings.providerLabel.deepseek") : "DeepSeek";
  if (id === "custom:opencode-go") return t ? t("settings.providerLabel.opencodeGo") : "OpenCode Go";
  if (id === "custom:opencode-zen") return t ? t("settings.providerLabel.opencodeZen") : "OpenCode Zen";
  return providerDefaultLabel(p.name);
}

function providerGroupDescription(p: ProviderView, t: ReturnType<typeof useT>): string {
  const id = providerGroupID(p);
  if (id === "builtin:deepseek") {
    return p.recommendedUpgradeAvailable ? "" : providerProtocolLabel(p.kind);
  }
  if (id === "custom:opencode-go") return t("settings.providerDesc.opencodeGo");
  if (id === "custom:opencode-zen") return t("settings.providerDesc.opencodeZen");
  return "";
}

function isOpenCodeGoProviderName(name: string): boolean {
  switch (name.trim()) {
    case "opencode-go":
    case "opencode-go-anthropic":
    case "opencode-go-responses":
    case "opencode-go-deepseek-anthropic":
    case "opencode-go-deepseek-responses":
      return true;
    default:
      return false;
  }
}

function uniqueStrings(values: string[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const value of values) {
    if (value && !seen.has(value)) {
      seen.add(value);
      out.push(value);
    }
  }
  return out;
}

function parseProviderListInput(value: string): string[] {
  return uniqueStrings(value
    .split(/[,，]/)
    .map((entry) => entry.trim())
    .filter(Boolean));
}

function botAllowlistTextValues(allowlist: BotAllowlistView): Record<BotAllowlistTextKey, string> {
  return {
    qqUsers: allowlist.qqUsers.join("\n"),
    feishuUsers: allowlist.feishuUsers.join("\n"),
    weixinUsers: allowlist.weixinUsers.join("\n"),
    qqApprovers: allowlist.qqApprovers.join("\n"),
    feishuApprovers: allowlist.feishuApprovers.join("\n"),
    weixinApprovers: allowlist.weixinApprovers.join("\n"),
    qqAdmins: allowlist.qqAdmins.join("\n"),
    feishuAdmins: allowlist.feishuAdmins.join("\n"),
    weixinAdmins: allowlist.weixinAdmins.join("\n"),
    qqGroups: allowlist.qqGroups.join("\n"),
    feishuGroups: allowlist.feishuGroups.join("\n"),
    weixinGroups: allowlist.weixinGroups.join("\n"),
    dingtalkUsers: allowlist.dingtalkUsers.join("\n"),
    dingtalkApprovers: allowlist.dingtalkApprovers.join("\n"),
    dingtalkAdmins: allowlist.dingtalkAdmins.join("\n"),
    dingtalkGroups: allowlist.dingtalkGroups.join("\n"),
  };
}

function botSelfUserTextValues(selfUserIds: BotSettingsView["selfUserIds"]): Record<BotSelfUserTextKey, string> {
  return {
    qq: selfUserIds.qq.join("\n"),
    feishu: selfUserIds.feishu.join("\n"),
    weixin: selfUserIds.weixin.join("\n"),
    dingtalk: selfUserIds.dingtalk.join("\n"),
  };
}

function parseBotListInput(value: string): string[] {
  return uniqueStrings(value
    .split(/[\n,，]+/)
    .map((entry) => entry.trim())
    .filter(Boolean));
}

const ProviderModelDialog = lazy(() => import("./ProviderModelDialog"));

export const ProviderEditorModelPicker = memo(function ProviderEditorModelPicker({
  providerName,
  actions,
  candidates,
  selectedModels,
  visionModels,
  visionModelsConfigured,
  highSpeedModels = [],
  modelCapabilities,
  modelOverrides = [],
  contextWindows,
  inheritedContextWindow,
  disabled,
  onToggleModel,
  onEditModel,
  onSelectAll,
  onClear,
}: {
  providerName?: string;
  actions?: ReactNode;
  candidates: string[];
  selectedModels: string[];
  visionModels: string[];
  visionModelsConfigured: boolean;
  /** Task 468: draft high-speed marks — the row badge reflects the dialog
   * checkbox in real time, before the connection save lands. */
  highSpeedModels?: string[];
  modelCapabilities: ProviderModelCapabilityView[];
  /** tl1794: video/audio row badges resolve through the same helpers the
   * model dialog (and, mirrored, the backend resolver) uses — override mode
   * plus detected capability, never a parallel capability field. */
  modelOverrides?: ProviderModelOverrideView[];
  contextWindows: Record<string, string>;
  inheritedContextWindow?: number;
  disabled: boolean;
  onToggleModel: (model: string) => void;
  onEditModel?: (model: string) => void;
  onSelectAll: () => void;
  onClear: () => void;
}) {
  const t = useT();
  const [query, setQuery] = useState("");
  const [debouncedQuery, setDebouncedQuery] = useState("");
  useEffect(() => {
    const timer = setTimeout(() => setDebouncedQuery(query), 150);
    return () => clearTimeout(timer);
  }, [query]);
  const q = debouncedQuery.trim().toLowerCase();
  const visibleCandidates = q
    ? candidates.filter((model) => model.toLowerCase().includes(q))
    : candidates;
  const deferredCandidates = useDeferredValue(visibleCandidates);
  const selected = new Set(selectedModels);
  const highSpeedSet = new Set(highSpeedModels);
  // tl1794: same source of truth as the dialog checkboxes — the resolved
  // video/audio states come from the tl1767 / task-1008 helpers fed by the
  // user's overrides plus the detected capability view.
  const videoModes = videoInputModes(modelOverrides);
  const audioModes = audioInputModes(modelOverrides);
  return (
    <div className="provider-model-draft provider-model-draft--inline">
      <div className="provider-model-draft__head provider-model-toolbar">
        <strong>{t("settings.modelList")}</strong>
        <span>{t("settings.modelCandidatesSelected", { n: selectedModels.length })}</span>
        <div className="provider-model-draft__tools">
          {actions}
          <details className="provider-key-compact__more">
            <summary className="btn provider-icon-action" title={t("settings.themeGallery.moreActions")} aria-label={t("settings.themeGallery.moreActions")}><MoreHorizontal size={17} /></summary>
            <div className="provider-key-compact__menu">
              <button type="button" className="btn btn--secondary" disabled={disabled || selectedModels.length === candidates.length} onClick={onSelectAll}>{t("settings.selectAllModels")}</button>
              <button type="button" className="btn btn--secondary" disabled={disabled || selectedModels.length === 0} onClick={onClear}>{t("settings.clearModelSelection")}</button>
            </div>
          </details>
        </div>
      </div>

      {candidates.length > 8 && (
        <input
          className="mem-input provider-model-draft__search"
          placeholder={t("settings.modelCandidateSearch")}
          value={query}
          disabled={disabled}
          onChange={(e) => setQuery(e.target.value)}
        />
      )}
      <div className="provider-model-draft__list" role="list" aria-label={t("settings.modelList")}>
        {deferredCandidates.length > 0 ? deferredCandidates.map((model) => {
          const enabled = selected.has(model);
          const capability = providerModelVisionCapability(
            { visionModelsConfigured, modelCapabilities },
            model,
            visionModels,
          );
          // tl1794: resolved video/audio states — override mode first, then
          // the detected capability view (protocol blacklist respected), the
          // same precedence the attachment chain gates on.
          const meta = modelCapabilityForModel(modelCapabilities, model);
          const videoState = videoInputState(videoInputModeForModel(videoModes, model), meta);
          const audioState = audioInputState(audioInputModeForModel(audioModes, model), meta);
          const modelDisplay = formatModelNameOnly(providerName ? `${providerName}/${model}` : model);
          const resolvedContextWindow = Number(contextWindows[model]) || inheritedContextWindow;
          return (
            <div className="provider-model-draft__option" key={model} role="listitem">
              <label className="provider-model-draft__model" title={modelDisplay !== model ? model : undefined}>
                <input
                  type="checkbox"
                  checked={enabled}
                  disabled={disabled}
                  onChange={() => onToggleModel(model)}
                />
                <span>{modelDisplay}</span>
              </label>
              <div className="provider-model-draft__capabilities" aria-label={t("settings.modelCapabilitiesAria", { model })}>
                {capability === "supported" && <span>{t("settings.visionModel")}</span>}
                {capability === "unknown" && <span>{t("settings.imageInputUnknown")}</span>}
                {videoState === "supported" && <span>{t("settings.videoModel")}</span>}
                {audioState === "supported" && <span>{t("settings.audioModel")}</span>}
                {highSpeedSet.has(model) && (
                  <span className="provider-model-draft__highspeed-badge" data-testid="high-speed-row-badge" aria-label={t("settings.highSpeedModel")}>
                    ⚡ {t("settings.highSpeedModel")}
                  </span>
                )}
              </div>
              <span className="provider-context-badge">{resolvedContextWindow ? formatTokens(resolvedContextWindow) : t("settings.models.inherit")}</span>
              <button type="button" className="btn provider-icon-action" title={t("settings.models.options")} aria-label={`${t("settings.models.options")}: ${model}`} aria-haspopup="dialog" disabled={disabled || !onEditModel} onClick={()=>onEditModel?.(model)}><SlidersHorizontal size={17}/></button>
            </div>
          );
        }) : (
          <div className="provider-model-draft__empty">{t("settings.noMatchingCandidateModels")}</div>
        )}
      </div>
    </div>
  );
});

export function ProviderEditor({
  hideConnectionName = false,
  initial,
  providerPresets = [],
  kinds,
  highSpeedSwitchOn = false,
  busy,
  onCancel,
  onSave,
}: {
  hideConnectionName?: boolean;
  initial?: ProviderView;
  providerPresets?: ProviderPresetView[];
  kinds: string[];
  /** Task 468: 318.1 master switch — off hides the model-dialog high-speed
   * mark entirely (off never injects marks, so the entry would be dead). */
  highSpeedSwitchOn?: boolean;
  busy: boolean;
  onCancel: () => void;
  onSave: (p: ProviderView, key?: string) => void | Promise<void>;
  onSaveKey?: (apiKeyEnv: string, value: string) => Promise<void>;
  onClearKey?: (apiKeyEnv: string) => Promise<void>;
}) {
  const t = useT();
  const [name, setName] = useState(initial?.name ?? "");
  const [displayName, setDisplayName] = useState(initial?.displayName ?? "");
  const [kind, setKind] = useState(initial?.kind ?? "openai");
  const [requestUrl, setRequestUrl] = useState(() => providerRequestURLFromConfig(
    initial?.kind ?? "openai",
    initial?.baseUrl ?? "",
    initial?.requestUrl ?? "",
    initial?.chatUrl ?? "",
  ));
  const providerNameInputId = useId();
  const providerUrlInputId = useId();
  const providerUrlHelpId = useId();
  const [models, setModels] = useState((initial?.models ?? []).join(", "));
  const [modelDialog, setModelDialog] = useState<string | null>(null);
  const [modelOverrides, setModelOverrides] = useState(initial?.modelOverrides ?? []);
  const [showKey, setShowKey] = useState(false);
  const [modelCandidates, setModelCandidates] = useState<string[]>(initial?.models ?? []);
  const [legacyVisionModels, setLegacyVisionModels] = useState(initial?.visionModels ?? []);
  // Task 468: high-speed marks ride the same draft → connection-save chain as
  // the rest of the editor. Without this state the save draft omitted the
  // field and every connection save silently unmarked the models.
  const [highSpeedModelNames, setHighSpeedModelNames] = useState<string[]>(initial?.highSpeedModels ?? []);
  const [modelCapabilities, setModelCapabilities] = useState<ProviderModelCapabilityView[]>(initial?.modelCapabilities ?? []);
  const visionModelsConfigured = Boolean(initial?.visionModelsConfigured ?? legacyVisionModels.length > 0);
  const [modelsUrl, setModelsUrl] = useState(initial?.modelsUrl ?? "");
  const [apiKeyEnv, setApiKeyEnv] = useState(initial?.apiKeyEnv ?? "");
  useEffect(() => { if (initial) setApiKeyEnv(initial.apiKeyEnv); }, [initial?.apiKeyEnv]);
  const [headersDraft, setHeadersDraft] = useState(formatProviderHeaders(initial?.headers));
  const [extraBodyDraft, setExtraBodyDraft] = useState(formatProviderExtraBody(initial?.extraBody));
  const [authHeader, setAuthHeader] = useState(Boolean(initial?.authHeader));
  const [noProxy, setNoProxy] = useState(Boolean(initial?.noProxy));
  const [keyDraft, setKeyDraft] = useState("");
  const [balanceUrl, setBalanceUrl] = useState(initial?.balanceUrl ?? "");
  // Empty when unset so the placeholder (and its "0 = disabled" hint) reads instead
  // of a bare "0"; saved back as 0.
  const [ctx, setCtx] = useState(initial?.contextWindow ? String(initial.contextWindow) : "");
  const [modelContextWindows, setModelContextWindows] = useState<Record<string, string>>(
    () => providerModelContextWindowDrafts(initial?.modelOverrides),
  );
  const [reasoningProtocol, setReasoningProtocol] = useState(normalizeReasoningProtocol(initial?.reasoningProtocol));
  const [thinking, setThinking] = useState(normalizeThinkingMode(initial?.thinking));
  const [webSearch, setWebSearch] = useState(Boolean(initial?.webSearch));
  // Task 1042 (issue #62): these were read-only useState — the "simplified
  // provider flow no longer edits these levels directly" comment described a
  // regression, not a design: non-built-in providers had no way to declare an
  // effort vocabulary at all, so every custom gateway stayed effort-less
  // (errEffortNotConfigurable) with no way to fix it from the UI. They are
  // draft state again, edited in the advanced section below and saved through
  // the same ProviderView round-trip the backend already supports
  // (settings_app.go's providerViewFromEntry/saveProviderConfig).
  const [supportedEfforts, setSupportedEfforts] = useState<string[]>(initial?.supportedEfforts ?? []);
  const [defaultEffort, setDefaultEffort] = useState(initial?.defaultEffort ?? "");
  const [fetchingModels, setFetchingModels] = useState(false);
  const [fetchStatus, setFetchStatus] = useState<string | null>(null);
  const [fetchFallback, setFetchFallback] = useState<string | null>(null);
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const draftSnapshot = JSON.stringify([name, hideConnectionName ? "" : displayName, kind, requestUrl, models, modelsUrl, headersDraft, extraBodyDraft, authHeader, noProxy, keyDraft, balanceUrl, ctx, modelContextWindows, modelOverrides, modelCapabilities, legacyVisionModels, highSpeedModelNames, reasoningProtocol, thinking, webSearch, supportedEfforts, defaultEffort]);
  const [savedSnapshot, setSavedSnapshot] = useState(draftSnapshot);
  const latestDraftSnapshot = useRef(draftSnapshot);
  const saveGeneration = useRef(0);
  latestDraftSnapshot.current = draftSnapshot;
  const dirty = draftSnapshot !== savedSnapshot;
  const isNewCustomProvider = !initial;
  const editorCatalog = useMemo(() => {
    if (initial?.catalog) return initial.catalog;
    if (initial?.presetId) {
      const preset = providerPresets.find(item => item.id === initial.presetId);
      if (preset) return catalogForPreset(preset);
    }
    const catalogs = providerPresets.map(catalogForPreset);
    return catalogs.find(catalog => Object.entries(catalog.protocols ?? {}).some(([routeKind, route]) =>
      providerRequestURLFromConfig(routeKind, route.baseUrl, "") === requestUrl,
    ));
  }, [initial?.catalog, initial?.presetId, providerPresets, requestUrl]);
  const providerKindChoices = useMemo(() => {
    const registered = editorCatalog ? Object.keys(editorCatalog.protocols ?? {}) : kinds;
    const choices = providerProtocolChoices(kind, initial?.kind, registered, Boolean(editorCatalog));
    return choices.length > 0 ? choices : ["openai"];
  }, [editorCatalog, kind, initial?.kind, kinds]);
  const effectiveKind = providerEditorEffectiveKind(isNewCustomProvider, kind, providerKindChoices);
  const effectiveRequestUrl = requestUrl.trim();
  const endpointMismatch = providerEndpointMismatchDetail(effectiveKind, effectiveRequestUrl, editorCatalog);
  // tl1774 (issue #105): a bare base address passes save silently today and the
  // 404 only shows up in the session. Warn at the URL field; save stays enabled
  // so a deliberate custom path can be confirmed as-is.
  const pathShape = providerPathShapeDetail(effectiveKind, effectiveRequestUrl);
  const effectiveBaseUrl = providerBaseURLForSave(initial, effectiveKind, effectiveRequestUrl);
  const effectiveLegacyChatUrl = effectiveKind.toLowerCase() === "openai" ? effectiveRequestUrl : initial?.chatUrl ?? "";
  const effectiveModelsUrl = modelsUrl.trim();
  // Fork #33: identity of the discovery inputs, so stale probe/fetch results are
  // dropped when the endpoint, key or parameters change.
  const discoveryIdentity = JSON.stringify([name, effectiveKind, effectiveRequestUrl, effectiveBaseUrl, effectiveModelsUrl, apiKeyEnv, headersDraft, authHeader, noProxy, keyDraft, initial?.modelCatalogFingerprint]);
  const [capabilitiesIdentity, setCapabilitiesIdentity] = useState(discoveryIdentity);
  const initialEffectiveBaseUrl = initial ? trimmedBaseURL(initial.baseUrl) : "";
  const retainedServerWebSearchCapability = initial &&
    effectiveKind.trim().toLowerCase() === initial.kind.trim().toLowerCase() &&
    trimmedBaseURL(effectiveBaseUrl) === initialEffectiveBaseUrl
    ? initial.serverWebSearchCapability
    : undefined;
  const effectiveServerWebSearchCapability = retainedServerWebSearchCapability ??
    providerSupportsServerWebSearch(effectiveKind, effectiveBaseUrl);
  const effectiveHeaders = parseProviderHeaders(headersDraft);
  const extraBodyParse = useMemo(() => {
    try {
      return { value: parseProviderExtraBody(extraBodyDraft, t), error: "" };
    } catch (e) {
      return { value: {}, error: providerExtraBodyParseError(e, t) };
    }
  }, [extraBodyDraft, t]);
  const effectiveExtraBody = extraBodyParse.value;
  const extraBodyInvalid = Boolean(extraBodyDraft.trim() && extraBodyParse.error);
  const modelNames = useMemo(
    () => parseProviderListInput(models),
    [models],
  );
  const modelCandidateNames = useMemo(
    () => uniqueStrings([...modelCandidates, ...modelNames]),
    [modelCandidates, modelNames],
  );
  const visionModelNames = useMemo(
    () => providerVisionModelsForView({models:modelNames, visionModels:legacyVisionModels, modelOverrides, modelCapabilities}),
    [modelNames, legacyVisionModels, modelOverrides, modelCapabilities],
  );

  // Empty supportedEfforts means "use protocol defaults" (Reasonix infers the
  // vocabulary from Kind/BaseURL/model). Task 1042: the levels are editable
  // draft state again in the advanced section; an explicitly-disabled
  // reasoning protocol still collapses them to empty so a "none" provider can
  // never save a phantom list that contradicts its own protocol.
  const cleanedSupportedEfforts = reasoningProtocol !== "none"
    ? sortEffortLevels(supportedEfforts, { excludeAuto: true })
    : [];
  const normalizedDefaultEffort = defaultEffort.toLowerCase().trim();
  const cleanDefaultEffort = cleanedSupportedEfforts.includes(normalizedDefaultEffort) ? normalizedDefaultEffort : "";

  // Task 1042: the advanced-section effort editor. "auto" is never stored —
  // it is the composer-level alias for "provider default", which the wire
  // represents as an empty supported_efforts list, not a stored level.
  // tl1925 I4-3: canonical intensity ordering via sortEffortLevels prevents
  // click-order drift from reordering Composer menus or hijacking supported[0].
  const presetEfforts = reasoningProtocol === "none" ? [] : [...EFFORT_PRESETS];
  const customEfforts = cleanedSupportedEfforts.filter((level) => !presetEfforts.includes(level));
  const toggleEffortLevel = (level: string) => {
    const next = sortEffortLevels(
      cleanedSupportedEfforts.includes(level)
        ? cleanedSupportedEfforts.filter((item) => item !== level)
        : [...cleanedSupportedEfforts, level],
      { excludeAuto: true },
    );
    setSupportedEfforts(next);
    if (cleanDefaultEffort && !next.includes(cleanDefaultEffort)) setDefaultEffort("");
  };
  const addCustomEffort = (level: string) => {
    const normalized = level.toLowerCase().trim();
    if (!normalized || normalized === "auto" || cleanedSupportedEfforts.includes(normalized)) return;
    setSupportedEfforts(sortEffortLevels([...cleanedSupportedEfforts, normalized], { excludeAuto: true }));
  };

  const fetchModels = async () => {
    if (extraBodyInvalid) return;
    setFetchingModels(true);
    setFetchStatus(null);
    setFetchFallback(null);
    try {
      const effectiveApiKeyEnv = providerApiKeyEnvForSave(name, apiKeyEnv, keyDraft);
      if (!apiKeyEnv.trim()) setApiKeyEnv(effectiveApiKeyEnv);
      const fetchCatalog = (provider: ProviderView) => keyDraft.trim()
        ? app.FetchProviderModelCatalogDraft(provider, keyDraft.trim())
        : cachedFetchProviderModelCatalog(p => app.FetchProviderModelCatalog(p), provider, true);
      const fetchedCapabilities = await fetchCatalog({
        name: name.trim() || t("settings.newProviderDraftName"),
        builtIn: initial?.builtIn ?? false,
        added: initial?.added ?? true,
        kind: effectiveKind,
        baseUrl: effectiveBaseUrl,
        chatUrl: effectiveLegacyChatUrl,
        requestUrl: effectiveRequestUrl,
        modelsUrl: effectiveModelsUrl,
        models: [],
        visionModels: [],
        visionModelsConfigured: false,
        default: "",
        apiKeyEnv: effectiveApiKeyEnv,
        headers: effectiveHeaders,
        extraBody: effectiveExtraBody,
        authHeader,
        noProxy,
        keySet: Boolean(keyDraft.trim()) || (initial?.keySet ?? false),
        balanceUrl: balanceUrl.trim(),
        contextWindow: Number(ctx) || 0,
        reasoningProtocol,
        thinking,
        webSearch: effectiveServerWebSearchCapability && webSearch,
        serverWebSearchCapability: effectiveServerWebSearchCapability,
        supportedEfforts: cleanedSupportedEfforts,
        defaultEffort: cleanDefaultEffort,
        modelOverrides: mergeProviderModelContextWindows(modelOverrides, parseProviderListInput(models), modelContextWindows),
      });
      const fetched = fetchedCapabilities.map((item) => item.model);
      if (fetched.length === 0) {
        setFetchFallback(t("settings.fetchModelsManualFallbackEmpty"));
        return;
      }
      setModelCandidates(current => uniqueStrings([...current, ...fetched]));
      setModelCapabilities(current => [...current.filter(item => !fetched.includes(item.model)), ...fetchedCapabilities]);
      setFetchStatus(t("settings.fetchModelsSuccess", { n: fetched.length }));
    } catch (e) {
      setFetchFallback(providerModelFetchFallbackMessage(e, t));
    } finally {
      setFetchingModels(false);
    }
  };

  const save = async () => {
    if (extraBodyInvalid) return;
    const generation = ++saveGeneration.current;
    setFetchStatus(null);
    setFetchFallback(null);
    const ms = parseProviderListInput(models);
    const vms = legacyVisionModels.filter((model) => ms.includes(model));
    // Task 468: drop marks for models that left the list (saveProviderConfig
    // filters again on the Go side; this keeps the draft honest).
    const hsms = highSpeedModelNames.filter((model) => ms.includes(model));
    const effectiveApiKeyEnv = providerApiKeyEnvForSave(name, apiKeyEnv, keyDraft);
    const provider: ProviderView = {
      name: name.trim(),
      ...(hideConnectionName ? {} : { displayName: displayName.trim() }),
      ...(initial?.presetId ? { presetId: initial.presetId } : {}),
      ...(initial?.catalog ? { catalog: initial.catalog } : {}),
      builtIn: initial?.builtIn ?? false,
      added: initial?.added ?? true,
      kind: effectiveKind,
      baseUrl: effectiveBaseUrl,
      chatUrl: effectiveLegacyChatUrl,
      requestUrl: effectiveRequestUrl,
      models: ms,
      visionModels: vms,
      visionModelsConfigured,
      highSpeedModels: hsms,
      default: ms[0] ?? "",
      apiKeyEnv: effectiveApiKeyEnv,
      headers: effectiveHeaders,
      extraBody: effectiveExtraBody,
      authHeader,
      noProxy,
      modelsUrl: effectiveModelsUrl,
      keySet: Boolean(keyDraft.trim()) || (initial?.keySet ?? false),
      balanceUrl: balanceUrl.trim(),
      contextWindow: Number(ctx) || 0,
      reasoningProtocol,
      thinking,
      webSearch: effectiveServerWebSearchCapability && webSearch,
      serverWebSearchCapability: effectiveServerWebSearchCapability,
      supportedEfforts: cleanedSupportedEfforts,
      // Clear the stored default if no levels are selected; the backend's
      // NormalizeEffort would otherwise silently ignore an unsupported value.
      defaultEffort: cleanedSupportedEfforts.length > 0 ? cleanDefaultEffort : "",
      modelOverrides: mergeProviderModelContextWindows(modelOverrides, ms, modelContextWindows),
      modelCapabilities,
    };
    try {
      await onSave(provider, keyDraft.trim() || undefined);
      if (generation !== saveGeneration.current) return;
      setShowKey(false);
      if (latestDraftSnapshot.current === draftSnapshot) {
        const committed = JSON.parse(draftSnapshot) as unknown[];
        committed[10] = ""; // The key draft is cleared only if no newer edit exists.
        setKeyDraft("");
        setSavedSnapshot(JSON.stringify(committed));
      } else {
        setSavedSnapshot(draftSnapshot);
      }
    } catch (e) {
      if (generation === saveGeneration.current && latestDraftSnapshot.current === draftSnapshot) {
        setFetchFallback(String((e as Error)?.message ?? e));
      }
    }
  };

  const canFetch = Boolean(name.trim() && effectiveBaseUrl);

  const setModelsFromList = (nextModels: string[]) => {
    setModels(uniqueStrings(nextModels).join(", "));
  };

  const toggleEditorModel = (model: string) => {
    const selected = new Set(modelNames);
    if (selected.has(model)) selected.delete(model);
    else selected.add(model);
    setModelsFromList(modelCandidateNames.filter((candidate) => selected.has(candidate)));
  };

  const applyModelDetails = (draft: ModelDetailsDraft) => {
    if (modelDialog === "") {
      setModelCandidates(current => uniqueStrings([...current, draft.model]));
      setModels(current => uniqueStrings([...parseProviderListInput(current), draft.model]).join(", "));
    }
    setModelContextWindows(current => ({...current, [draft.model]:draft.contextWindow}));
    // Task 468: the dialog's high-speed checkbox joins the same draft.
    setHighSpeedModelNames(current => draft.highSpeed
      ? uniqueStrings([...current, draft.model])
      : current.filter(item => item !== draft.model));
    setModelOverrides(current => {
      const previous = current.find(item => item.model === draft.model);
      // Task 1053: the dialog's per-model effort vocabulary lands here with
      // the same semantics as the lower-zone applyModelDraft — absent field
      // keeps the stored list, empty list inherits the connection vocabulary
      // (default_effort pinned), a saved list drops an out-of-vocabulary
      // default up front.
      const efforts = draft.efforts !== undefined
        ? normalizedEffortSelection(draft.efforts, previous?.defaultEffort ?? "")
        : null;
      return [...current.filter(item => item.model !== draft.model), {...previous, model:draft.model, reasoningProtocol:previous?.reasoningProtocol ?? "", supportedEfforts: efforts ? efforts.supportedEfforts : (previous?.supportedEfforts ?? []), defaultEffort: efforts ? efforts.defaultEffort : (previous?.defaultEffort ?? ""), vision:draft.vision, audio:draft.audio, video:draft.video, maxOutputTokens:draft.maxOutputTokens}];
    });
    setModelDialog(null);
  };

  const deleteModel = () => {
    if (!modelDialog || busy || fetchingModels) return;
    const model = modelDialog;
    setModels(current => parseProviderListInput(current).filter(item => item !== model).join(", "));
    setModelCandidates(current => current.filter(item => item !== model));
    setModelOverrides(current => current.filter(item => item.model !== model));
    setModelCapabilities(current => current.filter(item => item.model !== model));
    setLegacyVisionModels(current => current.filter(item => item !== model));
    setHighSpeedModelNames(current => current.filter(item => item !== model));
    setModelContextWindows(current => Object.fromEntries(Object.entries(current).filter(([key]) => key !== model)));
    setModelDialog(null);
  };

  const selectAllEditorModels = () => {
    setModelsFromList(modelCandidateNames);
  };

  const clearEditorModels = () => {
    setModels("");
  };

  // Fork #33: the draft provider the model list probes against (name/url/key as typed).
  const modelProvider: ProviderView = {
    ...initial, name: name.trim(), kind: effectiveKind, baseUrl: effectiveBaseUrl,
    requestUrl: effectiveRequestUrl, chatUrl: effectiveLegacyChatUrl, modelsUrl: effectiveModelsUrl,
    models: modelNames, modelOverrides: mergeProviderModelContextWindows(modelOverrides, modelNames, modelContextWindows),
    modelCapabilities: capabilitiesIdentity === discoveryIdentity ? modelCapabilities : [], visionModels: legacyVisionModels, visionModelsConfigured,
    apiKeyEnv: providerApiKeyEnvForSave(name, apiKeyEnv, keyDraft), headers: effectiveHeaders, extraBody: effectiveExtraBody,
    authHeader, noProxy, builtIn: initial?.builtIn ?? false, added: true, keySet: Boolean(keyDraft.trim()) || Boolean(initial?.keySet),
    default: providerDefaultModel(initial?.default ?? "", modelNames), balanceUrl: balanceUrl.trim(),
    contextWindow: Number(ctx) || 0, reasoningProtocol, thinking, supportedEfforts: cleanedSupportedEfforts,
    defaultEffort: cleanDefaultEffort, webSearch,
  };
  const advancedFields = (
    <details className="provider-editor-advanced" open={advancedOpen} onToggle={(e) => setAdvancedOpen(e.currentTarget.open)}>
      <summary>
        <span className="provider-editor-advanced__title">
          <ChevronDown className="provider-editor-advanced__icon" size={16} aria-hidden="true" />
          {t("settings.providerAdvancedSettings")}
        </span>
        <span className="provider-editor-advanced__hint">
          {advancedOpen ? t("settings.providerAdvancedCollapseHint") : t("settings.providerAdvancedExpandHint")}
        </span>
      </summary>
      <div className="provider-editor-advanced__body">
        <label className="set-label">{t("settings.providerModelsUrl")}</label>
        <input
          className="mem-input"
          placeholder={t("settings.providerModelsUrlPlaceholder")}
          value={modelsUrl}
          onChange={(e) => setModelsUrl(e.target.value)}
        />
        <div className="mem-hint">{t("settings.providerModelsUrlHint")}</div>
        <label className="set-label">{t("settings.providerHeaders")}</label>
        <textarea
          className="mem-textarea provider-headers-textarea"
          placeholder={t("settings.providerHeadersPlaceholder")}
          value={headersDraft}
          onChange={(e) => setHeadersDraft(e.target.value)}
          rows={3}
        />
        <div className="mem-hint">{t("settings.providerHeadersHint")}</div>
        <label className="set-label">{t("settings.providerExtraBody")}</label>
        <textarea
          className="mem-textarea provider-headers-textarea"
          placeholder={t("settings.providerExtraBodyPlaceholder")}
          value={extraBodyDraft}
          onChange={(e) => setExtraBodyDraft(e.target.value)}
          rows={4}
        />
        <div className={`mem-hint${extraBodyInvalid ? " mem-hint--error" : ""}`}>
          {extraBodyInvalid ? extraBodyParse.error : t("settings.providerExtraBodyHint")}
        </div>
        <label className="set-check">
          <input
            type="checkbox"
            checked={authHeader}
            onChange={(e) => setAuthHeader(e.target.checked)}
          />
          {t("settings.providerAuthHeader")}
        </label>
        <div className="mem-hint">{t("settings.providerAuthHeaderHint")}</div>
        <label className="set-check">
          <input
            type="checkbox"
            checked={noProxy}
            onChange={(e) => setNoProxy(e.target.checked)}
          />
          {t("settings.providerNoProxy")}
        </label>
        <div className="mem-hint">{t("settings.providerNoProxyHint")}</div>
        <label className="set-label">{t("settings.reasoningProtocol")}</label>
        <SettingsSelect className="mem-select" aria-label={t("settings.reasoningProtocol")} value={reasoningProtocol} onValueChange={(value) => setReasoningProtocol(value)}>
          {REASONING_PROTOCOLS.map((protocol) => (
            <option key={protocol || "auto"} value={protocol}>
              {reasoningProtocolLabel(protocol, t)}
            </option>
          ))}
        </SettingsSelect>
        <div className="mem-hint">{t("settings.reasoningProtocolHint")}</div>
        <label className="set-label">{t("settings.thinkingMode")}</label>
        <SettingsSelect className="mem-select" aria-label={t("settings.thinkingMode")} value={thinking} onValueChange={(value) => setThinking(normalizeThinkingMode(value))}>
          {THINKING_MODES.map((mode) => (
            <option key={mode || "auto"} value={mode}>
              {thinkingModeLabel(mode, t)}
            </option>
          ))}
        </SettingsSelect>
        <div className="mem-hint">{t("settings.thinkingModeHint")}</div>
        {/* Task 1042 (issue #62): the explicit effort-level editor. An empty
            list means "protocol defaults" — Reasonix infers the vocabulary from
            Kind/BaseURL/model (config.EffortCapabilityForEntry); a saved list
            is the endpoint's own declared vocabulary (config.NormalizedEfforts
            round-trips it verbatim) and is what makes /effort work at all on a
            custom gateway. A "none" protocol collapses the editor — that
            provider has no effort knob by definition. */}
        <label className="set-label">{t("settings.effortBehavior")}</label>
        <SettingsSelect className="mem-select" aria-label={t("settings.effortBehavior")}
          value={reasoningProtocol === "none" || cleanedSupportedEfforts.length > 0 ? "custom" : "auto"}
          disabled={reasoningProtocol === "none"}
          onValueChange={() => setSupportedEfforts(cleanedSupportedEfforts.length > 0 ? [] : [...presetEfforts])}>
          <option value="auto">{t("settings.effortUseProtocolDefaults")}</option>
          <option value="custom">{t("settings.effortUseCustom")}</option>
        </SettingsSelect>
        <div className="mem-hint">{t(`settings.effortProtocolDefault.${reasoningProtocol || "auto"}` as DictKey)}</div>
        {reasoningProtocol !== "none" && cleanedSupportedEfforts.length > 0 && <>
          <label className="set-label">{t("settings.supportedEfforts")}</label>
          <div className="provider-add-segmented" role="group" aria-label={t("settings.supportedEfforts")}>
            {presetEfforts.map((level) => (
              <button key={level} type="button"
                aria-selected={cleanedSupportedEfforts.includes(level)}
                className={`provider-add-segmented__item${cleanedSupportedEfforts.includes(level) ? " provider-add-segmented__item--active" : ""}`}
                onClick={() => toggleEffortLevel(level)}>
                {level}
              </button>
            ))}
          </div>
          {customEfforts.map((level) => (
            <label key={level} className="set-check">
              <input type="checkbox" checked onChange={() => toggleEffortLevel(level)} />
              {level}
            </label>
          ))}
          <input className="mem-input" placeholder={t("settings.supportedEffortsCustomPlaceholder")}
            onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); addCustomEffort(e.currentTarget.value); e.currentTarget.value = ""; } }} />
          <div className="mem-hint">{t("settings.supportedEffortsHint")}</div>
          <label className="set-label">{t("settings.defaultEffort")}</label>
          <SettingsSelect className="mem-select" aria-label={t("settings.defaultEffort")} value={cleanDefaultEffort} onValueChange={(value) => setDefaultEffort(value)}>
            <option value="">{t("settings.defaultEffortAuto")}</option>
            {cleanedSupportedEfforts.map((level) => (
              <option key={level} value={level}>{level}</option>
            ))}
          </SettingsSelect>
          <div className="mem-hint">{t("settings.defaultEffortHint")}</div>
        </>}
        <label className="set-label">{t("settings.providerBalanceUrl")}</label>
        <input
          className="mem-input"
          placeholder={t("settings.balanceUrlPlaceholder")}
          value={balanceUrl}
          onChange={(e) => setBalanceUrl(e.target.value)}
        />
        <div className="mem-hint">{t("settings.balanceUrlHint")}</div>
        <label className="set-label">{t("settings.providerContextWindow")}</label>
        <input
          className="mem-input"
          inputMode="numeric"
          min={0}
          placeholder={t("settings.contextWindowPlaceholder")}
          type="number"
          value={ctx}
          onChange={(e) => setCtx(e.target.value)}
        />
        <div className="mem-hint">{t("settings.contextWindowHint")}</div>
      </div>
    </details>
  );

  return (
    <div className={`provider-editor provider-editor--compact${isNewCustomProvider ? " provider-editor--wizard" : ""}`}>
      <div className="provider-editor__body">
      {!hideConnectionName && <>
      <label className="set-label" htmlFor={providerNameInputId}>{t(initial ? "settings.connections.name" : "settings.customProviderName")}</label>
      <input id={providerNameInputId} className="mem-input provider-name-input"
        placeholder={initial ? initial.name : t("settings.customProviderNamePlaceholder")}
        value={initial ? displayName : name} disabled={busy}
        onChange={(e) => initial ? setDisplayName(e.target.value) : setName(e.target.value)} />
      {initial && <details className="mem-hint"><summary>{t("settings.connections.id")}</summary><code>{initial.name}</code></details>}
      </>}
      <section className="provider-connection-fields">
      <div className="provider-connection-field">
      <label className="set-label" htmlFor={providerUrlInputId}>
        {t("settings.providerBaseUrlLabel")}
      </label>
      <input
        id={providerUrlInputId}
        className="mem-input provider-url-input"
        aria-describedby={providerUrlHelpId}
        placeholder={t("settings.providerChatUrlPlaceholder")}
        value={requestUrl}
        onChange={(e) => setRequestUrl(e.target.value)}
      />
      <span id={providerUrlHelpId} className="provider-field-help">{t("settings.providerRequestUrlHint")}</span>
      {!endpointMismatch.mismatch && pathShape.missingProtocolPath && <div role="alert" className="banner banner--warning">
        <span>{t("settings.providerProtocolPathMissing", { suffix: pathShape.protocolSuffix })}</span>
        <button type="button" className="btn btn--secondary btn--small" title={pathShape.suggestedUrl} onClick={() => setRequestUrl(pathShape.suggestedUrl)}>{t("settings.providerProtocolPathApply", { suffix: pathShape.protocolSuffix })}</button>
      </div>}
      </div>
      <div className="provider-connection-field">
      <label className="set-label">{t("settings.providerProtocol")}</label>
      <SettingsSelect className="mem-select" aria-label={t("settings.providerProtocol")} title={providerKindHint(effectiveKind, t)} value={kind} disabled={busy || fetchingModels} onValueChange={(value) => {
        const nextKind = value;
        setRequestUrl(current => {
          return providerRequestURLForCatalogFormatChange(kind, nextKind, current, editorCatalog);
        });
        setKind(nextKind);
      }}>
        {providerKindChoices.map((choice) => (
          <option key={choice} value={choice}>
            {providerKindLabel(choice, t)}
          </option>
        ))}
      </SettingsSelect>
      {endpointMismatch.mismatch && <div role="alert" className="banner banner--warning">
        <span>{t("settings.providerProtocolMismatch")}</span>
        {endpointMismatch.recommendedUrl && <button type="button" className="btn btn--secondary btn--small" title={endpointMismatch.recommendedUrl} onClick={() => setRequestUrl(endpointMismatch.recommendedUrl)}>{t("settings.compactRatioApply")}</button>}
      </div>}
      </div>
      <div className="provider-key-single">
        <label htmlFor={`provider-key-${initial?.name ?? "new"}`}>API Key</label>
        <div className="provider-key-single__input">
          <input id={`provider-key-${initial?.name ?? "new"}`} className="mem-input"
            type={showKey ? "text" : "password"} autoComplete="new-password" spellCheck={false}
            placeholder={initial?.keySet ? "••••••••••••••••••••" : "API Key"}
            value={keyDraft} disabled={busy}
            onChange={e => setKeyDraft(e.target.value)} />
          <button type="button" className="btn provider-icon-action" aria-label={showKey ? "Hide API Key" : "Show API Key"}
            title={showKey ? "Hide API Key" : "Show API Key"} aria-pressed={showKey}
            disabled={!keyDraft} onClick={() => setShowKey(value => !value)}>
            {showKey ? <EyeOff size={17} /> : <Eye size={17} />}
          </button>
        </div>
      </div>
      </section>
      {fetchStatus && <div role="status" className="provider-fetch-status provider-fetch-status--ok">{fetchStatus}</div>}
      {fetchFallback && <div role="alert" className="provider-fetch-status provider-fetch-status--warn">{fetchFallback}</div>}
      {modelDialog !== null && <Suspense fallback={null}><ProviderModelDialog
        baseURL={effectiveRequestUrl} candidates={modelCandidateNames} contextDefault={Number(ctx) || undefined}
        initial={modelDialog ? {model:modelDialog, contextWindow:modelContextWindows[modelDialog] ?? "", maxOutputTokens:modelOverrides.find(item=>item.model === modelDialog)?.maxOutputTokens ?? 0, vision:modelOverrides.find(item=>item.model === modelDialog)?.vision ?? null, audio:modelOverrides.find(item=>item.model === modelDialog)?.audio ?? null, video:modelOverrides.find(item=>item.model === modelDialog)?.video ?? null, highSpeed:highSpeedModelNames.includes(modelDialog), efforts:modelOverrides.find(item=>item.model === modelDialog)?.supportedEfforts ?? []} : undefined}
        connectionEfforts={cleanedSupportedEfforts}
        highSpeedSwitchOn={highSpeedSwitchOn}
        capability={modelCapabilities.find(item=>item.model === modelDialog)} busy={busy || fetchingModels}
        onClose={()=>setModelDialog(null)} onApply={applyModelDetails} onDelete={deleteModel}/></Suspense>}
      <ProviderEditorModelPicker
        providerName={modelProvider.name}
        actions={<>
        <button type="button" className="btn provider-icon-action" title={t("settings.fetchModels")} aria-label={t(fetchingModels ? "settings.fetchingModels" : "settings.fetchModels")} disabled={busy || fetchingModels || !canFetch || extraBodyInvalid} onClick={() => void fetchModels()}>{fetchingModels ? <Loader2 size={17} /> : <RefreshCw size={17} />}</button>
        <button className="btn btn--secondary btn--small" disabled={busy || fetchingModels} onClick={() => setModelDialog("")}>{t("settings.models.add")}</button>
        </>}
        candidates={modelCandidateNames}
        selectedModels={modelNames}
        visionModels={visionModelNames}
        visionModelsConfigured={visionModelsConfigured}
        highSpeedModels={highSpeedModelNames}
        modelCapabilities={modelCandidateNames.map(model => { const override = modelOverrides.find(item=>item.model === model); const visionOverride = override?.vision; const audioOverride = override?.audio; const videoOverride = override?.video; const info = modelCapabilities.find(item=>item.model === model); if (visionOverride == null && audioOverride == null && videoOverride == null) return info; const modalities = new Set(info?.inputModalities ?? ["text"]); if (visionOverride != null) { visionOverride ? modalities.add("image") : modalities.delete("image"); } if (audioOverride != null) { audioOverride ? modalities.add("audio") : modalities.delete("audio"); } if (videoOverride != null) { videoOverride ? modalities.add("video") : modalities.delete("video"); } if (modalities.size === 0) modalities.add("text"); return {...info, model, state:visionOverride ? "supported" : visionOverride === false ? "unsupported" : info?.state ?? "unknown", inputModalities:[...modalities], source:"override"}; }).filter((item): item is ProviderModelCapabilityView => Boolean(item))}
        contextWindows={modelContextWindows}
        inheritedContextWindow={Number(ctx) || undefined}
        modelOverrides={modelOverrides}
        disabled={busy || fetchingModels}
        onToggleModel={toggleEditorModel}
        onEditModel={setModelDialog}
        onSelectAll={selectAllEditorModels}
        onClear={clearEditorModels}
      />
      <ProviderModelsEditor provider={modelProvider} disabled={busy} canFetch={canFetch} probeKey={keyDraft}
        onChange={(nextModels, nextOverrides, nextCapabilities) => {
          setModels(nextModels.join(", ")); setModelOverrides(nextOverrides); setModelCapabilities(nextCapabilities); setCapabilitiesIdentity(discoveryIdentity);
          setModelContextWindows(providerModelContextWindowDrafts(nextOverrides));
        }}
        onFetch={async () => { try { return await app.FetchProviderModelCatalogDraft(modelProvider, keyDraft.trim()); } catch (error) { throw new Error(providerModelFetchFallbackMessage(error, t)); } }}
        onTest={(model) => app.TestProviderModelTimed(modelProvider, model, keyDraft.trim())}
      />
      <ProviderServiceCapabilities
        supported={effectiveServerWebSearchCapability}
        models={modelNames}
        enabled={webSearch}
        disabled={busy || fetchingModels}
        onChange={setWebSearch}
      />
      {advancedFields}
      </div>
      <div className="prov-card__actions provider-editor-footer">
        <span role="status">{t(dirty ? "settings.models.unsaved" : "settings.models.saved")}</span>
        <button className="btn btn--small" onClick={onCancel} disabled={busy}>
          {t("common.cancel")}
        </button>
        <button className="btn btn--primary btn--small" onClick={() => void save()} disabled={busy || fetchingModels || (Boolean(initial) && !dirty) || !name.trim() || !effectiveBaseUrl || !models.trim() || extraBodyInvalid || endpointMismatch.mismatch}>
          {t("settings.models.saveChanges")}
        </button>
      </div>
    </div>
  );
}

function PermissionsSection({ s, busy, apply }: SectionProps) {
  const t = useT();
  return (
    <>
    <SettingsSection title={t("settings.permissions")} description={t("settings.permissionsModeHint")}>
      <SettingsField label={t("settings.writerMode")}>
        <SettingsSelect
          className="mem-select set-grow"
          value={s.permissions.mode}
          disabled={busy}
          onValueChange={(value) => void apply(() => app.SetPermissionMode(value))}
        >
          <option value="ask">{t("settings.modeAsk")}</option>
          <option value="allow">{t("settings.modeAllow")}</option>
          <option value="deny">{t("settings.modeDeny")}</option>
        </SettingsSelect>
      </SettingsField>
      {/* Task 280: the parallel-write safety checkbox moved to
          Settings → lab → efficiency as "optimistic parallel writes"
          (same `sandbox.optimistic_write` key, checkbox read upright). */}
    </SettingsSection>
    <SettingsSection title={t("settings.permissionRules")} description={t("settings.ruleForm")}>
      <div className="set-rules-grid">
        {(["deny", "ask", "allow"] as const).map((list) => (
          <RuleList
            key={list}
            list={list}
            rules={s.permissions[list]}
            busy={busy}
            onAdd={async (rule) => { await apply(() => app.AddPermissionRule(list, rule)); }}
            onRemove={async (rule) => { await apply(() => app.RemovePermissionRule(list, rule)); }}
          />
        ))}
      </div>
    </SettingsSection>
    </>
  );
}

function RuleList({
  list,
  rules,
  busy,
  onAdd,
  onRemove,
}: {
  list: string;
  rules: string[];
  busy: boolean;
  onAdd: (rule: string) => Promise<void>;
  onRemove: (rule: string) => Promise<void>;
}) {
  const t = useT();
  const [draft, setDraft] = useState("");
  const add = () => {
    const r = draft.trim();
    if (r) {
      void onAdd(r);
      setDraft("");
    }
  };
  return (
    <div className="set-rules">
      <div className="set-rules__head">
        <div className="set-rules__label">{ruleListLabel(list, t)}</div>
        {ruleListHint(list, t) && <div className="set-rules__hint">{ruleListHint(list, t)}</div>}
      </div>
      <div className="set-rules__chips">
        {rules.length === 0 && <span className="mem-empty">{t("common.none")}</span>}
        {rules.map((r) => (
          <span className="set-rule" key={r}>
            <span className="set-rule__text" title={r}>{r}</span>
            <Tooltip label={t("common.delete")}>
              <button className="set-rule__x" disabled={busy} onClick={() => void onRemove(r)}>
                ✕
              </button>
            </Tooltip>
          </span>
        ))}
      </div>
      <div className="set-rules__add">
        <input
          className="mem-input"
          placeholder={t("settings.addRule", { list })}
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter") add();
          }}
        />
        <button className="btn btn--secondary btn--small" disabled={busy || !draft.trim()} onClick={add}>
          {t("common.add")}
        </button>
      </div>
    </div>
  );
}

function ruleListLabel(list: string, t: ReturnType<typeof useT>): string {
  switch (list) {
    case "deny":
      return t("settings.ruleDeny");
    case "ask":
      return t("settings.ruleAsk");
    case "allow":
      return t("settings.ruleAllow");
    case "allow_write":
      return t("settings.projectWriteRoots");
    default:
      return list;
  }
}

function ruleListHint(list: string, t: ReturnType<typeof useT>): string {
  switch (list) {
    case "deny":
      return t("settings.ruleDenyHint");
    case "ask":
      return t("settings.ruleAskHint");
    case "allow":
      return t("settings.ruleAllowHint");
    default:
      return "";
  }
}

type HookScope = "global" | "project";

function HooksSection({ onChanged }: { onChanged: (settings?: SettingsView | null) => void }) {
  const t = useT();
  const [scope, setScope] = useState<HookScope>("global");
  const [view, setView] = useState<HooksSettingsView | null>(null);
  const [jsonText, setJsonText] = useState("");
  const [jsonMessage, setJsonMessage] = useState<string | null>(null);
  const [jsonError, setJsonError] = useState<string | null>(null);
  const [pathMessage, setPathMessage] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);

  // tl1663：hooks 设置文件行的「打开位置」（与决策模式文件位置、数据位置
  // 四行共用同一 reveal 探针）。scope 切换/加载刷新更新 view.path 后探针
  // 自动重跑；文件缺失时按钮置灰并显示缺失提示。
  const reveal = useRevealLocation(view?.path ?? "");

  const load = useCallback(async (nextScope: HookScope) => {
    setBusy(true);
    setErr(null);
    try {
      const next = normalizeHooksSettingsView(await app.HooksSettings(nextScope), nextScope);
      setView(next);
      setJsonText(formatHooksJSON(next.hooks, next.events));
      setJsonMessage(null);
      setJsonError(null);
      setPathMessage(null);
    } catch (e) {
      setErr(String((e as Error)?.message ?? e));
      setView(null);
      setJsonText("");
      setJsonMessage(null);
      setJsonError(null);
      setPathMessage(null);
    } finally {
      setBusy(false);
    }
  }, []);

  useEffect(() => {
    void load(scope);
  }, [load, scope]);

  const parseHooksEditorJSON = (raw = jsonText): { hooks: HookConfigView[]; text: string } | null => {
    try {
      const hooks = parseHooksJSON(raw, view?.events ?? [], t);
      const text = formatHooksJSON(hooks, view?.events ?? []);
      setJsonText(text);
      setJsonError(null);
      return { hooks, text };
    } catch (e) {
      setJsonError(t("settings.hooksJsonInvalid", { error: String((e as Error)?.message ?? e) }));
      setJsonMessage(null);
      return null;
    }
  };
  const copyHooksJSON = async () => {
    const parsed = parseHooksEditorJSON();
    if (!parsed) return;
    try {
      await navigator.clipboard?.writeText(parsed.text);
      setJsonMessage(t("settings.hooksJsonCopied"));
    } catch {
      setJsonMessage(t("settings.hooksJsonClipboardUnavailable"));
    }
  };
  const formatHooksEditorJSON = (raw = jsonText) => {
    const parsed = parseHooksEditorJSON(raw);
    if (parsed) setJsonMessage(t("settings.hooksJsonFormatted"));
  };
  const pasteHooksJSON = async () => {
    try {
      const raw = await navigator.clipboard?.readText();
      if (!raw) throw new Error(t("settings.hooksJsonClipboardEmpty"));
      setJsonText(raw);
      formatHooksEditorJSON(raw);
    } catch (e) {
      setJsonError(t("settings.hooksJsonPasteFailed", { error: String((e as Error)?.message ?? e) }));
      setJsonMessage(null);
    }
  };
  const copyHooksPath = async () => {
    const path = view?.path?.trim();
    if (!path) {
      setPathMessage(t("settings.hooksPathUnavailable"));
      return;
    }
    try {
      await navigator.clipboard?.writeText(path);
      setPathMessage(t("settings.hooksPathCopied"));
    } catch {
      setPathMessage(t("settings.hooksJsonClipboardUnavailable"));
    }
  };
  const save = async () => {
    setBusy(true);
    setErr(null);
    try {
      const parsed = parseHooksEditorJSON();
      if (!parsed) return;
      await app.SaveHooksSettingsForRoot(scope, view?.projectRoot?.trim() ?? "", parsed.hooks);
      await load(scope);
      onChanged();
    } catch (e) {
      setErr(String((e as Error)?.message ?? e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <>
      {err && <div className="banner banner--error">{err}</div>}
      <SettingsSection title={t("settings.hooksScopeSection")} description={t("settings.hooksScopeHint")}>
        <SettingsField label={t("settings.hooksScopeField")}>
          <SettingsSelect name="hooks-scope" className="mem-select set-grow" value={scope} disabled={busy} onValueChange={(value) => setScope(value === "project" ? "project" : "global")}>
            <option value="global">{t("settings.hooksGlobal")}</option>
            <option value="project">{t("settings.hooksProject")}</option>
          </SettingsSelect>
        </SettingsField>
        <SettingsField label={t("settings.hooksPath")} hint={scope === "project" ? t("settings.hooksPathProjectHint") : t("settings.hooksPathGlobalHint")}>
          <div className="hooks-path-stack">
            <div className={`hooks-path-display${view?.path ? "" : " hooks-path-display--empty"}`}>
              <code className="hooks-path-display__value" title={view?.path || t("settings.hooksPathUnavailable")}>
                {view?.path || t("settings.hooksPathUnavailable")}
              </code>
              <button className="btn btn--secondary btn--small" disabled={busy || !view?.path || reveal.target === ""} title={view?.path && reveal.target === "" ? t("settings.revealLocationMissing") : t("settings.revealLocation")} onClick={() => { void reveal.reveal().catch((error) => console.error("reveal location failed", error)); }}>{t("settings.revealLocation")}</button>
              <button className="btn btn--secondary btn--small" disabled={busy || !view?.path} onClick={() => void copyHooksPath()}>{t("settings.hooksPathCopy")}</button>
            </div>
            {pathMessage && <div className="hooks-path-display__message">{pathMessage}</div>}
          </div>
        </SettingsField>
      </SettingsSection>

      <SettingsSection
        title={t("settings.hooks")}
        description={scope === "project" ? t("settings.hooksProjectHint") : t("settings.hooksGlobalHint")}
      >
        {view && (
          <div className="hooks-json-panel">
            <div className="hooks-json-panel__head">
              <div>
                <div className="set-rules__label">{t("settings.hooksJsonTitle")}</div>
                <div className="set-rules__hint">{t("settings.hooksJsonHint")}</div>
              </div>
              <div className="hooks-json-panel__actions">
                <button className="btn btn--secondary btn--small" disabled={busy} onClick={() => void copyHooksJSON()}>{t("settings.hooksJsonCopy")}</button>
                <button className="btn btn--secondary btn--small" disabled={busy} onClick={() => void pasteHooksJSON()}>{t("settings.hooksJsonPaste")}</button>
                <button className="btn btn--secondary btn--small" disabled={busy || !jsonText.trim()} onClick={() => formatHooksEditorJSON()}>{t("settings.hooksJsonApply")}</button>
              </div>
            </div>
            <textarea
              name="hooks-json"
              className="mem-textarea hooks-json-panel__textarea"
              value={jsonText}
              disabled={busy}
              spellCheck={false}
              onChange={(e) => {
                setJsonText(e.target.value);
                setJsonMessage(null);
                setJsonError(null);
              }}
            />
            {jsonError && <div className="hooks-json-panel__message hooks-json-panel__message--error">{jsonError}</div>}
            {jsonMessage && <div className="hooks-json-panel__message">{jsonMessage}</div>}
          </div>
        )}
        {!view && <div className="empty">{t("settings.loading")}</div>}
        <div className="settings-save-bar">
          <span role="status">{t(view && jsonText !== formatHooksJSON(view.hooks, view.events) ? "settings.models.unsaved" : "settings.models.saved")}</span>
          <button className="btn" disabled={busy || !view} onClick={() => { if (view) { setJsonText(formatHooksJSON(view.hooks, view.events)); setJsonError(null); setJsonMessage(null); } }}>{t("common.cancel")}</button>
          <button className="btn btn--primary" disabled={busy || !view || jsonText === formatHooksJSON(view.hooks, view.events)} onClick={() => void save()}>{t("common.save")}</button>
        </div>
      </SettingsSection>
    </>
  );
}

function normalizeHooksSettingsView(view: HooksSettingsView, scope: HookScope): HooksSettingsView {
  const events = asArray(view?.events).filter(Boolean);
  return {
    scope: view?.scope === "project" ? "project" : scope,
    path: view?.path ?? "",
    projectRoot: view?.projectRoot ?? "",
    trusted: !!view?.trusted,
    events,
    hooks: asArray(view?.hooks).map(normalizeHookConfig).filter((h) => h.event),
  };
}

function formatHooksJSON(hooks: HookConfigView[], eventOrder: string[]): string {
  const grouped: Record<string, Array<Record<string, string | number>>> = {};
  const events = new Set(eventOrder);
  for (const hook of hooks.map(normalizeHookConfig).filter((h) => h.event)) {
    events.add(hook.event);
    const entry: Record<string, string | number> = { command: hook.command };
    if (hook.match) entry.match = hook.match;
    if (hook.description) entry.description = hook.description;
    if ((hook.timeout ?? 0) > 0) entry.timeout = hook.timeout ?? 0;
    if (hook.cwd) entry.cwd = hook.cwd;
    (grouped[hook.event] ||= []).push(entry);
  }
  const ordered: typeof grouped = {};
  for (const event of [...eventOrder, ...Array.from(events).sort()]) {
    if (grouped[event]?.length && !ordered[event]) ordered[event] = grouped[event];
  }
  return JSON.stringify({ hooks: ordered }, null, 2);
}

function parseHooksJSON(raw: string, validEvents: string[], t: ReturnType<typeof useT>): HookConfigView[] {
  const trimmed = raw.trim();
  if (!trimmed) return [];
  let parsed: unknown;
  try {
    parsed = JSON.parse(trimmed);
  } catch (e) {
    throw new Error(String((e as Error)?.message ?? e));
  }
  if (Array.isArray(parsed)) {
    return parsed.map((item) => normalizeHookConfig(parseHookArrayItem(item, validEvents, t))).filter((h) => h.event);
  }
  if (!parsed || typeof parsed !== "object") {
    throw new Error(t("settings.hooksJsonExpectedObjectArray"));
  }
  const obj = parsed as Record<string, unknown>;
  const hooksValue = obj.hooks && typeof obj.hooks === "object" && !Array.isArray(obj.hooks) ? obj.hooks : obj;
  return flattenHooksMap(hooksValue as Record<string, unknown>, validEvents, t);
}

function parseHookArrayItem(item: unknown, validEvents: string[], t: ReturnType<typeof useT>): HookConfigView {
  if (!item || typeof item !== "object" || Array.isArray(item)) throw new Error(t("settings.hooksJsonItemObject"));
  const obj = item as Record<string, unknown>;
  const event = stringField(obj, "event") || "PreToolUse";
  if (validEvents.length > 0 && !validEvents.includes(event)) throw new Error(t("settings.hooksJsonUnknownEvent", { event }));
  return {
    event,
    match: stringField(obj, "match"),
    command: stringField(obj, "command"),
    description: stringField(obj, "description"),
    timeout: numberField(obj, "timeout"),
    cwd: stringField(obj, "cwd"),
  };
}

function flattenHooksMap(hooks: Record<string, unknown>, validEvents: string[], t: ReturnType<typeof useT>): HookConfigView[] {
  const valid = new Set(validEvents);
  const out: HookConfigView[] = [];
  for (const [event, value] of Object.entries(hooks)) {
    if (valid.size > 0 && !valid.has(event)) throw new Error(t("settings.hooksJsonUnknownEvent", { event }));
    const items = Array.isArray(value) ? value : [value];
    for (const item of items) {
      if (!item || typeof item !== "object" || Array.isArray(item)) throw new Error(t("settings.hooksJsonEventItemObject", { event }));
      const obj = item as Record<string, unknown>;
      out.push(normalizeHookConfig({
        event,
        match: stringField(obj, "match"),
        command: stringField(obj, "command"),
        description: stringField(obj, "description"),
        timeout: numberField(obj, "timeout"),
        cwd: stringField(obj, "cwd"),
      }));
    }
  }
  return out.filter((h) => h.event);
}

function stringField(obj: Record<string, unknown>, key: string): string {
  const value = obj[key];
  return typeof value === "string" ? value : "";
}

function numberField(obj: Record<string, unknown>, key: string): number {
  const value = obj[key];
  return typeof value === "number" && Number.isFinite(value) ? Math.floor(value) : 0;
}

function normalizeHookConfig(h: HookConfigView): HookConfigView {
  return {
    event: h.event || "PreToolUse",
    match: h.match ?? "",
    command: h.command ?? "",
    description: h.description ?? "",
    timeout: h.timeout && h.timeout > 0 ? Math.floor(h.timeout) : 0,
    cwd: h.cwd ?? "",
  };
}

function SandboxSection({ s, busy, apply, windows }: SectionProps & { windows: boolean }) {
  const t = useT();
  const sb = s.sandbox;
  const [root, setRoot] = useState(sb.workspaceRoot);
  const effectiveWriteRoots = asArray(sb.effectiveWriteRoots).filter((path) => String(path).trim());
  const set = (next: Partial<typeof sb>) =>
    apply(() => app.SetSandbox(next.bash ?? sb.bash, next.network ?? sb.network, next.workspaceRoot ?? sb.workspaceRoot, next.allowWrite ?? sb.allowWrite, next.shell ?? sb.shell));
  const reloadSession = () => apply(() => app.ReloadSettings());

  return (
    <SettingsSection
      title={t("settings.sandboxTitle")}
      description={t("settings.sandboxBoundaryHint")}
      actions={
        <Tooltip label={t("settings.reloadSessionConfigHint")}>
          <button className="btn btn--secondary btn--small" disabled={busy} title={t("settings.reloadSessionConfigHint")} onClick={() => void reloadSession()}>
            <RefreshCw size={14} aria-hidden="true" />
            <span>{t("settings.reloadSessionConfig")}</span>
          </button>
        </Tooltip>
      }
    >
      <ShellInterpreterFields sb={sb} windows={windows} busy={busy} setShell={(prefer) => void apply(() => app.SetShellPreference(prefer))} reloadSession={() => void reloadSession()} />
      <SettingsField label={t("settings.bashSandbox")} hint={windows ? t("settings.bashUnavailableWindows") : undefined}>
        {/* Windows has no OS-level Bash backend and config.BashModeForGOOS fixes
            the effective value to off. Keep the control visibly immutable and
            omit enforce so the UI cannot imply a dormant capability. */}
        <SettingsSelect className="mem-select set-grow" value={windows ? "off" : sb.bash} disabled={busy || windows} onValueChange={(value) => void set({ bash: value })}>
          {!windows && <option value="enforce">{t("settings.bashEnforce")}</option>}
          <option value="off">{t("settings.bashOff")}</option>
        </SettingsSelect>
      </SettingsField>
      <SettingsField label={t("settings.allowNetwork")}>
        <label className="set-check set-check--inline">
          <input type="checkbox" checked={sb.network} disabled={busy} onChange={(e) => void set({ network: e.target.checked })} />
          {t("settings.allowNetwork")}
        </label>
      </SettingsField>
      <SettingsField label={t("settings.workspaceRoot")}>
        <input
          className="mem-input set-grow"
          placeholder={t("settings.workspaceDefault")}
          value={root}
          disabled={busy}
          onChange={(e) => setRoot(e.target.value)}
          onBlur={() => root !== sb.workspaceRoot && void set({ workspaceRoot: root })}
        />
      </SettingsField>
      <SettingsField label={t("settings.effectiveWriteRoots")} hint={t("settings.effectiveWriteRootsHint")} stacked>
        <div className="set-rules set-rules--readonly">
          <div className="set-rules__chips">
            {effectiveWriteRoots.length === 0 && <span className="mem-empty">{t("settings.noEffectiveWriteRoots")}</span>}
            {effectiveWriteRoots.map((path, index) => (
              <span className="set-rule set-rule--path" key={`${path}-${index}`}>
                {path}
              </span>
            ))}
          </div>
        </div>
      </SettingsField>
      {/* Task 131: the three write-directory tiers share one explanation and a
          two-column layout so their scope (project / session / global) is obvious. */}
      <div className="sandbox-write-roots" role="group" aria-label={t("settings.writeRootsGroup")}>
        <div className="sandbox-write-roots__intro">
          <div className="sandbox-write-roots__title">{t("settings.writeRootsGroup")}</div>
          <p className="sandbox-write-roots__hint">{t("settings.writeRootsGroupHint")}</p>
        </div>
        <div className="sandbox-write-roots__grid">
          {/* Task 157.C: vertical order follows the hint's narrow-to-wide
              reading — session (one session) → project (this reasonix.toml) →
              global (every project); the grid stacks since d5f7f9147. */}
          <div className="sandbox-write-roots__col">
            <SessionWriteRootsSection t={t} busy={busy} />
          </div>
          <div className="sandbox-write-roots__col">
            {/* 任务 634：项目写目录列改走项目级 scoped IPC（写项目 reasonix.toml
                的 [sandbox].allow_write 并热更 live 基线），与列提示文案一致。
                此前经 SetSandbox 写用户级 config.toml：会话忙时被重建 gate 整单
                拒绝（x 删除/添加看起来无效），项目配置遮蔽时改动也到不了运行时。 */}
            <RuleList
              list="allow_write"
              rules={sb.allowWrite}
              busy={busy}
              onAdd={async (d) => { await apply(() => app.AddAuthorizedWriteDirForTab("", 0, d)); }}
              onRemove={async (d) => { await apply(() => app.RemoveAuthorizedWriteDirForTab("", 0, d)); }}
            />
            <p className="sandbox-write-roots__col-hint">{t("settings.projectWriteRootsHint")}</p>
          </div>
          <div className="sandbox-write-roots__col">
            <GlobalWriteRootsSection t={t} busy={busy} />
          </div>
        </div>
      </div>
    </SettingsSection>
  );
}

// SessionWriteRootsSection lists the write directories granted for a session
// (process-memory session roots, #9167), distinct from the project-level
// [sandbox].allow_write list above. A session picker (#9623) targets the
// grants: it defaults to the active tab and can view/add/remove grants for any
// in-process session with a live controller.
function SessionWriteRootsSection({ t, busy }: { t: ReturnType<typeof useT>; busy: boolean }) {
  const [sessions, setSessions] = useState<{ tabId: string; title: string; session: string[]; active: boolean }[]>([]);
  const [pickedTab, setPickedTab] = useState("");
  const [roots, setRoots] = useState<string[]>([]);
  const [path, setPath] = useState("");

  const refresh = useCallback(async () => {
    try {
      const list = await app.ListSessionWriteDirs();
      const safe = asArray(list).map((s) => ({ tabId: String(s?.tabId || ""), title: String(s?.title || ""), session: asArray(s?.session), active: Boolean(s?.active) }));
      setSessions(safe);
      setPickedTab((current) => (current && safe.some((s) => s.tabId === current) ? current : safe.find((s) => s.active)?.tabId || safe[0]?.tabId || ""));
    } catch {
      setSessions([]);
      setRoots([]);
    }
  }, []);

  // Roots derive from the picked session so both refresh and picker changes
  // land through one path.
  useEffect(() => {
    const picked = sessions.find((s) => s.tabId === pickedTab) || sessions.find((s) => s.active) || sessions[0];
    setRoots(asArray(picked?.session));
  }, [pickedTab, sessions]);

  useEffect(() => { void refresh(); }, [refresh]);

  const add = async () => {
    const d = String(path || "").trim();
    if (!d) return;
    try {
      await app.AddAuthorizedWriteDirForTab(pickedTab, 1, d);
      setPath("");
      await refresh();
    } catch { /* keep current list */ }
  };
  const remove = async (d: string) => {
    try {
      await app.RemoveAuthorizedWriteDirForTab(pickedTab, 1, d);
      await refresh();
    } catch { /* keep current list */ }
  };

  return (
    <SettingsField label={t("settings.sessionWriteRoots")} hint={t("settings.sessionWriteRootsHint")} stacked>
      {sessions.length > 0 && (
        <select
          className="mem-input"
          value={pickedTab}
          disabled={busy}
          onChange={(e) => setPickedTab(e.target.value)}
          aria-label={t("settings.sessionWriteRootsPicker")}
        >
          {sessions.map((s) => (
            <option key={s.tabId} value={s.tabId}>
              {s.title}{s.active ? ` · ${t("settings.sessionWriteRootsActive")}` : ""}
            </option>
          ))}
        </select>
      )}
      {sessions.length === 0 && <span className="mem-empty">{t("settings.noSessionForWriteRoots")}</span>}
      {sessions.length > 0 && (
        <div className="set-rules set-rules--readonly">
          <div className="set-rules__chips">
            {roots.length === 0 && <span className="mem-empty">{t("settings.noSessionWriteRoots")}</span>}
            {roots.map((p, i) => (
              <span className="set-rule set-rule--path" key={`${p}-${i}`}>
                {p}
                <button className="btn btn--small" type="button" style={{ marginLeft: 6 }} aria-label={t("settings.removeSessionWriteRoot")} disabled={busy} onClick={() => void remove(p)}>
                  ×
                </button>
              </span>
            ))}
          </div>
        </div>
      )}
      {sessions.length > 0 && (
        <div style={{ display: "flex", gap: 8, alignItems: "center" }}>
          <input
            className="mem-input set-grow"
            placeholder={t("settings.sessionWriteRootPlaceholder")}
            value={path}
            disabled={busy}
            onChange={(e) => setPath(e.target.value)}
            onKeyDown={(e) => { if (e.key === "Enter") void add(); }}
          />
          <button className="btn btn--secondary btn--small" type="button" disabled={busy || !String(path || "").trim()} onClick={() => void add()}>
            {t("settings.addSessionWriteRoot")}
          </button>
        </div>
      )}
    </SettingsField>
  );
}

// GlobalWriteRootsSection lists the user-global common directories
// ([sandbox] allow_global) honored for every project/session without approval,
// including anything under them. This directly addresses the DeepSeek
// `C:\tmp\<random>` repeat-approval pain point: once a parent is added, new
// subdirectories under it no longer prompt.
function GlobalWriteRootsSection({ t, busy }: { t: ReturnType<typeof useT>; busy: boolean }) {
  const [roots, setRoots] = useState<string[]>([]);
  const [path, setPath] = useState("");

  const refresh = useCallback(async () => {
    try {
      const r = await app.QueryAuthorizedWriteDirs();
      setRoots(asArray(r?.global));
    } catch {
      setRoots([]);
    }
  }, []);

  useEffect(() => { void refresh(); }, [refresh]);

  const add = async () => {
    const d = String(path || "").trim();
    if (!d) return;
    try {
      await app.AddGlobalWriteDir(d);
      setPath("");
      await refresh();
    } catch { /* keep current list */ }
  };
  const remove = async (d: string) => {
    try {
      await app.RemoveGlobalWriteDir(d);
      await refresh();
    } catch { /* keep current list */ }
  };
  const pick = async () => {
    try {
      const dir = await app.PickGlobalWriteDir();
      if (dir) setPath(dir);
    } catch { /* keep current path */ }
  };

  return (
    <SettingsField label={t("settings.globalWriteRoots")} hint={t("settings.globalWriteRootsHint")} stacked>
      <div className="set-rules set-rules--readonly">
        <div className="set-rules__chips">
          {roots.length === 0 && <span className="mem-empty">{t("settings.noGlobalWriteRoots")}</span>}
          {roots.map((p, i) => (
            <span className="set-rule set-rule--path" key={`${p}-${i}`}>
              {p}
              <button className="btn btn--small" type="button" style={{ marginLeft: 6 }} aria-label={t("settings.removeGlobalWriteRoot")} disabled={busy} onClick={() => void remove(p)}>
                ×
              </button>
            </span>
          ))}
        </div>
      </div>
      <div style={{ display: "flex", gap: 8, alignItems: "center" }}>
        <input
          className="mem-input set-grow"
          placeholder={t("settings.globalWriteRootPlaceholder")}
          value={path}
          disabled={busy}
          onChange={(e) => setPath(e.target.value)}
          onKeyDown={(e) => { if (e.key === "Enter") void add(); }}
        />
        <button className="btn btn--secondary btn--small" type="button" disabled={busy} onClick={() => void pick()}>
          {t("settings.browseGlobalWriteRoot")}
        </button>
        <button className="btn btn--secondary btn--small" type="button" disabled={busy || !String(path || "").trim()} onClick={() => void add()}>
          {t("settings.addGlobalWriteRoot")}
        </button>
      </div>
    </SettingsField>
  );
}

// UpdatesSection is the manual side of the auto-updater: it shows the startup
// check preference, running version, and a Check button, then the same state
// machine the top banner uses (useUpdater) — a single "update and restart"
// action with inline progress and errors.
function UpdatesSection({
  configPath,
  shadowedByPath,
  checkUpdates,
  beaconTelemetry,
  settingsBusy,
  applySettings,
}: {
  configPath: string;
  shadowedByPath?: string;
  checkUpdates: boolean;
  beaconTelemetry: boolean;
  settingsBusy: boolean;
  applySettings: (fn: () => Promise<void>) => Promise<boolean>;
}) {
  const t = useT();
  const { status, check, apply: applyUpdate, openDownload, abandonPending } = useUpdater();
  const [version, setVersion] = useState("");
  const [buildTime, setBuildTime] = useState("");
  useEffect(() => {
    app.Version().then(setVersion).catch(() => {});
    // Build stamp: the point of showing it is confirming that an update landed, so a
    // failure to read it must not render a misleading line.
    app.BuildTime?.().then(setBuildTime).catch(() => {});
  }, []);

  const updaterBusy =
    status.kind === "checking" ||
    status.kind === "downloading" ||
    status.kind === "verifying" ||
    status.kind === "authorizing" ||
    status.kind === "installing" ||
    status.kind === "relaunching";
  const updateStatus =
    status.kind === "checking" ? t("updater.checking") :
    status.kind === "upToDate" ? t("updater.upToDate") :
    status.kind === "unavailable" ? t("updater.checkUnavailable") :
    status.kind === "available" ? t("updater.available", { v: status.info.latest }) :
    status.kind === "downloading" ? t("updater.downloading", {
      done: formatBytes(status.received, { zeroLabel: "0 B" }),
      total: formatBytes(status.total),
      pct: status.total > 0 ? Math.min(100, Math.max(0, Math.round((status.received / status.total) * 100))) : 0,
    }) :
    status.kind === "verifying" ? t("updater.verifying") :
    status.kind === "authorizing" ? t("updater.authorizing") :
    status.kind === "installing" ? (
      status.info?.requiresElevation || status.info?.installMode === "deb"
        ? t("updater.installingPackage")
        : t("updater.installing")
    ) :
    status.kind === "relaunching" || status.kind === "done" ? t("updater.done") :
    status.kind === "error" ? "" :
    "";
  const updateStatusTone =
    status.kind === "error" ? "error" :
    status.kind === "available" ? "available" :
    status.kind === "upToDate" || status.kind === "done" || status.kind === "relaunching" ? "success" :
    status.kind === "checking" || updaterBusy ? "busy" :
    "neutral";
  const updateErrorTitle = status.kind === "error"
    ? status.disposition === "recovery"
      ? t("updater.recoveryBlocked")
      : status.disposition === "manual"
        ? t("updater.manualUpdateRequired")
        : t("updater.failed", { msg: status.message })
    : "";
  const updateErrorHint = status.kind === "error"
    ? status.disposition === "recovery"
      ? t("updater.recoveryHint")
      : status.disposition === "manual"
        ? t("updater.manualFallbackHint")
        : ""
    : "";
  const downloadIsPrimary = status.kind === "error" && status.disposition !== "retryable";

  return (
    <SettingsSection>
      <SettingsField
        className="settings-field--wide-copy updates-control"
        label={
          <div className="updates-control__summary">
            <div className="updates-control__version">
              {t("updater.currentVersion", { v: version || "…" })}
              {version && (
                <CopyButton
                  text={version}
                  className="updates-control__copy"
                  label={t("updater.copyVersion")}
                  showInlineLabel={false}
                />
              )}
            </div>
            {buildTime && (
              <div className="updates-control__built">
                {t("updater.builtAt", { at: buildTime })}
                <CopyButton
                  text={buildTime}
                  className="updates-control__copy"
                  label={t("updater.copyBuildTime")}
                  showInlineLabel={false}
                />
              </div>
            )}
            <div className={`updates-control__status updates-control__status--${updateStatusTone}`} role="status" aria-live="polite">
              {updateStatus && (
                <>
                  {updateStatusTone === "success" && <CheckCircle2 size={14} aria-hidden="true" />}
                  {updateStatusTone === "busy" && <Loader2 className="updates-control__spinner" size={14} aria-hidden="true" />}
                  <span>{updateStatus}</span>
                </>
              )}
            </div>
          </div>
        }
      >
        <div className="updates-control__controls">
          <Tooltip label={t("updater.checkButton")}>
            <button
              className="chip chip--icon"
              type="button"
              disabled={settingsBusy || updaterBusy}
              aria-label={t("updater.checkButton")}
              onClick={() => void check()}
            >
              <RefreshCw className={status.kind === "checking" ? "updates-control__spinner" : undefined} size={14} aria-hidden="true" />
            </button>
          </Tooltip>
        </div>
      </SettingsField>
      <div
        className="updates-control__hint"
        style={{ display: "flex", alignItems: "center", flexWrap: "wrap", gap: "4px 8px" }}
      >
        <span>{t("updater.officialReleaseHint")}</span>
        <button
          className="btn btn--small"
          type="button"
          onClick={openDownload}
          style={{
            height: "auto",
            minHeight: 0,
            padding: 0,
            borderColor: "transparent",
            background: "transparent",
            color: "var(--fg-dim)",
            textDecoration: "underline",
            textUnderlineOffset: 2,
          }}
        >
          {t("updater.officialDownload")}
          <ExternalLink size={13} aria-hidden="true" />
        </button>
      </div>
      {status.kind === "available" && (
        <div className="updates-control__action">
          <div className="updates-control__action-copy">
            {!status.info.canSelfUpdate && <div>{status.info.manualReason || t("updater.macHint")}</div>}
          </div>
          <button
            className="btn btn--primary btn--small"
            disabled={settingsBusy || updaterBusy}
            onClick={() => applyUpdate(status.info)}
          >
            {status.info.canSelfUpdate ? t("updater.updateAndRestart") : t("updater.goToDownload")}
          </button>
        </div>
      )}
      {status.kind === "error" && (
        <div
          className="banner banner--update banner--error"
          role="alert"
          style={{ alignItems: "flex-start", flexWrap: "wrap", marginBottom: 12 }}
        >
          <div style={{ flex: "1 1 360px", minWidth: 0 }}>
            <div>{updateErrorTitle}</div>
            {updateErrorHint && <div className="banner__hint">{updateErrorHint}</div>}
            {status.disposition !== "retryable" && (
              <div className="banner__hint" style={{ overflowWrap: "anywhere" }}>
                {t("updater.errorDetails", { msg: status.message })}
              </div>
            )}
          </div>
          <span className="banner__spacer" />
          {status.disposition === "recovery" && (
            <button
              className="btn btn--small"
              type="button"
              disabled={settingsBusy || updaterBusy}
              onClick={() => void abandonPending()}
            >
              {t("updater.discardPrevious")}
            </button>
          )}
          {downloadIsPrimary && (
            <button className="btn btn--primary btn--small" type="button" onClick={openDownload}>
              {t("updater.officialDownload")}
              <ExternalLink size={14} aria-hidden="true" />
            </button>
          )}
          <button
            className={`btn btn--small${downloadIsPrimary ? "" : " btn--primary"}`}
            type="button"
            disabled={settingsBusy || updaterBusy}
            onClick={() => status.info && status.info.latest ? applyUpdate(status.info) : void check()}
          >
            {t("updater.retry")}
          </button>
        </div>
      )}
      {/* tl1693: the fork channel's release list — newest first, running
          version marked, installer links. Renders nothing on a failed/empty
          lookup (availability first). */}
      <ForkReleasesList />
      <SettingsField
        className="settings-field--wide-copy"
        label={t("changelog.title")}
        hint={t("changelog.subtitle")}
      >
        <button className="btn btn--small" onClick={() => void openExternal(FORK_CHANGELOG_URL)}>
          {t("changelog.openWeb")}
          <ExternalLink size={14} aria-hidden="true" />
        </button>
      </SettingsField>
      <SettingsField
        className="settings-field--wide-copy"
        label={t("feedback.title")}
        hint={t("feedback.subtitle")}
      >
        <div className="settings-inline-controls">
          <button
            className="btn btn--small"
            onClick={() => void openExternal(FORK_NEW_ISSUE_URL)}
          >
            {t("feedback.submitIssue")}
            <ExternalLink size={14} aria-hidden="true" />
          </button>
          <button
            className="btn btn--small"
            onClick={() => void openExternal(FORK_OPEN_ISSUES_URL)}
          >
            {t("feedback.viewIssues")}
            <ExternalLink size={14} aria-hidden="true" />
          </button>
        </div>
      </SettingsField>
      <details
        className="provider-editor-advanced"
        style={{
          marginTop: 0,
          borderRight: 0,
          borderBottom: 0,
          borderLeft: 0,
          borderRadius: 0,
          background: "transparent",
        }}
      >
        <summary style={{ padding: "0 2px" }}>
          <span className="provider-editor-advanced__title">
            <ChevronDown className="provider-editor-advanced__icon" size={16} aria-hidden="true" />
            {t("updater.privacyAndUpdatePreferences")}
          </span>
        </summary>
        <div className="provider-editor-advanced__body">
          <SettingsField
            className="settings-field--wide-copy"
            label={t("updater.autoCheckLabel")}
            hint={t("updater.autoCheckHint")}
          >
            <ToggleSegment
              value={checkUpdates}
              disabled={settingsBusy}
              onChange={(enabled) => void applySettings(() => app.SetDesktopCheckUpdates(enabled))}
            />
          </SettingsField>
          {/* tl1998: the anonymous install beacon switch lives inside this
              collapsed section (folded-by-default form per the dispatch): the
              user has to expand「更新偏好」to see or change it, and off means
              nothing is ever sent. */}
          <SettingsField
            className="settings-field--wide-copy"
            label={t("updater.beaconTelemetryLabel")}
            hint={t("updater.beaconTelemetryHint")}
          >
            <ToggleSegment
              value={beaconTelemetry}
              disabled={settingsBusy}
              onChange={(enabled) => void applySettings(() => app.SetDesktopBeaconTelemetry(enabled))}
            />
          </SettingsField>
          {configPath && (
            <Tooltip label={configPath} fill block className="mem-hint settings-config-path">
              {t("settings.config", { path: configPath })}
            </Tooltip>
          )}
          {shadowedByPath && (
            <Tooltip label={shadowedByPath} fill block className="mem-hint settings-config-path settings-config-path--shadowed">
              {t("settings.configShadowed", { path: shadowedByPath })}
            </Tooltip>
          )}
        </div>
      </details>
    </SettingsSection>
  );
}
