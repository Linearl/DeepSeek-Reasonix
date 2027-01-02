package openai

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"reasonix/internal/provider"
)

func TestBuildRequestForwardsReasoningEffort(t *testing.T) {
	c := &client{model: "mimo-v2", effort: "high"}
	if got := c.buildRequest(provider.Request{}).ReasoningEffort; got != "high" {
		t.Errorf("ReasoningEffort = %q, want high", got)
	}

	b, err := json.Marshal((&client{model: "deepseek-v4"}).buildRequest(provider.Request{}))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "reasoning_effort") {
		t.Errorf("empty effort must be omitted from the payload: %s", b)
	}
}

func TestNewDeepSeekV4FlashForwardsLowEffort(t *testing.T) {
	p, err := New(provider.Config{
		Name:    "deepseek",
		BaseURL: "https://api.deepseek.com",
		Model:   "deepseek-v4-flash",
		APIKey:  "test",
		Extra: map[string]any{
			"effort":             "low",
			"reasoning_protocol": "deepseek",
		},
	})
	if err != nil {
		t.Fatalf("New Flash low: %v", err)
	}
	if got := p.(*client).buildRequest(provider.Request{}).ReasoningEffort; got != "low" {
		t.Fatalf("Flash reasoning_effort = %q, want low", got)
	}

	pro, err := New(provider.Config{
		Name:    "deepseek",
		BaseURL: "https://api.deepseek.com",
		Model:   "deepseek-v4-pro",
		APIKey:  "test",
		Extra: map[string]any{
			"effort":             "low",
			"reasoning_protocol": "deepseek",
		},
	})
	if err != nil {
		t.Fatalf("New Pro low: %v", err)
	}
	if got := pro.(*client).buildRequest(provider.Request{}).ReasoningEffort; got != "low" {
		t.Fatalf("Pro reasoning_effort = %q, want low", got)
	}

	custom, err := New(provider.Config{
		Name:    "custom-deepseek",
		BaseURL: "https://gateway.example.com/v1",
		Model:   "custom-flash",
		APIKey:  "test",
		Extra: map[string]any{
			"effort":             "low",
			"reasoning_protocol": "deepseek",
			"supported_efforts":  []string{"low", "high", "max"},
		},
	})
	if err != nil {
		t.Fatalf("New explicit custom low: %v", err)
	}
	if got := custom.(*client).buildRequest(provider.Request{}).ReasoningEffort; got != "low" {
		t.Fatalf("custom reasoning_effort = %q, want explicit low", got)
	}
}

func TestDeepSeekV4EffortAliasesRejected(t *testing.T) {
	for _, model := range []string{"deepseek-v4-flash", "deepseek-v4-pro", OfficialDeepSeekVisionModel} {
		for _, alias := range []string{"medium", "xhigh"} {
			_, err := New(provider.Config{BaseURL: "https://api.deepseek.com", Model: model, Extra: map[string]any{"effort": alias}})
			if err == nil {
				t.Fatalf("%s accepted undeclared %s", model, alias)
			}
		}
	}
}

func TestBuildRequestDeepSeekThinking(t *testing.T) {
	for _, tc := range []struct {
		name          string
		effort        string
		wantThinking  string
		wantReasoning string
	}{
		{name: "high", effort: "high", wantThinking: "enabled", wantReasoning: "high"},
		{name: "max", effort: "max", wantThinking: "enabled", wantReasoning: "max"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := (&client{model: "deepseek-v4", deepseek: true, effort: tc.effort}).buildRequest(provider.Request{})
			if req.Thinking == nil || req.Thinking.Type != tc.wantThinking {
				t.Fatalf("Thinking = %+v, want %q", req.Thinking, tc.wantThinking)
			}
			if req.ReasoningEffort != tc.wantReasoning {
				t.Fatalf("ReasoningEffort = %q, want %q", req.ReasoningEffort, tc.wantReasoning)
			}
		})
	}
}

