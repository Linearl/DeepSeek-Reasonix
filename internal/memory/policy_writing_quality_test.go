package memory

import (
	"strings"
	"testing"
)

// TestPolicyBlockTeachesWritingQuality pins the memory writing-quality guide
// (20261002 prompt research, report §4.1 #2): the four-type typology, dedup
// against the loaded index, and the "not what the repo records" exclusion.
// Recall had policy guidance; writing quality had only the remember tool
// description until this block gained its second half.
func TestPolicyBlockTeachesWritingQuality(t *testing.T) {
	set := &Set{Store: Store{Dir: "/memory/project"}}
	block := set.PolicyBlock()
	for _, want := range []string{
		"`user` (who the user is",
		"`feedback` (how they want you to work, with the why)",
		"`project` (ongoing goals or constraints not derivable from the code or git history)",
		"`reference` (a pointer to an external resource)",
		"instead of creating a near-duplicate",
		"save the non-obvious point behind it",
	} {
		if !strings.Contains(block, want) {
			t.Fatalf("PolicyBlock missing writing-quality guidance %q:\n%s", want, block)
		}
	}
	// The reading-side rule predates the writing guide and has its own
	// consumers; the extension must not crowd it out.
	if !strings.Contains(block, "background rather than standing instructions") {
		t.Fatalf("PolicyBlock lost the stale-background reading rule:\n%s", block)
	}
}

// TestPolicyBlockStaysBounded keeps the guide a compact policy paragraph, not
// a manual: it sits in the cache-stable prefix of every memory-enabled session.
func TestPolicyBlockStaysBounded(t *testing.T) {
	set := &Set{Store: Store{Dir: "/memory/project"}}
	if got := len(set.PolicyBlock()); got > 1600 {
		t.Fatalf("PolicyBlock grew to %d bytes; keep the writing guide compact", got)
	}
}

type policyRequirement struct {
	name string
	want string
}

var consolidationRequirements = []policyRequirement{
	{name: "action_distill_with_remember", want: "distill a reusable lesson with `remember`"},
	{name: "trigger_recurring_issue", want: "recurring issue is fixed"},
	{name: "trigger_user_correction", want: "user corrects your judgment"},
	{name: "trigger_second_mechanism_fix", want: "same mechanism is fixed a second time"},
	{name: "format_one_line_lesson", want: "one-line lesson"},
	{name: "format_mechanism", want: "the mechanism"},
	{name: "format_verifiable_criterion", want: "verifiable criterion"},
	{name: "format_key_files_locations", want: "key files/locations"},
}

func checkConsolidationPolicy(block string) []string {
	var missing []string
	for _, req := range consolidationRequirements {
		if !strings.Contains(block, req.want) {
			missing = append(missing, req.name+" ("+req.want+")")
		}
	}
	return missing
}

// TestPolicyBlockLessonConsolidationMatrix verifies tl1946: PolicyBlock teaches
// the three high-signal triggers for distilling a lesson with remember, the
// required four-field lesson format, and places the rule before the
// repository-exclusion sentence.
func TestPolicyBlockLessonConsolidationMatrix(t *testing.T) {
	set := &Set{Store: Store{Dir: "/memory/project"}}
	block := set.PolicyBlock()

	for _, req := range consolidationRequirements {
		t.Run(req.name, func(t *testing.T) {
			if !strings.Contains(block, req.want) {
				t.Fatalf("PolicyBlock missing %s (%q):\n%s", req.name, req.want, block)
			}
		})
	}

	dedupAnchor := "instead of creating a near-duplicate."
	consolidationAnchor := "Proactively distill a reusable lesson"
	exclusionAnchor := "Do not save what the repository already records"

	dedupIdx := strings.Index(block, dedupAnchor)
	consolidationIdx := strings.Index(block, consolidationAnchor)
	exclusionIdx := strings.Index(block, exclusionAnchor)

	if dedupIdx < 0 || consolidationIdx < 0 || exclusionIdx < 0 {
		t.Fatalf("PolicyBlock missing ordering anchors (dedup=%d, consolidation=%d, exclusion=%d):\n%s",
			dedupIdx, consolidationIdx, exclusionIdx, block)
	}
	if !(dedupIdx < consolidationIdx && consolidationIdx < exclusionIdx) {
		t.Fatalf("consolidation rule must sit after dedup and before repo-exclusion (dedup=%d, consolidation=%d, exclusion=%d)",
			dedupIdx, consolidationIdx, exclusionIdx)
	}
}

// TestPolicyBlockConsolidationDualAndNonGoals pairs a red-on-removal dual check
// (stripping the consolidation sentence must trip the matrix) with a non-goal
// guard ensuring self-evolution / prompt-rewriting scope never leaks into the
// cache-stable system policy.
func TestPolicyBlockConsolidationDualAndNonGoals(t *testing.T) {
	set := &Set{Store: Store{Dir: "/memory/project"}}
	block := set.PolicyBlock()

	if missing := checkConsolidationPolicy(block); len(missing) != 0 {
		t.Fatalf("PolicyBlock failed consolidation matrix before dual strip: %v", missing)
	}

	const consolidationClause = "Proactively distill a reusable lesson with `remember` whenever a recurring issue is fixed, the user corrects your judgment, or the same mechanism is fixed a second time: state the one-line lesson, the mechanism, a verifiable criterion, and the key files/locations. "
	stripped := strings.Replace(block, consolidationClause, "", 1)
	if stripped == block {
		t.Fatalf("dual test setup failed: consolidation clause not found in PolicyBlock:\n%s", block)
	}
	missingAfterStrip := checkConsolidationPolicy(stripped)
	if len(missingAfterStrip) != len(consolidationRequirements) {
		t.Fatalf("stripping consolidation clause should fail all %d requirements, got %d missing: %v",
			len(consolidationRequirements), len(missingAfterStrip), missingAfterStrip)
	}

	lower := strings.ToLower(block)
	for _, forbidden := range []string{
		"self-evolv",
		"auto-evolve",
		"self-improv",
		"rewrite prompt",
		"modify system prompt",
		"edit system prompt",
	} {
		if strings.Contains(lower, forbidden) {
			t.Fatalf("PolicyBlock violated non-goal guard by containing %q:\n%s", forbidden, block)
		}
	}
}
