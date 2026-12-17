// Package openai implements the OpenAI-compatible /chat/completions provider.
// It self-registers under the "openai" kind, so DeepSeek, MiMo, MiniMax-M3, and
// any other OpenAI-compatible endpoint are just config instances rather than
// code. Each instance picks the wire shape from its base URL:
//   - api.deepseek.com → emits thinking.type=enabled (DeepSeek-flavor CoT) plus
//     reasoning_effort as a depth hint.
//   - api.minimaxi.com / api.minimax.cn → M3 emits thinking.type=adaptive|
//     disabled (its binary knob) instead of reasoning_effort, since M3 has no
//     level scale; the effort-scale family — M3.1 (task 1031) and M4 (task
//     tl2028) — is the inverse: it emits reasoning_effort
//     low|medium|high|xhigh|max and never thinking.type, which it rejects.
//   - open.bigmodel.cn / api.z.ai (Zhipu GLM) → emits thinking.type=enabled|
//     disabled instead of reasoning_effort, which Zhipu silently ignores.
//   - api.longcat.chat → emits thinking.type=enabled|disabled and omits
//     reasoning_effort, matching LongCat's OpenAI-compatible API.
//   - ollama.com → accepts hosted Ollama Cloud's reasoning_effort scale,
//     including max, and omits the field for none/disabled.
//   - Kimi K3 preserves complete messages and uses max_completion_tokens.
//   - everything else (MiMo and other OpenAI-compatible gateways) uses the
//     vanilla reasoning_effort scale (low/medium/high), unless its config
//     declares a custom supported_efforts validation contract.
//
// See docs/REASONING_PROVIDERS.md for the per-backend protocol reference.
package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"reasonix/internal/netclient"
	"reasonix/internal/provider"
)

// defaultStreamIdleTimeout caps how long a started SSE stream may go without any
// bytes before it's treated as a dropped connection. A half-open TCP connection
// (e.g. a proxy switched mid-stream) sends no RST, so scanner.Scan() would block
// forever; this turns that hang into a recoverable error. Generous on purpose —
// live streams emit tokens/keepalives far more often. Stored per-client
// (client.idleTimeout) so a test can shorten it without a shared global that
// would race other streams' watchdogs.
const defaultStreamIdleTimeout = 300 * time.Second

// maxPrefixContinuations keeps automatic recovery bounded. A second length
// finish is surfaced through the existing truncation notice instead of opening
// an unbounded (and billable) continuation loop against the Beta endpoint.
const maxPrefixContinuations = 1

func init() {
	provider.RegisterReasoning("openai", ReasoningForConfig)
	provider.Register("openai", New)
}

