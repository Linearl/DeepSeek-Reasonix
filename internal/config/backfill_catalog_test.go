package config

import (
	"path/filepath"
	"reasonix/internal/provider"
	"reasonix/internal/provider/openai"
	"reflect"
	"testing"

	"github.com/BurntSushi/toml"
)

func TestBackfillDeepSeekProRestoresPro(t *testing.T) {
	c := &Config{Providers: []ProviderEntry{
		{Name: "deepseek-flash", Kind: "openai", BaseURL: "https://api.deepseek.com", Model: "deepseek-v4-flash", APIKeyEnv: "DEEPSEEK_API_KEY"},
	}}
	backfillDeepSeekPro(c)
	pro := hasModel(c, "deepseek-v4-pro")
	if pro == nil {
		t.Fatal("deepseek-v4-pro not restored")
	} else if pro.Price == nil || pro.Price.Output != 3.96 || pro.Price.Currency != "$" {
		t.Errorf("pro price = %+v, want default USD preset", pro.Price)
	}
}

func TestBackfillDeepSeekProUsesConfiguredLanguage(t *testing.T) {
	// Language no longer selects list-price tables; backfill uses USD official
	// defaults unless the sibling provider freezes a billing_currency.
	c := &Config{Language: "zh", Providers: []ProviderEntry{
		{Name: "deepseek-flash", Kind: "openai", BaseURL: "https://api.deepseek.com", Model: "deepseek-v4-flash", APIKeyEnv: "DEEPSEEK_API_KEY", BillingCurrency: "CNY", Price: deepSeekV4FlashPriceCNY()},
	}}
	backfillDeepSeekPro(c)
	pro := hasModel(c, "deepseek-v4-pro")
	if pro == nil {
		t.Fatal("deepseek-v4-pro not restored")
	}
	// Pro inherits from template using DeepSeekOfficialPricingCurrency (sibling billing).
	if pro.Price == nil {
		t.Fatal("pro price missing")
	}
}

func TestBackfillDeepSeekProInheritsKeyEnv(t *testing.T) {
	c := &Config{Providers: []ProviderEntry{
		{Name: "deepseek-flash", Kind: "openai", BaseURL: "https://api.deepseek.com", Model: "deepseek-v4-flash", APIKeyEnv: "MY_DS_KEY"},
	}}
	backfillDeepSeekPro(c)
	if pro := hasModel(c, "deepseek-v4-pro"); pro == nil || pro.APIKeyEnv != "MY_DS_KEY" {
		t.Errorf("pro should inherit the flash key env, got %+v", pro)
	}
}

func TestBackfillDeepSeekProNoopWhenProPresent(t *testing.T) {
	c := &Config{Providers: []ProviderEntry{
		{Name: "deepseek-flash", BaseURL: "https://api.deepseek.com", Model: "deepseek-v4-flash"},
		{Name: "deepseek-pro", BaseURL: "https://api.deepseek.com", Model: "deepseek-v4-pro"},
	}}
	backfillDeepSeekPro(c)
	if n := len(c.Providers); n != 2 {
		t.Errorf("providers grew to %d; should be a no-op when pro is present", n)
	}
}

func TestBackfillDeepSeekProSkipsCustomEndpoint(t *testing.T) {
	c := &Config{Providers: []ProviderEntry{
		{Name: "myproxy", BaseURL: "https://proxy.example.com/v1", Model: "deepseek-v4-flash"},
	}}
	backfillDeepSeekPro(c)
	if hasModel(c, "deepseek-v4-pro") != nil {
		t.Error("must not add pro for a non-official endpoint that may not serve it")
	}
}

func TestBackfillDeepSeekProSkipsNonDeepSeek(t *testing.T) {
	c := &Config{Providers: []ProviderEntry{
		{Name: "mimo-flash", BaseURL: "https://token-plan-cn.xiaomimimo.com/v1", Model: "mimo-v2.5"},
	}}
	backfillDeepSeekPro(c)
	if len(c.Providers) != 1 {
		t.Error("unrelated config must be untouched")
	}
}

