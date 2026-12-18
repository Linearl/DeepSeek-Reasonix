package main

// binds_remote_tab_runtime.go — remote 域绑定卷·runtime 帧同步与接管面（tl2012 E 批纯移动拆分，源 binds_remote.go）。
// 帧接受、状态投影、连接同步、server stop、末次 workspace、可见 tab 收敛、观众标记/探针/attached ready。
// 方法体逐字节搬运零变更。

// binds_remote.go — tl2065 binds 收拢卷3（remote 域）。
// 28 根文件 192 方法物理收拢：字节级 cut&paste，零行为变更。
// tl2066 E2-W1 兼容面：方法签名/接收者恒等，NewRegistry 装配面不受文件位置影响。
// 登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 28 文件 / 192 方法，字节级搬运（cut&paste）。

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"reasonix/desktop/internal/desktop/procutil"
	desktopremote "reasonix/desktop/internal/desktop/remote"
	"reasonix/internal/agent"
	"reasonix/internal/event"
	"sort"
	"strings"
	"time"
)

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
		conn.ID, conn.Key, conn.Base, conn.Client = id, key, tab.Base, tab.Client
		states := map[string]event.RuntimeStateSnapshot{}
		maps.Copy(states, tab.RuntimeStates)
		conn.Targets = append(conn.Targets, remoteRuntimeTarget{ID: id, Gen: tab.Gen, Selection: tab.SelectionRevision, Client: tab.Client, States: states, Unknown: maps.Clone(tab.RuntimeUnknown)})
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
		slog.Warn("remote runtime synchronization failed", "source", "serve", "reason", "reconcile", "connections", len(connections), "failures", desktopremote.RuntimeDiagnostics.Failures.Add(1))
	}
	a.emitRuntimeStateChanged()
	return a.GetRuntimeStateSnapshot(), firstErr
}

func (a *App) syncRemoteRuntimeConnection(conn remoteRuntimeConnection) error {
	syncer := &a.remoteRuntimeSync
	sort.Slice(conn.Targets, func(i, j int) bool { return conn.Targets[i].ID < conn.Targets[j].ID })
	first := conn.Targets[0]
	capabilityKey := fmt.Sprintf("%s\x00%s\x00%d\x00%p", conn.Key, first.ID, first.Gen, first.Client)
	syncer.Mu.Lock()
	unsupported := syncer.Unsupported[conn.Key] == capabilityKey
	syncer.Mu.Unlock()
	if unsupported {
		_, err := a.RemoteTabStatus(conn.ID)
		a.registry.MarkRuntimeSyncFailed(conn.Targets, err != nil)
		return err
	}
	ctx, cancel := context.WithTimeout(a.bootContext(), 5*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, serveURL(conn.Base, "/runtime-states"), nil)
	if err != nil {
		cancel()
		a.registry.MarkRuntimeSyncFailed(conn.Targets, true)
		return err
	}
	resp, err := conn.Client.Do(req)
	if err != nil {
		cancel()
		a.registry.MarkRuntimeSyncFailed(conn.Targets, true)
		return err
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusNotImplemented {
		resp.Body.Close()
		cancel()
		syncer.Mu.Lock()
		syncer.Unsupported[conn.Key] = capabilityKey
		syncer.Mu.Unlock()
		_, err := a.RemoteTabStatus(conn.ID)
		a.registry.MarkRuntimeSyncFailed(conn.Targets, err != nil)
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
		a.registry.MarkRuntimeSyncFailed(conn.Targets, true)
		return fmt.Errorf("runtime state synchronization failed")
	}
	states := make(map[string]event.RuntimeStateSnapshot, len(payload.Sessions))
	for _, session := range payload.Sessions {
		state, decodeErr := desktopremote.DecodeRuntimeState(session.State)
		_, duplicate := states[session.SessionPath]
		if decodeErr != nil || session.SessionPath == "" || duplicate {
			a.registry.MarkRuntimeSyncFailed(conn.Targets, true)
			return fmt.Errorf("invalid runtime state synchronization payload")
		}
		states[session.SessionPath] = state
	}
	a.registry.ApplyRuntimeSnapshot(conn, states)
	return nil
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
// ── tl2083 波3 批5：attach 编排迁 desktopremote/attach.go；tab 命令通道
// （POST/GET）迁 tab_command.go。内核（Connect/EnsureServer）与 bootstrap/
// spectator/takeover 域耦合段留 main（Kernel 接缝+跨域登记判据）。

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
// commitRemoteTabAttachResponse applies an attach response only while it still
// owns the foreground route. A session_changed frame for a newer adoption is
// authoritative even when the older /new or /resume response arrives later.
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
	a.registry.ApplyPendingTabOpenSelection(tabID)
	return true
}
