package main

// settings_app_deepseek_test.go — settings_app 测试·DeepSeek 升级与模型覆盖卷（tl2665 纯移动拆分，源 settings_app_test.go）。
// DeepSeek 接入升级保真/运行时并发面、模型覆盖 max tokens、协议升级来源与官方模板定价。
// 测试体逐字节搬运零变更。

import (
	"context"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/settingsview"
	"strings"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/provider/openai"
)

func TestUpgradeDeepSeekProviderAccessPreservesCustomizedFields(t *testing.T) {
	isolateDesktopUserDirs(t)
	path := config.UserConfigPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	raw := `default_model = "deepseek-flash/deepseek-v4-flash"

[desktop]
provider_access = ["deepseek"]

[[providers]]
name = "deepseek-flash"
kind = "openai"
base_url = "https://api.deepseek.com"
model = "deepseek-v4-flash"
api_key_env = "DEEPSEEK_API_KEY"
vision = true
chat_url = "https://api.deepseek.com/anthropic/v1/messages"
models_url = "https://api.deepseek.com/models"
headers = { X-Trace = "keep" }
extra_body = { route = "keep" }
auth_header = true
thinking = "enabled"
web_search = true
no_proxy = true
cache_ttl_minutes = 17
context_window = 900000
max_output_tokens = 111111
supported_efforts = ["disabled", "low", "high"]
default_effort = "low"
price = { cache_hit = 0.1, input = 1.25, output = 2.25, currency = "T" }
future_capability = "keep"

[[providers]]
name = "deepseek-pro"
kind = "openai"
base_url = "https://api.deepseek.com"
model = "deepseek-v4-pro"
api_key_env = "DEEPSEEK_API_KEY"
chat_url = "https://api.deepseek.com/anthropic/v1/messages"
models_url = "https://api.deepseek.com/models"
headers = { X-Trace = "keep" }
extra_body = { route = "keep" }
auth_header = true
thinking = "enabled"
web_search = true
no_proxy = true
cache_ttl_minutes = 17
context_window = 800000
max_output_tokens = 222222
reasoning_protocol = "none"
supported_efforts = ["disabled", "high", "max"]
default_effort = "max"
price = { cache_hit = 0.2, input = 3.75, output = 6.75, currency = "T" }
`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := NewApp().UpgradeDeepSeekProviderAccess("deepseek"); err != nil {
		t.Fatalf("UpgradeDeepSeekProviderAccess: %v", err)
	}
	updated, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(updated)
	if strings.Count(text, `kind = "anthropic"`) != 2 ||
		strings.Count(text, `base_url = "https://api.deepseek.com/anthropic"`) != 2 {
		t.Fatalf("provider family was not upgraded:\n%s", text)
	}
	for _, preserved := range []string{`vision = true`, `headers = { X-Trace = "keep" }`, `extra_body = { route = "keep" }`, `future_capability = "keep"`, `reasoning_protocol = "none"`} {
		if !strings.Contains(text, preserved) {
			t.Errorf("upgrade dropped %q:\n%s", preserved, text)
		}
	}

	cfg, err := config.LoadForRootReadOnly(t.TempDir())
	if err != nil {
		t.Fatalf("load upgraded config: %v", err)
	}
	if got := cfg.Desktop.ProviderAccess; len(got) != 1 || got[0] != "deepseek" {
		t.Fatalf("provider_access = %v, want one canonical DeepSeek entry", got)
	}
	canonical, ok := cfg.Provider("deepseek")
	if !ok {
		t.Fatal("effective canonical DeepSeek provider missing after upgrade")
	}
	if canonical.ChatURL != "https://api.deepseek.com/anthropic/v1/messages" ||
		canonical.ModelsURL != "https://api.deepseek.com/models" ||
		canonical.Headers["X-Trace"] != "keep" || canonical.ExtraBody["route"] != "keep" ||
		!canonical.AuthHeader || !canonical.NoProxy || canonical.CacheTTLMinutes != 17 {
		t.Fatalf("canonical transport fields were not preserved: %+v", canonical)
	}
	flash, ok := cfg.ResolveModel("deepseek/deepseek-v4-flash")
	if !ok {
		t.Fatal("canonical DeepSeek Flash model did not resolve")
	}
	if flash.ContextWindow != 900000 || flash.MaxOutputTokens != 111111 || flash.DefaultEffort != "low" ||
		flash.Price == nil || flash.Price.Output != 2.25 {
		t.Fatalf("Flash model fields were not preserved: %+v", flash)
	}
	// Task 63: official Flash is image-capable through the vendor table (it
	// routes to V4.1 Flash), so the preserved override is neither needed nor
	// able to change the answer; the assertion below still proves it survived.
	if !config.EffectiveVision(flash) {
		t.Fatal("official DeepSeek Flash must accept images through the vendor capability table")
	}
	flashOverride := canonical.ModelOverrides["deepseek-v4-flash"]
	if flashOverride.Vision == nil || !*flashOverride.Vision {
		t.Fatalf("Flash vision metadata was dropped instead of being safely ignored: %+v", flashOverride)
	}
	pro, ok := cfg.ResolveModel("deepseek/deepseek-v4-pro")
	if !ok {
		t.Fatal("canonical DeepSeek Pro model did not resolve")
	}
	if pro.ContextWindow != 800000 || pro.MaxOutputTokens != 222222 || pro.ReasoningProtocol != "none" ||
		pro.DefaultEffort != "max" || pro.Price == nil || pro.Price.Output != 6.75 {
		t.Fatalf("Pro model fields were not preserved: %+v", pro)
	}
}

