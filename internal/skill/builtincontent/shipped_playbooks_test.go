package builtincontent_test

import (
	"slices"
	"testing"

	"reasonix/internal/skill/builtincontent"
)

// Task 116: the MiMo-derived playbooks ship INSIDE the binary. A user must not
// have to install anything for them to show up in the skills catalog, and a
// missing description would render as a blank catalog line.
func TestShippedPlaybooksAreEmbedded(t *testing.T) {
	items, err := builtincontent.All()
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]builtincontent.SkillMarkdown{}
	for _, item := range items {
		byName[item.Name] = item
	}
	for _, old := range []string{"ll-cdp-reasonix-debug", "desktop-automation"} {
		if _, ok := byName[old]; ok || slices.Contains(builtincontent.ShippedPlaybookNames, old) {
			t.Fatalf("legacy UI skill %q is still registered", old)
		}
	}
	for _, want := range []string{
		"reasonix-guide",
		"ll-fork-guide",
		"deep-research",
		"data-analytics",
		"memory-search",
		"gh-issue-submit",
		"gh-issue-triage",
		"ll-iteration-intake",
		"ll-iteration-plan",
		"ll-iteration-dev",
		"ll-iteration-audit-fix",
		"ll-iteration-review",
		"ll-zcode-collaboration",
		"ll-update",
		"ll-workflow-core",
<<<<<<< HEAD
		"ll-cdp-reasonix-debug",
		"ll-tasklist-management",
=======
		"rx-ui-acceptance",
>>>>>>> 9d70d6a42d
		"ll-memory-distill",
		"react-best-practices",
		"feature-boundary-planner",
		"dogfood",
	} {
		sk, ok := byName[want]
		if !ok {
			t.Fatalf("embedded skill %q is missing; have %v", want, byName)
		}
		if sk.Description == "" {
			t.Fatalf("embedded skill %q has no description", want)
		}
		// ll-fork-guide (user-authored, task 430) has no runAs frontmatter;
		// parseRunAs defaults an empty value to inline, so "" is acceptable.
		if sk.RunAs != "inline" && sk.RunAs != "" {
			t.Fatalf("embedded skill %q runAs = %q, want inline", want, sk.RunAs)
		}
	}
}
