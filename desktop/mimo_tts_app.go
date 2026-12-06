package main

// tl1817 — read-aloud MiMo TTS transport.
//
// When the lab switch (experimental_mimo_tts) is on and a MiMo credential is
// reachable from config providers, the selection read-aloud synthesizes
// through MiMo's chat/completions TTS shape (probed 2026-11-08/11, memory
// mem-bc1f140c):
//
//	POST {provider.base_url}/chat/completions
//	{"model":"mimo-v2.5-tts","messages":[{"role":"assistant","content":text}],"audio":{"format":"wav"}}
//	→ choices[0].message.audio.data (base64 wav)
//
// NOT the OpenAI /audio/speech endpoint — it does not exist on this platform
// (openresty 404). The assistant-role message is mandatory ("messages must
// contain an assistant role for TTS model" otherwise). Voices ride the
// server default (Chinese female); the optional voice parameter is a
// documented non-goal for this pass.
//
// Credential discipline: the key never crosses the bridge — the frontend
// receives base64 audio or a typed error. Detection matches a MiMo provider
// by endpoint host or legacy env-slot name, then requires the resolved key
// VALUE to carry a MiMo prefix (tp- token-plan / sk- api) — key slots are
// renamed to REASONIX_CONNECTION_* on settings saves (StageModelCredential-
// Locked), so env-name matching alone would miss UI-saved keys. Any failure
// (no credential, 401, network, timeout, malformed body) is a typed error;
// the frontend degrades to the system speechSynthesis chain with a visible
// notice. The system chain remains the standing fallback in every state.

import (
	"net/url"
	"strings"
	"time"

	"reasonix/internal/config"
)

// mimoTtsModel is the TTS chat model on both the api and token-plan hosts
// (2026-11-11 probe; /audio/speech does not exist — see file comment).
const mimoTtsModel = "mimo-v2.5-tts"

// Credential slot names from the mimo provider presets. Hand-written configs
// may still carry these literally; UI-saved keys get renamed (see file
// comment) and are matched by host + key-shape instead.
const (
	mimoApiKeyEnv          = "MIMO_API_KEY"
	mimoTokenPlanApiKeyEnv = "MIMO_TOKEN_PLAN_API_KEY"
)

// MiMo key shapes per tl1817: api keys ride the sk- prefix, token-plan keys
// the tp- prefix — either counts as a MiMo credential.
const (
	mimoApiKeyShapePrefix       = "sk-"
	mimoTokenPlanKeyShapePrefix = "tp-"
	mimoTokenPlanHostFragment   = "token-plan"
	mimoEndpointHostSuffix      = "xiaomimimo.com"
	mimoAnthropicPathSuffix     = "/anthropic"
	// TTS synthesis of a MAX_SPEAK_CHARS (5000) selection takes tens of
	// seconds; the reference script uses 120s — same ceiling here.
	mimoTtsRequestTimeout = 120 * time.Second
)

// MimoTtsStatusView reports whether the MiMo TTS transport is usable right
// now. Endpoint/keyEnv are non-secret metadata (a URL the config already
// holds and the slot name), never the key itself.
type MimoTtsStatusView struct {
	Available bool   `json:"available"`
	Endpoint  string `json:"endpoint"`
	KeyEnv    string `json:"keyEnv"`
}

// mimoTtsCandidate is one provider's qualification for the TTS transport.
type mimoTtsCandidate struct {
	endpoint string
	keyEnv   string
	score    int // family-matched (tp-↔token-plan, sk-↔api) beats bare qualification
}

// isMimoProviderEndpoint reports whether the provider's base URL is a MiMo
// host. Anthropic-compatible mirrors (…/anthropic) never qualify: the TTS
// model lives on the OpenAI-compatible chat path only.
func isMimoProviderEndpoint(baseURL string) bool {
	raw := strings.TrimSpace(baseURL)
	if raw == "" || strings.HasSuffix(strings.ToLower(raw), mimoAnthropicPathSuffix) {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return strings.HasSuffix(host, mimoEndpointHostSuffix)
}

// mimoKeyShape reports whether a resolved credential value carries a MiMo
// key prefix (tp- token-plan / sk- api). Both count per tl1817.
func mimoKeyShape(value string) bool {
	v := strings.TrimSpace(value)
	return strings.HasPrefix(v, mimoApiKeyShapePrefix) || strings.HasPrefix(v, mimoTokenPlanKeyShapePrefix)
}

// mimoCandidateScore ranks a qualified candidate: +2 when the key prefix
// family agrees with the endpoint family (a tp- key on a token-plan host, an
// sk- key on the direct api host), +1 for a qualified mismatch. Higher wins;
// config order breaks ties in the caller.
func mimoCandidateScore(keyValue, baseURL string) int {
	value := strings.TrimSpace(keyValue)
	host := ""
	if u, err := url.Parse(strings.TrimSpace(baseURL)); err == nil {
		host = strings.ToLower(u.Hostname())
	}
	tokenPlanHost := strings.Contains(host, mimoTokenPlanHostFragment)
	switch {
	case strings.HasPrefix(value, mimoTokenPlanKeyShapePrefix) && tokenPlanHost:
		return 2
	case strings.HasPrefix(value, mimoApiKeyShapePrefix) && !tokenPlanHost:
		return 2
	default:
		return 1
	}
}

// mimoTtsEndpointFromProviders picks the MiMo TTS endpoint from config
// providers. A provider qualifies when its endpoint is a MiMo host (or it
// still carries a literal MiMo env-slot name from hand-written config), AND
// its resolved credential value has a MiMo key shape. `resolve` is injected
// so tests can stub credential resolution; production wires
// config.RefreshProviderCredential (fresh read — a rotated key is seen on
// the next speak, no restart). Returns the OpenAI-compatible base URL and
// the credential slot name, never the key value.
func mimoTtsEndpointFromProviders(providers []config.ProviderEntry, resolve func(string) (string, bool)) (string, string, bool) {
	var best mimoTtsCandidate
	for i := range providers {
		p := providers[i]
		envName := strings.TrimSpace(p.APIKeyEnv)
		if !isMimoProviderEndpoint(p.BaseURL) && envName != mimoApiKeyEnv && envName != mimoTokenPlanApiKeyEnv {
			continue
		}
		value, found := resolve(envName)
		if !found || !mimoKeyShape(value) {
			continue
		}
		endpoint := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
		if endpoint == "" {
			continue
		}
		score := mimoCandidateScore(value, p.BaseURL)
		// Strictly better wins; equal keeps the earlier (config-order) entry.
		if best.endpoint == "" || score > best.score {
			best = mimoTtsCandidate{endpoint: endpoint, keyEnv: envName, score: score}
		}
	}
	if best.endpoint == "" {
		return "", "", false
	}
	return best.endpoint, best.keyEnv, true
}








