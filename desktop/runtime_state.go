package main

import (
	"reflect"
	"sort"
	"sync"

	"reasonix/internal/control"
	"reasonix/internal/event"
)

type RuntimeSessionState struct {
	TabID             string                     `json:"tabId"`
	Scope             string                     `json:"scope"`
	WorkspaceRoot     string                     `json:"workspaceRoot"`
	TopicID           string                     `json:"topicId"`
	SessionPath       string                     `json:"sessionPath"`
	SessionGeneration uint64                     `json:"sessionGeneration"`
	Open              bool                       `json:"open"`
	Remote            bool                       `json:"remote"`
	HostID            string                     `json:"hostId,omitempty"`
	Freshness         string                     `json:"freshness"`
	State             event.RuntimeStateSnapshot `json:"state"`
}

type RuntimeStateProjection struct {
	Epoch    string                `json:"epoch"`
	Revision uint64                `json:"revision"`
	Sessions []RuntimeSessionState `json:"sessions"`
	Topics   []ProjectRuntimeTopic `json:"topics"`
}

type desktopRuntimeProjection struct {
	mu       sync.Mutex
	snapshot RuntimeStateProjection
}

type localRuntimeBindingKey struct {
	key  string
	open bool
}

type localRuntimeBinding struct {
	tab     *WorkspaceTab
	view    RuntimeSessionState
	ctrl    control.SessionAPI
	catalog catalogRuntimeSnapshot
}

// localRuntimeBindingsLocked copies identity and display metadata as one
// binding. App.Mu must be held; controller methods must stay outside that lock.
func (a *App) localRuntimeBindingsLocked() map[localRuntimeBindingKey]localRuntimeBinding {
	bindings := make(map[localRuntimeBindingKey]localRuntimeBinding, len(a.tabs)+len(a.detachedSessions))
	collect := func(key string, tab *WorkspaceTab, open bool) {
		if tab == nil {
			return
		}
		bindings[localRuntimeBindingKey{key, open}] = localRuntimeBinding{tab: tab, ctrl: tab.Ctrl,
			view: RuntimeSessionState{TabID: tab.ID, Scope: tab.Scope, WorkspaceRoot: tab.WorkspaceRoot,
				TopicID: tab.TopicID, SessionPath: tab.SessionPath, SessionGeneration: tab.SessionGeneration, Open: open, Freshness: "synced"},
			catalog: catalogRuntimeSnapshot{Scope: tab.Scope, WorkspaceRoot: tab.WorkspaceRoot, TopicID: tab.TopicID, SessionPath: tab.SessionPath,
				// 757: the projection builder groups by controller ownership
				// (controller-less copies stay collapsed), so the binding must
				// carry the same ctrl pointer the catalogRuntimeSnapshots path
				// already provides — otherwise every runtime-snapshot record
				// reads as a stale copy and the active-session split never
				// reaches the frontend projection.
				Ctrl:     tab.Ctrl,
				Activity: tab.ActivityStatus, TopicTitle: tab.TopicTitle, TopicTitleSource: tab.TopicTitleSource, Open: open}}
	}
	for key, tab := range a.tabs {
		collect(key, tab, true)
	}
	for key, tab := range a.detachedSessions {
		collect(key, tab, false)
	}
	return bindings
}

func (a *App) sampleLocalRuntimeBindings() []localRuntimeBinding {
	for {
		a.mu.RLock()
		bindings := a.localRuntimeBindingsLocked()
		a.mu.RUnlock()
		states := make(map[localRuntimeBindingKey]event.RuntimeStateSnapshot, len(bindings))
		for key, binding := range bindings {
			states[key] = controllerRuntimeState(binding.ctrl)
		}
		// A controller can rotate its session, be replaced, or move between
		// open and detached while sampled. Retry the binding set so its state
		// cannot be published under the previous session identity.
		a.mu.RLock()
		current := a.localRuntimeBindingsLocked()
		valid := len(current) == len(bindings)
		for key, binding := range bindings {
			if current[key] != binding {
				valid = false
				break
			}
		}
		a.mu.RUnlock()
		if !valid {
			continue
		}
		result := make([]localRuntimeBinding, 0, len(bindings))
		for key, binding := range bindings {
			binding.view.State = states[key]
			result = append(result, binding)
		}
		return result
	}
}

func controllerRuntimeState(ctrl control.SessionAPI) event.RuntimeStateSnapshot {
	if reader, ok := ctrl.(control.RuntimeStateReader); ok {
		return reader.RuntimeStateSnapshot()
	}
	if ctrl == nil {
		return event.RuntimeStateSnapshot{Phase: "idle"}
	}
	legacy := ctrl.RuntimeStatus()
	phase := "idle"
	if legacy.Running {
		phase = "executing"
	}
	return event.RuntimeStateSnapshot{Phase: phase, Running: legacy.Running, PendingPrompt: legacy.PendingPrompt,
		BackgroundJobs: legacy.BackgroundJobs, Cancellable: legacy.Cancellable, CancelRequested: legacy.CancelRequested,
		TurnID: legacy.TurnID, TurnStatus: legacy.Status, TurnEventSeq: legacy.TurnEventSeq}
}

