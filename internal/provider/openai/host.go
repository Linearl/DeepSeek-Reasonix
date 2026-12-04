package openai

import (
	"net/url"
	"slices"
	"strings"

	"reasonix/internal/provider"
)

// matchesVendorHost reports whether baseURL points at one of the canonical
// hostnames (exact match, case-insensitive) or at any subdomain of apex.
// Returns false on any parse error or empty host.
//
// We take the apex separately from the canonical because they differ: the
// canonical (e.g. api.minimaxi.com) is the specific endpoint, but regional
// subdomains like eu.minimaxi.com or us.minimaxi.com should also match —
// the wire shape is the same, just hosted in a different region. The bare
// apex (e.g. minimaxi.com) is intentionally rejected: it would only happen
// if the user pointed their base_url at the apex domain, which is a
// misconfiguration — not a path we want to silently accept.
func matchesVendorHost(baseURL, apex string, canonical ...string) bool {
	u, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if slices.Contains(canonical, host) {
		return true
	}
	return strings.HasSuffix(host, "."+apex)
}

// IsDeepSeek reports whether baseURL points at DeepSeek's API
// (api.deepseek.com or any *.deepseek.com subdomain).
func IsDeepSeek(baseURL string) bool {
	return matchesVendorHost(baseURL, "deepseek.com", "api.deepseek.com")
}

// OfficialDeepSeekVisionModel has built-in image support. Unknown models need
// capability metadata or an explicit declaration, not a name-based guess.
// The official DeepSeek model lists live in the provider package so the local
// model catalog can consult them without an openai import cycle.
const OfficialDeepSeekVisionModel = provider.OfficialDeepSeekVisionModel

// IsOfficialDeepSeekVisionModel reports whether model is the pinned official
// DeepSeek vision SKU. Matching is case-insensitive, trims surrounding space,
// and strips a leading "deepseek/" provider prefix (the model ref the user
// commonly grants is "deepseek/deepseek-v4-flash-vision-exp"). Flash and Pro
// remain text-only; a future name that merely contains "vision" must not
// inherit this contract.
func IsOfficialDeepSeekVisionModel(model string) bool {
	m := strings.TrimSpace(model)
	// Accept a bare SKU or the "deepseek/<sku>" provider-ref form by dropping
	// the leading provider segment. This keeps the pinned-SKU gate intact while
	// not mis-gating the vision SKU when granted through a prefixed ref.
	if slash := strings.LastIndexByte(m, '/'); slash >= 0 && strings.EqualFold(strings.TrimSpace(m[:slash]), "deepseek") {
		m = strings.TrimSpace(m[slash+1:])
	}
	return strings.EqualFold(m, OfficialDeepSeekVisionModel)
}

// IsOfficialDeepSeekImageModel reports whether the model accepts image input on the
// official endpoint, consulting the provider package's single authority. The fork's
// provider-ref stripping is kept here: the ref a user grants is commonly
// "deepseek/<sku>" while the authority only knows bare SKUs.
func IsOfficialDeepSeekImageModel(model string) bool {
	return provider.IsOfficialDeepSeekImageModel(stripDeepSeekProviderPrefix(model))
}

func stripDeepSeekProviderPrefix(model string) string {
	m := strings.TrimSpace(model)
	if slash := strings.LastIndexByte(m, '/'); slash >= 0 && strings.EqualFold(strings.TrimSpace(m[:slash]), "deepseek") {
		return strings.TrimSpace(m[slash+1:])
	}
	return m
}

// DeepSeekImageInputAllowed applies the fork-trusted capability gate. There is no
// model-name blocklist: the provider renames and re-routes SKUs under the same
// endpoint (v4.1 traffic moved onto deepseek-v4-pro), and a name list cannot follow
// that - it kept those models refused even for a user who had enabled images. The
// user's switch and the resolved capability metadata decide instead; the default
// stays conservative, trusting only the pinned vision SKU when nothing declares
// image support.
func DeepSeekImageInputAllowed(officialBase bool, requestURL, model string, metadataProvided, enabled bool) bool {
	if !officialBase && !IsDeepSeek(requestURL) {
		return enabled
	}
	// No name-based block: the vendor renames and re-routes SKUs under one endpoint,
	// and a name list cannot follow that — it kept refusing models that had become
	// multimodal, even for a user who had enabled images (the 1.38.1 lesson, and
	// what the v4.1-through-v4-pro routing broke). The user's switch and resolved
	// capability metadata decide; the default stays conservative, trusting only the
	// SKUs named in the provider package's single authority.
	return enabled || (!metadataProvided && IsOfficialDeepSeekImageModel(model))
}

