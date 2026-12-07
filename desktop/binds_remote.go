package main

// binds_remote.go — tl2065 binds 收拢卷3（remote 域）。
// 28 根文件 192 方法物理收拢：字节级 cut&paste，零行为变更。
// tl2066 E2-W1 兼容面：方法签名/接收者恒等，NewRegistry 装配面不受文件位置影响。
// 登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 28 文件 / 192 方法，字节级搬运（cut&paste）。

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"io"
	"io/fs"
	"log"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/procutil"
	desktopremote "reasonix/desktop/internal/desktop/remote"
	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/event"
	"reasonix/internal/proc"
	"reasonix/internal/sessioninbox"
	"reasonix/internal/store"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

func (a *App) remoteRT() (remoteKernel, error) {
	a.remoteMu.Lock()
	defer a.remoteMu.Unlock()
	if a.remoteRuntime != nil {
		return a.remoteRuntime, nil
	}
	mgr := newDesktopRemoteManager(a)
	a.remoteRuntime = mgr
	return mgr, nil
}

func (a *App) stopRemoteRuntime() {
	a.remoteMu.Lock()
	rt := a.remoteRuntime
	a.remoteRuntime = nil
	a.remoteMu.Unlock()
	if rt != nil {
		_ = rt.Close()
	}
	a.closeCredentialProxy()
}

// remoteEventSink implementation on *App.
func (a *App) onStatus(s RemoteConnectionStatusView) {
	a.emitRemoteEvent("remote:status", s)
	a.remoteTabsHostStatus(s.HostID, s.State, s.Error)
	// Close web windows after terminal SSH failures; transient reconnects keep
	// them open while the status event explains the failure.
	if s.State == "stopped" && s.Error != "" {
		// Status callbacks may run while desktopRemoteManager.Mu is held, so never
		// wait on the host lifecycle mutex here. Capturing the generation before
		// queueing makes a later explicit reconnect/open supersede this close.
		op := a.beginRemoteWindowHostOperation(s.HostID)
		procutil.GoSafe("remoteWindowTerminalClose", func() {
			_ = op.run(func(func() bool) error {
				a.closeRemoteWindowForHost(s.HostID)
				return nil
			})
		}, a.panicSink)
		return
	}
	// After a reconnect the loopback tunnel rebinds to a new port. Re-point an
	// open web window at the fresh Serve URL so it stays usable.
	if s.State == "connected" && a.hasRemoteWindow(s.HostID) {
		a.refreshRemoteWindowAfterReconnect(s.HostID)
	}
}

// refreshRemoteWindowAfterReconnect re-establishes the Serve forward after an
// SSH reconnect and navigates the host's web window to the new loopback URL.
// The remote Serve process is reused, so this is a cheap state probe when the
// tunnel already rebinding — the window is kept regardless of failure, and the
// user can reopen it if the Serve itself went away.
func (a *App) refreshRemoteWindowAfterReconnect(hostID string) {
	op := a.beginRemoteWindowHostOperation(hostID)
	procutil.GoSafe("remoteWindowReconnect", func() {
		_ = op.run(func(current func() bool) error {
			rt, err := a.remoteRT()
			if err != nil {
				return nil
			}
			ws := a.remoteWindowWorkspace(hostID)
			if strings.TrimSpace(ws) == "" {
				// Window opened before workspace tracking: fall back to the
				// host's last workspace.
				ws = a.RemoteLastWorkspace(hostID)
			}
			if strings.TrimSpace(ws) == "" {
				return nil
			}
			status := rt.ServerStatus(hostID, ws)
			if status.State != "ready" {
				return nil
			}
			view, token, err := rt.EnsureServer(a.bootContext(), hostID, ws)
			if err != nil || view.State != "ready" || view.LocalURL == "" || !current() {
				return nil
			}
			if !a.hasRemoteWindow(hostID) {
				return nil
			}
			_ = a.openRemoteWindowForHost(hostID, ws, serveURLWithToken(view.LocalURL, token))
			return nil
		})
	}, a.panicSink)
}

func (a *App) onServer(s RemoteServerView) { a.emitRemoteEvent("remote:server", s) }

func (a *App) onForwards(hostID string, f []RemoteForwardView) {
	a.emitRemoteEvent("remote:forwards", map[string]any{"hostId": hostID, "forwards": f})
}

func (a *App) RemoteHosts() ([]RemoteHostView, error) {
	rt, err := a.remoteRT()
	if err != nil {
		return nil, err
	}
	return rt.Hosts()
}

func (a *App) AddRemoteHost(in RemoteHostInput) (RemoteHostView, error) {
	rt, err := a.remoteRT()
	if err != nil {
		return RemoteHostView{}, err
	}
	return rt.AddHost(in)
}

func (a *App) UpdateRemoteHost(id string, in RemoteHostInput) (RemoteHostView, error) {
	rt, err := a.remoteRT()
	if err != nil {
		return RemoteHostView{}, err
	}
	return rt.UpdateHost(id, in)
}

func (a *App) RemoveRemoteHost(id string) error {
	op := a.beginRemoteWindowHostOperation(id)
	return op.run(func(func() bool) error {
		rt, err := a.remoteRT()
		if err != nil {
			return err
		}
		if err := rt.RemoveHost(id); err != nil {
			return err
		}
		if err := a.removeRemoteTabsForHost(id); err != nil {
			return fmt.Errorf("replace tabs for removed remote host: %w", err)
		}
		a.closeRemoteWindowForHost(id)
		return nil
	})
}

func (a *App) ScanSSHConfig() ([]RemoteHostInput, error) {
	rt, err := a.remoteRT()
	if err != nil {
		return nil, err
	}
	return rt.ScanSSHConfig()
}

func (a *App) ConnectRemoteHost(id string) error {
	rt, err := a.remoteRT()
	if err != nil {
		return err
	}
	if err := rt.Connect(id); err != nil {
		view := RemoteConnectionStatusView{HostID: id, State: "stopped"}
		applyRemoteConnectionError(&view, err)
		a.onStatus(view)
		return err
	}
	return nil
}

func (a *App) DisconnectRemoteHost(id string) error {
	op := a.beginRemoteWindowHostOperation(id)
	return op.run(func(func() bool) error {
		rt, err := a.remoteRT()
		if err != nil {
			return err
		}
		if err := rt.Disconnect(id); err != nil {
			return err
		}
		// An explicit disconnect kills the loopback tunnel; close the host's web
		// window so the user is not left staring at a dead Serve page. The remote
		// Serve itself stays resident.
		a.closeRemoteWindowForHost(id)
		return nil
	})
}

func (a *App) RemoteConnectionStatuses() []RemoteConnectionStatusView {
	rt, err := a.remoteRT()
	if err != nil {
		return nil
	}
	return rt.Statuses()
}

func (a *App) ConfirmRemoteHostKey(hostID string, accept bool) error {
	rt, err := a.remoteRT()
	if err != nil {
		return err
	}
	return rt.ResolveHostKey(hostID, accept)
}

// ConfirmRemoteSecret resolves a one-shot interactive SSH credential prompt.
// The secret is retained only in the connection's in-memory reconnect cache;
// callers must use the host settings form when they explicitly want storage.
func (a *App) ConfirmRemoteSecret(hostID, promptID, secret string, accept bool) error {
	rt, err := a.remoteRT()
	if err != nil {
		return err
	}
	return rt.ResolveSecret(hostID, promptID, secret, accept)
}

func (a *App) ListRemoteDir(hostID, path string) ([]RemoteDirEntry, error) {
	rt, err := a.remoteRT()
	if err != nil {
		return nil, err
	}
	return rt.ListDir(a.bootContext(), hostID, path)
}

func (a *App) ReadRemoteFile(hostID, path string) (RemoteFilePreview, error) {
	rt, err := a.remoteRT()
	if err != nil {
		return RemoteFilePreview{}, err
	}
	return rt.ReadFile(a.bootContext(), hostID, path)
}

func (a *App) WriteRemoteFile(hostID, path, body string, expectMtimeUnix int64) (RemoteWriteResult, error) {
	rt, err := a.remoteRT()
	if err != nil {
		return RemoteWriteResult{}, err
	}
	return rt.WriteFile(a.bootContext(), hostID, path, body, expectMtimeUnix)
}

func (a *App) MkdirRemote(hostID, path string) error {
	rt, err := a.remoteRT()
	if err != nil {
		return err
	}
	return rt.Mkdir(a.bootContext(), hostID, path)
}

func (a *App) RenameRemotePath(hostID, oldPath, newPath string) error {
	rt, err := a.remoteRT()
	if err != nil {
		return err
	}
	return rt.Rename(a.bootContext(), hostID, oldPath, newPath)
}

func (a *App) DeleteRemotePath(hostID, path string, recursive bool) error {
	rt, err := a.remoteRT()
	if err != nil {
		return err
	}
	return rt.Delete(a.bootContext(), hostID, path, recursive)
}

func (a *App) RemoteForwards(hostID string) ([]RemoteForwardView, error) {
	rt, err := a.remoteRT()
	if err != nil {
		return nil, err
	}
	return rt.Forwards(hostID), nil
}

func (a *App) AddRemoteForward(hostID string, in RemoteForwardInput) (RemoteForwardView, error) {
	rt, err := a.remoteRT()
	if err != nil {
		return RemoteForwardView{}, err
	}
	return rt.AddForward(hostID, in)
}

func (a *App) RemoveRemoteForward(hostID, forwardID string) error {
	rt, err := a.remoteRT()
	if err != nil {
		return err
	}
	return rt.RemoveForward(hostID, forwardID)
}

// OpenRemoteWorkspace is the idempotent "open remote web" entry: it starts or
// reuses the target workspace's remote Serve, atomically replaces the loopback
// tunnel, then opens (or re-points) the host's web window.
//
// Two-phase switch contract:
//   - If Serve/tunnel establishment fails, nothing is touched: the previous
//     window and tunnel stay exactly as they were, and no workspace is saved.
//   - Once the new Serve and tunnel are committed, the switch is final. A
//     window-open failure (spawn error) surfaces to the caller while the Serve
//     stays ready for the new workspace, and the recorded last workspace
//     matches the running Serve so the next open reuses it. The previous
//     window, if any, is left in place; it is re-pointed by the next
//     successful open (or closed by an explicit disconnect/stop).
func (a *App) OpenRemoteWorkspace(hostID, workspace string) error {
	op := a.beginRemoteWindowHostOperation(hostID)
	return op.run(func(current func() bool) error {
		rt, err := a.remoteRT()
		if err != nil {
			return err
		}
		view, token, err := rt.EnsureServer(a.bootContext(), hostID, workspace)
		if err != nil {
			return err
		}
		// A disconnect, stop, removal, or terminal SSH failure that began while
		// EnsureServer was in flight owns the final state and must prevent a late
		// child window from being spawned against its dead tunnel.
		if !current() {
			return nil
		}
		if view.LocalURL == "" {
			return fmt.Errorf("remote serve did not report a local URL")
		}
		url := serveURLWithToken(view.LocalURL, token)
		if err := saveLastRemoteWorkspace(hostID, workspace); err != nil {
			return err
		}
		return a.openRemoteWindowForHost(hostID, workspace, url)
	})
}

func (a *App) RemoteServerStatus(hostID, workspace string) (RemoteServerView, error) {
	rt, err := a.remoteRT()
	if err != nil {
		return RemoteServerView{}, err
	}
	return rt.ServerStatus(hostID, workspace), nil
}

func (a *App) RemoteServerLogs(hostID, workspace string, tailLines int) (string, error) {
	rt, err := a.remoteRT()
	if err != nil {
		return "", err
	}
	return rt.ServerLogs(a.bootContext(), hostID, workspace, tailLines)
}

// PickRemoteIdentityFile opens a native file dialog and returns the selected
// identity-file path. Browser file inputs intentionally hide absolute paths,
// while the SSH client needs a path that the desktop process can open.
func (a *App) PickRemoteIdentityFile() (string, error) {
	if a.ctx == nil {
		return "", nil
	}
	defaultDir := ""
	if home, err := os.UserHomeDir(); err == nil {
		defaultDir = dialogDefaultDirectory(filepath.Join(home, ".ssh"))
	}
	return wailsruntime.OpenFileDialog(a.ctx, wailsruntime.OpenDialogOptions{
		Title:            "Choose SSH identity file",
		DefaultDirectory: defaultDir,
		Filters: []wailsruntime.FileFilter{
			{DisplayName: "SSH identity files", Pattern: "*"},
		},
	})
}

// emitRemoteEvent bridges a kernel callback to the frontend through the async
// emitter so a slow webview never blocks the kernel.
func (a *App) emitRemoteEvent(name string, payload any) {
	if a.remoteEventHook != nil {
		a.remoteEventHook(name, payload)
	}
	if strings.HasPrefix(name, "remote-tab:") && strings.HasSuffix(name, ":state") {
		a.emitRuntimeStateChanged()
	}
	ctx := a.bootContext()
	if ctx == nil {
		return
	}
	a.runtimeEvents.Emit(ctx, name, payload)
}

// remoteInboxSnapshot reads the selected durable queue using the same route
// identity as remote runtime synchronization. A reply from a replaced tunnel
// or selection must not clear or populate the current composer's queue.
func (a *App) remoteInboxSnapshot(tabID string) (InboxSnapshotView, error) {
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	if tab == nil || tab.Client == nil || tab.State != "ready" || tab.Routing.CurrentPath == "" || tab.Routing.RehydratingPath != "" {
		a.registry.Mu.Unlock()
		return InboxSnapshotView{}, fmt.Errorf("remote tab %q is not ready for inbox reads", tabID)
	}
	client, base, path := tab.Client, tab.Base, tab.Routing.CurrentPath
	gen, selection := tab.Gen, tab.SelectionRevision
	a.registry.Mu.Unlock()

	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	data, err := serveGet(ctx, client, serveURL(base, "/inbox?session="+url.QueryEscape(path)))
	if err != nil {
		return InboxSnapshotView{}, err
	}
	var snap sessioninbox.InboxSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return InboxSnapshotView{}, err
	}
	if snap.SessionPath == "" || agent.CanonicalSessionPath(snap.SessionPath) != agent.CanonicalSessionPath(path) {
		return InboxSnapshotView{}, fmt.Errorf("remote inbox session changed")
	}
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	current := a.registry.Tabs[tabID]
	if current != tab || current.Gen != gen || current.SelectionRevision != selection || current.Client != client || current.Base != base || current.State != "ready" || current.Routing.CurrentPath != path || current.Routing.RehydratingPath != "" {
		return InboxSnapshotView{}, fmt.Errorf("remote inbox route changed during read")
	}
	return inboxSnapshotView(snap), nil
}

// enqueueRemoteFollowup preserves the route, rich input and caller's stable
// key. An uncertain POST is reconciled by reading its receipt, never replayed.
func (a *App) enqueueRemoteFollowup(tabID, display, submit string, invocations []InvocationRequest, idempotency string) (InboxReceiptView, error) {
	client, base, path, err := a.remoteTabCommandTarget(tabID)
	if err != nil {
		return InboxReceiptView{}, err
	}
	return a.enqueueRemoteFollowupAt(client, base, path, display, submit, invocations, idempotency)
}

func (a *App) enqueueRemoteFollowupAt(client *http.Client, base, path, display, submit string, invocations []InvocationRequest, idempotency string) (InboxReceiptView, error) {
	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	body, err := json.Marshal(map[string]any{"intent": "followup", "input": submit, "display": display, "invocations": invocations, "idempotencyKey": idempotency})
	if err != nil {
		return InboxReceiptView{}, err
	}
	resp, err := serveDoForSession(ctx, client, http.MethodPost, serveURL(base, "/inbox/items"), body, path)
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			var receipt InboxReceiptView
			err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&receipt)
			if err == nil && receipt.ItemID != "" {
				return receipt, nil
			}
		} else {
			err = fmt.Errorf("follow-up enqueue failed (%d)", resp.StatusCode)
			if resp.StatusCode >= 400 && resp.StatusCode < 500 {
				if resp.StatusCode != http.StatusRequestTimeout {
					return InboxReceiptView{}, inboxNotSubmitted(err)
				}
				return InboxReceiptView{}, err
			}
		}
	}
	if idempotency != "" {
		lookupCtx, lookupCancel := desktopremote.CommandContext(a.bootContext())
		defer lookupCancel()
		data, lookupErr := serveGet(lookupCtx, client, serveURL(base, "/inbox/receipt?key="+url.QueryEscape(idempotency)+"&session="+url.QueryEscape(path)))
		var receipt InboxReceiptView
		if lookupErr == nil && json.Unmarshal(data, &receipt) == nil && receipt.ItemID != "" {
			return receipt, nil
		}
	}
	if err == nil {
		err = fmt.Errorf("follow-up receipt unavailable")
	}
	return InboxReceiptView{}, err
}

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
	listing, err := a.fetchRemoteSessionListing(ctx, client, base, hostID, workspace)
	if err != nil {
		return nil, err
	}
	entries := listing.entries
	liveRunning := listing.liveRunning
	liveCurrentPath := listing.liveCurrentPath
	preferLiveCurrent := listing.preferLive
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

func (a *App) fetchRemoteSessionListing(ctx context.Context, client *http.Client, base, hostID, workspace string) (remoteSessionListing, error) {
	const maxRaceRetries = 2

listingAttempt:
	for attempt := 0; ; attempt++ {
		a.registry.Mu.Lock()
		var observedTab *remoteTab
		var observedRevision uint64
		for _, tab := range a.registry.Tabs {
			if tab.Ref.HostID == hostID && tab.Ref.Workspace == workspace {
				observedTab, observedRevision = tab, tab.Routing.Revision
				break
			}
		}
		a.registry.Mu.Unlock()
		entries, err := serveSessions(ctx, client, base)
		if err != nil {
			return remoteSessionListing{}, err
		}
		authoritativeCurrent := singleCurrentServeSession(entries)
		authoritativeTitle := remoteAuthoritativeSessionTitle(hostID, workspace, authoritativeCurrent)
		unlockRoute := lockRemoteTabRoute(observedTab)
		a.registry.Mu.Lock()
		liveRunning := map[string]bool{}
		liveCurrentPath := ""
		preferLiveCurrent := false
		var routeUpdate *TabMeta
		routeReadyBarrier := false
		for _, tab := range a.registry.Tabs {
			if tab.Ref.HostID != hostID || tab.Ref.Workspace != workspace {
				continue
			}
			// Without a newer SSE/status revision, /sessions replaces the running
			// cache and current route. A raced revision preserves the newer live route
			// instead of marking both its row and the stale server row current.
			authoritativeListing := tab == observedTab && tab.Routing.Revision == observedRevision
			if !authoritativeListing && attempt < maxRaceRetries && remoteSessionRunningConflict(entries, tab.Routing.Running) {
				a.registry.Mu.Unlock()
				unlockRoute()
				continue listingAttempt
			}
			if authoritativeListing {
				authoritative := make(map[string]bool, len(entries))
				for _, entry := range entries {
					authoritative[entry.Path] = entry.Running
					if agent.CanonicalSessionPath(entry.Path) == agent.CanonicalSessionPath(tab.Routing.CurrentPath) {
						tab.Session.TakenOver = entry.TakenOver
					}
				}
				tab.Routing.Running = authoritative
				if authoritativeCurrent != nil {
					path := strings.TrimSpace(authoritativeCurrent.Path)
					// The listing's "current" is Serve's foreground; it must not
					// re-route a spectator's explicitly selected session.
					if path == tab.Routing.CurrentPath || !tab.Session.TakenOver {
						pathChanged := adoptRemoteTabSessionPathLocked(tab, path)
						tab.Session.Name = strings.TrimSpace(authoritativeCurrent.Name)
						if pathChanged {
							tab.TopicTitle = authoritativeTitle
							meta := remoteTabMetaLocked(tab)
							routeUpdate = &meta
							routeReadyBarrier = remoteTabReadyBarrier(tab, true)
						}
					}
				}
			} else {
				preferLiveCurrent = true
			}
			liveCurrentPath = tab.Routing.CurrentPath
			maps.Copy(liveRunning, tab.Routing.Running)
			break
		}
		a.registry.Mu.Unlock()
		if routeUpdate != nil {
			a.emitRemoteEvent("remote-tab:updated", *routeUpdate)
			if routeReadyBarrier {
				a.emitRemoteEvent(fmt.Sprintf("remote-tab:%s:state", routeUpdate.ID), RemoteTabStateView{State: "ready"})
			}
		}
		unlockRoute()
		return remoteSessionListing{
			entries: entries, liveRunning: liveRunning,
			liveCurrentPath: liveCurrentPath, preferLive: preferLiveCurrent,
		}, nil
	}
}

func (a *App) installRemoteModelSettingsSnapshot(ctx context.Context, client *http.Client, base, host, workspace, path, ref string, bundle *config.ModelRuntimeSettings, prior remoteModelSettingsStatus) (remoteModelSettingsStatus, error) {
	if !a.reserveCredentialProxyInstall(host, workspace, bundle.OfferID, bundle.Revision, prior.OwnershipIncarnation) {
		a.finishCredentialProxyOffer(host, workspace, bundle.OfferID)
		return prior, fmt.Errorf("remote ownership changed while preparing model settings")
	}
	status, err := applyRemoteModelSettingsSnapshot(ctx, client, base, path, ref, bundle, prior)
	if err != nil {
		if status.OwnershipIncarnation == prior.OwnershipIncarnation && status.OwnershipSeq > prior.OwnershipSeq {
			prior = status
		}
		var rejected *remoteModelSettingsRejection
		if errors.As(err, &rejected) {
			a.reconcileCredentialProxyGenerations(host, workspace, prior, bundle.OfferID)
		} else {
			a.reconcileCredentialProxyGenerations(host, workspace, prior)
		}
		return status, err
	}
	a.reconcileCredentialProxyGenerations(host, workspace, status, bundle.OfferID)
	return status, nil
}

func (a *App) reserveCredentialProxyInstall(host, workspace, offer, revision, incarnation string) bool {
	a.credProxyMu.Lock()
	p := a.credProxy
	a.credProxyMu.Unlock()
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if owner := p.ownership[credentialProxyScope(host, workspace)]; owner != nil && owner.OwnershipIncarnation == incarnation {
		if owner.pending == nil {
			owner.pending = map[string]string{}
		}
		owner.pending[offer] = revision
		return true
	}
	return false
}

