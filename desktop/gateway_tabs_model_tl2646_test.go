package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// The gateway's model and effort must describe the same session. In
// particular a display label cannot disambiguate two providers.
func TestTabsListCarriesBoundModelTL2646(t *testing.T) {
	app, tab := newTabsBridgeFixtureTL2222(t)
	for _, tc := range []struct{ ref, effort string }{
		{"a/shared", "high"}, {"b/shared", "max"}, {"  a/shared  ", "auto"}, {"", ""},
	} {
		app.mu.Lock()
		tab.Model = tc.ref
		level := tc.effort
		tab.Effort = &level
		app.mu.Unlock()
		entry, found := app.gatewayTabEntry(tab.ID)
		if !found {
			t.Fatal("missing tab")
		}
		wire, err := json.Marshal(entry)
		if err != nil {
			t.Fatal(err)
		}
		var actual map[string]any
		if err = json.Unmarshal(wire, &actual); err != nil {
			t.Fatal(err)
		}
		if tc.ref == "" {
			if _, ok := actual["modelRef"]; ok {
				t.Fatal("empty modelRef must be omitted for an unbound tab")
			}
			continue
		}
		if actual["modelRef"] != strings.TrimSpace(tc.ref) || actual["effort"] != tc.effort {
			t.Errorf("modelRef=%v effort=%v, want %q %q", actual["modelRef"], actual["effort"], strings.TrimSpace(tc.ref), tc.effort)
		}
	}
}
