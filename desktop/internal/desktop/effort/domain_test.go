package effort

import (
	"reflect"
	"testing"

	"reasonix/internal/config"
)

// tl2087 域包单测：纯能力映射/投影核（自根随迁的 desktopSubagentEffort* /
// desktopDefaultModelEffortDomain / providerEffortTargetNames / effortForTabDirect
// 映射段的直接对偶）。集成面（App.Settings/EffortDomainForRef/SkillsSettings）由
// 根 subagent_effort_domain_test.go / app_effort_fold_1161_test.go 继续把守。

func testConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg := &config.Config{}
	must := func(err error) {
		if err != nil {
			t.Fatalf("UpsertProvider: %v", err)
		}
	}
	must(cfg.UpsertProvider(config.ProviderEntry{
		Name: "mimo", Kind: "openai",
		BaseURL: "https://api.xiaomimimo.com/v1",
		Models:  []string{"mimo-v2.6-flash", "mimo-v2.5-pro"},
		Model:   "mimo-v2.6-flash",
	}))
	must(cfg.UpsertProvider(config.ProviderEntry{
		Name: "deepseek", Kind: "openai",
		BaseURL: "https://api.deepseek.com",
		Models:  []string{"deepseek-v4-flash", "deepseek-v4-pro"},
		Model:   "deepseek-v4-flash",
	}))
	return cfg
}

// InfoForEntry: a MiMo entry keeps the honest tier menu (auto-prefixed) and
// never claims an unsupported shape fold for a config-free entry.
func TestInfoForEntryMimoMenu(t *testing.T) {
	cfg := testConfig(t)
	entry, ok := cfg.ResolveModel("mimo/mimo-v2.6-flash")
	if !ok {
		t.Fatal("resolve mimo entry")
	}
	info := InfoForEntry(entry)
	if !info.Supported {
		t.Fatalf("mimo entry unsupported: %+v", info)
	}
	if info.Current != "auto" || info.Default == "" {
		t.Fatalf("info current/default = %q/%q, want auto + a concrete default", info.Current, info.Default)
	}
	if len(info.Levels) == 0 || info.Levels[0] != "auto" {
		t.Fatalf("levels = %v, want auto-prefixed menu", info.Levels)
	}
}

// InfoForEntry: an entry without any effort capability reports unsupported
// with the defined empty shape (the composer renders a disabled control).
func TestInfoForEntryUnsupportedShape(t *testing.T) {
	entry := &config.ProviderEntry{Name: "plain", Kind: "openai", BaseURL: "https://example.invalid/v1", Models: []string{"m"}, Model: "m"}
	info := InfoForEntry(entry)
	if info.Supported {
		t.Fatalf("plain entry claims support: %+v", info)
	}
	if info.Current != "auto" || info.Default != "" || len(info.Levels) != 0 || len(info.Options) != 0 {
		t.Fatalf("unsupported shape = %+v, want Current auto + empty levels/options", info)
	}
}

// SubagentModelRef: the inherit chain — explicit ref wins, then
// agent.subagent_model, then default model, then the new-session chat model.
func TestSubagentModelRefChain(t *testing.T) {
	cfg := testConfig(t)
	if got := SubagentModelRef(cfg, "deepseek/deepseek-v4-pro"); got != "deepseek/deepseek-v4-pro" {
		t.Fatalf("explicit ref = %q", got)
	}
	if got := SubagentModelRef(cfg, ""); got != "mimo/mimo-v2.6-flash" {
		t.Fatalf("inherit ref = %q, want the default model ref", got)
	}
	cfg.DefaultModel = ""
	cfg.Agent.SubagentModel = "deepseek/deepseek-v4-flash"
	if got := SubagentModelRef(cfg, ""); got != "deepseek/deepseek-v4-flash" {
		t.Fatalf("subagent_model ref = %q", got)
	}
	if got := SubagentModelRef(nil, ""); got != "" {
		t.Fatalf("nil cfg ref = %q, want empty", got)
	}
}

