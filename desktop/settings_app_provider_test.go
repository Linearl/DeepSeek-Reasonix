package main

// settings_app_provider_test.go — settings_app 测试·provider 保存与 websearch 卷（tl2665 纯移动拆分，源 settings_app_test.go）。
// SaveProvider 过滤/目录原子落盘/过期拒绝/隐藏字段与端点镜像、websearch 开关与 DeepSeek 组别名。
// 测试体逐字节搬运零变更。

import (
	"context"
	"os"
	"reasonix/desktop/internal/desktop/settingsview"
	"reflect"
	"strings"
	"testing"

	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/provider"
)

func TestSaveProviderFiltersNonChatModels(t *testing.T) {
	isolateDesktopUserDirs(t)

	app := NewApp()
	if err := app.SaveProvider(ProviderView{
		Name:    "mimo-api",
		Kind:    "openai",
		BaseURL: "https://api.xiaomimimo.com/v1",
		Models:  []string{"mimo-v2.5-asr", "mimo-v2.5-pro", "mimo-v2.5-tts"},
		VisionModels: []string{
			"mimo-v2.5-asr",
			"mimo-v2.5-pro",
			"mimo-v2.5-tts",
		},
		VisionModelsSet: true,
		Default:         "mimo-v2.5-asr",
		APIKeyEnv:       "MIMO_API_KEY",
	}); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}

	cfg := config.LoadForEdit(config.UserConfigPath())
	got, ok := cfg.Provider("mimo-api")
	if !ok {
		t.Fatal("saved provider not found")
	}
	want := []string{"mimo-v2.5-pro"}
	if !reflect.DeepEqual(got.ModelList(), want) {
		t.Errorf("saved provider models = %v, want %v", got.ModelList(), want)
	}
	if got.DefaultModel() != "mimo-v2.5-pro" {
		t.Errorf("saved provider default = %q, want mimo-v2.5-pro", got.DefaultModel())
	}
	if got, want := got.VisionModels, []string{"mimo-v2.5-pro"}; !reflect.DeepEqual(got, want) {
		t.Errorf("saved provider vision_models = %v, want %v", got, want)
	}
	raw, err := os.ReadFile(config.UserConfigPath())
	if err != nil {
		t.Fatalf("read saved config: %v", err)
	}
	saved := string(raw)
	blockStart := strings.Index(saved, "\n[[providers]]\nname        = \"mimo-api\"")
	if blockStart < 0 {
		t.Fatalf("saved config missing mimo-api provider block:\n%s", raw)
	}
	block := saved[blockStart:]
	if next := strings.Index(block[len("\n[[providers]]"):], "\n[[providers]]"); next >= 0 {
		block = block[:len("\n[[providers]]")+next]
	}
	if !strings.Contains(block, `models      = ["mimo-v2.5-pro"]`) {
		t.Fatalf("saved provider block did not persist single selection as models array:\n%s", block)
	}
	if strings.Contains(block, `model       = "mimo-v2.5-pro"`) {
		t.Fatalf("saved provider block should not persist explicit single selection as legacy model:\n%s", block)
	}
	if !strings.Contains(block, `vision_models = ["mimo-v2.5-pro"]`) {
		t.Fatalf("saved provider block did not persist filtered vision_models:\n%s", block)
	}
}

