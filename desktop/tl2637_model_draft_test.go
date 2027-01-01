package main

import (
	"path/filepath"
	"slices"
	"testing"

	"reasonix/internal/config"
)

func TestTL2637EnabledModelsReadback(t *testing.T) {
	home := isolateDesktopUserDirs(t)
	t.Chdir(home)
	path := filepath.Join(home, "reasonix", "config.toml")
	if config.UserConfigPath() != path {
		t.Fatal("model settings must use the isolated config")
	}
	app := NewApp()
	provider := ProviderView{Name: "draft-relay", Kind: "openai", BaseURL: "https://relay.example.test/v1",
		Models: []string{"chat-a", "chat-b", "gpt-image"}, Default: "chat-a"}
	for _, tc := range []struct {
		name     string
		declared bool
		want     []string
	}{
		{"undeclared", false, []string{"chat-a", "chat-b"}},
		{"declared", true, []string{"chat-a", "chat-b", "gpt-image"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.declared {
				provider.ModelOverrides = []ProviderModelOverrideView{{Model: "gpt-image", OutputImage: &tc.declared}}
			}
			receipt := app.ApplyModelSettings(ModelSettingsChange{
				Kind: "provider_save", RequestID: tc.name, Provider: &provider,
				ExpectedFingerprint: app.Settings().ModelSettingsFingerprint,
			})
			if !receipt.Persisted {
				t.Fatalf("provider save: %v", receipt.Issues)
			}
			cfg, err := config.LoadForEditWithoutCredentialsReadOnlyStrict(path)
			if err != nil {
				t.Fatal(err)
			}
			entry, ok := cfg.Provider(provider.Name)
			if !ok || !slices.Equal(entry.ModelList(), tc.want) {
				t.Fatalf("config.toml must contain exactly %v for %s", tc.want, provider.Name)
			}
			image := entry.ModelOverrides["gpt-image"]
			if image.OutputsImage() != tc.declared || image.OutputText != nil {
				t.Fatal("image declaration changed or text output was inferred")
			}
			for _, view := range app.Settings().Providers {
				if view.Name == provider.Name {
					if !slices.Equal(view.Models, tc.want) {
						t.Fatalf("settings models = %v, want %v", view.Models, tc.want)
					}
					t.Logf("persisted=%t requested=%v disk=%v settings=%v", receipt.Persisted, provider.Models, entry.ModelList(), view.Models)
					return
				}
			}
			t.Fatal("saved connection missing from settings")
		})
	}
}
