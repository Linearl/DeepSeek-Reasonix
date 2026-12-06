package main

// remote_shims.go — tl2012 E 批：desktopremote 域符号的 main 引用面兼容层
// （真源在 internal/desktop/remote；别名随 G 批与 tabcore_shims.go 一并退役）。
// 纪律：互斥锁 var 不可值别名（会拷贝锁），锁引用一律直改包引用点。

import desktopremote "reasonix/desktop/internal/desktop/remote"

type RemoteHostView = desktopremote.RemoteHostView
type RemoteHostInput = desktopremote.RemoteHostInput
type RemoteFingerprintView = desktopremote.RemoteFingerprintView
type RemoteConnectionStatusView = desktopremote.RemoteConnectionStatusView
type RemoteSecretPromptView = desktopremote.RemoteSecretPromptView
type RemoteKnownHostLocationView = desktopremote.RemoteKnownHostLocationView
type RemoteConnectionErrorDetailsView = desktopremote.RemoteConnectionErrorDetailsView
type RemoteDirEntry = desktopremote.RemoteDirEntry
type RemoteFilePreview = desktopremote.RemoteFilePreview
type RemoteWriteResult = desktopremote.RemoteWriteResult
type RemoteForwardInput = desktopremote.RemoteForwardInput
type RemoteForwardView = desktopremote.RemoteForwardView
type RemoteServerView = desktopremote.RemoteServerView
type RemoteProjectView = desktopremote.RemoteProjectView
type LegacyWorkbenchDataView = desktopremote.LegacyWorkbenchDataView
type remoteKernel = desktopremote.Kernel
type remoteTab = desktopremote.Tab
type remoteTabRuntimeState = desktopremote.TabRuntimeState
type remoteTabSessionState = desktopremote.TabSessionState
type remoteTabTitleRefreshState = desktopremote.TabTitleRefreshState
type remoteTabOpenRegistration = desktopremote.TabOpenRegistration
type remoteTabOpenSelection = desktopremote.TabOpenSelection
type remoteTabSessionRouting = desktopremote.TabSessionRouting
type remoteTabPendingOpenSelection = desktopremote.TabPendingOpenSelection
type remoteModelApplicationState = desktopremote.TabModelApplicationState
type remotePrefs = desktopremote.RemotePrefs

var downloadRemoteCLIBinary = desktopremote.DownloadRemoteCLIBinary
var editUserConfig = desktopremote.EditUserConfig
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
var isRemoteSubpath = desktopremote.IsRemoteSubpath
var resolveOverlappingWorkspace = desktopremote.ResolveOverlappingWorkspace
var safeRemoteMarkdownImage = desktopremote.SafeRemoteMarkdownImage
var validateRemoteMarkdownImageURL = desktopremote.ValidateRemoteMarkdownImageURL
var saveLastRemoteWorkspace = desktopremote.SaveLastRemoteWorkspace
var remoteProjectNodes = desktopremote.RemoteProjectNodes

var remoteWorkspaceName = desktopremote.RemoteWorkspaceName