// OfficialDeepSeekAllowsVision reports whether this official DeepSeek endpoint
// may serialize image parts for the selected model. Custom gateways never match.
func OfficialDeepSeekAllowsVision(baseURL, model string) bool {
	return IsDeepSeek(baseURL) && IsOfficialDeepSeekImageModel(model)
}

// IsOpenAI reports whether baseURL points at OpenAI's official API host. Keep
// this exact-host so a compatible gateway under another openai.com subdomain
// cannot accidentally receive the official max_completion_tokens wire shape.
func IsOpenAI(baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Hostname(), "api.openai.com")
}

// deepSeekPrefixChatURL returns the official Beta chat endpoint that enables
// assistant-prefix completion. Derive it only from a URL already hosted by
// DeepSeek: custom gateways may opt into the DeepSeek reasoning wire shape, but
// must never be bypassed by an automatic request to the vendor's direct API.
func deepSeekPrefixChatURL(chatURL string) string {
	if !IsDeepSeek(chatURL) {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(chatURL))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	u.Path = "/beta/chat/completions"
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

// IsGeminiAPI reports whether baseURL points at Google's Gemini Developer API.
// Keep this exact-host: other googleapis.com services do not share Gemini's
// model resource-name compatibility quirk.
func IsGeminiAPI(baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Hostname(), "generativelanguage.googleapis.com")
}

// usesGeminiThoughtSignatures reports whether the current endpoint/model speaks
// Gemini's OpenAI-compatible thought-signature extension. The official endpoint
// is authoritative even when a custom model alias is used; compatible gateways
// are detected from the model ID they route (for example google/gemini-3-pro).
// Keeping this decision on the current client prevents a Gemini-authored history
// from leaking extra_content.google fields after a same-session provider switch.
func usesGeminiThoughtSignatures(baseURL, model string) bool {
	if IsGeminiAPI(baseURL) {
		return true
	}
	for _, segment := range strings.FieldsFunc(strings.ToLower(strings.TrimSpace(model)), func(r rune) bool {
		return r == '/' || r == ':'
	}) {
		if segment == "gemini" || strings.HasPrefix(segment, "gemini-") || strings.HasPrefix(segment, "gemini_") {
			return true
		}
	}
	return false
}

// normalizeModelID converts Gemini's resource-form model names returned by some
// /models responses into the bare IDs required by OpenAI-compatible chat calls.
// Other providers and already-normalized Gemini IDs pass through unchanged.
func normalizeModelID(baseURL, model string) string {
	model = strings.TrimSpace(model)
	if IsGeminiAPI(baseURL) {
		model = strings.TrimPrefix(model, "models/")
	}
	return model
}

// Explicit official beta alias verified against Chat Completions. Keep
// configuration identity exact; never case-fold arbitrary IDs or gateway calls.
func deepSeekChatWireModel(endpoint, model string) string {
	u, err := url.Parse(endpoint)
	if err == nil && u.Scheme == "https" && u.Host == "api.deepseek.com" &&
		u.User == nil && u.RawQuery == "" && u.Fragment == "" &&
		(u.Path == "/chat/completions" || u.Path == "/v1/chat/completions") &&
		model == "DeepSeek-V4.1-Flash-Expires-On-0910" {
		return "deepseek-v4.1-flash-expires-on-0910"
	}
	return model
}

