package instances

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/wailsapp/wails/v2/pkg/options"
)

// tl2065 续段 A（scca）自 root remote_window.go 迁入（轻宿主注入形态）：
// 原 remoteWindowSingleInstanceLock(app *App) 仅消费 RemoteWindowHostKey/
// RemoteWindowOwnerID 两字段与 secondInstanceRemoteWindow 方法值，迁包后
// 显式传参；ID 哈希与前缀常量随迁。锁语义逐字节未动（无 REASONIX_DEV 旁路，
// 与主进程 SingleInstanceLock 的 dev 跳过形态不同——子窗口锁必须始终持有）。

// RemoteWindowInstanceIDPrefix is the Wails single-instance lock ID prefix
// for remote web-window child processes.
const RemoteWindowInstanceIDPrefix = "com.reasonix.desktop.remote."

// RemoteWindowInstanceID is the owner-and-host Wails SingleInstanceLock
// UniqueId for the remote window.
func RemoteWindowInstanceID(hostKey, ownerID string) string {
	digest := sha256.Sum256([]byte(hostKey + "|" + ownerID))
	return RemoteWindowInstanceIDPrefix + hex.EncodeToString(digest[:16])
}

// RemoteWindowSingleInstanceLock wires the child process's owner-and-host
// lock. The second instance never reaches the webview: Wails hands its argv
// to the existing window's OnSecondInstanceLaunch and exits at the gate, so
// the new ticket is consumed exactly once, by the window that owns the host.
func RemoteWindowSingleInstanceLock(hostKey, ownerID string, onSecondInstance func(options.SecondInstanceData)) *options.SingleInstanceLock {
	return &options.SingleInstanceLock{
		UniqueId:               RemoteWindowInstanceID(hostKey, ownerID),
		OnSecondInstanceLaunch: onSecondInstance,
	}
}
