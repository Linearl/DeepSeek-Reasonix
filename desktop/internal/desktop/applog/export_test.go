package applog

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestExportLogsCreatesArchiveWithLogsAndDiagnostics(t *testing.T) {
	baseDir := t.TempDir()
	logsDir := filepath.Join(baseDir, DesktopLogDirName)
	desktopLogDir := filepath.Join(logsDir, DesktopLogSubDir)
	launcherDir := filepath.Join(logsDir, "launcher")
	if err := os.MkdirAll(desktopLogDir, 0o700); err != nil {
		t.Fatalf("mkdir desktop logs: %v", err)
	}
	if err := os.MkdirAll(launcherDir, 0o700); err != nil {
		t.Fatalf("mkdir launcher logs: %v", err)
	}

	mustWrite := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	mustWrite(filepath.Join(desktopLogDir, "desktop.log"), "info line\n")
	mustWrite(filepath.Join(desktopLogDir, "desktop-alerts.log"), "warn line\n")
	mustWrite(filepath.Join(desktopLogDir, "cdp-endpoint.txt"), "127.0.0.1:9222\n")
	mustWrite(filepath.Join(desktopLogDir, "scratch.tmp"), "temp\n")
	mustWrite(filepath.Join(desktopLogDir, "active.lock"), "lock\n")
	mustWrite(filepath.Join(desktopLogDir, "metrics.sending"), "sending\n")
	mustWrite(filepath.Join(launcherDir, "launcher.log"), "launcher stderr\n")
	mustWrite(filepath.Join(logsDir, "inbox-recovery.jsonl"), `{"event":"ok"}`+"\n")

	now := time.Date(2026, 12, 8, 22, 15, 30, 0, time.Local)
	zipPath, err := ExportLogs(ExportLogsOptions{
		BaseDir:    baseDir,
		Version:    "v0.49.144",
		Now:        now,
		RandSuffix: "abc123",
		Diagnostics: map[string]any{
			"capability-diagnostics.json": map[string]any{"root": "/repo", "summary": map[string]int{"errors": 0}},
			"runtime-doctor.json":         map[string]any{"publishedGeneration": 3},
			"crash-pending.json":          map[string]any{"count": 0},
		},
	})
	if err != nil {
		t.Fatalf("ExportLogs failed: %v", err)
	}

	wantZip := filepath.Join(baseDir, ExportLogDirName, "reasonix-logs-20261208-221530-abc123", "reasonix-logs-20261208-221530.zip")
	if filepath.Clean(zipPath) != filepath.Clean(wantZip) {
		t.Fatalf("zipPath = %q, want %q", zipPath, wantZip)
	}

	entries := readZipEntries(t, zipPath)
	for _, want := range []string{
		"logs/desktop/desktop.log",
		"logs/desktop/desktop-alerts.log",
		"logs/launcher/launcher.log",
		"logs/inbox-recovery.jsonl",
		"diagnostics/capability-diagnostics.json",
		"diagnostics/runtime-doctor.json",
		"diagnostics/crash-pending.json",
		"manifest.json",
	} {
		if _, ok := entries[want]; !ok {
			t.Fatalf("expected zip entry %q missing (got keys: %v)", want, mapKeys(entries))
		}
	}
	if entries["logs/desktop/desktop.log"] != "info line\n" {
		t.Fatalf("desktop.log content = %q, want %q", entries["logs/desktop/desktop.log"], "info line\n")
	}
	for _, excluded := range []string{
		"logs/desktop/cdp-endpoint.txt",
		"logs/desktop/scratch.tmp",
		"logs/desktop/active.lock",
		"logs/desktop/metrics.sending",
	} {
		if _, ok := entries[excluded]; ok {
			t.Fatalf("sensitive/transient file %q must not be packed into zip", excluded)
		}
	}

	var manifest exportLogsManifest
	if err := json.Unmarshal([]byte(entries["manifest.json"]), &manifest); err != nil {
		t.Fatalf("manifest.json invalid JSON: %v", err)
	}
	if manifest.SchemaVersion != exportLogSchemaVersion {
		t.Fatalf("manifest schema_version = %d, want %d", manifest.SchemaVersion, exportLogSchemaVersion)
	}
	if manifest.Version != "v0.49.144" {
		t.Fatalf("manifest version = %q, want %q", manifest.Version, "v0.49.144")
	}
	if len(manifest.Included) != 7 {
		t.Fatalf("manifest included count = %d, want 7 (4 logs + 3 diagnostics)", len(manifest.Included))
	}
}