// Only the authenticated GET performed under the current managed connection's
// serve gate may establish a Serve incarnation. Source calls cannot replace it.
func (a *App) pinCredentialProxyOwnership(host, workspace string, status remoteModelSettingsStatus) bool {
	if status.OwnershipIncarnation == "" || status.OwnershipSeq == 0 {
		return false
	}
	a.credProxyMu.Lock()
	p := a.credProxy
	a.credProxyMu.Unlock()
	if p == nil {
		return false
	}
	p.updateMu.Lock()
	defer p.updateMu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ownership == nil {
		p.ownership = map[string]*credentialProxyOwnership{}
	}
	scope := credentialProxyScope(host, workspace)
	if old := p.ownership[scope]; old == nil || old.OwnershipIncarnation != status.OwnershipIncarnation {
		// A new Serve cannot own an unfinished build in the previous process.
		// Preserve routes until its full receipt is reconciled, but release all
		// old-process reservations. Late builders recheck incarnation below.
		if old != nil {
			for _, route := range p.routes {
				if route.scope == scope {
					clear(route.holds)
				}
			}
		}
		p.ownership[scope] = &credentialProxyOwnership{ModelSettingsOwnership: config.ModelSettingsOwnership{OwnershipIncarnation: status.OwnershipIncarnation}}
	}
	return true
}

// Retirement, receipt ordering, and offer release share one route transaction.
// An accepted HTTP request retains its route until it returns. An uncertain
// install retains its hold until a receipt positively identifies that revision.
func (a *App) reconcileCredentialProxyGenerations(host, workspace string, status remoteModelSettingsStatus, offers ...string) bool {
	if status.Version != 1 {
		return false
	}
	a.credProxyMu.Lock()
	p := a.credProxy
	a.credProxyMu.Unlock()
	if p == nil {
		return false
	}
	p.updateMu.Lock()
	defer p.updateMu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	scope := credentialProxyScope(host, workspace)
	authority := p.ownership[scope]
	if authority == nil || authority.OwnershipIncarnation != status.OwnershipIncarnation {
		return false
	}
	accepted := status.OwnershipSeq > authority.OwnershipSeq
	if accepted {
		authority.OwnershipSeq = status.OwnershipSeq
		authority.latest = status
		authority.latest.OwnedRevisions = append([]string(nil), status.OwnedRevisions...)
	} else {
		// A confirmed older install may release its own reservation, but only
		// the newest complete ownership snapshot may drive retirement.
		if len(offers) == 0 {
			return false
		}
		status = authority.latest
	}
	owned := map[string]bool{}
	for _, revision := range status.OwnedRevisions {
		owned[revision] = true
	}
	for offer, revision := range authority.pending {
		if owned[revision] {
			offers = append(offers, offer)
		}
	}
	for _, offer := range offers {
		delete(authority.pending, offer)
	}
	for token, route := range p.routes {
		if route.scope != scope {
			continue
		}
		for _, offer := range offers {
			delete(route.holds, offer)
		}
		if status.UnversionedOwners || owned[route.revision] || len(route.holds) > 0 {
			continue
		}
		route.retired = true
		if route.active == 0 {
			delete(p.routes, token)
		}
	}
	return accepted
}

// Status refreshes already run when foreground/background work settles. Read
// ownership under the manager gate, then reject receipts overtaken by source
// refreshes using the Serve-wide ownership sequence.
func (a *App) refreshRemoteModelOwnership(ctx context.Context, tabID string, client *http.Client, generation uint64) {
	a.remoteMu.Lock()
	manager, ok := a.remoteRuntime.(*desktopRemoteManager)
	a.remoteMu.Unlock()
	if !ok {
		return
	}
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	if tab == nil || tab.Client != client || tab.Gen != generation || tab.Settings.Revision == "" {
		a.registry.Mu.Unlock()
		return
	}
	host, workspace, path := tab.Ref.HostID, tab.Ref.Workspace, tab.Routing.CurrentPath
	a.registry.Mu.Unlock()
	managed := manager.managed(host)
	if managed == nil {
		return
	}
	managed.serveMu.Lock()
	defer managed.serveMu.Unlock()
	if !manager.isCurrent(host, managed) {
		return
	}
	manager.mu.Lock()
	server := managed.serves[workspace]
	base := ""
	if server != nil {
		base = server.view.LocalURL
	}
	manager.mu.Unlock()
	if base == "" {
		return
	}
	status, err := remoteModelSettingsRequest(ctx, client, base, path, nil)
	if err == nil && manager.isCurrent(host, managed) {
		if !a.reconcileCredentialProxyGenerations(host, workspace, status) {
			return
		}
		// Serve may have applied a new snapshot itself for a browser or queued
		// turn. Reflect that acknowledgement on the same bound Desktop target.
		if cfg, loadErr := config.LoadModelRuntimeSnapshot("."); loadErr == nil {
			for _, provider := range cfg.Providers {
				for _, modelID := range provider.ModelList() {
					ref := provider.Name + "/" + modelID
					if remoteSnapshotProviderName(provider.Name, modelID)+"/"+modelID != status.Model || cfg.ModelRuntimeFingerprint(ref) != status.Revision {
						continue
					}
					a.registry.Mu.Lock()
					if current := a.registry.Tabs[tabID]; current == tab && current.Client == client && current.Gen == generation && current.Routing.CurrentPath == path && status.SessionPath == path {
						current.Model, current.Settings.Revision = ref, status.Revision
						current.Settings.Generation, current.Settings.SessionPath = generation, path
						current.Settings.Failure, current.Settings.FailureRevision = "", ""
					}
					a.registry.Mu.Unlock()
				}
			}
		}
	}
}

func (a *App) buildRemoteModelSettings(host, workspace, model string, remotePort int, cfg *config.Config) (*config.ModelRuntimeSettings, string, error) {
	offerID, err := config.NewModelSettingsOfferID()
	if err != nil {
		return nil, "", err
	}
	return a.buildRemoteModelSettingsOffer(host, workspace, model, remotePort, cfg, offerID)
}

func (a *App) buildRemoteModelSettingsOffer(host, workspace, model string, remotePort int, cfg *config.Config, offerID string) (_ *config.ModelRuntimeSettings, _ string, buildErr error) {
	defer func() {
		if buildErr != nil {
			a.finishCredentialProxyOffer(host, workspace, offerID)
		}
	}()
	revision := cfg.ModelRuntimeFingerprint(model)
	bundle := &config.ModelRuntimeSettings{OfferID: offerID, Revision: revision, ProxyURL: fmt.Sprintf("http://127.0.0.1:%d", remotePort), Credentials: map[string]string{}, Preferences: cfg.RuntimeModelPreferences()}
	refs := map[string]string{}
	for _, base := range cfg.Providers {
		if !base.Configured() || !modelProviderAccessAllowed(cfg.Desktop.ProviderAccess, base.Name) {
			continue
		}
		for _, modelID := range base.ModelList() {
			ref := base.Name + "/" + modelID
			entry, ok := cfg.ResolveModel(ref)
			if !ok {
				continue
			}
			route, err := a.applyCredentialProxySnapshot(host, workspace, ref, cfg, revision, offerID)
			if err != nil {
				return nil, "", err
			}
			p := *entry
			p.Name = remoteSnapshotProviderName(base.Name, modelID)
			p.ModelsURL, p.BalanceURL, p.APIKeyEnv = "", "", ""
			p.Headers, p.ExtraBody = nil, nil
			p.NoProxy = true
			p.Model, p.Default, p.Models = modelID, "", nil
			bundle.Providers = append(bundle.Providers, p)
			bundle.Credentials[p.Name] = route.token
			if ref == model {
				bundle.SourceToken = route.token
			}
			refs[ref] = p.Name + "/" + modelID
			if modelID == base.DefaultModel() {
				refs[base.Name] = refs[ref]
			}
		}
	}
	mapRef := func(ref string) string {
		if mapped := refs[ref]; mapped != "" {
			return mapped
		}
		return ref
	}
	p := &bundle.Preferences
	p.PlannerModel, p.VisionModel, p.WebSearchModel = mapRef(p.PlannerModel), mapRef(p.VisionModel), mapRef(p.WebSearchModel)
	p.GuardianModel, p.RecoveryModel, p.SubagentModel = mapRef(p.GuardianModel), mapRef(p.RecoveryModel), mapRef(p.SubagentModel)
	p.SubagentModels = map[string]string{}
	for name, ref := range cfg.Agent.SubagentModels {
		p.SubagentModels[name] = mapRef(ref)
	}
	if refs[model] == "" {
		return nil, "", fmt.Errorf("no available remote model in saved settings")
	}
	bundle.References = refs
	return bundle, refs[model], nil
}

func (a *App) finishCredentialProxyOffer(host, workspace, offerID string) {
	if offerID == "" {
		return
	}
	a.credProxyMu.Lock()
	p := a.credProxy
	a.credProxyMu.Unlock()
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	scope := credentialProxyScope(host, workspace)
	for _, route := range p.routes {
		if route.scope == scope {
			delete(route.holds, offerID)
		}
	}
}

