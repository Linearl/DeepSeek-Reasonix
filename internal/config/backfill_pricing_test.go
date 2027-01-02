package config

import (
	"os"
	"path/filepath"
	"reasonix/internal/provider"
	"reflect"
	"testing"

	"github.com/BurntSushi/toml"
)

func TestNormalizeDesktopOfficialProviderAccessCanonicalizesOnlyDeepSeekIDs(t *testing.T) {
	c := Default()
	c.DefaultModel = "deepseek-flash/deepseek-v4-pro"
	c.Desktop.ProviderAccess = []string{"deepseek-flash", "mimo-pro"}
	normalizeDesktopOfficialProviderAccess(c)
	if len(c.Desktop.ProviderAccess) != 2 || c.Desktop.ProviderAccess[0] != "deepseek" || c.Desktop.ProviderAccess[1] != "mimo-pro" {
		t.Fatalf("provider_access = %+v, want only DeepSeek canonicalized", c.Desktop.ProviderAccess)
	}
	if c.DefaultModel != "deepseek/deepseek-v4-pro" {
		t.Fatalf("default_model = %q, want deepseek/deepseek-v4-pro", c.DefaultModel)
	}
	if _, ok := c.Provider("deepseek"); !ok {
		t.Fatal("canonical deepseek provider missing")
	}
	if resolved, ok := c.ResolveModel("deepseek-pro/deepseek-v4-pro"); !ok || resolved.Name != "deepseek" {
		t.Fatalf("compatible legacy reference resolved to %+v, found=%v; want canonical DeepSeek", resolved, ok)
	}
	if _, ok := c.Provider("mimo-token-plan"); ok {
		t.Fatal("mimo-token-plan should not be injected as an official provider")
	}
}

func TestNormalizeDesktopOfficialProviderAccessBackfillsOfficialContextWindow(t *testing.T) {
	c := &Config{
		Desktop: DesktopConfig{ProviderAccess: []string{"deepseek-flash", "mimo-api", "mimo-token-plan"}},
		Providers: []ProviderEntry{
			{
				Name:      "deepseek-flash",
				Kind:      "openai",
				BaseURL:   "https://api.deepseek.com",
				Model:     "deepseek-v4-flash",
				APIKeyEnv: "DEEPSEEK_API_KEY",
			},
			{
				Name:      "mimo-api",
				Kind:      "openai",
				BaseURL:   "https://api.xiaomimimo.com/v1",
				Model:     "mimo-v2.5-pro",
				APIKeyEnv: "MIMO_API_KEY",
			},
			{
				Name:      "mimo-token-plan",
				Kind:      "openai",
				BaseURL:   "https://token-plan-cn.xiaomimimo.com/v1",
				Model:     "mimo-v2.5-pro",
				APIKeyEnv: "MIMO_API_KEY",
			},
		},
	}

	normalizeDesktopOfficialProviderAccess(c)

	deepseek, ok := c.Provider("deepseek")
	if !ok {
		t.Fatal("deepseek provider missing")
	}
	if deepseek.ContextWindow != 1_000_000 {
		t.Fatalf("deepseek context_window = %d, want official default", deepseek.ContextWindow)
	}
	mimoAPI, ok := c.Provider("mimo-api")
	if !ok {
		t.Fatal("mimo-api provider missing")
	}
	if mimoAPI.ContextWindow != 1_048_576 {
		t.Fatalf("mimo-api context_window = %d, want migrated MiMo default", mimoAPI.ContextWindow)
	}
	mimoTokenPlan, ok := c.Provider("mimo-token-plan")
	if !ok {
		t.Fatal("mimo-token-plan provider missing")
	}
	if mimoTokenPlan.ContextWindow != 1_048_576 {
		t.Fatalf("mimo-token-plan context_window = %d, want migrated MiMo default", mimoTokenPlan.ContextWindow)
	}
}

func TestNormalizeDesktopOfficialProviderAccessKeepsCustomAlias(t *testing.T) {
	c := &Config{
		Desktop: DesktopConfig{ProviderAccess: []string{"deepseek-flash"}},
		Providers: []ProviderEntry{{
			Name:    "deepseek-flash",
			Kind:    "openai",
			BaseURL: "https://proxy.example/v1",
			Model:   "deepseek-v4-flash",
		}},
	}

	normalizeDesktopOfficialProviderAccess(c)

	if len(c.Desktop.ProviderAccess) != 1 || c.Desktop.ProviderAccess[0] != "deepseek-flash" {
		t.Fatalf("provider_access = %+v, want custom alias preserved", c.Desktop.ProviderAccess)
	}
	if _, ok := c.Provider("deepseek"); ok {
		t.Fatal("custom deepseek-flash proxy should not create canonical deepseek provider")
	}
}

