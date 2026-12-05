package main

// tabcore_shims.go — tl2010e 类型面别名/纯函数 var 别名（拍板① 纯类型包；别名 G 批退役）。
// 真源全部在 internal/desktop/tabcore；本文件只做 main 引用面兼容层。

import "reasonix/desktop/internal/desktop/tabcore"

type ChangedFileInfo = tabcore.ChangedFileInfo
type ContextBudgetInfo = tabcore.ContextBudgetInfo
type ContextCompositionInfo = tabcore.ContextCompositionInfo
type ContextPanelInfo = tabcore.ContextPanelInfo
type HistoryMessage = tabcore.HistoryMessage
type HistoryToolCall = tabcore.HistoryToolCall
type PinnedFileInfo = tabcore.PinnedFileInfo
type ProjectNode = tabcore.ProjectNode
type ReadFileRecord = tabcore.ReadFileRecord
type RemoteTabRef = tabcore.RemoteTabRef
type ServerView = tabcore.ServerView
type SessionRuntimeIssue = tabcore.SessionRuntimeIssue
type SessionRuntimePhase = tabcore.SessionRuntimePhase
type SessionRuntimeView = tabcore.SessionRuntimeView
type SessionUsageStats = tabcore.SessionUsageStats
type TabMeta = tabcore.TabMeta
type ToolView = tabcore.ToolView
type TopicMeta = tabcore.TopicMeta
type UsageSourceStats = tabcore.UsageSourceStats
type WorkspaceTab = tabcore.WorkspaceTab
type asyncRuntimeEmitter = tabcore.AsyncRuntimeEmitter
type autoTopicTitleProposal = tabcore.AutoTopicTitleProposal
type buildSlot = tabcore.BuildSlot
type desktopGroup = tabcore.DesktopGroup
type desktopProject = tabcore.DesktopProject
type desktopProjectFile = tabcore.DesktopProjectFile
type desktopProjectGroup = tabcore.DesktopProjectGroup
type desktopRemoteTabEntry = tabcore.DesktopRemoteTabEntry
type desktopSessionRuntime = tabcore.DesktopSessionRuntime
type desktopTabEntry = tabcore.DesktopTabEntry
type desktopTabsFile = tabcore.DesktopTabsFile
type loadedTabSession = tabcore.LoadedTabSession
type modelSettingsApplyFailure = tabcore.ModelSettingsApplyFailure
type normalizedTabRuntime = tabcore.NormalizedTabRuntime
type pendingDisplayWrite = tabcore.PendingDisplayWrite
type runtimeSessionStatus = tabcore.RuntimeSessionStatus
type sessionBinding = tabcore.SessionBinding
type sessionRecoveryEvent = tabcore.SessionRecoveryEvent
type sessionRecoveryFailedEvent = tabcore.SessionRecoveryFailedEvent
type tabEventSink = tabcore.TabEventSink
type tabMetaExtras = tabcore.TabMetaExtras
type tabModelApplicationState = tabcore.TabModelApplicationState
type tabReconcileMemo = tabcore.TabReconcileMemo
type tabReconcileMemoKey = tabcore.TabReconcileMemoKey
type tabRuntimeSnapshot = tabcore.TabRuntimeSnapshot
type tabSessionGoalState = tabcore.TabSessionGoalState
type tabSessionMetaSnapshot = tabcore.TabSessionMetaSnapshot
type tabSessionProfile = tabcore.TabSessionProfile
type topicAutoTitleMeta = tabcore.TopicAutoTitleMeta
type topicSummary = tabcore.TopicSummary
type turnTraceHub = tabcore.TurnTraceHub
type turnTraceRecord = tabcore.TurnTraceRecord
type turnTraceSession = tabcore.TurnTraceSession
type wireEventTab = tabcore.WireEventTab

