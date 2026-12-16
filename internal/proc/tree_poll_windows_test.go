//go:build windows

package proc

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func setPollIntervalForTest(t *testing.T, d time.Duration) {
	t.Helper()
	old := defaultTreePollInterval
	defaultTreePollInterval = d
	t.Cleanup(func() { defaultTreePollInterval = old })
}

// tl2258 regression guard: polling is the light Toolhelp-only pass. If a single
// light snapshot ever costs more than the poll interval, the tracker degrades
// into back-to-back enumeration (the tl2258 pre-change failure mode: ~260ms
// snapshot against a 100ms ticker = ~85% of one core per tracked command).
func TestProcessSnapshotFitsPollBudget(t *testing.T) {
	const n = 10
	var sum time.Duration
	for i := 0; i < n; i++ {
		start := time.Now()
		if len(processSnapshot(false)) == 0 {
			t.Fatal("light snapshot returned no processes")
		}
		sum += time.Since(start)
	}
	avg := sum / n
	if avg >= defaultTreePollInterval {
		t.Fatalf("light snapshot avg %v exceeds poll interval %v — polling would run back-to-back", avg, defaultTreePollInterval)
	}
	t.Logf("light snapshot avg over %d rounds: %v (budget %v)", n, avg, defaultTreePollInterval)
}

// A grandchild that spawns between two ticks is invisible to polling: only
// Kill's fresh enumeration can reap it. The first ping blocks cmd.exe for ~1s,
// so the long-lived ping grandchild spawns strictly after TrackTree's initial
// record and long before the first (lengthened) tick. No Job Object is set up
// here — the tracker's own kill pass must do the reaping.
//
// The assertion checks the grandchild's PID directly: cmd.Wait only waits for
// cmd.exe to exit, so it cannot distinguish a dead tree from a live orphaned
// grandchild still holding the pipe.
func TestTreeTrackerKillsGrandchildSpawnedBetweenTicks(t *testing.T) {
	setPollIntervalForTest(t, 5*time.Second)

	cmd := exec.Command("cmd", "/c", "ping", "-n", "2", "127.0.0.1", ">nul", "&", "ping", "-n", "30", "127.0.0.1")
	HideWindow(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	go func() { _, _ = io.Copy(io.Discard, stdout) }()

	tr := TrackTree(cmd)
	defer tr.Stop()

	time.Sleep(1500 * time.Millisecond) // grandchild up, still no tick fired

	// Locate the live long-lived grandchild and prove polling never saw it.
	live := processSnapshot(true)
	root := uint32(cmd.Process.Pid)
	grandchild := uint32(0)
	for _, rec := range descendantRecords(root, live) {
		if rec.pid != root && strings.Contains(rec.exe, "ping") {
			// The 30s ping is the only one alive this late (the 1s first ping exited).
			if rec.hasTimes {
				grandchild = rec.pid
			}
		}
	}
	if grandchild == 0 {
		t.Fatal("no live ping grandchild found at kill time — command chain broke, test precondition invalid")
	}
	tr.mu.Lock()
	_, polled := tr.records[grandchild]
	tr.mu.Unlock()
	if polled {
		t.Fatalf("polling already recorded grandchild pid %d — the between-ticks precondition does not hold", grandchild)
	}

	killed := tr.Kill()
	if killed < 2 {
		t.Fatalf("Kill terminated %d processes, want >=2 (cmd.exe root + between-ticks grandchild)", killed)
	}

	// The between-ticks grandchild must be gone: poll the live table until its
	// PID disappears (same exe, same pid, pid reuse would carry a new creation
	// time — it has a 30s lifetime, so reuse inside this window is implausible).
	gone := false
	deadline := time.After(3 * time.Second)
	for !gone {
		snap := processSnapshot(false)
		cur, ok := snap[grandchild]
		if !ok || !strings.Contains(cur.exe, "ping") {
			gone = true
			break
		}
		select {
		case <-deadline:
			t.Fatalf("grandchild pid %d (%s) still alive after Kill — between-ticks grandchild survived", grandchild, cur.exe)
		case <-time.After(100 * time.Millisecond):
		}
	}
	t.Logf("between-ticks grandchild pid %d reaped by kill-time enumeration (killed=%d)", grandchild, killed)

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done: // cmd.exe reaped too
	case <-time.After(8 * time.Second):
		t.Fatal("cmd.Wait blocked after tracker Kill — root survived")
	}
}

