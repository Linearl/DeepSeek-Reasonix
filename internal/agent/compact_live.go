package agent

// 任务 556: live compaction readout. A compaction pass is an auxiliary
// streaming request whose increments previously had no path to the frontend —
// token counts landed in the post-hoc CompactionTelemetry slog only, so a
// minutes-long compaction rendered as a static "compacting…" placeholder and
// read as a hang. This meter accumulates summarizer output inside the pass
// window (CompactionStarted → Done/abort) and emits throttled
// CompactionProgress events carrying an estimated token count, the cumulative
// tokens/second, and the chunked-fold (done/total) progress.

import (
	"log/slog"
	"math"
	"sync"
	"time"

	"reasonix/internal/event"
)

const (
	// compactionLiveEmitInterval throttles chunk-driven CompactionProgress
	// emissions: at most one per second per pass. Chunks arrive at dozens to
	// hundreds per second, so the gate bounds events by wall-clock duration
	// (≤1/s), never by chunk count — the event-storm guard the acceptance
	// criteria require. Fold-progress changes (rare, bounded by
	// maxChunkedSummaryCalls) bypass this gate so the final N/M always lands.
	compactionLiveEmitInterval = time.Second
	// compactionLiveASCIITokensPerChar and compactionLiveCJKTokensPerChar are
	// the dual-density chars→tokens weights (tl1913 / TPS-B Level 1, replacing
	// the coarse ÷4 fallback). They MUST match the frontend SSOT in
	// desktop/frontend/src/lib/tokenEstimate.ts (ASCII_TOKENS_PER_CHAR /
	// CJK_TOKENS_PER_CHAR); TestCompactionLiveDualDensityMatchesFrontendContract
	// and desktop/frontend/src/__tests__/tl1911-tps-dual-caliber.test.ts parse
	// each other's source files and fail immediately if either side drifts.
	// Contract: docs/superpowers/specs/2026-12-01-tps-dual-caliber-contract.md.
	compactionLiveASCIITokensPerChar = 0.3
	compactionLiveCJKTokensPerChar   = 0.6
	// compactionLiveFloatEpsilon guards floor truncation of exact tenths
	// (e.g. 10*0.3 or chunk sums) against IEEE-754 negative drift like 2.9999999999999996.
	compactionLiveFloatEpsilon = 1e-9
	// compactionLiveTpsMinElapsedMs mirrors the run-strip's ≥500ms guard
	// before showing a tokens/s figure: sub-500ms averages read as noise.
	compactionLiveTpsMinElapsed = 500 * time.Millisecond
)

// isCJKCodePoint classifies whether a Unicode rune belongs to CJK blocks
// (Han ideographs, CJK symbols/punctuation, Hiragana/Katakana, Hangul syllables,
// compatibility ideographs, and fullwidth forms). Must stay identical to
// isCJKCodePoint in desktop/frontend/src/lib/tokenEstimate.ts.
func isCJKCodePoint(r rune) bool {
	return (r >= 0x4e00 && r <= 0x9fff) ||
		(r >= 0x3400 && r <= 0x4dbf) ||
		(r >= 0x3000 && r <= 0x30ff) ||
		(r >= 0xac00 && r <= 0xd7af) ||
		(r >= 0xf900 && r <= 0xfaff) ||
		(r >= 0xff00 && r <= 0xffef) ||
		(r >= 0x20000 && r <= 0x2fa1f)
}

// countDualDensityRunes splits text into non-CJK (ASCII/Latin/symbols) and CJK
// rune counts without retaining any content.
func countDualDensityRunes(text string) (asciiRunes, cjkRunes int) {
	for _, r := range text {
		if isCJKCodePoint(r) {
			cjkRunes++
		} else {
			asciiRunes++
		}
	}
	return asciiRunes, cjkRunes
}

