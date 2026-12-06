package main

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/internal/config"
)

// remoteTabModelSeq stamps every remote-tab model assignment; the credential
// proxy uses the stamps to resolve "most recently set" without relying on map
// iteration order.
var remoteTabModelSeq atomic.Uint64

// ── View structs mirrored in frontend/src/lib/types.ts ──

type RemoteProjectView struct {
	HostID    string `json:"hostId"`
	Workspace string `json:"workspace"`
	Title     string `json:"title,omitempty"`
	Color     string `json:"color,omitempty"`
	// Merged marks that an overlapping pin already existed and the returned
	// Workspace is that existing group's canonical path — no new pin was added.
	Merged bool `json:"merged,omitempty"`
}

// RemoteTabOpenOptions mirrors the frontend opts bag: NewSession lands the
// tab in a fresh serve session; SessionName resumes a listed one.
type RemoteTabOpenOptions struct {
	NewSession   bool   `json:"newSession,omitempty"`
	SessionName  string `json:"sessionName,omitempty"`
	SessionPath  string `json:"sessionPath,omitempty"`
	SessionTitle string `json:"sessionTitle,omitempty"`
}

// RemoteTabStateView is the payload on the remote-tab:{id}:state channel.
// State: connecting | ready | reconnecting | serve_down | error.
type RemoteTabStateView struct {
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

// ── Remote project tabs ──

// registerRemoteTabOpen serializes reuse, error-shell retirement, and insert.
func (a *App) registerRemoteTabOpen(tab *remoteTab, hostLabel string, opts RemoteTabOpenOptions) remoteTabOpenRegistration {
	a.remoteTabMu.Lock()
	defer a.remoteTabMu.Unlock()
	if a.remoteTabs == nil {
		a.remoteTabs = map[string]*remoteTab{}
	}
	var result remoteTabOpenRegistration
	for _, existing := range a.remoteTabs {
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
	for id, existing := range a.remoteTabs {
		if existing.Ref != tab.Ref || existing.State != "error" {
			continue
		}
		if existing.Cancel != nil {
			result.Retired = append(result.Retired, existing.Cancel)
		}
		delete(a.remoteTabs, id)
		a.remoteTabLayout.Order = removeRemoteTabOrderID(a.remoteTabLayout.Order, id)
	}
	tab.ModelSeq = remoteTabModelSeq.Add(1)
	a.remoteTabs[tab.Id] = tab
	a.remoteTabLayout.Order = append(a.remoteTabLayout.Order, tab.Id)
	return result
}

// commitRemoteTabOpenRegistration applies a reused shell's requested identity
// only after the single-surface visibility transaction has succeeded. Until
// then the persisted shell and Serve remain aligned on the previous session.
func (a *App) commitRemoteTabOpenRegistration(registration *remoteTabOpenRegistration, hostLabel string, opts RemoteTabOpenOptions) bool {
	if registration.ReuseID == "" {
		return false
	}
	a.remoteTabMu.Lock()
	existing := a.remoteTabs[registration.ReuseID]
	if existing == nil {
		a.remoteTabMu.Unlock()
		return false
	}
	a.remoteTabMu.Unlock()
	if !existing.SelectionMu.TryLock() {
		a.remoteTabMu.Lock()
		defer a.remoteTabMu.Unlock()
		if a.remoteTabs[registration.ReuseID] != existing {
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
	a.remoteTabMu.Lock()
	defer a.remoteTabMu.Unlock()
	if a.remoteTabs[registration.ReuseID] != existing {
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
			a.emitRemoteTabState(registration.ReuseID, "connecting", "")
			procutil.GoRemoteTabSafe(&a.remoteTabTasks, "remoteTabServe", func() { a.bootstrapRemoteTab(registration.ReuseID, hostID, workspace) }, a.panicSink)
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

	a.emitRemoteTabState(tabID, "connecting", "")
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
	procutil.GoRemoteTabSafe(&a.remoteTabTasks, "remoteTabServe", func() { a.bootstrapRemoteTab(tabID, hostID, workspace) }, a.panicSink)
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
	a.remoteTabMu.Lock()
	if a.remoteTabs == nil {
		a.remoteTabs = map[string]*remoteTab{}
	}
	a.remoteTabLayout.StripOrder = append([]string(nil), f.TabOrder...)
	restoredIDs := make(map[string]bool, len(f.RemoteTabs))
	for _, entry := range f.RemoteTabs {
		id := strings.TrimSpace(entry.ID)
		hostID := strings.TrimSpace(entry.HostID)
		ws := strings.TrimSpace(entry.Workspace)
		if id == "" || hostID == "" || ws == "" || localIDs[id] || a.remoteTabs[id] != nil {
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
		a.remoteTabs[id] = restored
		restoredIDs[id] = true
	}
	seen := make(map[string]bool, len(restoredIDs))
	for _, id := range f.RemoteTabOrder {
		if restoredIDs[id] && !seen[id] {
			a.remoteTabLayout.Order = append(a.remoteTabLayout.Order, id)
			seen[id] = true
		}
	}
	for _, entry := range f.RemoteTabs {
		id := strings.TrimSpace(entry.ID)
		if restoredIDs[id] && !seen[id] {
			a.remoteTabLayout.Order = append(a.remoteTabLayout.Order, id)
			seen[id] = true
		}
	}
	a.remoteTabMu.Unlock()
}

// removeRemoteTabOrderID drops one id from the remote strip order.
func removeRemoteTabOrderID(order []string, id string) []string {
	out := order[:0]
	for _, existing := range order {
		if existing != id {
			out = append(out, existing)
		}
	}
	return out
}

// activateRemoteTab highlights the tab in the strip and tells the frontend
// chrome to adopt it.
func (a *App) activateRemoteTab(tabID string, meta TabMeta) {
	a.remoteTabMu.Lock()
	a.remoteTabLayout.ActiveID = tabID
	a.remoteTabMu.Unlock()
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
	a.remoteTabMu.Lock()
	remoteActive := a.remoteTabLayout.ActiveID != ""
	a.remoteTabMu.Unlock()
	if remoteActive {
		return nil
	}
	a.mu.RLock()
	active := a.tabs[a.activeTabID]
	a.mu.RUnlock()
	return a.snapshotTabForSwitch(active)
}

// remoteTabMeta builds the frontend-facing shape of one remote tab; the
// create and reuse paths share it so both return identical metas. RemoteState
// seeds the surface before any state event arrives this run (restored shells).
func remoteTabMetaLocked(tab *remoteTab) TabMeta {
	label := tab.HostLabel
	if strings.TrimSpace(tab.Model) != "" {
		label = tab.Model
	}
	ref := tab.Ref
	return TabMeta{
		ID:              tab.Id,
		Scope:           "project",
		WorkspaceRoot:   tab.Ref.Workspace,
		WorkspaceName:   remoteWorkspaceName(tab.Ref.Workspace),
		TopicID:         remoteTabTopicID(tab),
		TopicTitle:      tab.TopicTitle,
		SessionPath:     tab.Session.Path,
		Label:           label,
		Mode:            "normal",
		Active:          true,
		Cwd:             tab.Ref.Workspace,
		Remote:          &ref,
		RemoteState:     tab.State,
		Ready:           tab.State == "ready",
		Running:         tab.Runtime.Running || tab.Runtime.PendingPrompt || tab.Runtime.BackgroundJobs > 0,
		TurnStartedAt:   tab.Runtime.TurnStartedAt,
		PendingPrompt:   tab.Runtime.PendingPrompt,
		BackgroundJobs:  tab.Runtime.BackgroundJobs,
		CancelRequested: tab.Runtime.CancelRequested,
		Cancellable:     tab.Runtime.Cancellable,
		ReadOnly:        tab.Session.TakenOver,
		TakenOver:       tab.Session.TakenOver,
	}
}

func remoteTabTopicID(tab *remoteTab) string {
	if tab == nil {
		return ""
	}
	return tab.Ref.HostID + "\x00" + tab.Ref.Workspace + "\x00" + tab.Session.Name
}

func (a *App) remoteTabMetaSnapshot(tabID string) (TabMeta, bool) {
	a.remoteTabMu.Lock()
	defer a.remoteTabMu.Unlock()
	tab := a.remoteTabs[tabID]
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
	a.remoteTabMu.Lock()
	tabState := ""
	if tab := a.remoteTabs[tabID]; tab != nil {
		tabState = tab.State
	}
	a.remoteTabMu.Unlock()
	if tabState == "ready" {
		return
	}
	rt, err := a.remoteRT()
	if err != nil {
		a.emitRemoteTabState(tabID, "error", err.Error())
		return
	}
	// Connect is idempotent: an already connecting/connected host returns
	// nil, a stopped generation is replaced with a fresh dial.
	if err := rt.Connect(hostID); err != nil {
		a.emitRemoteTabState(tabID, "error", err.Error())
		return
	}
	if err := waitForRemoteHost(rt, hostID, 60*time.Second); err != nil {
		a.emitRemoteTabState(tabID, "error", err.Error())
		return
	}
	ctx := a.bootContext()
	if ctx == nil {
		ctx = context.Background()
	}
	view, token, err := rt.EnsureServer(ctx, hostID, workspace)
	if err != nil {
		a.emitRemoteTabState(tabID, "error", err.Error())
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
		a.emitRemoteTabState(tabID, "serve_down", msg)
		return
	}
	a.remoteTabMu.Lock()
	openTab := a.remoteTabs[tabID]
	if openTab == nil {
		a.remoteTabMu.Unlock()
		return // closed while the bootstrap was in flight
	}
	opts := RemoteTabOpenOptions{NewSession: openTab.Session.NewSession, SessionName: openTab.Session.Name, SessionPath: openTab.Session.Path, SessionTitle: openTab.TopicTitle}
	a.remoteTabMu.Unlock()
	// ctx outlives the call: the pump derives from it, while the handshake
	// and session entry inside run under a bounded sub-context.
	entered, err := a.attachRemoteTabServe(ctx, tabID, view.LocalURL, token, view.InstanceID, opts)
	if err != nil {
		// Pump failures publish their own reconnecting/error state. Only a
		// pre-attach failure should transition the original connecting shell.
		a.remoteTabMu.Lock()
		current := a.remoteTabs[tabID]
		connecting := current != nil && current.State == "connecting"
		a.remoteTabMu.Unlock()
		if connecting {
			a.emitRemoteTabState(tabID, "error", err.Error())
		}
		return
	}
	a.remoteTabMu.Lock()
	openTab = a.remoteTabs[tabID]
	if openTab == nil {
		a.remoteTabMu.Unlock()
		return
	}
	gen := openTab.Gen
	if openTab.AttachedGen != gen || openTab.State != "connecting" {
		a.remoteTabMu.Unlock()
		return
	}
	openTab.Session.Reset = entered && opts.NewSession
	freshSession := openTab.Session.Reset
	if freshSession {
		// A bootstrapped fresh session carries the localized default title,
		// same as the live-tab reset path.
		openTab.TopicTitle = a.localizedDefaultTopicTitle()
	}
	a.remoteTabMu.Unlock()
	if !a.publishRemoteTabAttachedReady(tabID, gen) {
		return
	}
	if freshSession {
		// A fresh session has no transcript in /sessions until its first save.
		// The ready-only event does not refresh that listing, so publish the
		// current ready meta in route/status order to prevent stale overwrites.
		openTab.RouteEventMu.Lock()
		a.remoteTabMu.Lock()
		current := a.remoteTabs[tabID]
		if current != openTab || current.Gen != gen || current.State != "ready" {
			a.remoteTabMu.Unlock()
			openTab.RouteEventMu.Unlock()
			return
		}
		meta := remoteTabMetaLocked(current)
		a.remoteTabMu.Unlock()
		a.emitRemoteEvent("remote-tab:updated", meta)
		openTab.RouteEventMu.Unlock()
	}
	// The confirmed /events pump makes the session usable without losing prompts.
	// Saving the explorer default is auxiliary and cannot downgrade a healthy tab.
	_ = saveLastRemoteWorkspace(hostID, workspace)
}

// waitForRemoteHost polls the kernel until the host is usable. The frontend
// has waitForRemoteConnection over status events; this is the same contract
// server-side for cold OpenRemoteProjectTab calls.
func waitForRemoteHost(rt remoteKernel, hostID string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		for _, s := range rt.Statuses() {
			if s.HostID != hostID {
				continue
			}
			switch s.State {
			case "connected", "degraded":
				return nil
			case "stopped":
				if s.Error != "" {
					return fmt.Errorf("remote host %q: %s", hostID, s.Error)
				}
				return fmt.Errorf("remote host %q stopped", hostID)
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("remote host %q: connection timed out", hostID)
		}
		time.Sleep(250 * time.Millisecond)
	}
}
