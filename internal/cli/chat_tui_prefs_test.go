package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/config"
	"reasonix/internal/contracts"
	"reasonix/internal/control"
	"reasonix/internal/i18n"
)

func TestEffortCommandWritesCurrentDeepSeekProvider(t *testing.T) {
	isolateUserConfig(t)

	m := newTestChatTUI()
	m.ctrl = control.New(control.Options{Label: "deepseek-flash"})
	m.modelRef = "deepseek-flash/deepseek-v4-flash"
	m.buildController = func(_ controllerBuildSpec, _ []contracts.Message, _ string, _ control.SessionAPI) (*control.Controller, error) {
		return control.New(control.Options{Label: "deepseek-flash"}), nil
	}

	cmd := m.runEffortCommand("/effort max")
	if cmd == nil {
		t.Fatal("/effort max should return a rebuild command")
	}

	configPath := config.UserConfigPath()
	body, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read saved config: %v", err)
	}
	if !strings.Contains(string(body), `effort      = "max"`) {
		t.Fatalf("saved config missing effort=max:\n%s", body)
	}
}

func TestEffortCommandRejectsUnsupportedProvider(t *testing.T) {
	isolateUserConfig(t)

	m := newTestChatTUI()
	m.ctrl = control.New(control.Options{Label: "mimo-pro"})
	m.modelRef = "mimo-pro/mimo-v2.5-pro"
	m.buildController = func(_ controllerBuildSpec, _ []contracts.Message, _ string, _ control.SessionAPI) (*control.Controller, error) {
		return control.New(control.Options{Label: "mimo-pro"}), nil
	}

	if cmd := m.runEffortCommand("/effort max"); cmd != nil {
		t.Fatal("unsupported provider should not rebuild")
	}
	if _, err := os.Stat(config.UserConfigPath()); !os.IsNotExist(err) {
		t.Fatalf("unsupported provider should not write config, stat err=%v", err)
	}
}

func TestEffortCommandAutoClearsProviderEffort(t *testing.T) {
	isolateUserConfig(t)

	m := newTestChatTUI()
	m.ctrl = control.New(control.Options{Label: "deepseek-flash"})
	m.modelRef = "deepseek-flash/deepseek-v4-flash"
	m.buildController = func(_ controllerBuildSpec, _ []contracts.Message, _ string, _ control.SessionAPI) (*control.Controller, error) {
		return control.New(control.Options{Label: "deepseek-flash"}), nil
	}

	cmd := m.runEffortCommand("/effort max")
	if cmd == nil {
		t.Fatal("/effort max should return a rebuild command")
	}
	next, _ := m.Update(cmd())
	m = next.(chatTUI)
	if cmd := m.runEffortCommand("/effort auto"); cmd == nil {
		t.Fatal("/effort auto should return a rebuild command")
	}
	body, err := os.ReadFile(config.UserConfigPath())
	if err != nil {
		t.Fatalf("read saved config: %v", err)
	}
	section := providerSection(string(body), "deepseek-flash")
	if strings.Contains(section, `effort      = "`) {
		t.Fatalf("auto should clear saved deepseek-flash effort:\n%s", section)
	}
}

func TestReasoningLanguageCommandPersistsAndUpdatesController(t *testing.T) {
	isolateUserConfig(t)

	ctrl := control.New(control.Options{ReasoningLanguage: "auto"})
	m := newTestChatTUI()
	m.ctrl = ctrl

	m.runReasoningLanguageCommand("/reasoning-language zh")

	body, err := os.ReadFile(config.UserConfigPath())
	if err != nil {
		t.Fatalf("read saved config: %v", err)
	}
	if !strings.Contains(string(body), `reasoning_language = "zh"`) {
		t.Fatalf("saved config missing reasoning_language=zh:\n%s", body)
	}
	composed := ctrl.Compose("hello")
	if !strings.HasPrefix(composed, "<reasoning-language>") || !strings.Contains(composed, "简体中文") {
		t.Fatalf("/reasoning-language zh should affect current controller, got %q", composed)
	}
}

