package screenshot

import (
	"runtime"
	"testing"
)

// screenshot_stub_live_test.go 承载原 screenshot_app_test.go 的平台桩显式失败
// 用例（tl1942 批次A：被测 screenMetricsAtCursor/virtualScreenMetrics 属本包
// 平台变体内部，测试随域；行为断言不变——非 Windows 桩必须显式报错不假绿）。

func TestCaptureScreenAtCursorStubFailsOffWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("real capture needs a display; stub contract is non-Windows only")
	}
	if _, _, _, _, err := CaptureScreenAtCursor("out.png"); err == nil {
		t.Fatal("non-Windows stub must fail explicitly")
	}
	if _, err := screenMetricsAtCursor(); err == nil {
		t.Fatal("non-Windows stub must fail explicitly")
	}
	if _, err := virtualScreenMetrics(); err == nil {
		t.Fatal("non-Windows stub must fail explicitly")
	}
	if _, err := CaptureVirtualScreenPNG("out.png"); err == nil {
		t.Fatal("non-Windows stub must fail explicitly")
	}
	if _, _, err := CursorMonitorKey(); err == nil {
		t.Fatal("non-Windows stub must fail explicitly")
	}
}
