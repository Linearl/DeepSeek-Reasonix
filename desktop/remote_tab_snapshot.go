package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/internal/agent"
	"reasonix/internal/event"
)

// errRemoteTabStatusSuperseded marks the benign lost race where a /status
// response lands after SSE-derived runtime state already advanced the tab
// revision. Adoption was correctly skipped; callers (watchdog, close policy)
// merely skip the snapshot instead of surfacing a crash.
var errRemoteTabStatusSuperseded = errors.New("status was superseded by newer runtime state")

type RemoteTabSnapshot struct {
	History       json.RawMessage   `json:"history"`
	Context       json.RawMessage   `json:"context,omitempty"`
	Todos         json.RawMessage   `json:"todos,omitempty"`
	Checkpoints   json.RawMessage   `json:"checkpoints,omitempty"`
	Models        json.RawMessage   `json:"models,omitempty"`
	Commands      json.RawMessage   `json:"commands,omitempty"`
	Status        json.RawMessage   `json:"status,omitempty"`
	PendingEvents []json.RawMessage `json:"pendingEvents,omitempty"`
}

// sanitizeRemoteHistory keeps older Serve builds from leaking provider-only
// transient blocks into the desktop transcript.
func sanitizeRemoteHistory(body []byte) []byte {
	var rows []map[string]json.RawMessage
	if json.Unmarshal(body, &rows) != nil {
		return body
	}
	changed := false
	for _, row := range rows {
		var role, content string
		if json.Unmarshal(row["role"], &role) != nil || role != "user" || json.Unmarshal(row["content"], &content) != nil {
			continue
		}
		clean := agent.UserPreviewText(content)
		if clean == content {
			continue
		}
		encoded, err := json.Marshal(clean)
		if err == nil {
			row["content"] = encoded
			changed = true
		}
	}
	if !changed {
		return body
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if encoder.Encode(rows) != nil {
		return body
	}
	return bytes.TrimSpace(out.Bytes())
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
	ctx, cancel := commandContext(a)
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
	ctx, cancel := commandContext(a)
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

type remoteTabStatusPayload struct {
	RuntimeState    *event.RuntimeStateSnapshot `json:"runtimeState"`
	SessionName     string                      `json:"sessionName"`
	SessionPath     string                      `json:"sessionPath"`
	Running         *bool                       `json:"running"`
	PendingPrompt   *bool                       `json:"pendingPrompt"`
	BackgroundJobs  *int                        `json:"backgroundJobs"`
	CancelRequested *bool                       `json:"cancelRequested"`
	Cancellable     *bool                       `json:"cancellable"`
	// TakenOver reports Serve's single-writer handoff state: a local runtime
	// on the serve host owns the session and this tab is read-only.
	TakenOver *bool `json:"takenOver"`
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

func applyRemoteTabStatusPayload(tab *remoteTab, payload remoteTabStatusPayload) {
	if payload.RuntimeState != nil && validRuntimeState(*payload.RuntimeState) {
		acceptRemoteRuntimeStateLocked(tab, payload.SessionPath, *payload.RuntimeState, true)
		payload.Running, payload.PendingPrompt, payload.BackgroundJobs, payload.CancelRequested, payload.Cancellable = nil, nil, nil, nil, nil
	} else if payload.RuntimeState == nil && payload.Running != nil {
		// An actual legacy status confirms only its selected session. Never
		// leave a previous schema-1 observation shadowing these legacy facts.
		delete(tab.RuntimeStates, tab.Routing.CurrentPath)
		delete(tab.RuntimeUnknown, tab.Routing.CurrentPath)
		tab.Runtime.Snapshot = event.RuntimeStateSnapshot{}
		tab.Runtime.SyncFailed = false
	}
	if name := strings.TrimSpace(payload.SessionName); name != "" {
		tab.Session.Name = name
		tab.Session.NewSession = false
		tab.Session.Reset = false
	}
	if payload.Running != nil {
		tab.Runtime.Running = *payload.Running
		if tab.Routing.CurrentPath != "" {
			if tab.Routing.Running == nil {
				tab.Routing.Running = map[string]bool{}
			}
			tab.Routing.Revision++
			tab.Routing.Running[tab.Routing.CurrentPath] = *payload.Running
		}
	}
	if payload.TakenOver != nil {
		tab.Session.TakenOver = *payload.TakenOver
	}
	if payload.PendingPrompt != nil {
		tab.Runtime.PendingPrompt = *payload.PendingPrompt
	}
	if payload.BackgroundJobs != nil {
		tab.Runtime.BackgroundJobs = max(0, *payload.BackgroundJobs)
	}
	if payload.CancelRequested != nil {
		tab.Runtime.CancelRequested = *payload.CancelRequested
	}
	if payload.Cancellable != nil {
		tab.Runtime.Cancellable = *payload.Cancellable
	}
	if (tab.Runtime.Running || tab.Runtime.PendingPrompt) && tab.Runtime.TurnStartedAt <= 0 {
		tab.Runtime.TurnStartedAt = time.Now().UnixMilli()
	} else if !tab.Runtime.Running && !tab.Runtime.PendingPrompt {
		tab.Runtime.TurnStartedAt = 0
	}
}

func remoteTabReadyBarrier(tab *remoteTab, pathChanged bool) bool {
	return pathChanged && tab != nil && tab.State == "ready"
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
