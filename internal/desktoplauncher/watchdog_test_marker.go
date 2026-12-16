package desktoplauncher

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"reasonix/internal/plannedexit"
)

// Task 876 (tl2259 收编): the launcher must vouch for a planned handoff (a
// fresh planned-exit registration from the same PID) and keep reporting
// genuine deaths. The vouch reads the single planned-exit registry — the old
// update-restart-marker peek is gone. Isolation: REASONIX_HOME overrides
// MemoryUserDir (internal/config/paths.go).
func TestSuperviseMarkerVouches(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)

	register := func(t *testing.T, pid int, age time.Duration, reason string) {
		t.Helper()
		// The clock seam is injected ONLY for the write and restored
		// immediately — later Vouch calls must judge TTL on the real clock.
		if err := plannedexit.SetClockForTest(time.Now().Add(-age)); err != nil {
			t.Fatal(err)
		}
		err := plannedexit.RegisterForPID(pid, reason, "")
		if restoreErr := plannedexit.SetClockForTest(time.Time{}); restoreErr != nil {
			t.Fatal(restoreErr)
		}
		if err != nil {
			t.Fatal(err)
		}
	}

	// Fresh registration from the dead PID: vouch (planned handoff).
	register(t, 4242, time.Minute, "update_publish")
	if !supervisePlannedExitVouches(4242) {
		t.Fatal("a fresh same-PID registration must vouch for a planned handoff")
	}
	// Another PID's registration: never vouch.
	if supervisePlannedExitVouches(9999) {
		t.Fatal("a different PID must never vouch")
	}
	// Stale registration (beyond the registry TTL): no vouch.
	register(t, 4242, 15*time.Minute, "update_publish")
	if supervisePlannedExitVouches(4242) {
		t.Fatal("a stale registration must not vouch")
	}
	// Missing registry (plain crash): no vouch.
	if err := os.Remove(filepath.Join(plannedexit.Dir(), "planned-exits.json")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if supervisePlannedExitVouches(4242) {
		t.Fatal("without a registration nothing may vouch")
	}
	// Degenerate PID: can never vouch by construction.
	register(t, 4242, time.Minute, "quit")
	if supervisePlannedExitVouches(0) {
		t.Fatal("a non-positive PID must never vouch")
	}
	// Peek must NOT consume: the successor's disposition needs the same
	// registration when the relaunched desktop boots.
	if !supervisePlannedExitVouches(4242) || !supervisePlannedExitVouches(4242) {
		t.Fatal("the launcher peek must be repeatable (consume-once is the desktop disposition's business)")
	}
}
