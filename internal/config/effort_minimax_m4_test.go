package config

import (
	"strings"
	"testing"
)

// Task tl2028: the /effort menu and validation for MiniMax-M4 must mirror the
// provider-layer capability (reasoning_effort low..max, no thinking-off), on
// both the international host and the China host (api.minimax.cn). Before the
// fix an M4 entry was misread as M3 and offered the binary adaptive|disabled
// menu (or nothing at all on .cn).

func TestEffortCapabilityMiniMaxM4(t *testing.T) {
	for _, host := range []string{"https://api.minimaxi.com/v1", "https://api.minimax.cn/v1"} {
		for _, model := range []string{"MiniMax-M4", "MiniMax-M4-Flash"} {
			e := &ProviderEntry{Kind: "openai", BaseURL: host, Model: model}
			cap := EffortCapabilityForEntry(e)
			if !cap.Supported {
				t.Fatalf("%s + %s entry should expose /effort, got %+v", host, model, cap)
			}
			want := []string{"auto", "low", "medium", "high", "xhigh", "max"}
			if strings.Join(cap.Levels, ",") != strings.Join(want, ",") {
				t.Fatalf("%s + %s: levels = %v, want %v", host, model, cap.Levels, want)
			}
			for i, l := range cap.Levels {
				if l == "disabled" || l == "adaptive" {
					t.Errorf("%s + %s: levels[%d] = %q — M3 binary vocabulary leaked into the M4 menu", host, model, i, l)
				}
			}
			if cap.Default != "auto" {
				t.Errorf("%s + %s: default = %q, want auto", host, model, cap.Default)
			}
		}
	}
}

func TestNormalizeEffortMiniMaxM4(t *testing.T) {
	e := &ProviderEntry{Kind: "openai", BaseURL: "https://api.minimax.cn/v1", Model: "MiniMax-M4"}
	cases := []struct {
		in, want string
	}{
		{"auto", ""},
		{"low", "low"},
		{"medium", "medium"},
		{"high", "high"},
		{"xhigh", "xhigh"},
		{"max", "max"},
		{"XHIGH", "xhigh"}, // case-insensitive
		// M3-era stored value the old binary menu offered M4 users (M4 was
		// misread as M3 before the fix): "adaptive" means provider-default ==
		// auto on M4, so it folds instead of failing every already-persisted
		// entry.
		{"adaptive", ""},
	}
	for _, tc := range cases {
		got, err := NormalizeEffort(e, tc.in)
		if err != nil {
			t.Errorf("NormalizeEffort(%q) returned error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("NormalizeEffort(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	// Thinking-off requests must fail fast: M4 400s thinking.type=disabled
	// ("requires adaptive thinking").
	for _, in := range []string{"disabled", "off", "none", "turbo"} {
		_, err := NormalizeEffort(e, in)
		if err == nil {
			t.Errorf("NormalizeEffort(%q) should be rejected", in)
			continue
		}
		if !strings.Contains(err.Error(), "low|medium|high|xhigh|max") {
			t.Errorf("NormalizeEffort(%q) error = %q, want the usage hint", in, err.Error())
		}
	}
}

func TestMigrateStoredMiniMaxEffortM4(t *testing.T) {
	m4 := &ProviderEntry{Kind: "openai", BaseURL: "https://api.minimaxi.com/v1", Model: "MiniMax-M4"}
	if got := migrateStoredMiniMaxEffort(m4, "adaptive"); got != "" {
		t.Errorf("M4 stored adaptive = %q, want \"\" (auto) so boot Validate passes", got)
	}
	// "disabled" is NOT folded: it asked for thinking-off, which must surface
	// as an actionable boot error rather than silently becoming max thinking.
	if got := migrateStoredMiniMaxEffort(m4, "disabled"); got != "disabled" {
		t.Errorf("M4 stored disabled = %q, want it preserved for the boot error", got)
	}
	if got := migrateStoredMiniMaxEffort(m4, "high"); got != "high" {
		t.Errorf("M4 stored high = %q, want high unchanged", got)
	}
}

func TestEffectiveEffortMiniMaxM4MigratesAdaptive(t *testing.T) {
	e := &ProviderEntry{Kind: "openai", BaseURL: "https://api.minimax.cn/v1", Model: "MiniMax-M4", Effort: "adaptive"}
	if got := EffectiveEffort(e); got != "" {
		t.Errorf("EffectiveEffort(stored adaptive on M4) = %q, want \"\" (auto)", got)
	}
	e2 := &ProviderEntry{Kind: "openai", BaseURL: "https://api.minimax.cn/v1", Model: "MiniMax-M4", Effort: "low"}
	if got := EffectiveEffort(e2); got != "low" {
		t.Errorf("EffectiveEffort(stored low on M4) = %q, want low", got)
	}
}