func TestSaveProviderModelCatalogsPersistsFreshBatchAtomically(t *testing.T) {
	isolateDesktopUserDirs(t)

	app := NewApp()
	providers := []ProviderView{
		{Name: "batch-a", Kind: "openai", BaseURL: "https://a.example.com/v1", Models: []string{"model-a"}, APIKeyEnv: "BATCH_A_API_KEY", Headers: map[string]string{"X-Tenant": "a"}},
		{Name: "batch-b", Kind: "openai", BaseURL: "https://b.example.com/v1", Models: []string{"model-b"}, APIKeyEnv: "BATCH_B_API_KEY"},
	}
	for _, provider := range providers {
		if err := app.SaveProvider(provider); err != nil {
			t.Fatalf("SaveProvider(%s): %v", provider.Name, err)
		}
	}

	cfg := config.LoadForEdit(config.UserConfigPath())
	a, _ := cfg.Provider("batch-a")
	b, _ := cfg.Provider("batch-b")
	updates := []ProviderModelCatalogUpdate{
		{Name: "batch-a", ExpectedFingerprint: settingsview.ProviderModelCatalogFingerprint(*a), Models: []string{"model-a", "model-a-new"}, Default: "model-a-new"},
		{Name: "batch-b", ExpectedFingerprint: settingsview.ProviderModelCatalogFingerprint(*b), Models: []string{"model-b", "model-b-new"}, Default: "model-b-new"},
	}
	applied, err := app.SaveProviderModelCatalogs(updates)
	if err != nil {
		t.Fatalf("SaveProviderModelCatalogs: %v", err)
	}
	if !reflect.DeepEqual(applied, []string{"batch-a", "batch-b"}) {
		t.Fatalf("applied = %v, want both providers", applied)
	}

	cfg = config.LoadForEdit(config.UserConfigPath())
	a, _ = cfg.Provider("batch-a")
	b, _ = cfg.Provider("batch-b")
	if a.DefaultModel() != "model-a-new" || b.DefaultModel() != "model-b-new" {
		t.Fatalf("catalog defaults = %q/%q, want model-a-new/model-b-new", a.DefaultModel(), b.DefaultModel())
	}
	if a.BaseURL != providers[0].BaseURL || a.APIKeyEnv != providers[0].APIKeyEnv || a.Headers["X-Tenant"] != "a" {
		t.Fatalf("narrow catalog update changed provider identity: %+v", *a)
	}

	aFingerprint := settingsview.ProviderModelCatalogFingerprint(*a)
	bFingerprint := settingsview.ProviderModelCatalogFingerprint(*b)
	if _, err := app.SaveProviderModelCatalogs([]ProviderModelCatalogUpdate{
		{Name: "batch-a", ExpectedFingerprint: aFingerprint, Models: []string{"must-not-persist"}},
		{Name: "batch-b", ExpectedFingerprint: bFingerprint, Models: []string{"text-embedding-3-small"}},
	}); err == nil {
		t.Fatal("SaveProviderModelCatalogs invalid batch returned nil error")
	}
	cfg = config.LoadForEdit(config.UserConfigPath())
	a, _ = cfg.Provider("batch-a")
	if a.DefaultModel() == "must-not-persist" {
		t.Fatal("SaveProviderModelCatalogs persisted a partial invalid batch")
	}
}

func TestSaveProviderModelCatalogsRejectsStaleCompletion(t *testing.T) {
	isolateDesktopUserDirs(t)

	app := NewApp()
	if err := app.SaveProvider(ProviderView{
		Name: "race-provider", Kind: "openai", BaseURL: "https://old.example.com/v1",
		Models: []string{"old-model"}, Default: "old-model", APIKeyEnv: "OLD_API_KEY",
		Headers: map[string]string{"X-Version": "old"},
	}); err != nil {
		t.Fatalf("SaveProvider(old): %v", err)
	}
	cfg := config.LoadForEdit(config.UserConfigPath())
	old, _ := cfg.Provider("race-provider")
	oldFingerprint := settingsview.ProviderModelCatalogFingerprint(*old)

	started := make(chan struct{})
	release := make(chan struct{})
	type result struct {
		applied []string
		err     error
	}
	done := make(chan result, 1)
	go func() {
		close(started)
		<-release
		applied, err := app.SaveProviderModelCatalogs([]ProviderModelCatalogUpdate{{
			Name: "race-provider", ExpectedFingerprint: oldFingerprint,
			Models: []string{"old-model", "stale-fetched-model"}, Default: "stale-fetched-model",
		}})
		done <- result{applied: applied, err: err}
	}()
	<-started

	if err := app.SaveProvider(ProviderView{
		Name: "race-provider", Kind: "openai", BaseURL: "https://new.example.com/v1",
		Models: []string{"new-model"}, Default: "new-model", APIKeyEnv: "NEW_API_KEY",
		Headers: map[string]string{"X-Version": "new"},
	}); err != nil {
		t.Fatalf("SaveProvider(new): %v", err)
	}
	close(release)
	gotResult := <-done
	if gotResult.err != nil {
		t.Fatalf("stale SaveProviderModelCatalogs: %v", gotResult.err)
	}
	if len(gotResult.applied) != 0 {
		t.Fatalf("stale update applied providers %v, want none", gotResult.applied)
	}

	cfg = config.LoadForEdit(config.UserConfigPath())
	got, _ := cfg.Provider("race-provider")
	if got.BaseURL != "https://new.example.com/v1" || got.APIKeyEnv != "NEW_API_KEY" || got.Headers["X-Version"] != "new" {
		t.Fatalf("stale completion overwrote provider identity: %+v", *got)
	}
	if !reflect.DeepEqual(got.ChatModelList(), []string{"new-model"}) || got.DefaultModel() != "new-model" {
		t.Fatalf("stale completion overwrote model selection: models=%v default=%q", got.ChatModelList(), got.DefaultModel())
	}
}

