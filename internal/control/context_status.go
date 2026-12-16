package control

import "reasonix/internal/agent"

// ContextMaintenanceSnapshot exposes current composition and the last durable
// maintenance receipt without conflating them with cumulative usage cost.
// tl2255: results are memoized per invalidation key and same-key concurrent
// computes singleflight (context_snapshot_memo.go) — the executor's full
// recompute only runs when the transcript/projection/maintenance key moved.
func (c *Controller) ContextMaintenanceSnapshot() agent.ContextMaintenanceSnapshot {
	return c.contextMaintenanceSnapshotMemoized()
}