func TestNormalizeDesktopOfficialProviderAccessKeepsIncompatibleOfficialAliases(t *testing.T) {
	c := &Config{
		DefaultModel: "deepseek-pro/deepseek-v4-pro",
		Desktop:      DesktopConfig{ProviderAccess: []string{"deepseek"}},
		Providers: []ProviderEntry{
			{
				Name: "deepseek-flash", Kind: "anthropic", BaseURL: deepSeekAnthropicBaseURL,
				Model: "deepseek-v4-flash", APIKeyEnv: "DEEPSEEK_API_KEY",
				Headers: map[string]string{"X-Route": "flash"},
			},
			{
				Name: "deepseek-pro", Kind: "anthropic", BaseURL: deepSeekAnthropicBaseURL,
				Model: "deepseek-v4-pro", APIKeyEnv: "DEEPSEEK_API_KEY",
				Headers: map[string]string{"X-Route": "pro"},
			},
		},
	}

	normalizeDesktopOfficialProviderAccess(c)

	if got := c.Desktop.ProviderAccess; !reflect.DeepEqual(got, []string{"deepseek-flash", "deepseek-pro"}) {
		t.Fatalf("provider_access = %v, want incompatible aliases preserved separately", got)
	}
	if _, ok := c.Provider("deepseek"); ok {
		t.Fatal("incompatible provider-wide headers must not be collapsed into a canonical provider")
	}
	if c.DefaultModel != "deepseek-pro/deepseek-v4-pro" {
		t.Fatalf("default_model = %q, want legacy Pro reference preserved", c.DefaultModel)
	}
	resolved, ok := c.ResolveModel(c.DefaultModel)
	if !ok || resolved.Headers["X-Route"] != "pro" {
		t.Fatalf("resolved Pro provider = %+v, found=%v; want its original transport", resolved, ok)
	}
}

func TestNormalizeDesktopOfficialProviderAccessKeepsAliasIncompatibleWithExistingCanonical(t *testing.T) {
	c := &Config{
		DefaultModel: "deepseek-pro/deepseek-v4-pro",
		Desktop:      DesktopConfig{ProviderAccess: []string{"deepseek", "deepseek-pro"}},
		Providers: []ProviderEntry{
			{
				Name: "deepseek", Kind: "anthropic", BaseURL: deepSeekAnthropicBaseURL,
				Models: []string{"deepseek-v4-flash", "deepseek-v4-pro"}, Default: "deepseek-v4-flash",
				APIKeyEnv: "DEEPSEEK_API_KEY",
			},
			{
				Name: "deepseek-pro", Kind: "openai", BaseURL: "https://api.deepseek.com",
				Model: "deepseek-v4-pro", APIKeyEnv: "DEEPSEEK_API_KEY",
				Headers: map[string]string{"X-Route": "legacy-pro"},
			},
		},
	}

	normalizeDesktopOfficialProviderAccess(c)

	if got := c.Desktop.ProviderAccess; !reflect.DeepEqual(got, []string{"deepseek", "deepseek-pro"}) {
		t.Fatalf("provider_access = %v, want canonical and incompatible alias preserved", got)
	}
	if c.DefaultModel != "deepseek-pro/deepseek-v4-pro" {
		t.Fatalf("default_model = %q, want incompatible legacy reference preserved", c.DefaultModel)
	}
	resolved, ok := c.ResolveModel(c.DefaultModel)
	if !ok || resolved.Kind != "openai" || resolved.Headers["X-Route"] != "legacy-pro" {
		t.Fatalf("resolved legacy provider = %+v, found=%v; want original transport", resolved, ok)
	}
}

func TestNormalizeDesktopOfficialProviderAccessKeepsConflictingModelAliases(t *testing.T) {
	c := &Config{
		DefaultModel: "deepseek-pro/deepseek-v4-flash",
		Desktop:      DesktopConfig{ProviderAccess: []string{"deepseek"}},
		Providers: []ProviderEntry{
			{
				Name: "deepseek-flash", Kind: "anthropic", BaseURL: deepSeekAnthropicBaseURL,
				Model: "deepseek-v4-flash", APIKeyEnv: "DEEPSEEK_API_KEY", ContextWindow: 900_000,
			},
			{
				Name: "deepseek-pro", Kind: "anthropic", BaseURL: deepSeekAnthropicBaseURL,
				Model: "deepseek-v4-flash", APIKeyEnv: "DEEPSEEK_API_KEY", ContextWindow: 800_000,
			},
		},
	}

	normalizeDesktopOfficialProviderAccess(c)

	if got := c.Desktop.ProviderAccess; !reflect.DeepEqual(got, []string{"deepseek-flash", "deepseek-pro"}) {
		t.Fatalf("provider_access = %v, want aliases with conflicting model metadata preserved", got)
	}
	if _, ok := c.Provider("deepseek"); ok {
		t.Fatal("conflicting model metadata must not be collapsed into a canonical provider")
	}
	resolved, ok := c.ResolveModel(c.DefaultModel)
	if !ok || resolved.ContextWindow != 800_000 {
		t.Fatalf("resolved Pro alias = %+v, found=%v; want its original context window", resolved, ok)
	}
}

