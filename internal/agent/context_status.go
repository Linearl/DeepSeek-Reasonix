package agent

import "reasonix/internal/provider"

// ContextMaintenanceSnapshot is a read-only view of the current provider-bound
// context. It separates present composition from cumulative summary-call cost.
type ContextMaintenanceSnapshot struct {
	CanonicalTokens int
	ProjectedTokens int
	// ProjectionValid reports whether the projected view is actually bound to
	// the current transcript and lineage (task 549). When false the projected
	// figure is the fallback view: since tl1203 that is the stale fold over
	// the canonical tail when a body is present (the frontend can label the
	// readout), and the canonical-level figure only for the body-less
	// degradation ladder.
	ProjectionValid   bool
	SummaryTokens     int
	LastSavedTokens   int
	SnipTrigger       int
	FoldTrigger       int
	ForceTrigger      int
	TriggerTokens     int
	CheckpointState   string
	HardInputCeiling  int
	Headroom          int
	ProjectionVersion uint64
	Blocked           bool
	LastReceipt       *ContextMaintenanceReceipt
	ContextBudget     *ContextBudgetSnapshot
	// tl1752: the readout-source verdict for the ProjectedTokens figure. True
	// exactly when the provider-usage anchor (observedContextTokens) priced the
	// projection above — the same boolean that decided the number — so the
	// frontend 实测/估算 label reads the same source the number does instead of
	// admission.ObservedPrompt (written only on context-limit errors, never
	// persisted: the label and the calibration chain had drifted apart — a
	// restart with a trusted persisted anchor showed a measured figure labeled
	// 估算, and normal-turn usage calibrations never flipped the label).
	ReadoutMeasured bool
}

// ContextBudgetSnapshot is the optional send-time admission view for the
// desktop Context Panel. All fields are optional for older frontends.
//
// 任务1025（显示层收口）：Observed* 三字段是 provider 上次响应的实测值
// （admission 权威源），估算链（PromptTokens / 窗口环已用）在两次请求之间
// 是近似。前端按 ObservedPrompt 是否 >0 决定显示「实测」还是「估算」——
// 切 provider 后 admission 随 reset 清空，首轮落估算并标记，新首轮响应回来
// 取新实测切回「实测」。
type ContextBudgetSnapshot struct {
	WindowMode            string
	LimitMode             string
	Source                string
	WindowTokens          int
	PromptTokens          int
	AutoOutputTokens      int
	MaxOutputTokens       int
	RequestedOutputTokens int
	EffectiveOutputTokens int
	ReserveTokens         int
	PhysicalRemaining     int
	Clipped               bool
	LastRecovery          string
	ObservedWindow        int
	ObservedPrompt        int
	ObservedCompletion    int
}

