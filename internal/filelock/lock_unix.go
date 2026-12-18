//go:build !windows

package filelock

import (
	"errors"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)


func tryLockFileMode(path string, mode Mode) (func(), error) {
	// tl2296 波4 (CodeQL go/path-injection): DotDotCheck-shaped barrier on the
	// lock path ahead of the os.OpenFile sink below. Callers pass resolved
	// lock-file paths under their own roots; a traversal-shaped path returns
	// the same error shape as any unopenable lock — behaviorally a no-op.
	if strings.Contains(path, "..") {
		return nil, errors.New("filelock: refuses a traversal-shaped path")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	flag := unix.LOCK_EX | unix.LOCK_NB
	if mode == ModeShared {
		flag = unix.LOCK_SH | unix.LOCK_NB
	}
	if err := unix.Flock(int(f.Fd()), flag); err != nil {
		_ = f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN) {
			return nil, ErrHeld
		}
		return nil, err
	}
	return func() {
		_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
		_ = f.Close()
	}, nil
}
