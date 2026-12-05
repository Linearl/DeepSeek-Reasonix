package main

import (
	"reasonix/internal/control"
)

func (a *App) balanceRequestTarget(tabID string) (*WorkspaceTab, control.SessionAPI, uint64) {
	a.mu.RLock()
	tab := a.tabByIDLocked(tabID)
	var ctrl control.SessionAPI
	if tab != nil {
		ctrl = tab.Ctrl
	}
	a.mu.RUnlock()
	if tab == nil || ctrl == nil {
		return nil, nil, 0
	}
	return tab, ctrl, tab.RuntimeDisplayGeneration()
}

func (a *App) applyBalanceDisplayHint(tabID string, target *WorkspaceTab, ctrl control.SessionAPI, requested, primary string, generation uint64) {
	if requested != "" || primary == "" || a.balanceDisplayCurrency() != "" {
		return
	}
	// A response from an old tab, model, session, or display preference may
	// never rebind the current session.
	a.mu.RLock()
	current := a.tabByIDLocked(tabID)
	currentController := current != nil && current.Ctrl == ctrl
	a.mu.RUnlock()
	if current == target && currentController {
		target.SelectRuntimeDisplayCurrencyAtGeneration(primary, generation)
	}
}
