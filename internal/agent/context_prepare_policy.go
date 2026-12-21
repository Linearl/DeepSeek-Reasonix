package agent

// Prepare 事务的策略常量与门槛函数（tl2367 从 context_manager.go 拆出：
// 该文件行数顶已满，新增协调面须 elsewhere 落笔）。

// shouldPruneBeforeFold reports whether the transaction prunes tool results
// ahead of the fold: a manual compact over the hard ceiling is a rescue, not
// a convenience — prune first so the never-folded recent tail can shrink too.
func shouldPruneBeforeFold(trigger string, overHardCeiling bool) bool {
	switch {
	case trigger == CompactionTriggerPressure || trigger == CompactionTriggerOverflow:
		return true
	case IsManualClassTrigger(trigger):
		return overHardCeiling
	default:
		return false
	}
}

// manualRecoverySummaries bounds the rescue loop for a manual compact that
// starts at or above the hard input ceiling. Each batch folds the largest
// admissible prefix, so a handful of batches recovers even a view several
// times the window while capping summarizer spend on pathological input.
const manualRecoverySummaries = 4

func maxSummariesFor(policy ContextPreparePolicy, overCeiling bool) int {
	switch {
	case IsManualClassTrigger(policy.Trigger) && overCeiling:
		return manualRecoverySummaries
	case policy.Trigger == CompactionTriggerPressure:
		return 2
	default:
		return 1
	}
}

// pruneForRescue runs the pre-fold prune lane and refreshes the transaction's
// occupancy inputs. done=true means the prune alone already recovered the view
// for this trigger — the caller returns that prepared context as-is. est
// refreshes to the 任务822 physical occupancy: the rescue-level decisions
// downstream must keep seeing the pre-prune overshoot the refreshed view alone
// can no longer express.
func (m ContextManager) pruneForRescue(policy ContextPreparePolicy, prepared PreparedContext, est, fold, hard int, inputHash *string) (PreparedContext, int, bool, error) {
	a := m.agent
	applied, err := a.pruneToolResultsToProjectionLocked(policy.Trigger)
	if err != nil {
		return PreparedContext{}, est, false, err
	}
	if !applied {
		return prepared, est, false, nil
	}
	prepared = m.currentPrepared()
	est = a.maintenanceOccupancyEstimate()
	*inputHash = a.contextMaintenanceInputHash(prepared.Messages)
	if (policy.Trigger == CompactionTriggerPressure && est < fold) ||
		(policy.Trigger == CompactionTriggerOverflow && est < hard) {
		return prepared, est, true, nil
	}
	return prepared, est, false, nil
}