func runtimeDisplayStatus(state event.RuntimeStateSnapshot, result string) string {
	switch {
	case state.Phase == "finishing":
		return "finishing"
	case state.CancelRequested:
		return "cancelling"
	case state.PendingPrompt:
		return topicStatusWaitingConfirmation
	case state.Phase == "executing":
		if state.Activity == "streaming" {
			return topicStatusStreaming
		}
		return topicStatusThinking
	case state.BackgroundJobs > 0:
		return topicStatusBackgroundJob
	}
	if result == topicStatusError || result == topicStatusPaused || result == topicStatusAwaitingDelivery {
		return result
	}
	return ""
}

func catalogControllerStatus(ctrl control.SessionAPI, activity string) (string, bool) {
	state := controllerRuntimeState(ctrl)
	return catalogStateStatus(state, activity)
}

func catalogStateStatus(state event.RuntimeStateSnapshot, activity string) (string, bool) {
	if state.SchemaVersion == 1 {
		return runtimeDisplayStatus(state, activity), state.ActiveWork()
	}
	legacy := control.RuntimeStatus{Running: state.Running, PendingPrompt: state.PendingPrompt, BackgroundJobs: state.BackgroundJobs}
	status := catalogRuntimeStatus(activity, legacy)
	return status, status != "" || state.ActiveWork()
}

// GetRuntimeStateSnapshot reads committed controller snapshots after copying
// bindings off App.Mu. A projection revision is allocated together with content.
func (a *App) GetRuntimeStateSnapshot() RuntimeStateProjection {
	r := &a.runtimeStateProjection
	r.mu.Lock()
	defer r.mu.Unlock()
	bindings := a.sampleLocalRuntimeBindings()
	next := RuntimeStateProjection{Epoch: r.snapshot.Epoch, Sessions: []RuntimeSessionState{}}
	catalog := []catalogRuntimeSnapshot{}
	if next.Epoch == "" {
		next.Epoch = newSessionRuntimeID("projection")
	}
	for _, binding := range bindings {
		view := binding.view
		next.Sessions = append(next.Sessions, view)
		if binding.catalog.TopicID != "" {
			entry := binding.catalog
			entry.State = &view.State
			catalog = append(catalog, entry)
		}
	}
	// 740: the runtime topic grouping must use the catalog filing, not the
	// tab's own scope opinion, so the frontend projection merges the live
	// status into the canonical row instead of injecting a second one under
	// Global. Sessions above keep the raw tab scope for their own consumers.
	applyCatalogFiledIdentity(a, catalog)
	next.Topics = a.projectTreeRuntimeTopics(catalog)
	if a.registry != nil { // nil 守卫（tl2065 前身包143 滚合收口）：测试字面量实例（&App{}）未装配 Registry，E2-W1 起为指针——takeover/波4 nil 状态指针守卫同款第三例
		a.registry.Mu.Lock()
		for _, tab := range a.registry.Tabs {
			freshness := "synced"
			if tab.State != "ready" || tab.Session.TakenOver || tab.Runtime.SyncFailed || tab.RuntimeUnknown[tab.Routing.CurrentPath] != 0 {
				freshness = "unknown"
			}
			state := tab.RuntimeStates[tab.Routing.CurrentPath]
			if state.SchemaVersion == 0 {
				state = event.RuntimeStateSnapshot{Phase: "idle", Running: tab.Runtime.Running, PendingPrompt: tab.Runtime.PendingPrompt,
					BackgroundJobs: tab.Runtime.BackgroundJobs, Cancellable: tab.Runtime.Cancellable, CancelRequested: tab.Runtime.CancelRequested}
				if state.Running {
					state.Phase = "executing"
				}
			}
			next.Sessions = append(next.Sessions, RuntimeSessionState{TabID: tab.Id, Scope: "remote", HostID: tab.Ref.HostID, WorkspaceRoot: tab.Ref.Workspace,
				SessionPath: tab.Routing.CurrentPath, Open: true, Remote: true, Freshness: freshness, State: state})
			for path, background := range tab.RuntimeStates {
				if path == tab.Routing.CurrentPath {
					continue
				}
				freshness := "synced"
				if tab.State != "ready" || tab.Session.TakenOver || tab.Runtime.SyncFailed || tab.RuntimeUnknown[path] != 0 {
					freshness = "unknown"
				}
				next.Sessions = append(next.Sessions, RuntimeSessionState{TabID: tab.Id, Scope: "remote", HostID: tab.Ref.HostID, WorkspaceRoot: tab.Ref.Workspace,
					SessionPath: path, Remote: true, Freshness: freshness, State: background})
			}
		}
		a.registry.Mu.Unlock()
	}
	sort.Slice(next.Sessions, func(i, j int) bool {
		if next.Sessions[i].TabID == next.Sessions[j].TabID {
			return next.Sessions[i].SessionPath < next.Sessions[j].SessionPath
		}
		return next.Sessions[i].TabID < next.Sessions[j].TabID
	})
	next.Revision = r.snapshot.Revision
	if !reflect.DeepEqual(next, r.snapshot) {
		next.Revision++
		r.snapshot = next
	}
	result := r.snapshot
	result.Sessions = append([]RuntimeSessionState{}, result.Sessions...)
	result.Topics = cloneRuntimeTopics(result.Topics)
	return result
}

func (a *App) emitRuntimeStateChanged() {
	if a != nil {
		a.emitRuntimeEvent("runtime-state:changed", a.GetRuntimeStateSnapshot())
	}
}