func TestNormalizeLegacyLongCatContextWindowsMigratesOnlyUntouchedOfficialPresets(t *testing.T) {
	c := &Config{Providers: []ProviderEntry{
		{
			Name:          "longcat-openai",
			Kind:          "openai",
			BaseURL:       longCatOpenAIBaseURL,
			Models:        []string{"LongCat-2.0"},
			Default:       "LongCat-2.0",
			PresetID:      "longcat-openai",
			ContextWindow: legacyLongCat20ContextWindow,
		},
		{
			Name:          "longcat-anthropic",
			Kind:          "anthropic",
			BaseURL:       longCatAnthropicBaseURL + "/",
			Models:        []string{"LongCat-2.0"},
			Default:       "LongCat-2.0",
			PresetID:      "longcat-anthropic",
			ContextWindow: legacyLongCat20ContextWindow,
		},
		{
			Name:          "custom-longcat",
			Kind:          "openai",
			BaseURL:       longCatOpenAIBaseURL,
			Models:        []string{"LongCat-2.0"},
			Default:       "LongCat-2.0",
			ContextWindow: legacyLongCat20ContextWindow,
		},
		{
			Name:          "longcat-custom-window",
			Kind:          "openai",
			BaseURL:       longCatOpenAIBaseURL,
			Models:        []string{"LongCat-2.0"},
			Default:       "LongCat-2.0",
			PresetID:      "longcat-openai",
			ContextWindow: 262_144,
		},
		{
			Name:          "longcat-custom-models",
			Kind:          "openai",
			BaseURL:       longCatOpenAIBaseURL,
			Models:        []string{"LongCat-2.0", "LongCat-Future"},
			Default:       "LongCat-2.0",
			PresetID:      "longcat-openai",
			ContextWindow: legacyLongCat20ContextWindow,
		},
		{
			Name:          "longcat-custom-endpoint",
			Kind:          "openai",
			BaseURL:       "https://api.longcat.chat/custom/v1",
			Models:        []string{"LongCat-2.0"},
			Default:       "LongCat-2.0",
			PresetID:      "longcat-openai",
			ContextWindow: legacyLongCat20ContextWindow,
		},
		{
			Name:          "longcat-custom-default",
			Kind:          "openai",
			BaseURL:       longCatOpenAIBaseURL,
			Models:        []string{"LongCat-2.0"},
			PresetID:      "longcat-openai",
			ContextWindow: legacyLongCat20ContextWindow,
		},
	}}

	if !normalizeLegacyLongCatContextWindows(c) {
		t.Fatal("legacy LongCat context-window migration did not report a change")
	}
	if got := c.Providers[0].ContextWindow; got != longCat20ContextWindow {
		t.Fatalf("longcat-openai context_window = %d, want %d", got, longCat20ContextWindow)
	}
	if got := c.Providers[1].ContextWindow; got != longCat20ContextWindow {
		t.Fatalf("longcat-anthropic context_window = %d, want %d", got, longCat20ContextWindow)
	}
	if got := c.Providers[2].ContextWindow; got != legacyLongCat20ContextWindow {
		t.Fatalf("custom LongCat context_window = %d, want unchanged %d", got, legacyLongCat20ContextWindow)
	}
	if got := c.Providers[3].ContextWindow; got != 262_144 {
		t.Fatalf("customized preset context_window = %d, want unchanged 262144", got)
	}
	if got := c.Providers[4].ContextWindow; got != legacyLongCat20ContextWindow {
		t.Fatalf("customized model catalog context_window = %d, want unchanged %d", got, legacyLongCat20ContextWindow)
	}
	if got := c.Providers[5].ContextWindow; got != legacyLongCat20ContextWindow {
		t.Fatalf("customized endpoint context_window = %d, want unchanged %d", got, legacyLongCat20ContextWindow)
	}
	if got := c.Providers[6].ContextWindow; got != legacyLongCat20ContextWindow {
		t.Fatalf("customized default model context_window = %d, want unchanged %d", got, legacyLongCat20ContextWindow)
	}
}

func TestLoadForEditAppliesLegacyLongCatContextWindowMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	cfg := Default()
	for _, id := range []string{"longcat-openai", "longcat-anthropic"} {
		preset, ok := CuratedProviderPreset(id)
		if !ok || len(preset.Entries) != 1 {
			t.Fatalf("missing %s preset", id)
		}
		entry := preset.Entries[0]
		entry.ContextWindow = legacyLongCat20ContextWindow
		cfg.Providers = append(cfg.Providers, entry)
	}
	if err := cfg.SaveTo(path); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}

	loaded := LoadForEdit(path)
	for _, id := range []string{"longcat-openai", "longcat-anthropic"} {
		if got, _ := loaded.Provider(id); got == nil || got.ContextWindow != longCat20ContextWindow {
			t.Fatalf("loaded %s = %+v, want context_window %d", id, got, longCat20ContextWindow)
		}
	}
}