// estimateLiveRawTokensFromCounts computes the unrounded dual-density token
// estimate from accumulated non-CJK and CJK rune counts. Accumulating integer
// rune counts across chunks preserves exact fractional sums without per-chunk
// rounding drift.
func estimateLiveRawTokensFromCounts(asciiRunes, cjkRunes int) float64 {
	if asciiRunes < 0 {
		asciiRunes = 0
	}
	if cjkRunes < 0 {
		cjkRunes = 0
	}
	return float64(asciiRunes)*compactionLiveASCIITokensPerChar +
		float64(cjkRunes)*compactionLiveCJKTokensPerChar
}

// estimateLiveTokensFromCounts converts accumulated non-CJK and CJK rune counts
// into a display-ready integer token count (tl1913 / TPS-B Level 1).
// Floor truncation preserves the wire zero-suppression contract: sub-1-token
// streams (<4 ASCII runes or <2 CJK runes) yield 0 ("not emitted yet").
func estimateLiveTokensFromCounts(asciiRunes, cjkRunes int) int {
	raw := estimateLiveRawTokensFromCounts(asciiRunes, cjkRunes)
	if raw <= 0 {
		return 0
	}
	return int(math.Floor(raw + compactionLiveFloatEpsilon))
}

// estimateLiveTokensFromText is the single Go-side entry point converting live
// streaming text into an estimated token count via dual-density weights.
func estimateLiveTokensFromText(text string) int {
	asciiRunes, cjkRunes := countDualDensityRunes(text)
	return estimateLiveTokensFromCounts(asciiRunes, cjkRunes)
}

// estimateLiveTokensFromRunes is the count-only fallback (ASCII weight) for
// callers that only have a rune count without text content.
func estimateLiveTokensFromRunes(runes int) int {
	return estimateLiveTokensFromCounts(runes, 0)
}

// compactionLiveMeter accumulates one in-flight compaction pass's live
// readout. Zero value is ready; all methods are safe for concurrent use —
// parallel chunked-fold fragments (compactionParallel, 4-way) stream chunks
// into the shared meter, so Tokens is the cross-fragment SUM and TokensPerSec
// the combined throughput of the whole pass, not a single lane.
//
// The meter is deliberately coarse: it never sees transcript content, only
// non-CJK / CJK rune counts, so nothing sensitive rides the progress events.
// compactionRunFrame groups the chunked pass's run-dimension state (tl2370:
// pushed by the run, replaced wholesale).
type compactionRunFrame struct {
	// tl2105b 增量3: per-fragment states of the chunked pass (nil = single-
	// summary pass). lastSegmentsSnapshot suppresses no-change emissions.
	segments             []event.CompactionSegment
	lastSegmentsSnapshot []event.CompactionSegment
	// tl2370: stage + request accounting. Zero = legacy/single-summary pass.
	stage     string
	stats     event.CompactionRunStats
	lastStats event.CompactionRunStats
	lastStage string
}

// compactionEmitFrame groups the throttle bookkeeping (last emitted snapshot
// + wall clock; read only inside the emit gate).
type compactionEmitFrame struct {
	hasLastEmit        bool
	lastEmit           time.Time
	lastEmitASCIIRunes int
	lastEmitCJKRunes   int
	lastEmitDone       int
	lastEmitTotal      int
}

