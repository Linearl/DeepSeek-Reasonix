package main

import (
	"reasonix/desktop/internal/desktop/window"
)

// window_state.go 是 SaveWindowState 绑定面壳（tl1942 批次A）。窗口几何的读取、
// 校验、持久化逻辑已下沉 internal/desktop/window；DesktopWindowState 以类型别名
// 保持 main 侧引用与 wails 绑定模型名零漂移。
type DesktopWindowState = window.DesktopWindowState