func TestNormalizeLegacyQwenContextWindowsMigratesOnlyOfficialPresets(t *testing.T) {
	qwenIDs := []string{
		"qwen-cn",
		"qwen-global",
		"qwen-coding-plan-cn",
		"qwen-coding-plan-cn-anthropic",
		"qwen-coding-plan-global",
		"qwen-coding-plan-global-anthropic",
	}
	c := &Config{}
	for _, id := range qwenIDs {
		preset, ok := CuratedProviderPreset(id)
		if !ok || len(preset.Entries) != 1 {
			t.Fatalf("missing %s preset", id)
		}
		entry := preset.Entries[0]
		entry.ContextWindow = 0
		entry.ModelOverrides = nil
		c.Providers = append(c.Providers, entry)
	}

	preset, _ := CuratedProviderPreset("qwen-cn")
	customWindow := preset.Entries[0]
	customWindow.Name = "qwen-custom-window"
	customWindow.ContextWindow = 131_072
	customWindow.ModelOverrides = nil
	customEndpoint := preset.Entries[0]
	customEndpoint.Name = "qwen-custom-endpoint"
	customEndpoint.BaseURL = "https://gateway.example.com/v1"
	customEndpoint.ContextWindow = 0
	customEndpoint.ModelOverrides = nil
	customCatalog := preset.Entries[0]
	customCatalog.Name = "qwen-custom-catalog"
	customCatalog.Models = append(customCatalog.Models, "private-model")
	customCatalog.ContextWindow = 0
	customCatalog.ModelOverrides = nil
	customOverride := preset.Entries[0]
	customOverride.Name = "qwen-custom-override"
	customOverride.ContextWindow = 0
	customOverride.VisionModels = []string{}
	customOverride.ModelOverrides = map[string]ProviderModelOverride{
		"GLM-5": {
			ReasoningProtocol: ReasoningProtocolNone,
			ContextWindow:     123_456,
		},
	}
	c.Providers = append(c.Providers, customWindow, customEndpoint, customCatalog, customOverride)

	if !normalizeLegacyQwenContextWindows(c) {
		t.Fatal("legacy Qwen context-window migration did not report a change")
	}
	wantOverrides := qwenModelContextOverrides()
	for i, id := range qwenIDs {
		got := &c.Providers[i]
		if got.ContextWindow != 1_000_000 {
			t.Fatalf("%s context_window = %d, want 1000000", id, got.ContextWindow)
		}
		for model, want := range wantOverrides {
			if got.ModelOverrides[model].ContextWindow != want.ContextWindow {
				t.Fatalf("%s/%s context_window = %d, want %d", id, model, got.ModelOverrides[model].ContextWindow, want.ContextWindow)
			}
		}
	}

	if got := c.Providers[len(qwenIDs)]; got.ContextWindow != 131_072 || got.ModelOverrides != nil {
		t.Fatalf("custom provider-wide context changed: %+v", got)
	}
	if got := c.Providers[len(qwenIDs)+1]; got.ContextWindow != 0 || got.ModelOverrides != nil {
		t.Fatalf("custom endpoint changed: %+v", got)
	}
	if got := c.Providers[len(qwenIDs)+2]; got.ContextWindow != 0 || got.ModelOverrides != nil {
		t.Fatalf("custom catalog changed: %+v", got)
	}
	gotCustom := c.Providers[len(qwenIDs)+3]
	if gotCustom.ContextWindow != 1_000_000 || gotCustom.ModelOverrides["GLM-5"].ContextWindow != 123_456 {
		t.Fatalf("custom model override changed: %+v", gotCustom)
	}
	if _, duplicate := gotCustom.ModelOverrides["glm-5"]; duplicate {
		t.Fatal("migration added a duplicate case-insensitive GLM-5 override")
	}
	if got := gotCustom.ModelOverrides["MiniMax-M2.5"].ContextWindow; got != 196_608 {
		t.Fatalf("missing MiniMax override was not backfilled: %d", got)
	}
	if gotCustom.VisionModels == nil || len(gotCustom.VisionModels) != 0 {
		t.Fatalf("custom vision models changed: %#v", gotCustom.VisionModels)
	}
}