type compactionLiveMeter struct {
	mu      sync.Mutex
	active  bool
	trigger string
	// tl1657: the pass number riding the CompactionStarted event (任务 1021),
	// so Progress emissions and the query face (CompactionLiveState) carry the
	// same pass the frontend card was opened with.
	pass    int
	started time.Time
	// tl1689 补强: the pass's begin wall time — unlike started, it is NOT
	// latched forward by the first chunk (the streaming-window start), so
	// elapsedSinceBegin states the whole pass duration (queue + stream),
	// which is the number the hover card's 耗时 row means.
	beginAt time.Time
	// tl1657: streamStarted latches the FIRST chunk. begin() records the pass
	// open (queue + admission + provider TTFT can sit on it for minutes — the
	// 20261117 09:40 incident: 101s from begin to the first chunk), while the
	// tokens/sec figure must measure the streaming window alone or a queued
	// pass reads as near-zero throughput forever.
	streamStarted bool
	// now is swappable for tests; real code never assigns it.
	now func() time.Time

	asciiRunes int // cumulative non-CJK output runes (ChunkText + ChunkReasoning)
	cjkRunes   int // cumulative CJK output runes (ChunkText + ChunkReasoning)

	// Chunked-fold progress, written by the chunkedFoldSummary callback.
	done, total int

	run compactionRunFrame
	bk  compactionEmitFrame

	emittedCount int // diagnostics/tests: total emissions this pass
}

func (m *compactionLiveMeter) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

// begin opens the metering window for one compaction pass. Called right where
// CompactionStarted is emitted; callers defer stop so every exit path
// (success, abort, panic) closes the window. pass is the 任务 1021 pass number
// the Started event carried (0 = legacy caller without a tracked pass).
func (m *compactionLiveMeter) begin(trigger string, pass int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.active = true
	m.trigger = trigger
	m.pass = pass
	m.started = m.clock()
	m.beginAt = m.started
	m.streamStarted = false
	m.asciiRunes, m.cjkRunes = 0, 0
	m.done, m.total = 0, 0
	m.bk = compactionEmitFrame{}
	m.emittedCount = 0
	m.run = compactionRunFrame{}
}

// stop closes the metering window. Events after stop are impossible: the
// accumulation methods no-op on an inactive meter, so a resolved/aborted card
// can never receive a stale readout.
func (m *compactionLiveMeter) stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.active = false
}

// addOutput accumulates one summarizer stream chunk and reports whether the
// throttle gate admits an emission now. No-op unless a pass is active.
// tl1657: the first chunk also latches the streaming window start — the tps
// denominator must exclude the queue/admission/TTFT stretch before the first
// token (the 20261117 101s-quiet incident).
func (m *compactionLiveMeter) addOutput(text string) bool {
	if text == "" {
		return false
	}
	asciiRunes, cjkRunes := countDualDensityRunes(text)
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.active {
		return false
	}
	if !m.streamStarted {
		m.streamStarted = true
		m.started = m.clock()
	}
	m.asciiRunes += asciiRunes
	m.cjkRunes += cjkRunes
	return m.tryEmitLocked(true)
}

// setFoldProgress records chunked-fold (done/total) progress and reports
// whether an emission is admitted. Fold transitions are inherently bounded
// (≤ maxChunkedSummaryCalls leaves + ≤ one split each), so they bypass the
// 1s gate: the user sees N/M advance immediately and the FINAL N/M is
// guaranteed to be emitted even if no further chunk crosses the gate.
func (m *compactionLiveMeter) setFoldProgress(done, total int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.active {
		return false
	}
	if done == m.done && total == m.total {
		return false
	}
	m.done, m.total = done, total
	return m.tryEmitLocked(false)
}

// setSegments replaces the per-fragment states (tl2105b 增量3) and emits when
// the rendered snapshot changed. Segment transitions are bounded (~3× the
// fragment count), so like fold transitions they bypass the 500ms interval —
// a 段 started/finished must reach the popover without waiting out a tick.
func (m *compactionLiveMeter) setSegments(segs []event.CompactionSegment) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.active {
		return false
	}
	if compactionSegmentsEqual(m.run.segments, segs) {
		return false
	}
	m.run.segments = segs
	return m.tryEmitLocked(false)
}

// setRunStats replaces the pass's stage + request accounting (tl2370) and
// emits when either changed — transitions are bounded, so they bypass the 1s
// interval (a 合并中/待提交 flip must reach the card without waiting a tick).
func (m *compactionLiveMeter) setRunStats(stats event.CompactionRunStats, stage string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.active {
		return false
	}
	if m.run.stats == stats && m.run.stage == stage {
		return false
	}
	m.run.stats, m.run.stage = stats, stage
	return m.tryEmitLocked(false)
}