func TestNormalizeDesktopOfficialProviderAccessKeepsUnsupportedOfficialProtocolAlias(t *testing.T) {
	c := &Config{
		DefaultModel: "deepseek-flash/deepseek-v4-flash",
		Desktop:      DesktopConfig{ProviderAccess: []string{"deepseek-flash"}},
		Providers: []ProviderEntry{{
			Name: "deepseek-flash", Kind: "responses", BaseURL: "https://api.deepseek.com",
			Model: "deepseek-v4-flash", APIKeyEnv: "DEEPSEEK_API_KEY",
		}},
	}

	normalizeDesktopOfficialProviderAccess(c)

	if got := c.Desktop.ProviderAccess; !reflect.DeepEqual(got, []string{"deepseek-flash"}) {
		t.Fatalf("provider_access = %v, want unsupported legacy protocol alias preserved", got)
	}
	if _, ok := c.Provider("deepseek"); ok {
		t.Fatal("a legacy Responses alias must not be rewritten into the Anthropic canonical provider")
	}
	if c.DefaultModel != "deepseek-flash/deepseek-v4-flash" {
		t.Fatalf("default_model = %q, want unsupported protocol reference preserved", c.DefaultModel)
	}
}

func TestNormalizeDesktopOfficialProviderAccessPreservesDefaultAndUnknownPrices(t *testing.T) {
	futurePrice := &provider.Pricing{Input: 4.2, Output: 8.4, Currency: "T"}
	c := &Config{
		Desktop: DesktopConfig{ProviderAccess: []string{"deepseek"}},
		Providers: []ProviderEntry{
			{
				Name: "deepseek-flash", Kind: "anthropic", BaseURL: deepSeekAnthropicBaseURL,
				Models: []string{"deepseek-v4-flash", "deepseek-v5-preview"}, Default: "deepseek-v5-preview",
				APIKeyEnv: "DEEPSEEK_API_KEY", Prices: map[string]*provider.Pricing{"deepseek-v5-preview": futurePrice},
			},
			{
				Name: "deepseek-pro", Kind: "anthropic", BaseURL: deepSeekAnthropicBaseURL,
				Model: "deepseek-v4-pro", APIKeyEnv: "DEEPSEEK_API_KEY",
			},
		},
	}

	normalizeDesktopOfficialProviderAccess(c)

	canonical, ok := c.Provider("deepseek")
	if !ok {
		t.Fatal("canonical DeepSeek provider missing")
	}
	if canonical.Default != "deepseek-v5-preview" {
		t.Fatalf("canonical default = %q, want explicit legacy default preserved", canonical.Default)
	}
	got := canonical.Prices["deepseek-v5-preview"]
	if got == nil || !reflect.DeepEqual(got, futurePrice) {
		t.Fatalf("future model price = %+v, want %+v", got, futurePrice)
	}
}

func TestNormalizeOfficialDeepSeekModelsRepairsCanonicalProvider(t *testing.T) {
	c := &Config{
		DefaultModel: "deepseek-flash/deepseek-v4-flash",
		Desktop:      DesktopConfig{ProviderAccess: []string{"deepseek"}},
		Providers: []ProviderEntry{{
			Name:      "deepseek",
			Kind:      "openai",
			BaseURL:   "https://api.deepseek.com",
			Model:     "glm-5",
			APIKeyEnv: "DEEPSEEK_API_KEY",
		}},
	}
	normalizeDesktopOfficialProviderAccess(c)
	normalizeOfficialDeepSeekModels(c)

	p, ok := c.Provider("deepseek")
	if !ok {
		t.Fatal("deepseek provider missing")
	}
	if !p.HasModel("deepseek-v4-flash") || !p.HasModel("deepseek-v4-pro") || !p.HasModel("glm-5") {
		t.Fatalf("deepseek models = %+v, want official models plus existing model", p.ModelList())
	}
	if c.DefaultModel != "deepseek/deepseek-v4-flash" {
		t.Fatalf("default_model = %q, want retargeted official ref", c.DefaultModel)
	}
	if _, ok := c.ResolveModel(c.DefaultModel); !ok {
		t.Fatalf("retargeted default_model %q should resolve", c.DefaultModel)
	}
}

