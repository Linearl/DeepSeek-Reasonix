package main

// remote_shells.go — tl2012 E 批绑定面委托壳（D14：壳只委托不实现）。
// 域实现在 internal/desktop/remote；本文件每壳 3-5 行，签名与迁移前一致
// （wails 绑定面零漂移）。带视图 DTO 返回值的方法留原文件全实现（tl2012
// 判据：绑定签名类型必须留绑定包，wails d.ts 按定义包限定名）。

import desktopremote "reasonix/desktop/internal/desktop/remote"

// RemoteLastWorkspace returns the last workspace the given host was used with.
func (a *App) RemoteLastWorkspace(hostID string) string {
	return desktopremote.RemoteLastWorkspace(hostID)
}