// compactionSegmentsEqual reports whether two snapshots render identically
// (status/output changes count; identical lists do not).
func compactionSegmentsEqual(a, b []event.CompactionSegment) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// tryEmitLocked applies the admission gate: only changed snapshots emit, and
// chunk-driven changes additionally respect compactionLiveEmitInterval (fold
// transitions pass respectInterval=false — bounded by maxChunkedSummaryCalls,
// they must reach the card immediately, including the final N/M after the
// last fragment). Callers hold m.mu.
//
// tl1657 zero-suppression: an all-invisible snapshot (tokens=0 — sub-1-token
// dual-density total so far, i.e. <4 ASCII runes or <2 CJK runes — and no fold
// progress 0/0) never emits, including as the FIRST emission. The 20261117
// incident's first and only emission was exactly that all-zero shape: it burned
// the throttled slot on a readout every frontend hides anyway (wire contract:
// 0 = "not emitted yet") and the queued pass then stayed silent for its whole
// streaming tail. Once visible, snapshots never regress (rune counts only grow),
// so the plain changed-check takes over.
func (m *compactionLiveMeter) tryEmitLocked(respectInterval bool) bool {
	now := m.clock()
	segmentsChanged := !compactionSegmentsEqual(m.run.segments, m.run.lastSegmentsSnapshot)
	statsChanged := m.run.stats != m.run.lastStats || m.run.stage != m.run.lastStage
	changed := m.asciiRunes != m.bk.lastEmitASCIIRunes || m.cjkRunes != m.bk.lastEmitCJKRunes || m.done != m.bk.lastEmitDone || m.total != m.bk.lastEmitTotal || segmentsChanged || statsChanged
	invisible := estimateLiveTokensFromCounts(m.asciiRunes, m.cjkRunes) == 0 && m.done == 0 && m.total == 0 && len(m.run.segments) == 0 && m.run.stats == (event.CompactionRunStats{}) && m.run.stage == ""
	if !changed || invisible {
		return false
	}
	if respectInterval && m.bk.hasLastEmit && now.Sub(m.bk.lastEmit) < compactionLiveEmitInterval && !segmentsChanged && !statsChanged {
		return false
	}
	m.bk.hasLastEmit = true
	m.bk.lastEmit = now
	m.bk.lastEmitASCIIRunes, m.bk.lastEmitCJKRunes = m.asciiRunes, m.cjkRunes
	m.bk.lastEmitDone, m.bk.lastEmitTotal = m.done, m.total
	m.run.lastSegmentsSnapshot = m.run.segments
	m.run.lastStats, m.run.lastStage = m.run.stats, m.run.stage
	m.emittedCount++
	return true
}

// compactionLiveReadout is a wire-ready snapshot of the meter.
type compactionLiveReadout struct {
	Trigger      string
	Pass         int
	Tokens       int
	TokensPerSec int
	Done         int
	Total        int
	// tl2105b 增量3: per-fragment states; nil = single-summary pass.
	Segments []event.CompactionSegment
	// tl2370: the pass's stage + request accounting (zero value = legacy/
	// single-summary pass).
	Stage string
	Stats event.CompactionRunStats
}

// snapshot renders the current readout. ok is false when no pass is active.
func (m *compactionLiveMeter) snapshot() (compactionLiveReadout, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.active {
		return compactionLiveReadout{}, false
	}
	tokens := estimateLiveTokensFromCounts(m.asciiRunes, m.cjkRunes)
	var tps int
	if elapsed := m.clock().Sub(m.started); elapsed >= compactionLiveTpsMinElapsed && elapsed > 0 {
		tps = int(float64(tokens) / elapsed.Seconds())
	}
	return compactionLiveReadout{
		Trigger:      m.trigger,
		Pass:         m.pass,
		Tokens:       tokens,
		TokensPerSec: tps,
		Done:         m.done,
		Total:        m.total,
		Segments:     m.run.segments,
		Stage:        m.run.stage,
		Stats:        m.run.stats,
	}, true
}