// A long-running launcher whose grandchildren churn (spawn and exit) must not
// accumulate every historical PID: pruning keeps records bounded to the live
// tree, and Stop drops the remainder. Poll cadence is shortened so every ~1s
// ping is observed by several polls before it exits.
func TestTreeTrackerRecordsBoundedAndClearedOnStop(t *testing.T) {
	setPollIntervalForTest(t, 120*time.Millisecond)

	cmd := exec.Command("cmd", "/c", "ping", "-n", "2", "127.0.0.1", ">nul", "&",
		"ping", "-n", "2", "127.0.0.1", ">nul", "&",
		"ping", "-n", "2", "127.0.0.1", ">nul", "&",
		"ping", "-n", "2", "127.0.0.1", ">nul")
	HideWindow(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	tr := TrackTree(cmd)
	defer tr.Stop()

	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()

	sample := func() int {
		tr.mu.Lock()
		defer tr.mu.Unlock()
		return len(tr.records)
	}

	var maxSeen int
	deadline := time.After(15 * time.Second)
loop:
	for {
		select {
		case <-waitDone:
			break loop
		case <-deadline:
			t.Fatal("churn command did not finish within 15s")
		case <-time.After(100 * time.Millisecond):
			if n := sample(); n > maxSeen {
				maxSeen = n
			}
		}
	}
	if maxSeen < 2 {
		t.Fatalf("polls never observed a grandchild (max records=%d) — churn precondition broken", maxSeen)
	}

	// Let the final exited grandchild be pruned, then check the bound.
	time.Sleep(300 * time.Millisecond)
	tr.pollRecord()
	final := sample()
	if final > 3 {
		t.Fatalf("records after churn = %d, want bounded to the live tree (<=3); pruning left historical PIDs behind", final)
	}
	t.Logf("records max during churn=%d, final=%d (4 historical grandchildren exited)", maxSeen, final)

	tr.Stop()
	if n := sample(); n != 0 {
		t.Fatalf("records after Stop = %d, want 0", n)
	}
}

// Polling must not resurrect records after Stop cleared them.
func TestTreeTrackerPollRecordSkippedAfterStop(t *testing.T) {
	cmd := exec.Command("cmd", "/c", "ping", "-n", "5", "127.0.0.1")
	HideWindow(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	}()

	tr := TrackTree(cmd)
	tr.Stop()
	tr.pollRecord() // must be a no-op after Stop

	tr.mu.Lock()
	n := len(tr.records)
	tr.mu.Unlock()
	if n != 0 {
		t.Fatalf("poll after Stop repopulated records (%d), want empty", n)
	}
}

// Cancellation latency must stay bounded by the poll interval plus the retry
// window (acceptance matrix): a healthy cancel goes through the kill-time
// enumeration, so it completes far below the bound regardless of tick cadence.
func TestTrackedCommandCancelLatencyBounded(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cmd := exec.CommandContext(ctx, "cmd", "/c", "ping", "-n", "30", "127.0.0.1")
	HideWindow(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	go func() { _, _ = io.Copy(io.Discard, stdout) }()

	done := make(chan error, 1)
	go func() {
		_, runErr := RunCommand(ctx, cmd, RunOptions{Track: true})
		done <- runErr
	}()
	time.Sleep(700 * time.Millisecond) // tracked tree up, ping grandchild execed

	start := time.Now()
	cancel()
	select {
	case err := <-done:
		latency := time.Since(start)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		if latency > defaultTreePollInterval+8*time.Second {
			t.Fatalf("cancel-to-exit latency %v exceeds interval+retry-window budget %v",
				latency, defaultTreePollInterval+8*time.Second)
		}
		t.Logf("cancel -> command exit latency: %v", latency)
	case <-time.After(10 * time.Second):
		t.Fatal("tracked command did not exit within 10s of cancel")
	}
}

func BenchmarkProcessSnapshotFull(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if len(processSnapshot(true)) == 0 {
			b.Fatal("full snapshot returned no processes")
		}
	}
}

func BenchmarkProcessSnapshotLight(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if len(processSnapshot(false)) == 0 {
			b.Fatal("light snapshot returned no processes")
		}
	}
}