func TestNormalizeOfficialDeepSeekModelsLeavesExternalEndpointUntouched(t *testing.T) {
	c := &Config{Providers: []ProviderEntry{{
		Name:    "deepseek",
		Kind:    "openai",
		BaseURL: "https://proxy.example.com/v1",
		Model:   "glm-5",
	}}}
	normalizeOfficialDeepSeekModels(c)

	p, ok := c.Provider("deepseek")
	if !ok {
		t.Fatal("deepseek provider missing")
	}
	if p.HasModel("deepseek-v4-flash") || p.HasModel("deepseek-v4-pro") {
		t.Fatalf("external endpoint models = %+v, want untouched custom list", p.ModelList())
	}
}

// TestDeletedMimoProviderIsNotMaterializedFromAccessReference (tl1654 round 3):
// a provider the user deleted stays deleted. The access list may still name it
// — a project-level reasonix.toml entry the settings page can never rewrite —
// but the loader must not bring the connection back. While it did, the deleted
// "MiMo API" connection reappeared in the model picker (its label came from
// the built-in vendor table) and pinned historical sessions to it.
func TestDeletedMimoProviderIsNotMaterializedFromAccessReference(t *testing.T) {
	c := Default()
	c.DefaultModel = "kept/kept-model"
	c.Providers = []ProviderEntry{{
		Name: "kept", Kind: "openai", BaseURL: "http://127.0.0.1:11434/v1",
		Models: []string{"kept-model"},
	}}
	c.Desktop.ProviderAccess = []string{"kept", "mimo-api"}
	normalizeLegacyMimoProviderCatalogs(c)
	if _, ok := c.Provider("mimo-api"); ok {
		t.Fatal("deleted mimo-api provider must not be materialized from a stale access reference")
	}
	if _, ok := c.ResolveModel("mimo-api/mimo-v2.5-pro"); ok {
		t.Fatal("a deleted provider's model ref must not resolve")
	}
	resolved, fallback, ok := c.ResolveModelWithFallback("mimo-api/mimo-v2.5-pro")
	if !ok || !fallback || resolved != "kept/kept-model" {
		t.Fatalf("ResolveModelWithFallback = %q (fallback=%v ok=%v), want kept/kept-model", resolved, fallback, ok)
	}
}

// TestDeletedMimoProviderIsNotMaterializedFromBareModelRef (tl1654 round 3):
// a bare legacy MiMo model id in default_model must not conjure a connection
// either — the deleted provider's refs land on the default model instead.
func TestDeletedMimoProviderIsNotMaterializedFromBareModelRef(t *testing.T) {
	c := Default()
	c.DefaultModel = "mimo-v2.5-pro"
	c.Providers = []ProviderEntry{{
		Name: "kept", Kind: "openai", BaseURL: "http://127.0.0.1:11434/v1",
		Models: []string{"kept-model"},
	}}
	normalizeLegacyMimoProviderCatalogs(c)
	if _, ok := c.Provider("mimo-pro"); ok {
		t.Fatal("a bare MiMo model ref must not materialize a mimo-pro provider")
	}
	if _, ok := c.ResolveModel("mimo-v2.5-pro"); ok {
		t.Fatal("a bare MiMo model id must not resolve without a configured provider")
	}
}

// TestDeletedMimoProviderIsNotMaterializedFromBotRefs (tl1654 round 3): the bot
// model refs are no resurrection source either.
func TestDeletedMimoProviderIsNotMaterializedFromBotRefs(t *testing.T) {
	c := Default()
	c.Bot.Model = "mimo-pro"
	c.Bot.Connections = []BotConnectionConfig{{Model: "mimo-flash"}}
	normalizeLegacyMimoProviderCatalogs(c)
	if _, ok := c.Provider("mimo-pro"); ok {
		t.Fatal("mimo-pro provider must not be materialized from a bot ref")
	}
	if _, ok := c.Provider("mimo-flash"); ok {
		t.Fatal("mimo-flash provider must not be materialized from a bot ref")
	}
}

