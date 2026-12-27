// Package secperm hardens Reasonix-owned sensitive objects with a protected
// ACL: no inheritance, exactly three grantees (current user SID, SYSTEM,
// Administrators) — tl2543. On Windows os.WriteFile's 0600 never tightens a
// DACL; this is the homemigrate protected-DACL redo lifted to a shared home.
// Best-effort entry points swallow errors into WARN + counter, so hardening
// never blocks startup, token reads, or spawns.
package secperm

import (
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
)

// Object kinds, for log fields and tests. Values are the on-disk names so a
// log line reads naturally: kind=gateway-token path=...\.env.
const (
	KindGatewayToken  = "gateway-token"
	KindEnvFile       = ".env"
	KindCredentialDir = "credential-dir"
	KindServeToken    = "serve.token"
)

// hardenFailures counts best-effort hardening failures since process start.
// The desktop startup check and the per-write call sites both funnel through
// HardenFileBestEffort/HardenDirBestEffort, so this one counter covers every
// caller; FailureCount is the test probe (降级验收：WARN 日志与计数存在).
var hardenFailures atomic.Int64

// FailureCount reports how many best-effort hardening attempts have failed
// since process start.
func FailureCount() int64 { return hardenFailures.Load() }

// ErrProbeUnsupported is returned by ProbeSDDL on platforms without Windows
// ACLs; callers guard it behind runtime.GOOS the same way the homemigrate
// tests always have.
var ErrProbeUnsupported = errors.New("secperm: SDDL probe is Windows-only (no SDDL on this platform)")

// HardenFile makes sure the file's ACL is protected with exactly the three
// expected grantees, tightening it only when it is not already in that state.
// It returns whether it changed anything. On non-Windows platforms the
// contract collapses to chmod 0600.
func HardenFile(path string) (changed bool, err error) {
	return harden(path, false)
}

// HardenDir is HardenFile for a directory: the protected DACL carries the
// inheritable (OI CI) flags so existing children re-inherit the new grants
// automatically (SetNamedSecurityInfo propagates inheritable ACEs to existing
// children) and anything created later inherits them. Non-Windows: chmod 0700.
func HardenDir(path string) (changed bool, err error) {
	return harden(path, true)
}

// ApplyProtectedFileACL unconditionally replaces the file's ACL with the
// protected three-grantee descriptor (no merge, no inheritance). This is the
// migration-grade redo: the copied .env must end with permissions rebuilt from
// the current identity even if — hypothetically — it already looked fine.
func ApplyProtectedFileACL(path string) error {
	return setProtectedACL(path, false)
}

// HardenFileBestEffort hardens path and never fails: errors become a WARN log
// plus one FailureCount increment, so a broken hardening layer cannot block a
// token read, a project spawn, or desktop startup. A successful tightening is
// logged once at Info; an already-compliant object logs nothing (startup runs
// this every launch and silence keeps desktop.log readable).
func HardenFileBestEffort(kind, path string) {
	hardenBestEffort(kind, path, false)
}

// HardenDirBestEffort is HardenFileBestEffort for directories.
func HardenDirBestEffort(kind, path string) {
	hardenBestEffort(kind, path, true)
}

func hardenBestEffort(kind, path string, dir bool) {
	if strings.TrimSpace(path) == "" {
		return
	}
	var changed bool
	var err error
	if dir {
		changed, err = HardenDir(path)
	} else {
		changed, err = HardenFile(path)
	}
	if err != nil {
		hardenFailures.Add(1)
		slog.Warn("secperm: harden failed (continuing)", "kind", kind, "path", path, "err", err)
		return
	}
	if changed {
		slog.Info("secperm: tightened sensitive object", "kind", kind, "path", path)
	}
}
