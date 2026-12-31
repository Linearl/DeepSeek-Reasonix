package tool

import "testing"

// TestRetiredToolsRegistry pins the retirement SSOT (tl2192): the list is
// non-empty and withdrawn tools stay registered as retired — the static
// gate (scripts/check-route-suggestion-tools.mjs) parses this map, so
// removing rows silently would reopen the ghost-suggestion drift.
func TestRetiredToolsRegistry(t *testing.T) {
	for _, name := range []string{"connect_tool_source", "tool_recovery"} {
		if RetiredTools[name] == "" {
			t.Errorf("%s missing retirement record or reason", name)
		}
	}
	for _, name := range KnownToolNames() {
		if _, retired := RetiredTools[name]; retired {
			t.Errorf("retired tool %s still advertised as a known identity", name)
		}
	}
}