func TestLoadForEditAppliesLegacyQwenContextWindowMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	cfg := Default()
	preset, ok := CuratedProviderPreset("qwen-cn")
	if !ok || len(preset.Entries) != 1 {
		t.Fatal("missing qwen-cn preset")
	}
	entry := preset.Entries[0]
	entry.ContextWindow = 0
	entry.ModelOverrides = nil
	cfg.Providers = append(cfg.Providers, entry)
	if err := cfg.SaveTo(path); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}

	loaded := LoadForEditWithoutCredentials(path)
	got, ok := loaded.Provider("qwen-cn")
	if !ok || got.ContextWindow != 1_000_000 {
		t.Fatalf("loaded qwen-cn = %+v, want context_window 1000000", got)
	}
	if resolved, ok := loaded.ResolveModel("qwen-cn/qwen3-max-2026-01-23"); !ok || resolved.ContextWindow != 262_144 { // tl2608: overrides ride the untouched catalog
		t.Fatalf("resolved qwen-cn/qwen3-max-2026-01-23 = %+v/%v, want context_window 262144", resolved, ok)
	}

	var disk Config
	if _, err := toml.DecodeFile(path, &disk); err != nil {
		t.Fatalf("decode config after read-only load: %v", err)
	}
	if persisted, _ := disk.Provider("qwen-cn"); persisted == nil || persisted.ContextWindow != 0 {
		t.Fatalf("read-only load rewrote qwen-cn = %+v, want legacy config preserved on disk", persisted)
	}
	if err := EditConfigFileWithoutCredentials(path, func(*Config) error { return nil }); err != nil {
		t.Fatalf("EditConfigFileWithoutCredentials: %v", err)
	}
	disk = Config{}
	if _, err := toml.DecodeFile(path, &disk); err != nil {
		t.Fatalf("decode config after edit: %v", err)
	}
	persisted, ok := disk.Provider("qwen-cn")
	if !ok || persisted.ContextWindow != 1_000_000 || persisted.ModelOverrides["glm-5"].ContextWindow != 202_752 {
		t.Fatalf("persisted qwen-cn = %+v, want migrated context defaults", persisted)
	}
}

func TestNormalizeLegacyOpenCodeGoKimiK3CatalogMigratesOnlyUntouchedPreset(t *testing.T) {
	legacyEntry := ProviderEntry{
		Name:          "opencode-go",
		Kind:          "openai",
		BaseURL:       "https://opencode.ai/zen/go/v1/",
		Models:        append([]string(nil), legacyOpenCodeGoModels...),
		Default:       "glm-5.2",
		APIKeyEnv:     "CUSTOM_OPENCODE_GO_KEY",
		ContextWindow: 256_000,
		PresetID:      "opencode-go",
		ModelOverrides: map[string]ProviderModelOverride{
			"deepseek-v4-pro": {
				ReasoningProtocol: ReasoningProtocolDeepSeek,
				SupportedEfforts:  []string{"high", "max"},
				DefaultEffort:     "high",
			},
		},
	}
	customModels := legacyEntry
	customModels.Name = "opencode-go-custom-models"
	customModels.Models = append(append([]string(nil), customModels.Models...), "private-model")
	customModels.ModelOverrides = cloneModelOverrideMap(legacyEntry.ModelOverrides)
	customEndpoint := legacyEntry
	customEndpoint.Name = "opencode-go-custom-endpoint"
	customEndpoint.BaseURL = "https://gateway.example.com/v1"
	customEndpoint.ModelOverrides = cloneModelOverrideMap(legacyEntry.ModelOverrides)
	noPresetIdentity := legacyEntry
	noPresetIdentity.Name = "opencode-go-copy"
	noPresetIdentity.PresetID = ""
	noPresetIdentity.ModelOverrides = cloneModelOverrideMap(legacyEntry.ModelOverrides)
	c := &Config{Providers: []ProviderEntry{legacyEntry, customModels, customEndpoint, noPresetIdentity}}

	if !normalizeLegacyOpenCodeGoKimiK3Catalog(c) {
		t.Fatal("legacy OpenCode Go catalog migration did not report a change")
	}
	got := &c.Providers[0]
	if !got.HasModel("kimi-k3") || !got.HasVisionModel("kimi-k3") {
		t.Fatalf("migrated OpenCode Go catalog = %+v, want Kimi K3 with vision", got)
	}
	k3 := got.ModelOverrides["kimi-k3"]
	if k3.ReasoningProtocol != ReasoningProtocolOpenAI ||
		!stringSlicesEqual(k3.SupportedEfforts, []string{"high", "max"}) ||
		k3.DefaultEffort != "max" ||
		k3.ContextWindow != 1_048_576 {
		t.Fatalf("migrated Kimi K3 override = %+v", k3)
	}
	if got.APIKeyEnv != "CUSTOM_OPENCODE_GO_KEY" || got.ContextWindow != 256_000 {
		t.Fatalf("unrelated provider edits were not preserved: %+v", got)
	}
	if _, ok := got.ModelOverrides["deepseek-v4-pro"]; !ok {
		t.Fatal("existing model override was dropped")
	}
	for i := 1; i < len(c.Providers); i++ {
		if c.Providers[i].HasModel("kimi-k3") {
			t.Fatalf("customized provider %q was unexpectedly migrated", c.Providers[i].Name)
		}
	}

	preIdentity := legacyEntry
	preIdentity.PresetID = ""
	preIdentity.ModelOverrides = cloneModelOverrideMap(legacyEntry.ModelOverrides)
	preIdentityConfig := &Config{Providers: []ProviderEntry{preIdentity}}
	if !normalizeLegacyOpenCodeGoKimiK3Catalog(preIdentityConfig) || !preIdentityConfig.Providers[0].HasModel("kimi-k3") {
		t.Fatal("pre-preset-identity OpenCode Go install was not migrated")
	}

	vision := false
	customK3 := legacyEntry
	customK3.ModelOverrides = cloneModelOverrideMap(legacyEntry.ModelOverrides)
	delete(customK3.ModelOverrides, "kimi-k3")
	wantK3 := ProviderModelOverride{
		ReasoningProtocol: ReasoningProtocolNone,
		SupportedEfforts:  []string{"low"},
		DefaultEffort:     "low",
		Vision:            &vision,
		ContextWindow:     262_144,
	}
	customK3.ModelOverrides["KIMI-K3"] = wantK3
	customK3Config := &Config{Providers: []ProviderEntry{customK3}}
	if !normalizeLegacyOpenCodeGoKimiK3Catalog(customK3Config) {
		t.Fatal("legacy OpenCode Go catalog with custom Kimi K3 override was not migrated")
	}
	gotK3, ok := customK3Config.Providers[0].ModelOverrides["KIMI-K3"]
	if !ok || !reflect.DeepEqual(gotK3, wantK3) {
		t.Fatalf("custom Kimi K3 override = %+v, want preserved %+v", gotK3, wantK3)
	}
	if _, duplicate := customK3Config.Providers[0].ModelOverrides["kimi-k3"]; duplicate {
		t.Fatal("migration added a duplicate case-insensitive Kimi K3 override")
	}
}

