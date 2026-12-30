package main

import (
	"fmt"
	"log/slog"
)

func (a *App) closeTabAtTarget(tabID string, allowDetach bool, target *gatewayTabActionTarget) error {
	replenishScope, replenishRoot := a.replenishScopeForTab(tabID)
	err := a.closeTabRuntime(tabID, allowDetach, target)
	if err != nil {
		return err
	}
	a.emitProjectTreeRuntimeChangedWithLegacy()
	// tl1290: closing the last tab no longer refuses (see closeTabRuntime);
	// instead the removal is followed by a fresh blank session tab so the
	// desktop never ends up with an empty tab strip (browser convention).
	a.replenishLastTabSurface(replenishScope, replenishRoot)
	return nil
}

// prepareTabClose runs under the host's runtime and removal barriers.
// A snapshot can call back into App, so never hold App.mu across persistence.
func (a *App) prepareTabClose(tabID string, target *gatewayTabActionTarget) (*WorkspaceTab, error) {
	a.mu.RLock()
	tab := a.tabs[tabID]
	if target != nil {
		if err := target.checkLocked(tab); err != nil {
			a.mu.RUnlock()
			return nil, err
		}
	}
	a.mu.RUnlock()
	if tab == nil {
		return nil, fmt.Errorf("tab %q not found", tabID)
	}
	if target != nil {
		if err := target.checkBeforeSave(a, tabID); err != nil {
			return nil, err
		}
	}

	if err := a.snapshotTabDurable(tab); err != nil {
		// tl1201: retry a stale write lease once to avoid a close loop.
		// A held lease or any other save failure must still block close.
		if isSessionWriteAuthorityError(err) {
			if target != nil {
				if check := target.checkBeforeSave(a, tabID); check != nil {
					return nil, check
				}
			}
			if a.restoreTabWriteAuthorityAfterStale(tab) {
				err = a.snapshotTabDurable(tab)
			}
		}
		if err != nil {
			slog.Warn("desktop: snapshot before closing tab failed", "tab", tabID, "err", err)
			return nil, fmt.Errorf("save current session before closing tab: %w", err)
		}
	}
	if target != nil {
		if err := target.checkBeforeSave(a, tabID); err != nil {
			return nil, err
		}
	}
	if err := a.saveTabSessionMetaForCurrentSession(tab); err != nil {
		slog.Warn("desktop: session metadata before closing tab failed", "tab", tabID, "err", err)
		return nil, fmt.Errorf("save current session metadata before closing tab: %w", err)
	}
	return tab, nil
}

// unlinkClosingTabLocked commits the terminal gate and visible removal under
// App.mu. The caller captures the controller and sink before dropping the lock.
func (a *App) unlinkClosingTabLocked(tabID string, tab *WorkspaceTab, allowDetach bool, target *gatewayTabActionTarget) ([]*terminalSession, error) {
	var detachedTerminals []*terminalSession
	if target != nil {
		if err := target.checkLocked(a.tabs[tabID]); err != nil {
			return nil, err
		}
		detachedTerminals = a.terminals.detachForTab(tabID)
	} else {
		if current := a.tabs[tabID]; current != tab {
			if current == nil {
				return nil, fmt.Errorf("tab %q not found", tabID)
			}
			return nil, fmt.Errorf("tab %q changed while closing", tabID)
		}
		if !allowDetach && tab.HasActiveRuntimeWork() {
			return nil, fmt.Errorf("task still has active work")
		}
	}
	if target != nil || tab.Ctrl == nil || !tab.HasActiveRuntimeWork() {
		a.markTabRemovedLocked(tab)
	}
	ordered := a.orderedTabIDsLocked()
	closedIndex := -1
	for i, id := range ordered {
		if id == tabID {
			closedIndex = i
			break
		}
	}
	delete(a.tabs, tabID)
	a.removeTabOrderLocked(tabID)
	wasActive := a.activeTabID == tabID
	if wasActive {
		a.activeTabID = ""
		if len(a.tabOrder) > 0 {
			nextIndex := max(closedIndex, 0)
			if nextIndex >= len(a.tabOrder) {
				nextIndex = len(a.tabOrder) - 1
			}
			a.activeTabID = a.tabOrder[nextIndex]
		}
	}
	a.saveTabsLocked()
	return detachedTerminals, nil
}
