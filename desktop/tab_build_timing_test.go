package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func captureTabBuildTimingSlog(t *testing.T, level slog.Level) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: level})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func resetTabBuildTimingState(t *testing.T) {
	t.Helper()
	prevSeg := tabBuildSlowSegmentThreshold
	prevSum := tabBuildSummaryInfoThreshold
	prevNow := tabBuildNow
	tabBuildWarnGate.Reset()
	t.Cleanup(func() {
		tabBuildSlowSegmentThreshold = prevSeg
		tabBuildSummaryInfoThreshold = prevSum
		tabBuildNow = prevNow
		tabBuildWarnGate.Reset()
	})
}

// TestTabBuildTraceSlowSegmentsWarnAndSummarize verifies that slow open-build
// segments emit WARN with segment name & elapsed_ms, and finish emits one INFO
// summary carrying all 10 segments, total_ms, and message count.
func TestTabBuildTraceSlowSegmentsWarnAndSummarize(t *testing.T) {
	resetTabBuildTimingState(t)
	buf := captureTabBuildTimingSlog(t, slog.LevelInfo)

	now := time.Date(2026, 12, 3, 10, 56, 38, 0, time.UTC)
	tabBuildNow = func() time.Time { return now }

	tr := beginTabBuildTrace("tab-daily", "open_build", `C:\sessions\daily.jsonl`)
	tr.setMessages(484)
	tr.record("reconcile", 120*time.Millisecond)
	tr.record("config", 30*time.Millisecond)
	tr.record("prepare", 40*time.Millisecond)
	tr.record("assembly_gate", 0)
	tr.record("boot", 200*time.Millisecond)
	tr.record("session_load", 1800*time.Millisecond)
	tr.record("lease", 10*time.Millisecond)
	tr.record("resume", 950*time.Millisecond)
	tr.record("post_resume", 25*time.Millisecond)
	tr.record("publish", 15*time.Millisecond)
	now = now.Add(3190 * time.Millisecond)
	tr.finish("ok")

	out := buf.String()
	for _, want := range []string{
		"level=WARN",
		`msg="desktop: tab open build segment slow"`,
		"tab=tab-daily",
		"trigger=open_build",
		"segment=session_load elapsed_ms=1800 threshold_ms=500 messages=484",
		"segment=resume elapsed_ms=950 threshold_ms=500 messages=484",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("slow tab build WARN missing %q; log:\n%s", want, out)
		}
	}
	if strings.Contains(out, "segment=boot") || strings.Contains(out, "segment=reconcile") {
		t.Fatalf("sub-threshold segments must not emit WARN; log:\n%s", out)
	}
	for _, want := range []string{
		"level=INFO",
		`msg="desktop: tab open build phases"`,
		"outcome=ok",
		"messages=484",
		"reconcile_ms=120",
		"config_ms=30",
		"prepare_ms=40",
		"assembly_gate_ms=0",
		"boot_ms=200",
		"session_load_ms=1800",
		"lease_ms=10",
		"resume_ms=950",
		"post_resume_ms=25",
		"publish_ms=15",
		"total_ms=3190",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("tab build INFO summary missing %q; log:\n%s", want, out)
		}
	}
}