func TestNormalizeLegacyKimiK3CatalogMigratesOnlyOfficialUntouchedPresets(t *testing.T) {
	legacyEntry := func(id, baseURL string) ProviderEntry {
		return ProviderEntry{
			Name:              id,
			Kind:              "openai",
			BaseURL:           baseURL + "/",
			Models:            append([]string(nil), legacyKimiAPIModels...),
			VisionModels:      append([]string(nil), legacyKimiAPIModels...),
			Default:           "kimi-k2.7-code",
			APIKeyEnv:         "CUSTOM_KIMI_KEY",
			ContextWindow:     300_000,
			ReasoningProtocol: ReasoningProtocolNone,
			PresetID:          id,
		}
	}
	cn := legacyEntry("kimi-cn", "https://api.moonshot.cn/v1")
	cn.Name = "my-kimi-cn"
	global := legacyEntry("kimi-global", "https://api.moonshot.ai/v1")
	global.PresetID = ""
	customModels := legacyEntry("kimi-cn", "https://api.moonshot.cn/v1")
	customModels.Models = append(customModels.Models, "private-model")
	customEndpoint := legacyEntry("kimi-global", "https://api.moonshot.ai/v1")
	customEndpoint.BaseURL = "https://gateway.example.com/v1"
	selectedModel := legacyEntry("kimi-cn", "https://api.moonshot.cn/v1")
	selectedModel.Model = "kimi-k2.7-code"
	c := &Config{Providers: []ProviderEntry{cn, global, customModels, customEndpoint, selectedModel}}

	if !normalizeLegacyKimiK3Catalog(c) {
		t.Fatal("legacy Kimi direct catalogs did not report a change")
	}
	for i := range 2 {
		got := &c.Providers[i]
		if !got.HasModel("kimi-k3") || !got.HasVisionModel("kimi-k3") {
			t.Fatalf("migrated Kimi provider %d = %+v, want K3 with vision", i, got)
		}
		k3 := got.ModelOverrides["kimi-k3"]
		if k3.ReasoningProtocol != ReasoningProtocolOpenAI ||
			!stringSlicesEqual(k3.SupportedEfforts, []string{"low", "high", "max"}) ||
			k3.DefaultEffort != "max" || k3.ContextWindow != 1_048_576 {
			t.Fatalf("migrated Kimi K3 override %d = %+v", i, k3)
		}
		if got.APIKeyEnv != "CUSTOM_KIMI_KEY" || got.ContextWindow != 300_000 || got.Default != "kimi-k2.7-code" {
			t.Fatalf("unrelated Kimi provider edits were not preserved: %+v", got)
		}
	}
	for i := 2; i < len(c.Providers); i++ {
		if c.Providers[i].HasModel("kimi-k3") {
			t.Fatalf("customized Kimi provider %q was unexpectedly migrated", c.Providers[i].Name)
		}
	}

	vision := false
	customK3 := legacyEntry("kimi-cn", "https://api.moonshot.cn/v1")
	wantK3 := ProviderModelOverride{
		ReasoningProtocol: ReasoningProtocolNone,
		SupportedEfforts:  []string{"low"},
		DefaultEffort:     "low",
		Vision:            &vision,
		ContextWindow:     262_144,
	}
	customK3.ModelOverrides = map[string]ProviderModelOverride{"KIMI-K3": wantK3}
	customConfig := &Config{Providers: []ProviderEntry{customK3}}
	if !normalizeLegacyKimiK3Catalog(customConfig) {
		t.Fatal("legacy Kimi catalog with custom K3 override was not migrated")
	}
	gotK3, ok := customConfig.Providers[0].ModelOverrides["KIMI-K3"]
	if !ok || !reflect.DeepEqual(gotK3, wantK3) {
		t.Fatalf("custom direct Kimi K3 override = %+v, want preserved %+v", gotK3, wantK3)
	}
	if _, duplicate := customConfig.Providers[0].ModelOverrides["kimi-k3"]; duplicate {
		t.Fatal("migration added a duplicate case-insensitive direct Kimi K3 override")
	}
}