func TestSaveProviderModelCatalogsRejectsStaleCredentialSnapshot(t *testing.T) {
	isolateDesktopUserDirs(t)

	app := NewApp()
	if err := app.SaveProvider(ProviderView{
		Name: "credential-race", Kind: "openai", BaseURL: "https://credential.example.com/v1",
		Models: []string{"current-model"}, APIKeyEnv: "CREDENTIAL_RACE_API_KEY",
	}); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}
	if _, err := app.SaveProviderKey("CREDENTIAL_RACE_API_KEY", "old-key"); err != nil {
		t.Fatalf("SaveProviderKey(old): %v", err)
	}
	cfg := config.LoadForEdit(config.UserConfigPath())
	provider, _ := cfg.Provider("credential-race")
	oldFingerprint := settingsview.ProviderModelCatalogFingerprint(*provider)

	if _, err := app.SetConnectionKey("credential-race", "new-key-with-different-length"); err != nil {
		t.Fatalf("SaveProviderKey(new): %v", err)
	}
	applied, err := app.SaveProviderModelCatalogs([]ProviderModelCatalogUpdate{{
		Name: "credential-race", ExpectedFingerprint: oldFingerprint,
		Models: []string{"current-model", "stale-key-model"}, Default: "stale-key-model",
	}})
	if err != nil {
		t.Fatalf("SaveProviderModelCatalogs: %v", err)
	}
	if len(applied) != 0 {
		t.Fatalf("credential-stale update applied providers %v, want none", applied)
	}
	cfg = config.LoadForEdit(config.UserConfigPath())
	provider, _ = cfg.Provider("credential-race")
	if !reflect.DeepEqual(provider.ChatModelList(), []string{"current-model"}) {
		t.Fatalf("credential-stale update overwrote models: %v", provider.ChatModelList())
	}
}

func TestSaveProviderModelCatalogsRejectsOverlappingCredentialRotation(t *testing.T) {
	isolateDesktopUserDirs(t)

	app := NewApp()
	const keyEnv = "CREDENTIAL_OVERLAP_API_KEY"
	if err := app.SaveProvider(ProviderView{
		Name: "credential-overlap", Kind: "openai", BaseURL: "https://credential.example.com/v1",
		Models: []string{"current-model"}, APIKeyEnv: keyEnv,
	}); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}
	if _, err := app.SaveProviderKey(keyEnv, "old-key"); err != nil {
		t.Fatalf("SaveProviderKey(old): %v", err)
	}
	cfg := config.LoadForEdit(config.UserConfigPath())
	provider, _ := cfg.Provider("credential-overlap")
	oldFingerprint := settingsview.ProviderModelCatalogFingerprint(*provider)

	snapshotRead := make(chan struct{})
	releaseApply := make(chan struct{})
	app.providerCatalogBeforeCredentialLockHook = func(string) {
		close(snapshotRead)
		<-releaseApply
	}
	type result struct {
		applied []string
		err     error
	}
	catalogDone := make(chan result, 1)
	go func() {
		applied, err := app.SaveProviderModelCatalogs([]ProviderModelCatalogUpdate{{
			Name: "credential-overlap", ExpectedFingerprint: oldFingerprint,
			Models: []string{"current-model", "stale-key-model"}, Default: "stale-key-model",
		}})
		catalogDone <- result{applied: applied, err: err}
	}()
	<-snapshotRead

	// Keep the replacement the same length as the old value: revision safety
	// must come from credential contents and locking, not size or mtime luck.
	if _, err := config.SetCredential(provider.APIKeyEnv, "new-key"); err != nil {
		close(releaseApply)
		t.Fatalf("external credential rotation: %v", err)
	}
	close(releaseApply)
	gotResult := <-catalogDone
	if gotResult.err != nil {
		t.Fatalf("SaveProviderModelCatalogs: %v", gotResult.err)
	}
	if len(gotResult.applied) != 0 {
		t.Fatalf("credential-stale update applied providers %v, want none", gotResult.applied)
	}

	cfg = config.LoadForEdit(config.UserConfigPath())
	provider, _ = cfg.Provider("credential-overlap")
	if !reflect.DeepEqual(provider.ChatModelList(), []string{"current-model"}) {
		t.Fatalf("overlapping credential rotation persisted stale models: %v", provider.ChatModelList())
	}
}