// TestBuildRequestMiniMaxEffort covers the unified MiniMax wire shape
// (20261223): reasoning_effort carries the depth verbatim and thinking.type is
// never emitted; auto (empty effort) omits the field so the server default
// (max) applies. Every model on the hosts shares this shape.
func TestBuildRequestMiniMaxEffort(t *testing.T) {
	for _, tc := range []struct {
		name   string
		model  string
		effort string
		want   string
	}{
		{name: "auto-omits-field", model: "MiniMax-M3", effort: "", want: ""},
		{name: "low", model: "MiniMax-M3", effort: "low", want: "low"},
		{name: "medium", model: "MiniMax-M2.7", effort: "medium", want: "medium"},
		{name: "high", model: "MiniMax-M3", effort: "high", want: "high"},
		{name: "xhigh", model: "MiniMax-M3.1-Flash", effort: "xhigh", want: "xhigh"},
		{name: "max", model: "MiniMax-M4", effort: "max", want: "max"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := (&client{model: tc.model, minimax: true, effort: tc.effort}).buildRequest(provider.Request{})
			if req.Thinking != nil {
				t.Fatalf("MiniMax must not send thinking.type, got %+v", req.Thinking)
			}
			if req.ReasoningEffort != tc.want {
				t.Fatalf("ReasoningEffort = %q, want %q", req.ReasoningEffort, tc.want)
			}
		})
	}
}

// TestNewMiniMaxEffortValidation locks in the boot-time validation for the
// MiniMax path (unified 20261223): the whole model line-up takes
// low|medium|high|xhigh|max plus auto (empty); the retired binary
// adaptive/disabled spellings are rejected up front.
func TestNewMiniMaxEffortValidation(t *testing.T) {
	base := provider.Config{Name: "m3", BaseURL: "https://api.minimaxi.com/v1", Model: "MiniMax-M3", APIKey: "k"}
	for _, ok := range []string{"", "low", "medium", "high", "xhigh", "max"} {
		if _, err := New(withEffort(base, ok)); err != nil {
			t.Errorf("effort=%q should be accepted: %v", ok, err)
		}
	}
	for _, bad := range []string{"adaptive", "disabled", "turbo"} {
		if _, err := New(withEffort(base, bad)); err == nil {
			t.Errorf("effort=%q should be rejected", bad)
		}
	}
}

// TestNewMiniMaxSetsFlag is a smoke test for base-URL detection: the factory
// must set the `minimax` flag when the base URL points at api.minimaxi.com
// (with or without the /v1 suffix) so buildRequest picks the right wire shape.
func TestNewMiniMaxSetsFlag(t *testing.T) {
	for _, baseURL := range []string{
		"https://api.minimaxi.com/v1",
		"https://api.minimaxi.com",
	} {
		p, err := New(provider.Config{Name: "m3", BaseURL: baseURL, Model: "MiniMax-M3", APIKey: "k"})
		if err != nil {
			t.Fatalf("New(%q): %v", baseURL, err)
		}
		c := p.(*client)
		if !c.minimax {
			t.Errorf("minimax flag not set for baseURL=%q", baseURL)
		}
	}
}

// TestBuildRequestZhipuThinking covers the Zhipu GLM wire shape: thinking.type
// is enabled|disabled and reasoning_effort is never sent (the endpoint ignores
// it). Auto (empty effort) defaults to "enabled" — the GLM model default.
func TestBuildRequestZhipuThinking(t *testing.T) {
	for _, tc := range []struct {
		name          string
		effort        string
		wantThinking  string
		wantReasoning string
	}{
		{name: "auto-defaults-to-enabled", effort: "", wantThinking: "enabled", wantReasoning: ""},
		{name: "enabled", effort: "enabled", wantThinking: "enabled", wantReasoning: ""},
		{name: "disabled", effort: "disabled", wantThinking: "disabled", wantReasoning: ""},
		// GLM-5.2/5.3 expose a thinking on/off knob AND a reasoning strength
		// scale; a single affordance maps to the (thinking.type, reasoning_effort)
		// pair. Strength ≤ max goes through as reasoning_effort with thinking on.
		{name: "low", effort: "low", wantThinking: "enabled", wantReasoning: "low"},
		{name: "medium", effort: "medium", wantThinking: "enabled", wantReasoning: "medium"},
		{name: "high", effort: "high", wantThinking: "enabled", wantReasoning: "high"},
		{name: "max", effort: "max", wantThinking: "enabled", wantReasoning: "max"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := (&client{model: "glm-4.5-air", zhipu: true, effort: tc.effort}).buildRequest(provider.Request{})
			if req.Thinking == nil || req.Thinking.Type != tc.wantThinking {
				t.Fatalf("Thinking = %+v, want %q", req.Thinking, tc.wantThinking)
			}
			if req.ReasoningEffort != tc.wantReasoning {
				t.Fatalf("ReasoningEffort = %q, want %q", req.ReasoningEffort, tc.wantReasoning)
			}
		})
	}
}

