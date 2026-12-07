package desktopremote

// runtime_state.go — tl2070 波1：tab runtime 投影接纳状态机自 main
// （remote_runtime_state.go）迁入。RuntimeTarget/RuntimeConnection 是 main
// 侧 SyncRuntimeState 编排段（族③留 main）经别名消费的载荷类型，字段随
// 迁移先例全导出。

import (
	"log/slog"
	"net/http"
	"sync/atomic"

	"reasonix/internal/event"
)

// RuntimeDiagnostics accumulates serve runtime-projection acceptance
// counters for the desktop log. Exported: main 侧 syncRuntimeRuntime 编排段
// （族③留 main）经包引用写入 failures 计数。
var RuntimeDiagnostics struct {
	Stale, Conflicts, Failures atomic.Uint64
}

func ValidRuntimeState(state event.RuntimeStateSnapshot) bool {
	return state.SchemaVersion == 1 && state.RuntimeEpoch != "" && state.Revision > 0 && state.BackgroundJobs >= 0 &&
		(state.Phase == "idle" || state.Phase == "executing" || state.Phase == "finishing" || state.Phase == "closed")
}

// AcceptRuntimeStateLocked shares source ordering for GET and SSE. Host
// generation and route validation remain the caller's responsibility.
func AcceptRuntimeStateLocked(tab *Tab, path string, next event.RuntimeStateSnapshot, authoritative bool) bool {
	if !ValidRuntimeState(next) {
		return false
	}
	if path == "" {
		path = tab.Routing.CurrentPath
	}
	if tab.RuntimeStates == nil {
		tab.RuntimeStates = map[string]event.RuntimeStateSnapshot{}
	}
	previous, found := tab.RuntimeStates[path]
	if found && previous.RuntimeEpoch != next.RuntimeEpoch && !authoritative {
		return false
	}
	if !found && !authoritative {
		return false
	}
	if found && previous.RuntimeEpoch == next.RuntimeEpoch {
		if next.Revision < previous.Revision {
			slog.Debug("remote runtime stale snapshot discarded", "source", "serve", "revision", next.Revision, "stale", RuntimeDiagnostics.Stale.Add(1))
			return false
		}
		if next.Revision == previous.Revision {
			if previous != next {
				slog.Warn("remote runtime snapshot version conflict", "source", "serve", "revision", next.Revision, "conflicts", RuntimeDiagnostics.Conflicts.Add(1))
				return false
			}
			if !authoritative || tab.RuntimeUnknown[path] == 0 {
				return false
			}
		}
	}
	tab.RuntimeStates[path] = next
	tab.Runtime.SyncFailed = false
	delete(tab.RuntimeUnknown, path)
	delete(tab.RuntimeConflicts, path)
	if path == tab.Routing.CurrentPath {
		tab.Runtime.Snapshot = next
		tab.Runtime.Running, tab.Runtime.PendingPrompt = next.Running, next.PendingPrompt
		tab.Runtime.BackgroundJobs, tab.Runtime.Cancellable, tab.Runtime.CancelRequested = next.BackgroundJobs, next.Cancellable, next.CancelRequested
	}
	if tab.Routing.Running == nil {
		tab.Routing.Running = map[string]bool{}
	}
	tab.Routing.Running[path] = next.ActiveWork()
	tab.Runtime.Revision++
	return true
}

type RuntimeTarget struct {
	ID             string
	Gen, Selection uint64
	Client         *http.Client
	States         map[string]event.RuntimeStateSnapshot
	Unknown        map[string]uint64
}

type RuntimeConnection struct {
	ID, Key, Base string
	Client        *http.Client
	Targets       []RuntimeTarget
}

func MarkRuntimeUnknownLocked(tab *Tab, path string) {
	if tab.RuntimeUnknown == nil {
		tab.RuntimeUnknown = map[string]uint64{}
	}
	tab.Runtime.Revision++
	tab.RuntimeUnknown[path] = tab.Runtime.Revision
}

// MarkRuntimeSyncFailed / ApplyRuntimeSnapshot（原 main binds_remote.go，tl2083 波3 迁入）：
// GET 通道的失败标记与权威快照接纳编排。目标/连接载荷为 RuntimeTarget/
// RuntimeConnection（字段导出，main 侧 syncRemoteRuntimeConnection 编排段经别名构造）。
func (r *Registry) MarkRuntimeSyncFailed(targets []RuntimeTarget, failed bool) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	for _, target := range targets {
		if tab := r.Tabs[target.ID]; tab != nil && tab.Gen == target.Gen && tab.Client == target.Client && tab.SelectionRevision == target.Selection {
			tab.Runtime.SyncFailed = failed
			if failed {
				MarkRuntimeUnknownLocked(tab, tab.Routing.CurrentPath)
				for path := range tab.RuntimeStates {
					MarkRuntimeUnknownLocked(tab, path)
				}
			}
		}
	}
}

func (r *Registry) ApplyRuntimeSnapshot(conn RuntimeConnection, states map[string]event.RuntimeStateSnapshot) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	for _, target := range conn.Targets {
		tab := r.Tabs[target.ID]
		if tab == nil || tab.Base != conn.Base || tab.Gen != target.Gen || tab.Client != target.Client || tab.SelectionRevision != target.Selection || tab.Routing.RehydratingPath != "" {
			continue
		}
		tab.Runtime.SyncFailed = false
		seen := map[string]bool{}
		for path, state := range states {
			seen[path] = true
			// A failure or malformed frame observed after this GET started
			// requires a fresh request, even when the cached facts are unchanged.
			if tab.RuntimeUnknown[path] != target.Unknown[path] {
				continue
			}
			previous := tab.RuntimeStates[path]
			// A GET can establish an epoch only if no newer source update
			// has changed this binding while it was in flight.
			if previous.RuntimeEpoch != state.RuntimeEpoch && previous != target.States[path] {
				continue
			}
			AcceptRuntimeStateLocked(tab, path, state, true)
		}
		if !seen[tab.Routing.CurrentPath] && tab.RuntimeStates[tab.Routing.CurrentPath] == target.States[tab.Routing.CurrentPath] {
			MarkRuntimeUnknownLocked(tab, tab.Routing.CurrentPath)
		}
		for path, state := range tab.RuntimeStates {
			if !seen[path] && path != tab.Routing.CurrentPath && state == target.States[path] && tab.RuntimeUnknown[path] == target.Unknown[path] {
				delete(tab.RuntimeStates, path)
				delete(tab.RuntimeUnknown, path)
				delete(tab.Routing.Running, path)
			}
		}
	}
}