func TestNormalizeLegacyKimiK3CatalogPreservesVisionChoices(t *testing.T) {
	base := ProviderEntry{
		Name:         "kimi-cn",
		Kind:         "openai",
		BaseURL:      "https://api.moonshot.cn/v1",
		Models:       append([]string(nil), legacyKimiAPIModels...),
		Default:      "kimi-k2.7-code",
		PresetID:     "kimi-cn",
		VisionModels: []string{},
	}

	custom := base
	custom.VisionModels = []string{"kimi-k2.5"}
	c := &Config{Providers: []ProviderEntry{base, custom}}

	if !normalizeLegacyKimiK3Catalog(c) {
		t.Fatal("legacy Kimi catalog migration did not report a change")
	}
	if got := c.Providers[0].VisionModels; got == nil || len(got) != 0 {
		t.Fatalf("explicitly disabled vision models = %#v, want explicit empty list", got)
	}
	if got := c.Providers[1].VisionModels; !reflect.DeepEqual(got, []string{"kimi-k2.5"}) {
		t.Fatalf("custom vision models = %v, want [kimi-k2.5]", got)
	}
}

func TestLoadForEditKeepsLegacyKimiK3CatalogMigrationInMemoryUntilSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	cfg := Default()
	preset, ok := CuratedProviderPreset("kimi-cn")
	if !ok || len(preset.Entries) != 1 {
		t.Fatal("missing kimi-cn preset")
	}
	entry := preset.Entries[0]
	entry.Models = append([]string(nil), legacyKimiAPIModels...)
	entry.VisionModels = append([]string(nil), legacyKimiAPIModels...)
	delete(entry.ModelOverrides, "kimi-k3")
	cfg.Providers = append(cfg.Providers, entry)
	if err := cfg.SaveTo(path); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}

	loaded := LoadForEdit(path)
	got, ok := loaded.Provider("kimi-cn")
	if !ok || !got.HasModel("kimi-k3") || !got.HasVisionModel("kimi-k3") {
		t.Fatalf("loaded kimi-cn = %+v, want persisted K3 catalog", got)
	}
	var disk Config
	if _, err := toml.DecodeFile(path, &disk); err != nil {
		t.Fatalf("decode config after read-only load: %v", err)
	}
	persisted, ok := disk.Provider("kimi-cn")
	if !ok || persisted.HasModel("kimi-k3") {
		t.Fatalf("read-only LoadForEdit rewrote kimi-cn = %+v, want legacy catalog preserved on disk", persisted)
	}
	if err := loaded.SaveTo(path); err != nil {
		t.Fatalf("explicit SaveTo: %v", err)
	}
	disk = Config{}
	if _, err := toml.DecodeFile(path, &disk); err != nil {
		t.Fatalf("decode explicitly saved config: %v", err)
	}
	persisted, ok = disk.Provider("kimi-cn")
	if !ok || !persisted.HasModel("kimi-k3") || persisted.ModelOverrides["kimi-k3"].DefaultEffort != "max" {
		t.Fatalf("persisted kimi-cn = %+v, want K3 defaults", persisted)
	}
}