// TestNormalizeLegacyDesktopProviderAccessSkipsDeletedMimoRefs (tl1654 round
// 3): the access seeding for pre-Settings configs may only name connections
// that exist — a deleted MiMo provider must not re-enter the access list.
func TestNormalizeLegacyDesktopProviderAccessSkipsDeletedMimoRefs(t *testing.T) {
	c := Default()
	c.DefaultModel = "mimo-pro"
	c.Bot.Connections = []BotConnectionConfig{{Model: "mimo-flash"}}
	normalizeLegacyMimoProviderCatalogs(c)
	NormalizeLegacyDesktopProviderAccess(c)
	access := desktopProviderAccessMap(c.Desktop.ProviderAccess)
	if access["mimo-pro"] || access["mimo-flash"] {
		t.Fatalf("provider_access = %+v, want deleted MiMo refs excluded", c.Desktop.ProviderAccess)
	}
}

// TestLegacyMimoProviderKeepsCatalogRepairWhenConfigured (tl1654 round 3):
// the compatibility repair that survives is the CATALOG repair for legacy MiMo
// connections that are still configured — an entry saved without a model list
// gets the legacy catalog back.
func TestLegacyMimoProviderKeepsCatalogRepairWhenConfigured(t *testing.T) {
	c := Default()
	c.Providers = []ProviderEntry{{
		Name: "mimo-api", Kind: "openai", BaseURL: "https://api.xiaomimimo.com/v1",
	}}
	normalizeLegacyMimoProviderCatalogs(c)
	p, ok := c.Provider("mimo-api")
	if !ok {
		t.Fatal("configured mimo-api provider missing")
	}
	if !p.HasModel("mimo-v2.5") || !p.HasModel("mimo-v2-omni") {
		t.Fatalf("mimo-api models = %v, want vision-capable MiMo models", p.ModelList())
	}
}

func TestBackfillDeepSeekOfficialPrices(t *testing.T) {
	c := &Config{Providers: []ProviderEntry{{
		Name:    "deepseek",
		Kind:    "openai",
		BaseURL: "https://api.deepseek.com",
		Models:  []string{"deepseek-v4-flash", "deepseek-v4-pro"},
		Default: "deepseek-v4-flash",
	}}}
	backfillDeepSeekOfficialPrices(c)
	p, ok := c.Provider("deepseek")
	if !ok {
		t.Fatal("deepseek provider missing")
	}
	if p.Prices["deepseek-v4-flash"].Output != 1.2 || p.Prices["deepseek-v4-flash"].Currency != "$" || p.Prices["deepseek-v4-pro"].Output != 3.96 || p.Prices["deepseek-v4-pro"].Currency != "$" {
		t.Fatalf("deepseek prices = %+v, want default USD flash/pro prices", p.Prices)
	}
}

func TestBackfillDeepSeekOfficialPricesUsesConfiguredLanguage(t *testing.T) {
	// Language no longer selects list-price tables; backfill uses billing_currency/USD.
	c := &Config{Language: "zh", Providers: []ProviderEntry{{
		Name:    "deepseek",
		Kind:    "openai",
		BaseURL: "https://api.deepseek.com",
		Models:  []string{"deepseek-v4-flash", "deepseek-v4-pro"},
		Default: "deepseek-v4-flash",
	}}}
	backfillDeepSeekOfficialPrices(c)
	p, ok := c.Provider("deepseek")
	if !ok {
		t.Fatal("deepseek provider missing")
	}
	if p.Prices["deepseek-v4-flash"].Output != 1.2 || p.Prices["deepseek-v4-flash"].Currency != "$" || p.Prices["deepseek-v4-pro"].Output != 3.96 || p.Prices["deepseek-v4-pro"].Currency != "$" {
		t.Fatalf("deepseek prices = %+v, want USD official flash/pro prices", p.Prices)
	}
}

func TestBackfillDeepSeekOfficialPricesKeepsProviderWidePrice(t *testing.T) {
	custom := &provider.Pricing{CacheHit: 9, Input: 9, Output: 9, Currency: "$"}
	c := &Config{Providers: []ProviderEntry{{
		Name:    "deepseek",
		Kind:    "openai",
		BaseURL: "https://api.deepseek.com",
		Models:  []string{"deepseek-v4-flash", "deepseek-v4-pro"},
		Default: "deepseek-v4-flash",
		Price:   custom,
		Prices: map[string]*provider.Pricing{
			"deepseek-v4-flash": {CacheHit: 1, Input: 1, Output: 1, Currency: "$"},
		},
	}}}
	backfillDeepSeekOfficialPrices(c)
	p, ok := c.Provider("deepseek")
	if !ok {
		t.Fatal("deepseek provider missing")
	}
	if len(p.Prices) != 1 {
		t.Fatalf("deepseek prices = %+v, want existing per-model prices only", p.Prices)
	}
	pro, ok := c.ResolveModel("deepseek/deepseek-v4-pro")
	if !ok {
		t.Fatal("deepseek pro did not resolve")
	}
	if pro.Price == nil || pro.Price.Output != 9 {
		t.Fatalf("pro price = %+v, want provider-wide custom price", pro.Price)
	}
	flash, ok := c.ResolveModel("deepseek")
	if !ok {
		t.Fatal("deepseek default did not resolve")
	}
	if flash.Price == nil || flash.Price.Output != 1 {
		t.Fatalf("flash price = %+v, want existing per-model custom price", flash.Price)
	}
}

