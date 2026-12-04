// Package appstate hosts App state-group structs (tl1942 batch C). Each
// struct below is embedded in package main's App; the promoted exported
// fields keep the same access depth as before the sink (a.ForceQuit etc.),
// so lock-acquisition points stay main-side exactly as the discipline
// requires — these structs carry their own mutexes where noted, and the
// lock-discipline comments migrated verbatim.
//
// Field renames are case-only (first letter capitalised for cross-package
// visibility); no field changed type, order, or semantics.
package appstate

import (
	"sync"
	"sync/atomic"
)

// SessionStoreState remembers the conversation-store mode (task 155) this
// process started with: the settings view compares it against the configured
// mode to flag a restart that is still pending, and the setter stamps the
// audit log with it.
type SessionStoreState struct {
	SessionStorageModeMu    sync.Mutex
	SessionStorageBootValue string
	SessionStorageBootSet   bool
}

// TopicActivationTicketState holds ticketed topic activation bookkeeping
// (StartTopicActivation). Guarded by App.mu: activationGen bumps on every
// activation-or-supersede so a background completion can tell whether it still
// owns publication; the pending request/tab pair identifies the in-flight
// ticketed activation whose completion may still prune and emit "ready".
type TopicActivationTicketState struct {
	ActivationGen             uint64
	LatestActivationRequestID string
	PendingActivationTabID    string
}

// DiagnosticsState carries the pre-Wails diagnostics ownership flags and the
// healthy-update identity captured before Wails starts. A process may commit
// only the complete probationary transaction it actually booted from, never a
// rewritten or later same-version retry.
type DiagnosticsState struct {
	DiagnosticsOwner           bool
	DiagnosticsOwnerRelease    func()
	DiagnosticsConfigLoaded    bool
	DiagnosticsTelemetry       bool
	HealthyUpdateCreatedAt     string
	HealthyUpdateTransactionID string
}

// RemoteWindowState is the remote web-window child state: ticket/host-key pair
// set from argv before Wails starts, the owner identity scoping child
// single-instance locks, and the mutex serializing ticket consumption so a
// handoff arriving before domReady cannot be overridden by the initial ticket.
type RemoteWindowState struct {
	RemoteWindowMu             sync.Mutex
	RemoteWindowTicket         string
	RemoteWindowHostKey        string
	RemoteWindowTicketConsumed bool
	RemoteWindowOwnerID        string
	RemoteWindowParentPID      int
}

// AppUiState holds the process-wide UI flags flipped outside the tab registry:
// forced quit, the last-known maximise state, the desktop locale, and whether
// the tray finished starting.
type AppUiState struct {
	ForceQuit           atomic.Bool
	BackgroundMaximised atomic.Bool
	DesktopLocale       atomic.Int32
	TrayReady           bool
}

// GatewayState is the opt-in serve-pool gateway endpoint.
type GatewayState struct {
	GatewayAddr string
	GatewayBind string
}

// TabsSaveState serializes writes to desktop-tabs.json and its fixed .tmp
// path; the versions fence stale flushes (tabsSaveVersion is protected by
// App.mu, tabsLastWrittenVersion by tabsSaveMu).
type TabsSaveState struct {
	TabsSaveMu             sync.Mutex
	TabsSaveVersion        uint64
	TabsLastWrittenVersion uint64
}

// UpdaterState guards the single native download/install operation. Checks are
// read-only and may overlap; cache mutation and installation fail fast when
// another updater operation is already active.
type UpdaterState struct {
	UpdaterOperationMu sync.Mutex
	UpdaterOperationID string
}
