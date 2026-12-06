package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reasonix/desktop/internal/desktop/procutil"
	"strings"
)

func lockRemoteTabRoute(tab *remoteTab) func() {
	if tab == nil {
		return func() {}
	}
	tab.RouteEventMu.Lock()
	return tab.RouteEventMu.Unlock
}

// enterRemoteSession is the compatibility wrapper used by bridge tests.
func enterRemoteSession(ctx context.Context, client *http.Client, base string, opts RemoteTabOpenOptions) error {
	_, err := enterRemoteSessionTarget(ctx, client, base, opts)
	return err
}

// preflightRemoteSessionTarget resolves the foreground identity without
// mutating Serve. Attach uses it to publish routing before the event pump can
// observe an immediate replay from a detached controller.
func preflightRemoteSessionTarget(ctx context.Context, client *http.Client, base string, opts RemoteTabOpenOptions) (serveSessionEntry, error) {
	name := strings.TrimSpace(opts.SessionName)
	if path := strings.TrimSpace(opts.SessionPath); path != "" {
		return serveSessionEntry{Name: name, Path: path, Title: strings.TrimSpace(opts.SessionTitle), Current: true}, nil
	}
	if name == "" {
		return serveCurrentSession(ctx, client, base)
	}
	sessions, err := serveSessions(ctx, client, base)
	if err != nil {
		return serveSessionEntry{}, err
	}
	for _, session := range sessions {
		if session.Name == name {
			session.Current = true
			return session, nil
		}
	}
	return serveSessionEntry{}, fmt.Errorf("remote session %q not found", name)
}

func enterRemoteSessionTarget(ctx context.Context, client *http.Client, base string, opts RemoteTabOpenOptions) (serveSessionEntry, error) {
	name := strings.TrimSpace(opts.SessionName)
	if opts.NewSession {
		path, err := servePostSessionPath(ctx, client, serveURL(base, "/new"), nil)
		if err != nil {
			return serveSessionEntry{}, err
		}
		return serveSessionEntry{Path: path, Current: true}, nil
	}
	if sessionPath := strings.TrimSpace(opts.SessionPath); sessionPath != "" {
		body, err := json.Marshal(map[string]string{"path": sessionPath})
		if err != nil {
			return serveSessionEntry{}, err
		}
		mountedPath, err := servePostSessionPath(ctx, client, serveURL(base, "/resume"), body)
		if err != nil {
			return serveSessionEntry{}, err
		}
		return serveSessionEntry{
			Name: name, Path: sessionPath, Title: strings.TrimSpace(opts.SessionTitle), Current: true,
			TakenOver: strings.TrimSpace(mountedPath) != "",
		}, nil
	}
	// Focus-only attaches retain the current session; only explicit NewSession
	// may abandon it.
	if name == "" {
		current, _ := serveCurrentSession(ctx, client, base)
		return current, nil
	}
	sessions, err := serveSessions(ctx, client, base)
	if err != nil {
		return serveSessionEntry{}, err
	}
	for _, session := range sessions {
		if session.Name != name {
			continue
		}
		body, err := json.Marshal(map[string]string{"path": session.Path})
		if err != nil {
			return serveSessionEntry{}, err
		}
		mountedPath, err := servePostSessionPath(ctx, client, serveURL(base, "/resume"), body)
		if err != nil {
			return serveSessionEntry{}, err
		}
		session.Current = true
		session.TakenOver = strings.TrimSpace(mountedPath) != ""
		return session, nil
	}
	return serveSessionEntry{}, fmt.Errorf("remote session %q not found", name)
}

func serveCurrentSession(ctx context.Context, client *http.Client, base string) (serveSessionEntry, error) {
	sessions, err := serveSessions(ctx, client, base)
	if err != nil {
		return serveSessionEntry{}, err
	}
	for _, session := range sessions {
		if session.Current {
			return session, nil
		}
	}
	return serveSessionEntry{}, nil
}

// installRemoteTabAttachRoute fences listings both before a target is installed
// and after Serve commits it, preventing either stale epoch from restoring the
// former current session.
func installRemoteTabAttachRoute(tab *remoteTab, path string) {
	path = strings.TrimSpace(path)
	if tab.Routing.CurrentPath != path {
		tab.Routing.CurrentPath = path
		tab.Routing.PathRevision++
	}
	tab.Routing.RehydratingPath = ""
	tab.Routing.RehydratingFrames = nil
	tab.Session.Path = tab.Routing.CurrentPath
	tab.Routing.Revision++
}