func TestSaveProviderPersistsThinkingOverride(t *testing.T) {
	isolateDesktopUserDirs(t)

	app := NewApp()
	if err := app.SaveProvider(ProviderView{
		Name:      "glm-proxy",
		Kind:      "openai",
		BaseURL:   "https://proxy.example.com/v1",
		Models:    []string{"glm-4.5-air"},
		APIKeyEnv: "GLM_PROXY_API_KEY",
		Thinking:  "DISABLED",
	}); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}

	cfg := config.LoadForEdit(config.UserConfigPath())
	got, ok := cfg.Provider("glm-proxy")
	if !ok {
		t.Fatal("saved provider not found")
	}
	if got.Thinking != "disabled" {
		t.Fatalf("saved provider thinking = %q, want disabled", got.Thinking)
	}
}

func TestSaveProviderPersistsAuthHeader(t *testing.T) {
	isolateDesktopUserDirs(t)

	app := NewApp()
	if err := app.SaveProvider(ProviderView{
		Name:       "minimax-global-anthropic",
		Kind:       "anthropic",
		BaseURL:    "https://api.minimax.io/anthropic",
		Models:     []string{"MiniMax-M3"},
		APIKeyEnv:  "MINIMAX_API_KEY",
		AuthHeader: true,
	}); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}

	cfg := config.LoadForEdit(config.UserConfigPath())
	got, ok := cfg.Provider("minimax-global-anthropic")
	if !ok {
		t.Fatal("saved provider not found")
	}
	if !got.AuthHeader {
		t.Fatal("saved provider auth_header = false, want true")
	}
	view := settingsview.ProviderViewFromEntry(*got, false, true)
	if !view.AuthHeader {
		t.Fatal("provider view authHeader = false, want true")
	}
}

func TestSaveProviderPersistsAndMirrorsCustomEndpointURLs(t *testing.T) {
	isolateDesktopUserDirs(t)

	app := NewApp()
	if err := app.SaveProvider(ProviderView{
		Name:       "sub2api",
		Kind:       "openai",
		BaseURL:    "https://proxy.example.com/v1",
		ChatURL:    " https://legacy.example.com/chat/completions/ ",
		RequestURL: " https://proxy.example.com/custom/chat/completions/?token=1 ",
		ModelsURL:  " https://proxy.example.com/v1/models ",
		Models:     []string{"model-a"},
		Default:    "model-a",
		APIKeyEnv:  "SUB2API_KEY",
	}); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}

	cfg := config.LoadForEdit(config.UserConfigPath())
	got, ok := cfg.Provider("sub2api")
	if !ok {
		t.Fatal("saved provider not found")
	}
	if got.ChatURL != "https://proxy.example.com/custom/chat/completions/?token=1" {
		t.Fatalf("saved chat_url = %q", got.ChatURL)
	}
	if got.RequestURL != "https://proxy.example.com/custom/chat/completions/?token=1" {
		t.Fatalf("saved request_url = %q", got.RequestURL)
	}
	if got.ModelsURL != "https://proxy.example.com/v1/models" {
		t.Fatalf("saved models_url = %q", got.ModelsURL)
	}

	view := app.Settings()
	for _, provider := range view.Providers {
		if provider.Name != "sub2api" {
			continue
		}
		if provider.ChatURL != "https://proxy.example.com/custom/chat/completions/?token=1" {
			t.Fatalf("Settings chatUrl = %q", provider.ChatURL)
		}
		if provider.RequestURL != "https://proxy.example.com/custom/chat/completions/?token=1" {
			t.Fatalf("Settings requestUrl = %q", provider.RequestURL)
		}
		if provider.ModelsURL != "https://proxy.example.com/v1/models" {
			t.Fatalf("Settings modelsUrl = %q", provider.ModelsURL)
		}
		return
	}
	t.Fatalf("Settings providers missing sub2api: %+v", view.Providers)
}

