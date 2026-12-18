package main

// binds_remote_serve.go — remote 域绑定卷·legacy 清扫与 serve client/项目会话列举面（tl2012 E 批纯移动拆分，源 binds_remote.go）。
// legacy workbench 扫描清理、serveClientForRef/Ensured 装配、项目会话列举/确保/内层实现。
// 方法体逐字节搬运零变更。

// binds_remote.go — tl2065 binds 收拢卷3（remote 域）。
// 28 根文件 192 方法物理收拢：字节级 cut&paste，零行为变更。
// tl2066 E2-W1 兼容面：方法签名/接收者恒等，NewRegistry 装配面不受文件位置影响。
// 登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 28 文件 / 192 方法，字节级搬运（cut&paste）。

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	desktopremote "reasonix/desktop/internal/desktop/remote"
	"strings"
	"time"
)

// ScanRemoteLegacyWorkbenchData reports whether legacy Remote Workbench files
// exist. Read-only: it never deletes anything, and it surfaces no filesystem
// paths. Historical source=remote usage statistics are deliberately not part
// of this scan.
func (a *App) ScanRemoteLegacyWorkbenchData() LegacyWorkbenchDataView {
	view := LegacyWorkbenchDataView{}
	root := remoteLegacyWorkbenchMirrorDir()
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil // missing/unreadable mirror tree counts as empty
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return filepath.SkipDir // never follow symlinks into foreign trees
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return nil
		}
		view.MirrorCount++
		view.MirrorBytes += info.Size()
		return nil
	})
	if info, err := os.Lstat(remoteLegacyWorkbenchTrustPath()); err == nil &&
		info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
		view.TrustFile = true
	}
	return view
}

// CleanRemoteLegacyWorkbenchData deletes one legacy artifact family: "mirrors"
// removes the remote-mirrors tree, "trust" removes remote-provider-trust.json.
// Only these two whitelisted targets inside the Reasonix private directory are
// accepted; symlinks and path escapes are rejected so cleanup can never reach
// outside the fixed data root.
func (a *App) CleanRemoteLegacyWorkbenchData(target string) error {
	target = strings.TrimSpace(strings.ToLower(target))
	switch target {
	case "mirrors":
		path := remoteLegacyWorkbenchMirrorDir()
		info, err := os.Lstat(path)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return fmt.Errorf("inspect legacy workbench mirrors: %w", err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("legacy workbench mirrors path is a symlink; refusing to clean")
		}
		if !withinReasonixPrivateDir(path) {
			return fmt.Errorf("legacy workbench mirrors path escapes the Reasonix data directory")
		}
		return os.RemoveAll(path)
	case "trust":
		path := remoteLegacyWorkbenchTrustPath()
		info, err := os.Lstat(path)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return fmt.Errorf("inspect legacy provider trust file: %w", err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("legacy provider trust file is a symlink; refusing to clean")
		}
		if !withinReasonixPrivateDir(path) {
			return fmt.Errorf("legacy provider trust path escapes the Reasonix data directory")
		}
		return os.Remove(path)
	default:
		return fmt.Errorf("unknown legacy workbench data target %q", target)
	}
}

// serveClientForRef resolves an HTTP client for a host+workspace WITHOUT
// waking anything: a one-shot handshake against an already-ready serve
// registration. A serve that is not running reports an error — query paths
// must never cold-start one.
func (a *App) serveClientForRef(hostID, workspace string) (*http.Client, string, func(), error) {
	a.registry.Mu.Lock()
	for _, tab := range a.registry.Tabs {
		if tab.Ref.HostID == hostID && tab.Ref.Workspace == workspace && tab.State == "ready" && tab.Client != nil {
			client, base := tab.Client, tab.Base
			a.registry.Mu.Unlock()
			return client, base, func() {}, nil
		}
	}
	a.registry.Mu.Unlock()

	rt, err := a.remoteRT()
	if err != nil {
		return nil, "", nil, err
	}
	view, token, ok := rt.ServeSnapshot(hostID, workspace)
	if !ok {
		return nil, "", nil, fmt.Errorf("remote serve for %s:%s is not running", hostID, workspace)
	}
	ctx := a.bootContext()
	if ctx == nil {
		ctx = context.Background()
	}
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	client, clientErr := newServeHTTPClient(view.LocalURL)
	if clientErr != nil {
		cancel()
		return nil, "", nil, clientErr
	}
	if err := serveHandshake(callCtx, client, view.LocalURL, token); err != nil {
		cancel()
		return nil, "", nil, err
	}
	return client, view.LocalURL, cancel, nil
}