// sealReadout renders the pass's FINAL readout for the seal frame (tl1689):
// the same shape snapshot() returns, with two deltas. ① The tps 500ms live
// noise floor does not apply — the final frame states the pass's real average
// whenever the streaming window is measurable (>0), because a fast pass that
// streamed entirely inside one throttle interval (the 20261118 08:50 shape:
// 26s pass, the ONLY progress frame read tokens=1 tps=0) would otherwise
// never show a throughput figure at all. ② A pass that accumulated nothing
// visible (below the dual-density 1-token floor) seals nothing — the
// zero-suppression contract (wire 0 = "not emitted yet") stays intact. ok is
// false when no pass is active or nothing visible accumulated.
func (m *compactionLiveMeter) sealReadout() (compactionLiveReadout, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	tokens := estimateLiveTokensFromCounts(m.asciiRunes, m.cjkRunes)
	if !m.active || tokens == 0 {
		return compactionLiveReadout{}, false
	}
	var tps int
	if elapsed := m.clock().Sub(m.started); elapsed > 0 {
		tps = int(float64(tokens) / elapsed.Seconds())
	}
	return compactionLiveReadout{
		Trigger:      m.trigger,
		Pass:         m.pass,
		Tokens:       tokens,
		TokensPerSec: tps,
		Done:         m.done,
		Total:        m.total,
		Segments:     m.run.segments,
		Stage:        m.run.stage,
		Stats:        m.run.stats,
	}, true
}

// compactionLiveBegin opens the metering window at a CompactionStarted emit.
// A pass-1 Started also resets the session-cumulative run stats (tl2370): a
// fresh compression session starts its 整次累计 from zero.
func (a *Agent) compactionLiveBegin(trigger string, pass int) {
	a.compactionSessionStatsResetIfNewSession(pass)
	a.compactionLive.begin(trigger, pass)
}

// compactionLiveElapsedMs reports the ACTIVE pass's begin→now wall duration
// (tl1689 补强); 0 when no pass is active — the Done caller runs inside the
// window (before the deferred stop), so the ok Done carries a real duration
// and legacy/missing meters carry 0 (= "not carried", the row hides).
func (a *Agent) compactionLiveElapsedMs() int64 {
	a.compactionLive.mu.Lock()
	defer a.compactionLive.mu.Unlock()
	if !a.compactionLive.active {
		return 0
	}
	elapsed := a.compactionLive.clock().Sub(a.compactionLive.beginAt)
	if elapsed <= 0 {
		return 0
	}
	return int64(elapsed / time.Millisecond)
}

// compactionLiveStop closes the window; callers defer it next to begin so
// Done, aborts, and panics all seal the pass.
func (a *Agent) compactionLiveStop() { a.compactionLive.stop() }

// compactionLiveSeal emits the pass's FINAL progress frame (tl1689) — one
// last CompactionProgress carrying the final tokens/tps readout, bypassing
// the 1s interval gate and the tps 500ms live floor, so a fast pass whose
// whole stream fit inside one throttle window still lands a visible frame
// before Done resolves the card (the 20261118 08:50 26s pass emitted only
// its first frame, tokens=1 tps=0, and the card never showed throughput).
// Callers invoke it immediately BEFORE the pass's CompactionDone emit so
// wire order stays first-frame → … → seal frame → Done; the deferred
// compactionLiveStop then makes any later emission impossible. No-op when
// the pass accumulated nothing visible.
func (a *Agent) compactionLiveSeal() {
	if readout, ok := a.compactionLive.sealReadout(); ok {
		a.emitCompactionLiveProgressFrom(readout)
	}
}

