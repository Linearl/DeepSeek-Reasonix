package main

// binds_remote_tab_snapshot.go — remote 域绑定卷·tab 快照与状态记录面（tl2012 E 批纯移动拆分，源 binds_remote.go）。
// Snapshot/Status 读面、session status/model catalog 记录、listTabs 投影。
// 方法体逐字节搬运零变更。

// binds_remote.go — tl2065 binds 收拢卷3（remote 域）。
// 28 根文件 192 方法物理收拢：字节级 cut&paste，零行为变更。
// tl2066 E2-W1 兼容面：方法签名/接收者恒等，NewRegistry 装配面不受文件位置影响。
// 登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 28 文件 / 192 方法，字节级搬运（cut&paste）。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reasonix/desktop/internal/desktop/procutil"
	desktopremote "reasonix/desktop/internal/desktop/remote"
	"sort"
	"strings"
	"sync"
)

// A rejection is one publication transaction: observers of its error must
// already see the restored identity. The route fence also prevents a newer
// selection or authoritative frame from being overwritten by the old failure.
// reconcileRemoteTabRejectedResume installs the route Serve reports after an
// ambiguous transport failure. The common unchanged case restores the exact
// preflight snapshot; an externally changed route drops controller-local state
// and publishes the authoritative identity behind a new ready barrier. It
// commits rejection and any pre-open restoration before publishing its error.
// commitAndPublishRemoteTabResume keeps the successful HTTP commit, metadata
// publication, and ready/replay handoff in the same route epoch. Without this
// fence a newer session_changed adoption could publish between those steps and
// then be overwritten by the older resume metadata.
// publishRemoteTabResumeReadyLocked publishes while tab.RouteEventMu is held.
// RemoteTabSnapshot merges the serve's GET members in parallel. Only
// /history is required; the optional members degrade to absent on failure.
func (a *App) RemoteTabSnapshot(tabID string) (RemoteTabSnapshot, error) {
	client, base, err := a.registry.TabCommandClient(tabID)
	if err != nil {
		return RemoteTabSnapshot{}, err
	}
	gen := a.registry.TabClientGeneration(tabID, client)
	statusSeq := a.registry.ReserveTabStatusSequence(tabID, client, gen)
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
	client, base, err := a.registry.TabCommandClient(tabID)
	if err != nil {
		return nil, err
	}
	gen := a.registry.TabClientGeneration(tabID, client)
	statusSeq := a.registry.ReserveTabStatusSequence(tabID, client, gen)
	ctx, cancel := desktopremote.CommandContext(a.bootContext())
	defer cancel()
	status, err := serveGet(ctx, client, serveURL(base, a.registry.TabStatusURL(tabID)))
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
	if gen == 0 || a.registry.RemoteTabLocalProxy(tabID) {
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
	tab.ModelSeq = desktopremote.NextTabModelSeq()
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
	remote, remoteActive, stripOrder := a.registry.TabMetas(localIDs)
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
