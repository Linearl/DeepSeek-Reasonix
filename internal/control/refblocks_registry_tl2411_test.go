package control

import (
	"reflect"
	"testing"

	"reasonix/internal/agent"
)

// TestStripReferencedContextPrefixTagRegistryAnchor is the B1/B3 tripwire:
// the registry must be exactly the seven tags appendRefBlock emits today.
// A new eighth tag means BOTH the registry and this anchor change on purpose;
// a regression back to the old four-tag whitelist trips this too. The
// completeness half (every appendRefBlock call site uses a registered tag)
// lives in refs_tags_ast_tl2411_test.go.
func TestStripReferencedContextPrefixTagRegistryAnchor(t *testing.T) {
	want := []string{"file", "dir", "resource", "image", "audio", "video", "path-instructions"}
	if !reflect.DeepEqual(agent.ReferenceBlockTags, want) {
		t.Fatalf("agent.ReferenceBlockTags = %v, want exactly %v; if appendRefBlock learned a new tag, register it AND update this anchor", agent.ReferenceBlockTags, want)
	}
}

// A1: every tag in the registry must strip to exactly the user's own text.
// Cases are generated from the registry, so a newly registered tag is covered
// automatically (after the anchor above is consciously updated).
func TestStripReferencedContextPrefixEveryTag(t *testing.T) {
	for _, tag := range agent.ReferenceBlockTags {
		t.Run(tag, func(t *testing.T) {
			input := refPreamble(refBlockSample(tag, `path="doc.md"`, "REFBODY")) + "\n\n用户的正文"
			got := StripReferencedContextPrefix(input)
			if got != "用户的正文" {
				t.Fatalf("StripReferencedContextPrefix(<%s> block) = %q, want %q — referenced content leaked into the user-visible text", tag, got, "用户的正文")
			}
		})
	}
}

// A4: after the merge there is exactly one strip core; the exported control
// entry must be a pure pass-through of it (B5 trips when one path is edited
// while the other is not — impossible to drift with a pass-through, but this
// pins the contract).
func TestStripReferencedContextPrefixDelegatesToAgentCore(t *testing.T) {
	input := refPreamble(
		refBlockSample("path-instructions", `target="docs/AGENTS.md"`, "instructions"),
		refBlockSample("audio", `path="a.mp3"`, "[audio]"),
		refBlockSample("video", `path="v.mp4"`, "[video]"),
		refBlockSample("file", `path="f.md"`, "file body"),
	) + "\n\n用户的正文"
	want := agent.StripReferencedContextBlocks(input)
	got := StripReferencedContextPrefix(input)
	if got != want {
		t.Fatalf("StripReferencedContextPrefix = %q, agent core = %q — the two strip paths diverged (B5)", got, want)
	}
}
