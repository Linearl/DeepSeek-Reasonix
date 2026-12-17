package cli

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

import (
	"reasonix/internal/config"
	"reasonix/internal/i18n"
)

func TestConfigLoadIgnoresRetiredAutoPlan(t *testing.T) {
	isolateCLIConfigHome(t)
	if err := os.WriteFile("reasonix.toml", []byte("[agent]\nauto_plan = \"on\"\nauto_plan_classifier = \"deepseek-flash\"\n"), 0o644); err != nil {
		t.Fatalf("write project config: %v", err)
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.Agent.AutoPlan != "off" || cfg.Agent.AutoPlanClassifier != "" {
		t.Fatalf("retired auto-plan config = (%q, %q), want off/empty", cfg.Agent.AutoPlan, cfg.Agent.AutoPlanClassifier)
	}
}

func TestConfigAutoPlanCompatibilityCommandKeepsOffAsNoOp(t *testing.T) {
	isolateCLIConfigHome(t)
	path := config.UserConfigPath()
	cfg := config.Default()
	cfg.Agent.Temperature = 0.4
	if err := cfg.SaveTo(path); err != nil {
		t.Fatalf("write user config: %v", err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read user config before command: %v", err)
	}

	out := captureStdout(t, func() {
		if rc := Run([]string{"config", "auto-plan", "off"}, "test-version"); rc != 0 {
			t.Fatalf("config auto-plan off rc = %d, want 0", rc)
		}
	})
	if out != "auto_plan = \"off\"\n" {
		t.Fatalf("config auto-plan off output = %q", out)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read user config after command: %v", err)
	}
	if !bytes.Equal(after, before) {
		t.Fatalf("config auto-plan off must not rewrite user config\nbefore:\n%s\nafter:\n%s", before, after)
	}

	out = captureStdout(t, func() {
		if rc := Run([]string{"config", "auto-plan"}, "test-version"); rc != 0 {
			t.Fatalf("config auto-plan query rc = %d, want 0", rc)
		}
	})
	if out != "auto_plan = \"off\"\n" {
		t.Fatalf("config auto-plan query output = %q", out)
	}
}

func TestConfigAutoPlanCompatibilityCommandRejectsEnable(t *testing.T) {
	isolateCLIConfigHome(t)

	errOut := captureStderr(t, func() {
		if rc := Run([]string{"config", "auto-plan", "on"}, "test-version"); rc != 2 {
			t.Fatalf("config auto-plan on rc = %d, want 2", rc)
		}
	})
	if !strings.Contains(errOut, "automatic plan mode has been retired") {
		t.Fatalf("config auto-plan on stderr = %q", errOut)
	}
}

func TestConfigReasoningLanguageCommandWritesUserConfig(t *testing.T) {
	isolateCLIConfigHome(t)

	out := captureStdout(t, func() {
		if rc := Run([]string{"config", "reasoning-language", "zh"}, "test-version"); rc != 0 {
			t.Fatalf("config reasoning-language rc = %d, want 0", rc)
		}
	})
	if !strings.Contains(out, `reasoning_language = "zh"`) {
		t.Fatalf("config reasoning-language output = %q", out)
	}
	cfg := config.LoadForEdit(config.UserConfigPath())
	if cfg.Agent.ReasoningLanguage != "zh" || cfg.ReasoningLanguage() != "zh" {
		t.Fatalf("saved reasoning_language = %q/%q, want zh", cfg.Agent.ReasoningLanguage, cfg.ReasoningLanguage())
	}
}

func TestConfigReasoningLanguageLocalCreatesMinimalProjectOverride(t *testing.T) {
	isolateCLIConfigHome(t)

	userCfg := config.Default()
	userCfg.DefaultModel = "mimo-pro"
	if err := userCfg.SaveTo(config.UserConfigPath()); err != nil {
		t.Fatalf("write user config: %v", err)
	}

	out := captureStdout(t, func() {
		if rc := Run([]string{"config", "reasoning-language", "--local", "en"}, "test-version"); rc != 0 {
			t.Fatalf("config reasoning-language --local rc = %d, want 0", rc)
		}
	})
	if !strings.Contains(out, `reasoning_language = "en"`) {
		t.Fatalf("config reasoning-language --local output = %q", out)
	}

	body, err := os.ReadFile("reasonix.toml")
	if err != nil {
		t.Fatalf("read project config: %v", err)
	}
	if strings.Contains(string(body), "default_model") {
		t.Fatalf("project reasoning-language override should not pin default_model:\n%s", body)
	}
	if !strings.Contains(string(body), "[agent]") || !strings.Contains(string(body), `reasoning_language = "en"`) {
		t.Fatalf("project config missing reasoning_language override:\n%s", body)
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load merged config: %v", err)
	}
	if cfg.DefaultModel != "mimo-pro" {
		t.Fatalf("default_model = %q, want global mimo-pro", cfg.DefaultModel)
	}
	if cfg.ReasoningLanguage() != "en" {
		t.Fatalf("reasoning_language = %q, want local en", cfg.ReasoningLanguage())
	}
}

func TestConfigReasoningLanguageRejectsAliases(t *testing.T) {
	isolateCLIConfigHome(t)

	errOut := captureStderr(t, func() {
		if rc := Run([]string{"config", "reasoning-language", "中文"}, "test-version"); rc != 2 {
			t.Fatalf("config reasoning-language alias rc = %d, want 2", rc)
		}
	})
	if !strings.Contains(errOut, "must be auto|zh|en") {
		t.Fatalf("config reasoning-language alias stderr = %q", errOut)
	}
}

func TestConfigCompactRatioCommandWritesUserConfigAndReportsSource(t *testing.T) {
	isolateCLIConfigHome(t)
	userCfg := config.Default()
	userCfg.Agent.Temperature = 0.42
	if err := userCfg.SaveTo(config.UserConfigPath()); err != nil {
		t.Fatalf("write user config: %v", err)
	}

	out := captureStdout(t, func() {
		if rc := Run([]string{"config", "compact-ratio", "75.5"}, "test-version"); rc != 0 {
			t.Fatalf("config compact-ratio rc = %d, want 0", rc)
		}
	})
	if !strings.Contains(out, "compact_ratio = 75.5%") || !strings.Contains(out, "user:") {
		t.Fatalf("config compact-ratio output = %q", out)
	}
	cfg := config.LoadForEdit(config.UserConfigPath())
	if got := cfg.Agent.CompactRatio; got != 0.755 {
		t.Fatalf("saved compact ratio = %v, want 0.755", got)
	}
	if got := cfg.Agent.Temperature; got != 0.42 {
		t.Fatalf("compact-ratio update changed temperature to %v, want 0.42", got)
	}

	out = captureStdout(t, func() {
		if rc := Run([]string{"config", "compact-ratio"}, "test-version"); rc != 0 {
			t.Fatalf("config compact-ratio query rc = %d, want 0", rc)
		}
	})
	if !strings.Contains(out, "compact_ratio = 75.5%") || !strings.Contains(out, "user:") {
		t.Fatalf("config compact-ratio query output = %q", out)
	}
}

func TestConfigCompactRatioCommandAcceptsLowerBound(t *testing.T) {
	isolateCLIConfigHome(t)

	for _, value := range []string{"30", "64"} {
		t.Run(value, func(t *testing.T) {
			out := captureStdout(t, func() {
				if rc := Run([]string{"config", "compact-ratio", value}, "test-version"); rc != 0 {
					t.Fatalf("config compact-ratio %s rc = %d, want 0", value, rc)
				}
			})
			if !strings.Contains(out, "compact_ratio = "+value+"%") {
				t.Fatalf("config compact-ratio %s output = %q", value, out)
			}
			want := 0.0
			if value == "30" {
				want = 0.30
			} else {
				want = 0.64
			}
			if got := config.LoadForEdit(config.UserConfigPath()).Agent.CompactRatio; got != want {
				t.Fatalf("saved compact ratio = %v, want %v", got, want)
			}
		})
	}
}

func TestConfigCompactRatioQueryReportsBuiltInDefault(t *testing.T) {
	isolateCLIConfigHome(t)

	out := captureStdout(t, func() {
		if rc := Run([]string{"config", "compact-ratio"}, "test-version"); rc != 0 {
			t.Fatalf("config compact-ratio query rc = %d, want 0", rc)
		}
	})
	if out != "compact_ratio = 80% (built-in default)\n" {
		t.Fatalf("config compact-ratio query output = %q", out)
	}
}

func TestConfigCompactRatioLocalCreatesMinimalProjectOverride(t *testing.T) {
	isolateCLIConfigHome(t)

	userCfg := config.Default()
	userCfg.DefaultModel = "mimo-pro"
	if err := userCfg.SaveTo(config.UserConfigPath()); err != nil {
		t.Fatalf("write user config: %v", err)
	}

	out := captureStdout(t, func() {
		if rc := Run([]string{"config", "compact-ratio", "--local", "70"}, "test-version"); rc != 0 {
			t.Fatalf("config compact-ratio --local rc = %d, want 0", rc)
		}
	})
	if !strings.Contains(out, "compact_ratio = 70%") || !strings.Contains(out, "project:") {
		t.Fatalf("config compact-ratio --local output = %q", out)
	}

	body, err := os.ReadFile("reasonix.toml")
	if err != nil {
		t.Fatalf("read project config: %v", err)
	}
	if strings.Contains(string(body), "default_model") {
		t.Fatalf("project compact-ratio override should not pin default_model:\n%s", body)
	}
	if !strings.Contains(string(body), "[agent]") || !strings.Contains(string(body), "compact_ratio = 0.7") {
		t.Fatalf("project config missing compact_ratio override:\n%s", body)
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load merged config: %v", err)
	}
	if cfg.DefaultModel != "mimo-pro" {
		t.Fatalf("default_model = %q, want global mimo-pro", cfg.DefaultModel)
	}
	if cfg.Agent.CompactRatio != 0.7 {
		t.Fatalf("compact ratio = %v, want local 0.7", cfg.Agent.CompactRatio)
	}

	out = captureStdout(t, func() {
		if rc := Run([]string{"config", "compact-ratio"}, "test-version"); rc != 0 {
			t.Fatalf("config compact-ratio query rc = %d, want 0", rc)
		}
	})
	if !strings.Contains(out, "compact_ratio = 70%") || !strings.Contains(out, "project:") {
		t.Fatalf("project compact-ratio query output = %q", out)
	}
}

func TestConfigCompactRatioRejectsValuesOutsideEditableRange(t *testing.T) {
	isolateCLIConfigHome(t)

	for _, value := range []string{"29", "86", "NaN", "+Inf", "not-a-number"} {
		t.Run(value, func(t *testing.T) {
			errOut := captureStderr(t, func() {
				if rc := Run([]string{"config", "compact-ratio", value}, "test-version"); rc != 2 {
					t.Fatalf("config compact-ratio %s rc = %d, want 2", value, rc)
				}
			})
			if !strings.Contains(errOut, "percentage between 30 and 85") {
				t.Fatalf("config compact-ratio %s stderr = %q", value, errOut)
			}
		})
	}
	if _, err := os.Stat(config.UserConfigPath()); !os.IsNotExist(err) {
		t.Fatalf("invalid compact ratio wrote user config, stat err=%v", err)
	}
}

func TestConfigCurrencyCommandWritesUserConfig(t *testing.T) {
	isolateCLIConfigHome(t)

	out := captureStdout(t, func() {
		if rc := Run([]string{"config", "currency", "CNY"}, "test-version"); rc != 0 {
			t.Fatalf("config currency rc = %d, want 0", rc)
		}
	})
	if !strings.Contains(out, `currency = "CNY"`) || !strings.Contains(out, "display: CNY") {
		t.Fatalf("config currency output = %q", out)
	}
	cfg := config.LoadForEdit(config.UserConfigPath())
	if got := cfg.DesktopCurrency(); got != "CNY" {
		t.Fatalf("saved currency = %q, want CNY", got)
	}
	if got := cfg.DisplayCurrencyPref(); got != "CNY" {
		t.Fatalf("display pref = %q, want CNY", got)
	}
}

func TestConfigCurrencyAutoRemainsUnresolved(t *testing.T) {
	isolateCLIConfigHome(t)
	i18n.DetectLanguage("zh-TW")
	t.Cleanup(func() { i18n.DetectLanguage("en") })

	out := captureStdout(t, func() {
		if rc := configCurrencyCommand([]string{"auto"}); rc != 0 {
			t.Fatalf("config currency auto rc = %d, want 0", rc)
		}
	})
	if !strings.Contains(out, `currency = "auto"`) || !strings.Contains(out, "display: ,") {
		t.Fatalf("config currency auto output = %q", out)
	}
	cfg := config.LoadForEdit(config.UserConfigPath())
	if got := cfg.DesktopCurrency(); got != "" {
		t.Fatalf("auto should clear saved currency, got %q", got)
	}
}

func TestConfigCurrencyRejectsProjectScope(t *testing.T) {
	isolateCLIConfigHome(t)
	errOut := captureStderr(t, func() {
		if rc := Run([]string{"config", "currency", "--local", "USD"}, "test-version"); rc != 2 {
			t.Fatalf("config currency --local rc = %d, want 2", rc)
		}
	})
	if !strings.Contains(errOut, "user-level only") {
		t.Fatalf("config currency --local stderr = %q", errOut)
	}
	if _, err := os.Stat("reasonix.toml"); !os.IsNotExist(err) {
		t.Fatalf("config currency --local wrote project config, stat err=%v", err)
	}
}
