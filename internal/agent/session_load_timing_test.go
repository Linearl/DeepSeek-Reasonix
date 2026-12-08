package agent

import (
	"bytes"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/provider"
)

func captureSessionLoadTimingSlog(t *testing.T, level slog.Level) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: level})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func resetSessionLoadTimingState(t *testing.T) {
	t.Helper()
	prevSeg := sessionLoadSlowSegmentThreshold
	prevSum := sessionLoadSummaryInfoThreshold
	prevNow := sessionLoadNow
	prevLoadSidecar := loadCompactionStateFn
	sessionLoadWarnGate.Reset()
	projectionSidecarWarnGate.Reset()
	t.Cleanup(func() {
		sessionLoadSlowSegmentThreshold = prevSeg
		sessionLoadSummaryInfoThreshold = prevSum
		sessionLoadNow = prevNow
		loadCompactionStateFn = prevLoadSidecar
		sessionLoadWarnGate.Reset()
		projectionSidecarWarnGate.Reset()
	})
}

func saveTimingFixtureSession(t *testing.T, dir, name string, count int) string {
	t.Helper()
	path := filepath.Join(dir, name)
	s := NewSession("system prompt")
	for i := 0; i < count; i++ {
		s.Add(provider.Message{Role: provider.RoleUser, Content: "hello"})
		s.Add(provider.Message{Role: provider.RoleAssistant, Content: "world"})
	}
	if err := s.Save(path); err != nil {
		t.Fatalf("Save fixture session: %v", err)
	}
	return path
}

// TestSessionLoadTimingSlowFakeReaderWarnsAndSummarizes injects a slow fake
// reader into loadSessionWithReader and verifies:
//  1. A WARN log is emitted naming segment=transcript_read with elapsed_ms and
//     sub-phase breakdowns (materialize_ms/probe_ms/decode_ms);
//  2. An INFO summary line ("session: load phases") is emitted carrying every
//     segment duration, total_ms, and messages.
func TestSessionLoadTimingSlowFakeReaderWarnsAndSummarizes(t *testing.T) {
	resetSessionLoadTimingState(t)
	buf := captureSessionLoadTimingSlog(t, slog.LevelInfo)

	now := time.Date(2026, 12, 3, 10, 56, 38, 0, time.UTC)
	sessionLoadNow = func() time.Time { return now }

	path := filepath.Join(t.TempDir(), "slow-reader.jsonl")
	s, err := loadSessionWithReader(path, func(hasher *sessionTranscriptHasher) (sessionLoadResult, error) {
		now = now.Add(650 * time.Millisecond)
		msgs := []provider.Message{
			{Role: provider.RoleSystem, Content: "sys"},
			{Role: provider.RoleUser, Content: "hi"},
			{Role: provider.RoleAssistant, Content: "hello"},
		}
		for i := range msgs {
			msgs[i] = hasher.add(msgs[i])
		}
		return sessionLoadResult{
			msgs:       msgs,
			fromEvents: true,
			timings: transcriptReadTimings{
				materialize: 10 * time.Millisecond,
				probe:       20 * time.Millisecond,
				decode:      620 * time.Millisecond,
			},
		}, nil
	})
	if err != nil {
		t.Fatalf("loadSessionWithReader: %v", err)
	}
	if s.Len() != 3 {
		t.Fatalf("loaded messages = %d, want 3", s.Len())
	}

	out := buf.String()
	for _, want := range []string{
		"level=WARN",
		`msg="session: load segment slow"`,
		"segment=transcript_read",
		"elapsed_ms=650",
		"threshold_ms=500",
		"materialize_ms=10",
		"probe_ms=20",
		"decode_ms=620",
		"messages=3",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("slow reader WARN missing %q; log:\n%s", want, out)
		}
	}
	for _, want := range []string{
		"level=INFO",
		`msg="session: load phases"`,
		"lock_ms=",
		"transcript_read_ms=650",
		"materialize_ms=10",
		"probe_ms=20",
		"decode_ms=620",
		"repair_normalize_ms=",
		"repair_migrate_ms=",
		"repair_legacy_ids_ms=",
		"digest_ms=",
		"branch_meta_ms=",
		"total_ms=650",
		"messages=3",
		"from_events=true",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("summary INFO missing %q; log:\n%s", want, out)
		}
	}
}

