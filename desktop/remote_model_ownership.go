package main

import (

	"reasonix/internal/config"
)

type credentialProxyOwnership struct {
	config.ModelSettingsOwnership
	pending map[string]string
	latest  remoteModelSettingsStatus
}





func (m *desktopRemoteManager) pinModelSettingsOwnership(app *App, host, workspace string, managed *managedHost, status remoteModelSettingsStatus) bool {
	// No route-lock holder calls into the manager. Keep identity validation and
	// pin together so a replaced connection cannot restore an old incarnation.
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hosts[host] == managed && app.pinCredentialProxyOwnership(host, workspace, status)
}




