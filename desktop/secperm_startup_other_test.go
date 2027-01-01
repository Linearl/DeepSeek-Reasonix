//go:build !windows

package main

import "testing"

// Non-windows stub for the Windows DACL inheritance assertion (tl2543): the
// live helper lives in secperm_startup_windows_test.go and the calling test
// hard-skips on non-windows, but the symbol must exist for the untagged
// secperm_startup_test.go to compile on Linux. Mirrors
// hang_suspend_experiment_other_test.go.
func assertChildInheritsProtectedGrants(t *testing.T, child string) {
	t.Helper()
	t.Skip("Windows DACL inheritance assertion")
}
