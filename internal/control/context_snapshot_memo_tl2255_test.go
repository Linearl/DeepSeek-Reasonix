package control

import (
	"bytes"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl2255MemoHarness builds a controller over a small real transcript and a
// Debug-level slog capture, so memo computes (misses) are counted from the
// "context snapshot memo compute" Debug lines — the same surface an operator
// reads in the field.
func tl2255MemoHarness(t *testing.T, sessionPath string) (*Controller, *agent.Agent) {
	t.Helper()
	sess := agent.NewSession("system")
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "hello tl2255"})
	// nil provider is the established harness shape (ask_auto_decide_notice_test):
	// the snapshot path only reads session state, it never samples.
	ag := agent.New(nil, tool.NewRegistry(), sess, agent.Options{}, event.Discard)
	c := New(Options{Executor: ag, Sink: event.Discard, SessionPath: sessionPath})
	t.Cleanup(c.Close)
	return c, ag
}

// tl2255CaptureDebug takes over the default slog at Debug level. Call it ONCE
// per test — slog's default is global, so a second takeover would silently
// detach the first buffer.
func tl2255CaptureDebug(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func tl2255ComputeCount(buf *bytes.Buffer) int {
	return strings.Count(buf.String(), "context snapshot memo compute")
}

// TestTL2255ControllerSnapshotMemoSameKeyServesMemo pins acceptance row 1: a
// second read at the same key must NOT recompute — the Debug compute line
// (one per real executor compute) appears exactly once, while both calls
// return identical snapshots.
func TestTL2255ControllerSnapshotMemoSameKeyServesMemo(t *testing.T) {
	c, _ := tl2255MemoHarness(t, filepath.Join(t.TempDir(), "s.jsonl"))
	buf := tl2255CaptureDebug(t)

	first := c.ContextMaintenanceSnapshot()
	second := c.ContextMaintenanceSnapshot()
	if got := tl2255ComputeCount(buf); got != 1 {
		t.Fatalf("compute lines = %d, want 1 (second same-key read recomputed)", got)
	}
	if first != second {
		t.Fatalf("same-key reads diverged: %+v vs %+v", first, second)
	}
}

// TestTL2255ControllerSnapshotMemoKeyMoveRecomputes pins acceptance row 2: an
// append moves the transcript version, so the next read recomputes.
func TestTL2255ControllerSnapshotMemoKeyMoveRecomputes(t *testing.T) {
	c, ag := tl2255MemoHarness(t, filepath.Join(t.TempDir(), "s.jsonl"))
	buf := tl2255CaptureDebug(t)

	c.ContextMaintenanceSnapshot()
	c.ContextMaintenanceSnapshot()
	if got := tl2255ComputeCount(buf); got != 1 {
		t.Fatalf("pre-append compute lines = %d, want 1", got)
	}

	ag.Session().Add(provider.Message{Role: provider.RoleUser, Content: "second turn"})
	c.ContextMaintenanceSnapshot()
	if got := tl2255ComputeCount(buf); got != 2 {
		t.Fatalf("post-append compute lines = %d, want 2 (version bump must recompute)", got)
	}
}

// TestTL2255ControllerSnapshotMemoSingleflight pins acceptance row 5: N
// concurrent same-key callers produce exactly ONE compute. The barrier holds
// every caller until all are ready; the first owner arms the inflight gate
// before computing, so late arrivals wait on the broadcast instead of
// recomputing.
func TestTL2255ControllerSnapshotMemoSingleflight(t *testing.T) {
	c, ag := tl2255MemoHarness(t, filepath.Join(t.TempDir(), "s.jsonl"))
	buf := tl2255CaptureDebug(t)
	// Widen the compute window so every caller piles up before the first
	// compute finishes and stores the memo.
	for i := 0; i < 2000; i++ {
		ag.Session().Add(provider.Message{Role: provider.RoleUser, Content: "filler message to widen the compute window"})
	}

	const callers = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			c.ContextMaintenanceSnapshot()
		}()
	}
	close(start)
	wg.Wait()

	if got := tl2255ComputeCount(buf); got != 1 {
		t.Fatalf("compute lines = %d, want 1 across %d concurrent callers (singleflight broken)", got, callers)
	}
}

// TestTL2255ControllerSnapshotMemoNoCrossController is 破坏即红② (controller
// shape): two controllers over separate executors share nothing, even when
// their version counters and session states look alike — EACH controller must
// run its own compute for its own session (2 lines total, one per session
// path). A shared/global memo would compute once and serve both.
func TestTL2255ControllerSnapshotMemoNoCrossController(t *testing.T) {
	dir := t.TempDir()
	buf := tl2255CaptureDebug(t)
	one := filepath.Join(dir, "one.jsonl")
	two := filepath.Join(dir, "two.jsonl")
	c1, _ := tl2255MemoHarness(t, one)
	c2, _ := tl2255MemoHarness(t, two)

	c1.ContextMaintenanceSnapshot()
	c2.ContextMaintenanceSnapshot()

	logs := buf.String()
	if got := tl2255ComputeCount(buf); got != 2 {
		t.Fatalf("compute lines = %d, want 2 (one per controller; a shared memo would compute once)", got)
	}
	for _, path := range []string{one, two} {
		if !strings.Contains(logs, `"session": `+path) && !strings.Contains(logs, `session=`+path) && !strings.Contains(logs, path) {
			t.Fatalf("compute log missing session %q in:\n%s", path, logs)
		}
	}
}