// TestNewZhipuEffortValidation locks in boot-time validation for the Zhipu path.
// GLM-5.2/5.3 expose both a thinking on/off knob (thinking.type) and a reasoning
// strength scale (reasoning_effort), so a single affordance maps to the pair:
// strength levels must reach the factory intact, plus the binary off state.
func TestNewZhipuEffortValidation(t *testing.T) {
	base := provider.Config{Name: "glm", BaseURL: "https://open.bigmodel.cn/api/paas/v4", Model: "glm-4.5-air", APIKey: "k"}
	for _, ok := range []string{"", "auto", "enabled", "disabled", "low", "medium", "high", "max"} {
		if _, err := New(withEffort(base, ok)); err != nil {
			t.Errorf("effort=%q should be accepted: %v", ok, err)
		}
	}
	for _, bad := range []string{"adaptive", "xhigh", "none"} {
		if _, err := New(withEffort(base, bad)); err == nil {
			t.Errorf("effort=%q should be rejected", bad)
		}
	}
}

// TestNewZhipuSetsFlag is a smoke test for base-URL detection across both the
// China (bigmodel.cn) and international (z.ai) GLM endpoints.
func TestNewZhipuSetsFlag(t *testing.T) {
	for _, baseURL := range []string{
		"https://open.bigmodel.cn/api/paas/v4",
		"https://api.z.ai/api/paas/v4",
	} {
		p, err := New(provider.Config{Name: "glm", BaseURL: baseURL, Model: "glm-4.5-air", APIKey: "k"})
		if err != nil {
			t.Fatalf("New(%q): %v", baseURL, err)
		}
		if c := p.(*client); !c.zhipu {
			t.Errorf("zhipu flag not set for baseURL=%q", baseURL)
		}
	}
}

func TestNewExplicitGLMProtocolOnGateway(t *testing.T) {
	for _, tc := range []struct {
		effort string
		want   string
	}{
		{effort: "", want: "enabled"},
		{effort: "enabled", want: "enabled"},
		{effort: "disabled", want: "disabled"},
	} {
		p, err := New(provider.Config{
			Name:    "glm-gateway",
			BaseURL: "https://gateway.example.com/v1",
			Model:   "glm-5.2",
			APIKey:  "k",
			Extra: map[string]any{
				"reasoning_protocol": "glm",
				"effort":             tc.effort,
			},
		})
		if err != nil {
			t.Fatalf("New(explicit GLM, effort=%q): %v", tc.effort, err)
		}
		c := p.(*client)
		if !c.zhipu {
			t.Fatalf("explicit GLM protocol did not select GLM wire shape")
		}
		req := c.buildRequest(provider.Request{})
		if req.Thinking == nil || req.Thinking.Type != tc.want {
			t.Fatalf("effort=%q thinking = %+v, want %q", tc.effort, req.Thinking, tc.want)
		}
		if req.ReasoningEffort != "" {
			t.Fatalf("explicit GLM protocol sent reasoning_effort=%q", req.ReasoningEffort)
		}
	}
}

// TestBuildRequestGenericThinking covers the vendor-agnostic `thinking` config
// field on a provider we don't auto-detect: thinking.type is emitted as set, and
// an empty/unset field leaves thinking off the wire entirely.
func TestBuildRequestGenericThinking(t *testing.T) {
	for _, tc := range []struct {
		name     string
		thinking string
		wantType string // "" means no thinking field
	}{
		{name: "enabled", thinking: "enabled", wantType: "enabled"},
		{name: "disabled", thinking: "disabled", wantType: "disabled"},
		{name: "unset-omits", thinking: "", wantType: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := (&client{model: "some-model", thinkingType: tc.thinking}).buildRequest(provider.Request{})
			if tc.wantType == "" {
				if req.Thinking != nil {
					t.Fatalf("expected no thinking, got %+v", req.Thinking)
				}
				return
			}
			if req.Thinking == nil || req.Thinking.Type != tc.wantType {
				t.Fatalf("Thinking = %+v, want %q", req.Thinking, tc.wantType)
			}
		})
	}
}

