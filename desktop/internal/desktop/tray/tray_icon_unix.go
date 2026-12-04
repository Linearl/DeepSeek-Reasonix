//go:build !windows

package tray

import _ "embed"

// build/appicon.png 是根 build/appicon.png 的包内副本（go:embed 不能跨包引用）。
//
//go:embed build/appicon.png
var TrayIconBytes []byte
