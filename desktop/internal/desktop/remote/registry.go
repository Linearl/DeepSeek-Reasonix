package desktopremote

import (
	"sync"

	"reasonix/desktop/internal/desktop/appstate"
	"reasonix/desktop/internal/desktop/procutil"
)

// Registry owns the remote project tab state that used to live directly on
// App (tl2012 E-batch second wave): the tab table, its mutex, the layout
// snapshot, and the background task group. Lock discipline notes moved with
// the fields; lock order stays routeEventMu (per tab), then Registry.Mu.
//
// Main-side capabilities the domain needs are injected once through Hooks
// (topic-domain HostHooks precedent): event emission and tab-strip persistence
// are orchestration concerns and stay on the shell side.
type Registry struct {
	// Mu serializes every access to Tabs and Layout. The acquisition points
	// moved with the methods; cross-domain callers hold it via the shell.
	Mu sync.Mutex
	// Tabs is the open remote project tab table, keyed by tab id.
	Tabs map[string]*Tab
	// Layout is the persisted tab strip layout snapshot.
	Layout appstate.RemoteTabLayoutState
	// Tasks tracks background remote tab goroutines for shutdown wait.
	Tasks sync.WaitGroup

	hooks Hooks
}

// Hooks carries the main-side capabilities the tab domain calls back into.
// The zero value is valid: every hook is nil-checked at call sites so tests
// can drive a bare Registry without an App.
type Hooks struct {
	// OnRemoteEvent bridges kernel events to the frontend async emitter.
	OnRemoteEvent func(name string, payload any)
	// SaveTabsFromRemote persists the tab strip after remote-driven changes.
	SaveTabsFromRemote func()
	// LocalizedDefaultTopicTitle returns the localized default topic title.
	LocalizedDefaultTopicTitle func() string
	// RefreshRemoteTabTitle re-fetches a tab title after a listing adopt.
	RefreshRemoteTabTitle func(tabID string)
	// PanicSink receives goroutine panics before they are re-raised
	// (record-then-crash contract, procutil.GoRemoteTabSafe).
	PanicSink procutil.PanicSink
}

// SetHooks wires the shell-side capabilities. Called once from NewApp.
// NewRegistry builds an empty registry; hooks are wired by the shell.
func NewRegistry() *Registry {
	return &Registry{Tabs: map[string]*Tab{}}
}

func (r *Registry) SetHooks(h Hooks) { r.hooks = h }

func (r *Registry) emitRemoteEvent(name string, payload any) {
	if r.hooks.OnRemoteEvent != nil {
		r.hooks.OnRemoteEvent(name, payload)
	}
}

func (r *Registry) saveTabsFromRemote() {
	if r.hooks.SaveTabsFromRemote != nil {
		r.hooks.SaveTabsFromRemote()
	}
}

func (r *Registry) localizedDefaultTopicTitle() string {
	if r.hooks.LocalizedDefaultTopicTitle != nil {
		return r.hooks.LocalizedDefaultTopicTitle()
	}
	return ""
}
