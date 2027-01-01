package builtin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"reasonix/internal/config"
	"reasonix/internal/netclient"
	"reasonix/internal/tool"
)

// tinyPNG is a 1x1 PNG used as the generated-image fixture.
const generateImageTinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

func generateImageTestConfig(saver func(declaredMime string, raw []byte) (string, error)) GenerateImageConfig {
	return GenerateImageConfig{
		ResolveKey: func(name string) (string, bool) {
			if strings.Contains(strings.ToUpper(name), "MINIMAX") {
				return "test-minimax-key", true
			}
			return "test-openai-key", true
		},
		Proxy:     netclient.ProxySpec{Mode: "off"},
		SaveImage: saver,
	}
}

// tl2526 capability gating pair (break-on-red): a model is image-generation
// eligible exactly when the user declared 输出=图片 (ModelOverrides.OutputImage)
// on an enabled model of the entry. The tl2473 name-based isImageGenModel gate
// is retired — a model named gpt-image-2 WITHOUT the declaration must NOT
// qualify (the tool would otherwise guess from names again), and a declared
// model with any name must.

// imageOutOverride is the tl2526 capability declaration every test entry needs:
// detection is capability-driven, so an entry without 输出=图片 never qualifies.
func imageOutOverride(model string) map[string]config.ProviderModelOverride {
	return map[string]config.ProviderModelOverride{model: {OutputImage: boolPtr(true)}}
}

func TestImageGenEntryCapabilityGating(t *testing.T) {
	declared := []config.ProviderEntry{{
		Name: "openai", BaseURL: "https://relay.example.com/v1", Model: "gpt-image-2", APIKeyEnv: "OPENAI_IMAGE_KEY",
		ModelOverrides: map[string]config.ProviderModelOverride{"gpt-image-2": {OutputImage: boolPtr(true)}},
	}}
	entry, ok := imageGenEntryFromProviders(declared)
	if !ok {
		t.Fatal("declared 输出=图片 must qualify (capability-driven gating)")
	}
	if entry.model != "gpt-image-2" || entry.protocol != imageGenOpenAI {
		t.Errorf("entry = %+v, want the declared model over the openai protocol", entry)
	}
	// The red half of the pair: the same model name without the declaration.
	nameOnly := []config.ProviderEntry{{Name: "openai", BaseURL: "https://relay.example.com/v1", Model: "gpt-image-2", APIKeyEnv: "OPENAI_IMAGE_KEY"}}
	if _, ok := imageGenEntryFromProviders(nameOnly); ok {
		t.Error("name-only gpt-image-2 without 输出=图片 must NOT qualify (name guessing retired)")
	}
	// An explicitly false declaration is not a declaration.
	explicitFalse := []config.ProviderEntry{{
		Name: "openai", BaseURL: "https://relay.example.com/v1", Model: "gpt-image-2",
		ModelOverrides: map[string]config.ProviderModelOverride{"gpt-image-2": {OutputImage: boolPtr(false)}},
	}}
	if _, ok := imageGenEntryFromProviders(explicitFalse); ok {
		t.Error("output_image=false must not qualify")
	}
	// tl2526 core criterion: mixed chat+image connection — only the declared
	// model qualifies, and it (not Models[0]) is the model that gets called.
	mixed := []config.ProviderEntry{{
		Name: "mixed", BaseURL: "https://api.openai.com/v1", Models: []string{"gpt-6", "gpt-image-2"}, APIKeyEnv: "OPENAI_IMAGE_KEY",
		ModelOverrides: map[string]config.ProviderModelOverride{"gpt-image-2": {OutputImage: boolPtr(true)}},
	}}
	entry, ok = imageGenEntryFromProviders(mixed)
	if !ok {
		t.Fatal("mixed chat+image entry with a declared image model must qualify")
	}
	if entry.model != "gpt-image-2" {
		t.Errorf("entry.model = %q, want the declared gpt-image-2 (not Models[0] gpt-6)", entry.model)
	}
	// The name is irrelevant under capability-driven gating: a custom-named
	// relay model declares its way in.
	custom := []config.ProviderEntry{{
		Name: "relay", BaseURL: "https://relay.example.com/v1", Model: "my-image-gen-v2", APIKeyEnv: "RELAY_IMAGE_KEY",
		ModelOverrides: map[string]config.ProviderModelOverride{"my-image-gen-v2": {OutputImage: boolPtr(true)}},
	}}
	if entry, ok := imageGenEntryFromProviders(custom); !ok || entry.model != "my-image-gen-v2" {
		t.Errorf("custom-named declared model: entry=%+v ok=%v, want qualified", entry, ok)
	}
}

