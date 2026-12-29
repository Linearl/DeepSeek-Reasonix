package config

import (
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// Keep old files readable and preserve their values when editing other settings.
func TestLegacySessionCollabHopLimitRoundTrip(t *testing.T) {
	for _, n := range []int{0, 5, 1000} {
		c := Default()
		c.Agent.SessionCollabHopLimit = n
		c.Desktop.SessionCollabHopLimit = n
		rendered := RenderTOML(c)
		if strings.Contains(rendered, "cross-session chain ceiling") {
			t.Fatal("obsolete settings guidance")
		}
		var got Config
		if _, err := toml.Decode(rendered, &got); err != nil {
			t.Fatal(err)
		}
		if got.Agent.SessionCollabHopLimit != n || got.Desktop.SessionCollabHopLimit != n {
			t.Fatalf("lost legacy %d: agent=%d desktop=%d", n, got.Agent.SessionCollabHopLimit, got.Desktop.SessionCollabHopLimit)
		}
	}
}
