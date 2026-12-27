//go:build !windows

package secperm

import (
	"fmt"
	"os"
)

// Non-Windows platforms have no DACL to rewrite; the contract collapses to
// owner-only mode bits, same as the homemigrate chmod variant always did.
// protected stays true (there is no inheritance to protect against).

type status struct {
	protected bool // meaningless without ACLs; kept true so ok() holds
	exact     bool // mode bits are owner-only
	sddl      string
}

func (s status) ok() bool { return s.protected && s.exact }

func harden(path string, dir bool) (changed bool, err error) {
	st, err := inspect(path, dir)
	if err != nil {
		return false, fmt.Errorf("secperm: inspect %s: %w", path, err)
	}
	if st.ok() {
		return false, nil
	}
	if err := setProtectedACL(path, dir); err != nil {
		return false, fmt.Errorf("secperm: set protected mode on %s: %w", path, err)
	}
	after, err := inspect(path, dir)
	if err != nil {
		return true, fmt.Errorf("secperm: verify %s: %w", path, err)
	}
	if !after.ok() {
		return true, fmt.Errorf("secperm: %s still not compliant after tightening: mode=%s", path, after.sddl)
	}
	return true, nil
}

func setProtectedACL(path string, dir bool) error {
	mode := os.FileMode(0o600)
	if dir {
		mode = 0o700
	}
	return os.Chmod(path, mode)
}

func inspect(path string, dir bool) (status, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return status{}, err
	}
	want := os.FileMode(0o600)
	if dir {
		want = 0o700
	}
	perm := fi.Mode().Perm()
	return status{protected: true, exact: perm == want, sddl: fmt.Sprintf("%o", perm)}, nil
}

// ProbeSDDL mirrors the Windows-only ACL probe so non-windows builds compile
// (callers guard it behind runtime.GOOS; if the guard ever leaks, fail loudly
// with a named error instead of silently faking an ACL reading).
func ProbeSDDL(path string) (sddl string, protected bool, err error) {
	_ = path
	return "", false, ErrProbeUnsupported
}
