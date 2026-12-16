package main

import (
	"time"

	"reasonix/internal/control"
)

// contextUsageReadTimeout caps one synchronous context-usage read: the
// controller-derived gauge fields behind the ContextUsageForTab binding that
// the frontend awaits in the switch-tab ancillary batch (useController.ts
// "ancillary context"). The 2026-10-14 diagnosis (issue #51, build 41f87feb0)
// measured one switch where this leg alone took 12.8s while the sibling legs
// finished (jobs 41ms, checkpoints 55ms, effort 2.2s already capped by task
// 421) — the batch waits for its slowest leg, so the whole tab switch stalled
// on a sidebar gauge. The read recomputes the full transcript on every call
// (snapshot copy, the token estimate over canonical and projected views, the
// input fingerprint; internal/agent/context_status.go
// ContextMaintenanceSnapshot), so long sessions make it the batch tail.
//
// 2s rationale: the same cap the effort read uses (task 421) — a healthy read
// is virtually never cut off, while a bad sample is bounded at the cap
// instead of running 7-15s, keeping the ancillary batch at the effort-cap
// level (~2.2s). Deliberately not a user-facing knob - no existing context
// config surface carries timings - but a package-level constant the tests can
// bypass through contextUsageReadLimitOverride on App.
const contextUsageReadTimeout = 2 * time.Second

// contextUsageCompute is the controller-derived portion of ContextInfo: the
// prompt-vs-window gauge plus the maintenance/budget panels. The session
// telemetry fields (cost, tokens) stay on the synchronous fast path in
// ContextUsageForTab and are never cached here.
type contextUsageCompute struct {
	used          int
	window        int
	compactRatio  float64
	maintenance   *ContextMaintenanceInfo
	contextBudget *ContextBudgetInfo
	// noReading marks a compute that carries no real gauge numbers (timeout
	// with an empty cache). tl2181: the consumer must surface this as 「未知」,
	// not as used=0/window=0 — a zero fill reads as "0% used" and "距压缩 0".
	noReading bool
}

// contextUsageCacheEntry is the last completed context-usage read for one
// tab, kept so a timed-out read can serve the previous gauge instead of
// blanking it. Value semantics only: the next successful read overwrites it,
// and an abandoned (timed-out) read still lands here when it eventually
// finishes, which keeps the fallback as fresh as the source allows.
//
// tl2255: sessionPath is the read's session identity. A tab whose controller
// rotated (typed /new) or rebound (recovery fork) must not serve the old
// session's gauge — the fallback consumers (timeout, evicted-controller
// window) re-check the identity before serving, so a cache entry can never
// cross a session boundary (破坏即红②).
type contextUsageCacheEntry struct {
	compute     contextUsageCompute
	at          time.Time
	sessionPath string
}











// contextUsageComputeFromController is the extraction of the previously
// inline controller reads in ContextUsageForTab - behaviorally unchanged.
func contextUsageComputeFromController(ctrl control.SessionAPI) contextUsageCompute {
	used, window := ctrl.ContextSnapshot()
	compute := contextUsageCompute{used: used, window: window, compactRatio: ctrl.CompactRatio()}
	snapshot := ctrl.ContextMaintenanceSnapshot()
	compute.maintenance = contextMaintenanceInfo(snapshot)
	if snapshot.ContextBudget != nil {
		compute.contextBudget = contextBudgetInfo(snapshot.ContextBudget)
	}
	return compute
}




