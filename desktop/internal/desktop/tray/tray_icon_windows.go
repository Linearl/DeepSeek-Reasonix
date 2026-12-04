//go:build windows

package tray

import _ "embed"

// Windows systray loads icons through LoadImage(IMAGE_ICON), so it needs ICO
// bytes rather than the PNG app icon used by macOS/Linux.
//
// build/windows/icon.ico 是根 build/windows/icon.ico 的包内副本（42KB，
// go:embed 不能跨包引用上级目录资产；换图标时两处同步）。
//
//go:embed build/windows/icon.ico
var TrayIconBytes []byte