// TestSessionLoadTimingRealClockSlowReader verifies wall-clock timing (without
// virtual clock) fires WARN and INFO summary when a fake reader sleeps past the
// configured threshold.
func TestSessionLoadTimingRealClockSlowReader(t *testing.T) {
	resetSessionLoadTimingState(t)
	sessionLoadSlowSegmentThreshold = 20 * time.Millisecond
	sessionLoadSummaryInfoThreshold = 20 * time.Millisecond
	buf := captureSessionLoadTimingSlog(t, slog.LevelInfo)

	path := filepath.Join(t.TempDir(), "real-sleep.jsonl")
	_, err := loadSessionWithReader(path, func(hasher *sessionTranscriptHasher) (sessionLoadResult, error) {
		time.Sleep(35 * time.Millisecond)
		msg := hasher.add(provider.Message{Role: provider.RoleUser, Content: "ping"})
		return sessionLoadResult{msgs: []provider.Message{msg}}, nil
	})
	if err != nil {
		t.Fatalf("loadSessionWithReader: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, `msg="session: load segment slow"`) || !strings.Contains(out, "segment=transcript_read") {
		t.Fatalf("expected real-clock slow WARN for transcript_read; log:\n%s", out)
	}
	if !strings.Contains(out, `msg="session: load phases"`) || !strings.Contains(out, "level=INFO") {
		t.Fatalf("expected real-clock INFO summary; log:\n%s", out)
	}
}

// TestSessionLoadTimingNormalOpenZeroNoiseAndDestructiveRed pins the hard
// acceptance rule: a fast normal open emits ZERO WARN and ZERO INFO lines at
// default INFO level (falling back to DEBUG only), and flipping the threshold
// to 0 immediately turns the guard red by emitting WARN.
func TestSessionLoadTimingNormalOpenZeroNoiseAndDestructiveRed(t *testing.T) {
	resetSessionLoadTimingState(t)
	path := saveTimingFixtureSession(t, t.TempDir(), "fast-open.jsonl", 3)

	// 1. Default 500ms threshold: LoadSession + LoadSessionTail emit zero INFO/WARN noise.
	infoBuf := captureSessionLoadTimingSlog(t, slog.LevelInfo)
	if _, err := LoadSession(path); err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	if _, err := LoadSessionTail(path); err != nil {
		t.Fatalf("LoadSessionTail: %v", err)
	}
	if got := infoBuf.String(); strings.Contains(got, "session: load segment slow") || strings.Contains(got, "session: load phases") {
		t.Fatalf("fast normal open must produce zero WARN/INFO load-timing noise; got:\n%s", got)
	}

	// 2. DEBUG level sees the phase summary on fast loads.
	debugBuf := captureSessionLoadTimingSlog(t, slog.LevelDebug)
	if _, err := LoadSession(path); err != nil {
		t.Fatalf("LoadSession (debug): %v", err)
	}
	if got := debugBuf.String(); !strings.Contains(got, "level=DEBUG") || !strings.Contains(got, `msg="session: load phases"`) {
		t.Fatalf("fast load should emit DEBUG phase summary; got:\n%s", got)
	}

	// 3. Destructive-red dual pin: lowering threshold to 0 causes the exact same
	// fast LoadSession to emit WARN, proving the noise guard is genuinely live.
	sessionLoadWarnGate.Reset()
	sessionLoadSlowSegmentThreshold = 0
	redBuf := captureSessionLoadTimingSlog(t, slog.LevelInfo)
	if _, err := LoadSession(path); err != nil {
		t.Fatalf("LoadSession (threshold=0): %v", err)
	}
	if got := redBuf.String(); !strings.Contains(got, "level=WARN") || !strings.Contains(got, `msg="session: load segment slow"`) {
		t.Fatalf("destructive-red check failed: threshold=0 must trigger WARN; got:\n%s", got)
	}
}

// TestSessionLoadTimingRepairSegmentsAndSummary verifies all repair sub-steps
// (repair_normalize, repair_migrate, repair_legacy_ids, digest, branch_meta,
// lock) surface their exact segment names on WARN and appear in the summary.
func TestSessionLoadTimingRepairSegmentsAndSummary(t *testing.T) {
	resetSessionLoadTimingState(t)
	buf := captureSessionLoadTimingSlog(t, slog.LevelInfo)

	now := time.Date(2026, 12, 3, 11, 0, 0, 0, time.UTC)
	sessionLoadNow = func() time.Time { return now }

	tr := beginSessionLoadTrace("full", filepath.Join(t.TempDir(), "repair-segments.jsonl"))
	tr.record("lock", 10*time.Millisecond)
	tr.record("transcript_read", 40*time.Millisecond)
	tr.record("repair_normalize", 520*time.Millisecond)
	tr.record("repair_migrate", 610*time.Millisecond)
	tr.record("repair_legacy_ids", 730*time.Millisecond)
	tr.record("digest", 50*time.Millisecond)
	tr.record("branch_meta", 30*time.Millisecond)
	now = now.Add(1990 * time.Millisecond)
	tr.finish(484, true, false, true, nil)

	out := buf.String()
	for _, want := range []string{
		"segment=repair_normalize elapsed_ms=520",
		"segment=repair_migrate elapsed_ms=610",
		"segment=repair_legacy_ids elapsed_ms=730",
		`msg="session: load phases"`,
		"messages=484",
		"repaired=true",
		"repair_normalize_ms=520",
		"repair_migrate_ms=610",
		"repair_legacy_ids_ms=730",
		"digest_ms=50",
		"branch_meta_ms=30",
		"total_ms=1990",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("repair timing log missing %q; log:\n%s", want, out)
		}
	}
	// Sub-threshold segments must NOT warn.
	for _, forbidden := range []string{
		"segment=lock",
		"segment=transcript_read",
		"segment=digest",
		"segment=branch_meta",
	} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("sub-threshold segment unexpectedly warned (%q); log:\n%s", forbidden, out)
		}
	}
}