// A managed Serve can refresh at its own run boundary, including durable
// inbox dispatch. Authentication is the currently owned immutable route token;
// the request cannot choose a local workspace or disclose a real credential.
func (a *App) serveModelSettingsSource(w http.ResponseWriter, r *http.Request, route *credProxyRoute) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var request config.ModelSettingsSourceRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || len(request.OfferID) != 32 || (request.Mode != "prepare" && request.Mode != "finish") {
		http.Error(w, "invalid model settings request", http.StatusBadRequest)
		return
	}
	if _, err := hex.DecodeString(request.OfferID); err != nil {
		http.Error(w, "invalid model settings offer", http.StatusBadRequest)
		return
	}
	offers := []string{request.PreviousOfferID}
	if request.Mode == "finish" {
		offers = append(offers, request.OfferID)
	}
	if !a.reconcileCredentialProxyGenerations(route.host, route.workspace, remoteModelSettingsStatus{ModelSettingsOwnership: request.ModelSettingsOwnership, Version: 1, OwnedRevisions: request.OwnedRevisions, UnversionedOwners: request.UnversionedOwners}, offers...) {
		http.Error(w, "stale model settings ownership", http.StatusConflict)
		return
	}
	cfg, err := config.LoadModelRuntimeSnapshot(".")
	if err != nil {
		http.Error(w, "cannot read saved model settings", http.StatusServiceUnavailable)
		return
	}
	model := request.Model
	if model == "" {
		model = route.ref
	}
	model, err = resolveModelSettingsRuntime(cfg, model)
	if err != nil {
		http.Error(w, "choose an available model in Desktop Settings before starting another run", http.StatusConflict)
		return
	}
	response := config.ModelSettingsSourceResponse{Version: 1, Revision: cfg.ModelRuntimeFingerprint(model)}
	if request.Mode == "prepare" && request.AppliedRevision != response.Revision {
		if request.RemotePort < 1 || request.RemotePort > 65535 {
			http.Error(w, "invalid credential tunnel port", http.StatusBadRequest)
			return
		}
		response.Settings, response.Ref, err = a.buildRemoteModelSettingsOffer(route.host, route.workspace, model, request.RemotePort, cfg, request.OfferID)
		if err != nil {
			http.Error(w, "cannot prepare saved model settings", http.StatusConflict)
			return
		}
		if !a.reserveCredentialProxyInstall(route.host, route.workspace, request.OfferID, response.Revision, request.OwnershipIncarnation) {
			a.finishCredentialProxyOffer(route.host, route.workspace, request.OfferID)
			http.Error(w, "model settings owner was replaced", http.StatusConflict)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(response)
}

// ensureRemoteModelSettings is the Desktop remote run-admission boundary.
// Approval/ask/steer replies bypass it because they belong to the accepted run.
// The returned generation scopes the admission (revision or legacy skip) to one
// tab generation; callers must re-admit before a target that no longer runs it.
func (a *App) ensureRemoteModelSettings(tabID string) (string, uint64, error) {
	if !a.remoteTabLocalProxy(tabID) {
		return "", 0, nil
	}
	for {
		cfg, err := config.LoadModelRuntimeSnapshot(".")
		if err != nil {
			return "", 0, err
		}
		a.registry.Mu.Lock()
		tab := a.registry.Tabs[tabID]
		if tab == nil {
			a.registry.Mu.Unlock()
			return "", 0, fmt.Errorf("remote session is no longer available")
		}
		model, applied, generation, path := tab.Model, tab.Settings.Revision, tab.Gen, tab.Routing.CurrentPath
		valid := tab.Settings.Generation == generation && tab.Settings.SessionPath == path
		// Generation 0 is an unrecorded verdict, not a legacy one: fresh and
		// restored tabs run generation 0 before their first attachment.
		unsupported := tab.Settings.UnsupportedGen != 0 && tab.Settings.UnsupportedGen == generation
		a.registry.Mu.Unlock()
		if unsupported {
			return "", generation, nil
		}
		if model == "" {
			model = resolveNewSessionModel(cfg)
		}
		desired := cfg.ModelRuntimeFingerprint(model)
		if valid && applied == desired {
			return applied, generation, nil
		}
		next, err := resolveModelSettingsRuntime(cfg, model)
		if err == nil {
			err = a.SetRemoteTabModel(tabID, next)
		}
		if err != nil {
			if isRemoteModelSettingsUnsupported(err) {
				// A legacy Serve cannot apply snapshots; admit without a revision
				// only when the verdict belongs to the current connection.
				a.registry.Mu.Lock()
				current := a.registry.Tabs[tabID]
				recorded := current == tab && current.Gen == generation && current.Routing.CurrentPath == path
				if recorded {
					current.Settings.UnsupportedGen = generation
				}
				a.registry.Mu.Unlock()
				if !recorded {
					// A reconnect replaced the probe's target mid-flight; the
					// replacement Serve may speak the protocol, so re-probe it
					// instead of admitting against the retired fence.
					continue
				}
				return "", generation, nil
			}
			a.registry.Mu.Lock()
			if current := a.registry.Tabs[tabID]; current == tab && current.Gen == generation && current.Routing.CurrentPath == path {
				current.Settings.Failure = modelSettingsIssue("apply_failed", err).Message
				current.Settings.FailureRevision = desired
			}
			a.registry.Mu.Unlock()
			return "", 0, fmt.Errorf("model settings were saved but the remote session could not apply them: %w", err)
		}
		a.registry.Mu.Lock()
		acknowledged := tab.Settings.Revision != "" && tab.Settings.Generation == tab.Gen && tab.Settings.SessionPath == tab.Routing.CurrentPath
		a.registry.Mu.Unlock()
		if !acknowledged {
			return "", 0, fmt.Errorf("remote session did not acknowledge the saved model settings")
		}
		// Read the current file again: another save may have won during the
		// remote build. Never admit a new request with that stale completion.
	}
}

func (a *App) appendRemoteModelSettingsStatus(result *ModelSettingsResult) {
	cfg, err := config.LoadModelRuntimeSnapshot(".")
	if err != nil {
		return
	} // the global read failure is already in the result
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	for _, tab := range a.registry.Tabs {
		if tab == nil {
			continue
		}
		host, ok := cfg.RemoteHost(tab.Ref.HostID)
		if !ok || !host.CredentialProxyEnabled() {
			continue
		}
		model := tab.Model
		if model == "" {
			model = resolveNewSessionModel(cfg)
		}
		desired := cfg.ModelRuntimeFingerprint(model)
		// Generation 0 is an unrecorded verdict: a not-yet-attached tab has not
		// probed any Serve and must stay pending, not claim not_required.
		if tab.Settings.UnsupportedGen != 0 && tab.Settings.UnsupportedGen == tab.Gen {
			// Legacy targets never apply snapshots, so report them as not required
			// instead of leaving the settings receipt pending indefinitely.
			result.Targets = append(result.Targets, ModelSettingsTarget{TabID: tab.Id, Title: tab.TopicTitle, Application: "not_required", AppliedRevision: tab.Settings.Revision, DesiredRevision: desired})
			continue
		}
		state := "applied"
		if tab.Settings.Revision != desired || tab.Settings.Generation != tab.Gen || tab.Settings.SessionPath != tab.Routing.CurrentPath {
			state = "pending"
			if tab.Settings.Failure != "" && tab.Settings.FailureRevision == desired {
				state = "failed"
				result.Application = "failed"
				result.Issues = append(result.Issues, ModelSettingsIssue{Code: "remote_apply_failed", Message: tab.Settings.Failure})
			} else if result.Application != "failed" {
				result.Application = "pending"
			}
		}
		result.Targets = append(result.Targets, ModelSettingsTarget{TabID: tab.Id, Title: tab.TopicTitle, Application: state, AppliedRevision: tab.Settings.Revision, DesiredRevision: desired})
	}
}

// CheckRemotePlatform verifies the connected host runs a supported OS
// (Linux/macOS). The connect wizard calls it before directory browsing, so
// unsupported hosts fail early with one message.
func (a *App) CheckRemotePlatform(hostID string) error {
	rt, err := a.remoteRT()
	if err != nil {
		return err
	}
	return rt.CheckPlatform(a.bootContext(), hostID)
}

func (a *App) AddRemoteProject(hostID, workspace string) (RemoteProjectView, error) {
	hostID = strings.TrimSpace(hostID)
	workspace = strings.TrimSpace(workspace)
	var view RemoteProjectView
	err := editUserConfigIfChanged(func(c *config.Config) (bool, error) {
		// Overlapping pins on one host collapse into the existing group.
		// This avoids duplicate serves over the same files and returns the
		// canonical workspace with Merged set.
		if merged, ok := resolveOverlappingWorkspace(c.Remote.Projects, hostID, workspace); ok {
			workspace = merged
			stored, retained := c.RemoteProject(hostID, merged)
			if !retained {
				return false, fmt.Errorf("remote project was not retained")
			}
			view = remoteProjectEntryToView(stored)
			view.Merged = true
			return false, nil
		}
		entry := config.RemoteProjectEntry{
			HostID:    hostID,
			Workspace: workspace,
		}
		if err := c.UpsertRemoteProject(entry); err != nil {
			return false, err
		}
		stored, ok := c.RemoteProject(entry.HostID, entry.Workspace)
		if !ok {
			return false, fmt.Errorf("remote project was not retained")
		}
		view = remoteProjectEntryToView(stored)
		return true, nil
	})
	if err != nil {
		return RemoteProjectView{}, err
	}
	return view, nil
}

func (a *App) RemoveRemoteProject(hostID, workspace string) error {
	return editUserConfig(func(c *config.Config) error {
		c.RemoveRemoteProject(strings.TrimSpace(hostID), strings.TrimSpace(workspace))
		return nil
	})
}

// remoteProjectNodes lists pinned remote workspaces as project group shells
// for the tree snapshot. Read failures degrade to "no remote projects" at the
// caller — a broken config must not take the whole tree down.
func (a *App) remoteProjectNodes() ([]ProjectNode, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	out := make([]ProjectNode, 0, len(cfg.Remote.Projects))
	for _, p := range cfg.Remote.Projects {
		label := strings.TrimSpace(p.Title)
		if label == "" {
			label = remoteWorkspaceName(p.Workspace)
		}
		out = append(out, ProjectNode{
			Key:   "project_remote_" + store.RemoteWorkspaceSlug(p.HostID+":"+p.Workspace),
			Kind:  "project",
			Label: label,
			// Root participates in tree selection and drag identity. Qualify it
			// with the host so identical paths on two hosts never alias.
			Root:   "remote-project:" + p.HostID + ":" + p.Workspace,
			Remote: &RemoteTabRef{HostID: p.HostID, Workspace: p.Workspace},
		})
	}
	return out, nil
}

// registerRemoteTabOpen serializes reuse, error-shell retirement, and insert.
func (a *App) registerRemoteTabOpen(tab *remoteTab, hostLabel string, opts RemoteTabOpenOptions) remoteTabOpenRegistration {
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	if a.registry.Tabs == nil {
		a.registry.Tabs = map[string]*remoteTab{}
	}
	var result remoteTabOpenRegistration
	for _, existing := range a.registry.Tabs {
		if existing.Ref != tab.Ref || existing.State == "error" {
			continue
		}
		result.ReuseID = existing.Id
		result.ReuseBlank = existing.Session.Reset
		result.Revive = existing.State == "disconnected" || existing.State == "serve_down"
		// A ready tab keeps its current route until /new succeeds. Revived shells
		// still need the requested blank identity committed before bootstrap so
		// their first attach enters the requested session.
		result.CommitSelection = strings.TrimSpace(opts.SessionName) != "" || strings.TrimSpace(opts.SessionPath) != "" || opts.NewSession && result.Revive
		if strings.TrimSpace(opts.SessionName) != "" || strings.TrimSpace(opts.SessionPath) != "" || opts.NewSession {
			result.Selection = newRemoteTabPendingOpenSelection(opts)
			result.PreviousSelection = &remoteTabOpenSelection{
				Session: existing.Session, TopicTitle: existing.TopicTitle,
				CurrentPath: existing.Routing.CurrentPath,
				Pending:     cloneRemotePendingEvents(existing.PendingEvents), Runtime: existing.Runtime,
			}
		}
		return result
	}
	for id, existing := range a.registry.Tabs {
		if existing.Ref != tab.Ref || existing.State != "error" {
			continue
		}
		if existing.Cancel != nil {
			result.Retired = append(result.Retired, existing.Cancel)
		}
		delete(a.registry.Tabs, id)
		a.registry.Layout.Order = removeRemoteTabOrderID(a.registry.Layout.Order, id)
	}
	tab.ModelSeq = remoteTabModelSeq.Add(1)
	a.registry.Tabs[tab.Id] = tab
	a.registry.Layout.Order = append(a.registry.Layout.Order, tab.Id)
	return result
}

// commitRemoteTabOpenRegistration applies a reused shell's requested identity
// only after the single-surface visibility transaction has succeeded. Until
// then the persisted shell and Serve remain aligned on the previous session.
func (a *App) commitRemoteTabOpenRegistration(registration *remoteTabOpenRegistration, hostLabel string, opts RemoteTabOpenOptions) bool {
	if registration.ReuseID == "" {
		return false
	}
	a.registry.Mu.Lock()
	existing := a.registry.Tabs[registration.ReuseID]
	if existing == nil {
		a.registry.Mu.Unlock()
		return false
	}
	a.registry.Mu.Unlock()
	if !existing.SelectionMu.TryLock() {
		a.registry.Mu.Lock()
		defer a.registry.Mu.Unlock()
		if a.registry.Tabs[registration.ReuseID] != existing {
			return false
		}
		existing.HostLabel = hostLabel
		if registration.Selection != nil {
			registration.Selection.Deferred = true
			registration.Selection.Revision = 0
			registration.Selection.IdentityCommitted = false
			registration.Selection.Previous = nil
			existing.PendingSelection = registration.Selection
		}
		return true
	}
	defer existing.SelectionMu.Unlock()
	existing.RouteEventMu.Lock()
	defer existing.RouteEventMu.Unlock()
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	if a.registry.Tabs[registration.ReuseID] != existing {
		return false
	}
	existing.HostLabel = hostLabel
	if registration.Selection != nil {
		registration.ReuseBlank = existing.Session.Reset
		registration.PreviousSelection = &remoteTabOpenSelection{
			Session: existing.Session, TopicTitle: existing.TopicTitle,
			CurrentPath: existing.Routing.CurrentPath,
			Pending:     cloneRemotePendingEvents(existing.PendingEvents), Runtime: existing.Runtime,
		}
		// A ready selection commits its provisional identity before its async
		// /resume starts. If another click wins first, restore the snapshot Serve
		// still owns before committing the newer provisional identity.
		pending := existing.PendingSelection
		if pending != nil && pending.IdentityCommitted && pending.Previous != nil {
			restoreRemoteTabOpenSelectionLocked(existing, pending.Previous)
			registration.PreviousSelection = pending.Previous
			registration.ReuseBlank = pending.Previous.Session.Reset
		}
		existing.SelectionRevision++
		registration.Selection.Revision = existing.SelectionRevision
		registration.Selection.ReuseBlank = registration.ReuseBlank
		registration.Selection.Previous = registration.PreviousSelection
		if registration.PreviousSelection != nil {
			registration.PreviousSelection.Revision = existing.SelectionRevision
		}
		if existing.State == "connecting" || existing.State == "reconnecting" {
			registration.Selection.Deferred = true
			existing.PendingSelection = registration.Selection
			return true
		}
		existing.PendingSelection = nil
	}
	if registration.CommitSelection {
		existing.Session.NewSession = opts.NewSession
		existing.Session.Name = strings.TrimSpace(opts.SessionName)
		existing.Session.Path = strings.TrimSpace(opts.SessionPath)
		if title := strings.TrimSpace(opts.SessionTitle); title != "" {
			existing.TopicTitle = title
		}
		if existing.Session.NewSession {
			commitRemoteTabAttachRoute(existing, "", true)
		} else if existing.Session.Path != "" {
			commitRemoteTabAttachRoute(existing, existing.Session.Path, false)
		}
		if existing.State == "ready" {
			registration.Selection.IdentityCommitted = true
			existing.PendingSelection = registration.Selection
		}
		existing.Err = ""
	}
	if registration.Revive {
		existing.State = "connecting"
		existing.Err = ""
	}
	return true
}

// OpenRemoteProjectTab registers the project (idempotent), opens an in-app
// tab for the remote workspace, and returns its meta immediately. The remote
// Serve bootstrap runs in the background: a first run downloads/installs the
// CLI and can take minutes, so the surface follows progress through
// remote-tab:{id}:state events instead of this promise.
func (a *App) OpenRemoteProjectTab(hostID, workspace string, opts RemoteTabOpenOptions) (TabMeta, error) {
	singleSurface := a.singleSurfaceLayoutEnabled()
	if singleSurface {
		a.singleSurfaceMu.Lock()
		defer a.singleSurfaceMu.Unlock()
	}
	a.tabSelectionMu.Lock()
	defer a.tabSelectionMu.Unlock()

	hostID = strings.TrimSpace(hostID)
	workspace = strings.TrimSpace(workspace)
	if hostID == "" || workspace == "" {
		return TabMeta{}, fmt.Errorf("remote project tab: host and workspace are required")
	}
	cfg, err := config.Load()
	if err != nil {
		return TabMeta{}, err
	}
	host, ok := cfg.RemoteHost(hostID)
	if !ok {
		return TabMeta{}, fmt.Errorf("remote host %q is not configured", hostID)
	}
	if err := a.snapshotActiveLocalBeforeRemote(); err != nil {
		return TabMeta{}, err
	}
	// The pin registry collapses overlapping paths into the existing group:
	// whatever nested path the caller asked for, the tab must land on the
	// canonical workspace so tabs and serves stay one-per-group.
	proj, err := a.AddRemoteProject(hostID, workspace)
	if err != nil {
		return TabMeta{}, err
	}
	workspace = proj.Workspace

	ref := RemoteTabRef{HostID: hostID, Workspace: workspace}
	tabID := newTabID()
	model := ""
	if host.CredentialProxyEnabled() {
		model = resolveNewSessionModel(cfg)
	}
	title := strings.TrimSpace(opts.SessionTitle)
	if title == "" {
		title = remoteWorkspaceName(workspace)
	}
	tab := &remoteTab{
		Id: tabID, Ref: ref, State: "connecting",
		Session:   remoteTabSessionState{NewSession: opts.NewSession, Name: strings.TrimSpace(opts.SessionName), Path: strings.TrimSpace(opts.SessionPath)},
		HostLabel: host.Name, TopicTitle: title, Model: model,
		Routing: remoteTabSessionRouting{CurrentPath: strings.TrimSpace(opts.SessionPath), Running: map[string]bool{}},
	}

	// Reuse-or-insert is atomic so concurrent opens cannot create two sessions.
	registration := a.registerRemoteTabOpen(tab, host.Name, opts)
	for _, cancel := range registration.Retired {
		cancel()
	}
	if registration.ReuseID != "" {
		_, ok := a.remoteTabMetaSnapshot(registration.ReuseID)
		if !ok {
			return TabMeta{}, fmt.Errorf("remote tab %q closed while opening", registration.ReuseID)
		}
		if singleSurface {
			_, err = a.keepOnlyRemoteVisibleTab(registration.ReuseID)
			if err != nil {
				return TabMeta{}, err
			}
		}
		if !a.commitRemoteTabOpenRegistration(&registration, host.Name, opts) {
			return TabMeta{}, fmt.Errorf("remote tab %q closed while opening", registration.ReuseID)
		}

		// Apply the requested session transition only after the visible-surface
		// transaction succeeds. A snapshot failure must leave the remote Serve's
		// current conversation untouched so retrying the navigation is safe.
		if registration.Revive {
			a.registry.EmitRemoteTabState(registration.ReuseID, "connecting", "")
			procutil.GoRemoteTabSafe(&a.registry.Tasks, "remoteTabServe", func() { a.bootstrapRemoteTab(registration.ReuseID, hostID, workspace) }, a.panicSink)
		} else if registration.Selection != nil && registration.Selection.Deferred {
			// The reconnect/attach path applies the latest selection after ready.
		} else if name := strings.TrimSpace(opts.SessionName); name != "" || strings.TrimSpace(opts.SessionPath) != "" {
			a.resumeRemoteTabOpenAsync(registration.ReuseID, name, opts.SessionPath, opts.SessionTitle, registration.PreviousSelection)
		} else {
			// Reuse the pending blank like EnsureBlankTab does locally; only
			// reset again once the current session earned content.
			if opts.NewSession && !registration.ReuseBlank {
				if err := a.resetRemoteTabSession(registration.ReuseID); err != nil {
					return TabMeta{}, err
				}
			}
		}
		meta, ok := a.remoteTabMetaSnapshot(registration.ReuseID)
		if !ok {
			return TabMeta{}, fmt.Errorf("remote tab %q closed while opening", registration.ReuseID)
		}
		a.activateRemoteTab(registration.ReuseID, meta)
		a.saveTabsFromRemote()
		return meta, nil
	}

	a.registry.EmitRemoteTabState(tabID, "connecting", "")
	meta, ok := a.remoteTabMetaSnapshot(tabID)
	if !ok {
		return TabMeta{}, fmt.Errorf("remote tab %q closed while opening", tabID)
	}
	if singleSurface {
		meta, err = a.keepOnlyRemoteVisibleTab(tabID)
		if err != nil {
			_ = a.closeRemoteTabRegistration(tabID, true)
			return TabMeta{}, err
		}
	}
	a.activateRemoteTab(tabID, meta)
	procutil.GoRemoteTabSafe(&a.registry.Tasks, "remoteTabServe", func() { a.bootstrapRemoteTab(tabID, hostID, workspace) }, a.panicSink)
	// Persist after activation so the file records the highlighted remote id.
	a.saveTabsFromRemote()
	return meta, nil
}

// restoreRemoteTabShells rebuilds disconnected registry entries from the
// persisted tab file so remote tabs survive a restart. Shells never connect
// on their own: activating one (SetActiveTab) or opening its project
// bootstraps the reconnect, which lands in a fresh blank session.
func (a *App) restoreRemoteTabShells(f desktopTabsFile) {
	if len(f.RemoteTabs) == 0 {
		return
	}
	// Local ids are snapshotted under a.Mu BEFORE taking remoteTabMu — the
	// save path locks in the a.Mu → tabsSaveMu → remoteTabMu order, so this
	// function must never hold remoteTabMu while wanting a.Mu.
	a.mu.RLock()
	localIDs := make(map[string]bool, len(a.tabs))
	for id := range a.tabs {
		localIDs[id] = true
	}
	a.mu.RUnlock()

	cfg, cfgErr := config.Load()
	a.registry.Mu.Lock()
	if a.registry.Tabs == nil {
		a.registry.Tabs = map[string]*remoteTab{}
	}
	a.registry.Layout.StripOrder = append([]string(nil), f.TabOrder...)
	restoredIDs := make(map[string]bool, len(f.RemoteTabs))
	for _, entry := range f.RemoteTabs {
		id := strings.TrimSpace(entry.ID)
		hostID := strings.TrimSpace(entry.HostID)
		ws := strings.TrimSpace(entry.Workspace)
		if id == "" || hostID == "" || ws == "" || localIDs[id] || a.registry.Tabs[id] != nil {
			continue
		}
		hostLabel, model := hostID, ""
		if cfgErr == nil {
			if host, ok := cfg.RemoteHost(hostID); ok {
				if name := strings.TrimSpace(host.Name); name != "" {
					hostLabel = name
				}
				if host.CredentialProxyEnabled() {
					model = strings.TrimSpace(entry.Model)
				}
			}
		}
		title := strings.TrimSpace(entry.TopicTitle)
		if title == "" {
			title = remoteWorkspaceName(ws)
		}
		sessionName := strings.TrimSpace(entry.SessionName)
		sessionPath := strings.TrimSpace(entry.SessionPath)
		restored := &remoteTab{
			Id: id, Ref: RemoteTabRef{HostID: hostID, Workspace: ws},
			State: "disconnected",
			Session: remoteTabSessionState{
				NewSession: entry.SessionReset || sessionName == "" && sessionPath == "",
				Name:       sessionName,
				Path:       sessionPath,
				Reset:      entry.SessionReset,
			},
			HostLabel: hostLabel, TopicTitle: title, Model: model,
			Routing: remoteTabSessionRouting{CurrentPath: sessionPath, Running: map[string]bool{}},
		}
		restored.ModelSeq = remoteTabModelSeq.Add(1)
		a.registry.Tabs[id] = restored
		restoredIDs[id] = true
	}
	seen := make(map[string]bool, len(restoredIDs))
	for _, id := range f.RemoteTabOrder {
		if restoredIDs[id] && !seen[id] {
			a.registry.Layout.Order = append(a.registry.Layout.Order, id)
			seen[id] = true
		}
	}
	for _, entry := range f.RemoteTabs {
		id := strings.TrimSpace(entry.ID)
		if restoredIDs[id] && !seen[id] {
			a.registry.Layout.Order = append(a.registry.Layout.Order, id)
			seen[id] = true
		}
	}
	a.registry.Mu.Unlock()
}

// activateRemoteTab highlights the tab in the strip and tells the frontend
// chrome to adopt it.
func (a *App) activateRemoteTab(tabID string, meta TabMeta) {
	a.registry.Mu.Lock()
	a.registry.Layout.ActiveID = tabID
	a.registry.Mu.Unlock()
	a.emitRemoteEvent("remote-tab:opened", meta)
}

// snapshotActiveLocalBeforeRemote preserves the same data-loss barrier used
// by local-to-local tab switches. The caller serializes cross-registry tab
// selection with tabSelectionMu.
//
// 任务 837: with 831① the local-to-local switch no longer snapshots inline —
// every state hands the flush to the tab's background snapshot loop. A
// local-to-remote selection is the same kind of boundary (nothing mutates the
// session; TurnDone autosave has already persisted every completed turn), so
// it goes through the same switch form instead of snapshotTabForAction's
// durable pre-mutation barrier, keeping the selection path free of any
// synchronous snapshot.
func (a *App) snapshotActiveLocalBeforeRemote() error {
	a.registry.Mu.Lock()
	remoteActive := a.registry.Layout.ActiveID != ""
	a.registry.Mu.Unlock()
	if remoteActive {
		return nil
	}
	a.mu.RLock()
	active := a.tabs[a.activeTabID]
	a.mu.RUnlock()
	return a.snapshotTabForSwitch(active)
}

func (a *App) remoteTabMetaSnapshot(tabID string) (TabMeta, bool) {
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	tab := a.registry.Tabs[tabID]
	if tab == nil {
		return TabMeta{}, false
	}
	return remoteTabMetaLocked(tab), true
}

// bootstrapRemoteTab drives one remote tab to a terminal state: ensure the
// SSH connection, ensure the remote Serve + loopback tunnel, then report
// ready (or the failure) on the tab's state channel.
func (a *App) bootstrapRemoteTab(tabID, hostID, workspace string) {
	// Idempotence guard: a concurrent reattach may have brought this tab to
	// ready while the open call was still in flight — bootstrapping again
	// would re-enter the session and stack a second pump.
	a.registry.Mu.Lock()
	tabState := ""
	if tab := a.registry.Tabs[tabID]; tab != nil {
		tabState = tab.State
	}
	a.registry.Mu.Unlock()
	if tabState == "ready" {
		return
	}
	rt, err := a.remoteRT()
	if err != nil {
		a.registry.EmitRemoteTabState(tabID, "error", err.Error())
		return
	}
	// Connect is idempotent: an already connecting/connected host returns
	// nil, a stopped generation is replaced with a fresh dial.
	if err := rt.Connect(hostID); err != nil {
		a.registry.EmitRemoteTabState(tabID, "error", err.Error())
		return
	}
	if err := waitForRemoteHost(rt, hostID, 60*time.Second); err != nil {
		a.registry.EmitRemoteTabState(tabID, "error", err.Error())
		return
	}
	ctx := a.bootContext()
	if ctx == nil {
		ctx = context.Background()
	}
	view, token, err := rt.EnsureServer(ctx, hostID, workspace)
	if err != nil {
		a.registry.EmitRemoteTabState(tabID, "error", err.Error())
		return
	}
	if view.State != "ready" || view.LocalURL == "" {
		msg := view.Error
		if msg == "" {
			msg = view.Message
		}
		if msg == "" {
			msg = "remote serve did not report a local URL"
		}
		a.registry.EmitRemoteTabState(tabID, "serve_down", msg)
		return
	}
	a.registry.Mu.Lock()
	openTab := a.registry.Tabs[tabID]
	if openTab == nil {
		a.registry.Mu.Unlock()
		return // closed while the bootstrap was in flight
	}
	opts := RemoteTabOpenOptions{NewSession: openTab.Session.NewSession, SessionName: openTab.Session.Name, SessionPath: openTab.Session.Path, SessionTitle: openTab.TopicTitle}
	a.registry.Mu.Unlock()
	// ctx outlives the call: the pump derives from it, while the handshake
	// and session entry inside run under a bounded sub-context.
	entered, err := a.attachRemoteTabServe(ctx, tabID, view.LocalURL, token, view.InstanceID, opts)
	if err != nil {
		// Pump failures publish their own reconnecting/error state. Only a
		// pre-attach failure should transition the original connecting shell.
		a.registry.Mu.Lock()
		current := a.registry.Tabs[tabID]
		connecting := current != nil && current.State == "connecting"
		a.registry.Mu.Unlock()
		if connecting {
			a.registry.EmitRemoteTabState(tabID, "error", err.Error())
		}
		return
	}
	a.registry.Mu.Lock()
	openTab = a.registry.Tabs[tabID]
	if openTab == nil {
		a.registry.Mu.Unlock()
		return
	}
	gen := openTab.Gen
	if openTab.AttachedGen != gen || openTab.State != "connecting" {
		a.registry.Mu.Unlock()
		return
	}
	openTab.Session.Reset = entered && opts.NewSession
	freshSession := openTab.Session.Reset
	if freshSession {
		// A bootstrapped fresh session carries the localized default title,
		// same as the live-tab reset path.
		openTab.TopicTitle = a.localizedDefaultTopicTitle()
	}
	a.registry.Mu.Unlock()
	if !a.publishRemoteTabAttachedReady(tabID, gen) {
		return
	}
	if freshSession {
		// A fresh session has no transcript in /sessions until its first save.
		// The ready-only event does not refresh that listing, so publish the
		// current ready meta in route/status order to prevent stale overwrites.
		openTab.RouteEventMu.Lock()
		a.registry.Mu.Lock()
		current := a.registry.Tabs[tabID]
		if current != openTab || current.Gen != gen || current.State != "ready" {
			a.registry.Mu.Unlock()
			openTab.RouteEventMu.Unlock()
			return
		}
		meta := remoteTabMetaLocked(current)
		a.registry.Mu.Unlock()
		a.emitRemoteEvent("remote-tab:updated", meta)
		openTab.RouteEventMu.Unlock()
	}
	// The confirmed /events pump makes the session usable without losing prompts.
	// Saving the explorer default is auxiliary and cannot downgrade a healthy tab.
	_ = saveLastRemoteWorkspace(hostID, workspace)
}

func (a *App) acceptRemoteRuntimeFrame(tabID string, gen uint64, path string, frame json.RawMessage) {
	var payload struct {
		State json.RawMessage `json:"runtimeState"`
	}
	if json.Unmarshal(frame, &payload) != nil || len(payload.State) == 0 {
		return
	}
	state, decodeErr := decodeRemoteRuntimeState(payload.State)
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	a.registry.Mu.Unlock()
	if tab == nil {
		return
	}
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	a.registry.Mu.Lock()
	if a.registry.Tabs[tabID] != tab || tab.Gen != gen {
		a.registry.Mu.Unlock()
		return
	}
	if path == "" {
		path = tab.Routing.CurrentPath
	}
	if decodeErr != nil {
		markRemoteRuntimeUnknownLocked(tab, path)
		a.registry.Mu.Unlock()
		a.emitRuntimeStateChanged()
		procutil.GoRemoteTabSafe(&a.registry.Tasks, "appstate.RemoteRuntimeSync", func() { _, _ = a.SyncRuntimeState() }, a.panicSink)
		return
	}
	previous, found := tab.RuntimeStates[path]
	resync := !found || previous.RuntimeEpoch != state.RuntimeEpoch || (previous.Revision == state.Revision && previous != state)
	if resync {
		if tab.RuntimeConflicts[path] == state {
			resync = false
		} else {
			if tab.RuntimeConflicts == nil {
				tab.RuntimeConflicts = map[string]event.RuntimeStateSnapshot{}
			}
			tab.RuntimeConflicts[path] = state
		}
	}
	changed := acceptRemoteRuntimeStateLocked(tab, path, state, false)
	meta := remoteTabMetaLocked(tab)
	a.registry.Mu.Unlock()
	if changed {
		a.emitRemoteEvent("remote-tab:updated", meta)
		a.emitRuntimeStateChanged()
	} else if resync {
		procutil.GoRemoteTabSafe(&a.registry.Tasks, "appstate.RemoteRuntimeSync", func() { _, _ = a.SyncRuntimeState() }, a.panicSink)
	}
}

// SyncRuntimeState reconciles each Serve connection once, regardless of how
// many tabs it owns. It is separate from the memory-only snapshot getter.
func (a *App) SyncRuntimeState() (RuntimeStateProjection, error) {
	syncer := &a.remoteRuntimeSync
	syncer.Mu.Lock()
	if syncer.Pending {
		syncer.Mu.Unlock()
		return a.GetRuntimeStateSnapshot(), nil
	}
	syncer.Pending = true
	if syncer.Unsupported == nil {
		syncer.Unsupported = map[string]string{}
	}
	syncer.Mu.Unlock()
	defer func() { syncer.Mu.Lock(); syncer.Pending = false; syncer.Mu.Unlock() }()
	connections := map[string]remoteRuntimeConnection{}
	a.registry.Mu.Lock()
	for id, tab := range a.registry.Tabs {
		if tab.Client == nil || tab.State != "ready" {
			continue
		}
		key := fmt.Sprintf("%s\x00%s\x00%s", tab.Ref.HostID, tab.Ref.Workspace, tab.Base)
		conn := connections[key]
		conn.id, conn.key, conn.base, conn.client = id, key, tab.Base, tab.Client
		states := map[string]event.RuntimeStateSnapshot{}
		maps.Copy(states, tab.RuntimeStates)
		conn.targets = append(conn.targets, remoteRuntimeTarget{id, tab.Gen, tab.SelectionRevision, tab.Client, states, maps.Clone(tab.RuntimeUnknown)})
		connections[key] = conn
	}
	a.registry.Mu.Unlock()
	var firstErr error

	for _, conn := range connections {
		if err := a.syncRemoteRuntimeConnection(conn); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if firstErr != nil {
		slog.Warn("remote runtime synchronization failed", "source", "serve", "reason", "reconcile", "connections", len(connections), "failures", remoteRuntimeDiagnostics.failures.Add(1))
	}
	a.emitRuntimeStateChanged()
	return a.GetRuntimeStateSnapshot(), firstErr
}

func (a *App) markRemoteRuntimeSyncFailed(targets []remoteRuntimeTarget, failed bool) {
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	for _, target := range targets {
		if tab := a.registry.Tabs[target.id]; tab != nil && tab.Gen == target.gen && tab.Client == target.client && tab.SelectionRevision == target.selection {
			tab.Runtime.SyncFailed = failed
			if failed {
				markRemoteRuntimeUnknownLocked(tab, tab.Routing.CurrentPath)
				for path := range tab.RuntimeStates {
					markRemoteRuntimeUnknownLocked(tab, path)
				}
			}
		}
	}
}

func (a *App) syncRemoteRuntimeConnection(conn remoteRuntimeConnection) error {
	syncer := &a.remoteRuntimeSync
	sort.Slice(conn.targets, func(i, j int) bool { return conn.targets[i].id < conn.targets[j].id })
	first := conn.targets[0]
	capabilityKey := fmt.Sprintf("%s\x00%s\x00%d\x00%p", conn.key, first.id, first.gen, first.client)
	syncer.Mu.Lock()
	unsupported := syncer.Unsupported[conn.key] == capabilityKey
	syncer.Mu.Unlock()
	if unsupported {
		_, err := a.RemoteTabStatus(conn.id)
		a.markRemoteRuntimeSyncFailed(conn.targets, err != nil)
		return err
	}
	ctx, cancel := context.WithTimeout(a.bootContext(), 5*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, serveURL(conn.base, "/runtime-states"), nil)
	if err != nil {
		cancel()
		a.markRemoteRuntimeSyncFailed(conn.targets, true)
		return err
	}
	resp, err := conn.client.Do(req)
	if err != nil {
		cancel()
		a.markRemoteRuntimeSyncFailed(conn.targets, true)
		return err
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusNotImplemented {
		resp.Body.Close()
		cancel()
		syncer.Mu.Lock()
		syncer.Unsupported[conn.key] = capabilityKey
		syncer.Mu.Unlock()
		_, err := a.RemoteTabStatus(conn.id)
		a.markRemoteRuntimeSyncFailed(conn.targets, err != nil)
		return err
	}
	var payload struct {
		SchemaVersion int `json:"schemaVersion"`
		Sessions      []struct {
			SessionPath string          `json:"sessionPath"`
			State       json.RawMessage `json:"state"`
		} `json:"sessions"`
	}
	err = json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 4<<20)).Decode(&payload)
	resp.Body.Close()
	cancel()
	if err != nil || resp.StatusCode != http.StatusOK || payload.SchemaVersion != 1 || payload.Sessions == nil {
		a.markRemoteRuntimeSyncFailed(conn.targets, true)
		return fmt.Errorf("runtime state synchronization failed")
	}
	states := make(map[string]event.RuntimeStateSnapshot, len(payload.Sessions))
	for _, session := range payload.Sessions {
		state, decodeErr := decodeRemoteRuntimeState(session.State)
		_, duplicate := states[session.SessionPath]
		if decodeErr != nil || session.SessionPath == "" || duplicate {
			a.markRemoteRuntimeSyncFailed(conn.targets, true)
			return fmt.Errorf("invalid runtime state synchronization payload")
		}
		states[session.SessionPath] = state
	}
	a.applyRemoteRuntimeSnapshot(conn, states)
	return nil
}

func (a *App) applyRemoteRuntimeSnapshot(conn remoteRuntimeConnection, states map[string]event.RuntimeStateSnapshot) {
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	for _, target := range conn.targets {
		tab := a.registry.Tabs[target.id]
		if tab == nil || tab.Base != conn.base || tab.Gen != target.gen || tab.Client != target.client || tab.SelectionRevision != target.selection || tab.Routing.RehydratingPath != "" {
			continue
		}
		tab.Runtime.SyncFailed = false
		seen := map[string]bool{}
		for path, state := range states {
			seen[path] = true
			// A failure or malformed frame observed after this GET started
			// requires a fresh request, even when the cached facts are unchanged.
			if tab.RuntimeUnknown[path] != target.unknown[path] {
				continue
			}
			previous := tab.RuntimeStates[path]
			// A GET can establish an epoch only if no newer source update
			// has changed this binding while it was in flight.
			if previous.RuntimeEpoch != state.RuntimeEpoch && previous != target.states[path] {
				continue
			}
			acceptRemoteRuntimeStateLocked(tab, path, state, true)
		}
		if !seen[tab.Routing.CurrentPath] && tab.RuntimeStates[tab.Routing.CurrentPath] == target.states[tab.Routing.CurrentPath] {
			markRemoteRuntimeUnknownLocked(tab, tab.Routing.CurrentPath)
		}
		for path, state := range tab.RuntimeStates {
			if !seen[path] && path != tab.Routing.CurrentPath && state == target.states[path] && tab.RuntimeUnknown[path] == target.unknown[path] {
				delete(tab.RuntimeStates, path)
				delete(tab.RuntimeUnknown, path)
				delete(tab.Routing.Running, path)
			}
		}
	}
}

func (a *App) StopRemoteServer(hostID, workspace string) error {
	op := a.beginRemoteWindowHostOperation(hostID)
	return op.run(func(func() bool) error {
		rt, err := a.remoteRT()
		if err != nil {
			return err
		}
		parked := a.parkRemoteTabsForServer(hostID, workspace, "serve_down", "Remote server stopped.")
		if err := rt.StopServer(hostID, workspace); err != nil {
			for _, tabID := range parked {
				a.registry.EmitRemoteTabState(tabID, "connecting", "")
				procutil.GoRemoteTabSafe(&a.registry.Tasks, "remoteTabServe", func() { a.bootstrapRemoteTab(tabID, hostID, workspace) }, a.panicSink)
			}
			return err
		}
		// Stopping the service also tears down that workspace's loopback
		// tunnel, so close the host's web window only when it is showing this
		// workspace.
		if a.remoteWindowWorkspace(hostID) == workspace {
			a.closeRemoteWindowForHost(hostID)
		}
		return nil
	})
}

// RemoteLastWorkspace returns the last workspace the given host was used with.
func (a *App) RemoteLastWorkspace(hostID string) string {
	return desktopremote.RemoteLastWorkspace(hostID)
}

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

// attachRemoteTabServe starts the event pump before entering the session so
// /new or /resume frames are not missed. The caller's context owns the pump;
// handshake and session entry use a bounded child context.
func (a *App) attachRemoteTabServe(ctx context.Context, tabID, base, token, instanceID string, opts RemoteTabOpenOptions) (bool, error) {
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	client, err := newServeHTTPClient(base)
	if err != nil {
		return false, err
	}
	if err := serveHandshake(callCtx, client, base, token); err != nil {
		log.Printf("[remote] attachRemoteTabServe: handshake FAILED tab=%s base=%q err=%v", tabID, base, err)
		return false, err
	}
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	a.registry.Mu.Unlock()
	if tab == nil {
		return false, fmt.Errorf("remote tab %q closed during bootstrap", tabID)
	}
	tab.SessionMu.Lock()
	defer tab.SessionMu.Unlock()

	// Resolve every non-new target before opening the all-session pump. A
	// detached controller may replay pending prompts as soon as /resume starts;
	// publishing its route first keeps those frames on the foreground surface.
	focusOnly := !opts.NewSession && strings.TrimSpace(opts.SessionName) == "" && strings.TrimSpace(opts.SessionPath) == ""
	var target serveSessionEntry
	if !opts.NewSession {
		target, err = preflightRemoteSessionTarget(callCtx, client, base, opts)
		if err != nil {
			return false, err
		}
	}

	pumpCtx, gen, attachPathRevision, err := a.installRemoteTabAttachPump(ctx, tabID, tab, client, base, token, target.Path, !opts.NewSession)
	if err != nil {
		return false, err
	}

	opened := make(chan error, 1)
	procutil.GoRemoteTabSafe(&a.registry.Tasks, "remoteTabPump", func() { a.remoteTabPump(pumpCtx, tabID, gen, opened) }, a.panicSink)
	select {
	case err = <-opened:
		if err != nil {
			a.registry.RetireRemoteTabGeneration(tabID, gen)
			return false, err
		}
	case <-callCtx.Done():
		a.registry.RetireRemoteTabGeneration(tabID, gen)
		return false, callCtx.Err()
	}
	entered := true
	if !focusOnly {
		enterOpts := opts
		if !opts.NewSession {
			enterOpts.SessionName, enterOpts.SessionPath, enterOpts.SessionTitle = target.Name, target.Path, target.Title
		}
		target, err = enterRemoteSessionTarget(callCtx, client, base, enterOpts)
		entered = err == nil
	}
	if err != nil {
		// A busy serve refuses session transitions with 409 but retains its
		// usable current session. Keep the attach so pending work remains visible.
		if remoteSessionTransitionBusy(err) {
			log.Printf("[remote] attachRemoteTabServe: enterRemoteSession BUSY (attached to current session) tab=%s err=%v", tabID, err)
			entered = false
			target, _ = serveCurrentSession(callCtx, client, base)
		} else if remoteSessionTakenOver(err) {
			// A local runtime on the serve host owns the session. Pin the tab to
			// the requested session as a read-only spectator: the mirror's frames
			// route here, /history and /status serve the file-backed view, and
			// the take-back banner drives /reclaim. No serve-frontend transition
			// ran, but the tab must stay attached to render the mirror.
			log.Printf("[remote] attachRemoteTabServe: enterRemoteSession TAKEN OVER (read-only spectator) tab=%s session=%q err=%v", tabID, target.Path, err)
			entered = false
			if strings.TrimSpace(target.Path) == "" {
				current, _ := serveCurrentSession(callCtx, client, base)
				target = current
			}
			target.TakenOver = true
		} else {
			log.Printf("[remote] attachRemoteTabServe: enterRemoteSession FAILED tab=%s err=%v", tabID, err)
			a.registry.RetireRemoteTabGeneration(tabID, gen)
			return false, err
		}
	}
	if !a.commitRemoteTabAttachResponse(tabID, tab, gen, attachPathRevision, target, opts.NewSession) {
		entered = false
	}
	if !a.waitRemoteTabStreamStable(callCtx, tabID, gen) {
		return false, fmt.Errorf("remote tab %q event stream closed during session attach", tabID)
	}
	a.registry.Mu.Lock()
	if current := a.registry.Tabs[tabID]; current == tab && current.Gen == gen {
		current.Session.InstanceID = instanceID
	}
	a.registry.Mu.Unlock()
	// A 200 response is only the stream-open barrier. The stream can still die
	// while /new or /resume is in flight; publish readiness only if its pump has
	// not already moved this same generation into reconnecting/error.
	if !a.markRemoteTabAttached(tabID, gen) {
		return false, fmt.Errorf("remote tab %q event stream closed during session attach", tabID)
	}
	return entered, nil
}

// markRemoteTabSpectatorIfLocalOwned reconciles ownership when a mid-view
// status/notice needs an authoritative probe, or when an older Serve omitted
// the synchronous ownership header used by attach and resume responses.
func (a *App) markRemoteTabSpectatorIfLocalOwned(ctx context.Context, tabID string, client *http.Client, base string, gen uint64) {
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	path := ""
	selectionRevision := uint64(0)
	if tab != nil && tab.Gen == gen {
		path = strings.TrimSpace(tab.Routing.CurrentPath)
		selectionRevision = tab.SelectionRevision
	}
	a.registry.Mu.Unlock()
	if path == "" {
		return
	}
	probeCtx, probeCancel := context.WithTimeout(ctx, 15*time.Second)
	view, probeErr := takeoverOwnership(probeCtx, client, base, path)
	probeCancel()
	// A transport failure says nothing about ownership. Preserve the current
	// spectator pin and let the next status/notice probe retry instead of
	// briefly reopening input against an ownership state we could not prove.
	if probeErr != nil {
		return
	}
	// "external" = a mirrored local writer; "other" = a local runtime holds
	// the lease without a registered mirror (adopter absent). Serve mounts
	// both as read-only spectator surfaces, so the banner and the take-back
	// button must appear for either — otherwise the tab unlocks its composer
	// against a transcript it cannot write.
	locallyOwned := takeoverViewLocallyOwned(view)
	a.registry.Mu.Lock()
	current := a.registry.Tabs[tabID]
	if current != tab || current == nil || current.Gen != gen || current.Client != client ||
		current.SelectionRevision != selectionRevision ||
		agent.CanonicalSessionPath(current.Routing.CurrentPath) != agent.CanonicalSessionPath(path) {
		a.registry.Mu.Unlock()
		return
	}
	if !locallyOwned {
		// The probed session is not locally owned (e.g. a fresh /new or a
		// free session). Clear any stale spectator pin left over from the
		// previous session so the banner and read-only composer go away.
		current.Session.TakenOver = false
		a.registry.Mu.Unlock()
		return
	}
	current.Session.TakenOver = true
	a.registry.Mu.Unlock()
	// No remote-tab:updated emit: the async probe racing with hydration
	// causes the frontend to re-render mid-fetch, appearing as a retry
	// loop. The periodic /status poll (recordRemoteTabSessionStatus)
	// naturally picks up takenOver and emits a meta update.
	slog.Info("desktop: remote tab switched to spectator on local-owned session",
		"tab", tabID, "session", path, "holder", view.Holder)
}

// probeSpectatorAfterNotice re-probes spectator state when Serve broadcasts a
// takeover or reclaim notice for a session. The entry-time probe cannot see
// mid-view transitions, so without this the banner and the composer lock
// drift from the real ownership until the next session switch.
func (a *App) probeSpectatorAfterNotice(tabID string, gen uint64, client *http.Client, base, framePath string) {
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	viewing := tab != nil && tab.Gen == gen && tab.Routing.CurrentPath != "" &&
		agent.CanonicalSessionPath(tab.Routing.CurrentPath) == agent.CanonicalSessionPath(framePath)
	a.registry.Mu.Unlock()
	if !viewing {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	a.markRemoteTabSpectatorIfLocalOwned(ctx, tabID, client, base, gen)
}

// clearRemoteTabSpectator drops the read-only spectator pin when the route it
// was pinned to lost the publication fence (or after reclaim lands the
// foreground on the session).
func (a *App) clearRemoteTabSpectator(tabID string, gen uint64) {
	a.registry.Mu.Lock()
	current := a.registry.Tabs[tabID]
	// gen 0 means "any generation" — used by failure cleanups where the
	// caller doesn't track the exact generation.
	if current == nil || (gen != 0 && current.Gen != gen) {
		a.registry.Mu.Unlock()
		return
	}
	if !current.Session.TakenOver {
		a.registry.Mu.Unlock()
		return
	}
	current.Session.TakenOver = false
	a.registry.Mu.Unlock()
	// No emit: let the /status poll propagate the change.
}

// commitRemoteTabAttachResponse applies an attach response only while it still
// owns the foreground route. A session_changed frame for a newer adoption is
// authoritative even when the older /new or /resume response arrives later.
func (a *App) commitRemoteTabAttachResponse(tabID string, tab *remoteTab, gen, requestPathRevision uint64, target serveSessionEntry, reset bool) bool {
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	current := a.registry.Tabs[tabID]
	if current != tab || current.Gen != gen {
		return false
	}
	target.Path = strings.TrimSpace(target.Path)
	if current.Routing.PathRevision != requestPathRevision && current.Routing.CurrentPath != target.Path {
		return false
	}
	alreadyAdopted := current.Routing.PathRevision != requestPathRevision
	if !alreadyAdopted {
		commitRemoteTabAttachRoute(current, target.Path, reset)
	}
	current.Session.TakenOver = target.TakenOver
	if name := strings.TrimSpace(target.Name); name != "" {
		current.Session.Name = name
	}
	if title := strings.TrimSpace(target.Title); title != "" {
		current.TopicTitle = title
	}
	if current.Routing.Running == nil {
		current.Routing.Running = map[string]bool{}
	}
	return true
}

func (a *App) waitRemoteTabStreamStable(ctx context.Context, tabID string, gen uint64) bool {
	timer := time.NewTimer(remoteTabStreamOpenStability)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return a.remoteTabGenerationCurrent(tabID, gen)
	}
}

func (a *App) markRemoteTabAttached(tabID string, gen uint64) bool {
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	tab := a.registry.Tabs[tabID]
	if tab == nil || tab.Gen != gen || tab.State != "connecting" {
		return false
	}
	tab.AttachedGen = gen
	return true
}

func (a *App) publishRemoteTabAttachedReady(tabID string, gen uint64) bool {
	tab := a.registry.LockRemoteTabPublication(tabID)
	if tab == nil {
		return false
	}
	a.registry.Mu.Lock()
	if a.registry.Tabs[tabID] != tab || tab.Gen != gen || tab.AttachedGen != gen || tab.State != "connecting" {
		a.registry.Mu.Unlock()
		tab.RouteEventMu.Unlock()
		return false
	}
	tab.AttachedGen = 0
	tab.State = "ready"
	tab.Err = ""
	a.registry.Mu.Unlock()
	a.emitRemoteEvent(fmt.Sprintf("remote-tab:%s:state", tabID), RemoteTabStateView{State: "ready"})
	tab.RouteEventMu.Unlock()
	a.applyPendingRemoteTabOpenSelection(tabID)
	return true
}

func (a *App) remoteTabGenerationCurrent(tabID string, gen uint64) bool {
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	tab := a.registry.Tabs[tabID]
	return tab != nil && tab.Gen == gen
}

// remoteTabPump forwards Serve events for one tab generation. Cancellation,
// stream death, or a generation mismatch retires the pump.
func (a *App) remoteTabPump(ctx context.Context, tabID string, gen uint64, opened chan<- error) {
	signalOpened := func(err error) {
		if opened == nil {
			return
		}
		select {
		case opened <- err:
		default:
		}
		opened = nil
	}
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	var client *http.Client
	var base string
	if tab != nil && tab.Gen == gen {
		client, base = tab.Client, tab.Base
	}
	a.registry.Mu.Unlock()
	if client == nil || base == "" {
		if opened != nil {
			opened <- fmt.Errorf("remote tab %q event stream was retired before opening", tabID)
		}
		return
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, serveURL(base, "/events?all=1"), nil)
	if err != nil {
		signalOpened(err)
		a.registry.EmitRemoteTabStateForGeneration(tabID, gen, "error", err.Error())
		return
	}
	req.Header.Set("Accept", "text/event-stream")
	resp, err := client.Do(req)
	if err != nil {
		signalOpened(err)
		if ctx.Err() == nil {
			log.Printf("[remote] remoteTabPump: /events DO-FAILED tab=%s err=%v", tabID, err)
			a.registry.EmitRemoteTabStateForGeneration(tabID, gen, "error", err.Error())
		}
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		err = fmt.Errorf("serve /events: status %d", resp.StatusCode)
		signalOpened(err)
		log.Printf("[remote] remoteTabPump: /events BAD-STATUS tab=%s status=%d", tabID, resp.StatusCode)
		a.registry.EmitRemoteTabStateForGeneration(tabID, gen, "error", err.Error())
		return
	}
	signalOpened(nil)
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64<<10), serveEventMaxBytes)
	for scanner.Scan() {
		line := scanner.Text()
		line = strings.TrimRight(line, "\r\n")
		if !strings.HasPrefix(line, "data:") {
			continue // ": ping" keepalives and other SSE fields
		}
		frame := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if frame == "" {
			continue
		}
		if !a.remoteTabGenerationCurrent(tabID, gen) {
			return
		}
		kind, framePath, current, reset := probeRemoteTabFrame(frame)
		if kind == "runtime_state" {
			a.acceptRemoteRuntimeFrame(tabID, gen, framePath, json.RawMessage(frame))
			continue
		}
		// A takeover notice for the session this tab is viewing flips the
		// spectator pin live: the entry-time probe only runs when the tab
		// enters a session, so a mid-view takeover (or its reversal) would
		// otherwise leave the banner and the composer locked to stale state.
		if kind == "notice" && framePath != "" &&
			(strings.Contains(frame, event.NoticeCodeSessionTakenOver) ||
				strings.Contains(frame, event.NoticeCodeSessionReclaimed)) {
			procutil.GoRemoteTabSafe(&a.registry.Tasks, "remoteTabTakeoverNoticeProbe", func() {
				a.probeSpectatorAfterNotice(tabID, gen, client, base, framePath)
			}, a.panicSink)
		}
		if !a.routeRemoteTabWireFrame(tabID, gen, framePath, kind, current, reset) {
			continue
		}
		if a.bufferRemoteTabResumeFrame(tabID, gen, framePath, kind, json.RawMessage(frame)) {
			continue
		}
		a.publishRemoteTabFrame(tabID, gen, framePath, kind, json.RawMessage(frame))
	}
	if err := scanner.Err(); err != nil {
		log.Printf("[remote] remoteTabPump: READ-EXIT tab=%s gen=%d err=%v ctxErr=%v", tabID, gen, err, ctx.Err())
	}
	// Only the current generation reacts to an unexpected stream death.
	// Reattach now; the host status hook also retries on connection recovery.
	if ctx.Err() == nil {
		if startRetry := a.registry.ReconnectRemoteTabGeneration(tabID, gen); startRetry {
			log.Printf("[remote] remoteTabPump: DIED tab=%s gen=%d — reattaching", tabID, gen)
			procutil.GoRemoteTabSafe(&a.registry.Tasks, "remoteTabReattach", func() { a.reattachRemoteTab(tabID) }, a.panicSink)
		}
	}
}