func TestSaveProviderPreservesHiddenProviderFields(t *testing.T) {
	isolateDesktopUserDirs(t)

	cfg := config.LoadForEdit(config.UserConfigPath())
	cfg.Providers = []config.ProviderEntry{{
		Name:         "custom",
		Kind:         "openai",
		BaseURL:      "https://proxy.example.com/v1",
		Models:       []string{"model-a", "model-b"},
		Default:      "model-a",
		APIKeyEnv:    "CUSTOM_API_KEY",
		Price:        &provider.Pricing{Input: 1, Output: 2, Currency: "$"},
		Prices:       map[string]*provider.Pricing{"model-b": {Input: 3, Output: 4, Currency: "$"}},
		Thinking:     "adaptive",
		Effort:       "high",
		VisionDetail: "low",
		ExtraBody:    map[string]any{"enable_thinking": true},
		NoProxy:      true,
	}}
	if err := cfg.SaveTo(config.UserConfigPath()); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}

	app := NewApp()
	settings := app.Settings()
	var view ProviderView
	found := false
	for _, p := range settings.Providers {
		if p.Name == "custom" {
			view = p
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("Settings providers missing custom: %+v", settings.Providers)
	}
	if view.ExtraBody["enable_thinking"] != true {
		t.Fatalf("settings extra_body = %+v, want enable_thinking=true", view.ExtraBody)
	}

	if err := app.SaveProvider(view); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}

	gotCfg := config.LoadForEdit(config.UserConfigPath())
	got, ok := gotCfg.Provider("custom")
	if !ok {
		t.Fatal("saved provider not found")
	}
	if got.Price == nil || got.Price.Input != 1 || got.Price.Output != 2 || got.Price.Currency != "$" {
		t.Fatalf("provider-wide price = %+v, want preserved", got.Price)
	}
	if got.Prices["model-b"] == nil || got.Prices["model-b"].Input != 3 || got.Prices["model-b"].Output != 4 || got.Prices["model-b"].Currency != "$" {
		t.Fatalf("per-model prices = %+v, want model-b price preserved", got.Prices)
	}
	if got.Thinking != "adaptive" || got.Effort != "high" {
		t.Fatalf("thinking/effort = %q/%q, want adaptive/high", got.Thinking, got.Effort)
	}
	if got.VisionDetail != "low" {
		t.Fatalf("vision_detail = %q, want low", got.VisionDetail)
	}
	if got.ExtraBody["enable_thinking"] != true {
		t.Fatalf("extra_body = %+v, want enable_thinking=true", got.ExtraBody)
	}
	if !got.NoProxy {
		t.Fatal("no_proxy = false, want preserved true")
	}
}

func TestSaveProviderClearsProviderWideVisionForPerModelSelection(t *testing.T) {
	isolateDesktopUserDirs(t)

	cfg := config.LoadForEdit(config.UserConfigPath())
	cfg.Providers = []config.ProviderEntry{{
		Name:    "custom",
		Kind:    "openai",
		BaseURL: "https://proxy.example.com/v1",
		Models:  []string{"text-only", "qwen-vl-plus"},
		Default: "text-only",
		Vision:  true,
	}}
	if err := cfg.SaveTo(config.UserConfigPath()); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}

	if err := NewApp().SaveProvider(ProviderView{
		Name:            "custom",
		Kind:            "openai",
		BaseURL:         "https://proxy.example.com/v1",
		Models:          []string{"text-only", "qwen-vl-plus"},
		VisionModels:    []string{"qwen-vl-plus"},
		VisionModelsSet: true,
		Default:         "text-only",
	}); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}

	gotCfg := config.LoadForEdit(config.UserConfigPath())
	got, ok := gotCfg.Provider("custom")
	if !ok {
		t.Fatal("saved provider not found")
	}
	if got.Vision {
		t.Fatal("saved provider kept provider-wide vision=true")
	}
	if got, want := got.VisionModels, []string{"qwen-vl-plus"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("saved provider vision_models = %v, want %v", got, want)
	}
	textOnly := *got
	textOnly.Model = "text-only"
	if config.EffectiveVision(&textOnly) {
		t.Fatal("unchecked text-only model should not inherit image input")
	}
	vision := *got
	vision.Model = "qwen-vl-plus"
	if !config.EffectiveVision(&vision) {
		t.Fatal("checked vision model should keep image input")
	}
}