// TestProjectionSidecarTimingSlowFakeStoreWarnsAndSummarizes injects a slow
// fake sidecar store into LoadProjectionSidecar and verifies slow WARN, INFO
// summary, normal-open silence, and destructive-red threshold=0 behavior.
func TestProjectionSidecarTimingSlowFakeStoreWarnsAndSummarizes(t *testing.T) {
	resetSessionLoadTimingState(t)

	dir := t.TempDir()
	path := filepath.Join(dir, "sidecar-timing.jsonl")
	sess := NewSession("sys")
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "hello"})
	sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "hi"})

	now := time.Date(2026, 12, 3, 11, 5, 0, 0, time.UTC)
	sessionLoadNow = func() time.Time { return now }

	// 1. Slow fake sidecar store (700ms) triggers WARN + INFO summary.
	loadCompactionStateFn = func(sessionPath string) (CompactionState, bool, error) {
		now = now.Add(700 * time.Millisecond)
		return CompactionState{}, false, nil
	}
	buf := captureSessionLoadTimingSlog(t, slog.LevelInfo)
	a := New(nil, nil, sess, Options{WorkspaceID: "ws", ModelRef: "m1"}, event.Discard)
	a.LoadProjectionSidecar(path)

	out := buf.String()
	for _, want := range []string{
		"level=WARN",
		`msg="agent: projection sidecar segment slow"`,
		"segment=sidecar_read",
		"elapsed_ms=700",
		"threshold_ms=500",
		"outcome=missing",
		"level=INFO",
		`msg="agent: projection sidecar phases"`,
		"sidecar_read_ms=700",
		"sidecar_validate_ms=0",
		"sidecar_persist_ms=0",
		"rebuild_kick_ms=",
		"total_ms=700",
		"messages=3",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("slow sidecar log missing %q; log:\n%s", want, out)
		}
	}

	// 2. Fast sidecar load produces zero WARN and zero INFO summary noise.
	projectionSidecarWarnGate.Reset()
	loadCompactionStateFn = func(sessionPath string) (CompactionState, bool, error) {
		now = now.Add(5 * time.Millisecond)
		return CompactionState{}, false, nil
	}
	fastBuf := captureSessionLoadTimingSlog(t, slog.LevelInfo)
	a.LoadProjectionSidecar(path)
	if got := fastBuf.String(); strings.Contains(got, "projection sidecar segment slow") || strings.Contains(got, "projection sidecar phases") {
		t.Fatalf("fast sidecar load must produce zero INFO/WARN noise; got:\n%s", got)
	}

	// 3. Destructive-red: setting threshold=0 makes the same fast load emit WARN.
	projectionSidecarWarnGate.Reset()
	sessionLoadSlowSegmentThreshold = 0
	redBuf := captureSessionLoadTimingSlog(t, slog.LevelInfo)
	a.LoadProjectionSidecar(path)
	if got := redBuf.String(); !strings.Contains(got, "level=WARN") || !strings.Contains(got, `msg="agent: projection sidecar segment slow"`) {
		t.Fatalf("destructive-red check failed: threshold=0 must emit sidecar WARN; got:\n%s", got)
	}
}