func TestExportLogsFreshInstallWithoutLogsDirStillSucceeds(t *testing.T) {
	baseDir := t.TempDir()
	now := time.Date(2026, 12, 8, 22, 16, 0, 0, time.Local)
	zipPath, err := ExportLogs(ExportLogsOptions{
		BaseDir:    baseDir,
		Now:        now,
		RandSuffix: "fresh1",
		Diagnostics: map[string]any{
			"capability-diagnostics.json": map[string]any{"summary": map[string]int{"errors": 0}},
		},
	})
	if err != nil {
		t.Fatalf("ExportLogs without logs dir failed: %v", err)
	}
	entries := readZipEntries(t, zipPath)
	if _, ok := entries["diagnostics/capability-diagnostics.json"]; !ok {
		t.Fatalf("expected diagnostics entry when logs dir is absent")
	}
	if !strings.Contains(entries["manifest.json"], "directory does not exist") {
		t.Fatalf("expected manifest.json to note absent logs directory, got: %s", entries["manifest.json"])
	}
}

// 破坏即红对偶（失败不留半成品目录）：打包中途发生错误时，已建的 bundle 目录和
// 半成品 zip 必须被完整回收，export-log 下不得残留任何文件或空目录。
func TestExportLogsFailureCleansPartialBundleDir(t *testing.T) {
	cases := []struct {
		name string
		opts func(baseDir string) ExportLogsOptions
	}{
		{
			name: "mid-pack hook error after logs written",
			opts: func(baseDir string) ExportLogsOptions {
				desktopLogDir := filepath.Join(baseDir, DesktopLogDirName, DesktopLogSubDir)
				if err := os.MkdirAll(desktopLogDir, 0o700); err != nil {
					t.Fatalf("mkdir logs: %v", err)
				}
				if err := os.WriteFile(filepath.Join(desktopLogDir, "desktop.log"), []byte("hello"), 0o600); err != nil {
					t.Fatalf("write log: %v", err)
				}
				return ExportLogsOptions{
					BaseDir:    baseDir,
					RandSuffix: "fail01",
					afterLogsHook: func(*zip.Writer) error {
						return errors.New("simulated disk full")
					},
				}
			},
		},
		{
			name: "diagnostic json marshal error",
			opts: func(baseDir string) ExportLogsOptions {
				return ExportLogsOptions{
					BaseDir:    baseDir,
					RandSuffix: "fail02",
					Diagnostics: map[string]any{
						"broken.json": func() {},
					},
				}
			},
		},
		{
			name: "logs path is regular file not directory",
			opts: func(baseDir string) ExportLogsOptions {
				if err := os.WriteFile(filepath.Join(baseDir, DesktopLogDirName), []byte("not-a-dir"), 0o600); err != nil {
					t.Fatalf("write blocking file: %v", err)
				}
				return ExportLogsOptions{
					BaseDir:    baseDir,
					RandSuffix: "fail03",
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			baseDir := t.TempDir()
			zipPath, err := ExportLogs(tc.opts(baseDir))
			if err == nil {
				t.Fatalf("expected ExportLogs error, got zipPath=%q", zipPath)
			}
			if zipPath != "" {
				t.Fatalf("expected empty zipPath on failure, got %q", zipPath)
			}
			outputRoot := filepath.Join(baseDir, ExportLogDirName)
			leftovers, readErr := os.ReadDir(outputRoot)
			if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
				t.Fatalf("readdir outputRoot: %v", readErr)
			}
			if len(leftovers) != 0 {
				var names []string
				for _, entry := range leftovers {
					names = append(names, entry.Name())
				}
				t.Fatalf("failure left partial bundle directories behind: %v", names)
			}
		})
	}
}

func TestExportLogsSameSecondUsesDistinctBundles(t *testing.T) {
	baseDir := t.TempDir()
	now := time.Date(2026, 12, 8, 22, 17, 45, 0, time.Local)
	first, err := ExportLogs(ExportLogsOptions{BaseDir: baseDir, Now: now})
	if err != nil {
		t.Fatalf("first export failed: %v", err)
	}
	second, err := ExportLogs(ExportLogsOptions{BaseDir: baseDir, Now: now})
	if err != nil {
		t.Fatalf("second export failed: %v", err)
	}
	if first == second {
		t.Fatalf("same-second exports collided on identical path %q", first)
	}
	if filepath.Base(first) != "reasonix-logs-20261208-221745.zip" || filepath.Base(second) != "reasonix-logs-20261208-221745.zip" {
		t.Fatalf("unexpected zip filenames: %q, %q", first, second)
	}
}

func readZipEntries(t *testing.T, zipPath string) map[string]string {
	t.Helper()
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("open zip %s: %v", zipPath, err)
	}
	defer r.Close()

	out := make(map[string]string, len(r.File))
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
		out[f.Name] = string(data)
	}
	return out
}

func mapKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}
