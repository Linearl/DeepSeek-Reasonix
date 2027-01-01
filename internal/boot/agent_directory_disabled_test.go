package boot

import (
	"testing"

	"reasonix/internal/skill"
)

func TestAgentDirectoryRetainsOnlyExplicitDisabledSubagents(t *testing.T) {
	opts := skill.Options{ProjectRoot: t.TempDir(), HomeDir: t.TempDir()}
	all := skill.New(opts)
	opts.DisabledNames = []string{"explore", "review"}
	filtered := skill.New(opts)
	if _, ok := filtered.Read("explore"); ok {
		t.Fatal("disabled agent was executable")
	}
	entries := agentTypeEntries(filtered, nil, all, []string{"explore", "unknown"})()
	matches := 0
	for _, e := range entries {
		switch e.Name {
		case "explore":
			matches++
			if e.Description != "" || e.Source != "skill" {
				t.Fatalf("unexpected disabled metadata: %+v", e)
			}
		case "review", "unknown":
			t.Fatalf("unrelated profile leaked: %q", e.Name)
		}
	}
	if matches != 1 {
		t.Fatalf("want one disabled entry, got %d", matches)
	}
}
