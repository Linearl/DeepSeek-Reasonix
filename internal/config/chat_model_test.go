package config

import (
	"reflect"
	"testing"
)

// ── IsLikelyChatModel ──────────────────────────────────────────────────────────

func TestIsLikelyChatModel_RejectsEmptyInput(t *testing.T) {
	for _, model := range []string{"", "   ", "\t"} {
		if IsLikelyChatModel(model) {
			t.Errorf("IsLikelyChatModel(%q) = true, want false", model)
		}
	}
}

func TestIsLikelyChatModel_AllowsKnownChatModels(t *testing.T) {
	for _, model := range []string{
		"mimo-v2.5", "mimo-v2.5-pro", "mimo-v2-pro", "mimo-v2-omni",
		"deepseek-v4-flash", "deepseek-v4-pro",
		"gpt-4o", "gpt-4o-mini",
		"claude-3.5-sonnet", "qwen-max",
	} {
		if !IsLikelyChatModel(model) {
			t.Errorf("IsLikelyChatModel(%q) = false, want true", model)
		}
	}
}

func TestIsLikelyChatModel_FiltersAudioModels(t *testing.T) {
	// Real-world samples from #3483.
	for _, model := range []string{
		"mimo-v2.5-asr", "mimo-v2.5-tts", "mimo-v2.5-tts-voice",
		"mimo-v2-tts-voiceclone", "mimo-v2-tts-voicedesign",
		"tts-1",
	} {
		if IsLikelyChatModel(model) {
			t.Errorf("IsLikelyChatModel(%q) = true, want false", model)
		}
	}
}

func TestIsLikelyChatModel_FiltersNonChatKeywords(t *testing.T) {
	for _, model := range []string{
		"whisper-1",
		"text-embedding-3-small", "text-embedding-ada-002",
		"text-moderation-stable",
		"rerank-v1",
		"dall-e-3",
		"text-to-speech-v1", "speech-to-text-v2",
	} {
		if IsLikelyChatModel(model) {
			t.Errorf("IsLikelyChatModel(%q) = true, want false", model)
		}
	}
}

// B2 (tl2473): image-generation model families must never reach the chat
// model picker — an image connection added for generate_image would otherwise
// pollute every chat selector. Vision INPUT chat models (gpt-4o) stay.
func TestIsLikelyChatModel_FiltersImageGenerationModels(t *testing.T) {
	for _, model := range []string{
		"gpt-image-2", "gpt-image-2.5", "gpt-image-2.6",
		"MiniMax-H3-Image", "MiniMax-H3-Image-Highspeed",
		"image-01",
	} {
		if IsLikelyChatModel(model) {
			t.Errorf("IsLikelyChatModel(%q) = true, want false", model)
		}
	}
	for _, model := range []string{
		"gpt-4o", "claude-sonnet-4", "deepseek-v4-flash",
	} {
		if !IsLikelyChatModel(model) {
			t.Errorf("IsLikelyChatModel(%q) = false, want true (vision-input chat models stay)", model)
		}
	}
}

func TestIsLikelyChatModel_DoesNotFilterVoiceAlone(t *testing.T) {
	for _, model := range []string{
		"voice-chat-model", "gpt-4o-voice",
	} {
		if !IsLikelyChatModel(model) {
			t.Errorf("IsLikelyChatModel(%q) = false, want true", model)
		}
	}
}

func TestIsLikelyVisionModel(t *testing.T) {
	for _, model := range []string{
		"mimo-v2.5", "mimo-v2-omni", "gpt-4o", "gpt-4o-mini",
		"qwen2.5-vl-72b-instruct", "custom-vision-chat",
	} {
		if !IsLikelyVisionModel(model) {
			t.Errorf("IsLikelyVisionModel(%q) = false, want true", model)
		}
	}
	for _, model := range []string{
		"", "mimo-v2.5-pro", "deepseek-v4-pro", "mimo-v2.5-asr", "text-embedding-3-small",
		"gpt-4o-audio-preview", "gpt-4o-mini-audio-preview",
	} {
		if IsLikelyVisionModel(model) {
			t.Errorf("IsLikelyVisionModel(%q) = true, want false", model)
		}
	}
}

func TestInferVisionModels(t *testing.T) {
	got := InferVisionModels([]string{
		"mimo-v2.5-pro",
		"mimo-v2.5",
		"mimo-v2.5",
		"mimo-v2-omni",
		"qwen-vl-plus",
		"mimo-v2.5-asr",
		"audio-omni-tts",
		"gpt-4o-audio-preview",
		"gpt-4o-mini-audio-preview",
	})
	want := []string{"mimo-v2.5", "mimo-v2-omni", "qwen-vl-plus"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("InferVisionModels() = %v, want %v", got, want)
	}
}