func TestSaveProviderPreservesExplicitEmptyVisionModels(t *testing.T) {
	isolateDesktopUserDirs(t)

	if err := NewApp().SaveProvider(ProviderView{
		Name:            "custom",
		Kind:            "openai",
		BaseURL:         "https://proxy.example.com/v1",
		Models:          []string{"text-only", "qwen-vl-plus"},
		VisionModels:    []string{},
		VisionModelsSet: true,
		Default:         "text-only",
	}); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}

	cfg := config.LoadForEdit(config.UserConfigPath())
	got, ok := cfg.Provider("custom")
	if !ok {
		t.Fatal("saved provider not found")
	}
	if got.VisionModels == nil || len(got.VisionModels) != 0 {
		t.Fatalf("saved provider vision_models = %#v, want explicit empty list", got.VisionModels)
	}
	raw, err := os.ReadFile(config.UserConfigPath())
	if err != nil {
		t.Fatalf("read saved config: %v", err)
	}
	if !strings.Contains(string(raw), `vision_models = []`) {
		t.Fatalf("saved config did not persist explicit empty vision_models:\n%s", raw)
	}
}

func TestSaveProviderPersistsWebSearchOn(t *testing.T) {
	isolateDesktopUserDirs(t)

	if err := NewApp().SaveProvider(ProviderView{
		Name:      "deepseek-responses",
		Kind:      "responses",
		BaseURL:   "https://api.deepseek.com",
		Models:    []string{"deepseek-v4-flash"},
		Default:   "deepseek-v4-flash",
		WebSearch: true,
	}); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}

	cfg := config.LoadForEdit(config.UserConfigPath())
	got, ok := cfg.Provider("deepseek-responses")
	if !ok || got.WebSearch == nil || !*got.WebSearch {
		t.Fatalf("saved provider = %+v, found=%v; want web_search=true", got, ok)
	}
	raw, err := os.ReadFile(config.UserConfigPath())
	if err != nil {
		t.Fatalf("read saved config: %v", err)
	}
	if !strings.Contains(string(raw), "web_search  = true") {
		t.Fatalf("saved config did not persist web_search:\n%s", raw)
	}
}

func TestSaveProviderPersistsExplicitWebSearchOff(t *testing.T) {
	isolateDesktopUserDirs(t)

	if err := NewApp().SaveProvider(ProviderView{
		Name:      "deepseek-responses",
		Kind:      "responses",
		BaseURL:   "https://api.deepseek.com",
		Models:    []string{"deepseek-v4-flash"},
		Default:   "deepseek-v4-flash",
		WebSearch: false,
	}); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}

	cfg := config.LoadForEdit(config.UserConfigPath())
	got, ok := cfg.Provider("deepseek-responses")
	if !ok || got.WebSearch == nil || *got.WebSearch || config.EffectiveWebSearch(got) {
		t.Fatalf("saved provider = %+v, found=%v; want explicit web_search=false", got, ok)
	}
	raw, err := os.ReadFile(config.UserConfigPath())
	if err != nil {
		t.Fatalf("read saved config: %v", err)
	}
	if !strings.Contains(string(raw), "web_search  = false") {
		t.Fatalf("saved config did not persist web_search=false:\n%s", raw)
	}
}

func TestSetProviderWebSearchUpdatesGroupedDeepSeekAliasesAtomically(t *testing.T) {
	isolateDesktopUserDirs(t)

	enabled := true
	cfg := config.LoadForEdit(config.UserConfigPath())
	cfg.Desktop.ProviderAccess = []string{"deepseek-flash", "deepseek-pro"}
	cfg.Providers = []config.ProviderEntry{
		{
			Name: "deepseek-flash", Kind: "anthropic", BaseURL: "https://api.deepseek.com/anthropic",
			Models: []string{"deepseek-v4-flash"}, Headers: map[string]string{"X-Route": "flash"}, WebSearch: &enabled,
		},
		{
			Name: "deepseek-pro", Kind: "anthropic", BaseURL: "https://api.deepseek.com/anthropic",
			Models: []string{"deepseek-v4-pro"}, Headers: map[string]string{"X-Route": "pro"}, WebSearch: &enabled,
		},
	}
	if err := cfg.SaveTo(config.UserConfigPath()); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}

	if err := NewApp().SetProviderWebSearch([]string{"deepseek-flash", "deepseek-pro", "deepseek-flash"}, false); err != nil {
		t.Fatalf("SetProviderWebSearch: %v", err)
	}

	got := config.LoadForEdit(config.UserConfigPath())
	for _, name := range []string{"deepseek-flash", "deepseek-pro"} {
		entry, ok := got.Provider(name)
		if !ok || entry.WebSearch == nil || *entry.WebSearch {
			t.Fatalf("provider %q = %+v, found=%v; want explicit web_search=false", name, entry, ok)
		}
	}
	if flash, _ := got.Provider("deepseek-flash"); flash.Headers["X-Route"] != "flash" {
		t.Fatalf("Flash custom transport fields changed: %+v", flash)
	}
	if pro, _ := got.Provider("deepseek-pro"); pro.Headers["X-Route"] != "pro" {
		t.Fatalf("Pro custom transport fields changed: %+v", pro)
	}
}

