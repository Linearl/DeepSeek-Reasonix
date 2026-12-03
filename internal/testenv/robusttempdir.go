package testenv

import (
	"os"
	"testing"
	"time"
)

// RobustTempDir is the unified drop-in for t.TempDir whose cleanup retries
// RemoveAll for a short window (tl1986: the flake family's shared helper —
// the desktop/temphelper_test.go and internal/boot/temphelper_test.go copies
// this replaces are the same shape, byte-for-byte semantics).
//
// Why it exists: tests that wire a full Controller (or spawn background
// rebuild/jobs goroutines) can still hold a file under the temp dir for a few
// milliseconds after every assertion passed — a job goroutine draining after
// its context is cancelled, a stats/schema writer flushing, an agent's
// post-invalidation rebuild writing derived files. On Windows that surfaces
// at teardown as "The process cannot access the file ... being used by
// another process"; on Linux a write racing RemoveAll surfaces as "directory
// not empty". Plain t.TempDir turns that teardown race into a red test even
// though every assertion passed (the recurring main-v2 CI flake, evidenced on
// desktop Capabilities/history, boot Controller, and internal/agent tl1644
// diet tests). Retrying absorbs the race; a dir that never frees is logged,
// not fatal, so a genuine leak stays visible without the flake.
//
// Scope discipline (tl1986 non-goals): this is the flake family's helper, not
// a blanket replacement — packages adopt it family by family where a
// background-handle race is plausible.
func RobustTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "reasonix-test-*")
	if err != nil {
		t.Fatalf("testenv.RobustTempDir: %v", err)
	}
	t.Cleanup(func() {
		if rmErr := removeAllRobust(dir); rmErr != nil {
			t.Logf("testenv.RobustTempDir: cleanup did not converge for %s: %v", dir, rmErr)
		}
	})
	return dir
}

// robustRemoveAttempts/Delay bound the teardown retry window at 100×20ms = 2s
// (the 判例 shape): enough to outlive the millisecond-scale handle lag the
// race produces, small enough that a genuine leak costs at most ~2s per dir.
const (
	robustRemoveAttempts = 100
	robustRemoveDelay    = 20 * time.Millisecond
)

// removeAllRobust removes dir, retrying while a background handle still holds
// a file inside it. Returns the last error when the window is exhausted (the
// caller decides log-vs-fail).
func removeAllRobust(dir string) error {
	var rmErr error
	for range robustRemoveAttempts {
		if rmErr = os.RemoveAll(dir); rmErr == nil {
			return nil
		}
		time.Sleep(robustRemoveDelay)
	}
	return rmErr
}
