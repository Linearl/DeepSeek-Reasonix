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
	"log/slog"
	"os"
	"strings"
	"time"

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