func TestSetProviderWebSearchRejectsWholeGroupBeforeWriting(t *testing.T) {
	isolateDesktopUserDirs(t)

	enabled := true
	cfg := config.LoadForEdit(config.UserConfigPath())
	cfg.Providers = []config.ProviderEntry{
		{Name: "deepseek", Kind: "anthropic", BaseURL: "https://api.deepseek.com/anthropic", Models: []string{"deepseek-v4-flash"}, WebSearch: &enabled},
		{Name: "proxy", Kind: "anthropic", BaseURL: "https://gateway.example/anthropic", Models: []string{"custom-model"}, WebSearch: &enabled},
	}
	if err := cfg.SaveTo(config.UserConfigPath()); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}

	if err := NewApp().SetProviderWebSearch([]string{"deepseek", "proxy"}, false); err == nil {
		t.Fatal("SetProviderWebSearch accepted an unverified endpoint")
	}

	got := config.LoadForEdit(config.UserConfigPath())
	entry, ok := got.Provider("deepseek")
	if !ok || entry.WebSearch == nil || !*entry.WebSearch {
		t.Fatalf("official provider was partially updated after group rejection: %+v, found=%v", entry, ok)
	}
}

func TestSetProviderWebSearchPreservesEveryVisibleRuntime(t *testing.T) {
	isolateDesktopUserDirs(t)
	setDesktopTestCredential(t, "DEEPSEEK_API_KEY", "sk-test")
	enabled := true
	cfg := config.Default()
	cfg.DefaultModel = "deepseek/deepseek-v4-flash"
	cfg.Desktop.ProviderAccess = []string{"deepseek"}
	cfg.Providers = []config.ProviderEntry{{
		Name: "deepseek", Kind: "anthropic", BaseURL: "https://api.deepseek.com/anthropic",
		Models: []string{"deepseek-v4-flash", "deepseek-v4-pro"}, Default: "deepseek-v4-flash",
		APIKeyEnv: "DEEPSEEK_API_KEY", WebSearch: &enabled,
	}}
	if err := cfg.SaveTo(config.UserConfigPath()); err != nil {
		t.Fatalf("save config: %v", err)
	}

	app := NewApp()
	app.ctx = context.Background()
	app.readyHook = func() {}
	newTab := func(id string) (*WorkspaceTab, *blockingSnapshotCtrl) {
		old := newBlockingSnapshotCtrl(control.New(control.Options{Label: cfg.DefaultModel, Sink: event.Discard}))
		close(old.releaseSnapshot)
		tab := &WorkspaceTab{
			ID: id, Scope: "global", Ready: true, Ctrl: old,
			Model: cfg.DefaultModel, Label: cfg.DefaultModel,
			Sink: newTabSink(id, app, nil), DisabledMCP: map[string]ServerView{},
		}
		return tab, old
	}
	first, oldFirst := newTab("first")
	second, oldSecond := newTab("second")
	app.tabs = map[string]*WorkspaceTab{first.ID: first, second.ID: second}
	app.tabOrder = []string{first.ID, second.ID}
	app.activeTabID = first.ID
	t.Cleanup(func() {
		for _, tab := range []*WorkspaceTab{first, second} {
			if tab.Ctrl != nil {
				tab.Ctrl.Close()
			}
			tab.ReleaseSessionLease()
		}
	})

	if err := app.SetProviderWebSearch([]string{"deepseek"}, false); err != nil {
		t.Fatalf("SetProviderWebSearch: %v", err)
	}
	if first.Ctrl != oldFirst || second.Ctrl != oldSecond || oldFirst.closeCount.Load() != 0 || oldSecond.closeCount.Load() != 0 {
		t.Fatal("saving web-search capability replaced a visible runtime")
	}
	got := config.LoadForEdit(config.UserConfigPath())
	provider, ok := got.Provider("deepseek")
	if !ok || provider.WebSearch == nil || *provider.WebSearch {
		t.Fatalf("persisted DeepSeek web_search = %+v, want false", provider)
	}
}

