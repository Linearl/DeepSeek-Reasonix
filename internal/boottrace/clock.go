// Package boottrace shares the desktop launch clock with existing diagnostics
// below the desktop module. It never starts work or changes admission policy.
package boottrace

import (
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const launcherEnv = "REASONIX_BOOT_LAUNCHER"

// LauncherStamp is passed to the first child only. A watchdog restart must
// not inherit the lifetime of the previous desktop.
func LauncherStamp(entered time.Time) string {
	start, kind := processStart(entered, "launcher_run", "launcher_process")
	return launcherEnv + "=" + strconv.Itoa(os.Getpid()) + "," + kind + "," + strconv.FormatInt(start.UnixMilli(), 10)
}

type Clock struct {
	StartMS int64
	Source  string
	Queued  func(string, int64)

	interactive atomic.Int64
	lateMu      sync.Mutex
	late        map[string]int
}

var desktop atomic.Pointer[Clock]

// Start once, at desktop main entry. No attempt to infer an OS double-click.
func Start(init time.Time, queued func(string, int64)) *Clock {
	raw := os.Getenv(launcherEnv)
	if raw != "" {
		_ = os.Unsetenv(launcherEnv)
	}
	start, source := processStart(init, "desktop_boot_init", "desktop_process")
	c := launchClock(raw, os.Getppid(), start.UnixMilli(), source)
	c.Queued = queued
	desktop.Store(c)
	return c
}

func launchClock(raw string, parent int, fallback int64, source string) *Clock {
	fields := strings.SplitN(raw, ",", 3)
	if len(fields) == 3 && parent > 0 && fields[0] == strconv.Itoa(parent) &&
		(fields[1] == "launcher_process" || fields[1] == "launcher_run") {
		ms, err := strconv.ParseInt(fields[2], 10, 64)
		if err == nil && ms > 0 && ms <= fallback && fallback-ms <= (15*time.Minute).Milliseconds() {
			return &Clock{StartMS: ms, Source: fields[1]}
		}
	}
	return &Clock{StartMS: fallback, Source: source}
}

func At(t time.Time) int64 {
	if c := desktop.Load(); c != nil {
		return t.UnixMilli() - c.StartMS
	}
	return -1
}

// Bound background sampling independently of the old summary deadline.
// A batch begun inside this window can still report its actual end later.
func Sampling(t time.Time) bool {
	ms := At(t)
	return ms >= 0 && ms <= (90*time.Second).Milliseconds()
}

func MarkInteractive(epochMS int64) {
	if c := desktop.Load(); c != nil && epochMS >= c.StartMS {
		c.interactive.CompareAndSwap(0, epochMS)
	}
}

// Only fixed callpoints use the extension. Preserve slow launches without
// keeping a permanent stream of diagnostics if readiness never arrives.
// The one delayed startup health scan may start after readiness as well.
func SampleStage(start time.Time, callpoint string) bool {
	if Sampling(start) {
		return true
	}
	c := desktop.Load()
	if c == nil || start.UnixMilli() < c.StartMS {
		return false
	}
	limit := 8
	if callpoint == "session_health" {
		limit = 1
	} else if ready := c.interactive.Load(); ready != 0 && start.UnixMilli() > ready {
		return false
	}
	c.lateMu.Lock()
	defer c.lateMu.Unlock()
	if c.late == nil {
		c.late = make(map[string]int)
	}
	if c.late[callpoint] >= limit {
		return false
	}
	c.late[callpoint]++
	return true
}

func NoteQueued(submissionID string, at time.Time) {
	if c := desktop.Load(); c != nil && c.Queued != nil && submissionID != "" {
		c.Queued(submissionID, at.UnixMilli())
	}
}