func TestImageGenProtocolFor(t *testing.T) {
	if p, err := imageGenProtocolFor("https://api.minimaxi.com", []string{"MiniMax-H3-Image"}); err != nil || p != imageGenMinimax {
		t.Errorf("minimax model: protocol=%v err=%v, want minimax/nil", p, err)
	}
	// MiniMax host decides even for an unprefixed custom model name.
	if p, err := imageGenProtocolFor("https://api.minimaxi.com/v1", []string{"custom-image-render"}); err != nil || p != imageGenMinimax {
		t.Errorf("minimax host: protocol=%v err=%v, want minimax/nil", p, err)
	}
	if p, err := imageGenProtocolFor("https://relay.example.com/v1", []string{"gpt-image-2"}); err != nil || p != imageGenOpenAI {
		t.Errorf("gpt-image relay: protocol=%v err=%v, want openai/nil", p, err)
	}
	if _, err := imageGenProtocolFor("https://api.minimaxi.com", []string{"MiniMax-H3-Image", "gpt-image-2"}); err == nil {
		t.Error("mixed families: want error, got nil")
	}
	// tl2526: a declared model with no recognizable family goes out over the
	// sync OpenAI images shape (the generic relay protocol) instead of erroring
	// — the capability declaration is the user's say-so, the protocol is just
	// wire shape.
	if p, err := imageGenProtocolFor("https://relay.example.com/v1", []string{"totally-unknown"}); err != nil || p != imageGenOpenAI {
		t.Errorf("unknown model at unknown host: protocol=%v err=%v, want openai/nil", p, err)
	}
}

func TestImageGenEntryFromProvidersPicksFirstImageEntry(t *testing.T) {
	imgOut := func(model string) map[string]config.ProviderModelOverride {
		return map[string]config.ProviderModelOverride{model: {OutputImage: boolPtr(true)}}
	}
	providers := []config.ProviderEntry{
		{Name: "chat", BaseURL: "https://api.example.com/v1", Model: "gpt-5"},
		{Name: "second-image", BaseURL: "https://b.example.com/v1", Model: "MiniMax-H3-Image-Highspeed", APIKeyEnv: "MINIMAX_IMAGE_KEY", ModelOverrides: imgOut("MiniMax-H3-Image-Highspeed")},
		{Name: "first-image", BaseURL: "https://a.example.com/v1", Model: "gpt-image-2", APIKeyEnv: "OPENAI_IMAGE_KEY", ModelOverrides: imgOut("gpt-image-2")},
	}
	entry, ok := imageGenEntryFromProviders(providers)
	if !ok {
		t.Fatal("no image entry found")
	}
	// Config order wins (non-goal N5: no smart routing).
	if entry.name != "second-image" {
		t.Errorf("entry.name = %q, want second-image (config order)", entry.name)
	}
	if entry.protocol != imageGenMinimax || entry.model != "MiniMax-H3-Image-Highspeed" {
		t.Errorf("entry = %+v, want minimax protocol and the highspeed model", entry)
	}
	if _, ok := imageGenEntryFromProviders(providers[:1]); ok {
		t.Error("chat-only provider list should not qualify")
	}
	// The gpt-image entry behind it qualifies on its own (name + declaration).
	if _, ok := imageGenEntryFromProviders(providers[2:]); !ok {
		t.Error("declared gpt-image-2 entry should qualify")
	}
}

// B1: an unconfigured call is a readable next-step error.
func TestGenerateImageUnconfiguredReadableError(t *testing.T) {
	tool := NewGenerateImageTool(GenerateImageConfig{
		ResolveKey: func(string) (string, bool) { return "", false },
		Proxy:      netclient.ProxySpec{Mode: "off"},
		SaveImage:  func(string, []byte) (string, error) { return "", nil },
	})
	_, err := tool.Execute(context.Background(), argsJSON(t, map[string]any{"prompt": "a cat"}))
	if err == nil {
		t.Fatal("unconfigured call must error")
	}
	msg := err.Error()
	for _, want := range []string{"not configured", "Settings", "gpt-image-2"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error %q missing guidance %q", msg, want)
		}
	}
}