// TestNewThinkingConfigParsing pins how the `thinking` config field is read:
// enabled|disabled are kept (case-insensitively), everything else is ignored so
// an unknown value can never break a request.
func TestNewThinkingConfigParsing(t *testing.T) {
	base := provider.Config{Name: "gen", BaseURL: "https://api.example.com/v1", Model: "x", APIKey: "k"}
	for in, want := range map[string]string{"enabled": "enabled", "DISABLED": "disabled", "adaptive": "", "garbage": "", "": ""} {
		cfg := base
		cfg.Extra = map[string]any{"thinking": in}
		p, err := New(cfg)
		if err != nil {
			t.Fatalf("New(thinking=%q): %v", in, err)
		}
		if got := p.(*client).thinkingType; got != want {
			t.Errorf("thinking=%q → thinkingType=%q, want %q", in, got, want)
		}
	}
}

func withEffort(c provider.Config, effort string) provider.Config {
	extra := c.Extra
	if extra == nil {
		extra = map[string]any{}
	} else {
		cp := make(map[string]any, len(extra)+1)
		maps.Copy(cp, extra)
		extra = cp
	}
	extra["effort"] = effort
	c.Extra = extra
	return c
}

func TestNewOllamaCloudReasoningEffort(t *testing.T) {
	p, err := New(provider.Config{Name: "ollama-cloud", BaseURL: "https://ollama.com/v1", Model: "nemotron-3-nano:30b", Extra: map[string]any{"effort": "max"}})
	if err != nil {
		t.Fatalf("New max: %v", err)
	}
	c := p.(*client)
	if got := c.buildRequest(provider.Request{}).ReasoningEffort; got != "max" {
		t.Fatalf("Ollama Cloud reasoning_effort = %q, want max", got)
	}

	p, err = New(provider.Config{Name: "ollama-cloud", BaseURL: "https://ollama.com/v1", Model: "nemotron-3-nano:30b", Extra: map[string]any{"effort": "none"}})
	if err != nil {
		t.Fatalf("New none: %v", err)
	}
	c = p.(*client)
	b, err := json.Marshal(c.buildRequest(provider.Request{}))
	if err != nil {
		t.Fatalf("marshal none: %v", err)
	}
	if strings.Contains(string(b), "reasoning_effort") {
		t.Fatalf("Ollama Cloud effort none must omit reasoning_effort: %s", b)
	}

	if _, err := New(provider.Config{Name: "ollama-cloud", BaseURL: "https://ollama.com/v1", Model: "nemotron-3-nano:30b", Extra: map[string]any{"effort": "ultra"}}); err == nil {
		t.Fatal("New invalid effort succeeded, want error")
	}
}

func TestNewDeepSeekThinkingDefaultsAndValidation(t *testing.T) {
	p, err := New(provider.Config{Name: "deepseek", BaseURL: "https://api.deepseek.com", Model: "deepseek-v4"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	c := p.(*client)
	if !c.deepseek || c.effort != "high" {
		t.Fatalf("deepseek=%v effort=%q, want true/high", c.deepseek, c.effort)
	}

	p, err = New(provider.Config{Name: "deepseek", BaseURL: "https://api.deepseek.com/v1", Model: "deepseek-v4", Extra: map[string]any{"effort": "max"}})
	if err != nil {
		t.Fatalf("New max: %v", err)
	}
	if got := p.(*client).effort; got != "max" {
		t.Fatalf("effort = %q, want max", got)
	}

	if _, err := New(provider.Config{Name: "deepseek", BaseURL: "https://api.deepseek.com", Model: "deepseek-v4", Extra: map[string]any{"effort": "medium"}}); err == nil {
		t.Fatal("New should reject invalid DeepSeek effort")
	}
	p, err = New(provider.Config{Name: "deepseek", BaseURL: "https://api.deepseek.com", Model: "deepseek-v4", Extra: map[string]any{"effort": "off"}})
	if err != nil {
		t.Fatalf("New should migrate retired effort=off, not reject it: %v", err)
	}
	if got := p.(*client).effort; got != "high" {
		t.Fatalf("retired effort=off should fall back to high, got %q", got)
	}
}

func TestNewReadsEffortFromConfig(t *testing.T) {
	p, err := New(provider.Config{
		Name:    "mimo",
		BaseURL: "https://api.example.com",
		Model:   "mimo-v2",
		Extra:   map[string]any{"effort": "medium", "supported_efforts": []string{"low", "medium", "high"}},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if got := p.(*client).effort; got != "medium" {
		t.Errorf("effort = %q, want medium", got)
	}
}
