package main

import (

	"reasonix/internal/control"
	"reasonix/internal/sessioncatalog"
)

// Recovery-copy count sweep (#8525/#8750/#9109). Catalog v4 folds recovery
// lineages into one ordinary list row, so copies multiply on disk even though
// the sidebar shows one conversation. Once a lineage piles up
// recoveryCopySweepThreshold or more covered copies under one root, the sweep
// keeps the newest recoveryCopySweepKeep and moves the rest to the recoverable
// session trash (never hard-delete; restore via History). Only recovery_copy=1
// members qualify; coverage is re-proven under removal guards before every
// move, and diverged copies (unique content) are never auto-swept. The sweep
// runs from existing reconcile hooks and is gated by
// recovery_cleanup.auto_enabled (default on).
const (
	recoveryCopySweepThreshold = 3
	recoveryCopySweepKeep      = 1
)









func recordRecoveryCleanupOutcome(group sessioncatalog.RecoveryGroup, path, outcome string) {
	anchor := group.CanonicalPath
	if anchor == "" {
		anchor = path
	}
	control.RecordRecoveryLifecycle(anchor, outcome)
}
