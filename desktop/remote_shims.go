package main

// remote_shims.go — tl2012 E 批：desktopremote 域符号的 main 引用面兼容层
// （真源在 internal/desktop/remote；别名随 G 批与 tabcore_shims.go 一并退役）。
// 纪律一：互斥锁 var 不可值别名（会拷贝锁），锁引用一律直改包引用点。
// 纪律二（tl2070 波1/波2 ①a 登记制改写）：绑定面视图 DTO 随域迁移经「根别名
// 保形 + check-bridge-signatures EXPECTED_NAMESPACE_CLASS_COUNTS 登记」收口
// （settingsview 先例，用户已批）——波1 4 类+波2 13 类已漂移；
// 守护钉=remote_shell_pins_test.go。

import desktopremote "reasonix/desktop/internal/desktop/remote"

type remoteTab = desktopremote.Tab
type remoteTabRuntimeState = desktopremote.TabRuntimeState
type remoteTabSessionState = desktopremote.TabSessionState
type remoteTabTitleRefreshState = desktopremote.TabTitleRefreshState
type remoteTabOpenRegistration = desktopremote.TabOpenRegistration
type remoteTabOpenSelection = desktopremote.TabOpenSelection
type remoteTabSessionRouting = desktopremote.TabSessionRouting
type remoteTabPendingOpenSelection = desktopremote.TabPendingOpenSelection
type remoteModelApplicationState = desktopremote.TabModelApplicationState
type RemoteTabStateView = desktopremote.RemoteTabStateView
type remotePrefs = desktopremote.RemotePrefs

var downloadRemoteCLIBinary = desktopremote.DownloadRemoteCLIBinary
var editUserConfig = desktopremote.EditUserConfig
var editUserConfigIfChanged = desktopremote.EditUserConfigIfChanged
var remotePrefsSnapshot = desktopremote.RemotePrefsSnapshot
var remotePrefsPath = desktopremote.RemotePrefsPath
var remoteSessionPrefKey = desktopremote.RemoteSessionPrefKey
var remoteSessionTitleOverride = desktopremote.RemoteSessionTitleOverride
var remoteSessionPinned = desktopremote.RemoteSessionPinned
var remoteSessionPinnedLocked = desktopremote.RemoteSessionPinnedLocked
var updateRemotePrefsLocked = desktopremote.UpdateRemotePrefsLocked
var migrateRemoteSessionTitleOverride = desktopremote.MigrateRemoteSessionTitleOverride
var setRemoteSessionPinned = desktopremote.SetRemoteSessionPinned
var setRemoteSessionTitleOverride = desktopremote.SetRemoteSessionTitleOverride
var safeRemoteMarkdownImage = desktopremote.SafeRemoteMarkdownImage
var validateRemoteMarkdownImageURL = desktopremote.ValidateRemoteMarkdownImageURL
var saveLastRemoteWorkspace = desktopremote.SaveLastRemoteWorkspace
var remoteTabMetaLocked = desktopremote.RemoteTabMetaLocked
var remoteTabTopicID = desktopremote.RemoteTabTopicID
var remoteWorkspaceName = desktopremote.RemoteWorkspaceName

// ── tl2070 波1：状态机段迁包后的 main 引用面（真源 internal/desktop/remote）──
// wire 视图类型按 ①a 登记制随域迁移：别名保形（wails 绑定签名用 main 名，
// models.ts 类漂移经 check-bridge-signatures EXPECTED_NAMESPACE_CLASS_COUNTS
// 登记）。锁 var 同前纪律：锁引用一律直改包引用点，不在此别名。

type RemoteTabOpenOptions = desktopremote.RemoteTabOpenOptions
type RemoteAskAnswer = desktopremote.RemoteAskAnswer
type RemoteTabSnapshot = desktopremote.RemoteTabSnapshot
type RemoteSessionView = desktopremote.RemoteSessionView
type serveSessionEntry = desktopremote.ServeSessionEntry
type serveHTTPStatusError = desktopremote.ServeHTTPStatusError
type remoteTabProvisionalResume = desktopremote.TabProvisionalResume
type remoteTabStatusPayload = desktopremote.TabStatusPayload
type remoteRuntimeTarget = desktopremote.RuntimeTarget
type remoteRuntimeConnection = desktopremote.RuntimeConnection