// SubagentDomain: an empty stored level is auto and always applies; a stored
// level the effective model cannot reach is flagged as dropped.
func TestSubagentDomainApplies(t *testing.T) {
	cfg := testConfig(t)
	levels, fold, applies := SubagentDomain(cfg, "", "")
	if !applies {
		t.Fatal("empty stored level must always apply")
	}
	if len(levels) == 0 || levels[0] != "auto" {
		t.Fatalf("levels = %v, want auto-prefixed", levels)
	}
	// The default model is the MiMo entry — its documented 8-level vocabulary
	// is the one identity mark display surfaces fold onto the four tiers
	// (task effortfix2; a capability-registry-served deepseek menu is not).
	if !fold {
		t.Fatal("the MiMo identity mark must ride the menu (AliasFold=true)")
	}
	// The inherit chain resolves to the default (MiMo) model, whose documented
	// scale includes ultra — the same stored level is dropped on the
	// deepseek registry vocabulary (tops at max, no ultra alias), and the
	// flag flips with the effective model.
	_, _, applies = SubagentDomain(cfg, "deepseek/deepseek-v4-flash", "ultra")
	if applies {
		t.Fatal("ultra must be flagged as dropped for the deepseek registry vocabulary")
	}
	// MiMo documents ultra in its 8-level scale, so the same stored level
	// applies there — the flag is per effective model, not global.
	_, _, applies = SubagentDomain(cfg, "mimo/mimo-v2.5-pro", "ultra")
	if !applies {
		t.Fatal("ultra must apply on the MiMo entry whose scale documents it")
	}
}

// DefaultModelDomain: an empty/auto default falls back to the new-session
// chat model; an unresolvable config yields the empty (disabled) domain.
func TestDefaultModelDomainFallbacks(t *testing.T) {
	levels, fold := DefaultModelDomain(nil)
	if len(levels) != 0 || fold {
		t.Fatalf("nil cfg domain = %v/%v, want empty", levels, fold)
	}
	cfg := testConfig(t)
	cfg.DefaultModel = ""
	levels, _ = DefaultModelDomain(cfg)
	if len(levels) == 0 || levels[0] != "auto" {
		t.Fatalf("new-session fallback levels = %v, want the resolved chat model's menu", levels)
	}
	cfg.Providers = nil
	levels, _ = DefaultModelDomain(cfg)
	if len(levels) != 0 {
		t.Fatalf("unresolvable levels = %v, want empty", levels)
	}
}

// ProviderTargetNames: the write fans out to official-family siblings sharing
// the kind; unknown/plain configs return just the entry itself.
func TestProviderTargetNames(t *testing.T) {
	cfg := testConfig(t)
	// The family fan-out keys on the canonical official name: only the
	// literal siblings "deepseek-flash"/"deepseek-pro" canonicalize to
	// "deepseek" (load.go canonicalDesktopOfficialProviderName).
	if err := cfg.UpsertProvider(config.ProviderEntry{
		Name: "deepseek-pro", Kind: "openai",
		BaseURL: "https://api.deepseek.com",
		Models:  []string{"deepseek-v4-pro"}, Model: "deepseek-v4-pro",
	}); err != nil {
		t.Fatalf("upsert sibling: %v", err)
	}
	entry, ok := cfg.ResolveModel("deepseek/deepseek-v4-flash")
	if !ok {
		t.Fatal("resolve deepseek entry")
	}
	got := ProviderTargetNames(cfg, entry)
	want := []string{"deepseek", "deepseek-pro"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("targets = %v, want family %v (sibling same official kind)", got, want)
	}
	mimo, ok := cfg.ResolveModel("mimo/mimo-v2.6-flash")
	if !ok {
		t.Fatal("resolve mimo entry")
	}
	if got := ProviderTargetNames(cfg, mimo); !reflect.DeepEqual(got, []string{"mimo"}) {
		t.Fatalf("mimo targets = %v, want solo", got)
	}
	if got := ProviderTargetNames(nil, entry); got != nil {
		t.Fatalf("nil cfg targets = %v, want nil", got)
	}
}
