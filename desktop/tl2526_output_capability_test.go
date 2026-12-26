package main

import (
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"reasonix/desktop/internal/desktop/settingsview"
	"reasonix/internal/config"
)

// tl2526（缺陷3 破坏即红）：声明 输出=图片 的模型必须走通 保存→渲染→回读 全链。
// 缺陷3 根因 = 保存链 ChatProviderModels 按 IsLikelyChatModel 过滤（tl2473 把
// "image" token 列为非 chat），gpt-image 系列在 SaveProviderConfig 即被丢弃。
// 修复后保存链走 ChatProviderModelsForSave（声明感知），同名过滤不再吞声明模型。
func TestTL2526SaveProviderKeepsDeclaredImageOutputModels(t *testing.T) {
	imageOut := true
	c := &config.Config{Providers: []config.ProviderEntry{{
		Name: "openai-relay", Kind: "openai", BaseURL: "https://relay.example.com/v1",
		Models:    []string{"gpt-6", "gpt-image-2"},
		APIKeyEnv: "TEST_KEY",
		ModelOverrides: map[string]config.ProviderModelOverride{
			"gpt-image-2": {OutputImage: &imageOut},
		},
	}}}
	c.DefaultModel = "openai-relay/gpt-6"

	view := settingsview.ProviderViewFromEntry(c.Providers[0], false, true)
	if len(view.Models) != 2 {
		t.Fatalf("view lost the declared model: %v", view.Models)
	}
	if err := settingsview.SaveProviderConfig(c, view); err != nil {
		t.Fatal(err)
	}
	saved := c.Providers[0]
	if got := saved.ModelList(); len(got) != 2 || got[1] != "gpt-image-2" {
		t.Fatalf("save chain dropped the declared image model: %v", got)
	}
	ov, ok := saved.ModelOverrides["gpt-image-2"]
	if !ok || !ov.OutputsImage() {
		t.Fatalf("save chain lost the 输出=图片 declaration: %+v", saved.ModelOverrides)
	}
	// 选择器半边：声明模型退出聊天选择器，chat 模型保留。
	if got := saved.ChatModelList(); len(got) != 1 || got[0] != "gpt-6" {
		t.Fatalf("ChatModelList() = %v, want [gpt-6] (declared model must not surface in chat pickers)", got)
	}
	// 生图检测半边（同一真相源=ModelOverrides）：保存后的条目直接 qualified。
	if got := saved.ModelOverrides["gpt-image-2"]; !got.OutputsImage() {
		t.Fatal("declaration must survive on the saved entry")
	}

	// 渲染→解码回读：output_image 必须落 config.toml 再原样回来。
	rendered := config.RenderTOML(c)
	if !strings.Contains(rendered, "output_image = true") {
		t.Fatalf("render lost output_image:\n%s", rendered)
	}
	var decoded config.Config
	if _, err := toml.Decode(rendered, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Providers) == 0 {
		t.Fatal("decode lost providers")
	}
	back, ok := decoded.Providers[0].ModelOverrides["gpt-image-2"]
	if !ok || !back.OutputsImage() {
		t.Fatalf("decode lost the 输出=图片 declaration: %+v", decoded.Providers[0].ModelOverrides)
	}
}

// 未声明模型仍按名过滤：仅勾选、未声明 输出=图片 的 gpt-image 行不会假活，
// 也不会留在 Models 里冒充 chat 模型（保存链语义：声明是启用生图的唯一钥匙）。
func TestTL2526SaveProviderStillFiltersUndeclaredImageModels(t *testing.T) {
	c := &config.Config{Providers: []config.ProviderEntry{{
		Name: "openai-relay", Kind: "openai", BaseURL: "https://relay.example.com/v1",
		Models:    []string{"gpt-6", "gpt-image-2"},
		APIKeyEnv: "TEST_KEY",
	}}}
	c.DefaultModel = "openai-relay/gpt-6"

	view := settingsview.ProviderViewFromEntry(c.Providers[0], false, true)
	if err := settingsview.SaveProviderConfig(c, view); err != nil {
		t.Fatal(err)
	}
	if got := c.Providers[0].ModelList(); len(got) != 1 || got[0] != "gpt-6" {
		t.Fatalf("undeclared image model must stay filtered: %v", got)
	}
}
