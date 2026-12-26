package heartbeat

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"reasonix/internal/heartbeatcfg"
)

const skippedPrecheck = "skipped_precheck"

// A filesystem call cannot be cancelled. Hold a slot until the actual probe
// exits, even if its caller has already recorded a timeout.
var precheckSlots = make(chan struct{}, 4)

// Tests can stall the filesystem and compress the deadline.
var precheckTimeout = 2 * time.Second
var precheckOpenRoot = os.OpenRoot

// checkPrecondition returns an empty reason for a pass, including an unset
// predicate. Both scheduled and manual runs arrive before any tab or approval
// context exists, so only the built-in test is allowed. No process is started.
func (e *HeartbeatEngine) checkPrecondition(command string) string {
	if command == "" {
		return ""
	}
	if heartbeatcfg.ValidatePrecheck(command) != nil {
		return "error"
	}
	base := filepath.Dir(e.ConfigPath())
	if !filepath.IsAbs(base) {
		return "error"
	}
	ctx, cancel := context.WithTimeout(context.Background(), precheckTimeout)
	defer cancel()
	if ctx.Err() != nil {
		return "timeout"
	}
	slots := precheckSlots
	select {
	case slots <- struct{}{}:
	case <-ctx.Done():
		return "timeout"
	}
	openRoot := precheckOpenRoot
	result := make(chan string, 1)
	go func() {
		defer func() { <-slots }()
		if ctx.Err() != nil {
			return
		}
		// Never consult a project root supplied in the task. A marker is a
		// regular file in the global workspace's tmp directory, not a link.
		root, err := openRoot(filepath.Join(base, "global-workspace"))
		if err != nil {
			result <- "error"
			return
		}
		info, err := root.Lstat("tmp")
		if err == nil && info.IsDir() {
			info, err = root.Lstat(strings.TrimPrefix(command, "test -f "))
		} else if err == nil {
			root.Close()
			result <- "error"
			return
		}
		root.Close()
		switch {
		case os.IsNotExist(err):
			result <- "nonzero"
		case err != nil:
			result <- "error"
		case !info.Mode().IsRegular():
			result <- "nonzero"
		default:
			result <- ""
		}
	}()
	select {
	case reason := <-result:
		if ctx.Err() == nil {
			return reason
		}
	case <-ctx.Done():
	}
	return "timeout"
}