// New builds an OpenAI-compatible provider from a resolved config.
func New(cfg provider.Config) (provider.Provider, error) {
	if cfg.BaseURL == "" {
		return nil, fmt.Errorf("openai: base_url is required for provider %q", cfg.Name)
	}
	if cfg.Model == "" {
		return nil, fmt.Errorf("openai: model is required for provider %q", cfg.Name)
	}
	name := cfg.Name
	if name == "" {
		name = "openai"
	}
	keyEnv, _ := cfg.Extra["api_key_env"].(string) // for actionable auth errors
	keySource, _ := cfg.Extra["api_key_source"].(string)
	// 任务1308: live re-auth hook — nil for custom assemblers, keeps today's
	// fixed build-time key behaviour.
	reauthFn, _ := cfg.Extra["reauth"].(func() (string, bool))
	effort, err := configuredEffort(cfg)
	if err != nil {
		return nil, err
	}
	if effort == "auto" {
		effort = ""
	}
	protocol, _ := cfg.Extra["reasoning_protocol"].(string)
	protocol = normalizeReasoningProtocol(protocol)
	kimiK3 := usesKimiK3Contract(protocol, cfg.BaseURL, cfg.Model)
	supportedEfforts, _ := cfg.Extra["supported_efforts"].([]string)
	// A meaningful explicit list is the endpoint's declared effort vocabulary;
	// auto remains implicit and is therefore ignored here.
	supportedEfforts, hasExplicitEfforts := reasoningEffortVocabulary(kimiK3, supportedEfforts)
	chatURL := resolveOpenAIChatURL(cfg.BaseURL, cfg.Extra)
	prefixChatURL := deepSeekPrefixChatURL(chatURL)
	headers, _ := cfg.Extra["headers"].(map[string]string)
	extraBody, _ := cfg.Extra["extra_body"].(map[string]any)
	vision, _ := cfg.Extra["vision"].(bool)
	// Task 1008: audio rides the same boot-injected flag. When the resolver
	// supplied ModelInfo it already folded the user's per-model override into
	// the modality set, so SupportsInput(audio) is the authority — mirroring
	// how vision re-derives from SupportsInput(image) below. tl1767: video
	// rides the same channel.
	audio, _ := cfg.Extra["audio"].(bool)
	video, _ := cfg.Extra["video"].(bool)
	officialDeepSeek := IsDeepSeek(cfg.BaseURL)
	modelInfo := provider.ModelInfo{ID: cfg.Model, InputModalities: []provider.ModelModality{provider.ModalityText}}
	if cfg.ModelInfo != nil {
		modelInfo = *cfg.ModelInfo
		modelInfo.ID = cfg.Model
	}
	if cfg.ModelInfo != nil {
		vision = modelInfo.SupportsInput(provider.ModalityImage)
		audio = modelInfo.SupportsInput(provider.ModalityAudio)
		video = modelInfo.SupportsInput(provider.ModalityVideo)
	}
	// Keep known text-only models blocked; unknown models use declared capability.
	vision = DeepSeekImageInputAllowed(officialDeepSeek, chatURL, cfg.Model, cfg.ModelInfo != nil, vision)
	// Rebuild the declared modality set from the final gates, preserving audio
	// and video: a vision-off model keeps its audio/video modalities (and vice
	// versa). The set is capability metadata only — it never reaches the wire
	// unless an attached payload needs it, so request bytes stay stable across
	// capability states.
	audioDeclared := modelInfo.SupportsInput(provider.ModalityAudio)
	videoDeclared := modelInfo.SupportsInput(provider.ModalityVideo)
	rebuilt := []provider.ModelModality{provider.ModalityText}
	if vision {
		rebuilt = append(rebuilt, provider.ModalityImage)
	}
	if audioDeclared {
		rebuilt = append(rebuilt, provider.ModalityAudio)
	}
	if videoDeclared {
		rebuilt = append(rebuilt, provider.ModalityVideo)
	}
	modelInfo.InputModalities = rebuilt
	visionDetail, _ := cfg.Extra["vision_detail"].(string)
	visionDetail = strings.ToLower(strings.TrimSpace(visionDetail))
	if visionDetail != "low" && visionDetail != "high" {
		visionDetail = "" // auto — omit the field
	}
	deepseek := protocol == "deepseek" || (protocol == "" && officialDeepSeek)
	maxOutputTokens, _ := cfg.Extra["max_output_tokens"].(int)
	deepseekV4Model := strings.EqualFold(strings.TrimSpace(cfg.Model), "deepseek-v4-flash") ||
		strings.EqualFold(strings.TrimSpace(cfg.Model), "deepseek-v4-pro") ||
		IsOfficialDeepSeekVisionModel(cfg.Model)
	minimax := protocol == "" && IsMiniMax(cfg.BaseURL)
	zhipu := protocol == "glm" || (protocol == "" && IsZhipu(cfg.BaseURL))
	longcat := protocol == "" && IsLongCat(cfg.BaseURL)
	ollamaCloud := protocol == "" && IsOllamaCloud(cfg.BaseURL)
	thinkingType := configuredThinkingType(cfg)
	switch {
	case protocol == "none":
		effort = ""
	case deepseek:
		if thinkingType == "disabled" {
			effort = ""
			break
		}
		if deepseekV4Model && !hasExplicitEfforts && (effort == "medium" || effort == "xhigh") {
			effort = "high"
		}
		switch effort {
		case "", "off": // "off" is a retired level (disabled thinking); fall back to the default depth
			effort = "high"
		case "disabled":
			if hasExplicitEfforts && !supportsEffort(supportedEfforts, effort) {
				return nil, fmt.Errorf("openai: provider %q: effort %q is not listed in supported_efforts: %v", name, effort, supportedEfforts)
			}
			// DeepSeek can turn thinking off too; route through thinking.type and
			// drop the depth hint so the wire carries thinking.type=disabled only.
			effort = ""
			thinkingType = "disabled"
		default:
			if hasExplicitEfforts {
				// A provider that declares supported_efforts defines the endpoint's
				// complete effort vocabulary. Honor that list for compatible DeepSeek
				// request shapes instead of applying the built-in official scale.
				if !supportsEffort(supportedEfforts, effort) {
					return nil, fmt.Errorf("openai: provider %q: effort %q is not listed in supported_efforts: %v", name, effort, supportedEfforts)
				}
				break
			}
			switch effort {
			case "low":
				if !deepseekV4Model {
					return nil, fmt.Errorf("openai: provider %q uses DeepSeek thinking; effort low requires deepseek-v4-flash, deepseek-v4-pro, deepseek-v4-flash-vision-exp, or explicit supported_efforts", name)
				}
			case "high", "max":
			default:
				return nil, fmt.Errorf("openai: provider %q uses DeepSeek thinking; effort must be low, high, max, or disabled", name)
			}
		}
	case minimax:
		effort = strings.ToLower(strings.TrimSpace(effort))
		if IsMiniMaxEffortScale(cfg.Model) {
			// Task 1031 (M3.1) / task tl2028 (M4): the effort-scale family
			// speaks reasoning_effort, not the M3 binary thinking knob.
			// "adaptive"/"disabled" would either be a no-op or a guaranteed
			// 400 (thinking.type=disabled: M3.1 error 2013, M4 "requires
			// adaptive thinking"), so they are rejected here at boot instead
			// of failing per-request.
			switch effort {
			case "": // auto — omit reasoning_effort; the model defaults to max
			case "low", "medium", "high", "xhigh", "max":
			default:
				return nil, fmt.Errorf("openai: provider %q uses MiniMax reasoning_effort; effort must be low, medium, high, xhigh, or max (thinking cannot be disabled on MiniMax M3.1/M4)", name)
			}
		} else {
			// The adapter capability admits only the binary M3 vocabulary.
			switch effort {
			case "": // auto — leave empty so the wire emits thinking.type=adaptive
			case "adaptive", "disabled":
			default:
				return nil, fmt.Errorf("openai: provider %q uses MiniMax thinking; effort must be adaptive or disabled", name)
			}
		}
	case zhipu:
		// Zhipu GLM gates chain-of-thought through `thinking.type`
		// (enabled|disabled) and silently ignores reasoning_effort, so /effort
		// mirrors that binary knob; "" preserves the default (thinking on).
		switch effort {
		case "", "auto", "enabled", "disabled", "low", "medium", "high", "max":
		default:
			return nil, fmt.Errorf("openai: provider %q uses Zhipu thinking; effort must be auto, disabled, low, medium, high, or max", name)
		}
	case longcat:
		// LongCat exposes a binary thinking knob on its OpenAI-compatible endpoint:
		// thinking.type=enabled|disabled. It documents reasoning text via
		// reasoning_content, but not the generic reasoning_effort scale.
		switch effort {
		case "", "enabled", "disabled":
		default:
			return nil, fmt.Errorf("openai: provider %q uses LongCat thinking; effort must be enabled or disabled", name)
		}
	case ollamaCloud:
		// Hosted Ollama Cloud uses top-level reasoning_effort. "none" and the
		// legacy/off aliases intentionally omit the field, which lets the model
		// run without thinking. Local Ollama is not auto-detected because its
		// model/version support varies.
		switch effort {
		case "", "none", "disabled", "off":
			effort = ""
		case "xhigh", "max":
			effort = "max"
		case "low", "medium", "high":
		default:
			return nil, fmt.Errorf("openai: provider %q uses Ollama Cloud thinking; effort must be none, low, medium, high, or max", name)
		}
	case protocol == "" && IsMiMo(cfg.BaseURL) && effort != "":
		// MiMo carries its own four-level reasoning_effort scale. The stored
		// value arrives already folded (normalizeMimoEffort: none/disabled/off→
		// none, minimal→low, xhigh/max/ultra→high), so the boot whitelist admits
		// none/low/medium/high; an explicit supported_efforts list overrides,
		// mirroring the generic case. Without this branch the generic OpenAI
		// enum rejected none and a persisted effort=none failed New even though
		// the resolved capability admits it (task 606's boot gate).
		if hasExplicitEfforts {
			if !supportsEffort(supportedEfforts, effort) {
				return nil, fmt.Errorf("openai: provider %q: effort %q is not listed in supported_efforts: %v", name, effort, supportedEfforts)
			}
			break
		}
		switch effort {
		case "none", "low", "medium", "high":
		default:
			return nil, fmt.Errorf("openai: provider %q uses MiMo thinking; effort must be none, low, medium, or high", name)
		}
	case effort != "":
		if hasExplicitEfforts {
			// Explicit endpoint metadata overrides the generic OpenAI enum and its
			// legacy max-to-high compatibility clamp.
			if !supportsEffort(supportedEfforts, effort) {
				return nil, fmt.Errorf("openai: provider %q: effort %q is not listed in supported_efforts: %v", name, effort, supportedEfforts)
			}
			break
		}
		// Non-DeepSeek backends use OpenAI's reasoning_effort scale by default.
		// tl1538: the built-in vocabulary is the documented union across model
		// generations (none|minimal|low|medium|high|xhigh|max) and passes
		// through verbatim — the legacy max-to-high clamp would silently
		// downgrade a persisted level the menu legitimately offers. A model
		// that rejects a depth is narrowed with a supported_efforts
		// declaration, which keeps its explicit-override branch above.
		switch effort {
		case "none", "minimal", "low", "medium", "high", "xhigh", "max":
		default:
			return nil, fmt.Errorf("openai: provider %q: effort must be none, minimal, low, medium, high, xhigh, or max", name)
		}
	}

	// max_output_tokens=0 on official DeepSeek omits the wire field so the
	// server uses its 384K ceiling. Effort only selects thinking depth.
	// Non-DeepSeek endpoints leave 0 as "unset / omit". Never compact_ratio.
	httpClient, err := newHTTPClient(cfg)
	if err != nil {
		return nil, fmt.Errorf("openai: network: %w", err)
	}
	return &client{
		identityHeaders: provider.NewClientIdentityHeaders(),
		reasoningState:  reasoningState{ollamaCloud: ollamaCloud, thinkingLocked: configuredThinkingType(cfg) == "disabled", reasoning: ReasoningForConfig(cfg)},
		name:            name,
		identity:        provider.RequestIdentity{Provider: name, DisplayName: cfg.DisplayName, Protocol: cfg.Protocol},
		apiKey:          cfg.APIKey,
		keyEnv:          keyEnv,
		keySource:       keySource,
		reauth:          reauthFn,
		baseURL:         strings.TrimRight(cfg.BaseURL, "/"),
		chatURL:         chatURL,
		prefixChatURL:   prefixChatURL,
		headers:         cleanCustomHeaders(headers),
		extraBody:       cleanExtraBody(extraBody),
		model:           deepSeekChatWireModel(chatURL, normalizeModelID(cfg.BaseURL, cfg.Model)),
		deepseek:        deepseek,
		minimax:         minimax,
		zhipu:           zhipu,
		longcat:         longcat,
		kimiK3:          kimiK3,
		mimo:            IsMiMo(cfg.BaseURL),
		thinkingType:    thinkingType,
		vision:          vision,
		audio:           audio,
		video:           video,
		videoWire:       video && zhipu, // tl1767 ADAPTER gate: only the Zhipu/GLM chat protocol has an evidenced video_url wire; everyone else textifies (fail-closed)
		modelInfo:       modelInfo,
		visionDetail:    visionDetail,
		maxOutputTokens: maxOutputTokens,
		effort:          effort,
		requestEfforts:  requestEffortVocabularyFor(cfg.BaseURL, cfg.Model, protocol, supportedEfforts), // task 354: MiMo probes its canonical four-level set; task 1031: M3.1 probes its reasoning_effort domain; task 1388: GLM's gate is protocol-scoped, so a protocol-declaring gateway probes the canonical set too.
		http:            httpClient,
		idleTimeout:     defaultStreamIdleTimeout,
		// The official OpenCode Go chat gateway 400s any message-level `name`
		// key on a tool result, so the MiMo #4711 backfill is suppressed
		// there. The helper matches the exact host+path whitelist (as
		// ApplyOpenCodeGoHeaders does), so look-alike hosts, plaintext URLs
		// and custom proxies keep the MiMo behaviour.
		dropToolMessageName: dropsToolMessageName(cfg.BaseURL),
	}, nil
}