func TestReasoningLanguageCommandWritesUserConfigNotProjectConfig(t *testing.T) {
	isolateUserConfig(t)
	projectPath := filepath.Join(mustGetwd(t), "reasonix.toml")
	if err := os.WriteFile(projectPath, []byte("[agent]\nreasoning_language = \"en\"\n"), 0o644); err != nil {
		t.Fatalf("write project config: %v", err)
	}

	m := newTestChatTUI()
	m.ctrl = control.New(control.Options{ReasoningLanguage: "en"})
	m.runReasoningLanguageCommand("/reasoning-language zh")

	userBody, err := os.ReadFile(config.UserConfigPath())
	if err != nil {
		t.Fatalf("read user config: %v", err)
	}
	if !strings.Contains(string(userBody), `reasoning_language = "zh"`) {
		t.Fatalf("user config missing reasoning_language=zh:\n%s", userBody)
	}
	projectBody, err := os.ReadFile(projectPath)
	if err != nil {
		t.Fatalf("read project config: %v", err)
	}
	if string(projectBody) != "[agent]\nreasoning_language = \"en\"\n" {
		t.Fatalf("/reasoning-language should not rewrite project config:\n%s", projectBody)
	}
}

func TestLanguageCommandSwitchesImmediatelyAndPersists(t *testing.T) {
	isolateUserConfig(t)
	i18n.DetectLanguage("en")
	t.Cleanup(func() { i18n.DetectLanguage("en") })

	m := newTestChatTUI()
	m.runLanguageSubcommand("/language zh")

	if i18n.M.ChatStatusIdle != "就绪" {
		t.Fatalf("/language zh did not switch active catalogue, idle=%q", i18n.M.ChatStatusIdle)
	}
	if got := m.input.Placeholder; got != "" {
		t.Fatalf("/language zh introduced an idle composer placeholder: %q", got)
	}
	body, err := os.ReadFile(config.UserConfigPath())
	if err != nil {
		t.Fatalf("read saved config: %v", err)
	}
	if !strings.Contains(string(body), `language      = "zh"`) {
		t.Fatalf("saved config missing language=zh:\n%s", body)
	}
}

func TestLanguageCommandRefreshesCurrentController(t *testing.T) {
	isolateUserConfig(t)
	i18n.DetectLanguage("en")
	t.Cleanup(func() { i18n.DetectLanguage("en") })

	oldCtrl := control.New(control.Options{Label: "deepseek-flash"})
	t.Cleanup(oldCtrl.Close)
	m := newTestChatTUI()
	m.ctrl = oldCtrl
	m.modelRef = "deepseek-flash/deepseek-v4-flash"
	var gotSpec controllerBuildSpec
	m.buildController = func(spec controllerBuildSpec, _ []contracts.Message, _ string, _ control.SessionAPI) (*control.Controller, error) {
		gotSpec = spec
		return control.New(control.Options{Label: "deepseek-flash"}), nil
	}

	cmd := m.runSlashCommand("/language zh")
	if cmd == nil {
		t.Fatal("/language should queue a controller refresh")
	}
	next, _ := m.Update(cmd())
	m = next.(chatTUI)
	t.Cleanup(m.ctrl.Close)
	if m.ctrl == oldCtrl {
		t.Fatal("/language kept the stale controller after a successful refresh")
	}
	if gotSpec.ModelRef != m.modelRef {
		t.Fatalf("language refresh spec = %+v", gotSpec)
	}
}