const serveSnapshotMaxBytes = desktopremote.ServeSnapshotMaxBytes
const serveSessionsMaxBytes = desktopremote.ServeSessionsMaxBytes
const serveEventMaxBytes = desktopremote.ServeEventMaxBytes
const expectedSessionPathHeader = desktopremote.ExpectedSessionPathHeader
const expectedModelSettingsHeader = desktopremote.ExpectedModelSettingsHeader
const remoteTabStreamOpenStability = desktopremote.TabStreamOpenStability
const remoteTabReattachAttempts = desktopremote.TabReattachAttempts

var errRemoteTabStatusSuperseded = desktopremote.ErrTabStatusSuperseded
var lockRemoteTabRoute = desktopremote.LockTabRoute
var enterRemoteSession = desktopremote.EnterRemoteSession
var preflightRemoteSessionTarget = desktopremote.PreflightRemoteSessionTarget
var enterRemoteSessionTarget = desktopremote.EnterRemoteSessionTarget
var serveCurrentSession = desktopremote.ServeCurrentSession
var installRemoteTabAttachRoute = desktopremote.InstallTabAttachRoute
var commitRemoteTabAttachRoute = desktopremote.CommitTabAttachRoute
var resetRemoteTabForegroundRuntimeLocked = desktopremote.ResetTabForegroundRuntimeLocked
var adoptRemoteTabSessionPathLocked = desktopremote.AdoptTabSessionPathLocked
var probeRemoteTabFrame = desktopremote.ProbeTabFrame
var restoreRemoteTabProvisionalRouteLocked = desktopremote.RestoreTabProvisionalRouteLocked
var cloneRemotePendingEvents = desktopremote.CloneRemotePendingEvents
var remotePendingEventKey = desktopremote.RemotePendingEventKey
var newRemoteTabPendingOpenSelection = desktopremote.NewTabPendingOpenSelection
var consumeQueuedRemoteTabOpenSelectionLocked = desktopremote.ConsumeQueuedTabOpenSelectionLocked
var requeueRemoteTabOpenSelectionLocked = desktopremote.RequeueTabOpenSelectionLocked
var restoreRemoteTabOpenSelectionLocked = desktopremote.RestoreTabOpenSelectionLocked
var sanitizeRemoteHistory = desktopremote.SanitizeRemoteHistory
var applyRemoteTabStatusPayload = desktopremote.ApplyTabStatusPayload
var remoteTabReadyBarrier = desktopremote.TabReadyBarrier
var validRuntimeState = desktopremote.ValidRuntimeState
var acceptRemoteRuntimeStateLocked = desktopremote.AcceptRuntimeStateLocked
var markRemoteRuntimeUnknownLocked = desktopremote.MarkRuntimeUnknownLocked
var decodeRemoteRuntimeState = desktopremote.DecodeRuntimeState
var remoteSessionTransitionBusy = desktopremote.RemoteSessionTransitionBusy
var remoteSessionTakenOver = desktopremote.RemoteSessionTakenOver
var serveGet = desktopremote.ServeGet
var serveURL = desktopremote.ServeURL
var newServeHTTPClient = desktopremote.NewServeHTTPClient
var servePost = desktopremote.ServePost
var servePostForSession = desktopremote.ServePostForSession
var servePostSessionPath = desktopremote.ServePostSessionPath
var servePostSessionPathForSession = desktopremote.ServePostSessionPathForSession
var serveDo = desktopremote.ServeDo
var serveDoForSession = desktopremote.ServeDoForSession
var serveHandshake = desktopremote.ServeHandshake
var serveSessions = desktopremote.ServeSessions
var singleCurrentServeSession = desktopremote.SingleCurrentServeSession
var remoteSessionRunningConflict = desktopremote.SessionRunningConflict
var remoteSessionRunning = desktopremote.SessionRunning
var remoteAuthoritativeSessionTitle = desktopremote.AuthoritativeSessionTitle
var reconcileTabStripOrder = desktopremote.ReconcileTabStripOrder
var removeRemoteTabOrderID = desktopremote.RemoveTabOrderID