func TestLoadForEditKeepsLegacyOpenCodeGoKimiK3CatalogMigrationInMemoryUntilSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	cfg := Default()
	preset, ok := CuratedProviderPreset("opencode-go")
	if !ok || len(preset.Entries) != 1 {
		t.Fatal("missing opencode-go preset")
	}
	entry := preset.Entries[0]
	entry.Models = append([]string(nil), legacyOpenCodeGoModels...)
	entry.VisionModels = nil
	delete(entry.ModelOverrides, "kimi-k3")
	cfg.Providers = append(cfg.Providers, entry)
	cfg.Desktop.ProviderAccess = []string{"opencode-go"}
	if err := cfg.SaveTo(path); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}

	loaded := LoadForEdit(path)
	got, ok := loaded.Provider("opencode-go")
	if !ok || !got.HasModel("kimi-k3") || !got.HasVisionModel("kimi-k3") {
		t.Fatalf("loaded opencode-go = %+v, want persisted Kimi K3 catalog", got)
	}
	if ov := got.ModelOverrides["kimi-k3"]; ov.DefaultEffort != "max" || ov.ContextWindow != 1_048_576 {
		t.Fatalf("loaded Kimi K3 override = %+v", ov)
	}

	var disk Config
	if _, err := toml.DecodeFile(path, &disk); err != nil {
		t.Fatalf("decode config after read-only load: %v", err)
	}
	persisted, ok := disk.Provider("opencode-go")
	if !ok || persisted.HasModel("kimi-k3") {
		t.Fatalf("read-only LoadForEdit rewrote opencode-go = %+v, want legacy catalog preserved on disk", persisted)
	}
	if err := loaded.SaveTo(path); err != nil {
		t.Fatalf("explicit SaveTo: %v", err)
	}
	disk = Config{}
	if _, err := toml.DecodeFile(path, &disk); err != nil {
		t.Fatalf("decode explicitly saved config: %v", err)
	}
	persisted, ok = disk.Provider("opencode-go")
	if !ok || !persisted.HasModel("kimi-k3") || !persisted.HasVisionModel("kimi-k3") {
		t.Fatalf("persisted opencode-go = %+v, want Kimi K3 catalog", persisted)
	}
}

