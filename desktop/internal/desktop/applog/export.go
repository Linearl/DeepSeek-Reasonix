package applog

import (
	"archive/zip"
	"compress/flate"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"reasonix/internal/config"
)

const (
	// ExportLogDirName is the user-visible directory under config.MemoryUserDir()
	// where exported log bundles are placed (e.g. ~/.reasonix/export-log/ on Unix
	// and %APPDATA%\reasonix\export-log\ on Windows).
	ExportLogDirName = "export-log"

	exportLogSchemaVersion = 1
	exportBundlePrefix     = "reasonix-logs-"
)

// ExportLogsOptions configures one log-export archive pass. Zero values resolve
// to the live user home defaults so production callers only supply Version and
// Diagnostics snapshots.
type ExportLogsOptions struct {
	// BaseDir overrides config.MemoryUserDir() when non-empty (test seam).
	BaseDir string
	// LogsDir overrides filepath.Join(BaseDir, DesktopLogDirName) when non-empty.
	LogsDir string
	// OutputRoot overrides filepath.Join(BaseDir, ExportLogDirName) when non-empty.
	OutputRoot string
	// Version is recorded in manifest.json.
	Version string
	// Now overrides time.Now() when non-zero (deterministic test seam).
	Now time.Time
	// RandSuffix overrides the 6-hex-char directory suffix when non-empty (test seam).
	RandSuffix string
	// Diagnostics maps diagnostic filename (e.g. "capability-diagnostics.json")
	// to a JSON-serializable snapshot collected from the same read-only sources
	// used by DiagnosticsSettingsPage.
	Diagnostics map[string]any

	// afterLogsHook is a package-internal test seam invoked right after logs are
	// added to the archive so tests can inject a mid-pack failure and assert that
	// the half-built bundle directory is removed cleanly.
	afterLogsHook func(*zip.Writer) error
}

type exportLogsManifest struct {
	SchemaVersion int                  `json:"schema_version"`
	GeneratedAt   string               `json:"generated_at"`
	Version       string               `json:"version,omitempty"`
	OS            string               `json:"os"`
	Arch          string               `json:"arch"`
	Included      []exportIncludedFile `json:"included"`
	Skipped       []string             `json:"skipped,omitempty"`
}

type exportIncludedFile struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// ExportLogs packages local application logs under <MemoryUserDir>/logs/ and
// the caller-supplied read-only diagnostic snapshots into a timestamped ZIP
// archive at:
//
//	<MemoryUserDir>/export-log/reasonix-logs-<YYYYMMDD-HHMMSS>-<rand>/reasonix-logs-<YYYYMMDD-HHMMSS>.zip
//
// On any error during packaging, the freshly created bundle directory and any
// partial archive inside it are removed before returning so no half-baked
// output is left behind.
func ExportLogs(opts ExportLogsOptions) (string, error) {
	baseDir := strings.TrimSpace(opts.BaseDir)
	if baseDir == "" {
		baseDir = config.MemoryUserDir()
	}
	logsDir := strings.TrimSpace(opts.LogsDir)
	if logsDir == "" {
		if baseDir == "" {
			return "", errors.New("log directory is unavailable")
		}
		logsDir = filepath.Join(baseDir, DesktopLogDirName)
	}
	outputRoot := strings.TrimSpace(opts.OutputRoot)
	if outputRoot == "" {
		if baseDir == "" {
			return "", errors.New("export directory is unavailable")
		}
		outputRoot = filepath.Join(baseDir, ExportLogDirName)
	}

	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	ts := now.Format("20060102-150405")
	randSuffix := sanitizeExportSuffix(opts.RandSuffix)
	if randSuffix == "" {
		var buf [3]byte
		if _, err := rand.Read(buf[:]); err != nil {
			return "", fmt.Errorf("generate export suffix: %w", err)
		}
		randSuffix = hex.EncodeToString(buf[:])
	}

	if err := os.MkdirAll(outputRoot, 0o700); err != nil {
		return "", fmt.Errorf("create export root: %w", err)
	}

	bundleDir := filepath.Join(outputRoot, fmt.Sprintf("%s%s-%s", exportBundlePrefix, ts, randSuffix))
	if err := os.Mkdir(bundleDir, 0o700); err != nil {
		return "", fmt.Errorf("create export bundle directory: %w", err)
	}

	// Register rollback FIRST (runs LAST in LIFO defer order) so the archive
	// file handle is guaranteed closed before os.RemoveAll runs — required on
	// Windows where an open file handle blocks removing its parent directory.
	success := false
	defer func() {
		if !success {
			_ = os.RemoveAll(bundleDir)
		}
	}()

	zipPath := filepath.Join(bundleDir, fmt.Sprintf("%s%s.zip", exportBundlePrefix, ts))
	if abs, err := filepath.Abs(zipPath); err == nil {
		zipPath = abs
	}

	f, err := os.Create(zipPath)
	if err != nil {
		return "", fmt.Errorf("create export archive: %w", err)
	}
	defer func() {
		if f != nil {
			_ = f.Close()
		}
	}()

	zw := zip.NewWriter(f)
	zw.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(out, flate.BestSpeed)
	})

	manifest := exportLogsManifest{
		SchemaVersion: exportLogSchemaVersion,
		GeneratedAt:   now.UTC().Format(time.RFC3339),
		Version:       strings.TrimSpace(opts.Version),
		OS:            runtime.GOOS,
		Arch:          runtime.GOARCH,
		Included:      []exportIncludedFile{},
	}

	if err := addLogsDirToZip(zw, logsDir, &manifest); err != nil {
		_ = zw.Close()
		return "", err
	}

	if opts.afterLogsHook != nil {
		if err := opts.afterLogsHook(zw); err != nil {
			_ = zw.Close()
			return "", err
		}
	}

	if err := addDiagnosticsToZip(zw, opts.Diagnostics, now, &manifest); err != nil {
		_ = zw.Close()
		return "", err
	}

	sort.Strings(manifest.Skipped)
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		_ = zw.Close()
		return "", fmt.Errorf("marshal export manifest: %w", err)
	}
	if err := writeZipBytes(zw, "manifest.json", manifestBytes, now); err != nil {
		_ = zw.Close()
		return "", fmt.Errorf("write export manifest: %w", err)
	}

	if err := zw.Close(); err != nil {
		return "", fmt.Errorf("finalize export archive: %w", err)
	}
	if err := f.Close(); err != nil {
		f = nil
		return "", fmt.Errorf("close export archive: %w", err)
	}
	f = nil
	success = true
	return zipPath, nil
}