func (a *App) completeRemoteTabTurn(tabID string, gen uint64) {
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	if tab == nil || tab.Gen != gen {
		a.registry.Mu.Unlock()
		return
	}
	tab.Runtime.Revision++
	tab.PendingEvents = nil
	tab.Runtime.Running = false
	tab.Runtime.TurnStartedAt = 0
	tab.Runtime.PendingPrompt = false
	tab.Runtime.CancelRequested = false
	tab.Runtime.Cancellable = tab.Runtime.BackgroundJobs > 0
	// A completed turn makes the fresh session non-blank even when the
	// best-effort /sessions title lookup fails. New Topic must never reuse
	// a conversation that already has a completed turn.
	tab.Session.Reset = false
	meta := remoteTabMetaLocked(tab)
	a.registry.Mu.Unlock()
	a.emitRemoteEvent("remote-tab:updated", meta)
}

func (a *App) recordRemoteTabTurnStarted(tabID string, gen uint64, frame json.RawMessage) {
	var payload struct {
		TurnStartedAt int64 `json:"turnStartedAt"`
	}
	_ = json.Unmarshal(frame, &payload)
	if payload.TurnStartedAt <= 0 {
		payload.TurnStartedAt = time.Now().UnixMilli()
	}
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	if tab == nil || tab.Gen != gen {
		a.registry.Mu.Unlock()
		return
	}
	tab.Runtime.Revision++
	tab.Runtime.Running = true
	tab.Runtime.TurnStartedAt = payload.TurnStartedAt
	tab.Runtime.PendingPrompt = false
	tab.Runtime.CancelRequested = false
	tab.Runtime.Cancellable = true
	meta := remoteTabMetaLocked(tab)
	a.registry.Mu.Unlock()
	a.emitRemoteEvent("remote-tab:updated", meta)
}

func (a *App) cacheRemotePendingEvent(tabID string, gen uint64, kind string, frame json.RawMessage) {
	key := remotePendingEventKey(kind, frame)
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	if tab == nil || tab.Gen != gen {
		a.registry.Mu.Unlock()
		return
	}
	tab.Runtime.Revision++
	if tab.PendingEvents == nil {
		tab.PendingEvents = make(map[string]json.RawMessage)
	}
	tab.PendingEvents[key] = append(json.RawMessage(nil), frame...)
	tab.Runtime.PendingPrompt = true
	tab.Runtime.Cancellable = true
	meta := remoteTabMetaLocked(tab)
	a.registry.Mu.Unlock()
	a.emitRemoteEvent("remote-tab:updated", meta)
}

