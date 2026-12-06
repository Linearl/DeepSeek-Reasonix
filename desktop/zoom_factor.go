package main

import (
	"reasonix/desktop/internal/desktop/window"
)

// zoom_factor.go 是缩放/重启三个绑定方法的壳（tl1942 批次A）。缩放偏好的读写
// 与进程重启逻辑已下沉 internal/desktop/window；DesktopZoomFactor 以类型别名
// 保持 wails 绑定模型名零漂移。
type DesktopZoomFactor = window.DesktopZoomFactor






