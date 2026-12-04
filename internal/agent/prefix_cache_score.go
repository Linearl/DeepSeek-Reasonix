package agent

import (
	"encoding/json"
	"fmt"
	"strings"

	"reasonix/internal/provider"
)

// This file is tl1396's prefix-cache red line for the compression chain
// (compact / compress / curate). A compression that silently destroys more
// provider prefix-cache than its scenario allows is a cost defect, not a
// refactor detail: every later turn re-pays the destroyed prefix at miss
// prices. The scorer and the red line below are pure functions so the gate
// (scripts/check-compress-cache-floor.sh → go test) can hold every compression
// change against them without a live provider.

// CompressCacheScenario names the compression shape a red-line check applies
// to. tl1396 originally pinned a three-state design (full exemption + full
// relative floor + partial absolute line); tl2019 (20261204 用户拍板) retired
// the partial absolute line — it structurally conflicted with incremental
// folding (the divergence point IS the note insertion point, so keeping ≥95%
// of the next request on the cached prefix demands a preserved head ≈19× the
// note+tail, unsatisfiable under any normal summary; the full path never
// chased 95% either — the same reasoning that motivated the state-① exemption).
// What remains:
//
//   - Full ("全量压缩"): the fold rewrites the whole projection — the summary
//     lands right after the fixed head, so every retained tail byte shifts and
//     the pre-compression prefix is broken by theoretical necessity. Only the
//     RELATIVE floor applies (hitAfter ≥ hitBefore × coefficient).
type CompressCacheScenario string

const (
	// CompressScenarioFull is the current projection-rewriting fold
	// (auto compaction + the explicit compress tool).
	CompressScenarioFull CompressCacheScenario = "full"
)

// fullCompressionCacheFloorRatio is the scenario coefficient for the relative
// drop judgment (state ②): after a full compression, the prefix-cache hit rate
// must stay at or above hitBefore × this coefficient. The value is the
// conservative lower bound measured over the calibration pool in
// TestFullCompressionCacheCalibration (240 synthetic sessions driven through
// the real projection builder), rounded DOWN to a 0.05 grid so normal samples
// sit strictly above the line. First calibration run (2026-11-05, tl1396,
// tokenizer-independent rune metric, seed-pinned pool):
//
//	n=240  min=0.0828  mean=0.1893  p10=0.1094
//
// The min lands on the theoretical corner: a small fixed system head over a
// large body folded at the median point with a weak (0.27) compression ratio
// — the retained head is the only surviving prefix there, exactly the
// "全量重写必然断前缀" necessity the exemption encodes. The committed line is
// 0.05 (~40% margin under the measured bound). A change that eats into the
// head (measured hit ~0.01) or a compression that stops shrinking breaks the
// line and turns the gate red.
const fullCompressionCacheFloorRatio = 0.05

// PrefixCacheHitRate estimates the share of `request`'s provider-visible
// tokens a provider prefix cache can still serve, given the bytes the cache
// already holds (`cached`, typically the previous request's prefix).
//
// 口径 (the measurable reading the task pins down): serialize both sides to
// their deterministic provider-visible rune stream — the same field set
// providerVisibleFingerprint covers — and score longest-common-prefix runes
// over the request's total runes. The rune stream stands in for the provider's
// token stream; a hit rate is a ratio of like units, so the substitution does
// not move the ratio, and it keeps the scorer deterministic and
// tokenizer-independent. The metric is conservative: a mid-message cache hit
// after a divergent byte would count fully on a real provider but only
// partially here, so red-line passes are not flattered by the proxy.
//
// Pure: no agent state, no provider calls.
func PrefixCacheHitRate(cached, request []provider.Message) float64 {
	reqRunes := []rune(prefixCacheWireText(modelInputMessages(request)))
	if len(reqRunes) == 0 {
		return 1
	}
	cachedRunes := []rune(prefixCacheWireText(modelInputMessages(cached)))
	return float64(commonPrefixLen(cachedRunes, reqRunes)) / float64(len(reqRunes))
}

