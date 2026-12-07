package main

// remote_credproxy_seam.go — tl2070 波2：credProxy 域接缝（§8.3 跨域登记
// 「model_settings→credProxy 域」的落地面）。desktopremote.Manager 的
// CredentialProxySeam 由本文件装配：App 导出事件包装（EventSink 跨包实现
// 面）+ SwitchModel/RegisterTrackedRoutes/PinOwnership 三闭包——闭包捕获
// mgr 以复用包内核校验（managed 身份校验/隧道开着）。原
// SwitchCredentialProxyModel 的 App 段与 registerTrackedCredentialRoutes
// 主体迁为闭包。
// 装配点纪律（W2 判据 #2）：NewApp 与测试 helper 双点——装配走
// installRemoteCredentialProxySeam(a, mgr)，两处必须同步。

import (
	"context"
	"fmt"

	desktopremote "reasonix/desktop/internal/desktop/remote"
	"reasonix/internal/config"
)

// appRemoteEventSink adapts *App to desktopremote.EventSink without exposing
// exported methods on App（wails 绑定 App 导出方法——seam 不得扩绑定面，
// bridge-signatures 977 基线即红；tl2070 波2 实测判据）。
type appRemoteEventSink struct{ a *App }

func (s appRemoteEventSink) OnStatus(v RemoteConnectionStatusView)          { s.a.onStatus(v) }
func (s appRemoteEventSink) OnForwards(hostID string, f []RemoteForwardView) { s.a.onForwards(hostID, f) }
func (s appRemoteEventSink) OnServer(v RemoteServerView)                    { s.a.onServer(v) }

// installRemoteCredentialProxySeam builds the credProxy-domain seam for the
// manager (tl2070 波2).
func installRemoteCredentialProxySeam(a *App, mgr *desktopremote.Manager) *desktopremote.CredentialProxySeam {
	return &desktopremote.CredentialProxySeam{
		SwitchModel: func(ctx context.Context, probe *desktopremote.CredentialProxySwitchProbe) error {
			port, err := a.credentialProxyPort()
			if err != nil {
				return err
			}
			if !mgr.PinModelSettingsOwnership(probe.HostID, probe.Workspace, probe.Managed, probe.Status) {
				return fmt.Errorf("remote Serve must support ordered model settings ownership")
			}
			remotePort, err := desktopremote.EnsureCredentialProxyForward(mgr.SSHClientFor(probe.HostID), probe.HostID, port)
			if err != nil {
				return fmt.Errorf("credential proxy: reverse tunnel: %w", err)
			}
			cfg, err := config.LoadModelRuntimeSnapshot(".")
			if err != nil {
				return err
			}
			bundle, remoteRef, err := a.buildRemoteModelSettings(probe.HostID, probe.Workspace, probe.NextRef, remotePort, cfg)
			if err != nil {
				return err
			}
			if _, err := a.installRemoteModelSettingsSnapshot(ctx, probe.Client, probe.Base, probe.HostID, probe.Workspace, probe.ExpectedPath, remoteRef, bundle, probe.Status); err != nil {
				return err
			}
			a.registry.Mu.Lock()
			for _, tab := range a.registry.Tabs {
				if tab != nil && tab.Ref.HostID == probe.HostID && tab.Ref.Workspace == probe.Workspace && tab.Routing.CurrentPath == probe.ExpectedPath {
					tab.Settings.Revision = bundle.Revision
					tab.Settings.Failure = ""
					tab.Settings.Generation = tab.Gen
					tab.Settings.SessionPath = probe.ExpectedPath
				}
			}
			a.registry.Mu.Unlock()
			return nil
		},
		RegisterTrackedRoutes: func(hostID, workspace string) (string, string, string, int, string, error) {
			var first credentialProxyRouteInfo
			for index, tracked := range mgr.TrackedCredentialWorkspaces(hostID, workspace) {
				registered, err := a.registerCredentialProxyRoute(hostID, tracked)
				if err != nil {
					return "", "", "", 0, "", err
				}
				if index == 0 {
					first = registered
				}
			}
			return first.token, first.model, first.kind, first.port, first.revision, nil
		},
		PinOwnership: func(host, workspace string, status desktopremote.ModelSettingsStatus) bool {
			return a.pinCredentialProxyOwnership(host, workspace, status)
		},
	}
}