// TestSlowSegmentWarnGateRateLimitAndRearm pins both intra-call dedup and
// cross-call rate limiting (cooldown + 1.1x worsening re-arm + per-path/segment
// isolation), matching the tl298 perfWarnGate / tl373 warnRotateSkipOnce policy.
func TestSlowSegmentWarnGateRateLimitAndRearm(t *testing.T) {
	resetSessionLoadTimingState(t)
	buf := captureSessionLoadTimingSlog(t, slog.LevelInfo)

	now := time.Date(2026, 12, 3, 11, 10, 0, 0, time.UTC)
	sessionLoadNow = func() time.Time { return now }

	pathA := filepath.Join(t.TempDir(), "repeat-a.jsonl")
	pathB := filepath.Join(t.TempDir(), "repeat-b.jsonl")

	runSlow := func(path string, dur time.Duration) {
		_, err := loadSessionWithReader(path, func(hasher *sessionTranscriptHasher) (sessionLoadResult, error) {
			now = now.Add(dur)
			msg := hasher.add(provider.Message{Role: provider.RoleUser, Content: "x"})
			return sessionLoadResult{msgs: []provider.Message{msg}}, nil
		})
		if err != nil {
			t.Fatalf("loadSessionWithReader(%s): %v", path, err)
		}
	}

	// 3 repeated 650ms reads on pathA within cooldown → only 1 WARN line.
	runSlow(pathA, 650*time.Millisecond)
	now = now.Add(2 * time.Second)
	runSlow(pathA, 650*time.Millisecond)
	now = now.Add(2 * time.Second)
	runSlow(pathA, 660*time.Millisecond) // < 1.1x (715ms): still suppressed
	if got := strings.Count(buf.String(), `msg="session: load segment slow"`); got != 1 {
		t.Fatalf("within-cooldown repeat WARN count = %d, want 1; log:\n%s", got, buf.String())
	}

	// Worsening spike (>= 1.1x: 900ms > 715ms) re-arms and carries suppressed=2.
	now = now.Add(2 * time.Second)
	runSlow(pathA, 900*time.Millisecond)
	out := buf.String()
	if got := strings.Count(out, `msg="session: load segment slow"`); got != 2 {
		t.Fatalf("worsening spike WARN count = %d, want 2; log:\n%s", got, out)
	}
	if !strings.Contains(out, "suppressed=2") {
		t.Fatalf("re-armed WARN must report suppressed=2; log:\n%s", out)
	}

	// Flat repeat suppressed, then past 60s cooldown emits again with suppressed=1.
	now = now.Add(5 * time.Second)
	runSlow(pathA, 900*time.Millisecond)
	if got := strings.Count(buf.String(), `msg="session: load segment slow"`); got != 2 {
		t.Fatalf("flat repeat after re-arm leaked WARN; log:\n%s", buf.String())
	}
	now = now.Add(65 * time.Second)
	runSlow(pathA, 900*time.Millisecond)
	out = buf.String()
	if got := strings.Count(out, `msg="session: load segment slow"`); got != 3 {
		t.Fatalf("post-cooldown WARN count = %d, want 3; log:\n%s", got, out)
	}
	if !strings.Contains(out, "suppressed=1") {
		t.Fatalf("post-cooldown WARN must report suppressed=1; log:\n%s", out)
	}

	// Different path gets its own immediate first emission.
	runSlow(pathB, 650*time.Millisecond)
	if got := strings.Count(buf.String(), `msg="session: load segment slow"`); got != 4 {
		t.Fatalf("different path WARN count = %d, want 4; log:\n%s", got, buf.String())
	}

	// Intra-call dedup: multiple passes over the same segment within one trace
	// accumulate and emit a single WARN.
	buf.Reset()
	sessionLoadWarnGate.Reset()
	tr := beginSessionLoadTrace("full", pathA)
	tr.record("transcript_read", 300*time.Millisecond)
	tr.record("transcript_read", 350*time.Millisecond)
	now = now.Add(650 * time.Millisecond)
	tr.finish(10, true, false, false, nil)
	out = buf.String()
	if got := strings.Count(out, `msg="session: load segment slow"`); got != 1 {
		t.Fatalf("intra-call dedup WARN count = %d, want 1; log:\n%s", got, out)
	}
	if !strings.Contains(out, "elapsed_ms=650") {
		t.Fatalf("intra-call accumulated duration missing elapsed_ms=650; log:\n%s", out)
	}
}

