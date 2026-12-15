//go:build !windows

package servepool

// windowsProcessAlive is a Windows-only symbol; non-Windows builds never call
// it (defaultProcessAlive routes windows there and everything else through
// the zero-signal probe). The stub exists purely so the symbol resolves at
// compile time; returning true would, if it were ever (wrongly) reached, be
// the safe direction — the caller falls through to its timeout path.
func windowsProcessAlive(pid int) bool { return true }
