package main

import (
	"net/http"
	"strings"

	"reasonix/internal/agent"
	"reasonix/internal/servepool"
)

// A targeted wake must never enter the general open chain: it can follow a
// continuation, promote a detached runtime or create a replacement tab.
func openBoundGatewayTab(a *App, req servepool.TabOpenRequest, scope, root string) servepool.TabBridgeResponse {
	id, version := strings.TrimSpace(req.ExpectedTabID), strings.TrimSpace(req.ExpectedBindVersion)
	path := strings.TrimSpace(req.SessionPath)
	if id == "" || version == "" || path == "" {
		return codedTabActionError(http.StatusBadRequest, "missing_target_identity", "expectedTabId, expectedBindVersion and sessionPath are required together")
	}
	target := a.gatewayActionTarget(id)
	if target == nil || target.path != path || tabBindVersion(target.generation) != version ||
		a.registry == nil || a.registry.IsTab(id) {
		return tabBindingConflict()
	}
	entry, ok := a.gatewayTabEntry(id)
	if !ok || !matchesBoundOpen(entry, req, scope, root, path, version) {
		return tabBindingConflict()
	}
	if target.ctrl != nil {
		if target.ctrl.SessionPath() != path {
			return tabBindingConflict()
		}
	} else {
		pinned, ok := pinnedTabSessionPathForBuild(scope, root, desktopSessionDir(root), path)
		if !ok || pinned != path || agent.IsCleanupPending(path) {
			return tabBindingConflict()
		}
		if owner, found := a.resolveSessionBinding(path); found && (owner.Scope != scope || (scope == "project" && !sameProjectRoot(owner.WorkspaceRoot, root))) {
			return tabBindingConflict()
		}
	}
	start, refusal := target.reserveWake(a, entry)
	if refusal != nil {
		return *refusal
	}
	if start != nil {
		start()
	}
	return servepool.TabBridgeResponse{Entry: &entry}
}

func matchesBoundOpen(entry servepool.TabListEntry, req servepool.TabOpenRequest, scope, root, path, version string) bool {
	project, topic := strings.TrimSpace(req.ProjectID), strings.TrimSpace(req.TopicID)
	return entry.SessionPath == path && entry.BindVersion == version && entry.Scope == scope &&
		(scope == "global" || (scope == "project" && root != "")) &&
		(root == "" || sameProjectRoot(entry.WorkspaceRoot, root)) &&
		(project == "" || project == entry.ProjectID) && (topic == "" || topic == entry.TopicID)
}

// Recheck after off-lock metadata reads. The build reservation and the
// local/remote ownership check share one critical section.
func (target *gatewayTabActionTarget) reserveWake(a *App, entry servepool.TabListEntry) (func(), *servepool.TabBridgeResponse) {
	a.runtimeAdmissionMu.RLock()
	defer a.runtimeAdmissionMu.RUnlock()
	release, err := a.beginProjectRuntimeAdmission(entry.Scope, entry.WorkspaceRoot)
	if err != nil {
		return nil, codedTabActionErrorPtr(http.StatusServiceUnavailable, "open_failed", err.Error())
	}
	defer release()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	tab := a.tabs[entry.TabID]
	_, remote := a.registry.Tabs[entry.TabID]
	conflict := tabBindingConflict()
	if remote || tab != target.tab || tab.ID != entry.TabID || tab.Closing || tab.Removed || a.shuttingDown.Load() ||
		tab.SessionGeneration != target.generation || tab.SessionPath != target.path ||
		(target.ctrl != nil && tab.Ctrl != target.ctrl) ||
		tab.Scope != entry.Scope || tab.WorkspaceRoot != entry.WorkspaceRoot || tab.TopicID != entry.TopicID {
		return nil, &conflict
	}
	if tab.ReadOnly || tab.Takeover.Spectator {
		return nil, codedTabActionErrorPtr(http.StatusConflict, "channel_read_only", "the channel is read-only")
	}
	if !lazyTabNeedsBuildLocked(tab) {
		return nil, nil
	}
	// claimSessionRuntime can otherwise adopt a different visible or
	// detached owner. Reserve this session key together with the build.
	key := sessionRuntimeKey(target.path)
	for _, other := range a.runtimeTabsLocked() {
		if other != tab && sessionRuntimeKey(tabCurrentSessionPath(other)) == key {
			return nil, &conflict
		}
	}
	if !a.bindSessionRuntimeKeyLocked(tab, target.path) {
		return nil, &conflict
	}
	return reserveTabControllerBuildLocked(a, tab), nil
}
