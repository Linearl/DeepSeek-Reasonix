package main

// binds_remote_tab_lifecycle.go — remote 域绑定卷·tab 生命周期与标题卷面（tl2012 E 批纯移动拆分，源 binds_remote.go）。
// 标题刷新/采纳/覆盖、reset/clear、saveTabs、reclaim 所有权、文件条目、Close/removeForHost/closeRegistration、
// hostStatus/suspend/park/resume/reattach。方法体逐字节搬运零变更。

// binds_remote.go — tl2065 binds 收拢卷3（remote 域）。
// 28 根文件 192 方法物理收拢：字节级 cut&paste，零行为变更。
// tl2066 E2-W1 兼容面：方法签名/接收者恒等，NewRegistry 装配面不受文件位置影响。
// 登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 28 文件 / 192 方法，字节级搬运（cut&paste）。

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"reasonix/desktop/internal/desktop/procutil"
	"strings"
	"time"
)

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

// ── tl2083 批6：命令体（submit/cancel/approve/plan/answer）与会话轮换
// （/new、/clear）迁 desktopremote（tab_command.go）；壳只委托。

func (a *App) resetRemoteTabSession(tabID string) error {
	return a.registry.RotateTabSession(tabID, "/new")
}

// ClearRemoteTabSession clears the active remote transcript through Serve's
// dedicated session-rotation endpoint. It intentionally bypasses /submit so
// the frontend does not create an optimistic conversational turn for /clear.
func (a *App) ClearRemoteTabSession(tabID string) error {
	return a.registry.RotateTabSession(tabID, "/clear")
}

// ── tl2083 波3 批4：frame 发布/路由链与 turn 记录段、SSE 泵迁入
// desktopremote（turn_record.go/frame_publish.go/pump.go）。main 侧能力经
// Hooks 回壳：RemoteTabStatusProbe（绑定面 RemoteTabStatus）、
// AcceptRemoteRuntimeFrame（runtime 投影编排）、ProbeSpectatorOwnership、
// ReattachTab——装配双点 NewApp+测试 helper。

// applyPendingRemoteTabOpenSelection commits only the newest deferred intent
// once the shell reaches ready, then uses the normal transition path.
// saveTabsFromRemote snapshots local state before joining it with the remote
// registry. Callers must not hold remoteTabMu.
func (a *App) saveTabsFromRemote() {
	a.mu.Lock()
	dir, entries, activeID, version := a.saveTabsCollectLocked()
	a.mu.Unlock()
	a.saveTabsWrite(dir, entries, activeID, version)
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
// orderedRemoteTabIDsLocked returns the remote strip order with self-repair:
// registry keys missing from the order append in sorted order (mirrors
// orderedTabIDsLocked for the local side). Caller holds remoteTabMu.
// remoteTabsFileEntries snapshots the persisted remote tab section (entries
// plus strip order plus the active remote id). Called from the tab-file write
// path — lock order tabsSaveMu → remoteTabMu.
func (a *App) remoteTabsFileEntries(localIDs []string) ([]desktopRemoteTabEntry, []string, []string, string) {
	if a.registry == nil { // nil 守卫（E2-W1 测试兼容面）：字面量实例未装配 Registry=无 remote tab 持久化条目（runtime_state.go 同款第四例）
		return nil, nil, nil, ""
	}
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	ids := a.registry.OrderedTabIDsLocked()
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

func (a *App) suspendRemoteTabPumps(hostID, state, errText string) {
	for _, tab := range a.registry.TabsForHost(hostID) {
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
	for _, tab := range a.registry.TabsForHost(hostID) {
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
	procutil.GoRemoteTabSafe(&a.registry.Tasks, "remoteTabPump", func() { a.registry.RemoteTabPump(pumpCtx, tabID, gen, opened) }, a.panicSink)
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
	if !a.registry.TabStreamStable(callCtx, tabID, gen) {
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
	procutil.GoRemoteTabSafe(&a.registry.Tasks, "remoteTabDeferredSelection", func() { a.registry.ApplyPendingTabOpenSelection(tabID) }, a.panicSink)
	return true
}
