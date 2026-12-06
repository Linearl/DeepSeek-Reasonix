package main

// remote_shims.go — tl2012 E 批：desktopremote 域符号的 main 引用面兼容层
// （真源在 internal/desktop/remote；别名随 G 批与 tabcore_shims.go 一并退役）。
// 纪律一：互斥锁 var 不可值别名（会拷贝锁），锁引用一律直改包引用点。
// 纪律二：wails 绑定签名里的视图 DTO 类型必须留在绑定包（main）——wails d.ts
// 按定义包限定类型名，入包即漂移绑定面（tl2012 实测判据），故无视图别名。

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
