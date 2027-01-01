//go:build !windows

package main

import "testing"

// Non-windows stub for spawnForeignLeaseHolder (defined for windows in
// topic_archive_force_test.go): the real helper spawns a second process to
// hold the OS lease and is exercised on windows CI, but untagged callers
// (shutdown_lease_test.go) need the symbol to compile on Linux. Mirrors
// hang_suspend_experiment_other_test.go.
func spawnForeignLeaseHolder(t *testing.T, sessionPath string) func() {
	t.Helper()
	t.Skip("windows-only foreign lease holder")
	return nil
}
