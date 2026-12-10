//go:build linux

package main

// tl2161：WebKit 进程观察器的 Linux 真现设计在 internal/desktop/webview 包
// （webkit_diagnostics_linux.go——从未接线、符号断裂，tl2161 已删），根包 Linux
// 走 no-op 与 webkit_diagnostics_other.go（!linux）分支对齐，行为与迁移前一致
// （根包 Linux 此前因编译断裂从未真正运行过观察器）。
func installWebKitProcessObserver(_ *App, _ bool) {}