// dropsToolMessageName reports whether baseURL is the official OpenCode Go chat
// route. That gateway rejects any message-level `name` key on a role=tool
// message ("name" is not supported by this endpoint) — the exact inverse of
// MiMo's #4711 requirement — so the key is suppressed on this route alone.
func dropsToolMessageName(baseURL string) bool {
	route, ok := provider.OfficialOpenCodeGoRoute("chat", baseURL)
	return ok && route == provider.OpenCodeGoRouteChat
}

func newHTTPClient(cfg provider.Config) (*http.Client, error) {
	if cfg.HTTPClient != nil {
		return cfg.HTTPClient, nil
	}
	spec, _ := cfg.Extra["proxy_spec"].(netclient.ProxySpec)
	// 任务1056-B: DialTimeout is config-driven only when the retry-budget lab
	// switch is on; off-state keeps the historical 30s.
	dialTimeout, forceDNSRefresh := provider.TransportTuning(cfg.Extra)
	client, err := netclient.NewHTTPClient(spec, netclient.TransportOptions{
		DialTimeout:           dialTimeout,
		KeepAlive:             30 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 300 * time.Second, // unified provider response-header idle guard
		ForceDNSRefresh:       forceDNSRefresh,
	})
	if err != nil {
		return nil, err
	}
	// 任务 tl1327 ①②③: every new TCP connection this client opens counts
	// against the process dial budget and feeds the outage breaker; idle
	// per-host connections survive between turns (keep-alive reuse).
	provider.GateHTTPClient(client)
	return client, nil
}

type client struct {
	identityHeaders http.Header
	reasoningState
	name            string
	identity        provider.RequestIdentity
	apiKey          string
	keyEnv          string // api_key_env name, surfaced in auth errors
	keySource       string // source of keyEnv, surfaced in auth errors
	baseURL         string
	chatURL         string
	prefixChatURL   string // official DeepSeek Beta endpoint; empty for custom gateways
	headers         map[string]string
	extraBody       map[string]any
	model           string
	http            *http.Client
	deepseek        bool
	minimax         bool   // true for api.minimaxi.com / api.minimax.cn — M3 emits its thinking knob, the M3.1/M4 effort-scale family emits reasoning_effort (task 1031, task tl2028)
	zhipu           bool   // true for Zhipu GLM (bigmodel.cn / z.ai) — gates thinking via thinking.type, ignores reasoning_effort
	longcat         bool   // true for LongCat — gates thinking via thinking.type, ignores reasoning_effort
	kimiK3          bool   // true for the explicit K3 protocol or kimi-k3 on Moonshot's direct API hosts
	mimo            bool   // true for MiMo — upgrades legacy tuple schemas to Draft 2020-12
	thinkingType    string // explicit `thinking` config override (enabled|disabled); "" = no override
	vision          bool   // model accepts image input — embed attached images as image_url parts
	audio           bool   // model accepts audio input (task 1008) — embed attached audio as input_audio parts
	video           bool   // model accepts video input (tl1767) — MODEL gate from the declared modality set
	videoWire       bool   // tl1767 ADAPTER gate: the endpoint's protocol can carry video (video_url) — off = project video to the fail-closed text placeholder
	modelInfo       provider.ModelInfo
	visionDetail    string        // image_url detail hint (low|high); "" = auto/omit
	maxOutputTokens int           // resolved total output budget; <=0 omits the optional field
	effort          string        // reasoning_effort for OpenAI; thinking.type for MiniMax; "" = auto/provider default
	requestEfforts  []string      // depth levels a request-scoped EffortOverride may take; empty = overrides ignored (task 334, #9866)
	idleTimeout     time.Duration // SSE stall watchdog window; defaultStreamIdleTimeout unless a test overrides
	authed          atomic.Bool   // a request has succeeded — gate transient-401 retry
	// 任务1308 (收窄于 831×1308 裁决): live credential re-auth, 401-event-driven
	// only. reauth re-reads the credential source (boot wires
	// config.RefreshProviderCredential); a swap of the build-time apiKey shares
	// keyMu with its reads so a concurrent send never observes a torn key.
	reauth func() (string, bool)
	keyMu  sync.Mutex
	// dropToolMessageName suppresses the message-level `name` key on role=tool
	// messages. Set only for the official OpenCode Go chat route, whose gateway
	// 400s that key ("name" is not supported by this endpoint) — the inverse of
	// the MiMo #4711 requirement, which must keep the key.
	dropToolMessageName bool
}

func (c *client) Name() string { return c.name }

func (c *client) ModelInfo() provider.ModelInfo {
	if c == nil {
		return provider.ModelInfo{}
	}
	info := c.modelInfo
	info.InputModalities = append([]provider.ModelModality(nil), info.InputModalities...)
	return info
}

func (c *client) RequiresToolCallReasoning() bool {
	if c == nil || c.thinkingType == "disabled" {
		return false
	}
	if c.deepseek {
		return true
	}
	// Generic OpenAI-compatible gateways can explicitly opt into the
	// DeepSeek-style replay contract with thinking=enabled (#7763/#7748).
	// GLM and Kimi K3 keep their broader round-trip policies.
	return !c.zhipu && !c.kimiK3 && c.thinkingType == "enabled"
}

func (c *client) AllowsEmptyReasoningFallback() bool {
	return c != nil && (c.RequiresToolCallReasoning() || c.glmThinkingEnabled())
}

func (c *client) RequiresReasoningRoundTrip() bool {
	return c != nil && (c.kimiK3 || c.glmThinkingEnabled())
}

func (c *client) WarnOnMissingToolCallReasoning() bool {
	return c.RequiresToolCallReasoning() && expectsDeepSeekToolCallReasoning(c.model, c.thinkingType)
}

func (c *client) glmThinkingEnabled() bool {
	if c == nil || !c.zhipu {
		return false
	}
	t := c.effort
	if c.thinkingType != "" {
		t = c.thinkingType
	}
	return t != "disabled"
}

func expectsDeepSeekToolCallReasoning(model, thinkingType string) bool {
	if strings.EqualFold(strings.TrimSpace(thinkingType), "enabled") {
		return true
	}
	model = strings.ToLower(strings.TrimSpace(model))
	return strings.Contains(model, "deepseek-v4-flash") ||
		strings.Contains(model, "deepseek-v4-pro") ||
		strings.Contains(model, "deepseek-v3.2") ||
		strings.Contains(model, "deepseek-reasoner") ||
		strings.Contains(model, "deepseek-r1")
}

func (c *client) MissingToolCallReasoningWarningIdentity() string {
	if c == nil {
		return ""
	}
	protocol := "openai"
	if c.deepseek {
		protocol = "deepseek"
	}
	return strings.Join([]string{
		"openai", strings.TrimSpace(c.name), strings.TrimSpace(c.baseURL),
		strings.TrimSpace(c.model), protocol, strings.TrimSpace(c.thinkingType), strings.TrimSpace(c.effort),
	}, "\x00")
}

