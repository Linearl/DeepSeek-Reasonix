package main

// remote_shells.go — tl2012 E 批绑定面委托壳（D14：壳只委托不实现）。
// 域实现在 internal/desktop/remote；本文件每壳 3-5 行，签名与迁移前一致
// （wails 绑定面零漂移）。

import desktopremote "reasonix/desktop/internal/desktop/remote"

// RemoteLastWorkspace returns the last workspace the given host was used with.
func (a *App) RemoteLastWorkspace(hostID string) string {
	return desktopremote.RemoteLastWorkspace(hostID)
}

// AddRemoteProject pins a remote workspace as a project tab shell.
func (a *App) AddRemoteProject(hostID, workspace string) (RemoteProjectView, error) {
	return desktopremote.AddRemoteProject(hostID, workspace)
}

// RemoveRemoteProject unpins a remote workspace project shell.
func (a *App) RemoveRemoteProject(hostID, workspace string) error {
	return desktopremote.RemoveRemoteProject(hostID, workspace)
}

// ScanRemoteLegacyWorkbenchData reports legacy remote workbench leftovers.
func (a *App) ScanRemoteLegacyWorkbenchData() LegacyWorkbenchDataView {
	return desktopremote.ScanRemoteLegacyWorkbenchData()
}

// CleanRemoteLegacyWorkbenchData removes legacy remote workbench leftovers.
func (a *App) CleanRemoteLegacyWorkbenchData(target string) error {
	return desktopremote.CleanRemoteLegacyWorkbenchData(target)
}