func TestUpgradeDeepSeekProviderAccessDoesNotWaitForRuntimeRebuild(t *testing.T) {
	isolateDesktopUserDirs(t)
	path := config.UserConfigPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	raw := `[[providers]]
name = "deepseek-flash"
kind = "openai"
base_url = "https://api.deepseek.com"
model = "deepseek-v4-flash"
api_key_env = "DEEPSEEK_API_KEY"
`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	app := NewApp()
	app.runtimeRebuildMu.Lock()
	rebuildLocked := true
	defer func() {
		if rebuildLocked {
			app.runtimeRebuildMu.Unlock()
		}
	}()
	done := make(chan error, 1)
	go func() {
		_, err := app.UpgradeDeepSeekProviderAccess("deepseek")
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("UpgradeDeepSeekProviderAccess: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("protocol save waited for the runtime mutation lock")
	}
	app.runtimeRebuildMu.Unlock()
	rebuildLocked = false
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(after), `kind = "anthropic"`) {
		t.Fatalf("protocol was not upgraded after acquiring the runtime mutation lock:\n%s", after)
	}
}

func TestUpgradeDeepSeekProviderAccessPreservesEveryVisibleRuntime(t *testing.T) {
	isolateDesktopUserDirs(t)
	setDesktopTestCredential(t, "DEEPSEEK_API_KEY", "sk-test")
	path := config.UserConfigPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	raw := `default_model = "deepseek-flash/deepseek-v4-flash"

[desktop]
provider_access = ["deepseek"]

[[providers]]
name = "deepseek-flash"
kind = "openai"
base_url = "https://api.deepseek.com"
model = "deepseek-v4-flash"
api_key_env = "DEEPSEEK_API_KEY"
`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	workspace := t.TempDir()
	sessionDir := config.SessionDir()
	if err := os.MkdirAll(sessionDir, 0o700); err != nil {
		t.Fatal(err)
	}
	newOldController := func(id string) *blockingSnapshotCtrl {
		session := agent.NewSession("old system prompt")
		session.Add(provider.Message{Role: provider.RoleUser, Content: "history " + id})
		exec := agent.New(nil, nil, session, agent.Options{}, event.Discard)
		ctrl := control.New(control.Options{
			Executor: exec, SessionDir: sessionDir,
			SessionPath: filepath.Join(sessionDir, id+".jsonl"), Label: id, Sink: event.Discard,
		})
		wrapped := newBlockingSnapshotCtrl(ctrl)
		close(wrapped.releaseSnapshot)
		return wrapped
	}
	oldA := newOldController("tab-a")
	oldB := newOldController("tab-b")
	app := NewApp()
	app.ctx = context.Background()
	app.readyHook = func() {}
	tabA := &WorkspaceTab{
		ID: "tab-a", Scope: "global", WorkspaceRoot: workspace, Ready: true,
		Ctrl: oldA, Model: "deepseek/deepseek-v4-flash", Sink: newTabSink("tab-a", app, nil),
		DisabledMCP: map[string]ServerView{},
	}
	tabB := &WorkspaceTab{
		ID: "tab-b", Scope: "global", WorkspaceRoot: workspace, Ready: true,
		Ctrl: oldB, Model: "deepseek/deepseek-v4-flash", Sink: newTabSink("tab-b", app, nil),
		DisabledMCP: map[string]ServerView{},
	}
	app.tabs = map[string]*WorkspaceTab{tabA.ID: tabA, tabB.ID: tabB}
	app.tabOrder = []string{tabA.ID, tabB.ID}
	app.activeTabID = tabA.ID
	t.Cleanup(func() {
		for _, tab := range []*WorkspaceTab{tabA, tabB} {
			if tab.Ctrl != nil {
				tab.Ctrl.Close()
			}
			tab.ReleaseSessionLease()
		}
	})

	if _, err := app.UpgradeDeepSeekProviderAccess("deepseek"); err != nil {
		t.Fatalf("UpgradeDeepSeekProviderAccess: %v", err)
	}
	if tabA.Ctrl != oldA || tabB.Ctrl != oldB {
		t.Fatal("saving protocol replaced a visible runtime")
	}
	if oldA.closeCount.Load() != 0 || oldB.closeCount.Load() != 0 {
		t.Fatal("saving protocol closed an existing controller")
	}
	for _, tab := range []*WorkspaceTab{tabA, tabB} {
		history := tab.Ctrl.History()
		if len(history) < 2 || !strings.HasPrefix(history[1].Content, "history ") {
			t.Fatalf("rebuilt tab %q lost history: %+v", tab.ID, history)
		}
	}
}