func sanitizeExportSuffix(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// shouldSkipLogExportFile excludes sensitive runtime endpoint files and
// transient temporary/lock files from the exported archive.
func shouldSkipLogExportFile(relSlash string) bool {
	base := strings.ToLower(filepath.Base(relSlash))
	if base == "cdp-endpoint.txt" {
		return true
	}
	for _, suffix := range []string{".tmp", ".lock", ".sending"} {
		if strings.HasSuffix(base, suffix) {
			return true
		}
	}
	return false
}

func addLogsDirToZip(zw *zip.Writer, logsDir string, manifest *exportLogsManifest) error {
	info, err := os.Stat(logsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			manifest.Skipped = append(manifest.Skipped, "logs: directory does not exist")
			return nil
		}
		return fmt.Errorf("inspect log directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("log path is not a directory: %s", logsDir)
	}

	return filepath.WalkDir(logsDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if errors.Is(walkErr, os.ErrNotExist) {
				return nil
			}
			return fmt.Errorf("walk log directory: %w", walkErr)
		}
		if d.IsDir() {
			return nil
		}
		// Never follow symlinks out of logsDir.
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(logsDir, path)
		if err != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if relSlash == "." || strings.HasPrefix(relSlash, "../") || filepath.IsAbs(rel) {
			return nil
		}
		if shouldSkipLogExportFile(relSlash) {
			return nil
		}

		zipName := "logs/" + relSlash
		written, skipped, err := streamFileIntoZip(zw, zipName, path)
		if err != nil {
			return err
		}
		if skipped {
			manifest.Skipped = append(manifest.Skipped, zipName+": disappeared during export")
			return nil
		}
		manifest.Included = append(manifest.Included, exportIncludedFile{Name: zipName, Size: written})
		return nil
	})
}

func streamFileIntoZip(zw *zip.Writer, zipName, srcPath string) (written int64, skipped bool, err error) {
	src, err := os.Open(srcPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			// A rolling log may rotate between WalkDir and Open; skip gracefully.
			return 0, true, nil
		}
		return 0, false, fmt.Errorf("open log file %s: %w", zipName, err)
	}
	defer src.Close()

	info, err := src.Stat()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, true, nil
		}
		return 0, false, fmt.Errorf("stat log file %s: %w", zipName, err)
	}
	if !info.Mode().IsRegular() {
		return 0, true, nil
	}

	hdr := &zip.FileHeader{
		Name:     zipName,
		Method:   zip.Deflate,
		Modified: info.ModTime(),
	}
	hdr.SetMode(0o644)
	dst, err := zw.CreateHeader(hdr)
	if err != nil {
		return 0, false, fmt.Errorf("create archive entry %s: %w", zipName, err)
	}
	n, err := io.Copy(dst, src)
	if err != nil {
		return 0, false, fmt.Errorf("copy archive entry %s: %w", zipName, err)
	}
	return n, false, nil
}

func addDiagnosticsToZip(zw *zip.Writer, diagnostics map[string]any, now time.Time, manifest *exportLogsManifest) error {
	if len(diagnostics) == 0 {
		return nil
	}
	names := make([]string, 0, len(diagnostics))
	for name := range diagnostics {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		clean := filepath.Base(strings.TrimSpace(name))
		if clean == "" || clean == "." || clean == ".." {
			continue
		}
		payload, err := json.MarshalIndent(diagnostics[name], "", "  ")
		if err != nil {
			return fmt.Errorf("marshal diagnostic %s: %w", clean, err)
		}
		zipName := "diagnostics/" + clean
		if err := writeZipBytes(zw, zipName, payload, now); err != nil {
			return fmt.Errorf("write diagnostic %s: %w", clean, err)
		}
		manifest.Included = append(manifest.Included, exportIncludedFile{Name: zipName, Size: int64(len(payload))})
	}
	return nil
}

func writeZipBytes(zw *zip.Writer, zipName string, data []byte, modified time.Time) error {
	hdr := &zip.FileHeader{
		Name:     zipName,
		Method:   zip.Deflate,
		Modified: modified,
	}
	hdr.SetMode(0o644)
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}