func commitRemoteTabAttachRoute(tab *remoteTab, path string, reset bool) {
	path = strings.TrimSpace(path)
	if reset || tab.Routing.CurrentPath != path {
		resetRemoteTabForegroundRuntimeLocked(tab)
	}
	installRemoteTabAttachRoute(tab, path)
}

// routeRemoteTabFrame tracks background runtime without leaking its frames
// into the foreground reducer. Untagged frames remain legacy-compatible.
func (a *App) routeRemoteTabFrame(tabID string, gen uint64, sessionPath, kind string) bool {
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	if tab == nil || tab.Gen != gen {
		a.registry.Mu.Unlock()
		return false
	}
	if tab.Routing.Running == nil {
		tab.Routing.Running = map[string]bool{}
	}
	changed := false
	if sessionPath != "" {
		switch kind {
		case "turn_started":
			tab.Routing.Revision++
			changed = !tab.Routing.Running[sessionPath]
			tab.Routing.Running[sessionPath] = true
		case "turn_done":
			tab.Routing.Revision++
			changed = tab.Routing.Running[sessionPath]
			tab.Routing.Running[sessionPath] = false
		}
	}
	foreground := sessionPath == "" || tab.Routing.CurrentPath != "" && sessionPath == tab.Routing.CurrentPath
	_, knownBackground := tab.Routing.Running[sessionPath]
	// A detached turn can finish while background jobs remain. Its later notice
	// makes /sessions authoritative again, so refresh project-tree rows without
	// forwarding that background notice to the foreground reducer.
	backgroundChanged := !foreground && (changed || kind == "turn_done" || kind == "notice" && knownBackground)
	meta := remoteTabMetaLocked(tab)
	a.registry.Mu.Unlock()
	if backgroundChanged {
		a.emitRemoteEvent("remote-tab:updated", meta)
	}
	return foreground
}

// adoptRemoteTabFrameCurrent consumes Serve's publication-time foreground
// marker. Unlike the running cache, this marker follows switches initiated by
// other HTTP clients and slash/recovery path changes while a tab stays open.
func (a *App) adoptRemoteTabFrameCurrent(tabID string, gen uint64, sessionPath string, reset bool) {
	if sessionPath == "" {
		return
	}
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	a.registry.Mu.Unlock()
	if tab == nil {
		return
	}
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	resetTitle := ""
	if reset {
		resetTitle = a.localizedDefaultTopicTitle()
	}
	a.registry.Mu.Lock()
	current := a.registry.Tabs[tabID]
	if current != tab || current.Gen != gen {
		a.registry.Mu.Unlock()
		return
	}
	// A spectator watches the session it explicitly selected; the serve's
	// foreground keeps emitting current markers for other sessions, and
	// adopting one silently re-routes the tab while the spectator banner
	// (takenOver) stays pinned to the old session — reclaim and submit then
	// target a session the tab is not displaying.
	if sessionPath != current.Routing.CurrentPath && current.Session.TakenOver {
		a.registry.Mu.Unlock()
		return
	}
	if !adoptRemoteTabSessionPathLocked(current, sessionPath) {
		a.registry.Mu.Unlock()
		return
	}
	if reset {
		current.Session.Name = ""
		current.Session.NewSession = true
		current.Session.Reset = true
		current.TopicTitle = resetTitle
	} else {
		// The routing marker has no title. Stop displaying the previous
		// session's title while the authoritative /sessions row is fetched.
		current.TopicTitle = remoteWorkspaceName(current.Ref.Workspace)
	}
	meta := remoteTabMetaLocked(current)
	ready := current.State == "ready"
	a.registry.Mu.Unlock()
	a.emitRemoteEvent("remote-tab:updated", meta)
	if !reset {
		procutil.GoRemoteTabSafe(&a.registry.Tasks, "remoteTabAdoptedTitle", func() { a.refreshRemoteTabTitle(tabID) }, a.panicSink)
	}
	if ready {
		// The frontend treats ready -> ready as a new surface generation. Emit it
		// before the triggering frame is forwarded so that frame is buffered until
		// the newly current session snapshot replaces the old transcript.
		a.emitRemoteEvent(fmt.Sprintf("remote-tab:%s:state", tabID), RemoteTabStateView{State: "ready"})
	}
}

