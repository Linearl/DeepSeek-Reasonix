package agent

import (
	"context"
	"log/slog"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// tl1956: hydrate → canonical probe 黑盒段纯观测打点（零行为变更）。
//
// 2026-12-03 实测打开 484 条消息的会话时，open authority verdict → frontend
// hydrate → canonical probe 之间出现 29.5s 零日志黑盒。本文件补齐 agent 侧两条
// 核心读路径的分段计时：
//   - LoadSession / LoadSessionTail / LoadSessionDisplayMessages：拆出 lock、
//     transcript_read（含 materialize/probe/decode 子项）、repair_normalize、
//     repair_migrate、repair_legacy_ids、digest、branch_meta 七段；
//   - LoadProjectionSidecar：拆出 sidecar_read、sidecar_validate、
//     sidecar_persist、rebuild_kick 四段。
//
// 噪音与限频纪律（沿用 tl298 perfWarnGate / tl357 save phases / tl451 history
// slice timing / session_events warnRotateSkipOnce 既有先例）：
//   - 单段达到 slow threshold（默认 500ms）落一条 WARN，带段名与耗时；同路径
//     同段走 SlowSegmentWarnGate 限频（60s 冷却 + 1.1x 恶化重武装），重复不刷屏；
//   - 整段结束落一条汇总行（各段耗时 + total_ms + messages）：慢打开（总耗时或
//     任一段超阈值）走 INFO，正常快速打开降级 DEBUG——默认 INFO 级日志零新增噪音。
const (
	// DefaultSessionOpenSlowSegmentThreshold is the default per-segment duration
	// threshold above which a slow open-path segment emits a WARN log.
	DefaultSessionOpenSlowSegmentThreshold = 500 * time.Millisecond

	// DefaultSessionOpenSummaryInfoThreshold is the default total duration
	// threshold above which an open-path phase summary emits at INFO instead of
	// DEBUG (mirroring tl451 historySliceSlowLogMs).
	DefaultSessionOpenSummaryInfoThreshold = 500 * time.Millisecond

	// DefaultSessionOpenWarnCooldown bounds repeated slow-segment WARNs for the
	// same (path, segment) pair unless latency worsens by at least rearmRatio.
	DefaultSessionOpenWarnCooldown = 60 * time.Second

	sessionOpenWarnRearmRatio = 1.1
	sessionOpenWarnMaxKeys    = 256
)

// Injectable package variables for unit tests only; production code never
// mutates them.
var (
	sessionLoadSlowSegmentThreshold = DefaultSessionOpenSlowSegmentThreshold
	sessionLoadSummaryInfoThreshold = DefaultSessionOpenSummaryInfoThreshold
	sessionLoadNow                  = time.Now
	loadCompactionStateFn           = LoadCompactionState

	sessionLoadWarnGate       = NewSlowSegmentWarnGate(DefaultSessionOpenWarnCooldown)
	projectionSidecarWarnGate = NewSlowSegmentWarnGate(DefaultSessionOpenWarnCooldown)
)

// SlowSegmentWarnGate deduplicates and rate-limits slow-segment WARN logs per
// (path, segment) key, matching desktop's perfWarnGate (tl298) and agent's
// warnRotateSkipOnce (tl373):
//   - First slow occurrence always emits (suppressed=0);
//   - Subsequent occurrences within cooldown are suppressed unless elapsedMs
//     worsens by at least 10% (1.1x), so an escalating stall is never hidden;
//   - Suppressed count is carried into the next emission so omitted repeats
//     remain auditable;
//   - Key map is bounded so long-lived processes cannot leak memory.
type SlowSegmentWarnGate struct {
	mu       sync.Mutex
	cooldown time.Duration
	rearm    float64
	maxKeys  int
	memo     map[string]slowSegmentWarnMemo
}

type slowSegmentWarnMemo struct {
	lastMs     int64
	lastAt     time.Time
	suppressed int
}

// NewSlowSegmentWarnGate returns a thread-safe warn rate limiter with the
// given cooldown window.
func NewSlowSegmentWarnGate(cooldown time.Duration) *SlowSegmentWarnGate {
	if cooldown <= 0 {
		cooldown = DefaultSessionOpenWarnCooldown
	}
	return &SlowSegmentWarnGate{
		cooldown: cooldown,
		rearm:    sessionOpenWarnRearmRatio,
		maxKeys:  sessionOpenWarnMaxKeys,
		memo:     make(map[string]slowSegmentWarnMemo, 16),
	}
}

// Allow reports whether a slow-segment WARN for (path, segment) with elapsedMs
// should be emitted at now. When ok is true, suppressed is the number of
// repeats swallowed since the previous emission.
func (g *SlowSegmentWarnGate) Allow(path, segment string, elapsedMs int64, now time.Time) (ok bool, suppressed int) {
	if g == nil {
		return true, 0
	}
	key := slowSegmentGateKey(path, segment)
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.memo == nil {
		g.memo = make(map[string]slowSegmentWarnMemo, 16)
	}
	if memo, seen := g.memo[key]; seen {
		suppressed = memo.suppressed
		grown := elapsedMs > memo.lastMs && float64(elapsedMs) >= float64(memo.lastMs)*g.rearm
		if now.Sub(memo.lastAt) < g.cooldown && !grown {
			memo.suppressed++
			g.memo[key] = memo
			return false, memo.suppressed
		}
	} else if len(g.memo) >= g.maxKeys {
		// Bounded map: reset when cap is hit (same policy as warnRotateSkipOnce).
		g.memo = make(map[string]slowSegmentWarnMemo, 16)
	}
	g.memo[key] = slowSegmentWarnMemo{lastMs: elapsedMs, lastAt: now}
	return true, suppressed
}

// Reset clears all tracked cooldown entries. Intended for test isolation.
func (g *SlowSegmentWarnGate) Reset() {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.memo = make(map[string]slowSegmentWarnMemo, 16)
	g.mu.Unlock()
}

// slowSegmentGateKey normalizes path purely in-memory (zero syscalls, never
// invokes canonicalSessionSavePath / canonical probe).
func slowSegmentGateKey(path, segment string) string {
	norm := strings.TrimSpace(path)
	if norm != "" {
		norm = filepath.Clean(norm)
		if runtime.GOOS == "windows" {
			norm = strings.ToLower(norm)
		}
	}
	return norm + "\x00" + segment
}

// transcriptReadTimings carries fine-grained sub-phase durations observed
// inside loadSessionTranscriptMode (materialize zst, event-log probe, and
// replay/JSONL decode). Zero-value safe when a reader bypasses the mode helper.
type transcriptReadTimings struct {
	materialize time.Duration
	probe       time.Duration
	decode      time.Duration
}

var sessionLoadSegmentOrder = []string{
	"lock",
	"transcript_read",
	"repair_normalize",
	"repair_migrate",
	"repair_legacy_ids",
	"digest",
	"branch_meta",
}

// sessionLoadTrace collects segmented timings for one LoadSession /
// LoadSessionTail / LoadSessionDisplayMessages call. Nil-receiver safe.
type sessionLoadTrace struct {
	startup   *StartupReads
	mode      string
	path      string
	startedAt time.Time
	durations map[string]time.Duration
	recorded  map[string]bool
	readSub   transcriptReadTimings
}

func (t *sessionLoadTrace) startupContext() context.Context {
	if t == nil {
		return context.Background()
	}
	return t.startup.readContext()
}

func beginSessionLoadTrace(mode, path string) *sessionLoadTrace {
	return &sessionLoadTrace{
		mode:      mode,
		path:      path,
		startedAt: sessionLoadNow(),
		durations: make(map[string]time.Duration, len(sessionLoadSegmentOrder)),
		recorded:  make(map[string]bool, len(sessionLoadSegmentOrder)),
	}
}

// record accumulates d into segment so multiple passes over the same segment
// within one load fold into a single reading (intra-call deduplication).
func (t *sessionLoadTrace) record(segment string, d time.Duration) {
	if t == nil {
		return
	}
	if d < 0 {
		d = 0
	}
	t.durations[segment] += d
	t.recorded[segment] = true
}

func (t *sessionLoadTrace) setReadSubTimings(sub transcriptReadTimings) {
	if t == nil {
		return
	}
	t.readSub.materialize += sub.materialize
	t.readSub.probe += sub.probe
	t.readSub.decode += sub.decode
}

// finish emits rate-limited WARN lines for any segment meeting or exceeding
// sessionLoadSlowSegmentThreshold and one summary line (INFO when slow, DEBUG
// on fast normal loads).
func (t *sessionLoadTrace) finish(messages int, fromEvents, tailTruncated, repaired bool, err error) {
	if t == nil {
		return
	}
	now := sessionLoadNow()
	total := now.Sub(t.startedAt)
	if total < 0 {
		total = 0
	}
	threshold := sessionLoadSlowSegmentThreshold
	if b := t.startup; b != nil {
		b.loads++
		b.loadTime += total
		b.lockWait += t.durations["lock"]
	}
	anySlow := false
	for _, seg := range sessionLoadSegmentOrder {
		if !t.recorded[seg] {
			continue
		}
		d := t.durations[seg]
		if d < threshold {
			continue
		}
		anySlow = true
		elapsedMs := d.Milliseconds()
		if ok, suppressed := sessionLoadWarnGate.Allow(t.path, seg, elapsedMs, now); ok {
			attrs := []any{
				"path", t.path,
				"mode", t.mode,
				"segment", seg,
				"elapsed_ms", elapsedMs,
				"threshold_ms", threshold.Milliseconds(),
				"messages", messages,
			}
			if seg == "transcript_read" {
				attrs = append(attrs,
					"materialize_ms", t.readSub.materialize.Milliseconds(),
					"probe_ms", t.readSub.probe.Milliseconds(),
					"decode_ms", t.readSub.decode.Milliseconds(),
				)
			}
			if suppressed > 0 {
				attrs = append(attrs, "suppressed", suppressed)
			}
			slog.Warn("session: load segment slow", attrs...)
		}
	}
	summaryAttrs := []any{
		"path", t.path,
		"mode", t.mode,
		"messages", messages,
		"from_events", fromEvents,
		"tail_truncated", tailTruncated,
		"repaired", repaired,
		"lock_ms", t.durations["lock"].Milliseconds(),
		"transcript_read_ms", t.durations["transcript_read"].Milliseconds(),
		"materialize_ms", t.readSub.materialize.Milliseconds(),
		"probe_ms", t.readSub.probe.Milliseconds(),
		"decode_ms", t.readSub.decode.Milliseconds(),
		"repair_normalize_ms", t.durations["repair_normalize"].Milliseconds(),
		"repair_migrate_ms", t.durations["repair_migrate"].Milliseconds(),
		"repair_legacy_ids_ms", t.durations["repair_legacy_ids"].Milliseconds(),
		"digest_ms", t.durations["digest"].Milliseconds(),
		"branch_meta_ms", t.durations["branch_meta"].Milliseconds(),
		"total_ms", total.Milliseconds(),
	}
	if err != nil {
		summaryAttrs = append(summaryAttrs, "err", err.Error())
	}
	if anySlow || total >= sessionLoadSummaryInfoThreshold {
		slog.Info("session: load phases", summaryAttrs...)
	} else {
		slog.Debug("session: load phases", summaryAttrs...)
	}
}

var projectionSidecarSegmentOrder = []string{
	"sidecar_read",
	"sidecar_validate",
	"sidecar_persist",
	"rebuild_kick",
}

// projectionSidecarTrace collects segmented timings for one
// LoadProjectionSidecar call (read .context.json, validate/migrate prefix hash,
// persist normalized sidecar, and synchronous rebuild trigger/ContextUsedTokens).
type projectionSidecarTrace struct {
	path      string
	startedAt time.Time
	durations map[string]time.Duration
	recorded  map[string]bool
}

func beginProjectionSidecarTrace(path string) *projectionSidecarTrace {
	return &projectionSidecarTrace{
		path:      path,
		startedAt: sessionLoadNow(),
		durations: make(map[string]time.Duration, len(projectionSidecarSegmentOrder)),
		recorded:  make(map[string]bool, len(projectionSidecarSegmentOrder)),
	}
}

func (t *projectionSidecarTrace) record(segment string, d time.Duration) {
	if t == nil {
		return
	}
	if d < 0 {
		d = 0
	}
	t.durations[segment] += d
	t.recorded[segment] = true
}

func (t *projectionSidecarTrace) finish(outcome string, messages int) {
	if t == nil {
		return
	}
	now := sessionLoadNow()
	total := now.Sub(t.startedAt)
	if total < 0 {
		total = 0
	}
	threshold := sessionLoadSlowSegmentThreshold
	anySlow := false
	for _, seg := range projectionSidecarSegmentOrder {
		if !t.recorded[seg] {
			continue
		}
		d := t.durations[seg]
		if d < threshold {
			continue
		}
		anySlow = true
		elapsedMs := d.Milliseconds()
		if ok, suppressed := projectionSidecarWarnGate.Allow(t.path, seg, elapsedMs, now); ok {
			attrs := []any{
				"path", t.path,
				"outcome", outcome,
				"segment", seg,
				"elapsed_ms", elapsedMs,
				"threshold_ms", threshold.Milliseconds(),
				"messages", messages,
			}
			if suppressed > 0 {
				attrs = append(attrs, "suppressed", suppressed)
			}
			slog.Warn("agent: projection sidecar segment slow", attrs...)
		}
	}
	summaryAttrs := []any{
		"path", t.path,
		"outcome", outcome,
		"messages", messages,
		"sidecar_read_ms", t.durations["sidecar_read"].Milliseconds(),
		"sidecar_validate_ms", t.durations["sidecar_validate"].Milliseconds(),
		"sidecar_persist_ms", t.durations["sidecar_persist"].Milliseconds(),
		"rebuild_kick_ms", t.durations["rebuild_kick"].Milliseconds(),
		"total_ms", total.Milliseconds(),
	}
	if anySlow || total >= sessionLoadSummaryInfoThreshold {
		slog.Info("agent: projection sidecar phases", summaryAttrs...)
	} else {
		slog.Debug("agent: projection sidecar phases", summaryAttrs...)
	}
}
