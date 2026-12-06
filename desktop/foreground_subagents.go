package main

import (

)

// Task 557: the capsule's running-work data plane had two inputs — the active
// controller's background jobs and the other tabs' runtime jobs. A foreground
// (synchronous) sub-agent is neither: it blocks inside the parent turn and is
// never registered as a job, so the capsule badge counted zero while one ran.
//
// This file adds the third source: a process-local registry of running
// foreground sub-agents per tab, maintained from the content-free lifecycle
// telemetry the controller already emits (emitSubagentLifecycle). Lifecycle
// start phases (child_created/child_resume/child_running) add or refresh an
// entry; terminal phases remove it; the turn boundary is the reliable
// end-signal backstop — a foreground sub-agent cannot outlive its turn, so
// TurnStarted/TurnDone clear the tab's entries and an interrupted or
// abnormally ended turn can never leave the count hanging (task 510: stale
// state is worse than no state).
//
// Dedupe is by construction, not by matching keys: background sub-agents
// (task run_in_background, backgrounded fleets) are already represented by
// their job row, and their lifecycle events carry Background=true (set at the
// emit sites in internal/agent), so they never enter this registry.

// ForegroundSubagentView is one running foreground sub-agent for the desktop
// contract. Title is the owning tab's display title (empty when the tab is
// unknown, e.g. a rebound runtime); the frontend shows it as the row origin.
// ParentToolCallID (任务 667) is the dispatch-batch key: children of one
// parallel dispatch share it. The capsule UI ignores it; get_session_status's
// work detail surfaces it as "batch".
type ForegroundSubagentView struct {
	TabID string `json:"tabId"`
	Title string `json:"title,omitempty"`
	Ref   string `json:"ref"`
	// ExecutionID identifies the active run generation for this ref (tl1950).
	ExecutionID string `json:"executionId,omitempty"`
	Name        string `json:"name,omitempty"`
	// Description is the dispatch line the parent model passed with the call
	// (tl1209). Panels prefer it over Name: same-profile children ("ask",
	// "task") are otherwise indistinguishable.
	Description      string `json:"description,omitempty"`
	StartedAt        int64  `json:"startedAt"` // unix milliseconds
	ParentToolCallID string `json:"parentToolCallId,omitempty"`
	// LastActivityAt（tl1447）是子代理最后一次可观测活动的时刻（unix ms）：
	// 登记时（lifecycle 活相）打起点，此后每个带 ref 的进度事件刷新。运行行
	// 的静默时长 = now - LastActivityAt，越阈值即心跳警示徽章（异常先发声）。
	LastActivityAt int64 `json:"lastActivityAt,omitempty"`
}

// foregroundLifecycleAlivePhases are the lifecycle phases that mean "this ref
// is (still) running in the foreground". Anything else — including unknown
// future phases — is never guessed at; the turn-boundary clears are the
// backstop that keeps the count from hanging.
var foregroundLifecycleAlivePhases = map[string]bool{
	"child_created": true,
	"child_resume":  true,
	"child_running": true,
}

// foregroundLifecycleTerminalPhases remove a ref from the registry. Removal
// runs regardless of the Background flag: an unknown ref removal is a no-op,
// and a terminal for a previously-tracked ref must always land.
var foregroundLifecycleTerminalPhases = map[string]bool{
	"child_completed": true,
	"child_partial":   true,
	"child_failed":    true,
	"child_cancelled": true,
}