// ── tl2070 波2：serve 段（manager/watchdog/model 协议核）迁包后的引用面 ──

type RemoteHostView = desktopremote.RemoteHostView
type RemoteHostInput = desktopremote.RemoteHostInput
type RemoteFingerprintView = desktopremote.RemoteFingerprintView
type RemoteConnectionStatusView = desktopremote.RemoteConnectionStatusView
type RemoteSecretPromptView = desktopremote.RemoteSecretPromptView
type RemoteKnownHostLocationView = desktopremote.RemoteKnownHostLocationView
type RemoteConnectionErrorDetailsView = desktopremote.RemoteConnectionErrorDetailsView
type RemoteDirEntry = desktopremote.RemoteDirEntry
type RemoteDirPageView = desktopremote.RemoteDirPageView
type RemoteFilePreview = desktopremote.RemoteFilePreview
type RemoteWriteResult = desktopremote.RemoteWriteResult
type RemoteForwardInput = desktopremote.RemoteForwardInput
type RemoteForwardView = desktopremote.RemoteForwardView
type RemoteServerView = desktopremote.RemoteServerView
type remoteEventSink = desktopremote.EventSink
type remoteKernel = desktopremote.Kernel
type desktopRemoteManager = desktopremote.Manager
type managedHost = desktopremote.ManagedHost
type serveEntry = desktopremote.ServeEntry
type remoteSecretAnswer = desktopremote.SecretAnswer
type desktopSSHClient = desktopremote.SSHClient
type remoteModelSettingsStatus = desktopremote.ModelSettingsStatus
type remoteModelSettingsRejection = desktopremote.ModelSettingsRejection

const remoteModelSettingsUpgradeHint = desktopremote.ModelSettingsUpgradeHint

var newDesktopRemoteManager = desktopremote.NewManager
var applyRemoteConnectionError = desktopremote.ApplyRemoteConnectionError
var serveURLWithToken = desktopremote.ServeURLWithToken
var desktopCLIBinaryPath = desktopremote.DesktopCLIBinaryPath
var desktopCLIBinaryNames = desktopremote.DesktopCLIBinaryNames
var desktopNormalizeBind = desktopremote.DesktopNormalizeBind
var hostEntryToView = desktopremote.HostEntryToView
var inputToHostEntry = desktopremote.InputToHostEntry
var forwardEntriesToViews = desktopremote.ForwardEntriesToViews
var statusString = desktopremote.StatusString
var preserveRemoteHostHiddenFields = desktopremote.PreserveRemoteHostHiddenFields
var preserveRemoteHostImportSettings = desktopremote.PreserveRemoteHostImportSettings
var applyRemoteCredentialInput = desktopremote.ApplyRemoteCredentialInput
var hasUsableServeForward = desktopremote.HasUsableServeForward
var managedOperationContext = desktopremote.ManagedOperationContext
var closeManagedHost = desktopremote.CloseManagedHost
var desktopAuthForHost = desktopremote.DesktopAuthForHost
var credentialModeView = desktopremote.CredentialModeView
var normalizeCredentialMode = desktopremote.NormalizeCredentialMode
var isRemoteModelSettingsUnsupported = desktopremote.IsModelSettingsUnsupported
var credentialProxyScope = desktopremote.CredentialProxyScope
var remoteSnapshotProviderName = desktopremote.SnapshotProviderName
var remoteModelSettingsRequest = desktopremote.ModelSettingsRequest
var applyRemoteModelSettingsSnapshot = desktopremote.ApplyModelSettingsSnapshot

// ── tl2083 波3：项目 pin 路径解析迁包后的 main 引用面 ──
var resolveOverlappingWorkspace = desktopremote.ResolveOverlappingWorkspace

// ── tl2083 波3 批3：inbox wire 类型漂移后的 main 引用面 ──
type InboxSnapshotView = desktopremote.InboxSnapshotView
type InboxItemView = desktopremote.InboxItemView
type InboxReceiptView = desktopremote.InboxReceiptView
