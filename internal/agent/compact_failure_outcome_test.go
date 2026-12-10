package agent

// 任务 867 验收: a failed compaction pass reaches the UI as a CompactionDone
// event with outcome="failed" and the consecutive-failure counter, instead of
// the summary-less Done the frontend silently dropped.

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"reasonix/internal/event"
)

// A non-transient summarizer failure ends the pass with a visible failed
// outcome. Below the hard ceiling the pressure failure keeps the current view
// by design (rescueOrFail), so the visible failure is the event, not a
// returned error.
func TestFailedCompactionEmitsFailedOutcomeWithAttemptCounter(t *testing.T) {
	sess := foldableSessionOverForce(6)
	// "boom" is not transient-retryable, so one stream error ends the pass.
	a := agentOverForce(t, &fakeProvider{streamErr: errors.New("boom")}, sess)
	var failed []event.Compaction
	a.svc.sink = event.FuncSink(func(e event.Event) {
		if e.Kind == event.CompactionDone && e.Compaction.Outcome == "failed" {
			failed = append(failed, e.Compaction)
		}
	})

	_ = prepareContext(context.Background(), a, CompactionTriggerPressure)
	if len(failed) != 1 {
		t.Fatalf("failed outcomes = %d, want exactly one visible failure", len(failed))
	}
	if failed[0].Attempt != 1 {
		t.Fatalf("first failure attempt = %d, want 1", failed[0].Attempt)
	}
	if failed[0].Reason == "" {
		t.Fatalf("failed reason = empty, want a display-safe classification")
	}
	if failed[0].Summary != "" {
		t.Fatalf("failed outcome summary = %q, want empty", failed[0].Summary)
	}

	// The unchanged view is backed off: the retry gate blocks a second pass on
	// the same input, so no second failure event may fire from the same view.
	_ = prepareContext(context.Background(), a, CompactionTriggerPressure)
	if len(failed) != 1 {
		t.Fatalf("failed outcomes after same-view retry = %d, want still 1 (backoff holds)", len(failed))
	}
}

// Consecutive failures count up 1, 2, ...; emitCompactionSucceeded stamps the
// success outcome and resets the streak, so the next failure reads 1 again.
func TestFailureStreakCountsUpAndResetsOnSuccess(t *testing.T) {
	sess := foldableSessionOverForce(6)
	a := agentOverForce(t, &fakeProvider{reply: "- kept: alpha constraint"}, sess)
	var done []event.Compaction
	a.svc.sink = event.FuncSink(func(e event.Event) {
		if e.Kind == event.CompactionDone && e.Compaction.Outcome != "" {
			done = append(done, e.Compaction)
		}
	})

	a.emitCompactionFailed(CompactionTriggerPressure, errors.New("boom"))
	a.emitCompactionFailed(CompactionTriggerPressure, errCompressStaleContext)
	a.emitCompactionSucceeded(CompactionTriggerPressure, 3, "digest body", "", CompactionTelemetry{})
	a.emitCompactionFailed(CompactionTriggerPressure, errors.New("boom"))

	var attempts []int
	okSeen := false
	for _, c := range done {
		switch c.Outcome {
		case "failed":
			attempts = append(attempts, c.Attempt)
		case "ok":
			okSeen = c.Summary == "digest body" && c.Messages == 3
		}
	}
	if len(attempts) != 3 || attempts[0] != 1 || attempts[1] != 2 || attempts[2] != 1 {
		t.Fatalf("failure attempts = %v, want [1 2 1] — counting up, reset by success", attempts)
	}
	if !okSeen {
		t.Fatalf("success outcome missing or malformed among %+v", done)
	}
	if got := a.sess.compaction.failureStreak.Load(); got != 1 {
		t.Fatalf("final failure streak = %d, want 1", got)
	}
}

// The stale-context CAS rejection — the incident's root cause — classifies as
// a failure whose reason names the discard, not a generic provider error.
func TestStaleContextFailureReasonNamesTheDiscard(t *testing.T) {
	if got := compactionFailureReason(errCompressStaleContext); got == "" || got == "summarizer request failed" {
		t.Fatalf("stale reason = %q, want the dedicated context-changed classification", got)
	}
}