var CloneSessionUsageStats = tabcore.CloneSessionUsageStats
var RebindSourcesFromLedger = tabcore.RebindSourcesFromLedger
var acknowledgeProjectionForController = tabcore.AcknowledgeProjectionForController
var applyNormalizedRuntimeToTabLocked = tabcore.ApplyNormalizedRuntimeToTabLocked
var applyTabSessionProfile = tabcore.ApplyTabSessionProfile
var cleanDesktopPath = tabcore.CleanDesktopPath
var clearStaleTurnReservation = tabcore.ClearStaleTurnReservation
var cloneServerViewMap = tabcore.CloneServerViewMap
var cloneStringPtr = tabcore.CloneStringPtr
var containsDesktopString = tabcore.ContainsDesktopString
var createEmptySessionFile = tabcore.CreateEmptySessionFile
var currentTabCollaborationMode = tabcore.CurrentTabCollaborationMode
var currentTabGoal = tabcore.CurrentTabGoal
var currentTabGoalStatus = tabcore.CurrentTabGoalStatus
var currentTabMode = tabcore.CurrentTabMode
var currentTabToolApprovalMode = tabcore.CurrentTabToolApprovalMode
var defaultTabSessionProfile = tabcore.DefaultTabSessionProfile
var describeSessionBindingWorkspace = tabcore.DescribeSessionBindingWorkspace
var desktopConfigDir = tabcore.DesktopConfigDir
var detachedRuntimeTabID = tabcore.DetachedRuntimeTabID
var displayMessagesFromProjection = tabcore.DisplayMessagesFromProjection
var existingDirectory = tabcore.ExistingDirectory
var firstSubmissionID = tabcore.FirstSubmissionID
var hasPendingInterruptedRecovery = tabcore.HasPendingInterruptedRecovery
var historyToolResultFailed = tabcore.HistoryToolResultFailed
var isBackgroundJobLifecycleNotice = tabcore.IsBackgroundJobLifecycleNotice
var lastHistoryMessageIsUser = tabcore.LastHistoryMessageIsUser
var lastUserMessageContent = tabcore.LastUserMessageContent
var lazyTabNeedsBuildLocked = tabcore.LazyTabNeedsBuildLocked
var legacySessionTopicID = tabcore.LegacySessionTopicID
var lowSignalTopicTitle = tabcore.LowSignalTopicTitle
var newHistoryTodoArgsState = tabcore.NewHistoryTodoArgsState
var newTabID = tabcore.NewTabID
var newTopicID = tabcore.NewTopicID
var normalizeProjectColor = tabcore.NormalizeProjectColor
var normalizeTabMode = tabcore.NormalizeTabMode
var normalizeToolApprovalMode = tabcore.NormalizeToolApprovalMode
var normalizeWorkspaceRelPath = tabcore.NormalizeWorkspaceRelPath
var observeProjectionRetryForController = tabcore.ObserveProjectionRetryForController
var orderTabsActiveFirst = tabcore.OrderTabsActiveFirst
var orderedTopicIDs = tabcore.OrderedTopicIDs
var persistOrEnqueueDisplayWrite = tabcore.PersistOrEnqueueDisplayWrite
var persistedTabGoal = tabcore.PersistedTabGoal
var persistedTabMode = tabcore.PersistedTabMode
var persistedToolApprovalMode = tabcore.PersistedToolApprovalMode
var pinSessionToolApprovalMode = tabcore.PinSessionToolApprovalMode
var pinnedTopicIDs = tabcore.PinnedTopicIDs
var prependUniqueString = tabcore.PrependUniqueString
var projectRootKey = tabcore.ProjectRootKey
var readFileUTF8 = tabcore.ReadFileUTF8
var removeString = tabcore.RemoveString
var sameDesktopPath = tabcore.SameDesktopPath
var sameProjectOrder = tabcore.SameProjectOrder
var saveTelemetry = tabcore.SaveTelemetry
var scopeForTopicRoot = tabcore.ScopeForTopicRoot
var sessionBindingWorkspaceNotice = tabcore.SessionBindingWorkspaceNotice
var startupBuildSet = tabcore.StartupBuildSet
var successfulHistoryToolCallIDs = tabcore.SuccessfulHistoryToolCallIDs
var tabModeFromAxes = tabcore.TabModeFromAxes
var tabModeHasAutoApproveTools = tabcore.TabModeHasAutoApproveTools
var tabModeHasPlan = tabcore.TabModeHasPlan
var tabSnapshotRetryDelay = tabcore.TabSnapshotRetryDelay
var tallyUnifiedPatch = tabcore.TallyUnifiedPatch
var timedSubmitStage = tabcore.TimedSubmitStage
var toWireTabWithSubmission = tabcore.ToWireTabWithSubmission
var topicActivityStatusFromEvent = tabcore.TopicActivityStatusFromEvent
var topicCreatedAtForTree = tabcore.TopicCreatedAtForTree
var topicIDCreatedAt = tabcore.TopicIDCreatedAt
var topicTitleRoot = tabcore.TopicTitleRoot
var topicTitleUserTurnsFromSession = tabcore.TopicTitleUserTurnsFromSession
var uniqueStrings = tabcore.UniqueStrings
var workspaceCurrentText = tabcore.WorkspaceCurrentText
var workspaceGit = tabcore.WorkspaceGit
var workspaceGitDiffOutput = tabcore.WorkspaceGitDiffOutput
var workspaceGitHasHead = tabcore.WorkspaceGitHasHead
var workspaceGitOutputWithTimeout = tabcore.WorkspaceGitOutputWithTimeout
var workspaceRelPathFromGitPrefix = tabcore.WorkspaceRelPathFromGitPrefix
var writeLegacyProjectSidebarRecoveryMarker = tabcore.WriteLegacyProjectSidebarRecoveryMarker

