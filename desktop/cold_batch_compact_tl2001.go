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
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"reasonix/desktop/internal/desktop/tabcore"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/secrets"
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

// CompactColdSessionsForProject is the wails entry behind the project
// context-menu item. It validates the door conditions synchronously (root,
// readable settings) and hands the batch to a background goroutine; progress
// and the terminal summary travel to the frontend as runtime events.
func (a *App) CompactColdSessionsForProject(workspaceRoot string) error {
	workspaceRoot = canonicalColdBatchRoot(workspaceRoot)
	if workspaceRoot == "" {
		return fmt.Errorf("compact cold conversations: no project workspace root was given")
	}
	if compactColdSessionsRunning.CompareAndSwap(false, true) == false {
		return fmt.Errorf("compact cold conversations: a batch is already running; wait for its summary")
	}
	// Serving model: the armed cold compaction model when one is configured;
	// otherwise the conversation model (tl2036 R4 fallback — the tl2001
	// door refusal is retired). The agent side enforces the same rule: the
	// cold lane's compactionDestination falls back to the conversation
	// destination when nothing is armed, so the batch never blocks on the
	// compact model being unset. modelRef == "" is the explicit fallback
	// marker the done summary renders localized.
	cfg, err := config.Load()
	if err != nil || cfg == nil {
		compactColdSessionsRunning.Store(false)
		return fmt.Errorf("compact cold conversations: read settings: %w", err)
	}
	modelRef := strings.TrimSpace(cfg.CompactModelLive())
	idleHours := config.ColdBatchCompactEffectiveIdleHours(cfg)
	minBytes := config.ColdBatchCompactEffectiveMinBytes(cfg)
	procutil.GoSafe("coldBatchCompact", func() {
		defer compactColdSessionsRunning.Store(false)
		a.executeColdBatchCompact(workspaceRoot, modelRef, idleHours, minBytes)
	}, a.panicSink)
	return nil
}

// executeColdBatchCompact enumerates the project's sessions, filters, and
// compacts the eligible ones under the concurrency cap. Every session lands
// in the result list; progress is emitted per completion, the summary at the
// end. Errors are per-session only — the batch itself cannot fail past this
// point.
func (a *App) executeColdBatchCompact(workspaceRoot, modelRef string, idleHours int, minBytes int64) {
	started := time.Now()
	now := time.Now()
	var jobs []coldBatchJob
	var preResults []coldBatchSessionResult
	for _, meta := range a.ListSessions() {
		if meta.DeletedAt != 0 {
			continue
		}
		if canonicalColdBatchRoot(meta.WorkspaceRoot) != workspaceRoot {
			continue
		}
		size := sessionContextBytes(meta.Path)
		ok, reason := coldBatchCompactSelection(now, meta.LastActivityAt, size, idleHours, minBytes)
		result := coldBatchSessionResult{Path: meta.Path, Title: sessionDisplayTitle(meta), BytesBefore: size}
		if !ok {
			result.Status = coldBatchStatusSkipped
			result.Reason = reason
			preResults = append(preResults, result)
			a.emitColdBatchProgress(result)
			continue
		}
		jobs = append(jobs, coldBatchJob{Path: meta.Path, WorkspaceRoot: meta.WorkspaceRoot, Title: result.Title, SizeBytes: size})
	}

	batchUsage := &coldCacheUsageCapture{}
	compactResults := runColdBatchCapped(jobs, coldBatchCompactMaxConcurrency, func(job coldBatchJob) coldBatchSessionResult {
		result := a.coldBatchCompactOne(job, batchUsage)
		a.emitColdBatchProgress(result)
		return result
	})

	all := append(preResults, compactResults...)
	payload := coldBatchCompactDonePayload{
		WorkspaceRoot: workspaceRoot,
		Model:         modelRef,
		DurationMs:    time.Since(started).Milliseconds(),
		Results:       all,
		UsageRequests: batchUsage.requests,
	}
	for _, r := range all {
		switch r.Status {
		case coldBatchStatusCompacted:
			payload.Compacted++
		case coldBatchStatusSkipped:
			payload.Skipped++
		case coldBatchStatusFailed:
			payload.Failed++
		}
	}
	slog.Info("desktop: cold batch compact finished",
		"workspaceRoot", workspaceRoot, "model", modelRef,
		"compactModelFallback", modelRef == "",
		"compacted", payload.Compacted, "skipped", payload.Skipped, "failed", payload.Failed,
		"durationMs", payload.DurationMs, "usageRequests", payload.UsageRequests,
		"usagePromptTokens", batchUsage.promptTokens, "usageCompletionTokens", batchUsage.completionTokens)
	a.emitColdBatchDone(payload)
}

// coldBatchCompactOne compacts a single eligible session on the same chain as
// the task-297 pass: through the live controller when the session has a tab,
// through a throwaway headless build otherwise. Terminal "nothing foldable"
// outcomes count as skips (already-digested short sessions self-skip here —
// the same class the task book's "已压缩为摘要态的短会话自动跳过" names).
func (a *App) coldBatchCompactOne(job coldBatchJob, usage *coldCacheUsageCapture) coldBatchSessionResult {
	result := coldBatchSessionResult{Path: job.Path, Title: job.Title, BytesBefore: job.SizeBytes}
	started := time.Now()
	_, ctrl := a.controllerForSessionPath(job.Path)
	var err error
	if ctrl != nil {
		err = ctrl.CompactForTrigger(a.ctx, "", agent.CompactionTriggerColdBatch)
	} else {
		err = a.headlessCompactWithTrigger(job.Path, job.WorkspaceRoot, usage, agent.CompactionTriggerColdBatch)
	}
	result.DurationMs = time.Since(started).Milliseconds()
	if err != nil {
		if errors.Is(err, agent.ErrNoFoldableRegion) {
			result.Status = coldBatchStatusSkipped
			result.Reason = "nothing foldable remains (already digested)"
			return result
		}
		result.Status = coldBatchStatusFailed
		// Log boundary redaction mirrors the task-297 loop (418 纪律):
		// provider/config echo text must not leak into logs or events.
		result.Reason = secrets.RedactError(err)
		slog.Warn("desktop: cold batch compact failed for one session",
			"path", job.Path, "durationMs", result.DurationMs, "err", result.Reason)
		return result
	}
	result.Status = coldBatchStatusCompacted
	result.BytesAfter = sessionContextBytes(job.Path)
	return result
}

// emitColdBatchProgress pushes one session row to the frontend; silent when
// no wails context exists (tests, offscreen runs) — the emit seam is the
// replaceable tabcore.RuntimeEventsEmitFallback.
func (a *App) emitColdBatchProgress(result coldBatchSessionResult) {
	if a == nil || a.ctx == nil {
		return
	}
	tabcore.RuntimeEventsEmitFallback(a.ctx, coldBatchCompactProgressEvent, result)
}

func (a *App) emitColdBatchDone(payload coldBatchCompactDonePayload) {
	if a == nil || a.ctx == nil {
		return
	}
	tabcore.RuntimeEventsEmitFallback(a.ctx, coldBatchCompactDoneEvent, payload)
}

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
