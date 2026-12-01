package agent

import (
	"math"
	"time"
	"unicode/utf8"
)

const (
	// TPS heartbeat (tl1912 / #9521): streaming output is sampled in a 3000ms
	// sliding window (aligning with dsh rateWindowMs=3000), excluding
	// inter-delta pauses longer than 300ms from active duration so stalls or
	// tool pauses do not dilute the active generation throughput. Token
	// estimation routes through the Go TPS-A single source of truth
	// (estimateLiveTokensFromRunes in compact_live.go).
	subagentRateWindow         = 3 * time.Second
	subagentRatePauseThreshold = 300 * time.Millisecond
	subagentRateMinActive      = 500 * time.Millisecond
	subagentRateMinInterval    = 1 * time.Second
	subagentRateEmitDelta      = 2 // tok/s change worth re-publishing a status heartbeat
)

// rateSample is one active inter-delta observation inside the sliding window.
type rateSample struct {
	at        time.Time
	runes     int
	activeDur time.Duration
}

// progressRateSampler estimates a child's live streaming output rate (tok/s)
// over a sliding 3s window with >300ms pause exclusion. Rune counting runs at
// the delta receive point so runes trimmed from previews still count as model
// output; rune-to-token conversion delegates to estimateLiveTokensFromRunes
// (the Go-side TPS-A SSOT).
type progressRateSampler struct {
	samples     []rateSample
	lastAt      time.Time
	totalRunes  int
	totalActive time.Duration
}

func (r *progressRateSampler) add(now time.Time, delta string) {
	runes := utf8.RuneCountInString(delta)
	if runes <= 0 {
		return
	}
	r.evict(now)
	if r.lastAt.IsZero() {
		// First chunk anchors the start of an active burst; its own duration
		// includes TTFT and is not measured.
		r.lastAt = now
		return
	}
	gap := now.Sub(r.lastAt)
	if gap < 0 {
		gap = 0
	}
	r.lastAt = now
	if gap > subagentRatePauseThreshold {
		// Pause detected (>300ms): exclude the idle gap and re-anchor the new
		// burst on this chunk without inflating or diluting active throughput.
		return
	}
	if gap == 0 && len(r.samples) > 0 && r.samples[len(r.samples)-1].at.Equal(now) {
		r.samples[len(r.samples)-1].runes += runes
	} else {
		r.samples = append(r.samples, rateSample{at: now, runes: runes, activeDur: gap})
	}
	r.totalRunes += runes
	r.totalActive += gap
}

// evict drops samples older than subagentRateWindow relative to now and
// compacts the slice so long-running sub-agents stay O(window) in memory.
func (r *progressRateSampler) evict(now time.Time) {
	if len(r.samples) == 0 {
		return
	}
	cutoff := now.Add(-subagentRateWindow)
	cut := 0
	for cut < len(r.samples) && r.samples[cut].at.Before(cutoff) {
		r.totalRunes -= r.samples[cut].runes
		r.totalActive -= r.samples[cut].activeDur
		cut++
	}
	if cut == 0 {
		return
	}
	remaining := copy(r.samples, r.samples[cut:])
	clear(r.samples[remaining:])
	r.samples = r.samples[:remaining]
	if remaining == 0 {
		r.totalRunes = 0
		r.totalActive = 0
	}
}

// rate returns the current estimated tokens/sec over the sliding window, or 0
// when active streaming time in the window is below subagentRateMinActive.
func (r *progressRateSampler) rate(now time.Time) int {
	r.evict(now)
	if r.totalActive < subagentRateMinActive || r.totalRunes <= 0 {
		return 0
	}
	tokens := estimateLiveTokensFromRunes(r.totalRunes)
	if tokens <= 0 {
		return 0
	}
	return int(math.Round(float64(tokens) / r.totalActive.Seconds()))
}

// hasActiveWindow reports whether any sample remains inside the sliding window.
func (r *progressRateSampler) hasActiveWindow(now time.Time) bool {
	r.evict(now)
	return len(r.samples) > 0
}

func isSubagentStreamingPhase(phase subagentProgressPhase) bool {
	return phase == subagentPhaseReasoning || phase == subagentPhaseResponding
}

func subagentRateChanged(prev, next int) bool {
	if (prev == 0) != (next == 0) {
		return true
	}
	diff := next - prev
	if diff < 0 {
		diff = -diff
	}
	return diff >= subagentRateEmitDelta
}
