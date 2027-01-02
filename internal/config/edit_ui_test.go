package config

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestSetDefaultModel(t *testing.T) {
	c := Default()
	if err := c.SetDefaultModel("deepseek-pro"); err != nil {
		t.Fatalf("set valid default: %v", err)
	}
	if c.DefaultModel != "deepseek-pro" {
		t.Errorf("default = %q, want deepseek-pro", c.DefaultModel)
	}
	if err := c.SetDefaultModel("nope"); err == nil {
		t.Error("expected error for unknown provider")
	}
	// "provider/model" form is also accepted: the /model picker stores the
	// full ref so a user can land on a non-default model under the same
	// provider across restarts.
	if err := c.SetDefaultModel("deepseek-pro/deepseek-v4-pro"); err != nil {
		t.Fatalf("set provider/model default: %v", err)
	}
	if c.DefaultModel != "deepseek-pro/deepseek-v4-pro" {
		t.Errorf("default = %q, want deepseek-pro/deepseek-v4-pro", c.DefaultModel)
	}
	if err := c.SetDefaultModel("deepseek-pro/missing"); err == nil {
		t.Error("expected error for unknown model under known provider")
	}
	if err := c.SetDefaultModel(""); err == nil {
		t.Error("expected error for empty name")
	}
}

func TestUIThemeNormalizes(t *testing.T) {
	c := Default()
	for _, tt := range []struct {
		in   string
		want string
	}{
		{"", "auto"},
		{"AUTO", "auto"},
		{"dark", "dark"},
		{" light ", "light"},
		{"unknown", "auto"},
	} {
		c.UI.Theme = tt.in
		if got := c.UITheme(); got != tt.want {
			t.Errorf("UITheme(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestUIThemeStyleNormalizes(t *testing.T) {
	c := Default()
	for _, tt := range []struct {
		in   string
		want string
	}{
		{"", ""},
		{"AURORA", "aurora"},
		{" nocturne ", "nocturne"},
		{" glacier ", "glacier"},
		{"unknown", ""},
	} {
		c.UI.ThemeStyle = tt.in
		if got := c.UIThemeStyle(); got != tt.want {
			t.Errorf("UIThemeStyle(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestUICursorShapeNormalizes(t *testing.T) {
	c := Default()
	for _, tt := range []struct {
		in   string
		want string
	}{
		{"", "bar"},
		{"UNDERLINE", "underline"},
		{" block ", "block"},
		{"bar", "bar"},
		{"unknown", "bar"},
	} {
		c.UI.CursorShape = tt.in
		if got := c.UICursorShape(); got != tt.want {
			t.Errorf("UICursorShape(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestUICloseBehaviorNormalizes(t *testing.T) {
	c := Default()
	for _, tt := range []struct {
		in   string
		want string
	}{
		{"", "background"},
		{"QUIT", "quit"},
		{"exit", "quit"},
		{" background ", "background"},
		{"hide", "background"},
		{"unknown", "background"},
	} {
		c.UI.CloseBehavior = tt.in
		if got := c.UICloseBehavior(); got != tt.want {
			t.Errorf("UICloseBehavior(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestDesktopPreferencesAreSeparateFromCLI(t *testing.T) {
	c := Default()
	c.Language = "zh"
	c.UI.Theme = "light"
	c.UI.ThemeStyle = "glacier"

	if err := c.SetDesktopLanguage("en"); err != nil {
		t.Fatalf("SetDesktopLanguage: %v", err)
	}
	if err := c.SetDesktopAppearance("dark", "graphite"); err != nil {
		t.Fatalf("SetDesktopAppearance: %v", err)
	}
	if err := c.SetDesktopTerminalTheme("light"); err != nil {
		t.Fatalf("SetDesktopTerminalTheme: %v", err)
	}
	if err := c.SetDesktopLayoutStyle("workbench"); err != nil {
		t.Fatalf("SetDesktopLayoutStyle: %v", err)
	}
	if err := c.SetDesktopStatusBarStyle("text"); err != nil {
		t.Fatalf("SetDesktopStatusBarStyle: %v", err)
	}
	if err := c.SetDesktopStatusBarItems([]string{"model", "balance", "cache"}); err != nil {
		t.Fatalf("SetDesktopStatusBarItems: %v", err)
	}

	if c.Language != "zh" {
		t.Fatalf("CLI language changed to %q", c.Language)
	}
	if got := c.UITheme(); got != "light" {
		t.Fatalf("CLI theme = %q, want light", got)
	}
	if got := c.UIThemeStyle(); got != "glacier" {
		t.Fatalf("CLI theme style = %q, want glacier", got)
	}
	if got := c.DesktopLanguage(); got != "en" {
		t.Fatalf("desktop language = %q, want en", got)
	}
	if got := c.DesktopTheme(); got != "dark" {
		t.Fatalf("desktop theme = %q, want dark", got)
	}
	if got := c.DesktopThemeStyle(); got != "graphite" {
		t.Fatalf("desktop theme style = %q, want graphite", got)
	}
	if got := c.DesktopTerminalTheme(); got != "light" {
		t.Fatalf("desktop terminal theme = %q, want light", got)
	}
	if got := c.DesktopLayoutStyle(); got != "workbench" {
		t.Fatalf("desktop layout style = %q, want workbench", got)
	}
	if got := c.DesktopStatusBarStyle(); got != "text" {
		t.Fatalf("desktop status bar style = %q, want text", got)
	}
	if got, want := c.DesktopStatusBarItems(), []string{"model", "balance", "cache"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("desktop status bar items = %v, want %v", got, want)
	}
}

func TestSetDesktopTerminalThemeValidatesPreference(t *testing.T) {
	c := Default()
	for _, theme := range []string{"auto", "dark", "light"} {
		if err := c.SetDesktopTerminalTheme(theme); err != nil {
			t.Fatalf("SetDesktopTerminalTheme(%q): %v", theme, err)
		}
		if got := c.DesktopTerminalTheme(); got != theme {
			t.Fatalf("DesktopTerminalTheme() = %q, want %q", got, theme)
		}
	}
	if err := c.SetDesktopTerminalTheme("sepia"); err == nil {
		t.Fatal("SetDesktopTerminalTheme(sepia) succeeded, want validation error")
	}
}

func TestDesktopCurrencyNormalizesAndRefreshesOfficialPricing(t *testing.T) {
	c := Default()
	c.Desktop.Language = "zh"
	flash, _ := c.Provider("deepseek-flash")
	// Capture frozen list price before display switches.
	wantOutput := flash.Price.Output
	wantCurrency := flash.Price.Currency
	if err := c.SetDesktopCurrency("usd"); err != nil {
		t.Fatalf("SetDesktopCurrency USD: %v", err)
	}
	if got := c.DesktopCurrency(); got != "USD" {
		t.Fatalf("desktop currency = %q, want USD", got)
	}
	if got := c.DisplayCurrencyPref(); got != "USD" {
		t.Fatalf("display currency pref = %q, want USD", got)
	}
	// Display currency must not rewrite frozen provider list prices.
	if flash.Price == nil || flash.Price.Output != wantOutput || flash.Price.Currency != wantCurrency {
		t.Fatalf("list price mutated by display switch: %+v", flash.Price)
	}
	if err := c.SetDesktopCurrency("auto"); err != nil {
		t.Fatalf("SetDesktopCurrency auto: %v", err)
	}
	if got := c.DesktopCurrency(); got != "" {
		t.Fatalf("auto desktop currency = %q, want empty", got)
	}
	if flash.Price == nil || flash.Price.Output != wantOutput || flash.Price.Currency != wantCurrency {
		t.Fatalf("list price mutated after auto: %+v", flash.Price)
	}
	if err := c.SetDesktopCurrency("EUR"); err == nil {
		t.Fatal("SetDesktopCurrency accepted unsupported EUR")
	}
}

func TestDesktopLayoutStyleNormalizes(t *testing.T) {
	if got := Default().DesktopLayoutStyle(); got != "workbench" {
		t.Fatalf("default desktop layout style = %q, want workbench", got)
	}
	for _, tt := range []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "workbench", false},
		{"classic", "classic", false},
		{" workbench ", "workbench", false},
		{"workspace", "workbench", false},
		// tl1450: the creation layout is retired — the setter refuses it, the
		// untouched zero value reads back as the workbench default.
		{"creation", "workbench", true},
		{" Creation ", "workbench", true},
		{"later", "workbench", true},
	} {
		c := Default()
		if err := c.SetDesktopLayoutStyle(tt.in); (err != nil) != tt.wantErr {
			t.Fatalf("SetDesktopLayoutStyle(%q) err = %v, wantErr %v", tt.in, err, tt.wantErr)
		}
		if got := c.DesktopLayoutStyle(); got != tt.want {
			t.Fatalf("DesktopLayoutStyle(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}

	c := Default()
	c.Desktop.ThemeStyle = "workbench"
	if got := c.DesktopLayoutStyle(); got != "workbench" {
		t.Fatalf("legacy desktop theme_style=workbench layout = %q, want workbench", got)
	}
	if got := c.DesktopThemeStyle(); got != "" {
		t.Fatalf("legacy desktop theme_style=workbench theme style = %q, want empty", got)
	}
}

func TestDesktopConversationWidthNormalizes(t *testing.T) {
	if got := Default().DesktopConversationWidth(); got != "standard" {
		t.Fatalf("default desktop conversation width = %q, want standard", got)
	}

	for _, tt := range []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "standard", false},
		{"standard", "standard", false},
		{" FULL ", "full", false},
		{"wide", "standard", true},
	} {
		c := Default()
		if err := c.SetDesktopConversationWidth(tt.in); (err != nil) != tt.wantErr {
			t.Fatalf("SetDesktopConversationWidth(%q) err = %v, wantErr %v", tt.in, err, tt.wantErr)
		}
		if got := c.DesktopConversationWidth(); got != tt.want {
			t.Fatalf("DesktopConversationWidth(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}

	c := Default()
	c.Desktop.ConversationWidth = " FULL "
	if got := c.DesktopConversationWidth(); got != "full" {
		t.Fatalf("manually edited conversation width = %q, want full", got)
	}
}

func TestDesktopExternalOpenerValidation(t *testing.T) {
	c := Default()
	if got := c.DesktopExternalOpener(); got != "" {
		t.Fatalf("default external opener = %q, want empty platform fallback", got)
	}
	if err := c.SetDesktopExternalOpener(" Cursor "); err != nil {
		t.Fatalf("SetDesktopExternalOpener: %v", err)
	}
	if got := c.DesktopExternalOpener(); got != "cursor" {
		t.Fatalf("DesktopExternalOpener = %q, want cursor", got)
	}
	for _, invalid := range []string{"../../bin/sh", "vscode;open", "app id"} {
		if err := c.SetDesktopExternalOpener(invalid); err == nil {
			t.Fatalf("SetDesktopExternalOpener(%q) unexpectedly succeeded", invalid)
		}
	}
	if err := c.SetDesktopExternalOpener(""); err != nil || c.DesktopExternalOpener() != "" {
		t.Fatalf("clearing external opener = (%q, %v), want empty", c.DesktopExternalOpener(), err)
	}
}

func TestDesktopStatusBarStyleNormalizes(t *testing.T) {
	if got := Default().DesktopStatusBarStyle(); got != "text" {
		t.Fatalf("default desktop status bar style = %q, want text", got)
	}
	for _, tt := range []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "text", false},
		{"icon", "icon", false},
		{"icons", "icon", false},
		{"text", "text", false},
		{"labels", "text", false},
		{"later", "text", true},
	} {
		c := Default()
		if err := c.SetDesktopStatusBarStyle(tt.in); (err != nil) != tt.wantErr {
			t.Fatalf("SetDesktopStatusBarStyle(%q) err = %v, wantErr %v", tt.in, err, tt.wantErr)
		}
		if got := c.DesktopStatusBarStyle(); got != tt.want {
			t.Fatalf("DesktopStatusBarStyle(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestDesktopStatusBarItemsNormalizeAndValidate(t *testing.T) {
	if got, want := Default().DesktopStatusBarItems(), DefaultDesktopStatusBarItems(); !reflect.DeepEqual(got, want) {
		t.Fatalf("default desktop status bar items = %v, want %v", got, want)
	}
	// tl2436: workspace stays a default item; git_branch is legacy — it must
	// remain KNOWN (old configs keep loading) but is no longer a default.
	if !slices.Contains(DefaultDesktopStatusBarItems(), "workspace") {
		t.Fatalf("default desktop status bar items must include %q", "workspace")
	}
	if !knownDesktopStatusBarItems["git_branch"] {
		t.Fatalf("legacy item %q must stay known for old configs", "git_branch")
	}

	c := Default()
	c.Desktop.StatusBarItems = []string{" balance ", "cache", "cache", "unknown", "model"}
	if got, want := c.DesktopStatusBarItems(), []string{"balance", "cache", "model"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("normalized desktop status bar items = %v, want %v", got, want)
	}

	c = Default()
	if err := c.SetDesktopStatusBarItems([]string{"balance", "cache", "balance", "model"}); err != nil {
		t.Fatalf("SetDesktopStatusBarItems subset: %v", err)
	}
	if got, want := c.DesktopStatusBarItems(), []string{"balance", "cache", "model"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("saved desktop status bar items = %v, want %v", got, want)
	}

	c = Default()
	if err := c.SetDesktopStatusBarItems([]string{"workspace", "git_branch", "model"}); err != nil {
		t.Fatalf("SetDesktopStatusBarItems workspace metadata: %v", err)
	}
	if got, want := c.DesktopStatusBarItems(), []string{"workspace", "git_branch", "model"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("saved workspace metadata status bar items = %v, want %v", got, want)
	}

	if err := c.SetDesktopStatusBarItems(nil); err != nil {
		t.Fatalf("SetDesktopStatusBarItems nil: %v", err)
	}
	if got, want := c.DesktopStatusBarItems(), DefaultDesktopStatusBarItems(); !reflect.DeepEqual(got, want) {
		t.Fatalf("nil desktop status bar items = %v, want default %v", got, want)
	}

	if err := c.SetDesktopStatusBarItems([]string{"ghost"}); err == nil {
		t.Fatal("expected error for unknown status bar item")
	}
}

// tl2436: the shipped preset is compact; every chip the settings editor can
// offer (the frontend STATUS_BAR_ITEM_IDS catalog, plus legacy ids) must stay
// persistable — shrinking the default must not shrink the known set.
func TestDesktopStatusBarItemsCompactPresetKeepsFullCatalog(t *testing.T) {
	want := []string{"workspace", "session_tokens", "turn_cost", "context", "compact", "cost"}
	if got := DefaultDesktopStatusBarItems(); !reflect.DeepEqual(got, want) {
		t.Fatalf("compact default preset = %v, want %v", got, want)
	}
	// Secondary counters stay selectable/persistable (the pre-tl2436 known set
	// rejected mcp / session_requests / session_elapsed outright).
	for _, id := range []string{"mcp", "session_requests", "session_elapsed", "balance", "plan", "turn_tps", "cache_avg"} {
		if !knownDesktopStatusBarItems[id] {
			t.Fatalf("secondary item %q must remain persistable after the preset shrank", id)
		}
	}
	c := Default()
	if err := c.SetDesktopStatusBarItems([]string{"workspace", "mcp", "session_requests", "session_elapsed"}); err != nil {
		t.Fatalf("SetDesktopStatusBarItems secondary counters: %v", err)
	}
	if got, want := c.DesktopStatusBarItems(), []string{"workspace", "mcp", "session_requests", "session_elapsed"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("saved secondary-counter items = %v, want %v", got, want)
	}
}

func TestDesktopCloseBehaviorFallsBackToLegacyUI(t *testing.T) {
	c := Default()
	c.UI.CloseBehavior = "quit"
	if got := c.DesktopCloseBehavior(); got != "quit" {
		t.Fatalf("legacy close behavior = %q, want quit", got)
	}
	c.Desktop.CloseBehavior = "background"
	if got := c.DesktopCloseBehavior(); got != "background" {
		t.Fatalf("desktop close behavior = %q, want background", got)
	}
}

func TestSetUICloseBehavior(t *testing.T) {
	c := Default()
	if err := c.SetUICloseBehavior("background"); err != nil {
		t.Fatalf("SetUICloseBehavior background: %v", err)
	}
	if got := c.UICloseBehavior(); got != "background" {
		t.Fatalf("close behavior = %q, want background", got)
	}
	if err := c.SetUICloseBehavior("quit"); err != nil {
		t.Fatalf("SetUICloseBehavior quit: %v", err)
	}
	if got := c.UICloseBehavior(); got != "quit" {
		t.Fatalf("close behavior = %q, want quit", got)
	}
	if err := c.SetUICloseBehavior("later"); err == nil {
		t.Fatal("expected error for invalid close behavior")
	}
}

func TestSetPlannerModel(t *testing.T) {
	c := Default()
	if err := c.SetPlannerModel("deepseek-pro"); err != nil {
		t.Fatalf("set planner: %v", err)
	}
	if c.Agent.PlannerModel != "deepseek-pro" {
		t.Errorf("planner = %q", c.Agent.PlannerModel)
	}
	if err := c.SetPlannerModel(""); err != nil || c.Agent.PlannerModel != "" {
		t.Errorf("clearing planner failed: err=%v planner=%q", err, c.Agent.PlannerModel)
	}
	if err := c.SetPlannerModel("ghost"); err == nil {
		t.Error("expected error for unknown planner")
	}
}

func TestSetAutoPlanRejectsRetiredModes(t *testing.T) {
	c := Default()
	if err := c.SetAutoPlan("off"); err != nil {
		t.Fatalf("SetAutoPlan(off): %v", err)
	}
	if c.Agent.AutoPlan != "off" || c.Agent.AutoPlanClassifier != "" {
		t.Fatalf("retired auto-plan state = (%q, %q), want off/empty", c.Agent.AutoPlan, c.Agent.AutoPlanClassifier)
	}
	for _, mode := range []string{"on", "ask", "auto"} {
		if err := c.SetAutoPlan(mode); err == nil || !strings.Contains(err.Error(), "retired") {
			t.Fatalf("SetAutoPlan(%q) err = %v, want retired error", mode, err)
		}
	}
}

func TestSetDesktopDefaultToolApprovalMode(t *testing.T) {
	c := Default()
	if got := c.DesktopDefaultToolApprovalMode(); got != "auto" {
		t.Fatalf("desktop default tool approval mode = %q, want built-in auto", got)
	}
	for _, mode := range []string{"ask", "auto", "yolo"} {
		if err := c.SetDesktopDefaultToolApprovalMode(mode); err != nil {
			t.Fatalf("SetDesktopDefaultToolApprovalMode(%q): %v", mode, err)
		}
		if c.DesktopDefaultToolApprovalMode() != mode {
			t.Fatalf("desktop default tool approval mode = %q, want %q", c.DesktopDefaultToolApprovalMode(), mode)
		}
	}
	if err := c.SetDesktopDefaultToolApprovalMode("full-access"); err != nil {
		t.Fatalf("legacy full-access should be accepted: %v", err)
	}
	if c.DesktopDefaultToolApprovalMode() != "yolo" {
		t.Fatalf("legacy full-access should save as yolo, got %q", c.DesktopDefaultToolApprovalMode())
	}
	if err := c.SetDesktopDefaultToolApprovalMode("maybe"); err == nil {
		t.Fatal("expected error for invalid desktop default tool approval mode")
	}
}

func TestLoadForEditMissingDesktopApprovalDefaultsAuto(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("config_version = 4\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if got := LoadForEdit(path).DesktopDefaultToolApprovalMode(); got != "auto" {
		t.Fatalf("missing desktop default tool approval mode = %q, want auto", got)
	}
}

func TestSetUIShortcutLayout(t *testing.T) {
	c := Default()
	if got := c.UIShortcutLayout(); got != "classic" {
		t.Fatalf("default shortcut layout = %q, want classic", got)
	}
	if err := c.SetUIShortcutLayout("desktop"); err != nil {
		t.Fatalf("SetUIShortcutLayout desktop: %v", err)
	}
	if got := c.UIShortcutLayout(); got != "desktop" {
		t.Fatalf("shortcut layout = %q, want desktop", got)
	}
	if err := c.SetUIShortcutLayout("dual-axis"); err != nil {
		t.Fatalf("SetUIShortcutLayout alias: %v", err)
	}
	if got := c.UIShortcutLayout(); got != "desktop" {
		t.Fatalf("shortcut layout alias = %q, want desktop", got)
	}
	if err := c.SetUIShortcutLayout("classic"); err != nil {
		t.Fatalf("SetUIShortcutLayout classic: %v", err)
	}
	if got := c.UIShortcutLayout(); got != "classic" {
		t.Fatalf("shortcut layout = %q, want classic", got)
	}
	if err := c.SetUIShortcutLayout("surprise"); err == nil {
		t.Fatal("expected error for invalid shortcut layout")
	}
}