func (a *App) clearRemotePendingEvent(tabID, kind, callID string) {
	a.registry.Mu.Lock()
	var meta TabMeta
	changed := false
	if tab := a.registry.Tabs[tabID]; tab != nil {
		tab.Runtime.Revision++
		delete(tab.PendingEvents, kind+":"+strings.TrimSpace(callID))
		pending := len(tab.PendingEvents) > 0
		changed = tab.Runtime.PendingPrompt != pending
		tab.Runtime.PendingPrompt = pending
		meta = remoteTabMetaLocked(tab)
	}
	a.registry.Mu.Unlock()
	if changed {
		a.emitRemoteEvent("remote-tab:updated", meta)
	}
}

// expireRemotePendingPromptEvent drops the cached ask/approval panel frame a
// prompt_closed signal names (任务536). The prompt is gone backend-side, so a
// reconnecting remote tab must not replay a dead panel whose submissions are
// refused with "prompt is not pending". The frame carries promptKind ("ask" |
// "approval" | ...) and the prompt id in promptId/itemId; an unparsable frame
// clears nothing (fail-safe: a stale cache is the pre-536 behavior).
func (a *App) expireRemotePendingPromptEvent(tabID string, gen uint64, frame json.RawMessage) {
	var probe struct {
		PromptKind string `json:"promptKind"`
		PromptID   string `json:"promptId"`
		ItemID     string `json:"itemId"`
	}
	_ = json.Unmarshal(frame, &probe)
	id := strings.TrimSpace(probe.PromptID)
	if id == "" {
		id = strings.TrimSpace(probe.ItemID)
	}
	if id == "" {
		return
	}
	switch strings.TrimSpace(probe.PromptKind) {
	case "ask":
		a.clearRemotePendingEvent(tabID, "ask_request", id)
	case "approval", "plan", "recovery":
		a.clearRemotePendingEvent(tabID, "approval_request", id)
	}
}

// remoteTabCommandClient resolves a tabID to its live serve client. A tab
// that has not finished bootstrap, is reconnecting, or has failed is an
// error, not a silent no-op.
func (a *App) remoteTabCommandClient(tabID string) (*http.Client, string, error) {
	client, base, _, err := a.remoteTabCommandTarget(tabID)
	return client, base, err
}

func (a *App) remoteTabCommandTarget(tabID string) (*http.Client, string, string, error) {
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	var client *http.Client
	var base, expectedPath string
	usable := tab != nil && tab.Client != nil && tab.State == "ready"
	if usable {
		client, base = tab.Client, tab.Base
		expectedPath = tab.Routing.CurrentPath
	}
	a.registry.Mu.Unlock()
	if !usable {
		return nil, "", "", fmt.Errorf("remote tab %q is not connected", tabID)
	}
	return client, base, expectedPath, nil
}

// remoteTabAdmissionCurrent reports whether the tab still runs the generation
// a run-admission decision (model-settings revision or legacy skip) was made
// for. Generation 0 marks an ungated decision; any other replaced generation
// must be re-admitted so a reconnect's newer Serve never receives an unfenced
// request that was approved against the retired connection.
func (a *App) remoteTabAdmissionCurrent(tabID string, generation uint64) bool {
	if generation == 0 {
		return true
	}
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	tab := a.registry.Tabs[tabID]
	return tab != nil && tab.Gen == generation
}

func (a *App) isRemoteTab(tabID string) bool {
	if strings.TrimSpace(tabID) == "" {
		return false
	}
	if a.registry == nil { // 读守卫（E2-W1 测试兼容）：无 Registry=无 remote tab
		return false
	}
	a.registry.Mu.Lock()
	_, ok := a.registry.Tabs[tabID]
	a.registry.Mu.Unlock()
	return ok
}

// remoteTabRefFor returns the host+workspace ref when tabID belongs to a
// remote tab; view builders use it to mark remote-shaped metas.
func (a *App) remoteTabRefFor(tabID string) (RemoteTabRef, bool) {
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	if tab := a.registry.Tabs[tabID]; tab != nil {
		return tab.Ref, true
	}
	return RemoteTabRef{}, false
}

func (a *App) remoteTabCurrentModel(tabID string) (string, bool) {
	if !a.isRemoteTab(tabID) {
		return "", false
	}
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	cur := ""
	if tab != nil {
		cur = tab.Model
	}
	a.registry.Mu.Unlock()
	return cur, true
}

// ReclaimRemoteTabSession takes a mirrored session back from the local
// runtime that took it over. Serve long-polls until the local writer yields,
// so this call can outlast a normal command timeout.
func (a *App) ReclaimRemoteTabSession(tabID string) error {
	client, base, expectedPath, err := a.remoteTabCommandTarget(tabID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(expectedPath) == "" {
		return fmt.Errorf("remote tab %q has no active session", tabID)
	}
	a.registry.Mu.Lock()
	observedTab := a.registry.Tabs[tabID]
	observedGen, observedRuntimeRevision, observedSelectionRevision := uint64(0), uint64(0), uint64(0)
	if observedTab != nil {
		observedGen = observedTab.Gen
		observedRuntimeRevision = observedTab.Runtime.Revision
		observedSelectionRevision = observedTab.SelectionRevision
	}
	a.registry.Mu.Unlock()
	stillCurrent := func(tab *remoteTab) bool {
		return tab != nil && tab == observedTab && tab.Client == client && tab.Gen == observedGen &&
			tab.Runtime.Revision == observedRuntimeRevision && tab.SelectionRevision == observedSelectionRevision &&
			agent.CanonicalSessionPath(tab.Routing.CurrentPath) == agent.CanonicalSessionPath(expectedPath)
	}
	reconcileOwnership := func() { a.reconcileRemoteTabReclaimOwnership(tabID, client, base, expectedPath, stillCurrent) }
	// Short timeout: the serve caps un-mirrored reclaims at 10s and mirrored
	// ones use the writer's cooperative heartbeat (seconds, not minutes). A
	// long client-side timeout only hangs the UI button.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	body, _ := json.Marshal(map[string]any{
		"sessionPath": expectedPath,
		"mode":        "wait",
		"timeoutMs":   15000,
	})
	resp, err := serveDo(ctx, client, http.MethodPost, serveURL(base, "/reclaim"), body)
	if err != nil {
		reconcileOwnership()
		return fmt.Errorf("reclaim session: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusNoContent {
		errMsg := strings.TrimSpace(string(respBody))
		// A failed reclaim is not proof that ownership changed. Keep the
		// spectator pin until a fenced ownership probe proves this exact tab,
		// route, runtime, and selection generation is no longer locally owned.
		// This covers generation conflicts and transient 5xx responses without
		// reopening input against an ambiguous writer.
		reconcileOwnership()
		return fmt.Errorf("reclaim session: %s", errMsg)
	}
	// Reclaim succeeded: Serve now owns the session again. Clear the spectator
	// pin immediately so the composer un-locks without waiting for the next
	// status poll to observe takenOver=false.
	a.registry.Mu.Lock()
	if tab := a.registry.Tabs[tabID]; stillCurrent(tab) {
		tab.Session.TakenOver = false
		meta := remoteTabMetaLocked(tab)
		a.registry.Mu.Unlock()
		a.emitRemoteEvent("remote-tab:updated", meta)
	} else {
		a.registry.Mu.Unlock()
	}
	procutil.GoRemoteTabSafe(&a.registry.Tasks, "reclaimStatusRefresh", func() { _, _ = a.RemoteTabStatus(tabID) }, a.panicSink)
	return nil
}

func (a *App) SubmitRemoteTab(tabID, text string) error {
	for {
		revision, admittedGen, err := a.ensureRemoteModelSettings(tabID)
		if err != nil {
			return err
		}
		client, base, expectedPath, err := a.remoteTabCommandTarget(tabID)
		if err != nil {
			return err
		}
		if !a.remoteTabAdmissionCurrent(tabID, admittedGen) {
			continue
		}
		ctx, cancel := desktopremote.CommandContext(a.bootContext())
		body, _ := json.Marshal(map[string]string{"input": text})
		err = servePostForSession(ctx, client, serveURL(base, "/submit"), body, expectedPath, revision)
		cancel()
		return err
	}
}

func (a *App) CancelRemoteTab(tabID string) error {
	client, base, expectedPath, err := a.remoteTabCommandTarget(tabID)
	if err != nil {
		return err
	}
	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	return servePostForSession(ctx, client, serveURL(base, "/cancel"), nil, expectedPath)
}

// ApproveRemoteTab answers a tool-approval request. Serve takes
// {id, allow, session, persist}; preserve the same once/session/persistent
// scopes exposed by the local approval surface.
func (a *App) ApproveRemoteTab(tabID, callID, decision string) error {
	client, base, expectedPath, err := a.remoteTabCommandTarget(tabID)
	if err != nil {
		return err
	}
	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	decision = strings.ToLower(strings.TrimSpace(decision))
	allow, session, persist := false, false, false
	switch decision {
	case "allow", "once":
		allow = true
	case "session":
		allow, session = true, true
	case "persist", "persistent", "project":
		allow, session, persist = true, true, true
	case "deny":
	default:
		return fmt.Errorf("invalid remote approval decision %q", decision)
	}
	body, _ := json.Marshal(map[string]any{"id": callID, "allow": allow, "session": session, "persist": persist})
	if err := servePostForSession(ctx, client, serveURL(base, "/approve"), body, expectedPath); err != nil {
		return err
	}
	a.clearRemotePendingEvent(tabID, "approval_request", callID)
	return nil
}

// ResolveRemoteTabPlanDecision preserves the three distinct exit_plan_mode
// outcomes that the generic approval boolean cannot represent. Revision text
// travels in the same Serve request so the controller can durably stage it
// before resolving the approval; a tunnel failure can no longer split the
// decision from the requested revision.
func (a *App) ResolveRemoteTabPlanDecision(tabID, callID, action, feedback string) error {
	client, base, expectedPath, err := a.remoteTabCommandTarget(tabID)
	if err != nil {
		return err
	}
	action = strings.ToLower(strings.TrimSpace(action))
	switch action {
	case "start_execution", "revise_plan", "exit_plan":
	default:
		return fmt.Errorf("invalid remote plan decision %q", action)
	}
	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	body, _ := json.Marshal(map[string]string{"id": callID, "action": action, "feedback": strings.TrimSpace(feedback)})
	if err := servePostForSession(ctx, client, serveURL(base, "/plan-decision"), body, expectedPath); err != nil {
		return err
	}
	a.clearRemotePendingEvent(tabID, "approval_request", callID)
	return nil
}

// AnswerRemoteTab preserves the batch ask id at the top level and sends every
// question's own id/selections in the Serve AskAnswer wire shape.
func (a *App) AnswerRemoteTab(tabID, callID string, answers []RemoteAskAnswer) error {
	client, base, expectedPath, err := a.remoteTabCommandTarget(tabID)
	if err != nil {
		return err
	}
	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	body, _ := json.Marshal(map[string]any{
		"id":      callID,
		"answers": answers,
	})
	if err := servePostForSession(ctx, client, serveURL(base, "/answer"), body, expectedPath); err != nil {
		return err
	}
	a.clearRemotePendingEvent(tabID, "ask_request", callID)
	return nil
}

func (a *App) SubmitRemoteTabExtensionForm(tabID, pluginID, surfaceID string, values map[string]any) error {
	if err := a.remoteTabPost(tabID, "/extension-form", map[string]any{
		"pluginId": pluginID, "surfaceId": surfaceID, "values": values,
	}); err != nil {
		return err
	}
	a.registry.ClearRemotePendingExtensionForm(tabID, pluginID, surfaceID)
	return nil
}

// RewindRemoteTab rewinds to a checkpoint. Serve identifies checkpoints by
// TURN index and takes {turn, scope}; the checkpointID string is that turn.
func (a *App) RewindRemoteTab(tabID, checkpointID, scope string) error {
	client, base, expectedPath, err := a.remoteTabCommandTarget(tabID)
	if err != nil {
		return err
	}
	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	turn, convErr := strconv.Atoi(strings.TrimSpace(checkpointID))
	if convErr != nil {
		return fmt.Errorf("invalid checkpoint id %q: want the turn index", checkpointID)
	}
	scope = strings.TrimSpace(scope)
	switch scope {
	case "code", "conversation", "both":
	default:
		return fmt.Errorf("invalid rewind scope %q", scope)
	}
	body, _ := json.Marshal(map[string]any{"turn": turn, "scope": scope})
	return servePostForSession(ctx, client, serveURL(base, "/rewind"), body, expectedPath)
}

func (a *App) SetRemoteTabToolApprovalMode(tabID, mode string) error {
	client, base, expectedPath, err := a.remoteTabCommandTarget(tabID)
	if err != nil {
		return err
	}
	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	body, _ := json.Marshal(map[string]string{"mode": mode})
	return servePostForSession(ctx, client, serveURL(base, "/tool-approval-mode"), body, expectedPath)
}

func (a *App) SetRemoteTabComposerProfile(tabID, collaborationMode, toolApprovalMode, goal string) ([]string, error) {
	client, base, expectedPath, err := a.remoteTabCommandTarget(tabID)
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(map[string]any{
		"collaborationMode": collaborationMode,
		"toolApprovalMode":  toolApprovalMode,
		"goal":              goal,
	})
	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	resp, err := serveDoForSession(ctx, client, http.MethodPost, serveURL(base, "/composer-profile"), body, expectedPath)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if message := strings.TrimSpace(string(data)); message != "" {
			return nil, fmt.Errorf("%s: status %d: %s", serveURL(base, "/composer-profile"), resp.StatusCode, message)
		}
		return nil, fmt.Errorf("%s: status %d", serveURL(base, "/composer-profile"), resp.StatusCode)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return []string{}, nil
	}
	var result struct {
		DrainedApprovalIDs []string `json:"drainedApprovalIDs"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("decode remote composer profile response: %w", err)
	}
	return result.DrainedApprovalIDs, nil
}

func (a *App) SetRemoteTabGoal(tabID, goal string) error {
	client, base, expectedPath, err := a.remoteTabCommandTarget(tabID)
	if err != nil {
		return err
	}
	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	body, _ := json.Marshal(map[string]string{"goal": goal})
	return servePostForSession(ctx, client, serveURL(base, "/goal"), body, expectedPath)
}

func (a *App) SetRemoteTabQualityFloor(tabID, floor string) error {
	return a.remoteTabPost(tabID, "/quality-floor", map[string]any{"floor": floor})
}

func (a *App) RenameRemoteProjectSession(hostID, workspace, name, title string) error {
	if err := setRemoteSessionTitleOverride(hostID, workspace, name, title); err != nil {
		return err
	}

	a.registry.Mu.Lock()
	var live *remoteTab
	var liveID string
	var client *http.Client
	var base string
	for _, tab := range a.registry.Tabs {
		if tab.Ref.HostID == hostID && tab.Ref.Workspace == workspace && tab.Client != nil {
			live = tab
			liveID = tab.Id
			client = tab.Client
			base = tab.Base
			break
		}
	}
	a.registry.Mu.Unlock()
	if live == nil {
		return nil
	}
	if strings.TrimSpace(name) == "" {
		next := strings.TrimSpace(title)
		if next == "" {
			next = a.localizedDefaultTopicTitle()
		}
		a.registry.Mu.Lock()
		current := a.registry.Tabs[liveID]
		if current != live || current.Client != client || !current.Session.Reset {
			a.registry.Mu.Unlock()
			return nil
		}
		changed := current.TopicTitle != next
		current.TopicTitle = next
		meta := remoteTabMetaLocked(current)
		a.registry.Mu.Unlock()
		if changed {
			a.emitRemoteEvent("remote-tab:updated", meta)
			a.saveTabsFromRemote()
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	entries, err := serveSessions(ctx, client, base)
	if err != nil {
		return nil
	}
	for _, entry := range entries {
		if !entry.Current || entry.Name != name {
			continue
		}
		next := strings.TrimSpace(title)
		if next == "" {
			next = strings.TrimSpace(entry.Title)
		}
		if next == "" {
			next = remoteWorkspaceName(workspace)
		}
		a.registry.Mu.Lock()
		current := a.registry.Tabs[liveID]
		if current != live || current.Client != client {
			a.registry.Mu.Unlock()
			return nil
		}
		changed := current.TopicTitle != next
		if changed {
			current.TopicTitle = next
		}
		meta := remoteTabMetaLocked(current)
		a.registry.Mu.Unlock()
		if changed {
			a.emitRemoteEvent("remote-tab:updated", meta)
			a.saveTabsFromRemote()
		}
		return nil
	}
	return nil
}

func (a *App) resumeRemoteTabSession(tabID, name string) {
	a.resumeRemoteTabSessionPath(tabID, name, "", "")
}

func (a *App) resumeRemoteTabSessionPath(tabID, name, sessionPath, sessionTitle string) {
	a.resumeRemoteTabSessionPathForSelection(tabID, name, sessionPath, sessionTitle, 0)
}

func (a *App) resumeRemoteTabSessionPathForSelection(tabID, name, sessionPath, sessionTitle string, selectionRevision uint64) bool {
	return a.resumeRemoteTabSessionPathForOpenSelection(tabID, name, sessionPath, sessionTitle, selectionRevision, nil)
}

func (a *App) resumeRemoteTabSessionPathForOpenSelection(tabID, name, sessionPath, sessionTitle string, selectionRevision uint64, previous *remoteTabOpenSelection) bool {
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	a.registry.Mu.Unlock()
	if tab == nil {
		return true
	}
	tab.SessionMu.Lock()
	defer tab.SessionMu.Unlock()
	a.registry.Mu.Lock()
	if a.registry.Tabs[tabID] != tab || (selectionRevision != 0 && tab.SelectionRevision != selectionRevision) {
		a.registry.Mu.Unlock()
		return true
	}
	if tab.Client == nil || tab.State != "ready" {
		if tab.State == "connecting" || tab.State == "reconnecting" {
			// Always defer the selection while connecting: the first click
			// after a fresh desktop start has selectionRevision 0, which
			// previously fell through to "return false" — the user's click
			// was silently dropped because the SSH tunnel wasn't ready yet.
			requeueRemoteTabOpenSelectionLocked(tab, &remoteTabPendingOpenSelection{
				Name: strings.TrimSpace(name), Path: strings.TrimSpace(sessionPath), Title: strings.TrimSpace(sessionTitle),
				Revision: selectionRevision, Deferred: true, IdentityCommitted: true, Previous: previous,
			})
			a.registry.Mu.Unlock()
			return true
		}
		a.registry.Mu.Unlock()
		return false
	}
	consumeQueuedRemoteTabOpenSelectionLocked(tab, selectionRevision)
	client, base, gen := tab.Client, tab.Base, tab.Gen
	failureRoute := remoteTabProvisionalResume{
		targetPath: tab.Routing.CurrentPath, pathRevision: tab.Routing.PathRevision,
		selectionRevision: tab.SelectionRevision, previousSelection: previous,
	}
	a.registry.Mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var target serveSessionEntry
	if sessionPath != "" {
		target = serveSessionEntry{Name: strings.TrimSpace(name), Path: strings.TrimSpace(sessionPath), Title: strings.TrimSpace(sessionTitle)}
	} else {
		entries, err := serveSessions(ctx, client, base)
		if err != nil {
			return a.completeRemoteTabResumeFailure(tabID, tab, client, gen, failureRoute, fmt.Sprintf("Could not open remote session %q: %v", name, err))
		}
		for _, entry := range entries {
			if entry.Name == name {
				target = entry
				break
			}
		}
	}
	if target.Path != "" {
		body, _ := json.Marshal(map[string]string{"path": target.Path})
		// /resume may reattach a controller already producing frames. Route them
		// before the request returns so the all-session pump does not discard its
		// handoff output or prompt replay as background work.
		route := a.beginRemoteTabProvisionalResume(tabID, tab, client, gen, target.Path)
		route.previousSelection = previous
		mountedPath, err := servePostSessionPath(ctx, client, serveURL(base, "/resume"), body)
		if err != nil {
			var statusErr *serveHTTPStatusError
			if errors.As(err, &statusErr) {
				message := err.Error()
				if remoteSessionTransitionBusy(err) {
					message = "Finish the current turn before switching sessions."
				}
				return a.completeRemoteTabResumeFailure(tabID, tab, client, gen, route, message)
			}
			// A transport failure is ambiguous: Serve may have committed the
			// resume before the tunnel lost its response. Query its current route
			// before deciding whether to commit or restore local state.
			reconcileCtx, reconcileCancel := context.WithTimeout(context.Background(), 3*time.Second)
			current, reconcileErr := serveCurrentSession(reconcileCtx, client, base)
			reconcileCancel()
			if reconcileErr != nil || current.Path == "" {
				// Do not publish either transcript from an unconfirmed generation.
				// A fresh attach resolves Serve's current session before ready.
				if startRetry := a.registry.ReconnectRemoteTabGeneration(tabID, gen); startRetry {
					procutil.GoRemoteTabSafe(&a.registry.Tasks, "remoteTabResumeReattach", func() { a.reattachRemoteTab(tabID) }, a.panicSink)
				}
				return true
			}
			if current.Path != target.Path {
				return a.reconcileRemoteTabRejectedResume(tabID, tab, client, gen, route, current, err)
			}
			if target.Name == "" {
				target.Name = current.Name
			}
			if target.Title == "" {
				target.Title = current.Title
			}
			target.Running = target.Running || current.Running
			target.TakenOver = current.TakenOver
		} else {
			target.TakenOver = strings.TrimSpace(mountedPath) != ""
		}
		title := strings.TrimSpace(target.Title)
		if title == "" {
			title = name
		}
		if !a.commitAndPublishRemoteTabResume(tabID, tab, client, gen, route, target, title) {
			// A newer route won the publication fence; never restore the older
			// selection over it. The spectator pin was for the losing route —
			// drop it so the winning session renders as foreground.
			a.clearRemoteTabSpectator(tabID, gen)
			return true
		}
		procutil.GoRemoteTabSafe(&a.registry.Tasks, "remoteTabResumeStatus", func() { _, _ = a.RemoteTabStatus(tabID) }, a.panicSink)
		return true
	}
	return a.completeRemoteTabResumeFailure(tabID, tab, client, gen, failureRoute, fmt.Sprintf("remote session %q not found", name))
}

func (a *App) SetRemoteSessionPinned(hostID, workspace, name string, pinned bool) error {
	return setRemoteSessionPinned(hostID, workspace, name, pinned)
}

func (a *App) SetRemoteProjectTitle(hostID, workspace, title string) error {
	return editUserConfig(func(c *config.Config) error {
		entry, ok := c.RemoteProject(hostID, workspace)
		if !ok {
			return fmt.Errorf("remote project %s:%s is not pinned", hostID, workspace)
		}
		entry.Title = strings.TrimSpace(title)
		return c.UpsertRemoteProject(entry)
	})
}

func (a *App) DeleteRemoteProjectSession(hostID, workspace, name string) error {
	client, base, done, err := a.serveClientForRef(hostID, workspace)
	if err != nil {
		return err
	}
	defer done()
	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	body, _ := json.Marshal(map[string]string{"name": name})
	return servePost(ctx, client, serveURL(base, "/delete-session"), body)
}

func (a *App) remoteTabPost(tabID, path string, body map[string]any) error {
	gated := path == "/goal/resume" || path == "/compact" || path == "/summarize"
	for {
		revision, admittedGen := "", uint64(0)
		if gated {
			var err error
			revision, admittedGen, err = a.ensureRemoteModelSettings(tabID)
			if err != nil {
				return err
			}
		}
		client, base, expectedPath, err := a.remoteTabCommandTarget(tabID)
		if err != nil {
			return err
		}
		if !a.remoteTabAdmissionCurrent(tabID, admittedGen) {
			continue
		}
		ctx, cancel := desktopremote.CommandContext(a.bootContext())
		var payload []byte
		if body != nil {
			payload, _ = json.Marshal(body)
		}
		err = servePostForSession(ctx, client, serveURL(base, path), payload, expectedPath, revision)
		cancel()
		return err
	}
}

func (a *App) remoteTabGet(tabID, path string) (json.RawMessage, error) {
	client, base, err := a.remoteTabCommandClient(tabID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	return serveGet(ctx, client, serveURL(base, path))
}

func (a *App) SetRemoteTabModel(tabID, ref string) error {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil
	}
	a.remoteTabModelMu.Lock()
	defer a.remoteTabModelMu.Unlock()
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	if tab == nil {
		a.registry.Mu.Unlock()
		return fmt.Errorf("remote tab %q is not connected", tabID)
	}
	hostID := tab.Ref.HostID
	workspace := tab.Ref.Workspace
	currentModel := tab.Model
	expectedPath := tab.Routing.CurrentPath
	expectedGen := tab.Gen
	client, base := tab.Client, tab.Base
	usable := client != nil && tab.State == "ready"
	a.registry.Mu.Unlock()
	localProxy := a.remoteTabLocalProxy(tabID)

	next := ref
	if localProxy {
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		if strings.TrimSpace(currentModel) == "" {
			currentModel = strings.TrimSpace(cfg.DefaultModel)
		}
		entry, ok := cfg.ResolveModel(ref)
		if !ok {
			return fmt.Errorf("unknown model %q", ref)
		}
		if !modelProviderAccessAllowed(cfg.Desktop.ProviderAccess, entry.Name) {
			return fmt.Errorf("model %q is not available", ref)
		}
		canonical := entry.Name + "/" + entry.Model
		if _, err := resolveProxyProvider(cfg, canonical); err != nil {
			return err
		}
		if !usable {
			return fmt.Errorf("remote tab %q is not connected", tabID)
		}
		rt, err := a.remoteRT()
		if err != nil {
			return err
		}
		ctx, cancel := desktopremote.CommandContext(a.bootContext())
		defer cancel()
		if err := rt.SwitchCredentialProxyModel(ctx, hostID, workspace, currentModel, canonical, expectedPath); err != nil {
			return err
		}
		next = canonical
	} else {
		if !usable {
			return fmt.Errorf("remote tab %q is not connected", tabID)
		}
		payload, _ := json.Marshal(map[string]any{"ref": ref})
		ctx, cancel := desktopremote.CommandContext(a.bootContext())
		defer cancel()
		if err := servePostForSession(ctx, client, serveURL(base, "/model"), payload, expectedPath); err != nil {
			return err
		}
	}

	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	a.registry.Mu.Lock()
	current := a.registry.Tabs[tabID]
	if current != tab || current.Client != client || current.Gen != expectedGen {
		a.registry.Mu.Unlock()
		return fmt.Errorf("remote tab %q closed while switching model", tabID)
	}
	if current.Routing.CurrentPath != expectedPath {
		// The fenced request changed the session that was visible when it began,
		// but another client has since promoted a newer foreground route. Do not
		// label that newer session with the older session's model response.
		a.registry.Mu.Unlock()
		return nil
	}
	current.Model = next
	current.ModelSeq = remoteTabModelSeq.Add(1)
	meta := remoteTabMetaLocked(current)
	a.registry.Mu.Unlock()
	a.saveTabsFromRemote()
	a.emitRemoteEvent("remote-tab:updated", meta)
	return nil
}

func (a *App) remoteTabLocalProxy(tabID string) bool {
	hostID, ok := a.remoteTabHostID(tabID)
	if !ok {
		return false
	}
	cfg, err := config.Load()
	if err != nil {
		return false
	}
	host, ok := cfg.RemoteHost(hostID)
	return ok && host.CredentialProxyEnabled()
}

func (a *App) remoteTabHostID(tabID string) (string, bool) {
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	if tab := a.registry.Tabs[tabID]; tab != nil {
		return tab.Ref.HostID, true
	}
	return "", false
}

func (a *App) remoteServeModelsForTab(tabID, current string) ([]ModelInfo, error) {
	raw, err := a.remoteTabGet(tabID, "/models")
	if err != nil {
		return nil, err
	}
	var payload struct {
		Models []struct {
			Ref      string `json:"ref"`
			Provider string `json:"provider"`
			Model    string `json:"model"`
			Active   bool   `json:"active"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	cur := strings.TrimSpace(current)
	out := make([]ModelInfo, 0, len(payload.Models))
	for _, entry := range payload.Models {
		ref := strings.TrimSpace(entry.Ref)
		if ref == "" {
			continue
		}
		out = append(out, ModelInfo{Ref: ref, Provider: entry.Provider, Model: entry.Model, Current: ref == cur || entry.Active})
	}
	return out, nil
}

