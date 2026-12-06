package main

import (
	"strings"
	"time"

)



// ProviderModelProbeResult carries what a connectivity probe measured. Zero
// timing fields mean the endpoint did not stream; the UI then shows a plain
// connectivity result instead of numbers (#task 33).
type ProviderModelProbeResult struct {
	OK           bool    `json:"ok"`
	TTFTMs       int64   `json:"ttftMs,omitempty"`
	GenerationMs int64   `json:"generationMs,omitempty"`
	OutputTokens int     `json:"outputTokens,omitempty"`
	TPS          float64 `json:"tps,omitempty"`
	Preview      string  `json:"preview,omitempty"`
	Error        string  `json:"error,omitempty"`
}



func buildProbeResult(started, firstDeltaAt, lastDeltaAt time.Time, outputTokens int, preview string) ProviderModelProbeResult {
	result := ProviderModelProbeResult{OK: true, Preview: strings.TrimSpace(preview)}
	if firstDeltaAt.IsZero() {
		return result
	}
	result.TTFTMs = firstDeltaAt.Sub(started).Milliseconds()
	generation := lastDeltaAt.Sub(firstDeltaAt)
	if generation <= 0 {
		generation = time.Millisecond
	}
	result.GenerationMs = generation.Milliseconds()
	if outputTokens > 0 {
		result.OutputTokens = outputTokens
		result.TPS = float64(outputTokens) / generation.Seconds()
	}
	return result
}