// compactionLiveSegmentsSnapshot returns the in-flight pass's final
// per-fragment states for the failed Done's Segments field (tl2157): the
// failed card keeps the 15/15 完成分段可见 even when the frontend lost the
// pending card (the 20261210 07:52 hydrate-replace shape, where the Done lands
// with no pending card to inherit from). nil when no pass is metering (single
// summary lane / window already closed) — the wire omits the field and the
// frontend keeps its legacy shape. Copy, never alias: the wire face must not
// retain the meter's slice.
func (a *Agent) compactionLiveSegmentsSnapshot() []event.CompactionSegment {
	a.compactionLive.mu.Lock()
	defer a.compactionLive.mu.Unlock()
	if !a.compactionLive.active || len(a.compactionLive.run.segments) == 0 {
		return nil
	}
	out := make([]event.CompactionSegment, len(a.compactionLive.run.segments))
	copy(out, a.compactionLive.run.segments)
	return out
}

// compactionLiveStatsSnapshot returns the in-flight pass's final request
// accounting for the Done events (tl2370): burned sends stay visible on every
// outcome. nil = single-summary pass or nothing dispatched (缺数据=未知).
func (a *Agent) compactionLiveStatsSnapshot() *event.CompactionRunStats {
	a.compactionLive.mu.Lock()
	defer a.compactionLive.mu.Unlock()
	if !a.compactionLive.active || a.compactionLive.run.stats == (event.CompactionRunStats{}) {
		return nil
	}
	stats := a.compactionLive.run.stats
	return &stats
}

// compactionLiveStageSnapshot returns the in-flight pass's current stage for
// the Done events (tl2370). "" = legacy/single-summary pass.
func (a *Agent) compactionLiveStageSnapshot() string {
	a.compactionLive.mu.Lock()
	defer a.compactionLive.mu.Unlock()
	return a.compactionLive.run.stage
}

// CompactionRunning reports whether a compaction pass is in flight. 任务1147:
// the turn-stall watchdog consults it so a silent stretch inside a chunked
// compaction surfaces as a neutral "compaction running" notice instead of the
// "looks stuck, press Stop" warning (a pending summarizer request reads as a
// stall from the liveness tracker's seat, and the user was aborting healthy
// compactions because of it).
func (a *Agent) CompactionRunning() bool {
	if a == nil {
		return false
	}
	a.compactionLive.mu.Lock()
	defer a.compactionLive.mu.Unlock()
	return a.compactionLive.active
}

// CompactionLiveState is the query face for the desktop pending-card
// reconciliation (tl1657): a frontend that attached AFTER the pass opened
// (a resume-triggered compaction racing the webview's first subscription)
// missed CompactionStarted, so every CompactionProgress lands on no pending
// card and is dropped. The frontend polls this once per tab refresh and
// synthesizes the card when Running. All fields are the meter's own readout
// (same values the Progress wire carries).
type CompactionLiveState struct {
	Running      bool
	Trigger      string
	Pass         int
	Tokens       int
	TokensPerSec int
	Done         int
	Total        int
	// tl2105b 增量3: per-fragment states (nil = single-summary pass).
	Segments []event.CompactionSegment
	// tl2370: stage + request accounting — the tab switch-back reconcile
	// rebuilds the card with the same 阶段/计数 rows the live stream carried.
	Stage string
	Stats event.CompactionRunStats
}

// CompactionLiveState snapshots the in-flight pass; Running=false (no pass)
// means there is nothing to reconcile and the caller builds no card — a pass
// that already ended is terminal history, not a live card.
func (a *Agent) CompactionLiveState() CompactionLiveState {
	if a == nil {
		return CompactionLiveState{}
	}
	readout, ok := a.compactionLive.snapshot()
	if !ok {
		return CompactionLiveState{}
	}
	return CompactionLiveState{
		Running:      true,
		Trigger:      readout.Trigger,
		Pass:         readout.Pass,
		Tokens:       readout.Tokens,
		TokensPerSec: readout.TokensPerSec,
		Done:         readout.Done,
		Total:        readout.Total,
		Segments:     readout.Segments,
		Stage:        readout.Stage,
		Stats:        readout.Stats,
	}
}

