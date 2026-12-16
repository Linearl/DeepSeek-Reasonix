package window

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"

	"reasonix/internal/config"
	"reasonix/internal/fileutil"
	fileencoding "reasonix/internal/fileutil/encoding"
	"reasonix/internal/plannedexit"
	"reasonix/internal/proc"
)

// DesktopZoomFactor persists the user's WebView2 zoom factor preference across
// restarts. The frontend writes it; main.go reads it before wails.Run() to set
// the Windows ZoomFactor option.
type DesktopZoomFactor struct {
	ZoomFactor float64 `json:"zoomFactor"`
}

func zoomFactorPath() string {
	return filepath.Join(config.MemoryUserDir(), "desktop-zoom.json")
}

func InitialDesktopZoomFactor() float64 {
	if zf, ok := LoadZoomFactor(); ok && zf > 0 {
		return zf
	}
	return 1.0
}

// LoadZoomFactor reads the saved zoom factor. The bool is false when no saved
// value exists (first launch, missing file, corrupt JSON). Callers should fall
// back to 1.0 (no zoom) in that case.
func LoadZoomFactor() (float64, bool) {
	path := zoomFactorPath()
	data, err := fileencoding.ReadFileUTF8(path)
	if err != nil {
		return 0, false
	}
	var zf DesktopZoomFactor
	if err := json.Unmarshal(data, &zf); err != nil {
		return 0, false
	}
	if zf.ZoomFactor < 0.5 || zf.ZoomFactor > 2.0 {
		return 0, false
	}
	return zf.ZoomFactor, true
}

// GetDesktopZoomFactor returns the currently persisted restart zoom factor,
// or 1.0 if none is saved.
func GetDesktopZoomFactor() float64 {
	zf, ok := LoadZoomFactor()
	if !ok {
		return 1.0
	}
	return zf
}

// SetDesktopZoomFactor persists a zoom factor for the next launch. The value
// is clamped to [0.5, 2.0] (50% – 200%) for safety.
func SetDesktopZoomFactor(factor float64) error {
	if factor < 0.5 {
		factor = 0.5
	}
	if factor > 2.0 {
		factor = 2.0
	}
	path := zoomFactorPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(DesktopZoomFactor{ZoomFactor: factor})
	if err != nil {
		return err
	}
	return fileutil.AtomicWriteFile(path, data, 0o644)
}

// RestartApplication saves the zoom and restarts the whole process so the new
// ZoomFactor takes effect in the WebView2 window options.
func RestartApplication() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := proc.VisibleCommand(exe, os.Args[1:]...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	// tl2259: this os.Exit(0) skips defers, so the lifecycle record survives
	// with a running-phase mark and tracker.clean() never runs. The planned-
	// exit registration is what keeps the next boot from reporting this
	// process as a crash (the old code leaned on a phase-shape guess).
	// 破坏即红：删掉本行，TestZoomRestartRegistersPlannedExit 必红。
	if err := plannedexit.Register(plannedexit.ReasonZoomRestart, ""); err != nil {
		slog.Warn("zoom: register planned zoom restart", "err", err)
	}
	os.Exit(0)
	return nil
}
