package main

import (
	"testing"

	"reasonix/internal/testenv"
)

// robustTempDir keeps the package-wide helper name (dozens of call sites) but
// delegates to the unified implementation (tl1986): same retry shape as the
// original local copy — the Capabilities/history tests wire a Controller and
// isolate the user-config tree under a temp dir; at teardown a background
// resource can still hold a file under it for a few milliseconds after Close
// returns (this file was the original 判例 for the recurring main-v2 CI flake).
// Mechanism rationale lives with testenv.RobustTempDir.
func robustTempDir(t *testing.T) string {
	return testenv.RobustTempDir(t)
}