// serveClientEnsured may connect the host and start Serve, so only explicit
// user-intent paths should use it. Passive listings remain read-only.
func (a *App) serveClientEnsured(hostID, workspace string) (*http.Client, string, func(), error) {
	if client, base, done, err := a.serveClientForRef(hostID, workspace); err == nil {
		return client, base, done, nil
	}
	rt, err := a.remoteRT()
	if err != nil {
		return nil, "", nil, err
	}
	if err := rt.Connect(hostID); err != nil {
		return nil, "", nil, err
	}
	if err := waitForRemoteHost(rt, hostID, 60*time.Second); err != nil {
		return nil, "", nil, err
	}
	bootCtx := a.bootContext()
	if bootCtx == nil {
		bootCtx = context.Background()
	}
	view, token, err := rt.EnsureServer(bootCtx, hostID, workspace)
	if err != nil {
		return nil, "", nil, err
	}
	callCtx, cancel := context.WithTimeout(bootCtx, 30*time.Second)
	client, err := newServeHTTPClient(view.LocalURL)
	if err != nil {
		cancel()
		return nil, "", nil, err
	}
	if err := serveHandshake(callCtx, client, view.LocalURL, token); err != nil {
		cancel()
		return nil, "", nil, err
	}
	return client, view.LocalURL, cancel, nil
}

// RemoteProjectSessions lists a remote project's serve sessions for the
// project tree. Live-tab fast paths, desktop title overrides and pinned
// synthesis arrive with the remote sessions PR.
func (a *App) RemoteProjectSessions(hostID, workspace string) ([]RemoteSessionView, error) {
	client, base, done, err := a.serveClientForRef(hostID, workspace)
	if err != nil {
		return nil, err
	}
	defer done()
	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	return a.remoteProjectSessions(ctx, client, base, hostID, workspace)
}

// EnsureRemoteProjectSessions is the explicit group-open listing path. It can
// wake the SSH host and Serve before returning sessions.
func (a *App) EnsureRemoteProjectSessions(hostID, workspace string) ([]RemoteSessionView, error) {
	client, base, done, err := a.serveClientEnsured(hostID, workspace)
	if err != nil {
		return nil, err
	}
	defer done()
	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	return a.remoteProjectSessions(ctx, client, base, hostID, workspace)
}

func (a *App) remoteProjectSessions(ctx context.Context, client *http.Client, base, hostID, workspace string) ([]RemoteSessionView, error) {
	listing, err := a.registry.FetchSessionListing(ctx, client, base, hostID, workspace)
	if err != nil {
		return nil, err
	}
	entries := listing.Entries
	liveRunning := listing.LiveRunning
	liveCurrentPath := listing.LiveCurrentPath
	preferLiveCurrent := listing.PreferLive
	out := make([]RemoteSessionView, 0, len(entries))
	pinned := make([]RemoteSessionView, 0, len(entries))
	prefs := remotePrefsSnapshot()
	hasCurrent := false
	for _, e := range entries {
		title := strings.TrimSpace(e.Title)
		prefKey := remoteSessionPrefKey(hostID, workspace, e.Name)
		if override := prefs.SessionTitles[prefKey]; override != "" {
			title = override
		}
		current := e.Current
		if preferLiveCurrent {
			current = liveCurrentPath != "" && e.Path == liveCurrentPath
		}
		view := RemoteSessionView{
			Name: e.Name, Path: e.Path, Title: title, Turns: e.Turns, Current: current,
			Running:        remoteSessionRunning(e.Running, liveRunning, e.Path, preferLiveCurrent),
			LastActivityAt: e.MtimeMilli,
			Pinned:         remoteSessionPinnedLocked(prefs, prefKey),
		}
		hasCurrent = hasCurrent || view.Current
		if view.Pinned {
			pinned = append(pinned, view)
		} else {
			out = append(out, view)
		}
	}
	if !hasCurrent {
		// A fresh foreground session stays absent from /sessions until its first
		// transcript save. Synthesize it from the live route rather than reset,
		// which status clears as soon as Serve names the not-yet-listed session.
		a.registry.Mu.Lock()
		listedPaths := make(map[string]bool, len(entries))
		for _, e := range entries {
			listedPaths[e.Path] = true
		}
		var blank *RemoteSessionView
		for _, tab := range a.registry.Tabs {
			if tab.Ref.HostID != hostID || tab.Ref.Workspace != workspace {
				continue
			}
			if tab.State != "ready" || blank != nil {
				continue
			}
			// Known current path: blank while the serve listing cannot see it
			// yet. Unknown path (a legacy /new without a path header): blank
			// while the fresh-session marker is still set.
			if path := tab.Routing.CurrentPath; path != "" {
				if !listedPaths[path] {
					blank = &RemoteSessionView{Name: "", Path: path, Title: tab.TopicTitle, Current: true, Running: tab.Runtime.Running, LastActivityAt: time.Now().UnixMilli()}
				}
			} else if tab.Session.Reset {
				blank = &RemoteSessionView{Name: "", Title: tab.TopicTitle, Current: true, Running: tab.Runtime.Running, LastActivityAt: time.Now().UnixMilli()}
			}
		}
		a.registry.Mu.Unlock()
		if blank != nil {
			return append([]RemoteSessionView{*blank}, append(pinned, out...)...), nil
		}
	}
	return append(pinned, out...), nil
}