// IsMiniMax reports whether baseURL points at MiniMax's OpenAI-compatible
// endpoint: the international host api.minimaxi.com (any *.minimaxi.com
// subdomain) or the China host api.minimax.cn (any *.minimax.cn subdomain).
// Both speak the same wire contract per model family.
//
// The apex spelling is matched exactly — `minimaxi.com`, not `minimax.com` —
// to avoid clashing with any future minimax-branded gateway; `minimax.cn` is
// MiniMax's own China apex (task tl2028: a .cn endpoint used to fall through
// to the generic empty capability, surfacing as `supported: []`).
func IsMiniMax(baseURL string) bool {
	return matchesVendorHost(baseURL, "minimaxi.com", "api.minimaxi.com") ||
		matchesVendorHost(baseURL, "minimax.cn", "api.minimax.cn")
}

// IsMiniMaxEffortScale reports whether model is a MiniMax SKU family that
// drives thinking depth through reasoning_effort's five-level scale
// low|medium|high|xhigh|max (omission defaults to max) and rejects
// thinking.type=disabled outright: the M3.1 family (task 1031) and the M4
// family (task tl2028 — "MiniMax-M4" or a suffixed variant such as
// "MiniMax-M4-Flash"). Wire mapping and effort validation must branch on the
// family — never on the host alone. Matching runs on the ref with any
// "provider/" prefix stripped and is case-insensitive, mirroring the deepseek
// SKU checks; "MiniMax-M3" (binary adaptive|disabled knob) does not match, and
// a longer version number must not prefix-match ("MiniMax-M3.10", a
// hypothetical "MiniMax-M40").
func IsMiniMaxEffortScale(model string) bool {
	m := strings.ToLower(modelWithoutProviderRef(model))
	for _, prefix := range []string{"minimax-m3.1", "minimax-m4"} {
		if strings.HasPrefix(m, prefix) {
			rest := m[len(prefix):]
			return rest == "" || strings.HasPrefix(rest, "-")
		}
	}
	return false
}

// IsMiMo reports whether baseURL points at Xiaomi MiMo's OpenAI-compatible API.
// MiMo follows the OpenAI chat shape but authenticates with an `api-key` header
// instead of the usual Authorization bearer header.
func IsMiMo(baseURL string) bool {
	return provider.IsMiMoEndpoint(baseURL)
}

// IsZhipu reports whether baseURL points at Zhipu's OpenAI-compatible endpoint
// for GLM models — either the China host (open.bigmodel.cn, *.bigmodel.cn) or
// the international Z.ai host (api.z.ai, *.z.ai). Both speak the same wire shape.
// GLM-5.2/5.3 support both `thinking.type` (enabled|disabled) and
// `reasoning_effort` (low|medium|high|max) for thinking strength control.
// GLM-4.x and earlier only support `thinking.type`; `reasoning_effort` is ignored.
func IsZhipu(baseURL string) bool {
	return matchesVendorHost(baseURL, "bigmodel.cn", "open.bigmodel.cn") ||
		matchesVendorHost(baseURL, "z.ai", "api.z.ai")
}

// IsTokenRhythm reports whether baseURL points at Token Rhythm's official
// OpenAI-compatible gateway. Keep this exact-host: model-aware protocol
// upgrades must not affect unrelated subdomains or similarly named relays.
func IsTokenRhythm(baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Hostname(), "tokenrhythm.studio")
}

// IsLongCat reports whether baseURL points at LongCat's OpenAI-compatible API.
// LongCat uses the OpenAI chat shape, but gates thinking with thinking.type
// enabled|disabled rather than the generic reasoning_effort field.
func IsLongCat(baseURL string) bool {
	return matchesVendorHost(baseURL, "longcat.chat", "api.longcat.chat")
}

// IsKimiAPI reports whether baseURL is one of Moonshot's official Kimi direct
// API endpoints. Gate Kimi-specific wire compatibility on the exact API hosts
// so OpenAI-compatible relays carrying the same model ID remain untouched.
func IsKimiAPI(baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "api.moonshot.cn", "api.moonshot.ai":
		return true
	default:
		return false
	}
}

// IsOllamaCloud reports whether baseURL points at Ollama Cloud's hosted
// OpenAI-compatible endpoint. Local Ollama servers intentionally do not match:
// the hosted API accepts the reasoning_effort=max extension, while localhost
// deployments vary by model/version.
func IsOllamaCloud(baseURL string) bool {
	return matchesVendorHost(baseURL, "ollama.com", "ollama.com")
}
