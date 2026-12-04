package main

import (
	"reasonix/desktop/internal/desktop/window"
)

// zoom_factor.go 是缩放/重启三个绑定方法的壳（tl1942 批次A）。缩放偏好的读写
// 与进程重启逻辑已下沉 internal/desktop/window；DesktopZoomFactor 以类型别名
// 保持 wails 绑定模型名零漂移。
type DesktopZoomFactor = window.DesktopZoomFactor

// GetDesktopZoomFactor 返回已持久化的重启缩放系数；未设置时 1.0。
func (a *App) GetDesktopZoomFactor() float64 {
	return window.GetDesktopZoomFactor()
}

// SetDesktopZoomFactor 持久化下次启动生效的缩放系数（钳制在 0.5–2.0）。
func (a *App) SetDesktopZoomFactor(factor float64) error {
	return window.SetDesktopZoomFactor(factor)
}

// RestartApplication 以同参数重启整个进程使新缩放系数生效。
func (a *App) RestartApplication() error {
	return window.RestartApplication()
}
