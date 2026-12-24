package control

import (
	"bytes"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/memory"
	"reasonix/internal/provider"
)

func captureResumeTimingSlog(t *testing.T, level slog.Level) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: level})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func resetResumeTimingState(t *testing.T) {
	t.Helper()
	prevSeg := resumeSlowSegmentThreshold
	prevSum := resumeSummaryInfoThreshold
	prevNow := resumeNow
	resumeWarnGate.Reset()
	t.Cleanup(func() {
		resumeSlowSegmentThreshold = prevSeg
		resumeSummaryInfoThreshold = prevSum
		resumeNow = prevNow
		resumeWarnGate.Reset()
	})
}

func newResumeTimingTestController(t *testing.T, reload func(withDuty bool) string) (*Controller, string) {
	t.Helper()
	ws := t.TempDir()
	userDir := t.TempDir()
	exec := agent.New(nil, nil, agent.NewSession("base prompt"), agent.Options{}, event.Discard)
	c := New(Options{
		Executor:           exec,
		SessionDir:         ws,
		Label:              "test-resume-timing",
		Memory:             memory.Load(memory.Options{CWD: ws, UserDir: userDir}),
		MemorySystemReload: reload,
		Sink:               event.Discard,
	})
	return c, filepath.Join(ws, "resume-timing.jsonl")
}

// TestControllerResumeTimingSlowHostRebuildWarnsAndSummarizes injects a slow
// host-state reload into Controller.Resume and asserts both the per-segment
// WARN (with segment=host_rebuild and elapsed_ms) and the INFO summary line
// carrying all 9 resume segments, total_ms, and messages.
func TestControllerResumeTimingSlowHostRebuildWarnsAndSummarizes(t *testing.T) {
	resetResumeTimingState(t)
	buf := captureResumeTimingSlog(t, slog.LevelInfo)

	now := time.Date(2026, 12, 3, 10, 57, 0, 0, time.UTC)
	resumeNow = func() time.Time { return now }

	c, path := newResumeTimingTestController(t, func(withDuty bool) string {
		now = now.Add(750 * time.Millisecond)
		return "base prompt"
	})
	sess := agent.NewSession("base prompt")
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "hello"})
	sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "world"})

	c.Resume(sess, path)

	out := buf.String()
	for _, want := range []string{
		"level=WARN",
		`msg="controller: resume segment slow"`,
		"segment=host_rebuild",
		"elapsed_ms=750",
		"threshold_ms=500",
		"messages=3",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("slow resume WARN missing %q; log:\n%s", want, out)
		}
	}
	for _, want := range []string{
		"level=INFO",
		`msg="controller: resume phases"`,
		"lock_wait_ms=",
		"set_session_ms=",
		"projection_sidecar_ms=",
		"state_restore_ms=",
		"session_v4_ms=",
		"rebind_aux_ms=",
		"recover_turn_ms=",
		"host_rebuild_ms=750",
		"post_resume_ms=",
		"total_ms=750",
		"messages=3",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("resume INFO summary missing %q; log:\n%s", want, out)
		}
	}
}

// TestControllerResumeTimingFastZeroNoiseAndDestructiveRed confirms a fast
// Resume produces zero WARN and zero resume-phases INFO lines under the 500ms
// default threshold, and turns red when threshold is lowered to 0.
func TestControllerResumeTimingFastZeroNoiseAndDestructiveRed(t *testing.T) {
	resetResumeTimingState(t)

	c, path := newResumeTimingTestController(t, func(withDuty bool) string { return "base prompt" })
	sess := agent.NewSession("base prompt")
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "fast"})

	buf := captureResumeTimingSlog(t, slog.LevelInfo)
	c.Resume(sess, path)
	out := buf.String()
	if strings.Contains(out, "controller: resume segment slow") || strings.Contains(out, "controller: resume phases") {
		t.Fatalf("fast Resume must emit zero WARN/INFO resume-timing noise; got:\n%s", out)
	}

	// Destructive-red check: threshold=0 must fire WARN on the exact same fast Resume.
	resumeWarnGate.Reset()
	resumeSlowSegmentThreshold = 0
	redBuf := captureResumeTimingSlog(t, slog.LevelInfo)
	c.Resume(sess, path)
	if got := redBuf.String(); !strings.Contains(got, "level=WARN") || !strings.Contains(got, `msg="controller: resume segment slow"`) {
		t.Fatalf("destructive-red check failed: threshold=0 must emit resume WARN; got:\n%s", got)
	}
}

// TestControllerResumeTimingRepeatedSlowRateLimited verifies repeated slow
// Resume calls on the same path within cooldown do not flood WARN logs.
func TestControllerResumeTimingRepeatedSlowRateLimited(t *testing.T) {
	resetResumeTimingState(t)
	buf := captureResumeTimingSlog(t, slog.LevelInfo)

	now := time.Date(2026, 12, 3, 11, 20, 0, 0, time.UTC)
	resumeNow = func() time.Time { return now }

	c, path := newResumeTimingTestController(t, func(withDuty bool) string {
		now = now.Add(620 * time.Millisecond)
		return "base prompt"
	})
	sess := agent.NewSession("base prompt")
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "hi"})

	c.Resume(sess, path)
	now = now.Add(2 * time.Second)
	c.Resume(sess, path)
	now = now.Add(2 * time.Second)
	c.Resume(sess, path)

	if got := strings.Count(buf.String(), `msg="controller: resume segment slow"`); got != 1 {
		t.Fatalf("repeated slow Resume WARN count = %d, want 1 (rate-limited); log:\n%s", got, buf.String())
	}
}
