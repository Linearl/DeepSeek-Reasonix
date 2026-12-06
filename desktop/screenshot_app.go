package main

import (
	"fmt"
	"os"
	"path/filepath"

)

// Screenshot capture bindings for the desktop screenshot button (tl 1087,
// plan A: capture the monitor under the mouse cursor, annotate in the
// overlay, then save into the workspace attachments). The clipboard write
// (tl 1088) rides the same temp-PNG → Go-side clipboard path.

// ScreenShotCapture is one full-screen capture: the PNG path is a temp file
// the frontend loads once into the overlay (so the overlay itself is never
// in the captured frame) and deletes through ReleaseScreenshotCapture.
type ScreenShotCapture struct {
	Path string `json:"path"`
	// Width/Height are the captured monitor's pixel dimensions.
	Width  int `json:"width"`
	Height int `json:"height"`
	// X/Y are the monitor's virtual-desktop origin; nonzero on multi-monitor
	// layouts so the overlay can map cursor coordinates to screenshot pixels.
	X int `json:"x"`
	Y int `json:"y"`
}

var screenshotCaptureSeq uint64

// captureScreenshotTempDir creates the per-capture temp directory both
// capture entry points share.
func captureScreenshotTempDir() (string, string, error) {
	dir, err := os.MkdirTemp("", "reasonix-screenshot-*")
	if err != nil {
		return "", "", fmt.Errorf("create screenshot temp dir: %w", err)
	}
	screenshotCaptureSeq++
	return dir, filepath.Join(dir, fmt.Sprintf("screen-%06d.png", screenshotCaptureSeq)), nil
}





// ScreenCursorMonitor identifies the monitor that currently holds the mouse
// cursor (tl 1370). Device (a \\.\DISPLAYn name) is the stable identity the
// overlay's follow loop compares across polls; the geometry rides along for
// diagnostics only.
type ScreenCursorMonitor struct {
	Device string `json:"device"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}