// tl2157: the closed err_type mapping — the failed Done's ErrType carries the
// same class token the telemetry line prints after err_type=. The merge stage
// wins over the truncation sentinel it wraps (the 20261210 08:39 incident's
// err_type=merge), the stale-context race stays "compress" (07:52), and the
// set is closed — unknown chains degrade to "request", nil to "".
func TestFailureErrTypeClosedClassSet(t *testing.T) {
	mergeChain := fmt.Errorf("merge recovery made no progress (%d >= %d tokens): %w",
		40715, 40715, fmt.Errorf("%w: provider reached the output token limit", errSummaryOutputTruncated))
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, ""},
		{"merge stage beats wrapped truncation", fmt.Errorf("%w: %w", errCompactionMergeStage, mergeChain), "merge"},
		{"stale context", errCompressStaleContext, "compress"},
		{"session replaced", errCompactionSessionReplaced, "compress"},
		{"plain truncation", errSummaryOutputTruncated, "summarizer-truncated"},
		{"empty output", errSummaryEmptyOutput, "summarizer-empty"},
		{"checkpoint rejected", errCheckpointRejected, "checkpoint"},
		{"cancelled", context.Canceled, "cancelled"},
		{"unknown degrades to request", errors.New("boom"), "request"},
	}
	for _, tc := range cases {
		if got := compactionFailureErrType(tc.err); got != tc.want {
			t.Fatalf("%s: errType = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// tl2157: the merge sentinel wrap keeps the visible string byte-identical —
// telemetry (`err_type=` + err.Error()) and closed-set reason matching both
// read this string, so the sentinel must only add errors.Is reach.
func TestMergeStageWrapKeepsStringHead(t *testing.T) {
	inner := errors.New("merge recovery made no progress")
	wrapped := fmt.Errorf("%w: %w", errCompactionMergeStage, inner)
	if got, want := wrapped.Error(), "merge: merge recovery made no progress"; got != want {
		t.Fatalf("wrapped string = %q, want %q (byte-identical head)", got, want)
	}
	if !errors.Is(wrapped, errCompactionMergeStage) {
		t.Fatalf("sentinel unreachable via errors.Is")
	}
}

// tl2157: the failed Done carries the metering pass's final per-fragment
// states (so the failed card keeps the 15/15 完成分段可见 even with no
// pending card left to inherit from) and no snapshot when the metering window
// is closed (legacy single-summary lane keeps its nil shape).
func TestFailedDoneCarriesErrTypeAndSegmentSnapshot(t *testing.T) {
	sess := foldableSessionOverForce(6)
	a := agentOverForce(t, &fakeProvider{reply: "- kept: alpha"}, sess)
	var done []event.Compaction
	a.svc.sink = event.FuncSink(func(e event.Event) {
		if e.Kind == event.CompactionDone && e.Compaction.Outcome == "failed" {
			done = append(done, e.Compaction)
		}
	})

	// Metering window open with fragment states — the snapshot rides the Done.
	a.compactionLiveBegin(CompactionTriggerSlash, 1)
	snap := []event.CompactionSegment{{Index: 1, Status: "done", Messages: 12, Tokens: 45600, OutputTokens: 890}}
	if !a.compactionLive.setSegments(snap) {
		t.Fatalf("setSegments rejected the first snapshot")
	}
	a.emitCompactionFailed(CompactionTriggerSlash, fmt.Errorf("%w: %w", errCompactionMergeStage, errors.New("no progress")))
	if len(done) != 1 {
		t.Fatalf("failed outcomes = %d, want 1", len(done))
	}
	if done[0].ErrType != "merge" {
		t.Fatalf("ErrType = %q, want merge", done[0].ErrType)
	}
	if len(done[0].Segments) != 1 || done[0].Segments[0].Index != 1 || done[0].Segments[0].Status != "done" {
		t.Fatalf("Segments = %+v, want the metered snapshot", done[0].Segments)
	}

	// Window closed (single-summary lane) — Segments stay nil, ErrType still
	// classifies; the wire omits both for legacy senders.
	a.compactionLiveStop()
	a.emitCompactionFailed(CompactionTriggerSlash, errSummaryOutputTruncated)
	if len(done) != 2 {
		t.Fatalf("failed outcomes = %d, want 2", len(done))
	}
	if done[1].Segments != nil {
		t.Fatalf("closed-window Segments = %+v, want nil (legacy shape)", done[1].Segments)
	}
	if done[1].ErrType != "summarizer-truncated" {
		t.Fatalf("ErrType = %q, want summarizer-truncated", done[1].ErrType)
	}
}
