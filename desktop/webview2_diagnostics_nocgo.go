//go:build !windows

package main

// tl2161：WebView2 进程观察器与运行时上下文刷新是 Windows 专属能力（真现仅在
// webview2_diagnostics_windows.go），非 Windows 平台 no-op——根包原本就没有非
// Windows 实现，CI 首编 darwin/linux 才暴露（跨平台编译坏损族第三批）。
func installWebView2ProcessObserver(_ *App) {}

func refreshWebRuntimeContext() {}
