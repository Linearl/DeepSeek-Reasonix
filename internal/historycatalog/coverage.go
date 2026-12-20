package historycatalog

// Coverage predicates for the search consumers (tl2386): desktop
// binds_history.go and the agent history tool share one predicate, so a
// wipe/rebuild window is never presented as a complete empty result.

import "context"

// CoverageIncomplete is the single coverage predicate shared by both search
// consumers. Keep desktop/binds_history.go and internal/history/tool.go on
// this function; hand-rolled copies drift back to reporting empty wiped
// indexes as complete results (tl2386).
func CoverageIncomplete(status Status) bool {
	return status.State != "ready" || status.Pending > 0 ||
		(status.Total > 0 && status.Indexed < status.Total)
}

// raisePendingForUnfinishedRebuild covers the windows the roots table cannot
// describe: a wipe empties it, so a mid-rebuild projection reads as
// ready/0/0/0 — a complete empty index — even though every registered root
// still needs a rescan. Raise Pending until the last registered root has a
// ready row; wipePending additionally covers a startup wipe that committed
// before any root was registered.
func (c *Catalog) raisePendingForUnfinishedRebuild(ctx context.Context, pending int64) int64 {
	c.mu.Lock()
	registered := len(c.roots)
	c.mu.Unlock()
	var ready int64
	_ = c.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM history_roots WHERE state='ready'`).Scan(&ready)
	if registered > 0 && ready < int64(registered) {
		pending = max(pending, 1)
	}
	if c.wipePending.Load() {
		if registered > 0 && ready == int64(registered) {
			c.wipePending.Store(false)
		} else {
			pending = max(pending, 1)
		}
	}
	return pending
}