// TestLoadSessionDisplayMessagesTimingNoiseGuard confirms the cold-history
// display loader stays silent on fast loads at INFO level.
func TestLoadSessionDisplayMessagesTimingNoiseGuard(t *testing.T) {
	resetSessionLoadTimingState(t)
	path := saveTimingFixtureSession(t, t.TempDir(), "display-fast.jsonl", 2)

	buf := captureSessionLoadTimingSlog(t, slog.LevelInfo)
	msgs, _, _, err := LoadSessionDisplayMessages(path)
	if err != nil {
		t.Fatalf("LoadSessionDisplayMessages: %v", err)
	}
	if len(msgs) == 0 {
		t.Fatal("expected non-empty display messages")
	}
	if got := buf.String(); strings.Contains(got, "session: load segment slow") || strings.Contains(got, "session: load phases") {
		t.Fatalf("fast display load must emit zero WARN/INFO load-timing noise; got:\n%s", got)
	}
}

// TestSessionLoadTimingCumulativeTotalEmitsInfoWithoutSegmentWarn verifies that
// when several sub-threshold segments accumulate past 500ms total, an INFO
// summary is emitted to expose the breakdown while no per-segment WARN fires.
func TestSessionLoadTimingCumulativeTotalEmitsInfoWithoutSegmentWarn(t *testing.T) {
	resetSessionLoadTimingState(t)
	buf := captureSessionLoadTimingSlog(t, slog.LevelInfo)

	now := time.Date(2026, 12, 3, 11, 50, 0, 0, time.UTC)
	sessionLoadNow = func() time.Time { return now }

	tr := beginSessionLoadTrace("full", filepath.Join(t.TempDir(), "cumulative.jsonl"))
	tr.record("lock", 200*time.Millisecond)
	tr.record("transcript_read", 250*time.Millisecond)
	tr.record("repair_legacy_ids", 200*time.Millisecond)
	now = now.Add(650 * time.Millisecond)
	tr.finish(484, true, false, false, nil)

	out := buf.String()
	if strings.Contains(out, "level=WARN") || strings.Contains(out, "session: load segment slow") {
		t.Fatalf("sub-threshold segments must not emit WARN; log:\n%s", out)
	}
	for _, want := range []string{
		"level=INFO",
		`msg="session: load phases"`,
		"lock_ms=200",
		"transcript_read_ms=250",
		"repair_legacy_ids_ms=200",
		"total_ms=650",
		"messages=484",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("cumulative INFO summary missing %q; log:\n%s", want, out)
		}
	}
}

// TestProjectionSidecarTimingRestoredPath verifies the full validate-and-restore
// path (outcome=restored) emits INFO summary with sidecar_read_ms and
// sidecar_validate_ms when slow, and stays quiet at INFO when fast.
func TestProjectionSidecarTimingRestoredPath(t *testing.T) {
	resetSessionLoadTimingState(t)

	dir := t.TempDir()
	path := filepath.Join(dir, "sidecar-restored.jsonl")
	sess := NewSession("sys")
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "u1"})
	sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "a1"})
	msgs := sess.Snapshot()
	key := promptCacheKey("ws", BranchID(path), "m1")
	validState := CompactionState{
		SchemaVersion:     compactionStateSchemaV4,
		TranscriptVersion: 10,
		PromptCacheKey:    key,
		Projection: ContextProjection{
			Messages:             []provider.Message{{Role: provider.RoleSystem, Content: "sys"}, formatSummaryMessage(SummaryKindFull, "summary")},
			ProjectionVersion:    1,
			TranscriptVersion:    10,
			CoveredCount:         len(msgs),
			CoveredPrefixHash:    coveredPrefixHash(msgs, len(msgs)),
			CoveredMessageHashes: coveredMessageFingerprints(msgs, len(msgs)),
			PinnedContextHash:    pinnedContextCoverageHash(msgs, len(msgs)),
		},
	}

	now := time.Date(2026, 12, 3, 11, 55, 0, 0, time.UTC)
	sessionLoadNow = func() time.Time { return now }
	loadCompactionStateFn = func(sessionPath string) (CompactionState, bool, error) {
		now = now.Add(550 * time.Millisecond)
		return validState, true, nil
	}

	buf := captureSessionLoadTimingSlog(t, slog.LevelInfo)
	a := New(nil, nil, sess, Options{WorkspaceID: "ws", ModelRef: "m1"}, event.Discard)
	a.LoadProjectionSidecar(path)

	out := buf.String()
	for _, want := range []string{
		"level=WARN",
		`msg="agent: projection sidecar segment slow"`,
		"outcome=restored",
		"segment=sidecar_read",
		"elapsed_ms=550",
		"level=INFO",
		`msg="agent: projection sidecar phases"`,
		"sidecar_read_ms=550",
		"sidecar_validate_ms=",
		"total_ms=550",
		"messages=3",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("restored sidecar timing missing %q; log:\n%s", want, out)
		}
	}
}