func TestApplyDeepSeekOfficialDefaultPricingUsesConfiguredLanguage(t *testing.T) {
	// Language must not rewrite frozen billing_currency list prices.
	c := Default()
	c.Language = "zh"
	applyDeepSeekOfficialDefaultPricing(c)
	flash, ok := c.Provider("deepseek-flash")
	if !ok {
		t.Fatal("deepseek-flash provider missing")
	}
	if flash.Price == nil || flash.Price.Output != 1.2 || flash.Price.Currency != "$" {
		t.Fatalf("flash price = %+v, want frozen USD default table", flash.Price)
	}
	pro, ok := c.Provider("deepseek-pro")
	if !ok {
		t.Fatal("deepseek-pro provider missing")
	}
	if pro.Price == nil || pro.Price.Output != 3.96 || pro.Price.Currency != "$" {
		t.Fatalf("pro price = %+v, want frozen USD default table", pro.Price)
	}
}

func TestApplyDeepSeekOfficialDefaultPricingKeepsCustomPrice(t *testing.T) {
	c := &Config{Language: "zh", Providers: []ProviderEntry{{
		Name:    "deepseek-flash",
		Kind:    "openai",
		BaseURL: "https://api.deepseek.com",
		Model:   "deepseek-v4-flash",
		Price:   &provider.Pricing{CacheHit: 9, Input: 9, Output: 9, Currency: "$"},
	}}}
	applyDeepSeekOfficialDefaultPricing(c)
	p, ok := c.Provider("deepseek-flash")
	if !ok {
		t.Fatal("deepseek-flash provider missing")
	}
	if p.Price == nil || p.Price.Output != 9 || p.Price.Currency != "$" {
		t.Fatalf("custom price = %+v, want unchanged", p.Price)
	}
}

func TestLoadForEditAutoCurrencyKeepsPersistedOfficialUSDPrice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	body := `language = "zh"

[[providers]]
name = "deepseek-flash"
kind = "openai"
base_url = "https://api.deepseek.com"
model = "deepseek-v4-flash"
price = { cache_hit = 0.0028, input = 0.14, output = 0.28, currency = "$" }
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	c := LoadForEdit(path)
	flash, ok := c.Provider("deepseek-flash")
	if !ok {
		t.Fatal("deepseek-flash provider missing")
	}
	if flash.Price == nil || flash.Price.Output != 0.28 || flash.Price.Currency != "$" {
		t.Fatalf("flash price = %+v, want persisted USD preset", flash.Price)
	}

	if err := c.SetDesktopCurrency("CNY"); err != nil {
		t.Fatalf("SetDesktopCurrency CNY: %v", err)
	}
	// Display currency switch must freeze list prices (USD official table stays).
	if flash.Price == nil || flash.Price.Output != 0.28 || flash.Price.Currency != "$" {
		t.Fatalf("flash price = %+v, want frozen USD official table", flash.Price)
	}
	if got := c.DisplayCurrencyPref(); got != "CNY" {
		t.Fatalf("display pref = %q, want CNY", got)
	}
}

func TestLoadForRootAutoCurrencyKeepsPersistedOfficialUSDPrice(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	t.Setenv("REASONIX_CREDENTIALS_STORE", "file")
	body := `language = "zh"

