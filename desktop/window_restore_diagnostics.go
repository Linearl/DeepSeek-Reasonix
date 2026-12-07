package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"sync"
	"sync/atomic"
	"time"

	"reasonix/desktop/internal/desktop/appstats"
	"reasonix/internal/config"
)

const (
	windowRestoreStateVersion = 1
	windowRestoreTimeout      = 12 * time.Second
	windowRestorePollInterval = 100 * time.Millisecond
)

type windowRestoreState struct {
	SchemaVersion   int    `json:"schemaVersion"`
	PID             int    `json:"pid"`
	AttemptID       uint64 `json:"attemptId,omitempty"`
	Source          string `json:"source"`
	StartedAt       string `json:"startedAt"`
	TimeoutReported bool   `json:"timeoutReported,omitempty"`
}

var (
	windowRestoreMu       sync.Mutex
	windowRestoreSequence atomic.Uint64
)

func windowRestoreStatePath() string {
	return filepath.Join(config.MemoryUserDir(), "repair", "window-restore-state.json")
}

func writeWindowRestoreState(state windowRestoreState) bool {
	body, err := json.Marshal(state)
	if err != nil {
		return false
	}
	path := windowRestoreStatePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false
	}
	// This journal is best-effort diagnostics, not user data. Avoid the
	// fsync-and-retry path here because it runs immediately before WindowShow
	// and Windows antivirus locks can otherwise delay restoration noticeably.
	return os.WriteFile(path, body, 0o600) == nil
}

func readWindowRestoreState() (windowRestoreState, error) {
	body, err := os.ReadFile(windowRestoreStatePath())
	if err != nil {
		return windowRestoreState{}, err
	}
	var state windowRestoreState
	if err := json.Unmarshal(body, &state); err != nil {
		return windowRestoreState{}, err
	}
	return state, nil
}





func waitForWindowRestoreConfirmation() bool {
	ticker := time.NewTicker(windowRestorePollInterval)
	defer ticker.Stop()
	timer := time.NewTimer(windowRestoreTimeout)
	defer timer.Stop()
	return awaitWindowRestoreConfirmation(windowRestoreConfirmed, ticker.C, timer.C)
}

func awaitWindowRestoreConfirmation(confirmed func() bool, ticks, deadline <-chan time.Time) bool {
	if confirmed() {
		return true
	}
	for {
		select {
		case <-ticks:
			if confirmed() {
				return true
			}
		case <-deadline:
			return confirmed()
		}
	}
}



func windowRestoreFailureReport(kind, source, startedAt string) crashReport {
	kind = appstats.MetricBucket(kind)
	source = appstats.MetricBucket(source)
	report := baseCrashReport("performance")
	report.SchemaVersion = 2
	report.Source = "native.window"
	platform := appstats.MetricBucket(goruntime.GOOS)
	report.Label = platform + ".window_restore." + kind
	report.ErrorType = "DesktopWindowRestoreFailure"
	report.ErrorMessage = sanitizeCrashText("Desktop window restoration did not complete normally.", maxCrashFieldBytes)
	report.TopFrame = platform + ".window_restore." + source
	report.FingerprintHint = platform + ".window_restore." + kind + "." + source
	report.OccurredAt = time.Now().UTC().Format(time.RFC3339)
	report.Message = sanitizeCrashText(fmt.Sprintf(`[%s.window_restore.%s]

Reasonix could not confirm that the hidden window was restored.

source: %s
attempt started at: %s
timeout: %s`, platform, kind, source, sanitizeCrashField(startedAt, 64), windowRestoreTimeout), maxCrashDetailBytes)
	return report
}
