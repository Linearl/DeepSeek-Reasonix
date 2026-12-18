package main

// binds_remote_workspace.go — remote 域绑定卷·workspace/server 入口与 inbox/followup 面（tl2012 E 批纯移动拆分，源 binds_remote.go）。
// OpenRemoteWorkspace、ServerStatus/Logs、身份文件选择、事件发射、inbox 快照、followup 入队。
// 方法体逐字节搬运零变更。

// binds_remote.go — tl2065 binds 收拢卷3（remote 域）。
// 28 根文件 192 方法物理收拢：字节级 cut&paste，零行为变更。
// tl2066 E2-W1 兼容面：方法签名/接收者恒等，NewRegistry 装配面不受文件位置影响。
// 登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 28 文件 / 192 方法，字节级搬运（cut&paste）。

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	desktopremote "reasonix/desktop/internal/desktop/remote"
	"strings"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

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
	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	return desktopremote.RemoteInboxSnapshot(ctx, a.registry, tabID)
}

// enqueueRemoteFollowup preserves the route, rich input and caller's stable
// key. An uncertain POST is reconciled by reading its receipt, never replayed.
func (a *App) enqueueRemoteFollowup(tabID, display, submit string, invocations []InvocationRequest, idempotency string) (InboxReceiptView, error) {
	client, base, path, err := a.registry.TabCommandTarget(tabID)
	if err != nil {
		return InboxReceiptView{}, err
	}
	return a.enqueueRemoteFollowupAt(client, base, path, display, submit, invocations, idempotency)
}

func (a *App) enqueueRemoteFollowupAt(client *http.Client, base, path, display, submit string, invocations []InvocationRequest, idempotency string) (InboxReceiptView, error) {
	invocationsJSON, err := json.Marshal(invocations)
	if err != nil {
		return InboxReceiptView{}, err
	}
	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	receipt, err := desktopremote.EnqueueFollowupAt(ctx, client, base, path, display, submit, invocationsJSON, idempotency)
	if err != nil {
		if errors.Is(err, desktopremote.ErrFollowupNotSubmitted) {
			return InboxReceiptView{}, inboxNotSubmitted(err)
		}
		return InboxReceiptView{}, err
	}
	return receipt, nil
}
