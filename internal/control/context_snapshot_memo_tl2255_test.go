package control

import (
	"bytes"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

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

func TestTL2255SnapshotMemoDifferentKeyOwnersKeepDoneChannelsLocal(t *testing.T) {
	var memo contextSnapshotMemo
	keyA := controllerSnapshotMemoKey{sessionPath: "same-session", compactionGen: 1}
	keyB := controllerSnapshotMemoKey{sessionPath: "same-session", compactionGen: 2}
	current := keyA
	var keyMu sync.Mutex
	currentKey := func() controllerSnapshotMemoKey {
		keyMu.Lock()
		defer keyMu.Unlock()
		return current
	}
	setKey := func(key controllerSnapshotMemoKey) {
		keyMu.Lock()
		current = key
		keyMu.Unlock()
	}
	startedA, startedB := make(chan struct{}), make(chan struct{})
	releaseA, releaseB := make(chan struct{}), make(chan struct{})
	var releaseAOnce, releaseBOnce sync.Once
	releaseAOwner := func() { releaseAOnce.Do(func() { close(releaseA) }) }
	releaseBOwner := func() { releaseBOnce.Do(func() { close(releaseB) }) }
	t.Cleanup(func() {
		releaseAOwner()
		releaseBOwner()
	})
	type outcome struct {
		name  string
		panic any
	}
	outcomes := make(chan outcome, 2)
	call := func(name string, compute func() agent.ContextMaintenanceSnapshot) {
		defer func() { outcomes <- outcome{name: name, panic: recover()} }()
		memo.get(currentKey, compute)
	}
	go call("a", func() agent.ContextMaintenanceSnapshot {
		close(startedA)
		select {
		case <-releaseA:
		case <-time.After(10 * time.Second):
		}
		return agent.ContextMaintenanceSnapshot{}
	})
	select {
	case <-startedA:
	case <-time.After(5 * time.Second):
		t.Fatal("owner a did not start computing")
	}
	memo.mu.Lock()
	ownerDoneA := memo.done
	memo.mu.Unlock()
	setKey(keyB)
	go call("b", func() agent.ContextMaintenanceSnapshot {
		close(startedB)
		select {
		case <-releaseB:
		case <-time.After(10 * time.Second):
		}
		return agent.ContextMaintenanceSnapshot{}
	})
	select {
	case <-startedB:
	case <-time.After(5 * time.Second):
		t.Fatal("owner b did not start computing")
	}
	memo.mu.Lock()
	ownerDoneB := memo.done
	memo.mu.Unlock()
	if ownerDoneA == ownerDoneB {
		t.Fatal("different-key owners shared a done channel")
	}

	releaseAOwner()
	var first outcome
	select {
	case first = <-outcomes:
	case <-time.After(5 * time.Second):
		t.Fatal("owner a did not finish after release")
	}
	if first.panic != nil {
		t.Fatalf("first owner %s panicked: %v", first.name, first.panic)
	}
	if first.name != "a" {
		t.Fatalf("first completion = %s, want owner a", first.name)
	}
	select {
	case <-ownerDoneA:
	default:
		t.Error("owner a returned before closing its own done channel")
	}
	select {
	case <-ownerDoneB:
		t.Error("owner a closed owner b's done channel")
	default:
	}
	// A's completion must not release or clear B's in-flight owner state.
	memo.mu.Lock()
	stillB := memo.computing && memo.inflightKey == keyB
	memo.mu.Unlock()

	releaseBOwner()
	var second outcome
	select {
	case second = <-outcomes:
	case <-time.After(5 * time.Second):
		t.Fatal("owner b did not finish after release")
	}
	if !stillB {
		t.Error("owner a cleared owner b's in-flight state")
	}
	if second.panic != nil {
		t.Fatalf("second owner %s panicked: %v", second.name, second.panic)
	}
	if second.name != "b" {
		t.Fatalf("second completion = %s, want owner b", second.name)
	}
	if snap, ok := memo.lookup(keyB); !ok {
		t.Fatal("current owner did not publish its matching key")
	} else if snap != (agent.ContextMaintenanceSnapshot{}) {
		t.Fatalf("published snapshot = %+v, want zero-value test snapshot", snap)
	}
}

func TestTL2255SnapshotMemoWaiterRefreshesKeyAfterOwnerCompletes(t *testing.T) {
	var memo contextSnapshotMemo
	keyA := controllerSnapshotMemoKey{sessionPath: "same-session", compactionGen: 1}
	keyB := controllerSnapshotMemoKey{sessionPath: "same-session", compactionGen: 2}
	current := keyA
	var keyMu sync.Mutex
	setKey := func(key controllerSnapshotMemoKey) {
		keyMu.Lock()
		current = key
		keyMu.Unlock()
	}

	// Seed a deterministic in-flight A owner, then make B the current key and
	// publish B before releasing A. A's waiter must refresh to B and use the
	// memo instead of starting a stale A compute.
	ownerDone := make(chan struct{})
	memo.computing = true
	memo.inflightKey = keyA
	memo.done = ownerDone
	setKey(keyB)
	memo.armed = true
	memo.key = keyB
	memo.snap = agent.ContextMaintenanceSnapshot{CanonicalTokens: 42}

	keyRead := make(chan struct{})
	var reads int
	waiterKey := func() controllerSnapshotMemoKey {
		reads++
		if reads == 1 {
			close(keyRead)
			return keyA
		}
		keyMu.Lock()
		defer keyMu.Unlock()
		return current
	}
	type result struct {
		snap agent.ContextMaintenanceSnapshot
	}
	got := make(chan result, 1)
	computeCalled := make(chan struct{}, 1)
	go func() {
		snap := memo.get(waiterKey, func() agent.ContextMaintenanceSnapshot {
			computeCalled <- struct{}{}
			return agent.ContextMaintenanceSnapshot{}
		})
		got <- result{snap: snap}
	}()
	select {
	case <-keyRead:
	case <-time.After(5 * time.Second):
		t.Fatal("waiter did not capture the old key")
	}
	// Whether the goroutine reaches the receive before or after this close, it
	// sees the established A owner broadcast and then refreshes its key.
	close(ownerDone)
	var res result
	select {
	case res = <-got:
	case <-time.After(5 * time.Second):
		// If key refresh regresses, the waiter can spin on the already-closed
		// A channel. Clear that synthetic owner so the goroutine can exit.
		memo.mu.Lock()
		memo.computing = false
		memo.mu.Unlock()
		select {
		case <-got:
		case <-time.After(time.Second):
		}
		t.Fatal("waiter did not return after owner broadcast")
	}
	if res.snap.CanonicalTokens != 42 {
		t.Fatalf("waiter snapshot = %+v, want current-key memo", res.snap)
	}
	select {
	case <-computeCalled:
		t.Fatal("waiter recomputed after key moved")
	default:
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