// TestTabBuildTraceFastZeroNoiseAndDestructiveRed pins zero added noise on fast
// normal opens at INFO level, DEBUG visibility, and destructive-red threshold=0.
func TestTabBuildTraceFastZeroNoiseAndDestructiveRed(t *testing.T) {
	resetTabBuildTimingState(t)

	now := time.Date(2026, 12, 3, 11, 30, 0, 0, time.UTC)
	tabBuildNow = func() time.Time { return now }

	runFast := func() {
		tr := beginTabBuildTrace("tab-fast", "open_build", `C:\sessions\fast.jsonl`)
		tr.setMessages(12)
		tr.record("reconcile", 5*time.Millisecond)
		tr.record("session_load", 15*time.Millisecond)
		tr.record("resume", 20*time.Millisecond)
		now = now.Add(40 * time.Millisecond)
		tr.finish("ok")
	}

	// Default 500ms threshold: zero WARN and zero INFO lines.
	infoBuf := captureTabBuildTimingSlog(t, slog.LevelInfo)
	runFast()
	if got := infoBuf.String(); got != "" {
		t.Fatalf("fast tab open must emit zero INFO/WARN noise; got:\n%s", got)
	}

	// DEBUG level captures the summary.
	debugBuf := captureTabBuildTimingSlog(t, slog.LevelDebug)
	runFast()
	if got := debugBuf.String(); !strings.Contains(got, "level=DEBUG") || !strings.Contains(got, `msg="desktop: tab open build phases"`) {
		t.Fatalf("fast tab open should log DEBUG summary; got:\n%s", got)
	}

	// Destructive-red: setting threshold to 0 causes WARN to fire immediately.
	tabBuildWarnGate.Reset()
	tabBuildSlowSegmentThreshold = 0
	redBuf := captureTabBuildTimingSlog(t, slog.LevelInfo)
	runFast()
	if got := redBuf.String(); !strings.Contains(got, "level=WARN") || !strings.Contains(got, `msg="desktop: tab open build segment slow"`) {
		t.Fatalf("destructive-red check failed: threshold=0 must trigger WARN; got:\n%s", got)
	}
}

// TestTabBuildTraceRateLimitAndIntraCallDedup verifies repeated slow builds on
// the same session are rate-limited and repeated records inside one build fold
// into a single segment WARN.
func TestTabBuildTraceRateLimitAndIntraCallDedup(t *testing.T) {
	resetTabBuildTimingState(t)
	buf := captureTabBuildTimingSlog(t, slog.LevelInfo)

	now := time.Date(2026, 12, 3, 11, 40, 0, 0, time.UTC)
	tabBuildNow = func() time.Time { return now }

	// Intra-call accumulation: two 300ms session_load chunks → 1 WARN (600ms).
	tr1 := beginTabBuildTrace("tab-r", "open_build", `C:\sessions\same.jsonl`)
	tr1.record("session_load", 300*time.Millisecond)
	tr1.record("session_load", 300*time.Millisecond)
	now = now.Add(600 * time.Millisecond)
	tr1.finish("ok")
	if got := strings.Count(buf.String(), `msg="desktop: tab open build segment slow"`); got != 1 {
		t.Fatalf("intra-call dedup WARN count = %d, want 1; log:\n%s", got, buf.String())
	}

	// Cross-call within cooldown: flat 600ms repeats are suppressed.
	now = now.Add(3 * time.Second)
	tr2 := beginTabBuildTrace("tab-r", "open_build", `C:\sessions\same.jsonl`)
	tr2.record("session_load", 600*time.Millisecond)
	now = now.Add(600 * time.Millisecond)
	tr2.finish("ok")
	if got := strings.Count(buf.String(), `msg="desktop: tab open build segment slow"`); got != 1 {
		t.Fatalf("within-cooldown repeat leaked WARN; log:\n%s", buf.String())
	}

	// Past cooldown: emits again with suppressed=1.
	now = now.Add(65 * time.Second)
	tr3 := beginTabBuildTrace("tab-r", "open_build", `C:\sessions\same.jsonl`)
	tr3.record("session_load", 600*time.Millisecond)
	now = now.Add(600 * time.Millisecond)
	tr3.finish("ok")
	out := buf.String()
	if got := strings.Count(out, `msg="desktop: tab open build segment slow"`); got != 2 {
		t.Fatalf("post-cooldown WARN count = %d, want 2; log:\n%s", got, out)
	}
	if !strings.Contains(out, "suppressed=1") {
		t.Fatalf("post-cooldown WARN must report suppressed=1; log:\n%s", out)
	}
}

// TestTabBuildTraceNilSafe ensures nil receiver operations never panic.
func TestTabBuildTraceNilSafe(t *testing.T) {
	var tr *tabBuildTrace
	tr.setPath("x")
	tr.setMessages(5)
	tr.record("boot", time.Second)
	tr.finish("ok")
}
