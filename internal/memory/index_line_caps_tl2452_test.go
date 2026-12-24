// tl2452: the three index render lines must each truncate the description to
// their declared cap, and the two 150-rune lines (injected + provider) must
// render identical descriptions. A future divergence — a line silently losing
// its truncation or drifting off the shared cap — re-opens the
// uncapped-provider-line hole this gate closes, so any of those breaks turns
// this test red.
package memory

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// indexLineDescription extracts the description tail of a rendered index line:
// everything after the scope/type marker's closing "] ". The fixtures below
// keep brackets out of titles and descriptions, so the last "] " separator is
// the marker's.
func indexLineDescription(line string) string {
	i := strings.LastIndex(line, "] ")
	if i < 0 {
		return ""
	}
	return line[i+2:]
}

// TestIndexLineDescriptionCapsConsistent feeds the same over-cap description
// to all three render lines and asserts each stays within its declared cap
// (constants, not literals — retuning a cap retunes the assertion with it),
// with an ellipsis proving truncation happened; the injected and provider
// lines must additionally agree byte for byte (tl2452: the provider line
// reuses the injected cap, not a diverging copy).
func TestIndexLineDescriptionCapsConsistent(t *testing.T) {
	long := strings.Repeat("长", 300) // over every declared cap
	m := Memory{
		Name: "cap-check", Title: "Cap check",
		Description: long, Type: TypeProject, Scope: FactScopeProject, Body: "b",
	}
	cases := []struct {
		name string
		line string
		cap  int
	}{
		{"persisted", renderIndexLine(m.Name, m), IndexDescriptionMaxRunes},
		{"injected", renderInjectionLine(m), InjectionDescriptionRunes},
		{"provider", renderQualifiedIndexLine(m), InjectionDescriptionRunes},
	}
	descs := make(map[string]string, len(cases))
	for _, tc := range cases {
		desc := indexLineDescription(tc.line)
		descs[tc.name] = desc
		if got := utf8.RuneCountInString(desc); got > tc.cap+1 { // +1 ellipsis
			t.Fatalf("%s line description %d runes, want ≤ %d+ellipsis: %s", tc.name, got, tc.cap, desc)
		}
		if !strings.HasSuffix(desc, "…") {
			t.Fatalf("%s line did not truncate the over-cap description: %s", tc.name, desc)
		}
	}
	if descs["injected"] != descs["provider"] {
		t.Fatalf("injected and provider descriptions diverged:\n injected: %s\n provider: %s",
			descs["injected"], descs["provider"])
	}
}

// Over-cap input aside, a within-cap description must pass through all three
// lines untouched — the caps bound cost, they do not rewrite short content.
func TestIndexLineDescriptionsPassThroughShortInput(t *testing.T) {
	m := Memory{
		Name: "short-desc", Title: "Short desc",
		Description: "This project deploys to eu-central-1", Type: TypeProject,
		Scope: FactScopeProject, Body: "b",
	}
	for _, tc := range []struct {
		name string
		desc string
	}{
		{"persisted", indexLineDescription(renderIndexLine(m.Name, m))},
		{"injected", indexLineDescription(renderInjectionLine(m))},
		{"provider", indexLineDescription(renderQualifiedIndexLine(m))},
	} {
		if tc.desc != m.Description {
			t.Fatalf("%s line altered a within-cap description: %q", tc.name, tc.desc)
		}
	}
}