func TestCurrencyCommandPersistsAndRefreshesCurrentController(t *testing.T) {
	isolateUserConfig(t)
	i18n.DetectLanguage("en")
	t.Cleanup(func() { i18n.DetectLanguage("en") })

	oldCtrl := control.New(control.Options{Label: "deepseek-flash"})
	t.Cleanup(oldCtrl.Close)
	m := newTestChatTUI()
	m.ctrl = oldCtrl
	m.modelRef = "deepseek-flash/deepseek-v4-flash"
	var gotSpec controllerBuildSpec
	m.buildController = func(spec controllerBuildSpec, _ []contracts.Message, _ string, _ control.SessionAPI) (*control.Controller, error) {
		gotSpec = spec
		return control.New(control.Options{Label: "deepseek-flash"}), nil
	}

	cmd := m.runSlashCommand("/currency CNY")
	if cmd == nil {
		t.Fatal("/currency should queue a controller refresh")
	}
	cfg := config.LoadForEdit(config.UserConfigPath())
	if got := cfg.DesktopCurrency(); got != "CNY" {
		t.Fatalf("saved currency = %q, want CNY", got)
	}
	next, _ := m.Update(cmd())
	m = next.(chatTUI)
	t.Cleanup(m.ctrl.Close)
	if m.ctrl == oldCtrl {
		t.Fatal("/currency kept the stale controller after a successful refresh")
	}
	if gotSpec.ModelRef != m.modelRef {
		t.Fatalf("currency refresh spec = %+v", gotSpec)
	}
}

func TestCurrencyRefreshFailureKeepsCurrentController(t *testing.T) {
	isolateUserConfig(t)
	oldCtrl := control.New(control.Options{Label: "deepseek-flash"})
	t.Cleanup(oldCtrl.Close)
	m := newTestChatTUI()
	m.ctrl = oldCtrl
	m.modelRef = "deepseek-flash/deepseek-v4-flash"
	m.buildController = func(controllerBuildSpec, []contracts.Message, string, control.SessionAPI) (*control.Controller, error) {
		return nil, errors.New("build failed")
	}

	cmd := m.runCurrencySubcommand("/currency CNY")
	if cmd == nil {
		t.Fatal("/currency should queue a controller refresh")
	}
	next, _ := m.Update(cmd())
	m = next.(chatTUI)
	if m.ctrl != oldCtrl {
		t.Fatal("failed currency refresh replaced the usable controller")
	}
	if m.modelSwitchPending || m.pendingModelSwitch != nil {
		t.Fatal("failed currency refresh left the runtime switch pending")
	}
	if got := config.LoadForEdit(config.UserConfigPath()).DesktopCurrency(); got != "CNY" {
		t.Fatalf("failed refresh should retain the persisted preference, got %q", got)
	}
}

func TestLanguageCommandAutoClearsPinnedLanguage(t *testing.T) {
	isolateUserConfig(t)
	i18n.DetectLanguage("en")
	t.Cleanup(func() { i18n.DetectLanguage("en") })

	m := newTestChatTUI()
	m.runLanguageSubcommand("/language zh")
	m.runLanguageSubcommand("/language auto")

	cfg := config.LoadForEdit(config.UserConfigPath())
	if cfg.Language != "" {
		t.Fatalf("auto should clear saved language override, got %q", cfg.Language)
	}
}

func TestLanguageCommandAutoClearsLowerPriorityUserOverride(t *testing.T) {
	isolateUserConfig(t)
	t.Setenv("REASONIX_LANG", "")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "")
	i18n.DetectLanguage("en")
	t.Cleanup(func() { i18n.DetectLanguage("en") })

	userPath := config.UserConfigPath()
	userCfg := config.LoadForEdit(userPath)
	if err := userCfg.SetLanguage("zh"); err != nil {
		t.Fatalf("set user language: %v", err)
	}
	if err := userCfg.SaveTo(userPath); err != nil {
		t.Fatalf("save user config: %v", err)
	}
	projectCfg := config.Default()
	if err := projectCfg.SaveTo("reasonix.toml"); err != nil {
		t.Fatalf("save project config: %v", err)
	}

	m := newTestChatTUI()
	m.runLanguageSubcommand("/language auto")

	userCfg = config.LoadForEdit(userPath)
	if userCfg.Language != "" {
		t.Fatalf("/language auto should clear lower-priority user override, got %q", userCfg.Language)
	}
	loaded, err := config.Load()
	if err != nil {
		t.Fatalf("load merged config: %v", err)
	}
	if loaded.Language != "" {
		t.Fatalf("merged config should be auto-detect after clearing overrides, got %q", loaded.Language)
	}
}
