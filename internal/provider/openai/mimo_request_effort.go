package openai

// Request-scoped effort vocabularies (task 354 MiMo, task 601 GLM).

// mimoRequestEffortVocabulary is the canonical output domain of
// NormalizeEffort for a MiMo entry — internal/config's normalizeMimoEffort
// folds the vendor's 8-level input scale (minimal→low, xhigh/max/ultra→high,
// none/disabled/off→none) down to these four values before any switch
// reaches SetSessionEffortOverride. The client-side probe must accept exactly
// what that normalizer can emit, otherwise every medium/high switch is
// declined as level-not-in-vocabulary and falls back to a full rebuild
// (1855 installed log: 25-26s per switch). Keep in sync with
// internal/config.normalizeMimoEffort.
var mimoRequestEffortVocabulary = []string{"none", "low", "medium", "high"}

// zhipuRequestEffortVocabulary is the canonical output domain of
// NormalizeEffort for a Zhipu GLM entry — internal/config's normalizeGLMEffort
// emits exactly these five values ("auto" folds to empty before any switch
// reaches SetSessionEffortOverride). A stock GLM entry declares no
// supported_efforts, so without this set the probe came up empty and every
// /effort switch declined as level-not-in-vocabulary and paid a full runtime
// rebuild (task 601: observed 5.3s per switch on the GLM coding plan). Keep
// in sync with internal/config.normalizeGLMEffort.
var zhipuRequestEffortVocabulary = []string{"disabled", "low", "medium", "high", "max"}

// minimaxEffortScaleRequestVocabulary is the wire domain of the MiniMax
// effort-scale family's reasoning_effort (task 1031 M3.1, task tl2028 M4):
// low|medium|high|xhigh|max, omission defaulting to max. "adaptive"/"disabled"
// are M3-era thinking-knob values and must not appear — thinking.type=disabled
// is a guaranteed 400 on M3.1 (error 2013) and on M4 ("requires adaptive
// thinking"). Keep in sync with internal/config's M3.1/M4 /effort levels.
var minimaxEffortScaleRequestVocabulary = []string{"low", "medium", "high", "xhigh", "max"}

// deepSeekRequestEffortVocabulary is the canonical output domain of
// NormalizeEffort for an official DeepSeek entry (task 1161b): the generic
// deepseek branch of internal/config's NormalizeEffort emits
// disabled|high|max, and the v4/vision SKUs additionally pass low through
// (their model table lists it), so the union is these four values. The
// per-request probe used to come up empty for DeepSeek — the vocabulary map
// above only covered MiMo/Zhipu/M3.1 — so SetSessionEffortOverride declined
// EVERY level as level-not-in-vocabulary and every /effort switch paid the
// full runtime rebuild (observed 2026-10-25: 2-3.8s per switch, four
// consecutive path=fallback lines, while the same-level short circuit never
// fired because the user was changing depth). DeepSeek's wire layer has been
// request-scoped all along (requestEffort/applyReasoning read
// EffortOverride), so the probe face now matches it. Keep in sync with
// internal/config's deepseek NormalizeEffort branch and this file's
// reasoning_capability deepseek capability ({disabled,low,high,max} for the
// full-depth SKU family).
var deepSeekRequestEffortVocabulary = []string{"disabled", "low", "high", "max"}

// requestEffortVocabularyFor picks the per-request EffortOverride vocabulary
// for a client: MiMo gets its canonical four-level set when the entry declares
// no supported_efforts of its own — the canonical set is exactly what
// internal/config's normalizeMimoEffort emits and what the resolved capability
// lists (task 606), so the probe face, the Stream gate, and the boot gate all
// agree; an explicit supported_efforts list stays the probe face for MiMo too
// (task 606 alignment with the GLM branch): DeclaredReasoning replaces the
// capability with that same list, so probe and gates keep a single face
// instead of the probe admitting a level the next request rejects; GLM gets
// its canonical five-level set under the same condition — an explicit list
// stays the probe face because internal/config's NormalizeEffort emits from it
// verbatim. The GLM gate is protocol-scoped, not host-scoped (task 1388): the
// fork's whole GLM wire layer keys on the declared reasoning_protocol
// (c.zhipu := protocol == "glm" || IsZhipu — the strength mapping and the
// Stream bypass in admitsGLMStrengthOverride fire on the declaration alone),
// so a gateway that declares the GLM protocol gets the same probe face as the
// official hosts instead of an empty vocabulary that declined every switch
// into a full runtime rebuild. DeepSeek stays host-gated (task 1161b's
// conservative default: a third-party gateway that merely declares the
// deepseek protocol keeps its derived vocabulary); the MiniMax effort-scale
// family (M3.1, M4) gets its reasoning_effort domain under the same condition
// (task 1031, task tl2028); every other endpoint keeps the configured/derived
// vocabulary unchanged.
func requestEffortVocabularyFor(baseURL, model, protocol string, configured []string) []string {
	if IsMiMo(baseURL) && !hasExplicitSupportedEfforts(configured) {
		return mimoRequestEffortVocabulary
	}
	if (protocol == "glm" || IsZhipu(baseURL)) && !hasExplicitSupportedEfforts(configured) {
		return zhipuRequestEffortVocabulary
	}
	if IsMiniMax(baseURL) && IsMiniMaxEffortScale(model) && !hasExplicitSupportedEfforts(configured) {
		return minimaxEffortScaleRequestVocabulary
	}
	if IsDeepSeek(baseURL) && !hasExplicitSupportedEfforts(configured) {
		return deepSeekRequestEffortVocabulary
	}
	return configured
}