func (a *App) SetRemoteTabEffort(tabID, level string) error {
	return a.remoteTabPost(tabID, "/effort", map[string]any{"level": level})
}

func (a *App) PauseRemoteTabGoal(tabID string) error {
	return a.remoteTabPost(tabID, "/goal/pause", nil)
}

func (a *App) ResumeRemoteTabGoal(tabID string) error {
	return a.remoteTabPost(tabID, "/goal/resume", nil)
}

func (a *App) CancelRemoteTabJobs(tabID string, jobIDs []string) error {
	return a.remoteTabPost(tabID, "/jobs/cancel", map[string]any{"ids": jobIDs})
}

func (a *App) SteerRemoteTab(tabID, input string) error {
	input = strings.TrimSpace(input)
	if input == "" {
		return fmt.Errorf("guidance is required")
	}
	return a.remoteTabPost(tabID, "/inbox/items", map[string]any{"input": input, "intent": "steer"})
}

func (a *App) CompactRemoteTab(tabID, instructions string) error {
	return a.remoteTabPost(tabID, "/compact", map[string]any{"instructions": strings.TrimSpace(instructions)})
}

func (a *App) ReplayRemoteTabPrompts(tabID string) (json.RawMessage, error) {
	return a.remoteTabGet(tabID, "/pending-prompts")
}

func (a *App) ForkRemoteTab(tabID string, turn int, name string) error {
	return a.remoteTabPost(tabID, "/fork", map[string]any{"turn": turn, "name": name})
}

func (a *App) SummarizeRemoteTab(tabID string, turn int, mode string) error {
	return a.remoteTabPost(tabID, "/summarize", map[string]any{"turn": turn, "mode": mode})
}

func (a *App) refreshRemoteTabTitle(tabID string) {
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	if tab == nil || tab.Client == nil {
		a.registry.Mu.Unlock()
		return
	}
	client, base, gen, expectedPath := tab.Client, tab.Base, tab.Gen, tab.Routing.CurrentPath
	refreshPath := expectedPath
	if refreshPath == "" {
		// An unsaved blank session has no path until its first turn materializes.
		// NUL cannot occur in a real path, so it safely keys that in-flight lookup.
		refreshPath = "\x00"
	}
	if tab.TitleRefresh.Path == refreshPath {
		a.registry.Mu.Unlock()
		return
	}
	tab.TitleRefresh.Seq++
	refreshSeq := tab.TitleRefresh.Seq
	tab.TitleRefresh.Path = refreshPath
	a.registry.Mu.Unlock()
	defer func() {
		a.registry.Mu.Lock()
		if current := a.registry.Tabs[tabID]; current == tab && current.TitleRefresh.Seq == refreshSeq {
			current.TitleRefresh.Path = ""
		}
		a.registry.Mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	entries, err := serveSessions(ctx, client, base)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.Current || expectedPath != "" && strings.TrimSpace(entry.Path) != strings.TrimSpace(expectedPath) {
			continue
		}
		entry.Name = strings.TrimSpace(entry.Name)
		entry.Path = strings.TrimSpace(entry.Path)
		if !a.adoptRemoteTabTitleListing(tabID, tab, client, gen, expectedPath, entry) {
			return
		}

		override, migrateErr := migrateRemoteSessionTitleOverride(tab.Ref.HostID, tab.Ref.Workspace, entry.Name)
		if migrateErr != nil || override == "" {
			override = remoteSessionTitleOverride(tab.Ref.HostID, tab.Ref.Workspace, entry.Name)
		}
		if override != "" {
			a.applyRemoteTabTitleOverride(tabID, tab, client, gen, entry, override)
		}
		return
	}
}

func (a *App) adoptRemoteTabTitleListing(tabID string, tab *remoteTab, client *http.Client, gen uint64, expectedPath string, entry serveSessionEntry) bool {
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	a.registry.Mu.Lock()
	current := a.registry.Tabs[tabID]
	if current != tab || current.Client != client || current.Gen != gen || current.Routing.CurrentPath != expectedPath {
		a.registry.Mu.Unlock()
		return false
	}
	// Linearize the durable identity before migrating the synthetic blank's
	// preferences. Preference I/O runs later without either application lock.
	title := strings.TrimSpace(entry.Title)
	changed := title != "" && current.TopicTitle != title
	identityChanged := current.Session.Name != entry.Name || current.Session.Path != entry.Path || current.Session.Reset || current.Session.NewSession
	if changed {
		current.TopicTitle = title
	}
	current.Session.Reset = false
	current.Session.NewSession = false
	current.Session.Name = entry.Name
	current.Session.Path = entry.Path
	if current.Routing.CurrentPath != entry.Path {
		current.Routing.CurrentPath = entry.Path
		current.Routing.PathRevision++
		current.Routing.Revision++
	}
	meta := remoteTabMetaLocked(current)
	a.registry.Mu.Unlock()
	if changed || identityChanged {
		a.emitRemoteEvent("remote-tab:updated", meta)
		a.saveTabsFromRemote()
	}
	return true
}

func (a *App) applyRemoteTabTitleOverride(tabID string, tab *remoteTab, client *http.Client, gen uint64, entry serveSessionEntry, override string) {
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	a.registry.Mu.Lock()
	current := a.registry.Tabs[tabID]
	if current != tab || current.Client != client || current.Gen != gen ||
		current.Session.Name != entry.Name || current.Session.Path != entry.Path ||
		current.Routing.CurrentPath != entry.Path {
		a.registry.Mu.Unlock()
		return
	}
	changed := current.TopicTitle != override
	if changed {
		current.TopicTitle = override
	}
	meta := remoteTabMetaLocked(current)
	a.registry.Mu.Unlock()
	if changed {
		a.emitRemoteEvent("remote-tab:updated", meta)
		a.saveTabsFromRemote()
	}
}

func (a *App) resetRemoteTabSession(tabID string) error {
	return a.rotateRemoteTabSession(tabID, "/new")
}

// ClearRemoteTabSession clears the active remote transcript through Serve's
// dedicated session-rotation endpoint. It intentionally bypasses /submit so
// the frontend does not create an optimistic conversational turn for /clear.
func (a *App) ClearRemoteTabSession(tabID string) error {
	return a.rotateRemoteTabSession(tabID, "/clear")
}

func (a *App) rotateRemoteTabSession(tabID, path string) error {
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	if tab == nil {
		a.registry.Mu.Unlock()
		return fmt.Errorf("remote tab %q is not connected", tabID)
	}
	a.registry.Mu.Unlock()
	tab.SessionMu.Lock()
	defer tab.SessionMu.Unlock()
	a.registry.Mu.Lock()
	if a.registry.Tabs[tabID] != tab {
		a.registry.Mu.Unlock()
		return fmt.Errorf("remote tab %q closed while starting a new session", tabID)
	}
	if tab.Client == nil {
		if path != "/new" {
			a.registry.Mu.Unlock()
			return fmt.Errorf("remote tab %q is not connected", tabID)
		}
		tab.Session.NewSession = true
		tab.Session.Name = ""
		tab.Session.Path = ""
		if tab.Routing.CurrentPath != "" {
			tab.Routing.CurrentPath = ""
			tab.Routing.PathRevision++
		}
		tab.Routing.Revision++
		a.registry.Mu.Unlock()
		return nil
	}
	client, base := tab.Client, tab.Base
	requestPath := tab.Routing.CurrentPath
	requestPathRevision := tab.Routing.PathRevision
	a.registry.Mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	rotatedPath, err := servePostSessionPathForSession(ctx, client, serveURL(base, path), nil, requestPath)
	if err != nil {
		// Session rotation can be rejected while the current remote turn is active.
		// That does not invalidate the attached session or its event pump, so
		// return an action error while leaving the tab ready and observable.
		return err
	}
	target := serveSessionEntry{Path: rotatedPath, Current: true}
	title := a.localizedDefaultTopicTitle()
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	a.registry.Mu.Lock()
	if a.registry.Tabs[tabID] != tab || tab.Client != client {
		a.registry.Mu.Unlock()
		return fmt.Errorf("remote tab %q changed while starting a new session", tabID)
	}
	if tab.Routing.PathRevision != requestPathRevision || tab.Routing.CurrentPath != requestPath {
		alreadyAdopted := tab.Routing.CurrentPath == target.Path
		a.registry.Mu.Unlock()
		if alreadyAdopted {
			a.saveTabsFromRemote()
		}
		// A session_changed frame won the race. Its foreground identity is newer
		// than this HTTP response, even when a second rotation already moved on.
		return nil
	}
	tab.TopicTitle = title
	tab.Session.Reset = true
	tab.Session.NewSession = true
	tab.Session.Name = target.Name
	tab.Session.Path = target.Path
	tab.Routing.CurrentPath = target.Path
	tab.Routing.PathRevision++
	tab.Routing.Revision++
	tab.PendingEvents = nil
	tab.Runtime.Revision++
	tab.Runtime.Running = false
	tab.Runtime.TurnStartedAt = 0
	tab.Runtime.PendingPrompt = false
	tab.Runtime.BackgroundJobs = 0
	tab.Runtime.CancelRequested = false
	tab.Runtime.Cancellable = false
	meta := remoteTabMetaLocked(tab)
	a.registry.Mu.Unlock()
	a.emitRemoteEvent("remote-tab:updated", meta)
	a.saveTabsFromRemote()
	a.registry.EmitRemoteTabStateLocked(tab, "ready", "")
	return nil
}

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

// applyPendingRemoteTabOpenSelection commits only the newest deferred intent
// once the shell reaches ready, then uses the normal transition path.
func (a *App) applyPendingRemoteTabOpenSelection(tabID string) {
	a.tabSelectionMu.Lock()
	defer a.tabSelectionMu.Unlock()
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	a.registry.Mu.Unlock()
	if tab == nil {
		return
	}
	tab.RouteEventMu.Lock()
	a.registry.Mu.Lock()
	current := a.registry.Tabs[tabID]
	if current != tab || current.State != "ready" || current.PendingSelection == nil || !current.PendingSelection.Deferred {
		a.registry.Mu.Unlock()
		tab.RouteEventMu.Unlock()
		return
	}
	selection := current.PendingSelection
	current.PendingSelection = nil
	if selection.Revision == 0 {
		current.SelectionRevision++
		selection.Revision = current.SelectionRevision
	} else if current.SelectionRevision != selection.Revision {
		a.registry.Mu.Unlock()
		tab.RouteEventMu.Unlock()
		return
	}
	if selection.NewSession {
		// Recheck the authoritative state at application time. The tab may have
		// earned content while the shell was reconnecting, so reuseBlank from
		// registration is only a snapshot and cannot discard this newer intent.
		reuseCurrentBlank := current.Session.Reset
		a.registry.Mu.Unlock()
		tab.RouteEventMu.Unlock()
		if reuseCurrentBlank {
			return
		}
		if err := a.resetRemoteTabSession(tabID); err != nil {
			a.registry.EmitRemoteTabState(tabID, "ready", err.Error())
		}
		return
	}
	previous := selection.Previous
	identityChanged := !selection.IdentityCommitted
	if previous == nil {
		previous = &remoteTabOpenSelection{
			Session: current.Session, TopicTitle: current.TopicTitle,
			CurrentPath: current.Routing.CurrentPath,
			Pending:     cloneRemotePendingEvents(current.PendingEvents), Runtime: current.Runtime,
			Revision: selection.Revision,
		}
	}
	if identityChanged {
		current.Session.NewSession = false
		current.Session.Name = selection.Name
		current.Session.Path = selection.Path
		if selection.Title != "" {
			current.TopicTitle = selection.Title
		}
		if selection.Path != "" {
			commitRemoteTabAttachRoute(current, selection.Path, false)
		}
	}
	selection.Deferred = false
	selection.IdentityCommitted = true
	selection.Previous = previous
	current.PendingSelection = selection
	current.Err = ""
	meta := remoteTabMetaLocked(current)
	a.registry.Mu.Unlock()
	tab.RouteEventMu.Unlock()

	if identityChanged {
		a.emitRemoteEvent("remote-tab:updated", meta)
		a.saveTabsFromRemote()
	}
	a.resumeRemoteTabOpenAsync(tabID, selection.Name, selection.Path, selection.Title, previous)
}

func (a *App) resumeRemoteTabOpenAsync(tabID, name, sessionPath, sessionTitle string, selection *remoteTabOpenSelection) {
	revision := uint64(0)
	if selection != nil {
		if selection.Revision == 0 {
			a.registry.Mu.Lock()
			if current := a.registry.Tabs[tabID]; current != nil {
				selection.Revision = current.SelectionRevision
			}
			a.registry.Mu.Unlock()
		}
		revision = selection.Revision
	}
	procutil.GoRemoteTabSafe(&a.registry.Tasks, "remoteTabResume", func() {
		a.registry.Mu.Lock()
		tab := a.registry.Tabs[tabID]
		a.registry.Mu.Unlock()
		if tab == nil {
			return
		}
		func() {
			tab.SelectionMu.Lock()
			defer tab.SelectionMu.Unlock()
			a.resumeRemoteTabSessionPathForOpenSelection(tabID, name, sessionPath, sessionTitle, revision, selection)
		}()
		a.applyPendingRemoteTabOpenSelection(tabID)
	}, a.panicSink)
}

// saveTabsFromRemote snapshots local state before joining it with the remote
// registry. Callers must not hold remoteTabMu.
func (a *App) saveTabsFromRemote() {
	a.mu.Lock()
	dir, entries, activeID, version := a.saveTabsCollectLocked()
	a.mu.Unlock()
	a.saveTabsWrite(dir, entries, activeID, version)
}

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

// reconcileRemoteTabReclaimOwnership keeps an ambiguous reclaim response from
// changing input authority. Only a successful, generation-fenced ownership
// probe may update the spectator pin.
func (a *App) reconcileRemoteTabReclaimOwnership(
	tabID string,
	client *http.Client,
	base, expectedPath string,
	stillCurrent func(*remoteTab) bool,
) {
	procutil.GoRemoteTabSafe(&a.registry.Tasks, "reclaimOwnershipProbe", func() {
		probeCtx, probeCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer probeCancel()
		view, err := takeoverOwnership(probeCtx, client, base, expectedPath)
		if err != nil {
			return
		}
		locallyOwned := takeoverViewLocallyOwned(view)
		a.registry.Mu.Lock()
		current := a.registry.Tabs[tabID]
		if !stillCurrent(current) || current.Session.TakenOver == locallyOwned {
			a.registry.Mu.Unlock()
			return
		}
		current.Session.TakenOver = locallyOwned
		meta := remoteTabMetaLocked(current)
		a.registry.Mu.Unlock()
		a.emitRemoteEvent("remote-tab:updated", meta)
	}, a.panicSink)
}

// hasRemoteTabSurface is called while App.Mu protects the local registry.
// The repository lock order is local App.Mu before remoteTabMu.
func (a *App) hasRemoteTabSurface() bool {
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	return len(a.registry.Tabs) > 0
}

func (a *App) remoteTabMetas(localIDs []string) ([]TabMeta, string, []string) {
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	ids := a.orderedRemoteTabIDsLocked()
	metas := make([]TabMeta, 0, len(ids))
	for _, id := range ids {
		if tab := a.registry.Tabs[id]; tab != nil {
			meta := remoteTabMetaLocked(tab)
			meta.Active = id == a.registry.Layout.ActiveID
			metas = append(metas, meta)
		}
	}
	a.registry.Layout.StripOrder = reconcileTabStripOrder(a.registry.Layout.StripOrder, localIDs, ids)
	return metas, a.registry.Layout.ActiveID, append([]string(nil), a.registry.Layout.StripOrder...)
}

