//go:build darwin && !cgo

package iconrepair

// The Wails macOS build always uses cgo. Keep source-only/cross checks working
// without attempting to mutate Finder aliases when Foundation is unavailable.
func RepairDesktopIconIntegration() error { return nil }
