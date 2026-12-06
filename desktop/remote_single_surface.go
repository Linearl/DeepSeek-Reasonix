package main

import (
	"context"
	"fmt"
)

// keepOnlyRemoteVisibleTab applies the workbench/creation one-surface policy
// after a remote tab has been registered. Local controllers with active work
// are detached exactly like local topic activation; inactive local bindings
// are closed, and other remote views drop only their event pumps while their
// managed Serve processes remain available in the project tree.
//
// The caller holds singleSurfaceMu, so local and remote navigation cannot add
// another visible surface while the snapshots and registry prune are in flight.
func (a *App) keepOnlyRemoteVisibleTab(tabID string) (TabMeta, error) {
	type localCandidate struct {
		id  string
		tab *WorkspaceTab
	}

	meta, remoteCancels, err := func() (TabMeta, []context.CancelFunc, error) {
		defer a.lockRuntimeMutation("prune-visible-tabs-for-remote")()
		a.sessionRemovalMu.Lock()
		defer a.sessionRemovalMu.Unlock()

		a.mu.Lock()
		candidates := make([]localCandidate, 0, len(a.tabs))
		for id, tab := range a.tabs {
			candidates = append(candidates, localCandidate{id: id, tab: tab})
		}
		a.mu.Unlock()

		// Snapshot while bindings remain visible and without a.Mu: controller
		// recovery can re-enter App. sessionRemovalMu keeps destructive session
		// operations away from the same files until the prune commits.
		for _, candidate := range candidates {
			if err := a.snapshotTabDurable(candidate.tab); err != nil {
				return TabMeta{}, nil, fmt.Errorf("save current session before switching tabs: %w", err)
			}
			if err := a.saveTabSessionMetaForCurrentSession(candidate.tab); err != nil {
				return TabMeta{}, nil, fmt.Errorf("save current session metadata before switching tabs: %w", err)
			}
		}

		a.mu.Lock()
		for _, candidate := range candidates {
			if a.tabs[candidate.id] != candidate.tab {
				a.mu.Unlock()
				return TabMeta{}, nil, fmt.Errorf("visible tabs changed while switching; retry")
			}
		}

		a.registry.Mu.Lock()
		target := a.registry.Tabs[tabID]
		if target == nil {
			a.registry.Mu.Unlock()
			a.mu.Unlock()
			return TabMeta{}, nil, fmt.Errorf("remote tab %q closed while opening", tabID)
		}
		remoteCancels := make([]context.CancelFunc, 0, len(a.registry.Tabs)-1)
		for id, tab := range a.registry.Tabs {
			if id == tabID {
				continue
			}
			if tab.Cancel != nil {
				remoteCancels = append(remoteCancels, tab.Cancel)
			}
			delete(a.registry.Tabs, id)
		}
		a.registry.Layout.ActiveID = tabID
		a.registry.Layout.Order = []string{tabID}
		a.registry.Layout.StripOrder = []string{tabID}
		meta := remoteTabMetaLocked(target)
		a.registry.Mu.Unlock()

		removedLocal := make([]*WorkspaceTab, 0, len(candidates))
		for _, candidate := range candidates {
			tab := candidate.tab
			if tab == nil || a.tabs[candidate.id] != tab {
				continue
			}
			if tab.Ctrl == nil || !tab.HasActiveRuntimeWork() {
				a.markTabRemovedLocked(tab)
			}
			removedLocal = append(removedLocal, tab)
			delete(a.tabs, candidate.id)
		}
		a.activeTabID = ""
		a.tabOrder = nil
		dir, entries, activeID, version := a.saveTabsCollectLocked()
		a.mu.Unlock()

		for _, tab := range removedLocal {
			a.removeVisibleTabRuntimeAdmissionHeld(tab)
		}
		a.saveTabsWrite(dir, entries, activeID, version)
		return meta, remoteCancels, nil
	}()
	if err != nil {
		return TabMeta{}, err
	}
	for _, cancel := range remoteCancels {
		cancel()
	}
	a.emitProjectTreeRuntimeChangedWithLegacy()
	return meta, nil
}