// B1: a found entry without a resolvable key points at the exact fix.
func TestGenerateImageMissingKeyReadableError(t *testing.T) {
	cfg := generateImageTestConfig(func(string, []byte) (string, error) { return "", nil })
	cfg.Providers = []config.ProviderEntry{{Name: "minimax-image", BaseURL: "https://api.minimaxi.com", Model: "MiniMax-H3-Image", APIKeyEnv: "MINIMAX_IMAGE_KEY", ModelOverrides: imageOutOverride("MiniMax-H3-Image")}}
	cfg.ResolveKey = func(string) (string, bool) { return "", false }
	tool := NewGenerateImageTool(cfg)
	_, err := tool.Execute(context.Background(), argsJSON(t, map[string]any{"prompt": "a cat"}))
	if err == nil {
		t.Fatal("missing key must error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "minimax-image") || !strings.Contains(msg, "Settings") {
		t.Errorf("error %q must name the connection and the fix surface", msg)
	}
}

func TestGenerateImageArgValidation(t *testing.T) {
	tool := NewGenerateImageTool(generateImageTestConfig(nil))
	if _, err := tool.Execute(context.Background(), argsJSON(t, map[string]any{"prompt": "  "})); err == nil || !strings.Contains(err.Error(), "prompt is required") {
		t.Errorf("empty prompt: err=%v, want prompt-required error", err)
	}
	if _, err := tool.Execute(context.Background(), argsJSON(t, map[string]any{"prompt": "x", "size": "big"})); err == nil || !strings.Contains(err.Error(), "WxH") {
		t.Errorf("bad size: err=%v, want WxH error", err)
	}
	if _, err := tool.Execute(context.Background(), argsJSON(t, map[string]any{"prompt": "x", "n": 9})); err == nil || !strings.Contains(err.Error(), "4-image") {
		t.Errorf("n=9: err=%v, want n-cap error", err)
	}
}

// A1-shape happy path: MiniMax async task API — create → poll → download →
// save. The poll loop must stop on the first done status.
func TestGenerateImageMinimaxEndToEnd(t *testing.T) {
	var savedMime string
	var savedRaw []byte
	cfg := generateImageTestConfig(func(mime string, raw []byte) (string, error) {
		savedMime, savedRaw = mime, raw
		return ".reasonix/attachments/generated-test.png", nil
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/images/generations" && r.Method == http.MethodPost:
			if got := r.Header.Get("Authorization"); got != "Bearer test-minimax-key" {
				t.Errorf("Authorization = %q", got)
			}
			var body struct {
				Model  string `json:"model"`
				Prompt string `json:"prompt"`
				Width  int    `json:"width"`
				Height int    `json:"height"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Model != "MiniMax-H3-Image" || body.Width != 1024 || body.Height != 1024 {
				t.Errorf("create body = %+v", body)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"task_id": "task-1"})
		case r.URL.Path == "/v1/images/generations" && r.Method == http.MethodGet:
			if r.URL.Query().Get("task_id") != "task-1" {
				t.Errorf("poll task_id = %q", r.URL.Query().Get("task_id"))
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "done", "output": map[string]any{
				"images": []map[string]any{{"url": srvURL(r) + "/file.png"}},
			}})
		case r.URL.Path == "/file.png":
			raw, _ := base64.StdEncoding.DecodeString(generateImageTinyPNG)
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(raw)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg.Providers = []config.ProviderEntry{{Name: "minimax-image", BaseURL: srv.URL, Model: "MiniMax-H3-Image", APIKeyEnv: "MINIMAX_IMAGE_KEY", ModelOverrides: imageOutOverride("MiniMax-H3-Image")}}
	gi := NewGenerateImageTool(cfg).(tool.ImageTool)
	text, images, err := gi.ExecuteWithImages(context.Background(), argsJSON(t, map[string]any{"prompt": "a cat"}))
	if err != nil {
		t.Fatalf("ExecuteWithImages: %v", err)
	}
	if !strings.Contains(text, "generated-image: .reasonix/attachments/generated-test.png") {
		t.Errorf("text %q missing the generated-image line", text)
	}
	if !strings.Contains(text, "minimax-image (MiniMax-H3-Image, 1024x1024)") {
		t.Errorf("text %q missing the connection header", text)
	}
	if len(images) != 0 || strings.Contains(text, generateImageTinyPNG) || !strings.Contains(text, "view_image <path>") {
		t.Errorf("want a text-only receipt with a view_image hint, got %d images and %q", len(images), text)
	}
	if len(savedRaw) == 0 || savedMime != "image/png" {
		t.Errorf("saved mime=%q raw=%d bytes", savedMime, len(savedRaw))
	}
}

// A2-shape happy path: OpenAI sync API with b64_json, through a relay-style
// base_url that already carries /v1.
func TestGenerateImageOpenAIEndToEnd(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/images/generations" || r.Method != http.MethodPost {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		var body struct {
			Model string `json:"model"`
			N     int    `json:"n"`
			Size  string `json:"size"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Model != "gpt-image-2" || body.N != 2 || body.Size != "1024x1536" {
			t.Errorf("request body = %+v", body)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
			{"b64_json": generateImageTinyPNG},
			{"b64_json": generateImageTinyPNG},
		}})
	}))
	defer srv.Close()
	for _, failed := range []int{0, 1, 2} {
		t.Run(fmt.Sprintf("%d_save_failures", failed), func(t *testing.T) {
			attempts := 0
			cfg := generateImageTestConfig(func(string, []byte) (string, error) {
				attempts++
				if attempts <= failed {
					return "", fmt.Errorf("save failed")
				}
				return fmt.Sprintf(".reasonix/attachments/generated-%d.png", attempts), nil
			})
			cfg.Providers = []config.ProviderEntry{{Name: "openai-image", BaseURL: srv.URL + "/v1", Model: "gpt-image-2", APIKeyEnv: "OPENAI_IMAGE_KEY", ModelOverrides: imageOutOverride("gpt-image-2")}}
			gi := NewGenerateImageTool(cfg).(tool.ImageTool)
			text, images, err := gi.ExecuteWithImages(context.Background(), argsJSON(t, map[string]any{"prompt": "a cat", "n": 2, "size": "1024x1536"}))
			if attempts != 2 || len(images) != 0 || strings.Contains(text, generateImageTinyPNG) {
				t.Fatalf("save attempts=%d, model images=%d, receipt=%q", attempts, len(images), text)
			}
			if failed == 2 {
				if err == nil || text != "" {
					t.Fatalf("all saves failed: text=%q err=%v", text, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := fmt.Sprintf("Generated %d image(s) via openai-image (gpt-image-2, 1024x1536):\n", 2-failed)
			for i := failed + 1; i <= 2; i++ {
				want += fmt.Sprintf("generated-image: .reasonix/attachments/generated-%d.png\n", i)
			}
			if text != want+"缩略图已渲染给用户；如需检查画面请 view_image <path>" {
				t.Errorf("unexpected generation receipt: %q", text)
			}
		})
	}
}

// A3: key rejection is a readable, key-free next-step error.
func TestGenerateImageKeyRejectedError(t *testing.T) {
	cfg := generateImageTestConfig(func(string, []byte) (string, error) { return ".reasonix/attachments/generated-test.png", nil })
	cfg.Providers = []config.ProviderEntry{{Name: "openai-image", BaseURL: "https://api.example.com", Model: "gpt-image-2", APIKeyEnv: "OPENAI_IMAGE_KEY", ModelOverrides: imageOutOverride("gpt-image-2")}}
	tool := NewGenerateImageTool(cfg)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"bad key sk-live-SECRET"}`))
	}))
	defer srv.Close()
	srvURLHost := srv.URL
	cfg.Providers[0].BaseURL = srvURLHost
	_, err := tool.Execute(context.Background(), argsJSON(t, map[string]any{"prompt": "a cat"}))
	if err == nil {
		t.Fatal("401 must error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "Settings") || !strings.Contains(msg, "update the key") {
		t.Errorf("error %q missing the update-key next step", msg)
	}
	if strings.Contains(msg, "sk-live-SECRET") {
		t.Errorf("error %q leaks the key value", msg)
	}
}

// A3: a failed MiniMax task surfaces fail_msg, not a raw JSON dump.
func TestGenerateImageMinimaxTaskFailed(t *testing.T) {
	cfg := generateImageTestConfig(func(string, []byte) (string, error) { return ".reasonix/attachments/generated-test.png", nil })
	cfg.Providers = []config.ProviderEntry{{Name: "minimax-image", BaseURL: "https://api.minimaxi.com", Model: "MiniMax-H3-Image", APIKeyEnv: "MINIMAX_IMAGE_KEY", ModelOverrides: imageOutOverride("MiniMax-H3-Image")}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_ = json.NewEncoder(w).Encode(map[string]any{"task_id": "task-9"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "failed", "fail_msg": "prompt blocked by content filter"})
	}))
	defer srv.Close()
	cfg.Providers[0].BaseURL = srv.URL
	tool := NewGenerateImageTool(cfg)
	_, err := tool.Execute(context.Background(), argsJSON(t, map[string]any{"prompt": "a cat"}))
	if err == nil {
		t.Fatal("failed task must error")
	}
	if !strings.Contains(err.Error(), "prompt blocked by content filter") {
		t.Errorf("error %q must carry the provider fail message", err)
	}
}

// A3: network failure names the proxy/base_url surface.
func TestGenerateImageNetworkError(t *testing.T) {
	cfg := generateImageTestConfig(func(string, []byte) (string, error) { return ".reasonix/attachments/generated-test.png", nil })
	cfg.Providers = []config.ProviderEntry{{Name: "openai-image", BaseURL: "http://127.0.0.1:1/v1", Model: "gpt-image-2", APIKeyEnv: "OPENAI_IMAGE_KEY", ModelOverrides: imageOutOverride("gpt-image-2")}}
	tool := NewGenerateImageTool(cfg)
	_, err := tool.Execute(context.Background(), argsJSON(t, map[string]any{"prompt": "a cat"}))
	if err == nil {
		t.Fatal("unroutable endpoint must error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "proxy") && !strings.Contains(msg, "base_url") {
		t.Errorf("error %q must point at the proxy/base_url surface", msg)
	}
}

func srvURL(r *http.Request) string { return "http://" + r.Host }