func TestNormalizeLegacyOpenCodeGoKimiK3CatalogPreservesVisionChoices(t *testing.T) {
	base := ProviderEntry{
		Name:     "opencode-go",
		Kind:     "openai",
		BaseURL:  "https://opencode.ai/zen/go/v1",
		Models:   append([]string(nil), legacyOpenCodeGoModels...),
		Default:  "glm-5.2",
		PresetID: "opencode-go",
	}

	tests := []struct {
		name   string
		vision []string
		want   []string
	}{
		{name: "explicitly disabled", vision: []string{}, want: []string{}},
		{name: "custom list", vision: []string{"mimo-v2.5"}, want: []string{"mimo-v2.5"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry := base
			entry.VisionModels = tt.vision
			c := &Config{Providers: []ProviderEntry{entry}}
			if !normalizeLegacyOpenCodeGoKimiK3Catalog(c) {
				t.Fatal("legacy OpenCode Go catalog migration did not report a change")
			}
			if got := c.Providers[0].VisionModels; !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("vision models = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestNormalizeLegacyMimoProviderCatalogsBackfillsOfficialMimoAPIStub(t *testing.T) {
	c := &Config{
		DefaultModel: "mimo-api/mimo-v2.5-pro",
		Desktop:      DesktopConfig{ProviderAccess: []string{"mimo-api"}},
		Providers: []ProviderEntry{{
			Name:      "mimo-api",
			Kind:      "openai",
			BaseURL:   "https://api.xiaomimimo.com/v1",
			Model:     "mimo-v2.5-pro",
			APIKeyEnv: "MIMO_API_KEY",
		}},
	}

	normalizeDesktopOfficialProviderAccess(c)

	p, ok := c.Provider("mimo-api")
	if !ok {
		t.Fatal("mimo-api provider missing")
	}
	wantModels := []string{"mimo-v2.5-pro", "mimo-v2.5", "mimo-v2-omni"}
	if !reflect.DeepEqual(p.ModelList(), wantModels) {
		t.Fatalf("mimo-api models = %v, want %v", p.ModelList(), wantModels)
	}
	if p.Default != "mimo-v2.5-pro" {
		t.Fatalf("mimo-api default = %q, want mimo-v2.5-pro", p.Default)
	}
	if !reflect.DeepEqual(p.VisionModels, []string{"mimo-v2.5", "mimo-v2-omni"}) {
		t.Fatalf("mimo-api vision_models = %v, want vision-capable MiMo models", p.VisionModels)
	}
}

func TestNormalizeDesktopOfficialProviderAccessDoesNotBackfillCustomNamedMimoAPI(t *testing.T) {
	c := &Config{
		Desktop: DesktopConfig{ProviderAccess: []string{"mimo-api"}},
		Providers: []ProviderEntry{{
			Name:    "mimo-api",
			Kind:    "openai",
			BaseURL: "https://proxy.example.com/v1",
			Model:   "mimo-v2.5-pro",
		}},
	}

	normalizeDesktopOfficialProviderAccess(c)

	p, ok := c.Provider("mimo-api")
	if !ok {
		t.Fatal("mimo-api provider missing")
	}
	if p.HasModel("mimo-v2.5") || p.HasModel("mimo-v2-omni") {
		t.Fatalf("custom mimo-api models = %v, want original custom list", p.ModelList())
	}
}

func TestNormalizeLegacyMimoProviderCatalogsBackfillsOfficialMimoTokenPlanStub(t *testing.T) {
	c := &Config{
		Desktop: DesktopConfig{ProviderAccess: []string{"mimo-token-plan"}},
		Providers: []ProviderEntry{{
			Name:      "mimo-token-plan",
			Kind:      "openai",
			BaseURL:   "https://token-plan-cn.xiaomimimo.com/v1",
			Model:     "mimo-v2.5-pro",
			APIKeyEnv: "MIMO_API_KEY",
			Price:     &provider.Pricing{CacheHit: 0.025, Input: 3, Output: 6, Currency: "CNY"},
		}},
	}

	normalizeDesktopOfficialProviderAccess(c)

	p, ok := c.Provider("mimo-token-plan")
	if !ok {
		t.Fatal("mimo-token-plan provider missing")
	}
	if !reflect.DeepEqual(p.ModelList(), []string{"mimo-v2.5-pro", "mimo-v2.5"}) {
		t.Fatalf("mimo-token-plan models = %v, want token plan catalog", p.ModelList())
	}
	if p.Price == nil || p.Price.Currency != "CNY" {
		t.Fatalf("mimo-token-plan price = %+v, want preserved custom provider-wide price", p.Price)
	}
	if !reflect.DeepEqual(p.VisionModels, []string{"mimo-v2.5"}) {
		t.Fatalf("mimo-token-plan vision_models = %v, want token plan vision metadata", p.VisionModels)
	}
}

func TestNormalizeLegacyOpenCodeGoVisionCatalogMigratesOnlyUntouchedPreset(t *testing.T) {
	base := ProviderEntry{
		Name: "opencode-go", Kind: "openai", BaseURL: "https://opencode.ai/zen/go/v1",
		Models: append([]string(nil), preVisionOpenCodeGoModels...), VisionModels: []string{"kimi-k3"},
		Default: "glm-5.2", PresetID: "opencode-go",
	}
	custom := base
	custom.Models = append(custom.Models, "private-model")
	explicit := base
	explicit.VisionModels = []string{}
	c := &Config{Providers: []ProviderEntry{base, custom, explicit}}
	if !normalizeLegacyOpenCodeGoVisionCatalog(c) {
		t.Fatal("untouched OpenCode Go catalog was not migrated")
	}
	if !c.Providers[0].HasModel(openai.OfficialDeepSeekVisionModel) || !c.Providers[0].HasVisionModel(openai.OfficialDeepSeekVisionModel) {
		t.Fatalf("migrated catalog = %+v", c.Providers[0])
	}
	if c.Providers[1].HasModel(openai.OfficialDeepSeekVisionModel) {
		t.Fatal("custom model catalog was unexpectedly migrated")
	}
	if !c.Providers[2].HasModel(openai.OfficialDeepSeekVisionModel) || len(c.Providers[2].VisionModels) != 0 {
		t.Fatalf("explicit no-vision catalog = %+v", c.Providers[2])
	}
}
