package boot

import (
	"testing"

	"reasonix/internal/provider"
	"reasonix/internal/testenv"
)

// mainConversationRequests is retained as a test helper name for callers that
// predate the removal of the completion validator. All provider requests now
// belong to the main deterministic Agent loop.
func mainConversationRequests(reqs []provider.Request) []provider.Request {
	return append([]provider.Request(nil), reqs...)
}

// robustTempDir keeps the package-wide helper name (dozens of call sites) but
// delegates to the unified implementation (tl1986): same retry shape as the
// original local copy — tests here build a full Controller (Build /
// control.New); at teardown a background resource — a job goroutine draining
// after its context is cancelled, or an MCP stats/schema writer flushing —
// can still hold a file under the dir for a few milliseconds after Close
// returns. Mechanism rationale lives with testenv.RobustTempDir.
func robustTempDir(t *testing.T) string {
	return testenv.RobustTempDir(t)
}