// CompactionLiveBeginForTest / CompactionLiveStopForTest drive the meter
// window directly, same convention as SetSessionReplayLimitsForTest — the
// turn-stall watchdog test (control) needs a live pass without staging a real
// compaction request.
func (a *Agent) CompactionLiveBeginForTest(trigger string) { a.compactionLiveBegin(trigger, 0) }

func (a *Agent) CompactionLiveStopForTest() { a.compactionLiveStop() }

// compactionLiveAddOutput feeds one summarizer chunk into the meter and emits
// a CompactionProgress event when the gate admits it. tl1751: this runs as the
// StreamAuxiliary WithStreamProgress bypass, per chunk AT ARRIVAL (previously
// it ran per chunk at drain time, after the atomicity buffer emptied — the
// 16838 tps fake-readout incident); with no active pass it is a cheap
// mutex-guarded no-op, and runSummaryRequest only runs for compaction
// summarizer requests, so normal turns never reach this path at all. It is
// called from the StreamAuxiliary producer goroutine (same concurrency class
// the parallel chunked-fold fragments already exercise: mutex-guarded meter +
// event.Sync-wrapped sink) and never retains the text — rune count only.
func (a *Agent) compactionLiveAddOutput(text string) {
	if !a.compactionLive.addOutput(text) {
		return
	}
	a.emitCompactionLiveProgress()
}

// compactionLiveFoldProgress feeds chunked-fold N/M progress and emits when
// admitted (every change — see setFoldProgress).
// compactionLiveSetSegments pushes the chunked run's per-fragment states into
// the meter (tl2105b 增量3); the meter owns the emit gate.
func (a *Agent) compactionLiveSetSegments(segs []event.CompactionSegment) {
	a.compactionLive.setSegments(segs)
}

// compactionLiveSetRunStats pushes the chunked run's stage + accounting into
// the meter (tl2370) and emits on admit — stage flips ride no fold-progress
// transition, so unlike setSegments the stats path emits on its own.
func (a *Agent) compactionLiveSetRunStats(stats event.CompactionRunStats, stage string) {
	if !a.compactionLive.setRunStats(stats, stage) {
		return
	}
	a.emitCompactionLiveProgress()
}

func (a *Agent) compactionLiveFoldProgress(done, total int) {
	if !a.compactionLive.setFoldProgress(done, total) {
		return
	}
	a.emitCompactionLiveProgress()
}

// emitCompactionLiveProgress snapshots the meter and emits one
// CompactionProgress event.
func (a *Agent) emitCompactionLiveProgress() {
	readout, ok := a.compactionLive.snapshot()
	if !ok {
		return
	}
	a.emitCompactionLiveProgressFrom(readout)
}