func (c *client) sendOpts() provider.SendOptions {
	return provider.BuildSendOptions(c.name, c.identity, c.keyEnv, c.keySource, c.currentAPIKey() != "", c.authed.Load(), c.refreshCredential)
}

// currentAPIKey returns the request key under the re-auth lock (任务1308):
// refreshCredential may swap it between sends.
func (c *client) currentAPIKey() string {
	if c == nil {
		return ""
	}
	c.keyMu.Lock()
	defer c.keyMu.Unlock()
	return c.apiKey
}

// refreshCredential re-reads the credential source (任务1308, 收窄于 831×1308
// 裁决): SendWithRetry calls it exactly once, and only after the cached key
// was actually rejected with a 401 — the re-auth self-heal path. There is no
// proactive refresh: a running turn keeps the boot-accepted snapshot's key
// until the turn ends (配置变更轮内冻结), so an externally rotated credential
// is picked up on the 401 it causes, never speculatively. Reports whether the
// key changed; key material never leaves the client.
func (c *client) refreshCredential() bool {
	if c == nil || c.reauth == nil {
		return false
	}
	c.keyMu.Lock()
	defer c.keyMu.Unlock()
	key, ok := c.reauth()
	if !ok || key == "" || key == c.apiKey {
		return false
	}
	c.apiKey = key
	return true
}

func normalizeReasoningProtocol(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "deepseek", "glm", "kimi-k3", "openai", "none":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return ""
	}
}

