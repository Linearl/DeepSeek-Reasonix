package main

import (
	"sync"
	"time"

	"reasonix/internal/secrets"
)

// deferredRebuildRetryInterval is how often the retry loop probes a held
// session lease. Package-level so tests can shorten it.
var deferredRebuildRetryInterval = 2 * time.Second

const deferredStartupBuildLabel = "__startup__"

// deferredRuntimeReloadLabel marks a queued ReloadRuntime in the pending map.
// Like the startup label it is not a user setting name; the retry loop routes
// it to the boot.Rebuild reload path instead of a settings rebuild.
const deferredRuntimeReloadLabel = "__reload__"

// deferredRebuildState tracks tabs whose settings were saved to disk but whose
// runtime could not refresh, plus tabs whose initial startup failed, because
// the session lease was held by another Reasonix process. A single background
// loop probes the lease and replays the rebuild once the other side releases
// it. The loop only runs after enableDeferredRebuildRetry (the wails startup
// hook); tests that never call it get the pending bookkeeping without a
// background goroutine.
type deferredRebuildState struct {
	mu      sync.Mutex
	pending map[string]deferredRebuildRequest
	next    uint64
	enabled bool
	running bool
	stopped bool
	stop    chan struct{}
}

type deferredRebuildReason uint8

const (
	deferredSettingsReason deferredRebuildReason = iota
	deferredStartupReason
	deferredReloadReason
)

type deferredRebuildRequest struct {
	reason    deferredRebuildReason
	label     string
	target    *WorkspaceTab
	runtimeID string
	revision  string
	sequence  uint64
}





























// deferredReloadFailedText is the failure line for an unrecoverable deferred
// reload — the single formatter both the log and the tab warning use, so a
// credential-shaped error can never reach either sink unredacted.
func deferredReloadFailedText(err error) string {
	return "runtime reload failed: " + secrets.RedactCredentials(err.Error())
}










