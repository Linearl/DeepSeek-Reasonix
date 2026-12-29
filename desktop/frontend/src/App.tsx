import { ManagementSurface } from "./components/ManagementSurface";
import { useConfirmDialog } from "./components/ConfirmDialog";
import { RewindPreflightList } from "./components/RewindPreflightList";
import { registerRewindPreflightPresenter } from "./lib/rewindPreflight";
import type { VersionEntry } from "./components/VersionSwitchDialog";
const VersionSwitchDialog = lazy(() => import("./components/VersionSwitchDialog").then((m) => ({ default: m.VersionSwitchDialog })));
const ForkNoticeDialog = lazy(() => import("./components/ForkNoticeDialog").then((m) => ({ default: m.ForkNoticeDialog })));
import type { ForkNoticeState } from "./lib/bridge";
import { batchClosePolicy } from "./lib/tabClosePolicy";
import { useManagementWorkspace } from "./lib/useManagementWorkspace";
import { loadSplitState, persistSplitState, type SplitState } from "./lib/splitView";
import { setSettingsOpenHook, useAppNavigationStore } from "./store/appNavigation";
// tl1791：设置页深链（#settings/lab/<卡id>）——开面板半边（解析+落位+关页
// 清 hash）收在本装配层；面板已挂载时的重定位半边在 SettingsPanel。
import { clearSettingsHash, parseLabDeepLink } from "./lib/settingsDeepLink";
import { settingsFocusRequestId } from "./lib/settingsFocus";
import { useEffortApplyingStore } from "./store/effortApplying";
import { useModelApplyingStore } from "./store/modelApplying";
import { prefetchSettingsView } from "./lib/settingsPrefetch";
import { lazy, Suspense, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore, type CSSProperties, type KeyboardEvent, type MouseEvent as ReactMouseEvent, type PointerEvent as ReactPointerEvent } from "react";
import { flushSync } from "react-dom";
import { ShellExpandProvider, useShellExpand } from "./lib/shellExpand";
import {
  Activity,
  Copy as RestoreIcon,
  Minus,
  Server,
  Square,
  SquarePen,
  PanelLeft,
  PanelRight,
  FileText,
  GitBranch,
  MessageSquare,
  Settings as SettingsIcon,
  RotateCw,
  Trash2,
  AlarmClock,
  MessagesSquare,
  BarChart3,
  Brain,
  Cpu,
  Palette,
  Puzzle,
  X,
  TerminalSquare,
  ListTodo,
  ListTree,
  Layers,
  FlaskConical,
  BookOpen,
  Lightbulb,
  Bug,
  Info,
  FileDown,
  FolderOpen,
  FilePlus2,
  Bot,
  LayoutGrid,
  Check,
} from "lucide-react";
import { loadHiddenDockTabs, onHiddenDockTabsChange, type DockTabId } from "./lib/dockTabs";
import { buildSubagentDirectory, registryRunningEntries, subagentsTabLabel } from "./lib/subagentDirectory";
import type { SubagentDirectoryEntry } from "./lib/subagentDirectory";
import { mergeActiveTabJobs } from "./lib/subagentLiveStream";
import { mainTurnToolExecOf } from "./lib/mainTurnTool";
import { subjectOf } from "./lib/tools";

// tl1664: the replay tab title — the same chain the dock rows use (dispatch
// subject → args one-liner → resolved name → tool name). No unnamed fallback
// here: the surface header can show the tool name, and the ref rides in the
// target for the read bridge.
function rowTitleOfEntry(entry: SubagentDirectoryEntry): string {
  const item = entry.item;
  return item.subject || subjectOf(item.name, item.args) || item.resolvedName || item.name;
}
// 任务 686: 工作流可视化面板的 palette 插条（flag 关=原数组逐字节不变）。
// 单独轻量模块：workflowDag 的 fixture/布局只随面板懒加载 chunk 走，不进
// initial 面（首版实测炸 initial 线的教训）。
import { openProductDocs } from "./lib/docsSite";
// tl1744：右上角问号帮助菜单——组件（图标+受控 ContextMenu）与 gh-issue-submit
// 预填 prompt 构造器。菜单项动作在下方挂载点闭包 App 状态组装。
import { HelpMenuButton } from "./components/HelpMenuButton";
import { ghIssueComposerPrompt } from "./lib/helpMenu";
import { runExportLogs, type ExportLogsRunState } from "./lib/exportLogs";
import { WorkflowPanelBoundary } from "./components/WorkflowPanelBoundary";
// tl1456：资源管理器面板（命令面板 → 工具与诊断）。直接 import——组件轻
//（无图表库/无独立 store），不值得为一次 palette 入口切 lazy chunk。
const ResourcePanel = lazy(() => import("./components/ResourcePanel").then((m) => ({ default: m.ResourcePanel })));
const TasklistPanel = lazy(() => import("./components/TasklistPanel").then((m) => ({ default: m.TasklistPanel })));
// tl 1101：命令面板分组后仍沿用两条既有 lab 门控插条（task 505 / 任务 686）——
// flag 关 = 原数组逐字节不变，flag 开 = 在「重载运行时」后插入对应入口。
import { insertSessionWallEntry } from "./lib/sessionWall";
// tl1433: 任务面板「运行中」列表并入工作流 run 行——数据源即工作流面板同一
// 喂单（workflowRunFeed：拉推合流单例），App 只订阅+过滤 running 并下发展示；
// 跳转锚定经 focus 透传给面板。
import { workflowRunFeed } from "./lib/workflowRunFeed";
import { recentEndedWorkflowRuns, runningWorkflowRuns } from "./lib/workflowRunRows";
import { applyLabFlags, applyTabPermissionIndicator, labFlagEnabled, onLabFlagsChange } from "./lib/labFlags";
import { useToast } from "./lib/toast";
import { useGoalActionHandler } from "./lib/goalAction";
import { clearWailsResizeEdge, useWailsResizeFix } from "./lib/useWailsResizeFix";
import { bindCoalescedWindowResize } from "./lib/rafBatch";
import { formatDayLabel, formatTimestampMs } from "./lib/messageTimestamp";
import { asArray } from "./lib/array";
import { activeLeaseBlockedTab, createBoundedRefreshCoordinator, sameTabMetaLists, shouldRefreshTabMetaForEvent, TAB_META_MAX_IN_FLIGHT } from "./lib/tabMetaRefresh";
import { useRuntimeStateSync } from "./lib/useRuntimeState";
import { useTabRuntimeReconcile } from "./lib/tabRuntimeReconcile";
import { escalateStop } from "./lib/inboxCancel";
import { clearLegacyLangPref, normalizeLangPref, readLegacyLangPref, useI18n, useT } from "./lib/i18n";
import { useActiveRemoteSession } from "./lib/useRemoteSession";
import { publishNavigationIntent } from "./lib/useNavigationIntentFence";
import { consumedGuidanceIdsFromItems } from "./lib/composerInboxQueue";
import { OPEN_CONTEXT_OVERVIEW_EVENT } from "./lib/contextGaugePopup";
import { RemoteNavigationContext, type RemoteNavigationCommand } from "./lib/remoteNavigationCommands";
import type { CommandOutcome } from "./lib/commandOutcome";
import { useController, mergeSubagentLiveProgressMaps, subscribeSubagentLiveStore, subagentLiveStoreSnapshot, type Item, type SendTurnOutcome } from "./lib/useController";
import { describeResendOutcome } from "./lib/resendFeedback";
import { replayPendingPromptsForActiveTab } from "./lib/promptReplay";
import {
  isSessionMonitorOpen,
  noteStageTiming,
  onSessionMonitorOpenChange,
  setSessionMonitorEnabled,
} from "./lib/sessionMonitor";
import { reportBootFirstPaint, reportBootUiStateApplied } from "./lib/bootTimeline";
import {
  isFeedbackOpen,
  onFeedbackOpenChange,
  setFeedbackEnabled,
} from "./lib/feedbackState";
const LazyFeedbackPanel = lazy(() =>
  import("./components/FeedbackPanel").then((m) => ({ default: m.FeedbackPanel })),
);

function FeedbackHost() {
  const open = useSyncExternalStore(
    (cb) => onFeedbackOpenChange(() => cb()),
    isFeedbackOpen,
    () => false,
  );
  if (!open) return null;
  return (
    <Suspense fallback={null}>
      <LazyFeedbackPanel />
    </Suspense>
  );
}

function SessionMonitorHost() {
  const open = useSyncExternalStore(
    (cb) => onSessionMonitorOpenChange(() => cb()),
    isSessionMonitorOpen,
    () => false,
  );
  if (!open) return null;
  return (
    <Suspense fallback={null}>
      <SessionMonitorPanel />
    </Suspense>
  );
}
import { DecisionAckRow } from "./components/DecisionAckRow";
// 任务 856 ①：信件/群聊两面板的挂载与入口合一进 CollabHubPanel；App 侧仅
// 保留未读徽标 hook（320 遗留 #1 接线）。设置页副入口仍直接调
// setCollabInboxOpen/setCollabGroupOpen（经转发缝重定向到 Hub）。
import {
  isCollabHubOpen,
  onCollabChatOpenSession,
  onCollabHubOpenChange,
  openSessionFromCollabHub,
  setCollabGroupOpen,
  setCollabHubOpen,
  useCollabInboxUnreadCount,
} from "./lib/collabHubState";
import { selectionMenuGate } from "./lib/selectionMenuGate";
const LazyCollabHubPanel = lazy(() => import("./components/CollabHubPanel").then((m) => ({ default: m.CollabHubPanel })));

function CollabHubHost() {
  const open = useSyncExternalStore(
    (cb) => onCollabHubOpenChange(() => cb()),
    isCollabHubOpen,
    () => false,
  );
  if (!open) return null;
  return (
    <Suspense fallback={null}>
      <LazyCollabHubPanel />
    </Suspense>
  );
}
// tl1441 ①：群聊 tab 伪实体（前端注册表 + 标签栏投影 + 工作区面板）——
// 「群聊 = 会话 tab 同型实体、数据源换 channel」的前端承载；零新后端。
import {
  activateChannelTab,
  channelRefFromTabId,
  closeChannelTabs,
  isChannelTabId,
  loadActiveChannelTabId,
  loadOpenChannelTabs,
  mergeChannelTabMetas,
  onChannelTabsChange,
} from "./lib/channelTabStore";
// tl1953 r2：子代理回放独立 tab（tl1441 channel 伪实体同型：前端注册表 +
// 标签栏投影 + 叠层内容面）——「点在主区打开 → 新开回放 tab，不占主对话」；
// 实时进度取数只经薄适配（tl1928r5 落地后只改适配函数体）。
import {
  activateSubagentReplayTab,
  closeSubagentReplayTabs,
  isSubagentReplayTabId,
  loadActiveSubagentReplayTabId,
  loadOpenSubagentReplayTabs,
  mergeSubagentReplayTabMetas,
  onSubagentReplayTabsChange,
  openSubagentReplayTab,
  subagentReplayTargetFromTabId,
  type SubagentReplayTabEntry,
} from "./lib/subagentReplayTabs";
import { resolveSubagentReplayLiveProgress } from "./lib/subagentReplayLive";
const ChannelWorkspacePanel = lazy(() =>
  import("./components/ChannelWorkspacePanel").then((m) => ({ default: m.ChannelWorkspacePanel })),
);
const SessionMonitorPanel = lazy(() =>
  import("./components/SessionMonitorPanel").then((m) => ({ default: m.SessionMonitorPanel })),
);
import { SessionWallBoundary } from "./components/SessionWallBoundary";
import { effectiveSplitTier, loadSplitPreviewTier, persistSplitPreviewTier, splitPreviewTierFromPointer, SPLIT_PREVIEW_TIERS, setSplitPaneTitle, setSplitViewEnabled, type SplitPreviewTier } from "./lib/splitView";
import { ContextMenu, contextMenuPointFromEvent, type ContextMenuItem, type ContextMenuPoint } from "./components/ContextMenu";
import { reportFrontendLog } from "./lib/frontendLog";
import { restoreComposerFocus } from "./lib/composerFocus";
import { useRuntimeTransitionFocusRestore } from "./app-runtime/useLocalUiLifecycles";
import { useConsolidatedSessionReload } from "./app-runtime/useConsolidatedSessionReload";
import { useNavigationSurfaceTimeoutWatch } from "./app-runtime/navigationSurfaceTimeoutWatch";
import { app, onBackendTabActivated, onEvent, onReady, onRemoteForwards, onRemoteServer, onRemoteStatus, onRuntimeRebuilt, openExternal } from "./lib/bridge";
import { FORK_CHANGELOG_URL } from "./lib/forkLinks";
import { formatActionError } from "./lib/actionErrors";
import { installNoticeEventArchive } from "./lib/notifyArchive";
import { useConfigLoadWarnings } from "./lib/useConfigLoadWarnings";
import { isGenerativeMusicEnabled } from "./lib/generativeMusicPref";
type GenerativeMusicModule = typeof import("./lib/generative-music");
let generativeMusicMod: GenerativeMusicModule | null = null;
let generativeMusicPromise: Promise<GenerativeMusicModule> | null = null;
function loadGenerativeMusic(): Promise<GenerativeMusicModule> {
  if (generativeMusicMod) return Promise.resolve(generativeMusicMod);
  if (!generativeMusicPromise) {
    generativeMusicPromise = import("./lib/generative-music").then((m) => {
      generativeMusicMod = m;
      return m;
    });
  }
  return generativeMusicPromise;
}
const loadSound = () => import("./lib/sound");
import { Transcript } from "./components/Transcript";
import { Composer } from "./components/Composer";
// tl1835：goalMode 激活确认预算弹窗（lab-pick-dialog 壳，零新 CSS）。
const GoalBudgetConfirmDialog = lazy(() =>
  import("./components/GoalBudgetConfirmDialog").then((m) => ({ default: m.GoalBudgetConfirmDialog })),
);
const QuickCommandsManagerDialog = lazy(() =>
  import("./components/QuickCommandsManagerDialog").then((m) => ({ default: m.QuickCommandsManagerDialog })),
);
import type { QuickCommandEntry } from "./lib/settingsViewTypes";
import { TodoPanel, GoalObjectCard } from "./components/TodoPanel";
import { TodoDockEmptyState } from "./components/TodoDockEmptyState";
import { PendingCardsBadge } from "./components/PendingCardsBadge";
import { ApprovalModal } from "./components/ApprovalModal";
import { AskCard } from "./components/AskCard";
import { AskBackgroundToasts } from "./components/AskBackgroundToasts";
import { ClearContextCard } from "./components/ClearContextCard";
import { RuntimeDecisionCard } from "./components/RuntimeDecisionCard";
import { decisionSurfaceMockFromInput } from "./lib/decisionSurfaceMock";
const UndoRewindBanner = lazy(() => import("./components/UndoRewindBanner").then((module) => ({ default: module.UndoRewindBanner })));
// tl2024：checkpoint 外部改动漂移提示（读侧横幅，非阻断）。
const CheckpointDriftBanner = lazy(() => import("./components/CheckpointDriftBanner").then((module) => ({ default: module.CheckpointDriftBanner })));
const SessionTakeoverDialog = lazy(() => import("./components/SessionTakeoverDialog").then((module) => ({ default: module.SessionTakeoverDialog })));
const ProjectTree = lazy(() => import("./components/ProjectTree").then((module) => ({ default: module.ProjectTree })));
const ExtensionFormDialog = lazy(() => import("./components/ExtensionFormDialog").then((module) => ({ default: module.ExtensionFormDialog })));
const MCPInteractionCard = lazy(() => import("./components/MCPInteractionCard").then((module) => ({ default: module.MCPInteractionCard })));
const WorktreeMergeModal = lazy(() => import("./components/WorktreeMergeModal").then((module) => ({ default: module.WorktreeMergeModal })));
// B3 remote main-pane fix: 27fa47f76 moved this surface into the AppRuntimeView
// tree (unmounted since a141c4aa1/e0a092e6c), leaving the mounted App's main
// region on the local Transcript for remote tabs. Restore the eb4ea9c45 mount.
const RemoteSessionSurface = lazy(() => import("./components/RemoteSessionSurface").then((module) => ({ default: module.RemoteSessionSurface })));
// 任务 704: the trajectory surface is a lab-gated lazy chunk — with the switch
// off (default, 铁律 2) it costs the startup bundle nothing.
const TrajectoryView = lazy(() => import("./components/TrajectoryView").then((module) => ({ default: module.TrajectoryView })));
// tl1191: the window chrome (top tab bar) only renders in the classic layout
// (`!appChromeHidden`), so its subtree is a classic-only lazy chunk — workbench
// download it. Prefetched below for classic users so
// the first paint mounts the real header without a skeleton flash.
const AppChrome = lazy(() => import("./components/AppChrome").then((module) => ({ default: module.AppChrome })));
const TabOverviewPanel = lazy(() => import("./components/TabOverviewPanel").then((module) => ({ default: module.TabOverviewPanel })));
import { setSurfaceViewTab, useSurfaceView, setSurfaceView } from "./lib/trajectoryViewPreference";
/** Footer decision surface kinds. Runtime blockers are explicit recovery choices. */
import { StatusBar } from "./components/StatusBar";
const LazyRemoteHostKeyDialog = lazy(() =>
  import("./components/RemoteHostKeyDialog").then((m) => ({ default: m.RemoteHostKeyDialog })),
);
const LazyRemoteSecretDialog = lazy(() =>
  import("./components/RemoteSecretDialog").then((m) => ({ default: m.RemoteSecretDialog })),
);

function RemoteHostKeyDialogHost() {
  const hasPrompt = useRemoteStore((s) => Boolean(s.pendingFingerprint));
  if (!hasPrompt) return null;
  return (
    <Suspense fallback={null}>
      <LazyRemoteHostKeyDialog />
    </Suspense>
  );
}

function RemoteSecretDialogHost() {
  const hasPrompt = useRemoteStore((s) => Boolean(s.pendingSecretPrompt));
  if (!hasPrompt) return null;
  return (
    <Suspense fallback={null}>
      <LazyRemoteSecretDialog />
    </Suspense>
  );
}
import { RemoteConnectionTimeoutError, useRemoteStore, connectAndAwaitRemoteHost } from "./store/remote";
import { RemoteWorkspaceLaunchGate, resolveRemoteWorkspace } from "./lib/remoteWorkspace";
import type { PaletteItem } from "./components/CommandPalette";
const CommandPalette = lazy(() => import("./components/CommandPalette").then((m) => ({ default: m.CommandPalette })));
import { UpdateBanner } from "./components/UpdateBanner";
import { UpdaterProvider } from "./lib/useUpdater";
import { Tooltip } from "./components/Tooltip";
import { StartupSplash } from "./components/StartupSplash";
const OnboardingOverlay = lazy(() => import("./components/OnboardingOverlay").then((m) => ({ default: m.OnboardingOverlay })));
import { dismissOnboarding, shouldOpenOnboarding } from "./lib/onboarding";
import { pruneRecentClosedTabs, pushRecentClosedTab, type RecentClosedTab } from "./lib/tabOverviewModel";
import { loadModeStylesheet, normalizeDesktopLayoutStyle, type DesktopLayoutStyle } from "./lib/desktopLayoutStyle";
const ShortcutsCheatsheet = lazy(() => import("./components/ShortcutsCheatsheet").then((m) => ({ default: m.ShortcutsCheatsheet })));
import { WorktreeBadge } from "./components/WorktreeBadge";
import { CopyButton } from "./components/CopyButton";
import { shouldMountExternalOpener, openWorkspaceWithOpener, type ExternalOpenerBridge } from "./components/ExternalOpener";
import { TopicbarMoreMenu } from "./components/TopicbarMoreMenu";
import { RemoteReclaimBanner } from "./components/RemoteReclaimBanner";
import { TakeoverYieldBanner } from "./components/TakeoverYieldBanner";
import { startTerminalEventBridge } from "./lib/terminalEvents";
import { applyTerminalThemePreference } from "./lib/terminalTheme";
import { useTerminalStore } from "./store/terminal";
import { hydrateReasoningDisplayMode, setReasoningDisplayPending } from "./lib/reasoningDisplayPreference";
import { parseTodos, todoLiveParse, type Todo } from "./lib/tools";
import {
  dismissedTodoKeyForScope,
  partitionTodoBatches,
  resolveTodoPanelTodos,
  scopedTodoBatchKey,
  scopedTodoDismissalKey,
  shouldShowTodoPanel,
  todoBatchKey,
  todoDismissalKey,
  todoPanelScope,
  type TodoBatch,
} from "./lib/todoVisibility";
import {
  type BotRuntimeStatusView,
  type ActiveWorkView,
  type BackgroundRuntimeView,
  type ForegroundSubagentView,
  type CollaborationMode,
  type Mode,
  modeHasPlan,
  type RewindResultView,
  type RemoteHostView,
  type RemoteTabOpenOptions,
  type LastSessionWorkspaceInfo,
  type RemoteTabRefView,
  type SessionMeta,
  type ExternalOpenersView,
  type ExternalOpenerView,
  type SettingsView,
  type QualityFloor,
  type ProjectNode,
  type TabMeta,
  type ToolApprovalMode,
  type WireCompletionSummary,
  type WorkspaceConflictView,
} from "./lib/types";
// tl1797：tab 悬停卡片补充数据 resolver 的树查找与载荷类型。
import { findProjectNodeForTab, type TabHoverExtra } from "./lib/tabHoverCard";
import { foldEffortCurrent } from "./lib/effortTiers";
import { registerModelRefLabels } from "./lib/modelRefLabel";
import { useComposerProfileStore } from "./app-runtime/composerProfileStore";
import { useTabOrderSync } from "./app-runtime/tabOrderSync";
import { useSidebarHoverBehavior } from "./app-runtime/useSidebarHoverBehavior";
import { noticePreviewMockEnabled } from "./lib/noticePreviewMode";
const LazyNoticePreviewPanel = lazy(() =>
  import("./app-shell/NoticePreviewPanel").then((m) => ({ default: m.NoticePreviewPanel })),
);
import { browserMockScenarioParam } from "./lib/mockScenarios";
import { useVisibleTabs } from "./app-runtime/visibleTabs";
import { useTabNavigationOwner } from "./app-runtime/tabNavigation";
import { useDialogSurfaceOwner } from "./app-runtime/dialogSurfaces";
import { useTranscriptRevealOwner } from "./app-runtime/transcriptReveal";
import { useViewportMetricsOwner } from "./app-runtime/viewportMetrics";
import { sidebarImAccessModeLabel, sidebarImAccessStatusClass, sidebarImAccessStatusLabel, sidebarImConnectionsFromBot, sidebarImScopeLabel, sidebarImSessionLabel, sidebarImSessionTarget, sidebarImTopicSourcesFromBot, type SidebarImConnection } from "./app-runtime/sidebarImProjection";
import { useSidebarImOwner } from "./app-runtime/useSidebarImHooks";
import { loadCachedAppearance, loadCachedLayoutStyle, saveCachedAppearance, saveCachedLayoutStyle } from "./lib/layoutPreferences";
import { runWorktreeMergeLifecycle } from "./lib/worktreeMergeLifecycle";
import { showWorktreeCleanupNotice } from "./lib/worktreeCleanupNotice";
import { requestSessionVersions, requestTopicVersionsForSession } from "./lib/sessionRecoveryVersionHostBridge";
import type { WorkspaceVerificationRevealRequest } from "./components/WorkspacePanel";
import type { StructuredInvocationSubmit } from "./lib/invocationDisplay";
import type { RewindUndoState } from "./lib/rewindTypes";
import { resolveTaskMonitorSession } from "./lib/taskMonitorNavigation";
import {
  composerProfileFromMeta,
  composerProfileFromTab,
  composerProfileMode,
  composerProfileWithMode,
  controllerComposerProfileCollaborationMode,
  defaultComposerProfile,
  displayedComposerProfileCollaborationMode,
  hydrateComposerProfileFromMeta,
  hydrateComposerProfilesFromTabs,
  patchComposerProfile,
  pruneUserPlanModeIntents,
  resolvePlanRestoreTabId,
  shouldRestoreUserPlanModeForProfile,
  updateUserPlanModeIntent,
  type ComposerProfile,
  type ComposerProfileField,
  type UserPlanModeIntents,
} from "./lib/composerProfile";
import {
  restorableToolApprovalMode,
  toggleYoloToolApprovalMode,
  type RestorableToolApprovalMode,
} from "./lib/toolApprovalMode";
import {
  RIGHT_DOCK_MIN_RENDER_WIDTH,
  RIGHT_DOCK_TREE_MIN_WIDTH,
  RIGHT_DOCK_TREE_NARROW_WIDTH,
  SIDE_DOCK_PANEL_CHAT_FLOOR,
  SIDE_DOCK_WIDE_TARGET_WIDTH,
  SIDE_DOCK_WIDE_VIEWPORT_RATIO,
  type RightDockMode,
  SIDEBAR_MAX_WIDTH,
  SIDEBAR_MIN_WIDTH,
  TERMINAL_DEFAULT_HEIGHT,
  TERMINAL_MIN_HEIGHT,
  applyLayoutStyleDefaults,
  clampRightDockTreeWidth,
  clampSidebarWidth,
  clampTerminalHeight,
  defaultRightDockTreeWidth,
  defaultSidebarWidth,
  saveRightDockTreeWidth,
  saveSideDockUserWidthActive,
  saveSidebarCollapsed,
  saveSidebarWidth,
  saveTerminalHeight,
  saveTerminalPanelOpen,
  terminalMaxHeight,
  saveWorkspacePanelOpen,
  loadWorkspacePanelOpen,
  loadRightDockMode,
  saveRightDockMode,
  workspacePanelMemoryRoot,
  dockModeWithinSidebarGates,
  clampSubagentsWideWidth,
  clampSubagentDetailDockWidth,
  saveSubagentDetailDockWidth,
  saveSubagentDetailUserWidthActive,
  subagentDetailSplitTargetWidth,
  useLayoutStore,
} from "./store/layout";
import { useOverlayStore } from "./store/overlays";
import { setDesktopPlatform, setMainWindowMaximised, useWindowChromeStore } from "./store/windowChrome";
import { bumpDockRefresh, bumpFileRefRefresh, bumpProjectRevision, bumpWorkspaceControllerEpoch, useRefreshSignalsStore } from "./store/refreshSignals";
import { useHistoryViewStore } from "./store/historyView";
import { refreshHistoryProjection } from "./app-runtime/historyViewProjection";
import { hydrateDisplayMode } from "./lib/displayMode";
import { recordFrontendDiagnostic } from "./lib/frontendDiagnosticBridge";
import { paletteSessionDisplayTitle, paletteSessionHint, paletteSessionKeywords, sessionActivityTime } from "./lib/session";
import { enqueueNavigationRequest, forceUnlockNavigationQueue, type PendingNavigationRequest } from "./lib/openTopicCoalescing";
import { guardBackendNavigationResult, NAVIGATION_SURFACE_TIMEOUT_MS, settleNavigationSurfaceIntent } from "./lib/navigationSurfaceTransition";
import {
  applyTheme,
  clearLegacyThemePreference,
  getTheme,
  getThemeStyle,
  isThemeStyle,
  normalizeThemePreference,
  normalizeThemeStyleForTheme,
  readLegacyThemePreference,
  type Theme,
} from "./lib/theme";
import { applyConversationWidth } from "./lib/conversationWidth";
import { applyConfiguredBaseAppearance, applyThemePack, applyThemeScene, clearThemePack } from "./lib/themePack";
import { ThemeBackground } from "./components/ThemeBackground";
import { applyTextSize, DEFAULT_TEXT_SIZE, getTextSize, nextTextSize } from "./lib/textSize";
import { useViewportHeightVar, useWindowStatePersistence } from "./lib/windowState";
import { availableWorkspacePanelWidth, resolveLiveWorkspacePanelWidth, resolveWorkspacePanelPlacement, workspacePanelAriaMinWidth } from "./lib/workspaceLayout";
import { createPointerResizeLifecycle, createRafResizeUpdater } from "./lib/resizeDrag";
import { defaultShortcutCombo, formatShortcutCombo, useGlobalShortcut } from "./lib/keyboardShortcuts";
import { shouldIgnoreFindShortcutTarget } from "./lib/transcriptFind";
import { useWarmTerminalPanel } from "./lib/useWarmTerminalPanel";
import { topicShortcutIndexFromEvent, useTopicShortcuts, type TopicShortcutEntry } from "./lib/topicShortcuts";
import { composerDraftKeyForTab } from "./lib/composerDraftKey";
import { setMimoTtsEnabled } from "./lib/mimoTtsPreference";
// tl2432: the real-entry push for the cache-tuning budgets + residency policy
// (the old push lived in a hook with zero production callers).
import { applyCacheTuningFromSettings } from "./lib/cacheTuningEntry";
import { continueDelivery } from "./lib/deliveryContinue";
import { activateGoalAndSubmitOnTab } from "./lib/goalSubmit";
import { isChannelSession, taskSessionIDFromPath } from "./app-runtime/sidebarImProjection";
import { useComposerInsertOwner } from "./app-runtime/useComposerInsert";
import { isMacOSWorkbenchSidebarTitlebar, normalizeDesktopPlatform } from "./lib/desktopPlatform";
import { isGuidanceMockScenario } from "./lib/mockScenarios";
import { safeFilename, tabWorkspaceTitle, topicDisplayTitle, topicTitle } from "./lib/sessionTitles";
import { loadDismissedTodoKeys, saveDismissedTodoKeys } from "./lib/todoDismissalStorage";
import type { AppDecisionSurfaceKind } from "./app-runtime/decisionSurfaceProjection";
import { browserPlatformOverride } from "./lib/desktopPlatform";
import { markAppearanceReady, useAppLifecycleStore } from "./store/appLifecycle";
import { setStatusBarItems, setStatusBarStyle, useShellPrefsStore } from "./store/shellPrefs";
import { setCollabAutoFold } from "./store/collabDisplay";
import { useInvocationMetadata } from "./app-runtime/useInvocationMetadata";
const UnfiledInputsBanner = lazy(() =>
  import("./components/UnfiledInputsBanner").then((m) => ({ default: m.UnfiledInputsBanner })),
);
import { countUnhandled, readHandledTurns, unfiledSessionKeyOf, useUnfiledInputs, withUnfiledNoticeItems, unfiledRecoverySyncKey, shouldSyncSurfaceForUnfiled } from "./lib/unfiledInputs";
// Hold reasoning UI until the authoritative desktop startup settings arrive;
// this prevents a hidden preference from flashing content during first paint.
setReasoningDisplayPending();

const TranscriptSelectionMenu = lazy(() => import("./components/TranscriptSelectionMenu").then((module) => ({ default: module.TranscriptSelectionMenu })));
const ContextPanel = lazy(() => import("./components/ContextPanel").then((module) => ({ default: module.ContextPanel })));
const HistoryPanel = lazy(() => import("./components/HistoryPanel").then((module) => ({ default: module.HistoryPanel })));
const SessionRecoveryVersionsHost = lazy(() => import("./components/SessionRecoveryVersionsHost").then((module) => ({ default: module.SessionRecoveryVersionsHost })));
const loadTrashPage = () => import("./components/TrashPage").then((module) => ({ default: module.TrashPage }));
const loadAutomationPage = () => import("./custom/features/heartbeat/HeartbeatPanel").then((module) => ({ default: module.HeartbeatView }));
const loadSettingsPage = () => import("./components/SettingsPanelEntry").then((module) => ({ default: module.SettingsPanel }));
// 任务 739：设置数据请求「点击即发」。所有设置入口经 openPage({kind:"settings"})
// 在点击的同步帧触发本钩子：请求立刻上线（后端 <1s 落日志），SettingsPanel
// 分包也开始预取；主线程随后被长任务饿死时面板挂载仍能直接吃到就绪数据，
// 而不是等挂载后才从零开始发请求（旧链路在 jank 下表现为「永远加载中」）。
setSettingsOpenHook(() => {
  prefetchSettingsView();
  void loadSettingsPage();
});
const RemotePanel = lazy(() => import("./components/RemotePanel").then((module) => ({ default: module.RemotePanel })));
// Task 260: the two session side-files dock tabs share one lazy chunk.
const SideFilesDockPanel = lazy(() => import("./components/SessionSideFilesPanel").then((module) => ({ default: module.SideFilesDockPanel })));
// Task 495: the right-dock subagent directory panel (own lazy chunk).
const SubagentsDockPanel = lazy(() => import("./components/SubagentsDockPanel").then((module) => ({ default: module.SubagentsDockPanel })));
// tl1953 r2: 「在主区打开」→ 回放独立 tab 内容面（SubagentReplayTab = Surface +
// 邮箱输入组合层，tl1441 叠层先例），懒加载与 dock 面板同款；tl1664 的「替换
// 主 pane」形态随本件退役，主转录不再被回放顶掉。
const SubagentReplayTab = lazy(() => import("./components/SubagentReplayTab").then((module) => ({ default: module.SubagentReplayTab })));
type SubagentReplayTarget = import("./components/SubagentReplaySurface").SubagentReplayTarget;
// Task 505: the session graph wall is switch-gated (default off) and lazy —
// the chunk only loads once the wall actually opens.
// Task 627: the load is breadcrumb-logged (feature=sessionWall) so a packaged
// chunk failure surfaces in desktop.log instead of an anonymous lazy rejection.
const SessionWallPanel = lazy(() =>
  import("./components/SessionWallPanel")
    .then((module) => {
      reportFrontendLog("sessionWall", "panel chunk loaded");
      return { default: module.SessionWallPanel };
    })
    .catch((error: unknown) => {
      reportFrontendLog("sessionWall", "panel chunk load failed", error instanceof Error ? `${error.name}: ${error.message}` : String(error));
      throw error;
    }),
);
// 任务 686: 工作流可视化面板——lab 门控（默认关）+ 懒加载（sessionWall 同款
// 面包屑：打包态 chunk 失败在 desktop.log 可归因）。
const WorkflowPanel = lazy(() =>
  import("./components/WorkflowPanel")
    .then((module) => {
      reportFrontendLog("workflowPanel", "panel chunk loaded");
      return { default: module.WorkflowPanel };
    })
    .catch((error: unknown) => {
      reportFrontendLog("workflowPanel", "panel chunk load failed", error instanceof Error ? `${error.name}: ${error.message}` : String(error));
      throw error;
    }),
);
const TerminalPanel = lazy(() => import("./components/TerminalPanel").then((module) => ({ default: module.TerminalPanel })));
const TaskMonitorPanel = lazy(() => import("./components/TaskMonitorPanel").then((module) => ({ default: module.TaskMonitorPanel })));
const WorkspacePanel = lazy(async () => {
  const [module] = await Promise.all([
    import("./components/WorkspacePanel"),
    import("./components/WorkspacePanelStability.css"),
  ]);
  return { default: module.WorkspacePanel };
});

const CHAT_MIN_WIDTH = 400;
const WORKSPACE_RESIZER_WIDTH = 8;
function stripLegacyGoalBudgetFlags(arg: string): string {
  const parts = arg.trim().split(/\s+/).filter(Boolean);
  while (parts.length > 0) {
    const flag = parts[0].toLowerCase();
    if (flag !== "--research" && flag !== "--auto-research" && flag !== "--deep" && flag !== "--simple" && flag !== "--no-research") break;
    parts.shift();
  }
  return parts.join(" ");
}
function hasLegacyGoalBudgetFlag(arg: string): boolean {
  const first = arg.trim().split(/\s+/, 1)[0]?.toLowerCase();
  return first === "--research" || first === "--auto-research" || first === "--deep" || first === "--simple" || first === "--no-research";
}

function isThemeMode(value: string): value is Theme {
  return value === "auto" || value === "light" || value === "dark";
}

// tl1191: the layout-mode type/normalizer live in lib/desktopLayoutStyle.ts
// (shared with SettingsPanel / the lab chunk); App's private copy was folded
// away when the mode stylesheets moved behind lib loaders.
const SHOW_CONTEXT_DOCK = true;

// First paint: apply the cached accent before React renders. The authoritative
// theme and accent arrive asynchronously from the desktop config, so without a
// synchronous copy a user who chose the amber accent watches it start on the
// default blue and turn orange once the config lands (same reason the layout
// style is cached above).
const cachedAppearance = loadCachedAppearance();
if (cachedAppearance) {
  const cachedTheme = normalizeThemePreference(cachedAppearance.theme);
  applyConfiguredBaseAppearance(
    cachedTheme,
    normalizeThemeStyleForTheme(cachedAppearance.themeStyle, cachedTheme),
  );
}

function useWindowsMaximised(enabled: boolean): readonly [boolean, () => void] {
  // The maximised flag lives in the chrome store so both surfaces read one value (task 38).
  const maximised = useWindowChromeStore((s) => s.mainWindowMaximised);
  const syncGenerationRef = useRef(0);

  const syncMaximised = useCallback(() => {
    if (!enabled) return;
    const generation = ++syncGenerationRef.current;
    void app.IsMainWindowMaximised()
      .then((value) => {
        if (generation === syncGenerationRef.current) setMainWindowMaximised(value);
      })
      .catch(() => {
        if (generation === syncGenerationRef.current) setMainWindowMaximised(false);
      });
  }, [enabled]);

  useEffect(() => {
    if (!enabled) {
      syncGenerationRef.current += 1;
      setMainWindowMaximised(false);
      return;
    }
    syncMaximised();
    window.addEventListener("resize", syncMaximised);
    window.addEventListener("focus", syncMaximised);
    return () => {
      syncGenerationRef.current += 1;
      window.removeEventListener("resize", syncMaximised);
      window.removeEventListener("focus", syncMaximised);
    };
  }, [enabled, syncMaximised]);

  return [maximised, syncMaximised] as const;
}

function WindowsWindowControls({
  maximised,
  syncMaximised,
}: {
  maximised: boolean;
  syncMaximised: () => void;
}) {
  const toggleMaximise = useCallback(() => {
    void app.ToggleMaximiseMainWindow()
      .then(() => window.setTimeout(syncMaximised, 80))
      .catch(() => undefined);
  }, [syncMaximised]);

  return (
    <div className="windows-window-controls" aria-label="Window controls">
      <button
        className="windows-window-control windows-window-control--minimize"
        type="button"
        aria-label="Minimize window"
        title="Minimize"
        onClick={() => void app.MinimiseMainWindow()}
      >
        <Minus size={13} strokeWidth={1.9} />
      </button>
      <button
        className="windows-window-control windows-window-control--maximize"
        type="button"
        aria-label="Maximize or restore window"
        aria-pressed={maximised}
        title={maximised ? "Restore" : "Maximize"}
        onClick={toggleMaximise}
      >
        {maximised ? <RestoreIcon size={12} strokeWidth={1.75} /> : <Square size={11} strokeWidth={1.8} />}
      </button>
      <button
        className="windows-window-control windows-window-control--close"
        type="button"
        aria-label="Close window"
        title="Close"
        onClick={() => void app.CloseMainWindow()}
      >
        <X size={13} strokeWidth={1.9} />
      </button>
    </div>
  );
}
/** Outcome slot a queued remote-project request writes back through the shared navigation queue. */
type RemoteNavigationOutcomeSlot = { value?: CommandOutcome<TabMeta | undefined> };
/**
 * tl1835：goalMode 激活确认弹窗挂起的待激活单。kind 区分两条激活入口——
 * "draft" = composer goal 草稿提交（activateGoalAndSubmitOnTab 链），"slash"
 * = `/goal <text>` 命令（applyGoal + 原文继续发送链）。goalText 是将要激活
 * 的目标名（弹窗展示用）；displayText/submitText/structured 是继续原链路
 * 所需的全部实参，确认后原样重放。
 */
type PendingGoalActivation =
  | { kind: "draft"; tabId: string; goalText: string; submitText: string; structured?: StructuredInvocationSubmit }
  | { kind: "slash"; tabId: string; goalText: string; displayText: string; submitText: string };
type DesktopNavigationIntent =
  | { kind: "topic"; scope: string; workspaceRoot: string; topicId: string; sessionPath?: string }
  | { kind: "blank"; scope: string; workspaceRoot: string }
  | { kind: "isolated-worktree"; workspaceRoot: string }
  | { kind: "sidebar-im"; connection: SidebarImConnection }
  | { kind: "resume-session"; session: SessionMeta }
  | { kind: "remote-project"; remote: RemoteTabRefView; options: RemoteTabOpenOptions; remoteOutcome?: RemoteNavigationOutcomeSlot };
type DesktopNavigationInput = DesktopNavigationIntent & { navigationIntentSeq: number };
type PendingDesktopNavigationRequest = PendingNavigationRequest<DesktopNavigationInput>;
type SidebarImConnectionDetailProps = {
  connection: SidebarImConnection;
  onClose: () => void;
  onOpenSession: () => void;
  onOpenSettings: () => void;
  onManageAllowlist: () => void;
};

async function loadBotRuntimeStatus(): Promise<BotRuntimeStatusView | null> {
  if (typeof window !== "undefined" && !window.runtime) return null;
  try {
    return await app.BotRuntimeStatus();
  } catch (e) {
    console.warn("bot runtime status failed", e);
    return null;
  }
}




function SidebarImConnectionDetail({ connection, onClose, onOpenSession, onOpenSettings, onManageAllowlist }: SidebarImConnectionDetailProps) {
  const translate = useT();
  const target = sidebarImSessionTarget(connection);
  const accessStatusClass = sidebarImAccessStatusClass(connection);
  return (
    <div className="bot-detail">
      <section className="bot-detail__summary">
        <div className={`bot-detail__avatar bot-detail__avatar--${connection.platform}`} aria-hidden="true">
          {connection.platform === "qq" ? "Q" : connection.platform === "weixin" ? "微" : connection.platform === "lark" ? "L" : "飞"}
        </div>
        <div className="bot-detail__summary-main">
          <span>{translate("botDetail.subtitle")}</span>
          <h2>{connection.title}</h2>
          <div className="bot-detail__chips">
            <span>{connection.platformLabel}</span>
            <span>{connection.statusLabel}</span>
            <span>{sidebarImScopeLabel(connection, translate)}</span>
          </div>
        </div>
        <div className="bot-detail__summary-actions">
          <button type="button" className="btn btn--primary btn--small bot-detail__primary" disabled={!target} title={target ? undefined : translate("botDetail.openDisabled")} onClick={onOpenSession}>
            <MessageSquare size={14} />
            {translate("botDetail.openSession")}
          </button>
          <button type="button" className="btn btn--secondary btn--small" onClick={onOpenSettings}>
            <SettingsIcon size={14} />
            {translate("botDetail.manage")}
          </button>
          <button type="button" className="btn btn--secondary btn--small" onClick={onClose}>
            {translate("botDetail.close")}
          </button>
        </div>
      </section>

      <section className="bot-detail__panel bot-detail__panel--access" aria-label={translate("botDetail.access")}>
        <div className="bot-detail__section-head">
          <span>{translate("botDetail.access")}</span>
          <div className="bot-detail__section-actions">
            {connection.remoteId ? (
              <CopyButton text={connection.remoteId} label={translate("botDetail.copyRemoteId")} />
            ) : null}
            <button type="button" className="btn btn--secondary btn--small" onClick={onManageAllowlist}>
              {translate("botDetail.manageAllowlist")}
            </button>
          </div>
        </div>
        <div className="bot-detail__access-grid">
          <div>
            <span>{translate("botDetail.accessMode")}</span>
            <strong>{sidebarImAccessModeLabel(connection, translate)}</strong>
          </div>
          <div>
            <span>{translate("botDetail.accessCurrentUser")}</span>
            <code title={connection.remoteId || undefined}>{connection.remoteId || "—"}</code>
          </div>
          <div>
            <span>{translate("botDetail.accessStatus")}</span>
            <strong className={`bot-detail__access-status bot-detail__access-status--${accessStatusClass}`}>
              {sidebarImAccessStatusLabel(connection, translate)}
            </strong>
          </div>
        </div>
        <div className="bot-detail__allowlist">
          <span>{translate("botDetail.channelAllowlistUsers")}</span>
          <div className="bot-detail__id-list">
            {connection.allowlistUsers.length > 0 ? (
              connection.allowlistUsers.map((id) => (
                <code
                  key={id}
                  className={id === connection.remoteId ? "bot-detail__id-list-item--active" : ""}
                  title={id}
                >
                  {id}
                </code>
              ))
            ) : (
              <em>{translate("botDetail.emptyAllowlistUsers")}</em>
            )}
          </div>
        </div>
      </section>

      <section className="bot-detail__panel bot-detail__panel--facts" aria-label={translate("botDetail.summary")}>
        <div className="bot-detail__section-head">
          <span>{translate("botDetail.summary")}</span>
        </div>
        <div className="bot-detail__facts">
          <div>
            <span>{translate("botDetail.remoteId")}</span>
            <code>{connection.remoteId || "—"}</code>
          </div>
          <div>
            <span>{translate("botDetail.localTopic")}</span>
            <strong>{sidebarImSessionLabel(connection, translate)}</strong>
          </div>
          <div>
            <span>{translate("botDetail.scope")}</span>
            <strong>{sidebarImScopeLabel(connection, translate)}</strong>
          </div>
        </div>
      </section>
    </div>
  );
}


const GUIDANCE_QUEUE_MOCK_ITEMS = [
  "先确认发送后输入框为什么残留刚发的消息，再决定修哪里。",
  "保持真实 steer 协议不变，只调整前端乐观队列和按钮状态。",
  "最后补后端 submit 悬挂时的回归测试，确保输入框会立刻释放。",
] as const;


function isMissingSessionError(err: unknown): boolean {
  const message = err instanceof Error ? err.message : String(err ?? "");
  return /no such file|cannot find the file|file does not exist|session is pending cleanup|session .*not found/i.test(message);
}

function workspaceDisplayName(path?: string): string {
  if (!path) return "";
  const parts = path.split(/[/\\]/).filter(Boolean);
  return parts.length > 0 ? parts[parts.length - 1] : path;
}

/** Global hotkey handler for shell-expand toggle (Ctrl/Cmd+B). */
function ShellHotkeys() {
  const shellExpand = useShellExpand();
  useGlobalShortcut("shell.toggle", () => shellExpand?.toggleLast(), [shellExpand], Boolean(shellExpand));
  return null;
}

/** Global hotkey handler for text-size shortcuts (Ctrl/Cmd + Plus/Minus/0). */
function TextSizeHotkeys() {
  useGlobalShortcut("textSize.increase", () => applyTextSize(nextTextSize(getTextSize(), 1)));
  useGlobalShortcut("textSize.decrease", () => applyTextSize(nextTextSize(getTextSize(), -1)));
  useGlobalShortcut("textSize.reset", () => applyTextSize(DEFAULT_TEXT_SIZE));
  return null;
}

export default function App() {
  // 任务 320 遗留 #1：左下角图标行收件箱按钮的未读徽标数（面板开合时刷新）。
  const collabInboxUnread = useCollabInboxUnreadCount();
  const {
    state,
    liveStore,
    activeTabId,
    sendToTab,
    resendFailedToTab,
    recoverDeliveryToTab,
    runShellForTab,
    steerForTab,
    queueGuidanceBubble,
    notice,
    cancel,
    approve,
    resolvePlanDecision,
    resolveRecovery,
    answerQuestion,
    notifyAskInteraction,
    notifyAskActivity,
    notifyAskTakeover,
    answerMCPInteraction,
    setControllerMode,
    dismissExtensionForm,
    drainExtensionNotifications,
    setCollaborationMode: setControllerCollaborationMode,
    setToolApprovalMode: setControllerToolApprovalMode,
    setApprovalTier: setControllerApprovalTier,
    setQualityFloor: setControllerQualityFloor,
    setComposerProfileForTab: setControllerComposerProfileForTab,
    setGoalForTab: setControllerGoalForTab,
    resumeGoalForTab: resumeControllerGoalForTab,
    pauseGoalForTab: pauseControllerGoalForTab,
    clearGoal: clearControllerGoal,
    clearGoalForTab: clearControllerGoalForTab,
    clearSession,
    newSession,
    listSessions,
    listTrashedSessions,
    resumeSession,
    openChannelSession,
    previewSession,
    deleteSession,
    restoreSession,
    purgeTrashedSession,
    renameSession,
    loadOlderHistory,
    retrySessionHistory,
    refreshMeta,
    pickWorkspace,
    switchWorkspace,
    rewindForTab,
    rewindForTabDetailed,
    undoRewindForTab,
    setModel,
    setEffort,
    cancelJob,
    refreshJobs,
    switchTab,
    openProjectTab,
    createIsolatedWorktree,
    openGlobalTab,
    closeTab,
    reorderTabs,
    openTopicSession,
    activateTopic,
    switchRemoteTab,
    noteNavigationIntent,
    registeredNavigationIntent,
    isNavigationIntentCurrent,
    reassertVisibleTabAfterStaleNavigation,
    syncActiveTab,
    reloadTranscriptsForConsolidatedSession,
    refreshContextForTab,
    ensureBlankTab,
    ensureBlankSurface,
    itemsForTab,
    turnRuntimeState,
    acknowledgePendingPrompts,
  } = useController();
  // tl2442: 秒切回归——驻留判定走 itemsForTab（= bf2370e47d 的
  // hasLocalTranscriptForTab 语义：目标 tab 内存里有转录行即可秒切）。
  // itemsForTab 每次 render 新建箭头（内部只读 statesRef），不进 useCallback
  // deps，经 render 期赋值的 ref 供导航回调读取（decisionSurfaceRef 同款）。
  const itemsForTabRef = useRef(itemsForTab);
  itemsForTabRef.current = itemsForTab;
  // 任务1301：当前 tab 的 effort 切换是否正走 fallback 重建（recovery-fork 会话
  // 实测 ~2.4s 无反馈像卡死）——传给 Composer 在力度控件旁渲染过渡态；
  // 快速通道不 emit 事件，恒为 false，行为不变。
  const effortApplyingActive = useEffortApplyingStore((s) => (activeTabId ? Boolean(s.applying[activeTabId]) : false));
  // tl1389：模型侧同形——当前 tab 的模型切换正走 fallback 重建（recovery-fork
  // 实测 12.3s），模型名旁渲染过渡态；快速通道不 emit，恒为 false。
  const modelApplyingActive = useModelApplyingStore((s) => (activeTabId ? Boolean(s.applying[activeTabId]) : false));
  // 任务1015：长工具链可见性——最新一个 running 工具卡的名字（后端
  // ToolDispatch 事件的镜像，非本地推断），供「正在执行 <工具>」展示。
  // tl1932：扫描逻辑收口到 lib/mainTurnTool.mainTurnToolExecOf（任务面板的
  // 主对话行共用同一实现，两面口径恒一致）；本处取值不变。
  const currentToolLabel = useMemo(() => mainTurnToolExecOf(state.items)?.name, [state.items]);
  const { locale, setPref: setLocalePref } = useI18n();
  const t = useT();

  const yoloRestoreToolApprovalModesRef = useRef<Record<string, RestorableToolApprovalMode>>({});
  const userPlanModeByTabRef = useRef<UserPlanModeIntents>({});
  const [tabMetas, setTabMetas] = useState<TabMeta[]>([]);
  // 任务 552:最近关闭标签页——内存栈(上限 8、同身份去重置顶、重开即剪除),
  // 不持久化:后端没有最近关闭记录,重启即清与 zcode 行为一致。
  const [recentClosedTabs, setRecentClosedTabs] = useState<RecentClosedTab[]>([]);
  // Split view (task 70). Closed by default: while secondaryTabId is null the layout
  // renders exactly one transcript, byte-for-byte as before.
  const [splitState, setSplitState] = useState<SplitState>(loadSplitState);
  // Task 70-5: the topicbar shows one title per pane. The secondary pane's title
  // travels through the split store (the topicbar sits under the shell and does not
  // receive the split state).
  // Task 277: update-complete chime — one shot, on the first launch after a
  // version swap. The gate lives in maybePlayUpdateChime (seen-version record
  // + lab switch), and any failure never blocks startup. Task 512 passes the
  // configured melody through (public builds fall back from Mario to Nokia).
  useEffect(() => {
    void (async () => {
      try {
        const [view, versions] = await Promise.all([app.Settings(), app.ListInstalledVersions()]);
        if (view.updateChime) {
          const sound = await loadSound();
          await sound.maybePlayUpdateChime({
            enabled: Boolean(view.updateChime),
            listVersions: async () => versions,
            play: () => sound.playUpdateChime({ tune: sound.normalizeUpdateChimeTune(view.updateChimeTune) }),
          });
        }
      } catch { /* never block startup */ }
    })();
  }, []);
  // 任务 824 ④: 持久化 UI 状态（折叠/分屏/面板）apply 取证——mount 后读
  // store 已应用状态与分屏初始值一次性上报（0930 报告 P6「未打点未核行」的
  // 取证重点）。纯观测，一次调用，不进入任何渲染决策。
  // tl 1163: 同点追加首次内容绘制（FCP）上报——前端首帧桥接到进程时间轴。
  useEffect(() => {
    const layout = useLayoutStore.getState();
    reportBootUiStateApplied({
      splitOpen: splitState.secondaryTabId !== null,
      sidebarCollapsed: layout.sidebarCollapsed,
      workspacePanelOpen: layout.workspacePanelOpen,
      terminalPanelOpen: layout.terminalPanelOpen,
    });
    reportBootFirstPaint();
  }, []);
  useEffect(() => {
    const secondaryId = splitState.secondaryTabId;
    const meta = secondaryId ? tabMetas.find((tab) => tab.id === secondaryId) : undefined;
    // The tab's metadata may not have loaded yet (its meta arrives with the first
    // sync). Fall back to the workspace name and then to the id, so the secondary
    // pane is always labelled instead of silently showing a single title (task 70-5).
    const fallback = (meta?.workspaceName ?? "").trim() || secondaryId || "";
    const text = (meta?.topicTitle ?? "").trim() || fallback;
    setSplitPaneTitle(text ? { text, hover: (meta?.topicTitle ?? "").trim() || text } : null);
  }, [splitState.secondaryTabId, tabMetas]);
  const splitTabId = splitState.secondaryTabId;
  // Which pane the composer targets while a split is open (task 70, B). It defaults
  // to the primary pane, matching focusedPane's default.
  const [splitTarget, setSplitTarget] = useState<"primary" | "secondary" | "both">("primary");
  // Task 247: the split width is remembered as one of three fixed preview
  // tiers (40/50/60%), not a free two-pane ratio. The fraction is the file
  // preview's INTRUSION into the session area — preview width = container
  // width × tier — persisted in its own additive localStorage key with a
  // one-time migration from the task-70 二期 ratio key. Divider drags snap to
  // the same tiers through splitPreviewTierFromPointer; the value persists
  // once on release rather than per frame.
  const [splitPreviewTier, setSplitPreviewTier] = useState<SplitPreviewTier>(() => loadSplitPreviewTier());
  const splitContainerRef = useRef<HTMLDivElement | null>(null);
  const splitPreviewTierRef = useRef(splitPreviewTier);
  splitPreviewTierRef.current = splitPreviewTier;
  const [splitWidthMenuPoint, setSplitWidthMenuPoint] = useState<ContextMenuPoint | null>(null);
  const applySplitPreviewTier = useCallback((tier: SplitPreviewTier) => {
    // The per-pane floor is a hard constraint (task 70): in a container too
    // narrow for the chosen tier the 50/50 default stands. Without a mounted
    // container to measure there is no evidence against the choice, so it
    // passes through untouched.
    const width = splitContainerRef.current?.getBoundingClientRect().width ?? 0;
    const next = width > 0 ? effectiveSplitTier(tier, width) : tier;
    splitPreviewTierRef.current = next;
    setSplitPreviewTier(next);
    persistSplitPreviewTier(next);
  }, []);
  const beginSplitDividerDrag = useCallback((event: ReactPointerEvent<HTMLDivElement>) => {
    const container = splitContainerRef.current;
    if (!container) return;
    event.preventDefault();
    const apply = (clientX: number) => {
      const rect = container.getBoundingClientRect();
      if (rect.width <= 0) return;
      const tier = splitPreviewTierFromPointer(clientX, rect.left, rect.width);
      splitPreviewTierRef.current = tier;
      setSplitPreviewTier(tier);
    };
    const finish = () => {
      window.removeEventListener("pointermove", onMove);
      window.removeEventListener("pointerup", finish);
      window.removeEventListener("pointercancel", finish);
      persistSplitPreviewTier(splitPreviewTierRef.current);
    };
    const onMove = (ev: PointerEvent) => apply(ev.clientX);
    // Window listeners rather than pointer capture: dragging past the
    // divider's 6px hitbox must keep tracking, and pointercancel (touch/pen
    // interruption) ends the same way a release does.
    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", finish, { once: true });
    window.addEventListener("pointercancel", finish, { once: true });
  }, []);
  // Restart-and-update experiment (task 81): off unless the user opted in.
  const [restartUpdateEnabled, setRestartUpdateEnabled] = useState(false);
  // Task 259: todo-sidebar experiment, snapshotted at boot — a mid-session
  // config change only takes effect after a restart, same as the flag above.
  const [todoSidebarEnabled, setTodoSidebarEnabled] = useState(false);
  // tl2053 B1：subagentsPanelEnabled/subagentDetailEnabled 两 gate 态随「子代
  // 理」页移除退役——任务面板恒显（显隐仍听侧栏标签显隐墙）、详情视图恒走
  // 增强形态（保底形态分支删除）。
  // tl1835：goalMode 激活确认弹窗开关（goal_budget_confirm，默认关）+ 当前
  // 默认 goal token 预算（goal_token_budget，裸 token；0=未配置=tl1312 默认
  // 2M）。随设置加载/保存刷新（applyDesktopPreferences）；激活门控读开关，
  // 弹窗预填读预算。保存即生效，无重启。
  const [goalBudgetConfirmEnabled, setGoalBudgetConfirmEnabled] = useState(false);
  const [goalTokenBudgetTokens, setGoalTokenBudgetTokens] = useState(0);
  // 任务 507 (plan C widen affordance): the dock width to restore when the
  // user toggles the widened reading width back off. Session-local view
  // layout — kept in memory only, never persisted.
  const [subagentsWideReturnWidth, setSubagentsWideReturnWidth] = useState<number | null>(null);
  // Task 261: composer history picker + narrowed ArrowUp (boot snapshot).
  const [promptHistoryPickerEnabled, setPromptHistoryPickerEnabled] = useState(false);
  // Task 259: per-tab visibility inside the right dock; applies live.
  const [hiddenDockTabs, setHiddenDockTabs] = useState<readonly DockTabId[]>(loadHiddenDockTabs);
  useEffect(() => onHiddenDockTabsChange(setHiddenDockTabs), []);
  // tl2053 B3（用户图7「会话图墙移除，相当于常开」）：会话图墙的开关 gate 态
  // 随撤开关退役——图墙与命令面板「跳转会话/跳转标签页」入口恒在
  // （快捷键恒注册），旧配置值忽略。
  // Task 265/1101：提问搜索 lab 开关。topicbar 入口移除后，命令面板宫格的
  //「搜索历史提问」项与 Ctrl+Shift+F 快捷键继续受它门控（关 = 不渲染/不生效）。
  const [questionSearchEnabled, setQuestionSearchEnabled] = useState(labFlagEnabled("questionSearch"));
  useEffect(() => onLabFlagsChange(() => setQuestionSearchEnabled(labFlagEnabled("questionSearch"))), []);
  // tl1746 撤开关常开（1870）：任务面板入口门控随开关拆除——入口恒开。
  // 任务 704: the trajectory view rides the lab-flag snapshot (铁律 2 default
  // off) and the per-session surface selection re-points at every tab change.
  const [trajectoryViewEnabled, setTrajectoryViewEnabled] = useState(labFlagEnabled("trajectoryView"));
  useEffect(() => onLabFlagsChange(() => setTrajectoryViewEnabled(labFlagEnabled("trajectoryView"))), []);
  // 任务 826: left-sidebar / right-dock hover-to-expand (铁律 2 default off —
  // with a switch off no hover zone renders and no handler is armed).
  const [sidebarHoverLeftEnabled, setSidebarHoverLeftEnabled] = useState(labFlagEnabled("sidebarHoverLeft"));
  useEffect(() => onLabFlagsChange(() => setSidebarHoverLeftEnabled(labFlagEnabled("sidebarHoverLeft"))), []);
  const [sidebarHoverRightEnabled, setSidebarHoverRightEnabled] = useState(labFlagEnabled("sidebarHoverRight"));
  useEffect(() => onLabFlagsChange(() => setSidebarHoverRightEnabled(labFlagEnabled("sidebarHoverRight"))), []);
  // tl1741：workflowPanelEnabled state 随撤开关删除——工作流面板入口/懒加载
  // 常显（686 面板）。
  // 任务 848 — 首屏动画门：848 的侧栏/dock 过渡动画规则全部挂在
  // .app--ui-settled 下，本标记在首帧绘制完成（double rAF）后置位，
  // 保证首屏渲染与状态恢复零动画（含开关关的用户——铁律 2 零回归）。
  // 纯视觉呈现层标记：不参与 300ms 防误触窗口与 15s 折回计时的任何判定
  // （那两条仍完全归 useSidebarHoverBehavior 的状态/定时器，task826 钉）。
  const [uiSettled, setUiSettled] = useState(false);
  useEffect(() => {
    let inner = 0;
    const outer = requestAnimationFrame(() => {
      inner = requestAnimationFrame(() => setUiSettled(true));
    });
    return () => {
      cancelAnimationFrame(outer);
      cancelAnimationFrame(inner);
    };
  }, []);
  useEffect(() => { setSurfaceViewTab(activeTabId ?? ""); }, [activeTabId]);
  const surfaceView = useSurfaceView();
  const [sessionWallOpen, setSessionWallOpen] = useState(false);
  // 任务 686: 工作流可视化面板的开关态（运行态 store 内收在面板里——面板
  // 本身是懒加载 chunk，fixture 数据不进 initial 面；685 真事件源落地后
  // 经面板的 store prop 注入）。
  const [workflowPanelOpen, setWorkflowPanelOpen] = useState(false);
  // tl1433: 任务面板并入的工作流 run 行——数据源即工作流面板同一喂单
  // （workflowRunFeed 拉推合流单例，订阅成本=一次全量拉+低频推送；推送只在
  // 真有工作流在跑时发生）。只把 running 行下发任务面板展示；跳转锚定经
  // focus（runId+nonce）透传面板，nonce 让同一 run 的重复点击也能重新落点。
  const workflowFeedRuns = useSyncExternalStore(workflowRunFeed.subscribe, workflowRunFeed.getRuns, workflowRunFeed.getRuns);
  const workflowRunningRows = useMemo(() => runningWorkflowRuns(workflowFeedRuns), [workflowFeedRuns]);
  // tl1433 四缺口④: run 结束后不再凭空消失——同一喂单再取「刚结束」子集（终态、
  // 30 分钟内、最多 3 条）下发任务面板与胶囊的「最近工作流」段（历史入口：
  // 点击走同一跳转出口）。窗口随喂单变化重算，不另开定时器。
  const workflowRecentRows = useMemo(() => recentEndedWorkflowRuns(workflowFeedRuns), [workflowFeedRuns]);
  const [workflowPanelFocus, setWorkflowPanelFocus] = useState<{ runId: string; nonce: number } | null>(null);
  const workflowPanelFocusNonceRef = useRef(0);
  const openWorkflowRunFromTasks = useCallback((runId: string) => {
    workflowPanelFocusNonceRef.current += 1;
    setWorkflowPanelFocus({ runId, nonce: workflowPanelFocusNonceRef.current });
    setWorkflowPanelOpen(true);
    reportFrontendLog("workflowPanel", "open requested", "tasks panel run row");
  }, []);
  // tl1456：资源管理器开关态。非 lab 门控（诊断面属常驻能力），只在命令
  // 面板「工具与诊断」组可达；开才挂载，关即卸载（面板内 interval 同步清）。
  const [resourcePanelOpen, setResourcePanelOpen] = useState(false);
  // tl1746：任务面板开合（命令面板入口；面板本体 wf-panel 家族，ResourcePanel 同款挂载）。
  const [tasklistPanelOpen, setTasklistPanelOpen] = useState(false);
  // Task 399: in-session Ctrl+F find. Owned here (not per Transcript) so one
  // global shortcut can't double-fire in split view; pulse re-selects the
  // query when the chord repeats while the bar is already open.
  const [transcriptFindOpen, setTranscriptFindOpen] = useState(false);
  const [transcriptFindPulse, setTranscriptFindPulse] = useState(0);
  type PreservedTranscriptSurface = {
    tabId?: string;
    items: Item[];
    geometrySessionKey?: string;
  };
  const [preservedTranscriptSurface, setPreservedTranscriptSurface] = useState<PreservedTranscriptSurface | null>(null);
  const renderedTranscriptSurfaceRef = useRef<PreservedTranscriptSurface | null>(null);
  // 任务 1026（fork issue #61）：遮罩超时兜底——超时发生时记录触发的那次 intent，
  // 用于渲染「加载超时」横幅（重试 / 查看诊断 / 关闭）。null = 无活动超时。
  const [navigationSurfaceTimedOut, setNavigationSurfaceTimedOut] = useState<number | null>(null);
  const beginNavigationSurface = useCallback((intent: number) => {
    recordFrontendDiagnostic("navigation", "navigation.begin", { phase: "begin" });
    const rendered = renderedTranscriptSurfaceRef.current;
    flushSync(() => {
      if (rendered && rendered.items.length > 0) {
        setPreservedTranscriptSurface(rendered);
      } else {
        setPreservedTranscriptSurface(null);
      }
      setNavigationSurfaceIntent(intent);
      // 新一轮导航天然覆盖上一轮的超时横幅（用户重试 / 切会话即消失）。
      setNavigationSurfaceTimedOut(null);
    });
  }, []);
  const settleNavigationSurface = useCallback((intent: number) => {
    recordFrontendDiagnostic("navigation", "navigation.settle", { phase: "settle" });
    setNavigationSurfaceTimedOut(null);
    setNavigationSurfaceIntent((current) => {
      const next = settleNavigationSurfaceIntent(current, intent);
      if (next === null) setPreservedTranscriptSurface(null);
      return next;
    });
  }, []);
  // 任务 1026：hydrateError 降级不再被 runtimeTransitioning 短路后，遮罩仍挂着
  // 时（后端导航迟迟不返回）给用户一个手动逃生口，语义与超时兜底一致。
  const forceExitNavigationSurface = useCallback(() => {
    recordFrontendDiagnostic("navigation", "navigation.surface-force-exit", { phase: "force-exit" });
    setPreservedTranscriptSurface(null);
    setNavigationSurfaceIntent(null);
  }, []);
  const mainView = useOverlayStore((s) => s.mainView);
  const startupSplashVisible = useOverlayStore((s) => s.startupSplashVisible);
  const setStartupSplashVisible = useOverlayStore((s) => s.setStartupSplashVisible);
  // tl1855：启动遮罩恒显（用户 20261127 实验室清理令件①）——tl1132 lab 开关
  // 与 tl1703 首帧镜像一并退役，splash 不再读任何 flag，挂载即渲染。
  // Task 55: the startup splash must also cover the appearance settling. The base
  // accent is applied synchronously from the first-paint cache, but an active theme
  // pack lands later (its tokens arrive over IPC and its stylesheet is injected), so
  // without this gate the user watches the accent flip once the splash is gone.
  const appearanceReady = useAppLifecycleStore((s) => s.appearanceReady);
  // null until the mount probe resolves; true shows the first-run guide.
  const needsOnboarding = useOverlayStore((s) => s.needsOnboarding);
  const setNeedsOnboarding = useOverlayStore((s) => s.setNeedsOnboarding);
  // One source for one probe: StartupGateLifecycle asks the same question and writes
  // the overlay store, so a second local copy here could only disagree with it
  // (task 38).
  const providerSetupNeeded = useOverlayStore((s) => s.providerSetupNeeded);
  const setProviderSetupNeeded = useOverlayStore((s) => s.setProviderSetupNeeded);
  const page = useAppNavigationStore((s) => s.page);
  const managementActive = page.kind !== "workspace";
  const settingsTarget = page.kind === "settings" ? page.tab : null;
  const openPage = useAppNavigationStore((s) => s.openPage);
  const returnToWorkspace = useAppNavigationStore((s) => s.returnToWorkspace);
  const enterConversation = useAppNavigationStore((s) => s.enterConversation);
  const visitedTrash = useAppNavigationStore((s) => s.visitedTrash);
  const visitedAutomation = useAppNavigationStore((s) => s.visitedAutomation);
  const automationReturn = useAppNavigationStore((s) => s.automationReturn);
  const setSettingsTarget = useAppNavigationStore((s) => s.setSettingsTarget);
  const settingsFocus = useAppNavigationStore((s) => s.settingsFocus);
  const setSettingsFocus = useAppNavigationStore((s) => s.setSettingsFocus);
  // tl1791：设置页深链（#settings/lab/<卡id>）——CDP page.goto 或用户粘贴带
  // hash 的 URL：设置页关着 → openPage({settings, experimental}) 落位（焦点
  // 经 settingsFocus → initialFocus 进面板）；设置页开着 → 面板自己的
  // hashchange 监听重定位（本 effect 的 openPage 对已挂面板是幂等空转）。
  // entry 合法性不在装配层校验（那要把 lab 布局解析拉进主 chunk，棘轮预算
  // 不划算）——格式由 parseLabDeepLink 把关，存在性由面板消费点把关，未知
  // id 落实验室页默认视图（分享的卡已下线 = 打开实验室页，无害）。
  useEffect(() => {
    const openLabDeepLink = () => {
      const entry = parseLabDeepLink(window.location.hash);
      if (!entry) return;
      setSettingsFocus({ target: "lab", entry });
      openPage({ kind: "settings", tab: "experimental" });
    };
    openLabDeepLink();
    window.addEventListener("hashchange", openLabDeepLink);
    return () => window.removeEventListener("hashchange", openLabDeepLink);
  }, [openPage, setSettingsFocus]);
  // 深链往返防脏态：只在「设置页 → 非设置页」的真实关闭沿（或设置页开着但
  // 切离实验室页的沿）清设置 hash（replaceState，无历史条目、无 hashchange
  // 回环）。不用挂载首帧 once 跳过标志——StrictMode（main.tsx 生产也包裹）
  // 会双跑挂载 effect，once 标志第二次跑即失效，会把刚消费的深链 hash 当
  // 脏态抹掉（dev 探针实测踩中）；转换判定对双跑幂等（首帧 prev=初值空，
  // 无转换、零动作；boot 消费只发生 openPage，无「离开设置页」的沿）。
  const settingsPageRef = useRef<{ kind: string; tab: string }>({ kind: "", tab: "" });
  useEffect(() => {
    const prev = settingsPageRef.current;
    settingsPageRef.current = { kind: page.kind, tab: page.kind === "settings" ? page.tab : "" };
    const wasSettings = prev.kind === "settings";
    const isSettings = page.kind === "settings";
    if (wasSettings && !isSettings) clearSettingsHash();
    else if (wasSettings && isSettings && page.tab !== "experimental") clearSettingsHash();
  }, [page]);
  // Task 670: fork first-launch notice — same launch window as the chime
  // gate. The Go side owns the gate (switch + mute + version record); the
  // dialog is raised when it says so, and the version is acknowledged
  // immediately (write-before-show) so this launch never prompts twice no
  // matter how the dialog is closed.
  const [forkNotice, setForkNotice] = useState<ForkNoticeState | null>(null);
  useEffect(() => {
    void (async () => {
      try {
        const state = await app.GetForkNoticeState();
        if (state.shouldShow) {
          setForkNotice(state);
          void app.AcknowledgeForkNotice(state.version).catch(() => { /* dialog still shows; retried never */ });
        }
      } catch { /* never block startup */ }
    })();
  }, []);
  const closeForkNotice = useCallback(() => setForkNotice(null), []);
  const openLabFromForkNotice = useCallback(() => {
    setForkNotice(null);
    openPage({ kind: "settings", tab: "experimental" });
  }, [openPage]);
  // Task 40: seed from the synchronous first-paint cache so a classic-layout
  // user never sees workbench flash before the async settings chain lands.
  // The cached value is advisory only - applyDesktopPreferences overwrites it
  // with the authoritative desktop config.
  const [desktopLayoutStyle, setDesktopLayoutStyle] = useState<DesktopLayoutStyle>(
    () => normalizeDesktopLayoutStyle(loadCachedLayoutStyle() ?? "workbench"),
  );
  // tl1191: the active mode's stylesheet is prefetched before mount (main.tsx
  // startupModeAssetPrefetch); this effect covers authoritative changes —
  // first apply of the desktop config and user switches. Idempotent per mode
  // (module cache), so a repeat import is a no-op.
  useEffect(() => {
    loadModeStylesheet(desktopLayoutStyle).catch((error) => {
      console.error("failed to load layout stylesheet", error);
    });
  }, [desktopLayoutStyle]);
  const singleSurfaceLayout = desktopLayoutStyle === "workbench";
  const { configLoadWarnings, applySnapshot: applyConfigWarningSnapshot, reload: reloadConfigWarnings, dismiss: dismissConfigWarnings } = useConfigLoadWarnings();
  // History/trash overlay: one value for the entry point and the compositions that
  // refresh it (task 38).
  const histView = useHistoryViewStore((s) => s.histView);
  const setHistView = useHistoryViewStore((s) => s.setHistView);
  const paletteOpen = useOverlayStore((s) => s.paletteOpen);
  const setPaletteOpen = useOverlayStore((s) => s.setPaletteOpen);
  const paletteExtensionActions = useOverlayStore((s) => s.paletteExtensionActions);
  const setPaletteExtensionActions = useOverlayStore((s) => s.setPaletteExtensionActions);
  // tl2438: 曾开常挂载——首次打开前不挂载（lazy chunk 懒加载语义不变），此后
  // 持续挂载、由 CommandPalette 内部的 useMountTransition 管理退场动画窗口。
  // 旧的 {paletteOpen && …} 条件挂载会在关闭当下卸载子树，200/120ms 的退场
  // 保留形同虚设（评估：关闭后 40ms 已找不到输入框）。渲染期派生 state（React
  // 官方模式，同 tl2433 的 activeResolved 用法）：只进不退，开启一次即常驻。
  const [paletteEverOpened, setPaletteEverOpened] = useState(false);
  if (paletteOpen && !paletteEverOpened) setPaletteEverOpened(true);
  const remoteExplorerOpen = useRemoteStore((s) => s.explorerOpen);
  const remoteExplorerHostId = useRemoteStore((s) => s.explorerHostId);
  const remoteHosts = useRemoteStore((s) => s.hosts);
  const remoteStatuses = useRemoteStore((s) => s.statuses);
  const { showToast } = useToast();
  const { runGoalAction, handleGoalActionError } = useGoalActionHandler();
  const setRemoteHosts = useRemoteStore((s) => s.setHosts);
  const hydrateRemoteStatuses = useRemoteStore((s) => s.hydrateStatuses);
  const requestRemoteExplorer = useRemoteStore((s) => s.openExplorer);
  const closeRemoteExplorerRequest = useRemoteStore((s) => s.closeExplorer);
  const applyRemoteStatus = useRemoteStore((s) => s.applyStatus);
  const requestRemoteStatusPopover = useRemoteStore((s) => s.requestStatusPopover);
  const setRemoteForwards = useRemoteStore((s) => s.setForwards);
  const setRemoteServer = useRemoteStore((s) => s.setServer);

  const shortcutsOpen = useOverlayStore((s) => s.shortcutsOpen);
  const setShortcutsOpen = useOverlayStore((s) => s.setShortcutsOpen);
  const paletteSessions = useOverlayStore((s) => s.paletteSessions);
  const setPaletteSessions = useOverlayStore((s) => s.setPaletteSessions);
  const sidebarCollapsed = useLayoutStore((s) => s.sidebarCollapsed);
  const setSidebarCollapsed = useLayoutStore((s) => s.setSidebarCollapsed);
  const sidebarWidth = useLayoutStore((s) => s.sidebarWidth);
  const setSidebarWidth = useLayoutStore((s) => s.setSidebarWidth);
  const workspacePanelOpen = useLayoutStore((s) => s.workspacePanelOpen);
  const setWorkspacePanelOpen = useLayoutStore((s) => s.setWorkspacePanelOpen);
  const rightDockTreeWidth = useLayoutStore((s) => s.rightDockTreeWidth);
  const setRightDockTreeWidth = useLayoutStore((s) => s.setRightDockTreeWidth);
  const rightDockPreviewWidth = useLayoutStore((s) => s.rightDockPreviewWidth);
  const workspacePreviewActive = useLayoutStore((s) => s.workspacePreviewActive);
  const setWorkspacePreviewActive = useLayoutStore((s) => s.setWorkspacePreviewActive);
  const attentionChimeEvents = useRef(new Set<string>());
  const workspaceScopeActiveTabRef = useRef(activeTabId);
  // Runtime-ready bumps live in the signals store so the event handlers can raise them
  // without a setter threaded down from here (task 38).
  const workspaceControllerEpoch = useRefreshSignalsStore((s) => s.workspaceControllerEpoch);
  workspaceScopeActiveTabRef.current = activeTabId;
  // ContextPanel still uses this turn sequence for usage/session metadata;
  // WorkspacePanel listens to resource-level workspace revisions instead.
  useEffect(() => {
    startTerminalEventBridge();
    // tl1458：agent:event 通知事件落通知留档（Go 侧全部 notice 的单点接入，
    // tab 级 + operator 级一次覆盖）。只是追加一个订阅者，既有事件通路零变化。
    const unsubNotifyArchive = installNoticeEventArchive(onEvent);
    const unsub = onEvent((e) => {
      recordFrontendDiagnostic("runtime", "runtime.event", {
        action: e.kind,
        status: e.err ? "error" : "ok",
      });
      if (e.kind === "turn_done" || e.kind === "compaction_done") {
        bumpDockRefresh();
      }
      if (e.kind === "turn_done" || e.kind === "approval_request" || e.kind === "ask_request") {
        void loadSound().then((sound) => {
          if (sound.shouldPlayAttentionChimeForEvent(e, attentionChimeEvents.current)) {
            sound.playAttentionChime();
          }
          if (e.kind === "turn_done") {
            const chime = sound.turnDoneChimeChoice(e.err, e.outcome);
            if (chime === "attention") sound.playAttentionChime();
            else if (chime === "success") sound.playSuccessChime();
          }
        });
      }
    });
    // Runtime rebuilds (model/effort/settings switch) replace the controller,
    // whose approval/ask ids restart from "1" — stale dedupe keys would mute
    // the first prompt after a rebuild. agent:ready fires when a (re)build
    // completes; clear that tab's keys (or all, for tab-less ready events).
    const unsubReady = onReady((readyTabId) => {
      recordFrontendDiagnostic("runtime", "runtime.ready", { ready: true, hasActiveTab: Boolean(readyTabId) });
      if (attentionChimeEvents.current.size > 0) {
        void loadSound().then((sound) => sound.clearAttentionChimeKeys(attentionChimeEvents.current, readyTabId));
      }
      // A failed startup (lease blocked, no model) never emits agent events,
      // so the tabMetas list would keep the stale "starting" runtime and the
      // takeover banner/button would have nothing to render. Refresh the list
      // on every ready signal — the coordinator bounds the fetch rate.
      void refreshTabMetas();
      if (!readyTabId || readyTabId === workspaceScopeActiveTabRef.current) {
        bumpWorkspaceControllerEpoch();
      }
    });
    // Model/effort/token-mode switches and clear-while-running replace the
    // controller WITHOUT an agent:ready — they signal runtime:rebuilt instead
    // (a ready here would trigger a full session reload the UI already did).
    const unsubRebuilt = onRuntimeRebuilt((rebuiltTabId) => {
      recordFrontendDiagnostic("runtime", "runtime.rebuilt", { ready: true, hasActiveTab: Boolean(rebuiltTabId) });
      if (attentionChimeEvents.current.size > 0) {
        void loadSound().then((sound) => sound.clearAttentionChimeKeys(attentionChimeEvents.current, rebuiltTabId));
      }
      if (!rebuiltTabId || rebuiltTabId === workspaceScopeActiveTabRef.current) {
        bumpWorkspaceControllerEpoch();
      }
    });
    // The backend pushes authoritative per-tab meta after state changes that
    // produce no agent events (e.g. a lease-blocked startup). Refresh the list
    // so the takeover banner/button render even when the active tab differs.
    return () => {
      unsubNotifyArchive();
      unsub();
      unsubReady();
      unsubRebuilt();
    };
  }, []);

  useEffect(() => {
    recordFrontendDiagnostic("app", "app.surface", {
      hasActiveTab: Boolean(activeTabId),
      tabCount: tabMetas.length,
    });
  }, [activeTabId, tabMetas.length]);

  // Task 38 B7: tab ordering and the two preference mirrors.
  const {
    tabOrderIds,
    setTabOrderIds,
    navigationSurfaceIntent,
    setNavigationSurfaceIntent,
    startupUpdateChecksEnabled,
    setStartupUpdateChecksEnabled,
    quickCommands,
    setQuickCommands,
  } = useTabNavigationOwner();

  // Task 721: the composer picker's bottom entry opens the shared quick-command
  // manager dialog (same implementation as the settings entry). The mirror here
  // holds the full stored list (disabled entries included) — the dialog edits
  // it and this callback persists the full next list, then mirrors it so the
  // picker reflects changes without waiting for a full settings reload.
  const [quickCommandsManagerOpen, setQuickCommandsManagerOpen] = useState(false);
  const saveQuickCommandsFromComposer = useCallback(async (next: QuickCommandEntry[]) => {
    try {
      await app.SetQuickCommands(next);
      setQuickCommands(next);
    } catch (e) {
      console.warn("saveQuickCommands failed", e);
    }
  }, [setQuickCommands]);

  // Task 960: agent-side edits (set_quick_commands tool) persist through the
  // same App.SetQuickCommands save path and push the saved list back on this
  // event, so the composer picker reflects them without a settings reload.
  useEffect(() => {
    if (typeof window === "undefined" || !window.runtime) return;
    return window.runtime.EventsOn("app:quick-commands-changed", (payload: unknown) => {
      if (Array.isArray(payload)) setQuickCommands(payload as QuickCommandEntry[]);
    });
  }, [setQuickCommands]);

  // tl1401: a recovery-copy consolidation rewrites the main transcript on
  // disk. Tabs showing that session reload in place on this event — without
  // it the pane keeps the open-time snapshot and the user reads stale content
  // as lost history (20261105 实测). The reason lands as synthesize-done in
  // the session monitor, so the reload is diagnosable like every other hydrate.
  useConsolidatedSessionReload(reloadTranscriptsForConsolidatedSession);

  // Task 38 B6: composer profiles keyed by tab.
  const { composerProfilesByTab, setComposerProfilesByTab } = useComposerProfileStore();

  // Task 38 B4: which dialog surface is open.
  const {
    tasksOpen,
    setTasksOpen,
    takeoverDialogTab,
    setTakeoverDialogTab,
    questionSearchOpen,
    setQuestionSearchOpen,
    reclaimBusyTab,
    setReclaimBusyTab,
  } = useDialogSurfaceOwner();

  // Task 38 B3: reveal signals and the project-tree time filter.
  const {
    tabRevealSignal,
    setTabRevealSignal,
    transcriptRevealSignal,
    setTranscriptRevealSignal,
    topicTimeFilter,
    setTopicTimeFilter,
  } = useTranscriptRevealOwner();

  // Task 38 B2: viewport and live-resize geometry now lives in app-runtime.
  // The destructuring keeps the same names so no call site changes.
  const {
    sidebarResizing,
    setSidebarResizing,
    liveSidebarWidth,
    setLiveSidebarWidth,
    viewportWidth,
    setViewportWidth,
    viewportHeight,
    setViewportHeight,
    workspacePanelResizing,
    setWorkspacePanelResizing,
    liveWorkspacePanelRenderWidth,
    setLiveWorkspacePanelRenderWidth,
    liveTerminalHeight,
    setLiveTerminalHeight,
  } = useViewportMetricsOwner();

  const terminalResizing = liveTerminalHeight !== null;
  const workspacePanelMaximized = useLayoutStore((s) => s.workspacePanelMaximized);
  const setWorkspacePanelMaximized = useLayoutStore((s) => s.setWorkspacePanelMaximized);
  const rightDockMode = useLayoutStore((s) => s.rightDockMode);
  const setRightDockMode = useLayoutStore((s) => s.setRightDockMode);
  const terminalPanelOpen = useLayoutStore((s) => s.terminalPanelOpen);
  const setTerminalPanelOpen = useLayoutStore((s) => s.setTerminalPanelOpen);
  const prefetchTerminalChunk = useCallback(() => {
    void import("./components/TerminalPanel");
  }, []);
  const { mounted: terminalContentVisible, fitEnabled: terminalFitEnabled, prefetch: prefetchTerminalPanel } = useWarmTerminalPanel(terminalPanelOpen, terminalResizing, !managementActive, prefetchTerminalChunk);
  const terminalHeight = useLayoutStore((s) => s.terminalHeight);
  const setTerminalHeight = useLayoutStore((s) => s.setTerminalHeight);
  // Invalidation counters live in a store so any region can bump them without a
  // callback chain through the tree (task 38).
  const dockRefreshKey = useRefreshSignalsStore((s) => s.dockRefreshKey);
  const fileRefRefreshKey = useRefreshSignalsStore((s) => s.fileRefRefreshKey);
  const refreshComposerFileRefs = useCallback(() => bumpFileRefRefresh(), []);
  const composerFileRefRefreshKey = `${dockRefreshKey}:${fileRefRefreshKey}`;
  const projectRevision = useRefreshSignalsStore((s) => s.projectRevision);
  const [activeTopicTurns, setActiveTopicTurns] = useState<number | undefined>(undefined);
  // Task 38 B1: the composer insert family is owned by its module; the
  // terminal-output port keeps the direct bridge call the monolith used.
  const composerInsertPorts = useMemo(() => ({
    terminalOutput: (tabId: string, sessionId: string) => app.TerminalOutputForTab(tabId, sessionId),
  }), []);
  const {
    activePlanRevisionInsertRequest,
    composerInsertRequest,
    selectedTextRequest,
    setInsertTarget,
    handleRevisionActiveChange,
    replaceComposerInsert,
    prefillSubagentCommand,
    insertQuickCommand,
    insertComposerIntoTab,
    clearComposerInsertForTab,
    addWorkspaceTextToComposer,
    addTerminalOutputToComposer,
    addSelectedTextToComposer,
    addTerminalSelectionToComposer,
    addWorkspaceCodeToComposer,
  } = useComposerInsertOwner({ activeTabId, approval: state.approval, t, showToast, ports: composerInsertPorts });
  const transientOverlayDismissSignal = useOverlayStore((s) => s.transientOverlayDismissSignal);
  const setTransientOverlayDismissSignal = useOverlayStore((s) => s.setTransientOverlayDismissSignal);
  // Task 505: the session wall joins the transient-overlay family — any
  // "dismiss transient overlays" pulse (e.g. the palette reopening) closes it.
  // Task 627: the wall's palette entry provably fires, yet the packaged app
  // never shows the wall — so every pulse that could kill it now leaves a
  // desktop.log breadcrumb (feature=overlays) and the close names its trigger.
  const sessionWallSignalRef = useRef(transientOverlayDismissSignal);
  const sessionWallOpenRef = useRef(false);
  sessionWallOpenRef.current = sessionWallOpen;
  useEffect(() => {
    if (transientOverlayDismissSignal !== sessionWallSignalRef.current) {
      sessionWallSignalRef.current = transientOverlayDismissSignal;
      if (sessionWallOpenRef.current) {
        reportFrontendLog("sessionWall", "closed by dismiss pulse", "the wall was open when a transient-overlay dismiss pulse landed");
        setSessionWallOpen(false);
      }
    }
  }, [transientOverlayDismissSignal]);
  // Platform comes from the shared chrome store, which owns the same value AppRuntime
  // reads: one source, so the two surfaces cannot disagree (task 38).
  const desktopPlatform = useWindowChromeStore((s) => s.platform);
  const windowsFramelessChrome = desktopPlatform === "windows";
  const [mainWindowMaximised, syncMainWindowMaximised] = useWindowsMaximised(windowsFramelessChrome);
  useWailsResizeFix(windowsFramelessChrome, mainWindowMaximised);
  const statusBarStyle = useShellPrefsStore((s) => s.statusBarStyle);
  const statusBarItems = useShellPrefsStore((s) => s.statusBarItems);
  const [renamingTopicId, setRenamingTopicId] = useState<string | null>(null);
  const [topicTitleDraft, setTopicTitleDraft] = useState("");
  // tl1413b: rename receipts pushed to the sidebar tree as an optimistic paint.
  // Renames entered outside the tree (top-bar title editor, history panel) go
  // through the same shared renameTopic / RenameTopic call, but the
  // refreshSignal refresh() only reloads pinned shells — expanded-folder rows
  // would stay stale until the changed-v2 round-trip. The patch is the same
  // mechanism the tree's own rename entry uses (projectTreeWithTopicTitle).
  const [topicTitlePatch, setTopicTitlePatch] = useState<{ topicId: string; title: string; seq: number } | null>(null);
  const topicTitlePatchSeqRef = useRef(0);
  const pushTopicTitlePatch = useCallback((topicId: string, title: string) => {
    topicTitlePatchSeqRef.current += 1;
    setTopicTitlePatch({ topicId, title, seq: topicTitlePatchSeqRef.current });
  }, []);
  const topicExportOpen = useOverlayStore((s) => s.topicExportOpen);
  const setTopicExportOpen = useOverlayStore((s) => s.setTopicExportOpen);
  // Same value the layout store already owns; the sidebar toggle animation reads it
  // from there (task 38).
  const sidebarTogglePressed = useLayoutStore((s) => s.sidebarTogglePressed);
  const setSidebarTogglePressed = useLayoutStore((s) => s.setSidebarTogglePressed);
  // The clear-context flag is shared: useSessionClearCommands raises it from the
  // command surface, this component renders the decision footer (task 38).
  const clearContextPending = useOverlayStore((s) => s.clearContextPending);
  const setClearContextPending = useOverlayStore((s) => s.setClearContextPending);
  const [backgroundRuntimes, setBackgroundRuntimes] = useState<BackgroundRuntimeView[]>([]);
  // tl1953 r2: 「在主区打开」→ 子代理回放独立 tab（tl1441 channel 伪实体同型
  // 前端注册表）。tl1664 的「主 pane 替换 + Composer 只读」形态退役：回放 tab
  // 激活时以叠层占位，Go 侧活动会话与主转录保持挂载（切回即见、输入区可用）；
  // tab 自带 sessionPath，会话切换不再需要强制关闭回放。
  const [subagentReplayTabEntries, setSubagentReplayTabEntries] = useState<SubagentReplayTabEntry[]>(loadOpenSubagentReplayTabs);
  const [activeSubagentReplayTabIdState, setActiveSubagentReplayTabIdState] = useState<string | null>(loadActiveSubagentReplayTabId);
  useEffect(() => onSubagentReplayTabsChange(() => {
    setSubagentReplayTabEntries(loadOpenSubagentReplayTabs());
    setActiveSubagentReplayTabIdState(loadActiveSubagentReplayTabId());
  }), []);
  const subagentReplaySurfaceActive = activeSubagentReplayTabIdState !== null;
  // Task 557: running foreground (synchronous) sub-agents across all tabs —
  // the third running-work source for the capsule (foreground children never
  // register as jobs). Same 1s cadence as the background runtime list.
  const [foregroundSubagents, setForegroundSubagents] = useState<ForegroundSubagentView[]>([]);
  const [workspaceConflict, setWorkspaceConflict] = useState<WorkspaceConflictView | null>(null);
  const [pendingClose, setPendingClose] = useState<{ tabId: string; work: ActiveWorkView; stopping: boolean } | null>(null);
  const [worktreeMergeTabId, setWorktreeMergeTabId] = useState<string | null>(null);
  const topicRenameSkipCommitRef = useRef(false);
  const prevDecisionSurfaceRef = useRef<AppDecisionSurfaceKind | null>(null);
  const decisionSurfaceRef = useRef<AppDecisionSurfaceKind | null>(null);
  const topicRenameCommitHandledRef = useRef(false);
  const appRef = useRef<HTMLDivElement>(null);
  const layoutRef = useRef<HTMLDivElement>(null);
  useManagementWorkspace(layoutRef, managementActive);
  const workspacePanelResizeFinishRef = useRef<(() => void) | null>(null);
  const sidebarTogglePressTimerRef = useRef<number | null>(null);

  // Persist window geometry across launches.
  useWindowStatePersistence();
  useViewportHeightVar();
  useEffect(() => () => workspacePanelResizeFinishRef.current?.(), []);
  useEffect(() => {
    document.documentElement.setAttribute("data-platform", desktopPlatform);
  }, [desktopPlatform]);

  const refreshBackgroundRuntimes = useCallback(async () => {
    try {
      setBackgroundRuntimes(await app.BackgroundRuntimes());
    } catch {
      // The global recovery entry is supplementary; the active-tab job list
      // remains available even when the detached-runtime list is unavailable.
    }
    // Task 557: same cadence, independent failure — a sub-agent listing error
    // must not blank the job rows that already rendered.
    try {
      setForegroundSubagents(asArray(await app.RunningSubagents()));
    } catch {
      // Keep the previous snapshot; the next tick retries.
    }
  }, []);

  const handleJobsRefresh = useCallback(() => {
    void refreshJobs();
    void refreshBackgroundRuntimes();
  }, [refreshJobs, refreshBackgroundRuntimes]);

  useEffect(() => {
    let disposed = false;
    const refresh = async () => {
      if (disposed) return;
      await refreshBackgroundRuntimes();
    };
    void refresh();
    const timer = window.setInterval(() => void refresh(), 1000);
    return () => {
      disposed = true;
      window.clearInterval(timer);
    };
  }, [refreshBackgroundRuntimes]);

  useEffect(() => {
    // Split view (task 70, D): a running pane now means either pane. Inspecting only
    // the active tab would leave a write conflict opened by the secondary pane
    // unwatched, which is precisely the case the split exists to create.
    const activeRunning = activeTabId && state.running ? activeTabId : undefined;
    const secondaryTabId = splitState.secondaryTabId;
    const secondaryRunning = secondaryTabId && tabMetas.some((tab) => tab.id === secondaryTabId && tab.running)
      ? secondaryTabId
      : undefined;
    const inspectedTabId = activeRunning ?? secondaryRunning;
    if (!inspectedTabId) {
      setWorkspaceConflict(null);
      return;
    }
    let disposed = false;
    const inspect = async () => {
      try {
        const conflict = await app.WorkspaceConflictForTab(inspectedTabId);
        if (!disposed) setWorkspaceConflict(conflict.state === "none" ? null : conflict);
      } catch {
        if (!disposed) setWorkspaceConflict(null);
      }
    };
    void inspect();
    const timer = window.setInterval(() => void inspect(), 500);
    return () => {
      disposed = true;
      window.clearInterval(timer);
    };
  }, [activeTabId, state.running, splitState.secondaryTabId, tabMetas]);

  // Task 627: the reason rides the breadcrumb — one line per user-visible
  // transition (palette open, settings jump, …), so a log tail explains why
  // transient surfaces (including the session wall) closed.
  const closeTransientOverlays = useCallback((reason = "unspecified") => {
    reportFrontendLog("overlays", "transient dismiss", reason);
    setTransientOverlayDismissSignal((signal) => signal + 1);
  }, []);




  // Task 38 B1b: the sidebar IM state moved into app-runtime/sidebarIm.ts. The
  // aliases keep every consumer below untouched.
  const {
    connections: sidebarImConnections,
    topicSources: imTopicSources,
    setConnections: setSidebarImConnections,
    setTopicSources: setImTopicSources,
    detailConnectionId: sidebarImDetailConnectionId,
    setDetailConnectionId: setSidebarImDetailConnectionId,
    reload: reloadSidebarImConnections,
    refreshFromSettings: refreshSidebarImConnectionsFromSettings,
  } = useSidebarImOwner(t);

  const openBotSettings = useCallback(() => {
    closeTransientOverlays("bots settings");
    setSidebarImDetailConnectionId("");
    setSettingsFocus(null);
    setSettingsTarget("bots");
  }, [closeTransientOverlays]);

  const openBotAllowlistSettings = useCallback((connectionId: string) => {
    closeTransientOverlays("bot allowlist settings");
    setSidebarImDetailConnectionId("");
    setSettingsFocus({ target: "bot-allowlist", connectionId });
    setSettingsTarget("bots");
  }, [closeTransientOverlays]);

  const pulseSidebarToggle = useCallback(() => {
    if (typeof window === "undefined") return;
    if (sidebarTogglePressTimerRef.current !== null) {
      window.clearTimeout(sidebarTogglePressTimerRef.current);
    }
    setSidebarTogglePressed(true);
    sidebarTogglePressTimerRef.current = window.setTimeout(() => {
      sidebarTogglePressTimerRef.current = null;
      setSidebarTogglePressed(false);
    }, 260);
  }, []);

  const anchorAppScrollToChat = useCallback(() => {
    if (typeof window === "undefined") return;
    const el = appRef.current;
    if (!el) return;
    const pin = () => {
      el.scrollLeft = 0;
    };
    pin();
    window.requestAnimationFrame(pin);
    window.setTimeout(pin, 300);
  }, []);

  useEffect(() => {
    return () => {
      if (sidebarTogglePressTimerRef.current !== null) {
        window.clearTimeout(sidebarTogglePressTimerRef.current);
      }
    };
  }, []);

  useEffect(() => {
    let cancelled = false;
    const override = browserPlatformOverride();
    if (override) {
      setDesktopPlatform(override);
      return () => {
        cancelled = true;
      };
    }
    void app.Platform()
      .then((value) => {
        if (!cancelled) setDesktopPlatform(normalizeDesktopPlatform(value));
      })
      .catch((e) => {
        console.warn("platform probe failed", e);
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const applyDesktopPreferences = useCallback(
    (settings: Pick<SettingsView, "desktopTheme" | "desktopThemeStyle" | "desktopTerminalTheme" | "desktopLayoutStyle" | "desktopLanguage" | "checkUpdates" | "statusBarStyle" | "statusBarItems" | "conversationWidth" | "quickCommands"> & { autopilot?: boolean; reasoningDisplayMode?: string; reasoningDisplayModeExplicit?: boolean; experimentalRestartUpdate?: boolean; experimentalSessionMonitor?: boolean; experimentalSplitView?: boolean; experimentalFeedback?: boolean; experimentalTodoSidebar?: boolean; experimentalPromptHistoryPicker?: boolean; experimentalQuestionSearch?: boolean; experimentalCompletionSummary?: boolean; experimentalQuickCommands?: boolean; experimentalMimoTts?: boolean; experimentalTabCompress?: boolean; tabPermissionIndicator?: string; experimentalCollabGroupView?: boolean; experimentalCollabHub?: boolean; experimentalSessionCollabAutoFold?: boolean; experimentalTrajectoryView?: boolean; experimentalSidebarHoverLeft?: boolean; experimentalSidebarHoverRight?: boolean; experimentalApprovalSelect?: boolean; experimentalTableWrap?: boolean; experimentalSendTargetSelect?: boolean; experimentalSmoothScrollFollow?: boolean; experimentalWorkflowPanel?: boolean; experimentalWorkflowTemplates?: boolean; experimentalPerfMonitor?: boolean; experimentalDraftRewrite?: boolean; experimentalEditResend?: boolean; experimentalComposerToolsFold?: boolean; goalBudgetConfirm?: boolean; goalTokenBudget?: number; experimentalCacheTuning?: boolean; maxCachedTabs?: number; historyBodyBudgetMb?: number; markdownBudgetMb?: number; experimentalActiveTabResident?: boolean }) => {
      const nextTheme = normalizeThemePreference(settings.desktopTheme);
      const nextStyle = normalizeThemeStyleForTheme(settings.desktopThemeStyle, nextTheme);
      applyConfiguredBaseAppearance(nextTheme, nextStyle);
      applyTerminalThemePreference(settings.desktopTerminalTheme);
      applyConversationWidth(settings.conversationWidth);
      const nextLayoutStyle = normalizeDesktopLayoutStyle(settings.desktopLayoutStyle);
      setDesktopLayoutStyle(nextLayoutStyle);
      saveCachedLayoutStyle(nextLayoutStyle);
      saveCachedAppearance(nextTheme, nextStyle);
      applyLayoutStyleDefaults();
      setLocalePref(normalizeLangPref(settings.desktopLanguage));
      setRestartUpdateEnabled(Boolean(settings.experimentalRestartUpdate));
      // Task 123: the monitor board is opt-in; disabling it also closes the panel.
      setSessionMonitorEnabled(Boolean(settings.experimentalSessionMonitor));
      // Task 70-1: the split stays hidden unless this experiment switch is on.
      setSplitViewEnabled(Boolean(settings.experimentalSplitView));
      // Task 121: the feedback inbox is opt-in; disabling it also closes the panel.
      setFeedbackEnabled(Boolean(settings.experimentalFeedback));
      // Task 259: the todo sidebar is a boot snapshot — the flag read here is
      // the one this process runs with until the next restart.
      setTodoSidebarEnabled(Boolean(settings.experimentalTodoSidebar));
      // tl2053 B1：子代理面板/详情视图 gate 随「子代理」页移除退役——面板恒显
      // （显隐仍听侧栏标签显隐墙）、详情视图恒走增强形态（false 分支已删），
      // 旧配置值忽略。
      // Task 261: composer history picker + narrowed ArrowUp, same boot snapshot.
      setPromptHistoryPickerEnabled(Boolean(settings.experimentalPromptHistoryPicker));
      // Task 318.3: draft persistence gate — off (default) means no reads and
      // no writes for the whole session; flips live on the settings refresh.
      // tl2053 B2：composerDraft/selectionActions 快照项随撤开关退役——草稿恒持久化、
      // 悬浮卡恒开（两 gate 与其 store/模块一并退役）。
      // tl1817: the MiMo TTS speak gate rides the same boot snapshot (task
      // 514 rule); the speak path re-checks the credential server-side per
      // click, so the flip lands on the next read-aloud without restart.
      setMimoTtsEnabled(Boolean(settings.experimentalMimoTts));
      // Task 265/262 lab intake: the render-surface flags ride the same boot
      // snapshot (nil-means-on resolved server-side); the agent-side three are
      // consumed in Go and only feed the lab pane from the settings view.
      applyLabFlags({
        questionSearch: settings.experimentalQuestionSearch ?? true,
        completionSummary: settings.experimentalCompletionSummary ?? true,
        quickCommands: settings.experimentalQuickCommands ?? false,
        // tl2053 B1：subagentPanel/subagentTps/subagentDetail 快照项随撤开关
        // 退役（恒开，无 flag 可 apply；tl1741 workflowPanel 同款）。
        // tl2053 B3：sessionWall 快照项随撤开关退役（图墙恒开，无 flag 可
        // apply——tl1741 workflowPanel 同款）。
        // Task 506: tab-strip adaptive compression (tiered width once >8 tabs,
        // floor 84px); default-false, re-applied on every settings save.
        tabCompress: settings.experimentalTabCompress ?? false,
        // tl1746: embedded read-only tasklist panel (default-false — 铁律 2,
        // off keeps the palette item list byte-for-byte unchanged; re-applied
        // on settings save, no restart).
        // 任务 704: trajectory view switch (default-false — 铁律 2, off keeps
        // the transcript as the only surface); re-applied on settings save.
        trajectoryView: settings.experimentalTrajectoryView ?? false,
        // 任务 783: OpenCode Go usage sidebar gate (default-false — while off
        // the right-dock card renders nothing and issues no network call, the
        // 163 前端门 extended to the sidebar); re-applied on settings save.
        // 任务 826: sidebar hover-to-expand gates (default-false — 铁律 2,
        // with a switch off no hover zone renders and no handler is armed);
        // re-applied on settings save.
        sidebarHoverLeft: settings.experimentalSidebarHoverLeft ?? false,
        sidebarHoverRight: settings.experimentalSidebarHoverRight ?? false,
        // 任务 940: composer 权限选择器形态二选一（default-false — 铁律 2，
        // off 时 composer 权限区与引入前逐字节一致）；保存即换态免重启。
        approvalSelect: settings.experimentalApprovalSelect ?? false,
        // 任务 959 ①：对话表格按栏宽自动换行（default-false — 铁律 2，
        // off 时转录表格与引入前逐字节一致）；保存即换态免重启。
        tableWrap: settings.experimentalTableWrap ?? false,
        // 任务 959 ②：composer 发送目标选择器形态二选一（default-false —
        // 铁律 2，off 时三按钮组与引入前逐字节一致）；保存即换态免重启。
        sendTargetSelect: settings.experimentalSendTargetSelect ?? false,
        // tl 1165：流式滚动平滑跟随（default-false — 铁律 2，off 时每次流式
        // 尾部写入瞬移定位逐字节一致）；保存即换态免重启。
        smoothScrollFollow: settings.experimentalSmoothScrollFollow ?? false,
        // 任务 686: workflow visualization panel gate (default-false — 铁律 2,
        // off = palette byte-for-byte unchanged, panel chunk never loads);
        // re-applied on settings save.
        // tl1741：workflowPanel / workflowTemplates 条目随撤开关删除（面板与
        // 模板常显，无 flag 可 apply）。
        // 任务 932: 概览 events 大小行门控（并入监控卡 perf monitor 行，
        // experimentalPerfMonitor）——关闭时不渲染任何 DOM；保存即换态。
        perfMonitor: settings.experimentalPerfMonitor ?? false,
        // 任务 1024: composer 草稿优化（发送左侧改写按钮）。默认关（铁律 2：
        // 关闭时 composer 工具栏与引入前逐字节一致）；保存即换态。
        draftRewrite: settings.experimentalDraftRewrite ?? false,
        // tl1544: 运行中编辑历史消息回溯重发。默认关（运行中编辑入口维持
        // 拒绝现状）；保存即换态。
        editResend: settings.experimentalEditResend ?? false,
        // tl1718: composer 工具组默认折叠。默认关（铁律 2：折叠仍只由宽度
        // 驱动——窄折宽不折，与引入前逐字节一致）；保存即换态免重启。
        composerToolsFold: settings.experimentalComposerToolsFold ?? false,
        // tl1855：startupSplash 快照项随撤开关退役（遮罩恒显，件①）。
      });
      // 任务 651: tab permission indicator three-mode setting (badge | off |
      // background) — the server resolves the legacy 504 tint bool; re-applied
      // on every settings save, no restart.
      applyTabPermissionIndicator(settings.tabPermissionIndicator);
      // One line per startup so a missing rail entry can be traced from desktop.log
      // instead of guessed at (the switches read back correctly in config.toml).
      // tl2432: the cache-tuning line reports the snapshot the entry just
      // pushed, so "saved but never applied" regressions are traceable from
      // the log alone.
      reportFrontendLog("desktop-prefs", "experiment flags", `restartUpdate=${Boolean(settings.experimentalRestartUpdate)} sessionMonitor=${Boolean(settings.experimentalSessionMonitor)} splitView=${Boolean(settings.experimentalSplitView)} feedback=${Boolean(settings.experimentalFeedback)} todoSidebar=${Boolean(settings.experimentalTodoSidebar)} historyPicker=${Boolean(settings.experimentalPromptHistoryPicker)}`);
      reportFrontendLog("desktop-prefs", "cache tuning", `enabled=${Boolean(settings.experimentalCacheTuning)} tabs=${settings.maxCachedTabs ?? 0} bodyMb=${settings.historyBodyBudgetMb ?? 0} markdownMb=${settings.markdownBudgetMb ?? 0} activeTabResident=${Boolean(settings.experimentalActiveTabResident)}`);
      setStartupUpdateChecksEnabled(settings.checkUpdates !== false);
      setStatusBarStyle(settings.statusBarStyle === "text" ? "text" : "icon");
      // 任务 705: cross-session message auto-fold — written once per settings
      // load, read by the transcript renderer (collabDisplay store, 铁律 2
      // default off = render in full); re-applied on every settings save.
      setCollabAutoFold(settings.experimentalSessionCollabAutoFold);
      // Task 262: with the quick-commands gate off the composer menu hides by
      // serving an empty list — the stored snippets themselves are untouched.
      setQuickCommands(settings.experimentalQuickCommands === true ? settings.quickCommands ?? [] : []);
      // tl1796 r2：autopilot 档恒显（装机实测打回 opt-in 门），此处不再有
      // 任何键读取/状态写入——tl1741 曾撤的读源链与一期新键链一并消亡。
      setStatusBarItems(settings.statusBarItems);
      hydrateReasoningDisplayMode(settings.reasoningDisplayMode, settings.reasoningDisplayModeExplicit === true);
      // tl1835：goalMode 激活确认弹窗开关 + 默认预算 readback（保存即生效，
      // 免重启；激活门控与弹窗预填都读这两个）。
      setGoalBudgetConfirmEnabled(Boolean(settings.goalBudgetConfirm));
      setGoalTokenBudgetTokens(Number(settings.goalTokenBudget ?? 0));
      // tl2432: cache tuning + residency ride this same snapshot. This callback
      // IS the real desktop entry — the boot sync (DesktopStartupSettings) and
      // every settings save (SettingsPanel onChanged) both land here — so the
      // store ceilings follow the switch without a restart, replacing the dead
      // useDesktopPreferences push (zero production callers,
      // reachability-baseline.json). Switch off resets the overrides to the
      // shipped defaults inside the entry; the residency policy is an
      // independent switch and flips live either way.
      applyCacheTuningFromSettings(settings);
    },
    [setLocalePref],
  );

  useEffect(() => {
    setReasoningDisplayPending();
    let cancelled = false;
    const syncDesktopPreferences = async () => {
      const legacyLanguage = readLegacyLangPref();
      const legacyTheme = readLegacyThemePreference();
      if (legacyLanguage || legacyTheme.hasValue) {
        await app.MigrateDesktopPreferences(legacyLanguage, legacyTheme.theme, legacyTheme.style);
        clearLegacyLangPref();
        clearLegacyThemePreference();
      }
      const [settings, runtimeStatus] = await Promise.all([
        app.DesktopStartupSettings(),
        loadBotRuntimeStatus(),
      ]);
      if (cancelled) return;
      applyDesktopPreferences(settings);
      applyConfigWarningSnapshot(settings.configWarnings, settings.configWarningsRevision);
      hydrateDisplayMode(settings.displayMode);
      setSidebarImConnections(sidebarImConnectionsFromBot(settings.bot, t, runtimeStatus, typeof window === "undefined" || Boolean(window.runtime)));
      setImTopicSources(sidebarImTopicSourcesFromBot(settings.bot, t));
      // Load unified theme experience after base appearance so pack tokens win.
      {
        try {
          const { loadThemeExperience, applyExperienceToDOM } = await import("./lib/themeExperience");
          const exp = await loadThemeExperience();
          if (cancelled) return;
          applyExperienceToDOM(exp);
        } catch (err) {
          console.warn("theme experience load failed", err);
          try {
            const active = await app.GetActiveThemePack();
            if (cancelled) return;
            if (active?.pack) applyThemePack(active.pack);
            else clearThemePack();
          } catch {
            clearThemePack();
          }
        }
        // Task 55: release the splash gate. Reached on both paths - a failed pack
        // load must not hold the splash beyond the component's own 6s ceiling.
        if (!cancelled) markAppearanceReady();
      }
    };
    void syncDesktopPreferences().catch((e) => {
      console.warn("desktop preferences sync failed", e);
      setStartupUpdateChecksEnabled(true);
      hydrateReasoningDisplayMode("auto", false);
    });
    return () => {
      cancelled = true;
    };
  }, [applyConfigWarningSnapshot, applyDesktopPreferences, t]);

  useEffect(() => {
    setSidebarImDetailConnectionId((current) => {
      if (!current) return "";
      return sidebarImConnections.some((connection) => connection.id === current) ? current : "";
    });
  }, [sidebarImConnections]);

  // Open settings when the native menu item (CmdOrCtrl+,) is activated.
  // Platform scope (task 622): desktop/menu.go builds the native menu on macOS
  // only, so this event ever fires on darwin — on Windows/Linux it is a dead
  // path and the live settings chord is the frontend useGlobalShortcut
  // ("settings.open") below. This is the single listener for the event; the
  // duplicate in the unmounted app-runtime tree was removed in the same task.
  useEffect(() => {
    if (typeof window === "undefined" || !window.runtime) return;
    return window.runtime.EventsOn("app:open-settings", () => {
      closeTransientOverlays("app:open-settings event");
      setSettingsTarget(useAppNavigationStore.getState().lastSettingsTarget);
    });
  }, [closeTransientOverlays]);
  useEffect(() => {
    // tl2118 面 2：拖窗缩放 window.resize 走 rAF 帧级合流 + 值相等守卫，
    // 消除逐像素直调 setViewportWidth/Height 引发的 8,084 行 App 根全树重协调。
    return bindCoalescedWindowResize(setViewportWidth, setViewportHeight);
  }, [setViewportHeight, setViewportWidth]);

  const [pendingPlanRevisionsByTab, setPendingPlanRevisionsByTab] = useState<Record<string, string>>({});
  // The hook owns both halves; App.tsx previously kept a local copy of the state and
  // a near-identical change handler, so inbound metadata landed in a map nothing
  // read (task 38).
  const { invocationMetadataByTab, handleInvocationMetadataChange } = useInvocationMetadata();
  const pendingPlanRevisionSendingTabsRef = useRef(new Set<string>());
  const footerHeight = useLayoutStore((s) => s.footerHeight);
  const setFooterHeight = useLayoutStore((s) => s.setFooterHeight);
  const footerRef = useRef<HTMLElement>(null);
  const activeTabIdRef = useRef(activeTabId);
  const commitThenSendRef = useRef<(
    tabId: string,
    displayText: string,
    submitText?: string,
    structured?: StructuredInvocationSubmit,
    initialGoal?: {
      goal: string;
      collaborationMode: CollaborationMode;
      toolApprovalMode: ToolApprovalMode;
    },
    awaitReceipt?: boolean,
    refSummary?: string,
    composerStarted?: number,
  ) => Promise<SendTurnOutcome | undefined>>(async () => undefined);
  const rightDockDetailActive = rightDockMode !== "context" && workspacePreviewActive;
  // tl1108 方案 E: width is three-state. No open file ⇒ the narrow 246px rail;
  // an open file ⇒ min(720, viewport×46%) widened content; a user drag stores
  // its value in rightDockTreeWidth and that remembered value then wins.
  // 对话区保底 380px —— 面板可用宽度先按该保底截断，再谈加宽。
  const sideDockWideActive = useLayoutStore((s) => s.sideDockWideActive);
  // tl1129: 用户显式调过宽度（拖动/键盘/双击复位写入 rightDockTreeWidth）后，
  // 窄态不再把 preferred 钉死在 246——否则拖宽松手瞬间被公式打回 rail（装机
  // 反馈的「宽度调整好后自动回缩」）。tl1129 返修：指示位持久化，折叠/展开
  // 与跨重启都保留用户宽度（用户拍板：宽度记忆为核心）。
  const sideDockUserWidthActive = useLayoutStore((s) => s.sideDockUserWidthActive);
  // tl1426（需求①）：子代理详情态分支。面板上报 subagentsDetailWideActive 时
  // dock 宽度默认 1:1（对话区↔dock 对半）；用户显式调过宽度（拖动松手/键盘/
  // 加宽按钮经 setSavedWorkspacePanelWidth 写入，随 localStorage 持久化）后
  // 改记用户值——跨重启保留。文件/概览 tab 的 720 宽态族（sideDockWideActive）
  // 与 tl1129 用户宽度族不受影响，公式链只在最前面加了一级。
  const subagentsDetailWideActive = useLayoutStore((s) => s.subagentsDetailWideActive);
  const subagentDetailDockWidth = useLayoutStore((s) => s.subagentDetailDockWidth);
  const subagentDetailUserWidthActive = useLayoutStore((s) => s.subagentDetailUserWidthActive);
  const sideDockWideTargetWidth = useMemo(() => {
    const viewportCap = Math.round(viewportWidth * SIDE_DOCK_WIDE_VIEWPORT_RATIO);
    // 对话区保底 380px（tl1108 规格 3.1/踩坑 3）：窄窗口时面板不加满。
    const available = Math.max(
      0,
      viewportWidth - (sidebarCollapsed ? 0 : sidebarWidth) - SIDE_DOCK_PANEL_CHAT_FLOOR - WORKSPACE_RESIZER_WIDTH,
    );
    return Math.min(SIDE_DOCK_WIDE_TARGET_WIDTH, viewportCap, available);
  }, [sidebarCollapsed, sidebarWidth, viewportWidth]);
  // tl1426: 子代理详情态的 1:1 目标宽——对话区保底（CHAT_MIN_WIDTH）先于
  // 对半生效，与宽态公式的保底顺序同源。
  const subagentDetailSplitTarget = useMemo(
    () =>
      subagentDetailSplitTargetWidth({
        viewportWidth,
        sidebarWidth,
        sidebarCollapsed,
        resizerWidth: WORKSPACE_RESIZER_WIDTH,
        chatMinWidth: CHAT_MIN_WIDTH,
      }),
    [sidebarCollapsed, sidebarWidth, viewportWidth],
  );
  // The dock keeps one width across tab switches (context/files/changed):
  // the tree width is the single source so toggling tabs never resizes the
  // sidebar. Preview detail stays inside the dock without widening it.
  const preferredWorkspacePanelWidth = subagentsDetailWideActive
    ? subagentDetailUserWidthActive
      ? subagentDetailDockWidth
      : subagentDetailSplitTarget
    : sideDockWideActive
      ? Math.max(rightDockTreeWidth, sideDockWideTargetWidth)
      : sideDockUserWidthActive
        ? rightDockTreeWidth
        : RIGHT_DOCK_TREE_NARROW_WIDTH;
  // tl1108: 窄态收回到 246（关最后文件复位 246 的落地点）—— min 随态取值，
  // 否则 300 的旧地板会把「回到 246」顶掉。
  const rightDockTreeMinWidth = sideDockWideActive
    ? RIGHT_DOCK_TREE_MIN_WIDTH
    : RIGHT_DOCK_TREE_NARROW_WIDTH;
  const rightDockTreeWidthClamp = clampRightDockTreeWidth;
  // tl1118 回归修复（v1.38.3-20261024-1102）：minRenderWidth 同样要随态取值。
  // tl1108 把窄态 rail 压到 246 却保留了 280 的渲染门槛，导致
  // resolvedWidth(246) < minRenderWidth(280) 恒成立——placement 永远进
  // overlay 分支，layout--workspace-open 永不挂载，右侧 dock（概览/文件/
  // 改动/任务）整体打不开。窄态门槛取 min(280, 246)=246，宽态维持 280。
  // tl1450: the creation-only tighter floors (236/252) went away with the
  // layout — both paths use the classic/workbench floors.
  const rightDockMinRenderWidth = sideDockWideActive
    ? RIGHT_DOCK_MIN_RENDER_WIDTH
    : Math.min(RIGHT_DOCK_MIN_RENDER_WIDTH, RIGHT_DOCK_TREE_NARROW_WIDTH);
  const workspacePanelMinWidth = rightDockTreeMinWidth;
  const chatReservedWidth = CHAT_MIN_WIDTH;
  const workspacePanelAvailableWidth = availableWorkspacePanelWidth({
    viewportWidth,
    sidebarCollapsed,
    sidebarWidth,
    chatMinWidth: chatReservedWidth,
    resizerWidth: WORKSPACE_RESIZER_WIDTH,
  });
  const {
    renderWidth: workspacePanelRenderWidth,
    overlay: workspacePanelOverlay,
    // The automation page fills the main content area; the workbench dock must
    // not overlay it. main-v2 keeps automation as a popup so its placement
    // helper has no view concept — apply the exclusion here on top.
    renderable: workspacePanelRenderable,
    gridOpen: workspacePanelGridOpen,
  } = resolveWorkspacePanelPlacement({
    viewportWidth, sidebarCollapsed, sidebarWidth, chatMinWidth: chatReservedWidth,
    resizerWidth: WORKSPACE_RESIZER_WIDTH, open: workspacePanelOpen,
    maximized: workspacePanelMaximized, preferredWidth: preferredWorkspacePanelWidth,
    minWidth: workspacePanelMinWidth, minRenderWidth: rightDockMinRenderWidth,
    liveWidth: liveWorkspacePanelRenderWidth,
  });
  const resolveLiveWorkspacePanelRenderWidth = useCallback(
    (preferredWidth: number, nextSidebarWidth = sidebarWidth) =>
      resolveLiveWorkspacePanelWidth({
        viewportWidth,
        sidebarCollapsed,
        sidebarWidth: nextSidebarWidth,
        chatMinWidth: chatReservedWidth,
        resizerWidth: WORKSPACE_RESIZER_WIDTH,
        open: workspacePanelOpen,
        maximized: workspacePanelMaximized,
        preferredWidth,
        minWidth: workspacePanelMinWidth,
      }),
    [chatReservedWidth, sidebarCollapsed, sidebarWidth, viewportWidth, workspacePanelMaximized, workspacePanelMinWidth, workspacePanelOpen],
  );
  const activeTab = useMemo(
    () => tabMetas.find((tab) => tab.id === activeTabId) ?? tabMetas.find((tab) => tab.active),
    [activeTabId, tabMetas],
  );
  // tl1441 ①：群聊 tab 注册表镜像（store 是单一真相源，这里只投影消费）。
  // 激活态=显示面开关：Go 侧活动会话 tab 不动（会话机器零扰动，split view
  // 的「多面共存」先例），主区在激活时渲染 ChannelWorkspacePanel。
  const [channelTabEntries, setChannelTabEntries] = useState(loadOpenChannelTabs);
  const [activeChannelTabIdState, setActiveChannelTabIdState] = useState<string | null>(loadActiveChannelTabId);
  useEffect(() => onChannelTabsChange(() => {
    setChannelTabEntries(loadOpenChannelTabs());
    setActiveChannelTabIdState(loadActiveChannelTabId());
  }), []);
  const channelSurfaceActive = activeChannelTabIdState !== null;
  // tl2144 r3：协作中心 overlay 开态订阅（与 CollabHubHost 同一模块 store，
  // getSnapshotSSR 同款回落）——划选菜单 enabled 门按功能拆分时识别
  // 「协作面激活」（信件/聊天两面在 hub overlay 内，划选复制不依赖会话）。
  const collabHubOpen = useSyncExternalStore(
    (cb) => onCollabHubOpenChange(() => cb()),
    isCollabHubOpen,
    () => false,
  );
  const { active: remoteSurfaceActive, session: remoteSession, onSend: remoteComposerSend } = useActiveRemoteSession(activeTab, showToast);

  const automationView = mainView === "automation";
  // tl1441 ①：群聊 tab 激活时右侧工作区面板（会话作用域：context/files/
  // changed/subagents 全是会话数据）随之隐藏——会话专属槽位在群聊态不展示
  // （④口径），复用 automationView 同款门控链。
  const effectiveWorkspacePanelRenderable = automationView || channelSurfaceActive ? false : workspacePanelRenderable;
  const effectiveWorkspacePanelGridOpen = automationView || channelSurfaceActive ? false : workspacePanelGridOpen;
  // Task 259: a persisted "todos" mode while the experiment is off falls back to
  // files, so the dock never shows a selected tab it does not render. With the
  // experiment on the mode passes through unchanged.
  // Task 260: artifacts/references join the same gate (one shared pure helper).
  // tl2053 B1：subagents 模式 gate 随子代理面板撤开关退役——面板恒开，模式
  // 直通（第三参删除）。
  const effectiveRightDockMode: RightDockMode = dockModeWithinSidebarGates(rightDockMode, todoSidebarEnabled);
  // Task 259: tab visibility applies live while the todo sidebar is on; with the
  // switch off the tab row is the original literal list.
  const dockTabVisible = (id: DockTabId) => todoSidebarEnabled && !hiddenDockTabs.includes(id);
  // tl2053 B1：子代理标签显隐只剩侧栏显隐墙一道闸（面板开关已退役）。
  const subagentsTabVisible = !hiddenDockTabs.includes("subagents");

  // Remote tab became ready: refresh the tab list so the spectator banner
  // (takenOver) renders. The agent:ready event only fires for local tabs;
  // remote tabs publish readiness via remote-tab:<id>:state, which
  const visibleRuntimeState = remoteSurfaceActive ? remoteSession.transcript : state;
  // tl1928 r5: 跨 tab 子代理 live store 的 React 视图。父 tab 不活跃时其文本
  // delta 走 stream_delta 抑制路径不 bump 主树——store 订阅是三面（工具卡 /
  // 任务面板 / 主区 replay）跨 tab 流式的唯一渲染刺激源；快照引用稳定。
  const subagentLiveStore = useSyncExternalStore(subscribeSubagentLiveStore, subagentLiveStoreSnapshot, subagentLiveStoreSnapshot);
  const mergedSubagentLiveProgress = useMemo(
    () => mergeSubagentLiveProgressMaps(visibleRuntimeState.subagentLiveProgress, subagentLiveStore),
    [visibleRuntimeState.subagentLiveProgress, subagentLiveStore],
  );
  const exportItems = visibleRuntimeState.items;
  // Task 495: the session's subagent directory (running/ended projections of
  // the transcript's subagent cards) for the right-dock tab.
  const subagentDirectory = useMemo(
    () => buildSubagentDirectory(visibleRuntimeState.items),
    [visibleRuntimeState.items],
  );
  // tl1928 live4: merge the active tab's 1s-polled BackgroundRuntimes jobs with
  // event-driven state.jobs so ToolCard/ProcessFoldHeader, SubagentsDockPanel,
  // and Composer CapsuleIndicator all consume the same fresh live JobView.tps.
  const activeTabJobs = useMemo(
    () => mergeActiveTabJobs(state.jobs, backgroundRuntimes, activeTabId),
    [state.jobs, backgroundRuntimes, activeTabId],
  );
  // tl1387: the dock panel's second running source — the same backend
  // registries the capsule merges (mergeCapsuleWork contract): the active
  // controller's background sub-agent jobs plus the process-local foreground
  // registry rows bound to this tab. Projected per render; the panel merges
  // them under the transcript projection (transcript entries win).
  const registryRunning = useMemo(
    () => registryRunningEntries({ jobs: activeTabJobs, foreground: foregroundSubagents }, activeTabId ?? ""),
    [activeTabJobs, foregroundSubagents, activeTabId],
  );
  // tl1548: 右栏后台命令区数据源——同一 jobs 快照按 kind==="bash" 过滤。
  // bash 不进上面的 registryRunning 子代理投影（subagentDirectory
  // .registryRunningEntries 显式排除），两通道分界：子代理行走转录/liveTools，
  // bash 行走输出快照读。输出桥复用 tl1479 的 capsuleJobOutput。
  const dockBashJobs = useMemo(
    () => activeTabJobs.filter((job) => job && job.kind === "bash"),
    [activeTabJobs],
  );
  // tl1932: 主对话工具执行态——与 Composer 的 currentToolLabel 同一投影函数
  // （lib/mainTurnTool.mainTurnToolExecOf），items 取面板同源的
  // visibleRuntimeState（本地 tab 即 state.items，远程 surface 面板自洽）。
  // 下发给「任务与子代理」面板；undefined（空闲/无运行工具卡）= 行不渲染。
  const mainTurnToolExec = useMemo(
    () => mainTurnToolExecOf(visibleRuntimeState.items),
    [visibleRuntimeState.items],
  );
  const exportLive = liveStore.getSnapshot(activeTabId) ?? state.live;
  // Task 447 capsule: stable wrappers so the panel's reload effects key on
  // open/running state instead of a fresh proxy method identity per render.
  const capsuleListSubagents = useCallback((sessionPath: string) => app.ListSubagentsByParent(sessionPath), []);
  const capsuleReadSubagent = useCallback((sessionPath: string, ref: string) => app.ReadSubagentSession(sessionPath, ref), []);
  // Task 558 capsule: delete surface for the ended sub-agents directory.
  const capsuleDeleteSubagent = useCallback((sessionPath: string, ref: string) => app.DeleteSubagentRecord(sessionPath, ref), []);
  const capsuleClearEndedSubagents = useCallback((sessionPath: string) => app.ClearEndedSubagents(sessionPath), []);
  // 任务616 capsule: persist-first message send into a sub-agent's mailbox.
  const capsuleSendSubagentMessage = useCallback(
    (sessionPath: string, ref: string, summary: string, text: string) => app.SendSubagentMessage(sessionPath, ref, summary, text),
    [],
  );
  // tl1479 capsule: the bash output detail's data exit — App.JobOutputForTab,
  // the non-consuming snapshot read (bash_output's cursor stays untouched).
  const capsuleJobOutput = useCallback((tabId: string, jobID: string) => app.JobOutputForTab(tabId, jobID), []);
  // tl1447 缺陷②: 「继续」续轮桥（App ContinueSubagentForSession）——静默
  // 子代理的活性处置入口，固定载荷 persist-first；不挂消息开关。
  const continueSubagentForSession = useCallback(
    (sessionPath: string, ref: string) => app.ContinueSubagentForSession(sessionPath, ref),
    [],
  );
  const composerSessionKey = useMemo(() => {
    return composerDraftKeyForTab(activeTab, activeTabId);
  }, [activeTab, activeTabId]);
  const transcriptGeometrySessionKey = useMemo(() => {
    const sessionPath = (activeTab?.sessionPath ?? state.meta?.sessionPath ?? "").trim();
    const sessionGeneration = activeTab?.sessionGeneration ?? state.meta?.sessionGeneration ?? state.sessionGen;
    if (sessionPath) return ["session", sessionPath, String(sessionGeneration ?? 0)].join("\u0000");
    return [
      "topic",
      activeTab?.scope ?? "",
      activeTab?.workspaceRoot ?? state.meta?.cwd ?? "",
      activeTab?.topicId ?? "",
      activeTabId ?? "",
    ].join("\u0000");
  }, [activeTab, activeTabId, state.meta?.cwd, state.meta?.sessionGeneration, state.meta?.sessionPath, state.sessionGen]);
  const workspaceScopeKey = [
    activeTabId ?? "",
    activeTab?.sessionPath ?? "",
    state.meta?.sessionPath ?? "",
    state.meta?.cwd ?? "",
    state.sessionGen,
    workspaceControllerEpoch,
  ].join("\u0000");
  // Workspace navigation belongs to the project, not to a single conversation.
  // A session switch inside the same project must therefore retain the dock,
  // tree and selection state.
  const workspaceTreeMemoryKey = [
    activeTab?.scope ?? "",
    activeTab?.workspaceRoot ?? state.meta?.cwd ?? "",
  ].join("\u0000");
  const restoreWorkspaceDockWidths = useCallback((treeWidth: number, _previewWidth: number) => {
    // Single-width dock: only the tree width is meaningful; clamp it to the
    // dynamic available width (chat keeps its 400px floor), never a fixed
    // 560 ceiling, so the user's remembered width is preserved when reopened.
    setRightDockTreeWidth(rightDockTreeWidthClamp(treeWidth, workspacePanelAvailableWidth));
  }, [rightDockTreeWidthClamp, workspacePanelAvailableWidth]);
  const sidebarImDetailConnection = useMemo(
    () => sidebarImConnections.find((connection) => connection.id === sidebarImDetailConnectionId) ?? null,
    [sidebarImConnections, sidebarImDetailConnectionId],
  );
  useEffect(() => {
    let cancelled = false;
    if (!activeTab?.topicId) {
      setActiveTopicTurns(undefined);
      return () => {
        cancelled = true;
      };
    }
    void app.GetTopicSummary({
      scope: activeTab.scope === "global" ? "global" : "project",
      workspaceRoot: activeTab.scope === "global" ? "" : activeTab.workspaceRoot,
      topicId: activeTab.topicId,
    })
      .then((topic) => {
        if (!cancelled) setActiveTopicTurns(topic.turns);
      })
      .catch(() => {
        if (!cancelled) setActiveTopicTurns(undefined);
      });
    return () => {
      cancelled = true;
    };
  }, [activeTab?.scope, activeTab?.topicId, activeTab?.workspaceRoot, projectRevision]);
  const sessionTurns = useMemo(() => {
    const visibleUserTurns = state.items.reduce((count, item) => (item.kind === "user" ? count + 1 : count), 0);
    const currentTabTurns = Math.max(state.checkpoints.length, visibleUserTurns);
    return currentTabTurns > 0 ? currentTabTurns : activeTopicTurns ?? 0;
  }, [activeTopicTurns, state.checkpoints.length, state.items]);
  const startupSplashHold = (!activeTabId && state.meta?.ready !== true && !state.meta?.startupErr) || !appearanceReady;
  const activeComposerProfile = activeTabId ? composerProfilesByTab[activeTabId] : undefined;
  const backendActiveComposerProfile = useMemo(() => {
    if (state.meta) {
      return composerProfileFromMeta(
        state.meta,
        activeTab ? composerProfileMode(composerProfileFromTab(activeTab, activeComposerProfile?.toolApprovalMode)) : undefined,
        activeComposerProfile?.toolApprovalMode,
      );
    }
    return composerProfileFromTab(activeTab, activeComposerProfile?.toolApprovalMode);
  }, [activeComposerProfile?.toolApprovalMode, activeTab, state.meta]);
  const composerProfile = activeTabId
    ? activeComposerProfile ?? backendActiveComposerProfile
    : defaultComposerProfile;
  const goal = composerProfile.goal;
  const collaborationMode = displayedComposerProfileCollaborationMode(composerProfile);
  const toolApprovalMode = composerProfile.toolApprovalMode;

  // 任务849: the ask panel's auto-decide window, mirrored from the backend's
  // autopilotAskWaitFor() (internal/control/controller.go): the task-477
  // sub-option's configured seconds (default 15) while it is on, else the
  // task-109 B4 built-in 10-minute wait (DefaultAutopilotAskWait,
  // internal/control/ask_risk.go). Snapshot once at mount, deliberately not
  // re-synced on settings changes: a tab's backend arms its controller from
  // the config at tab creation and keeps that value for the tab's life, so a
  // live panel must show the same vintage rather than chase newer dials. The
  // display is advisory either way — the backend clock is the one that fires.
  const [askWaitSnapshot, setAskWaitSnapshot] = useState<{ timeoutEnabled: boolean; waitSeconds: number } | null>(null);
  useEffect(() => {
    let cancelled = false;
    try {
      void app
        .Settings()
        .then((view) => {
          if (cancelled) return;
          setAskWaitSnapshot({
            timeoutEnabled: Boolean(view.experimentalAutopilotAskTimeout),
            waitSeconds: Number(view.autopilotAskWaitSeconds ?? 0),
          });
        })
        .catch(() => {
          // No settings view (dev shell without a backend): the countdown
          // simply stays hidden — safer than guessing a window length.
        });
    } catch {
      // same posture
    }
    return () => {
      cancelled = true;
    };
  }, []);
  const askAutoDecideCountdownMs = useMemo(() => {
    if (collaborationMode !== "autopilot" || !askWaitSnapshot) return 0;
    if (askWaitSnapshot.timeoutEnabled) {
      const seconds = askWaitSnapshot.waitSeconds > 0 ? askWaitSnapshot.waitSeconds : 15;
      return seconds * 1000;
    }
    return 10 * 60 * 1000;
  }, [collaborationMode, askWaitSnapshot]);
  const runtimeTransitioning = navigationSurfaceIntent !== null;
  const controllerReady =
    state.meta?.ready === true &&
    (!state.meta.runtime || state.meta.runtime.phase === "ready") &&
    !state.meta.startupErr &&
    !state.backendActivationPending &&
    !runtimeTransitioning;

  useEffect(() => {
    recordFrontendDiagnostic("app", "app.runtime-state", {
      ready: controllerReady,
      running: state.running,
      hydrating: state.hydrating,
      runtimeTransitioning,
      contentRevision: state.historyLayoutRevision,
    });
  }, [controllerReady, runtimeTransitioning, state.hydrating, state.historyLayoutRevision, state.running]);
  // Single footer decision surface. Composer stays mounted underneath and is
  // only visually/a11y-hidden so per-session draft caches survive.
  const decisionSurface = useMemo((): AppDecisionSurfaceKind | null => {
    if (state.approval) {
      return state.approval.tool === "exit_plan_mode" ? "plan_approval" : "tool_approval";
    }
    if (state.ask) return "ask";
    if (state.mcpInteraction) return "mcp_interaction";
    if (state.extensionForm) return "extension_form";
    if (workspaceConflict) return "workspace_conflict";
    if (pendingClose) return "close_active";
    if (clearContextPending) return "clear_context";
    return null;
  }, [clearContextPending, pendingClose, state.approval, state.ask, state.extensionForm, state.mcpInteraction, workspaceConflict]);
  const visibleDecisionSurface = runtimeTransitioning ? null : decisionSurface;
  const composerSurfaceHidden = runtimeTransitioning || Boolean(decisionSurface);
  decisionSurfaceRef.current = decisionSurface;
  // tl1541「已确认 / 知道了」：prompt 族决策卡（审批/计划/提问/mcp）旁的显式
  // 确认入口。语义=用户已查看并放弃本次等待：后端清全部 pending prompt
  // （侧栏 pill + tab 条琥珀同源消除），活回合由后端配对取消解除等待。失败
  // toast 走 formatActionError 双轨（人话前缀 + 原始错误全文）。
  const acknowledgeActivePrompts = useCallback(() => {
    const tabId = activeTabId;
    if (!tabId) return;
    acknowledgePendingPrompts().catch((error) => {
      showToast(formatActionError("action.acknowledgePendingPrompts", error), "error");
    });
  }, [acknowledgePendingPrompts, activeTabId, showToast]);
  useEffect(() => {
    // Close composer menus/popovers when a decision takes over the footer.
    if (decisionSurface) {
      closeTransientOverlays("decision surface took over");
      prevDecisionSurfaceRef.current = decisionSurface;
      return;
    }
    // Restore composer focus on the next frame only if the tab did not switch
    // and no new decision arrived (remote resolution / rapid consecutive prompts).
    const hadDecision = prevDecisionSurfaceRef.current != null;
    prevDecisionSurfaceRef.current = null;
    if (!hadDecision) return;
    const tabAtRelease = activeTabId;
    // 任务 913根因面之三：单发 focus() 在目标该帧仍 hidden/inert/disabled 时
    // 静默失败且零痕迹；共享器补落位校验+有界重试+耗尽留痕（composer-focus）。
    const frame = requestAnimationFrame(() => {
      if (decisionSurfaceRef.current != null) return;
      if (activeTabIdRef.current !== tabAtRelease) return;
      restoreComposerFocus({
        site: "decision-release",
        abort: () => decisionSurfaceRef.current != null || activeTabIdRef.current !== tabAtRelease,
      });
    });
    return () => cancelAnimationFrame(frame);
  }, [activeTabId, closeTransientOverlays, decisionSurface]);
  // 任务 913根因面之一：导航遮罩（runtimeTransitioning）静默收走 composer
  // 焦点且 settle 后无人归还——打字中断、必须手点。遮罩落下时焦点确在
  // composer、settle 时焦点空闲才归还；用户已点走绝不抢。
  useRuntimeTransitionFocusRestore({ runtimeTransitioning, decisionSurfaceActive: Boolean(decisionSurface) });

  // Extension form surface (stage 8b2): submit delivers the structured values
  // to the owning sidecar; cancel reports values{"cancelled": true} over the
  // same channel. A failed cancel still dismisses — the sidecar that could not
  // be reached is gone either way.
  const [extensionFormBusy, setExtensionFormBusy] = useState(false);
  const submitExtensionForm = useCallback(async (values: Record<string, unknown>) => {
    const pending = state.extensionForm;
    if (!pending || !activeTabId || extensionFormBusy) return;
    setExtensionFormBusy(true);
    try {
      await app.SubmitExtensionForm(activeTabId, pending.pluginId, pending.surfaceId, values);
      dismissExtensionForm();
    } catch (err) {
      showToast(formatActionError("action.extensionSubmit", err), "error");
    } finally {
      setExtensionFormBusy(false);
    }
  }, [activeTabId, dismissExtensionForm, extensionFormBusy, showToast, state.extensionForm]);
  const cancelExtensionForm = useCallback(async () => {
    const pending = state.extensionForm;
    if (!pending || extensionFormBusy) return;
    setExtensionFormBusy(true);
    try {
      if (activeTabId) {
        await app.SubmitExtensionForm(activeTabId, pending.pluginId, pending.surfaceId, { cancelled: true }).catch(() => {});
      }
      dismissExtensionForm();
    } finally {
      setExtensionFormBusy(false);
    }
  }, [activeTabId, dismissExtensionForm, extensionFormBusy, state.extensionForm]);

  // Extension notifications queue in per-tab state (the reducer cannot reach
  // the toast context); drain the active tab's queue into toasts here.
  useEffect(() => {
    const pending = state.extensionNotifications;
    if (!pending || pending.length === 0) return;
    for (const notification of pending) {
      const level = notification.severity === "error" ? "error" : notification.severity === "warn" ? "warn" : "info";
      showToast(notification.body ? `${notification.title} — ${notification.body}` : notification.title, level);
    }
    drainExtensionNotifications();
  }, [state.extensionNotifications, showToast, drainExtensionNotifications]);
  const extensionStatusList = useMemo(() => Object.values(state.extensionStatuses ?? {}), [state.extensionStatuses]);
  const patchActiveComposerProfile = useCallback(
    (patch: Partial<Omit<ComposerProfile, "pending">>, pendingFields: ComposerProfileField[]) => {
      if (!activeTabId) return;
      setComposerProfilesByTab((current) => patchComposerProfile(current, activeTabId, composerProfile, patch, pendingFields));
    },
    [activeTabId, composerProfile],
  );
  const patchComposerProfileForTab = useCallback(
    (tabId: string, patch: Partial<Omit<ComposerProfile, "pending">>, pendingFields: ComposerProfileField[]) => {
      if (!tabId) return;
      setComposerProfilesByTab((current) => {
        const base = current[tabId] ?? composerProfileFromTab(tabMetas.find((tab) => tab.id === tabId));
        return patchComposerProfile(current, tabId, base, patch, pendingFields);
      });
    },
    [tabMetas],
  );
  const topicbarEditing = Boolean(activeTab?.topicId && activeTab.topicId === renamingTopicId);
  const visibleTabId = activeTabId;
  const visibleTabs = useVisibleTabs({
    tabMetas,
    tabOrderIds,
    composerProfilesByTab,
    running: state.running,
    pendingPrompt: state.pendingPrompt,
    visibleTabId,
  });
  // tl1441 ①：标签栏/概览面板消费的合并投影 = 会话 tab ∪ 群聊伪实体
  // （追加在尾部，不参与会话排序）；激活 id 同步让位给群聊 tab。
  const tabsWithChannels = useMemo(
    () => mergeChannelTabMetas(visibleTabs, channelTabEntries, activeChannelTabIdState),
    [visibleTabs, channelTabEntries, activeChannelTabIdState],
  );
  // tl1953 r2：子代理回放伪实体追加在群聊之后（同一「不参与会话排序」口径；
  // 三类激活态互斥：激活回放/群聊即互让位，点会话 tab 双双回落）。
  const tabsWithReplay = useMemo(
    () => mergeSubagentReplayTabMetas(tabsWithChannels, subagentReplayTabEntries, activeSubagentReplayTabIdState),
    [tabsWithChannels, subagentReplayTabEntries, activeSubagentReplayTabIdState],
  );
  const chromeActiveTabId = activeSubagentReplayTabIdState ?? activeChannelTabIdState ?? visibleTabId;

  useTabOrderSync(tabMetas, setTabOrderIds);

  useEffect(() => {
    const ids = new Set(tabMetas.map((tab) => tab.id));
    for (const id of Object.keys(yoloRestoreToolApprovalModesRef.current)) {
      if (!ids.has(id)) delete yoloRestoreToolApprovalModesRef.current[id];
    }
    userPlanModeByTabRef.current = pruneUserPlanModeIntents(userPlanModeByTabRef.current, ids);
    setComposerProfilesByTab((current) => hydrateComposerProfilesFromTabs(current, tabMetas));
  }, [tabMetas]);

  useEffect(() => {
    if (!renamingTopicId || activeTab?.topicId === renamingTopicId) return;
    topicRenameSkipCommitRef.current = false;
    topicRenameCommitHandledRef.current = false;
    setRenamingTopicId(null);
    setTopicTitleDraft("");
  }, [activeTab?.topicId, renamingTopicId]);

  useEffect(() => {
    if (!activeTabId || !state.meta) return;
    setComposerProfilesByTab((current) => hydrateComposerProfileFromMeta(current, activeTabId, state.meta!));
  }, [activeTabId, state.meta]);

  const syncModeToController = useCallback((m: Mode) => setControllerMode(m), [setControllerMode]);

  useEffect(() => {
    void app.SetTrayLocale(locale).catch(() => {});
  }, [locale]);

  // applyMode is the single source of truth for the input mode: it updates the
  // local pill and pushes the matching gate state to the controller (plan = read
  // only; yolo = auto-approve approval-gated tools while user decisions still wait).
  // normal clears both.
  const applyMode = useCallback(
    (m: Mode) => {
      userPlanModeByTabRef.current = updateUserPlanModeIntent(userPlanModeByTabRef.current, activeTabId, modeHasPlan(m));
      patchActiveComposerProfile(composerProfileWithMode(m), ["collaborationMode", "toolApprovalMode", "goal"]);
      void syncModeToController(m);
    },
    [activeTabId, patchActiveComposerProfile, syncModeToController],
  );
  const applyCollaborationMode = useCallback(
    async (m: CollaborationMode): Promise<void> => {
      if (m === "goal") {
        userPlanModeByTabRef.current = updateUserPlanModeIntent(userPlanModeByTabRef.current, activeTabId, false);
        patchActiveComposerProfile({ collaborationMode: "normal", goalDraftMode: true, goal: "" }, ["collaborationMode", "goal"]);
        return setControllerCollaborationMode("normal");
      }
      if (m === "autopilot") {
        // 任务 465 两维矩阵：autopilot 在第一维（审批姿态），隐含 yolo——
        // 后端 SetCollaborationModeForTab 自动满足 yolo 前置并留痕
        // （desktop.log assumed_yolo + notice），第二维（计划/目标）保持不动：
        // goal × autopilot 合法同开，不再走旧的清 goal 互斥路径。
        const nextLabel: CollaborationMode = collaborationMode === "plan" ? "plan" : goal.trim() ? "goal" : "autopilot";
        await setControllerCollaborationMode("autopilot");
        patchActiveComposerProfile({
          collaborationMode: nextLabel,
          toolApprovalMode: "yolo",
          autopilot: true,
          goalDraftMode: false,
        }, ["collaborationMode", "toolApprovalMode", "autopilot"]);
        return;
      }
      if (goal.trim()) await clearControllerGoal();
      await setControllerCollaborationMode(m);
      userPlanModeByTabRef.current = updateUserPlanModeIntent(userPlanModeByTabRef.current, activeTabId, m === "plan");
      patchActiveComposerProfile({ collaborationMode: m, goalDraftMode: false, goal: "" }, ["collaborationMode", "goal"]);
    },
    [activeTabId, clearControllerGoal, collaborationMode, goal, patchActiveComposerProfile, setControllerCollaborationMode],
  );
  const applyToolApprovalMode = useCallback(
    async (m: ToolApprovalMode) => {
      if (!activeTabId) return;
      if (m === "yolo") {
        if (toolApprovalMode !== "yolo") {
          yoloRestoreToolApprovalModesRef.current[activeTabId] = restorableToolApprovalMode(toolApprovalMode);
        }
      } else {
        yoloRestoreToolApprovalModesRef.current[activeTabId] = restorableToolApprovalMode(m);
      }
      // 任务 465：审批离开 yolo 而 autopilot 在开 → 325 反向联动后端会自动关
      // autopilot；乐观 profile 同步落旗，模式条立即掉档。
      // 任务 595 四档单选：autopilot 持有时点任意档（含 yolo——模式条上 yolo
      // 档是普通 yolo，不是 autopilot 的别名）= 一次调用内原子离开 autopilot
      // 落到该档，走 SetApprovalTierForTab；「autopilot 切不到 yolo」即此修。
      // tl1232：合成标签 collaborationMode 必须随旗一起离档（标 "autopilot"
      // 时归位 "normal"——标签优先级 goal>plan>autopilot>normal，goal/plan
      // 标签不因 autopilot 产生故不动也不标 pending，免增无谓粘性）。标签卡
      // 在 "autopilot" 时 Composer.chooseTaskMode 的
      // `nextMode !== collaborationMode` 守卫会把后续每次第四档点击整段吞掉
      //（引擎侧其实已接受/已离开），而纠标签的 wire meta 是 fire-and-forget
      // + seq 竞态 + 仅活跃 tab 水合，一旦丢失且档位切换不推 tab 事件，标签
      // 永久卡死 = 「autopilot 再也选不上」（desktop.log 2026-10-29
      // 05:34:49 后零后端调用实证）。pending 标记让陈旧 tab-strip 列表在
      // 真值到达前盖不回来。
      const autopilotDrops = composerProfile.autopilot;
      const dropsLabelStuck = autopilotDrops && composerProfile.collaborationMode === "autopilot";
      // tl1795: capture the pre-switch posture for the failure rollback below
      // — the optimistic patch must not survive a backend that never landed.
      const prevApproval = composerProfile.toolApprovalMode;
      const prevLabel = composerProfile.collaborationMode;
      patchActiveComposerProfile(
        autopilotDrops
          ? {
              toolApprovalMode: m,
              autopilot: false,
              ...(dropsLabelStuck ? { collaborationMode: "normal" as const } : {}),
            }
          : { toolApprovalMode: m },
        dropsLabelStuck
          ? ["toolApprovalMode", "autopilot", "collaborationMode"]
          : autopilotDrops
            ? ["toolApprovalMode", "autopilot"]
            : ["toolApprovalMode"],
      );
      if (autopilotDrops) {
        try {
          await setControllerApprovalTier(m);
        } catch (error) {
          // tl1795 fail-fast: the tier switch did not land backend-side
          // (tab gone/replaced). Roll the optimistic bare-flag drop back so
          // the bar cannot lie "attended" while the backend stays autopilot,
          // then surface the error — a silent failure here used to pin the
          // stale profile against the persisted tab state across restarts
          // (UI 读 yolo、后端读 autopilot，ask 仍按 15s 自决).
          patchActiveComposerProfile(
            {
              toolApprovalMode: prevApproval,
              autopilot: true,
              ...(dropsLabelStuck ? { collaborationMode: prevLabel } : {}),
            },
            dropsLabelStuck
              ? ["toolApprovalMode", "autopilot", "collaborationMode"]
              : ["toolApprovalMode", "autopilot"],
          );
          showToast(formatActionError("action.approvalTierSet", error), "error");
        }
        return;
      }
      void setControllerToolApprovalMode(m);
    },
    [activeTabId, composerProfile.autopilot, composerProfile.collaborationMode, composerProfile.toolApprovalMode, patchActiveComposerProfile, setControllerApprovalTier, setControllerToolApprovalMode, showToast, toolApprovalMode],
  );

  const applyQualityFloor = useCallback(
    (floor: QualityFloor) => {
      if (!activeTabId) return;
      patchActiveComposerProfile({ qualityFloor: floor }, ["qualityFloor"]);
      void setControllerQualityFloor(floor);
    },
    [activeTabId, patchActiveComposerProfile, setControllerQualityFloor],
  );
  const toggleYoloApprovalMode = useCallback(() => {
    if (!activeTabId) return;
    const next = toggleYoloToolApprovalMode(
      toolApprovalMode,
      yoloRestoreToolApprovalModesRef.current[activeTabId],
    );
    if (next.restore) {
      yoloRestoreToolApprovalModesRef.current[activeTabId] = next.restore;
    }
    applyToolApprovalMode(next.mode);
  }, [activeTabId, applyToolApprovalMode, toolApprovalMode]);
  const patchActivatedGoalForTab = useCallback(
    (tabId: string, nextGoal: string): void => {
      const trimmed = nextGoal.trim();
      patchComposerProfileForTab(tabId, {
        collaborationMode: trimmed ? "goal" : "normal",
        goalDraftMode: false,
        goal: trimmed,
      }, ["collaborationMode", "goal"]);
      userPlanModeByTabRef.current = updateUserPlanModeIntent(userPlanModeByTabRef.current, tabId, false);
    },
    [patchComposerProfileForTab],
  );
  const applyGoalForTab = useCallback(
    async (tabId: string, nextGoal: string): Promise<void> => {
      if (!tabId) return;
      const trimmed = nextGoal.trim();
      // Activate the backend Goal first. Only then patch the local profile so a
      // failed SetGoalForTab cannot leave the Composer thinking a Goal is active.
      await (trimmed ? setControllerGoalForTab(tabId, trimmed) : clearControllerGoalForTab(tabId));
      patchActivatedGoalForTab(tabId, trimmed);
    },
    [clearControllerGoalForTab, patchActivatedGoalForTab, setControllerGoalForTab],
  );
  const applyGoal = useCallback(
    async (nextGoal: string): Promise<void> => {
      if (!activeTabId) return;
      await applyGoalForTab(activeTabId, nextGoal);
    },
    [activeTabId, applyGoalForTab],
  );
  const cancelRuntimeJob = useCallback(async (tabId: string, jobId: string): Promise<boolean> => {
    try {
      const cancelled = await app.CancelJobForTab(tabId, jobId);
      await refreshBackgroundRuntimes();
      return cancelled;
    } catch (err) {
      showToast(formatActionError("action.jobCancel", err), "error");
      return false;
    }
  }, [refreshBackgroundRuntimes, showToast]);
  // tl1209: terminate ONE foreground (synchronous) sub-agent by ref — the
  // per-child bridge next to the per-job ones. The child ends with a
  // cancelled outcome; the turn keeps running, so only the running-work
  // snapshot needs a refresh.
  const cancelSubagent = useCallback(async (tabId: string, ref: string): Promise<boolean> => {
    try {
      const cancelled = await app.CancelSubagentForTab(tabId, ref);
      await refreshBackgroundRuntimes();
      return cancelled;
    } catch (err) {
      showToast(formatActionError("action.subagentCancel", err), "error");
      return false;
    }
  }, [refreshBackgroundRuntimes, showToast]);
  // Shift+Tab toggles only the collaboration axis; Ctrl/Cmd+Y toggles YOLO on the
  // tool-permission axis while preserving the Ask/Auto base mode.
  const cycleMode = useCallback(() => {
    runGoalAction(() => applyCollaborationMode(collaborationMode === "plan" ? "normal" : "plan"));
  }, [applyCollaborationMode, collaborationMode, runGoalAction]);

  // Switching models rebuilds the controller, which starts in normal mode — so
  // re-apply the current mode, or the pill would say plan/YOLO while the fresh
  // controller silently uses normal gating.
  const switchModel = useCallback(
    async (name: string) => {
      const switched = await setModel(name);
      if (!switched) return false;
      if (!activeTabId) return false;
      const profileApplied = await setControllerComposerProfileForTab(
        activeTabId,
        controllerComposerProfileCollaborationMode(composerProfile),
        toolApprovalMode,
        goal,
        { propagateError: true },
      );
      return profileApplied;
    },
    [activeTabId, composerProfile, goal, setControllerComposerProfileForTab, setModel, toolApprovalMode],
  );

  // Startup and workspace/model rebuilds create a fresh controller in normal
  // mode. Re-apply the UI mode once the controller is ready, including the case
  // where the user picked YOLO while boot was still loading and the legacy
  // SetBypass binding was a harmless no-op.
  useEffect(() => {
    if (!controllerReady || !activeTabId) return;
    runGoalAction(async () => {
      await setControllerComposerProfileForTab(
        activeTabId,
        controllerComposerProfileCollaborationMode(composerProfile),
        toolApprovalMode,
        goal,
        { propagateError: true },
      );
    });
  }, [activeTabId, composerProfile, controllerReady, goal, runGoalAction, setControllerComposerProfileForTab, toolApprovalMode]);

  // The live task list pinned above the composer comes from the most recent
  // successful top-level todo_write result; failed or still-running attempts do
  // not advance the canonical panel state. Incomplete lists are always shown so
  // a stale local dismissal cannot hide work that still blocks final readiness;
  // every new list starts collapsed while its header keeps showing live progress
  // and the current task. Live completion briefly shows 3/3 before retirement;
  // restored completed lists stay in transcript only. The dismissal key is
  // still based on stable todo content/state so history reloads do not
  // resurrect the same finished list. The status-agnostic batch key prevents
  // false new batches; dismissal remains session-scoped and sidecar-persisted.
  const todoEntry = useMemo(() => {
    for (let i = state.items.length - 1; i >= 0; i--) {
      const it = state.items[i];
      if (it.kind === "tool" && it.name === "todo_write" && !it.parentId && it.status === "done" && !it.error) {
        return { item: it, index: i };
      }
    }
    return null;
  }, [state.items]);
  const todoItem = todoEntry?.item ?? null;
  const metaTodos = state.meta?.canonicalTodos;
  const todos = useMemo(
    () => resolveTodoPanelTodos(metaTodos, todoItem ? todoLiveParse(todoItem.args) : undefined),
    [metaTodos, todoItem],
  );
  // Task 152: every earlier successful top-level todo_write whose items all
  // reached a terminal status becomes the panel's collapsed archive — history
  // stays reachable instead of living only in the transcript. Batches the user
  // dismissed (sidecar) stay retired.
  const todoArchive = useMemo(() => {
    const batches: TodoBatch[] = [];
    for (let i = state.items.length - 1; i >= 0; i--) {
      const it = state.items[i];
      if (it.kind !== "tool" || it.name !== "todo_write" || it.parentId || it.status !== "done" || it.error) continue;
      const parsed = parseTodos(it.args);
      if (parsed.length > 0) batches.push({ key: todoBatchKey(parsed), todos: parsed satisfies Todo[] });
    }
    return partitionTodoBatches(batches, {
      includeTerminal: true,
      dismissedBatches: state.meta?.sessionPath === activeTab?.sessionPath ? state.meta?.dismissedTodoBatches : undefined,
    }).archive;
  }, [state.items, activeTab?.sessionPath, state.meta?.sessionPath, state.meta?.dismissedTodoBatches]);
  const [dismissedTodoKeys, setDismissedTodoKeys] = useState<Set<string>>(loadDismissedTodoKeys);
  const todoKey = useMemo(() => todoDismissalKey(todos), [todos]);
  const todoBatch = useMemo(() => todoBatchKey(todos), [todos]);
  const todoScope = useMemo(
    () => todoPanelScope({ activeTab, activeTabId, eventChannel: state.meta?.eventChannel }),
    [activeTab, activeTabId, state.meta?.eventChannel],
  );
  const dismissedTodo = useMemo(
    () => dismissedTodoKeyForScope(todoScope, dismissedTodoKeys, todoKey),
    [dismissedTodoKeys, todoKey, todoScope],
  );
  const scopedTodoKey = useMemo(() => scopedTodoDismissalKey(todoScope, todoKey), [todoKey, todoScope]);
  const scopedTodoBatch = useMemo(() => scopedTodoBatchKey(todoScope, todoBatch), [todoBatch, todoScope]);
  const showTodos = shouldShowTodoPanel(todoKey, dismissedTodo, todos, { batchKey: todoBatch, batches: state.meta?.sessionPath === activeTab?.sessionPath ? state.meta?.dismissedTodoBatches : undefined });
  const dismissTodos = useCallback(() => {
    if (!scopedTodoKey) return;
    setDismissedTodoKeys((current) => {
      if (current.has(scopedTodoKey)) return current;
      const next = new Set(current);
      next.add(scopedTodoKey);
      saveDismissedTodoKeys(next);
      return next;
    });
    if (activeTabId && todoBatch) void app.DismissTodoBatchForTab(activeTabId, todoBatch).catch(() => undefined);
  }, [activeTabId, scopedTodoKey, todoBatch]);

  const sessionTitle = topicTitle(activeTab);
  const sessionHasContent = state.items.length > 0 || Boolean(state.live?.text || state.live?.reasoning);

  // Theme pack scene: home when the session is empty, task once content exists.
  useEffect(() => {
    applyThemeScene(sessionHasContent ? "task" : "home");
  }, [sessionHasContent]);
  const getSessionMarkdown = useCallback(
    async () => (await import("./lib/sessionExportData")).sessionItemsToMarkdown(sessionTitle, exportItems, exportLive),
    [exportItems, exportLive, sessionTitle],
  );
  const getSessionJson = useCallback(
    async () => (await import("./lib/sessionExportData")).sessionItemsToJson(sessionTitle, exportItems, exportLive),
    [exportItems, exportLive, sessionTitle],
  );

  useEffect(() => {
    if (!topicExportOpen) return;
    const onDown = (event: MouseEvent) => {
      const target = event.target as Element | null;
      if (!target?.closest(".topicbar__export")) setTopicExportOpen(false);
    };
    document.addEventListener("mousedown", onDown);
    return () => document.removeEventListener("mousedown", onDown);
  }, [topicExportOpen]);

  const exportSession = useCallback(
    async (format: "markdown" | "json" | "pdf" | "image") => {
      const base = safeFilename(sessionTitle);
      setTopicExportOpen(false);
      try {
        if (format === "json") {
          const path = await app.PickExportFile(`${base}.json`, "application/json");
          if (path) {
            await app.SaveExportFile(path, await getSessionJson(), false);
            showToast(t("topicBar.exportSuccess", { count: 1 }), "info");
          }
        } else if (format === "pdf") {
          const path = await app.PickExportFile(`${base}.pdf`, "application/pdf");
          if (!path) return;
          const { blobToBase64, renderSessionPdfBlob } = await import("./lib/sessionExport");
          const blob = await renderSessionPdfBlob(await getSessionMarkdown(), sessionTitle);
          await app.SaveExportFile(path, await blobToBase64(blob), true);
          showToast(t("topicBar.exportSuccess", { count: 1 }), "info");
        } else if (format === "image") {
          const path = await app.PickExportFile(`${base}.png`, "image/png");
          if (!path) return;
          const { renderSessionImageBase64Payloads } = await import("./lib/sessionExport");
          const payloads = await renderSessionImageBase64Payloads(await getSessionMarkdown());
          await app.SaveExportImageFiles(path, payloads);
          showToast(
            payloads.length > 1
              ? t("topicBar.exportImageParts", { count: payloads.length })
              : t("topicBar.exportSuccess", { count: 1 }),
            "info",
          );
        } else {
          const path = await app.PickExportFile(`${base}.md`, "text/markdown");
          if (path) {
            await app.SaveExportFile(path, await getSessionMarkdown(), false);
            showToast(t("topicBar.exportSuccess", { count: 1 }), "info");
          }
        }
      } catch (err) {
        console.error("Failed to export session", err);
        showToast(
          t("topicBar.exportFailed", { error: err instanceof Error ? err.message : String(err) }),
          "error",
          { durationMs: 8000 },
        );
      }
    },
    [getSessionJson, getSessionMarkdown, sessionTitle, showToast, t],
  );

  useEffect(() => {
    if (!activeTabId || state.running) return;
    const text = pendingPlanRevisionsByTab[activeTabId];
    if (!text || pendingPlanRevisionSendingTabsRef.current.has(activeTabId)) return;
    pendingPlanRevisionSendingTabsRef.current.add(activeTabId);
    void commitThenSendRef.current(activeTabId, text)
      .then(() => {
        setPendingPlanRevisionsByTab((current) => {
          if (current[activeTabId] !== text) return current;
          const next = { ...current };
          delete next[activeTabId];
          return next;
        });
      })
      .catch((err) => {
        console.warn("Failed to submit pending plan revision", err);
      })
      .finally(() => {
        pendingPlanRevisionSendingTabsRef.current.delete(activeTabId);
      });
  }, [activeTabId, pendingPlanRevisionsByTab, state.running]);

  useEffect(() => {
    setClearContextPending(false);
    setInsertTarget("composer");
  }, [activeTabId, setInsertTarget]);

  const cancelClearContext = useCallback(() => {
    setClearContextPending(false);
  }, []);

  const confirmClearContext = useCallback(async () => {
    setClearContextPending(false);
    try {
      await clearSession();
      bumpDockRefresh();
      notice(t("clearContext.done"));
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      notice(msg || t("clearContext.failed"), "warn");
    }
  }, [clearSession, notice, t]);

  useEffect(() => {
    activeTabIdRef.current = activeTabId;
  }, [activeTabId]);
  // tl1835：goalMode 激活确认弹窗的待激活单。开关开时两处用户显式激活入口
  // （goal 草稿提交 + /goal <text> 命令）先挂起这里弹窗；确认→持久化+镜像
  // 新预算后照常激活，取消→清单中止（什么都不发，草稿原样保留）。心跳自动
  // 激活路径不经过这里（任务书非目标：不打断）。
  const pendingGoalBudgetRef = useRef<PendingGoalActivation | null>(null);
  const [pendingGoalBudget, setPendingGoalBudget] = useState<PendingGoalActivation | null>(null);
  const stashPendingGoalBudget = useCallback((pending: PendingGoalActivation | null) => {
    pendingGoalBudgetRef.current = pending;
    setPendingGoalBudget(pending);
  }, []);
  // handleSend reserves only commands that need a desktop-native UI action.
  const handleSend = useCallback(
    async (displayText: string, submitText = displayText, requestedTabId = activeTabId, structured?: StructuredInvocationSubmit, refSummary?: string, composerStarted?: number) => {
      const sourceTabId = requestedTabId || activeTabId;
      if (!sourceTabId) throw new Error(t("composer.workspaceStarting"));
      const trimmed = displayText.trim();
      // "!<cmd>" runs a shell command directly, bypassing the model.
      if (trimmed.startsWith("!")) {
        const cmd = trimmed.slice(1).trim();
        if (!cmd) {
          notice("usage: !<command>  (e.g. !ls -la)");
          return;
        }
        await runShellForTab(sourceTabId, cmd);
        return;
      }
      const model = /^\/model\s+(\S+)$/.exec(trimmed);
      if (model) {
        await switchModel(model[1]);
        return;
      }
      if (trimmed === "/memory") {
        if (activeTabIdRef.current !== sourceTabId) return;
        closeTransientOverlays("slash /memory");
        setSettingsTarget("memory");
        return;
      }
      if (trimmed === "/clear") {
        if (activeTabIdRef.current !== sourceTabId) return;
        setClearContextPending(true);
        return;
      }
      if (trimmed === "/new") {
        if (activeTabIdRef.current !== sourceTabId) return;
        await newSession();
        return;
      }
      const decisionMock = typeof window !== "undefined" && !window.runtime
        ? decisionSurfaceMockFromInput(trimmed)
        : null;
      if (decisionMock === "workspace_conflict" || decisionMock === "mode_jobs" || decisionMock === "close_active" || decisionMock === "clear_context") {
        if (activeTabIdRef.current !== sourceTabId) return;
        closeTransientOverlays("decision mock");
        setWorkspaceConflict(null);
        setPendingClose(null);
        setClearContextPending(false);
        const mockWork: ActiveWorkView = {
          running: true,
          pendingPrompt: false,
          cancellable: true,
          jobs: [
            { id: "mock-decision-build", kind: "bash", label: "pnpm build", status: "running", startedAt: Date.now() - 42_000 },
            { id: "mock-decision-test", kind: "bash", label: "go test ./...", status: "running", startedAt: Date.now() - 18_000 },
          ],
        };
        if (decisionMock === "workspace_conflict") {
          setWorkspaceConflict({
            state: "local",
            ownerTabId: "mock-workspace-writer",
            ownerTitle: t("mock.topicDevStandard"),
            ownerWork: mockWork,
            canReveal: true,
            canCreateWorktree: true,
          });
        } else if (decisionMock === "close_active") {
          setPendingClose({ tabId: sourceTabId, work: mockWork, stopping: false });
        } else {
          setClearContextPending(true);
        }
        return;
      }
      const goalCommand = /^\/goal(?:\s+(.*))?$/.exec(trimmed);
      if (goalCommand) {
        const arg = (goalCommand[1] ?? "").trim();
        const displayGoal = stripLegacyGoalBudgetFlags(arg);
        if (displayGoal && !["status", "clear", "off", "stop", "done", "pause", "resume"].includes(displayGoal.toLowerCase())) {
          if (hasLegacyGoalBudgetFlag(arg)) {
            userPlanModeByTabRef.current = updateUserPlanModeIntent(userPlanModeByTabRef.current, activeTabId, false);
            patchActiveComposerProfile({
              collaborationMode: "goal",
              goalDraftMode: false,
              goal: displayGoal,
            }, ["collaborationMode", "goal"]);
          } else if (goalBudgetConfirmEnabled) {
            // tl1835：开关开 → 激活前弹预算确认；取消=不激活不发消息（挂起
            // 单由弹窗消费，此处整体中止）。开关关 = 直通（现状逐字节不变）。
            stashPendingGoalBudget({ kind: "slash", tabId: sourceTabId, goalText: displayGoal, displayText: trimmed, submitText: submitText.trim() });
            return;
          } else {
            await applyGoal(displayGoal);
          }
        } else if (["clear", "off", "stop", "done"].includes(displayGoal.toLowerCase())) {
          await applyGoal("");
        }
        if (!controllerReady) return;
        await commitThenSendRef.current(sourceTabId, trimmed, submitText.trim());
        return;
      }
      if (collaborationMode === "goal" && !goal.trim()) {
        if (!controllerReady) return;
        if (goalBudgetConfirmEnabled) {
          // tl1835：同上——goal 草稿提交是 goalMode 的主激活入口。
          stashPendingGoalBudget({ kind: "draft", tabId: sourceTabId, goalText: trimmed, submitText, structured });
          return;
        }
        await activateGoalAndSubmitOnTab({
          tabId: sourceTabId,
          displayText: trimmed,
          submitText,
          structured,
          sendToTab: async (tabId, nextGoal, display, routedSubmit, routedStructured) => {
            await commitThenSendRef.current(
              tabId,
              display,
              routedSubmit,
              routedStructured,
              {
                goal: nextGoal,
                collaborationMode: controllerComposerProfileCollaborationMode(composerProfile),
                toolApprovalMode,
              },
            );
          },
        });
        patchActivatedGoalForTab(sourceTabId, trimmed);
        return;
      }
      const theme = /^\/theme(?:\s+(\S+))?$/.exec(trimmed);
      if (theme) {
        const arg = theme[1]?.toLowerCase();
        if (!arg) {
          const cur = getTheme();
          notice(t("settings.themeCurrent", { theme: cur, style: getThemeStyle(cur) }));
          return;
        }
        if (arg === "reset" || arg === "default" || arg === "clear") {
          try {
            await app.ResetThemePack();
            clearThemePack();
            notice(t("settings.themeReset"));
          } catch (err) {
            showToast(formatActionError("action.themeReset", err), "error");
          }
          return;
        }
        if (isThemeMode(arg)) {
          const next = arg;
          const style = getThemeStyle(next);
          try {
            await app.SetDesktopAppearance(next, style);
            applyTheme(next, style);
            notice(t("settings.themeChanged", { theme: next, style }));
          } catch (err) {
            showToast(formatActionError("action.themeChange", err), "error");
          }
          return;
        }
        if (isThemeStyle(arg)) {
          const cur = getTheme();
          try {
            await app.SetDesktopAppearance(cur, arg);
            applyTheme(cur, arg);
            notice(t("settings.themeChanged", { theme: cur, style: arg }));
          } catch (err) {
            showToast(formatActionError("action.themeStyleChange", err), "error");
          }
          return;
        }
        notice(t("settings.themeUnknown", { name: arg }), "warn");
        return;
      }
      if (!controllerReady) return;
      const profileApplied = await setControllerComposerProfileForTab(
        sourceTabId,
        controllerComposerProfileCollaborationMode(composerProfile),
        toolApprovalMode,
        goal,
      );
      if (!profileApplied) return;
      await commitThenSendRef.current(sourceTabId, trimmed, submitText.trim(), structured, undefined, undefined, refSummary, composerStarted);
    },
    [activeTabId, applyGoal, closeTransientOverlays, collaborationMode, composerProfile, controllerReady, goal, notice, runShellForTab,
      patchActivatedGoalForTab, setControllerComposerProfileForTab, switchModel, t, toolApprovalMode, showToast,
      goalBudgetConfirmEnabled, stashPendingGoalBudget],
  );

  // tl2485 r2: structured 随参透传，实体经 steerForTab 走同一注入入口。
  const handleSteer = useCallback(async (text: string, requestedTabId = activeTabId, structured?: import("./lib/invocationDisplay").StructuredInvocationSubmit) => {
    const sourceTabId = requestedTabId || activeTabId;
    if (!sourceTabId) throw new Error(t("composer.workspaceStarting"));
    await steerForTab(sourceTabId, text.trim(), structured);
  }, [activeTabId, steerForTab, t]);

  const setCollaborationModeFromUi = useCallback((mode: CollaborationMode) => {
    runGoalAction(() => applyCollaborationMode(mode));
  }, [applyCollaborationMode, runGoalAction]);
  const clearGoalFromUi = useCallback(() => {
    runGoalAction(() => applyGoal(""));
  }, [applyGoal, runGoalAction]);
  const pauseGoalFromUi = useCallback(() => {
    runGoalAction(async () => {
      if (!activeTabIdRef.current) return;
      await pauseControllerGoalForTab(activeTabIdRef.current);
    });
  }, [pauseControllerGoalForTab, runGoalAction]);
  const resumeGoalFromUi = useCallback(() => {
    runGoalAction(async () => {
      if (!activeTabIdRef.current) return;
      await resumeControllerGoalForTab(activeTabIdRef.current);
    });
  }, [resumeControllerGoalForTab, runGoalAction]);
  const switchModelFromUi = useCallback(async (name: string): Promise<boolean> => {
    try {
      return await switchModel(name);
    } catch (error) {
      handleGoalActionError(error);
      return false;
    }
  }, [handleGoalActionError, switchModel]);
  // tl1835：goalMode 激活确认弹窗的确认/取消。确认语义=预算先落地再激活：
  // 与当前 readback 不同才写桥（SetGoalTokenBudgetForTab=持久化+本 tab 镜像），
  // 写桥失败→报错并中止（不激活，用户可改后重试）；未编辑（值相同）→零写桥，
  // tl1312 默认 2M 逐位不变。取消=不激活：挂起单清掉，草稿经 replaceComposer
  // Insert 原样回填（提交链早已把输入框清了，回填是取消路径唯一的找回通道）。
  const confirmPendingGoalBudget = useCallback(async (tokens: number) => {
    const pending = pendingGoalBudgetRef.current;
    if (!pending) return;
    stashPendingGoalBudget(null);
    if (tokens !== goalTokenBudgetTokens) {
      try {
        await app.SetGoalTokenBudgetForTab(pending.tabId, tokens);
        setGoalTokenBudgetTokens(tokens);
      } catch (error) {
        handleGoalActionError(error);
        return;
      }
    }
    // 与原激活流同门：controller 未就绪时原两条入口都在激活前早退——预算
    // 已持久化（下次就绪后激活即用），这里不再重放。
    if (!controllerReady) return;
    if (pending.kind === "draft") {
      await activateGoalAndSubmitOnTab({
        tabId: pending.tabId,
        displayText: pending.goalText,
        submitText: pending.submitText,
        structured: pending.structured,
        sendToTab: async (tabId, nextGoal, display, routedSubmit, routedStructured) => {
          await commitThenSendRef.current(
            tabId,
            display,
            routedSubmit,
            routedStructured,
            {
              goal: nextGoal,
              collaborationMode: controllerComposerProfileCollaborationMode(composerProfile),
              toolApprovalMode,
            },
          );
        },
      });
      patchActivatedGoalForTab(pending.tabId, pending.goalText);
      return;
    }
    await applyGoalForTab(pending.tabId, pending.goalText);
    await commitThenSendRef.current(pending.tabId, pending.displayText, pending.submitText);
  }, [applyGoalForTab, composerProfile, controllerReady, goalTokenBudgetTokens, handleGoalActionError, patchActivatedGoalForTab, stashPendingGoalBudget, toolApprovalMode]);
  const cancelPendingGoalBudget = useCallback(() => {
    const pending = pendingGoalBudgetRef.current;
    stashPendingGoalBudget(null);
    if (pending) replaceComposerInsert(pending.tabId, pending.kind === "draft" ? pending.goalText : pending.displayText);
  }, [replaceComposerInsert, stashPendingGoalBudget]);

  const tabMetaRefreshCoordinatorRef = useRef<ReturnType<typeof createBoundedRefreshCoordinator<TabMeta[]>> | null>(null);
  if (!tabMetaRefreshCoordinatorRef.current) {
    tabMetaRefreshCoordinatorRef.current = createBoundedRefreshCoordinator<TabMeta[]>(TAB_META_MAX_IN_FLIGHT);
  }
  const refreshTabMetas = useCallback(async (
    apply?: () => boolean,
    options?: { afterMutation?: boolean },
  ): Promise<TabMeta[]> => {
    const result = await tabMetaRefreshCoordinatorRef.current!.run(
      async () => asArray(await app.ListTabs().catch(() => [] as TabMeta[])),
      options?.afterMutation ? { invalidate: true } : undefined,
    );
    const tabs = result.value;
    if (result.latest && (!apply || apply())) {
      setTabMetas((current) => sameTabMetaLists(current, tabs) ? current : tabs);
    }
    return tabs;
  }, []);
  // tl1410 会话运行态双源失步收敛：①恢复 runtime-state 同步挂载（上游把
  // AppRuntime 组合根架空时丢了 useRuntimeStateSync——store 生产恒空，510/981/
  // 1015 整套 runtime-state 投影走 fallback；恢复=回归设计态）；②顶栏 tabMetas
  // 对账——store 投影与 tab.running 失步（事件泵阻塞丢 turn_done 的现场）时
  // 走 ListTabs 拉取对齐，失步窗口 ≤5s（tick 兜底），不再依赖下一次任意
  // turn 事件或 15s 前台兜底。
  useRuntimeStateSync();
  useTabRuntimeReconcile(refreshTabMetas, tabMetas);
  const seedActiveTabMeta = useCallback((tab: TabMeta): void => {
    setTabMetas((current) => {
      const seeded = { ...tab, active: true };
      let found = false;
      const next = current.map((existing) => {
        if (existing.id === tab.id) {
          found = true;
          return { ...existing, ...seeded };
        }
        return existing.active ? { ...existing, active: false } : existing;
      });
      return found ? next : [...next, seeded];
    });
    setTabOrderIds((current) => current.includes(tab.id) ? current : [...current, tab.id]);
  }, []);

  useEffect(() => {
    const unsub = onEvent((e) => {
      if (shouldRefreshTabMetaForEvent(e.kind)) {
        void refreshTabMetas(undefined, { afterMutation: true });
      }
      if (e.kind !== "turn_done") return;
      const turnTabId = resolvePlanRestoreTabId(e.tabId, activeTabIdRef.current);
      window.setTimeout(() => {
        bumpProjectRevision();
        refreshTabMetas(undefined, { afterMutation: true }).then((tabs) => {
          if (!turnTabId) return;
          const tab = tabs.find((item) => item.id === turnTabId);
          const baseProfile = tab ? composerProfileFromTab(tab) : defaultComposerProfile;
          if (!shouldRestoreUserPlanModeForProfile(userPlanModeByTabRef.current, turnTabId, baseProfile)) {
            if (baseProfile.goal.trim()) {
              userPlanModeByTabRef.current = updateUserPlanModeIntent(userPlanModeByTabRef.current, turnTabId, false);
            }
            return;
          }
          setComposerProfilesByTab((current) => patchComposerProfile(
            current,
            turnTabId,
            current[turnTabId] ?? baseProfile,
            { collaborationMode: "plan", goalDraftMode: false, goal: "" },
            ["collaborationMode", "goal"],
          ));
          if (activeTabIdRef.current === turnTabId) {
            void setControllerCollaborationMode("plan");
          }
        });
      }, 250);
    });
    return unsub;
  }, [refreshTabMetas, setControllerCollaborationMode]);

  const blankSessionTarget = useCallback(() => {
    const activeWorkspaceRoot = activeTab?.scope === "project" ? activeTab.workspaceRoot || "" : "";
    const scope = activeWorkspaceRoot ? "project" : "global";
    return { scope, workspaceRoot: activeWorkspaceRoot };
  }, [activeTab?.scope, activeTab?.workspaceRoot]);


  // Bridge remote:* events into the remote store once, app-wide, so the
  // StatusBar chip, host manager, and explorer all see the same live state.
  useEffect(() => {
    const offStatus = onRemoteStatus((s) => {
      applyRemoteStatus(s);
      if (s.state === "stopped" && s.error) requestRemoteStatusPopover(s.hostId);
    });
    const offForwards = onRemoteForwards((e) => setRemoteForwards(e.hostId, e.forwards));
    const offServer = onRemoteServer((s) => setRemoteServer(s));
    return () => {
      offStatus();
      offForwards();
      offServer();
    };
  }, [applyRemoteStatus, requestRemoteStatusPopover, setRemoteForwards, setRemoteServer]);

  useEffect(() => {
    let cancelled = false;
    void app.RemoteHosts()
      .then((hosts) => {
        if (!cancelled) setRemoteHosts(hosts);
      })
      .catch(() => {});
    void app.RemoteConnectionStatuses()
      .then((statuses) => {
        if (!cancelled) hydrateRemoteStatuses(statuses);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [hydrateRemoteStatuses, setRemoteHosts]);

  const refreshProviderSetupState = useCallback(async () => {
    const needs = await app.NeedsOnboarding();
    setProviderSetupNeeded(needs);
    return needs;
  }, []);

  useEffect(() => {
    let cancelled = false;
    (async () => {
      try {
        const needs = await app.NeedsOnboarding();
        if (!cancelled) {
          setProviderSetupNeeded(needs);
          setNeedsOnboarding(shouldOpenOnboarding(needs));
        }
      } catch {
        // Bridge unavailable (browser dev seam) — skip the gate; a real key
        // failure still surfaces via the topbar startupError banner.
        if (!cancelled) setNeedsOnboarding(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [setNeedsOnboarding]);

  useEffect(() => {
    const el = footerRef.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    let frame = 0;
    const update = () => {
      if (frame) window.cancelAnimationFrame(frame);
      frame = window.requestAnimationFrame(() => {
        frame = 0;
        const next = Math.round(el.getBoundingClientRect().height);
        // Read the committed value rather than a ref: the store is the one holder.
        if (Math.abs(useLayoutStore.getState().footerHeight - next) < 2) return;
        setFooterHeight(next);
      });
    };
    update();
    const observer = new ResizeObserver(update);
    observer.observe(el);
    return () => {
      if (frame) window.cancelAnimationFrame(frame);
      observer.disconnect();
    };
  }, []);

  // Run the ambient engine only while the agent is generating (lazy-loaded on opt-in).
  useEffect(() => {
    let cancelled = false;
    if (state.running && isGenerativeMusicEnabled()) {
      void loadGenerativeMusic().then((m) => {
        if (!cancelled) m.generativeMusic.start();
      });
    } else {
      generativeMusicMod?.generativeMusic.stop();
    }
    return () => {
      cancelled = true;
      generativeMusicMod?.generativeMusic.stop();
    };
  }, [state.running]);

  // playTokenNote no-ops unless the engine is loaded and running, so subscribe unconditionally.
  useEffect(() => {
    const unsub = onEvent((e) => {
      if (e.kind === "text" || e.kind === "reasoning" || e.kind === "tool_dispatch") {
        generativeMusicMod?.generativeMusic.playTokenNote();
      }
    });
    return unsub;
  }, []);

  // 任务 826: left-sidebar hover behavior (300ms mis-touch guard → expand;
  // 15s after the pointer leaves → fold back, reclaiming only the expansion
  // the hover itself made). With the lab switch off every callback no-ops and
  // no timer is armed.
  // tl1578 修①（路径归一化，用户定调「自动/手动共用同一条布局路径」）：手动
  // toggleSidebar 在翻转状态外还做 anchorAppScrollToChat——侧栏展开/收起改变
  // .layout 列宽，0.16s 过渡期间 .app（overflow-x:auto）可能产生水平溢出与
  // scrollLeft 漂移，手动路径以立即/rAF/+300ms 三次回钉覆盖整个过渡窗口；
  // 自动路径此前只有 set+save、独缺这一步，展开后整体左移与界面重叠=用户
  // 实测三形态之一。现把同一步接进 expand/collapse，两条路径几何收口一致。
  // 仍刻意不复制的两步（非布局路径）：pulseSidebarToggle 是折叠按钮的按压
  // 动画（hover 路径没有按按钮这个动作）；closeTransientOverlays 是用户指令
  // 语义的浮层清扫（hover 展开是被动的，扫过边缘不应关掉会话墙等临时面）。
  const leftSidebarHover = useSidebarHoverBehavior({
    enabled: sidebarHoverLeftEnabled,
    collapsed: sidebarCollapsed,
    expand: useCallback(() => {
      setSidebarCollapsed(false);
      saveSidebarCollapsed(false);
      anchorAppScrollToChat();
    }, [setSidebarCollapsed, anchorAppScrollToChat]),
    collapse: useCallback(() => {
      setSidebarCollapsed(true);
      saveSidebarCollapsed(true);
      anchorAppScrollToChat();
    }, [setSidebarCollapsed, anchorAppScrollToChat]),
  });

  const toggleSidebar = useCallback(() => {
    closeTransientOverlays("sidebar toggle");
    pulseSidebarToggle();
    anchorAppScrollToChat();
    const nextCollapsed = !sidebarCollapsed;
    leftSidebarHover.markManual();
    setSidebarCollapsed(nextCollapsed);
    saveSidebarCollapsed(nextCollapsed);
  }, [anchorAppScrollToChat, closeTransientOverlays, pulseSidebarToggle, sidebarCollapsed, leftSidebarHover]);

  const sidebarWidthClamp = clampSidebarWidth;
  const sidebarRenderWidth = liveSidebarWidth ?? sidebarWidth;
  const sidebarResizeMinWidth = SIDEBAR_MIN_WIDTH;

  useEffect(() => {
    if (sidebarWidth >= SIDEBAR_MIN_WIDTH) return;
    setSidebarWidth(SIDEBAR_MIN_WIDTH);
    saveSidebarWidth(SIDEBAR_MIN_WIDTH);
  }, [sidebarWidth]);

  useEffect(() => {
    if (rightDockTreeWidth >= RIGHT_DOCK_TREE_MIN_WIDTH) return;
    setRightDockTreeWidth(RIGHT_DOCK_TREE_MIN_WIDTH);
    saveRightDockTreeWidth(RIGHT_DOCK_TREE_MIN_WIDTH);
  }, [rightDockTreeWidth]);

  const setExpandedSidebarWidth = useCallback((width: number) => {
    closeTransientOverlays("sidebar resize");
    const next = sidebarWidthClamp(width);
    setSidebarWidth(next);
    saveSidebarWidth(next);
  }, [closeTransientOverlays, sidebarWidthClamp]);

  const startSidebarResize = useCallback(
    (event: ReactPointerEvent<HTMLButtonElement>) => {
      if (sidebarCollapsed) return;
      const layout = layoutRef.current;
      if (!layout) return;
      event.preventDefault();
      closeTransientOverlays("sidebar resize");
      setSidebarResizing(true);
      let nextWidth = sidebarWidth;
      const liveResize = createRafResizeUpdater({
        target: layout,
        separator: event.currentTarget,
        cssVar: "--sidebar-expanded-width",
        onApply: setLiveSidebarWidth,
      });
      const dockLiveResize = createRafResizeUpdater({
        target: layout,
        cssVar: "--workspace-width",
        onApply: setLiveWorkspacePanelRenderWidth,
      });
      const onMove = (moveEvent: PointerEvent) => {
        nextWidth = sidebarWidthClamp(moveEvent.clientX);
        liveResize.schedule(nextWidth);
        dockLiveResize.schedule(resolveLiveWorkspacePanelRenderWidth(preferredWorkspacePanelWidth, nextWidth));
      };
      const onDone = () => {
        liveResize.flush();
        dockLiveResize.flush();
        setSidebarWidth(nextWidth);
        saveSidebarWidth(nextWidth);
        setLiveSidebarWidth(null);
        setLiveWorkspacePanelRenderWidth(null);
        setSidebarResizing(false);
        window.removeEventListener("pointermove", onMove);
        window.removeEventListener("pointerup", onDone);
        window.removeEventListener("pointercancel", onDone);
        document.body.style.cursor = "";
        document.body.style.userSelect = "";
      };
      document.body.style.cursor = "col-resize";
      document.body.style.userSelect = "none";
      window.addEventListener("pointermove", onMove);
      window.addEventListener("pointerup", onDone);
      window.addEventListener("pointercancel", onDone);
    },
    [closeTransientOverlays, preferredWorkspacePanelWidth, resolveLiveWorkspacePanelRenderWidth, sidebarCollapsed, sidebarWidth, sidebarWidthClamp],
  );

  const resizeSidebarWithKeyboard = useCallback(
    (event: KeyboardEvent<HTMLButtonElement>) => {
      if (sidebarCollapsed) return;
      if (event.key === "ArrowLeft" || event.key === "ArrowRight") {
        event.preventDefault();
        setExpandedSidebarWidth(sidebarWidth + (event.key === "ArrowRight" ? 16 : -16));
      } else if (event.key === "Home") {
        event.preventDefault();
        setExpandedSidebarWidth(sidebarResizeMinWidth);
      } else if (event.key === "End") {
        event.preventDefault();
        setExpandedSidebarWidth(SIDEBAR_MAX_WIDTH);
      }
    },
    [setExpandedSidebarWidth, sidebarCollapsed, sidebarWidth, sidebarResizeMinWidth],
  );

  const setSavedWorkspacePanelWidth = useCallback(
    (width: number) => {
      closeTransientOverlays("workspace panel resize");
      const next = rightDockTreeWidthClamp(width, workspacePanelAvailableWidth);
      setRightDockTreeWidth(next);
      saveRightDockTreeWidth(next);
      // tl1129: 显式写入 dock 宽度（拖动松手/键盘/双击复位）= 用户意图，置位后
      // 窄态 preferred 尊重该值，不再被 246 rail 公式打回（拖宽松手即缩的根因）。
      // tl1129 返修：置位随 localStorage 持久化——折叠/展开、跨重启都保留用户
      // 宽度（用户拍板：宽度记忆为核心；旧版 94e9e1cd0 对照=宽度本有记忆）。
      useLayoutStore.getState().setSideDockUserWidthActive(true);
      saveSideDockUserWidthActive(true);
      // tl1426（需求①）：子代理详情态驱动 dock 时，同一次显式写宽也喂给该态
      // 自己的宽度记忆（拖动松手/键盘/加宽按钮同路入记忆；1:1 默认从此让位
      // 用户值）。双击复位走 resetWorkspacePanelWidth 的清位路径。
      const layoutState = useLayoutStore.getState();
      if (layoutState.subagentsDetailWideActive) {
        const detailNext = clampSubagentDetailDockWidth(next, workspacePanelAvailableWidth);
        layoutState.setSubagentDetailDockWidth(detailNext);
        saveSubagentDetailDockWidth(detailNext);
        layoutState.setSubagentDetailUserWidthActive(true);
        saveSubagentDetailUserWidthActive(true);
      }
    },
    [closeTransientOverlays, rightDockTreeWidthClamp, workspacePanelAvailableWidth],
  );

  const ensureWorkspacePanelWidth = useCallback(
    (width: number) => {
      closeTransientOverlays("workspace panel resize");
      if (rightDockMode === "context") return;
      const next = rightDockTreeWidthClamp(width, workspacePanelAvailableWidth);
      setRightDockTreeWidth(next);
      saveRightDockTreeWidth(next);
    },
    [closeTransientOverlays, rightDockTreeWidthClamp, workspacePanelAvailableWidth],
  );

  // 任务 507 (plan C widen affordance): one-click reading width for the
  // subagent dock tab, through the same clamp/persist chain as a drag. The
  // pre-widen width is remembered only for the toggle-back (session-local
  // view layout, never a durable preference).
  const subagentsWide = subagentsWideReturnWidth !== null;
  const toggleSubagentsWide = useCallback(
    (next: boolean) => {
      if (!next) {
        if (subagentsWideReturnWidth !== null) {
          setSavedWorkspacePanelWidth(subagentsWideReturnWidth);
          setSubagentsWideReturnWidth(null);
        }
        return;
      }
      if (subagentsWideReturnWidth !== null) return;
      setSubagentsWideReturnWidth(rightDockTreeWidth);
      setSavedWorkspacePanelWidth(clampSubagentsWideWidth(rightDockTreeWidth, workspacePanelAvailableWidth));
    },
    [subagentsWideReturnWidth, rightDockTreeWidth, workspacePanelAvailableWidth, setSavedWorkspacePanelWidth],
  );

  const startWorkspacePanelResize = useCallback(
    (event: ReactPointerEvent<HTMLButtonElement>) => {
      if (event.button !== 0 || !workspacePanelOpen) return;
      const layout = layoutRef.current;
      if (!layout) return;
      event.preventDefault();
      workspacePanelResizeFinishRef.current?.();
      closeTransientOverlays("workspace panel resize");
      setWorkspacePanelResizing(true);
      const separator = event.currentTarget;
      const pointerId = event.pointerId;
      const startX = event.clientX;
      const startDockWidth = workspacePanelRenderWidth;
      let nextDockWidth = startDockWidth;
      const liveResize = createRafResizeUpdater({
        target: layout,
        separator,
        cssVar: "--workspace-width",
        onApply: setLiveWorkspacePanelRenderWidth,
      });
      const onMove = (moveEvent: PointerEvent) => {
        const delta = moveEvent.clientX - startX;
        nextDockWidth = startDockWidth - delta;
        nextDockWidth = rightDockTreeWidthClamp(nextDockWidth, workspacePanelAvailableWidth);
        liveResize.schedule(resolveLiveWorkspacePanelRenderWidth(nextDockWidth));
      };
      const lifecycle = createPointerResizeLifecycle({
        separator,
        pointerId,
        onMove,
        onFinish: () => {
          liveResize.flush();
          setSavedWorkspacePanelWidth(nextDockWidth);
          setLiveWorkspacePanelRenderWidth(null);
          setWorkspacePanelResizing(false);
          workspacePanelResizeFinishRef.current = null;
          document.body.style.cursor = "";
          document.body.style.userSelect = "";
        },
      });
      workspacePanelResizeFinishRef.current = lifecycle.finish;
      document.body.style.cursor = "col-resize";
      document.body.style.userSelect = "none";
    },
    [closeTransientOverlays, resolveLiveWorkspacePanelRenderWidth, rightDockDetailActive, rightDockTreeWidthClamp, setSavedWorkspacePanelWidth, workspacePanelAvailableWidth, workspacePanelOpen, workspacePanelRenderWidth],
  );

  const resizeWorkspacePanelWithKeyboard = useCallback(
    (event: KeyboardEvent<HTMLButtonElement>) => {
      if (event.key === "ArrowLeft" || event.key === "ArrowRight") {
        event.preventDefault();
        setSavedWorkspacePanelWidth(workspacePanelRenderWidth + (event.key === "ArrowLeft" ? 16 : -16));
      } else if (event.key === "Home") {
        event.preventDefault();
        setSavedWorkspacePanelWidth(rightDockTreeMinWidth);
      } else if (event.key === "End") {
        event.preventDefault();
        setSavedWorkspacePanelWidth(workspacePanelAvailableWidth);
      }
    },
    [rightDockDetailActive, rightDockTreeMinWidth, setSavedWorkspacePanelWidth, workspacePanelAvailableWidth, workspacePanelRenderWidth],
  );

  const terminalRenderHeight = clampTerminalHeight(terminalHeight, viewportHeight);
  const terminalResizeMaxHeight = terminalMaxHeight(viewportHeight);
  const setSavedTerminalHeight = useCallback(
    (height: number) => {
      const next = clampTerminalHeight(height, viewportHeight);
      setTerminalHeight(next);
      saveTerminalHeight(next);
    },
    [setTerminalHeight, viewportHeight],
  );

  const startTerminalResize = useCallback(
    (event: ReactPointerEvent<HTMLButtonElement>) => {
      if (!terminalPanelOpen) return;
      const layout = layoutRef.current;
      if (!layout) return;
      event.preventDefault();
      closeTransientOverlays("terminal resize");
      const startY = event.clientY;
      const startHeight = terminalRenderHeight;
      let nextHeight = startHeight;
      const liveResize = createRafResizeUpdater({
        target: layout,
        separator: event.currentTarget,
        cssVar: "--terminal-height",
        onApply: setLiveTerminalHeight,
      });
      const onMove = (moveEvent: PointerEvent) => {
        const delta = startY - moveEvent.clientY;
        nextHeight = clampTerminalHeight(startHeight + delta, viewportHeight);
        liveResize.schedule(nextHeight);
      };
      const onDone = () => {
        liveResize.flush();
        setLiveTerminalHeight(null);
        setSavedTerminalHeight(nextHeight);
        window.removeEventListener("pointermove", onMove);
        window.removeEventListener("pointerup", onDone);
        window.removeEventListener("pointercancel", onDone);
        document.body.style.cursor = "";
        document.body.style.userSelect = "";
      };
      document.body.style.cursor = "row-resize";
      document.body.style.userSelect = "none";
      window.addEventListener("pointermove", onMove);
      window.addEventListener("pointerup", onDone);
      window.addEventListener("pointercancel", onDone);
    },
    [closeTransientOverlays, setLiveTerminalHeight, setSavedTerminalHeight, terminalPanelOpen, terminalRenderHeight, viewportHeight],
  );

  const resizeTerminalWithKeyboard = useCallback(
    (event: KeyboardEvent<HTMLButtonElement>) => {
      if (!terminalPanelOpen) return;
      if (event.key === "ArrowUp" || event.key === "ArrowDown") {
        event.preventDefault();
        setSavedTerminalHeight(terminalRenderHeight + (event.key === "ArrowUp" ? 16 : -16));
      } else if (event.key === "Home") {
        event.preventDefault();
        setSavedTerminalHeight(TERMINAL_MIN_HEIGHT);
      } else if (event.key === "End") {
        event.preventDefault();
        setSavedTerminalHeight(terminalResizeMaxHeight);
      }
    },
    [setSavedTerminalHeight, terminalPanelOpen, terminalRenderHeight, terminalResizeMaxHeight],
  );

  // Task 245: the dock memory key is domain-scoped (Global = one base key,
  // each project = its root). The session cwd never participates, so panel
  // state survives session switches inside the Global domain.
  const activeWorkspaceRoot = workspacePanelMemoryRoot(activeTab?.scope, activeTab?.workspaceRoot);

  const openWorkspacePanel = useCallback(
    (mode: RightDockMode = rightDockMode) => {
      closeTransientOverlays("workspace panel open");
      if (mode === "context" || mode !== rightDockMode) {
        setWorkspacePreviewActive(false);
        // tl1108/1109: 切走文件/子代理 tab ⇒ 该 tab 的方案 E 加宽指示一并清
        // （切回时由面板重新上报），避免宽态残留把「关最后文件回落 246」盖掉。
        useLayoutStore.getState().setSideDockWideActive(false);
        // tl1426: 来源标识同源清理（面板卸载清理之外的第二道闸，防切 tab
        // 瞬间残留把 1:1 分支带进别的 tab）。
        useLayoutStore.getState().setSubagentsDetailWideActive(false);
      }
      setRightDockMode(mode);
      saveRightDockMode(mode, activeWorkspaceRoot);
      let nextMaximized = workspacePanelMaximized;
      if (mode === "context") {
        nextMaximized = false;
        setWorkspacePanelMaximized(false);
      } else {
        // Keep file/change views docked; the rendered dock width is clamped to
        // the viewport so opening it reflows instead of forcing maximize.
        nextMaximized = false;
        setWorkspacePanelMaximized(false);
      }
      if (workspacePanelOpen && workspacePanelMaximized === nextMaximized) {
        // 任务 841: open=true 但不可渲染（liveWidth 瞬态残留小于 minRenderWidth、
        // 又不满足 overlay/maximized）时不可在此早退——面板不可见，Icon/hover 展开
        // 点击必须产生可见反应。清掉残留 liveWidth，让 placement 回退到 storedWidth
        // 重算后恢复 renderable。
        if (workspacePanelRenderable) {
          return;
        }
        setLiveWorkspacePanelRenderWidth(null);
        return;
      }
      setWorkspacePanelOpen(true);
      saveWorkspacePanelOpen(true, activeWorkspaceRoot);
    },
    [activeWorkspaceRoot, closeTransientOverlays, rightDockMode, workspacePanelMaximized, workspacePanelOpen, workspacePanelRenderable],
  );

  // 任务 826: right-dock hover behavior — the left switch's counterpart,
  // fully independent (separate key, separate timers). closeWorkspacePanel
  // needs hover.markManual (a manual close is never reclaimed), so the
  // collapse action goes through a ref to break the definition cycle.
  const closeWorkspacePanelRef = useRef<() => void>(() => {});
  const rightDockHover = useSidebarHoverBehavior({
    enabled: sidebarHoverRightEnabled,
    collapsed: !effectiveWorkspacePanelRenderable,
    expand: openWorkspacePanel,
    collapse: () => closeWorkspacePanelRef.current(),
  });

  const closeWorkspacePanel = useCallback(() => {
    closeTransientOverlays("workspace panel close");
    rightDockHover.markManual();
    if (!workspacePanelOpen) {
      return;
    }
    setLiveWorkspacePanelRenderWidth(null);
    setWorkspacePanelMaximized(false);
    setWorkspacePanelOpen(false);
    saveWorkspacePanelOpen(false, activeWorkspaceRoot);
    // tl1129 返修（用户 20261025 拍板：宽度记忆为核心）：关面板/折叠不再清
    // 用户宽度指示——折叠→展开必须保持用户宽度（装机反馈的「拖宽后折叠再
    // 展开重置最窄」根因：第一轮在此清位，展开后公式回落 246 rail）。置位
    // 已随 localStorage 持久化，跨重启同样保留。tl1108 的「回落 246」只对
    // 从未调过宽度的用户生效；切 tab 不清的既有语义不变。
  }, [activeWorkspaceRoot, closeTransientOverlays, rightDockHover, workspacePanelOpen]);
  closeWorkspacePanelRef.current = closeWorkspacePanel;

  // Restore the right dock's open/closed state per project: switching to a
  // different workspace root (or a global session) restores that scope's own
  // preference instead of carrying the previous project's state over.
  // Task 120: the selected tab (文件/改动/概览) is restored the same way.
  useEffect(() => {
    setWorkspacePanelOpen(loadWorkspacePanelOpen(activeWorkspaceRoot));
    setRightDockMode(loadRightDockMode(activeWorkspaceRoot));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeWorkspaceRoot]);

  const toggleWorkspacePanel = useCallback(() => {
    rightDockHover.markManual();
    if (workspacePanelRenderable) {
      closeWorkspacePanel();
      return;
    }
    // Reopen with the previously active tab (rightDockMode is kept in the
    // store across close/open) instead of forcing "context".
    openWorkspacePanel();
  }, [closeWorkspacePanel, rightDockHover, workspacePanelRenderable, openWorkspacePanel]);

  const openRightDockMode = useCallback(
    (mode: RightDockMode) => {
      openWorkspacePanel(mode);
    },
    [openWorkspacePanel],
  );

  // tl 1100「打开方式 ▸」：原 ExternalOpener 黄色文件夹 ▾ 的发现/打开链迁到
  // `…` 菜单。发现（ExternalOpenersForTab）按 tab 变化拉取；打开走
  // openWorkspaceWithOpener（先启动、成功后才持久化偏好），失败用同一套
  // externalOpener.failed 文案提示。explorer 后台化由 Go 侧 ShellExecute 保证，
  // 前端不参与（2026-10-08 explorer 前台阻塞事故的教训）。
  const [topicbarOpeners, setTopicbarOpeners] = useState<ExternalOpenersView | null>(null);
  useEffect(() => {
    const tabID = activeTab?.id;
    if (!tabID || !shouldMountExternalOpener(activeTab, Boolean(sidebarImDetailConnection))) {
      setTopicbarOpeners(null);
      return;
    }
    let cancelled = false;
    void app.ExternalOpenersForTab(tabID)
      .then((view) => {
        if (!cancelled) setTopicbarOpeners(view);
      })
      .catch((error) => {
        console.error("Failed to discover external openers", error);
        if (!cancelled) setTopicbarOpeners(null);
      });
    return () => { cancelled = true; };
  }, [activeTab?.id, sidebarImDetailConnection]);
  const topicbarOpenersView = useMemo(() => {
    const tabID = activeTab?.id;
    if (!tabID || !topicbarOpeners?.workspaceOpenable || topicbarOpeners.openers.length === 0) return undefined;
    return {
      views: topicbarOpeners.openers,
      preferred: topicbarOpeners.preferred,
      workspaceOpenable: true,
      onOpen: (opener: ExternalOpenerView, persist: boolean) => {
        void openWorkspaceWithOpener(app as unknown as ExternalOpenerBridge, tabID, opener, persist)
          .catch((error) => showToast(t("externalOpener.failed", {
            name: opener.name,
            error: error instanceof Error ? error.message : String(error),
          }), "error"));
      },
    };
  }, [activeTab?.id, topicbarOpeners, showToast, t]);
  const topicbarLogDirectory = useMemo(() => {
    const cwd = state.meta?.cwd?.trim();
    return cwd ? `${cwd.replace(/[\\/]+$/, "")}/logs/desktop` : "";
  }, [state.meta?.cwd]);

  // Task 442: the composer gauge popup's 「更多 >」 entry. The gauge lives
  // inside the composer, so the request travels as a window event; this spot
  // owns the dock opener. tl1450: the creation-only settings-usage detour is
  // gone — every layout opens the right dock's overview.
  useEffect(() => {
    const onOpenContextOverview = () => {
      openRightDockMode("context");
    };
    window.addEventListener(OPEN_CONTEXT_OVERVIEW_EVENT, onOpenContextOverview);
    return () => window.removeEventListener(OPEN_CONTEXT_OVERVIEW_EVENT, onOpenContextOverview);
  }, [openRightDockMode]);

  const verificationRevealSequenceRef = useRef(0);
  const [verificationRevealRequest, setVerificationRevealRequest] = useState<WorkspaceVerificationRevealRequest | null>(null);
  const openTurnVerification = useCallback((summary: WireCompletionSummary) => {
    openRightDockMode("changed");
    verificationRevealSequenceRef.current += 1;
    setVerificationRevealRequest({
      id: verificationRevealSequenceRef.current,
      summary,
      tabId: activeTabId ?? "",
      turnStartAt: state.turnStartAt,
      currentSummary: state.completionSummary,
    });
  }, [activeTabId, openRightDockMode, state.completionSummary, state.turnStartAt]);

  useEffect(() => { setVerificationRevealRequest(null); }, [activeTabId, state.completionSummary, state.turnStartAt]);

  const toggleTerminalPanel = useCallback(() => {
    setTerminalPanelOpen((prev) => {
      const next = !prev;
      saveTerminalPanelOpen(next);
      return next;
    });
  }, [setTerminalPanelOpen]);

  const openTerminalForPath = useCallback(
    (path = ".") => {
      setTerminalPanelOpen(true);
      saveTerminalPanelOpen(true);
      if (!activeTabId) return;
      void useTerminalStore.getState().createSession(activeTabId, path || ".", "default").catch(() => {});
    },
    [activeTabId, setTerminalPanelOpen],
  );

  useGlobalShortcut("terminal.toggle", () => {
    toggleTerminalPanel();
  }, [toggleTerminalPanel], !managementActive);
  useGlobalShortcut("terminal.newSession", () => {
    if (!activeTabId) return;
    setTerminalPanelOpen(true);
    saveTerminalPanelOpen(true);
    void useTerminalStore.getState().createSession(activeTabId, ".", "default").catch(() => {});
  }, [activeTabId, remoteSurfaceActive, setTerminalPanelOpen], !managementActive);

  useEffect(() => {
    if (!remoteExplorerOpen) return;
    openRightDockMode("remote");
    closeRemoteExplorerRequest();
  }, [closeRemoteExplorerRequest, openRightDockMode, remoteExplorerOpen]);

  useEffect(() => {
    if (remoteHosts.length > 0 || rightDockMode !== "remote") return;
    setRightDockMode("files");
    saveRightDockMode("files", activeWorkspaceRoot);
  }, [activeWorkspaceRoot, remoteHosts.length, rightDockMode, setRightDockMode]);

  const openRemoteDock = useCallback(() => {
    const fallback = remoteHosts.find((host) => {
      const state = useRemoteStore.getState().statuses[host.id]?.state;
      return state === "connected" || state === "degraded";
    }) ?? remoteHosts[0];
    const hostId = remoteExplorerHostId && remoteHosts.some((host) => host.id === remoteExplorerHostId)
      ? remoteExplorerHostId
      : fallback?.id;
    if (hostId) requestRemoteExplorer(hostId);
  }, [remoteExplorerHostId, remoteHosts, requestRemoteExplorer]);

  const remoteWorkspaceLaunchGate = useRef(new RemoteWorkspaceLaunchGate());
  const launchRemoteWorkspace = useCallback(async (host: RemoteHostView, requestSeq: number) => {
    const lastWorkspace = await app.RemoteLastWorkspace(host.id).catch(() => "");
    const workspace = resolveRemoteWorkspace(lastWorkspace, host.defaultWorkspace);
    if (!remoteWorkspaceLaunchGate.current.isCurrent(host.id, requestSeq)) return;
    await publishNavigationIntent("remote-workspace");
    await app.OpenRemoteWorkspace(host.id, workspace);
  }, []);

  const openRemoteWorkspaceFromStatus = useCallback((host: RemoteHostView) => {
    const requestSeq = remoteWorkspaceLaunchGate.current.begin(host.id);
    void launchRemoteWorkspace(host, requestSeq).catch((err) => {
      showToast(formatActionError("action.remoteWorkspaceOpen", err), "error", { durationMs: 6000 });
    });
  }, [launchRemoteWorkspace, showToast]);

  const connectAndOpenRemoteWorkspace = useCallback(function connectRemoteWorkspace(host: RemoteHostView) {
    const requestSeq = remoteWorkspaceLaunchGate.current.begin(host.id);
    void (async () => {
      try {
        const status = useRemoteStore.getState().statuses[host.id]?.state;
        if (status !== "connected" && status !== "degraded") {
          // tl2361 D2: the shared prepare→launch→await path keeps a previous
          // attempt's stopped+error snapshot (or an on-screen prompt) from
          // ending this attempt early; only fresh kernel events decide.
          await connectAndAwaitRemoteHost(host.id, () => app.ConnectRemoteHost(host.id));
        }
      } catch (err) {
        if (err instanceof RemoteConnectionTimeoutError) {
          showToast(t("remote.error.timeout", { host: host.label }), "error", {
            actionLabel: t("remote.error.stopAndRetry"),
            durationMs: 10_000,
            onAction: () => {
              void app.DisconnectRemoteHost(host.id)
                .catch(() => undefined)
                .then(() => connectRemoteWorkspace(host));
            },
          });
          return;
        }
        // Connection failures are host-scoped. Keep the persistent error and its
        // recovery actions beside the Remote SSH status entry instead of
        // stretching a raw backend error across the native titlebar.
        requestRemoteStatusPopover(host.id);
        return;
      }

      try {
        await launchRemoteWorkspace(host, requestSeq);
      } catch (err) {
        showToast(formatActionError("action.remoteWorkspaceOpen", err), "error", { durationMs: 6000 });
      }
    })();
  }, [launchRemoteWorkspace, requestRemoteStatusPopover, showToast, t]);

  const handleWorkspacePreviewModeChange = useCallback(
    (active: boolean) => {
      if (workspacePreviewActive === active) return;
      closeTransientOverlays("workspace preview mode");
      setWorkspacePreviewActive(active);
    },
    [closeTransientOverlays, workspacePreviewActive],
  );

  const layoutStyle = useMemo(
    () =>
      ({
        "--sidebar-expanded-width": `${sidebarRenderWidth}px`,
        "--chat-min-width": `${chatReservedWidth}px`,
        "--workspace-width": `${workspacePanelRenderWidth}px`,
        "--workspace-resizer-width": `${WORKSPACE_RESIZER_WIDTH}px`,
        "--terminal-height": `${liveTerminalHeight ?? (terminalPanelOpen ? terminalRenderHeight : 0)}px`,
      }) as CSSProperties,
    [chatReservedWidth, liveTerminalHeight, sidebarRenderWidth, terminalPanelOpen, terminalRenderHeight, workspacePanelRenderWidth],
  );

  const setWorkspacePanel = useCallback((open: boolean) => {
    if (open) {
      openWorkspacePanel();
    } else {
      closeWorkspacePanel();
    }
  }, [closeWorkspacePanel, openWorkspacePanel]);

  // Coalesce tab-bar switches through the same last-click-wins scheduler that
  // openTopic/blank/resume navigation uses, so rapidly clicking between two
  // running sessions can't run two switchTab() calls concurrently. Concurrent
  // switches race on the backend SetActiveTab/confirmBackendActiveTab ordering,
  // which lands events + hydration on the wrong session (#5352). switchTab's own
  // loadSessionDataForTab is already seq-guarded; this serializes the backend
  // activation around it.
  const tabSwitchSeqRef = useRef(0);
  const tabSwitchRunningRef = useRef(false);
  const tabSwitchPendingRef = useRef<PendingNavigationRequest<{ tabId: string; optimisticTab?: TabMeta; navigationIntentSeq: number }> | null>(null);
  const enterChatViewForTabNavigation = useCallback(() => {
    enterConversation();
  }, [enterConversation]);
  const enqueueTabSwitch = useCallback(
    (tabId: string, optimisticTab?: TabMeta): Promise<void> => {
      enterChatViewForTabNavigation();
      // Claim the shared navigation epoch at click time, before this request
      // can wait behind an older tab switch. That immediately invalidates any
      // in-flight blank/topic completion from a previous user intent.
      const navigationIntentSeq = noteNavigationIntent();
      // When the target already holds a locally-rendered transcript, switching
      // back renders instantly and needs no navigation-surface mask. Skip the
      // mask so the cached conversation is visible immediately; backend
      // activation + tab-metadata refresh still run in the background. This is
      // the "instant switch-back" path taken when the session is resident.
      // tl2442: 1.38.3 合并适配期该判定被硬编码 false（fork helper absent
      // upstream），resident 会话切回也被导航遮罩罩住、秒切名存实亡；经
      // itemsForTab（控制器已暴露的同语义驻留判据）恢复 bf2370e47d 行为。
      // switchTab 侧 preserveTargetSurface/preserveCachedHistory（tl1518 有界
      // 信任+指纹对账）独立保证内容新鲜度，遮罩决策只管「显不显等待面」。
      const targetCached = Boolean(itemsForTabRef.current(tabId)?.length);
      const masked = !targetCached;
      if (masked) beginNavigationSurface(navigationIntentSeq);
      return enqueueNavigationRequest(
        { seqRef: tabSwitchSeqRef, runningRef: tabSwitchRunningRef, pendingRef: tabSwitchPendingRef },
        { tabId, optimisticTab, navigationIntentSeq },
        async (request) => {
          try {
            if (!isNavigationIntentCurrent(request.navigationIntentSeq)) return;
            await switchTab(request.tabId, request.optimisticTab, request.navigationIntentSeq);
            if (!isNavigationIntentCurrent(request.navigationIntentSeq)) return;
            await refreshTabMetas(
              () => isNavigationIntentCurrent(request.navigationIntentSeq),
              { afterMutation: true },
            );
          } finally {
            if (masked) settleNavigationSurface(request.navigationIntentSeq);
          }
        },
      );
    },
    [beginNavigationSurface, enterChatViewForTabNavigation, isNavigationIntentCurrent, noteNavigationIntent, refreshTabMetas, settleNavigationSurface, switchTab],
  );

  const revealBackgroundRuntime = useCallback(async (tabId: string): Promise<void> => {
    enterChatViewForTabNavigation();
    const navigationIntentSeq = noteNavigationIntent();
    beginNavigationSurface(navigationIntentSeq);
    try {
      const meta = await app.RevealBackgroundRuntime(tabId);
      if (!await guardBackendNavigationResult({
        intent: navigationIntentSeq,
        targetTabId: meta.id,
        kind: "tab.reveal-background",
        isIntentCurrent: isNavigationIntentCurrent,
        reassert: reassertVisibleTabAfterStaleNavigation,
      })) return;
      await switchTab(meta.id, meta, navigationIntentSeq);
      if (!isNavigationIntentCurrent(navigationIntentSeq)) return;
      await refreshTabMetas(
        () => isNavigationIntentCurrent(navigationIntentSeq),
        { afterMutation: true },
      );
    } catch (err) {
      if (isNavigationIntentCurrent(navigationIntentSeq)) showToast(formatActionError("action.tabSwitch", err), "error");
    } finally {
      settleNavigationSurface(navigationIntentSeq);
    }
  }, [beginNavigationSurface, enterChatViewForTabNavigation, isNavigationIntentCurrent, noteNavigationIntent, reassertVisibleTabAfterStaleNavigation, refreshTabMetas, settleNavigationSurface, showToast, switchTab]);

  const handleTabChange = useCallback((id: string) => {
    closeTransientOverlays("tab change");
    // tl1441 ①：群聊 tab 走前端注册表（Go 侧活动会话 tab 不动）；点会话 tab
    // 则让位回会话工作区（群聊 tab 保留在条上）。
    if (isChannelTabId(id)) {
      activateChannelTab(id);
      // tl1953 r2：三类激活态互斥——激活群聊即让回放 tab 回落（tab 保留在条上）。
      if (activeSubagentReplayTabIdState !== null) activateSubagentReplayTab(null);
      setTabRevealSignal((signal) => signal + 1);
      return;
    }
    // tl1953 r2：子代理回放 tab 同走前端注册表；tab 自带 sessionPath，Go 侧
    // 活动会话不动、主转录保持挂载。
    if (isSubagentReplayTabId(id)) {
      activateSubagentReplayTab(id);
      if (activeChannelTabIdState !== null) activateChannelTab(null);
      setTabRevealSignal((signal) => signal + 1);
      return;
    }
    if (activeChannelTabIdState !== null) activateChannelTab(null);
    if (activeSubagentReplayTabIdState !== null) activateSubagentReplayTab(null);
    const selected = tabMetas.find((tab) => tab.id === id);
    setTabMetas((current) => current.map((tab) => ({ ...tab, active: tab.id === id })));
    void enqueueTabSwitch(id, selected);
    setTabRevealSignal((signal) => signal + 1);
  }, [activeChannelTabIdState, activeSubagentReplayTabIdState, closeTransientOverlays, enqueueTabSwitch, tabMetas]);

  // Task 688: the backend can open AND activate a tab entirely on its side —
  // today the one-click analysis family (task 672 Global flow). No frontend
  // navigation carries that activation: the ready event is guarded away, turn
  // events only refresh tab metadata, so the tab bar shows the new tab while
  // the content area keeps rendering the previous conversation (and the new
  // tab's own events fence against a never-bound meta). Follow the activation
  // with the same navigation a tab click takes: refresh metadata (so the
  // switch gets a real optimistic meta with the session identity), then ride
  // enqueueTabSwitch — the same last-click-wins scheduler, so this can never
  // race a user switch concurrently.
  useEffect(() => onBackendTabActivated((event) => {
    void (async () => {
      const tabs = await refreshTabMetas(undefined, { afterMutation: true }).catch(() => [] as TabMeta[]);
      if (!tabs.some((tab) => tab.id === event.tabId)) return;
      closeTransientOverlays("backend tab activation");
      setTabMetas((current) => current.map((tab) => ({ ...tab, active: tab.id === event.tabId })));
      void enqueueTabSwitch(event.tabId, tabs.find((tab) => tab.id === event.tabId));
      setTabRevealSignal((signal) => signal + 1);
    })();
  }), [closeTransientOverlays, enqueueTabSwitch, refreshTabMetas]);

  const finishTabClose = useCallback(async (
    id: string,
    policy: "keep_running" | "stop_and_close",
  ): Promise<boolean> => {
    closeTransientOverlays("tab close");
    // 任务 552:关闭前留快照——所有关闭路径(单个 ×/停止并关闭/批量关闭)都
    // 汇入本函数,关闭成功后进「最近关闭」栈,供概览面板重开。
    const closedTabSnapshot = tabMetas.find((tab) => tab.id === id);
    const closed = await closeTab(id, policy);
    if (!closed) {
      showToast(t("runtime.closeFailed"), "error");
      return false;
    }
    if (closedTabSnapshot) {
      setRecentClosedTabs((current) => pushRecentClosedTab(current, closedTabSnapshot, Date.now()));
    }
    setComposerProfilesByTab((current) => {
      if (!(id in current)) return current;
      const next = { ...current };
      delete next[id];
      return next;
    });
    setTabMetas((current) => {
      if (current.length <= 1) return current;
      const closingIndex = current.findIndex((tab) => tab.id === id);
      if (closingIndex < 0) return current;
      const closingTab = current[closingIndex];
      const remaining = current.filter((tab) => tab.id !== id);
      if (!closingTab.active && closingTab.id !== activeTabId) return remaining;
      const nextIndex = Math.min(closingIndex, remaining.length - 1);
      const nextActiveId = remaining[nextIndex]?.id;
      return remaining.map((tab) => ({ ...tab, active: tab.id === nextActiveId }));
    });
    await refreshTabMetas(undefined, { afterMutation: true });
    await refreshBackgroundRuntimes();
    setTabRevealSignal((signal) => signal + 1);
    return true;
  }, [activeTabId, closeTab, closeTransientOverlays, refreshBackgroundRuntimes, refreshTabMetas, showToast, t, tabMetas]);

  // 任务 552:tab 集合变化后剪除「最近关闭」里已被重开的条目(按重开四元组
  // scope+workspaceRoot+topicId+sessionPath 判定,与 OpenTopicSession 的重开
  // 入参一致)。
  useEffect(() => {
    setRecentClosedTabs((current) => {
      const pruned = pruneRecentClosedTabs(current, tabMetas);
      return pruned.length === current.length ? current : pruned;
    });
  }, [tabMetas]);

  // Task 162: closing a tab never blocks. Active work is detached to the
  // background runtime instead of forcing a decision; "stop and close" is an
  // explicit choice from the tab context menu.
  const handleTabClose = useCallback(async (id: string) => {
    // tl1441 ①：群聊 tab 关闭 = 前端注册表摘除（实体在 channel 存储，无
    // 会话运行时可 detach；激活态由 store 自动回退到会话工作区）。
    if (isChannelTabId(id)) {
      closeTransientOverlays("tab close");
      closeChannelTabs([id]);
      setTabRevealSignal((signal) => signal + 1);
      return;
    }
    // tl1953 r2：子代理回放 tab 关闭 = 前端注册表摘除（纯读面，无会话运行时）；
    // 激活态由 store 自动回退，主区还原为主对话转录。
    if (isSubagentReplayTabId(id)) {
      closeTransientOverlays("tab close");
      closeSubagentReplayTabs([id]);
      setTabRevealSignal((signal) => signal + 1);
      return;
    }
    let work: ActiveWorkView | null = null;
    try {
      work = await app.ActiveWorkForTab(id);
    } catch {
      // CloseTabWithPolicy re-checks the controller state atomically.
    }
    const closed = await finishTabClose(id, "keep_running");
    if (closed && work && (work.running || work.pendingPrompt || work.jobs.length > 0)) {
      showToast(t("runtime.closedIntoBackground"), "info");
    }
  }, [finishTabClose, showToast, t]);

  const stopAndCloseTab = useCallback(async (id: string) => {
    // tl1953 r2：子代理回放 tab 无会话运行时可停——「停止并关闭」≡ 普通关闭，
    // 避免对伪实体 id 打后端关闭链吃 toast 假红。
    if (isSubagentReplayTabId(id)) {
      await handleTabClose(id);
      return;
    }
    let work: ActiveWorkView | null = null;
    try {
      work = await app.ActiveWorkForTab(id);
    } catch { /* the close path stays authoritative */ }
    if (!work || !(work.running || work.pendingPrompt || work.jobs.length > 0)) {
      await finishTabClose(id, "stop_and_close");
      return;
    }
    setPendingClose({ tabId: id, work, stopping: false });
  }, [finishTabClose, handleTabClose]);

  const resolvePendingClose = useCallback(async (policy: "keep_running" | "stop_and_close") => {
    const request = pendingClose;
    if (!request || request.stopping) return;
    if (policy === "stop_and_close") setPendingClose({ ...request, stopping: true });
    const closed = await finishTabClose(request.tabId, policy);
    if (closed) setPendingClose(null);
    else setPendingClose((current) => current?.tabId === request.tabId ? { ...current, stopping: false } : current);
  }, [finishTabClose, pendingClose]);

  const revealWorkspaceWriter = useCallback(async () => {
    if (!activeTabId) return;
    enterChatViewForTabNavigation();
    const navigationIntentSeq = noteNavigationIntent();
    beginNavigationSurface(navigationIntentSeq);
    try {
      const meta = await app.RevealWorkspaceWriterForTab(activeTabId);
      if (!await guardBackendNavigationResult({
        intent: navigationIntentSeq,
        targetTabId: meta.id,
        kind: "tab.reveal-workspace-writer",
        isIntentCurrent: isNavigationIntentCurrent,
        reassert: reassertVisibleTabAfterStaleNavigation,
      })) return;
      setWorkspaceConflict(null);
      await switchTab(meta.id, meta, navigationIntentSeq);
      if (!isNavigationIntentCurrent(navigationIntentSeq)) return;
      await refreshTabMetas(
        () => isNavigationIntentCurrent(navigationIntentSeq),
        { afterMutation: true },
      );
    } catch (err) {
      if (isNavigationIntentCurrent(navigationIntentSeq)) showToast(formatActionError("action.tabSwitch", err), "error");
    } finally {
      settleNavigationSurface(navigationIntentSeq);
    }
  }, [activeTabId, beginNavigationSurface, enterChatViewForTabNavigation, isNavigationIntentCurrent, noteNavigationIntent, reassertVisibleTabAfterStaleNavigation, refreshTabMetas, settleNavigationSurface, showToast, switchTab]);

  const continueInDeliveryWorktree = useCallback(async () => {
    const root = state.meta?.workspaceRoot || state.meta?.workspacePath || state.meta?.cwd;
    if (!root) return;
    cancel();
    setWorkspaceConflict(null);
    const navigationIntentSeq = noteNavigationIntent();
    beginNavigationSurface(navigationIntentSeq);
    try {
      await createIsolatedWorktree(root, navigationIntentSeq);
      await refreshTabMetas(undefined, { afterMutation: true });
    } catch (err) {
      if (isNavigationIntentCurrent(navigationIntentSeq)) showToast(formatActionError("action.worktreeCreate", err), "error");
    } finally {
      settleNavigationSurface(navigationIntentSeq);
    }
  }, [beginNavigationSurface, cancel, createIsolatedWorktree, isNavigationIntentCurrent, noteNavigationIntent, refreshTabMetas, settleNavigationSurface, showToast, state.meta?.cwd, state.meta?.workspacePath, state.meta?.workspaceRoot]);

  const handleTabsClose = useCallback(async (ids: string[], nextActiveTabId?: string) => {
    closeTransientOverlays("tabs close");
    // tl1441 ①：批量关闭分流——群聊 id 先走注册表摘除，剩余会话 id 才进
    // 后端关闭链；nextActive 指向群聊 tab 时只改激活态，不碰 SwitchTab。
    const channelIds = ids.filter((id) => isChannelTabId(id));
    if (channelIds.length > 0) {
      closeChannelTabs(channelIds);
      if (nextActiveTabId && isChannelTabId(nextActiveTabId)) {
        activateChannelTab(nextActiveTabId);
        setTabRevealSignal((signal) => signal + 1);
        return;
      }
    }
    // tl1953 r2：子代理回放 id 同走注册表摘除；nextActive 指向回放 tab 时只改
    // 激活态，不碰后端。
    const replayIds = ids.filter((id) => isSubagentReplayTabId(id));
    if (replayIds.length > 0) {
      closeSubagentReplayTabs(replayIds);
      if (nextActiveTabId && isSubagentReplayTabId(nextActiveTabId)) {
        activateSubagentReplayTab(nextActiveTabId);
        setTabRevealSignal((signal) => signal + 1);
        return;
      }
    }
    const currentIds = tabMetas.map((tab) => tab.id);
    const targets = ids.filter((id, index) => currentIds.includes(id) && ids.indexOf(id) === index);
    if (targets.length === 0) {
      if (channelIds.length > 0 || replayIds.length > 0) setTabRevealSignal((signal) => signal + 1);
      return;
    }
    if (activeChannelTabIdState !== null) activateChannelTab(null);
    if (activeSubagentReplayTabIdState !== null) activateSubagentReplayTab(null);
    // Task 223: batch close (关闭右侧 / 关闭其他) inherits the fork's single-close
    // semantics (task 162): closing never blocks, active work detaches to the
    // background runtime. The old per-tab ActiveWorkForTab + pendingClose
    // prompt ("stop the task first") was residual upstream behavior that only
    // survived on these two entries; "停止任务并关闭" remains the explicit stop
    // entry in the context menu. Several active tasks all detach — the
    // background chip keeps every one visible and re-openable after completion.
    let detached = 0;
    for (const id of targets) {
      let work: ActiveWorkView | null = null;
      try {
        work = await app.ActiveWorkForTab(id);
      } catch { /* CloseTabWithPolicy re-checks controller state atomically */ }
      if (work && (work.running || work.pendingPrompt || work.jobs.length > 0)) {
        detached += 1;
      }
      const closed = await finishTabClose(id, batchClosePolicy());
      if (!closed) {
        // finishTabClose already surfaced the failure toast; stop the batch so
        // a broken close path cannot cascade through the rest of the list.
        break;
      }
    }
    if (detached > 0) {
      showToast(t("runtime.closedIntoBackground"), "info");
    }
    if (nextActiveTabId && currentIds.includes(nextActiveTabId)) {
      const selected = tabMetas.find((tab) => tab.id === nextActiveTabId);
      setTabMetas((current) => current.map((tab) => ({ ...tab, active: tab.id === nextActiveTabId })));
      void enqueueTabSwitch(nextActiveTabId, selected);
    }
    await refreshTabMetas(undefined, { afterMutation: true });
    setTabRevealSignal((signal) => signal + 1);
  }, [activeChannelTabIdState, activeSubagentReplayTabIdState, closeTransientOverlays, enqueueTabSwitch, finishTabClose, refreshTabMetas, showToast, t, tabMetas]);

  const handleTabsReorder = useCallback(async (ids: string[]) => {
    // tl1441 ①：群聊伪实体不进会话排序链——后端 reorder 只认会话 id，群聊
    // tab 恒追加在条尾（注册表自持）；无群聊参与时行为逐字节等价旧实现。
    // tl1953 r2：子代理回放伪实体同一口径（条尾自持，不进后端排序链）。
    const sessionIds = ids.filter((id) => !isChannelTabId(id) && !isSubagentReplayTabId(id));
    setTabOrderIds(sessionIds);
    setTabMetas((current) => {
      const byId = new Map(current.map((tab) => [tab.id, tab]));
      const ordered = sessionIds.map((id) => byId.get(id)).filter((tab): tab is TabMeta => Boolean(tab));
      return ordered.length === current.length ? ordered : current;
    });
    await reorderTabs(sessionIds);
    await refreshTabMetas(undefined, { afterMutation: true });
    setTabRevealSignal((signal) => signal + 1);
  }, [refreshTabMetas, reorderTabs]);

  const [rewindSignal, setRewindSignal] = useState(0);

  // ── Immediate rewind ──────────────────────────────────────────────────
  // On confirm, call Go prepare+commit immediately. Only after success does
  // the UI truncate the transcript, refresh files, and fill the composer.
  // Real backend undo uses UndoRewindForTab when a transaction id is available.
  const [rewindStatesByTab, setRewindStatesByTab] = useState<Record<string, RewindUndoState>>({});
  const rewindStatesByTabRef = useRef(rewindStatesByTab);
  rewindStatesByTabRef.current = rewindStatesByTab;
  const [rewindCommittingByTab, setRewindCommittingByTab] = useState<Record<string, boolean>>({});
  const rewindState = activeTabId ? rewindStatesByTab[activeTabId] ?? null : null;
  const rewindCommitting = Boolean(activeTabId && rewindCommittingByTab[activeTabId]);

  const setRewindStateForTab = useCallback((tabId: string, nextState: RewindUndoState | null) => {
    if (!tabId) return;
    const next = { ...rewindStatesByTabRef.current };
    if (nextState) next[tabId] = nextState;
    else delete next[tabId];
    rewindStatesByTabRef.current = next;
    setRewindStatesByTab(next);
  }, []);

  const setRewindCommittingForTab = useCallback((tabId: string, committing: boolean) => {
    setRewindCommittingByTab((current) => {
      const next = { ...current };
      if (committing) next[tabId] = true;
      else delete next[tabId];
      return next;
    });
  }, []);

  const handleSessionRevertCommitted = useCallback((sourceTabId: string, outcome: RewindResultView) => {
    if (!sourceTabId || !outcome.ok) return;
    setRewindStateForTab(sourceTabId, {
      turnDiff: 0,
      transactionId: outcome.transactionId,
      undoAvailable: outcome.undoAvailable,
      filesRestored: outcome.written ?? [],
      filesRemoved: outcome.deleted ?? [],
    });
    bumpDockRefresh();
    bumpProjectRevision();
  }, [setRewindStateForTab]);

  const hydratePlaceholderActive = Boolean(
    state.hydrating &&
    state.items.length === 0 &&
    state.hydratePlaceholderItems?.length,
  );
  // tl2144 r3：划选菜单门按功能拆分（纯函数见 lib/selectionMenuGate.ts，
  // 门语义/上游 0152a8ebf5 防跨会话误路由的保留口径在该文件头注释）。
  // 复制通道在协作面（协作中心 hub 两面 + 群聊 tab 叠层）恒通；会话绑定
  // 动作（加入会话/侧查询）仅会话门通过且协作面未激活时挂 props——协作面
  // 激活时底层会话 composer 不可见，动作目标不存在。
  const selectionMenuGateState = selectionMenuGate({
    activeTabId,
    activeTabReadOnly: Boolean(activeTab?.readOnly),
    decisionSurfaceActive: Boolean(decisionSurface),
    sidebarImDetailConnectionActive: Boolean(sidebarImDetailConnection),
    hydratePlaceholderActive,
    collabSurfaceActive: channelSurfaceActive || collabHubOpen,
  });
  const transcriptHydrating = state.hydrating && !state.hydrateHistoryLoaded && !state.items.length;
  const transcriptItems = hydratePlaceholderActive ? state.hydratePlaceholderItems! : state.items;
  const handleLoadOlderHistory = useCallback((targetTurn?: number) => (
    activeTabId ? loadOlderHistory(activeTabId, targetTurn) : Promise.resolve(false)
  ), [activeTabId, loadOlderHistory]);

  // Display items: backend history is authoritative after immediate commit.
  // rewindState only drives the undo banner, not optimistic truncation.
  const displayItems = transcriptItems;
  // Keep a render-level snapshot of the last stable transcript. Navigation
  // starts before the controller swaps activeTabId, so this ref gives the
  // transition layer a synchronous, immutable surface to retain as its
  // background instead of rendering the target tab's empty state.
  if (!runtimeTransitioning) {
    renderedTranscriptSurfaceRef.current = {
      tabId: activeTabId,
      items: displayItems,
      geometrySessionKey: transcriptGeometrySessionKey,
    };
  }
  const visibleTranscriptSurface = runtimeTransitioning && preservedTranscriptSurface
    ? preservedTranscriptSurface
    : null;
  // The secondary pane holds one other tab; toggling the tab already in it closes the
  // split. Focus is deliberately left alone — the two concerns are separate.
  const toggleSplitForTab = useCallback((tabId: string) => {
    // tl1441 ①：群聊 tab 无转录面（数据源是 channel 消息流），不参与分屏。
    // tl1953 r2：子代理回放 tab 同口径（纯读面伪实体，不进分屏机器）。
    if (isChannelTabId(tabId) || isSubagentReplayTabId(tabId)) return;
    setSplitState((current) => {
      const next: SplitState = current.secondaryTabId === tabId
        ? { ...current, secondaryTabId: null }
        : { ...current, secondaryTabId: tabId };
      persistSplitState(next);
      return next;
    });
  }, []);
  // One composer, three targets (task 70, B). "both" starts the two sends in the
  // same tick on purpose: an A/B comparison whose runs are staggered by an await is
  // not comparing the same thing.
  const handleComposerSend = useCallback(async (displayText: string, submitText = displayText, _tabId?: string, _structured?: StructuredInvocationSubmit, refSummary?: string, composerStarted?: number) => {
    const secondary = splitState.secondaryTabId;
    if (secondary && splitTarget === "secondary") {
      await handleSend(displayText, submitText, secondary, undefined, refSummary);
      return;
    }
    if (secondary && splitTarget === "both") {
      await Promise.all([
        handleSend(displayText, submitText, activeTabIdRef.current ?? activeTabId, undefined, refSummary, composerStarted),
        handleSend(displayText, submitText, secondary, undefined, refSummary),
      ]);
      return;
    }
    await handleSend(displayText, submitText, undefined, undefined, refSummary, composerStarted);
  }, [splitState.secondaryTabId, splitTarget, handleSend, activeTabId]);

  // Restart-and-update (task 81 / 129). Empty source dir uses InstallRoot/staging.
  // Confirm restarts immediately; otherwise auto-restart after 3s. Cancel aborts.
  const { confirm: confirmRestartUpdate, dialog: restartUpdateDialog } = useConfirmDialog();

  // Task 36 Phase 1: a remote (GrandCouncil) takeover request used to yield
  // the lease silently; it prompts here now. Task 539 route A: accepting
  // never interrupts the running turn — the desktop yields once the reply
  // finishes.
  // tl1854 R3: the dialog is a VETO window — nobody at the desktop is the
  // normal remote-takeover scenario, so the deadline now means the takeover
  // PROCEEDS: the countdown auto-resolves true (allow) and the un-pressed
  // 拒绝 button stays the only way to stop it. The window rides the event
  // (veto_window_ms, the Go gate's gatewayTakeoverVetoWindow) so the two
  // deadlines match exactly; an auto-accept that lands just before or after
  // the gate's own timeout converges on the same allow outcome, and a stale
  // auto-resolve on an already-timed-out prompt is dropped by the Go side.
  const { confirm: confirmTakeover, dialog: takeoverDialog } = useConfirmDialog();
  useEffect(() => {
    if (typeof window === "undefined" || !window.runtime) return;
    return window.runtime.EventsOn("app:takeover-request", async (data: unknown) => {
      const d = (data ?? {}) as { marker?: string; path?: string; from?: string; veto_window_ms?: string };
      if (!d.marker) return;
      const vetoWindowMs = Number(d.veto_window_ms) > 0 ? Number(d.veto_window_ms) : 10000;
      const accept = await confirmTakeover({
        title: "远程接管请求",
        message: (
          <span>
            设备 <b>{d.from || "远程客户端"}</b> 请求接管会话控制权。
            <br />
            影响范围：接管后<b>当前回复会继续跑完</b>，跑完后自动完成移交，期间本会话不能发送新消息或回退；
            移交完成后该会话在本机进入只读（重启不会残留，其他会话不受影响），重新获取控制权走收回流程。
            <br />
            不做任何操作，倒计时结束后将自动允许接管；点「拒绝」可阻止。
          </span>
        ),
        confirmLabel: "允许接管（不打断当前回复）",
        cancelLabel: "拒绝",
        tone: "danger",
        autoConfirmAfterMs: vetoWindowMs,
      });
      try {
        await app.ResolveTakeoverDecision(d.marker, accept);
      } catch {
        // stale dialog or tearing-down host: the Go side already resolved
        // (tl1854 R3: an unanswered veto window resolves as allow)
      }
    });
  }, [confirmTakeover]);

  // tl1476: rewind preflight dialog. Every live rewind path (message actions
  // and the session-undo hook) funnels through commitRewindWithPreview, which
  // awaits this shared presenter before mutating anything. Unsafe files keep
  // the confirm button disabled; the visible reason list is the explanation.
  const { confirm: confirmRewindPreflight, dialog: rewindPreflightDialog } = useConfirmDialog();
  useEffect(() => {
    registerRewindPreflightPresenter(async (request) => confirmRewindPreflight({
      title: t("rewindPreflight.title"),
      message: <RewindPreflightList files={request.files} />,
      confirmLabel: t("rewindPreflight.confirm", { n: request.files.filter((file) => file.safe).length }),
      cancelLabel: t("rewindPreflight.cancel"),
      wide: true,
      confirmDisabled: request.files.some((file) => !file.safe),
    }));
    return () => registerRewindPreflightPresenter(null);
  }, [confirmRewindPreflight, t]);

  // Task 539: yield lifecycle banner — 让渡中（sticky until settled）、移交完成、
  // 让渡取消、强制接管。The Go side emits app:takeover-yield {kind, path, detail}.
  const [takeoverYieldNotice, setTakeoverYieldNotice] = useState<{
    kind: string;
    path: string;
    detail: string;
    at: number;
  } | null>(null);
  const takeoverYieldNoticeRef = useRef<{ kind: string; path: string; detail: string; at: number } | null>(null);
  useEffect(() => {
    if (typeof window === "undefined" || !window.runtime) return;
    return window.runtime.EventsOn("app:takeover-yield", (data: unknown) => {
      const d = (data ?? {}) as { kind?: string; path?: string; detail?: string };
      if (!d.kind) return;
      const notice = { kind: d.kind, path: d.path || "", detail: d.detail || "", at: Date.now() };
      takeoverYieldNoticeRef.current = notice;
      setTakeoverYieldNotice(notice);
    });
  }, []);
  // tl2189: terminal notices live at most one fold cycle beyond the last user
  // interaction (expand 30s + folded chip 30s; the fold itself is the banner
  // component's concern). User expansion (chip click) re-arms via the tick.
  // yielding stays sticky until the state machine settles (unchanged).
  const [takeoverYieldInteractTick, setTakeoverYieldInteractTick] = useState(0);
  const bumpTakeoverYieldLifetime = useCallback(() => setTakeoverYieldInteractTick((v) => v + 1), []);
  useEffect(() => {
    if (!takeoverYieldNotice) return;
    // 让渡中 sticky; terminal notices self-clear.
    if (takeoverYieldNotice.kind === "yielding") return;
    const timer = window.setTimeout(() => {
      // Only clear if no newer notice arrived while the timer ran.
      if (takeoverYieldNoticeRef.current === takeoverYieldNotice) {
        setTakeoverYieldNotice(null);
      }
    }, 60000);
    return () => window.clearTimeout(timer);
  }, [takeoverYieldNotice, takeoverYieldInteractTick]);

  // Task 210: version picker behind the status-bar restart button. The list
  // comes from the engine (versions/ directory); a failed read — e.g. a dev
  // build that is not a versioned install, or the experiment being off —
  // falls back to the original task-81 confirm flow so nothing is lost.
  const [versionSwitch, setVersionSwitch] = useState<{
    open: boolean;
    versions: VersionEntry[];
    switching: string | null;
    deleting: string | null;
    error: string | null;
  }>({ open: false, versions: [], switching: null, deleting: null, error: null });

  const handleOpenVersionSwitch = useCallback(async () => {
    let versions: VersionEntry[] = [];
    try {
      versions = await app.ListInstalledVersions();
    } catch {
      await handleRestartUpdate();
      return;
    }
    setVersionSwitch({ open: true, versions, switching: null, deleting: null, error: null });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const handleSwitchToVersion = useCallback(async (version: string) => {
    setVersionSwitch((prev) => ({ ...prev, switching: version, error: null }));
    try {
      await app.SwitchToVersion(version);
      // The engine relaunches the process shortly after resolving; nothing to
      // reset here — keep the busy row visible while the app tears down.
    } catch (error) {
      setVersionSwitch((prev) => ({
        ...prev,
        switching: null,
        error: error instanceof Error ? error.message : String(error),
      }));
    }
  }, []);

  // Task 411: per-row delete of a non-active version tree. The dialog owns the
  // confirmation step; this handler re-lists on success so the row disappears
  // without reopening the picker.
  const handleDeleteVersion = useCallback(async (version: string) => {
    setVersionSwitch((prev) => ({ ...prev, deleting: version, error: null }));
    try {
      await app.DeleteInstalledVersion(version);
      const versions = await app.ListInstalledVersions();
      setVersionSwitch((prev) => ({ ...prev, versions, deleting: null }));
    } catch (error) {
      setVersionSwitch((prev) => ({
        ...prev,
        deleting: null,
        error: error instanceof Error ? error.message : String(error),
      }));
    }
  }, []);
  const handleRestartUpdate = useCallback(async () => {
    const ok = await confirmRestartUpdate({
      title: t("status.restartUpdateTitle"),
      message: t("status.restartUpdateConfirmBody"),
      confirmLabel: t("status.restartUpdateConfirm"),
      cancelLabel: t("common.cancel"),
      autoConfirmAfterMs: 3000,
    });
    if (!ok) return;
    try {
      await app.RestartAndUpdate("", "");
    } catch (error) {
      showToast(error instanceof Error ? error.message : String(error), "error");
    }
  }, [confirmRestartUpdate, showToast, t]);

  const visibleTranscriptItems = visibleTranscriptSurface?.items ?? displayItems;
  const visibleTranscriptTabId = visibleTranscriptSurface?.tabId ?? activeTabId;
  const visibleTranscriptGeometryKey = visibleTranscriptSurface?.geometrySessionKey ?? transcriptGeometrySessionKey;
  // 任务 1023 阶段 0：未入档输入（已从检查点恢复）——只读对账 + 就地呈现。
  const unfiled = useUnfiledInputs(visibleTranscriptTabId);
  const [unfiledHandledSeq, setUnfiledHandledSeq] = useState(0);
  // tl1372 判则②：键归一到 recovery 组根路径——fork 换 sessionPath 后已处理
  // 标记跟随父会话（unfiledSessionKeyOf）。
  const unfiledSessionKey = unfiledSessionKeyOf(activeTab?.sessionPath ?? state.meta?.sessionPath ?? visibleTranscriptTabId ?? "");
  const unfiledHandledTurns = useMemo(
    () => readHandledTurns(unfiledSessionKey),
    // unfiledHandledSeq: the banner marks turns handled in localStorage directly;
    // the bump re-reads the set so the in-place cards filter in step.
    [unfiledSessionKey, unfiledHandledSeq],
  );
  const unfiledUnhandledCount = countUnhandled(unfiled.entries, unfiledHandledTurns);
  const unfiledNoticeTitle = t("unfiled.cardTitle");
  const unfiledVisibleItems = useMemo(
    () => withUnfiledNoticeItems(visibleTranscriptItems, unfiled.entries, unfiledHandledTurns, unfiledNoticeTitle),
    [visibleTranscriptItems, unfiled.entries, unfiledHandledTurns, unfiledNoticeTitle],
  );
  // tl1845 恢复表面回读：横幅条目出现 = 对账认为 transcript 缺这轮，但 20261127
  // 实录证明数据常在档（13:39/13:48 两轮检查点/文件/上下文齐全，唯独表面没画，
  // 关 tab 重开才恢复）。条目内容签名变化且表面安静时，走一次 retrySession
  // History（与重开 tab 同一条 hydrate 路径）把文件页画回主流。安静门见
  // shouldSyncSurfaceForUnfiled——turn 活跃/乐观行未落位时绝不换底，等安静后
  // effect 随依赖变化重跑补做；签名保证同一批条目只回读一次，不形成循环。
  const unfiledSyncKey = useMemo(() => unfiledRecoverySyncKey(unfiled.entries), [unfiled.entries]);
  const unfiledSyncQuiet = shouldSyncSurfaceForUnfiled(state, unfiled.entries);
  const unfiledSyncKeyByTabRef = useRef<Record<string, string>>({});
  useEffect(() => {
    const tabId = visibleTranscriptTabId;
    if (!tabId || !unfiledSyncKey) return;
    if (unfiledSyncKeyByTabRef.current[tabId] === unfiledSyncKey) return;
    if (!unfiledSyncQuiet) return;
    unfiledSyncKeyByTabRef.current[tabId] = unfiledSyncKey;
    void retrySessionHistory(tabId);
  }, [unfiledSyncKey, unfiledSyncQuiet, visibleTranscriptTabId, retrySessionHistory]);
  // Task 151 (round 3): the render-side half of a tab switch, for desktop.log. The data
  // layer already reports its own stages (switch-tab `total=0ms` plus a
  // `history fetch skipped reason=local-snapshot` line), so the open question is only how
  // long React takes to put the incoming tab on screen. `render=` is that span: from the
  // render that first observes the new visible tab (before React commits anything) to the
  // layout effect that has finished mutating the DOM. It excludes the browser's
  // layout/paint pass on purpose, which is why it is only comparable between builds when
  // read next to the data-layer lines above (local-snapshot => cached switch, otherwise a
  // rebuild).
  //
  // Scope: this probe describes the SINGLE-surface path. Round 3's per-tab pane residency
  // was reverted (93fe33bc1) — a second mounted Transcript breaks five app-level
  // singletons — so there is deliberately no `panes=`/`resident=` field here: a count of
  // "panes other than the incoming tab" is a constant 1 while switching between two
  // resident tabs and cannot tell a reused pane from a rebuilt one. If residency is ever
  // reintroduced, the field has to come back with a meaning that survives a switch-back
  // (e.g. "the incoming tab already owned a pane"), not this one.
  const paneSwitchSeenRef = useRef<string | undefined>(visibleTranscriptTabId);
  const paneSwitchAtRef = useRef<{ tabId: string; at: number }>({ tabId: "", at: 0 });
  if (paneSwitchSeenRef.current !== visibleTranscriptTabId) {
    paneSwitchSeenRef.current = visibleTranscriptTabId;
    paneSwitchAtRef.current = { tabId: visibleTranscriptTabId ?? "", at: performance.now() };
  }
  useLayoutEffect(() => {
    const started = paneSwitchAtRef.current;
    if (!started.tabId) return;
    paneSwitchAtRef.current = { tabId: "", at: 0 };
    const ms = performance.now() - started.at;
    noteStageTiming(started.tabId, "render:switch", ms);
    reportFrontendLog("session-monitor", "tab switch render", `tab=${started.tabId} render=${Math.round(ms)}ms`);
  }, [visibleTranscriptTabId]);
  const latestGuidanceConsumed = useMemo(() => {
    for (let i = state.items.length - 1; i >= 0; i--) {
      const item = state.items[i];
      if (item.kind === "notice" && item.text.startsWith("↪ ")) {
        return { key: item.id, itemId: item.inboxItemId, text: item.text.slice(2) };
      }
    }
    return null;
  }, [state.items]);
  // Task 336: every injected guidance id, not just the newest notice. The shelf
  // re-filters inbox snapshots with this set after a tab round-trip, so rows
  // whose injection receipt is already in the transcript never come back.
  const consumedGuidanceIds = useMemo(() => consumedGuidanceIdsFromItems(state.items), [state.items]);

  // send wrapper: clear local undo banner state before sending a new turn
  // (new mutation invalidates undo). Rewind itself already committed immediately.
  const commitThenSend = useCallback(async (
    sourceTabId: string,
    displayText: string,
    submitText?: string,
    structured?: StructuredInvocationSubmit,
    initialGoal?: {
      goal: string;
      collaborationMode: CollaborationMode;
      toolApprovalMode: ToolApprovalMode;
    },
    // tl1342②/③: opt-in receipt wait — only the banner resend channel pays
    // the settlement latency; every other caller keeps the historic
    // dispatch-issued resolution.
    awaitReceipt?: boolean,
    // tl2413（批 B）R2/A24：发送现场的气泡内即时摘要（Composer 一次产出），
    // 随乐观行挂载（refSummary 字段），不进模型输入。
    refSummary?: string,
    composerStarted?: number,
  ) => {
    const sourceTab = tabMetas.find((tab) => tab.id === sourceTabId);
    if (!sourceTab) throw new Error(t("composer.workspaceStarting"));
    if (sourceTab.readOnly) throw new Error(t("composer.readOnlyChannel"));
    if (
      sourceTab.ready !== true ||
      (sourceTab.runtime && sourceTab.runtime.phase !== "ready") ||
      sourceTab.startupErr
    ) {
      throw new Error(sourceTab.runtime?.issue?.message || sourceTab.startupErr || t("composer.workspaceStarting"));
    }
    // New turn invalidates the last undo slot.
    if (rewindStatesByTabRef.current[sourceTabId]) {
      setRewindStateForTab(sourceTabId, null);
    }
    return await sendToTab(sourceTabId, displayText, submitText, undefined, structured, initialGoal, awaitReceipt, refSummary, composerStarted);
  }, [sendToTab, setRewindStateForTab, t, tabMetas]);

  const handleTranscriptPrompt = useCallback((text: string) => {
    if (!activeTabId || !controllerReady) return;
    void commitThenSend(activeTabId, text).catch((err) => {
      console.warn("Failed to submit transcript prompt", err);
    });
  }, [activeTabId, commitThenSend, controllerReady]);

  // tl1342③: the unfiled-inputs banner's resend channel. Outcome-aware so the
  // banner only marks an entry handled when the backend accepted (or durably
  // queued) it; a refused resend toasts the reason and the entry stays listed.
  // Success stays toast-silent here — the per-entry card and the bulk summary
  // already give the success feedback, and stacking two info toasts per entry
  // would drown the four-at-once case this whole tl exists for.
  const handleBannerResend = useCallback(async (text: string): Promise<boolean> => {
    const sourceTabId = activeTabId;
    if (!sourceTabId || !controllerReady) {
      showToast(t("composer.workspaceStarting"), "warn");
      return false;
    }
    const strings = {
      sendFailed: t("msg.sendFailed"),
      resendSuccess: t("msg.resendSuccess"),
      resendDegraded: t("msg.resendDegraded"),
    };
    try {
      const outcome = await commitThenSend(sourceTabId, text, undefined, undefined, undefined, true);
      if (outcome?.confirmed) return true;
      const face = describeResendOutcome(outcome, undefined, strings);
      showToast(face.text, face.level);
      return Boolean(outcome?.degraded);
    } catch (error) {
      const face = describeResendOutcome(undefined, error, strings);
      showToast(face.text, face.level);
      return false;
    }
  }, [activeTabId, commitThenSend, controllerReady, showToast, t]);

  const handleDeliveryContinue = useCallback(async () => {
    await continueDelivery({
      tabId: activeTabIdRef.current,
      ready: controllerReady,
      goal: state.meta?.goal,
      activeTabId: () => activeTabIdRef.current,
      resumeGoal: resumeControllerGoalForTab,
      send: (tabId) => recoverDeliveryToTab(tabId, t("notice.deliveryIncompleteContinuePrompt")),
    });
  }, [controllerReady, recoverDeliveryToTab, resumeControllerGoalForTab, state.meta?.goal, t]);
  commitThenSendRef.current = commitThenSend;

  const handleMessageAction = useCallback((turn: number, scope: string) => {
    const sourceTabId = activeTabId;
    if (!sourceTabId || activeTab?.readOnly) return;
    if (hydratePlaceholderActive) return;
    if (scope === "fork") {
      // Fork still goes through the controller (not optimistic).
      rewindForTab(sourceTabId, turn, scope).then((ok) => {
        if (!ok) return;
        void refreshTabMetas(undefined, { afterMutation: true });
        bumpProjectRevision();
      });
      return;
    }

    // Code-only rewind only affects files — no message truncation,
    // no optimistic UI needed.  Execute immediately.
    if (scope === "code") {
      setRewindCommittingForTab(sourceTabId, true);
      void rewindForTabDetailed(sourceTabId, turn, scope).then((outcome) => {
        setRewindCommittingForTab(sourceTabId, false);
        if (!outcome.ok) return;
        setRewindStateForTab(sourceTabId, {
          turnDiff: 0,
          transactionId: outcome.transactionId,
          undoAvailable: outcome.undoAvailable,
          filesRestored: outcome.written ?? [],
          filesRemoved: outcome.deleted ?? [],
        });
        bumpDockRefresh();
        bumpProjectRevision();
      });
      return;
    }

    // Summarize only compresses the conversation log — no files touched,
    // no optimistic UI needed. Execute immediately like code-only rewind.
    if (scope === "summ-from" || scope === "summ-upto") {
      rewindForTab(sourceTabId, turn, scope).then((ok) => {
        if (!ok) return;
        bumpDockRefresh();
        bumpProjectRevision();
      });
      return;
    }

    const items = state.items;
    const hasCheckpointTurns = items.some((it) => it.kind === "user" && it.checkpointTurn != null);
    let boundaryIdx = -1;
    let userCount = 0;
    let targetUserCount = -1;
    for (let i = 0; i < items.length; i++) {
      if (items[i].kind === "user") {
        const item = items[i] as Extract<Item, { kind: "user" }>;
        const matches = hasCheckpointTurns ? item.checkpointTurn === turn : userCount === turn;
        if (matches) {
          boundaryIdx = i;
          targetUserCount = userCount;
          break;
        }
        userCount++;
      }
    }
    if (boundaryIdx < 0) {
      rewindForTab(sourceTabId, turn, scope).then((ok) => {
        if (!ok) return;
        if (scope === "both") {
          bumpDockRefresh();
          bumpProjectRevision();
        }
      });
      return;
    }

    const prevUserCount = items.filter((it) => it.kind === "user").length;
    const turnDiff = prevUserCount - targetUserCount;
    const userItem = items[boundaryIdx]?.kind === "user" ? items[boundaryIdx] as Extract<Item, { kind: "user" }> : undefined;
    const prompt = userItem?.text ?? "";

    // Immediate backend commit — only update UI after success.
    setRewindCommittingForTab(sourceTabId, true);
    void rewindForTabDetailed(sourceTabId, turn, scope).then((outcome) => {
      setRewindCommittingForTab(sourceTabId, false);
      if (!outcome.ok) {
        // Keep conversation/files as-is; notices already carry the reason.
        return;
      }
      const targetTabId = outcome.tabId || sourceTabId;
      setRewindStateForTab(targetTabId, {
        turnDiff: outcome.tabId ? 0 : turnDiff,
        transactionId: outcome.transactionId,
        undoAvailable: outcome.undoAvailable,
        undoTabId: sourceTabId,
        filesRestored: outcome.written ?? [],
        filesRemoved: outcome.deleted ?? [],
      });
      replaceComposerInsert(targetTabId, prompt);
      setRewindSignal((v) => v + 1);
      if (scope === "both" || scope === "code") {
        bumpDockRefresh();
        bumpProjectRevision();
      }
    });
  }, [activeTab?.readOnly, activeTabId, hydratePlaceholderActive, state.items, rewindForTab, rewindForTabDetailed, refreshTabMetas, setRewindStateForTab, setRewindCommittingForTab]);

  const handleEditPrompt = useCallback(async (turn: number, displayText: string, submitText?: string): Promise<boolean> => {
    const sourceTabId = activeTabId;
    if (!sourceTabId || activeTab?.readOnly || !controllerReady || hydratePlaceholderActive || rewindStatesByTabRef.current[sourceTabId] || state.running || state.messageAction != null || state.approval != null || state.ask != null || clearContextPending) return false;
    const next = displayText.trim();
    if (!next) return false;
    const submit = (submitText ?? displayText).trim();
    const hasCheckpointTurns = state.items.some((it) => it.kind === "user" && it.checkpointTurn != null);
    let original = "";
    let userCount = 0;
    for (const item of state.items) {
      if (item.kind !== "user") continue;
      const matches = hasCheckpointTurns ? item.checkpointTurn === turn : userCount === turn;
      if (matches) {
        original = (item.submitText ?? item.text).trim();
        break;
      }
      userCount++;
    }
    const outcome = await rewindForTabDetailed(sourceTabId, turn, "conversation");
    if (!outcome.ok) return false;
    setRewindSignal((v) => v + 1);
    const targetTabId = outcome.tabId || sourceTabId;
    try {
      await sendToTab(targetTabId, next, submit, original);
      return true;
    } catch {
      return false;
    }
  }, [activeTab?.readOnly, activeTabId, clearContextPending, controllerReady, hydratePlaceholderActive, sendToTab, state.approval, state.ask, state.items, state.messageAction, state.running, rewindForTabDetailed]);

  // tl2413（批 B）R3/A26：编辑重发 replay 退化时的第二选择——以新消息仅发送
  // 可见正文。不回退历史、不带隐藏上下文（调用方已保证 submit 无隐藏段），
  // 历史保持原样（原消息与其后回合原封不动）。
  const handleSendVisibleOnly = useCallback(async (displayText: string, submitText: string): Promise<boolean> => {
    const sourceTabId = activeTabId;
    if (!sourceTabId || activeTab?.readOnly || !controllerReady || hydratePlaceholderActive || state.running || state.messageAction != null || state.approval != null || state.ask != null || clearContextPending) return false;
    const next = displayText.trim();
    const submit = submitText.trim();
    if (!next || !submit) return false;
    try {
      await sendToTab(sourceTabId, next, submit, "");
      return true;
    } catch {
      return false;
    }
  }, [activeTab?.readOnly, activeTabId, clearContextPending, controllerReady, hydratePlaceholderActive, sendToTab, state.approval, state.ask, state.messageAction, state.running]);

  // tl1342②: the failed-message resend button's dedicated handler. The old
  // wiring reused handleEditPrompt, whose rewind-first flow is wrong for a
  // FAILED submission (it never entered the backend conversation, so the
  // rewind targets a turn that does not exist and the press died silently
  // — 20261101 现场: 按重发无 loading、无 toast、无错误更新). Contract here:
  // no rewind (nothing to rewind), every refusal path toasts the reason,
  // confirmed resends toast success and drop the stale failed bubble, and
  // the return value drives Message's pending face honestly.
  const handleResendFailedPrompt = useCallback(async (turn: number, displayText: string, submitText?: string): Promise<boolean> => {
    const sourceTabId = activeTabId;
    if (!sourceTabId || !controllerReady || hydratePlaceholderActive) {
      showToast(t("composer.workspaceStarting"), "warn");
      return false;
    }
    if (activeTab?.readOnly) {
      showToast(t("composer.readOnlyChannel"), "warn");
      return false;
    }
    const next = displayText.trim();
    if (!next) {
      showToast(t("msg.sendFailed"), "warn");
      return false;
    }
    try {
      const outcome = await resendFailedToTab(sourceTabId, turn, next, (submitText ?? displayText).trim());
      const face = describeResendOutcome(outcome, undefined, {
        sendFailed: t("msg.sendFailed"),
        resendSuccess: t("msg.resendSuccess"),
        resendDegraded: t("msg.resendDegraded"),
      });
      showToast(face.text, face.level);
      return Boolean(outcome?.confirmed || outcome?.degraded);
    } catch (error) {
      const face = describeResendOutcome(undefined, error, {
        sendFailed: t("msg.sendFailed"),
        resendSuccess: t("msg.resendSuccess"),
        resendDegraded: t("msg.resendDegraded"),
      });
      showToast(face.text, face.level);
      return false;
    }
  }, [activeTab?.readOnly, activeTabId, controllerReady, hydratePlaceholderActive, resendFailedToTab, showToast, t]);

  const openTrash = useCallback(async () => {
    closeTransientOverlays("trash page");
    setHistView(null);
    openPage({ kind: "trash" });
  }, [closeTransientOverlays, openPage]);
  const closeHistory = useCallback(() => {
    closeTransientOverlays("history close");
    setHistView(null);
  }, [closeTransientOverlays]);
  const refreshHistoryView = useCallback(async () => {
    const sessions = await listSessions().catch(() => null);
    if (!sessions) return;
    setHistView((cur) => refreshHistoryProjection(cur, sessions));
  }, [listSessions]);

  const automationLinkRef = useRef<{ intent: number; generation: number } | null>(null);
  useEffect(() => useAppNavigationStore.subscribe((next, previous) => {
    if (next.generation !== previous.generation && automationLinkRef.current) {
      automationLinkRef.current = null;
      noteNavigationIntent();
    }
  }), [noteNavigationIntent]);
  const navigationSeqRef = useRef(0);
  const navigationRunningRef = useRef(false);
  const navigationPendingRef = useRef<PendingDesktopNavigationRequest | null>(null);
  // 任务 1026（fork issue #61）：遮罩超时兜底。begin 后后端导航回调迟迟不返回
  // （锁等待 / hydrate 卡死）时，遮罩会永久悬挂且导航队列被 runningRef 卡死，
  // 后续导航全部进 pending 永不执行——现场只能强退重启两次。超时兜底做两件事：
  // ①清遮罩给出降级视图 + 超时横幅（重试 / 查看诊断 / 关闭）；
  // ②解锁导航队列（seq 前移 + running 复位 + 顶掉 pending）——挂死的旧请求
  // 即使日后返回，latest()/intent 守卫已判其 stale，零 UI 污染。
  const handleNavigationSurfaceTimeout = useCallback((timedOutIntent: number) => {
    recordFrontendDiagnostic("navigation", "navigation.surface-timeout", {
      intent: timedOutIntent,
      timeoutMs: NAVIGATION_SURFACE_TIMEOUT_MS,
    });
    forceUnlockNavigationQueue({ seqRef: navigationSeqRef, runningRef: navigationRunningRef, pendingRef: navigationPendingRef });
    setPreservedTranscriptSurface(null);
    setNavigationSurfaceIntent((current) => settleNavigationSurfaceIntent(current, timedOutIntent));
    setNavigationSurfaceTimedOut(timedOutIntent);
  }, []);
  useNavigationSurfaceTimeoutWatch(navigationSurfaceIntent, handleNavigationSurfaceTimeout);
  const runNavigationRequest = useCallback(async (request: PendingDesktopNavigationRequest) => {
    const latest = () => request.seq === navigationSeqRef.current && isNavigationIntentCurrent(request.navigationIntentSeq);
    if (!latest()) return;
    const refreshLatestTabMetas = async (): Promise<TabMeta[]> => {
      const tabs = asArray(await app.ListTabs().catch(() => [] as TabMeta[]));
      if (latest()) setTabMetas(tabs);
      return tabs;
    };
    const openTopicTarget = async (scope: string, workspaceRoot: string, topicId: string, sessionPath?: string): Promise<TabMeta> => {
      if (singleSurfaceLayout) return activateTopic(scope, workspaceRoot, topicId, sessionPath || "", request.navigationIntentSeq);
      if (sessionPath) return openTopicSession(scope, workspaceRoot, topicId, sessionPath, request.navigationIntentSeq);
      if (scope === "global") return openGlobalTab(topicId, request.navigationIntentSeq);
      return openProjectTab(workspaceRoot, topicId, request.navigationIntentSeq);
    };
    const openBlankTarget = async (scope: string, workspaceRoot: string): Promise<TabMeta> => {
      const root = scope === "project" ? workspaceRoot : "";
      return singleSurfaceLayout
        ? ensureBlankSurface(scope, root, request.navigationIntentSeq)
        : ensureBlankTab(scope, root, request.navigationIntentSeq);
    };

    try {
      if (request.kind === "remote-project") {
        // B3 remote product fix: the mounted App tree supplies this intent's
        // execution (the only RemoteNavigationContext Provider lives in the
        // unmounted a141c4aa1 AppRuntimeView). Sequence mirrors
        // desktopNavigationOwner's remote-project branch: fence -> bridge open
        // -> seed -> remote switch -> reveal -> refresh, with the outcome
        // handed back to the Provider command through the request slot.
        const outcome = request.remoteOutcome;
        const superseded = () => { if (outcome) outcome.value = { status: "cancelled", reason: "superseded" }; };
        try {
          const token = await registeredNavigationIntent(request.navigationIntentSeq);
          if (!latest() || !token) { superseded(); return; }
          const openedTab = await app.OpenRemoteProjectTab(request.remote.hostId, request.remote.workspace, request.options);
          if (!latest()) { superseded(); return; }
          seedActiveTabMeta(openedTab);
          await switchRemoteTab(openedTab, request.navigationIntentSeq);
          if (!latest()) { superseded(); return; }
          setTabRevealSignal((signal) => signal + 1);
          setTranscriptRevealSignal((signal) => signal + 1);
          await refreshLatestTabMetas();
          if (outcome) outcome.value = { status: "completed", value: openedTab };
        } catch (err) {
          console.warn("remote navigation failed", err);
          if (outcome) outcome.value = { status: "failed", error: err };
        }
        return;
      }

      if (request.kind === "topic") {
        const openedTab = await openTopicTarget(request.scope, request.workspaceRoot, request.topicId, request.sessionPath);
        if (!latest()) return;
        seedActiveTabMeta(openedTab);
        const link = automationLinkRef.current;
        if (link?.intent === request.navigationIntentSeq) {
          useAppNavigationStore.getState().returnFromAutomationLink(link.generation);
          automationLinkRef.current = null;
        }
        void refreshLatestTabMetas();
        setTabRevealSignal((signal) => signal + 1);
        setTranscriptRevealSignal((signal) => signal + 1);
        return;
      }

      if (request.kind === "blank") {
        const openedTab = await openBlankTarget(request.scope, request.workspaceRoot);
        if (!latest()) return;
        seedActiveTabMeta(openedTab);
        bumpProjectRevision();
        await refreshLatestTabMetas();
        if (!latest()) return;
        setTabRevealSignal((signal) => signal + 1);
        setTranscriptRevealSignal((signal) => signal + 1);
        return;
      }

      if (request.kind === "isolated-worktree") {
        const result = await createIsolatedWorktree(request.workspaceRoot, request.navigationIntentSeq);
        if (!latest()) return;
        seedActiveTabMeta(result.tab);
        bumpProjectRevision();
        await refreshLatestTabMetas();
        if (!latest()) return;
        showToast(
          result.sourceDirty
            ? t("projectTree.worktreeCreatedDirty", { branch: result.branch })
            : t("projectTree.worktreeCreated", { branch: result.branch }),
          result.sourceDirty ? "warn" : "info",
          { durationMs: result.sourceDirty ? 7000 : 3500 },
        );
        setTabRevealSignal((signal) => signal + 1);
        setTranscriptRevealSignal((signal) => signal + 1);
        return;
      }

      if (request.kind === "sidebar-im") {
        const { connection } = request;
        const target = sidebarImSessionTarget(connection);
        if (!target) {
          if (latest()) showToast(t("sidebar.imWaiting", { name: connection.title }));
          return;
        }
        let openedTab: TabMeta | undefined;
        if (connection.sessionSource === "auto" && target.kind === "path") {
          openedTab = await openBlankTarget(connection.scope, connection.workspaceRoot);
          if (!latest()) return;
          await openChannelSession(target.value, openedTab.id, request.navigationIntentSeq);
        } else if (target.kind === "path") {
          openedTab = await openBlankTarget(connection.scope, connection.workspaceRoot);
          if (!latest()) return;
          await resumeSession(target.value, openedTab.id, request.navigationIntentSeq);
        } else {
          openedTab = await openTopicTarget(connection.scope, connection.workspaceRoot, target.value);
        }
        if (!latest()) return;
        if (openedTab) seedActiveTabMeta(openedTab);
        await refreshLatestTabMetas();
        if (!latest()) return;
        setTabRevealSignal((value) => value + 1);
        setTranscriptRevealSignal((value) => value + 1);
        bumpProjectRevision();
        return;
      }

      const { session } = request;
      const scope = session.scope || (session.workspaceRoot ? "project" : "global");
      let targetTab: TabMeta;
      if (isChannelSession(session)) {
        targetTab = await openBlankTarget(scope === "project" ? "project" : "global", scope === "project" ? session.workspaceRoot || "" : "");
        if (!latest()) return;
        await openChannelSession(session.path, targetTab.id, request.navigationIntentSeq);
      } else if (scope === "project" && session.workspaceRoot && session.topicId) {
        targetTab = await openTopicTarget("project", session.workspaceRoot, session.topicId, session.path);
      } else if (scope === "global" && session.topicId) {
        targetTab = await openTopicTarget("global", "", session.topicId, session.path);
      } else {
        throw new Error(scope === "global" && !session.topicId
          ? t("history.failedOpenSession")
          : (session.topicId ? t("history.missingWorkspaceRoot") : t("history.failedOpenSession")));
      }
      if (!latest()) return;
      seedActiveTabMeta(targetTab);
      setHistView(null);
      void refreshLatestTabMetas();
      setTabRevealSignal((value) => value + 1);
      setTranscriptRevealSignal((value) => value + 1);
    } catch (err: any) {
      if (!latest()) return;
      // remote-project is fully handled inside its own try above; the guard
      // keeps the history-error fallback below from narrowing over it.
      if (request.kind === "remote-project") return;
      if (request.kind === "topic" || request.kind === "blank") {
        console.warn("desktop navigation failed", err);
        showToast(t("history.failedOpenSession"), "error");
        void refreshLatestTabMetas();
        return;
      }
      if (request.kind === "isolated-worktree") {
        console.warn("isolated Delivery workspace creation failed", err);
        showToast(formatActionError("action.worktreeCreate", err), "error", { durationMs: 6000 });
        return;
      }
      if (request.kind === "sidebar-im") {
        console.warn("bot sidebar open failed", err);
        showToast(t("sidebar.imOpenFailed", { name: request.connection.title }));
        return;
      }
      await refreshHistoryView();
      if (!latest() || isMissingSessionError(err)) return;
      setHistView(null);
      const session = request.session;
      const scope = session.scope || (session.workspaceRoot ? "project" : "global");
      if (scope === "project" && session.workspaceRoot) {
        const name = workspaceDisplayName(session.workspaceRoot);
        showToast(t("history.failedOpenProject", { name, path: session.workspaceRoot }));
      } else {
        showToast(err?.message || String(err));
      }
    }
  }, [activateTopic, createIsolatedWorktree, ensureBlankSurface, ensureBlankTab, isNavigationIntentCurrent, openChannelSession, openGlobalTab, openProjectTab, openTopicSession, refreshHistoryView, resumeSession, seedActiveTabMeta, showToast, singleSurfaceLayout, t]);

  const enqueueNavigationWithIntent = useCallback((input: DesktopNavigationIntent, navigationIntentSeq: number): Promise<void> => {
    beginNavigationSurface(navigationIntentSeq);
    return enqueueNavigationRequest(
      { seqRef: navigationSeqRef, runningRef: navigationRunningRef, pendingRef: navigationPendingRef },
      { ...input, navigationIntentSeq } as DesktopNavigationInput,
      async (request) => {
        try {
          await runNavigationRequest(request);
        } finally {
          settleNavigationSurface(request.navigationIntentSeq);
        }
      },
    );
  }, [beginNavigationSurface, runNavigationRequest, settleNavigationSurface]);

  const openAutomationTopic = useCallback((scope: string, workspaceRoot: string, topicId: string) => {
    const intent = noteNavigationIntent();
    automationLinkRef.current = { intent, generation: useAppNavigationStore.getState().generation };
    void enqueueNavigationWithIntent({ kind: "topic", scope, workspaceRoot, topicId }, intent);
  }, [noteNavigationIntent, enqueueNavigationWithIntent]);

  const enqueueNavigation = useCallback((input: DesktopNavigationIntent): Promise<void> => {
    // Any navigation (open topic / new session / resume) leaves the automation
    // view and returns to the chat workspace.
    enterConversation();
    // Invalidate any in-flight activation's stale apply at ENQUEUE time. The
    // queue serializes requests, so a click made while another request runs
    // only advances the controller's navigation epoch when it eventually
    // starts — too late: the running request's ActivateTopic would resolve,
    // pass the controller-local guard, flip the visible tab, and prune the
    // newer surface's cached state (#6613 review).
    const navigationIntentSeq = noteNavigationIntent();
    return enqueueNavigationWithIntent(input, navigationIntentSeq);
  }, [enqueueNavigationWithIntent, noteNavigationIntent, enterConversation]);

  // 任务 552:重开「最近关闭」的标签页——走既有 "topic" 导航(带关闭前快照的
  // sessionPath,与历史/项目树入口同源),成功后剪除由 tabMetas 副作用完成。
  const reopenRecentClosedTab = useCallback((entry: RecentClosedTab) => {
    const { scope, workspaceRoot, topicId, sessionPath } = entry.tab;
    void enqueueNavigation({ kind: "topic", scope, workspaceRoot, topicId, sessionPath });
  }, [enqueueNavigation]);

  // B3 remote product fix: the value RemoteNavigationContext consumers resolve
  // (ProjectTree remote topics, RemoteConnectWizard, RemoteSessionSurface).
  // The unmounted AppRuntimeView Provider serves session.desktopNavigation
  // .openRemoteProject; this tree sources the same execution from its own
  // navigation queue. A request coalesced away or superseded before running
  // resolves as cancelled — consumers already treat that as a silent return,
  // same as the notReady default.
  const openRemoteProjectCommand = useCallback<RemoteNavigationCommand>(async (remote, options) => {
    // Mirror startRemoteNavigation: reveal the chat surface before executing.
    enterConversation();
    const navigationIntentSeq = noteNavigationIntent();
    const remoteOutcome: RemoteNavigationOutcomeSlot = {};
    await enqueueNavigationWithIntent({ kind: "remote-project", remote, options, remoteOutcome }, navigationIntentSeq);
    return remoteOutcome.value ?? { status: "cancelled", reason: "superseded" };
  }, [enterConversation, noteNavigationIntent, enqueueNavigationWithIntent]);

  const openBlankSession = useCallback((scope: string, workspaceRoot: string): Promise<void> =>
    enqueueNavigation({ kind: "blank", scope, workspaceRoot: scope === "project" ? workspaceRoot : "" }),
  [enqueueNavigation]);

  const handleNewTab = useCallback(async () => {
    closeTransientOverlays("new tab");
    setSidebarImDetailConnectionId("");
    // B3: a New Session issued while a remote tab is active opens on that
    // remote workspace (mirror of useSessionNavigationCommands.handleNewTab;
    // the local blank path would silently detach from the remote session).
    if (activeTab?.remote) {
      const outcome = await openRemoteProjectCommand(activeTab.remote, { newSession: true });
      if (outcome.status === "failed") showToast(outcome.error instanceof Error ? outcome.error.message : String(outcome.error), "error");
      return;
    }
    const target = blankSessionTarget();
    await openBlankSession(target.scope, target.workspaceRoot);
  }, [activeTab, blankSessionTarget, closeTransientOverlays, openBlankSession, openRemoteProjectCommand, showToast]);

  // tl1744：问号菜单「问题上报 / 给产品提需求」——发起新会话并在其 composer
  // 预填 gh-issue-submit 调用词。预填是两段式：点击时记录发起前的 tabId 与
  // prompt（此刻新 tab 尚不存在）；activeTabId 变为非发起 tab 时（导航完成）
  // 把 prompt 写进该 tab 的 composer 请求表。不自动发送：新会话 controller
  // 未必就绪（composer 有 workspaceStarting 守卫），且 gh-issue-submit 硬规则
  // 要求用户先看草稿——回车是用户补完描述的自然动作，预填即终态。
  // 残留清场见下方 effect 内注释：请求表不自动清空，残留会让 Composer 重挂载
  // 时二次灌注。
  const helpIssuePromptRef = useRef<{ fromTabId: string; prompt: string } | null>(null);
  const helpIssueInsertedTabRef = useRef<string | null>(null);
  const startGhIssueSession = useCallback((prompt: string) => {
    helpIssuePromptRef.current = { fromTabId: activeTabIdRef.current ?? "", prompt };
    void handleNewTab();
  }, [handleNewTab]);

  // tl2113：导出日志共用动作（帮助菜单 help-export-logs 与调色板 cmd-export-logs 同源）。
  // 不切任何设置页，先弹非阻塞「正在导出日志中」toast，后台调用 Go ExportLogs 打包 zip，
  // 仅在成功后提示路径并经 RevealPath 后台化打开文件管理器定位。
  const exportLogsStateRef = useRef<ExportLogsRunState>({ inFlight: false });
  const exportLogsAction = useCallback(() => {
    void runExportLogs(exportLogsStateRef.current, {
      exportLogs: () => app.ExportLogs(),
      revealPath: (path) => app.RevealPath(path),
      showToast,
      t,
      formatError: formatActionError,
    });
  }, [showToast, t]);

  // tl1744 预填的两段式后半段 + 残留清场。离开已预填的 tab 即刻清请求表——
  // Composer 的去重 ref 是组件内存，重挂载后不认识旧请求 id，不清就是每次
  // 切回该 tab 都把调用词再灌一遍。
  useEffect(() => {
    const inserted = helpIssueInsertedTabRef.current;
    if (inserted && inserted !== activeTabId) {
      clearComposerInsertForTab(inserted);
      helpIssueInsertedTabRef.current = null;
    }
    const pending = helpIssuePromptRef.current;
    if (!pending || !activeTabId || activeTabId === pending.fromTabId) return;
    helpIssuePromptRef.current = null;
    helpIssueInsertedTabRef.current = activeTabId;
    insertComposerIntoTab(activeTabId, pending.prompt);
  }, [activeTabId, insertComposerIntoTab, clearComposerInsertForTab]);

  // 任务546：新建会话「沿用最近会话的目录」。菜单打开时拉取一次候选；
  // 目录失效 ⇒ 回落默认 cwd（等同点「+」）+ 可见 toast 提示，不静默。
  const fetchLastSessionWorkspace = useCallback(async (): Promise<LastSessionWorkspaceInfo | null> => {
    try {
      const info = await app.LatestSessionWorkspace();
      return info?.path ? info : null;
    } catch {
      return null;
    }
  }, []);

  // tl1797：tab 悬停卡片补充数据。TabMeta 直读字段（标题/工作区/运行态/模式）
  // 由 TabBar 自持；这里只拉三样树/遥测数据：
  //   ① ContextUsageForTab——上下文占用+会话成本（desktop/app_tab_status.go:45，
  //      非活跃 tab 有界 2s 读，tl1500 刀①注释明示非护航面）；
  //   ② ListProjectTree——按 topicId/sessionPath 找会话节点，取 lastActivityAt/
  //      turns/modelRef/metaModel（queryCoalesce 白名单内，同一过渡窗共享）；
  //   ③ 努力档——仅活跃会话可得（useController state.effort）；非活跃如实缺席
  //      （卡片不渲染该行，不硬造）。tl2319 语义协调：缺席指「值」缺席——composer
  //      侧值级缺失已改占位恒显（控件不消失），本卡片行仍只认值到位才渲染。
  // 任何一路失败都只降级对应行，不整卡失败。file 型 tab 无会话节点，树查找
  // 返回 undefined（findProjectNodeForTab 内建闸）。
  const fetchTabHoverInfo = useCallback(async (tab: TabMeta): Promise<TabHoverExtra | null> => {
    const [context, tree] = await Promise.all([
      app.ContextUsageForTab(tab.id).catch(() => null),
      app.ListProjectTree().catch(() => [] as ProjectNode[]),
    ]);
    const node = findProjectNodeForTab(tree, tab);
    const effort = tab.id === activeTabId ? state.effort : undefined;
    let effortLabel: string | undefined;
    if (effort?.supported) {
      const rawLevels = effort.options ? effort.options.map((option) => option.id) : (effort.levels ?? []);
      const current = foldEffortCurrent(rawLevels, effort.current || "auto", Boolean(effort.aliasFold));
      effortLabel = current === "auto"
        ? t("common.auto")
        : effort.options?.find((option) => option.id === current)?.name || current;
    }
    return {
      lastActivityAt: node?.lastActivityAt ?? undefined,
      turns: node?.turns ?? undefined,
      modelRef: node?.modelRef ?? undefined,
      metaModel: node?.metaModel ?? undefined,
      effortLabel,
      context: context && context.window > 0
        ? { used: context.used, window: context.window, compactRatio: context.compactRatio, maintenance: context.maintenance }
        : undefined,
      sessionCost: context?.sessionCost,
      sessionCurrency: context?.sessionCurrency,
      sessionCostQuote: context?.sessionCostQuote,
      sessionCostComplete: context?.sessionCostComplete,
      estimated: context?.estimated,
    };
  }, [activeTabId, state.effort, t]);

  // tl1925 I3-5: pre-warm the model display-name registry on startup and on
  // catalog changes so ProjectTree / TabBar / Settings / UsageStats resolve
  // connection and per-model display names even before ModelSwitcher mounts.
  useEffect(() => {
    let alive = true;
    const warm = () => {
      void app.Models?.().then((list) => {
        if (alive) registerModelRefLabels(asArray(list));
      }).catch(() => {});
    };
    warm();
    window.addEventListener("reasonix:model-catalog-changed", warm);
    return () => {
      alive = false;
      window.removeEventListener("reasonix:model-catalog-changed", warm);
    };
  }, []);


  const handleNewTabInWorkspace = useCallback(async (hint: LastSessionWorkspaceInfo) => {
    closeTransientOverlays("new tab in workspace");
    setSidebarImDetailConnectionId("");
    if (!hint.usable) {
      showToast(t("tabBar.lastCwdFallback", { path: hint.path }), "warn", { durationMs: 7000 });
      const target = blankSessionTarget();
      await openBlankSession(target.scope, target.workspaceRoot);
      return;
    }
    await openBlankSession("project", hint.path);
  }, [blankSessionTarget, closeTransientOverlays, openBlankSession, setSidebarImDetailConnectionId, showToast, t]);

  const handleOpenTopic = useCallback((scope: string, workspaceRoot: string, topicId: string, sessionPath?: string): Promise<void> => {
    closeTransientOverlays("open topic");
    setSidebarImDetailConnectionId("");
    return enqueueNavigation({ kind: "topic", scope, workspaceRoot, topicId, sessionPath });
  }, [closeTransientOverlays, enqueueNavigation]);

  const openSidebarImConnectionSession = useCallback((connection: SidebarImConnection): Promise<void> => {
    setSidebarImDetailConnectionId("");
    return enqueueNavigation({ kind: "sidebar-im", connection });
  }, [enqueueNavigation]);

  // 任务 856 ③（⑦消息右键跳转）：协作中心（对话链/群聊）发起的「打开发信方/
  // 收信方会话」信号——查通讯录定位会话 → 走既有「打开会话」导航（与命令面板
  // 同一队列）；查不到（会话已结束/不可达）toast 提示，无新增后端。
  const collabHubDirectoryRef = useRef<Awaited<ReturnType<typeof app.ListAddressableSessions>>>([]);
  useEffect(() => onCollabChatOpenSession((contactId) => {
    void (async () => {
      let rows = collabHubDirectoryRef.current;
      if (!rows.some((r) => r.contactId === contactId)) {
        rows = await app.ListAddressableSessions().catch(() => []);
        collabHubDirectoryRef.current = rows;
      }
      const row = rows.find((r) => r.contactId === contactId);
      if (!row?.topicId) {
        showToast(t("collabHub.jumpFailed", { name: contactId }));
        return;
      }
      void enqueueNavigationWithIntent({
        kind: "topic",
        scope: row.scope === "project" ? "project" : "global",
        workspaceRoot: row.workspaceRoot ?? "",
        topicId: row.topicId,
        sessionPath: row.sessionPath,
      }, noteNavigationIntent());
    })();
  }), [enqueueNavigationWithIntent, noteNavigationIntent, showToast, t]);

  const onResumeSession = useCallback((session: SessionMeta): Promise<void> => {
    // tl 1189：有 turn 在跑时点击会话卡片/命令面板不再被静默吞掉。早先的
    // running 闸（task 70, D 只放开了 split 场景）在经典布局无 split 时依旧
    // 生效，点击毫无反馈——用户无法区分「没反应」和「坏了」。放行是安全的：
    // 后端打开本就幂等（目标已有 tab 原地激活，该 tab 自己的 turn 继续跑；
    // 没有 tab 则新建），turn 的写预留按 tab 隔离，切走不产生写冲突；失败
    // 路径全部落导航队列 catch 的可见 toast（failedOpenProject/failedOpen
    // Session 等），不再有静默分支。单表面布局此前也不设此闸。
    return enqueueNavigation({ kind: "resume-session", session });
  }, [enqueueNavigation]);

  const onRecoveryCreated = useCallback(() => {
    bumpProjectRevision();
    void refreshTabMetas(undefined, { afterMutation: true });
  }, [refreshTabMetas]);
  const onRecoveryLineageChanged = useCallback(() => {
    bumpProjectRevision();
    void refreshHistoryView();
  }, [refreshHistoryView]);

  const openTaskMonitorSession = useCallback(async (tabID: string, taskID: string): Promise<boolean> => {
    if (state.running && !singleSurfaceLayout && !splitTabId) {
      throw new Error(t("history.failedOpenSession"));
    }
    // Claim the navigation epoch before the first Wails await. If the user
    // switches tabs while the task/session lookup is pending, its completion is
    // stale and must not enqueue a newer navigation request.
    const navigationIntentSeq = noteNavigationIntent();
    beginNavigationSurface(navigationIntentSeq);
    let session: SessionMeta | null;
    try {
      session = await resolveTaskMonitorSession({
        tabID,
        taskID,
        intentSeq: navigationIntentSeq,
        isIntentCurrent: isNavigationIntentCurrent,
        openTaskSessionForTab: (sourceTabID, sourceTaskID) => app.OpenTaskSessionForTab(sourceTabID, sourceTaskID),
        listSessionsForTab: async (sourceTabID) => asArray(await app.ListSessionsForTab(sourceTabID)),
        sessionIDFromPath: taskSessionIDFromPath,
      });
    } catch (error) {
      settleNavigationSurface(navigationIntentSeq);
      throw error;
    }
    if (!session) {
      settleNavigationSurface(navigationIntentSeq);
      return false;
    }
    await enqueueNavigationWithIntent({ kind: "resume-session", session }, navigationIntentSeq);
    return isNavigationIntentCurrent(navigationIntentSeq);
  }, [beginNavigationSurface, enqueueNavigationWithIntent, isNavigationIntentCurrent, noteNavigationIntent, settleNavigationSurface, singleSurfaceLayout, state.running, t, splitTabId]);

  // Command palette: ⌘K / Ctrl+K opens a fuzzy navigator over commands and
  // recent sessions. Sessions are snapshotted on open so the list is stable
  // while the palette is up; extension actions follow the same snapshot rule.
  // tl2433：每轮打开持有递增序号，await 返回后仅在序号仍是当前轮时写 store——
  // Esc 关闭后立即重开时，上一轮迟到的响应不得覆盖新一轮的数据快照
  //（组件侧另有 open 边沿初始化门，items 增补不清词不抢焦点）。
  const paletteOpenSeqRef = useRef(0);
  const openPalette = useCallback(async () => {
    closeTransientOverlays("palette open");
    const seq = ++paletteOpenSeqRef.current;
    setPaletteOpen(true);
    const sessions = await listSessions().catch(() => []);
    if (seq !== paletteOpenSeqRef.current) return;
    setPaletteSessions(sessions);
    const extensionActions = await app.ExtensionActions(activeTabIdRef.current ?? "").catch(() => []);
    if (seq !== paletteOpenSeqRef.current) return;
    setPaletteExtensionActions(extensionActions);
  }, [closeTransientOverlays, listSessions, setPaletteExtensionActions]);
  // tl 1101：命令面板内部视图（宫格 / 跳转标签页）。tl 1175：「跳转标签页」
  // 并入会话图墙（同一图墙 + 预置「仅已打开」过滤），面板内第二套渲染退役，
  // 视图固定为宫格。图墙的「仅已打开」预置开关：跳转标签页入口置 true，
  // 「跳转会话」入口置 false（走持久化偏好）。
  const [wallPresetOpenOnly, setWallPresetOpenOnly] = useState(false);
  useGlobalShortcut("commandPalette.open", () => {
    setPaletteOpen((current) => {
      if (!current) void openPalette();
      return !current; // ← fix: toggle the state so the palette actually opens/closes
    });
  }, [openPalette]);
  // tl 1101：跳转标签页（Ctrl+Shift+T）/ 跳转会话（Ctrl+P）。tl 1175：两入口
  // 统一为同一张会话图墙——跳转标签页预置「仅已打开」过滤（图墙自身加载快照，
  // 不再借道命令面板）；跳转会话维持「面板 + 图墙」堆叠（tl 1101 既有形态）。
  // 实验开关关闭时快捷键不注册（与「跳转会话」条目同一条 lab 门控语义，
  // 维持 task 505「switch off → never opens」契约）。tl 1275：Ctrl+P 此前
  // 漏接第 4 参 enabled，与 Ctrl+Shift+T 门控不一致，现对齐全门控。
  useGlobalShortcut("palette.gotoTab", () => {
    setWallPresetOpenOnly(true);
    setSessionWallOpen(true);
  }, []);
  useGlobalShortcut("palette.gotoTopic", () => {
    void openPalette().then(() => {
      setWallPresetOpenOnly(false);
      setSessionWallOpen(true);
    });
  }, [openPalette]);
  useGlobalShortcut("palette.searchQuestions", () => {
    if (!questionSearchEnabled || !activeTabId) return;
    void openPalette().then(() => setQuestionSearchOpen(true));
  }, [openPalette, questionSearchEnabled, activeTabId]);
  useGlobalShortcut("palette.openLab", () => {
    closeTransientOverlays("lab shortcut");
    setSettingsTarget("experimental");
  }, [closeTransientOverlays]);
  // tl1809：命令面板可达主要子面板的快捷键接线。默认键位与三语清单见
  // keyboardShortcuts.ts（SHORTCUT_DEFINITIONS tl1809 块）——注册即自动进
  // 设置「键盘快捷键」列表（可改绑），零新增配置面。幂等约定：
  //   - 页面类（回收站/自动化/设置页签）：已在目标页时早退，不走 openPage
  //     （其 generation 自增会触发页面级重取）；
  //   - 面板类（资源管理器/任务面板/协作中心）：setXxxOpen(true) 天然幂等。
  // tasklist 随命令面板入口同一 lab 门控（开关关 = 快捷键不注册，tl1275
  // 「switch off → never opens」同款契约）。
  useGlobalShortcut("panel.automation", () => {
    if (useAppNavigationStore.getState().page.kind === "automation") return;
    closeTransientOverlays("panel shortcut");
    openPage({ kind: "automation" });
  }, [closeTransientOverlays, openPage]);
  useGlobalShortcut("panel.trash", () => {
    if (useAppNavigationStore.getState().page.kind === "trash") return;
    void openTrash();
  }, [openTrash]);
  useGlobalShortcut("panel.appearance", () => {
    const page = useAppNavigationStore.getState().page;
    if (page.kind === "settings" && page.tab === "appearance") return;
    closeTransientOverlays("panel shortcut");
    setSettingsTarget("appearance");
  }, [closeTransientOverlays, setSettingsTarget]);
  useGlobalShortcut("panel.memory", () => {
    const page = useAppNavigationStore.getState().page;
    if (page.kind === "settings" && page.tab === "memory") return;
    closeTransientOverlays("panel shortcut");
    setSettingsTarget("memory");
  }, [closeTransientOverlays, setSettingsTarget]);
  useGlobalShortcut("panel.models", () => {
    const page = useAppNavigationStore.getState().page;
    if (page.kind === "settings" && page.tab === "models") return;
    closeTransientOverlays("panel shortcut");
    setSettingsTarget("models");
  }, [closeTransientOverlays, setSettingsTarget]);
  useGlobalShortcut("panel.usageStats", () => {
    const page = useAppNavigationStore.getState().page;
    if (page.kind === "settings" && page.tab === "models") return;
    setSettingsFocus((current) => ({
      target: "model-stats",
      requestId: settingsFocusRequestId(current) + 1,
    }));
    closeTransientOverlays("panel shortcut");
    setSettingsTarget("models");
  }, [closeTransientOverlays, setSettingsFocus, setSettingsTarget]);
  useGlobalShortcut("panel.resourceManager", () => setResourcePanelOpen(true));
  useGlobalShortcut("panel.tasklist", () => setTasklistPanelOpen(true));
  useGlobalShortcut("panel.collabHub", () => setCollabHubOpen(true));
  useGlobalShortcut("view.rightDock", () => toggleWorkspacePanel(), [toggleWorkspacePanel]);
  useGlobalShortcut("app.newSession", () => void handleNewTab(), [handleNewTab]);
  useGlobalShortcut("settings.open", () => {
    closeTransientOverlays("settings shortcut");
    setSettingsTarget(useAppNavigationStore.getState().lastSettingsTarget);
  }, [closeTransientOverlays]);
  useGlobalShortcut("tab.close", () => {
    if (managementActive) returnToWorkspace();
    else if (activeTabId) void handleTabClose(activeTabId);
  }, [activeTabId, handleTabClose, managementActive, returnToWorkspace], managementActive || Boolean(activeTabId));
  useGlobalShortcut("shortcuts.show", () => setShortcutsOpen(true));
  // 任务 1102：F1 打开产品文档静态站（命令面板「产品文档」同源，走系统浏览器）。
  useGlobalShortcut("help.docs.open", () => openProductDocs());
  useGlobalShortcut("sidebar.toggle", toggleSidebar, [toggleSidebar], !managementActive);
  // Task 399: Ctrl+F opens the transcript find bar. Yield to code blocks —
  // LineNumberCode owns Ctrl+F inside .code-block__wrap (its capture handler
  // opens the editor search), so the two shortcut domains stay isolated.
  useGlobalShortcut("transcript.find", (event) => {
    if (shouldIgnoreFindShortcutTarget(event.target)) return;
    setTranscriptFindOpen(true);
    setTranscriptFindPulse((value) => value + 1);
  }, []);

  // --- Topic shortcut navigation (Cmd/Ctrl+1-9) ---
  const visibleTopicsRef = useRef<TopicShortcutEntry[]>([]);
  const handleVisibleTopicsChange = useCallback((topics: TopicShortcutEntry[]) => {
    visibleTopicsRef.current = topics;
  }, []);
  const handleNavigateTopic = useCallback((entry: TopicShortcutEntry) => {
    void handleOpenTopic(entry.scope, entry.workspaceRoot, entry.topicId, entry.sessionPath);
  }, [handleOpenTopic]);
  const { showBadges: showTopicBadges } = useTopicShortcuts(!sidebarCollapsed && !managementActive, desktopPlatform);

  // Register Cmd/Ctrl+1-9 shortcuts for topic navigation
  useEffect(() => {
    if (sidebarCollapsed || managementActive) return;
    const onKeydown = (event: globalThis.KeyboardEvent) => {
      const idx = topicShortcutIndexFromEvent(event, desktopPlatform);
      if (idx === null) return;
      event.preventDefault();
      const topics = visibleTopicsRef.current;
      if (idx < topics.length) {
        handleNavigateTopic(topics[idx]);
      }
    };
    document.addEventListener("keydown", onKeydown);
    return () => document.removeEventListener("keydown", onKeydown);
  }, [sidebarCollapsed, managementActive, desktopPlatform, handleNavigateTopic]);

  // tl 1101：命令面板升级为「搜索 + 工作台」——宫格保持（用户明确「图墙比线性
  // 菜单美观、能放更多内容」），按功能重新分 5 组（会话 / 设置与偏好 / 工具与
  // 诊断 / 帮助与支持 / 远程 SSH）+ 最近会话线性列表沿用。快捷键全表校验过与
  // 既有键不冲突（Ctrl+P / Ctrl+Shift+T / Ctrl+Shift+F / Ctrl+Shift+L / F1 /
  // Ctrl+Alt+B 均空闲；Ctrl+K 已归 commandPalette.open，不重复注册）。
  const paletteItems = useMemo<PaletteItem[]>(() => {
    // 会话组：搜索历史提问 / 定时任务。「跳转标签页」与「跳转会话」同为
    // 图墙入口（tl 1175 起它指向会话图墙）——tl2053 B3 撤开关后恒插。
    const sessionCmds: PaletteItem[] = [
      {
        id: "cmd-goto-tab",
        group: t("palette.group.session"),
        title: t("palette.cmd.gotoTab"),
        icon: <Layers size={15} />,
        compact: true,
        shortcutLabel: formatShortcutCombo(defaultShortcutCombo("palette.gotoTab", desktopPlatform), desktopPlatform),
        keywords: ["tab", "tabs", "goto", "标签", "标签页", "跳转"],
        // tl 1175:「跳转标签页」= 打开同一张会话图墙并预置「仅已打开」
        // 过滤；面板内的标签页列表视图退役（两入口统一，不再维护第二套
        // 渲染）。
        run: () => {
          setWallPresetOpenOnly(true);
          setSessionWallOpen(true);
        },
      } satisfies PaletteItem,
      {
        id: "cmd-search-questions",
        group: t("palette.group.session"),
        title: t("palette.cmd.searchQuestions"),
        icon: <ListTree size={15} />,
        compact: true,
        shortcutLabel: formatShortcutCombo(defaultShortcutCombo("palette.searchQuestions", desktopPlatform), desktopPlatform),
        keywords: ["question", "questions", "search", "history", "提问", "搜索", "历史"],
        run: () => {
          if (!questionSearchEnabled || !activeTab?.id) return;
          setQuestionSearchOpen(true);
        },
      },
      {
        id: "cmd-automation",
        group: t("palette.group.session"),
        title: t("heartbeat.scheduler"),
        icon: <AlarmClock size={15} />,
        compact: true,
        shortcutLabel: formatShortcutCombo(defaultShortcutCombo("panel.automation", desktopPlatform), desktopPlatform),
        keywords: ["automation", "定时", "自动化", "调度"],
        run: () => openPage({ kind: "automation" }),
      },
    ];
    // 设置与偏好组：设置 / 外观 / 记忆 / 模型 / 实验室 / 恢复默认。
    const settingsCmds: PaletteItem[] = [
      { id: "cmd-settings", group: t("palette.group.settings"), title: t("palette.cmd.settings"), icon: <SettingsIcon size={15} />, compact: true, shortcutLabel: formatShortcutCombo(defaultShortcutCombo("settings.open", desktopPlatform), desktopPlatform), keywords: ["settings", "设置"], run: () => setSettingsTarget(useAppNavigationStore.getState().lastSettingsTarget) },
      { id: "cmd-appearance", group: t("palette.group.settings"), title: t("palette.cmd.appearance"), icon: <Palette size={15} />, compact: true, shortcutLabel: formatShortcutCombo(defaultShortcutCombo("panel.appearance", desktopPlatform), desktopPlatform), keywords: ["theme", "appearance", "外观", "主题"], run: () => setSettingsTarget("appearance") },
      { id: "cmd-memory", group: t("palette.group.settings"), title: t("palette.cmd.memory"), icon: <Brain size={15} />, compact: true, shortcutLabel: formatShortcutCombo(defaultShortcutCombo("panel.memory", desktopPlatform), desktopPlatform), keywords: ["memory", "记忆"], run: () => setSettingsTarget("memory") },
      { id: "cmd-models", group: t("palette.group.settings"), title: t("palette.cmd.models"), icon: <Cpu size={15} />, compact: true, shortcutLabel: formatShortcutCombo(defaultShortcutCombo("panel.models", desktopPlatform), desktopPlatform), keywords: ["model", "模型"], run: () => setSettingsTarget("models") },
      {
        id: "cmd-lab",
        group: t("palette.group.settings"),
        title: t("palette.cmd.lab"),
        icon: <FlaskConical size={15} />,
        compact: true,
        shortcutLabel: formatShortcutCombo(defaultShortcutCombo("palette.openLab", desktopPlatform), desktopPlatform),
        keywords: ["lab", "experiment", "experimental", "实验室", "实验"],
        run: () => setSettingsTarget("experimental"),
      },
      {
        id: "cmd-theme-reset",
        group: t("palette.group.settings"),
        title: t("settings.themeLibrary.reset"),
        icon: <Palette size={15} />,
        compact: true,
        keywords: ["theme", "reset", "default", "恢复默认", "主题"],
        run: () => {
          void app.ResetThemePack()
            .then(() => {
              clearThemePack();
              notice(t("settings.themeReset"));
            })
            .catch((err) => showToast(formatActionError("action.themeReset", err), "error"));
        },
      },
    ];
    // 工具与诊断组：使用统计 / 终端 / 重载运行时 / 工作流面板 / 回收站。
    const toolsCmds: PaletteItem[] = [
      {
        id: "cmd-usage-stats",
        group: t("palette.group.tools"),
        title: t("palette.cmd.usageStats"),
        icon: <BarChart3 size={15} />,
        compact: true,
        shortcutLabel: formatShortcutCombo(defaultShortcutCombo("panel.usageStats", desktopPlatform), desktopPlatform),
        keywords: ["usage", "stats", "statistics", "用量", "统计"],
        run: () => {
          // tl1791：focus 联合新增 lab 变体（无 requestId 字段）——判重读数改
          // in 窄化，联合扩员不再破坏此处递增。
          setSettingsFocus((current) => ({
            target: "model-stats",
            requestId: settingsFocusRequestId(current) + 1,
          }));
          setSettingsTarget("models");
        },
      },
      { id: "cmd-terminal", group: t("palette.group.tools"), title: t("rightDock.terminal"), icon: <TerminalSquare size={15} />, compact: true, shortcutLabel: formatShortcutCombo(defaultShortcutCombo("terminal.toggle", desktopPlatform), desktopPlatform), keywords: ["terminal", "shell", "终端"], run: () => toggleTerminalPanel() },
      // tl1773：命令面板「任务中心」入口观察期隐藏（2026-12-23 到期）——底层
      // setTasksOpen 与任务面板零改动；恢复入口取本行删除的 feat-tl1773b commit 反向。
      { id: "cmd-right-dock", group: t("palette.group.tools"), title: t("palette.cmd.toggleRightDock"), icon: <PanelRight size={15} />, compact: true, shortcutLabel: formatShortcutCombo(defaultShortcutCombo("view.rightDock", desktopPlatform), desktopPlatform), keywords: ["right", "dock", "panel", "右", "面板", "工作区"], run: () => toggleWorkspacePanel() },
      {
        id: "cmd-reload-runtime",
        group: t("palette.group.tools"),
        title: t("palette.cmd.reloadRuntime"),
        icon: <RotateCw size={15} />,
        compact: true,
        keywords: ["reload", "runtime", "重载", "运行时"],
        run: () => {
          const tabID = activeTab?.id;
          if (!tabID) return;
          // Success/queued feedback arrives as a tab notice; only hard failures need a toast.
          void app.ReloadRuntime(tabID).catch((err) => showToast(formatActionError("palette.cmd.reloadRuntime", err), "error"));
        },
      },
      { id: "cmd-trash", group: t("palette.group.tools"), title: t("palette.cmd.trash"), icon: <Trash2 size={15} />, compact: true, shortcutLabel: formatShortcutCombo(defaultShortcutCombo("panel.trash", desktopPlatform), desktopPlatform), keywords: ["trash", "回收站"], run: () => void openTrash() },
      // tl1456：资源管理器（内存总览 + 本产品形态进程表）。追加式注册，
      // 不动既有项顺序。
      {
        id: "cmd-resource-manager",
        group: t("palette.group.tools"),
        title: t("palette.cmd.resourceManager"),
        icon: <Cpu size={15} />,
        compact: true,
        shortcutLabel: formatShortcutCombo(defaultShortcutCombo("panel.resourceManager", desktopPlatform), desktopPlatform),
        keywords: ["resource", "manager", "memory", "process", "资源", "管理器", "内存", "进程"],
        run: () => setResourcePanelOpen(true),
      },
      // 任务 1102：命令面板「产品文档」——打开产品文档静态站（GitHub Pages）。
      // 与 F1 快捷键（help.docs.open）同源，都走 openProductDocs()。
      {
        id: "cmd-product-docs",
        group: t("palette.group.commands"),
        title: t("palette.cmd.productDocs"),
        icon: <BookOpen size={15} />,
        compact: true,
        keywords: ["docs", "documentation", "help", "manual", "文档", "帮助", "说明书"],
        run: () => openProductDocs(),
      },
      // tl1462：协作中心接入命令面板（Ctrl+K 是键盘主入口，此前只有侧栏左下
      // 角图标入口且纯键盘用户不可达）。两处与侧栏入口严格同源：
      //   - tl1741：入口 lab 门控随撤开关删除（协作中心常显）；
      //   - 同一打开函数 setCollabHubOpen（CollabHubPanel 模块单例，侧栏
      //     图标 onClick 用的就是它），不复制逻辑。
      // 追加在 toolsCmds 字面量末尾（tl1456 资源管理器同组并行加项，追加式便于
      // 主会话合并）。
        // tl1746 撤开关常开（1870）：任务面板接入命令面板（Ctrl+K 搜「任务/面板/
      // tasklist」直达）——入口门控随开关拆除，本项恒进面板；打开函数 =
      // setTasklistPanelOpen（与挂载点同源）。
      ...([
            {
              id: "cmd-tasklist-panel",
              group: t("palette.group.tools"),
              title: t("palette.cmd.tasklistPanel"),
              icon: <Activity size={15} />,
              compact: true,
              shortcutLabel: formatShortcutCombo(defaultShortcutCombo("panel.tasklist", desktopPlatform), desktopPlatform),
              keywords: ["tasklist", "panel", "tasks", "task", "任务", "任务面板", "面板", "看板"],
              run: () => setTasklistPanelOpen(true),
            } satisfies PaletteItem,
          ]),
      {
        id: "cmd-collab-hub",
        group: t("palette.group.tools"),
        title: t("palette.cmd.collabHub"),
        icon: <MessagesSquare size={15} />,
        compact: true,
        shortcutLabel: formatShortcutCombo(defaultShortcutCombo("panel.collabHub", desktopPlatform), desktopPlatform),
        keywords: ["collab", "hub", "collaboration", "mail", "letter", "chat", "group", "notification", "协作", "协作中心", "信件", "聊天", "群聊", "通知", "通知中心"],
        run: () => setCollabHubOpen(true),
      } satisfies PaletteItem,
    ];
    // 帮助与支持组（tl 1101 新增）：产品文档 / 问题反馈 / 提需求 / 提交漏洞 /
    // 关于·版本 / 导出日志 / 打开日志目录。跳转目标走 GitHub 仓库对应入口
    //（fork 的 README 指向 esengine/DeepSeek-Reasonix；导出日志/打开日志目录走
    // Go 侧 RevealPath）。
    const helpCmds: PaletteItem[] = [
      // 「产品文档」只保留命令组的 cmd-product-docs（1102，开我们的文档站）；
      // 原帮助组 cmd-docs 开上游已停维护的 README，20261121 去重删除。
      { id: "cmd-feedback", group: t("palette.group.help"), title: t("palette.cmd.feedback"), icon: <MessageSquare size={15} />, compact: true, keywords: ["feedback", "反馈", "意见"], run: () => openExternal("https://github.com/esengine/DeepSeek-Reasonix/issues/new") },
      { id: "cmd-feature-request", group: t("palette.group.help"), title: t("palette.cmd.featureRequest"), icon: <Lightbulb size={15} />, compact: true, keywords: ["feature", "request", "需求", "建议"], run: () => openExternal("https://github.com/esengine/DeepSeek-Reasonix/issues/new?template=feature_request.md") },
      { id: "cmd-report-bug", group: t("palette.group.help"), title: t("palette.cmd.reportBug"), icon: <Bug size={15} />, compact: true, keywords: ["bug", "report", "漏洞", "报告"], run: () => openExternal("https://github.com/esengine/DeepSeek-Reasonix/issues/new?template=bug_report.md") },
      {
        id: "cmd-about",
        group: t("palette.group.help"),
        title: t("palette.cmd.about"),
        icon: <Info size={15} />,
        compact: true,
        keywords: ["about", "version", "版本", "关于"],
        run: () => setSettingsTarget("updates"),
      },
      {
        id: "cmd-export-logs",
        group: t("palette.group.help"),
        title: t("palette.cmd.exportLogs"),
        icon: <FileDown size={15} />,
        compact: true,
        keywords: ["log", "logs", "export", "日志", "导出"],
        // tl2113：后台打包日志 zip 并经 RevealPath 后台化打开文件管理器（不切设置页）。
        run: () => exportLogsAction(),
      },
      {
        id: "cmd-open-log-dir",
        group: t("palette.group.help"),
        title: t("palette.cmd.openLogDir"),
        icon: <FolderOpen size={15} />,
        compact: true,
        keywords: ["log", "dir", "folder", "日志", "目录"],
        // 打开日志目录：复用 Go 侧 RevealPath（后台化打开，explorer 不阻塞）。
        run: () => void app.RevealPath(topicbarLogDirectory).catch((err) => showToast(formatActionError("palette.cmd.openLogDir", err), "error")),
      },
    ];
    const sessionItems: PaletteItem[] = paletteSessions.slice(0, 12).map((s) => ({
      id: `sess-${s.path}`,
      group: t("palette.group.sessions"),
      title: paletteSessionDisplayTitle(s, t("history.emptySession")),
      hint: paletteSessionHint(s),
      keywords: paletteSessionKeywords(s),
      meta: formatDayLabel(sessionActivityTime(s), t),
      badge: t(s.turns === 1 ? "history.turnOne" : "history.turnOther", { n: s.turns }),
      run: () => void onResumeSession(s),
    }));
    const remoteItems: PaletteItem[] = remoteHosts.map((host) => {
      const status = remoteStatuses[host.id];
      const connected = status?.state === "connected" || status?.state === "degraded";
      const target = `${host.user ? `${host.user}@` : ""}${host.host}${host.port && host.port !== 22 ? `:${host.port}` : ""}`;
      return {
        id: `remote-${host.id}`,
        group: t("palette.group.remote"),
        title: connected
          ? t("palette.remote.open", { host: host.label })
          : t("palette.remote.connect", { host: host.label }),
        hint: host.defaultWorkspace || target,
        icon: <Server size={15} />,
        keywords: ["ssh", "remote", "远程", "连接", host.label, host.host],
        run: () => {
          if (connected) openRemoteWorkspaceFromStatus(host);
          else connectAndOpenRemoteWorkspace(host);
        },
      };
    });
    const extensionItems: PaletteItem[] = paletteExtensionActions.map((action) => ({
      id: `ext-${action.slash}`,
      group: t("palette.group.extensions"),
      title: action.description || action.slash,
      hint: action.slash,
      icon: <Puzzle size={15} />,
      keywords: ["extension", "扩展", action.plugin, action.action, action.slash],
      run: () => {
        const tabID = activeTab?.id;
        if (!tabID) return;
        // The extension's result message is user-facing feedback; only hard
        // failures need an error toast.
        void app.InvokeExtensionAction(tabID, action.slash, {})
          .then((message) => {
            if (message) showToast(message, "info");
          })
          .catch((err) => showToast(formatActionError("action.extensionRun", err), "error"));
      },
    }));
    // tl 1101 分组后沿用 lab 门控插条（task 505）；tl1741：工作流面板插条
    // 随撤开关退役——面板入口常显，直接追加（sessionWall 插条保留）。
    const cmdsWithWorkflow = insertSessionWallEntry(
      [
        ...sessionCmds,
        ...settingsCmds,
        ...toolsCmds,
        ...helpCmds,
        ...extensionItems,
        ...remoteItems,
        ...sessionItems,
      ],
      // tl2053 B3：会话图墙恒开——palette 插条 enabled 钉死 true（撤开关波遗漏实参
      // 由出包 build2 全量 tsc 拦截收账；增量缓存曾掩盖该失配，见台账判例）。
      true,
      {
        id: "cmd-session-wall",
        group: t("palette.group.session"),
        title: t("palette.cmd.sessionWall"),
        icon: <LayoutGrid size={15} />,
        compact: true,
        shortcutLabel: formatShortcutCombo(defaultShortcutCombo("palette.gotoTopic", desktopPlatform), desktopPlatform),
        expandable: true,
        expand: () => {
          setWallPresetOpenOnly(false);
          setSessionWallOpen(true);
        },
        keywords: ["session", "wall", "jump", "sessions", "跳转", "会话", "图墙"],
        run: () => {
          reportFrontendLog("sessionWall", "open requested", "palette entry");
          setWallPresetOpenOnly(false);
          setSessionWallOpen(true);
        },
      },
    );
    cmdsWithWorkflow.push({
      id: "cmd-workflow-panel",
      group: t("palette.group.tools"),
      title: t("palette.cmd.workflowPanel"),
      icon: <GitBranch size={15} />,
      compact: true,
      keywords: ["workflow", "dag", "flow", "工作流", "流程图", "编排"],
      run: () => {
        reportFrontendLog("workflowPanel", "open requested", "palette entry");
        setWorkflowPanelOpen(true);
      },
    } as (typeof cmdsWithWorkflow)[number]);
    return cmdsWithWorkflow;
  }, [t, paletteSessions, paletteExtensionActions, remoteHosts, remoteStatuses, activeTab?.id, handleNewTab, openTrash, onResumeSession, openRemoteWorkspaceFromStatus, connectAndOpenRemoteWorkspace, openRightDockMode, showToast, questionSearchEnabled, desktopPlatform, exportLogsAction]);
  // Delete / rename act on disk, then re-fetch so the panel reflects the change.
  const onDeleteSession = useCallback(
    async (path: string) => {
      if (state.running) return;
      try {
        await deleteSession(path);
      } catch {
        await refreshHistoryView();
        return;
      }
      // Local state removal: filter the deleted session out of the current
      // history view instead of re-fetching the full list from the backend.
      setHistView((cur) =>
        cur === null || cur.kind !== "history"
          ? cur
          : { ...cur, sessions: cur.sessions.filter((s) => s.path !== path) },
      );
    },
    [state.running, deleteSession, refreshHistoryView],
  );
  const onRenameHistorySession = useCallback(
    async (session: SessionMeta, title: string) => {
      if (state.running) return;
      if (session.topicId) {
        await app.RenameTopic(session.topicId, title);
        // tl1413b: same receipt consumption as renameTopic — the history panel
        // refreshes itself locally below, but the sidebar tree needs the patch
        // to paint the new label before the changed-v2 round-trip.
        pushTopicTitlePatch(session.topicId, title.trim());
      } else {
        await renameSession(session.path, title);
      }
      const sessions = await listSessions();
      setHistView((cur) => refreshHistoryProjection(cur, sessions));
    },
    [pushTopicTitlePatch, state.running, renameSession, listSessions],
  );
  // Workspace: open the folder chooser and switch projects. The hook resets the
  // transcript and refreshes meta on a pick. A cancel is a no-op.
  const switchFolder = useCallback(async (path?: string) => {
    enterConversation();
    const navigationIntentSeq = noteNavigationIntent();
    beginNavigationSurface(navigationIntentSeq);
    try {
      const picked = path === undefined
        ? await pickWorkspace(navigationIntentSeq)
        : await switchWorkspace(path, navigationIntentSeq);
      if (!isNavigationIntentCurrent(navigationIntentSeq)) return picked;
      if (picked) {
        bumpProjectRevision();
        await refreshTabMetas(
          () => isNavigationIntentCurrent(navigationIntentSeq),
          { afterMutation: true },
        );
      }
      return picked;
    } finally {
      settleNavigationSurface(navigationIntentSeq);
    }
  }, [enterConversation, beginNavigationSurface, isNavigationIntentCurrent, noteNavigationIntent, pickWorkspace, refreshTabMetas, settleNavigationSurface, switchWorkspace]);

  const refreshProjectsAndTabs = useCallback(async () => {
    bumpProjectRevision();
    const tabs = await refreshTabMetas(undefined, { afterMutation: true });
    if (activeTabId && !tabs.some((tab) => tab.id === activeTabId)) {
      await syncActiveTab(false);
    }
  }, [activeTabId, refreshTabMetas, syncActiveTab]);

  const renameTopic = useCallback(async (topicId: string, title: string) => {
    const nextTitle = title.trim();
    if (!topicId || !nextTitle) return;
    try {
      await app.RenameTopic(topicId, nextTitle);
      // tl1413b: consume the receipt immediately — paint the new label in the
      // sidebar tree the way the tree's own rename entry does, instead of
      // waiting for the changed-v2 round-trip (the refresh below only reloads
      // pinned shells). Same-value repaints are identity-stable, so the
      // tree's own entry (which already painted this title) is unaffected.
      pushTopicTitlePatch(topicId, nextTitle);
      await refreshProjectsAndTabs();
      // #8280: keep the history panel snapshot in sync after in-session renames.
      await refreshHistoryView();
    } catch (err) {
      showToast(formatActionError("action.renameSession", err), "error");
    }
  }, [pushTopicTitlePatch, refreshHistoryView, refreshProjectsAndTabs, showToast]);

  const startActiveTopicRename = useCallback(() => {
    if (!activeTab?.topicId) return;
    topicRenameSkipCommitRef.current = false;
    topicRenameCommitHandledRef.current = false;
    setRenamingTopicId(activeTab.topicId);
    setTopicTitleDraft(activeTab.topicTitle || "");
  }, [activeTab?.topicId, activeTab?.topicTitle]);

  const cancelActiveTopicRename = useCallback(() => {
    topicRenameSkipCommitRef.current = true;
    topicRenameCommitHandledRef.current = true;
    setRenamingTopicId(null);
    setTopicTitleDraft("");
  }, []);

  const commitActiveTopicRename = useCallback(async () => {
    if (topicRenameSkipCommitRef.current) {
      topicRenameSkipCommitRef.current = false;
      topicRenameCommitHandledRef.current = false;
      setRenamingTopicId(null);
      return;
    }
    if (topicRenameCommitHandledRef.current) return;
    topicRenameCommitHandledRef.current = true;
    const topicId = renamingTopicId;
    setRenamingTopicId(null);
    if (!topicId) return;
    const nextTitle = topicTitleDraft.trim();
    if (!nextTitle) return;
    try {
      await renameTopic(topicId, nextTitle);
    } catch {
      /* keep the app usable if a stale topic cannot be renamed */
    }
  }, [renameTopic, renamingTopicId, topicTitleDraft]);

  const sidebarExpandBlocked = false;
  const sidebarToggleTitle = sidebarCollapsed
      ? t("sidebar.expand")
      : t("sidebar.collapse");
  const browserPreviewChrome = typeof window !== "undefined" && !window.runtime;
  const browserMockScenario = browserPreviewChrome ? browserMockScenarioParam() : "";
  const guidanceQueueMockItems = isGuidanceMockScenario(browserMockScenario) ? GUIDANCE_QUEUE_MOCK_ITEMS : undefined;
  const workspacePanelResetWidth = defaultRightDockTreeWidth();
  // tl1426（需求①）：双击复位——子代理详情态回到 1:1 默认（清该态用户指示，
  // 默认公式重新接管、随视口自适应）；其余态维持 workspacePanelResetWidth
  // 既有语义。顺序敏感：先走 setSavedWorkspacePanelWidth（会把当前详情态
  // 宽度入记忆），再覆写该态记忆为目标宽并清指示位。
  const resetWorkspacePanelWidth = useCallback(
    () => {
      setSavedWorkspacePanelWidth(workspacePanelResetWidth);
      const layoutState = useLayoutStore.getState();
      if (layoutState.subagentsDetailWideActive) {
        const target = subagentDetailSplitTargetWidth({
          viewportWidth,
          sidebarWidth,
          sidebarCollapsed,
          resizerWidth: WORKSPACE_RESIZER_WIDTH,
          chatMinWidth: CHAT_MIN_WIDTH,
        });
        layoutState.setSubagentDetailDockWidth(target);
        saveSubagentDetailDockWidth(target);
        layoutState.setSubagentDetailUserWidthActive(false);
        saveSubagentDetailUserWidthActive(false);
      }
    },
    [setSavedWorkspacePanelWidth, sidebarCollapsed, sidebarWidth, viewportWidth, workspacePanelResetWidth],
  );
  const workspacePanelResizeMinWidth = workspacePanelAriaMinWidth(workspacePanelMinWidth, workspacePanelRenderWidth);
  const workspacePanelResizeMaxWidth = workspacePanelAvailableWidth;
  // tl 1101：命令面板入口迁到 tab 栏右侧（AppChrome/TabBar），topicbar 不再显示
  // ⌘K 标签，commandPaletteShortcut 的展示位置随之移到 palette 角标（hover）。
  // Dock collapse/expand toggle. Rendered in the dock's own tools row when the
  // dock is open (its top-right corner), and in the topic bar when closed.
  const dockToggleButton = (
    <Tooltip label={effectiveWorkspacePanelRenderable ? t("rightDock.collapse") : t("rightDock.expand")}>
      <button
        className={[
          "topicbar__chrome-btn",
          "topicbar__chrome-btn--workspace",
          effectiveWorkspacePanelRenderable ? "topicbar__chrome-btn--active" : "",
        ].filter(Boolean).join(" ")}
        type="button"
        onClick={toggleWorkspacePanel}
        aria-label={effectiveWorkspacePanelRenderable ? t("rightDock.collapse") : t("rightDock.expand")}
        aria-pressed={effectiveWorkspacePanelRenderable}
      >
        <PanelRight size={15} />
      </button>
    </Tooltip>
  );
  const topicbarTitle = sidebarImDetailConnection ? t("botDetail.title", { name: sidebarImDetailConnection.title }) : topicDisplayTitle(activeTab);
  const topicbarWorkspaceLabel = sidebarImDetailConnection ? t("botDetail.subtitle") : activeTab ? tabWorkspaceTitle(activeTab) : "";
  const topicbarWorkspacePath = activeTab?.scope === "project" ? activeTab.workspaceRoot || state.meta?.cwd : "";
  const topicbarImSource = activeTab?.scope === "global" && activeTab.topicId ? imTopicSources[activeTab.topicId] : undefined;
  const topicbarImSourceLabel = sidebarImDetailConnection
    ? sidebarImDetailConnection.platformLabel
    : topicbarImSource ? t("msg.fromIm", { source: topicbarImSource.label }) : "";
  const topicbarImSourcePlatform = sidebarImDetailConnection?.platform ?? topicbarImSource?.platform;
  const topicbarSubtitleVisible = Boolean(activeTab?.isolatedWorktree || topicbarImSourceLabel);
  const topicbarSubtitleTitle = sidebarImDetailConnection
    ? [topicbarWorkspaceLabel, topicbarImSourceLabel, sidebarImScopeLabel(sidebarImDetailConnection, t)].filter(Boolean).join(" · ")
    : [topicbarWorkspacePath || topicbarWorkspaceLabel, topicbarImSourceLabel].filter(Boolean).join(" · ");
  const topicbarCanRename = !sidebarImDetailConnection && Boolean(activeTab?.topicId);
  const sidebarWorkbench = desktopLayoutStyle === "workbench";
  // The Wails drag runtime ignores anything with detail !== 1, so a double click
  // on a --wails-draggable region never reaches the OS. Both platforms that hide
  // their native title bar need this handled here.
  const chromeDoubleClickZooms = windowsFramelessChrome || desktopPlatform === "darwin";
  const handleChromeTitlebarDoubleClick = useCallback((event: ReactMouseEvent<HTMLDivElement>) => {
    if (!chromeDoubleClickZooms) return;
    const target = event.target as HTMLElement | null;
    const onChromeSurface = target?.closest(".app-chrome, .topicbar, .workbench-dock__tools, .management-screen__chrome");
    const onMacOSWorkbenchSidebarTitlebar = isMacOSWorkbenchSidebarTitlebar(target, event.clientY, desktopPlatform);
    if (!onChromeSurface && !onMacOSWorkbenchSidebarTitlebar) return;
    if (target?.closest("button, input, textarea, select, a, [role='button'], [role='tab'], .windows-window-controls")) return;
    event.preventDefault();
    void app.ToggleMaximiseMainWindow()
      .then(() => window.setTimeout(syncMainWindowMaximised, 80))
      .catch(() => undefined);
  }, [chromeDoubleClickZooms, desktopPlatform, syncMainWindowMaximised]);
  const appChromeHidden = sidebarWorkbench;
  const workbenchChromeHidden = sidebarWorkbench;
  // 任务 704: the trajectory surface replaces the primary transcript while the
  // lab switch is on and this session's persisted view is "trajectory" — local
  // sessions only (一期), same gate as the topicbar switch.
  const trajectorySurfaceActive = trajectoryViewEnabled && surfaceView === "trajectory"
    && !activeTab?.remote && !sidebarImDetailConnection;
  const primaryTrajectory = trajectorySurfaceActive ? (
    <Suspense fallback={null}>
      <TrajectoryView
        key={visibleTranscriptTabId}
        items={visibleTranscriptItems}
        running={state.running || rewindCommitting}
        hydrating={runtimeTransitioning || transcriptHydrating}
        hasOlderHistory={!runtimeTransitioning && state.historyHasOlder && !rewindState}
        loadingOlderHistory={state.historyOlderLoading}
        olderHistoryExhausted={state.historyOlderExhausted}
        onLoadOlderHistory={handleLoadOlderHistory}
        t={t}
      />
    </Suspense>
  ) : null;
  // tl1953 r2: the ACTIVE replay tab's content binding. The tl1664 "the surface
  // replaces the primary transcript" form is retired — the replay now lives in
  // its own tab (channel-overlay precedent), the primary transcript stays
  // mounted underneath. Live SubagentProgress and live running state still come
  // from the active session directory (same semantics as before; the tab
  // carries its own sessionPath so ended transcripts of other sessions still
  // read through the read bridge). 取数只经薄适配（tl1928r5 落地后只改适配体）。
  const replayDirectoryEntry = useMemo(() => {
    const parsed = subagentReplayTargetFromTabId(activeSubagentReplayTabIdState ?? "");
    if (!parsed) return undefined;
    return subagentDirectory.running.find((entry) => entry.ref === parsed.ref)
      ?? registryRunning.find((entry) => entry.ref === parsed.ref)
      ?? subagentDirectory.ended.find((entry) => entry.ref === parsed.ref);
  }, [activeSubagentReplayTabIdState, subagentDirectory, registryRunning]);
  const activeReplayTab = useMemo(() => {
    const parsed = subagentReplayTargetFromTabId(activeSubagentReplayTabIdState ?? "");
    if (!parsed) return null;
    const entrySnapshot = subagentReplayTabEntries.find((e) => e.sessionPath === parsed.sessionPath && e.ref === parsed.ref);
    const base: SubagentReplayTarget = {
      sessionPath: parsed.sessionPath,
      ref: parsed.ref,
      // 标题/运行态以活动会话目录的最新合成为准（同 rowTitleOfEntry 链）；
      // 目录不可见（tab 指向非活动会话）时回落到打开时刻的快照。
      title: replayDirectoryEntry ? rowTitleOfEntry(replayDirectoryEntry) : entrySnapshot?.title || parsed.ref,
      running: replayDirectoryEntry ? replayDirectoryEntry.running : entrySnapshot?.running ?? false,
    };
    const target: SubagentReplayTarget = replayDirectoryEntry && replayDirectoryEntry.running !== base.running
      ? { ...base, running: replayDirectoryEntry.running }
      : base;
    return {
      target,
      // tl1928 r5（A 支并集解冲突）：per-tab map 与跨 tab live store 各自解析后
      // 按新鲜度合流——父 tab 不活跃 / 父轮已结束时 store 侧仍持有 live 增量，
      // 回放 tab 与另两面不再整段跳出。
      liveProgress: resolveSubagentReplayLiveProgress(
        visibleRuntimeState.subagentLiveProgress,
        { ref: target.ref, callId: replayDirectoryEntry?.callId, itemId: replayDirectoryEntry?.item.id },
        replayDirectoryEntry?.item.subagentProgress,
        subagentLiveStore,
      ),
    };
  }, [activeSubagentReplayTabIdState, replayDirectoryEntry, subagentReplayTabEntries, visibleRuntimeState.subagentLiveProgress, subagentLiveStore]);
  const sidebarClassName = [
    "sidebar",
    sidebarCollapsed ? "sidebar--collapsed" : "",
    sidebarWorkbench ? "sidebar--workbench" : "",
  ].filter(Boolean).join(" ");

  return (
    <ShellExpandProvider>
    <RemoteNavigationContext.Provider value={openRemoteProjectCommand}>
    <UpdaterProvider>
    <ShellHotkeys />
    <TextSizeHotkeys />
      <div
        ref={appRef}
        onDoubleClickCapture={handleChromeTitlebarDoubleClick}
        className={[
        "app",
        `app--${desktopPlatform}`,
        windowsFramelessChrome ? "app--windows-frameless" : "",
        browserPreviewChrome ? "app--browser-preview" : "",
        sidebarWorkbench ? "app--workbench" : "",
        !sidebarWorkbench ? "app--classic" : "",
        uiSettled ? "app--ui-settled" : "",
      ].filter(Boolean).join(" ")}
    >
      <ThemeBackground />
      {sidebarWorkbench && <div className="app__dock-toggle" inert={managementActive}>{dockToggleButton}</div>}
      <div
        ref={layoutRef}
        className={[
          "layout",
          sidebarWorkbench ? "layout--workbench" : "",
          workbenchChromeHidden ? "layout--workbench-chrome-hidden" : "",
          sidebarImDetailConnection ? "layout--statusbar-hidden" : "",
          sidebarCollapsed ? "layout--sidebar-collapsed" : "",
          sidebarResizing ? "layout--resizing layout--sidebar-resizing" : "",
          effectiveWorkspacePanelGridOpen ? "layout--workspace-open" : "",
          workspacePanelOverlay ? "layout--workspace-overlay" : "",
          "layout--terminal-drawer-open",
          terminalPanelOpen ? "layout--terminal-drawer-expanded" : "",
          terminalResizing ? "layout--terminal-resizing" : "",
          workspacePanelOpen && workspacePanelMaximized ? "layout--workspace-maximized" : "",
          workspacePanelResizing ? "layout--resizing layout--workspace-resizing" : "",
        ]
          .filter(Boolean)
          .join(" ")}
        style={layoutStyle}
      >
        {!appChromeHidden && (
          /* tl1191: classic-only lazy chunk (prefetched for classic users, see
             module top). The skeleton reserves the exact grid chrome row so a
             late chunk never shifts layout; the grid row height comes from
             `--app-chrome-height`, not from this element's content. */
          <Suspense fallback={<div className="app-chrome app-chrome--loading" aria-hidden="true" />}>
            <AppChrome
              platform={desktopPlatform}
              browserPreviewChrome={browserPreviewChrome}
              workbenchChrome={sidebarWorkbench}
              tabs={tabsWithReplay}
              activeTabId={chromeActiveTabId}
              revealActiveSignal={tabRevealSignal}
              commandCompact={true}
              sidebarTogglePressed={sidebarTogglePressed}
              sidebarExpandBlocked={sidebarExpandBlocked}
              sidebarCollapsed={sidebarCollapsed}
              sidebarToggleTitle={sidebarToggleTitle}
              workspacePanelMaximized={workspacePanelMaximized}
              workspacePanelRenderable={effectiveWorkspacePanelRenderable}
              workspacePanelLabel={effectiveWorkspacePanelRenderable ? t("rightDock.collapse") : t("rightDock.expand")}
              onToggleSidebar={toggleSidebar}
              onToggleWorkspacePanel={toggleWorkspacePanel}
              onTabChange={(id) => void handleTabChange(id)}
              onTabClose={(id) => void handleTabClose(id)}
              onTabsClose={(ids, nextActiveTabId) => void handleTabsClose(ids, nextActiveTabId)}
              onTabStopAndClose={(id) => void stopAndCloseTab(id)}
              onTabsReorder={(ids) => void handleTabsReorder(ids)}
              onNewTab={() => void handleNewTab()}
              onOpenPalette={() => void openPalette()}
              tabOverview={
              /* tl1191: separate boundary so the overview chunk (racing the
                 chrome chunk) suspends only the overview slot, not the whole
                 header; the trigger button appearing one frame late is
                 invisible, a re-falling header would flash. */
              <Suspense fallback={null}>
                <TabOverviewPanel
                  tabs={tabsWithReplay}
                  activeTabId={chromeActiveTabId}
                  recentClosedTabs={recentClosedTabs}
                  onActivateTab={(id) => void handleTabChange(id)}
                  onCloseTab={(id) => void handleTabClose(id)}
                  onReopenClosedTab={reopenRecentClosedTab}
                  variant={sidebarWorkbench ? "workbench" : "tools"}
                />
              </Suspense>
              }
              splitTabId={splitTabId}
              onToggleSplit={toggleSplitForTab}
              onFetchLastSessionWorkspace={fetchLastSessionWorkspace}
              onNewTabInWorkspace={(hint) => void handleNewTabInWorkspace(hint)}
              onFetchTabHoverInfo={fetchTabHoverInfo}
              logDirectory={topicbarLogDirectory}
              />
          </Suspense>
        )}
        <a className="skip-to-composer" href="#composer-input">
          {t("shortcuts.skipToComposer")}
        </a>

        {/* 任务 826 — hover 展开的边缘热区。仅在「开关开 + 对应侧栏折叠 +
            非管理界面」时渲染：一条全高透明窄条，指针停留经 hook 的 300ms
            防误触延迟后自动展开。开关关 ⇒ 元素不存在（零回归）。
            任务 842 — onMouseDown 让位：热区与 Wails 无边框窗口的边缘缩放
            带重叠，热区内的按下属于 hover 交互，不该触发窗口缩放拖拽。 */}
        {sidebarHoverLeftEnabled && sidebarCollapsed && !managementActive && (
          <div
            className="sidebar-hover-zone sidebar-hover-zone--left"
            aria-hidden="true"
            onMouseEnter={leftSidebarHover.onEnter}
            onMouseDown={clearWailsResizeEdge}
          />
        )}
        {sidebarHoverRightEnabled && !effectiveWorkspacePanelRenderable && !managementActive && (
          <div
            className="sidebar-hover-zone sidebar-hover-zone--right"
            aria-hidden="true"
            onMouseEnter={rightDockHover.onEnter}
            onMouseDown={clearWailsResizeEdge}
          />
        )}

        <aside
          className={sidebarClassName}
          aria-label={t("sidebar.navigation")}
          {...(sidebarHoverLeftEnabled ? { onMouseEnter: leftSidebarHover.onEnter, onMouseLeave: leftSidebarHover.onLeave } : {})}
        >
          {sidebarWorkbench ? (
            <>
              <div className="sidebar__head" aria-hidden={sidebarCollapsed}>
                <div className="sidebar__brand sidebar__brand--workbench">
                  <span role="img" aria-label="Reasonix" className="sidebar__brand-logo sidebar__brand-logo--workbench" />
                </div>
              </div>

              <div className="sidebar__quick-actions">
                <button
                  className="sidebar__quick-action"
                  type="button"
                  onClick={() => {
                    void handleNewTab();
                  }}
                >
                  <MessageSquare size={18} aria-hidden="true" />
                  <span>{t("topbar.newSession")}</span>
                </button>
              </div>
            </>
          ) : (
            <>
              <div className="sidebar__brand" aria-hidden={sidebarCollapsed}>
                <span role="img" aria-label="Reasonix" className="sidebar__brand-logo" />
              </div>

              <button
                className="sidebar__new"
                onClick={() => {
                  void handleNewTab();
                }}
              >
                <SquarePen size={18} />
                <span>{t("topbar.newSession")}</span>
              </button>
            </>
          )}


          <section className="sidebar__section sidebar__section--projects">
            <Suspense fallback={null}><ProjectTree
                activeScope={activeTab?.scope}
                activeWorkspaceRoot={activeTab?.workspaceRoot}
                activeTopicId={activeTab?.topicId}
                activeSessionPath={activeTab?.sessionPath}
                imTopicSources={imTopicSources}
                onOpenTopic={handleOpenTopic}
                onCreateTopic={(scope, workspaceRoot) => openBlankSession(scope, scope === "project" ? workspaceRoot : "")}
                onCreateIsolatedWorktree={(workspaceRoot) => enqueueNavigation({ kind: "isolated-worktree", workspaceRoot })}
                onTopicsChanged={refreshProjectsAndTabs}
                onRenameTopic={renameTopic}
                topicTitlePatch={topicTitlePatch ?? undefined}
                refreshSignal={projectRevision}
                onAddProject={async (path) => {
                  await switchFolder(path);
                }}
                timeFilter={topicTimeFilter}
                onTimeFilterChange={setTopicTimeFilter}
                variant={sidebarWorkbench ? "workbench" : "classic"}
                searchExpanded
                showShortcutBadges={showTopicBadges}
                shortcutPlatform={desktopPlatform}
                onVisibleTopicsChange={handleVisibleTopicsChange}
                logDirectory={topicbarLogDirectory}
              /></Suspense>
          </section>

          <nav className="sidebar__nav sidebar__nav--footer">
              <div className="sidebar__utility-row" aria-label={t("sidebar.utilityActions")}>
                <Tooltip label={t("sidebar.trash")} fill side="top">
                  <button
                    className="sidebar__utility-button"
                    type="button"
                    onClick={(event) => { event.currentTarget.focus({ preventScroll: true }); void openTrash(); }}
                  >
                    <Trash2 size={16} aria-hidden="true" />
                    <span className="sr-only">{t("sidebar.trash")}</span>
                  </button>
                </Tooltip>
                {/* 任务 856 ①（demo v2 定稿）：信件中心 + 群聊两图标融合为一个
                    「协作中心」入口（双视图面板，CollabHubPanel 承载）——工具行
                    5→4 位：回收站 → 协作中心 → 自动化 → 设置。未读徽标沿用
                    320 接线（信件未读仍是入口主信号）。tl1741：collabHub 实验
                    室开关随撤开关退役——入口常显。 */}
                {(
                <Tooltip label={t("sidebar.collabHub")} fill side="top">
                  <button
                    className="sidebar__utility-button"
                    type="button"
                    onClick={(event) => { event.currentTarget.focus({ preventScroll: true }); setCollabHubOpen(true); }}
                  >
                    <MessagesSquare size={16} aria-hidden="true" />
                    {/* 任务 320 遗留 #1：未读徽标（>0 才渲染；>99 折叠为 99+）。 */}
                    {collabInboxUnread > 0 && (
                      <span className="sidebar__utility-badge" aria-hidden="true">
                        {collabInboxUnread > 99 ? "99+" : collabInboxUnread}
                      </span>
                    )}
                    <span className="sr-only">{t("sidebar.collabHub")}{collabInboxUnread > 0 ? ` (${collabInboxUnread})` : ""}</span>
                  </button>
                </Tooltip>
                )}
                <Tooltip label={t("heartbeat.scheduler")} fill side="top">
                  <button
                    className="sidebar__utility-button"
                    type="button"
                    onClick={(event) => { event.currentTarget.focus({ preventScroll: true }); openPage({ kind: "automation" }); }}
                  >
                    <AlarmClock size={16} aria-hidden="true" />
                    <span className="sr-only">{t("heartbeat.scheduler")}</span>
                  </button>
                </Tooltip>
                <Tooltip label={t("topbar.settings")} fill side="top">
                  <button
                    className="sidebar__utility-button"
                    type="button"
                    onClick={(event) => {
                      event.currentTarget.focus({ preventScroll: true });
                      closeTransientOverlays("sidebar settings button");
                      setSettingsTarget(useAppNavigationStore.getState().lastSettingsTarget);
                    }}
                  >
                    <SettingsIcon size={16} aria-hidden="true" />
                    <span className="sr-only">{t("topbar.settings")}</span>
                  </button>
                </Tooltip>
              </div>
            </nav>
        </aside>
        <button
          className="sidebar-resizer"
          type="button"
          role="separator"
          aria-orientation="vertical"
          aria-label={t("sidebar.resize")}
          aria-valuemin={sidebarResizeMinWidth}
          aria-valuemax={SIDEBAR_MAX_WIDTH}
          aria-valuenow={sidebarRenderWidth}
          onPointerDown={startSidebarResize}
          onKeyDown={resizeSidebarWithKeyboard}
          onDoubleClick={() => setExpandedSidebarWidth(defaultSidebarWidth())}
        />
        <section className="chat-pane">
          {/* tl1441 ①：群聊 tab 工作区（升级口径：群聊=会话 tab 同型实体、
              数据源换 channel）。激活时以叠层占据会话工作区同位面——顶部栏
              （详情/成员/返回列表）+ 消息流 + 输入区；Go 侧活动会话 tab 与
              其机器不受扰动（会话内容保持挂载，切回即见，零导航成本）。 */}
          {channelSurfaceActive && (() => {
            const ref = channelRefFromTabId(activeChannelTabIdState ?? "");
            if (!ref) return null;
            const entry = channelTabEntries.find((e) => e.ref === ref);
            return (
              <Suspense fallback={<div className="channel-workspace" aria-busy="true" />}>
                <ChannelWorkspacePanel
                  channelRef={ref}
                  fallbackName={entry?.name}
                  onBackToList={() => { activateChannelTab(null); setCollabGroupOpen(true); }}
                  onOpenSession={(contactId) => openSessionFromCollabHub(contactId)}
                  quickCommands={quickCommands}
                  onManageQuickCommands={() => setQuickCommandsManagerOpen(true)}
                />
              </Suspense>
            );
          })()}
          {/* tl1953 r2：子代理回放独立 tab 工作区（channel 叠层同位面先例）。
              回放转录（Surface）+ 邮箱输入（SubagentMailComposer，App.
              SendSubagentMessage 同一通道）组合在 tab 布局里；关闭 = 注册表
              摘除，主区还原为主对话（转录全程保持挂载，未被替换）。 */}
          {subagentReplaySurfaceActive && activeReplayTab && (() => {
            return (
              <Suspense fallback={<div className="subagent-replay-tab" aria-busy="true" />}>
                <SubagentReplayTab
                  target={activeReplayTab.target}
                  liveProgress={activeReplayTab.liveProgress}
                  onReadSubagent={capsuleReadSubagent}
                  onSendMessage={capsuleSendSubagentMessage}
                  onClose={() => closeSubagentReplayTabs([activeSubagentReplayTabIdState ?? ""])}
                />
              </Suspense>
            );
          })()}
          <header className="topicbar">
            {automationReturn && <button className="btn btn--small" type="button" onClick={(event) => { event.currentTarget.focus({ preventScroll: true }); openPage({ kind: "automation" }); }}>{locale === "en" ? "Back to automation" : locale === "zh-TW" ? "返回自動化" : "返回自动化"}</button>}
            {workbenchChromeHidden && (
              <Tooltip label={sidebarToggleTitle}>
                <button
                  className={[
                    "topicbar__chrome-btn",
                    sidebarExpandBlocked ? "topicbar__chrome-btn--blocked" : "",
                    sidebarTogglePressed ? "topicbar__chrome-btn--pressed" : "",
                  ].filter(Boolean).join(" ")}
                  type="button"
                  onClick={sidebarExpandBlocked ? undefined : toggleSidebar}
                  aria-label={sidebarToggleTitle}
                  aria-pressed={!sidebarCollapsed}
                  aria-disabled={sidebarExpandBlocked}
                >
                  <PanelLeft size={15} />
                </button>
              </Tooltip>
            )}
            <div className="topicbar__identity">
              <div className="topicbar__title-row">
                {topicbarEditing ? (
                  <div className="topicbar__title-edit">
                    <input
                      autoFocus
                      className="topicbar__title-input"
                      aria-label={t("topicBar.renameSession")}
                      value={topicTitleDraft}
                      onChange={(event) => setTopicTitleDraft(event.target.value)}
                      onFocus={(event) => event.currentTarget.select()}
                      onKeyDown={(event: KeyboardEvent<HTMLInputElement>) => {
                        if (event.key === "Enter") {
                          event.preventDefault();
                          void commitActiveTopicRename();
                        }
                        if (event.key === "Escape") {
                          event.preventDefault();
                          cancelActiveTopicRename();
                        }
                      }}
                      onBlur={() => void commitActiveTopicRename()}
                    />
                  </div>
                ) : topicbarCanRename ? (
                  <h1 title={topicTitle(activeTab)}>
                    <button
                      className="topicbar__title-button"
                      type="button"
                      onClick={startActiveTopicRename}
                      aria-label={t("topicBar.renameSession")}
                    >
                      {topicbarTitle}
                    </button>
                  </h1>
                ) : (
                  <h1 title={sidebarImDetailConnection ? topicbarTitle : topicTitle(activeTab)}>{topicbarTitle}</h1>
                )}
                {topicbarWorkspaceLabel && (
                  <span className="topicbar__workspace-label" title={topicbarWorkspaceLabel}>
                    {topicbarWorkspaceLabel}
                  </span>
                )}
              </div>
              {topicbarSubtitleVisible && (
                <div className="topicbar__subtitle" title={topicbarSubtitleTitle}>
                  {activeTab?.isolatedWorktree && <WorktreeBadge size={11} />}
                  {activeTab?.isolatedWorktree && (
                    <button
                      type="button"
                      className="topicbar__worktree-btn"
                      onClick={() => setWorktreeMergeTabId(activeTab.id)}
                      title={t("worktree.mergeButtonTooltip")}
                    >
                      <span>{t("worktree.mergeAction")}</span>
                    </button>
                  )}
                  {topicbarImSourcePlatform && (
                    <span className={`topicbar__source-chip topicbar__source-chip--${topicbarImSourcePlatform}`}>
                      {topicbarImSourceLabel}
                    </span>
                  )}
                </div>
              )}
            </div>
            <div className="topicbar__spacer" />
            <div className="topicbar__actions">
              {/* tl 1100: topicbar 右侧只剩「…」——转录|轨迹（任务 704）、搜索、
                  提问搜索、外部打开全部收进 `…` 菜单（1101 再收搜索）；1100 只动
                  分段控件、提问搜索、外部打开三项。 */}
              {!sidebarImDetailConnection && (
                <TopicbarMoreMenu
                  sessionHasContent={sessionHasContent}
                  getSessionMarkdown={getSessionMarkdown}
                  exportSession={(format) => void exportSession(format)}
                  openChangedDock={() => openRightDockMode("changed")}
                  toggleTerminal={toggleTerminalPanel}
                  prefetchTerminal={prefetchTerminalPanel}
                  openSessionSummary={() => setTasksOpen((open) => open ? false : "session")}
                  tasksOpen={Boolean(tasksOpen)}
                  activeTab={activeTab ? { id: activeTab.id, scope: activeTab.scope, topicId: activeTab.topicId, sessionPath: activeTab.sessionPath, topicTitle: activeTab.topicTitle } : undefined}
                  logDirectory={topicbarLogDirectory}
                  surfaceView={
                    trajectoryViewEnabled && Boolean(activeTabId) && !activeTab?.remote && !sidebarImDetailConnection
                      ? { value: surfaceView, setView: setSurfaceView }
                      : undefined
                  }
                  openers={topicbarOpenersView}
                />
              )}
              {tasksOpen && (
                <div className="taskmonitor-popover" role="dialog" aria-label={t("summary.session")}>
                  <Suspense fallback={null}>
                    <TaskMonitorPanel
                      key={`${activeTab?.id || activeTabId || "none"}:${activeTab?.workspaceRoot || "global"}:${activeTab?.sessionPath || ""}:${tasksOpen}`}
                      tabID={activeTab?.id || activeTabId || ""}
                      initialOpen initialScope={tasksOpen || "session"}
                      popover
                      summaryMode
                      onClose={() => setTasksOpen(false)}
                      onOpenSession={openTaskMonitorSession}
                    />
                  </Suspense>
                </div>
              )}
            </div>
          </header>

          {activeTab?.takenOver ? (
            <RemoteReclaimBanner
              tabId={activeTab.id}
              busyTabId={reclaimBusyTab}
              onReclaim={(tabId) => {
                if (reclaimBusyTab) return;
                setReclaimBusyTab(tabId);
                (activeTab.remote ? app.ReclaimRemoteTabSession(tabId) : app.TakeoverSession(tabId, "wait"))
                  .catch((error) => console.warn("[takeover] reclaim failed", error))
                  .finally(() => setReclaimBusyTab(null));
              }}
            />
          ) : null}
          {(() => {
            const blocked = activeLeaseBlockedTab(tabMetas, activeTab?.id ?? activeTabId);
            if (blocked) {
              return (
                <div className="banner banner--error">
                  <span className="banner__msg">{t("topbar.startupError", { msg: blocked.runtime!.issue!.message })}</span>
                  <span className="banner__spacer" />
                  <button type="button" className="btn btn--primary btn--small" onClick={() => setTakeoverDialogTab(blocked.id)}>
                    {t("takeover.bannerButton")}
                  </button>
                </div>
              );
            }
            return state.meta?.startupErr ? (
              <div className="banner banner--error">
                <span className="banner__msg">{t("topbar.startupError", { msg: state.meta.startupErr })}</span>
              </div>
            ) : null;
          })()}
          {/* tl2189: 接管让渡通知——in-flow 挂在 chat-pane 顶（topicbar 之后，
              与 reclaim/启动错误横幅同槽），结构性不再遮 tab 标签条。key 用
              notice.at：每条新通知重置折叠相位。 */}
          {takeoverYieldNotice && (
            <TakeoverYieldBanner
              key={takeoverYieldNotice.at}
              notice={takeoverYieldNotice}
              onExpand={bumpTakeoverYieldLifetime}
            />
          )}
          {takeoverDialogTab ? (
            <Suspense fallback={null}>
              <SessionTakeoverDialog tabId={takeoverDialogTab} onClose={() => setTakeoverDialogTab(null)} />
            </Suspense>
          ) : null}
          {configLoadWarnings.length > 0 && (
            <div className="banner banner--warning banner--actionable">
              <span className="banner__msg" title={configLoadWarnings.join("\n")}>
                {t("config.loadWarning", { msg: configLoadWarnings[0] })}
              </span>
              <span className="banner__spacer" />
              <button
                type="button"
                className="btn btn--secondary btn--small"
                onClick={() => void app.OpenUserConfigPath?.().catch(() => {})}
              >
                {t("config.openConfig")}
              </button>
              <button
                type="button"
                className="btn btn--secondary btn--small"
                onClick={() => {
                  void (async () => {
                    try {
                      const view = await app.ReloadUserConfig?.();
                      reloadConfigWarnings(view?.configWarnings, view?.configWarningsRevision);
                    } catch {
                      /* keep banner */
                    }
                  })();
                }}
              >
                {t("config.reloadConfig")}
              </button>
              <span className="banner__hint">{t("config.doctorHint")}</span>
              <button type="button" className="btn btn--small" onClick={dismissConfigWarnings}>
                {t("updater.dismiss")}
              </button>
            </div>
          )}
          {providerSetupNeeded && !needsOnboarding && (
            <div className="banner banner--warning banner--actionable">
              <span className="banner__msg">{t("onboarding.inlinePrompt")}</span>
              <span className="banner__spacer" />
              <button type="button" className="btn btn--primary btn--small" onClick={() => {
                setSettingsFocus({ target: "model-access" });
                setSettingsTarget("models");
              }}>
                {t("onboarding.configureProvider")}
              </button>
            </div>
          )}

          <UpdateBanner
            enabled={startupUpdateChecksEnabled === true}
            onShowReleaseNotes={() => {
              void openExternal(FORK_CHANGELOG_URL);
            }}
          />

          <main className="main">
            {sidebarImDetailConnection && !runtimeTransitioning ? (
              <SidebarImConnectionDetail
                connection={sidebarImDetailConnection}
                onClose={() => setSidebarImDetailConnectionId("")}
                onOpenSettings={openBotSettings}
                onManageAllowlist={() => openBotAllowlistSettings(sidebarImDetailConnection.connectionId)}
                onOpenSession={() => void openSidebarImConnectionSession(sidebarImDetailConnection)}
              />
            ) : noticePreviewMockEnabled() ? (
              <Suspense fallback={null}>
                <LazyNoticePreviewPanel />
              </Suspense>
            ) : activeTab?.remote ? (
              <Suspense fallback={null}>
                <RemoteSessionSurface tab={activeTab} session={remoteSession} />
              </Suspense>
            ) : (
              <>
                {!runtimeTransitioning && unfiledUnhandledCount > 0 && (
                  <Suspense fallback={null}>
                    <UnfiledInputsBanner
                      key={visibleTranscriptTabId}
                      tabId={visibleTranscriptTabId}
                      sessionKey={unfiledSessionKey}
                      disabled={Boolean(activeTab?.readOnly)}
                      onDraft={insertQuickCommand}
                      onResend={handleBannerResend}
                      onHandled={() => setUnfiledHandledSeq((v) => v + 1)}
                    />
                  </Suspense>
                )}
                {/* tl2024：checkpoint 外部改动漂移提示（meta 无字段/检测关时
                    不挂载——默认视图零改动且首屏不触发其 chunk 加载）。 */}
                {!runtimeTransitioning && state.meta?.sessionCheckpointDrift && (
                  <Suspense fallback={null}>
                    <CheckpointDriftBanner drift={state.meta.sessionCheckpointDrift} />
                  </Suspense>
                )}
                <div className="transcript-navigation-surface" aria-busy={runtimeTransitioning}>
                  <div
                    className="transcript-navigation-content"
                    aria-hidden={runtimeTransitioning || undefined}
                    ref={(node) => {
                      if (!node) return;
                      (node as HTMLElement & { inert?: boolean }).inert = runtimeTransitioning;
                    }}
                  >
                    <div
                      className={splitTabId ? "transcript-split" : "transcript-split transcript-split--closed"}
                      ref={splitContainerRef}
                      style={splitTabId ? ({ "--split-preview-ratio": splitPreviewTier } as CSSProperties) : undefined}
                    >
                      <div className="transcript-split__pane transcript-split__pane--primary">
                                        {/* tl1953 r2: 子代理回放退役出主 pane 替换链（tl1664 旧形态
                                            「回放面 ?? 主转录」会把主对话占用成只读）——回放走独立
                                            tab 叠层（chat-pane 顶部的 SubagentReplayTab），主转录恒
                                            在此挂载。破坏即红钉：tl1953/tl1927 测试静态断言本链不再
                                            含回放面（标识符本身不许再出现在本文件）。 */}
                                        {primaryTrajectory ?? (<Transcript
                      items={unfiledVisibleItems}
                      live={runtimeTransitioning ? undefined : state.live}
                      liveStore={liveStore}
                      subagentLiveProgress={mergedSubagentLiveProgress}
                      activeJobs={activeTabJobs}
                      tabId={visibleTranscriptTabId}
                      geometrySessionKey={visibleTranscriptGeometryKey}
                      footerHeight={footerHeight}
                      questionSearchOpen={questionSearchOpen}
                      onCloseQuestionSearch={() => setQuestionSearchOpen(false)}
                      findOpen={transcriptFindOpen}
                      findPulse={transcriptFindPulse}
                      onCloseFind={() => setTranscriptFindOpen(false)}
                      onPrompt={handleTranscriptPrompt}
                      onDeliveryContinue={() => void handleDeliveryContinue()}
                      onAcceptDelivery={() => void app.AcceptDeliveryToTab(activeTabIdRef.current ?? "")}
                      onOpenChanges={() => openRightDockMode("changed")}
                      onConsolidateRecovery={() => {
                        const path = (activeTab?.sessionPath ?? state.meta?.sessionPath ?? "").trim();
                        if (!path) return;
                        void app.ConsolidateSessionRecoveryCopies(path).then((report) => {
                          if (report?.blockedByDivergence) {
                            showToast(t("recovery.consolidateBlocked"), "warn");
                            return;
                          }
                          // tl1987：主文件由更晚启动的实例重写——默认合并不自动
                          // 盖回；以副本为准走版本面板显式选链，不在这里误报
                          // 「已合并」。
                          if (report?.blockedByNewerGeneration) {
                            showToast(t("recovery.consolidateBlockedNewerGeneration"), "warn");
                            return;
                          }
                          // Copies the merge did not cover keep their own events, and a bare
                          // "merged" toast would imply nothing was left behind. Say how much,
                          // because for a diverged copy that count is work the user still has.
                          const held = (report?.notCoveredDetail ?? []).filter((entry) => entry.unique > 0);
                          if (held.length > 0) {
                            const events = held.reduce((sum, entry) => sum + entry.unique, 0);
                            showToast(`${t("recovery.consolidatedWithLeftovers")} (${held.length} / ${events})`, "warn");
                            return;
                          }
                          showToast(t("recovery.consolidated"), "info");
                        }).catch((error) => {
                          showToast(error instanceof Error ? error.message : String(error), "error");
                        });
                      }}
                      onOpenVerification={openTurnVerification}
                      onViewVersions={() => requestTopicVersionsForSession(tabMetas.find((tab) => tab.id === (visibleTranscriptTabId ?? activeTabId)) ?? activeTab)}
                      onEditPrompt={handleEditPrompt}
                      onResendPrompt={handleResendFailedPrompt}
                      onSendVisibleOnly={handleSendVisibleOnly}
                      onRewind={handleMessageAction}
                      checkpoints={state.checkpoints}
                      actionPending={state.messageAction != null}
                      rewindDisabled={Boolean(activeTab?.readOnly) || !controllerReady || hydratePlaceholderActive || rewindState != null || rewindCommitting || state.running || state.messageAction != null || state.approval != null || state.ask != null || clearContextPending || runtimeTransitioning}
                      running={state.running || rewindCommitting}
                      turnStartAt={state.turnStartAt}
                      finalizeStall={state.finalizeStall}
                      contentRevision={state.historyLayoutRevision}
                      welcomeVariant="default"
                      rewindSignal={rewindSignal}
                      revealSignal={transcriptRevealSignal}
                      hydrating={runtimeTransitioning || transcriptHydrating}
                      hasOlderHistory={!runtimeTransitioning && state.historyHasOlder && !rewindState}
                      historyStartTurn={state.historyStartTurn} historySessionPath={state.meta?.sessionPath}
                      historyTotalTurns={state.historyTotalTurns}
                      loadingOlderHistory={state.historyOlderLoading}
                      olderHistoryError={state.historyOlderError}
                      olderHistoryExhausted={state.historyOlderExhausted}
                      onLoadOlderHistory={handleLoadOlderHistory}
                      invocationMetadata={visibleTranscriptTabId ? invocationMetadataByTab[visibleTranscriptTabId] : undefined}
                    />)}
                      </div>
                      {/* Secondary pane (task 70). Only the per-pane props are passed:
                          everything else on TranscriptProps has a default, and the
                          remaining call sites' values are the primary tab's own state. */}
                      {splitTabId && (
                        <>
                          {/* Task 247: the resize handle between the panes.
                              Dragging snaps to the fixed preview tiers and a
                              right-click opens the tier selector; the choice
                              persists under the intrusion semantics (preview
                              width = container width × tier). */}
                          <div
                            className="transcript-split__divider"
                            role="separator"
                            aria-orientation="vertical"
                            aria-label={t("splitView.resizeDivider")}
                            aria-valuenow={Math.round(splitPreviewTier * 100)}
                            aria-valuemin={40}
                            aria-valuemax={60}
                            onPointerDown={beginSplitDividerDrag}
                            onContextMenu={(event) => {
                              event.preventDefault();
                              setSplitWidthMenuPoint(contextMenuPointFromEvent(event));
                            }}
                          />
                          <ContextMenu
                            open={Boolean(splitWidthMenuPoint)}
                            point={splitWidthMenuPoint}
                            onClose={() => setSplitWidthMenuPoint(null)}
                            ariaLabel={t("splitView.previewWidth")}
                            minWidth={140}
                            items={SPLIT_PREVIEW_TIERS.map((tier): ContextMenuItem => ({
                              key: `split-preview-width-${tier}`,
                              label: `${Math.round(tier * 100)}%`,
                              icon: tier === splitPreviewTier ? <Check size={14} /> : undefined,
                              onSelect: () => {
                                applySplitPreviewTier(tier);
                                setSplitWidthMenuPoint(null);
                              },
                            }))}
                          />
                          <div className="transcript-split__pane transcript-split__pane--secondary">
                            <Transcript
                              items={itemsForTab(splitTabId) ?? []}
                              liveStore={liveStore}
                              tabId={splitTabId}
                              geometrySessionKey={`tab:${splitTabId}`}
                              onPrompt={handleTranscriptPrompt}
                              onViewVersions={() => requestTopicVersionsForSession(tabMetas.find((tab) => tab.id === splitTabId))}
                              questionNavigator={false}
                            />
                          </div>
                        </>
                      )}
                    </div>
                  </div>
                  {runtimeTransitioning ? (
                    <div className="transcript-navigation-overlay" role="status" aria-live="polite">
                      <span className="transcript-navigation-overlay__spinner" aria-hidden="true" />
                      <span>{t("common.loading")}</span>
                    </div>
                  ) : null}
                  {/* 任务 1026（fork issue #61）：遮罩超时兜底后的降级横幅——
                      后端导航回调不返回时用户在此拿到逃生口，不再依赖强退重启。 */}
                  {navigationSurfaceTimedOut !== null ? (
                    <div className="history-load-error" role="alert">
                      <span>{t("navigation.surfaceTimeout")}</span>
                      <button type="button" className="btn btn--secondary btn--small" onClick={() => void retrySessionHistory(activeTabId)}>{t("common.retry")}</button>
                      <button type="button" className="btn btn--secondary btn--small" onClick={() => openPage({ kind: "settings", tab: "diagnostics" })}>{t("navigation.viewDiagnostics")}</button>
                      <button type="button" className="btn btn--secondary btn--small" onClick={() => setNavigationSurfaceTimedOut(null)}>{t("common.close")}</button>
                    </div>
                  ) : null}
                </div>
                {/* 任务 1026：hydrateError 降级不再被 runtimeTransitioning 短路——
                    遮罩挂着时错误也要可见，并附「强制退出遮罩」手动逃生口。 */}
                {state.hydrateError ? <div className="history-load-error" role="alert"><span>{state.hydrateError}</span><button type="button" className="btn btn--secondary btn--small" onClick={() => void retrySessionHistory(activeTabId)}>{t("common.retry")}</button>{runtimeTransitioning ? <button type="button" className="btn btn--secondary btn--small" onClick={forceExitNavigationSurface}>{t("navigation.forceExitOverlay")}</button> : null}</div> : null}
              </>
            )}
          </main>

          {!sidebarImDetailConnection && (
          <footer className={["footer", terminalPanelOpen ? "footer--compact" : "", visibleDecisionSurface ? "footer--decision" : ""].filter(Boolean).join(" ")} ref={footerRef}>
            {!runtimeTransitioning && showTodos && !todoSidebarEnabled && (
              <TodoPanel
                key={scopedTodoBatch}
                stateKey={scopedTodoBatch}
                todos={todos}
                running={state.running}
                pendingPrompt={state.pendingPrompt}
                onDismiss={dismissTodos}
                archive={todoArchive}
                goal={state.meta?.goalObject}
              />
            )}
            {!runtimeTransitioning && (
              <PendingCardsBadge
                tabId={activeTabId}
                onClick={() => replayPendingPromptsForActiveTab(activeTabId)}
              />
            )}
            {!runtimeTransitioning && rewindState && (
              <Suspense fallback={null}><UndoRewindBanner
                meta={{
                  turns: rewindState.turnDiff,
                  filesRestored: rewindState.filesRestored ?? [],
                  filesRemoved: rewindState.filesRemoved ?? [],
                  onUndo: () => {
                    const tabId = activeTabId;
                    if (!tabId) return;
                    const tx = rewindState.transactionId;
                    const undoTabId = rewindState.undoTabId || tabId;
                    const undo = tx && rewindState.undoAvailable ? undoRewindForTab(undoTabId, tx) : Promise.resolve(true);
                    void undo.then((ok) => {
                      if (!ok) return;
                      setRewindStateForTab(tabId, null);
                      replaceComposerInsert(tabId, "");
                      setRewindSignal((v) => v + 1);
                      bumpDockRefresh();
                      bumpProjectRevision();
                    });
                  },
                }}
              /></Suspense>
            )}
            {visibleDecisionSurface === "tool_approval" || visibleDecisionSurface === "plan_approval"
              ? state.approval && (
              <ApprovalModal
                key={`${activeTabId ?? ""}:${state.approval.id}`}
                approval={state.approval}
                cwd={state.meta?.cwd}
                tabId={activeTabId}
                workspaceScopeKey={workspaceScopeKey}
                insertRequest={activePlanRevisionInsertRequest}
                onRevisionActiveChange={handleRevisionActiveChange}
                onAnswer={async (allow, session, persist, feedback) => {
                  // Approving an exit_plan_mode plan leaves plan mode; await the
                  // mode switch before sending the approval so the controller
                  // observes the updated state before it unblocks.
                  if (state.approval!.tool === "exit_plan_mode") {
                    if (allow) {
                      await applyCollaborationMode("normal");
                      resolvePlanDecision(state.approval!.id, "start_execution");
                    } else {
                      resolvePlanDecision(state.approval!.id, "revise_plan");
                    }
                    return;
                  }
                  approve(state.approval!.id, allow, session, persist, feedback ?? "");
                }}
                onResolveRecovery={(action, feedback) => {
                  resolveRecovery(state.approval!.id, action, feedback ?? "");
                }}
                onRevisePlan={(text) => {
                  if (activeTabId) {
                    setPendingPlanRevisionsByTab((current) => ({ ...current, [activeTabId]: text }));
                  }
                  resolvePlanDecision(state.approval!.id, "revise_plan");
                }}
                onExitPlan={async () => {
                  await applyCollaborationMode("normal");
                  resolvePlanDecision(state.approval!.id, "exit_plan");
                }}
                onStop={() => {
                  cancel();
                }}
                toolApprovalMode={toolApprovalMode}
              />
              )
            : visibleDecisionSurface === "ask"
              ? state.ask && (
              <AskCard
                key={`${activeTabId ?? ""}:${state.ask.id}`}
                ask={state.ask}
                draftScope={activeTabId ?? "local"}
                onAnswer={answerQuestion}
                onInteract={notifyAskInteraction}
                onActivity={notifyAskActivity}
                onTakeover={notifyAskTakeover}
                countdownMs={askAutoDecideCountdownMs}
                onDismiss={() => answerQuestion(state.ask!.id, [])}
                onStop={() => {
                  cancel();
                }}
              />
              )
            : visibleDecisionSurface === "mcp_interaction"
              ? state.mcpInteraction && (
              <Suspense fallback={null}>
                <MCPInteractionCard
                  key={`${activeTabId ?? ""}:${state.mcpInteraction.id}`}
                  interaction={state.mcpInteraction}
                  busy={false}
                  onAnswer={(id, action, content) => answerMCPInteraction(id, action, content)}
                  onOpenLink={(url) => openExternal(url)}
                />
              </Suspense>
              )
            : visibleDecisionSurface === "extension_form"
              ? state.extensionForm && (
              <ExtensionFormDialog
                key={`${activeTabId ?? ""}:${state.extensionForm.pluginId}:${state.extensionForm.surfaceId}`}
                surface={state.extensionForm}
                busy={extensionFormBusy}
                onSubmit={(values) => void submitExtensionForm(values)}
                onCancel={() => void cancelExtensionForm()}
              />
              )
            : visibleDecisionSurface === "workspace_conflict" && workspaceConflict ? (
              <RuntimeDecisionCard
                id="workspace-conflict"
                title={t("runtime.workspaceConflictTitle")}
                badge={t("runtime.workspaceConflictBadge")}
                meta={workspaceConflict.state === "local"
                  ? t("runtime.workspaceConflictLocal", { title: workspaceConflict.ownerTitle || t("runtime.unknownTask"), label: workspaceConflict.ownerLabel || t("workspace.title") })
                  : t("runtime.workspaceConflictExternal")}
                note={t("runtime.workspaceConflictNote")}
                onCancel={() => {
                  cancel();
                  setWorkspaceConflict(null);
                }}
                actions={[
                  ...(workspaceConflict.canReveal ? [{
                    key: "1", label: t("runtime.revealWriter"), description: t("runtime.revealWriterDesc"),
                    onClick: () => void revealWorkspaceWriter(),
                  }] : []),
                  ...(workspaceConflict.canCreateWorktree ? [{
                    key: "2", label: t("runtime.openWorktree"), description: t("runtime.openWorktreeDesc"),
                    onClick: () => void continueInDeliveryWorktree(),
                  }] : []),
                ]}
                secondaryAction={{
                  key: "Esc", label: t("runtime.cancelWait"), description: t("runtime.cancelWaitDesc"),
                  onClick: () => { cancel(); setWorkspaceConflict(null); },
                }}
              />
            )
            : visibleDecisionSurface === "close_active" && pendingClose ? (
              <RuntimeDecisionCard
                id="close-active"
                title={t("runtime.closeTitle")}
                badge={t("status.jobs", { n: pendingClose.work.jobs.length })}
                meta={t("runtime.closeMeta")}
                onCancel={() => setPendingClose(null)}
                actions={[
                  {
                    key: "1", label: t("runtime.keepRunning"), description: t("runtime.keepRunningDesc"),
                    onClick: () => void resolvePendingClose("keep_running"), disabled: pendingClose.stopping,
                  },
                  {
                    key: "2", label: pendingClose.stopping ? t("status.jobStopping") : t("runtime.stopAndClose"),
                    description: t("runtime.stopAndCloseDesc"), onClick: () => void resolvePendingClose("stop_and_close"),
                    danger: true, disabled: pendingClose.stopping,
                  },
                ]}
                secondaryAction={{
                  key: "Esc", label: t("runtime.returnToTask"), description: t("runtime.closeCancelDesc"),
                  onClick: () => setPendingClose(null), disabled: pendingClose.stopping,
                }}
              />
            )
            : visibleDecisionSurface === "clear_context" ? (
              <ClearContextCard
                onCancel={cancelClearContext}
                onConfirm={() => {
                  void confirmClearContext();
                }}
              />
            ) : null}
            {/* tl1541「已确认 / 知道了」：prompt 族决策卡的显式确认动作（挂
                现有 footer 决策区载体，不新增独立入口）。 */}
            <DecisionAckRow surface={visibleDecisionSurface} onAcknowledge={acknowledgeActivePrompts} />
            {/* Composer stays mounted under a decision so per-session draft
                caches (text, attachments, paste blocks, guidance) survive. */}
            <div
              className={[
                "composer-decision-host",
                composerSurfaceHidden ? "composer-decision-host--hidden" : "",
              ].filter(Boolean).join(" ")}
              hidden={composerSurfaceHidden || undefined}
              inert={composerSurfaceHidden ? true : undefined}
              aria-hidden={composerSurfaceHidden ? true : undefined}
            >
            <Composer
              bootSurface={!activeTabId || !activeTab || activeTab.id !== activeTabId || !activeTab.active ||
                startupSplashVisible || (workspacePanelOpen && workspacePanelMaximized) || remoteSurfaceActive ||
                channelSurfaceActive || collabHubOpen || managementActive || automationView ||
                subagentReplaySurfaceActive || composerSurfaceHidden || (splitTabId && splitTarget === "secondary")
                ? undefined
                : !controllerReady || !activeTab.ready || activeTab.startupErr ||
                  (activeTab.runtime && activeTab.runtime.phase !== "ready") ? "editing"
                : state.bootHydrated && !state.hydrating && !state.hydrateError ? "hydrated" : "loading"}
              running={state.running || rewindCommitting}
              stopLevel={state.stopLevel}
              stopDeadlineUnix={state.stopDeadlineUnix}
              turnRuntimeState={turnRuntimeState}
              currentToolLabel={currentToolLabel}
              lastTurnEventAt={state.lastTurnEventAt}
              onEscalateStop={turnId => escalateStop(app, activeTabId, turnId)}
              // B3 finishing-followup fix: the durable-followup path keys
              // submitPendingKey on these (Composer.tsx inbox_not_submitted
              // guard). The unmounted AppRuntimeView tree supplied them via
              // decisionFooterBuilders; this tree must source them from the
              // active tab so finishing submits can enqueue.
              inboxSessionPath={activeTab?.sessionPath}
              inboxHostId={activeTab?.remote?.hostId}
              inboxWorkspace={activeTab?.remote?.workspace}
              collaborationMode={collaborationMode}
              toolApprovalMode={toolApprovalMode}
              autopilotOn={composerProfile.autopilot}
              qualityFloor={composerProfile.qualityFloor}
              floorInferred={(activeTab?.floorInferred ?? false) && !composerProfile.pending.qualityFloor}
              onSetQualityFloor={applyQualityFloor}
              quickCommands={quickCommands}
              historyPickerEnabled={promptHistoryPickerEnabled}
              onInsertQuickCommand={insertQuickCommand}
              onManageQuickCommands={() => setQuickCommandsManagerOpen(true)}
              turnPhase={state.turnPhase}
              goal={goal}
              goalStatus={state.meta?.goalStatus}
              goalRuntime={state.meta?.goalRuntime}
              cwd={state.meta?.cwd}
              modelLabel={state.meta?.label ?? t("status.connecting")}
              imageInputEnabled={state.meta?.imageInputEnabled !== false}
              audioInputEnabled={state.meta?.audioInputEnabled === true}
              videoInputEnabled={state.meta?.videoInputEnabled === true}
              imageUnderstandingEnabled={state.meta?.visionFallbackEnabled === true}
              attachmentInputEnabled={!remoteSurfaceActive} pinnedFiles={state.meta?.pinnedFiles}
              capsuleJobs={activeTabJobs}
              // prettier-ignore
              capsuleRuntimes={backgroundRuntimes.filter((runtime) => runtime.tabId !== activeTabId) /* 任务 440：面板列出全部运行中工作；当前 tab 的 runtime 条目由 capsuleJobs（当前控制器快照）代表，不过滤会同 id 双行 */}
              // 任务 557：前台同步子代理是第三路运行中数据源；当前 tab 的条目折成
              // tabId ""（自身行），面板不再显示自己的来源标签，也与 440 的过滤互不影响。
              capsuleSubagents={foregroundSubagents.map((entry) => (entry.tabId === activeTabId ? { ...entry, tabId: "", title: "" } : entry))}
              capsuleSubagentProgress={mergedSubagentLiveProgress}
              onCapsuleCancelJob={cancelJob}
              onCapsuleCancelRuntimeJob={cancelRuntimeJob}
              onCapsuleCancelSubagent={cancelSubagent}
              onCapsuleJobOutput={capsuleJobOutput}
              capsuleSessionPath={(activeTab?.sessionPath ?? state.meta?.sessionPath ?? "").trim()}
              onCapsuleListSubagents={capsuleListSubagents}
              onCapsuleReadSubagent={capsuleReadSubagent}
              onCapsuleDeleteSubagent={capsuleDeleteSubagent}
              onCapsuleClearEndedSubagents={capsuleClearEndedSubagents}
              /* tl1433 四缺口①②④: 左侧胶囊弹层并入工作流 run——与右侧任务面板
                 同一喂单的 running/刚结束子集 + 同一跳转出口（胶囊据此计数、
                 渲染工作流组与最近段）。 */
              capsuleWorkflowRuns={workflowRunningRows}
              capsuleWorkflowRecentRuns={workflowRecentRows}
              onCapsuleOpenWorkflowRun={openWorkflowRunFromTasks}
              tabId={activeTabId} turnId={remoteSurfaceActive ? undefined : state.activeTurnId}
              effort={remoteSurfaceActive ? remoteSession.effort : state.effort}
              effortApplying={!remoteSurfaceActive && effortApplyingActive}
              modelApplying={!remoteSurfaceActive && modelApplyingActive}
              onSend={remoteSurfaceActive ? remoteComposerSend : handleComposerSend}
              splitTarget={splitTarget}
              onSplitTargetChange={setSplitTarget}
              splitActive={splitTabId !== null}
              onInvocationMetadataChange={handleInvocationMetadataChange}
              onSteer={handleSteer}
              onQueueGuidanceBubble={(text, itemId, createdAt) => queueGuidanceBubble(text, itemId, createdAt)}
              onCancel={cancel}
              onCycleMode={cycleMode}
              onSetMode={applyMode}
              onSetCollaborationMode={setCollaborationModeFromUi}
              onSetToolApprovalMode={applyToolApprovalMode}
              onToggleYoloApprovalMode={toggleYoloApprovalMode}
              onClearGoal={clearGoalFromUi}
              onPauseGoal={pauseGoalFromUi}
              onResumeGoal={resumeGoalFromUi}
              onSwitchModel={switchModelFromUi}
              onSetEffort={setEffort}
              insertRequest={composerInsertRequest}
              selectedTextRequest={selectedTextRequest}
              // tl1953 r2: tl1664 的「回放打开 → Composer 只读」随主 pane 替换
              // 形态一起退役——回放在独立 tab 里，主对话输入区不再被占用。
              readOnly={Boolean(activeTab?.readOnly)}
              disabled={runtimeTransitioning || rewindCommitting || state.messageAction != null || Boolean(decisionSurface)}
              submitDisabled={!controllerReady}
              decisionPending={rewindCommitting || state.messageAction != null || Boolean(decisionSurface)}
              ready={controllerReady}
              turnStartAt={state.turnStartAt}
              turnDoneAt={state.turnDoneAt}
              lastTurnDoneAt={state.lastTurnDoneAt}
              lastTurnOutputTokens={state.lastTurnOutputTokens}
              lastTurnOutputEstimated={state.lastTurnOutputEstimated}
              lastTurnWaitAccumMs={state.lastTurnWaitAccumMs}
              turnWaitAccumMs={state.turnWaitAccumMs}
              promptWaitStartedAt={state.promptWaitStartedAt}
              turnTokens={state.turnTokens}
              turnOutputTokens={state.turnOutputTokens}
              turnOutputCharsAtUsage={state.turnOutputCharsAtUsage}
              turnOutputEstAtUsage={state.turnOutputEstAtUsage}
              turnModelActiveAt={state.turnModelActiveAt}
              turnModelActiveMs={state.turnModelActiveMs}
              liveStore={liveStore}
              turnArgChars={state.turnArgChars}
              retry={state.retry}
              connecting={state.connecting}
              suspendedByDecision={Boolean(decisionSurface)}
              transientDismissSignal={transientOverlayDismissSignal}
              sessionKey={composerSessionKey}
              workspaceScopeKey={workspaceScopeKey}
              fileRefRefreshKey={composerFileRefRefreshKey}
              guidanceConsumedKey={latestGuidanceConsumed?.key}
              guidanceConsumedItemId={latestGuidanceConsumed?.itemId}
              guidanceConsumedText={latestGuidanceConsumed?.text}
              guidanceConsumedIds={consumedGuidanceIds}
              guidanceQueuePreviewItems={guidanceQueueMockItems}
              context={state.context}
              turnCost={state.turnCost}
              turnCostByCurrency={state.turnCostByCurrency}
              turnRateBand={state.turnRateBand}
              usageEstimated={state.usage?.estimated === true}
              sessionCost={state.sessionCost}
              currency={state.sessionCurrency}
              cacheHitTokens={state.usage?.cacheHitTokens}
              cacheMissTokens={state.usage?.cacheMissTokens}
              balance={state.balance}
              refreshContextForTab={refreshContextForTab}
            />
            </div>
          </footer>
          )}
        </section>

        {effectiveWorkspacePanelGridOpen && (
          <button
            className="workspace-panel-resizer"
            type="button"
            role="separator"
            aria-orientation="vertical"
            aria-label={t("rightDock.resize")}
            aria-valuemin={workspacePanelResizeMinWidth}
            aria-valuemax={Math.max(workspacePanelResizeMaxWidth, workspacePanelRenderWidth)}
            aria-valuenow={workspacePanelRenderWidth}
            onPointerDown={startWorkspacePanelResize}
            onKeyDown={resizeWorkspacePanelWithKeyboard}
            onDoubleClick={resetWorkspacePanelWidth}
          />
        )}

        {/* Task 721: the composer picker's bottom "add" entry opens the same
            manager dialog the settings entry uses — one implementation. */}
        {quickCommandsManagerOpen && (
          <Suspense fallback={null}>
            <QuickCommandsManagerDialog
              entries={quickCommands}
              busy={false}
              save={saveQuickCommandsFromComposer}
              onClose={() => setQuickCommandsManagerOpen(false)}
            />
          </Suspense>
        )}

        {effectiveWorkspacePanelRenderable && (
          <aside
            className={[
              "workbench-dock",
              `workbench-dock--${effectiveRightDockMode}`,
              workspacePanelOverlay ? "workbench-dock--overlay" : "",
            ].join(" ")}
            aria-label={t("rightDock.workbench")}
            {...(sidebarHoverRightEnabled ? { onMouseEnter: rightDockHover.onEnter, onMouseLeave: rightDockHover.onLeave } : {})}
          >
            <div className={["workbench-dock__tools", todoSidebarEnabled ? "workbench-dock__tools--wrap" : ""].filter(Boolean).join(" ")}>
              <div className={["workbench-dock__tabs", todoSidebarEnabled ? "workbench-dock__tabs--wrap" : ""].filter(Boolean).join(" ")} role="tablist" aria-label={t("rightDock.views")}>
                {SHOW_CONTEXT_DOCK && (todoSidebarEnabled ? dockTabVisible("context") : true) && (
                  <button
                    type="button"
                    role="tab"
                    aria-selected={effectiveRightDockMode === "context"}
                    className={`workbench-dock__tab${effectiveRightDockMode === "context" ? " workbench-dock__tab--active" : ""}`}
                    title={todoSidebarEnabled ? t("rightDock.overview") : undefined}
                    onClick={() => openRightDockMode("context")}
                  >
                    <Activity size={13} />
                    <span className="workbench-dock__tab-label">{t("rightDock.overview")}</span>
                  </button>
                )}
                {(todoSidebarEnabled ? dockTabVisible("files") : true) && (
                <button
                  type="button"
                  role="tab"
                  aria-selected={effectiveRightDockMode === "files"}
                  className={`workbench-dock__tab${effectiveRightDockMode === "files" ? " workbench-dock__tab--active" : ""}`}
                  title={todoSidebarEnabled ? t("workspace.filesTab") : undefined}
                  onClick={() => openRightDockMode("files")}
                >
                  <FileText size={13} />
                  <span className="workbench-dock__tab-label">{t("workspace.filesTab")}</span>
                </button>
                )}
                {(todoSidebarEnabled ? dockTabVisible("changed") : true) && (
                <button
                  type="button"
                  role="tab"
                  aria-selected={effectiveRightDockMode === "changed"}
                  className={`workbench-dock__tab${effectiveRightDockMode === "changed" ? " workbench-dock__tab--active" : ""}`}
                  title={todoSidebarEnabled ? t("workspace.changedTab") : undefined}
                  onClick={() => openRightDockMode("changed")}
                >
                  <GitBranch size={13} />
                  <span className="workbench-dock__tab-label">{t("workspace.changedTab")}</span>
                </button>
                )}
                {remoteHosts.length > 0 && (todoSidebarEnabled ? dockTabVisible("remote") : true) && (
                  <button
                    type="button"
                    role="tab"
                    aria-selected={effectiveRightDockMode === "remote"}
                    className={`workbench-dock__tab${effectiveRightDockMode === "remote" ? " workbench-dock__tab--active" : ""}`}
                    title={todoSidebarEnabled ? t("rightDock.remote") : undefined}
                    onClick={openRemoteDock}
                  >
                    <Server size={13} />
                    <span className="workbench-dock__tab-label">{t("rightDock.remote")}</span>
                  </button>
                )}
                {todoSidebarEnabled && dockTabVisible("todos") && (
                  <button
                    type="button"
                    role="tab"
                    aria-selected={effectiveRightDockMode === "todos"}
                    className={`workbench-dock__tab${effectiveRightDockMode === "todos" ? " workbench-dock__tab--active" : ""}`}
                    title={todoSidebarEnabled ? t("workspace.todosTab") : undefined}
                    onClick={() => openRightDockMode("todos")}
                  >
                    <ListTodo size={13} />
                    <span className="workbench-dock__tab-label">{t("workspace.todosTab")}</span>
                  </button>
                )}
                {/* Task 260: session side-files tabs — write path (artifacts) and read path (references). */}
                {todoSidebarEnabled && dockTabVisible("artifacts") && (
                  <button
                    type="button"
                    role="tab"
                    aria-selected={effectiveRightDockMode === "artifacts"}
                    className={`workbench-dock__tab${effectiveRightDockMode === "artifacts" ? " workbench-dock__tab--active" : ""}`}
                    title={todoSidebarEnabled ? t("workspace.artifactsTab") : undefined}
                    onClick={() => openRightDockMode("artifacts")}
                  >
                    <FilePlus2 size={13} />
                    <span className="workbench-dock__tab-label">{t("workspace.artifactsTab")}</span>
                  </button>
                )}
                {todoSidebarEnabled && dockTabVisible("references") && (
                  <button
                    type="button"
                    role="tab"
                    aria-selected={effectiveRightDockMode === "references"}
                    className={`workbench-dock__tab${effectiveRightDockMode === "references" ? " workbench-dock__tab--active" : ""}`}
                    title={todoSidebarEnabled ? t("workspace.referencesTab") : undefined}
                    onClick={() => openRightDockMode("references")}
                  >
                    <FileText size={13} />
                    <span className="workbench-dock__tab-label">{t("workspace.referencesTab")}</span>
                  </button>
                )}
                {/* Task 495: subagent directory tab — its own switch, not the todo family. */}
                {subagentsTabVisible && (
                  <button
                    type="button"
                    role="tab"
                    aria-selected={effectiveRightDockMode === "subagents"}
                    className={`workbench-dock__tab${effectiveRightDockMode === "subagents" ? " workbench-dock__tab--active" : ""}`}
                    /* tl2437: 可访问名称恒全名（含已结束数量），不再随
                       todoSidebarEnabled 缺省——窄栏可视 label 收敛为纯功能名
                       后，数量仍须经 aria-name 与 title 可查。 */
                    aria-label={subagentsTabLabel(t("workspace.subagentsTab"), subagentDirectory.ended.length)}
                    title={todoSidebarEnabled ? subagentsTabLabel(t("workspace.subagentsTab"), subagentDirectory.ended.length) : undefined}
                    onClick={() => openRightDockMode("subagents")}
                  >
                    <Bot size={13} />
                    {/* 任务495 剩余项: the ended count rides the label so ended
                       content is visible at the entry before opening the tab.
                       tl2437: 数量从 label 文字拆为独立徽标（__tab-count，宽档
                       可见、窄栏 ≤304 档 CSS 隐藏）——原 `任务 · 12` 整串在
                       246 rail 下连功能名一起截。数量可查性不丢：aria-label/
                       title 恒全名，面板标题「已结束 · N」随面板常驻。 */}
                    <span className="workbench-dock__tab-label">{t("workspace.subagentsTab")}</span>
                    {subagentDirectory.ended.length > 0 && (
                      <span className="workbench-dock__tab-count" aria-hidden="true">{subagentDirectory.ended.length}</span>
                    )}
                  </button>
                )}
              </div>
            </div>
            <div className="workbench-dock__body">
              {effectiveRightDockMode === "artifacts" || effectiveRightDockMode === "references" ? (
                /* Task 260: read-only session side-files lists; references can inject into the composer.
                   tl1437/tl1445: the active tab id scopes the dock rows' interactions (selection / row menu
                   bridges — same ForTab convention the file tree uses), now for both variants.
                   tl1468b: onOpenInTerminal is the SAME openTerminalForPath callback the
                   WorkspacePanel tree menu gets (open-in-integrated-terminal parity). */
                <Suspense fallback={null}>
                  <SideFilesDockPanel
                    items={exportItems}
                    variant={effectiveRightDockMode === "artifacts" ? "artifacts" : "references"}
                    onInjectReferences={addWorkspaceTextToComposer}
                    tabId={activeTabId}
                    workspaceRoot={activeTab?.workspaceRoot ?? ""}
                    sessionPath={activeTab?.sessionPath ?? ""}
                    onOpenInTerminal={openTerminalForPath}
                  />
                </Suspense>
              ) : effectiveRightDockMode === "todos" ? (
                showTodos ? (
                  <div className="workbench-dock__todo">
                    <TodoPanel
                      key={scopedTodoBatch}
                      stateKey={scopedTodoBatch}
                      todos={todos}
                      running={state.running}
                      pendingPrompt={state.pendingPrompt}
                      onDismiss={dismissTodos}
                      defaultOpen
                      archive={todoArchive}
                      goal={state.meta?.goalObject}
                    />
                  </div>
                ) : (
                  /* 893-B: distinguish "never had tasks" from "tasks sealed at
                     the turn boundary" so the empty panel stops reading as
                     "the agent is tracking nothing". */
                  <>
                    <TodoDockEmptyState
                      t={t}
                      todos={todos}
                      archive={todoArchive}
                      items={state.items}
                      dismissedBatches={state.meta?.dismissedTodoBatches}
                      canonicalTodos={metaTodos}
                    />
                    {/* tl1472: 无待办但有目标对象时，边栏仍在待办区展示 goal
                        摘要 + phase + activation（透明展示位，无新入口）。 */}
                    {state.meta?.goalObject && (
                      <div className="workbench-dock__todo">
                        <GoalObjectCard goal={state.meta.goalObject} />
                      </div>
                    )}
                  </>
                )
              ) : effectiveRightDockMode === "subagents" ? (
                /* Task 495: the subagent directory panel; keyed per session so
                   the 20-per-page reveal resets on a session switch.
                   任务 507: detailEnabled flips the row click between the
                   plan-C inline preview (off) and the plan-A read-only detail
                   view (on); the widen toolbar rides the dock width commands. */
                <Suspense fallback={null}>
                  <SubagentsDockPanel
                    key={activeTabId}
                    directory={subagentDirectory}
                    /* tl1387: registry-backed second running source (jobs +
                       foreground registry) — the running list survives a
                       transcript-projection stall and foreground (synchronous)
                       children become panel-visible (zcode form). */
                    registryRunning={registryRunning}
                    /* tl1433: 运行中的工作流 run 并入「运行中」列表（同一喂单
                       的 running 子集）；点击跳工作流面板并选中该 run。 */
                    workflowRuns={workflowRunningRows}
                    /* tl1433 四缺口④: 刚结束的 run 进「最近工作流」段（历史入口）。 */
                    workflowRecentRuns={workflowRecentRows}
                    onOpenWorkflowRun={openWorkflowRunFromTasks}
                    /* tl2053 B1：详情视图恒走增强形态（detailEnabled prop 随
                       保底形态分支一并删除）。 */
                    wide={subagentsWide}
                    onToggleWide={toggleSubagentsWide}
                    /* 任务440: the dock detail's live transcript reads through
                       the same injected bridge the capsule detail uses; the
                       session path scopes the reads to the active tab. */
                    sessionPath={(activeTab?.sessionPath ?? state.meta?.sessionPath ?? "").trim()}
                    onReadSubagent={capsuleReadSubagent}
                    /* tl1361: the running detail's live tool-call stream
                       projects the same items this session's directory is
                       built from (nested_sink.go re-parents the child's tool
                       events under the task call id). */
                    transcriptItems={visibleRuntimeState.items}
                    /* 任务495 剩余项: the persisted ended directory (same
                       bridge the capsule uses) merges into the ended section —
                       ended subagents stay listed across restart and
                       compaction, not only while their transcript card
                       survives in memory. */
                    onListPersisted={capsuleListSubagents}
                    /* tl1109/tl1664/tl1953r2: 「在主区打开」出口 —— 回放开独立
                       tab（tl1441 channel 伪实体同型前端注册表），不占主对话
                       tab（tl1664 曾落地为「surface 替换主转录 + Composer 只读」，
                       r2 用户定调退役：类似 zcode，独立标签页更好；tab 自带
                       sessionPath+ref 身份键，同子代理重复点开聚焦已有 tab）。
                       ref 缺失（临时运行）时按钮不出，避免打开空会话。 */
                    onOpenInMain={(entry) => {
                      const ref = entry.ref?.trim();
                      const parent = (activeTab?.sessionPath ?? state.meta?.sessionPath ?? "").trim();
                      if (!ref || !parent) return;
                      openSubagentReplayTab({
                        sessionPath: parent,
                        ref,
                        title: rowTitleOfEntry(entry),
                        running: entry.running,
                      });
                    }}
                    /* tl1209: 运行中行的单子代理终止 —— 与胶囊面板同一 cancelSubagent
                       桥（App CancelSubagentForTab）。子代理以 cancelled 结局收束，
                       主对话继续；ref 缺失（临时运行）的行不出按钮。 */
                    onTerminateSubagent={(ref) => cancelSubagent(activeTabId ?? "", ref)}
                    /* tl1447: 「继续」续轮桥——静默越阈的运行行出两步确认入口。 */
                    onContinueSubagent={continueSubagentForSession}
                    /* tl1953 r2: 详情输入退役——tl1927 的 onSendMessage 注入随口径
                       退役（发送唯一落点 = 主区回放 tab，同一 SendSubagentMessage
                       桥），面板只留指向主区的提示。 */
                    /* tl1548: 后台命令区（运行中 bash job）+ 输出详情——同一
                       输出桥（capsuleJobOutput / App.JobOutputForTab 非消费
                       快照读），不新增桥方法；数据与出口同源注入。 */
                    bashJobs={dockBashJobs}
                    onJobOutput={capsuleJobOutput}
                    liveProgressByKey={mergedSubagentLiveProgress}
                    /* tl1932: 主对话工具执行态（同一投影函数喂 Composer 与本
                       面板）；undefined = 主对话空闲 → 行不渲染（空闲不占行）。 */
                    mainTurnTool={mainTurnToolExec}
                  />
                </Suspense>
              ) : effectiveRightDockMode === "remote" ? (
                <Suspense fallback={null}>
                  <RemotePanel onClose={() => setWorkspacePanel(false)} />
                </Suspense>
              ) : effectiveRightDockMode === "context" ? (
                <Suspense fallback={null}>
                  <ContextPanel
                    tabId={remoteSurfaceActive ? undefined : activeTabId}
                    items={exportItems}
                    context={visibleRuntimeState.context}
                    usage={visibleRuntimeState.usage}
                    sessionTokens={visibleRuntimeState.sessionTokens}
                    sessionCost={visibleRuntimeState.sessionCost}
                    sessionCurrency={visibleRuntimeState.sessionCurrency}
                    sessionTurns={sessionTurns}
                    sessionGen={state.sessionGen}
                    refreshKey={dockRefreshKey + state.contextPanelSeq}
                    usageSeq={state.usageSeq}
                    /* tl1557: 会话费用重置后的信息栏同步刷新——指标卡自身
                       refresh() 之外，信息栏费用芯片读 reducer context 快照，
                       走本出口一并归零（既有 dispatch 形态，零新分支）。 */
                    refreshContextForTab={refreshContextForTab}
                  />
                </Suspense>
              ) : (
                <Suspense fallback={null}>
                  <WorkspacePanel
                    key={workspaceTreeMemoryKey}
                    open={effectiveWorkspacePanelRenderable}
                    tabId={activeTabId}
                    cwd={state.meta?.cwd}
                    remoteMode={Boolean(state.meta?.remote)}
                    workspaceScopeKey={workspaceScopeKey}
                    workspaceMemoryKey={workspaceTreeMemoryKey}
                    /* Task 452: the workspace panel's session side-files accordion
                       (task 114) was mounted with no sessionItems in this main
                       path — permanently empty. Same payload as the dock tabs. */
                    sessionItems={exportItems}
                    dockTreeWidth={rightDockTreeWidth}
                    dockPreviewWidth={rightDockPreviewWidth}
                    onRestoreDockWidths={restoreWorkspaceDockWidths}
                    maximized={workspacePanelMaximized}
                    panelWidth={workspacePanelRenderWidth}
                    onClose={() => setWorkspacePanel(false)}
                    onToggleMaximized={() => {
                      closeTransientOverlays("workspace panel maximize");
                      setWorkspacePanelMaximized((value) => !value);
                    }}
                    onWidthPreset={(percent) => {
                      closeTransientOverlays("workspace panel width preset");
                      const next = rightDockTreeWidthClamp(
                        Math.round(workspacePanelAvailableWidth * (percent / 100)),
                        workspacePanelAvailableWidth,
                      );
                      setRightDockTreeWidth(next);
                      saveRightDockTreeWidth(next);
                      // tl1129: 预设档同样是用户显式宽度意图，与拖动同权置位。
                      // tl1129 返修：置位随 localStorage 持久化（同上）。
                      useLayoutStore.getState().setSideDockUserWidthActive(true);
                      saveSideDockUserWidthActive(true);
                      if (workspacePanelMaximized) setWorkspacePanelMaximized(false);
                    }}
                    onPreviewModeChange={handleWorkspacePreviewModeChange}
                    onAddToChat={addWorkspaceTextToComposer}
                    onAddCodeToChat={addWorkspaceCodeToComposer}
                    onRequestPanelWidth={ensureWorkspacePanelWidth}
                    onFileTreeRefresh={refreshComposerFileRefs}
                    onSessionRevertCommitted={handleSessionRevertCommitted}
                    onOpenInTerminal={openTerminalForPath}
                    initialViewMode={rightDockMode === "changed" ? "changed" : "files"}
                    completionSummary={state.completionSummary}
                    turnStartAt={state.turnStartAt}
                    verificationRevealRequest={verificationRevealRequest}
                    qualityFloor={composerProfile.qualityFloor}
                    showViewTabs={false}
                  />
                </Suspense>
              )}
            </div>
          </aside>
        )}
        <>
          <aside
            className="terminal-drawer"
            aria-label={t("terminal.title")}
            aria-hidden={!terminalPanelOpen} inert={!terminalPanelOpen ? true : undefined}
          >
            {terminalContentVisible && (
              <Suspense fallback={<div className="terminal-empty"><span className="terminal-empty__spinner" />{t("terminal.loading")}</div>}>
                <TerminalPanel
                  tabId={activeTabId ?? ""}
                  cwd={state.meta?.cwd}
                  readOnly={Boolean(activeTab?.readOnly)}
                  open={terminalPanelOpen} fitEnabled={terminalFitEnabled}
                  onClose={() => {
                    setTerminalPanelOpen(false);
                    saveTerminalPanelOpen(false);
                  }}
                  onAddOutput={(sessionId) => void addTerminalOutputToComposer(sessionId)}
                  onAddToChat={addTerminalSelectionToComposer}
                />
              </Suspense>
            )}
          </aside>
          <button
            className="terminal-drawer-resizer"
            type="button"
            role="separator"
            aria-orientation="horizontal"
            aria-label={t("terminal.resize")}
            aria-valuemin={TERMINAL_MIN_HEIGHT}
            aria-valuemax={terminalResizeMaxHeight}
            aria-valuenow={liveTerminalHeight ?? terminalRenderHeight}
            aria-hidden={!terminalPanelOpen}
            tabIndex={terminalPanelOpen ? 0 : -1}
            onPointerDown={startTerminalResize}
            onKeyDown={resizeTerminalWithKeyboard}
            onDoubleClick={() => {
              setSavedTerminalHeight(TERMINAL_DEFAULT_HEIGHT);
            }}
          />
        </>

        {!sidebarImDetailConnection && (
          <StatusBar
            context={state.context}
            usage={state.usage}
            balance={state.balance}
            // Task 666: the plan usage readout follows this tab's current
            // model — an empty id would fall back to the app's active tab in
            // Go, but an explicit id re-queries immediately on tab switch.
            tabId={activeTabId}
            running={state.running || rewindCommitting}
            jobs={state.jobs}
            restartUpdateAvailable={restartUpdateEnabled}
            onRestartUpdate={() => void handleOpenVersionSwitch()}
            onCancelJob={cancelJob}
            onJobsRefresh={handleJobsRefresh}
            backgroundRuntimes={backgroundRuntimes}
            onCancelRuntimeJob={cancelRuntimeJob}
            onRevealRuntime={revealBackgroundRuntime}
            sessionTurns={sessionTurns}
            sessionTokens={state.sessionTokens}
            turnTokens={state.turnTotalTokens}
            lastTurnOutputTokens={state.lastTurnOutputTokens}
            lastTurnModelMs={state.lastTurnModelMs}
            lastTurnOutputEstimated={state.lastTurnOutputEstimated}
            lastRequestTps={state.lastRequestTps}
            turnCost={state.turnCost}
            turnCostByCurrency={state.turnCostByCurrency}
            turnRateBand={state.turnRateBand}
            cost={state.sessionCost}
            currency={state.sessionCurrency}
            labelStyle={statusBarStyle}
            items={statusBarItems}
            extensionStatuses={extensionStatusList}
            workspacePath={state.meta?.workspacePath || state.meta?.workspaceRoot || state.meta?.cwd}
            workspaceName={state.meta?.workspaceName}
            gitBranch={state.meta?.gitBranch}
            onConnectRemote={connectAndOpenRemoteWorkspace}
            onDisconnectRemote={(hostId) => void app.DisconnectRemoteHost(hostId).catch(() => {})}
            onManageRemote={() => setSettingsTarget("remote")}
            onOpenMcp={() => setSettingsTarget("mcp")}
            onOpenRemote={requestRemoteExplorer}
            onOpenRemoteWorkspace={openRemoteWorkspaceFromStatus}
            remoteHosts={remoteHosts}
            remoteStatuses={remoteStatuses}
          />
        )}
      </div>

      {histView !== null && (
        <Suspense fallback={null}>
          <HistoryPanel
            kind={histView.kind}
            sessions={histView.sessions}
            running={state.running}
            onResume={onResumeSession}
            onPreview={previewSession}
            onDelete={onDeleteSession}
            onRename={onRenameHistorySession}
            onInspectVersions={requestSessionVersions}
            onClose={closeHistory}
          />
        </Suspense>
      )}

      <Suspense fallback={null}>
        <SessionRecoveryVersionsHost
          sessions={histView?.sessions}
          onResumeSession={onResumeSession}
          onRecoveryCreated={onRecoveryCreated}
          onLineageChanged={onRecoveryLineageChanged}
        />
      </Suspense>

      {visitedTrash && <ManagementSurface loader={loadTrashPage} active={page.kind === "trash"} onBack={returnToWorkspace}
        surfaceProps={{ active: page.kind === "trash", onBack: returnToWorkspace, list: listTrashedSessions, restore: restoreSession, purge: purgeTrashedSession }} />}
      {visitedAutomation && <ManagementSurface loader={loadAutomationPage} active={page.kind === "automation"} onBack={returnToWorkspace}
        surfaceProps={{ active: page.kind === "automation", onBack: returnToWorkspace, onOpenTopic: openAutomationTopic }} />}

      {settingsTarget !== null && <ManagementSurface loader={loadSettingsPage} active onBack={returnToWorkspace} surfaceProps={{
        initialTab: settingsTarget, onNavigate: setSettingsTarget, initialFocus: settingsFocus ?? undefined,
        agentRunning: state.running, desktopPlatform,
        activeWorkspaceKey: `${activeTab?.id ?? activeTabId ?? ""}\u0000${activeTab?.workspaceRoot ?? activeTab?.cwd ?? state.meta?.cwd ?? ""}`,
        onUseSubagent: prefillSubagentCommand,
        onClose: () => { setSettingsFocus(null); returnToWorkspace(); },
        onChanged: (settings?: SettingsView | null) => {
          void refreshMeta();
          void refreshProviderSetupState().catch(() => {});
          if (settings) {
            applyDesktopPreferences(settings);
            void refreshSidebarImConnectionsFromSettings(settings).catch((e) => console.warn("bot sidebar refresh failed", e));
            return;
          }
          void reloadSidebarImConnections().catch((e) => console.warn("bot sidebar refresh failed", e));
          void app.DesktopStartupSettings().then(applyDesktopPreferences).catch((e) => console.warn("desktop preferences refresh failed", e));
        },
      }} />}

      {/* tl1835：goalMode 激活确认预算弹窗——开关开时的两处用户显式激活入口
          （goal 草稿提交 / /goal 命令）经 handleSend 挂起到这里；取消回填草稿。 */}
      {pendingGoalBudget && (
        <Suspense fallback={null}>
          <GoalBudgetConfirmDialog
            t={t}
            goalName={pendingGoalBudget.goalText}
            currentTokens={goalTokenBudgetTokens}
            busy={false}
            onConfirm={(tokens) => void runGoalAction(() => confirmPendingGoalBudget(tokens))}
            onCancel={cancelPendingGoalBudget}
          />
        </Suspense>
      )}

      <RemoteHostKeyDialogHost />
      <RemoteSecretDialogHost />

      {/* Task 670: fork first-launch notice (10s countdown auto-close). */}
      {forkNotice !== null && (
        <Suspense fallback={null}>
          <ForkNoticeDialog
            open
            version={forkNotice.version}
            onClose={closeForkNotice}
            onOpenLab={openLabFromForkNotice}
            onDismissForever={() => {
              void app.DismissForkNoticeForever().catch(() => { /* best effort */ });
              closeForkNotice();
            }}
          />
        </Suspense>
      )}

      {/* tl2438: 曾开常挂载（paletteEverOpened 只进不退）——关闭走组件内退场动画，
          焦点交还与退场层禁交互由 CommandPalette 内部处理。 */}
      {paletteEverOpened && (
        <Suspense fallback={null}>
          <CommandPalette
            open={paletteOpen}
            onClose={() => setPaletteOpen(false)}
            items={paletteItems}
            placeholder={t("palette.placeholder")}
            emptyText={t("palette.empty")}
          />
        </Suspense>
      )}

      {/* Task 505: the session graph wall, reachable only through the gated
          palette entry (switch off → never opens, chunk never loads). tl 1175:
          also the「跳转标签页」surface, with the open-only filter preset. */}
      {sessionWallOpen && (
        <Suspense fallback={null}>
          <SessionWallBoundary>
            <SessionWallPanel
              open={sessionWallOpen}
              load={listSessions}
              loadExcerpts={(session) => app.SessionTailExcerpts(session.path)}
              loadAgentReply={(session) => app.SessionTailAgentReply(session.path)}
              initialOpenOnly={wallPresetOpenOnly ? true : undefined}
              onClose={() => {
                reportFrontendLog("sessionWall", "closed", "esc/backdrop/button");
                setSessionWallOpen(false);
              }}
              onResume={(session) => {
                reportFrontendLog("sessionWall", "closed", "card resume");
                setSessionWallOpen(false);
                void onResumeSession(session);
              }}
            />
          </SessionWallBoundary>
        </Suspense>
      )}

      {/* 任务 686: 工作流可视化面板——lab 门控（默认关 → 从不挂载、chunk 不
          加载）+ 懒加载 + 本地边界（渲染期异常只带走面板）。运行态 store
          内收在面板内（fixture 底）；685 真源接入时再传 store prop。 */}
      {workflowPanelOpen && (
        <Suspense fallback={null}>
          <WorkflowPanelBoundary>
            <WorkflowPanel
              open={workflowPanelOpen}
              onClose={() => {
                reportFrontendLog("workflowPanel", "closed", "esc/backdrop/button");
                setWorkflowPanelOpen(false);
              }}
              /* tl1433: 任务面板 run 行跳转锚定——到达即选中该 run（工具条
                 高亮 + 画布归位）；面板未开时上行 setWorkflowPanelOpen(true)
                 已自动挂载，本 props 在首次挂载即生效。 */
              focusRunId={workflowPanelFocus?.runId}
              focusNonce={workflowPanelFocus?.nonce}
            />
          </WorkflowPanelBoundary>
        </Suspense>
      )}

      {/* tl1456：资源管理器——开才挂载、关即卸载；快照轮询 interval 挂在
          面板的 [open, refreshMs] 上，关闭后零定时器零在途请求。 */}
      {tasklistPanelOpen && (
        <Suspense fallback={null}>
          <TasklistPanel open onClose={() => setTasklistPanelOpen(false)} activeTab={activeTab} />
        </Suspense>
      )}
      {resourcePanelOpen && (
        <Suspense fallback={null}>
          <ResourcePanel open onClose={() => setResourcePanelOpen(false)} />
        </Suspense>
      )}

      {shortcutsOpen && (
        <Suspense fallback={null}>
          <ShortcutsCheatsheet
            open={shortcutsOpen}
            platform={desktopPlatform}
            onClose={() => setShortcutsOpen(false)}
            t={t}
          />
        </Suspense>
      )}

      {startupSplashVisible && (
        <StartupSplash hold={startupSplashHold} onDone={() => setStartupSplashVisible(false)} />
      )}

      {needsOnboarding && (
        <Suspense fallback={null}>
          <OnboardingOverlay
            onComplete={() => {
              setProviderSetupNeeded(false);
              setNeedsOnboarding(false);
            }}
            onChooseProvider={() => {
              setNeedsOnboarding(false);
              setSettingsFocus({ target: "model-access" });
              setSettingsTarget("models");
            }}
            onSkip={() => {
              dismissOnboarding();
              setNeedsOnboarding(false);
            }}
          />
        </Suspense>
      )}

      <Suspense fallback={null}>
        <TranscriptSelectionMenu
          enabled={selectionMenuGateState.enabled}
          resetKey={activeTabId ?? ""}
          tabId={activeTabId ?? ""}
          onAddToChat={selectionMenuGateState.allowSessionActions ? addSelectedTextToComposer : undefined}
          onQuickAction={selectionMenuGateState.allowSessionActions
            ? (action, text, contextText) =>
              // Task 525: rejections must reach the result card's error branch
              // ("请求失败，请重试") — swallowing them into "" showed a misleading
              // "(no result)" instead of the visible failure the spec requires.
              app.RunSelectionSideQuery(action, text, contextText)
            : undefined}
        />
      </Suspense>
      {worktreeMergeTabId && (
        <Suspense fallback={null}>
          <WorktreeMergeModal
            tabId={worktreeMergeTabId}
            isOpen={Boolean(worktreeMergeTabId)}
            onClose={() => setWorktreeMergeTabId(null)}
            onMerged={async (res) => {
              const tabToClose = worktreeMergeTabId;
              if (!tabToClose || !res.sourceRoot || !res.worktreeRoot || !res.targetBranch || !res.mergedCommit || !res.worktreeBranch || !res.worktreeHead) {
                throw new Error(res.error || t("worktree.mergeReceiptInvalid"));
              }
              const navigationIntentSeq = noteNavigationIntent();
              try {
                const navigationIntentToken = await registeredNavigationIntent(navigationIntentSeq);
                if (!navigationIntentToken || !isNavigationIntentCurrent(navigationIntentSeq)) {
                  showToast(t("worktree.navigationChangedPreserved"), "error", { durationMs: 9000 });
                  return;
                }
                const lifecycle = await runWorktreeMergeLifecycle(res, tabToClose, navigationIntentToken, {
                  ensureSource: (sourceRoot) => singleSurfaceLayout
                    ? ensureBlankSurface("project", sourceRoot, navigationIntentSeq)
                    : ensureBlankTab("project", sourceRoot, navigationIntentSeq),
                  isNavigationCurrent: () => isNavigationIntentCurrent(navigationIntentSeq),
                  seedSource: seedActiveTabMeta,
                  listTabs: () => app.ListTabs(),
                  closeWorktree: (request) => app.CloseMergedWorktreeTab(request),
                  finalize: (request) => app.FinalizeWorktreeMerge(request),
                  onNavigationPreserved: () => showToast(t("worktree.navigationChangedPreserved"), "error", { durationMs: 9000 }),
                  onCloseBlocked: () => showToast(t("worktree.cleanupViewBlocked"), "error", { durationMs: 8000 }),
                });
                if (lifecycle.phase !== "finalized") return;
                showWorktreeCleanupNotice(lifecycle.cleanup, t, showToast);
              } catch (caught: unknown) {
                showToast(`${t("worktree.mergeDoneCleanupFailed")} ${caught instanceof Error ? caught.message : String(caught)}`, "error", { durationMs: 9000 });
              }
            }}
          />
        </Suspense>
      )}
      {/* tl1744：右上角问号帮助菜单（五项）——常驻窗口控件左侧。三项复用
          既有能力（cmd-product-docs 同源的 openProductDocs / tl2113 后台日志打包导出 /
          更新页「关于·版本」，与调色板帮助组逐字同源）；两项（问题上报/提需求）
          走 startGhIssueSession 新会话+gh-issue-submit 链路。与窗口控件同门控
          （windowsFramelessChrome，darwin 有原生标题栏/help 菜单不在此挤）。 */}
      {windowsFramelessChrome && (
        <HelpMenuButton
          items={[
            {
              key: "help-product-docs",
              icon: <BookOpen size={14} />,
              label: t("palette.cmd.productDocs"),
              onSelect: () => openProductDocs(),
            },
            {
              key: "help-report-issue",
              icon: <MessageSquare size={14} />,
              label: t("helpMenu.reportIssue"),
              onSelect: () => startGhIssueSession(ghIssueComposerPrompt(t("helpMenu.issuePromptBug"))),
            },
            {
              key: "help-feature-request",
              icon: <Lightbulb size={14} />,
              label: t("helpMenu.featureRequest"),
              onSelect: () => startGhIssueSession(ghIssueComposerPrompt(t("helpMenu.issuePromptFeature"))),
            },
            {
              key: "help-export-logs",
              icon: <FileDown size={14} />,
              label: t("palette.cmd.exportLogs"),
              // tl2113：与调色板 cmd-export-logs 同源，后台打包日志 zip 并定位导出目录（不切设置页）。
              onSelect: () => exportLogsAction(),
            },
            {
              key: "help-about",
              icon: <Info size={14} />,
              label: t("palette.cmd.about"),
              onSelect: () => setSettingsTarget("updates"),
            },
          ]}
        />
      )}
      {windowsFramelessChrome && (
        <WindowsWindowControls
          maximised={mainWindowMaximised}
          syncMaximised={syncMainWindowMaximised}
        />
      )}
      {restartUpdateDialog}
      {takeoverDialog}
      {rewindPreflightDialog}
      {/* tl2189: takeoverYieldNotice 浮层已下移至 chat-pane 顶（TakeoverYieldBanner
          in-flow 挂载，见下方 chat-pane 槽位）——旧 fixed top:12 形态遮挡 tab 标签条。 */}
      {versionSwitch.open && (
        <Suspense fallback={null}>
          <VersionSwitchDialog
            open={versionSwitch.open}
            versions={versionSwitch.versions}
            switching={versionSwitch.switching}
            deleting={versionSwitch.deleting}
            error={versionSwitch.error}
            onSwitch={(version) => void handleSwitchToVersion(version)}
            onDelete={(version) => void handleDeleteVersion(version)}
            onClose={() => setVersionSwitch((prev) => ({ ...prev, open: false }))}
            onPublishStaging={() => {
              setVersionSwitch((prev) => ({ ...prev, open: false }));
              void handleRestartUpdate();
            }}
            formatTime={(unix) => formatTimestampMs(unix * 1000)}
          />
        </Suspense>
      )}
      {/* Task 121/123: the panels must live at the App root. Settings is a
          ManagementSurface overlay that replaces the shell, so the old mount
          point inside SidebarRegion was never in the render tree while the
          settings pane was open — that is why opening them from there did
          nothing. Both panels portal to document.body, so their position is
          unchanged. */}
      <SessionMonitorHost />
      <FeedbackHost />
      {/* Task 856 ①: 协作中心容器（信件 320 + 群聊 409/802 两入口合一）—
          same portal-at-root rule; 内部子面板各自 portal。老挂载点
          <CollabInboxPanel/>+<CollabGroupPanel/> 由本容器一处承担。 */}
      <CollabHubHost />
      {/* 任务991: 后台 tab 的 ask 感知 toast — 右下角限时提醒，计时与后端
          askWaitFor 同源（事件携带 waitMs）；点击走 handleTabChange 的完整
          切换路径（tab 已在后端存在，切换即打开其面板）。 */}
      <AskBackgroundToasts activeTabId={activeTabId} onSwitchTab={handleTabChange} />
    </div>
    </UpdaterProvider>
    </RemoteNavigationContext.Provider>
    </ShellExpandProvider>
  );
}