func TestUpgradeDeepSeekProviderAccessSavesIndependentlyOfWorkspaceBuild(t *testing.T) {
	isolateDesktopUserDirs(t)
	setDesktopTestCredential(t, "DEEPSEEK_API_KEY", "sk-test")
	path := config.UserConfigPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	// The explicit Settings action runs after the one-time startup migration.
	// The running app has completed the startup migration before a manual switch.
	raw := `config_version = 9
default_model = "deepseek-flash/deepseek-v4-flash"

[desktop]
provider_access = ["deepseek"]

[[providers]]
name = "deepseek-flash"
kind = "openai"
base_url = "https://api.deepseek.com"
model = "deepseek-v4-flash"
api_key_env = "DEEPSEEK_API_KEY"
`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	brokenRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(brokenRoot, "reasonix.toml"), []byte(`[agent]
system_prompt_file = "/outside-workspace/system.md"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	workingRoot := t.TempDir()
	sessionDir := config.SessionDir()
	if err := os.MkdirAll(sessionDir, 0o700); err != nil {
		t.Fatal(err)
	}
	newOldController := func(id string) *blockingSnapshotCtrl {
		session := agent.NewSession("old system prompt")
		session.Add(provider.Message{Role: provider.RoleUser, Content: "history " + id})
		exec := agent.New(nil, nil, session, agent.Options{}, event.Discard)
		ctrl := control.New(control.Options{
			Executor: exec, SessionDir: sessionDir,
			SessionPath: filepath.Join(sessionDir, id+".jsonl"), Label: id, Sink: event.Discard,
		})
		wrapped := newBlockingSnapshotCtrl(ctrl)
		close(wrapped.releaseSnapshot)
		return wrapped
	}
	oldBroken := newOldController("upgrade-broken")
	oldWorking := newOldController("upgrade-working")
	app := NewApp()
	app.ctx = context.Background()
	app.readyHook = func() {}
	broken := &WorkspaceTab{
		ID: "a-broken", Scope: "project", WorkspaceRoot: brokenRoot, Ready: true,
		Ctrl: oldBroken, Model: "deepseek/deepseek-v4-flash", Sink: newTabSink("a-broken", app, nil),
		DisabledMCP: map[string]ServerView{},
	}
	working := &WorkspaceTab{
		ID: "b-working", Scope: "project", WorkspaceRoot: workingRoot, Ready: true,
		Ctrl: oldWorking, Model: "deepseek/deepseek-v4-flash", Sink: newTabSink("b-working", app, nil),
		DisabledMCP: map[string]ServerView{},
	}
	app.tabs = map[string]*WorkspaceTab{broken.ID: broken, working.ID: working}
	app.tabOrder = []string{broken.ID, working.ID}
	app.activeTabID = broken.ID
	t.Cleanup(func() {
		for _, tab := range []*WorkspaceTab{broken, working} {
			if tab.Ctrl != nil {
				tab.Ctrl.Close()
			}
			tab.ReleaseSessionLease()
		}
	})

	warning, err := app.UpgradeDeepSeekProviderAccess("deepseek")
	if err != nil {
		t.Fatalf("UpgradeDeepSeekProviderAccess save: %v", err)
	}
	if warning != "" {
		t.Fatalf("UpgradeDeepSeekProviderAccess warning = %q, want no lease warning", warning)
	}
	updated, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !strings.Contains(string(updated), `kind = "anthropic"`) {
		t.Fatalf("protocol was not persisted before the runtime error:\n%s", updated)
	}
	if broken.Ctrl != oldBroken || oldBroken.closeCount.Load() != 0 {
		t.Fatalf("failed tab changed controller: ctrl=%T closes=%d", broken.Ctrl, oldBroken.closeCount.Load())
	}
	if working.Ctrl != oldWorking || oldWorking.closeCount.Load() != 0 {
		t.Fatal("saving protocol replaced the sibling runtime")
	}
}

func TestUpgradeDeepSeekProviderAccessPreservesLeasedTabAndSibling(t *testing.T) {
	isolateDesktopUserDirs(t)
	setDesktopTestCredential(t, "DEEPSEEK_API_KEY", "sk-test")
	path := config.UserConfigPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	raw := `default_model = "deepseek-flash/deepseek-v4-flash"

[desktop]
provider_access = ["deepseek"]

[[providers]]
name = "deepseek-flash"
kind = "openai"
base_url = "https://api.deepseek.com"
model = "deepseek-v4-flash"
api_key_env = "DEEPSEEK_API_KEY"
`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	workspace := t.TempDir()
	sessionDir := config.SessionDir()
	if err := os.MkdirAll(sessionDir, 0o700); err != nil {
		t.Fatal(err)
	}
	leasedPath := filepath.Join(sessionDir, "upgrade-leased.jsonl")
	workingPath := filepath.Join(sessionDir, "upgrade-working.jsonl")
	externalLease, err := agent.TryAcquireSessionLease(leasedPath)
	if err != nil {
		t.Fatalf("TryAcquireSessionLease: %v", err)
	}
	t.Cleanup(externalLease.Release)
	newOldController := func(id, sessionPath string) *blockingSnapshotCtrl {
		session := agent.NewSession("old system prompt")
		session.Add(provider.Message{Role: provider.RoleUser, Content: "history " + id})
		exec := agent.New(nil, nil, session, agent.Options{}, event.Discard)
		ctrl := control.New(control.Options{
			Executor: exec, SessionDir: sessionDir, SessionPath: sessionPath, Label: id, Sink: event.Discard,
		})
		wrapped := newBlockingSnapshotCtrl(ctrl)
		close(wrapped.releaseSnapshot)
		return wrapped
	}
	oldLeased := newOldController("upgrade-leased", leasedPath)
	oldWorking := newOldController("upgrade-working", workingPath)
	app := NewApp()
	app.ctx = context.Background()
	app.readyHook = func() {}
	leased := &WorkspaceTab{
		ID: "a-leased", Scope: "global", WorkspaceRoot: workspace, SessionPath: leasedPath, Ready: true,
		Ctrl: oldLeased, Model: "deepseek/deepseek-v4-flash", Sink: newTabSink("a-leased", app, nil),
		DisabledMCP: map[string]ServerView{},
	}
	working := &WorkspaceTab{
		ID: "b-working", Scope: "global", WorkspaceRoot: workspace, SessionPath: workingPath, Ready: true,
		Ctrl: oldWorking, Model: "deepseek/deepseek-v4-flash", Sink: newTabSink("b-working", app, nil),
		DisabledMCP: map[string]ServerView{},
	}
	app.tabs = map[string]*WorkspaceTab{leased.ID: leased, working.ID: working}
	app.tabOrder = []string{leased.ID, working.ID}
	app.activeTabID = leased.ID
	t.Cleanup(func() {
		for _, tab := range []*WorkspaceTab{leased, working} {
			if tab.Ctrl != nil {
				tab.Ctrl.Close()
			}
			tab.ReleaseSessionLease()
		}
	})

	warning, err := app.UpgradeDeepSeekProviderAccess("deepseek")
	if err != nil {
		t.Fatalf("UpgradeDeepSeekProviderAccess: %v", err)
	}
	if warning != "" {
		t.Fatalf("protocol save acquired runtime lease: %q", warning)
	}
	if app.deferredRebuildPending(leased.ID) {
		t.Fatal("saving protocol scheduled an immediate rebuild")
	}
	if app.deferredRebuildPending(working.ID) {
		t.Fatal("working sibling unexpectedly received a deferred rebuild")
	}
	if leased.Ctrl != oldLeased || oldLeased.closeCount.Load() != 0 {
		t.Fatalf("leased tab changed controller: ctrl=%T closes=%d", leased.Ctrl, oldLeased.closeCount.Load())
	}
	if working.Ctrl != oldWorking || oldWorking.closeCount.Load() != 0 {
		t.Fatal("saving protocol replaced the sibling runtime")
	}
}

func TestUpgradeDeepSeekProviderAccessSavesWithDetachedRuntime(t *testing.T) {
	isolateDesktopUserDirs(t)
	path := config.UserConfigPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	raw := `[[providers]]
name = "deepseek-flash"
kind = "openai"
base_url = "https://api.deepseek.com"
model = "deepseek-v4-flash"
api_key_env = "DEEPSEEK_API_KEY"
`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	app := NewApp()
	detachedCtrl := control.New(control.Options{Label: "detached", Sink: event.Discard})
	app.detachedSessions = map[string]*WorkspaceTab{
		"detached": {ID: "detached", Scope: "global", Ready: true, Ctrl: detachedCtrl},
	}
	t.Cleanup(detachedCtrl.Close)

	_, err := app.UpgradeDeepSeekProviderAccess("deepseek")
	if err != nil || app.detachedSessions["detached"].Ctrl != detachedCtrl {
		t.Fatalf("protocol save must preserve detached runtime: %v", err)
	}
	after, readErr := os.ReadFile(path)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !strings.Contains(string(after), `kind = "anthropic"`) {
		t.Fatalf("protocol was not saved with detached runtime:\n%s", after)
	}
}

func TestProviderModelOverrideViewPreservesMaxOutputTokens(t *testing.T) {
	input := map[string]config.ProviderModelOverride{
		"limited": {ContextWindow: 64_000, MaxOutputTokens: 8_192},
		"omitted": {MaxOutputTokens: -1},
	}
	views := settingsview.ProviderModelOverridesForView(input, []string{"limited", "omitted"})
	if len(views) != 2 || views[0].MaxOutputTokens != 8_192 || views[1].MaxOutputTokens != -1 {
		t.Fatalf("model override views = %+v, want positive and negative output-token semantics preserved", views)
	}
	roundTrip := settingsview.ProviderModelOverridesForSave(views, []string{"limited", "omitted"})
	if got := roundTrip["limited"]; got.ContextWindow != 64_000 || got.MaxOutputTokens != 8_192 {
		t.Fatalf("limited override = %+v, want context and output limits preserved", got)
	}
	if got := roundTrip["omitted"]; got.MaxOutputTokens != -1 {
		t.Fatalf("omitted override = %+v, want negative wire-omission marker preserved", got)
	}
}

// tl1313（20261022 实锤）：设置面输出上限钳制——UI 弹窗校验挡 UI 路径，直改
// 配置/API 路径由 providerModelOverridesForSave 按窗口钳制。钉四条：超窗钳到
// 窗口、-1 不下发标记不钳、窗口未设（0）不钳、正常对不原样保留。
func TestProviderModelOverrideSaveClampsMaxOutputTokensToContextWindow(t *testing.T) {
	input := []ProviderModelOverrideView{
		{Model: "over-window", ContextWindow: 1_048_576, MaxOutputTokens: 4_000_000},
		{Model: "omit-marker", ContextWindow: 32_000, MaxOutputTokens: -1},
		{Model: "no-window", MaxOutputTokens: 500_000},
		{Model: "healthy", ContextWindow: 128_000, MaxOutputTokens: 32_768},
	}
	saved := settingsview.ProviderModelOverridesForSave(input, []string{"over-window", "omit-marker", "no-window", "healthy"})
	if got := saved["over-window"]; got.MaxOutputTokens != 1_048_576 {
		t.Fatalf("over-window output = %d, want clamped to context window 1048576", got.MaxOutputTokens)
	}
	if got := saved["omit-marker"]; got.MaxOutputTokens != -1 {
		t.Fatalf("omit-marker output = %d, want -1 preserved (wire-omission semantics)", got.MaxOutputTokens)
	}
	if got := saved["no-window"]; got.MaxOutputTokens != 500_000 {
		t.Fatalf("no-window output = %d, want 500000 preserved (window unknown, nothing to clamp against)", got.MaxOutputTokens)
	}
	if got := saved["healthy"]; got.MaxOutputTokens != 32_768 {
		t.Fatalf("healthy output = %d, want 32768 preserved", got.MaxOutputTokens)
	}
}

func TestDeepSeekProtocolUpgradeSourceAvailableWithLegacyGlobalAndProjectConfig(t *testing.T) {
	isolateDesktopUserDirs(t)
	legacyPath := config.LegacyUserConfigPath()
	if legacyPath == "" {
		t.Skip("platform has no distinct legacy user-config path")
	}
	if err := os.MkdirAll(filepath.Dir(legacyPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(legacyPath, []byte(`[[providers]]
name = "deepseek-flash"
kind = "openai"
base_url = "https://api.deepseek.com"
model = "deepseek-v4-flash"
api_key_env = "DEEPSEEK_API_KEY"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "reasonix.toml"), []byte("# project config\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !config.CanUpgradeDeepSeekProviderProtocolUserConfig("deepseek") {
		t.Fatal("project config must not hide an available legacy global upgrade source")
	}
}