// emitCompactionLiveProgressFrom emits one CompactionProgress event from a
// ready readout (shared by the chunk/fold-driven path and the tl1689 seal
// frame).
func (a *Agent) emitCompactionLiveProgressFrom(readout compactionLiveReadout) {
	// tl1637（tl556 复发诊断打点·证「发没发」）：Emit 前记一行实际下发的
	// 载荷。desktop.log 默认 Info 级，装机即可见；与前端 useController
	// compaction_progress 入口的 "progress received" 行构成三态判读——
	// Go 无本行=Go 侧断 / 有本行前端无 received=wire 断 / 两行都有而 UI 无
	// tokens=写入或渲染断。注意 Progress 事件 wire 上本就不携带 pass
	// （meter 不跟踪 pass），故以 trigger+fold N/M 关联两端。回收候裁：
	// 定位后转正式观测或随诊断件纪律删除。
	slog.Info("agent: compaction progress emit", "trigger", readout.Trigger,
		"pass", readout.Pass,
		"tokens", readout.Tokens, "tokens_per_sec", readout.TokensPerSec,
		"fold_done", readout.Done, "fold_total", readout.Total,
		"stage", readout.Stage, "seg_reqs", readout.Stats.SegmentRequests, "merge_reqs", readout.Stats.MergeRequests)
	a.svc.sink.Emit(event.Event{Kind: event.CompactionProgress, Compaction: event.Compaction{
		Trigger: readout.Trigger, Pass: readout.Pass, Done: readout.Done, Total: readout.Total,
		Tokens: readout.Tokens, TokensPerSec: readout.TokensPerSec,
		Segments: readout.Segments,
		Stage:    readout.Stage, Stats: statsOrWireNil(readout.Stats),
		SessionStats: a.compactionSessionStatsSnapshot(readout.Stats),
	}})
}

// statsOrWireNil maps the meter's zero-value stats to a nil wire face: a
// single-summary pass carries no accounting (the frontend hides the rows
// instead of showing zeros), a chunked pass carries its real counters.
func statsOrWireNil(stats event.CompactionRunStats) *event.CompactionRunStats {
	if stats == (event.CompactionRunStats{}) {
		return nil
	}
	s := stats
	return &s
}

// compactionSessionStatsSnapshot returns the SESSION's cumulative accounting
// including the in-flight pass's current numbers (tl2370): absolute values on
// every event — a replayed event or tab switch-back replaces, never accumulates.
func (a *Agent) compactionSessionStatsSnapshot(current event.CompactionRunStats) *event.CompactionRunStats {
	a.sess.compactionSessionStatsMu.Lock()
	total := a.sess.compactionSessionStatsTotal
	a.sess.compactionSessionStatsMu.Unlock()
	total.PlannedSegments += current.PlannedSegments
	total.SplitCount += current.SplitCount
	total.SegmentRequests += current.SegmentRequests
	total.MergeRequests += current.MergeRequests
	total.RetryRequests += current.RetryRequests
	total.ReusedSegments += current.ReusedSegments
	if total == (event.CompactionRunStats{}) {
		return nil
	}
	return &total
}

// compactionSessionStatsClose adds a finished pass's final stats into the
// session cumulative (tl2370). Called from every Done emit site (ok, failed,
// aborted) — burned requests count even when the pass did not land.
func (a *Agent) compactionSessionStatsClose(stats *event.CompactionRunStats) {
	if stats == nil {
		return
	}
	a.sess.compactionSessionStatsMu.Lock()
	defer a.sess.compactionSessionStatsMu.Unlock()
	a.sess.compactionSessionStatsTotal.PlannedSegments += stats.PlannedSegments
	a.sess.compactionSessionStatsTotal.SplitCount += stats.SplitCount
	a.sess.compactionSessionStatsTotal.SegmentRequests += stats.SegmentRequests
	a.sess.compactionSessionStatsTotal.MergeRequests += stats.MergeRequests
	a.sess.compactionSessionStatsTotal.RetryRequests += stats.RetryRequests
	a.sess.compactionSessionStatsTotal.ReusedSegments += stats.ReusedSegments
}

// compactionSessionStatsResetIfNewSession zeroes the cumulative accounting
// when a FRESH compression session opens (pass 1) (tl2370). Called from
// compactionLiveBegin, which every Started site runs right after emitting.
func (a *Agent) compactionSessionStatsResetIfNewSession(pass int) {
	if pass != 1 {
		return
	}
	a.sess.compactionSessionStatsMu.Lock()
	defer a.sess.compactionSessionStatsMu.Unlock()
	a.sess.compactionSessionStatsTotal = event.CompactionRunStats{}
}
