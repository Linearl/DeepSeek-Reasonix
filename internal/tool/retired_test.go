package tool

import "testing"

// TestRetiredToolsRegistry pins the retirement SSOT (tl2192): the list is
// non-empty and connect_tool_source stays registered as retired — the static
// gate (scripts/check-route-suggestion-tools.mjs) parses this map, so
// removing rows silently would reopen the ghost-suggestion drift.
func TestRetiredToolsRegistry(t *testing.T) {
	if len(RetiredTools) == 0 {
		t.Fatal("RetiredTools is empty; retirement rows must never be removed to keep the surface clean")
	}
	reason, ok := RetiredTools["connect_tool_source"]
	if !ok {
		t.Fatal("connect_tool_source missing from RetiredTools; its retirement record is load-bearing for the suggestion-surface gate")
	}
	if reason == "" {
		t.Fatal("RetiredTools entries must carry a reason")
	}
}