// resetRemoteTabForegroundRuntimeLocked drops controller-local prompts and
// runtime state before a fresh session becomes visible. Caller holds
// remoteTabMu.
func resetRemoteTabForegroundRuntimeLocked(tab *remoteTab) {
	tab.PendingEvents = nil
	tab.Runtime.Revision++
	tab.Runtime.Running = false
	tab.Runtime.TurnStartedAt = 0
	tab.Runtime.BackgroundJobs = 0
	tab.Runtime.PendingPrompt = false
	tab.Runtime.CancelRequested = false
	tab.Runtime.Cancellable = false
}

// adoptRemoteTabSessionPathLocked moves foreground-only state to a new session.
// Actionable events belong to the previous controller and must never be replayed
// into the newly hydrated surface. Caller holds remoteTabMu.
func adoptRemoteTabSessionPathLocked(tab *remoteTab, sessionPath string) bool {
	sessionPath = strings.TrimSpace(sessionPath)
	if tab == nil || sessionPath == "" || tab.Routing.CurrentPath == sessionPath {
		return false
	}
	running := tab.Routing.Running[sessionPath]
	resetRemoteTabForegroundRuntimeLocked(tab)
	tab.Routing.CurrentPath = sessionPath
	tab.Routing.PathRevision++
	tab.Routing.RehydratingPath = ""
	tab.Routing.RehydratingFrames = nil
	tab.Routing.Revision++
	tab.Session.Path = sessionPath
	tab.Session.NewSession = false
	tab.Session.Reset = false
	tab.Runtime.Running = running
	tab.Runtime.Cancellable = running
	return true
}

// remoteTabFramePathUnknown distinguishes a possible foreground recovery or
// slash-command rotation from a path already observed as background work.
func (a *App) remoteTabFramePathUnknown(tabID string, gen uint64, sessionPath, kind string) bool {
	if sessionPath == "" {
		return false
	}
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	tab := a.registry.Tabs[tabID]
	if tab == nil || tab.Gen != gen || sessionPath == tab.Routing.CurrentPath {
		return false
	}
	_, knownBackground := tab.Routing.Running[sessionPath]
	if !knownBackground {
		return true
	}
	// Transitional frames are sparse and must remain compatible with a Serve
	// that did not attach sessionCurrent. Revalidate them after a background
	// cache hit; ordinary output is covered by the per-frame marker above.
	switch kind {
	case "turn_started", "approval_request", "ask_request":
		return true
	default:
		return false
	}
}

func (a *App) reconcileRemoteTabFramePath(tabID string, gen uint64, sessionPath string) bool {
	if _, err := a.RemoteTabStatus(tabID); err != nil {
		return false
	}
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	if tab == nil || tab.Gen != gen {
		a.registry.Mu.Unlock()
		return false
	}
	if tab.Routing.CurrentPath == sessionPath {
		a.registry.Mu.Unlock()
		return true
	}
	// The authoritative status confirmed another foreground path. Remember
	// this tag as background so a lossy detached stream does not synchronously
	// fetch /status for every later token or notice from the same session.
	if tab.Routing.Running == nil {
		tab.Routing.Running = map[string]bool{}
	}
	var refresh *TabMeta
	if _, known := tab.Routing.Running[sessionPath]; !known {
		tab.Routing.Running[sessionPath] = false
		tab.Routing.Revision++
		meta := remoteTabMetaLocked(tab)
		refresh = &meta
	}
	a.registry.Mu.Unlock()
	if refresh != nil {
		a.emitRemoteEvent("remote-tab:updated", *refresh)
	}
	return false
}

func (a *App) routeRemoteTabFrameReconciled(tabID string, gen uint64, sessionPath, kind string) bool {
	pathUnknown := a.remoteTabFramePathUnknown(tabID, gen, sessionPath, kind)
	if a.routeRemoteTabFrame(tabID, gen, sessionPath, kind) {
		return true
	}
	return pathUnknown && a.reconcileRemoteTabFramePath(tabID, gen, sessionPath) &&
		a.routeRemoteTabFrame(tabID, gen, sessionPath, kind)
}

func (a *App) routeRemoteTabWireFrame(tabID string, gen uint64, sessionPath, kind string, current, reset bool) bool {
	if current {
		a.adoptRemoteTabFrameCurrent(tabID, gen, sessionPath, reset)
	}
	return a.routeRemoteTabFrameReconciled(tabID, gen, sessionPath, kind)
}
