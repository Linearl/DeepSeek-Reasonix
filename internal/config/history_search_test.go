package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

func TestHistorySearchVerifyRequiresReadableSavedOverride(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	if VerifyHistorySearchMaxMB(0) == nil {
		t.Fatal("missing file cannot verify reset")
	}
	for _, data := range []string{"[invalid", "[history_search]\nmax_mb=256\n"} {
		if err := os.WriteFile(UserConfigPath(), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if VerifyHistorySearchMaxMB(0) == nil {
			t.Fatal("invalid file or explicit 256 cannot verify reset")
		}
	}
	if err := VerifyHistorySearchMaxMB(256); err != nil {
		t.Fatal(err)
	}
}

func TestHistorySearchProjectCannotOverrideSharedIndex(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[history_search]\nmax_mb=640\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "reasonix.toml"), []byte("[history_search]\nmax_mb=1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadForRootWithoutCredentialsReadOnly(project)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HistorySearch.MaxMB != 640 || !strings.Contains(RenderTOML(cfg), "[history_search]\nmax_mb = 640") {
		t.Fatalf("full export must keep the user's limit, merged limit %d", cfg.HistorySearch.MaxMB)
	}
}

func TestHistorySearchMaxMBDecodesAndRendersUserConfig(t *testing.T) {
	var cfg Config
	if _, err := toml.Decode("[history_search]\nmax_mb = 640\n", &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.HistorySearch.MaxMB != 640 {
		t.Fatalf("MaxMB = %d, want 640", cfg.HistorySearch.MaxMB)
	}

	user := RenderTOMLForScope(&cfg, RenderScopeUser)
	if !strings.Contains(user, "[history_search]\nmax_mb = 640") {
		t.Fatalf("user render lost history_search.max_mb:\n%s", user)
	}
	project := RenderTOMLForScope(&cfg, RenderScopeProject)
	if strings.Contains(project, "history_search") {
		t.Fatalf("project render leaked user-global history_search config:\n%s", project)
	}

	var roundTrip Config
	if _, err := toml.Decode(user, &roundTrip); err != nil {
		t.Fatalf("decode user render: %v", err)
	}
	if roundTrip.HistorySearch.MaxMB != 640 {
		t.Fatalf("round-tripped MaxMB = %d, want 640", roundTrip.HistorySearch.MaxMB)
	}
}

func TestHistorySearchMaxMBSurvivesUnrelatedSettingChange(t *testing.T) {
	cfg := Default()
	cfg.HistorySearch.MaxMB = 768
	cfg.Language = "zh"
	rendered := RenderTOMLForScope(cfg, RenderScopeUser)
	if !strings.Contains(rendered, "[history_search]\nmax_mb = 768") {
		t.Fatalf("unrelated setting render lost history_search.max_mb:\n%s", rendered)
	}
}

func TestSetHistorySearchMaxMBValidation(t *testing.T) {
	cfg := &Config{}
	for _, value := range []int{1, 1048576} {
		if err := cfg.SetHistorySearchMaxMB(value); err != nil {
			t.Errorf("SetHistorySearchMaxMB(%d): %v", value, err)
		}
		if cfg.HistorySearch.MaxMB != value {
			t.Errorf("MaxMB = %d, want %d", cfg.HistorySearch.MaxMB, value)
		}
	}
	if err := cfg.SetHistorySearchMaxMB(0); err != nil || cfg.HistorySearch.MaxMB != 0 {
		t.Errorf("zero should restore default: MaxMB=%d err=%v", cfg.HistorySearch.MaxMB, err)
	}
	for _, value := range []int{-1, 1048577} {
		if err := cfg.SetHistorySearchMaxMB(value); err == nil {
			t.Errorf("SetHistorySearchMaxMB(%d) should reject out-of-range value", value)
		}
	}
}
