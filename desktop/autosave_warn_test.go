package main

import (
	"errors"
	"testing"
	"time"
)

func TestReportTabSnapshotErrorDebouncesAutosave(t *testing.T) {
	app := NewApp()
	tab := &WorkspaceTab{ID: "tab_warn", Sink: newTabSink("tab_warn", app, nil)}
	failure := errors.New("disk unhappy")

	app.reportTabSnapshotError(tab, "autosave", failure)
	tab.SaveMu.Lock()
	first := tab.LastAutosaveWarnAt
	tab.SaveMu.Unlock()
	if first.IsZero() {
		t.Fatal("first autosave warning did not record its timestamp")
	}

	// Within the window: suppressed, timestamp untouched.
	app.reportTabSnapshotError(tab, "autosave", failure)
	tab.SaveMu.Lock()
	second := tab.LastAutosaveWarnAt
	tab.SaveMu.Unlock()
	if !second.Equal(first) {
		t.Fatalf("suppressed warning moved the debounce timestamp: %v -> %v", first, second)
	}

	// Window expired: warns again.
	aged := time.Now().Add(-autosaveWarnInterval - time.Second)
	tab.SaveMu.Lock()
	tab.LastAutosaveWarnAt = aged
	tab.SaveMu.Unlock()
	app.reportTabSnapshotError(tab, "autosave", failure)
	tab.SaveMu.Lock()
	third := tab.LastAutosaveWarnAt
	tab.SaveMu.Unlock()
	if !third.After(aged) {
		t.Fatal("expired window did not re-arm the autosave warning")
	}

	// Explicit user actions are never debounced (state untouched).
	app.reportTabSnapshotError(tab, "changing model", failure)
	tab.SaveMu.Lock()
	fourth := tab.LastAutosaveWarnAt
	tab.SaveMu.Unlock()
	if !fourth.Equal(third) {
		t.Fatal("action-save warning must not consume the autosave debounce window")
	}
}
