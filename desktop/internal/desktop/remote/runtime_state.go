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