func TestOfficialMimoAPITemplateRemoved(t *testing.T) {
	if entries, keyEnv, err := settingsview.OfficialProviderTemplate("mimo-api", "en"); err == nil {
		t.Fatalf("settingsview.OfficialProviderTemplate(mimo-api) = entries=%v key=%q nil error, want unknown template", entries, keyEnv)
	}
}

func TestOfficialDeepSeekTemplateUsesRegionalPricing(t *testing.T) {
	// Language no longer selects list-price tables; templates freeze the default
	// USD official rates. Display currency is independent (billing.display_currency).
	for _, language := range []string{"en", "zh"} {
		entries, keyEnv, err := settingsview.OfficialProviderTemplate("deepseek", language)
		if err != nil {
			t.Fatalf("settingsview.OfficialProviderTemplate(%s): %v", language, err)
		}
		if keyEnv != "DEEPSEEK_API_KEY" || len(entries) != 1 {
			t.Fatalf("template = %v/%q, want one DEEPSEEK_API_KEY entry", entries, keyEnv)
		}
		got := entries[0]
		if got.Kind != "openai" || got.BaseURL != "https://api.deepseek.com" || !config.EffectiveIndependentWebSearch(&got) || got.Thinking != "enabled" {
			t.Fatalf("%s DeepSeek template = kind:%q base_url:%q web_search:%t thinking:%q, want Chat Completions with independent web search", language, got.Kind, got.BaseURL, config.EffectiveIndependentWebSearch(&got), got.Thinking)
		}
		if price := got.Prices["deepseek-v4-flash"]; price == nil || price.Currency != "$" || price.Output != 1.2 {
			t.Fatalf("%s deepseek-v4-flash price = %+v, want frozen USD table", language, price)
		}
		if price := got.Prices["deepseek-v4-pro"]; price == nil || price.Currency != "$" || price.Output != 3.96 {
			t.Fatalf("%s deepseek-v4-pro price = %+v, want frozen USD table", language, price)
		}
		if price := got.Prices[openai.OfficialDeepSeekVisionModel]; price == nil || price.Currency != "$" || price.Output != 1.2 {
			t.Fatalf("%s vision SKU price = %+v, want Flash USD table", language, price)
		}
	}
}
