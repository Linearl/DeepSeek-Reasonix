//go:build windows

package tray

import "testing"

func TestWindowsTrayIconUsesICOBytes(t *testing.T) {
	if len(TrayIconBytes) < 4 {
		t.Fatalf("tray icon is too small: %d bytes", len(TrayIconBytes))
	}
	if TrayIconBytes[0] != 0x00 || TrayIconBytes[1] != 0x00 || TrayIconBytes[2] != 0x01 || TrayIconBytes[3] != 0x00 {
		t.Fatalf("Windows tray icon must be ICO bytes, got header % x", TrayIconBytes[:4])
	}
}
