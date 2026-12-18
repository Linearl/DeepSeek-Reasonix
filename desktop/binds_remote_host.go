package main

// binds_remote_host.go — remote 域绑定卷·主机与连接生命周期面（tl2012 E 批纯移动拆分，源 binds_remote.go）。
// remoteRT 运行时装配、事件 sink、主机 CRUD/SSH 扫描/连接断开/状态/指纹与密钥确认。
// 方法体逐字节搬运零变更；行数与归属见 tl2012 交付回执。

// binds_remote.go — tl2065 binds 收拢卷3（remote 域）。
// 28 根文件 192 方法物理收拢：字节级 cut&paste，零行为变更。
// tl2066 E2-W1 兼容面：方法签名/接收者恒等，NewRegistry 装配面不受文件位置影响。
// 登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 28 文件 / 192 方法，字节级搬运（cut&paste）。

import (
	"fmt"
	"reasonix/desktop/internal/desktop/procutil"
	"strings"
)

func (a *App) remoteRT() (remoteKernel, error) {
	a.remoteMu.Lock()
	defer a.remoteMu.Unlock()
	if a.remoteRuntime != nil {
		return a.remoteRuntime, nil
	}
	mgr := newDesktopRemoteManager(appRemoteEventSink{a: a})
	mgr.SetProductVersion(func() string { return version })
	mgr.SetCredentialProxySeam(installRemoteCredentialProxySeam(a, mgr))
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
