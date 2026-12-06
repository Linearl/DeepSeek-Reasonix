package main

import (
	"context"
	"fmt"
	"net/http"
)

func (a *App) installRemoteTabAttachPump(ctx context.Context, tabID string, tab *remoteTab, client *http.Client, base, token, targetPath string, installRoute bool) (context.Context, uint64, uint64, error) {
	tab.RouteEventMu.Lock()
	a.registry.Mu.Lock()
	if a.registry.Tabs[tabID] != tab {
		a.registry.Mu.Unlock()
		tab.RouteEventMu.Unlock()
		return nil, 0, 0, fmt.Errorf("remote tab %q closed during bootstrap", tabID)
	}
	// Retire any pump installed by a concurrent reconnect so exactly one
	// generation owns the event stream.
	tab.Gen++
	if tab.Cancel != nil {
		tab.Cancel()
	}
	tab.Client = client
	tab.Base = base
	tab.Token = token
	if installRoute {
		commitRemoteTabAttachRoute(tab, targetPath, false)
	}
	attachPathRevision := tab.Routing.PathRevision
	gen := tab.Gen
	pumpCtx, cancelPump := context.WithCancel(ctx)
	tab.Cancel = cancelPump
	a.registry.Mu.Unlock()
	tab.RouteEventMu.Unlock()

	return pumpCtx, gen, attachPathRevision, nil
}
