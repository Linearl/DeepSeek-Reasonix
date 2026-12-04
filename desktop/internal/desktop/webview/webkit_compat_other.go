//go:build !linux || !cgo

package webview

func ScheduleWebKitSignalHandlerRepair() {}

func RepairWebKitSignalHandlers() {}
