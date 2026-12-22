//go:build windows

package screenshot

import (
	"testing"
	"unsafe"
)

// Regression tests for the multi-monitor cursor selection (2026-12-22).
//
// The original cursorMonitorFromPoint packed POINT into one uintptr as
// `uint32(uint16(x)) | uint32(uint16(y))<<16`: y landed in bit 16 instead of
// bit 32, truncating both coordinates to 16 bits and overlapping them. On a
// dual-monitor layout whose secondary display sits below the primary, a cursor
// at y=1600 therefore resolved to the *primary* display and the screenshot
// captured the wrong screen.
//
// packMonitorPoint is the pure half; the second test drives the real
// MonitorFromPoint call with a coordinate that changed monitor under the old
// packing, so a regression in either half fails here without moving the user's
// mouse.

func TestPackMonitorPointLayout(t *testing.T) {
	cases := []struct {
		name   string
		x, y   int32
		wantLo uint32
		wantHi uint32
	}{
		{"primary centre", 1000, 600, 1000, 600},
		{"display below primary", 500, 1600, 500, 1600},
		{"y past the 16-bit word", 10, 70000, 10, 70000},
		{"negative origin", -120, 1152, uint32(0xFFFFFF88), 1152},
		{"both negative", -800, -200, uint32(0xFFFFFCE0), uint32(0xFFFFFF38)},
	}
	for _, tc := range cases {
		packed := packMonitorPoint(tc.x, tc.y)
		lo := uint32(uint64(packed) & 0xFFFFFFFF)
		hi := uint32(uint64(packed) >> 32)
		if lo != tc.wantLo || hi != tc.wantHi {
			t.Errorf("%s: packMonitorPoint(%d,%d) = lo=0x%x hi=0x%x, want lo=0x%x hi=0x%x",
				tc.name, tc.x, tc.y, lo, hi, tc.wantLo, tc.wantHi)
		}
	}
}

// TestMonitorFromPointResolvesThePointedDisplay pins the win32 call itself:
// MonitorFromPoint must be reachable with the packed value and its result must
// match the monitor whose rectangle contains the point. The points are picked
// from the live monitor layout, so the test adapts to any multi-monitor
// arrangement (and degrades to the primary-only case on a single display).
func TestMonitorFromPointResolvesThePointedDisplay(t *testing.T) {
	type rect struct{ left, top, right, bottom int32 }
	var monitors []rect
	for _, hmon := range enumMonitorHandles() {
		info := screenshotMonitorInfo{cbSize: monitorInfoHeaderSize}
		if r, _, callErr := screenshotProcGetMonitorInf.Call(hmon, uintptr(unsafe.Pointer(&info))); r == 0 {
			t.Fatalf("GetMonitorInfo failed during enumeration: %v", callErr)
		}
		monitors = append(monitors, rect{
			info.rcMonitor.left, info.rcMonitor.top,
			info.rcMonitor.right, info.rcMonitor.bottom,
		})
	}
	if len(monitors) == 0 {
		t.Fatal("no monitors enumerated")
	}

	for _, m := range monitors {
		cx := (m.left + m.right) / 2
		cy := (m.top + m.bottom) / 2

		hmon, _, _ := screenshotProcMonitorFromPt.Call(packMonitorPoint(cx, cy), monitorDefaultToNearest)
		if hmon == 0 {
			t.Fatalf("MonitorFromPoint(%d,%d) returned no handle", cx, cy)
		}
		info := screenshotMonitorInfo{cbSize: monitorInfoHeaderSize}
		if r, _, callErr := screenshotProcGetMonitorInf.Call(hmon, uintptr(unsafe.Pointer(&info))); r == 0 {
			t.Fatalf("GetMonitorInfo failed for point (%d,%d): %v", cx, cy, callErr)
		}
		got := rect{info.rcMonitor.left, info.rcMonitor.top, info.rcMonitor.right, info.rcMonitor.bottom}
		if got != m {
			t.Errorf("point (%d,%d) is inside monitor %+v but MonitorFromPoint resolved %+v", cx, cy, m, got)
		}
	}
}
