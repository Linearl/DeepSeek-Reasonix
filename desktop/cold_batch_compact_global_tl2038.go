package main

// tl2038: the Global-view (whole-library) cold-batch compact. One click on
// the Global row compacts every eligible cold session ACROSS THE LIBRARY —
// the same policy and shape the project-scoped tl2001 batch uses, minus the
// project filter. The user's decision (2026-12-05: "4. Global 也要能一键压缩
// 冷对话，注意并行数限制，不要一次全唤醒") adds one tl2001 did not need:
// with a whole library the candidate count is unbounded, so the batch is
// dispatched in DISCRETE WAVES — at most coldBatchCompactMaxConcurrency (5)
// sessions in flight, a pause between waves — instead of the continuous
// semaphore refill, so a 50-session library never wakes more than a wave at
// a time against provider RPM/TPM windows and local headless builds.
//
// Shape discipline (mirrors cold_batch_compact_tl2001.go; this file adds no
// policy of its own):
//   - Eligibility is coldBatchCompactSelection (tl2001's tested function).
//   - Per-session execution is coldBatchCompactOne (tl2001's function):
//     live tabs through their controller, controller-less sessions through a
//     throwaway headless build; nothing here writes transcript bytes.
//   - Skips and failures land in the same result list with reasons; the
//     terminal summary rides the same coldBatchCompact:done event, so the
//     existing ProjectTree toast shows the Global summary with zero extra
//     listener wiring.
//   - Serving model (tl2036 R4 口径, decided 2026-12-05 but not yet merged
//     when this landed): an unarmed compact model is NOT a door refusal on
//     this path — the summaries fall back to the conversation model, which
//     is exactly what agent.compactionDestination already serves when the
//     compact arm is empty. The fallback is logged, never silent.
//     NOTE for the coordination line: tl2001's project-scoped door still
//     refuses until tl2036 merges; the two doors intentionally differ in
//     this window and unify when tl2036 lands (conflict surface declared in
//     the delivery report).
//
// Overlap guard: the same process-wide compactColdSessionsRunning boolean —
// a Global click while a project batch runs (or vice versa) is refused, not
// queued: two whole-library-sized hammerings must never stack.

import (
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/internal/config"
)

const (
	// tl2038 wave sizing: one wave = at most five concurrent summaries (the
	// user-fixed ceiling from tl2001), then a pause before the next wave.
	coldBatchCompactWaveSize = coldBatchCompactMaxConcurrency

	// Default pause between waves (task book: "批间间隔"). Waves already
	// spread load by finishing before the next starts; the pause additionally
	// lets provider per-minute windows and local headless builds drain.
	coldBatchCompactWaveIntervalDefault = 30 * time.Second

	// Env escape hatch for tests and power users (hotCompactHitWarnThreshold
	// precedent: a tunable without a settings surface). "0s" collapses the
	// pause entirely.
	coldBatchCompactWaveIntervalEnv = "REASONIX_COLD_BATCH_WAVE_INTERVAL"
)

// coldBatchCompactWaveInterval reads the between-waves pause: the default,
// or a non-negative duration from the env override (anything unparsable or
// negative falls back to the default — never a silently zero or huge pause).
func coldBatchCompactWaveInterval() time.Duration {
	raw := strings.TrimSpace(os.Getenv(coldBatchCompactWaveIntervalEnv))
	if raw == "" {
		return coldBatchCompactWaveIntervalDefault
	}
	if d, err := time.ParseDuration(raw); err == nil && d >= 0 {
		return d
	}
	return coldBatchCompactWaveIntervalDefault
}

// runColdBatchCompactWaves processes jobs in discrete waves: each wave is at
// most waveSize jobs run through runColdBatchCapped (so the in-flight peak
// can never exceed coldBatchCompactMaxConcurrency — waveSize above the cap
// is clamped, acceptance 2's hard assertion lives in the clamp plus the
// semaphore), waves run strictly one after another with an interval pause
// between them (acceptance 3: a later wave only starts after the previous
// wave fully completed AND the pause elapsed — logged, so batch traces are
// greppable). Results return in input order; per-session failures never
// abort the batch (tl2001 semantics carried over).
func runColdBatchCompactWaves(jobs []coldBatchJob, waveSize int, interval time.Duration, fn func(coldBatchJob) coldBatchSessionResult) []coldBatchSessionResult {
	if waveSize <= 0 || waveSize > coldBatchCompactMaxConcurrency {
		waveSize = coldBatchCompactMaxConcurrency
	}
	if interval < 0 {
		interval = 0
	}
	results := make([]coldBatchSessionResult, len(jobs))
	if len(jobs) == 0 {
		return results
	}
	totalWaves := (len(jobs) + waveSize - 1) / waveSize
	for start := 0; start < len(jobs); start += waveSize {
		end := start + waveSize
		if end > len(jobs) {
			end = len(jobs)
		}
		wave := jobs[start:end]
		waveIdx := start/waveSize + 1
		slog.Info("desktop: cold batch compact wave start",
			"wave", waveIdx, "totalWaves", totalWaves, "jobs", len(wave),
			"waveInterval", interval.String())
		waveResults := runColdBatchCapped(wave, waveSize, fn)
		copy(results[start:end], waveResults)
		slog.Info("desktop: cold batch compact wave done",
			"wave", waveIdx, "totalWaves", totalWaves)
		// The pause sits BETWEEN waves only — the last wave's summary must not
		// wait an extra interval before the terminal event.
		if end < len(jobs) && interval > 0 {
			time.Sleep(interval)
		}
	}
	return results
}

