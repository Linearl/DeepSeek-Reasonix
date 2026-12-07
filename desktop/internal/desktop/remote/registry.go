package desktopremote

import (
	"context"
	"encoding/json"
	"net/http"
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
	// ── tl2083 波3 批4 hooks 扩面（编排段迁移回壳面，9/16）──
	// RemoteTabStatusProbe fetches the authoritative tab status from serve.
	// The shell keeps the bound RemoteTabStatus (wails 绑定面判据)，泵侧发布链
	// 经此回壳探测。
	RemoteTabStatusProbe func(tabID string) (json.RawMessage, error)
	// AcceptRemoteRuntimeFrame applies a runtime_state pump frame through the
	// main-side runtime projection orchestrator (SyncRuntimeState 去重与
	// emitRuntimeStateChanged 是 main 编排段，W2 判据留壳)。
	AcceptRemoteRuntimeFrame func(tabID string, gen uint64, path string, frame json.RawMessage)
	// ProbeSpectatorOwnership re-probes spectator pinning after a takeover
	// notice; the probe couples serve entry state with session takeover views
	// that stay in main.
	ProbeSpectatorOwnership func(tabID string, gen uint64, client *http.Client, base, framePath string)
	// ReattachTab rebuilds a tab's serve attachment after pump death; the
	// attach/resume orchestration (bootstrap/attach/reattach 段) stays in main
	// until its own migration batch.
	ReattachTab func(tabID string)
	// ── tl2083 波3 批5 hooks 扩面（11/16）──
	// BootContext supplies the app-lifetime context for command timeouts
	// (CommandContext tolerates nil); the kernel-facing contexts stay on the
	// shell lifecycle.
	BootContext func() context.Context
	// EnsureRemoteModelSettings runs the run-admission gate (model-settings
	// revision + admission generation) for a tab command; the gate couples the
	// credProxy 域（配置快照/凭据代理安装）which stays in main.
	EnsureRemoteModelSettings func(tabID string) (string, uint64, error)
	// ── tl2083 波3 批7 hooks 扩面（13/16 名义——5 候选面经实迁判据撤销）──
	// TabSelectionAcquire/Release serialize cross-registry activation with
	// the local tab strip (App.tabSelectionMu, 本地 tabs 域留 main)。
	TabSelectionAcquire func()
	TabSelectionRelease func()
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

// ── tl2083 批4 新增 hook 消费面（nil 安全：零值 Registry 可裸跑测试）──

func (r *Registry) refreshRemoteTabTitle(tabID string) {
	if r.hooks.RefreshRemoteTabTitle != nil {
		r.hooks.RefreshRemoteTabTitle(tabID)
	}
}

func (r *Registry) remoteTabStatus(tabID string) (json.RawMessage, error) {
	if r.hooks.RemoteTabStatusProbe != nil {
		return r.hooks.RemoteTabStatusProbe(tabID)
	}
	return nil, nil
}

func (r *Registry) acceptRemoteRuntimeFrame(tabID string, gen uint64, path string, frame json.RawMessage) {
	if r.hooks.AcceptRemoteRuntimeFrame != nil {
		r.hooks.AcceptRemoteRuntimeFrame(tabID, gen, path, frame)
	}
}

func (r *Registry) probeSpectatorOwnership(tabID string, gen uint64, client *http.Client, base, framePath string) {
	if r.hooks.ProbeSpectatorOwnership != nil {
		r.hooks.ProbeSpectatorOwnership(tabID, gen, client, base, framePath)
	}
}

func (r *Registry) reattachTab(tabID string) {
	if r.hooks.ReattachTab != nil {
		r.hooks.ReattachTab(tabID)
	}
}

func (r *Registry) bootContext() context.Context {
	if r.hooks.BootContext != nil {
		return r.hooks.BootContext()
	}
	return nil
}

func (r *Registry) ensureRemoteModelSettings(tabID string) (string, uint64, error) {
	if r.hooks.EnsureRemoteModelSettings != nil {
		return r.hooks.EnsureRemoteModelSettings(tabID)
	}
	return "", 0, nil
}

func (r *Registry) tabSelectionAcquire() {
	if r.hooks.TabSelectionAcquire != nil {
		r.hooks.TabSelectionAcquire()
	}
}

func (r *Registry) tabSelectionRelease() {
	if r.hooks.TabSelectionRelease != nil {
		r.hooks.TabSelectionRelease()
	}
}
