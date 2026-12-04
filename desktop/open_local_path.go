package main

import (
	"reasonix/desktop/internal/desktop/open"
)

// open_local_path.go 是 OpenLocalPath 绑定面壳（tl1942 批次A）。路径安全门
// 在 internal/localopen（任务 944），打开编排已下沉 internal/desktop/open。
func (a *App) OpenLocalPath(path string) error {
	return open.OpenLocalPath(path)
}
