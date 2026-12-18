package main

// binds_remote_tab_open.go — remote 域绑定卷·项目与 remote tab 打开引导面（tl2012 E 批纯移动拆分，源 binds_remote.go）。
// 平台检查、项目增删/节点、OpenRemoteProjectTab、壳恢复、激活、本地快照、bootstrap。
// 方法体逐字节搬运零变更。

// binds_remote.go — tl2065 binds 收拢卷3（remote 域）。
// 28 根文件 192 方法物理收拢：字节级 cut&paste，零行为变更。
// tl2066 E2-W1 兼容面：方法签名/接收者恒等，NewRegistry 装配面不受文件位置影响。
// 登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 28 文件 / 192 方法，字节级搬运（cut&paste）。

import (
	"context"
	"fmt"
	"reasonix/desktop/internal/desktop/procutil"
	desktopremote "reasonix/desktop/internal/desktop/remote"
	"reasonix/internal/config"
	"reasonix/internal/store"
	"strings"
	"time"
)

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
// commitRemoteTabOpenRegistration applies a reused shell's requested identity
// only after the single-surface visibility transaction has succeeded. Until
// then the persisted shell and Serve remain aligned on the previous session.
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
	registration := a.registry.RegisterTabOpen(tab, host.Name, opts)
	for _, cancel := range registration.Retired {
		cancel()
	}
	if registration.ReuseID != "" {
		_, ok := a.registry.TabMetaSnapshot(registration.ReuseID)
		if !ok {
			return TabMeta{}, fmt.Errorf("remote tab %q closed while opening", registration.ReuseID)
		}
		if singleSurface {
			_, err = a.keepOnlyRemoteVisibleTab(registration.ReuseID)
			if err != nil {
				return TabMeta{}, err
			}
		}
		if !a.registry.CommitTabOpenRegistration(&registration, host.Name, opts) {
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
			a.registry.ResumeTabOpenAsync(registration.ReuseID, name, opts.SessionPath, opts.SessionTitle, registration.PreviousSelection)
		} else {
			// Reuse the pending blank like EnsureBlankTab does locally; only
			// reset again once the current session earned content.
			if opts.NewSession && !registration.ReuseBlank {
				if err := a.resetRemoteTabSession(registration.ReuseID); err != nil {
					return TabMeta{}, err
				}
			}
		}
		meta, ok := a.registry.TabMetaSnapshot(registration.ReuseID)
		if !ok {
			return TabMeta{}, fmt.Errorf("remote tab %q closed while opening", registration.ReuseID)
		}
		a.activateRemoteTab(registration.ReuseID, meta)
		a.saveTabsFromRemote()
		return meta, nil
	}

	a.registry.EmitRemoteTabState(tabID, "connecting", "")
	meta, ok := a.registry.TabMetaSnapshot(tabID)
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
		restored.ModelSeq = desktopremote.NextTabModelSeq()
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
	entered, err := a.registry.AttachRemoteTabServe(ctx, tabID, view.LocalURL, token, view.InstanceID, opts)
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
