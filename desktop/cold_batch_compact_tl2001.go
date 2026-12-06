package main

// tl2001: the project context-menu "compact cold conversations" batch. One
// click on a project row compacts every eligible cold session under that
// project through the existing compaction chain (manual behavior class,
// trigger label cold_batch), served by the configured compact model (task
// 707) when one is armed.
//
// tl2036 R4 拍板修订: with NO cold compaction model configured the batch no
// longer refuses at the door — it runs directly on the conversation model
// (the agent's cold lane falls back to the conversation destination when
// nothing is armed, compactionDestination). The tl2001 refusal is retired;
// the done summary names the serving model so the fallback is never silent.
//
// Shape discipline:
//   - Filtering/eligibility is the pure coldBatchCompactSelection function
//     (three conditions, reason-coded, table-tested with the two对偶 cases).
//   - Concurrency is the pure runColdBatch编排 function with a hard cap of
//     coldBatchCompactMaxConcurrency (5, user-fixed 2026-12-04: providers
//     throttle RPM/TPM); a failing session neither stops the others nor
//     aborts the batch.
//   - Execution rides the exact same paths the "compact now" button and the
//     task-297 cold-cache loop use — live tabs through their controller,
//     controller-less sessions through a throwaway headless build. This file
//     writes no transcript bytes itself, so the sidecar/projection contract
//     stays untouched (AGENTS.md 纪律 11: zero one-shot migration cost).
//   - Progress/results reach the frontend as runtime events (the
//     eventlog_migration.go pattern): one per completed session plus one
//     terminal summary (compacted N / skipped M / failed K + reasons + the
//     serving model name).

import (
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

)

const (
	coldBatchCompactProgressEvent = "coldBatchCompact:progress"
	coldBatchCompactDoneEvent     = "coldBatchCompact:done"

	// User-fixed ceiling (2026-12-04): providers throttle RPM/TPM, so at most
	// five summary requests run at once; the rest queue behind the semaphore.
	coldBatchCompactMaxConcurrency = 5
)

// cold-batch session statuses, mirrored by the frontend toast.
const (
	coldBatchStatusCompacted = "compacted"
	coldBatchStatusSkipped   = "skipped"
	coldBatchStatusFailed    = "failed"
)

// coldBatchSessionResult is one row of the batch result list: the outcome and
// — for skips and failures — the reason, exactly what the task book's result
// list requires.
type coldBatchSessionResult struct {
	Path        string `json:"path"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	Reason      string `json:"reason,omitempty"`
	BytesBefore int64  `json:"bytesBefore"`
	BytesAfter  int64  `json:"bytesAfter,omitempty"`
	DurationMs  int64  `json:"durationMs,omitempty"`
}

// coldBatchCompactDonePayload is the terminal event: counts, the serving
// model ref ("" = the tl2036 R4 conversation-model fallback — the frontend
// renders it localized), the per-session result list and the batch's
// billable usage (headless passes only — a live tab's usage already lands
// in its own session ledger, same accounting rule as the task-297 loop).
type coldBatchCompactDonePayload struct {
	WorkspaceRoot string                   `json:"workspaceRoot"`
	Compacted     int                      `json:"compacted"`
	Skipped       int                      `json:"skipped"`
	Failed        int                      `json:"failed"`
	Model         string                   `json:"model"`
	DurationMs    int64                    `json:"durationMs"`
	Results       []coldBatchSessionResult `json:"results"`
	UsageRequests int                      `json:"usageRequests"`
}

// coldBatchCompactSelection is the whole eligibility policy in one testable
// function: last activity strictly past the cooldown AND visible context
// strictly above the size floor. The reason string is the skip taxonomy the
// batch result list shows. 对偶 coverage lives in the table test: a huge
// session inside the cooldown window and a tiny session past it are both
// rejected — either condition alone is never sufficient.
func coldBatchCompactSelection(now time.Time, lastActivityAt, sizeBytes int64, idleHours int, minBytes int64) (bool, string) {
	if lastActivityAt <= 0 {
		return false, "no activity stamp"
	}
	if idleHours <= 0 {
		return false, "invalid config"
	}
	if idle := now.Sub(time.UnixMilli(lastActivityAt)); idle <= time.Duration(idleHours)*time.Hour {
		return false, "not idle past the cooldown"
	}
	if sizeBytes < minBytes {
		return false, "context under the size floor"
	}
	return true, "eligible"
}

// coldBatchJob pairs a candidate session with its precomputed size.
type coldBatchJob struct {
	Path          string
	WorkspaceRoot string
	Title         string
	SizeBytes     int64
}

// runColdBatchCapped processes jobs through fn with a hard concurrency cap and
// returns one result per job in input order. A failing session becomes a
// failed row — it never stops the others (acceptance 6). The limit is
// enforced by a weighted semaphore so the peak in-flight count observable in
// provider logs can never exceed it (acceptance 5).
func runColdBatchCapped(jobs []coldBatchJob, limit int, fn func(coldBatchJob) coldBatchSessionResult) []coldBatchSessionResult {
	if limit <= 0 {
		limit = 1
	}
	results := make([]coldBatchSessionResult, len(jobs))
	if len(jobs) == 0 {
		return results
	}
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for i, job := range jobs {
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int, j coldBatchJob) {
			defer wg.Done()
			defer func() { <-sem }()
			results[idx] = fn(j)
		}(i, job)
	}
	wg.Wait()
	return results
}

// compactColdSessionsRunning guards against overlapping batches: one batch at
// a time process-wide (a second click while one runs is refused, not queued —
// the user can re-click after the summary lands).
var compactColdSessionsRunning atomic.Bool











// canonicalColdBatchRoot normalizes a workspace root for identity comparison:
// trim → clean → abs → lowercase. Windows path casing and separator spelling
// must not split one project into two identities (the canonicalTabSessionPath
// convention, minus the session-dir validation this comparison does not need).
func canonicalColdBatchRoot(root string) string {
	root = strings.TrimSpace(root)
	if root == "" {
		return ""
	}
	cleaned := filepath.Clean(root)
	if abs, err := filepath.Abs(cleaned); err == nil {
		cleaned = abs
	}
	return strings.ToLower(cleaned)
}

// sessionDisplayTitle picks the friendliest label for a result row.
func sessionDisplayTitle(meta SessionMeta) string {
	if meta.Title != "" {
		return meta.Title
	}
	if meta.TopicTitle != "" {
		return meta.TopicTitle
	}
	return meta.Preview
}
