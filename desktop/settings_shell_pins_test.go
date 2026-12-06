package main

// settings_shell_pins_test.go — tl2058 S2 壳-域分离结构钉（破坏即红）。
//
// 三道钉：
//  1. settings_app.go / binds_settings.go 不得再声明视图 wire 类型——
//     （tl2065 收拢：settings_preferences.go 144 方法物理收拢为 binds_settings.go，
//     钉面随卷改指针，语义不变）
//     24+ 视图类型已随 S2 迁 internal/desktop/settingsview；在根包重新长出
//     `type X struct`（新视图类型）即红。
//  2. 两文件不得再声明视图投影包级函数（迁出清单见交付报告）；域逻辑回填
//     根包即红（D14：新增 func (a *App) 走随件报数，包级投影函数一律进域包）。
//  3. settingsview_shims.go 只许别名与转发：不得出现实现体（for/if/switch/
//     赋值语句），垫片层腐化为第二真相源即红。

import (
	"bufio"
	"os"
	"regexp"
	"testing"

	"reasonix/desktop/internal/desktop/settingsview"
)

func readLines(t *testing.T, path string) []string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	return lines
}

func TestSettingsShellFilesDeclareNoWireViewTypes(t *testing.T) {
	typeRe := regexp.MustCompile(`^type\s+[A-Z][A-Za-z0-9_]*\s+(struct|interface)\b`)
	for _, file := range []string{"settings_app.go", "binds_settings.go"} {
		for i, ln := range readLines(t, file) {
			if typeRe.MatchString(ln) {
				t.Fatalf("%s:%d re-declares a wire view type in the root package: %s — view types live in internal/desktop/settingsview (tl2058 S2)", file, i+1, ln)
			}
		}
	}
}

func TestSettingsShellFilesDeclareNoProjectionPackageFuncs(t *testing.T) {
	// S2 迁出的投影函数族首名（按前缀收口，新增同类前缀请同步本钉）。
	prefixes := []string{
		"provider", "bot", "officialProvider", "desktopModel", "desktopMax",
		"desktopSubagent", "desktopParallel", "desktopBot", "desktopDefault",
		"boolLabel", "itoaCount", "nonNil", "orDefault", "samePath", "sameConfigPath",
		"trimList", "uniqueNonEmptyStrings", "mergeLegacyBotConfig", "migrateLegacyBotConfig",
		"normalizeLegacyDesktopProviderAccess", "normalizeProviderURL", "classifyProviderPresetStatus",
		"chatProviderModels", "existingProviderNames", "shadowingConfigPath", "withProbeDirectHost",
		"selectableDesktop", "setProviderWebSearchConfig", "sentinelPenetrationGuardForView",
		"perfMonitorHeapHighThresholdForView", "decisionPatternPathForView", "logSettingsStage",
		"modelCapabilityView", "providerConnectionTemplate", "saveProviderConfig",
		"addProviderConnectionConfig", "addProviderPresetConfig", "applyConnectionOverrides",
		"applyProviderModelCatalogUpdate", "renameProviderConnections", "resetProviderPresetConfig",
		"configDeclaresProviderAccess", "deleteSubagentOverrideAliases", "isOfficialBuiltInProvider",
		"heartbeatApprovalFromGlobalDefault", // tl2058 S1 退役；复话即红
	}
	funcRe := regexp.MustCompile(`^func\s+([a-z][A-Za-z0-9_]*)\(`)
	for _, file := range []string{"settings_app.go", "binds_settings.go"} {
		for i, ln := range readLines(t, file) {
			m := funcRe.FindStringSubmatch(ln)
			if m == nil {
				continue
			}
			for _, p := range prefixes {
				if len(m[1]) >= len(p) && m[1][:len(p)] == p {
					t.Fatalf("%s:%d re-declares projection helper %s in the root package — projection lives in internal/desktop/settingsview (tl2058 S2)", file, i+1, m[1])
				}
			}
		}
	}
}

func TestSettingsViewShimsFileIsAliasesOnly(t *testing.T) {
	bodyRe := regexp.MustCompile(`^\s*(for\s|if\s|switch\s|return\b.*[^}]$)`)
	declRe := regexp.MustCompile(`^(func|type|const|var)\b`)
	inBlock := 0
	for i, ln := range readLines(t, "settingsview_shims.go") {
		if declRe.MatchString(ln) {
			continue
		}
		if bodyRe.MatchString(ln) && !regexp.MustCompile(`^\s*//`).MatchString(ln) {
			// forwarder bodies are exactly one `return ...` line — flag real control flow
			if regexp.MustCompile(`^\s*(for\s|if\s|switch\s)`).MatchString(ln) {
				t.Fatalf("settingsview_shims.go:%d contains an implementation statement: %s — the shim layer must stay aliases + single-line forwarders (tl2058 S2)", i+1, ln)
			}
		}
		_ = inBlock
	}
}

// Type-identity pin: the root aliases must keep the settingsview types
// interchangeable (Wails bridge consumes the root names).
func TestSettingsViewAliasesKeepTypeIdentity(t *testing.T) {
	var _ SettingsView = settingsview.SettingsView{}
	var _ ProviderView = settingsview.ProviderView{}
	var _ BotSettingsView = settingsview.BotSettingsView{}
	var _ DesktopStartupSettingsView = settingsview.DesktopStartupSettingsView{}
}

// tl2058 S3 结构钉（破坏即红）：settings 配置加载/编辑周期纯核已迁
// internal/desktop/settingsops；根包壳文件重新内联「加载+legacy 迁移」周期
// 即红。判据=周期特征调用（legacy 迁移 helper 落回壳文件），不含与周期无关
// 的一次性 config 直读（如 DesktopStartupSettings 的布局覆盖读，tl2058 全量
// 首验误报后收窄）。
func TestSettingsShellFilesDeclareNoConfigLoadCycleCore(t *testing.T) {
	cycleRe := regexp.MustCompile(`settingsview\.NormalizeLegacyDesktopProviderAccessForSettings\(|settingsview\.NormalizeLegacyDesktopProviderAccessInMemory\(|settingsview\.MigrateLegacyBotConfigToUser\(|settingsview\.MergeLegacyBotConfigInMemory\(`)
	for _, file := range []string{"settings_app.go", "binds_settings.go"} {
		for i, ln := range readLines(t, file) {
			if cycleRe.MatchString(ln) {
				t.Fatalf("%s:%d re-inlines the config load/migration cycle in the root package: %s — the pure cycle lives in internal/desktop/settingsops (tl2058 S3)", file, i+1, ln)
			}
		}
	}
}