// orderedRemoteTabIDsLocked returns the remote strip order with self-repair:
// registry keys missing from the order append in sorted order (mirrors
// orderedTabIDsLocked for the local side). Caller holds remoteTabMu.
func (a *App) orderedRemoteTabIDsLocked() []string {
	seen := make(map[string]bool, len(a.registry.Layout.Order))
	out := make([]string, 0, len(a.registry.Tabs))
	for _, id := range a.registry.Layout.Order {
		if a.registry.Tabs[id] != nil && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	var missing []string
	for id := range a.registry.Tabs {
		if !seen[id] {
			missing = append(missing, id)
		}
	}
	sort.Strings(missing)
	return append(out, missing...)
}

// remoteTabsFileEntries snapshots the persisted remote tab section (entries
// plus strip order plus the active remote id). Called from the tab-file write
// path — lock order tabsSaveMu → remoteTabMu.
func (a *App) remoteTabsFileEntries(localIDs []string) ([]desktopRemoteTabEntry, []string, []string, string) {
	if a.registry == nil { // nil 守卫（E2-W1 测试兼容面）：字面量实例未装配 Registry=无 remote tab 持久化条目（runtime_state.go 同款第四例）
		return nil, nil, nil, ""
	}
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	ids := a.orderedRemoteTabIDsLocked()
	entries := make([]desktopRemoteTabEntry, 0, len(ids))
	for _, id := range ids {
		tab := a.registry.Tabs[id]
		if tab == nil {
			continue
		}
		entries = append(entries, desktopRemoteTabEntry{
			ID:           tab.Id,
			HostID:       tab.Ref.HostID,
			Workspace:    tab.Ref.Workspace,
			TopicTitle:   tab.TopicTitle,
			Model:        tab.Model,
			SessionName:  tab.Session.Name,
			SessionPath:  tab.Session.Path,
			SessionReset: tab.Session.Reset,
		})
	}
	order := append([]string(nil), ids...)
	if len(order) == 0 {
		order = nil
	}
	stripOrder := reconcileTabStripOrder(a.registry.Layout.StripOrder, localIDs, ids)
	if len(entries) == 0 {
		stripOrder = nil
	}
	a.registry.Layout.StripOrder = append([]string(nil), stripOrder...)
	return entries, order, stripOrder, a.registry.Layout.ActiveID
}

// CloseRemoteTab tears down one remote tab: the SSE pump stops and the
// registry entry goes away. The remote serve and the SSH connection stay
// untouched — other tabs on the same host keep running.
func (a *App) CloseRemoteTab(tabID string) error {
	protectLastSurface := a.singleSurfaceLayoutEnabled()
	if protectLastSurface {
		a.singleSurfaceMu.Lock()
		defer a.singleSurfaceMu.Unlock()
	}
	return a.closeRemoteTabRegistration(tabID, !protectLastSurface)
}

// removeRemoteTabsForHost drops surfaces whose connection identity was
// deleted. If that removes the final visible surface, create a local blank in
// the same single-surface transaction so workbench/creation layouts never
// retain an uncloseable orphan or become surface-less.
func (a *App) removeRemoteTabsForHost(hostID string) error {
	protectLastSurface := a.singleSurfaceLayoutEnabled()
	if protectLastSurface {
		a.singleSurfaceMu.Lock()
		defer a.singleSurfaceMu.Unlock()
	}

	a.registry.Mu.Lock()
	ids := make([]string, 0, len(a.registry.Tabs))
	for id, tab := range a.registry.Tabs {
		if tab != nil && tab.Ref.HostID == hostID {
			ids = append(ids, id)
		}
	}
	a.registry.Mu.Unlock()
	if len(ids) == 0 {
		return nil
	}
	for _, id := range ids {
		if err := a.closeRemoteTabRegistration(id, true); err != nil {
			return err
		}
	}

	a.mu.RLock()
	localCount := len(a.tabs)
	a.mu.RUnlock()
	a.registry.Mu.Lock()
	remoteCount := len(a.registry.Tabs)
	a.registry.Mu.Unlock()
	if localCount+remoteCount > 0 {
		return nil
	}
	_, err := a.ensureBlankTab("global", "")
	return err
}

// closeRemoteTabRegistration performs the registry mutation. Callers that
// already hold singleSurfaceMu use allowEmpty only to roll back a tab whose
// open transaction failed before it became a usable surface.
func (a *App) closeRemoteTabRegistration(tabID string, allowEmpty bool) error {
	publicationTab := a.registry.LockRemoteTabPublication(tabID)
	if publicationTab != nil {
		defer publicationTab.RouteEventMu.Unlock()
	}
	if !allowEmpty {
		a.mu.RLock()
		localCount := len(a.tabs)
		a.registry.Mu.Lock()
		if localCount == 0 && len(a.registry.Tabs) == 1 && a.registry.Tabs[tabID] != nil {
			a.registry.Mu.Unlock()
			a.mu.RUnlock()
			return fmt.Errorf("cannot close the last tab")
		}
		a.mu.RUnlock()
	} else {
		a.registry.Mu.Lock()
	}
	tab := a.registry.Tabs[tabID]
	if tab != publicationTab {
		a.registry.Mu.Unlock()
		return nil
	}
	closingActive := a.registry.Layout.ActiveID == tabID
	nextLocalID := ""
	closingIndex := -1
	for i, id := range a.registry.Layout.StripOrder {
		if id == tabID {
			closingIndex = i
			break
		}
	}
	delete(a.registry.Tabs, tabID)
	a.registry.Layout.Order = removeRemoteTabOrderID(a.registry.Layout.Order, tabID)
	if closingActive {
		a.registry.Layout.ActiveID = ""
		remaining := removeRemoteTabOrderID(append([]string(nil), a.registry.Layout.StripOrder...), tabID)
		if len(remaining) > 0 && closingIndex >= 0 {
			nextIndex := closingIndex
			if nextIndex >= len(remaining) {
				nextIndex = len(remaining) - 1
			}
			if nextID := remaining[nextIndex]; a.registry.Tabs[nextID] != nil {
				a.registry.Layout.ActiveID = nextID
			} else {
				nextLocalID = nextID
			}
		}
	}
	var cancel context.CancelFunc
	if tab != nil {
		cancel = tab.Cancel
	}
	a.registry.Mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if closingActive && nextLocalID != "" {
		a.mu.Lock()
		if a.tabs[nextLocalID] != nil {
			a.activeTabID = nextLocalID
		}
		a.mu.Unlock()
	}
	a.saveTabsFromRemote()
	return nil
}

// remoteTabsHostStatus reacts to SSH transitions for every open tab on the
// host: losing the tunnel suspends the pumps, a regained connection
// re-attaches each tab to the still-running remote serve, and a terminal
// failure parks the tabs in error.
func (a *App) remoteTabsHostStatus(hostID, state, errText string) {
	switch state {
	case "connecting", "reconnecting":
		a.suspendRemoteTabPumps(hostID, "reconnecting", "")
	case "connected":
		a.resumeRemoteTabs(hostID)
	case "stopped":
		a.suspendRemoteTabPumps(hostID, "error", errText)
	}
}

func (a *App) remoteTabsForHost(hostID string) []*remoteTab {
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	tabs := make([]*remoteTab, 0, 2)
	for _, tab := range a.registry.Tabs {
		if tab.Ref.HostID == hostID {
			tabs = append(tabs, tab)
		}
	}
	return tabs
}

func (a *App) suspendRemoteTabPumps(hostID, state, errText string) {
	for _, tab := range a.remoteTabsForHost(hostID) {
		tab.RouteEventMu.Lock()
		a.registry.Mu.Lock()
		if a.registry.Tabs[tab.Id] != tab || tab.Ref.HostID != hostID || tab.State == "disconnected" || tab.State == "connecting" && tab.Client == nil {
			a.registry.Mu.Unlock()
			tab.RouteEventMu.Unlock()
			continue
		}
		tab.Gen++
		cancel := tab.Cancel
		tab.Cancel = nil
		tab.State, tab.Err = state, errText
		a.registry.Mu.Unlock()
		if cancel != nil {
			cancel()
		}
		a.emitRemoteEvent(fmt.Sprintf("remote-tab:%s:state", tab.Id), RemoteTabStateView{State: state, Error: errText})
		tab.RouteEventMu.Unlock()
	}
}

// parkRemoteTabsForServer intentionally retires pumps for one managed Serve.
// Cancelling generations before StopServer prevents their EOF path from
// interpreting an explicit stop as an unexpected disconnect and restarting it.
func (a *App) parkRemoteTabsForServer(hostID, workspace, state, errText string) []string {
	affected := make([]string, 0, 2)
	for _, tab := range a.remoteTabsForHost(hostID) {
		tab.RouteEventMu.Lock()
		a.registry.Mu.Lock()
		if a.registry.Tabs[tab.Id] != tab || tab.Ref.HostID != hostID || tab.Ref.Workspace != workspace {
			a.registry.Mu.Unlock()
			tab.RouteEventMu.Unlock()
			continue
		}
		tab.Gen++
		cancel := tab.Cancel
		tab.Cancel, tab.Client = nil, nil
		tab.Base, tab.Token = "", ""
		tab.State, tab.Err = state, errText
		affected = append(affected, tab.Id)
		a.registry.Mu.Unlock()
		if cancel != nil {
			cancel()
		}
		a.emitRemoteEvent(fmt.Sprintf("remote-tab:%s:state", tab.Id), RemoteTabStateView{State: state, Error: errText})
		tab.RouteEventMu.Unlock()
	}
	return affected
}

// resumeRemoteTabs re-attaches every suspended tab of a reconnected host.
// The remote serve kept running through the SSH drop, so re-attachment only
// rebuilds the tunnel client and the event pump; the serve still holds the
// active session, so no session re-entry is needed.
func (a *App) resumeRemoteTabs(hostID string) {
	a.registry.Mu.Lock()
	tabIDs := make([]string, 0, 2)
	for id, tab := range a.registry.Tabs {
		if tab.Ref.HostID == hostID && tab.State == "reconnecting" {
			tabIDs = append(tabIDs, id)
		}
	}
	a.registry.Mu.Unlock()
	for _, tabID := range tabIDs {
		procutil.GoRemoteTabSafe(&a.registry.Tasks, "remoteTabReattach", func() { a.reattachRemoteTab(tabID) }, a.panicSink)
	}
}

// reattachRemoteTab rebuilds one tab's serve client and pump after the host
// connection came back. Transient failures retry while the same tab remains
// reconnecting; exhaustion parks it in user-retryable serve_down.
func (a *App) reattachRemoteTab(tabID string) {
	for attempt := range remoteTabReattachAttempts {
		if a.reattachRemoteTabOnce(tabID) {
			return
		}
		if attempt+1 < remoteTabReattachAttempts {
			time.Sleep(time.Duration(attempt+1) * 150 * time.Millisecond)
		}
	}
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	stillReconnecting := tab != nil && tab.State == "reconnecting"
	a.registry.Mu.Unlock()
	if stillReconnecting {
		a.registry.EmitRemoteTabState(tabID, "serve_down", "Remote session reconnect failed. Retry to restart the server.")
	}
}

func (a *App) reattachRemoteTabOnce(tabID string) bool {
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	if tab == nil || tab.State != "reconnecting" {
		a.registry.Mu.Unlock()
		return true
	}
	a.registry.Mu.Unlock()
	tab.SessionMu.Lock()
	defer tab.SessionMu.Unlock()

	a.registry.Mu.Lock()
	if a.registry.Tabs[tabID] != tab || tab.State != "reconnecting" {
		a.registry.Mu.Unlock()
		return true
	}
	hostID, workspace := tab.Ref.HostID, tab.Ref.Workspace
	previousInstanceID := tab.Session.InstanceID
	sessionName := strings.TrimSpace(tab.Session.Name)
	resetSession := tab.Session.Reset
	a.registry.Mu.Unlock()

	rt, err := a.remoteRT()
	if err != nil {
		return false
	}
	ctx := a.bootContext()
	if ctx == nil {
		ctx = context.Background()
	}
	view, token, err := rt.EnsureServer(ctx, hostID, workspace)
	if err != nil || view.State != "ready" || view.LocalURL == "" {
		// EnsureServer errors can include remote process output, including
		// provider credentials forwarded during bootstrap. Keep reconnect
		// diagnostics structural so secrets can never reach desktop logs.
		log.Printf("[remote] reattachRemoteTab: EnsureServer NOT-READY tab=%s state=%s localURL=%q", tabID, view.State, view.LocalURL)
		return false
	}
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	client, clientErr := newServeHTTPClient(view.LocalURL)
	if clientErr != nil {
		return false
	}
	if err := serveHandshake(callCtx, client, view.LocalURL, token); err != nil {
		log.Printf("[remote] reattachRemoteTab: handshake FAILED tab=%s base=%q err=%v", tabID, view.LocalURL, err)
		return false
	}
	relaunched := previousInstanceID != "" && view.InstanceID != "" && previousInstanceID != view.InstanceID
	if relaunched && !resetSession && sessionName == "" {
		// A replacement Serve starts on a blank controller. Publishing ready in
		// that state would silently detach the tab from its conversation, so fail
		// closed until the user explicitly chooses a session or New Topic.
		log.Printf("[remote] reattachRemoteTab: replacement serve lacks session identity tab=%s", tabID)
		return false
	}

	tab.RouteEventMu.Lock()
	a.registry.Mu.Lock()
	if cur := a.registry.Tabs[tabID]; cur != tab || tab.State != "reconnecting" {
		a.registry.Mu.Unlock()
		tab.RouteEventMu.Unlock()
		return true
	}
	tab.Gen++
	if tab.Cancel != nil {
		tab.Cancel()
	}
	tab.Client = client
	tab.Base = view.LocalURL
	tab.Token = token
	gen := tab.Gen
	pumpCtx, cancelPump := context.WithCancel(ctx)
	tab.Cancel = cancelPump
	a.registry.Mu.Unlock()
	tab.RouteEventMu.Unlock()

	opened := make(chan error, 1)
	procutil.GoRemoteTabSafe(&a.registry.Tasks, "remoteTabPump", func() { a.remoteTabPump(pumpCtx, tabID, gen, opened) }, a.panicSink)
	select {
	case err := <-opened:
		if err != nil {
			a.registry.RetireRemoteTabGeneration(tabID, gen)
			a.registry.EmitRemoteTabState(tabID, "reconnecting", "")
			return false
		}
	case <-callCtx.Done():
		a.registry.RetireRemoteTabGeneration(tabID, gen)
		a.registry.EmitRemoteTabState(tabID, "reconnecting", "")
		return false
	}
	if relaunched {
		opts := RemoteTabOpenOptions{NewSession: resetSession, SessionName: sessionName}
		if err := enterRemoteSession(callCtx, client, view.LocalURL, opts); err != nil {
			log.Printf("[remote] reattachRemoteTab: session re-entry FAILED tab=%s err=%v", tabID, err)
			a.registry.RetireRemoteTabGeneration(tabID, gen)
			a.registry.EmitRemoteTabState(tabID, "reconnecting", "")
			return false
		}
	}
	if !a.waitRemoteTabStreamStable(callCtx, tabID, gen) {
		return false
	}
	a.registry.Mu.Lock()
	if current := a.registry.Tabs[tabID]; current == tab && current.Gen == gen {
		current.Session.InstanceID = view.InstanceID
	}
	a.registry.Mu.Unlock()
	if !a.registry.TransitionRemoteTabState(tabID, gen, "reconnecting", "ready", "") {
		a.registry.RetireRemoteTabGeneration(tabID, gen)
		return false
	}
	procutil.GoRemoteTabSafe(&a.registry.Tasks, "remoteTabDeferredSelection", func() { a.applyPendingRemoteTabOpenSelection(tabID) }, a.panicSink)
	return true
}

// A rejection is one publication transaction: observers of its error must
// already see the restored identity. The route fence also prevents a newer
// selection or authoritative frame from being overwritten by the old failure.
func (a *App) completeRemoteTabResumeFailure(tabID string, tab *remoteTab, client *http.Client, gen uint64, route remoteTabProvisionalResume, message string) bool {
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	a.registry.Mu.Lock()
	current := a.registry.Tabs[tabID]
	if current != tab || current.Client != client || current.Gen != gen || current.State != "ready" ||
		current.SelectionRevision != route.selectionRevision || current.Routing.CurrentPath != route.targetPath ||
		route.active && (current.Routing.RehydratingPath != route.targetPath || current.Routing.PathRevision != route.pathRevision+1) ||
		!route.active && current.Routing.PathRevision != route.pathRevision ||
		route.previousSelection != nil && current.SelectionRevision != route.previousSelection.Revision {
		a.registry.Mu.Unlock()
		return true
	}
	if route.previousSelection != nil {
		restoreRemoteTabOpenSelectionLocked(current, route.previousSelection)
	} else if route.active {
		restoreRemoteTabProvisionalRouteLocked(current, route)
	}
	current.Err = message
	meta := remoteTabMetaLocked(current)
	a.registry.Mu.Unlock()
	if route.previousSelection != nil {
		a.emitRemoteEvent("remote-tab:updated", meta)
		a.saveTabsFromRemote()
	}
	a.emitRemoteEvent(fmt.Sprintf("remote-tab:%s:state", tabID), RemoteTabStateView{State: "ready", Error: message})
	return false
}

func (a *App) beginRemoteTabProvisionalResume(tabID string, tab *remoteTab, client *http.Client, gen uint64, targetPath string) remoteTabProvisionalResume {
	route := remoteTabProvisionalResume{targetPath: strings.TrimSpace(targetPath)}
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	current := a.registry.Tabs[tabID]
	if current != tab || current.Client != client || current.Gen != gen || current.State != "ready" {
		return route
	}
	route.selectionRevision = current.SelectionRevision
	route.previousPath = current.Routing.CurrentPath
	route.pathRevision = current.Routing.PathRevision
	if route.targetPath == route.previousPath {
		return route
	}
	route.previousPending = cloneRemotePendingEvents(current.PendingEvents)
	route.previousRuntime = current.Runtime
	route.active = true
	current.Routing.CurrentPath = route.targetPath
	current.Routing.PathRevision++
	current.Routing.RehydratingPath = route.targetPath
	current.Routing.RehydratingFrames = nil
	current.Routing.Revision++
	resetRemoteTabForegroundRuntimeLocked(current)
	current.Runtime.Running = current.Routing.Running[route.targetPath]
	current.Runtime.Cancellable = current.Runtime.Running
	return route
}

func (a *App) rollbackRemoteTabProvisionalResume(tabID string, tab *remoteTab, client *http.Client, gen uint64, route remoteTabProvisionalResume) bool {
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	current := a.registry.Tabs[tabID]
	if current != tab || current.Client != client || current.Gen != gen || current.State != "ready" ||
		current.SelectionRevision != route.selectionRevision ||
		current.Routing.CurrentPath != route.targetPath {
		return false
	}
	if !route.active {
		// Re-selecting the already current session creates no rehydration epoch.
		// The path revision still proves whether this failed request owns the
		// visible route or a newer adoption has already superseded it.
		return current.Routing.PathRevision == route.pathRevision
	}
	if current.Routing.RehydratingPath != route.targetPath {
		return false
	}
	restoreRemoteTabProvisionalRouteLocked(current, route)
	return true
}

// reconcileRemoteTabRejectedResume installs the route Serve reports after an
// ambiguous transport failure. The common unchanged case restores the exact
// preflight snapshot; an externally changed route drops controller-local state
// and publishes the authoritative identity behind a new ready barrier. It
// commits rejection and any pre-open restoration before publishing its error.
func (a *App) reconcileRemoteTabRejectedResume(tabID string, tab *remoteTab, client *http.Client, gen uint64, route remoteTabProvisionalResume, authoritative serveSessionEntry, resumeErr error) bool {
	authoritative.Path = strings.TrimSpace(authoritative.Path)
	if authoritative.Path == route.previousPath || route.previousSelection != nil && authoritative.Path == route.previousSelection.CurrentPath {
		return a.completeRemoteTabResumeFailure(tabID, tab, client, gen, route, resumeErr.Error())
	}
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	a.registry.Mu.Lock()
	current := a.registry.Tabs[tabID]
	if current != tab || current.Client != client || current.Gen != gen || current.State != "ready" ||
		current.SelectionRevision != route.selectionRevision ||
		current.Routing.CurrentPath != route.targetPath ||
		route.active && current.Routing.RehydratingPath != route.targetPath ||
		!route.active && current.Routing.PathRevision != route.pathRevision {
		a.registry.Mu.Unlock()
		return true
	}
	if !adoptRemoteTabSessionPathLocked(current, authoritative.Path) {
		current.Routing.RehydratingPath = ""
		current.Routing.RehydratingFrames = nil
	}
	current.Session.Name = strings.TrimSpace(authoritative.Name)
	current.Session.Path = authoritative.Path
	current.Session.TakenOver = authoritative.TakenOver
	current.Session.NewSession = false
	current.Session.Reset = false
	current.Runtime.Running = authoritative.Running || current.Routing.Running[authoritative.Path]
	current.Runtime.Cancellable = current.Runtime.Running
	title := strings.TrimSpace(authoritative.Title)
	if title == "" {
		title = strings.TrimSpace(authoritative.Name)
	}
	if title == "" {
		title = remoteWorkspaceName(current.Ref.Workspace)
	}
	current.TopicTitle = title
	meta := remoteTabMetaLocked(current)
	a.registry.Mu.Unlock()
	a.emitRemoteEvent("remote-tab:updated", meta)
	a.saveTabsFromRemote()
	a.registry.TransitionRemoteTabStateLocked(tab, gen, "ready", "ready", resumeErr.Error())
	// The probed third path is Serve-authoritative. The generic open-selection
	// rollback must not replace it with the preflight route.
	return true
}

func (a *App) commitRemoteTabResume(tabID string, tab *remoteTab, client *http.Client, gen uint64, route remoteTabProvisionalResume, target serveSessionEntry, title string) (TabMeta, bool) {
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	current := a.registry.Tabs[tabID]
	if current != tab || current.Client != client || current.Gen != gen || current.State != "ready" ||
		current.Routing.CurrentPath != route.targetPath ||
		route.active && current.Routing.RehydratingPath != route.targetPath ||
		!route.active && current.Routing.PathRevision != route.pathRevision {
		return TabMeta{}, false
	}
	current.TopicTitle = title
	current.Session.Reset = false
	current.Session.NewSession = false
	current.Session.Name = strings.TrimSpace(target.Name)
	current.Session.Path = target.Path
	current.Session.TakenOver = target.TakenOver
	current.Routing.CurrentPath = target.Path
	// Close the provisional routing epoch so a listing that began while
	// /resume was in flight cannot publish its pre-switch snapshot afterward.
	current.Routing.Revision++
	current.Runtime.Revision++
	current.Runtime.Running = current.Runtime.Running || target.Running || current.Routing.Running[target.Path]
	current.Runtime.Cancellable = current.Runtime.Cancellable || current.Runtime.Running
	return remoteTabMetaLocked(current), true
}

// commitAndPublishRemoteTabResume keeps the successful HTTP commit, metadata
// publication, and ready/replay handoff in the same route epoch. Without this
// fence a newer session_changed adoption could publish between those steps and
// then be overwritten by the older resume metadata.
func (a *App) commitAndPublishRemoteTabResume(tabID string, tab *remoteTab, client *http.Client, gen uint64, route remoteTabProvisionalResume, target serveSessionEntry, title string) bool {
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	meta, committed := a.commitRemoteTabResume(tabID, tab, client, gen, route, target, title)
	if !committed {
		return false
	}
	a.emitRemoteEvent("remote-tab:updated", meta)
	a.saveTabsFromRemote()
	// Frames received while /resume was in flight were held behind the
	// provisional route. Rehydrate the committed session before replaying its
	// retained prompts or later live output.
	a.publishRemoteTabResumeReadyLocked(tabID, tab, client, gen, route)
	return true
}

func (a *App) publishRemoteTabResumeReady(tabID string, tab *remoteTab, client *http.Client, gen uint64, route remoteTabProvisionalResume) {
	// Keep the ready barrier and the complete buffered drain in one ordered
	// route-publication epoch. A later session adoption waits until every frame
	// from this snapshot is visible, then publishes its own ready barrier.
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	a.publishRemoteTabResumeReadyLocked(tabID, tab, client, gen, route)
}

// publishRemoteTabResumeReadyLocked publishes while tab.RouteEventMu is held.
func (a *App) publishRemoteTabResumeReadyLocked(tabID string, tab *remoteTab, client *http.Client, gen uint64, route remoteTabProvisionalResume) {
	if !a.registry.TransitionRemoteTabStateLocked(tab, gen, "ready", "ready", "") {
		return
	}
	for {
		a.registry.Mu.Lock()
		current := a.registry.Tabs[tabID]
		if current != tab || current.Client != client || current.Gen != gen || current.Routing.RehydratingPath != route.targetPath {
			a.registry.Mu.Unlock()
			return
		}
		frames := current.Routing.RehydratingFrames
		current.Routing.RehydratingFrames = nil
		if len(frames) == 0 {
			// Clearing the path under the same lock that producers use closes the
			// replay/live race: a later frame either joined this drain or observes
			// the committed live route after every older frame was published.
			current.Routing.RehydratingPath = ""
			a.registry.Mu.Unlock()
			return
		}
		a.registry.Mu.Unlock()
		for _, frame := range frames {
			kind, path, _, _ := probeRemoteTabFrame(string(frame))
			if path != "" && path != route.targetPath {
				return
			}
			if !a.publishRemoteTabFrameForRouteLocked(tabID, tab, tab, client, gen, route.targetPath, true, kind, frame) {
				return
			}
		}
	}
}

func (a *App) bufferRemoteTabResumeFrame(tabID string, gen uint64, sessionPath, kind string, frame json.RawMessage) bool {
	sessionPath = strings.TrimSpace(sessionPath)
	if sessionPath == "" {
		return false
	}
	key := ""
	switch kind {
	case "approval_request", "ask_request":
		key = remotePendingEventKey(kind, frame)
	case "extension_surface":
		if desktopremote.RemotePendingExtensionForm(frame) {
			key = desktopremote.RemotePendingExtensionFormKey
		}
	}
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	tab := a.registry.Tabs[tabID]
	if tab == nil || tab.Gen != gen || tab.Routing.RehydratingPath != sessionPath {
		return false
	}
	if key != "" {
		tab.Runtime.Revision++
		if tab.PendingEvents == nil {
			tab.PendingEvents = make(map[string]json.RawMessage)
		}
		tab.PendingEvents[key] = append(json.RawMessage(nil), frame...)
		tab.Runtime.PendingPrompt = true
		tab.Runtime.Cancellable = true
	}
	// Actionable frames must also cross the same fenced handoff as ordinary
	// output. Snapshot hydration deduplicates prompt IDs against live-buffered
	// events, while this replay closes the window after snapshot capture.
	tab.Routing.RehydratingFrames = append(tab.Routing.RehydratingFrames, append(json.RawMessage(nil), frame...))
	return true
}

// RemoteTabSnapshot merges the serve's GET members in parallel. Only
// /history is required; the optional members degrade to absent on failure.
func (a *App) RemoteTabSnapshot(tabID string) (RemoteTabSnapshot, error) {
	client, base, err := a.remoteTabCommandClient(tabID)
	if err != nil {
		return RemoteTabSnapshot{}, err
	}
	gen := a.remoteTabClientGeneration(tabID, client)
	statusSeq := a.reserveRemoteTabStatusSequence(tabID, client, gen)
	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	var snap RemoteTabSnapshot
	var wg sync.WaitGroup
	var mu sync.Mutex
	var historyErr error
	// A spectator pinned to a taken-over session reads the mirrored file view
	// for history and status; the other members stay on the foreground.
	sessionQuery := ""
	a.registry.Mu.Lock()
	if tab := a.registry.Tabs[tabID]; tab != nil && tab.Session.TakenOver && strings.TrimSpace(tab.Routing.CurrentPath) != "" {
		sessionQuery = "?session=" + url.QueryEscape(tab.Routing.CurrentPath)
	}
	a.registry.Mu.Unlock()
	for path, dst := range map[string]*json.RawMessage{
		"/history":     &snap.History,
		"/context":     &snap.Context,
		"/todos":       &snap.Todos,
		"/checkpoints": &snap.Checkpoints,
		"/models":      &snap.Models,
		"/commands":    &snap.Commands,
		"/status":      &snap.Status,
	} {
		wg.Add(1)
		go func(path string, dst *json.RawMessage) {
			defer wg.Done()
			switch path {
			case "/history", "/status":
				path += sessionQuery
			}
			data, err := serveGet(ctx, client, serveURL(base, path))
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if path == "/history" && historyErr == nil {
					historyErr = err
				}
				return
			}
			*dst = data
		}(path, dst)
	}
	wg.Wait()
	if historyErr != nil {
		return RemoteTabSnapshot{}, historyErr
	}
	if len(snap.History) == 0 {
		return RemoteTabSnapshot{}, fmt.Errorf("remote tab %q: empty history", tabID)
	}
	snap.History = sanitizeRemoteHistory(snap.History)
	if len(snap.Status) > 0 && !a.recordRemoteTabSessionStatus(tabID, client, gen, statusSeq, snap.Status) {
		// Do not hand a status member captured before a newer request/event to
		// the frontend aggregate snapshot; it will fetch /status explicitly.
		snap.Status = nil
	}
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	if tab == nil || tab.Client != client || tab.Gen != gen || tab.State != "ready" {
		a.registry.Mu.Unlock()
		return RemoteTabSnapshot{}, fmt.Errorf("remote tab %q changed while loading snapshot", tabID)
	}
	keys := make([]string, 0, len(tab.PendingEvents))
	for key := range tab.PendingEvents {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		snap.PendingEvents = append(snap.PendingEvents, append(json.RawMessage(nil), tab.PendingEvents[key]...))
	}
	a.registry.Mu.Unlock()
	a.recordRemoteTabModelCatalog(tabID, client, gen, snap.Models)
	return snap, nil
}

