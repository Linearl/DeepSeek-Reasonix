package main

import (
	"time"

)

// Task 889: the observed reconcile twins (extracted from tabs.go, pure move
// + instrumentation, zero behavior change). reconcileObservation is the split
// of one reconcile pass: memoMs times the settled-skip check itself —
// tabReconcileMemoKeyOf's canonicalTabSessionPath (Lstat + EvalSymlinks) and
// the file stamps, disk work that runs even when the memo serves — while
// walkMs is what a memo miss spent on binding resolve + apply. The effort
// breakdown line carries both, so a slow reconcile_ms splits into "memo key
// computation" (settled path: no phase log ever fired for it before task 889)
// vs "full walk" without cross-reading the phase logs.
type reconcileObservation struct {
	memoMs  time.Duration
	memoHit bool
	walkMs  time.Duration
	// stale (tl1500 刀①) marks the entry-level snapshot fallback: a writer
	// held or queued on a.Mu, so the entry answered "binding unchanged" from
	// the tab's own session path without probing (no memo, no walk, no apply).
	stale bool
}










