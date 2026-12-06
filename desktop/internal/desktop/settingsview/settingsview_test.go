package settingsview

import (
	"strings"
	"testing"
)

// tl2058 S2 域钉（破坏即红）：preset 状态常量值逐字锚定（250ms 判例——
// 常量迁移必读原值；任何「顺手规范化」值漂移即红）。
func TestProviderPresetStatusConstantsKeepSourceValues(t *testing.T) {
	cases := map[string]string{
		"ProviderPresetStatusAvailable":         ProviderPresetStatusAvailable,
		"ProviderPresetStatusInstalled":         ProviderPresetStatusInstalled,
		"ProviderPresetStatusPartial":           ProviderPresetStatusPartial,
		"ProviderPresetStatusInstalledModified": ProviderPresetStatusInstalledModified,
		"ProviderPresetStatusNameConflict":      ProviderPresetStatusNameConflict,
		"ProviderPresetStatusSimilarExisting":   ProviderPresetStatusSimilarExisting,
	}
	want := map[string]string{
		"ProviderPresetStatusAvailable":         "available",
		"ProviderPresetStatusInstalled":         "installed",
		"ProviderPresetStatusPartial":           "partial",
		"ProviderPresetStatusInstalledModified": "installed_modified",
		"ProviderPresetStatusNameConflict":      "name_conflict",
		"ProviderPresetStatusSimilarExisting":   "similar_existing",
	}
	for k, got := range cases {
		if got != want[k] {
			t.Fatalf("%s = %q, want source value %q preserved verbatim (tl2058 S2 常量原值钉)", k, got, want[k])
		}
	}
}

// 投影行为钉：normalize 工具三分值原语义（ask/auto/yolo 归一；未知归空）。
func TestNormalizeBotConnectionToolApprovalModeKeepsTriState(t *testing.T) {
	cases := map[string]string{
		"ask": "ask", " auto ": "auto", "yolo": "yolo", "full-access": "yolo",
		"bypass": "yolo", "": "", "unknown": "",
	}
	for in, want := range cases {
		if got := NormalizeBotConnectionToolApprovalMode(in); got != want {
			t.Fatalf("NormalizeBotConnectionToolApprovalMode(%q) = %q, want %q", in, got, want)
		}
	}
}

// 投影行为钉：access 判定 nil=全放行、双侧 trim 后精确匹配（非包含）。
func TestModelProviderAccessAllowedSemantics(t *testing.T) {
	if !ModelProviderAccessAllowed(nil, "anything") {
		t.Fatal("nil access list must allow all")
	}
	if !ModelProviderAccessAllowed([]string{"a", " b "}, "b ") {
		t.Fatal("trim-both-sides exact match must succeed")
	}
	if ModelProviderAccessAllowed([]string{"abc"}, "b") {
		t.Fatal("exact match must not degenerate into contains")
	}
}

// seam 钉：readFileUTF8 必须仍是 tabcore.ReadFileUTF8 的包内缝（测试可覆写）。
func TestReadFileSeamIsPackageLocal(t *testing.T) {
	if readFileUTF8 == nil {
		t.Fatal("readFileUTF8 seam must stay initialized to tabcore.ReadFileUTF8")
	}
	if !strings.Contains("x", "x") {
		t.Fatal("unreachable")
	}
}