// RemoteTabStatus is the small status-only binding used by watchdog and close
// policy polling. It deliberately avoids transferring full history.
func (a *App) RemoteTabStatus(tabID string) (json.RawMessage, error) {
	client, base, err := a.remoteTabCommandClient(tabID)
	if err != nil {
		return nil, err
	}
	gen := a.remoteTabClientGeneration(tabID, client)
	statusSeq := a.reserveRemoteTabStatusSequence(tabID, client, gen)
	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	status, err := serveGet(ctx, client, serveURL(base, a.remoteTabStatusURL(tabID)))
	if err == nil {
		if !a.recordRemoteTabSessionStatus(tabID, client, gen, statusSeq, status) {
			return nil, fmt.Errorf("remote tab %q %w", tabID, errRemoteTabStatusSuperseded)
		}
		a.refreshRemoteModelOwnership(ctx, tabID, client, gen)
	}
	return status, err
}

// remoteTabStatusURL selects the status endpoint for a tab. A spectator
// pinned to a taken-over session asks for that session's mirrored view; the
// serve's foreground belongs to whatever else it runs.
func (a *App) remoteTabStatusURL(tabID string) string {
	path := "/status?runtime=1"
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	if tab != nil && tab.Session.TakenOver && strings.TrimSpace(tab.Routing.CurrentPath) != "" {
		path += "&session=" + url.QueryEscape(tab.Routing.CurrentPath)
	}
	a.registry.Mu.Unlock()
	return path
}

func (a *App) remoteTabClientGeneration(tabID string, client *http.Client) uint64 {
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	if tab := a.registry.Tabs[tabID]; tab != nil && tab.Client == client {
		return tab.Gen
	}
	return 0
}

func (a *App) reserveRemoteTabStatusSequence(tabID string, client *http.Client, gen uint64) uint64 {
	if gen == 0 {
		return 0
	}
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	tab := a.registry.Tabs[tabID]
	if tab == nil || tab.Client != client || tab.Gen != gen {
		return 0
	}
	tab.Runtime.Revision++
	return tab.Runtime.Revision
}

func (a *App) recordRemoteTabSessionStatus(tabID string, client *http.Client, gen, statusSeq uint64, status json.RawMessage) bool {
	var payload remoteTabStatusPayload
	if gen == 0 || statusSeq == 0 {
		return false
	}
	decodeErr := json.Unmarshal(status, &payload)
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	a.registry.Mu.Unlock()
	if tab == nil {
		return false
	}
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	a.registry.Mu.Lock()
	if a.registry.Tabs[tabID] != tab || tab.Client != client || tab.Gen != gen || tab.Runtime.Revision != statusSeq {
		a.registry.Mu.Unlock()
		return false
	}
	if decodeErr != nil {
		markRemoteRuntimeUnknownLocked(tab, tab.Routing.CurrentPath)
		a.registry.Mu.Unlock()
		a.emitRuntimeStateChanged()
		procutil.GoRemoteTabSafe(&a.registry.Tasks, "appstate.RemoteRuntimeSync", func() { _, _ = a.SyncRuntimeState() }, a.panicSink)
		return false
	}
	// Serve still reports the outgoing foreground until an in-flight /resume
	// commits. That status is older than the provisional route and must not roll
	// it back; target SSE frames are already buffering behind its ready barrier.
	if pendingPath := tab.Routing.RehydratingPath; pendingPath != "" && payload.SessionPath != "" && payload.SessionPath != pendingPath {
		a.registry.Mu.Unlock()
		return false
	}
	// A spectator watches the session it explicitly selected; the foreground
	// status of a different session must not re-route its tab.
	if payload.SessionPath != "" && payload.SessionPath != tab.Routing.CurrentPath && tab.Session.TakenOver {
		a.registry.Mu.Unlock()
		return false
	}
	before := remoteTabMetaLocked(tab)
	pathChanged := adoptRemoteTabSessionPathLocked(tab, payload.SessionPath)
	if pathChanged {
		tab.TopicTitle = remoteWorkspaceName(tab.Ref.Workspace)
	}
	applyRemoteTabStatusPayload(tab, payload)
	after := remoteTabMetaLocked(tab)
	readyBarrier := remoteTabReadyBarrier(tab, pathChanged)
	a.registry.Mu.Unlock()
	if before.SessionPath != after.SessionPath || before.TopicID != after.TopicID ||
		before.Running != after.Running || before.TurnStartedAt != after.TurnStartedAt ||
		before.PendingPrompt != after.PendingPrompt || before.BackgroundJobs != after.BackgroundJobs ||
		before.CancelRequested != after.CancelRequested || before.Cancellable != after.Cancellable ||
		before.TakenOver != after.TakenOver {
		a.emitRemoteEvent("remote-tab:updated", after)
	}
	if readyBarrier {
		a.emitRemoteEvent(fmt.Sprintf("remote-tab:%s:state", tabID), RemoteTabStateView{State: "ready"})
	}
	if pathChanged {
		procutil.GoRemoteTabSafe(&a.registry.Tasks, "remoteTabStatusTitle", func() { a.refreshRemoteTabTitle(tabID) }, a.panicSink)
	}
	a.emitRuntimeStateChanged()
	return true
}

func (a *App) recordRemoteTabModelCatalog(tabID string, client *http.Client, gen uint64, models json.RawMessage) {
	if gen == 0 || a.remoteTabLocalProxy(tabID) {
		return
	}
	var payload struct {
		Current string `json:"current"`
		Models  []struct {
			Ref    string `json:"ref"`
			Active bool   `json:"active"`
		} `json:"models"`
	}
	if json.Unmarshal(models, &payload) != nil {
		return
	}
	current := strings.TrimSpace(payload.Current)
	if current == "" {
		for _, entry := range payload.Models {
			if entry.Active {
				current = strings.TrimSpace(entry.Ref)
				break
			}
		}
	}
	if current == "" {
		return
	}
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	if tab == nil || tab.Client != client || tab.Gen != gen || tab.Model == current {
		a.registry.Mu.Unlock()
		return
	}
	tab.Model = current
	tab.ModelSeq = remoteTabModelSeq.Add(1)
	meta := remoteTabMetaLocked(tab)
	a.registry.Mu.Unlock()
	a.emitRemoteEvent("remote-tab:updated", meta)
	a.saveTabsFromRemote()
}

// listTabsWithRemote merges the remote strip entries into a local tab list.
// A highlighted remote tab deactivates every local entry so the strip shows
// exactly one active tab.
func (a *App) listTabsWithRemote(local []TabMeta) []TabMeta {
	localIDs := make([]string, 0, len(local))
	for _, meta := range local {
		localIDs = append(localIDs, meta.ID)
	}
	remote, remoteActive, stripOrder := a.remoteTabMetas(localIDs)
	if remoteActive != "" {
		for i := range local {
			local[i].Active = false
		}
	}
	if len(remote) == 0 {
		return enrichTabMetas(local)
	}
	all := append(enrichTabMetas(local), remote...)
	byID := make(map[string]TabMeta, len(all))
	for _, meta := range all {
		byID[meta.ID] = meta
	}
	out := make([]TabMeta, 0, len(all))
	for _, id := range stripOrder {
		if meta, ok := byID[id]; ok {
			out = append(out, meta)
		}
	}
	return out
}

func (a *App) beginRemoteWindowHostOperation(hostID string) remoteWindowHostOperation {
	return a.remoteWindowLifecycles.begin(remoteWindowHostKey(hostID))
}

// spawnRemoteWindow launches a fresh Reasonix child process for hostKey. Argv
// contains only the ticket name, non-secret host/owner identities, and owner
// PID; the URL and Serve token travel exclusively in the 0600 ticket. When a
// window already exists for this owner and host, the Wails single-instance lock
// routes the ticket to it and this process exits at the gate without showing UI.
func (a *App) spawnRemoteWindow(hostKey string, launch remoteWindowLaunch) error {
	ticket, err := writeRemoteWindowLaunch(launch)
	if err != nil {
		return err
	}
	path, _ := remoteWindowTicketPath(ticket)
	executable, err := os.Executable()
	if err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("locate Reasonix executable: %w", err)
	}
	if !isRemoteWindowOwnerID(a.RemoteWindowOwnerID) {
		_ = os.Remove(path)
		return fmt.Errorf("remote window owner identity is unavailable")
	}
	cmd := proc.VisibleCommand(
		executable,
		remoteWindowTicketArgPrefix+ticket,
		remoteWindowHostArgPrefix+hostKey,
		remoteWindowOwnerArgPrefix+a.RemoteWindowOwnerID,
		remoteWindowParentArgPrefix+strconv.Itoa(os.Getpid()),
	)
	if err := cmd.Start(); err != nil {
		_ = os.Remove(path)
		return fmt.Errorf("start remote Reasonix window: %w", err)
	}
	gen := a.remoteWindows.record(hostKey, cmd.Process)
	// The child (or the existing window it hands off to) normally consumes the
	// ticket immediately. This bounds any leftover token file if every consumer
	// exits before reaching the ticket.
	time.AfterFunc(remoteWindowTicketTTL, func() { _ = os.Remove(path) })
	go func() {
		_ = cmd.Wait()
		a.remoteWindows.clearIf(hostKey, gen, cmd.Process.Pid)
	}()
	return nil
}

// watchRemoteWindowOwner closes a child window when the primary Desktop process
// that owns its SSH tunnel exits. The owner identity also scopes the Wails
// single-instance lock, so a restarted Desktop creates a fresh owned child
// instead of handing a ticket to an unregistered survivor from the old process.
func (a *App) watchRemoteWindowOwner(ctx context.Context) {
	pid := a.RemoteWindowParentPID
	if pid <= 0 {
		return
	}
	procutil.GoSafe("remoteWindowOwner", func() {
		if waitForRemoteWindowOwnerExit(ctx, pid) {
			runtime.Quit(ctx)
		}
	}, a.panicSink)
}

// openRemoteWindowForHost opens (or re-points) the host's web window at rawURL.
// The window open is deliberately the last step: the caller must already have
// a live Serve and loopback tunnel for the target workspace. A failure here is
// delivered to the caller while the Serve stays ready for the target
// workspace; the window can simply be opened again (the Serve is reused) and
// any previous window is left in place until then.
func (a *App) openRemoteWindowForHost(hostID, workspace, rawURL string) error {
	if a.remoteWindows != nil {
		a.remoteWindows.setWorkspace(remoteWindowHostKey(hostID), workspace)
	}
	launch := remoteWindowLaunch{
		URL:     rawURL,
		Title:   remoteWindowTitle(hostID),
		HostKey: remoteWindowHostKey(hostID),
	}
	if a.remoteWindowOpener != nil {
		return a.remoteWindowOpener(launch)
	}
	return a.spawnRemoteWindow(launch.HostKey, launch)
}

// remoteWindowWorkspace reports which workspace the host's web window is
// currently showing ("" when no window or pre-tracking open).
func (a *App) remoteWindowWorkspace(hostID string) string {
	if a.remoteWindows == nil {
		return ""
	}
	return a.remoteWindows.workspaceFor(remoteWindowHostKey(hostID))
}

// closeRemoteWindowForHost terminates the host's web window. Called on explicit
// disconnect, stop-server, host removal, and deterministic SSH failure.
func (a *App) closeRemoteWindowForHost(hostID string) {
	if a.remoteWindows == nil {
		return
	}
	a.remoteWindows.close(remoteWindowHostKey(hostID))
}

func (a *App) hasRemoteWindow(hostID string) bool {
	if a.remoteWindows == nil {
		return false
	}
	return a.remoteWindows.has(remoteWindowHostKey(hostID))
}

func (a *App) closeAllRemoteWindows() {
	if a.remoteWindows == nil {
		return
	}
	a.remoteWindows.closeAll()
}

// remoteWindowAssetMiddleware replaces the primary frontend with a blank dark
// shell while the web window boots, so the child (which exposes no Wails
// bindings) never loads the local app. The shell then navigates to the Serve
// URL. The main process passes this middleware through untouched.
func (a *App) remoteWindowAssetMiddleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if a.RemoteWindowTicket == "" || (r.URL.Path != "/" && r.URL.Path != "/index.html") {
				next.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
			_, _ = w.Write([]byte(`<!doctype html><html><head><meta charset="utf-8"><style>html{background:#1a1a2e}</style></head><body></body></html>`))
		})
	}
}

// consumeInitialRemoteWindowLaunch consumes the child process's initial ticket
// at most once. WebKit invokes OnDomReady for both the embedded blank shell and
// the remote Serve page loaded by that shell; the second callback must not try
// to consume the already-deleted one-shot ticket and close a healthy window.
func (a *App) consumeInitialRemoteWindowLaunch() (*remoteWindowLaunch, bool, error) {
	a.RemoteWindowMu.Lock()
	if a.RemoteWindowTicketConsumed {
		a.RemoteWindowMu.Unlock()
		return nil, false, nil
	}
	a.RemoteWindowTicketConsumed = true
	a.RemoteWindowMu.Unlock()

	launch, err := consumeRemoteWindowLaunch(a.RemoteWindowTicket)
	return launch, true, err
}

// domReadyRemoteWindow consumes the launch ticket (guarded by the per-host
// single-instance gate, so the second instance never reaches this point) and
// navigates the blank shell to the Serve URL. If a handoff already applied a
// newer ticket before the first domReady, the initial ticket is discarded, not
// applied on top of it. Later domReady callbacks from the remote page are no-ops.
func (a *App) domReadyRemoteWindow() {
	launch, first, err := a.consumeInitialRemoteWindowLaunch()
	if !first {
		return
	}
	if err != nil {
		slog.Warn("remote window: reject launch ticket", "err", err)
		runtime.Quit(a.ctx)
		return
	}
	if launch.HostKey != a.RemoteWindowHostKey {
		slog.Warn("remote window: ticket host does not match window identity")
		runtime.Quit(a.ctx)
		return
	}
	a.RemoteWindowMu.Lock()
	if a.remoteWindow == nil {
		a.applyRemoteWindowLaunchLocked(launch, true)
	}
	a.RemoteWindowMu.Unlock()
	runtime.WindowCenter(a.ctx)
	runtime.WindowShow(a.ctx)
}

// secondInstanceRemoteWindow is the existing window's side of the per-host
// single-instance handoff: a second open for the same host arrives as this
// window's argv. It consumes the new ticket, updates the title, navigates to
// the new URL, and restores + focuses the window. Tickets from another host
// identity are rejected.
func (a *App) secondInstanceRemoteWindow(data options.SecondInstanceData) {
	ticket := ""
	for _, arg := range data.Args {
		if after, ok := strings.CutPrefix(arg, remoteWindowTicketArgPrefix); ok {
			ticket = after
			break
		}
	}
	if ticket == "" {
		// A second launch without a ticket (e.g. a launcher invocation): just
		// bring the existing remote window forward.
		runtime.WindowCenter(a.ctx)
		runtime.WindowShow(a.ctx)
		return
	}
	launch, err := consumeRemoteWindowLaunch(ticket)
	if err != nil {
		slog.Warn("remote window: reject handoff ticket", "err", err)
		return
	}
	a.RemoteWindowMu.Lock()
	if launch.HostKey != a.RemoteWindowHostKey {
		a.RemoteWindowMu.Unlock()
		slog.Warn("remote window: handoff host does not match window identity")
		return
	}
	a.applyRemoteWindowLaunchLocked(launch, false)
	a.RemoteWindowMu.Unlock()
}

// applyRemoteWindowLaunchLocked sets the title, navigates the shell to the new
// URL, and restores + focuses the window. The caller holds a.RemoteWindowMu so
// a handoff arriving before domReady cannot be overridden by the initial
// ticket, and vice versa.
func (a *App) applyRemoteWindowLaunchLocked(launch *remoteWindowLaunch, initial bool) {
	if launch.Title != "" {
		runtime.WindowSetTitle(a.ctx, launch.Title)
	}
	if js, err := remoteWindowNavigationJS(launch.URL); err == nil {
		runtime.WindowExecJS(a.ctx, js)
	}
	if !initial && runtime.WindowIsMinimised(a.ctx) {
		runtime.WindowUnminimise(a.ctx)
	}
	runtime.WindowCenter(a.ctx)
	runtime.WindowShow(a.ctx)
	a.remoteWindow = launch
}