func (a *Agent) ContextMaintenanceSnapshot() ContextMaintenanceSnapshot {
	if a == nil || a.sess.conversation == nil {
		return ContextMaintenanceSnapshot{}
	}
	canonical, canonicalVersion := a.sess.conversation.snapshotMessagesVersion()
	a.sess.compactionMu.Lock()
	state := a.sess.compactionState
	checkpointState := a.sess.checkpointState
	a.sess.compactionMu.Unlock()
	visible := canonical
	// tl2255: the verdict rides the per-lineage memo — an unchanged transcript
	// redraws the panel without re-hashing the covered prefix. Write/recovery
	// paths keep calling projectionValid directly.
	validReason := projectionInvalidReasonMemoized(&a.sess.projValidity, state, canonical, canonicalVersion)
	valid := validReason == projectionFailNone
	if valid {
		if projected := modelVisibleFromProjection(state.Projection, canonical); len(projected) > 0 {
			visible = projected
		}
	} else if len(state.Projection.Messages) > 0 {
		// tl1203: a stale body still serves the wire — the panel reads the
		// stale fold, not the canonical fallback, so the share stays folded
		// while the rebuild replaces the projection.
		if staleView := modelVisibleFromProjection(state.Projection, canonical); len(staleView) > 0 {
			visible = staleView
		}
	}
	trigger := a.compactTrigger()
	// UI checkpoint label requires a still-valid covered prefix, not merely
	// that the sidecar loaded.
	uiCheckpoint := "none"
	if valid && len(state.Projection.Messages) > 0 {
		uiCheckpoint = stateCheckpointState(checkpointState, state)
	}
	// tl2672: both views price incrementally off the per-message wire-shape
	// table (parity-tested against the full estimate); any doubt fails open
	// to the full walk below.
	projectedTokens := 0
	canonicalTokens := 0
	curChars := int64(0)
	if view, ok := a.estimatedVisibleRequestTokensMemo(visible); ok {
		projectedTokens = view.tokens
		curChars = view.compactChars
	} else {
		projectedTokens = a.estimatedVisibleRequestTokens(visible)
		curChars = int64(charsOfMessages(visible))
	}
	if view, ok := a.estimatedVisibleRequestTokensMemo(canonical); ok {
		canonicalTokens = view.tokens
	} else {
		canonicalTokens = a.estimatedVisibleRequestTokens(canonical)
	}
	// 任务1183/tl1600: the trigger judges the provider-usage anchor over this
	// estimate (context_manager.go prepareOnce); the panel's projection figure
	// must ride the same override so the gauge, the panel and the trigger read
	// one caliber. Same scope as ContextUsedTokens: the anchor only — degraded
	// states keep the view-sized read plus the ProjectionValid label.
	// tl1752: ok is the readout-source verdict — the label must answer for the
	// exact boolean that priced the number above.
	readoutMeasured := false
	if obs, ok := a.observedContextTokensWithChars(visible, curChars); ok {
		projectedTokens = obs
		readoutMeasured = true
	}
	snapshot := ContextMaintenanceSnapshot{
		CanonicalTokens:   canonicalTokens,
		ProjectedTokens:   projectedTokens,
		ProjectionValid:   valid,
		ReadoutMeasured:   readoutMeasured,
		FoldTrigger:       trigger,
		TriggerTokens:     trigger,
		CheckpointState:   uiCheckpoint,
		HardInputCeiling:  a.hardInputCeiling(),
		ProjectionVersion: state.Projection.ProjectionVersion,
	}
	for _, msg := range visible {
		if isCompactionSummary(msg) {
			snapshot.SummaryTokens += a.estimatedPromptTokens([]provider.Message{msg})
		}
	}
	snapshot.Headroom = max(0, snapshot.HardInputCeiling-snapshot.ProjectedTokens)
	currentHash := a.contextMaintenanceInputHash(visible)
	if state.LastReceipt != nil {
		receipt := *state.LastReceipt
		snapshot.LastReceipt = &receipt
		if receipt.Status == "applied" && (receipt.Action == "prune" || receipt.Action == "summary") {
			snapshot.LastSavedTokens = receipt.SavedTokens
		}
		// Generation-scoped blocked/failed receipts match contextMaintenanceBlocked.
		if receipt.Status == "blocked" || receipt.Status == "failed" {
			snapshot.Blocked = true
		}
	}
	// Legacy sidecars may only have top-level BlockedInputHash.
	if !snapshot.Blocked && state.BlockedInputHash != "" && state.BlockedInputHash == currentHash {
		snapshot.Blocked = true
	}
	if budget := a.lastAdmission(); budget.WindowTokens > 0 || budget.PromptTokens > 0 || budget.LastRecovery != "" && budget.LastRecovery != contextRecoveryNone {
		snapshot.ContextBudget = &ContextBudgetSnapshot{
			WindowMode: budget.WindowMode, LimitMode: budget.LimitMode, Source: budget.Source,
			WindowTokens: budget.WindowTokens, PromptTokens: budget.PromptTokens,
			AutoOutputTokens: budget.AutoOutputTokens, MaxOutputTokens: budget.MaxOutputTokens,
			RequestedOutputTokens: budget.RequestedOutputTokens, EffectiveOutputTokens: budget.EffectiveOutputTokens,
			ReserveTokens: budget.ReserveTokens, PhysicalRemaining: budget.PhysicalRemaining,
			Clipped: budget.Clipped, LastRecovery: budget.LastRecovery,
			ObservedWindow: budget.ObservedWindow, ObservedPrompt: budget.ObservedPrompt,
			ObservedCompletion: budget.ObservedCompletion,
		}
	}
	return snapshot
}

func stateCheckpointState(runtimeState string, state CompactionState) string {
	if len(state.Projection.Messages) == 0 {
		return "none"
	}
	if runtimeState == "applied" {
		return "applied"
	}
	return "restored"
}
