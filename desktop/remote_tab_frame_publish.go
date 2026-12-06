package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reasonix/desktop/internal/desktop/procutil"
	"time"
)

func (a *App) publishRemoteTabFrame(tabID string, gen uint64, sessionPath, kind string, frame json.RawMessage) bool {
	return a.publishRemoteTabFrameForRoute(tabID, nil, nil, gen, sessionPath, false, kind, frame)
}

// publishRemoteTabFrameForRoute holds the tab's route/event boundary from the
// final route validation through frontend publication. A concurrent adoption
// therefore publishes its barrier wholly before or after the validated frame.
func (a *App) publishRemoteTabFrameForRoute(tabID string, expectedTab *remoteTab, expectedClient *http.Client, gen uint64, sessionPath string, requireRehydrating bool, kind string, frame json.RawMessage) bool {
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	a.registry.Mu.Unlock()
	if tab == nil {
		return false
	}
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	return a.publishRemoteTabFrameForRouteLocked(tabID, tab, expectedTab, expectedClient, gen, sessionPath, requireRehydrating, kind, frame)
}

// publishRemoteTabFrameForRouteLocked publishes while tab.RouteEventMu is held.
func (a *App) publishRemoteTabFrameForRouteLocked(tabID string, tab, expectedTab *remoteTab, expectedClient *http.Client, gen uint64, sessionPath string, requireRehydrating bool, kind string, frame json.RawMessage) bool {
	a.registry.Mu.Lock()
	current := a.registry.Tabs[tabID]
	valid := current == tab && current.Gen == gen &&
		(expectedTab == nil || current == expectedTab) &&
		(expectedClient == nil || current.Client == expectedClient) &&
		(sessionPath == "" || current.Routing.CurrentPath == sessionPath) &&
		(!requireRehydrating || current.Routing.RehydratingPath == sessionPath)
	a.registry.Mu.Unlock()
	if !valid {
		return false
	}
	refreshRuntime := false
	switch kind {
	case "turn_started":
		a.recordRemoteTabTurnStarted(tabID, gen, frame)
		refreshRuntime = true
	case "approval_request", "ask_request":
		a.cacheRemotePendingEvent(tabID, gen, kind, frame)
		refreshRuntime = true
	case "extension_surface":
		refreshRuntime = a.registry.CacheRemotePendingExtensionForm(tabID, gen, frame)
	case "turn_done":
		a.completeRemoteTabTurn(tabID, gen)
	case "prompt_closed":
		// 任务536: the prompt is gone backend-side (cancel/timeout/refusal), so
		// the cached panel frame must not survive a reconnect replay — a remote
		// tab would otherwise re-show a dead ask/approval panel whose every
		// submission is refused with "prompt is not pending".
		a.expireRemotePendingPromptEvent(tabID, gen, frame)
	}
	a.emitRemoteEvent(fmt.Sprintf("remote-tab:%s:event", tabID), frame)
	if refreshRuntime {
		procutil.GoRemoteTabSafe(&a.registry.Tasks, "remoteTabRuntimeStatus", func() { _, _ = a.RemoteTabStatus(tabID) }, a.panicSink)
	}
	if kind == "turn_done" {
		// Capture the durable session name immediately, closing the window
		// where a replacement Serve could otherwise lose a just-finished
		// conversation before the slower generated-title refresh runs.
		procutil.GoRemoteTabSafe(&a.registry.Tasks, "remoteTabTitle", func() {
			_, _ = a.RemoteTabStatus(tabID)
			// The serve generates the session title from the finished
			// conversation; pick it up shortly after the turn settles.
			time.Sleep(1500 * time.Millisecond)
			a.refreshRemoteTabTitle(tabID)
		}, a.panicSink)
	}
	return true
}