func cleanCustomHeaders(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for rawName, rawValue := range in {
		name := strings.TrimSpace(rawName)
		value := strings.TrimSpace(rawValue)
		if name == "" || value == "" || reservedCustomHeader(name) {
			continue
		}
		out[name] = value
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func applyCustomHeaders(h http.Header, headers map[string]string) {
	for name, value := range cleanCustomHeaders(headers) {
		h.Set(name, value)
	}
}

func applyAPIKeyHeader(h http.Header, baseURL, apiKey string) {
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return
	}
	if IsMiMo(baseURL) {
		h.Set("api-key", apiKey)
		return
	}
	h.Set("Authorization", "Bearer "+apiKey)
}

func cleanExtraBody(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for rawName, value := range in {
		name := strings.TrimSpace(rawName)
		if name == "" || reservedExtraBodyField(name) {
			continue
		}
		out[name] = value
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func reservedExtraBodyField(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "model", "messages", "tools", "stream", "stream_options", "temperature", "max_tokens", "max_completion_tokens", "max_output_tokens", "reasoning_effort", "thinking":
		return true
	default:
		return false
	}
}

func reservedCustomHeader(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "authorization", "content-type", "accept", "host":
		return true
	default:
		return false
	}
}

// bufPool reuses byte buffers for JSON-marshalled request bodies. Each turn
// allocates a buffer, marshals the request, and sends it — pooling avoids the
// GC churn from repeated alloc/free of ~10-100KB buffers. The pool is
// provider-level (not global) so OpenAI and Anthropic don't compete.
var bufPool = sync.Pool{
	New: func() any { return new(bytes.Buffer) },
}

func (c *client) Stream(ctx context.Context, req provider.Request) (<-chan provider.Chunk, error) {
	if err := c.reasoning.Validate(c.model, req.EffortOverride); err != nil && !c.admitsGLMStrengthOverride(req.EffortOverride) {
		return nil, err
	}
	// Task 1008: audio bytes reaching an audio-disabled model (model switch on
	// a history that carries attachments, or direct message construction) must
	// fail loudly here instead of silently dropping the payload or 400ing
	// opaquely at the endpoint.
	if !c.audio {
		if err := provider.RejectAudioIfPresent(c.name, c.model, "audio input is not enabled for this model", req.Messages); err != nil {
			return nil, err
		}
	}
	stream, err := c.openStream(ctx, c.chatURL, c.buildRequest(req), req.Tools)
	if err != nil {
		return nil, err
	}
	if c.prefixChatURL == "" {
		return stream, nil
	}

	out := make(chan provider.Chunk)
	go c.streamWithPrefixContinuation(ctx, req, stream, out)
	return out, nil
}

func (c *client) openStream(ctx context.Context, targetURL string, wireReq chatRequest, tools []provider.ToolSchema) (<-chan provider.Chunk, error) {
	requestCtx := provider.WithRequestAttemptCounter(ctx)
	buf := bufPool.Get().(*bytes.Buffer)
	buf.Reset()
	if err := json.NewEncoder(buf).Encode(wireReq); err != nil {
		bufPool.Put(buf)
		return nil, fmt.Errorf("%s: marshal request: %w", c.name, err)
	}
	body := make([]byte, buf.Len())
	copy(body, buf.Bytes())
	bufPool.Put(buf)

	newReq := func(ctx context.Context) (*http.Request, error) {
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		httpReq.Header.Set("Content-Type", "application/json")
		applyAPIKeyHeader(httpReq.Header, c.baseURL, c.currentAPIKey())
		httpReq.Header.Set("Accept", "text/event-stream")
		applyCustomHeaders(httpReq.Header, c.headers)
		provider.ApplyOpenCodeGoHeaders(httpReq, c.baseURL, c.identityHeaders)
		return httpReq, nil
	}
	resp, err := provider.SendWithRetry(requestCtx, c.http, c.sendOpts(), newReq)
	if err != nil {
		// Task 470: an opaque 400 on a request that carried data-URL images is
		// the signature of endpoints that accept image parts only as public
		// http(s) URLs (measured on MiMo). Annotate while the wire request is
		// still in hand — the response body never names the image.
		return nil, provider.AnnotateInlineImageRejection(provider.AnnotateToolSchemaError(err, tools), requestHasInlineDataImages(wireReq))
	}
	c.authed.Store(true)

	out := make(chan provider.Chunk)
	// Body-phase stream cuts surface as StreamInterruptedError so the Agent
	// can replay the exact frozen request. Connection+header retries stay in
	// SendWithRetry; providers must not stack a second body-retry budget.
	go c.streamOnce(requestCtx, resp, out)
	return out, nil
}

// streamWithPrefixContinuation makes a DeepSeek Beta continuation look like one
// ordinary provider stream. Text/reasoning stays live, while usage is folded
// across both requests so cost and cache accounting remain truthful. If the
// Beta request fails before emitting anything, the original truncated response
// is kept and its finish_reason=length reaches the agent's existing warning.
func (c *client) streamWithPrefixContinuation(ctx context.Context, req provider.Request, current <-chan provider.Chunk, out chan<- provider.Chunk) {
	defer close(out)

	var fullText, fullReasoning strings.Builder
	var totalUsage *provider.Usage
	continuations := 0

	for {
		var currentUsage *provider.Usage
		currentHadTool := false
		currentEmitted := false

		for chunk := range current {
			switch chunk.Type {
			case provider.ChunkText:
				fullText.WriteString(chunk.Text)
				currentEmitted = currentEmitted || chunk.Text != ""
				if !sendChunk(ctx, out, chunk) {
					return
				}
			case provider.ChunkReasoning:
				fullReasoning.WriteString(chunk.Text)
				currentEmitted = currentEmitted || chunk.Text != ""
				if !sendChunk(ctx, out, chunk) {
					return
				}
			case provider.ChunkToolCallStart, provider.ChunkToolCallArgsDelta, provider.ChunkToolCall:
				currentHadTool = true
				currentEmitted = true
				if !sendChunk(ctx, out, chunk) {
					return
				}
			case provider.ChunkUsage:
				currentUsage = mergeUsage(currentUsage, chunk.Usage, false)
			case provider.ChunkDone:
				// The wrapper emits one final Done after any continuation.
			case provider.ChunkError:
				// A Beta failure before any continuation bytes is a safe fallback:
				// the already-streamed first response remains visible and its
				// length finish reason triggers the normal truncation warning.
				if continuations > 0 && !currentEmitted && ctx.Err() == nil {
					emitUsageAndDone(ctx, out, totalUsage)
					return
				}
				_ = sendChunk(ctx, out, chunk)
				return
			default:
				if !sendChunk(ctx, out, chunk) {
					return
				}
			}
		}

		totalUsage = mergeUsage(totalUsage, currentUsage, true)
		if continuations >= maxPrefixContinuations ||
			currentUsage == nil || currentUsage.FinishReason != "length" ||
			currentHadTool ||
			(fullText.Len() == 0 && (c.thinkingType == "disabled" || fullReasoning.Len() == 0)) {
			emitUsageAndDone(ctx, out, totalUsage)
			return
		}

		prefixReq := c.buildPrefixRequest(req, fullText.String(), fullReasoning.String())
		next, err := c.openStream(ctx, c.prefixChatURL, prefixReq, req.Tools)
		if err != nil {
			emitUsageAndDone(ctx, out, totalUsage)
			return
		}
		continuations++
		current = next
	}
}

func emitUsageAndDone(ctx context.Context, out chan<- provider.Chunk, usage *provider.Usage) {
	if usage != nil && !sendChunk(ctx, out, provider.Chunk{Type: provider.ChunkUsage, Usage: usage}) {
		return
	}
	_ = sendChunk(ctx, out, provider.Chunk{Type: provider.ChunkDone})
}

// mergeUsage folds token counters. countRequests is false for multiple usage
// chunks from one HTTP stream (keep its request count), and true when combining
// distinct prefix-continuation requests (sum their request counts).
func mergeUsage(total, next *provider.Usage, countRequests bool) *provider.Usage {
	if next == nil {
		return total
	}
	if total == nil {
		clone := *next
		return &clone
	}
	totalRequests := usageRequestCount(total)
	nextRequests := usageRequestCount(next)
	total.PromptTokens += next.PromptTokens
	total.CompletionTokens += next.CompletionTokens
	total.TotalTokens += next.TotalTokens
	total.CacheHitTokens += next.CacheHitTokens
	total.CacheMissTokens += next.CacheMissTokens
	total.CacheWriteTokens += next.CacheWriteTokens
	total.CacheWriteBilledTokens += next.CacheWriteBilledTokens
	total.ReasoningTokens += next.ReasoningTokens
	if countRequests {
		total.RequestCount = totalRequests + nextRequests
	} else if nextRequests > totalRequests {
		total.RequestCount = nextRequests
	} else {
		total.RequestCount = totalRequests
	}
	total.FinishReason = next.FinishReason
	return total
}

func usageRequestCount(usage *provider.Usage) int {
	if usage != nil && usage.RequestCount > 0 {
		return usage.RequestCount
	}
	return 1
}

// streamOnce drives a single body read. Mid-stream transport cuts become
// StreamInterruptedError so the Agent can commit-or-replay; providers no longer
// replay the body themselves (that would stack retry budgets with the Agent).
func (c *client) streamOnce(ctx context.Context, resp *http.Response, out chan<- provider.Chunk) {
	defer close(out)
	_, err := c.readStream(ctx, resp, out)
	if err == nil {
		return
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		sendChunk(ctx, out, provider.Chunk{Type: provider.ChunkError, Err: err})
		return
	}
	// 任务929 S1: every body-phase cut that is not a cancellation becomes a
	// StreamInterruptedError carrying a fixed reason — the same contract the
	// anthropic (streamScanEndError) and responses readers already honour.
	// The old `IsConnReset`-only gate left the gateway's HTTP/2
	// RST_STREAM(INTERNAL_ERROR) and a clean-FIN cut as bare errors, so the
	// reason came from the text fallback and the diagnostics payload flattened
	// a deterministic gateway rejection into an idle-proxy drop. readStream
	// already labels the stall and clean-FIN shapes explicitly; classify the
	// rest (scanner/transport failures) here.
	if !provider.IsStreamInterrupted(err) {
		err = provider.StreamInterrupt(err, provider.ClassifyStreamInterrupt(err))
	}
	sendChunk(ctx, out, provider.Chunk{Type: provider.ChunkError, Err: err})
}

func sendChunk(ctx context.Context, out chan<- provider.Chunk, chunk provider.Chunk) bool {
	select {
	case out <- chunk:
		return true
	default:
	}
	select {
	case <-ctx.Done():
		return false
	case out <- chunk:
		return true
	}
}

func (c *client) buildRequest(req provider.Request) chatRequest {
	// Repair tool-call pairing before sending: an interrupted/resumed history can
	// carry an assistant tool_calls turn whose results never landed, which DeepSeek
	// rejects with a 400 ("must be followed by tool messages …").
	src := provider.SanitizeToolPairing(req.Messages)
	msgs := make([]chatMessage, 0, len(src))
	// Images returned by tool calls can't ride in the tool message itself — the
	// OpenAI API accepts only text content parts under role "tool" — so they are
	// carried by a synthetic user message injected after the turn's full run of
	// tool results, before the next non-tool message (splitting a tool-result
	// run would break the API's tool-call pairing validation).
	var pendingToolImages []string
	flushToolImages := func() {
		if len(pendingToolImages) == 0 {
			return
		}
		msgs = append(msgs, chatMessage{
			Role:    "user",
			Content: imageContentParts("Images returned by the preceding tool call(s):", pendingToolImages, c.visionDetail),
		})
		pendingToolImages = nil
	}
	for _, m := range src {
		if m.Role != provider.RoleTool {
			flushToolImages()
		}
		cm := chatMessage{
			Role:       string(m.Role),
			ToolCallID: m.ToolCallID,
		}
		if m.Role == provider.RoleTool && !c.dropToolMessageName {
			// Always send the tool message's name, even when empty: strict
			// backends (MiMo) 400 a tool result without the key (#4711).
			// The official OpenCode Go chat gateway is the opposite: any
			// message-level `name` key 400s with `"name" is not supported by
			// this endpoint`, so that route omits the key entirely.
			// tool_calls[].function.name below is unaffected — it is required.
			name := m.Name
			cm.Name = &name
		}
		// DeepSeek thinking mode requires provider reasoning to survive every
		// assistant history turn when tools are in use, including plain turns.
		// Tool turns with lost reasoning still get an explicit empty key: the API
		// accepts it, while omitting the key produces a 400. Preserve non-empty
		// reasoning even when the current round has since disabled thinking.
		if m.Role == provider.RoleAssistant {
			switch {
			case c.kimiK3 && (m.ReasoningContent != "" || len(m.ToolCalls) > 0):
				// Kimi K3 requires the complete assistant message on multi-turn
				// and tool-call requests, including provider-issued reasoning.
				cm.ReasoningContent = &m.ReasoningContent
			case (c.deepseek || c.RequiresToolCallReasoning()) && hasReasoningOrToolCall(m):
				if c.RequiresToolCallReasoning() || m.ReasoningContent != "" {
					cm.ReasoningContent = &m.ReasoningContent
				}
			case c.zhipu && (m.ReasoningContent != "" || (c.glmThinkingEnabled() && len(m.ToolCalls) > 0)):
				// GLM interleaved and preserved thinking require provider-issued
				// reasoning unchanged. Coding Plan includes the field on tool turns
				// even when empty; preserve non-empty history after disabling too.
				cm.ReasoningContent = &m.ReasoningContent
			}
		}
		for _, tc := range m.ToolCalls {
			wire := chatToolCall{ID: tc.ID, Type: "function"}
			wire.Function.Name = tc.Name
			wire.Function.Arguments = tc.Arguments
			if tc.ThoughtSignature != "" && usesGeminiThoughtSignatures(c.baseURL, c.model) {
				// Gemini's current OpenAI compatibility schema carries the
				// opaque signature beside the function payload. Keep the
				// legacy function.thought_signature field decode-only below so
				// older gateways remain readable without sending an unknown
				// function parameter to current Google endpoints.
				wire.ExtraContent = &chatToolCallExtraContent{}
				wire.ExtraContent.Google.ThoughtSignature = tc.ThoughtSignature
			}
			cm.ToolCalls = append(cm.ToolCalls, wire)
		}
		switch {
		// Task 1008: audio-bearing user turns get an array part even without
		// images; tl1767 extends the same branch to video (the two fields are
		// independent gates on one user-turn content shape). The branch fires
		// only when m.Audio or m.Video is non-empty, so every audio-free and
		// video-free message keeps the exact historical byte shape below.
		case m.Role == provider.RoleUser && (len(m.Audio) > 0 || len(m.Video) > 0):
			var parts []chatContentPart
			if c.vision && len(m.Images) > 0 {
				parts = imageContentParts(m.Content, m.Images, c.visionDetail)
			} else if m.Content != "" {
				parts = append(parts, chatContentPart{Type: "text", Text: m.Content})
			}
			parts = append(parts, audioContentParts(m.Audio)...)
			parts = append(parts, c.videoContentParts(m.Video)...)
			cm.Content = parts
		case c.vision && m.Role == provider.RoleUser && len(m.Images) > 0:
			cm.Content = imageContentParts(m.Content, m.Images, c.visionDetail)
		case m.Role != provider.RoleAssistant || len(cm.ToolCalls) == 0 || m.Content != "":
			cm.Content = m.Content
		}
		msgs = append(msgs, cm)
		if c.vision && m.Role == provider.RoleTool {
			pendingToolImages = append(pendingToolImages, m.Images...)
		}
	}
	flushToolImages()

	tools := encodeChatTools(req, c.mimo)

	maxOutputTokens := req.MaxTokens
	if maxOutputTokens == 0 {
		maxOutputTokens = c.maxOutputTokens
	}
	if maxOutputTokens < 0 {
		maxOutputTokens = 0
	}
	out := chatRequest{
		Model:           c.model,
		Messages:        msgs,
		Tools:           tools,
		Stream:          true,
		StreamOptions:   &streamOptions{IncludeUsage: true},
		Temperature:     req.Temperature,
		MaxTokens:       maxOutputTokens,
		ReasoningEffort: kimiK3ReasoningEffort(c.kimiK3, c.requestEffort(req)),
		ExtraBody:       c.extraBody,
	}
	c.applyReasoning(&out, req)
	return out
}

func (c *client) buildPrefixRequest(req provider.Request, content, reasoning string) chatRequest {
	out := c.buildRequest(req)
	prefix := chatMessage{Role: "assistant", Content: content, Prefix: true}
	if c.deepseek && c.thinkingType != "disabled" {
		prefix.ReasoningContent = &reasoning
	}
	out.Messages = append(out.Messages, prefix)
	return out
}

// readStream parses one SSE response into chunks: text deltas stream live,
// tool-call fragments accumulate by index and emit complete on [DONE], and a
// ChunkToolCallStart fires the moment a call's name is known. It returns whether
// any model output was forwarded (so the caller can decide a replay is safe) and
// the first fatal error — a nil error means the stream reached [DONE].
func (c *client) readStream(ctx context.Context, resp *http.Response, out chan<- provider.Chunk) (emitted bool, _ error) {
	defer resp.Body.Close()

	// Close the response body when the context is canceled (user interrupt) or the
	// stream stalls past c.idleTimeout, so scanner.Scan() unblocks instead of
	// hanging on a half-open connection. done lets the watchdog exit on a normal
	// return — otherwise it outlives the call and blocks forever on a non-cancellable
	// context whose Done() is nil. The watchdog owns the timer; the read loop only
	// pings the buffered activity channel, so there's no Timer.Reset race.
	idleTimeout := c.idleTimeout
	if idleTimeout <= 0 { // zero-value client (constructed without New)
		idleTimeout = defaultStreamIdleTimeout
	}
	done := make(chan struct{})
	defer close(done)
	activity := make(chan struct{}, 1)
	var stalled atomic.Bool
	go func() {
		idle := time.NewTimer(idleTimeout)
		defer idle.Stop()
		for {
			select {
			case <-ctx.Done():
				resp.Body.Close()
				return
			case <-idle.C:
				stalled.Store(true)
				resp.Body.Close()
				return
			case <-activity:
				if !idle.Stop() {
					select {
					case <-idle.C:
					default:
					}
				}
				idle.Reset(idleTimeout)
			case <-done:
				return
			}
		}
	}()

	acc := map[int]*provider.ToolCall{}
	started := map[int]bool{}
	argBucket := map[int]int{}
	var order []int
	// Index-less delta routing (tl2321). Some gateways omit the tool-call
	// index entirely; the id is then the only discriminator between
	// parallel calls. Implicit buckets allocate keys above the highest
	// explicit index seen so the two shapes never collide, in arrival
	// order so the final assembly (sort.Ints) preserves stream order.
	implicitNext := 0
	implicitKey := 0
	haveImplicit := false
	implicitByID := map[string]int{}
	var lastFinishReason string
	var sawDone bool
	var think thinkSplitter

	scanner := provider.NewStreamScanner(resp.Body, 1024*1024)

	for scanner.Scan() {
		select { // ping the idle watchdog; non-blocking so a full buffer is fine
		case activity <- struct{}{}:
		default:
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" || !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			sawDone = true
			break
		}
		if data == "" {
			continue
		}

		var sr streamResponse
		if err := json.Unmarshal([]byte(data), &sr); err != nil {
			return emitted, scanner.DecodeError(c.name, data, err)
		}
		if sr.Error != nil {
			return emitted, fmt.Errorf("%s: %s", c.name, sr.Error.Message)
		}
		if len(sr.Choices) > 0 && sr.Choices[0].FinishReason != nil && *sr.Choices[0].FinishReason != "" {
			lastFinishReason = *sr.Choices[0].FinishReason
		}
		if sr.Usage != nil {
			u := normaliseUsage(sr.Usage)
			u.FinishReason = lastFinishReason
			provider.ApplyRequestAttemptCount(ctx, u)
			emitted = true
			if !sendChunk(ctx, out, provider.Chunk{Type: provider.ChunkUsage, Usage: u}) {
				return emitted, ctx.Err()
			}
		}
		if len(sr.Choices) == 0 {
			continue
		}

		delta := sr.Choices[0].Delta
		if sent, err := emitChatReasoning(ctx, out, delta.ReasoningContent, delta.Reasoning); err != nil {
			return emitted, err
		} else {
			emitted = emitted || sent
		}

		if delta.Content != "" {
			r, txt := think.push(delta.Content)
			if r != "" {
				emitted = true
				if !sendChunk(ctx, out, provider.Chunk{Type: provider.ChunkReasoning, Text: r}) {
					return emitted, ctx.Err()
				}
			}
			if txt != "" {
				emitted = true
				if !sendChunk(ctx, out, provider.Chunk{Type: provider.ChunkText, Text: txt}) {
					return emitted, ctx.Err()
				}
			}
		}
		for _, tc := range delta.ToolCalls {
			var key int
			if tc.Index != nil {
				key = *tc.Index
				if key >= implicitNext {
					implicitNext = key + 1
				}
			} else {
				// Index absent: route by id — a known id resumes its bucket,
				// an unseen id starts a new parallel call. An id-less delta
				// continues the current implicit bucket; when the current one
				// is still id-less, an arriving id claims it (late fill)
				// instead of splitting.
				if !haveImplicit {
					haveImplicit = true
					implicitKey = implicitNext
					implicitNext++
					if tc.ID != "" {
						implicitByID[tc.ID] = implicitKey
					}
				} else if tc.ID != "" {
					if k, ok := implicitByID[tc.ID]; ok {
						implicitKey = k
					} else if acc[implicitKey].ID == "" {
						implicitByID[tc.ID] = implicitKey
					} else {
						implicitKey = implicitNext
						implicitNext++
						implicitByID[tc.ID] = implicitKey
					}
				}
				key = implicitKey
			}
			cur, ok := acc[key]
			if !ok {
				cur = &provider.ToolCall{}
				acc[key] = cur
				order = append(order, key)
			}
			if tc.ID != "" {
				cur.ID = tc.ID
			}
			if tc.Function.Name != "" {
				cur.Name = tc.Function.Name
			}
			cur.Arguments += tc.Function.Arguments
			thoughtSignature := ""
			if tc.ExtraContent != nil {
				thoughtSignature = tc.ExtraContent.Google.ThoughtSignature
			}
			if thoughtSignature == "" {
				// Early Gemini OpenAI-compatible responses placed the field in
				// function. Accept that shape when replaying older sessions and
				// when talking to compatibility gateways that still emit it.
				thoughtSignature = tc.Function.ThoughtSignature
			}
			if thoughtSignature != "" {
				cur.ThoughtSignature = thoughtSignature
			}
			// Signal the call's start the moment its name is known, so a frontend
			// can show the tool card immediately rather than only after its
			// (possibly large) arguments finish streaming.
			if !started[key] && cur.Name != "" {
				started[key] = true
				emitted = true
				if !sendChunk(ctx, out, provider.Chunk{Type: provider.ChunkToolCallStart, ToolCall: &provider.ToolCall{ID: cur.ID, Name: cur.Name}}) {
					return emitted, ctx.Err()
				}
			}
			// Progress ticks while a large argument payload streams (a 30KB
			// write_file body can take a minute-plus): one chunk per 2KB bucket
			// so the consumer can show liveness without per-delta spam.
			if started[key] {
				if bucket := len(cur.Arguments) / 2048; bucket > argBucket[key] {
					argBucket[key] = bucket
					emitted = true
					if !sendChunk(ctx, out, provider.Chunk{Type: provider.ChunkToolCallArgsDelta, ToolCall: &provider.ToolCall{ID: cur.ID, Name: cur.Name}, ArgChars: len(cur.Arguments), ArgsPreview: provider.ArgsPreviewExcerpt(cur.Arguments)}) {
						return emitted, ctx.Err()
					}
				}
			}
		}
	}

	if err := ctx.Err(); err != nil {
		return emitted, err
	}
	if stalled.Load() {
		// Idle stall is a body-phase cut: wrap so the Agent can replay the
		// frozen request. Providers no longer reconnect here. 任务929 S1: the
		// reason is attached at the source (anthropic stream_eof.go parity) —
		// a bare io.ErrUnexpectedEOF wrapper read as connect/premature_eof and
		// the notice layer could not name the idle watchdog.
		return emitted, provider.StreamInterrupt(
			fmt.Errorf("%s: stream stalled — no data for %s, connection likely dropped: %w", c.name, idleTimeout, io.ErrUnexpectedEOF),
			provider.StreamInterruptIdleTimeout)
	}
	if err := scanner.Err(); err != nil {
		return emitted, fmt.Errorf("%s: read stream: %w", c.name, err)
	}
	// A proxy that idle-closes with a clean FIN ends the scan with no error. Without
	// this check the turn would be committed as complete — including half-streamed
	// tool-call arguments, which then 400 on every replay (#3953). OpenAI Chat
	// accepts either [DONE] or a legal finish_reason as a complete terminal.
	// 任务929 S1: labelled here too — the clean-FIN cut and the gateway's
	// INTERNAL_ERROR must not collapse into one another downstream.
	if !sawDone && lastFinishReason == "" {
		return emitted, provider.StreamInterrupt(
			fmt.Errorf("%s: stream ended before completion: %w", c.name, io.ErrUnexpectedEOF),
			provider.StreamInterruptPrematureEOF)
	}

	if r, txt := think.flush(); r != "" || txt != "" {
		if r != "" {
			if !sendChunk(ctx, out, provider.Chunk{Type: provider.ChunkReasoning, Text: r}) {
				return emitted, ctx.Err()
			}
		}
		if txt != "" {
			if !sendChunk(ctx, out, provider.Chunk{Type: provider.ChunkText, Text: txt}) {
				return emitted, ctx.Err()
			}
		}
	}

	sort.Ints(order)
	for _, idx := range order {
		tc := acc[idx]
		if tc.ID == "" {
			// Some OpenAI-compatible gateways stream tool calls by index with no id.
			// Synthesize a stable one so the result can be paired back to its call —
			// an empty tool_call_id collapses multi-tool turns downstream.
			tc.ID = fmt.Sprintf("call_%d", idx)
		}
		if !sendChunk(ctx, out, provider.Chunk{Type: provider.ChunkToolCall, ToolCall: tc}) {
			return emitted, ctx.Err()
		}
	}
	if !sendChunk(ctx, out, provider.Chunk{Type: provider.ChunkDone}) {
		return emitted, ctx.Err()
	}
	return emitted, nil
}

// normaliseUsage folds the cache shapes used by OpenAI-compatible providers into
// a single Usage. DeepSeek reports prompt_cache_{hit,miss}_tokens at the top of
// usage; OpenAI and MiMo put cache hits under prompt_tokens_details; some
// compatible gateways return Anthropic-style input/cache counters instead.
// Reasoning tokens land in completion_tokens_details on thinking-mode models.
func normaliseUsage(u *wireUsage) *provider.Usage {
	prompt := u.PromptTokens
	anthropicPrompt := prompt == 0 &&
		(u.InputTokens != 0 || u.CacheCreationInputTokens != 0 || u.CacheReadInputTokens != 0)
	if anthropicPrompt {
		// Anthropic-style input_tokens excludes both cache reads and cache
		// writes, while Reasonix PromptTokens represents the complete input.
		prompt = u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens
	}
	completion := u.CompletionTokens
	if completion == 0 {
		completion = u.OutputTokens
	}
	total := u.TotalTokens
	if total == 0 && (prompt != 0 || completion != 0) {
		total = prompt + completion
	}

	hit := u.PromptCacheHitTokens
	miss := u.PromptCacheMissTokens
	if hit == 0 && u.PromptTokensDetails != nil {
		hit = u.PromptTokensDetails.CachedTokens
	}
	if hit == 0 {
		hit = u.CacheReadInputTokens
	}
	if miss == 0 {
		switch {
		case anthropicPrompt:
			// Cache writes are still uncached input for Reasonix pricing and
			// cache-ratio accounting.
			miss = u.InputTokens + u.CacheCreationInputTokens
		case hit > 0 && prompt > hit:
			miss = prompt - hit
		}
	}
	reasoning := 0
	if u.CompletionTokensDetails != nil {
		reasoning = u.CompletionTokensDetails.ReasoningTokens
	}
	return &provider.Usage{
		PromptTokens:     prompt,
		CompletionTokens: completion,
		TotalTokens:      total,
		CacheHitTokens:   hit,
		CacheMissTokens:  miss,
		ReasoningTokens:  reasoning,
	}
}

// OpenAI-compatible wire protocol

type chatRequest struct {
	Model               string         `json:"model"`
	Messages            []chatMessage  `json:"messages"`
	Tools               []chatTool     `json:"tools,omitempty"`
	Stream              bool           `json:"stream"`
	StreamOptions       *streamOptions `json:"stream_options,omitempty"`
	Temperature         *float64       `json:"temperature,omitempty"`
	MaxTokens           int            `json:"max_tokens,omitempty"`
	MaxCompletionTokens int            `json:"max_completion_tokens,omitempty"`
	ReasoningEffort     string         `json:"reasoning_effort,omitempty"`
	Thinking            *thinkingMode  `json:"thinking,omitempty"`
	ExtraBody           map[string]any `json:"-"`
}

func omitExtraBodyFields(in map[string]any, names ...string) map[string]any {
	if len(in) == 0 {
		return nil
	}
	omit := make(map[string]struct{}, len(names))
	for _, name := range names {
		omit[strings.ToLower(strings.TrimSpace(name))] = struct{}{}
	}
	out := make(map[string]any, len(in))
	for name, value := range in {
		if _, blocked := omit[strings.ToLower(strings.TrimSpace(name))]; !blocked {
			out[name] = value
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (r chatRequest) MarshalJSON() ([]byte, error) {
	type wire chatRequest
	baseReq := wire(r)
	baseReq.ExtraBody = nil
	raw, err := json.Marshal(baseReq)
	if err != nil {
		return nil, err
	}
	if len(r.ExtraBody) == 0 {
		return raw, nil
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	maps.Copy(body, cleanExtraBody(r.ExtraBody))
	return json.Marshal(body)
}

type thinkingMode struct {
	Type string `json:"type"`
}

type streamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type chatMessage struct {
	Role string `json:"role"`
	// content is always present (never omitted): DeepSeek's strict deserializer
	// rejects a message missing the field. A pure tool_calls assistant turn
	// serializes as null (nil here); a string for every other text message
	// (empty included — null is rejected by some backends for a tool message);
	// and a []chatContentPart array for a vision user turn carrying images.
	Content any `json:"content"`
	// Prefix is wire-only and is set exclusively on an automatically recovered
	// DeepSeek assistant tail. omitempty keeps every ordinary request byte-stable.
	Prefix bool `json:"prefix,omitempty"`
	// A pointer so the field can serialize as an empty string for a malformed
	// tool turn while preserving non-empty reasoning on every assistant turn.
	ReasoningContent *string        `json:"reasoning_content,omitempty"`
	ToolCalls        []chatToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string         `json:"tool_call_id,omitempty"`
	// Name is the role=tool message's function name. A pointer so ordinary
	// messages omit the key (byte-stable prefix), while tool messages always
	// serialize it — even empty: strict OpenAI-compatible backends (MiMo, per
	// its error table) reject a tool message whose `name` key is absent
	// ("name is not set"), and OpenAI's spec requires the field on role=tool.
	Name *string `json:"name,omitempty"`
}

type chatContentPart struct {
	Type     string        `json:"type"`
	Text     string        `json:"text,omitempty"`
	ImageURL *chatImageURL `json:"image_url,omitempty"`
	FileID   string        `json:"file_id,omitempty"`
	// InputAudio carries the task-1008 inline audio part. omitempty keeps the
	// key out of every non-audio part, so existing request bytes are unchanged.
	InputAudio *chatInputAudio `json:"input_audio,omitempty"`
	// VideoURL carries the tl1767 inline video part (Zhipu/GLM video_url wire).
	// omitempty keeps the key out of every non-video part, so existing request
	// bytes are unchanged.
	VideoURL *chatVideoURL `json:"video_url,omitempty"`
}

// chatVideoURL is the Zhipu/GLM video_url payload. URL carries the full data
// URL (data:video/mp4;base64,…) or a public http(s) video URL, matching the
// GLM chat-completions video_url shape.
type chatVideoURL struct {
	URL string `json:"url"`
}

// chatInputAudio is the OpenAI-compatible input_audio payload. Data is the
// full data URL (data:{mime};base64,…); Format names one of the five accepted
// families (mp3/wav/flac/m4a/ogg).
type chatInputAudio struct {
	Data   string `json:"data"`
	Format string `json:"format"`
}

type chatImageURL struct {
	URL    string `json:"url"`
	Detail string `json:"detail,omitempty"`
}

func imageContentParts(text string, images []string, detail string) []chatContentPart {
	parts := make([]chatContentPart, 0, len(images)+1)
	if text != "" {
		parts = append(parts, chatContentPart{Type: "text", Text: text})
	}
	for _, ref := range images {
		switch provider.ClassifyImage(ref) {
		case provider.ImageFileID:
			parts = append(parts, chatContentPart{Type: "file", FileID: ref})
		case provider.ImageDataURL, provider.ImageHTTPURL:
			parts = append(parts, chatContentPart{Type: "image_url", ImageURL: &chatImageURL{URL: ref, Detail: detail}})
		}
	}
	return parts
}

// audioContentParts turns inline audio data URLs into input_audio content
// parts (task 1008). The wire format name prefers the data-URL MIME type and
// falls back to the ref's file extension — mimo documents both shapes; the
// extension fallback covers MIME variants mimo's format table does not name.
func audioContentParts(audio []string) []chatContentPart {
	parts := make([]chatContentPart, 0, len(audio))
	for _, ref := range audio {
		mimeType, _, ok := provider.ParseAudioDataURL(ref)
		format := ""
		if ok {
			format = provider.AudioWireFormat(mimeType)
		}
		if format == "" {
			format = strings.TrimPrefix(strings.ToLower(filepath.Ext(ref)), ".")
		}
		if format == "" {
			continue
		}
		parts = append(parts, chatContentPart{Type: "input_audio", InputAudio: &chatInputAudio{Data: ref, Format: format}})
	}
	return parts
}

// videoContentParts turns inline video data URLs into wire content parts
// (tl1767). The double gate decides the shape:
//   - videoWire on (MODEL gate AND the Zhipu/GLM video_url protocol): one
//     video_url part per ref.
//   - videoWire off: the fail-closed projection (zcode transform.ts:242
//     unsupportedInputMediaText 口径) — one honest text placeholder per ref.
//     The request never fails; the model is told the bytes are not there.
func (c *client) videoContentParts(videos []string) []chatContentPart {
	parts := make([]chatContentPart, 0, len(videos))
	if c.videoWire {
		for _, ref := range videos {
			parts = append(parts, chatContentPart{Type: "video_url", VideoURL: &chatVideoURL{URL: ref}})
		}
		return parts
	}
	for range videos {
		parts = append(parts, chatContentPart{Type: "text", Text: provider.VideoWireUnsupportedNote})
	}
	return parts
}

// requestHasInlineDataImages reports whether any message content part embeds
// an image as a base64 data URL. chatMessage.Content is `any` — a string for
// plain text turns, nil for pure tool-call assistant turns — so only the
// []chatContentPart shape can carry images.
func requestHasInlineDataImages(req chatRequest) bool {
	for _, m := range req.Messages {
		parts, ok := m.Content.([]chatContentPart)
		if !ok {
			continue
		}
		for _, p := range parts {
			if p.ImageURL != nil && strings.HasPrefix(p.ImageURL.URL, "data:") {
				return true
			}
		}
	}
	return false
}

type chatTool struct {
	Type         string       `json:"type"`
	Function     chatFunction `json:"function"`
	DeferLoading bool         `json:"defer_loading,omitempty"`
}

type chatFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
	Strict      bool            `json:"strict,omitempty"`
}

type chatToolCall struct {
	// Pointer so an absent index is observable on decode (tl2321): with a
	// plain int + omitempty every index-less delta decodes as 0 and parallel
	// calls collapse into the first accumulator. Requests never set the field
	// (response-only), so the nil pointer keeps the wire bytes unchanged.
	Index        *int                      `json:"index,omitempty"`
	ID           string                    `json:"id,omitempty"`
	Type         string                    `json:"type,omitempty"`
	ExtraContent *chatToolCallExtraContent `json:"extra_content,omitempty"`
	Function     struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
		// Decode compatibility for the early Gemini OpenAI shape. New requests
		// use extra_content.google.thought_signature.
		ThoughtSignature string `json:"thought_signature,omitempty"`
	} `json:"function"`
}

type chatToolCallExtraContent struct {
	Google struct {
		ThoughtSignature string `json:"thought_signature,omitempty"`
	} `json:"google"`
}

type streamResponse struct {
	Choices []struct {
		Delta struct {
			Content          string         `json:"content"`
			ReasoningContent *string        `json:"reasoning_content"`
			Reasoning        string         `json:"reasoning"`
			ToolCalls        []chatToolCall `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *wireUsage `json:"usage"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// wireUsage covers DeepSeek's top-level cache fields, OpenAI/MiMo's nested
// details, and Anthropic-style fallbacks returned by compatible gateways.
type wireUsage struct {
	PromptTokens             int `json:"prompt_tokens"`
	CompletionTokens         int `json:"completion_tokens"`
	TotalTokens              int `json:"total_tokens"`
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	PromptCacheHitTokens     int `json:"prompt_cache_hit_tokens"`
	PromptCacheMissTokens    int `json:"prompt_cache_miss_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	PromptTokensDetails      *struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionTokensDetails *struct {
		ReasoningTokens int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
}
