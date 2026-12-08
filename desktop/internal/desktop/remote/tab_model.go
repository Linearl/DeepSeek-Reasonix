package desktopremote

import (
	"strings"

	"reasonix/internal/config"
)

// tab_model.go — tl2083 泵链余量收尾批：workspace 级模型选择与本地代理判定
// 纯 Registry 函数自 main（binds_remote.go）迁入。零 App 能力触点。

// DesktopModelForWorkspace returns the model of the newest assigned tab bound
// to (hostID, workspace); the credential proxy uses it as the workspace
// default. Ties resolve to the highest ModelSeq.
func (r *Registry) DesktopModelForWorkspace(hostID, workspace string) string {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	var selected string
	var selectedSeq uint64
	for _, tab := range r.Tabs {
		if tab == nil || tab.Ref.HostID != hostID || tab.Ref.Workspace != workspace || strings.TrimSpace(tab.Model) == "" {
			continue
		}
		if tab.ModelSeq >= selectedSeq {
			selected, selectedSeq = tab.Model, tab.ModelSeq
		}
	}
	return selected
}

// RemoteTabLocalProxy reports whether the host's credential-proxy mode is on
// for tabID's bound host（原 main remoteTabLocalProxy 主体）.
func (r *Registry) RemoteTabLocalProxy(tabID string) bool {
	hostID, ok := r.TabHostID(tabID)
	if !ok {
		return false
	}
	cfg, err := config.Load()
	if err != nil {
		return false
	}
	host, ok := cfg.RemoteHost(hostID)
	return ok && host.CredentialProxyEnabled()
}