[[providers]]
name = "deepseek-flash"
kind = "openai"
base_url = "https://api.deepseek.com"
model = "deepseek-v4-flash"
price = { cache_hit = 0.0028, input = 0.14, output = 0.28, currency = "$" }
`
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	c, err := LoadForRoot(t.TempDir())
	if err != nil {
		t.Fatalf("LoadForRoot: %v", err)
	}
	flash, ok := c.Provider("deepseek-flash")
	if !ok {
		t.Fatal("deepseek-flash provider missing")
	}
	if flash.Price == nil || flash.Price.Output != 0.28 || flash.Price.Currency != "$" {
		t.Fatalf("flash price = %+v, want persisted USD preset", flash.Price)
	}
}

func TestRuntimeAutoCurrencyKeepsPersistedOfficialUSDPrice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	body := `[[providers]]
name = "deepseek-flash"
kind = "openai"
base_url = "https://api.deepseek.com"
model = "deepseek-v4-flash"
price = { cache_hit = 0.0028, input = 0.14, output = 0.28, currency = "$" }
`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	c := LoadForEdit(path)
	flash, ok := c.Provider("deepseek-flash")
	if !ok {
		t.Fatal("deepseek-flash provider missing")
	}
	if flash.Price == nil || flash.Price.Output != 0.28 || flash.Price.Currency != "$" {
		t.Fatalf("flash price = %+v, want persisted USD preset", flash.Price)
	}
}

func TestLoadForRootAutoCurrencyDoesNotMixPartialOfficialPrices(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	t.Setenv("REASONIX_CREDENTIALS_STORE", "file")
	body := `language = "zh"

[[providers]]
name = "deepseek"
kind = "openai"
base_url = "https://api.deepseek.com"
models = ["deepseek-v4-flash", "deepseek-v4-pro"]
default = "deepseek-v4-flash"

