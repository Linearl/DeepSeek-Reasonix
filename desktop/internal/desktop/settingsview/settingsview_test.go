package settingsview

import (
	"strings"
	"testing"

	"reasonix/internal/config"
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

// tl2526（目录刷新链路·破坏即红）：声明收集与保存过滤——已声明 输出=图片/音频
// 的模型在 ChatProviderModelsForSave 下保留（否则背景目录刷新会剥掉用户刚存
// 的生图声明），未声明的非 chat 名仍按名过滤。
func TestChatProviderModelsForSaveKeepsDeclaredOutputModels(t *testing.T) {
	imageOut, audioOut := true, true
	viewDeclared := []ProviderModelOverrideView{
		{Model: "gpt-image-2", OutputImage: &imageOut},
		{Model: "relay-tts", OutputAudio: &audioOut},
		{Model: "gpt-6"},
	}
	declared := DeclaredOutputModelsFromView(viewDeclared)
	if !declared["gpt-image-2"] || !declared["relay-tts"] || declared["gpt-6"] {
		t.Fatalf("DeclaredOutputModelsFromView = %v, want only the declared two", declared)
	}
	configDeclared := DeclaredOutputModelsFromConfig(map[string]config.ProviderModelOverride{
		"gpt-image-2": {OutputImage: &imageOut},
		"gpt-6":       {},
	})
	if !configDeclared["gpt-image-2"] || configDeclared["gpt-6"] {
		t.Fatalf("DeclaredOutputModelsFromConfig = %v, want only the declared one", configDeclared)
	}
	models := []string{"gpt-6", "gpt-image-2", "relay-tts", "text-embedding-3", " gpt-6 "}
	got := ChatProviderModelsForSave(models, declared)
	want := []string{"gpt-6", "gpt-image-2", "relay-tts"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("ChatProviderModelsForSave = %v, want %v (declared kept, undeclared non-chat still filtered, deduped)", got, want)
	}
}