// ── ModelList / ChatModelList ──────────────────────────────────────────────────

func TestModelList_ReturnsRawList(t *testing.T) {
	p := ProviderEntry{
		Models: []string{
			"mimo-v2.5", "mimo-v2.5-pro",
			"mimo-v2.5-asr", "mimo-v2.5-tts", "mimo-v2.5-tts-voice",
		},
	}
	got := p.ModelList()
	want := []string{
		"mimo-v2.5", "mimo-v2.5-pro",
		"mimo-v2.5-asr", "mimo-v2.5-tts", "mimo-v2.5-tts-voice",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ModelList() = %v, want %v", got, want)
	}
}

func TestChatModelList_FiltersNonChatModels(t *testing.T) {
	p := ProviderEntry{
		Models: []string{
			"mimo-v2.5", "mimo-v2.5-pro",
			"mimo-v2.5-asr", "mimo-v2.5-tts", "mimo-v2.5-tts-voice",
			"mimo-v2-tts-voiceclone", "mimo-v2-tts-voicedesign",
		},
	}
	got := p.ChatModelList()
	want := []string{"mimo-v2.5", "mimo-v2.5-pro"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ChatModelList() = %v, want %v", got, want)
	}
}

func TestChatModelList_AllNonChat(t *testing.T) {
	p := ProviderEntry{
		Models: []string{"mimo-v2.5-tts", "mimo-v2.5-asr"},
	}
	got := p.ChatModelList()
	if len(got) != 0 {
		t.Errorf("ChatModelList() = %v, want empty", got)
	}
}

func TestChatModelList_AllChat(t *testing.T) {
	p := ProviderEntry{
		Models: []string{"gpt-4o", "gpt-4o-mini"},
	}
	got := p.ChatModelList()
	want := []string{"gpt-4o", "gpt-4o-mini"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ChatModelList() = %v, want %v", got, want)
	}
}

// tl2526（选择器过滤·破坏即红）：用户声明 输出=图片/音频 的模型是专用能力模型
// ——内部工具（generate_image / 后续 TTS）调用它，聊天选择器永不列出。
// 名字不含特征 token 的自定义名（flux-pro）靠声明拦截；vision 类「输入」覆写
// （gpt-4o 勾输入图片）不受影响，照常出现在选择器。
func TestChatModelList_ExcludesDeclaredSpecializedOutput(t *testing.T) {
	p := ProviderEntry{
		Models: []string{"gpt-6", "flux-pro", "gpt-4o-vision"},
		ModelOverrides: map[string]ProviderModelOverride{
			"flux-pro":      {OutputImage: boolPtr(true)},
			"gpt-4o-vision": {OutputAudio: boolPtr(true)},
		},
	}
	got := p.ChatModelList()
	want := []string{"gpt-6"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ChatModelList() = %v, want %v (declared specialized-output models leave the chat picker)", got, want)
	}
	// 声明反转即恢复：同一模型显式 output_image=false 回到选择器。
	p.ModelOverrides["flux-pro"] = ProviderModelOverride{OutputImage: boolPtr(false)}
	got = p.ChatModelList()
	want = []string{"gpt-6", "flux-pro"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ChatModelList() = %v, want %v after the declaration flips false", got, want)
	}
	// 输入侧 vision 覆写不触发过滤。
	vision := ProviderEntry{
		Models: []string{"gpt-4o"},
		ModelOverrides: map[string]ProviderModelOverride{
			"gpt-4o": {Vision: boolPtr(true)},
		},
	}
	if got := vision.ChatModelList(); !reflect.DeepEqual(got, []string{"gpt-4o"}) {
		t.Errorf("ChatModelList() = %v, want [gpt-4o] (input-side vision override is not a specialized output)", got)
	}
	// 输出能力判定本身（对偶钉）。
	if !(ProviderModelOverride{OutputImage: boolPtr(true)}).OutputsImage() {
		t.Fatal("OutputsImage(true) must report true")
	}
	if p.ModelOverrides["flux-pro"].OutputsImage() {
		t.Error("OutputsImage after the false flip must report false")
	}
	if (ProviderModelOverride{OutputImage: boolPtr(false)}).OutputsImage() {
		t.Error("OutputsImage(false) must report false")
	}
	if (ProviderModelOverride{}).OutputsImage() || (ProviderModelOverride{}).OutputsAudio() {
		t.Error("unset overrides must not report specialized output")
	}
}

func TestChatModelList_EmptyModels(t *testing.T) {
	p := ProviderEntry{}
	if got := p.ChatModelList(); got != nil {
		t.Errorf("ChatModelList() = %v, want nil", got)
	}
}