// CheckCompressCacheRedline judges one measured compression against its
// scenario's line and returns a named violation, or nil when the compression
// is inside its budget. It is the single decision both the red-line tests
// and the gate script's go-test run read, so the two cannot drift apart.
//
// tl2019: the partial-scenario branch (state ③ absolute ≥95% line) is
// retired — "partial" now falls through to the unknown-scenario error, which
// keeps a reinstated line from sneaking back without this file and its tests
// changing together.
func CheckCompressCacheRedline(scenario CompressCacheScenario, hitBefore, hitAfter float64) error {
	// redLineEpsilon absorbs float noise exactly at the line: a caller whose
	// measurement lands on the boundary must not flip to red on rounding.
	const redLineEpsilon = 1e-9
	switch scenario {
	case CompressScenarioFull:
		if hitAfter+redLineEpsilon < hitBefore*fullCompressionCacheFloorRatio {
			return fmt.Errorf(
				"prefix-cache red line (full scenario, relative): hit %.4f < before %.4f × coefficient %.2f — the fold destroyed more cache than its scenario's necessity allows",
				hitAfter, hitBefore, fullCompressionCacheFloorRatio)
		}
		return nil
	default:
		return fmt.Errorf("prefix-cache red line: unknown scenario %q", scenario)
	}
}

// commonPrefixLen returns the length of the shared rune prefix.
func commonPrefixLen(a, b []rune) int {
	n := min(len(a), len(b))
	for i := range n {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}

// prefixCacheWireText renders messages as the deterministic byte stream a
// provider would cache: role + content + tool calls + the reasoning/search
// surfaces, in providerVisibleFingerprint's field order, with a boundary
// sentinel between messages so a prefix cannot silently bridge two messages.
// LocalOnly and RawContent never ride to a provider, so they never enter the
// stream (modelInputMessages already projects them away; the explicit checks
// below keep the function safe when called with raw storage rows).
func prefixCacheWireText(msgs []provider.Message) string {
	var b strings.Builder
	b.Grow(charsOfMessages(msgs) + 64*len(msgs))
	for _, m := range msgs {
		if m.LocalOnly {
			continue
		}
		b.WriteString("\x00msg\x00")
		b.WriteString(string(m.Role))
		b.WriteByte('\x00')
		b.WriteString(m.Content)
		if m.ReasoningContent != "" {
			b.WriteString("\x00rc\x00")
			b.WriteString(m.ReasoningContent)
		}
		if m.ReasoningID != "" {
			b.WriteString("\x00rid\x00")
			b.WriteString(m.ReasoningID)
		}
		if m.ToolCallID != "" {
			b.WriteString("\x00tid\x00")
			b.WriteString(m.ToolCallID)
		}
		if m.Name != "" {
			b.WriteString("\x00n\x00")
			b.WriteString(m.Name)
		}
		for _, tc := range m.ToolCalls {
			b.WriteString("\x00tc\x00")
			b.WriteString(tc.ID)
			b.WriteByte('\x00')
			b.WriteString(tc.Name)
			b.WriteByte('\x00')
			b.WriteString(tc.Arguments)
		}
		for _, img := range m.Images {
			b.WriteString("\x00img\x00")
			b.WriteString(img)
		}
		for _, au := range m.Audio {
			b.WriteString("\x00aud\x00")
			b.WriteString(au)
		}
		for _, tb := range m.ThinkingBlocks {
			if raw, err := json.Marshal(tb); err == nil {
				b.WriteString("\x00tb\x00")
				b.Write(raw)
			}
		}
		for _, ri := range m.ResponsesItems {
			b.WriteString("\x00ri\x00")
			b.Write(ri)
		}
		for _, ss := range m.ServerSearch {
			if raw, err := json.Marshal(ss); err == nil {
				b.WriteString("\x00ss\x00")
				b.Write(raw)
			}
		}
	}
	return b.String()
}
