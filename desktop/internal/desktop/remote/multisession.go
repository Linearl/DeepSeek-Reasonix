package desktopremote

// multisession.go — tl2070 波1：remote tab 会话进入/路由状态机自 main
// （remote_tab_multisession.go）迁入。纯 Tab 域函数：无 App 触点，锁纪律
// 与字段语义逐字节保持。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

func LockTabRoute(tab *Tab) func() {
	if tab == nil {
		return func() {}
	}
	tab.RouteEventMu.Lock()
	return tab.RouteEventMu.Unlock
}

// EnterRemoteSession is the compatibility wrapper used by bridge tests.
func EnterRemoteSession(ctx context.Context, client *http.Client, base string, opts RemoteTabOpenOptions) error {
	_, err := EnterRemoteSessionTarget(ctx, client, base, opts)
	return err
}

// PreflightRemoteSessionTarget resolves the foreground identity without
// mutating Serve. Attach uses it to publish routing before the event pump can
// observe an immediate replay from a detached controller.
func PreflightRemoteSessionTarget(ctx context.Context, client *http.Client, base string, opts RemoteTabOpenOptions) (ServeSessionEntry, error) {
	name := strings.TrimSpace(opts.SessionName)
	if path := strings.TrimSpace(opts.SessionPath); path != "" {
		return ServeSessionEntry{Name: name, Path: path, Title: strings.TrimSpace(opts.SessionTitle), Current: true}, nil
	}
	if name == "" {
		return ServeCurrentSession(ctx, client, base)
	}
	sessions, err := ServeSessions(ctx, client, base)
	if err != nil {
		return ServeSessionEntry{}, err
	}
	for _, session := range sessions {
		if session.Name == name {
			session.Current = true
			return session, nil
		}
	}
	return ServeSessionEntry{}, fmt.Errorf("remote session %q not found", name)
}

func EnterRemoteSessionTarget(ctx context.Context, client *http.Client, base string, opts RemoteTabOpenOptions) (ServeSessionEntry, error) {
	name := strings.TrimSpace(opts.SessionName)
	if opts.NewSession {
		path, err := ServePostSessionPath(ctx, client, ServeURL(base, "/new"), nil)
		if err != nil {
			return ServeSessionEntry{}, err
		}
		return ServeSessionEntry{Path: path, Current: true}, nil
	}
	if sessionPath := strings.TrimSpace(opts.SessionPath); sessionPath != "" {
		body, err := json.Marshal(map[string]string{"path": sessionPath})
		if err != nil {
			return ServeSessionEntry{}, err
		}
		mountedPath, err := ServePostSessionPath(ctx, client, ServeURL(base, "/resume"), body)
		if err != nil {
			return ServeSessionEntry{}, err
		}
		return ServeSessionEntry{
			Name: name, Path: sessionPath, Title: strings.TrimSpace(opts.SessionTitle), Current: true,
			TakenOver: strings.TrimSpace(mountedPath) != "",
		}, nil
	}
	// Focus-only attaches retain the current session; only explicit NewSession
	// may abandon it.
	if name == "" {
		current, _ := ServeCurrentSession(ctx, client, base)
		return current, nil
	}
	sessions, err := ServeSessions(ctx, client, base)
	if err != nil {
		return ServeSessionEntry{}, err
	}
	for _, session := range sessions {
		if session.Name != name {
			continue
		}
		body, err := json.Marshal(map[string]string{"path": session.Path})
		if err != nil {
			return ServeSessionEntry{}, err
		}
		mountedPath, err := ServePostSessionPath(ctx, client, ServeURL(base, "/resume"), body)
		if err != nil {
			return ServeSessionEntry{}, err
		}
		session.Current = true
		session.TakenOver = strings.TrimSpace(mountedPath) != ""
		return session, nil
	}
	return ServeSessionEntry{}, fmt.Errorf("remote session %q not found", name)
}

func ServeCurrentSession(ctx context.Context, client *http.Client, base string) (ServeSessionEntry, error) {
	sessions, err := ServeSessions(ctx, client, base)
	if err != nil {
		return ServeSessionEntry{}, err
	}
	for _, session := range sessions {
		if session.Current {
			return session, nil
		}
	}
	return ServeSessionEntry{}, nil
}

// InstallTabAttachRoute fences listings both before a target is installed
// and after Serve commits it, preventing either stale epoch from restoring the
// former current session.
func InstallTabAttachRoute(tab *Tab, path string) {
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

func CommitTabAttachRoute(tab *Tab, path string, reset bool) {
	path = strings.TrimSpace(path)
	if reset || tab.Routing.CurrentPath != path {
		ResetTabForegroundRuntimeLocked(tab)
	}
	InstallTabAttachRoute(tab, path)
}

// ResetTabForegroundRuntimeLocked drops controller-local prompts and
// runtime state before a fresh session becomes visible. Caller holds
// remoteTabMu.
func ResetTabForegroundRuntimeLocked(tab *Tab) {
	tab.PendingEvents = nil
	tab.Runtime.Revision++
	tab.Runtime.Running = false
	tab.Runtime.TurnStartedAt = 0
	tab.Runtime.BackgroundJobs = 0
	tab.Runtime.PendingPrompt = false
	tab.Runtime.CancelRequested = false
	tab.Runtime.Cancellable = false
}

// AdoptTabSessionPathLocked moves foreground-only state to a new session.
// Actionable events belong to the previous controller and must never be replayed
// into the newly hydrated surface. Caller holds remoteTabMu.
func AdoptTabSessionPathLocked(tab *Tab, sessionPath string) bool {
	sessionPath = strings.TrimSpace(sessionPath)
	if tab == nil || sessionPath == "" || tab.Routing.CurrentPath == sessionPath {
		return false
	}
	running := tab.Routing.Running[sessionPath]
	ResetTabForegroundRuntimeLocked(tab)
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
