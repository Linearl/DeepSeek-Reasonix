package main

import (
	"archive/zip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/desktop/internal/desktop/applog"
	"reasonix/internal/capdiag"
)

func TestAppExportLogsPackagesLogsAndSameSourceDiagnosticsWithoutOpeningFileManager(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_STATE_HOME", home)
	t.Setenv("REASONIX_HOME", home)

	logDir := filepath.Join(home, applog.DesktopLogDirName, applog.DesktopLogSubDir)
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		t.Fatalf("mkdir desktop logs: %v", err)
	}
	if err := os.WriteFile(filepath.Join(logDir, "desktop.log"), []byte("desktop entry\n"), 0o600); err != nil {
		t.Fatalf("write desktop.log: %v", err)
	}
	if err := os.WriteFile(filepath.Join(logDir, "desktop-alerts.log"), []byte("alert entry\n"), 0o600); err != nil {
		t.Fatalf("write desktop-alerts.log: %v", err)
	}

	origReveal := revealPath
	revealCalls := 0
	revealPath = func(string) error {
		revealCalls++
		return nil
	}
	defer func() { revealPath = origReveal }()

	app := NewApp()
	zipPath, err := app.ExportLogs()
	if err != nil {
		t.Fatalf("App.ExportLogs failed: %v", err)
	}
	if revealCalls != 0 {
		t.Fatalf("ExportLogs must not invoke revealPath directly (got %d calls); frontend owns RevealPath after completion", revealCalls)
	}

	exportRoot := filepath.Join(home, applog.ExportLogDirName)
	rel, err := filepath.Rel(exportRoot, zipPath)
	if err != nil || strings.HasPrefix(rel, "..") {
		t.Fatalf("zipPath %q is not under %q", zipPath, exportRoot)
	}
	base := filepath.Base(zipPath)
	if !strings.HasPrefix(base, "reasonix-logs-") || !strings.HasSuffix(base, ".zip") {
		t.Fatalf("zip basename %q does not match reasonix-logs-<ts>.zip", base)
	}

	r, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("open exported zip: %v", err)
	}
	defer r.Close()

	entries := make(map[string][]byte, len(r.File))
	for _, f := range r.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open entry %s: %v", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read entry %s: %v", f.Name, err)
		}
		entries[f.Name] = data
	}

	for _, want := range []string{
		"logs/desktop/desktop.log",
		"logs/desktop/desktop-alerts.log",
		"diagnostics/capability-diagnostics.json",
		"diagnostics/runtime-doctor.json",
		"diagnostics/crash-pending.json",
		"manifest.json",
	} {
		if _, ok := entries[want]; !ok {
			t.Fatalf("exported zip missing %q", want)
		}
	}

	var capReport capdiag.Report
	if err := json.Unmarshal(entries["diagnostics/capability-diagnostics.json"], &capReport); err != nil {
		t.Fatalf("capability-diagnostics.json invalid: %v", err)
	}
	direct := app.CapabilityDiagnostics(false)
	if capReport.Root != direct.Root || capReport.Summary != direct.Summary {
		t.Fatalf("exported capability diagnostics diverge from DiagnosticsSettingsPage source: got %+v vs direct %+v", capReport.Summary, direct.Summary)
	}
}
