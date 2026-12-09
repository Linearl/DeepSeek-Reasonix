package sandbox

import (
	"time"
)

// Deterministic test hook for the canonical path engine. Production behavior
// is byte-identical unless a test installs the override, and tests MUST call
// the returned restore (typically via t.Cleanup) — the same contract as
// PinResolveShellForTest / PinShellProbeForTest.
//
// Motivation: the symlink-identity tests in internal/agent
// (TestCanonicalSessionPathResolvesDirectorySymlink /
// TestCanonicalSessionPathResolvesNearestExistingAncestor) assert strict
// alias resolution through CanonicalSessionPath → ResolveAbsPath. tl1526's
// degraded-first fast-fail window and the bounded walk budget legitimately
// suspend resolution under host load: one budget timeout (or walker-pool
// overflow) arms a 30s window during which cache misses are served the
// unresolved cleaned path — by design, since that fallback is what bounds
// the tl1583 walker pool and prevents a repeat of the 2026-11-11
// thread-exhaustion crash. Full-suite parallel runs of the agent package
// therefore flaked these two tests: the engine served the degraded form and
// alias != real. That is the engine's documented contract, not a resolution
// defect, so the fix is this cross-package seam — sweep any armed window and
// widen the caller budget for the duration of one test, keeping the
// assertion itself strict. Setting the window length to zero additionally
// disarms instantly if some concurrent walk re-arms it mid-test.
func WidenCanonicalResolutionForTest(budget time.Duration) (restore func()) {
	canonicalFastFailUntil.Store(0)
	prevTimeout := canonicalResolveTimeout
	prevWindow := canonicalFastFailWindow
	canonicalResolveTimeout = budget
	canonicalFastFailWindow = 0
	return func() {
		canonicalResolveTimeout = prevTimeout
		canonicalFastFailWindow = prevWindow
		canonicalFastFailUntil.Store(0)
	}
}
