package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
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








