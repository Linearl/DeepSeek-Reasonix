package main

import (
	"encoding/json"
	"net/http"
	desktopremote "reasonix/desktop/internal/desktop/remote"
	"strings"
)

type remoteTabProvisionalResume struct {
	targetPath        string
	previousPath      string
	pathRevision      uint64
	previousPending   map[string]json.RawMessage
	previousRuntime   remoteTabRuntimeState
	active            bool
	selectionRevision uint64
	previousSelection *remoteTabOpenSelection
}

func probeRemoteTabFrame(frame string) (kind, path string, current, reset bool) {
	var probe struct {
		Kind           string `json:"kind"`
		SessionPath    string `json:"sessionPath"`
		SessionCurrent bool   `json:"sessionCurrent"`
		SessionReset   bool   `json:"sessionReset"`
	}
	kind = "?"
	if json.Unmarshal([]byte(frame), &probe) == nil && probe.Kind != "" {
		kind = probe.Kind
	}
	return kind, strings.TrimSpace(probe.SessionPath), probe.SessionCurrent, probe.SessionReset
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

func restoreRemoteTabProvisionalRouteLocked(current *remoteTab, route remoteTabProvisionalResume) {
	current.Routing.CurrentPath = route.previousPath
	current.Routing.PathRevision++
	current.Routing.RehydratingPath = ""
	current.Routing.RehydratingFrames = nil
	current.Routing.Revision++
	current.PendingEvents = route.previousPending
	restoredRuntime := route.previousRuntime
	restoredRuntime.Revision = max(current.Runtime.Revision, route.previousRuntime.Revision) + 1
	current.Runtime = restoredRuntime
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

func cloneRemotePendingEvents(src map[string]json.RawMessage) map[string]json.RawMessage {
	if src == nil {
		return nil
	}
	dst := make(map[string]json.RawMessage, len(src))
	for key, frame := range src {
		dst[key] = append(json.RawMessage(nil), frame...)
	}
	return dst
}

func remotePendingEventKey(kind string, frame json.RawMessage) string {
	var probe struct {
		Approval *struct {
			ID string `json:"id"`
		} `json:"approval"`
		Ask *struct {
			ID string `json:"id"`
		} `json:"ask"`
	}
	_ = json.Unmarshal(frame, &probe)
	id := ""
	if probe.Approval != nil {
		id = probe.Approval.ID
	} else if probe.Ask != nil {
		id = probe.Ask.ID
	}
	return kind + ":" + strings.TrimSpace(id)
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