func TestSetProviderWebSearchSavesWithDetachedRuntime(t *testing.T) {
	isolateDesktopUserDirs(t)
	setDesktopTestCredential(t, "DEEPSEEK_API_KEY", "sk-test")
	enabled := true
	cfg := config.Default()
	cfg.DefaultModel = "deepseek/deepseek-v4-flash"
	cfg.Desktop.ProviderAccess = []string{"deepseek"}
	cfg.Providers = []config.ProviderEntry{{
		Name: "deepseek", Kind: "anthropic", BaseURL: "https://api.deepseek.com/anthropic",
		Model: "deepseek-v4-flash", APIKeyEnv: "DEEPSEEK_API_KEY", WebSearch: &enabled,
	}}
	if err := cfg.SaveTo(config.UserConfigPath()); err != nil {
		t.Fatalf("save config: %v", err)
	}

	app := NewApp()
	app.ctx = context.Background()
	detachedCtrl := control.New(control.Options{Label: cfg.DefaultModel, Sink: event.Discard})
	detached := &WorkspaceTab{ID: "detached", Scope: "global", Ctrl: detachedCtrl, Model: cfg.DefaultModel}
	app.detachedSessions = map[string]*WorkspaceTab{detached.ID: detached}
	t.Cleanup(detachedCtrl.Close)

	err := app.SetProviderWebSearch([]string{"deepseek"}, false)
	if err != nil || detached.Ctrl != detachedCtrl {
		t.Fatalf("SetProviderWebSearch must preserve detached runtime: %v", err)
	}
	got := config.LoadForEdit(config.UserConfigPath())
	provider, ok := got.Provider("deepseek")
	if !ok || provider.WebSearch == nil || *provider.WebSearch {
		t.Fatalf("web-search mutation was not saved: %+v", provider)
	}
}

func TestSaveProviderPreservesHiddenCustomWebSearchOverride(t *testing.T) {
	isolateDesktopUserDirs(t)

	enabled := true
	cfg := config.LoadForEdit(config.UserConfigPath())
	cfg.Providers = []config.ProviderEntry{{
		Name:      "custom-anthropic",
		Kind:      "anthropic",
		BaseURL:   "https://gateway.example/anthropic",
		Models:    []string{"custom-model"},
		WebSearch: &enabled,
	}}
	if err := cfg.SaveTo(config.UserConfigPath()); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}

	if err := NewApp().SaveProvider(ProviderView{
		Name:          "custom-anthropic",
		Kind:          "anthropic",
		BaseURL:       "https://gateway.example/anthropic",
		Models:        []string{"custom-model"},
		Default:       "custom-model",
		ContextWindow: 200_000,
		WebSearch:     false, // The hidden Settings control must not overwrite advanced TOML.
	}); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}

	gotCfg := config.LoadForEdit(config.UserConfigPath())
	got, ok := gotCfg.Provider("custom-anthropic")
	if !ok || got.WebSearch == nil || !*got.WebSearch || !config.EffectiveWebSearch(got) {
		t.Fatalf("saved provider = %+v, found=%v; want preserved advanced web_search=true", got, ok)
	}
}

func TestSaveProviderDoesNotCarryOfficialWebSearchToCustomEndpoint(t *testing.T) {
	isolateDesktopUserDirs(t)

	enabled := true
	cfg := config.LoadForEdit(config.UserConfigPath())
	cfg.Providers = []config.ProviderEntry{{
		Name:      "deepseek-customized",
		Kind:      "anthropic",
		BaseURL:   "https://api.deepseek.com/anthropic",
		Models:    []string{"deepseek-v4-flash"},
		WebSearch: &enabled,
	}}
	if err := cfg.SaveTo(config.UserConfigPath()); err != nil {
		t.Fatalf("SaveTo: %v", err)
	}

	if err := NewApp().SaveProvider(ProviderView{
		Name:      "deepseek-customized",
		Kind:      "anthropic",
		BaseURL:   "https://gateway.example/anthropic",
		Models:    []string{"deepseek-v4-flash"},
		Default:   "deepseek-v4-flash",
		WebSearch: false,
	}); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}

	gotCfg := config.LoadForEdit(config.UserConfigPath())
	got, ok := gotCfg.Provider("deepseek-customized")
	if !ok || got.WebSearch != nil || config.EffectiveWebSearch(got) {
		t.Fatalf("saved provider = %+v, found=%v; want official web search cleared after endpoint change", got, ok)
	}
}
