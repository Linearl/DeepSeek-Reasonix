package control

import (
	"slices"
	"testing"

	"reasonix/internal/injectionvisibility"
)

// tl2508：后台唤醒标记 ↔ SSOT background_wake_turn lead 同步钉（任务553
// 自动轮标记改文案时必须同步 rules.json，漂移即红）。
func TestSSOTCarriesBackgroundWakeMarker(t *testing.T) {
	rs := injectionvisibility.Default()
	inj, ok := rs.InjectionByID(injectionvisibility.IDBackgroundWakeTurn)
	if !ok || inj.Action != injectionvisibility.ActionVisible {
		t.Fatalf("background_wake_turn entry/action wrong: %v %q", ok, inj.Action)
	}
	if !slices.Contains(inj.Leads, BackgroundWakeTurnMarker) {
		t.Fatalf("SSOT background_wake_turn missing marker %q", BackgroundWakeTurnMarker)
	}
}
