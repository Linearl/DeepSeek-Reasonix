package main

import (
	"log/slog"
	"net/http"
	"sync/atomic"

	"reasonix/internal/event"
)

var remoteRuntimeDiagnostics struct {
	stale, conflicts, failures atomic.Uint64
}

func validRuntimeState(state event.RuntimeStateSnapshot) bool {
	return state.SchemaVersion == 1 && state.RuntimeEpoch != "" && state.Revision > 0 && state.BackgroundJobs >= 0 &&
		(state.Phase == "idle" || state.Phase == "executing" || state.Phase == "finishing" || state.Phase == "closed")
}

// acceptRemoteRuntimeStateLocked shares source ordering for GET and SSE. Host
// generation and route validation remain the caller's responsibility.
func acceptRemoteRuntimeStateLocked(tab *remoteTab, path string, next event.RuntimeStateSnapshot, authoritative bool) bool {
	if !validRuntimeState(next) {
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
			slog.Debug("remote runtime stale snapshot discarded", "source", "serve", "revision", next.Revision, "stale", remoteRuntimeDiagnostics.stale.Add(1))
			return false
		}
		if next.Revision == previous.Revision {
			if previous != next {
				slog.Warn("remote runtime snapshot version conflict", "source", "serve", "revision", next.Revision, "conflicts", remoteRuntimeDiagnostics.conflicts.Add(1))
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



type remoteRuntimeTarget struct {
	id             string
	gen, selection uint64
	client         *http.Client
	states         map[string]event.RuntimeStateSnapshot
	unknown        map[string]uint64
}
type remoteRuntimeConnection struct {
	id, key, base string
	client        *http.Client
	targets       []remoteRuntimeTarget
}









func markRemoteRuntimeUnknownLocked(tab *remoteTab, path string) {
	if tab.RuntimeUnknown == nil {
		tab.RuntimeUnknown = map[string]uint64{}
	}
	tab.Runtime.Revision++
	tab.RuntimeUnknown[path] = tab.Runtime.Revision
}