// globalColdBatchCandidates enumerates the whole library (every catalog
// target directory — the same surface the Global view lists) and applies the
// tl2001 eligibility policy. Skipped sessions emit their progress row here
// (so the frontend sees them while waves still run); eligible ones return as
// jobs. Paths dedupe across targets — a session indexed under both its
// project dir and an open-tab dir is one candidate, not two.
func (a *App) globalColdBatchCandidates(now time.Time, idleHours int, minBytes int64) ([]coldBatchJob, []coldBatchSessionResult) {
	seen := make(map[string]bool)
	var jobs []coldBatchJob
	var preResults []coldBatchSessionResult
	for _, target := range a.sessionCatalogTargets() {
		for _, meta := range a.listSessionsFromDir(target.Path, "") {
			if meta.DeletedAt != 0 {
				continue
			}
			if seen[meta.Path] {
				continue
			}
			seen[meta.Path] = true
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
	}
	return jobs, preResults
}

// CompactColdSessionsGlobal is the wails entry behind the Global context-menu
// item. Same door as the project batch except the model arm (tl2036 R4
// 口径): an unarmed compact model falls back to the conversation model
// instead of refusing — the log line makes the fallback explicit. The batch
// then runs on a background goroutine in waves; progress and the terminal
// summary travel to the frontend as the usual runtime events.
func (a *App) CompactColdSessionsGlobal() error {
	if compactColdSessionsRunning.CompareAndSwap(false, true) == false {
		return fmt.Errorf("compact cold conversations: a batch is already running; wait for its summary")
	}
	cfg, err := config.Load()
	if err != nil || cfg == nil {
		compactColdSessionsRunning.Store(false)
		return fmt.Errorf("compact cold conversations: read settings: %w", err)
	}
	// tl2036 R4 口径: no armed compact model → serve every summary from the
	// conversation model (agent.compactionDestination's empty-arm lane is
	// byte-for-byte that destination). Declared, not silent.
	modelRef := strings.TrimSpace(cfg.CompactModelLive())
	if modelRef == "" {
		slog.Info("desktop: cold batch compact (global) will serve summaries from the conversation model — no compact model configured")
	}
	idleHours := config.ColdBatchCompactEffectiveIdleHours(cfg)
	minBytes := config.ColdBatchCompactEffectiveMinBytes(cfg)
	procutil.GoSafe("coldBatchCompactGlobal", func() {
		defer compactColdSessionsRunning.Store(false)
		a.executeColdBatchCompactGlobal(modelRef, idleHours, minBytes)
	}, a.panicSink)
	return nil
}

// executeColdBatchCompactGlobal runs the whole-library batch: enumerate +
// filter, dispatch in waves under the hard cap, emit the terminal summary
// through the same done event (WorkspaceRoot stays empty on this scope —
// "global" is the absence of a project root, not a missing field).
func (a *App) executeColdBatchCompactGlobal(modelRef string, idleHours int, minBytes int64) {
	started := time.Now()
	now := time.Now()
	jobs, preResults := a.globalColdBatchCandidates(now, idleHours, minBytes)
	slog.Info("desktop: cold batch compact (global) planned",
		"candidates", len(jobs), "skipped", len(preResults),
		"waveSize", coldBatchCompactWaveSize, "waveInterval", coldBatchCompactWaveInterval().String())

	batchUsage := &coldCacheUsageCapture{}
	compactResults := runColdBatchCompactWaves(jobs, coldBatchCompactWaveSize, coldBatchCompactWaveInterval(), func(job coldBatchJob) coldBatchSessionResult {
		result := a.coldBatchCompactOne(job, batchUsage)
		a.emitColdBatchProgress(result)
		return result
	})

	all := append(preResults, compactResults...)
	payload := coldBatchCompactDonePayload{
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
	slog.Info("desktop: cold batch compact (global) finished",
		"model", modelRef,
		"compacted", payload.Compacted, "skipped", payload.Skipped, "failed", payload.Failed,
		"durationMs", payload.DurationMs, "usageRequests", payload.UsageRequests,
		"usagePromptTokens", batchUsage.promptTokens, "usageCompletionTokens", batchUsage.completionTokens)
	a.emitColdBatchDone(payload)
}