[providers.prices]
deepseek-v4-flash = { cache_hit = 0.0028, input = 0.14, output = 0.28, currency = "$" }
`
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	c, err := LoadForRoot(t.TempDir())
	if err != nil {
		t.Fatalf("LoadForRoot: %v", err)
	}
	p, ok := c.Provider("deepseek")
	if !ok {
		t.Fatal("deepseek provider missing")
	}
	// Partial official USD prices freeze billing_currency=USD; missing pro row
	// backfills USD rather than mixing with language-selected CNY.
	for _, model := range p.Models {
		price := p.Prices[model]
		if price == nil || price.Currency != "$" {
			t.Fatalf("price for %q = %+v, want consistent USD table", model, price)
		}
	}
}

func TestDeepSeekOfficialPricingCurrencyResolution(t *testing.T) {
	// Official list-price currency follows provider billing_currency, not display.
	for _, tt := range []struct {
		name      string
		providers []ProviderEntry
		want      string
	}{
		{name: "no providers defaults to USD", want: "USD"},
		{name: "explicit provider billing CNY", providers: []ProviderEntry{{Name: "deepseek-flash", Kind: "openai", BaseURL: "https://api.deepseek.com", BillingCurrency: "CNY"}}, want: "CNY"},
		{name: "explicit provider billing USD", providers: []ProviderEntry{{Name: "deepseek-flash", Kind: "openai", BaseURL: "https://api.deepseek.com", BillingCurrency: "USD"}}, want: "USD"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := &Config{Providers: tt.providers}
			if got := c.DeepSeekOfficialPricingCurrency(); got != tt.want {
				t.Fatalf("pricing currency = %q, want %q", got, tt.want)
			}
		})
	}
	// Display currency is independent.
	c := &Config{Language: "zh", Desktop: DesktopConfig{Currency: "USD"}}
	if got := c.ResolveDisplayCurrency(); got != "USD" {
		t.Fatalf("display = %q, want USD", got)
	}
	c2 := &Config{Language: "zh"}
	if got := c2.ResolveDisplayCurrency(); got != "" {
		t.Fatalf("display auto zh = %q, want unresolved auto", got)
	}
}

func TestLoadForRootKeepsPricingRegionUserGlobal(t *testing.T) {
	home := t.TempDir()
	project := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	t.Setenv("REASONIX_CREDENTIALS_STORE", "file")
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[desktop]\nlanguage = \"en\"\ncurrency = \"USD\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "reasonix.toml"), []byte("[desktop]\nlanguage = \"zh\"\ncurrency = \"CNY\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := LoadForRoot(project)
	if err != nil {
		t.Fatalf("LoadForRoot: %v", err)
	}
	if got := cfg.DesktopCurrency(); got != "USD" {
		t.Fatalf("project config overrode user pricing currency: got %q, want USD", got)
	}
	if got := cfg.DesktopLanguage(); got != "en" {
		t.Fatalf("project config overrode user desktop language: got %q, want en", got)
	}
}

func TestApplyDeepSeekOfficialDefaultPricingExplicitCurrencyWins(t *testing.T) {
	c := Default()
	c.Desktop.Language = "zh"
	c.Desktop.Currency = "USD"
	// Display currency no longer selects list-price tables; billing_currency does.
	flash, _ := c.Provider("deepseek-flash")
	flash.BillingCurrency = "USD"
	applyDeepSeekOfficialDefaultPricing(c)
	if flash.Price == nil || flash.Price.Output != 1.2 || flash.Price.Currency != "$" {
		t.Fatalf("flash price = %+v, want USD billing_currency table", flash.Price)
	}

	c.Desktop.Language = "en"
	c.Desktop.Currency = "CNY"
	flash.BillingCurrency = "CNY"
	// Only refresh when price still matches an official default in the *new*
	// billing currency — force official CNY rates for this assertion.
	flash.Price = deepSeekV4FlashPriceCNY()
	applyDeepSeekOfficialDefaultPricing(c)
	if flash.Price == nil || flash.Price.Output != 8 || flash.Price.Currency != "¥" {
		t.Fatalf("flash price = %+v, want CNY billing_currency table", flash.Price)
	}
}

func TestResetOfficialProviderPricingOnUpgradeRunsOnce(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reasonix.toml")
	c := &Config{
		ConfigVersion: 2,
		Providers: []ProviderEntry{
			{
				Name:    "deepseek",
				Kind:    "openai",
				BaseURL: "https://api.deepseek.com",
				Models:  []string{"deepseek-v4-flash", "deepseek-v4-pro"},
				Default: "deepseek-v4-flash",
				Price:   &provider.Pricing{CacheHit: 9, Input: 9, Output: 9, Currency: "$"},
				Prices: map[string]*provider.Pricing{
					"deepseek-v4-flash": {CacheHit: 8, Input: 8, Output: 8, Currency: "$"},
				},
			},
			{
				Name:    "mimo-api",
				Kind:    "openai",
				BaseURL: "https://api.xiaomimimo.com/v1",
				Models:  []string{"mimo-v2.5-pro", "mimo-v2.5", "mimo-v2-omni"},
				Default: "mimo-v2.5-pro",
				Price:   &provider.Pricing{CacheHit: 7, Input: 7, Output: 7, Currency: "$"},
			},
		},
	}
	if err := c.SaveTo(path); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}

	changed, err := ResetOfficialProviderPricingOnUpgrade(path)
	if err != nil {
		t.Fatalf("ResetOfficialProviderPricingOnUpgrade: %v", err)
	}
	if !changed {
		t.Fatal("upgrade reset did not run for config_version 2")
	}
	var got Config
	if _, err := toml.DecodeFile(path, &got); err != nil {
		t.Fatalf("decode migrated config: %v", err)
	}
	if got.ConfigVersion != Default().ConfigVersion {
		t.Fatalf("config_version = %d, want %d", got.ConfigVersion, Default().ConfigVersion)
	}
	deepseek, ok := got.Provider("deepseek")
	if !ok {
		t.Fatal("deepseek provider missing")
	}
	if deepseek.Price != nil {
		t.Fatalf("deepseek provider-wide price = %+v, want nil after reset", deepseek.Price)
	}
	if p := deepseek.Prices["deepseek-v4-flash"]; p == nil || p.Currency != "$" || p.Output != 1.2 {
		t.Fatalf("deepseek flash price = %+v, want USD default", p)
	}
	if p := deepseek.Prices["deepseek-v4-pro"]; p == nil || p.Currency != "$" || p.Output != 3.96 {
		t.Fatalf("deepseek pro price = %+v, want USD default", p)
	}
	mimo, ok := got.Provider("mimo-api")
	if !ok {
		t.Fatal("mimo-api provider missing")
	}
	if mimo.Price == nil || mimo.Price.Currency != "$" || mimo.Price.Output != 7 {
		t.Fatalf("mimo provider-wide price = %+v, want custom price preserved", mimo.Price)
	}

	deepseek.Prices["deepseek-v4-flash"] = &provider.Pricing{CacheHit: 4, Input: 4, Output: 4, Currency: "$"}
	if err := got.SaveTo(path); err != nil {
		t.Fatalf("SaveTo after custom edit: %v", err)
	}
	changed, err = ResetOfficialProviderPricingOnUpgrade(path)
	if err != nil {
		t.Fatalf("second ResetOfficialProviderPricingOnUpgrade: %v", err)
	}
	if changed {
		t.Fatal("upgrade reset ran again after config_version was updated")
	}
	got = Config{}
	if _, err := toml.DecodeFile(path, &got); err != nil {
		t.Fatalf("decode custom config: %v", err)
	}
	deepseek, _ = got.Provider("deepseek")
	if p := deepseek.Prices["deepseek-v4-flash"]; p == nil || p.Output != 4 || p.Currency != "$" {
		t.Fatalf("post-upgrade custom flash price = %+v, want preserved", p)
	}
}
