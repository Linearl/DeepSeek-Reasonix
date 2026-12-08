package main

import (
	"reasonix/desktop/internal/desktop/appstate"
	desktopremote "reasonix/desktop/internal/desktop/remote"
	"strings"
	"testing"
	"time"
)

func waitForTabState(t *testing.T, a *App, tabID, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		a.registry.Mu.Lock()
		tab := a.registry.Tabs[tabID]
		state := ""
		if tab != nil {
			state = tab.State
		}
		a.registry.Mu.Unlock()
		if state == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("remote tab %s state = %q, want %q", tabID, state, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitForRemoteTabError(t *testing.T, a *App, tabID, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		a.registry.Mu.Lock()
		tab := a.registry.Tabs[tabID]
		message := ""
		if tab != nil {
			message = tab.Err
		}
		a.registry.Mu.Unlock()
		if strings.Contains(message, want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("remote tab %s error = %q, want text %q", tabID, message, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// newAppWithRemoteRegistry builds an App whose remote tab registry is seeded
// with the given tabs (and optional layout). Test-side replacement for the
// removed App{remoteTabs: ...} struct literals (tl2012 W1: state moved to
// desktopremote.Registry).
func newAppWithRemoteRegistry(tabs map[string]*remoteTab, layout ...appstate.RemoteTabLayoutState) *App {
	a := &App{registry: desktopremote.NewRegistry()}
	a.registry = desktopremote.NewRegistry()
	wireRemoteRegistryHooks(a)
	if tabs != nil {
		a.registry.Tabs = tabs
	}
	if len(layout) > 0 {
		a.registry.Layout = layout[0]
	}
	return a
}

// newBareApp is the test-side replacement for &App{} where the test touches
// the remote registry (tl2012 W1): registry is lazily required by onStatus
// and the tab publication paths.
func newBareApp() *App {
	a := &App{registry: desktopremote.NewRegistry()}
	a.registry = desktopremote.NewRegistry()
	wireRemoteRegistryHooks(a)
	return a
}

// wireRemoteRegistryHooks installs the same hook set NewApp uses so tests
// that bypass the constructor still get event/persistence wiring.
func wireRemoteRegistryHooks(a *App) {
	a.registry.SetHooks(desktopremote.Hooks{
		OnRemoteEvent:              a.emitRemoteEvent,
		SaveTabsFromRemote:         a.saveTabsFromRemote,
		LocalizedDefaultTopicTitle: a.localizedDefaultTopicTitle,
		RefreshRemoteTabTitle:      a.refreshRemoteTabTitle,
		PanicSink:                  a.panicSink,
		// tl2083 批4 编排段回壳面——与 NewApp 装配点保持同集（漏装=行为红）。
		RemoteTabStatusProbe:      a.RemoteTabStatus,
		AcceptRemoteRuntimeFrame:  a.acceptRemoteRuntimeFrame,
		ProbeSpectatorOwnership:   a.probeSpectatorAfterNotice,
		ReattachTab:               a.reattachRemoteTab,
		BootContext:               a.bootContext,
		EnsureRemoteModelSettings: a.ensureRemoteModelSettings,
		TabSelectionAcquire:       func() { a.tabSelectionMu.Lock() },
		TabSelectionRelease:       func() { a.tabSelectionMu.Unlock() },
	})
}
