package billing

import (
	"strings"
	"testing"
)

// tl2224（包154）：MiniMax 4 条 + GLM 4 条补入内置价目表（用户 2026-12-14 两张
// 官方定价截图口径，元/百万 tokens CNY）。破坏即红：8 条数值锁死，改数即红；
// 既有 9 条零回归由 TestOfficialCatalogEntriesEmbedsFirstBatch 承担。
func TestOfficialCatalogEntriesCoverMiniMaxAndGLM(t *testing.T) {
	entries := OfficialCatalogEntries()
	type key struct{ provider, model, currency string }
	byKey := map[key]CatalogEntry{}
	for _, e := range entries {
		byKey[key{e.Provider, e.Model, e.Currency}] = e
	}
	want := []struct {
		provider, model         string
		cacheHit, input, output float64
	}{
		{"minimax", "MiniMax-M4", 0.30, 5, 20},
		{"minimax", "MiniMax-M4-Highspeed", 0.60, 10, 40},
		{"minimax", "MiniMax-Internal-Model", 0.30, 5, 20},
		{"minimax", "MiniMax-M3.1-Flash", 0.10, 1, 4},
		{"glm", "GLM-5.4", 2, 8, 28},
		{"glm", "GLM-5.3", 2, 8, 28},
		{"glm", "GLM-5.3-Flash", 0.23, 0.8, 2.8},
		{"glm", "GLM-5.3-FlashX", 0.57, 2, 7},
	}
	for _, w := range want {
		got, ok := byKey[key{w.provider, w.model, "CNY"}]
		if !ok {
			t.Fatalf("embedded catalog missing %s/%s", w.provider, w.model)
		}
		if got.CacheHit != w.cacheHit || got.Input != w.input || got.Output != w.output {
			t.Fatalf("%s/%s card = %+v, want %.6g/%.6g/%.6g",
				w.provider, w.model, RateCardFromCatalog(got), w.cacheHit, w.input, w.output)
		}
		if got.BillingMode != BillingModePAYG {
			t.Fatalf("%s/%s billingMode = %q, want payg", w.provider, w.model, got.BillingMode)
		}
		if got.Fingerprint == "" {
			t.Fatalf("%s/%s fingerprint is empty", w.provider, w.model)
		}
	}
	// 映射纪律：GLM 各条 notes 必须注明缓存存储限时免费。
	for _, model := range []string{"GLM-5.4", "GLM-5.3", "GLM-5.3-Flash", "GLM-5.3-FlashX"} {
		got := byKey[key{"glm", model, "CNY"}]
		if got.Notes == "" || !containsChineseFreeNote(got.Notes) {
			t.Fatalf("%s notes = %q, want 限时免费 disclosure", model, got.Notes)
		}
	}
}

func containsChineseFreeNote(s string) bool {
	return strings.Contains(s, "限时免费")
}