var AutoTitleIdentityMu = tabcore.AutoTitleIdentityMu
var AutoTitleIdentitySeen = tabcore.AutoTitleIdentitySeen
var autoTitleDerivations = tabcore.AutoTitleDerivations

const TopicStatusBackgroundJob = tabcore.TopicStatusBackgroundJob
const TopicStatusDivergedRecovery = tabcore.TopicStatusDivergedRecovery
const TopicStatusError = tabcore.TopicStatusError
const TopicStatusPaused = tabcore.TopicStatusPaused
const TopicStatusStreaming = tabcore.TopicStatusStreaming
const TopicStatusThinking = tabcore.TopicStatusThinking
const TopicStatusWaitingConfirmation = tabcore.TopicStatusWaitingConfirmation
const defaultTopicTitle = tabcore.DefaultTopicTitle
const defaultTopicTitleEn = tabcore.DefaultTopicTitleEn
const defaultTopicTitleZhTW = tabcore.DefaultTopicTitleZhTW
const sessionRuntimeClosing = tabcore.SessionRuntimeClosing
const sessionRuntimeFailed = tabcore.SessionRuntimeFailed
const sessionRuntimeLeaseBlocked = tabcore.SessionRuntimeLeaseBlocked
const sessionRuntimeReady = tabcore.SessionRuntimeReady
const sessionRuntimeStarting = tabcore.SessionRuntimeStarting
const topicAutoTitlesFile = tabcore.TopicAutoTitlesFile
const topicCreatedAtsFile = tabcore.TopicCreatedAtsFile
const topicStatusBackgroundJob = tabcore.TopicStatusBackgroundJob
const topicStatusError = tabcore.TopicStatusError
const topicStatusPaused = tabcore.TopicStatusPaused
const topicStatusStreaming = tabcore.TopicStatusStreaming
const topicStatusThinking = tabcore.TopicStatusThinking
const topicStatusWaitingConfirmation = tabcore.TopicStatusWaitingConfirmation
const topicTitleSourceAuto = tabcore.TopicTitleSourceAuto
const topicTitleSourceManual = tabcore.TopicTitleSourceManual
const topicTitleSourcesFile = tabcore.TopicTitleSourcesFile
const topicTitlesFile = tabcore.TopicTitlesFile

// tl2010e 补漏（var 语义件，const 不可用）
var sessionLeaseAcquireHookForTest = tabcore.SessionLeaseAcquireHookForTest

var sessionLeaseLeakMinAge = tabcore.SessionLeaseLeakMinAge

var runtimeEventsEmitFallback = tabcore.RuntimeEventsEmitFallback

var appTurnTraceHub = tabcore.AppTurnTraceHub

type tabTelemetrySnapshot = tabcore.TabTelemetrySnapshot

var tabQualityFloor = tabcore.TabQualityFloor

const detachedIdleReleaseTick = tabcore.DetachedIdleReleaseTick

const sessionLeaseLeakSweepInterval = tabcore.SessionLeaseLeakSweepInterval

type runtimeEventEnvelope = tabcore.RuntimeEventEnvelope

var runtimeEventLagWarnThreshold = tabcore.RuntimeEventLagWarnThreshold
var runtimeEventLagWarnFunc = tabcore.RuntimeEventLagWarnFunc

type correlatedWireEventTab = tabcore.CorrelatedWireEventTab

const topicStatusDivergedRecovery = tabcore.TopicStatusDivergedRecovery

var topicStatusFromTurnDone = tabcore.TopicStatusFromTurnDone

type displayTurnBuffer = tabcore.DisplayTurnBuffer

var recordHistoryDisplayEvent = tabcore.RecordHistoryDisplayEvent
var submitAdmissionSlowWarn = tabcore.SubmitAdmissionSlowWarn

type tabDisplayState = tabcore.TabDisplayState

var toWireTab = tabcore.ToWireTab
var observeBridgeEnqueueSpan = tabcore.ObserveBridgeEnqueueSpan
var maxTraceTurnsPerSession = tabcore.MaxTraceTurnsPerSession

const workspaceChangeDetailLimit = tabcore.WorkspaceChangeDetailLimit
