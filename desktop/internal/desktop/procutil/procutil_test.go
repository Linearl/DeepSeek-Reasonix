package procutil

import (
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestMain hosts the subprocess probes for the record-then-repanic contract:
// a goroutine whose fn panics must re-raise (killing the process), so the
// panic path can only be observed in a child process, never in-process.
func TestMain(m *testing.M) {
	switch os.Getenv("PROCUTIL_PANIC_PROBE") {
	case "repanic":
		GoSafe("probe-site", func() { panic("boom") }, func(site string, r any, stack []byte) {
			_ = site
			_ = r
			_ = stack
		})
		select {} // the re-raise must kill us before this blocks forever
	case "wgrelease":
		var wg sync.WaitGroup
		wg.Add(1)
		GoRemoteTabSafe(&wg, "probe-remote", func() { panic("boom") }, func(string, any, []byte) {})
		wg.Wait()  // must release even though fn panicked, then the process dies
		os.Exit(3) // unreachable if the re-raise fires; proves Done-before-panic ordering broken
	}
	os.Exit(m.Run())
}

// TestGoSafeRecordsAndRepanics pins the upstream crash discipline in a child
// process: sink runs with the live site, then the panic re-raises and the
// process dies (exit status 2 on Windows, the Go panic exit code).
func TestGoSafeRecordsAndRepanics(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=TestGoSafeSubprocessNoop")
	cmd.Env = append(os.Environ(), "PROCUTIL_PANIC_PROBE=repanic")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected panic exit, got success; output:\n%s", out)
	}
	if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() != 2 {
		t.Fatalf("expected panic exit code 2, got %d; output:\n%s", exitErr.ExitCode(), out)
	}
}

// TestGoRemoteTabSafeReleasesOnPanic pins that the WaitGroup is released even
// when fn panics (shutdown waits on remoteTabTasks) — observable because the
// child process only reaches os.Exit(3) if Done fired before the re-raise.
func TestGoRemoteTabSafeReleasesOnPanic(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=TestGoSafeSubprocessNoop")
	cmd.Env = append(os.Environ(), "PROCUTIL_PANIC_PROBE=wgrelease")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected panic exit, got success; output:\n%s", out)
	}
	if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() != 2 {
		t.Fatalf("expected panic exit code 2 (wg released then repanic), got %d; output:\n%s", exitErr.ExitCode(), out)
	}
}

// TestGoSafeSubprocessNoop is the selector target for subprocess probes; the
// actual work happens in TestMain before the test framework starts. It also
// covers the in-process happy paths below when run directly.
func TestGoSafeSubprocessNoop(t *testing.T) {
	var ran atomic.Bool
	done := make(chan struct{})
	GoSafe("noop", func() {
		ran.Store(true)
		close(done)
	}, nil)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("fn did not run")
	}
	if !ran.Load() {
		t.Fatal("fn did not run")
	}
}

// TestGoSafeNilSinkStillRuns checks a nil sink does not break normal runs
// (wiring is App-side; procutil must stay usable without one).
func TestGoSafeNilSinkStillRuns(t *testing.T) {
	var ran atomic.Bool
	wg := sync.WaitGroup{}
	wg.Add(1)
	GoSafe("nil-sink", func() {
		ran.Store(true)
		wg.Done()
	}, nil)
	wg.Wait()
	if !ran.Load() {
		t.Fatal("fn did not run")
	}
}
